package desktop

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	zalo "github.com/kami2k1/zalo-api"
)

// PC 26.12.20 passes the running program's client_version to the renderer
// before restoring cached account state. Keep fresh and resumed clients on
// the same feature contract, including the first getServerInfo request.
const desktopAPIVersion = 700

func clientConfig(remember bool) (zalo.Config, error) {
	cfg := zalo.Config{DesktopVersion: desktopAPIVersion, DeviceName: "Zalo Go", HandlerWorkers: 1, SkipOldMessages: false, Output: io.Discard, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if remember {
		dir, err := appDir()
		if err != nil {
			return cfg, err
		}
		cfg.SessionFile = filepath.Join(dir, "cookies.json")
		cfg.SessionCodec = sessionProtection()
	}
	return cfg, nil
}

// authErrorKind normalizes core APIError and sentinel auth/session errors for UI and lifecycle decisions.
type authErrorKind string

const (
	authErrNone           authErrorKind = ""
	authErrQRExpired      authErrorKind = "qr_expired"
	authErrQRRejected     authErrorKind = "qr_rejected"
	authErrQRRelinkFailed authErrorKind = "qr_relink_failed"
	authErrSessionExpired authErrorKind = "session_expired"
	authErrRateLimited    authErrorKind = "rate_limited"
	authErrEncryption     authErrorKind = "encryption_invalid"
	authErrPermission     authErrorKind = "permission_denied"
	authErrNetwork        authErrorKind = "network"
	authErrCancelled      authErrorKind = "cancelled"
	authErrCorruptSession authErrorKind = "corrupt_session"
	authErrUnknown        authErrorKind = "unknown"
)

type authFailure struct {
	Kind            authErrorKind
	ServiceCode     int
	ErrorCode       int
	Detail          string
	UserMessage     string
	RequiresRelogin bool
	Retryable       bool
	RetryAfter      time.Duration
}

const (
	defaultQRRateLimitWait = 89 * time.Second
	minQRRateLimitWait     = 20 * time.Second
	maxQRRateLimitWait     = 10 * time.Minute
)

func parseRateLimitRetryAfter(detail string) time.Duration {
	// Parse optional server time_left / seconds hints, rounded up to 5s and clamped [20s, 10m].
	// Defaults to upstream login-startup.js countDownQRLimited = 89s when server omits time_left.
	s := strings.ToLower(detail)
	for _, key := range []string{"time_left", "retry_after", "wait"} {
		if idx := strings.Index(s, key); idx >= 0 {
			rest := s[idx+len(key):]
			start := -1
			for i := 0; i < len(rest); i++ {
				if rest[i] >= '0' && rest[i] <= '9' {
					start = i
					break
				}
			}
			if start >= 0 {
				end := start
				for end < len(rest) && rest[end] >= '0' && rest[end] <= '9' {
					end++
				}
				if secs, err := strconv.Atoi(rest[start:end]); err == nil && secs > 0 {
					rounded := ((secs + 4) / 5) * 5
					d := time.Duration(rounded) * time.Second
					if d < minQRRateLimitWait {
						d = minQRRateLimitWait
					}
					if d > maxQRRateLimitWait {
						d = maxQRRateLimitWait
					}
					return d
				}
			}
		}
	}
	return defaultQRRateLimitWait
}

// classifyAuthError inspects core errors using APIError.Error()/Unwrap() and
// sentinel errors without leaking credentials or cookies into UI strings.
func classifyAuthError(err error) authFailure {
	if err == nil {
		return authFailure{}
	}
	f := authFailure{
		Kind:        authErrUnknown,
		UserMessage: "Chưa kết nối được. Vui lòng thử lại.",
		Retryable:   true,
	}
	var apiErr *zalo.APIError
	if errors.As(err, &apiErr) {
		f.ServiceCode = apiErr.ServiceCode
		f.ErrorCode = apiErr.ErrorCode
		f.Detail = apiErr.Error()
	}
	switch {
	case errors.Is(err, context.Canceled):
		f.Kind = authErrCancelled
		f.UserMessage = "Đã hủy thao tác đăng nhập."
		f.Retryable = false
	case errors.Is(err, zalo.ErrQRExpired):
		f.Kind = authErrQRExpired
		f.UserMessage = "Mã QR đã hết hạn"
		f.Retryable = true
	case errors.Is(err, zalo.ErrQRRejected):
		f.Kind = authErrQRRejected
		f.UserMessage = "Đăng nhập bị từ chối trên thiết bị di động."
		f.Retryable = true
	case errors.Is(err, zalo.ErrQRRelinkFailed):
		f.Kind = authErrQRRelinkFailed
		f.UserMessage = "Liên kết thiết bị thất bại. Vui lòng quét lại mã QR."
		f.Retryable = true
	case errors.Is(err, zalo.ErrRateLimited):
		f.Kind = authErrRateLimited
		f.UserMessage = "Đã đạt giới hạn quét mã QR. Vui lòng thử lại sau."
		f.Retryable = true
		f.RetryAfter = parseRateLimitRetryAfter(f.Detail)
	case errors.Is(err, zalo.ErrSessionExpired),
		errors.Is(err, zalo.ErrNotAuthenticated),
		errors.Is(err, zalo.ErrMissingDecryptKey),
		apiErr != nil && isSessionRevokedAPIError(apiErr):
		f.Kind = authErrSessionExpired
		f.UserMessage = "Phiên đăng nhập đã hết hạn hoặc bị thu hồi. Vui lòng đăng nhập lại."
		f.RequiresRelogin = true
		f.Retryable = false
	case errors.Is(err, zalo.ErrUnsupportedSessionVersion):
		f.Kind = authErrCorruptSession
		f.UserMessage = "Định dạng phiên đã lưu không được hỗ trợ. Dữ liệu cũ vẫn được giữ nguyên."
		f.RequiresRelogin = true
		f.Retryable = false
	case errors.Is(err, zalo.ErrInvalidEncryption):
		f.Kind = authErrEncryption
		f.UserMessage = "Lỗi mã hóa giao thức phiên. Vui lòng thử đăng nhập lại."
		f.RequiresRelogin = true
		f.Retryable = true
	case errors.Is(err, zalo.ErrGroupChatLocked),
		errors.Is(err, zalo.ErrBlockedByUser),
		errors.Is(err, zalo.ErrStrangerLinkForbidden):
		f.Kind = authErrPermission
		f.UserMessage = "Không đủ quyền thực hiện thao tác này."
		f.Retryable = false
	case isNetworkAuthError(err):
		f.Kind = authErrNetwork
		f.UserMessage = "Lỗi kết nối mạng. Vui lòng kiểm tra mạng và thử lại."
		f.Retryable = true
	}
	return f
}

func isSessionRevokedAPIError(apiErr *zalo.APIError) bool {
	if apiErr == nil {
		return false
	}
	// 401: unauthorized/revoked; 600: zpw_sek not found/invalid; 3000: max WS / kicked; 11134: getLoginInfo auth rejection (non-rate-limit).
	if apiErr.ErrorCode == 401 || apiErr.ErrorCode == 600 || apiErr.ErrorCode == 3000 {
		return true
	}
	if apiErr.ServiceCode == 11134 && apiErr.ErrorCode != 0 && !errors.Is(apiErr, zalo.ErrRateLimited) {
		return true
	}
	msg := strings.ToLower(apiErr.Message)
	return strings.Contains(msg, "zpw_sek") || strings.Contains(msg, "session expired") || strings.Contains(msg, "session revoked") || strings.Contains(msg, "not authenticated") || strings.Contains(msg, "kicked")
}

func isNetworkAuthError(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr)
}

