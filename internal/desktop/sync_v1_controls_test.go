package desktop

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"
)

func v1ControlReviewManager() *PhoneTransferManager {
	return &PhoneTransferManager{
		mode: ModePhoneTransferV1, state: TransferWaitingConfirm,
		pcName: "TEST-PC", sessionID: "current-v1", pubKeyEncoded: "current-public-identity",
		confirmCh: make(chan int, 8), batchCh: make(chan TransferChunkDescriptor, 8), batchErrCh: make(chan error, 8),
	}
}

func TestV1ControlsAreCorrelatedToCurrentDeviceAndSession(t *testing.T) {
	for _, tc := range []struct{ name, host, key string }{
		{"other-host", "OTHER-PC", "current-public-identity"},
		{"old-session", "TEST-PC", "old-public-identity"},
		{"missing-host", "", "current-public-identity"},
		{"missing-key", "TEST-PC", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := v1ControlReviewManager()
			for _, act := range []string{"user_confirm", "transfer_error"} {
				payload, _ := json.Marshal(map[string]any{"pc_name": tc.host, "public_key": tc.key, "user_action": 0, "status": 2, "error_code": 1})
				m.HandleControlEvent("syncmsgmb", act, payload)
			}
			if len(m.confirmCh) != 0 || len(m.batchErrCh) != 0 || m.mobileIdle || m.mobileStatus != 0 {
				t.Fatal("unrelated control changed or cancelled active V1 transfer")
			}
		})
	}
	m := v1ControlReviewManager()
	var snapshots atomic.Int32
	m.onSnapshotChange = func(TransferSnapshot) { snapshots.Add(1) }
	m.HandleControlEvent("syncmsgmb", "user_confirm", json.RawMessage(`{"pc_name":"TEST-PC","public_key":"current-public-identity","user_action":1}`))
	if len(m.confirmCh) != 1 || <-m.confirmCh != MobileStatusConfirmed || snapshots.Load() != 1 {
		t.Fatal("matching confirmation did not advance worker and refresh status")
	}
	m.HandleControlEvent("syncmsgmb", "transfer_error", json.RawMessage(`{"pc_name":"TEST-PC","public_key":"current-public-identity","status":2,"error_code":0}`))
	if !m.IsMobileIdle() {
		t.Fatal("matching mobile idle event was lost")
	}
	m.HandleControlEvent("syncmsgmb", "transfer_error", json.RawMessage(`{"pc_name":"TEST-PC","public_key":"current-public-identity","error_code":9}`))
	if len(m.batchErrCh) != 1 {
		t.Fatal("matching transfer failure was lost")
	}
}

func TestV1ControlsIgnoreUnknownActionsAndInactiveRuns(t *testing.T) {
	m := v1ControlReviewManager()
	m.HandleControlEvent("syncmsgmb", "user_confirm", json.RawMessage(`{"pc_name":"TEST-PC","public_key":"current-public-identity","user_action":99}`))
	if len(m.confirmCh) != 0 {
		t.Fatal("unknown user action became a rejection")
	}
	m.state = TransferCompleted
	m.HandleControlEvent("syncmsgmb", "user_confirm", json.RawMessage(`{"pc_name":"TEST-PC","public_key":"current-public-identity","user_action":0}`))
	m.HandleControlEvent("syncmsgmb", "syncmsg_info", json.RawMessage(`{"public_key":"current-public-identity","url":"https://files.zadn.vn/old"}`))
	if len(m.confirmCh) != 0 || len(m.batchCh) != 0 {
		t.Fatal("finished V1 session accepted late events")
	}
}

func TestTransferChunkQueueRejectsStaleOrInactiveRuns(t *testing.T) {
	t.Run("old-session", func(t *testing.T) {
		m := v1ControlReviewManager()
		if m.PushChunk(TransferChunkDescriptor{SessionID: "previous-v1"}) || len(m.batchCh) != 0 || len(m.batchErrCh) != 0 {
			t.Fatal("descriptor from a replaced run reached the current run")
		}
	})
	t.Run("inactive", func(t *testing.T) {
		m := v1ControlReviewManager()
		m.state = TransferCompleted
		if m.PushChunk(TransferChunkDescriptor{SessionID: m.sessionID}) || len(m.batchCh) != 0 {
			t.Fatal("completed run accepted a late descriptor")
		}
	})
	t.Run("missing-session-is-current", func(t *testing.T) {
		m := v1ControlReviewManager()
		if !m.PushChunk(TransferChunkDescriptor{URL: "https://files.zadn.vn/current"}) {
			t.Fatal("current run rejected a descriptor without an optional session ID")
		}
		if got := <-m.batchCh; got.SessionID != m.sessionID {
			t.Fatalf("descriptor was not pinned to its run: got session %q", got.SessionID)
		}
	})
}

