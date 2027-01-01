package desktop

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
	"zalo-go/internal/inbox"
)

var photoEdgeColors = [4]color.NRGBA{{R: 230, G: 15, B: 30, A: 255}, {R: 20, G: 180, B: 35, A: 255}, {R: 10, G: 45, B: 225, A: 255}, {R: 200, G: 30, B: 180, A: 255}}

func photoBubbleScreenshot(t *testing.T) []byte {
	t.Helper()
	im := image.NewNRGBA(image.Rect(0, 0, 994, 187))
	draw.Draw(im, im.Rect, image.White, image.Point{}, draw.Src)
	for i, c := range photoEdgeColors {
		x, y := i%2*900, i/2*90
		draw.Draw(im, image.Rect(x, y, x+94, y+90), image.NewUniform(c), image.Point{}, draw.Src)
	}
	d := font.Drawer{Dst: im, Src: image.Black, Face: basicfont.Face7x13}
	for y := 27; y < 175; y += 27 {
		if y == 108 {
			continue
		}
		d.Dot = fixed.P(105, y)
		d.DrawString("ZaLo Go 0123 AaBbCc - fixed-width screenshot at 994 x 187 pixels. Check the edges after resizing.")
	}
	for x := 106; x < 884; x += 8 {
		draw.Draw(im, image.Rect(x, 92, x+4, 102), image.Black, image.Point{}, draw.Src)
	}
	var result bytes.Buffer
	if err := png.Encode(&result, im); err != nil {
		t.Fatal(err)
	}
	return result.Bytes()
}

func startBubblePhotoSDL(t *testing.T, width, height int, transport fakeTransport) *avatarCache {
	t.Helper()
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2")
	}
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	timelineTestReset(t)
	resetUITestState(t)
	W, H = width, height
	live, local, online = false, nil, nil
	initSDL(true)
	t.Cleanup(shutdown)
	oldPreviews, oldPref := previews, settingsUI.prefs.PreloadImages
	settingsUI.prefs.PreloadImages = false
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	t.Cleanup(func() { cancel(); wg.Wait(); previews, settingsUI.prefs.PreloadImages = oldPreviews, oldPref })
	previews = startImagesWithClient(ctx, &wg, true, &http.Client{Transport: transport}, nil)
	return previews
}

func TestPhotoBubbleDPIAndResizeRetainsEdgesSDL(t *testing.T) {
	const hd = "https://photo.zadn.vn/full-screenshot.png"
	data := photoBubbleScreenshot(t)
	var calls int
	var mu sync.Mutex
	a := startBubblePhotoSDL(t, 2240, 752, func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		calls++
		mu.Unlock()
		if r.URL.String() != hd {
			return nil, fmt.Errorf("retrieved wrong rendition")
		}
		return albumTestResponse(r, 200, data), nil
	})
	m := syntheticCard(model.MsgTypePhoto, `{"href":"https://photo.zadn.vn/standard.jpg","thumb":"https://photo.zadn.vn/thumbnail.jpg","hdUrl":"`+hd+`","width":994,"height":187}`)
	m.ThreadID = "u400"
	upload(a.key(m.Card().Thumbnail), image.NewNRGBA(image.Rect(0, 0, 140, 26)))

	for phase, tc := range []struct {
		dpi   float64
		width int
	}{
		{1, 420}, {1.25, 540}, {1.5, 798}, {2, 798}, {2.5, 798}, {2, 640}, {1.25, 420}, {1, 798},
	} {
		setDPIScale(tc.dpi)
		v := cardPresentation(m, m.Details(), tc.width)
		for deadline := time.Now().Add(4 * time.Second); time.Now().Before(deadline); {
			a.collect()
			frame++
			evict()
			v.preparePreview()
			if v.preview != nil && v.preview.w == 994 {
				break
			}
			time.Sleep(time.Millisecond)
		}
		if v.preview == nil || v.preview.w != 994 || v.preview.h != 187 {
			t.Fatalf("phase %d full image unavailable", phase)
		}
		fill(0, 0, v.w, v.mediaH, theme.tile)
		v.drawPhoto(0, 0, v.w, cardColors())
		capture := r4CaptureRect(t, rr(0, 0, scalePx(v.w), scalePx(v.mediaH)))
		if dir := os.Getenv("ZALO_GALLERY_PREVIEW_DIR"); dir != "" {
			r4SavePNG(t, filepath.Join(dir, fmt.Sprintf("bubble-%d.png", phase)), capture)
		}
		innerH := min(v.mediaH, (v.w*187+497)/994)
		for i, want := range photoEdgeColors {
			x := scalePx(v.w/20 + i%2*9*v.w/10)
			y := scalePx((v.mediaH-innerH)/2 + innerH/4 + i/2*innerH/2)
			c := capture.NRGBAAt(x, y)
			if absInt(int(c.R)-int(want.R)) > 10 || absInt(int(c.G)-int(want.G)) > 10 || absInt(int(c.B)-int(want.B)) > 10 {
				t.Errorf("dpi=%.2f logical=%dx%d edge=%d got=%v want=%v", tc.dpi, v.w, v.mediaH, i, c, want)
			}
		}
		y := scalePx((v.mediaH-innerH)/2 + innerH*96/187)
		var lo, hi uint8 = 255, 0
		for x := capture.Rect.Dx() / 3; x < 2*capture.Rect.Dx()/3; x++ {
			c := capture.NRGBAAt(x, y)
			lo, hi = min(lo, c.R), max(hi, c.R)
		}
		if hi-lo < 95 {
			t.Errorf("stripe contrast lost at %.2f: %d", tc.dpi, hi-lo)
		}
		t.Logf("dpi=%.2f logical=%dx%d screenshot=%dx%d contrast=%d", tc.dpi, v.w, v.mediaH, capture.Rect.Dx(), capture.Rect.Dy(), hi-lo)
		api.RenderPresent(renderer)
	}
	mu.Lock()
	defer mu.Unlock()
	if calls != 1 {
		t.Fatalf("changed DPI or width refetched the HD image %d times", calls)
	}
}