// sessionFileState reports the integrity of the persisted cookies/key file without
// ever overwriting corrupt files.
type sessionFileState int

const (
	sessionFileMissing sessionFileState = iota
	sessionFileValid
	sessionFileCorrupt
)

func inspectSessionFile(path string, codec zalo.SessionCodec) (zalo.SessionSnapshot, sessionFileState, error) {
	if path == "" {
		return zalo.SessionSnapshot{}, sessionFileMissing, nil
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return zalo.SessionSnapshot{}, sessionFileMissing, nil
	}
	if err != nil {
		return zalo.SessionSnapshot{}, sessionFileCorrupt, err
	}
	if len(raw) == 0 {
		return zalo.SessionSnapshot{}, sessionFileCorrupt, errors.New("empty session file")
	}
	plain := raw
	if codec != nil {
		plain, err = codec.Open(raw)
		if err != nil {
			return zalo.SessionSnapshot{}, sessionFileCorrupt, err
		}
		defer clear(plain)
	}
	var snap zalo.SessionSnapshot
	if err := json.Unmarshal(plain, &snap); err != nil {
		return zalo.SessionSnapshot{}, sessionFileCorrupt, err
	}
	if snap.Version != 0 && snap.Version != 1 {
		return zalo.SessionSnapshot{}, sessionFileCorrupt, zalo.ErrUnsupportedSessionVersion
	}
	return snap, sessionFileValid, nil
}

