package desktop

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestPhotoRoundedTexturesStableSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	timelineTestReset(t)
	resetUITestState(t)
	W, H = 1040, 920
	live, local, online = false, nil, nil
	initSDL(true)
	defer shutdown()
	src := image.NewNRGBA(image.Rect(0, 0, 840, 420))
	const count = 57
	var previous map[key]*tex
	recreated := 0
	for i := 0; i < 6; i++ {
		frame++
		evict()
		start := time.Now()
		drawRoundedNRGBA("mock:full", src, 0, 0, 640, 350, 6, 6, 6, 6, true)
		for j := 0; j < count-1; j++ {
			drawRoundedNRGBA(fmt.Sprintf("mock:%d", j), src, j%10*92, 360+j/10*92, 90, 90, 6, 6, 6, 6, true)
		}
		api.RenderPresent(renderer)
		next := make(map[key]*tex)
		for k, tx := range textures {
			if k.typ == roundedMediaTexType && tx.frame == frame {
				if i > 0 && previous[k] != tx {
					recreated++
				}
				next[k] = tx
			}
		}
		previous = next
		t.Logf("frame=%d kept=%d/%d recreated_total=%d draw=%s", i, len(next), count, recreated, time.Since(start))
	}
	if len(previous) != count || recreated != 0 {
		t.Errorf("visible textures churned: retained=%d/%d, re-created=%d", len(previous), count, recreated)
	}
	for i := 0; i < 4; i++ {
		frame++
		evict()
	}
	remaining := 0
	for k := range textures {
		if k.typ == roundedMediaTexType {
			remaining++
		}
	}
	if remaining > roundedMediaMaxTexEntries {
		t.Errorf("idle textures not trimmed: %d", remaining)
	}
	// Same URL and geometry, but a higher-resolution source has arrived.
	k := key{typ: 7, val: "mock:same"}
	for i, c := range []color.NRGBA{{R: 225, A: 255}, {B: 225, A: 255}} {
		frame++
		evict()
		img := image.NewNRGBA(image.Rect(0, 0, 96*(i+1), 96*(i+1)))
		for j := 0; j < len(img.Pix); j += 4 {
			img.Pix[j], img.Pix[j+2], img.Pix[j+3] = c.R, c.B, c.A
		}
		tx := upload(k, img)
		drawRoundedTex(tx, 0, 0, 90, 90, 6, 6, 6, 6, true)
		got := r4CaptureRect(t, rr(0, 0, 90, 90)).NRGBAAt(45, 45)
		if got.R != c.R || got.B != c.B {
			t.Fatalf("retained old photo pixels after replacement: %v, want %v", got, c)
		}
	}
}

