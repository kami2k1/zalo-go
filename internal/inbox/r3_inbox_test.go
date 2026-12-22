package inbox

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
)

func TestR3InboxMyDocumentsNeverOAAndNoOAPreviewOnArray(t *testing.T) {
	// 1. Non-OA JSON-array messages must NEVER fall back to "[Tin nhắn Official Account]".
	arrayCases := []struct {
		name    string
		msgType model.MsgType
		raw     string
		want    string
	}{
		{
			name:    "generic_json_array_empty_titles",
			msgType: model.MsgTypeText,
			raw:     `[{"id":1,"kind":"bundle"}]`,
			want:    "[Tin nhắn]",
		},
		{
			name:    "photo_array_without_title",
			msgType: MsgTypePhotoGroup,
			raw:     `[{"thumb":"https://img.zadn.vn/1.jpg"},{"thumb":"https://img.zadn.vn/2.jpg"}]`,
			want:    "[Hình ảnh]",
		},
		{
			name:    "file_array_without_title",
			msgType: model.MsgTypeFile,
			raw:     `[{"fileName":"report.pdf","fileUrl":"https://f.zadn.vn/report.pdf"}]`,
			want:    "[Tệp]",
		},
		{
			name:    "array_with_header_title",
			msgType: model.MsgTypeText,
			raw:     `[{"title":"Ghi chú họp sáng nay"}]`,
			want:    "Ghi chú họp sáng nay",
		},
	}
	for _, tc := range arrayCases {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := Content(model.Message{
				MsgID:      "arr-1",
				MsgType:    tc.msgType,
				RawContent: json.RawMessage(tc.raw),
			})
			if strings.Contains(got, "Official Account") {
				t.Fatalf("non-OA JSON array leaked OA label: got %q", got)
			}
			if got != tc.want {
				t.Fatalf("Content = %q, want %q", got, tc.want)
			}
		})
	}

	// 2. Store with SendToMeID ("My Documents") must NEVER become IsOA=true even if
	// SetOAFlags, SetPeerFlags, or a MsgTypeOA payload arrives on it, and never previews "[Tin nhắn Official Account]".
	s := NewPrivate()
	defer s.Close()
	const sendToMeUID = model.ID("999888777")
	const sendToMeThread = model.ID("u999888777")
	s.SetSendToMeID(sendToMeUID)
	s.Describe(sendToMeThread, "My Documents", 0)
	s.SetOAFlags(sendToMeThread, true, true)
	s.SetPeerFlags(sendToMeThread, true, true, false, false, false)

	s.Add(event.GroupMessage{
		GroupID: sendToMeThread,
		IsSelf:  true,
		Message: model.Message{
			MsgID:       "s2m-1",
			UIDFrom:     "100",
			IDTo:        sendToMeUID,
			MsgType:     MsgTypeOA,
			RawContent:  json.RawMessage(`[{"id":42}]`),
			TimestampMS: 1700001000000,
		},
	})
	rows, _, _ := s.Snapshot(nil, nil)
	if len(rows) != 1 {
		t.Fatalf("expected 1 row, got %d", len(rows))
	}
	if rows[0].IsOA || rows[0].OAVerified {
		t.Fatalf("My Documents thread was flagged as OA: %+v", rows[0])
	}
	if strings.Contains(rows[0].Preview, "Official Account") {
		t.Fatalf("My Documents preview leaked Official Account label: %q", rows[0].Preview)
	}

	// Also verify SetSendToMeID clears an already-set OA flag retroactively.
	s2 := NewPrivate()
	defer s2.Close()
	s2.Add(event.GroupMessage{
		GroupID: sendToMeThread,
		Message: model.Message{
			MsgID:       "s2m-2",
			UIDFrom:     sendToMeUID,
			MsgType:     MsgTypeOA,
			RawContent:  json.RawMessage(`[{"id":1}]`),
			TimestampMS: 1700002000000,
		},
	})
	s2.SetSendToMeID(sendToMeUID)
	rows2, _, _ := s2.Snapshot(nil, nil)
	if len(rows2) != 1 || rows2[0].IsOA || rows2[0].OAVerified {
		t.Fatalf("SetSendToMeID did not clear OA flags: %+v", rows2)
	}
	if strings.Contains(rows2[0].Preview, "Official Account") {
		t.Fatalf("Snapshot leaked Official Account preview on SendToMe: %q", rows2[0].Preview)
	}
}

