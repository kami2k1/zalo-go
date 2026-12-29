package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"testing"
)

func profileMoveFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	t.Setenv("LOCALAPPDATA", root)
	t.Setenv("XDG_CONFIG_HOME", root)
	oldProfile, oldDir := launchProfile, launchDataDir
	oldAllowed, oldMin := profileMigrationAllowed, minimumDataFreeBytes
	oldWarning := profileMigrationWarning
	t.Cleanup(func() {
		launchProfile, launchDataDir = oldProfile, oldDir
		profileMigrationAllowed, minimumDataFreeBytes = oldAllowed, oldMin
		profileMigrationWarning = oldWarning
	})
	launchProfile, launchDataDir = "", ""
	profileMigrationAllowed, minimumDataFreeBytes = false, 1
	profileMigrationWarning = nil
	return root
}

func TestProfileSpaceReserve(t *testing.T) {
	profileMoveFixture(t)
	const gib = 1 << 30
	minimumDataFreeBytes = gib
	for _, tc := range []struct {
		free, size uint64
		want       bool
	}{{0, 0, false}, {gib - 1, 0, false}, {gib, 0, true}, {gib, 1, false}, {gib + 8, 8, true}, {gib + 8, 9, false}, {gib + 8, ^uint64(0), false}} {
		if got := profileMoveFits(tc.free, tc.size); got != tc.want {
			t.Errorf("free=%d, size=%d: got %v", tc.free, tc.size, got)
		}
	}
}

func TestProfileFolderPickerDoesNotMoveBeforeSave(t *testing.T) {
	testSocialState(t)
	root := profileMoveFixture(t)
	src, err := appDir()
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "Dữ liệu mới")
	var choice string
	openProfileDataLocationPicker(func() (string, error) { return choice, nil })
	d := sheet
	if d == nil || len(d.rows) < 2 || d.rows[0].pick == nil || d.input != src {
		t.Fatal("folder picker not available")
	}
	d.rows[0].pick()
	if d.input != src {
		t.Fatal("cancel replaced the current directory")
	}
	choice = target
	d.rows[0].pick()
	if d.input != choice || d.entryEditor().text != choice {
		t.Fatal("picked folder not shown in editor")
	}
	if r, err := readProfileRegistry(); err != nil || len(r.Profiles) != 0 {
		t.Fatal("the picker saved a move before confirmation")
	}
	d.accept(d.input)
	if d.status != "" || d.accept != nil || d.ok != "Đóng" {
		t.Fatal("missing saved state")
	}
	path, p, err := configuredProfileDir()
	if err != nil || path != target || p.MigrateFrom != src {
		t.Fatal("no pending move")
	}
	if path, err := appDir(); err != nil || path != src {
		t.Fatal("changed profiles without restart")
	}
}

func TestProfileMoveRejectsNestedTargetByAlias(t *testing.T) {
	root := profileMoveFixture(t)
	src, err := appDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := validateProfileMoveTarget(src, filepath.Join(src, "inside")); err == nil {
		t.Fatal("accepted nested path")
	}
	link := filepath.Join(root, "linked")
	if err := os.Symlink(src, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skip("test process cannot create directory symlinks")
		}
		t.Fatal(err)
	}
	if err := saveProfileDataDir(filepath.Join(link, "inside")); err == nil {
		t.Fatal("accepted aliased path into source")
	}
}

func TestProfileDistinctInstancesAndAliases(t *testing.T) {
	root := profileMoveFixture(t)
	launchDataDir = filepath.Join(root, "one")
	first, ok, err := acquireSingleInstance("FOCUS", nil)
	if err != nil || !ok {
		t.Fatalf("first profile: %v", err)
	}
	defer first.Close()
	launchDataDir = filepath.Join(root, "two")
	second, ok, err := acquireSingleInstance("FOCUS", nil)
	if err != nil || !ok {
		t.Fatalf("independent profile: %v", err)
	}
	defer second.Close()
	launchProfile = "other"
	launchDataDir = filepath.Join(root, "one")
	duplicate, ok, err := acquireSingleInstance("FOCUS", nil)
	defer duplicate.Close()
	if err != nil || ok {
		t.Fatalf("same directory with a different profile got a second lock: %v", err)
	}
}

