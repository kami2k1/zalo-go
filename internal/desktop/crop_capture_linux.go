//go:build !windows

package desktop

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"os"
	"os/exec"
	"strings"
	"time"
)

func captureOSDesktopImage() (*image.NRGBA, error) {
	bounds := desktopCaptureBounds()
	if !validDesktopSize(bounds.Size()) {
		return nil, ErrScreenCaptureUnavailable
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var cmd *exec.Cmd
	providerError := errNeedX11
	wayland := os.Getenv("WAYLAND_DISPLAY") != "" || strings.EqualFold(os.Getenv("XDG_SESSION_TYPE"), "wayland")
	if wayland {
		// Match SDL's logical display coordinates on mixed-scale desktops.
		// Never fall through to Xwayland, whose root may expose only a
		// subset of the compositor's visible windows.
		providerError = errNeedGrim
		cmd = exec.CommandContext(ctx, "grim", "-s", "1", "-l", "0", "-")
	} else {
		display := strings.TrimSpace(os.Getenv("DISPLAY"))
		exe, err := findFFmpeg()
		if display == "" || err != nil {
			return nil, errNeedX11
		}
		cmd = mediaCommand(ctx, exe, x11SnapshotArgs(display, bounds)...)
	}
	out, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return nil, providerError
	}
	pic, err := readDesktopFrame(out, bounds.Size(), wayland)
	if err != nil {
		cancel()
	}
	if waitErr := cmd.Wait(); waitErr != nil || err != nil {
		if pic != nil {
			clear(pic.Pix)
		}
		return nil, providerError
	}
	return pic, nil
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

func desktopCaptureBounds() image.Rectangle { return displayUnion(desktopDisplays()) }
