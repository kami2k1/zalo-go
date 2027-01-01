package desktop

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestStickerSuggestionPhraseMatching(t *testing.T) {
	d := parseStickerDictionary([]byte(`{"keywords":["xin chào","xin chao","cam on","a","ok","hai ba bon"],"word_search":"2"}`))
	for text, want := range map[string]string{"  Xin Chào ": "xin chào", "cảm ơn": "cam on", "a": "a", "OK": "ok", "hi OK": "", "ok!": "", "#ok": "", "\nok": "", "hai ba bon": "", "xin chào\nạ": "", "chào": ""} {
		if got := d.match(stickerSuggestionKeyword(text)); got != want {
			t.Errorf("%q => %q, want %q", text, got, want)
		}
	}
}

func TestStickerSuggestionOnlyRequestsKnownPhrasesAndCaches(t *testing.T) {
	var dictionary, lookups atomic.Int32
	client := testStickerMockClient(t, "667", func(r *http.Request) (*http.Response, error) {
		if r.Method != "GET" {
			t.Errorf("bad method %s", r.Method)
		}
		switch r.URL.Path {
		case "/api/message/sticker/suggest/keywords":
			dictionary.Add(1)
			return testStickerOKResponse(r, `{"keywords":["xin chào","ok","cam on"],"word_search":2}`), nil
		case "/api/message/sticker/suggest/stickers":
			lookups.Add(1)
			p := decryptTestParams(t, r.URL.Query().Get("params"))
			if p["keyword"] != "xin chào" || p["gif"] != float64(1) || p["guggy"] != float64(0) {
				t.Errorf("sent wrong query %#v", p)
			}
			return testStickerOKResponse(r, `{"sugg_sticker":[{"sticker_id":771,"cate_id":42,"type":1,"stickerUrl":"https://zalo-api.zadn.vn/sticker/771.png"}],"sugg_gif":[{"id":888}],"expired_time":60}`), nil
		default:
			t.Errorf("unexpected route %s", r.URL.Path)
			return testStickerOKResponse(r, "{}"), nil
		}
	})
	var cache stickerSuggestionCache
	for _, phrase := range []string{"unknown ok", "secret", "xin chào", "xin chào"} {
		result := cache.fetch(t.Context(), client, phrase)
		if len(result.gifs) != 0 {
			t.Fatal("ID-only GIF was accepted as a sendable suggestion")
		}
		got := result.items
		if phrase == "xin chào" {
			if len(got) != 1 || got[0].Item.ID != 771 || got[0].cateID() != 42 {
				t.Fatalf("bad sticker data %+v", got)
			}
		} else if len(got) > 0 {
			t.Fatal("suggested for a non-keyword")
		}
	}
	if dictionary.Load() != 1 || lookups.Load() != 1 {
		t.Fatalf("requests dictionary=%d suggestions=%d", dictionary.Load(), lookups.Load())
	}
}

func setupSuggestionTest(t *testing.T) {
	saveHiddenTestGlobals(t)
	oldEditor, oldDraft, oldReply, oldState, oldPref, oldTray := editor, draft, replyTo, stickerSuggestions, settingsUI.prefs.SuggestSticker, composerTray
	store := inbox.NewPrivate()
	var wg sync.WaitGroup
	client := testStickerMockClient(t, "777", func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/api/message/sticker/suggest/keywords":
			return testStickerOKResponse(req, `{"keywords":["xin chào","ok"],"word_search":2}`), nil
		case "/api/message/sticker/suggest/stickers":
			return testStickerOKResponse(req, `{"sugg_sticker":[{"sticker_id":777,"cate_id":42,"type":1,"stickerUrl":"https://cdn.invalid/777.png"},{"sticker_id":776,"cate_id":42,"status":1,"stickerUrl":"https://cdn.invalid/776.png"}],"expired_time":60}`), nil
		default:
			return testStickerOKResponse(req, "{}"), nil
		}
	})
	t.Cleanup(func() {
		stickerSuggestionHide()
		wg.Wait()
		store.Close()
		editor, draft, replyTo, stickerSuggestions, settingsUI.prefs.SuggestSticker, composerTray = oldEditor, oldDraft, oldReply, oldState, oldPref, oldTray
	})
	W, H, infoOpen = 1280, 800, false
	groups = &groupView{store: store, rows: []inbox.Row{{ID: "u42", Direct: true}, {ID: "u43", Direct: true}}}
	people = []thread{{name: "Bạn"}, {name: "Khác"}}
	selected, draft, live, local, focus = 0, "xin chào", true, nil, "draft"
	sheet, modalTitle, replyTo = nil, "", nil
	editor = draftEditor{}
	clearComposerTray()
	settingsUI.prefs.SuggestSticker = true
	online = &network{c: client, ctx: t.Context(), hidden: knownHiddenState(), requests: make(chan operation, 4), wg: &wg}
	stickerSuggestions = stickerSuggestionState{}
}

