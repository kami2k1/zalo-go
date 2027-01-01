package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func saveHiddenTestGlobals(t *testing.T) {
	t.Helper()
	oldOnline, oldGroups, oldSel, oldPeople, oldLocal, oldLive := online, groups, selected, people, local, live
	oldSheet, oldTitle, oldText, oldAction := sheet, modalTitle, modalText, modalAction
	oldMenu, oldChooser, oldToast, oldLock := menuItems, chooser, toast, screenLock
	oldNow := hiddenNow
	oldDown := connectionDown.Swap(false)
	oldInfo, oldFocus, oldHits, oldOff := infoOpen, focus, hits, offset
	oldW, oldH, oldHov, oldQ, oldU := W, H, hovering, query, unread
	t.Cleanup(func() {
		dismissSheet()
		closeMenu()
		online, groups, selected, people, local, live = oldOnline, oldGroups, oldSel, oldPeople, oldLocal, oldLive
		sheet, modalTitle, modalText, modalAction = oldSheet, oldTitle, oldText, oldAction
		menuItems, chooser, toast, screenLock = oldMenu, oldChooser, oldToast, oldLock
		hiddenNow = oldNow
		connectionDown.Store(oldDown)
		infoOpen, focus, hits, offset = oldInfo, oldFocus, oldHits, oldOff
		W, H, hovering, query, unread = oldW, oldH, oldHov, oldQ, oldU
	})
}

