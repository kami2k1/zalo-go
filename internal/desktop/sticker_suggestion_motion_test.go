package desktop

import (
	"image"
	"image/color"
	"image/draw"
	"net/http"
	"os"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
)

// Render offscreen with the SDL event flags of a visible window. Advancing
// stickerMedia's clock avoids sleeps and exercises the real poll/deadline path.
func setupStickerMotionSDL(t *testing.T) (*stickerSuggestionState, *time.Time) {
	t.Helper()
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("SDL required")
	}
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	setupSuggestionTest(t)
	oldCache, oldX, oldY, oldCompact := stickerMedia, pointerX, pointerY, compactShowChat
	oldFocused, oldHidden, oldMin := windowFocused, windowHidden, windowMinimized
	stickerMedia = newStickerMediaCache()
	live = false
	initSDL(true)
	live = true
	t.Cleanup(func() {
		stickerSuggestionHide()
		shutdown()
		stickerMedia, pointerX, pointerY, compactShowChat = oldCache, oldX, oldY, oldCompact
		windowFocused, windowHidden, windowMinimized = oldFocused, oldHidden, oldMin
	})
	windowHidden, windowFocused, windowMinimized = false, true, false
	pointerX, pointerY = -1, -1
	fetchSuggestionTest(t)
	now := time.Now()
	stickerMedia.nowFn = func() time.Time { return now }
	return &stickerSuggestions, &now
}

func TestStickerSuggestionSpriteAutoplayAndReplaySDL(t *testing.T) {
	s, now := setupStickerMotionSDL(t)
	const url = "sample://sticker/42/motion.png"
	s.items = []stickerMeta{{Item: model.StickerItem{ID: 777, CateID: 42, StickerSprite: url}, TotalFrames: 2, DurationMS: 90}}
	strip := image.NewNRGBA(image.Rect(0, 0, 64, 32))
	red, green := color.NRGBA{242, 30, 40, 255}, color.NRGBA{35, 215, 60, 255}
	draw.Draw(strip, image.Rect(0, 0, 32, 32), image.NewUniform(red), image.Point{}, draw.Src)
	draw.Draw(strip, image.Rect(32, 0, 64, 32), image.NewUniform(green), image.Point{}, draw.Src)
	stickerMedia.registerMemoryImage(url, strip)
	tile := suggestionTile(stickerSuggestionRect(), 0)
	render := func(want color.NRGBA) {
		t.Helper()
		drawStickerSuggestionStrip()
		got := r4CaptureRect(t, rr(tile.cx(), tile.cy(), 1, 1)).NRGBAAt(0, 0)
		if got != want {
			t.Fatalf("rendered center %+v, want %+v", got, want)
		}
	}
	render(red)
	p := s.players[0]
	if p == nil || !p.playing || !p.autoPlay || p.maxIterations != 5 || p.nextTick != now.Add(90*time.Millisecond) {
		t.Fatalf("autoplay did not start %+v", p)
	}
	if dl := nextDeadline(*now); dl.IsZero() || dl.After(p.nextTick) || s.motionDeadline() != p.nextTick {
		t.Fatalf("SDL deadline %v skips first frame %v", dl, p.nextTick)
	}
	*now = p.nextTick.Add(-time.Millisecond)
	if stickerSuggestionPoll() {
		t.Fatal("early redraw")
	}
	for i := 1; i <= 10; i++ {
		*now = p.nextTick
		if !stickerSuggestionPoll() {
			t.Fatalf("missed frame %d", i)
		}
		if i%2 == 1 {
			render(green)
		} else {
			render(red)
		}
	}
	if !p.stopped || p.playing || !s.motionDeadline().IsZero() || stickerSuggestionPoll() {
		t.Fatal("finished five loops but still polling")
	}
	if !stickerSuggestionKey(keyUpArrow) || !p.playing {
		t.Fatal("selecting a stopped sticker did not replay it")
	}
	p.Stop()
	pointerX, pointerY = tile.cx(), tile.cy()
	if !stickerSuggestionPoll() || !p.playing {
		t.Fatal("pointer entering did not replay it")
	}
	p.Stop()
	render(red)
	if stickerSuggestionPoll() || p.playing || !s.motionDeadline().IsZero() {
		t.Fatal("stationary pointer restarted a completed animation")
	}
}

