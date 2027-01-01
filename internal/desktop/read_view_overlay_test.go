package desktop

import (
	"net/http"
	"os"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestReadViewStickerStripOnlyCoversItsOwnBubbles(t *testing.T) {
	v := chatReadView{low: 150, bottom: 600, suggestions: shellRect{200, 512, 300, 88}}
	h := messageHit{x: 220, y: 540, w: 90, h: 35}
	if v.visible(h) {
		t.Fatal("acknowledged a message under the suggestion strip")
	}
	h.x = 550
	if !v.visible(h) {
		t.Fatal("a short suggestion strip blocked the whole chat")
	}
	h.m.DeletedForMe = true
	if v.visible(h) {
		t.Fatal("deleted message was acknowledged")
	}
}

func TestReadViewCoveredTimeline(t *testing.T) {
	for _, child := range []bool{false, true} {
		window := "main"
		if child {
			window = "popout"
		}
		for _, cover := range []string{"drag", "pins", "composer", "search"} {
			t.Run(window+"/"+cover, func(t *testing.T) {
				testSocialState(t)
				oldWin, oldLive, oldFocus, oldHidden, oldMin, oldChats := win, sdlWindowLive, windowFocused, windowHidden, windowMinimized, popoutChats
				oldDrag, oldPin, oldBar := dragDropOverlay, pinOpen, composerBarPop
				oldSearch := searchInChat
				down := connectionDown.Swap(false)
				defer func() {
					win, sdlWindowLive, windowFocused, windowHidden, windowMinimized, popoutChats = oldWin, oldLive, oldFocus, oldHidden, oldMin, oldChats
					dragDropOverlay, pinOpen, composerBarPop = oldDrag, oldPin, oldBar
					searchInChat = oldSearch
					connectionDown.Store(down)
				}()
				win, sdlWindowLive, windowFocused, windowHidden, windowMinimized, popoutChats = 1, true, !child, child, false, nil
				s := inbox.NewPrivate()
				defer s.Close()
				s.Describe("51", "Fixture", 3)
				var wg sync.WaitGroup
				requests := make(chan string, 4)
				c := newSyncP2Client(t, "100", "999", func(req *http.Request) (*http.Response, error) {
					requests <- req.URL.Path
					return syncP2JSONResp(req, 200, `{"error_code":0,"data":{}}`), nil
				})
				n := &network{ctx: t.Context(), wg: &wg, c: c, hidden: knownHiddenState(), current: "51", drafts: map[model.ID]string{}}
				n.sharing.enabled.Store(true)
				n.sharing.incoming = make(chan incomingReceipt, 2)
				online, live = n, true
				installGroups(s, 1)
				groups.personal = &organizer{Sharing: shareActivity{DefaultsApplied: true, Seen: true}}
				choose(0)
				msg := unreadFixture("51", 501)
				s.Add(msg)
				groups.refresh()
				hits = []messageHit{{y: top + 100, h: 30, m: inbox.Message{ID: "501", ClientID: "1501", ThreadID: "51"}}}
				board := []inbox.Message{{ID: "400", Text: "Pin"}}
				pc := &popoutChatWindow{threadID: "51", slot: 0, sub: &sdlSubWindow{focused: true}}
				if child {
					pc.hits.hits, pc.hits.visibleBottom = hits, H-150
					popoutChats = []*popoutChatWindow{pc}
				}
				setCover := func(open bool) {
					if child {
						pc.comp.dragDropOverlay.active = open && cover == "drag"
						pc.tl.pinOpen, pc.tl.board = open && cover == "pins", board
						pc.comp.composerBarPop.open = open && cover == "composer"
						pc.search.open = open && cover == "search"
					} else {
						dragDropOverlay.active = open && cover == "drag"
						pinOpen, groups.board = open && cover == "pins", board
						composerBarPop.open = open && cover == "composer"
						searchInChat = open && cover == "search"
					}
				}
				setCover(true)
				if !child {
					n.passiveRestore = "51"
					acknowledgeRestoredChatAt(chatLeft()+30, top+100)
					if n.passiveRestore == "" {
						t.Error("overlay interaction acknowledged automatically restored chat")
					}
					n.passiveRestore = ""
				}
				n.queueReceipt("51", msg.Message)
				now := time.Now()
				n.drainActivitySafely(now)
				wg.Wait()
				if len(requests) != 0 {
					t.Errorf("live receipt sent under overlay: %s", <-requests)
				}
				if n.readPresentedChat() || s.Stats().Unread != 1 {
					t.Fatalf("covered bubble consumed unread: unread=%d", s.Stats().Unread)
				}
				setCover(false)
				if !n.readPresentedChat() || s.Stats().Unread != 0 {
					t.Fatal("uncovered bubble did not clear unread")
				}
				n.drainActivitySafely(now.Add(time.Second))
				wg.Wait()
				if len(requests) != 1 || <-requests != "/api/group/seenv2" {
					t.Fatal("expected exactly one group acknowledgement after exposing the chat")
				}
			})
		}
	}
}

func TestReadViewDragOverlaySDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("SDL required")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	resetMultiWinTestState(t)
	testSocialState(t)
	oldDrag := dragDropOverlay
	defer func() { dragDropOverlay = oldDrag }()
	initSDL(true)
	defer shutdown()
	windowFocused, windowHidden, windowMinimized = true, false, false
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("51", "Fixture", 3)
	online, live = &network{ctx: t.Context(), current: "51", hidden: knownHiddenState(), drafts: map[model.ID]string{}}, true
	installGroups(s, 1)
	choose(0)
	s.Add(unreadFixture("51", 501))
	groups.refresh()
	setDragDropOverlay(true, chatLeft()+20, top+100)
	scene()
	api.RenderPresent(renderer)
	if !dragDropOverlay.active || len(hits) == 0 || hits[0].m.ID != "501" {
		t.Fatalf("missing overlay or underlying bubble: active=%v hits=%d", dragDropOverlay.active, len(hits))
	}
	if online.readPresentedChat() || s.Stats().Unread != 1 {
		t.Fatal("SDL rendered a drop target over the message but consumed its unread badge")
	}
	setDragDropOverlay(false, 0, 0)
	scene()
	api.RenderPresent(renderer)
	if !online.readPresentedChat() || s.Stats().Unread != 0 {
		t.Fatal("SDL did not read the uncovered message")
	}
}

func TestReadViewUnseenBehindOutgoingSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("SDL required")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	resetMultiWinTestState(t)
	testSocialState(t)
	initSDL(true)
	defer shutdown()
	windowFocused, windowHidden, windowMinimized = true, false, false
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("51", "Fixture", 3)
	n := &network{ctx: t.Context(), current: "51", hidden: knownHiddenState(), drafts: map[model.ID]string{}}
	n.sharing.enabled.Store(true)
	online, live = n, true
	installGroups(s, 1)
	groups.personal = &organizer{Sharing: shareActivity{DefaultsApplied: true, Seen: true}}
	choose(0)
	s.Add(unreadFixture("51", 501))
	// Self messages from another device can arrive while this window is hidden.
	for id := 502; id <= 525; id++ {
		sent := unreadFixture("51", id)
		sent.IsSelf, sent.UIDFrom, sent.Content = true, "0", "sent by me on another device"
		s.Add(sent)
	}
	groups.refresh()
	scene()
	api.RenderPresent(renderer)
	if len(hits) == 0 || !groups.rows[0].LastSelf || s.Stats().Unread != 1 {
		t.Fatal("missing unread behind outgoing messages")
	}
	for _, h := range hits {
		if h.m.ID == "501" {
			t.Fatal("fixture must keep the unread outside the viewport")
		}
	}
	// The first render reconciles outgoing delivery states and invalidates
	// the first snapshot. The next frame must still keep the badge.
	groups.refresh()
	scene()
	api.RenderPresent(renderer)
	if n.readPresentedChat() || s.Stats().Unread != 1 || len(n.sharing.pending) != 0 {
		t.Fatalf("only my outgoing messages were visible, unread=%d staged=%d", s.Stats().Unread, len(n.sharing.pending))
	}
	groups.scroll(6)
	groups.scroll(6)
	scene()
	api.RenderPresent(renderer)
	// At the top, the oldest bubble stays at the top of a full viewport.
	// Do not require it to be the only item (at the bottom of a blank chat).
	v, exposed := n.focusedReadView()
	found := false
	for _, h := range hits {
		if h.m.ID == "501" && exposed && v.visible(h) {
			found = true
		}
	}
	if !found {
		t.Fatalf("unread not visible: exposed=%t hits=%d offset=%d pixels=%d page=%d", exposed, len(hits), groups.pageOffset, groups.scrollPixels, len(groups.page))
	}
	if !n.readPresentedChat() || s.Stats().Unread != 0 || len(n.sharing.pending) != 1 {
		t.Fatalf("scrolling to the unread bubble failed, hits=%d offset=%d", len(hits), groups.pageOffset)
	}
}
