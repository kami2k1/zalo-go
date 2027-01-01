package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestArchiveReopenAndIsolation(t *testing.T) {
	root := t.TempDir()
	a, e := openArchive(root, "100")
	if e != nil {
		t.Fatal(e)
	}
	s := inbox.NewPrivate()
	defer s.Close()
	s.SetSink(a)
	const body = "Dữ liệu mẫu riêng tư 123 🔥"
	for i := 1; i <= 73; i++ {
		m := event.GroupMessage{GroupID: "g23", Message: model.Message{MsgID: model.ID(strconv.Itoa(i)), TimestampMS: int64(i), MsgType: model.MsgTypeText, Content: body, Quote: &model.QuoteData{Msg: "Xin chào"}}}
		s.Add(m)
		s.Add(m)
	}
	s.Recall("23", "72")
	a.Put("23", inbox.Message{ID: "72", At: 72, Text: "stale"})
	a.Put("23", inbox.Message{ID: "ttl", At: 80, Transient: true, Text: "temp"})
	a.Put("u23", inbox.Message{ID: "72", At: 72, Text: "direct"})
	if err := a.savePrefs(accountPrefs{Drafts: map[model.ID]string{"23": body}, Pins: map[model.ID]bool{"23": true}, Selected: "23", Dark: true}); err != nil {
		t.Fatal(err)
	}
	s.SetSink(nil)
	if err := a.close(); err != nil {
		t.Fatal(err)
	}
	raw, e := os.ReadFile(filepath.Join(a.dir, "history.db"))
	if e != nil || bytes.Contains(raw, []byte(body)) {
		t.Fatal("plaintext found or data missing")
	}
	a, e = openArchive(root, "100")
	if e != nil {
		t.Fatal(e)
	}
	defer a.close()
	p, e := a.prefs()
	if e != nil || !p.Pins["23"] || p.Drafts["23"] != body || p.Selected != "23" || !p.Dark {
		t.Fatal("preferences lost", e)
	}
	var cursor inbox.Message
	total := 0
	for j := 0; j < 4; j++ {
		page, err := a.page(t.Context(), "23", cursor)
		if err != nil {
			t.Fatal(err)
		}
		if len(page) == 0 {
			break
		}
		if len(page) > 32 {
			t.Fatal("unbounded page")
		}
		for _, m := range page {
			if m.ID == "72" || m.Text != body || m.Quote != "Xin chào" || m.At >= cursor.At && cursor.ID != "" {
				t.Fatal("recall, ordering, or quote lost")
			}
			cursor = m
			total++
		}
	}
	if total != 72 {
		t.Fatalf("saved %d records", total)
	}
	fromServer := []inbox.Message{{ID: "72", Text: "old", Plain: true}, {ID: "73", Text: "new"}}
	if err := a.redact(t.Context(), "23", fromServer); err != nil || !fromServer[0].Recalled || fromServer[0].Text == "old" || fromServer[1].Recalled {
		t.Fatal("stale response restored message", err)
	}
	d, e := a.page(t.Context(), "u23", inbox.Message{})
	if e != nil || len(d) != 1 || d[0].Text != "direct" {
		t.Fatal("direct/group conflict")
	}
	other, e := openArchive(root, "101")
	if e != nil {
		t.Fatal(e)
	}
	defer other.close()
	if page, err := other.page(t.Context(), "23", inbox.Message{}); err != nil || len(page) > 0 {
		t.Fatal("account mixing")
	}
	if _, err := a.db.Exec("UPDATE history SET body=x'00' WHERE hidden=0"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.page(t.Context(), "23", inbox.Message{}); err == nil {
		t.Fatal("accepted corrupt ciphertext")
	}
}

func TestArchiveClearThreadHistoryDoesNotTouchOtherThreads(t *testing.T) {
	a, err := openArchive(t.TempDir(), "clear-owner")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	a.Put("23", inbox.Message{ID: "g-1", At: 10, Text: "nhóm"})
	a.Put("u23", inbox.Message{ID: "u-1", At: 11, Text: "riêng"})
	if err := a.Flush(); err != nil {
		t.Fatal(err)
	}
	if err := a.ClearThreadHistory("23"); err != nil {
		t.Fatal(err)
	}
	if got, err := a.page(t.Context(), "23", inbox.Message{}); err != nil || len(got) != 0 {
		t.Fatalf("deleted thread still has history: len=%d err=%v", len(got), err)
	}
	if got, err := a.page(t.Context(), "u23", inbox.Message{}); err != nil || len(got) != 1 || got[0].ID != "u-1" {
		t.Fatalf("clear removed another thread: got=%+v err=%v", got, err)
	}
}
func TestArchiveLivePaging(t *testing.T) {
	oldG, oldNet, oldSel, oldLive, oldPeople, oldInfo, oldW, oldH := groups, online, selected, live, people, infoOpen, W, H
	oldOff, oldHov, oldQ, oldU := offset, hovering, query, unread
	defer func() {
		groups, online, selected, live, people, infoOpen, W, H = oldG, oldNet, oldSel, oldLive, oldPeople, oldInfo, oldW, oldH
		offset, hovering, query, unread = oldOff, oldHov, oldQ, oldU
	}()
	dir := t.TempDir()
	a, err := openArchive(dir, "42")
	if err != nil {
		t.Fatal(err)
	}
	for i := range 70 {
		a.Put("u1", inbox.Message{ID: strconv.Itoa(i), At: int64(i), Text: "Test"})
	}
	if err = a.close(); err != nil {
		t.Fatal(err)
	}
	a, err = openArchive(dir, "42")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("u1", "Bạn", 0)
	selected = 0
	live = true
	groups = &groupView{store: s, rows: []inbox.Row{{ID: "u1", Direct: true}}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	wg := &sync.WaitGroup{}
	online = &network{archive: a, ctx: ctx, wg: wg, ready: make(chan syncResult, 2)}
	fetch := func() {
		t.Helper()
		online.due = time.Now().Add(-time.Second)
		online.tick()
		wg.Wait()
		for len(online.ready) > 0 {
			online.tick()
		}
		if groups.syncing {
			t.Fatal("sync did not complete")
		}
	}
	online.schedule("u1")
	fetch()
	if len(groups.page) != 32 || groups.page[0].ID != "69" {
		t.Fatal("first page")
	}
	groups.pageOffset = 31
	groups.scroll(1)
	fetch()
	if len(groups.page) != 64 || groups.pageOffset != 32 {
		t.Fatal("older page")
	}
	s.Recall("u1", "36")
	groups.store.ApplyChanges(0, groups.page)
	if !groups.page[33].Recalled {
		t.Fatal("missed recall of archived message")
	}
}

func TestArchiveAll24CardTypesAndLargeIDsRoundTrip(t *testing.T) {
	root := t.TempDir()
	ownerID := model.ID("90071992547409938001")
	threadID := model.ID("90071992547409938002")

	a, err := openArchive(root, ownerID)
	if err != nil {
		t.Fatal(err)
	}
	s := inbox.NewPrivate()
	defer s.Close()
	s.SetSink(a)

	wires := []struct {
		id       string
		wire     string
		self     bool
		wantType model.MsgType
		check    func(t *testing.T, m inbox.Message, x inbox.Extra, c inbox.Card)
	}{
		{
			id: "90071992547409938101", wantType: model.MsgTypeText, self: true,
			wire: `{"msgId":"90071992547409938101","globalMsgId":"90071992547409938199","cliMsgId":"90071992547409938102","uidFrom":"90071992547409938001","idTo":"90071992547409938002","dName":"Tôi","ts":1780000101000,"msgType":"webchat","content":"Tin text chuẩn mật khẩu riêng tư\nDòng 2","mentions":[{"uid":"90071992547409938105","pos":0,"len":3,"type":0}],"textProperties":"{\"styles\":[{\"start\":0,\"len\":8,\"st\":\"b\"}],\"urgency\":1}","quote":{"ownerId":"90071992547409938106","globalMsgId":"90071992547409938107","cliMsgId":"90071992547409938108","cliMsgType":2,"ts":1780000100000,"fromD":"Hoa","msg":"","attach":"{\"thumb\":\"https://photo.zadn.vn/q.jpg\",\"title\":\"Ảnh gốc\"}"}}`,
			check: func(t *testing.T, m inbox.Message, x inbox.Extra, c inbox.Card) {
				if m.GlobalMsgID() != "90071992547409938199" || m.ClientID != "90071992547409938102" || m.ThreadID != threadID.String() {
					t.Fatalf("large IDs lost: %+v", m)
				}
				if m.Status != inbox.StatusSeen || x.Urgency != model.UrgencyImportant || len(x.Styles) != 1 || len(x.Mentions) != 1 || x.Mentions[0].UID != "90071992547409938105" {
					t.Fatalf("status/styles/mentions lost: status=%s extra=%+v", m.Status, x)
				}
				qi := m.QuoteInfo()
				if qi == nil || qi.MsgType != model.MsgTypePhoto || qi.MsgID != "90071992547409938107" || qi.Thumbnail != "https://photo.zadn.vn/q.jpg" {
					t.Fatalf("quote metadata lost: %+v", qi)
				}
			},
		},
		{
			id: "90071992547409938102", wantType: model.MsgTypePhoto,
			wire: `{"msgId":"90071992547409938102","cliMsgId":"c2","uidFrom":"20","idTo":"90071992547409938002","ts":1780000102000,"msgType":"chat.photo","content":{"href":"https://photo.zadn.vn/p1.jpg","thumb":"https://photo.zadn.vn/t1.jpg","title":"Album 1","params":"{\"hd\":\"https://photo.zadn.vn/hd1.jpg\",\"width\":1600,\"height\":900,\"group_layout_id\":\"alb-archive\",\"is_group_layout\":1,\"id_in_group\":0,\"total_item_in_group\":2}"}}`,
			check: func(t *testing.T, m inbox.Message, x inbox.Extra, c inbox.Card) {
				if c.HDURL != "https://photo.zadn.vn/hd1.jpg" || c.AlbumID != "alb-archive" || c.AlbumTotal != 2 || c.Width != 1600 {
					t.Fatalf("photo/album lost: %+v", c)
				}
			},
		},
		{
			id: "90071992547409938103", wantType: model.MsgTypePhoto,
			wire: `{"msgId":"90071992547409938103","cliMsgId":"c3","uidFrom":"20","idTo":"90071992547409938002","ts":1780000103000,"msgType":"chat.photo","content":{"href":"https://photo.zadn.vn/p2.jpg","thumb":"https://photo.zadn.vn/t2.jpg","params":"{\"group_layout_id\":\"alb-archive\",\"is_group_layout\":1,\"id_in_group\":1,\"total_item_in_group\":2}"}}`,
			check: func(t *testing.T, m inbox.Message, x inbox.Extra, c inbox.Card) {
				if c.AlbumID != "alb-archive" || c.AlbumIndex != 1 {
					t.Fatalf("album item 2 lost: %+v", c)
				}
			},
		},
		{
			id: "90071992547409938104", wantType: model.MsgTypeVideo,
			wire: `{"msgId":"90071992547409938104","cliMsgId":"c4","uidFrom":"20","idTo":"90071992547409938002","ts":1780000104000,"msgType":"chat.video.msg","content":{"href":"https://video.zadn.vn/v.mp4","thumb":"https://video.zadn.vn/p.jpg","params":"{\"duration\":30000,\"fileSize\":2097152}"}}`,
			check: func(t *testing.T, m inbox.Message, x inbox.Extra, c inbox.Card) {
				if c.DurationMS != 30000 || c.Size != 2097152 || c.Thumbnail != "https://video.zadn.vn/p.jpg" {
					t.Fatalf("video lost: %+v", c)
				}
			},
		},
		{
			id: "90071992547409938105", wantType: model.MsgTypeGIF,
			wire: `{"msgId":"90071992547409938105","cliMsgId":"c5","uidFrom":"20","idTo":"90071992547409938002","ts":1780000105000,"msgType":"chat.gif","content":{"href":"https://gif.zadn.vn/g.gif","params":"{\"width\":200,\"height\":150}"}}`,
			check: func(t *testing.T, m inbox.Message, x inbox.Extra, c inbox.Card) {
				if c.AnimURL != "https://gif.zadn.vn/g.gif" || c.Width != 200 || c.Height != 150 {
					t.Fatalf("gif lost: %+v", c)
				}
			},
		},
		{
			id: "90071992547409938106", wantType: model.MsgTypeSticker,
			wire: `{"msgId":"90071992547409938106","cliMsgId":"c6","uidFrom":"20","idTo":"90071992547409938002","ts":1780000106000,"msgType":"chat.sticker","content":{"id":101,"cateId":202,"type":2,"stickerUrl":"https://s.zadn.vn/101.png","stickerWebpUrl":"https://s.zadn.vn/101.webp"}}`,
			check: func(t *testing.T, m inbox.Message, x inbox.Extra, c inbox.Card) {
				if c.Sticker == nil || !c.Sticker.Animated || c.Sticker.StickerID != "101" || c.Sticker.CateID != "202" || c.Sticker.AnimURL != "https://s.zadn.vn/101.webp" {
					t.Fatalf("sticker lost: %+v", c.Sticker)
				}
			},
		},
		{
			id: "90071992547409938107", wantType: model.MsgTypeVoice,
			wire: `{"msgId":"90071992547409938107","cliMsgId":"c7","uidFrom":"20","idTo":"90071992547409938002","ts":1780000107000,"msgType":"chat.voice","content":{"href":"https://v.zadn.vn/a.m4a","params":"{\"duration\":9500,\"fileSize\":16384,\"waveform\":[5,12,30]}"}}`,
			check: func(t *testing.T, m inbox.Message, x inbox.Extra, c inbox.Card) {
				if c.Voice == nil || len(c.Voice.Waveform) != 3 || c.DurationMS != 9500 || c.Size != 16384 {
					t.Fatalf("voice lost: %+v", c.Voice)
				}
			},
		},
		{
			id: "90071992547409938108", wantType: model.MsgTypeFile,
			wire: `{"msgId":"90071992547409938108","cliMsgId":"c8","uidFrom":"20","idTo":"90071992547409938002","ts":1780000108000,"msgType":"share.file","content":{"title":"spec.pdf","href":"https://f.zadn.vn/spec.pdf","params":"{\"fileSize\":9999,\"mimeType\":\"application/pdf\",\"checksum\":\"md5-1\"}"}}`,
			check: func(t *testing.T, m inbox.Message, x inbox.Extra, c inbox.Card) {
				if c.FileName != "spec.pdf" || c.Size != 9999 || c.MIME != "application/pdf" || c.Checksum != "md5-1" {
					t.Fatalf("file lost: %+v", c)
				}
			},
		},
		{
			id: "90071992547409938109", wantType: model.MsgTypeLink,
			wire: `{"msgId":"90071992547409938109","cliMsgId":"c9","uidFrom":"20","idTo":"90071992547409938002","ts":1780000109000,"msgType":"chat.recommended","content":{"action":"recommened.link","href":"https://zalo.me/pc","title":"Zalo PC","description":"Desc","thumb":"https://zalo.me/t.png"}}`,
			check: func(t *testing.T, m inbox.Message, x inbox.Extra, c inbox.Card) {
				if c.Domain != "zalo.me" || c.Title != "Zalo PC" || c.Description != "Desc" {
					t.Fatalf("link lost: %+v", c)
				}
			},
		},
		{
			id: "90071992547409938110", wantType: model.MsgTypeContact,
			wire: `{"msgId":"90071992547409938110","cliMsgId":"c10","uidFrom":"20","idTo":"90071992547409938002","ts":1780000110000,"msgType":"chat.recommended","content":{"action":"recommened.user","title":"Minh Trần","thumb":"https://ava.zadn.vn/m.jpg","params":"90071992547409938190","description":"{\"phone\":\"0911223344\"}"}}`,
			check: func(t *testing.T, m inbox.Message, x inbox.Extra, c inbox.Card) {
				if c.Contact == nil || c.Contact.UID != "90071992547409938190" || c.Contact.Phone != "0911223344" {
					t.Fatalf("contact lost: %+v", c.Contact)
				}
			},
		},
		{
			id: "90071992547409938111", wantType: model.MsgTypeLocation,
			wire: `{"msgId":"90071992547409938111","cliMsgId":"c11","uidFrom":"20","idTo":"90071992547409938002","ts":1780000111000,"msgType":"chat.location.new","content":{"title":"Hồ Gươm","description":"Hoàn Kiếm, Hà Nội","params":"{\"latitude\":21.0285,\"longitude\":105.8542}"}}`,
			check: func(t *testing.T, m inbox.Message, x inbox.Extra, c inbox.Card) {
				if !c.HasLocation || c.Latitude != 21.0285 || c.Longitude != 105.8542 || c.Address != "Hoàn Kiếm, Hà Nội" {
					t.Fatalf("location lost: %+v", c)
				}
			},
		},
		{
			id: "90071992547409938112", wantType: inbox.MsgTypePoll,
			wire: `{"msgId":"90071992547409938112","cliMsgId":"c12","uidFrom":"20","idTo":"90071992547409938002","ts":1780000112000,"msgType":"group.poll","content":{"params":"{\"poll_id\":\"90071992547409938192\",\"question\":\"Đi đâu?\",\"options\":[{\"option_id\":1,\"content\":\"Đà Lạt\",\"vote\":4}]}"}}`,
			check: func(t *testing.T, m inbox.Message, x inbox.Extra, c inbox.Card) {
				if c.Poll == nil || c.Poll.PollID != "90071992547409938192" || c.Poll.TotalVotes != 4 {
					t.Fatalf("poll lost: %+v", c.Poll)
				}
			},
		},
		{
			id: "90071992547409938113", wantType: inbox.MsgTypeReminder,
			wire: `{"msgId":"90071992547409938113","cliMsgId":"c13","uidFrom":"20","idTo":"90071992547409938002","ts":1780000113000,"msgType":"chat.todo","content":{"title":"Họp giao ban","reminderId":"90071992547409938193","startTime":1780500000000,"params":"{\"repeat\":1}"}}`,
			check: func(t *testing.T, m inbox.Message, x inbox.Extra, c inbox.Card) {
				if c.Reminder == nil || c.Reminder.ID != "90071992547409938193" || c.Reminder.Repeat != 1 {
					t.Fatalf("reminder lost: %+v", c.Reminder)
				}
			},
		},
		{
			id: "90071992547409938114", wantType: inbox.MsgTypeNotePin,
			wire: `{"msgId":"90071992547409938114","cliMsgId":"c14","uidFrom":"20","idTo":"90071992547409938002","ts":1780000114000,"msgType":"group.pin","content":{"title":"Nội quy nhóm","topicId":"90071992547409938194","params":"{\"global_msg_id\":\"90071992547409938101\",\"pinAct\":1}"}}`,
			check: func(t *testing.T, m inbox.Message, x inbox.Extra, c inbox.Card) {
				if c.NotePin == nil || c.NotePin.TargetMsgID != "90071992547409938101" || !c.NotePin.Pinned {
					t.Fatalf("note/pin lost: %+v", c.NotePin)
				}
			},
		},
		{
			id: "90071992547409938115", wantType: inbox.MsgTypeProduct,
			wire: `{"msgId":"90071992547409938115","cliMsgId":"c15","uidFrom":"20","idTo":"90071992547409938002","ts":1780000115000,"msgType":"chat.product","content":{"catalog_id":"cat-1","product_id":"90071992547409938195","product_name":"Trà sen","price":"99000","currency_unit":"₫","product_photos":["https://cdn.zadn.vn/tea.jpg"]}}`,
			check: func(t *testing.T, m inbox.Message, x inbox.Extra, c inbox.Card) {
				if c.Product == nil || c.Product.ProductID != "90071992547409938195" || c.Product.Price != "99000" {
					t.Fatalf("product lost: %+v", c.Product)
				}
			},
		},
		{
			id: "90071992547409938116", wantType: inbox.MsgTypeTransfer,
			wire: `{"msgId":"90071992547409938116","cliMsgId":"c16","uidFrom":"20","idTo":"90071992547409938002","ts":1780000116000,"msgType":"chat.transfer","content":{"account_id":"55","bin":"970415","bankName":"VietinBank","bank_number":"10987654321","holder_name":"TRAN THI B"}}`,
			check: func(t *testing.T, m inbox.Message, x inbox.Extra, c inbox.Card) {
				if c.Transfer == nil || c.Transfer.BankBIN != "970415" || c.Transfer.AccountNumber != "10987654321" {
					t.Fatalf("transfer lost: %+v", c.Transfer)
				}
			},
		},
		{
			id: "90071992547409938117", wantType: inbox.MsgTypeForward,
			wire: `{"msgId":"90071992547409938117","cliMsgId":"c17","uidFrom":"20","idTo":"90071992547409938002","ts":1780000117000,"msgType":"chat.forward","content":{"title":"Gói tin","sourceName":"Nhóm A","items":[{"msgId":"90071992547409938197","msgType":"webchat","uidFrom":"33","dName":"Nam","text":"Chào"}]}}`,
			check: func(t *testing.T, m inbox.Message, x inbox.Extra, c inbox.Card) {
				if c.Forward == nil || len(c.Forward.Items) != 1 || c.Forward.Items[0].MsgID != "90071992547409938197" {
					t.Fatalf("forward lost: %+v", c.Forward)
				}
			},
		},
		{
			id: "90071992547409938118", wantType: inbox.MsgTypeGroupEvent,
			wire: `{"msgId":"90071992547409938118","cliMsgId":"c18","uidFrom":"20","idTo":"90071992547409938002","ts":1780000118000,"msgType":"webchat","content":{"action":"msginfo.actionlist","title":"Nam đã đổi tên nhóm","params":"{\"action\":\"rename\",\"actorId\":\"33\",\"groupName\":\"Nhóm Mới\"}"}}`,
			check: func(t *testing.T, m inbox.Message, x inbox.Extra, c inbox.Card) {
				if m.Plain || c.SystemEvent == nil || c.SystemEvent.Action != "rename" || c.SystemEvent.GroupName != "Nhóm Mới" {
					t.Fatalf("group event lost: %+v", c.SystemEvent)
				}
			},
		},
		{
			id: "90071992547409938119", wantType: inbox.MsgTypeCall,
			wire: `{"msgId":"90071992547409938119","cliMsgId":"c19","uidFrom":"20","idTo":"90071992547409938002","ts":1780000119000,"msgType":"chat.recommended","content":{"action":"recommened.calltime","params":"{\"callId\":\"90071992547409938199\",\"durationSec\":125}"}}`,
			check: func(t *testing.T, m inbox.Message, x inbox.Extra, c inbox.Card) {
				if c.Call == nil || c.Call.CallID != "90071992547409938199" || c.Call.DurationSec != 125 {
					t.Fatalf("call log lost: %+v", c.Call)
				}
			},
		},
		{
			id: "90071992547409938120", wantType: inbox.MsgTypeZinstantV2,
			wire: `{"msgId":"90071992547409938120","cliMsgId":"c20","uidFrom":"20","idTo":"90071992547409938002","ts":1780000120000,"msgType":"chat.webcontent.v2","content":{"title":"OA Card","zinstant_data":{"template_id":"oa_tpl_1"}}}`,
			check: func(t *testing.T, m inbox.Message, x inbox.Extra, c inbox.Card) {
				if c.Template == nil || c.Template.TemplateID != "oa_tpl_1" || c.Template.Format != "zinstant_v2" {
					t.Fatalf("template lost: %+v", c.Template)
				}
			},
		},
		{
			id: "90071992547409938121", wantType: "chat.unknown.v77",
			wire: `{"msgId":"90071992547409938121","cliMsgId":"c21","uidFrom":"20","idTo":"90071992547409938002","ts":1780000121000,"msgType":"chat.unknown.v77","content":{"title":"Lạ","rawKey":"keepMe"}}`,
			check: func(t *testing.T, m inbox.Message, x inbox.Extra, c inbox.Card) {
				if !c.Unknown || !strings.Contains(string(c.RawPayload), "keepMe") {
					t.Fatalf("unknown card lost: %+v", c)
				}
			},
		},
	}

	for _, tc := range wires {
		var wm model.Message
		if err := json.Unmarshal([]byte(tc.wire), &wm); err != nil {
			t.Fatalf("unmarshal %s: %v", tc.id, err)
		}
		s.Add(event.GroupMessage{GroupID: threadID, Message: wm, IsSelf: tc.self})
	}
	// Advance delivery status on first message to Seen and verify it persists across reopen.
	s.MarkStatus(threadID, "90071992547409938101", inbox.StatusDelivered)
	s.MarkStatus(threadID, "90071992547409938101", inbox.StatusSeen)
	// Add a sensitive message then recall it — must be scrubbed in SQLite.
	s.Add(event.GroupMessage{GroupID: threadID, Message: model.Message{MsgID: "90071992547409938198", TimestampMS: 1780000122000, MsgType: model.MsgTypeText, Content: "SECRET_RECALLED_TOKEN"}})
	s.Recall(threadID, "90071992547409938198")

	s.SetSink(nil)
	if err := a.close(); err != nil {
		t.Fatal(err)
	}
	// Put/Forget/SetStatus after close must be safe no-ops (no panic).
	a.Put(threadID, inbox.Message{ID: "after-close", At: 1, Text: "noop"})
	a.Forget(threadID, "after-close")
	a.SetStatus(threadID, "after-close", inbox.StatusSeen)

	// Verify encrypted SQLite contains zero plaintext of either live or recalled messages.
	dbBytes, err := os.ReadFile(filepath.Join(a.dir, "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, needle := range []string{"Tin text chuẩn mật khẩu riêng tư", "SECRET_RECALLED_TOKEN", "0911223344", "10987654321"} {
		if bytes.Contains(dbBytes, []byte(needle)) {
			t.Fatalf("plaintext %q leaked into encrypted history.db", needle)
		}
	}

	// Reopen and verify full round-trip fidelity for every message + album grouping.
	a2, err := openArchive(root, ownerID)
	if err != nil {
		t.Fatal(err)
	}
	defer a2.close()
	page, err := a2.page(t.Context(), threadID, inbox.Message{})
	if err != nil {
		t.Fatal(err)
	}
	if len(page) != len(wires) {
		t.Fatalf("got %d persisted messages, want %d", len(page), len(wires))
	}
	byID := make(map[string]inbox.Message, len(page))
	for _, m := range page {
		byID[m.ID] = m
	}
	for _, tc := range wires {
		m, ok := byID[tc.id]
		if !ok {
			t.Fatalf("missing message %s after reopen", tc.id)
		}
		c := m.Card()
		if c.Type != tc.wantType {
			t.Fatalf("msg %s: card type = %q, want %q", tc.id, c.Type, tc.wantType)
		}
		tc.check(t, m, m.Details(), c)
	}
	if runs := inbox.GroupAlbums(page); len(runs) != 1 || runs[0].AlbumID != "alb-archive" || len(runs[0].Indices) != 2 {
		t.Fatalf("album grouping failed after reopen: %+v", runs)
	}
}

func TestArchiveStrictAccountIsolationAndOwnerMismatch(t *testing.T) {
	root := t.TempDir()
	accA := model.ID("90071992547409939001")
	accB := model.ID("90071992547409939002")

	a, err := openArchive(root, accA)
	if err != nil {
		t.Fatal(err)
	}
	a.Put("42", inbox.Message{ID: "90071992547409939100", At: 1000, Text: "Tài khoản A"})
	if err := a.savePrefs(accountPrefs{Drafts: map[model.ID]string{"42": "Nháp A"}, Selected: "42"}); err != nil {
		t.Fatal(err)
	}
	dirA := a.dir
	if err := a.close(); err != nil {
		t.Fatal(err)
	}

	b, err := openArchive(root, accB)
	if err != nil {
		t.Fatal(err)
	}
	dirB := b.dir
	if page, err := b.page(t.Context(), "42", inbox.Message{}); err != nil || len(page) != 0 {
		t.Fatalf("account B saw account A messages: %v %+v", err, page)
	}
	if prefs, err := b.prefs(); err != nil || prefs.Drafts["42"] != "" || prefs.Selected != "" {
		t.Fatalf("account B saw account A prefs: %v %+v", err, prefs)
	}
	if err := b.close(); err != nil {
		t.Fatal(err)
	}

	// Simulate copying account A's history.db + history.key into account B's directory:
	// cryptographic account_owner binding must reject cross-account open.
	if err := removeArchiveFiles(dirB); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"history.key", "history.db"} {
		data, err := os.ReadFile(filepath.Join(dirA, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dirB, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if leaked, err := openArchive(root, accB); err == nil {
		_ = leaked.close()
		t.Fatal("openArchive allowed swapped account A files to open as account B")
	}

	// Corrupt history.key must fail without overwriting the key or DB.
	corruptKey := []byte("corrupt-key-bytes")
	if err := os.WriteFile(filepath.Join(dirA, "history.key"), corruptKey, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := openArchive(root, accA); err == nil {
		t.Fatal("accepted corrupt history.key")
	}
	afterKey, err := os.ReadFile(filepath.Join(dirA, "history.key"))
	if err != nil || !bytes.Equal(afterKey, corruptKey) {
		t.Fatal("corrupt history.key was overwritten")
	}
}
