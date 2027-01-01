package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
)

func restartACKFixture(t *testing.T, api *mockTransferAPI, store TransferArchiveStore, owner model.ID) *PhoneTransferManager {
	t.Helper()
	return NewPhoneTransferManager(PhoneTransferConfig{SelfID: owner, API: api, Store: store, StagingDir: t.TempDir(), Codec: DefaultTransferCodec{}})
}

func TestV2ExplicitCancellationNeverRecoversAsSuccessACK(t *testing.T) {
	for _, tc := range []struct {
		name           string
		saved, offline bool
	}{
		{"before-save", false, false}, {"before-save-offline", false, true},
		{"after-save", true, false}, {"after-save-offline", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, store, api, m, _ := openTestTransferSetup(t, "100")
			m.mode, m.sessionID, m.state = ModePhoneTransferV2, "synthetic", TransferReceiving
			m.requestStarted = time.Now()
			m.importedMessages = 3
			if tc.saved {
				m.state = TransferAcking
				m.importedCommitted = true
			}
			api.onSendWS = func(cmd uint16, p map[string]any) (json.RawMessage, error) {
				if cmd != WSCmdSyncAckDeleteSession || p["data"].(map[string]any)["reason"] != SyncDisposeUserCancel {
					t.Fatal("wrong reason for explicit cancellation")
				}
				if tc.offline {
					return nil, errors.New("offline")
				}
				return json.RawMessage("{}"), nil
			}
			s, err := m.Cancel(t.Context(), "user_cancel")
			if (err != nil) != tc.offline || s.State != TransferCancelled || s.CanRetryAck || s.DisposePending != tc.offline {
				t.Errorf("cancel state=%s pending_dispose=%t can_ack=%t", s.State, s.DisposePending, s.CanRetryAck)
			}
			api.onSendWS = nil
			for _, owner := range []model.ID{"", "999"} {
				other := restartACKFixture(t, api, store, owner)
				if _, err := other.RecoverOrphanedState(); err == nil || api.callCount("WS:591") != 1 {
					t.Fatal("signed-out or different account touched saved session")
				}
			}
			for i := 0; i < 2; i++ {
				r := restartACKFixture(t, api, store, "100")
				cp, err := r.RecoverOrphanedState()
				if err != nil || cp == nil || cp.State != TransferCancelled || cp.DisposePending || cp.ImportedCommitted != tc.saved || cp.ImportedMessages != 3 {
					t.Fatal("restart changed cancellation or imported counts")
				}
				h := summaryOfPhoneResult(*cp)
				if h == nil || h.saved().snapshot.State != TransferCancelled || r.Snapshot().CanRetryAck || !r.Snapshot().CanStart {
					t.Error("cancelled transfer became a retryable success acknowledgement after restart")
				}
				r.finishRecovery(cp, nil, true)
				if r.recoveryNotice != "" {
					t.Error("unexpected ACK notice for explicit cancellation")
				}
			}
			want := 1
			if tc.offline {
				want++
			}
			if api.callCount("WS:591") != want {
				t.Fatal("shutdown cancellation was not retried exactly once")
			}
			for _, call := range api.wsCalls {
				if call.payload["data"].(map[string]any)["reason"] != SyncDisposeUserCancel {
					t.Fatal("non-cancel reason on restart")
				}
			}
		})
	}
}