// Exercise worker queue, clipping, render uploads and the actual final pixels.
// The number of messages deliberately exceeds the queue and retention limits.
func TestPhotoAlbumFrameStaysCompleteSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	timelineTestReset(t)
	resetUITestState(t)
	W, H = 1050, 820
	live, local, online = false, nil, nil
	initSDL(true)
	defer shutdown()
	prev, oldPref := previews, settingsUI.prefs.PreloadImages
	settingsUI.prefs.PreloadImages = false
	defer func() { previews, settingsUI.prefs.PreloadImages = prev, oldPref }()
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	defer func() { cancel(); wg.Wait() }()
	var mu sync.Mutex
	counts := make(map[string]int)
	var imgs [4][]byte
	for i := range imgs {
		imgs[i] = makeSolidPNG(t, 720, 720, color.NRGBA{R: 20, G: uint8(60 + 42*i), B: 204, A: 255})
	}
	sources := make(map[string]int)
	messages := make([]inbox.Message, 112)
	for i := range messages {
		messages[i] = syntheticAlbumPhoto(fmt.Sprint(i+1), "album", i, len(messages), 720, 720, true, "", false, false)
		sources[messages[i].Card().URL] = i % len(imgs)
	}
	hc := &http.Client{Transport: fakeTransport(func(req *http.Request) (*http.Response, error) {
		link := req.URL.String()
		mu.Lock()
		counts[link]++
		mu.Unlock()
		idx, ok := sources[link]
		if !ok {
			return nil, fmt.Errorf("unexpected rendition")
		}
		return &http.Response{StatusCode: 200, Request: req, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(imgs[idx]))}, nil
	})}
	previews = startImagesWithClient(ctx, &wg, true, hc, nil)
	v := albumPresentation(messages, len(messages), 448)
	const left, top, height = 12, 16, 670
	seen := make(map[string]bool)
	for phase, offset := range []int{0, 183, 366, 183, 0} {
		visible := map[string]bool{}
		wanted := 0
		for _, tile := range v.albumTiles {
			if tile.y-offset < height && tile.y+tile.h > offset {
				visible[tile.card.URL] = true
				seen[tile.card.URL] = true
				wanted++
			}
		}
		if wanted <= previewTextureLimit || wanted >= len(messages) {
			t.Fatalf("fixture does not stress visible set: %d", wanted)
		}
		ready := map[string]bool{}
		frames := 0
		stable := 0
		for deadline := time.Now().Add(12 * time.Second); time.Now().Before(deadline); {
			previews.collect()
			frame++
			evict()
			fill(0, 0, W, H, theme.bg)
			clip(left, top, v.w, height)
			v.preparePreview()
			v.drawAlbum(left, top-offset, v.w, cardColors())
			unclip()
			for _, tile := range v.albumTiles {
				link := tile.card.URL
				if !visible[link] {
					continue
				}
				if tile.preview != nil {
					t.Fatal("album layout retained a renderer-specific texture")
				}
				if tx := textures[previews.key(link)]; tx != nil && tx.frame == frame {
					if tx.w > 256 || tx.h > 256 {
						t.Fatal("small tile decoded at full size")
					}
					ready[link] = true
				} else if ready[link] {
					t.Fatalf("tile disappeared in phase %d, frame %d", phase, frames)
				}
			}
			frames++
			if len(ready) == wanted && len(previews.pending) == 0 {
				stable++
			}
			if stable == 7 {
				im := r4CaptureRect(t, rr(left, top, v.w, height))
				for i, tile := range v.albumTiles {
					x, y := tile.x+tile.w/2, tile.y+tile.h/2-offset
					if y < 0 || y >= height {
						continue
					}
					c := im.NRGBAAt(x, y)
					if absInt(int(c.G)-(60+42*(i%len(imgs)))) > 4 || c.B < 198 {
						t.Fatalf("wrong frame pixels in tile %d: %v", i, c)
					}
				}
				if folder := os.Getenv("ZALO_SYNC_PREVIEW_DIR"); folder != "" {
					r4SavePNG(t, filepath.Join(folder, fmt.Sprintf("album-frame-%d.png", phase)), im)
				}
			}
			api.RenderPresent(renderer)
			if stable >= 7 {
				break
			}
			time.Sleep(2 * time.Millisecond)
		}
		if stable < 7 {
			t.Fatalf("album failed to settle in phase %d: shown=%d/%d", phase, len(ready), wanted)
		}
		mu.Lock()
		for link, count := range counts {
			if !seen[link] || count != 1 {
				mu.Unlock()
				t.Fatalf("offscreen or duplicate download, phase %d count=%d", phase, count)
			}
		}
		total := len(counts)
		mu.Unlock()
		t.Logf("phase=%d album=%d visible=%d unique_GET=%d stable_frames=%d", phase, len(messages), wanted, total, stable)
	}
}

func TestPhotoViewerRailReusesCachedOrPendingSource(t *testing.T) {
	a := photoTestCache(t)
	e := photoEntry{thumb: "https://photo.zadn.vn/thumb.png", stdURL: "https://photo.zadn.vn/standard.png", hdURL: "https://photo.zadn.vn/full.png"}
	v := &photoViewer{sample: -1}
	cached := &tex{w: 425, h: 192}
	textures[a.key(e.hdURL)] = cached
	if v.railPreview(e) != cached || len(a.want) != 0 {
		t.Fatal("rail downloaded over an available rendition")
	}
	delete(textures, a.key(e.hdURL))
	for range 8 {
		v.railPreview(e)
	}
	if len(a.want) != 1 || (<-a.want).url != e.thumb {
		t.Fatal("rail downloaded multiple renditions")
	}
	v.entry = photoEntry{thumb: e.stdURL, stdURL: e.stdURL}
	v.link = e.stdURL
	v.pending = make(chan viewerFetchResult)
	v.stagePreview()
	v.railPreview(v.entry)
	if len(a.want) != 0 {
		t.Fatal("rail or stage duplicated an active download")
	}
}

