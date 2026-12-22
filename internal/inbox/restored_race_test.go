package inbox

import "testing"

func TestLateRestoreFillsMissingNameWithoutReplacingFreshState(t *testing.T) {
	s := NewPrivate()
	defer s.Close()
	s.Backfill(message("23", "2301", "Tin mới từ server", 3000))
	s.SetLeft("23", true)
	_, _, before := s.Snapshot(nil, nil)
	s.RestorePreview("23", "Tên nhóm trên máy", false, Message{ID: "2300", At: 1000, Text: "Tin cũ trên máy"})
	rows, _, after := s.Snapshot(nil, nil)
	if len(rows) != 1 || rows[0].Name != "Tên nhóm trên máy" {
		t.Fatalf("newer live preview prevented missing cached name restoration: %+v", rows)
	}
	if rows[0].Preview != "Tin mới từ server" || rows[0].At != 3000 || rows[0].LastID != "2301" || !rows[0].Left {
		t.Fatalf("cached metadata changed current preview or departure state: %+v", rows[0])
	}
	if after <= before {
		t.Fatal("restored name did not invalidate sidebar revision")
	}
	s.Describe("23", "Tên mới từ server", 3)
	s.RestorePreview("23", "Tên cũ trên máy", false, Message{ID: "2300", At: 1000, Text: "Tin cũ trên máy"})
	rows, _, _ = s.Snapshot(nil, nil)
	if rows[0].Name != "Tên mới từ server" || !rows[0].Left {
		t.Fatal("older directory replaced an existing name or departure state")
	}
}
