package desktop

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

const testMuteSessionKey = "MDEyMzQ1Njc4OWFiY2RlZg=="

func decryptTestSessionParams(t *testing.T, req *http.Request) map[string]any {
	t.Helper()
	if err := req.ParseForm(); err != nil {
		t.Fatalf("parse form: %v", err)
	}
	encoded := req.Form.Get("params")
	if encoded == "" {
		t.Fatal("missing params form field")
	}
	key, err := base64.StdEncoding.DecodeString(testMuteSessionKey)
	if err != nil {
		t.Fatalf("decode key: %v", err)
	}
	ct, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatalf("decode ciphertext: %v", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatalf("aes cipher: %v", err)
	}
	if len(ct) == 0 || len(ct)%aes.BlockSize != 0 {
		t.Fatalf("bad ciphertext len %d", len(ct))
	}
	plain := make([]byte, len(ct))
	cipher.NewCBCDecrypter(block, make([]byte, aes.BlockSize)).CryptBlocks(plain, ct)
	pad := int(plain[len(plain)-1])
	if pad <= 0 || pad > aes.BlockSize || pad > len(plain) {
		t.Fatalf("bad pkcs7 padding %d", pad)
	}
	plain = plain[:len(plain)-pad]
	var out map[string]any
	if err := json.Unmarshal(plain, &out); err != nil {
		t.Fatalf("unmarshal decrypted params %q: %v", string(plain), err)
	}
	return out
}

func newTestMuteClient(t *testing.T, handler func(req *http.Request) (*http.Response, error)) *zalo.Client {
	t.Helper()
	snap := zalo.SessionSnapshot{
		Version:    1,
		SelfID:     "777",
		DecryptKey: testMuteSessionKey,
		ServiceDomains: map[string]string{
			"profile": "https://mock.invalid",
			"chat":    "https://mock.invalid",
			"group":   "https://mock.invalid",
		},
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("marshal snapshot: %v", err)
	}
	path := filepath.Join(t.TempDir(), "mute-session.json")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatalf("write session: %v", err)
	}
	client, err := zalo.NewClient(zalo.Config{
		SessionFile: path,
		HTTPClient:  &http.Client{Transport: fakeTransport(handler)},
	})
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	t.Cleanup(func() { client.Close() })
	return client
}

func muteMockJSONResponse(req *http.Request, status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Request:    req,
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func setupMuteAlertFixture(t *testing.T, rows []inbox.Row, names []string) func() {
	t.Helper()
	oldGroups := groups
	oldPeople := people
	oldSelected := selected
	oldOnline := online
	oldLocal := local
	oldLive := live
	oldWin := win
	oldFlash := flashWindow
	oldSound := alertSound
	oldLock := screenLock
	oldCall := activeCall
	oldSheet := sheet
	oldModal := modalTitle
	oldSocial := social
	oldCrop := crop
	oldMenu := menuItems
	oldInfo := infoOpen
	oldW, oldH := W, H
	oldOff, oldHov, oldQ, oldU := offset, hovering, query, unread
	oldFind := searchInChat
	oldFilter := filter
	oldToast := toast
	oldGetFlags := api.GetWindowFlags
	oldSetTitle := api.SetWindowTitle

	g := &groupView{
		rows:     append([]inbox.Row(nil), rows...),
		order:    make([]int, len(rows)),
		personal: &organizer{Labels: map[model.ID]string{}, Polls: map[model.ID][]model.Poll{}},
	}
	p := make([]thread, len(rows))
	for i := range rows {
		g.order[i] = i
		name := "Chat"
		if i < len(names) {
			name = names[i]
		}
		p[i] = thread{name: name}
	}
	groups = g
	people = p
	selected = 0
	local = nil
	live = true
	screenLock = screenLockState{}
	activeCall = nil
	sheet = nil
	modalTitle = ""
	social = nil
	crop = nil
	menuItems = nil
	infoOpen = false
	searchInChat = false
	filter = false
	toast = ""

	var once sync.Once
	cleanup := func() {
		once.Do(func() {
			groups = oldGroups
			people = oldPeople
			selected = oldSelected
			online = oldOnline
			local = oldLocal
			live = oldLive
			win = oldWin
			flashWindow = oldFlash
			alertSound = oldSound
			screenLock = oldLock
			activeCall = oldCall
			sheet = oldSheet
			modalTitle = oldModal
			social = oldSocial
			crop = oldCrop
			menuItems = oldMenu
			infoOpen = oldInfo
			W, H = oldW, oldH
			offset, hovering, query, unread = oldOff, oldHov, oldQ, oldU
			searchInChat = oldFind
			filter = oldFilter
			toast = oldToast
			api.GetWindowFlags = oldGetFlags
			api.SetWindowTitle = oldSetTitle
		})
	}
	t.Cleanup(cleanup)
	return cleanup
}

func TestMuteStartupLoadStates(t *testing.T) {
	cleanup := setupMuteAlertFixture(t,
		[]inbox.Row{
			{ID: "u42", Direct: true},
			{ID: "88"},
			{ID: "99"},
		},
		[]string{"An", "Nhóm Dev", "Nhóm Cũ"},
	)
	defer cleanup()

	var stage atomic.Int32
	client := newTestMuteClient(t, func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != "/api/social/profile/getmute" {
			return nil, errors.New("unexpected path: " + req.URL.Path)
		}
		switch stage.Load() {
		case 0:
			return nil, errors.New("network unreachable")
		case 1:
			// Malformed / missing required list keys.
			return muteMockJSONResponse(req, 200, `{"error_code":0,"data":{}}`), nil
		case 2:
			// Valid empty list.
			return muteMockJSONResponse(req, 200, `{"error_code":0,"data":{"chatEntries":[],"groupChatEntries":[]}}`), nil
		case 3:
			// Loaded with indefinite direct, clock-skewed timed group (remaining = 3600 - 600 = 3000s),
			// millisecond timestamps, and an already-expired group.
			return muteMockJSONResponse(req, 200, `{"error_code":0,"data":{"chatEntries":[{"id":"42","duration":-1}],"groupChatEntries":[{"id":"g88","duration":3600,"startTime":100000,"systemTime":2000000000000,"currentTime":2000000600000},{"id":99,"duration":60,"startTime":100}]}}`), nil
		default:
			// Subsequent server error after loaded.
			return muteMockJSONResponse(req, 200, `{"error_code":500,"error_message":"server down"}`), nil
		}
	})

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var wg sync.WaitGroup
	n := &network{ctx: ctx, c: client, wg: &wg}

	// 1. Not loaded initially.
	if n.muteStatus() != muteStatusNotLoaded || n.muteLoaded() || n.muteLoadError() != nil {
		t.Fatalf("initial status=%v loaded=%v err=%v", n.muteStatus(), n.muteLoaded(), n.muteLoadError())
	}

	// 2. Startup network error -> muteStatusError, not loaded.
	stage.Store(0)
	n.refreshMutes()
	wg.Wait()
	if !n.tickMutes() {
		t.Fatal("expected tickMutes to report error transition")
	}
	if n.muteStatus() != muteStatusError || n.muteLoaded() || n.muteLoadError() == nil {
		t.Fatalf("after error: status=%v loaded=%v err=%v", n.muteStatus(), n.muteLoaded(), n.muteLoadError())
	}

	// 3. Invalid payload -> muteStatusError.
	stage.Store(1)
	n.refreshMutes()
	wg.Wait()
	if !n.tickMutes() || n.muteStatus() != muteStatusError || n.muteLoadError() == nil {
		t.Fatalf("after invalid payload: status=%v err=%v", n.muteStatus(), n.muteLoadError())
	}

	// 4. Valid empty list -> muteStatusEmpty, loaded=true, err=nil.
	stage.Store(2)
	n.refreshMutes()
	wg.Wait()
	if !n.tickMutes() {
		t.Fatal("expected tickMutes on empty load")
	}
	if n.muteStatus() != muteStatusEmpty || !n.muteLoaded() || n.muteLoadError() != nil || len(n.mutes) != 0 {
		t.Fatalf("after empty: status=%v loaded=%v err=%v mutes=%v", n.muteStatus(), n.muteLoaded(), n.muteLoadError(), n.mutes)
	}

	// 5. Valid non-empty list -> muteStatusLoaded, clock-skew calculated accurately, expired skipped.
	stage.Store(3)
	before := time.Now().Unix()
	n.refreshMutes()
	wg.Wait()
	if !n.tickMutes() {
		t.Fatal("expected tickMutes on loaded snapshot")
	}
	after := time.Now().Unix()
	if n.muteStatus() != muteStatusLoaded || !n.muteLoaded() || n.muteLoadError() != nil {
		t.Fatalf("after loaded: status=%v loaded=%v err=%v", n.muteStatus(), n.muteLoaded(), n.muteLoadError())
	}
	if n.mutes["u42"] != -1 {
		t.Fatalf("expected u42 indefinite mute, got %d", n.mutes["u42"])
	}
	if got := n.mutes["88"]; got < before+3000 || got > after+3000 {
		t.Fatalf("expected clock-skewed remaining ~3000s, got %d (window %d..%d)", got, before+3000, after+3000)
	}
	if n.isMuted("99") {
		t.Fatal("expired entry 99 should not be muted")
	}
	if !groups.rows[0].Muted || !groups.rows[1].Muted || groups.rows[2].Muted {
		t.Fatalf("row Muted flags mismatch: %+v", groups.rows)
	}

	// 6. Later GetMute server error MUST preserve previously loaded mutes (never wipe!).
	stage.Store(4)
	n.refreshMutes()
	wg.Wait()
	if !n.tickMutes() {
		t.Fatal("expected tickMutes on refresh error")
	}
	if n.muteStatus() != muteStatusError || !n.muteLoaded() || n.muteLoadError() == nil {
		t.Fatalf("after refresh error: status=%v loaded=%v err=%v", n.muteStatus(), n.muteLoaded(), n.muteLoadError())
	}
	if !n.isMuted("u42") || !n.isMuted("88") || !groups.rows[0].Muted || !groups.rows[1].Muted {
		t.Fatal("refresh error wiped previously loaded mute state")
	}
}

