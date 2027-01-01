package ocr

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

// No session, screen capture or user images. Exercise the actual in-process
// Windows engine only when requested on a host with an English recognizer.
func TestWindowsOCRRecognizesAndPlacesWords(t *testing.T) {
	if os.Getenv("TEST_WINDOWS_OCR") != "1" {
		t.Skip("local Windows English OCR feature required")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	engine := Discover(ctx)
	if engine == nil || !engine.native {
		t.Fatal("the Windows recognizer could not be opened")
	}
	ft, err := opentype.Parse(goregular.TTF)
	if err != nil {
		t.Fatal(err)
	}
	face, err := opentype.NewFace(ft, &opentype.FaceOptions{Size: 58, DPI: 96, Hinting: font.HintingFull})
	if err != nil {
		t.Fatal(err)
	}
	defer face.Close()
	im := image.NewNRGBA(image.Rect(0, 0, 1550, 400))
	draw.Draw(im, im.Bounds(), image.White, image.Point{}, draw.Src)
	d := font.Drawer{Dst: im, Src: image.NewUniform(color.Black), Face: face}
	for i, s := range []string{"Native image viewer", "Search sample text"} {
		d.Dot = fixed.P(120, 145+150*i)
		d.DrawString(s)
	}
	engine.executable = ""
	engine.languages = ""
	for _, size := range []int{1280, 0, 940, 1280} {
		scan, err := engine.Recognize(ctx, im, size)
		if err != nil {
			t.Fatalf("Windows OCR %v", err)
		}
		w := size
		if w == 0 {
			w = im.Bounds().Dx()
		}
		if scan.Width != w || len(scan.Lines) != 2 {
			t.Fatalf("scan %dx%d lines=%d", scan.Width, scan.Height, len(scan.Lines))
		}
		for i, line := range scan.Lines {
			var text strings.Builder
			lastX := -1
			for _, word := range line {
				text.WriteString(word.Text)
				if word.Box.Empty() || !word.Box.In(image.Rect(0, 0, scan.Width, scan.Height)) || word.Box.Min.X < lastX || word.Box.Min.Y/(scan.Height/2) != i {
					t.Fatalf("word box not aligned on line %d: %v", i, word.Box)
				}
				lastX = word.Box.Max.X
			}
			want := []string{"Native image viewer", "Search sample text"}[i]
			if text.String() != want {
				t.Fatalf("synthetic line mismatch %q", text.String())
			}
		}
		t.Logf("synthetic scan %dx%d lines=%d words=%d", scan.Width, scan.Height, len(scan.Lines), len(scan.Lines[0])+len(scan.Lines[1]))
	}
	done, stop := context.WithCancel(ctx)
	stop()
	if _, err := engine.Recognize(done, im, 1280); !errors.Is(err, context.Canceled) {
		t.Fatal("ignored cancellation")
	}
}
