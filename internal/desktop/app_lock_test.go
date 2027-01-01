package desktop

import (
	"crypto/md5"
	"encoding/binary"
	"encoding/hex"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func makeSDLTextInputEvent(s string) [64]byte {
	var ev [64]byte
	binary.LittleEndian.PutUint32(ev[0:], 0x303)
	copy(ev[12:44], s)
	return ev
}

func makeSDLKeyDownEvent(code int, ctrl bool) [64]byte {
	var ev [64]byte
	binary.LittleEndian.PutUint32(ev[0:], 0x300)
	binary.LittleEndian.PutUint32(ev[20:], uint32(int32(code)))
	if ctrl {
		ev[24] = 0x40
	}
	return ev
}

func makeSDLMouseDownEvent(button byte, x, y int) [64]byte {
	var ev [64]byte
	binary.LittleEndian.PutUint32(ev[0:], 0x401)
	ev[16] = button
	binary.LittleEndian.PutUint32(ev[20:], uint32(int32(x)))
	binary.LittleEndian.PutUint32(ev[24:], uint32(int32(y)))
	return ev
}

func makeSDLWindowCloseEvent() [64]byte {
	var ev [64]byte
	binary.LittleEndian.PutUint32(ev[0:], 0x200)
	ev[12] = 14
	return ev
}

func typeLockDigits(l *screenLockState, digits string) {
	for _, ch := range digits {
		ev := makeSDLTextInputEvent(string(ch))
		l.event(&ev)
	}
}

func fastAppLockPBKDF2(t *testing.T) {
	t.Helper()
	old := screenLockPBKDF2Iterations
	screenLockPBKDF2Iterations = 10000
	t.Cleanup(func() { screenLockPBKDF2Iterations = old })
}

func TestAppLockSetupVerifyUnlockAndPersist(t *testing.T) {
	testSocialState(t)
	resetDesktopTestState(t)

	// Verify production PBKDF2 default work factor (600,000 iterations) produces a valid 32-byte key.
	if screenLockPBKDF2Iterations != 600000 {
		t.Fatalf("expected production PBKDF2 iterations=600000, got %d", screenLockPBKDF2Iterations)
	}
	prodSalt := []byte("0123456789abcdef")
	prodKey := pinVerifier([]byte("246810"), prodSalt)
	if len(prodKey) != 32 {
		t.Fatalf("production PBKDF2 verifier length = %d, want 32", len(prodKey))
	}

	fastAppLockPBKDF2(t)
	arch, err := openArchive(t.TempDir(), "lock-user-1")
	if err != nil {
		t.Fatal(err)
	}
	defer arch.close()
	online = &network{archive: arch, hidden: knownHiddenState()}

	// Full 4-char ASCII setup flow: mismatch -> reset to "new" -> confirm match -> persisted.
	screenLock.start("new")
	typeLockDigits(&screenLock, "aB1!")
	enter := makeSDLKeyDownEvent(13, false)
	screenLock.event(&enter)
	if screenLock.mode != "verify" {
		t.Fatalf("expected verify mode, got %q", screenLock.mode)
	}
	// Mismatched confirmation returns to "new" with Zalo PC alert copy.
	typeLockDigits(&screenLock, "xY2@")
	screenLock.event(&enter)
	if screenLock.mode != "new" || screenLock.warning != "Mã khóa xác nhận không đúng" {
		t.Fatalf("expected mismatch reset, got mode=%q warning=%q", screenLock.mode, screenLock.warning)
	}
	// Matching 4-char confirmation persists salted verifier (PassLen=4) and clears sensitive buffers.
	typeLockDigits(&screenLock, "24aB")
	screenLock.event(&enter)
	typeLockDigits(&screenLock, "24aB")
	screenLock.event(&enter)
	if screenLock.open() || !screenLock.enabled() || screenLock.prefs.PassLen != 4 || len(screenLock.digits) != 0 || len(screenLock.first) != 0 {
		t.Fatalf("setup failed to save or scrub passcode: open=%v enabled=%v passLen=%d", screenLock.open(), screenLock.enabled(), screenLock.prefs.PassLen)
	}

	// Reload from encrypted archive automatically locks in "unlock" mode.
	if err := screenLock.load(arch); err != nil {
		t.Fatalf("screenLock.load failed: %v", err)
	}
	if !screenLock.open() || screenLock.mode != "unlock" || !screenLock.enabled() {
		t.Fatalf("reloaded app lock did not engage unlock mode: mode=%q enabled=%v", screenLock.mode, screenLock.enabled())
	}

	// Corrupt stored preference MUST fail closed on load.
	if err := arch.writeSetting(screenLockKey, screenLockPrefs{Salt: []byte("short"), Verifier: make([]byte, 32)}); err != nil {
		t.Fatal(err)
	}
	if err := screenLock.load(arch); err == nil {
		t.Fatal("corrupt screen lock salt was accepted instead of failing closed")
	}
	if err := arch.writeSetting(screenLockKey, screenLockPrefs{Salt: make([]byte, 16), Verifier: make([]byte, 32), Minutes: -5}); err != nil {
		t.Fatal(err)
	}
	if err := screenLock.load(arch); err == nil {
		t.Fatal("negative auto-lock minutes was accepted")
	}
}

func TestAppLockCtrlLImmediateLockChangeDisableAndLockout(t *testing.T) {
	testSocialState(t)
	resetDesktopTestState(t)
	fastAppLockPBKDF2(t)

	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.Local)
	screenLock.nowFn = func() time.Time { return now }

	arch, err := openArchive(t.TempDir(), "lock-user-2")
	if err != nil {
		t.Fatal(err)
	}
	defer arch.close()
	online = &network{archive: arch, hidden: knownHiddenState()}
	online.hidden.unlockedUntil = now.Add(3 * time.Minute)
	online.alerts.current = "42"
	online.alerts.title = "(2) Zalo Go"
	toast = "Tin nhắn nhạy cảm"

	salt := make([]byte, 16)
	screenLock.prefs = screenLockPrefs{Salt: salt, Verifier: pinVerifier([]byte("a1b2"), salt), PassLen: 4}
	if !screenLock.store(screenLock.prefs) {
		t.Fatal("failed to persist initial app lock prefs")
	}

	// Ctrl+L immediately engages lock screen, clears toast/alerts, and relocks 4-digit hidden chats.
	if !keyWithMods('l', true, false) {
		t.Fatal("Ctrl+L returned false")
	}
	if !screenLock.open() || screenLock.mode != "unlock" {
		t.Fatalf("Ctrl+L did not lock app: mode=%q", screenLock.mode)
	}
	if toast != "" || online.alerts.current != "" || !online.hidden.unlockedUntil.IsZero() {
		t.Fatalf("Ctrl+L left sensitive UI state behind: toast=%q alert=%q hiddenUntil=%v", toast, online.alerts.current, online.hidden.unlockedUntil)
	}

	// 5 wrong attempts trigger 180-second (00 : 03 : 00) lockout cooldown.
	enter := makeSDLKeyDownEvent(13, false)
	for i := range 5 {
		typeLockDigits(&screenLock, "9999")
		screenLock.event(&enter)
		if !screenLock.open() {
			t.Fatalf("wrong passcode unlocked on attempt %d", i+1)
		}
	}
	if !screenLock.lockedOut(now) || screenLock.cooldownTimer != "00 : 03 : 00" {
		t.Fatalf("expected 180s (00 : 03 : 00) lockout after 5 failures, warning=%q timer=%q", screenLock.warning, screenLock.cooldownTimer)
	}

	// Even correct passcode is blocked during cooldown, AND lockout persists across restart!
	now = now.Add(10 * time.Second)
	if !screenLock.idle(now) || screenLock.cooldownTimer != "00 : 02 : 50" {
		t.Fatalf("expected live countdown update to 00 : 02 : 50, warning=%q timer=%q", screenLock.warning, screenLock.cooldownTimer)
	}
	// Reloading from archive mid-lockout MUST retain lockout cooldown (no restart bypass).
	if err := screenLock.load(arch); err != nil {
		t.Fatalf("reload during lockout failed: %v", err)
	}
	if !screenLock.lockedOut(now) {
		t.Fatal("restarting app bypassed persisted lockout cooldown")
	}
	typeLockDigits(&screenLock, "a1b2")
	if len(screenLock.digits) != 0 {
		t.Fatal("chars accepted while locked out")
	}
	screenLock.digits = []byte("a1b2")
	screenLock.submit()
	if !screenLock.open() {
		t.Fatal("unlock succeeded during active lockout cooldown")
	}

	// After cooldown expires, correct passcode unlocks cleanly.
	now = now.Add(175 * time.Second)
	screenLock.idle(now)
	typeLockDigits(&screenLock, "a1b2")
	screenLock.event(&enter)
	if screenLock.open() || screenLock.failures != 0 {
		t.Fatalf("valid passcode failed after cooldown: open=%v failures=%d warning=%q", screenLock.open(), screenLock.failures, screenLock.warning)
	}

	// Change passcode flow: a1b2 -> x9Y!.
	screenLock.start("change")
	typeLockDigits(&screenLock, "a1b2")
	screenLock.event(&enter)
	if screenLock.mode != "new" {
		t.Fatalf("expected new mode after verifying old passcode, got %q", screenLock.mode)
	}
	typeLockDigits(&screenLock, "x9Y!")
	screenLock.event(&enter)
	typeLockDigits(&screenLock, "x9Y!")
	screenLock.event(&enter)
	if screenLock.open() || !screenLock.enabled() {
		t.Fatal("passcode change did not complete")
	}
	// Old passcode rejected, new passcode unlocks.
	screenLock.start("unlock")
	typeLockDigits(&screenLock, "a1b2")
	screenLock.event(&enter)
	if !screenLock.open() {
		t.Fatal("old passcode still unlocked after change")
	}
	typeLockDigits(&screenLock, "x9Y!")
	screenLock.event(&enter)
	if screenLock.open() {
		t.Fatal("new passcode failed to unlock")
	}

	// Disable passcode flow: verifies current passcode and removes persisted verifier.
	screenLock.start("disable")
	typeLockDigits(&screenLock, "x9Y!")
	screenLock.event(&enter)
	if screenLock.open() || screenLock.enabled() {
		t.Fatalf("disable failed: open=%v enabled=%v", screenLock.open(), screenLock.enabled())
	}
	if err := screenLock.load(arch); err != nil || screenLock.open() || screenLock.enabled() {
		t.Fatalf("disabled lock re-engaged on reload: err=%v open=%v enabled=%v", err, screenLock.open(), screenLock.enabled())
	}
}

