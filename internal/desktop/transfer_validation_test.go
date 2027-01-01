package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/kami2k1/zalo-api/event"

	"zalo-go/internal/inbox"
	"zalo-go/internal/syncwire"
)

type rejectFinalV2Checkpoint struct{ TransferArchiveStore }

func (s rejectFinalV2Checkpoint) WriteTransferCheckpoint(key string, v any) error {
	if cp, ok := v.(TransferCheckpoint); ok && cp.ImportedCommitted && !cp.AckSent {
		return errors.New("fixture: disk unavailable")
	}
	return s.TransferArchiveStore.WriteTransferCheckpoint(key, v)
}

func TestV2FinalConfirmationRequiresCheckedArchive(t *testing.T) {
	for _, mode := range []string{"missing_chat", "gap", "checkpoint", "ok"} {
		t.Run(mode, func(t *testing.T) {
			a, store, api, m, _ := openTestTransferSetup(t, "100")
			if mode == "checkpoint" {
				m.store = rejectFinalV2Checkpoint{store}
			}
			api.onRequestV2 = func(req map[string]any) (json.RawMessage, error) {
				sid, ik, ek, _ := assertValidSyncV2Request(t, req)
				peer := newRealMobileSyncV2Peer(t)
				parts := []syncwire.Sync2Partition{{ID: "oneone/102", Messages: []syncwire.Sync2Message{{SenderID: "102", MsgType: syncwire.Sync2MsgTypeText, GlobalID: "123", Timestamp: 1000, Content: "received"}}}}
				if mode != "missing_chat" {
					parts = append(parts, syncwire.Sync2Partition{ID: "oneone/103", Messages: []syncwire.Sync2Message{{SenderID: "103", MsgType: syncwire.Sync2MsgTypeText, GlobalID: "124", Timestamp: 1001, Content: "also received"}}})
				}
				blob := peer.sealMetadataMsgChunk(t, ik, ek, syncwire.Sync2MessageChunk{Platform: syncwire.Sync2PlatformMobile, Partitions: parts})
				url := "https://files-wpa.chat.zalo.me/fixture/one.bin"
				api.chunks[url] = blob
				desc := TransferChunkDescriptor{SessionID: sid, URL: url, BatchType: "2", TotalChunks: 1, Scopes: []event.SyncV2Scope{{Partition: "oneone/102"}}}
				if mode == "gap" {
					desc.ChunkIndex = 2
				}
				b, _ := json.Marshal(map[string]any{"syncId": sid, "chunks": []TransferChunkDescriptor{desc}})
				return b, nil
			}
			var reason int
			api.onSendWS = func(cmd uint16, p map[string]any) (json.RawMessage, error) {
				if cmd != WSCmdSyncAckDeleteSession {
					t.Fatalf("unexpected command %d", cmd)
				}
				reason = p["data"].(map[string]any)["reason"].(int)
				var cp TransferCheckpoint
				if err := store.ReadTransferCheckpoint(transferStatePrefKey, &cp); err != nil {
					t.Fatal(err)
				}
				if cp.ImportedCommitted != (mode == "ok") || cp.AckSent {
					t.Fatal("bad checkpoint before ACK")
				}
				return json.RawMessage("{}"), nil
			}
			s, err := m.RunPhoneTransfer(t.Context(), PhoneTransferOptions{Mode: ModePhoneTransferV2, SyncV2Partitions: []string{"oneone/102", "oneone/103"}, SkipConfirmWait: true})
			if mode == "ok" {
				if err != nil || reason != SyncDisposeSyncSuccess || !s.ImportedCommitted || !s.AckSent {
					t.Fatalf("verified import: %v reason=%d", err, reason)
				}
			} else {
				if err == nil || reason != SyncDisposeError || s.ImportedCommitted || s.AckSent || s.State == TransferCompleted {
					t.Fatalf("partial acknowledged: %v %s %d", err, s.State, reason)
				}
				if page, e := a.page(t.Context(), "u102", inbox.Message{}); mode != "gap" && (e != nil || len(page) != 1) {
					t.Fatal("already saved rows were lost")
				}
			}
		})
	}
}
func TestV2VerifiedScopesKeepEmptyChatsAndIgnoreHandshake(t *testing.T) {
	c := newSyncV2Coverage([]string{"oneone/101", "oneone/102"})
	c.observe([]event.SyncV2Scope{{Partition: "oneone/102"}}, map[string]int{"oneone/101": 1}, true)
	if c.answered["oneone/102"] || c.cursor["oneone/102"] != syncV2MaxSafeTS {
		t.Fatal("unrelated metadata fulfilled a partition")
	}
	c.observe([]event.SyncV2Scope{{Partition: "oneone/101"}}, map[string]int{"oneone/101": 1}, false)
	if c.missingResponses() != 1 {
		t.Fatal("incomplete scope list marked complete")
	}
	c.observe([]event.SyncV2Scope{{Partition: "oneone/102"}}, nil, false)
	if c.missingResponses() != 0 {
		t.Fatal("explicit empty response ignored")
	}
}

func TestV2SelfPartitionUsesDocumentsWithoutChangingSender(t *testing.T) {
	_, _, _, m, _ := openTestTransferSetup(t, "100")
	chunk := syncwire.Sync2MessageChunk{Partitions: []syncwire.Sync2Partition{{ID: "oneone/100", Messages: []syncwire.Sync2Message{{SenderID: "100", GlobalID: "123", Timestamp: 1200}}}}}
	ids, err := m.resolveSync2GlobalIDs(context.Background(), chunk)
	if err != nil {
		t.Fatal(err)
	}
	rows := Sync2MessageChunkToTransferEntries(chunk, "100", "", ids)
	if len(rows) != 1 || rows[0].ThreadID != "u9990001" || !rows[0].Message.Self || rows[0].Message.UID != "100" {
		t.Fatal("confused owner and My Documents IDs")
	}
}

func TestTransferFailureStepNeverPersistsDetails(t *testing.T) {
	for _, prefix := range []string{"RSA key unwrap failed", "missing encrypted_key for session", "chunk decryption or account/session verification failed", "resolve group partitions failed", "unanswered message partitions"} {
		safe := transferFailureStep(prefix + " (error): private-fixture")
		if safe == "" || strings.Contains(safe, "private-fixture") || safe != transferFailureStep(safe) {
			t.Fatalf("unsafe or unstable label: %q", safe)
		}
	}
}
