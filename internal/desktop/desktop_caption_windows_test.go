package desktop

import "testing"

func TestWindowsTrayCloseRestoresMaximizedMainOnly(t *testing.T) {
	pc := captionFixture(t)
	main := win
	oldDesktop := desktopOS
	t.Cleanup(func() { desktopOS = oldDesktop })
	m := newDesktopManager()
	desktopOS = m
	m.trayActive = true
	m.prefs.CloseToTray = true
	// No native calls on the synthetic SDL handles.
	api.SetWindowTitle = nil
	var ops string
	record := func(w uintptr, op string) {
		if w != main {
			t.Fatalf("%s targeted %#x instead of main %#x", op, w, main)
		}
		ops += op
	}
	api.RestoreWindow = func(w uintptr) { record(w, "restore ") }
	api.HideWindow = func(w uintptr) { record(w, "hide ") }
	api.MinimizeWindow = func(w uintptr) { record(w, "minimize ") }
	for _, tc := range []struct {
		name  string
		flags uint32
		want  string
	}{
		{"maximized", sdlWindowFlagMaximized, "restore hide "},
		{"normal", 0, "hide "},
		{"already minimized", sdlWindowFlagMinimized | sdlWindowFlagMaximized, "hide "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api.GetWindowFlags = func(w uintptr) uint32 {
				if w != main {
					t.Fatalf("tray inspected another window %#x", w)
				}
				return tc.flags
			}
			m.hiddenToTray = false
			ops = ""
			windowMaximized = true // The event cache can lag behind native flags.
			if m.handleCloseRequest() || !m.hiddenToTray || ops != tc.want {
				t.Fatalf("close: hidden=%v calls=%q, want %q", m.hiddenToTray, ops, tc.want)
			}
			if tc.flags == sdlWindowFlagMaximized && windowMaximized {
				t.Fatal("caption still shows the maximized state after unmaximize")
			}
			if pc.sub.hidden || pc.sub.minimized || pc.sub.closing {
				t.Fatal("main close affected the popout")
			}
		})
	}
	ops = ""
	m.hiddenToTray = false
	windowMaximized = true
	l := computeShellLayout(W, H, infoOpen)
	captionEvent(t, captionMouse(mainWinID, 0x401, l.MinBtn.cx(), l.MinBtn.bottom()-1, dpiScale, 1))
	if ops != "minimize " || m.hiddenToTray || !windowMaximized {
		t.Fatalf("minimize should retain maximize state and taskbar entry: %q", ops)
	}
	ops = ""
	m.prefs.CloseToTray = false
	if !m.handleCloseRequest() || ops != "" {
		t.Fatalf("explicit quit performed tray operations %q", ops)
	}
}
