package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
)

type transferLifecycleStore struct {
	TransferArchiveStore
	verify func(model.ID) error
}

func (s *transferLifecycleStore) VerifyAccount(self model.ID) error {
	return s.verify(self)
}

func awaitTransferLifecycle(t *testing.T, signal <-chan struct{}, label string) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for %s", label)
	}
}

func TestTransferWorkerStaysReservedThroughTerminalCallbacksAndCleanup(t *testing.T) {
	for _, worker := range []string{"phone", "backup-upload", "retry-ack"} {
		t.Run(worker, func(t *testing.T) {
			_, _, api, m, _ := openTestTransferSetup(t, "10001")
			requestFailure := errors.New("offline lifecycle fixture")
			replacementStarted := make(chan struct{})
			releaseReplacement := make(chan struct{})
			api.onPullV1 = func(payload map[string]any) (json.RawMessage, error) {
				m.mu.Lock()
				sid := m.sessionID
				m.mu.Unlock()
				if sid == "replacement" {
					close(replacementStarted)
					<-releaseReplacement
				}
				return nil, requestFailure
			}
			api.onSendWS = func(uint16, map[string]any) (json.RawMessage, error) { return nil, requestFailure }
			var attempted atomic.Bool
			var accepted, terminalCanStart bool
			replacementDone := make(chan error, 1)
			m.onSnapshotChange = func(s TransferSnapshot) {
				if (s.State != TransferFailed && s.State != TransferCompleted) || !attempted.CompareAndSwap(false, true) {
					return
				}
				terminalCanStart = s.CanStart
				go func() {
					_, err := m.RunPhoneTransfer(t.Context(), PhoneTransferOptions{Mode: ModePhoneTransferV1, SyncSession: "replacement"})
					replacementDone <- err
				}()
				select {
				case <-replacementStarted:
					accepted = true
				case err := <-replacementDone:
					if !errors.Is(err, ErrTransferAlreadyRunning) {
						t.Errorf("replacement returned %v instead of already-running", err)
					}
				case <-time.After(3 * time.Second):
					t.Error("replacement attempt blocked instead of rejecting busy worker")
				}
			}
			switch worker {
			case "phone":
				_, _ = m.RunPhoneTransfer(t.Context(), PhoneTransferOptions{Mode: ModePhoneTransferV1, SyncSession: "first"})
			case "backup-upload":
				_, _ = m.RunPCBackupUpload(t.Context(), PCBackupUploadOptions{})
			case "retry-ack":
				m.mode, m.state, m.sessionID = ModePhoneTransferV1, TransferAckPending, "first"
				m.importedCommitted = true
				_, _ = m.RetryPendingACK(t.Context())
			}
			if !attempted.Load() {
				t.Fatal("fixture did not reach a terminal callback")
			}
			if accepted {
				m.mu.Lock()
				replacementKeyWiped := m.privKey == nil
				m.mu.Unlock()
				close(releaseReplacement)
				<-replacementDone
				t.Fatalf("replacement started before prior worker returned; replacement runtime state cleared=%v", replacementKeyWiped)
			}
			if terminalCanStart {
				t.Fatal("terminal callback offered a restart while cleanup was still running")
			}
			if !m.Snapshot().CanStart {
				t.Fatal("finished worker did not release its lifecycle reservation")
			}
			if _, err := m.RunPhoneTransfer(t.Context(), PhoneTransferOptions{Mode: ModePhoneTransferV1, SyncSession: "after-finalization"}); errors.Is(err, ErrTransferAlreadyRunning) {
				t.Fatal("new worker remained blocked after previous cleanup completed")
			}
		})
	}
}

