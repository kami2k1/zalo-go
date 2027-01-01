//go:build windows

package desktop

import "testing"

func TestWindowsTrayShellResult(t *testing.T) {
	for _, tc := range []struct {
		name        string
		registered  bool
		add, modify uintptr
		want        bool
		calls       string
	}{
		{"add", false, 1, 0, true, "A"},
		{"refused", false, 0, 0, false, "A"},
		{"update", true, 1, 1, true, "M"},
		{"readd", true, 1, 0, true, "MA"},
		{"lost", true, 0, 0, false, "MA"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls string
			h := &winShellHost{trayHwnd: 100, trayIconNormal: 200, trayCallback: func(trayAction) {}}
			h.trayRegistered.Store(tc.registered)
			h.syncTrayIcon(func(op uintptr, nid *winNotifyIconDataW) bool {
				if nid.hWnd != 100 || nid.hIcon != 200 {
					t.Fatal("incorrect tray icon identity")
				}
				switch op {
				case winNIMAdd:
					calls += "A"
					return tc.add != 0
				case winNIMModify:
					calls += "M"
					return tc.modify != 0
				default:
					t.Fatal("unexpected shell call")
					return false
				}
			}, false)
			if h.trayRegistered.Load() != tc.want || calls != tc.calls {
				t.Errorf("registered=%v calls=%s", h.trayRegistered.Load(), calls)
			}
		})
	}
}

func TestWindowsTrayExplorerRestart(t *testing.T) {
	h := &winShellHost{trayHwnd: 100, trayIconNormal: 200, trayCallback: func(trayAction) {}}
	b := &winTrayBackend{host: h}
	h.trayRegistered.Store(true)
	var attempts int
	notify := func(op uintptr, _ *winNotifyIconDataW) bool {
		if op != winNIMAdd {
			t.Fatalf("Explorer restart requested %d before re-adding", op)
		}
		attempts++
		return attempts == 2
	}
	h.syncTrayIcon(notify, true)
	if b.Ready() {
		t.Fatal("failed re-registration still reports ready")
	}
	h.syncTrayIcon(notify, true)
	if !b.Ready() {
		t.Fatal("failed registration never recovered")
	}
	h.trayCallback = nil
	h.syncTrayIcon(notify, true)
	if attempts != 2 {
		t.Fatal("tray resurrected after Close")
	}
	h.trayCallback = func(trayAction) {}
	h.trayIconNormal = 0
	h.syncTrayIcon(notify, true)
	if b.Ready() || attempts != 2 {
		t.Fatal("missing HICON must not hide the main window")
	}
}
