package desktop

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestGroupLeaveFromPanelAndRestart(t *testing.T) {
	for _, tc := range []struct {
		name                                               string
		community, silent, rejected, owner, changeRejected bool
	}{
		{name: "ordinary"},
		{name: "silent", silent: true},
		{name: "community", community: true, silent: true},
		{name: "reject", rejected: true},
		{name: "owner", owner: true},
		{name: "transfer rejected", owner: true, changeRejected: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testSocialState(t)
			defer func() { dangerDialog = nil }()
			dir := t.TempDir()
			a, err := openArchive(dir, "100")
			if err != nil {
				t.Fatal(err)
			}
			s := inbox.NewPrivate()
			defer func() {
				s.Close()
				if err := a.close(); err != nil {
					t.Error(err)
				}
			}()
			s.SetSink(a)
			s.Describe("950", "Nhóm", 3)
			s.DescribeFriend("200", "Bạn", "")
			at := time.Now().Add(-time.Minute).UnixMilli()
			add := func(id model.ID, ts int64) {
				s.Add(event.GroupMessage{GroupID: "950", Message: model.Message{MsgID: id, UIDFrom: "200", CliMsgID: "33", MsgType: model.MsgTypeText, Content: "test", TimestampMS: ts}})
			}
			add("101", at)
			if err = a.Flush(); err != nil {
				t.Fatal(err)
			}
			var writes []string
			creator := "200"
			if tc.owner {
				creator = "100"
			}
			typ := 1
			if tc.community {
				typ = 2
			}
			client, _, _ := newGroupAdminMockClient(t, "100", func(req recordedRequest) (int, string) {
				switch req.Path {
				case "/api/group/getgi/v2":
					return 200, fmt.Sprintf(`{"error_code":0,"data":{"groupId":"950","creatorId":"%s","name":"Nhóm","type":%d,"totalMember":2,"memberIds":["100","200"],"version":"2"}}`, creator, typ)
				case "/api/social/friend/getminiprofiles":
					return 200, `{"error_code":0,"data":{"profiles":{"200":{"userId":"200","displayName":"Bạn"}}}}`
				case "/api/group/change-owner":
					writes = append(writes, "change")
					if tc.changeRejected {
						return 200, `{"error_code":108,"error_message":"reject"}`
					}
					creator = "200"
				case "/api/group/leave":
					writes = append(writes, fmt.Sprint("leave=", req.Params["silent"]))
					if tc.rejected {
						return 200, `{"error_code":108,"error_message":"reject"}`
					}
				default:
					t.Errorf("unexpected request %s", req.Path)
				}
				return 200, `{"error_code":0,"data":{}}`
			})
			online = &network{c: client, ctx: t.Context(), wg: &sync.WaitGroup{}, hidden: knownHiddenState(), archive: a, current: "950", pins: map[model.ID]bool{"950": true}, drafts: map[model.ID]string{"950": "draft"}}
			live = true
			installGroups(s, 2)
			var rp rightPanelState
			rp.triggerLeaveGroup(0, groups.rows[0])
			poll := func() {
				t.Helper()
				online.wg.Wait()
				if sheet == nil || !sheet.poll() {
					t.Fatal("no reply to pending action")
				}
			}
			poll()
			if tc.owner {
				if sheet == nil || len(sheet.rows) != 1 {
					t.Fatalf("owner selector missing: %#v", sheet)
				}
				sheet.rows[0].pick()
			}
			if modalAction == nil || dangerDialog == nil || !strings.Contains(modalTitle, "xóa trò chuyện") || len(writes) != 0 {
				t.Fatalf("wrong confirmation %q, writes %v", modalTitle, writes)
			}
			if tc.community {
				if dangerDialog.silent != nil || !strings.Contains(modalTitle, "cộng đồng") {
					t.Fatal("community must leave silently")
				}
			} else {
				if dangerDialog.silent == nil || *dangerDialog.silent {
					t.Fatal("normal groups start with off switch")
				}
				*dangerDialog.silent = tc.silent
			}
			acceptDangerDialog()
			poll()
			expect := "leave=0"
			if tc.silent {
				expect = "leave=1"
			}
			if tc.owner {
				expect = "change," + expect
			}
			if tc.changeRejected {
				expect = "change"
			}
			if strings.Join(writes, ",") != expect {
				t.Fatalf("writes %v want %s", writes, expect)
			}
			fail := tc.rejected || tc.changeRejected
			if !fail && (sheet != nil || online.current == "950" || online.pins["950"] || online.drafts["950"] != "") {
				t.Fatal("deleted conversation still open, pinned or drafted")
			}
			if fail && (sheet == nil || sheet.status == "" || !online.pins["950"]) {
				t.Fatal("rejection lost pin or failed to report error")
			}
			if err = a.Flush(); err != nil {
				t.Fatal(err)
			}
			s.Close()
			if err = a.close(); err != nil {
				t.Fatal(err)
			}
			a, err = openArchive(dir, "100")
			if err != nil {
				t.Fatal(err)
			}
			s = inbox.NewPrivate()
			s.SetSink(a)
			s.Describe("950", "Nhóm", 3)
			list, err := a.page(t.Context(), "950", inbox.Message{})
			if err != nil || s.Left("950") == fail || (len(list) == 1) != fail {
				t.Fatalf("restored left=%t history=%d failure=%v, err=%v", s.Left("950"), len(list), fail, err)
			}
			if !fail {
				s.SetLeft("950", false)
				add("101", at)
				add("102", time.Now().Add(time.Second).UnixMilli())
				rows, _, _ := s.Snapshot(nil, nil)
				page, _, e := s.Page(0, -1, 20)
				if e != nil || rows[0].Left || rows[0].Removed || len(page) != 1 || page[0].ID != "102" {
					t.Fatalf("rejoin page=%+v err=%v", page, e)
				}
			}
		})
	}
}

func TestDestructiveDialogsCancelSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("SDL required")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	testSocialState(t)
	live = false
	initSDL(true)
	defer shutdown()
	s := leaveReviewStore(t, "950")
	online = &network{hidden: knownHiddenState(), current: "950"}
	installGroups(s, 1)
	for _, kind := range []string{"delete", "leave", "community"} {
		for _, cancel := range []string{"cancel", "escape", "close", "outside"} {
			if kind == "delete" {
				deleteConversationAction(0)
			} else {
				showGroupDeparture("950", &model.GroupInfo{}, personChoice{}, kind == "community", false)
			}
			if dangerDialog == nil || modalAction == nil || sheet != nil {
				t.Fatal("unexpected dialog stack")
			}
			fill(0, 0, W, H, theme.bg)
			drawOverlays()
			a, c, _, toggle, _ := dangerDialog.layout()
			if kind == "leave" {
				if dangerDialog.silent == nil || *dangerDialog.silent {
					t.Fatal("silent setting carried over from cancelled dialog")
				}
				overlayClick(toggle.x+toggle.w-10, toggle.y+25)
				if !*dangerDialog.silent {
					t.Fatal("silent switch did not toggle")
				}
				drawOverlays()
			}
			if folder := os.Getenv("ZALO_SYNC_PREVIEW_DIR"); folder != "" && cancel == "cancel" {
				snap(filepath.Join(folder, "confirm-"+kind+".png"))
			}
			switch cancel {
			case "cancel":
				overlayClick(c.x+10, c.y+10)
			case "close":
				overlayClick(a.x+a.w-26, a.y+26)
			case "escape":
				keyDown(27, false)
			case "outside":
				overlayClick(0, 0)
			}
			if dangerDialog != nil || modalTitle != "" || sheet != nil || modalAction != nil || s.Left("950") {
				t.Fatalf("cancel %s %s leaked modal or left group", kind, cancel)
			}
		}
	}
}
