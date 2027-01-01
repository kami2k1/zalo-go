package desktop

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func runGroupDepartureDialog(t *testing.T, handler func(recordedRequest) (int, string)) (*network, *inbox.Store, func()) {
	t.Helper()
	testSocialState(t)
	resetThreadPolicies()
	t.Cleanup(func() { dangerDialog = nil; resetThreadPolicies() })
	s := leaveReviewStore(t, "11")
	client, _, _ := newGroupAdminMockClient(t, "100", func(req recordedRequest) (int, string) {
		if req.Path == "/api/social/friend/getminiprofiles" {
			return 200, `{"error_code":0,"data":{"profiles":{"200":{"userId":"200","displayName":"Lan"}}}}`
		}
		return handler(req)
	})
	n := &network{c: client, ctx: t.Context(), wg: &sync.WaitGroup{}, hidden: knownHiddenState(), current: "11", pins: map[model.ID]bool{"11": true}}
	online, live = n, true
	installGroups(s, 1)
	poll := func() {
		t.Helper()
		n.wg.Wait()
		if sheet == nil || !sheet.poll() {
			t.Fatal("no pending response to apply")
		}
	}
	beginGroupDeparture("11")
	poll()
	return n, s, poll
}

func TestGroupDepartureCommunityChecksExactSuccessorBeforeConfirmation(t *testing.T) {
	for _, mode := range []string{"allowed", "other eligible", "no eligible", "uncertain", "changed group", "candidate gone"} {
		t.Run(mode, func(t *testing.T) {
			var ops []string
			n, s, poll := runGroupDepartureDialog(t, func(req recordedRequest) (int, string) {
				switch req.Path {
				case "/api/group/getgi/v2":
					ops = append(ops, "info")
					return 200, `{"error_code":0,"data":{"groupId":"11","creatorId":"100","type":2,"version":2,"memberIds":["100","200"],"currentMems":[{"id":"200","dName":"Lan"}],"totalMember":2,"setting":{}}}`
				case "/api/group/quota/members-comm":
					ops = append(ops, "quota")
					if req.Method != "GET" || len(req.Params) != 3 || req.Params["uid"] != "200" || req.Params["grId"] != "11" || req.Params["language"] == nil {
						t.Errorf("wrong candidate quota request: %v", req.Params)
					}
					switch mode {
					case "uncertain":
						return 200, `{"error_code":0,"data":{}}`
					case "no eligible":
						return 200, `{"error_code":0,"data":{"canUpgr":false,"othersCanUpgr":false,"content":{"error_message_localize":"Không còn thành viên đủ điều kiện"}}}`
					case "other eligible":
						return 200, `{"error_code":0,"data":{"canUpgr":false,"othersCanUpgr":true,"content":{"error_message_localize":"%1$s không đủ điều kiện","info":[{"uid":"200"}]}}}`
					}
					return 200, `{"error_code":0,"data":{"canUpgr":true,"othersCanUpgr":true}}`
				case "/api/group/change-owner":
					ops = append(ops, "change")
					if mode == "candidate gone" {
						return 200, `{"error_code":164}`
					}
					if req.Params["newAdminId"] != "200" {
						t.Errorf("wrong successor: %v", req.Params)
					}
				case "/api/group/leave":
					ops = append(ops, "leave")
					if fmt.Sprint(req.Params["silent"]) != "1" {
						t.Error("community leave did not use silent flag")
					}
				default:
					t.Errorf("unexpected request: %s", req.Path)
				}
				return 200, `{"error_code":0,"data":{}}`
			})
			if sheet == nil || len(sheet.rows) != 1 || sheet.rows[0].title != "Lan" {
				t.Fatal("missing candidate")
			}
			sheet.rows[0].pick()
			if dangerDialog != nil {
				t.Fatal("destructive confirmation shown before checking this member")
			}
			n.wg.Wait()
			if mode == "changed group" {
				n.membership.accept("11", true, 101)
			}
			poll()
			if !slices.Equal(ops, []string{"info", "quota"}) || s.Left("11") {
				t.Fatalf("unexpected preflight: %v", ops)
			}
			if mode != "allowed" && mode != "candidate gone" {
				if dangerDialog != nil || modalAction != nil {
					t.Fatal("a quota rejection or stale lookup allowed confirmation")
				}
				if mode == "changed group" {
					return
				}
				if sheet == nil || sheet.status == "" {
					t.Fatal("quota denial missing")
				}
				if mode == "other eligible" && !strings.Contains(sheet.status, "Lan không đủ điều kiện") {
					t.Fatalf("unexpanded explanation: %q", sheet.status)
				}
				if mode == "no eligible" && !strings.Contains(sheet.status, "Không còn thành viên đủ điều kiện") {
					t.Fatalf("lost denial reason: %q", sheet.status)
				}
				return
			}
			if dangerDialog == nil || modalAction == nil {
				t.Fatal("owner confirmation not offered")
			}
			acceptDangerDialog()
			poll()
			if mode == "candidate gone" {
				if s.Left("11") || !slices.Equal(ops, []string{"info", "quota", "info", "change"}) || sheet == nil || !strings.Contains(sheet.status, "Lan") {
					t.Fatalf("removal of successor was treated as a leave: %v", ops)
				}
				return
			}
			if !s.Left("11") || !slices.Equal(ops, []string{"info", "quota", "info", "change", "leave"}) || n.current != "" || sheet != nil {
				t.Fatalf("post-condition failed: %v left=%t current=%q", ops, s.Left("11"), n.current)
			}
		})
	}
}