func TestPhotoViewportLibraryOnlySchedulesVisibleTilesSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	resetUITestState(t)
	timelineTestReset(t)
	W, H = 1000, 760
	live = false
	initSDL(true)
	defer shutdown()
	old := previews
	defer func() { previews = old }()
	previews = &avatarCache{media: true, want: make(chan avatarRequest, 400)}
	var rp rightPanelState
	const top, height, size = 100, 440, 98
	want := 0
	frame++
	clip(0, top, 360, height)
	for i := 0; i < 300; i++ {
		y := top + 106*(i/3) - 867
		m := syntheticAlbumPhoto(fmt.Sprint(i+1), "library", i, 300, 1920, 1080, true, "", false, false)
		rp.drawMediaTile(8+(i%3)*106, y, size, m, false, false, top, height, nil, nil)
		if y+size > top && y < top+height {
			want++
		}
	}
	unclip()
	api.RenderPresent(renderer)
	if len(previews.pending) != want {
		t.Fatalf("media library scheduled %d images for %d visible tiles", len(previews.pending), want)
	}
	for len(previews.want) > 0 {
		req := <-previews.want
		if req.previewSide <= 0 || req.previewSide > 256 {
			t.Fatalf("unbounded %d px sidebar request", req.previewSide)
		}
	}
	t.Logf("library=300 visible=%d downloads=%d", want, len(previews.pending))
}

func TestPhotoActiveChildPaintUsesIndependentClock(t *testing.T) {
	a := photoTestCache(t)
	wasSub := activePaintSub
	defer func() { activePaintSub = wasSub }()
	sub := &sdlSubWindow{frame: 4}
	const link = "https://photo.zadn.vn/child.png"
	parentFrame := frame
	activePaintSub, frame = sub, sub.frame
	previewTexture(link)
	activePaintSub, frame = wasSub, parentFrame
	if !a.previewVisible(link) {
		t.Fatal("child image dropped when renderer changed")
	}
	frame += 100
	if !a.previewVisible(link) {
		t.Fatal("redrawing main invalidated visible child")
	}
	sub.frame++
	if a.previewVisible(link) {
		t.Fatal("child no longer uses this image")
	}
	a.clear()
	if len(a.previewViews) > 0 {
		t.Fatal("profile switch kept child references")
	}
}

func TestPhotoFallbackFlagAndNestedSources(t *testing.T) {
	rawParams := syntheticCard(model.MsgTypePhoto, `{"href":"https://photo.zadn.vn/normal.png","params":"https://photo.zadn.vn/original.png"}`).Card()
	if rawParams.HDURL != "https://photo.zadn.vn/original.png" || rawParams.URL != "https://photo.zadn.vn/normal.png" {
		t.Fatal("direct media link in params did not survive import")
	}
	grouped := syntheticCard(inbox.MsgTypePhotoGroup, `{"items":[{"href":"https://photo.zadn.vn/normal.png","params":"https://photo.zadn.vn/original.png"},{"href":"https://photo.zadn.vn/another.png","params":"file:///unsafe"}]}`).Card()
	if len(grouped.Items) != 2 || grouped.Items[0].HDURL != rawParams.HDURL || grouped.Items[1].HDURL != "" {
		t.Fatal("album ignored a direct HD link or accepted a local URL from a message")
	}
	m := syntheticCard(model.MsgTypePhoto, `{"hd":1,"href":"https://photo.zadn.vn/standard.png","params":{"hdUrl":"https://photo.zadn.vn/full.png"}}`)
	c := m.Card()
	if c.HDURL != "https://photo.zadn.vn/full.png" || c.URL != "https://photo.zadn.vn/standard.png" {
		t.Fatal("numeric hd flag hid a real source")
	}
	m = syntheticCard(model.MsgTypePhoto, `{"hd":true,"href":"https://photo.zadn.vn/standard.png"}`)
	if m.Card().HDURL != "" {
		t.Fatal("a boolean flag is not an HD source")
	}
}
