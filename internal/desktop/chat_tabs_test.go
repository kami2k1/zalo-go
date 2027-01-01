package desktop

import (
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func tabFixture(t *testing.T) *network {
	t.Helper()
	testSocialState(t)
	oldSplit := settingsUI.prefs.PriorityOtherSplit
	settingsUI.prefs.PriorityOtherSplit = true
	t.Cleanup(func() { settingsUI.prefs.PriorityOtherSplit = oldSplit })
	groups.rows = []inbox.Row{
		{ID: "u11", Unread: 2, LastID: "9007199254740993", At: 80, Direct: true},
		{ID: "22", Unread: 3, LastID: "100", At: 90},
		{ID: "33", Unread: 1, LastID: "500", At: 100, Left: true},
		{ID: "44", Unread: 1, LastID: "600", At: 110, Removed: true},
		{ID: "55", Unread: 1, LastID: "650", At: 120, MarkOnly: true},
	}
	people = make([]thread, len(groups.rows))
	groups.personal = &organizer{Folders: chatFolders{Other: map[model.ID]bool{"22": true, "33": true, "44": true, "55": true}}}
	online = &network{hidden: knownHiddenState(), ctx: t.Context(), wg: &sync.WaitGroup{}, clearUnreads: make(chan event.ClearUnread, 4)}
	return online
}

func TestTabVisitsKeepConversationUnreadAcrossRestart(t *testing.T) {
	n := tabFixture(t)
	a, err := openArchive(t.TempDir(), "tab-fixture")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	n.archive = a
	if dots := chatTabDots(); dots != [2]bool{true, true} {
		t.Fatal(dots)
	}
	switchFolder(true)
	if dots := chatTabDots(); dots != [2]bool{} || groups.rows[1].Unread != 3 || groups.rows[0].Unread != 2 || n.markGeneration != 0 {
		t.Fatalf("tab read affected conversation: %v", dots)
	}
	var o organizer
	if err := a.personal(&o, false); err != nil {
		t.Fatal(err)
	}
	groups.personal = &o
	if chatTabDots() != [2]bool{} || o.TabSeen[1].ID != "100" {
		t.Fatalf("milestones after reopen %+v", o.TabSeen)
	}
	groups.rows[1].LastID = "101"
	if dots := chatTabDots(); dots != [2]bool{false, true} {
		t.Fatal(dots)
	}
	groups.rows[1].Muted = true
	if chatTabDots() != [2]bool{} {
		t.Fatal("muted conversation lit a tab")
	}
	groups.rows[1].Muted = false
	n.mutes = map[model.ID]int64{"22": -1}
	if chatTabDots() != [2]bool{} {
		t.Fatal("account mute was ignored")
	}
}

func TestTabReceiptRejectsWrongScopeAndPreservesPendingSeen(t *testing.T) {
	n := tabFixture(t)
	for _, raw := range []string{
		`{"type":2,"idTo":0,"sct":2,"ts":"100"}`,
		`{"type":2,"idTo":0,"sct":1,"lastMsgId":"99"}`,
		`{"type":2,"idTo":0,"sct":3,"ts":"100"}`,
	} {
		n.clearUnreads <- event.ClearUnread{Subchat: true, Raw: []byte(raw)}
	}
	n.drainEvents(time.Now())
	if chatTabDots() != [2]bool{true, true} || groups.personal.TabSeen[1].Time != 0 {
		t.Fatalf("stale or wrong scope %+v", groups.personal.TabSeen)
	}
	n.clearUnreads <- event.ClearUnread{Subchat: true, Raw: []byte(`{"type":2,"idTo":0,"sct":1,"lastMsgId":"100"}`)}
	n.drainEvents(time.Now())
	if n.markGeneration != 0 || chatTabDots() != [2]bool{true, false} || groups.rows[1].Unread != 3 {
		t.Fatal("tab clear affected ordinary messages")
	}
	if n.applyTabMarks([]zalo.TabSeen{{Tab: 0, MessageID: "99"}}) {
		t.Fatal("accepted stale reply")
	}
	other := &network{}
	if other.applyTabMarks([]zalo.TabSeen{{Tab: -1, MessageID: "9007199254740993"}}) {
		t.Fatal("cross-account reply")
	}
	groups.rows[1].LastID = "204"
	groups.rows[1].LastSelf = true
	groups.rows[1].UnreadReceipts = []inbox.UnreadReceipt{{ReceiptInfo: inbox.ReceiptInfo{Global: "97", Timestamp: 99}, Cursor: "100"}}
	if chatTabDots()[1] {
		t.Fatal("self preview re-lit old unread")
	}
}

func TestTabTimeUsesServerClockAndIDFallback(t *testing.T) {
	seen := tabMark{ID: "110", Time: 400}
	if (tabMark{ID: "120", Time: 399}).newerThan(seen, true) || (tabMark{ID: "130"}).newerThan(seen, true) {
		t.Fatal("overrode valid timestamp with ID")
	}
	if !(tabMark{ID: "109", Time: 401}).newerThan(seen, true) || !(tabMark{ID: "111"}).newerThan(tabMark{ID: "110"}, true) {
		t.Fatal("valid timestamp or ID fallback rejected")
	}
	var m tabMarks
	if !m.accept(zalo.TabSeen{Tab: -1, TimestampMS: 300}, true) || m.accept(zalo.TabSeen{Tab: -1, TimestampMS: 299}, true) {
		t.Fatal("remote time not monotonic")
	}
}

func TestTabSendCoalescesAndDoesNotSpin(t *testing.T) {
	n := tabFixture(t)
	var sent atomic.Int32
	n.c = newSyncP2Client(t, "100", "999", func(req *http.Request) (*http.Response, error) {
		if req.Method != "POST" || req.URL.Path != "/api/subtab/seen" {
			t.Errorf("unexpected receipt %s", req.URL.Path)
		}
		if sent.Add(1) == 1 {
			return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"status":1}}`), nil
		}
		return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"status":0}}`), nil
	})
	visitChatTabs(false, true)
	n.wg.Wait()
	for range 20 {
		n.pollTabMarks()
	}
	if sent.Load() != 1 || n.tabs.pending[1].ID != "100" {
		t.Fatal("lost pending batch or retried in loop")
	}
	visitChatTabs(true, false)
	for i := range 20 {
		groups.rows[1].LastID = string(rune('1' + i%8))
		visitChatTabs(false, true)
	}
	groups.rows[1].LastID = "125"
	visitChatTabs(true, false)
	n.wg.Wait()
	n.pollTabMarks()
	n.wg.Wait()
	n.pollTabMarks()
	if sent.Load() != 3 || n.tabs.sending != nil || n.tabs.pending != (tabMarks{}) || groups.personal.TabSeen[1].ID != "125" {
		t.Fatalf("bad coalescing calls=%d state=%+v", sent.Load(), n.tabs)
	}
}

