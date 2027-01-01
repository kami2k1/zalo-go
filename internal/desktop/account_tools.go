package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"net"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// myProfile is retired in Wave 5C; any remaining caller routes cleanly to the
// native 400px Self Profile modal (openSelfProfile).
func myProfile() {
	openSelfProfile()
}

func changeAvatar(i int) {
	d := sheet
	path, e := chooseFile(true)
	if e != nil {
		d.status = "Không mở được hộp chọn ảnh"
		return
	}
	if path == "" {
		return
	}
	a, e := inspectAttachment(path, true)
	if e != nil {
		d.status = "Chọn ảnh tối đa 8 MiB"
		return
	}
	title := "Đổi ảnh đại diện"
	var id model.ID
	oldAvt := profileAvatar
	back := openSelfProfile
	if i >= 0 {
		title = "Đổi ảnh nhóm"
		id = groups.rows[i].ID
		oldAvt = groups.rows[i].Avatar
		back = func() { groupOptions(i) }
	}
	detail := a.info.Name()
	if i >= 0 {
		detail += " · " + people[i].name
	}
	confirm(title, detail, func() {
		if sheet != d {
			return
		}
		d.async(true, func(ctx context.Context, c *zalo.Client) (func(), error) {
			b, err := a.read()
			if err != nil {
				return nil, err
			}
			defer clear(b)
			cfg, kind, err := image.DecodeConfig(bytes.NewReader(b))
			if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 8192 || cfg.Height > 8192 || kind != "jpeg" && kind != "png" {
				return nil, errors.New("unsupported profile picture")
			}
			var raw json.RawMessage
			if id != "" {
				raw, err = c.Group.UpdateAvatar(ctx, zalo.GroupAvatarUploadReq{GroupID: id, FileName: a.info.Name(), Content: b})
			} else {
				raw, err = c.Profile.UploadAvatar(ctx, zalo.UploadAvatarReq{FileName: a.info.Name(), Content: b})
			}
			if err != nil {
				return nil, err
			}
			newAvt := extractAvatarURL(raw)
			return func() {
				if id != "" {
					applyGroupAvatarChange(id, "", 0, oldAvt, newAvt)
				} else {
					applySelfAvatarChange("", oldAvt, newAvt)
				}
				dismissSheet()
				notice("Đã cập nhật")
				if back != nil {
					back()
				}
			}, nil
		})
	})
}

func avatarHistory() { avatarPage(0) }

func threadPrivacy(i int) {
	r := groups.rows[i]
	id := model.ID(strings.TrimPrefix(r.ID.String(), "u"))
	name := people[i].name
	again := func() { threadPrivacy(i) }
	d := newSheet("Quyền riêng tư · "+name, nil)
	d.add("icon-lock-24", "Ẩn cuộc trò chuyện", "Đưa cuộc trò chuyện vào danh sách ẩn trên tài khoản", func() { hideConversation(i, d) })
	d.add("outline-clock", "Tin nhắn tự xóa", "Đang tải…", func() {
		x := newSheet("Tin nhắn tự xóa", again)
		for _, v := range []struct {
			hours int64
			label string
		}{{0, "Tắt"}, {1, "1 giờ"}, {24, "1 ngày"}, {168, "7 ngày"}, {336, "14 ngày"}, {720, "30 ngày"}} {
			x.add("outline-clock", v.label, "", func() {
				writeAction(x, "Tin nhắn tự xóa", name+"\n"+v.label+" · Áp dụng cho cuộc trò chuyện", func(ctx context.Context, c *zalo.Client) error {
					_, e := c.Conv.UpdateAutoDelete(ctx, zalo.AutoDeleteReq{ThreadID: id, IsGroup: !r.Direct, TTL: v.hours * 3600000})
					return e
				}, again)
			})
		}
	})
	d.add("outline-share", "Chia sẻ tin nhắn", "Đang tải…", func() {
		x := newSheet("Chia sẻ tin nhắn", again)
		for _, block := range []bool{true, false} {
			label := "Chặn chia sẻ tin nhắn"
			if !block {
				label = "Cho phép chia sẻ tin nhắn"
			}
			x.add("outline-share", label, "", func() {
				writeAction(x, label, name, func(ctx context.Context, c *zalo.Client) error {
					_, e := c.Conv.UpdateBlockSharing(ctx, zalo.BlockSharingReq{ThreadID: id, IsGroup: !r.Direct, Enabled: block})
					return e
				}, again)
			})
		}
	})
	d.add("icon-outline-sync", "Tải lại trạng thái", "", again)
	d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
		ttl, err1 := c.Conv.GetAutoDelete(ctx)
		share, err2 := c.Conv.GetBlockSharing(ctx)
		a, b := "Chưa tải được trạng thái", "Chưa tải được trạng thái"
		if v, ok := privacySetting(ttl, id, !r.Direct, "ttl"); err1 == nil && ok {
			switch {
			case v == 0:
				a = "Đang tắt"
			case v%86400000 == 0:
				a = fmt.Sprintf("Sau %d ngày", v/86400000)
			case v%3600000 == 0:
				a = fmt.Sprintf("Sau %d giờ", v/3600000)
			default:
				a = fmt.Sprintf("Sau %d phút", v/60000)
			}
		}
		if v, ok := privacySetting(share, id, !r.Direct, "isEnabled"); err2 == nil && ok {
			b = "Cho phép chia sẻ"
			if v != 0 {
				b = "Đang chặn chia sẻ"
			}
		}
		return func() { d.rows[1].detail = a; d.rows[2].detail = b }, nil
	})
}

func privacySetting(raw json.RawMessage, id model.ID, group bool, key string) (int64, bool) {
	var root object
	data := decodeObject(raw)
	if json.Unmarshal(data, &root) == nil {
		for _, k := range []string{"convers", "conversations", "items", "list"} {
			if root[k] != nil {
				data = root[k]
				break
			}
		}
	}
	var rows []object
	if json.Unmarshal(data, &rows) != nil || rows == nil {
		return 0, false
	}
	recognized := len(rows) == 0
	for _, r := range rows {
		dest := field(r, "destId", "threadId", "id")
		isGroup := string(r["isGroup"])
		if dest == "" || isGroup == "" {
			continue
		}
		recognized = true
		if dest != id.String() || (isGroup == "true" || field(r, "isGroup") == "1") != group {
			continue
		}
		switch string(r[key]) {
		case "true":
			return 1, true
		case "false":
			return 0, true
		case "":
			return 0, false
		}
		n, err := strconv.ParseInt(field(r, key), 10, 64)
		return n, err == nil && n >= 0
	}
	return 0, recognized
}

func decodeLabels(raw json.RawMessage) ([]model.Label, error) {
	data := decodeObject(raw)
	var body object
	if json.Unmarshal(data, &body) == nil {
		for _, k := range []string{"labelData", "labels", "items", "list"} {
			if len(body[k]) > 0 {
				data = decodeObject(body[k])
				break
			}
		}
	}
	var labels []model.Label
	e := json.Unmarshal(data, &labels)
	return labels, e
}

func accountLabels(i int) { manageAccountLabels(i) }

const (
	defaultTranslatePair         = "en:vi"
	msgBlockSharingActionBlocked = "Trò chuyện này đã bật Chặn chia sẻ"
)

func acctToolNormalizeTranslateLang(code string) string {
	switch strings.ToLower(strings.TrimSpace(code)) {
	case "vi", "vn":
		return "vi"
	case "en":
		return "en"
	case "zh", "zh-cn", "zh-hans":
		return "zh-hans"
	case "zh-tw", "zh-hant":
		return "zh-hant"
	case "ko", "kr":
		return "ko"
	default:
		return ""
	}
}

// isValidTranslatePair enforces exact Zalo PC supported translation pairs
// (compact-app-pc.pretty.js:486349-486354: {en, zh-hans, ko} <-> vi; zh-hant normalizes to zh-hans).
func isValidTranslatePair(src, dst string) bool {
	s := acctToolNormalizeTranslateLang(src)
	if strings.TrimSpace(src) != "" && s == "" {
		return false
	}
	d := acctToolNormalizeTranslateLang(dst)
	if s == "zh-hant" {
		s = "zh-hans"
	}
	if d == "zh-hant" {
		d = "zh-hans"
	}
	if d == "" {
		return false
	}
	if s == "" {
		return d == "vi" || d == "en" || d == "zh-hans" || d == "ko"
	}
	switch s + ":" + d {
	case "en:vi", "zh-hans:vi", "ko:vi", "vi:en", "vi:zh-hans", "vi:ko":
		return true
	default:
		return false
	}
}

// checkTranslateAllowedForThread blocks translation when the conversation has BlockSharing enabled
// (compact-app-pc.pretty.js:486410 STR_BLOCK_SHARING_ACTION_BLOCKED).
func checkTranslateAllowedForThread(ctx context.Context, c *zalo.Client, threadID model.ID, isGroup bool) accountToolError {
	if c == nil || threadID.IsEmpty() {
		return accountToolError{}
	}
	id := model.ID(strings.TrimPrefix(threadID.String(), "u"))
	if isGroup {
		id = model.ID(threadID.StripGroupPrefix())
	}
	share, err := c.Conv.GetBlockSharing(ctx)
	if err != nil {
		return accountToolError{}
	}
	if v, ok := privacySetting(share, id, isGroup, "isEnabled"); ok && v != 0 {
		return accountToolError{
			Kind:        toolErrBusinessRequired,
			UserMessage: msgBlockSharingActionBlocked,
		}
	}
	return accountToolError{}
}

func translateMenu(text string) {
	d := newSheet("Dịch tin nhắn", nil)
	var threadID model.ID
	var isGroup bool
	if groups != nil && selected >= 0 && selected < len(groups.rows) {
		r := groups.rows[selected]
		threadID = r.ID
		isGroup = !r.Direct
	}
	for _, lang := range []struct{ code, label string }{
		{"vi", "Tiếng Việt"},
		{"en", "Tiếng Anh"},
		{"zh-hans", "Tiếng Trung"},
		{"ko", "Tiếng Hàn"},
	} {
		lang := lang
		d.add("outline-text-file", lang.label, "", func() {
			if !isValidTranslatePair("", lang.code) {
				d.status = "Ngôn ngữ dịch không được hỗ trợ."
				return
			}
			confirm("Dịch tin nhắn", "Gửi nội dung tin nhắn này đến dịch vụ dịch của Zalo để dịch sang "+lang.label+"?", func() {
				d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
					if blocked := checkTranslateAllowedForThread(ctx, c, threadID, isGroup); !blocked.IsZero() {
						return func() { d.status = blocked.UserMessage }, nil
					}
					raw, e := c.Translate.Manual(ctx, text, "", lang.code)
					if e != nil {
						ae := classifyAccountToolError(e)
						return func() { d.status = ae.UserMessage }, nil
					}
					var obj object
					_ = json.Unmarshal(decodeObject(raw), &obj)
					value := field(obj, "translatedText", "translation", "transText", "text")
					for _, k := range []string{"msg", "result", "transMsg", "translatedMsg"} {
						var nested object
						if value == "" && json.Unmarshal(obj[k], &nested) == nil {
							value = field(nested, "translatedText", "text", "translation")
						}
					}
					if value == "" {
						return func() { d.status = "Không có kết quả dịch. Vui lòng thử lại." }, nil
					}
					return func() {
						x := newSheet(lang.label, func() { translateMenu(text) })
						x.add("outline-search", "Xem bản dịch", value, func() { confirm("Bản dịch", value, nil) })
						x.add("outline-copy", "Sao chép", "", func() { copyText(value) })
						confirm("Bản dịch", value, nil)
					}, nil
				})
			})
		})
	}
}

// ============================================================================
// Permission & Service-Tier Error Classification (T14: F-108, F-112, Account Tools)
// ============================================================================

type accountToolErrKind int

const (
	toolErrNone accountToolErrKind = iota
	toolErrBusinessRequired
	toolErrSessionExpired
	toolErrRateLimited
	toolErrDuplicate
	toolErrValidation
	toolErrNotFound
	toolErrUpToDate
	toolErrNetwork
	toolErrServer
)

func (k accountToolErrKind) String() string {
	switch k {
	case toolErrNone:
		return "none"
	case toolErrBusinessRequired:
		return "business_required"
	case toolErrSessionExpired:
		return "session_expired"
	case toolErrRateLimited:
		return "rate_limited"
	case toolErrDuplicate:
		return "duplicate"
	case toolErrValidation:
		return "validation"
	case toolErrNotFound:
		return "not_found"
	case toolErrUpToDate:
		return "up_to_date"
	case toolErrNetwork:
		return "network"
	case toolErrServer:
		return "server"
	default:
		return "unknown"
	}
}

type accountToolError struct {
	Kind        accountToolErrKind
	Code        int
	ServiceCode int
	UserMessage string
	Raw         error
}

func (e accountToolError) IsZero() bool          { return e.Kind == toolErrNone }
func (e accountToolError) IsBusinessGated() bool { return e.Kind == toolErrBusinessRequired }
func (e accountToolError) IsNetwork() bool       { return e.Kind == toolErrNetwork }
func (e accountToolError) IsRetryable() bool {
	return e.Kind == toolErrNetwork || e.Kind == toolErrRateLimited || e.Kind == toolErrServer
}
func (e accountToolError) Error() string {
	if e.UserMessage != "" {
		return e.UserMessage
	}
	if e.Raw != nil {
		return e.Raw.Error()
	}
	return ""
}

const (
	// Upstream Zalo PC error codes from compact-app-pc.pretty.js (cDR2 / QuickMsg / Transfer / Translate).
	zaloErrMissingParams        = 111
	zaloErrUndefined            = 112
	zaloErrInvalidParams        = 114
	zaloErrNotFound             = 212
	zaloErrUpToDate             = 265
	zaloErrServerOutDate        = 266
	zaloErrTranslateThreadLimit = 277
	zaloErrHTTPUnauthorized     = 401
	zaloErrHTTPForbidden        = 403
	zaloErrHTTPRateLimited      = 429
	zaloErrSessionExpired       = 604
	zaloErrQuickMsgDuplicate    = 820
	zaloErrZCloudNotSupported   = 835

	msgBusinessTierUnavailable = "Tính năng chỉ dành cho tài khoản Zalo Business hoặc tài khoản được hỗ trợ. Vui lòng kiểm tra thông tin gói Business của bạn."
	msgNetworkConnectionError  = "Không có mạng, vui lòng kiểm tra lại kết nối và thử lại"
	msgSessionExpiredError     = "Phiên đăng nhập đã hết hạn. Vui lòng đăng nhập lại."
	msgRateLimitError          = "Thao tác quá nhanh. Vui lòng thử lại sau."
	msgGenericServerError      = "Có lỗi xảy ra. Vui lòng thử lại."
)

// parseLocalizedAPIErrorMessage extracts the Vietnamese (or English fallback) text
// when Zalo returns a JSON map inside error_message, matching compact-app-pc.pretty.js:267963.
func parseLocalizedAPIErrorMessage(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if strings.HasPrefix(raw, "{") {
		var m map[string]string
		if json.Unmarshal([]byte(raw), &m) == nil {
			for _, k := range []string{"vi", "vn", "en"} {
				if v := strings.TrimSpace(m[k]); v != "" {
					return v
				}
			}
		}
	}
	return raw
}

func looksLikeBusinessGatingText(s string) bool {
	if s == "" {
		return false
	}
	f := searchFold(s)
	for _, kw := range []string{
		"business", "zbusiness", "goi business", "nang cap", "upgrade",
		"khong co quyen", "khong du quyen", "chua duoc ho tro", "khong ho tro",
		"not support", "unsupported", "not compatible", "permission denied",
		"no permission", "forbidden", "feature disabled", "feature unavailable",
		"khong kha dung cho tai khoan", "chi danh cho tai khoan",
	} {
		if strings.Contains(f, kw) {
			return true
		}
	}
	return false
}

func looksLikeNetworkErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return true
	}
	low := strings.ToLower(err.Error())
	for _, kw := range []string{
		"err_no_network", "err_connection_timed_out", "network error",
		"connection refused", "connection reset", "no such host",
		"i/o timeout", "context deadline", "dial tcp", "tls:",
		"broken pipe", "eof", "unreachable", "offline",
	} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

