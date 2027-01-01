package syncwire

import (
	"bytes"
	"reflect"
	"testing"
)

func TestV1ContainerHeaders(t *testing.T) {
	for header, want := range map[string]SyncV1ContainerKind{"SQLite format 3\x00": SyncV1ContainerSQLite, "?ZDB4": SyncV1ContainerZDB4, "$zdb": SyncV1ContainerZDB4, "  {}": SyncV1ContainerJSON, "": SyncV1ContainerUnknown} {
		if got := DetectSyncV1Container([]byte(header)); got != want {
			t.Fatalf("%q: %v", header, got)
		}
	}
}

func TestSync2WireCarriesMessageIdentity(t *testing.T) {
	c := Sync2Conversation{ConvID: "g21", ConvType: Sync2ConvTypeGroup}
	m := Sync2Message{SenderID: "u71", ClientID: 738, GlobalID: "9007199254741111", Content: "xin chào", Timestamp: 1700000000000, MsgStatus: Sync2MsgStatusSent}
	in := Sync2MessageChunk{Platform: Sync2PlatformMobile, Partitions: []Sync2Partition{{ID: c.PartitionKey(), Messages: []Sync2Message{m}}}}
	encoded := MarshalSync2MessageChunk(in)
	if !IsSync2MessageChunkWire(encoded) || in.Partitions[0].ID != "group/g21" {
		t.Fatal("wrong partition or message type")
	}
	data, err := CompressSyncV2Zstd(encoded)
	if err != nil || !HasZstdMagic(data) {
		t.Fatal("compression failed", err)
	}
	blob := PackSyncV2Frames(data, data)
	parts, err := SplitSyncV2Frames(blob)
	if err != nil || len(parts) != 2 || !bytes.Equal(parts[0], parts[1]) {
		t.Fatal("frame split", err)
	}
	if _, err := SplitSyncV2Frames(blob[:len(blob)-1]); err == nil {
		t.Fatal("truncated batch accepted")
	}
	if _, err := DecompressSyncV2Zstd(data, len(encoded)-1); err == nil {
		t.Fatal("missing size limit")
	}
	decoded, err := DecompressSyncV2Zstd(parts[1], 0)
	if err != nil {
		t.Fatal(err)
	}
	got, err := UnmarshalSync2MessageChunk(decoded)
	if err != nil || !reflect.DeepEqual(got, in) {
		t.Fatalf("identity changed: %+v %v", got, err)
	}
}
