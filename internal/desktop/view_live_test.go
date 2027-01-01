package desktop

import (
	"bytes"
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
	"slices"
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

func TestPreloadKeyAndDirectBoard(t *testing.T) {
	s := inbox.NewPrivate()
	defer s.Close()
	applyPreviews(json.RawMessage("{\"allmsgs\":[{\"msgId\":\"20\",\"msgKey\":\"g44\",\"idTo\":\"0\",\"uidFrom\":\"7\",\"ts\":49,\"content\":\"mẫu\",\"msgType\":\"webchat\",\"isGroup\":true}]}"), "8", s)
	rows, _, _ := s.Snapshot(nil, nil)
	if len(rows) != 1 || rows[0].ID != "44" || rows[0].Unread != 0 {
		t.Fatal("group preview matched wrong conversation")
	}
	pins, v, ok := decodePins(json.RawMessage("{\"data\":[{\"id\":\"25\",\"type\":2,\"params\":{\"global_msg_id\":\"12\",\"title\":\"Ghim\"}}],\"version\":\"27\"}"))
	if !ok || len(pins) != 1 || v != 27 || pins[0].TopicID != "25" || pins[0].ID != "12" {
		t.Fatal("invalid direct pins")
	}
}
func TestLiveImageAndCompactPanel(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	oldDraft, oldFocus := draft, focus
	oldW, oldH, oldPeople, oldGroups, oldSelected, oldLive, oldInfo, oldTheme := W, H, people, groups, selected, live, infoOpen, theme
	defer func() {
		W, H, people, groups, selected, live, infoOpen, theme = oldW, oldH, oldPeople, oldGroups, oldSelected, oldLive, oldInfo, oldTheme
		previews = nil
		expandedPhoto = ""
		online = nil
		draft = oldDraft
		focus = oldFocus
		hits = nil
	}()
	live = false
	W, H = 1000, 720
	initSDL(true)
	defer shutdown()
	live = true
	online = &network{hidden: knownHiddenState()}
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("44", "Nhóm mẫu", 12)
	s.DescribeWithAvatar("u9", "My Phan", 0, "https://avatar.zadn.vn/test")
	const link = "https://photo.zadn.vn/fixture.jpg"
	s.Add(event.GroupMessage{GroupID: "44", Message: model.Message{UIDFrom: "9", MsgID: "55", SenderName: "My Phan", MsgType: model.MsgTypePhoto, TimestampMS: 4, Attachment: &model.Attachment{Thumb: link}}})
	installGroups(s, 2)
	if len(groups.page) != 1 || groups.page[0].Thumb != link || groups.rows[0].Preview != "[Hình ảnh]" || groups.senderPhotos["9"] == "" {
		t.Fatal("missing thumbnail or lookup")
	}
	data, e := files.ReadFile("assets/p0.jpg")
	if e != nil {
		t.Fatal(e)
	}
	im := decodePreview(data)
	if im == nil || im.Rect.Dx() > previewMaxOutDim || im.Rect.Dy() > previewMaxOutDim {
		t.Fatal("bad image size")
	}
	previews = &avatarCache{media: true, recentlyUsed: map[string]int{}}
	upload(previews.key(link), im)
	draft = strings.Repeat("Cả nhà ơi! ", 9) + "\nTối nay gặp nha ❤️"
	focus = "draft"
	scene()
	if len(hits) != 1 || hits[0].w < 100 || !click(hits[0].x+5, hits[0].y+5, false) || expandedPhoto != link {
		t.Fatal("photo did not open")
	}
	scene()
	keyDown(27, false)
	click(W-32, titleH+34, false)
	if !panelOverlay() {
		t.Fatal("info panel inaccessible at default size")
	}
	scene()
	click(W-24, titleH+34, false)
	if panelOverlay() {
		t.Fatal("panel did not close")
	}
	s.Recall("44", "55")
	groups.refresh()
	if groups.page[0].Thumb != "" || !groups.page[0].Recalled {
		t.Fatal("recalled attachment visible")
	}
	scene()
}

func newMockSyncClient(t *testing.T, sendToMe model.ID, rt func(*http.Request) (*http.Response, error)) *zalo.Client {
	t.Helper()
	snap := zalo.SessionSnapshot{
		Version:        1,
		SelfID:         "777",
		Send2MeID:      sendToMe,
		DecryptKey:     "MDEyMzQ1Njc4OWFiY2RlZg==",
		ServiceDomains: map[string]string{},
	}
	for _, k := range []string{
		"chat", "group", "group_board", "reaction", "file",
		"friend_board", "conversation", "profile", "friend", "label",
	} {
		snap.ServiceDomains[k] = "https://mock.invalid"
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "mock-sync.json")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	c, err := zalo.NewClient(zalo.Config{
		SessionFile:    path,
		HandlerWorkers: 1,
		HTTPClient: &http.Client{
			Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.Host != "mock.invalid" {
					return nil, errors.New("unexpected real host: " + r.URL.Host)
				}
				if rt != nil {
					return rt(r)
				}
				return mockJSONResponse(r, `{"error_code":0,"data":{"msgId":"9007199254740995001","clientId":"1"}}`), nil
			}),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = c.Close()
		c.Handle.Wait()
	})
	return c
}