func isBusinessGatingAPICode(code int) bool {
	switch code {
	case zaloErrHTTPForbidden,
		821, 822, 823, // business / quick-message tier or feature disabled codes
		zaloErrZCloudNotSupported, // 835: ZCloud / AI feature not supported for account tier
		1004, 1005,                // zBusiness package / permission denied codes
		2001, 2002, 2003, 2004, 2005,
		12001, 12002, 12003,
		15310, 15311: // transfer feature disabled / permission denied
		return true
	default:
		return false
	}
}

func acctToolHasNonASCII(s string) bool {
	for _, r := range s {
		if r > unicode.MaxASCII {
			return true
		}
	}
	return false
}

func classifyAccountToolError(err error) accountToolError {
	if err == nil {
		return accountToolError{Kind: toolErrNone}
	}
	var already accountToolError
	if errors.As(err, &already) && already.Kind != toolErrNone {
		return already
	}
	if errors.Is(err, errTransferConfirmRequired) || errors.Is(err, errCannotDeleteDefaultBank) {
		return accountToolError{Kind: toolErrValidation, UserMessage: friendlyErrorVN(err, "Vui lòng kiểm tra lại thông tin"), Raw: err}
	}
	var apiErr *zalo.APIError
	if errors.As(err, &apiErr) {
		loc := parseLocalizedAPIErrorMessage(apiErr.Message)
		switch {
		case apiErr.ErrorCode == zaloErrNotFound:
			msg := loc
			if msg == "" {
				msg = "Không tìm thấy dữ liệu"
			}
			return accountToolError{Kind: toolErrNotFound, Code: apiErr.ErrorCode, ServiceCode: apiErr.ServiceCode, UserMessage: msg, Raw: err}
		case apiErr.ErrorCode == zaloErrUpToDate || apiErr.ErrorCode == zaloErrServerOutDate:
			return accountToolError{Kind: toolErrUpToDate, Code: apiErr.ErrorCode, ServiceCode: apiErr.ServiceCode, UserMessage: loc, Raw: err}
		case apiErr.ErrorCode == zaloErrQuickMsgDuplicate:
			msg := loc
			if msg == "" {
				msg = "Phím tắt đã được sử dụng"
			}
			return accountToolError{Kind: toolErrDuplicate, Code: apiErr.ErrorCode, ServiceCode: apiErr.ServiceCode, UserMessage: msg, Raw: err}
		case apiErr.ErrorCode == zaloErrSessionExpired || apiErr.ErrorCode == zaloErrHTTPUnauthorized || errors.Is(err, zalo.ErrSessionExpired) || errors.Is(err, zalo.ErrNotAuthenticated):
			return accountToolError{Kind: toolErrSessionExpired, Code: apiErr.ErrorCode, ServiceCode: apiErr.ServiceCode, UserMessage: msgSessionExpiredError, Raw: err}
		case apiErr.ErrorCode == zaloErrUndefined || apiErr.ErrorCode == zalo.CodeRateLimitExceeded || apiErr.ErrorCode == zaloErrHTTPRateLimited || errors.Is(err, zalo.ErrRateLimited):
			return accountToolError{Kind: toolErrRateLimited, Code: apiErr.ErrorCode, ServiceCode: apiErr.ServiceCode, UserMessage: msgRateLimitError, Raw: err}
		case isBusinessGatingAPICode(apiErr.ErrorCode) || errors.Is(err, zalo.ErrUnsupportedOperation) || looksLikeBusinessGatingText(loc):
			msg := msgBusinessTierUnavailable
			if loc != "" && looksLikeBusinessGatingText(loc) && acctToolHasNonASCII(loc) && len([]rune(loc)) <= 220 {
				msg = loc
			}
			return accountToolError{Kind: toolErrBusinessRequired, Code: apiErr.ErrorCode, ServiceCode: apiErr.ServiceCode, UserMessage: msg, Raw: err}
		case apiErr.ErrorCode == zaloErrInvalidParams || apiErr.ErrorCode == zaloErrMissingParams || apiErr.ErrorCode == zaloErrTranslateThreadLimit:
			msg := loc
			if msg == "" {
				if apiErr.ErrorCode == zaloErrTranslateThreadLimit {
					msg = "Đã đạt giới hạn cuộc trò chuyện dịch tự động."
				} else {
					msg = "Dữ liệu không hợp lệ. Vui lòng kiểm tra lại."
				}
			}
			return accountToolError{Kind: toolErrValidation, Code: apiErr.ErrorCode, ServiceCode: apiErr.ServiceCode, UserMessage: msg, Raw: err}
		default:
			msg := loc
			if msg == "" {
				msg = msgGenericServerError
			}
			return accountToolError{Kind: toolErrServer, Code: apiErr.ErrorCode, ServiceCode: apiErr.ServiceCode, UserMessage: msg, Raw: err}
		}
	}
	if errors.Is(err, zalo.ErrUnsupportedOperation) || looksLikeBusinessGatingText(err.Error()) {
		return accountToolError{Kind: toolErrBusinessRequired, UserMessage: msgBusinessTierUnavailable, Raw: err}
	}
	if errors.Is(err, zalo.ErrNotAuthenticated) || errors.Is(err, zalo.ErrSessionExpired) {
		return accountToolError{Kind: toolErrSessionExpired, UserMessage: msgSessionExpiredError, Raw: err}
	}
	if errors.Is(err, zalo.ErrRateLimited) {
		return accountToolError{Kind: toolErrRateLimited, UserMessage: msgRateLimitError, Raw: err}
	}
	if looksLikeNetworkErr(err) {
		return accountToolError{Kind: toolErrNetwork, UserMessage: msgNetworkConnectionError, Raw: err}
	}
	if strings.Contains(strings.ToLower(err.Error()), "service is unavailable") {
		return accountToolError{Kind: toolErrSessionExpired, UserMessage: "Cần kết nối tài khoản để sử dụng tính năng này.", Raw: err}
	}
	return accountToolError{Kind: toolErrServer, UserMessage: msgGenericServerError, Raw: err}
}

// ============================================================================
// Per-Account Cached State Store for Quick Messages & Transfer Accounts
// ============================================================================

type accountToolLoadStatus int

const (
	toolStateUnloaded accountToolLoadStatus = iota
	toolStateLoading
	toolStateReady
	toolStateEmpty
	toolStateError
	toolStateBusinessGated
	toolStateOffline
)

func (s accountToolLoadStatus) String() string {
	switch s {
	case toolStateUnloaded:
		return "unloaded"
	case toolStateLoading:
		return "loading"
	case toolStateReady:
		return "ready"
	case toolStateEmpty:
		return "empty"
	case toolStateError:
		return "error"
	case toolStateBusinessGated:
		return "business_gated"
	case toolStateOffline:
		return "offline"
	default:
		return "unknown"
	}
}

type accountToolsManager struct {
	mu                       sync.RWMutex
	accountKey               string
	quickStatus              accountToolLoadStatus
	quickSnap                quickMsgSnapshot
	quickErr                 accountToolError
	quickSlashSuppressedText string
	transferStatus           accountToolLoadStatus
	transferSnap             transferSnapshot
	transferErr              accountToolError
	transferSeq              atomic.Int64
}

var accountTools accountToolsManager

func resetAccountToolsCache() {
	accountTools.mu.Lock()
	accountTools.accountKey = ""
	accountTools.quickStatus = toolStateUnloaded
	accountTools.quickSnap = quickMsgSnapshot{}
	accountTools.quickErr = accountToolError{}
	accountTools.quickSlashSuppressedText = ""
	accountTools.transferStatus = toolStateUnloaded
	accountTools.transferSnap = transferSnapshot{}
	accountTools.transferErr = accountToolError{}
	accountTools.mu.Unlock()
}

func (m *accountToolsManager) ensureAccountLocked(key string) {
	if m.accountKey == key {
		return
	}
	m.accountKey = key
	m.quickStatus = toolStateUnloaded
	m.quickSnap = quickMsgSnapshot{}
	m.quickErr = accountToolError{}
	m.quickSlashSuppressedText = ""
	m.transferStatus = toolStateUnloaded
	m.transferSnap = transferSnapshot{}
	m.transferErr = accountToolError{}
}

func activeAccountToolsKey(c *zalo.Client) string {
	if c != nil && !c.SelfID().IsEmpty() {
		return "live:" + c.SelfID().String()
	}
	if online != nil && online.c != nil && !online.c.SelfID().IsEmpty() {
		return "live:" + online.c.SelfID().String()
	}
	if local != nil {
		return "sample"
	}
	return ""
}

// preloadAccountTools hydrates persisted per-account Quick Messages and Transfer
// accounts on startup/reopen and synchronizes fresh copies from core services.
func preloadAccountTools(ctx context.Context, c *zalo.Client, arch *archive) (quickMsgSnapshot, transferSnapshot, accountToolError, accountToolError) {
	qSnap, qErr := syncQuickMessages(ctx, c, arch, false)
	tSnap, tErr := syncTransferAccounts(ctx, c, arch)
	return qSnap, tSnap, qErr, tErr
}

// ============================================================================
// F-108: Quick Messages (Tin nhắn nhanh) — Exact Zalo PC Flows & UI
// ============================================================================

const (
	quickMsgMaxKeywordLen  = 20
	quickMsgMaxContentLen  = 2800
	quickMsgDefaultLimit   = 50
	quickMsgMaxPhotoBytes  = 10 << 20 // 10 MB per Zalo PC quick_message.max_a_photo_size
	quickMsgSearchDebounce = 200 * time.Millisecond
	quickMsgPrefKey        = "quick-messages-v1"
	quickMsgSamplePrefKey  = "quick-messages-sample-v1"
)

// quickMsgMediaItem matches the exact Zalo PC quick message media wire schema
// (compact-app-pc.pretty.js:707303-707319).
type quickMsgMediaItem struct {
	Type         int    `json:"type"`
	PhotoID      int64  `json:"photoId,omitempty"`
	Title        string `json:"title,omitempty"`
	Width        int    `json:"width,omitempty"`
	Height       int    `json:"height,omitempty"`
	PreviewThumb string `json:"previewThumb,omitempty"`
	RawURL       string `json:"rawUrl,omitempty"`
	ThumbURL     string `json:"thumbUrl,omitempty"`
	NormalURL    string `json:"normalUrl,omitempty"`
	HDURL        string `json:"hdUrl,omitempty"`
	FileName     string `json:"fileName,omitempty"`
	Size         int64  `json:"size,omitempty"`
	MIME         string `json:"mimeType,omitempty"`
}

func (m quickMsgMediaItem) previewURL() string {
	for _, u := range []string{m.PreviewThumb, m.ThumbURL, m.NormalURL, m.HDURL, m.RawURL} {
		if mediaURL(u) {
			return u
		}
	}
	return ""
}

func (m quickMsgMediaItem) label() string {
	if m.FileName != "" {
		if m.Width > 0 && m.Height > 0 {
			return fmt.Sprintf("%s (%dx%d)", m.FileName, m.Width, m.Height)
		}
		return m.FileName
	}
	if m.Title != "" {
		return m.Title
	}
	if m.Width > 0 && m.Height > 0 {
		return fmt.Sprintf("Ảnh đính kèm (%dx%d)", m.Width, m.Height)
	}
	return "Ảnh đính kèm"
}

type quickMsgMedia struct {
	Items []quickMsgMediaItem `json:"items"`
}

type quickMsgItem struct {
	ID        int            `json:"id"`
	Keyword   string         `json:"keyword"`
	Text      string         `json:"text"`
	Params    string         `json:"params,omitempty"`
	Type      int            `json:"type"`
	Media     *quickMsgMedia `json:"media,omitempty"`
	Version   int            `json:"version,omitempty"`
	UpdatedAt int64          `json:"updatedAt,omitempty"`
}

func (q quickMsgItem) hasMedia() bool {
	return q.Media != nil && len(q.Media.Items) > 0
}

func (q quickMsgItem) firstMedia() *quickMsgMediaItem {
	if !q.hasMedia() {
		return nil
	}
	cp := q.Media.Items[0]
	return &cp
}

func (q quickMsgItem) clone() quickMsgItem {
	cp := q
	if q.Media != nil {
		cp.Media = &quickMsgMedia{Items: slices.Clone(q.Media.Items)}
	}
	return cp
}

type quickMsgSnapshot struct {
	AccountID  model.ID       `json:"accountId,omitempty"`
	Version    int            `json:"version"`
	Limit      int            `json:"limit,omitempty"`
	LastSyncMS int64          `json:"lastSyncMs,omitempty"`
	Items      []quickMsgItem `json:"items"`
}

func (s quickMsgSnapshot) clone() quickMsgSnapshot {
	cp := s
	if s.Items != nil {
		cp.Items = make([]quickMsgItem, len(s.Items))
		for i := range s.Items {
			cp.Items[i] = s.Items[i].clone()
		}
	}
	return cp
}

func (s quickMsgSnapshot) maxLimit() int {
	if s.Limit > 0 {
		return s.Limit
	}
	return quickMsgDefaultLimit
}

type quickMsgDraft struct {
	photo        *attachment // Kept only by this editor, never serialized into the template.
	ID           int
	Keyword      string
	Text         string
	Params       string
	Media        *quickMsgMedia
	RemovedMedia bool
}

func (d quickMsgDraft) hasMedia() bool {
	return !d.RemovedMedia && d.Media != nil && len(d.Media.Items) > 0
}

type quickMsgTrigger struct {
	Query     string
	StartByte int
	EndByte   int
	Token     string
}

func isASCIIAlnum(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
}

// normalizeQuickMsgKeyword enforces the exact Zalo PC keyword grammar
// (compact-app-pc.pretty.js:665289-665308, max_keyword_length: 20, ASCII letters/digits only).
func normalizeQuickMsgKeyword(raw string) (string, error) {
	k := strings.TrimSpace(raw)
	k = strings.TrimPrefix(k, "/")
	if k == "" {
		return "", errors.New("Vui lòng nhập phím tắt")
	}
	if utf8.RuneCountInString(k) > quickMsgMaxKeywordLen {
		return "", fmt.Errorf("Phím tắt tối đa %d ký tự", quickMsgMaxKeywordLen)
	}
	for _, r := range k {
		if !isASCIIAlnum(r) {
			return "", errors.New("Phím tắt chỉ gồm chữ cái và chữ số.")
		}
	}
	return k, nil
}

func validateQuickMsgDraft(d quickMsgDraft, existing []quickMsgItem, limit int) (quickMsgDraft, error) {
	kw, err := normalizeQuickMsgKeyword(d.Keyword)
	if err != nil {
		return d, err
	}
	d.Keyword = kw
	text := strings.ReplaceAll(strings.ReplaceAll(d.Text, "\r\n", "\n"), "\r", "\n")
	if !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return d, errors.New("Nội dung tin nhắn nhanh không hợp lệ")
	}
	if utf8.RuneCountInString(text) > quickMsgMaxContentLen {
		return d, fmt.Errorf("Nội dung tin nhắn nhanh tối đa %d ký tự", quickMsgMaxContentLen)
	}
	d.Text = strings.TrimSpace(text)
	if d.RemovedMedia {
		d.Media, d.photo = nil, nil
	}
	if strings.TrimSpace(d.Text) == "" && !d.hasMedia() {
		return d, errors.New("Nhập nội dung hoặc đính kèm ảnh")
	}
	for _, it := range existing {
		if d.ID > 0 && it.ID == d.ID {
			continue
		}
		if strings.EqualFold(it.Keyword, d.Keyword) {
			return d, errors.New("Phím tắt đã được sử dụng")
		}
	}
	if d.ID == 0 {
		if limit <= 0 {
			limit = quickMsgDefaultLimit
		}
		if len(existing) >= limit {
			return d, fmt.Errorf("Đạt giới hạn %d tin nhắn nhanh. Vui lòng xóa tin nhắn cũ để cập nhật tin nhắn mới.", limit)
		}
	}
	return d, nil
}

func buildQuickMsgReq(d quickMsgDraft) zalo.QuickMsgReq {
	req := zalo.QuickMsgReq{
		ItemID:  d.ID,
		Keyword: d.Keyword,
		Title:   d.Text,
		Type:    0,
	}
	if d.hasMedia() {
		req.Type = 1
		items := slices.Clone(d.Media.Items)
		for i := range items {
			// The composer can retain local metadata for labels. It is not
			// part of a saved quick-message photo.
			items[i].FileName, items[i].MIME, items[i].Size = "", "", 0
		}
		req.Media = &quickMsgMedia{Items: items}
	}
	return req
}

