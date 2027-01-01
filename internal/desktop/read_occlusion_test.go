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

func TestReadOcclusionMatchesThePresentedWindow(t *testing.T) {
	for _, child := range []bool{false, true} {
		name := "main"
		if child {
			name = "popout"
		}
		t.Run(name, func(t *testing.T) {
			testSocialState(t)
			oldWin, oldLive, oldFocus, oldHidden, oldMin, oldChildren := win, sdlWindowLive, windowFocused, windowHidden, windowMinimized, popoutChats
			oldBanner, oldReactions := timelineBannerStackRect, reactionHits
			down := connectionDown.Swap(false)
			defer func() {
				win, sdlWindowLive, windowFocused, windowHidden, windowMinimized, popoutChats = oldWin, oldLive, oldFocus, oldHidden, oldMin, oldChildren
				timelineBannerStackRect, reactionHits = oldBanner, oldReactions
				connectionDown.Store(down)
			}()
			win, sdlWindowLive, windowFocused, windowHidden, windowMinimized, popoutChats = 1, true, !child, child, false, nil
			s := inbox.NewPrivate()
			defer s.Close()
			s.Describe("51", "first", 3)
			s.Describe("52", "second", 3)
			var wg sync.WaitGroup
			requests := make(chan string, 4)
			c := newSyncP2Client(t, "100", "999", func(req *http.Request) (*http.Response, error) {
				requests <- req.URL.Path
				return syncP2JSONResp(req, 200, `{"error_code":0,"data":{}}`), nil
			})
			n := &network{ctx: t.Context(), wg: &wg, c: c, hidden: knownHiddenState(), current: "51", drafts: map[model.ID]string{}}
			n.sharing.enabled.Store(true)
			n.sharing.incoming = make(chan incomingReceipt, 4)
			online, live = n, true
			installGroups(s, 2)
			groups.personal = &organizer{Sharing: shareActivity{DefaultsApplied: true, Seen: true}}
			choose(0)
			msg := unreadFixture("51", 501)
			s.Add(msg)
			groups.refresh()
			h := messageHit{x: 200, y: top + 62, w: 70, h: 22, m: inbox.Message{ID: "501", ClientID: "1501", ThreadID: "51"}}
			reaction := h
			reaction.m.Self = true
			reaction.m.LastPeerReaction = "522"
			key := receiptKey{"51", "522"}
			react := reactionActivity{pending: map[receiptKey]bool{key: true}}
			hitList := []messageHit{h}
			stack := rr(100, top+6, 380, 91)
			pc := &popoutChatWindow{slot: 0, threadID: "51", sub: &sdlSubWindow{focused: true}}
			if child {
				pc.hits.hits, pc.hits.visibleBottom = hitList, H-150
				pc.hits.reactionHits = []messageHit{reaction}
				pc.hits.bannerStackRect = stack
				timelineBannerStackRect = rect{}
				popoutChats = []*popoutChatWindow{pc}
			} else {
				hits, reactionHits = hitList, []messageHit{reaction}
				timelineBannerStackRect = stack
				n.passiveRestore = "51"
				acknowledgeRestoredChatAt(chatLeft()+30, top+70)
				if n.passiveRestore == "" {
					t.Fatal("banner click acknowledged an automatically restored chat")
				}
				acknowledgeRestoredChatAt(chatLeft()+30, top+120)
				if n.passiveRestore != "" {
					t.Fatal("timeline interaction did not acknowledge the restored chat")
				}
			}
			// Metadata may change before the next redraw. The old banner
			// is still physically on screen.
			groups.board, pc.tl.board = nil, nil
			v, ok := n.focusedSeenView()
			if !ok || v.visible(h) || react.visible(v) != (receiptKey{}) {
				t.Error("covered message or reaction treated as visible")
			}
			n.queueReceipt("51", msg.Message)
			now := time.Now()
			n.drainActivitySafely(now)
			wg.Wait()
			if len(requests) != 0 {
				t.Error("seen sent through a stacked banner")
			}
			if n.readPresentedChat() || s.Stats().Unread != 1 {
				t.Fatal("banner cleared unread before the message was shown")
			}
			if child {
				pc.hits.bannerStackRect = rect{}
				timelineBannerStackRect = stack
				pc.comp.sheet = &deskSheet{}
			} else {
				timelineBannerStackRect = rect{}
				sheet = &deskSheet{}
			}
			if n.readPresentedChat() {
				t.Fatal("dialog should cover the newly uncovered message")
			}
			if child {
				pc.comp.sheet = nil
			} else {
				sheet = nil
			}
			v, ok = n.focusedSeenView()
			if !ok || !v.visible(h) || react.visible(v) != key {
				t.Fatal("other window's banner hid an exposed bubble")
			}
			if !n.readPresentedChat() || s.Stats().Unread != 0 {
				t.Fatal("uncovered bubble did not clear the badge")
			}
			n.drainActivitySafely(now.Add(time.Second))
			wg.Wait()
			if len(requests) != 1 || <-requests != "/api/group/seenv2" {
				t.Fatalf("expected one seen on exposure")
			}
			if !child {
				timelineBannerStackRect = stack
				choose(1)
				if timelineBannerStackRect.W != 0 {
					t.Fatal("old banner leaked across chat selection")
				}
			}
		})
	}
}

