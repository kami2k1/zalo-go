package desktop

import (
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	zalo "github.com/kami2k1/zalo-api"

	"zalo-go/internal/storage"
)

func TestSettingsStorageIconReadsFreeVolumeSpace(t *testing.T) {
	const gb = 1 << 30
	for _, test := range []struct {
		total, free uint64
		level       volumeWarningLevel
	}{
		{0, 0, storageNormal}, {gb, gb + 1, storageNormal}, {50 * gb, 50 * gb, storageNormal},
		{50 * gb, 5 * gb / 2, storageNormal}, {50 * gb, 5*gb/2 - 1, storageAlmostFull},
		{50 * gb, gb / 2, storageAlmostFull}, {50 * gb, gb/2 - 1, storageFull},
		{100 * gb, 5 * gb, storageNormal}, {100 * gb, 99*gb/20 + 1, storageNormal},
		{100 * gb, 99 * gb / 20, storageAlmostFull}, {500 * gb, gb, storageAlmostFull},
		{500 * gb, gb - 1, storageFull}, {500 * gb, 0, storageFull},
	} {
		bd := LocalStorageBreakdown{TotalDiskBytes: 800 * gb, volumeBytes: test.total, freeBytes: test.free}
		if got := bd.diskWarning(); got != test.level {
			t.Errorf("total=%d free=%d got %d want %d", test.total, test.free, got, test.level)
		}
	}
	if runtime.GOOS == "windows" || runtime.GOOS == "linux" {
		dir := t.TempDir()
		total, free := storage.VolumeSpace(dir)
		if total == 0 || free > total {
			t.Fatalf("failed to read the test directory volume %d/%d", free, total)
		}
		if size, _ := storage.VolumeSpace(filepath.Join(dir, "not-present")); size != 0 {
			t.Fatal("unknown volume reported")
		}
	}
}

func TestSettingsRailRespectsSyncGatesAndShortWindows(t *testing.T) {
	restore := saveSyncP2UIState()
	defer restore()
	resetSettingsProfP5TestState(t)
	settingsUI.autoStartLoad = true
	settingsUI.prefsLoaded = true
	local = nil
	setPolicy := func(p zalo.PhoneSyncConfig) {
		c := newSyncP2ConfiguredClient(t, "101", "999", &p, func(*http.Request) (*http.Response, error) { t.Error("unexpected HTTP"); return nil, nil })
		online = &network{ctx: t.Context(), c: c}
	}
	menuHasSync := func() bool {
		for _, item := range buildSettingsDataSubmenu() {
			if item.entry.label == "Đồng bộ và sao lưu" {
				return true
			}
		}
		return false
	}
	noSync := zalo.PhoneSyncConfig{LegacyEnabledSet: true, V2EnabledSet: true}
	manual := zalo.PhoneSyncConfig{V2EnabledSet: true, V2Enabled: true, V2SettingEnabled: true}
	for _, tc := range []struct {
		p    zalo.PhoneSyncConfig
		show bool
	}{
		{noSync, false}, {zalo.PhoneSyncConfig{LegacyEnabledSet: true, LegacyEnabled: true, LegacyOffFeature: true}, false},
		{zalo.PhoneSyncConfig{V2EnabledSet: true, V2Enabled: true, V2SettingEnabled: false}, false},
		{zalo.PhoneSyncConfig{}, true}, {manual, true}, {zalo.PhoneSyncConfig{LegacyEnabledSet: true, LegacyEnabled: true}, true},
	} {
		setPolicy(tc.p)
		openSettingsModal(settingsTabSync)
		if menuHasSync() != tc.show || (settingsUI.tab == settingsTabSync) != tc.show {
			t.Fatalf("unexpected sync visibility %+v", tc)
		}
	}
	if os.Getenv("TEST_GPU") != "1" {
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	initSDL(true)
	defer shutdown()
	find := func(id string) rect {
		for _, hit := range settingsUI.hits {
			if hit.id == id {
				return hit.r
			}
		}
		return rect{}
	}
	W, H = 960, 720
	setPolicy(manual)
	openSettingsModal(settingsTabSync)
	drawSettingsModal()
	if find("nav:3").W == 0 {
		t.Fatal("enabled tab missing")
	}
	setPolicy(noSync)
	drawSettingsModal()
	if find("nav:3").W != 0 || find("sync:phone2pc").W != 0 || settingsUI.tab == settingsTabSync {
		t.Fatal("retained disabled sync action")
	}
	if find("nav:4").Y-find("nav:2").Y != pcSettingItemH+4 {
		t.Fatal("disabled tab left a hole")
	}
	for _, w := range []int{490, 820} {
		W, H = w, 380
		openSettingsModal(settingsTabGeneral)
		drawSettingsModal()
		if find("nav:9").W != 0 {
			t.Fatal("clipped utility tab is still interactive")
		}
		x, y, _, h, _ := settingsModalBounds()
		settingsModalWheel(x+50, y+100, -12)
		drawSettingsModal()
		r := find("nav:9")
		if r.W == 0 || int(r.Y+r.H) > y+h || settingsUI.scroll != 0 {
			t.Fatalf("nav scroll failed at %d %+v", w, r)
		}
		settingsModalClick(int(r.X)+8, int(r.Y)+8)
		if settingsUI.tab != settingsTabUtilities {
			t.Fatal("wrong tab after filtering and scrolling")
		}
	}
}
