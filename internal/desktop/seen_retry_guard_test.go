package desktop

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func retryGuardFixture(t *testing.T) (*network, *inbox.Store, savedSeenRetry) {
	t.Helper()
	testSocialState(t)
	down := connectionDown.Swap(false)
	t.Cleanup(func() { connectionDown.Store(down) })
	c := newSyncP2Client(t, "100", "999", func(req *http.Request) (*http.Response, error) {
		t.Error("unexpected request for an ineligible message")
		return nil, errors.New("unexpected request")
	})
	a, err := openArchive(t.TempDir(), "100")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.close() })
	s := inbox.NewPrivate()
	t.Cleanup(func() { s.Close() })
	s.Describe("51", "Older", 2)
	s.Describe("52", "Current", 2)
	s.Add(unreadFixture("51", 501))
	rows, _, _ := s.Snapshot(nil, nil)
	groups = &groupView{rows: rows, store: s, personal: &organizer{Sharing: shareActivity{Seen: true, DefaultsApplied: true}}}
	selected = 1
	n := &network{ctx: t.Context(), archive: a, c: c, current: "52", hidden: knownHiddenState(), wg: &sync.WaitGroup{}}
	online = n
	n.sharing.incoming = make(chan incomingReceipt, 8)
	n.sharing.enabled.Store(true)
	v := savedSeenRetry{Thread: "51", ConfirmedMS: time.Now().Add(-time.Minute).UnixMilli(), Attempts: 1,
		Message: receiptMessage{Client: "1501", Global: "501", Sender: "201", Dest: "51", Type: model.MsgTypeText, Timestamp: 501}}
	return n, s, v
}

func saveTestSeen(t *testing.T, n *network, owner model.ID, items ...savedSeenRetry) {
	t.Helper()
	if err := n.archive.QueueSetting(seenRetrySetting, savedSeenQueue{Owner: owner, Items: items}); err != nil {
		t.Fatal(err)
	}
}

func savedTestSeenCount(t *testing.T, n *network) int {
	t.Helper()
	var q savedSeenQueue
	if err := n.archive.readSettingQueued(seenRetrySetting, &q); err != nil {
		t.Fatal(err)
	}
	return len(q.Items)
}

func TestSeenRetryExcludesUntrustedOrExpiredRecords(t *testing.T) {
	n, _, v := retryGuardFixture(t)
	now := time.Now()
	for name, change := range map[string]func(*savedSeenRetry){
		"expired":             func(r *savedSeenRetry) { r.ConfirmedMS = now.Add(-72 * time.Hour).UnixMilli() },
		"future":              func(r *savedSeenRetry) { r.ConfirmedMS = now.Add(1 * time.Minute).UnixMilli() },
		"ttl":                 func(r *savedSeenRetry) { r.Expires = now.UnixMilli() },
		"invalid target":      func(r *savedSeenRetry) { r.Message.Dest = "888" },
		"self":                func(r *savedSeenRetry) { r.Message.Sender = "100" },
		"direct wrong sender": func(r *savedSeenRetry) { r.Thread = "u102"; r.Message.Dest = "0" },
		"direct wrong target": func(r *savedSeenRetry) { r.Thread = "u201"; r.Message.Dest = "110" },
		"missing client":      func(r *savedSeenRetry) { r.Message.Client = "" },
		"undo":                func(r *savedSeenRetry) { r.Message.Type = model.MsgTypeUndo },
		"unproven":            func(r *savedSeenRetry) { r.ConfirmedMS = 0 },
		"invalid attempts":    func(r *savedSeenRetry) { r.Attempts = 255 },
	} {
		bad := v
		change(&bad)
		saveTestSeen(t, n, "100", bad)
		n.restoreSeenRetries(now)
		if len(n.sharing.pending) != 0 || savedTestSeenCount(t, n) != 0 {
			t.Fatalf("accepted %s", name)
		}
	}
	saveTestSeen(t, n, "101", v)
	n.restoreSeenRetries(now)
	if len(n.sharing.pending) != 0 || savedTestSeenCount(t, n) != 0 {
		t.Fatal("other owner's receipt accepted")
	}
	saveTestSeen(t, n, "100", v)
	groups.personal.Sharing.Seen = false
	n.restoreSeenRetries(now)
	if len(n.sharing.pending) != 0 || savedTestSeenCount(t, n) != 0 {
		t.Fatal("disabled setting replayed a receipt")
	}
}

