package desktop

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"io"
)

func x11CaptureArgs(display string, bounds image.Rectangle, cursor bool) []string {
	mouse := "0"
	if cursor {
		mouse = "1"
	}
	return []string{"-f", "x11grab", "-framerate", "24", "-draw_mouse", mouse,
		"-video_size", fmt.Sprintf("%dx%d", bounds.Dx(), bounds.Dy()),
		"-i", fmt.Sprintf("%s+%d,%d", display, max(0, bounds.Min.X), max(0, bounds.Min.Y))}
}

func x11SnapshotArgs(display string, bounds image.Rectangle) []string {
	args := []string{"-v", "error", "-nostdin"}
	args = append(args, x11CaptureArgs(display, bounds, false)...)
	return append(args, "-frames:v", "1", "-pix_fmt", "rgba", "-f", "rawvideo", "pipe:1")
}

// Screenshot providers write to a pipe. Reject a stale monitor layout before
// allocating a frame, and require exactly one complete image without padding.
func readDesktopFrame(src io.Reader, size image.Point, encodedPNG bool) (*image.NRGBA, error) {
	if !validDesktopSize(size) {
		return nil, errors.New("invalid display size")
	}
	r := bufio.NewReader(io.LimitReader(src, int64(size.X)*int64(size.Y)*5+1<<20))
	var dst *image.NRGBA
	if encodedPNG {
		head, err := r.Peek(24)
		if err != nil || string(head[12:16]) != "IHDR" || int(binary.BigEndian.Uint32(head[16:20])) != size.X || int(binary.BigEndian.Uint32(head[20:24])) != size.Y {
			return nil, errors.New("desktop layout changed")
		}
		img, err := png.Decode(r)
		if err != nil || img.Bounds().Size() != size {
			return nil, errors.New("invalid desktop image")
		}
		switch im := img.(type) {
		case *image.NRGBA:
			dst = im
		case *image.RGBA:
			if im.Opaque() {
				dst = &image.NRGBA{Pix: im.Pix, Stride: im.Stride, Rect: im.Rect}
			}
		}
		if dst == nil {
			dst = image.NewNRGBA(image.Rectangle{Max: size})
			draw.Draw(dst, dst.Rect, img, img.Bounds().Min, draw.Src)
		}
	} else {
		dst = image.NewNRGBA(image.Rectangle{Max: size})
		if _, err := io.ReadFull(r, dst.Pix); err != nil {
			clear(dst.Pix)
			return nil, err
		}
	}
	if _, err := r.ReadByte(); err != io.EOF {
		clear(dst.Pix)
		return nil, errors.New("unexpected trailing desktop data")
	}
	return dst, nil
}
