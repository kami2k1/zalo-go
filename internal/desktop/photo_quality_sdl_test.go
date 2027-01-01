package desktop

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// All URLs are resolved in memory. The live opt-in probe supplies only the
// selected photo and never exports a frame or starts a network listener.
func walkPhotoSDL(t *testing.T, m inbox.Message, data map[string][]byte, realPhoto bool) {
	t.Helper()
	walkPhotoWithTimingSDL(t, m, data, realPhoto, false)
}

func walkPhotoWithTimingSDL(t *testing.T, m inbox.Message, data map[string][]byte, realPhoto, earlyClick bool) {
	t.Helper()
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	resetMultiWinTestState(t)
	timelineTestReset(t)
	live, online, local = false, nil, nil
	W, H = 1100, 740
	initSDL(true)
	defer shutdown()
	forceMultiWindowForTest, subWindowHiddenForTest = true, true
	defer func() { closePhoto(); destroyAllSubWindows() }()
	oldClient, oldPreviews := http.DefaultClient, previews
	defer func() { http.DefaultClient, previews = oldClient, oldPreviews }()
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	defer func() { cancel(); wg.Wait(); online = nil }()
	var calls, blocked atomic.Int32
	hc := &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		raw, ok := data[r.URL.String()]
		if !ok || r.Method != http.MethodGet {
			blocked.Add(1)
			return nil, fmt.Errorf("outside selected image")
		}
		calls.Add(1)
		status := http.StatusOK
		if len(raw) == 0 {
			status = http.StatusGone
		}
		return &http.Response{StatusCode: status, Request: r, Header: make(http.Header), ContentLength: int64(len(raw)), Body: io.NopCloser(bytes.NewReader(raw))}, nil
	})}
	http.DefaultClient = hc
	previews = startImagesWithClient(ctx, &wg, true, hc, nil)
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("456", "Ảnh kiểm thử", 3)
	installGroups(s, 1)
	live, infoOpen, windowHidden, windowMinimized, windowFocused = true, false, false, false, true
	m.ThreadID = "456"
	groups.page = []inbox.Message{m}
	groups.noOlder = true
	var mx, my int
	send := func(e [64]byte) {
		t.Helper()
		var ev [64]byte
		for api.PollEvent(&ev) != 0 {
		}
		if api.PushEvent(&e) != 1 {
			t.Fatal("cannot push SDL event")
		}
		for api.PollEvent(&ev) != 0 {
			if !bytes.Equal(ev[:4], e[:4]) || !bytes.Equal(ev[8:12], e[8:12]) {
				continue
			}
			dirty := false
			if keep, _ := handleLoopEvent(&ev, &mx, &my, &dirty); !keep {
				t.Fatal("unexpected quit")
			}
			return
		}
		t.Fatal("missing SDL input")
	}
	frameChat := func() {
		frame++
		fill(0, 0, W, H, theme.bg)
		groups.drawChat(split(), H-composerH)
	}
	frameChat()
	api.RenderPresent(renderer)
	limit := time.Now().Add(5 * time.Second)
	for !earlyClick && len(previews.pending) > 0 && time.Now().Before(limit) {
		if previews.collect() {
			frameChat()
			api.RenderPresent(renderer)
		}
		time.Sleep(time.Millisecond)
	}
	frameChat()
	var hit cardSubHit
	for _, h := range cardHits {
		if h.action == "photo" {
			hit = h
			break
		}
	}
	if hit.w == 0 || (len(previews.pending) > 0) != earlyClick {
		t.Fatalf("missing photo or stuck preview: hits=%d pending=%d", len(cardHits), len(previews.pending))
	}
	entry, ok := buildPhotoEntry(m, 0)
	if !ok {
		t.Fatal("no photo entry")
	}
	size, _, err := image.DecodeConfig(bytes.NewReader(data[entry.fetchURL(true)]))
	if err != nil {
		size, _, err = image.DecodeConfig(bytes.NewReader(data[entry.stdURL]))
	}
	if err != nil {
		size, _, err = image.DecodeConfig(bytes.NewReader(data[entry.originalURL]))
	}
	if err != nil {
		t.Fatal("fixture has no full-size source")
	}
	if !realPhoto && !earlyClick {
		// The panoramic sample must be centered without vertical stretching.
		im := r4CaptureRect(t, rr(hit.x, hit.y, hit.w, hit.h))
		col := im.Rect.Dx() / 2
		dark := 0
		for y := 0; y < im.Rect.Dy(); y++ {
			c := im.NRGBAAt(col, y)
			if c.B > 150 && c.R < 80 {
				dark++
			}
		}
		expected := im.Rect.Dx() * size.Height / size.Width
		if absInt(dark-expected) > 3 {
			t.Fatalf("panorama rendered height=%d expected=%d in %dx%d", dark, expected, im.Rect.Dx(), im.Rect.Dy())
		}
		if dir := os.Getenv("ZALO_SYNC_PREVIEW_DIR"); dir != "" {
			r4SavePNG(t, filepath.Join(dir, "photo-chat.png"), im)
		}
	}
	api.RenderPresent(renderer)
	online = &network{ctx: ctx, wg: &wg, hidden: knownHiddenState()}
	for _, typ := range []uint32{0x400, 0x401, 0x402} {
		ev := captionMouse(mainWindowID(), typ, hit.x+hit.w/2, hit.y+hit.h/2, currentDPIScale(), 1)
		if typ == 0x400 {
			ev[16], ev[18] = 0, 0
		}
		send(ev)
	}
	sub := ptvSubWin
	if sub == nil || sub.closing || viewer == nil || !photoOpen() {
		_, over := cardHitAt(hit.x+hit.w/2, hit.y+hit.h/2)
		t.Fatalf("click did not open viewer: active=%v child=%v hit=%v selected=%d people=%d blocked=%v local=%v sheet=%v frame=%d/%d", photoOpen(), sub != nil, over, selected, len(people), selectedBlocked(), m.LocalID != "", sheet != nil, frame, cardHitsFrame)
	}
	sub.hidden, sub.minimized, sub.focused = false, false, true
	if earlyClick && (viewer.waitPreview == "" || viewer.pending != nil) {
		t.Fatal("click while loading did not join the existing preview request")
	}
	limit = time.Now().Add(5 * time.Second)
	for viewer != nil && (viewer.pending != nil || viewer.waitPreview != "") && time.Now().Before(limit) {
		previews.collect()
		pollPhoto()
		time.Sleep(time.Millisecond)
	}
	if viewer == nil || viewer.failed || viewer.full == nil {
		t.Fatal("viewer did not load the full photo")
	}
	if viewer.full.w != size.Width || viewer.full.h != size.Height {
		t.Fatalf("viewer resolution %dx%d expected %dx%d", viewer.full.w, viewer.full.h, size.Width, size.Height)
	}
	drawViewer := func() {
		sub.draw(func() {
			drawPhotoSubWindow(sub)
			if !realPhoto && os.Getenv("ZALO_SYNC_PREVIEW_DIR") != "" {
				r4SavePNG(t, filepath.Join(os.Getenv("ZALO_SYNC_PREVIEW_DIR"), "photo-viewer.png"), r4CaptureRect(t, rr(0, 0, W, H)))
			}
		})
	}
	drawViewer()
	drawn := viewer.lastMediaRect
	if drawn.Empty() || drawn.Dx() > size.Width || drawn.Dy() > size.Height {
		t.Fatalf("opening at 100%% changed native size %dx%d to %dx%d", size.Width, size.Height, drawn.Dx(), drawn.Dy())
	}
	t.Logf("viewer source=%dx%d first_draw=%dx%d", size.Width, size.Height, drawn.Dx(), drawn.Dy())
	was := viewer.zoom
	ev := captionMouse(sub.windowID, 0x400, sub.w/3, sub.h/2, sub.dpiScale, 0)
	ev[16] = 0
	send(ev)
	wheel := makeMultiWinEvent(0x403, sub.windowID)
	binary.LittleEndian.PutUint32(wheel[20:], 1)
	send(wheel)
	if viewer == nil || viewer.zoom <= was {
		t.Fatal("wheel in photo canvas failed to zoom")
	}
	drawViewer()
	zoom := viewer.zoom
	var nativePixels *image.NRGBA
	var firstPixel color.NRGBA
	if t := textures[previews.key(entry.fetchURL(viewer.hdMode))]; t != nil && t.nativeStill {
		nativePixels = t.srcNRGBA
		firstPixel = nativePixels.NRGBAAt(0, 0)
	}
	send(captionMouse(sub.windowID, 0x401, sub.w-22, viewerHeaderH/2, sub.dpiScale, 1))
	if photoOpen() {
		t.Fatal("viewer close button did not return to the main chat")
	}
	if nativePixels != nil && nativePixels.NRGBAAt(0, 0) != firstPixel {
		t.Fatal("closing the viewer cleared a shared preview")
	}
	if earlyClick {
		frameChat()
		im := r4CaptureRect(t, rr(hit.x, hit.y, hit.w, hit.h))
		if pixel := im.NRGBAAt(hit.w/2, hit.h/2); pixel.B < 175 || pixel.R > 80 {
			t.Fatal("photo disappeared from chat after closing the viewer")
		}
	}
	if blocked.Load() != 0 {
		t.Fatalf("unexpected additional media requests=%d", blocked.Load())
	}
	t.Logf("SDL photo preview=%dx%d full=%dx%d zoom=%d->%d closed=true in_memory_GET=%d", hit.w, hit.h, size.Width, size.Height, was, zoom, calls.Load())
	if !realPhoto {
		want := int32(1)
		if len(data[entry.fetchURL(true)]) == 0 {
			want++ // HD unavailable, fall back to the normal source once.
		}
		if calls.Load() != want {
			t.Errorf("full-size static preview downloaded again: got %d requests, want %d", calls.Load(), want)
		}
	}
}