func TestMuteDurationsAndSetMuteWirePayload(t *testing.T) {
	cleanup := setupMuteAlertFixture(t,
		[]inbox.Row{{ID: "u42", Direct: true}, {ID: "88"}},
		[]string{"An", "Nhóm Dev"},
	)
	defer cleanup()

	var mu sync.Mutex
	var calls []map[string]any
	client := newTestMuteClient(t, func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != "/api/social/profile/setmute" {
			return nil, errors.New("unexpected route: " + req.URL.Path)
		}
		payload := decryptTestSessionParams(t, req)
		mu.Lock()
		calls = append(calls, payload)
		mu.Unlock()
		return muteMockJSONResponse(req, 200, `{"error_code":0,"data":{}}`), nil
	})

	morningSecs := untilMorning(time.Date(2026, 12, 17, 22, 0, 0, 0, time.Local))
	cases := []struct {
		name         string
		op           operation
		wantToID     string
		wantMuteType float64
		wantAction   float64
		wantDuration float64
	}{
		{
			name:         "1h group mute",
			op:           operation{action: "mute", id: "88", direct: false, duration: 3600},
			wantToID:     "88",
			wantMuteType: 2,
			wantAction:   1,
			wantDuration: 3600,
		},
		{
			name:         "4h direct mute",
			op:           operation{action: "mute", id: "u42", direct: true, duration: 14400},
			wantToID:     "42",
			wantMuteType: 1,
			wantAction:   1,
			wantDuration: 14400,
		},
		{
			name:         "until 8am group mute",
			op:           operation{action: "mute", id: "g88", direct: false, duration: morningSecs},
			wantToID:     "88",
			wantMuteType: 2,
			wantAction:   1,
			wantDuration: float64(morningSecs),
		},
		{
			name:         "indefinite direct mute",
			op:           operation{action: "mute", id: "u42", direct: true, duration: -1},
			wantToID:     "42",
			wantMuteType: 1,
			wantAction:   1,
			wantDuration: -1,
		},
		{
			name:         "unmute group",
			op:           operation{action: "unmute", id: "88", direct: false, duration: 0},
			wantToID:     "88",
			wantMuteType: 2,
			wantAction:   3,
			wantDuration: -1,
		},
	}

	for i, tc := range cases {
		op := tc.op
		before := time.Now().Unix()
		if err := changeMute(t.Context(), client, &op); err != nil {
			t.Fatalf("%s: changeMute failed: %v", tc.name, err)
		}
		after := time.Now().Unix()
		if tc.op.action == "unmute" && op.until != 0 {
			t.Fatalf("%s: expected unmute op.until=0, got %d", tc.name, op.until)
		}
		if tc.op.action == "mute" && tc.op.duration == -1 && op.until != -1 {
			t.Fatalf("%s: expected indefinite op.until=-1, got %d", tc.name, op.until)
		}
		if tc.op.action == "mute" && tc.op.duration > 0 && (op.until < before+tc.op.duration || op.until > after+tc.op.duration) {
			t.Fatalf("%s: unexpected timed op.until=%d", tc.name, op.until)
		}

		mu.Lock()
		got := calls[i]
		mu.Unlock()
		if got["toid"] != tc.wantToID || got["muteType"] != tc.wantMuteType || got["action"] != tc.wantAction || got["duration"] != tc.wantDuration {
			t.Fatalf("%s: wire payload mismatch: got=%v want toid=%s muteType=%v action=%v duration=%v",
				tc.name, got, tc.wantToID, tc.wantMuteType, tc.wantAction, tc.wantDuration)
		}
	}

	// Invalid requests must fail before hitting transport.
	beforeCalls := len(calls)
	badOps := []operation{
		{action: "mute", id: "", duration: 3600},
		{action: "mute", id: "0", duration: 3600},
		{action: "mute", id: "u0", direct: true, duration: 3600},
		{action: "mute", id: "88", duration: 0},
		{action: "mute", id: "88", duration: -2},
	}
	for _, op := range badOps {
		if err := changeMute(t.Context(), client, &op); err == nil {
			t.Fatalf("expected validation error for %+v", op)
		}
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := changeMute(canceled, client, &operation{action: "mute", id: "88", duration: 3600}); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if len(calls) != beforeCalls {
		t.Fatalf("invalid/canceled operations sent %d unexpected HTTP calls", len(calls)-beforeCalls)
	}
}

