package desktop

import (
	"net/http"
	"testing"

	"zalo-go/internal/inbox"
)

func TestDeleteForMeMenuAfterLeavingGroup(t *testing.T) {
	testSocialState(t)
	s := inbox.NewPrivate()
	defer s.Close()
	s.Add(deletionEvent("23", "201", "301", 100))
	s.SetLeft("23", true)
	calls := 0
	c := testStickerMockClient(t, "55", func(r *http.Request) (*http.Response, error) {
		calls++
		payload := decryptTestParams(t, r.FormValue("params"))
		if r.URL.Path != "/api/group/deletemsg" || payload["onlyMe"] != float64(1) || payload["grid"] != "23" {
			t.Fatalf("wrong deletion route or scope: %s %+v", r.URL.Path, payload)
		}
		return testStickerOKResponse(r, "{}"), nil
	})
	online = &network{c: c, ctx: t.Context(), hidden: knownHiddenState(), requests: make(chan operation, 2)}
	live = true
	installGroups(s, 1)
	selected = 0
	p, _, _ := s.Page(0, -1, 10)
	groups.page = p
	for _, action := range []string{"send", "undo", "multiUndo", "react", "threadPin"} {
		if online.submit(operation{action: action, id: "23", m: p[0]}) {
			t.Fatalf("left group allowed %s", action)
		}
	}
	messageMenu(p[0], 500, 400)
	for _, it := range menuItems {
		if it.label == "Xóa chỉ ở phía tôi" {
			it.action()
			break
		}
	}
	if modalAction == nil || len(online.requests) != 0 || calls != 0 {
		t.Fatal("missing confirm")
	}
	modalAction()
	select {
	case op := <-online.requests:
		if op.action != "delete" || op.m.ID != "201" || op.id != "23" {
			t.Fatalf("wrong operation %+v", op)
		}
		_, err := perform(t.Context(), c, &op)
		if err != nil || calls != 1 {
			t.Fatalf("calls=%d err=%v", calls, err)
		}
		online.handleFinished(result{op: op}, true, groups.rows[0])
		if p, _, err := s.Page(0, -1, 10); err != nil || len(p) != 0 || !s.Left("23") {
			t.Fatalf("private deletion changed membership or kept message: %+v err=%v", p, err)
		}
	default:
		t.Fatalf("private deletion blocked after leaving group: %q", toast)
	}
}
