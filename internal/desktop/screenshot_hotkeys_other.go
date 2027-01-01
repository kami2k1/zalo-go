//go:build !windows

package desktop

func startNativeScreenshotKeys(*screenshotKeys) bool { return false }