func TestPhotoQueueScrollDPIWhileLoadingSDL(t *testing.T) {
	const n = 112
	imgs := [4][]byte{}
	for i, c := range photoEdgeColors {
		imgs[i] = makeSolidPNG(t, 360, 360, c)
	}
	items := make([]inbox.Message, n)
	indices := make(map[string]int, n)
	for i := range items {
		items[i] = syntheticAlbumPhoto(fmt.Sprint(1000+i), "scroll-inflight", i, n, 360, 360, true, "", false, false)
		indices[items[i].Card().URL] = i
	}
	var mu sync.Mutex
	var started, cancelled, completed int
	gate := make(chan struct{})
	a := startBubblePhotoSDL(t, 1024, 1660, func(r *http.Request) (*http.Response, error) {
		i, ok := indices[r.URL.String()]
		if !ok {
			return nil, fmt.Errorf("wrong album source")
		}
		mu.Lock()
		started++
		mu.Unlock()
		select {
		case <-gate:
		case <-r.Context().Done():
			mu.Lock()
			cancelled++
			mu.Unlock()
			return nil, r.Context().Err()
		}
		time.Sleep(time.Duration(1+i%3) * time.Millisecond)
		if err := r.Context().Err(); err != nil {
			mu.Lock()
			cancelled++
			mu.Unlock()
			return nil, err
		}
		mu.Lock()
		completed++
		mu.Unlock()
		return albumTestResponse(r, 200, imgs[i%len(imgs)]), nil
	})
	const height = 752
	var visibleBefore = map[string]bool{}
	var discontinuities, maxPending int
	for phase, tc := range []struct {
		scroll, width int
		dpi           float64
		settle        bool
	}{
		{0, 448, 1, false}, {276, 420, 1, false}, {552, 448, 1.5, false}, {598, 438, 1.5, false},
		{552, 420, 1.5, true}, {644, 448, 1.25, true}, {552, 392, 2, true}, {644, 448, 1, true},
	} {
		setDPIScale(tc.dpi)
		v := albumPresentation(items, n, tc.width)
		if phase == 2 {
			close(gate)
		}
		stable := 0
		for tick, deadline := 0, time.Now().Add(8*time.Second); time.Now().Before(deadline); tick++ {
			a.collect()
			frame++
			evict()
			fill(0, 0, v.w, height, theme.bg)
			clip(0, 0, v.w, height)
			v.drawAlbum(0, -tc.scroll, v.w, cardColors())
			unclip()
			ready := map[string]bool{}
			visible := 0
			for _, tile := range v.albumTiles {
				if tile.y+tile.h <= tc.scroll || tile.y >= tc.scroll+height {
					continue
				}
				visible++
				link := tile.card.URL
				tx := textures[a.key(link)]
				if tx != nil && tx.frame == frame {
					ready[link] = true
				} else if visibleBefore[link] {
					discontinuities++
				}
			}
			maxPending = max(maxPending, len(a.pending))
			visibleBefore = ready
			if len(ready) == visible && len(a.pending) == 0 {
				stable++
			} else {
				stable = 0
			}
			if stable == 4 {
				im := r4CaptureRect(t, rr(0, 0, scalePx(v.w), scalePx(height)))
				for i, tile := range v.albumTiles {
					x, y := tile.x+tile.w/2, tile.y+tile.h/2-tc.scroll
					if y < 0 || y >= height {
						continue
					}
					got, want := im.NRGBAAt(scalePx(x), scalePx(y)), photoEdgeColors[i%4]
					if absInt(int(got.G)-int(want.G)) > 8 || absInt(int(got.B)-int(want.B)) > 8 {
						t.Fatalf("phase %d tile %d wrong pixels %v", phase, i, got)
					}
				}
			}
			api.RenderPresent(renderer)
			if !tc.settle && tick >= 2 || stable >= 4 {
				break
			}
			time.Sleep(time.Millisecond)
		}
		if tc.settle && stable < 4 {
			t.Fatalf("phase %d failed to settle", phase)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	t.Logf("tiles=%d peak_pending=%d started=%d cancelled=%d complete=%d blank_frames=%d", n, maxPending, started, cancelled, completed, discontinuities)
	if discontinuities != 0 || maxPending <= previewTextureLimit || cancelled == 0 || len(a.failures) > 0 {
		t.Fatalf("queue churn or test did not exercise cancellation")
	}
}

func TestPhotoBubbleInlineScanIndependentFromAnimationSDL(t *testing.T) {
	a := startBubblePhotoSDL(t, 960, 740, func(r *http.Request) (*http.Response, error) {
		return nil, fmt.Errorf("an inline preview should not fetch anything")
	})
	scan := base64.StdEncoding.EncodeToString(embeddedPhotoTestPayload(2))
	tx := embeddedPhotoTexture(scan)
	if tx == nil {
		t.Fatal("initial scan did not decode")
	}
	frame++
	im := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	for i := 0; i < roundedDynMaxTexEntries+4; i++ {
		drawRoundedDynamicNRGBA(fmt.Sprint("gif:", i), 1, im, 0, 0, 30, 30, 3, 3, 3, 3, false)
	}
	if embeddedPhotoTexture(scan) != tx {
		t.Error("animation evicted the visible inline JPEG")
	}
	a.clear()
	animated := 0
	for k := range textures {
		if k.typ == roundedDynTexType {
			animated++
		}
	}
	if animated == 0 {
		t.Error("clearing photo previews evicted unrelated GIFs")
	}
}

func TestPhotoBubbleDoesNotDowngradeOnLateReducedHD(t *testing.T) {
	a := photoTestCache(t)
	m := syntheticCard(model.MsgTypePhoto, `{"href":"https://photo.zadn.vn/standard.jpg","thumb":"https://photo.zadn.vn/thumbnail.jpg","hdUrl":"https://photo.zadn.vn/full.jpg","width":994,"height":187}`)
	c := m.Card()
	standard := &tex{w: 994, h: 187, nativeStill: true}
	textures[a.key(c.URL)] = standard
	card := cardPresentation(m, m.Details(), 420)
	card.preparePreview()
	if card.preview != standard || len(a.want) != 1 {
		t.Fatal("initial standard photo missing or HD request was not queued")
	}
	req := <-a.want
	a.done <- avatarResult{url: req.url, gen: req.gen, im: image.NewNRGBA(image.Rect(0, 0, 140, 26)), nativeStill: true}
	a.collect()
	for i := range 8 {
		frame++
		card.preparePreview()
		if card.preview != standard || len(a.want) != 0 {
			t.Fatalf("late low-resolution HD displaced the sharper photo on frame %d", i)
		}
	}
}

func TestPhotoBubbleViewerAndCopyKeepSharperCachedPixelsSDL(t *testing.T) {
	a := startBubblePhotoSDL(t, 1040, 750, func(r *http.Request) (*http.Response, error) {
		return nil, fmt.Errorf("unexpected request")
	})
	m := syntheticCard(model.MsgTypePhoto, `{"href":"https://photo.zadn.vn/std.png","thumb":"https://photo.zadn.vn/thumbnail.jpg","hdUrl":"https://photo.zadn.vn/hd.png","width":994,"height":187}`)
	m.ThreadID = ""
	e, ok := buildPhotoEntry(m, -1)
	if !ok {
		t.Fatal("invalid photo")
	}
	hd := image.NewNRGBA(image.Rect(0, 0, 140, 26))
	std := image.NewNRGBA(image.Rect(0, 0, 994, 187))
	hd.Pix[0], std.Pix[0] = 11, 99
	upload(a.key(e.stdURL), std).nativeStill = true
	upload(a.key(e.hdURL), hd).nativeStill = true
	v := &photoViewer{entry: e, message: m, sample: -1, hdMode: true}
	defer v.cleanupResources()
	if !v.useNativePreview(e.hdURL, true) || v.lastPixels == nil || v.lastPixels.Bounds() != std.Bounds() || v.loadedSource != e.stdURL || v.hdMode || v.downloadEntryURL(e) != e.stdURL {
		t.Error("viewer opened the smaller cached HD and disagreed with the chat")
	}
	prevCopy, prevHook := viewerCopyPixelsFn, copyImageToClipboardFn
	defer func() { viewerCopyPixelsFn, copyImageToClipboardFn = prevCopy, prevHook }()
	copyImageToClipboardFn = nil
	var copied byte
	viewerCopyPixelsFn = func(im *image.NRGBA) error { copied = im.Pix[0]; return nil }
	if !copyPhotoEntry(e, nil) || copied != 99 {
		t.Errorf("clipboard selected pixel=%d instead of native larger image", copied)
	}
	if !v.useNativePreview(e.hdURL, true) || v.loadedSource != e.hdURL || !v.hdMode || v.lastPixels.Bounds() != hd.Bounds() {
		t.Error("manual HD selection was overridden")
	}
	if std.Pix[0] != 99 || hd.Pix[0] != 11 {
		t.Error("reusing pixels changed cached source")
	}
	if len(a.pending) != 0 {
		t.Error("requested pixels already present")
	}
}
