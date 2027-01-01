package desktop

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func documentGuardPair() (inbox.Message, inbox.Message) {
	local := inbox.Message{
		ID: "12345", ClientID: "12345", GlobalID: "12345",
		UID: "100", Self: true, ThreadID: "u999", At: 1700000000000, Text: "Ghi chú",
	}
	server := local
	server.ID, server.GlobalID = "9001", "7001"
	server.At += 300
	return local, server
}

func TestMyDocumentsGuardSameLabelIsNotIdentity(t *testing.T) {
	for name, change := range map[string]func(*inbox.Message, *inbox.Message){
		"legacy photos":   func(a, b *inbox.Message) { a.Text, b.Text = "[Hình ảnh]", "[Hình ảnh]" },
		"legacy stickers": func(a, b *inbox.Message) { a.Text, b.Text = "[Sticker]", "[Sticker]" },
		"different pictures": func(a, b *inbox.Message) {
			a.Text, b.Text = "[Hình ảnh]", "[Hình ảnh]"
			a.Extra = inbox.Extra{Type: model.MsgTypePhoto, URL: "https://photo.zadn.vn/a"}.Encode()
			b.Extra = inbox.Extra{Type: model.MsgTypePhoto, URL: "https://photo.zadn.vn/b"}.Encode()
		},
		"different stickers": func(a, b *inbox.Message) {
			a.Text, b.Text = "[Sticker]", "[Sticker]"
			a.Extra = inbox.Extra{Type: model.MsgTypeSticker, Payload: json.RawMessage(`{"stickerId":91}`)}.Encode()
			b.Extra = inbox.Extra{Type: model.MsgTypeSticker, Payload: json.RawMessage(`{"stickerId":93}`)}.Encode()
		},
		"different quotes": func(a, b *inbox.Message) {
			a.Extra = inbox.Extra{QuoteID: "71"}.Encode()
			b.Extra = inbox.Extra{QuoteID: "72"}.Encode()
		},
		"different quote owners": func(a, b *inbox.Message) {
			a.Extra = inbox.Extra{QuoteID: "71", Quote: &model.QuoteData{GlobalMsgID: "71", OwnerID: "101"}}.Encode()
			b.Extra = inbox.Extra{QuoteID: "71", Quote: &model.QuoteData{GlobalMsgID: "71", OwnerID: "102"}}.Encode()
		},
		"missing text quote":  func(a, b *inbox.Message) { a.Quote = "Câu hỏi" },
		"unreadable extra":    func(a, b *inbox.Message) { a.Extra = "{" },
		"lost payload":        func(a, b *inbox.Message) { a.Extra = inbox.Extra{PayloadOmitted: true}.Encode() },
		"real global":         func(a, b *inbox.Message) { a.GlobalID = "7002" },
		"invalid global":      func(a, b *inbox.Message) { b.GlobalID = "0" },
		"expired":             func(a, b *inbox.Message) { a.Expired = true },
		"image metadata only": func(a, b *inbox.Message) { a.Thumb = "https://photo.zadn.vn/a" },
		"pinned note":         func(a, b *inbox.Message) { a.Pinned = true },
		"local topic":         func(a, b *inbox.Message) { a.TopicID = "790" },
		"local reaction":      func(a, b *inbox.Message) { a.Reaction = "heart" },
	} {
		t.Run(name, func(t *testing.T) {
			old, server := documentGuardPair()
			change(&old, &server)
			if sameDocumentFallback(old, server, "u999", "100") {
				t.Fatal("ambiguous fallback accepted for deletion")
			}
		})
	}
}

