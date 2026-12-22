package inbox

import (
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"strconv"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"
)

func message(g, id, body string, at int64) event.GroupMessage {
	return event.GroupMessage{GroupID: model.ID(g), Message: model.Message{MsgID: model.ID(id), Content: body, TimestampMS: at, UIDFrom: "12", SenderName: "Hà Nguyễn", CliMsgID: "44", MsgType: model.MsgTypeText}}
}
func TestRingAndUnread(t *testing.T) {
	s := NewPrivate()
	defer s.Close()
	s.Describe("g2", "Nhóm 2", 21)
	s.Describe("3", "Nhóm 3", 7)
	s.Select(0)
	long := strings.Repeat("Chào tháng 12 🎉 ", 30)
	s.Add(message("g2", "100", long, 4))
	s.Add(message("2", "100", "dup", 5))
	s.Add(message("g3", "100", "khác", 6))
	rows, order, _ := s.Snapshot(nil, nil)
	if order[0] != 1 || rows[1].Unread != 1 || s.Stats().Duplicates != 1 || !utf8.ValidString(rows[0].Preview) || len(rows[0].Preview) > MaxPreview {
		t.Fatal("dedup/unread/preview")
	}
	page, _, err := s.Page(0, -1, 1)
	if err != nil || len(page) != 1 || page[0].Text != long || page[0].ClientID != "44" || page[0].Sender != "Hà Nguyễn" {
		t.Fatal("truncated timeline")
	}
	s.Recall("g2", "100")
	page, _, _ = s.Page(0, -1, 1)
	if page[0].Plain || page[0].Text == long {
		t.Fatal("recall")
	}
	s.Pin("2", true)
	s.Select(1)
	_, order, _ = s.Snapshot(rows, order)
	if order[0] != 0 || s.Stats().Unread != 0 {
		t.Fatal("pin or select")
	}
	for i := 0; i < 200; i++ {
		s.Add(message("3", strconv.Itoa(i+102), strings.Repeat("x", 32000), int64(8+i)))
	}
	page, _, err = s.Page(0, -1, MaxPage)
	if err != nil || len(page) != 0 {
		t.Fatal("stale group read")
	}
	page, next, err := s.Page(1, -1, MaxPage)
	if err != nil || len(page) != MaxPage || next < 0 {
		t.Fatal("rollover")
	}
	s.Add(message("3", "3333", strings.Repeat("x", MaxBody+1), 300))
	if s.Stats().Rejected != 1 || s.Stats().Err != nil {
		t.Fatal("oversize poisoned store")
	}
}
func TestConcurrentSnapshots(t *testing.T) {
	s := NewPrivate()
	defer s.Close()
	s.Seed(2000)
	var wg sync.WaitGroup
	for k := 0; k < 4; k++ {
		wg.Go(func() {
			for i := 0; i < 5000; i++ {
				s.Add(message(strconv.Itoa(i%2000+1), strconv.Itoa(k*5000+i+1), "abc", int64(i+1)))
			}
		})
	}
	var rows []Row
	var order []int
	for i := 0; i < 80; i++ {
		rows, order, _ = s.Snapshot(rows, order)
		s.Select(i)
		if len(order) != 2000 {
			t.Fatal("lost row")
		}
	}
	wg.Wait()
	if v := s.Stats(); v.Accepted != 20000 || v.Groups != 2000 || v.Rejected != 0 {
		t.Fatal("incorrect delivery counters", v)
	}
}

type statusRecordingSink struct {
	puts     []Message
	statuses []DeliveryStatus
}

func (s *statusRecordingSink) Put(_ model.ID, m Message) { s.puts = append(s.puts, m) }
func (s *statusRecordingSink) Forget(model.ID, string)   {}
func (s *statusRecordingSink) SetStatus(_ model.ID, _ string, st DeliveryStatus) {
	s.statuses = append(s.statuses, st)
}

func TestDeliveryStatusProgressionAndThreadID(t *testing.T) {
	s := NewPrivate()
	defer s.Close()
	sink := &statusRecordingSink{}
	s.SetSink(sink)

	tid := model.ID("u90071992547409937001")
	mid := model.ID("90071992547409937002")
	ev := event.GroupMessage{
		GroupID: tid,
		IsSelf:  true,
		Message: model.Message{
			MsgID:       mid,
			CliMsgID:    "90071992547409937003",
			UIDFrom:     "90071992547409937004",
			IDTo:        "90071992547409937001",
			MsgType:     model.MsgTypeText,
			Content:     "Kiểm tra trạng thái gửi",
			TimestampMS: 1780000000100,
			Status:      10, // pending
		},
	}
	s.Add(ev)
	if len(sink.puts) != 1 || sink.puts[0].ThreadID != tid.String() || sink.puts[0].Status != StatusPending {
		t.Fatalf("sink put missing threadID or status: %+v", sink.puts)
	}
	s.MarkStatus(tid, mid, StatusSent)
	s.MarkStatus(tid, mid, StatusDelivered)
	s.MarkStatus(tid, mid, StatusSeen)
	// Must never downgrade seen -> delivered -> sent -> failed.
	s.MarkStatus(tid, mid, StatusDelivered)
	s.MarkStatus(tid, mid, StatusSent)
	s.MarkStatus(tid, mid, StatusFailed)

	page, _, err := s.Page(0, -1, 10)
	if err != nil || len(page) != 1 || page[0].Status != StatusSeen || page[0].ThreadID != tid.String() {
		t.Fatalf("status progression or threadID failed: %+v err=%v", page, err)
	}
	if len(sink.statuses) != 3 || sink.statuses[0] != StatusSent || sink.statuses[1] != StatusDelivered || sink.statuses[2] != StatusSeen {
		t.Fatalf("unexpected sink status notifications: %+v", sink.statuses)
	}
	// Failed -> pending retry is permitted before sent.
	if MergeStatus(StatusFailed, StatusPending) != StatusPending || MergeStatus(StatusPending, StatusFailed) != StatusFailed {
		t.Fatal("failed/pending retry transitions broken")
	}
	s.Recall(tid, mid)
	page, _, _ = s.Page(0, -1, 10)
	if !page[0].Recalled || page[0].Status != StatusNone {
		t.Fatalf("recall did not clear status: %+v", page[0])
	}
}

