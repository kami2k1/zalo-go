//go:build !windows

package main

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"os"
	"os/exec"
	"time"
)

// captureOSDesktopImage gracefully falls back on non-Windows platforms so
// startCrop captures the SDL framebuffer cleanly without external dependencies.
func captureOSDesktopImage() (*image.NRGBA, error) {
	return nil, errors.New("native OS desktop capture not available on this platform")
}

// copyNRGBAToOSClipboard copies an image as PNG via wl-copy (Wayland) or xclip (X11).
func copyNRGBAToOSClipboard(im *image.NRGBA) error {
	if im == nil {
		return errors.New("nil image")
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, im); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var cmd *exec.Cmd
	if exe, err := exec.LookPath("wl-copy"); err == nil && os.Getenv("WAYLAND_DISPLAY") != "" {
		cmd = exec.CommandContext(ctx, exe, "--type", "image/png")
	} else if exe, err := exec.LookPath("xclip"); err == nil && os.Getenv("DISPLAY") != "" {
		cmd = exec.CommandContext(ctx, exe, "-selection", "clipboard", "-t", "image/png", "-i")
	} else {
		return errors.New("clipboard image provider unavailable")
	}
	cmd.Stdin = bytes.NewReader(buf.Bytes())
	return cmd.Run()
}

func desktopCaptureBounds() image.Rectangle { return image.Rectangle{} }
