package desktop

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"image/draw"
	"image/png"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	xdraw "golang.org/x/image/draw"
	"zalo-go/internal/inbox"
)

// qrPhase models the full QR + saved-session login state machine (F-006..F-009).
type qrPhase string

const (
	qrPhaseRestoring      qrPhase = "restoring"
	qrPhaseLoading        qrPhase = "loading"
	qrPhaseReady          qrPhase = "ready"
	qrPhaseScanned        qrPhase = "scanned"
	qrPhaseConfirmed      qrPhase = "confirmed"
	qrPhaseExpired        qrPhase = "expired"
	qrPhaseSessionExpired qrPhase = "session_expired"
	qrPhaseError          qrPhase = "error"
	qrPhaseCancelled      qrPhase = "cancelled"
)

// Package-level login view state readable by branding.go (renderLogin) without
// breaking its existing 4-argument signature across parallel UI workers.
var (
	loginViewPhase     qrPhase
	loginViewDetail    string
	loginViewNotice    string
	loginViewScanned   qrScannedProfile
	loginViewFailure   authFailure
	loginViewRateUntil time.Time
	loginViewNoNetwork bool
	loginViewLang      = "VI"
	loginViewAboutOpen bool
	loginViewHoverZone string
	loginScannedTex    uintptr
	loginScannedTexURL string
	loginAvatarClient  *http.Client // optional test seam for pre-login scanned avatar fetch
)

type qrScannedProfile struct {
	DisplayName string
	AvatarURL   string
	UID         string
}

type qrUpdate struct {
	Phase            qrPhase
	Title            string
	Detail           string
	PNG              []byte
	Scanned          qrScannedProfile
	Failure          authFailure
	Generation       int
	CanManualRefresh bool
	Failed           bool
	RateLimitUntil   time.Time
}

type loginScannedAvatarResult struct {
	url string
	im  *image.NRGBA
}

func currentLoginLang() string {
	if strings.EqualFold(strings.TrimSpace(loginViewLang), "EN") {
		return "EN"
	}
	return "VI"
}

func setLoginLang(lang string) {
	if strings.EqualFold(strings.TrimSpace(lang), "EN") {
		loginViewLang = "EN"
	} else {
		loginViewLang = "VI"
	}
	settingsUI.prefs.Language = loginViewLang
}

func loginRateLimitRemaining(now time.Time) int {
	if loginViewRateUntil.IsZero() {
		return 0
	}
	rem := loginViewRateUntil.Sub(now)
	if rem <= 0 {
		return 0
	}
	return int((rem + time.Second - 1) / time.Second)
}

func decodeLoginScannedAvatar(data []byte, targetSize int) *image.NRGBA {
	if len(data) == 0 || len(data) > avatarMaxBytes {
		return nil
	}
	if targetSize <= 0 {
		targetSize = pcLoginScanAva
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > avatarMaxDim || cfg.Height > avatarMaxDim || int64(cfg.Width)*int64(cfg.Height) > avatarMaxPixels {
		return nil
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	b := src.Bounds()
	if b.Dx() < 1 || b.Dy() < 1 || b.Dx() > avatarMaxDim || b.Dy() > avatarMaxDim || int64(b.Dx())*int64(b.Dy()) > avatarMaxPixels {
		return nil
	}
	im := image.NewNRGBA(image.Rect(0, 0, targetSize, targetSize))
	d := min(b.Dx(), b.Dy())
	cropRect := image.Rect(
		b.Min.X+(b.Dx()-d)/2,
		b.Min.Y+(b.Dy()-d)/2,
		b.Min.X+(b.Dx()-d)/2+d,
		b.Min.Y+(b.Dy()-d)/2+d,
	)
	xdraw.BiLinear.Scale(im, im.Bounds(), src, cropRect, xdraw.Src, nil)
	for y := 0; y < targetSize; y++ {
		for x := 0; x < targetSize; x++ {
			k := y*im.Stride + x*4 + 3
			im.Pix[k] = uint8(int(im.Pix[k]) * int(roundAlpha(x, y, targetSize, targetSize, targetSize/2)) / 255)
		}
	}
	return im
}

func fetchLoginScannedAvatar(ctx context.Context, rawURL string) *image.NRGBA {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return nil
	}
	client := loginAvatarClient
	if client == nil {
		if !avatarURL(rawURL) {
			return nil
		}
		client = &http.Client{Timeout: 6 * time.Second, CheckRedirect: imageRedirectPolicy(false)}
	}
	reqCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.ContentLength > avatarMaxBytes {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, avatarMaxBytes+1))
	if err != nil || int64(len(data)) > avatarMaxBytes {
		return nil
	}
	return decodeLoginScannedAvatar(data, pcLoginScanAva)
}

func clearLoginScannedTexture() {
	if loginScannedTex != 0 && api.DestroyTexture != nil {
		api.DestroyTexture(loginScannedTex)
	}
	loginScannedTex = 0
	loginScannedTexURL = ""
}

type qrAuthDriver interface {
	LoginQR(ctx context.Context, opts zalo.LoginQROptions) error
	HasSavedSession() bool
}

