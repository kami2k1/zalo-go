package desktop

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"os"
	"runtime"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func makeP6CSolidPNG(t *testing.T, w, h int, c color.NRGBA) []byte {
	t.Helper()
	im := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			im.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, im); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func makeP6CSDLKeyDownEvent(code int, ctrl, shift, alt bool) [64]byte {
	var ev [64]byte
	binary.LittleEndian.PutUint32(ev[0:4], 0x300)
	binary.LittleEndian.PutUint32(ev[20:24], uint32(int32(code)))
	var mod uint16
	if shift {
		mod |= 0x0001
	}
	if ctrl {
		mod |= 0x0040
	}
	if alt {
		mod |= 0x0100
	}
	binary.LittleEndian.PutUint16(ev[24:26], mod)
	return ev
}

func TestLoginP6COnScannedAndPreLoginAvatarDownload(t *testing.T) {
	pngQR := tinyQRPNG(t, 42)
	avatarPNG := makeP6CSolidPNG(t, 64, 64, color.NRGBA{R: 32, G: 132, B: 240, A: 255})

	// 1. Verify qrLoginController wires LoginQROptions.OnScanned directly into qrPhaseScanned.
	driver := &mockQRDriver{
		fn: func(ctx context.Context, attempt int, opts zalo.LoginQROptions) error {
			if opts.OnScanned == nil {
				t.Error("LoginQROptions.OnScanned was nil; must be wired to ctrl.NotifyScanned")
			}
			opts.OnQRImage(pngQR)
			opts.OnState(zalo.QRStateWaitingScan)
			if opts.OnScanned != nil {
				opts.OnScanned(zalo.QRScanInfo{
					DisplayName: "Trần Minh Khoa",
					Avatar:      "https://s120-ava-talk.zadn.vn/avatar-khoa.png",
					UID:         "88990011",
				})
			}
			opts.OnState(zalo.QRStateWaitingConfirm)
			opts.OnState(zalo.QRStateAuthenticated)
			return nil
		},
	}
	ctrl := newQRLoginController(t.Context(), driver, qrControllerConfig{})
	defer ctrl.Close()

	scanned := waitQRPhase(t, ctrl.Updates(), qrPhaseScanned)
	if scanned.Scanned.DisplayName != "Trần Minh Khoa" ||
		scanned.Scanned.AvatarURL != "https://s120-ava-talk.zadn.vn/avatar-khoa.png" ||
		scanned.Scanned.UID != "88990011" {
		t.Fatalf("OnScanned profile not propagated: %+v", scanned.Scanned)
	}
	waitQRPhase(t, ctrl.Updates(), qrPhaseConfirmed)

	// 2. Verify pre-login scanned avatar fetch decodes into circular 96x96 RGBA.
	oldClient := loginAvatarClient
	defer func() { loginAvatarClient = oldClient }()
	loginAvatarClient = &http.Client{
		Transport: fakeTransport(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode:    http.StatusOK,
				ContentLength: int64(len(avatarPNG)),
				Header:        make(http.Header),
				Request:       req,
				Body:          io.NopCloser(bytes.NewReader(avatarPNG)),
			}, nil
		}),
	}
	im := fetchLoginScannedAvatar(t.Context(), "https://s120-ava-talk.zadn.vn/avatar-khoa.png")
	if im == nil {
		t.Fatal("fetchLoginScannedAvatar returned nil")
	}
	if im.Bounds().Dx() != pcLoginScanAva || im.Bounds().Dy() != pcLoginScanAva {
		t.Fatalf("unexpected scanned avatar dims: %v want %dx%d", im.Bounds(), pcLoginScanAva, pcLoginScanAva)
	}
	// Corners must be transparent (circular mask) and center opaque blue.
	if a := im.NRGBAAt(0, 0).A; a != 0 {
		t.Fatalf("expected transparent corner pixel, got alpha=%d", a)
	}
	centerPx := im.NRGBAAt(pcLoginScanAva/2, pcLoginScanAva/2)
	if centerPx.A != 255 || centerPx.B < 200 {
		t.Fatalf("expected opaque blue center pixel, got %+v", centerPx)
	}
}