func TestMuteUntilMorningTimezoneEdgeCases(t *testing.T) {
	vn := time.FixedZone("Asia/Ho_Chi_Minh", 7*3600)
	usMinus5 := time.FixedZone("Fixed-05", -5*3600)

	cases := []struct {
		name     string
		now      time.Time
		wantAt   time.Time
		wantSecs int64
	}{
		{
			name:     "midnight same day 8am",
			now:      time.Date(2026, 12, 17, 0, 0, 0, 0, vn),
			wantAt:   time.Date(2026, 12, 17, 8, 0, 0, 0, vn),
			wantSecs: 8 * 3600,
		},
		{
			name:     "2:30am before 8am stays same day",
			now:      time.Date(2026, 12, 17, 2, 30, 0, 0, vn),
			wantAt:   time.Date(2026, 12, 17, 8, 0, 0, 0, vn),
			wantSecs: 5*3600 + 30*60,
		},
		{
			name:     "7:59:59 before 8am is 1 second",
			now:      time.Date(2026, 12, 17, 7, 59, 59, 0, vn),
			wantAt:   time.Date(2026, 12, 17, 8, 0, 0, 0, vn),
			wantSecs: 1,
		},
		{
			name:     "7:59:59.500 sub-second before 8am stays same day",
			now:      time.Date(2026, 12, 17, 7, 59, 59, 500_000_000, vn),
			wantAt:   time.Date(2026, 12, 17, 8, 0, 0, 0, vn),
			wantSecs: 1,
		},
		{
			name:     "exact 8:00:00 rolls to next morning",
			now:      time.Date(2026, 12, 17, 8, 0, 0, 0, vn),
			wantAt:   time.Date(2026, 12, 18, 8, 0, 0, 0, vn),
			wantSecs: 24 * 3600,
		},
		{
			name:     "8:00:00.001 after 8am rolls to next morning",
			now:      time.Date(2026, 12, 17, 8, 0, 0, 1_000_000, vn),
			wantAt:   time.Date(2026, 12, 18, 8, 0, 0, 0, vn),
			wantSecs: 24 * 3600,
		},
		{
			name:     "8:00:01 after 8am rolls to next morning",
			now:      time.Date(2026, 12, 17, 8, 0, 1, 0, vn),
			wantAt:   time.Date(2026, 12, 18, 8, 0, 0, 0, vn),
			wantSecs: 24*3600 - 1,
		},
		{
			name:     "23:45 rolls across year end",
			now:      time.Date(2026, 12, 31, 23, 45, 0, 0, vn),
			wantAt:   time.Date(2027, 1, 1, 8, 0, 0, 0, vn),
			wantSecs: 8*3600 + 15*60,
		},
		{
			name:     "leap year Feb 28 night -> Feb 29 8am",
			now:      time.Date(2024, 2, 28, 22, 0, 0, 0, vn),
			wantAt:   time.Date(2024, 2, 29, 8, 0, 0, 0, vn),
			wantSecs: 10 * 3600,
		},
		{
			name:     "non-leap year Feb 28 night -> Mar 1 8am",
			now:      time.Date(2026, 2, 28, 22, 0, 0, 0, vn),
			wantAt:   time.Date(2026, 3, 1, 8, 0, 0, 0, vn),
			wantSecs: 10 * 3600,
		},
		{
			name:     "negative UTC offset preserves local 8am not UTC 8am",
			now:      time.Date(2026, 6, 15, 6, 0, 0, 0, usMinus5),
			wantAt:   time.Date(2026, 6, 15, 8, 0, 0, 0, usMinus5),
			wantSecs: 2 * 3600,
		},
	}

	for _, tc := range cases {
		gotAt := nextMorningTime(tc.now)
		if !gotAt.Equal(tc.wantAt) || gotAt.Location() != tc.now.Location() {
			t.Fatalf("%s: nextMorningTime=%v want=%v", tc.name, gotAt, tc.wantAt)
		}
		gotSecs := untilMorning(tc.now)
		if gotSecs != tc.wantSecs {
			t.Fatalf("%s: untilMorning=%d want=%d", tc.name, gotSecs, tc.wantSecs)
		}
	}

	// Verify global snoozeChoices at 2:30 AM gives TODAY 8:00 AM (not tomorrow 8:00 AM).
	early := time.Date(2026, 12, 17, 2, 30, 0, 0, vn)
	choices := snoozeChoices(early)
	if len(choices) != 3 {
		t.Fatalf("expected 3 snooze choices, got %d", len(choices))
	}
	if !choices[0].end.Equal(early.Add(time.Hour)) ||
		!choices[1].end.Equal(early.Add(4*time.Hour)) ||
		!choices[2].end.Equal(time.Date(2026, 12, 17, 8, 0, 0, 0, vn)) {
		t.Fatalf("unexpected snooze choices at 2:30am: %+v", choices)
	}
	evening := time.Date(2026, 12, 17, 21, 0, 0, 0, vn)
	eveningChoices := snoozeChoices(evening)
	if !eveningChoices[2].end.Equal(time.Date(2026, 12, 18, 8, 0, 0, 0, vn)) {
		t.Fatalf("unexpected evening 8am snooze choice: %+v", eveningChoices[2])
	}

	// Verify DST transitions if tzdata is present on the host.
	if ny, err := time.LoadLocation("America/New_York"); err == nil {
		// Spring forward: 2026-03-08 02:00 jumps to 03:00 -> 01:30 EST to 08:00 EDT is 5.5h.
		springBefore := time.Date(2026, 3, 8, 1, 30, 0, 0, ny)
		if got := untilMorning(springBefore); got != 5*3600+30*60 {
			t.Fatalf("DST spring-forward same day: got %d want %d", got, 5*3600+30*60)
		}
		springPrev8 := time.Date(2026, 3, 7, 8, 0, 0, 0, ny)
		if got := untilMorning(springPrev8); got != 23*3600 {
			t.Fatalf("DST spring-forward 8am->8am: got %d want %d", got, 23*3600)
		}
		// Fall back: 2026-11-01 02:00 repeats -> 00:30 EDT to 08:00 EST is 8.5h.
		fallBefore := time.Date(2026, 11, 1, 0, 30, 0, 0, ny)
		if got := untilMorning(fallBefore); got != 8*3600+30*60 {
			t.Fatalf("DST fall-back same day: got %d want %d", got, 8*3600+30*60)
		}
		fallPrev8 := time.Date(2026, 10, 31, 8, 0, 0, 0, ny)
		if got := untilMorning(fallPrev8); got != 25*3600 {
			t.Fatalf("DST fall-back 8am->8am: got %d want %d", got, 25*3600)
		}
	}
}

