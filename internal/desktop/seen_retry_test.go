package desktop

import (
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"zalo-go/internal/inbox"
)

func TestSeenFailureRecoversAfterSwitchAndRestart(t *testing.T) {
	for _, restart := range []bool{false, true} {
		label := "switch"
		if restart {
			label = "restart"
		}
		t.Run(label, func(t *testing.T) {
			testSocialState(t)
			f, h, m, w, sd, pc := windowFocused, windowHidden, windowMinimized, win, sdlWindowLive, popoutChats
			down := connectionDown.Swap(false)
			t.Cleanup(func() {
				windowFocused, windowHidden, windowMinimized, win, sdlWindowLive, popoutChats = f, h, m, w, sd, pc
				connectionDown.Store(down)
			})
			windowFocused, windowHidden, windowMinimized, win, sdlWindowLive, popoutChats = true, false, false, 1, true, nil
			var calls atomic.Int32
			c := newSyncP2Client(t, "100", "999", func(req *http.Request) (*http.Response, error) {
				if req.URL.Path != "/api/group/seenv2" {
					t.Errorf("unexpected call %s", req.URL.Path)
					return nil, errors.New("unexpected")
				}
				if calls.Add(1) == 1 {
					return syncP2JSONResp(req, 200, `{"error_code":-27,"error_message":"fixture temporary error"}`), nil
				}
				return syncP2JSONResp(req, 200, `{"error_code":0,"data":{}}`), nil
			})
			root := t.TempDir()
			a, err := openArchive(root, "100")
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = a.close() }()
			s := inbox.NewPrivate()
			defer s.Close()
			s.Describe("51", "Opened", 3)
			s.Describe("52", "Current", 2)
			s.Add(unreadFixture("51", 501))
			var wg sync.WaitGroup
			setup := func() *network {
				rows, _, _ := s.Snapshot(nil, nil)
				groups = &groupView{rows: rows, store: s, personal: &organizer{Sharing: shareActivity{Seen: true, DefaultsApplied: true}}}
				n := &network{ctx: t.Context(), archive: a, c: c, current: "51", hidden: knownHiddenState()}
				online = n
				n.initSharing()
				n.wg = &wg
				return n
			}
			n := setup()
			selected = 0
			hits = []messageHit{{y: top + 30, h: 34, m: inbox.Message{ID: "501", ClientID: "1501", ThreadID: "51"}}}
			if !n.readPresentedChat() || s.Stats().Unread != 0 {
				t.Fatal("fixture did not present unread")
			}
			start := time.Now()
			n.drainActivitySafely(start)
			wg.Wait()
			n.drainActivitySafely(start.Add(100 * time.Millisecond))
			if calls.Load() != 1 || len(n.sharing.pending) != 1 {
				t.Fatalf("wrong initial attempt, calls=%d pending=%d", calls.Load(), len(n.sharing.pending))
			}
			if restart {
				if err := a.close(); err != nil {
					t.Fatal(err)
				}
				a, err = openArchive(root, "100")
				if err != nil {
					t.Fatal(err)
				}
				n = setup()
			}
			n.current, selected, hits = "52", 1, nil
			n.drainActivitySafely(start.Add(time.Minute))
			wg.Wait()
			n.drainActivitySafely(start.Add(time.Minute + time.Second))
			if calls.Load() != 2 || len(n.sharing.pending) != 0 {
				t.Fatalf("confirmed read never retried, calls=%d pending=%d", calls.Load(), len(n.sharing.pending))
			}
			if err := a.close(); err != nil {
				t.Fatal(err)
			}
			a, err = openArchive(root, "100")
			if err != nil {
				t.Fatal(err)
			}
			n = setup()
			n.drainActivitySafely(start.Add(2 * time.Minute))
			wg.Wait()
			if calls.Load() != 2 || len(n.sharing.pending) != 0 {
				t.Fatal("successful receipt resurrected after restart")
			}
		})
	}
}
