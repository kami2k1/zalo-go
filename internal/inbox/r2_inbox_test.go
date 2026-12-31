package inbox

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
)

func TestR2InboxCumulativeReactionsSelfEchoDedupAndStartupBuffer(t *testing.T) {
	c := newInboxTestClient(t, "100", "999")
	s := NewPrivate()
	defer s.Close()
	unbind := s.Bind(c)
	defer unbind()

	ctx := context.Background()

	// 1. Startup offline WS 610/611 reaction arrives BEFORE thread "42" is registered.
	// It MUST be buffered and applied once the thread registers (never silently dropped).
	_ = c.Handle.Dispatch(ctx, event.Reaction{
		IsGroup:    true,
		GroupID:    "g42",
		SenderID:   "201",
		MsgID:      "9007199254741001",
		Icon:       model.ReactLike,
		RType:      3,
		ReactMsgID: "rm-startup-1",
		Timestamp:  time.UnixMilli(1700000001000),
	})
	// Give dispatcher worker a moment to buffer the startup reaction.
	time.Sleep(40 * time.Millisecond)

	// Register thread and add message with distinct GlobalID.
	s.Add(event.GroupMessage{
		GroupID: "g42",
		Message: model.Message{
			MsgID:       "local-1001",
			GlobalMsgID: "9007199254741001",
			CliMsgID:    "cli-1001",
			UIDFrom:     "201",
			SenderName:  "An",
			MsgType:     model.MsgTypeText,
			Content:     "Tin nhắn thử nghiệm",
			TimestampMS: 1700000000000,
		},
	})

	page, _, err := s.Page(0, -1, 10)
	if err != nil || len(page) != 1 {
		t.Fatalf("unexpected page: %+v err=%v", page, err)
	}
	if page[0].ReactionCount != 1 || page[0].Reaction != "👍" {
		t.Fatalf("startup buffered reaction lost: got reaction=%q count=%d", page[0].Reaction, page[0].ReactionCount)
	}

	// 2. Cumulative clicks by self: 👍 x3 + ❤️ x2 => total 1 (peer) + 5 (self) = 6!
	for i := range 3 {
		cid := "170000010000" + string(rune('1'+i))
		s.ExpectSelfReactEcho(cid)
		s.AddReaction("42", "9007199254741001", SelfReactor, "👍", time.UnixMilli(1700000002000+int64(i)*100), "")
		// Simulated WS 612 self-echo with matching ReactClientID must NOT double-count.
		_ = c.Handle.Dispatch(ctx, event.Reaction{
			IsGroup:       true,
			IsSelf:        true,
			GroupID:       "g42",
			SenderID:      "100",
			MsgID:         "9007199254741001",
			Icon:          model.ReactLike,
			RType:         3,
			ReactMsgID:    model.ID("rm-self-like-" + string(rune('1'+i))),
			ReactClientID: cid,
			Timestamp:     time.UnixMilli(1700000002000 + int64(i)*100),
		})
	}
	for i := range 2 {
		cid := "170000020000" + string(rune('1'+i))
		s.ExpectSelfReactEcho(cid)
		s.AddReaction("42", "9007199254741001", SelfReactor, "❤️", time.UnixMilli(1700000003000+int64(i)*100), "")
		_ = c.Handle.Dispatch(ctx, event.Reaction{
			IsGroup:       true,
			IsSelf:        true,
			GroupID:       "g42",
			SenderID:      "100",
			MsgID:         "9007199254741001",
			Icon:          model.ReactHeart,
			RType:         5,
			ReactMsgID:    model.ID("rm-self-heart-" + string(rune('1'+i))),
			ReactClientID: cid,
			Timestamp:     time.UnixMilli(1700000003000 + int64(i)*100),
		})
	}
	// Remote peer taps with empty rIcon and rType=5 (Heart) -> MUST resolve to ❤️, NOT Clear!
	_ = c.Handle.Dispatch(ctx, event.Reaction{
		IsGroup:    true,
		GroupID:    "g42",
		SenderID:   "202",
		MsgID:      "9007199254741001",
		Icon:       "",
		RType:      5,
		ReactMsgID: "rm-peer-rtype5",
		Timestamp:  time.UnixMilli(1700000004000),
	})
	// Duplicate replay of same ReactMsgID must be ignored.
	_ = c.Handle.Dispatch(ctx, event.Reaction{
		IsGroup:    true,
		GroupID:    "g42",
		SenderID:   "202",
		MsgID:      "9007199254741001",
		Icon:       "",
		RType:      5,
		ReactMsgID: "rm-peer-rtype5",
		Timestamp:  time.UnixMilli(1700000004000),
	})

	waitStoreCondition(t, 2*time.Second, func() bool {
		p, _, _ := s.Page(0, -1, 10)
		return len(p) == 1 && p[0].ReactionCount == 7
	})
	page, _, _ = s.Page(0, -1, 10)
	if page[0].ReactionCount != 7 {
		t.Fatalf("expected cumulative total 7 (201:1 + self:3+2 + 202:1), got %d", page[0].ReactionCount)
	}
	if got := s.SelfReactionForMessage(0, page[0]); got != "❤️" {
		t.Fatalf("SelfReactionForMessage = %q, want ❤️", got)
	}

	// 3. Decrement rollback subtracts 1 without clearing other emojis.
	s.DecrementReaction("42", "9007199254741001", SelfReactor, "❤️")
	page, _, _ = s.Page(0, -1, 10)
	if page[0].ReactionCount != 6 {
		t.Fatalf("expected total 6 after decrement rollback, got %d", page[0].ReactionCount)
	}

	// 4. Explicit Clear (rType == -1) removes ONLY self's reactions, preserving peers (201 + 202 = 2).
	snap := s.SelfReactorsSnapshot("42", "9007199254741001")
	_ = c.Handle.Dispatch(ctx, event.Reaction{
		IsGroup:  true,
		IsSelf:   true,
		GroupID:  "g42",
		SenderID: "100",
		MsgID:    "9007199254741001",
		Icon:     model.ReactClear,
		RType:    -1,
	})
	waitStoreCondition(t, 2*time.Second, func() bool {
		p, _, _ := s.Page(0, -1, 10)
		return len(p) == 1 && p[0].ReactionCount == 2
	})
	if got := s.SelfReactionForMessage(0, page[0]); got != "" {
		t.Fatalf("SelfReactionForMessage after clear = %q, want empty", got)
	}

	// 5. RestoreSelfReactions restores self entries cleanly on clear failure rollback.
	s.RestoreSelfReactions("42", "9007199254741001", snap)
	page, _, _ = s.Page(0, -1, 10)
	if page[0].ReactionCount != 6 {
		t.Fatalf("expected total 6 after RestoreSelfReactions, got %d", page[0].ReactionCount)
	}
}

