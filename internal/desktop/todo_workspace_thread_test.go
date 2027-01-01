package desktop

import (
	"errors"
	"testing"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestTodoReplyUsesOriginalThreadAndWaitsForReceipt(t *testing.T) {
	forwardFixture(t)
	online.c = newMockPollTodoClient(t, "777", func(method, path string, params map[string]any) (string, error) {
		return "", errors.New("unexpected network request")
	})
	task := parseTask(boardObject([]byte(`{"id":"401","creator":"102","extra":{"toUid":"777","isGroup":false,"msgId":"501","ownerMsgUId":"102"}}`)))
	if slot := resolveTaskThreadSlot(task); slot != 1 {
		t.Fatalf("assignee must open creator's direct chat, got slot %d", slot)
	}
	selected = 1
	root := inbox.Message{ID: "501", GlobalID: "9007199254740993", ThreadID: "u102", ClientID: "703", UID: "102", Plain: true, Text: "task origin"}
	reply := inbox.FromModel(model.Message{MsgID: "502", UIDFrom: "102", MsgType: model.MsgTypeText, Content: "reply", Quote: &model.QuoteData{GlobalMsgID: "9007199254740993"}}, "u102", false)
	other := reply
	other.ID, other.ThreadID = "503", "u105"
	groups.page = []inbox.Message{other, root, reply, reply}
	p := todoPreviewState{open: true, id: task.id, task: task, commentText: "draft"}
	p.loadThread()
	if !p.canComment() || len(p.thread.comments) != 1 || p.thread.comments[0].ID != "502" {
		t.Fatalf("bad origin or comment filtering: %+v", p.thread)
	}
	selected = 0
	p.submitComment()
	if len(online.requests) != 1 {
		t.Fatal("missing real send operation")
	}
	op := <-online.requests
	if op.action != "send" || op.id != "u102" || !op.direct || op.m.ID != "501" || op.m.QuoteRef().MsgID != "9007199254740993" || op.text != "draft" || op.forwardDone == nil {
		t.Fatalf("incorrect quote operation: %+v", op)
	}
	p.submitComment()
	if len(online.requests) != 0 || p.commentText != "draft" || len(loadTodoComments(task.id)) != 0 {
		t.Fatal("duplicated or acknowledged before receipt")
	}
	selected = 1
	op.forwardDone <- errors.New("declined")
	if !p.pollThread() || p.commentText != "draft" || p.errMsg == "" {
		t.Fatal("failed send lost draft or did not report failure")
	}
	p.submitComment()
	if len(online.requests) != 1 {
		t.Fatal("retry missing")
	}
	op = <-online.requests
	op.forwardDone <- nil
	if !p.pollThread() || p.commentText != "" || p.errMsg != "" {
		t.Fatal("successful receipt did not clear input")
	}
	p.commentText = "keep"
	groups.rows[1].Blocked = true
	p.submitComment()
	if len(online.requests) != 0 || p.commentText != "keep" {
		t.Fatal("blocked direct chat accepted a comment")
	}
	groups.rows[1].Blocked = false
	groups.page = nil
	p.loadThread()
	p.submitComment()
	if len(online.requests) != 0 || p.commentText != "keep" || p.errMsg == "" {
		t.Fatal("missing origin degraded to unquoted text")
	}
}

func TestTodoThreadRoutingAndLeftGroup(t *testing.T) {
	forwardFixture(t)
	online.c = newMockPollTodoClient(t, "777", func(method, path string, params map[string]any) (string, error) {
		return "", errors.New("unexpected network request")
	})
	for _, tc := range []struct {
		creator model.ID
		extra   string
		want    model.ID
	}{
		{"777", `{"toUid":"102","isGroup":false}`, "u102"},
		{"102", `{"toUid":"777","isGroup":false}`, "u102"},
		{"102", `{"toUid":"100","isGroup":true}`, "100"},
		{"102", `{"toUid":"106","isGroup":false}`, ""},
		{"102", `{"toUid":"777"}`, ""},
	} {
		task := remoteTask{creator: tc.creator, extra: boardObject([]byte(tc.extra))}
		if got := taskThreadID(task, "777"); got != tc.want {
			t.Fatalf("creator=%s extra=%s: got %q want %q", tc.creator, tc.extra, got, tc.want)
		}
	}
	task := remoteTask{id: "401", creator: "102", extra: boardObject([]byte(`{"toUid":"100","isGroup":true,"msgId":"501"}`))}
	groups.page = []inbox.Message{{ID: "501", ThreadID: "100", UID: "102", Plain: true, Text: "origin"}}
	p := todoPreviewState{open: true, id: task.id, task: task, commentText: "draft"}
	p.loadThread()
	groups.rows[0].Left = true
	p.submitComment()
	if len(online.requests) != 0 || p.commentText != "draft" {
		t.Fatal("sent to a group after leaving")
	}
}

func TestPollAnonymousVotedDoesNotNeedVoterIDs(t *testing.T) {
	voted, notVoted := true, false
	p := model.Poll{IsAnonymous: true, Joined: true, Options: []model.PollOption{
		{OptionID: 1, Voted: &voted, Votes: 5},
		{OptionID: 2, Voted: &notVoted, Votes: 3, Voters: []model.ID{"777"}},
	}}
	if !pollOptionSelected(p.Options[0], "777") || pollOptionSelected(p.Options[1], "777") {
		t.Fatal("voted must take precedence over incomplete voter lists")
	}
	after, err := applyLocalPollVote(p, "777", map[int64]bool{2: true}, pollNowMS())
	if err != nil || after.Options[0].Votes != 4 || after.Options[1].Votes != 4 || *after.Options[0].Voted || !*after.Options[1].Voted {
		t.Fatalf("anonymous vote update: %+v, %v", after, err)
	}
}
