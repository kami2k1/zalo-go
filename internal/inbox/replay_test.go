package inbox

import (
	"strconv"
	"testing"

	"github.com/kami2k1/zalo-api/model"
)

func TestSavedDeliveryBoundaryIsNotAReadReceipt(t *testing.T) {
	s := NewPrivate()
	defer s.Close()
	s.SetReplayCursors(map[model.ID]string{"51": "9501"})
	s.RestorePreview("51", "Nhóm", false, Message{ID: "501", GlobalID: "9501", ClientID: "41", UID: "12", At: 100, Text: "chưa mở"})
	s.ReconcileLastSeen("51", "500")
	if s.Stats().Unread != 1 {
		t.Fatal("delivery on disk was mistaken for a read")
	}
	rows, _, _ := s.Snapshot(nil, nil)
	if s.ReadDisplayed(0, rows[0]).ID != "51" {
		t.Fatal("visible head could not be acknowledged")
	}
	s.ReconcileLastSeen("51", "500")
	if s.Stats().Unread != 0 {
		t.Fatal("older server cursor overrode a local read")
	}
}

func TestRestoreUnreadRetainsCountBeyondReceiptWindow(t *testing.T) {
	s := NewPrivate()
	defer s.Close()
	s.SetReplayCursors(map[model.ID]string{"2": "100"})
	for i := 101; i <= 186; i++ {
		s.Replay(message("2", strconv.Itoa(i), "new", int64(i)), "")
	}
	for range 2 {
		s.RestoreUnread("2", "100", 21)
		rows, _, _ := s.Snapshot(nil, nil)
		if rows[0].Unread != 107 || s.Stats().Unread != 107 || len(rows[0].UnreadReceipts) != MaxSeenBatch {
			t.Fatalf("unread=%d retained=%d", rows[0].Unread, len(rows[0].UnreadReceipts))
		}
	}
	s.ClearUnreadUpTo("2", "170")
	if s.Stats().Unread != 16 {
		t.Fatal("partial read did not clear older messages")
	}
}

func TestRestoreUnreadMergesArrivalsBeforeDirectoryScan(t *testing.T) {
	for _, partial := range []bool{false, true} {
		s := NewPrivate()
		s.SetReplayCursors(map[model.ID]string{"2": "100"})
		s.Replay(message("2", "101", "new", 101), "")
		s.Replay(message("2", "102", "newer", 102), "")
		saved := []UnreadReceipt{
			{ReceiptInfo: ReceiptInfo{Global: "99", Client: "499"}},
			{ReceiptInfo: ReceiptInfo{Global: "100", Client: "500"}},
		}
		want := uint64(4)
		if partial {
			s.ClearUnreadUpTo("2", "99")
			want--
		}
		for range 3 {
			s.RestoreUnread("2", "100", 2, saved...)
			rows, _, _ := s.Snapshot(nil, nil)
			r := rows[0]
			if r.Unread != want || uint64(len(r.UnreadReceipts)) != want || s.Stats().Unread != want || r.LastID != "102" {
				t.Fatalf("partial=%t merged unread=%d receipts=%v stats=%+v", partial, r.Unread, r.UnreadReceipts, s.Stats())
			}
		}
		s.Select(0)
		s.Select(-1)
		s.RestoreUnread("2", "100", 2, saved...)
		if s.Stats().Unread != 0 {
			t.Fatal("saved unread revived after local read")
		}
		s.Close()
	}
}

func TestRestoreUnreadIsIdempotentAcrossDirectoryReloads(t *testing.T) {
	s := NewPrivate()
	defer s.Close()
	s.Describe("2", "Nhóm 2", 1)
	s.Describe("3", "Nhóm 3", 1)
	rows, order, _ := s.Snapshot(nil, nil)
	g2 := -1
	g3 := -1
	for _, slot := range order {
		if rows[slot].ID == "2" {
			g2 = slot
		}
		if rows[slot].ID == "3" {
			g3 = slot
		}
	}
	if g2 < 0 || g3 < 0 {
		t.Fatal("directory fixture missing groups")
	}
	s.Select(g2)
	s.Add(message("2", "100", "tin chưa đọc", 100))
	s.Select(g3)
	if got := s.Stats().Unread; got != 0 {
		t.Fatalf("fixture unread=%d, want 0 before restore", got)
	}
	s.RestoreUnread("2", "100", 2)
	if got := s.Stats().Unread; got != 2 {
		t.Fatalf("first directory restore unread=%d, want 2", got)
	}
	s.RestoreUnread("2", "100", 2)
	if got := s.Stats().Unread; got != 2 {
		t.Fatalf("repeated directory restore inflated unread to %d", got)
	}
}
