//go:build !windows

package desktop

// listApplicationShareSources is intentionally empty on platforms where the
// native window enumerator and gdigrab HWND source do not exist.
func listApplicationShareSources() []screenShareSource { return nil }
