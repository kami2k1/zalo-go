//go:build !windows

package desktop

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// detectOSDarkThemeNative checks desktop portal / GNOME / macOS dark mode settings.
func detectOSDarkThemeNative() bool {
	if gtk := strings.ToLower(strings.TrimSpace(os.Getenv("GTK_THEME"))); strings.Contains(gtk, ":dark") || strings.HasSuffix(gtk, "-dark") {
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	if runtime.GOOS == "darwin" {
		out, err := exec.CommandContext(ctx, "defaults", "read", "-g", "AppleInterfaceStyle").Output()
		return err == nil && strings.EqualFold(strings.TrimSpace(string(out)), "Dark")
	}
	// XDG Desktop Portal color-scheme: 1 = prefer-dark.
	if out, err := exec.CommandContext(ctx, "gdbus", "call", "--session",
		"--dest", "org.freedesktop.portal.Desktop",
		"--object-path", "/org/freedesktop/portal/desktop",
		"--method", "org.freedesktop.portal.Settings.Read",
		"org.freedesktop.appearance", "color-scheme").Output(); err == nil {
		s := strings.ToLower(string(out))
		if strings.Contains(s, "uint32 1") || strings.Contains(s, "<1>") {
			return true
		}
		if strings.Contains(s, "uint32 2") || strings.Contains(s, "uint32 0") {
			return false
		}
	}
	// Fallback to GNOME gsettings color-scheme.
	if out, err := exec.CommandContext(ctx, "gsettings", "get", "org.gnome.desktop.interface", "color-scheme").Output(); err == nil {
		return strings.Contains(strings.ToLower(string(out)), "prefer-dark")
	}
	return false
}