func mockJSONResponse(r *http.Request, body string) *http.Response {
	return &http.Response{
		StatusCode: 200,
		Header:     make(http.Header),
		Request:    r,
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func restoreSyncGlobals(t *testing.T) {
	t.Helper()
	oldOnline, oldGroups, oldPeople, oldSelected := online, groups, append([]thread(nil), people...), selected
	oldLive, oldLocal, oldDraft, oldEditor, oldFocus := live, local, draft, editor, focus
	oldReply, oldToast, oldMenu, oldModal, oldModalAct := replyTo, toast, menuItems, modalTitle, modalAction
	oldGallery, oldExpanded, oldHits, oldW, oldH := gallery, expandedPhoto, hits, W, H
	oldWin, oldWinFocused, oldWinHidden, oldWinMin := win, windowFocused, windowHidden, windowMinimized
	oldFilter, oldSettings, oldInfo, oldLock := filter, settings, infoOpen, screenLock
	oldOff, oldHov, oldQ, oldU := offset, hovering, query, unread
	oldConnDown := connectionDown.Load()
	oldFlags := api.GetWindowFlags
	hookMu.RLock()
	oldBoardHook, oldCloudHook, oldE2EEHook, oldE2EEThreadHook, oldSyncStateHook := boardHook, cloudHook, e2eeHook, e2eeThreadHook, syncStateHook
	hookMu.RUnlock()
	t.Cleanup(func() {
		if online != nil {
			online.close()
		}
		online, groups, people, selected = oldOnline, oldGroups, oldPeople, oldSelected
		live, local, draft, editor, focus = oldLive, oldLocal, oldDraft, oldEditor, oldFocus
		replyTo, toast, menuItems, modalTitle, modalAction = oldReply, oldToast, oldMenu, oldModal, oldModalAct
		gallery, expandedPhoto, hits, W, H = oldGallery, oldExpanded, oldHits, oldW, oldH
		win, windowFocused, windowHidden, windowMinimized = oldWin, oldWinFocused, oldWinHidden, oldWinMin
		filter, settings, infoOpen, screenLock = oldFilter, oldSettings, oldInfo, oldLock
		offset, hovering, query, unread = oldOff, oldHov, oldQ, oldU
		connectionDown.Store(oldConnDown)
		api.GetWindowFlags = oldFlags
		clearFailedDrafts()
		composerTyping.stop()
		registerBoardHook(oldBoardHook)
		registerCloudHook(oldCloudHook)
		registerE2EEHook(oldE2EEHook)
		registerE2EEThreadCheck(oldE2EEThreadHook)
		registerSyncStateHook(oldSyncStateHook)
	})
}

func waitUntil(t *testing.T, timeout time.Duration, cond func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal(msg)
}

func TestViewLiveHistoryDecodeAndHighIDs(t *testing.T) {
	const highID = "9007199254740993123"
	const recalledID = "9007199254740993124"
	const quoteID = "9007199254740993100"
	raw := json.RawMessage(`{"groupMsgs":[` +
		`{"msgId":"` + highID + `","cliMsgId":"cli-1","idTo":"g44","uidFrom":"0","dName":"Tôi","content":"Xin chào","msgType":"webchat","status":3,"ts":"1700000001000","quote":{"ownerId":"88","cliMsgId":"qc1","globalMsgId":"` + quoteID + `","cliMsgType":2,"ts":1700000000000,"msg":"[Hình ảnh]","attach":"{\"thumb\":\"https://photo.zadn.vn/q.jpg\"}","fromD":"Lan"}},` +
		`{"msgId":"` + recalledID + `","cliMsgId":"cli-2","idTo":"g44","uidFrom":"88","dName":"Lan","content":"bí mật","msgType":"webchat","ts":"1700000002000"},` +
		`{"msgId":"9007199254740993125","idTo":"g44","uidFrom":"88","msgType":"chat.undo","content":{"globalMsgId":"` + recalledID + `"}},` +
		`{"msgId":"9007199254740993126","idTo":"g44","uidFrom":"88","content":"e2ee","msgType":"webchat","isE2EE":true,"ts":"1700000003000"},` +
		`{"msgId":"9007199254740993127","idTo":"g99","uidFrom":"88","content":"wrong group","msgType":"webchat","ts":"1700000004000"}` +
		`]}`)
	page, ok := decodeHistory(raw, "777", "44")
	if !ok || len(page) != 2 {
		t.Fatalf("expected 2 decoded messages, got ok=%v len=%d", ok, len(page))
	}
	m0 := page[0]
	if m0.ID != highID || m0.GlobalID != highID || m0.ThreadID != "44" || m0.UID != "777" || !m0.Self || m0.Status != inbox.StatusSeen {
		t.Fatalf("unexpected decoded high-ID message: %+v", m0)
	}
	if x := m0.Details(); x.QuoteID != quoteID || x.Quote == nil || x.Quote.CliMsgType != 2 || !strings.Contains(x.Quote.Attach, "photo.zadn.vn") {
		t.Fatalf("lost media quote metadata in history decode: %+v", x)
	}
	if !page[1].Recalled || page[1].Text != "Tin nhắn đã thu hồi" {
		t.Fatalf("expected recalled tombstone, got %+v", page[1])
	}
}

func TestSyncSingleListenerCloseAndReconnect(t *testing.T) {
	restoreSyncGlobals(t)
	var mu sync.Mutex
	var routes []string
	c := newMockSyncClient(t, "9009001", func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		routes = append(routes, r.Method+" "+r.URL.Path)
		mu.Unlock()
		switch r.URL.Path {
		case "/api/preloadconvers/get-last-msgs":
			return mockJSONResponse(r, `{"error_code":0,"data":{"allmsgs":[]}}`), nil
		case "/api/conv/getUnreadMark":
			return mockJSONResponse(r, `{"error_code":0,"data":{"convsGroup":[],"convsUser":[]}}`), nil
		case "/api/social/profile/getmute":
			return mockJSONResponse(r, `{"error_code":0,"data":{"chatEntries":[],"groupChatEntries":[]}}`), nil
		case "/api/archivedchat/list":
			return mockJSONResponse(r, `{"error_code":0,"data":{"version":1,"items":[]}}`), nil
		case "/api/label/get":
			return mockJSONResponse(r, `{"error_code":0,"data":{"labelData":"[]"}}`), nil
		case "/api/hiddenconvers/get-all":
			return mockJSONResponse(r, `{"error_code":0,"data":{"pin":"","threads":[]}}`), nil
		default:
			return mockJSONResponse(r, `{"error_code":0,"data":{}}`), nil
		}
	})
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("44", "Nhóm thử", 5)
	live = true
	local = nil
	installGroups(s, 4)

	ctx1, cancel1 := context.WithCancel(context.Background())
	var wg1 sync.WaitGroup
	n1 := startNetwork(ctx1, c, &wg1)
	var n1BoardCount atomic.Int32
	n1.onBoardUpdate = func(event.BoardUpdate) { n1BoardCount.Add(1) }

	// Re-attaching a second network to the same client must cleanly close n1
	// so no duplicate handler fanout occurs on the live session.
	ctx2, cancel2 := context.WithCancel(context.Background())
	var wg2 sync.WaitGroup
	n2 := startNetwork(ctx2, c, &wg2)
	online = n2
	n2.hidden = knownHiddenState()
	var n2BoardCount atomic.Int32
	n2.onBoardUpdate = func(event.BoardUpdate) { n2BoardCount.Add(1) }

	cancel1()
	wg1.Wait()

	if !n1.closed.Load() {
		t.Fatal("previous network was not closed when replaced on same client")
	}
	// Single-listener guard rejects concurrent second Listen call.
	n2.listening.Store(true)
	if err := n2.listen(ctx2); err == nil {
		t.Fatal("expected single-listener guard to reject duplicate listen")
	}
	n2.listening.Store(false)

	// Disconnect -> burst non-selected board update + Reconnected event before tick.
	if err := c.Handle.Dispatch(ctx2, event.Disconnected{Code: 1006, WillRetry: true}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, time.Second, func() bool { return connectionDown.Load() }, "disconnected flag not set")

	n2.lastPreload = time.Now() // would normally throttle refreshPreviews for 3s
	if err := c.Handle.Dispatch(ctx2, event.BoardUpdate{GroupID: "g99", Action: "pin"}); err != nil {
		t.Fatal(err)
	}
	if err := c.Handle.Dispatch(ctx2, event.Connected{Endpoint: "wss://mock.invalid", Reconnected: true}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, time.Second, func() bool { return !connectionDown.Load() && n2.reconnects.Load() == 1 }, "reconnect not observed")

	if !n2.tick() {
		t.Fatal("expected tick to process reconnect and board update")
	}
	if n1BoardCount.Load() != 0 || n2BoardCount.Load() != 1 {
		t.Fatalf("duplicate or dropped board event: n1=%d n2=%d", n1BoardCount.Load(), n2BoardCount.Load())
	}
	// Wait for reconnect-triggered preload goroutine to hit /api/preloadconvers/get-last-msgs.
	waitUntil(t, 2*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return slices.Contains(routes, "GET /api/preloadconvers/get-last-msgs") || slices.Contains(routes, "POST /api/preloadconvers/get-last-msgs")
	}, "reconnect did not trigger preview refresh")

	// Fatal code 3000 error via OnError + OnDisconnected(WillRetry:false).
	if err := c.Handle.Dispatch(ctx2, &zalo.APIError{ErrorCode: 3000, Message: "maximum WebSocket connections"}); err != nil {
		t.Fatal(err)
	}
	if err := c.Handle.Dispatch(ctx2, event.Disconnected{Code: 3000, WillRetry: false}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, time.Second, func() bool { return len(n2.netErrors) > 0 && connectionDown.Load() }, "code 3000 error not dispatched")
	n2.tick()
	if n2.lastNetErr == nil || !strings.Contains(toast, "phiên khác") {
		t.Fatalf("expected code 3000 notice, got err=%v toast=%q", n2.lastNetErr, toast)
	}

	// Clean idempotent close unsubscribes all handlers; subsequent dispatch must not reach n2.
	n2.close()
	n2.close()
	before := n2BoardCount.Load()
	_ = c.Handle.Dispatch(ctx2, event.BoardUpdate{GroupID: "g44", Action: "unpin"})
	time.Sleep(30 * time.Millisecond)
	n2.tick()
	if n2BoardCount.Load() != before {
		t.Fatal("closed network still received board updates")
	}
	cancel2()
	wg2.Wait()
}