func TestMergedUnreadTabAndTagPopoverAreIndependent(t *testing.T) {
	n := tabFixture(t)
	settingsUI.prefs.PriorityOtherSplit = false
	groups.rows[0].Unread = 0
	groups.order = []int{0, 1, 2, 3, 4}
	if a, b := conversationTabLabels(); a != "Tất cả" || b != "Chưa đọc" {
		t.Fatalf("tabs %s / %s", a, b)
	}
	W, H = 1200, 730
	shell := computeShellLayout(W, H, false)
	if shell.OtherTab.W <= 0 || shell.OtherTab.right() > shell.LabelFilterBtn.X {
		t.Fatal("missing or overlapped unread tab")
	}
	if !desktopClick(shell.OtherTab.cx(), shell.OtherTab.cy()) || !unread || groups.other {
		t.Fatal("second tab did not filter unread")
	}
	if v := groups.visible(); len(v) != 2 || v[0] != 1 || v[1] != 4 {
		t.Fatalf("unread rows %v", v)
	}
	if _, text, active := computeFilterPillWidth(); text != "Phân loại" || active {
		t.Fatal(text)
	}
	_, options := buildLabelFilterPopoverHits()
	for _, option := range options {
		if option.key == "status:unread" || option.key == "status:all" {
			t.Fatal("status duplicated in tag menu")
		}
	}
	clearConversationPill()
	if !unread || len(groups.visible()) != 2 {
		t.Fatal("clearing tag dismissed unread tab")
	}
	if !desktopClick(shell.PriorityTab.cx(), shell.PriorityTab.cy()) || unread || len(groups.visible()) != 3 {
		t.Fatal("all tab did not restore visible rows")
	}
	if n.tabs.pending != (tabMarks{}) || groups.personal.TabSeen != (tabMarks{}) {
		t.Fatal("merged list sent an archive receipt")
	}
}