func TestSeenRetryChecksMembershipRecallConsentAndLock(t *testing.T) {
	for _, mode := range []string{"left", "blocked", "recalled", "deleted", "disabled", "encrypted", "locked", "unknown"} {
		t.Run(mode, func(t *testing.T) {
			n, s, v := retryGuardFixture(t)
			now := time.Now()
			if mode == "unknown" {
				v.Thread = "888"
				v.Message.Dest = "888"
			}
			saveTestSeen(t, n, "100", v)
			n.restoreSeenRetries(now)
			if n.sharing.confirmedCount != 1 {
				t.Fatal("missing control receipt")
			}
			switch mode {
			case "left":
				s.SetLeft(v.Thread, true)
			case "blocked":
				s.SetBlocked(v.Thread, true)
			case "recalled":
				s.Recall(v.Thread, v.Message.Global)
			case "deleted":
				s.DeleteForMe(v.Thread, v.Message.Global)
			case "disabled":
				groups.personal.Sharing.Seen = false
				n.applyReceiptSharing(groups.personal.Sharing)
			case "encrypted":
				n.isE2EEThread = func(id model.ID) bool { return id == v.Thread }
			case "locked":
				n.hidden.snapshot.Threads = map[model.ID]bool{v.Thread: true}
			}
			n.drainActivitySafely(now)
			n.wg.Wait()
			if !n.seenRetryDeadline(now).IsZero() {
				t.Fatal("ineligible retry wakes the UI")
			}
			want := 0
			if mode == "locked" || mode == "unknown" {
				want = 1
			}
			if n.sharing.confirmedCount != want || savedTestSeenCount(t, n) != want {
				t.Fatalf("kept %d, want %d", n.sharing.confirmedCount, want)
			}
			if want == 1 {
				n.hidden = knownHiddenState()
				if mode == "unknown" {
					s.Describe(v.Thread, "Restored", 3)
				}
				if due := n.seenRetryDeadline(now.Add(time.Second)); due.IsZero() || due.After(now.Add(time.Second)) {
					t.Fatal("eligible retry did not resume once directory was ready")
				}
			}
		})
	}
}

func TestSeenRetryOfflineOnlyAfterPresentation(t *testing.T) {
	n, s, _ := retryGuardFixture(t)
	f, h, m, w, sd, pc := windowFocused, windowHidden, windowMinimized, win, sdlWindowLive, popoutChats
	t.Cleanup(func() {
		windowFocused, windowHidden, windowMinimized, win, sdlWindowLive, popoutChats = f, h, m, w, sd, pc
	})
	windowFocused, windowHidden, windowMinimized, win, sdlWindowLive, popoutChats = true, false, false, 1, true, nil
	connectionDown.Store(true)
	n.current, selected = "51", 0
	n.sharing.stageSeen(incomingReceipt{thread: "52", msg: receiptMessage{Global: "502", Client: "1502"}})
	hits = nil
	if n.readPresentedChat() || n.sharing.confirmedCount != 0 || s.Stats().Unread != 1 {
		t.Fatal("offline read without a presented hit")
	}
	hits = []messageHit{{y: top + 30, h: 34, m: inbox.Message{ID: "501", ClientID: "1501", ThreadID: "51"}}}
	if !n.readPresentedChat() || n.sharing.confirmedCount != 1 || savedTestSeenCount(t, n) != 1 {
		t.Fatal("offline displayed read was lost")
	}
	if n.sharing.pending[receiptKey{"52", "502"}].confirmedMS != 0 {
		t.Fatal("unopened chat acquired a receipt")
	}
	now := time.Now()
	if !n.seenRetryDeadline(now).IsZero() {
		t.Fatal("offline retry polls unnecessarily")
	}
	n.current, selected, hits = "52", 1, nil
	connectionDown.Store(false)
	id, set := n.seenCandidates(now)
	if id != "51" || len(set) != 1 || set[receiptKey{"51", "501"}].retry {
		t.Fatal("offline proof did not become a first attempt after reconnect")
	}
}

