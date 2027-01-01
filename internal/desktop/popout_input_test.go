package desktop

import (
	"encoding/binary"
	"testing"
)

func TestPopoutInactiveInput(t *testing.T) {
	for _, tc := range []struct {
		name string
		kind byte
	}{
		{"minimized", sdlWindowEventMinimized},
		{"hidden", sdlWindowEventHidden},
		{"unfocused", sdlWindowEventFocusLost},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pc := captionFixture(t)
			sub := pc.sub
			draft, focus = "main", "draft"
			event := makeMultiWinEvent(0x200, sub.windowID)
			event[12] = tc.kind
			captionEvent(t, event)
			// An IME commit or a repeated shortcut can still be in the SDL
			// queue when Windows transfers keyboard focus to another window.
			text := makeMultiWinEvent(0x303, sub.windowID)
			copy(text[12:44], "x")
			captionEvent(t, text)
			if pc.comp.draft != "" {
				t.Errorf("inactive editor changed to %q", pc.comp.draft)
			}
			key := makeMultiWinEvent(0x300, sub.windowID)
			binary.LittleEndian.PutUint32(key[20:24], 'w')
			key[24] = 0x40
			captionEvent(t, key)
			if sub.closing {
				t.Fatal("stale Ctrl+W closed inactive chat")
			}
			if tc.kind != sdlWindowEventFocusLost {
				captionEvent(t, captionMouse(sub.windowID, 0x401, sub.w-15, titleH/2, sub.dpiScale, 1))
				if sub.closing {
					t.Fatal("stale caption click closed invisible chat")
				}
			}
			event[12] = sdlWindowEventFocusGained
			captionEvent(t, event)
			captionEvent(t, text)
			if pc.comp.draft != "x" || draft != "main" || selected != 0 {
				t.Fatalf("wrong draft after focus return: child=%q main=%q slot=%d", pc.comp.draft, draft, selected)
			}
		})
	}
}

func TestPopoutRaiseBeforeMinimizeEvent(t *testing.T) {
	pc := captionFixture(t)
	sub := pc.sub
	t.Setenv("TEST_GPU", "")
	subWindowHiddenForTest = false
	// The OS already minimized the window from the taskbar. Its event is
	// still in SDL's queue when the user asks to show the same chat.
	nativeFlags := uint32(sdlWindowFlagMinimized)
	var calls string
	target := func(w uintptr) {
		t.Helper()
		if w != sub.win {
			t.Fatalf("touched wrong window %#x", w)
		}
	}
	api.GetWindowFlags = func(w uintptr) uint32 { target(w); return nativeFlags }
	api.RestoreWindow = func(w uintptr) { target(w); calls += "restore "; nativeFlags = 0 }
	api.ShowWindow = func(w uintptr) { target(w); calls += "show " }
	api.RaiseWindow = func(w uintptr) { target(w); calls += "raise " }
	if got := openPopoutChat(pc.threadID); got != pc || len(popoutChats) != 1 {
		t.Fatal("opening existing conversation made a second window")
	}
	if calls != "restore show raise " || nativeFlags != 0 {
		t.Fatalf("native window remained minimized, calls=%q", calls)
	}
	calls = ""
	nativeFlags = sdlWindowFlagMaximized
	openPopoutChat(pc.threadID)
	if calls != "show raise " {
		t.Fatalf("raising a maximized window changed its size, calls=%q", calls)
	}
}

func TestPopoutVisibleActivationClick(t *testing.T) {
	pc := captionFixture(t)
	sub := pc.sub
	event := makeMultiWinEvent(0x200, sub.windowID)
	event[12] = sdlWindowEventFocusLost
	captionEvent(t, event)
	pc.comp.focus = ""
	captionEvent(t, captionMouse(sub.windowID, 0x401, 28, sub.h-24, sub.dpiScale, 1))
	captionEvent(t, captionMouse(sub.windowID, 0x402, 28, sub.h-24, sub.dpiScale, 1))
	if pc.comp.focus != "draft" || sub.focused {
		t.Fatal("first click must reach visible child without synthesizing keyboard focus")
	}
}

func TestPopoutIMEEndsAfterFocusLoss(t *testing.T) {
	pc := captionFixture(t)
	wid := pc.sub.windowID
	edit := makeMultiWinEvent(0x302, wid)
	copy(edit[12:44], "cha")
	captionEvent(t, edit)
	if !pc.comp.editor.composing() {
		t.Fatal("missing active composition")
	}
	blur := makeMultiWinEvent(0x200, wid)
	blur[12] = sdlWindowEventFocusLost
	captionEvent(t, blur)
	// An empty IME edit ends the previous composition, even after focus left.
	captionEvent(t, makeMultiWinEvent(0x302, wid))
	if pc.comp.editor.composing() {
		t.Fatal("old preedit left active after focus loss")
	}
	captionEvent(t, edit)
	if pc.comp.editor.composing() {
		t.Fatal("new preedit started in background")
	}
}
