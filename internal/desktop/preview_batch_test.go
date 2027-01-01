package desktop

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestPreloadCoalescesGroupHeadsButRetainsAllUnread(t *testing.T) {
	s := inbox.NewPrivate()
	defer s.Close()
	var heads []string
	cursors := map[string]string{}
	for i := 1; i <= 300; i++ {
		id := strconv.Itoa(1000 + i)
		cursors[id+"_1"] = "499"
		heads = append(heads, fmt.Sprintf(`{"idTo":"%s","uidFrom":"10","ts":%d,"msgId":"501","globalMsgId":"501","msgType":"webchat","content":"offline"}`, id, 100000+i))
	}
	s.SetReplayCursors(map[model.ID]string{"1001": "501"})
	raw := json.RawMessage(`{"groupMsgs":[` + strings.Join(heads, ",") + `]}`)
	calls := 0
	s.SetWake(func() { calls++ })
	start := time.Now()
	r := applyPreviewsAfter(raw, "100", "", s, cursors)
	took := time.Since(start)
	if r.received != 300 || r.added != 300 || len(r.groups) != 300 || s.Stats().Unread != 299 {
		t.Fatalf("heads=%d added=%d groups=%d unread=%d", r.received, r.added, len(r.groups), s.Stats().Unread)
	}
	if calls < 1 || calls > 2+int(took/(100*time.Millisecond)) {
		t.Errorf("preload woke the UI %d times in %s for one response", calls, took)
	}
	initial := calls
	if duplicate := applyPreviewsAfter(raw, "100", "", s, cursors); duplicate.added != 0 || calls != initial || s.Stats().Unread != 299 {
		t.Fatal("duplicate preview woke UI or shifted the unread boundary")
	}
	s.Add(unreadFixture("1001", 502))
	if calls != initial+1 || s.Stats().Unread != 300 {
		t.Fatal("coalescing offline heads also delayed the first live message")
	}
}
