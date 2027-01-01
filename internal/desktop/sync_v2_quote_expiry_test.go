package desktop

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"zalo-go/internal/inbox"
	"zalo-go/internal/syncwire"
)

func TestSyncV2QuoteExpiryArchive(t *testing.T) {
	now := time.Now().UnixMilli()
	const (
		privateText = "temporary-quote-text"
		privateFile = "temporary-quote-file"
	)
	// A reply and the quoted message have independent lifetimes.
	quote := func(ttl *uint64) *syncwire.Sync2Quote {
		return &syncwire.Sync2Quote{OwnerID: "300", GlobalMsgID: "850", CliMsgID: 888, TS: now - 1000,
			Msg: privateText, Attach: privateFile, TTL: ttl}
	}
	var messages []syncwire.Sync2Message
	for i, ttl := range []*uint64{u64Ptr(1), u64Ptr(86400000), u64Ptr(^uint64(0)), nil, u64Ptr(0), nil} {
		q := quote(ttl)
		if ttl == nil || *ttl == 0 {
			q.Msg, q.Attach = "ordinary quote", "ordinary attachment"
		}
		meta := &syncwire.Sync2MetaData{Quote: q, Mentions: []syncwire.Sync2Mention{{UID: "300", Pos: 0, Len: 5}}}
		if i == 5 {
			meta.TTL = u64Ptr(86400000)
		}
		messages = append(messages, syncwire.Sync2Message{SenderID: "200", GlobalID: strconv.Itoa(1000 + i),
			Timestamp: uint64(now + int64(i)), MsgType: syncwire.Sync2MsgTypeText, Content: "reply", Meta: meta})
	}
	wire := syncwire.MarshalSync2MessageChunk(syncwire.Sync2MessageChunk{Platform: syncwire.Sync2PlatformMobile,
		Partitions: []syncwire.Sync2Partition{{ID: "oneone/200", Messages: messages}}})
	chunk, err := syncwire.UnmarshalSync2MessageChunk(wire)
	if err != nil {
		t.Fatal(err)
	}
	entries := Sync2MessageChunkToTransferEntries(chunk, "100", "", nil)
	if len(entries) != len(messages) {
		t.Fatalf("converted %d of %d messages", len(entries), len(messages))
	}
	root := t.TempDir()
	open := func() *archive {
		a, err := openArchive(root, "100")
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	a := open()
	store := &archiveTransferStore{a: a}
	report, err := store.ImportTransferBatch(t.Context(), "100", entries, nil)
	closeErr := a.Close()
	if err != nil || closeErr != nil || report.Imported != 5 || report.SkippedTTL != 1 {
		t.Fatalf("unexpected import result %+v, err=%v close=%v", report, err, closeErr)
	}
	a = open()
	defer a.Close()
	page, err := a.page(t.Context(), "u200", inbox.Message{})
	if err != nil || len(page) != 5 {
		t.Fatalf("reopened archive returned %d messages, err=%v", len(page), err)
	}
	for _, m := range page {
		extra := m.Details()
		if m.Text != "reply" || len(extra.Mentions) != 1 || extra.Mentions[0].UID != "300" {
			t.Errorf("reply or its own metadata lost on %s", m.ID)
		}
		switch m.ID {
		case "1000", "1001", "1002":
			if m.Quote != "" || extra.Quote != nil || extra.QuoteID != "" || extra.QuotePreview != nil {
				t.Errorf("archive retained a temporary quote on %s", m.ID)
			}
		case "1003", "1004":
			if m.Quote != "ordinary quote" || extra.QuoteID != "850" || extra.Quote == nil ||
				extra.Quote.Msg != m.Quote || extra.Quote.Attach != "ordinary attachment" {
				t.Errorf("ordinary quote lost on %s", m.ID)
			}
		default:
			t.Errorf("unexpected message %s in archive", m.ID)
		}
	}
	backup, err := (&archiveTransferStore{a: a}).ExportArchiveEntries(t.Context(), "100")
	if err != nil || len(backup) != len(page) {
		t.Fatalf("backup returned %d messages, err=%v", len(backup), err)
	}
	raw, err := json.Marshal(backup)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), privateText) || strings.Contains(string(raw), privateFile) {
		t.Error("temporary quote content leaked into backup")
	}
}
