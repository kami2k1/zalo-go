package desktop

import (
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestDeleteConversationThroughConfirmationAndTransport(t *testing.T) {
	for _, tc := range []struct {
		name, route                           string
		direct, encrypted, reject, newMessage bool
	}{
		{"direct", "/api/message/deleteconver", true, false, false, false},
		{"group", "/api/group/deleteconver", false, false, false, false},
		{"direct_e2ee", "/api/e2ee/pc/message/deleteconver", true, true, false, false},
		{"group_e2ee", "/api/e2ee/pc/group/deleteConv", false, true, false, false},
		{"rejected", "/api/message/deleteconver", true, false, true, false},
		{"new_arrival", "/api/group/deleteconver", false, false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testSocialState(t)
			a, err := openArchive(t.TempDir(), "55")
			if err != nil {
				t.Fatal(err)
			}
			defer a.close()
			s := inbox.NewPrivate()
			defer s.Close()
			s.SetSink(a)
			id := model.ID("23")
			if tc.direct {
				id = "u23"
				s.DescribeFriend("23", "Bạn", "")
			} else {
				s.Describe(id, "Nhóm", 3)
			}
			s.SetE2EE(id, tc.encrypted)
			add := func(msg model.ID, ts int64) {
				s.Add(event.GroupMessage{GroupID: id, Message: model.Message{MsgID: msg, CliMsgID: "830", UIDFrom: "23", MsgType: model.MsgTypeText, Content: "nội dung", TimestampMS: ts}})
			}
			add("585", 2000)
			var route, form string
			var calls int
			client := testStickerMockClient(t, "55", func(req *http.Request) (*http.Response, error) {
				calls++
				route, form = req.URL.Path, req.FormValue("params")
				if tc.newMessage {
					add("586", 2001)
				}
				res := testStickerOKResponse(req, "{}")
				if tc.reject {
					res.Body = io.NopCloser(strings.NewReader(`{"error_code":108,"error_message":"rejected"}`))
				}
				return res, nil
			})
			online = &network{ctx: t.Context(), c: client, archive: a, hidden: knownHiddenState(), wg: &sync.WaitGroup{}, pins: map[model.ID]bool{id: true}}
			live = true
			installGroups(s, 1)
			deleteConversationAction(0)
			if sheet != nil || modalAction == nil || calls != 0 || dangerDialog == nil || dangerDialog.label != "Xóa" {
				t.Fatal("deletion bypassed confirmation or did not start")
			}
			acceptDangerDialog()
			d := sheet
			online.wg.Wait()
			if !d.poll() || d.pending != nil || calls != 1 || route != tc.route {
				t.Fatalf("calls=%d route=%s, sheet=%q", calls, route, d.status)
			}
			payload := decryptTestParams(t, form)
			last, _ := payload["conver"].(map[string]any)
			if last["ownerId"] != "23" || last["globalMsgId"] != "585" || last["cliMsgId"] != "830" || payload["cliMsgId"] == "830" {
				t.Fatalf("invalid deletion boundary %+v", payload)
			}
			rows, _, _ := s.Snapshot(nil, nil)
			_, deleted := a.deletion(id)
			if tc.reject {
				if sheet != d || !strings.Contains(d.status, "vẫn được giữ") || deleted || rows[0].Removed || rows[0].LastID != "585" || !online.pins[id] {
					t.Fatalf("failed deletion lost data: status=%q, rows=%+v", d.status, rows)
				}
				return
			}
			if !deleted || sheet != nil || online.pins[id] {
				t.Fatalf("deletion not applied: %v %s", deleted, d.status)
			}
			if tc.newMessage {
				if rows[0].Removed || rows[0].LastID != "586" {
					t.Fatal("deleted a message arriving after confirmation")
				}
			} else if !rows[0].Removed || selected >= 0 {
				t.Fatalf("chat still open or in list %+v, selected=%d", rows, selected)
			}
			if tc.direct && !rows[0].Friend {
				t.Fatal("clearing history removed contact")
			}
		})
	}
}
