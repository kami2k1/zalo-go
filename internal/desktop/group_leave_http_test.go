package desktop

import (
	"fmt"
	"testing"

	"github.com/kami2k1/zalo-api/model"
)

func TestGroupDepartureUnconfirmedHTTPReplyKeepsConversation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		reply  string
		owner  bool
	}{
		{"denied leave", 403, `{"message":"denied"}`, false},
		{"unknown leave", 200, `{}`, false},
		{"timeout leave", 408, `{"error_message":"timeout"}`, false},
		{"nested denial", 200, `{"error_code":0,"data":{"error_code":167}}`, false},
		{"missing owner decision", 200, `{"data":{"message":"busy"}}`, true},
		{"gateway failed during transfer", 503, `{}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var transfers, leaves int
			n, s, poll := runGroupDepartureDialog(t, func(req recordedRequest) (int, string) {
				switch req.Path {
				case "/api/group/getgi/v2":
					creator := "200"
					if tc.owner {
						creator = "100"
					}
					return 200, fmt.Sprintf(`{"error_code":0,"data":{"groupId":"11","creatorId":"%s","memberIds":["100","200"],"currentMems":[{"id":"200","dName":"Lan"}],"setting":{}}}`, creator)
				case "/api/group/change-owner":
					transfers++
					return tc.status, tc.reply
				case "/api/group/leave":
					leaves++
					return tc.status, tc.reply
				default:
					t.Errorf("unexpected request: %s", req.Path)
					return 500, ""
				}
			})
			n.drafts = map[model.ID]string{"11": "unsent"}
			if tc.owner {
				applyGroupPolicy("11", threadPolicy{KnownGroup: true, CreatorID: "100", Role: roleLeader})
				sheet.rows[0].pick()
			}
			acceptDangerDialog()
			poll()
			if transfers+leaves != 1 || (transfers == 1) != tc.owner {
				t.Fatalf("ambiguous reply caused an extra write: transfers=%d leaves=%d", transfers, leaves)
			}
			if sheet == nil || sheet.status == "" || s.Left("11") || !n.pins["11"] || n.current != "11" || n.drafts["11"] != "unsent" {
				t.Fatalf("unconfirmed reply changed local state: left=%t current=%s draft=%q pinned=%t", s.Left("11"), n.current, n.drafts["11"], n.pins["11"])
			}
			if items, _, e := s.Page(0, -1, 5); e != nil || len(items) != 1 {
				t.Fatal("an unconfirmed leave erased history")
			}
			if tc.owner && policyForThread("11").CreatorID != "100" {
				t.Fatal("unknown transfer response changed ownership")
			}
		})
	}
}
