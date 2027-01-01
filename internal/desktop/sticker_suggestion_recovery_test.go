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

func TestStickerSuggestionCachedKeywordRechecksMissingAnimation(t *testing.T) {
	previous := stickerDetails
	stickerDetails = newStickerDetailStore()
	t.Cleanup(func() { stickerDetails = previous })
	var lookups, packs atomic.Int32
	client := testStickerMockClient(t, "777", func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/message/sticker/suggest/keywords":
			return testStickerOKResponse(r, `{"keywords":["ok"],"word_search":1}`), nil
		case "/api/message/sticker/suggest/stickers":
			lookups.Add(1)
			return testStickerOKResponse(r, `{"sugg_sticker":[{"sticker_id":9401,"cate_id":940,"type":7,"stickerUrl":"https://stc.zalocdn.com/poster.png"}],"expired_time":3600}`), nil
		case "/api/message/sticker/category/sticker_detail":
			if packs.Add(1) > 1 {
				return testStickerOKResponse(r, `{"stickers":[{"id":9401,"cateId":940,"totalFrames":2,"duration":90,"stickerSpriteUrl":"https://stc.zalocdn.com/strip.png"}]}`), nil
			}
		}
		return testStickerOKResponse(r, `{}`), nil
	})
	var cache stickerSuggestionCache
	first := cache.fetch(t.Context(), client, "ok").items
	if len(first) != 1 || first[0].staticURL() == "" || first[0].spriteURL() != "" {
		t.Fatal("fixture did not start with a poster-only response")
	}
	for range 2 {
		items := cache.fetch(t.Context(), client, "ok").items
		if len(items) != 1 || !items[0].isAnimated() || items[0].staticURL() == "" || items[0].spriteURL() == "" {
			t.Fatalf("keyword TTL suppressed the second attempt to load animation metadata: suggestions=%d packs=%d", lookups.Load(), packs.Load())
		}
	}
	if lookups.Load() != 1 || packs.Load() != 2 || first[0].spriteURL() != "" {
		t.Fatalf("re-fetch changed prior results or reloaded complete metadata: suggestions=%d packs=%d", lookups.Load(), packs.Load())
	}
}

func TestStickerSuggestionStaticPosterRecoversWhileIdleSDL(t *testing.T) {
	s, now := setupStickerMotionSDL(t)
	const poster = "https://stc.zalocdn.com/suggestion-poster.png"
	s.items = []stickerMeta{{Item: model.StickerItem{ID: 9402, CateID: 940, StickerURL: poster}, TotalFrames: 1}}
	var response bytes.Buffer
	if err := png.Encode(&response, makeDistinctFramesStrip(32, 32, 1)); err != nil {
		t.Fatal(err)
	}
	var attempts atomic.Int32
	prevClient := http.DefaultClient
	http.DefaultClient = &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != poster {
			t.Errorf("unexpected request %s", r.URL.Path)
		}
		code := http.StatusOK
		if attempts.Add(1) == 1 {
			code = http.StatusBadGateway
		}
		return &http.Response{StatusCode: code, Body: io.NopCloser(bytes.NewReader(response.Bytes())), Request: r}, nil
	})}
	t.Cleanup(func() { online.wg.Wait(); http.DefaultClient = prevClient })
	drawStickerSuggestionStrip()
	online.wg.Wait()
	stickerMedia.collect()
	retry := now.Add(stickerMediaRetryDelay(1))
	if dl := s.motionDeadline(); dl != retry {
		t.Fatalf("poster has no retry when no other animations are running: got %v, want %v", dl, retry)
	}
	windowFocused = false
	*now = retry
	if !s.motionDeadline().IsZero() || stickerSuggestionPoll() || attempts.Load() != 1 {
		t.Fatal("background window woke for a poster")
	}
	windowFocused = true
	W, compactShowChat = 480, true
	for i := 0; i < 10; i++ {
		s.items = append(s.items, stickerMeta{Item: model.StickerItem{ID: 9500 + i, CateID: 941, StickerURL: "sample://sticker/941/other.png"}, TotalFrames: 1})
	}
	r := stickerSuggestionRect()
	if !stickerSuggestionWheel(r.cx(), r.cy(), -50) || !s.motionDeadline().IsZero() || stickerSuggestionPoll() {
		t.Fatal("scrolled-off poster kept retrying")
	}
	if !stickerSuggestionWheel(r.cx(), r.cy(), 50) {
		t.Fatal("could not return to the first tile")
	}
	if !stickerSuggestionPoll() {
		t.Fatal("missed retry after focus and scrolling back")
	}
	drawStickerSuggestionStrip()
	online.wg.Wait()
	// Another visible tile may already have collected this completion.
	stickerMedia.collect()
	drawStickerSuggestionStrip()
	*now = now.Add(time.Second)
	if attempts.Load() != 2 || len(s.players) != 0 || !s.motionDeadline().IsZero() || textures[stickerMedia.key(poster)] == nil {
		t.Fatal("static image did not settle after the successful retry")
	}
}