func TestMuteExpiryAndDueScheduling(t *testing.T) {
	cleanup := setupMuteAlertFixture(t,
		[]inbox.Row{{ID: "u1", Direct: true}, {ID: "10"}, {ID: "20"}, {ID: "30"}},
		[]string{"Indef", "Short", "Medium", "Long"},
	)
	defer cleanup()

	base := int64(1_700_000_000)
	n := &network{muteResults: make(chan muteSnapshot, 1)}
	n.muteResults <- muteSnapshot{
		entries: map[model.ID]int64{
			"u1": -1,
			"10": base + 60,
			"20": base + 300,
			"30": base + 3600,
		},
	}
	if !n.tickMutesAt(base) {
		t.Fatal("initial load did not change state")
	}
	if n.muteDue != base+60 || n.muteStatus() != muteStatusLoaded {
		t.Fatalf("due=%d status=%v", n.muteDue, n.muteStatus())
	}

	// One second before expiry: still muted.
	if !n.isMutedAt("10", base+59) || n.tickMutesAt(base+59) {
		t.Fatal("expired too early at base+59")
	}

	// Exact boundary base+60: expires immediately even before tick, and tick advances muteDue.
	if n.isMutedAt("10", base+60) {
		t.Fatal("isMutedAt must treat until==now as expired")
	}
	if !n.tickMutesAt(base + 60) {
		t.Fatal("expected tickMutesAt to report expiry at base+60")
	}
	if groups.rows[1].Muted || !groups.rows[0].Muted || !groups.rows[2].Muted || !groups.rows[3].Muted {
		t.Fatalf("unexpected row flags at base+60: %+v", groups.rows)
	}
	if n.muteDue != base+300 {
		t.Fatalf("expected next due=%d got %d", base+300, n.muteDue)
	}

	// Expire both 20 and 30 in a jump to base+4000; indefinite u1 stays muted.
	if !n.tickMutesAt(base + 4000) {
		t.Fatal("expected tickMutesAt to expire remaining timed mutes")
	}
	if !n.isMutedAt("u1", base+4000) || n.isMutedAt("20", base+4000) || n.isMutedAt("30", base+4000) {
		t.Fatal("indefinite mute should persist while timed mutes expire")
	}
	if n.muteDue != 0 || n.muteStatus() != muteStatusLoaded {
		t.Fatalf("expected due=0 status=loaded, got due=%d status=%v", n.muteDue, n.muteStatus())
	}

	// Unmuting the last indefinite chat transitions status to muteStatusEmpty.
	n.finishMuteAt(operation{action: "unmute", id: "u1", direct: true}, base+4001)
	if n.muteStatus() != muteStatusEmpty || len(n.mutes) != 0 || groups.rows[0].Muted {
		t.Fatalf("expected empty status after final unmute, got status=%v mutes=%v", n.muteStatus(), n.mutes)
	}

	// Verify sampleDB timed vs indefinite mute expiry too.
	db, err := openSample(filepath.Join(t.TempDir(), "sample-mute.db"))
	if err != nil {
		t.Fatalf("openSample: %v", err)
	}
	defer db.Close()
	if err := db.setMute(0, -2); err == nil {
		t.Fatal("expected invalid duration error in sampleDB")
	}
	if err := db.setMute(0, 60); err != nil {
		t.Fatalf("sample timed mute: %v", err)
	}
	if err := db.setMute(1, -1); err != nil {
		t.Fatalf("sample indefinite mute: %v", err)
	}
	future := time.Now().Unix() + 120
	if !db.expireMutes(future) {
		t.Fatal("expected timed sample mute to expire")
	}
	var m0, m1 int
	if err := db.QueryRow("SELECT muted FROM threads WHERE id=0").Scan(&m0); err != nil || m0 != 0 {
		t.Fatalf("timed thread 0 did not unmute: m0=%d err=%v", m0, err)
	}
	if err := db.QueryRow("SELECT muted FROM threads WHERE id=1").Scan(&m1); err != nil || m1 != 1 {
		t.Fatalf("indefinite thread 1 was wrongly unmuted: m1=%d err=%v", m1, err)
	}
}

func TestMuteServerFailureRollback(t *testing.T) {
	cleanup := setupMuteAlertFixture(t,
		[]inbox.Row{{ID: "u42", Direct: true}, {ID: "88"}},
		[]string{"An", "Nhóm Dev"},
	)
	defer cleanup()

	var failNext atomic.Bool
	client := newTestMuteClient(t, func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/api/social/profile/setmute" {
			if failNext.Load() {
				return muteMockJSONResponse(req, 200, `{"error_code":503,"error_message":"service unavailable"}`), nil
			}
			return muteMockJSONResponse(req, 200, `{"error_code":0,"data":{}}`), nil
		}
		return muteMockJSONResponse(req, 200, `{"error_code":0,"data":{}}`), nil
	})

	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	n := startNetwork(ctx, client, &wg)
	n.hidden = knownHiddenState()
	online = n
	defer func() {
		cancel()
		wg.Wait()
	}()

	waitFinished := func() {
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			n.tick()
			if len(n.alerts.mute.pending) == 0 {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("timed out waiting for mute operation to finish")
	}

	// Case A: Mute fails on server -> optimistic mute rolls back cleanly to unmuted.
	failNext.Store(true)
	if !n.startMute("88", false, 3600) {
		t.Fatal("startMute rejected unexpectedly")
	}
	if !n.isMuted("88") || !groups.rows[1].Muted {
		t.Fatal("optimistic mute was not applied immediately")
	}
	waitFinished()
	if n.isMuted("88") || groups.rows[1].Muted || n.muteOpError() == nil {
		t.Fatalf("failed mute did not roll back: muted=%v row=%v err=%v", n.isMuted("88"), groups.rows[1].Muted, n.muteOpError())
	}

	// Case B: Unmute of a previously muted timed chat fails -> rolls back WITH exact expiry preserved.
	now := time.Now().Unix()
	origUntil := now + 7200
	n.muteResults = make(chan muteSnapshot, 1)
	n.muteResults <- muteSnapshot{entries: map[model.ID]int64{"u42": origUntil}, generation: n.muteGeneration}
	n.tickMutes()
	if !n.isMuted("u42") || !groups.rows[0].Muted {
		t.Fatal("setup muted u42 failed")
	}
	failNext.Store(true)
	if !n.startMute("u42", true, 0) {
		t.Fatal("startMute unmute rejected")
	}
	if n.isMuted("u42") || groups.rows[0].Muted {
		t.Fatal("optimistic unmute did not apply immediately")
	}
	waitFinished()
	if !n.isMuted("u42") || !groups.rows[0].Muted || n.mutes["u42"] != origUntil || n.muteDue != origUntil {
		t.Fatalf("failed unmute did not restore exact expiry: until=%d want=%d due=%d row=%v",
			n.mutes["u42"], origUntil, n.muteDue, groups.rows[0].Muted)
	}

	// Case C: Chained ops on same chat: op1 (mute 1h) succeeds, op2 (unmute) fails -> rolls back to op1's muted state!
	n2 := &network{requests: make(chan operation, 4), hidden: knownHiddenState()}
	online = n2
	t0 := int64(1_700_000_000)
	if !n2.startMuteAt("88", false, 3600, t0) {
		t.Fatal("op1 submit failed")
	}
	op1 := <-n2.requests
	if !n2.startMuteAt("88", false, 0, t0+1) {
		t.Fatal("op2 submit failed")
	}
	op2 := <-n2.requests
	if n2.isMutedAt("88", t0+1) {
		t.Fatal("chained optimistic unmute should show unmuted")
	}
	// Op1 succeeds; op2 is still pending -> stays unmuted until op2 resolves.
	n2.finishMuteAt(op1, t0+2)
	if n2.isMutedAt("88", t0+2) {
		t.Fatal("pending op2 should still overlay op1")
	}
	// Op2 fails -> rolls back cleanly to op1's confirmed mute (t0+3600).
	if !n2.rollbackMute(op2.version, errors.New("500"), t0+3) {
		t.Fatal("rollbackMute returned false")
	}
	if !n2.isMutedAt("88", t0+3) || n2.mutes["88"] != t0+3600 || !groups.rows[1].Muted {
		t.Fatalf("expected rollback to op1 confirmed mute, got until=%d row=%v", n2.mutes["88"], groups.rows[1].Muted)
	}

	// Case D: Unmute fails AFTER the original timed mute already expired -> must NOT resurrect expired mute!
	if !n2.startMuteAt("88", false, 0, t0+3599) {
		t.Fatal("op3 submit failed")
	}
	op3 := <-n2.requests
	n2.rollbackMute(op3.version, errors.New("timeout"), t0+3605)
	if n2.isMutedAt("88", t0+3605) || groups.rows[1].Muted {
		t.Fatal("rollback resurrected an already-expired mute")
	}

	// Case E: Synchronous submit rejection (locked hidden chat) must not apply optimistic state.
	n2.hidden.snapshot.Threads["88"] = true
	n2.hidden.unlockedUntil = time.Time{}
	if n2.startMuteAt("88", false, -1, t0+4000) {
		t.Fatal("locked hidden chat should reject startMute")
	}
	if n2.isMutedAt("88", t0+4000) || len(n2.alerts.mute.pending) != 0 {
		t.Fatal("rejected startMute left optimistic state behind")
	}
}