func TestLoginP6CExpiredQRHoldMaskScopedRetryAndRateLimitCountdown(t *testing.T) {
	oldW, oldH := W, H
	oldPhase, oldDetail, oldNotice := loginViewPhase, loginViewDetail, loginViewNotice
	oldRate, oldNoNet, oldLang := loginViewRateUntil, loginViewNoNetwork, loginViewLang
	oldAbout, oldHover, oldTheme := loginViewAboutOpen, loginViewHoverZone, theme
	oldSettingsLang := settingsUI.prefs.Language
	defer func() {
		W, H = oldW, oldH
		loginViewPhase, loginViewDetail, loginViewNotice = oldPhase, oldDetail, oldNotice
		loginViewRateUntil, loginViewNoNetwork, loginViewLang = oldRate, oldNoNet, oldLang
		loginViewAboutOpen, loginViewHoverZone, theme = oldAbout, oldHover, oldTheme
		settingsUI.prefs.Language = oldSettingsLang
	}()

	W, H = loginWinW, loginWinH
	loginViewRateUntil = time.Time{}
	loginViewAboutOpen = false
	loginViewLang = "VI"

	// 1. AutoRefreshDelay==0 holds qrPhaseExpired indefinitely until explicit Retry/Enter/click-on-QRMask.
	png1 := tinyQRPNG(t, 15)
	png2 := tinyQRPNG(t, 220)
	var attempts int
	driver := &mockQRDriver{
		fn: func(ctx context.Context, attempt int, opts zalo.LoginQROptions) error {
			attempts++
			if attempt == 0 {
				opts.OnQRImage(png1)
				opts.OnState(zalo.QRStateWaitingScan)
				return &zalo.APIError{ServiceCode: 11133, ErrorCode: zalo.CodeQRExpired, Message: "qr timeout"}
			}
			opts.OnQRImage(png2)
			opts.OnState(zalo.QRStateWaitingScan)
			opts.OnState(zalo.QRStateAuthenticated)
			return nil
		},
	}
	ctrl := newQRLoginController(t.Context(), driver, qrControllerConfig{AutoRefreshDelay: 0})
	defer ctrl.Close()

	exp := waitQRPhase(t, ctrl.Updates(), qrPhaseExpired)
	if !exp.CanManualRefresh || exp.Failed {
		t.Fatalf("unexpected expired update flags: %+v", exp)
	}
	// Wait briefly to prove it does NOT auto-wipe after 1s / immediate loop.
	select {
	case u := <-ctrl.Updates():
		t.Fatalf("qrPhaseExpired must hold without auto-refresh when AutoRefreshDelay==0; got %+v", u)
	case <-time.After(80 * time.Millisecond):
	}

	loginViewPhase = qrPhaseExpired
	menu := false
	about := false
	l := computeLoginShellLayout(W, H, 100)

	// Clicking blank margin outside QRMask must NOT retry!
	keep, dirty, _, retried := handleLoginClick(12, H-20, &menu, &about, false, ctrl)
	if !keep || dirty || retried {
		t.Fatalf("click outside QRMask should not retry: keep=%v dirty=%v retried=%v", keep, dirty, retried)
	}
	// Clicking inside QRMask MUST retry!
	keep, dirty, _, retried = handleLoginClick(l.QRMask.cx(), l.QRMask.cy(), &menu, &about, false, ctrl)
	if !keep || !dirty || !retried {
		t.Fatalf("click inside QRMask did not trigger retry: keep=%v dirty=%v retried=%v", keep, dirty, retried)
	}
	waitQRPhase(t, ctrl.Updates(), qrPhaseConfirmed)
	if attempts != 2 {
		t.Fatalf("expected 2 login attempts after manual QRMask retry, got %d", attempts)
	}

	// 2. Login Esc NEVER quits (closes About -> closes Menu -> no-op), while Ctrl+Q cleanly quits!
	menu = true
	about = true
	keep, dirty, _ = handleLoginKeyEvent(27, false, &menu, &about, true, false, nil)
	if !keep || !dirty || about || !menu {
		t.Fatalf("first Esc should close About only: keep=%v dirty=%v about=%v menu=%v", keep, dirty, about, menu)
	}
	keep, dirty, _ = handleLoginKeyEvent(27, false, &menu, &about, true, false, nil)
	if !keep || !dirty || menu {
		t.Fatalf("second Esc should close Menu: keep=%v dirty=%v menu=%v", keep, dirty, menu)
	}
	keep, dirty, _ = handleLoginKeyEvent(27, false, &menu, &about, true, false, nil)
	if !keep || dirty {
		t.Fatalf("idle Esc on login screen MUST NOT quit: keep=%v dirty=%v", keep, dirty)
	}
	keep, _, _ = handleLoginKeyEvent('q', true, &menu, &about, true, false, nil)
	if keep {
		t.Fatal("Ctrl+Q on login screen must cleanly quit (return false)")
	}

	// 3. Hamburger menu: Language VN/EN, Theme toggle, About modal, hover zones.
	_, themeRow, langVIRow, langENRow, aboutRow := loginMenuRects()
	if got := resolveLoginHover(l.CloseBtn.cx(), l.CloseBtn.cy(), false, false); got != "close" {
		t.Fatalf("close hover = %q, want close", got)
	}
	if got := resolveLoginHover(l.MinBtn.cx(), l.MinBtn.cy(), false, false); got != "min" {
		t.Fatalf("min hover = %q, want min", got)
	}
	if got := resolveLoginHover(l.MenuBtn.cx(), l.MenuBtn.cy(), false, false); got != "menu" {
		t.Fatalf("menu hover = %q, want menu", got)
	}
	if got := resolveLoginHover(langENRow.cx(), langENRow.cy(), true, false); got != "menu:lang-en" {
		t.Fatalf("lang-en hover = %q", got)
	}
	menu = true
	handleLoginClick(langENRow.cx(), langENRow.cy(), &menu, &about, false, nil)
	if currentLoginLang() != "EN" || settingsUI.prefs.Language != "EN" || menu {
		t.Fatalf("EN switch failed: lang=%q pref=%q menu=%v", currentLoginLang(), settingsUI.prefs.Language, menu)
	}
	if got := loginText("Mã QR đã hết hạn", "QR code has expired"); got != "QR code has expired" {
		t.Fatalf("expected English login copy, got %q", got)
	}
	menu = true
	handleLoginClick(langVIRow.cx(), langVIRow.cy(), &menu, &about, false, nil)
	if currentLoginLang() != "VI" {
		t.Fatalf("VI switch failed: lang=%q", currentLoginLang())
	}
	menu = true
	beforeTheme := theme
	handleLoginClick(themeRow.cx(), themeRow.cy(), &menu, &about, false, nil)
	if theme == beforeTheme {
		t.Fatal("login menu theme toggle did not switch theme")
	}
	menu = true
	handleLoginClick(aboutRow.cx(), aboutRow.cy(), &menu, &about, false, nil)
	if !about || menu {
		t.Fatalf("login About item did not open About dialog: about=%v menu=%v", about, menu)
	}

	// 4. Rate-limit countdown (qrGenLimit): disables retry while active, auto-retries at 0.
	rlFailure := classifyAuthError(&zalo.APIError{ServiceCode: 11133, ErrorCode: zalo.CodeRateLimitExceeded, Message: "time_left: 22"})
	if rlFailure.Kind != authErrRateLimited || rlFailure.RetryAfter != 25*time.Second {
		t.Fatalf("rate limit classification/rounding mismatch: %+v", rlFailure)
	}
	rlDriver := &mockQRDriver{
		fn: func(ctx context.Context, attempt int, opts zalo.LoginQROptions) error {
			if attempt == 0 {
				return &zalo.APIError{ServiceCode: 11133, ErrorCode: zalo.CodeRateLimitExceeded, Message: "slow down"}
			}
			opts.OnQRImage(png2)
			opts.OnState(zalo.QRStateAuthenticated)
			return nil
		},
	}
	rlCtrl := newQRLoginController(t.Context(), rlDriver, qrControllerConfig{RateLimitDelay: 40 * time.Millisecond})
	defer rlCtrl.Close()
	rlUpd := waitQRPhase(t, rlCtrl.Updates(), qrPhaseError)
	if rlUpd.Failure.Kind != authErrRateLimited || rlUpd.RateLimitUntil.IsZero() || rlUpd.CanManualRefresh {
		t.Fatalf("rate limit update invalid: %+v", rlUpd)
	}
	loginViewRateUntil = time.Now().Add(30 * time.Second)
	_, _, _, retried = handleLoginClick(l.QRMask.cx(), l.QRMask.cy(), &menu, &about, true, nil)
	if retried {
		t.Fatal("QRMask retry must be disabled while rate-limit countdown is active")
	}
	loginViewRateUntil = time.Time{}
	waitQRPhase(t, rlCtrl.Updates(), qrPhaseConfirmed)

	// 5. Long error word-wrapping fits comfortably within 420px login width.
	longErr := classifyAuthError(zalo.ErrUnsupportedSessionVersion).UserMessage
	lines := wrapLoginLines(longErr, W-56, pcFontSmall, 0, 3)
	if len(lines) < 2 {
		t.Fatalf("expected long error %q to wrap into >=2 lines, got %v", longErr, lines)
	}
}