func parseQuickMsgMedia(raw json.RawMessage) *quickMsgMedia {
	data := decodeObject(raw)
	if len(data) == 0 || bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return nil
	}
	var items []quickMsgMediaItem
	var wrap struct {
		Items []json.RawMessage `json:"items"`
	}
	var rawList []json.RawMessage
	if json.Unmarshal(data, &wrap) == nil && len(wrap.Items) > 0 {
		rawList = wrap.Items
	} else if json.Unmarshal(data, &rawList) != nil || len(rawList) == 0 {
		var single object
		if json.Unmarshal(data, &single) == nil && len(single) > 0 {
			if field(single, "thumbUrl", "normalUrl", "hdUrl", "rawUrl", "previewThumb", "photoId", "fileName") != "" {
				rawList = []json.RawMessage{data}
			}
		}
	}
	for _, entry := range rawList {
		var obj object
		if json.Unmarshal(decodeObject(entry), &obj) != nil || len(obj) == 0 {
			continue
		}
		mi := quickMsgMediaItem{
			Type:         int(boardNumber(obj, "type", 0)),
			PhotoID:      boardNumber(obj, "photoId", boardNumber(obj, "photo_id", 0)),
			Title:        field(obj, "title", "desc", "description"),
			Width:        int(boardNumber(obj, "width", boardNumber(obj, "w", 0))),
			Height:       int(boardNumber(obj, "height", boardNumber(obj, "h", 0))),
			PreviewThumb: field(obj, "previewThumb", "preview_thumb"),
			RawURL:       field(obj, "rawUrl", "raw_url"),
			ThumbURL:     field(obj, "thumbUrl", "thumb_url", "thumb"),
			NormalURL:    field(obj, "normalUrl", "normal_url", "url"),
			HDURL:        field(obj, "hdUrl", "hd_url", "oriUrl"),
			FileName:     field(obj, "fileName", "file_name", "name"),
			Size:         boardNumber(obj, "size", boardNumber(obj, "fileSize", 0)),
			MIME:         field(obj, "mimeType", "mime", "contentType"),
		}
		if mi.PhotoID == 0 && mi.ThumbURL == "" && mi.NormalURL == "" && mi.HDURL == "" && mi.RawURL == "" && mi.PreviewThumb == "" && mi.FileName == "" {
			continue
		}
		items = append(items, mi)
	}
	if len(items) == 0 {
		return nil
	}
	return &quickMsgMedia{Items: items}
}

func parseQuickMsgItemObject(m object) (quickMsgItem, bool) {
	if len(m) == 0 {
		return quickMsgItem{}, false
	}
	id := int(boardNumber(m, "id", boardNumber(m, "itemId", boardNumber(m, "item_id", 0))))
	keyword := strings.TrimPrefix(strings.TrimSpace(field(m, "keyword", "key")), "/")
	var text, params string
	if rawMsg := bytes.TrimSpace(m["message"]); len(rawMsg) > 0 && !bytes.Equal(rawMsg, []byte("null")) {
		var s string
		if json.Unmarshal(rawMsg, &s) == nil {
			trimmed := strings.TrimSpace(s)
			var msgObj object
			if strings.HasPrefix(trimmed, "{") && json.Unmarshal([]byte(trimmed), &msgObj) == nil && len(msgObj) > 0 {
				text = field(msgObj, "title", "text", "content", "message")
				params = field(msgObj, "params")
			} else {
				text = s
			}
		} else {
			var msgObj object
			if json.Unmarshal(decodeObject(rawMsg), &msgObj) == nil && len(msgObj) > 0 {
				text = field(msgObj, "title", "text", "content", "message")
				params = field(msgObj, "params")
			}
		}
	}
	if text == "" {
		text = field(m, "title", "content", "text")
	}
	media := parseQuickMsgMedia(m["media"])
	typ := int(boardNumber(m, "type", 0))
	if media != nil && len(media.Items) > 0 && typ == 0 {
		typ = 1
	}
	if keyword == "" && text == "" && media == nil {
		return quickMsgItem{}, false
	}
	ver := int(boardNumber(m, "version", 0))
	updated := boardNumber(m, "lastModified", boardNumber(m, "last_modified", boardNumber(m, "updatedAt", boardNumber(m, "updateTime", boardNumber(m, "createdTime", 0)))))
	return quickMsgItem{
		ID:        id,
		Keyword:   keyword,
		Text:      text,
		Params:    params,
		Type:      typ,
		Media:     media,
		Version:   ver,
		UpdatedAt: updated,
	}, true
}

func sortQuickMessages(items []quickMsgItem) {
	sort.SliceStable(items, func(i, j int) bool {
		ki, kj := strings.ToLower(items[i].Keyword), strings.ToLower(items[j].Keyword)
		if ki != kj {
			return ki < kj
		}
		return items[i].ID < items[j].ID
	})
}

func decodeQuickMsgList(raw json.RawMessage) ([]quickMsgItem, int, error) {
	data := decodeObject(raw)
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, 0, nil
	}
	var root object
	version := 0
	var rawRows []json.RawMessage
	if json.Unmarshal(data, &root) == nil && root != nil {
		version = int(boardNumber(root, "version", 0))
		foundKey := false
		for _, k := range []string{"items", "messages", "quickMessages", "quickMsgs", "list", "data"} {
			v := decodeObject(root[k])
			if len(v) == 0 || bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
				continue
			}
			if json.Unmarshal(v, &rawRows) == nil {
				foundKey = true
				break
			}
		}
		if !foundKey && len(root) > 0 {
			// Single object response or empty wrapper with only version.
			if _, ok := root["keyword"]; ok {
				rawRows = []json.RawMessage{data}
			}
		}
	} else if json.Unmarshal(data, &rawRows) != nil {
		return nil, 0, errors.New("invalid quick message list payload")
	}
	out := make([]quickMsgItem, 0, len(rawRows))
	seen := map[int]bool{}
	for _, entry := range rawRows {
		var m object
		if json.Unmarshal(decodeObject(entry), &m) != nil {
			continue
		}
		it, ok := parseQuickMsgItemObject(m)
		if !ok {
			continue
		}
		if it.Version > version {
			version = it.Version
		}
		if it.ID > 0 {
			if seen[it.ID] {
				continue
			}
			seen[it.ID] = true
		}
		out = append(out, it)
	}
	sortQuickMessages(out)
	return out, version, nil
}

func decodeQuickMsgMutation(raw json.RawMessage) (*quickMsgItem, []int, int) {
	data := decodeObject(raw)
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, nil, 0
	}
	var root object
	if json.Unmarshal(data, &root) != nil || root == nil {
		return nil, nil, 0
	}
	version := int(boardNumber(root, "version", 0))
	var deleted []int
	for _, k := range []string{"itemIds", "ids", "deletedIds"} {
		if rawIDs := decodeObject(root[k]); len(rawIDs) > 0 {
			var nums []int
			if json.Unmarshal(rawIDs, &nums) == nil && len(nums) > 0 {
				deleted = nums
				break
			}
			var strs []string
			if json.Unmarshal(rawIDs, &strs) == nil && len(strs) > 0 {
				for _, s := range strs {
					if n, err := strconv.Atoi(strings.TrimSpace(s)); err == nil && n > 0 {
						deleted = append(deleted, n)
					}
				}
				break
			}
		}
	}
	if itemRaw := decodeObject(root["item"]); len(itemRaw) > 0 {
		var obj object
		if json.Unmarshal(itemRaw, &obj) == nil {
			if it, ok := parseQuickMsgItemObject(obj); ok {
				if it.Version > version {
					version = it.Version
				}
				return &it, deleted, version
			}
		}
	}
	if itemsRaw := decodeObject(root["items"]); len(itemsRaw) > 0 {
		var arr []json.RawMessage
		if json.Unmarshal(itemsRaw, &arr) == nil && len(arr) > 0 {
			var obj object
			if json.Unmarshal(decodeObject(arr[0]), &obj) == nil {
				if it, ok := parseQuickMsgItemObject(obj); ok {
					if it.Version > version {
						version = it.Version
					}
					return &it, deleted, version
				}
			}
		}
	}
	if it, ok := parseQuickMsgItemObject(root); ok && (it.ID > 0 || it.Keyword != "") {
		if it.Version > version {
			version = it.Version
		}
		return &it, deleted, version
	}
	return nil, deleted, version
}

func inspectQuickMsgPhotoMeta(path string) (quickMsgMediaItem, error) {
	a, err := inspectAttachmentLimit(path, true, quickMsgMaxPhotoBytes)
	if err != nil {
		return quickMsgMediaItem{}, err
	}
	return quickMsgPhotoMetadata(a)
}

func quickMsgPhotoMetadata(a *attachment) (quickMsgMediaItem, error) {
	if a.info.Size() > quickMsgMaxPhotoBytes {
		return quickMsgMediaItem{}, fmt.Errorf("Kích thước ảnh vượt quá mức quy định (%d MB)", quickMsgMaxPhotoBytes>>20)
	}
	b, err := a.read()
	if err != nil {
		return quickMsgMediaItem{}, err
	}
	defer clear(b)
	cfg, kind, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 8192 || cfg.Height > 8192 || (kind != "jpeg" && kind != "png") {
		return quickMsgMediaItem{}, errors.New("Chỉ hỗ trợ ảnh JPEG hoặc PNG hợp lệ")
	}
	mime := "image/jpeg"
	if kind == "png" {
		mime = "image/png"
	}
	return quickMsgMediaItem{
		Type:     0,
		Title:    a.info.Name(),
		Width:    cfg.Width,
		Height:   cfg.Height,
		FileName: a.info.Name(),
		Size:     a.info.Size(),
		MIME:     mime,
	}, nil
}

// extractQuickMsgTrigger detects an active `/keyword` shortcut token immediately
// before cursorByte, matching Zalo PC's QM_Search trigger rules.
func extractQuickMsgTrigger(text string, cursorByte int) (quickMsgTrigger, bool) {
	if cursorByte < 0 {
		cursorByte = 0
	}
	if cursorByte > len(text) {
		cursorByte = len(text)
	}
	if cursorByte == 0 {
		return quickMsgTrigger{}, false
	}
	i := cursorByte
	for i > 0 {
		r, size := utf8.DecodeLastRuneInString(text[:i])
		if r == '/' {
			if i-size > 0 {
				prev, _ := utf8.DecodeLastRuneInString(text[:i-size])
				if !unicode.IsSpace(prev) {
					return quickMsgTrigger{}, false
				}
			}
			slashStart := i - size
			query := text[i:cursorByte]
			if utf8.RuneCountInString(query) > quickMsgMaxKeywordLen {
				return quickMsgTrigger{}, false
			}
			return quickMsgTrigger{
				Query:     query,
				StartByte: slashStart,
				EndByte:   cursorByte,
				Token:     text[slashStart:cursorByte],
			}, true
		}
		if !isASCIIAlnum(r) {
			return quickMsgTrigger{}, false
		}
		i -= size
	}
	return quickMsgTrigger{}, false
}

func suppressQuickMsgSlashFor(text string) {
	accountTools.mu.Lock()
	accountTools.quickSlashSuppressedText = text
	accountTools.mu.Unlock()
}

func clearQuickMsgSlashSuppression() {
	accountTools.mu.Lock()
	accountTools.quickSlashSuppressedText = ""
	accountTools.mu.Unlock()
}

// shouldTriggerQuickMsgSlash enforces Zalo PC's `/` trigger + post-insert suppression
// rule when the inserted quick-message body itself starts with `/` (pretty.js:286270).
func shouldTriggerQuickMsgSlash(text string, cursorByte int) (quickMsgTrigger, bool) {
	accountTools.mu.Lock()
	suppressed := accountTools.quickSlashSuppressedText
	if suppressed != "" {
		if text == suppressed {
			accountTools.mu.Unlock()
			return quickMsgTrigger{}, false
		}
		accountTools.quickSlashSuppressedText = ""
	}
	accountTools.mu.Unlock()
	return extractQuickMsgTrigger(text, cursorByte)
}

func matchQuickMessages(items []quickMsgItem, query string) []quickMsgItem {
	q := strings.TrimPrefix(strings.TrimSpace(query), "/")
	if q == "" {
		// Exact Zalo PC rule (compact-app-pc.pretty.js:264240-264248):
		// bare "/" sorts suggestions by lastModified (UpdatedAt) descending.
		out := make([]quickMsgItem, len(items))
		for i := range items {
			out[i] = items[i].clone()
		}
		sort.SliceStable(out, func(i, j int) bool {
			if out[i].UpdatedAt != out[j].UpdatedAt {
				return out[i].UpdatedAt > out[j].UpdatedAt
			}
			ki, kj := strings.ToLower(out[i].Keyword), strings.ToLower(out[j].Keyword)
			if ki != kj {
				return ki < kj
			}
			return out[i].ID < out[j].ID
		})
		return out
	}
	lowerQ := strings.ToLower(q)
	foldedQ := searchFold(q)
	type scored struct {
		item  quickMsgItem
		score int
	}
	var hits []scored
	for _, it := range items {
		lk := strings.ToLower(it.Keyword)
		score := 0
		switch {
		case lk == lowerQ:
			score = 4
		case strings.HasPrefix(lk, lowerQ):
			score = 3
		case strings.Contains(lk, lowerQ):
			score = 2
		case foldedQ != "" && strings.Contains(searchFold(it.Text), foldedQ):
			score = 1
		}
		if score > 0 {
			hits = append(hits, scored{item: it.clone(), score: score})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].score != hits[j].score {
			return hits[i].score > hits[j].score
		}
		ki, kj := strings.ToLower(hits[i].item.Keyword), strings.ToLower(hits[j].item.Keyword)
		if ki != kj {
			return ki < kj
		}
		return hits[i].item.ID < hits[j].item.ID
	})
	out := make([]quickMsgItem, len(hits))
	for i := range hits {
		out[i] = hits[i].item
	}
	return out
}

// applyQuickMsgToDraft applies a selected quick message into draft text at cursorByte,
// matching Zalo PC's REPLACE_QR_KEYWORD_TO_CHAT_INPUT (compact-app-pc.pretty.js:286251-286286).
func applyQuickMsgToDraft(text string, cursorByte int, item quickMsgItem) (string, int, *quickMsgMediaItem, bool) {
	if cursorByte < 0 {
		cursorByte = 0
	}
	if cursorByte > len(text) {
		cursorByte = len(text)
	}
	media := item.firstMedia()
	if item.Text == "" && media == nil {
		return text, cursorByte, nil, false
	}
	if trig, ok := extractQuickMsgTrigger(text, cursorByte); ok {
		matchesTrig := trig.Query == "" ||
			strings.Contains(strings.ToLower(item.Keyword), strings.ToLower(trig.Query)) ||
			strings.Contains(searchFold(item.Text), searchFold(trig.Query))
		if matchesTrig {
			next := text[:trig.StartByte] + item.Text + text[trig.EndByte:]
			return next, trig.StartByte + len(item.Text), media, true
		}
	}
	before := text[:cursorByte]
	after := text[cursorByte:]
	insert := item.Text
	if insert == "" {
		return text, cursorByte, media, false
	}
	prefix := ""
	if before != "" {
		last, _ := utf8.DecodeLastRuneInString(before)
		if !unicode.IsSpace(last) {
			prefix = " "
		}
	}
	suffix := ""
	if after != "" {
		first, _ := utf8.DecodeRuneInString(after)
		if !unicode.IsSpace(first) {
			suffix = " "
		}
	}
	next := before + prefix + insert + suffix + after
	nextCursor := len(before) + len(prefix) + len(insert)
	return next, nextCursor, media, false
}