func TestAppLockClipboardCopyDisabledAndInputIsolation(t *testing.T) {
	testSocialState(t)
	m := resetDesktopTestState(t)
	fastAppLockPBKDF2(t)

	winHost := &mockWindowHost{}
	tray := &mockTrayBackend{}
	m.window = winHost
	m.init(tray, nil)

	salt := make([]byte, 16)
	screenLock.prefs = screenLockPrefs{Salt: salt, Verifier: pinVerifier([]byte("a1B!"), salt), PassLen: 4}
	screenLock.start("unlock")

	// Non-ASCII character rejected with warning, and SDL text buffer scrubbed.
	badEv := makeSDLTextInputEvent("ă")
	screenLock.event(&badEv)
	if len(screenLock.digits) != 0 || screenLock.warning != "Vui lòng chỉ nhập ký tự ASCII không dấu" {
		t.Fatalf("non-ASCII input not rejected: digits=%q warning=%q", screenLock.digits, screenLock.warning)
	}
	if badEv[12] != 0 {
		t.Fatal("SDL text event buffer was not scrubbed")
	}

	// Typing 3 ASCII chars populates masked buffer and scrubs event bytes.
	ev := makeSDLTextInputEvent("a1B")
	screenLock.event(&ev)
	if string(screenLock.digits) != "a1B" || ev[12] != 0 || ev[13] != 0 || ev[14] != 0 {
		t.Fatalf("ASCII entry or scrubbing failed: digits=%q", screenLock.digits)
	}

	// Clipboard copy/cut/paste/select-all (Ctrl+C, Ctrl+X, Ctrl+V, Ctrl+A) MUST be blocked!
	for _, key := range []int{'c', 'C', 'x', 'X', 'v', 'V', 'a', 'A', 'k', 'f', 'g'} {
		kev := makeSDLKeyDownEvent(key, true)
		if !screenLock.event(&kev) {
			t.Fatalf("Ctrl+%c unexpectedly quit lock screen", key)
		}
	}
	if string(screenLock.digits) != "a1B" || !screenLock.open() {
		t.Fatalf("clipboard/shortcut keys altered lock state: digits=%q open=%v", screenLock.digits, screenLock.open())
	}

	// Esc and right-click cannot escape unlock screen or open context menu.
	esc := makeSDLKeyDownEvent(27, false)
	screenLock.event(&esc)
	rightClick := makeSDLMouseDownEvent(3, W/2, H/2)
	screenLock.event(&rightClick)
	if !screenLock.open() || len(menuItems) != 0 {
		t.Fatal("Esc or right-click bypassed unlock screen")
	}

	// Window close while locked hides to tray AND STAYS LOCKED when CloseToTray=true.
	closeEv := makeSDLWindowCloseEvent()
	if !screenLock.event(&closeEv) {
		t.Fatal("close while locked should hide to tray when tray+CloseToTray active")
	}
	if !winHost.hidden || !screenLock.open() {
		t.Fatalf("window must be hidden and still locked: hidden=%v locked=%v", winHost.hidden, screenLock.open())
	}

	// Logout confirmation inside lock screen: cancel stays locked, confirm sets exitRequested and quits.
	logoutClick := makeSDLMouseDownEvent(1, W/2, min(H-34, H/2+194))
	screenLock.event(&logoutClick)
	if !screenLock.confirmLogout {
		t.Fatal("clicking Đăng xuất did not open in-lock confirmation")
	}
	screenLock.event(&esc)
	if screenLock.confirmLogout || !screenLock.open() || exitRequested {
		t.Fatal("canceling logout confirmation did not return to lock screen")
	}
	screenLock.event(&logoutClick)
	if screenLock.logoutDeleteHistory {
		t.Fatal("in-lock logout delete-history checkbox must default unchecked")
	}
	confirmEnter := makeSDLKeyDownEvent(13, false)
	if screenLock.event(&confirmEnter) || !exitRequested {
		t.Fatalf("confirming logout did not request session logout: exitRequested=%v", exitRequested)
	}
	if got := consumeSignOutMode(exitRequested); got != signOutLogoutOnly {
		t.Fatalf("unchecked in-lock logout MUST preserve local history (signOutLogoutOnly), got %v", got)
	}
}

