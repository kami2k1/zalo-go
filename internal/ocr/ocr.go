// Package ocr recognizes words in a single local image. No image, text, or
// filename is sent to a service or retained by a process-wide cache.
package ocr

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"strings"

	xdraw "golang.org/x/image/draw"
)

// Box is in pixels relative to the scaled frame used for recognition.
// Text includes a space only if one belongs between this word and the next.
type Word struct {
	Text string
	Box  image.Rectangle
}

type Scan struct {
	Lines         [][]Word
	Width, Height int
}

const (
	maxDimension = 4096
	maxWords     = 16384
	maxTextBytes = 1 << 20
)

var ErrUnavailable = errors.New("no local OCR engine")
var errInvalid = errors.New("invalid OCR output")

// Engine is immutable and may be shared by successive viewer sessions.
type Engine struct {
	native                bool
	executable, languages string
}

// Discover can load a system component or inspect installed language data.
// Call it once on a background worker, never from the renderer.
func Discover(ctx context.Context) *Engine {
	exe, languages := discoverTesseract(ctx)
	if ctx.Err() != nil {
		return nil
	}
	system := nativeAvailable()
	if !system && exe == "" {
		return nil
	}
	return &Engine{native: system, executable: exe, languages: languages}
}

func (e *Engine) Recognize(ctx context.Context, src *image.NRGBA, limit int) (Scan, error) {
	if err := ctx.Err(); err != nil {
		return Scan{}, err
	}
	if e == nil || !e.native && e.executable == "" {
		return Scan{}, ErrUnavailable
	}
	im, err := prepare(src, limit)
	if err != nil {
		return Scan{}, err
	}
	defer clear(im.Pix)
	if err = ctx.Err(); err != nil {
		return Scan{}, err
	}
	// Prefer a local Vietnamese model when installed. Windows may only have
	// an English recognizer. Never silently send the frame to a remote API.
	nativeFirst := e.native && !strings.Contains(e.languages, "vie")
	if nativeFirst {
		var out Scan
		out, err = recognizeNative(ctx, im)
		if err == nil || e.executable == "" || ctx.Err() != nil {
			return out, err
		}
	}
	if e.executable != "" {
		var out Scan
		out, err = e.tesseract(ctx, im)
		if err == nil || !e.native || nativeFirst || ctx.Err() != nil {
			return out, err
		}
	}
	return recognizeNative(ctx, im)
}

// White is the viewer background for transparent text screenshots.
// Limit zero keeps the original dimensions up to the worker's memory bound.
func prepare(src *image.NRGBA, limit int) (*image.Gray, error) {
	if src == nil || src.Rect.Empty() {
		return nil, errors.New("empty OCR frame")
	}
	w, h := src.Rect.Dx(), src.Rect.Dy()
	if limit <= 0 || limit > maxDimension {
		limit = maxDimension
	}
	if long := max(w, h); long > limit {
		w = max(1, (w*limit+long/2)/long)
		h = max(1, (h*limit+long/2)/long)
	}
	dst := image.NewGray(image.Rect(0, 0, w, h))
	// Use a dedicated grayscale buffer on both backends. Drawing over
	// white handles soft edges and alpha in PNGs without any disk copies.
	draw.Draw(dst, dst.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	if w == src.Rect.Dx() && h == src.Rect.Dy() {
		draw.Draw(dst, dst.Bounds(), src, src.Rect.Min, draw.Over)
	} else {
		xdraw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, src.Rect, draw.Over, nil)
	}
	return dst, nil
}

func spaced(words []Word, line string) []Word {
	for i := range words {
		rest, ok := strings.CutPrefix(line, words[i].Text)
		if !ok {
			line = ""
			rest = ""
		}
		if i+1 < len(words) && (line == "" || strings.HasPrefix(rest, " ") || strings.HasPrefix(rest, "\t")) {
			words[i].Text += " "
		}
		line = strings.TrimLeft(rest, " \t")
	}
	return words
}
