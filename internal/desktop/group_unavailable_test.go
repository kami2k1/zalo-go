package desktop

import (
	"fmt"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestUnavailableGroupPreviewNeverLeavesOrDeletes(t *testing.T) {
	for _, tc := range []struct {
		name           string
		code           int
		rejoin         bool
		networkFailure bool
	}{
		{"not_found", 161, false, false}, {"not_member", 164, false, false}, {"permission", 166, false, false}, {"new_join", 161, true, false}, {"server_error", 0, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testSocialState(t)
			resetThreadPolicies()
			t.Cleanup(resetThreadPolicies)
			s := leaveReviewStore(t, "11", "12")
			s.Describe("11", "Hai nhóm cùng tên", 2)
			s.Describe("12", "Hai nhóm cùng tên", 2)
			s.Pin("11", true)
			s.Pin("12", true)
			c, _, _ := newGroupAdminMockClient(t, "100", func(r recordedRequest) (int, string) {
				if r.Method != "GET" || r.Path != "/api/group/getgi/v2" || r.Params["grid"] != "11" {
					t.Errorf("unexpected command %s", r.Path)
				}
				if tc.networkFailure {
					return http.StatusBadGateway, "unavailable"
				}
				return 200, fmt.Sprintf(`{"error_code":%d,"error_message":"not available"}`, tc.code)
			})
			online = &network{c: c, ctx: t.Context(), wg: &sync.WaitGroup{}, current: "11", restore: "11", pins: map[model.ID]bool{"11": true, "12": true}, hidden: knownHiddenState()}
			live = true
			installGroups(s, 2)
			draft = "Bản nháp"
			beginGroupDeparture("g11")
			online.wg.Wait()
			if tc.rejoin {
				online.membership.accept("11", true, 123)
			}
			if sheet == nil || !sheet.poll() {
				t.Fatal("no response")
			}
			detach := (tc.code == 161 || tc.code == 164) && !tc.rejoin
			if s.Left("11") != detach || s.Left("12") || online.pins["11"] == detach || !online.pins["12"] || dangerDialog != nil || modalAction != nil {
				t.Fatal("wrong membership, pin or confirmation")
			}
			if detach {
				if sheet != nil || toast != groupCodeMessage(tc.code) || selected != -1 || online.restore != "" || online.current != "" || online.drafts["11"] != "Bản nháp" || len(groups.visible()) != 1 {
					t.Fatal("stale group not detached safely")
				}
			} else if selected != 0 || draft != "Bản nháp" || online.restore != "11" || online.current != "11" {
				t.Fatal("transient failure or stale reply changed the chat")
			}
			if !tc.rejoin && !detach && (sheet == nil || sheet.status == "") {
				t.Fatal("missing recoverable error")
			}
			page, _, err := s.Page(0, -1, 10)
			if err != nil || len(page) != 1 || page[0].Text != "Lịch sử được giữ" {
				t.Fatal("preview deleted stored messages")
			}
		})
	}
}

