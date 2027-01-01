package desktop

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
)

// gifTestMakeAnimated creates a valid synthetic multi-frame GIF with exact
// per-frame solid colors, sub-rectangles, delays (centiseconds), disposals,
// and loop count.
func gifTestMakeAnimated(t *testing.T, w, h int, frames []gifTestFrameSpec, loopCount int) []byte {
	t.Helper()
	g := &gif.GIF{
		Config:    image.Config{Width: w, Height: h},
		LoopCount: loopCount,
	}
	for _, spec := range frames {
		rect := spec.rect
		if rect.Empty() {
			rect = image.Rect(0, 0, w, h)
		}
		pal := color.Palette{
			color.NRGBA{0, 0, 0, 0}, // index 0: transparent
			spec.col,
		}
		img := image.NewPaletted(rect, pal)
		if !spec.transparent {
			for y := rect.Min.Y; y < rect.Max.Y; y++ {
				for x := rect.Min.X; x < rect.Max.X; x++ {
					img.SetColorIndex(x, y, 1)
				}
			}
		}
		g.Image = append(g.Image, img)
		g.Delay = append(g.Delay, spec.delay)
		g.Disposal = append(g.Disposal, spec.disposal)
	}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, g); err != nil {
		t.Fatalf("encode synthetic GIF: %v", err)
	}
	return buf.Bytes()
}

type gifTestFrameSpec struct {
	col         color.NRGBA
	rect        image.Rectangle
	delay       int
	disposal    byte
	transparent bool
}

func gifTestSimpleBytes(t *testing.T, w, h, frameCount, delay int) []byte {
	t.Helper()
	specs := make([]gifTestFrameSpec, frameCount)
	for i := range frameCount {
		specs[i] = gifTestFrameSpec{
			col:      color.NRGBA{R: uint8(40 + i*50), G: uint8(100 + i*20), B: uint8(200 - i*30), A: 255},
			delay:    delay,
			disposal: gif.DisposalNone,
		}
	}
	return gifTestMakeAnimated(t, w, h, specs, 0)
}

func gifTestJSON(items ...map[string]any) json.RawMessage {
	raw, _ := json.Marshal(map[string]any{"data_list": items})
	return raw
}

func gifTestItemPayload(id, title string, w, h int) map[string]any {
	return map[string]any{
		"id":    id,
		"title": title,
		"original": map[string]any{
			"url":    "https://media1.giphy.com/media/" + id + "/giphy.gif",
			"width":  w,
			"height": h,
		},
		"normal": map[string]any{
			"url":    "https://media1.giphy.com/media/" + id + "/200w.gif",
			"width":  200,
			"height": max(1, 200*h/max(1, w)),
		},
		"preview": map[string]any{
			"url":    "https://media1.giphy.com/media/" + id + "/200w_s.gif",
			"width":  200,
			"height": max(1, 200*h/max(1, w)),
		},
	}
}

type gifTestMockService struct {
	mu           sync.Mutex
	searchFn     func(ctx context.Context, keyword string, page, count int) (json.RawMessage, error)
	trendingFn   func(ctx context.Context, page, count int) (json.RawMessage, error)
	categoriesFn func(ctx context.Context) (json.RawMessage, error)
	gifsFn       func(ctx context.Context, categoryID string, page, count int) (json.RawMessage, error)
	dictsFn      func(ctx context.Context) (json.RawMessage, error)
	gifsByDictFn func(ctx context.Context, dictID string, page, count int) (json.RawMessage, error)
	calls        []string
}

func (m *gifTestMockService) record(c string) {
	m.mu.Lock()
	m.calls = append(m.calls, c)
	m.mu.Unlock()
}

func (m *gifTestMockService) GiphyTrending(ctx context.Context, page, count int) (json.RawMessage, error) {
	m.record("trending")
	if m.trendingFn != nil {
		return m.trendingFn(ctx, page, count)
	}
	return gifTestJSON(gifTestItemPayload("trend1", "Trending 1", 320, 240)), nil
}

func (m *gifTestMockService) GiphySearch(ctx context.Context, keyword string, page, count int) (json.RawMessage, error) {
	m.record("search:" + keyword)
	if m.searchFn != nil {
		return m.searchFn(ctx, keyword, page, count)
	}
	return gifTestJSON(gifTestItemPayload("srch-"+keyword, "Result "+keyword, 300, 200)), nil
}

func (m *gifTestMockService) GiphyCategories(ctx context.Context) (json.RawMessage, error) {
	m.record("categories")
	if m.categoriesFn != nil {
		return m.categoriesFn(ctx)
	}
	raw, _ := json.Marshal(map[string]any{
		"data_list": []map[string]any{
			{"id": "10", "name": "Hài hước"},
			{"id": "20", "name": "Cảm xúc"},
		},
	})
	return raw, nil
}

func (m *gifTestMockService) GiphyGIFs(ctx context.Context, categoryID string, page, count int) (json.RawMessage, error) {
	m.record("cate:" + categoryID)
	if m.gifsFn != nil {
		return m.gifsFn(ctx, categoryID, page, count)
	}
	return gifTestJSON(gifTestItemPayload("cate-"+categoryID, "Cate "+categoryID, 280, 200)), nil
}

func (m *gifTestMockService) GiphyDicts(ctx context.Context) (json.RawMessage, error) {
	m.record("dicts")
	if m.dictsFn != nil {
		return m.dictsFn(ctx)
	}
	raw, _ := json.Marshal(map[string]any{
		"data_list": []map[string]any{
			{"dic_id": "99", "name": "Chào buổi sáng"},
		},
	})
	return raw, nil
}

func (m *gifTestMockService) GiphyGIFsByDict(ctx context.Context, dictID string, page, count int) (json.RawMessage, error) {
	m.record("dict:" + dictID)
	if m.gifsByDictFn != nil {
		return m.gifsByDictFn(ctx, dictID, page, count)
	}
	return gifTestJSON(gifTestItemPayload("dict-"+dictID, "Dict "+dictID, 250, 250)), nil
}

type gifTestTexTracker struct {
	mu             sync.Mutex
	nextID         uintptr
	live           map[uintptr]bool
	creates        int
	updates        int
	destroys       int
	doubleDestroys int
	offThreadCalls int
	inWorker       *atomic.Bool
}

func newGIFTestTexTracker(inWorker *atomic.Bool) (*gifTestTexTracker, gifTextureOps) {
	tr := &gifTestTexTracker{
		live:     map[uintptr]bool{},
		inWorker: inWorker,
	}
	ops := gifTextureOps{
		create: func(im *image.NRGBA) *tex {
			tr.mu.Lock()
			defer tr.mu.Unlock()
			if tr.inWorker != nil && tr.inWorker.Load() {
				tr.offThreadCalls++
			}
			if im == nil {
				return nil
			}
			tr.nextID++
			id := tr.nextID
			tr.live[id] = true
			tr.creates++
			w, h := im.Rect.Dx(), im.Rect.Dy()
			return &tex{id: id, w: w, h: h, src: rr(0, 0, w, h)}
		},
		update: func(t *tex, im *image.NRGBA) bool {
			tr.mu.Lock()
			defer tr.mu.Unlock()
			if tr.inWorker != nil && tr.inWorker.Load() {
				tr.offThreadCalls++
			}
			if t == nil || !tr.live[t.id] {
				return false
			}
			tr.updates++
			return true
		},
		destroy: func(t *tex) {
			tr.mu.Lock()
			defer tr.mu.Unlock()
			if tr.inWorker != nil && tr.inWorker.Load() {
				tr.offThreadCalls++
			}
			if t == nil || t.id == 0 {
				return
			}
			if !tr.live[t.id] {
				tr.doubleDestroys++
				return
			}
			delete(tr.live, t.id)
			t.id = 0
			tr.destroys++
		},
	}
	return tr, ops
}