// quickMsgReplaceInEditor applies item directly to the active composer draftEditor,
// keeping undo/redo and grapheme cursor alignment intact.
func quickMsgReplaceInEditor(e *draftEditor, item quickMsgItem) (*quickMsgMediaItem, bool) {
	if e == nil {
		return item.firstMedia(), false
	}
	if len(e.cuts) == 0 {
		e.index()
		e.move(e.end(), false)
	}
	cursorByte := e.cuts[min(max(0, e.head), e.end())]
	if trig, ok := extractQuickMsgTrigger(e.text, cursorByte); ok {
		matchesTrig := trig.Query == "" ||
			strings.Contains(strings.ToLower(item.Keyword), strings.ToLower(trig.Query)) ||
			strings.Contains(searchFold(item.Text), searchFold(trig.Query))
		if matchesTrig {
			startG, _ := slices.BinarySearch(e.cuts, trig.StartByte)
			endG, _ := slices.BinarySearch(e.cuts, trig.EndByte)
			e.replace(startG, endG, item.Text)
			if strings.HasPrefix(item.Text, "/") {
				suppressQuickMsgSlashFor(e.text)
			} else {
				clearQuickMsgSlashSuppression()
			}
			return item.firstMedia(), true
		}
	}
	if item.Text != "" {
		before := e.text[:cursorByte]
		after := e.text[cursorByte:]
		insert := item.Text
		if before != "" {
			if last, _ := utf8.DecodeLastRuneInString(before); !unicode.IsSpace(last) {
				insert = " " + insert
			}
		}
		if after != "" {
			if first, _ := utf8.DecodeRuneInString(after); !unicode.IsSpace(first) {
				insert += " "
			}
		}
		e.insert(insert)
		if strings.HasPrefix(item.Text, "/") {
			suppressQuickMsgSlashFor(e.text)
		} else {
			clearQuickMsgSlashSuppression()
		}
	}
	return item.firstMedia(), false
}

func loadQuickMsgSnapshotFromArchive(self model.ID, arch *archive) (quickMsgSnapshot, bool) {
	if arch == nil || self.IsEmpty() {
		return quickMsgSnapshot{}, false
	}
	var snap quickMsgSnapshot
	if err := arch.readSetting(quickMsgPrefKey, &snap); err != nil {
		return quickMsgSnapshot{}, false
	}
	if snap.AccountID != self || (snap.LastSyncMS == 0 && snap.Version == 0 && len(snap.Items) == 0) {
		return quickMsgSnapshot{}, false
	}
	sortQuickMessages(snap.Items)
	return snap, true
}

func saveQuickMsgSnapshotToArchive(self model.ID, arch *archive, snap quickMsgSnapshot) error {
	if arch == nil || self.IsEmpty() {
		return nil
	}
	snap.AccountID = self
	return arch.writeSetting(quickMsgPrefKey, snap)
}

func defaultSampleQuickMessages() quickMsgSnapshot {
	return quickMsgSnapshot{
		AccountID:  "sample",
		Version:    1,
		Limit:      quickMsgDefaultLimit,
		LastSyncMS: time.Now().UnixMilli(),
		Items: []quickMsgItem{
			{ID: 1, Keyword: "xinchao", Text: "Xin chào! Mình có thể hỗ trợ gì cho bạn hôm nay?", Type: 0, Version: 1},
			{ID: 2, Keyword: "diachi", Text: "Địa chỉ cửa hàng: 123 Nguyễn Huệ, Quận 1, TP.HCM (mở cửa 08:30 – 21:00).", Type: 0, Version: 1},
			{
				ID:      3,
				Keyword: "banggia",
				Text:    "Gửi bạn bảng giá mới nhất kèm ảnh sản phẩm bên dưới nhé.",
				Type:    1,
				Version: 1,
				Media: &quickMsgMedia{Items: []quickMsgMediaItem{{
					Type:     0,
					Title:    "bang-gia.png",
					FileName: "bang-gia.png",
					Width:    1080,
					Height:   1350,
					Size:     245760,
					MIME:     "image/png",
				}}},
			},
		},
	}
}

func loadSampleQuickMessages() quickMsgSnapshot {
	if local == nil {
		return defaultSampleQuickMessages()
	}
	raw := local.pref(quickMsgSamplePrefKey)
	if raw == "" {
		snap := defaultSampleQuickMessages()
		saveSampleQuickMessages(snap)
		return snap
	}
	var snap quickMsgSnapshot
	if json.Unmarshal([]byte(raw), &snap) != nil {
		snap = defaultSampleQuickMessages()
		saveSampleQuickMessages(snap)
		return snap
	}
	if snap.Limit <= 0 {
		snap.Limit = quickMsgDefaultLimit
	}
	sortQuickMessages(snap.Items)
	return snap
}

func saveSampleQuickMessages(snap quickMsgSnapshot) {
	if local == nil {
		return
	}
	snap.AccountID = "sample"
	if snap.Limit <= 0 {
		snap.Limit = quickMsgDefaultLimit
	}
	sortQuickMessages(snap.Items)
	if raw, err := json.Marshal(snap); err == nil {
		local.savePref(quickMsgSamplePrefKey, string(raw))
	}
}

func currentQuickMsgSnapshot() (quickMsgSnapshot, accountToolLoadStatus, accountToolError) {
	if local != nil {
		snap := loadSampleQuickMessages()
		accountTools.mu.Lock()
		accountTools.ensureAccountLocked("sample")
		accountTools.quickSnap = snap.clone()
		accountTools.quickStatus = toolStateReady
		if len(snap.Items) == 0 {
			accountTools.quickStatus = toolStateEmpty
		}
		accountTools.quickErr = accountToolError{}
		accountTools.mu.Unlock()
		return snap, accountTools.quickStatus, accountToolError{}
	}
	var c *zalo.Client
	var arch *archive
	if online != nil {
		c = online.c
		arch = online.archive
	}
	key := activeAccountToolsKey(c)
	accountTools.mu.Lock()
	defer accountTools.mu.Unlock()
	accountTools.ensureAccountLocked(key)
	if accountTools.quickStatus == toolStateUnloaded && c != nil && arch != nil {
		if persisted, ok := loadQuickMsgSnapshotFromArchive(c.SelfID(), arch); ok {
			accountTools.quickSnap = persisted
			if len(persisted.Items) == 0 {
				accountTools.quickStatus = toolStateEmpty
			} else {
				accountTools.quickStatus = toolStateReady
			}
		}
	}
	return accountTools.quickSnap.clone(), accountTools.quickStatus, accountTools.quickErr
}

// syncQuickMessages hydrates the encrypted per-account cache on startup/reopen
// and fetches updates from QuickMsgService.List without ever wiping cached data on error.
func syncQuickMessages(ctx context.Context, c *zalo.Client, arch *archive, force bool) (quickMsgSnapshot, accountToolError) {
	if c == nil {
		ae := accountToolError{Kind: toolErrSessionExpired, UserMessage: "Cần kết nối tài khoản để đồng bộ tin nhắn nhanh."}
		return quickMsgSnapshot{}, ae
	}
	self := c.SelfID()
	key := "live:" + self.String()

	accountTools.mu.Lock()
	accountTools.ensureAccountLocked(key)
	if accountTools.quickStatus == toolStateUnloaded && arch != nil {
		if persisted, ok := loadQuickMsgSnapshotFromArchive(self, arch); ok {
			accountTools.quickSnap = persisted
			if len(persisted.Items) == 0 {
				accountTools.quickStatus = toolStateEmpty
			} else {
				accountTools.quickStatus = toolStateReady
			}
		}
	}
	cached := accountTools.quickSnap.clone()
	reqVersion := cached.Version
	if force || cached.LastSyncMS == 0 {
		reqVersion = 0
	}
	accountTools.mu.Unlock()

	raw, err := c.QuickMsg.List(ctx, reqVersion)
	now := time.Now().UnixMilli()
	if err != nil {
		ae := classifyAccountToolError(err)
		accountTools.mu.Lock()
		accountTools.ensureAccountLocked(key)
		switch ae.Kind {
		case toolErrNotFound:
			// Upstream cDR2 Fetch.NOT_FOUND (212): account has 0 quick messages.
			empty := quickMsgSnapshot{AccountID: self, Version: 0, Limit: cached.maxLimit(), LastSyncMS: now, Items: []quickMsgItem{}}
			accountTools.quickSnap = empty.clone()
			accountTools.quickStatus = toolStateEmpty
			accountTools.quickErr = accountToolError{}
			accountTools.mu.Unlock()
			_ = saveQuickMsgSnapshotToArchive(self, arch, empty)
			return empty, accountToolError{}
		case toolErrUpToDate:
			// Upstream cDR2 Fetch.UP_TO_DATE (265) / SERVER_OUT_DATE (266): keep cache.
			cached.AccountID = self
			cached.LastSyncMS = now
			accountTools.quickSnap = cached.clone()
			if len(cached.Items) == 0 {
				accountTools.quickStatus = toolStateEmpty
			} else {
				accountTools.quickStatus = toolStateReady
			}
			accountTools.quickErr = accountToolError{}
			accountTools.mu.Unlock()
			_ = saveQuickMsgSnapshotToArchive(self, arch, cached)
			return cached, accountToolError{}
		case toolErrBusinessRequired:
			accountTools.quickStatus = toolStateBusinessGated
			accountTools.quickErr = ae
			snap := accountTools.quickSnap.clone()
			accountTools.mu.Unlock()
			return snap, ae
		default:
			// Preserve existing cached quick messages on network/server/session error!
			accountTools.quickStatus = toolStateError
			accountTools.quickErr = ae
			snap := accountTools.quickSnap.clone()
			accountTools.mu.Unlock()
			return snap, ae
		}
	}

	items, ver, decErr := decodeQuickMsgList(raw)
	if decErr != nil {
		ae := accountToolError{Kind: toolErrServer, UserMessage: "Dữ liệu tin nhắn nhanh không hợp lệ.", Raw: decErr}
		accountTools.mu.Lock()
		accountTools.ensureAccountLocked(key)
		accountTools.quickStatus = toolStateError
		accountTools.quickErr = ae
		snap := accountTools.quickSnap.clone()
		accountTools.mu.Unlock()
		return snap, ae
	}
	if ver == 0 && cached.Version > 0 && len(items) > 0 {
		ver = cached.Version
	}
	snap := quickMsgSnapshot{
		AccountID:  self,
		Version:    ver,
		Limit:      cached.maxLimit(),
		LastSyncMS: now,
		Items:      items,
	}
	accountTools.mu.Lock()
	accountTools.ensureAccountLocked(key)
	accountTools.quickSnap = snap.clone()
	if len(items) == 0 {
		accountTools.quickStatus = toolStateEmpty
	} else {
		accountTools.quickStatus = toolStateReady
	}
	accountTools.quickErr = accountToolError{}
	accountTools.mu.Unlock()
	_ = saveQuickMsgSnapshotToArchive(self, arch, snap)
	return snap, accountToolError{}
}

func upsertQuickMsgInSnapshot(snap quickMsgSnapshot, item quickMsgItem, version int, nowMS int64) quickMsgSnapshot {
	next := snap.clone()
	if version > next.Version {
		next.Version = version
	}
	next.LastSyncMS = nowMS
	replaced := false
	for i := range next.Items {
		if (item.ID > 0 && next.Items[i].ID == item.ID) || (item.ID == 0 && strings.EqualFold(next.Items[i].Keyword, item.Keyword)) {
			next.Items[i] = item.clone()
			replaced = true
			break
		}
	}
	if !replaced {
		next.Items = append(next.Items, item.clone())
	}
	sortQuickMessages(next.Items)
	return next
}

func createAccountQuickMsg(ctx context.Context, c *zalo.Client, arch *archive, d quickMsgDraft) (quickMsgSnapshot, quickMsgItem, accountToolError) {
	d.ID = 0
	return saveAccountQuickMsg(ctx, c, arch, d)
}

func updateAccountQuickMsg(ctx context.Context, c *zalo.Client, arch *archive, d quickMsgDraft) (quickMsgSnapshot, quickMsgItem, accountToolError) {
	if d.ID <= 0 {
		return quickMsgSnapshot{}, quickMsgItem{}, accountToolError{Kind: toolErrValidation, UserMessage: "Thiếu mã tin nhắn nhanh cần sửa."}
	}
	return saveAccountQuickMsg(ctx, c, arch, d)
}

// Trust the returned item for text, timestamps and media. An abbreviated
// photo receipt may omit the URLs, but only the same photo ID can reuse
// the upload's URLs. Never graft a new photo onto an ACK for an older one.
func verifiedQuickMsgItem(server *quickMsgItem, d quickMsgDraft) (quickMsgItem, bool) {
	if server == nil || server.ID <= 0 || d.ID > 0 && server.ID != d.ID ||
		!strings.EqualFold(server.Keyword, d.Keyword) || server.hasMedia() != d.hasMedia() ||
		(d.Text != "" && server.Text == "") {
		return quickMsgItem{}, false
	}
	item := server.clone()
	if !d.hasMedia() {
		return item, item.Type == 0 && item.Text != ""
	}
	if len(item.Media.Items) != len(d.Media.Items) {
		return quickMsgItem{}, false
	}
	for i, want := range d.Media.Items {
		got := &item.Media.Items[i]
		if got.Type != want.Type || got.PhotoID > 0 && want.PhotoID > 0 && got.PhotoID != want.PhotoID {
			return quickMsgItem{}, false
		}
		if !mediaURL(got.RawURL) && !mediaURL(got.HDURL) && !mediaURL(got.NormalURL) {
			if got.PhotoID <= 0 || got.PhotoID != want.PhotoID {
				return quickMsgItem{}, false
			}
			got.RawURL, got.HDURL, got.NormalURL = want.RawURL, want.HDURL, want.NormalURL
			if got.ThumbURL == "" {
				got.ThumbURL = want.ThumbURL
			}
			if got.PreviewThumb == "" {
				got.PreviewThumb = want.PreviewThumb
			}
		}
		if got.Width <= 0 || got.Height <= 0 {
			got.Width, got.Height = want.Width, want.Height
		}
	}
	return item, quickMsgHasSource(item.Media)
}

func saveAccountQuickMsg(ctx context.Context, c *zalo.Client, arch *archive, d quickMsgDraft) (quickMsgSnapshot, quickMsgItem, accountToolError) {
	if c == nil {
		return quickMsgSnapshot{}, quickMsgItem{}, accountToolError{Kind: toolErrSessionExpired, UserMessage: "Cần kết nối tài khoản."}
	}
	self := c.SelfID()
	key := "live:" + self.String()

	accountTools.mu.Lock()
	accountTools.ensureAccountLocked(key)
	cached := accountTools.quickSnap.clone()
	accountTools.mu.Unlock()

	valid, err := validateQuickMsgDraft(d, cached.Items, cached.maxLimit())
	if err != nil {
		return cached, quickMsgItem{}, accountToolError{Kind: toolErrValidation, UserMessage: friendlyErrorVN(err, "Nội dung tin nhắn nhanh chưa hợp lệ"), Raw: err}
	}
	if ae := prepareQuickMsgPhoto(ctx, c, &valid); !ae.IsZero() {
		return cached, quickMsgItem{}, ae
	}
	req := buildQuickMsgReq(valid)
	var raw json.RawMessage
	if valid.ID == 0 {
		raw, err = c.QuickMsg.Create(ctx, req)
	} else {
		raw, err = c.QuickMsg.Update(ctx, req)
	}
	if err != nil {
		ae := classifyAccountToolError(err)
		if ae.IsBusinessGated() {
			accountTools.mu.Lock()
			accountTools.ensureAccountLocked(key)
			accountTools.quickStatus = toolStateBusinessGated
			accountTools.quickErr = ae
			accountTools.mu.Unlock()
		}
		return cached, quickMsgItem{}, ae
	}

	parsed, _, ver := decodeQuickMsgMutation(raw)
	// Some create responses lack the ID. Read back the requested item only
	// after matching its contents. An empty or unrelated list must not wipe
	// the current snapshot or count as a successful save.
	if valid.ID == 0 && (parsed == nil || parsed.ID <= 0) {
		parsed = nil
		if list, err := c.QuickMsg.List(ctx, 0); err == nil {
			items, listVer, err := decodeQuickMsgList(list)
			if err == nil {
				for i := range items {
					if strings.EqualFold(items[i].Keyword, valid.Keyword) && items[i].Text == valid.Text {
						parsed, ver = &items[i], listVer
						break
					}
				}
			}
		}
	}
	item, ok := verifiedQuickMsgItem(parsed, valid)
	if !ok {
		return cached, quickMsgItem{}, quickMsgMissingReceipt()
	}
	now := time.Now().UnixMilli()
	if item.UpdatedAt == 0 {
		item.UpdatedAt = now
	}
	if item.Version == 0 {
		item.Version = ver
	}
	accountTools.mu.Lock()
	if accountTools.accountKey != key || ver > 0 && ver < accountTools.quickSnap.Version ||
		valid.ID == 0 && slices.ContainsFunc(accountTools.quickSnap.Items, func(it quickMsgItem) bool {
			return it.ID == item.ID && !strings.EqualFold(it.Keyword, item.Keyword)
		}) {
		accountTools.mu.Unlock()
		return cached, quickMsgItem{}, quickMsgMissingReceipt()
	}
	updated := upsertQuickMsgInSnapshot(accountTools.quickSnap, item, ver, now)
	updated.AccountID = self
	accountTools.quickSnap = updated.clone()
	accountTools.quickStatus = toolStateReady
	accountTools.quickErr = accountToolError{}
	accountTools.mu.Unlock()
	_ = saveQuickMsgSnapshotToArchive(self, arch, updated)
	return updated, item, accountToolError{}
}

