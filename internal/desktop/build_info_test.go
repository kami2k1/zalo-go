package desktop

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/kami2k1/zalo-api/model"
)

func TestVersionDoesNotNeedAccountOrSDL(t *testing.T) {
	for _, a := range [][]string{{"version"}, {"--version"}} {
		if !versionRequested(a) {
			t.Fatal(a)
		}
	}
	for _, a := range [][]string{nil, {"login"}, {"sample"}, {"--private"}} {
		if versionRequested(a) {
			t.Fatal(a)
		}
	}
}

func TestBuildInfoMetadataAndCommit(t *testing.T) {
	oldBuild, oldCommit := buildID, buildCommit
	t.Cleanup(func() { buildID, buildCommit = oldBuild, oldCommit })

	rev, dirty := vcsRevision(&debug.BuildInfo{
		Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: "6720dbd1234567890abcdef"},
			{Key: "vcs.modified", Value: "true"},
		},
	})
	if rev != "6720dbd1234567890abcdef" || !dirty {
		t.Fatalf("unexpected vcsRevision: rev=%q dirty=%v", rev, dirty)
	}

	buildID = "development"
	buildCommit = "6720dbd1234567890-dirty"
	if got := shortCommit(); got != "6720dbd12345-dirty" {
		t.Fatalf("unexpected shortCommit: %q", got)
	}
	if got := shortBuild(); got != "dev-6720dbd12345-dirty" {
		t.Fatalf("unexpected dev shortBuild: %q", got)
	}

	buildID = "native-20261218T024440Z"
	buildCommit = "6720dbd"
	if got := shortBuild(); got != "20261218T024440Z" {
		t.Fatalf("unexpected release shortBuild: %q", got)
	}
	if canonicalBinaryFor("windows") != "dist/windows/ZaloGo.exe" || canonicalBinaryFor("linux") != "dist/linux/zalo-go" {
		t.Fatal("unexpected canonical binary paths")
	}

	legacyPath := filepath.Join("E:", "zalo-port", "zalo-go", "dist", "ZaloGo.exe")
	canonicalPath := filepath.Join("E:", "zalo-port", "zalo-go", "dist", "windows", "ZaloGo.exe")
	releasePath := filepath.Join("C:", "Apps", "ZaloGo", "ZaloGo.exe")
	testBinPath := filepath.Join("E:", "zalo-port", "zalo-go", "dist", "test-boot.exe")
	if !isLegacyRootBinary(legacyPath) {
		t.Fatalf("expected legacy root binary detection for %s", legacyPath)
	}
	for _, okPath := range []string{canonicalPath, releasePath, testBinPath} {
		if isLegacyRootBinary(okPath) {
			t.Fatalf("unexpected legacy root flag for %s", okPath)
		}
	}

	legacyMeta := versionInfo(legacyPath)
	if legacyMeta["build"] != buildID || legacyMeta["commit"] != "6720dbd" || legacyMeta["canonical_path"] == "" || legacyMeta["path_warning"] == "" {
		t.Fatalf("missing expected legacy version metadata: %+v", legacyMeta)
	}
	canonicalMeta := versionInfo(canonicalPath)
	if _, warned := canonicalMeta["path_warning"]; warned {
		t.Fatalf("unexpected path_warning on canonical binary: %+v", canonicalMeta)
	}
	if about := aboutBuildFor(legacyPath); !strings.Contains(about, "Cảnh báo:") || !strings.Contains(about, buildID) || !strings.Contains(about, "6720dbd") {
		t.Fatalf("legacy about dialog missing warning/build/commit:\n%s", about)
	}
	if about := aboutBuildFor(canonicalPath); strings.Contains(about, "Cảnh báo:") {
		t.Fatalf("canonical about dialog should not warn:\n%s", about)
	}
}

func TestBuildInfoRuntimeModes(t *testing.T) {
	oldLive, oldRemember, oldOnline, oldLocal, oldGroups := live, remember, online, local, groups
	t.Cleanup(func() { live, remember, online, local, groups = oldLive, oldRemember, oldOnline, oldLocal, oldGroups })

	canonicalPath := filepath.Join("dist", "windows", "ZaloGo.exe")
	cases := []struct {
		name     string
		setup    func()
		wantMode string
		wantSub  string
	}{
		{
			name:     "live-saved",
			setup:    func() { live, remember, online, local, groups = true, true, &network{}, nil, &groupView{} },
			wantMode: "live",
			wantSub:  "Lưu phiên",
		},
		{
			name:     "live-private",
			setup:    func() { live, remember, online, local, groups = true, false, &network{}, nil, &groupView{} },
			wantMode: "live-private",
			wantSub:  "Phiên riêng tư",
		},
		{
			name:     "live-readonly",
			setup:    func() { live, remember, online, local, groups = true, true, nil, nil, &groupView{} },
			wantMode: "live-readonly",
			wantSub:  "Chỉ đọc",
		},
		{
			name:     "live-login",
			setup:    func() { live, remember, online, local, groups = true, true, nil, nil, nil },
			wantMode: "live-login",
			wantSub:  "Chưa đăng nhập",
		},
		{
			name:     "sample",
			setup:    func() { live, remember, online, local, groups = false, false, nil, &sampleDB{}, &groupView{} },
			wantMode: "sample",
			wantSub:  "sample.db",
		},
		{
			name:     "offline-synthetic",
			setup:    func() { live, remember, online, local, groups = false, false, nil, nil, &groupView{} },
			wantMode: "offline-synthetic",
			wantSub:  "Mô phỏng ngoại tuyến",
		},
		{
			name:     "fixture",
			setup:    func() { live, remember, online, local, groups = false, false, nil, nil, nil },
			wantMode: "fixture",
			wantSub:  "Giao diện mẫu tĩnh",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.setup()
			mode, label := runtimeMode()
			if mode != tc.wantMode || !strings.Contains(label, tc.wantSub) {
				t.Fatalf("got mode=%q label=%q, want mode=%q containing %q", mode, label, tc.wantMode, tc.wantSub)
			}
			about := aboutBuildFor(canonicalPath)
			if !strings.Contains(about, "Chế độ: "+label) {
				t.Fatalf("aboutBuildFor missing mode label %q:\n%s", label, about)
			}
		})
	}
}

