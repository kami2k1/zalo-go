package desktop

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func pinRetrySession(t *testing.T, rt func(*http.Request) (*http.Response, error)) *network {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	s := inbox.NewPrivate()
	n := &network{c: newUnreadTestClient(t, rt), ctx: ctx, pinStore: s, wg: new(sync.WaitGroup), bgSyncActions: make(chan func(), 32)}
	t.Cleanup(func() {
		cancel()
		n.wg.Wait()
		s.Close()
	})
	return n
}

func TestConversationPinConflictRefreshesSnapshot(t *testing.T) {
	for _, action := range []string{"threadPin", "threadUnpin"} {
		t.Run(action, func(t *testing.T) {
			var gets atomic.Int32
			n := pinRetrySession(t, func(r *http.Request) (*http.Response, error) {
				if r.Method != http.MethodGet || r.URL.Path != "/api/pinconvers/list" {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
				}
				gets.Add(1)
				return mockJSONResponse(r, `{"error_code":0,"data":{"conversations":["u7"],"otherTabConvs":["g9"]}}`), nil
			})
			n.pinStore.Pin("4", true)
			n.handleFinished(result{op: operation{action: action, id: "4"}, err: &zalo.APIError{ErrorCode: 160}}, false, inbox.Row{})
			n.wg.Wait()
			if got := n.pinStore.PinnedIDs(); gets.Load() != 1 || !slices.Equal(got, []model.ID{"u7", "9"}) {
				t.Fatalf("after conflict: list calls=%d, pins=%v, want one GET and [u7 9]", gets.Load(), got)
			}
		})
	}
}

func TestConversationPinTimeoutRetainsCacheAndRetries(t *testing.T) {
	var calls atomic.Int32
	n := pinRetrySession(t, func(r *http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			return mockJSONResponse(r, `{"error_code":112,"error_message":"timeout"}`), nil
		}
		return mockJSONResponse(r, `{"error_code":0,"data":{"conversations":["g9","u7"]}}`), nil
	})
	n.pinStore.Pin("u1", true)
	start := time.Now()
	n.loadPinned(n.ctx)
	if got := n.pinStore.PinnedIDs(); !slices.Equal(got, []model.ID{"u1"}) {
		t.Fatalf("first error cleared local pins: %v", got)
	}
	due := n.pinListDeadline()
	if due.Sub(start) < 5*time.Second || due.After(time.Now().Add(5*time.Second)) {
		t.Fatalf("timeout retry deadline in %v", due.Sub(start))
	}
	n.queuePinList(false, due.Add(-time.Millisecond))
	n.wg.Wait()
	if calls.Load() != 1 {
		t.Fatal("retried too early")
	}
	n.queuePinList(false, due)
	n.wg.Wait()
	if got := n.pinStore.PinnedIDs(); calls.Load() != 2 || !slices.Equal(got, []model.ID{"9", "u7"}) {
		t.Fatalf("after timeout: list calls=%d, pins=%v", calls.Load(), got)
	}
	if n.pinListDeadline().Before(start.Add(24 * time.Hour)) {
		t.Fatal("success failed to reset daily refresh")
	}
}

func TestConversationPinBoundedRetryAndOffline(t *testing.T) {
	for _, tc := range []struct {
		code  int
		delay time.Duration
	}{
		{112, 5 * time.Second}, {-69, 0}, {212, 0}, {777, time.Hour},
	} {
		t.Run(fmt.Sprintf("code%d", tc.code), func(t *testing.T) {
			var calls atomic.Int32
			n := pinRetrySession(t, func(r *http.Request) (*http.Response, error) {
				calls.Add(1)
				return mockJSONResponse(r, fmt.Sprintf(`{"error_code":%d,"error_message":"list failed"}`, tc.code)), nil
			})
			n.pinStore.Pin("42", true)
			for attempt := 1; attempt <= 6; attempt++ {
				start := time.Now()
				if attempt == 1 {
					n.refreshConversationPins()
				} else {
					n.queuePinList(false, n.pinListDeadline())
				}
				n.wg.Wait()
				if !slices.Equal(n.pinStore.PinnedIDs(), []model.ID{"42"}) || calls.Load() != int32(attempt) {
					t.Fatalf("attempt=%d, calls=%d, pins=%v", attempt, calls.Load(), n.pinStore.PinnedIDs())
				}
				due := n.pinListDeadline()
				if tc.delay == 0 || attempt == 6 {
					if !due.IsZero() {
						t.Fatalf("unexpected automatic retry %v", due)
					}
					return
				}
				delay := tc.delay
				if tc.code == 112 {
					delay *= time.Duration(attempt)
				}
				if due.Before(start.Add(delay)) || due.After(time.Now().Add(delay)) {
					t.Fatalf("attempt %d: retry due in %v want %v", attempt, due.Sub(start), delay)
				}
			}
		})
	}
	if pinRetryDelay(context.DeadlineExceeded, 2) != 10*time.Second || pinRetryDelay(context.Canceled, 1) != 0 {
		t.Fatal("deadline and cancellation must be distinguished")
	}
}

