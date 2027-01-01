package desktop

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestQAPinJumpMatchesGlobalMessageIDAndKeepsBoardState(t *testing.T) {
	saveMenusTestState(t)
	groups = &groupView{
		rows:    []inbox.Row{{ID: "42", Name: "Nhóm ghim"}},
		page:    []inbox.Message{{ID: "501", GlobalID: "9001", Text: "Tin gốc"}},
		history: []inbox.Message{{ID: "401", GlobalID: "8001", Text: "Tin cũ"}},
		board:   []inbox.Message{{ID: "9001", TopicID: "topic-1", Pinned: true, Text: "Tin gốc"}},
	}
	people = []thread{{name: "Nhóm ghim"}}
	selected = 0
	live = true
	online = &network{hidden: knownHiddenState()}

	jumpBoardMessage(0, "42", "9001", "Tin gốc")
	if groups.highlightID != "501" || groups.pageOffset != 0 {
		t.Fatalf("global message ID did not resolve to server ID: highlight=%q offset=%d", groups.highlightID, groups.pageOffset)
	}
	if len(groups.board) != 1 || groups.board[0].TopicID != "topic-1" {
		t.Fatalf("jump changed the pin snapshot: %+v", groups.board)
	}

	// The same lookup must work when the target is in the already loaded older page.
	groups.page = []inbox.Message{{ID: "999", GlobalID: "9999", Text: "Tin mới"}}
	groups.history = []inbox.Message{{ID: "401", GlobalID: "8001", Text: "Tin cũ"}, {ID: "402", GlobalID: "9001", Text: "Tin gốc cũ"}}
	groups.detached = false
	jumpBoardMessage(0, "42", "9001", "Tin gốc cũ")
	if !groups.detached || groups.highlightID != "402" || groups.page[groups.pageOffset].ID != "402" {
		t.Fatalf("loaded history pin did not jump: detached=%v highlight=%q offset=%d page=%+v", groups.detached, groups.highlightID, groups.pageOffset, groups.page)
	}

	// An expired history row must not be resurrected by a pin click.
	groups.page = []inbox.Message{{ID: "999", GlobalID: "9999", Text: "Tin mới"}}
	groups.history = []inbox.Message{{ID: "402", GlobalID: "9001", Text: "Tin hết hạn", Expires: time.Now().Add(-time.Second).UnixMilli()}}
	groups.detached = false
	groups.highlightID = ""
	jumpBoardMessage(0, "42", "9001", "Tin hết hạn")
	if groups.detached || groups.highlightID != "" {
		t.Fatalf("expired pin was opened from history: detached=%v highlight=%q", groups.detached, groups.highlightID)
	}
}

func TestQAFetchPinnedGlobalMessageIDFromCloud(t *testing.T) {
	client, _ := newBoardTestClient(t, "777", func(method, path string, params map[string]any) (int, string) {
		if path != "/api/cm/rgetv2" {
			t.Fatalf("unexpected request %s", path)
		}
		return 200, `{"error_code":0,"data":{"groupId":"42","groupMsgs":[{"msgId":"501","globalMsgId":"9001","idTo":"g42","uidFrom":"888","ts":2000,"msgType":"webchat","content":"Tin gốc"}]}}`
	})
	page, idx, recalled, err := fetchMissingMessagePage(context.Background(), client, "42", "9001")
	if err != nil || recalled || idx != 0 || len(page) != 1 || page[idx].ID != "501" || page[idx].GlobalID != "9001" {
		t.Fatalf("cloud pin lookup failed: err=%v recalled=%v idx=%d page=%+v", err, recalled, idx, page)
	}
}

func TestQAPinJumpDropsStaleAsyncResultAfterChatSwitch(t *testing.T) {
	saveMenusTestState(t)
	started := make(chan struct{})
	release := make(chan struct{})
	client, _ := newBoardTestClient(t, "777", func(method, path string, params map[string]any) (int, string) {
		if path != "/api/cm/rgetv2" {
			t.Fatalf("unexpected request %s", path)
		}
		close(started)
		<-release
		return 200, `{"error_code":0,"data":{"groupId":"42","groupMsgs":[{"msgId":"501","globalMsgId":"9001","idTo":"g42","uidFrom":"888","ts":2000,"msgType":"webchat","content":"Tin gốc"}]}}`
	})
	var wg sync.WaitGroup
	online = &network{ctx: context.Background(), c: client, wg: &wg, hidden: knownHiddenState(), sequence: 7}
	live = true
	groups = &groupView{
		rows: []inbox.Row{{ID: "42", Name: "Nhóm cũ"}, {ID: "43", Name: "Nhóm mới"}},
		page: []inbox.Message{{ID: "999", Text: "Tin đang xem"}},
	}
	people = []thread{{name: "Nhóm cũ"}, {name: "Nhóm mới"}}
	selected = 0

	jumpBoardMessage(0, "42", "9001", "Tin gốc")
	d := sheet
	if d == nil {
		t.Fatal("missing async jump sheet")
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("cloud request did not start")
	}
	selected = 1
	online.sequence++
	close(release)
	wg.Wait()
	for d.pending != nil {
		if !d.poll() {
			time.Sleep(time.Millisecond)
		}
	}
	if selected != 1 || len(groups.page) != 1 || groups.page[0].ID != "999" {
		t.Fatalf("stale pin callback changed the newly selected chat: selected=%d page=%+v", selected, groups.page)
	}
}

func TestQAPinJumpRejectsLockedConversation(t *testing.T) {
	saveMenusTestState(t)
	groups = &groupView{rows: []inbox.Row{{ID: "42", Name: "Nhóm khóa"}}, page: []inbox.Message{{ID: "501", Text: "Tin"}}}
	people = []thread{{name: "Nhóm khóa"}}
	selected = 0
	online = &network{hidden: knownHiddenState()}
	online.hidden.snapshot.Threads[model.ID("42")] = true
	jumpBoardMessage(0, "42", "501", "Tin")
	if groups.highlightID != "" {
		t.Fatalf("locked conversation was opened: highlight=%q", groups.highlightID)
	}
}
