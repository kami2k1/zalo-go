package desktop

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestTransferredHistoryAppearsInSidebarWithoutRestart(t *testing.T) {
	testSocialState(t)
	a, err := openArchive(t.TempDir(), "100")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.close() })
	// The transfer has committed its data already. Exercise only the final
	// archive-to-sidebar/UI step, independently of the transport or codec.
	const tid model.ID = "u88"
	if err := a.flush([]record{{id: tid, msg: inbox.Message{
		ID: "10001", UID: "88", Sender: "Bạn 88", Plain: true,
		At: 1700004000000, Text: "Đồng bộ chạy ngầm",
	}}}); err != nil {
		t.Fatal(err)
	}
	s := inbox.NewPrivate()
	t.Cleanup(func() { s.Close() })
	installGroups(s, 0)
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	t.Cleanup(func() { cancel(); wg.Wait() })
	n := &network{ctx: ctx, archive: a, wg: &wg, bgSyncActions: make(chan func(), 16), hidden: knownHiddenState()}
	online = n
	apply := func() {
		t.Helper()
		n.refreshTransferredHistory()
		select {
		case fn := <-n.bgSyncActions:
			fn()
		case <-time.After(2 * time.Second):
			t.Fatal("missing sidebar completion callback")
		}
	}
	apply()
	if len(groups.rows) != 1 || groups.rows[0].ID != tid || groups.rows[0].Preview != "Đồng bộ chạy ngầm" || groups.rows[0].Name != "Bạn 88" {
		t.Fatalf("imported DM not available without restart: rows=%+v", groups.rows)
	}
	if groups.rows[0].Unread != 0 {
		t.Fatal("historical import generated an unread notification")
	}
	apply()
	if len(groups.rows) != 1 || groups.rows[0].Received != 1 {
		t.Fatalf("repeated completion duplicated sidebar history: rows=%+v", groups.rows)
	}
}

