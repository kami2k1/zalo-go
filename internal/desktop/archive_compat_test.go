package desktop

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"testing"

	"zalo-go/internal/inbox"
)

func TestArchiveLegacyMessage(t *testing.T) {
	a, err := openArchive(t.TempDir(), "test-owner")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	// The previous format encoded empty fields and authenticated two
	// independently computed tags, with a 12-byte conversation prefix.
	oldTag := func(s string, n int) []byte {
		h := hmac.New(sha256.New, a.index[:])
		h.Write([]byte(s))
		return h.Sum(nil)[:n:n]
	}
	thread, mid := oldTag("5", 12), oldTag("71", 16)
	old := []byte(`{"ID":"71","Sender":"Mai","UID":"33","ClientID":"","Text":"Hẹn gặp nhé 🇻🇳","At":30,"Self":false,"Plain":true,"Transient":false,"Recalled":false,"Image":0,"Quote":"","Reaction":"","Thumb":"","Pinned":false,"TopicID":""}`)
	enc := a.aead.Seal(nil, nil, old, append(thread, mid...))
	if _, err = a.db.Exec("INSERT INTO history(thread,mid,ts,hidden,body) VALUES(?,?,30,0,?)", thread, mid, enc); err != nil {
		t.Fatal(err)
	}
	a.Put("5", inbox.Message{ID: "71", Text: "Không ghi đè", At: 31})
	a.Put("5", inbox.Message{ID: "72", Text: "Mới", At: 32, Self: true, Plain: true, Quote: "Trả lời", Reaction: "❤️"})
	a.drain()
	page, err := a.page(t.Context(), "5", inbox.Message{})
	if err != nil || len(page) != 2 || page[1].Text != "Hẹn gặp nhé 🇻🇳" || page[0].Quote != "Trả lời" || page[0].Reaction != "❤️" {
		t.Fatal("old and new messages did not coexist", err)
	}
	mid = oldTag("72", 16)
	if err = a.db.QueryRow("SELECT body FROM history WHERE thread=? AND mid=?", thread, mid).Scan(&enc); err != nil {
		t.Fatal(err)
	}
	raw, err := a.aead.Open(nil, nil, enc, append(thread, mid...))
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields["Thumb"] != nil || fields["Text"] == nil {
		t.Fatal("unexpected record format")
	}
}
