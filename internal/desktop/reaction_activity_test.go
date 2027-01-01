package desktop

import (
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestVisibleReactionReceiptIsNotAnOrdinarySeen(t *testing.T) {
	testSocialState(t)
	w, sd, f, h, m, pops, oldReactions := win, sdlWindowLive, windowFocused, windowHidden, windowMinimized, popoutChats, reactionHits
	down := connectionDown.Swap(false)
	defer func() {
		win, sdlWindowLive, windowFocused, windowHidden, windowMinimized, popoutChats, reactionHits = w, sd, f, h, m, pops, oldReactions
		connectionDown.Store(down)
	}()
	win, sdlWindowLive, windowFocused, windowHidden, windowMinimized, popoutChats = 1, true, true, true, false, nil
	requests := make(chan string, 8)
	c := newSyncP2Client(t, "100", "999", func(req *http.Request) (*http.Response, error) {
		requests <- req.URL.Path
		return syncP2JSONResp(req, 200, `{"error_code":0,"data":{}}`), nil
	})
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("51", "Nhóm thử", 3)
	var wg sync.WaitGroup
	n := &network{ctx: t.Context(), c: c, current: "51", hidden: knownHiddenState(), wg: &wg, drafts: make(map[model.ID]string)}
	defer wg.Wait()
	n.sharing.enabled.Store(true)
	n.listenReactionActivity(func(off func()) { t.Cleanup(off) })
	online, live = n, true
	installGroups(s, 1)
	groups.personal = &organizer{Sharing: shareActivity{DefaultsApplied: true, Seen: true, Delivered: true}}
	choose(0)
	s.Add(unreadFixture("51", 500))
	groups.refresh()
	now := time.Now()
	r := &n.sharing.reactions
	key := receiptKey{"51", "9999999999999999991"}
	_ = c.Handle.Dispatch(t.Context(), event.Reaction{IsGroup: true, GroupID: "g51", SenderID: "72", ReactMsgID: key.mid, MsgID: "400", RType: 3})
	waitUntil(t, time.Second, func() bool { return len(r.incoming) > 0 }, "missing activity")
	hit := messageHit{y: top + 35, h: 20, m: inbox.Message{ID: "400", Self: true, ThreadID: "51", LastPeerReaction: key.mid.String()}}
	reactionHits = []messageHit{hit}
	n.drainReactions(now)
	if !r.pending[key] || len(r.delivered) != 1 || !r.seenDue.IsZero() {
		t.Fatal("hidden chat created an immediate seen receipt")
	}
	windowHidden = false
	windowFocused = true
	W, H = 1120, 860
	for _, block := range []func(){
		func() { n.passiveRestore = "51" },
		func() { reactionHits[0].y = -200 },
		func() { reactionHits[0].m.Self = false },
		func() { reactionHits[0].m.LastPeerReaction = "777" },
		func() { reactionHits[0].m.ThreadID = "52" },
		func() { groups.rows[0].IsE2EE = true },
		func() { sheet = &deskSheet{} },
	} {
		reactionHits[0] = hit
		block()
		n.drainReactions(now.Add(time.Second))
		if !r.seenDue.IsZero() || len(requests) > 0 {
			t.Fatal("ineligible reaction sent a receipt")
		}
		n.passiveRestore = ""
		groups.rows[0].IsE2EE = false
		sheet = nil
	}
	reactionHits[0] = hit
	n.drainReactions(now.Add(2 * time.Second))
	if r.seenDue.IsZero() {
		t.Fatal("reaction was presented without staging seen")
	}
	windowFocused = false
	n.drainReactions(now.Add(3 * time.Second))
	if r.result != nil || !r.seenDue.IsZero() {
		t.Fatal("focus changed before send")
	}
	windowFocused = true
	n.drainReactions(now.Add(4 * time.Second))
	n.drainReactions(now.Add(5 * time.Second))
	wg.Wait()
	n.drainReactions(now.Add(6 * time.Second))
	if len(requests) != 1 || <-requests != "/api/group/react_seen" || r.pending[key] || s.Stats().Unread != 1 {
		t.Fatal("reaction read changed normal messages or used wrong route")
	}
	n.drainReactions(now.Add(31 * time.Minute))
	wg.Wait()
	n.drainReactions(now.Add(32 * time.Minute))
	if len(requests) != 1 || <-requests != "/api/group/react_delivered" || len(r.delivered) != 0 || !r.deadline().IsZero() {
		t.Fatal("delivery timer did not drain cleanly")
	}
	key.mid = "9999999999999999992"
	r.incoming <- reactionNotice{key: key}
	n.drainReactions(now)
	n.sharing.updateSharing(shareActivity{})
	if len(r.pending) != 0 || len(r.delivered) != 0 || !r.deadline().IsZero() {
		t.Fatal("disabling sharing left queued receipts")
	}
}

func TestPreviewReactionClearCannotClearUnreadMessages(t *testing.T) {
	s := inbox.NewPrivate()
	defer s.Close()
	s.Add(unreadFixture("51", 501))
	p := applyPreviewsSnapshot([]byte(`{"clearUnreadsReact":[{"idTo":"51","lastMsgId":"9999","type":1,"isGroup":1}]}`), "100", "999", s, preloadSnapshot{})
	if s.Stats().Unread != 1 || len(p.reactionReads) != 1 || p.reactionReads[0].LastReactionID != "9999" {
		t.Fatal("reaction cursor mixed with message state")
	}
	r := reactionActivity{pending: map[receiptKey]bool{{"51", "9999"}: true, {"51", "10000"}: true, {"u51", "9000"}: true}}
	r.clearThrough(receiptKey{"51", "9999"})
	if len(r.pending) != 2 || !r.pending[receiptKey{"u51", "9000"}] || !r.pending[receiptKey{"51", "10000"}] {
		t.Fatal("cross-thread reaction clear")
	}
}

func TestReconnectReactionReadsOnlyAcceptRequestedConversations(t *testing.T) {
	c := newSyncP2Client(t, "100", "999", func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != "/api/react/gLastSn" {
			t.Errorf("bad route %s", req.URL.Path)
		}
		return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"clearUnreadInfo":[{"idTo":"51","type":1,"isGroup":1,"lastMsgId":"9007"},{"idTo":"51","type":1,"isGroup":0,"lastMsgId":"10000"},{"idTo":"77","type":1,"isGroup":0,"lastMsgId":"201"},{"idTo":"77","type":0,"isGroup":0,"lastMsgId":"99999"}]}}`), nil
	})
	out := fetchReactionCursors(t.Context(), c, map[model.ID]bool{"51": true, "u77": true})
	if len(out) != 2 || out[0].LastReactionID != "9007" || out[1].LastReactionID != "201" {
		t.Fatalf("unexpected cursors %+v", out)
	}
}
