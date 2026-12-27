package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
	"zalo-go/internal/inbox"
)

func TestPhoneWaitPolicyAndIndependentPhases(t *testing.T) {
	m := v1ControlReviewManager()
	if c, r, p := m.waitPolicy(); c != 180*time.Second || r != 10*time.Minute || p != 0 {
		t.Fatalf("V1 defaults %v %v %v", c, r, p)
	}
	m.mode = ModePhoneTransferV2
	if c, r, p := m.waitPolicy(); c != 10*time.Minute || r != 10*time.Second || p != 3*time.Minute {
		t.Fatalf("V2 defaults %v %v %v", c, r, p)
	}
	m.mode = ModePhoneTransferV1
	m.confirmTimeout, m.receiveTimeout = 20*time.Millisecond, 400*time.Millisecond
	m.requestStarted = time.Now().Add(-time.Second)
	if err := m.waitForMobileConfirm(t.Context()); classifyTransferErr(err) != TransferErrConfirmTimeout {
		t.Fatalf("elapsed request time must count against cfTimeout: %v", err)
	}
	m.requestStarted = time.Now()
	m.HandleControlEvent("syncmsgmb", "user_confirm", []byte(`{"pc_name":"TEST-PC","public_key":"current-public-identity","user_action":"3"}`))
	if err := m.waitForMobileConfirm(t.Context()); err != nil {
		t.Fatal(err)
	}
	timer := time.AfterFunc(75*time.Millisecond, func() { m.PushChunk(TransferChunkDescriptor{URL: "https://files.zadn.vn/first"}) })
	defer timer.Stop()
	if item, ok, err := m.waitForTransferBatch(t.Context()); err != nil || !ok || item.URL == "" {
		t.Fatalf("data timer reused cfTimeout: %v", err)
	}
	if s := m.Snapshot(); s.WaitDeadlineMS != 0 || !s.MobileConfirmed || s.LastControlCode != "3" {
		t.Fatalf("wrong state after push: %+v", s)
	}
}

func TestV2BypassWithoutBatchHasBoundedWait(t *testing.T) {
	m := v1ControlReviewManager()
	m.mode = ModePhoneTransferV2
	m.api = newMockTransferAPI()
	m.receiveTimeout = 35 * time.Millisecond
	m.HandleControlEvent("transfer_sync2", "transfer_status", []byte(`{"syncId":"current-v1","status":5,"fromDevice":0}`))
	if err := m.waitForMobileConfirm(t.Context()); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	if _, _, err := m.waitForTransferBatch(t.Context()); classifyTransferErr(err) != TransferErrReceiveTimeout {
		t.Fatalf("expected bounded receive timeout, got %v", err)
	} else if time.Since(started) > 500*time.Millisecond {
		t.Fatalf("batch timeout was not bounded: %v", time.Since(started))
	}
}

func TestRecoverOrphanedActiveV2SessionDisposesAndShowsRetry(t *testing.T) {
	_, store, api, mgr, _ := openTestTransferSetup(t, "10001")
	cp := TransferCheckpoint{
		SessionID: "crashed-sync-v2", Mode: ModePhoneTransferV2, AccountID: "10001",
		State: TransferReceiving, PublicKey: "ephemeral-public", UpdatedAtMS: time.Now().UnixMilli(),
	}
	if err := store.WriteTransferCheckpoint(transferStatePrefKey, cp); err != nil {
		t.Fatal(err)
	}
	got, err := mgr.RecoverOrphanedState()
	if err != nil || got == nil || got.LastErrorCode != TransferErrInterrupted {
		t.Fatalf("orphaned transfer was not converted to retryable failure: cp=%+v err=%v", got, err)
	}
	snap := mgr.Snapshot()
	if snap.State != TransferFailed || snap.ErrorCode != TransferErrInterrupted || snap.CanCancel {
		t.Fatalf("unexpected recovered snapshot: %+v", snap)
	}
	if api.callCount("WS:591") != 1 {
		t.Fatalf("expected one stale-session dispose, calls=%v", api.calls)
	}
	if d, ok := api.wsCalls[0].payload["data"].(map[string]any); !ok || d["reason"] != SyncDisposeOutDated || d["syncId"] != "crashed-sync-v2" {
		t.Fatalf("wrong stale-session dispose payload: %+v", api.wsCalls[0].payload)
	}
}

