package desktop

import (
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"testing"
	"zalo-go/internal/inbox"
)

func TestDeleteHistorySurvivesRestartAndDelayedPages(t *testing.T) {
	dir := t.TempDir()
	open := func() *archive {
		a, err := openArchive(dir, "55")
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	a := open()
	a.Put("23", inbox.Message{ID: "9", At: 99, Text: "old"})
	a.Put("23", inbox.Message{ID: "10", At: 100, Text: "deleted"})
	a.Put("23", inbox.Message{ID: "11", At: 100, Text: "new"})
	a.Put("u23", inbox.Message{ID: "10", At: 100, Text: "other"})
	cut := inbox.DeletionBoundary{At: 100, ID: "10"}
	if err := a.ClearHistoryThrough("g23", cut); err != nil {
		t.Fatal(err)
	}
	a.Put("23", inbox.Message{ID: "8", At: 99, Text: "late"})
	a.Put("23", inbox.Message{ID: "10", At: 100, Text: "replayed"})
	a.Put("23", inbox.Message{ID: "12", At: 101, Text: "later"})
	if err := a.close(); err != nil {
		t.Fatal(err)
	}
	a = open()
	defer a.close()
	p, err := a.page(t.Context(), "23", inbox.Message{})
	if err != nil || len(p) != 2 || p[0].ID != "12" || p[1].ID != "11" {
		t.Fatalf("archive after restart %+v %v", p, err)
	}
	if p, err := a.page(t.Context(), "u23", inbox.Message{}); err != nil || len(p) != 1 {
		t.Fatalf("another conversation changed %+v %v", p, err)
	}
	s := inbox.NewPrivate()
	defer s.Close()
	s.SetSink(a)
	s.RestorePreview("23", "group", false, inbox.Message{At: 99, ID: "9"})
	rows, _, _ := s.Snapshot(nil, nil)
	if len(rows) != 1 || !rows[0].Removed || rows[0].Left {
		t.Fatalf("old preview %+v", rows)
	}
	if s.Replay(event.GroupMessage{GroupID: "g23", Message: model.Message{MsgID: "7", TimestampMS: 93, UIDFrom: "3"}}, "") {
		t.Fatal("F5 restored a deleted message")
	}
	if err := a.restoreDirectory(t.Context(), s); err != nil {
		t.Fatal(err)
	}
	rows, _, _ = s.Snapshot(nil, nil)
	if rows[0].Removed || rows[0].LastID != "12" {
		t.Fatalf("new preview not restored %+v", rows)
	}
}

func TestDeletionFallsBackToOriginalMessageNotCloudCursor(t *testing.T) {
	s := inbox.NewPrivate()
	defer s.Close()
	s.Add(event.GroupMessage{GroupID: "23", Message: model.Message{MsgID: "101", GlobalMsgID: "9001", UIDFrom: "71", CliMsgID: "81", TimestampMS: 100}})
	w, ok, err := findDeletionWatermark(t.Context(), s, nil, 0, inbox.Row{ID: "23", LastID: "102", LastGlobalID: "9002"}, inbox.DeletionBoundary{At: 101, ID: "102"})
	if err != nil || !ok || w.OwnerID != "71" || w.CliMsgID != "81" || w.GlobalMsgID != "101" {
		t.Fatalf("wrong original %+v %v %v", w, ok, err)
	}
	if _, ok, err := findDeletionWatermark(t.Context(), nil, nil, 0, inbox.Row{ID: "u23", LastID: "102"}, inbox.DeletionBoundary{At: 101}); err != nil || ok {
		t.Fatal("manufactured a request without an author")
	}
}

func TestDeleteForMeHidesRowsAndRecallKeepsItsPlaceholder(t *testing.T) {
	a, err := openArchive(t.TempDir(), "55")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	s := inbox.NewPrivate()
	defer s.Close()
	s.SetSink(a)
	for i, id := range []model.ID{"201", "202", "203"} {
		s.Add(event.GroupMessage{GroupID: "23", Message: model.Message{MsgID: id, TimestampMS: int64(100 + i), Content: id.String(), UIDFrom: "77", CliMsgID: "12"}})
	}
	s.DeleteForMe("23", "203")
	rows, _, _ := s.Snapshot(nil, nil)
	if rows[0].LastID != "202" || rows[0].Unread != 2 || rows[0].LastRecalled {
		t.Fatalf("preview was not rolled back %+v", rows[0])
	}
	s.Recall("23", "202")
	page, _, err := s.Page(0, -1, 10)
	if err != nil || len(page) != 2 || page[0].ID != "202" || !page[0].Recalled || page[0].DeletedForMe {
		t.Fatalf("timeline %+v %v", page, err)
	}
	if err = a.Flush(); err != nil {
		t.Fatal(err)
	}
	stale := []inbox.Message{{ID: "203", Text: "must not come back"}, {ID: "202", Text: "must be recalled"}}
	if err := a.redact(t.Context(), "23", stale); err != nil {
		t.Fatal(err)
	}
	if !stale[0].DeletedForMe || !stale[1].Recalled || stale[1].DeletedForMe {
		t.Fatalf("lost distinction on disk %+v", stale)
	}
	merged := mergeHistory(stale, nil)
	if len(merged) != 1 || merged[0].ID != "202" {
		t.Fatalf("stale history %+v", merged)
	}
}
