package desktop

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"zalo-go/internal/inbox"
	"zalo-go/internal/syncwire"
)

func TestTransferEnvelopeRoundTrip(t *testing.T) {
	priv, pub, err := generateSessionKeypair()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		wrap func(string, []byte) (string, error)
	}{
		{"mobile", WrapTransferKeyPKCS1v15},
		{"legacy_fixture", WrapTransferKey},
	} {
		t.Run(tc.name, func(t *testing.T) {
			key := bytes.Repeat([]byte{0, 0x20, 0x80, '\n'}, 8)
			envelope, err := tc.wrap(pub, key)
			if err != nil {
				t.Fatal(err)
			}
			got, err := (DefaultTransferCodec{}).UnwrapKey(priv, envelope)
			if err != nil || !bytes.Equal(got, key) {
				t.Fatalf("binary key round trip failed: %v", err)
			}
		})
	}
	if _, err := (DefaultTransferCodec{}).UnwrapKey(priv, "invalid!"); err == nil {
		t.Fatal("accepted a malformed envelope")
	}
}

// Exercise the normal mock API, SQLite transaction and terminal ACK, including
// recovery from the exact checkpoint that a new process would see.
func TestV1VerifiedChunkBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name         string
		indices      []int
		payloadTotal int
		outerTotal   int
		ok           bool
	}{
		{"out_of_order", []int{1, 0}, 2, 2, true},
		{"missing_index_zero", []int{1}, 1, 1, false},
		{"gap", []int{2, 0}, 2, 2, false},
		{"last_only_in_payload", []int{0}, 1, 0, true},
		{"truncated_outer_total", []int{0}, 2, 1, false},
		{"no_end_marker", []int{0}, 0, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, store, api, m, _ := openTestTransferSetup(t, "100")
			m.receiveTimeout = 35 * time.Millisecond
			key := mustRandomAESKey(t)
			api.onPullV1 = func(req map[string]any) (json.RawMessage, error) {
				for _, i := range tc.indices {
					pkg := TransferPackagePayload{Version: 1, Domain: DomainPhoneTransferPackage, AccountID: "100", SessionID: m.currentSessionID(), ChunkIndex: i, TotalChunks: tc.payloadTotal,
						Messages: []TransferMessageEntry{{ThreadID: "u88", Message: inbox.Message{ID: fmt.Sprint(500 + i), UID: "88", At: int64(100 + i), Text: "fixture"}}}}
					ct, d := mustSealTestChunk(t, key, req["public_key"].(string), pkg, fmt.Sprintf("https://fixture.invalid/%d", i), false)
					d.TotalChunks, d.IsLast, d.InlineCipher = tc.outerTotal, false, ct
					if !m.PushChunk(d) {
						t.Fatal("failed to queue mock chunk")
					}
				}
				return json.RawMessage("{}"), nil
			}
			s, err := m.RunPhoneTransfer(t.Context(), PhoneTransferOptions{Mode: ModePhoneTransferV1, SkipConfirmWait: true})
			var cp TransferCheckpoint
			if e := store.ReadTransferCheckpoint(transferStatePrefKey, &cp); e != nil {
				t.Fatal(e)
			}
			if tc.ok {
				if err != nil || s.State != TransferCompleted || !s.AckSent || s.ImportedMessages != len(tc.indices) || !cp.ImportedCommitted || !cp.AckSent {
					t.Fatalf("complete payload: state=%s saved=%d expected=%d error=%v", s.State, s.ImportedMessages, s.TotalChunks, err)
				}
			} else if err == nil || s.ImportedCommitted || s.AckSent || cp.ImportedCommitted || cp.AckSent || api.callCount("DeleteMobileSnapshot") != 0 || api.callCount("ConfirmSyncMsg") != 0 {
				t.Fatalf("incomplete payload acknowledged: state=%s saved=%d total=%d ack=%t checkpoint=%t err=%v", s.State, s.ImportedMessages, s.TotalChunks, s.AckSent, cp.ImportedCommitted, err)
			}
		})
	}
}

func TestTransferHistoryRestoresChunkTotals(t *testing.T) {
	for _, mode := range []TransferMode{ModePhoneTransferV1, ModePhoneTransferV2} {
		cp := TransferCheckpoint{Mode: mode, State: TransferCompleted, UpdatedAtMS: 100, TotalChunks: 2, ReceivedChunks: map[int]string{0: "a", 1: "b"}, ImportedCommitted: true, AckSent: true}
		if mode == ModePhoneTransferV2 {
			cp.PriorChunks = 4
		}
		got := summaryOfPhoneResult(cp).saved().snapshot
		if got.TotalChunks != 2+cp.PriorChunks || got.ReceivedChunks != got.TotalChunks || got.State != TransferCompleted {
			t.Errorf("mode=%s restored %d/%d chunks, want %d/%d", mode, got.ReceivedChunks, got.TotalChunks, 2+cp.PriorChunks, 2+cp.PriorChunks)
		}
	}
}

