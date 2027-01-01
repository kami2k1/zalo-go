package desktop

import (
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"

	"zalo-go/internal/inbox"
	"zalo-go/internal/syncwire"
)

func TestReadStatusCloudAndDeliveryAreDifferent(t *testing.T) {
	testSocialState(t)
	online = nil
	for _, tc := range []struct {
		code  int
		want  inbox.DeliveryStatus
		label string
	}{{1, inbox.StatusSent, "Đã gửi"}, {2, inbox.StatusDelivered, "Đã nhận"}, {3, inbox.StatusSeen, "Đã xem"}, {4, inbox.StatusSent, "Đã gửi"}} {
		m := inbox.FromModel(model.Message{MsgID: "901", CliMsgID: "890", UIDFrom: "100", Status: tc.code, MsgType: model.MsgTypeText, Content: "fixture", TimestampMS: 10001}, "u201", true)
		page := []inbox.Message{m}
		g := &groupView{page: page}
		d := resolveTimelineDelivery(g, m, 0, page, 0)
		if m.Status != tc.want || !d.show || d.label != tc.label {
			t.Errorf("code %d normalized=%q label=%q, want %q", tc.code, m.Status, d.label, tc.label)
		}
	}
	if m := inbox.FromModel(model.Message{MsgID: "902", UIDFrom: "201", Status: 4, TimestampMS: 10002}, "u201", false); m.Status != inbox.StatusNone {
		t.Errorf("incoming local read acquired delivery state %q", m.Status)
	}
}

func TestReadStatusV1V2ImportCannotProvePeerSeen(t *testing.T) {
	for _, sender := range []model.ID{"100", "201"} {
		self := sender == "100"
		want := inbox.StatusNone
		if self {
			want = inbox.StatusDelivered
		}
		row := v1Row{thread: "u201", sender: sender, global: "902", client: "1902", kind: model.MsgTypeText, text: "fixture", at: 10002}
		old, err := row.entry("100")
		if err != nil || old.Message.Self != self || old.Message.Status != want {
			t.Errorf("V1 self=%t status=%q want=%q failed=%t", self, old.Message.Status, want, err != nil)
		}
		for status := syncwire.Sync2MsgStatusUnspecified; status <= syncwire.Sync2MsgStatusSeen; status++ {
			chunk := syncwire.Sync2MessageChunk{Partitions: []syncwire.Sync2Partition{{ID: "oneone/201", Messages: []syncwire.Sync2Message{
				{SenderID: sender.String(), ClientID: 1902, MsgType: syncwire.Sync2MsgTypeText, MsgStatus: status, GlobalID: "902", Content: "fixture", Timestamp: 10002},
			}}}}
			wire, err := syncwire.UnmarshalSync2MessageChunk(syncwire.MarshalSync2MessageChunk(chunk))
			if err != nil || len(wire.Partitions) != 1 || len(wire.Partitions[0].Messages) != 1 || wire.Partitions[0].Messages[0].MsgStatus != status {
				t.Fatal("lost the mobile wire status")
			}
			e := Sync2MessageChunkToTransferEntries(wire, "100", "800", nil)
			if len(e) != 1 || e[0].Message.Self != self {
				t.Fatal("lost message ownership")
			}
			if e[0].Message.Status != want {
				t.Errorf("V2 self=%t mobile=%d status=%q want=%q", self, status, e[0].Message.Status, want)
			}
		}
	}
}

func TestReadStatusImportedMessageAdvancesOnlyAfterReceipt(t *testing.T) {
	a, store, _, _, _ := openTestTransferSetup(t, "100")
	chunk := syncwire.Sync2MessageChunk{Partitions: []syncwire.Sync2Partition{{ID: "oneone/201", Messages: []syncwire.Sync2Message{
		{SenderID: "100", ClientID: 1902, MsgType: syncwire.Sync2MsgTypeText, MsgStatus: syncwire.Sync2MsgStatusSeen, GlobalID: "902", Timestamp: uint64(time.Now().UnixMilli()), Content: "fixture"},
	}}}}
	entries := Sync2MessageChunkToTransferEntries(chunk, "100", "800", nil)
	if _, err := store.ImportTransferBatch(t.Context(), a.owner, entries, nil); err != nil {
		t.Fatal(err)
	}
	check := func(status inbox.DeliveryStatus) {
		t.Helper()
		if err := a.Flush(); err != nil {
			t.Fatal(err)
		}
		p, err := a.page(t.Context(), "u201", inbox.Message{})
		if err != nil || len(p) != 1 || p[0].Status != status {
			t.Fatalf("archive delivery state does not match %q, count=%d err=%v", status, len(p), err)
		}
	}
	check(inbox.StatusDelivered)
	s := inbox.NewPrivate()
	defer s.Close()
	s.SetSink(a)
	s.Describe("u201", "Peer", 2)
	s.MarkStatus("u201", "902", inbox.StatusSeen)
	check(inbox.StatusSeen)
	if _, err := store.ImportTransferBatch(t.Context(), a.owner, entries, nil); err != nil {
		t.Fatal(err)
	}
	check(inbox.StatusSeen)
}
