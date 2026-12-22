package inbox

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
)

func TestCardPayloadSurvivesJournalWithoutLosingIdentifiers(t *testing.T) {
	wire := `{"msgId":"90071992547409931234","cliMsgId":"90071992547409931235","uidFrom":"88","idTo":"42","ts":1780000000000,"msgType":"chat.recommended","content":{"action":"recommened.user","title":"Liên hệ thử","thumb":"https://avatar.zadn.vn/a.jpg","params":"90071992547409931236","description":"{\"phone\":\"0900000000\"}","futureField":{"keep":true}}}`
	var original model.Message
	if err := json.Unmarshal([]byte(wire), &original); err != nil {
		t.Fatal(err)
	}
	body, thumb := Content(original)
	m := Message{ID: original.MsgID.String(), ClientID: original.CliMsgID, UID: original.UIDFrom.String(), At: original.TimestampMS, Text: body, Thumb: thumb, Extra: Metadata(original)}
	j := memoryJournal()
	off, e := j.append(0, -1, m)
	if e != nil {
		t.Fatal(e)
	}
	page, _, e := j.page(0, off, 1)
	if e != nil || len(page) != 1 {
		t.Fatal(e, len(page))
	}
	got := page[0].Card()
	if page[0].ID != m.ID || got.ContactID != "90071992547409931236" || got.Title != "Liên hệ thử" || got.Action != "recommened.user" || got.Type != model.MsgTypeContact {
		t.Fatalf("lost card data: %+v", got)
	}
	if got.Contact == nil || got.Contact.Phone != "0900000000" || got.Contact.UID != "90071992547409931236" {
		t.Fatalf("contact phone/uid lost: %+v", got.Contact)
	}
	var raw map[string]json.RawMessage
	if json.Unmarshal(page[0].Details().Payload, &raw) != nil || string(raw["futureField"]) != "{\"keep\":true}" {
		t.Fatal("unknown server field discarded")
	}
}

func TestMediaLocationAndPollCardFields(t *testing.T) {
	cases := []struct {
		kind  model.MsgType
		raw   string
		check func(Card) bool
	}{
		{model.MsgTypeFile, `{"title":"báo cáo.pdf","href":"https://file.zadn.vn/a","params":"{\"fileSize\":1048576,\"mimeType\":\"application/pdf\",\"fileExt\":\"pdf\",\"checksum\":\"abc123\"}"}`, func(c Card) bool {
			return c.FileName == "báo cáo.pdf" && c.Size == 1048576 && c.MIME == "application/pdf" && c.FileExt == "pdf" && c.Checksum == "abc123"
		}},
		{model.MsgTypeVideo, `{"href":"https://video.zadn.vn/a.mp4","thumb":"https://photo.zadn.vn/t.jpg","params":{"width":1920,"height":1080,"duration":12000,"fileSize":4096000}}`, func(c Card) bool {
			return c.Width == 1920 && c.Height == 1080 && c.DurationMS == 12000 && c.Size == 4096000 && c.Thumbnail != ""
		}},
		{model.MsgTypeLocation, `{"title":"Điểm hẹn","description":"123 Lê Lợi, Q1","thumb":"https://map.zadn.vn/m.png","params":"{\"latitude\":0,\"longitude\":106.7,\"placeId\":\"place-1\"}"}`, func(c Card) bool {
			return c.HasLocation && c.Latitude == 0 && c.Longitude == 106.7 && c.Address == "123 Lê Lợi, Q1" && c.PlaceID == "place-1" && c.Thumbnail == "https://map.zadn.vn/m.png"
		}},
		{MsgTypePoll, `{"params":"{\"poll_id\":\"90071992547409931237\",\"question\":\"Mấy giờ?\",\"creator\":\"90071992547409931238\",\"closed\":true,\"expired_time\":1790000000000,\"options\":[{\"option_id\":\"90071992547409931239\",\"content\":\"18:00\",\"vote\":3,\"voters\":[\"90071992547409931240\"]}]}"}`, func(c Card) bool {
			return c.PollID == "90071992547409931237" && c.Title == "Mấy giờ?" && c.Poll != nil && c.Poll.Closed && c.Poll.CreatorID == "90071992547409931238" && c.Poll.ExpiredAt == 1790000000000 && len(c.Poll.Options) == 1 && c.Poll.Options[0].OptionID == "90071992547409931239" && c.Poll.Options[0].Votes == 3 && len(c.Poll.Options[0].Voters) == 1 && c.Poll.Options[0].Voters[0] == "90071992547409931240"
		}},
	}
	for _, v := range cases {
		t.Run(string(v.kind), func(t *testing.T) {
			var source model.Message
			source.MsgType = v.kind
			source.RawContent = []byte(v.raw)
			m := Message{Extra: Metadata(source)}
			if got := m.Card(); !v.check(got) {
				t.Fatalf("unexpected card: %+v", got)
			}
		})
	}
}

func TestOversizedPayloadRetainsMessageKind(t *testing.T) {
	raw, _ := json.Marshal(map[string]string{"unknown": strings.Repeat("x", MaxPayload)})
	m := Message{Extra: Metadata(model.Message{MsgType: "future.card", RawContent: raw})}
	if m.Kind() != "future.card" || !m.Details().PayloadOmitted || len(m.Extra) > MaxExtra {
		t.Fatal("oversized card became ordinary text")
	}
	c := m.Card()
	if !c.Unknown || !c.PayloadOmitted || c.Type != "future.card" {
		t.Fatalf("unexpected unknown card: %+v", c)
	}
}

