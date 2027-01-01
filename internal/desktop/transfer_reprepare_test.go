package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"

	"zalo-go/internal/syncwire"
)

type configuredTransferAPI struct {
	*mockTransferAPI
	policy zalo.PhoneSyncConfig
}

func (a *configuredTransferAPI) PhoneSyncConfig() zalo.PhoneSyncConfig { return a.policy }

type cloudPartitionAPI struct{ *mockTransferAPI }

func (a *cloudPartitionAPI) SendToMePartition(_ context.Context, id model.ID) (string, error) {
	if id != "9990001" {
		return "", errors.New("wrong PC identity")
	}
	return "oneone/user-global-cloud", nil
}
func TestV2ConversationAddsSendToMePartition(t *testing.T) {
	m := &PhoneTransferManager{sendToMeID: "u9990001", api: &cloudPartitionAPI{newMockTransferAPI()}}
	got, err := m.ensureSyncV2SendToMePartition(t.Context(), []string{"group/501", "oneone/42"})
	if err != nil || !slices.Equal(got, []string{"group/501", "oneone/42", "oneone/user-global-cloud"}) {
		t.Fatalf("partitions=%v", got)
	}
	got, err = m.ensureSyncV2SendToMePartition(t.Context(), []string{"group/501", "oneone/user-global-cloud"})
	if err != nil || len(got) != 2 {
		t.Fatalf("duplicate SendToMe partition: %v", got)
	}
}

func TestV2RetryAfterHundredUnterminatedBatches(t *testing.T) {
	a, store, api, m, _ := openTestTransferSetup(t, "10001")
	cfg := m.phonePolicy()
	cfg.V2RePrepareMaxRounds = 1
	m.api = &configuredTransferAPI{api, cfg}
	m.receiveTimeout = 60 * time.Millisecond
	var oldSID, oldEK string
	requests := 0
	var reasons []int
	api.onRequestV2 = func(payload map[string]any) (json.RawMessage, error) {
		sid, ik, ek, req := assertValidSyncV2Request(t, payload)
		qs := req["queries"].([]map[string]any)
		data := payload["data"].(map[string]any)
		if data["ussidx"] != requests {
			t.Fatal("session index did not advance")
		}
		requests++
		switch requests {
		case 1:
			if len(qs) != 2 || data["tempKey"] != "first" {
				t.Fatal("initial request")
			}
			oldSID, oldEK = sid, ek
		case 2:
			if len(qs) != 1 || qs[0]["to"] != int64(9800) || qs[0]["partition"] != "group/502" || sid == oldSID || ek == oldEK || data["tempKey"] != "" {
				t.Fatal("retry lost its scope or key isolation")
			}
			s := m.Snapshot()
			if s.ImportedCommitted || s.AckSent || s.ImportedMessages != 100 || s.ReceivedChunks != 100 || s.RetryRound != 1 || s.RetryPartitions != 1 {
				t.Fatalf("bad state before retry %+v", s)
			}
			// A delayed response from the previous session must not end this one.
			stale, _ := json.Marshal(map[string]any{"syncId": oldSID, "status": 6, "fromDevice": 0})
			m.HandleControlEvent("transfer_sync2", "transfer_status", stale)
		default:
			t.Fatal("unbounded retry")
		}
		peer := newRealMobileSyncV2Peer(t)
		count := 100
		if requests == 2 {
			count = 1
		}
		for i := 0; i < count; i++ {
			n := i + 1
			part := "group/501"
			ts := uint64(10000 + n)
			if i == 98 {
				part = "group/502"
				ts = 9801
			}
			if requests == 2 {
				ts = 9800
				part = "group/502"
				n = 101
			}
			proto := syncwire.Sync2MessageChunk{Platform: syncwire.Sync2PlatformMobile, Partitions: []syncwire.Sync2Partition{{ID: part, Messages: []syncwire.Sync2Message{{SenderID: "301", ClientID: uint64(n), MsgType: syncwire.Sync2MsgTypeText, Timestamp: ts, GlobalID: fmt.Sprint(34000 + n), Content: "fixture"}}}}}
			var blob []byte
			typ := 1
			if i == 0 {
				typ = 2
				blob = peer.sealMetadataMsgChunk(t, ik, ek, proto)
			} else {
				blob = peer.sealMessageChunk(t, proto)
			}
			url := fmt.Sprintf("https://files-wpa.chat.zalo.me/fixture/%d.bin", n)
			api.chunks[url] = blob
			scopes := []event.SyncV2Scope{{Partition: part, From: 10, To: 1000}}
			if i == 0 {
				scopes = []event.SyncV2Scope{{Partition: "group/502"}}
			}
			if i == 98 {
				scopes = []event.SyncV2Scope{{Partition: "group/502", From: 9801}}
			}
			if i == 99 {
				scopes = []event.SyncV2Scope{{Partition: part}}
			}
			if requests == 2 {
				// The successful retry returns the rest of group/502,
				// including its message at the requested edge (9800).
				scopes = []event.SyncV2Scope{{Partition: part, To: 9800}}
			}
			raw, _ := json.Marshal(map[string]any{"syncId": sid, "idx": i, "isLast": requests == 2, "batchType": typ, "msgUrl": url, "scopes": scopes})
			m.HandleControlEvent("transfer_sync2", "upload_batch", raw)
		}
		return json.RawMessage("{}"), nil
	}
	api.onSendWS = func(cmd uint16, payload map[string]any) (json.RawMessage, error) {
		if cmd != WSCmdSyncAckDeleteSession {
			t.Fatalf("unexpected command %d", cmd)
		}
		d := payload["data"].(map[string]any)
		reasons = append(reasons, d["reason"].(int))
		var cp TransferCheckpoint
		if err := store.ReadTransferCheckpoint(transferStatePrefKey, &cp); err != nil {
			t.Fatal(err)
		}
		if cp.AckSent || cp.ImportedCommitted != (len(reasons) == 2) {
			t.Fatal("premature final acknowledgement")
		}
		return json.RawMessage("{}"), nil
	}
	snap, err := m.RunPhoneTransfer(t.Context(), PhoneTransferOptions{Mode: ModePhoneTransferV2, SyncV2Partitions: []string{"group/501", "group/502"}, TempKey: "first"})
	if err != nil || !snap.ImportedCommitted || !snap.AckSent || snap.ImportedMessages != 101 || snap.ReceivedChunks != 101 || !slices.Equal(reasons, []int{SyncDisposeError, SyncDisposeSyncSuccess}) {
		t.Fatalf("requests=%d reasons=%v snap=%+v err=%v", requests, reasons, snap, err)
	}
	var n int
	if err := a.reader().QueryRow("SELECT count(*) FROM history WHERE hidden=0 AND kind=?", threadKindPhoneGroup).Scan(&n); err != nil || n != 101 {
		t.Fatalf("stored=%d %v", n, err)
	}
	if !strings.Contains(m.transferReport(), "re_prepare") {
		t.Fatal("missing retry in diagnostic timeline")
	}
	assertStagingEmpty(t, m.stagingDir)
}