type clientQRDriver struct {
	c *zalo.Client
}

func (d clientQRDriver) LoginQR(ctx context.Context, opts zalo.LoginQROptions) error {
	if d.c == nil || d.c.Auth == nil {
		return zalo.ErrNotAuthenticated
	}
	return d.c.Auth.LoginQR(ctx, opts)
}

func (d clientQRDriver) HasSavedSession() bool {
	if d.c == nil {
		return false
	}
	snap := d.c.Session()
	return validateSessionSnapshot(snap) == nil
}

type qrControllerConfig struct {
	ForceQR          bool
	InitialReason    string
	AutoRefreshDelay time.Duration // <= 0 holds qrPhaseExpired until explicit Retry/Refresh
	RateLimitDelay   time.Duration // optional override for deterministic rate-limit tests
}

type qrLoginController struct {
	ctx        context.Context
	cancel     context.CancelFunc
	driver     qrAuthDriver
	cfg        qrControllerConfig
	updates    chan qrUpdate
	wake       chan struct{}
	done       chan struct{}
	generation atomic.Int64

	mu               sync.Mutex
	attemptCancel    context.CancelFunc
	refreshRequested bool
	scannedProfile   qrScannedProfile
	phase            qrPhase
}

func newQRLoginController(parent context.Context, driver qrAuthDriver, cfg qrControllerConfig) *qrLoginController {
	ctx, cancel := context.WithCancel(parent)
	ctrl := &qrLoginController{
		ctx:     ctx,
		cancel:  cancel,
		driver:  driver,
		cfg:     cfg,
		updates: make(chan qrUpdate, 16),
		wake:    make(chan struct{}, 1),
		done:    make(chan struct{}),
		phase:   qrPhaseLoading,
	}
	go ctrl.run()
	return ctrl
}

func (c *qrLoginController) Updates() <-chan qrUpdate { return c.updates }

func (c *qrLoginController) Phase() qrPhase {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.phase
}

func (c *qrLoginController) Generation() int {
	return int(c.generation.Load())
}

// NotifyScanned records scanned user displayName/avatar when provided by the auth driver.
func (c *qrLoginController) NotifyScanned(profile qrScannedProfile) {
	c.mu.Lock()
	c.scannedProfile = profile
	current := c.phase
	c.mu.Unlock()
	if current == qrPhaseScanned {
		c.emit(qrUpdate{
			Phase:      qrPhaseScanned,
			Title:      "Chờ xác nhận",
			Detail:     profile.DisplayName,
			Scanned:    profile,
			Generation: c.Generation(),
		})
	}
}

// Refresh cancels any in-flight QR poll and requests a brand-new QR code immediately.
func (c *qrLoginController) Refresh() {
	c.mu.Lock()
	c.refreshRequested = true
	cancelAttempt := c.attemptCancel
	c.mu.Unlock()
	if cancelAttempt != nil {
		cancelAttempt()
	}
	c.signalWake()
}

// Retry resumes the login loop after an error or expiration.
func (c *qrLoginController) Retry() {
	c.signalWake()
}

func (c *qrLoginController) Close() {
	c.cancel()
	c.mu.Lock()
	cancelAttempt := c.attemptCancel
	c.mu.Unlock()
	if cancelAttempt != nil {
		cancelAttempt()
	}
	<-c.done
}

func (c *qrLoginController) signalWake() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

func (c *qrLoginController) emit(u qrUpdate) {
	c.mu.Lock()
	c.phase = u.Phase
	c.mu.Unlock()
	select {
	case c.updates <- u:
		wakeUI()
	case <-c.ctx.Done():
	}
}

func (c *qrLoginController) setAttemptCancel(fn context.CancelFunc) {
	c.mu.Lock()
	c.attemptCancel = fn
	c.mu.Unlock()
}

func (c *qrLoginController) consumeRefresh() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.refreshRequested {
		return false
	}
	c.refreshRequested = false
	return true
}

func (c *qrLoginController) clearScanned() {
	c.mu.Lock()
	c.scannedProfile = qrScannedProfile{}
	c.mu.Unlock()
}

func (c *qrLoginController) currentScanned() qrScannedProfile {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.scannedProfile
}