func TestSyncEventFanoutAllCoreEvents(t *testing.T) {
	restoreSyncGlobals(t)
	c := newMockSyncClient(t, "9009001", nil)
	s := inbox.NewPrivate()
	defer s.Close()
	unbind := s.Bind(c)
	defer unbind()
	s.Describe("u55", "Minh Anh", 0)
	s.Describe("44", "Nhóm dự án", 8)
	live = true
	local = nil
	installGroups(s, 4)

	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	n := startNetwork(ctx, c, &wg)
	defer func() {
		cancel()
		wg.Wait()
	}()
	online = n
	n.hidden = knownHiddenState()
	n.current = "u55"
	selected = 0

	var gotBoard, gotCloud, gotE2EE, gotSyncState, gotSyncHook, gotErr atomic.Int32
	n.onBoardUpdate = func(event.BoardUpdate) { gotBoard.Add(1) }
	n.onCloudUpdate = func(event.CloudUpdate) { gotCloud.Add(1) }
	n.onE2EESignal = func(event.E2EESignal) { gotE2EE.Add(1) }
	n.onSyncState = func(v event.SyncState) {
		if v.Cmd == 590 && strings.Contains(string(v.Raw), "r590") {
			gotSyncState.Add(1)
		}
	}
	registerSyncStateHook(func(_ *network, v event.SyncState) {
		if v.Cmd == 590 && strings.Contains(string(v.Raw), "r590") {
			gotSyncHook.Add(1)
		}
	})
	n.onNetError = func(error) { gotErr.Add(1) }

	// 1. Typing -> active, then incoming 1-1 message (>2^53 ID) clears typing immediately.
	_ = c.Handle.Dispatch(ctx, event.Typing{UID: "55", Action: "typing"})
	waitUntil(t, time.Second, func() bool { n.tick(); return n.activity.typing == "u55" }, "typing event not applied")

	const dmID = "9007199254740993888"
	_ = c.Handle.Dispatch(ctx, event.Message{
		Message: model.Message{MsgID: dmID, CliMsgID: "dm-c1", UIDFrom: "55", IDTo: "777", SenderName: "Minh Anh", MsgType: model.MsgTypeText, Content: "Chào bạn", TimestampMS: 1700000100000},
	})
	waitUntil(t, time.Second, func() bool { n.tick(); return n.activity.typing == "" }, "incoming message did not clear peer typing")
	page, _, _ := s.Page(0, -1, 10)
	if len(page) != 1 || page[0].ID != dmID {
		t.Fatalf("1-1 message not routed to store: %+v", page)
	}

	// 2. Group message (>2^53 ID) updates group slot and increments unread when unselected.
	const gmID = "9007199254740993999"
	_ = c.Handle.Dispatch(ctx, event.GroupMessage{
		GroupID: "g44",
		Message: model.Message{MsgID: gmID, CliMsgID: "gm-c1", UIDFrom: "88", IDTo: "44", SenderName: "Lan", MsgType: model.MsgTypeText, Content: "Tin nhóm mới", TimestampMS: 1700000200000},
	})
	waitUntil(t, time.Second, func() bool {
		rows, _, _ := s.Snapshot(nil, nil)
		return len(rows) >= 2 && rows[1].LastID == gmID && rows[1].Unread == 1
	}, "group message not routed to store")

	// 3. Delivered -> Seen (and late Delivered must not downgrade Seen).
	_ = c.Handle.Dispatch(ctx, event.Delivered{MsgID: dmID, ConvID: "55", IsGroup: false, DeliveredUIDs: []model.ID{"55"}})
	waitUntil(t, time.Second, func() bool { n.tick(); return n.receipt("u55", dmID) == "Đã nhận" }, "delivered receipt missing")
	_ = c.Handle.Dispatch(ctx, event.Seen{MsgID: dmID, ConvID: "55", IsGroup: false, SeenUIDs: []model.ID{"55"}})
	waitUntil(t, time.Second, func() bool { n.tick(); return n.receipt("u55", dmID) == "Đã xem" }, "seen receipt missing")
	_ = c.Handle.Dispatch(ctx, event.Delivered{MsgID: dmID, ConvID: "55", IsGroup: false, DeliveredUIDs: []model.ID{"55"}})
	time.Sleep(20 * time.Millisecond)
	n.tick()
	if n.receipt("u55", dmID) != "Đã xem" {
		t.Fatalf("late delivered downgraded seen to %q", n.receipt("u55", dmID))
	}

	// 4. ClearUnread clears store unread, bumps markGeneration, clears alert & pending Seen.
	n.alerts.current = "44"
	n.sharing.pending = map[receiptKey]incomingReceipt{
		{thread: "44", mid: gmID}: {thread: "44"},
	}
	genBefore := n.markGeneration
	_ = c.Handle.Dispatch(ctx, event.ClearUnread{ConvID: "g44", IsGroup: true, LastMsgID: gmID})
	waitUntil(t, time.Second, func() bool {
		n.tick()
		rows, _, _ := s.Snapshot(nil, nil)
		return rows[1].Unread == 0 && n.markGeneration > genBefore && n.alerts.current == "" && len(n.sharing.pending) == 0
	}, "ClearUnread did not fan out across store, markGeneration, alerts, and pending seen")

	// 5. BoardUpdate, CloudUpdate, E2EESignal, SyncState, CallSignal, OnError.
	_ = c.Handle.Dispatch(ctx, event.BoardUpdate{GroupID: "g44", TopicID: "t1", Action: "pin"})
	_ = c.Handle.Dispatch(ctx, event.CloudUpdate{Cmd: 620, SubCmd: 1, Raw: json.RawMessage(`{"ok":1}`)})
	_ = c.Handle.Dispatch(ctx, event.E2EESignal{Cmd: 540, SubCmd: 1, Raw: json.RawMessage(`{"k":"v"}`)})
	_ = c.Handle.Dispatch(ctx, event.SyncState{Cmd: 590, SubCmd: 0, Raw: json.RawMessage(`{"reqId":"r590","ok":1}`)})
	_ = c.Handle.Dispatch(ctx, event.CallSignal{Action: "request", CallID: 91, Data: json.RawMessage(`{"callId":91,"uidN":"55","callType":0}`)})
	_ = c.Handle.Dispatch(ctx, zalo.ErrSessionExpired)

	waitUntil(t, time.Second, func() bool {
		n.tick()
		return gotBoard.Load() == 1 && gotCloud.Load() == 1 && gotE2EE.Load() == 1 && gotSyncState.Load() == 1 && gotSyncHook.Load() == 1 && gotErr.Load() == 1 && len(n.callSignals) == 1 && n.sessionExpired.Load()
	}, "not all core events fanned out")
	if activeCall != nil {
		t.Fatal("incoming call signal auto-answered")
	}
	if len(n.sharing.pending) != 0 {
		t.Fatal("E2EE signal polluted plaintext seen queue")
	}
}