func TestAppLockIdleTimeoutPausedDuringCallAndRecording(t *testing.T) {
	testSocialState(t)
	resetDesktopTestState(t)
	fastAppLockPBKDF2(t)

	oldCall := activeCall
	oldSheet := sheet
	defer func() { activeCall = oldCall; sheet = oldSheet }()

	now := time.Date(2026, 12, 18, 14, 0, 0, 0, time.Local)
	screenLock.nowFn = func() time.Time { return now }
	salt := make([]byte, 16)
	screenLock.prefs = screenLockPrefs{Salt: salt, Verifier: pinVerifier([]byte("222333"), salt), Minutes: 5}
	screenLock.lastInput = now

	// 4m59s idle: must remain unlocked.
	if screenLock.idle(now.Add(4*time.Minute+59*time.Second)) || screenLock.open() {
		t.Fatal("locked before configured idle timeout")
	}

	// Active call pauses auto-lock AND refuses manual Ctrl+L lock.
	activeCall = &callState{}
	now = now.Add(20 * time.Minute)
	if screenLock.idle(now) || screenLock.open() {
		t.Fatal("auto-lock engaged during active call")
	}
	screenLock.start("unlock")
	if screenLock.open() || toast != "Kết thúc cuộc gọi hoặc ghi âm trước khi khóa" {
		t.Fatalf("manual lock allowed during active call: open=%v toast=%q", screenLock.open(), toast)
	}
	activeCall = nil

	// Active voice recording pauses auto-lock AND refuses manual lock.
	sheet = &deskSheet{recording: &recordMeter{started: now}}
	now = now.Add(20 * time.Minute)
	if screenLock.idle(now) || screenLock.open() {
		t.Fatal("auto-lock engaged during active voice recording")
	}
	toast = ""
	screenLock.start("unlock")
	if screenLock.open() || toast != "Kết thúc cuộc gọi hoặc ghi âm trước khi khóa" {
		t.Fatalf("manual lock allowed during voice recording: open=%v toast=%q", screenLock.open(), toast)
	}
	sheet = nil

	// Once call/recording ended, timer resumes from last paused timestamp.
	if screenLock.idle(now.Add(4*time.Minute)) || screenLock.open() {
		t.Fatal("auto-lock fired too early after recording ended")
	}
	if !screenLock.idle(now.Add(5*time.Minute)) || !screenLock.open() || screenLock.mode != "unlock" {
		t.Fatal("auto-lock did not engage after 5 idle minutes post-recording")
	}
}