// validateSessionSnapshot checks required cookies and decrypt key before calling
// LoginSession so corrupt snapshots never overwrite a valid stored session.
func validateSessionSnapshot(snap zalo.SessionSnapshot) error {
	if snap.Version != 0 && snap.Version != 1 {
		return zalo.ErrUnsupportedSessionVersion
	}
	if len(snap.Cookies) == 0 {
		return errors.New("session snapshot has no cookies")
	}
	hasSek := false
	for _, ck := range snap.Cookies {
		if strings.EqualFold(ck.Name, "zpw_sek") && ck.Value != "" {
			hasSek = true
			break
		}
	}
	if !hasSek {
		return zalo.ErrNotAuthenticated
	}
	if snap.DecryptKey == "" {
		return zalo.ErrMissingDecryptKey
	}
	decoded, err := base64.StdEncoding.DecodeString(snap.DecryptKey)
	if err != nil || (len(decoded) != 16 && len(decoded) != 24 && len(decoded) != 32) {
		clear(decoded)
		return errors.New("invalid session decrypt key")
	}
	clear(decoded)
	return nil
}

// signOutMode distinguishes closing the window, logging out of the server session,
// and forgetting all local encrypted data for the current account (F-013).
type signOutMode int

const (
	signOutCloseWindow signOutMode = iota
	signOutLogoutOnly
	signOutForgetLocal
)

type signOutOptions struct {
	SessionPath      string
	ArchiveDir       string
	RemoveDataSecret string // optional sk token for CompleteRemoveData
}

type signOutResult struct {
	ServerLoggedOut   bool
	UsedLegacyLogout  bool
	RemovedDataCalled bool
	LocalSessionGone  bool
	LocalArchiveGone  bool
	Err               error
}

// performSignOut executes the exact cleanup semantics for F-013:
//   - signOutCloseWindow: keeps saved session and local encrypted archive untouched.
//   - signOutLogoutOnly: revokes server session (Logout -> LogoutV1 fallback) and clears
//     session file, preserving per-account encrypted archive unless forget is chosen.
//   - signOutForgetLocal: revokes server session, optionally calls CompleteRemoveData when
//     RemoveDataSecret is supplied, removes session file, and removes only this account's archive files.
func performSignOut(ctx context.Context, c *zalo.Client, mode signOutMode, opts signOutOptions) signOutResult {
	var res signOutResult
	if mode == signOutCloseWindow {
		return res
	}
	if c != nil && c.Auth != nil {
		if err := c.Auth.Logout(ctx); err == nil {
			res.ServerLoggedOut = true
		} else if ctx.Err() == nil {
			if v1Err := c.Auth.LogoutV1(ctx); v1Err == nil {
				res.ServerLoggedOut = true
				res.UsedLegacyLogout = true
			} else {
				res.Err = err
			}
		} else {
			res.Err = err
		}
		if mode == signOutForgetLocal && opts.RemoveDataSecret != "" {
			if _, err := c.Auth.CompleteRemoveData(ctx, opts.RemoveDataSecret); err == nil {
				res.RemovedDataCalled = true
			} else if res.Err == nil {
				res.Err = err
			}
		}
	}
	if opts.SessionPath != "" {
		if err := os.Remove(opts.SessionPath); err == nil || os.IsNotExist(err) {
			res.LocalSessionGone = true
		} else if res.Err == nil {
			res.Err = err
		}
	}
	if mode == signOutForgetLocal && opts.ArchiveDir != "" {
		if err := removeArchiveFiles(opts.ArchiveDir); err == nil {
			res.LocalArchiveGone = true
		} else if res.Err == nil {
			res.Err = err
		}
	}
	return res
}

// listenRunner abstracts (*zalo.Client).Listen for deterministic offline tests.
type listenRunner interface {
	Listen(context.Context) error
}

var errListenerAlreadyActive = errors.New("session listener already active")

// sessionListener enforces the T02 single-listener invariant: at most one
// active Listen goroutine may run per session at any time, and Stop always
// cancels and joins the running listener before returning.
type sessionListener struct {
	mu     sync.Mutex
	active bool
	cancel context.CancelFunc
	done   chan struct{}
	starts int
}

func (l *sessionListener) Start(parent context.Context, r listenRunner, onExit func(error)) error {
	if r == nil {
		return errors.New("missing listener runner")
	}
	l.mu.Lock()
	if l.active {
		l.mu.Unlock()
		return errListenerAlreadyActive
	}
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	l.active = true
	l.cancel = cancel
	l.done = done
	l.starts++
	l.mu.Unlock()

	go func() {
		defer close(done)
		err := r.Listen(ctx)
		cancel()
		l.mu.Lock()
		if l.done == done {
			l.active = false
			l.cancel = nil
		}
		l.mu.Unlock()
		if onExit != nil {
			onExit(err)
		}
	}()
	return nil
}