func TestTransferChunkBacklogFailsPromptlyWithoutConfirmingDroppedBatch(t *testing.T) {
	for _, mode := range []TransferMode{ModePhoneTransferV1, ModePhoneTransferV2} {
		t.Run(string(mode), func(t *testing.T) {
			m := v1ControlReviewManager()
			m.mode = mode
			m.batchCh = make(chan TransferChunkDescriptor, 1)
			m.batchCh <- TransferChunkDescriptor{SessionID: m.sessionID, ChunkIndex: 7}
			done := make(chan struct{})
			go func() {
				defer close(done)
				if mode == ModePhoneTransferV1 {
					m.HandleControlEvent("syncmsgmb", "syncmsg_info", json.RawMessage(`{"public_key":"current-public-identity","url":"https://files.zadn.vn/current"}`))
				} else {
					m.HandleControlEvent("transfer_sync2", "upload_batch", json.RawMessage(`{"syncId":"current-v1","idx":8,"msgUrl":"https://files.zadn.vn/current"}`))
				}
			}()
			select {
			case <-done:
			case <-time.After(time.Second):
				t.Fatal("control handler blocked on a full transfer queue")
			}
			select {
			case err := <-m.batchErrCh:
				if !errors.Is(err, ErrTransferSizeLimit) {
					t.Fatalf("backlog did not report an explicit size-limit failure: %v", err)
				}
			default:
				t.Fatal("required transfer descriptor was silently dropped")
			}
			if len(m.confirmCh) != 0 {
				t.Fatal("dropped descriptor was incorrectly confirmed")
			}
			if got := <-m.batchCh; got.ChunkIndex != 7 {
				t.Fatal("overflow replaced an already queued descriptor")
			}
		})
	}
}

func TestV1MatchingInfoQueuesCurrentRunAndConfirms(t *testing.T) {
	m := v1ControlReviewManager()
	m.HandleControlEvent("syncmsgmb", "syncmsg_info", json.RawMessage(`{"uid":"mobile-uid","public_key":"current-public-identity","url":"https://files.zadn.vn/current"}`))
	if len(m.batchCh) != 1 || len(m.confirmCh) != 1 {
		t.Fatal("matching transfer info was not delivered with its implicit confirmation")
	}
	if desc := <-m.batchCh; desc.SessionID != m.sessionID || desc.RawUID != "mobile-uid" || !desc.FromSyncMsgInfo {
		t.Fatalf("transfer info lost its run identity or mobile metadata: %+v", desc)
	}
	if <-m.confirmCh != MobileStatusConfirmed || m.RawUID() != "mobile-uid" {
		t.Fatal("matching transfer info did not preserve confirmation or raw UID")
	}
}

func TestV2ControlsIgnoreUnrelatedAndInactiveRuns(t *testing.T) {
	controls := []struct{ act, data string }{
		{"transfer_status", `{"syncId":"%s","fromDevice":%s,"status":2}`},
		{"upload_batch", `{"syncId":"%s","fromDevice":%s,"msgUrl":"https://files.zadn.vn/current"}`},
		{"upload_batch", `{"syncId":"%s","fromDevice":%s,"err":9}`},
		{"transfer_error", `{"syncId":"%s","fromDevice":%s,"error_code":9}`},
		{"transfer_error", `{"syncId":"%s","fromDevice":%s,"status":2}`},
	}
	for _, tc := range []struct {
		name, session, device string
		mode                  TransferMode
		state                 TransferState
	}{
		{"old-session", "previous-v2", "0", ModePhoneTransferV2, TransferWaitingConfirm},
		{"other-device", "current-v1", "2", ModePhoneTransferV2, TransferWaitingConfirm},
		{"completed", "current-v1", "0", ModePhoneTransferV2, TransferCompleted},
		{"idle", "current-v1", "0", ModePhoneTransferV2, TransferIdle},
		{"wrong-mode", "current-v1", "0", ModePhoneTransferV1, TransferWaitingConfirm},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := v1ControlReviewManager()
			m.mode, m.state = tc.mode, tc.state
			for _, control := range controls {
				m.HandleControlEvent("transfer_sync2", control.act, json.RawMessage(fmt.Sprintf(control.data, tc.session, tc.device)))
			}
			if len(m.confirmCh) != 0 || len(m.batchCh) != 0 || len(m.batchErrCh) != 0 || m.mobileIdle || m.mobileStatus != 0 {
				t.Fatal("unrelated V2 control changed the current run")
			}
		})
	}
}

func TestV2ControlsAcceptOmittedOptionalIdentityOnActiveRun(t *testing.T) {
	m := v1ControlReviewManager()
	m.mode = ModePhoneTransferV2
	m.HandleControlEvent("transfer_sync2", "transfer_status", json.RawMessage(`{"status":4}`))
	if len(m.confirmCh) != 1 || <-m.confirmCh != MobileStatusConfirmed {
		t.Fatal("active V2 status with omitted optional fields was lost")
	}
	m.HandleControlEvent("transfer_sync2", "upload_batch", json.RawMessage(`{"idx":3,"msgUrl":"https://files.zadn.vn/current"}`))
	if len(m.batchCh) != 1 {
		t.Fatal("active V2 descriptor with omitted optional fields was lost")
	}
	if desc := <-m.batchCh; desc.SessionID != m.sessionID || desc.ChunkIndex != 3 {
		t.Fatalf("V2 descriptor was not pinned to the current run: %+v", desc)
	}
	m.HandleControlEvent("transfer_sync2", "transfer_error", json.RawMessage(`{"status":2}`))
	if !m.IsMobileIdle() {
		t.Fatal("active V2 mobile idle state with omitted optional fields was lost")
	}
	m.HandleControlEvent("transfer_sync2", "transfer_error", json.RawMessage(`{"error_code":9}`))
	if len(m.batchErrCh) != 1 {
		t.Fatal("active V2 failure with omitted optional fields was lost")
	}
}
