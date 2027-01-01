package desktop

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"image/color"
	"net/http"
	"os"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func suggestionGIFPayload(t *testing.T, withSticker bool) string {
	t.Helper()
	g := gifTestItemPayload("suggested", "hello", 320, 180)
	g["gifUrl"] = "https://media1.giphy.com/media/suggested/preview.gif"
	obj := map[string]any{
		"expired_time": 60,
		"sugg_gif": []any{
			map[string]any{"id": 123}, // incomplete, must not shift the visible selection
			g,
		},
		"sugg_guggy": []any{g}, // a different sending path, disabled in PC defaults
	}
	if withSticker {
		obj["sugg_sticker"] = []any{
			map[string]any{"sticker_id": 777, "cate_id": 42, "type": 1, "stickerUrl": "https://zalo-api.zadn.vn/sticker/777.png"},
			map[string]any{"sticker_id": 778, "cate_id": 42, "type": 1, "stickerUrl": "https://zalo-api.zadn.vn/sticker/778.png"},
		}
	}
	b, err := json.Marshal(obj)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func installSuggestionGIFMock(t *testing.T, withSticker bool) *atomic.Int32 {
	t.Helper()
	raw := suggestionGIFPayload(t, withSticker)
	lookups := new(atomic.Int32)
	cfg := online.c.ChatDisplayConfig()
	cfg.SuggestedStickers = 1
	online.c = testChatDisplayClient(t, cfg, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/message/sticker/suggest/keywords":
			return testStickerOKResponse(r, `{"keywords":["xin chào"],"word_search":2}`), nil
		case "/api/message/sticker/suggest/stickers":
			lookups.Add(1)
			return testStickerOKResponse(r, raw), nil
		case "/api/social/profile/ping":
			// The local outbox marks presence on an accepted submission.
			return testStickerOKResponse(r, "{}"), nil
		}
		t.Errorf("unexpected suggestion request %s", r.URL.Path)
		return testStickerOKResponse(r, "{}"), nil
	})
	return lookups
}

func TestStickerSuggestionGIFSelectionAndWire(t *testing.T) {
	for _, direct := range []bool{true, false} {
		path, dest := "/api/group/gif", "grid"
		row := inbox.Row{ID: "g42"}
		if direct {
			path, dest = "/api/message/gif", "toid"
			row = inbox.Row{ID: "u42", Direct: true}
		}
		t.Run(dest, func(t *testing.T) {
			setupSuggestionTest(t)
			groups.rows[0] = row
			lookups := installSuggestionGIFMock(t, true)
			fetchSuggestionTest(t)
			s := &stickerSuggestions
			if s.size() != 2 || len(s.gifs) != 1 || s.gifs[0].ID != "suggested" {
				t.Fatalf("sticker limit applied to GIFs or invalid GIF leaked into strip: %+v", s.gifs)
			}
			if direct {
				if !stickerSuggestionKey(keyUpArrow) || !stickerSuggestionKey(keyRight) || s.selected != 1 || !stickerSuggestionKey(13) {
					t.Fatal("could not select the GIF immediately after the sticker")
				}
			} else {
				tile := suggestionTile(stickerSuggestionRect(), 1)
				if !stickerSuggestionClick(tile.cx(), tile.cy()) {
					t.Fatal("mouse missed GIF tile")
				}
			}
			if draft != "" || s.visible || len(online.requests) != 1 {
				t.Fatal("explicit selection must enqueue exactly one item and clear the draft")
			}
			op := <-online.requests
			if op.id != row.ID || op.direct != direct || op.action != "gif" || op.gifSource != 2 || op.sticker.ID != 0 {
				t.Fatalf("wrong action, source, or conversation: %+v", op)
			}
			client := newBizTestClient(t, "555002", func(r *http.Request) (*http.Response, error) {
				params := bizRequestParams(t, r)
				if r.Method != "POST" || r.URL.Path != path || params[dest] != "42" || params["src"] != float64(2) ||
					params["contentId"] != "suggested" ||
					params["width"] != float64(320) || params["height"] != float64(180) ||
					params["href"] != "https://media1.giphy.com/media/suggested/giphy.gif" ||
					params["thumb"] != "https://media1.giphy.com/media/suggested/200w.gif" {
					t.Errorf("incorrect GIF request %s %+v", r.URL.Path, params)
				}
				return testStickerOKResponse(r, `{"msgId":"12","clientId":"93"}`), nil
			})
			t.Cleanup(func() { clearRecentGIFs("555002") })
			if id, err := sendGIF(t.Context(), client, &op); err != nil || id != "12" {
				t.Fatalf("mock send id=%q err=%v", id, err)
			}
			draft = "xin chào"
			fetchSuggestionTest(t)
			if len(s.gifs) != 1 || lookups.Load() != 1 {
				t.Fatal("mixed suggestion cache discarded GIFs")
			}
		})
	}
}