func TestSyncSendACKEchoRacesAndCloudOfMe(t *testing.T) {
	restoreSyncGlobals(t)
	var mu sync.Mutex
	var routes []string
	var nextMsgID atomic.Int64
	nextMsgID.Store(9007199254740995000)
	var failNext atomic.Bool
	var failErr error = zalo.ErrGroupChatLocked

	c := newMockSyncClient(t, "9009001", func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		routes = append(routes, r.Method+" "+r.URL.Path)
		errToReturn := failErr
		mu.Unlock()
		if failNext.Swap(false) {
			return nil, errToReturn
		}
		id := nextMsgID.Add(1)
		body, _ := json.Marshal(map[string]any{
			"error_code": 0,
			"data": map[string]any{
				"msgId":    id,
				"clientId": "srv-" + strings.TrimPrefix(r.URL.Path, "/api/"),
			},
		})
		// Return original numeric IDs as string to verify >2^53 preservation.
		bodyStr := `{"error_code":0,"data":{"msgId":"` + model.ID(json.Number(string(body[:0])).String()).String() + `"}}`
		_ = bodyStr
		resp := `{"error_code":0,"data":{"msgId":"9007199254740995` + string(rune('0'+id%10)) + `","clientId":"echo-cid-` + string(rune('0'+id%10)) + `"}}`
		return mockJSONResponse(r, resp), nil
	})
	s := inbox.NewPrivate()
	defer s.Close()
	unbind := s.Bind(c)
	defer unbind()
	s.Describe("u55", "Minh Anh", 0)
	s.Describe("44", "Nhóm thử", 3)
	live = true
	local = nil
	installGroups(s, 8)

	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	n := startNetwork(ctx, c, &wg)
	defer func() {
		cancel()
		wg.Wait()
	}()
	online = n
	n.hidden = knownHiddenState()
	n.current = "u55"
	selected = 0

	// 1. Cloud of Me resolves dynamically from Client.SendToMeID (never hardcoded, never marked Friend).
	cloudID := n.ensureCloudOfMe(s)
	if cloudID != "u9009001" {
		t.Fatalf("expected Cloud of Me u9009001, got %q", cloudID)
	}
	groups.refresh()
	cloudSlot := -1
	for i, r := range groups.rows {
		if r.ID == cloudID {
			cloudSlot = i
			if r.Friend || !r.Direct {
				t.Fatalf("Cloud of Me should be direct non-friend row, got %+v", r)
			}
		}
	}
	if cloudSlot < 0 || !openCloudOfMe() || selected != cloudSlot {
		t.Fatalf("openCloudOfMe did not select Cloud of Me slot=%d selected=%d", cloudSlot, selected)
	}
	// Send to Cloud of Me via submit() -> ACK before echo -> duplicate WS echo -> exactly 1 row.
	draft = "Ghi chú Cloud"
	submit()
	if len(n.outbox) != 1 || n.outbox[0].state != deliveryPending {
		t.Fatalf("message marked sent before ACK: %+v", n.outbox)
	}
	waitUntil(t, 2*time.Second, func() bool {
		n.tick()
		return len(n.outbox) == 0
	}, "Cloud of Me send did not complete ACK")
	page, _, _ := s.Page(cloudSlot, -1, 10)
	if len(page) != 1 || page[0].Text != "Ghi chú Cloud" {
		t.Fatalf("missing ACK echo in Cloud of Me: %+v", page)
	}
	ackID, ackCID := page[0].ID, page[0].ClientID
	// Duplicate WS echoes must supersede/deduplicate cleanly to 1 row.
	for range 2 {
		_ = c.Handle.Dispatch(ctx, event.Message{
			IsSelf:  true,
			Message: model.Message{MsgID: model.ID(ackID), CliMsgID: ackCID, UIDFrom: "777", IDTo: "9009001", MsgType: model.MsgTypeText, Content: "Ghi chú Cloud", TimestampMS: time.Now().UnixMilli()},
		})
	}
	waitUntil(t, time.Second, func() bool {
		p, _, _ := s.Page(cloudSlot, -1, 10)
		return len(p) == 1 && !p[0].Transient
	}, "WS echo did not supersede optimistic ACK echo cleanly")

	// 2. Echo-BEFORE-ACK race with HTTP timeout: server accepted & pushed WS echo first!
	choose(1) // group 44
	n.current = "44"
	opRace := operation{action: "send", id: "44", text: "Echo trước ACK", localID: "loc-race-1", clientID: "cid-race-1"}
	n.trackPending(opRace)
	if len(n.outbox) != 1 {
		t.Fatal("expected pending outbox item")
	}
	const raceServerID = "9007199254740996001"
	_ = c.Handle.Dispatch(ctx, event.GroupMessage{
		GroupID: "g44",
		IsSelf:  true,
		Message: model.Message{MsgID: raceServerID, CliMsgID: "cid-race-1", UIDFrom: "777", IDTo: "44", MsgType: model.MsgTypeText, Content: "Echo trước ACK", TimestampMS: time.Now().UnixMilli()},
	})
	waitUntil(t, time.Second, func() bool {
		n.tick()
		return len(n.outbox) == 0
	}, "WS echo-before-ACK did not clear pending bubble immediately")
	// Now simulate the HTTP send returning timeout AFTER echo arrived.
	draft = "Đang gõ tin mới"
	n.finished <- result{op: opRace, err: context.DeadlineExceeded}
	n.tick()
	if len(n.outbox) != 0 || draft != "Đang gõ tin mới" {
		t.Fatalf("timeout after echo falsely failed or corrupted draft: outbox=%d draft=%q", len(n.outbox), draft)
	}
	gp, _, _ := s.Page(1, -1, 10)
	if len(gp) != 1 || gp[0].ID != raceServerID {
		t.Fatalf("expected 1 logical row after echo-before-ACK race, got %+v", gp)
	}

	// 3. Failure while user is typing a new message: never overwrite new draft or hijack replyTo; retry reuses clientID!
	quotedMedia := inbox.Message{
		ID:       "9007199254740993055",
		UID:      "88",
		ClientID: "q-cid-1",
		Sender:   "Lan",
		At:       1700000000000,
		Text:     "[Hình ảnh]",
		Extra:    (inbox.Extra{Version: 1, Type: model.MsgTypePhoto, Payload: json.RawMessage(`{"thumb":"https://photo.zadn.vn/t.jpg"}`)}).Encode(),
	}
	opFail := operation{action: "send", id: "44", text: "Tin bị lỗi quyền", m: quotedMedia, localID: "loc-fail-1", clientID: "cid-fail-1"}
	n.trackPending(opFail)
	draft = "Nội dung mới người dùng đang gõ"
	replyTo = nil
	n.finished <- result{op: opFail, err: zalo.ErrGroupChatLocked}
	n.tick()
	if draft != "Nội dung mới người dùng đang gõ" {
		t.Fatalf("failed send overwrote user's active draft: %q", draft)
	}
	if replyTo != nil {
		t.Fatal("failed send hijacked replyTo while composer was non-empty")
	}
	if !strings.Contains(toast, "khóa quyền") {
		t.Fatalf("expected group-locked error toast, got %q", toast)
	}
	if len(n.outbox) != 1 || !n.outbox[0].failed {
		t.Fatalf("failed send missing from outbox: %+v", n.outbox)
	}
	// Retry reuses exact localID/clientID and succeeds with Quote route + media quote preserved on Echo.
	if !n.submit(operation{action: "send", id: "44", text: "Tin bị lỗi quyền", m: quotedMedia}) {
		t.Fatal("retry submit rejected")
	}
	waitUntil(t, 2*time.Second, func() bool {
		n.tick()
		return len(n.outbox) == 0
	}, "retry send did not complete")
	mu.Lock()
	sawGroupQuote := slices.Contains(routes, "POST /api/group/quote")
	mu.Unlock()
	if !sawGroupQuote {
		t.Fatalf("expected POST /api/group/quote on retry, routes=%v", routes)
	}

	// 4. E2EE no-downgrade guard: never send plaintext on an E2EE thread.
	n.isE2EEThread = func(id model.ID) bool { return id == "u55" }
	beforeCount := len(routes)
	if n.submit(operation{action: "send", id: "u55", direct: true, text: "không được hạ cấp"}) {
		t.Fatal("E2EE thread allowed plaintext submit")
	}
	mu.Lock()
	afterCount := len(routes)
	mu.Unlock()
	if afterCount != beforeCount {
		t.Fatal("E2EE guard sent plaintext request")
	}
}