func TestShortcutsP6CEscNeverQuitsAndCtrlQAndPopoverOrder(t *testing.T) {
	resetUITestState(t)
	defer func() {
		searchInChat = false
		findText = ""
		findPreedit = ""
		replyTo = nil
		settings = false
		filter = false
		convMoreMenuOpen = false
		infoOpen = true
		resetInChatSearchState()
	}()

	// 1. Bare idle Esc NEVER quits the app!
	focus = ""
	query = ""
	gallery = -1
	settings = false
	filter = false
	convMoreMenuOpen = false
	infoOpen = false
	if !keyDown(27, false) {
		t.Fatal("P0 regression: idle Esc returned false (would quit application!)")
	}
	if !keyWithModsAlt(27, false, false, false) {
		t.Fatal("P0 regression: keyWithModsAlt idle Esc returned false")
	}

	// 2. Ctrl+Q cleanly quits (both directly and via SDL 0x300 event).
	if keyWithModsAlt('q', true, false, false) {
		t.Fatal("Ctrl+Q must return false for clean app quit")
	}
	evQ := makeP6CSDLKeyDownEvent('q', true, false, false)
	mx, my, dirty := 0, 0, false
	keep, _ := handleLoopEvent(&evQ, &mx, &my, &dirty)
	if keep {
		t.Fatal("SDL 0x300 Ctrl+Q must return keepRunning=false")
	}

	// 3. Esc dismisses settings/filter/convMoreMenuOpen popovers BEFORE panelOverlay, searchInChat, and replyTo!
	W = 1000
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("42", "Nhóm Esc", 3)
	installGroups(s, 1)
	local = nil
	live = true
	infoOpen = true
	searchInChat = true
	wasInfoOpenBeforeSearch = true
	replyTo = &inbox.Message{ID: "m1", Text: "Trả lời"}
	settings = true
	filter = true

	if !keyDown(27, false) {
		t.Fatal("Esc should keep app running")
	}
	if settings || filter {
		t.Fatalf("Esc did not dismiss settings/filter popovers first: settings=%v filter=%v", settings, filter)
	}
	if !infoOpen || !searchInChat || replyTo == nil {
		t.Fatalf("Esc closed underlying layer before popover: infoOpen=%v searchInChat=%v replyTo=%v", infoOpen, searchInChat, replyTo != nil)
	}
	// Next Esc closes panelOverlay, then searchInChat, then replyTo, then idle no-op!
	keyDown(27, false)
	if infoOpen {
		t.Fatal("second Esc did not close panelOverlay")
	}
	keyDown(27, false)
	if searchInChat || infoOpen || wasInfoOpenBeforeSearch {
		t.Fatal("third Esc did not close search, or reopened the dismissed info panel")
	}
	keyDown(27, false)
	if replyTo != nil {
		t.Fatal("fourth Esc did not clear replyTo")
	}
	if !keyDown(27, false) {
		t.Fatal("fifth idle Esc MUST return true and never quit")
	}
}