func TestGroupDepartureRejectsOldConfirmationBeforeEachWrite(t *testing.T) {
	for _, phase := range []string{"ordinary", "owner", "after transfer", "left during validation"} {
		t.Run(phase, func(t *testing.T) {
			var n *network
			var s *inbox.Store
			var reads, transfers, leaves int
			change := func() {
				if phase == "left during validation" {
					n.membership.accept("11", false, 101)
					s.SetLeft("11", true)
				} else {
					n.membership.accept("11", true, 101)
					s.SetLeft("11", false)
				}
			}
			var poll func()
			n, s, poll = runGroupDepartureDialog(t, func(req recordedRequest) (int, string) {
				switch req.Path {
				case "/api/group/getgi/v2":
					reads++
					if reads == 2 && phase != "after transfer" {
						change()
					}
					creator := "100"
					if phase == "ordinary" || phase == "left during validation" {
						creator = "200"
					}
					return 200, fmt.Sprintf(`{"error_code":0,"data":{"groupId":"11","creatorId":"%s","version":2,"memberIds":["100","200"],"currentMems":[{"id":"200","dName":"Lan"}],"totalMember":2,"setting":{}}}`, creator)
				case "/api/group/change-owner":
					transfers++
					if phase == "after transfer" {
						change()
					}
				case "/api/group/leave":
					leaves++
				default:
					t.Errorf("unexpected request %s", req.Path)
				}
				return 200, `{"error_code":0,"data":{}}`
			})
			if sheet != nil && len(sheet.rows) > 0 {
				sheet.rows[0].pick()
			}
			if dangerDialog == nil {
				t.Fatal("missing confirmation")
			}
			acceptDangerDialog()
			poll()
			want := 0
			if phase == "after transfer" {
				want = 1
			}
			if reads != 2 || transfers != want || leaves != 0 || s.Left("11") != (phase == "left during validation") {
				t.Fatalf("stale membership caused a write: reads=%d transfers=%d leaves=%d", reads, transfers, leaves)
			}
			if sheet != nil || dangerDialog != nil {
				t.Fatal("a stale confirmation remained over the new membership")
			}
			if items, _, e := s.Page(0, -1, 5); e != nil || len(items) != 1 {
				t.Fatal("stale response erased history")
			}
		})
	}
}

func TestGroupDepartureSoftDenialAndOwnerState(t *testing.T) {
	for _, owner := range []bool{false, true} {
		t.Run(fmt.Sprint("owner=", owner), func(t *testing.T) {
			var writes []string
			n, s, poll := runGroupDepartureDialog(t, func(req recordedRequest) (int, string) {
				switch req.Path {
				case "/api/group/getgi/v2":
					creator := "200"
					if owner {
						creator = "100"
					}
					return 200, fmt.Sprintf(`{"error_code":0,"data":{"groupId":"11","creatorId":"%s","memberIds":["100","200"],"currentMems":[{"id":"200","dName":"Lan"}],"setting":{}}}`, creator)
				case "/api/group/change-owner":
					writes = append(writes, "change")
					return 200, `{"error_code":0,"data":{}}`
				case "/api/group/leave":
					writes = append(writes, "leave")
					return 200, `{"error_code":167,"data":{"content":{"error_message_localize":"Vui lòng thử lại sau 5 phút"}}}`
				default:
					t.Errorf("unexpected request: %s", req.Path)
				}
				return 500, ""
			})
			if owner {
				applyGroupPolicy("11", threadPolicy{KnownGroup: true, CreatorID: "100", Role: roleLeader})
				sheet.rows[0].pick()
			}
			acceptDangerDialog()
			poll()
			if sheet == nil || !strings.Contains(sheet.status, "Vui lòng thử lại sau 5 phút") || s.Left("11") || !n.pins["11"] || n.current != "11" {
				t.Fatalf("soft rejection lost explanation or detached: %v", writes)
			}
			if owner {
				p := policyForThread("11")
				if !slices.Equal(writes, []string{"change", "leave"}) || p.CreatorID != "200" || p.Role == roleLeader || !strings.Contains(sheet.status, "Đã chuyển quyền") {
					t.Fatalf("successful transfer not applied to current owner: %v role=%d creator=%q", writes, p.Role, p.CreatorID)
				}
			}
			if !owner && !slices.Equal(writes, []string{"leave"}) {
				t.Fatalf("ordinary member writes %v", writes)
			}
			if items, _, e := s.Page(0, -1, 5); e != nil || len(items) != 1 {
				t.Fatal("a rejected leave erased history")
			}
		})
	}
}

