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

func TestRightPanelKeepsSinglePendingRequestAcrossRedraws(t *testing.T) {
	testSocialState(t)
	resetRightPanel()
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("451", "Thử nghiệm", 42)
	installGroups(s, 1)
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	var calls atomic.Int32
	release := make(chan struct{})
	c := newSyncP2Client(t, "100", "999", func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		select {
		case <-release:
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
		return mockJSONResp(r, `{"error_code":0,"data":{"items":[],"has_more":false}}`), nil
	})
	online = &network{c: c, ctx: ctx, wg: &wg, hidden: knownHiddenState()}
	local = nil
	rp := rightPanel
	defer func() { rp.cancelPending(); cancel(); wg.Wait(); resetRightPanel() }()
	rp.syncThreadIfChanged()
	rp.media.tab = libraryTabMedia
	rp.ensureScreenLoaded(rpMedia)
	first := rp.mediaCh
	if first == nil {
		t.Fatal("request was not started")
	}
	replaced := 0
	for range 24 {
		rp.ensureScreenLoaded(rpMedia)
		if first != rp.mediaCh {
			replaced++
		}
	}
	if replaced != 0 {
		t.Errorf("media replaced its response channel on %d/24 redraws", replaced)
	}
	rp.media.tab = libraryTabFile
	rp.ensureScreenLoaded(rpMedia)
	if first == rp.mediaCh {
		t.Error("file tab kept an in-flight photo request")
	}
	rp.board.tab = boardTabPins
	rp.ensureScreenLoaded(rpBoard)
	board := rp.boardCh
	if board == nil {
		t.Fatal("board request was not started")
	}
	replaced = 0
	for range 24 {
		rp.ensureScreenLoaded(rpBoard)
		if board != rp.boardCh {
			replaced++
		}
	}
	if replaced != 0 {
		t.Errorf("pins replaced their response channel on %d/24 redraws", replaced)
	}
	close(release)
	deadline := time.Now().Add(5 * time.Second)
	for (rp.media.loading || rp.board.loading) && time.Now().Before(deadline) {
		rightPanelPoll()
		time.Sleep(time.Millisecond)
	}
	if rp.media.loading || rp.board.loading || !rp.media.loaded || rp.media.loadedTab != libraryTabFile || !rp.board.loaded {
		t.Fatal("last active tabs did not finish")
	}
	t.Logf("media and pins 48 redraws, one tab switch, HTTP requests=%d", calls.Load())
}

func TestRightPanelRemindersDoNotRestartLoading(t *testing.T) {
	testSocialState(t)
	resetRightPanel()
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("451", "Thử nghiệm", 42)
	installGroups(s, 1)
	var wg sync.WaitGroup
	c := newSyncP2Client(t, "100", "999", func(r *http.Request) (*http.Response, error) {
		return mockJSONResp(r, `{"error_code":0,"data":{"items":[],"has_more":false}}`), nil
	})
	online = &network{c: c, ctx: t.Context(), wg: &wg, hidden: knownHiddenState()}
	local = nil
	rp := rightPanel
	defer func() { rp.cancelPending(); wg.Wait(); resetRightPanel() }()
	rp.syncThreadIfChanged()
	rp.ensureScreenLoaded(rpReminders)
	first := rp.boardCh
	rp.ensureScreenLoaded(rpReminders)
	if first == nil || first != rp.boardCh {
		t.Fatal("redraw lost pending reminders")
	}
}