func TestShortcutsP6CAltDecodingAndAllGlobalShortcuts(t *testing.T) {
	resetUITestState(t)
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("10", "Nhóm Một", 3)
	s.Describe("20", "Nhóm Hai", 4)
	s.Describe("30", "Nhóm Ba", 5)
	installGroups(s, 3)
	defer func() {
		closeCrop()
		social = nil
		searchInChat = false
		findText = ""
		findPreedit = ""
		resetInChatSearchState()
		setActiveNavTab(TabMessages)
	}()

	mx, my, dirty := 0, 0, false
	sendKey := func(code int, ctrl, shift, alt bool) bool {
		ev := makeP6CSDLKeyDownEvent(code, ctrl, shift, alt)
		keep, _ := handleLoopEvent(&ev, &mx, &my, &dirty)
		return keep
	}

	// 1. Alt+2 (Contacts/Friends), Alt+3 (Contacts/Groups), Alt+1 (Messages) via SDL ev[25] KMOD_ALT!
	if !sendKey('2', false, false, true) || currentNavTab() != TabContacts || contactsWorkspace.section != contactSectionFriends {
		t.Fatalf("Alt+2 failed: tab=%v section=%v", currentNavTab(), contactsWorkspace.section)
	}
	if !sendKey('3', false, false, true) || currentNavTab() != TabContacts || contactsWorkspace.section != contactSectionGroups {
		t.Fatalf("Alt+3 failed: tab=%v section=%v", currentNavTab(), contactsWorkspace.section)
	}
	if !sendKey('1', false, false, true) || currentNavTab() != TabMessages {
		t.Fatalf("Alt+1 failed: tab=%v", currentNavTab())
	}

	// 2. Alt+Down / Alt+Up switches conversations EVEN WHILE typing in composer (focus == "draft")!
	choose(0)
	focus = "draft"
	draft = "Đang gõ tin nhắn"
	if !sendKey(1073741905, false, false, true) || selected != 1 {
		t.Fatalf("Alt+Down while typing in composer did not switch conv 0->1: selected=%d", selected)
	}
	focus = "draft"
	if !sendKey(1073741906, false, false, true) || selected != 0 {
		t.Fatalf("Alt+Up while typing in composer did not switch conv 1->0: selected=%d", selected)
	}

	// 3. Ctrl+I focuses composer globally when unfocused.
	focus = ""
	if !sendKey('i', true, false, false) || focus != "draft" {
		t.Fatalf("Ctrl+I did not focus composer: focus=%q", focus)
	}

	// 4. Ctrl+Shift+X toggles inline RTF mode.
	if currentDraft().rtfMode {
		t.Fatal("expected rtfMode initially false")
	}
	if !sendKey('x', true, true, false) || !currentDraft().rtfMode {
		t.Fatal("Ctrl+Shift+X did not toggle rtfMode on")
	}
	if !sendKey('x', true, true, false) || currentDraft().rtfMode {
		t.Fatal("second Ctrl+Shift+X did not toggle rtfMode off")
	}

	// 5. Ctrl+N opens Create Group dialog when live/sample session active.
	oldOnline := online
	online = &network{hidden: knownHiddenState()}
	defer func() { online = oldOnline }()
	if !sendKey('n', true, false, false) || social == nil || social.mode != "create" {
		t.Fatalf("Ctrl+N did not open create group dialog: social=%+v", social)
	}
	social = nil

	// Each shortcut selects one capture mode without rewriting the menu default.
	oldShot, oldCapture := screenshotWithZalo, captureDesktopScreenFn
	defer func() { screenshotWithZalo, captureDesktopScreenFn = oldShot, oldCapture }()
	var captured []bool
	captureDesktopScreenFn = func(withZalo bool) (*image.NRGBA, error) {
		captured = append(captured, withZalo)
		return image.NewNRGBA(image.Rect(0, 0, W, H)), nil
	}
	screenshotWithZalo = false
	sendKey('s', true, false, true)
	if len(captured) != 1 || !captured[0] || screenshotWithZalo {
		t.Fatal("Ctrl+Alt+S must include Zalo only for this capture")
	}
	closeCrop()
	screenshotWithZalo = true
	sendKey('a', true, false, true)
	if len(captured) != 2 || captured[1] || !screenshotWithZalo {
		t.Fatal("Ctrl+Alt+A must hide Zalo only for this capture")
	}
	closeCrop()

	// 7. Ctrl+Shift+F opens In-Chat Find and respects !selectedBlocked() guard.
	if !sendKey('f', true, true, false) || !searchInChat || focus != "find" {
		t.Fatalf("Ctrl+Shift+F failed: searchInChat=%v focus=%q", searchInChat, focus)
	}

	// 8. Ctrl+V pastes into findText when focus=="find" (NOT into draft!) and into query when focus=="search".
	oldGet, oldFree := api.GetClipboardText, api.Free
	defer func() { api.GetClipboardText, api.Free = oldGet, oldFree }()
	setClip := func(text string) {
		buf := append([]byte(text), 0)
		api.GetClipboardText = func() *byte { return &buf[0] }
		api.Free = func(*byte) {}
	}
	setClip("từ khóa tìm kiếm\n")
	draft = ""
	findText = ""
	if !sendKey('v', true, false, false) {
		t.Fatal("Ctrl+V in find box failed")
	}
	if findText != "từ khóa tìm kiếm" || draft != "" {
		t.Fatalf("Ctrl+V in find box wrong target: findText=%q draft=%q", findText, draft)
	}

	// Ctrl+V in search box pastes into query.
	searchInChat = false
	focus = "search"
	query = ""
	setClip("Minh Anh")
	if !sendKey('v', true, false, false) {
		t.Fatal("Ctrl+V in search box failed")
	}
	if query != "Minh Anh" || draft != "" {
		t.Fatalf("Ctrl+V in search box wrong target: query=%q draft=%q", query, draft)
	}

	// Ctrl+Shift+F blocked on locked hidden conversation!
	focus = ""
	query = ""
	closeGlobalSearch()
	online.hidden.snapshot.Threads[groups.rows[selected].ID] = true
	sendKey('f', true, true, false)
	if searchInChat {
		t.Fatal("Ctrl+Shift+F must be blocked on locked hidden chat")
	}
}

