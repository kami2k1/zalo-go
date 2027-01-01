package desktop

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func continuityPhotos(t *testing.T) (inbox.Message, inbox.Message) {
	t.Helper()
	full, _ := libraryPhotoPair(t)
	thin := full
	thin.Thumb = "https://photo.zadn.vn/current-thumb"
	thin.Text = "Current"
	thin.Extra = inbox.Extra{Version: 1, Type: model.MsgTypePhoto, QuoteID: "37",
		URL:     "https://photo.zadn.vn/current",
		Payload: json.RawMessage(`{"href":"https://photo.zadn.vn/current","thumb":"https://photo.zadn.vn/current-thumb","description":"Current","groupLayoutId":"album42","idInGroup":2}`),
	}.Encode()
	return thin, full
}

func TestPhotoContinuityHistoryAndGallery(t *testing.T) {
	thin, full := continuityPhotos(t)
	for name, merge := range map[string]func([]inbox.Message, []inbox.Message) []inbox.Message{
		"history": mergeHistory,
		"gallery": func(page, old []inbox.Message) []inbox.Message { return mergeLibraryItems(append(page, old...), nil) },
	} {
		t.Run(name, func(t *testing.T) {
			got := merge([]inbox.Message{thin}, []inbox.Message{full})
			if len(got) != 1 || got[0].Card().HDURL != full.Card().HDURL || got[0].Card().URL != thin.Card().URL ||
				got[0].Card().Thumbnail != thin.Thumb || got[0].Card().Caption != "Current" || got[0].Details().QuoteID != "37" {
				t.Fatalf("lost HD or replaced current attachment: %+v", got)
			}
			if again := merge(got, []inbox.Message{full}); len(again) != 1 || again[0] != got[0] {
				t.Fatal("repeated sync rewrote a complete photo")
			}
			thumb := thin
			thumb.Extra = inbox.Extra{Version: 1, Type: model.MsgTypePhoto, Payload: json.RawMessage(`{"thumb":"https://photo.zadn.vn/current-thumb"}`)}.Encode()
			got = merge([]inbox.Message{thumb}, []inbox.Message{full})
			if len(got) != 1 || got[0].Card().HDURL != full.Card().HDURL || got[0].Card().URL != full.Card().URL || got[0].Thumb != thumb.Thumb {
				t.Fatalf("only thumbnail survived sync: %+v", got)
			}
		})
	}
}

func TestPhotoContinuityArchiveAndPanel(t *testing.T) {
	thin, full := continuityPhotos(t)
	for _, archivedHD := range []bool{true, false} {
		t.Run(map[bool]string{true: "archiveHD", false: "visibleHD"}[archivedHD], func(t *testing.T) {
			disk, live := thin, full
			if archivedHD {
				disk, live = full, thin
			}
			a, err := openArchive(t.TempDir(), "900")
			if err != nil {
				t.Fatal(err)
			}
			defer a.Close()
			a.Put("88", disk)
			if err := a.Flush(); err != nil {
				t.Fatal(err)
			}
			visible := []inbox.Message{live}
			preview, _, _ := loadThreadMediaPreviews(t.Context(), nil, a, "88", false, visible)
			page, _, _, _ := loadMediaStorePage(t.Context(), nil, a, "88", false, libraryTabMedia, inbox.Message{}, "", visible)
			for what, rows := range map[string][]inbox.Message{"preview": preview, "page": page} {
				if len(rows) != 1 || rows[0].Card().HDURL != full.Card().HDURL {
					t.Errorf("%s lost HD: %+v", what, rows)
				}
			}
			if visible[0] != live {
				t.Fatal("mutated live source")
			}
		})
	}
}

func TestPhotoContinuityWrappedPayload(t *testing.T) {
	thin, full := continuityPhotos(t)
	x := thin.Details()
	x.Payload, _ = json.Marshal(string(x.Payload))
	thin.Extra = x.Encode()
	if thin.Card().Caption != "Current" || thin.Card().AlbumIndex != 2 {
		t.Fatal("fixture must use a supported attachment shape")
	}
	got := mergeLibraryItems([]inbox.Message{thin}, []inbox.Message{full})
	if len(got) != 1 || got[0].Card().HDURL != full.Card().HDURL || got[0].Card().Caption != "Current" || got[0].Card().AlbumIndex != 2 {
		t.Fatalf("failed to refresh string-encoded attachment: %+v", got)
	}
}

