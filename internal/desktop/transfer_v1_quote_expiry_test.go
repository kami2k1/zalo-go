package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"strconv"
	"testing"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestV1QuoteExpiryArchive(t *testing.T) {
	for format, name := range []string{"legacy", "binNet"} {
		t.Run(name, func(t *testing.T) {
			var batch []v1Row
			var decoded []json.RawMessage
			for i, ttl := range []any{60000, "60000", -1, "18446744073709551615", nil, 0, "0"} {
				q := map[string]any{"ownerId": "200", "globalMsgId": "700", "ts": "12345",
					"msg": "quote text", "attach": "quote file"}
				if ttl != nil {
					q["ttl"] = ttl
				}
				meta := map[string]any{"quote": q, "mentions": []any{map[string]any{"uid": "300", "pos": 0, "len": 5}}}
				if i == 1 || i == 6 {
					raw, err := json.Marshal(q)
					if err != nil {
						t.Fatal(err)
					}
					meta["quote"] = string(raw)
				}
				body, err := json.Marshal(meta)
				if err != nil {
					t.Fatal(err)
				}
				if format == 1 {
					decoded = append(decoded, body)
					body = []byte{byte(i + 1)}
				}
				batch = append(batch, v1Row{thread: "u200", sender: "200", global: strconv.Itoa(800 + i),
					client: strconv.Itoa(900 + i), at: 15000 + int64(i), kind: model.MsgTypeText, text: "reply", meta: body})
			}
			parse := func(_ context.Context, blobs [][]byte) ([]json.RawMessage, error) {
				if format != 1 || len(blobs) != len(decoded) {
					t.Fatal("unexpected BinNet batch")
				}
				return decoded, nil
			}
			a, err := openArchive(t.TempDir(), "100")
			if err != nil {
				t.Fatal(err)
			}
			defer a.Close()
			store := &archiveTransferStore{a: a}
			err = emitV1Rows(t.Context(), batch, format, a.owner, parse, func(entries []TransferMessageEntry) error {
				_, err := store.ImportTransferBatch(t.Context(), a.owner, entries, nil)
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
			page, err := a.page(t.Context(), "u200", inbox.Message{})
			if err != nil || len(page) != len(batch) {
				t.Fatalf("expected all replies, got %d, err=%v", len(page), err)
			}
			for _, m := range page {
				x := m.Details()
				if m.Text != "reply" || len(x.Mentions) != 1 || x.Mentions[0].UID != "300" {
					t.Errorf("reply or its metadata lost on %s", m.ID)
				}
				switch m.ID {
				case "800", "801", "802", "803":
					raw, err := json.Marshal(m)
					if err != nil || m.Quote != "" || x.Quote != nil || x.QuoteID != "" || x.QuotePreview != nil ||
						bytes.Contains(raw, []byte("quote text")) || bytes.Contains(raw, []byte("quote file")) {
						t.Errorf("temporary quote retained on %s", m.ID)
					}
				case "804", "805", "806":
					if m.Quote != "quote text" || x.Quote == nil || x.Quote.Attach != "quote file" || x.QuoteID != "700" {
						t.Errorf("ordinary quote lost on %s", m.ID)
					}
				default:
					t.Errorf("unexpected message %s in archive", m.ID)
				}
			}
		})
	}
}