func (c *qrLoginController) run() {
	defer close(c.done)
	force := c.cfg.ForceQR
	reason := c.cfg.InitialReason
	if reason != "" {
		c.emit(qrUpdate{
			Phase:  qrPhaseSessionExpired,
			Title:  "Phiên đã hết hạn",
			Detail: reason,
		})
	}
	for c.ctx.Err() == nil {
		c.clearScanned()
		attemptingRestore := !force && c.driver != nil && c.driver.HasSavedSession()
		if attemptingRestore {
			c.emit(qrUpdate{
				Phase:  qrPhaseRestoring,
				Title:  "Đang kiểm tra phiên đăng nhập",
				Detail: reason,
			})
		} else {
			c.emit(qrUpdate{
				Phase:  qrPhaseLoading,
				Title:  "Đang lấy mã QR",
				Detail: reason,
			})
		}
		attemptCtx, attemptCancel := context.WithCancel(c.ctx)
		c.setAttemptCancel(attemptCancel)
		err := c.driver.LoginQR(attemptCtx, zalo.LoginQROptions{
			Force: force,
			OnQRImage: func(b []byte) {
				if attemptCtx.Err() != nil {
					return
				}
				gen := int(c.generation.Add(1))
				c.emit(qrUpdate{
					Phase:            qrPhaseReady,
					Title:            "Quét mã QR để đăng nhập",
					Detail:           reason,
					PNG:              append([]byte(nil), b...),
					Generation:       gen,
					CanManualRefresh: true,
				})
			},
			OnScanned: func(info zalo.QRScanInfo) {
				if attemptCtx.Err() != nil {
					return
				}
				c.NotifyScanned(qrScannedProfile{
					DisplayName: strings.TrimSpace(info.DisplayName),
					AvatarURL:   sanitizeAvatarURL(info.Avatar),
					UID:         strings.TrimSpace(info.UID.String()),
				})
			},
			OnState: func(state zalo.QRState) {
				if attemptCtx.Err() != nil {
					return
				}
				switch state {
				case zalo.QRStateRequesting:
					c.emit(qrUpdate{
						Phase:      qrPhaseLoading,
						Title:      "Đang lấy mã QR",
						Detail:     reason,
						Generation: c.Generation(),
					})
				case zalo.QRStateWaitingScan:
					c.emit(qrUpdate{
						Phase:            qrPhaseReady,
						Title:            "Quét mã QR để đăng nhập",
						Detail:           reason,
						Generation:       c.Generation(),
						CanManualRefresh: true,
					})
				case zalo.QRStateWaitingConfirm:
					prof := c.currentScanned()
					c.emit(qrUpdate{
						Phase:      qrPhaseScanned,
						Title:      "Chờ xác nhận",
						Detail:     prof.DisplayName,
						Scanned:    prof,
						Generation: c.Generation(),
					})
				case zalo.QRStateAuthenticated:
					c.emit(qrUpdate{
						Phase:      qrPhaseConfirmed,
						Title:      "Đã đăng nhập",
						Generation: c.Generation(),
					})
				}
			},
		})
		attemptCancel()
		c.setAttemptCancel(nil)

		if c.ctx.Err() != nil {
			c.emit(qrUpdate{Phase: qrPhaseCancelled, Title: "Đã hủy đăng nhập", Generation: c.Generation()})
			return
		}
		if err == nil {
			if c.Phase() != qrPhaseConfirmed {
				c.emit(qrUpdate{Phase: qrPhaseConfirmed, Title: "Đã đăng nhập", Generation: c.Generation()})
			}
			return
		}
		if c.consumeRefresh() {
			force = true
			reason = ""
			continue
		}
		failure := classifyAuthError(err)
		if failure.Kind == authErrCancelled {
			c.emit(qrUpdate{Phase: qrPhaseCancelled, Title: failure.UserMessage, Failure: failure, Generation: c.Generation()})
			return
		}
		if failure.Kind == authErrQRExpired {
			force = true
			c.emit(qrUpdate{
				Phase:            qrPhaseExpired,
				Title:            "Mã QR đã hết hạn",
				Detail:           failure.UserMessage,
				Failure:          failure,
				Generation:       c.Generation(),
				CanManualRefresh: true,
			})
			if c.cfg.AutoRefreshDelay > 0 {
				timer := time.NewTimer(c.cfg.AutoRefreshDelay)
				select {
				case <-c.ctx.Done():
					timer.Stop()
					c.emit(qrUpdate{Phase: qrPhaseCancelled, Title: "Đã hủy đăng nhập", Generation: c.Generation()})
					return
				case <-c.wake:
					timer.Stop()
					c.consumeRefresh()
				case <-timer.C:
				}
			} else {
				select {
				case <-c.ctx.Done():
					c.emit(qrUpdate{Phase: qrPhaseCancelled, Title: "Đã hủy đăng nhập", Generation: c.Generation()})
					return
				case <-c.wake:
					c.consumeRefresh()
				}
			}
			continue
		}
		if failure.Kind == authErrRateLimited {
			force = true
			waitDur := failure.RetryAfter
			if c.cfg.RateLimitDelay > 0 {
				waitDur = c.cfg.RateLimitDelay
			}
			if waitDur <= 0 {
				waitDur = defaultQRRateLimitWait
			}
			until := time.Now().Add(waitDur)
			c.emit(qrUpdate{
				Phase:            qrPhaseError,
				Title:            failure.UserMessage,
				Detail:           failure.Detail,
				Failure:          failure,
				Generation:       c.Generation(),
				CanManualRefresh: false,
				Failed:           true,
				RateLimitUntil:   until,
			})
			timer := time.NewTimer(waitDur)
			select {
			case <-c.ctx.Done():
				timer.Stop()
				c.emit(qrUpdate{Phase: qrPhaseCancelled, Title: "Đã hủy đăng nhập", Generation: c.Generation()})
				return
			case <-timer.C:
				c.consumeRefresh()
			}
			continue
		}
		if attemptingRestore && failure.RequiresRelogin {
			// Saved session expired/revoked: transition directly to fresh QR with clear reason, never fake live mode.
			force = true
			reason = failure.UserMessage
			c.emit(qrUpdate{
				Phase:      qrPhaseSessionExpired,
				Title:      "Phiên đã hết hạn",
				Detail:     failure.UserMessage,
				Failure:    failure,
				Generation: c.Generation(),
			})
			continue
		}
		force = true
		c.emit(qrUpdate{
			Phase:            qrPhaseError,
			Title:            failure.UserMessage,
			Detail:           failure.Detail,
			Failure:          failure,
			Generation:       c.Generation(),
			CanManualRefresh: true,
			Failed:           true,
		})
		select {
		case <-c.ctx.Done():
			c.emit(qrUpdate{Phase: qrPhaseCancelled, Title: "Đã hủy đăng nhập", Generation: c.Generation()})
			return
		case <-c.wake:
			c.consumeRefresh()
		}
	}
	c.emit(qrUpdate{Phase: qrPhaseCancelled, Title: "Đã hủy đăng nhập", Generation: c.Generation()})
}

