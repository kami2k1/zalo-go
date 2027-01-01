package desktop

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func libraryPhotoPair(t *testing.T) (inbox.Message, inbox.Message) {
	t.Helper()
	const global = "9007199254740993021"
	local := inbox.Message{
		ID: "21", GlobalID: global, ClientID: "91", UID: "77", Sender: "An", ThreadID: "g88",
		At: 1750000000000, Expires: time.Now().Add(time.Hour).UnixMilli(), Pinned: true, Text: "Album",
		Thumb: "https://photo.zadn.vn/old-thumb",
		Extra: inbox.Extra{Version: 1, Type: model.MsgTypePhoto, URL: "https://photo.zadn.vn/old", QuoteID: "19",
			Payload: json.RawMessage(`{"href":"https://photo.zadn.vn/old","thumb":"https://photo.zadn.vn/old-thumb","params":"{\"hd\":\"https://photo.zadn.vn/old-hd\",\"width\":1500,\"height\":1000,\"groupLayoutId\":\"album42\",\"idInGroup\":2}","description":"Caption","fileSize":1982,"checksum":"ab12","custom":9007199254740993099}`)}.Encode(),
	}
	rows, _, _, ok := parseServerMediaItems(json.RawMessage(`[{"global_msg_id":9007199254740993021,"id":"203","owner_id":"77","client_msg_id":"91","type":"photo","src_url":"https://photo.zadn.vn/new","thumb_url":"https://photo.zadn.vn/new-thumb","hd_url":"https://photo.zadn.vn/new-hd","width":321,"height":123,"file_size":1234,"checksum":"ab12"}]`), "111", libraryTabMedia)
	if !ok || len(rows) != 1 || rows[0].ID != global {
		t.Fatal("media fixture not decoded")
	}
	return local, rows[0]
}

func TestLibraryRefreshPhotoPreservesLocalDetails(t *testing.T) {
	local, srv := libraryPhotoPair(t)
	merged := mergeLibraryItems([]inbox.Message{local}, []inbox.Message{srv})
	if len(merged) != 1 {
		t.Fatalf("got %d rows", len(merged))
	}
	m := merged[0]
	c, x := m.Card(), m.Details()
	if c.URL != srv.Card().URL || c.HDURL != srv.Card().HDURL || c.Thumbnail != srv.Thumb || m.Thumb != srv.Thumb {
		t.Fatalf("old photo sources survived refresh: %q %q %q", c.URL, c.HDURL, c.Thumbnail)
	}
	if m.ID != local.ID || m.GlobalID != local.GlobalID || m.UID != local.UID || m.At != local.At || m.Expires != local.Expires || !m.Pinned || m.Sender != local.Sender || x.MediaStoreID != "203" || x.QuoteID != "19" {
		t.Fatalf("lost local message or store identity: %+v", m)
	}
	if c.Width != 1500 || c.Height != 1000 || c.Size != 1982 || c.Checksum != "ab12" || c.Caption != "Caption" || c.AlbumID != "album42" || c.AlbumIndex != 2 || !strings.Contains(string(x.Payload), "9007199254740993099") {
		t.Fatalf("lost photo properties: %+v", c)
	}
	if again := mergeLibraryItems(merged, []inbox.Message{srv}); len(again) != 1 || again[0] != m {
		t.Fatal("repeated refresh changed the message")
	}
}

func TestLibraryRefreshPhotoRejectsIdentityConflict(t *testing.T) {
	for name, change := range map[string]func(*inbox.Message, *inbox.Message){
		"sender":      func(_, s *inbox.Message) { s.UID = "78" },
		"thread":      func(_, s *inbox.Message) { s.ThreadID = "g89" },
		"client":      func(_, s *inbox.Message) { s.ClientID = "92" },
		"type":        func(_, s *inbox.Message) { x := s.Details(); x.Type = model.MsgTypeVideo; s.Extra = x.Encode() },
		"row":         func(l, _ *inbox.Message) { x := l.Details(); x.MediaStoreID = "204"; l.Extra = x.Encode() },
		"checksum":    func(_, s *inbox.Message) { s.Extra = strings.ReplaceAll(s.Extra, "ab12", "cd34") },
		"client-only": func(l, s *inbox.Message) { l.ClientID = l.GlobalID; l.ID = l.GlobalID; s.ClientID = "" },
	} {
		t.Run(name, func(t *testing.T) {
			local, srv := libraryPhotoPair(t)
			change(&local, &srv)
			if got := mergeLibraryItems([]inbox.Message{local}, []inbox.Message{srv}); len(got) != 1 || got[0] != local {
				t.Fatalf("conflicting row changed local photo: %+v", got)
			}
		})
	}
}

func TestLibraryRefreshPhotoHonorsTombstones(t *testing.T) {
	for name, hide := range map[string]func(*inbox.Message){
		"recall":  func(m *inbox.Message) { m.Recalled = true },
		"delete":  func(m *inbox.Message) { m.DeletedForMe = true },
		"ttl":     func(m *inbox.Message) { m.Expires = 1 },
		"expired": func(m *inbox.Message) { m.Expired = true },
	} {
		t.Run(name, func(t *testing.T) {
			local, srv := libraryPhotoPair(t)
			hide(&local)
			if got := mergeLibraryItems([]inbox.Message{local}, []inbox.Message{srv}); len(got) != 0 {
				t.Fatalf("server resurrected a hidden photo: %+v", got)
			}
		})
	}
}