func TestNetworkBannerWelcomeCarouselAndEmptyStatesP6C(t *testing.T) {
	resetUITestState(t)
	oldConn := connectionDown.Swap(false)
	oldSlide := welcomeSlideIdx
	oldHover := welcomeHovered
	oldNextAuto := welcomeNextAutoAt
	defer func() {
		connectionDown.Store(oldConn)
		welcomeSlideIdx = oldSlide
		welcomeHovered = oldHover
		welcomeNextAutoAt = oldNextAuto
		resetInChatSearchState()
		searchInChat = false
		findText = ""
		emptyListCTARect = shellRect{}
	}()

	// 1. Verify all 13 newly bundled upstream empty/welcome/network assets exist and decode cleanly.
	requiredAssets := []string{
		"empty-unread.png",
		"archivechat-empty.png",
		"empty-label.png",
		"search-empty.png",
		"search_empty_state.png",
		"search_empty_keyword_state.png",
		"other-label.png",
		"no-network.svg",
		"waning-network.svg",
		"inapp-welcome-screen-03.png",
		"inapp-welcome-screen-04.png",
		"inapp-welcome-screen-06-darkmode.png",
		"inapp-welcome-screen-e2ee-06.svg",
	}
	for _, name := range requiredAssets {
		im, ok := loadPCAssetRGBA(name, 48, 48)
		if !ok || im == nil || countVisiblePixels(im) == 0 {
			t.Fatalf("required Wave 6C-3 upstream asset %q missing or blank", name)
		}
	}

	// 2. 32px Network Disconnect Banner shifts layout ONLY when live && connectionDown.Load().
	live = true
	connectionDown.Store(false)
	lOnline := computeShellLayout(1352, 824, true)
	if lOnline.NetworkBanner.H != 0 || lOnline.ConvPane.Y != titleH || lOnline.ChatHeader.Y != titleH {
		t.Fatalf("online layout unexpectedly shifted: %+v", lOnline.NetworkBanner)
	}
	connectionDown.Store(true)
	lOffline := computeShellLayout(1352, 824, true)
	if lOffline.NetworkBanner.H != 32 || lOffline.NetworkBanner.X != navW || lOffline.NetworkBanner.Y != titleH {
		t.Fatalf("offline NetworkBanner geometry wrong: %+v", lOffline.NetworkBanner)
	}
	if lOffline.ConvPane.Y != titleH+32 || lOffline.ConvList.Y != listY+32 || lOffline.ChatHeader.Y != titleH+32 || lOffline.RightPanel.Y != titleH+32 {
		t.Fatalf("offline layout did not shift down by 32px: conv=%d list=%d hdr=%d rp=%d",
			lOffline.ConvPane.Y, lOffline.ConvList.Y, lOffline.ChatHeader.Y, lOffline.RightPanel.Y)
	}
	connectionDown.Store(false)

	// 3. Welcome Carousel (selected == -1 no-conversation state): not force-clamped, interactive controls & autoplay.
	selected = -1
	if !welcomeCarouselVisible() {
		t.Fatal("welcomeCarouselVisible should be true when selected == -1")
	}
	if panel() || panelOverlay() {
		t.Fatal("right panel must stay hidden when selected == -1 (welcome screen)")
	}
	welcomeSlideIdx = 0
	welcomeCarouselAdvance(1)
	if welcomeSlideIdx != 1 {
		t.Fatalf("welcomeCarouselAdvance(1) = %d, want 1", welcomeSlideIdx)
	}
	welcomeCarouselAdvance(-1)
	if welcomeSlideIdx != 0 {
		t.Fatalf("welcomeCarouselAdvance(-1) = %d, want 0", welcomeSlideIdx)
	}
	welcomeCarouselSelect(2)
	if welcomeSlideIdx != 2 {
		t.Fatalf("welcomeCarouselSelect(2) = %d, want 2", welcomeSlideIdx)
	}
	// Autoplay pauses when hovered and advances after 6s when focused & unhovered.
	now := time.Now()
	welcomeHovered = true
	if !welcomeCarouselDeadline(now).IsZero() || welcomeCarouselTick(now.Add(10*time.Second)) {
		t.Fatal("welcome carousel must pause autoplay while hovered")
	}
	welcomeHovered = false
	windowFocused = true
	windowHidden = false
	windowMinimized = false
	welcomeNextAutoAt = now.Add(welcomeAutoplayInterval)
	if !welcomeCarouselTick(now.Add(welcomeAutoplayInterval+time.Millisecond)) || welcomeSlideIdx != 3 {
		t.Fatalf("welcome carousel did not auto-advance after 6s: slide=%d", welcomeSlideIdx)
	}

	// 4. In-chat search no-result state tracking.
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("55", "Tìm kiếm", 2)
	installGroups(s, 1)
	groups.page = []inbox.Message{{ID: "1", At: 100, Text: "Xin chào mọi người"}}
	searchInChat = true
	focus = "find"
	findText = "không khớp từ nào"
	runFindNextWithPanelState(1)
	if inChatSearchState != inChatSearchNoResult || inChatSearchQuery != findText {
		t.Fatalf("expected inChatSearchNoResult after 0 matches, got state=%d query=%q", inChatSearchState, inChatSearchQuery)
	}
	findText = "xin chào"
	runFindNextWithPanelState(1)
	if inChatSearchState != inChatSearchFound {
		t.Fatalf("expected inChatSearchFound after match, got state=%d", inChatSearchState)
	}
}