func TestProfileInstanceNamesFollowDataDir(t *testing.T) {
	root := profileMoveFixture(t)
	names := func() []string {
		t.Helper()
		got, err := profileInstanceSuffixes()
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := names(); !slices.Equal(got, []string{""}) {
		t.Fatalf("default IPC changed: %q", got)
	}
	launchProfile = "work"
	work := names()
	if len(work) != 1 || work[0] == "" {
		t.Fatalf("work IPC: %q", work)
	}
	launchProfile = "personal"
	if slices.Equal(names(), work) {
		t.Fatal("distinct profile directories share a lock")
	}
	launchDataDir = filepath.Join(root, "ZaloGo", "profiles", "work")
	if !slices.Equal(names(), work) {
		t.Fatal("explicit path bypassed the existing profile lock")
	}
	if runtime.GOOS == "windows" {
		launchDataDir = filepath.Join(root, "ZaloGo", "profiles", "WORK")
		if !slices.Equal(names(), work) {
			t.Fatal("case alias bypassed the profile lock")
		}
	}
	launchProfile, launchDataDir = "work", ""
	target := filepath.Join(root, "new", "location")
	if err := saveProfileDataDir(target); err != nil {
		t.Fatal(err)
	}
	pending := names()
	if len(pending) != 2 || pending[0] != work[0] {
		t.Fatalf("lost lock during pending migration: %q", pending)
	}
	launchDataDir = target
	if !slices.Equal(names(), pending[1:]) {
		t.Fatal("pending target was not protected")
	}
	launchDataDir = ""
	profileMigrationAllowed = true
	if _, err := appDir(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(names(), pending[1:]) {
		t.Fatal("profile lock changed after migration")
	}
}

func TestProfileWindowsAliases(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows path rules")
	}
	root := profileMoveFixture(t)
	for _, name := range []string{"nul", "CON.txt", "Work.", ".."} {
		if _, err := parseLaunchArgs([]string{"--profile", name}); err == nil {
			t.Errorf("accepted %q", name)
		}
	}
	launchProfile = "Work"
	target := filepath.Join(root, "moved")
	if err := saveProfileDataDir(target); err != nil {
		t.Fatal(err)
	}
	launchProfile = "work"
	profileMigrationAllowed = true
	if got, err := appDir(); err != nil || got != target {
		t.Fatalf("case alias lost registry entry: %q, %v", got, err)
	}
}

func TestProfileMoveDefaultExcludesOtherProfiles(t *testing.T) {
	root := profileMoveFixture(t)
	launchProfile = "work"
	named, err := appDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(named, "named.txt"), []byte("other"), 0600); err != nil {
		t.Fatal(err)
	}
	launchProfile = ""
	current, err := appDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(current, "marker.txt"), []byte("mine"), 0600); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(root, "moved")
	if err := saveProfileDataDir(dst); err != nil {
		t.Fatal(err)
	}
	profileMigrationAllowed = true
	if got, err := appDir(); err != nil || got != dst {
		t.Fatalf("moved to %q: %v", got, err)
	}
	if got, err := os.ReadFile(filepath.Join(dst, "marker.txt")); err != nil || string(got) != "mine" {
		t.Fatalf("missing marker: %q, %v", got, err)
	}
	for _, name := range []string{"profiles", profileDataRegistryName, profileDataRegistryName + ".lock"} {
		if _, err := os.Stat(filepath.Join(dst, name)); !os.IsNotExist(err) {
			t.Errorf("copied shared %q: %v", name, err)
		}
	}
	launchProfile = "work"
	if got, err := appDir(); err != nil || got != named {
		t.Fatalf("other profile now at %q: %v", got, err)
	}
	if got, err := os.ReadFile(filepath.Join(named, "named.txt")); err != nil || string(got) != "other" {
		t.Fatalf("other profile changed: %q, %v", got, err)
	}
}

func TestProfileMoveChecksNearestExistingParent(t *testing.T) {
	root := profileMoveFixture(t)
	minimumDataFreeBytes = ^uint64(0)
	if err := saveProfileDataDir(filepath.Join(root, "nested", "missing", "data")); err == nil {
		t.Fatal("nonexistent parent bypassed the free space check")
	}
	r, err := readProfileRegistry()
	if err != nil || len(r.Profiles) != 0 {
		t.Fatalf("invalid move persisted: %+v, %v", r, err)
	}
}