func TestR3InboxStickerAnimationMetadataPreserved(t *testing.T) {
	raw := json.RawMessage(`{
		"id": 55123,
		"catId": 77,
		"type": 3,
		"stickerUrl": "//zalo-api.zadn.vn/api/emoticon/sticker/webpc?eid=55123&size=130",
		"stickerWebpUrl": "http://zalo-api.zadn.vn/api/emoticon/sticker/webpc?eid=55123&size=130&type=webp",
		"stickerSpriteUrl": "http://zalo-api.zadn.vn/api/emoticon/sprite?eid=55123",
		"stickerGifUrl": "//zalo-api.zadn.vn/api/emoticon/default/55123.gif",
		"totalFrames": 24,
		"duration": 90,
		"ext": 2,
		"fkey": 4,
		"effectId": 9
	}`)
	msg := Message{Extra: Metadata(model.Message{MsgType: model.MsgTypeSticker, RawContent: raw})}
	c := msg.Card()
	if c.Sticker == nil {
		t.Fatal("missing StickerCard")
	}
	sc := c.Sticker
	if sc.StickerID != "55123" || sc.CateID != "77" || sc.Type != 3 || !sc.Animated {
		t.Fatalf("sticker identity mismatch: %+v", sc)
	}
	if sc.TotalFrames != 24 || sc.FrameDurationMS != 90 || sc.Ext != 2 || sc.Fkey != 4 || sc.EffectID != 9 {
		t.Fatalf("sticker animation metadata lost: %+v", sc)
	}
	if !strings.HasPrefix(sc.URL, "https://") || !strings.HasPrefix(sc.AnimURL, "https://") ||
		!strings.HasPrefix(sc.SpriteURL, "https://") || !strings.HasPrefix(sc.GifURL, "https://") {
		t.Fatalf("sticker URLs not normalized to https: %+v", sc)
	}
}

func TestR3InboxCallCardIsCallerDurationAbove1000sAndCallback(t *testing.T) {
	// 1. Long call >= 1000s in params.duration MUST NOT be divided by 1000!
	longCall := json.RawMessage(`{"action":"recommened.calltime","params":"{\"callId\":9001,\"calltype\":0,\"isCaller\":1,\"duration\":1500,\"isEnableCallback\":1}"}`)
	cLong := (Message{Extra: Metadata(model.Message{MsgType: MsgTypeCall, RawContent: longCall})}).Card()
	if cLong.Call == nil {
		t.Fatal("missing CallCard for long call")
	}
	if cLong.Call.DurationSec != 1500 {
		t.Fatalf("1500s call duration corrupted: got %d, want 1500", cLong.Call.DurationSec)
	}
	if cLong.DurationMS != 1500*1000 {
		t.Fatalf("Card.DurationMS = %d, want %d", cLong.DurationMS, 1500*1000)
	}
	if !cLong.Call.HasIsCaller || !cLong.Call.IsCaller || cLong.Call.Direction != "outgoing" || !cLong.Call.EnableCallback {
		t.Fatalf("caller/callback flags wrong: %+v", cLong.Call)
	}

	// 2. Incoming completed video call via params.isCaller=0, content.duration=7200s (2 hours), callType="3".
	twoHourCall := json.RawMessage(`{"action":"recommened.calltime","duration":7200,"params":"{\"callId\":9002,\"callType\":\"3\",\"isCaller\":0}"}`)
	c2h := (Message{Extra: Metadata(model.Message{MsgType: MsgTypeCall, RawContent: twoHourCall})}).Card()
	if c2h.Call == nil {
		t.Fatal("missing CallCard for 2-hour call")
	}
	if c2h.Call.DurationSec != 7200 || c2h.Call.CallType != "video" || !c2h.Call.HasIsCaller || c2h.Call.IsCaller || c2h.Call.Direction != "incoming" {
		t.Fatalf("2-hour incoming video call parse mismatch: %+v", c2h.Call)
	}
	if c2h.Call.EnableCallback {
		t.Fatalf("omitted isEnableCallback must be false, got true")
	}
}
