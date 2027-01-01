package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestUnreadSurvivesInterruptedDirectorySave(t *testing.T) {
	root := t.TempDir()
	start := func() (*archive, *inbox.Store) {
		t.Helper()
		a, err := openArchive(root, "100")
		if err != nil {
			t.Fatal(err)
		}
		s := inbox.NewPrivate()
		s.SetSink(a)
		return a, s
	}
	// Drain only SQLite. Do not call the normal sign-out directory saver.
	stop := func(a *archive, s *inbox.Store) {
		t.Helper()
		s.SetSink(nil)
		if err := a.Flush(); err != nil {
			t.Fatal(err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		if err := a.close(); err != nil {
			t.Fatal(err)
		}
	}
	a, s := start()
	s.Add(unreadFixture("51", 500))
	rows, _, _ := s.Snapshot(nil, nil)
	if err := a.writeSetting(directoryKey, storedNames(rows)); err != nil {
		t.Fatal(err)
	}
	for i := 501; i <= 560; i++ {
		s.Add(unreadFixture("51", i))
	}
	s.Add(unreadFixture("52", 570))
	s.Backfill(unreadFixture("53", 590))
	stop(a, s)

	a, s = start()
	names, err := a.loadDirectoryCursors(s)
	if err != nil {
		t.Fatal(err)
	}
	if s.ReplayCursor("51") != "9560" || s.ReplayCursor("52") != "9570" || s.Stats().Unread != 62 {
		t.Fatalf("wrong durable boundary: %s %s, unread=%d", s.ReplayCursor("51"), s.ReplayCursor("52"), s.Stats().Unread)
	}
	// A listener can race the asynchronous name/preview scan.
	s.Replay(unreadFixture("51", 560), "")
	s.Replay(unreadFixture("51", 561), "")
	if err := a.restoreDirectoryRows(t.Context(), s, names); err != nil {
		t.Fatal(err)
	}
	rows, _, _ = s.Snapshot(nil, nil)
	if s.Stats().Unread != 63 {
		t.Fatalf("repeated page or lost arrivals: %+v", s.Stats())
	}
	for i, r := range rows {
		switch r.ID {
		case "51":
			if r.Unread != 62 || r.LastID != "561" || len(r.UnreadReceipts) != 50 || r.UnreadReceipts[0].Global != "512" {
				t.Fatalf("wrong receipt window: %+v", r)
			}
			s.ReconcileLastSeen("51", "557")
		case "52":
			if r.Unread != 1 || s.ReadDisplayed(i, r).ID != "52" {
				t.Fatal("new thread missing after incomplete shutdown")
			}
		case "53":
			if r.Unread != 0 {
				t.Fatal("history import invented unread")
			}
		}
	}
	s.Recall("51", "559")
	stop(a, s)

	a, s = start()
	defer stop(a, s)
	if err := a.restoreDirectory(t.Context(), s); err != nil {
		t.Fatal(err)
	}
	rows, _, _ = s.Snapshot(nil, nil)
	if len(rows) != 3 || s.Stats().Unread != 3 {
		t.Fatalf("local read/phone read/recall did not survive restart: %+v", rows)
	}
	for _, r := range rows {
		if r.ID == "51" && (r.Unread != 3 || len(r.UnreadReceipts) != 3 || r.UnreadReceipts[1].Global != "560") {
			t.Fatalf("unexpected receipts after recall: %+v", r)
		}
		if r.ID == "52" && r.Unread != 0 {
			t.Fatal("old directory revived a locally read conversation")
		}
	}
	var count int
	if err := a.db.QueryRow("SELECT count(*) FROM history").Scan(&count); err != nil || count != 64 {
		t.Fatalf("read markers must not insert empty history rows: n=%d err=%v", count, err)
	}
	var blob []byte
	if err := a.db.QueryRow("SELECT body FROM thread_unread WHERE thread=?", a.tag("51")[:12]).Scan(&blob); err != nil ||
		bytes.Contains(blob, []byte(`"Receipts"`)) || bytes.Contains(blob, []byte(`"Count"`)) {
		t.Fatalf("checkpoint did not use sealed storage: %v", err)
	}
}

func TestUnreadTransactionRollbackAndTemporaryMessages(t *testing.T) {
	a, err := openArchive(t.TempDir(), "100")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	_, err = a.db.Exec(`CREATE TRIGGER fail_badge BEFORE INSERT ON thread_unread BEGIN SELECT RAISE(ABORT,'test rollback'); END`)
	if err != nil {
		t.Fatal(err)
	}
	badge := inbox.UnreadCheckpoint{ID: "51", Last: "9500", Head: "500", Count: 1}
	if err := a.flush([]record{{id: "51", msg: inbox.Message{ID: "500", At: 500, Text: "rollback"}, unread: &badge}}); err == nil {
		t.Fatal("trigger should abort the entire transaction")
	}
	var count int
	if err := a.db.QueryRow("SELECT count(*) FROM history").Scan(&count); err != nil || count != 0 {
		t.Fatalf("message committed without its badge: count=%d err=%v", count, err)
	}
	if _, err := a.db.Exec(`DROP TRIGGER fail_badge`); err != nil {
		t.Fatal(err)
	}
	s := inbox.NewPrivate()
	defer s.Close()
	s.SetSink(a)
	tmp := unreadFixture("51", 500)
	tmp.TimestampMS, tmp.TTL = time.Now().UnixMilli()-100, 60000
	s.Add(tmp)
	permanent := unreadFixture("51", 501)
	permanent.TimestampMS = tmp.TimestampMS + 1
	s.Add(permanent)
	if err := a.Flush(); err != nil {
		t.Fatal(err)
	}
	next := inbox.NewPrivate()
	defer next.Close()
	if err := a.restoreDirectory(t.Context(), next); err != nil {
		t.Fatal(err)
	}
	rows, _, _ := next.Snapshot(nil, nil)
	if len(rows) != 1 || rows[0].Unread != 1 || len(rows[0].UnreadReceipts) != 1 || rows[0].UnreadReceipts[0].Global != "501" {
		t.Fatalf("temporary message persisted after restart: %+v", rows)
	}
}

func TestReadBehindTemporaryPreviewSurvivesRestart(t *testing.T) {
	root := t.TempDir()
	a, err := openArchive(root, "100")
	if err != nil {
		t.Fatal(err)
	}
	s := inbox.NewPrivate()
	s.SetSink(a)
	for _, id := range []model.ID{"51", "52"} {
		v := unreadFixture(id, 500)
		v.TimestampMS = time.Now().UnixMilli() - 100
		s.Add(v)
		temp := unreadFixture(id, 501)
		temp.TimestampMS, temp.TTL = v.TimestampMS+20, 60000
		s.Add(temp)
	}
	rows, _, _ := s.Snapshot(nil, nil)
	if len(rows) != 2 || !rows[0].LastTransient || rows[0].Unread != 2 || s.ReadDisplayed(0, rows[0]).ID == "" {
		t.Fatal("missing temporary preview")
	}
	rows, _, _ = s.Snapshot(nil, nil)
	names := storedNames(rows)
	for _, v := range names {
		if v.Last != "" || v.Unread != 0 {
			t.Fatal("temporary metadata leaked into directory")
		}
	}
	if err := a.writeSetting(directoryKey, names); err != nil {
		t.Fatal(err)
	}
	s.SetSink(nil)
	s.Close()
	if err = a.close(); err != nil {
		t.Fatal(err)
	}
	a, err = openArchive(root, "100")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	s = inbox.NewPrivate()
	defer s.Close()
	if err = a.restoreDirectory(t.Context(), s); err != nil {
		t.Fatal(err)
	}
	rows, _, _ = s.Snapshot(nil, nil)
	if len(rows) != 2 || s.Stats().Unread != 1 {
		t.Fatalf("read changed after restart: %+v", rows)
	}
	for _, row := range rows {
		if row.LastID != "500" || row.LastGlobalID != "9500" || row.Unread != map[model.ID]uint64{"51": 0, "52": 1}[row.ID] {
			t.Fatalf("wrong durable preview or unread: %+v", row)
		}
	}
}

func TestRecallDistinctCloudIDWorksBeforeAndAfterDelivery(t *testing.T) {
	a, err := openArchive(t.TempDir(), "100")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	s := inbox.NewPrivate()
	defer s.Close()
	s.SetSink(a)
	for _, id := range []model.ID{"51", "52", "53"} {
		s.Add(unreadFixture(id, 500))
		if id == "51" {
			s.Recall(id, "9501")
		}
		s.Add(unreadFixture(id, 501))
		if id == "52" {
			s.Recall(id, "9501")
		}
	}
	rows, _, _ := s.Snapshot(nil, nil)
	for i, r := range rows {
		want := r.ID != "53"
		page, _, err := s.Page(i, -1, 8)
		if err != nil || len(page) != 2 || page[0].Recalled != want || r.LastRecalled != want || r.Unread != map[bool]uint64{true: 1, false: 2}[want] {
			t.Fatalf("wrong recall in RAM: %s, %+v, %+v, %v", r.ID, r, page, err)
		}
	}
	// The archive worker can also receive a cloud tombstone without a
	// running inbox, e.g. when processing a page from before this login.
	for _, id := range []model.ID{"54", "55"} {
		if id == "54" {
			a.Forget(id, "9501")
		}
		a.Put(id, inbox.Message{ID: "501", GlobalID: "9501", At: 501, Text: "must not return"})
		if id == "55" {
			a.Forget(id, "9501")
		}
	}
	if err := a.Flush(); err != nil {
		t.Fatal(err)
	}
	for _, id := range []model.ID{"51", "52", "53", "54", "55"} {
		msgs, err := a.page(t.Context(), id, inbox.Message{})
		want := map[model.ID]int{"51": 1, "52": 1, "53": 2, "54": 0, "55": 0}[id]
		if err != nil || len(msgs) != want {
			t.Fatalf("archive for %s got %+v, %v", id, msgs, err)
		}
		late := []inbox.Message{{ID: "501", GlobalID: "9501", Text: "old response"}}
		if err := a.redact(t.Context(), id, late); err != nil || late[0].Recalled != (id != "53") {
			t.Fatalf("late response resurrected in %s: %+v %v", id, late, err)
		}
	}
	fresh := inbox.NewPrivate()
	defer fresh.Close()
	if err := a.restoreDirectory(t.Context(), fresh); err != nil {
		t.Fatal(err)
	}
	if fresh.Stats().Unread != 4 {
		t.Fatalf("recalled unread reappeared on restart: %+v", fresh.Stats())
	}
}

func TestHistoryPreservesCloudCursorAndScopesUndo(t *testing.T) {
	raw := []byte(`{"groupMsgs":[
		{"msgId":"31","globalMsgId":"931","idTo":"51","uidFrom":"12","msgType":"webchat","ts":10,"content":"keep","paramsExt":{"countUnread":0}},
		{"msgId":"32","globalMsgId":"932","idTo":"51","uidFrom":"12","msgType":"webchat","ts":20,"content":"remove"},
		{"msgId":"34","idTo":"52","uidFrom":"12","msgType":"chat.undo","ts":40,"content":{"globalMsgId":"931"}},
		{"msgId":"35","idTo":"51","uidFrom":"12","msgType":"chat.undo","ts":50,"content":{"globalMsgId":"932"}}
	]}`)
	page, ok := decodeHistory(raw, "100", "g51")
	if !ok || len(page) != 2 {
		t.Fatalf("bad page: %+v", page)
	}
	for _, m := range page {
		if m.GlobalID != "9"+m.ID || m.Recalled != (m.ID == "32") || m.SkipUnread != (m.ID == "31") {
			t.Fatalf("wrong wire mapping: %+v", m)
		}
	}
}

func TestInitialPreloadUsesArchiveCursorsBeforeDirectoryRestore(t *testing.T) {
	a, err := openArchive(t.TempDir(), "100")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	a.Put("23", inbox.Message{ID: "2300", GlobalID: "9300", At: 1000, Text: "Nhóm đã lưu"})
	a.Put("u77", inbox.Message{ID: "7700", GlobalID: "9700", At: 2000, Text: "Tin riêng đã lưu"})
	if err := a.Flush(); err != nil {
		t.Fatal(err)
	}
	s := inbox.NewPrivate()
	defer s.Close()
	var requests int
	var cursors map[string]string
	c := newSyncP2Client(t, "100", "999", func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != "/api/preloadconvers/get-last-msgs" {
			t.Fatalf("unexpected request %s", req.URL.Path)
		}
		requests++
		params := decryptSyncP2QueryParams(t, req)
		raw, ok := params["threadIdLocalMsgId"].(string)
		if !ok || json.Unmarshal([]byte(raw), &cursors) != nil {
			t.Fatalf("missing archive cursor payload: %+v", params)
		}
		return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"groupMsgs":[{"msgId":"9301","uidFrom":"12","idTo":"g23","ts":3000,"msgType":"webchat","content":"Tin mới từ máy chủ"}]}}`), nil
	})
	rows, _, _ := s.Snapshot(nil, nil)
	if len(rows) != 0 {
		t.Fatal("fixture must begin with empty RAM store")
	}
	if !preloadWithArchive(t.Context(), c, s, a) {
		t.Fatal("initial server preload failed")
	}
	if requests != 1 || cursors["23_1"] != "2300" || cursors["77_0"] != "7700" {
		t.Fatalf("GetLastMsgs must use stored msgId: requests=%d cursors=%v", requests, cursors)
	}
	snap := preloadLastMsgCursors(t.Context(), nil, a)
	if snap.before("23") != "9300" || snap.before("u77") != "9700" {
		t.Fatalf("cloud recovery lost separate globalMsgId cursors: %v", snap.local)
	}
	rows, _, _ = s.Snapshot(nil, nil)
	if len(rows) != 1 || rows[0].ID != "23" || rows[0].LastID != "9301" || rows[0].Preview != "Tin mới từ máy chủ" {
		t.Fatalf("initial HTTP response did not populate latest group preview: %+v", rows)
	}
}

func TestOlderDirectoryRestoreDoesNotOverwriteNewServerPreview(t *testing.T) {
	a, err := openArchive(t.TempDir(), "100")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	if err := a.writeSetting(directoryKey, []storedThread{{ID: "23", Name: "Nhóm đã lưu"}}); err != nil {
		t.Fatal(err)
	}
	a.Put("23", inbox.Message{ID: "2300", At: 1000, Text: "Tin cũ trên máy"})
	if err := a.Flush(); err != nil {
		t.Fatal(err)
	}
	s := inbox.NewPrivate()
	defer s.Close()
	s.Backfill(event.GroupMessage{GroupID: "23", Message: model.Message{MsgID: "2301", IDTo: "g23", UIDFrom: "12", MsgType: model.MsgTypeText, Content: "Tin mới từ máy chủ", TimestampMS: 3000}})
	before := s.Stats()
	if err := a.restoreDirectory(t.Context(), s); err != nil {
		t.Fatal(err)
	}
	rows, _, _ := s.Snapshot(nil, nil)
	if len(rows) != 1 || rows[0].LastID != "2301" || rows[0].At != 3000 || rows[0].Preview != "Tin mới từ máy chủ" {
		t.Fatalf("late local restore overwrote latest message: %+v", rows)
	}
	if rows[0].Name != "Nhóm đã lưu" {
		t.Fatalf("late local restore lost the missing cached name: %+v", rows[0])
	}
	if after := s.Stats(); after.Accepted != before.Accepted || after.Unread != before.Unread {
		t.Fatalf("local restore generated duplicate message or unread: before=%+v after=%+v", before, after)
	}
	page, _, err := s.Page(0, -1, 10)
	if err != nil || len(page) != 1 || page[0].ID != "2301" {
		t.Fatalf("local restore changed live history: page=%+v err=%v", page, err)
	}
}

func TestDirectoryRestoreFailureDoesNotBlockIndependentInitialPreload(t *testing.T) {
	a, err := openArchive(t.TempDir(), "100")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	if err := a.writeSetting(directoryKey, "wrong directory type"); err != nil {
		t.Fatal(err)
	}
	s := inbox.NewPrivate()
	defer s.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var wg sync.WaitGroup
	n := &network{archive: a, ctx: ctx, wg: &wg}
	n.openDirectory(s)
	var requests int
	c := newSyncP2Client(t, "100", "999", func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != "/api/preloadconvers/get-last-msgs" {
			t.Fatalf("unexpected request %s", req.URL.Path)
		}
		requests++
		return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"groupMsgs":[{"msgId":"2301","uidFrom":"12","idTo":"g23","ts":3000,"msgType":"webchat","content":"Tin mới dù thư mục lỗi"}]}}`), nil
	})
	// Mirrors login's independent eager request. A local directory failure
	// must not suppress this real mock-HTTP request or its response.
	if !preloadWithArchive(ctx, c, s, a) {
		t.Fatal("directory failure blocked server preload")
	}
	wg.Wait()
	select {
	case err := <-n.directory.loading:
		if err == nil {
			t.Fatal("fixture did not reproduce directory error")
		}
	default:
		t.Fatal("directory restore did not finish")
	}
	rows, _, _ := s.Snapshot(nil, nil)
	if requests != 1 || len(rows) != 1 || rows[0].LastID != "2301" || rows[0].Preview != "Tin mới dù thư mục lỗi" {
		t.Fatalf("initial request/preview missing after directory failure: requests=%d rows=%+v", requests, rows)
	}
}
