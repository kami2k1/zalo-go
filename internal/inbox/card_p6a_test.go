package inbox

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/kami2k1/zalo-api/model"
)

func TestP6AGroupAlbumsIncludesVideoAndNo12TileCap(t *testing.T) {
	makeItem := func(id string, msgType model.MsgType, album string, idx, total int, at int64) Message {
		content := map[string]any{
			"href":  "https://cdn.zadn.vn/" + id + ".mp4",
			"thumb": "https://cdn.zadn.vn/t" + id + ".jpg",
			"params": fmt.Sprintf(
				`{"group_layout_id":"%s","is_group_layout":1,"id_in_group":%d,"total_item_in_group":%d,"duration":12000}`,
				album, idx, total,
			),
		}
		raw, _ := json.Marshal(content)
		return FromModel(model.Message{
			MsgID:       model.ID(id),
			CliMsgID:    "c" + id,
			UIDFrom:     "100",
			IDTo:        "42",
			TimestampMS: at,
			MsgType:     msgType,
			RawContent:  raw,
		}, "42", false)
	}

	// Build 15-item mixed Photo + Video + Doodle album (verifying video support & no 12-tile cap).
	page := make([]Message, 15)
	for i := 0; i < 15; i++ {
		mt := model.MsgTypePhoto
		if i%3 == 1 {
			mt = model.MsgTypeVideo
		} else if i == 14 {
			mt = MsgTypeDoodle
		}
		page[14-i] = makeItem(fmt.Sprintf("9007199254740995%03d", i), mt, "alb-mixed", i, 15, int64(1000+i))
	}

	runs := GroupAlbums(page)
	if len(runs) != 1 {
		t.Fatalf("expected 1 mixed album run, got %d: %+v", len(runs), runs)
	}
	if runs[0].AlbumID != "alb-mixed" || runs[0].Total != 15 || len(runs[0].Indices) != 15 {
		t.Fatalf("mixed album truncated or wrong count: total=%d len=%d", runs[0].Total, len(runs[0].Indices))
	}
	// Verify ascending AlbumIndex ordering and that video items survived.
	videoCount := 0
	for order, idx := range runs[0].Indices {
		c := page[idx].Card()
		if c.AlbumIndex != order {
			t.Fatalf("index %d has AlbumIndex=%d, want %d", order, c.AlbumIndex, order)
		}
		if c.Type == model.MsgTypeVideo {
			videoCount++
		}
	}
	if videoCount != 5 {
		t.Fatalf("expected 5 videos in mixed album, got %d", videoCount)
	}

	// Verify chat.photo.group bundle also preserves MsgTypeVideo items.
	groupRaw := json.RawMessage(`{"albumId":"pg-1","items":[{"href":"https://cdn.zadn.vn/1.jpg","thumb":"https://cdn.zadn.vn/t1.jpg","width":800,"height":600},{"msgType":"chat.video.msg","href":"https://cdn.zadn.vn/2.mp4","thumb":"https://cdn.zadn.vn/t2.jpg","duration":9000,"fileSize":2048000}]}`)
	gm := Message{Extra: Metadata(model.Message{MsgType: MsgTypePhotoGroup, RawContent: groupRaw})}
	gc := gm.Card()
	if len(gc.Items) != 2 || gc.Items[0].Type != model.MsgTypePhoto || gc.Items[1].Type != model.MsgTypeVideo || gc.Items[1].DurationMS != 9000 || gc.Items[1].Size != 2048000 {
		t.Fatalf("parsePhotoGroupItems lost video metadata: %+v", gc.Items)
	}
}

