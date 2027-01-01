package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/draw"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	qrcode "github.com/skip2/go-qrcode"
	"zalo-go/internal/inbox"
)

func TestLoginVisual(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	oldW, oldH, oldLive, oldTheme := W, H, live, theme
	defer func() { W, H, live, theme = oldW, oldH, oldLive, oldTheme }()
	live = true
	theme = day
	initSDL(true)
	defer shutdown()
	if W != 420 || H != 644 {
		t.Fatal("login size")
	}
	// This code represents fixed test text only. No Zalo connection or session.
	data, e := qrcode.Encode("Zalo Go offline layout fixture - not a login code - 0123456789 abcdefghijklmnopqrstuvwxyz 0123456789", qrcode.Medium, 250)
	if e != nil {
		t.Fatal(e)
	}
	src, e := png.Decode(bytes.NewReader(data))
	if e != nil {
		t.Fatal(e)
	}
	im := image.NewNRGBA(src.Bounds())
	draw.Draw(im, im.Bounds(), src, image.Point{}, draw.Src)
	qr := makeTexture(250, 250)
	defer api.DestroyTexture(qr)
	check(api.UpdateTexture(qr, nil, &im.Pix[0], int32(im.Stride)))
	renderLogin(qr, "", false, false)
	if os.Getenv("SNAP_SAMPLE") == "1" {
		snap("sample-login.png")
	}
	pix := make([]byte, W*H*4)
	check(api.RenderReadPixels(renderer, nil, rgba32, &pix[0], int32(W*4)))
	blue, dark := 0, 0
	for y := 0; y < H; y++ {
		for x := 0; x < W; x++ {
			i := 4 * (y*W + x)
			if y >= 100 && y < 132 && pix[i] < 50 && pix[i+2] > 240 {
				blue++
			}
			if x >= 85 && x < 335 && y >= 204 && y < 454 && pix[i] < 50 {
				dark++
			}
		}
	}
	if blue < 250 || dark < 10000 {
		t.Fatalf("logo or fixture missing, %d %d", blue, dark)
	}
	renderLogin(0, "Chờ xác nhận", false, false)
	renderLogin(0, "", true, true)
}
func TestStyledText(t *testing.T) {
	s := "𝐓𝐡𝐨̂𝐧𝐠 𝐛𝐚́𝐨"
	if got := displayText(s); got != "Thông báo" {
		t.Fatalf("normalization %s", got)
	}
	for _, str := range []string{"🔥", "✅", "❤️", "🇻🇳", "/-li", "👍"} {
		p := pieces(str)
		if len(p) != 1 || p[0].icon[1] == 0 {
			t.Errorf("missing %q", str)
			continue
		}
		if emojiImage(p[0].icon).Bounds().Dx() != 32 {
			t.Fatal("invalid icon")
		}
	}
	if n := len(wrapText(strings.Repeat("Lịch hẹn cuối tuần 🔥 ", 8), 172, 32)); n < 4 {
		t.Fatalf("wrap %d", n)
	}
	for _, line := range wrapText(strings.Repeat("Đợt kiểm tra 2026 /-li 🇻🇳 ", 22), 185, 20) {
		if !utf8.ValidString(line) || width(line, 15, 0) > 185 {
			t.Fatal("invalid wrap", line)
		}
	}
	if avatarURL("http://example.org/a.png") || avatarURL("https://zadn.vn.invalid/a") || avatarURL("https://bad.example@zadn.vn/p") || !avatarURL("https://avatar.zadn.vn/a") {
		t.Fatal("unsafe avatar destination")
	}
	payload, _ := files.ReadFile("assets/a0.jpg")
	if avatarDecode(payload) == nil || decodePreview(payload) == nil || decodePreview([]byte("bad")) != nil || avatarDecode([]byte("bad")) != nil {
		t.Fatal("image validation")
	}
}
func TestSampleRoundTrip(t *testing.T) {
	oldPeople, oldSelected, oldGroup, oldLocal, oldDraft, oldFocus, oldInfo := people, selected, groups, local, draft, focus, infoOpen
	defer func() {
		people, selected, groups, local, draft, focus, infoOpen = oldPeople, oldSelected, oldGroup, oldLocal, oldDraft, oldFocus, oldInfo
		replyTo = nil
		menuItems = nil
		searchInChat = false
		findText = ""
		modalTitle = ""
		toast = ""
		query = ""
		offset = 0
	}()
	path := filepath.Join(t.TempDir(), "sample.db")
	db, e := openSample(path)
	if e != nil {
		t.Fatal(e)
	}
	local = db
	defer func() { local.Close() }()
	groups = &groupView{}
	people = nil
	selected = 3
	db.selectThread(3)
	if len(groups.order) != 12 || len(groups.page) != 5 || groups.page[3].Image != 1 {
		t.Fatal("seed")
	}
	draft = "Viết dở tiếng Việt"
	choose(0)
	if len(groups.board) != 1 {
		t.Fatal("board missing")
	}
	choose(3)
	if draft != "Viết dở tiếng Việt" {
		t.Fatal("lost draft")
	}
	openContext(navW+40, listY+18)
	if len(menuItems) < 5 {
		t.Fatal("conversation context menu")
	}
	menuItems = nil
	invoke := func(label string) {
		t.Helper()
		for _, item := range menuItems {
			if item.label == label {
				menuItems = nil
				item.action()
				return
			}
		}
		t.Fatalf("missing item %q", label)
	}
	target := groups.page[0]
	messageMenu(target, 0, 0)
	invoke("Trả lời")
	draft = "Đã nhận ✅"
	submit()
	if groups.page[0].Text != "Đã nhận ✅" || groups.page[0].Quote != target.Text || draft != "" {
		t.Fatal("reply")
	}
	messageMenu(groups.page[0], 0, 0)
	invoke("Ghim tin nhắn")
	if len(groups.board) != 1 {
		t.Fatal("pin")
	}
	reactMenu(groups.page[0], 0, 0)
	invoke("👍 Thích")
	if groups.page[0].Reaction != "👍" {
		t.Fatal("reaction")
	}
	messageMenu(groups.page[0], 0, 0)
	invoke("Chia sẻ")
	p := requireForwardDialog(t)
	p.toggle(groups.rows[0].ID)
	p.confirm()
	if sheet != nil {
		t.Fatalf("forward did not complete: %s", sheet.status)
	}
	pinConversation(3)
	muteConversation(3)
	draft = "Nháp còn lại"
	local.saveDraft()
	if e = local.Close(); e != nil {
		t.Fatal(e)
	}
	local, e = openSample(path)
	if e != nil {
		t.Fatal(e)
	}
	local.selectThread(3)
	if draft != "Nháp còn lại" || !groups.rows[3].Pinned || !groups.rows[3].Muted || len(groups.board) != 1 || groups.page[0].Reaction != "👍" {
		t.Fatal("reopen")
	}
	choose(0)
	if groups.page[0].Text != "Đã nhận ✅" {
		t.Fatal("forward")
	}
	choose(7)
	startFind()
	findText = "Việc số 1 ·"
	findNext(1)
	if !strings.HasPrefix(groups.page[groups.pageOffset].Text, "Việc số 1 ·") {
		t.Fatal("search past first page")
	}
	groups.latest()
	for range 33 {
		groups.scroll(1)
	}
	if groups.dbOffset != 64 {
		t.Fatal("older page")
	}
	for range 34 {
		groups.scroll(-1)
	}
	if groups.dbOffset != 0 || groups.pageOffset != 0 {
		t.Fatal("back to latest")
	}
	other, err := openSample(path)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if _, err = other.Exec("UPDATE threads SET name='Thiết bị 2' WHERE id=7"); err != nil {
		t.Fatal(err)
	}
	if !local.changed() {
		t.Fatal("other device change not detected")
	}
	local.reload()
	if people[7].name != "Thiết bị 2" {
		t.Fatal("failed to sync")
	}
}
func TestHistoryAndBoard(t *testing.T) {
	raw := json.RawMessage("{\"groupMsgs\":[{\"msgId\":\"21\",\"idTo\":\"g77\",\"uidFrom\":0,\"content\":\"xin chào\",\"msgType\":\"webchat\",\"ts\":\"42\"},{\"msgId\":22,\"idTo\":\"g11\",\"content\":\"different group\"}]}")
	h, ok := decodeHistory(raw, "9", "77")
	if !ok || len(h) != 1 || !h[0].Self || h[0].Text != "xin chào" {
		t.Fatal("history")
	}
	v := mergeHistory([]inbox.Message{{ID: "21", Text: "live", At: 42}, {ID: "23", At: 100}}, h)
	if len(v) != 2 || v[0].ID != "23" || v[1].Text != "live" {
		t.Fatal("merge")
	}
	pins, version, ok := decodePins(json.RawMessage("{\"boardVersion\":99,\"items\":[{\"type\":2,\"id\":123,\"params\":\"{\\\"global_msg_id\\\":\\\"21\\\",\\\"title\\\":\\\"Ghim\\\"}\"}]}"))
	if !ok || version != 99 || len(pins) != 1 || pins[0].Text != "Ghim" || pins[0].TopicID != "123" || pins[0].ID != "21" {
		t.Fatal("decode pins")
	}
	s := inbox.NewPrivate()
	defer s.Close()
	applyPreviews(raw, "9", s)
	if s.Stats().Unread != 0 || s.Stats().Groups != 2 {
		t.Fatal("preload changed unread")
	}
}
func TestStaleSyncResults(t *testing.T) {
	before, sel := groups, selected
	defer func() { groups = before; selected = sel }()
	groups = &groupView{rows: []inbox.Row{{ID: "1"}, {ID: "2"}}}
	selected = 1
	n := network{current: "2", sequence: 3, ready: make(chan syncResult, 1), ctx: context.Background()}
	n.ready <- syncResult{seq: 2, id: "1", history: []inbox.Message{{Text: "old group"}}, historyOK: true}
	if n.tick() || len(groups.history) > 0 {
		t.Fatal("late response crossed groups")
	}
	n.due = time.Now().Add(time.Hour)
	n.ready <- syncResult{seq: 2, id: "2", pinsOK: true, board: []inbox.Message{{Text: "old board"}}}
	if n.tick() || len(groups.board) > 0 {
		t.Fatal("stale board")
	}
}