func TestStickerSuggestionSpriteWithoutFrameCountUpgradesSDL(t *testing.T) {
	s, now := setupStickerMotionSDL(t)
	previous := stickerDetails
	stickerDetails = newStickerDetailStore()
	t.Cleanup(func() { stickerDetails = previous })
	const poster = "sample://sticker/941/cover.png"
	const strip = "sample://sticker/941/sprite.png"
	meta := stickerMeta{Item: model.StickerItem{ID: 9411, CateID: 941, Type: 7, StickerURL: poster, StickerSprite: strip}}
	s.items = []stickerMeta{meta}
	stickerMedia.registerMemoryImage(poster, makeDistinctFramesStrip(32, 32, 1))
	drawStickerSuggestionStrip()
	if s.players[0] != nil {
		t.Fatal("unknown frames must not guess an animation")
	}
	complete := meta
	complete.TotalFrames, complete.DurationMS = 2, 90
	stickerDetails.put(complete)
	stickerMedia.registerMemoryImage(strip, makeDistinctFramesStrip(32, 32, 2))
	drawStickerSuggestionStrip()
	if s.players[0] == nil || s.players[0].totalFrames != 2 || s.motionDeadline() != now.Add(90*time.Millisecond) {
		t.Fatal("an existing sprite URL hid the newly available frame count")
	}
	tile := suggestionTile(stickerSuggestionRect(), 0)
	before := r4CaptureRect(t, rr(tile.cx(), tile.cy(), 1, 1)).NRGBAAt(0, 0)
	*now = s.players[0].nextTick
	if !stickerSuggestionPoll() {
		t.Fatal("missing advance")
	}
	drawStickerSuggestionStrip()
	if after := r4CaptureRect(t, rr(tile.cx(), tile.cy(), 1, 1)).NRGBAAt(0, 0); after == before {
		t.Fatal("poster did not animate after retrieving the frame count")
	}
}

func TestStickerSuggestionRapidTypingAndSwitchCancelsLookup(t *testing.T) {
	setupSuggestionTest(t)
	started := make(chan struct{})
	cancelled := make(chan struct{})
	var lookups atomic.Int32
	online.c = testStickerMockClient(t, "777", func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/message/sticker/suggest/keywords":
			return testStickerOKResponse(r, `{"keywords":["ok","xin chào"],"word_search":2}`), nil
		case "/api/message/sticker/suggest/stickers":
			if lookups.Add(1) == 1 {
				close(started)
				<-r.Context().Done()
				close(cancelled)
				return nil, r.Context().Err()
			}
			return testStickerOKResponse(r, `{"sugg_sticker":[{"sticker_id":911,"cate_id":94,"type":1,"stickerUrl":"https://stc.zalocdn.com/frame.png"}]}`), nil
		}
		t.Errorf("unexpected route %s", r.URL.Path)
		return testStickerOKResponse(r, `{}`), nil
	})
	for _, word := range []string{"x", "xin", "xin c", "xin chào"} {
		draft = word
		stickerSuggestionOnDraftChanged()
	}
	s := &stickerSuggestions
	s.due = time.Now().Add(-time.Second)
	stickerSuggestionPoll()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("first request did not start")
	}
	selected, draft = 1, "ok"
	stickerSuggestionOnDraftChanged()
	select {
	case <-cancelled:
	case <-time.After(3 * time.Second):
		t.Fatal("request was not cancelled on conversation change")
	}
	s.due = time.Now().Add(-time.Second)
	stickerSuggestionPoll()
	online.wg.Wait()
	stickerSuggestionPoll()
	if lookups.Load() != 2 || !s.visible || s.threadID != "u43" || s.keyword != "ok" || len(s.items) != 1 || s.items[0].Item.ID != 911 {
		t.Fatal("a superseded lookup displaced the current suggestion")
	}
}
