package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"os"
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
	if d, ok := api.wsCalls[0].payload["data"].(map[string]any); !ok || d["reason"] != SyncDisposeUserCancel || d["syncId"] != "crashed-sync-v2" {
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
	end, _ := ctx.Deadline()
	if s := m.Snapshot(); s.WaitDeadlineMS != end.UnixMilli() || s.WaitDeadlineMS <= paused || !s.MobileConfirmed {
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

func TestStartupRecoveryIsAsyncRetainsFailedCleanupAndCanRetry(t *testing.T) {
	_, store, api, m, _ := openTestTransferSetup(t, "10001")
	cp := TransferCheckpoint{SessionID: "sensitive-session", AccountID: "10001", Mode: ModePhoneTransferV2, State: TransferReceiving,
		ReceivedBytes: 159, ReceivedChunks: map[int]string{0: "sensitive-tag"}, Confirmed: true,
		LastSignal: "transfer_sync2/transfer_status", LastSignalCode: "5", LastSignalMS: 14057, UpdatedAtMS: time.Now().UnixMilli()}
	if err := store.WriteTransferCheckpoint(transferStatePrefKey, cp); err != nil {
		t.Fatal(err)
	}
	started, release := make(chan struct{}), make(chan struct{})
	api.onSendWS = func(cmd uint16, p map[string]any) (json.RawMessage, error) {
		if cmd != 591 {
			t.Errorf("unexpected command %d", cmd)
		}
		close(started)
		<-release
		return nil, errors.New("offline")
	}
	n := &network{ctx: t.Context(), wg: &sync.WaitGroup{}}
	n.recoverPhoneTransfer(m)
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("recovery never ran")
	}
	if !m.Snapshot().RecoveryPending {
		t.Error("no visible recovery phase")
	}
	if _, _, ok := m.reserveTransferStart(t.Context(), ModePhoneTransferV2); ok {
		t.Error("allowed overlapping transfer during cleanup")
	}
	n.recoverPhoneTransfer(m)
	close(release)
	n.wg.Wait()
	snap := m.Snapshot()
	if snap.State != TransferFailed || !snap.DisposePending || snap.InterruptedAtMS != cp.UpdatedAtMS || snap.ReceivedBytes != 159 || snap.ReceivedChunks != 1 || snap.LastControlCode != "5" || !snap.MobileConfirmed {
		t.Fatalf("lost saved state %+v", snap)
	}
	if strings.Contains(m.transferReport(), "sensitive-") || !strings.Contains(m.transferReport(), "cleanup_pending=true") {
		t.Fatal("diagnostics either leaked data or hid cleanup failure")
	}
	var saved TransferCheckpoint
	if err := store.ReadTransferCheckpoint(transferStatePrefKey, &saved); err != nil || !saved.DisposePending {
		t.Fatalf("cleanup not persisted: %v", err)
	}
	if _, _, ok := m.reserveTransferStart(t.Context(), ModePhoneTransferV2); ok {
		t.Fatal("new session would overwrite pending cleanup")
	}
	api.onSendWS = nil
	n.recoverPhoneTransfer(m)
	n.wg.Wait()
	if m.Snapshot().DisposePending || api.callCount("WS:591") != 2 {
		t.Fatal("failed to retry stale session disposal")
	}
	if _, err := m.RecoverOrphanedState(); err != nil || api.callCount("WS:591") != 2 {
		t.Fatal("successful disposal was replayed")
	}
}

func TestTransferBypassConfirmationIsNotUploadProgress(t *testing.T) {
	s := TransferSnapshot{State: TransferReceiving, Mode: ModePhoneTransferV2, MobileConfirmed: true, MobileStatus: MobileStatusBypassConfirmed, WaitDeadlineMS: 1000}
	title, detail, _ := transferActivityText(s, false)
	if !strings.Contains(title, "Không cần xác nhận") || !strings.Contains(detail, "bỏ qua") || strings.Contains(title, "%") {
		t.Fatalf("incorrect status: %q %q", title, detail)
	}
}

func TestV2BypassSurvivesActivityAndRestart(t *testing.T) {
	m := v1ControlReviewManager()
	m.mode = ModePhoneTransferV2
	m.api = newMockTransferAPI()
	for _, code := range []string{"5", "2", "1"} {
		m.HandleControlEvent("transfer_sync2", "transfer_status", []byte(`{"syncId":"current-v1","status":`+code+`,"fromDevice":0}`))
	}
	cp := m.buildCheckpointLocked()
	recovered := v1ControlReviewManager()
	recovered.restoreTransferProgressLocked(cp)
	for _, s := range []TransferSnapshot{m.Snapshot(), recovered.Snapshot()} {
		if !s.MobileConfirmed || !s.BypassConfirmed || s.MobileStatus != MobileStatusActive || s.LastControlCode != "1" {
			t.Fatalf("lost the V2 confirmation decision or heartbeat: %#v", s)
		}
		s.State, s.WaitDeadlineMS = TransferReceiving, 1000
		title, _, _ := transferActivityText(s, false)
		if !strings.Contains(title, "Không cần xác nhận") {
			t.Fatalf("wrong confirmation after heartbeat: %s", title)
		}
	}
}

func TestPhoneImportDoesNotRestoreClearedConversation(t *testing.T) {
	a, store, _, _, _ := openTestTransferSetup(t, "10001")
	if err := a.ClearHistoryThrough("23", inbox.DeletionBoundary{At: 100, ID: "8"}); err != nil {
		t.Fatal(err)
	}
	entries := []TransferMessageEntry{{ThreadID: "23", Message: inbox.Message{ID: "7", At: 99, Text: "old"}}, {ThreadID: "23", Message: inbox.Message{ID: "9", At: 100, Text: "new"}}}
	rep, err := store.ImportTransferBatch(t.Context(), "10001", entries, nil)
	if err != nil || rep.SkippedDeleted != 1 || rep.Imported != 1 {
		t.Fatalf("unexpected import %+v %v", rep, err)
	}
}

func TestLastPhoneResultIsLocalAndCanBeInspectedAfterRestart(t *testing.T) {
	testSocialState(t)
	_, store, api, m, _ := openTestTransferSetup(t, "10001")
	cp := TransferCheckpoint{AccountID: "10001", SessionID: "sensitive-session", Mode: ModePhoneTransferV2, State: TransferFailed, LastErrorCode: TransferErrReceiveTimeout, LastError: "sensitive-server-error", LastSignal: "transfer_sync2/transfer_status", LastSignalCode: "5", LastSignalMS: 15000, UpdatedAtMS: 17000, Confirmed: true}
	if err := store.WriteTransferCheckpoint(transferStatePrefKey, cp); err != nil {
		t.Fatal(err)
	}
	n := &network{ctx: t.Context(), wg: &sync.WaitGroup{}}
	online = n
	n.recoverPhoneTransfer(m)
	n.wg.Wait()
	if snap := m.Snapshot(); snap.State != TransferIdle || !snap.CanStart || api.callCount("WS:591") != 0 {
		t.Fatal("closed history was treated as a new or stale live session")
	}
	openPhoneProtocolSheet(m, phoneSyncSettings)
	if sheet == nil || len(sheet.rows) != 4 || sheet.rows[3].pick == nil || !strings.Contains(sheet.rows[3].title, "Lần trước") {
		t.Fatal("no access to last result from Settings")
	}
	sheet.rows[3].pick()
	if len(sheet.rows) < 3 || !strings.Contains(sheet.rows[2].detail, "mã 5") || !strings.Contains(sheet.rows[1].title, "0 byte") {
		t.Fatal("missing last status or actual byte count")
	}
	for _, row := range sheet.rows {
		if strings.Contains(row.title+row.detail, "sensitive-") {
			t.Fatal("untrusted values exposed by recovery")
		}
	}
	if api.callCount("WS:590")+api.callCount("WS:591")+api.callCount("WS:592") != 0 {
		t.Fatal("reading history started a transfer")
	}
}

func TestRecoveryReadFailureIsActionableAndDoesNotSpin(t *testing.T) {
	testSocialState(t)
	_, store, _, m, _ := openTestTransferSetup(t, "10001")
	if err := store.WriteTransferCheckpoint(transferStatePrefKey, "invalid-object"); err != nil {
		t.Fatal(err)
	}
	n := &network{ctx: t.Context(), wg: &sync.WaitGroup{}}
	online = n
	n.recoverPhoneTransfer(m)
	n.wg.Wait()
	if m.Snapshot().ErrorCode != TransferErrRecoveryRead || m.needsRecovery() {
		t.Fatal("recovery error could trigger an automatic retry loop")
	}
	openPhoneProtocolSheet(m, phoneSyncSettings)
	if sheet == nil || len(sheet.rows) != 2 || sheet.rows[1].title != "Kiểm tra lại" {
		t.Fatal("missing manual retry")
	}
	if err := store.WriteTransferCheckpoint(transferStatePrefKey, nil); err != nil {
		t.Fatal(err)
	}
	sheet.rows[1].pick()
	n.wg.Wait()
	if m.Snapshot().State != TransferIdle || !m.Snapshot().CanStart {
		t.Fatal("failed to recover after retry")
	}
}

func TestV2ActiveRenewsOnlyCurrentConfirmedMobileWait(t *testing.T) {
	m := v1ControlReviewManager()
	m.mode, m.api = ModePhoneTransferV2, newMockTransferAPI()
	m.mobileConfirmed = true
	m.beginTransferWait(t.Context(), false)
	defer m.finishTransferWait()
	m.mu.Lock()
	base := time.Now()
	m.waitDeadline = base.Add(2 * time.Second)
	m.waitLimit = base.Add(7 * time.Second)
	m.mu.Unlock()
	active := func(payload string) { m.HandleControlEvent("transfer_sync2", "transfer_status", []byte(payload)) }
	for _, data := range []string{
		`{"syncId":"old","status":1,"fromDevice":0}`,
		`{"status":1,"fromDevice":0}`,
		`{"syncId":"current-v1","status":1}`,
		`{"syncId":"current-v1","status":1,"fromDevice":2}`,
		`{"syncId":"current-v1","status":4,"fromDevice":0}`,
	} {
		active(data)
	}
	if m.Snapshot().WaitDeadlineMS != base.Add(2*time.Second).UnixMilli() {
		t.Fatal("unrelated signal renewed deadline")
	}
	active(`{"syncId":"current-v1","status":1,"fromDevice":0}`)
	if m.Snapshot().WaitDeadlineMS != base.Add(7*time.Second).UnixMilli() {
		t.Fatal("mobile activity did not renew the timer up to the hard limit")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.renewActiveWaitLocked(base.Add(6 * time.Second)) {
		t.Fatal("renewal passed hard limit")
	}
	m.waitLimit = base.Add(time.Minute)
	if m.renewActiveWaitLocked(base.Add(8 * time.Second)) {
		t.Fatal("expired wait was resurrected")
	}
}

func TestV2ServerRejectionDoesNotWaitOrExposeResponse(t *testing.T) {
	_, store, api, m, _ := openTestTransferSetup(t, "10001")
	api.onRequestV2 = func(map[string]any) (json.RawMessage, error) {
		return nil, &zalo.APIError{ServiceCode: 590, ErrorCode: 211, Message: "sensitive-server-text", Data: json.RawMessage(`{"private":123}`)}
	}
	s, err := m.RunPhoneTransfer(t.Context(), PhoneTransferOptions{Mode: ModePhoneTransferV2})
	if err == nil || s.ErrorCode != TransferErrServerRejected || s.WaitDeadlineMS != 0 || !strings.Contains(s.StatusLabel, "211") {
		t.Fatalf("rejection mislabeled as wait: %v %+v", err, s)
	}
	var cp TransferCheckpoint
	if err := store.ReadTransferCheckpoint(transferStatePrefKey, &cp); err != nil {
		t.Fatal(err)
	}
	report := m.transferReport()
	if !strings.Contains(report, "WS 590 · rejected (211)") || strings.Contains(report, "server_ack") || strings.Contains(report, "wait_confirm") || strings.Contains(report+cp.LastError+s.ErrorDetail, "sensitive-server-text") {
		t.Fatalf("unexpected diagnostic: %s", report)
	}
}

func TestV2TransferErrorSupportsStringCodes(t *testing.T) {
	for _, field := range []string{"err", "errorCode", "error_code"} {
		m := v1ControlReviewManager()
		m.mode = ModePhoneTransferV2
		m.HandleControlEvent("transfer_sync2", "transfer_error", []byte(`{"syncId":"current-v1","fromDevice":"0","`+field+`":"608","message":"sensitive-server-text"}`))
		select {
		case err := <-m.batchErrCh:
			if !strings.Contains(err.Error(), "608") || strings.Contains(err.Error(), "sensitive") || m.Snapshot().LastControlCode != "608" {
				t.Fatal("lost or leaked server error")
			}
		default:
			t.Fatal("missing mobile error for " + field)
		}
	}
}

func TestPhoneHistorySurvivesProtocolSwitchWithoutLiveSession(t *testing.T) {
	testSocialState(t)
	_, store, api, m, _ := openTestTransferSetup(t, "10001")
	v2 := TransferCheckpoint{AccountID: "10001", Mode: ModePhoneTransferV2, SessionID: "private-session", PublicKey: "private-ephemeral", State: TransferFailed, LastErrorCode: TransferErrReceiveTimeout, LastSignal: "transfer_sync2/transfer_status", LastSignalCode: "5", LastSignalMS: 10000, BypassConfirmed: true, Confirmed: true, UpdatedAtMS: 14000}
	m.finishRecovery(&v2, nil, false)
	m.mu.Lock()
	m.mode = ModePhoneTransferV1
	m.state = TransferFailed
	m.sessionID = "different"
	m.errCode = TransferErrNetwork
	m.errDetail = "download chunk 0 failed: https://private.invalid/?private-token"
	v1 := m.buildCheckpointLocked()
	m.mu.Unlock()
	if v1.LastError != "download_chunk" || v1.PhoneResults[1] == nil {
		t.Fatal("lost download stage or prior V2 result")
	}
	data, _ := json.Marshal(v1)
	if strings.Contains(string(data), "private-") || strings.Contains(string(data), "https://") {
		t.Fatal("error or old session leaked")
	}
	if err := store.WriteTransferCheckpoint(transferStatePrefKey, v1); err != nil {
		t.Fatal(err)
	}
	restored := NewPhoneTransferManager(PhoneTransferConfig{SelfID: "10001", API: api, Store: store, StagingDir: t.TempDir(), Codec: DefaultTransferCodec{}, PCName: "TEST-PC", IMEI: "test-imei"})
	if _, err := restored.RecoverOrphanedState(); err != nil {
		t.Fatal(err)
	}
	openPhoneProtocolSheet(restored, phoneSyncSettings)
	if sheet == nil || len(sheet.rows) != 5 || !strings.Contains(sheet.rows[3].title, "V1") || !strings.Contains(sheet.rows[4].title, "V2") {
		t.Fatal("missing independent entries for both versions")
	}
	v1row, v2row := sheet.rows[3], sheet.rows[4]
	v1row.pick()
	if len(sheet.rows) < 3 || sheet.rows[2].detail != "download_chunk" {
		t.Fatal("missing failure step")
	}
	v2row.pick()
	if len(sheet.rows) < 3 || !strings.Contains(sheet.rows[2].detail, "mã 5") {
		t.Fatal("lost earlier bypass status")
	}
	if api.callCount("WS:590")+api.callCount("WS:591")+api.callCount("WS:592") != 0 || restored.Snapshot().CanRetryAck {
		t.Fatal("viewing diagnostics contacted mobile or armed an ACK")
	}
}

func TestArchiveStatusReaderNeverInitializesMissingAccount(t *testing.T) {
	root := t.TempDir()
	if _, err := archiveIdentity(root, "10001", false); err == nil {
		t.Fatal("missing identity initialized")
	}
	files, err := os.ReadDir(root)
	if err != nil || len(files) != 0 {
		t.Fatal("the read-only path wrote account files")
	}
}

func TestV2CleanupAgeNeverExpiresCommittedACK(t *testing.T) {
	now := time.Now()
	for _, c := range []struct {
		name               string
		age                time.Duration
		committed, expired bool
	}{
		{"fresh", 23 * time.Hour, false, false},
		{"exactly a day", 24 * time.Hour, false, true},
		{"committed before crash", 3 * 24 * time.Hour, true, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, store, api, m, _ := openTestTransferSetup(t, "10001")
			cp := TransferCheckpoint{Mode: ModePhoneTransferV2, State: TransferReceiving, AccountID: "10001",
				SessionID: "fixture", RequestStartedMS: now.Add(-c.age).UnixMilli(), UpdatedAtMS: now.UnixMilli(), ImportedCommitted: c.committed}
			if staleV2Cleanup(cp, now) != c.expired {
				t.Fatal("wrong cleanup lifetime")
			}
			if err := store.WriteTransferCheckpoint(transferStatePrefKey, cp); err != nil {
				t.Fatal(err)
			}
			recovered, err := m.RecoverOrphanedState()
			if err != nil || recovered == nil {
				t.Fatalf("recovery: %v", err)
			}
			s := m.Snapshot()
			if c.committed {
				if !s.CanRetryAck || s.CanStart || s.DisposeExpired || api.callCount("WS:591") != 0 {
					t.Fatal("committed import lost ACK or disposed")
				}
				return
			}
			if !s.CanStart || s.DisposePending || s.DisposeExpired != c.expired || (api.callCount("WS:591") == 1) == c.expired {
				t.Fatal("wrong orphan cleanup")
			}
			if c.expired {
				if !strings.Contains(m.transferReport(), "old_session_expired") || strings.Contains(m.transferReport(), "old_session_closed") {
					t.Fatal("unconfirmed cleanup shown as accepted")
				}
				if _, err := m.RecoverOrphanedState(); err != nil || api.callCount("WS:591") != 0 {
					t.Fatal("expired session was sent again")
				}
			}
		})
	}
}

func TestV2FailedDisposalPreservesOriginalResult(t *testing.T) {
	for _, reason := range []string{"timeout", "download", "cancel"} {
		t.Run(reason, func(t *testing.T) {
			_, store, api, m, _ := openTestTransferSetup(t, "10001")
			m.sessionID, m.mode, m.state = "test-session", ModePhoneTransferV2, TransferReceiving
			m.requestStarted = time.Now().Add(-40 * time.Second)
			m.mobileConfirmed, m.bypassConfirmed = true, true
			m.lastControlEvent, m.lastControlCode = "transfer_sync2/transfer_status", "5"
			m.lastControlAt = time.Now().Add(-30 * time.Second)
			api.onSendWS = func(cmd uint16, p map[string]any) (json.RawMessage, error) { return nil, errors.New("connection lost") }
			want := TransferErrReceiveTimeout
			wantReason := SyncDisposeError
			switch reason {
			case "timeout":
				m.waitStarted = m.lastControlAt
				m.waitDeadline = m.waitStarted.Add(30 * time.Second)
				_, _ = m.abortWithError(t.Context(), transferWaitError(t.Context(), false))
			case "download":
				want = TransferErrNetwork
				_, _ = m.abortWithError(t.Context(), &TransferError{Code: want, Message: "download chunk 0 failed", Err: testFileHTTPError(404)})
			case "cancel":
				want, wantReason = TransferErrCancelled, SyncDisposeUserCancel
				_, _ = m.Cancel(t.Context(), "user_cancel")
			}
			s := m.Snapshot()
			if s.ErrorCode != want || !s.DisposePending || s.CanStart || api.callCount("WS:591") != 1 {
				t.Fatalf("lost failed close: %+v", s)
			}
			var cp TransferCheckpoint
			if err := store.ReadTransferCheckpoint(transferStatePrefKey, &cp); err != nil || !cp.DisposePending || cp.LastErrorCode != want {
				t.Fatalf("invalid saved close %v", err)
			}
			if reason == "download" && (strings.Contains(s.StatusLabel, "kết nối mạng") || !strings.Contains(s.StatusLabel, "tệp") || strings.Contains(cp.LastError, "private")) {
				t.Fatal("404 misclassified or untrusted URL persisted")
			}
			api.onSendWS = nil
			got, err := m.RecoverOrphanedState()
			if err != nil || got == nil || got.DisposePending || got.LastErrorCode != want || !m.Snapshot().CanStart || api.callCount("WS:591") != 2 {
				t.Fatalf("retry lost fault %v %+v", err, got)
			}
			if api.wsCalls[1].payload["data"].(map[string]any)["reason"] != wantReason {
				t.Fatal("same-process retry lost close reason")
			}
			h := summaryOfPhoneResult(*got)
			if h == nil {
				t.Fatal("missing history")
			}
			last := h.saved().snapshot
			if last.ErrorCode != want || last.StatusLabel != s.StatusLabel || last.LastControlCode != "5" || last.CanRetryAck || last.CanCancel {
				t.Fatalf("history lost diagnostics: %+v", last)
			}
			if reason == "timeout" && (last.WaitDeadlineMS-last.WaitStartedMS != 30000 || isActiveTransferState(last.State)) {
				t.Fatal("lost 30 second timeout after retry")
			}
		})
	}
}

func TestHistoricalSyncErrorHasNoActiveTimer(t *testing.T) {
	cp := TransferCheckpoint{Mode: ModePhoneTransferV2, State: TransferFailed, UpdatedAtMS: 55000, LastErrorCode: TransferErrReceiveTimeout,
		WaitStartedMS: 25000, WaitDeadlineMS: 55000, LastSignal: "transfer_sync2/transfer_status", LastSignalCode: "5", Confirmed: true}
	s := summaryOfPhoneResult(cp).saved().snapshot
	d := &deskSheet{}
	addTransferCounters(d, s)
	if len(d.rows) != 3 || d.rows[1].title != "Đã chờ 00:30" || !strings.Contains(d.rows[1].detail, "upload_batch") || !strings.Contains(d.rows[2].detail, "mã 5") {
		t.Fatal("saved timeout is not inspectable")
	}
	cp.LastErrorCode = TransferErrServerRejected
	cp.RequestErrorCode = 211
	s = summaryOfPhoneResult(cp).saved().snapshot
	if !strings.Contains(s.StatusLabel, "211") || s.WaitDeadlineMS != 0 {
		t.Fatal("missing RPC code or stale timer")
	}
	cp.LastErrorCode = TransferErrReceiveTimeout
	cp.WaitStartedMS, cp.WaitDeadlineMS = 12, 11
	if summaryOfPhoneResult(cp).saved().snapshot.WaitDeadlineMS != 0 {
		t.Fatal("invalid history displayed a timer")
	}
}
