//go:build windows

package desktop

import (
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
)

const (
	winWMAppScreenshotKeys = winWMApp + 14
	winWMHotkey            = 0x0312
	winModNoRepeat         = 0x4000
	winModAlt              = 1
	winModCtrl             = 2
	winModShift            = 4
)

var (
	procRegisterHotKey      = modUser32.NewProc("RegisterHotKey")
	procUnregisterHotKey    = modUser32.NewProc("UnregisterHotKey")
	procVkKeyScanW          = modUser32.NewProc("VkKeyScanW")
	errScreenshotKeyBusy    = errors.New("Phím tắt đang được sử dụng. Vui lòng chọn tổ hợp khác.")
	errScreenshotKeyInvalid = errors.New("Tổ hợp phím chụp màn hình không hợp lệ.")
	errScreenshotKeyHost    = errors.New("Không thể đăng ký phím chụp màn hình với Windows.")
)

type winScreenshotBinding struct {
	session *screenshotKeys
	id, key uintptr
}

// Registrations and hotkey messages belong exclusively to the Win32 host.
// Only the request queue is shared with SDL. A window message alone cannot
// select or change a binding.
type winScreenshotKeys struct {
	mu         sync.Mutex
	queue      []func()
	slots      [2]winScreenshotBinding
	register   func(id, key uintptr) bool
	unregister func(id uintptr)
}

func startNativeScreenshotKeys(s *screenshotKeys) bool {
	if testing.Testing() || os.Getenv("TEST_GPU") == "1" {
		return false
	}
	h := getCurrentWinHost()
	if h == nil || h.trayHwnd == 0 {
		return false
	}
	k, hwnd := &h.captureKeys, h.trayHwnd
	s.change = func(with bool, combo string, done func(error)) {
		if !k.post(hwnd, func() {
			key := winScreenshotCombo(combo)
			err := k.replace(s, with, key)
			runOnSDLThread(func() { done(err) })
		}) {
			done(errScreenshotKeyHost)
		}
	}
	s.release = func() { k.post(hwnd, k.release) }
	return true
}

func (k *winScreenshotKeys) init(hwnd uintptr) {
	k.register = func(id, key uintptr) bool {
		r, _, _ := procRegisterHotKey.Call(hwnd, id, key&0xffff|winModNoRepeat, key>>16)
		return r != 0
	}
	k.unregister = func(id uintptr) { _, _, _ = procUnregisterHotKey.Call(hwnd, id) }
}

func (k *winScreenshotKeys) post(hwnd uintptr, f func()) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	if len(k.queue) == 0 {
		if ok, _, _ := procPostMessageW.Call(hwnd, winWMAppScreenshotKeys, 0, 0); ok == 0 {
			return false
		}
	}
	k.queue = append(k.queue, f)
	return true
}

func (k *winScreenshotKeys) drain() {
	k.mu.Lock()
	pending := k.queue
	k.queue = nil
	k.mu.Unlock()
	for _, f := range pending {
		f()
	}
}

func winScreenshotCombo(combo string) uintptr {
	var mods, key uintptr
	parts := strings.Split(combo, "+")
	for i, raw := range parts {
		part := strings.ToUpper(strings.TrimSpace(raw))
		var mod uintptr
		switch part {
		case "CTRL", "CONTROL":
			mod = winModCtrl
		case "ALT":
			mod = winModAlt
		case "SHIFT":
			mod = winModShift
		default:
			if i != len(parts)-1 || len(part) != 1 || part[0] < 33 || part[0] > 126 {
				return 0
			}
			key = uintptr(part[0])
			if !(key >= 'A' && key <= 'Z' || key >= '0' && key <= '9') {
				// Map punctuation according to the current keyboard layout.
				v, _, _ := procVkKeyScanW.Call(key)
				if uint16(v) == 0xffff || v&0xff00 != 0 {
					return 0
				}
				key = v & 0xff
			}
		}
		if mod&mods != 0 {
			return 0
		}
		mods |= mod
	}
	if key == 0 || mods&(winModAlt|winModCtrl) == 0 {
		return 0
	}
	return key<<16 | mods
}

func (k *winScreenshotKeys) replace(s *screenshotKeys, with bool, key uintptr) error {
	if key == 0 {
		return errScreenshotKeyInvalid
	}
	i := 0
	if !with {
		i = 1
	}
	if k.slots[1-i].key == key {
		return errScreenshotKeyBusy
	}
	old := k.slots[i]
	if old.key == key && old.session == s {
		return nil
	}
	// Register under the spare ID before releasing the previous chord.
	// Windows permits multiple bindings with the same window/ID pair.
	id := uintptr(0x5740 + i*2)
	if id == old.id {
		id++
	}
	if !k.register(id, key) {
		return errScreenshotKeyBusy
	}
	k.slots[i] = winScreenshotBinding{session: s, id: id, key: key}
	if old.id != 0 {
		k.unregister(old.id)
	}
	return nil
}

func (k *winScreenshotKeys) release() {
	for i, b := range k.slots {
		if b.id != 0 {
			k.unregister(b.id)
			k.slots[i] = winScreenshotBinding{}
		}
	}
}

func (k *winScreenshotKeys) press(id, key uintptr) {
	for i, b := range k.slots {
		if b.session != nil && b.id == id && b.key == key&^winModNoRepeat {
			opener := b.session.opener.Load()
			runOnSDLThread(func() { b.session.capture(opener, i == 0) })
			return
		}
	}
}
