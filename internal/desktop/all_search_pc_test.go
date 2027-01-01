package desktop

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"zalo-go/internal/inbox"
)

func TestSearchPCHiddenAndStaleActivation(t *testing.T) {
	resetUITestState(t)
	testSocialState(t)
	online = &network{hidden: knownHiddenState()}
	online.hidden.snapshot.PIN = hashHiddenPIN("1234")
	online.hidden.snapshot.Threads["u7"] = true
	groups.rows = []inbox.Row{{ID: "u7", Direct: true, Name: "private"}, {ID: "42", Left: true}, {ID: "43", Removed: true}}
	s := &desktopOS.recentSearch
	s.setSnapshot(searchRecentSnapshot{Version: 7, ListRecent: []json.RawMessage{
		encodeRecentSearchEntry(recentSearchEntry{ID: "u7", Name: "private"}),
		encodeRecentSearchEntry(recentSearchEntry{ID: "42", Type: 1}),
		encodeRecentSearchEntry(recentSearchEntry{ID: "43", Type: 1}),
	}})
	if len(s.visibleEntries()) != 0 {
		t.Error("stale or hidden results remained visible")
	}
	s.reset()
	c := globalSearchContact{slot: 0, id: "u7", name: "private", hidden: true, direct: true}
	query = "1234"
	globalSearch.active = true
	online.hidden.retry = hiddenNow().Add(time.Minute)
	globalSearch.openContact(c)
	if !globalSearch.active || !online.hidden.unlockedUntil.IsZero() {
		t.Fatal("locked-out PIN result activated")
	}
	online.hidden.retry = time.Time{}
	query = "wrong"
	globalSearch.openContact(c)
	if !globalSearch.active || !online.hidden.unlockedUntil.IsZero() {
		t.Fatal("stale hidden result activated")
	}
	query = "1234"
	globalSearch.openContact(c)
	if globalSearch.active || online.hidden.unlockedUntil.IsZero() {
		t.Fatal("correct PIN did not open result")
	}
	if len(s.keywords())+len(s.recentEntries()) != 0 {
		t.Fatal("PIN or hidden contact leaked into recent history")
	}
	globalSearch.active = true
	globalSearch.openMessage(globalSearchMsg{slot: 1, thread: "42", mid: "9"})
	globalSearch.openFile(searchFileHit{thread: "43", mid: "8"})
	if !globalSearch.active {
		t.Fatal("stale search result navigated after leave or deletion")
	}
}

func TestSearchPCRecentContactWire(t *testing.T) {
	snap, err := decodeRecentSearch(json.RawMessage(`{"version":"9","list_recent":[{"id":"g41","type":"1","last_update_time":"123"},{"id":"u82","type":2,"name":"private","avatar":"discard"}],"list_keyword":[{"key":"entry","last_update_time":12}]}`))
	if err != nil || len(snap.ListKeyword) != 1 || snap.ListKeyword[0] != "entry" {
		t.Fatalf("decode %+v %v", snap, err)
	}
	s := recentSearchStore{}
	s.setSnapshot(snap)
	wire, _ := json.Marshal(recentSearchWire(s.recentEntries(), snap.Version))
	if string(wire) != `{"list_keyword":[],"list_recent":[{"id":"41","last_update_time":123,"type":1},{"id":"82","type":2}],"version":9}` {
		t.Fatal(string(wire))
	}
}

func TestSearchPCRecentSearchSyncFlagsAndBatch(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(map[bool]string{false: "disabled", true: "enabled"}[enabled], func(t *testing.T) {
			resetUITestState(t)
			testSocialState(t)
			cfg := zalo.SessionSnapshot{Version: 1, SelfID: "1", DecryptKey: testSyncP2Key, ZPWVersion: 694, ZPWType: 24, LoginType: 24,
				ChatDisplay:    zalo.ChatDisplayConfig{RecentSearchSync: enabled, RecentSearchConfigured: true, RecentSearchContactLimit: 2},
				ServiceDomains: map[string]string{"recentsearch": "https://mock.invalid"}}
			raw, _ := json.Marshal(cfg)
			path := filepath.Join(t.TempDir(), "search-session.json")
			if err := os.WriteFile(path, raw, 0600); err != nil {
				t.Fatal(err)
			}
			var calls []string
			client, err := zalo.NewClient(zalo.Config{SessionFile: path, HandlerWorkers: 1, HTTPClient: &http.Client{Transport: fakeTransport(func(req *http.Request) (*http.Response, error) {
				calls = append(calls, req.URL.Path)
				if req.URL.Path == "/api/recentsearch/list" {
					return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"list_recent":[{"id":"4","type":0}],"version":73}}`), nil
				}
				return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"version":74}}`), nil
			})}})
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			ctx, cancel := context.WithCancel(t.Context())
			n := &network{ctx: ctx, c: client, wg: &sync.WaitGroup{}, hidden: knownHiddenState(), bgSyncActions: make(chan func(), 8)}
			online = n
			defer func() { cancel(); n.wg.Wait() }()
			pump := func() {
				t.Helper()
				select {
				case f := <-n.bgSyncActions:
					f()
				case <-time.After(5 * time.Second):
					t.Fatal("missing UI callback")
				}
			}
			s := &desktopOS.recentSearch
			s.syncSession(n)
			s.recordLocalKeyword("must not persist")
			s.recordLocalRecent(recentSearchEntry{ID: "u1"})
			s.recordLocalRecent(recentSearchEntry{ID: "u2", Name: "Alice"})
			s.recordLocalRecent(recentSearchEntry{ID: "u3"})
			if len(s.keywords()) != 0 || len(s.visibleEntries()) != 2 {
				t.Fatal("keyword policy or contact cap ignored")
			}
			if !enabled {
				n.wg.Wait()
				if len(calls) > 0 || s.session != nil {
					t.Fatal("enabled network access with sync disabled")
				}
				return
			}
			pump()
			if s.currentVersion() != 73 || len(calls) != 1 || !s.session.scheduled || s.visibleEntries()[0].ID != "u3" {
				t.Fatalf("lost edits during list: %v %v", calls, s.visibleEntries())
			}
			// Fire the batch synchronously, without sleeping for the five-second UI timer.
			s.session.ready = true
			s.session.flush()
			pump()
			if s.currentVersion() != 74 || strings.Join(calls, ",") != "/api/recentsearch/list,/api/recentsearch/update" {
				t.Fatalf("unexpected recent calls %v version %d", calls, s.currentVersion())
			}
		})
	}
}