func TestPhotoViewportClickZoomCloseSDL(t *testing.T) {
	var buf bytes.Buffer
	src := image.NewNRGBA(image.Rect(0, 0, 994, 187))
	for y := 0; y < 187; y++ {
		for x := 0; x < 994; x++ {
			c := color.NRGBA{R: 20, G: 90, B: 200, A: 255}
			if (x < 400 || x > 600) && y > 30 && y < 150 && (x/5+y/12)%2 == 0 {
				c = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
			}
			src.SetNRGBA(x, y, c)
		}
	}
	if e := png.Encode(&buf, src); e != nil {
		t.Fatal(e)
	}
	t.Run("whileLoading", func(t *testing.T) {
		const link = "https://photo.zadn.vn/photo.png"
		m := syntheticCard(model.MsgTypePhoto, `{"href":"https://photo.zadn.vn/photo.png","hdUrl":"https://photo.zadn.vn/photo.png","width":994,"height":187}`)
		m.Self, m.At = true, time.Now().UnixMilli()
		walkPhotoWithTimingSDL(t, m, map[string][]byte{link: buf.Bytes()}, false, true)
	})
	for _, expired := range []bool{false, true} {
		t.Run(fmt.Sprintf("expiredHD=%v", expired), func(t *testing.T) {
			const std = "https://photo.zadn.vn/photo.png"
			const hd = "https://photo.zadn.vn/hd.png"
			const thumb = "https://photo.zadn.vn/small.png"
			raw := buf.Bytes()
			if expired {
				raw = nil
			}
			m := syntheticCard(model.MsgTypePhoto, `{"href":"https://photo.zadn.vn/photo.png","hdUrl":"https://photo.zadn.vn/hd.png","thumb":"https://photo.zadn.vn/small.png","width":994,"height":187}`)
			m.Self, m.At = true, time.Now().UnixMilli()
			walkPhotoSDL(t, m, map[string][]byte{std: buf.Bytes(), hd: raw, thumb: makeSolidPNG(t, 120, 22, color.NRGBA{G: 255, A: 255})}, false)
		})
	}
}