func TestV2ShutdownDuringACKNeverSendsContradictoryCancellation(t *testing.T) {
	for _, outcome := range []string{"accepted", "connection-lost"} {
		t.Run(outcome, func(t *testing.T) {
			_, store, api, m, _ := openTestTransferSetup(t, "100")
			m.mode, m.state, m.sessionID = ModePhoneTransferV2, TransferAckPending, "synthetic"
			m.importedCommitted, m.importedMessages = true, 4
			api.onSendWS = func(cmd uint16, p map[string]any) (json.RawMessage, error) {
				if cmd != WSCmdSyncAckDeleteSession || p["data"].(map[string]any)["reason"] != SyncDisposeSyncSuccess {
					t.Error("shutdown issued a contradictory cancellation")
					return nil, errors.New("unexpected cancellation")
				}
				m.cancelForShutdown()
				if outcome == "connection-lost" {
					return nil, context.Canceled
				}
				return json.RawMessage("{}"), nil
			}
			s, err := m.RetryPendingACK(t.Context())
			wantRetry := outcome == "connection-lost"
			if (err != nil) != wantRetry || !s.ImportedCommitted || s.AckSent == wantRetry || (s.State == TransferAckPending) != wantRetry || (!wantRetry && s.State != TransferCompleted) {
				t.Errorf("ACK result lost after connection closed: state=%s committed=%t ack=%t", s.State, s.ImportedCommitted, s.AckSent)
			}
			api.onSendWS = nil
			r := restartACKFixture(t, api, store, "100")
			cp, err := r.RecoverOrphanedState()
			if err != nil || cp == nil || cp.ImportedMessages != 4 || cp.AckSent == wantRetry || r.Snapshot().CanRetryAck != wantRetry || api.callCount("WS:591") != 1 {
				t.Fatal("restart lost ACK result or sent cancellation")
			}
			if wantRetry {
				s, err = r.RetryPendingACK(t.Context())
				if err != nil || !s.AckSent || s.State != TransferCompleted || api.callCount("WS:591") != 2 || api.callCount("DownloadChunk") != 0 {
					t.Fatal("retry did not finish saved import exactly once")
				}
			}
		})
	}
}

func TestV2PendingACKBlocksNewRunEvenBeforeUIRefresh(t *testing.T) {
	_, _, api, m, _ := openTestTransferSetup(t, "100")
	m.mode, m.state, m.sessionID = ModePhoneTransferV2, TransferAckPending, "synthetic"
	m.importedCommitted, m.importedMessages = true, 4
	if _, gen, ok := m.reserveTransferStart(t.Context(), ModePhoneTransferV1); ok {
		m.finishTransferStart(gen)
		t.Fatal("start reservation erased a pending acknowledgement")
	}
	if _, err := m.RunPhoneTransfer(t.Context(), PhoneTransferOptions{Mode: ModePhoneTransferV1}); !errors.Is(err, ErrTransferAlreadyRunning) {
		t.Fatal("pending acknowledgement was replaced by phone sync")
	}
	if _, err := m.RunPCBackupUpload(t.Context(), PCBackupUploadOptions{}); !errors.Is(err, ErrTransferAlreadyRunning) {
		t.Fatal("pending acknowledgement was replaced by backup")
	}
	if !m.Snapshot().CanRetryAck || len(api.calls) != 0 {
		t.Fatal("pending acknowledgement mutated before explicit retry")
	}
}

type cancelAfterV2CommitStore struct {
	TransferArchiveStore
	stop context.CancelFunc
}

func (s cancelAfterV2CommitStore) WriteTransferCheckpoint(key string, value any) error {
	if err := s.TransferArchiveStore.WriteTransferCheckpoint(key, value); err != nil {
		return err
	}
	if cp, ok := value.(TransferCheckpoint); ok && cp.ImportedCommitted && cp.State == TransferAcking {
		s.stop()
	}
	return nil
}

func TestV2ShutdownExactlyAfterDurableCommitPreservesACK(t *testing.T) {
	_, store, api, m, _ := openTestTransferSetup(t, "100")
	m.mode, m.state, m.sessionID = ModePhoneTransferV2, TransferImporting, "synthetic"
	m.importedMessages = 5
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	m.store = cancelAfterV2CommitStore{store, cancel}
	err := m.commitCompletedV2(ctx)
	if err == nil {
		err = m.sendCompletionACK(ctx, m.mode, m.sessionID, "", nil)
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatal("shutdown did not stop ACK before dispatch")
	}
	s, _ := m.abortWithError(ctx, err)
	if s.State != TransferAckPending || !s.ImportedCommitted || !s.CanRetryAck || len(api.calls) != 0 {
		t.Fatal("shutdown after durable commit discarded ACK or sent cancellation")
	}
	r := restartACKFixture(t, api, store, "100")
	cp, err := r.RecoverOrphanedState()
	if err != nil || cp == nil || cp.ImportedMessages != 5 || !r.Snapshot().CanRetryAck || len(api.calls) != 0 {
		t.Fatal("restart lost committed ACK")
	}
}