func runLive(c *zalo.Client) {
	rootCtx, rootCancel := context.WithCancel(context.Background())
	defer rootCancel()

	curClient := c
	ownedClient := false
	defer func() {
		if ownedClient && curClient != nil {
			_ = curClient.Close()
			if curClient.Handle != nil {
				curClient.Handle.Wait()
			}
		}
	}()

	var reloginReason string
	forceQR := false

	for {
		if !signInWithReason(rootCtx, curClient, reloginReason, forceQR) {
			return
		}
		reloginReason = ""
		forceQR = false
		clearScaledTextures()
		debug.FreeOSMemory()

		clear(viewerSavedPaths)
		sessionCtx, sessionCancel := context.WithCancel(withSavedPhotoSession(rootCtx))
		restoreMainWindowBounds(nil)
		api.SetWindowTitle(win, "Zalo")

		s := inbox.NewPrivate()
		s.SetWake(wakeUI)
		unbind := s.Bind(curClient)
		installGroups(s, 128)
		var wg sync.WaitGroup
		resetThreadPolicies()
		online = startNetwork(sessionCtx, curClient, &wg)
		applyAudio(audioChoices{})

		if remember {
			root, self := filepath.Dir(sessionPath), curClient.SelfID()
			docsID := cloudOfMeThreadID(curClient)
			var docsErr error
			cache, err := awaitLoginArchive(sessionCtx, func(ctx context.Context) (*archive, error) {
				a, err := openArchiveContext(ctx, root, self)
				if err == nil && docsID != "" {
					docsErr = a.prepareDocumentView(ctx, docsID, true)
				}
				return a, err
			})
			if err == nil {
				err = screenLock.load(cache)
			}
			if err != nil {
				sessionCancel()
				online.close()
				unbind()
				_ = curClient.Close()
				wg.Wait()
				if curClient.Handle != nil {
					curClient.Handle.Wait()
				}
				if cache != nil {
					_ = cache.close()
				}
				_ = s.Close()
				resetThreadPolicies()
				online = nil
				if err != context.Canceled {
					api.ShowSimpleMessageBox(0x10, "Zalo", "Không đọc được lịch sử hoặc cài đặt mã khóa. Phiên đã lưu chưa được mở. Dữ liệu cũ vẫn được giữ nguyên.", win)
				}
				return
			}
			online.attachArchive(cache)
			if docsErr != nil {
				notice("Chưa đối chiếu được lịch sử xóa trong My Documents")
			}
			sessionPhotos(sessionCtx).attach(cache, s)
			s.SetSink(cache)
			restoreMainWindowBounds(cache)
			p, e := cache.prefs()
			if e != nil {
				online.saver.blocked = true
				notice("Không đọc được bản nháp trên máy. Đã giữ nguyên dữ liệu cũ.")
			} else {
				maps.Copy(online.drafts, p.Drafts)
				online.draftMarks = p.DraftMarks
				applyAudio(p.Audio)
				s.ReplacePins(cachedPinOrder(p), s.PinRevision())
				online.restore = p.Selected
				if p.Dark {
					theme = night
				}
			}
		}
		// A private login must also reset the previous account's call filters.
		loadSettingsModalPrefs()
		// Do not mark slot zero read while the saved thread is still loading.
		selected = -1
		s.Select(-1)

		personal()
		online.initHidden()
		online.initSharing()
		online.restoreQueue()
		online.openDirectory(s)
		photos = startAvatars(sessionCtx, &wg)
		previews = startPreviews(sessionCtx, &wg)
		online.refreshPreviews()
		wg.Go(func() { loadProfile(sessionCtx, curClient, s, photos.account) })
		toolArch := online.archive
		wg.Go(func() {
			toolCtx, toolCancel := context.WithTimeout(sessionCtx, 15*time.Second)
			defer toolCancel()
			preloadAccountTools(toolCtx, curClient, toolArch)
			wakeUI()
		})

		var revokedMu sync.Mutex
		sessionStop := make(chan error, 1)
		stopSessionLoop := func(reason string) {
			revokedMu.Lock()
			if reloginReason == "" {
				reloginReason = reason
				select {
				case sessionStop <- nil:
				default:
				}
				wakeUI()
			}
			revokedMu.Unlock()
		}

		connectionDown.Store(false)
		sessCtrl := newSessionController(curClient)
		var refreshProbe atomic.Bool
		_, stopListener, listenErr := startClientListener(sessionCtx, curClient, func(f authFailure) {
			stopSessionLoop(f.UserMessage)
		}, func() {
			connectionDown.Store(true)
			wakeUI()
			if !refreshProbe.CompareAndSwap(false, true) {
				return
			}
			wg.Go(func() {
				defer refreshProbe.Store(false)
				probeCtx, probeCancel := context.WithTimeout(sessionCtx, 10*time.Second)
				defer probeCancel()
				if f := sessCtrl.Refresh(probeCtx); f.RequiresRelogin {
					stopSessionLoop(f.UserMessage)
				}
			})
		})
		if listenErr != nil {
			f := classifyAuthError(listenErr)
			if f.RequiresRelogin {
				stopSessionLoop(f.UserMessage)
			} else {
				connectionDown.Store(true)
			}
		}

		if online.archive != nil {
			online.recoverPhoneTransfer(phoneTransferForNetwork(online))
		}
		sessionNetwork := online
		wg.Go(func() {
			loadGroups(sessionCtx, curClient, s)
			sessionNetwork.loadPinned(sessionCtx)
			sessionNetwork.repairImportedThreads(sessionCtx, toolArch)
		})
		loop(sessionStop, false)

		signOut := consumeSignOutMode(exitRequested)
		exitRequested = false
		forgetLocal := signOut == signOutForgetLocal
		logoutOnly := signOut == signOutLogoutOnly
		var archiveDir string
		if online != nil && online.archive != nil {
			archiveDir = online.archive.dir
		}

		sessionCancel()
		stopListener()
		curClient.SetQueueCursorStore(nil)
		unbind()
		wg.Wait()
		sessionNetwork.finishSeenRetries(forgetLocal || logoutOnly)
		sessionPhotos(sessionCtx).shutdown(forgetLocal)

		if forgetLocal || logoutOnly {
			logoutCtx, logoutCancel := context.WithTimeout(context.Background(), 5*time.Second)
			res := performSignOut(logoutCtx, curClient, signOutLogoutOnly, signOutOptions{})
			logoutCancel()
			if res.Err != nil {
				// Best-effort server logout; local credentials/data are still cleared per user choice.
				_ = res.Err
			}
		}

		_ = curClient.Close()
		if curClient.Handle != nil {
			curClient.Handle.Wait()
		}

		if online != nil && online.archive != nil {
			flushWindowBoundsNow()
			a := online.archive
			s.SetSink(nil)
			if !forgetLocal && !online.directory.broken && online.directory.loading == nil && len(groups.rows) > 0 {
				rows, _, _ := s.Snapshot(nil, nil)
				names := storedNames(rows)
				if err := a.writeSetting(directoryKey, names); err != nil {
					storageWarning()
				}
			}
			if !forgetLocal && !online.saver.blocked {
				id := online.current
				if selected >= 0 && selected < len(groups.rows) {
					id = groups.rows[selected].ID
					online.saveDraft(id, draft)
				}
				if online.restore != "" {
					id = online.restore
				}
				if err := a.savePrefs(online.preferences(id)); err != nil {
					storageWarning()
				}
			}
			if err := a.close(); err != nil {
				storageWarning()
			}
			if forgetLocal {
				if err := removeArchiveFiles(archiveDir); err != nil {
					storageWarning()
				}
			}
		}
		_ = s.Close()
		resetThreadPolicies()
		clear(viewerSavedPaths)
		online = nil

		if forgetLocal {
			if sessionPath != "" {
				if err := os.Remove(sessionPath); err != nil && !os.IsNotExist(err) {
					storageWarning()
				}
			}
			return
		}

		revokedMu.Lock()
		nextReason := reloginReason
		revokedMu.Unlock()
		if logoutOnly && nextReason == "" {
			nextReason = "Đã đăng xuất tài khoản. Quét mã QR để đăng nhập lại."
		}
		if nextReason == "" {
			return
		}

		// Session expired or revoked: clear stale auth credentials (keeping encrypted archive)
		// and open a fresh Client + login screen with explicit reason.
		if remember && sessionPath != "" {
			_ = os.Remove(sessionPath)
		}
		cfg, err := clientConfig(remember)
		if err != nil {
			return
		}
		nextClient, err := zalo.NewClient(cfg)
		if err != nil {
			api.ShowSimpleMessageBox(0x10, "Zalo", nextReason, win)
			return
		}
		curClient = nextClient
		ownedClient = true
		forceQR = true
		applyLoginWindowConstraints()
		W, H = loginWinW, loginWinH
		applyLogicalWindowSize(W, H)
		api.SetWindowPosition(win, 0x2fff0000, 0x2fff0000)
		api.SetWindowTitle(win, "Zalo")
	}
}

