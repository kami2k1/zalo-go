package desktop

import (
	"testing"

	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestStartupPreviewAppliesPageGroupAndDirectMessagesWithoutOpening(t *testing.T) {
	s := inbox.NewPrivate()
	defer s.Close()
	s.SetSendToMeID("999")
	s.Backfill(event.GroupMessage{GroupID: "51", Message: model.Message{MsgID: "100", UIDFrom: "11", IDTo: "51", MsgType: model.MsgTypeText, Content: "cached group preview", TimestampMS: 1000}})
	raw := []byte(`{
 "groupMsgs":[{"msgId":"501","uidFrom":"11","idTo":"51","ts":2000,"msgType":"webchat","content":"group latest"}],
 "msgs":[{"msgId":"601","uidFrom":"61","idTo":"100","ts":3000,"msgType":"webchat","content":"direct latest"}],
 "pageMsgs":[
  {"msgId":"701","uidFrom":"71","idTo":"100","ts":4000,"msgType":"webchat","content":"page latest"},
  {"msgId":"9991","uidFrom":"0","idTo":"0","ts":5000,"msgType":"webchat","content":"documents latest"}
 ]}`)
	applyPreviewsWithCloud(raw, "100", "999", s)
	rows, _, _ := s.Snapshot(nil, nil)
	want := map[model.ID]string{"51": "group latest", "u61": "direct latest", "u71": "page latest", "u999": "documents latest"}
	for _, r := range rows {
		text, ok := want[r.ID]
		if !ok {
			t.Fatalf("unexpected preview thread %q", r.ID)
		}
		if r.Preview != text {
			t.Fatalf("thread %s preview=%q want %q", r.ID, r.Preview, text)
		}
		if r.ID == "u71" && !r.IsOA {
			t.Fatal("page message lost OA identity")
		}
		if r.ID == "u999" && r.IsOA {
			t.Fatal("My Documents was misclassified as OA")
		}
		if r.Unread != 0 {
			t.Fatal("startup backfill invented unread count")
		}
		delete(want, r.ID)
	}
	if len(want) != 0 {
		t.Fatalf("startup silently omitted preview sources: %v", want)
	}
}

func TestStartupPagePreviewPreservesRecallAndSkipsExpiredContent(t *testing.T) {
	s := inbox.NewPrivate()
	defer s.Close()
	raw := []byte(`{"pageMsgs":[
 {"msgId":"90071992547409935001","uidFrom":"71","idTo":"100","ts":1000,"msgType":"webchat","content":"recalled secret"},
 {"msgId":"90071992547409935002","uidFrom":"71","idTo":"100","ts":2000,"msgType":"chat.undo","content":{"globalMsgId":"90071992547409935001"}}
 ]}`)
	applyPreviewsWithCloud(raw, "100", "999", s)
	rows, _, _ := s.Snapshot(nil, nil)
	if len(rows) != 1 || rows[0].ID != "u71" {
		t.Fatalf("page recall routed incorrectly: %+v", rows)
	}
	page, _, err := s.Page(0, -1, 20)
	if err != nil || len(page) != 1 || !page[0].Recalled || page[0].Text == "recalled secret" {
		t.Fatalf("page recall not applied: %+v err=%v", page, err)
	}
	// Use the same page origin with a bounded short-lived content fixture.
	encoded := []byte(`{"pageMsgs":[{"msgId":"90071992547409935003","uidFrom":"71","idTo":"100","ts":1,"ttl":1,"msgType":"webchat","content":"expired secret"}]}`)
	applyPreviewsWithCloud(encoded, "100", "999", s)
	page, _, err = s.Page(0, -1, 20)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range page {
		if m.Text == "expired secret" {
			t.Fatal("expired page message remained visible")
		}
	}
}
