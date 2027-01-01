package desktop

import (
	"encoding/json"
	"testing"

	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestHistoryControlDeleteIsNotContent(t *testing.T) {
	raw := json.RawMessage(`{"groupMsgs":[
 {"msgId":"11","uidFrom":"100","idTo":"51","cliMsgId":"601","msgType":"webchat","ts":100,"content":"keep"},
 {"msgId":"12","uidFrom":"100","idTo":"51","cliMsgId":"602","msgType":"chat.delete","ts":200,"content":[{"type":1,"globalDelMsgId":"77","clientDelMsgId":"602","uidFrom":"100","uidTo":"51"}]},
 {"msgId":"13","uidFrom":"100","idTo":"51","msgType":"chat.delete.everyone","ts":300,"content":"placeholder"}
 ]}`)
	batch, err := cloudDecode(raw, "51", "100")
	if err != nil {
		t.Fatal(err)
	}
	if len(batch.messages) != 2 || batch.messages[0].ID != "11" || batch.messages[1].ID != "13" || len(batch.recalls) > 0 {
		t.Errorf("cloud mixed instructions and displayable messages: count=%d", len(batch.messages))
	}
	old, ok := decodeHistory(raw, "100", "51")
	if !ok || len(old) != 2 || old[0].ID != "11" || old[1].ID != "13" {
		t.Errorf("legacy history includes instruction: %d", len(old))
	}
	only, err := cloudDecode([]byte(`{"groupMsgs":[{"msgId":"14","uidFrom":"100","idTo":"51","ts":400,"msgType":"chat.delete","content":[]}],"hasMore":true,"lastMsgId":"9"}`), "51", "100")
	if err != nil || len(only.messages) != 0 || !only.more || only.next.mid != "9" || only.exhausted {
		t.Error("control-only page swallowed cursor or created a message")
	}
}

func TestHistoryControlPreviewsAndReplayDoNotAdvanceOnEnvelope(t *testing.T) {
	for _, kind := range []model.MsgType{inbox.MsgTypeDelete, model.MsgTypeUndo} {
		t.Run(string(kind), func(t *testing.T) {
			s := inbox.NewPrivate()
			defer s.Close()
			m := event.GroupMessage{GroupID: "51", Message: model.Message{IDTo: "51", UIDFrom: "87", IsGroup: true, MsgID: "77", CliMsgID: "700", MsgType: kind, TimestampMS: 190, RawContent: json.RawMessage(`[]`)}}
			s.Add(m)
			s.Backfill(m)
			if s.Replay(m, "1") {
				t.Error("replayed control as message")
			}
			rows, _, _ := s.Snapshot(nil, nil)
			if len(rows) != 0 || s.Stats().Unread != 0 {
				t.Errorf("wire control created sidebar state: rows=%d unread=%d", len(rows), s.Stats().Unread)
			}
		})
	}
	s := inbox.NewPrivate()
	defer s.Close()
	raw := json.RawMessage(`{"groupMsgs":[{"msgId":"78","idTo":"51","uidFrom":"87","msgType":"chat.delete","ts":200,"content":[]}],"msgs":[{"msgId":"88","uidFrom":"0","idTo":"999","msgType":"chat.delete","ts":200,"content":[]}]}`)
	got := applyPreviewsAfter(raw, "100", "999", s, map[string]string{})
	rows, _, _ := s.Snapshot(nil, nil)
	if !got.valid || got.received != 0 || got.added != 0 || len(got.groups) != 0 || len(rows) != 0 || s.Stats().Unread != 0 {
		t.Error("control was counted as preview, new message or latest group")
	}
}