func TestProfileMoveChecksSpaceAgainAtRestart(t *testing.T) {
	root := profileMoveFixture(t)
	src, err := appDir()
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(root, "moved")
	if err := saveProfileDataDir(dst); err != nil {
		t.Fatal(err)
	}
	minimumDataFreeBytes = ^uint64(0)
	profileMigrationAllowed = true
	if got, err := appDir(); err != nil || got != src || profileMigrationWarning == nil {
		t.Fatalf("expected source and warning on a full disk, got %q, %v, warning %v", got, err, profileMigrationWarning)
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatalf("created destination on a full disk: %v", err)
	}
	if _, err := os.Stat(src); err != nil {
		t.Fatalf("lost source: %v", err)
	}
	minimumDataFreeBytes = 1
	profileMigrationWarning = nil
	if got, err := appDir(); err != nil || got != dst {
		t.Fatalf("retry failed: %q, %v", got, err)
	}
}

func TestProfileMoveDoesNotScheduleIgnoredOverride(t *testing.T) {
	root := profileMoveFixture(t)
	launchDataDir = filepath.Join(root, "explicit")
	if err := saveProfileDataDir(filepath.Join(root, "moved")); err == nil {
		t.Fatal("Settings reported success despite --data-dir overriding all saved moves")
	}
	r, err := readProfileRegistry()
	if err != nil || len(r.Profiles) != 0 {
		t.Fatalf("override changed saved profile: %+v, %v", r, err)
	}
}

func TestProfileConcurrentRegistryUpdates(t *testing.T) {
	root := profileMoveFixture(t)
	const count = 12
	var wg sync.WaitGroup
	for i := range count {
		wg.Go(func() {
			name := fmt.Sprintf("profile-%d", i)
			if err := updateProfileRegistry(func(r profileDataRegistry) error {
				r.Profiles[name] = profileDataEntry{DataDir: filepath.Join(root, name)}
				return nil
			}); err != nil {
				t.Errorf("update %d failed: %v", i, err)
			}
		})
	}
	wg.Wait()
	r, err := readProfileRegistry()
	if err != nil || len(r.Profiles) != count {
		t.Fatalf("saved %d of %d profiles: %v", len(r.Profiles), count, err)
	}
}

func TestProfileMoveRejectsOtherPendingDestination(t *testing.T) {
	root := profileMoveFixture(t)
	launchProfile = "work"
	dst := filepath.Join(root, "pending")
	if err := saveProfileDataDir(dst); err != nil {
		t.Fatal(err)
	}
	launchProfile = "personal"
	for _, other := range []string{dst, filepath.Join(dst, "sub")} {
		if err := saveProfileDataDir(other); err == nil {
			t.Fatal("accepted a pending destination of another profile")
		}
	}
	if err := saveProfileDataDir(filepath.Join(root, "separate")); err != nil {
		t.Fatal(err)
	}
}

func TestProfileUnavailableTargetStillLocksSource(t *testing.T) {
	root := profileMoveFixture(t)
	launchProfile = "work"
	old, err := appDir()
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(root, "later-unavailable")
	if err := saveProfileDataDir(dst); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("occupied"), 0600); err != nil {
		t.Fatal(err)
	}
	profileMigrationAllowed = true
	locks, ok, err := acquireSingleInstance("FOCUS", nil)
	defer locks.Close()
	if !ok || err != nil || len(locks) != 1 || profileMigrationAllowed || profileMigrationWarning == nil {
		t.Fatalf("did not fall back to one protected source: primary=%v err=%v", ok, err)
	}
	if got, err := appDir(); err != nil || got != old {
		t.Fatalf("source lost: %q, %v", got, err)
	}
	launchDataDir = old
	again, ok, err := acquireSingleInstance("FOCUS", nil)
	defer again.Close()
	if ok || err != nil {
		t.Fatalf("a second process could claim the source: %v", err)
	}
}

func TestProfileReadOnlyProbeCannotStartMove(t *testing.T) {
	root := profileMoveFixture(t)
	src, err := appDir()
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "later")
	if err := saveProfileDataDir(target); err != nil {
		t.Fatal(err)
	}
	profileMigrationAllowed = true
	cfg, err := readOnlySavedConfig()
	if err != nil || filepath.Dir(cfg.SessionFile) != src {
		t.Fatalf("probe did not use original directory: %v", err)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("probe started a real profile move: %v", err)
	}
}

func TestProfileNamedDefaultDoesNotShareRegistryEntry(t *testing.T) {
	root := profileMoveFixture(t)
	launchProfile = "default"
	named, err := appDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := saveProfileDataDir(filepath.Join(root, "named-moved")); err != nil {
		t.Fatal(err)
	}
	launchProfile = ""
	want, err := defaultAppDir()
	if err != nil {
		t.Fatal(err)
	}
	if got, err := appDir(); err != nil || got != want {
		t.Fatalf("unnamed profile used named profile %q: got %q, %v", named, got, err)
	}
}