func deleteAccountQuickMsg(ctx context.Context, c *zalo.Client, arch *archive, itemID int) (quickMsgSnapshot, accountToolError) {
	if c == nil {
		return quickMsgSnapshot{}, accountToolError{Kind: toolErrSessionExpired, UserMessage: "Cần kết nối tài khoản."}
	}
	if itemID <= 0 {
		return quickMsgSnapshot{}, accountToolError{Kind: toolErrValidation, UserMessage: "Thiếu mã tin nhắn nhanh cần xóa."}
	}
	self := c.SelfID()
	key := "live:" + self.String()

	accountTools.mu.Lock()
	accountTools.ensureAccountLocked(key)
	cached := accountTools.quickSnap.clone()
	accountTools.mu.Unlock()

	raw, err := c.QuickMsg.Delete(ctx, []int{itemID})
	if err != nil {
		ae := classifyAccountToolError(err)
		if ae.IsBusinessGated() {
			accountTools.mu.Lock()
			accountTools.ensureAccountLocked(key)
			accountTools.quickStatus = toolStateBusinessGated
			accountTools.quickErr = ae
			accountTools.mu.Unlock()
		}
		return cached, ae
	}
	_, deletedIDs, ver := decodeQuickMsgMutation(raw)
	if !slices.Contains(deletedIDs, itemID) {
		return cached, quickMsgMissingReceipt()
	}
	accountTools.mu.Lock()
	if accountTools.accountKey != key || ver > 0 && ver < accountTools.quickSnap.Version {
		accountTools.mu.Unlock()
		return cached, quickMsgMissingReceipt()
	}
	next := accountTools.quickSnap.clone()
	next.AccountID = self
	if ver > next.Version {
		next.Version = ver
	}
	next.LastSyncMS = time.Now().UnixMilli()
	next.Items = slices.DeleteFunc(next.Items, func(it quickMsgItem) bool { return it.ID == itemID })
	accountTools.quickSnap = next.clone()
	if len(next.Items) == 0 {
		accountTools.quickStatus = toolStateEmpty
	} else {
		accountTools.quickStatus = toolStateReady
	}
	accountTools.quickErr = accountToolError{}
	accountTools.mu.Unlock()
	_ = saveQuickMsgSnapshotToArchive(self, arch, next)
	return next, accountToolError{}
}

func quickMessagesManager(back func()) {
	snap, st, lastErr := currentQuickMsgSnapshot()
	title := fmt.Sprintf("Tin nhắn nhanh (%d/%d)", len(snap.Items), snap.maxLimit())
	if len(snap.Items) > snap.maxLimit() {
		title = "Tin nhắn nhanh"
	}
	d := newSheet(title, back)
	d.hint, d.search, d.keepFirst = "Tìm phím tắt (/...) hoặc nội dung", true, true
	again := func() { quickMessagesManager(back) }

	var populate func(cur quickMsgSnapshot, curStatus accountToolLoadStatus, curErr accountToolError)
	populate = func(cur quickMsgSnapshot, curStatus accountToolLoadStatus, curErr accountToolError) {
		d.rows = d.rows[:0]
		if len(cur.Items) > cur.maxLimit() {
			d.title = "Tin nhắn nhanh"
		} else {
			d.title = fmt.Sprintf("Tin nhắn nhanh (%d/%d)", len(cur.Items), cur.maxLimit())
		}
		if curStatus == toolStateBusinessGated {
			d.status = curErr.UserMessage
			d.add("Alert_24_Line", "Tính năng dành cho Zalo Business", curErr.UserMessage, nil)
		} else {
			d.add("outline-add-list", "Tạo mới", "Tạo phím tắt / cho tin nhắn thường dùng", func() {
				if len(cur.Items) >= cur.maxLimit() {
					d.status = fmt.Sprintf("Đạt giới hạn %d tin nhắn nhanh. Vui lòng xóa tin nhắn cũ để cập nhật tin nhắn mới.", cur.maxLimit())
					return
				}
				quickMessageEditor(quickMsgDraft{}, again)
			})
		}
		if online != nil {
			syncSub := "Đồng bộ từ tài khoản Zalo"
			if cur.Version > 0 {
				syncSub = fmt.Sprintf("Phiên bản v%d · Nhấn để tải lại", cur.Version)
			}
			d.add("icon-outline-sync", "Đồng bộ lại", syncSub, func() {
				d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
					next, ae := syncQuickMessages(ctx, c, online.archive, true)
					return func() {
						_, nextSt, nextErr := currentQuickMsgSnapshot()
						if !ae.IsZero() {
							d.status = ae.UserMessage
						} else {
							d.status = ""
						}
						populate(next, nextSt, nextErr)
					}, nil
				})
			})
		}
		if !curErr.IsZero() && curStatus == toolStateError {
			d.status = curErr.UserMessage
		}
		if len(cur.Items) == 0 {
			if curStatus != toolStateBusinessGated {
				d.add("outline-info", "Chưa có tin nhắn nhanh nào.", "Nhấn Tạo mới để tạo tin nhắn nhanh mới.", nil)
			}
			return
		}
		for _, item := range cur.Items {
			item := item
			sub := excerpt(item.Text)
			if item.hasMedia() {
				tag := "[Ảnh đính kèm]"
				if m := item.firstMedia(); m != nil && m.FileName != "" {
					tag = "[Ảnh: " + m.FileName + "]"
				}
				if sub != "" {
					sub = tag + " · " + sub
				} else {
					sub = tag
				}
			}
			d.add("chatbar-quick-reply", "/"+item.Keyword, sub, func() { quickMessageDetail(item, again) })
			if m := item.firstMedia(); m != nil {
				if u := m.previewURL(); u != "" {
					d.rows[len(d.rows)-1].image = u
				}
			}
		}
	}

	populate(snap, st, lastErr)
	if online != nil && local == nil {
		d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
			next, ae := syncQuickMessages(ctx, c, online.archive, false)
			return func() {
				_, nextSt, nextErr := currentQuickMsgSnapshot()
				if !ae.IsZero() {
					d.status = ae.UserMessage
				} else {
					d.status = ""
				}
				populate(next, nextSt, nextErr)
			}, nil
		})
	}
}

func quickMessageDetail(item quickMsgItem, back func()) {
	d := newSheet("/"+item.Keyword, back)
	d.add("chatbar-quick-reply", "Chèn tin nhắn nhanh", excerpt(item.Text), func() {
		if len(people) == 0 {
			d.status = "Chọn một cuộc trò chuyện"
			return
		}
		dismissSheet()
		focus = "draft"
		media, _ := quickMsgReplaceInEditor(currentDraft(), item)
		if media != nil {
			notice("Đã chèn tin nhắn nhanh kèm thông tin ảnh: " + media.label())
		}
	})
	if item.Text != "" {
		d.add("outline-search", "Xem nội dung", excerpt(item.Text), func() { confirm("/"+item.Keyword, item.Text, nil) })
		d.add("outline-copy", "Sao chép nội dung", "", func() { copyText(item.Text) })
	}
	if m := item.firstMedia(); m != nil {
		d.add("chatbar-photo", "Ảnh đính kèm", m.label(), func() {
			if u := m.previewURL(); u != "" {
				openPhoto(inbox.Message{Thumb: u, Text: m.label()})
			} else {
				confirm("Ảnh đính kèm", m.label(), nil)
			}
		})
		if u := m.previewURL(); u != "" {
			d.rows[len(d.rows)-1].image = u
		}
	}
	d.add("edit-name", "Chỉnh sửa tin nhắn nhanh", "", func() {
		draftItem := quickMsgDraft{
			ID:      item.ID,
			Keyword: item.Keyword,
			Text:    item.Text,
			Params:  item.Params,
		}
		if item.Media != nil {
			draftItem.Media = &quickMsgMedia{Items: slices.Clone(item.Media.Items)}
		}
		quickMessageEditor(draftItem, back)
	})
	d.remove("Xóa tin nhắn nhanh", func() {
		confirm("Xóa tin nhắn nhanh", "Xóa phím tắt /"+item.Keyword+"?\n"+excerpt(item.Text), func() {
			if local != nil {
				snap := loadSampleQuickMessages()
				snap.Items = slices.DeleteFunc(snap.Items, func(it quickMsgItem) bool { return it.ID == item.ID })
				snap.Version++
				snap.LastSyncMS = time.Now().UnixMilli()
				saveSampleQuickMessages(snap)
				dismissSheet()
				notice("Đã xóa tin nhắn nhanh")
				if back != nil {
					back()
				}
				return
			}
			if sheet != d {
				return
			}
			d.async(true, func(ctx context.Context, c *zalo.Client) (func(), error) {
				_, ae := deleteAccountQuickMsg(ctx, c, online.archive, item.ID)
				if !ae.IsZero() {
					return func() { d.status = ae.UserMessage }, nil
				}
				return func() {
					dismissSheet()
					notice("Đã xóa tin nhắn nhanh")
					if back != nil {
						back()
					}
				}, nil
			})
		})
	})
}

var pickQuickMsgPhoto = chooseFile

func quickMessageEditor(draftItem quickMsgDraft, back func()) {
	title := "Tạo tin nhắn nhanh"
	okLabel := "Thêm"
	if draftItem.ID > 0 {
		title = "Chỉnh sửa tin nhắn nhanh"
		okLabel = "Lưu"
	}
	d := newSheet(title, back)
	owner, sampleOwner := online, local
	reopen := func() { quickMessageEditor(draftItem, back) }

	kwDetail := "Phím tắt (Ví dụ: xinchao)"
	if draftItem.Keyword != "" {
		kwDetail = fmt.Sprintf("/%s (%d/%d)", draftItem.Keyword, utf8.RuneCountInString(draftItem.Keyword), quickMsgMaxKeywordLen)
	}
	d.add("edit-name", "Phím tắt", kwDetail, func() {
		form("Phím tắt", "Phím tắt (Ví dụ: xinchao)", draftItem.Keyword, "Xong", reopen, func(raw string) {
			kw, err := normalizeQuickMsgKeyword(raw)
			if err != nil {
				sheet.status = friendlyErrorVN(err, "Phím tắt không hợp lệ")
				return
			}
			draftItem.Keyword = kw
			reopen()
		})
	})

	rem := quickMsgMaxContentLen - utf8.RuneCountInString(draftItem.Text)
	contentDetail := "Nhập nội dung tin nhắn"
	if draftItem.Text != "" {
		contentDetail = fmt.Sprintf("%s (còn %d kí tự)", excerpt(draftItem.Text), max(0, rem))
	}
	d.add("outline-text-file", "Nội dung tin nhắn", contentDetail, func() {
		form("Nội dung tin nhắn", "Nhập nội dung tin nhắn", draftItem.Text, "Xong", reopen, func(val string) {
			if utf8.RuneCountInString(val) > quickMsgMaxContentLen {
				sheet.status = fmt.Sprintf("Nội dung tin nhắn nhanh tối đa %d ký tự", quickMsgMaxContentLen)
				return
			}
			draftItem.Text = val
			reopen()
		})
	})

	pickPhoto := func() {
		path, err := pickQuickMsgPhoto(true)
		if err != nil {
			d.status = "Không mở được hộp chọn ảnh"
			return
		}
		if path == "" {
			return
		}
		if err := draftItem.selectPhoto(path); err != nil {
			d.status = "Không thể đọc ảnh. Hãy chọn ảnh JPEG hoặc PNG hợp lệ."
			return
		}
		reopen()
	}
	if draftItem.hasMedia() {
		m := draftItem.Media.Items[0]
		d.add("chatbar-photo", "Đổi ảnh", m.label(), pickPhoto)
		if u := m.previewURL(); u != "" {
			d.rows[len(d.rows)-1].image = u
		}
		d.remove("Xóa ảnh đính kèm", func() {
			draftItem.Media, draftItem.photo = nil, nil
			draftItem.RemovedMedia = true
			reopen()
		})
	} else {
		d.add("chatbar-photo", "Thêm ảnh", "Ảnh JPEG hoặc PNG, tối đa 10 MB", pickPhoto)
	}

	d.ok = okLabel
	d.accept = func(string) {
		snap, _, _ := currentQuickMsgSnapshot()
		valid, err := validateQuickMsgDraft(draftItem, snap.Items, snap.maxLimit())
		if err != nil {
			d.status = friendlyErrorVN(err, "Nội dung tin nhắn nhanh chưa hợp lệ")
			return
		}
		summary := "/" + valid.Keyword
		if valid.Text != "" {
			summary += "\n" + valid.Text
		}
		if valid.hasMedia() {
			summary += "\n[Ảnh đính kèm: " + valid.Media.Items[0].label() + "]"
		}
		confirm(title, summary, func() {
			if sheet != d || owner != online || sampleOwner != local {
				return
			}

			if local != nil {
				cur := loadSampleQuickMessages()
				now := time.Now().UnixMilli()
				item := quickMsgItem{
					ID:        valid.ID,
					Keyword:   valid.Keyword,
					Text:      valid.Text,
					Params:    valid.Params,
					Type:      0,
					Version:   cur.Version + 1,
					UpdatedAt: now,
				}
				if valid.hasMedia() {
					item.Type = 1
					item.Media = &quickMsgMedia{Items: slices.Clone(valid.Media.Items)}
				}
				if item.ID == 0 {
					maxID := 0
					for _, it := range cur.Items {
						if it.ID > maxID {
							maxID = it.ID
						}
					}
					item.ID = maxID + 1
				}
				next := upsertQuickMsgInSnapshot(cur, item, cur.Version+1, now)
				saveSampleQuickMessages(next)
				dismissSheet()
				if valid.ID == 0 {
					notice("Tạo tin nhắn nhanh thành công")
				} else {
					notice("Chỉnh sửa tin nhắn nhanh thành công")
				}
				if back != nil {
					back()
				}
				return
			}
			if owner == nil {
				d.status = "Cần kết nối tài khoản"
				return
			}
			arch := owner.archive
			d.asyncFor(true, 90*time.Second, func(ctx context.Context, c *zalo.Client) (func(), error) {
				var ae accountToolError
				if valid.ID == 0 {
					_, _, ae = createAccountQuickMsg(ctx, c, arch, valid)
				} else {
					_, _, ae = updateAccountQuickMsg(ctx, c, arch, valid)
				}
				if !ae.IsZero() {
					return func() { d.status = ae.UserMessage }, nil
				}
				return func() {
					dismissSheet()
					if valid.ID == 0 {
						notice("Tạo tin nhắn nhanh thành công")
					} else {
						notice("Chỉnh sửa tin nhắn nhanh thành công")
					}
					if back != nil {
						back()
					}
				}, nil
			})
		})
	}
}

// quickMessageSlashPicker opens the inline Zalo PC `/keyword` `.qrs-popover`
// above `#chatInput`, replacing the active `/prefix` in the composer and staging
// any attached quick-message image into the inline `.input-preview-area` tray.
func quickMessageSlashPicker(prefix string) {
	openInlineQuickSlashPopover(prefix)
}

// ============================================================================
// F-112 & F-050: Receive-Money / Bank Transfer Card (Thẻ tài khoản nhận tiền)
// ============================================================================

const (
	transferAccountsPrefKey = "transfer-accounts-v1"
	transferSamplePrefKey   = "transfer-accounts-sample-v1"
	bankNumberMaxLen        = 19
	bankHolderMinLen        = 5
	bankHolderMaxLen        = 50
)

var (
	errTransferConfirmRequired = errors.New("Cần xác nhận của người dùng trước khi gửi thẻ tài khoản nhận tiền")
	errCannotDeleteDefaultBank = errors.New("Zalo PC chưa hỗ trợ xoá số tài khoản mặc định. Vui lòng mở Zalo trên điện thoại > Ví QR để thực hiện.")
)

// bankConfigItem matches Zalo PC GET /api/transfer/conf bank metadata entries.
type bankConfigItem struct {
	BIN           int    `json:"bin"`
	Logo          string `json:"logo,omitempty"`
	Name          string `json:"name,omitempty"`
	NameEng       string `json:"name_eng,omitempty"`
	ShortName     string `json:"short_name,omitempty"`
	SearchKeyword string `json:"search_key_word,omitempty"`
}