func TestUnavailableGroupStartupChecksMissingPreviewOnly(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		code                  int
		rejoin, changeAccount bool
	}{
		{"not_found", 161, false, false}, {"not_member", 164, false, false}, {"permission", 166, false, false}, {"rejoined", 161, true, false}, {"new_session", 161, false, true}, {"new_directory", 161, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testSocialState(t)
			dir := t.TempDir()
			a, e := openArchive(dir, "100")
			if e != nil {
				t.Fatal(e)
			}
			s := inbox.NewPrivate()
			defer s.Close()
			s.SetSink(a)
			s.Describe("11", "Cùng tên", 2)
			s.Describe("12", "Cùng tên", 2)
			if e = a.writeSetting(directoryKey, []storedThread{{ID: "11", Name: "Cùng tên", Last: "51"}, {ID: "12", Name: "Cùng tên", Last: "52"}, {ID: "13", Left: true, Last: "54"}, {ID: "u14", Last: "55"}, {ID: "15"}, {ID: "11", Last: "51"}}); e != nil {
				t.Fatal(e)
			}
			a.Put("11", inbox.Message{ID: "51", At: 1000, Text: "keep"})
			if e = a.Flush(); e != nil {
				t.Fatal(e)
			}
			requests := 0
			c, _, _ := newGroupAdminMockClient(t, "100", func(r recordedRequest) (int, string) {
				requests++
				if r.Path != "/api/group/getgi/v2" || r.Params["grid"] != "11" {
					t.Errorf("unexpected request %s", r.Path)
				}
				return 200, fmt.Sprintf(`{"error_code":%d}`, tc.code)
			})
			n := &network{c: c, archive: a, ctx: t.Context(), wg: &sync.WaitGroup{}, current: "12", bgSyncActions: make(chan func(), 4), hidden: knownHiddenState()}
			online = n
			live = true
			installGroups(s, 2)
			selected = 1
			n.verifyRestoredGroups(t.Context(), a, s, nil)
			if requests != 0 {
				t.Fatal("empty listing must not purge local history")
			}
			n.verifyRestoredGroups(t.Context(), a, s, map[string]model.GroupInfo{"12": {GroupID: "12"}})
			if requests != 1 || s.Left("11") {
				t.Fatal("wrong number of checks or updated off UI")
			}
			if tc.rejoin {
				n.membership.accept("11", true, time.Now().UnixMilli())
			}
			if tc.changeAccount {
				online = &network{}
			}
			if tc.name == "new_directory" {
				n.verifyRestoredGroups(t.Context(), a, s, map[string]model.GroupInfo{"11": {GroupID: "11"}, "12": {GroupID: "12"}})
			}
			for len(n.bgSyncActions) > 0 {
				(<-n.bgSyncActions)()
			}
			detach := (tc.code == 161 || tc.code == 164) && !tc.rejoin && !tc.changeAccount && tc.name != "new_directory"
			if s.Left("11") != detach || s.Left("12") || selected != 1 || toast != "" {
				t.Fatal("wrong row, toast or selection changed")
			}
			if e = a.close(); e != nil {
				t.Fatal(e)
			}
			b, e := openArchive(dir, "100")
			if e != nil {
				t.Fatal(e)
			}
			defer b.close()
			reopened := inbox.NewPrivate()
			defer reopened.Close()
			reopened.SetSink(b)
			if e = b.restoreDirectory(t.Context(), reopened); e != nil {
				t.Fatal(e)
			}
			page, e := b.page(t.Context(), "11", inbox.Message{})
			if e != nil || len(page) != 1 || reopened.Left("11") != detach || reopened.Left("12") {
				t.Fatal("persisted membership did not preserve history")
			}
			reopened.ConfirmJoined("11")
			if reopened.Left("11") {
				t.Fatal("a current directory membership must allow rejoin")
			}
		})
	}
}

func TestUnavailableGroupNameLookupDoesNotGateMembership(t *testing.T) {
	var checks atomic.Int32
	testSocialState(t)
	c := newSyncP2Client(t, "100", "999", func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/group/getlg/v4":
			return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"gridVerMap":{"g12":"21","g13":"11"}}}`), nil
		case "/api/group/getmg-v2":
			// Only one of the two current groups has display metadata.
			return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"gridInfoMap":{"12":{"name":"Current","creatorId":56}}}}`), nil
		case "/api/group/getgi/v2":
			checks.Add(1)
			return syncP2JSONResp(r, 200, `{"error_code":161}`), nil
		case "/api/group/leave":
			t.Error("preview verification attempted a departure")
		}
		return syncP2JSONResp(r, 200, `{"error_code":0,"data":{}}`), nil
	})
	initial := directoryState.Load()
	defer directoryState.Store(initial)
	a, err := openArchive(t.TempDir(), "100")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	if err = a.writeSetting(directoryKey, []storedThread{{ID: "11", Last: "21"}, {ID: "13", Last: "31"}}); err != nil {
		t.Fatal(err)
	}
	n := &network{c: c, archive: a, ctx: t.Context(), wg: &sync.WaitGroup{}, bgSyncActions: make(chan func(), 4), hidden: knownHiddenState()}
	online, live = n, true
	activeNetworks.Store(c, n)
	defer activeNetworks.Delete(c)
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("11", "Stale", 2)
	s.Describe("12", "Current", 2)
	installGroups(s, 2)
	s.SetSink(a)
	defer s.SetSink(nil)
	selected = 1
	loadGroups(n.ctx, n.c, s)
	n.wg.Wait()
	for len(n.bgSyncActions) > 0 {
		(<-n.bgSyncActions)()
	}
	if checks.Load() != 1 || !s.Left("11") || s.Left("12") || s.Left("13") || directoryState.Load() != partial {
		t.Fatalf("checks=%d stale_detached=%v current_detached=%v directory_state=%d", checks.Load(), s.Left("11"), s.Left("13"), directoryState.Load())
	}
}

