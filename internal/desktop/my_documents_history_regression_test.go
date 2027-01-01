package desktop

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"testing"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestMyDocumentsSyncPersistsDirectCheckpoint(t *testing.T) {
	a, err := openArchive(t.TempDir(), "my-docs-checkpoint")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var calls int
	first := true
	fetch := func(_ context.Context, id model.ID, cur cloudCursor) (cloudBatch, error) {
		calls++
		if id != "u999" {
			t.Fatalf("direct sync changed thread id: %q", id)
		}
		if first {
			first = false
			if cur.mid != "start" {
				t.Fatalf("first cursor = %+v", cur)
			}
			return cloudBatch{
				messages: []inbox.Message{{ID: "doc-1", GlobalID: "1001", At: 100, Text: "first"}},
				next:     cloudCursor{mid: "older-1", old: true},
				more:     true,
			}, nil
		}
		if cur != (cloudCursor{mid: "older-1", old: true}) {
			t.Fatalf("resume cursor = %+v", cur)
		}
		return cloudBatch{messages: []inbox.Message{{ID: "doc-2", GlobalID: "1000", At: 90, Text: "second"}}}, nil
	}

	got, n, err := syncCloud(ctx, a, "u999", cloudCursor{mid: "start"}, fetch, func(page, _ int) {
		if page == 1 {
			cancel()
		}
	})
	if err == nil || calls != 1 || n != 1 || got.mid != "older-1" {
		t.Fatalf("cancelled direct sync = cursor=%+v n=%d calls=%d err=%v", got, n, calls, err)
	}

	resumed, err := a.resumeDirectCloud(t.Context(), "u999")
	if err != nil || resumed != (cloudCursor{mid: "older-1", old: true}) {
		t.Fatalf("saved My Documents cursor = %+v, %v", resumed, err)
	}
	if group, err := a.resumeCloud(t.Context(), "999"); err != nil || group.mid != "0" {
		t.Fatal("direct checkpoint overwrote a group with the same numeric ID")
	}

	if _, n, err = syncCloud(t.Context(), a, "u999", resumed, fetch, func(int, int) {}); err != nil || n != 1 {
		t.Fatalf("resume direct sync = n=%d err=%v", n, err)
	}
	if cleared, err := a.resumeDirectCloud(t.Context(), "u999"); err != nil || cleared.mid != "0" {
		t.Fatalf("completed My Documents sync left cursor %+v, %v", cleared, err)
	}
}

func TestOlderCloudFetchContinuesPastFilteredPages(t *testing.T) {
	oldGroups, oldOnline, oldLocal, oldLive := groups, online, local, live
	defer func() { groups, online, local, live = oldGroups, oldOnline, oldLocal, oldLive }()
	groups, local, live = nil, nil, true

	var calls int
	client := newSyncP2Client(t, "100", "999", func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != "/api/cm/getrecentv2" {
			t.Fatalf("unexpected route %s", req.URL.Path)
		}
		calls++
		if calls <= 3 {
			return syncP2JSONResp(req, 200, fmt.Sprintf(`{"error_code":0,"data":{"groupId":"51","groupMsgs":[{"msgId":"filtered-%d","globalMsgId":"filtered-%d","ts":%d,"uidFrom":"20","idTo":"g51","msgType":"webchat","content":"cipher","isE2EE":true}],"lastMsgId":"cursor-%d","isOld":0,"hasMore":true}}`, calls, calls, 100-calls, calls)), nil
		}
		return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"groupId":"51","groupMsgs":[{"msgId":"visible-1","globalMsgId":"visible-1","ts":50,"uidFrom":"20","idTo":"g51","msgType":"webchat","content":"visible older"}],"lastMsgId":"0","isOld":0,"hasMore":false}}`), nil
	})

	var wg sync.WaitGroup
	n := &network{
		ctx:      t.Context(),
		c:        client,
		wg:       &wg,
		ready:    make(chan syncResult, 1),
		current:  "51",
		before:   inbox.Message{ID: "anchor", GlobalID: "anchor", At: 200},
		sequence: 1,
	}
	n.fetch()
	wg.Wait()
	select {
	case result := <-n.ready:
		if !result.historyOK || len(result.history) != 1 || result.history[0].ID != "visible-1" {
			t.Fatalf("older result after filtered pages = %+v", result)
		}
	case <-t.Context().Done():
		t.Fatal("test context cancelled before older result")
	}
	if calls != 4 {
		t.Fatalf("expected retry through three filtered pages, got %d calls", calls)
	}
}