func TestMuteLateAndOutOfOrderEventRejection(t *testing.T) {
	cleanup := setupMuteAlertFixture(t,
		[]inbox.Row{{ID: "u42", Direct: true}, {ID: "88"}},
		[]string{"An", "Nhóm Dev"},
	)
	defer cleanup()

	base := int64(1_700_000_000)
	n := &network{requests: make(chan operation, 4), hidden: knownHiddenState()}
	online = n

	// 1. Stale GetMute response (generation 0) cannot overwrite local mute/unmute (generation 1).
	n.muteResults = make(chan muteSnapshot, 1)
	n.muteResults <- muteSnapshot{entries: map[model.ID]int64{"88": -1}, generation: 0}
	n.tickMutesAt(base)
	n.finishMuteAt(operation{action: "unmute", id: "88"}, base+10) // bumps generation
	n.muteResults = make(chan muteSnapshot, 1)
	n.muteResults <- muteSnapshot{entries: map[model.ID]int64{"88": -1}, generation: 0}
	n.tickMutesAt(base + 11)
	if n.isMutedAt("88", base+11) || groups.rows[1].Muted {
		t.Fatal("stale GetMute snapshot overwrote newer unmute")
	}

	// 2. Out-of-order cross-device control events: newer unset (ts=2000) followed by older set (ts=1990).
	if !n.applyRemoteMute(muteRemoteEvent{id: "u42", muted: true, until: -1, eventTime: base + 100}, base+100) {
		t.Fatal("expected initial remote mute to apply")
	}
	if !n.applyRemoteMute(muteRemoteEvent{id: "u42", muted: false, until: 0, eventTime: base + 200}, base+200) {
		t.Fatal("expected newer remote unmute to apply")
	}
	if n.applyRemoteMute(muteRemoteEvent{id: "u42", muted: true, until: -1, eventTime: base + 190}, base+201) {
		t.Fatal("out-of-order older remote mute must be rejected")
	}
	if n.isMutedAt("u42", base+201) || groups.rows[0].Muted {
		t.Fatal("out-of-order event flipped u42 back to muted")
	}

	// 3. Late remote event predating a confirmed local mute is rejected.
	n.finishMuteAt(operation{action: "mute", id: "88", duration: -1, until: -1}, base+300)
	if n.applyRemoteMute(muteRemoteEvent{id: "88", muted: false, until: 0, eventTime: base + 295}, base+301) {
		t.Fatal("late remote unmute predating local confirmed mute must be rejected")
	}
	if !n.isMutedAt("88", base+301) {
		t.Fatal("late remote event undid newer local mute")
	}

	// 4. Already-expired late remote "set" event is rejected.
	if n.applyRemoteMute(muteRemoteEvent{id: "u42", muted: true, until: base + 150, eventTime: base + 250}, base+310) {
		t.Fatal("already-expired remote mute event must be rejected")
	}
	if n.isMutedAt("u42", base+310) {
		t.Fatal("already-expired remote event muted u42")
	}

	// 5. Cross-device event invalidates an older in-flight GetMute fetch.
	staleGen := n.muteGeneration
	if !n.applyRemoteMute(muteRemoteEvent{id: "u42", muted: true, until: -1, eventTime: base + 400}, base+400) {
		t.Fatal("expected newer remote mute on u42")
	}
	n.muteResults = make(chan muteSnapshot, 1)
	n.muteResults <- muteSnapshot{entries: map[model.ID]int64{}, generation: staleGen}
	n.tickMutesAt(base + 401)
	if !n.isMutedAt("u42", base+401) {
		t.Fatal("stale GetMute wiped cross-device mute")
	}

	// 6. Newer cross-device unmute supersedes an older in-flight local mute ACK.
	if !n.startMuteAt("u42", true, 3600, base+500) {
		t.Fatal("startMuteAt failed")
	}
	inFlightOp := <-n.requests
	if !n.applyRemoteMute(muteRemoteEvent{id: "u42", muted: false, until: 0, eventTime: base + 505}, base+505) {
		t.Fatal("expected newer cross-device unmute to apply")
	}
	if n.isMutedAt("u42", base+505) {
		t.Fatal("newer cross-device unmute did not supersede older pending local mute")
	}
	// Now the older local mute ACK arrives late -> must NOT overwrite the newer cross-device unmute!
	n.finishMuteAt(inFlightOp, base+506)
	if n.isMutedAt("u42", base+506) || groups.rows[0].Muted {
		t.Fatal("stale local mute ACK overwrote newer cross-device unmute")
	}
}

