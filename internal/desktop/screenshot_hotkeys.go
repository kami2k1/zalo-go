package desktop

import (
	"sync/atomic"
	"time"
)

// The application owns a pair of shortcuts only for the current signed-in
// session. Only opener is read by the native window thread.
type screenshotKeys struct {
	owner   *network
	opener  atomic.Uint32
	change  func(with bool, combo string, done func(error))
	release func()
	pending bool
}

var activeScreenshotKeys *screenshotKeys

func startScreenshotKeys() func() {
	keys := &screenshotKeys{owner: online}
	if online == nil || !startNativeScreenshotKeys(keys) {
		return func() {}
	}
	activeScreenshotKeys = keys
	keys.opener.Store(activeOpenerWindowID())
	for _, with := range []bool{true, false} {
		combo := screenshotKeyCombo(with)
		keys.change(with, combo, func(err error) {
			if activeScreenshotKeys == keys && err != nil {
				notice(combo + " · " + err.Error())
			}
		})
	}
	return func() {
		activeScreenshotKeys = nil
		keys.release()
	}
}

func screenshotKeyCombo(with bool) string {
	if with {
		return settingsUI.prefs.HotkeyScreenshotWithWin
	}
	return settingsUI.prefs.HotkeyScreenshotNoWin
}

// Preserve the last focused chat when switching to another application.
// A picker or other auxiliary window must not take ownership of the result.
func (s *screenshotKeys) windowEvent(id uint32, event byte) {
	switch event {
	case sdlWindowEventFocusGained:
		if id == mainWindowID() || findPopoutChatByWindowID(id) != nil {
			s.opener.Store(id)
		}
	case sdlWindowEventClose:
		s.opener.CompareAndSwap(id, mainWindowID())
	}
}

func (s *screenshotKeys) capture(id uint32, with bool) {
	if activeScreenshotKeys != s || online == nil || online != s.owner || online.closed.Load() ||
		exitRequested || crop != nil || screenLock.open() {
		return
	}
	// SDL drains callbacks before its regular idle check. Reconcile an
	// expired lock first, without treating unrelated tray updates as locks.
	if screenLock.enabled() {
		screenLock.idle(time.Now())
		if screenLock.open() || exitRequested {
			return
		}
	}
	if settingsUI.open {
		// Windows consumes a registered chord before SDL can see it.
		if settingsUI.captureHotkey != "" && !signOutUI.open && !lockModalUI.open {
			setScreenshotKey(screenshotKeyCombo(with))
		}
		return
	}
	if signOutUI.open || lockModalUI.open || mainPhotoOverlayOpen() || modalTitle != "" {
		return
	}
	if id == mainWindowID() {
		startCropWithMode(with)
		return
	}
	if pc := findPopoutChatByWindowID(id); pc != nil && pc.sub != nil && !pc.sub.closing && !pc.sub.hiddenByLock {
		withChildChatContext(pc, func() { startCropWithMode(with) })
	}
}

func setScreenshotKey(combo string) {
	with := settingsUI.captureHotkey == "withWin"
	settingsUI.captureHotkey = ""
	if combo == screenshotKeyCombo(!with) {
		settingsUI.statusErr = true
		settingsUI.statusMsg = "Phím tắt bị trùng với chụp kèm cửa sổ Zalo"
		if with {
			settingsUI.statusMsg = "Phím tắt bị trùng với chụp không kèm cửa sổ Zalo"
		}
		return
	}
	s := activeScreenshotKeys
	finish := func(err error) {
		if activeScreenshotKeys != s || s != nil && s.owner != online {
			return
		}
		if s != nil {
			s.pending = false
		}
		if err != nil {
			settingsUI.statusMsg, settingsUI.statusErr = err.Error(), true
			return
		}
		if with {
			settingsUI.prefs.HotkeyScreenshotWithWin = combo
		} else {
			settingsUI.prefs.HotkeyScreenshotNoWin = combo
		}
		saveSettingsModalPrefs()
		settingsUI.statusMsg, settingsUI.statusErr = "Đã cập nhật phím tắt: "+combo, false
	}
	if s == nil {
		finish(nil)
		return
	}
	if !s.pending {
		s.pending = true
		s.change(with, combo, finish)
	}
}
