package inbox

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
)

func TestReplayPagePublishesOnceAndKeepsRecentWindow(t *testing.T) {
	s := NewPrivate()
	defer s.Close()
	wakes := 0
	s.SetWake(func() { wakes++ })
	var page []event.GroupMessage
	for n := 120; n > 0; n-- {
		page = append(page, event.GroupMessage{GroupID: "42", Message: model.Message{
			MsgID: model.ID(strconv.Itoa(n + 100)), TimestampMS: int64(n), UIDFrom: "9",
			MsgType: model.MsgTypeText, Content: "tin nhắn",
		}})
	}
	replay := s.NewPageReplay(time.Hour)
	if replay.ReplayPage(page, "100") != len(page) || replay.ReplayPage(page, "100") != 0 || wakes != 1 || s.Stats().Unread != uint64(len(page)) {
		t.Fatalf("wakes=%d stats=%+v", wakes, s.Stats())
	}
	recent, _, err := s.Page(0, -1, MaxPage)
	if err != nil || len(recent) != MaxPage {
		t.Fatalf("window size=%d err=%v", len(recent), err)
	}
	for i, m := range recent {
		if m.ID != strconv.Itoa(220-i) || m.Text != "tin nhắn" {
			t.Fatalf("bad message at %d: %+v", i, m)
		}
	}
}

func TestReloadCoalescesBurstButNeverDelaysLiveArrival(t *testing.T) {
	s := NewPrivate()
	defer s.Close()
	wakes := 0
	s.SetWake(func() { wakes++ })
	b := s.NewPageReplay(time.Hour)
	for i := 1; i <= 250; i++ {
		id := strconv.Itoa(100 + i)
		b.ReplayPage([]event.GroupMessage{message("42", id, "offline", int64(i))}, "100")
	}
	if wakes != 1 {
		t.Fatalf("burst triggered %d redraws", wakes)
	}
	s.Add(message("42", "351", "live", 251))
	if wakes != 2 || s.Stats().Unread != 251 {
		t.Fatalf("live arrival delayed: %d %+v", wakes, s.Stats())
	}
	b.Publish()
	b.Publish()
	if wakes != 3 {
		t.Fatalf("pending page published %d times", wakes-2)
	}
	page, _, err := s.Page(0, -1, 2)
	if err != nil || len(page) != 2 || page[0].ID != "351" || page[1].ID != "350" {
		t.Fatalf("bad head %+v: %v", page, err)
	}
}

func TestRechainAcrossRingWrapKeepsExtendedFieldsAndEchoOffsets(t *testing.T) {
	j := &journal{buf: make([]byte, 1024), limit: 1024}
	if _, err := j.append(1, -1, Message{Text: strings.Repeat("x", 380)}); err != nil {
		t.Fatal(err)
	}
	var newer []Message
	var offsets []int64
	tail := int64(-1)
	for i := 1; i <= 3; i++ {
		m := Message{ID: strconv.Itoa(i), GlobalID: "global", ThreadID: "51", UID: "12", Sender: "Lan", ClientID: "cli", At: int64(10 + i), Self: true, Plain: true,
			Status: StatusSeen, SkipUnread: true, Transient: true, Expires: 1800000000000, Text: strings.Repeat("a", 91), Extra: "{}", Thumb: "url", Quote: "quoted"}
		off, err := j.append(0, tail, m)
		if err != nil {
			t.Fatal(err)
		}
		tail = off
		offsets = append(offsets, off)
		newer = append(newer, m)
	}
	old := Message{ID: "0", At: 10, Text: "older"}
	head, inserted, moved, ok, dup, err := j.insertOrdered(0, tail, old, true, true)
	if err != nil || !ok || dup || len(moved) != 3 || j.end <= j.limit {
		t.Fatalf("no valid wrap: %d %v %v", j.end, moved, err)
	}
	page, _, err := j.page(0, head, 4)
	if err != nil || len(page) != 4 || page[3] != old {
		t.Fatalf("rechain lost old message %+v %v", page, err)
	}
	for i, v := range newer {
		off, found := moved[offsets[i]]
		rec, e := j.nextRecord(0, off)
		if !found || off <= inserted || e != nil || rec.h == nil || rec.message() != v || page[2-i] != v {
			t.Fatalf("record %d did not survive wrap: %v", i, e)
		}
	}
	for _, v := range j.scratch[:cap(j.scratch)] {
		if v != 0 {
			t.Fatal("body left in replay scratch buffer")
		}
	}
}

func TestReceiptCursorBeyondUint64PreservesDecimalOrder(t *testing.T) {
	if compareMsgID("99999999999999999999", "100000000000000000000") >= 0 || compareMsgID("000010", "10") != 0 || compareMsgID("a1", "a2") >= 0 {
		t.Fatal("receipt IDs are not ordered losslessly")
	}
}

// F5 first receives the preview, then progressively older pages, each of
// which is replayed in chronological order. Excludes network and archive I/O.
func BenchmarkReplayOfflinePages(b *testing.B) {
	const pageSize, pages = 50, 20
	items := make([]event.GroupMessage, 0, pages*pageSize+1)
	message := func(id int) event.GroupMessage {
		return event.GroupMessage{GroupID: "42", Message: model.Message{
			MsgID: model.ID(strconv.Itoa(id)), UIDFrom: "123", IDTo: "42",
			TimestampMS: 1700000000000 + int64(id), MsgType: model.MsgTypeText,
			Content: "Một tin nhắn trong lịch sử trò chuyện của nhóm", IsGroup: true,
		}}
	}
	items = append(items, message(1000+pageSize*pages))
	for page := pages - 1; page >= 0; page-- {
		for offset := 1; offset <= pageSize; offset++ {
			items = append(items, message(1000+page*pageSize+offset))
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		s := NewPrivate()
		for _, item := range items {
			s.Replay(item, "1000")
		}
		if s.Stats().Unread != pages*pageSize {
			b.Fatal(s.Stats())
		}
		s.Close()
	}
}
