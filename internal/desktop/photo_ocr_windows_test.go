package desktop

import (
	"image"
	"image/draw"
	"os"
	"runtime"
	"testing"
	"time"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

// Exercise the real SDL viewer and local recognition engine. Only the feature
// flag and the destination clipboard are mocked, never the returned words.
func TestPhotoOCRLocalEngineSDL(t *testing.T) {
	if os.Getenv("TEST_WINDOWS_OCR") != "1" || os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL and an installed English OCR engine")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	resetMultiWinTestState(t)
	timelineTestReset(t)
	resetUITestState(t)
	v, _, wg := photoOCRFixture(t, false)
	oldW, oldH, oldLive, oldSettings := W, H, live, photoViewerOCRSettings
	defer func() { W, H, live, photoViewerOCRSettings = oldW, oldH, oldLive, oldSettings }()
	W, H, live = 1050, 720, false
	initSDL(true)
	defer shutdown()
	defer closePhoto()
	photoViewerOCRSettings = func() (bool, int, bool) { return true, 50, true }
	oldCopy := api.SetClipboardText
	defer func() { api.SetClipboardText = oldCopy }()
	var copied string
	api.SetClipboardText = func(s string) int32 { copied = s; return 0 }
	ft, err := opentype.Parse(goregular.TTF)
	if err != nil {
		t.Fatal(err)
	}
	face, err := opentype.NewFace(ft, &opentype.FaceOptions{Size: 58, DPI: 96, Hinting: font.HintingFull})
	if err != nil {
		t.Fatal(err)
	}
	defer face.Close()
	img := image.NewNRGBA(image.Rect(0, 0, 1550, 400))
	draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
	drawer := font.Drawer{Dst: img, Src: image.Black, Face: face}
	for i, s := range []string{"Native image viewer", "Search sample text"} {
		drawer.Dot = fixed.P(120, 145+150*i)
		drawer.DrawString(s)
	}
	v.zoom = viewerMinZoom
	v.hideSlider = true
	v.setPixels(img)
	start := time.Now()
	for time.Since(start) < 35*time.Second {
		pollPhotoLocked()
		if v.ocrReady(v.ocr) || v.ocr != nil && v.ocr.status >= ocrEmpty {
			break
		}
		time.Sleep(3 * time.Millisecond)
	}
	if !v.ocrReady(v.ocr) {
		t.Fatal("local OCR did not recognize the sample")
	}
	wg.Wait()
	v.draw()
	layout := v.layoutOCR()
	if len(layout.words) != 6 || len(layout.lines) != 2 {
		t.Fatalf("expected 6 words on two lines, got %d and %d", len(layout.words), len(layout.lines))
	}
	corner := v.lastMediaRect.Min.Add(image.Pt(10, 10))
	before := readPixelRGB(corner.X, corner.Y)
	actions, _ := v.layoutFooterCenter(H - viewerFooterH)
	var action viewerAction
	for _, a := range actions {
		if a.id == "ocr" {
			action = a
			break
		}
	}
	if action.disabled || action.rect.Empty() {
		t.Fatal("missing OCR control")
	}
	v.click(action.rect.Min.X+10, action.rect.Min.Y+10, false)
	v.draw()
	after := readPixelRGB(corner.X, corner.Y)
	if before != 0xffffff || after < 0x888888 || after > 0x909090 {
		t.Fatalf("dim layer before=%06x after=%06x", before, after)
	}
	center := func(b image.Rectangle) image.Point { return b.Min.Add(b.Max).Div(2) }
	for r := 0; r < 4; r++ {
		v.rotation = r
		v.draw()
		layout = v.layoutOCR()
		p1, p2 := center(layout.words[1].box), center(layout.words[4].box)
		v.click(p1.X, p1.Y, false)
		photoViewerMotion(p2.X, p2.Y, true)
		photoViewerMouseUp()
		copied = ""
		photoViewerKeyWithMods('c', true, false)
		if copied != "image viewer\nSearch sample" {
			t.Fatalf("rotation=%d mouse selection=%q", r, copied)
		}
		v.draw()
		// All pixels in the selected word should gain blue over grayscale text.
		if pixel := readPixelRGB(p1.X, p1.Y); int(pixel&255)-int(pixel>>16) < 90 {
			t.Fatalf("selection highlight missing at %v: #%06x", p1, pixel)
		}
	}
	photoViewerKeyWithMods('a', true, false)
	photoViewerKeyWithMods('c', true, false)
	if copied != "Native image viewer\nSearch sample text" {
		t.Errorf("whole-image selection=%q", copied)
	}
	t.Logf("local OCR and SDL: %d words copied, four rotations, mask #%06x, elapsed %s", len(layout.words), after, time.Since(start))
}
