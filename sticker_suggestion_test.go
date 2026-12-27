package main

import (
	"net/http"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestStickerSuggestionDebounceAndStaleResultGuard(t *testing.T) {
	oldGroups, oldOnline, oldLocal := groups, online, local
	oldPeople, oldSelected, oldDraft := people, selected, draft
	oldLive, oldSettings, oldState := live, settingsUI, stickerSuggestions
	defer func() {
		groups, online, local = oldGroups, oldOnline, oldLocal
		people, selected, draft = oldPeople, oldSelected, oldDraft
		live, settingsUI, stickerSuggestions = oldLive, oldSettings, oldState
	}()

	client := testStickerMockClient(t, "777", func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/api/message/sticker/suggest/keywords":
			return testStickerOKResponse(req, `{"keywords":["xin chào"]}`), nil
		case "/api/message/sticker/suggestion", "/api/message/sticker/suggest/stickers":
			return testStickerOKResponse(req, `{"stickers":[{"id":777,"cateId":42,"type":1,"text":"Xin chào","stickerUrl":"https://cdn.invalid/777.png"}]}`), nil
		default:
			return testStickerOKResponse(req, `{}`), nil
		}
	})
	store := inbox.NewPrivate()
	defer store.Close()
	groups = &groupView{store: store, rows: []inbox.Row{{ID: "u42", Direct: true}}}
	people = []thread{{name: "Bạn"}}
	selected, draft, live, local = 0, "xin chào", true, nil
	settingsUI.prefs.SuggestSticker = true
	online = &network{c: client, ctx: t.Context()}
	online.hidden.ready = true
	online.hidden.phase = hiddenReady
	stickerSuggestions = stickerSuggestionState{}

	stickerSuggestionOnDraftChanged()
	if !stickerSuggestions.pending || stickerSuggestions.keyword != "chào" {
		t.Fatalf("draft did not schedule suggestion: %+v", stickerSuggestions)
	}
	stickerSuggestions.due = time.Now().Add(-time.Second)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		stickerSuggestionPoll()
		if len(stickerSuggestions.items) == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(stickerSuggestions.items) != 1 || stickerSuggestions.items[0].Item.ID != 777 {
		t.Fatalf("suggestion was not applied: %+v", stickerSuggestions)
	}
	oldGen := stickerSuggestions.gen
	stickerSuggestions.gen++
	stickerSuggestions.ch <- stickerSuggestionResult{gen: oldGen, threadID: "u42", keyword: "chào", items: []stickerMeta{{Item: model.StickerItem{ID: 999}}}}
	stickerSuggestionPoll()
	if stickerSuggestions.items[0].Item.ID != 777 {
		t.Fatal("stale result replaced current suggestion")
	}
}

func TestStickerSuggestionKeywordUsesLastToken(t *testing.T) {
	if got := stickerSuggestionKeyword("xin chào!!!"); got != "chào" {
		t.Fatalf("got %q", got)
	}
	if got := stickerSuggestionKeyword("a"); got != "" {
		t.Fatalf("short token should not query, got %q", got)
	}
}