func TestMyDocumentsGuardBoundedWindowAndRollback(t *testing.T) {
	const id model.ID = "u999"
	for _, tc := range []struct {
		name          string
		count         int
		badCheckpoint bool
	}{
		{"dense window", 65, false},
		{"failed checkpoint", 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			local, official := documentGuardPair()
			a, err := openArchive(t.TempDir(), "100")
			if err != nil {
				t.Fatal(err)
			}
			defer a.Close()
			a.SetCloudThread(id)
			a.Put(id, local)
			for i := range tc.count {
				m := local
				m.At -= int64(i + 1)
				m.ID = fmt.Sprint(80000 + i)
				m.ClientID, m.GlobalID = m.ID, m.ID
				a.Put(id, m)
			}
			if err := a.Flush(); err != nil {
				t.Fatal(err)
			}
			cp := cloudCheckpoint{id: "999", direct: true}
			if tc.badCheckpoint {
				cp.id = ""
			}
			batch := cloudBatch{messages: []inbox.Message{official}}
			if err := a.flushPage(batch.records(id), &cp); (err != nil) != tc.badCheckpoint {
				t.Fatalf("unexpected checkpoint outcome %v", err)
			}
			page, err := a.page(t.Context(), id, inbox.Message{})
			if err != nil {
				t.Fatal(err)
			}
			var localFound, officialFound bool
			for _, m := range page {
				localFound = localFound || m.ID == local.ID
				officialFound = officialFound || m.ID == official.ID
			}
			if !localFound || officialFound == tc.badCheckpoint {
				t.Fatalf("wrong committed rows: fallback=%v authoritative=%v", localFound, officialFound)
			}
		})
	}
}

func TestMyDocumentsGuardUniqueAuthoritativeCopy(t *testing.T) {
	const id model.ID = "u999"
	local, official := documentGuardPair()
	other := official
	other.ID, other.GlobalID = "9002", "7002"
	inconsistent := official
	inconsistent.Text = "Khác"
	globalMismatch := official
	globalMismatch.GlobalID = "8001"
	different := other
	different.ClientID = "65432"
	for _, tc := range []struct {
		name           string
		archived, page []inbox.Message
		want           []string
	}{
		{"ordinary text", nil, []inbox.Message{official}, []string{"9001"}},
		{"same official twice", nil, []inbox.Message{official, official}, []string{"9001"}},
		{"two official IDs", nil, []inbox.Message{official, other}, []string{"12345", "9001", "9002"}},
		{"two official IDs reversed", nil, []inbox.Message{other, official}, []string{"12345", "9001", "9002"}},
		{"previous page", []inbox.Message{other}, []inbox.Message{official}, []string{"12345", "9001", "9002"}},
		{"unrelated nearby", []inbox.Message{different}, []inbox.Message{official}, []string{"9001", "9002"}},
		{"stale server body", []inbox.Message{official}, []inbox.Message{inconsistent}, []string{"12345", "9001"}},
		{"stale server global", []inbox.Message{official}, []inbox.Message{globalMismatch}, []string{"12345", "9001"}},
		{"same ID inconsistent global", nil, []inbox.Message{official, globalMismatch}, []string{"12345", "9001"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, err := openArchive(t.TempDir(), "100")
			if err != nil {
				t.Fatal(err)
			}
			defer a.Close()
			a.SetCloudThread(id)
			a.Put(id, local)
			for _, m := range tc.archived {
				a.Put(id, m)
			}
			if err := a.Flush(); err != nil {
				t.Fatal(err)
			}
			batch := cloudBatch{messages: tc.page}
			cp := cloudCheckpoint{id: "999", direct: true}
			for pass := 0; pass < 2; pass++ {
				if err := a.flushPage(batch.records(id), &cp); err != nil {
					t.Fatal(err)
				}
				page, err := a.page(t.Context(), id, inbox.Message{})
				if err != nil {
					t.Fatal(err)
				}
				var got []string
				for _, m := range page {
					got = append(got, m.ID)
				}
				slices.Sort(got)
				if !slices.Equal(got, tc.want) {
					t.Fatalf("pass %d got %v want %v", pass, got, tc.want)
				}
			}
		})
	}
}