type waitingCrossDBAPI struct {
	TransferAPI
	started, stopped chan struct{}
}

func (a waitingCrossDBAPI) GetCrossDB(ctx context.Context, _ map[string]any) (json.RawMessage, error) {
	close(a.started)
	<-ctx.Done()
	close(a.stopped)
	return nil, ctx.Err()
}

func TestV1PushWinsBlockedLookupAndDiagnosticsAreRedacted(t *testing.T) {
	m := v1ControlReviewManager()
	api := waitingCrossDBAPI{nil, make(chan struct{}), make(chan struct{})}
	m.api = api
	m.HandleControlEvent("syncmsgmb", "user_confirm", []byte(`{"pc_name":"TEST-PC","public_key":"current-public-identity","user_action":99}`))
	m.HandleControlEvent("syncmsgmb", "user_confirm", []byte(`{"pc_name":"OTHER-PC","public_key":"current-public-identity","user_action":1}`))
	if s := m.Snapshot(); s.LastControlAtMS != 0 || s.LastControlEvent != "" {
		t.Fatal("invalid controls appeared in diagnostics")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	go func() {
		select {
		case <-api.started:
		case <-ctx.Done():
			return
		}
		m.HandleControlEvent("syncmsgmb", "syncmsg_info", []byte(`{"uid":"sensitive-uid","public_key":"current-public-identity","url":"https://files.zadn.vn/private?key=secret"}`))
	}()
	items, err := m.waitForCrossDB(ctx, "private-ticket", m.sessionID, m.pubKeyEncoded, 0)
	if err != nil || len(items) != 1 || !strings.Contains(items[0].URL, "private") {
		t.Fatalf("push did not win: %v", err)
	}
	select {
	case <-api.stopped:
	case <-ctx.Done():
		t.Fatal("pending lookup not cancelled")
	}
	report := m.transferReport()
	for _, s := range []string{"sensitive-uid", "TEST-PC", "current-public-identity", "private", "secret", "zadn.vn", m.sessionID} {
		if strings.Contains(report, s) {
			t.Fatal("sensitive diagnostic")
		}
	}
	for _, s := range []string{"get_crossdb", "syncmsgmb/syncmsg_info", "wait_data", "bytes=0"} {
		if !strings.Contains(report, s) {
			t.Fatalf("missing %s in %s", s, report)
		}
	}
}

func TestCrossDBReportContainsOnlyNumericServiceErrorAndStopsOnCancel(t *testing.T) {
	m := v1ControlReviewManager()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	q := make(chan crossDBReply, 1)
	q <- crossDBReply{err: &zalo.APIError{ErrorCode: 604, Message: "sensitive-server-text"}}
	m.onSnapshotChange = func(s TransferSnapshot) {
		if s.CrossDBPending {
			cancel()
		}
	}
	if _, err := m.waitForDescriptors(ctx, q, m.sessionID, m.pubKeyEncoded); classifyTransferErr(err) != TransferErrCancelled {
		t.Fatalf("late push wait failed to cancel: %v", err)
	}
	if report := m.transferReport(); !strings.Contains(report, "get_crossdb · error (604)") || strings.Contains(report, "sensitive-server-text") {
		t.Fatalf("bad report %q", report)
	}
}

func TestV2ActivityCannotDisplaceConfirmationOrRenewWait(t *testing.T) {
	m := v1ControlReviewManager()
	m.api = newMockTransferAPI()
	m.mode = ModePhoneTransferV2
	status := func(code string) {
		m.HandleControlEvent("transfer_sync2", "transfer_status", []byte(`{"syncId":"current-v1","status":`+code+`,"fromDevice":0}`))
	}
	for range 100 {
		status("1")
		status("2")
		status("3")
	}
	if len(m.confirmCh) != 0 {
		t.Fatalf("heartbeats consumed %d confirmation slots", len(m.confirmCh))
	}
	for range 30 {
		status("4")
	}
	status("1")
	if len(m.confirmCh) != 1 || !m.Snapshot().MobileConfirmed {
		t.Fatal("confirmation was lost or duplicated")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if err := m.waitForMobileConfirm(ctx); err != nil {
		t.Fatal(err)
	}
	original := m.beginTransferWait(ctx, false)
	m.mu.Lock()
	m.waitPaused = 250 * time.Millisecond
	m.mu.Unlock()
	status("2")
	paused := m.Snapshot().WaitDeadlineMS
	if paused >= original.UnixMilli() || paused <= time.Now().UnixMilli() {
		t.Fatal("idle transition did not shorten the active wait")
	}
	for range 10 {
		status("2")
	}
	if m.Snapshot().WaitDeadlineMS != paused {
		t.Fatal("duplicate idle changed the deadline")
	}
	status("1")
	if s := m.Snapshot(); s.WaitDeadlineMS <= time.Now().Add(5*time.Second).UnixMilli() || !s.MobileConfirmed {
		t.Fatalf("resume did not start a fresh batch deadline: %+v original=%d", s, original.UnixMilli())
	}
	m.finishTransferWait()
	m.receiveTimeout = 90 * time.Millisecond
	done := make(chan error, 1)
	go func() { _, _, err := m.waitForTransferBatch(ctx); done <- err }()
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case err := <-done:
			if classifyTransferErr(err) != TransferErrReceiveTimeout || ctx.Err() != nil || !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("heartbeats extended the data timer: %v", err)
			}
			return
		case <-ctx.Done():
			t.Fatal("no data timeout despite heartbeat flood")
		case <-tick.C:
			status("1")
			status("2")
		}
	}
}

