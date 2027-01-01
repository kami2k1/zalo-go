package desktop

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestLateReceiptDoesNotReadLaterOutgoingText(t *testing.T) {
	testSocialState(t)
	s := inbox.NewPrivate()
	defer s.Close()
	raw := json.RawMessage(`{"groupMsgs":[
		{"idTo":"51","msgId":"500","globalMsgId":"9500","cliMsgId":"10001","uidFrom":"0","ts":1000,"content":"A"},
		{"idTo":"51","msgId":"501","globalMsgId":"9501","cliMsgId":"10002","uidFrom":"0","ts":2000,"content":"B"}
	],"groupSeens":[
		{"groupId":"51","msgId":"500","receiveAt":3000,"seenUids":["12"]},
		{"groupId":"51","msgId":"501","receiveAt":3001,"seenUids":["100"]}
	]}`)
	applyPreviewsWithCloud(raw, "100", "999", s)
	page, _, err := s.Page(0, -1, 10)
	if err != nil || len(page) != 2 || page[0].Status != inbox.StatusSent || page[1].Status != inbox.StatusSeen {
		t.Fatalf("receipt for A must not mark B seen: %+v err=%v", page, err)
	}
	n := &network{}
	n.recordThreadStatusWatermark("51", "500", 3000, readByPeer, []model.ID{"12"})
	if n.threadReceiptStatus("51", page[0]) != inbox.StatusNone || len(n.threadWatermarkSeenPeers("51", page[0])) != 0 || n.threadReceiptStatus("51", page[1]) != inbox.StatusSeen {
		t.Fatal("a late timestamp overrode an explicit message ID")
	}
	n.recordThreadStatusWatermark("51", "", 2001, readByPeer, []model.ID{"13"})
	if !slices.Equal(n.threadWatermarkSeenPeers("51", page[0]), []model.ID{"13"}) {
		t.Fatal("timestamp-only fallback lost or applied to another member")
	}
}

func TestReceiptIdentitySpacesStaySeparate(t *testing.T) {
	for _, tc := range []struct{ name, receipt string }{
		{"client-only", `{"groupId":"51","cliMsgId":"90001","ts":9999,"seenUids":[12]}`},
		{"cloud-only", `{"groupId":"51","globalMsgId":"19001","ts":9999,"seenUids":[12]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := inbox.NewPrivate()
			defer s.Close()
			raw := json.RawMessage(`{"groupMsgs":[
				{"idTo":"51","msgId":"500","globalMsgId":"19001","cliMsgId":"90001","uidFrom":"0","ts":1000,"content":"A"},
				{"idTo":"51","msgId":"501","globalMsgId":"19002","cliMsgId":"90002","uidFrom":"0","ts":2000,"content":"B"},
				{"idTo":"51","msgId":"90001","globalMsgId":"19003","cliMsgId":"19001","uidFrom":"0","ts":3000,"content":"C"}
			],"groupSeens":[` + tc.receipt + `]}`)
			applyPreviewsWithCloud(raw, "100", "999", s)
			page, _, err := s.Page(0, -1, 10)
			if err != nil || len(page) != 3 || page[2].Status != inbox.StatusSeen || page[1].Status != inbox.StatusSent || page[0].Status != inbox.StatusSent {
				t.Fatalf("unrelated text inherited an exact receipt: %+v err=%v", page, err)
			}
		})
	}
}

func TestExplicitReceiptIDDisablesTimestampFallback(t *testing.T) {
	n := &network{receiptMarks: map[model.ID]threadReceiptWatermark{
		"51": {
			seenMaxID: "500",
			seenMaxTS: 9999,
			seenPeers: map[model.ID]peerReadCursor{"12": {mid: "500", ts: 9999}},
		},
	}}
	if got := n.threadReceiptStatus("51", inbox.Message{ID: "501", At: 2000, Self: true}); got != inbox.StatusNone {
		t.Fatalf("explicit ID watermark incorrectly used timestamp fallback: %v", got)
	}
	if got := n.threadReceiptStatus("51", inbox.Message{ID: "500", At: 1000, Self: true}); got != inbox.StatusSeen {
		t.Fatalf("explicit ID watermark did not cover its message: %v", got)
	}
	if got := n.threadWatermarkSeenPeers("51", inbox.Message{ID: "501", At: 2000, Self: true}); len(got) != 0 {
		t.Fatalf("peer receipt incorrectly crossed explicit ID boundary: %v", got)
	}
}

func TestHydrationPreservesEachReadersOwnCursor(t *testing.T) {
	raw := json.RawMessage(`{"statusInfos":[{"tId":"g51","ids":[
		{"id":12,"seen":"500","deliver":"503"},{"id":13,"seen":"502","deliver":"502"},
		{"id":100,"seen":"999"},{"id":12,"seen":"499"}]},
		{"tId":"g52","ids":[{"id":12,"seen":"998"}]}]}`)
	deliv, seen, peers := extractStatusWatermarks(raw, "51", nil, "100")
	if deliv != "503" || seen != "502" || len(peers) != 2 || peers["12"] != "500" || peers["13"] != "502" {
		t.Fatalf("wrong status summary %q %q %+v", deliv, seen, peers)
	}
	n := &network{}
	for peer, mid := range peers {
		n.recordThreadStatusWatermark("51", model.ID(mid), 0, readByPeer, []model.ID{peer})
	}
	for _, tc := range []struct {
		mid  string
		want []model.ID
	}{
		{"500", []model.ID{"12", "13"}}, {"501", []model.ID{"13"}}, {"503", nil},
	} {
		if got := n.threadWatermarkSeenPeers("51", inbox.Message{ID: tc.mid, Self: true}); !slices.Equal(got, tc.want) {
			t.Fatalf("readers of %s = %v want %v", tc.mid, got, tc.want)
		}
	}
}