func (l *sessionListener) Stop() {
	l.mu.Lock()
	cancel := l.cancel
	done := l.done
	l.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
}

func (l *sessionListener) Active() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.active
}

func (l *sessionListener) StartCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.starts
}

// startClientListener wires a single Client.Listen plus Dispatcher.OnError
// classification so revoked/expired sessions trigger an explicit relogin path
// instead of staying in a fake live mode.
func startClientListener(parent context.Context, c *zalo.Client, onSessionRevoked func(authFailure), onDisconnect func()) (*sessionListener, func(), error) {
	if c == nil {
		return nil, func() {}, zalo.ErrNotAuthenticated
	}
	return startListenerWithHandle(parent, c, c.Handle, onSessionRevoked, onDisconnect)
}

func startListenerWithHandle(parent context.Context, runner listenRunner, handle *zalo.Dispatcher, onSessionRevoked func(authFailure), onDisconnect func()) (*sessionListener, func(), error) {
	if runner == nil {
		return nil, func() {}, zalo.ErrNotAuthenticated
	}
	var once sync.Once
	triggerRevoked := func(f authFailure) {
		if onSessionRevoked != nil {
			once.Do(func() { onSessionRevoked(f) })
		}
	}
	unsubErr := func() {}
	if handle != nil {
		unsubErr = handle.OnError(func(_ context.Context, err error) {
			if f := classifyAuthError(err); f.RequiresRelogin {
				triggerRevoked(f)
			}
		})
	}
	l := &sessionListener{}
	err := l.Start(parent, runner, func(listenErr error) {
		if listenErr == nil || parent.Err() != nil {
			return
		}
		f := classifyAuthError(listenErr)
		if f.RequiresRelogin {
			triggerRevoked(f)
			return
		}
		if onDisconnect != nil {
			onDisconnect()
		}
	})
	if err != nil {
		unsubErr()
		return nil, func() {}, err
	}
	cleanup := func() {
		unsubErr()
		l.Stop()
	}
	return l, cleanup, nil
}

// activeDeviceView represents a linked device returned by AuthService.ListActiveDevices
// with local device matching for F-011 device/session management panels.
type activeDeviceView struct {
	DeviceName  string
	Platform    string
	LoginTime   int64
	SessionInfo string
	IsCurrent   bool
	Raw         json.RawMessage
}

// sessionController provides explicit, user-driven wrappers over T02 AuthService APIs
// (F-008..F-013). None of these methods are invoked automatically at startup.
type sessionController struct {
	c *zalo.Client
}

func newSessionController(c *zalo.Client) sessionController {
	return sessionController{c: c}
}

func (s sessionController) RestoreSnapshot(ctx context.Context, snap zalo.SessionSnapshot) error {
	if s.c == nil || s.c.Auth == nil {
		return zalo.ErrNotAuthenticated
	}
	if err := validateSessionSnapshot(snap); err != nil {
		return err
	}
	return s.c.Auth.LoginSession(ctx, snap)
}

func (s sessionController) Refresh(ctx context.Context) authFailure {
	if s.c == nil || s.c.Auth == nil {
		return classifyAuthError(zalo.ErrNotAuthenticated)
	}
	return classifyAuthError(s.c.Auth.RefreshSession(ctx))
}

func (s sessionController) ServerInfo(ctx context.Context) (json.RawMessage, authFailure) {
	if s.c == nil || s.c.Auth == nil {
		return nil, classifyAuthError(zalo.ErrNotAuthenticated)
	}
	raw, err := s.c.Auth.GetServerInfo(ctx)
	return raw, classifyAuthError(err)
}

func (s sessionController) LoginInfo(ctx context.Context) (json.RawMessage, authFailure) {
	if s.c == nil || s.c.Auth == nil {
		return nil, classifyAuthError(zalo.ErrNotAuthenticated)
	}
	raw, err := s.c.Auth.GetLoginInfo(ctx)
	return raw, classifyAuthError(err)
}

func (s sessionController) HasNewMessages(ctx context.Context, viewerKey string) (json.RawMessage, authFailure) {
	if s.c == nil || s.c.Auth == nil {
		return nil, classifyAuthError(zalo.ErrNotAuthenticated)
	}
	raw, err := s.c.Auth.HasNewMsg(ctx, viewerKey)
	return raw, classifyAuthError(err)
}

