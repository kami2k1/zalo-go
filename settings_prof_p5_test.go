package main

import (
	"encoding/json"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func resetSettingsProfP5TestState(t *testing.T) {
	t.Helper()
	oldSettings := settingsUI
	oldShortcuts := shortcutsUI
	oldPop := userStatusPop
	oldSignOut := signOutUI
	oldLockModal := lockModalUI
	oldOSDark := osDarkThemeFn
	oldOpenDir := openDirOSFn
	oldTheme := theme
	oldW, oldH := W, H
	oldExit := exitRequested
	oldFriendHook := onFriendRealtimeChanged
	oldRecvCalls := receiveIncomingCallsEnabled()
	oldPointerX, oldPointerY := pointerX, pointerY

	settingsUI = settingsModalState{
		prefs:    defaultSettingsModalPrefs(),
		privacy:  defaultPrivacySettings(),
		hoverNav: -1,
		results:  make(chan func(), 32),
	}
	shortcutsUI = shortcutsModalState{}
	userStatusPop = userStatusPopoverState{hover: -1}
	signOutUI = signOutConfirmState{hoverBtn: -1}
	lockModalUI = appLockModalState{hoverBtn: -1}
	closeBizToolsPopover()
	closeZCloudPopover()
	closeBankCardPopover()
	closeBizModals()
	closeTodoModals()
	requestedSignOutMode.Store(int32(signOutCloseWindow))
	exitRequested = false
	pointerX, pointerY = -1, -1

	t.Cleanup(func() {
		closeBizToolsPopover()
		closeZCloudPopover()
		closeBankCardPopover()
		closeBizModals()
		closeTodoModals()
		settingsUI = oldSettings
		shortcutsUI = oldShortcuts
		userStatusPop = oldPop
		signOutUI = oldSignOut
		lockModalUI = oldLockModal
		osDarkThemeFn = oldOSDark
		openDirOSFn = oldOpenDir
		theme = oldTheme
		W, H = oldW, oldH
		exitRequested = oldExit
		onFriendRealtimeChanged = oldFriendHook
		setReceiveIncomingCalls(oldRecvCalls)
		pointerX, pointerY = oldPointerX, oldPointerY
		requestedSignOutMode.Store(int32(signOutCloseWindow))
	})
}

func TestSettingsP5Modal10TabsNavAndResponsiveBounds(t *testing.T) {
	testSampleSocial(t)
	resetDesktopTestState(t)
	resetSettingsProfP5TestState(t)

	// Verify exact 10 Zalo PC tabs in order.
	wantLabels := []string{
		"Cài đặt chung",
		"Tài khoản và bảo mật",
		"Quyền riêng tư",
		"Đồng bộ và sao lưu",
		"Quản lý dữ liệu",
		"Giao diện",
		"Thông báo",
		"Tin nhắn",
		"Cài đặt cuộc gọi",
		"Tiện ích",
	}
	if len(settingsTabs) != 10 {
		t.Fatalf("settingsTabs count = %d, want 10", len(settingsTabs))
	}
	for i, want := range wantLabels {
		if settingsTabs[i].label != want {
			t.Fatalf("tab %d label = %q, want %q", i, settingsTabs[i].label, want)
		}
	}

	// Responsive width breakpoints: FULL 800, SEMI_COMPACT 650, COMPACT 406.
	W, H = 1280, 860
	_, _, wFull, hFull, compFull := settingsModalBounds()
	if wFull != 800 || hFull != 800 || compFull {
		t.Fatalf("FULL bounds = %dx%d compact=%v, want 800x800 false", wFull, hFull, compFull)
	}
	W, H = 860, 700
	_, _, wSemi, hSemi, compSemi := settingsModalBounds()
	if wSemi != 650 || hSemi != 668 || compSemi {
		t.Fatalf("SEMI bounds = %dx%d compact=%v, want 650x668 false", wSemi, hSemi, compSemi)
	}
	W, H = 600, 680
	_, _, wComp, _, isComp := settingsModalBounds()
	if wComp != 406 || !isComp {
		t.Fatalf("COMPACT bounds = %d compact=%v, want 406 true", wComp, isComp)
	}

	// Open, navigate across tabs, scroll, close via Esc.
	W, H = 1200, 820
	openSettingsModal(settingsTabPrivacy)
	if !settingsModalOpen() || settingsUI.tab != settingsTabPrivacy {
		t.Fatalf("openSettingsModal failed: open=%v tab=%d", settingsModalOpen(), settingsUI.tab)
	}
	settingsUI.selectTab(settingsTabUtilities)
	if settingsUI.tab != settingsTabUtilities {
		t.Fatalf("selectTab failed: got %d", settingsUI.tab)
	}
	if !settingsModalKey(27, 0) || settingsModalOpen() {
		t.Fatal("Esc did not close Settings modal")
	}

	// Live SDL render pass across all 10 tabs in both Light and Dark themes.
	if os.Getenv("TEST_GPU") != "1" {
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	initSDL(true)
	defer shutdown()
	for _, pal := range []palette{day, night} {
		theme = pal
		for tab := range settingsTabCount {
			openSettingsModal(tab)
			drawSettingsModal()
			if len(settingsUI.hits) == 0 {
				t.Fatalf("tab %d rendered 0 interactive hits", tab)
			}
		}
		// Render subpages too.
		openSettingsModal(settingsTabSecurity)
		settingsUI.subpage = "LOCK_COMP"
		drawSettingsModal()
		settingsUI.subpage = "PASSWORD"
		drawSettingsModal()
		settingsUI.subpage = "2FA_OTP"
		drawSettingsModal()
		openSettingsModal(settingsTabPrivacy)
		settingsUI.subpage = "BLOCK_MEMBER"
		settingsUI.blockedLoaded = true
		settingsUI.blocked = []blockedUserEntry{{UID: "555", Name: "Tài khoản bị chặn"}}
		drawSettingsModal()
		openSettingsModal(settingsTabStorage)
		settingsUI.subpage = "CHAT_DATA"
		settingsUI.storage = LocalStorageBreakdown{
			ArchiveDir:     `C:\tmp\zalo-test`,
			TotalDiskBytes: 2 << 20,
			ArchiveBytes:   1 << 20,
			Threads:        []ThreadStorageStat{{Thread: "u10", Name: "Minh Anh", Direct: true, MessageCount: 42, BodyBytes: 12000}},
		}
		drawSettingsModal()
		closeSettingsModal()
		api.RenderPresent(renderer)
	}
}

func TestSettingsP5Privacy10MappedControlsAndBlockedList(t *testing.T) {
	testSampleSocial(t)
	resetDesktopTestState(t)
	resetSettingsProfP5TestState(t)

	rawMap := map[string]json.RawMessage{
		"view_birthday":               json.RawMessage(`2`),
		"show_online_status":          json.RawMessage(`0`),
		"display_seen_status":         json.RawMessage(`0`),
		"receive_message":             json.RawMessage(`2`),
		"accept_stranger_call":        json.RawMessage(`4`),
		"add_friend_via_phone":        json.RawMessage(`0`),
		"add_friend_via_qr":           json.RawMessage(`0`),
		"add_friend_via_group":        json.RawMessage(`1`),
		"add_friend_via_contact":      json.RawMessage(`0`),
		"display_on_recommend_friend": json.RawMessage(`1`),
		"show_seen":                   json.RawMessage(`1`), // internal key must never be dumped raw
	}
	parsed := parsePrivacySettingsSnapshot(accountSettingsSnapshot{Raw: rawMap})
	if parsed.ViewBirthday != 2 || parsed.ShowOnlineStatus || parsed.DisplaySeenStatus ||
		parsed.ReceiveMessage != 2 || parsed.AcceptStrangerCall != 4 ||
		parsed.AddFriendViaPhone || parsed.AddFriendViaQR || !parsed.AddFriendViaGroup ||
		parsed.AddFriendViaContact || !parsed.DisplayOnRecommendFriend {
		t.Fatalf("10 mapped PrivacySettingsConfig mismatch: %+v", parsed)
	}

	// Verify local privacy toggle mutation & blocked-list unblock action.
	settingsUI.applyAccountSettingsSnapshot(accountSettingsSnapshot{Raw: rawMap})
	settingsUI.updatePrivacyKey("add_friend_via_qr", 1, func() {
		settingsUI.privacy.AddFriendViaQR = true
	})
	if !settingsUI.privacy.AddFriendViaQR {
		t.Fatal("privacy toggle update failed")
	}

	settingsUI.blockedLoaded = true
	settingsUI.blocked = []blockedUserEntry{{UID: "888", Name: "Người dùng chặn"}}
	settingsUI.open = true
	settingsUI.tab = settingsTabPrivacy
	settingsUI.subpage = "BLOCK_MEMBER"
	if os.Getenv("TEST_GPU") == "1" {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		initSDL(true)
		defer shutdown()
		drawSettingsModal()
		var unblockRect rect
		for _, h := range settingsUI.hits {
			if h.id == "unblock:888" {
				unblockRect = h.r
				break
			}
		}
		if unblockRect.W == 0 {
			t.Fatal("missing unblock button hit rect in BLOCK_MEMBER subpage")
		}
		settingsModalClick(int(unblockRect.X+unblockRect.W/2), int(unblockRect.Y+unblockRect.H/2))
		if len(settingsUI.blocked) != 0 {
			t.Fatalf("expected blocked entry removed, got %+v", settingsUI.blocked)
		}
	}
}

func TestSettingsP5ThemeCardsOSDetectionAndAvatarBgDarkDisable(t *testing.T) {
	requireLocalAsset(t, "pc/light.png")
	testSampleSocial(t)
	resetDesktopTestState(t)
	resetSettingsProfP5TestState(t)

	// Verify bundled assets/pc/{light,dark,system}.png all decode cleanly at 176x120.
	for _, name := range []string{"light", "dark", "system"} {
		im, ok := loadPCAssetNRGBA(name, 0, 0)
		if !ok || im == nil {
			t.Fatalf("embedded theme preview asset %q failed to load", name)
		}
		if im.Bounds().Dx() != 176 || im.Bounds().Dy() != 120 {
			t.Fatalf("theme preview %q dims = %dx%d, want 176x120", name, im.Bounds().Dx(), im.Bounds().Dy())
		}
	}

	// Test OS system theme detection seam (Light vs Dark).
	osDarkThemeFn = func() bool { return true }
	setThemeMode(themeModeSystem)
	if currentThemeMode() != themeModeSystem || theme != night {
		t.Fatalf("system dark mode failed: mode=%q dark=%v", currentThemeMode(), theme == night)
	}
	// Avatar chat background MUST be disabled in Dark mode.
	settingsUI.prefs.AvatarChatBg = true
	if avatarChatBackgroundEnabled() {
		t.Fatal("avatar chat background must be disabled when resolved theme is Dark")
	}

	osDarkThemeFn = func() bool { return false }
	setThemeMode(themeModeSystem)
	if theme != day {
		t.Fatal("system light mode did not resolve to day palette")
	}
	if !avatarChatBackgroundEnabled() {
		t.Fatal("avatar chat background should be active in Light mode when enabled")
	}

	setThemeMode(themeModeDark)
	if theme != night || avatarChatBackgroundEnabled() {
		t.Fatal("explicit dark theme failed or failed to disable avatar chat background")
	}
	setThemeMode(themeModeLight)
	if theme != day {
		t.Fatal("explicit light theme failed")
	}
}

func TestSettingsP5AppLock4CharCreateUnlockLockoutAndSafeLogout(t *testing.T) {
	testSocialState(t)
	resetDesktopTestState(t)
	resetSettingsProfP5TestState(t)
	fastAppLockPBKDF2(t)

	now := time.Date(2026, 12, 18, 15, 0, 0, 0, time.Local)
	screenLock.nowFn = func() time.Time { return now }

	arch, err := openArchive(t.TempDir(), "p5b-lock-user")
	if err != nil {
		t.Fatal(err)
	}
	defer arch.close()
	online = &network{archive: arch, hidden: knownHiddenState()}

	// 1. Ctrl+L / titlebar padlock when NOT enabled -> opens 404px Create modal!
	openAppLockSetupOrLock()
	if !lockModalUI.open || lockModalUI.mode != "create" || !settingsModalOpen() {
		t.Fatalf("openAppLockSetupOrLock when disabled did not open create modal: open=%v mode=%q", lockModalUI.open, lockModalUI.mode)
	}
	_, _, mw, _ := appLockModalBounds()
	if mw != 404 {
		t.Fatalf("create modal width = %d, want 404", mw)
	}
	// Type 4 ASCII chars into input1 -> Tab -> mismatched input2 -> error.
	settingsModalTextInput("aB1!")
	settingsModalKey(9, 0) // Tab to input2
	settingsModalTextInput("xY2@")
	settingsModalKey(13, 0) // Enter
	if !lockModalUI.open || lockModalUI.errMsg != "Mã khóa xác nhận không đúng" {
		t.Fatalf("mismatched create modal accepted: open=%v err=%q", lockModalUI.open, lockModalUI.errMsg)
	}
	// Fix input2 to match -> Enter saves PassLen=4 and locks immediately!
	for range 4 {
		settingsModalKey(8, 0)
	}
	settingsModalTextInput("aB1!")
	settingsModalKey(13, 0)
	if lockModalUI.open || !screenLock.enabled() || screenLock.prefs.PassLen != 4 || !screenLock.open() || screenLock.mode != "unlock" {
		t.Fatalf("create modal did not persist 4-char passcode and lock immediately: modal=%v enabled=%v passLen=%d lockMode=%q",
			lockModalUI.open, screenLock.enabled(), screenLock.prefs.PassLen, screenLock.mode)
	}

	// 2. 5 wrong attempts trigger 180s (00 : 03 : 00) lockout, second cycle 360s (00 : 06 : 00).
	enter := makeSDLKeyDownEvent(13, false)
	for range 5 {
		typeLockDigits(&screenLock, "0000")
		screenLock.event(&enter)
	}
	if !screenLock.lockedOut(now) || screenLock.cooldownTimer != "00 : 03 : 00" {
		t.Fatalf("expected 00 : 03 : 00 timer after 5 wrong attempts, got %q", screenLock.cooldownTimer)
	}
	now = now.Add(181 * time.Second)
	screenLock.idle(now)
	for range 5 {
		typeLockDigits(&screenLock, "1111")
		screenLock.event(&enter)
	}
	if !screenLock.lockedOut(now) || screenLock.cooldownTimer != "00 : 06 : 00" {
		t.Fatalf("expected 00 : 06 : 00 timer on second lockout cycle, got %q", screenLock.cooldownTimer)
	}

	// 3. CRITICAL ZERO-DATA-LOSS LOGOUT TEST (App Lock screen):
	// Open in-lock logout confirm -> checkbox MUST default unchecked -> confirming MUST return signOutLogoutOnly (NOT signOutForgetLocal)!
	logoutClick := makeSDLMouseDownEvent(1, W/2, min(H-34, H/2+194))
	screenLock.event(&logoutClick)
	if !screenLock.confirmLogout || screenLock.logoutDeleteHistory {
		t.Fatalf("in-lock logout modal state wrong: confirm=%v deleteHistory=%v", screenLock.confirmLogout, screenLock.logoutDeleteHistory)
	}
	screenLock.event(&enter)
	if !exitRequested {
		t.Fatal("in-lock logout confirm did not set exitRequested")
	}
	if mode := consumeSignOutMode(exitRequested); mode != signOutLogoutOnly {
		t.Fatalf("DATA-LOSS REGRESSION: unchecked in-lock logout returned %v, want signOutLogoutOnly!", mode)
	}
	exitRequested = false

	// Explicitly checking checkbox inside App Lock logout confirm -> returns signOutForgetLocal!
	screenLock.event(&logoutClick)
	space := makeSDLKeyDownEvent(32, false)
	screenLock.event(&space)
	if !screenLock.logoutDeleteHistory {
		t.Fatal("Space key did not toggle delete-history checkbox in App Lock logout modal")
	}
	screenLock.event(&enter)
	if mode := consumeSignOutMode(exitRequested); mode != signOutForgetLocal {
		t.Fatalf("checked in-lock logout returned %v, want signOutForgetLocal", mode)
	}
	exitRequested = false

	// 4. CRITICAL ZERO-DATA-LOSS LOGOUT TEST (Main confirmSignOutModal):
	screenLock.clear()
	confirmSignOutModal()
	if !signOutUI.open || signOutUI.deleteHistory || !settingsModalOpen() {
		t.Fatalf("confirmSignOutModal must open with unchecked deleteHistory: open=%v del=%v", signOutUI.open, signOutUI.deleteHistory)
	}
	settingsModalKey(13, 0) // Enter with unchecked checkbox
	if mode := consumeSignOutMode(exitRequested); mode != signOutLogoutOnly {
		t.Fatalf("DATA-LOSS REGRESSION: unchecked confirmSignOutModal returned %v, want signOutLogoutOnly!", mode)
	}
	exitRequested = false

	// Explicitly checking checkbox in confirmSignOutModal -> returns signOutForgetLocal!
	confirmSignOutModal()
	settingsModalKey(32, 0) // Space checks deleteHistory
	if !signOutUI.deleteHistory {
		t.Fatal("Space did not check deleteHistory in confirmSignOutModal")
	}
	settingsModalKey(13, 0)
	if mode := consumeSignOutMode(exitRequested); mode != signOutForgetLocal {
		t.Fatalf("checked confirmSignOutModal returned %v, want signOutForgetLocal", mode)
	}
	exitRequested = false

	// Defense in depth: bare consumeSignOutMode(true) without requestForgetLocalData MUST NEVER wipe local DB.
	if mode := consumeSignOutMode(true); mode == signOutForgetLocal {
		t.Fatal("DATA-LOSS REGRESSION: bare consumeSignOutMode(true) returned signOutForgetLocal!")
	}

	// 5. Remove modal (356px) verifies passcode and clears stored lock cleanly.
	openAppLockRemoveModal()
	_, _, rmW, _ := appLockModalBounds()
	if rmW != 356 || !lockModalUI.open || lockModalUI.mode != "remove" {
		t.Fatalf("remove modal bounds/state wrong: w=%d open=%v mode=%q", rmW, lockModalUI.open, lockModalUI.mode)
	}
	settingsModalTextInput("aB1!")
	settingsModalKey(13, 0)
	if lockModalUI.open || screenLock.enabled() {
		t.Fatalf("remove modal failed to disable app lock: modal=%v enabled=%v err=%q", lockModalUI.open, screenLock.enabled(), lockModalUI.errMsg)
	}

	// 6. Legacy 6-digit verifier (PassLen == 0) still unlocks cleanly without lockout!
	legacySalt := make([]byte, 16)
	screenLock.prefs = screenLockPrefs{Salt: legacySalt, Verifier: pinVerifier([]byte("123456"), legacySalt)}
	screenLock.start("unlock")
	typeLockDigits(&screenLock, "123456")
	screenLock.event(&enter)
	if screenLock.open() {
		t.Fatalf("legacy 6-digit hash (PassLen==0) failed to unlock: warning=%q", screenLock.warning)
	}
}

func TestSettingsP5ProfileModalsDOBDropdownsSharedPhotosAndPeerRetire(t *testing.T) {
	testSampleSocial(t)
	resetDesktopTestState(t)
	resetSettingsProfP5TestState(t)

	// 1. Self Profile: empty Bio hidden, 24x24 flush camera badge, no extra "Ảnh đại diện của tôi" bottom row.
	openSelfProfile()
	if social == nil || !social.profileSelf {
		t.Fatal("openSelfProfile failed")
	}
	social.profile.Status = ""
	b := social.bounds()
	lay := social.computeProfileLayout(b)
	for _, r := range lay.infoRows {
		if r.label == "Bio" {
			t.Fatal("empty Bio row should be hidden on Self Profile")
		}
	}
	if lay.avatarEdit.w != 24 || lay.avatarEdit.h != 24 || lay.avatarEdit.x != lay.avatar.x+lay.avatar.w-24 || lay.avatarEdit.y != lay.avatar.y+lay.avatar.h-24 {
		t.Fatalf("Self Profile camera badge not 24x24 flush bottom-right: av=%+v edit=%+v", lay.avatar, lay.avatarEdit)
	}

	// 2. Edit Profile: 3 DOB dropdowns (Ngày / Tháng / Năm) + profileEditDirty() gates submit!
	social.enterEditProfile()
	if social.mode != "editProfile" {
		t.Fatal("did not enter editProfile")
	}
	eb := social.bounds()
	elay := social.computeEditProfileLayout(eb)
	if elay.dobDay.w <= 0 || elay.dobMonth.w <= 0 || elay.dobYear.w <= 0 {
		t.Fatalf("missing 3 DOB dropdown rects: %+v", elay)
	}
	// Clicking submit while clean (not dirty) must NOT open confirm modal!
	modalTitle = ""
	social.clickEditProfile(eb, elay.submitBtn.x+10, elay.submitBtn.y+10)
	if modalTitle != "" {
		t.Fatalf("clean editProfile allowed submit when !profileEditDirty(): modal=%q", modalTitle)
	}
	// Open Month dropdown -> pick February (2) -> clamps day 31 to 28/29 and marks dirty!
	social.setEditDOBPart(31, 1, 1999)
	social.clickEditProfile(eb, elay.dobMonth.x+10, elay.dobMonth.y+10)
	if social.dobMenu != "month" {
		t.Fatalf("clicking Month dropdown did not open dobMenu: %q", social.dobMenu)
	}
	mr := social.dobDropdownRect(elay, "month")
	social.clickEditProfile(eb, mr.x+10, mr.y+4+1*32+10) // index 1 = February
	if social.editDOB != "28/02/1999" || social.dobMenu != "" {
		t.Fatalf("February clamp via DOB dropdown failed: editDOB=%q menu=%q", social.editDOB, social.dobMenu)
	}
	if !social.profileEditDirty() {
		t.Fatal("DOB dropdown change did not mark editProfile dirty")
	}

	// 3. Avatar History: single-row 68px footer with Hủy + Cập nhật.
	social.enterAvatarHistory(0)
	ab := social.bounds()
	alay := social.computeAvatarLayout(ab)
	if alay.cancelBtn.w <= 0 || alay.reuseBtn.w <= 0 || alay.cancelBtn.y != alay.reuseBtn.y {
		t.Fatalf("avatar history footer not single-row Hủy + Cập nhật: %+v", alay)
	}
	social.close()

	// 4. Peer Profile: peerOptions() routes to openPeerProfile(), Hình ảnh card, Báo xấu, Nhóm chung(0) disabled, incoming request UI!
	peerOptions(3)
	if social == nil || social.mode != "profile" || social.profileSelf {
		t.Fatalf("retired peerOptions() did not route to openPeerProfile: social=%+v", social)
	}
	social.mutualGroups = nil
	social.mutualLoaded = true
	social.mutualErr = ""
	social.profile.IsFriend = false
	social.hasIncomingReq = true
	social.incomingReqMsg = "Chào bạn, kết bạn nhé!"
	pb := social.bounds()
	play := social.computeProfileLayout(pb)
	if play.photosCardY <= play.infoCardY {
		t.Fatal("Peer Profile missing Hình ảnh shared photos card")
	}
	if play.strangerWarn.h == 0 || play.sayHiBox.h == 0 || play.reqRejectBtn.w == 0 || play.reqAcceptBtn.w == 0 {
		t.Fatalf("Peer Profile missing stranger banner / incoming say-hi box / Accept+Reject buttons: %+v", play)
	}
	foundMutualDisabled := false
	foundReport := false
	for _, a := range play.actions {
		if strings.HasPrefix(a.label, "Nhóm chung (0)") && a.disabled {
			foundMutualDisabled = true
		}
		if a.label == "Báo xấu" {
			foundReport = true
		}
	}
	if !foundMutualDisabled {
		t.Fatal("Nhóm chung (0) must be disabled when mutual count is 0")
	}
	if !foundReport {
		t.Fatal("Peer Profile missing Báo xấu action row")
	}
	// Blocked compact strip check.
	social.profile.IsBlocked = true
	playBlocked := social.computeProfileLayout(pb)
	if playBlocked.unblockStrip.h == 0 || playBlocked.unblockBtn.w == 0 {
		t.Fatalf("Blocked Peer Profile missing compact Bỏ chặn strip: %+v", playBlocked)
	}
	// Hover feedback check.
	if !social.hover(pb.x+40, pb.y+80) {
		t.Fatal("socialDialog.hover did not report dirty on cursor move")
	}
	social.close()

	// 5. community.go onFriendRealtimeChanged hook fires on handleFriend.
	fired := 0
	onFriendRealtimeChanged = func() { fired++ }
	store := inbox.NewPrivate()
	defer store.Close()
	installGroups(store, 2)
	c, _ := zalo.NewClient(zalo.Config{})
	n := &network{c: c, friendRequests: map[model.ID]string{}}
	n.handleFriend(event.FriendControl{Type: event.FriendRequestReceived, UID: "123456", Message: "Hi"})
	if fired != 1 {
		t.Fatalf("onFriendRealtimeChanged fired %d times, want 1", fired)
	}
}

func TestSettingsP5UserStatusPopoverAndShortcutsModal(t *testing.T) {
	testSampleSocial(t)
	resetDesktopTestState(t)
	resetSettingsProfP5TestState(t)
	W, H = 1200, 800

	// User Status Popover: 280px anchored to Self Avatar.
	openUserStatusPopover(rr(8, 36, 48, 48))
	if !userStatusPopoverOpen() {
		t.Fatal("userStatusPopover did not open")
	}
	px, py, pw, _ := userStatusPopoverBounds()
	if pw != 280 {
		t.Fatalf("userStatusPopover width = %d, want 280", pw)
	}
	rows := userStatusPopoverRowRects(px, py, pw)

	// Row 0: Hồ sơ của bạn -> opens Self Profile.
	userStatusPopoverClick(int(rows[0].X+20), int(rows[0].Y+10))
	if userStatusPopoverOpen() || social == nil || !social.profileSelf {
		t.Fatalf("Hồ sơ của bạn did not open Self Profile: pop=%v social=%+v", userStatusPopoverOpen(), social)
	}
	social.close()

	// Row 1: Cài đặt -> opens Settings Modal Tab 0.
	openUserStatusPopover(rr(8, 36, 48, 48))
	userStatusPopoverClick(int(rows[1].X+20), int(rows[1].Y+10))
	if userStatusPopoverOpen() || !settingsModalOpen() || settingsUI.tab != settingsTabGeneral {
		t.Fatalf("Cài đặt did not open Settings tab 0: pop=%v open=%v tab=%d", userStatusPopoverOpen(), settingsModalOpen(), settingsUI.tab)
	}
	closeSettingsModal()

	// Row 2: Đăng xuất -> opens confirmSignOutModal with unchecked deleteHistory!
	if settingsUI.results == nil {
		t.Fatal("settingsUI.results channel must be pre-initialized (race-free async post)")
	}
	// Verify opening userStatusPopover dismisses mutually exclusive 5C popovers.
	bizToolsPop.open = true
	zcloudPop.open = true
	bankCardPop.open = true
	openUserStatusPopover(rr(8, 36, 48, 48))
	if bizToolsPopoverOpen() || zcloudPopoverOpen() || bankCardPopoverOpen() {
		t.Fatalf("openUserStatusPopover must close 5C popovers: biz=%v zcloud=%v bank=%v",
			bizToolsPopoverOpen(), zcloudPopoverOpen(), bankCardPopoverOpen())
	}
	userStatusPopoverClick(int(rows[2].X+20), int(rows[2].Y+10))
	if userStatusPopoverOpen() || !signOutUI.open || signOutUI.deleteHistory {
		t.Fatalf("Đăng xuất did not open safe sign-out modal: pop=%v signOut=%v del=%v", userStatusPopoverOpen(), signOutUI.open, signOutUI.deleteHistory)
	}
	closeSettingsModal()

	// Shortcuts modal (440px): open, scroll, Esc close.
	openShortcutsModal()
	if !shortcutsModalOpen() {
		t.Fatal("shortcuts modal did not open")
	}
	_, _, sw, _ := shortcutsModalBounds()
	if sw != 440 {
		t.Fatalf("shortcuts modal width = %d, want 440", sw)
	}
	if len(shortcutSections()) < 4 {
		t.Fatal("shortcuts modal missing categorized sections")
	}
	shortcutsModalKey(27, 0)
	if shortcutsModalOpen() {
		t.Fatal("Esc did not close shortcuts modal")
	}

	if os.Getenv("TEST_GPU") == "1" {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		initSDL(true)
		defer shutdown()
		for _, pal := range []palette{day, night} {
			theme = pal
			openUserStatusPopover(rr(8, 36, 48, 48))
			drawUserStatusPopover()
			closeUserStatusPopover()
			openShortcutsModal()
			drawShortcutsModal()
			closeShortcutsModal()
			confirmSignOutModal()
			drawSettingsModal()
			closeSettingsModal()
			openAppLockCreateModal(false)
			drawSettingsModal()
			closeAppLockModal()
			api.RenderPresent(renderer)
		}
	}
}

func TestSettingsP5Live2FAParseAndCallToggle(t *testing.T) {
	resetSettingsProfP5TestState(t)

	if on, known := parseTwoFactorEnabled(accountSettingsSnapshot{Raw: map[string]json.RawMessage{"enable_2fa": json.RawMessage(`1`)}}); !known || !on {
		t.Fatalf("enable_2fa=1 parse failed: on=%v known=%v", on, known)
	}
	if on, known := parseTwoFactorEnabled(accountSettingsSnapshot{Raw: map[string]json.RawMessage{"two_factor_auth": json.RawMessage(`false`)}}); !known || on {
		t.Fatalf("two_factor_auth=false parse failed: on=%v known=%v", on, known)
	}
	if _, known := parseTwoFactorEnabled(accountSettingsSnapshot{Raw: map[string]json.RawMessage{}}); known {
		t.Fatal("empty snapshot should report twoFA known=false")
	}

	// Call toggle wiring.
	setReceiveIncomingCalls(false)
	if receiveIncomingCallsEnabled() {
		t.Fatal("setReceiveIncomingCalls(false) did not disable incoming calls")
	}
	setReceiveIncomingCalls(true)
	if !receiveIncomingCallsEnabled() {
		t.Fatal("setReceiveIncomingCalls(true) did not re-enable incoming calls")
	}
}