func TestStickerSuggestionGIFOnlyAndThreadGuard(t *testing.T) {
	setupSuggestionTest(t)
	lookups := installSuggestionGIFMock(t, false)
	for range 2 {
		stickerSuggestionOnDraftChanged()
		stickerSuggestions.due = time.Now().Add(-time.Second)
		stickerSuggestionPoll()
		online.wg.Wait()
		stickerSuggestionPoll()
		s := &stickerSuggestions
		if !s.visible || len(s.items) != 0 || len(s.gifs) != 1 || lookups.Load() != 1 {
			t.Fatal("GIF-only result was dropped or confused with a sticker")
		}
		if !stickerSuggestionKey(keyUpArrow) || s.selected != 0 {
			t.Fatal("cannot select first GIF")
		}
		tile := suggestionTile(stickerSuggestionRect(), 0)
		selected = 1
		if stickerSuggestionKey(13) || stickerSuggestionClick(tile.cx(), tile.cy()) || draft == "" || len(online.requests) != 0 {
			t.Fatal("stale GIF sent into a different conversation")
		}
		stickerSuggestionPoll()
		selected = 0
	}
}

func TestGIFProviderIDSurvivesPickerAndHistory(t *testing.T) {
	for _, id := range []any{nil, "00123", "gif-id", 123} {
		value := gifTestItemPayload("sample", "example", 120, 70)
		delete(value, "id")
		var expected string
		if id != nil {
			value["id"] = id
			raw, _ := json.Marshal(id)
			expected = string(raw)
		}
		items, _ := parseGIFs(gifTestJSON(value))
		b, err := json.Marshal(items)
		if err != nil {
			t.Fatal(err)
		}
		var restored []gifItem
		if err := json.Unmarshal(b, &restored); err != nil || len(restored) != 1 || string(restored[0].ContentID) != expected {
			t.Fatalf("provider id %v changed on recent GIF round trip", id)
		}
	}
}

func TestStickerSuggestionGIFRejectsInvalidSources(t *testing.T) {
	for _, bad := range []string{
		`[{"id":"bad","gifUrl":"https://media1.giphy.com/media/bad/200w.gif"}]`,
		`[{"original":{"width":50,"height":100,"url":"https://mock.invalid/image"},"normal":{"url":"https://media1.giphy.com/media/a/thumb.gif"}}]`,
		`[{"original":{"width":0,"height":10,"url":"https://media1.giphy.com/media/a/a.gif"},"normal":{"url":"https://media1.giphy.com/media/a/b.gif"}}]`,
		`[{"original":{"width":5,"height":10,"url":"https://media1.giphy.com/media/a/a.gif"}}]`,
	} {
		if len(parseSuggestionGIFs([]byte(bad))) != 0 {
			t.Errorf("invalid GIF became sendable: %s", bad)
		}
	}
}

func TestStickerSuggestionGIFDoesNotClearOnRejectedSend(t *testing.T) {
	setupSuggestionTest(t)
	installSuggestionGIFMock(t, true)
	fetchSuggestionTest(t)
	online.requests = make(chan operation)
	tile := suggestionTile(stickerSuggestionRect(), 1)
	if !stickerSuggestionClick(tile.cx(), tile.cy()) || draft != "xin chào" || !stickerSuggestions.visible {
		t.Fatal("failed enqueue discarded draft or suggestions")
	}
	if stickerSuggestionKey(13) || draft != "xin chào" {
		t.Fatal("plain Enter must remain available to the draft")
	}
}

