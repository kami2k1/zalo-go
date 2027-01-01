//go:build windows

package desktop

import (
	"strings"
	"testing"
)

func TestShareWindowIdentityIsIndependentOfTitle(t *testing.T) {
	for _, hwnd := range []uintptr{0x12, 0x34} {
		src := windowShareSource(hwnd, 0, "Hai cửa sổ trùng tên", 800, 600)
		name := src.args[len(src.args)-1]
		if !strings.HasPrefix(name, "hwnd=0x") || strings.Contains(name, "tên") || (hwnd == 0x12) != (name == "hwnd=0x12") || src.valid() {
			t.Fatalf("unsafe source %q", name)
		}
	}
	callback := shareWindowCallback
	for range 3 {
		for _, src := range listApplicationShareSources() {
			if len(src.args) < 2 || !strings.HasPrefix(src.args[len(src.args)-1], "hwnd=0x") {
				t.Fatal("unbound window source")
			}
		}
		if callback != shareWindowCallback {
			t.Fatal("Win32 callback changed between enumerations")
		}
	}
}