func TestConversationPinInvalidationWhileLoading(t *testing.T) {
	var calls atomic.Int32
	started, release, refreshed, finish := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
	n := pinRetrySession(t, func(r *http.Request) (*http.Response, error) {
		switch calls.Add(1) {
		case 1:
			close(started)
			select {
			case <-release:
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
			return mockJSONResponse(r, `{"error_code":0,"data":{"conversations":["u2"]}}`), nil
		case 2:
			close(refreshed)
			select {
			case <-finish:
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
			return mockJSONResponse(r, `{"error_code":0,"data":{"conversations":["g7"]}}`), nil
		default:
			t.Errorf("received duplicate refresh")
			return nil, context.Canceled
		}
	})
	n.pinStore.Pin("42", true)
	n.refreshConversationPins()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("first GET not started")
	}
	for range 15 {
		n.refreshConversationPins()
	}
	close(release)
	select {
	case <-refreshed:
	case <-time.After(time.Second):
		t.Fatal("no coalesced GET")
	}
	if got := n.pinStore.PinnedIDs(); !slices.Equal(got, []model.ID{"42"}) {
		t.Fatalf("obsolete snapshot appeared while waiting: %v", got)
	}
	n.pinStore.Pin("44", true)
	close(finish)
	n.wg.Wait()
	if got := n.pinStore.PinnedIDs(); !slices.Equal(got, []model.ID{"44", "7"}) || calls.Load() != 2 {
		t.Fatalf("lost new edit, calls=%d ids=%v", calls.Load(), got)
	}
}

func TestConversationPinClosedSessionDropsLateList(t *testing.T) {
	var calls atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	n := pinRetrySession(t, func(r *http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			close(started)
		}
		select {
		case <-release:
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
		return mockJSONResponse(r, `{"error_code":0,"data":{"conversations":["u2"]}}`), nil
	})
	n.pinStore.Pin("42", true)
	n.refreshConversationPins()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("first GET not started")
	}
	n.refreshConversationPins()
	n.close()
	close(release)
	n.wg.Wait()
	n.refreshConversationPins()
	n.wg.Wait()
	if got := n.pinStore.PinnedIDs(); calls.Load() != 1 || !slices.Equal(got, []model.ID{"42"}) || !n.pinListDeadline().IsZero() || len(n.bgSyncActions) != 0 {
		t.Fatalf("closed session changed: %v, calls=%d", got, calls.Load())
	}
}

func TestConversationPinActionChecksServerAfterStaleList(t *testing.T) {
	var calls atomic.Int32
	n := pinRetrySession(t, func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodGet {
			t.Errorf("unexpected HTTP mutation %s", r.Method)
		}
		if calls.Add(1) == 1 {
			return mockJSONResponse(r, `{"error_code":112}`), nil
		}
		return mockJSONResponse(r, `{"error_code":0,"data":{"conversations":["u7"]}}`), nil
	})
	op := operation{action: "threadPin", id: "u7"}
	if send, err := n.prepareConversationPin(n.ctx, op); send || err == nil {
		t.Fatal("stale list allowed an unverified action")
	}
	if send, err := n.prepareConversationPin(n.ctx, op); send || err != nil || calls.Load() != 2 {
		t.Fatalf("existing pin was not deduplicated: send=%v err=%v calls=%d", send, err, calls.Load())
	}
	op.action = "threadUnpin"
	if send, err := n.prepareConversationPin(n.ctx, op); !send || err != nil || calls.Load() != 2 {
		t.Fatalf("fresh pin not reused: send=%v err=%v calls=%d", send, err, calls.Load())
	}
}