func TestStickerSuggestionGIFMotionSDL(t *testing.T) {
	s, now := setupStickerMotionSDL(t)
	obj := boardObject([]byte(suggestionGIFPayload(t, false)))
	s.items, s.gifs = nil, parseSuggestionGIFs(obj["sugg_gif"])
	if len(s.gifs) != 1 {
		t.Fatal("missing GIF")
	}
	old := gifAnims
	gifAnims = newGIFCache(gifCacheConfig{workers: 1, fetchFn: func(context.Context, string) ([]byte, bool, error) {
		t.Error("cached suggestion requested another resource")
		return nil, true, errors.New("unexpected download")
	}})
	t.Cleanup(func() {
		gifAnims.destroyAll()
		gifAnims = old
	})
	red, green := color.NRGBA{220, 15, 20, 255}, color.NRGBA{20, 200, 30, 255}
	raw := gifTestMakeAnimated(t, 24, 16, []gifTestFrameSpec{{col: red, delay: 10}, {col: green, delay: 10}}, 0)
	e := gifAnims.putRaw("https://media1.giphy.com/media/suggested/preview.gif", raw, *now)
	tile := suggestionTile(stickerSuggestionRect(), 0)
	read := func() color.NRGBA {
		drawStickerSuggestionStrip()
		return r4CaptureRect(t, rr(tile.cx(), tile.cy(), 1, 1)).NRGBAAt(0, 0)
	}
	if got := read(); got != red || !e.visible || !hasActiveTimelineGIFs() {
		t.Fatalf("first GIF frame not visible: %v", got)
	}
	*now = e.player.next
	if !tickTimelineGIFs(*now) || read() != green {
		t.Fatal("visible GIF failed to animate")
	}
	// Offscreen GIFs must not keep the frame clock running.
	s.items = make([]stickerMeta, 18)
	const poster = "sample://sticker/42/gif-viewport.png"
	stickerMedia.registerMemoryImage(poster, makeDistinctFramesStrip(32, 32, 1))
	for i := range s.items {
		s.items[i] = stickerMeta{Item: model.StickerItem{ID: i + 500, StickerURL: poster}}
	}
	frame++
	drawStickerSuggestionStrip()
	tickTimelineGIFs(now.Add(time.Second))
	if e.visible || hasActiveTimelineGIFs() {
		t.Fatal("a GIF outside the horizontal viewport kept animating")
	}
	s.items = nil
	drawStickerSuggestionStrip()
	stickerSuggestionHide()
	frame++
	tickTimelineGIFs(now.Add(time.Second))
	if e.visible || hasActiveTimelineGIFs() {
		t.Fatal("closed strip kept GIF animation running")
	}
}

func TestPopoutSuggestionGIFSelectionSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("SDL required")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	resetMultiWinTestState(t)
	setupSuggestionTest(t)
	live = false
	initSDL(true)
	live = true
	oldCache := gifAnims
	gifAnims = newGIFCache(gifCacheConfig{workers: 1, fetchFn: func(context.Context, string) ([]byte, bool, error) {
		t.Error("unexpected popout download")
		return nil, true, errors.New("unexpected download")
	}})
	defer func() {
		closeAllPopoutChats()
		destroyAllSubWindows()
		gifAnims.destroyAll()
		shutdown()
		gifAnims = oldCache
	}()
	forceMultiWindowForTest, subWindowHiddenForTest = true, true
	groups.store.DescribeFriend("42", "Một", "")
	groups.store.DescribeFriend("43", "Hai", "")
	mainDraft := draft
	pc := openPopoutChat("u43")
	if pc == nil || pc.sub == nil || pc.sub.renderer == 0 {
		t.Fatal("cannot create chat window")
	}
	sub := pc.sub
	sub.hidden, sub.minimized, sub.focused = false, false, true
	input := makeMultiWinEvent(0x303, sub.windowID)
	copy(input[12:44], "ok")
	handlePopoutChatSubEvent(sub, input)
	gifs := parseSuggestionGIFs(boardObject([]byte(suggestionGIFPayload(t, false)))["sugg_gif"])
	now := time.Now()
	raw := gifTestSimpleBytes(t, 16, 16, 2, 10)
	e := gifAnims.putRaw(gifs[0].Preview, raw, now)
	withRenderTarget(sub, func() {
		withChildChatContext(pc, func() {
			stickerSuggestions = stickerSuggestionState{
				owner: online, threadID: "u43", keyword: "ok", selected: -1, visible: true, gifs: gifs,
			}
			drawStickerSuggestionStrip()
			tile := suggestionTile(stickerSuggestionRect(), 0)
			if got := r4CaptureRect(t, rr(tile.cx(), tile.cy(), 1, 1)).NRGBAAt(0, 0); got.B != 200 {
				t.Fatalf("GIF not drawn on child renderer: %v", got)
			}
		})
	})
	frame += 3
	sub.dirty = false
	if !tickTimelineGIFs(e.player.next) || !sub.dirty || !e.visible {
		t.Fatal("main frame counter stopped child animation")
	}
	for _, code := range []int{keyUpArrow, 13} {
		ev := makeMultiWinEvent(0x300, sub.windowID)
		binary.LittleEndian.PutUint32(ev[20:24], uint32(code))
		handlePopoutChatSubEvent(sub, ev)
	}
	if draft != mainDraft || len(online.requests) != 1 {
		t.Fatal("child selection changed the main draft or duplicated the operation")
	}
	if op := <-online.requests; op.id != "u43" || op.action != "gif" || op.gif.ID != "suggested" {
		t.Fatalf("wrong child operation: %+v", op)
	}
}