func fetchSuggestionTest(t *testing.T) {
	t.Helper()
	stickerSuggestionOnDraftChanged()
	if !stickerSuggestions.pending || stickerSuggestions.visible || stickerSuggestions.keyword != "xin chào" {
		t.Fatalf("unexpected schedule %+v", stickerSuggestions)
	}
	if dl := nextDeadline(time.Now()); dl.IsZero() || dl.After(stickerSuggestions.due) {
		t.Fatal("idle loop missed debounce deadline")
	}
	stickerSuggestions.due = time.Now().Add(-time.Second)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		stickerSuggestionPoll()
		if stickerSuggestions.visible {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !stickerSuggestions.visible || len(stickerSuggestions.items) != 1 || stickerSuggestions.items[0].Item.ID != 777 || stickerSuggestions.selected != -1 {
		t.Fatalf("unexpected results %+v", stickerSuggestions)
	}
}
func TestStickerSuggestionDebounceAndStaleResultGuard(t *testing.T) {
	setupSuggestionTest(t)
	fetchSuggestionTest(t)
	if stickerSuggestionKey(13) || draft != "xin chào" || len(online.requests) != 0 {
		t.Fatal("plain Enter was stolen")
	}
	stickerSuggestionOnDraftChanged()
	old := make(chan stickerSuggestionResult, 1)
	stickerSuggestions.ch = old
	draft = "ok"
	stickerSuggestionOnDraftChanged()
	old <- stickerSuggestionResult{items: []stickerMeta{{Item: model.StickerItem{ID: 999}}}}
	stickerSuggestionPoll()
	if stickerSuggestions.visible || stickerSuggestions.ch != nil {
		t.Fatal("stale result applied")
	}
	selected = 1
	stickerSuggestionPoll()
	if stickerSuggestions.pending || stickerSuggestions.owner != nil {
		t.Fatal("suggestions survived switch")
	}
	for _, block := range []func(){func() { settingsUI.prefs.SuggestSticker = false }, func() { groups.rows[1].IsE2EE = true }, func() { focus = "find" }, func() { groups.rows[1].Left = true }} {
		settingsUI.prefs.SuggestSticker = true
		groups.rows[1] = inbox.Row{ID: "u43", Direct: true}
		focus = "draft"
		block()
		stickerSuggestionOnDraftChanged()
		if stickerSuggestions.pending {
			t.Fatal("started lookup for unavailable composer")
		}
	}
}
func TestStickerSuggestionExplicitSelectionAndMouseBounds(t *testing.T) {
	setupSuggestionTest(t)
	fetchSuggestionTest(t)
	r := stickerSuggestionRect()
	if !stickerSuggestionClick(r.X+15, r.Y+2) || !stickerSuggestionClick(r.X+1, r.Y+36) || len(online.requests) != 0 {
		t.Fatal("padding sent sticker")
	}
	if !stickerSuggestionKey(keyUpArrow) || !stickerSuggestionKey(13) || draft != "" || len(online.requests) != 1 {
		t.Fatal("explicit keyboard selection did not send")
	}
	if op := <-online.requests; op.action != "sticker" || op.id != "u42" || op.sticker.ID != 777 {
		t.Fatalf("wrong send %+v", op)
	}
	draft = "xin chào"
	fetchSuggestionTest(t)
	tile := suggestionTile(stickerSuggestionRect(), 0)
	if !stickerSuggestionClick(tile.cx(), tile.cy()) || draft != "" || len(online.requests) != 1 {
		t.Fatal("mouse did not send or clear text")
	}
}

func testChatDisplayClient(t *testing.T, cfg zalo.ChatDisplayConfig, handler func(*http.Request) (*http.Response, error)) *zalo.Client {
	t.Helper()
	raw, err := json.Marshal(zalo.SessionSnapshot{Version: 1, SelfID: "777", DecryptKey: testSyncP2Key, ChatDisplay: cfg, ServiceDomains: map[string]string{
		"chat": "https://mock.invalid", "group": "https://mock.invalid", "sticker": "https://mock.invalid",
	}})
	if err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(t.TempDir(), "session.json")
	if err := os.WriteFile(f, raw, 0600); err != nil {
		t.Fatal(err)
	}
	c, err := zalo.NewClient(zalo.Config{SessionFile: f, HTTPClient: &http.Client{Transport: fakeTransport(handler)}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func TestStickerSuggestionsRespectAccountTimingAndLimit(t *testing.T) {
	setupSuggestionTest(t)
	var calls atomic.Int32
	handler := func(req *http.Request) (*http.Response, error) {
		calls.Add(1)
		switch req.URL.Path {
		case "/api/message/sticker/suggest/keywords":
			return testStickerOKResponse(req, `{"keywords":["xin chào"],"word_search":2}`), nil
		case "/api/message/sticker/suggest/stickers":
			return testStickerOKResponse(req, `{"sugg_sticker":[{"sticker_id":1,"cate_id":22,"stickerUrl":"https://zalo-api.zadn.vn/sticker/1.png"},{"sticker_id":2,"cate_id":22,"stickerUrl":"https://zalo-api.zadn.vn/sticker/2.png"}]}`), nil
		default:
			t.Errorf("unexpected request %s", req.URL.Path)
			return testStickerOKResponse(req, "{}"), nil
		}
	}
	cfg := online.c.ChatDisplayConfig()
	cfg.SuggestedStickers, cfg.SuggestionDebounceMS = 1, 600
	online.c = testChatDisplayClient(t, cfg, handler)
	start := time.Now()
	stickerSuggestionOnDraftChanged()
	if due := stickerSuggestions.due; due.Before(start.Add(600*time.Millisecond)) || due.After(time.Now().Add(600*time.Millisecond)) {
		t.Fatal("did not respect server debounce")
	}
	if got := online.suggest.fetch(t.Context(), online.c, "xin chào").items; len(got) != 1 || got[0].Item.ID != 1 || calls.Load() != 2 {
		t.Fatalf("unexpected requested items %+v", got)
	}
	stickerSuggestionHide()
	cfg.SuggestedStickers = 0
	online.c = testChatDisplayClient(t, cfg, handler)
	stickerSuggestionOnDraftChanged()
	if stickerSuggestions.pending || online.suggest.fetch(t.Context(), online.c, "xin chào").size() != 0 || calls.Load() != 2 {
		t.Fatal("disabled feature fetched a suggestion")
	}
}

func TestStickerSuggestionNarrowScrollAndSettings(t *testing.T) {
	setupSuggestionTest(t)
	oldSettings, oldCompact := settingsUI, compactShowChat
	t.Cleanup(func() { settingsUI = oldSettings; compactShowChat = oldCompact })
	settingsUI.prefsLoaded = true
	W, compactShowChat = 480, true
	fetchSuggestionTest(t)
	for i := 1; i < 9; i++ {
		stickerSuggestions.items = append(stickerSuggestions.items, stickerMeta{Item: model.StickerItem{ID: 777 + i}})
	}
	r := stickerSuggestionRect()
	if r.H != 88 || suggestionContentWidth() <= r.W || suggestionSetting(r).X < r.right() {
		t.Fatalf("not a clipped strip %+v", r)
	}
	if !stickerSuggestionKey(keyUpArrow) || !stickerSuggestionKey(keyLeft) || stickerSuggestions.selected != 8 {
		t.Fatal("keyboard cannot reach last offscreen sticker")
	}
	if last := suggestionTile(r, 8); last.right() > r.right() || suggestionHit(last.cx(), last.cy()) != 8 || suggestionHit(r.X-2, last.cy()) != -1 {
		t.Fatal("offscreen or clipped tile sent")
	}
	if !stickerSuggestionWheel(r.cx(), r.cy(), 99) || suggestionOffset(r) != 0 || stickerSuggestions.selected != -1 || stickerSuggestionWheel(r.X-1, r.cy(), -1) {
		t.Fatal("wheel escaped the suggestion strip")
	}
	if !stickerSuggestionWheel(r.cx(), r.cy(), -99) || suggestionOffset(r) == 0 {
		t.Fatal("cannot scroll to settings")
	}
	gear := suggestionSetting(r)
	if !stickerSuggestionClick(gear.cx(), gear.cy()) || !settingsUI.open || settingsUI.tab != settingsTabUtilities || stickerSuggestions.visible || draft != "xin chào" || len(online.requests) > 0 {
		t.Fatal("settings did not open in Utilities without sending")
	}
}

func TestComposerStickerSuggestionsSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("SDL required")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	setupSuggestionTest(t)
	live = false // Start at desktop size, bypassing the login window constraints.
	initSDL(true)
	live = true
	defer shutdown()
	draft = ""
	currentDraft().insert("xin ")
	currentDraft().preedit = "chà"
	currentDraft().insert("chào")
	if draft != "xin chào" || !stickerSuggestions.pending {
		t.Fatalf("typing and committing IME did not schedule suggestions, draft=%q", draft)
	}
	stickerSuggestions.due = time.Now().Add(-time.Millisecond)
	deadline := time.Now().Add(2 * time.Second)
	for !stickerSuggestions.visible && time.Now().Before(deadline) {
		stickerSuggestionPoll()
		time.Sleep(time.Millisecond)
	}
	if !stickerSuggestions.visible {
		t.Fatal("typed phrase did not display suggestions")
	}
	// Render the composer, transcript and strip through the real chat layout.
	// Force the local fallback glyph so no CDN is involved in this test.
	stickerSuggestions.items[0] = stickerMeta{Item: model.StickerItem{ID: 777}}
	fill(0, 0, W, H, theme.bg)
	chat()
	if folder := os.Getenv("ZALO_SYNC_PREVIEW_DIR"); folder != "" {
		snap(filepath.Join(folder, "composer-suggestions.png"))
	}
	if !keyDown(keyUpArrow, false) || stickerSuggestions.selected != 0 {
		t.Fatal("the composer intercepted the arrow key")
	}
	if !keyDown(13, false) || draft != "" || len(online.requests) != 1 {
		t.Fatal("Enter did not send selected sticker")
	}
	if op := <-online.requests; op.action != "sticker" || op.id != "u42" {
		t.Fatalf("wrong command %q", op.action)
	}
}