func TestP6AParseContactCardQRAndOAFields(t *testing.T) {
	// User contact with qrCodeUrl inside JSON description.
	userWire := json.RawMessage(`{"action":"recommened.user","title":"Trần Minh","thumb":"https://ava.zadn.vn/u1.jpg","params":"9007199254740996001","description":"{\"phone\":\"0912345678\",\"qrCodeUrl\":\"https://qr.zalo.me/u/9007199254740996001\"}"}`)
	uc := (Message{Extra: Metadata(model.Message{MsgType: model.MsgTypeContact, RawContent: userWire})}).Card()
	if uc.Contact == nil || uc.Contact.QRCodeURL != "https://qr.zalo.me/u/9007199254740996001" || uc.Contact.Phone != "0912345678" || uc.Contact.IsOA || uc.Contact.OAVerified {
		t.Fatalf("user contact parser mismatch: %+v", uc.Contact)
	}

	// Verified OA contact with oaShortLink and qrCodeUrl.
	oaWire := json.RawMessage(`{"action":"recommened.oa","title":"Zalo Official","thumb":"https://ava.zadn.vn/oa.jpg","params":"9007199254740996002","description":"{\"oaShortLink\":\"zalo.me/zaloofficial\",\"qrCodeUrl\":\"https://qr.zalo.me/oa/123\",\"oaVerified\":true}"}`)
	oc := (Message{Extra: Metadata(model.Message{MsgType: model.MsgTypeContact, RawContent: oaWire})}).Card()
	if oc.Contact == nil || !oc.Contact.IsOA || !oc.Contact.OAVerified || oc.Contact.OAShortLink != "zalo.me/zaloofficial" || oc.Contact.QRCodeURL != "https://qr.zalo.me/oa/123" {
		t.Fatalf("verified OA contact parser mismatch: %+v", oc.Contact)
	}

	// Unverified OA contact explicitly sets oaVerified=false.
	unverWire := json.RawMessage(`{"action":"recommened.oa","title":"Shop ABC","params":"9007199254740996003","description":"{\"oaVerified\":false}"}`)
	uvc := (Message{Extra: Metadata(model.Message{MsgType: model.MsgTypeContact, RawContent: unverWire})}).Card()
	if uvc.Contact == nil || !uvc.Contact.IsOA || uvc.Contact.OAVerified {
		t.Fatalf("unverified OA contact should respect explicit oaVerified=false: %+v", uvc.Contact)
	}
}

func TestP6AParsePollCardVotedVoterIDsAndCreator(t *testing.T) {
	raw := json.RawMessage(`{"params":"{\"poll_id\":\"9007199254740997001\",\"question\":\"Họp lúc mấy giờ?\",\"creator\":\"1001\",\"creatorName\":\"Minh Anh\",\"is_locked\":true,\"votedOptionIds\":[\"2\"],\"options\":[{\"option_id\":\"1\",\"content\":\"9:00\",\"votes\":2,\"voted\":true,\"voters\":[\"1001\",{\"uid\":\"1002\"}]},{\"option_id\":\"2\",\"content\":\"14:00\",\"votes\":1,\"voterIds\":[\"1003\"]}]}"}`)
	c := (Message{Extra: Metadata(model.Message{MsgType: MsgTypePoll, RawContent: raw})}).Card()
	if c.Poll == nil {
		t.Fatal("expected PollCard")
	}
	if c.Poll.CreatorID != "1001" || c.Poll.CreatorName != "Minh Anh" || !c.Poll.Locked {
		t.Fatalf("creator/locked fields mismatch: %+v", c.Poll)
	}
	if len(c.Poll.Options) != 2 {
		t.Fatalf("expected 2 options, got %d", len(c.Poll.Options))
	}
	o0, o1 := c.Poll.Options[0], c.Poll.Options[1]
	if !o0.Voted || len(o0.VoterIDs) != 2 || o0.VoterIDs[0] != "1001" || o0.VoterIDs[1] != "1002" {
		t.Fatalf("option 0 voted/voterIds mismatch: %+v", o0)
	}
	if !o1.Voted || len(o1.VoterIDs) != 1 || o1.VoterIDs[0] != "1003" {
		t.Fatalf("option 1 votedOptionIds/voterIds mismatch: %+v", o1)
	}
}