func gifTestWait(t *testing.T, timeout time.Duration, cond func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal(msg)
}

func TestGIFOutOfOrderSearchCancellation(t *testing.T) {
	catStarted := make(chan struct{}, 1)
	catCancelled := make(chan struct{}, 1)
	releaseCat := make(chan struct{})
	releaseDog := make(chan struct{})

	svc := &gifTestMockService{
		searchFn: func(ctx context.Context, keyword string, page, count int) (json.RawMessage, error) {
			switch keyword {
			case "cat":
				select {
				case catStarted <- struct{}{}:
				default:
				}
				// Wait for cancellation signal, then deliberately still return a late
				// payload (simulating HTTP completing just as cancel raced).
				select {
				case <-ctx.Done():
					select {
					case catCancelled <- struct{}{}:
					default:
					}
				case <-time.After(2 * time.Second):
				}
				<-releaseCat
				return gifTestJSON(gifTestItemPayload("cat-old", "Stale Cat", 300, 200)), nil
			case "dog":
				<-releaseDog
				return gifTestJSON(gifTestItemPayload("dog-new", "Fresh Dog", 480, 270)), nil
			default:
				return gifTestJSON(), nil
			}
		},
	}

	var wg sync.WaitGroup
	ctrl := newGIFPickerController(svc, t.Context(), &wg, "acc-1")
	defer func() {
		ctrl.close()
		wg.Wait()
	}()

	// 1. Fire slow search "cat" (gen=1).
	ctrl.searchNow("cat")
	select {
	case <-catStarted:
	case <-time.After(time.Second):
		t.Fatal("cat search never started")
	}

	// 2. Fire newer search "dog" (gen=2) while "cat" is still in flight.
	ctrl.searchNow("dog")
	select {
	case <-catCancelled:
	case <-time.After(time.Second):
		t.Fatal("previous search context was NOT cancelled when newer query started")
	}
	if ctrl.cancelledCount == 0 {
		t.Fatal("expected cancelledCount > 0")
	}

	// 3. Complete "dog" FIRST and poll.
	close(releaseDog)
	gifTestWait(t, time.Second, func() bool {
		ctrl.poll(time.Now())
		return !ctrl.loading && len(ctrl.items) == 1
	}, "dog results never arrived")
	if ctrl.items[0].ID != "dog-new" || ctrl.items[0].Width != 480 || ctrl.items[0].Height != 270 {
		t.Fatalf("unexpected dog item: %+v", ctrl.items[0])
	}

	// 4. Now release late out-of-order "cat" response and ensure it NEVER overwrites "dog".
	close(releaseCat)
	gifTestWait(t, time.Second, func() bool {
		ctrl.poll(time.Now())
		return ctrl.staleDropped >= 1
	}, "stale cat response was not drained and dropped")

	if len(ctrl.items) != 1 || ctrl.items[0].ID != "dog-new" {
		t.Fatalf("stale out-of-order search overwrote newer results: %+v", ctrl.items)
	}

	// 5. Verify live debounce typing + clearing search cancels pending search and restores trending.
	now := time.Unix(1_700_000_000, 0)
	ctrl.trendingCache = []gifItem{{
		ID:       "trend-cached",
		Title:    "Cached Trend",
		Original: "https://media1.giphy.com/media/trend/giphy.gif",
		Thumb:    "https://media1.giphy.com/media/trend/200w.gif",
		Width:    240,
		Height:   180,
	}}
	ctrl.trendingRawCount = 1
	ctrl.setSearchInput("late-typing", now)
	if !ctrl.pendingSearch || !ctrl.loading {
		t.Fatal("expected pending debounced search")
	}
	// Clear before debounce fires: must restore trending immediately and never search.
	ctrl.setSearchInput("", now.Add(50*time.Millisecond))
	ctrl.poll(now.Add(500 * time.Millisecond))
	if ctrl.mode != gifModeTrending || len(ctrl.items) != 1 || ctrl.items[0].ID != "trend-cached" {
		t.Fatalf("clearing search did not cleanly restore trending: mode=%v items=%+v", ctrl.mode, ctrl.items)
	}
}

