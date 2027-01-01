package inbox

import (
	"encoding/json"
	"testing"

	"github.com/kami2k1/zalo-api/model"
)

func TestPhotoSourcesKeepStandardAlongsideHDAndOriginal(t *testing.T) {
	const standard = "https://photo.zadn.vn/standard.jpg"
	const hd = "https://photo.zadn.vn/hd.jpg"
	const original = "https://photo.zadn.vn/original.jpg"
	const rawSource = "https://photo.zadn.vn/raw.png"
	const base = `"href":"` + standard + `","oriUrl":"` + original + `"`
	for _, tt := range []struct {
		name, payload, wantURL, wantHD, wantOriginal string
	}{
		{"direct-hd", `{` + base + `,"hd":"` + hd + `"}`, standard, hd, original},
		{"params-object", `{` + base + `,"params":{"hd":"` + hd + `"}}`, standard, hd, original},
		{"params-string", `{` + base + `,"params":"{\"hd\":\"` + hd + `\"}"}`, standard, hd, original},
		{"hd-flag", `{` + base + `,"hd":1,"hdUrl":"` + hd + `"}`, standard, hd, original},
		{"prefer-distinct-original", `{` + base + `,"hd":"` + hd + `","rawUrl":"` + rawSource + `"}`, standard, hd, original},
		{"raw-backup-if-hd-is-original", `{` + base + `,"rawUrl":"` + rawSource + `"}`, standard, original, rawSource},
		{"raw-backup-if-normal-is-original", `{"href":"` + original + `","oriUrl":"` + original + `","hd":"` + hd + `","rawUrl":"` + rawSource + `"}`, original, hd, rawSource},
		{"raw-cannot-duplicate-hd", `{` + base + `,"rawUrl":"` + original + `"}`, standard, original, ""},
		{"original-is-hd", `{` + base + `}`, standard, original, ""},
		{"original-is-standard", `{"href":"` + original + `","oriUrl":"` + original + `","hd":"` + hd + `"}`, original, hd, ""},
		{"no-standard", `{"oriUrl":"` + original + `","params":{"hd":"` + hd + `"}}`, original, hd, ""},
		{"invalid-standard", `{"href":"unavailable","oriUrl":"` + original + `","hd":"` + hd + `"}`, original, hd, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			raw := json.RawMessage(tt.payload)
			if !json.Valid(raw) {
				t.Fatal("invalid fixture")
			}
			// A replayed attachment can have only RawContent. In that case
			// Metadata may have retained oriUrl as the primary URL.
			m := Message{Extra: Metadata(model.Message{MsgType: model.MsgTypePhoto, RawContent: raw})}
			check := func(kind string, c Card) {
				t.Helper()
				if c.URL != tt.wantURL || c.HDURL != tt.wantHD || c.OriginalURL != tt.wantOriginal {
					t.Errorf("%s got standard=%q HD=%q original=%q", kind, c.URL, c.HDURL, c.OriginalURL)
				}
			}
			check("message", m.Card())
			album := Extra{Type: MsgTypePhotoGroup, Payload: json.RawMessage(`{"items":[` + tt.payload + `]}`)}.Card(Message{})
			if len(album.Items) != 1 {
				t.Fatal("missing album item")
			}
			check("album", album.Items[0])
		})
	}
}