func TestGroupDeparturePhoneEventClosesOnlyMatchingDialog(t *testing.T) {
	for _, mode := range []string{"member", "owner picker", "owner confirmation"} {
		t.Run(mode, func(t *testing.T) {
			var writes int
			n, s, _ := runGroupDepartureDialog(t, func(req recordedRequest) (int, string) {
				if req.Path != "/api/group/getgi/v2" {
					writes++
					return 200, `{"error_code":0,"data":{}}`
				}
				creator := "200"
				if mode != "member" {
					creator = "100"
				}
				return 200, fmt.Sprintf(`{"error_code":0,"data":{"groupId":"11","creatorId":"%s","memberIds":["100","200"],"currentMems":[{"id":"200","dName":"Lan"}]}}`, creator)
			})
			if mode == "owner confirmation" {
				sheet.rows[0].pick()
			}
			beforeModal, beforeSheet := dangerDialog, sheet
			if beforeModal == nil && beforeSheet == nil {
				t.Fatal("no departure UI")
			}
			n.restore = "11"
			n.directory.next = time.Now().Add(time.Hour)
			n.activity.events = make(chan activityEvent, 4)
			apply := func(id model.ID, kind byte, at int64) {
				n.activity.events <- activityEvent{id: id, kind: kind, membershipMS: at}
				n.activityTick(time.Now())
				groups.refresh()
			}
			apply("12", leftGroup, 100)
			if dangerDialog != beforeModal || sheet != beforeSheet {
				t.Fatal("unrelated group closed the current confirmation")
			}
			apply("11", leftGroup, 101)
			if sheet != nil || dangerDialog != nil || modalAction != nil || !s.Left("11") || n.restore != "" || !n.directory.next.IsZero() || !n.saver.dirty {
				t.Fatal("phone departure left a stale dialog or restore target")
			}
			// A delayed preview/page and a directory lookup can still finish.
			s.RestorePreview("11", "Old", false, inbox.Message{ID: "400", At: 100, Text: "delayed"})
			s.ConfirmJoined("11")
			groups.refresh()
			if !s.Left("11") || len(groups.visible()) != 0 || writes != 0 {
				t.Fatal("late data revived a departed group or issued a second leave")
			}
			apply("11", rejoined, 202)
			apply("11", leftGroup, 101)
			if s.Left("11") || len(groups.visible()) != 1 {
				t.Fatal("an old leave obscured a later rejoin")
			}
			if page, _, err := s.Page(0, -1, 10); err != nil || len(page) != 1 {
				t.Fatal("generic remote event erased local history")
			}
		})
	}
}

func TestGroupDepartureLastGroupAbsentAfterRestart(t *testing.T) {
	for _, code := range []int{164, 166, 0} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			testSocialState(t)
			old := directoryState.Load()
			defer directoryState.Store(old)
			var checks atomic.Int32
			c := newSyncP2Client(t, "100", "999", func(r *http.Request) (*http.Response, error) {
				switch r.URL.Path {
				case "/api/group/getlg/v4":
					return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"gridVerMap":{}}}`), nil
				case "/api/group/getgi/v2":
					checks.Add(1)
					return syncP2JSONResp(r, 200, fmt.Sprintf(`{"error_code":%d,"data":{"groupId":"11","creatorId":"200","memberIds":["100","200"]}}`, code)), nil
				case "/api/group/leave", "/api/group/deleteconv", "/api/group/disperse":
					t.Errorf("write on startup: %s", r.URL.Path)
				}
				return syncP2JSONResp(r, 200, `{"error_code":0,"data":{}}`), nil
			})
			a, err := openArchive(t.TempDir(), "100")
			if err != nil {
				t.Fatal(err)
			}
			defer a.close()
			if err = a.writeSetting(directoryKey, []storedThread{{ID: "11", Name: "Old", Last: "21"}}); err != nil {
				t.Fatal(err)
			}
			a.Put("11", inbox.Message{ID: "21", At: 101, Text: "kept"})
			if err = a.Flush(); err != nil {
				t.Fatal(err)
			}
			n := &network{c: c, archive: a, ctx: t.Context(), wg: &sync.WaitGroup{}, bgSyncActions: make(chan func(), 4), hidden: knownHiddenState(), current: "11"}
			online, live = n, true
			activeNetworks.Store(c, n)
			defer activeNetworks.Delete(c)
			s := inbox.NewPrivate()
			defer s.Close()
			s.SetSink(a)
			s.RestorePreview("11", "Old", false, inbox.Message{ID: "21", At: 101, Text: "kept"})
			installGroups(s, 1)
			loadGroups(n.ctx, n.c, s)
			n.wg.Wait()
			for len(n.bgSyncActions) > 0 {
				(<-n.bgSyncActions)()
			}
			groups.refresh()
			if checks.Load() != 1 || s.Left("11") != (code == 164) || (len(groups.visible()) == 0) != (code == 164) {
				t.Fatalf("checks=%d left=%t visible=%v", checks.Load(), s.Left("11"), groups.visible())
			}
			if page, e := a.page(t.Context(), "11", inbox.Message{}); e != nil || len(page) != 1 || page[0].ID != "21" {
				t.Fatal("startup lookup deleted history")
			}
		})
	}
}