func TestConversationPinReconnectAndConflictThroughWorker(t *testing.T) {
	testSocialState(t)
	s := inbox.NewPrivate()
	t.Cleanup(func() { _ = s.Close() })
	installGroups(s, 4)
	selected = -1
	ctx, cancel := context.WithCancel(t.Context())
	var gets, posts atomic.Int32
	c := newSyncP2Client(t, "100", "999", func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/api/pinconvers/list":
			if req.Method != http.MethodGet {
				t.Errorf("list via %s", req.Method)
			}
			switch gets.Add(1) {
			case 1:
				return syncP2JSONResp(req, 200, `{"error_code":112}`), nil
			case 2:
				return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"conversations":["u7"]}}`), nil
			default:
				return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"conversations":["g9"]}}`), nil
			}
		case "/api/pinconvers/updatev2":
			if req.Method != http.MethodPost {
				t.Errorf("edit via %s", req.Method)
			}
			posts.Add(1)
			return syncP2JSONResp(req, 200, `{"error_code":160}`), nil
		}
		return syncP2JSONResp(req, 200, `{"error_code":0,"data":{}}`), nil
	})
	var wg sync.WaitGroup
	n := startNetwork(ctx, c, &wg)
	online = n
	t.Cleanup(func() { cancel(); n.close(); wg.Wait() })
	n.loadPinned(ctx)
	n.reconnectSync.Store(true)
	waitUntil(t, 3*time.Second, func() bool { n.tick(); return slices.Equal(s.PinnedIDs(), []model.ID{"u7"}) }, "pins after reconnect")
	n.requests <- operation{action: "threadUnpin", id: "u7", direct: true}
	waitUntil(t, 3*time.Second, func() bool { n.tick(); return slices.Equal(s.PinnedIDs(), []model.ID{"9"}) }, "reconciliation after pin conflict")
	if posts.Load() != 1 || gets.Load() != 3 || selected != -1 {
		t.Fatalf("list=%d, update=%d, selected=%d", gets.Load(), posts.Load(), selected)
	}
}

func TestConversationPinsRefreshAfterDirectoryImport(t *testing.T) {
	testSocialState(t)
	a, err := openArchive(t.TempDir(), "100")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.close() })
	if err := a.flush([]record{
		{id: "u88", msg: inbox.Message{ID: "500", At: 1700000000000, UID: "88", Text: "imported", Plain: true}},
		{id: "u99", msg: inbox.Message{ID: "501", At: 1700000000001, UID: "99", Text: "newer", Plain: true}},
	}); err != nil {
		t.Fatal(err)
	}
	var lists atomic.Int32
	n := pinRetrySession(t, func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/pinconvers/list" {
			t.Errorf("unexpected route %s %s", r.Method, r.URL.Path)
		}
		lists.Add(1)
		return mockJSONResponse(r, `{"error_code":0,"data":{"conversations":["u88"],"otherTabConvs":[]}}`), nil
	})
	n.archive = a
	n.hidden = knownHiddenState()
	online, live = n, true
	installGroups(n.pinStore, 2)
	selected = -1
	n.refreshTransferredHistory()
	nextTransferViewAction(t, n)()
	n.wg.Wait()
	groups.refresh()
	if lists.Load() != 1 || len(groups.order) != 2 || groups.rows[groups.order[0]].ID != "u88" || !groups.rows[groups.order[0]].Pinned || selected != -1 || n.pinStore.Stats().Unread != 0 {
		t.Fatalf("post-import pins: GETs=%d, order=%v pins=%v selected=%d unread=%d", lists.Load(), groups.order, n.pinStore.PinnedIDs(), selected, n.pinStore.Stats().Unread)
	}
}