func TestTransferViewRetargetsScrollDuringRead(t *testing.T) {
	a, _, _, m, _ := openTestTransferSetup(t, "100")
	n := transferViewFixture(t, a, m, "23")
	if err := a.flush([]record{
		{id: "23", msg: transferViewMessage("23", "101", 100)},
		{id: "23", msg: transferViewMessage("23", "102", 200)},
		{id: "23", msg: transferViewMessage("23", "103", 300)},
	}); err != nil {
		t.Fatal(err)
	}
	groups.page = []inbox.Message{transferViewMessage("23", "103", 300), transferViewMessage("23", "102", 200)}
	called := false
	n.refreshTransferredHistoryWithDone(func(err error) {
		called = true
		if err != nil || len(groups.page) != 3 || groups.page[2].ID != "101" {
			t.Fatalf("completion skipped the newly visible page: rows=%d err=%v", len(groups.page), err)
		}
	})
	apply := nextTransferViewAction(t, n)
	// The first read was requested at the latest message. Scroll upward
	// before SDL applies it, keeping the same conversation selected.
	groups.detached, groups.pageOffset, groups.scrollPixels = true, 1, 14
	groups.captureScrollAnchor()
	apply()
	if !called {
		nextTransferViewAction(t, n)()
	}
	if !called || groups.pageOffset != 1 || groups.scrollPixels != 14 || groups.page[1].ID != "102" || !groups.detached {
		t.Fatal("scroll position or callback lost")
	}
}

func TestTransferInitialLastIndexPrecedesEarlierChunks(t *testing.T) {
	items, _, err := parseChunksFromResponse(json.RawMessage(`{"chunks":[{"idx":2,"isLast":true,"url":"fixture"}]}`), "s", "100", "")
	if err != nil || len(items) != 1 || items[0].TotalChunks != 3 || !items[0].IsLast {
		t.Fatalf("final index 2 must leave room for 0 and 1: %+v err=%v", items, err)
	}
	items, _, err = parseChunksFromResponse(json.RawMessage(`{"chunks":[{"idx":0,"isLast":false,"url":"fixture"}]}`), "s", "100", "")
	if err != nil || len(items) != 1 || items[0].TotalChunks != 0 || items[0].IsLast {
		t.Fatalf("a partial response must not invent the final index: %+v err=%v", items, err)
	}
}

func TestV2FinalBoundaryRequiresConsistentEvidence(t *testing.T) {
	for _, tc := range []struct {
		name                           string
		batches, declared, last, saved int
		want                           TransferErrorCode
	}{
		{"conflicting", 3, 3, 1, 1, TransferErrPayloadInvalid},
		{"missing", 2, 0, -1, 2, TransferErrReceiveTimeout},
		{"complete", 2, 0, 1, 2, TransferErrNone},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, store, api, m, _ := openTestTransferSetup(t, "100")
			m.receiveTimeout = 50 * time.Millisecond
			api.onRequestV2 = func(req map[string]any) (json.RawMessage, error) {
				sid, ik, ek, _ := assertValidSyncV2Request(t, req)
				peer := newRealMobileSyncV2Peer(t)
				for i := 0; i < tc.batches; i++ {
					part := syncwire.Sync2Partition{ID: "oneone/102", Messages: []syncwire.Sync2Message{{SenderID: "102", MsgType: syncwire.Sync2MsgTypeText, GlobalID: fmt.Sprint(100 + i), Timestamp: uint64(1000 + i), Content: "fixture"}}}
					chunk := syncwire.Sync2MessageChunk{Platform: syncwire.Sync2PlatformMobile, Partitions: []syncwire.Sync2Partition{part}}
					url := fmt.Sprintf("https://fixture.invalid/%d", i)
					total, typ := 0, 1
					if i == 0 {
						total, typ = tc.declared, 2
						api.chunks[url] = peer.sealMetadataMsgChunk(t, ik, ek, chunk)
					} else {
						api.chunks[url] = peer.sealMessageChunk(t, chunk)
					}
					// A scope spanning the entire requested range still needs
					// a consistent final index or an explicit total.
					raw, _ := json.Marshal(map[string]any{"syncId": sid, "idx": i, "isLast": i == tc.last, "totalChunks": total, "batchType": typ, "msgUrl": url, "scopes": []map[string]any{{"partition": part.ID, "from": 0, "to": 0}}})
					m.HandleControlEvent("transfer_sync2", "upload_batch", raw)
				}
				return json.RawMessage("{}"), nil
			}
			s, err := m.RunPhoneTransfer(t.Context(), PhoneTransferOptions{Mode: ModePhoneTransferV2, SyncV2Partitions: []string{"oneone/102"}, SkipConfirmWait: true})
			var cp TransferCheckpoint
			if e := store.ReadTransferCheckpoint(transferStatePrefKey, &cp); e != nil {
				t.Fatal(e)
			}
			ok := tc.want == TransferErrNone
			reason := SyncDisposeError
			if ok {
				reason = SyncDisposeSyncSuccess
			}
			if (err == nil) != ok || s.ErrorCode != tc.want || s.ImportedCommitted != ok || s.AckSent != ok || cp.ImportedCommitted != ok || cp.AckSent != ok || len(api.wsCalls) != 1 || api.wsCalls[0].payload["data"].(map[string]any)["reason"] != reason {
				t.Fatalf("state=%s saved=%d ack=%t err=%v", s.State, s.ImportedMessages, s.AckSent, err)
			}
			if page, e := a.page(t.Context(), "u102", inbox.Message{}); e != nil || len(page) != tc.saved {
				t.Fatalf("stored rows=%d want=%d err=%v", len(page), tc.saved, e)
			}
			for _, got := range []TransferSnapshot{s, summaryOfPhoneResult(cp).saved().snapshot} {
				if got.ImportedMessages != tc.saved || tc.want == TransferErrReceiveTimeout && (!strings.Contains(got.StatusLabel, "kết thúc") || !strings.Contains(transferWaitDetail(got), "kết thúc") || got.TotalChunks != 0) {
					t.Errorf("wrong live or saved result: %s (%d saved)", got.StatusLabel, got.ImportedMessages)
				}
			}
		})
	}
}