func TestTransferCancelKeepsRestartBlockedUntilRemoteCleanupFinishes(t *testing.T) {
	_, _, api, m, _ := openTestTransferSetup(t, "10001")
	firstStarted, releaseFirst := make(chan struct{}), make(chan struct{})
	cancelStarted, releaseCancel := make(chan struct{}), make(chan struct{})
	replacementStarted, releaseReplacement := make(chan struct{}), make(chan struct{})
	m.mode, m.state, m.sessionID = ModePhoneTransferV1, TransferAckPending, "first"
	m.importedCommitted = true
	api.onDeleteSnap = func(map[string]any) (json.RawMessage, error) {
		close(firstStarted)
		<-releaseFirst
		return json.RawMessage(`{"err":0}`), nil
	}
	api.onPullV1 = func(map[string]any) (json.RawMessage, error) {
		m.mu.Lock()
		sid := m.sessionID
		m.mu.Unlock()
		switch sid {
		case "replacement":
			close(replacementStarted)
			<-releaseReplacement
		}
		return nil, errors.New("offline lifecycle fixture")
	}
	api.onCancelPull = func(map[string]any) (json.RawMessage, error) {
		close(cancelStarted)
		<-releaseCancel
		return json.RawMessage(`{"err":0}`), nil
	}
	firstDone := make(chan struct{})
	go func() {
		defer close(firstDone)
		_, _ = m.RetryPendingACK(t.Context())
	}()
	awaitTransferLifecycle(t, firstStarted, "first request")
	cancelDone := make(chan struct{})
	go func() { defer close(cancelDone); _, _ = m.Cancel(t.Context(), "test") }()
	awaitTransferLifecycle(t, cancelStarted, "remote cancellation")
	close(releaseFirst)
	awaitTransferLifecycle(t, firstDone, "cancelled worker exit")
	// The worker has exited, but the cancellation operation still owns cleanup.
	replacementDone := make(chan error, 1)
	go func() {
		_, err := m.RunPhoneTransfer(t.Context(), PhoneTransferOptions{Mode: ModePhoneTransferV1, SyncSession: "replacement"})
		replacementDone <- err
	}()
	accepted := false
	select {
	case <-replacementStarted:
		accepted = true
	case err := <-replacementDone:
		if !errors.Is(err, ErrTransferAlreadyRunning) {
			t.Errorf("replacement returned %v instead of already-running", err)
		}
	case <-time.After(3 * time.Second):
		t.Error("replacement attempt blocked")
	}
	close(releaseCancel)
	awaitTransferLifecycle(t, cancelDone, "remote cancellation cleanup")
	if accepted {
		staleCancellation := m.Snapshot()
		close(releaseReplacement)
		<-replacementDone
		t.Fatalf("replacement started during old cancellation; old cleanup published %s for session %s", staleCancellation.State, staleCancellation.SessionID)
	}
	if snap := m.Snapshot(); snap.State != TransferCancelled || !snap.CanStart {
		t.Fatalf("finished cancellation did not release a retryable terminal state: %+v", snap)
	}
}

func TestCancelledCompetingStartCannotFailCurrentWorker(t *testing.T) {
	_, _, api, m, _ := openTestTransferSetup(t, "10001")
	started, release := make(chan struct{}), make(chan struct{})
	api.onPullV1 = func(map[string]any) (json.RawMessage, error) {
		close(started)
		<-release
		return nil, errors.New("offline lifecycle fixture")
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = m.RunPhoneTransfer(t.Context(), PhoneTransferOptions{Mode: ModePhoneTransferV1, SyncSession: "active"})
	}()
	awaitTransferLifecycle(t, started, "active worker request")
	before := m.Snapshot()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, competingErr := m.RunPhoneTransfer(ctx, PhoneTransferOptions{Mode: ModePhoneTransferV1})
	after := m.Snapshot()
	close(release)
	awaitTransferLifecycle(t, done, "active worker finish")
	if !errors.Is(competingErr, ErrTransferAlreadyRunning) || after.State != before.State || after.SessionID != before.SessionID {
		t.Fatalf("cancelled competing start changed active worker: err=%v before=%+v after=%+v", competingErr, before, after)
	}
}