func TestSeenRetryBackoffDoesNotBlockOtherChats(t *testing.T) {
	n, _, v := retryGuardFixture(t)
	now := time.Now().Truncate(time.Millisecond)
	v.RetryAtMS = now.Add(2 * time.Second).UnixMilli()
	saveTestSeen(t, n, "100", v)
	n.restoreSeenRetries(now)
	if due := n.seenRetryDeadline(now); !due.Equal(now.Add(2 * time.Second)) {
		t.Fatalf("bad deadline %v", due)
	}
	n.sharing.stageSeen(incomingReceipt{thread: "51", msg: v.Message})
	n.sharing.stageSeen(incomingReceipt{thread: "51", msg: receiptMessage{Global: v.Message.Global, Client: "999"}})
	k := receiptKey{"51", "501"}
	if found := n.sharing.pending[k]; !found.retry || found.msg.Client != "1501" || found.retryAtMS != v.RetryAtMS {
		t.Fatal("late event replaced retry proof")
	}
	f, h, m, w, sd, pc := windowFocused, windowHidden, windowMinimized, win, sdlWindowLive, popoutChats
	t.Cleanup(func() {
		windowFocused, windowHidden, windowMinimized, win, sdlWindowLive, popoutChats = f, h, m, w, sd, pc
	})
	windowFocused, windowHidden, windowMinimized, win, sdlWindowLive, popoutChats = true, false, false, 1, true, nil
	n.sharing.stageSeen(incomingReceipt{thread: "52", msg: receiptMessage{Global: "502", Client: "1502"}, opened: true})
	if id, set := n.seenCandidates(now); id != "52" || len(set) != 1 {
		t.Fatal("backoff blocked a different focused chat")
	}
	if id, set := n.seenCandidates(now.Add(2 * time.Second)); id != "51" || len(set) != 1 || !set[k].retry {
		t.Fatal("retry not ready by deadline")
	}
}

func TestSeenRetryShutdownAndTerminalResponses(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		out  bool
		want int
	}{
		{"success", nil, false, 0}, {"closed in flight", context.Canceled, false, 1},
		{"explicit logout", context.Canceled, true, 0}, {"temporary", errors.New("interrupted"), false, 1},
		{"restricted", &zalo.APIError{ErrorCode: 114}, false, 0}, {"invalid", &zalo.APIError{ErrorCode: -69}, false, 0},
		{"expired session", zalo.ErrSessionExpired, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n, _, v := retryGuardFixture(t)
			saveTestSeen(t, n, "100", v)
			n.restoreSeenRetries(time.Now())
			done := make(chan error, 1)
			done <- tc.err
			n.sharing.sending = done
			k := receiptKey{"51", "501"}
			n.sharing.inFlightSeen = map[receiptKey]incomingReceipt{k: n.sharing.pending[k]}
			n.finishSeenRetries(tc.out)
			if got := savedTestSeenCount(t, n); got != tc.want {
				t.Fatalf("saved %d want %d", got, tc.want)
			}
		})
	}
}

func TestSeenRetryPCSequenceAndExpiry(t *testing.T) {
	n, _, v := retryGuardFixture(t)
	now := time.Now().Truncate(time.Millisecond)
	v.ConfirmedMS = now.UnixMilli()
	v.Attempts = 0
	saveTestSeen(t, n, "100", v)
	n.restoreSeenRetries(now)
	k := receiptKey{v.Thread, v.Message.Global}
	for i, seconds := range []int{0, 30, 60, 90, 150, 240, 390, 630} {
		done := make(chan error, 1)
		done <- errors.New("fixture unavailable")
		n.sharing.sending = done
		n.sharing.inFlightSeen = map[receiptKey]incomingReceipt{k: n.sharing.pending[k]}
		n.consumeReceiptResult(now, false)
		got := n.sharing.pending[k]
		want := now.Add(time.Duration(seconds) * time.Second)
		if !got.retry || int(got.attempts) != i+1 || got.retryAtMS != want.UnixMilli() {
			t.Fatalf("failure %d waits %d ms, want %d seconds", i+1, got.retryAtMS-now.UnixMilli(), seconds)
		}
		now = want
	}
	last := time.UnixMilli(v.ConfirmedMS).Add(72*time.Hour - time.Second)
	done := make(chan error, 1)
	done <- errors.New("fixture timed out")
	n.sharing.sending = done
	n.sharing.inFlightSeen = map[receiptKey]incomingReceipt{k: n.sharing.pending[k]}
	n.consumeReceiptResult(last, false)
	if due := n.seenRetryDeadline(last); !due.Equal(last.Add(time.Second)) {
		t.Fatalf("retry outlives policy window: %v", due)
	}
	n.drainActivitySafely(last.Add(time.Second))
	if n.sharing.confirmedCount != 0 || savedTestSeenCount(t, n) != 0 {
		t.Fatal("expired retry survived")
	}
}