func TestV2RetryStopsAtConfiguredRoundAndCleanupFailure(t *testing.T) {
	for _, tc := range []struct {
		name      string
		rounds    int
		closeFail bool
		wanted    int
		code      TransferErrorCode
	}{
		{"disabled", 0, false, 1, TransferErrReceiveTimeout},
		{"one", 1, false, 2, TransferErrReceiveTimeout},
		{"failed_cleanup", 1, true, 1, TransferErrSessionClose},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, api, m, _ := openTestTransferSetup(t, "10001")
			cfg := m.phonePolicy()
			cfg.V2RePrepareMaxRounds = tc.rounds
			m.api = &configuredTransferAPI{api, cfg}
			m.receiveTimeout = 30 * time.Millisecond
			requests, disposals := 0, 0
			api.onRequestV2 = func(map[string]any) (json.RawMessage, error) { requests++; return json.RawMessage("{}"), nil }
			api.onSendWS = func(cmd uint16, payload map[string]any) (json.RawMessage, error) {
				if cmd != WSCmdSyncAckDeleteSession || payload["data"].(map[string]any)["reason"] != SyncDisposeError {
					t.Fatal("timeout sent success")
				}
				disposals++
				if tc.closeFail {
					return nil, errors.New("fixture network down")
				}
				return json.RawMessage("{}"), nil
			}
			s, err := m.RunPhoneTransfer(t.Context(), PhoneTransferOptions{Mode: ModePhoneTransferV2, SyncV2Partitions: []string{"group/501", "group/502"}, SkipConfirmWait: true})
			if err == nil || s.ErrorCode != tc.code || s.DisposePending != tc.closeFail || s.ImportedCommitted || s.AckSent || requests != tc.wanted || disposals != tc.wanted {
				t.Fatalf("requests=%d disposals=%d %+v %v", requests, disposals, s, err)
			}
		})
	}
}