func TestLargeValidCardJournalRoundTrip(t *testing.T) {
	s := NewPrivate()
	defer s.Close()
	s.Describe("42", "Nhóm thử", 3)
	raw := json.RawMessage(`{"title":"Tệp thử","future":"` + strings.Repeat("x", 20000) + `"}`)
	m := model.Message{MsgID: "large", MsgType: model.MsgTypeFile, RawContent: raw}
	s.Add(event.GroupMessage{GroupID: "42", Message: m})
	page, _, err := s.Page(0, -1, MaxPage)
	if err != nil || len(page) != 1 || string(page[0].Details().Payload) != string(raw) {
		t.Fatal("metadata above old 16 KiB read limit lost", err)
	}
}

func TestQuoteKeepsOriginalAttachmentType(t *testing.T) {
	m := Message{ID: "11", ClientID: "12", UID: "13", At: 14, Text: "[Hình ảnh]", Extra: Metadata(model.Message{MsgType: model.MsgTypePhoto, RawContent: json.RawMessage(`{"href":"https://photo.zadn.vn/a.jpg","width":800}`)})}
	q := m.QuoteRef()
	if q.CliMsgType != 2 || q.MsgID != "11" || q.OwnerUID != "13" || !strings.Contains(q.AttachJSON, "width") {
		t.Fatal("quote flattened media payload")
	}
	legacy := Message{Plain: true, Text: "[Video]"}
	if legacy.Kind() != model.MsgTypeText {
		t.Fatal("ordinary text misclassified as a card")
	}
}