func TestGIFFrameTimingAndDisposal(t *testing.T) {
	red := color.NRGBA{255, 0, 0, 255}
	green := color.NRGBA{0, 255, 0, 255}
	blue := color.NRGBA{0, 0, 255, 255}
	yellow := color.NRGBA{255, 255, 0, 255}

	// Subtest 1: Frame delay accuracy (including browser/Zalo PC 100ms floor for delay < 2).
	t.Run("DelayAccuracyAndNoCatchupBurst", func(t *testing.T) {
		raw := gifTestMakeAnimated(t, 8, 8, []gifTestFrameSpec{
			{col: red, delay: 5, disposal: gif.DisposalNone},     // 50ms
			{col: green, delay: 1, disposal: gif.DisposalNone},   // <2 -> 100ms
			{col: blue, delay: 0, disposal: gif.DisposalNone},    // <2 -> 100ms
			{col: yellow, delay: 20, disposal: gif.DisposalNone}, // 200ms
		}, 0)
		if !playableGIF(raw) {
			t.Fatal("valid animated GIF rejected")
		}
		g, err := gif.DecodeAll(bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		t0 := time.Unix(1_700_000_000, 0)
		p := newGIFPlayerFromGIF(g, t0)
		if p == nil || p.frameIndex() != 0 || p.canvas.NRGBAAt(0, 0) != red {
			t.Fatalf("initial frame 0 mismatch: frame=%d col=%v", p.frameIndex(), p.canvas.NRGBAAt(0, 0))
		}
		// 49ms: must stay on frame 0.
		if p.advance(t0.Add(49 * time.Millisecond)) {
			t.Fatal("advanced too early at 49ms")
		}
		// 50ms: advances to frame 1 (green, delay 1 -> floored to 100ms).
		if !p.advance(t0.Add(50*time.Millisecond)) || p.frameIndex() != 1 || p.canvas.NRGBAAt(0, 0) != green {
			t.Fatalf("expected frame 1 at 50ms: frame=%d col=%v", p.frameIndex(), p.canvas.NRGBAAt(0, 0))
		}
		// 149ms (99ms after frame 1): must stay on frame 1 due to 100ms floor.
		if p.advance(t0.Add(149 * time.Millisecond)) {
			t.Fatal("delay=1 was not floored to 100ms")
		}
		// 150ms: advances to frame 2 (blue, delay 0 -> floored to 100ms).
		if !p.advance(t0.Add(150*time.Millisecond)) || p.frameIndex() != 2 || p.canvas.NRGBAAt(0, 0) != blue {
			t.Fatalf("expected frame 2 at 150ms: frame=%d", p.frameIndex())
		}
		// 249ms: still frame 2.
		if p.advance(t0.Add(249 * time.Millisecond)) {
			t.Fatal("delay=0 was not floored to 100ms")
		}
		// 250ms: advances to frame 3 (yellow, delay 20 -> 200ms).
		if !p.advance(t0.Add(250*time.Millisecond)) || p.frameIndex() != 3 || p.canvas.NRGBAAt(0, 0) != yellow {
			t.Fatalf("expected frame 3 at 250ms: frame=%d", p.frameIndex())
		}
		// Jump clock ahead by 10 seconds: advances ONE frame (loop back to 0) and resets deadline without burst-looping.
		jump := t0.Add(10 * time.Second)
		if !p.advance(jump) || p.frameIndex() != 0 {
			t.Fatalf("expected wrap to frame 0 on jump, got %d", p.frameIndex())
		}
		if p.advance(jump.Add(10 * time.Millisecond)) {
			t.Fatal("burst-advanced after clock jump instead of resetting deadline")
		}
	})

	// Subtest 2: DisposalNone, DisposalBackground, DisposalPrevious pixel accuracy.
	t.Run("DisposalMethods", func(t *testing.T) {
		// Frame 0: full blue canvas (DisposalNone)
		// Frame 1: left half red (DisposalBackground) -> after frame 1, left half cleared to transparent!
		// Frame 2: right half green (DisposalPrevious) -> saves right half (blue), paints green, then restores blue!
		// Frame 3: 1x1 yellow at (0,0) -> (0,0) yellow, (1,0) transparent (from frame 1 bg disposal), (5,0) blue (restored from frame 2 prev disposal)!
		raw := gifTestMakeAnimated(t, 8, 4, []gifTestFrameSpec{
			{col: blue, rect: image.Rect(0, 0, 8, 4), delay: 5, disposal: gif.DisposalNone},
			{col: red, rect: image.Rect(0, 0, 4, 4), delay: 5, disposal: gif.DisposalBackground},
			{col: green, rect: image.Rect(4, 0, 8, 4), delay: 5, disposal: gif.DisposalPrevious},
			{col: yellow, rect: image.Rect(0, 0, 1, 1), delay: 5, disposal: gif.DisposalNone},
		}, 0)
		g, err := gif.DecodeAll(bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		t0 := time.Unix(1_700_000_000, 0)
		p := newGIFPlayerFromGIF(g, t0)
		if p.canvas.NRGBAAt(1, 0) != blue || p.canvas.NRGBAAt(5, 0) != blue {
			t.Fatal("frame 0 blue canvas wrong")
		}
		// Frame 1: left red, right still blue.
		p.advance(t0.Add(50 * time.Millisecond))
		if p.canvas.NRGBAAt(1, 0) != red || p.canvas.NRGBAAt(5, 0) != blue {
			t.Fatalf("frame 1 wrong: left=%v right=%v", p.canvas.NRGBAAt(1, 0), p.canvas.NRGBAAt(5, 0))
		}
		// Frame 2: left disposed to transparent, right painted green (previous blue saved in restore).
		p.advance(t0.Add(100 * time.Millisecond))
		if p.canvas.NRGBAAt(1, 0).A != 0 || p.canvas.NRGBAAt(5, 0) != green {
			t.Fatalf("frame 2 disposal background failed: left=%v right=%v", p.canvas.NRGBAAt(1, 0), p.canvas.NRGBAAt(5, 0))
		}
		// Frame 3: right half restored back to blue by DisposalPrevious, (0,0) painted yellow, (1,0) still transparent.
		p.advance(t0.Add(150 * time.Millisecond))
		if p.canvas.NRGBAAt(0, 0) != yellow || p.canvas.NRGBAAt(1, 0).A != 0 || p.canvas.NRGBAAt(5, 0) != blue {
			t.Fatalf("frame 3 disposal previous failed: (0,0)=%v (1,0)=%v (5,0)=%v",
				p.canvas.NRGBAAt(0, 0), p.canvas.NRGBAAt(1, 0), p.canvas.NRGBAAt(5, 0))
		}
	})

	// Subtest 3: LoopCount semantics (-1 play once, >0 finite loops, toggle replays ended GIF).
	t.Run("LoopCountPlayOnceAndReplay", func(t *testing.T) {
		raw := gifTestMakeAnimated(t, 4, 4, []gifTestFrameSpec{
			{col: red, delay: 5},
			{col: green, delay: 5},
		}, -1)
		g, err := gif.DecodeAll(bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		t0 := time.Unix(1_700_000_000, 0)
		p := newGIFPlayerFromGIF(g, t0)
		if !p.advance(t0.Add(50*time.Millisecond)) || p.frameIndex() != 1 {
			t.Fatal("failed to reach frame 1")
		}
		if p.advance(t0.Add(100*time.Millisecond)) || !p.ended {
			t.Fatal("non-looping GIF should end after last frame")
		}
		// Toggle on ended GIF replays cleanly from frame 0.
		p.toggle()
		if p.ended || p.paused || !p.advance(t0.Add(120*time.Millisecond)) || p.frameIndex() != 0 {
			t.Fatalf("toggle failed to replay ended GIF: ended=%v paused=%v frame=%d", p.ended, p.paused, p.frameIndex())
		}
	})
}

func TestGIFViewportOnlyAnimation(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	tr, ops := newGIFTestTexTracker(nil)
	cache := newGIFCache(gifCacheConfig{
		maxBytes:    4 << 20,
		maxEntries:  10,
		maxTextures: 10,
		texOps:      &ops,
		now:         func() time.Time { return now },
	})
	defer cache.destroyAll()

	gifBytes := gifTestSimpleBytes(t, 16, 16, 4, 5) // 50ms per frame
	uVisible := "https://media1.giphy.com/media/vis1/200w.gif"
	uBelow := "https://media1.giphy.com/media/off2/200w.gif"
	uAbove := "https://media1.giphy.com/media/off3/200w.gif"

	e1 := cache.putRaw(uVisible, gifBytes, now)
	e2 := cache.putRaw(uBelow, gifBytes, now)
	e3 := cache.putRaw(uAbove, gifBytes, now)
	if e1.state != gifStateReady || e2.state != gifStateReady || e3.state != gifStateReady {
		t.Fatal("failed to decode test GIFs")
	}

	viewport := gifViewportRect{x: 0, y: 100, w: 340, h: 280}
	// Frame 1: G1 inside viewport, G2 below, G3 above.
	_, vis1 := cache.markVisibleInViewport(uVisible, gifViewportRect{x: 10, y: 120, w: 150, h: 65}, viewport, 1, now)
	_, vis2 := cache.markVisibleInViewport(uBelow, gifViewportRect{x: 10, y: 420, w: 150, h: 65}, viewport, 1, now)
	_, vis3 := cache.markVisibleInViewport(uAbove, gifViewportRect{x: 10, y: 10, w: 150, h: 65}, viewport, 1, now)
	cache.syncVisibility(1, now)
	if !vis1 || vis2 || vis3 {
		t.Fatalf("viewport visibility check wrong: vis1=%v vis2=%v vis3=%v", vis1, vis2, vis3)
	}

	// Advance 3 frame ticks (150ms): ONLY G1 must advance; G2 & G3 must stay frozen at frame 0.
	for step := 1; step <= 3; step++ {
		now = now.Add(50 * time.Millisecond)
		if !cache.tick(now) {
			t.Fatalf("expected visible GIF to tick at step %d", step)
		}
	}
	if e1.player.frameIndex() != 3 {
		t.Fatalf("visible GIF expected frame 3, got %d", e1.player.frameIndex())
	}
	if e2.player.frameIndex() != 0 || e3.player.frameIndex() != 0 {
		t.Fatalf("offscreen GIFs animated while frozen: e2=%d e3=%d", e2.player.frameIndex(), e3.player.frameIndex())
	}
	if tr.updates != 3 {
		t.Fatalf("expected exactly 3 texture uploads (only visible GIF), got %d", tr.updates)
	}

	// Frame 2: Scroll down so G1 leaves viewport and G2 enters viewport.
	now = now.Add(20 * time.Millisecond)
	_, vis1 = cache.markVisibleInViewport(uVisible, gifViewportRect{x: 10, y: 0, w: 150, h: 65}, viewport, 2, now)
	_, vis2 = cache.markVisibleInViewport(uBelow, gifViewportRect{x: 10, y: 200, w: 150, h: 65}, viewport, 2, now)
	cache.syncVisibility(2, now)
	if vis1 || !vis2 {
		t.Fatalf("scroll visibility transition failed: vis1=%v vis2=%v", vis1, vis2)
	}

	// Tick 100ms (2 frames of 50ms each): G1 stays frozen at frame 3, G2 advances smoothly 0 -> 1 -> 2!
	for range 2 {
		now = now.Add(50 * time.Millisecond)
		cache.tick(now)
	}
	if e1.player.frameIndex() != 3 {
		t.Fatalf("scrolled-offscreen GIF kept animating: got frame %d", e1.player.frameIndex())
	}
	if e2.player.frameIndex() != 2 {
		t.Fatalf("newly visible GIF expected frame 2 after 100ms, got %d", e2.player.frameIndex())
	}
	if tr.updates != 5 {
		t.Fatalf("expected 5 total texture uploads (3 for G1 + 2 for G2), got %d", tr.updates)
	}

	// Frame 3: Scroll G1 back into viewport; it must resume cleanly from frame 3.
	_, vis1 = cache.markVisibleInViewport(uVisible, gifViewportRect{x: 10, y: 140, w: 150, h: 65}, viewport, 3, now)
	cache.syncVisibility(3, now)
	if !vis1 {
		t.Fatal("G1 did not re-enter viewport")
	}
	now = now.Add(50 * time.Millisecond)
	if !cache.tick(now) || e1.player.frameIndex() != 0 {
		t.Fatalf("G1 failed to resume smoothly from frame 3 -> 0: got %d", e1.player.frameIndex())
	}
}

func TestGIFPauseResumeAndVisibilityIndependence(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	_, ops := newGIFTestTexTracker(nil)
	cache := newGIFCache(gifCacheConfig{
		maxBytes:    4 << 20,
		maxEntries:  8,
		maxTextures: 8,
		texOps:      &ops,
		now:         func() time.Time { return now },
	})
	defer cache.destroyAll()

	url := "https://media2.giphy.com/media/pause1/200w.gif"
	e := cache.putRaw(url, gifTestSimpleBytes(t, 12, 12, 4, 5), now)
	cache.markVisible(url, 1, now)
	cache.syncVisibility(1, now)

	// Advance once while playing.
	now = now.Add(50 * time.Millisecond)
	if !cache.tick(now) || e.player.frameIndex() != 1 {
		t.Fatalf("expected frame 1 while playing, got %d", e.player.frameIndex())
	}

	// Pause via togglePause.
	if !cache.togglePause(url) || !cache.isPaused(url) || cache.hasActiveVisible() {
		t.Fatal("pause toggle did not pause visible GIF")
	}
	now = now.Add(200 * time.Millisecond)
	if cache.tick(now) || e.player.frameIndex() != 1 {
		t.Fatalf("paused GIF advanced to frame %d", e.player.frameIndex())
	}

	// Scroll offscreen and back onscreen while paused: must REMAIN paused!
	cache.syncVisibility(2, now)
	cache.markVisible(url, 3, now)
	cache.syncVisibility(3, now)
	now = now.Add(200 * time.Millisecond)
	if cache.tick(now) || !cache.isPaused(url) || e.player.frameIndex() != 1 {
		t.Fatal("scrolling back onscreen overrode user pause state")
	}

	// Resume via togglePause: immediately advances on next tick.
	cache.togglePause(url)
	if cache.isPaused(url) || !cache.hasActiveVisible() {
		t.Fatal("resume toggle did not reactivate visible GIF")
	}
	if !cache.tick(now) || e.player.frameIndex() != 2 {
		t.Fatalf("resumed GIF expected frame 2, got %d", e.player.frameIndex())
	}
}

func TestGIFCorruptAndBombGuard(t *testing.T) {
	// Helper to craft a raw GIF header + N synthetic descriptors without LZW decoding.
	makeRawHeader := func(w, h uint16, frameCount int, dx, dy uint16, lzwMin byte, trailer bool) []byte {
		var b bytes.Buffer
		b.WriteString("GIF89a")
		var lsd [7]byte
		binary.LittleEndian.PutUint16(lsd[0:], w)
		binary.LittleEndian.PutUint16(lsd[2:], h)
		lsd[4] = 0 // no GCT
		b.Write(lsd[:])
		for range frameCount {
			b.WriteByte(0x2c)
			var desc [9]byte
			binary.LittleEndian.PutUint16(desc[4:], dx)
			binary.LittleEndian.PutUint16(desc[6:], dy)
			b.Write(desc[:])
			b.WriteByte(lzwMin)
			b.WriteByte(0x00) // empty sub-block terminator
		}
		if trailer {
			b.WriteByte(0x3b)
		}
		return b.Bytes()
	}

	badCases := []struct {
		name string
		data []byte
	}{
		{"empty", nil},
		{"short", []byte("GIF89a")},
		{"bad-magic", []byte("GIF99a1234567890")},
		{"random-garbage", []byte("not a gif image at all")},
		{"zero-dim", makeRawHeader(0, 10, 2, 1, 1, 2, true)},
		{"too-wide", makeRawHeader(4096, 10, 2, 10, 10, 2, true)},
		{"too-many-pixels", makeRawHeader(2000, 1500, 2, 10, 10, 2, true)},
		{"out-of-bounds-frame", makeRawHeader(16, 16, 2, 32, 16, 2, true)},
		{"too-many-frames", makeRawHeader(16, 16, 305, 16, 16, 2, true)},
		{"total-pixel-bomb", makeRawHeader(1000, 1000, 20, 1000, 1000, 2, true)},
		{"bad-lzw-min-0", makeRawHeader(16, 16, 2, 16, 16, 0, true)},
		{"bad-lzw-min-12", makeRawHeader(16, 16, 2, 16, 16, 12, true)},
		{"missing-trailer", makeRawHeader(16, 16, 2, 16, 16, 2, false)},
		{"truncated-gct", []byte{'G', 'I', 'F', '8', '9', 'a', 8, 0, 8, 0, 0x87, 0, 0, 1, 2}},
		{"truncated-subblock", append(makeRawHeader(8, 8, 1, 8, 8, 2, false), 0x2c, 0, 0, 0, 0, 8, 0, 8, 0, 0, 2, 50, 1, 2)},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			if playableGIF(tc.data) {
				t.Fatalf("corrupt/bomb GIF %q unexpectedly passed playableGIF", tc.name)
			}
			res := loadPhotoResult(tc.data)
			if res.animation != nil {
				t.Fatalf("corrupt/bomb GIF %q produced an animation player", tc.name)
			}
		})
	}

	// Valid GIF89a structure with corrupted LZW payload must not crash and must fail cleanly.
	validBytes := gifTestSimpleBytes(t, 8, 8, 2, 5)
	corruptLZW := append([]byte(nil), validBytes...)
	// Corrupt bytes in the middle of compressed image data while keeping headers intact.
	for i := len(corruptLZW) / 2; i < len(corruptLZW)-2; i++ {
		corruptLZW[i] ^= 0xFF
	}
	cache := newGIFCache(gifCacheConfig{})
	defer cache.destroyAll()
	e := cache.putRaw("https://media1.giphy.com/media/corrupt/200w.gif", corruptLZW, time.Now())
	if e.state != gifStateError || e.player != nil {
		t.Fatalf("corrupt LZW GIF was not guarded: state=%v player=%v", e.state, e.player)
	}

	// Single-frame valid GIF must decode as static image (animation == nil).
	singleFrame := gifTestSimpleBytes(t, 12, 10, 1, 5)
	if playableGIF(singleFrame) {
		t.Fatal("single-frame GIF should not trigger animated player")
	}
	res := loadPhotoResult(singleFrame)
	if res.pixels == nil || res.animation != nil || res.pixels.Rect.Dx() != 12 || res.pixels.Rect.Dy() != 10 {
		t.Fatalf("single-frame GIF static decode failed: %+v", res)
	}

	// Host validation (SSRF / untrusted host rejection).
	for _, bad := range []string{
		"",
		"http://media1.giphy.com/media/abc/giphy.gif",
		"https://evil.example/media/abc/giphy.gif",
		"https://media1.giphy.com:8443/media/abc/giphy.gif",
		"https://user:pass@media1.giphy.com/media/abc/giphy.gif",
		"https://media1.giphy.com/evil/abc.gif",
		"https://media999.giphy.com/media/abc/giphy.gif",
	} {
		if mediaURL(bad) {
			t.Fatalf("disallowed URL accepted by mediaURL: %q", bad)
		}
	}
	for _, good := range []string{
		"https://media.giphy.com/media/abc/giphy.gif",
		"https://media4.giphy.com/media/abc/200w.gif",
		"https://i.giphy.com/media/abc/giphy.gif",
		"https://files.zadn.vn/gif/abc.gif",
	} {
		if !mediaURL(good) {
			t.Fatalf("valid GIF URL rejected by mediaURL: %q", good)
		}
	}
}

func TestGIFCacheEvictionAndMainThreadTextureLifecycle(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	var inWorker atomic.Bool
	tr, ops := newGIFTestTexTracker(&inWorker)

	// Each 32x32 4-frame GIF is ~12.3 KiB (4*1024 paletted + 4096 canvas + 4096 tex).
	// Set tight limits: maxBytes = 40 KiB (fits 3 GIFs, evicts on 4th/5th), maxEntries = 3, maxTextures = 3.
	gifBytes := gifTestSimpleBytes(t, 32, 32, 4, 5)
	cache := newGIFCache(gifCacheConfig{
		maxBytes:    40 << 10,
		maxEntries:  3,
		maxTextures: 3,
		workers:     2,
		texOps:      &ops,
		now:         func() time.Time { return now },
		fetchFn: func(ctx context.Context, rawURL string) ([]byte, bool, error) {
			inWorker.Store(true)
			defer inWorker.Store(false)
			return gifBytes, false, nil
		},
	})
	var wg sync.WaitGroup
	cache.start(t.Context(), &wg)

	urls := []string{
		"https://media1.giphy.com/media/g0/200w.gif",
		"https://media1.giphy.com/media/g1/200w.gif",
		"https://media1.giphy.com/media/g2/200w.gif",
		"https://media1.giphy.com/media/g3/200w.gif",
		"https://media1.giphy.com/media/g4/200w.gif",
	}

	// Admit g0, g1, g2 via background worker fetch + main-thread collect.
	for i := range 3 {
		cache.markVisible(urls[i], 1, now)
	}
	gifTestWait(t, time.Second, func() bool {
		cache.collect(now)
		st := cache.stats()
		return st.LiveTextures == 3 && cache.entries[urls[1]] != nil && cache.entries[urls[1]].state == gifStateReady
	}, "initial background GIF fetch did not complete")

	// Frame 2: only g1 stays visible; g0 and g2 become offscreen.
	cache.markVisible(urls[1], 2, now)
	cache.syncVisibility(2, now)

	// Admit g3 and g4 synchronously on main thread to trigger bounded LRU eviction.
	cache.putRaw(urls[3], gifBytes, now)
	cache.putRaw(urls[4], gifBytes, now)

	st := cache.stats()
	if st.TotalBytes > cache.maxBytes {
		t.Fatalf("cache exceeded byte budget: %d > %d", st.TotalBytes, cache.maxBytes)
	}
	if st.Entries > cache.maxEntries {
		t.Fatalf("cache exceeded entry cap: %d > %d", st.Entries, cache.maxEntries)
	}
	if st.LiveTextures > cache.maxTextures {
		t.Fatalf("cache exceeded texture cap: %d > %d", st.LiveTextures, cache.maxTextures)
	}
	if st.Evictions == 0 {
		t.Fatal("expected LRU evictions under tight budget")
	}
	// Visible entry g1 must be preserved over offscreen victims.
	if _, ok := cache.entries[urls[1]]; !ok {
		t.Fatal("visible GIF g1 was evicted instead of offscreen LRU entries")
	}

	// Oversized single animated GIF (> maxBytes) degrades cleanly to static first frame without exceeding RAM cap.
	bigCache := newGIFCache(gifCacheConfig{
		maxBytes:    10 << 10, // 10 KiB cap
		maxEntries:  4,
		maxTextures: 4,
		texOps:      &ops,
		now:         func() time.Time { return now },
	})
	bigEntry := bigCache.putRaw("https://media1.giphy.com/media/big/200w.gif", gifTestSimpleBytes(t, 32, 32, 10, 5), now)
	if bigEntry.state != gifStateReady || bigEntry.player != nil || bigEntry.static == nil {
		t.Fatalf("oversized animated GIF should downgrade to static first frame: state=%v player=%v static=%v", bigEntry.state, bigEntry.player, bigEntry.static)
	}
	if bigCache.stats().TotalBytes > bigCache.maxBytes {
		t.Fatalf("downgraded entry exceeded RAM budget: %d > %d", bigCache.stats().TotalBytes, bigCache.maxBytes)
	}
	bigCache.destroyAll()

	// Verify deferred main-thread queueDestroyTexture + flushDestroyed.
	queued := ops.create(image.NewNRGBA(image.Rect(0, 0, 4, 4)))
	cache.queueDestroyTexture(queued)
	if flushed := cache.flushDestroyed(); flushed != 1 {
		t.Fatalf("expected 1 flushed texture, got %d", flushed)
	}

	cache.destroyAll()
	wg.Wait()

	tr.mu.Lock()
	defer tr.mu.Unlock()
	if tr.offThreadCalls != 0 {
		t.Fatalf("SDL texture ops called off main thread %d times", tr.offThreadCalls)
	}
	if tr.doubleDestroys != 0 {
		t.Fatalf("double texture destroy detected: %d", tr.doubleDestroys)
	}
	if len(tr.live) != 0 {
		t.Fatalf("leaked %d SDL textures after destroyAll", len(tr.live))
	}
}

func TestGIFParseCategoriesDictsAndSendPreservingDimensions(t *testing.T) {
	// 1. Parse varied Giphy payload shapes + static thumb derivation + disallowed URL filtering.
	raw := gifTestJSON(
		gifTestItemPayload("ok1", "Vui vẻ", 480, 270),
		map[string]any{
			"gif_id": "ok2",
			"normal": map[string]any{
				"url":    "//media3.giphy.com/media/ok2/200w.gif",
				"width":  200,
				"height": 150,
			},
		},
		map[string]any{
			"id": "bad-host",
			"original": map[string]any{
				"url":    "https://untrusted.example/x.gif",
				"width":  100,
				"height": 100,
			},
		},
	)
	items, count := parseGIFs(raw)
	if count != 3 || len(items) != 2 {
		t.Fatalf("parseGIFs count=%d len=%d", count, len(items))
	}
	if items[0].ID != "ok1" || items[0].Width != 480 || items[0].Height != 270 || items[0].Original != "https://media1.giphy.com/media/ok1/giphy.gif" || items[0].Small != "https://media1.giphy.com/media/ok1/200w.gif" || items[0].Preview != "https://media1.giphy.com/media/ok1/200w_s.gif" {
		t.Fatalf("item 0 fields not preserved: %+v", items[0])
	}
	if items[1].ID != "ok2" || items[1].Width != 200 || items[1].Height != 150 || items[1].Preview != "https://media3.giphy.com/media/ok2/200w_s.gif" || items[1].Title != "Ảnh GIF" {
		t.Fatalf("item 1 fallback/thumb derivation failed: %+v", items[1])
	}

	// 2. Initial trending uses 50. Search and category requests use 10.
	var lastTrendLimit, lastSearchLimit int
	var lastSearchKW string
	var searchCalls int
	svc := &gifTestMockService{
		trendingFn: func(ctx context.Context, page, count int) (json.RawMessage, error) {
			lastTrendLimit = count
			return gifTestJSON(gifTestItemPayload("trend1", "Trending 1", 320, 240)), nil
		},
		searchFn: func(ctx context.Context, keyword string, page, count int) (json.RawMessage, error) {
			searchCalls++
			lastSearchKW = keyword
			lastSearchLimit = count
			return gifTestJSON(gifTestItemPayload("srch-"+keyword, "Result "+keyword, 300, 200)), nil
		},
	}
	var wg sync.WaitGroup
	clock := time.Unix(1_700_000_000, 0)
	ctrl := newGIFPickerController(svc, t.Context(), &wg, "acc-send")
	ctrl.nowFn = func() time.Time { return clock }
	ctrl.loadCategories()
	ctrl.loadTrending()
	gifTestWait(t, time.Second, func() bool {
		ctrl.poll(clock)
		return !ctrl.loading && !ctrl.catLoading && len(ctrl.items) == 1 && len(ctrl.categories) == 2
	}, "controller failed to load trending and the requested categories")
	if lastTrendLimit != gifTrendingLimit {
		t.Fatalf("expected Zalo PC trending limit %d, got %d", gifTrendingLimit, lastTrendLimit)
	}

	// Verify "@GIF #vui" normalizes to "vui", requests ten results, and caches for 24h.
	ctrl.searchNow("@GIF #vui")
	gifTestWait(t, time.Second, func() bool {
		ctrl.poll(clock)
		return !ctrl.loading && len(ctrl.items) == 1
	}, "normalized search failed")
	if lastSearchKW != "vui" || lastSearchLimit != gifSearchLimit || searchCalls != 1 {
		t.Fatalf("search contract mismatch: kw=%q limit=%d calls=%d", lastSearchKW, lastSearchLimit, searchCalls)
	}
	// Repeat within 24h: instant cache hit, zero extra API calls.
	ctrl.searchNow("vui")
	if ctrl.loading || searchCalls != 1 || len(ctrl.items) != 1 || ctrl.items[0].ID != "srch-vui" {
		t.Fatalf("24h search cache did not serve cached result: loading=%v calls=%d items=%+v", ctrl.loading, searchCalls, ctrl.items)
	}
	// Advance clock past 24h TTL: cache expires and re-fetches.
	clock = clock.Add(gifSearchCacheTTL + time.Minute)
	ctrl.searchNow("vui")
	gifTestWait(t, time.Second, func() bool {
		ctrl.poll(clock)
		return !ctrl.loading && searchCalls == 2
	}, "expired 24h search cache did not re-fetch")

	// A direct dictionary query still uses gifsbydict without fetching the catalog.
	ctrl.selectCategory(ctrl.categories[0])
	gifTestWait(t, time.Second, func() bool {
		ctrl.poll(time.Now())
		return !ctrl.loading && len(ctrl.items) == 1 && ctrl.items[0].ID == "cate-10"
	}, "category GIFs failed to load")

	ctrl.loadQuery(gifQuery{dictID: "99"})
	gifTestWait(t, time.Second, func() bool {
		ctrl.poll(time.Now())
		return !ctrl.loading && len(ctrl.items) == 1 && ctrl.items[0].ID == "dict-99"
	}, "dict GIFs failed to load")
	ctrl.close()
	wg.Wait()

	// 3. Verify sendGIF against mock zalo.Client for BOTH 1-1 DM (CORE-0419) and Group (CORE-0375).
	snap := zalo.SessionSnapshot{
		Version:    1,
		SelfID:     "888001",
		DecryptKey: "MDEyMzQ1Njc4OWFiY2RlZg==",
		ServiceDomains: map[string]string{
			"file":    "https://mock-file.invalid",
			"sticker": "https://mock-sticker.invalid",
		},
	}
	snapRaw, _ := json.Marshal(snap)
	snapPath := filepath.Join(t.TempDir(), "gif-session.json")
	if err := os.WriteFile(snapPath, snapRaw, 0600); err != nil {
		t.Fatal(err)
	}

	var hitPaths []string
	var transportMu sync.Mutex
	c, err := zalo.NewClient(zalo.Config{
		SessionFile: snapPath,
		HTTPClient: &http.Client{
			Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
				transportMu.Lock()
				hitPaths = append(hitPaths, r.URL.Path)
				transportMu.Unlock()
				body := `{"error_code":0,"data":{"msgId":"9007199254740993111","clientId":"cid-gif-1"}}`
				return &http.Response{
					StatusCode: 200,
					Header:     make(http.Header),
					Request:    r,
					Body:       io.NopCloser(strings.NewReader(body)),
				}, nil
			}),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	clearRecentGIFs("")
	defer clearRecentGIFs("")

	// Invalid GIF must fail BEFORE network call.
	badOp := &operation{action: "gif", id: "u12345", direct: true, gif: gifItem{Original: "https://media1.giphy.com/media/x/giphy.gif", Thumb: "https://media1.giphy.com/media/x/200w.gif", Width: 0, Height: 200}}
	if _, err := sendGIF(t.Context(), c, badOp); err == nil {
		t.Fatal("sendGIF accepted zero-width GIF")
	}

	// Valid 1-1 DM GIF preserves URLs & dimensions.
	dmOp := &operation{
		action:   "gif",
		id:       "u55501",
		direct:   true,
		clientID: "cid-gif-1",
		gif:      items[0],
	}
	msgID, err := sendGIF(t.Context(), c, dmOp)
	if err != nil || msgID != "9007199254740993111" {
		t.Fatalf("1-1 sendGIF failed: id=%q err=%v", msgID, err)
	}

	// Valid Group GIF preserves URLs & dimensions.
	grpOp := &operation{
		action:   "gif",
		id:       "g99902",
		direct:   false,
		clientID: "cid-gif-2",
		gif:      items[1],
	}
	msgID2, err := sendGIF(t.Context(), c, grpOp)
	if err != nil || msgID2 != "9007199254740993111" {
		t.Fatalf("group sendGIF failed: id=%q err=%v", msgID2, err)
	}

	if len(hitPaths) != 2 || hitPaths[0] != "/api/message/gif" || hitPaths[1] != "/api/group/gif" {
		t.Fatalf("unexpected sendGIF routes: %v", hitPaths)
	}

	// Verify per-account recent GIF isolation.
	rec1 := recentGIFsForAccount("888001")
	recOther := recentGIFsForAccount("999999")
	if len(rec1) != 2 || rec1[0].ID != "ok2" || rec1[1].ID != "ok1" {
		t.Fatalf("recents ordering mismatch: %+v", rec1)
	}
	if len(recOther) != 0 {
		t.Fatalf("recents leaked across accounts: %+v", recOther)
	}

	// Verify error does NOT wipe existing categories or recents.
	errSvc := &gifTestMockService{
		searchFn: func(ctx context.Context, keyword string, page, count int) (json.RawMessage, error) {
			return nil, errors.New("network timeout")
		},
	}
	var wg2 sync.WaitGroup
	ctrlErr := newGIFPickerController(errSvc, t.Context(), &wg2, "888001")
	ctrlErr.categories = []gifCategory{{ID: "10", Name: "Hài hước"}}
	ctrlErr.searchNow("boom")
	gifTestWait(t, time.Second, func() bool {
		ctrlErr.poll(time.Now())
		return !ctrlErr.loading && ctrlErr.errMsg != ""
	}, "search error state not surfaced")
	if len(ctrlErr.categories) != 1 || len(recentGIFsForAccount("888001")) != 2 {
		t.Fatal("search error wiped existing categories or recents")
	}
	ctrlErr.close()
	wg2.Wait()
}

func TestGIFPanelSDLRenderAndInteraction(t *testing.T) {
	if os.Getenv("TEST_GPU") == "" {
		t.Skip("SDL scenario requires TEST_GPU=1")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	initSDL(true)
	defer shutdown()

	oldW, oldH, oldTheme := W, H, theme
	oldSel, oldPeople, oldLive, oldGroups := selected, append([]thread(nil), people...), live, groups
	defer func() {
		W, H, theme = oldW, oldH, oldTheme
		selected, people, live, groups = oldSel, oldPeople, oldLive, oldGroups
		dismissSheet()
		clearRecentGIFs("")
	}()

	W, H = 1280, 760
	people = append([]thread(nil), sampleThreads...)
	selected = 0
	live = false
	groups = nil
	gifBytes := gifTestSimpleBytes(t, 24, 24, 4, 5)
	now := time.Unix(1_700_000_000, 0)

	// The last row must stay outside the viewport even at four tiles per row.
	const gridCount = 24
	var payloads []map[string]any
	for i := range gridCount {
		payloads = append(payloads, gifTestItemPayload(
			"tile"+string(rune('a'+i)),
			"GIF "+string(rune('A'+i)),
			320, 180,
		))
	}
	svc := &gifTestMockService{
		trendingFn: func(ctx context.Context, page, count int) (json.RawMessage, error) {
			return gifTestJSON(payloads...), nil
		},
	}

	cache := newGIFCache(gifCacheConfig{
		maxBytes:    4 << 20,
		maxEntries:  gridCount + 4,
		maxTextures: gridCount + 4,
		now:         func() time.Time { return now },
		fetchFn: func(ctx context.Context, rawURL string) ([]byte, bool, error) {
			return gifBytes, false, nil
		},
	})
	var wg sync.WaitGroup
	panel := newGIFPanelWithDeps(0, gifQuery{}, svc, t.Context(), &wg, cache, true, "sdl-acc")
	panel.ctrl.nowFn = func() time.Time { return now }
	defer func() {
		panel.close()
		wg.Wait()
	}()

	gifTestWait(t, time.Second, func() bool {
		panel.poll(nil)
		return !panel.ctrl.loading && len(panel.ctrl.items) == gridCount
	}, "SDL panel failed to load trending GIFs")

	// Pre-populate decoded GIFs on the main thread.
	for _, it := range panel.ctrl.items {
		cache.putRaw(it.animURL(), gifBytes, now)
	}

	// Render panel in BOTH light and dark themes and verify exact Zalo PC popover geometry.
	d := &deskSheet{title: "GIF", hint: "Tìm kiếm GIF"}
	shotDir := os.Getenv("GIF_SCREENSHOT_DIR")
	for _, tc := range []struct {
		name string
		pal  palette
	}{{"light", day}, {"dark", night}} {
		theme = tc.pal
		scene()
		panel.draw(d)
		if shotDir != "" {
			snap(filepath.Join(shotDir, "gif-popover-"+tc.name+".png"))
		}
	}
	theme = day
	frame++
	panel.draw(d)

	px, py, pw, ph := gifPanelBounds()
	if gifPanelWidth != pcStickerPopW || gifPanelHeaderH != pcEmojiTabH {
		t.Fatalf("GIF popover metrics diverged from style_gen: w=%d (want %d) hdrH=%d (want %d)", gifPanelWidth, pcStickerPopW, gifPanelHeaderH, pcEmojiTabH)
	}
	if pw != gifPanelWidth || ph != gifPanelHeight || px < 8 || py < titleH {
		t.Fatalf("unexpected Zalo PC popover bounds: x=%d y=%d w=%d h=%d", px, py, pw, ph)
	}
	// The dynamic rows extend below the viewport, so the final tile stays frozen.
	st := cache.stats()
	if len(panel.tileHits) == 0 || len(panel.tileHits) >= gridCount {
		t.Fatalf("expected part of the grid to be visible, got %d of %d", len(panel.tileHits), gridCount)
	}
	if st.VisibleCount >= gridCount || st.PlayingCount == 0 {
		t.Fatalf("viewport-only animation invariant failed: stats=%+v", st)
	}

	// Tick 50ms: visible tile advances, offscreen last tile stays at frame 0.
	firstURL := panel.ctrl.items[0].animURL()
	lastURL := panel.ctrl.items[gridCount-1].animURL()
	now = now.Add(50 * time.Millisecond)
	if !panel.poll(d) {
		t.Fatal("expected visible GIF tile to advance on poll")
	}
	if cache.entries[firstURL].player.frameIndex() != 1 {
		t.Fatalf("visible tile did not advance: frame=%d", cache.entries[firstURL].player.frameIndex())
	}
	if cache.entries[lastURL].player.frameIndex() != 0 {
		t.Fatalf("offscreen tile animated while outside popover viewport: frame=%d", cache.entries[lastURL].player.frameIndex())
	}

	// The same animation can be visible under Recent but offscreen under
	// Trending. Only the union of visible tiles determines playback.
	recordRecentGIF("sdl-acc", panel.ctrl.items[gridCount-1])
	frame++
	panel.draw(d)
	now = now.Add(50 * time.Millisecond)
	panel.poll(d)
	if e := cache.entries[lastURL]; e == nil || !e.visible || e.player == nil || e.player.frameIndex() != 1 {
		t.Fatal("offscreen duplicate in trending stopped the visible recent GIF")
	}
	panel.scrollY = gifPanelLabelH + 24
	frame++
	panel.draw(d)
	vp := panel.contentViewport(px, py, pw, ph)
	if len(panel.tileHits) == 0 || panel.tileHits[0].rect.y != vp.y {
		t.Fatal("the first scrolled tile has an unclipped or missing hit box")
	}
	for _, hit := range panel.tileHits {
		if hit.rect.y < vp.y || hit.rect.y+hit.rect.h > vp.y+vp.h {
			t.Fatalf("tile overlaps controls outside the viewport: %+v", hit.rect)
		}
	}
	clearRecentGIFs("sdl-acc")
	panel.scrollY = 0
	frame++
	panel.draw(d)

	// Click first tile -> opens inline preview preserving dimensions & URLs.
	var sentItem gifItem
	var sentCount int
	panel.onSend = func(chatIdx int, item gifItem) bool {
		sentCount++
		sentItem = item
		return true
	}
	firstHit := panel.tileHits[0]
	panel.click(d, firstHit.rect.x+10, firstHit.rect.y+10, false)
	if panel.previewItem == nil || panel.previewItem.ID != firstHit.item.ID {
		t.Fatal("clicking tile did not open inline preview")
	}
	// Populate decoded Original GIF (24x24) for preview playback & verify dimension update.
	cache.putRaw(firstHit.item.Original, gifBytes, now)
	scene()
	panel.draw(d)
	if shotDir != "" {
		snap(filepath.Join(shotDir, "gif-popover-preview.png"))
	}

	// Toggle pause with Space key in preview mode.
	panel.key(d, 32, false)
	if !panel.previewPause {
		t.Fatal("Space did not pause preview playback")
	}
	panel.key(d, 32, false)
	if panel.previewPause {
		t.Fatal("Space did not resume preview playback")
	}

	// Click "Gửi GIF" button -> triggers send preserving exact dimensions & URLs.
	panel.click(d, panel.sendRect.x+10, panel.sendRect.y+10, false)
	if sentCount != 1 || sentItem.Original != firstHit.item.Original || sentItem.Thumb != firstHit.item.Thumb || sentItem.Width != 24 || sentItem.Height != 24 {
		t.Fatalf("send from preview lost GIF metadata: count=%d item=%+v", sentCount, sentItem)
	}
}

func TestGIFCacheRequestBeforeStartDoesNotStickLoading(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	gifBytes := gifTestSimpleBytes(t, 16, 16, 2, 5)
	var inWorker atomic.Bool
	_, ops := newGIFTestTexTracker(&inWorker)
	var fetchCount int
	var mu sync.Mutex
	cache := newGIFCache(gifCacheConfig{
		maxBytes:    1 << 20,
		maxEntries:  8,
		maxTextures: 8,
		texOps:      &ops,
		now:         func() time.Time { return now },
		fetchFn: func(ctx context.Context, rawURL string) ([]byte, bool, error) {
			inWorker.Store(true)
			defer inWorker.Store(false)
			mu.Lock()
			fetchCount++
			mu.Unlock()
			return gifBytes, false, nil
		},
	})

	const testURL = "https://media.giphy.com/media/prestart/giphy.gif"
	// Calling request() before start() must leave entry in gifStateIdle (never stuck in gifStateLoading).
	entry := cache.request(testURL, now)
	if entry == nil || entry.state != gifStateIdle {
		t.Fatalf("expected gifStateIdle before start(), got %+v", entry)
	}

	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	cache.start(ctx, &wg)
	defer func() {
		cancel()
		cache.stop()
		wg.Wait()
		cache.destroyAll()
	}()

	// First request after start() must enqueue and transition cleanly to gifStateReady.
	entry = cache.request(testURL, now)
	if entry == nil || entry.state != gifStateLoading {
		t.Fatalf("expected gifStateLoading after start()+request(), got %+v", entry)
	}
	gifTestWait(t, 2*time.Second, func() bool {
		cache.collect(now)
		return cache.entries[testURL] != nil && cache.entries[testURL].state == gifStateReady
	}, "pre-start requested GIF stayed stuck loading after start()")

	mu.Lock()
	gotFetches := fetchCount
	mu.Unlock()
	if gotFetches != 1 {
		t.Fatalf("expected exactly 1 fetch after start(), got %d", gotFetches)
	}
}

func TestParseGIFsAcceptsZdnVNGifHost(t *testing.T) {
	raw := gifTestJSON(map[string]any{
		"id":    "zgif1",
		"title": "Zalo Giphy Proxy",
		"original": map[string]any{
			"url":    "https://zgif-v2.zdn.vn/media/zgif1/giphy.gif",
			"width":  400,
			"height": 225,
		},
		"normal": map[string]any{
			"url":    "https://zgif-v2.zdn.vn/media/zgif1/200w.gif",
			"width":  200,
			"height": 112,
		},
	})
	items, total := parseGIFs(raw)
	if total != 1 || len(items) != 1 {
		t.Fatalf("expected zgif-v2.zdn.vn GIF to parse, got total=%d len=%d", total, len(items))
	}
	if items[0].Original != "https://zgif-v2.zdn.vn/media/zgif1/giphy.gif" || items[0].Thumb != "https://zgif-v2.zdn.vn/media/zgif1/200w.gif" {
		t.Fatalf("unexpected zgif item: %+v", items[0])
	}
}