func TestStickerSuggestionAnimatedWebPLazyAndStaticSDL(t *testing.T) {
	s, now := setupStickerMotionSDL(t)
	const sprite, thumb = "sample://sticker/42/anim.webp", "sample://sticker/42/thumb.png"
	s.items = []stickerMeta{
		{Item: model.StickerItem{ID: 777, StickerSprite: sprite, StickerURL: thumb}, Ext: stickerExtWebP},
		{Item: model.StickerItem{ID: 778, StickerURL: thumb}},
	}
	stickerMedia.registerMemoryImage(thumb, makeDistinctFramesStrip(32, 32, 1))
	drawStickerSuggestionStrip()
	if len(s.players) != 0 || !s.motionDeadline().IsZero() {
		t.Fatal("a loading or static sticker started a frame timer")
	}
	raw := buildTestAnimatedWebP(16, 16, color.NRGBA{}, 0, []testANMFFrame{
		{w: 16, h: 16, durMS: 80, col: color.NRGBA{230, 10, 20, 255}},
		{w: 16, h: 16, durMS: 130, col: color.NRGBA{20, 25, 220, 255}},
	})
	anim, ok := decodeAnimatedWebP(raw)
	if !ok || len(anim.frames) != 2 {
		t.Fatal("WebP fixture did not decode")
	}
	stickerMedia.done <- stickerImageResult{url: sprite, im: anim.frames[0].img, webpAnim: anim}
	if !stickerMedia.collect() {
		t.Fatal("decoded media did not request a redraw")
	}
	drawStickerSuggestionStrip()
	p := s.players[0]
	if len(s.players) != 1 || p == nil || !p.webpAnim || s.motionDeadline() != now.Add(80*time.Millisecond) {
		t.Fatalf("wrong WebP deadline or animated a static tile %+v", p)
	}
	tile := suggestionTile(stickerSuggestionRect(), 0)
	read := func() color.NRGBA { return r4CaptureRect(t, rr(tile.cx(), tile.cy(), 1, 1)).NRGBAAt(0, 0) }
	a := read()
	*now = p.nextTick
	if !stickerSuggestionPoll() || s.motionDeadline() != now.Add(130*time.Millisecond) {
		t.Fatal("per-frame WebP timing lost")
	}
	drawStickerSuggestionStrip()
	if b := read(); a.R < 200 || b.B < 200 || a == b {
		t.Fatalf("WebP texture stayed static or drew a thumbnail %v -> %v", a, b)
	}
}

func TestStickerSuggestionMotionHiddenAndChatChangeSDL(t *testing.T) {
	s, now := setupStickerMotionSDL(t)
	W, compactShowChat = 480, true
	const sprite = "sample://sticker/42/strip.png"
	stickerMedia.registerMemoryImage(sprite, makeDistinctFramesStrip(32, 32, 2))
	s.items = make([]stickerMeta, 10)
	for i := range s.items {
		s.items[i] = stickerMeta{Item: model.StickerItem{ID: 1000 + i, StickerSprite: sprite}, TotalFrames: 2, DurationMS: 90}
	}
	drawStickerSuggestionStrip()
	p := s.players[0]
	if p == nil || s.players[9] != nil || len(s.players) >= len(s.items) {
		t.Fatalf("expected visible players only, got %v", s.players)
	}
	*now = p.nextTick
	for _, flag := range []*bool{&windowMinimized, &windowHidden, &windowFocused} {
		*flag = !*flag
		if !s.motionDeadline().IsZero() || stickerSuggestionPoll() || p.frame != 0 {
			t.Fatal("non-visible suggestions kept ticking")
		}
		*flag = !*flag
	}
	r := stickerSuggestionRect()
	if !stickerSuggestionWheel(r.cx(), r.cy(), -99) {
		t.Fatal("did not scroll")
	}
	stickerSuggestionPoll()
	drawStickerSuggestionStrip()
	if s.players[0] != nil || s.players[9] == nil || p.frame != 0 {
		t.Fatal("offscreen sticker advanced or stayed pinned")
	}
	selected = 1
	if !s.motionDeadline().IsZero() || !stickerSuggestionPoll() || s.visible || len(s.players) > 0 {
		t.Fatal("motion leaked into the next conversation")
	}
}

func TestStickerSuggestionResolvesAnimatedPosterAndID(t *testing.T) {
	old := stickerDetails
	stickerDetails = newStickerDetailStore()
	t.Cleanup(func() { stickerDetails = old })
	var packs atomic.Int32
	client := testStickerMockClient(t, "888", func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/api/message/sticker/suggest/keywords":
			return testStickerOKResponse(req, `{"keywords":["chào"],"word_search":1}`), nil
		case "/api/message/sticker/suggest/stickers":
			return testStickerOKResponse(req, `{"sugg_sticker":[
				{"cate_id":42,"sticker_id":777,"type":7},
				{"cate_id":42,"sticker_id":778,"type":7,"total_frames":3,"stickerUrl":"https://stc.zalocdn.com/thumb.png"}]}`), nil
		case "/api/message/sticker/category/sticker_detail":
			packs.Add(1)
			return testStickerOKResponse(req, `{"stickers":[
				{"cateId":42,"id":777,"type":7,"totalFrames":4,"duration":90,"stickerSpriteUrl":"https://stc.zalocdn.com/777.png"},
				{"cateId":42,"id":778,"type":7,"totalFrames":3,"duration":80,"stickerSpriteUrl":"https://stc.zalocdn.com/778.png"}]}`), nil
		default:
			t.Errorf("unexpected request %s", req.URL.Path)
			return testStickerOKResponse(req, "{}"), nil
		}
	})
	var cache stickerSuggestionCache
	for range 2 {
		items := cache.fetch(t.Context(), client, "chào").items
		if len(items) != 2 || items[0].Item.ID != 777 || items[1].Item.ID != 778 || items[1].staticURL() == "" {
			t.Fatalf("lost order or thumbnail %+v", items)
		}
		for i, item := range items {
			if item.animURL() == "" || item.TotalFrames != 4-i || item.DurationMS != 90-i*10 {
				t.Fatalf("suggestion still has no playable resource %+v", item)
			}
		}
	}
	if packs.Load() != 1 {
		t.Fatalf("multiple category requests for one pack: %d", packs.Load())
	}
}