func TestAll24CardTypesJournalRoundTrip(t *testing.T) {
	type tc struct {
		name  string
		wire  string
		self  bool
		check func(t *testing.T, m Message, x Extra, c Card)
	}
	cases := []tc{
		{
			name: "F033_PlainText",
			wire: `{"msgId":"90071992547409930101","cliMsgId":"90071992547409930102","uidFrom":"90071992547409930103","idTo":"90071992547409930104","dName":"An Nguyễn","ts":1780000001000,"msgType":"webchat","content":"Dòng 1\nDòng 2 tiếng Việt 🔥","status":2}`,
			self: true,
			check: func(t *testing.T, m Message, x Extra, c Card) {
				if !m.Plain || m.Text != "Dòng 1\nDòng 2 tiếng Việt 🔥" || c.Type != model.MsgTypeText {
					t.Fatalf("plain text failed: %+v %+v", m, c)
				}
				if m.ID != "90071992547409930101" || m.ClientID != "90071992547409930102" || m.UID != "90071992547409930103" || m.Status != StatusDelivered {
					t.Fatalf("IDs or status lost: %+v", m)
				}
			},
		},
		{
			name: "F034_FormattedMentions",
			wire: `{"msgId":"90071992547409930201","cliMsgId":"90071992547409930202","uidFrom":"90071992547409930203","idTo":"42","ts":1780000002000,"msgType":"webchat","content":"@Bình họp gấp","mentions":[{"uid":"90071992547409930204","pos":0,"len":5,"type":0}],"textProperties":"{\"styles\":[{\"start\":6,\"len\":7,\"st\":\"b\"}],\"urgency\":2}"}`,
			check: func(t *testing.T, m Message, x Extra, c Card) {
				if !m.Plain || x.Urgency != model.UrgencyUrgent || len(x.Styles) != 1 || x.Styles[0].Style != "b" || len(x.Mentions) != 1 || x.Mentions[0].UID != "90071992547409930204" {
					t.Fatalf("formatted/mentions lost: %+v", x)
				}
			},
		},
		{
			name: "F035_PhotoHD",
			wire: `{"msgId":"90071992547409930301","cliMsgId":"90071992547409930302","uidFrom":"10","idTo":"42","ts":1780000003000,"msgType":"chat.photo","content":{"href":"https://photo.zadn.vn/normal.jpg","thumb":"https://photo.zadn.vn/thumb.jpg","title":"Ảnh hoàng hôn","params":"{\"hd\":\"https://photo.zadn.vn/hd.jpg\",\"width\":2048,\"height\":1536,\"group_layout_id\":\"90071992547409930399\",\"is_group_layout\":1,\"id_in_group\":0,\"total_item_in_group\":3}"}}`,
			check: func(t *testing.T, m Message, x Extra, c Card) {
				if c.Type != model.MsgTypePhoto || c.Width != 2048 || c.Height != 1536 || c.HDURL != "https://photo.zadn.vn/hd.jpg" || c.Thumbnail != "https://photo.zadn.vn/thumb.jpg" || c.URL != "https://photo.zadn.vn/normal.jpg" || c.Caption != "Ảnh hoàng hôn" || c.AlbumID != "90071992547409930399" || !c.IsAlbum || c.AlbumIndex != 0 || c.AlbumTotal != 3 {
					t.Fatalf("photo HD/album fields lost: %+v", c)
				}
			},
		},
		{
			name: "F036_AlbumPhotoGroup",
			wire: `{"msgId":"90071992547409930401","cliMsgId":"90071992547409930402","uidFrom":"10","idTo":"42","ts":1780000004000,"msgType":"chat.photo.group","content":{"albumId":"90071992547409930499","items":[{"href":"https://photo.zadn.vn/1.jpg","thumb":"https://photo.zadn.vn/t1.jpg","width":800,"height":600},{"href":"https://photo.zadn.vn/2.jpg","thumb":"https://photo.zadn.vn/t2.jpg","width":600,"height":800}]}}`,
			check: func(t *testing.T, m Message, x Extra, c Card) {
				if c.Type != MsgTypePhotoGroup || !c.IsAlbum || c.AlbumID != "90071992547409930499" || c.AlbumTotal != 2 || len(c.Items) != 2 || c.Items[1].Width != 600 {
					t.Fatalf("album bundle lost: %+v", c)
				}
			},
		},
		{
			name: "F037_Video",
			wire: `{"msgId":"90071992547409930501","cliMsgId":"90071992547409930502","uidFrom":"10","idTo":"42","ts":1780000005000,"msgType":"chat.video.msg","content":{"href":"https://video.zadn.vn/clip.mp4","thumb":"https://photo.zadn.vn/poster.jpg","title":"Demo clip","params":"{\"duration\":45000,\"fileSize\":12582912,\"width\":1280,\"height\":720}"}}`,
			check: func(t *testing.T, m Message, x Extra, c Card) {
				if c.Type != model.MsgTypeVideo || c.URL != "https://video.zadn.vn/clip.mp4" || c.Thumbnail != "https://photo.zadn.vn/poster.jpg" || c.DurationMS != 45000 || c.Size != 12582912 || c.Width != 1280 || c.Height != 720 {
					t.Fatalf("video fields lost: %+v", c)
				}
			},
		},
		{
			name: "F038_GIF",
			wire: `{"msgId":"90071992547409930601","cliMsgId":"90071992547409930602","uidFrom":"10","idTo":"42","ts":1780000006000,"msgType":"chat.gif","content":{"href":"https://gif.zadn.vn/anim.gif","thumb":"https://gif.zadn.vn/small.jpg","params":"{\"width\":320,\"height\":240,\"gifUrl\":\"https://gif.zadn.vn/anim.gif\"}"}}`,
			check: func(t *testing.T, m Message, x Extra, c Card) {
				if c.Type != model.MsgTypeGIF || c.AnimURL != "https://gif.zadn.vn/anim.gif" || c.Width != 320 || c.Height != 240 || c.Thumbnail != "https://gif.zadn.vn/small.jpg" {
					t.Fatalf("gif fields lost: %+v", c)
				}
			},
		},
		{
			name: "F039_StaticSticker",
			wire: `{"msgId":"90071992547409930701","cliMsgId":"90071992547409930702","uidFrom":"10","idTo":"42","ts":1780000007000,"msgType":"chat.sticker","content":{"id":10551,"catId":402,"type":1,"stickerUrl":"https://sticker.zadn.vn/10551.png","checksum":"deadbeef"}}`,
			check: func(t *testing.T, m Message, x Extra, c Card) {
				if c.Type != model.MsgTypeSticker || c.Sticker == nil || c.Sticker.StickerID != "10551" || c.Sticker.CateID != "402" || c.Sticker.PackID != "402" || c.Sticker.Type != 1 || c.Sticker.Animated || c.Sticker.URL != "https://sticker.zadn.vn/10551.png" {
					t.Fatalf("static sticker lost: %+v %+v", c, c.Sticker)
				}
			},
		},
		{
			name: "F040_AnimatedSticker",
			wire: `{"msgId":"90071992547409930801","cliMsgId":"90071992547409930802","uidFrom":"10","idTo":"42","ts":1780000008000,"msgType":"chat.sticker","content":{"id":20888,"cateId":909,"packId":909,"type":3,"stickerUrl":"https://sticker.zadn.vn/20888.png","stickerWebpUrl":"https://sticker.zadn.vn/20888.webp","stickerSpriteUrl":"https://sticker.zadn.vn/20888_sprite.png","totalFrames":16,"duration":120}}`,
			check: func(t *testing.T, m Message, x Extra, c Card) {
				if c.Type != model.MsgTypeSticker || c.Sticker == nil || !c.Sticker.Animated || c.Sticker.AnimURL != "https://sticker.zadn.vn/20888.webp" || c.Sticker.SpriteURL != "https://sticker.zadn.vn/20888_sprite.png" || c.Sticker.TotalFrames != 16 || c.Sticker.FrameDurationMS != 120 || c.Sticker.PackID != "909" {
					t.Fatalf("animated sticker lost: %+v %+v", c, c.Sticker)
				}
			},
		},
		{
			name: "F041_Voice",
			wire: `{"msgId":"90071992547409930901","cliMsgId":"90071992547409930902","uidFrom":"10","idTo":"42","ts":1780000009000,"msgType":"chat.voice","content":{"href":"https://voice.zadn.vn/v1.m4a","params":"{\"duration\":15400,\"fileSize\":49152,\"voiceType\":6,\"waveform\":[10,25,60,40,15]}"}}`,
			check: func(t *testing.T, m Message, x Extra, c Card) {
				if c.Type != model.MsgTypeVoice || c.DurationMS != 15400 || c.Size != 49152 || c.Voice == nil || c.Voice.URL != "https://voice.zadn.vn/v1.m4a" || len(c.Voice.Waveform) != 5 || c.Voice.Waveform[2] != 60 || c.Voice.VoiceType != 6 {
					t.Fatalf("voice fields lost: %+v %+v", c, c.Voice)
				}
			},
		},
		{
			name: "F042_File",
			wire: `{"msgId":"90071992547409931001","cliMsgId":"90071992547409931002","uidFrom":"10","idTo":"42","ts":1780000010000,"msgType":"share.file","content":{"title":"hop-dong.docx","href":"https://files.zadn.vn/doc1","params":"{\"fileSize\":524288,\"mimeType\":\"application/vnd.openxmlformats-officedocument.wordprocessingml.document\",\"fileExt\":\"docx\",\"checksum\":\"sha256-xyz\"}"}}`,
			check: func(t *testing.T, m Message, x Extra, c Card) {
				if c.Type != model.MsgTypeFile || c.FileName != "hop-dong.docx" || c.Size != 524288 || c.FileExt != "docx" || c.Checksum != "sha256-xyz" || c.URL != "https://files.zadn.vn/doc1" {
					t.Fatalf("file fields lost: %+v", c)
				}
			},
		},
		{
			name: "F043_LinkPreview",
			wire: `{"msgId":"90071992547409931101","cliMsgId":"90071992547409931102","uidFrom":"10","idTo":"42","ts":1780000011000,"msgType":"chat.recommended","content":{"action":"recommened.link","href":"https://docs.example.org/guide","title":"Tài liệu hướng dẫn","description":"Mô tả ngắn","thumb":"https://docs.example.org/og.png"}}`,
			check: func(t *testing.T, m Message, x Extra, c Card) {
				if c.Type != model.MsgTypeLink || c.URL != "https://docs.example.org/guide" || c.Title != "Tài liệu hướng dẫn" || c.Description != "Mô tả ngắn" || c.Thumbnail != "https://docs.example.org/og.png" || c.Domain != "docs.example.org" {
					t.Fatalf("link preview lost: %+v", c)
				}
			},
		},
		{
			name: "F044_ContactCard",
			wire: `{"msgId":"90071992547409931201","cliMsgId":"90071992547409931202","uidFrom":"10","idTo":"42","ts":1780000012000,"msgType":"chat.recommended","content":{"action":"recommened.vip","title":"Zalo Cloud Official","thumb":"https://ava.zadn.vn/oa.jpg","params":"90071992547409931299","description":"{\"phone\":\"19001000\"}"}}`,
			check: func(t *testing.T, m Message, x Extra, c Card) {
				if c.Type != model.MsgTypeContact || c.Contact == nil || c.Contact.UID != "90071992547409931299" || c.Contact.Name != "Zalo Cloud Official" || c.Contact.Avatar != "https://ava.zadn.vn/oa.jpg" || c.Contact.Phone != "19001000" || !c.Contact.IsOA {
					t.Fatalf("contact card lost: %+v %+v", c, c.Contact)
				}
			},
		},
		{
			name: "F045_Location",
			wire: `{"msgId":"90071992547409931301","cliMsgId":"90071992547409931302","uidFrom":"10","idTo":"42","ts":1780000013000,"msgType":"chat.location.new","content":{"title":"Chợ Bến Thành","description":"Lê Lợi, Quận 1, TP.HCM","thumb":"https://map.zadn.vn/bt.png","params":"{\"latitude\":10.7725,\"longitude\":106.698,\"placeId\":\"bt-01\"}"}}`,
			check: func(t *testing.T, m Message, x Extra, c Card) {
				if c.Type != model.MsgTypeLocation || !c.HasLocation || c.Latitude != 10.7725 || c.Longitude != 106.698 || c.Address != "Lê Lợi, Quận 1, TP.HCM" || c.Thumbnail != "https://map.zadn.vn/bt.png" {
					t.Fatalf("location card lost: %+v", c)
				}
			},
		},
		{
			name: "F046_Poll",
			wire: `{"msgId":"90071992547409931401","cliMsgId":"90071992547409931402","uidFrom":"10","idTo":"42","ts":1780000014000,"msgType":"group.poll","content":{"params":"{\"poll_id\":\"90071992547409931488\",\"question\":\"Ăn gì trưa nay?\",\"creator\":\"90071992547409931477\",\"closed\":false,\"expired_time\":1785000000000,\"allow_multi_choices\":true,\"options\":[{\"option_id\":1,\"content\":\"Phở\",\"vote\":2},{\"option_id\":2,\"content\":\"Bún bò\",\"vote\":5}]}"}}`,
			check: func(t *testing.T, m Message, x Extra, c Card) {
				if c.Type != MsgTypePoll || c.Poll == nil || c.Poll.PollID != "90071992547409931488" || c.Poll.TotalVotes != 7 || !c.Poll.AllowMulti || len(c.Poll.Options) != 2 || c.Poll.Options[1].Content != "Bún bò" {
					t.Fatalf("poll card lost: %+v %+v", c, c.Poll)
				}
			},
		},
		{
			name: "F047_Reminder",
			wire: `{"msgId":"90071992547409931501","cliMsgId":"90071992547409931502","uidFrom":"10","idTo":"42","ts":1780000015000,"msgType":"chat.todo","content":{"title":"Review sprint","reminderId":"90071992547409931599","startTime":1781000000000,"params":"{\"repeat\":2,\"creatorId\":\"90071992547409931577\",\"responses\":[{\"uid\":\"90071992547409931566\",\"name\":\"Lan\",\"status\":\"1\"}]}"}}`,
			check: func(t *testing.T, m Message, x Extra, c Card) {
				if c.Type != MsgTypeReminder || c.Reminder == nil || c.Reminder.ID != "90071992547409931599" || c.Reminder.StartMS != 1781000000000 || c.Reminder.Repeat != 2 || c.Reminder.CreatorID != "90071992547409931577" || len(c.Reminder.Responses) != 1 || c.Reminder.Responses[0].Status != "accept" {
					t.Fatalf("reminder card lost: %+v %+v", c, c.Reminder)
				}
			},
		},
		{
			name: "F048_NotePinEvent",
			wire: `{"msgId":"90071992547409931601","cliMsgId":"90071992547409931602","uidFrom":"10","idTo":"42","ts":1780000016000,"msgType":"webchat","content":{"action":"msginfo.actionlist","title":"An đã ghim một tin nhắn","params":"{\"actions\":[{\"actionType\":\"action.open.grouptopic.detail\",\"actionData\":\"{\\\"topicId\\\":\\\"90071992547409931688\\\",\\\"global_msg_id\\\":\\\"90071992547409931677\\\",\\\"creatorId\\\":\\\"90071992547409931666\\\",\\\"pinAct\\\":1}\"}]}"}}`,
			check: func(t *testing.T, m Message, x Extra, c Card) {
				if m.Plain || c.Type != MsgTypeNotePin || c.NotePin == nil || c.NotePin.TopicID != "90071992547409931688" || c.NotePin.TargetMsgID != "90071992547409931677" || !c.NotePin.Pinned {
					t.Fatalf("note/pin event lost: plain=%v card=%+v np=%+v", m.Plain, c, c.NotePin)
				}
			},
		},
		{
			name: "F049_ProductCard",
			wire: `{"msgId":"90071992547409931701","cliMsgId":"90071992547409931702","uidFrom":"10","idTo":"42","ts":1780000017000,"msgType":"chat.webcontent.v2","content":{"zinstant_data":{"catalog_id":"90071992547409931788","product_id":"90071992547409931799","product_name":"Cà phê rang xay","price":"185000","currency_unit":"₫","description":"Gói 500g","product_photos":["https://cdn.zadn.vn/p1.jpg","https://cdn.zadn.vn/p2.jpg"]}}}`,
			check: func(t *testing.T, m Message, x Extra, c Card) {
				if c.Type != MsgTypeProduct || c.Product == nil || c.Product.CatalogID != "90071992547409931788" || c.Product.ProductID != "90071992547409931799" || c.Product.Price != "185000" || c.Product.Currency != "₫" || len(c.Product.Photos) != 2 {
					t.Fatalf("product card lost: %+v %+v", c, c.Product)
				}
			},
		},
		{
			name: "F050_TransferBankCard",
			wire: `{"msgId":"90071992547409931801","cliMsgId":"90071992547409931802","uidFrom":"10","idTo":"42","ts":1780000018000,"msgType":"chat.webcontent.v2","content":{"zinstant_data":{"account_id":"90071992547409931888","bin":"970436","bankName":"Vietcombank","bank_number":"0123456789","holder_name":"NGUYEN VAN A","amount":"250000","note":"Tiền ăn trưa"}}}`,
			check: func(t *testing.T, m Message, x Extra, c Card) {
				if c.Type != MsgTypeTransfer || c.Transfer == nil || c.Transfer.AccountID != "90071992547409931888" || c.Transfer.BankBIN != "970436" || c.Transfer.BankName != "Vietcombank" || c.Transfer.AccountNumber != "0123456789" || c.Transfer.HolderName != "NGUYEN VAN A" || c.Transfer.Amount != "250000" {
					t.Fatalf("transfer card lost: %+v %+v", c, c.Transfer)
				}
			},
		},
		{
			name: "F051_ForwardBundle",
			wire: `{"msgId":"90071992547409931901","cliMsgId":"90071992547409931902","uidFrom":"10","idTo":"42","ts":1780000019000,"msgType":"chat.forward","content":{"title":"Tin nhắn chuyển tiếp","sourceThreadId":"90071992547409931988","sourceName":"Nhóm Dự Án","items":[{"msgId":"90071992547409931991","msgType":"webchat","uidFrom":"90071992547409931992","dName":"Minh","text":"Bản thiết kế xong rồi","source":"group"},{"msgId":"90071992547409931993","msgType":"chat.photo","uidFrom":"90071992547409931994","dName":"Hoa","href":"https://photo.zadn.vn/fwd.jpg","source":"group"}]}}`,
			check: func(t *testing.T, m Message, x Extra, c Card) {
				if c.Type != MsgTypeForward || c.Forward == nil || c.Forward.SourceThreadID != "90071992547409931988" || c.Forward.Count != 2 || len(c.Forward.Items) != 2 || c.Forward.Items[0].AuthorID != "90071992547409931992" || c.Forward.Items[1].Type != model.MsgTypePhoto || len(c.Items) != 2 {
					t.Fatalf("forward bundle lost: %+v %+v", c, c.Forward)
				}
			},
		},
		{
			name: "F052_GroupSystemEvent",
			wire: `{"msgId":"90071992547409932001","cliMsgId":"90071992547409932002","uidFrom":"10","idTo":"42","ts":1780000020000,"msgType":"webchat","content":{"action":"msginfo.actionlist","title":"An đã thêm Bình vào nhóm","params":"{\"action\":\"add_member\",\"actorId\":\"90071992547409932088\",\"actorName\":\"An\",\"updateMembers\":[{\"id\":\"90071992547409932099\",\"dName\":\"Bình\"}]}"}}`,
			check: func(t *testing.T, m Message, x Extra, c Card) {
				if m.Plain || c.Type != MsgTypeGroupEvent || c.SystemEvent == nil || c.SystemEvent.Action != "add_member" || c.SystemEvent.ActorID != "90071992547409932088" || len(c.SystemEvent.Targets) != 1 || c.SystemEvent.Targets[0].UID != "90071992547409932099" || c.SystemEvent.Targets[0].Name != "Bình" {
					t.Fatalf("group system event lost: plain=%v card=%+v ev=%+v", m.Plain, c, c.SystemEvent)
				}
			},
		},
		{
			name: "F053_CallLogCard",
			wire: `{"msgId":"90071992547409932101","cliMsgId":"90071992547409932102","uidFrom":"10","idTo":"42","ts":1780000021000,"msgType":"chat.recommended","content":{"action":"recommened.misscall","title":"Cuộc gọi video nhỡ","params":"{\"callId\":\"90071992547409932188\",\"isVideo\":true,\"durationSec\":0}"}}`,
			check: func(t *testing.T, m Message, x Extra, c Card) {
				if c.Type != MsgTypeCall || c.Call == nil || c.Call.CallID != "90071992547409932188" || c.Call.CallType != "video" || !c.Call.Missed || c.Call.Direction != "missed" {
					t.Fatalf("call card lost: %+v %+v", c, c.Call)
				}
			},
		},
		{
			name: "F054_OAZinstantTemplate",
			wire: `{"msgId":"90071992547409932201","cliMsgId":"90071992547409932202","uidFrom":"10","idTo":"42","ts":1780000022000,"msgType":"chat.webcontent.v2","content":{"title":"Thông báo đơn hàng","description":"Đơn #998 đang giao","thumb":"https://oa.zadn.vn/banner.png","zinstant_data":{"template_id":"tpl_order_v2","actions":[{"title":"Xem chi tiết","actionType":"open_url","url":"https://shop.example.org/998"}]}}}`,
			check: func(t *testing.T, m Message, x Extra, c Card) {
				if c.Type != MsgTypeZinstantV2 || c.Template == nil || c.Template.Format != "zinstant_v2" || c.Template.TemplateID != "tpl_order_v2" || len(c.Template.Actions) != 1 || c.Template.Actions[0].URL != "https://shop.example.org/998" {
					t.Fatalf("OA/Zinstant template lost: %+v %+v", c, c.Template)
				}
			},
		},
		{
			name: "F056_UnknownBounded",
			wire: `{"msgId":"90071992547409932301","cliMsgId":"90071992547409932302","uidFrom":"10","idTo":"42","ts":1780000023000,"msgType":"chat.future.v9","content":{"title":"Thẻ tương lai","customId":"90071992547409932388"}}`,
			check: func(t *testing.T, m Message, x Extra, c Card) {
				if c.Type != "chat.future.v9" || !c.Unknown || !strings.Contains(string(c.RawPayload), "90071992547409932388") {
					t.Fatalf("unknown bounded payload lost: %+v", c)
				}
			},
		},
	}

	j := memoryJournal()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var wireMsg model.Message
			if err := json.Unmarshal([]byte(tc.wire), &wireMsg); err != nil {
				t.Fatalf("unmarshal wire: %v", err)
			}
			msg := FromModel(wireMsg, "90071992547409939999", tc.self)
			off, err := j.append(0, -1, msg)
			if err != nil {
				t.Fatalf("journal append: %v", err)
			}
			page, _, err := j.page(0, off, 1)
			if err != nil || len(page) != 1 {
				t.Fatalf("journal page: %v %d", err, len(page))
			}
			got := page[0]
			if got.ThreadID != "90071992547409939999" {
				t.Fatalf("thread ID lost: %q", got.ThreadID)
			}
			tc.check(t, got, got.Details(), got.Card())
		})
	}
}

