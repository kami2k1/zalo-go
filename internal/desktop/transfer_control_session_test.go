package desktop

import (
	"encoding/json"
	"testing"

	"github.com/kami2k1/zalo-api/event"
)

func TestV2UnboundMobileSignalsCannotCancelOrConfirmNextRequest(t *testing.T) {
	m := v1ControlReviewManager()
	m.mode, m.api = ModePhoneTransferV2, newMockTransferAPI()
	m.sessionID, m.sync2USSIdx, m.sync2DBType = "new-request", 1, "message"
	send := func(act, data string) {
		m.HandleSyncState(event.SyncState{ActType: "transfer_sync2", Action: act, Data: json.RawMessage(data)})
	}
	send("transfer_status", `{"syncId":"new-request","fromDevice":0,"status":3}`)
	previous := m.Snapshot()
	if previous.MobileStatus != MobileStatusWaitingConfirm {
		t.Fatal("did not record a bound mobile event")
	}
	for _, control := range []struct{ act, data string }{
		{"transfer_status", `{"fromDevice":0,"status":7}`},
		{"transfer_status", `{"fromDevice":"Mobile","status":5}`},
		{"transfer_status", `{"syncId":"","fromDevice":0,"status":4}`},
		{"transfer_status", `{"syncId":null,"fromDevice":0,"status":10}`},
		{"transfer_status", `{"syncId":"old-request","fromDevice":0,"status":9}`},
		{"transfer_status", `{"fromDevice":0,"status":2}`},
		{"transfer_error", `{"fromDevice":0,"error_code":211}`},
		{"transfer_error", `{"batchType":1,"error_code":211}`},
		{"upload_batch", `{"fromDevice":0,"idx":0,"msgUrl":"https://fixture.invalid/old"}`},
		{"upload_batch", `{"fromDevice":0,"err":7}`},
	} {
		send(control.act, control.data)
		got := m.Snapshot()
		if got.MobileConfirmed || got.BypassConfirmed || got.MobileStatus != previous.MobileStatus || m.IsMobileIdle() || got.LastControlCode != previous.LastControlCode || got.LastControlAtMS != previous.LastControlAtMS || len(m.batchCh) != 0 || len(m.confirmCh) != 0 || len(m.batchErrCh) != 0 {
			t.Fatalf("unbound %s changed the new session: status=%d confirms=%d errors=%d batches=%d", control.act, got.MobileStatus, len(m.confirmCh), len(m.batchErrCh), len(m.batchCh))
		}
	}
	send("transfer_status", `{"syncId":"new-request","fromDevice":0,"status":5}`)
	if len(m.confirmCh) != 1 || <-m.confirmCh != MobileStatusBypassConfirmed || !m.Snapshot().BypassConfirmed {
		t.Fatal("the new request's bound status was dropped")
	}
	send("transfer_status", `{"syncId":"new-request","fromDevice":0,"status":7}`)
	if len(m.confirmCh) != 1 || <-m.confirmCh != MobileStatusUserCancel {
		t.Fatal("the new request's bound cancellation was dropped")
	}
}

func TestV2NativeControlsCannotUseLegacySessionFallback(t *testing.T) {
	m := v1ControlReviewManager()
	m.mode, m.api = ModePhoneTransferV2, &zaloTransferAPI{}
	m.HandleControlEvent("transfer_sync2", "transfer_status", json.RawMessage(`{"status":4}`))
	m.HandleControlEvent("transfer_sync2", "transfer_error", json.RawMessage(`{"error_code":9}`))
	m.HandleControlEvent("transfer_sync2", "upload_batch", json.RawMessage(`{"idx":3,"msgUrl":"https://fixture.invalid/stale"}`))
	if len(m.confirmCh) != 0 || len(m.batchCh) != 0 || len(m.batchErrCh) != 0 || m.Snapshot().LastControlEvent != "" {
		t.Fatal("native transport accepted an unbound legacy event")
	}
	m.HandleControlEvent("transfer_sync2", "transfer_status", json.RawMessage(`{"syncId":"current-v1","fromDevice":0,"status":4}`))
	if len(m.confirmCh) != 1 {
		t.Fatal("bound confirmation was dropped")
	}
}
