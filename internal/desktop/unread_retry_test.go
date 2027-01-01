package desktop

import (
	"context"
	"errors"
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

func TestUnreadRetryPrivateSessionUsesGetLastSeen(t *testing.T) {
	testSocialState(t)
	s := inbox.NewPrivate()
	defer s.Close()
	s.Add(unreadFixture("51", 500))
	var paths []string
	c := newSyncP2Client(t, "100", "999", func(r *http.Request) (*http.Response, error) {
		paths = append(paths, r.URL.Path)
		if r.URL.Path == "/api/preloadconvers/get-last-seen" {
			return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"clearUnreadInfo":[{"idTo":"51","isGroup":1,"lastMsgId":"500"}]}}`), nil
		}
		return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"groupMsgs":[]}}`), nil
	})
	n := &network{ctx: t.Context(), c: c}
	defer n.close()
	if !n.reloadMessages(s, nil, nil) || s.Stats().Unread != 0 || len(paths) != 2 || paths[0] != "/api/preloadconvers/get-last-msgs" || paths[1] != "/api/preloadconvers/get-last-seen" {
		t.Fatalf("private login never reconciled the incoming badge, unread=%d paths=%v", s.Stats().Unread, paths)
	}
}

func TestUnreadRetryReconnectDefersDuplicateLookups(t *testing.T) {
	testSocialState(t)
	oldDown := connectionDown.Swap(false)
	defer connectionDown.Store(oldDown)
	s := inbox.NewPrivate()
	defer s.Close()
	installGroups(s, 4)
	selected = -1
	s.Select(-1)
	s.Add(unreadFixture("51", 500))
	a, err := openArchive(t.TempDir(), "100")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	ctx, cancel := context.WithCancel(t.Context())
	var requests, previews atomic.Int32
	c := newSyncP2Client(t, "100", "999", func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/preloadconvers/get-last-seen":
			if requests.Add(1) == 1 {
				return syncP2JSONResp(r, 200, `{"error_code":42,"error_message":"temporary"}`), nil
			}
			return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"clearUnreadInfo":[{"idTo":"51","isGroup":1,"lastMsgId":"500"}]}}`), nil
		case "/api/preloadconvers/get-last-msgs":
			previews.Add(1)
			return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"groupMsgs":[]}}`), nil
		}
		return syncP2JSONResp(r, 200, `{"error_code":0,"data":{}}`), nil
	})
	var wg sync.WaitGroup
	n := startNetwork(ctx, c, &wg)
	n.attachArchive(a)
	online = n
	defer func() { cancel(); n.close(); wg.Wait() }()
	if err := n.reconcileStoredUnread(s); err == nil || requests.Load() != 1 {
		t.Fatalf("initial lookup: calls=%d err=%v", requests.Load(), err)
	}
	connected := time.Now().Add(-time.Second)
	n.connEvents <- connectionEvent{connected: true}
	n.drainEvents(connected)
	if !n.unreadRetryDeadline().Equal(connected.Add(2*time.Second)) || previews.Load() != 0 {
		t.Fatalf("initial socket did not reschedule an earlier HTTP failure: %v", n.unreadRetryDeadline())
	}
	before := time.Now()
	n.reconnectSync.Store(true)
	n.tick()
	after := time.Now()
	waitUntil(t, 4*time.Second, func() bool { n.tick(); return !n.preloading }, "reconnect preview")
	if previews.Load() != 1 || requests.Load() != 1 || s.Stats().Unread != 1 {
		t.Fatalf("reconnect bypassed delayed recovery: previews=%d lookups=%d unread=%d", previews.Load(), requests.Load(), s.Stats().Unread)
	}
	due := n.unreadRetryDeadline()
	if due.Before(before.Add(2*time.Second)) || due.After(after.Add(2*time.Second)) || n.tickUnreadRetry(due.Add(-time.Nanosecond)) {
		t.Fatalf("incorrect debounce: retry at %v, reconnect between %v and %v", due, before, after)
	}
	if p := n.reloadProgress.Load(); p == nil || !p.complete || !p.seenPending {
		t.Fatalf("waiting state missing: %+v", p)
	}
	if !n.tickUnreadRetry(due) {
		t.Fatal("retry did not start")
	}
	waitUntil(t, time.Second, func() bool { n.tick(); return !n.preloading }, "cursor retry")
	if p := n.reloadProgress.Load(); p.seenPending || !p.complete || requests.Load() != 2 || previews.Load() != 1 || s.Stats().Unread != 0 || !n.unreadRetryDeadline().IsZero() {
		t.Fatalf("retry did not finish cleanly: reload=%+v lookups=%d previews=%d unread=%d", p, requests.Load(), previews.Load(), s.Stats().Unread)
	}
}