func TestF055RecalledAndF056ExpiredClearSensitiveData(t *testing.T) {
	wire := `{"msgId":"90071992547409933001","cliMsgId":"90071992547409933002","uidFrom":"10","idTo":"42","ts":1780000030000,"ttl":5000,"msgType":"chat.photo","content":{"href":"https://photo.zadn.vn/secret.jpg","thumb":"https://photo.zadn.vn/secret_t.jpg","title":"Ảnh mật"},"quote":{"ownerId":"90071992547409933003","globalMsgId":"90071992547409933004","cliMsgId":"90071992547409933005","cliMsgType":2,"ts":1780000029000,"msg":"Tin gốc nhạy cảm","attach":"{\"thumb\":\"https://photo.zadn.vn/q.jpg\"}"}}`
	var wireMsg model.Message
	if err := json.Unmarshal([]byte(wire), &wireMsg); err != nil {
		t.Fatal(err)
	}
	recalled := FromModel(wireMsg, "42", true)
	recalled.Recall()
	if !recalled.Recalled || recalled.Expired || recalled.Extra != "" || recalled.Thumb != "" || recalled.Quote != "" || recalled.QuoteInfo() != nil || recalled.QuoteRef().MsgID != "" {
		t.Fatalf("recalled tombstone leaked fields: %+v", recalled)
	}
	rc := recalled.Card()
	if rc.Type != model.MsgTypeUndo || !rc.Recalled || rc.Expired || rc.URL != "" || rc.Thumbnail != "" {
		t.Fatalf("recalled card leaked: %+v", rc)
	}

	expired := FromModel(wireMsg, "42", false)
	if !expired.Expire(1780000036000) {
		t.Fatal("expected TTL expiry")
	}
	if !expired.Recalled || !expired.Expired || expired.Extra != "" || expired.Thumb != "" || expired.Quote != "" || expired.Text != expiredPreview {
		t.Fatalf("expired message leaked fields: %+v", expired)
	}
	ec := expired.Card()
	if !ec.Recalled || !ec.Expired || ec.URL != "" {
		t.Fatalf("expired card state wrong: %+v", ec)
	}
}