func TestTransferWaitCancellationIsDistinctFromTimeout(t *testing.T) {
	for _, confirm := range []bool{true, false} {
		m := v1ControlReviewManager()
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		var err error
		if confirm {
			err = m.waitForMobileConfirm(ctx)
		} else {
			_, _, err = m.waitForTransferBatch(ctx)
		}
		if classifyTransferErr(err) != TransferErrCancelled {
			t.Fatalf("confirm=%v: %v", confirm, err)
		}
	}
}

func TestSyncConfirmationDoesNotDependOnSDLQueue(t *testing.T) {
	restoreSyncGlobals(t)
	c := newMockSyncClient(t, "9009001", nil)
	s := inbox.NewPrivate()
	defer s.Close()
	live, local = true, nil
	installGroups(s, 1)
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	n := startNetwork(ctx, c, &wg)
	online = n
	defer func() { cancel(); n.close(); wg.Wait() }()
	m := v1ControlReviewManager()
	phoneTransferBindings.Store(n, &networkTransferBinding{mgr: m})
	defer phoneTransferBindings.Delete(n)
	for i := 0; i < cap(n.syncStates); i++ {
		n.syncStates <- event.SyncState{}
	}
	n.globalRefresh.Store(false)
	if err := c.Handle.Dispatch(ctx, event.SyncState{Cmd: 600, ActType: "syncmsgmb", Action: "user_confirm", Data: json.RawMessage(`{"pc_name":"TEST-PC","public_key":"current-public-identity","user_action":1}`)}); err != nil {
		t.Fatal(err)
	}
	select {
	case status := <-m.confirmCh:
		if status != MobileStatusConfirmed || n.globalRefresh.Load() {
			t.Fatal("unexpected status or global chat refresh")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("full UI queue blocked a phone confirmation")
	}
}