func TestPhotoContinuityRepeatedSourceAndHDOnly(t *testing.T) {
	thin, full := continuityPhotos(t)
	for _, tc := range []struct{ name, current, payload, normal, hd string }{
		{"source_as_original", "https://photo.zadn.vn/current", `{"href":"https://photo.zadn.vn/current","oriUrl":"https://photo.zadn.vn/current"}`, thin.Card().URL, full.Card().HDURL},
		{"hd_only", "https://photo.zadn.vn/fresh-hd", `{"hd":"https://photo.zadn.vn/fresh-hd"}`, full.Card().URL, "https://photo.zadn.vn/fresh-hd"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := thin
			m.Extra = inbox.Extra{Version: 1, Type: model.MsgTypePhoto, URL: tc.current, Payload: json.RawMessage(tc.payload)}.Encode()
			got := mergeHistory([]inbox.Message{m}, []inbox.Message{full})
			if len(got) != 1 || got[0].Card().URL != tc.normal || got[0].Card().HDURL != tc.hd {
				t.Fatalf("expected distinct normal + HD, got %+v", got)
			}
		})
	}
}

func TestPhotoContinuityPanelHonorsLiveRemoval(t *testing.T) {
	thin, full := continuityPhotos(t)
	a, err := openArchive(t.TempDir(), "900")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	a.Put("88", full)
	if err := a.Flush(); err != nil {
		t.Fatal(err)
	}
	for name, hide := range map[string]func(*inbox.Message){
		"delete": func(m *inbox.Message) { m.DeletedForMe = true },
		"recall": func(m *inbox.Message) { m.Recall() },
		"ttl":    func(m *inbox.Message) { m.Expires = 1 },
	} {
		t.Run(name, func(t *testing.T) {
			m := thin
			hide(&m)
			preview, _, _ := loadThreadMediaPreviews(t.Context(), nil, a, "88", false, []inbox.Message{m})
			page, _, _, _ := loadMediaStorePage(t.Context(), nil, a, "88", false, libraryTabMedia, inbox.Message{}, "", []inbox.Message{m})
			if len(preview) != 0 || len(page) != 0 {
				t.Fatalf("live tombstone ignored: preview=%d page=%d", len(preview), len(page))
			}
		})
	}
}

func BenchmarkPhotoContinuityMergeHistory(b *testing.B) {
	for _, n := range []int{1000, 10000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			page, old := make([]inbox.Message, n), make([]inbox.Message, n)
			for i := range page {
				page[i] = inbox.Message{ID: fmt.Sprint(i + 1), ThreadID: "g88", At: int64(n - i), Plain: true, Text: "fixture"}
				old[i] = page[i]
			}
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				if got := len(mergeHistory(page, old)); got != n {
					b.Fatalf("got %d", got)
				}
			}
		})
	}
}

func TestPhotoContinuityTombstonesAndConflicts(t *testing.T) {
	thin, full := continuityPhotos(t)
	for name, change := range map[string]func(*inbox.Message){
		"thread": func(m *inbox.Message) { m.ThreadID = "g89" },
		"global": func(m *inbox.Message) { m.GlobalID = "2222" },
		"client": func(m *inbox.Message) { m.ClientID = "92" },
		"album":  func(m *inbox.Message) { m.Extra = strings.ReplaceAll(m.Extra, "album42", "album43") },
		"album index": func(m *inbox.Message) {
			x := m.Details()
			x.Payload = json.RawMessage(strings.ReplaceAll(string(x.Payload), `idInGroup\":2`, `idInGroup\":1`))
			m.Extra = x.Encode()
			if m.Card().AlbumIndex != 1 {
				t.Fatal("fixture must be a different tile")
			}
		},
		"author":    func(m *inbox.Message) { m.UID = "555" },
		"transient": func(m *inbox.Message) { m.Transient = true },
	} {
		t.Run(name, func(t *testing.T) {
			other := full
			change(&other)
			got := mergeHistory([]inbox.Message{thin}, []inbox.Message{other})
			if len(got) == 0 || got[0] != thin {
				t.Fatalf("unrelated source grafted: %+v", got)
			}
		})
	}
	for name, mark := range map[string]func(*inbox.Message){
		"deleted": func(m *inbox.Message) { m.DeletedForMe = true },
		"recall":  func(m *inbox.Message) { m.Recall() },
		"expired": func(m *inbox.Message) { m.Expires = 1 },
	} {
		t.Run(name, func(t *testing.T) {
			gone := thin
			mark(&gone)
			for _, items := range [][]inbox.Message{{gone, full}, {full, gone}} {
				got := mergeHistory(items[:1], items[1:])
				if len(got) > 1 || len(got) == 1 && (!got[0].Recalled && !got[0].Expired || got[0].Thumb != "" || got[0].Extra != "") {
					t.Fatalf("restored hidden photo: %+v", got)
				}
			}
		})
	}
}