type mockWindowHost struct {
	hidden    bool
	minimized bool
	focused   bool
	raised    int
	pulsed    int
	restored  int
	titles    []string
	flashes   []int32
	quitCalls int
}

func (w *mockWindowHost) Hide()             { w.hidden = true; w.focused = false }
func (w *mockWindowHost) Show()             { w.hidden = false }
func (w *mockWindowHost) Restore()          { w.minimized = false; w.restored++ }
func (w *mockWindowHost) Minimize()         { w.minimized = true; w.focused = false }
func (w *mockWindowHost) Raise()            { w.raised++; w.focused = true }
func (w *mockWindowHost) PulseOnTop()       { w.pulsed++ }
func (w *mockWindowHost) SetTitle(s string) { w.titles = append(w.titles, s) }
func (w *mockWindowHost) Flash(op int32)    { w.flashes = append(w.flashes, op) }
func (w *mockWindowHost) IsFocused() bool   { return w.focused }
func (w *mockWindowHost) IsMinimized() bool { return w.minimized }
func (w *mockWindowHost) RequestQuit()      { w.quitCalls++ }

type mockTrayBackend struct {
	started  bool
	closed   bool
	onAction func(trayAction)
	updates  []trayState
}

func (b *mockTrayBackend) Start(onAction func(trayAction)) error {
	b.started = true
	b.onAction = onAction
	return nil
}
func (b *mockTrayBackend) Update(s trayState) error {
	b.updates = append(b.updates, s)
	return nil
}
func (b *mockTrayBackend) Close() error {
	b.closed = true
	return nil
}

