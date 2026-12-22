package main

import (
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func makeRichCardMsg(id string, self bool, msgType model.MsgType, rawJSON string) inbox.Message {
	ex := inbox.Extra{
		Version: 1,
		Type:    msgType,
		Payload: json.RawMessage(rawJSON),
	}
	return inbox.Message{
		ID:     id,
		At:     time.Now().UnixMilli(),
		Self:   self,
		Sender: "Minh Anh",
		UID:    "1002",
		Extra:  ex.Encode(),
	}
}

func TestP6AContactCardGeometryCTAsQRAndAssets(t *testing.T) {
	requireLocalAsset(t, "pc/light.png")
	origGroups, origSelected := groups, selected
	defer func() { groups, selected = origGroups, origSelected }()
	groups = nil
	selected = 0

	// Verify official contact & verified assets decode/rasterize cleanly.
	for _, asset := range []string{"contact-card--user", "contact-card--OA", "Verified_24_Filled"} {
		img, ok := loadPCAssetRGBA(asset, 0, 0)
		if !ok || img == nil || img.Bounds().Dx() <= 0 || img.Bounds().Dy() <= 0 {
			t.Fatalf("official asset %q failed to load", asset)
		}
	}

	// CT-02: Contact card total height MUST be 135px header + 40px footer = 175px!
	userMsg := makeRichCardMsg("ct1", false, model.MsgTypeContact, `{"action":"recommened.user","params":"8490123456","title":"Nguyễn An","description":"{\"phone\":\"0901234567\",\"qrCodeUrl\":\"https://qr.zalo.me/u/8490123456\"}"}`)
	vUser := cardPresentation(userMsg, userMsg.Details(), 360)
	if vUser == nil || !vUser.frameless || !vUser.outsideStamp || vUser.w != 306 || vUser.h != 175 {
		t.Fatalf("CT-02 contact card geometry mismatch: got %+v (want 306x175 frameless)", vUser)
	}
	if vUser.card.Contact == nil || vUser.card.Contact.QRCodeURL != "https://qr.zalo.me/u/8490123456" {
		t.Fatalf("CT-04 contact QRCodeURL missing: %+v", vUser.card.Contact)
	}

	// OA Contact card preserves OAShortLink & OAVerified.
	oaMsg := makeRichCardMsg("ct2", false, model.MsgTypeContact, `{"action":"recommened.oa","params":"998877","title":"Zalo Cloud OA","description":"{\"oaShortLink\":\"zalo.me/zalocloud\",\"oaVerified\":true}"}`)
	vOA := cardPresentation(oaMsg, oaMsg.Details(), 360)
	if vOA == nil || vOA.h != 175 || vOA.subtitle != "zalo.me/zalocloud" || !vOA.card.Contact.IsOA || !vOA.card.Contact.OAVerified {
		t.Fatalf("CT-05 OA contact card mismatch: %+v %+v", vOA, vOA.card.Contact)
	}
}

func TestP6ACallCardUnifiedWithCallUIAndAll12SVGs(t *testing.T) {
	requireLocalAsset(t, "pc/light.png")
	// CL-02: Verify all 12 official assets/pc/call-*.svg rasterize cleanly.
	all12 := []string{
		"call-incoming-audio",
		"call-incoming-video",
		"call-incoming-missed-audio",
		"call-incoming-missed-audio-grayscale",
		"call-incoming-missed-video",
		"call-incoming-missed-video-grayscale",
		"call-outgoing-audio",
		"call-outgoing-video",
		"call-outgoing-missed-audio",
		"call-outgoing-missed-video",
		"call-rejected-audio",
		"call-rejected-video",
	}
	for _, name := range all12 {
		img, ok := loadPCAssetRGBA(name, 24, 24)
		if !ok || img == nil || img.Bounds().Dx() != 24 || img.Bounds().Dy() != 24 {
			t.Fatalf("CL-02 call SVG %q failed to rasterize at 24x24", name)
		}
	}

	// CL-01/03/05: Incoming missed video -> "Bạn bị nhỡ", "Cuộc gọi video", Danger=true, "GỌI LẠI".
	inMissed := makeRichCardMsg("cl1", false, inbox.MsgTypeCall, `{"action":"recommened.misscall","params":"{\"callType\":\"video\",\"direction\":\"incoming\",\"missed\":true,\"isEnableCallback\":1}"}`)
	vInM := cardPresentation(inMissed, inMissed.Details(), 320)
	rmInM := vInM.richMeta()
	if vInM == nil || vInM.title != "Bạn bị nhỡ" || vInM.subtitle != "Cuộc gọi video" || vInM.cta != "GỌI LẠI" || !rmInM.callPres.Danger || rmInM.callPres.AssetName != "call-incoming-missed-video" {
		t.Fatalf("CL-01/03 incoming missed mismatch: view=%+v pres=%+v", vInM, rmInM.callPres)
	}

	// CL-03: Outgoing missed call MUST NEVER be red (Danger=false)!
	outMissed := makeRichCardMsg("cl2", true, inbox.MsgTypeCall, `{"action":"recommened.misscall","params":"{\"callType\":\"voice\",\"direction\":\"outgoing\",\"missed\":true}"}`)
	vOutM := cardPresentation(outMissed, outMissed.Details(), 320)
	rmOutM := vOutM.richMeta()
	if rmOutM.callPres.Danger || rmOutM.callPres.AssetName != "call-outgoing-missed-audio" {
		t.Fatalf("CL-03 outgoing missed must NOT be Danger/red: %+v", rmOutM.callPres)
	}

	// CL-03: Duration formatted as "X phút Y giây" (NOT "2:15").
	outDur := makeRichCardMsg("cl3", true, inbox.MsgTypeCall, `{"action":"recommened.calltime","params":"{\"callType\":\"voice\",\"direction\":\"outgoing\",\"durationSec\":135}"}`)
	vOutD := cardPresentation(outDur, outDur.Details(), 320)
	if vOutD.subtitle != "2 phút 15 giây" {
		t.Fatalf("CL-03 duration = %q, want %q", vOutD.subtitle, "2 phút 15 giây")
	}

	// CL-04: Reason 1..5 & isEnableCallback=false hides divider/CTA cleanly.
	busyOut := makeRichCardMsg("cl4", true, inbox.MsgTypeCall, `{"action":"recommened.calling","params":"{\"callType\":\"video\",\"reason\":1,\"isEnableCallback\":0}"}`)
	vBusy := cardPresentation(busyOut, busyOut.Details(), 320)
	if vBusy.title != "Người nhận bận" || vBusy.subtitle != "Cuộc gọi video" || vBusy.cta != "" || vBusy.action != "" || vBusy.h != 70 {
		t.Fatalf("CL-04 busy + EnableCallback=false mismatch: %+v", vBusy)
	}

	// Grayscale missed SVG when read=true.
	readMissed := makeRichCardMsg("cl5", false, inbox.MsgTypeCall, `{"action":"recommened.misscall","params":"{\"callType\":\"voice\",\"missed\":true,\"isRead\":true}"}`)
	vReadM := cardPresentation(readMissed, readMissed.Details(), 320)
	if vReadM.richMeta().callPres.AssetName != "call-incoming-missed-audio-grayscale" {
		t.Fatalf("CL-02 grayscale read missed asset = %q", vReadM.richMeta().callPres.AssetName)
	}
}

func TestP6ALinkAndLocationCards(t *testing.T) {
	// LK-02: Invalid link card has zero overflow (linkNoThumb=true, h=68).
	badLink := makeRichCardMsg("lk1", false, model.MsgTypeLink, `{"href":"javascript:alert(1)","title":"Bad"}`)
	vBad := cardPresentation(badLink, badLink.Details(), 360)
	if vBad == nil || vBad.state != cardStateError || !vBad.richMeta().linkNoThumb || vBad.h != 68 {
		t.Fatalf("LK-02 invalid link mismatch: %+v", vBad)
	}

	// LK-05: Group invite height consistent between buildLinkCard and recomputeLinkHeight.
	inv := makeRichCardMsg("lk2", false, model.MsgTypeLink, `{"href":"https://zalo.me/g/abc123","title":"Nhóm Go"}`)
	vInv := cardPresentation(inv, inv.Details(), 360)
	hBefore := vInv.h
	vInv.recomputeLinkHeight()
	if hBefore != 122 || vInv.h != 122 {
		t.Fatalf("LK-05 group invite height conflict: build=%d recompute=%d", hBefore, vInv.h)
	}

	// LK-06: YouTube link detection.
	yt := makeRichCardMsg("lk3", false, model.MsgTypeLink, `{"href":"https://www.youtube.com/watch?v=dQw4w9WgXcQ","title":"Demo Video","thumb":"https://t-zalo.zadn.vn/yt_hqdefault.jpg"}`)
	vYT := cardPresentation(yt, yt.Details(), 360)
	if !vYT.richMeta().linkYouTube || !vYT.richMeta().linkBigThumb {
		t.Fatalf("LK-06 YouTube detection failed: %+v", vYT.richMeta())
	}

	// LC-01/03/04: Location card has NO "Xem bản đồ" footer, supports PlaceID & isUserLocation.
	poi := makeRichCardMsg("lc1", true, model.MsgTypeLocation, `{"title":"Hồ Hoàn Kiếm","address":"Hoàn Kiếm, Hà Nội","params":"{\"latitude\":21.02851,\"longitude\":105.85420,\"placeId\":\"ChIJ-HK\"}"}`)
	vPOI := cardPresentation(poi, poi.Details(), 360)
	if vPOI == nil || !vPOI.frameless || vPOI.cta != "" || vPOI.action != "location" {
		t.Fatalf("LC-01 location should have no invented CTA footer: %+v", vPOI)
	}
	mapsURL := locationMapsURL(vPOI.card)
	if !strings.Contains(mapsURL, "query_place_id=ChIJ-HK") {
		t.Fatalf("LC-04 PlaceID omitted from maps URL: %q", mapsURL)
	}

	userLoc := makeRichCardMsg("lc2", true, model.MsgTypeLocation, `{"params":"{\"latitude\":10.77,\"longitude\":106.70,\"isUserLocation\":true}"}`)
	vUL := cardPresentation(userLoc, userLoc.Details(), 360)
	if !vUL.richMeta().locUserMode || vUL.title != "Vị trí của tôi" {
		t.Fatalf("LC-03 user location mode mismatch: %+v %+v", vUL, vUL.richMeta())
	}
}

func TestP6APollAndReminderCards(t *testing.T) {
	nowMS := time.Now().UnixMilli()
	futureMS := nowMS + int64(24*time.Hour/time.Millisecond)
	pastMS := nowMS - int64(24*time.Hour/time.Millisecond)

	// PL-01..05: Poll card pill, width 272..360, Voted -> "Đổi lựa chọn", closed -> "Xem lựa chọn".
	pollVoted := makeRichCardMsg("pl1", false, inbox.MsgTypePoll, fmt.Sprintf(`{"params":"{\"poll_id\":910,\"question\":\"Chọn quán ăn?\",\"creatorName\":\"Lan\",\"expired_time\":%d,\"options\":[{\"option_id\":1,\"content\":\"Phở\",\"votes\":3,\"voted\":true,\"voters\":[\"101\",\"102\"]},{\"option_id\":2,\"content\":\"Cơm tấm\",\"votes\":1}]}"}`, futureMS))
	vPV := cardPresentation(pollVoted, pollVoted.Details(), 480)
	rmPV := vPV.richMeta()
	if rmPV.pollPillText != "Lan đã tạo bình chọn" || !rmPV.pollUserVoted || vPV.cta != "Đổi lựa chọn" {
		t.Fatalf("PL-01/02/03 voted poll mismatch: view=%+v meta=%+v", vPV, rmPV)
	}
	if vPV.w < pcPollMinW || vPV.w > pcPollMaxW {
		t.Fatalf("PL-05 poll width %d outside [%d, %d]", vPV.w, pcPollMinW, pcPollMaxW)
	}
	pollClosed := makeRichCardMsg("pl2", false, inbox.MsgTypePoll, fmt.Sprintf(`{"params":"{\"poll_id\":911,\"question\":\"Kèo cũ\",\"expired_time\":%d,\"options\":[{\"option_id\":1,\"content\":\"OK\",\"votes\":2}]}"}`, pastMS))
	vPC := cardPresentation(pollClosed, pollClosed.Details(), 480)
	if vPC.cta != "Xem lựa chọn" || !vPC.richMeta().pollClosed {
		t.Fatalf("PL-03 closed poll CTA = %q, want Xem lựa chọn", vPC.cta)
	}

	// RM-01: 1-on-1 DM Reminder uses 322px (pcReminder1on1W) and "Xem chi tiết" (no group RSVP).
	rem1on1 := makeRichCardMsg("rm1", false, inbox.MsgTypeReminder, fmt.Sprintf(`{"title":"Gọi điện cho mẹ","reminderId":"881","startTime":%d}`, futureMS))
	rem1on1.ThreadID = "u1002"
	vR1 := cardPresentation(rem1on1, rem1on1.Details(), 460)
	if !vR1.richMeta().remIs1on1 || vR1.w != pcReminder1on1W || vR1.cta != "Xem chi tiết" {
		t.Fatalf("RM-01 1-on-1 reminder mismatch: w=%d cta=%q meta=%+v", vR1.w, vR1.cta, vR1.richMeta())
	}

	// RM-02: Group reminder collapses post-RSVP footer into 40px status bar.
	clear(reminderResponses)
	defer clear(reminderResponses)
	remGrp := makeRichCardMsg("rm2", false, inbox.MsgTypeReminder, fmt.Sprintf(`{"title":"Họp sprint","reminderId":"882","startTime":%d,"repeat":2,"creatorName":"Hùng","acceptCount":3,"declineCount":1}`, futureMS))
	remGrp.ThreadID = "g42"
	vRGPre := cardPresentation(remGrp, remGrp.Details(), 460)
	if vRGPre.richMeta().remIs1on1 || vRGPre.w != pcReminderW || vRGPre.richMeta().remMyResp != "" {
		t.Fatalf("RM-02 group pre-RSVP mismatch: %+v %+v", vRGPre, vRGPre.richMeta())
	}
	respondReminderCard(remGrp, vRGPre.card, 1)
	vRGPost := cardPresentation(remGrp, remGrp.Details(), 460)
	if vRGPost.richMeta().remMyResp != "accept" {
		t.Fatalf("RM-02 group post-RSVP status not captured: %+v", vRGPost.richMeta())
	}
}

func TestP6AOAArrayECardAndZinstantError(t *testing.T) {
	// OA-01/02: JSON array chat.list.action -> valid 360px OA card with 232px banner & 50x50 children, no fake "Zalo OA" badge.
	oaArrMsg := makeRichCardMsg("oa1", false, inbox.MsgTypeOA, `[
		{"type":"l.a.header.full","title":"Khuyến mãi mùa hè","description":"Giảm đến 50%","thumb":"https://oa.zadn.vn/h.jpg","href":"https://shop.example.com/sale"},
		{"type":"l.a.child.full","title":"Mục 1","thumb":"https://oa.zadn.vn/1.jpg","href":"https://shop.example.com/1"},
		{"type":"l.a.child.full","title":"Mục 2","thumb":"https://oa.zadn.vn/2.jpg","href":"https://shop.example.com/2"}
	]`)
	vOA := cardPresentation(oaArrMsg, oaArrMsg.Details(), 420)
	if vOA == nil || vOA.templateUnsupported || vOA.w != pcOACardW || vOA.mediaH != oaBannerH || vOA.badge != "" || len(vOA.card.Template.Children) != 2 {
		t.Fatalf("OA-01/02 OA array card mismatch: view=%+v tpl=%+v", vOA, vOA.card.Template)
	}

	// OA-03: Dedicated centered 331px ECard with 99px banner & sticker carousel.
	ecMsg := makeRichCardMsg("ec1", false, inbox.MsgTypeECard, `{"title":"Chúc mừng năm mới","description":"An khang thịnh vượng","banner":"https://ecard.zadn.vn/tet.jpg","stickers":[{"stickerId":"1","stickerUrl":"https://s.zadn.vn/1.png"}],"buttons":[{"title":"Gửi thiệp","url":"https://zalo.me/tet"},{"title":"Cảm ơn","actionType":"oa.query.show"}]}`)
	vEC := cardPresentation(ecMsg, ecMsg.Details(), 420)
	if vEC == nil || !vEC.centered || !vEC.noStamp || vEC.w != ecardWidth || vEC.mediaH != ecardBannerH || !vEC.richMeta().oaIsECard || !vEC.richMeta().oaECardStickers {
		t.Fatalf("OA-03 ECard mismatch: view=%+v meta=%+v", vEC, vEC.richMeta())
	}

	// OA-04: Zinstant error card 300x132 with "Tải nội dung không thành công" + "Thử lại" (no height conflict).
	zErr := makeRichCardMsg("ze1", false, inbox.MsgTypeZinstant, `{}`)
	vZE := cardPresentation(zErr, zErr.Details(), 420)
	if vZE == nil || !vZE.templateUnsupported || vZE.w != 300 || vZE.h != 132 || vZE.title != "Tải nội dung không thành công" || vZE.cta != "Thử lại" {
		t.Fatalf("OA-04 Zinstant error mismatch: %+v", vZE)
	}
	vZE.recomputeTemplateHeight()
	if vZE.h != 132 {
		t.Fatalf("OA-04 recomputeTemplateHeight drifted from 132 to %d", vZE.h)
	}
}

func TestP6ANotePinProductTransferForwardSystemAndTombstones(t *testing.T) {
	requireLocalAsset(t, "pc/light.png")
	// NP-01/02: Both Pin/Unpin AND Group Note are centered.
	noteMsg := makeRichCardMsg("np1", false, inbox.MsgTypeNotePin, `{"title":"Nội quy mới của nhóm","creatorName":"An","topicId":"551"}`)
	vNote := cardPresentation(noteMsg, noteMsg.Details(), 420)
	if vNote == nil || !vNote.centered || !vNote.frameless {
		t.Fatalf("NP-01 group note must be centered: %+v", vNote)
	}
	pinMsg := makeRichCardMsg("np2", false, inbox.MsgTypePinEvent, `{"title":"Lịch họp","creatorName":"Lan","targetMsgId":"8801","action":"pin"}`)
	vPin := cardPresentation(pinMsg, pinMsg.Details(), 420)
	if vPin == nil || !vPin.centered || vPin.cta != "Xem" || vPin.h > 60 {
		t.Fatalf("NP-02 pin pill should be compact with inline Xem: %+v", vPin)
	}

	// PR-02/04: formatMoney decimal + zero, unavailable product state.
	if got := formatMoney("150000.00", "₫"); got != "150.000 ₫" {
		t.Fatalf("PR-04 formatMoney(150000.00) = %q", got)
	}
	if got := formatMoney("150000.50", "₫"); got != "150.000,50 ₫" {
		t.Fatalf("PR-04 formatMoney(150000.50) = %q", got)
	}
	if got := formatMoney("0", "₫"); got != "Miễn phí" {
		t.Fatalf("PR-04 formatMoney(0) = %q", got)
	}
	unavailProd := makeRichCardMsg("pr1", false, inbox.MsgTypeProduct, `{"deleted":true}`)
	vUP := cardPresentation(unavailProd, unavailProd.Details(), 360)
	if vUP == nil || vUP.state != cardStateError || !vUP.richMeta().prodUnavailable {
		t.Fatalf("PR-02 unavailable product mismatch: %+v", vUP)
	}

	// TR-01/04: Transfer VietQR + normalized account copy.
	trMsg := makeRichCardMsg("tr1", false, inbox.MsgTypeTransfer, `{"bankName":"Vietcombank","bin":"970436","bankLogo":"https://cdn.zadn.vn/vcb.png","bank_number":"0011 2233-44","holder_name":"NGUYEN VAN A","amount":"250000.00","note":"Cafe","qrData":"0002010102116304ABCD"}`)
	vTR := cardPresentation(trMsg, trMsg.Details(), 360)
	if !vTR.richMeta().transferShowQR || vTR.richMeta().transferBankLogo != "https://cdn.zadn.vn/vcb.png" {
		t.Fatalf("TR-01/02 transfer QR/logo missing: %+v", vTR.richMeta())
	}
	if got := normalizeAccountNumber("0011 2233-44"); got != "0011223344" {
		t.Fatalf("TR-04 normalizeAccountNumber = %q", got)
	}

	// FW-01: c.Items fallback when c.Forward == nil.
	cFallback := inbox.Card{
		Type: inbox.MsgTypeForward,
		Items: []inbox.Card{
			{Type: model.MsgTypeText, Title: "An", Description: "Tin 1"},
			{Type: model.MsgTypePhoto, Title: "Bình", Thumbnail: "https://cdn.zadn.vn/p.jpg"},
		},
	}
	items := forwardItemsForCard(cFallback)
	if len(items) != 2 || items[0].AuthorName != "An" || items[0].Text != "Tin 1" || items[1].Thumbnail != "https://cdn.zadn.vn/p.jpg" {
		t.Fatalf("FW-01 c.Items fallback failed: %+v", items)
	}

	// SY-01/02: E2EE banner & system inline CTA + assets/pc/e2ee-lock.svg.
	if img, ok := loadPCAssetRGBA("e2ee-lock", 40, 40); !ok || img == nil {
		t.Fatal("SY-02 assets/pc/e2ee-lock.svg failed to load")
	}
	e2eeMsg := makeRichCardMsg("sy1", false, inbox.MsgTypeGroupEvent, `{"action":"e2ee_banner"}`)
	vE2EE := cardPresentation(e2eeMsg, e2eeMsg.Details(), 440)
	if vE2EE.richMeta().sysKind != "e2ee_banner" || vE2EE.h != 88 {
		t.Fatalf("SY-02 e2ee_banner mismatch: %+v %+v", vE2EE, vE2EE.richMeta())
	}
	linkEvt := makeRichCardMsg("sy2", false, inbox.MsgTypeGroupEvent, `{"action":"enable_link","actorId":"101","actorName":"Hùng","inviteLink":"https://zalo.me/g/xyz"}`)
	vLinkEvt := cardPresentation(linkEvt, linkEvt.Details(), 440)
	if vLinkEvt.richMeta().sysInlineCTA != "Copy link" || !strings.Contains(vLinkEvt.title, "Hùng đã bật link") {
		t.Fatalf("SY-01/05 system event inline CTA mismatch: %+v %+v", vLinkEvt, vLinkEvt.richMeta())
	}

	// RE-01..05: Recalled (no icon), DeleteAll (actor text), AudioExpired, MediaExpired SVG, Unknown (no raw JSON leak!).
	undoMsg := makeRichCardMsg("re1", false, model.MsgTypeUndo, `{}`)
	vUndo := cardPresentation(undoMsg, undoMsg.Details(), 320)
	if vUndo.icon != "" || vUndo.title != "Tin nhắn đã được thu hồi" {
		t.Fatalf("RE-01 recalled must have NO icon: icon=%q title=%q", vUndo.icon, vUndo.title)
	}
	delAllMsg := makeRichCardMsg("re2", false, inbox.MsgTypeDeleteAll, `{"uidSenderDel":"555","senderDelName":"Quản trị viên"}`)
	vDelAll := cardPresentation(delAllMsg, delAllMsg.Details(), 320)
	if !vDelAll.recalled || vDelAll.icon != "" || vDelAll.title != "Quản trị viên đã xóa tin nhắn này" {
		t.Fatalf("RE-02 delete-for-everyone mismatch: %+v", vDelAll)
	}
	audioExpMsg := makeRichCardMsg("re3", false, model.MsgTypeVoice, `{"href":"https://v.zadn.vn/x.aac"}`)
	audioExpMsg.Expired = true
	vAudExp := cardPresentation(audioExpMsg, audioExpMsg.Details(), 320)
	if !vAudExp.richMeta().tombAudioExp || vAudExp.icon != "Mic-off_24_Filled" || vAudExp.title != "Tin nhắn thoại không tồn tại" {
		t.Fatalf("RE-03 audio-expired mismatch: %+v", vAudExp)
	}
	for _, asset := range []string{"media-expired", "media-expired-soon"} {
		if img, ok := loadPCAssetRGBA(asset, 16, 16); !ok || img == nil {
			t.Fatalf("RE-03 %q failed to load", asset)
		}
	}
	unkMsg := makeRichCardMsg("re4", false, "chat.future.secret", `{"secret_token":"SHOULD_NEVER_LEAK_IN_BUBBLE"}`)
	vUnk := cardPresentation(unkMsg, unkMsg.Details(), 340)
	if vUnk.title != "Tin nhắn chưa hỗ trợ ở phiên bản hiện tại" || vUnk.cta != "CẬP NHẬT" || strings.Contains(vUnk.title+vUnk.subtitle+vUnk.badge, "SHOULD_NEVER_LEAK") {
		t.Fatalf("RE-05 unknown card leaked raw JSON or wrong copy: %+v", vUnk)
	}
}

func TestP6ARichCardsLiveSDL2DrawAll13Categories(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("SDL scenario requires TEST_GPU=1")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	initSDL(true)
	defer shutdown()

	origTheme := theme
	origGroups, origSelected, origPeople, origLive, origOnline := groups, selected, people, live, online
	t.Cleanup(func() {
		theme = origTheme
		groups, selected, people, live, online = origGroups, origSelected, origPeople, origLive, origOnline
		clear(reminderResponses)
		dismissSheet()
		closeBizModals()
	})
	groups = nil
	selected = 0
	live = false
	online = nil

	nowMS := time.Now().UnixMilli()
	futureMS := nowMS + int64(24*time.Hour/time.Millisecond)
	msgs := []inbox.Message{
		makeRichCardMsg("d-link", false, model.MsgTypeLink, `{"href":"https://example.org/doc","title":"Tài liệu","description":"Chi tiết"}`),
		makeRichCardMsg("d-contact", false, model.MsgTypeContact, `{"action":"recommened.user","params":"8490123456","title":"Nguyễn An","description":"{\"phone\":\"0901234567\",\"qrCodeUrl\":\"https://qr.zalo.me/u/1\"}"}`),
		makeRichCardMsg("d-contact-oa", false, model.MsgTypeContact, `{"action":"recommened.oa","params":"8490999","title":"Zalo OA","description":"{\"oaShortLink\":\"zalo.me/oa\",\"oaVerified\":true}"}`),
		makeRichCardMsg("d-loc", true, model.MsgTypeLocation, `{"title":"Hồ Gươm","address":"Hà Nội","params":"{\"latitude\":21.0285,\"longitude\":105.8542,\"placeId\":\"p1\"}"}`),
		makeRichCardMsg("d-poll", false, inbox.MsgTypePoll, fmt.Sprintf(`{"params":"{\"poll_id\":10,\"question\":\"Đi đâu?\",\"creatorName\":\"An\",\"expired_time\":%d,\"options\":[{\"option_id\":1,\"content\":\"Đà Lạt\",\"votes\":3,\"voted\":true,\"voters\":[\"101\"]},{\"option_id\":2,\"content\":\"Huế\",\"votes\":1}]}"}`, futureMS)),
		func() inbox.Message {
			m := makeRichCardMsg("d-rem-1on1", false, inbox.MsgTypeReminder, fmt.Sprintf(`{"title":"Nhắc 1-1","reminderId":"9001","startTime":%d}`, futureMS))
			m.ThreadID = "u1002"
			return m
		}(),
		func() inbox.Message {
			m := makeRichCardMsg("d-rem-grp", false, inbox.MsgTypeReminder, fmt.Sprintf(`{"title":"Nhắc nhóm","reminderId":"9002","startTime":%d,"repeat":1,"creatorName":"Bình","acceptCount":2}`, futureMS))
			m.ThreadID = "g42"
			return m
		}(),
		makeRichCardMsg("d-pin", false, inbox.MsgTypePinEvent, `{"title":"Tin ghim","creatorName":"An","targetMsgId":"m1","action":"pin"}`),
		makeRichCardMsg("d-note", false, inbox.MsgTypeNotePin, `{"title":"Ghi chú dài cho nhóm","creatorName":"An","topicId":"n1"}`),
		makeRichCardMsg("d-prod", false, inbox.MsgTypeProduct, `{"title":"Bàn phím","price":"1250000.00","productId":"p1","catalogId":"c1"}`),
		makeRichCardMsg("d-transfer", false, inbox.MsgTypeTransfer, `{"bankName":"VCB","bin":"970436","bank_number":"0011223344","holder_name":"NGUYEN VAN A","amount":"500000","note":"An trua","qrData":"0002010102116304ABCD"}`),
		makeRichCardMsg("d-fwd", false, inbox.MsgTypeForward, `{"title":"Gói tin","count":2,"items":[{"authorName":"An","text":"Chào"},{"authorName":"Bình","msgType":"chat.voice","text":"Thoại"}]}`),
		makeRichCardMsg("d-sys", false, inbox.MsgTypeGroupEvent, `{"action":"enable_link","actorId":"101","actorName":"Hùng","inviteLink":"https://zalo.me/g/abc"}`),
		makeRichCardMsg("d-e2ee", false, inbox.MsgTypeGroupEvent, `{"action":"e2ee_banner"}`),
		makeRichCardMsg("d-call", false, inbox.MsgTypeCall, `{"action":"recommened.misscall","params":"{\"callType\":\"video\",\"missed\":true,\"isEnableCallback\":1}"}`),
		makeRichCardMsg("d-oa", false, inbox.MsgTypeOA, `[{"type":"l.a.header.full","title":"Tin OA","description":"Nội dung","thumb":"https://oa.zadn.vn/h.jpg"},{"type":"l.a.child.full","title":"Con 1","href":"https://oa.example.com/1"}]`),
		makeRichCardMsg("d-ecard", false, inbox.MsgTypeECard, `{"title":"Thiệp","description":"Chúc vui","buttons":[{"title":"Gửi"},{"title":"Xem"}]}`),
		makeRichCardMsg("d-undo", false, model.MsgTypeUndo, `{}`),
		makeRichCardMsg("d-delall", false, inbox.MsgTypeDeleteAll, `{"senderDelName":"Admin"}`),
		makeRichCardMsg("d-unk", false, "chat.future.unknown", `{"secret":"123"}`),
	}

	for _, th := range []palette{day, night} {
		theme = th
		frame++
		resetCardHits()
		for _, m := range msgs {
			v := cardPresentation(m, m.Details(), 420)
			if v == nil {
				t.Fatalf("cardPresentation nil for %s", m.ID)
			}
			v.prepareRichPreview()
			v.draw(20, 20, v.w)
		}
		// Verify critical sub-hits were recorded cleanly.
		seenActions := map[string]bool{}
		for _, h := range cardHits {
			seenActions[h.action] = true
		}
		for _, want := range []string{"contact_add", "contact_chat", "contact_qr", "call_redial", "location", "poll_voters", "reminder_accept", "reminder_decline", "transfer_copy", "transfer_copy_note", "oa_child", "system_cta", "e2ee_learn_more"} {
			if !seenActions[want] {
				t.Fatalf("expected card sub-hit action %q to be recorded during draw (seen=%v)", want, seenActions)
			}
		}

		// Verify CT-03 CTA left/right order: KẾT BẠN (left) < NHẮN TIN (right) for stranger.
		frame++
		resetCardHits()
		vStranger := cardPresentation(msgs[1], msgs[1].Details(), 360)
		vStranger.draw(20, 20, vStranger.w)
		var addX, chatX int = -1, -1
		for _, h := range cardHits {
			if h.action == "contact_add" {
				addX = h.x
			}
			if h.action == "contact_chat" {
				chatX = h.x
			}
		}
		if addX < 0 || chatX < 0 || addX >= chatX {
			t.Fatalf("CT-03 stranger CTA order wrong: addX=%d chatX=%d", addX, chatX)
		}

		// Verify CT-03 friend CTA (GỌI ĐIỆN left < NHẮN TIN right) & CT-06 group "Thêm vào nhóm" CTA.
		groups = &groupView{
			rows: []inbox.Row{
				{ID: "g42", Name: "Nhóm Dev", Direct: false},
				{ID: "u8490123456", Name: "Nguyễn An", Direct: true, Friend: true},
			},
		}
		selected = 0
		frame++
		resetCardHits()
		vFriendInGrp := cardPresentation(msgs[1], msgs[1].Details(), 360)
		vFriendInGrp.draw(20, 20, vFriendInGrp.w)
		var callX, fChatX int = -1, -1
		hasAddGrp := false
		for _, h := range cardHits {
			if h.action == "contact_call" {
				callX = h.x
			}
			if h.action == "contact_chat" {
				fChatX = h.x
			}
			if h.action == "contact_add_group" {
				hasAddGrp = true
			}
		}
		if callX < 0 || fChatX < 0 || callX >= fChatX || !hasAddGrp {
			t.Fatalf("CT-03/06 friend-in-group CTA mismatch: callX=%d chatX=%d hasAddGrp=%v", callX, fChatX, hasAddGrp)
		}
		groups = nil
		selected = 0

		// Verify RM-01 1-on-1 reminder has ZERO group RSVP hits.
		frame++
		resetCardHits()
		vRem1 := cardPresentation(msgs[5], msgs[5].Details(), 420)
		vRem1.draw(20, 20, vRem1.w)
		for _, h := range cardHits {
			if h.action == "reminder_accept" || h.action == "reminder_decline" {
				t.Fatalf("RM-01 1-on-1 reminder leaked group RSVP button %q", h.action)
			}
		}

		// Verify RM-02 group reminder post-RSVP collapses to status bar with reminder_change only.
		reminderResponses["9002"] = "accept"
		frame++
		resetCardHits()
		vRemPost := cardPresentation(msgs[6], msgs[6].Details(), 420)
		vRemPost.draw(20, 20, vRemPost.w)
		hasChange := false
		for _, h := range cardHits {
			if h.action == "reminder_accept" || h.action == "reminder_decline" {
				t.Fatalf("RM-02 post-RSVP group reminder must not render %q", h.action)
			}
			if h.action == "reminder_change" {
				hasChange = true
			}
		}
		if !hasChange {
			t.Fatal("RM-02 post-RSVP group reminder missing reminder_change hit")
		}
		delete(reminderResponses, "9002")

		// Verify CL-04 EnableCallback=false hides call_redial hit.
		frame++
		resetCardHits()
		noCB := makeRichCardMsg("d-call-nocb", true, inbox.MsgTypeCall, `{"action":"recommened.calling","params":"{\"callType\":\"voice\",\"reason\":1,\"isEnableCallback\":0}"}`)
		vNoCB := cardPresentation(noCB, noCB.Details(), 320)
		vNoCB.draw(20, 20, vNoCB.w)
		for _, h := range cardHits {
			if h.action == "call_redial" {
				t.Fatal("CL-04 EnableCallback=false must hide call_redial hit")
			}
		}
	}
}