func TestSubtabSearchAndForegroundDoNotClearRows(t *testing.T) {
	n := tabFixture(t)
	oldF, oldH, oldM := windowFocused, windowHidden, windowMinimized
	defer func() { windowFocused, windowHidden, windowMinimized = oldF, oldH, oldM }()
	windowFocused, windowHidden, windowMinimized = true, false, false
	activeNavTab, compactShowChat = TabMessages, false
	n.trackTabVisibility()
	focus = "search"
	n.trackTabVisibility()
	if m := groups.personal.TabSeen; m[0].ID != "9007199254740993" || m[1].ID != "" {
		t.Fatalf("wrong tab on hide %+v", m)
	}
	groups.rows[0].LastID = "9007199254740994"
	focus = ""
	n.trackTabVisibility()
	if groups.personal.TabSeen[0].ID != "9007199254740994" {
		t.Fatal("return to chat did not update tab")
	}
	windowFocused = false
	n.trackTabVisibility()
	groups.rows[0].LastID = "9007199254740995"
	n.trackTabVisibility()
	if groups.personal.TabSeen[0].ID == "9007199254740995" {
		t.Fatal("marked background arrival on idle tick")
	}
	windowFocused = true
	n.trackTabVisibility()
	if groups.personal.TabSeen[0].ID != "9007199254740995" || groups.rows[0].Unread != 2 || groups.rows[1].Unread != 3 {
		t.Fatal("wrong foreground state")
	}
}

func TestFolderMoveDoesNotRelightOldUnread(t *testing.T) {
	tabFixture(t)
	groups.rows[0].LastID = "103"
	applyFolders(chatFolders{Version: 2, Other: map[model.ID]bool{"u11": true, "22": true}})
	if chatTabDots()[1] || groups.rows[0].Unread != 2 {
		t.Fatal("move re-lit tab or changed unread")
	}
	groups.rows[0].LastID = "104"
	if !chatTabDots()[1] {
		t.Fatal("new incoming did not light tab")
	}
}

func TestTabPullWaitsForFreshRowsAndASocket(t *testing.T) {
	n := tabFixture(t)
	n.c = newSyncP2Client(t, "100", "999", func(req *http.Request) (*http.Response, error) {
		t.Errorf("tab pull used an HTTP route %s", req.URL.Path)
		return syncP2JSONResp(req, 200, "{}"), nil
	})
	n.tabs.needPull = true
	n.pullTabMarks()
	if !n.tabs.needPull || n.tabs.pulling != nil {
		t.Fatal("lost tab reconciliation before the first connection")
	}
	n.connected.Store(true)
	n.connectedAtMS.Store(11)
	n.preloading = true
	n.pullTabMarks()
	if !n.tabs.needPull || n.tabs.pulling != nil {
		t.Fatal("polled tabs before the F5 row refresh")
	}
	n.preloading = false
	n.pullTabMarks()
	if n.tabs.needPull || n.tabs.pulling == nil || n.tabs.connectionMS != 11 {
		t.Fatal("no tab reconciliation after delayed connection")
	}
	n.wg.Wait()
	n.pollTabMarks()
	for range 100 {
		n.pullTabMarks()
	}
	if n.tabs.pulling != nil {
		t.Fatal("tab reconciliation spun with no refresh or connection change")
	}
	n.connectedAtMS.Store(15)
	n.pullTabMarks()
	if n.tabs.pulling == nil {
		t.Fatal("reconnect did not fetch new tab marks")
	}
	n.wg.Wait()
	n.pollTabMarks()
}
