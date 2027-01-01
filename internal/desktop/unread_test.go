package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func newUnreadTestClient(t *testing.T, fn func(*http.Request) (*http.Response, error)) *zalo.Client {
	t.Helper()
	snap := zalo.SessionSnapshot{
		Version:    1,
		SelfID:     "777",
		DecryptKey: "MDEyMzQ1Njc4OWFiY2RlZg==",
		ServiceDomains: map[string]string{
			"conversation": "https://mock.invalid",
			"chat":         "https://mock.invalid",
			"group":        "https://mock.invalid",
		},
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "session.json")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	c, err := zalo.NewClient(zalo.Config{
		SessionFile: path,
		HTTPClient:  &http.Client{Transport: fakeTransport(fn)},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func TestUnreadMarkSync(t *testing.T) {
	if unreadMarks(json.RawMessage("{}")) != nil {
		t.Fatal("unexpected payload cleared the marks")
	}
	m := unreadMarks(json.RawMessage(`{"data":"{\"convsGroup\":[{\"id\":12},{\"id\":9007199254740993}],\"convsUser\":[{\"id\":\"12\",\"cliMsgId\":\"c1\",\"fromUid\":\"12\",\"ts\":1700000000}]}"}`))
	if len(m) != 3 || !m["12"] || !m["9007199254740993"] || !m["u12"] {
		t.Fatalf("expected separate direct, group, and >2^53 marks, got %#v", m)
	}
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("12", "Mẫu", 2)
	s.ReplaceMarks(map[model.ID]bool{"12": true, "u12": true})
	s.Describe("u12", "Bạn", 0)
	if s.Stats().Unread != 2 {
		t.Fatal("lost mark during contact preload")
	}
	s.Add(event.GroupMessage{GroupID: "12", Message: model.Message{MsgID: "1", Content: "Nội dung", MsgType: model.MsgTypeText}})
	if s.Stats().Unread != 2 {
		t.Fatal("double counted a manual mark")
	}
	s.ConfirmMark("12", false, 0)
	if s.Stats().Unread != 2 {
		t.Fatal("late mark response erased new messages")
	}
	s.ReplaceMarks(unreadMarks(json.RawMessage(`{"convsGroup":[],"convsUser":[]}`)))
	if s.Stats().Unread != 1 {
		t.Fatal("sync erased an unread incoming message")
	}
	s.ConfirmMark("12", false, 1)
	if s.Stats().Unread != 0 {
		t.Fatal("cannot clear read badge")
	}
	old, sel := groups, selected
	defer func() { groups = old; selected = sel }()
	groups = &groupView{store: s}
	n := network{markGeneration: 3, markResults: make(chan markSnapshot, 1)}
	n.markResults <- markSnapshot{generation: 2, ids: map[model.ID]bool{"12": true}}
	n.tick()
	if s.Stats().Unread != 0 {
		t.Fatal("stale fetch overwrote a manual operation")
	}
}

func TestUnreadManualVsIncomingCountAndBadges(t *testing.T) {
	// Verify Zalo PC badge formatting: 1..5 exact, >5 -> "5+" while preserving exact count.
	for _, tc := range []struct {
		count     uint64
		manual    bool
		muted     bool
		wantKind  unreadBadgeKind
		wantLabel string
		wantExact string
	}{
		{0, false, false, unreadBadgeNone, "", ""},
		{0, true, false, unreadBadgeDot, "", ""},
		{0, true, true, unreadBadgeDot, "", ""},
		{1, false, false, unreadBadgeCount, "1", "1"},
		{1, true, false, unreadBadgeCount, "1", "1"},
		{5, false, false, unreadBadgeCount, "5", "5"},
		{6, false, false, unreadBadgeCount, "5+", "6"},
		{42, true, true, unreadBadgeCount, "5+", "42"},
	} {
		got := unreadBadgeFor(tc.count, tc.manual, tc.muted)
		if got.Kind != tc.wantKind || got.Label != tc.wantLabel || got.ExactLabel != tc.wantExact || got.Count != tc.count || got.ManualMark != tc.manual || got.Muted != tc.muted {
			t.Fatalf("unreadBadgeFor(%d,%v,%v) = %+v", tc.count, tc.manual, tc.muted, got)
		}
	}

	var u unreadState
	// Manual mark only: dot badge, 0 real incoming messages.
	u.confirmManualMark("u10", true, false)
	if b := u.badge("u10", false); b.Kind != unreadBadgeDot || b.Count != 0 || !b.ManualMark || !b.isUnread() {
		t.Fatalf("manual-only mark should render dot badge, got %+v", b)
	}
	// Real incoming message arrives on manually marked thread: count is 1 (not 2!).
	u.addIncoming("u10", 1)
	if b := u.badge("u10", false); b.Kind != unreadBadgeCount || b.Count != 1 || b.Label != "1" || !b.ManualMark {
		t.Fatalf("incoming on manual mark double counted: %+v", b)
	}
	// 5 more real messages arrive: total 6 -> "5+" label with exact count 6.
	u.addIncoming("u10", 5)
	if b := u.badge("u10", false); b.Label != "5+" || b.ExactLabel != "6" || b.Count != 6 {
		t.Fatalf("expected 5+ with exact 6, got %+v", b)
	}
	// Opening conversation locally clears incoming count but preserves explicit manual mark.
	u.clearLocalRead("u10")
	if b := u.badge("u10", false); b.Kind != unreadBadgeDot || b.Count != 0 || !b.ManualMark {
		t.Fatalf("local read should clear incoming count while keeping manual mark: %+v", b)
	}
	// Clearing manual mark alone leaves new incoming messages on another thread intact.
	u.confirmManualMark("42", true, false)
	u.addIncoming("42", 2)
	u.confirmManualMark("42", false, false)
	if u.hasManualMark("42") || u.incomingCount("42") != 2 {
		t.Fatalf("clearing manual mark erased real incoming count: manual=%v incoming=%d", u.hasManualMark("42"), u.incomingCount("42"))
	}

	// Failed snapshot or stale generation must preserve existing marks and counts.
	gen := u.generation
	if u.applySnapshot(markSnapshot{generation: gen, err: errors.New("network error")}) {
		t.Fatal("errored snapshot reported applied")
	}
	if !u.hasManualMark("u10") || u.incomingCount("42") != 2 || u.lastErr == nil {
		t.Fatal("errored snapshot damaged state")
	}
	if u.applySnapshot(markSnapshot{generation: gen - 1, ids: map[model.ID]bool{}}) {
		t.Fatal("stale snapshot should be rejected")
	}
	if !u.hasManualMark("u10") {
		t.Fatal("stale snapshot wiped manual mark")
	}

	// Navigation summary must exclude hidden chats and separate unmuted/muted/manual-only.
	u.addIncoming("hidden1", 9)
	u.confirmManualMark("hidden2", true, false)
	u.addIncoming("muted1", 3)
	sum := u.navSummary(
		func(id model.ID) bool { return id == "hidden1" || id == "hidden2" },
		func(id model.ID) bool { return id == "muted1" },
	)
	if sum.RealMessages != 5 || sum.UnmutedMessages != 2 || sum.MutedMessages != 3 || sum.ManualOnlyThreads != 1 || sum.UnreadThreads != 3 {
		t.Fatalf("unexpected nav summary: %+v", sum)
	}
	if sum.Badge.Kind != unreadBadgeCount || sum.Badge.Label != "2" || sum.Badge.Muted {
		t.Fatalf("unexpected nav badge: %+v", sum.Badge)
	}

	// When only manual marks remain (0 real incoming), nav badge is a dot (not "1").
	u.setIncoming("42", 0)
	u.setIncoming("muted1", 0)
	sum = u.navSummary(func(id model.ID) bool { return id == "hidden1" || id == "hidden2" }, nil)
	if sum.RealMessages != 0 || sum.ManualOnlyThreads != 1 || sum.Badge.Kind != unreadBadgeDot || sum.Badge.Label != "" {
		t.Fatalf("expected dot nav badge for manual-only unread, got %+v", sum)
	}
}

func TestUnreadClearManualMarkNeverEmitsMarkSeen(t *testing.T) {
	var paths []string
	failRemove := false
	c := newUnreadTestClient(t, func(r *http.Request) (*http.Response, error) {
		paths = append(paths, r.Method+" "+r.URL.Path)
		if strings.Contains(strings.ToLower(r.URL.Path), "seen") {
			t.Errorf("FORBIDDEN MarkSeen route called while managing manual unread mark: %s", r.URL.Path)
		}
		if failRemove && r.URL.Path == "/api/conv/removeUnreadMark" {
			return &http.Response{
				StatusCode: 200,
				Header:     make(http.Header),
				Request:    r,
				Body:       io.NopCloser(strings.NewReader(`{"error_code":500,"error_message":"server failure"}`)),
			}, nil
		}
		return &http.Response{
			StatusCode: 200,
			Header:     make(http.Header),
			Request:    r,
			Body:       io.NopCloser(strings.NewReader(`{"error_code":0,"data":{}}`)),
		}, nil
	})

	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("u55", "An", 0)
	s.Describe("88", "Nhóm dự án", 4)
	var tracker unreadState

	// 1. Add manual mark via core AddUnreadMark (direct + group).
	if err := addUnreadMark(t.Context(), c, "u55", true); err != nil {
		t.Fatalf("addUnreadMark direct: %v", err)
	}
	tracker.confirmManualMark("u55", true, false)
	s.ConfirmMark("u55", true, 0)

	if err := addUnreadMark(t.Context(), c, "88", false); err != nil {
		t.Fatalf("addUnreadMark group: %v", err)
	}
	tracker.confirmManualMark("88", true, false)
	s.ConfirmMark("88", true, 0)

	// 2. Server failure on RemoveUnreadMark must NOT clear local state optimistically.
	failRemove = true
	if err := clearManualUnreadWithoutSeen(t.Context(), c, "u55", true, s, &tracker, 0, false); err == nil {
		t.Fatal("expected server failure")
	}
	if !tracker.hasManualMark("u55") || s.Stats().Unread != 2 {
		t.Fatal("failed RemoveUnreadMark mutated local state before ACK")
	}

	// 3. Clearing manual unread mark succeeds via RemoveUnreadMark ONLY — NEVER emits MarkSeen!
	failRemove = false
	if err := clearManualUnreadWithoutSeen(t.Context(), c, "u55", true, s, &tracker, 0, false); err != nil {
		t.Fatalf("clear direct manual mark: %v", err)
	}
	if tracker.hasManualMark("u55") || s.Stats().Unread != 1 {
		t.Fatalf("direct manual mark did not clear after ACK: manual=%v unread=%d", tracker.hasManualMark("u55"), s.Stats().Unread)
	}

	// 4. Also verify sync.go's perform("markRead") path for group emits ONLY RemoveUnreadMark, zero MarkSeen.
	if _, err := perform(t.Context(), c, &operation{action: "markRead", id: "88", direct: false}); err != nil {
		t.Fatalf("perform markRead: %v", err)
	}
	tracker.confirmManualMark("88", false, false)
	s.ConfirmMark("88", false, 0)
	if tracker.hasManualMark("88") || s.Stats().Unread != 0 {
		t.Fatal("group manual mark did not clear")
	}

	// Verify exact recorded HTTP routes: only addUnreadMark and removeUnreadMark, ZERO seen routes.
	wantRoutes := []string{
		"POST /api/conv/addUnreadMark",
		"POST /api/conv/addUnreadMark",
		"POST /api/conv/removeUnreadMark",
		"POST /api/conv/removeUnreadMark",
		"POST /api/conv/removeUnreadMark",
	}
	if len(paths) != len(wantRoutes) {
		t.Fatalf("unexpected route count: got %v want %v", paths, wantRoutes)
	}
	for i, w := range wantRoutes {
		if paths[i] != w {
			t.Fatalf("route[%d] = %q, want %q", i, paths[i], w)
		}
	}
}

func TestUnreadCrossDeviceClearAndRefreshMarks(t *testing.T) {
	oldDown := connectionDown.Swap(false)
	defer connectionDown.Store(oldDown)

	payload := `{"error_code":0,"data":{"data":"{\"convsGroup\":[{\"id\":\"g42\",\"cliMsgId\":\"c42\",\"fromUid\":\"9\",\"ts\":1700000100}],\"convsUser\":[{\"id\":77,\"cliMsgId\":\"c77\",\"fromUid\":\"77\",\"ts\":1700000200}]}"}}`
	failFetch := false
	c := newUnreadTestClient(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/api/conv/getUnreadMark" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		body := payload
		if failFetch {
			body = `{"error_code":112,"error_message":"rate limited"}`
		}
		return &http.Response{
			StatusCode: 200,
			Header:     make(http.Header),
			Request:    r,
			Body:       io.NopCloser(strings.NewReader(body)),
		}, nil
	})

	s := inbox.NewPrivate()
	defer s.Close()
	unbind := s.Bind(c)
	defer unbind()
	s.Describe("42", "Nhóm A", 3)
	s.Describe("u77", "Minh", 0)
	s.Add(event.GroupMessage{GroupID: "42", Message: model.Message{MsgID: "101", Content: "Chào nhóm", MsgType: model.MsgTypeText}})
	s.Add(event.GroupMessage{GroupID: "42", Message: model.Message{MsgID: "102", Content: "Tin thứ 2", MsgType: model.MsgTypeText}})

	var tracker unreadState
	tracker.addIncoming("42", 2)

	// Fetch marks via network.refreshMarks().
	wg := &sync.WaitGroup{}
	n := &network{ctx: context.Background(), c: c, wg: wg}
	n.refreshMarks()
	wg.Wait()
	snap := <-n.markResults
	n.markResults = nil
	if snap.err != nil || !snap.ids["42"] || !snap.ids["u77"] {
		t.Fatalf("refreshMarks failed: %+v", snap)
	}
	if !tracker.applySnapshot(snap) {
		t.Fatal("tracker rejected valid snapshot")
	}
	s.ReplaceMarks(snap.ids)
	if entry, ok := tracker.markEntry("u77"); !ok || entry.CliMsgID != "c77" || entry.TS != 1700000200 {
		t.Fatalf("missing decoded unread mark metadata: %+v", entry)
	}
	if s.Stats().Unread != 3 { // 2 real incoming in group 42 + 1 manual mark on u77
		t.Fatalf("expected 3 total unread in store, got %d", s.Stats().Unread)
	}

	// Simulate cross-device OnClearUnread for group "g42" and direct "77".
	// Dispatcher.Dispatch executes handlers asynchronously; synchronize via s.Changes().
	drainChanges := func() {
		for {
			select {
			case <-s.Changes():
			default:
				return
			}
		}
	}
	waitStoreUnread := func(want uint64) {
		t.Helper()
		deadline := time.After(2 * time.Second)
		for s.Stats().Unread != want {
			select {
			case <-s.Changes():
			case <-deadline:
				t.Fatalf("timed out waiting for store unread=%d, got %d", want, s.Stats().Unread)
			}
		}
	}

	staleGen := tracker.generation
	for _, e := range []event.ClearUnread{
		{ConvID: "g42", IsGroup: true},
		{ConvID: "g42", IsGroup: true, LastMsgID: "0"},
		{ConvID: "g42", IsGroup: true, LastMsgID: "999", Subchat: true},
	} {
		if _, ok := tracker.applyClearUnread(e); ok || tracker.generation != staleGen || tracker.incomingCount("42") != 2 || !tracker.hasManualMark("42") {
			t.Fatal("invalid cursor consumed the unread state")
		}
	}
	drainChanges()
	if err := c.Handle.Dispatch(t.Context(), event.ClearUnread{ConvID: "g42", IsGroup: true, LastMsgID: "102"}); err != nil {
		t.Fatalf("dispatch group clearUnread: %v", err)
	}
	waitStoreUnread(1)
	if id, ok := tracker.applyClearUnread(event.ClearUnread{ConvID: "g42", IsGroup: true, LastMsgID: "102"}); !ok || id != "42" {
		t.Fatalf("applyClearUnread group got (%q,%v)", id, ok)
	}
	if tracker.incomingCount("42") != 0 || tracker.hasManualMark("42") {
		t.Fatal("cross-device clearUnread did not clear group incoming + manual mark")
	}

	// Older GetUnreadMarks response from before the cross-device clear must be discarded.
	if tracker.applySnapshot(markSnapshot{generation: staleGen, ids: map[model.ID]bool{"42": true, "u77": true}}) {
		t.Fatal("stale GetUnreadMarks resurrected a thread cleared on another device")
	}
	if tracker.hasManualMark("42") {
		t.Fatal("group 42 manual mark resurrected after cross-device clear")
	}

	// Cross-device OnClearUnread for direct conversation "77" (without "u" prefix).
	drainChanges()
	if err := c.Handle.Dispatch(t.Context(), event.ClearUnread{ConvID: "77", IsGroup: false, LastMsgID: "201"}); err != nil {
		t.Fatalf("dispatch direct clearUnread: %v", err)
	}
	waitStoreUnread(0)
	if id, ok := tracker.applyClearUnread(event.ClearUnread{ConvID: "77", IsGroup: false, LastMsgID: "201"}); !ok || id != "u77" {
		t.Fatalf("applyClearUnread direct got (%q,%v)", id, ok)
	}
	if tracker.hasManualMark("u77") || s.Stats().Unread != 0 {
		t.Fatalf("direct clearUnread failed: manual=%v storeUnread=%d", tracker.hasManualMark("u77"), s.Stats().Unread)
	}

	// Invalid clearUnread IDs are safely ignored.
	if _, ok := tracker.applyClearUnread(event.ClearUnread{ConvID: "0", IsGroup: false}); ok {
		t.Fatal("accepted invalid zero ConvID")
	}

	// Error response from refreshMarks preserves existing marks without wiping.
	failFetch = true
	n.refreshMarks()
	wg.Wait()
	errSnap := <-n.markResults
	n.markResults = nil
	if errSnap.err == nil || errSnap.ids != nil {
		t.Fatalf("expected fetch error with nil ids, got %+v", errSnap)
	}

	// Offline skips refreshMarks cleanly without hanging or panicking.
	connectionDown.Store(true)
	n.refreshMarks()
	if n.markResults != nil {
		t.Fatal("refreshMarks started request while offline")
	}
}

func TestUnreadGetLastSeenHydration(t *testing.T) {
	var seenPaths []string
	c := newUnreadTestClient(t, func(r *http.Request) (*http.Response, error) {
		seenPaths = append(seenPaths, r.Method+" "+r.URL.Path)
		body := `{"error_code":0,"data":{"clearUnreadInfo":[{"idTo":"42","lastMsgId":"500","isGroup":1},{"idTo":"77","lastMsgId":"9007199254740995","isGroup":0},{"idTo":"88","lastMsgId":"0","isGroup":0}]}}`
		return &http.Response{
			StatusCode: 200,
			Header:     make(http.Header),
			Request:    r,
			Body:       io.NopCloser(strings.NewReader(body)),
		}, nil
	})

	items, err := fetchUnreadLastSeen(t.Context(), c, []model.ID{"42", "g42", "u77", "u88"})
	if err != nil {
		t.Fatalf("fetchUnreadLastSeen failed: %v", err)
	}
	if len(seenPaths) != 1 || seenPaths[0] != "GET /api/preloadconvers/get-last-seen" {
		t.Fatalf("unexpected GetLastSeen routes: %v", seenPaths)
	}
	if len(items) != 2 || items[0].ThreadID != "42" || items[0].LastMsgID != "500" || items[1].ThreadID != "u77" || items[1].LastMsgID != "9007199254740995" {
		t.Fatalf("unexpected decoded lastSeenInfo: %+v", items)
	}

	var u unreadState
	u.addIncoming("42", 4)
	u.addIncoming("u77", 2)
	u.confirmManualMark("u77", true, false)

	// Group 42 has newer local message 600 > cursor 500 -> stays unread.
	// Direct u77 latest message 9007199254740995 <= cursor -> incoming cleared, manual mark preserved.
	cleared := u.applyLastSeen(items, func(id model.ID) string {
		if id == "42" {
			return "600"
		}
		return "9007199254740995"
	})
	if cleared != 1 || u.incomingCount("42") != 4 || u.incomingCount("u77") != 0 || !u.hasManualMark("u77") {
		t.Fatalf("applyLastSeen mismatch: cleared=%d in42=%d in77=%d manual77=%v", cleared, u.incomingCount("42"), u.incomingCount("u77"), u.hasManualMark("u77"))
	}
}

func TestUnreadListSuggestedExcludesHidden(t *testing.T) {
	var routes []string
	c := newUnreadTestClient(t, func(r *http.Request) (*http.Response, error) {
		routes = append(routes, r.Method+" "+r.URL.Path)
		body := `{"error_code":0,"data":{"list":[{"id":"42","isGroup":1,"displayName":"Nhóm ẩn"},{"id":"9007199254740993","isGroup":1,"displayName":"Nhóm lớn"},{"userId":"77","displayName":"An","avatar":"https://ava.invalid/77.jpg"}]}}`
		return &http.Response{
			StatusCode: 200,
			Header:     make(http.Header),
			Request:    r,
			Body:       io.NopCloser(strings.NewReader(body)),
		}, nil
	})
	items, err := fetchSuggestedConversations(t.Context(), c, func(id model.ID) bool { return id == "42" })
	if err != nil {
		t.Fatalf("fetchSuggestedConversations failed: %v", err)
	}
	if len(routes) != 1 || routes[0] != "GET /api/suggestconvers/list" {
		t.Fatalf("unexpected ListSuggested routes: %v", routes)
	}
	if len(items) != 2 || items[0].ID != "9007199254740993" || !items[0].IsGroup || items[1].ID != "u77" || items[1].IsGroup || items[1].Name != "An" {
		t.Fatalf("unexpected suggested conversations: %+v", items)
	}
}
