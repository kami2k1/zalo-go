package desktop

import (
	"net/http"
	"os"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// A phone import can carry the same original msgId with a different timestamp
// and cloud cursor than the notification that supplied the desktop preview.
func TestConversationDeleteOriginalIDSurvivesRestartAndF5(t *testing.T) {
	testSocialState(t)
	dir := t.TempDir()
	open := func() (*archive, *inbox.Store) {
		a, err := openArchive(dir, "55")
		if err != nil {
			t.Fatal(err)
		}
		s := inbox.NewPrivate()
		s.SetSink(a)
		return a, s
	}
	a, s := open()
	defer func() {
		s.Close()
		if err := a.close(); err != nil {
			t.Error(err)
		}
	}()
	const at = 1700000000000
	prev := inbox.Message{ID: "201", GlobalID: "321", ClientID: "44", UID: "23", At: at, Text: "old"}
	s.RestorePreview("23", "Group", false, prev)
	archived := prev
	archived.At, archived.GlobalID = at+1000, "322"
	a.Put("23", archived)
	a.Put("u23", archived)
	var writes, reloads int
	c := newSyncP2Client(t, "55", "999", func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/group/deleteconver":
			writes++
		case "/api/preloadconvers/get-last-msgs":
			reloads++
			return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"data":{"groupMsgs":[{"idTo":"23","msgId":"201","cliMsgId":"44","uidFrom":"23","ts":1700000002000,"msgType":"webchat","content":"old"}]}}}`), nil
		case "/api/cm/getrecentv2":
			return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"groupId":"23","groupMsgs":[{"idTo":"23","msgId":"201","cliMsgId":"44","uidFrom":"23","ts":1700000002000,"msgType":"webchat","content":"old"}],"lastMsgId":"201","hasMore":false}}`), nil
		case "/api/preloadconvers/get-last-seen":
			return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"clearUnreadInfo":[]}}`), nil
		default:
			t.Errorf("unexpected route %s", r.URL.Path)
		}
		return syncP2JSONResp(r, 200, `{"error_code":0,"data":{}}`), nil
	})
	n := &network{ctx: t.Context(), c: c, archive: a, wg: &sync.WaitGroup{}, hidden: knownHiddenState(), current: "23"}
	online, live = n, true
	installGroups(s, 1)
	threadMenu(0, 200, 200)
	for _, item := range menuItems {
		if item.label == "Xóa hội thoại" {
			item.action()
			break
		}
	}
	if dangerDialog == nil || writes != 0 {
		t.Fatal("delete must wait for confirmation")
	}
	acceptDangerDialog()
	n.wg.Wait()
	if sheet == nil || !sheet.poll() || sheet != nil || writes != 1 || selected != -1 || len(groups.visible()) != 0 {
		t.Fatalf("deletion failed: writes=%d selected=%d visible=%v", writes, selected, groups.visible())
	}
	checkPage := func(id model.ID, want string) {
		t.Helper()
		p, err := a.page(t.Context(), id, inbox.Message{})
		if err != nil || want == "" && len(p) != 0 || want != "" && (len(p) != 1 || p[0].ID != want) {
			t.Errorf("thread %s archive got %v, want %q, error %v", id, p, want, err)
		}
	}
	checkPage("23", "")
	checkPage("u23", "201")
	s.Close()
	if err := a.close(); err != nil {
		t.Fatal(err)
	}
	a, s = open()
	n.archive = a
	if err := a.restoreDirectory(t.Context(), s); err != nil {
		t.Fatal(err)
	}
	if !n.reloadMessages(s, a, nil) || reloads != 1 {
		t.Fatalf("F5 failed %+v", n.reloadProgress.Load())
	}
	if err := a.Flush(); err != nil {
		t.Fatal(err)
	}
	checkPage("23", "")
	installGroups(s, 2)
	for _, slot := range groups.visible() {
		if groups.rows[slot].ID == "23" {
			t.Error("deleted conversation reappeared in the sidebar")
		}
	}
	// A new original may legitimately have a global cursor matching the old msgId.
	s.Add(deletionEvent("23", "202", "201", at+1))
	if err := a.Flush(); err != nil {
		t.Fatal(err)
	}
	checkPage("23", "202")
	checkPage("u23", "201")
	groups.refresh()
	for _, slot := range groups.visible() {
		if r := groups.rows[slot]; r.ID == "23" && r.LastID == "202" {
			return
		}
	}
	t.Fatal("a genuinely new message did not restore the conversation")
}

func TestLeaveGroupPanelConfirmedSkewedPreviewSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("hidden SDL required")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	testSocialState(t)
	defer func() { dangerDialog = nil; modalAction = nil; modalTitle = ""; modalText = "" }()
	a, err := openArchive(t.TempDir(), "100")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	s := inbox.NewPrivate()
	defer s.Close()
	s.SetSink(a)
	s.Describe("950", "Group", 2)
	// The desktop clock is behind the sender. This message is already on screen.
	at := time.Now().Add(time.Minute).UnixMilli()
	s.Add(deletionEvent("950", "201", "321", at))
	var writes int
	c, _, _ := newGroupAdminMockClient(t, "100", func(r recordedRequest) (int, string) {
		switch r.Path {
		case "/api/group/getgi/v2":
			return 200, `{"error_code":0,"data":{"groupId":"950","creatorId":"200","totalMember":2,"memberIds":["100","200"]}}`
		case "/api/group/leave":
			writes++
		default:
			t.Errorf("unexpected route %s", r.Path)
		}
		return 200, `{"error_code":0,"data":{}}`
	})
	n := &network{ctx: t.Context(), c: c, archive: a, wg: &sync.WaitGroup{}, hidden: knownHiddenState(), current: "950", pins: map[model.ID]bool{"950": true}}
	online, live, local = n, true, nil
	installGroups(s, 1)
	W, H, live = 980, 680, false
	initSDL(true)
	defer shutdown()
	live = true
	selectLeaveFromPanel(t)
	n.wg.Wait()
	if sheet == nil || !sheet.poll() || dangerDialog == nil || writes != 0 {
		t.Fatal("confirmation missing or sent early")
	}
	scene()
	_, _, confirm, _, _ := dangerDialog.layout()
	clickOpts(confirm.x+confirm.w/2, confirm.y+confirm.h/2, 1, false)
	n.wg.Wait()
	if sheet == nil || !sheet.poll() || sheet != nil || writes != 1 || !s.Left("950") || selected != -1 || len(groups.visible()) != 0 || n.pins["950"] {
		t.Fatalf("departure failed writes=%d selected=%d visible=%v", writes, selected, groups.visible())
	}
	if p, err := a.page(t.Context(), "950", inbox.Message{}); err != nil || len(p) != 0 {
		t.Errorf("the confirmed preview survived leave: %v %v", p, err)
	}
	s.SetLeft("950", false)
	s.Add(deletionEvent("950", "202", "201", time.Now().Add(time.Second).UnixMilli()))
	p, _, err := s.Page(0, -1, 10)
	if err != nil || len(p) != 1 || p[0].ID != "202" {
		t.Fatalf("rejoin leaked old messages or dropped the new message: %v %v", p, err)
	}
}