func (s sessionController) ActiveDevices(ctx context.Context) ([]activeDeviceView, authFailure) {
	if s.c == nil || s.c.Auth == nil {
		return nil, classifyAuthError(zalo.ErrNotAuthenticated)
	}
	devices, err := s.c.Auth.ListActiveDevices(ctx)
	if err != nil {
		return nil, classifyAuthError(err)
	}
	snap := s.c.Session()
	out := make([]activeDeviceView, 0, len(devices))
	for _, d := range devices {
		isCur := false
		if snap.IMEI != "" && (strings.Contains(d.SessionInfo, snap.IMEI) || strings.Contains(string(d.Raw), snap.IMEI)) {
			isCur = true
		} else if snap.ComputerName != "" && strings.EqualFold(strings.TrimSpace(d.DeviceName), strings.TrimSpace(snap.ComputerName)) {
			isCur = true
		}
		out = append(out, activeDeviceView{
			DeviceName:  d.DeviceName,
			Platform:    d.Platform,
			LoginTime:   d.LoginTime,
			SessionInfo: d.SessionInfo,
			IsCurrent:   isCur,
			Raw:         d.Raw,
		})
	}
	return out, authFailure{}
}

func (s sessionController) HasPassword(ctx context.Context) (bool, authFailure) {
	if s.c == nil || s.c.Auth == nil {
		return false, classifyAuthError(zalo.ErrNotAuthenticated)
	}
	ok, err := s.c.Auth.CheckHasPassword(ctx)
	return ok, classifyAuthError(err)
}

func (s sessionController) UpdatePassword(ctx context.Context, currentPwd, newPwd string) authFailure {
	if s.c == nil || s.c.Auth == nil {
		return classifyAuthError(zalo.ErrNotAuthenticated)
	}
	if strings.TrimSpace(currentPwd) == "" || strings.TrimSpace(newPwd) == "" {
		return authFailure{Kind: authErrUnknown, UserMessage: "Vui lòng nhập đầy đủ mật khẩu hiện tại và mật khẩu mới."}
	}
	return classifyAuthError(s.c.Auth.UpdatePassword(ctx, currentPwd, newPwd))
}

func (s sessionController) Update2FA(ctx context.Context, settings map[string]any) (json.RawMessage, authFailure) {
	if s.c == nil || s.c.Auth == nil {
		return nil, classifyAuthError(zalo.ErrNotAuthenticated)
	}
	if len(settings) == 0 {
		return nil, authFailure{Kind: authErrUnknown, UserMessage: "Thiếu cấu hình xác thực 2 lớp."}
	}
	raw, err := s.c.Auth.Update2FA(ctx, settings)
	return raw, classifyAuthError(err)
}

func (s sessionController) GetCaptcha(ctx context.Context) (json.RawMessage, authFailure) {
	if s.c == nil || s.c.Auth == nil {
		return nil, classifyAuthError(zalo.ErrNotAuthenticated)
	}
	raw, err := s.c.Auth.GetCaptcha(ctx)
	return raw, classifyAuthError(err)
}

func (s sessionController) LoginPassword(ctx context.Context, req zalo.LoginPasswordReq) (json.RawMessage, authFailure) {
	if s.c == nil || s.c.Auth == nil {
		return nil, classifyAuthError(zalo.ErrNotAuthenticated)
	}
	if strings.TrimSpace(req.PhoneNumber) == "" || req.Password == "" {
		return nil, authFailure{Kind: authErrUnknown, UserMessage: "Vui lòng nhập số điện thoại và mật khẩu."}
	}
	raw, err := s.c.Auth.LoginPassword(ctx, req)
	return raw, classifyAuthError(err)
}

func (s sessionController) LoginEnterprise(ctx context.Context, req zalo.LoginEnterpriseReq) (json.RawMessage, authFailure) {
	if s.c == nil || s.c.Auth == nil {
		return nil, classifyAuthError(zalo.ErrNotAuthenticated)
	}
	if strings.TrimSpace(req.Email) == "" || req.Password == "" {
		return nil, authFailure{Kind: authErrUnknown, UserMessage: "Vui lòng nhập email doanh nghiệp và mật khẩu."}
	}
	raw, err := s.c.Auth.LoginEnterprise(ctx, req)
	return raw, classifyAuthError(err)
}

func (s sessionController) RequestLoginPopup(ctx context.Context, phone, iso string) (json.RawMessage, authFailure) {
	if s.c == nil || s.c.Auth == nil {
		return nil, classifyAuthError(zalo.ErrNotAuthenticated)
	}
	if strings.TrimSpace(phone) == "" {
		return nil, authFailure{Kind: authErrUnknown, UserMessage: "Vui lòng nhập số điện thoại."}
	}
	raw, err := s.c.Auth.RequestLoginPopupV2(ctx, phone, iso)
	return raw, classifyAuthError(err)
}

