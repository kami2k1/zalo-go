//go:build windows

package desktop

import (
	"image"
	"os"
	"runtime"
	"testing"
)

func TestWinScreenshotKeysReplaceOnlyAfterSuccess(t *testing.T) {
	if startNativeScreenshotKeys(&screenshotKeys{}) {
		t.Fatal("tests must never register real system shortcuts")
	}
	s := &screenshotKeys{}
	first, second := winScreenshotCombo("Ctrl + Alt + S"), winScreenshotCombo("Ctrl + Alt + A")
	next := winScreenshotCombo("Ctrl+Shift+P")
	if first != 'S'<<16|3 || second != 'A'<<16|3 || next != 'P'<<16|6 || first != winScreenshotCombo("alt+control+s") {
		t.Fatal("wrong Windows key or modifier bits")
	}
	for _, bad := range []string{"", "X", "Shift + X", "Ctrl", "Ctrl+Alt+", "Ctrl+Ctrl+P", "Ctrl+P+L", "Win+X", "Ctrl+F11"} {
		if winScreenshotCombo(bad) != 0 {
			t.Fatalf("invalid key %q was accepted", bad)
		}
	}
	registered := make(map[uintptr]uintptr)
	fail := false
	calls := 0
	k := &winScreenshotKeys{
		register: func(id, key uintptr) bool {
			calls++
			if key == next && len(registered) != 2 {
				t.Fatal("released old key before replacement was registered")
			}
			if _, exists := registered[id]; exists {
				t.Fatal("reused active ID")
			}
			if fail {
				return false
			}
			registered[id] = key
			return true
		},
		unregister: func(id uintptr) {
			if _, ok := registered[id]; !ok {
				t.Fatal("released an unowned key")
			}
			delete(registered, id)
		},
	}
	if k.replace(s, true, first) != nil || k.replace(s, false, second) != nil || k.replace(s, true, first) != nil ||
		k.replace(s, true, second) == nil || k.replace(s, true, 0) == nil || calls != 2 {
		t.Fatal("should register each selected combo exactly once")
	}
	orig := k.slots
	fail = true
	if k.replace(s, true, next) == nil || k.slots != orig || registered[orig[0].id] != first {
		t.Fatal("another application owns that key, original must remain registered")
	}
	fail = false
	if k.replace(s, true, next) != nil || k.slots[0].id == orig[0].id || registered[orig[0].id] != 0 || len(registered) != 2 {
		t.Fatal("replacement did not retire the old ID")
	}
	k.release()
	k.release()
	if len(registered) != 0 {
		t.Fatal("leaked registrations after sign out")
	}
}

func TestWinScreenshotSettingsWaitForRegistration(t *testing.T) {
	screenshotFixture(t)
	old := activeScreenshotKeys
	t.Cleanup(func() { activeScreenshotKeys = old })
	settingsUI.prefs = defaultSettingsModalPrefs()
	settingsUI.open = true
	before := settingsUI.prefs.HotkeyScreenshotWithWin
	var answer func(error)
	requests := 0
	s := &screenshotKeys{owner: online, change: func(with bool, combo string, done func(error)) {
		if !with || combo != "Ctrl + Shift + P" {
			t.Fatal("wrong selected combo")
		}
		requests++
		answer = done
	}}
	activeScreenshotKeys = s
	set := func() {
		settingsUI.captureHotkey = "withWin"
		if !settingsModalKey('p', 0xc0|3) {
			t.Fatal("key was not handled")
		}
	}
	set()
	if answer == nil || !s.pending || screenshotKeyCombo(true) != before {
		t.Fatal("preference was changed before Windows replied")
	}
	answer(errScreenshotKeyBusy)
	if !settingsUI.statusErr || s.pending || screenshotKeyCombo(true) != before {
		t.Fatal("failure lost the previous preference")
	}
	settingsUI.captureHotkey = "withWin"
	s.capture(mainWindowID(), false)
	if crop != nil || requests != 1 || !settingsUI.statusErr || settingsUI.captureHotkey != "" {
		t.Fatal("recording an occupied shortcut started a capture")
	}
	set()
	answer(nil)
	if settingsUI.statusErr || screenshotKeyCombo(true) != "Ctrl + Shift + P" || s.pending {
		t.Fatal("successful registration was not saved")
	}
	set()
	activeScreenshotKeys = nil
	settingsUI.prefs = defaultSettingsModalPrefs()
	answer(nil)
	if screenshotKeyCombo(true) != before {
		t.Fatal("late registration changed another session")
	}
}

func TestWinScreenshotHotkeyHiddenSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("hidden SDL required")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	screenshotFixture(t)
	oldKeys, oldChats, oldHide, oldDirty := activeScreenshotKeys, popoutChats, subWindowHiddenForTest, popoutMainDirty
	oldHidden, oldMin, oldFocus := windowHidden, windowMinimized, windowFocused
	oldMode, oldExit := screenLock.mode, exitRequested
	defer func() {
		closeCrop()
		shutdown()
		activeScreenshotKeys, popoutChats, subWindowHiddenForTest, popoutMainDirty = oldKeys, oldChats, oldHide, oldDirty
		windowHidden, windowMinimized, windowFocused = oldHidden, oldMin, oldFocus
		screenLock.mode, exitRequested = oldMode, oldExit
	}()
	live = false
	initSDL(true)
	live = true
	windowHidden, windowFocused, exitRequested = true, false, false
	subWindowHiddenForTest = true
	settingsUI.open = false
	settingsUI.prefs = defaultSettingsModalPrefs()
	s := &screenshotKeys{owner: online}
	activeScreenshotKeys = s
	sub := &sdlSubWindow{kind: subWinChat, windowID: 9001, threadID: "u102"}
	pc := newPopoutChatWindow(sub, "u102", 1, "", 0, 0)
	popoutChats = []*popoutChatWindow{pc}
	k := &winScreenshotKeys{register: func(_, _ uintptr) bool { return true }, unregister: func(uintptr) {}}
	if err := k.replace(s, false, winScreenshotCombo("Ctrl+Alt+A")); err != nil {
		t.Fatal(err)
	}
	b := k.slots[1]
	calls := 0
	captureDesktopScreenFn = func(with bool) (*image.NRGBA, error) {
		if with || !onSDLThread() {
			t.Fatal("capture on wrong thread or in wrong mode")
		}
		calls++
		return image.NewNRGBA(image.Rect(0, 0, W, H)), nil
	}
	s.windowEvent(sub.windowID, sdlWindowEventFocusGained)
	s.windowEvent(sub.windowID, sdlWindowEventFocusLost)
	k.press(b.id+1, b.key)
	k.press(b.id, b.key+1)
	keyWithModsAlt('a', true, false, true)
	if calls != 0 || crop != nil {
		t.Fatal("stale key or duplicate local SDL shortcut captured")
	}
	done := make(chan struct{})
	go func() {
		k.press(b.id, b.key)
		close(done)
	}()
	<-done
	s.windowEvent(mainWindowID(), sdlWindowEventFocusGained)
	if calls != 0 {
		t.Fatal("native thread invoked capture directly")
	}
	drainSDLQueue()
	if calls != 1 || crop == nil || crop.origin.child != pc || crop.origin.thread != "u102" || selected != 0 {
		t.Fatal("queued screenshot was routed to the wrong conversation")
	}
	k.press(b.id, b.key)
	closeCrop()
	s.windowEvent(sub.windowID, sdlWindowEventFocusGained)
	sub.closing = true
	k.press(b.id, b.key)
	s.windowEvent(sub.windowID, sdlWindowEventClose)
	screenLock.mode = "unlock"
	k.press(b.id, b.key)
	screenLock.mode = ""
	activeScreenshotKeys = nil
	k.press(b.id, b.key)
	if calls != 1 || crop != nil || len(online.requests) != 0 {
		t.Fatal("stale, repeated or locked capture was accepted")
	}
	activeScreenshotKeys = s
	k.press(b.id, b.key|winModNoRepeat)
	if calls != 2 || crop == nil || crop.origin.child != nil || crop.origin.thread != "100" {
		t.Fatal("main window did not regain the shortcut")
	}
}