func TestLibraryRefreshPhotoRejectsUntrustedOrExpiredSources(t *testing.T) {
	local, srv := libraryPhotoPair(t)
	x := srv.Details()
	x.URL = "http://photo.zadn.vn/no"
	x.Payload = json.RawMessage(`{"href":"https://photo.zadn.vn.invalid/bad","hd":"https://attacker.invalid/bad","thumb":"https://attacker.invalid/bad","fileSize":777}`)
	srv.Extra, srv.Thumb = x.Encode(), "https://attacker.invalid/bad"
	local.Extra = strings.ReplaceAll(local.Extra, `"fileSize":1982`, `"fileSize":0`)
	if got := mergeLibraryItems([]inbox.Message{local}, []inbox.Message{srv}); len(got) != 1 || got[0].Card().URL != local.Card().URL || got[0].Card().HDURL != local.Card().HDURL || got[0].Thumb != local.Thumb {
		t.Fatalf("imported untrusted URLs: %+v", got)
	}
	local, srv = libraryPhotoPair(t)
	srv.Extra = strings.Replace(srv.Extra, `"expired":false`, `"expired":true`, 1)
	if got := mergeLibraryItems([]inbox.Message{local}, []inbox.Message{srv}); len(got) != 1 || got[0].Card().URL != local.Card().URL || got[0].Thumb != local.Thumb {
		t.Fatalf("expired media replaced the local source: %+v", got)
	}
}

func TestLibraryRefreshPhotoPartialRenditions(t *testing.T) {
	const old = "https://photo.zadn.vn/old"
	const fresh = "https://photo.zadn.vn/new"
	for _, tc := range []struct{ name, extra, standard, hd, thumb string }{
		{"standard", `"src_url":"https://photo.zadn.vn/new"`, fresh, old + "-hd", old + "-thumb"},
		{"hd", `"hd_url":"https://photo.zadn.vn/new-hd"`, old, fresh + "-hd", old + "-thumb"},
		{"thumb", `"thumb_url":"https://photo.zadn.vn/new-thumb"`, old, old + "-hd", fresh + "-thumb"},
		{"mixed", `"src_url":"https://untrusted.invalid/bad","hd_url":"https://photo.zadn.vn/new-hd"`, old, fresh + "-hd", old + "-thumb"},
		{"normal-and-original", `"normalUrl":"https://photo.zadn.vn/new","oriUrl":"https://photo.zadn.vn/new-hd"`, fresh, fresh + "-hd", old + "-thumb"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			local, _ := libraryPhotoPair(t)
			// Metadata from a live message can store HD in Extra.URL and
			// rely on the payload href to get back to the standard image.
			x := local.Details()
			x.URL = old + "-hd"
			local.Extra = x.Encode()
			rows, _, _, _ := parseServerMediaItems(json.RawMessage(`[{"global_msg_id":9007199254740993021,"id":"203","type":"photo",`+tc.extra+`}]`), "111", libraryTabMedia)
			m := mergeLibraryItems([]inbox.Message{local}, rows)
			if len(m) != 1 || m[0].Card().URL != tc.standard || m[0].Card().HDURL != tc.hd || m[0].Thumb != tc.thumb {
				t.Fatalf("expected %q %q %q got %+v", tc.standard, tc.hd, tc.thumb, m)
			}
		})
	}
}

func TestLibraryRefreshPhotoAmbiguousRowsAndOverflow(t *testing.T) {
	local, one := libraryPhotoPair(t)
	two := one
	y := two.Details()
	y.MediaStoreID = "204"
	two.Extra = y.Encode()
	if got := mergeLibraryItems([]inbox.Message{local}, []inbox.Message{one, two}); len(got) != 1 || got[0] != local {
		t.Fatal("chose an arbitrary row from two server media sharing a message ID")
	}
	x := local.Details()
	x.Payload = json.RawMessage(`{"caption":"` + strings.Repeat("a", inbox.MaxPayload-16) + `"}`)
	local.Extra = x.Encode()
	if len(local.Details().Payload) == 0 {
		t.Fatal("oversize fixture")
	}
	if got := mergeLibraryItems([]inbox.Message{local}, []inbox.Message{one}); len(got) != 1 || got[0] != local {
		t.Fatal("longer links erased the original metadata")
	}
}

func TestLibraryPhotoPreservesIndependentOriginalURL(t *testing.T) {
	const base = "https://photo.zadn.vn/"
	raw := json.RawMessage(`[{"global_msg_id":9007199254740993021,"id":"203","type":"photo","src_url":"https://photo.zadn.vn/new","hd_url":"https://photo.zadn.vn/new-hd","oriUrl":"https://photo.zadn.vn/new-original"}]`)
	rows, _, _, ok := parseServerMediaItems(raw, "111", libraryTabMedia)
	if !ok || len(rows) != 1 {
		t.Fatal("failed to parse media row")
	}
	local, _ := libraryPhotoPair(t)
	merged := mergeLibraryItems([]inbox.Message{local}, rows)
	if len(merged) != 1 {
		t.Fatal("failed to merge media row")
	}
	for _, row := range []inbox.Message{rows[0], merged[0]} {
		c := row.Card()
		if c.URL != base+"new" || c.HDURL != base+"new-hd" || c.OriginalURL != base+"new-original" {
			t.Fatalf("renditions after library refresh: normal=%q HD=%q original=%q", c.URL, c.HDURL, c.OriginalURL)
		}
	}
	if twice := mergeLibraryItems(merged, rows); len(twice) != 1 || twice[0] != merged[0] {
		t.Fatal("repeated source refresh destabilized the gallery")
	}
}
