package desktop

import (
	"fmt"
	"strings"
	"sync"
	"testing"
)

func TestLeaveOwnerPagedSuccessorAndRevalidation(t *testing.T) {
	for _, mode := range []string{"success", "missing", "repeat", "owner_changed", "version_changed", "member_left", "retry_exhausted", "post_failed"} {
		t.Run(mode, func(t *testing.T) {
			testSocialState(t)
			defer func() { dangerDialog = nil; modalAction = nil; modalTitle = ""; modalText = "" }()
			s := leaveReviewStore(t, "950")
			const first = `{"error_code":0,"data":{"groupId":"950","creatorId":"100","version":"9","memberIds":["100","200"],"hasMoreMember":1,"currentMems":[{"id":"200","dName":"A"}]}}`
			const last = `{"error_code":0,"data":{"groupId":"950","creatorId":"100","version":"9","hasMoreMember":0,"memberIds":["200","300","400"],"currentMems":[{"id":"200","dName":"A"},{"id":"400","dName":"Bot","type":8}],"admins":[{"id":"300","dName":"Z"}]}}`
			const retry = `{"error_code":112}`
			var reads, second, posts, leaves int
			c, _, _ := newGroupAdminMockClient(t, "100", func(r recordedRequest) (int, string) {
				switch r.Path {
				case "/api/group/getgi/v2":
					reads++
					if r.Method != "GET" || r.Params["grid"] != "950" || fmt.Sprint(r.Params["mcount"]) != "100" {
						t.Errorf("incorrect lookup: %v", r.Params)
					}
					switch fmt.Sprint(r.Params["mpage"]) {
					case "1":
						if reads == 1 || mode == "retry_exhausted" {
							return 200, retry
						}
						return 200, first
					case "2":
						second++
						if second < 3 {
							return 200, retry
						}
						if second > 3 {
							switch mode {
							case "missing":
								return 200, `{"error_code":0,"data":{}}`
							case "repeat":
								return 200, first
							case "owner_changed":
								return 200, strings.Replace(last, `"creatorId":"100"`, `"creatorId":"200"`, 1)
							case "version_changed":
								return 200, strings.Replace(last, `"version":"9"`, `"version":"10"`, 1)
							case "member_left":
								return 200, strings.ReplaceAll(last, `"300"`, `"301"`)
							}
						}
						return 200, last
					}
					t.Errorf("unexpected page %v", r.Params["mpage"])
				case "/api/social/friend/getminiprofiles":
					return 200, `{"error_code":0,"data":{"profiles":{}}}`
				case "/api/group/change-owner":
					posts++
					if r.Params["newAdminId"] != "300" {
						t.Error("wrong owner")
					}
					if mode == "post_failed" {
						return 200, retry
					}
				case "/api/group/leave":
					leaves++
				default:
					t.Errorf("unexpected route %s", r.Path)
				}
				return 200, `{"error_code":0,"data":{}}`
			})
			online = &network{ctx: t.Context(), c: c, wg: &sync.WaitGroup{}, hidden: knownHiddenState(), current: "950"}
			live = true
			installGroups(s, 1)
			beginGroupDeparture("950")
			online.wg.Wait()
			if sheet == nil || !sheet.poll() || sheet == nil || posts != 0 || leaves != 0 {
				t.Fatal("missing chooser or premature write")
			}
			if mode == "retry_exhausted" {
				if reads != 3 || sheet.status == "" || dangerDialog != nil || s.Left("950") {
					t.Fatalf("failed lookup left reads=%d status=%q", reads, sheet.status)
				}
				return
			}
			if reads != 5 || second != 3 || len(sheet.rows) != 2 || sheet.rows[0].title != "Z" || sheet.rows[1].title != "A" {
				t.Fatalf("reads=%d second=%d candidates=%d status=%q", reads, second, len(sheet.rows), sheet.status)
			}
			sheet.rows[0].pick()
			if dangerDialog == nil || modalAction == nil || posts != 0 || leaves != 0 {
				t.Fatal("missing confirmation or premature write")
			}
			acceptDangerDialog()
			online.wg.Wait()
			if sheet == nil || !sheet.poll() {
				t.Fatal("no final result")
			}
			if mode == "success" {
				if reads != 7 || posts != 1 || leaves != 1 || sheet != nil || !s.Left("950") {
					t.Fatalf("incomplete departure: reads=%d transfers=%d leaves=%d", reads, posts, leaves)
				}
				return
			}
			want := 0
			if mode == "post_failed" {
				want = 1
			}
			if reads != 7 || posts != want || leaves != 0 || s.Left("950") || sheet == nil || sheet.status == "" {
				t.Fatalf("unsafe departure: reads=%d transfers=%d leaves=%d", reads, posts, leaves)
			}
		})
	}
}