// This exercises the same queued connection event used by the desktop.
// Success ACKs, active sessions and read failures are not cleanup candidates.
func TestV2ConnectedRetriesOnlyUnfinishedDisposal(t *testing.T) {
	for _, tc := range []struct {
		name                                           string
		pending, committed, active, closed, unreadable bool
	}{
		{name: "cleanup", pending: true},
		{name: "ack-only", committed: true},
		{name: "running", pending: true, active: true},
		{name: "closed", pending: true, closed: true},
		{name: "read-failed", pending: true, unreadable: true},
		{name: "nothing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, store, api, m, _ := openTestTransferSetup(t, "100")
			m.mode, m.state, m.sessionID = ModePhoneTransferV2, TransferFailed, "fixture"
			m.errCode, m.requestStarted = TransferErrReceiveTimeout, time.Now()
			m.disposePending, m.disposeReason = tc.pending, SyncDisposeError
			m.recoveryFailed = tc.unreadable
			if tc.committed {
				m.state, m.importedCommitted = TransferAckPending, true
			}
			if tc.active {
				m.state = TransferReceiving
			}
			cp := m.buildCheckpointLocked()
			if err := store.WriteTransferCheckpoint(transferStatePrefKey, cp); err != nil {
				t.Fatal(err)
			}
			n := &network{ctx: t.Context(), wg: &sync.WaitGroup{}, connEvents: make(chan connectionEvent, 2)}
			phoneTransferBindings.Store(n, &networkTransferBinding{mgr: m})
			defer phoneTransferBindings.Delete(n)
			n.closed.Store(tc.closed)
			connect := func() {
				n.connEvents <- connectionEvent{connected: true, reconnected: true}
				n.drainEvents(time.Now())
				n.wg.Wait()
			}
			connect()
			connect()
			if tc.name == "cleanup" {
				if api.callCount("WS:591") != 1 || len(api.calls) != 1 || m.Snapshot().DisposePending || m.Snapshot().CanRetryAck || m.Snapshot().State != TransferFailed {
					t.Fatal("failed remote close was not retried exactly once on reconnect")
				}
				if api.wsCalls[0].payload["data"].(map[string]any)["reason"] != SyncDisposeError {
					t.Fatal("cleanup became a success ACK")
				}
			} else if len(api.calls) != 0 || m.state != cp.State || m.importedCommitted != tc.committed || m.disposePending != tc.pending {
				t.Fatal("connection event touched an unrelated transfer")
			}
		})
	}
}

func TestV2ConnectedWhileInitialCleanupIsOffline(t *testing.T) {
	_, store, api, m, _ := openTestTransferSetup(t, "100")
	cp := TransferCheckpoint{Mode: ModePhoneTransferV2, AccountID: "100", SessionID: "fixture", State: TransferReceiving, UpdatedAtMS: time.Now().UnixMilli()}
	if err := store.WriteTransferCheckpoint(transferStatePrefKey, cp); err != nil {
		t.Fatal(err)
	}
	n := &network{ctx: t.Context(), wg: &sync.WaitGroup{}, connEvents: make(chan connectionEvent, 2)}
	phoneTransferBindings.Store(n, &networkTransferBinding{mgr: m})
	defer phoneTransferBindings.Delete(n)
	started, release := make(chan struct{}), make(chan struct{})
	api.onSendWS = func(cmd uint16, p map[string]any) (json.RawMessage, error) {
		if cmd != WSCmdSyncAckDeleteSession || p["data"].(map[string]any)["reason"] != SyncDisposeUserCancel {
			t.Error("unexpected remote request")
		}
		if api.callCount("WS:591") == 1 {
			close(started)
			<-release
			return nil, errors.New("first connection unavailable")
		}
		return json.RawMessage("{}"), nil
	}
	n.recoverPhoneTransfer(m)
	awaitTransferLifecycle(t, started, "initial cleanup")
	n.connEvents <- connectionEvent{connected: true}
	n.connEvents <- connectionEvent{connected: true, reconnected: true}
	n.drainEvents(time.Now())
	close(release)
	n.wg.Wait()
	if api.callCount("WS:591") != 2 || len(api.calls) != 2 || m.Snapshot().DisposePending || m.Snapshot().CanRetryAck || m.Snapshot().State != TransferFailed {
		t.Fatal("missed or duplicated reconnect during first cleanup")
	}
}

type failV2PersistenceStore struct {
	TransferArchiveStore
	state    TransferState
	failures int
}

func (s *failV2PersistenceStore) WriteTransferCheckpoint(key string, value any) error {
	if cp, ok := value.(TransferCheckpoint); ok && cp.State == s.state && s.failures > 0 {
		s.failures--
		return errors.New("synthetic checkpoint write failure")
	}
	return s.TransferArchiveStore.WriteTransferCheckpoint(key, value)
}