func TestLoginWelcomeEmptySDLRenderP6C(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires local SDL2 (set TEST_GPU=1)")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	resetUITestState(t)
	oldW, oldH := W, H
	oldConn := connectionDown.Swap(false)
	oldPhase, oldScanned, oldNotice := loginViewPhase, loginViewScanned, loginViewNotice
	oldRate, oldNoNet, oldAbout, oldLang := loginViewRateUntil, loginViewNoNetwork, loginViewAboutOpen, loginViewLang
	defer func() {
		clearLoginScannedTexture()
		W, H = oldW, oldH
		connectionDown.Store(oldConn)
		loginViewPhase, loginViewScanned, loginViewNotice = oldPhase, oldScanned, oldNotice
		loginViewRateUntil, loginViewNoNetwork, loginViewAboutOpen, loginViewLang = oldRate, oldNoNet, oldAbout, oldLang
		searchInChat = false
		findText = ""
		resetInChatSearchState()
		closeGlobalSearch()
	}()

	initSDL(true)
	defer shutdown()

	// 1. Render ALL Login states (Light & Dark) including real scanned avatar texture, expired dimmed QR mask,
	//    rate-limit countdown, no-network banner, preserved session-expired notice, menu (VI/EN) & About dialog.
	W, H = loginWinW, loginWinH
	qrImg := decodeLoginScannedAvatar(makeP6CSolidPNG(t, 64, 64, color.NRGBA{R: 20, G: 20, B: 20, A: 255}), 64)
	qrTex := makeTexture(qrImg.Bounds().Dx(), qrImg.Bounds().Dy())
	check(api.UpdateTexture(qrTex, nil, &qrImg.Pix[0], int32(qrImg.Stride)))
	defer api.DestroyTexture(qrTex)

	scanImg := decodeLoginScannedAvatar(makeP6CSolidPNG(t, 64, 64, color.NRGBA{R: 0, G: 104, B: 255, A: 255}), pcLoginScanAva)
	loginScannedTex = makeTexture(scanImg.Bounds().Dx(), scanImg.Bounds().Dy())
	check(api.UpdateTexture(loginScannedTex, nil, &scanImg.Pix[0], int32(scanImg.Stride)))
	loginScannedTexURL = "https://ava.zadn.vn/test.png"

	for _, th := range []palette{day, night} {
		theme = th
		loginViewLang = "VI"
		loginViewPhase = qrPhaseReady
		loginViewNotice = "Phiên đăng nhập đã hết hạn. Vui lòng quét mã QR để đăng nhập lại."
		loginViewNoNetwork = false
		loginViewRateUntil = time.Time{}
		renderLogin(qrTex, "Quét mã QR để đăng nhập", false, false)

		loginViewPhase = qrPhaseScanned
		loginViewScanned = qrScannedProfile{DisplayName: "Nguyễn Hải Nam", AvatarURL: loginScannedTexURL, UID: "42"}
		renderLogin(0, "Chờ xác nhận", false, false)

		// Initials fallback when texture absent
		savedTex := loginScannedTex
		loginScannedTex = 0
		renderLogin(0, "Chờ xác nhận", false, false)
		loginScannedTex = savedTex

		// Expired QR with dimmed previous QR under translucent mask
		loginViewPhase = qrPhaseExpired
		renderLogin(qrTex, "Mã QR đã hết hạn", false, false)

		// Rate-limit countdown with TriangleWarning_24_Filled
		loginViewPhase = qrPhaseError
		loginViewRateUntil = time.Now().Add(45 * time.Second)
		renderLogin(qrTex, "Đã đạt giới hạn", true, false)
		loginViewRateUntil = time.Time{}

		// No-network login banner + English hamburger menu + About modal
		loginViewNoNetwork = true
		loginViewLang = "EN"
		loginViewAboutOpen = true
		renderLogin(0, "Unable to connect", true, true)
		loginViewAboutOpen = false
		loginViewNoNetwork = false
	}

	// 2. Render Main Shell with 32px Network Disconnect Banner, Welcome Carousel (selected == -1),
	//    Empty Unread/Khác/Phân loại (+ CTA click!)/Empty Inbox/Global Search & In-Chat Search Empty Panels.
	W, H = 1352, 824
	theme = day
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("101", "Hội thoại mẫu", 3)
	installGroups(s, 1)
	live = true
	connectionDown.Store(true)

	// Welcome Carousel with selected == -1 across all slides + Dark Mode CTA click!
	selected = -1
	for idx := range welcomeSlides {
		welcomeSlideIdx = idx
		scene()
		if selected != -1 {
			t.Fatalf("scene() illegally clamped selected=-1 to %d on slide %d", selected, idx)
		}
	}
	welcomeSlideIdx = 2 // Dark Mode slide with CTA
	scene()
	if welcomePrevRect.W <= 0 || welcomeNextRect.W <= 0 || welcomeCTARect.W <= 0 || len(welcomeDotRects) != len(welcomeSlides) {
		t.Fatalf("welcome carousel controls missing: prev=%+v next=%+v cta=%+v dots=%d",
			welcomePrevRect, welcomeNextRect, welcomeCTARect, len(welcomeDotRects))
	}
	beforeTheme := theme
	click(welcomeCTARect.cx(), welcomeCTARect.cy(), false)
	if theme == beforeTheme {
		t.Fatal("Welcome Carousel Dark Mode CTA did not toggle theme")
	}
	click(welcomeNextRect.cx(), welcomeNextRect.cy(), false)
	if welcomeSlideIdx != 3 {
		t.Fatalf("Welcome Carousel Next arrow click got slide %d, want 3", welcomeSlideIdx)
	}
	click(welcomeDotRects[0].cx(), welcomeDotRects[0].cy(), false)
	if welcomeSlideIdx != 0 {
		t.Fatalf("Welcome Carousel dot[0] click got slide %d, want 0", welcomeSlideIdx)
	}

	// Empty Unread, Empty Khác, Empty Phân loại (+ CTA), Empty Global Search!
	unread = true
	scene()
	unread = false
	groups.other = true
	scene()
	groups.other = false
	groups.label = "Khách hàng"
	scene()
	if emptyListCTARect.W <= 0 {
		t.Fatal("expected 'Gắn thẻ trò chuyện' CTA button on empty label filter list")
	}
	groups.label = ""

	openGlobalSearch()
	query = "zzzz-no-match-p6c"
	globalSearch.recompute(true)
	scene()
	closeGlobalSearch()

	// In-Chat Search Empty Panel: both no-keyword and no-result states!
	choose(0)
	searchInChat = true
	focus = "find"
	findText = ""
	scene()
	if inChatSearchCard.W <= 0 {
		t.Fatal("expected no-keyword in-chat search empty card")
	}
	findText = "không có kết quả"
	markInChatSearchNoResult("101", findText)
	scene()
	if inChatSearchCard.W <= 0 {
		t.Fatal("expected no-result in-chat search empty card")
	}
}