// bankAccountItem matches Zalo PC GET /api/transfer/list myBanks entries.
type bankAccountItem struct {
	ID         string `json:"id,omitempty"`
	AccountID  int64  `json:"account_id"`
	BIN        int    `json:"bin"`
	BankName   string `json:"bank_name,omitempty"`
	BankLogo   string `json:"bank_logo,omitempty"`
	BankNumber string `json:"bank_number"`
	HolderName string `json:"holder_name"`
	IsDefault  bool   `json:"is_default"`
	IsPublic   bool   `json:"is_public,omitempty"`
	CreatedAt  int64  `json:"created_at,omitempty"`
	UpdatedAt  int64  `json:"updated_at,omitempty"`
}

type transferSnapshot struct {
	AccountID  model.ID          `json:"accountId,omitempty"`
	Banks      []bankConfigItem  `json:"banks,omitempty"`
	Accounts   []bankAccountItem `json:"accounts,omitempty"`
	Total      int               `json:"total,omitempty"`
	HasMore    bool              `json:"hasMore,omitempty"`
	LastSyncMS int64             `json:"lastSyncMs,omitempty"`
}

func (s transferSnapshot) clone() transferSnapshot {
	cp := s
	cp.Banks = slices.Clone(s.Banks)
	cp.Accounts = slices.Clone(s.Accounts)
	return cp
}

// transferSendCardReq describes an explicit user-confirmed request to share a
// receive-money bank account info card into a chat. Confirmed MUST be true.
type transferSendCardReq struct {
	Account     bankAccountItem
	Bank        *bankConfigItem
	ThreadID    model.ID
	IsGroup     bool
	CliMsgID    string
	TimestampMS int64
	Note        string
	Confirmed   bool
}

type transferSendCardResult struct {
	ClientID    string
	TimestampMS int64
	Card        inbox.TransferCard
	Payload     json.RawMessage
	Raw         json.RawMessage
}

func findBankByBIN(banks []bankConfigItem, bin int) *bankConfigItem {
	for i := range banks {
		if banks[i].BIN == bin {
			cp := banks[i]
			return &cp
		}
	}
	return nil
}

func decodeBankConfig(raw json.RawMessage) ([]bankConfigItem, error) {
	data := decodeObject(raw)
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, nil
	}
	var rawRows []json.RawMessage
	if json.Unmarshal(data, &rawRows) != nil {
		var root object
		if json.Unmarshal(data, &root) != nil || root == nil {
			return nil, errors.New("invalid bank config payload")
		}
		for _, k := range []string{"banks", "list", "items", "data", "bankList"} {
			v := decodeObject(root[k])
			if len(v) > 0 && json.Unmarshal(v, &rawRows) == nil {
				break
			}
		}
	}
	out := make([]bankConfigItem, 0, len(rawRows))
	seen := map[int]bool{}
	for _, entry := range rawRows {
		var m object
		if json.Unmarshal(decodeObject(entry), &m) != nil {
			continue
		}
		bin := int(boardNumber(m, "bin", boardNumber(m, "bankBin", 0)))
		if bin <= 0 || seen[bin] {
			continue
		}
		seen[bin] = true
		shortName := field(m, "short_name", "shortName", "bank_name", "bankName")
		name := field(m, "name", "full_name", "fullName")
		if shortName == "" {
			shortName = name
		}
		out = append(out, bankConfigItem{
			BIN:           bin,
			Logo:          field(m, "logo", "bank_logo", "bankLogo"),
			Name:          name,
			NameEng:       field(m, "name_eng", "nameEng"),
			ShortName:     shortName,
			SearchKeyword: field(m, "search_key_word", "searchKeyword"),
		})
	}
	return out, nil
}

func parseBankAccountObject(m object) (bankAccountItem, bool) {
	if len(m) == 0 {
		return bankAccountItem{}, false
	}
	accID := boardNumber(m, "account_id", boardNumber(m, "accountId", 0))
	idStr := field(m, "id")
	if accID <= 0 && idStr != "" {
		accID, _ = strconv.ParseInt(idStr, 10, 64)
	}
	if idStr == "" && accID > 0 {
		idStr = strconv.FormatInt(accID, 10)
	}
	bin := int(boardNumber(m, "bin", boardNumber(m, "bankBin", 0)))
	num := strings.TrimSpace(field(m, "bank_number", "bankNumber", "accountNumber", "account_no"))
	holder := strings.TrimSpace(field(m, "holder_name", "holderName", "accountName"))
	if bin <= 0 && num == "" && accID <= 0 {
		return bankAccountItem{}, false
	}
	isDef := cloudFlag(m["is_default"]) || cloudFlag(m["isDefault"]) || cloudFlag(m["default"])
	isPub := cloudFlag(m["is_public"]) || cloudFlag(m["isPublic"]) || cloudFlag(m["public"])
	return bankAccountItem{
		ID:         idStr,
		AccountID:  accID,
		BIN:        bin,
		BankName:   field(m, "bank_name", "bankName", "short_name", "shortName"),
		BankLogo:   field(m, "bank_logo", "bankLogo", "logo"),
		BankNumber: num,
		HolderName: holder,
		IsDefault:  isDef,
		IsPublic:   isPub,
		CreatedAt:  boardNumber(m, "created_at", boardNumber(m, "createdAt", 0)),
		UpdatedAt:  boardNumber(m, "updated_at", boardNumber(m, "updatedAt", 0)),
	}, true
}

func sortBankAccounts(accounts []bankAccountItem) {
	sort.SliceStable(accounts, func(i, j int) bool {
		if accounts[i].IsDefault != accounts[j].IsDefault {
			return accounts[i].IsDefault
		}
		if accounts[i].UpdatedAt != accounts[j].UpdatedAt {
			return accounts[i].UpdatedAt > accounts[j].UpdatedAt
		}
		return accounts[i].AccountID < accounts[j].AccountID
	})
}

func decodeTransferAccounts(raw json.RawMessage) ([]bankAccountItem, int, bool, error) {
	data := decodeObject(raw)
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, 0, false, nil
	}
	var root object
	var rawRows []json.RawMessage
	total := 0
	hasMore := false
	if json.Unmarshal(data, &root) == nil && root != nil {
		total = int(boardNumber(root, "total", 0))
		hasMore = cloudFlag(root["hasMore"]) || cloudFlag(root["has_more"])
		for _, k := range []string{"myBanks", "accounts", "bankcards", "items", "list", "data"} {
			v := decodeObject(root[k])
			if len(v) > 0 && json.Unmarshal(v, &rawRows) == nil {
				break
			}
		}
	} else if json.Unmarshal(data, &rawRows) != nil {
		return nil, 0, false, errors.New("invalid bank account list payload")
	}
	out := make([]bankAccountItem, 0, len(rawRows))
	seen := map[int64]bool{}
	for _, entry := range rawRows {
		var m object
		if json.Unmarshal(decodeObject(entry), &m) != nil {
			continue
		}
		it, ok := parseBankAccountObject(m)
		if !ok {
			continue
		}
		if it.AccountID > 0 {
			if seen[it.AccountID] {
				continue
			}
			seen[it.AccountID] = true
		}
		out = append(out, it)
	}
	sortBankAccounts(out)
	if total < len(out) {
		total = len(out)
	}
	return out, total, hasMore, nil
}

func enrichTransferAccounts(accounts []bankAccountItem, banks []bankConfigItem) []bankAccountItem {
	out := slices.Clone(accounts)
	for i := range out {
		if b := findBankByBIN(banks, out[i].BIN); b != nil {
			if out[i].BankName == "" {
				out[i].BankName = b.ShortName
			}
			if out[i].BankLogo == "" {
				out[i].BankLogo = b.Logo
			}
		}
	}
	return out
}

// searchBanks implements the exact Zalo PC bank search scoring
// (compact-app-pc.pretty.js:729186-729227): exact=8, prefix=4, word-boundary=2.
func searchBanks(banks []bankConfigItem, query string) []bankConfigItem {
	q := strings.TrimSpace(searchFold(query))
	if q == "" {
		return slices.Clone(banks)
	}
	type scored struct {
		bank  bankConfigItem
		score int
	}
	var res []scored
	for _, b := range banks {
		var tokens []string
		if b.SearchKeyword != "" {
			for _, part := range strings.Split(b.SearchKeyword, "|") {
				if p := strings.TrimSpace(searchFold(part)); p != "" {
					tokens = append(tokens, p)
				}
			}
		}
		for _, extra := range []string{b.ShortName, b.Name, b.NameEng, strconv.Itoa(b.BIN)} {
			if p := strings.TrimSpace(searchFold(extra)); p != "" {
				tokens = append(tokens, p)
			}
		}
		best := 0
		for _, tok := range tokens {
			switch {
			case tok == q:
				if best < 8 {
					best = 8
				}
			case strings.HasPrefix(tok, q):
				if best < 4 {
					best = 4
				}
			case hasWordPrefix(tok, q):
				if best < 2 {
					best = 2
				}
			case strings.Contains(tok, q):
				if best < 1 {
					best = 1
				}
			}
			if best == 8 {
				break
			}
		}
		if best > 0 {
			res = append(res, scored{bank: b, score: best})
		}
	}
	sort.SliceStable(res, func(i, j int) bool { return res[i].score > res[j].score })
	out := make([]bankConfigItem, len(res))
	for i := range res {
		out[i] = res[i].bank
	}
	return out
}

func hasWordPrefix(haystack, needle string) bool {
	for _, word := range strings.FieldsFunc(haystack, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r)
	}) {
		if strings.HasPrefix(word, needle) {
			return true
		}
	}
	return false
}

// validateBankAccountInput enforces exact Zalo PC validation rules
// (compact-app-pc.pretty.js:729228-729293 & main-startup.js P4/U4).
func validateBankAccountInput(bin int, bankNumber, holderName string) (string, string, error) {
	if bin <= 0 {
		return "", "", errors.New("Vui lòng chọn ngân hàng")
	}
	num := strings.TrimSpace(bankNumber)
	if len(num) == 0 || len(num) > bankNumberMaxLen {
		return "", "", errors.New("Số tài khoản không được chứa dấu tiếng Việt, ký tự đặc biệt, và khoảng trắng")
	}
	for _, r := range num {
		if !isASCIIAlnum(r) {
			return "", "", errors.New("Số tài khoản không được chứa dấu tiếng Việt, ký tự đặc biệt, và khoảng trắng")
		}
	}
	holder := strings.ToUpper(strings.TrimSpace(holderName))
	if len(holder) < bankHolderMinLen {
		return "", "", errors.New("Chủ tài khoản tối thiểu 5 ký tự")
	}
	if len(holder) > bankHolderMaxLen {
		return "", "", fmt.Errorf("Chủ tài khoản tối đa %d ký tự", bankHolderMaxLen)
	}
	prevSpace := false
	for _, r := range holder {
		if r == ' ' {
			if prevSpace {
				return "", "", errors.New("Chủ tài khoản không được chứa dấu tiếng Việt và ký tự đặc biệt")
			}
			prevSpace = true
			continue
		}
		prevSpace = false
		if !isASCIIAlnum(r) {
			return "", "", errors.New("Chủ tài khoản không được chứa dấu tiếng Việt và ký tự đặc biệt")
		}
	}
	return num, holder, nil
}

// buildTransferCardData produces the canonical F-050 inbox.TransferCard struct
// for timeline rendering and inspection — purely informational, never auto-transferring.
func buildTransferCardData(acct bankAccountItem, bank *bankConfigItem, note string) inbox.TransferCard {
	bankName := acct.BankName
	if bankName == "" && bank != nil {
		bankName = bank.ShortName
		if bankName == "" {
			bankName = bank.Name
		}
	}
	var accID model.ID
	if acct.AccountID > 0 {
		accID = model.ID(strconv.FormatInt(acct.AccountID, 10))
	} else if acct.ID != "" {
		accID = model.ID(acct.ID)
	}
	binStr := ""
	if acct.BIN > 0 {
		binStr = strconv.Itoa(acct.BIN)
	}
	return inbox.TransferCard{
		AccountID:     accID,
		BankBIN:       binStr,
		BankName:      bankName,
		AccountNumber: acct.BankNumber,
		HolderName:    acct.HolderName,
		Note:          strings.TrimSpace(note),
	}
}

// marshalTransferCardPayload serializes canonical F-050 card metadata compatible
// with internal/inbox/card.go's parseTransferCard without any auto-transfer trigger.
func marshalTransferCardPayload(acct bankAccountItem, bank *bankConfigItem, note string) json.RawMessage {
	card := buildTransferCardData(acct, bank, note)
	logo := acct.BankLogo
	if logo == "" && bank != nil {
		logo = bank.Logo
	}
	obj := map[string]any{
		"action":       "transfer.card",
		"account_id":   card.AccountID.String(),
		"bin":          acct.BIN,
		"bankBin":      card.BankBIN,
		"bankName":     card.BankName,
		"bankLogo":     logo,
		"bank_number":  card.AccountNumber,
		"holder_name":  card.HolderName,
		"is_default":   acct.IsDefault,
		"autoTransfer": false,
	}
	if card.Note != "" {
		obj["note"] = card.Note
	}
	raw, _ := json.Marshal(obj)
	return raw
}

// buildTransferSendCardPayload constructs the exact Zalo PC /api/transfer/card
// payload (compact-app-pc.pretty.js:602833-602837) and strictly requires req.Confirmed.
func buildTransferSendCardPayload(req transferSendCardReq) (map[string]any, string, int64, error) {
	if !req.Confirmed {
		return nil, "", 0, errTransferConfirmRequired
	}
	num, holder, err := validateBankAccountInput(req.Account.BIN, req.Account.BankNumber, req.Account.HolderName)
	if err != nil {
		return nil, "", 0, err
	}
	dest := req.ThreadID.String()
	if req.IsGroup {
		dest = req.ThreadID.StripGroupPrefix()
	} else {
		dest = strings.TrimPrefix(dest, "u")
	}
	if !validID(model.ID(dest)) {
		return nil, "", 0, errors.New("Hội thoại nhận thẻ không hợp lệ")
	}
	ts := req.TimestampMS
	if ts <= 0 {
		ts = time.Now().UnixMilli()
	}
	cliID := strings.TrimSpace(req.CliMsgID)
	if cliID == "" {
		seq := accountTools.transferSeq.Add(1)
		cliID = fmt.Sprintf("%d%03d", ts, seq%1000)
	}
	destType := 0
	if req.IsGroup {
		destType = 1
	}
	payload := map[string]any{
		"binBank":     req.Account.BIN,
		"numAccBank":  num,
		"nameAccBank": holder,
		"cliMsgId":    cliID,
		"tsMsg":       strconv.FormatInt(ts, 10),
		"destUid":     dest,
		"destType":    destType,
	}
	return payload, cliID, ts, nil
}

func loadTransferSnapshotFromArchive(self model.ID, arch *archive) (transferSnapshot, bool) {
	if arch == nil || self.IsEmpty() {
		return transferSnapshot{}, false
	}
	var snap transferSnapshot
	if err := arch.readSetting(transferAccountsPrefKey, &snap); err != nil {
		return transferSnapshot{}, false
	}
	if snap.AccountID != self || (snap.LastSyncMS == 0 && len(snap.Accounts) == 0 && len(snap.Banks) == 0) {
		return transferSnapshot{}, false
	}
	snap.Accounts = enrichTransferAccounts(snap.Accounts, snap.Banks)
	sortBankAccounts(snap.Accounts)
	return snap, true
}

func saveTransferSnapshotToArchive(self model.ID, arch *archive, snap transferSnapshot) error {
	if arch == nil || self.IsEmpty() {
		return nil
	}
	snap.AccountID = self
	return arch.writeSetting(transferAccountsPrefKey, snap)
}

