//go:build windows

package desktop

import (
	"golang.org/x/sys/windows/registry"
)

// detectOSDarkThemeNative reads Windows Personalize AppsUseLightTheme from HKCU.
// Returns true when Windows is configured for Dark app mode (AppsUseLightTheme == 0).
func detectOSDarkThemeNative() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	val, _, err := k.GetIntegerValue("AppsUseLightTheme")
	if err != nil {
		return false
	}
	return val == 0
}