func TestReadOcclusionAlbumTilesSDL(t *testing.T) {
	paint := albumJumpSDL(t, 48)
	oldMute := muteBannerDismissed
	defer func() { muteBannerDismissed = oldMute }()
	muteBannerDismissed = nil
	groups.rows[0].Muted = true
	groups.board = []inbox.Message{{ID: "300", Text: "Pin", At: 100}}
	paint()
	first := timelineBannerStackRect
	if first.W <= 0 || first.H <= 58 {
		t.Fatalf("missing two live banners: %+v", first)
	}
	// A tall album paints all its hit targets even when only its lower
	// rows are visible. Move one tile under the full stack deliberately.
	anchor := ""
	for _, h := range hits {
		bottom := h.y + h.h
		if bottom < top+75 && bottom > top-120 {
			groups.scrollPixels += top + 75 - bottom
			anchor = h.m.ID
			break
		}
	}
	if anchor == "" {
		t.Fatalf("no album tile near banner edge, hits=%d", len(hits))
	}
	paint()
	v, ok := online.focusedReadView()
	if !ok {
		t.Fatal("SDL fixture has no focused chat")
	}
	checked, open := false, false
	for _, h := range hits {
		if h.m.ID == anchor {
			checked = true
			if h.y+h.h <= top+58 || h.y+h.h > int(first.Y+first.H) {
				t.Fatalf("tile moved outside test band: bottom=%d", h.y+h.h)
			}
			if v.visible(h) {
				t.Error("a fully occluded album tile became a read candidate")
			}
		}
		if h.y >= int(first.Y+first.H) && h.y < v.bottom && v.visible(h) {
			open = true
		}
	}
	if !checked || !open {
		t.Fatalf("covered=%t adjacent=%t", checked, open)
	}
	groups.board = nil
	groups.rows[0].Muted = false
	paint()
	v, ok = online.focusedReadView()
	if !ok || timelineBannerStackRect.W != 0 {
		t.Fatal("last painted stack was not reset")
	}
	for _, h := range hits {
		if h.m.ID == anchor && v.visible(h) {
			return
		}
	}
	t.Fatal("uncovered album member stayed hidden")
}

func TestReadOcclusionPopoutResizeSDL(t *testing.T) {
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
	defer func() { closeAllPopoutChats(); destroyAllSubWindows(); shutdown() }()
	forceMultiWindowForTest, subWindowHiddenForTest = true, true
	oldBanner := timelineBannerStackRect
	defer func() { timelineBannerStackRect = oldBanner }()
	groups.store.Describe("51", "Fixture", 3)
	groups.store.Add(unreadFixture("51", 501))
	installGroups(groups.store, 1)
	pc := openPopoutChat("51")
	if pc == nil || pc.sub == nil || pc.sub.renderer == 0 {
		t.Fatal("missing child renderer")
	}
	sub := pc.sub
	sub.hidden, sub.minimized, sub.focused = false, false, true
	windowFocused = false
	groups.rows[pc.slot].Muted = true
	pc.tl.board = []inbox.Message{{ID: "400", Text: "Pin", At: 100}}
	timelineBannerStackRect = rr(20, top+10, 180, 22)
	draw := func() { sub.dirty = true; renderAllDirtySubWindows() }
	draw()
	r := pc.hits.bannerStackRect
	if r.H <= 58 || len(pc.hits.hits) == 0 {
		t.Fatalf("no painted stack or hit in child: %+v, %d", r, len(pc.hits.hits))
	}
	v, ok := online.focusedReadView()
	h := messageHit{x: int(r.X) + 35, y: top + 62, w: 70, h: 20, m: inbox.Message{ThreadID: "51"}}
	if !ok || v.visible(h) {
		t.Error("child used the main window's smaller stack")
	}
	sub.focused = false
	if _, ok = online.focusedReadView(); ok {
		t.Fatal("unfocused child still supplied visibility")
	}
	sub.focused = true
	groups.rows[pc.slot].Muted = false
	pc.tl.board = nil
	e := makeMultiWinEvent(0x200, sub.windowID)
	e[12] = sdlWindowEventSizeChanged
	handleSubWindowEvent(sub, e)
	if _, ok = online.focusedReadView(); ok {
		t.Fatal("resized child used hits before the next presentation")
	}
	draw()
	v, ok = online.focusedReadView()
	if !ok || !v.visible(h) || pc.hits.bannerStackRect.W != 0 {
		t.Fatal("stale child banner after resize/redraw")
	}
	if timelineBannerStackRect.H != 22 {
		t.Fatal("child redraw changed main window's banner")
	}
}

func TestReadOcclusionUsesPaintedHeightAndNetworkClip(t *testing.T) {
	// The network notice moves the clipping plane. Both it and the
	// banner stack use absolute screen coordinates.
	if got := presentedChatTop(top+34, rr(10, top+4, 200, 50)); got != top+54 {
		t.Fatalf("single pin and network notice were added twice: %d", got-top)
	}
	if got := presentedChatTop(top+60, rr(10, top+6, 200, 40)); got != top+60 {
		t.Fatal("a short chat banner incorrectly lifted the network clip")
	}
	if got := presentedChatTop(top, rr(10, top+6, 0, 40)); got != top {
		t.Fatal("an empty rectangle occluded the chat")
	}
}
