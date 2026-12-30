package inbox

import (
	"slices"
	"testing"

	"github.com/kami2k1/zalo-api/model"
)

func assertPinOrder(t *testing.T, s *Store, want ...model.ID) {
	t.Helper()
	if ids := s.PinnedIDs(); !slices.Equal(ids, want) {
		t.Fatalf("pin order = %v, want %v", ids, want)
	}
	rows, order, _ := s.Snapshot(nil, nil)
	if len(rows) != len(order) || len(order) < len(want) {
		t.Fatalf("rows=%d order=%v", len(rows), order)
	}
	seen := make(map[int]bool)
	for i, slot := range order {
		r := rows[slot]
		if seen[slot] || r.Pinned != (i < len(want)) || r.Pinned && r.ID != want[i] {
			t.Fatalf("inconsistent slot %d at %d: id=%s pinned=%v order=%v", slot, i, r.ID, r.Pinned, order)
		}
		seen[slot] = true
	}
}

func TestConversationPinPriorityIndependentOfMessageTime(t *testing.T) {
	s := NewPrivate()
	defer s.Close()
	s.Add(message("7", "10", "first", 50))
	s.Pin("g7", true)
	s.Pin("u7", true)
	s.Pin("7", true)
	s.Add(message("7", "11", "newer", 90))
	s.Add(message("4", "12", "latest", 100))
	assertPinOrder(t, s, "u7", "7")
	s.Pin("g7", false)
	s.Pin("7", true)
	assertPinOrder(t, s, "7", "u7")
	s.ReplacePins([]model.ID{"u7", "g7", "7"}, s.PinRevision())
	assertPinOrder(t, s, "u7", "7")
	_, _, before := s.Snapshot(nil, nil)
	s.ReplacePins([]model.ID{"u7", "7"}, s.PinRevision())
	if _, _, after := s.Snapshot(nil, nil); before != after {
		t.Fatal("identical snapshot woke the UI")
	}
	s.ReplacePins(nil, s.PinRevision())
	assertPinOrder(t, s)
	rows, order, _ := s.Snapshot(nil, nil)
	if rows[order[0]].ID != "4" || rows[order[1]].ID != "7" {
		t.Fatal("unpin changed activity order")
	}
}

func TestConversationPinSnapshotPreservesConcurrentEditsAndDepartures(t *testing.T) {
	s := NewPrivate()
	defer s.Close()
	s.ReplacePins([]model.ID{"1", "2", "3", "4"}, s.PinRevision())
	rev := s.PinRevision()
	s.Pin("u3", true)
	s.Pin("2", false)
	s.SetLeft("g3", true)
	s.ClearThrough("4", DeletionBoundary{At: 55, ID: "51"})
	s.ReplacePins([]model.ID{"2", "3", "4", "5"}, rev)
	assertPinOrder(t, s, "u3", "5")
	s.ReplacePins([]model.ID{"3", "4", "u3"}, s.PinRevision())
	assertPinOrder(t, s, "u3")
	s.SetLeft("3", false)
	s.Add(message("4", "60", "after clear", 99))
	assertPinOrder(t, s, "u3")
}
