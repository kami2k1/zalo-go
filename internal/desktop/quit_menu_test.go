package desktop

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestSettingsGearQuitClosesHostWithoutSigningOutOrRemovingData(t *testing.T) {
	for _, input := range []string{"mouse", "keyboard"} {
		t.Run(input, func(t *testing.T) {
			saveMenusP6BState(t)
			m := resetDesktopTestState(t)
			win := &mockWindowHost{}
			m.window = win
			prefsBefore := m.prefs
			online = nil // no live account, deactivation command, or network transport
			W, H = 1280, 820
			oldSignOut := requestedSignOutMode.Swap(int32(signOutCloseWindow))
			t.Cleanup(func() { requestedSignOutMode.Store(oldSignOut) })

			root := t.TempDir()
			archiveDir := filepath.Join(root, "account")
			if err := os.MkdirAll(archiveDir, 0700); err != nil {
				t.Fatal(err)
			}
			sessionPath := filepath.Join(root, "cookies.json")
			files := map[string][]byte{
				sessionPath:                              []byte(`{"fixture":"saved-session"}`),
				filepath.Join(archiveDir, "history.db"):  []byte("offline history fixture"),
				filepath.Join(archiveDir, "history.key"): []byte("offline key fixture"),
				filepath.Join(root, "preferences.json"):  []byte(`{"closeToTray":true}`),
			}
			for path, content := range files {
				if err := os.WriteFile(path, content, 0600); err != nil {
					t.Fatal(err)
				}
			}

			settingsMenu()
			quitIndex := -1
			for i, item := range menuItems {
				if item.label == "Thoát" {
					quitIndex = i
					break
				}
			}
			if quitIndex < 0 {
				t.Fatal("settings gear did not contain quit action")
			}
			if input == "mouse" {
				y, visible := menuRowY(quitIndex)
				if !visible {
					t.Fatal("quit action is not visible")
				}
				overlayClick(menuX+40, y+10)
			} else {
				activeItem = quitIndex
				menuKeyHandle(13, false, false, false)
			}
			if win.quitCalls != 1 || !m.quitting {
				t.Errorf("gear quit did not request a clean host quit: calls=%d quitting=%v", win.quitCalls, m.quitting)
			}
			if exitRequested || requestedSignOutMode.Load() != int32(signOutCloseWindow) {
				t.Errorf("gear quit requested account sign-out: exit=%v mode=%d", exitRequested, requestedSignOutMode.Load())
			}
			if m.prefs != prefsBefore || !m.handleCloseRequest() {
				t.Error("gear quit changed desktop preferences or was intercepted by close-to-tray")
			}
			mode := consumeSignOutMode(exitRequested)
			if mode != signOutCloseWindow {
				t.Errorf("gear quit selected destructive account cleanup mode %v", mode)
			}
			res := performSignOut(t.Context(), nil, mode, signOutOptions{SessionPath: sessionPath, ArchiveDir: archiveDir})
			if res.Err != nil || res.LocalSessionGone || res.LocalArchiveGone || res.ServerLoggedOut || res.RemovedDataCalled {
				t.Errorf("gear quit performed sign-out cleanup: %+v", res)
			}
			for path, expected := range files {
				actual, err := os.ReadFile(path)
				if err != nil || !bytes.Equal(actual, expected) {
					t.Errorf("gear quit changed local fixture %s: %v", filepath.Base(path), err)
				}
			}
		})
	}
}