func TestBuildInfoLauncherScripts(t *testing.T) {
	liveScript, err := os.ReadFile(desktopTestPath("tools/ZaloGo.cmd"))
	if err != nil {
		t.Fatal(err)
	}
	sampleScript, err := os.ReadFile(desktopTestPath("tools/Du-lieu-mau.cmd"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(liveScript), `windows\ZaloGo.exe`) || !strings.Contains(string(liveScript), `"%EXE%" %*`) {
		t.Fatalf("ZaloGo.cmd missing canonical windows\\ZaloGo.exe launch:\n%s", liveScript)
	}
	if !strings.Contains(string(sampleScript), `windows\ZaloGo.exe`) || !strings.Contains(string(sampleScript), `"%EXE%" sample %*`) {
		t.Fatalf("Du-lieu-mau.cmd missing canonical windows\\ZaloGo.exe sample launch:\n%s", sampleScript)
	}
	if runtime.GOOS != "windows" {
		return
	}

	writeFile := func(t *testing.T, p string, data []byte) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	runCmd := func(scriptPath string) (string, error) {
		cmd := exec.Command("cmd.exe", "/c", scriptPath)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}

	for _, tc := range []struct {
		name   string
		script []byte
	}{
		{"ZaloGo.cmd", liveScript},
		{"Du-lieu-mau.cmd", sampleScript},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// 1. In dist/: must prefer dist/windows/ZaloGo.exe even when stale dist/ZaloGo.exe + SDL2.dll exist.
			root1 := t.TempDir()
			dist1 := filepath.Join(root1, "dist")
			writeFile(t, filepath.Join(root1, "build.ps1"), []byte("# stub\n"))
			writeFile(t, filepath.Join(dist1, tc.name), tc.script)
			writeFile(t, filepath.Join(dist1, "ZaloGo.exe"), []byte("stale"))
			writeFile(t, filepath.Join(dist1, "SDL2.dll"), []byte("stale-dll"))
			writeFile(t, filepath.Join(dist1, "windows", "ZaloGo.exe"), []byte("canonical"))
			out, err := runCmd(filepath.Join(dist1, tc.name))
			if err == nil || !strings.Contains(out, `windows\ZaloGo.exe`) || !strings.Contains(out, "SDL2.dll") {
				t.Fatalf("dist/ should select windows\\ZaloGo.exe (and check its SDL2.dll), got err=%v out=%q", err, out)
			}

			// 2. In dist/ without dist/windows/ZaloGo.exe: must refuse stale dist/ZaloGo.exe.
			root2 := t.TempDir()
			dist2 := filepath.Join(root2, "dist")
			writeFile(t, filepath.Join(dist2, "build.json"), []byte(`{"windows":"windows/ZaloGo.exe"}`))
			writeFile(t, filepath.Join(dist2, tc.name), tc.script)
			writeFile(t, filepath.Join(dist2, "ZaloGo.exe"), []byte("stale"))
			writeFile(t, filepath.Join(dist2, "SDL2.dll"), []byte("stale-dll"))
			out, err = runCmd(filepath.Join(dist2, tc.name))
			if err == nil || !strings.Contains(out, `windows\ZaloGo.exe`) || strings.Contains(out, "SDL2.dll") {
				t.Fatalf("dist/ must refuse stale root ZaloGo.exe when windows\\ZaloGo.exe is missing, got err=%v out=%q", err, out)
			}

			// 3. In tools/: must resolve ../dist/windows/ZaloGo.exe.
			root3 := t.TempDir()
			writeFile(t, filepath.Join(root3, "tools", tc.name), tc.script)
			writeFile(t, filepath.Join(root3, "dist", "windows", "ZaloGo.exe"), []byte("canonical"))
			out, err = runCmd(filepath.Join(root3, "tools", tc.name))
			if err == nil || !strings.Contains(out, `..\dist\windows\ZaloGo.exe`) || !strings.Contains(out, "SDL2.dll") {
				t.Fatalf("tools/ should select ..\\dist\\windows\\ZaloGo.exe, got err=%v out=%q", err, out)
			}

			// 4. In unpacked standalone release dir: must resolve sibling ZaloGo.exe.
			rel := filepath.Join(t.TempDir(), "ZaloGo-release")
			writeFile(t, filepath.Join(rel, tc.name), tc.script)
			writeFile(t, filepath.Join(rel, "ZaloGo.exe"), []byte("release"))
			out, err = runCmd(filepath.Join(rel, tc.name))
			if err == nil || !strings.Contains(out, "ZaloGo.exe") || !strings.Contains(out, "SDL2.dll") {
				t.Fatalf("standalone release should select sibling ZaloGo.exe, got err=%v out=%q", err, out)
			}
		})
	}
}

// Other tests exercise normal chat actions with a known, empty hidden list.
// Unknown state and error cases are tested separately, rather than bypassing the guard.
func knownHiddenState() hiddenState {
	return hiddenState{ready: true, snapshot: hiddenSnapshot{Threads: map[model.ID]bool{}}}
}