func TestMuteCrossDeviceControlEvents(t *testing.T) {
	cleanup := setupMuteAlertFixture(t,
		[]inbox.Row{{ID: "u42", Direct: true}, {ID: "88"}},
		[]string{"An", "Nhóm Dev"},
	)
	defer cleanup()

	client := newTestMuteClient(t, func(req *http.Request) (*http.Response, error) {
		return muteMockJSONResponse(req, 200, `{"error_code":0,"data":{}}`), nil
	})
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	n := startNetwork(ctx, client, &wg)
	n.hidden = knownHiddenState()
	online = n
	defer func() {
		cancel()
		wg.Wait()
	}()

	// Pre-populate an active alert banner for group 88 to verify cross-device mute clears it.
	n.alerts.current = "88"
	n.alerts.slot = 1
	n.alerts.count = 2
	n.alerts.until = time.Now().Add(4 * time.Second)

	now := time.Now().Unix()
	// Zalo WS Cmd 601 with both stringified JSON data (group timed mute) and object data (direct indefinite mute).
	framePayload := json.RawMessage(`{"controls":[` +
		`{"content":{"act":"set","act_type":"mute","data":"{\"toId\":\"88\",\"muteType\":2,\"duration\":3600,\"systemTime\":` +
		muteJSONInt(now-100) + `,\"currentTime\":` + muteJSONInt(now) + `}"}},` +
		`{"content":{"act":"set","act_type":"mute","data":{"toId":"42","muteType":1,"duration":-1,"systemTime":` +
		muteJSONInt(now) + `}}}` +
		`]}`)
	if err := client.Handle.Dispatch(ctx, event.RawFrame{Cmd: 601, SubCmd: 0, Payload: framePayload}); err != nil {
		t.Fatalf("dispatch raw frame: %v", err)
	}
	waitMutes := func(cond func() bool, desc string) {
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			n.tickMutes()
			if cond() {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s", desc)
	}
	waitMutes(func() bool { return n.isMuted("88") && n.isMuted("u42") }, "cross-device mute control events")
	if !n.isMuted("88") || !groups.rows[1].Muted {
		t.Fatal("cross-device group mute did not apply")
	}
	if !n.isMuted("u42") || n.mutes["u42"] != -1 || !groups.rows[0].Muted {
		t.Fatal("cross-device direct indefinite mute did not apply")
	}
	if n.alerts.current != "" || n.alerts.count != 0 {
		t.Fatalf("cross-device mute did not clear active alert banner: current=%q count=%d", n.alerts.current, n.alerts.count)
	}

	// Cross-device unmute for group 88.
	unsetPayload := json.RawMessage(`{"controls":[{"content":{"act":"unset","act_type":"mute","data":{"toId":"88","muteType":2,"systemTime":` + muteJSONInt(now+5) + `}}}]}`)
	if err := client.Handle.Dispatch(ctx, event.RawFrame{Cmd: 601, SubCmd: 0, Payload: unsetPayload}); err != nil {
		t.Fatalf("dispatch unset frame: %v", err)
	}
	waitMutes(func() bool { return !n.isMuted("88") }, "cross-device unmute control event")
	if n.isMuted("88") || groups.rows[1].Muted {
		t.Fatal("cross-device group unmute did not apply")
	}
	if !n.isMuted("u42") {
		t.Fatal("unmuting 88 affected unrelated chat u42")
	}

	// Already-expired control frame is ignored by decodeMuteControlPayload.
	expiredPayload := json.RawMessage(`{"controls":[{"content":{"act":"set","act_type":"mute","data":{"toId":"88","muteType":2,"duration":60,"systemTime":` + muteJSONInt(now-120) + `}}}]}`)
	if evs := decodeMuteControlPayload(expiredPayload, now); len(evs) != 0 {
		t.Fatalf("expected expired control event to be ignored, got %+v", evs)
	}

	// Real Zalo WS Cmd 601 AES-CBC zero-IV encrypted {"data":"<base64>"} envelope (mute & unmute).
	encryptMuteEnvelope := func(plain string) json.RawMessage {
		key, err := base64.StdEncoding.DecodeString(testMuteSessionKey)
		if err != nil {
			t.Fatalf("decode test key: %v", err)
		}
		block, err := aes.NewCipher(key)
		if err != nil {
			t.Fatalf("aes cipher: %v", err)
		}
		padLen := aes.BlockSize - (len(plain) % aes.BlockSize)
		buf := make([]byte, len(plain)+padLen)
		copy(buf, plain)
		for i := len(plain); i < len(buf); i++ {
			buf[i] = byte(padLen)
		}
		ct := make([]byte, len(buf))
		cipher.NewCBCEncrypter(block, make([]byte, aes.BlockSize)).CryptBlocks(ct, buf)
		env, err := json.Marshal(map[string]string{"data": base64.StdEncoding.EncodeToString(ct)})
		if err != nil {
			t.Fatalf("marshal envelope: %v", err)
		}
		return env
	}

	encMute := encryptMuteEnvelope(`{"controls":[{"content":{"act":"set","act_type":"mute","data":{"toId":"88","muteType":2,"duration":3600,"systemTime":` + muteJSONInt(now+10) + `}}}]}`)
	if err := client.Handle.Dispatch(ctx, event.RawFrame{Cmd: 601, SubCmd: 0, Payload: encMute}); err != nil {
		t.Fatalf("dispatch encrypted mute frame: %v", err)
	}
	waitMutes(func() bool { return n.isMuted("88") }, "encrypted cross-device mute control event")
	if !groups.rows[1].Muted {
		t.Fatal("encrypted cross-device mute did not mark group row muted")
	}

	encUnmute := encryptMuteEnvelope(`{"controls":[{"content":{"act":"unset","act_type":"mute","data":{"toId":"88","muteType":2,"systemTime":` + muteJSONInt(now+15) + `}}}]}`)
	if err := client.Handle.Dispatch(ctx, event.RawFrame{Cmd: 601, SubCmd: 0, Payload: encUnmute}); err != nil {
		t.Fatalf("dispatch encrypted unmute frame: %v", err)
	}
	waitMutes(func() bool { return !n.isMuted("88") }, "encrypted cross-device unmute control event")
	if groups.rows[1].Muted {
		t.Fatal("encrypted cross-device unmute did not clear group row muted flag")
	}
}

func muteJSONInt(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestAlertSuppressionRules(t *testing.T) {
	cleanup := setupMuteAlertFixture(t,
		[]inbox.Row{
			{ID: "10", Unread: 0},                // slot 0 (selected)
			{ID: "20", Unread: 2},                // slot 1 (normal background)
			{ID: "30", Unread: 5, Muted: true},   // slot 2 (muted)
			{ID: "u40", Direct: true, Unread: 3}, // slot 3 (hidden)
			{ID: "50", Unread: 1, Left: true},    // slot 4 (left group)
		},
		[]string{"Đang mở", "Nhóm Công Việc", "Nhóm Ồn", "Hội Thoại Bí Mật", "Nhóm Đã Rời"},
	)
	defer cleanup()

	var flashes, sounds int
	var lastTitle string
	var windowFocused bool
	win = 1
	api.GetWindowFlags = func(uintptr) uint32 {
		if windowFocused {
			return 0x200
		}
		return 0
	}
	api.SetWindowTitle = func(_ uintptr, title string) { lastTitle = title }
	flashWindow = func(uintptr, int32) int32 { flashes++; return 0 }
	alertSound = func() { sounds++ }

	base := time.Date(2026, 12, 17, 10, 0, 0, 0, time.Local)
	n := &network{
		current: "10",
		mutes:   map[model.ID]int64{"30": base.Unix() + 3600},
		hidden:  knownHiddenState(),
	}
	n.hidden.snapshot.PIN = "e10adc3949ba59abbe56e057f20f883e"
	n.hidden.snapshot.Threads["u40"] = true
	n.alerts.incoming = make(chan model.ID, 32)
	online = n

	// 1. Muted chat: strictly suppresses banner, flash, sound, and window title unread count!
	n.alerts.incoming <- "30"
	n.alerts.tickAt(n, base)
	if n.alerts.current != "" || flashes != 0 || sounds != 0 {
		t.Fatalf("muted chat leaked alert: current=%q flashes=%d sounds=%d", n.alerts.current, flashes, sounds)
	}
	// Title counts ONLY unmuted non-hidden non-left unread (slot 1 has 2 unread; muted slot 2's 5 and hidden slot 3's 3 excluded!).
	if lastTitle != "(2) Zalo" {
		t.Fatalf("expected title '(2) Zalo', got %q", lastTitle)
	}

	// 2. Hidden chat when locked: strictly suppresses banner, flash, sound!
	n.alerts.incoming <- "u40"
	n.alerts.tickAt(n, base.Add(5*time.Second))
	if n.alerts.current != "" || flashes != 0 || sounds != 0 {
		t.Fatalf("locked hidden chat leaked alert: current=%q flashes=%d sounds=%d", n.alerts.current, flashes, sounds)
	}

	// 3. Hidden state not loaded (ready=false): fail-closed suppresses ALL chats!
	n.hidden.ready = false
	n.alerts.incoming <- "20"
	n.alerts.tickAt(n, base.Add(10*time.Second))
	if n.alerts.current != "" || flashes != 0 || sounds != 0 || lastTitle != "Zalo" {
		t.Fatalf("unloaded hidden state leaked alert: current=%q flashes=%d sounds=%d title=%q", n.alerts.current, flashes, sounds, lastTitle)
	}
	n.hidden.ready = true

	// 4. Left group: suppressed (no banner, no flash, no sound).
	n.alerts.incoming <- "50"
	n.alerts.tickAt(n, base.Add(15*time.Second))
	if n.alerts.current != "" || flashes != 0 || sounds != 0 {
		t.Fatalf("left group leaked alert: current=%q flashes=%d sounds=%d", n.alerts.current, flashes, sounds)
	}

	// 5. Normal background chat triggers banner + flash + sound.
	t1 := base.Add(20 * time.Second)
	n.alerts.incoming <- "20"
	if !n.alerts.tickAt(n, t1) {
		t.Fatal("normal chat did not produce alert")
	}
	if n.alerts.current != "20" || n.alerts.count != 1 || flashes != 1 || sounds != 1 || !n.alerts.visibleAt(n, t1) {
		t.Fatalf("normal alert state wrong: current=%q count=%d flashes=%d sounds=%d", n.alerts.current, n.alerts.count, flashes, sounds)
	}

	// 6. Global snooze (1h / 4h / until 8am): clears active banner, suppresses new alerts, resets window title!
	for _, choice := range snoozeChoices(t1) {
		personal().Alerts.Until = choice.end.Unix()
		n.alerts.incoming <- "20"
		n.alerts.tickAt(n, t1.Add(5*time.Second))
		if n.alerts.current != "" || flashes != 1 || sounds != 1 || lastTitle != "Zalo" || n.alerts.visibleAt(n, t1.Add(5*time.Second)) {
			t.Fatalf("snooze %q failed to suppress: current=%q flashes=%d sounds=%d title=%q",
				choice.label, n.alerts.current, flashes, sounds, lastTitle)
		}
	}

	// Snooze expiry resumes alerts automatically!
	snoozeEnd := personal().Alerts.Until
	afterSnooze := time.Unix(snoozeEnd, 0)
	n.alerts.incoming <- "20"
	if !n.alerts.tickAt(n, afterSnooze) || n.alerts.current != "20" || flashes != 2 || sounds != 2 {
		t.Fatalf("alerts did not resume after snooze expiry: current=%q flashes=%d sounds=%d", n.alerts.current, flashes, sounds)
	}
	personal().Alerts.Until = 0

	// 7. Locked app (screenLock.open()): clears banner, suppresses flash/sound/click, resets title to "Zalo Go"!
	screenLock.mode = "unlock"
	if n.alerts.visibleAt(n, afterSnooze) || n.alerts.click(W-300, titleH+30) {
		t.Fatal("alert stayed visible or clickable while app locked")
	}
	n.alerts.incoming <- "20"
	n.alerts.tickAt(n, afterSnooze.Add(5*time.Second))
	if n.alerts.current != "" || flashes != 2 || sounds != 2 || lastTitle != "Zalo" {
		t.Fatalf("locked app leaked alert: current=%q flashes=%d sounds=%d title=%q", n.alerts.current, flashes, sounds, lastTitle)
	}
	screenLock.mode = ""

	// 8. Global Silent suppresses everything.
	personal().Alerts.Silent = true
	n.alerts.incoming <- "20"
	n.alerts.tickAt(n, afterSnooze.Add(10*time.Second))
	if n.alerts.current != "" || flashes != 2 || sounds != 2 || lastTitle != "Zalo" {
		t.Fatalf("Silent mode leaked alert: current=%q flashes=%d sounds=%d title=%q", n.alerts.current, flashes, sounds, lastTitle)
	}
	personal().Alerts.Silent = false

	// 9. Timed mute expiry on chat 30 automatically resumes alerts for chat 30!
	afterMuteExpiry := afterSnooze.Add(15 * time.Second)
	n.alerts.incoming <- "30"
	if !n.alerts.tickAt(n, afterMuteExpiry) || n.alerts.current != "30" || flashes != 3 || sounds != 3 {
		t.Fatalf("expired mute did not resume alerts: current=%q flashes=%d sounds=%d", n.alerts.current, flashes, sounds)
	}

	// 10. NoFlash / NoSound selective suppression + activeCall sound suppression.
	personal().Alerts.NoFlash = true
	personal().Alerts.NoSound = true
	tNoFS := afterMuteExpiry.Add(10 * time.Second)
	n.alerts.incoming <- "20"
	if !n.alerts.tickAt(n, tNoFS) || n.alerts.current != "20" || flashes != 3 || sounds != 3 {
		t.Fatalf("NoFlash/NoSound did not suppress flash/sound: current=%q flashes=%d sounds=%d", n.alerts.current, flashes, sounds)
	}
	personal().Alerts.NoFlash = false
	personal().Alerts.NoSound = false

	// 11. Selected chat when unfocused flashes & plays sound, no banner; when focused, neither flashes nor plays sound.
	tSel := tNoFS.Add(10 * time.Second)
	n.alerts.current = ""
	windowFocused = false
	n.alerts.incoming <- "10"
	n.alerts.tickAt(n, tSel)
	if n.alerts.current != "" || flashes != 4 || sounds != 4 {
		t.Fatalf("unfocused selected chat: current=%q flashes=%d sounds=%d", n.alerts.current, flashes, sounds)
	}
	windowFocused = true
	n.alerts.incoming <- "10"
	n.alerts.tickAt(n, tSel.Add(10*time.Second))
	if flashes != 4 || sounds != 4 {
		t.Fatalf("focused selected chat should not flash/sound: flashes=%d sounds=%d", flashes, sounds)
	}

	// 12. The versioned notification path adds the per-conversation 5s
	// sound interval. The in-app banner keeps its independent lifetime.
	n.c = testChatDisplayClient(t, zalo.ChatDisplayConfig{NotificationTiming: zalo.NotificationTiming{UseOSVersion: true}}, nil)
	windowFocused = false
	tCool := tSel.Add(20 * time.Second)
	n.alerts.incoming <- "20"
	n.alerts.tickAt(n, tCool)
	if sounds != 5 || !n.alerts.visibleAt(n, tCool.Add(4400*time.Millisecond)) || n.alerts.visibleAt(n, tCool.Add(4500*time.Millisecond)) {
		t.Fatalf("expected 4.5s banner duration and sound=5, got sounds=%d until=%v", sounds, n.alerts.until.Sub(tCool))
	}
	// Within 5s on same conversation "20": sound suppressed!
	n.alerts.incoming <- "20"
	n.alerts.tickAt(n, tCool.Add(4*time.Second))
	if sounds != 5 {
		t.Fatalf("5s per-conversation sound cooldown violated: sounds=%d", sounds)
	}
	// Different conversation "30" (already unmuted after expiry) within 5s: plays immediately!
	n.alerts.incoming <- "30"
	n.alerts.tickAt(n, tCool.Add(4500*time.Millisecond))
	if sounds != 6 {
		t.Fatalf("different conversation should not share sound cooldown: sounds=%d", sounds)
	}
	// Active call suppresses sound while allowing banner.
	activeCall = &callState{}
	n.alerts.incoming <- "20"
	n.alerts.tickAt(n, tCool.Add(10*time.Second))
	if sounds != 6 || n.alerts.current != "20" {
		t.Fatalf("activeCall did not suppress sound: sounds=%d current=%q", sounds, n.alerts.current)
	}
	activeCall = nil
}

func TestAlertPrivacyNoBodyOrHiddenNameLeak(t *testing.T) {
	cleanup := setupMuteAlertFixture(t,
		[]inbox.Row{
			{ID: "10"},
			{ID: "u42", Direct: true, Unread: 1},
			{ID: "u99", Direct: true, Unread: 4},
		},
		[]string{"Đang mở", "Nguyễn Văn Bí Mật", "Tên Nhóm Ẩn Tuyệt Mật"},
	)
	defer cleanup()

	client := newTestMuteClient(t, func(req *http.Request) (*http.Response, error) {
		return muteMockJSONResponse(req, 200, `{"error_code":0,"data":{}}`), nil
	})
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	n := startNetwork(ctx, client, &wg)
	n.current = "10"
	n.hidden = knownHiddenState()
	n.hidden.snapshot.PIN = "e10adc3949ba59abbe56e057f20f883e"
	n.hidden.snapshot.Threads["u99"] = true
	online = n
	defer func() {
		cancel()
		wg.Wait()
	}()

	const secretBody = "OTP-998877-TOP-SECRET-BODY"
	// Dispatch incoming DM with secret body via live event handler.
	if err := client.Handle.Dispatch(ctx, event.Message{
		Message: model.Message{
			MsgID:       "1001",
			UIDFrom:     "42",
			Content:     secretBody,
			MsgType:     model.MsgTypeText,
			TimestampMS: time.Now().UnixMilli(),
		},
	}); err != nil {
		t.Fatalf("dispatch dm: %v", err)
	}
	// Self messages, undo messages, and expired TTL messages must be ignored.
	_ = client.Handle.Dispatch(ctx, event.Message{
		IsSelf:  true,
		Message: model.Message{MsgID: "1002", UIDFrom: "42", Content: "self", MsgType: model.MsgTypeText, TimestampMS: time.Now().UnixMilli()},
	})
	_ = client.Handle.Dispatch(ctx, event.Message{
		Message: model.Message{MsgID: "1003", UIDFrom: "777", Content: "self-uid", MsgType: model.MsgTypeText, TimestampMS: time.Now().UnixMilli()},
	})
	_ = client.Handle.Dispatch(ctx, event.Message{
		Message: model.Message{MsgID: "1004", UIDFrom: "42", Content: "undo", MsgType: model.MsgTypeUndo, TimestampMS: time.Now().UnixMilli()},
	})
	_ = client.Handle.Dispatch(ctx, event.Message{
		Message: model.Message{MsgID: "1005", UIDFrom: "42", Content: "expired", MsgType: model.MsgTypeText, TimestampMS: time.Now().Add(-time.Minute).UnixMilli(), TTL: 1000},
	})

	// Wait for the async dispatcher worker to deliver the single valid message.
	now := time.Now()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		n.alerts.tickAt(n, now)
		if n.alerts.current == "u42" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	// Drain briefly to ensure none of the ignored events queued extra alerts.
	time.Sleep(25 * time.Millisecond)
	n.alerts.tickAt(n, now)
	if n.alerts.current != "u42" || n.alerts.count != 1 {
		t.Fatalf("expected exactly 1 alert for u42, got current=%q count=%d", n.alerts.current, n.alerts.count)
	}

	// Normal mode: never leaks message body; shows sender name.
	title, body, showAvatar := n.alerts.renderContent(alertOptions{}, n)
	if title != "Nguyễn Văn Bí Mật" || !showAvatar {
		t.Fatalf("normal renderContent unexpected: title=%q showAvatar=%v", title, showAvatar)
	}
	if strings.Contains(body, secretBody) || strings.Contains(title, secretBody) || strings.Contains(n.alerts.title, secretBody) || strings.Contains(n.alerts.title, "Nguyễn") {
		t.Fatalf("message body or name leaked: title=%q body=%q winTitle=%q", title, body, n.alerts.title)
	}

	// HideName enabled: never leaks sender name, avatar, or message body!
	title, body, showAvatar = n.alerts.renderContent(alertOptions{HideName: true}, n)
	if title != "Zalo" || showAvatar || strings.Contains(title, "Nguyễn") || strings.Contains(body, secretBody) {
		t.Fatalf("HideName leaked name/avatar/body: title=%q body=%q showAvatar=%v", title, body, showAvatar)
	}

	// Defense-in-depth for hidden chat (even if unlocked and HideName=false): NEVER leaks hidden chat name!
	n.hidden.unlockedUntil = now.Add(3 * time.Minute)
	forced := desktopAlerts{current: "u99", slot: 2, count: 1, until: now.Add(alertBannerDuration)}
	title, body, showAvatar = forced.renderContent(alertOptions{HideName: false}, n)
	if title != "Zalo" || showAvatar || strings.Contains(title, "Tuyệt Mật") {
		t.Fatalf("hidden chat name leaked in alert: title=%q body=%q showAvatar=%v", title, body, showAvatar)
	}
	if forced.visibleAt(n, now) {
		t.Fatal("hidden chat alert must not be visible")
	}

	// Locked app: renderContent never leaks any chat name either.
	screenLock.mode = "unlock"
	title, _, showAvatar = n.alerts.renderContent(alertOptions{HideName: false}, n)
	if title != "Zalo" || showAvatar {
		t.Fatalf("locked app leaked name in renderContent: title=%q showAvatar=%v", title, showAvatar)
	}
	screenLock.mode = ""
}

func TestAlertBannerDrawAndSettingsSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	cleanup := setupMuteAlertFixture(t,
		[]inbox.Row{{ID: "10"}, {ID: "20", Unread: 1}},
		[]string{"Đang mở", "Nhóm Sản Phẩm"},
	)
	defer cleanup()

	W, H = 960, 640
	initSDL(true)
	defer shutdown()

	n := &network{
		current:  "10",
		hidden:   knownHiddenState(),
		requests: make(chan operation, 4),
	}
	n.alerts.incoming = make(chan model.ID, 8)
	online = n

	n.alerts.incoming <- "20"
	now := time.Now()
	if !n.alerts.tickAt(n, now) || !n.alerts.visible() {
		t.Fatal("expected alert banner to be visible in SDL test")
	}
	for _, style := range []palette{day, night} {
		theme = style
		personal().Alerts.HideName = false
		n.alerts.draw()
		personal().Alerts.HideName = true
		n.alerts.draw()
	}

	// Alert settings sheet + snooze sub-sheet (1h / 4h / until 8am).
	alertSettings()
	if sheet == nil || sheet.title != "Thông báo" {
		t.Fatalf("expected Thông báo sheet, got %+v", sheet)
	}
	var snoozeAction func()
	for _, r := range sheet.rows {
		if r.title == "Không làm phiền" {
			snoozeAction = r.pick
			break
		}
	}
	if snoozeAction == nil {
		t.Fatal("missing Không làm phiền row in alertSettings")
	}
	snoozeAction()
	if sheet == nil || sheet.title != "Không làm phiền" || len(sheet.rows) != 3 {
		t.Fatalf("expected 3 snooze choices, got sheet=%+v", sheet)
	}
	dismissSheet()

	// muteMenu shows 4 durations when unmuted.
	muteMenu(1, 200, 200)
	if len(menuItems) != 4 {
		t.Fatalf("expected 4 mute menu items, got %d", len(menuItems))
	}
	closeMenu()
}