func TestP6AParseCallCardReasonAndEnableCallback(t *testing.T) {
	// Upstream r6Qt (compact-app-pc.pretty.js:735740, 99663): EnableCallback is false when omitted,
	// true only when isEnableCallback is explicitly truthy (1/true); numeric reason 1..5 parsed.
	for reason := 1; reason <= 5; reason++ {
		raw := json.RawMessage(fmt.Sprintf(`{"action":"recommened.calling","params":"{\"callId\":5001,\"calltype\":1,\"reason\":%d,\"isEnableCallback\":1}"}`, reason))
		c := (Message{Extra: Metadata(model.Message{MsgType: MsgTypeCall, RawContent: raw})}).Card()
		if c.Call == nil || c.Call.Reason != reason || !c.Call.EnableCallback || c.Call.CallType != "video" {
			t.Fatalf("reason=%d parse mismatch: %+v", reason, c.Call)
		}
	}

	// Omitted isEnableCallback defaults to false (matches upstream L99663).
	rawOmitCB := json.RawMessage(`{"action":"recommened.calling","params":"{\"callId\":5001,\"calltype\":1,\"reason\":2}"}`)
	cOmit := (Message{Extra: Metadata(model.Message{MsgType: MsgTypeCall, RawContent: rawOmitCB})}).Card()
	if cOmit.Call == nil || cOmit.Call.EnableCallback {
		t.Fatalf("omitted isEnableCallback must default false, got %+v", cOmit.Call)
	}

	// Explicit isEnableCallback=0 disables callback.
	rawNoCB := json.RawMessage(`{"action":"recommened.misscall","params":"{\"callId\":5002,\"callType\":\"voice\",\"isEnableCallback\":0,\"isRead\":true}"}`)
	cNoCB := (Message{Extra: Metadata(model.Message{MsgType: MsgTypeCall, RawContent: rawNoCB})}).Card()
	if cNoCB.Call == nil || cNoCB.Call.EnableCallback || !cNoCB.Call.Missed || !cNoCB.Call.Read {
		t.Fatalf("EnableCallback=false / Read=true parse mismatch: %+v", cNoCB.Call)
	}
}

func TestP6AParseOACardJSONArrayAndECard(t *testing.T) {
	// Official chat.list.action top-level JSON array payload.
	oaArray := json.RawMessage(`[
		{"type":"l.a.header.full","title":"Bản tin công nghệ","description":"Tổng hợp tin mới trong ngày","thumb":"https://oa.zadn.vn/header.jpg","href":"https://oa.example.com/news"},
		{"type":"l.a.child.full","title":"Bài viết 1","thumb":"https://oa.zadn.vn/c1.jpg","href":"https://oa.example.com/1","action":"oa.open.url"},
		{"type":"l.a.child.full","title":"Bài viết 2","thumb":"https://oa.zadn.vn/c2.jpg","href":"https://oa.example.com/2","action":"oa.open.url"}
	]`)
	oaMsg := Message{Extra: Metadata(model.Message{MsgType: MsgTypeOA, RawContent: oaArray})}
	oaCard := oaMsg.Card()
	if oaCard.Type != MsgTypeOA || oaCard.Unknown || oaCard.Template == nil {
		t.Fatalf("OA array payload failed to parse: %+v", oaCard)
	}
	tc := oaCard.Template
	if tc.IsECard || tc.Format != "oa" || tc.Title != "Bản tin công nghệ" || tc.Subtitle != "Tổng hợp tin mới trong ngày" || tc.BannerURL != "https://oa.zadn.vn/header.jpg" || tc.HeaderURL != "https://oa.example.com/news" {
		t.Fatalf("OA header fields mismatch: %+v", tc)
	}
	if len(tc.Children) != 2 || tc.Children[0].Title != "Bài viết 1" || tc.Children[0].ThumbURL != "https://oa.zadn.vn/c1.jpg" || tc.Children[1].URL != "https://oa.example.com/2" {
		t.Fatalf("OA children mismatch: %+v", tc.Children)
	}

	// ECard (chat.ecard) with sticker carousel & split buttons must stay distinct from OA list card.
	ecardRaw := json.RawMessage(`{"title":"Chúc mừng sinh nhật!","description":"Gửi tặng bạn lời chúc tốt đẹp nhất","banner":"https://ecard.zadn.vn/bday.jpg","stickers":[{"stickerId":"301","cateId":"12","stickerUrl":"https://st.zadn.vn/301.png"},{"stickerId":"302","cateId":"12","stickerUrl":"https://st.zadn.vn/302.png"}],"buttons":[{"title":"Gửi lời chúc","actionType":"oa.query.show"},{"title":"Xem thiệp","url":"https://zalo.me/ecard/1"}]}`)
	ecMsg := Message{Extra: Metadata(model.Message{MsgType: MsgTypeECard, RawContent: ecardRaw})}
	ecCard := ecMsg.Card()
	if ecCard.Type != MsgTypeECard || ecCard.Template == nil || !ecCard.Template.IsECard || ecCard.Template.Format != "ecard" {
		t.Fatalf("ECard not distinguished from OA: %+v %+v", ecCard, ecCard.Template)
	}
	if ecCard.Template.ECardKind != "sticker" || len(ecCard.Template.Stickers) != 2 || len(ecCard.Template.Actions) != 2 {
		t.Fatalf("ECard stickers/actions mismatch: %+v", ecCard.Template)
	}
}