func TestAlbumGroupingAndMediaQuoteMetadata(t *testing.T) {
	makePhoto := func(id, uid, album string, idx, total int, at int64, self bool) Message {
		wire := `{"msgId":"` + id + `","cliMsgId":"c` + id + `","uidFrom":"` + uid + `","idTo":"42","ts":` + strconvFormat(at) + `,"msgType":"chat.photo","content":{"href":"https://photo.zadn.vn/` + id + `.jpg","thumb":"https://photo.zadn.vn/t` + id + `.jpg","params":"{\"group_layout_id\":\"` + album + `\",\"is_group_layout\":1,\"id_in_group\":` + strconvFormat(int64(idx)) + `,\"total_item_in_group\":` + strconvFormat(int64(total)) + `}"}}`
		var m model.Message
		if err := json.Unmarshal([]byte(wire), &m); err != nil {
			t.Fatal(err)
		}
		return FromModel(m, "42", self)
	}
	// Newest-first timeline page with 3 photos in one album (arrived out of index order) + 1 photo from another sender.
	page := []Message{
		makePhoto("90071992547409934003", "10", "alb-1", 2, 3, 300, false),
		makePhoto("90071992547409934001", "10", "alb-1", 0, 3, 100, false),
		makePhoto("90071992547409934002", "10", "alb-1", 1, 3, 200, false),
		makePhoto("90071992547409934004", "11", "alb-1", 0, 1, 400, false),
	}
	runs := GroupAlbums(page)
	if len(runs) != 1 || runs[0].AlbumID != "alb-1" || runs[0].Total != 3 || len(runs[0].Indices) != 3 {
		t.Fatalf("unexpected album runs: %+v", runs)
	}
	if runs[0].Indices[0] != 1 || runs[0].Indices[1] != 2 || runs[0].Indices[2] != 0 {
		t.Fatalf("album indices not sorted by AlbumIndex: %+v", runs[0].Indices)
	}

	// Media quote metadata survives even with large Attach + >2^53 IDs.
	quoteWire := `{"msgId":"90071992547409935001","globalMsgId":"90071992547409935099","cliMsgId":"90071992547409935002","uidFrom":"90071992547409935003","idTo":"42","ts":1780000050000,"msgType":"webchat","content":"Xem file này nhé","quote":{"ownerId":"90071992547409935004","globalMsgId":"90071992547409935005","cliMsgId":"90071992547409935006","cliMsgType":19,"ts":1780000049000,"fromD":"Lan","msg":"","attach":"{\"title\":\"bao-cao-q4.pdf\",\"href\":\"https://files.zadn.vn/q4.pdf\",\"thumb\":\"https://files.zadn.vn/q4.png\"}"}}`
	var qm model.Message
	if err := json.Unmarshal([]byte(quoteWire), &qm); err != nil {
		t.Fatal(err)
	}
	msg := FromModel(qm, "42", false)
	if msg.GlobalMsgID() != "90071992547409935099" || msg.Quote != "[Tệp] bao-cao-q4.pdf" {
		t.Fatalf("globalId or media quote preview failed: %+v", msg)
	}
	qi := msg.QuoteInfo()
	if qi == nil || qi.MsgType != model.MsgTypeFile || qi.MsgID != "90071992547409935005" || qi.CliMsgID != "90071992547409935006" || qi.OwnerID != "90071992547409935004" || qi.SenderName != "Lan" || qi.FileName != "bao-cao-q4.pdf" || qi.Thumbnail != "https://files.zadn.vn/q4.png" {
		t.Fatalf("media QuoteInfo lost: %+v", qi)
	}
	_ = time.Now()
}