func loginMenuRects() (panel, themeRow, langVIRow, langENRow, aboutRow shellRect) {
	panel = shellRect{10, pcLoginTitleH + 2, 258, 224}
	themeRow = shellRect{panel.X + 6, panel.Y + 38, panel.W - 12, 34}
	langVIRow = shellRect{panel.X + 6, panel.Y + 104, panel.W - 12, 30}
	langENRow = shellRect{panel.X + 6, panel.Y + 134, panel.W - 12, 30}
	aboutRow = shellRect{panel.X + 6, panel.Y + 170, panel.W - 12, 34}
	return
}

func loginAboutDialogRects() (card, closeBtn shellRect) {
	cw, ch := min(336, max(240, W-48)), 196
	cx, cy := (W-cw)/2, (H-ch)/2
	card = shellRect{cx, cy, cw, ch}
	closeBtn = shellRect{cx + cw - 92, cy + ch - 44, 76, 30}
	return
}

func resolveLoginHover(lx, ly int, menu, about bool) string {
	if lx < 0 || ly < 0 || lx >= W || ly >= H {
		return ""
	}
	if about {
		_, closeBtn := loginAboutDialogRects()
		if closeBtn.contains(lx, ly) {
			return "about:close"
		}
		return ""
	}
	if menu {
		_, themeRow, langVIRow, langENRow, aboutRow := loginMenuRects()
		switch {
		case themeRow.contains(lx, ly):
			return "menu:theme"
		case langVIRow.contains(lx, ly):
			return "menu:lang-vi"
		case langENRow.contains(lx, ly):
			return "menu:lang-en"
		case aboutRow.contains(lx, ly):
			return "menu:about"
		}
	}
	l := computeLoginShellLayout(W, H, 100)
	switch {
	case l.CloseBtn.contains(lx, ly):
		return "close"
	case l.MinBtn.contains(lx, ly):
		return "min"
	case l.MenuBtn.contains(lx, ly):
		return "menu"
	case l.QRMask.contains(lx, ly):
		return "qr-mask"
	}
	return ""
}

