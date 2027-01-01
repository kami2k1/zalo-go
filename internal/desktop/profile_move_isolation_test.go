package desktop

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func makeProfileTestLink(t *testing.T, target, alias string) {
	t.Helper()
	if runtime.GOOS != "windows" {
		if err := os.Symlink(target, alias); err != nil {
			t.Fatal(err)
		}
		return
	}
	// Directory junctions work on Windows without symlink privileges.
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
		`$ErrorActionPreference='Stop'; New-Item -ItemType Junction -Path $env:TEST_PROFILE_LINK -Target $env:TEST_PROFILE_TARGET | Out-Null`)
	cmd.Env = append(os.Environ(), "TEST_PROFILE_LINK="+alias, "TEST_PROFILE_TARGET="+target)
	if msg, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("junction fixture: %v %s", err, msg)
	}
}

func profileMoveMarker(t *testing.T) string {
	t.Helper()
	src, err := appDir()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(src, "profile-marker"), []byte("work only"), 0600); err != nil {
		t.Fatal(err)
	}
	return src
}

func checkProfileMarker(t *testing.T, dir string) {
	t.Helper()
	if got, err := os.ReadFile(filepath.Join(dir, "profile-marker")); err != nil || string(got) != "work only" {
		t.Fatalf("profile marker missing or changed, err=%v", err)
	}
}

func TestProfileMoveReservesImplicitDirectories(t *testing.T) {
	for _, mode := range []string{"other", "nested", "default", "alias", "linked-home"} {
		t.Run(mode, func(t *testing.T) {
			root := profileMoveFixture(t)
			launchProfile = "work"
			src := profileMoveMarker(t)
			base := filepath.Join(root, "ZaloGo")
			target := filepath.Join(base, "profiles", "personal")
			switch mode {
			case "nested":
				target = filepath.Join(target, "attachments")
			case "default":
				target = filepath.Join(base, "my-new-folder")
			case "alias":
				alias := filepath.Join(root, "shared-alias")
				makeProfileTestLink(t, filepath.Join(base, "profiles"), alias)
				target = filepath.Join(alias, "personal")
			case "linked-home":
				external := filepath.Join(root, "external-personal")
				if err := os.Mkdir(external, 0700); err != nil {
					t.Fatal(err)
				}
				makeProfileTestLink(t, external, target)
				target = filepath.Join(external, "archive")
			}
			if err := saveProfileDataDir(target); err == nil {
				if mode == "other" {
					profileMigrationAllowed = true
					work, err := appDir()
					if err != nil {
						t.Fatal(err)
					}
					launchProfile = "personal"
					personal, err := appDir()
					if err == nil && profileNameEqual(work, personal) {
						t.Fatal("personal opened work's archive")
					}
				}
				t.Fatal("accepted destination inside another implicit profile")
			}
			if r, err := readProfileRegistry(); err != nil || len(r.Profiles) != 0 {
				t.Fatalf("invalid target changed the registry: %v", err)
			}
			checkProfileMarker(t, src)
			if err := saveProfileDataDir(filepath.Join(root, "separate", "work")); err != nil {
				t.Fatalf("independent target rejected: %v", err)
			}
		})
	}
}

func TestProfileMoveAllowsOwnImplicitHome(t *testing.T) {
	root := profileMoveFixture(t)
	launchProfile = "work"
	src := filepath.Join(root, "old-work")
	if err := writeProfileRegistry(profileDataRegistry{Profiles: map[string]profileDataEntry{"work": {DataDir: src}}}); err != nil {
		t.Fatal(err)
	}
	profileMoveMarker(t)
	target := filepath.Join(root, "ZaloGo", "profiles", "work")
	if err := saveProfileDataDir(target); err != nil {
		t.Fatal(err)
	}
	profileMigrationAllowed = true
	if got, err := appDir(); err != nil || got != target {
		t.Fatalf("own implicit home rejected: got %s, err=%v", got, err)
	}
	checkProfileMarker(t, target)
}