func TestAppLockIndependentFromHiddenChat4DigitPIN(t *testing.T) {
	testSocialState(t)
	resetDesktopTestState(t)
	fastAppLockPBKDF2(t)

	arch, err := openArchive(t.TempDir(), "lock-user-3")
	if err != nil {
		t.Fatal(err)
	}
	defer arch.close()

	hiddenSum := md5.Sum([]byte("4321"))
	hiddenHash := hex.EncodeToString(hiddenSum[:])
	hiddenSnap := hiddenSnapshot{PIN: hiddenHash, Threads: map[model.ID]bool{"700": true}}
	if err := arch.writeSetting(hiddenKey, hiddenSnap); err != nil {
		t.Fatal(err)
	}

	online = &network{archive: arch, hidden: hiddenState{snapshot: hiddenSnap, ready: true, unlockedUntil: time.Now().Add(3 * time.Minute)}}
	salt := make([]byte, 16)
	screenLock.prefs = screenLockPrefs{Salt: salt, Verifier: pinVerifier([]byte("z9X!"), salt), PassLen: 4}
	if !screenLock.store(screenLock.prefs) {
		t.Fatal("failed to save 4-char app lock")
	}

	// Locking App Lock immediately revokes temporary 4-digit hidden-chat unlock.
	screenLock.start("unlock")
	if chatAccess("700") {
		t.Fatal("hidden chat stayed accessible after app lock engaged")
	}

	// 4-digit hidden PIN MUST NOT unlock 4-char App Lock.
	typeLockDigits(&screenLock, "4321")
	enter := makeSDLKeyDownEvent(13, false)
	screenLock.event(&enter)
	if !screenLock.open() || screenLock.warning != "Sai mã khóa. Vui lòng nhập lại" {
		t.Fatalf("4-digit hidden PIN accepted by app lock: open=%v warning=%q", screenLock.open(), screenLock.warning)
	}
	// Unlock with App Lock 4-char passcode.
	typeLockDigits(&screenLock, "z9X!")
	screenLock.event(&enter)
	if screenLock.open() {
		t.Fatal("4-char app lock passcode failed to unlock")
	}

	// Unlocking App Lock MUST NOT unlock 4-digit hidden chats, and MUST preserve hidden PIN.
	if chatAccess("700") {
		t.Fatal("unlocking app lock leaked access to 4-digit hidden chat")
	}
	if online.hidden.snapshot.PIN != hiddenHash {
		t.Fatal("app lock modified 4-digit hidden chat PIN")
	}

	// Disabling App Lock MUST leave hidden-chats/v1 untouched in archive.
	screenLock.start("disable")
	typeLockDigits(&screenLock, "z9X!")
	screenLock.event(&enter)
	if screenLock.enabled() {
		t.Fatal("4-char app lock failed to disable")
	}
	var persistedHidden hiddenSnapshot
	if err := arch.readSetting(hiddenKey, &persistedHidden); err != nil || persistedHidden.PIN != hiddenHash || !persistedHidden.Threads["700"] {
		t.Fatalf("disabling app lock corrupted 4-digit hidden chat archive: err=%v snap=%+v", err, persistedHidden)
	}
}

