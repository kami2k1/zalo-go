package main

import (
	"context"
	"errors"
	"image"
	"io"
	"os"
	"os/exec"
	"time"
)

// SDL2 exposes text, while Wayland and X11 expose PNG via MIME selection.
func clipboardMedia() ([]string, *image.NRGBA, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var cmd *exec.Cmd
	if exe, e := exec.LookPath("wl-paste"); e == nil && os.Getenv("WAYLAND_DISPLAY") != "" {
		cmd = exec.CommandContext(ctx, exe, "--no-newline", "--type", "image/png")
	} else if exe, e := exec.LookPath("xclip"); e == nil && os.Getenv("DISPLAY") != "" {
		cmd = exec.CommandContext(ctx, exe, "-selection", "clipboard", "-t", "image/png", "-o")
	} else {
		return nil, nil, errors.New("missing clipboard provider")
	}
	r, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, err
	}
	if err = cmd.Start(); err != nil {
		return nil, nil, err
	}
	data, err := io.ReadAll(io.LimitReader(r, 16<<20+1))
	r.Close()
	wait := cmd.Wait()
	defer clear(data)
	if err != nil || wait != nil || len(data) > 16<<20 {
		return nil, nil, errors.New("cannot paste image")
	}
	if len(data) == 0 {
		return nil, nil, nil
	}
	im := decodeClipboardImage(true, data)
	if im == nil {
		return nil, nil, errors.New("invalid clipboard image")
	}
	return nil, im, nil
}