func defaultSampleTransferSnapshot() transferSnapshot {
	banks := []bankConfigItem{
		{BIN: 970436, ShortName: "Vietcombank", Name: "Ngân hàng TMCP Ngoại thương Việt Nam", NameEng: "Vietcombank", SearchKeyword: "VCB|Vietcombank|Ngoai thuong"},
		{BIN: 970415, ShortName: "VietinBank", Name: "Ngân hàng TMCP Công Thương Việt Nam", NameEng: "VietinBank", SearchKeyword: "CTG|VietinBank|Cong thuong"},
		{BIN: 970418, ShortName: "BIDV", Name: "Ngân hàng TMCP Đầu tư và Phát triển Việt Nam", NameEng: "BIDV", SearchKeyword: "BIDV|Dau tu"},
		{BIN: 970407, ShortName: "Techcombank", Name: "Ngân hàng TMCP Kỹ Thương Việt Nam", NameEng: "Techcombank", SearchKeyword: "TCB|Techcombank|Ky thuong"},
		{BIN: 970422, ShortName: "MBBank", Name: "Ngân hàng TMCP Quân đội", NameEng: "MB Bank", SearchKeyword: "MB|MBBank|Quan doi"},
		{BIN: 970416, ShortName: "ACB", Name: "Ngân hàng TMCP Á Châu", NameEng: "ACB", SearchKeyword: "ACB|A Chau"},
	}
	accounts := []bankAccountItem{
		{ID: "101", AccountID: 101, BIN: 970436, BankName: "Vietcombank", BankNumber: "0123456789", HolderName: "TRUC NGUYEN", IsDefault: true},
	}
	return transferSnapshot{
		AccountID:  "sample",
		Banks:      banks,
		Accounts:   accounts,
		Total:      len(accounts),
		LastSyncMS: time.Now().UnixMilli(),
	}
}

func loadSampleTransferSnapshot() transferSnapshot {
	if local == nil {
		return defaultSampleTransferSnapshot()
	}
	raw := local.pref(transferSamplePrefKey)
	if raw == "" {
		snap := defaultSampleTransferSnapshot()
		saveSampleTransferSnapshot(snap)
		return snap
	}
	var snap transferSnapshot
	if json.Unmarshal([]byte(raw), &snap) != nil {
		snap = defaultSampleTransferSnapshot()
		saveSampleTransferSnapshot(snap)
		return snap
	}
	if len(snap.Banks) == 0 {
		snap.Banks = defaultSampleTransferSnapshot().Banks
	}
	snap.Accounts = enrichTransferAccounts(snap.Accounts, snap.Banks)
	sortBankAccounts(snap.Accounts)
	return snap
}

func saveSampleTransferSnapshot(snap transferSnapshot) {
	if local == nil {
		return
	}
	snap.AccountID = "sample"
	snap.Accounts = enrichTransferAccounts(snap.Accounts, snap.Banks)
	sortBankAccounts(snap.Accounts)
	snap.Total = len(snap.Accounts)
	if raw, err := json.Marshal(snap); err == nil {
		local.savePref(transferSamplePrefKey, string(raw))
	}
}

func currentTransferSnapshot() (transferSnapshot, accountToolLoadStatus, accountToolError) {
	if local != nil {
		snap := loadSampleTransferSnapshot()
		st := toolStateReady
		if len(snap.Accounts) == 0 {
			st = toolStateEmpty
		}
		accountTools.mu.Lock()
		accountTools.ensureAccountLocked("sample")
		accountTools.transferSnap = snap.clone()
		accountTools.transferStatus = st
		accountTools.transferErr = accountToolError{}
		accountTools.mu.Unlock()
		return snap, st, accountToolError{}
	}
	var c *zalo.Client
	var arch *archive
	if online != nil {
		c = online.c
		arch = online.archive
	}
	key := activeAccountToolsKey(c)
	accountTools.mu.Lock()
	defer accountTools.mu.Unlock()
	accountTools.ensureAccountLocked(key)
	if accountTools.transferStatus == toolStateUnloaded && c != nil && arch != nil {
		if persisted, ok := loadTransferSnapshotFromArchive(c.SelfID(), arch); ok {
			accountTools.transferSnap = persisted
			if len(persisted.Accounts) == 0 {
				accountTools.transferStatus = toolStateEmpty
			} else {
				accountTools.transferStatus = toolStateReady
			}
		}
	}
	return accountTools.transferSnap.clone(), accountTools.transferStatus, accountTools.transferErr
}

// syncTransferAccounts loads persisted bank config & transfer accounts on startup/reopen
// and syncs from TransferService.GetConfig + TransferService.ListAccounts without wiping cache on error.
func syncTransferAccounts(ctx context.Context, c *zalo.Client, arch *archive) (transferSnapshot, accountToolError) {
	if c == nil {
		return transferSnapshot{}, accountToolError{Kind: toolErrSessionExpired, UserMessage: "Cần kết nối tài khoản để tải thông tin nhận tiền."}
	}
	self := c.SelfID()
	key := "live:" + self.String()

	accountTools.mu.Lock()
	accountTools.ensureAccountLocked(key)
	if accountTools.transferStatus == toolStateUnloaded && arch != nil {
		if persisted, ok := loadTransferSnapshotFromArchive(self, arch); ok {
			accountTools.transferSnap = persisted
			if len(persisted.Accounts) == 0 {
				accountTools.transferStatus = toolStateEmpty
			} else {
				accountTools.transferStatus = toolStateReady
			}
		}
	}
	cached := accountTools.transferSnap.clone()
	accountTools.mu.Unlock()

	rawConf, errConf := c.Transfer.GetConfig(ctx)
	banks := cached.Banks
	if errConf == nil {
		if parsedBanks, perr := decodeBankConfig(rawConf); perr == nil && len(parsedBanks) > 0 {
			banks = parsedBanks
		}
	}
	rawList, errList := c.Transfer.ListAccounts(ctx)
	if errList != nil {
		ae := classifyAccountToolError(errList)
		if ae.Kind == toolErrNotFound {
			snap := transferSnapshot{AccountID: self, Banks: banks, Accounts: []bankAccountItem{}, LastSyncMS: time.Now().UnixMilli()}
			accountTools.mu.Lock()
			accountTools.ensureAccountLocked(key)
			accountTools.transferSnap = snap.clone()
			accountTools.transferStatus = toolStateEmpty
			accountTools.transferErr = accountToolError{}
			accountTools.mu.Unlock()
			_ = saveTransferSnapshotToArchive(self, arch, snap)
			return snap, accountToolError{}
		}
		accountTools.mu.Lock()
		accountTools.ensureAccountLocked(key)
		if len(banks) > 0 {
			accountTools.transferSnap.Banks = slices.Clone(banks)
		}
		if ae.IsBusinessGated() {
			accountTools.transferStatus = toolStateBusinessGated
		} else {
			accountTools.transferStatus = toolStateError
		}
		accountTools.transferErr = ae
		snap := accountTools.transferSnap.clone()
		accountTools.mu.Unlock()
		return snap, ae
	}
	if errConf != nil && len(banks) == 0 {
		ae := classifyAccountToolError(errConf)
		accountTools.mu.Lock()
		accountTools.ensureAccountLocked(key)
		if ae.IsBusinessGated() {
			accountTools.transferStatus = toolStateBusinessGated
		} else {
			accountTools.transferStatus = toolStateError
		}
		accountTools.transferErr = ae
		snap := accountTools.transferSnap.clone()
		accountTools.mu.Unlock()
		return snap, ae
	}

	accounts, total, hasMore, decErr := decodeTransferAccounts(rawList)
	if decErr != nil {
		ae := accountToolError{Kind: toolErrServer, UserMessage: "Dữ liệu tài khoản ngân hàng không hợp lệ.", Raw: decErr}
		accountTools.mu.Lock()
		accountTools.ensureAccountLocked(key)
		accountTools.transferStatus = toolStateError
		accountTools.transferErr = ae
		snap := accountTools.transferSnap.clone()
		accountTools.mu.Unlock()
		return snap, ae
	}
	accounts = enrichTransferAccounts(accounts, banks)
	sortBankAccounts(accounts)
	snap := transferSnapshot{
		AccountID:  self,
		Banks:      banks,
		Accounts:   accounts,
		Total:      total,
		HasMore:    hasMore,
		LastSyncMS: time.Now().UnixMilli(),
	}
	accountTools.mu.Lock()
	accountTools.ensureAccountLocked(key)
	accountTools.transferSnap = snap.clone()
	if len(accounts) == 0 {
		accountTools.transferStatus = toolStateEmpty
	} else {
		accountTools.transferStatus = toolStateReady
	}
	accountTools.transferErr = accountToolError{}
	accountTools.mu.Unlock()
	_ = saveTransferSnapshotToArchive(self, arch, snap)
	return snap, accountToolError{}
}

func createTransferAccount(ctx context.Context, c *zalo.Client, arch *archive, bin int, bankNumber, holderName string) (transferSnapshot, bankAccountItem, accountToolError) {
	if c == nil {
		return transferSnapshot{}, bankAccountItem{}, accountToolError{Kind: toolErrSessionExpired, UserMessage: "Cần kết nối tài khoản."}
	}
	num, holder, err := validateBankAccountInput(bin, bankNumber, holderName)
	if err != nil {
		return transferSnapshot{}, bankAccountItem{}, accountToolError{Kind: toolErrValidation, UserMessage: friendlyErrorVN(err, "Thông tin tài khoản ngân hàng chưa hợp lệ"), Raw: err}
	}
	self := c.SelfID()
	key := "live:" + self.String()
	accountTools.mu.Lock()
	accountTools.ensureAccountLocked(key)
	cached := accountTools.transferSnap.clone()
	accountTools.mu.Unlock()

	payload := map[string]any{
		"bin":         bin,
		"bank_number": num,
		"holder_name": holder,
		"language":    "vi",
	}
	raw, err := c.Transfer.CreateAccount(ctx, payload)
	if err != nil {
		return cached, bankAccountItem{}, classifyAccountToolError(err)
	}
	var m object
	_ = json.Unmarshal(decodeObject(raw), &m)
	created, ok := parseBankAccountObject(m)
	if !ok {
		created = bankAccountItem{BIN: bin, BankNumber: num, HolderName: holder}
	}
	if created.BIN == 0 {
		created.BIN = bin
	}
	if created.BankNumber == "" {
		created.BankNumber = num
	}
	if created.HolderName == "" {
		created.HolderName = holder
	}
	if b := findBankByBIN(cached.Banks, created.BIN); b != nil {
		if created.BankName == "" {
			created.BankName = b.ShortName
		}
		if created.BankLogo == "" {
			created.BankLogo = b.Logo
		}
	}
	next := cached.clone()
	next.AccountID = self
	next.LastSyncMS = time.Now().UnixMilli()
	// Exact Zalo PC ordering: keep default at index 0, insert new account immediately below default.
	if len(next.Accounts) > 0 && next.Accounts[0].IsDefault && !created.IsDefault {
		next.Accounts = append([]bankAccountItem{next.Accounts[0], created}, next.Accounts[1:]...)
	} else {
		next.Accounts = append([]bankAccountItem{created}, next.Accounts...)
	}
	next.Total = len(next.Accounts)
	accountTools.mu.Lock()
	accountTools.ensureAccountLocked(key)
	accountTools.transferSnap = next.clone()
	accountTools.transferStatus = toolStateReady
	accountTools.transferErr = accountToolError{}
	accountTools.mu.Unlock()
	_ = saveTransferSnapshotToArchive(self, arch, next)
	return next, created, accountToolError{}
}

func updateTransferAccount(ctx context.Context, c *zalo.Client, arch *archive, accountID int64, bin int, bankNumber, holderName string) (transferSnapshot, bankAccountItem, accountToolError) {
	if c == nil {
		return transferSnapshot{}, bankAccountItem{}, accountToolError{Kind: toolErrSessionExpired, UserMessage: "Cần kết nối tài khoản."}
	}
	if accountID <= 0 {
		return transferSnapshot{}, bankAccountItem{}, accountToolError{Kind: toolErrValidation, UserMessage: "Thiếu mã số tài khoản cần chỉnh sửa."}
	}
	num, holder, err := validateBankAccountInput(bin, bankNumber, holderName)
	if err != nil {
		return transferSnapshot{}, bankAccountItem{}, accountToolError{Kind: toolErrValidation, UserMessage: friendlyErrorVN(err, "Thông tin tài khoản ngân hàng chưa hợp lệ"), Raw: err}
	}
	self := c.SelfID()
	key := "live:" + self.String()
	accountTools.mu.Lock()
	accountTools.ensureAccountLocked(key)
	cached := accountTools.transferSnap.clone()
	accountTools.mu.Unlock()

	payload := map[string]any{
		"account_id":  accountID,
		"bin":         bin,
		"bank_number": num,
		"holder_name": holder,
		"language":    "vi",
	}
	if _, err := c.Transfer.UpdateAccount(ctx, payload); err != nil {
		return cached, bankAccountItem{}, classifyAccountToolError(err)
	}
	next := cached.clone()
	next.AccountID = self
	next.LastSyncMS = time.Now().UnixMilli()
	var updated bankAccountItem
	found := false
	for i := range next.Accounts {
		if next.Accounts[i].AccountID == accountID {
			next.Accounts[i].BIN = bin
			next.Accounts[i].BankNumber = num
			next.Accounts[i].HolderName = holder
			next.Accounts[i].UpdatedAt = next.LastSyncMS
			if b := findBankByBIN(next.Banks, bin); b != nil {
				next.Accounts[i].BankName = b.ShortName
				next.Accounts[i].BankLogo = b.Logo
			}
			updated = next.Accounts[i]
			found = true
			break
		}
	}
	if !found {
		updated = bankAccountItem{ID: strconv.FormatInt(accountID, 10), AccountID: accountID, BIN: bin, BankNumber: num, HolderName: holder, UpdatedAt: next.LastSyncMS}
		if b := findBankByBIN(next.Banks, bin); b != nil {
			updated.BankName = b.ShortName
			updated.BankLogo = b.Logo
		}
		next.Accounts = append(next.Accounts, updated)
	}
	sortBankAccounts(next.Accounts)
	accountTools.mu.Lock()
	accountTools.ensureAccountLocked(key)
	accountTools.transferSnap = next.clone()
	accountTools.transferStatus = toolStateReady
	accountTools.transferErr = accountToolError{}
	accountTools.mu.Unlock()
	_ = saveTransferSnapshotToArchive(self, arch, next)
	return next, updated, accountToolError{}
}

func deleteTransferAccount(ctx context.Context, c *zalo.Client, arch *archive, acct bankAccountItem) (transferSnapshot, accountToolError) {
	if c == nil {
		return transferSnapshot{}, accountToolError{Kind: toolErrSessionExpired, UserMessage: "Cần kết nối tài khoản."}
	}
	if acct.AccountID <= 0 {
		return transferSnapshot{}, accountToolError{Kind: toolErrValidation, UserMessage: "Thiếu mã số tài khoản cần xóa."}
	}
	self := c.SelfID()
	key := "live:" + self.String()
	accountTools.mu.Lock()
	accountTools.ensureAccountLocked(key)
	cached := accountTools.transferSnap.clone()
	accountTools.mu.Unlock()

	// Exact Zalo PC rule (main-startup.js): cannot delete default account when other accounts exist.
	if acct.IsDefault && len(cached.Accounts) > 1 {
		return cached, accountToolError{Kind: toolErrValidation, UserMessage: errCannotDeleteDefaultBank.Error(), Raw: errCannotDeleteDefaultBank}
	}
	payload := map[string]any{
		"account_id": acct.AccountID,
		"is_default": acct.IsDefault,
		"language":   "vi",
	}
	if _, err := c.Transfer.DeleteAccount(ctx, payload); err != nil {
		return cached, classifyAccountToolError(err)
	}
	next := cached.clone()
	next.AccountID = self
	next.LastSyncMS = time.Now().UnixMilli()
	next.Accounts = slices.DeleteFunc(next.Accounts, func(it bankAccountItem) bool { return it.AccountID == acct.AccountID })
	next.Total = len(next.Accounts)
	accountTools.mu.Lock()
	accountTools.ensureAccountLocked(key)
	accountTools.transferSnap = next.clone()
	if len(next.Accounts) == 0 {
		accountTools.transferStatus = toolStateEmpty
	} else {
		accountTools.transferStatus = toolStateReady
	}
	accountTools.transferErr = accountToolError{}
	accountTools.mu.Unlock()
	_ = saveTransferSnapshotToArchive(self, arch, next)
	return next, accountToolError{}
}

