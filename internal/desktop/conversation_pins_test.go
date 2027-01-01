package desktop

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestConversationPinsServerListReplacesBothTabs(t *testing.T) {
	s := inbox.NewPrivate()
	defer s.Close()
	s.Pin("u101", true)
	s.Pin("8", true)
	data := `{"conversations":["u7","m1","g7","u7"],"otherTabConvs":["g33","u22"]}`
	c := newUnreadTestClient(t, func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/pinconvers/list" {
			t.Fatalf("unexpected route %s %s", r.Method, r.URL.Path)
		}
		return mockJSONResponse(r, `{"error_code":0,"data":`+data+`}`), nil
	})
	n := network{pinStore: s, c: c}
	n.loadPinned(t.Context())
	want := []model.ID{"u7", "7", "33", "u22"}
	if ids := s.PinnedIDs(); !slices.Equal(ids, want) {
		t.Fatalf("server order=%v, want %v", ids, want)
	}
	for _, invalid := range []string{`{}`, `{"conversations":null}`, `{"otherTabConvs":[]}`, `{"conversations":["u7","bad"]}`, `{"conversations":[],"otherTabConvs":"?"}`} {
		data = invalid
		n.loadPinned(t.Context())
		if !slices.Equal(s.PinnedIDs(), want) {
			t.Fatalf("invalid snapshot erased pins: %s", invalid)
		}
	}
	data = `{"conversations":[],"otherTabConvs":[]}`
	n.loadPinned(t.Context())
	if len(s.PinnedIDs()) != 0 {
		t.Fatal("authoritative empty list retained stale pins")
	}
}

func TestConversationPinCachePersistsServerOrderAcrossRestart(t *testing.T) {
	s := inbox.NewPrivate()
	defer s.Close()
	old := accountPrefs{Pins: map[model.ID]bool{"u9": true, "123": true, "6": false}}
	if !slices.Equal(cachedPinOrder(old), []model.ID{"123", "u9"}) {
		t.Fatal("legacy cache lost a pin or resurrected a removed pin")
	}
	s.ReplacePins([]model.ID{"u9", "123", "u1"}, s.PinRevision())
	n := network{pinStore: s, pins: map[model.ID]bool{"88": true}}
	dir := t.TempDir()
	a, err := openArchive(dir, "4001")
	if err != nil {
		t.Fatal(err)
	}
	pins, order := n.conversationPins()
	if err := a.savePrefs(accountPrefs{Pins: pins, PinOrder: order}); err != nil {
		t.Fatal(err)
	}
	if err := a.close(); err != nil {
		t.Fatal(err)
	}
	a, err = openArchive(dir, "4001")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	saved, err := a.prefs()
	if err != nil {
		t.Fatal(err)
	}
	if saved.Pins["88"] || !saved.Pins["u1"] || !slices.Equal(cachedPinOrder(saved), s.PinnedIDs()) {
		t.Fatalf("restored pin state = %+v", saved)
	}
}

func TestConversationPinUsesTargetTabAndWireID(t *testing.T) {
	setupPinParity(t)
	groups.personal = &organizer{Folders: chatFolders{Other: map[model.ID]bool{"u200": true}}}
	groups.rows[1] = inbox.Row{ID: "300"}
	var payload map[string]any
	c := newUnreadTestClient(t, func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/pinconvers/updatev2" {
			t.Fatalf("unexpected route %s %s", r.Method, r.URL.Path)
		}
		payload = decryptTestSessionParams(t, r)
		return mockJSONResponse(r, `{"error_code":0,"data":{}}`), nil
	})
	for _, tc := range []struct {
		slot        int
		pinned      bool
		id          string
		tab, action int
	}{{0, false, "u200", 1, 1}, {0, true, "u200", 1, 2}, {1, false, "g300", 0, 1}, {1, true, "g300", 0, 2}} {
		groups.rows[tc.slot].Pinned = tc.pinned
		pinConversation(tc.slot)
		select {
		case op := <-online.requests:
			if _, err := perform(t.Context(), c, &op); err != nil {
				t.Fatal(err)
			}
			wire, _ := json.Marshal(payload["conversations"])
			if string(wire) != `["`+tc.id+`"]` || payload["tab"] != float64(tc.tab) || payload["actionType"] != float64(tc.action) {
				t.Fatalf("wrong tab, action or conversation: %v", payload)
			}
		default:
			t.Fatalf("pin action missing for %s", tc.id)
		}
	}
}

func TestConversationPinControlUpdatesAndRejectsOldSignals(t *testing.T) {
	s := inbox.NewPrivate()
	defer s.Close()
	c := newUnreadTestClient(t, func(r *http.Request) (*http.Response, error) {
		t.Error("a phone pin signal must only update local state")
		return mockJSONResponse(r, `{"error_code":0,"data":{}}`), nil
	})
	n := network{c: c, bgSyncActions: make(chan func(), 5)}
	n.listenConversationPins(s, func(off func()) { t.Cleanup(off) })
	n.pinEvents.fetchedAt = 1700000000000
	send := func(ts int64, action int, ids string) {
		t.Helper()
		raw := json.RawMessage(fmt.Sprintf(`{"ts":%d,"action":%d,"pinIds":%s}`, ts, action, ids))
		if err := c.Handle.Dispatch(t.Context(), event.ControlEvent{Cmd: 601, ActType: "pinned_convers", Action: "update", Data: raw}); err != nil {
			t.Fatal(err)
		}
		select {
		case fn := <-n.bgSyncActions:
			fn()
		case <-time.After(2 * time.Second):
			t.Fatal("phone control did not update pins")
		}
	}
	send(1700000000010, 1, `["g9","u9"]`)
	send(1700000000020, 2, `["g9"]`)
	for _, data := range []string{
		`{"ts":1700000000011,"action":1,"pinIds":["g9"]}`,
		`{"ts":1699999999999,"action":1,"pinIds":["u44"]}`,
		`{"ts":1700000000030,"action":9,"pinIds":["u9"]}`,
		`{"action":2,"pinIds":["u9"]}`,
	} {
		n.applyConversationPinUpdate(json.RawMessage(data))
	}
	if !n.saver.dirty || !slices.Equal(s.PinnedIDs(), []model.ID{"u9"}) || len(n.bgSyncActions) != 0 {
		t.Fatalf("stale or malformed pin signal changed the cache: %v", s.PinnedIDs())
	}
}

func TestConversationPinControlWinsPendingList(t *testing.T) {
	s := inbox.NewPrivate()
	defer s.Close()
	s.Pin("62", true)
	n := network{pinStore: s}
	n.c = newUnreadTestClient(t, func(r *http.Request) (*http.Response, error) {
		ts := time.Now().UnixMilli() + 1000
		n.applyConversationPinUpdate(json.RawMessage(fmt.Sprintf(`{"ts":%d,"action":2,"pinIds":["g10"]}`, ts)))
		n.applyConversationPinUpdate(json.RawMessage(fmt.Sprintf(`{"ts":%d,"action":1,"pinIds":["g62","u44"]}`, ts)))
		return mockJSONResponse(r, `{"error_code":0,"data":{"conversations":["g10","u7"]}}`), nil
	})
	n.loadPinned(t.Context())
	if got := s.PinnedIDs(); !slices.Equal(got, []model.ID{"u44", "62", "u7"}) {
		t.Fatalf("late snapshot lost a newer phone edit: %v", got)
	}
}