func TestR2InboxMonotonicReceiptWatermarks(t *testing.T) {
	c := newInboxTestClient(t, "100", "999")
	s := NewPrivate()
	defer s.Close()
	sink := &statusRecordingSink{}
	s.SetSink(sink)
	unbind := s.Bind(c)
	defer unbind()

	for _, item := range []struct {
		id string
		at int64
	}{
		{"1000", 1700000010000},
		{"1005", 1700000015000},
		{"1010", 1700000020000},
	} {
		s.Add(event.GroupMessage{
			GroupID: "u55",
			IsSelf:  true,
			Message: model.Message{
				MsgID:       model.ID(item.id),
				UIDFrom:     "100",
				IDTo:        "55",
				MsgType:     model.MsgTypeText,
				Content:     "msg " + item.id,
				TimestampMS: item.at,
				Status:      1,
			},
		})
	}

	// Deliver up to 1005 -> both 1000 and 1005 become StatusDelivered, 1010 stays StatusSent.
	_ = c.Handle.Dispatch(context.Background(), event.Delivered{
		ConvID:        "55",
		IsGroup:       false,
		MsgID:         "1005",
		DeliveredUIDs: []model.ID{"55"},
	})
	waitStoreCondition(t, 2*time.Second, func() bool {
		page, _, _ := s.Page(0, -1, 10)
		return len(page) == 3 && page[1].Status == StatusDelivered && page[2].Status == StatusDelivered
	})
	page, _, _ := s.Page(0, -1, 10)
	if page[0].Status != StatusSent {
		t.Fatalf("newer msg 1010 status = %v, want StatusSent", page[0].Status)
	}

	// Timestamp-only Seen event covering up to 1010 -> ALL 3 become StatusSeen monotonically!
	_ = c.Handle.Dispatch(context.Background(), event.Seen{
		ConvID:    "55",
		IsGroup:   false,
		Timestamp: 1700000020001,
		SeenUIDs:  []model.ID{"55"},
	})
	waitStoreCondition(t, 2*time.Second, func() bool {
		page, _, _ := s.Page(0, -1, 10)
		return len(page) == 3 && page[0].Status == StatusSeen && page[1].Status == StatusSeen && page[2].Status == StatusSeen
	})

	// Older Delivered event MUST NOT downgrade StatusSeen.
	s.MarkStatusUpTo("u55", "1010", 0, StatusDelivered)
	page, _, _ = s.Page(0, -1, 10)
	if page[0].Status != StatusSeen {
		t.Fatalf("StatusSeen downgraded to %v", page[0].Status)
	}
}

