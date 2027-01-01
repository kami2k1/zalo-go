package desktop

import (
	"slices"
	"testing"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestProvisionalIDCannotBecomeServerReadOrSyncCursor(t *testing.T) {
	for _, byTime := range []bool{false, true} {
		s := inbox.NewPrivate()
		s.DescribeFriend("55", "Peer", "")
		n := &network{}
		mid := model.ID("901")
		if byTime {
			mid = ""
		}
		n.recordThreadStatusWatermark("u55", mid, 5000, readByPeer, []model.ID{"55"})
		s.MarkStatusUpTo("u55", mid, 5000, inbox.StatusSeen)
		rows := []inbox.Message{
			{ID: "111", ClientID: "111", GlobalID: "111", At: 1000, Self: true, Status: inbox.StatusDelivered},
			{ID: "900_000", ClientID: "112", GlobalID: "900_000", At: 1500, Self: true, Status: inbox.StatusDelivered},
			{ID: "900", ClientID: "113", GlobalID: "900", At: 2000, Self: true, Status: inbox.StatusDelivered},
		}
		s.ApplyChanges(0, rows)
		for i, m := range rows[:2] {
			if m.Status != inbox.StatusDelivered || n.threadReceiptStatus("u55", m) != inbox.StatusNone || len(n.threadWatermarkSeenPeers("u55", m)) != 0 {
				t.Errorf("byTime=%t, temporary item %d picked up server read", byTime, i)
			}
		}
		if rows[2].Status != inbox.StatusSeen || n.threadReceiptStatus("u55", rows[2]) != inbox.StatusSeen {
			t.Fatal("server copy did not receive a genuine read")
		}
		if got := collectLocalGlobalMsgIDs(rows); !slices.Equal(got, []string{"900"}) {
			t.Errorf("local identity leaked into cloud request, %d IDs", len(got))
		}
		s.Close()
	}
}

func TestProvisionalIDNeverSentAsLastMessage(t *testing.T) {
	for _, value := range []struct{ mid, client string }{{"888", "888"}, {"888_000", "889"}} {
		s := inbox.NewPrivate()
		v := unreadFixture("51", 888)
		v.MsgID = model.ID(value.mid)
		v.CliMsgID = value.client
		v.GlobalMsgID = v.MsgID
		s.Add(v)
		got := preloadLastMsgCursors(t.Context(), s, nil)
		s.Close()
		if len(got.wire) != 0 || len(got.local) != 0 {
			t.Errorf("temporary row was used to paginate previews")
		}
	}
}