func (s sessionController) VerifyPhone(ctx context.Context, req zalo.VerifyPhoneReq) (json.RawMessage, authFailure) {
	if s.c == nil || s.c.Auth == nil {
		return nil, classifyAuthError(zalo.ErrNotAuthenticated)
	}
	if strings.TrimSpace(req.PhoneNumber) == "" {
		return nil, authFailure{Kind: authErrUnknown, UserMessage: "Vui lòng nhập số điện thoại cần xác minh."}
	}
	raw, err := s.c.Auth.VerifyPhone(ctx, req)
	return raw, classifyAuthError(err)
}

type otpChannel string

const (
	otpChannelSMS   otpChannel = "sms"
	otpChannelVoice otpChannel = "voice"
	otpChannelZalo  otpChannel = "zalo"
)

func (s sessionController) RequestActiveCode(ctx context.Context, channel otpChannel, req zalo.ActiveCodeReq) (json.RawMessage, authFailure) {
	if s.c == nil || s.c.Auth == nil {
		return nil, classifyAuthError(zalo.ErrNotAuthenticated)
	}
	if strings.TrimSpace(req.PhoneNumber) == "" {
		return nil, authFailure{Kind: authErrUnknown, UserMessage: "Vui lòng nhập số điện thoại nhận mã kích hoạt."}
	}
	var (
		raw json.RawMessage
		err error
	)
	switch channel {
	case otpChannelSMS:
		raw, err = s.c.Auth.GetActiveCodeSMS(ctx, req)
	case otpChannelVoice:
		raw, err = s.c.Auth.GetActiveCodeVoice(ctx, req)
	case otpChannelZalo:
		raw, err = s.c.Auth.GetActiveCodeZalo(ctx, req)
	default:
		return nil, authFailure{Kind: authErrUnknown, UserMessage: "Kênh nhận mã kích hoạt không hợp lệ."}
	}
	return raw, classifyAuthError(err)
}

func (s sessionController) ValidateActiveCode(ctx context.Context, req zalo.ValidateActiveCodeReq) (json.RawMessage, authFailure) {
	if s.c == nil || s.c.Auth == nil {
		return nil, classifyAuthError(zalo.ErrNotAuthenticated)
	}
	if strings.TrimSpace(req.PhoneNumber) == "" || strings.TrimSpace(req.OTPCode) == "" {
		return nil, authFailure{Kind: authErrUnknown, UserMessage: "Vui lòng nhập số điện thoại và mã OTP."}
	}
	raw, err := s.c.Auth.ValidateActiveCode(ctx, req)
	return raw, classifyAuthError(err)
}

func (s sessionController) SignUpWithPassword(ctx context.Context, req zalo.SignUpPasswordReq) (json.RawMessage, authFailure) {
	if s.c == nil || s.c.Auth == nil {
		return nil, classifyAuthError(zalo.ErrNotAuthenticated)
	}
	if strings.TrimSpace(req.PhoneNumber) == "" || req.Password == "" || strings.TrimSpace(req.SignUpToken) == "" {
		return nil, authFailure{Kind: authErrUnknown, UserMessage: "Thiếu thông tin đăng ký tài khoản."}
	}
	raw, err := s.c.Auth.SignUpWithPassword(ctx, req)
	return raw, classifyAuthError(err)
}

// requestedSignOutMode communicates user-initiated logout vs forget-local-data
// requests from Settings/Security sheets back to runLive cleanly.
var requestedSignOutMode atomic.Int32

func requestSessionLogout() {
	requestedSignOutMode.Store(int32(signOutLogoutOnly))
	exitRequested = true
}

func requestForgetLocalData() {
	requestedSignOutMode.Store(int32(signOutForgetLocal))
	exitRequested = true
}

func consumeSignOutMode(exitFlag bool) signOutMode {
	mode := signOutMode(requestedSignOutMode.Swap(int32(signOutCloseWindow)))
	if mode != signOutCloseWindow {
		return mode
	}
	// Never wipe encrypted local data implicitly; only explicit requestForgetLocalData()
	// triggers signOutForgetLocal. Bare exitFlag defaults safely to signOutLogoutOnly.
	if exitFlag {
		return signOutLogoutOnly
	}
	return signOutCloseWindow
}

// parseTwoFactorEnabled extracts live 2FA status from account settings keys.
func parseTwoFactorEnabled(snap accountSettingsSnapshot) (enabled bool, known bool) {
	for _, key := range []string{"two_factor_auth", "enable_2fa", "is_enable_2fa", "tfa", "two_factor"} {
		raw, ok := snap.Raw[key]
		if !ok || len(raw) == 0 {
			continue
		}
		if n, ok := desktopJSONInt64(raw); ok {
			return n != 0, true
		}
		var b bool
		if json.Unmarshal(raw, &b) == nil {
			return b, true
		}
	}
	return false, false
}

