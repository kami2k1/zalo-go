package main

import (
	"net/http"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func leaveReviewStore(t *testing.T, ids ...model.ID) *inbox.Store {
	t.Helper()
	s := inbox.NewPrivate()
	t.Cleanup(func() { s.Close() })
	for i, id := range ids {
		s.Describe(id, "Nhóm "+id.String(), 3)
		s.Add(event.GroupMessage{GroupID: id, Message: model.Message{
			MsgID: model.ID("100" + id.String()), MsgType: model.MsgTypeText,
			Content: "Lịch sử được giữ", TimestampMS: int64(100 + i), UIDFrom: "55",
		}})
	}
	return s
}

func TestLeaveSelectedGroupSkipsHiddenReplacement(t *testing.T) {
	testSocialState(t)
	online = &network{hidden: knownHiddenState(), pins: map[model.ID]bool{"11": true}, current: "11"}
	online.hidden.snapshot.Threads["22"] = true
	s := leaveReviewStore(t, "11", "22", "33")
	s.Pin("22", true) // Hidden row is first in raw store order.
	installGroups(s, 3)
	draft = "Nháp nhóm vừa rời"
	markLeft("g11")
	if selected < 0 || groups.rows[selected].ID != "33" {
		t.Fatalf("replacement must be accessible, got selected=%d current=%s", selected, online.current)
	}
	if sheet != nil || modalAction != nil {
		t.Fatal("leaving a group must not open another conversation's hidden-PIN dialog")
	}
	if !s.Left("11") || online.pins["11"] {
		t.Fatal("departure state and pin were not reconciled for prefixed group ID")
	}
	if online.drafts["11"] != "Nháp nhóm vừa rời" {
		t.Fatal("switching away from departed group lost its draft")
	}
	page, _, err := s.Page(0, -1, 20)
	if err != nil || len(page) != 1 || page[0].Text != "Lịch sử được giữ" {
		t.Fatalf("leave erased history: page=%+v err=%v", page, err)
	}
}

func TestLeaveLastAccessibleGroupClearsPaneAndKeepsHistory(t *testing.T) {
	testSocialState(t)
	online = &network{hidden: knownHiddenState(), current: "11"}
	online.hidden.snapshot.Threads["22"] = true
	s := leaveReviewStore(t, "11", "22")
	installGroups(s, 2)
	draft = "Nháp còn lại"
	replyTo = &inbox.Message{ID: "10011", Text: "Lịch sử được giữ"}
	infoOpen = true
	groups.board = []inbox.Message{{ID: "77"}}
	groups.history = []inbox.Message{{ID: "88"}}
	markLeft("11")
	if selected != -1 || online.current != "" || !online.due.IsZero() {
		t.Fatalf("expected empty pane and no scheduled fetch: selected=%d current=%q due=%v", selected, online.current, online.due)
	}
	if len(groups.page) != 0 || len(groups.history) != 0 || len(groups.board) != 0 || replyTo != nil || draft != "" || infoOpen {
		t.Fatal("departed thread left stale pane, quote, draft or details in the empty view")
	}
	if online.drafts["11"] != "Nháp còn lại" || !s.Left("11") {
		t.Fatal("emptying pane lost draft or departure state")
	}
	page, _, err := s.Page(0, -1, 20)
	if err != nil || len(page) != 1 || page[0].Text != "Lịch sử được giữ" {
		t.Fatalf("leave erased history: page=%+v err=%v", page, err)
	}
}

func TestLeaveOtherGroupDoesNotChangeCurrentConversation(t *testing.T) {
	testSocialState(t)
	online = &network{hidden: knownHiddenState(), current: "11"}
	s := leaveReviewStore(t, "11", "22")
	installGroups(s, 2)
	draft = "Đang viết"
	markLeft("22")
	if selected != 0 || draft != "Đang viết" || online.current != "11" || !s.Left("22") {
		t.Fatal("leaving a background group changed the foreground conversation")
	}
}

func TestLeaveEventUsesSameSafeSelectionAndIgnoresDuplicate(t *testing.T) {
	testSocialState(t)
	n := &network{hidden: knownHiddenState(), current: "11", activity: activityState{events: make(chan activityEvent, 4)}}
	online = n
	n.hidden.snapshot.Threads["22"] = true
	s := leaveReviewStore(t, "11", "22")
	installGroups(s, 2)
	draft = "Nháp khi rời từ thiết bị khác"
	n.activity.events <- activityEvent{id: "11", kind: leftGroup}
	if !n.activityTick(time.Now()) || !s.Left("11") || selected != -1 || n.current != "" {
		t.Fatal("remote departure did not safely detach selected thread")
	}
	seq := n.sequence
	n.activity.events <- activityEvent{id: "11", kind: leftGroup}
	if !n.activityTick(time.Now()) || n.sequence != seq || !n.due.IsZero() || selected != -1 {
		t.Fatal("duplicate departure reloaded or selected another conversation")
	}
	if sheet != nil || modalAction != nil || n.drafts["11"] != "Nháp khi rời từ thiết bị khác" {
		t.Fatal("remote departure opened a hidden conversation or lost its draft")
	}
	page, _, err := s.Page(0, -1, 20)
	if err != nil || len(page) != 1 {
		t.Fatalf("remote departure erased history: page=%+v err=%v", page, err)
	}
}

func TestMyDocumentsRecallMatchesPCMenu(t *testing.T) {
	testSocialState(t)
	client := newSyncP2Client(t, "100", "999", func(req *http.Request) (*http.Response, error) {
		t.Fatalf("recall eligibility must not make network requests: %s", req.URL.Path)
		return nil, nil
	})
	online = &network{c: client, hidden: knownHiddenState()}
	now := time.Now().UnixMilli()
	m := inbox.Message{ID: "100001", ClientID: "200001", Self: true, Plain: true, Text: "Mẫu", At: now}
	// PC pretty.js:7625/7641 excludes sendToMeId from recall eligibility;
	// 8486-8498 and 27283-27285 apply it to individual and multi-selection menus.
	for _, id := range []model.ID{"999", "u999"} {
		if canRecallMessage(m, inbox.Row{ID: id, Direct: true}, now) {
			t.Fatalf("My Documents must offer delete, not recall: thread=%s", id)
		}
	}
	if !canDeleteForMe(m) || !canRecallMessage(m, inbox.Row{ID: "u300", Direct: true}, now) {
		t.Fatal("Cloud restriction removed delete or normal-chat recall")
	}
}