func TestClearUnreadUpToSuppressesReplayAndClearsPrior(t *testing.T) {
	s := NewPrivate()
	defer s.Close()

	// Case 1: Watermark arrives BEFORE replayed offline messages.
	s.ClearUnreadUpTo("5001", "1000")
	s.Add(event.GroupMessage{
		GroupID: "5001",
		Message: model.Message{MsgID: "999", UIDFrom: "2", MsgType: model.MsgTypeText, Content: "old", TimestampMS: 100},
	})
	s.Add(event.GroupMessage{
		GroupID: "5001",
		Message: model.Message{MsgID: "1000", UIDFrom: "2", MsgType: model.MsgTypeText, Content: "at watermark", TimestampMS: 200},
	})
	if st := s.Stats(); st.Unread != 0 {
		t.Fatalf("expected 0 unread for messages <= clear watermark, got %d", st.Unread)
	}
	// Truly newer message (> 1000) MUST still increment unread.
	s.Add(event.GroupMessage{
		GroupID: "5001",
		Message: model.Message{MsgID: "1001", UIDFrom: "2", MsgType: model.MsgTypeText, Content: "new", TimestampMS: 300},
	})
	if st := s.Stats(); st.Unread != 1 {
		t.Fatalf("expected 1 unread for message > clear watermark, got %d", st.Unread)
	}

	// Case 2: Replayed offline messages arrive BEFORE watermark.
	s.Add(event.GroupMessage{
		GroupID: "u6001",
		Message: model.Message{MsgID: "2000", UIDFrom: "6001", MsgType: model.MsgTypeText, Content: "already read", TimestampMS: 400},
	})
	if st := s.Stats(); st.Unread != 2 {
		t.Fatalf("expected 2 unread before watermark, got %d", st.Unread)
	}
	s.ClearUnreadUpTo("u6001", "2000")
	if st := s.Stats(); st.Unread != 1 {
		t.Fatalf("expected u6001 cleared to leave 1 unread, got %d", st.Unread)
	}
	// Stale watermark smaller than latest unread on 5001 must NOT clear 5001.
	s.ClearUnreadUpTo("5001", "1000")
	if st := s.Stats(); st.Unread != 1 {
		t.Fatalf("stale watermark must not clear newer unread on 5001, got %d", st.Unread)
	}
}

func TestMemoryJournalDynamicGrowthAndWrap(t *testing.T) {
	j := memoryJournal()
	if int64(len(j.buf)) != initialJournalBytes {
		t.Fatalf("initial journal len=%d, want %d", len(j.buf), initialJournalBytes)
	}
	payload := strings.Repeat("a", 8192)
	var prev int64 = -1
	// Write > 2.2 MiB of records so buffer grows 256 KiB -> 512 KiB -> 1 MiB -> 2 MiB and wraps cleanly.
	for i := 0; i < 300; i++ {
		off, err := j.append(0, prev, Message{
			ID:   "m" + strconv.Itoa(i),
			At:   int64(i + 1),
			Text: payload,
		})
		if err != nil {
			t.Fatalf("append %d failed: %v", i, err)
		}
		prev = off
	}
	if int64(len(j.buf)) != HistoryBytes {
		t.Fatalf("grown journal len=%d, want %d", len(j.buf), HistoryBytes)
	}
	page, _, err := j.page(0, prev, 10)
	if err != nil || len(page) != 10 || page[0].ID != "m299" || page[9].ID != "m290" {
		t.Fatalf("wrapped page mismatch: len=%d err=%v first=%+v", len(page), err, page)
	}
}

func TestChatDeleteDecodesCleanlyWithoutUnknown(t *testing.T) {
	m := FromModel(model.Message{
		MsgID:       "1234567890123",
		UIDFrom:     "42",
		MsgType:     MsgTypeDelete,
		TimestampMS: 1780000000000,
	}, "100", false)
	if m.Text != "Tin nhắn đã bị xóa" {
		t.Fatalf("unexpected chat.delete text: %q", m.Text)
	}
	c := m.Card()
	if c.Unknown || !c.Recalled || c.Type != model.MsgTypeUndo {
		t.Fatalf("chat.delete card mismatch: %+v", c)
	}
}