// openActiveDevicesSheet displays linked devices via AuthService.ListActiveDevices
// (F-011) and exposes explicit current-session logout vs forget-local-data actions (F-013).
func openActiveDevicesSheet(back func()) {
	d := newSheet("Thiết bị đã đăng nhập", back)
	d.status = "Đang tải danh sách thiết bị…"
	d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
		ctrl := newSessionController(c)
		devices, failure := ctrl.ActiveDevices(ctx)
		if failure.Kind != authErrNone {
			return func() {
				d.status = failure.UserMessage
			}, errors.New(failure.UserMessage)
		}
		return func() {
			d.rows = d.rows[:0]
			if len(devices) == 0 {
				d.status = "Chưa có thông tin thiết bị liên kết"
			} else {
				d.status = fmt.Sprintf("Có %d thiết bị đang hoạt động", len(devices))
			}
			for _, dev := range devices {
				title := strings.TrimSpace(dev.DeviceName)
				if title == "" {
					title = "Thiết bị Zalo"
				}
				if dev.IsCurrent {
					title += " (Thiết bị hiện tại)"
				}
				detail := strings.TrimSpace(dev.Platform)
				if dev.LoginTime > 0 {
					ts := dev.LoginTime
					if ts > 1_000_000_000_000 {
						ts /= 1000
					}
					when := time.Unix(ts, 0).Format("15:04 · 02/01/2006")
					if detail != "" {
						detail += " · " + when
					} else {
						detail = when
					}
				}
				d.add("tab-contact", title, detail, nil)
			}
			d.add("outline-refresh", "Tải lại danh sách", "", func() { openActiveDevicesSheet(back) })
			d.remove("Đăng xuất thiết bị này (giữ dữ liệu cục bộ)", func() {
				confirm("Đăng xuất", "Đăng xuất tài khoản khỏi máy này? Dữ liệu lịch sử mã hóa vẫn được giữ lại.", func() {
					requestSessionLogout()
				})
			})
			if remember {
				d.remove("Đăng xuất và xóa toàn bộ dữ liệu trên máy", func() {
					confirm("Quên dữ liệu trên máy", "Đăng xuất và xóa phiên, bản nháp và lịch sử mã hóa của tài khoản này trên máy?", func() {
						requestForgetLocalData()
					})
				})
			}
		}, nil
	})
}

// openAccountSecuritySheet exposes explicit user-driven T02 security & session controls
// (CheckHasPassword, UpdatePassword, live 2FA toggle + OTP, RefreshSession, ListActiveDevices).
func openAccountSecuritySheet(back func()) {
	d := newSheet("Bảo mật & Phiên đăng nhập", back)
	d.status = "Đang kiểm tra trạng thái bảo mật…"
	d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
		ctrl := newSessionController(c)
		hasPwd, failure := ctrl.HasPassword(ctx)
		var arch *archive
		if online != nil {
			arch = online.archive
		}
		_ = desktopOS.accountSettings.refresh(ctx, c, arch)
		snap := desktopOS.accountSettings.getSnapshot()
		twoFAOn, twoFAKnown := parseTwoFactorEnabled(snap)
		return func() {
			d.rows = d.rows[:0]
			if failure.Kind != authErrNone {
				d.status = failure.UserMessage
			} else if hasPwd {
				d.status = "Tài khoản đã thiết lập mật khẩu"
			} else {
				d.status = "Tài khoản chưa thiết lập mật khẩu"
			}
			d.add("tab-contact", "Thiết bị đã đăng nhập", "Xem các phiên đang hoạt động", func() {
				openActiveDevicesSheet(func() { openAccountSecuritySheet(back) })
			})
			d.add("icon-lock-24", "Đổi mật khẩu", "Cập nhật mật khẩu tài khoản Zalo", func() {
				promptUpdatePassword(func() { openAccountSecuritySheet(back) })
			})
			twoFATitle := "Bật xác thực 2 lớp (2FA)"
			twoFADetail := "Tăng cường bảo vệ khi đăng nhập thiết bị mới"
			nextEnable := 1
			if twoFAKnown && twoFAOn {
				twoFATitle = "Tắt xác thực 2 lớp (2FA)"
				twoFADetail = "Đang bật · Nhập mã OTP để tắt bảo mật 2 lớp"
				nextEnable = 0
			}
			d.add("icon-lock-24", twoFATitle, twoFADetail, func() {
				form(twoFATitle, "Nhập mã OTP xác thực (để trống nếu không yêu cầu)", "", "Xác nhận", func() { openAccountSecuritySheet(back) }, func(otp string) {
					s := newSheet("Đang cập nhật 2FA", func() { openAccountSecuritySheet(back) })
					s.async(true, func(ctx context.Context, c *zalo.Client) (func(), error) {
						payload := map[string]any{"enable": nextEnable}
						if trimmed := strings.TrimSpace(otp); trimmed != "" {
							payload["otp"] = trimmed
						}
						_, f := newSessionController(c).Update2FA(ctx, payload)
						if f.Kind != authErrNone {
							return func() { notice(f.UserMessage) }, errors.New(f.UserMessage)
						}
						return func() {
							notice("Đã cập nhật cài đặt xác thực 2 lớp")
							openAccountSecuritySheet(back)
						}, nil
					})
				})
			})
			d.add("icon-outline-sync", "Làm mới phiên đăng nhập", "Kiểm tra máy chủ và cập nhật khóa phiên", func() {
				d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
					ctrl := newSessionController(c)
					if _, f := ctrl.ServerInfo(ctx); f.Kind != authErrNone {
						return func() { notice(f.UserMessage) }, errors.New(f.UserMessage)
					}
					if f := ctrl.Refresh(ctx); f.Kind != authErrNone {
						return func() { notice(f.UserMessage) }, errors.New(f.UserMessage)
					}
					_, _ = ctrl.HasNewMessages(ctx, "")
					return func() { notice("Đã làm mới phiên thành công") }, nil
				})
			})
		}, nil
	})
}