func TestV2RetryRequiresMissingCommittedRange(t *testing.T) {
	w := syncV2Work{kind: "message", parts: []string{"a", "b", "c"}}
	c := newSyncV2Coverage(w.parts)
	c.record([]event.SyncV2Scope{{Partition: "a", To: syncV2MaxSafeTS}, {Partition: "b", From: 100}, {Partition: "c", To: 900}, {Partition: "other"}})
	timeout := &TransferError{Code: TransferErrReceiveTimeout}
	r, ok := w.retryMissing(c, 1, timeout)
	if !ok || !slices.Equal(r.parts, []string{"b", "c"}) {
		t.Fatalf("retry %+v", r)
	}
	if _, ok := r.retryMissing(c, 1, timeout); ok {
		t.Fatal("exceeded retry limit")
	}
	if _, ok := w.retryMissing(c, 1, &TransferError{Code: TransferErrMobileRejected}); ok {
		t.Fatal("retried rejection")
	}
	c.record([]event.SyncV2Scope{{Partition: "b"}, {Partition: "c"}})
	if _, ok := w.retryMissing(c, 1, timeout); ok {
		t.Fatal("requested already received scopes")
	}
}

func TestV2ResumeUsesActiveTimeAndGrace(t *testing.T) {
	for _, tt := range []struct{ spent, want int }{{0, 30}, {17, 13}, {24, 10}, {36, 4}, {41, 0}} {
		if got := resumedBatchBudget(30*time.Second, time.Duration(tt.spent)*time.Second); got != time.Duration(tt.want)*time.Second {
			t.Fatalf("spent=%d got=%s", tt.spent, got)
		}
	}
	for _, reset := range []bool{false, true} {
		m := v1ControlReviewManager()
		m.mode = ModePhoneTransferV2
		cfg := m.phonePolicy()
		cfg.V2ResetWaitAfterIdle = reset
		m.api = &configuredTransferAPI{newMockTransferAPI(), cfg}
		m.receiveTimeout = 30 * time.Second
		m.mobileConfirmed = true
		m.beginTransferWait(t.Context(), false)
		m.mu.Lock()
		m.waitActiveAt = time.Now().Add(-17 * time.Second)
		m.setMobileIdleLocked(true)
		m.wakePending = true
		m.setMobileIdleLocked(false)
		left := time.Until(m.waitDeadline)
		renewed := m.renewActiveWaitLocked(time.Now().Add(3 * time.Second))
		m.mu.Unlock()
		m.finishTransferWait()
		if reset && left < 29*time.Second || !reset && (left < 12*time.Second || left > 14*time.Second || renewed) {
			t.Fatalf("reset=%v left=%s renewed=%v", reset, left, renewed)
		}
	}
}

func TestV2RemainingRangeRespectsGapsAndSingleConversationFallback(t *testing.T) {
	w := syncV2Work{kind: "message", round: 1, parts: []string{"a", "b", "c"}, upper: map[string]int64{"a": 800}}
	c := w.coverage()
	c.from = 100
	c.record([]event.SyncV2Scope{{Partition: "a", From: 550, To: 800}, {Partition: "a", From: 200, To: 480}, {Partition: "b", From: 90}, {Partition: "c", From: 900, To: 880}})
	timeout := &TransferError{Code: TransferErrReceiveTimeout}
	if _, ok := w.retryMissing(c, 1, timeout); ok {
		t.Fatal("extra grouped retry")
	}
	individual := w.splitRemaining(c, timeout)
	if len(individual) != 2 || individual[0].upper["a"] != 549 || individual[1].upper["c"] != syncV2MaxSafeTS {
		t.Fatalf("fallback lost the gap: %+v", individual)
	}
	if got := individual[0].splitRemaining(c, timeout); len(got) != 0 {
		t.Fatal("recursive fallback")
	}
	if got := w.splitRemaining(c, &TransferError{Code: TransferErrMobileRejected}); len(got) != 0 {
		t.Fatal("retried mobile rejection")
	}
}

func TestV2PartialCoverageKeepsOriginalLimit(t *testing.T) {
	w := syncV2Work{kind: "message", parts: []string{"a", "b"}}
	c := w.coverage()
	c.remaining["a"] = 50
	c.commit([]event.SyncV2Scope{{Partition: "a", From: 501}}, syncV2BatchRows{"a": {count: 28}, "b": {count: 50}})
	r, ok := w.retryMissing(c, 1, &TransferError{Code: TransferErrReceiveTimeout})
	if !ok || r.upper["a"] != 500 || r.limits["a"] != 22 {
		t.Fatalf("wrong cursor %+v", r)
	}
	next := r.coverage()
	next.commit([]event.SyncV2Scope{{Partition: "a", From: 101, To: 500}}, syncV2BatchRows{"a": {count: 22}})
	if next.cursor["a"] >= next.from {
		t.Fatal("retry exceeded configured message limit")
	}
}