func TestAppLockOcclusionAndLiveSyncContinuity(t *testing.T) {
	testSocialState(t)
	resetDesktopTestState(t)
	fastAppLockPBKDF2(t)

	arch, err := openArchive(t.TempDir(), "lock-user-4")
	if err != nil {
		t.Fatal(err)
	}
	defer arch.close()

	store := inbox.NewPrivate()
	defer store.Close()
	store.SetSink(arch)
	store.Describe("501", "Nhóm Đang Hoạt Động", 3)
	installGroups(store, 1)
	online = &network{archive: arch, hidden: knownHiddenState()}

	salt := make([]byte, 16)
	screenLock.prefs = screenLockPrefs{Salt: salt, Verifier: pinVerifier([]byte("55aB"), salt), PassLen: 4}
	screenLock.start("unlock")
	revBefore := store.Revision()

	// Live message reception & encrypted archive persistence MUST continue uninterrupted while locked!
	store.Add(event.GroupMessage{
		GroupID: "501",
		Message: model.Message{
			MsgID:       "9007199254740995",
			UIDFrom:     "88",
			SenderName:  "An",
			TimestampMS: time.Now().UnixMilli(),
			Content:     "Tin nhắn đến khi đang khóa màn hình",
			MsgType:     model.MsgTypeText,
		},
	})
	if store.Revision() <= revBefore {
		t.Fatal("live store did not receive message while locked")
	}
	if err := arch.flush([]record{{id: "501", msg: inbox.Message{ID: "9007199254740996", UID: "88", Sender: "An", At: time.Now().UnixMilli(), Text: "Tin nhắn lưu trữ khi đang khóa", Plain: true}}}); err != nil {
		t.Fatalf("encrypted archive write failed while locked: %v", err)
	}
	if !screenLock.open() {
		t.Fatal("incoming message dismissed lock screen")
	}

	// Render occlusion check via SDL2 when TEST_GPU=1: verify nav rail & chat are 100% occluded by p.bg!
	if os.Getenv("TEST_GPU") != "1" {
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	oldW, oldH, oldTheme, oldName := W, H, theme, profileName
	defer func() { W, H, theme, profileName = oldW, oldH, oldTheme, oldName }()
	profileName = "Nguyễn Minh Anh"
	initSDL(true)
	defer shutdown()

	readPixel := func(x, y int) uint32 {
		b := rr(x, y, 1, 1)
		var px [4]byte
		check(api.RenderReadPixels(renderer, &b, rgba32, &px[0], 4))
		return uint32(px[0])<<16 | uint32(px[1])<<8 | uint32(px[2])
	}

	for _, p := range []palette{day, night} {
		theme = p
		typeLockDigits(&screenLock, "55a")
		scene()
		// Nav rail area (3, 34) and chat area (navEnd+20, top+120) MUST be pure p.bg (ZERO chat/nav bleed-through!).
		if got := readPixel(3, 34); got != p.bg {
			t.Fatalf("nav rail leaked through lock screen: got #%06x want #%06x", got, p.bg)
		}
		if got := readPixel(navEnd+20, top+120); got != p.bg {
			t.Fatalf("chat pane leaked through lock screen: got #%06x want #%06x", got, p.bg)
		}
		bx, by, iw, _, bh := appLockBarRect()
		// Attached CTA button (.app-lock__main__input a) must be 60%-alpha disabled accent when only 3 chars entered (distinct from full p.accent and p.bg).
		disPx := readPixel(bx+iw+4, by+bh/2)
		if disPx == p.accent || disPx == p.bg {
			t.Fatalf("expected 60%%-alpha disabled CTA accent with 3 chars: got #%06x (accent=#%06x bg=#%06x)", disPx, p.accent, p.bg)
		}
		// Entering 4th char activates attached CTA button to solid p.accent.
		typeLockDigits(&screenLock, "B")
		scene()
		if got := readPixel(bx+iw+4, by+bh/2); got != p.accent {
			t.Fatalf("expected active CTA accent with 4 chars: got #%06x want #%06x", got, p.accent)
		}
		// Clear digits for next theme pass.
		clear(screenLock.digits)
		screenLock.digits = nil
		api.RenderPresent(renderer)
	}
}