type mockNotifyDriver struct {
	shown  []osNotification
	closed []string
	seq    int
	err    error
}

func (d *mockNotifyDriver) Show(_ context.Context, n osNotification) (string, error) {
	if d.err != nil {
		return "", d.err
	}
	d.seq++
	d.shown = append(d.shown, n)
	return "ext-" + n.ID, nil
}
func (d *mockNotifyDriver) Close(_ context.Context, id string) error {
	d.closed = append(d.closed, id)
	return nil
}

func resetDesktopTestState(t *testing.T) *desktopManager {
	t.Helper()
	oldOS := desktopOS
	oldLock := screenLock
	oldExit := exitRequested
	m := newDesktopManager()
	desktopOS = m
	screenLock = screenLockState{lastInput: time.Now()}
	exitRequested = false
	t.Cleanup(func() {
		desktopOS = oldOS
		screenLock = oldLock
		exitRequested = oldExit
	})
	return m
}

func newMockSettingClient(t *testing.T, handler func(*http.Request) (*http.Response, error)) *zalo.Client {
	t.Helper()
	dir := t.TempDir()
	snap := zalo.SessionSnapshot{
		Version:    1,
		SelfID:     "777",
		DecryptKey: "MDEyMzQ1Njc4OWFiY2RlZg==",
		ServiceDomains: map[string]string{
			"auth":          "https://mock.invalid",
			"recent_search": "https://mock.invalid",
			"banner":        "https://mock.invalid",
			"profile":       "https://mock.invalid",
		},
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "mock-setting.json")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	client, err := zalo.NewClient(zalo.Config{
		SessionFile: path,
		HTTPClient:  &http.Client{Transport: fakeTransport(handler)},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func TestTrayLifecycleCloseAndQuit(t *testing.T) {
	testSocialState(t)
	m := resetDesktopTestState(t)
	winHost := &mockWindowHost{focused: true}
	tray := &mockTrayBackend{}
	m.window = winHost
	m.init(tray, nil)
	if !tray.started || !m.trayActive {
		t.Fatal("tray backend did not start")
	}

	// Close button hides to tray instead of quitting (Zalo PC j6F3.js:1074-1101).
	if m.handleCloseRequest() {
		t.Fatal("close should hide to tray when CloseToTray is enabled")
	}
	if !winHost.hidden || !m.hiddenToTray || winHost.quitCalls != 0 {
		t.Fatal("window was not hidden to tray cleanly")
	}

	// Verify exact Zalo PC tray menu labels.
	if len(tray.updates) == 0 {
		t.Fatal("expected tray state update on hide")
	}
	menu := tray.updates[len(tray.updates)-1].Menu
	if len(menu) != 3 || menu[0].Label != "Mở Zalo" || menu[1].Label != "Ẩn xuống khay hệ thống" || menu[1].Enabled || menu[2].Label != "Thoát" {
		t.Fatalf("unexpected tray menu while hidden: %+v", menu)
	}

	// Clicking "Mở Zalo" from tray restores minimized window and focuses.
	winHost.minimized = true
	shownCallback := false
	m.onShowFromTray = func() { shownCallback = true }
	tray.onAction(trayActionOpen)
	if !m.tick(time.Now()) {
		t.Fatal("expected tray open action to be processed")
	}
	if winHost.hidden || winHost.minimized || winHost.restored != 1 || winHost.raised != 1 || !shownCallback {
		t.Fatalf("showFromTray did not restore/raise window: %+v", winHost)
	}

	// Enable 6-digit app lock -> tray menu adds "Khóa màn hình".
	screenLock.prefs = screenLockPrefs{Salt: make([]byte, 16), Verifier: make([]byte, 32)}
	m.syncUnreadBadge(time.Now())
	menu = tray.updates[len(tray.updates)-1].Menu
	hasLock := false
	for _, it := range menu {
		if it.ID == trayActionLock && it.Label == "Khóa màn hình" {
			hasLock = true
		}
	}
	if !hasLock {
		t.Fatalf("expected lock menu entry when app lock enabled: %+v", menu)
	}

	// Tray "Thoát" pushes clean SDL quit without setting exitRequested (keeps session).
	tray.onAction(trayActionQuit)
	m.tick(time.Now())
	if winHost.quitCalls != 1 || exitRequested {
		t.Fatalf("tray quit must request clean quit without wiping session: quits=%d exitRequested=%v", winHost.quitCalls, exitRequested)
	}
	if !m.handleCloseRequest() {
		t.Fatal("close must proceed after tray quit")
	}

	// With CloseToTray disabled, close quits immediately.
	m.quitting = false
	m.prefs.CloseToTray = false
	if !m.handleCloseRequest() {
		t.Fatal("close should quit when CloseToTray is false")
	}
	m.shutdown()
	if !tray.closed {
		t.Fatal("tray backend not closed on shutdown")
	}
}

func TestTrayUnreadBadgeFlashAndPrivacy(t *testing.T) {
	testSocialState(t)
	m := resetDesktopTestState(t)
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.Local)
	m.nowFn = func() time.Time { return now }

	winHost := &mockWindowHost{focused: false}
	tray := &mockTrayBackend{}
	m.window = winHost
	m.init(tray, nil)

	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("10", "Nhóm Công Việc", 5)
	s.Describe("20", "Hội Thoại Ẩn", 2)
	installGroups(s, 2)
	online = &network{hidden: knownHiddenState()}
	online.hidden.snapshot.Threads["20"] = true
	groups.rows[0].Unread = 3
	groups.rows[1].Unread = 9 // hidden chat MUST NOT count!

	m.syncUnreadBadge(now)
	st := tray.updates[len(tray.updates)-1]
	if st.BadgeCount != 3 || st.BadgeText != "3" || st.Tooltip != "Zalo (3 tin nhắn chưa đọc)" {
		t.Fatalf("hidden unread leaked or badge wrong: %+v", st)
	}
	if len(winHost.titles) == 0 || winHost.titles[len(winHost.titles)-1] != "(3) Zalo" {
		t.Fatalf("unexpected window title: %v", winHost.titles)
	}
	if len(winHost.flashes) != 1 || winHost.flashes[0] != 1 {
		t.Fatalf("expected taskbar flash on unfocused unread increase, got %v", winHost.flashes)
	}

	// Exceeding 5 formats badge as "5+".
	now = now.Add(5 * time.Second)
	groups.rows[0].Unread = 8
	m.syncUnreadBadge(now)
	st = tray.updates[len(tray.updates)-1]
	if st.BadgeCount != 8 || st.BadgeText != "5+" {
		t.Fatalf("expected 5+ badge for 8 unread, got %+v", st)
	}

	// Engaging 6-digit App Lock MUST hide unread badge, reset title/tooltip, and stop flash.
	screenLock.prefs = screenLockPrefs{Salt: make([]byte, 16), Verifier: make([]byte, 32)}
	screenLock.start("unlock")
	st = tray.updates[len(tray.updates)-1]
	if st.BadgeCount != 0 || st.BadgeText != "" || st.Tooltip != "Zalo" || !st.Locked {
		t.Fatalf("locked tray state leaked unread info: %+v", st)
	}
	if winHost.titles[len(winHost.titles)-1] != "Zalo" {
		t.Fatalf("locked window title leaked unread count: %v", winHost.titles)
	}
	if winHost.flashes[len(winHost.flashes)-1] != 0 {
		t.Fatalf("expected flash stop (0) when locked, got %v", winHost.flashes)
	}
}

func TestDesktopNotificationsClickAndZeroLeak(t *testing.T) {
	testSocialState(t)
	m := resetDesktopTestState(t)
	fastAppLockPBKDF2(t)
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.Local)
	m.nowFn = func() time.Time { return now }

	winHost := &mockWindowHost{hidden: true}
	driver := &mockNotifyDriver{}
	m.window = winHost
	m.init(nil, driver)

	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("100", "Nhóm Dự Án", 5)
	s.Describe("200", "Bạn Thân", 0)
	s.Describe("300", "Bí Mật Ẩn", 2)
	s.Describe("400", "Nhóm Đã Tắt Tiếng", 4)
	installGroups(s, 4)
	online = &network{
		hidden: knownHiddenState(),
		mutes:  map[model.ID]int64{"400": now.Add(time.Hour).Unix()},
	}
	online.hidden.snapshot.Threads["300"] = true
	selected = 0

	// 1. Muted (timed & indefinite) and hidden conversations MUST NOT emit OS notifications; expired mute emits normally.
	if _, ok := m.notifyIncoming("400", 1); ok {
		t.Fatal("muted chat emitted OS notification")
	}
	online.mutes["400"] = -1
	if _, ok := m.notifyIncoming("400", 1); ok {
		t.Fatal("indefinitely muted chat emitted OS notification")
	}
	if _, ok := m.notifyIncoming("300", 1); ok {
		t.Fatal("hidden chat leaked OS notification")
	}
	if len(driver.shown) != 0 {
		t.Fatalf("unexpected notifications emitted: %+v", driver.shown)
	}
	// Expired mute timestamp MUST allow notification again.
	online.mutes["400"] = now.Add(-time.Minute).Unix()
	if _, ok := m.notifyIncoming("400", 1); !ok {
		t.Fatal("expired mute suppressed OS notification")
	}
	online.mutes["400"] = now.Add(time.Hour).Unix()
	driver.shown = nil
	driver.closed = nil
	m.clearActiveNotifications()
	driver.closed = nil

	// 2. Normal unlocked chat emits conversation title without message body, replaces same tag.
	id1, ok := m.notifyIncoming("200", 1)
	if !ok || len(driver.shown) != 1 || driver.shown[0].Title != "Bạn Thân" || driver.shown[0].Body != "Bạn có tin nhắn mới" {
		t.Fatalf("unexpected first notification: ok=%v shown=%+v", ok, driver.shown)
	}
	id2, ok := m.notifyIncoming("200", 2)
	if !ok || len(driver.shown) != 2 || driver.shown[1].ReplacesID != "ext-"+id1 || len(driver.closed) != 1 {
		t.Fatalf("expected tag replacement for same chat: id1=%s id2=%s shown=%+v closed=%v", id1, id2, driver.shown, driver.closed)
	}

	// 3. Clicking notification restores window from tray and opens EXACT conversation ("200" = slot 1).
	m.queueNotificationClick(id2)
	if !m.tick(now) {
		t.Fatal("notification click not processed")
	}
	if winHost.hidden || selected != 1 || groups.rows[selected].ID != "200" {
		t.Fatalf("notification click did not open exact conversation: hidden=%v selected=%d", winHost.hidden, selected)
	}

	// 4. HideName hides sender/group name and masks tag.
	personal().Alerts.HideName = true
	if _, ok := m.notifyIncoming("100", 1); !ok || driver.shown[len(driver.shown)-1].Title != "Zalo" || driver.shown[len(driver.shown)-1].Tag != "zalo-private" || !driver.shown[len(driver.shown)-1].PrivacyMasked {
		t.Fatalf("HideName leaked chat title or tag: %+v", driver.shown[len(driver.shown)-1])
	}
	personal().Alerts.HideName = false

	// 5. Locked app: clears active notifications, masks new ones with zero sender/group/thread leak,
	// and defers click navigation until 6-digit PIN unlock!
	salt := make([]byte, 16)
	screenLock.prefs = screenLockPrefs{Salt: salt, Verifier: pinVerifier([]byte("123456"), salt)}
	screenLock.start("unlock")
	selected = 0
	winHost.hidden = true

	lockedID, ok := m.notifyIncoming("100", 3)
	if !ok {
		t.Fatal("expected generic notification while locked")
	}
	last := driver.shown[len(driver.shown)-1]
	if last.Title != "Zalo" || last.Body != "Bạn có tin nhắn mới" || last.Tag != "zalo-locked" || !last.PrivacyMasked {
		t.Fatalf("locked notification leaked info: %+v", last)
	}
	if strings.Contains(last.Title+last.Body+last.Tag, "Nhóm Dự Án") || strings.Contains(last.Title+last.Body+last.Tag, "100") {
		t.Fatalf("locked notification leaked conversation identity: %+v", last)
	}
	// Click while locked: raises lock screen but MUST NOT switch conversation yet!
	if !m.handleNotificationClick(lockedID) {
		t.Fatal("locked notification click should be accepted")
	}
	if winHost.hidden || selected != 0 || !screenLock.open() {
		t.Fatalf("locked notification click must stay locked without opening thread: hidden=%v selected=%d", winHost.hidden, selected)
	}
	// Unlock with correct 6-digit PIN -> opens exact deferred thread ("100" = slot 0; test switching to slot 1 via fresh notification).
	selected = 1
	m.pendingNotifThread = "100"
	screenLock.digits = []byte("123456")
	screenLock.submit()
	if screenLock.open() || selected != 0 || groups.rows[selected].ID != "100" {
		t.Fatalf("unlock did not open deferred notification thread: open=%v selected=%d", screenLock.open(), selected)
	}

	// 6. Verify OS command generation (Linux gdbus + notify-send fallback & Windows XML-escaped toast).
	var calls [][]string
	linuxDriver := execNotifyDriver{
		goos: "linux",
		runCmd: func(_ context.Context, name string, args ...string) ([]byte, error) {
			calls = append(calls, append([]string{name}, args...))
			if name == "gdbus" && slices.Contains(args, "org.freedesktop.Notifications.Notify") {
				return []byte("(uint32 42,)\n"), nil
			}
			return nil, nil
		},
	}
	ext, err := linuxDriver.Show(context.Background(), osNotification{ID: "n1", Title: "Zalo Go", Body: "Bạn có tin nhắn mới"})
	if err != nil || ext != "42" {
		t.Fatalf("linux gdbus notify failed: ext=%q err=%v", ext, err)
	}
	if err := linuxDriver.Close(context.Background(), "42"); err != nil {
		t.Fatalf("linux gdbus close failed: %v", err)
	}
	winCalls := 0
	winDriver := execNotifyDriver{
		goos: "windows",
		runCmd: func(_ context.Context, name string, args ...string) ([]byte, error) {
			winCalls++
			if name != "powershell.exe" {
				t.Fatalf("unexpected win notify binary: %s", name)
			}
			cmdText := args[len(args)-1]
			if strings.Contains(cmdText, "<script>") {
				t.Fatal("unescaped XML in Windows toast command")
			}
			return nil, nil
		},
	}
	if _, err := winDriver.Show(context.Background(), osNotification{ID: "n2", Title: "<script>bad&title</script>", Body: "Bạn có tin nhắn mới", Tag: "conv:1"}); err != nil || winCalls != 1 {
		t.Fatalf("windows toast driver failed: calls=%d err=%v", winCalls, err)
	}
}

func TestDesktopAutostartWindowsAndLinuxMock(t *testing.T) {
	ctx := context.Background()

	// Linux XDG autostart & protocol desktop file inside temp dirs ONLY (never real host ~/.config).
	cfgDir := filepath.Join(t.TempDir(), "config")
	dataDir := filepath.Join(t.TempDir(), "data")
	var linuxCmds [][]string
	linuxAuto := autostartManager{
		goos:      "linux",
		execPath:  func() (string, error) { return "/opt/Zalo Go/zalo-go $100%", nil },
		configDir: func() (string, error) { return cfgDir, nil },
		dataDir:   func() (string, error) { return dataDir, nil },
		runCmd: func(_ context.Context, name string, args ...string) ([]byte, error) {
			linuxCmds = append(linuxCmds, append([]string{name}, args...))
			return nil, nil
		},
	}
	if on, err := linuxAuto.IsEnabled(ctx); err != nil || on {
		t.Fatalf("expected initially disabled on linux: on=%v err=%v", on, err)
	}
	if err := linuxAuto.SetEnabled(ctx, true); err != nil {
		t.Fatalf("linux autostart enable failed: %v", err)
	}
	if on, err := linuxAuto.IsEnabled(ctx); err != nil || !on {
		t.Fatalf("expected enabled after SetEnabled(true): on=%v err=%v", on, err)
	}
	raw, err := os.ReadFile(filepath.Join(cfgDir, "autostart", "zalo-go.desktop"))
	if err != nil {
		t.Fatal(err)
	}
	content := string(raw)
	if !strings.Contains(content, `Exec="/opt/Zalo Go/zalo-go \$100%%"`) || !strings.Contains(content, "X-GNOME-Autostart-enabled=true") {
		t.Fatalf("unexpected desktop entry content:\n%s", content)
	}
	if err := linuxAuto.SetEnabled(ctx, false); err != nil {
		t.Fatalf("linux autostart disable failed: %v", err)
	}
	if on, err := linuxAuto.IsEnabled(ctx); err != nil || on {
		t.Fatalf("expected disabled after SetEnabled(false): on=%v err=%v", on, err)
	}
	// Idempotent disable when already absent.
	if err := linuxAuto.SetEnabled(ctx, false); err != nil {
		t.Fatalf("idempotent disable failed: %v", err)
	}
	if err := linuxAuto.RegisterProtocolHandler(ctx); err != nil {
		t.Fatalf("linux protocol handler registration failed: %v", err)
	}
	protoRaw, err := os.ReadFile(filepath.Join(dataDir, "applications", "zalo-go-url.desktop"))
	if err != nil || !strings.Contains(string(protoRaw), "MimeType=x-scheme-handler/zalo;") || !strings.Contains(string(protoRaw), "-- %u") {
		t.Fatalf("invalid linux protocol desktop file: err=%v content=%s", err, string(protoRaw))
	}
	if len(linuxCmds) != 1 || linuxCmds[0][0] != "xdg-mime" {
		t.Fatalf("expected xdg-mime registration call, got %v", linuxCmds)
	}

	// Windows Registry autostart & protocol registration using mock runner (ZERO host registry mutation!).
	regStore := map[string]string{}
	winAuto := autostartManager{
		goos:     "windows",
		execPath: func() (string, error) { return `C:\Program Files\ZaloGo\ZaloGo.exe`, nil },
		runCmd: func(_ context.Context, name string, args ...string) ([]byte, error) {
			if name != "reg.exe" || len(args) < 2 {
				return nil, errors.New("unexpected command")
			}
			op, key := args[0], args[1]
			switch op {
			case "query":
				if v, ok := regStore[key+"::"+args[3]]; ok {
					return []byte("    " + args[3] + "    REG_SZ    " + v), nil
				}
				return []byte("ERROR: The system was unable to find the specified registry key or value."), errors.New("exit status 1")
			case "add":
				valName := "(Default)"
				var valData string
				for i := 2; i < len(args); i++ {
					if args[i] == "/v" && i+1 < len(args) {
						valName = args[i+1]
					}
					if args[i] == "/d" && i+1 < len(args) {
						valData = args[i+1]
					}
				}
				regStore[key+"::"+valName] = valData
				return []byte("The operation completed successfully."), nil
			case "delete":
				delete(regStore, key+"::"+args[3])
				return []byte("The operation completed successfully."), nil
			}
			return nil, errors.New("unknown reg op")
		},
	}
	if on, err := winAuto.IsEnabled(ctx); err != nil || on {
		t.Fatalf("expected windows autostart initially off: on=%v err=%v", on, err)
	}
	if err := winAuto.SetEnabled(ctx, true); err != nil {
		t.Fatalf("windows autostart enable failed: %v", err)
	}
	if on, err := winAuto.IsEnabled(ctx); err != nil || !on {
		t.Fatalf("expected windows autostart on: on=%v err=%v", on, err)
	}
	if got := regStore[windowsRunRegPath+"::"+windowsRunRegValue]; got != `"C:\Program Files\ZaloGo\ZaloGo.exe"` {
		t.Fatalf("unexpected Run registry value: %q", got)
	}
	if err := winAuto.SetEnabled(ctx, false); err != nil {
		t.Fatalf("windows autostart disable failed: %v", err)
	}
	if on, err := winAuto.IsEnabled(ctx); err != nil || on {
		t.Fatalf("expected windows autostart off after disable: on=%v err=%v", on, err)
	}
	if err := winAuto.RegisterProtocolHandler(ctx); err != nil {
		t.Fatalf("windows protocol registration failed: %v", err)
	}
	if got := regStore[windowsProtoRegPath+`\shell\open\command::(Default)`]; got != `"C:\Program Files\ZaloGo\ZaloGo.exe" -- "%1"` {
		t.Fatalf("unexpected protocol command registry value: %q", got)
	}

	// Reject control characters in executable path.
	if _, err := validateExecPath("/tmp/bad\nExec=evil"); err == nil {
		t.Fatal("accepted newline injection in exec path")
	}
}

func TestProtocolURIParsingBufferingAndDispatch(t *testing.T) {
	testSocialState(t)
	m := resetDesktopTestState(t)
	fastAppLockPBKDF2(t)
	winHost := &mockWindowHost{hidden: true}
	m.window = winHost
	m.init(nil, nil)

	// Valid URIs
	cases := []struct {
		raw      string
		kind     string
		term     string
		val      string
		isGroup  bool
		httpsURL string
	}{
		{"zalo://conversation?phone=+84901234567", "conversation", "phone", "84901234567", false, ""},
		{"zalo://conversation/?username=@minh_dev", "conversation", "username", "minh_dev", false, ""},
		{"zalo://conversation?id=55501", "conversation", "id", "u55501", false, ""},
		{"zalo://conversation?id=g88802", "conversation", "id", "88802", true, ""},
		{"zalo://zalo.me/g/abc123XYZ", "group_invite", "", "", false, "https://zalo.me/g/abc123XYZ"},
		{"zalo://zaloapp.com/qr/login1", "zalo_uri", "", "", false, "https://zaloapp.com/qr/login1"},
	}
	for _, tc := range cases {
		got, err := parseZaloURI(tc.raw)
		if err != nil {
			t.Fatalf("parseZaloURI(%q) failed: %v", tc.raw, err)
		}
		if got.Kind != tc.kind || got.Term != tc.term || got.Value != tc.val || got.IsGroup != tc.isGroup || got.HTTPSURL != tc.httpsURL {
			t.Fatalf("parseZaloURI(%q) = %+v, want %+v", tc.raw, got, tc)
		}
	}

	// Reject malformed / spoofed URIs
	for _, bad := range []string{
		"",
		"https://zalo.me/g/abc",
		"zalo://zalo.me.evil.com/g/abc",
		"zalo://user@zalo.me/g/abc",
		"zalo://conversation?phone=12",
		"zalo://conversation?id=../etc",
		"zalo://conversation?unknown=1",
		"zalo://zalo.me/",
		"zalo://zalo.me/g/a/b",
		"zalo://conversation?id=123\nfoo",
	} {
		if _, err := parseZaloURI(bad); err == nil {
			t.Fatalf("expected parseZaloURI(%q) to fail", bad)
		}
	}

	// Buffering while locked, then dispatch after unlock.
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("88802", "Nhóm Đích", 4)
	s.Describe("99903", "Nhóm Ẩn", 2)
	installGroups(s, 2)
	online = &network{hidden: knownHiddenState()}
	online.hidden.snapshot.PIN = hashHiddenPIN("1234")
	online.hidden.snapshot.Threads["99903"] = true
	selected = 1

	salt := make([]byte, 16)
	screenLock.prefs = screenLockPrefs{Salt: salt, Verifier: pinVerifier([]byte("654321"), salt)}
	screenLock.start("unlock")

	if err := m.enqueueProtocolURI("zalo://conversation?id=g88802"); err != nil {
		t.Fatal(err)
	}
	if err := m.enqueueProtocolURI("zalo://conversation?id=g88802"); err != nil {
		t.Fatal(err)
	}
	if len(m.pendingURIs) != 1 {
		t.Fatalf("expected deduplicated URI buffer, got %d", len(m.pendingURIs))
	}
	if m.flushProtocolURIs() || len(m.pendingURIs) != 1 {
		t.Fatal("protocol URI dispatched while locked")
	}

	// Unlock -> automatically dispatches buffered URI to exact group 88802 (slot 0)!
	screenLock.digits = []byte("654321")
	screenLock.submit()
	if screenLock.open() || selected != 0 || groups.rows[selected].ID != "88802" || len(m.pendingURIs) != 0 {
		t.Fatalf("buffered protocol URI not dispatched after unlock: open=%v sel=%d rem=%d", screenLock.open(), selected, len(m.pendingURIs))
	}

	// Hidden chat protocol URI MUST NOT bypass 4-digit hidden PIN.
	if err := m.enqueueProtocolURI("zalo://conversation?id=g99903"); err != nil {
		t.Fatal(err)
	}
	m.flushProtocolURIs()
	if selected == 1 || sheet == nil || !sheet.secret || !sheet.hidden {
		t.Fatalf("protocol URI must prompt 4-digit hidden PIN instead of bypassing: selected=%d sheet=%v", selected, sheet)
	}

	// Verify main.go CLI flags are 100% preserved alongside protocol URI args.
	cliCases := []struct {
		args        []string
		wantLive    bool
		wantRem     bool
		wantSample  bool
		wantLoad    bool
		wantVersion bool
		wantURI     string
		wantErr     bool
	}{
		{nil, true, true, false, false, false, "", false},
		{[]string{"--version"}, false, false, false, false, true, "", false},
		{[]string{"sample"}, false, false, true, false, false, "", false},
		{[]string{"login"}, true, true, false, false, false, "", false},
		{[]string{"login", "--private"}, true, false, false, false, false, "", false},
		{[]string{"login", "--gpu"}, true, true, false, false, false, "", false},
		{[]string{"load", "--groups", "2000"}, false, false, false, true, false, "", false},
		{[]string{"--", "zalo://conversation?id=g88802"}, true, true, false, false, false, "zalo://conversation?id=g88802", false},
		{[]string{"zalo://conversation?phone=0901234567"}, true, true, false, false, false, "zalo://conversation?phone=0901234567", false},
		{[]string{"login", "--private", "--", "zalo://zalo.me/g/abc"}, true, false, false, false, false, "zalo://zalo.me/g/abc", false},
		{[]string{"invalid-subcommand"}, false, false, false, false, false, "", true},
	}
	for _, tc := range cliCases {
		got, err := parseLaunchArgs(tc.args)
		if (err != nil) != tc.wantErr {
			t.Fatalf("parseLaunchArgs(%v) err=%v wantErr=%v", tc.args, err, tc.wantErr)
		}
		if tc.wantErr {
			continue
		}
		if got.live != tc.wantLive || got.remember != tc.wantRem || got.sampleMode != tc.wantSample || got.load != tc.wantLoad || got.version != tc.wantVersion || got.protocolURI != tc.wantURI {
			t.Fatalf("parseLaunchArgs(%v) = %+v", tc.args, got)
		}
	}
}

func TestDesktopSettingServiceAndRecentSearch(t *testing.T) {
	ctx := context.Background()
	var failNext atomic.Bool
	seenPaths := map[string]int{}
	client := newMockSettingClient(t, func(r *http.Request) (*http.Response, error) {
		seenPaths[r.URL.Path]++
		if failNext.Load() {
			return &http.Response{
				StatusCode: 200,
				Header:     make(http.Header),
				Request:    r,
				Body:       io.NopCloser(strings.NewReader(`{"error_code":500,"error_message":"offline"}`)),
			}, nil
		}
		var body string
		switch r.URL.Path {
		case "/api/setting/me":
			body = `{"error_code":0,"data":{"version":7,"show_online_status":1,"unknown_future_flag":{"nested":true}}}`
		case "/api/setting/update":
			body = `{"error_code":0,"data":{}}`
		case "/api/recentsearch/list":
			body = `{"error_code":0,"data":{"version":3,"list_recent":[{"id":"u42","type":0}],"list_keyword":["báo cáo","lịch họp"],"extra_meta":"keep-me"}}`
		case "/api/recentsearch/update":
			body = `{"error_code":0,"data":{}}`
		case "/api/login/setting":
			body = `{"error_code":0,"data":{"theme":"tet"}}`
		case "/api/banner/v1/info":
			body = `{"error_code":0,"data":{"banners":[]}}`
		case "/api/setting/rating", "/api/feedback", "/api/social/profile/updatelang", "/api/social/profile/changefgtobg":
			body = `{"error_code":0,"data":{}}`
		default:
			return nil, errors.New("unexpected path " + r.URL.Path)
		}
		return &http.Response{
			StatusCode: 200,
			Header:     make(http.Header),
			Request:    r,
			Body:       io.NopCloser(strings.NewReader(body)),
		}, nil
	})

	arch, err := openArchive(t.TempDir(), "777")
	if err != nil {
		t.Fatal(err)
	}
	defer arch.close()

	// 1. Account settings GetMe + Update preserving unknown keys + preserving cache on error.
	var settings accountSettingsStore
	if err := settings.refresh(ctx, client, arch); err != nil {
		t.Fatalf("GetMe refresh failed: %v", err)
	}
	if !settings.loaded || settings.snapshot.Version != 7 || len(settings.snapshot.Raw["unknown_future_flag"]) == 0 {
		t.Fatalf("GetMe did not preserve schema/unknown fields: %+v", settings.snapshot)
	}
	if err := settings.update(ctx, client, arch, "show_online_status", 0); err != nil {
		t.Fatalf("Setting.Update failed: %v", err)
	}
	if string(settings.snapshot.Raw["show_online_status"]) != "0" || len(settings.snapshot.Raw["unknown_future_flag"]) == 0 {
		t.Fatalf("Setting.Update dropped unknown fields: %+v", settings.snapshot.Raw)
	}

	// Failure on refresh MUST NOT wipe stored settings; failure on update MUST NOT mutate local state.
	failNext.Store(true)
	if err := settings.refresh(ctx, client, arch); err == nil {
		t.Fatal("expected GetMe failure")
	}
	if string(settings.snapshot.Raw["show_online_status"]) != "0" {
		t.Fatal("failed refresh wiped stored settings")
	}
	if err := settings.update(ctx, client, arch, "show_online_status", 1); err == nil {
		t.Fatal("expected Setting.Update failure")
	}
	if string(settings.snapshot.Raw["show_online_status"]) != "0" {
		t.Fatal("failed Setting.Update mutated committed state before ACK")
	}
	failNext.Store(false)

	// Reopen from encrypted archive preserves settings.
	var reloadedSettings accountSettingsStore
	if err := reloadedSettings.loadCache(arch); err != nil || !reloadedSettings.loaded || string(reloadedSettings.snapshot.Raw["show_online_status"]) != "0" {
		t.Fatalf("reloaded account settings mismatch: err=%v snap=%+v", err, reloadedSettings.snapshot)
	}

	// 2. Recent searches ListRecentSearch + UpdateRecentSearch preserving list_recent & extra fields.
	var rs desktopRecentSearchStore
	if err := rs.refresh(ctx, client, arch); err != nil {
		t.Fatalf("ListRecentSearch failed: %v", err)
	}
	if rs.snapshot.Version != 3 || len(rs.snapshot.ListRecent) != 1 || len(rs.snapshot.ListKeyword) != 2 || len(rs.snapshot.Extra["extra_meta"]) == 0 {
		t.Fatalf("ListRecentSearch did not preserve fields: %+v", rs.snapshot)
	}
	if err := rs.addKeyword(ctx, client, arch, "hợp đồng"); err != nil {
		t.Fatalf("UpdateRecentSearch add failed: %v", err)
	}
	if rs.snapshot.Version != 4 || rs.snapshot.ListKeyword[0] != "hợp đồng" || len(rs.snapshot.ListRecent) != 1 {
		t.Fatalf("addKeyword corrupted recent search snapshot: %+v", rs.snapshot)
	}
	if err := rs.removeKeyword(ctx, client, arch, "lịch họp"); err != nil {
		t.Fatalf("UpdateRecentSearch remove failed: %v", err)
	}
	if slices.Contains(rs.snapshot.ListKeyword, "lịch họp") {
		t.Fatal("removed keyword still present")
	}

	// 3. Seasonal setting + Banner info + Rating + Feedback + UpdateLanguage.
	var meta serviceMetaStore
	if err := meta.refresh(ctx, client, arch); err != nil || !meta.loaded || len(meta.snapshot.Seasonal) == 0 || len(meta.snapshot.Banner) == 0 {
		t.Fatalf("service meta refresh failed: err=%v snap=%+v", err, meta.snapshot)
	}
	if err := submitAppRating(ctx, client, 1, 0, "bad"); err == nil {
		t.Fatal("accepted out-of-range rating 0")
	}
	if err := submitAppRating(ctx, client, 1, 5, "rất mượt"); err != nil {
		t.Fatalf("submitAppRating failed: %v", err)
	}
	if err := submitAppFeedback(ctx, client, "   "); err == nil {
		t.Fatal("accepted empty feedback")
	}
	if err := submitAppFeedback(ctx, client, "Góp ý kiểm thử offline"); err != nil {
		t.Fatalf("submitAppFeedback failed: %v", err)
	}
	if err := updateAccountLanguage(ctx, client, "XX"); err == nil {
		t.Fatal("accepted invalid language")
	}
	if err := updateAccountLanguage(ctx, client, "vi"); err != nil {
		t.Fatalf("updateAccountLanguage failed: %v", err)
	}
	if err := client.Profile.ChangeFgToBg(ctx, 1); err != nil {
		t.Fatalf("ChangeFgToBg failed: %v", err)
	}

	for _, wantPath := range []string{
		"/api/setting/me",
		"/api/setting/update",
		"/api/recentsearch/list",
		"/api/recentsearch/update",
		"/api/login/setting",
		"/api/banner/v1/info",
		"/api/setting/rating",
		"/api/feedback",
		"/api/social/profile/updatelang",
		"/api/social/profile/changefgtobg",
	} {
		if seenPaths[wantPath] == 0 {
			t.Fatalf("expected API route %s to be exercised", wantPath)
		}
	}
}
