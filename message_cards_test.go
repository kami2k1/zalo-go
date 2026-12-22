package main

import (
	"encoding/json"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func syntheticCard(kind model.MsgType, payload string) inbox.Message {
	m := model.Message{MsgID: "11", CliMsgID: "12", UIDFrom: "13", TimestampMS: time.Now().UnixMilli(), MsgType: kind, RawContent: json.RawMessage(payload)}
	return inbox.Message{ID: "11", ClientID: "12", UID: "13", At: m.TimestampMS, Text: "Nhãn cũ không quyết định loại tin", Extra: inbox.Metadata(m)}
}

func syntheticAlbumPhoto(id, albumID string, idx, total, w, h int, self bool, caption string, isVideo, isHD bool) inbox.Message {
	kind := model.MsgTypePhoto
	rawMap := map[string]any{
		"href":        fmt.Sprintf("https://f-zalo.zadn.vn/photo_%s.jpg", id),
		"thumb":       fmt.Sprintf("https://t-zalo.zadn.vn/photo_%s.jpg", id),
		"description": caption,
		"width":       w,
		"height":      h,
		"params": fmt.Sprintf(
			`{"groupLayoutId":"%s","idInGroup":%d,"totalItemInGroup":%d,"isGroupLayout":1,"width":%d,"height":%d}`,
			albumID, idx, total, w, h,
		),
	}
	if isHD {
		rawMap["hdUrl"] = fmt.Sprintf("https://hd-zalo.zadn.vn/photo_%s.jpg", id)
	}
	if isVideo {
		kind = model.MsgTypeVideo
		rawMap["href"] = fmt.Sprintf("https://v-zalo.zadn.vn/video_%s.mp4", id)
		rawMap["duration"] = 18000
	}
	raw, _ := json.Marshal(rawMap)
	m := model.Message{
		MsgID:       model.ID(id),
		CliMsgID:    "cli-" + id,
		UIDFrom:     "13",
		TimestampMS: time.Now().UnixMilli(),
		MsgType:     kind,
		RawContent:  raw,
	}
	return inbox.Message{
		ID:       id,
		ClientID: "cli-" + id,
		UID:      "13",
		Sender:   "Người gửi",
		At:       m.TimestampMS,
		Self:     self,
		Text:     caption,
		Thumb:    fmt.Sprintf("https://t-zalo.zadn.vn/photo_%s.jpg", id),
		Extra:    inbox.Metadata(m),
	}
}

func resetCardEphemeralState() {
	clear(expandedTextMessages)
	clear(pausedGIFMessages)
	clearFileTransfers()
	clear(reminderResponses)
	voicePlayback = voiceCardPlayback{}
	resetCardHits()
}

func TestTypedCardPresentationAndActions(t *testing.T) {
	resetCardEphemeralState()
	defer resetCardEphemeralState()

	for _, tc := range []struct {
		kind               model.MsgType
		raw, action, title string
	}{
		{model.MsgTypeContact, `{"action":"recommened.user","params":"90071992547409931234","title":"Danh thiếp thử"}`, "contact", "Danh thiếp thử"},
		{model.MsgTypeContact, `{"action":"recommened.link","href":"https://example.com/test","title":"Trang web"}`, "link", "Trang web"},
		{model.MsgTypeFile, `{"title":"báo cáo.pdf","href":"https://files.zadn.vn/test.pdf","params":"{\"fileSize\":2048}"}`, "attachment", "báo cáo.pdf"},
		{model.MsgTypeLocation, `{"title":"Vị trí thử","params":"{\"latitude\":0,\"longitude\":106.7}"}`, "location", "Vị trí thử"},
		{model.MsgTypeVoice, `{"href":"https://files.zadn.vn/test.aac","duration":61000}`, "play", "Tin nhắn thoại"},
		{model.MsgTypeVideo, `{"href":"https://files.zadn.vn/test.mp4"}`, "play", "Video"},
		{"group.poll", `{"params":"{\"poll_id\":123,\"question\":\"Chọn giờ\"}"}`, "poll", "Chọn giờ"},
		{"chat.todo", `{"title":"Họp nhóm","reminderId":"45","startTime":1800000000000}`, "reminder", "Họp nhóm"},
		{"future.card", `{"title":"Thẻ mới","unrecognized":true}`, "details", "Tin nhắn chưa hỗ trợ ở phiên bản hiện tại"},
	} {
		t.Run(string(tc.kind)+tc.action, func(t *testing.T) {
			m := syntheticCard(tc.kind, tc.raw)
			v := cardPresentation(m, m.Details(), 220)
			if v == nil || v.action != tc.action || v.title != tc.title || v.w > 220 || v.h < 48 {
				t.Fatalf("wrong view: %+v", v)
			}
			m.Recalled = true
			m.Quote = "Trích dẫn cũ bí mật"
			m.Thumb = "https://t-zalo.zadn.vn/secret.jpg"
			rv := cardPresentation(m, m.Details(), 220)
			if rv == nil || !rv.recalled || rv.action != "" || rv.cta != "" || rv.card.URL != "" || rv.card.Thumbnail != "" || rv.msg.Quote != "" || rv.msg.Extra != "" || rv.msg.Thumb != "" || activateMessageCard(m) {
				t.Fatalf("recalled card leaked payload or remained active: %+v", rv)
			}
		})
	}
	// Never infer cards from Vietnamese label strings in plain text messages.
	for _, text := range []string{
		"[Video]", "[Tin nhắn thoại]", "[Danh thiếp] Ví dụ", "[Hình ảnh]",
		"[Bình chọn] Ăn gì", "[Tệp] report.pdf", "[Nhắc hẹn] Họp", "[Chuyển khoản] 12345",
		"[Vị trí] Hà Nội", "[Sticker]", "[GIF]", "[Sản phẩm] Áo thun",
	} {
		m := inbox.Message{ID: "1", Plain: true, Text: text}
		if cardPresentation(m, m.Details(), 300) != nil || libraryKind(m) != 0 {
			t.Fatalf("ordinary text %q became card", text)
		}
	}
	if cardMediaDescription(inbox.Card{DurationMS: 61000, Size: 2048}) != "1:01 · 2.0 KB" {
		t.Fatal("duration/size units")
	}
}

func TestMessageCardF033F034TextMultilineRichMentions(t *testing.T) {
	resetCardEphemeralState()
	defer resetCardEphemeralState()

	// F-033: multiline expand/collapse & inline URL highlight.
	var sb strings.Builder
	for i := 1; i <= 16; i++ {
		if i > 1 {
			sb.WriteByte('\n')
		}
		fmt.Fprintf(&sb, "Dòng số %d có liên kết https://zalo.me/pc", i)
	}
	longMsg := inbox.Message{ID: "txt-long", Plain: true, Text: sb.String()}
	tv := textCardPresentation(longMsg, longMsg.Details(), 340)
	if tv == nil || !tv.expandable || tv.expanded || len(tv.lines) != multilineCollapseLines {
		t.Fatalf("expected collapsed 12-line multiline view, got %+v", tv)
	}
	foundLink := false
	for _, l := range tv.lines {
		for _, r := range l.runs {
			if r.linkURL == "https://zalo.me/pc" {
				foundLink = true
			}
		}
	}
	if !foundLink {
		t.Fatal("expected inline URL to be highlighted as clickable link run")
	}
	if !toggleTextExpanded(messageStateKey(longMsg)) {
		t.Fatal("expected toggleTextExpanded -> true")
	}
	tvExpanded := textCardPresentation(longMsg, longMsg.Details(), 340)
	if !tvExpanded.expanded || len(tvExpanded.lines) <= multilineCollapseLines {
		t.Fatalf("expected expanded multiline view > %d lines, got %d", multilineCollapseLines, len(tvExpanded.lines))
	}
	if toggleTextExpanded(messageStateKey(longMsg)) {
		t.Fatal("expected second toggleTextExpanded -> false")
	}

	// F-033: 1..3 emoji-only frameless large glyphs vs >3 emojis.
	emojiMsg := inbox.Message{ID: "txt-emoji", Plain: true, Text: "😀🔥❤️"}
	ev := textCardPresentation(emojiMsg, emojiMsg.Details(), 300)
	if ev == nil || !ev.emojiOnly || !ev.frameless {
		t.Fatalf("expected 3-emoji frameless view, got %+v", ev)
	}
	fourEmoji := inbox.Message{ID: "txt-emoji4", Plain: true, Text: "😀🔥❤️👍"}
	ev4 := textCardPresentation(fourEmoji, fourEmoji.Details(), 300)
	if ev4 == nil || ev4.emojiOnly {
		t.Fatalf("4 emojis should render as regular text bubble, got %+v", ev4)
	}

	// F-034: RTF styles (bold/italic/color/list/size), urgency, UTF-16 mentions with combining marks & surrogate emoji.
	// "🔥 o\u031b\u0301 @Nam và @All\nMục một\nMục hai"
	// UTF-16 offsets: "🔥" = 2, " " = 1, "o\u031b\u0301" = 3, " " = 1 -> "@Nam" starts at 7, len 4.
	// " và " = 4 -> "@All" starts at 15, len 4.
	richBody := "🔥 o\u031b\u0301 @Nam và @All\nMục một\nMục hai"
	line2Start := units("🔥 o\u031b\u0301 @Nam và @All\n")
	line3Start := line2Start + units("Mục một\n")
	extra := inbox.Extra{
		Version: 1,
		Type:    model.MsgTypeText,
		Urgency: model.UrgencyUrgent,
		Mentions: []model.Mention{
			{UID: "888001", Offset: 7, Length: 4, Type: 0},
			{UID: mentionAllID, Offset: 15, Length: 4, Type: 1},
		},
		Styles: []model.StyleSpan{
			{Start: 3, Len: 3, Style: "b"},
			{Start: 3, Len: 3, Style: "c_db342e"},
			{Start: line2Start, Len: units("Mục một"), Style: "lst_2"},
			{Start: line3Start, Len: units("Mục hai"), Style: "lst_2"},
		},
	}
	richMsg := inbox.Message{ID: "txt-rich", Text: richBody, Extra: extra.Encode()}
	rv := textCardPresentation(richMsg, richMsg.Details(), 360)
	if rv == nil || rv.urgency != model.UrgencyUrgent {
		t.Fatalf("expected urgent rich text view, got %+v", rv)
	}
	seenNam, seenAll, seenRedBold, seenNum1, seenNum2 := false, false, false, false, false
	for _, l := range rv.lines {
		if l.prefix == "1. " {
			seenNum1 = true
		}
		if l.prefix == "2. " {
			seenNum2 = true
		}
		for _, r := range l.runs {
			if r.mention && r.mentionUID == "888001" && r.text == "@Nam" {
				seenNam = true
			}
			if r.mention && r.mentionUID == mentionAllID && r.text == "@All" {
				seenAll = true
			}
			if r.style.bits&1 != 0 && r.style.color == 0xdb342e {
				seenRedBold = true
			}
		}
	}
	if !seenNam || !seenAll || !seenRedBold || !seenNum1 || !seenNum2 {
		t.Fatalf("F-034 parsing incomplete: nam=%v all=%v redBold=%v num1=%v num2=%v lines=%+v", seenNam, seenAll, seenRedBold, seenNum1, seenNum2, rv.lines)
	}

	// Recalled / expired text messages must return nil from textCardPresentation.
	richMsg.Recalled = true
	if textCardPresentation(richMsg, richMsg.Details(), 360) != nil {
		t.Fatal("recalled message must not render via textCardPresentation")
	}
}

func TestMessageCardAll24TypesAndStates(t *testing.T) {
	resetCardEphemeralState()
	defer resetCardEphemeralState()

	nowMS := time.Now().UnixMilli()
	futureMS := nowMS + 3*60*60*1000
	pastMS := nowMS - 60*1000

	// F-035: Single / HD photo + error state.
	photoHD := syntheticCard(model.MsgTypePhoto, `{"href":"https://f-zalo.zadn.vn/a.jpg","thumb":"https://t-zalo.zadn.vn/a.jpg","hdUrl":"https://hd-zalo.zadn.vn/a.jpg","description":"Chú thích ảnh HD","width":1200,"height":800}`)
	vPhoto := cardPresentation(photoHD, photoHD.Details(), 360)
	if vPhoto == nil || !vPhoto.frameless || vPhoto.badge != "HD" || vPhoto.action != "photo" || len(vPhoto.captionLines) == 0 {
		t.Fatalf("F-035 HD photo failed: %+v", vPhoto)
	}
	photoErr := syntheticCard(model.MsgTypePhoto, `{"description":"Thiếu URL"}`)
	vPhotoErr := cardPresentation(photoErr, photoErr.Details(), 360)
	if vPhotoErr == nil || vPhotoErr.state != cardStateError || vPhotoErr.action != "" {
		t.Fatalf("F-035 missing-URL photo must be error: %+v", vPhotoErr)
	}

	// F-036: Multi-photo album via chat.photo.group.
	albumRaw := `{"total":5,"items":[` +
		`{"href":"https://f-zalo.zadn.vn/1.jpg","thumb":"https://t-zalo.zadn.vn/1.jpg","width":800,"height":600,"description":"Ảnh đi chơi"},` +
		`{"href":"https://f-zalo.zadn.vn/2.jpg","thumb":"https://t-zalo.zadn.vn/2.jpg","width":600,"height":800},` +
		`{"href":"https://f-zalo.zadn.vn/3.jpg","thumb":"https://t-zalo.zadn.vn/3.jpg","width":1000,"height":750}` +
		`]}`
	albumGroup := syntheticCard(inbox.MsgTypePhotoGroup, albumRaw)
	vAlbum := cardPresentation(albumGroup, albumGroup.Details(), 420)
	if vAlbum == nil || len(vAlbum.albumTiles) != 3 || vAlbum.albumTiles[2].moreCount != 2 || !vAlbum.frameless {
		t.Fatalf("F-036 photo group failed: %+v", vAlbum)
	}

	// F-037: Video + missing-URL error.
	videoMsg := syntheticCard(model.MsgTypeVideo, `{"href":"https://v-zalo.zadn.vn/clip.mp4","thumb":"https://t-zalo.zadn.vn/clip.jpg","duration":125000,"width":1280,"height":720,"description":"Video du lịch","params":"{\"fileSize\":5242880}"}`)
	vVideo := cardPresentation(videoMsg, videoMsg.Details(), 360)
	if vVideo == nil || !vVideo.frameless || vVideo.badge != "2:05" || vVideo.action != "play" || vVideo.state != cardStateReady {
		t.Fatalf("F-037 video failed: %+v", vVideo)
	}
	videoErr := syntheticCard(model.MsgTypeVideo, `{"duration":5000}`)
	if v := cardPresentation(videoErr, videoErr.Details(), 360); v == nil || v.state != cardStateError || v.action != "" {
		t.Fatalf("F-037 missing-URL video should be error: %+v", v)
	}

	// F-038: GIF anim/pause toggle + error.
	gifMsg := syntheticCard(model.MsgTypeGIF, `{"href":"https://g-zalo.zadn.vn/fun.gif","thumb":"https://t-zalo.zadn.vn/fun.jpg","width":320,"height":240}`)
	vGIF := cardPresentation(gifMsg, gifMsg.Details(), 360)
	if vGIF == nil || vGIF.badge != "GIF" || vGIF.action != "photo" {
		t.Fatalf("F-038 GIF failed: %+v", vGIF)
	}
	if !toggleGIFPause(messageStateKey(gifMsg)) || !isGIFPaused(messageStateKey(gifMsg)) {
		t.Fatal("F-038 GIF pause toggle failed")
	}
	vGIFPaused := cardPresentation(gifMsg, gifMsg.Details(), 360)
	if vGIFPaused.subtitle != "Đã tạm dừng" {
		t.Fatalf("F-038 expected paused subtitle, got %q", vGIFPaused.subtitle)
	}

	// F-039: Static sticker.
	staticSticker := syntheticCard(model.MsgTypeSticker, `{"id":101,"catId":202,"type":1,"stickerUrl":"https://s-zalo.zadn.vn/101.png"}`)
	vSt := cardPresentation(staticSticker, staticSticker.Details(), 300)
	if vSt == nil || !vSt.frameless || vSt.w != 130 || vSt.h != 130 || vSt.action != "sticker" || vSt.badge != "" {
		t.Fatalf("F-039 static sticker failed: %+v", vSt)
	}

	// F-040: Animated / effect sticker.
	animSticker := syntheticCard(model.MsgTypeSticker, `{"id":105,"catId":202,"type":7,"stickerSpriteUrl":"https://s-zalo.zadn.vn/105_sprite.png","stickerUrl":"https://s-zalo.zadn.vn/105.png","totalFrames":12,"duration":80,"soundUrl":"https://s-zalo.zadn.vn/105.mp3"}`)
	vAnim := cardPresentation(animSticker, animSticker.Details(), 300)
	if vAnim == nil || !vAnim.frameless || vAnim.badge != "Động" || vAnim.card.Sticker == nil || !vAnim.card.Sticker.Animated || vAnim.card.Sticker.TotalFrames != 12 {
		t.Fatalf("F-040 animated sticker failed: %+v", vAnim)
	}

	// F-041: Voice note + waveform + play/pause toggle + error.
	voiceMsg := syntheticCard(model.MsgTypeVoice, `{"href":"https://a-zalo.zadn.vn/v.aac","duration":42000,"waveform":[10,40,80,30,60,90,20]}`)
	vVoice := cardPresentation(voiceMsg, voiceMsg.Details(), 300)
	if vVoice == nil || vVoice.badge != "0:42" || vVoice.w != 265 || len(vVoice.waveform) != 22 || vVoice.action != "play" {
		t.Fatalf("F-041 voice failed: %+v", vVoice)
	}
	if !toggleVoiceCard(voiceMsg, vVoice.card) || !voicePlayback.playing {
		t.Fatal("F-041 voice play toggle failed")
	}
	if !toggleVoiceCard(voiceMsg, vVoice.card) || voicePlayback.playing {
		t.Fatal("F-041 voice pause toggle failed")
	}
	voiceErr := syntheticCard(model.MsgTypeVoice, `{"duration":10000}`)
	if v := cardPresentation(voiceErr, voiceErr.Details(), 300); v == nil || v.state != cardStateError || v.action != "" {
		t.Fatalf("F-041 missing-URL voice should error: %+v", v)
	}

	// F-042: File card + ext colors + download/cancel/retry/open states + missing URL.
	fileMsg := syntheticCard(model.MsgTypeFile, `{"title":"hop-dong.docx","href":"https://f-zalo.zadn.vn/hop-dong.docx","params":"{\"fileSize\":1048576,\"fileExt\":\"docx\"}"}`)
	vFile := cardPresentation(fileMsg, fileMsg.Details(), 420)
	if vFile == nil || vFile.w != 376 || vFile.badge != "DOCX" || vFile.cta != "Tải xuống" || fileExtBadgeColor("docx") != 0x2c81c6 {
		t.Fatalf("F-042 file idle failed: %+v", vFile)
	}
	setFileTransfer(messageStateKey(fileMsg), &fileTransferState{status: fileTransferDownloading, progress: 45})
	if v := cardPresentation(fileMsg, fileMsg.Details(), 420); v.state != cardStateLoading || !strings.Contains(v.cta, "45%") {
		t.Fatalf("F-042 downloading state failed: %+v", v)
	}
	if !cancelFileCardDownload(fileMsg) {
		t.Fatal("F-042 cancel download failed")
	}
	if v := cardPresentation(fileMsg, fileMsg.Details(), 420); v.state != cardStateError || v.cta != "Thử lại" {
		t.Fatalf("F-042 cancelled->retry state failed: %+v", v)
	}
	setFileTransfer(messageStateKey(fileMsg), &fileTransferState{status: fileTransferDone, progress: 100, localPath: `C:\tmp\hop-dong.docx`})
	if v := cardPresentation(fileMsg, fileMsg.Details(), 420); v.state != cardStateReady || v.cta != "Mở tệp" {
		t.Fatalf("F-042 done->open state failed: %+v", v)
	}
	fileErr := syntheticCard(model.MsgTypeFile, `{"title":"missing.pdf"}`)
	if v := cardPresentation(fileErr, fileErr.Details(), 420); v.state != cardStateError || v.action != "" {
		t.Fatalf("F-042 missing-URL file should error: %+v", v)
	}

	// F-043: Link preview + Zalo group invite preview + invalid URL error.
	linkMsg := syntheticCard(model.MsgTypeLink, `{"href":"https://vnexpress.net/bai-viet-1","title":"Tin tức công nghệ","description":"Tóm tắt ngắn gọn","thumb":"https://t-zalo.zadn.vn/og.jpg"}`)
	vLink := cardPresentation(linkMsg, linkMsg.Details(), 380)
	if vLink == nil || vLink.w != 330 || vLink.badge != "vnexpress.net" || vLink.action != "link" || vLink.isGroupInvite {
		t.Fatalf("F-043 link preview failed: %+v", vLink)
	}
	inviteMsg := syntheticCard(model.MsgTypeLink, `{"href":"https://zalo.me/g/abcxyz123","title":"Nhóm Dev Go","description":"120 thành viên"}`)
	vInv := cardPresentation(inviteMsg, inviteMsg.Details(), 380)
	if vInv == nil || !vInv.isGroupInvite || vInv.action != "group_invite" || vInv.cta != "Tham gia nhóm" {
		t.Fatalf("F-043 group invite failed: %+v", vInv)
	}
	badLink := syntheticCard(model.MsgTypeLink, `{"href":"javascript:alert(1)","title":"Bad"}`)
	if v := cardPresentation(badLink, badLink.Details(), 380); v.state != cardStateError || v.action != "" {
		t.Fatalf("F-043 javascript URL must be rejected: %+v", v)
	}

	// F-044: Contact card (User, OA, missing UID).
	contactUser := syntheticCard(model.MsgTypeContact, `{"action":"recommened.user","params":"8490123456","title":"Nguyễn An","phone":"0901234567"}`)
	vCU := cardPresentation(contactUser, contactUser.Details(), 360)
	if vCU == nil || !vCU.frameless || vCU.w != 306 || vCU.h != 175 || vCU.action != "contact" {
		t.Fatalf("F-044 user contact failed: %+v", vCU)
	}
	contactOA := syntheticCard(model.MsgTypeContact, `{"action":"recommened.oa","params":"998877","title":"Zalo Cloud OA"}`)
	vCOA := cardPresentation(contactOA, contactOA.Details(), 360)
	if vCOA == nil || vCOA.card.Contact == nil || !vCOA.card.Contact.IsOA || vCOA.badge != "Official Account" {
		t.Fatalf("F-044 OA contact failed: %+v", vCOA)
	}
	contactBad := syntheticCard(model.MsgTypeContact, `{"action":"recommened.user","title":"Thiếu UID"}`)
	if v := cardPresentation(contactBad, contactBad.Details(), 360); v.state != cardStateError || v.action != "" {
		t.Fatalf("F-044 missing-UID contact should error: %+v", v)
	}

	// F-045: Location card + missing coords error.
	locMsg := syntheticCard(model.MsgTypeLocation, `{"title":"Hồ Hoàn Kiếm","address":"Hoàn Kiếm, Hà Nội","params":"{\"latitude\":21.02851,\"longitude\":105.85420}"}`)
	vLoc := cardPresentation(locMsg, locMsg.Details(), 360)
	if vLoc == nil || vLoc.w != 240 || vLoc.mediaH != 135 || vLoc.action != "location" || !strings.Contains(vLoc.badge, "21.02851") {
		t.Fatalf("F-045 location failed: %+v", vLoc)
	}
	locErr := syntheticCard(model.MsgTypeLocation, `{"title":"Thiếu tọa độ"}`)
	if v := cardPresentation(locErr, locErr.Details(), 360); v.state != cardStateError || v.action != "" {
		t.Fatalf("F-045 missing-coords location should error: %+v", v)
	}

	// F-046: Poll card (open, closed/expired, >3 options, missing pollId).
	pollOpen := syntheticCard(inbox.MsgTypePoll, fmt.Sprintf(`{"params":"{\"poll_id\":901,\"question\":\"Đi đâu cuối tuần?\",\"allow_multi_choices\":true,\"is_anonymous\":true,\"expired_time\":%d,\"options\":[{\"option_id\":1,\"content\":\"Đà Lạt\",\"votes\":5},{\"option_id\":2,\"content\":\"Phú Quốc\",\"votes\":3},{\"option_id\":3,\"content\":\"Sa Pa\",\"votes\":2},{\"option_id\":4,\"content\":\"Nha Trang\",\"votes\":1}]}"}`, futureMS))
	vPoll := cardPresentation(pollOpen, pollOpen.Details(), 420)
	if vPoll == nil || !vPoll.centered || !vPoll.frameless || !vPoll.noStamp || vPoll.action != "poll" || vPoll.cta != "Bình chọn" || vPoll.card.Poll == nil || len(vPoll.card.Poll.Options) != 4 {
		t.Fatalf("F-046 open poll failed: %+v", vPoll)
	}
	pollExpired := syntheticCard(inbox.MsgTypePoll, fmt.Sprintf(`{"params":"{\"poll_id\":902,\"question\":\"Kèo cũ\",\"expired_time\":%d,\"options\":[{\"option_id\":1,\"content\":\"A\",\"votes\":2}]}"}`, pastMS))
	if v := cardPresentation(pollExpired, pollExpired.Details(), 420); v.badge != "Đã kết thúc" || v.cta != "Xem lựa chọn" {
		t.Fatalf("F-046 expired poll failed: %+v", v)
	}
	pollErr := syntheticCard(inbox.MsgTypePoll, `{"params":"{\"question\":\"Thiếu ID\"}"}`)
	if v := cardPresentation(pollErr, pollErr.Details(), 420); v.state != cardStateError || v.action != "" {
		t.Fatalf("F-046 missing-pollId should error: %+v", v)
	}

	// F-047: Reminder card (repeat, creator, Accept/Decline response, missing topicId).
	remMsg := syntheticCard(inbox.MsgTypeReminder, fmt.Sprintf(`{"title":"Họp sprint","reminderId":"771","startTime":%d,"repeat":2,"creatorName":"Minh","acceptCount":4,"declineCount":1}`, futureMS))
	vRem := cardPresentation(remMsg, remMsg.Details(), 420)
	if vRem == nil || !vRem.centered || vRem.action != "reminder" || vRem.badge != "Hằng tuần" {
		t.Fatalf("F-047 reminder failed: %+v", vRem)
	}
	if !respondReminderCard(remMsg, vRem.card, 1) || reminderResponses["771"] != "accept" {
		t.Fatalf("F-047 accept response failed: %+v", reminderResponses)
	}
	if !respondReminderCard(remMsg, vRem.card, 2) || reminderResponses["771"] != "decline" {
		t.Fatalf("F-047 decline response failed: %+v", reminderResponses)
	}
	remErr := syntheticCard(inbox.MsgTypeReminder, `{"title":"Thiếu mã"}`)
	if v := cardPresentation(remErr, remErr.Details(), 420); v.state != cardStateError || v.action != "" {
		t.Fatalf("F-047 missing-topicId reminder should error: %+v", v)
	}

	// F-048: Group note & pin/unpin notice.
	noteMsg := syntheticCard(inbox.MsgTypeNotePin, `{"title":"Nội quy nhóm","creatorName":"Trưởng nhóm","topicId":"551"}`)
	vNote := cardPresentation(noteMsg, noteMsg.Details(), 380)
	if vNote == nil || vNote.action != "note_detail" || vNote.badge != "Ghi chú" {
		t.Fatalf("F-048 note failed: %+v", vNote)
	}
	pinMsg := syntheticCard(inbox.MsgTypePinEvent, `{"title":"Lịch họp sáng mai","creatorName":"Lan","targetMsgId":"88001","action":"pin"}`)
	vPin := cardPresentation(pinMsg, pinMsg.Details(), 380)
	if vPin == nil || !vPin.centered || vPin.action != "note_pin_jump" || vPin.cta != "Xem" {
		t.Fatalf("F-048 pin notice failed: %+v", vPin)
	}

	// F-049: Product card.
	prodMsg := syntheticCard(inbox.MsgTypeProduct, `{"title":"Bàn phím cơ","price":"1250000","description":"Switch tactile","productId":"p1","catalogId":"c1","thumb":"https://t-zalo.zadn.vn/kb.jpg"}`)
	vProd := cardPresentation(prodMsg, prodMsg.Details(), 360)
	if vProd == nil || vProd.action != "product" || vProd.badge != "1.250.000 ₫" {
		t.Fatalf("F-049 product failed: %+v", vProd)
	}

	// F-050: Bank transfer card (read-only/copy-only; NEVER auto-transfer).
	bankMsg := syntheticCard(inbox.MsgTypeTransfer, `{"bankName":"Vietcombank","binBank":"970436","numAccBank":"0011002233445","nameAccBank":"NGUYEN VAN A","amount":"500000","note":"Tien com trua"}`)
	vBank := cardPresentation(bankMsg, bankMsg.Details(), 360)
	if vBank == nil || vBank.badge != "Vietcombank" || vBank.subtitle != "0011002233445" || vBank.action != "transfer_detail" {
		t.Fatalf("F-050 transfer card failed: %+v", vBank)
	}
	transferCardSheet(bankMsg, vBank.card)
	if !bizOverlayOpen() || bizModals.kind != bizModalTransferDetail || bizModals.trCard.AccountNumber != "0011002233445" {
		t.Fatalf("F-050 consolidated transfer detail modal did not open: open=%v kind=%v card=%+v", bizOverlayOpen(), bizModals.kind, bizModals.trCard)
	}
	if qr := buildVietQRPayload(bizModals.trCard); !strings.Contains(qr, "970436") || !strings.Contains(qr, "0011002233445") {
		t.Fatalf("F-050 transfer detail modal missing valid VietQR payload: %q", qr)
	}
	closeBizModals()

	// F-051: Forward bundle card.
	fwdMsg := syntheticCard(inbox.MsgTypeForward, `{"title":"Lịch sử trao đổi","sourceName":"Dự án Zalo","count":4,"items":[{"authorName":"An","text":"Chốt thiết kế"},{"authorName":"Bình","text":"Ok triển khai"}]}`)
	vFwd := cardPresentation(fwdMsg, fwdMsg.Details(), 360)
	if vFwd == nil || vFwd.action != "forward_bundle" || vFwd.badge != "4 tin nhắn" || !strings.Contains(vFwd.cta, "4") {
		t.Fatalf("F-051 forward bundle failed: %+v", vFwd)
	}
	forwardBundleSheet(fwdMsg, vFwd.card)
	if sheet == nil || len(sheet.rows) < 3 {
		t.Fatalf("F-051 forward bundle sheet missing preview items: %+v", sheet)
	}
	dismissSheet()

	// F-052: Group system event (add, leave, rename, disband).
	sysAdd := syntheticCard(inbox.MsgTypeGroupEvent, `{"action":"add_member","actorName":"Hùng","targets":[{"uid":"2","name":"Mai"}]}`)
	vSys := cardPresentation(sysAdd, sysAdd.Details(), 420)
	if vSys == nil || !vSys.centered || !vSys.frameless || !vSys.noStamp || vSys.action != "" || !strings.Contains(vSys.title, "Hùng đã thêm Mai") {
		t.Fatalf("F-052 group add system event failed: %+v", vSys)
	}
	sysDisband := syntheticCard(inbox.MsgTypeDisbandGroup, `{"action":"disband"}`)
	if v := cardPresentation(sysDisband, sysDisband.Details(), 420); v == nil || v.title != "Nhóm đã bị giải tán" {
		t.Fatalf("F-052 group disband failed: %+v", v)
	}

	// F-053: Call log card (missed video, outgoing audio w/ duration, incoming, group).
	callMissed := syntheticCard(inbox.MsgTypeCall, `{"callType":"video","direction":"incoming","missed":true,"isEnableCallback":true}`)
	vCallM := cardPresentation(callMissed, callMissed.Details(), 320)
	if vCallM == nil || vCallM.title != "Bạn bị nhỡ" || vCallM.subtitle != "Cuộc gọi video" || vCallM.action != "call_redial" || vCallM.cta != "GỌI LẠI" {
		t.Fatalf("F-053 missed video call failed: %+v", vCallM)
	}
	callOut := syntheticCard(inbox.MsgTypeCall, `{"callType":"audio","direction":"outgoing","durationSec":135}`)
	vCallO := cardPresentation(callOut, callOut.Details(), 320)
	if vCallO == nil || vCallO.title != "Cuộc gọi thoại đi" || vCallO.subtitle != "2 phút 15 giây" || vCallO.w < pcCallMsgMinW {
		t.Fatalf("F-053 outgoing call failed: %+v", vCallO)
	}

	// F-054: OA / Zinstant interactive template + unsupported fallback.
	oaMsg := syntheticCard(inbox.MsgTypeOA, `{"title":"Xác nhận đơn hàng","subtitle":"Đơn #DH-992 đang giao","rows":[{"key":"Mã đơn","value":"DH-992"},{"key":"Tổng tiền","value":"320.000 ₫"}],"actions":[{"label":"Theo dõi đơn","url":"https://shop.example.com/track/992"},{"label":"Liên hệ CSKH","type":"oa.query"}]}`)
	vOA := cardPresentation(oaMsg, oaMsg.Details(), 400)
	if vOA == nil || vOA.templateUnsupported || vOA.w != 360 || len(vOA.templateRows) != 2 || vOA.cta != "Theo dõi đơn" {
		t.Fatalf("F-054 OA template failed: %+v", vOA)
	}
	zinstEmpty := syntheticCard(inbox.MsgTypeZinstant, `{}`)
	vZEmpty := cardPresentation(zinstEmpty, zinstEmpty.Details(), 400)
	if vZEmpty == nil || !vZEmpty.templateUnsupported || vZEmpty.w != 300 || vZEmpty.title != "Tải nội dung không thành công" || vZEmpty.cta != "Thử lại" {
		t.Fatalf("F-054 unsupported Zinstant fallback failed: %+v", vZEmpty)
	}

	// F-055: Recalled tombstone via wire MsgTypeUndo & MsgTypeDeleteAll.
	undoMsg := syntheticCard(model.MsgTypeUndo, `{"href":"https://secret.example.com/file.pdf","title":"Bí mật"}`)
	vUndo := cardPresentation(undoMsg, undoMsg.Details(), 320)
	if vUndo == nil || !vUndo.recalled || vUndo.action != "" || vUndo.card.URL != "" || vUndo.title != "Tin nhắn đã được thu hồi" || activateMessageCard(undoMsg) {
		t.Fatalf("F-055 undo tombstone failed: %+v", vUndo)
	}

	// F-056: Expired TTL tombstone + unknown card with bounded raw fallback & PayloadOmitted.
	expMsg := syntheticCard(model.MsgTypeFile, `{"title":"Tệp hết hạn","href":"https://f-zalo.zadn.vn/old.pdf"}`)
	expMsg.Expires = pastMS
	vExp := cardPresentation(expMsg, expMsg.Details(), 320)
	if vExp == nil || !vExp.expired || !vExp.recalled || vExp.action != "" || vExp.card.URL != "" || vExp.title != "Tin nhắn đã hết hạn" || activateMessageCard(expMsg) {
		t.Fatalf("F-056 expired TTL tombstone failed: %+v", vExp)
	}
	hugeRaw := `{"custom_type":"x","blob":"` + strings.Repeat("Z", 5000) + `"}`
	unkMsg := syntheticCard("future.experimental", hugeRaw)
	vUnk := cardPresentation(unkMsg, unkMsg.Details(), 340)
	if vUnk == nil || vUnk.action != "details" || vUnk.title != "Tin nhắn chưa hỗ trợ ở phiên bản hiện tại" || len([]rune(vUnk.subtitle)) > rawFallbackInlineMax+2 || strings.Contains(vUnk.subtitle, "custom_type") || strings.Contains(vUnk.subtitle, "ZZZZ") {
		t.Fatalf("F-056 unknown card fallback not bounded: len=%d view=%+v", len([]rune(vUnk.subtitle)), vUnk)
	}
	omittedExtra := inbox.Extra{Version: 1, Type: "future.oversized", PayloadOmitted: true}
	omittedMsg := inbox.Message{ID: "om1", Extra: omittedExtra.Encode()}
	if v := cardPresentation(omittedMsg, omittedMsg.Details(), 340); v == nil || !strings.Contains(v.subtitle, "vượt giới hạn") {
		t.Fatalf("F-056 PayloadOmitted message missing clear fallback: %+v", v)
	}
}

func TestAlbumLayoutExactZaloPCAndPerPhotoHits(t *testing.T) {
	resetCardEphemeralState()
	defer resetCardEphemeralState()

	counts := []int{1, 2, 3, 4, 5, 7, 10, 11, 12, 15}
	widths := []int{450, 320, 220}
	aspectPairs := [][2]int{
		{1200, 800}, {600, 1000}, {800, 800}, {2400, 400}, // >4.0 panoramic
		{200, 1200}, // <0.32 tall strip
		{1080, 1920}, {1600, 900},
	}

	for _, maxW := range widths {
		for _, n := range counts {
			for _, own := range []bool{false, true} {
				msgs := make([]inbox.Message, n)
				for i := 0; i < n; i++ {
					ap := aspectPairs[i%len(aspectPairs)]
					msgs[i] = syntheticAlbumPhoto(
						fmt.Sprintf("p%d", i+1), "alb-1", i, n, ap[0], ap[1],
						own, "", i%4 == 3, i == 0,
					)
				}
				v := albumPresentation(msgs, n, maxW)
				if v == nil {
					t.Fatalf("albumPresentation nil for n=%d maxW=%d", n, maxW)
				}
				wantShown := min(n, albumMaxVisibleTiles)
				if len(v.albumTiles) != wantShown {
					t.Fatalf("n=%d maxW=%d: got %d tiles, want %d", n, maxW, len(v.albumTiles), wantShown)
				}
				if v.w > maxW {
					t.Fatalf("n=%d maxW=%d: album width %d exceeds maxW", n, maxW, v.w)
				}
				// Verify every tile stays within bounds and NO two tiles overlap.
				for i, a := range v.albumTiles {
					if a.w <= 0 || a.h <= 0 || a.x < 0 || a.y < 0 || a.x+a.w > v.w+2 || a.y+a.h > v.h+2 {
						t.Fatalf("n=%d maxW=%d tile %d out of bounds: tile=%+v view=%dx%d", n, maxW, i, a, v.w, v.h)
					}
					for j := i + 1; j < len(v.albumTiles); j++ {
						b := v.albumTiles[j]
						overlapX := a.x < b.x+b.w && b.x < a.x+a.w
						overlapY := a.y < b.y+b.h && b.y < a.y+a.h
						if overlapX && overlapY {
							t.Fatalf("n=%d maxW=%d tiles %d and %d overlap: a=%+v b=%+v", n, maxW, i, j, a, b)
						}
					}
				}
				// Verify +N overflow badge strictly on last visible tile when total > shown.
				last := v.albumTiles[len(v.albumTiles)-1]
				wantMore := max(0, n-albumMaxVisibleTiles)
				if last.moreCount != wantMore {
					t.Fatalf("n=%d: last tile moreCount=%d, want %d", n, last.moreCount, wantMore)
				}
				for i := 0; i < len(v.albumTiles)-1; i++ {
					if v.albumTiles[i].moreCount != 0 {
						t.Fatalf("n=%d: non-last tile %d has moreCount=%d", n, i, v.albumTiles[i].moreCount)
					}
				}
			}
		}
	}

	// Verify N > 10 outgoing square grid right-aligns the final incomplete row (GzlV alignRightLastRowOfSquareLayout).
	inMsgs := make([]inbox.Message, 11)
	outMsgs := make([]inbox.Message, 11)
	for i := 0; i < 11; i++ {
		inMsgs[i] = syntheticAlbumPhoto(fmt.Sprintf("in%d", i), "alb-sq", i, 11, 800, 600, false, "", false, false)
		outMsgs[i] = syntheticAlbumPhoto(fmt.Sprintf("out%d", i), "alb-sq", i, 11, 800, 600, true, "", false, false)
	}
	vIn := albumPresentation(inMsgs, 11, 450)
	vOut := albumPresentation(outMsgs, 11, 450)
	if vOut.albumTiles[8].x <= vIn.albumTiles[8].x {
		t.Fatalf("expected outgoing 11-tile square album last row to right-align: in.x=%d out.x=%d", vIn.albumTiles[8].x, vOut.albumTiles[8].x)
	}
	if vIn.albumTiles[0].w != albumSquareTileSize || vIn.albumTiles[0].h != albumSquareTileSize {
		t.Fatalf("expected 90x90 square tiles for N=11, got %dx%d", vIn.albumTiles[0].w, vIn.albumTiles[0].h)
	}

	// Verify partial recalled photo inside an album is marked recalled cleanly.
	inMsgs[2].Recalled = true
	vPart := albumPresentation(inMsgs[:4], 4, 420)
	if !vPart.albumTiles[2].recalled || vPart.albumTiles[0].recalled {
		t.Fatalf("partial recalled tile flag wrong: tile2=%v tile0=%v", vPart.albumTiles[2].recalled, vPart.albumTiles[0].recalled)
	}
}

func TestMessageInfoSnapshotReceiptsTTLAndReactors(t *testing.T) {
	nowMS := time.Date(2026, 12, 18, 10, 30, 0, 0, time.Local).UnixMilli()
	sentMS := nowMS - 15*60*1000
	expActiveMS := nowMS + (2*60+25)*60*1000 // 2h 25m remaining

	// Verify receipt tracking upgrades delivered -> readByPeer and never downgrades.
	var act activityState
	act.trackReceipt(activityEvent{id: "42", mid: "9001", kind: delivered, peers: []model.ID{"101", "102", "103", "999"}})
	act.trackReceipt(activityEvent{id: "42", mid: "9001", kind: readByPeer, peers: []model.ID{"102", "101"}})
	act.trackReceipt(activityEvent{id: "42", mid: "9001", kind: delivered, peers: []model.ID{"101"}}) // must NOT downgrade 101

	detail := act.byMessage[receiptKey{"42", "9001"}]
	m := syntheticCard(model.MsgTypeFile, `{"title":"spec.pdf","href":"https://f-zalo.zadn.vn/spec.pdf"}`)
	m.ID = "9001"
	m.At = sentMS
	m.Expires = expActiveMS
	m.Self = true
	m.Quote = "Tin gốc"
	ex := m.Details()
	ex.QuoteID = "8999"
	m.Extra = ex.Encode()

	reactors := []inbox.Reactor{
		{User: "201", Emoji: "❤️", When: nowMS - 3000},
		{User: "202", Emoji: "👍", When: nowMS - 2000},
		{User: "203", Emoji: "❤️", When: nowMS - 1000},
		{User: "204", Emoji: "❤️", When: nowMS - 500},
		{User: "205", Emoji: "👍", When: nowMS - 400},
		{User: "206", Emoji: "😂", When: nowMS - 300},
	}

	snap := buildMessageInfoSnapshot(m, "42", "Nhóm sản phẩm", "999", nowMS, "", detail, reactors)
	if snap.sentExact != time.UnixMilli(sentMS).Format("15:04:05 · 02/01/2006") {
		t.Fatalf("sentExact mismatch: %q", snap.sentExact)
	}
	if snap.expiresExact != time.UnixMilli(expActiveMS).Format("15:04:05 · 02/01/2006") || snap.ttlRemaining != "Còn 2 giờ 25 phút" {
		t.Fatalf("TTL mismatch: exact=%q rem=%q", snap.expiresExact, snap.ttlRemaining)
	}
	if snap.deliveryLabel != "Đã xem" {
		t.Fatalf("deliveryLabel = %q, want Đã xem", snap.deliveryLabel)
	}
	// Self UID "999" must be excluded; 101 & 102 in seenPeers; 103 in deliveredOnly.
	if len(snap.seenPeers) != 2 || snap.seenPeers[0].uid != "101" || snap.seenPeers[1].uid != "102" {
		t.Fatalf("seenPeers mismatch: %+v", snap.seenPeers)
	}
	if len(snap.deliveredOnly) != 1 || snap.deliveredOnly[0].uid != "103" {
		t.Fatalf("deliveredOnly mismatch: %+v", snap.deliveredOnly)
	}
	// Per-emoji reactor groups sorted by count desc: ❤️ 3, 👍 2, 😂 1.
	if snap.totalReactors != 6 || len(snap.reactorGroups) != 3 {
		t.Fatalf("reactor groups mismatch: total=%d groups=%+v", snap.totalReactors, snap.reactorGroups)
	}
	if snap.reactorGroups[0].emoji != "❤️" || snap.reactorGroups[0].count != 3 ||
		snap.reactorGroups[1].emoji != "👍" || snap.reactorGroups[1].count != 2 ||
		snap.reactorGroups[2].emoji != "😂" || snap.reactorGroups[2].count != 1 {
		t.Fatalf("unexpected reactor sort order: %+v", snap.reactorGroups)
	}
	if got := formatReactorBreakdown(snap.reactorGroups); got != "❤️ 3 · 👍 2 · 😂 1" {
		t.Fatalf("breakdown = %q", got)
	}

	// TTL remaining edge cases.
	if formatTTLRemaining(-1) != "Đã hết hạn" || formatTTLRemaining(30*1000) != "Còn dưới 1 phút" ||
		formatTTLRemaining(12*60*1000) != "Còn 12 phút" || formatTTLRemaining(26*3600*1000) != "Còn 1 ngày 2 giờ" {
		t.Fatal("formatTTLRemaining edge cases failed")
	}

	// Expired & Recalled messages must wipe excerpt, quote, attachment, and reactors.
	mExpired := m
	mExpired.Expires = nowMS - 5000
	snapExp := buildMessageInfoSnapshot(mExpired, "42", "Nhóm sản phẩm", "999", nowMS, "", detail, reactors)
	if !snapExp.expired || snapExp.ttlRemaining != "Đã hết hạn" || snapExp.hasQuote || snapExp.hasAttachment || snapExp.totalReactors != 0 || snapExp.excerpt != "Tin nhắn đã hết hạn" {
		t.Fatalf("expired snapshot leaked metadata: %+v", snapExp)
	}
	mRecalled := m
	mRecalled.Recalled = true
	snapRec := buildMessageInfoSnapshot(mRecalled, "42", "Nhóm sản phẩm", "999", nowMS, "", detail, reactors)
	if !snapRec.recalled || snapRec.hasQuote || snapRec.hasAttachment || snapRec.totalReactors != 0 || snapRec.excerpt != "Tin nhắn đã được thu hồi" {
		t.Fatalf("recalled snapshot leaked metadata: %+v", snapRec)
	}

	// End-to-end Message Info & per-emoji Reactor sheets using inbox.Store.
	testSocialState(t)
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("42", "Nhóm sản phẩm", 5)
	installGroups(s, 1)
	live = true
	liveNowMS := time.Now().UnixMilli()
	evMsg := model.Message{
		MsgID:       "9001",
		CliMsgID:    "c9001",
		UIDFrom:     "100",
		SenderName:  "An",
		TimestampMS: liveNowMS - 15*60*1000,
		TTL:         int64((2*60 + 25) * 60 * 1000),
		MsgType:     model.MsgTypeText,
		Content:     "Chào cả nhóm",
	}
	s.Add(event.GroupMessage{GroupID: "42", Message: evMsg})
	s.ReactBy("42", "9001", "201", "❤️", time.UnixMilli(liveNowMS-2000))
	s.ReactBy("42", "9001", "202", "❤️", time.UnixMilli(liveNowMS-1000))
	s.ReactBy("42", "9001", "203", "👍", time.UnixMilli(liveNowMS-500))
	groups.refresh()

	msg := groups.page[0]
	messageInfo(msg)
	if sheet == nil || sheet.title != "Thông tin tin nhắn" {
		t.Fatalf("messageInfo sheet failed to open: %+v", sheet)
	}
	foundSent, foundReactSummary := false, false
	for _, r := range sheet.rows {
		if r.title == "Thời gian gửi" && strings.Contains(r.detail, ":") {
			foundSent = true
		}
		if r.title == "Cảm xúc (3)" && strings.Contains(r.detail, "❤️ 2") && strings.Contains(r.detail, "👍 1") {
			foundReactSummary = true
		}
	}
	if !foundSent || !foundReactSummary {
		t.Fatalf("messageInfo rows missing sent/react breakdown: %+v", sheet.rows)
	}
	dismissSheet()

	showReactors(msg)
	if sheet == nil || sheet.title != "Cảm xúc (3)" || len(sheet.rows) != 3 {
		t.Fatalf("showReactors multi-emoji sheet mismatch: title=%v rows=%d", sheet, len(sheet.rows))
	}
	dismissSheet()

	showReactorsByEmoji(msg, "❤️", nil)
	if sheet == nil || sheet.title != "Cảm xúc ❤️ (2)" || len(sheet.rows) != 2 {
		t.Fatalf("showReactorsByEmoji mismatch: title=%v rows=%d", sheet, len(sheet.rows))
	}
	dismissSheet()

	// Recalled message must not open reactor sheet.
	msg.Recalled = true
	showReactors(msg)
	if sheet != nil {
		t.Fatalf("showReactors opened sheet for recalled message: %+v", sheet)
	}
}

func TestTypedCardEncryptedArchiveReopen(t *testing.T) {
	root := t.TempDir()
	a, err := openArchive(root, "700")
	if err != nil {
		t.Fatal(err)
	}
	m := syntheticCard(model.MsgTypeContact, `{"action":"recommened.user","params":"90071992547409931234","title":"Liên hệ thử","future":"`+strings.Repeat("x", 20000)+`"}`)
	a.Put("42", m)
	if err = a.close(); err != nil {
		t.Fatal(err)
	}
	a, err = openArchive(root, "700")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	page, err := a.page(t.Context(), "42", inbox.Message{})
	if err != nil || len(page) != 1 || page[0].Extra != m.Extra || page[0].Card().ContactID != "90071992547409931234" {
		t.Fatal("typed payload lost across reopen", err)
	}
	if !canQuote(page[0]) || page[0].QuoteRef().CliMsgType != 17 {
		t.Fatal("media quote lost type")
	}
}

func TestTypedCardsSDLBoundsAndClick(t *testing.T) {
	if os.Getenv("TEST_GPU") == "" {
		t.Skip("SDL scenario")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	initSDL(true)
	defer shutdown()
	testSocialState(t)
	resetCardEphemeralState()
	defer resetCardEphemeralState()
	oldW, oldH, oldCompact := W, H, compactShowChat
	defer func() { W, H, compactShowChat = oldW, oldH, oldCompact }()
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("42", "Nhóm thử", 3)
	installGroups(s, 1)
	live, infoOpen = true, false
	m := model.Message{MsgID: "11", CliMsgID: "12", UIDFrom: "13", SenderName: "Người gửi", TimestampMS: time.Now().UnixMilli(), MsgType: model.MsgTypeContact, RawContent: json.RawMessage(`{"action":"recommened.user","params":"24","title":"Tên danh thiếp thử"}`)}
	s.Add(event.GroupMessage{GroupID: "42", Message: m})
	groups.refresh()
	for _, w := range []int{800, 1200} {
		W, H = w, 750
		compactShowChat = isCompactLayout(w)
		scene()
		if len(hits) != 1 {
			t.Fatal("card absent from chat")
		}
		h := hits[0]
		if h.x < chatLeft() || h.x+h.w > split() || h.h < 100 {
			t.Fatal("card outside chat bounds")
		}
		if !desktopClick(h.x+h.w/2, h.y+h.h/2) || sheet == nil || sheet.title != "Danh thiếp" {
			t.Fatal("contact click not wired")
		}
		if len(sheet.rows) < 2 || sheet.rows[0].title != "Tên danh thiếp thử" || sheet.rows[1].title != "Nhắn tin" {
			t.Fatal("contact identity/actions lost")
		}
		dismissSheet()
	}
}

func TestMessageCardThemesAndSDLAll24RenderAndSubHits(t *testing.T) {
	if os.Getenv("TEST_GPU") == "" {
		t.Skip("SDL scenario")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	initSDL(true)
	defer shutdown()
	testSocialState(t)
	resetCardEphemeralState()
	defer resetCardEphemeralState()

	oldTheme := theme
	defer func() { theme = oldTheme }()

	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("42", "Nhóm 24 thẻ", 4)
	installGroups(s, 1)
	live = true

	nowMS := time.Now().UnixMilli()
	futureMS := nowMS + 4*3600*1000
	pastMS := nowMS - 3600*1000

	// Build fixtures covering EVERY card type F-035..F-056.
	cardFixtures := []struct {
		name string
		msg  inbox.Message
	}{
		{"F-035-photo-hd", syntheticCard(model.MsgTypePhoto, `{"href":"https://f-zalo.zadn.vn/a.jpg","thumb":"https://t-zalo.zadn.vn/a.jpg","hdUrl":"https://hd-zalo.zadn.vn/a.jpg","description":"Chú thích ảnh","width":1000,"height":700}`)},
		{"F-035-photo-err", syntheticCard(model.MsgTypePhoto, `{"description":"Ảnh lỗi"}`)},
		{"F-036-album-group", syntheticCard(inbox.MsgTypePhotoGroup, `{"total":5,"items":[{"href":"https://f-zalo.zadn.vn/1.jpg","thumb":"https://t-zalo.zadn.vn/1.jpg","width":800,"height":600},{"href":"https://f-zalo.zadn.vn/2.jpg","thumb":"https://t-zalo.zadn.vn/2.jpg","width":600,"height":800},{"href":"https://f-zalo.zadn.vn/3.jpg","thumb":"https://t-zalo.zadn.vn/3.jpg","width":900,"height":600}]}`)},
		{"F-037-video", syntheticCard(model.MsgTypeVideo, `{"href":"https://v-zalo.zadn.vn/v.mp4","thumb":"https://t-zalo.zadn.vn/v.jpg","duration":95000,"width":1280,"height":720,"description":"Clip"}`)},
		{"F-037-video-err", syntheticCard(model.MsgTypeVideo, `{}`)},
		{"F-038-gif", syntheticCard(model.MsgTypeGIF, `{"href":"https://g-zalo.zadn.vn/a.gif","thumb":"https://t-zalo.zadn.vn/a.jpg","width":300,"height":220}`)},
		{"F-039-sticker-static", syntheticCard(model.MsgTypeSticker, `{"id":10,"catId":20,"type":1,"stickerUrl":"https://s-zalo.zadn.vn/10.png"}`)},
		{"F-040-sticker-anim", syntheticCard(model.MsgTypeSticker, `{"id":11,"catId":20,"type":7,"stickerSpriteUrl":"https://s-zalo.zadn.vn/11.png","totalFrames":8,"duration":100,"soundUrl":"https://s-zalo.zadn.vn/11.mp3"}`)},
		{"F-041-voice", syntheticCard(model.MsgTypeVoice, `{"href":"https://a-zalo.zadn.vn/v.aac","duration":32000,"waveform":[12,35,60,90,40,70,25]}`)},
		{"F-042-file", syntheticCard(model.MsgTypeFile, `{"title":"tai-lieu.pdf","href":"https://f-zalo.zadn.vn/tai-lieu.pdf","params":"{\"fileSize\":409600}"}`)},
		{"F-043-link", syntheticCard(model.MsgTypeLink, `{"href":"https://golang.org/doc","title":"Go Docs","description":"Ngôn ngữ Go"}`)},
		{"F-043-group-invite", syntheticCard(model.MsgTypeLink, `{"href":"https://zalo.me/g/gochat","title":"Nhóm Go"}`)},
		{"F-044-contact-user", syntheticCard(model.MsgTypeContact, `{"action":"recommened.user","params":"301","title":"Trần Bình","phone":"0912345678"}`)},
		{"F-044-contact-oa", syntheticCard(model.MsgTypeContact, `{"action":"recommened.oa","params":"302","title":"Zalo Official"}`)},
		{"F-045-location", syntheticCard(model.MsgTypeLocation, `{"title":"Quận 1","address":"TP.HCM","params":"{\"latitude\":10.7769,\"longitude\":106.7009}"}`)},
		{"F-046-poll", syntheticCard(inbox.MsgTypePoll, fmt.Sprintf(`{"params":"{\"poll_id\":88,\"question\":\"Chọn ngày họp\",\"expired_time\":%d,\"options\":[{\"option_id\":1,\"content\":\"Thứ 2\",\"votes\":4},{\"option_id\":2,\"content\":\"Thứ 3\",\"votes\":2},{\"option_id\":3,\"content\":\"Thứ 4\",\"votes\":1},{\"option_id\":4,\"content\":\"Thứ 5\",\"votes\":0}]}"}`, futureMS))},
		{"F-047-reminder", syntheticCard(inbox.MsgTypeReminder, fmt.Sprintf(`{"title":"Demo khách hàng","reminderId":"404","startTime":%d,"repeat":1,"creatorName":"Hải","acceptCount":3,"declineCount":1}`, futureMS))},
		{"F-048-note", syntheticCard(inbox.MsgTypeNotePin, `{"title":"Ghi chú dự án","creatorName":"Hải","topicId":"501"}`)},
		{"F-048-pin", syntheticCard(inbox.MsgTypePinEvent, `{"title":"Tin quan trọng","creatorName":"Hải","targetMsgId":"11","action":"pin"}`)},
		{"F-049-product", syntheticCard(inbox.MsgTypeProduct, `{"title":"Tai nghe Bluetooth","price":"890000","description":"Pin 30 giờ","productId":"p9","catalogId":"c2"}`)},
		{"F-050-transfer", syntheticCard(inbox.MsgTypeTransfer, `{"bankName":"Techcombank","numAccBank":"190300112233","nameAccBank":"LE VAN C","amount":"250000","note":"Tra tien ca phe"}`)},
		{"F-051-forward", syntheticCard(inbox.MsgTypeForward, `{"title":"Tin chuyển tiếp","sourceName":"Team QA","count":3,"items":[{"authorName":"An","text":"Đã test xong"},{"authorName":"Bình","text":"Pass toàn bộ"}]}`)},
		{"F-052-system-event", syntheticCard(inbox.MsgTypeGroupEvent, `{"action":"rename","actorName":"Quản trị","groupName":"Nhóm mới"}`)},
		{"F-053-call-missed", syntheticCard(inbox.MsgTypeCall, `{"callType":"video","direction":"incoming","missed":true}`)},
		{"F-053-call-out", syntheticCard(inbox.MsgTypeCall, `{"callType":"audio","direction":"outgoing","durationSec":75}`)},
		{"F-054-oa", syntheticCard(inbox.MsgTypeOA, `{"title":"Thông báo lịch điện","subtitle":"Khu vực Q.1","rows":[{"key":"Ngày","value":"20/12"}],"actions":[{"label":"Xem chi tiết","url":"https://evn.example.com/1"},{"label":"Hỗ trợ","type":"query"}]}`)},
		{"F-054-zinstant-unsupported", syntheticCard(inbox.MsgTypeZinstant, `{}`)},
		{"F-055-recalled", syntheticCard(model.MsgTypeUndo, `{"title":"Đã xóa"}`)},
		{"F-056-expired", func() inbox.Message {
			em := syntheticCard(model.MsgTypeFile, `{"title":"old.zip","href":"https://f-zalo.zadn.vn/old.zip"}`)
			em.Expires = pastMS
			return em
		}()},
		{"F-056-unknown", syntheticCard("future.card.v9", `{"foo":"bar"}`)},
	}

	// Render EVERY card type in BOTH light (day) and dark (night) themes — catches any bad icon name or panic.
	cardSnapDir := strings.TrimSpace(os.Getenv("CARD_SNAP_DIR"))
	for _, th := range []struct {
		name     string
		fileName string
		pal      palette
	}{
		{"day", "cards-24-light.png", day},
		{"night", "cards-24-dark.png", night},
	} {
		theme = th.pal
		type placedCard struct {
			name string
			x, y int
			v    *cardView
		}
		var placed []placedCard
		colX := [2]int{20, 460}
		colY := [2]int{26, 26}
		for idx, fx := range cardFixtures {
			frame++
			resetCardHits()
			v := cardPresentation(fx.msg, fx.msg.Details(), 380)
			if v == nil {
				t.Fatalf("%s/%s: cardPresentation returned nil", th.name, fx.name)
			}
			v.preparePreview()
			v.draw(20, 20, v.w)
			if v.w <= 0 || v.h <= 0 || v.w > 380 {
				t.Fatalf("%s/%s: invalid bounds %dx%d (idx=%d)", th.name, fx.name, v.w, v.h, idx)
			}
			col := 0
			if colY[1] < colY[0] {
				col = 1
			}
			placed = append(placed, placedCard{name: fx.name, x: colX[col], y: colY[col], v: v})
			colY[col] += v.h + 34
		}
		if cardSnapDir != "" {
			if err := os.MkdirAll(cardSnapDir, 0o755); err != nil {
				t.Fatalf("mkdir CARD_SNAP_DIR: %v", err)
			}
			const canvasW = 900
			const bandH = 720
			totalH := max(colY[0], colY[1]) + 16
			W, H = canvasW, bandH
			api.SetWindowSize(win, int32(W), int32(H))
			full := image.NewRGBA(image.Rect(0, 0, canvasW, totalH))
			for bandY := 0; bandY < totalH; bandY += bandH {
				bh := min(bandH, totalH-bandY)
				frame++
				resetCardHits()
				fill(0, 0, canvasW, bh, th.pal.chat)
				for _, it := range placed {
					if it.y+it.v.h < bandY-18 || it.y-18 >= bandY+bh {
						continue
					}
					dy := it.y - bandY
					str(it.x, dy-10, 11, it.name, th.pal.sub, 1)
					if !it.v.frameless && !it.v.centered {
						bubble(it.x, dy, it.v.w, it.v.h, false)
					}
					it.v.draw(it.x, dy, it.v.w)
				}
				api.RenderPresent(renderer)
				area := rr(0, 0, canvasW, bh)
				bandPix := image.NewRGBA(image.Rect(0, 0, canvasW, bh))
				check(api.RenderReadPixels(renderer, &area, rgba32, &bandPix.Pix[0], int32(bandPix.Stride)))
				draw.Draw(full, image.Rect(0, bandY, canvasW, bandY+bh), bandPix, image.Point{}, draw.Src)
			}
			outPath := filepath.Join(cardSnapDir, th.fileName)
			f, err := os.Create(outPath)
			if err != nil {
				t.Fatalf("create %s: %v", outPath, err)
			}
			if err := png.Encode(f, full); err != nil {
				_ = f.Close()
				t.Fatalf("encode %s: %v", outPath, err)
			}
			if err := f.Close(); err != nil {
				t.Fatalf("close %s: %v", outPath, err)
			}
		}
	}

	// Render & hit-test F-033/F-034 textView (multiline expand/collapse + mention + inline URL).
	theme = day
	frame++
	resetCardHits()
	longRich := strings.Repeat("Dòng dài https://zalo.me/pc @Minh\n", 14)
	richEx := inbox.Extra{
		Version:  1,
		Type:     model.MsgTypeText,
		Urgency:  model.UrgencyImportant,
		Mentions: []model.Mention{{UID: "555", Offset: units("Dòng dài https://zalo.me/pc "), Length: 5}},
		Styles:   []model.StyleSpan{{Start: 0, Len: 8, Style: "b"}},
	}
	rm := inbox.Message{ID: "tv-hit", Text: longRich, Extra: richEx.Encode()}
	tv := textCardPresentation(rm, rm.Details(), 340)
	tv.draw(20, 20, tv.w)
	var expandHit, mentionHit, linkHit cardSubHit
	for _, h := range cardHits {
		switch h.action {
		case "expand_text":
			expandHit = h
		case "mention":
			mentionHit = h
		case "link":
			linkHit = h
		}
	}
	if expandHit.w == 0 || mentionHit.w == 0 || linkHit.w == 0 {
		t.Fatalf("missing textView sub-hits: expand=%+v mention=%+v link=%+v", expandHit, mentionHit, linkHit)
	}
	if !activateCardHit(expandHit.x+expandHit.w/2, expandHit.y+expandHit.h/2) || !isTextExpanded(messageStateKey(rm)) {
		t.Fatal("clicking Xem thêm did not expand text card")
	}
	if !activateCardHit(mentionHit.x+mentionHit.w/2, mentionHit.y+mentionHit.h/2) || sheet == nil || sheet.title != "Danh thiếp" {
		t.Fatalf("clicking @mention pill did not open contact sheet: %+v", sheet)
	}
	dismissSheet()

	// Per-photo album hit-testing: clicking EACH of 5 tiles hits that exact index & message ID.
	frame++
	resetCardHits()
	albMsgs := make([]inbox.Message, 5)
	for i := 0; i < 5; i++ {
		albMsgs[i] = syntheticAlbumPhoto(fmt.Sprintf("alb-%d", i), "g-hit", i, 5, 800+i*100, 600, false, "Album caption", i == 4, i == 0)
	}
	av := albumPresentation(albMsgs, 8, 420)
	av.draw(30, 30, av.w)
	for i, tile := range av.albumTiles {
		cx, cy := 30+tile.x+tile.w/2, 30+tile.y+tile.h/2
		h, ok := cardHitAt(cx, cy)
		if !ok || h.action != "album_photo" || h.index != i || h.msg.ID != albMsgs[i].ID {
			t.Fatalf("album tile %d hit mismatch at (%d,%d): ok=%v hit=%+v", i, cx, cy, ok, h)
		}
	}

	// Reminder card hit-testing: left button = Decline, right button = Accept.
	frame++
	resetCardHits()
	remM := syntheticCard(inbox.MsgTypeReminder, fmt.Sprintf(`{"title":"Họp","reminderId":"909","startTime":%d,"creatorName":"An"}`, futureMS))
	remV := cardPresentation(remM, remM.Details(), 400)
	remV.draw(20, 20, remV.w)
	var accH, decH cardSubHit
	for _, h := range cardHits {
		if h.action == "reminder_accept" {
			accH = h
		} else if h.action == "reminder_decline" {
			decH = h
		}
	}
	if accH.w == 0 || decH.w == 0 || decH.x >= accH.x {
		t.Fatalf("expected [Từ chối] left of [Tham gia]: dec=%+v acc=%+v", decH, accH)
	}
	if !activateCardHit(accH.x+accH.w/2, accH.y+accH.h/2) || reminderResponses["909"] != "accept" {
		t.Fatal("reminder accept sub-hit failed")
	}
	if !activateCardHit(decH.x+decH.w/2, decH.y+decH.h/2) || reminderResponses["909"] != "decline" {
		t.Fatal("reminder decline sub-hit failed")
	}

	// Bank transfer card hit-testing: left = copy STK (no auto-transfer), right = consolidated detail modal.
	frame++
	resetCardHits()
	trM := syntheticCard(inbox.MsgTypeTransfer, `{"bankName":"MB Bank","numAccBank":"0999888777","nameAccBank":"TRAN D"}`)
	trV := cardPresentation(trM, trM.Details(), 340)
	trV.draw(20, 20, trV.w)
	var cpH, dtH cardSubHit
	for _, h := range cardHits {
		if h.action == "transfer_copy" {
			cpH = h
		} else if h.action == "transfer_detail" {
			dtH = h
		}
	}
	if cpH.w == 0 || cpH.data != "0999888777" || dtH.w == 0 {
		t.Fatalf("transfer card sub-hits wrong: copy=%+v detail=%+v", cpH, dtH)
	}
	if !activateCardHit(dtH.x+dtH.w/2, dtH.y+dtH.h/2) || !bizOverlayOpen() || bizModals.kind != bizModalTransferDetail || bizModals.trCard.AccountNumber != "0999888777" {
		t.Fatalf("transfer detail sub-hit failed: open=%v kind=%v card=%+v", bizOverlayOpen(), bizModals.kind, bizModals.trCard)
	}
	closeBizModals()

	// Voice seek sub-hit updates progress cleanly.
	frame++
	resetCardHits()
	vcM := syntheticCard(model.MsgTypeVoice, `{"href":"https://a-zalo.zadn.vn/seek.aac","duration":20000}`)
	vcV := cardPresentation(vcM, vcM.Details(), 265)
	vcV.draw(20, 20, vcV.w)
	for _, h := range cardHits {
		if h.action == "voice_seek" {
			if !activateCardHit(h.x+h.w/2, h.y+h.h/2) || voicePlayback.progress < 0.4 || voicePlayback.progress > 0.6 {
				t.Fatalf("voice seek progress unexpected: %f", voicePlayback.progress)
			}
		}
	}

	// OA multi-CTA hit-testing.
	frame++
	resetCardHits()
	oaM := syntheticCard(inbox.MsgTypeOA, `{"title":"OA Test","actions":[{"label":"Mở web","url":"https://example.com/a"},{"label":"Chi tiết","type":"info"}]}`)
	oaV := cardPresentation(oaM, oaM.Details(), 360)
	oaV.draw(20, 20, oaV.w)
	oaHits := 0
	for _, h := range cardHits {
		if h.action == "oa_cta" {
			oaHits++
		}
	}
	if oaHits != 2 {
		t.Fatalf("expected 2 OA CTA hits, got %d", oaHits)
	}

	// Multi-select mode must suppress card sub-hit activation, and frame++ must invalidate stale hits.
	groups.selection = &messageSelection{thread: groups.rows[selected].ID, items: map[string]inbox.Message{}}
	if activateCardHit(oaV.w/2+20, 20+oaV.h-10) {
		t.Fatal("multi-select mode must block activateCardHit")
	}
	groups.selection = nil
	frame++
	if _, ok := cardHitAt(oaV.w/2+20, 20+oaV.h-10); ok {
		t.Fatal("stale card hits from previous frame were not invalidated")
	}
}
