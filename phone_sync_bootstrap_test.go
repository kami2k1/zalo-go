package main

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

// A metadata outage must not delay the independent phone-sync request. This
// transport deliberately cannot return until canceled if that API is called.
type blockingPhoneBootstrapAPI struct {
	*mockTransferAPI
	backupCalled chan struct{}
}

func (a *blockingPhoneBootstrapAPI) GetBackupMsgInfo(ctx context.Context) (json.RawMessage, error) {
	a.record("GetBackupMsgInfo")
	close(a.backupCalled)
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestPhoneSyncBootstrapDoesNotWaitForBackupMetadata(t *testing.T) {
	for _, mode := range []TransferMode{ModePhoneTransferV1, ModePhoneTransferV2} {
		t.Run(string(mode), func(t *testing.T) {
			if mode == ModePhoneTransferV2 {
				requireLocalAsset(t, "wasm/libzproto_wasm_bg.wasm")
			}
			_, _, base, mgr, _ := openTestTransferSetup(t, "10001")
			api := &blockingPhoneBootstrapAPI{mockTransferAPI: base, backupCalled: make(chan struct{})}
			mgr.api = api
			ctx, cancel := context.WithCancel(t.Context())
			requested := make(chan struct{}, 1)
			wakeRequested := make(chan struct{}, 1)
			stopAfterRequest := errors.New("offline fixture stops after phone request")
			base.onPullV1 = func(map[string]any) (json.RawMessage, error) {
				requested <- struct{}{}
				return nil, stopAfterRequest
			}
			base.onRequestV2 = func(payload map[string]any) (json.RawMessage, error) {
				requested <- struct{}{}
				// RequestTransferSyncV2 is the production cmd 590 adapter. Once
				// an existing session reports mobile idle, cmd 592 must also be
				// reachable without querying the unrelated backup service.
				data, _ := payload["data"].(map[string]any)
				syncID, _ := data["syncId"].(string)
				idle, _ := json.Marshal(map[string]any{"syncId": syncID, "status": MobileStatusIdle, "fromDevice": 0})
				mgr.HandleControlEvent("transfer_sync2", "transfer_status", idle)
				return nil, stopAfterRequest
			}
			base.onSendWS = func(cmd uint16, _ map[string]any) (json.RawMessage, error) {
				if cmd == WSCmdSyncRequestMobileWakeUp {
					wakeRequested <- struct{}{}
				}
				return json.RawMessage(`{}`), nil
			}
			done := make(chan struct{})
			var runErr error
			t.Cleanup(func() {
				cancel()
				select {
				case <-done:
				case <-time.After(3 * time.Second):
					t.Error("phone bootstrap worker did not stop")
				}
			})
			go func() {
				_, runErr = mgr.RunPhoneTransfer(ctx, PhoneTransferOptions{Mode: mode})
				close(done)
			}()
			select {
			case <-requested:
			case <-api.backupCalled:
				t.Fatal("phone sync waited for backup metadata before requesting the phone")
			case <-time.After(2 * time.Second):
				t.Fatal("phone sync request did not start")
			}
			if mode == ModePhoneTransferV2 {
				select {
				case <-wakeRequested:
				case <-time.After(time.Second):
					t.Fatal("idle mobile could not reach cmd 592 after sync request")
				}
			}
			select {
			case <-done:
			case <-time.After(time.Second):
				t.Fatal("fixture did not stop after observing phone request")
			}
			if !errors.Is(runErr, stopAfterRequest) {
				t.Fatalf("unexpected bootstrap outcome: %v", runErr)
			}
			if api.callCount("GetBackupMsgInfo") != 0 {
				t.Fatal("phone sync queried backup metadata")
			}
		})
	}
}

func TestPCBackupRestoreBootstrapStillRequiresBackupMetadata(t *testing.T) {
	_, _, base, mgr, _ := openTestTransferSetup(t, "10001")
	api := &blockingPhoneBootstrapAPI{mockTransferAPI: base, backupCalled: make(chan struct{})}
	mgr.api = api
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("backup inspection did not stop on cancellation")
		}
	})
	go func() {
		_, _ = mgr.RunPhoneTransfer(ctx, PhoneTransferOptions{Mode: ModePCBackupRestore})
		close(done)
	}()
	select {
	case <-api.backupCalled:
	case <-time.After(2 * time.Second):
		t.Fatal("PC backup restore bypassed its required metadata inspection")
	}
	if base.callCount("DownloadPC") != 0 {
		t.Fatal("PC backup restore downloaded before metadata was available")
	}
}
