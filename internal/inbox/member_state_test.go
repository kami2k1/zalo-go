package inbox

import (
	"github.com/kami2k1/zalo-api/model"
	"testing"
)

func TestDeletionDoesNotChangeMembershipOrReviveOldMessages(t *testing.T) {
	s := NewPrivate()
	defer s.Close()
	for i, id := range []string{"u23", "23"} {
		s.Add(message(id, "10", "old", 100))
		s.ClearThrough(model.ID(id), DeletionBoundary{At: 100, ID: "10"})
		s.RestorePreview(model.ID(id), "name", false, Message{At: 99, ID: "8", Text: "stale"})
		s.SeedUnread(UnreadCheckpoint{ID: model.ID(id), Head: "9", Last: "9", Count: 4})
		if s.Replay(message(id, "9", "backfill", 100), "") {
			t.Fatal("revived history")
		}
		rows, _, _ := s.Snapshot(nil, nil)
		r := rows[i]
		if !r.Removed || r.Left || r.Unread != 0 || r.LastID != "" || r.Preview != "" || r.Direct != (i == 0) {
			t.Fatalf("unexpected cleared row %+v", r)
		}
		if p, _, err := s.Page(i, -1, 10); err != nil || len(p) != 0 {
			t.Fatalf("old RAM history %v %v", p, err)
		}
		s.Add(message(id, "11", "new", 100))
		rows, _, _ = s.Snapshot(nil, nil)
		r = rows[i]
		if r.Removed || r.Left || r.LastID != "11" || r.Unread != 1 {
			t.Fatalf("new arrival %+v", r)
		}
	}
	if s.Stats().Unread != 2 {
		t.Fatalf("unread %+v", s.Stats())
	}
	s.SetLeft("g23", true)
	s.Add(message("23", "12", "late", 101))
	if !s.Left("23") || s.Stats().Unread != 1 {
		t.Fatal("late event restored membership")
	}
}
func TestDeletePreservesMessagesArrivingDuringRequest(t *testing.T) {
	s := NewPrivate()
	defer s.Close()
	s.Add(message("g22", "10", "old", 100))
	s.Add(message("g22", "11", "same millisecond", 100))
	s.Add(message("g22", "12", "new", 101))
	s.ClearThrough("22", DeletionBoundary{At: 100, ID: "10"})
	p, _, err := s.Page(0, -1, 10)
	if err != nil || len(p) != 2 || p[0].ID != "12" || p[1].ID != "11" || s.Stats().Unread != 2 {
		t.Fatalf("race %+v %v %+v", p, err, s.Stats())
	}
}
