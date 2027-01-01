package desktop

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestStartupScopedClearUnreadPreservesMainConversation(t *testing.T) {
	for _, direct := range []bool{false, true} {
		for _, scope := range []int{1, 2, 3} {
			t.Run(fmt.Sprintf("direct_%v_scope_%d", direct, scope), func(t *testing.T) {
				s := inbox.NewPrivate()
				defer s.Close()
				id, rawID, isGroup := model.ID("51"), "51", 1
				if direct {
					id, rawID, isGroup = "u61", "61", 0
				}
				for i := 0; i < 2; i++ {
					s.Add(event.GroupMessage{GroupID: id, Message: model.Message{MsgID: model.ID(fmt.Sprint(500 + i)), UIDFrom: "11", IDTo: model.ID(rawID), TimestampMS: int64(1000 + i), MsgType: model.MsgTypeText, Content: "unread main conversation"}})
				}
				if s.Stats().Unread != 2 {
					t.Fatal("fixture must start with two unread main-conversation messages")
				}
				// PC processLastMessages handles type 2 / sct 1,2,3 in
				// scoped subchat seen handlers instead of its main watermark.
				clear := map[string]any{"idTo": rawID, "isGroup": isGroup, "lastMsgId": "999", "type": 2, "sct": scope}
				if scope == 3 {
					delete(clear, "lastMsgId")
					clear["ts"] = 9000
				}
				payload, _ := json.Marshal(map[string]any{"clearUnreads": []any{clear}})
				applyPreviewsWithCloud(payload, "100", "9999", s)
				if s.Stats().Unread != 2 {
					t.Fatalf("scoped seen update erased main unread count: got %d", s.Stats().Unread)
				}
				// A scoped watermark must not suppress subsequent main messages
				// whose IDs happen to precede its unrelated lastMsgId.
				s.Add(event.GroupMessage{GroupID: id, Message: model.Message{MsgID: "502", UIDFrom: "11", IDTo: model.ID(rawID), TimestampMS: 2000, MsgType: model.MsgTypeText, Content: "new main message"}})
				if s.Stats().Unread != 3 {
					t.Fatalf("scoped seen watermark suppressed later main message: got %d", s.Stats().Unread)
				}
			})
		}
	}
}

func TestStartupOrdinaryClearUnreadStillApplies(t *testing.T) {
	for _, metadata := range []string{``, `,"type":1,"sct":1`, `,"type":2,"sct":0`} {
		t.Run(metadata, func(t *testing.T) {
			s := inbox.NewPrivate()
			defer s.Close()
			s.Add(event.GroupMessage{GroupID: "51", Message: model.Message{MsgID: "500", UIDFrom: "11", IDTo: "51", TimestampMS: 1000, MsgType: model.MsgTypeText, Content: "unread main message"}})
			applyPreviewsWithCloud([]byte(`{"clearUnreads":[{"idTo":"51","isGroup":1,"lastMsgId":"500"`+metadata+`}]}`), "100", "9999", s)
			if s.Stats().Unread != 0 {
				t.Fatalf("ordinary main-conversation clear was ignored: unread=%d", s.Stats().Unread)
			}
		})
	}
}