func TestUnavailableGroupArrivesAfterDirectoryScan(t *testing.T) {
	testSocialState(t)
	a, err := openArchive(t.TempDir(), "100")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	s := inbox.NewPrivate()
	defer s.Close()
	s.SetSink(a)
	defer s.SetSink(nil)
	var count atomic.Int32
	c, _, _ := newGroupAdminMockClient(t, "100", func(r recordedRequest) (int, string) {
		if r.Method != "GET" || r.Path != "/api/group/getgi/v2" || r.Params["grid"] != "11" {
			t.Errorf("unexpected call %s", r.Path)
		}
		count.Add(1)
		return 200, `{"error_code":164}`
	})
	n := &network{c: c, archive: a, ctx: t.Context(), wg: &sync.WaitGroup{}, bgSyncActions: make(chan func(), 4), hidden: knownHiddenState()}
	online, live = n, true
	s.Describe("12", "Current", 2)
	installGroups(s, 1)
	n.verifyRestoredGroups(n.ctx, a, s, map[string]model.GroupInfo{"12": {GroupID: "12"}})
	if count.Load() != 0 {
		t.Fatal("checked a nonexistent preview")
	}
	// A transfer or F5 can restore a local preview after V4 has returned.
	s.RestorePreview("11", "Old", false, inbox.Message{ID: "71", At: 500, Text: "keep"})
	s.RestorePreview("12", "Current", false, inbox.Message{ID: "72", At: 501, Text: "keep"})
	groups.refresh()
	n.saveDirectory(time.Now())
	n.wg.Wait()
	if s.Left("11") {
		t.Fatal("worker touched live membership outside SDL")
	}
	for len(n.bgSyncActions) > 0 {
		(<-n.bgSyncActions)()
	}
	if count.Load() != 1 || !s.Left("11") || s.Left("12") || selected != 0 {
		t.Fatalf("late preview checks=%d detached=%v selection=%d", count.Load(), s.Left("11"), selected)
	}
	groups.refresh()
	n.saveDirectory(time.Now().Add(time.Minute))
	n.wg.Wait()
	if count.Load() != 1 {
		t.Fatal("rechecked an already detached preview")
	}
}

func TestUnavailableGroupConfirmationAndPanelRaces(t *testing.T) {
	for _, phase := range []string{"refresh", "leave", "dialog", "panel", "rejoin-panel"} {
		t.Run(phase, func(t *testing.T) {
			testSocialState(t)
			defer func() { dangerDialog = nil }()
			s := leaveReviewStore(t, "11")
			requests, writes := 0, 0
			c, _, _ := newGroupAdminMockClient(t, "100", func(r recordedRequest) (int, string) {
				if r.Path == "/api/group/leave" {
					writes++
					return 200, `{"error_code":161}`
				}
				if r.Path != "/api/group/getgi/v2" {
					t.Errorf("unexpected command %s", r.Path)
				}
				requests++
				if phase == "refresh" && requests == 2 {
					return 200, `{"error_code":161}`
				}
				return 200, `{"error_code":0,"data":{"groupId":"11","creatorId":"200","totalMember":2,"memberIds":["100","200"]}}`
			})
			online = &network{c: c, ctx: t.Context(), wg: &sync.WaitGroup{}, current: "11", hidden: knownHiddenState()}
			live = true
			installGroups(s, 1)
			if strings.HasSuffix(phase, "panel") {
				rightPanel.syncThreadIfChanged()
				pending := make(chan rpGeneralResult, 1)
				rightPanel.generalCh = pending
				pending <- rpGeneralResult{threadID: "11", availability: watchGroupAvailability("11"), missingCode: 161}
				if phase == "rejoin-panel" {
					online.membership.accept("11", true, 999)
				}
				rightPanelPoll()
			} else {
				beginGroupDeparture("11")
				online.wg.Wait()
				if phase == "dialog" {
					online.membership.accept("11", true, 999)
				}
				sheet.poll()
				if phase != "dialog" {
					if dangerDialog == nil {
						t.Fatal("missing confirmation")
					}
					acceptDangerDialog()
					online.wg.Wait()
					if sheet == nil {
						t.Fatal("missing action status")
					}
					sheet.poll()
				}
			}
			if (writes == 1) != (phase == "leave") || s.Left("11") != (phase != "dialog" && phase != "rejoin-panel") || dangerDialog != nil {
				t.Fatal("stale confirmation or membership change")
			}
			if p, _, err := s.Page(0, -1, 10); err != nil || len(p) != 1 {
				t.Fatal("membership rejection erased messages")
			}
		})
	}
}

func TestUnavailableGroupInfoClickSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	testSocialState(t)
	W, H = 980, 680
	initSDL(true)
	defer shutdown()
	s := leaveReviewStore(t, "11")
	c, _, _ := newGroupAdminMockClient(t, "100", func(r recordedRequest) (int, string) {
		if r.Path != "/api/group/getgi/v2" {
			t.Errorf("unexpected API %s", r.Path)
		}
		return 200, `{"error_code":161}`
	})
	live = true
	online = &network{c: c, ctx: t.Context(), wg: &sync.WaitGroup{}, current: "11", hidden: knownHiddenState()}
	installGroups(s, 1)
	selectLeaveFromPanel(t)
	online.wg.Wait()
	sheet.poll()
	scene()
	api.RenderPresent(renderer)
	if selected != -1 || !s.Left("11") || sheet != nil || toast != "Nhóm không tồn tại" {
		t.Fatal("stale group was not detached")
	}
}
