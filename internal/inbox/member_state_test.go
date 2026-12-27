package inbox

import (
	"testing"

	"github.com/kami2k1/zalo-api/model"
)

func TestSetRemovedHidesDirectAndGroupRows(t *testing.T) {
	s := NewPrivate()
	defer s.Close()
	s.Describe("u23", "Bạn", 0)
	s.Describe("23", "Nhóm", 3)
	rows, order, _ := s.Snapshot(nil, nil)
	if len(rows) != 2 || len(order) != 2 {
		t.Fatalf("seed rows missing: rows=%d order=%d", len(rows), len(order))
	}
	s.SetRemoved(model.ID("u23"), true)
	s.SetRemoved(model.ID("23"), true)
	rows, _, _ = s.Snapshot(rows, order)
	for _, row := range rows {
		if !row.Left {
			t.Fatalf("removed row was not marked: %+v", row)
		}
	}
}
