package inbox

import (
	"github.com/kami2k1/zalo-api/model"
	"testing"
)

func TestLatePreviewsAndRecall(t *testing.T) {
	s := NewPrivate()
	defer s.Close()
	s.Add(message("1", "11", "new", 100))
	s.Backfill(message("2", "21", "earlier", 99))
	s.Backfill(message("1", "10", "old", 80))
	rows, order, _ := s.Snapshot(nil, nil)
	if order[0] != 0 || rows[0].Preview != "new" || rows[1].Unread != 0 || s.Stats().Unread != 1 {
		t.Fatal("late preload moved a live chat or changed unread")
	}
	s.Recall("g3", "31")
	msg := message("3", "31", "private", 101)
	msg.Quote = &model.QuoteData{Msg: "quoted"}
	s.Add(msg)
	page, _, e := s.Page(2, -1, 1)
	if e != nil || len(page) != 1 || !page[0].Recalled || page[0].Plain || page[0].Quote != "" || page[0].Text == "private" {
		t.Fatal("undo preceding delivery")
	}
	s.React("g1", "11", "👍")
	p, _, _ := s.Page(0, -1, 1)
	if p[0].Reaction != "👍" {
		t.Fatal("reaction")
	}
	s.Recall("1", "11")
	p, _, _ = s.Page(0, -1, 1)
	if p[0].Reaction != "" {
		t.Fatal("reaction after recall")
	}
}