func strconvFormat(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestMsgTypeFromCliMsgTypeAllPCCodes(t *testing.T) {
	cases := []struct {
		code int
		want model.MsgType
	}{
		// model.MsgType.CliMsgType() values
		{1, model.MsgTypeText},
		{2, model.MsgTypePhoto},
		{3, model.MsgTypeVoice},
		{4, model.MsgTypeSticker},
		{5, model.MsgTypeVideo},
		{6, model.MsgTypeLocation},
		{7, model.MsgTypeGIF},
		{17, model.MsgTypeContact},
		{19, model.MsgTypeFile},
		// Zalo PC CLI_MSG_TYPE_* wire codes
		{31, model.MsgTypeVoice},
		{32, model.MsgTypePhoto},
		{36, model.MsgTypeSticker},
		{37, MsgTypeDoodle},
		{38, model.MsgTypeContact},
		{40, model.MsgTypeLink},
		{43, model.MsgTypeLocation},
		{44, model.MsgTypeVideo},
		{45, model.MsgTypeUndo},
		{46, model.MsgTypeFile},
		{49, model.MsgTypeGIF},
		{52, MsgTypeZinstant},
		{61, MsgTypeZinstantV2},
		// Unknown codes
		{0, ""},
		{999, ""},
	}
	for _, tc := range cases {
		if got := MsgTypeFromCliMsgType(tc.code); got != tc.want {
			t.Errorf("MsgTypeFromCliMsgType(%d) = %q, want %q", tc.code, got, tc.want)
		}
	}
}

func TestNotePinUnpinPinAct2AndNestedActionData(t *testing.T) {
	unpinWire := `{"msgId":"90071992547409936001","cliMsgId":"90071992547409936002","uidFrom":"10","idTo":"42","ts":1780000060000,"msgType":"webchat","content":{"action":"msginfo.actionlist","title":"An đã bỏ ghim một tin nhắn","params":"{\"actions\":[{\"actionType\":\"action.open.grouptopic.detail\",\"actionData\":\"{\\\"topicId\\\":\\\"90071992547409936088\\\",\\\"global_msg_id\\\":\\\"90071992547409936077\\\",\\\"creatorId\\\":\\\"90071992547409936066\\\",\\\"pinAct\\\":2}\"}]}"}}`
	var m model.Message
	if err := json.Unmarshal([]byte(unpinWire), &m); err != nil {
		t.Fatal(err)
	}
	got := FromModel(m, "42", false).Card()
	if got.Type != MsgTypeNotePin || got.NotePin == nil {
		t.Fatalf("expected NotePin card, got %+v", got)
	}
	if got.NotePin.Pinned {
		t.Fatalf("expected pinAct:2 unpin event to have Pinned=false, got %+v", got.NotePin)
	}
	if got.NotePin.Kind != "unpin" || got.NotePin.TargetMsgID != "90071992547409936077" || got.NotePin.TopicID != "90071992547409936088" {
		t.Fatalf("unexpected unpin NotePin fields: %+v", got.NotePin)
	}

	// pinAct: 0 also sets Pinned=false, and nested actionData.pinned fallback is respected.
	fallbackWire := `{"msgId":"90071992547409936011","cliMsgId":"90071992547409936012","uidFrom":"10","idTo":"42","ts":1780000061000,"msgType":"group.pin","content":{"title":"Gỡ ghim","params":"{\"actions\":[{\"actionType\":\"action.open.grouptopic.detail\",\"actionData\":\"{\\\"topicId\\\":\\\"t1\\\",\\\"global_msg_id\\\":\\\"m1\\\",\\\"pinned\\\":false}\"}]}"}}`
	var m2 model.Message
	if err := json.Unmarshal([]byte(fallbackWire), &m2); err != nil {
		t.Fatal(err)
	}
	got2 := FromModel(m2, "42", false).Card()
	if got2.NotePin == nil || got2.NotePin.Pinned {
		t.Fatalf("expected nested actionData.pinned=false to clear Pinned, got %+v", got2.NotePin)
	}
}

func TestQuotePreviewReadsParamsFileName(t *testing.T) {
	wire := `{"msgId":"90071992547409937001","cliMsgId":"90071992547409937002","uidFrom":"10","idTo":"42","ts":1780000070000,"msgType":"webchat","content":"Xem lại file","quote":{"ownerId":"20","globalMsgId":"90071992547409937005","cliMsgId":"90071992547409937006","cliMsgType":46,"ts":1780000069000,"fromD":"Bình","msg":"","attach":"{\"title\":\"Tài liệu đính kèm\",\"params\":\"{\\\"fileName\\\":\\\"hop-dong-2026.pdf\\\"}\"}"}}`
	var m model.Message
	if err := json.Unmarshal([]byte(wire), &m); err != nil {
		t.Fatal(err)
	}
	msg := FromModel(m, "42", false)
	qi := msg.QuoteInfo()
	if qi == nil {
		t.Fatal("expected QuoteInfo")
	}
	if qi.MsgType != model.MsgTypeFile {
		t.Fatalf("cliMsgType=46 mapped to %q, want %q", qi.MsgType, model.MsgTypeFile)
	}
	if qi.FileName != "hop-dong-2026.pdf" {
		t.Fatalf("expected QuoteInfo.FileName from params.fileName, got %q (title=%q)", qi.FileName, qi.Title)
	}
}

func TestCardParserParityOATransferAndTemplateRows(t *testing.T) {
	// F-044 OA action variants
	for _, act := range []string{"recommened.vip", "recommened.oa", "recommended.oa"} {
		m := model.Message{MsgID: "1", MsgType: model.MsgTypeContact, RawContent: json.RawMessage(`{"action":"` + act + `","params":"302","title":"Zalo OA"}`)}
		c := Message{Extra: Metadata(m)}.Card()
		if c.Contact == nil || !c.Contact.IsOA {
			t.Fatalf("action %q did not set Contact.IsOA=true: %+v", act, c.Contact)
		}
	}

	// F-050 Transfer numAccBank / nameAccBank keys
	trMsg := model.Message{MsgID: "2", MsgType: MsgTypeTransfer, RawContent: json.RawMessage(`{"bankName":"MB Bank","binBank":"970422","numAccBank":"0999888777","nameAccBank":"TRAN D"}`)}
	tr := Message{Extra: Metadata(trMsg)}.Card()
	if tr.Transfer == nil || tr.Transfer.AccountNumber != "0999888777" || tr.Transfer.HolderName != "TRAN D" || tr.Transfer.BankBIN != "970422" {
		t.Fatalf("transfer card missed numAccBank/nameAccBank: %+v", tr.Transfer)
	}

	// F-054 OA subtitle fallback + rows packed into Template.Data
	oaMsg := model.Message{MsgID: "3", MsgType: MsgTypeOA, RawContent: json.RawMessage(`{"title":"Thông báo","subtitle":"Khu vực Q.1","rows":[{"key":"Ngày","value":"20/12"}]}`)}
	oa := Message{Extra: Metadata(oaMsg)}.Card()
	if oa.Template == nil || oa.Template.Subtitle != "Khu vực Q.1" || !strings.Contains(string(oa.Template.Data), "20/12") {
		t.Fatalf("OA template missed subtitle/rows data: %+v", oa.Template)
	}
}