func TestTransferCompletionWaitsForBusyUIQueue(t *testing.T) {
	testSocialState(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	n := &network{ctx: ctx, bgSyncActions: make(chan func(), 1)}
	online = n
	n.bgSyncActions <- func() {}
	queued := make(chan bool, 1)
	called := false
	go func() { queued <- n.postTransferCompletion(func() { called = true }) }()
	select {
	case <-queued:
		t.Fatal("completion was dropped while progress update occupied the UI queue")
	case <-time.After(30 * time.Millisecond):
	}
	(<-n.bgSyncActions)()
	select {
	case ok := <-queued:
		if !ok {
			t.Fatal("completion was not queued after capacity became available")
		}
	case <-time.After(time.Second):
		t.Fatal("completion worker remained blocked after UI queue drained")
	}
	(<-n.bgSyncActions)()
	if !called {
		t.Fatal("queued completion did not run")
	}
}

func TestTransferCompletionIgnoresReplacedAccount(t *testing.T) {
	testSocialState(t)
	n := &network{ctx: t.Context(), bgSyncActions: make(chan func(), 1)}
	online = n
	called := false
	if !n.postTransferCompletion(func() { called = true }) {
		t.Fatal("completion not queued")
	}
	online = &network{}
	(<-n.bgSyncActions)()
	if called {
		t.Fatal("completion from previous account changed the new account's UI")
	}
}

func TestTransferCompletionCancelsWhileQueueIsFull(t *testing.T) {
	testSocialState(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	n := &network{ctx: ctx, bgSyncActions: make(chan func(), 1)}
	online = n
	n.bgSyncActions <- func() {}
	queued := make(chan bool, 1)
	go func() { queued <- n.postTransferCompletion(func() { t.Error("cancelled completion ran") }) }()
	cancel()
	select {
	case ok := <-queued:
		if ok {
			t.Fatal("cancelled completion was queued")
		}
	case <-time.After(time.Second):
		t.Fatal("cancelled session stranded completion worker")
	}
}

func transferViewFixture(t *testing.T, a *archive, mgr *PhoneTransferManager, id model.ID) *network {
	t.Helper()
	testSocialState(t)
	prevTimeline := timelineState
	oldRef, oldMgr, oldTick := transferStatusSheetRef, transferStatusSheetManager, transferStatusNextTick
	t.Cleanup(func() {
		timelineState = prevTimeline
		transferStatusSheetRef, transferStatusSheetManager, transferStatusNextTick = oldRef, oldMgr, oldTick
	})
	s := inbox.NewPrivate()
	t.Cleanup(func() { s.Close() })
	s.Describe(id, "Hội thoại", 0)
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	n := &network{ctx: ctx, bgSyncCtx: ctx, bgSyncCancel: cancel, archive: a, wg: &wg, bgSyncActions: make(chan func(), 16), hidden: knownHiddenState(), current: id}
	online, live = n, true
	installGroups(s, 1)
	phoneTransferBindings.Store(n, &networkTransferBinding{mgr: mgr, unbind: func() {}})
	t.Cleanup(func() {
		cancel()
		wg.Wait()
		phoneTransferBindings.Delete(n)
	})
	if groups.activeThreadID() != id {
		t.Fatalf("fixture selected %q, expected %q", groups.activeThreadID(), id)
	}
	return n
}

func nextTransferViewAction(t *testing.T, n *network) func() {
	t.Helper()
	select {
	case fn := <-n.bgSyncActions:
		return fn
	case <-time.After(3 * time.Second):
		t.Fatal("missing transfer view callback")
		return nil
	}
}

func transferViewMessage(id, mid string, ts int64) inbox.Message {
	return inbox.Message{ID: mid, UID: "88", At: ts, ThreadID: id, Text: "Nội dung " + mid, Plain: true}
}

func TestTransferredHistoryVisibleBeforeCallbackPreservesNewLiveMessage(t *testing.T) {
	a, _, _, mgr, _ := openTestTransferSetup(t, "100")
	n := transferViewFixture(t, a, mgr, "23")
	if err := a.flush([]record{
		{id: "23", msg: transferViewMessage("23", "201", 100)},
		{id: "23", msg: transferViewMessage("23", "202", 200)},
	}); err != nil {
		t.Fatal(err)
	}
	called := false
	n.refreshTransferredHistoryWithDone(func(err error) {
		called = true
		if err != nil || len(groups.page) != 3 || groups.page[0].ID != "203" || groups.page[1].ID != "202" || groups.page[2].ID != "201" {
			t.Fatalf("reported completion before merging current chat, err=%v page=%+v", err, groups.page)
		}
	})
	apply := nextTransferViewAction(t, n)
	if called {
		t.Fatal("worker completed without SDL applying messages")
	}
	groups.store.Add(event.GroupMessage{GroupID: "23", Message: model.Message{MsgID: "203", UIDFrom: "77", TimestampMS: 300, Content: "Tin trực tiếp"}})
	apply()
	if !called || n.sequence == 0 {
		t.Fatal("did not finish and schedule normal cloud reconciliation")
	}
}

func TestTransferredHistoryKeepsDetachedAnchorAndPaging(t *testing.T) {
	a, _, _, mgr, _ := openTestTransferSetup(t, "100")
	n := transferViewFixture(t, a, mgr, "23")
	if err := a.flush([]record{
		{id: "23", msg: transferViewMessage("23", "101", 100)},
		{id: "23", msg: transferViewMessage("23", "102", 200)},
		{id: "23", msg: transferViewMessage("23", "999", 9000)},
	}); err != nil {
		t.Fatal(err)
	}
	groups.page = []inbox.Message{transferViewMessage("23", "103", 300), transferViewMessage("23", "102", 200)}
	groups.detached, groups.pageOffset, groups.scrollPixels = true, 1, 17
	groups.cursors, groups.noOlder = []int64{33}, true
	groups.syncing, n.before = true, groups.page[1]
	groups.captureScrollAnchor()
	timelineState.unreadExtra = 4
	var result error
	n.refreshTransferredHistoryWithDone(func(err error) { result = err })
	nextTransferViewAction(t, n)()
	if result != nil || groups.noOlder || !groups.detached || groups.pageOffset != 1 || groups.scrollPixels != 17 || len(groups.cursors) != 1 || groups.cursors[0] != 33 || timelineState.unreadExtra != 4 {
		t.Fatalf("scroll or unread state changed: err=%v off=%d pixels=%d extra=%d", result, groups.pageOffset, groups.scrollPixels, timelineState.unreadExtra)
	}
	if len(groups.page) != 3 || groups.page[1].ID != "102" || groups.page[2].ID != "101" || len(groups.history) != 3 || groups.history[0].ID != "999" || n.sequence != 0 || n.before.ID != "102" {
		t.Fatalf("detached page jumped or pending pagination lost: %+v", groups.page)
	}
}

func TestTransferredHistoryRetargetsSwitchAndDropsReplacedAccount(t *testing.T) {
	a, _, _, mgr, _ := openTestTransferSetup(t, "100")
	n := transferViewFixture(t, a, mgr, "23")
	groups.store.Describe("24", "Khác", 0)
	groups.refresh()
	if err := a.flush([]record{
		{id: "23", msg: transferViewMessage("23", "101", 100)},
		{id: "24", msg: transferViewMessage("24", "102", 200)},
	}); err != nil {
		t.Fatal(err)
	}
	called := false
	n.refreshTransferredHistoryWithDone(func(err error) {
		called = true
		if err != nil || groups.activeThreadID() != "24" || len(groups.page) != 1 || groups.page[0].ID != "102" {
			t.Fatalf("older target populated new chat: err=%v page=%+v", err, groups.page)
		}
	})
	apply := nextTransferViewAction(t, n)
	selected, n.current = 1, "24"
	apply()
	if called || len(groups.page) != 0 {
		t.Fatal("used result from previous thread after selection changed")
	}
	nextTransferViewAction(t, n)()
	if !called {
		t.Fatal("callback did not wait for newly selected chat")
	}
	n.refreshTransferredHistoryWithDone(func(error) { t.Fatal("old account's completion ran") })
	apply = nextTransferViewAction(t, n)
	online = &network{}
	groups = &groupView{}
	apply()
	if len(groups.page) != 0 || len(groups.history) != 0 {
		t.Fatal("replaced account received previous history")
	}
}

func TestTransferCompletionPresentationWaitsAndRetriesLocalRead(t *testing.T) {
	a, _, _, mgr, _ := openTestTransferSetup(t, "100")
	n := transferViewFixture(t, a, mgr, "23")
	if err := a.flush([]record{{id: "23", msg: transferViewMessage("23", "101", 100)}}); err != nil {
		t.Fatal(err)
	}
	view := mgr.beginHistoryUpdate(n)
	mgr.mu.Lock()
	mgr.mode, mgr.state, mgr.importedMessages = ModePhoneTransferV2, TransferCompleted, 1
	mgr.mu.Unlock()
	openPhoneTransferStatusSheet(mgr)
	if mgr.Snapshot().State != TransferCompleted || mgr.presentationSnapshot().CanCancel || currentSyncV2Banner().tone == "success" || !strings.Contains(sheet.rows[0].title, "cập nhật") {
		t.Fatal("the UI reported completion or advertised cancellation while the page was still pending")
	}
	for _, row := range sheet.rows {
		if strings.Contains(row.title, "100%") || row.title == "Dừng đồng bộ" {
			t.Fatalf("premature controls: %q", row.title)
		}
	}
	if !mgr.finishHistoryUpdate(view, errors.New("mock local read failed")) {
		t.Fatal("failed attempt ignored")
	}
	refreshPhoneTransferUI(n)
	if currentSyncV2Banner().tone != "error" || mgr.presentationSnapshot().historyView != transferViewFailed || sheet.rows[len(sheet.rows)-1].title != "Tải lại" {
		t.Fatal("read failure advertised success or offered a new phone sync")
	}
	sheet.rows[len(sheet.rows)-1].pick()
	if mgr.finishHistoryUpdate(view, nil) {
		t.Fatal("stale completion superseded local retry")
	}
	dismissSheet()
	nextTransferViewAction(t, n)()
	if sheet != nil || len(groups.page) != 1 || groups.page[0].ID != "101" || currentSyncV2Banner().tone != "success" {
		t.Fatal("minimized retry did not refresh the page without reopening the sheet")
	}
}

func TestTransferCompletionGateDoesNotSurviveRecoveryOrCancellation(t *testing.T) {
	a, _, _, mgr, _ := openTestTransferSetup(t, "100")
	n := transferViewFixture(t, a, mgr, "23")
	_, gen, ok := mgr.reserveTransferStart(n.ctx, ModePhoneTransferV2)
	if !ok {
		t.Fatal("reserve failed")
	}
	view := mgr.beginHistoryUpdate(n)
	if _, err := mgr.Cancel(t.Context(), "cancel"); err != nil {
		t.Fatal(err)
	}
	mgr.finishTransferStart(gen)
	if got := mgr.presentationSnapshot(); got.State != TransferCancelled || got.historyView != 0 {
		t.Fatalf("cancelled sync still waiting for page: %+v", got)
	}
	_, next, ok := mgr.reserveTransferStart(n.ctx, ModePhoneTransferV2)
	if !ok || next == gen {
		t.Fatal("could not start a new generation")
	}
	if mgr.finishHistoryUpdate(view, nil) {
		t.Fatal("old generation changed the new transfer")
	}
	mgr.finishTransferStart(next)
	restarted := NewPhoneTransferManager(PhoneTransferConfig{})
	if !restarted.claimRecovery() {
		t.Fatal("cannot claim recovery")
	}
	restarted.finishRecovery(&TransferCheckpoint{Mode: ModePhoneTransferV2, State: TransferCompleted, ImportedCommitted: true, AckSent: true}, nil, false)
	if got := restarted.presentationSnapshot(); got.RecoveryPending || got.historyView != 0 || isActiveTransferState(got.State) {
		t.Fatalf("restart waited for callback from prior process: %+v", got)
	}
}

func TestTransferredHistoryReadErrorAfterValidSidebar(t *testing.T) {
	a, _, _, mgr, _ := openTestTransferSetup(t, "100")
	n := transferViewFixture(t, a, mgr, "23")
	if err := a.flush([]record{
		{id: "23", msg: transferViewMessage("23", "101", 100)},
		{id: "23", msg: transferViewMessage("23", "102", 200)},
	}); err != nil {
		t.Fatal(err)
	}
	// The sidebar loads just the newest row. A failed earlier row must
	// still prevent success when the selected chat is actually read.
	if _, err := a.db.Exec("UPDATE history SET body=x'01' WHERE ts=100"); err != nil {
		t.Fatal(err)
	}
	called := false
	n.refreshTransferredHistoryWithDone(func(err error) {
		called = true
		if err == nil || groups.rows[0].Preview != "Nội dung 102" || len(groups.history) != 0 {
			t.Fatalf("read error hidden by successful preview: err=%v sidebar=%+v", err, groups.rows)
		}
	})
	nextTransferViewAction(t, n)()
	if !called {
		t.Fatal("read error stranded completion")
	}
}

func TestTransferCompletionRetryACKWaitsForPageAndIgnoresDoubleClick(t *testing.T) {
	a, _, api, mgr, _ := openTestTransferSetup(t, "100")
	n := transferViewFixture(t, a, mgr, "23")
	if err := a.flush([]record{{id: "23", msg: transferViewMessage("23", "101", 100)}}); err != nil {
		t.Fatal(err)
	}
	mgr.mu.Lock()
	mgr.mode, mgr.state, mgr.sessionID = ModePhoneTransferV2, TransferAckPending, "retry-view"
	mgr.importedCommitted, mgr.importedMessages = true, 1
	mgr.mu.Unlock()
	openPhoneTransferStatusSheet(mgr)
	if len(sheet.rows) < 2 || sheet.rows[1].title != "Hoàn tất đồng bộ" {
		t.Fatal("missing pending ACK action")
	}
	retry := sheet.rows[1].pick
	retry()
	retry()
	apply := nextTransferViewAction(t, n)
	if api.callCount("WS:591") != 1 || mgr.Snapshot().State != TransferCompleted || currentSyncV2Banner().tone == "success" {
		t.Fatalf("duplicate ACK or early success: state=%v calls=%d", mgr.Snapshot().State, api.callCount("WS:591"))
	}
	apply()
	if len(groups.page) != 0 || currentSyncV2Banner().tone == "success" {
		t.Fatal("success before page from ACK retry")
	}
	nextTransferViewAction(t, n)()
	if len(groups.page) != 1 || groups.page[0].ID != "101" || currentSyncV2Banner().tone != "success" || !strings.Contains(sheet.rows[0].title, "thành công") || api.callCount("WS:591") != 1 {
		t.Fatal("ACK retry did not finish after page application")
	}
}

func TestTransferredHistoryDoesNotShowConversationLockedOrDeletedWhileQueued(t *testing.T) {
	for _, lock := range []bool{false, true} {
		t.Run(map[bool]string{true: "locked", false: "deleted"}[lock], func(t *testing.T) {
			a, _, _, mgr, _ := openTestTransferSetup(t, "100")
			n := transferViewFixture(t, a, mgr, "23")
			if err := a.flush([]record{{id: "23", msg: transferViewMessage("23", "101", 100)}}); err != nil {
				t.Fatal(err)
			}
			called := false
			n.refreshTransferredHistoryWithDone(func(err error) {
				called = true
				if err != nil {
					t.Fatal(err)
				}
			})
			apply := nextTransferViewAction(t, n)
			if lock {
				n.hidden.snapshot.Threads = map[model.ID]bool{"23": true}
			} else if err := a.ClearHistoryThrough("23", inbox.DeletionBoundary{At: 100, ID: "101"}); err != nil {
				t.Fatal(err)
			}
			apply()
			if !called {
				nextTransferViewAction(t, n)()
			}
			if !called || len(groups.page) != 0 || len(groups.history) != 0 {
				t.Fatal("filtered messages reached active chat")
			}
		})
	}
}

func TestTransferCompletionSettingsAndLoginWaitForVisibleChat(t *testing.T) {
	a, _, _, mgr, _ := openTestTransferSetup(t, "100")
	n := transferViewFixture(t, a, mgr, "23")
	view := mgr.beginHistoryUpdate(n)
	mgr.mu.Lock()
	mgr.mode, mgr.state, mgr.importedMessages = ModePhoneTransferV2, TransferCompleted, 17
	mgr.mu.Unlock()
	openPhoneProtocolSheet(mgr, phoneSyncSettings)
	if sheet == nil || sheet != transferStatusSheetRef || len(sheet.rows) == 0 || !strings.Contains(sheet.rows[0].title, "cập nhật") || phoneTransferSummary(n) != sheet.rows[0].title {
		t.Fatal("settings exposed a new transfer or premature completed result")
	}
	if startBackgroundPCBackupUpload(mgr) || startBackgroundPhoneTransfer(mgr, ModePhoneTransferV1) {
		t.Fatal("a new worker displaced the pending UI refresh")
	}
	dismissSheet()
	now := time.Now()
	mgr.acceptLoginTransfer([]byte(`{"imei":"test-imei-001","temp_key":"mock"}`), now.UnixMilli(), now)
	if !mgr.loginTransferDeadline().IsZero() || n.presentLoginTransfer(now.Add(time.Second)) || sheet != nil {
		t.Fatal("late login hint reopened the minimized transfer while applying the page")
	}
	mgr.finishHistoryUpdate(view, nil)
	mgr.acceptLoginTransfer([]byte(`{"imei":"test-imei-001","temp_key":"mock"}`), now.Add(time.Second).UnixMilli(), now.Add(time.Second))
	if mgr.loginTransferDeadline().IsZero() {
		t.Fatal("completion blocked a new legitimate login hint")
	}
}