func TestUnreadRetryBackoffMatchesLastSeenManager(t *testing.T) {
	var b unreadLookupBackoff
	for i, want := range []time.Duration{5, 10, 20, 40, 60, 60} {
		if got := b.next(fmt.Errorf("wrapped: %w", &zalo.APIError{ErrorCode: 112})); got != want*time.Second {
			t.Fatalf("server stop attempt %d: %v", i, got)
		}
	}
	for i, want := range []time.Duration{10 * time.Second, 40 * time.Second, 5 * time.Minute, 30 * time.Minute, 30 * time.Minute} {
		got := b.next(fmt.Errorf("request: %w", context.DeadlineExceeded))
		if got < want+time.Second || got >= want+11*time.Second {
			t.Fatalf("timeout attempt %d: %v", i, got)
		}
	}
	for i, want := range []time.Duration{30 * time.Minute, time.Hour, time.Hour} {
		got := b.next(&zalo.APIError{ErrorCode: -69})
		if got < want+time.Second || got >= want+10*time.Minute+time.Second {
			t.Fatalf("stop retry attempt %d: %v", i, got)
		}
	}
	for _, err := range []error{errors.New("network offline"), &zalo.APIError{ErrorCode: 42}} {
		if got := b.next(err); got != time.Hour {
			t.Fatalf("unclassified retry: %v", got)
		}
	}
}

