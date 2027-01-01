package desktop

import (
	"bytes"
	"image/png"
	"io"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
)

func TestStickerSuggestionIncompletePostersResolveOnce(t *testing.T) {
	old := stickerDetails
	stickerDetails = newStickerDetailStore()
	t.Cleanup(func() { stickerDetails = old })
	stickerDetails.put(stickerMeta{Item: model.StickerItem{ID: 842, CateID: 81, Type: 7, StickerURL: "https://stc.zalocdn.com/842-thumb.png"}})
	var packs atomic.Int32
	client := testStickerMockClient(t, "888", func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/message/sticker/suggest/keywords":
			return testStickerOKResponse(r, `{"keywords":["ok"],"word_search":1}`), nil
		case "/api/message/sticker/suggest/stickers":
			return testStickerOKResponse(r, `{"sugg_sticker":[
                {"cate_id":81,"sticker_id":841,"type":7,"stickerUrl":"https://stc.zalocdn.com/841-thumb.png"},
                {"cate_id":81,"sticker_id":842,"type":7},
                {"cate_id":81,"sticker_id":843,"type":8,"ext":2,"stickerWebpUrl":"https://stc.zalocdn.com/843-thumb.webp"},
                {"cate_id":82,"sticker_id":844,"type":7,"total_frames":1,"stickerUrl":"https://stc.zalocdn.com/844.png"}]}`), nil
		case "/api/message/sticker/category/sticker_detail":
			packs.Add(1)
			return testStickerOKResponse(r, `{"stickers":[
                {"cateId":81,"id":841,"totalFrames":3,"duration":90,"stickerSpriteUrl":"https://stc.zalocdn.com/841.png"},
                {"cateId":81,"id":842,"totalFrames":2,"duration":80,"stickerSpriteUrl":"https://stc.zalocdn.com/842.png"},
                {"cateId":81,"id":843,"ext":2,"stickerSpriteUrl":"https://stc.zalocdn.com/843.webp"}]}`), nil
		default:
			t.Errorf("unexpected route %s", r.URL.Path)
			return testStickerOKResponse(r, `{}`), nil
		}
	})
	var cache stickerSuggestionCache
	for range 2 {
		got := cache.fetch(t.Context(), client, "ok").items
		if len(got) != 4 {
			t.Fatalf("expected 4 suggestions, got %d", len(got))
		}
		for i, m := range got[:3] {
			if m.Item.ID != 841+i || !m.isAnimated() || m.spriteURL() == "" || m.staticURL() == "" {
				t.Errorf("suggestion %d did not retain both animation and thumbnail: %+v", i, m)
			}
		}
		if got[3].isAnimated() {
			t.Fatal("animated a single-frame sticker")
		}
	}
	if packs.Load() != 1 {
		t.Fatalf("expected one pack request across repeated lookups, got %d", packs.Load())
	}
}

func TestStickerSuggestionCachedPosterUpgradesOnDrawSDL(t *testing.T) {
	s, now := setupStickerMotionSDL(t)
	const thumb, sprite = "sample://sticker/44/thumb.png", "sample://sticker/44/motion.png"
	s.items = []stickerMeta{{Item: model.StickerItem{ID: 861, CateID: 44, Type: 7, StickerURL: thumb}}}
	stickerMedia.registerMemoryImage(thumb, makeDistinctFramesStrip(32, 32, 1))
	drawStickerSuggestionStrip()
	if len(s.players) != 0 || !s.motionDeadline().IsZero() {
		t.Fatal("poster started a frame timer")
	}
	stickerDetails.put(stickerMeta{Item: model.StickerItem{ID: 861, CateID: 44, Type: 7, StickerSprite: sprite}, TotalFrames: 2, DurationMS: 90})
	stickerMedia.registerMemoryImage(sprite, makeDistinctFramesStrip(32, 32, 2))
	drawStickerSuggestionStrip()
	p := s.players[0]
	if p == nil || s.motionDeadline() != now.Add(90*time.Millisecond) {
		t.Fatalf("cached poster did not upgrade to a playing sprite: %+v", p)
	}
	tile := suggestionTile(stickerSuggestionRect(), 0)
	before := r4CaptureRect(t, rr(tile.cx(), tile.cy(), 1, 1)).NRGBAAt(0, 0)
	*now = p.nextTick
	if !stickerSuggestionPoll() {
		t.Fatal("missed second frame")
	}
	drawStickerSuggestionStrip()
	after := r4CaptureRect(t, rr(tile.cx(), tile.cy(), 1, 1)).NRGBAAt(0, 0)
	if before == after {
		t.Fatalf("cached poster remained static: %v", before)
	}
}

func TestStickerSuggestionRetryWakesIdleStripSDL(t *testing.T) {
	s, now := setupStickerMotionSDL(t)
	const thumb, sprite = "sample://sticker/44/placeholder.png", "https://stc.zalocdn.com/mock-retry.png"
	s.items = []stickerMeta{{Item: model.StickerItem{ID: 862, CateID: 44, Type: 7, StickerURL: thumb, StickerSprite: sprite}, TotalFrames: 2, DurationMS: 90}}
	stickerMedia.registerMemoryImage(thumb, makeDistinctFramesStrip(32, 32, 1))
	var response bytes.Buffer
	if err := png.Encode(&response, makeDistinctFramesStrip(32, 32, 2)); err != nil {
		t.Fatal(err)
	}
	var attempts atomic.Int32
	prevClient := http.DefaultClient
	http.DefaultClient = &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != sprite {
			t.Errorf("unexpected request %s", r.URL.Path)
		}
		status := http.StatusOK
		if attempts.Add(1) == 1 {
			status = http.StatusServiceUnavailable
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(bytes.NewReader(response.Bytes())), Request: r}, nil
	})}
	t.Cleanup(func() { online.wg.Wait(); http.DefaultClient = prevClient })
	drawStickerSuggestionStrip()
	online.wg.Wait()
	stickerMedia.collect()
	retry := now.Add(stickerMediaRetryDelay(1))
	if got := s.motionDeadline(); got != retry || len(s.players) != 0 {
		t.Fatalf("no wakeup for failed sprite: got %v, want %v", got, retry)
	}
	windowMinimized = true
	if !s.motionDeadline().IsZero() {
		t.Fatal("hidden suggestion scheduled a retry")
	}
	windowMinimized = false
	*now = retry.Add(-time.Millisecond)
	if stickerSuggestionPoll() {
		t.Fatal("early retry")
	}
	*now = retry
	if !stickerSuggestionPoll() {
		t.Fatal("retry did not request a redraw")
	}
	drawStickerSuggestionStrip()
	online.wg.Wait()
	if !s.motionDeadline().IsZero() {
		t.Fatal("retry spun while waiting for completion")
	}
	if !stickerMedia.collect() {
		t.Fatal("successful retry did not request a redraw")
	}
	drawStickerSuggestionStrip()
	if attempts.Load() != 2 || s.players[0] == nil || s.motionDeadline() != now.Add(90*time.Millisecond) {
		t.Fatalf("retry did not resume animation: attempts=%d, player=%+v", attempts.Load(), s.players[0])
	}
	s.players[0].Stop()
	if !s.motionDeadline().IsZero() {
		t.Fatal("completed retry kept waking the event loop")
	}
}