func TestProfileMoveLegacyCollisionPreservesBothProfiles(t *testing.T) {
	for _, pending := range []bool{true, false} {
		name := "completed"
		if pending {
			name = "pending"
		}
		t.Run(name, func(t *testing.T) {
			root := profileMoveFixture(t)
			launchProfile = "work"
			src := profileMoveMarker(t)
			target := filepath.Join(root, "ZaloGo", "profiles", "personal")
			entry := profileDataEntry{DataDir: target}
			if pending {
				entry.MigrateFrom = src
			} else {
				if err := os.MkdirAll(target, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(target, "profile-marker"), []byte("work only"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err := writeProfileRegistry(profileDataRegistry{Profiles: map[string]profileDataEntry{"work": entry}}); err != nil {
				t.Fatal(err)
			}
			profileMigrationAllowed = true
			got, err := appDir()
			if pending {
				if err != nil || got != src || profileMigrationWarning == nil {
					t.Fatalf("unsafe pending migration was applied, source retained=%t warning=%v err=%v", got == src, profileMigrationWarning, err)
				}
				if _, err := os.Stat(target); !os.IsNotExist(err) {
					t.Fatal("pending collision touched target")
				}
			} else {
				if err != nil || got != target {
					t.Fatalf("lost access to registered profile: %v", err)
				}
				launchProfile = "personal"
				if other, err := appDir(); err == nil && profileNameEqual(other, target) {
					t.Fatal("implicit profile opened the existing work data")
				}
				// Both the lock path and the config-only path must produce
				// safe instructions before the client or SDL starts.
				_, lockErr := profileInstanceSuffixes()
				_, cfgErr := clientConfig(true)
				for _, problem := range []error{lockErr, cfgErr} {
					message := profileStartupMessage(problem, false)
					if problem == nil || !strings.Contains(message, "--data-dir") || strings.Contains(message, root) {
						t.Fatalf("missing safe startup instructions: %q", message)
					}
				}
				checkProfileMarker(t, target)
			}
			checkProfileMarker(t, src)
			r, err := readProfileRegistry()
			if err != nil || r.Profiles["work"] != entry {
				t.Fatalf("mutated old registry: %+v %v", r, err)
			}
		})
	}
}

func TestProfileMovePendingCollisionOnlyLocksSource(t *testing.T) {
	root := profileMoveFixture(t)
	launchProfile = "work"
	src := profileMoveMarker(t)
	dst := filepath.Join(root, "ZaloGo", "profiles", "personal")
	entry := profileDataEntry{DataDir: dst, MigrateFrom: src}
	if err := writeProfileRegistry(profileDataRegistry{Profiles: map[string]profileDataEntry{"work": entry}}); err != nil {
		t.Fatal(err)
	}
	launchProfile = "personal"
	personal, ok, err := acquireSingleInstance("FOCUS", nil)
	defer personal.Close()
	if err != nil || !ok || len(personal) != 1 {
		t.Fatalf("personal could not lock its own folder: %v", err)
	}
	launchProfile = "work"
	profileMigrationAllowed = true
	work, ok, err := acquireSingleInstance("FOCUS", nil)
	defer work.Close()
	if err != nil || !ok || len(work) != 1 || profileMigrationAllowed || profileMigrationWarning == nil {
		t.Fatalf("work didn't keep only its source lock: primary=%t locks=%d warning=%v err=%v", ok, len(work), profileMigrationWarning, err)
	}
	if got, err := appDir(); err != nil || got != src {
		t.Fatalf("work could not open its own source: got=%q, err=%v", got, err)
	}
	if message := profileStartupMessage(profileMigrationWarning, true); !strings.Contains(message, "Cài đặt") || strings.Contains(message, root) {
		t.Fatalf("unusable or unsafe correction instructions: %q", message)
	}
	checkProfileMarker(t, src)
	if err := saveProfileDataDir(filepath.Join(root, "corrected")); err != nil {
		t.Fatalf("could not correct the pending destination: %v", err)
	}
}

func TestProfileMoveStartupMessagesHidePrivatePaths(t *testing.T) {
	for _, reason := range []error{os.ErrPermission, errProfileDirConflict, errProfileDirLink, errProfileDirNotEmpty, errProfileDirSpace} {
		err := &os.PathError{Op: "open", Path: "private-folder/private-name", Err: reason}
		for _, usingSource := range []bool{true, false} {
			msg := profileStartupMessage(err, usingSource)
			if msg == "" || strings.Contains(msg, "private-") {
				t.Fatalf("unsafe startup message: %q", msg)
			}
			if usingSource != strings.Contains(msg, "vẫn dùng thư mục cũ") {
				t.Fatalf("wrong fallback state: %q", msg)
			}
		}
	}
}

func TestProfileMoveAliasSharesSourceLock(t *testing.T) {
	root := profileMoveFixture(t)
	launchProfile = "work"
	src := profileMoveMarker(t)
	link := filepath.Join(root, "alias")
	makeProfileTestLink(t, src, link)
	work, ok, err := acquireSingleInstance("FOCUS", nil)
	defer work.Close()
	if err != nil || !ok {
		t.Fatalf("source lock: %v", err)
	}
	launchDataDir = link
	alias, ok, err := acquireSingleInstance("FOCUS", nil)
	defer alias.Close()
	if err != nil || ok {
		t.Fatalf("alias opened a second instance: primary=%t err=%v", ok, err)
	}
}

func TestProfileMovePreservesFilesAddedAfterSave(t *testing.T) {
	root := profileMoveFixture(t)
	launchProfile = "work"
	src := profileMoveMarker(t)
	dst := filepath.Join(root, "new")
	if err := os.Mkdir(dst, 0700); err != nil {
		t.Fatal(err)
	}
	if err := saveProfileDataDir(dst); err != nil {
		t.Fatal(err)
	}
	userFile := filepath.Join(dst, "keep-me")
	if err := os.WriteFile(userFile, []byte("unrelated"), 0600); err != nil {
		t.Fatal(err)
	}
	profileMigrationAllowed = true
	if dir, err := appDir(); err != nil || dir != src || profileMigrationWarning == nil {
		t.Fatalf("failed to retain original source: %v", err)
	}
	if b, err := os.ReadFile(userFile); err != nil || string(b) != "unrelated" {
		t.Fatalf("changed user's file: %v", err)
	}
	checkProfileMarker(t, src)
}

func TestProfileMoveRegistryFailureLeavesEmptyTargetForRetry(t *testing.T) {
	root := profileMoveFixture(t)
	launchProfile = "work"
	src := profileMoveMarker(t)
	dst := filepath.Join(root, "other-drive", "data")
	if err := os.MkdirAll(dst, 0700); err != nil {
		t.Fatal(err)
	}
	if err := saveProfileDataDir(dst); err != nil {
		t.Fatal(err)
	}
	// Simulate failure to open the registry for an update. The target must
	// remain untouched, even if staging on another volume already succeeded.
	lock := filepath.Join(root, "ZaloGo", profileDataRegistryName+".lock")
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(lock, 0700); err != nil {
		t.Fatal(err)
	}
	profileMigrationAllowed = true
	if dir, err := appDir(); err != nil || dir != src || profileMigrationWarning == nil {
		t.Fatalf("failed registry write did not retain source: %v", err)
	}
	checkProfileMarker(t, src)
	if entries, err := os.ReadDir(dst); err != nil || len(entries) != 0 {
		t.Fatalf("orphaned migration blocks retry: %d files, err=%v", len(entries), err)
	}
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	profileMigrationWarning = nil
	if dir, err := appDir(); err != nil || dir != dst || profileMigrationWarning != nil {
		t.Fatalf("retry failed: %v, %v", err, profileMigrationWarning)
	}
	checkProfileMarker(t, src)
	checkProfileMarker(t, dst)
}

func TestProfileMoveDoesNotReplaceRootLink(t *testing.T) {
	for _, mode := range []string{"source", "destination", "changed-before-restart"} {
		t.Run(mode, func(t *testing.T) {
			root := profileMoveFixture(t)
			launchProfile = "work"
			real := filepath.Join(root, "actual")
			if err := os.MkdirAll(real, 0700); err != nil {
				t.Fatal(err)
			}
			alias := filepath.Join(root, "alias")
			makeLink := func() {
				makeProfileTestLink(t, real, alias)
			}
			dst := alias
			if mode != "changed-before-restart" {
				makeLink()
			}
			if mode == "source" {
				if err := writeProfileRegistry(profileDataRegistry{Profiles: map[string]profileDataEntry{"work": {DataDir: alias}}}); err != nil {
					t.Fatal(err)
				}
				dst = filepath.Join(root, "destination")
			}
			src := profileMoveMarker(t)
			err := saveProfileDataDir(dst)
			if mode == "changed-before-restart" {
				if err != nil {
					t.Fatal(err)
				}
				makeLink()
			}
			if err == nil {
				profileMigrationAllowed = true
				if got, e := appDir(); e != nil || got != src || profileMigrationWarning == nil {
					t.Errorf("linked root changed active dir, retained=%t warning=%v err=%v", got == src, profileMigrationWarning, e)
				}
			} else if !strings.Contains(err.Error(), "liên kết") {
				t.Errorf("unexpected error: %v", err)
			}
			if st, e := os.Lstat(alias); e != nil || st.Mode()&(os.ModeSymlink|os.ModeIrregular) == 0 {
				t.Errorf("replaced user's directory link: %v", e)
			}
			checkProfileMarker(t, src)
			if mode == "source" {
				if _, e := os.Stat(dst); !os.IsNotExist(e) {
					t.Fatal("source symlink produced a false empty copy")
				}
			}
		})
	}
}