func TestSyncKeepAliveStatusAndExtraRoutes(t *testing.T) {
	restoreSyncGlobals(t)
	// Do not inherit a store (or its background avatar lookup) from a UI test.
	groups = nil
	connectionDown.Store(false)
	var mu sync.Mutex
	var routes []string
	countRoute := func(want string) int {
		mu.Lock()
		defer mu.Unlock()
		n := 0
		for _, route := range routes {
			if route == want {
				n++
			}
		}
		return n
	}
	c := newMockSyncClient(t, "9009001", func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		routes = append(routes, r.Method+" "+r.URL.Path)
		mu.Unlock()
		switch r.URL.Path {
		case "/api/group/getgi/v2":
			return mockJSONResponse(r, `{"error_code":0,"data":{"groupId":"44","memberIds":["55","56"]}}`), nil
		case "/api/message/mforward":
			return mockJSONResponse(r, `{"error_code":0,"data":{"success":[{"toUid":"55","msgId":"5001"},{"toUid":"56","msgId":"5002"}]}}`), nil
		case "/api/group/mforward":
			return mockJSONResponse(r, `{"error_code":0,"data":{"success":[{"grid":"44","msgId":"4001"},{"grid":"45","msgId":"4002"}]}}`), nil
		}
		return mockJSONResponse(r, `{"error_code":0,"data":{"msgId":"9007199254740997001","clientId":"cid-extra","statusInfos":[]}}`), nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	n := startNetwork(ctx, c, &wg)
	defer func() {
		cancel()
		wg.Wait()
	}()
	online = n
	n.hidden = knownHiddenState()

	m := inbox.Message{ID: "9007199254740997001", ClientID: "c1", Self: true, Plain: true, Text: "mẫu"}
	cases := []struct {
		want string
		op   operation
	}{
		{"GET /keepalive", operation{action: "keepalive"}},
		{"POST /api/message/typing", operation{action: "typing", id: "u55", direct: true}},
		{"POST /api/group/typing", operation{action: "typing", id: "44"}},
		{"POST /api/message/getStatusMsg", operation{action: "status", id: "u55", direct: true, m: m}},
		{"POST /api/group/getStatusMsg", operation{action: "status", id: "44", m: m}},
		{"POST /api/message/forward", operation{action: "forward", id: "u55", direct: true, forwardMsgType: 2, forwardMsgInfo: `{"url":"https://photo.zadn.vn/1.jpg"}`}},
		{"POST /api/message/mforward", operation{action: "forward", id: "u55", direct: true, forwardMsgType: 1, forwardMsgInfo: `{"message":"hi"}`, forwardTargets: []model.ID{"u55", "u56"}}},
		{"POST /api/group/forward", operation{action: "forward", id: "44", forwardMsgType: 2, forwardMsgInfo: `{"url":"https://photo.zadn.vn/1.jpg"}`}},
		{"POST /api/group/mforward", operation{action: "forward", id: "44", forwardMsgType: 1, forwardMsgInfo: `{"message":"hi"}`, forwardTargets: []model.ID{"44", "45"}}},
		{"POST /api/message/multi_undo", operation{action: "multiUndo", id: "u55", direct: true, batch: []inbox.Message{m}}},
		{"POST /api/group/multi_undomsg", operation{action: "multiUndo", id: "44", batch: []inbox.Message{m}}},
		{"POST /api/message/deleteconver", operation{action: "deleteConversation", id: "u55", direct: true, m: m}},
		{"POST /api/group/deleteconver", operation{action: "deleteConversation", id: "44", m: m}},
	}
	for _, tc := range cases {
		mu.Lock()
		start := len(routes)
		mu.Unlock()
		if _, err := perform(ctx, c, &tc.op); err != nil {
			t.Fatalf("%s failed: %v", tc.want, err)
		}
		mu.Lock()
		got := slices.Clone(routes[start:])
		mu.Unlock()
		if !slices.Contains(got, tc.want) {
			t.Fatalf("action %s expected %s, got %v", tc.op.action, tc.want, got)
		}
	}

	// Cloud of Me typing must be a silent no-op (never hits /api/message/typing).
	beforeCloudTyping := countRoute("POST /api/message/typing")
	if _, err := perform(ctx, c, &operation{action: "typing", id: "u9009001", direct: true}); err != nil {
		t.Fatalf("cloud typing err: %v", err)
	}
	if countRoute("POST /api/message/typing") != beforeCloudTyping {
		t.Fatal("sent typing indicator to Cloud of Me")
	}

	// queryMessageStatus helper routes both direct and group cleanly.
	if st, err := n.queryMessageStatus(ctx, "44", false, model.ID(m.ID), m.ClientID); err != nil || st == nil {
		t.Fatalf("queryMessageStatus group failed: st=%v err=%v", st, err)
	}
	if st, err := n.queryMessageStatus(ctx, "u55", true, model.ID(m.ID), m.ClientID); err != nil || st == nil {
		t.Fatalf("queryMessageStatus direct failed: st=%v err=%v", st, err)
	}

	// Periodic tickKeepAlive skips while connectionDown == true, runs when online.
	const keepAliveRoute = "GET /keepalive"
	beforeKA := countRoute(keepAliveRoute)
	connectionDown.Store(true)
	due := time.Now().Add(-time.Second)
	n.sharing.keepAliveNext = due
	n.tickKeepAlive(time.Now())
	// A scheduled heartbeat sets both fields synchronously, before dispatch.
	if n.sharing.keepAliveDone != nil || !n.sharing.keepAliveNext.Equal(due) || countRoute(keepAliveRoute) != beforeKA {
		t.Fatal("keepalive scheduled or sent while connectionDown")
	}

	connectionDown.Store(false)
	n.tickKeepAlive(time.Now())
	waitUntil(t, 2*time.Second, func() bool {
		return countRoute(keepAliveRoute) == beforeKA+1
	}, "periodic keepalive did not fire")
	// Reap keepAliveDone result on next tick.
	waitUntil(t, time.Second, func() bool {
		n.tickKeepAlive(time.Now())
		return n.sharing.keepAliveDone == nil
	}, "keepalive done channel not drained")
	if countRoute(keepAliveRoute) != beforeKA+1 {
		t.Fatal("reconnect sent more than one keepalive")
	}
}

func TestEventEnterSendAndPrivacyGating(t *testing.T) {
	restoreSyncGlobals(t)
	var mu sync.Mutex
	var routes []string
	c := newMockSyncClient(t, "9009001", func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		routes = append(routes, r.Method+" "+r.URL.Path)
		mu.Unlock()
		return mockJSONResponse(r, `{"error_code":0,"data":{"msgId":"9007199254740998001","clientId":"cid-ev"}}`), nil
	})
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("u55", "Minh Anh", 0)
	s.Describe("44", "Nhóm thử", 4)
	s.Describe("u9009001", cloudOfMeTitle, 0)
	live = true
	local = nil
	W, H = 1000, 720
	infoOpen = false
	installGroups(s, 8)
	// Ensure clean in-memory organizer with default-OFF privacy toggles.
	groups.personal = &organizer{}

	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	n := startNetwork(ctx, c, &wg)
	defer func() {
		cancel()
		wg.Wait()
	}()
	online = n
	n.hidden = knownHiddenState()
	n.initSharing()
	n.current = "u55"
	selected = 0

	// 1. Typing, Delivered and Seen default ON matching Real Zalo PC; disabling Typing suppresses outgoing typing.
	if !personal().Sharing.Typing {
		t.Fatal("Sharing.Typing must default ON matching Real Zalo PC")
	}
	if !personal().Sharing.Delivered || !personal().Sharing.Seen {
		t.Fatalf("Delivered/Seen must default ON when privacy allows: %+v", personal().Sharing)
	}
	personal().Sharing.Typing = false
	focus = "draft"
	draft = "Đang gõ"
	if canSendTyping() {
		t.Fatal("typing allowed while Sharing.Typing is OFF")
	}

	// 2. Enter (13), Numpad Enter (1073741912), Shift+Enter newline, Send button click, thumbs-up click.
	keyWithMods(13, false, true) // Shift+Enter -> newline
	if draft != "Đang gõ\n" {
		t.Fatalf("Shift+Enter did not insert newline: %q", draft)
	}
	keyWithMods(1073741912, false, true) // Shift+Numpad Enter -> newline
	if draft != "Đang gõ\n\n" {
		t.Fatalf("Shift+NumpadEnter did not insert newline: %q", draft)
	}
	keyWithMods(1073741912, false, false) // Numpad Enter -> submit!
	if draft != "" {
		t.Fatalf("Numpad Enter did not submit draft: %q", draft)
	}
	waitUntil(t, 2*time.Second, func() bool {
		n.tick()
		return len(n.outbox) == 0
	}, "Numpad Enter send did not finish")

	// Click Send button with text.
	draft = "Gửi bằng nút"
	click(split()-20, H-30, false)
	if draft != "" {
		t.Fatalf("Send button click did not submit: %q", draft)
	}
	waitUntil(t, 2*time.Second, func() bool {
		n.tick()
		return len(n.outbox) == 0
	}, "Send button send did not finish")

	// Empty draft click on Send button sends 👍, and if blocked (E2EE), restores draft to "".
	n.isE2EEThread = func(id model.ID) bool { return id == "u55" }
	draft = ""
	click(split()-20, H-30, false)
	if draft != "" {
		t.Fatalf("failed thumbs-up send left 👍 stuck in draft: %q", draft)
	}
	n.isE2EEThread = nil

	// 3. Typing gating when Sharing.Typing = true.
	personal().Sharing.Typing = true
	windowFocused, windowHidden, windowMinimized = true, false, false
	focus = "draft"
	draft = "Xin chào"
	if !canSendTyping() {
		t.Fatal("expected typing allowed in active focused chat")
	}
	// Unfocused / minimized / hidden / locked / empty / CloudOfMe / E2EE must block typing.
	windowFocused = false
	if canSendTyping() {
		t.Fatal("typing allowed when unfocused")
	}
	windowFocused = true
	windowMinimized = true
	if canSendTyping() {
		t.Fatal("typing allowed when minimized")
	}
	windowMinimized = false
	windowHidden = true
	if canSendTyping() {
		t.Fatal("typing allowed when hidden")
	}
	windowHidden = false
	screenLock.mode = "unlock"
	if canSendTyping() {
		t.Fatal("typing allowed while app locked")
	}
	screenLock.mode = ""
	draft = "   "
	if canSendTyping() {
		t.Fatal("typing allowed on whitespace-only draft")
	}
	draft = "Xin chào"
	n.isE2EEThread = func(id model.ID) bool { return id == "u55" }
	if canSendTyping() {
		t.Fatal("typing allowed on E2EE thread")
	}
	n.isE2EEThread = nil
	choose(2) // Cloud of Me
	n.current = "u9009001"
	focus = "draft"
	draft = "Cloud note"
	if canSendTyping() {
		t.Fatal("typing allowed on Cloud of Me")
	}

	// 4. Seen gating: NEVER send Seen when unfocused/minimized/hidden/occluded/locked/E2EE/CloudOfMe/history-load!
	choose(0) // back to u55
	n.current = "u55"
	personal().Sharing.Seen = true
	personal().Sharing.Delivered = false
	n.sharing.enabled.Store(true)
	win = 1 // synthetic non-zero window handle for flag check
	var mockFlags uint32 = 0x200
	api.GetWindowFlags = func(uintptr) uint32 { return mockFlags }
	windowFocused, windowHidden, windowMinimized = true, false, false

	// E2EE incoming message must NEVER enqueue a receipt.
	n.queueReceipt("u55", model.Message{MsgID: "9007199254740998101", CliMsgID: "e2ee-c1", UIDFrom: "55", IDTo: "777", MsgType: model.MsgTypeText, TimestampMS: time.Now().UnixMilli(), IsE2EE: true})
	// Cloud of Me message must NEVER enqueue a receipt.
	n.queueReceipt("u9009001", model.Message{MsgID: "9007199254740998102", CliMsgID: "cl-c1", UIDFrom: "9009001", IDTo: "777", MsgType: model.MsgTypeText, TimestampMS: time.Now().UnixMilli()})
	// Valid incoming 1-1 message enqueues a pending seen receipt.
	msg := model.Message{MsgID: "9007199254740998103", CliMsgID: "ok-c1", UIDFrom: "55", IDTo: "777", MsgType: model.MsgTypeText, TimestampMS: time.Now().UnixMilli()}
	n.queueReceipt("u55", msg)
	hits = []messageHit{{x: navEnd + 20, y: top + 20, w: 120, h: 40, m: inbox.Message{ID: msg.MsgID.String(), ClientID: msg.CliMsgID}}}

	checkBlocked := func(name string, setup func(), teardown func()) {
		t.Helper()
		setup()
		mu.Lock()
		before := len(routes)
		mu.Unlock()
		n.sharing.next = time.Time{}
		n.drainActivitySafely(time.Now())
		time.Sleep(20 * time.Millisecond)
		mu.Lock()
		after := len(routes)
		mu.Unlock()
		teardown()
		if after != before {
			t.Fatalf("Seen receipt leaked while %s (routes=%v)", name, routes[before:])
		}
	}
	checkBlocked("unfocused", func() { windowFocused = false }, func() { windowFocused = true })
	checkBlocked("minimized", func() { windowMinimized = true }, func() { windowMinimized = false })
	checkBlocked("hidden", func() { windowHidden = true }, func() { windowHidden = false })
	checkBlocked("SDL minimized flag", func() { mockFlags = 0x240 }, func() { mockFlags = 0x200 })
	checkBlocked("SDL unfocused flag", func() { mockFlags = 0 }, func() { mockFlags = 0x200 })
	checkBlocked("app locked", func() { screenLock.mode = "unlock" }, func() { screenLock.mode = "" })
	checkBlocked("menu open", func() { menuItems = []menuEntry{{label: "Test"}} }, func() { menuItems = nil })
	checkBlocked("modal open", func() { modalTitle = "Xác nhận" }, func() { modalTitle = "" })
	checkBlocked("gallery open", func() { gallery = 0 }, func() { gallery = -1 })
	checkBlocked("filter open", func() { filter = true }, func() { filter = false })
	checkBlocked("settings open", func() { settings = true }, func() { settings = false })

	// Now window IS focused, visible, unlocked, unobstructed -> Seen MUST fire!
	n.sharing.next = time.Time{}
	n.drainActivitySafely(time.Now())
	waitUntil(t, 2*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return slices.Contains(routes, "POST /api/message/seenv2")
	}, "Seen receipt did not fire when window became active and unobstructed")
}

