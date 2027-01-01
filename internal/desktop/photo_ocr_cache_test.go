package desktop

import (
	"bytes"
	"context"
	"image"
	"sync/atomic"
	"testing"
)

func TestPhotoOCRRetainsEarlierSlideWhileAnotherIsLoading(t *testing.T) {
	installHeadlessDrawStub(t)
	installPhotoOCRTestBackend(t)
	first, _, _ := photoOCRFixture(t, false)
	first.setPixels(image.NewNRGBA(image.Rect(0, 0, 100, 80)))
	var calls atomic.Int32
	photoViewerOCRFn = func(context.Context, *image.NRGBA) (photoOCRScan, error) {
		calls.Add(1)
		return samplePhotoOCRScan(), nil
	}
	waitPhotoOCRReady(t, first)
	cache := first.ocrCache
	first.stopOCR()
	// openPhotoEntryFrom carries the session across slides, with an empty
	// pixel buffer until loading finishes on the background worker.
	next := &photoViewer{sample: -1, entry: first.entry, message: first.message, ocrCache: cache}
	next.message.ID = "152"
	next.entry.message = next.message
	viewer = next
	for range 4 {
		next.pollOCR()
	}
	if len(cache.entries) != 1 {
		t.Fatal("waiting for the next frame evicted the previous recognized slide")
	}
	next.failed = true
	next.pollOCR()
	if len(cache.entries) != 1 {
		t.Fatal("a failed photo evicted other recognized slides")
	}
	viewer = first
	waitPhotoOCRReady(t, first)
	if calls.Load() != 1 {
		t.Fatal("returning to an unchanged source started a second scan")
	}
	viewer = next
	groups.rows[0].Left = true
	next.pollOCR()
	if len(cache.entries) != 0 {
		t.Fatal("lost access during loading left text in the session")
	}
	viewer = first
}

func TestPhotoOCRFrameLifetimeAndAnimation(t *testing.T) {
	for _, animated := range []bool{false, true} {
		v := &photoViewer{}
		im := image.NewNRGBA(image.Rect(0, 0, 1200, 760))
		im.Pix[3] = 171
		v.ownViewerPixels(im)
		if animated {
			v.animation = &gifPlayer{}
		}
		a, dropA := v.acquireOCRFrame(im)
		b, dropB := v.acquireOCRFrame(im)
		if (&a.Pix[0] == &im.Pix[0]) == animated {
			t.Fatal("mutable frame shared or static pixels cloned")
		}
		if animated {
			im.Pix[3] = 39
		}
		v.ownViewerPixels(image.NewNRGBA(image.Rect(0, 0, 4, 4)))
		v.releaseViewerPixels()
		if a.Pix[3] != 171 || b.Pix[3] != 171 {
			t.Fatal("frame cleared before worker completion")
		}
		dropA()
		if b.Pix[3] != 171 {
			t.Fatal("overlapping worker invalidated")
		}
		dropB()
		if im.Pix[3] != 0 || a.Pix[3] != 0 || b.Pix[3] != 0 {
			t.Fatal("retired viewer pixels not cleared")
		}
	}
}

func BenchmarkPhotoOCRFrame(b *testing.B) {
	im := image.NewNRGBA(image.Rect(0, 0, 4000, 3000))
	v := &photoViewer{}
	v.ownViewerPixels(im)
	defer v.releaseViewerPixels()
	b.Run("copy", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			p := bytes.Clone(im.Pix)
			clear(p)
		}
	})
	b.Run("shared", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_, drop := v.acquireOCRFrame(im)
			drop()
		}
	})
}

func TestPhotoOCRFrameReplacementInvalidatesSessionResult(t *testing.T) {
	installHeadlessDrawStub(t)
	installPhotoOCRTestBackend(t)
	v, _, _ := photoOCRFixture(t, false)
	v.setPixels(image.NewNRGBA(image.Rect(0, 0, 80, 40)))
	waitPhotoOCRReady(t, v)
	key := v.ocr.key
	v.setPixels(image.NewNRGBA(image.Rect(0, 0, 80, 40)))
	if _, ok := v.ocrCache.lookup(key); ok {
		t.Fatal("a replacement under the same URL retained the old result")
	}
}