func handleLoginKeyEvent(code int, ctrl bool, menu, about *bool, canRefresh, failed bool, ctrlQR *qrLoginController) (keepRunning, dirty, retried bool) {
	if ctrl && (code == 'q' || code == 'Q') {
		return false, false, false
	}
	if code == 27 {
		if about != nil && *about {
			*about = false
			return true, true, false
		}
		if menu != nil && *menu {
			*menu = false
			return true, true, false
		}
		// Esc on login screen NEVER quits the application (use Ctrl+Q or titlebar Close).
		return true, false, false
	}
	if about != nil && *about {
		if code == 13 {
			*about = false
			return true, true, false
		}
		return true, false, false
	}
	if loginRateLimitRemaining(time.Now()) > 0 {
		return true, false, false
	}
	if (code == 'r' || code == 'R' || code == 0x4000003e) && canRefresh {
		loginViewNotice = ""
		if ctrlQR != nil {
			ctrlQR.Refresh()
		}
		return true, true, true
	}
	if code == 13 && (loginViewPhase == qrPhaseExpired || failed) {
		loginViewNotice = ""
		if ctrlQR != nil {
			ctrlQR.Retry()
		}
		return true, true, true
	}
	return true, false, false
}

func handleLoginClick(lx, ly int, menu, about *bool, failed bool, ctrlQR *qrLoginController) (keepRunning, dirty, startDrag, retried bool) {
	if about != nil && *about {
		card, closeBtn := loginAboutDialogRects()
		if closeBtn.contains(lx, ly) || !card.contains(lx, ly) {
			*about = false
			return true, true, false, false
		}
		return true, false, false, false
	}
	if menu != nil && *menu {
		panel, themeRow, langVIRow, langENRow, aboutRow := loginMenuRects()
		switch {
		case themeRow.contains(lx, ly):
			toggle()
		case langVIRow.contains(lx, ly):
			setLoginLang("VI")
		case langENRow.contains(lx, ly):
			setLoginLang("EN")
		case aboutRow.contains(lx, ly):
			if about != nil {
				*about = true
			}
		case panel.contains(lx, ly):
			return true, false, false, false
		}
		*menu = false
		return true, true, false, false
	}
	l := computeLoginShellLayout(W, H, 100)
	if l.TitleBar.contains(lx, ly) {
		switch {
		case l.MenuBtn.contains(lx, ly):
			if menu != nil {
				*menu = true
			}
			return true, true, false, false
		case l.CloseBtn.contains(lx, ly):
			return false, false, false, false
		case l.MinBtn.contains(lx, ly):
			if win != 0 && api.MinimizeWindow != nil {
				api.MinimizeWindow(win)
			}
			return true, false, false, false
		default:
			return true, false, !nativeHitTestActive, false
		}
	}
	if (loginViewPhase == qrPhaseExpired || failed) && loginRateLimitRemaining(time.Now()) == 0 && l.QRMask.contains(lx, ly) {
		loginViewNotice = ""
		if ctrlQR != nil {
			ctrlQR.Retry()
		}
		return true, true, false, true
	}
	return true, false, false, false
}