func TestUnreadRetryResumesOnlyUnfinishedGroupsAndUsers(t *testing.T) {
	testSocialState(t)
	oldDown := connectionDown.Swap(false)
	defer connectionDown.Store(oldDown)
	s := inbox.NewPrivate()
	defer s.Close()
	groups.store = s
	for i := 1; i <= 52; i++ {
		s.Add(unreadFixture(model.ID(fmt.Sprint(1000+i)), 500+i))
		s.Add(unreadFixture(model.ID(fmt.Sprintf("u%d", 2000+i)), 600+i))
	}
	if s.Stats().Unread != 104 {
		t.Fatalf("unexpected fixture: %+v", s.Stats())
	}
	var calls atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	c := newSyncP2Client(t, "100", "999", func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/api/preloadconvers/get-last-seen" {
			t.Errorf("unexpected route: %s", r.URL.Path)
		}
		switch calls.Add(1) {
		case 1:
			return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"clearUnreadInfo":[{"idTo":"1052","isGroup":1,"lastMsgId":"552"},{"idTo":"2052","isGroup":0,"lastMsgId":"652"}]}}`), nil
		case 2:
			return syncP2JSONResp(r, 200, `{"error_code":112,"error_message":"maintenance"}`), nil
		case 3:
			close(started)
			select {
			case <-release:
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
			// Cursors for 1003/2003 were in a completed batch and must not be applied.
			return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"clearUnreadInfo":[{"idTo":"1001","isGroup":1,"lastMsgId":"501"},{"idTo":"2001","isGroup":0,"lastMsgId":"601"},{"idTo":"1003","isGroup":1,"lastMsgId":"503"},{"idTo":"2003","isGroup":0,"lastMsgId":"603"}]}}`), nil
		default:
			t.Errorf("duplicate cursor request %d", calls.Load())
			return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"clearUnreadInfo":[]}}`), nil
		}
	})
	var wg sync.WaitGroup
	n := &network{ctx: ctx, c: c, wg: &wg}
	defer func() { cancel(); wg.Wait(); n.close() }()
	start := time.Now()
	if err := n.reconcileStoredUnread(s); err == nil {
		t.Fatal("failed batch was not reported")
	}
	got := slices.Clone(n.unreadRetry.pending)
	slices.Sort(got)
	if !slices.Equal(got, []model.ID{"1001", "1002", "u2001", "u2002"}) || s.Stats().Unread != 102 || calls.Load() != 2 {
		t.Fatalf("remaining=%v calls=%d unread=%d", got, calls.Load(), s.Stats().Unread)
	}
	due := n.unreadRetryDeadline()
	if due.Before(start.Add(5*time.Second)) || due.After(time.Now().Add(5*time.Second)) {
		t.Fatalf("112 must wake after 5s: %s", due.Sub(start))
	}
	connectionDown.Store(true)
	if !n.unreadRetryDeadline().IsZero() || n.tickUnreadRetry(due) {
		t.Fatal("offline queue kept polling")
	}
	connectionDown.Store(false)
	if !n.tickUnreadRetry(due) {
		t.Fatal("HTTP recovery was not scheduled")
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("no request")
	}
	for range 50 {
		if n.tickUnreadRetry(due.Add(time.Hour)) || !n.unreadRetryDeadline().IsZero() {
			t.Fatal("inflight lookup scheduled again")
		}
	}
	close(release)
	wg.Wait()
	n.tickUnreadRetry(due)
	if !n.unreadRetryDeadline().IsZero() || n.preloading || s.Stats().Unread != 100 || calls.Load() != 3 {
		t.Fatalf("pending=%v calls=%d unread=%d", n.unreadRetry.pending, calls.Load(), s.Stats().Unread)
	}
}

func TestUnreadRetryDropsIneligibleThreadsAndStopsOnCancel(t *testing.T) {
	testSocialState(t)
	oldDown := connectionDown.Swap(false)
	defer connectionDown.Store(oldDown)
	s := inbox.NewPrivate()
	defer s.Close()
	groups.store = s
	for i := 1; i <= 3; i++ {
		s.Add(unreadFixture(model.ID(fmt.Sprint(50+i)), 500+i))
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var wg sync.WaitGroup
	var requests atomic.Int32
	c := newSyncP2Client(t, "100", "999", func(r *http.Request) (*http.Response, error) {
		requests.Add(1)
		return syncP2JSONResp(r, 200, `{"error_code":42,"error_message":"temporary"}`), nil
	})
	n := &network{ctx: ctx, c: c, wg: &wg}
	defer n.close()
	if err := n.reconcileStoredUnread(s); err == nil || len(n.unreadRetry.pending) != 3 {
		t.Fatalf("queue=%v error=%v", n.unreadRetry.pending, err)
	}
	s.SetLeft("51", true)
	s.SetBlocked("52", true)
	s.SetE2EE("53", true)
	n.tickUnreadRetry(n.unreadRetryDeadline())
	wg.Wait()
	n.tickUnreadRetry(time.Now())
	if !n.unreadRetryDeadline().IsZero() || len(n.unreadRetry.pending) != 0 || requests.Load() != 1 {
		t.Fatalf("no longer eligible: pending=%v calls=%d", n.unreadRetry.pending, requests.Load())
	}
	s.Add(unreadFixture("54", 504))
	if err := n.reconcileStoredUnread(s); err == nil || len(n.unreadRetry.pending) != 1 {
		t.Fatalf("new queue=%v error=%v", n.unreadRetry.pending, err)
	}
	cancel()
	if n.tickUnreadRetry(time.Now().Add(24*time.Hour)) || !n.unreadRetryDeadline().IsZero() || requests.Load() != 2 {
		t.Fatal("closed session resumed a pending lookup")
	}
}

func TestUnreadRetryCoalescesBackgroundRefreshButAllowsF5(t *testing.T) {
	testSocialState(t)
	oldDown := connectionDown.Swap(false)
	defer connectionDown.Store(oldDown)
	s := inbox.NewPrivate()
	defer s.Close()
	installGroups(s, 4)
	selected = -1
	s.Select(-1)
	s.Add(unreadFixture("51", 500))
	var lookups, previews atomic.Int32
	c := newSyncP2Client(t, "100", "999", func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/preloadconvers/get-last-msgs":
			previews.Add(1)
			return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"groupMsgs":[]}}`), nil
		case "/api/preloadconvers/get-last-seen":
			if lookups.Add(1) == 1 {
				return syncP2JSONResp(r, 200, `{"error_code":42,"error_message":"temporary"}`), nil
			}
			return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"clearUnreadInfo":[{"idTo":"51","isGroup":1,"lastMsgId":"500"}]}}`), nil
		}
		return syncP2JSONResp(r, 200, `{"error_code":0,"data":{}}`), nil
	})
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	n := startNetwork(ctx, c, &wg)
	online = n
	defer func() { cancel(); n.close(); wg.Wait() }()
	wait := func() { waitUntil(t, time.Second, func() bool { n.tick(); return !n.preloading }, "preview refresh") }
	n.refreshPreviews()
	wait()
	due := n.unreadRetryDeadline()
	n.lastPreload = time.Now().Add(-4 * time.Second)
	n.refreshPreviews()
	wait()
	if due.IsZero() || !n.unreadRetryDeadline().Equal(due) || previews.Load() != 2 || lookups.Load() != 1 || s.Stats().Unread != 1 {
		t.Fatalf("background refresh bypassed backoff: previews=%d cursors=%d unread=%d", previews.Load(), lookups.Load(), s.Stats().Unread)
	}
	syncSelected()
	wait()
	if previews.Load() != 3 || lookups.Load() != 2 || s.Stats().Unread != 0 || !n.unreadRetryDeadline().IsZero() {
		t.Fatalf("manual F5 failed: previews=%d cursors=%d unread=%d", previews.Load(), lookups.Load(), s.Stats().Unread)
	}
}

func TestUnreadRetryEmptySuccessDoesNotClearOrRetry(t *testing.T) {
	for _, data := range []string{`{}`, `{"clearUnreadInfo":null}`, `{"clearUnreadInfo":[]}`} {
		t.Run(data, func(t *testing.T) {
			s := inbox.NewPrivate()
			defer s.Close()
			s.Add(unreadFixture("51", 500))
			calls := 0
			c := newSyncP2Client(t, "100", "999", func(r *http.Request) (*http.Response, error) {
				calls++
				if r.URL.Path != "/api/preloadconvers/get-last-seen" {
					t.Errorf("unexpected route %s", r.URL.Path)
				}
				return syncP2JSONResp(r, 200, `{"error_code":0,"data":`+data+`}`), nil
			})
			n := &network{ctx: t.Context(), c: c}
			defer n.close()
			if err := n.reconcileStoredUnread(s); err != nil || calls != 1 || s.Stats().Unread != 1 || len(n.unreadRetry.pending) != 0 {
				t.Fatalf("empty response changed state: %v calls=%d unread=%d pending=%v", err, calls, s.Stats().Unread, n.unreadRetry.pending)
			}
		})
	}
	for _, data := range []string{"", "null", "[]", `{"error_code":42}`, `{"clearUnreadInfo":false}`, `{"clearUnreadInfo":{}}`, `{"clearUnreadInfo":[42]}`, `{"clearUnreadInfo":`} {
		if _, err := decodeUnreadLastSeen([]byte(data)); err == nil {
			t.Fatalf("malformed response treated as success: %q", data)
		}
	}
}

func TestUnreadRetryMergesFreshHeadsAndRestartsReconnectDelay(t *testing.T) {
	testSocialState(t)
	oldDown := connectionDown.Swap(false)
	defer connectionDown.Store(oldDown)
	s := inbox.NewPrivate()
	defer s.Close()
	groups.store = s
	for i := 1; i <= 51; i++ {
		s.Add(unreadFixture(model.ID(fmt.Sprint(1000+i)), 500+i))
	}
	var wg sync.WaitGroup
	calls := 0
	c := newSyncP2Client(t, "100", "999", func(r *http.Request) (*http.Response, error) {
		calls++
		if calls == 2 {
			return syncP2JSONResp(r, 200, `{"error_code":112}`), nil
		}
		return syncP2JSONResp(r, 200, `{"error_code":0,"data":{}}`), nil
	})
	n := &network{ctx: t.Context(), c: c, wg: &wg}
	defer n.close()
	if err := n.reconcileStoredUnread(s); err == nil || calls != 2 || len(n.unreadRetry.pending) != 1 {
		t.Fatalf("expected one failed tail, err=%v pending=%v calls=%d", err, n.unreadRetry.pending, calls)
	}
	now := time.Now()
	n.unreadRetry.reconnected(now)
	s.Add(unreadFixture("1050", 700))
	s.Add(unreadFixture("1111", 701))
	if err := n.reconcileStoredUnread(s); !errors.Is(err, errUnreadWaiting) {
		t.Fatalf("expected reconnect wait, got %v", err)
	}
	n.unreadRetry.reconnected(now.Add(time.Second))
	if err := n.reconcileStoredUnread(s); !errors.Is(err, errUnreadWaiting) {
		t.Fatalf("expected extended reconnect wait, got %v", err)
	}
	pending := slices.Clone(n.unreadRetry.pending)
	slices.Sort(pending)
	if !slices.Equal(pending, []model.ID{"1001", "1050", "1111"}) || calls != 2 {
		t.Fatalf("reconnect repeated successful heads: pending=%v calls=%d", pending, calls)
	}
	if !n.unreadRetryDeadline().Equal(now.Add(3*time.Second)) || n.tickUnreadRetry(now.Add(2*time.Second)) || !n.tickUnreadRetry(now.Add(3*time.Second)) {
		t.Fatalf("retry did not follow latest reconnect")
	}
	wg.Wait()
	n.tickUnreadRetry(now.Add(3 * time.Second))
	if calls != 3 || len(n.unreadRetry.pending) != 0 || s.Stats().Unread != 53 {
		t.Fatalf("queued retry: pending=%v calls=%d unread=%d", n.unreadRetry.pending, calls, s.Stats().Unread)
	}
}

func TestUnreadRetryDoesNotAdvanceHeadsOutsideRetryBatch(t *testing.T) {
	testSocialState(t)
	oldDown := connectionDown.Swap(false)
	defer connectionDown.Store(oldDown)
	s := inbox.NewPrivate()
	defer s.Close()
	groups.store = s
	for i := 1; i <= 101; i++ {
		s.Add(unreadFixture(model.ID(fmt.Sprint(1000+i)), 500+i))
	}
	calls := 0
	c := newSyncP2Client(t, "100", "999", func(req *http.Request) (*http.Response, error) {
		calls++
		if calls%2 == 0 {
			return syncP2JSONResp(req, 200, `{"error_code":112}`), nil
		}
		return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"clearUnreadInfo":[]}}`), nil
	})
	var wg sync.WaitGroup
	n := &network{ctx: t.Context(), c: c, wg: &wg}
	defer n.close()
	if err := n.reconcileStoredUnread(s); err == nil || len(n.unreadRetry.pending) != 51 {
		t.Fatalf("initial tail=%d, err=%v", len(n.unreadRetry.pending), err)
	}
	// 1099 was part of the first completed batch. The timed retry checks
	// only the 51 unfinished IDs. It has no information about this new head.
	s.Add(unreadFixture("1099", 900))
	if !n.tickUnreadRetry(n.unreadRetryDeadline()) {
		t.Fatal("no scheduled retry")
	}
	wg.Wait()
	n.tickUnreadRetry(time.Now())
	if calls != 4 || !slices.Equal(n.unreadRetry.pending, []model.ID{"1001"}) {
		t.Fatalf("second tail=%v calls=%d", n.unreadRetry.pending, calls)
	}
	n.unreadRetry.reconnected(time.Now())
	if err := n.reconcileStoredUnread(s); !errors.Is(err, errUnreadWaiting) || !slices.Equal(n.unreadRetry.pending, []model.ID{"1001", "1099"}) {
		t.Fatalf("new head was treated as already checked: pending=%v err=%v", n.unreadRetry.pending, err)
	}
}
