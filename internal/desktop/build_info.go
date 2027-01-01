package desktop

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
)

// Release builds supply these values via -ldflags. A source checkout falls back
// to VCS metadata embedded by the Go toolchain.
var (
	buildID     = "development"
	buildCommit = ""
)

func versionRequested(args []string) bool {
	return len(args) > 0 && (args[0] == "version" || args[0] == "--version")
}

func vcsRevision(info *debug.BuildInfo) (string, bool) {
	if info == nil {
		return "", false
	}
	var rev string
	var dirty bool
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = strings.TrimSpace(s.Value)
		case "vcs.modified":
			dirty = s.Value == "true"
		}
	}
	return rev, dirty
}

func currentCommit() string {
	if c := strings.TrimSpace(buildCommit); c != "" {
		return c
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}
	rev, dirty := vcsRevision(info)
	if rev == "" {
		return "unknown"
	}
	if dirty {
		return rev + "-dirty"
	}
	return rev
}

func shortCommit() string {
	c := currentCommit()
	if c == "" || c == "unknown" {
		return ""
	}
	dirty := strings.HasSuffix(c, "-dirty")
	base := strings.TrimSuffix(c, "-dirty")
	if len(base) > 12 {
		base = base[:12]
	}
	if dirty {
		return base + "-dirty"
	}
	return base
}

func canonicalBinaryFor(goos string) string {
	switch goos {
	case "windows":
		return "dist/windows/ZaloGo.exe"
	case "linux":
		return "dist/linux/zalo-go"
	default:
		return "dist/" + goos + "/zalo-go"
	}
}

func canonicalBinaryPath() string {
	return canonicalBinaryFor(runtime.GOOS)
}

func isLegacyRootBinary(exePath string) bool {
	if strings.TrimSpace(exePath) == "" {
		return false
	}
	clean := filepath.Clean(exePath)
	base := strings.ToLower(filepath.Base(clean))
	parent := strings.ToLower(filepath.Base(filepath.Dir(clean)))
	return parent == "dist" && base == "zalogo.exe"
}

func runtimeMode() (mode, label string) {
	switch {
	case live && online != nil && remember:
		return "live", "Trực tuyến · Lưu phiên · Có ô soạn"
	case live && online != nil:
		return "live-private", "Trực tuyến · Phiên riêng tư · Có ô soạn"
	case live && groups != nil:
		return "live-readonly", "Trực tuyến · Chỉ đọc (không có ô soạn)"
	case live:
		return "live-login", "Trực tuyến · Chưa đăng nhập"
	case local != nil:
		return "sample", "Dữ liệu mẫu ngoại tuyến (sample.db)"
	case groups != nil:
		return "offline-synthetic", "Mô phỏng ngoại tuyến"
	default:
		return "fixture", "Giao diện mẫu tĩnh (ngoại tuyến)"
	}
}

func versionInfo(exePath string) map[string]string {
	clean := filepath.Clean(exePath)
	mode, modeLabel := runtimeMode()
	if !live && online == nil && local == nil && groups == nil {
		mode = "cli-version"
		modeLabel = "Kiểm tra phiên bản (mặc định trực tuyến; dùng sample cho dữ liệu mẫu)"
	}
	out := map[string]string{
		"app":            "Zalo Go",
		"build":          buildID,
		"short_build":    shortBuild(),
		"commit":         currentCommit(),
		"mode":           mode,
		"mode_label":     modeLabel,
		"default_mode":   "live",
		"executable":     clean,
		"canonical_path": canonicalBinaryPath(),
		"platform":       runtime.GOOS + "/" + runtime.GOARCH,
		"go":             runtime.Version(),
		"core":           "github.com/kami2k1/zalo-api",
		"renderer":       "native SDL2",
	}
	if isLegacyRootBinary(clean) {
		out["path_warning"] = "legacy dist/ZaloGo.exe; launch " + canonicalBinaryPath() + " or ZaloGo.cmd"
	}
	return out
}

func printVersion() {
	path, _ := os.Executable()
	_ = json.NewEncoder(os.Stdout).Encode(versionInfo(path))
}

func aboutBuildFor(exePath string) string {
	clean := filepath.Clean(exePath)
	_, modeLabel := runtimeMode()
	buildLine := "Bản dựng " + buildID
	if c := shortCommit(); c != "" {
		buildLine += " (" + c + ")"
	}
	pathLine := clean
	if isLegacyRootBinary(clean) {
		pathLine += "\nCảnh báo: đang mở tệp cũ trong dist\\; hãy dùng " + filepath.FromSlash(canonicalBinaryPath()) + " hoặc ZaloGo.cmd"
	}
	return fmt.Sprintf("Zalo PC\n%s\nChế độ: %s\n%s\n\nCtrl+F  Tìm hội thoại\nCtrl+Shift+F  Tìm trong trò chuyện\nCtrl+G  Tìm theo ngày\nCtrl+K  Tìm trong mọi hội thoại\nCtrl+D  Đổi giao diện\nF5  Đồng bộ tin nhắn",
		buildLine, modeLabel, pathLine)
}

func aboutBuild() string {
	path, _ := os.Executable()
	return aboutBuildFor(path)
}

func shortBuild() string {
	if buildID == "development" {
		if c := shortCommit(); c != "" {
			return "dev-" + c
		}
		return "dev"
	}
	return strings.TrimPrefix(buildID, "native-")
}