func TestV2RequestNeedsDurableSessionBeforeContactingPhone(t *testing.T) {
	_, store, api, m, _ := openTestTransferSetup(t, "100")
	m.store = &failV2PersistenceStore{TransferArchiveStore: store, state: TransferRequesting, failures: 5}
	api.onRequestV2 = func(map[string]any) (json.RawMessage, error) { return nil, errors.New("unexpected request") }
	s, err := m.RunPhoneTransfer(t.Context(), PhoneTransferOptions{Mode: ModePhoneTransferV2})
	if err == nil || s.State != TransferFailed || s.ImportedCommitted || s.AckSent || len(api.calls) != 0 {
		t.Fatalf("request escaped failed checkpoint: state=%s calls=%d", s.State, len(api.calls))
	}
}

func TestV2PersistAcceptedACKWithoutResendingIt(t *testing.T) {
	for _, tc := range []struct {
		name     string
		failures int
	}{{"transient", 1}, {"persistent", 5}} {
		t.Run(tc.name, func(t *testing.T) {
			_, store, api, m, _ := openTestTransferSetup(t, "100")
			m.mode, m.state, m.sessionID = ModePhoneTransferV2, TransferAckPending, "fixture"
			m.importedCommitted, m.importedMessages = true, 5
			if err := store.WriteTransferCheckpoint(transferStatePrefKey, m.buildCheckpointLocked()); err != nil {
				t.Fatal(err)
			}
			m.store = &failV2PersistenceStore{TransferArchiveStore: store, state: TransferCompleted, failures: tc.failures}
			s, err := m.RetryPendingACK(t.Context())
			if api.callCount("WS:591") != 1 || !s.ImportedCommitted || !s.AckSent || s.CanRetryAck {
				t.Fatal("failed result persistence retried a remote ACK")
			}
			if tc.failures > 1 {
				if err == nil || s.State == TransferCompleted {
					t.Fatal("reported full success after final result could not be saved")
				}
				return
			}
			if err != nil || s.State != TransferCompleted {
				t.Fatal("did not recover a transient local write failure")
			}
			r := restartACKFixture(t, api, store, "100")
			cp, err := r.RecoverOrphanedState()
			if err != nil || cp == nil || !cp.AckSent || cp.State != TransferCompleted || r.Snapshot().CanRetryAck || api.callCount("WS:591") != 1 {
				t.Fatal("temporary write failure left a stale retry on restart")
			}
		})
	}
}

type delayedV2CheckpointStore struct {
	TransferArchiveStore
	started, resume chan struct{}
}

func (s delayedV2CheckpointStore) WriteTransferCheckpoint(key string, value any) error {
	if cp, ok := value.(TransferCheckpoint); ok && cp.ImportedCommitted && cp.State == TransferAcking {
		close(s.started)
		<-s.resume
	}
	return s.TransferArchiveStore.WriteTransferCheckpoint(key, value)
}

func TestV2CancelDuringCommitCannotLeaveRetryableSuccessOnDisk(t *testing.T) {
	_, store, api, m, _ := openTestTransferSetup(t, "100")
	m.mode, m.state, m.sessionID = ModePhoneTransferV2, TransferImporting, "fixture"
	m.requestStarted = time.Now()
	m.importedMessages = 5
	started, resume := make(chan struct{}), make(chan struct{})
	m.store = delayedV2CheckpointStore{store, started, resume}
	done := make(chan error, 1)
	go func() { done <- m.commitCompletedV2(t.Context()) }()
	awaitTransferLifecycle(t, started, "checkpoint write")
	s, err := m.Cancel(t.Context(), "explicit")
	close(resume)
	commitErr := <-done
	if err != nil || s.State != TransferCancelled || !errors.Is(commitErr, ErrTransferCancelled) {
		t.Fatal("explicit cancellation was not observed")
	}
	r := restartACKFixture(t, api, store, "100")
	cp, err := r.RecoverOrphanedState()
	if err != nil || cp == nil || cp.State != TransferCancelled || cp.ImportedMessages != 5 || r.Snapshot().CanRetryAck || api.callCount("WS:591") != 1 {
		t.Fatal("a racing write replaced an explicit cancellation with a success ACK")
	}
}
