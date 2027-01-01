package desktop

import (
	"encoding/base64"
	"fmt"
	"strings"
	"testing"

	"zalo-go/internal/inbox"
	"zalo-go/internal/syncwire"
)

const (
	syncPhotoHD     = "https://photo.zadn.vn/high.jpg"
	syncPhotoNormal = "https://photo.zadn.vn/reg.jpg"
	syncPhotoThumb  = "https://photo.zadn.vn/thumb.jpg"
	syncPhotoRaw    = "https://photo.zadn.vn/raw.jpg"
)

func syncPhotoRows(t *testing.T, kind int32, params string) []TransferMessageEntry {
	t.Helper()
	att := syncwire.Sync2Attach{Href: strPtr(syncPhotoNormal), Thumb: strPtr(syncPhotoThumb), Params: &params}
	chunk := syncwire.Sync2MessageChunk{Partitions: []syncwire.Sync2Partition{{
		ID: "oneone/400", Messages: []syncwire.Sync2Message{{
			SenderID: "400", ClientID: 4242, GlobalID: "800", MsgType: kind,
			Timestamp: 1735355359999, Meta: &syncwire.Sync2MetaData{Attachs: []syncwire.Sync2Attach{att}},
		}},
	}}}
	out, err := syncwire.UnmarshalSync2MessageChunk(syncwire.MarshalSync2MessageChunk(chunk))
	if err != nil {
		t.Fatal(err)
	}
	return Sync2MessageChunkToTransferEntries(out, "42", "42", nil)
}

func TestPhotoV2PreservesRenditionsAndAlbum(t *testing.T) {
	scan := base64.StdEncoding.EncodeToString(embeddedPhotoTestPayload(2))
	params := func(pad int) string {
		return fmt.Sprintf(`{"hd":%q,"rawUrl":%q,"previewThumb":%q,"width":1600,"height":930,"rotation":90,"flip":true,"group_layout_id":"123","id_in_group":2,"total_item_in_group":4,"padding":%q}`, syncPhotoHD, syncPhotoRaw, scan, strings.Repeat("x", pad))
	}
	for _, kind := range []int32{syncwire.Sync2MsgTypePhoto, syncwire.Sync2MsgTypePhotoV2Alt, syncwire.Sync2MsgTypePhotoV2} {
		for _, test := range []struct{ name, params, hd, original string }{
			{"hd", `{"hd":"` + syncPhotoHD + `"}`, syncPhotoHD, ""},
			{"alias", `{"hd":1,"hdUrl":"` + syncPhotoHD + `"}`, syncPhotoHD, ""},
			{"url", syncPhotoHD, syncPhotoHD, ""},
			{"raw-after-normal", `{"rawUrl":"` + syncPhotoRaw + `"}`, syncPhotoNormal, syncPhotoRaw},
			{"normal-length", params(12000), syncPhotoHD, syncPhotoRaw},
			{"oversize", params(inbox.MaxPayload), syncPhotoHD, syncPhotoRaw},
		} {
			t.Run(fmt.Sprintf("%d/%s", kind, test.name), func(t *testing.T) {
				rows := syncPhotoRows(t, kind, test.params)
				if len(rows) != 1 {
					t.Fatalf("rows=%d", len(rows))
				}
				m := rows[0].Message
				c := m.Card()
				e, ok := buildPhotoEntry(m, -1)
				if !ok || e.fetchURL(true) != test.hd || e.fetchURL(false) != syncPhotoNormal || e.thumb != syncPhotoThumb || e.originalURL != test.original {
					t.Errorf("normal, HD, raw or thumb changed, omitted=%v", m.Details().PayloadOmitted)
				}
				if len(test.params) > 4000 {
					if c.Width != 1600 || c.Height != 930 || c.AlbumID != "123" || c.AlbumIndex != 2 || c.AlbumTotal != 4 || c.PreviewThumb != scan || e.orientation != 7 {
						t.Error("size, preview, orientation or album metadata lost")
					}
					if len(m.Extra) > inbox.MaxExtra || strings.Contains(m.Extra, "padding") != (test.name == "normal-length") {
						t.Error("unexpected journal compaction")
					}
				}
			})
		}
	}
}

func TestPhotoV2LargeMetadataRespectsTombstonesAndHosts(t *testing.T) {
	padded := func(extra string) string {
		return `{"hd":"https://untrusted.invalid/hd.jpg","previewThumb":"bad:uri","padding":"` + strings.Repeat("x", inbox.MaxPayload) + `",` + extra + `}`
	}
	for _, field := range []string{`"recalled":true`, `"deletedForMe":1`, `"hidden":true`, `"isExpired":true`, `"expiredTime":1234567890`} {
		if rows := syncPhotoRows(t, syncwire.Sync2MsgTypePhoto, padded(field)); len(rows) != 0 {
			t.Error("unavailable oversized image imported", field)
		}
	}
	for _, kind := range []int32{syncwire.Sync2MsgTypeChatDelete, syncwire.Sync2MsgTypeUndo} {
		rows := syncPhotoRows(t, kind, padded(`"width":600`))
		if len(rows) != 1 || !rows[0].Message.Recalled {
			t.Fatal("recall tombstone lost")
		}
		if _, ok := buildPhotoEntry(rows[0].Message, -1); ok {
			t.Error("recall opened a photo")
		}
	}
	rows := syncPhotoRows(t, syncwire.Sync2MsgTypePhoto, padded(`"width":600`))
	if len(rows) != 1 {
		t.Fatal("normal photo dropped")
	}
	m := rows[0].Message
	if c := m.Card(); c.URL != syncPhotoNormal || c.HDURL != "" || c.PreviewThumb != "" || c.Width != 600 || strings.Contains(m.Extra, "untrusted.invalid") {
		t.Error("invalid rendition admitted or normal lost")
	}
}
