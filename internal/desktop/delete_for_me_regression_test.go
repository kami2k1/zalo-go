package desktop

import (
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func deletionEvent(thread, mid, cursor model.ID, ts int64) event.GroupMessage {
	return event.GroupMessage{GroupID: thread, Message: model.Message{MsgID: mid, GlobalMsgID: cursor, CliMsgID: "44", UIDFrom: "23", MsgType: model.MsgTypeText, TimestampMS: ts, Content: "text " + mid.String()}}
}

func TestDeleteForMeKeepsNewMessageWithMatchingCloudCursor(t *testing.T) {
	for _, before := range []bool{true, false} {
		name := "after"
		if before {
			name = "before"
		}
		t.Run(name, func(t *testing.T) {
			a, err := openArchive(t.TempDir(), "55")
			if err != nil {
				t.Fatal(err)
			}
			defer a.close()
			s := inbox.NewPrivate()
			defer s.Close()
			s.SetSink(a)
			orig := deletionEvent("23", "201", "300", 100)
			orig.IsSelf = true
			s.Add(orig)
			newer := deletionEvent("23", "202", "201", 101)
			if before {
				s.Add(newer)
			}
			s.DeleteForMe("23", "201")
			if !before {
				s.Add(newer)
			}
			rows, _, _ := s.Snapshot(nil, nil)
			p, _, err := s.Page(0, -1, 10)
			if err != nil || len(p) != 1 || p[0].ID != "202" || p[0].Recalled || p[0].Text != "text 202" || rows[0].LastID != "202" || rows[0].LastRecalled || rows[0].Unread != 1 {
				t.Errorf("new message lost in RAM: page=%+v row=%+v err=%v", p, rows[0], err)
			}
			if err = a.Flush(); err != nil {
				t.Fatal(err)
			}
			db, err := a.page(t.Context(), "23", inbox.Message{})
			if err != nil || len(db) != 1 || db[0].ID != "202" || db[0].Text != "text 202" {
				t.Errorf("wrong archive target: %+v err=%v", db, err)
			}
		})
	}
}

func TestDeleteForMeRejectsLateEventsAfterRestart(t *testing.T) {
	for _, mode := range []string{"live", "F5", "rejoin", "preview", "page"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			open := func() *archive {
				a, err := openArchive(dir, "55")
				if err != nil {
					t.Fatal(err)
				}
				return a
			}
			prev := open()
			old := inbox.NewPrivate()
			old.SetSink(prev)
			orig := deletionEvent("23", "201", "300", 100)
			old.Add(orig)
			old.DeleteForMe("23", "201")
			old.Close()
			if err := prev.close(); err != nil {
				t.Fatal(err)
			}
			a := open()
			defer a.close()
			s := inbox.NewPrivate()
			defer s.Close()
			s.SetSink(a)
			s.Describe("23", "Test", 3)
			switch mode {
			case "live":
				s.Add(orig)
			case "page":
				s.NewPageReplay(0).ReplayPage([]event.GroupMessage{orig}, "200")
			case "F5":
				testSocialState(t)
				const msg = `{"idTo":"23","uidFrom":"23","msgId":"201","globalMsgId":"300","cliMsgId":"44","ts":100,"msgType":"webchat","content":"private"}`
				c := newSyncP2Client(t, "55", "999", func(r *http.Request) (*http.Response, error) {
					switch r.URL.Path {
					case "/api/preloadconvers/get-last-msgs":
						return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"groupMsgs":[`+msg+`]}}`), nil
					case "/api/preloadconvers/get-last-seen":
						return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"clearUnreadInfo":[]}}`), nil
					case "/api/cm/getrecentv2":
						return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"groupId":"23","groupMsgs":[`+msg+`],"lastMsgId":"300","hasMore":false}}`), nil
					}
					t.Fatalf("unexpected route %s", r.URL.Path)
					return nil, nil
				})
				n := &network{ctx: t.Context(), c: c, archive: a}
				defer n.close()
				if !n.reloadMessages(s, a, nil) || n.reloadProgress.Load().added != 0 {
					t.Errorf("reload restored a deleted message: %+v", n.reloadProgress.Load())
				}
			case "rejoin":
				s.SetLeft("23", true)
				s.SetLeft("23", false)
				s.Add(orig)
			case "preview":
				s.RestorePreview("23", "Test", false, inbox.Message{ID: "201", At: 100, Text: "private"})
			}
			rows, _, _ := s.Snapshot(nil, nil)
			p, _, err := s.Page(0, -1, 10)
			if err != nil || len(p) != 0 || rows[0].Unread != 0 || rows[0].LastID != "" || rows[0].Preview != "" {
				t.Errorf("deleted row returned via %s: page=%d row=%+v err=%v", mode, len(p), rows[0], err)
			}
			s.Add(deletionEvent("23", "202", "201", 101))
			s.Add(deletionEvent("u23", "201", "300", 100))
			rows, _, _ = s.Snapshot(nil, nil)
			if len(rows) != 2 || rows[0].LastID != "202" || rows[0].Unread != 1 || rows[1].LastID != "201" || rows[1].Unread != 1 {
				t.Errorf("unrelated message affected %+v", rows)
			}
		})
	}
}

func TestDeleteForMeUsesIndexedTombstonesAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	a, err := openArchive(dir, "55")
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= inbox.RecentIDs+1; i++ {
		a.Put("23", inbox.Message{ID: strconv.Itoa(i), At: int64(i), Recalled: true, DeletedForMe: true})
	}
	if err := a.close(); err != nil {
		t.Fatal(err)
	}
	a, err = openArchive(dir, "55")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	var detail string
	var id, parent, unused int
	if err := a.db.QueryRow("EXPLAIN QUERY PLAN SELECT thread,mid FROM history WHERE hidden=2 ORDER BY thread,mid").Scan(&id, &parent, &unused, &detail); err != nil || !strings.Contains(detail, "hist_deleted_for_me") {
		t.Fatalf("unexpected startup query plan %q err=%v", detail, err)
	}
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("23", "Test", 3)
	s.SetSink(a)
	for i := 1; i <= inbox.RecentIDs+1; i++ {
		if s.Replay(deletionEvent("23", model.ID(strconv.Itoa(i)), "", int64(i)), "") {
			t.Fatalf("deleted message %d was replayed", i)
		}
	}
	if !s.Replay(deletionEvent("23", "5000", "", 5000), "") {
		t.Fatal("new delivery suppressed")
	}
}

func TestDeleteForMeCanReloadReadOnlyLegacyArchive(t *testing.T) {
	a, err := openArchive(t.TempDir(), "55")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	a.Put("23", inbox.Message{ID: "201", At: 100, Recalled: true, DeletedForMe: true})
	if err := a.Flush(); err != nil {
		t.Fatal(err)
	}
	if _, err := a.db.Exec("DROP INDEX hist_deleted_for_me"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.db.Exec("DROP TABLE history_suppressed"); err != nil {
		t.Fatal(err)
	}
	reader := &archive{db: a.readDB, index: a.index}
	for range 2 {
		if err := reader.loadDeletions(); err != nil {
			t.Fatal(err)
		}
		if len(reader.deletedAtOpen[[12]byte(reader.tag("23"))]) != 1 {
			t.Fatal("missing or duplicated private deletion")
		}
	}
	if _, err := a.db.Exec("INSERT INTO history(thread,mid,ts,hidden) VALUES(x'00',x'01',1,2)"); err != nil {
		t.Fatal(err)
	}
	if err := reader.loadDeletions(); err == nil {
		t.Fatal("accepted a malformed deletion tag")
	}
	if check := reader.DeletedMessageFilter("23"); check == nil || !check("201") {
		t.Fatal("failed reload discarded the previous filter")
	}
}

func TestDeleteConversationSidebarKeepsNewSelfEcho(t *testing.T) {
	testSocialState(t)
	defer func() { dangerDialog = nil }()
	a, err := openArchive(t.TempDir(), "55")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	s := inbox.NewPrivate()
	defer s.Close()
	s.SetSink(a)
	s.Describe("23", "Nhóm", 3)
	s.Add(deletionEvent("23", "201", "301", 100))
	self := deletionEvent("23", "202", "302", 100)
	self.IsSelf = true
	self.UIDFrom = "55"
	self.CliMsgID = "45"
	var route, form string
	c := testStickerMockClient(t, "55", func(r *http.Request) (*http.Response, error) {
		route, form = r.URL.Path, r.FormValue("params")
		s.Echo(self)
		return testStickerOKResponse(r, "{}"), nil
	})
	online = &network{ctx: t.Context(), c: c, archive: a, hidden: knownHiddenState(), wg: &sync.WaitGroup{}}
	live = true
	installGroups(s, 1)
	threadMenu(0, 220, 200)
	for _, it := range menuItems {
		if it.label == "Xóa hội thoại" {
			it.action()
			break
		}
	}
	if dangerDialog == nil || modalAction == nil || route != "" {
		t.Fatal("missing sidebar confirmation")
	}
	acceptDangerDialog()
	d := sheet
	online.wg.Wait()
	if d == nil || !d.poll() || sheet != nil || route != "/api/group/deleteconver" {
		t.Fatalf("sidebar deletion failed: %s", route)
	}
	last, _ := decryptTestParams(t, form)["conver"].(map[string]any)
	if last["globalMsgId"] != "201" {
		t.Fatalf("wrong deletion target: %+v", last)
	}
	p, _, err := s.Page(0, -1, 10)
	if err != nil || len(p) != 1 || p[0].ID != "202" || !p[0].Self {
		t.Fatalf("new send was deleted: %+v err=%v", p, err)
	}
	s.Add(self)
	if err := a.Flush(); err != nil {
		t.Fatal(err)
	}
	db, err := a.page(t.Context(), "23", inbox.Message{})
	if err != nil || len(db) != 1 || db[0].ID != "202" || !db[0].Self {
		t.Fatalf("new send did not persist: %+v err=%v", db, err)
	}
}

func TestDeleteConversationIgnoresUndatedServerReplay(t *testing.T) {
	a, err := openArchive(t.TempDir(), "55")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	if err := a.ClearHistoryThrough("23", inbox.DeletionBoundary{At: 100, ID: "201"}); err != nil {
		t.Fatal(err)
	}
	s := inbox.NewPrivate()
	defer s.Close()
	s.SetSink(a)
	s.Add(deletionEvent("23", "200", "800", 0))
	s.Add(deletionEvent("23", "202", "801", 0))
	p, _, err := s.Page(0, -1, 10)
	if err != nil || len(p) != 1 || p[0].ID != "202" || s.Stats().Unread != 1 {
		t.Fatalf("undated delivery bypassed the deletion boundary: %+v err=%v", p, err)
	}
}
