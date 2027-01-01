package desktop

import (
	"context"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"zalo-go/internal/inbox"
)

func TestPreviewReconnectWhileStartupRequestRunsRefreshesUnopenedGroup(t *testing.T) {
	testSocialState(t)
	s := inbox.NewPrivate()
	t.Cleanup(func() { _ = s.Close() })
	installGroups(s, 4)
	selected = -1

	ctx, cancel := context.WithCancel(t.Context())
	firstStarted := make(chan struct{})
	secondStarted := make(chan struct{})
	releaseFirst := make(chan struct{})
	var release sync.Once
	var requests atomic.Int32
	c := newSyncP2Client(t, "100", "999", func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != "/api/preloadconvers/get-last-msgs" {
			return syncP2JSONResp(req, 200, `{"error_code":0,"data":{}}`), nil
		}
		switch requests.Add(1) {
		case 1:
			close(firstStarted)
			select {
			case <-releaseFirst:
			case <-req.Context().Done():
				return nil, req.Context().Err()
			}
			return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"groupMsgs":[{"msgId":"5101","uidFrom":"11","idTo":"51","ts":1000,"msgType":"webchat","content":"before reconnect"}]}}`), nil
		case 2:
			close(secondStarted)
			return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"groupMsgs":[{"msgId":"5102","uidFrom":"11","idTo":"51","ts":2000,"msgType":"webchat","content":"after reconnect"}]}}`), nil
		default:
			return syncP2JSONResp(req, 200, `{"error_code":0,"data":{}}`), nil
		}
	})
	var wg sync.WaitGroup
	n := startNetwork(ctx, c, &wg)
	online = n
	t.Cleanup(func() {
		cancel()
		release.Do(func() { close(releaseFirst) })
		n.close()
		wg.Wait()
	})
	n.refreshPreviews()
	select {
	case <-firstStarted:
	case <-time.After(time.Second):
		t.Fatal("initial preview HTTP request did not start")
	}
	// Mirrors the lossless OnConnected reconnection flags while the startup
	// HTTP response still represents the pre-reconnection server snapshot.
	n.reconnectSync.Store(true)
	n.signalUpdate("")
	n.tick()
	release.Do(func() { close(releaseFirst) })
	until := time.Now().Add(time.Second)
	for time.Now().Before(until) {
		n.tick()
		rows, _, _ := s.Snapshot(nil, nil)
		for _, r := range rows {
			if r.ID == "51" && r.Preview == "after reconnect" && !n.preloading {
				if requests.Load() != 2 || selected != -1 || n.current != "" {
					t.Fatalf("refresh did not remain a bounded unopened-conversation operation: requests=%d selected=%d current=%s", requests.Load(), selected, n.current)
				}
				select {
				case <-secondStarted:
					return
				default:
					t.Fatal("latest preview appeared without the expected HTTP reconciliation")
				}
			}
		}
		time.Sleep(time.Millisecond)
	}
	rows, _, _ := s.Snapshot(nil, nil)
	t.Fatalf("reconnect invalidation was lost while startup preview ran: requests=%d rows=%+v", requests.Load(), rows)
}

func TestPreviewRefreshCoalescesBurstAndDoesNotRetryFailureForever(t *testing.T) {
	testSocialState(t)
	s := inbox.NewPrivate()
	t.Cleanup(func() { _ = s.Close() })
	installGroups(s, 4)
	selected = -1
	ctx, cancel := context.WithCancel(t.Context())
	firstStarted := make(chan struct{})
	releaseFirst := make(chan struct{})
	var release sync.Once
	var requests atomic.Int32
	c := newSyncP2Client(t, "100", "999", func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != "/api/preloadconvers/get-last-msgs" {
			return syncP2JSONResp(req, 200, `{"error_code":0,"data":{}}`), nil
		}
		if requests.Add(1) == 1 {
			close(firstStarted)
			select {
			case <-releaseFirst:
			case <-req.Context().Done():
				return nil, req.Context().Err()
			}
		}
		return syncP2JSONResp(req, 200, `{"error_code":123,"error_message":"offline fixture failure"}`), nil
	})
	var wg sync.WaitGroup
	n := startNetwork(ctx, c, &wg)
	online = n
	t.Cleanup(func() {
		cancel()
		release.Do(func() { close(releaseFirst) })
		n.close()
		wg.Wait()
	})
	n.refreshPreviews()
	select {
	case <-firstStarted:
	case <-time.After(time.Second):
		t.Fatal("initial preview HTTP request did not start")
	}
	for range 100 {
		n.refreshPreviews()
	}
	release.Do(func() { close(releaseFirst) })
	until := time.Now().Add(time.Second)
	for n.preloading && time.Now().Before(until) {
		n.tick()
		time.Sleep(time.Millisecond)
	}
	if requests.Load() != 1 {
		t.Fatalf("pending refresh bypassed cooldown: requests=%d", requests.Load())
	}
	// Advance only the UI-owned request timestamp, avoiding a multi-second
	// sleep while exercising the production cooldown decision in tick.
	n.lastPreload = time.Now().Add(-4 * time.Second)
	until = time.Now().Add(time.Second)
	for time.Now().Before(until) {
		n.tick()
		if requests.Load() >= 2 && !n.preloading {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if requests.Load() != 2 || n.preloading {
		t.Fatalf("100 invalidations did not coalesce to one later HTTP request: requests=%d active=%v", requests.Load(), n.preloading)
	}
	for range 20 {
		n.lastPreload = time.Now().Add(-4 * time.Second)
		n.tick()
	}
	if requests.Load() != 2 || n.preloading {
		t.Fatalf("failed refresh created an unrequested retry loop: requests=%d active=%v", requests.Load(), n.preloading)
	}
}

func TestReconnectAndBurstRequestOnlyOneRefresh(t *testing.T) {
	testSocialState(t)
	s := inbox.NewPrivate()
	t.Cleanup(func() { _ = s.Close() })
	installGroups(s, 4)
	selected = -1
	ctx, cancel := context.WithCancel(t.Context())
	var requests atomic.Int32
	c := newSyncP2Client(t, "100", "999", func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/api/preloadconvers/get-last-msgs" {
			requests.Add(1)
		}
		return syncP2JSONResp(req, 200, `{"error_code":0,"data":{}}`), nil
	})
	var wg sync.WaitGroup
	n := startNetwork(ctx, c, &wg)
	online = n
	t.Cleanup(func() {
		cancel()
		n.close()
		wg.Wait()
	})
	n.connEvents <- connectionEvent{connected: true, reconnected: true}
	n.reconnectSync.Store(true)
	for range 500 {
		n.signalUpdate("")
	}
	n.tick()
	if n.preloadAgain || len(n.updates) != 0 || !n.preloading {
		t.Fatalf("reconnect scheduled redundant work: queued=%t backlog=%d active=%t", n.preloadAgain, len(n.updates), n.preloading)
	}
	waitUntil(t, 4*time.Second, func() bool { n.tick(); return !n.preloading }, "reconnect refresh")
	for range 10 {
		n.lastPreload = time.Now().Add(-4 * time.Second)
		n.tick()
	}
	if requests.Load() != 1 || n.preloading || n.preloadAgain {
		t.Fatalf("duplicate reload after reconnect: calls=%d queued=%t", requests.Load(), n.preloadAgain)
	}
}
