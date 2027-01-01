package clipboard

import (
	"context"
	"errors"
	"image"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"
)

// SDL2 exposes text, while Wayland and X11 expose PNG via MIME selection.
func ReadMedia(maxAttachments int) ([]string, *image.NRGBA, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return readPNG(ctx)
}

func readPNG(ctx context.Context) ([]string, *image.NRGBA, error) {
	data, err := readSelection(ctx, "image/png", 16<<20)
	defer clear(data)
	if err != nil {
		return nil, nil, err
	}
	if len(data) == 0 {
		return nil, nil, nil
	}
	im := DecodePNG(data)
	if im == nil {
		return nil, nil, errors.New("invalid clipboard image")
	}
	return nil, im, nil
}

// readSelection bounds both the requested payload and the advertised target
// list. The helper has no access to application login state or draft data.
func readSelection(ctx context.Context, kind string, limit int64) ([]byte, error) {
	var cmd *exec.Cmd
	if exe, e := exec.LookPath("wl-paste"); e == nil && os.Getenv("WAYLAND_DISPLAY") != "" {
		if kind == "TARGETS" {
			cmd = exec.CommandContext(ctx, exe, "--list-types")
		} else {
			cmd = exec.CommandContext(ctx, exe, "--no-newline", "--type", kind)
		}
	} else if exe, e := exec.LookPath("xclip"); e == nil && os.Getenv("DISPLAY") != "" {
		cmd = exec.CommandContext(ctx, exe, "-selection", "clipboard", "-t", kind, "-o")
	} else {
		return nil, errors.New("missing clipboard provider")
	}
	r, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	r.Close()
	wait := cmd.Wait()
	if err != nil || wait != nil || int64(len(data)) > limit {
		clear(data)
		return nil, errors.New("cannot read clipboard selection")
	}
	return data, nil
}

// ReadOfficeImage uses the MIME selection only for multi-cell text on Linux.
// Avoid spawning helper processes on ordinary one-line plain text pastes.
func ReadOfficeImage(text string) *image.NRGBA {
	if !strings.ContainsAny(text, "\t\n") {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	out, err := readSelection(ctx, "TARGETS", 65536)
	if err != nil || !officeTypes(string(out)) {
		return nil
	}
	raw, err := readSelection(ctx, "image/png", 16<<20)
	defer clear(raw)
	if err != nil {
		return nil
	}
	// X11 and Wayland do not give us a lock across representations. If the
	// current text is different, discard the pixels and keep the original text.
	current, err := readSelection(ctx, "text/plain", 65536)
	defer clear(current)
	if err != nil || strings.ReplaceAll(string(current), "\r", "") != strings.ReplaceAll(text, "\r", "") {
		return nil
	}
	return DecodePNG(raw)
}

func officeTypes(raw string) bool {
	var rtf, png bool
	for _, name := range strings.Fields(raw) {
		switch strings.ToLower(name) {
		case "text/rtf":
			rtf = true
		case "image/png":
			png = true
		case "text/uri-list":
			return false
		}
	}
	return rtf && png
}