func newHiddenTestClient(t *testing.T, fn func(*http.Request) (*http.Response, error)) *zalo.Client {
	t.Helper()
	snap := zalo.SessionSnapshot{
		Version:    1,
		SelfID:     "777",
		DecryptKey: "MDEyMzQ1Njc4OWFiY2RlZg==",
		ServiceDomains: map[string]string{
			"conversation": "https://mock.invalid",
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

func TestHiddenStateMustBeKnownBeforeChatActions(t *testing.T) {
	saveHiddenTestGlobals(t)
	online = &network{requests: make(chan operation, 1)}
	if online.hidden.state() != hiddenUnloaded || online.hidden.state().String() != "unloaded" {
		t.Fatalf("expected unloaded state, got %s", online.hidden.state())
	}
	if !hiddenChat("42") || chatAccess("42") || online.submit(operation{action: "send", id: "42"}) {
		t.Fatal("unknown state permitted a chat command")
	}
	online.hidden = knownHiddenState()
	if online.hidden.state() != hiddenReady || online.hidden.state().String() != "ready" {
		t.Fatalf("knownHiddenState should map to ready, got %s", online.hidden.state())
	}
	if hiddenChat("42") || !chatAccess("42") || !online.submit(operation{action: "send", id: "42"}) {
		t.Fatal("known ordinary chat was blocked")
	}
	<-online.requests
	online.hidden.snapshot.Threads["42"] = true
	if !hiddenChat("42") || chatAccess("42") {
		t.Fatal("hidden chat opened without PIN")
	}
	online.hidden.unlockedUntil = time.Now().Add(time.Minute)
	if !hiddenChat("42") || !chatAccess("42") {
		t.Fatal("PIN access changed sidebar hiding")
	}
	online.hidden.unlockedUntil = time.Now().Add(-time.Second)
	if chatAccess("42") {
		t.Fatal("expired PIN access retained")
	}
}

func TestHiddenReadErrorPreservesKnownSnapshot(t *testing.T) {
	saveHiddenTestGlobals(t)
	online = &network{hidden: knownHiddenState()}
	online.hidden.snapshot.Threads["42"] = true
	result := make(chan hiddenResult, 1)
	result <- hiddenResult{err: errors.New("offline")}
	online.hidden.pending = result
	if !online.pollHidden(time.Now()) || !online.hidden.ready || !online.hidden.failed || !hiddenChat("42") || hiddenChat("43") {
		t.Fatal("failed refresh discarded or fabricated hidden status")
	}
	if online.hidden.state() != hiddenReady || !online.hidden.refreshOffline || !chatAccess("43") {
		t.Fatalf("expected ready+refreshOffline preserving ordinary chat 43, got state=%s offline=%v", online.hidden.state(), online.hidden.refreshOffline)
	}
}

func TestStaleHiddenResponseCannotUndoLocalChange(t *testing.T) {
	saveHiddenTestGlobals(t)
	online = &network{hidden: knownHiddenState()}
	online.hidden.generation = 3
	online.hidden.snapshot.Threads["42"] = true
	result := make(chan hiddenResult, 1)
	result <- hiddenResult{snapshot: hiddenSnapshot{}, generation: 2}
	online.hidden.pending = result
	online.pollHidden(time.Now())
	if !online.hidden.ready || !hiddenChat("42") {
		t.Fatal("stale response replaced newer state")
	}
}

func TestHiddenStateMachineTransitions(t *testing.T) {
	saveHiddenTestGlobals(t)
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	hiddenNow = func() time.Time { return now }

	// 1. Offline sample/local mode (online == nil) never blocks ordinary non-hidden UI.
	online = nil
	if hiddenChat("43") || !chatAccess("43") {
		t.Fatal("local offline sample mode was blocked")
	}

	// 2. Unloaded -> Offline when no cached snapshot and connectionDown is true.
	var fetchCalls int
	failServer := false
	serverResp := `{"error_code":0,"data":{"pin":"` + hashHiddenPIN("1234") + `","threads":[{"thread_id":"42","is_group":1},{"thread_id":"9007199254740993","is_group":0}]}}`
	c := newHiddenTestClient(t, func(r *http.Request) (*http.Response, error) {
		fetchCalls++
		if failServer {
			return &http.Response{
				StatusCode: 200,
				Header:     make(http.Header),
				Request:    r,
				Body:       io.NopCloser(strings.NewReader(`{"error_code":500,"error_message":"backend error"}`)),
			}, nil
		}
		return &http.Response{
			StatusCode: 200,
			Header:     make(http.Header),
			Request:    r,
			Body:       io.NopCloser(strings.NewReader(serverResp)),
		}, nil
	})

	wg := &sync.WaitGroup{}
	online = &network{ctx: context.Background(), c: c, wg: wg}
	if online.hidden.state() != hiddenUnloaded {
		t.Fatalf("expected unloaded, got %s", online.hidden.state())
	}

	// Opening hidden UI in unloaded state exposes clear reason + retry action.
	hiddenConversations()
	if sheet == nil || sheet.status == "" || len(sheet.rows) == 0 || sheet.rows[0].pick == nil {
		t.Fatal("unloaded state did not expose user-visible status and retry action")
	}
	dismissSheet()

	// Offline before initial load transitions cleanly to hiddenOffline (no silent hang).
	connectionDown.Store(true)
	online.initHidden()
	if online.hidden.state() != hiddenOffline || !online.hidden.failed || online.hidden.ready {
		t.Fatalf("expected offline state, got state=%s ready=%v failed=%v", online.hidden.state(), online.hidden.ready, online.hidden.failed)
	}
	if !strings.Contains(online.hidden.statusMessage(), "ngoại tuyến") {
		t.Fatalf("offline status missing offline reason: %q", online.hidden.statusMessage())
	}
	if !hiddenChat("42") || chatAccess("42") {
		t.Fatal("offline without cached snapshot leaked chat access")
	}

	// Reconnect automatically moves hiddenOffline -> hiddenLoading -> hiddenError on server failure.
	connectionDown.Store(false)
	failServer = true
	if !online.pollHidden(now) {
		t.Fatal("reconnect did not trigger hidden refresh")
	}
	if online.hidden.state() != hiddenLoading || online.hidden.failed {
		t.Fatalf("expected loading state after reconnect, got state=%s failed=%v", online.hidden.state(), online.hidden.failed)
	}
	wg.Wait()
	if !online.pollHidden(now) {
		t.Fatal("pollHidden did not consume error result")
	}
	if online.hidden.state() != hiddenError || !online.hidden.failed || online.hidden.lastErr == nil {
		t.Fatalf("expected error state, got state=%s failed=%v err=%v", online.hidden.state(), online.hidden.failed, online.hidden.lastErr)
	}
	if online.hidden.statusMessage() == "" {
		t.Fatal("error state missing user-visible reason")
	}

	// User triggers Retry from error sheet -> transitions to loading -> ready!
	failServer = false
	hiddenConversations()
	if sheet == nil || len(sheet.rows) == 0 || sheet.rows[0].pick == nil {
		t.Fatal("error sheet missing retry action")
	}
	sheet.rows[0].pick()
	if online.hidden.state() != hiddenLoading || sheet.status != "" {
		t.Fatalf("retry should transition to loading without stale error, got state=%s status=%q", online.hidden.state(), sheet.status)
	}
	wg.Wait()
	if !online.pollHidden(now) {
		t.Fatal("pollHidden did not consume ready result")
	}
	if online.hidden.state() != hiddenReady || !online.hidden.ready || online.hidden.failed {
		t.Fatalf("expected ready state, got state=%s ready=%v failed=%v", online.hidden.state(), online.hidden.ready, online.hidden.failed)
	}
	if !hiddenChat("42") || !hiddenChat("u9007199254740993") || hiddenChat("43") || !chatAccess("43") {
		t.Fatal("ready snapshot did not separate hidden and ordinary chats")
	}

	// 3. Cached snapshot in encrypted archive restores ready state even when starting offline,
	// so ordinary non-hidden UI is NEVER blocked when starting offline with a known snapshot.
	a, err := openArchive(t.TempDir(), "777")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	if err := a.writeSetting(hiddenKey, hiddenSnapshot{
		PIN:     hashHiddenPIN("1234"),
		Threads: map[model.ID]bool{"42": true},
	}); err != nil {
		t.Fatal(err)
	}
	connectionDown.Store(true)
	online = &network{archive: a, ctx: context.Background(), c: c, wg: wg}
	online.initHidden()
	if online.hidden.state() != hiddenReady || !online.hidden.ready || !online.hidden.refreshOffline {
		t.Fatalf("offline init with cache should stay ready, got state=%s ready=%v refreshOffline=%v", online.hidden.state(), online.hidden.ready, online.hidden.refreshOffline)
	}
	if hiddenChat("43") || !chatAccess("43") {
		t.Fatal("ordinary chat blocked during offline startup with valid cache")
	}
	if !hiddenChat("42") || chatAccess("42") {
		t.Fatal("cached hidden chat leaked during offline startup")
	}

	// 4. Corrupt PIN in archive must NOT be trusted as ready.
	if err := a.writeSetting(hiddenKey, hiddenSnapshot{
		PIN:     "not-a-valid-md5",
		Threads: map[model.ID]bool{},
	}); err != nil {
		t.Fatal(err)
	}
	online = &network{archive: a, ctx: context.Background(), c: c, wg: wg}
	online.initHidden()
	if online.hidden.ready || online.hidden.state() != hiddenOffline {
		t.Fatalf("corrupt cached PIN was trusted: state=%s ready=%v", online.hidden.state(), online.hidden.ready)
	}
	if fetchCalls < 2 {
		t.Fatalf("expected at least 2 ListHidden fetches, got %d", fetchCalls)
	}
}

func TestHiddenPINValidationLockoutAnd3MinExpiry(t *testing.T) {
	saveHiddenTestGlobals(t)
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	hiddenNow = func() time.Time { return now }

	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("42", "Kín", 2)
	s.Describe("43", "Thường", 3)
	installGroups(s, 2)
	selected = 0 // hidden thread 42

	online = &network{
		hidden: hiddenState{
			ready: true,
			phase: hiddenReady,
			snapshot: hiddenSnapshot{
				PIN:     hashHiddenPIN("2468"),
				Threads: map[model.ID]bool{"42": true},
			},
		},
	}

	// Reject malformed and 6-digit app-lock PIN inputs.
	for _, bad := range []string{"", "123", "12345", "123456", "24ab"} {
		if ok, msg := online.hidden.verifyPIN(bad, now); ok || msg != "Nhập đúng 4 chữ số" {
			t.Fatalf("verifyPIN(%q) = (%v, %q), want rejected 4-digit check", bad, ok, msg)
		}
	}
	if online.hidden.failures != 0 {
		t.Fatal("format validation should not consume failure attempts")
	}

	// 4 wrong 4-digit attempts -> "Mã PIN không đúng"; 5th -> 30s lockout.
	for i := 1; i <= 4; i++ {
		if ok, msg := online.hidden.verifyPIN("0000", now); ok || msg != "Mã PIN không đúng" {
			t.Fatalf("attempt %d: got (%v, %q)", i, ok, msg)
		}
	}
	if ok, msg := online.hidden.verifyPIN("0000", now); ok || msg != "Thử lại sau 30 giây" {
		t.Fatalf("5th attempt should lock out 30s, got (%v, %q)", ok, msg)
	}
	// Correct PIN rejected during 30s lockout.
	now = now.Add(29 * time.Second)
	if ok, msg := online.hidden.verifyPIN("2468", now); ok || msg != "Thử lại sau giây lát" {
		t.Fatalf("expected lockout at +29s, got (%v, %q)", ok, msg)
	}

	// After 30s lockout expires, valid 4-digit PIN unlocks for exactly 3 minutes.
	now = now.Add(time.Second)
	if ok, msg := online.hidden.verifyPIN("2468", now); !ok || msg != "" {
		t.Fatalf("valid PIN failed after cooldown: (%v, %q)", ok, msg)
	}
	if online.hidden.failures != 0 || !chatAccess("42") || !hiddenChat("42") {
		t.Fatal("valid PIN did not unlock chat while keeping sidebar hidden")
	}

	// Open hidden sheet while unlocked.
	hiddenConversations()
	if sheet == nil || !sheet.hidden {
		t.Fatal("hiddenConversations did not open sheet when unlocked")
	}

	// At 2m59s: still unlocked.
	now = now.Add(3*time.Minute - time.Second)
	if online.pollHidden(now) || !chatAccess("42") || sheet == nil {
		t.Fatal("hidden access expired early at 2m59s")
	}

	// At exact 3m00s: immediately expired and relocked, hidden sheet dismissed, hidden views closed.
	infoOpen = true
	focus = "draft"
	now = now.Add(time.Second)
	if chatAccess("42") {
		t.Fatal("chatAccess remained true at 3m00s")
	}
	if !online.pollHidden(now) {
		t.Fatal("pollHidden did not report relock at 3m00s")
	}
	if !online.hidden.unlockedUntil.IsZero() || sheet != nil || infoOpen || focus != "" {
		t.Fatalf("3-min expiry did not clean hidden views: unlocked=%v sheet=%v info=%v focus=%q", online.hidden.unlockedUntil, sheet, infoOpen, focus)
	}
}

func TestHiddenAppLockImmediateRelockAndSeparation(t *testing.T) {
	saveHiddenTestGlobals(t)
	now := time.Date(2026, 12, 18, 13, 0, 0, 0, time.UTC)
	hiddenNow = func() time.Time { return now }

	// Configure distinct 6-digit local app lock.
	salt := []byte("0123456789abcdef")
	appLockPIN := []byte("654321")
	screenLock = screenLockState{
		prefs: screenLockPrefs{
			Salt:     salt,
			Verifier: pinVerifier(appLockPIN, salt),
			Minutes:  5,
		},
		lastInput: now,
	}

	online = &network{
		hidden: hiddenState{
			ready: true,
			phase: hiddenReady,
			snapshot: hiddenSnapshot{
				PIN:     hashHiddenPIN("1357"),
				Threads: map[model.ID]bool{"42": true},
			},
		},
	}

	// Unlock hidden chats with 4-digit account PIN.
	if ok, _ := online.hidden.verifyPIN("1357", now); !ok || !chatAccess("42") {
		t.Fatal("failed to unlock hidden chat with 4-digit PIN")
	}
	hiddenConversations()
	if sheet == nil || !sheet.hidden {
		t.Fatal("expected hidden conversations sheet")
	}

	// Engaging 6-digit app lock MUST immediately relock hidden chats and dismiss hidden sheet.
	screenLock.start("unlock")
	if !screenLock.open() {
		t.Fatal("app lock did not open")
	}
	if !online.hidden.unlockedUntil.IsZero() || chatAccess("42") || sheet != nil {
		t.Fatalf("app lock did not immediately relock hidden chats: unlocked=%v access=%v sheet=%v", online.hidden.unlockedUntil, chatAccess("42"), sheet)
	}

	// Unlocking the 6-digit app lock MUST NOT re-unlock hidden chats.
	screenLock.digits = append([]byte(nil), appLockPIN...)
	screenLock.submit()
	if screenLock.open() {
		t.Fatal("valid 6-digit app lock PIN did not unlock app")
	}
	if chatAccess("42") {
		t.Fatal("unlocking 6-digit app lock leaked 4-digit hidden chat access")
	}
	// Entering the 6-digit app lock PIN into hidden PIN verifier is rejected.
	if ok, msg := online.hidden.verifyPIN("654321", now); ok || msg != "Nhập đúng 4 chữ số" {
		t.Fatalf("6-digit app lock PIN was not rejected by 4-digit hidden PIN check: (%v, %q)", ok, msg)
	}
}

func TestHiddenMaskedPINEntryDisablesClipboardCopy(t *testing.T) {
	saveHiddenTestGlobals(t)
	var accepted string
	hiddenPIN("Mở hội thoại ẩn", nil, func(pin string) { accepted = pin })
	if sheet == nil || !sheet.secret || !sheet.hidden {
		t.Fatal("hiddenPIN did not create secret hidden sheet")
	}

	// Reject non-digits and enforce strict 4-digit max length (cannot type 6-digit app lock PIN).
	sheet.typeText("ab")
	if sheet.input != "" {
		t.Fatalf("secret PIN accepted non-digits: %q", sheet.input)
	}
	sheet.typeText("123456")
	if sheet.input != "" {
		t.Fatalf("secret PIN accepted >4 digits in one insert: %q", sheet.input)
	}
	sheet.typeText("1234")
	sheet.typeText("5")
	if sheet.input != "1234" {
		t.Fatalf("expected 4-digit input '1234', got %q", sheet.input)
	}

	// Display must be masked with bullets, never plaintext digits.
	if masked := sheet.entryPart(0, 4); masked != "●●●●" || strings.Contains(masked, "1") {
		t.Fatalf("PIN was not masked: %q", masked)
	}

	// Clipboard copy (Ctrl+C), cut (Ctrl+X), undo (Ctrl+Z), redo (Ctrl+Y) MUST be disabled!
	// If Ctrl+C/X were allowed here, copyText would invoke nil SDL api or set toast / cut input.
	sheet.keyMods('a', true, false)
	sheet.keyMods('c', true, false)
	sheet.keyMods('x', true, false)
	sheet.keyMods('z', true, false)
	sheet.keyMods('y', true, false)
	if sheet.input != "1234" || toast != "" {
		t.Fatalf("clipboard copy/cut/undo was not disabled on secret PIN sheet: input=%q toast=%q", sheet.input, toast)
	}
	if len(sheet.entry.undo) != 0 || len(sheet.entry.redo) != 0 {
		t.Fatal("secret PIN retained undo/redo history")
	}

	// Submitting valid 4-digit PIN invokes callback.
	sheet.commit()
	if accepted != "1234" {
		t.Fatalf("expected accepted PIN '1234', got %q", accepted)
	}

	// Dismissing secret sheet wipes input and editor memory.
	d := sheet
	dismissSheet()
	if d.input != "" || d.entry.text != "" {
		t.Fatalf("dismissSheet did not wipe secret PIN input: %q %q", d.input, d.entry.text)
	}
}

func TestHiddenNoLeakInListSearchForwardAndAlerts(t *testing.T) {
	saveHiddenTestGlobals(t)
	now := time.Date(2026, 12, 18, 14, 0, 0, 0, time.UTC)
	hiddenNow = func() time.Time { return now }

	s := inbox.NewPrivate()
	defer s.Close()
	live = true
	s.Describe("42", "Hội thoại bí mật", 2)
	s.Describe("43", "Nhóm công khai", 5)
	s.DescribeFriend("77", "Bạn bí mật", "")
	s.DescribeFriend("88", "Bạn công khai", "")
	s.Add(event.GroupMessage{GroupID: "42", Message: model.Message{MsgID: "1", Content: "bí mật", MsgType: model.MsgTypeText}})
	s.Add(event.GroupMessage{GroupID: "43", Message: model.Message{MsgID: "2", Content: "công khai", MsgType: model.MsgTypeText}})
	installGroups(s, 4)

	online = &network{
		hidden: hiddenState{
			ready: true,
			phase: hiddenReady,
			snapshot: hiddenSnapshot{
				PIN:     hashHiddenPIN("1234"),
				Threads: map[model.ID]bool{"42": true, "u77": true},
			},
		},
	}

	// Check both locked and unlocked states: hidden chats MUST NEVER leak into list, forward chooser, or alerts.
	for _, unlocked := range []bool{false, true} {
		if unlocked {
			online.hidden.unlockedUntil = now.Add(3 * time.Minute)
		} else {
			online.hidden.unlockedUntil = time.Time{}
		}
		groups.filter()
		for _, idx := range groups.visible() {
			id := groups.rows[idx].ID
			if id == "42" || id == "u77" {
				t.Fatalf("hidden chat %s leaked into sidebar list (unlocked=%v)", id, unlocked)
			}
		}
		if len(groups.visible()) != 2 {
			t.Fatalf("expected 2 ordinary chats visible, got %d", len(groups.visible()))
		}

		// Even a short list uses the share dialog. Hidden chats must stay
		// absent from both the recent list and the searchable index.
		selected = 1 // group 43
		forwardMenu(inbox.Message{ID: "2", Text: "chuyển tiếp"}, 300, 300)
		p := requireForwardDialog(t)
		if len(p.matches) != 1 || len(p.recipients) != 2 || p.matches[0] != "43" || p.recipients["u88"].name != "Bạn công khai" {
			t.Fatalf("forward dialog leaked hidden chats or missed ordinary chat (unlocked=%v): %+v", unlocked, p.matches)
		}
		for _, tab := range []int{0, 1, 2} {
			p.tab = tab
			p.filter()
			for _, id := range p.matches {
				if id == "42" || id == "u77" {
					t.Fatalf("hidden thread on tab %d", tab)
				}
			}
		}
		p.query = "bí mật"
		p.filter()
		if len(p.matches) != 0 {
			t.Fatal("hidden thread leaked into share search")
		}
		dismissSheet()

		// Unread nav summary and desktop alerts must exclude hidden chats.
		var u unreadState
		u.addIncoming("42", 5)
		u.addIncoming("u77", 3)
		u.addIncoming("43", 1)
		sum := u.navSummary(hiddenChat, nil)
		if sum.RealMessages != 1 || sum.UnreadThreads != 1 {
			t.Fatalf("unread nav summary leaked hidden chats (unlocked=%v): %+v", unlocked, sum)
		}
		if os.Getenv("TEST_GPU") == "1" {
			func() {
				runtime.LockOSThread()
				defer runtime.UnlockOSThread()
				oldW, oldH := W, H
				W, H = 960, 640
				initSDL(true)
				defer func() {
					shutdown()
					W, H = oldW, oldH
				}()
				a := &desktopAlerts{incoming: make(chan model.ID, 4)}
				a.incoming <- "42"
				a.incoming <- "u77"
				a.tick(online)
				if a.current != "" {
					t.Fatalf("desktop alert surfaced for hidden chat %q (unlocked=%v)", a.current, unlocked)
				}
				if a.title != "(1) Zalo" {
					t.Fatalf("window title leaked hidden unread count: got %q want '(1) Zalo'", a.title)
				}
			}()
		}
	}
}

func TestHiddenCoreCRUDAndCrossDeviceSync(t *testing.T) {
	saveHiddenTestGlobals(t)
	now := time.Date(2026, 12, 18, 15, 0, 0, 0, time.UTC)
	hiddenNow = func() time.Time { return now }

	serverPIN := hashHiddenPIN("1111")
	var routes []string
	c := newHiddenTestClient(t, func(r *http.Request) (*http.Response, error) {
		routes = append(routes, r.Method+" "+r.URL.Path)
		switch r.URL.Path {
		case "/api/hiddenconvers/get-all":
			body := `{"error_code":0,"data":{"pin":"` + serverPIN + `","threads":[{"thread_id":"42","is_group":true}]}}`
			return &http.Response{StatusCode: 200, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader(body))}, nil
		case "/api/hiddenconvers/update-pin":
			serverPIN = hashHiddenPIN("2222")
			return &http.Response{StatusCode: 200, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader(`{"error_code":0,"data":{}}`))}, nil
		case "/api/hiddenconvers/add-remove":
			return &http.Response{StatusCode: 200, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader(`{"error_code":0,"data":{}}`))}, nil
		case "/api/hiddenconvers/reset":
			serverPIN = ""
			return &http.Response{StatusCode: 200, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader(`{"error_code":0,"data":{}}`))}, nil
		default:
			t.Errorf("unexpected route %s", r.URL.Path)
			return &http.Response{StatusCode: 404, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader(`{}`))}, nil
		}
	})

	s := inbox.NewPrivate()
	defer s.Close()
	live = true
	s.Describe("42", "Nhóm kín", 2)
	s.Describe("43", "Nhóm thường", 3)
	s.DescribeFriend("77", "Lan", "")
	installGroups(s, 3)

	wg := &sync.WaitGroup{}
	online = &network{ctx: context.Background(), c: c, wg: wg}
	online.initHidden()
	wg.Wait()
	if !online.pollHidden(now) || online.hidden.state() != hiddenReady || !hiddenChat("42") {
		t.Fatal("initial ListHidden failed")
	}

	// 1. Change PIN via createHiddenPIN (UpdateHiddenPIN) — MUST stay unlocked for 3 minutes after ACK!
	doneBack := false
	createHiddenPIN(func() { doneBack = true })
	sheet.typeText("2222")
	sheet.commit()
	// Mismatch rejected on confirm step.
	sheet.typeText("9999")
	sheet.commit()
	if sheet.status != "Hai mã PIN khác nhau" || sheet.input != "" {
		t.Fatalf("mismatched confirmation not rejected cleanly: status=%q input=%q", sheet.status, sheet.input)
	}
	sheet.typeText("2222")
	sheet.commit()
	if modalAction == nil {
		t.Fatal("UpdateHiddenPIN skipped confirmation")
	}
	modalAction()
	modalAction = nil
	wg.Wait()
	if !sheet.poll() {
		t.Fatal("UpdateHiddenPIN sheet did not settle")
	}
	if !doneBack || online.hidden.snapshot.PIN != hashHiddenPIN("2222") {
		t.Fatalf("PIN change did not apply: done=%v pin=%q", doneBack, online.hidden.snapshot.PIN)
	}
	if !chatAccess("42") || !online.hidden.unlocked(now) {
		t.Fatal("PIN creation/change immediately wiped the 3-minute unlock window")
	}

	// 2. Hide ordinary direct conversation u77 via changeHidden (AddRemoveHidden).
	d := newSheet("Ẩn", nil)
	changeHidden(d, "u77", "Lan", true, func() {})
	if modalAction == nil {
		t.Fatal("hide skipped confirmation")
	}
	modalAction()
	modalAction = nil
	wg.Wait()
	if !d.poll() {
		t.Fatal("hide sheet did not settle")
	}
	if !hiddenChat("u77") || chatAccess("u77") {
		t.Fatal("hiding u77 did not hide and relock")
	}

	// 3. Stale PIN mismatch on server aborts AddRemoveHidden without mutating local state.
	online.hidden.snapshot.PIN = hashHiddenPIN("9999") // local stale PIN != serverPIN ("2222")
	d = newSheet("Bỏ ẩn", nil)
	changeHidden(d, "u77", "Lan", false, func() {})
	modalAction()
	modalAction = nil
	wg.Wait()
	if !d.poll() || d.status == "" || !hiddenChat("u77") {
		t.Fatal("stale PIN mismatch did not abort unhide")
	}
	online.hidden.snapshot.PIN = hashHiddenPIN("2222")

	// 4. Cross-device hide/unhide/PIN change via applyHiddenControlEvent and pollHidden.
	online.hidden.unlockedUntil = now.Add(3 * time.Minute)
	if !online.applyHiddenControlEvent("add_remove", []model.HiddenConv{{ThreadID: "43", IsGroup: 1}}, []model.HiddenConv{{ThreadID: "77", IsGroup: 0}}, "") {
		t.Fatal("cross-device add_remove failed")
	}
	if !hiddenChat("43") || hiddenChat("u77") {
		t.Fatalf("cross-device hide/unhide mismatch: hidden(43)=%v hidden(u77)=%v", hiddenChat("43"), hiddenChat("u77"))
	}
	// Cross-device PIN change MUST immediately relock.
	if !online.applyHiddenControlEvent("change_pin", nil, nil, hashHiddenPIN("3333")) {
		t.Fatal("cross-device change_pin failed")
	}
	if !online.hidden.unlockedUntil.IsZero() || chatAccess("42") {
		t.Fatal("cross-device PIN change did not immediately relock")
	}

	// 5. ResetHidden via resetHiddenPIN (CORE-0171).
	d = newSheet("Hội thoại ẩn", nil)
	resetDone := false
	resetHiddenPIN(d, func() { resetDone = true })
	if modalAction == nil {
		t.Fatal("ResetHidden skipped confirmation")
	}
	modalAction()
	modalAction = nil
	wg.Wait()
	if !d.poll() {
		t.Fatal("ResetHidden sheet did not settle")
	}
	if !resetDone || online.hidden.snapshot.PIN != "" || hiddenChat("42") || hiddenChat("43") {
		t.Fatalf("ResetHidden did not clear PIN and hidden threads: done=%v pin=%q hidden42=%v", resetDone, online.hidden.snapshot.PIN, hiddenChat("42"))
	}

	// Verify all 4 ConvService hidden endpoints were exercised cleanly.
	seen := map[string]bool{}
	for _, rt := range routes {
		seen[rt] = true
	}
	for _, want := range []string{
		"GET /api/hiddenconvers/get-all",
		"GET /api/hiddenconvers/update-pin",
		"POST /api/hiddenconvers/add-remove",
		"GET /api/hiddenconvers/reset",
	} {
		if !seen[want] {
			t.Fatalf("missing expected hidden route %s in %v", want, routes)
		}
	}
}