func TestExplicitSeenCursorOverridesTimestampOnlyReceiptInBothOrders(t *testing.T) {
	for _, idFirst := range []bool{false, true} {
		s := NewPrivate()
		s.DescribeFriend("55", "An", "")
		byID := func() { s.MarkStatusUpTo("u55", "1001", 4000, StatusSeen) }
		byTime := func() { s.MarkStatusUpTo("u55", "", 3000, StatusSeen) }
		if idFirst {
			byID()
			byTime()
		} else {
			byTime()
			byID()
		}
		s.MarkStatusUpTo("u55", "1002", 0, StatusDelivered)
		page := []Message{{ID: "1001", At: 1000, Self: true, Status: StatusSent}, {ID: "1002", At: 2000, Self: true, Status: StatusSent}, {ID: "1003", At: 2500, Self: true, Status: StatusSent}}
		s.ApplyChanges(0, page)
		s.Close()
		if page[0].Status != StatusSeen || page[1].Status != StatusDelivered || page[2].Status != StatusSent {
			t.Fatalf("ID first %t status %v/%v/%v", idFirst, page[0].Status, page[1].Status, page[2].Status)
		}
	}
}

func TestR2InboxOAPreviewAndSendBubbleMessageSanitization(t *testing.T) {
	// 1. OA chat.list.action JSON array with escaped Unicode (VIB trên Zalo repro).
	oaRaw := json.RawMessage(`[{"type":"l.a.header.full","title":"\uD83D\uDCB3 \u0110\u1EB7c quy\u1EC1n tr\u1ECDn \u0111\u1EDDi","thumb":"https://oa.zadn.vn/vib.jpg","href":"https://vib.com.vn"},{"type":"l.a.child.full","title":"Xem ngay"}]`)
	oaMsg := model.Message{
		MsgID:       "oa-1",
		UIDFrom:     "88001",
		IDTo:        "100",
		MsgType:     MsgTypeOA,
		Content:     string(oaRaw), // simulate legacy raw JSON content leak
		RawContent:  oaRaw,
		TimestampMS: 1700000030000,
	}
	if IsPlainText(oaMsg) {
		t.Fatal("OA JSON array payload must NOT be treated as plain text")
	}
	text, thumb := Content(oaMsg)
	if text != "💳 Đặc quyền trọn đời" || thumb != "https://oa.zadn.vn/vib.jpg" {
		t.Fatalf("OA preview decode failed: text=%q thumb=%q", text, thumb)
	}
	if strings.Contains(text, "[{") || strings.Contains(text, `\u`) {
		t.Fatalf("raw JSON leaked into OA preview: %q", text)
	}

	// Ingesting OA message on a direct thread sets provisional Row.IsOA = true.
	s := NewPrivate()
	defer s.Close()
	s.Add(event.GroupMessage{GroupID: "u88001", Message: oaMsg})
	rows, _, _ := s.Snapshot(nil, nil)
	if len(rows) != 1 || !rows[0].IsOA || rows[0].Preview != "💳 Đặc quyền trọn đời" {
		t.Fatalf("OA row ingest wrong: %+v", rows)
	}

	// Legacy archived OA message with raw JSON text self-heals on RestorePreview.
	s2 := NewPrivate()
	defer s2.Close()
	legacyOA := FromModel(oaMsg, "u88001", false)
	legacyOA.Text = string(oaRaw)
	s2.RestorePreview("u88001", "VIB trên Zalo", false, legacyOA)
	rows2, _, _ := s2.Snapshot(nil, nil)
	if len(rows2) != 1 || rows2[0].Preview != "💳 Đặc quyền trọn đời" || !rows2[0].IsOA {
		t.Fatalf("RestorePreview did not self-heal legacy OA JSON: %+v", rows2)
	}

	// 2. Call bubble with wire placeholder "sendBubbleMessage" (Quang Dev repro).
	for _, tc := range []struct {
		name   string
		raw    string
		isSelf bool
		want   string
	}{
		{
			name:   "outgoing_video_call",
			raw:    `{"action":"recommened.calling","title":"sendBubbleMessage","params":"{\"callId\":1,\"isVideo\":true}"}`,
			isSelf: true,
			want:   "Cuộc gọi video đi",
		},
		{
			name:   "outgoing_voice_call",
			raw:    `{"action":"recommened.calling","title":"sendBubbleMessage","params":"{\"callId\":2,\"callType\":\"voice\"}"}`,
			isSelf: true,
			want:   "Cuộc gọi thoại đi",
		},
		{
			name:   "missed_video_call",
			raw:    `{"action":"recommened.misscall","title":"sendBubbleMessage","params":"{\"callId\":3,\"isVideo\":true}"}`,
			isSelf: false,
			want:   "Cuộc gọi video nhỡ",
		},
		{
			name:   "busy_call",
			raw:    `{"action":"recommened.calling","title":"sendBubbleMessage","params":"{\"callId\":4,\"reason\":1}"}`,
			isSelf: true,
			want:   "Người nhận bận",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := model.Message{
				MsgID:       model.ID("call-" + tc.name),
				MsgType:     model.MsgTypeContact,
				RawContent:  json.RawMessage(tc.raw),
				Content:     "sendBubbleMessage",
				TimestampMS: 1700000040000,
			}
			got, _ := ContentFor(m, tc.isSelf)
			if got != tc.want {
				t.Fatalf("ContentFor(%s) = %q, want %q", tc.name, got, tc.want)
			}
			if strings.Contains(strings.ToLower(got), "sendbubblemessage") {
				t.Fatalf("sendBubbleMessage leaked: %q", got)
			}
		})
	}

	// Legacy archived "sendBubbleMessage" self-heals on RestorePreview.
	s3 := NewPrivate()
	defer s3.Close()
	legacyCall := FromModel(model.Message{
		MsgID:       "call-legacy",
		MsgType:     model.MsgTypeContact,
		RawContent:  json.RawMessage(`{"action":"recommened.calling","title":"sendBubbleMessage","params":"{\"callId\":9,\"isVideo\":true}"}`),
		TimestampMS: 1700000050000,
	}, "u77", true)
	legacyCall.Text = "sendBubbleMessage"
	s3.RestorePreview("u77", "Quang Dev", false, legacyCall)
	rows3, _, _ := s3.Snapshot(nil, nil)
	if len(rows3) != 1 || rows3[0].Preview != "Cuộc gọi video đi" {
		t.Fatalf("RestorePreview did not self-heal sendBubbleMessage: %+v", rows3)
	}

	// 3. SetOAFlags buffers before registration and never clobbers Blocked/Online/IsE2EE.
	s4 := NewPrivate()
	defer s4.Close()
	s4.SetOAFlags("u9001", true, true)
	s4.Describe("u9001", "VIB trên Zalo", 0)
	s4.SetBlocked("u9001", true)
	s4.SetOnline("u9001", true)
	s4.SetE2EE("u9001", true)
	s4.SetOAFlags("u9001", true, true)
	rows4, _, _ := s4.Snapshot(nil, nil)
	if len(rows4) != 1 || !rows4[0].IsOA || !rows4[0].OAVerified || !rows4[0].Blocked || !rows4[0].Online || !rows4[0].IsE2EE {
		t.Fatalf("SetOAFlags lost or clobbered row flags: %+v", rows4)
	}
}

func TestReactionEnvelopeCanTargetSeveralMessagesOnce(t *testing.T) {
	s := NewPrivate()
	defer s.Close()
	for range 2 {
		for _, mid := range []model.ID{"802", "803"} {
			s.AddReaction("g44", mid, "90", "👍", time.UnixMilli(1001), "1234567890987654321")
		}
	}
	s.Add(event.GroupMessage{GroupID: "g44", Message: model.Message{MsgID: "802", UIDFrom: "100", MsgType: model.MsgTypeText, Content: "test", TimestampMS: 1000}})
	for _, mid := range []model.ID{"802", "803"} {
		s.AddReaction("44", mid, "90", "👍", time.UnixMilli(1001), "1234567890987654321")
		if r := s.Reactors(0, mid.String()); len(r) != 1 || r[0].Count != 1 {
			t.Fatalf("target %s got %+v", mid, r)
		}
	}
}