func signIn(parent context.Context, c *zalo.Client) bool {
	return signInWithReason(parent, c, "", false)
}

func signInWithReason(parent context.Context, c *zalo.Client, initialReason string, forceQR bool) bool {
	applyLoginWindowConstraints()
	W, H = loginWinW, loginWinH
	applyLogicalWindowSize(W, H)
	api.SetWindowTitle(win, "Zalo")

	if settingsUI.prefs.Language != "" {
		setLoginLang(settingsUI.prefs.Language)
	}

	ctrl := newQRLoginController(parent, clientQRDriver{c: c}, qrControllerConfig{
		ForceQR:          forceQR,
		InitialReason:    initialReason,
		AutoRefreshDelay: 0, // Hold qrPhaseExpired until explicit user click/Enter/r/F5
	})
	defer ctrl.Close()
	defer func() {
		clearLoginScannedTexture()
		loginViewPhase = ""
		loginViewDetail = ""
		loginViewNotice = ""
		loginViewScanned = qrScannedProfile{}
		loginViewFailure = authFailure{}
		loginViewRateUntil = time.Time{}
		loginViewNoNetwork = false
		loginViewAboutOpen = false
		loginViewHoverZone = ""
	}()

	var qr uintptr
	clearQR := func() {
		if qr != 0 {
			api.DestroyTexture(qr)
			qr = 0
		}
	}
	defer clearQR()

	avatarCh := make(chan loginScannedAvatarResult, 4)
	fetchedAvatarURL := ""
	var avatarCancel context.CancelFunc
	stopAvatarFetch := func() {
		if avatarCancel != nil {
			avatarCancel()
			avatarCancel = nil
		}
		fetchedAvatarURL = ""
	}
	defer stopAvatarFetch()

	title := "Đang kiểm tra phiên đăng nhập"
	if initialReason != "" {
		title = initialReason
	}
	loginViewPhase = qrPhaseRestoring
	loginViewDetail = initialReason
	loginViewNotice = initialReason
	loginViewRateUntil = time.Time{}
	loginViewNoNetwork = false
	loginViewAboutOpen = false
	loginViewHoverZone = ""
	menu := false
	dirty, failed, canRefresh := true, false, false
	lastCountdownSec := -1

	for {
		clearWakeUI()
	drainAvatars:
		for {
			select {
			case av := <-avatarCh:
				if av.im != nil && loginViewPhase == qrPhaseScanned && av.url == loginViewScanned.AvatarURL {
					clearLoginScannedTexture()
					loginScannedTex = makeTexture(av.im.Bounds().Dx(), av.im.Bounds().Dy())
					check(api.UpdateTexture(loginScannedTex, nil, &av.im.Pix[0], int32(av.im.Stride)))
					loginScannedTexURL = av.url
					dirty = true
				}
			default:
				break drainAvatars
			}
		}
	drainUpdates:
		for {
			select {
			case u := <-ctrl.Updates():
				dirty = true
				canRefresh = u.CanManualRefresh
				loginViewPhase = u.Phase
				loginViewDetail = u.Detail
				loginViewScanned = u.Scanned
				loginViewFailure = u.Failure
				if !u.RateLimitUntil.IsZero() {
					loginViewRateUntil = u.RateLimitUntil
				} else if u.Phase != qrPhaseError || u.Failure.Kind != authErrRateLimited {
					loginViewRateUntil = time.Time{}
				}
				if u.Phase == qrPhaseSessionExpired && u.Detail != "" {
					loginViewNotice = u.Detail
				}
				if u.Phase != qrPhaseScanned {
					stopAvatarFetch()
					clearLoginScannedTexture()
				}
				if len(u.PNG) > 0 {
					clearQR()
					im, e := png.Decode(bytes.NewReader(u.PNG))
					if e != nil {
						failed = true
						canRefresh = true
						loginViewPhase = qrPhaseError
						title = "Không lấy được mã QR"
					} else {
						pix := image.NewNRGBA(im.Bounds())
						draw.Draw(pix, pix.Bounds(), im, im.Bounds().Min, draw.Src)
						qr = makeTexture(pix.Bounds().Dx(), pix.Bounds().Dy())
						check(api.UpdateTexture(qr, nil, &pix.Pix[0], int32(pix.Stride)))
						clear(pix.Pix)
						failed = false
						loginViewNoNetwork = false
						title = u.Title
					}
				} else {
					switch u.Phase {
					case qrPhaseConfirmed:
						return true
					case qrPhaseCancelled:
						return false
					case qrPhaseError:
						if u.Failure.Kind != authErrRateLimited {
							clearQR()
						}
						failed = true
						loginViewNoNetwork = u.Failure.Kind == authErrNetwork
						title = u.Title
					case qrPhaseExpired:
						// Keep previous QR texture mounted dimmed underneath translucent --WA80 mask!
						failed = false
						loginViewNoNetwork = false
						title = u.Title
					case qrPhaseRestoring, qrPhaseLoading, qrPhaseSessionExpired:
						clearQR()
						failed = false
						title = u.Title
						if u.Phase == qrPhaseSessionExpired && u.Detail != "" {
							title = u.Detail
						}
					case qrPhaseReady:
						failed = false
						loginViewNoNetwork = false
						title = u.Title
					case qrPhaseScanned:
						clearQR()
						failed = false
						loginViewNoNetwork = false
						loginViewNotice = ""
						title = "Chờ xác nhận"
						if avURL := strings.TrimSpace(u.Scanned.AvatarURL); avURL != "" && avURL != fetchedAvatarURL && avURL != loginScannedTexURL {
							stopAvatarFetch()
							fetchedAvatarURL = avURL
							fCtx, fCancel := context.WithCancel(parent)
							avatarCancel = fCancel
							go func(ctx context.Context, cancel context.CancelFunc, urlStr string) {
								defer cancel()
								im := fetchLoginScannedAvatar(ctx, urlStr)
								if im == nil {
									return
								}
								select {
								case avatarCh <- loginScannedAvatarResult{url: urlStr, im: im}:
									wakeUI()
								case <-ctx.Done():
								}
							}(fCtx, fCancel, avURL)
						}
					}
				}
			default:
				break drainUpdates
			}
		}

		curCountdownSec := loginRateLimitRemaining(time.Now())
		if curCountdownSec != lastCountdownSec {
			lastCountdownSec = curCountdownSec
			dirty = true
		}

		if shouldRenderFrame(dirty, windowHidden, windowMinimized) {
			renderLogin(qr, title, failed, menu)
			api.RenderPresent(renderer)
			api.SetWindowTitle(win, "Zalo")
			dirty = false
		}

		waitMS := int32(loginSafetyCapMS)
		if curCountdownSec > 0 {
			rem := time.Until(loginViewRateUntil)
			if rem > 0 {
				subSec := rem % time.Second
				if subSec <= 0 {
					subSec = time.Second
				}
				ms := int32((subSec + time.Millisecond - 1) / time.Millisecond)
				if ms < 50 {
					ms = 50
				}
				if ms < waitMS {
					waitMS = ms
				}
			}
		}
		var ev [64]byte
		if api.WaitEventTimeout(&ev, waitMS) == 0 {
			continue
		}
		code := binary.LittleEndian.Uint32(ev[:])
		if isWakeEvent(code) {
			clearWakeUI()
			continue
		}
		val := int(int32(binary.LittleEndian.Uint32(ev[20:])))
		switch code {
		case 0x1000:
			dropFile(&ev)
		case 0x100:
			return false
		case 0x200:
			switch ev[12] {
			case sdlWindowEventClose:
				return false
			case sdlWindowEventHidden:
				windowHidden = true
				windowFocused = false
			case sdlWindowEventMinimized:
				windowMinimized = true
				windowFocused = false
			case sdlWindowEventShown, sdlWindowEventExposed, sdlWindowEventRestored:
				windowHidden = false
				windowMinimized = false
				dirty = true
			case sdlWindowEventResized, sdlWindowEventSizeChanged:
				syncWindowSize()
				dirty = true
			case sdlWindowEventMoved, sdlWindowEventDisplayChanged:
				if syncWindowDisplayDPI() {
					dirty = true
				}
			case sdlWindowEventLeave:
				if loginViewHoverZone != "" {
					loginViewHoverZone = ""
					dirty = true
				}
			case sdlWindowEventFocusGained:
				windowFocused = true
				windowHidden = false
				windowMinimized = false
			case sdlWindowEventFocusLost:
				windowFocused = false
			}
		case 0x400:
			if dragging && !nativeHitTestActive && binary.LittleEndian.Uint32(ev[16:])&1 != 0 {
				var mx, my int32
				api.GetGlobalMouseState(&mx, &my)
				api.SetWindowPosition(win, mx-grabX, my-grabY)
			} else {
				lx := windowToLogicalPx(val)
				ly := windowToLogicalPx(int(int32(binary.LittleEndian.Uint32(ev[24:]))))
				if nextHover := resolveLoginHover(lx, ly, menu, loginViewAboutOpen); nextHover != loginViewHoverZone {
					loginViewHoverZone = nextHover
					dirty = true
				}
			}
		case 0x402:
			dragging = false
		case 0x401:
			lx := windowToLogicalPx(val)
			ly := windowToLogicalPx(int(int32(binary.LittleEndian.Uint32(ev[24:]))))
			keep, d, startDrag, retried := handleLoginClick(lx, ly, &menu, &loginViewAboutOpen, failed, ctrl)
			if !keep {
				return false
			}
			if d {
				dirty = true
			}
			if retried {
				failed = false
			}
			if startDrag {
				dragging = true
				grabX = int32(val)
				grabY = int32(binary.LittleEndian.Uint32(ev[24:]))
			}
		case 0x300:
			ctrlMod := ev[24]&0xc0 != 0
			keep, d, retried := handleLoginKeyEvent(val, ctrlMod, &menu, &loginViewAboutOpen, canRefresh, failed, ctrl)
			if !keep {
				return false
			}
			if d {
				dirty = true
			}
			if retried {
				failed = false
			}
		}
	}
}
