//go:build !windows

package main

func startNativeScreenshotKeys(*screenshotKeys) bool { return false }