func encryptMockSessionControl(t *testing.T, plain, decryptKey string) string {
	t.Helper()
	key, err := base64.StdEncoding.DecodeString(decryptKey)
	if err != nil {
		t.Fatal(err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	pad := aes.BlockSize - len(plain)%aes.BlockSize
	in := append([]byte(plain), bytes.Repeat([]byte{byte(pad)}, pad)...)
	out := make([]byte, len(in))
	cipher.NewCBCEncrypter(block, make([]byte, aes.BlockSize)).CryptBlocks(out, in)
	return base64.StdEncoding.EncodeToString(out)
}

func TestSyncReactClearAndRawFrameAIPushes(t *testing.T) {
	restoreSyncGlobals(t)
	aiTools.reset()
	t.Cleanup(func() { aiTools.reset() })

	const mockKey = "MDEyMzQ1Njc4OWFiY2RlZg=="
	var mu sync.Mutex
	var captured []struct {
		route string
		body  string
	}
	c := newMockSyncClient(t, "9009001", func(r *http.Request) (*http.Response, error) {
		params := r.FormValue("params")
		plain, ok := decryptControlString(params, mockKey)
		if !ok {
			t.Errorf("failed to decrypt params for %s %s", r.Method, r.URL.Path)
		}
		mu.Lock()
		captured = append(captured, struct {
			route string
			body  string
		}{route: r.Method + " " + r.URL.Path, body: string(plain)})
		mu.Unlock()
		return mockJSONResponse(r, `{"error_code":0,"data":{"ok":1}}`), nil
	})
	// 1. Verify ReactClear sends rType=-1 and non-text MsgType (Photo -> CliMsgType=2) on 1-1 & Group.
	// Test the synchronous command before starting background profile hydration,
	// which legitimately makes its own HTTP requests on the same fake transport.
	ctx := context.Background()
	photoExtra := inbox.Metadata(model.Message{
		MsgID:   "9007199254740999001",
		MsgType: model.MsgTypePhoto,
		Attachment: &model.Attachment{
			Href:  "https://photo.zadn.vn/sample.jpg",
			Thumb: "https://photo.zadn.vn/thumb.jpg",
		},
	})
	photoMsg := inbox.Message{
		ID:       "9007199254740999001",
		ClientID: "1700000123456",
		Extra:    photoExtra,
	}
	tests := []struct {
		name      string
		op        operation
		wantRoute string
		wantRType int
		wantIcon  string
		wantMType int
	}{
		{"direct-clear", operation{action: "react", id: "u55", direct: true, m: photoMsg, icon: model.ReactClear}, "POST /api/message/reaction", -1, "", 2},
		{"group-clear", operation{action: "react", id: "44", direct: false, m: photoMsg, icon: model.ReactClear}, "POST /api/group/reaction", -1, "", 2},
		{"direct-heart", operation{action: "react", id: "u55", direct: true, m: photoMsg, icon: model.ReactHeart}, "POST /api/message/reaction", 5, "/-heart", 2},
	}
	for _, tc := range tests {
		mu.Lock()
		start := len(captured)
		mu.Unlock()
		if _, err := perform(ctx, c, &tc.op); err != nil {
			t.Fatalf("%s failed: %v", tc.name, err)
		}
		mu.Lock()
		got := captured[start:]
		mu.Unlock()
		if len(got) != 1 || got[0].route != tc.wantRoute {
			t.Fatalf("%s expected %s, got %+v", tc.name, tc.wantRoute, got)
		}
		var outer struct {
			ReactList []struct {
				Message string `json:"message"`
			} `json:"react_list"`
		}
		if err := json.Unmarshal([]byte(got[0].body), &outer); err != nil || len(outer.ReactList) != 1 {
			t.Fatalf("%s invalid react payload: %s err=%v", tc.name, got[0].body, err)
		}
		var inner struct {
			RType int    `json:"rType"`
			RIcon string `json:"rIcon"`
			RMsg  []struct {
				MsgType int `json:"msgType"`
			} `json:"rMsg"`
		}
		if err := json.Unmarshal([]byte(outer.ReactList[0].Message), &inner); err != nil || len(inner.RMsg) != 1 {
			t.Fatalf("%s invalid inner react message: %s err=%v", tc.name, outer.ReactList[0].Message, err)
		}
		if inner.RType != tc.wantRType || inner.RIcon != tc.wantIcon || inner.RMsg[0].MsgType != tc.wantMType {
			t.Fatalf("%s got rType=%d rIcon=%q msgType=%d; want rType=%d rIcon=%q msgType=%d",
				tc.name, inner.RType, inner.RIcon, inner.RMsg[0].MsgType, tc.wantRType, tc.wantIcon, tc.wantMType)
		}
	}

	// 2. Verify OnRawFrame cmd 600..603 routes voice2text (convert_finish) & translate pushes to aiTools.
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	n := startNetwork(ctx, c, &wg)
	defer func() {
		cancel()
		wg.Wait()
	}()
	online = n
	n.hidden = knownHiddenState()
	v2tKey := aiMessageKey("u55", "m-voice-1")
	aiTools.mu.Lock()
	aiTools.transcripts[v2tKey] = inlineTranscript{
		ThreadID: "u55",
		MsgID:    "m-voice-1",
		Phase:    v2tAwaitingResult,
		ReqID:    "v2t-req-42",
		Visible:  true,
	}
	aiTools.v2tByReq["v2t-req-42"] = v2tKey
	aiTools.suggestByReq["sug-req-9"] = translateSuggestResult{
		ReqID:    "sug-req-9",
		Original: "Hello",
		SrcLang:  "en",
		DstLang:  "vi",
		Pending:  true,
	}
	aiTools.mu.Unlock()

	// Plaintext controls[] voice2text push on cmd 601.
	v2tFrame := `{"controls":[{"content":{"act":"convert_finish","act_type":"voice2text","data":{"req_id":"v2t-req-42","err":0,"text":"Xin chào mọi người","has_more":false}}}]}`
	if err := c.Handle.Dispatch(ctx, event.RawFrame{Cmd: 601, SubCmd: 0, Payload: json.RawMessage(v2tFrame)}); err != nil {
		t.Fatal(err)
	}
	// AES-CBC encrypted translate control push on cmd 602 (mirrors live WS wire payload before unwrapSocketPayload).
	translatePlain := `{"controls":[` +
		`{"content":{"act":"update_setting","act_type":"translate","data":{"threadId":"55","type":0,"settings":{"suggest":1,"auto":1,"srcLang":"en","desLang":"vi"}}}},` +
		`{"content":{"act":"suggest_translate_resp","act_type":"translate","data":{"reqId":"sug-req-9","text":"Xin chào"}}}` +
		`]}`
	enc := encryptMockSessionControl(t, translatePlain, mockKey)
	if err := c.Handle.Dispatch(ctx, event.RawFrame{Cmd: 602, SubCmd: 0, Payload: json.RawMessage(`{"data":"` + enc + `"}`)}); err != nil {
		t.Fatal(err)
	}

	waitUntil(t, time.Second, func() bool {
		n.tick()
		aiTools.mu.Lock()
		rec := aiTools.transcripts[v2tKey]
		st, hasSt := aiTools.settings["55"]
		sug := aiTools.suggestByReq["sug-req-9"]
		aiTools.mu.Unlock()
		return rec.Phase == v2tSuccess && rec.Text == "Xin chào mọi người" &&
			hasSt && st.Auto == 1 && st.DstLang == "vi" &&
			!sug.Pending && sug.Translated == "Xin chào"
	}, "OnRawFrame voice2text/translate control pushes were not routed to aiTools")
}
