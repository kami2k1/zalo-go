package desktop

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/kami2k1/zalo-api/model"

	"zalo-go/internal/syncwire"
)

func TestV2PartitionRemovesExactlyOneNamespace(t *testing.T) {
	for _, tc := range []struct {
		part, raw string
		group     bool
	}{
		{"group/g123", "g123", true},
		{"oneone/u123", "u123", false},
		{"group/gg123", "gg123", true},
		{"oneone/g123", "g123", false},
		{"group/u123", "u123", true},
		{"group/123", "123", true},
		{"oneone/123", "123", false},
		{"g123", "123", true},
		{"u123", "123", false},
		{"123", "123", false},
		{"gopaque", "opaque", true},
		{"uopaque", "opaque", false},
	} {
		raw, group := ParseSync2PartitionID(tc.part)
		if raw != tc.raw || group != tc.group {
			t.Errorf("parse %q = (%q, %t), want (%q, %t)", tc.part, raw, group, tc.raw, tc.group)
		}
	}
}

func TestV2TypedOpaqueGroupsAndDocumentsRemainDistinct(t *testing.T) {
	convs := []syncwire.Sync2Conversation{
		{ConvID: "g123", ConvType: syncwire.Sync2ConvTypeGroup},
		{ConvID: "123", ConvType: syncwire.Sync2ConvTypeGroup},
		{ConvID: "u123", ConvType: syncwire.Sync2ConvTypeOneOne},
		{ConvID: "123", ConvType: syncwire.Sync2ConvTypeOneOne},
	}
	want := []string{"group/g123", "group/123", "oneone/u123", "oneone/123"}
	var chunk syncwire.Sync2MessageChunk
	for i, conversation := range convs {
		key := conversation.PartitionKey()
		conversation.ConvID = key
		if key != want[i] || conversation.PartitionKey() != key {
			t.Fatalf("partition %d = %q, want %q", i, key, want[i])
		}
		chunk.Partitions = append(chunk.Partitions, syncwire.Sync2Partition{ID: key, Messages: []syncwire.Sync2Message{
			{GlobalID: "901", SenderID: "0", MsgType: syncwire.Sync2MsgTypeText, Timestamp: 1001, Content: "fixture"},
		}})
	}
	users, groups := CollectSync2GlobalIDs(chunk)
	if !slices.Equal(users, []string{"u123", "123"}) || !slices.Equal(groups, []string{"g123", "123"}) {
		t.Fatalf("lookup keys merged: users=%v groups=%v", users, groups)
	}
	ids := map[string]model.ID{"group/g123": "333", "group/123": "444", "u123": "100", "oneone/u123": "888", "123": "555"}
	filtered, missing := filterV2MessageGroups(chunk, ids, true)
	entries := Sync2MessageChunkToTransferEntries(filtered, "100", "", ids)
	if missing != 0 || len(entries) != len(convs) {
		t.Fatalf("missing=%d converted=%d", missing, len(entries))
	}
	for i, id := range []model.ID{"333", "444", "u888", "u555"} {
		if entries[i].ThreadID != id || entries[i].Message.ThreadID != id.String() {
			t.Errorf("destination %d = %q, want %q", i, entries[i].ThreadID, id)
		}
	}
}

func TestV2PhoneResultKeepsRecallsAcrossRestartAndProtocolSwitch(t *testing.T) {
	var current PhoneTransferManager
	for i, mode := range []TransferMode{ModePhoneTransferV2, ModePhoneTransferV1} {
		current.rememberPhoneResultLocked(TransferCheckpoint{Mode: mode, State: TransferCompleted, UpdatedAtMS: int64(i + 1),
			ImportedCommitted: true, AckSent: true, RecallsApplied: 5 + i, DeduplicatedMsgs: 2 + i})
	}
	data, err := json.Marshal(TransferCheckpoint{PhoneResults: current.phoneResults})
	if err != nil {
		t.Fatal(err)
	}
	var cp TransferCheckpoint
	if err := json.Unmarshal(data, &cp); err != nil {
		t.Fatal(err)
	}
	var restarted PhoneTransferManager
	restarted.loadPhoneResultsLocked(cp)
	for i, mode := range []TransferMode{ModePhoneTransferV2, ModePhoneTransferV1} {
		record := restarted.phoneResults[phoneResultSlot(mode)]
		if record == nil {
			t.Fatalf("missing result for %v", mode)
		}
		got := record.saved().snapshot
		if got.RecallsApplied != 5+i || got.DeduplicatedMsgs != 2+i {
			t.Errorf("result %v recalled=%d duplicates=%d", mode, got.RecallsApplied, got.DeduplicatedMsgs)
		}
	}
}