func promptUpdatePassword(back func()) {
	f := form("Mật khẩu hiện tại", "Nhập mật khẩu hiện tại", "", "Tiếp tục", back, func(currentPwd string) {
		if strings.TrimSpace(currentPwd) == "" {
			notice("Vui lòng nhập mật khẩu hiện tại")
			return
		}
		f2 := form("Mật khẩu mới", "Nhập mật khẩu mới", "", "Cập nhật", back, func(newPwd string) {
			if strings.TrimSpace(newPwd) == "" {
				notice("Vui lòng nhập mật khẩu mới")
				return
			}
			s := newSheet("Đang cập nhật mật khẩu", back)
			s.async(true, func(ctx context.Context, c *zalo.Client) (func(), error) {
				res := newSessionController(c).UpdatePassword(ctx, currentPwd, newPwd)
				if res.Kind != authErrNone {
					return func() { s.status = res.UserMessage }, errors.New(res.UserMessage)
				}
				return func() {
					notice("Đã cập nhật mật khẩu")
					if back != nil {
						back()
					}
				}, nil
			})
		})
		f2.secret = true
	})
	f.secret = true
}

// runManualAuthAction executes explicit user-initiated pre-auth/OTP/password/enterprise
// flows (F-012). Never invoked automatically without explicit user submission.
type manualAuthRequest struct {
	Kind         string // "captcha", "login_password", "login_enterprise", "login_popup", "verify_phone", "otp_sms", "otp_voice", "otp_zalo", "validate_otp", "signup_password"
	Password     zalo.LoginPasswordReq
	Enterprise   zalo.LoginEnterpriseReq
	VerifyPhone  zalo.VerifyPhoneReq
	ActiveCode   zalo.ActiveCodeReq
	ValidateCode zalo.ValidateActiveCodeReq
	SignUp       zalo.SignUpPasswordReq
	Phone        string
	ISOCode      string
}

func runManualAuthAction(ctx context.Context, c *zalo.Client, req manualAuthRequest) (json.RawMessage, authFailure) {
	ctrl := newSessionController(c)
	switch req.Kind {
	case "captcha":
		return ctrl.GetCaptcha(ctx)
	case "login_password":
		return ctrl.LoginPassword(ctx, req.Password)
	case "login_enterprise":
		return ctrl.LoginEnterprise(ctx, req.Enterprise)
	case "login_popup":
		return ctrl.RequestLoginPopup(ctx, req.Phone, req.ISOCode)
	case "verify_phone":
		return ctrl.VerifyPhone(ctx, req.VerifyPhone)
	case "otp_sms":
		return ctrl.RequestActiveCode(ctx, otpChannelSMS, req.ActiveCode)
	case "otp_voice":
		return ctrl.RequestActiveCode(ctx, otpChannelVoice, req.ActiveCode)
	case "otp_zalo":
		return ctrl.RequestActiveCode(ctx, otpChannelZalo, req.ActiveCode)
	case "validate_otp":
		return ctrl.ValidateActiveCode(ctx, req.ValidateCode)
	case "signup_password":
		return ctrl.SignUpWithPassword(ctx, req.SignUp)
	default:
		return nil, authFailure{Kind: authErrUnknown, UserMessage: "Yêu cầu xác thực không hợp lệ."}
	}
}