// sendTransferCard sends an informational receive-money bank account card via
// TransferService.SendCard ONLY when req.Confirmed is explicitly true.
// It NEVER initiates any money transfer.
func sendTransferCard(ctx context.Context, c *zalo.Client, req transferSendCardReq) (transferSendCardResult, accountToolError) {
	payload, cliID, ts, err := buildTransferSendCardPayload(req)
	if err != nil {
		return transferSendCardResult{}, classifyAccountToolError(err)
	}
	if c == nil {
		return transferSendCardResult{}, accountToolError{Kind: toolErrSessionExpired, UserMessage: "Cần kết nối tài khoản để gửi thẻ nhận tiền."}
	}
	raw, err := c.Transfer.SendCard(ctx, payload)
	if err != nil {
		return transferSendCardResult{}, classifyAccountToolError(err)
	}
	return transferSendCardResult{
		ClientID:    cliID,
		TimestampMS: ts,
		Card:        buildTransferCardData(req.Account, req.Bank, req.Note),
		Payload:     marshalTransferCardPayload(req.Account, req.Bank, req.Note),
		Raw:         raw,
	}, accountToolError{}
}

func formatBankAccountTitle(acct bankAccountItem) string {
	if acct.IsDefault {
		return acct.BankNumber + " · Mặc định"
	}
	return acct.BankNumber
}

func formatBankAccountSubtitle(acct bankAccountItem, banks []bankConfigItem) string {
	bankName := acct.BankName
	if bankName == "" {
		if b := findBankByBIN(banks, acct.BIN); b != nil {
			bankName = b.ShortName
		}
	}
	if bankName == "" && acct.BIN > 0 {
		bankName = fmt.Sprintf("BIN %d", acct.BIN)
	}
	if acct.HolderName != "" && bankName != "" {
		return bankName + " • " + acct.HolderName
	}
	if acct.HolderName != "" {
		return acct.HolderName
	}
	return bankName
}

// transferCardPicker implements the exact Zalo PC "Gửi nhanh số tài khoản" picker
// with mandatory explicit user confirmation before TransferService.SendCard.
func transferCardPicker(slot int, back func()) {
	if groups == nil || slot < 0 || slot >= len(groups.rows) || slot >= len(people) {
		notice("Chọn một cuộc trò chuyện")
		return
	}
	row := groups.rows[slot]
	recipient := people[slot].name
	snap, st, lastErr := currentTransferSnapshot()
	d := newSheet("Gửi nhanh số tài khoản", back)
	again := func() { transferCardPicker(slot, back) }

	var populate func(cur transferSnapshot, curStatus accountToolLoadStatus, curErr accountToolError)
	populate = func(cur transferSnapshot, curStatus accountToolLoadStatus, curErr accountToolError) {
		d.rows = d.rows[:0]
		if curStatus == toolStateBusinessGated {
			d.status = curErr.UserMessage
			d.add("Alert_24_Line", "Tính năng chưa khả dụng trên tài khoản", curErr.UserMessage, nil)
		}
		d.add("outline-settings", "Quản lý số tài khoản", fmt.Sprintf("%d số tài khoản đã lưu", len(cur.Accounts)), func() {
			transferAccountManager(again)
		})
		if online != nil && (curStatus == toolStateError || curStatus == toolStateBusinessGated) {
			d.add("icon-outline-sync", "Thử lại", "Tải lại danh sách số tài khoản", func() {
				d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
					next, ae := syncTransferAccounts(ctx, c, online.archive)
					return func() {
						_, nextSt, nextErr := currentTransferSnapshot()
						if !ae.IsZero() {
							d.status = ae.UserMessage
						} else {
							d.status = ""
						}
						populate(next, nextSt, nextErr)
					}, nil
				})
			})
		}
		if !curErr.IsZero() && curStatus == toolStateError {
			d.status = curErr.UserMessage
		}
		if len(cur.Accounts) == 0 {
			d.add("outline-info", "Chưa có số tài khoản", "Thêm số tài khoản để gửi nhanh mà không cần nhập tay", nil)
			d.add("outline-add-list", "Thêm số tài khoản", "", func() { transferAccountEditor(nil, cur.Banks, again) })
			return
		}
		for _, acct := range cur.Accounts {
			acct := acct
			bank := findBankByBIN(cur.Banks, acct.BIN)
			sub := formatBankAccountSubtitle(acct, cur.Banks)
			d.add("Bank_24_Line", formatBankAccountTitle(acct), sub, func() {
				bankLabel := acct.BankName
				if bankLabel == "" && bank != nil {
					bankLabel = bank.ShortName
				}
				body := fmt.Sprintf("Người nhận: %s\nNgân hàng: %s (BIN %d)\nSố tài khoản: %s\nChủ tài khoản: %s\n\nChỉ chia sẻ thông tin tài khoản nhận tiền, không tự động thực hiện giao dịch chuyển tiền.", recipient, bankLabel, acct.BIN, acct.BankNumber, acct.HolderName)
				confirm("Gửi thẻ tài khoản nhận tiền", body, func() {
					if local != nil {
						card := buildTransferCardData(acct, bank, "")
						text := fmt.Sprintf("[Thông tin nhận tiền] %s · %s · %s", card.BankName, card.AccountNumber, card.HolderName)
						if local.post(slot, text, "", -1) {
							dismissSheet()
							notice("Đã gửi thẻ thông tin nhận tiền")
						}
						return
					}
					if sheet != d {
						return
					}
					req := transferSendCardReq{
						Account:   acct,
						Bank:      bank,
						ThreadID:  row.ID,
						IsGroup:   !row.Direct,
						Confirmed: true,
					}
					d.async(true, func(ctx context.Context, c *zalo.Client) (func(), error) {
						_, ae := sendTransferCard(ctx, c, req)
						if !ae.IsZero() {
							return func() { d.status = ae.UserMessage }, nil
						}
						return func() {
							dismissSheet()
							notice("Đã gửi thẻ tài khoản nhận tiền")
						}, nil
					})
				})
			})
			if mediaURL(acct.BankLogo) {
				d.rows[len(d.rows)-1].image = acct.BankLogo
			}
		}
	}

	populate(snap, st, lastErr)
	if online != nil && local == nil {
		d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
			next, ae := syncTransferAccounts(ctx, c, online.archive)
			return func() {
				_, nextSt, nextErr := currentTransferSnapshot()
				if !ae.IsZero() {
					d.status = ae.UserMessage
				} else {
					d.status = ""
				}
				populate(next, nextSt, nextErr)
			}, nil
		})
	}
}

// transferAccountManager implements the exact Zalo PC "Quản lý số tài khoản" modal.
func transferAccountManager(back func()) {
	snap, st, lastErr := currentTransferSnapshot()
	d := newSheet("Quản lý số tài khoản", back)
	d.hint, d.search, d.keepFirst = "Tìm ngân hàng hoặc số tài khoản", true, true
	again := func() { transferAccountManager(back) }

	var populate func(cur transferSnapshot, curStatus accountToolLoadStatus, curErr accountToolError)
	populate = func(cur transferSnapshot, curStatus accountToolLoadStatus, curErr accountToolError) {
		d.rows = d.rows[:0]
		if curStatus == toolStateBusinessGated {
			d.status = curErr.UserMessage
			d.add("Alert_24_Line", "Tính năng chưa khả dụng trên tài khoản", curErr.UserMessage, nil)
		} else {
			d.add("outline-add-list", "Thêm số tài khoản", "Thêm số tài khoản để gửi nhanh mà không cần nhập tay", func() {
				transferAccountEditor(nil, cur.Banks, again)
			})
		}
		if online != nil {
			d.add("icon-outline-sync", "Tải lại danh sách", "Đồng bộ số tài khoản và danh sách ngân hàng", func() {
				d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
					next, ae := syncTransferAccounts(ctx, c, online.archive)
					return func() {
						_, nextSt, nextErr := currentTransferSnapshot()
						if !ae.IsZero() {
							d.status = ae.UserMessage
						} else {
							d.status = ""
						}
						populate(next, nextSt, nextErr)
					}, nil
				})
			})
		}
		if !curErr.IsZero() && curStatus == toolStateError {
			d.status = curErr.UserMessage
		}
		if len(cur.Accounts) == 0 {
			if curStatus != toolStateBusinessGated {
				d.add("outline-info", "Chưa có số tài khoản", "Thêm số tài khoản để gửi nhanh mà không cần nhập tay", nil)
			}
			return
		}
		for _, acct := range cur.Accounts {
			acct := acct
			sub := formatBankAccountSubtitle(acct, cur.Banks)
			d.add("Bank_24_Line", formatBankAccountTitle(acct), sub, func() {
				transferAccountDetail(acct, cur.Banks, len(cur.Accounts), again)
			})
			if mediaURL(acct.BankLogo) {
				d.rows[len(d.rows)-1].image = acct.BankLogo
			}
		}
	}

	populate(snap, st, lastErr)
	if online != nil && local == nil {
		d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
			next, ae := syncTransferAccounts(ctx, c, online.archive)
			return func() {
				_, nextSt, nextErr := currentTransferSnapshot()
				if !ae.IsZero() {
					d.status = ae.UserMessage
				} else {
					d.status = ""
				}
				populate(next, nextSt, nextErr)
			}, nil
		})
	}
}

func transferAccountDetail(acct bankAccountItem, banks []bankConfigItem, totalAccounts int, back func()) {
	bank := findBankByBIN(banks, acct.BIN)
	card := buildTransferCardData(acct, bank, "")
	d := newSheet(acct.BankNumber, back)
	d.add("Bank_24_Line", card.BankName, acct.HolderName, func() {
		transferCardDetailSheet(card, func() { transferAccountDetail(acct, banks, totalAccounts, back) })
	})
	if mediaURL(acct.BankLogo) {
		d.rows[len(d.rows)-1].image = acct.BankLogo
	}
	if groups != nil && selected >= 0 && selected < len(groups.rows) && selected < len(people) {
		slot := selected
		d.add("TransferOutline", "Gửi nhanh số tài khoản", people[slot].name, func() {
			transferCardPicker(slot, back)
		})
	}
	d.add("outline-copy", "Sao chép số tài khoản", acct.BankNumber, func() {
		if copyText(acct.BankNumber) {
			notice("Đã sao chép số tài khoản")
		}
	})
	d.add("edit-name", "Chỉnh sửa số tài khoản", "", func() {
		cp := acct
		transferAccountEditor(&cp, banks, back)
	})
	d.remove("Xoá số tài khoản", func() {
		if acct.IsDefault && totalAccounts > 1 {
			d.status = errCannotDeleteDefaultBank.Error()
			return
		}
		confirm("Xoá số tài khoản", fmt.Sprintf("Số tài khoản %s • %s sẽ được xóa. Bạn có chắc chắn muốn xóa?", card.BankName, acct.BankNumber), func() {
			if local != nil {
				cur := loadSampleTransferSnapshot()
				cur.Accounts = slices.DeleteFunc(cur.Accounts, func(it bankAccountItem) bool { return it.AccountID == acct.AccountID })
				saveSampleTransferSnapshot(cur)
				dismissSheet()
				notice("Đã xoá số tài khoản")
				if back != nil {
					back()
				}
				return
			}
			if sheet != d {
				return
			}
			d.async(true, func(ctx context.Context, c *zalo.Client) (func(), error) {
				_, ae := deleteTransferAccount(ctx, c, online.archive, acct)
				if !ae.IsZero() {
					return func() { d.status = ae.UserMessage }, nil
				}
				return func() {
					dismissSheet()
					notice("Đã xoá số tài khoản")
					if back != nil {
						back()
					}
				}, nil
			})
		})
	})
}

func transferAccountEditor(existing *bankAccountItem, banks []bankConfigItem, back func()) {
	var cur bankAccountItem
	title := "Thêm số tài khoản"
	okLabel := "Thêm số tài khoản"
	if existing != nil {
		cur = *existing
		title = "Chỉnh sửa số tài khoản"
		okLabel = "Lưu chỉnh sửa"
	}
	var show func()
	show = func() {
		d := newSheet(title, back)
		bankLabel := "Chọn ngân hàng"
		if b := findBankByBIN(banks, cur.BIN); b != nil {
			bankLabel = b.ShortName
			if b.Name != "" && b.Name != b.ShortName {
				bankLabel += " · " + b.Name
			}
		} else if cur.BankName != "" {
			bankLabel = cur.BankName
		}
		d.add("Bank_24_Line", "Ngân hàng", bankLabel, func() {
			x := newSheet("Danh sách ngân hàng", show)
			x.hint, x.search = "Tìm ngân hàng", true
			for _, b := range banks {
				b := b
				sub := b.Name
				if b.BIN == cur.BIN {
					sub = "Đang chọn · " + sub
				}
				x.add("Bank_24_Line", b.ShortName, sub, func() {
					cur.BIN = b.BIN
					cur.BankName = b.ShortName
					cur.BankLogo = b.Logo
					show()
				})
				if mediaURL(b.Logo) {
					x.rows[len(x.rows)-1].image = b.Logo
				}
			}
			if len(banks) == 0 {
				x.add("outline-info", "Chưa tải được danh sách ngân hàng", "Nhấn quay lại và tải lại danh sách", nil)
			}
		})
		numSub := cur.BankNumber
		if numSub == "" {
			numSub = "Nhập số tài khoản"
		}
		d.add("edit-name", "Số tài khoản", numSub, func() {
			form("Số tài khoản", "Nhập số tài khoản", cur.BankNumber, "Xong", show, func(v string) {
				v = strings.TrimSpace(v)
				if _, _, err := validateBankAccountInput(1, v, "VALID HOLDER"); err != nil {
					sheet.status = friendlyErrorVN(err, "Số tài khoản không hợp lệ")
					return
				}
				cur.BankNumber = v
				show()
			})
		})
		holderSub := cur.HolderName
		if holderSub == "" {
			holderSub = "Nhập chủ tài khoản"
		}
		d.add("edit-name", "Chủ tài khoản", holderSub, func() {
			form("Chủ tài khoản", "Nhập chủ tài khoản", cur.HolderName, "Xong", show, func(v string) {
				_, normHolder, err := validateBankAccountInput(1, "0123456789", v)
				if err != nil {
					sheet.status = friendlyErrorVN(err, "Tên chủ tài khoản không hợp lệ")
					return
				}
				cur.HolderName = normHolder
				show()
			})
		})
		d.ok = okLabel
		d.accept = func(string) {
			num, holder, err := validateBankAccountInput(cur.BIN, cur.BankNumber, cur.HolderName)
			if err != nil {
				d.status = friendlyErrorVN(err, "Thông tin tài khoản ngân hàng chưa hợp lệ")
				return
			}
			cur.BankNumber = num
			cur.HolderName = holder
			summary := fmt.Sprintf("%s (BIN %d)\nSố tài khoản: %s\nChủ tài khoản: %s", bankLabel, cur.BIN, num, holder)
			confirm(title, summary, func() {
				if local != nil {
					snap := loadSampleTransferSnapshot()
					if cur.AccountID == 0 {
						var maxID int64 = 100
						for _, it := range snap.Accounts {
							if it.AccountID > maxID {
								maxID = it.AccountID
							}
						}
						cur.AccountID = maxID + 1
						cur.ID = strconv.FormatInt(cur.AccountID, 10)
						cur.IsDefault = len(snap.Accounts) == 0
						snap.Accounts = append(snap.Accounts, cur)
						notice("Đã thêm số tài khoản")
					} else {
						for i := range snap.Accounts {
							if snap.Accounts[i].AccountID == cur.AccountID {
								cur.IsDefault = snap.Accounts[i].IsDefault
								snap.Accounts[i] = cur
								break
							}
						}
						notice("Đã lưu chỉnh sửa")
					}
					saveSampleTransferSnapshot(snap)
					dismissSheet()
					if back != nil {
						back()
					}
					return
				}
				if sheet != d {
					return
				}
				d.async(true, func(ctx context.Context, c *zalo.Client) (func(), error) {
					var ae accountToolError
					if cur.AccountID == 0 {
						_, _, ae = createTransferAccount(ctx, c, online.archive, cur.BIN, num, holder)
					} else {
						_, _, ae = updateTransferAccount(ctx, c, online.archive, cur.AccountID, cur.BIN, num, holder)
					}
					if !ae.IsZero() {
						return func() { d.status = ae.UserMessage }, nil
					}
					return func() {
						dismissSheet()
						if cur.AccountID == 0 {
							notice("Đã thêm số tài khoản")
						} else {
							notice("Đã lưu chỉnh sửa")
						}
						if back != nil {
							back()
						}
					}, nil
				})
			})
		}
	}
	show()
}

// transferCardDetailSheet delegates to the single consolidated Bank Transfer Card
// detail modal (with bank logo, 1-click Copy Account & VietQR preview).
func transferCardDetailSheet(card inbox.TransferCard, _ func()) {
	openTransferCardDetailModal(card)
}