func TestWelcomeSelectedMinusOneNoPanicEverywhere(t *testing.T) {
	withSDL := os.Getenv("TEST_GPU") == "1"
	if withSDL {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
	}

	resetUITestState(t)
	oldW, oldH := W, H
	oldOnline := online
	oldConn := connectionDown.Swap(false)
	defer func() {
		W, H = oldW, oldH
		online = oldOnline
		connectionDown.Store(oldConn)
		setActiveNavTab(TabMessages)
		closeMenu()
		dismissSheet()
		closeGlobalSearch()
		searchInChat = false
		findText = ""
		replyTo = nil
		draft = ""
		focus = ""
		resetInChatSearchState()
	}()

	if withSDL {
		initSDL(true)
		defer shutdown()
	}

	W, H = 1352, 824
	theme = day
	setActiveNavTab(TabMessages)

	// Reproduce exact Gate 3 fresh-boot sequence:
	// 1) Empty store installed, 2) online.restore == "" -> selected = -1,
	// 3) background loadGroups populates store, 4) loop calls groups.refresh().
	s := inbox.NewPrivate()
	defer s.Close()
	installGroups(s, 0)
	live = true
	online = &network{
		hidden: knownHiddenState(),
		drafts: map[model.ID]string{},
		mutes:  map[model.ID]int64{},
		pins:   map[model.ID]bool{},
	}
	selected = -1
	s.Select(-1)

	s.Describe("101", "Nhóm thử nghiệm", 5)
	s.DescribeFriend("202", "Bạn thử nghiệm", "")
	s.Describe("303", "Nhóm thứ ba", 8)

	if groups.rev == groups.store.Revision() {
		t.Fatal("expected store revision to advance after Describe")
	}
	groups.refresh()
	if len(groups.rows) != 3 {
		t.Fatalf("expected 3 populated rows, got %d", len(groups.rows))
	}
	if selected != -1 || groups.lastSelected != -1 || groups.page != nil {
		t.Fatalf("refresh with selected=-1 corrupted state: selected=%d lastSelected=%d page=%d",
			selected, groups.lastSelected, len(groups.page))
	}

	// Steady-state refresh when another group arrives while still at selected == -1.
	s.Describe("404", "Nhóm thứ tư", 4)
	groups.refresh()
	if len(groups.rows) != 4 || selected != -1 || groups.page != nil {
		t.Fatalf("second refresh with selected=-1 corrupted state: rows=%d selected=%d page=%d",
			len(groups.rows), selected, len(groups.page))
	}

	// Direct groups.read() must early-return cleanly when selected == -1.
	groups.read(-1)
	groups.read(0)
	if groups.page != nil {
		t.Fatalf("groups.read() with selected=-1 must keep page nil, got %d", len(groups.page))
	}

	// syncSelected() (F5) with live online != nil and selected == -1 must not panic.
	syncSelected()
	if selected != -1 {
		t.Fatalf("syncSelected changed selected to %d", selected)
	}

	// Light + Dark scene() rendering with real SDL2 when TEST_GPU=1.
	if withSDL {
		for _, th := range []palette{day, night} {
			theme = th
			scene()
			if selected != -1 || groups.page != nil {
				t.Fatalf("scene() with selected=-1 mutated state: selected=%d page=%d", selected, len(groups.page))
			}
		}
		theme = day
		// Exercise drawTimelineStatusPill when selected == -1.
		drawTimelineStatusPill(groups, timelineDeliveryInfo{show: true, state: "seen", icon: "Eye_On_24_Line", label: "Đã xem"}, 600, 200, inbox.Message{ID: "m1"}, currentTimelinePalette())
	}

	cl := chatLeft()
	bodyTop := mainContentTopY()

	// Click across Welcome Carousel canvas, header strip, and bottom area without panic.
	click(cl+200, bodyTop+200, false)
	click(cl+100, bodyTop+20, false)
	click(cl+200, H-30, false)
	if selected != -1 {
		t.Fatalf("clicking welcome pane unexpectedly selected slot %d", selected)
	}

	// Right-click (openContext) across Welcome Carousel & bottom composer zone must not panic
	// and must NOT open a ghost composer context menu or focus draft.
	openContext(cl+200, bodyTop+200)
	openContext(cl+200, H-30)
	if len(menuItems) != 0 || focus == "draft" {
		t.Fatalf("openContext on welcome pane leaked menu/draft focus: menu=%d focus=%q", len(menuItems), focus)
	}

	// Keyboard shortcuts at selected == -1.
	if !keyWithModsAlt(1073741886, false, false, false) { // F5
		t.Fatal("F5 returned false")
	}
	if !keyWithModsAlt(27, false, false, false) { // Esc
		t.Fatal("Esc returned false")
	}
	if !keyWithModsAlt('k', true, false, false) { // Ctrl+K
		t.Fatal("Ctrl+K returned false")
	}
	if !globalSearch.active {
		t.Fatal("Ctrl+K did not open global search")
	}
	keyWithModsAlt(27, false, false, false) // close global search
	if globalSearch.active || selected != -1 {
		t.Fatalf("Esc after Ctrl+K left globalSearch=%v selected=%d", globalSearch.active, selected)
	}
	keyWithModsAlt('i', true, false, false) // Ctrl+I
	if focus == "draft" {
		t.Fatal("Ctrl+I focused composer while selected == -1")
	}
	keyWithModsAlt('f', true, true, false) // Ctrl+Shift+F
	if searchInChat {
		t.Fatal("Ctrl+Shift+F opened in-chat search while selected == -1")
	}
	keyWithModsAlt('x', true, true, false) // Ctrl+Shift+X
	if currentDraft().rtfMode {
		t.Fatal("Ctrl+Shift+X toggled RTF mode while selected == -1")
	}
	draft = "should-not-send"
	keyWithModsAlt(13, false, false, false) // Enter -> submit()
	if sent[-1] != "" {
		t.Fatalf("Enter at selected=-1 wrote sent[-1]=%q", sent[-1])
	}
	draft = ""
	appendInput("abc")
	keyWithModsAlt(8, false, false, false) // Backspace
	if draft != "" || focus == "draft" {
		t.Fatalf("typing/backspace at selected=-1 leaked into draft=%q focus=%q", draft, focus)
	}

	// Down and Up select valid rows cleanly from selected == -1.
	keyWithModsAlt(1073741905, false, false, false) // Down
	if selected < 0 || selected >= len(groups.rows) {
		t.Fatalf("Down from selected=-1 produced invalid selected=%d", selected)
	}
	selected = -1
	s.Select(-1)
	groups.refresh()

	keyWithModsAlt(1073741906, false, false, false) // Up
	if selected < 0 || selected >= len(groups.rows) {
		t.Fatalf("Up from selected=-1 produced invalid selected=%d", selected)
	}
	selected = -1
	s.Select(-1)
	groups.refresh()

	// Wheel scroll (0x403) across chat pane, bottom zone, and sidebar in both Messages & Todo tabs.
	makeWheelEvent := func(dy int32) [64]byte {
		var ev [64]byte
		binary.LittleEndian.PutUint32(ev[0:4], 0x403)
		binary.LittleEndian.PutUint32(ev[20:24], uint32(dy))
		return ev
	}
	for _, tab := range []mainNavTab{TabMessages, TabTodo} {
		setActiveNavTab(tab)
		for _, pt := range [][2]int{{cl + 200, H / 2}, {cl + 200, H - 30}, {navW + 80, convListTopY() + 40}} {
			mx, my := pt[0], pt[1]
			dirty := false
			for _, dy := range []int32{1, -1} {
				ev := makeWheelEvent(dy)
				handleLoopEvent(&ev, &mx, &my, &dirty)
			}
		}
	}
	setActiveNavTab(TabMessages)
	if selected != -1 {
		t.Fatalf("wheel scroll changed selected to %d", selected)
	}

	// Idle tick path (matching events.go loop) with live store mutation while selected == -1.
	now := time.Now()
	s.Describe("505", "Nhóm tick mới", 2)
	if groups.rev != groups.store.Revision() {
		groups.refresh()
	}
	groups.refreshClockLabels(now.Add(2 * time.Minute))
	_ = online.alerts.tick(online)
	_ = online.tick()
	_ = nextDeadline(now)
	_ = welcomeCarouselTick(now)
	_ = resolveTimelineCursor(cl+200, H/2)
	_ = resolveUIHover(cl+200, H/2)
	_, _, _ = chatHeaderHover(cl+100, titleH+20)

	// Directly test additional guarded sites at selected == -1.
	calSheet := newSheet("Tìm theo ngày", nil)
	cal := &chatCalendar{slot: -1, thread: "101", view: calSheet}
	cal.openDay(1)
	dismissSheet()

	timelineBubbles = []timelineBubbleMeta{{x: cl + chatPad, y: top + 20, w: 120, h: 40, hasAvatar: true}}
	if timelineIncomingAvatarClick(cl+chatPad+4, top+24) {
		t.Fatal("timelineIncomingAvatarClick must return false when selected == -1")
	}
	timelineBubbles = nil

	boardChanged(-1, nil)
	_ = itemFor("note", "nội dung")
	findText = "abc"
	findNext(1)
	findText = ""
	replyTo = &inbox.Message{ID: "m1", Text: "hello"}
	if validReply() {
		t.Fatal("validReply must return false when selected == -1")
	}
	replyTo = nil
	if groups.rows[0].ID == "" {
		t.Fatal("unexpected empty row ID")
	}
	// Also test jumpNextUnreadConversation when groups == nil and selected == -1.
	savedGroups := groups
	groups = nil
	people[0].pending = false
	_ = jumpNextUnreadConversation()
	groups = savedGroups
	if selected != -1 {
		t.Fatalf("expected selected to remain -1 at end of test, got %d", selected)
	}
}