func TestP6AParseTransferBankLogoDeleteAllAndLocationUserMode(t *testing.T) {
	// Transfer preserves BankLogo & QRData.
	trRaw := json.RawMessage(`{"zinstant_data":{"account_id":"901","bin":"970436","bankName":"Vietcombank","bankLogo":"https://cdn.zadn.vn/vcb.png","bank_number":"0011223344","holder_name":"NGUYEN VAN A","amount":"150000","note":"Tien cafe","qrData":"00020101021138570010A00000072701270006970436011000112233440208QRIBFTTA53037045802VN6304ABCD"}}`)
	trCard := (Message{Extra: Metadata(model.Message{MsgType: MsgTypeZinstantV2, RawContent: trRaw})}).Card()
	if trCard.Type != MsgTypeTransfer || trCard.Transfer == nil || trCard.Transfer.BankLogo != "https://cdn.zadn.vn/vcb.png" || trCard.Transfer.QRData == "" {
		t.Fatalf("Transfer BankLogo/QRData lost: %+v %+v", trCard, trCard.Transfer)
	}

	// chat.delete.everyone distinguishes from recall & preserves actor while wiping URLs.
	delRaw := json.RawMessage(`{"uidSenderDel":"888","senderDelName":"Trưởng nhóm","href":"https://secret.example.com/private.pdf"}`)
	delCard := (Message{Extra: Metadata(model.Message{MsgType: MsgTypeDeleteAll, RawContent: delRaw})}).Card()
	if !delCard.Recalled || !delCard.DeletedForEveryone || delCard.DeletedByUID != "888" || delCard.DeletedByName != "Trưởng nhóm" || delCard.URL != "" {
		t.Fatalf("delete-for-everyone card mismatch: %+v", delCard)
	}

	// User location vs POI location detection.
	userLocRaw := json.RawMessage(`{"params":"{\"latitude\":10.77,\"longitude\":106.69,\"isUserLocation\":true}"}`)
	ulc := (Message{Extra: Metadata(model.Message{MsgType: model.MsgTypeLocation, RawContent: userLocRaw})}).Card()
	if !ulc.HasLocation || !ulc.IsUserLocation {
		t.Fatalf("expected IsUserLocation=true, got %+v", ulc)
	}
	poiLocRaw := json.RawMessage(`{"title":"Bitexco","address":"2 Hải Triều","params":"{\"latitude\":10.77,\"longitude\":106.70,\"placeId\":\"ChIJ123\"}"}`)
	plc := (Message{Extra: Metadata(model.Message{MsgType: model.MsgTypeLocation, RawContent: poiLocRaw})}).Card()
	if !plc.HasLocation || plc.IsUserLocation || plc.PlaceID != "ChIJ123" {
		t.Fatalf("expected POI location (IsUserLocation=false), got %+v", plc)
	}

	// Cloud-expired media flags.
	expVoiceRaw := json.RawMessage(`{"href":"https://v.zadn.vn/1.aac","isExpired":true,"isExpiredSoon":false}`)
	evc := (Message{Extra: Metadata(model.Message{MsgType: model.MsgTypeVoice, RawContent: expVoiceRaw})}).Card()
	if !evc.CloudExpired || evc.CloudExpiredSoon {
		t.Fatalf("expected CloudExpired=true on voice: %+v", evc)
	}
}
