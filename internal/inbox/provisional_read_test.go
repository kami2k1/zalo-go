package inbox

import (
	"testing"

	"github.com/kami2k1/zalo-api/model"
)

func TestReadBehindProvisionalPreviewKeepsLaterMessagesUnread(t *testing.T) {
	for _, via := range []string{"visible", "menu", "confirmed", "select"} {
		for _, head := range []string{"99999999999", "99999999999_000"} {
			t.Run(via+"/"+head, func(t *testing.T) {
				s := NewPrivate()
				defer s.Close()
				incoming := message("51", "500", "incoming", 100)
				incoming.GlobalMsgID = "9500"
				s.Add(incoming)
				s.RestorePreview("51", "Group", false, Message{ID: head, ClientID: "99999999999", GlobalID: head, At: 110, Text: "phone import", Self: true})
				rows, _, _ := s.Snapshot(nil, nil)
				if len(rows) != 1 || rows[0].LastID != head || rows[0].Unread != 1 || len(rows[0].UnreadReceipts) != 1 {
					t.Fatal("bad provisional preview fixture")
				}
				switch via {
				case "visible":
					if got := s.ReadDisplayed(0, rows[0]); got.ID != "51" {
						t.Fatal("visible unread not cleared")
					}
				case "menu":
					s.Mark(0, false)
				case "confirmed":
					s.ConfirmMark("51", false, rows[0].Received)
				case "select":
					s.Select(0)
					s.Select(-1)
				}
				if s.Stats().Unread != 0 {
					t.Fatal("previously displayed unread remained")
				}
				if got := s.clearedMsgID["51"]; got != "500" {
					t.Errorf("clear=%q, want original ID of the verified incoming receipt", got)
				}
				s.Add(message("51", "501", "later", 120))
				rows, _, _ = s.Snapshot(nil, nil)
				if s.Stats().Unread != 1 || len(rows[0].UnreadReceipts) != 1 || rows[0].UnreadReceipts[0].Global != "501" {
					t.Fatal("new arrival was hidden behind a synthetic read cursor")
				}
			})
		}
	}
}

func TestProvisionalPreviewClearUsesOnlyConfirmedReceipts(t *testing.T) {
	for _, tc := range []struct{ name, head, client, global, want string }{
		{"legacy", "999", "999", "999", "499"},
		{"indexed", "999_005", "111", "999_005", "499"},
		{"authoritative", "500", "500", "9500", "500"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := NewPrivate()
			defer s.Close()
			s.RestorePreview("51", "Group", false, Message{ID: tc.head, ClientID: tc.client, GlobalID: tc.global, At: 99, Text: "preview", Self: true})
			s.ClearUnreadUpTo("51", "499")
			s.RestoreUnread("51", tc.global, 1, UnreadReceipt{ReceiptInfo: ReceiptInfo{Global: model.ID(tc.head), Client: tc.client}, Cursor: tc.global})
			s.Mark(0, false)
			if got := s.clearedMsgID["51"]; got != tc.want {
				t.Fatalf("read cursor=%q want %q", got, tc.want)
			}
		})
	}
}
