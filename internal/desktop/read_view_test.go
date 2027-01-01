package desktop

import (
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func unreadFixture(thread model.ID, id int) event.GroupMessage {
	return event.GroupMessage{GroupID: thread, Message: model.Message{
		MsgID: model.ID(fmt.Sprint(id)), GlobalMsgID: model.ID(fmt.Sprint(9000 + id)), CliMsgID: fmt.Sprint(1000 + id),
		MsgType: model.MsgTypeText, UIDFrom: "12", IDTo: thread, TimestampMS: int64(id), Content: "tin đến",
	}}
}

func TestReadOnlyAfterFocusedPresentation(t *testing.T) {
	testSocialState(t)
	w, sd, f, h, m, pc := win, sdlWindowLive, windowFocused, windowHidden, windowMinimized, popoutChats
	down := connectionDown.Swap(false)
	defer func() {
		win, sdlWindowLive, windowFocused, windowHidden, windowMinimized, popoutChats = w, sd, f, h, m, pc
		connectionDown.Store(down)
	}()
	win, sdlWindowLive, windowFocused, windowHidden, windowMinimized, popoutChats = 1, true, true, true, false, nil
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("51", "Mở chính", 2)
	s.Describe("52", "Cửa sổ rời", 2)
	var wg sync.WaitGroup
	requests := make(chan string, 3)
	c := newSyncP2Client(t, "100", "999", func(req *http.Request) (*http.Response, error) {
		requests <- req.URL.Path
		return syncP2JSONResp(req, 200, `{"error_code":0,"data":{}}`), nil
	})
	n := &network{ctx: t.Context(), c: c, current: "51", hidden: knownHiddenState(), wg: &wg, drafts: make(map[model.ID]string)}
	n.sharing.enabled.Store(true)
	n.sharing.incoming = make(chan incomingReceipt, 2)
	online, live = n, true
	installGroups(s, 2)
	groups.personal = &organizer{Sharing: shareActivity{DefaultsApplied: true, Seen: true}}
	choose(0)
	s.Add(unreadFixture("51", 500))
	s.Replay(unreadFixture("51", 501), "9500")
	groups.refresh()
	if groups.rows[0].Unread != 2 || !people[0].pending {
		t.Fatalf("hidden selected row must count live and F5: %+v", groups.rows[0])
	}
	hit := func(thread model.ID, id int) messageHit {
		return messageHit{y: top + 30, h: 34, m: inbox.Message{ID: fmt.Sprint(id), ClientID: fmt.Sprint(1000 + id), ThreadID: thread.String()}}
	}
	hits = []messageHit{hit("51", 501)}
	checkHidden := func(reason string) {
		t.Helper()
		if n.readPresentedChat() || len(n.sharing.pending) != 0 || s.Stats().Unread != 2 {
			t.Fatalf("cleared unread while %s", reason)
		}
	}
	checkHidden("hidden in tray")
	windowHidden, windowMinimized = false, true
	checkHidden("minimized")
	windowMinimized, windowFocused = false, false
	checkHidden("unfocused")
	windowFocused, groups.detached = true, true
	checkHidden("reading older history")
	groups.detached = false
	sheet = &deskSheet{}
	checkHidden("covered by a dialog")
	sheet = nil
	W, compactShowChat = 480, false
	checkHidden("showing only the compact sidebar")
	W = 1352
	hits = []messageHit{hit("52", 501)}
	checkHidden("stale layout from another chat")
	hits = []messageHit{hit("51", 500)}
	checkHidden("latest bubble has not arrived")
	hits = []messageHit{hit("51", 501)}
	s.Add(unreadFixture("51", 502))
	if n.readPresentedChat() || s.Stats().Unread != 3 {
		t.Fatal("a new arrival raced presentation of the previous frame")
	}
	groups.refresh()
	hits = []messageHit{hit("51", 502)}
	if !n.readPresentedChat() || len(n.sharing.pending) != 3 || s.Stats().Unread != 0 {
		t.Fatalf("foreground view missed arrivals: pending=%d stats=%+v", len(n.sharing.pending), s.Stats())
	}
	now := time.Now()
	n.drainActivitySafely(now)
	wg.Wait()
	n.drainActivitySafely(now.Add(time.Second))
	if len(requests) != 1 || <-requests != "/api/group/seenv2" || len(n.sharing.pending) != 0 {
		t.Fatal("main window did not acknowledge the group batch")
	}
	s.Add(unreadFixture("52", 503))
	groups.refresh()
	child := &popoutChatWindow{threadID: "52", slot: 1, sub: &sdlSubWindow{focused: true}}
	child.hits.hits, child.hits.visibleBottom = []messageHit{hit("52", 503)}, H-150
	popoutChats = []*popoutChatWindow{child}
	windowHidden, windowFocused = true, false
	child.comp.sheet = &deskSheet{}
	if n.readPresentedChat() {
		t.Fatal("child modal consumed unread")
	}
	child.comp.sheet = nil
	if !n.readPresentedChat() || n.current != "51" || len(n.sharing.pending) != 1 || !n.hasDrainableActivity() {
		t.Fatal("focused child did not stage its own receipt independently")
	}
	child.sub.focused = false
	n.drainActivitySafely(now.Add(2 * time.Second))
	wg.Wait()
	if len(requests) != 0 {
		t.Fatal("sent after child lost focus")
	}
	child.sub.focused = true
	n.drainActivitySafely(now.Add(3 * time.Second))
	wg.Wait()
	n.drainActivitySafely(now.Add(4 * time.Second))
	if len(requests) != 1 || <-requests != "/api/group/seenv2" || len(n.sharing.pending) != 0 || s.Stats().Unread != 0 {
		t.Fatal("child did not acknowledge its own group")
	}
	s.Add(unreadFixture("52", 504))
	s.Add(unreadFixture("52", 505))
	s.Recall("52", "9505")
	groups.refresh()
	child.hits.hits = []messageHit{hit("52", 505)}
	child.hits.hits[0].m.Recalled = true
	if n.readPresentedChat() || s.Stats().Unread != 1 {
		t.Fatal("tombstone alone consumed a different unread message")
	}
	child.hits.hits = append(child.hits.hits, hit("52", 504))
	if !n.readPresentedChat() || s.Stats().Unread != 0 || len(n.sharing.pending) != 1 {
		t.Fatal("latest recall prevented reading the previous visible message")
	}
	if _, ok := n.sharing.pending[receiptKey{"52", "504"}]; !ok {
		t.Fatal("receipt targeted a recalled message")
	}
	s.Mark(1, true)
	groups.refresh()
	if n.readPresentedChat() || s.Stats().Unread != 1 {
		t.Fatal("frame redraw removed an explicit manual mark")
	}
}

func TestReadCursorIsNotCloudPagination(t *testing.T) {
	s := inbox.NewPrivate()
	defer s.Close()
	s.ClearUnreadUpTo("51", "499")
	s.Replay(unreadFixture("51", 499), "")
	s.Replay(unreadFixture("51", 500), "9499")
	s.Replay(unreadFixture("51", 501), "9499")
	s.ReconcileLastSeen("51", "500")
	rows, _, _ := s.Snapshot(nil, nil)
	if rows[0].Unread != 1 || len(rows[0].UnreadReceipts) != 1 || rows[0].UnreadReceipts[0].Global != "501" {
		t.Fatalf("partial seen mixed msgId and globalMsgId: %+v", rows)
	}
	applyPreviewsWithCloud([]byte(`{"clearUnreads":[{"idTo":"51","isGroup":1},{"idTo":"51","isGroup":1,"lastMsgId":"0"}]}`), "100", "999", s)
	if s.Stats().Unread != 1 {
		t.Fatal("invalid watermark cleared real unread")
	}
	s.ReconcileLastSeen("51", "501")
	if s.Stats().Unread != 0 {
		t.Fatal("phone read did not reach the displayed head")
	}
	s.Add(unreadFixture("51", 502))
	s.Select(0)
	s.Select(-1)
	s.Add(unreadFixture("51", 503))
	if s.Stats().Unread != 1 {
		t.Fatal("local read suppressed the following arrival")
	}
}

func TestRestoredChatWaitsForUserInteractionBeforeSeen(t *testing.T) {
	testSocialState(t)
	w, sd, f, h, m, pc := win, sdlWindowLive, windowFocused, windowHidden, windowMinimized, popoutChats
	defer func() {
		win, sdlWindowLive, windowFocused, windowHidden, windowMinimized, popoutChats = w, sd, f, h, m, pc
	}()
	win, sdlWindowLive, windowFocused, windowHidden, windowMinimized, popoutChats = 1, true, true, false, false, nil
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("51", "Nhóm đã mở lần trước", 3)
	n := &network{ctx: t.Context(), hidden: knownHiddenState(), drafts: map[model.ID]string{}, restore: "51"}
	online, live = n, true
	installGroups(s, 1)
	restoreChatSelection(0)
	s.Add(unreadFixture("51", 501))
	groups.refresh()
	hits = []messageHit{{y: top + networkBannerHeight() + 32, h: 30, m: inbox.Message{ID: "501", ThreadID: "51", ClientID: "1501"}}}
	acknowledgeRestoredChatAt(navW+10, top+55)
	if n.readPresentedChat() || s.Stats().Unread != 1 {
		t.Fatal("startup or sidebar click acknowledged an unopened message")
	}
	if _, ok := n.focusedSeenView(); ok {
		t.Fatal("queued receipt bypassed the automatic restore guard")
	}
	sheet = &deskSheet{}
	acknowledgeRestoredChatAt(chatLeft()+10, top+55)
	sheet = nil
	if n.readPresentedChat() {
		t.Fatal("covered chat was acknowledged")
	}
	acknowledgeRestoredChatAt(chatLeft()+10, top+networkBannerHeight()+55)
	if !n.readPresentedChat() || s.Stats().Unread != 0 {
		t.Fatal("interacting with a focused restored chat did not acknowledge its displayed head")
	}
}

func TestReconcilePrioritizesAllUnreadAndKeepsSuccessfulBatches(t *testing.T) {
	s := inbox.NewPrivate()
	defer s.Close()
	for i := 1; i <= 253; i++ {
		event := unreadFixture(model.ID(fmt.Sprint(1000+i)), 500+i)
		if i <= 51 {
			s.Add(event)
		} else {
			s.Backfill(event)
		}
	}
	calls := 0
	c := newSyncP2Client(t, "100", "999", func(req *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"clearUnreadInfo":[{"idTo":"1051","isGroup":1,"lastMsgId":"551"}]}}`), nil
		}
		return syncP2JSONResp(req, 200, `{"error_code":42,"error_message":"second batch unavailable"}`), nil
	})
	n := &network{ctx: t.Context(), c: c}
	rows, order, _ := s.Snapshot(nil, nil)
	ids := n.unreadReconcileIDs(rows, order)
	if len(ids) != 251 || ids[0] != "1051" || ids[50] != "1001" {
		t.Fatalf("older unread threads missing or deprioritized: %v", ids)
	}
	if err := n.reconcileStoredUnread(s); err == nil {
		t.Fatal("second batch failure was silently ignored")
	}
	if calls != 2 || s.Stats().Unread != 50 {
		t.Fatalf("partial success lost: calls=%d unread=%d", calls, s.Stats().Unread)
	}
}