func TestTransferStartReservationOnlyAcceptsItsContextGeneration(t *testing.T) {
	_, _, api, m, _ := openTestTransferSetup(t, "10001")
	api.onPullV1 = func(map[string]any) (json.RawMessage, error) {
		return nil, errors.New("offline lifecycle fixture")
	}
	ownerCtx, gen, ok := m.reserveTransferStart(t.Context(), ModePhoneTransferV1)
	if !ok {
		t.Fatal("could not reserve UI start")
	}
	before := api.totalCalls()
	_, competingErr := m.RunPhoneTransfer(t.Context(), PhoneTransferOptions{Mode: ModePhoneTransferV1})
	if !errors.Is(competingErr, ErrTransferAlreadyRunning) || api.totalCalls() != before {
		m.finishTransferStart(gen)
		t.Fatalf("unrelated context stole reserved UI start: err=%v calls=%d", competingErr, api.totalCalls()-before)
	}
	if _, err := m.RunPhoneTransfer(ownerCtx, PhoneTransferOptions{Mode: ModePhoneTransferV1}); errors.Is(err, ErrTransferAlreadyRunning) {
		t.Fatal("reservation owner could not start its worker")
	}
	m.finishTransferStart(gen)
	_, nextGen, ok := m.reserveTransferStart(t.Context(), ModePhoneTransferV1)
	if !ok {
		t.Fatal("completed reservation did not release")
	}
	before = api.totalCalls()
	_, staleErr := m.RunPhoneTransfer(ownerCtx, PhoneTransferOptions{Mode: ModePhoneTransferV1})
	if staleErr == nil || api.totalCalls() != before {
		m.finishTransferStart(nextGen)
		t.Fatalf("old UI generation reached a replacement reservation: err=%v calls=%d", staleErr, api.totalCalls()-before)
	}
	m.finishTransferStart(gen)
	m.mu.Lock()
	stillReserved := m.uiStartPending && m.uiStartGeneration == nextGen
	m.mu.Unlock()
	m.finishTransferStart(nextGen)
	if !stillReserved {
		t.Fatal("old generation finalized a newer UI reservation")
	}
}

func TestTransferCancelDuringPreparationRemainsCancelledAfterWorkerExit(t *testing.T) {
	_, store, _, m, _ := openTestTransferSetup(t, "10001")
	validating, release := make(chan struct{}), make(chan struct{})
	m.store = &transferLifecycleStore{TransferArchiveStore: store, verify: func(self model.ID) error {
		close(validating)
		<-release
		return store.VerifyAccount(self)
	}}
	done := make(chan error, 1)
	go func() {
		_, err := m.RunPhoneTransfer(t.Context(), PhoneTransferOptions{Mode: ModePhoneTransferV1})
		done <- err
	}()
	awaitTransferLifecycle(t, validating, "worker validation")
	cancelled, cancelErr := m.Cancel(t.Context(), "test_prepare_cancel")
	close(release)
	var workerErr error
	select {
	case workerErr = <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("cancelled preparation did not finish")
	}
	if cancelErr != nil || cancelled.State != TransferCancelled || !errors.Is(workerErr, context.Canceled) {
		t.Fatalf("preparation cancellation failed: snap=%+v cancelErr=%v workerErr=%v", cancelled, cancelErr, workerErr)
	}
	if final := m.Snapshot(); final.State != TransferCancelled || !final.CanStart {
		t.Fatalf("old preparation rewrote a completed cancellation: %+v", final)
	}
}

func TestTransferCancelledACKCannotRestorePendingOrCompletedState(t *testing.T) {
	for _, failACK := range []bool{false, true} {
		t.Run(fmt.Sprintf("ack-error=%v", failACK), func(t *testing.T) {
			_, _, api, m, _ := openTestTransferSetup(t, "10001")
			m.mode, m.state, m.sessionID = ModePhoneTransferV1, TransferAckPending, "cancelled-ack"
			m.importedCommitted = true
			started, release := make(chan struct{}), make(chan struct{})
			api.onDeleteSnap = func(map[string]any) (json.RawMessage, error) {
				close(started)
				<-release
				if failACK {
					return nil, errors.New("offline ACK failure after cancellation")
				}
				return json.RawMessage(`{"err":0}`), nil
			}
			done := make(chan struct{})
			go func() { defer close(done); _, _ = m.RetryPendingACK(t.Context()) }()
			awaitTransferLifecycle(t, started, "ACK request")
			cancelled, err := m.Cancel(t.Context(), "test_ack_cancel")
			close(release)
			awaitTransferLifecycle(t, done, "cancelled ACK exit")
			if err != nil || cancelled.State != TransferCancelled {
				t.Fatalf("could not cancel active ACK: snap=%+v err=%v", cancelled, err)
			}
			if final := m.Snapshot(); final.State != TransferCancelled || final.CanRetryAck || !final.CanStart {
				t.Fatalf("late ACK result rewrote cancellation: %+v", final)
			}
		})
	}
}
