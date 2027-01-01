package desktop

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ebitengine/purego"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestPerfP3WakeUICoalescingAndStoreHook(t *testing.T) {
	oldPush := api.PushEvent
	oldType := wakeEventType.Load()
	oldQueued := wakeQueued.Load()
	t.Cleanup(func() {
		api.PushEvent = oldPush
		wakeEventType.Store(oldType)
		wakeQueued.Store(oldQueued)
	})

	// 1. Safe no-op in headless/test mode when wakeEventType == 0.
	var pushCount atomic.Int32
	api.PushEvent = func(ev *[64]byte) int32 {
		pushCount.Add(1)
		return 1
	}
	unregisterWakeEvent()
	wakeUI()
	wakeUI()
	if pushCount.Load() != 0 {
		t.Fatalf("expected 0 PushEvent calls when unregistered, got %d", pushCount.Load())
	}

	// 2. Coalesces concurrent wakeUI() calls into a single SDL_PushEvent.
	const testEvType uint32 = 0x8001
	var lastEvType atomic.Uint32
	api.PushEvent = func(ev *[64]byte) int32 {
		pushCount.Add(1)
		lastEvType.Store(binary.LittleEndian.Uint32(ev[:]))
		return 1
	}
	wakeEventType.Store(testEvType)
	clearWakeUI()

	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			wakeUI()
		}()
	}
	wg.Wait()
	if got := pushCount.Load(); got != 1 {
		t.Fatalf("expected 32 concurrent wakeUI() calls to coalesce to 1 push, got %d", got)
	}
	if got := lastEvType.Load(); got != testEvType {
		t.Fatalf("pushed event type = 0x%x, want 0x%x", got, testEvType)
	}
	if !isWakeEvent(testEvType) || isWakeEvent(testEvType+1) {
		t.Fatalf("isWakeEvent mismatch")
	}

	// 3. Clearing wake flag re-arms for the next producer wakeup.
	clearWakeUI()
	wakeUI()
	if got := pushCount.Load(); got != 2 {
		t.Fatalf("expected second push after clearWakeUI(), got %d", got)
	}

	// 4. Failed PushEvent resets wakeQueued so subsequent calls are not stuck.
	clearWakeUI()
	api.PushEvent = func(ev *[64]byte) int32 {
		pushCount.Add(1)
		return -1
	}
	wakeUI()
	wakeUI()
	if got := pushCount.Load(); got != 4 {
		t.Fatalf("failed PushEvent should reset wakeQueued; got %d pushes, want 4", got)
	}

	// 5. inbox.Store.SetWake invokes wakeUI() and Store.NextExpiry / ExpirePreviews are lock-free.
	api.PushEvent = func(ev *[64]byte) int32 {
		pushCount.Add(1)
		return 1
	}
	clearWakeUI()
	before := pushCount.Load()
	s := inbox.NewPrivate()
	defer s.Close()
	s.SetWake(wakeUI)
	if s.NextExpiry() != 0 {
		t.Fatalf("expected 0 NextExpiry initially, got %d", s.NextExpiry())
	}
	if s.ExpirePreviews(time.Now().UnixMilli()) {
		t.Fatalf("ExpirePreviews should return false when no expiring previews")
	}
	nowMS := time.Now().UnixMilli()
	s.Add(event.GroupMessage{
		GroupID: "12345",
		Message: model.Message{
			MsgID:       "900001",
			UIDFrom:     "555",
			Content:     "ephemeral",
			MsgType:     model.MsgTypeText,
			TimestampMS: nowMS,
			TTL:         5000,
		},
	})
	if pushCount.Load() <= before {
		t.Fatalf("inbox.Store.Add did not trigger wakeUI via SetWake")
	}
	if exp := s.NextExpiry(); exp != nowMS+5000 {
		t.Fatalf("NextExpiry = %d, want %d", exp, nowMS+5000)
	}
	if s.ExpirePreviews(nowMS + 4999) {
		t.Fatalf("ExpirePreviews fired early")
	}
	if !s.ExpirePreviews(nowMS + 5000) {
		t.Fatalf("ExpirePreviews did not expire at deadline")
	}
	if s.NextExpiry() != 0 {
		t.Fatalf("NextExpiry not cleared after expiration, got %d", s.NextExpiry())
	}
}

func TestPerfP3NextDeadlineCeilingAndPausedPlayer(t *testing.T) {
	restoreSyncGlobals(t)
	oldViewer := viewer
	oldSheet := sheet
	oldCall := activeCall
	oldSocial := social
	oldWinHidden, oldWinMin := windowHidden, windowMinimized
	oldBoundsPending := windowBoundsPending
	oldBoundsDue := windowBoundsSaveDue
	t.Cleanup(func() {
		viewer = oldViewer
		sheet = oldSheet
		activeCall = oldCall
		social = oldSocial
		windowHidden, windowMinimized = oldWinHidden, oldWinMin
		windowBoundsMu.Lock()
		windowBoundsPending = oldBoundsPending
		windowBoundsSaveDue = oldBoundsDue
		windowBoundsMu.Unlock()
	})

	base := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

	// Sub-millisecond positive remainders MUST round UP to 1ms (never truncate to 0 spin).
	for _, tc := range []struct {
		name string
		rem  time.Duration
		want int32
	}{
		{"negative", -5 * time.Millisecond, 0},
		{"zero", 0, 0},
		{"1ns", 1 * time.Nanosecond, 1},
		{"100us", 100 * time.Microsecond, 1},
		{"999us", 999 * time.Microsecond, 1},
		{"1ms", 1 * time.Millisecond, 1},
		{"1.001ms", time.Millisecond + time.Microsecond, 2},
		{"250ms", 250 * time.Millisecond, 250},
		{"capped_2min", 2 * time.Minute, idleSafetyCapMS},
	} {
		if got := waitTimeoutMS(base, base.Add(tc.rem), idleSafetyCapMS); got != tc.want {
			t.Fatalf("waitTimeoutMS(%s): got %d, want %d", tc.name, got, tc.want)
		}
	}
	if got := waitTimeoutMS(base, time.Time{}, idleSafetyCapMS); got != idleSafetyCapMS {
		t.Fatalf("waitTimeoutMS(zero): got %d, want %d", got, idleSafetyCapMS)
	}

	// Clean idle state: no 100ms polling, sleeps up to 60s safety cap.
	online = nil
	groups = nil
	local = nil
	viewer = nil
	sheet = nil
	social = nil
	activeCall = nil
	toast = ""
	screenLock = screenLockState{}
	windowHidden = false
	windowMinimized = false
	windowBoundsMu.Lock()
	windowBoundsPending = false
	windowBoundsSaveDue = time.Time{}
	windowBoundsMu.Unlock()

	if dl := nextDeadline(base); !dl.IsZero() {
		t.Fatalf("expected zero nextDeadline when idle, got %v", dl)
	}
	if got := waitTimeoutMS(base, nextDeadline(base), idleSafetyCapMS); got != idleSafetyCapMS {
		t.Fatalf("expected %dms idle sleep, got %dms", idleSafetyCapMS, got)
	}

	// Paused sheet.player MUST NOT clamp wait to 20ms (fixes events.go:1110).
	pausedTrack := &transport{}
	pausedTrack.paused.Store(true)
	sheet = &deskSheet{
		player: &clipPlayer{track: pausedTrack},
	}
	if dl := nextDeadline(base); !dl.IsZero() {
		t.Fatalf("paused sheet.player must not request a 20ms tick, got deadline %v", dl)
	}

	// Finished sheet.player MUST NOT clamp wait to 20ms.
	playingTrack := &transport{}
	playingTrack.paused.Store(false)
	sheet = &deskSheet{
		player: &clipPlayer{track: playingTrack, finished: true},
	}
	if dl := nextDeadline(base); !dl.IsZero() {
		t.Fatalf("finished sheet.player must not request a 20ms tick, got deadline %v", dl)
	}

	// Actively playing sheet.player DOES request 20ms animation tick when visible.
	sheet = &deskSheet{
		player: &clipPlayer{track: playingTrack},
	}
	if got := waitTimeoutMS(base, nextDeadline(base), idleSafetyCapMS); got != activeAnimWaitMS {
		t.Fatalf("playing sheet.player wait = %dms, want %dms", got, activeAnimWaitMS)
	}

	// Even playing sheet.player skips animation tick while minimized!
	windowMinimized = true
	if dl := nextDeadline(base); !dl.IsZero() {
		t.Fatalf("minimized window should skip animation tick, got %v", dl)
	}
}

func TestPerfP3MinimizedSkipWindowEventsAndMotionCoalescing(t *testing.T) {
	restoreSyncGlobals(t)
	oldMax := windowMaximized
	oldPoll := api.PollEvent
	oldGetSize := api.GetWindowSize
	oldHover, oldPX, oldPY, oldInWin := uiHover, pointerX, pointerY, pointerInWindow
	oldLiveFlag := sdlWindowLive
	t.Cleanup(func() {
		windowMaximized = oldMax
		api.PollEvent = oldPoll
		api.GetWindowSize = oldGetSize
		uiHover, pointerX, pointerY, pointerInWindow = oldHover, oldPX, oldPY, oldInWin
		sdlWindowLive = oldLiveFlag
	})

	if !shouldRenderFrame(true, false, false) {
		t.Fatal("expected visible dirty window to render")
	}
	if shouldRenderFrame(false, false, false) {
		t.Fatal("expected clean window not to render")
	}
	if shouldRenderFrame(true, true, false) {
		t.Fatal("expected hidden window to skip rendering")
	}
	if shouldRenderFrame(true, false, true) {
		t.Fatal("expected minimized window to skip rendering")
	}

	// Non-visual SDL_WINDOWEVENT subtypes must NOT set dirty or call GetWindowSize.
	var sizeCalls int
	api.GetWindowSize = func(_ uintptr, w, h *int32) {
		sizeCalls++
		*w, *h = 1000, 720
	}
	win = 1
	W, H = 1000, 720
	windowFocused, windowHidden, windowMinimized, windowMaximized = true, false, false, false
	hovering = -1
	uiHover = uiHoverTarget{}
	sheet = nil

	sendWinEv := func(sub uint8) (keep, stop, dirty bool) {
		var ev [64]byte
		binary.LittleEndian.PutUint32(ev[:], 0x200)
		ev[12] = sub
		var mx, my int
		keep, stop = handleLoopEvent(&ev, &mx, &my, &dirty)
		return keep, stop, dirty
	}

	for _, sub := range []uint8{
		sdlWindowEventHidden,
		sdlWindowEventMoved,
		sdlWindowEventMinimized,
		sdlWindowEventEnter,
		sdlWindowEventLeave, // unhovered
		sdlWindowEventTakeFocus,
		sdlWindowEventHitTest,
	} {
		keep, _, dirty := sendWinEv(sub)
		if !keep {
			t.Fatalf("window event %d unexpectedly terminated loop", sub)
		}
		if dirty {
			t.Fatalf("non-visual window event %d must not set dirty=true", sub)
		}
	}
	if sizeCalls != 0 {
		t.Fatalf("non-visual window events invoked GetWindowSize %d times, want 0", sizeCalls)
	}
	if !windowMinimized || !windowHidden {
		t.Fatalf("expected windowMinimized=%v and windowHidden=%v after HIDDEN/MINIMIZED", windowMinimized, windowHidden)
	}

	// SIZE_CHANGED (6) MUST NOT set windowMinimized=true (regression test for old case 6 bug).
	windowMinimized = false
	windowHidden = false
	_, _, dirty := sendWinEv(sdlWindowEventSizeChanged)
	if windowMinimized || !dirty {
		t.Fatalf("SIZE_CHANGED should keep windowMinimized=false and set dirty=true, got min=%v dirty=%v", windowMinimized, dirty)
	}

	// MAXIMIZED (8) -> RESTORED (9) toggles windowMaximized and repaints.
	_, _, dirty = sendWinEv(sdlWindowEventMaximized)
	if !windowMaximized || !dirty {
		t.Fatalf("MAXIMIZED should set windowMaximized=true and dirty=true")
	}
	_, _, dirty = sendWinEv(sdlWindowEventRestored)
	if windowMaximized || windowMinimized || windowHidden || !dirty {
		t.Fatalf("RESTORED should clear max/min/hidden and set dirty=true")
	}

	// SHOWN (1) & EXPOSED (3) clear hidden and trigger repaint.
	windowHidden = true
	_, _, dirty = sendWinEv(sdlWindowEventShown)
	if windowHidden || !dirty {
		t.Fatalf("SHOWN should clear windowHidden and set dirty=true")
	}
	_, _, dirty = sendWinEv(sdlWindowEventExposed)
	if !dirty {
		t.Fatalf("EXPOSED should set dirty=true")
	}

	// Close (14) routes through desktopOS.handleCloseRequest(): hides to tray when active.
	oldDesktop := desktopOS
	t.Cleanup(func() { desktopOS = oldDesktop })
	var hiddenCalled bool
	desktopOS = newDesktopManager()
	desktopOS.window = &perfFakeWindowHost{onHide: func() { hiddenCalled = true }}
	desktopOS.trayActive = true
	desktopOS.prefs.CloseToTray = true
	keep, _, _ := sendWinEv(sdlWindowEventClose)
	if !keep || !hiddenCalled {
		t.Fatalf("SDL_WINDOWEVENT_CLOSE with active tray should hide to tray and keep running, keep=%v hidden=%v", keep, hiddenCalled)
	}
	// Clicking titlebar X also routes through desktopOS.handleCloseRequest().
	hiddenCalled = false
	if !click(W-10, 10, false) || !hiddenCalled {
		t.Fatalf("titlebar close button with active tray should hide to tray and return true")
	}

	// Coalesce consecutive 0x400 SDL_MOUSEMOTION events in processEventBatch.
	queue := make([][64]byte, 0, 10)
	for i := 1; i <= 10; i++ {
		var ev [64]byte
		binary.LittleEndian.PutUint32(ev[:], 0x400)
		binary.LittleEndian.PutUint32(ev[20:], uint32(100+i*10))
		binary.LittleEndian.PutUint32(ev[24:], uint32(200+i*5))
		queue = append(queue, ev)
	}
	idx := 1
	api.PollEvent = func(dst *[64]byte) int32 {
		if idx >= len(queue) {
			return 0
		}
		*dst = queue[idx]
		idx++
		return 1
	}
	var mx, my int
	batchDirty := false
	if !processEventBatch(&queue[0], &mx, &my, &batchDirty) {
		t.Fatalf("processEventBatch returned false on motion burst")
	}
	if mx != 200 || my != 250 {
		t.Fatalf("expected coalesced final cursor (200,250), got (%d,%d)", mx, my)
	}
}

type perfFakeWindowHost struct {
	onHide func()
}

func (f *perfFakeWindowHost) Hide() {
	if f.onHide != nil {
		f.onHide()
	}
}
func (*perfFakeWindowHost) Show()             {}
func (*perfFakeWindowHost) Restore()          {}
func (*perfFakeWindowHost) Minimize()         {}
func (*perfFakeWindowHost) Raise()            {}
func (*perfFakeWindowHost) PulseOnTop()       {}
func (*perfFakeWindowHost) SetTitle(string)   {}
func (*perfFakeWindowHost) Flash(int32)       {}
func (*perfFakeWindowHost) IsFocused() bool   { return true }
func (*perfFakeWindowHost) IsMinimized() bool { return false }
func (*perfFakeWindowHost) RequestQuit()      {}

func TestPerfP3HiddenChatsUnchangedZeroWriteZeroRepaint(t *testing.T) {
	saveHiddenTestGlobals(t)

	if hiddenRefreshInterval != 15*time.Minute {
		t.Fatalf("hiddenRefreshInterval = %v, want 15m", hiddenRefreshInterval)
	}

	a, err := openArchive(t.TempDir(), "777")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()

	n := &network{archive: a}
	online = n
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	snap := hiddenSnapshot{
		PIN:     hashHiddenPIN("1234"),
		Threads: map[model.ID]bool{"42": true, "u9001": true},
	}

	// First application transitions unloaded -> ready: writes SQLite and returns true.
	ch1 := make(chan hiddenResult, 1)
	ch1 <- hiddenResult{snapshot: snap}
	n.hidden.pending = ch1
	if !n.pollHidden(now) {
		t.Fatal("initial hidden snapshot should report changed=true")
	}

	var changesBefore int64
	if err := a.db.QueryRow("SELECT total_changes()").Scan(&changesBefore); err != nil {
		t.Fatalf("query total_changes before: %v", err)
	}

	// Scroll offset set by user must NOT be reset on unchanged refresh.
	offset = 144

	// Second refresh with identical snapshot: 0 SQLite writes, 0 repaints, offset preserved!
	ch2 := make(chan hiddenResult, 1)
	ch2 <- hiddenResult{snapshot: hiddenSnapshot{
		PIN:     hashHiddenPIN("1234"),
		Threads: map[model.ID]bool{"42": true, "u9001": true},
	}}
	n.hidden.pending = ch2
	if n.pollHidden(now.Add(hiddenRefreshInterval)) {
		t.Fatal("unchanged hidden snapshot must return changed=false (0 repaints)")
	}
	var changesAfter int64
	if err := a.db.QueryRow("SELECT total_changes()").Scan(&changesAfter); err != nil {
		t.Fatalf("query total_changes after: %v", err)
	}
	if changesAfter != changesBefore {
		t.Fatalf("unchanged hidden snapshot wrote to SQLite: total_changes %d -> %d", changesBefore, changesAfter)
	}
	if offset != 144 {
		t.Fatalf("unchanged hidden snapshot reset conversation scroll offset to %d", offset)
	}

	// Third refresh with modified threads: MUST write SQLite and return changed=true.
	ch3 := make(chan hiddenResult, 1)
	ch3 <- hiddenResult{snapshot: hiddenSnapshot{
		PIN:     hashHiddenPIN("1234"),
		Threads: map[model.ID]bool{"42": true, "u9001": true, "99": true},
	}}
	n.hidden.pending = ch3
	if !n.pollHidden(now.Add(2 * hiddenRefreshInterval)) {
		t.Fatal("modified hidden snapshot must return changed=true")
	}
	var changesFinal int64
	if err := a.db.QueryRow("SELECT total_changes()").Scan(&changesFinal); err != nil {
		t.Fatalf("query total_changes final: %v", err)
	}
	if changesFinal <= changesAfter {
		t.Fatalf("modified hidden snapshot did not persist to SQLite")
	}
}

func TestPerfP3HitTestRegionsAndCallback(t *testing.T) {
	// Main window normal (1000x720, unlocked, not maximized).
	cases := []struct {
		name                              string
		x, y, w, h                        int
		login, locked, maximized, overlay bool
		want                              uint32
	}{
		{"top-left-corner", 3, 3, 1000, 720, false, false, false, false, sdlHitTestResizeTopLeft},
		{"top-right-corner", 996, 3, 1000, 720, false, false, false, false, sdlHitTestResizeTopRight},
		{"bottom-left-corner", 3, 716, 1000, 720, false, false, false, false, sdlHitTestResizeBottomLeft},
		{"bottom-right-corner", 996, 716, 1000, 720, false, false, false, false, sdlHitTestResizeBottomRight},
		{"top-4px-strip", 200, 2, 1000, 720, false, false, false, false, sdlHitTestResizeTop},
		{"left-6px-edge", 3, 300, 1000, 720, false, false, false, false, sdlHitTestResizeLeft},
		{"right-6px-edge", 996, 300, 1000, 720, false, false, false, false, sdlHitTestResizeRight},
		{"bottom-6px-edge", 500, 716, 1000, 720, false, false, false, false, sdlHitTestResizeBottom},
		{"titlebar-drag", 200, 12, 1000, 720, false, false, false, false, sdlHitTestDraggable},
		{"titlebar-nav-unlocked", 20, 12, 1000, 720, false, false, false, false, sdlHitTestNormal},
		{"titlebar-nav-locked", 20, 12, 1000, 720, false, true, false, false, sdlHitTestDraggable},
		{"titlebar-buttons", 940, 12, 1000, 720, false, false, false, false, sdlHitTestNormal},
		{"content-normal", 500, 300, 1000, 720, false, false, false, false, sdlHitTestNormal},
		// Maximized disables all resize borders while keeping titlebar draggable (including y<4).
		{"max-top-drag", 200, 2, 1000, 720, false, false, true, false, sdlHitTestDraggable},
		{"max-left-no-resize", 2, 300, 1000, 720, false, false, true, false, sdlHitTestNormal},
		{"max-bottom-no-resize", 500, 718, 1000, 720, false, false, true, false, sdlHitTestNormal},
		// Login window (420x644) disables all resize borders and allows top-bar drag only.
		{"login-corner-no-resize", 2, 2, 420, 644, true, false, false, false, sdlHitTestNormal},
		{"login-edge-no-resize", 418, 300, 420, 644, true, false, false, false, sdlHitTestNormal},
		{"login-hamburger", 20, 16, 420, 644, true, false, false, false, sdlHitTestNormal},
		{"login-drag", 200, 16, 420, 644, true, false, false, false, sdlHitTestDraggable},
		{"login-close-btn", 400, 12, 420, 644, true, false, false, false, sdlHitTestNormal},
		{"login-body", 200, 250, 420, 644, true, false, false, false, sdlHitTestNormal},
	}
	for _, tc := range cases {
		got := classifyWindowHitTestState(tc.x, tc.y, tc.w, tc.h, tc.login, tc.locked, tc.maximized, tc.overlay)
		if got != tc.want {
			t.Errorf("%s: got %d, want %d", tc.name, got, tc.want)
		}
	}

	// Verify purego.NewCallback compiles cleanly for the exact SDL_HitTest callback signature.
	cb := purego.NewCallback(func(_ uintptr, area *sdlPoint, _ uintptr) uintptr {
		if area == nil {
			return uintptr(sdlHitTestNormal)
		}
		return uintptr(classifyWindowHitTestState(int(area.X), int(area.Y), 1000, 720, false, false, false, false))
	})
	if cb == 0 {
		t.Fatal("purego.NewCallback returned 0")
	}
}

func TestPerfP3WindowBoundsClampAndPersistence(t *testing.T) {
	restoreSyncGlobals(t)
	usable := rect{X: 0, Y: 0, W: 1920, H: 1040}

	// Clamp oversized / off-screen / undersized bounds cleanly.
	clamped := clampWindowBounds(windowBounds{X: -300, Y: 2000, W: 400, H: 300, Valid: true}, usable, mainWinMinW, mainWinMinH)
	if !clamped.Valid || clamped.W != mainWinMinW || clamped.H != mainWinMinH {
		t.Fatalf("undersized bounds not clamped to min: %+v", clamped)
	}
	if clamped.X != 0 || clamped.Y != 1040-mainWinMinH {
		t.Fatalf("off-screen bounds not clamped into usable rect: %+v", clamped)
	}

	// Roundtrip save & load via archive + 500ms debounce flush.
	a, err := openArchive(t.TempDir(), "bounds-test")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()

	online = &network{archive: a}
	win = 1
	W, H = 1280, 800
	windowInLoginMode = false
	windowHidden = false
	windowMinimized = false
	windowMaximized = false
	oldGetPos := api.GetWindowPosition
	api.GetWindowPosition = func(_ uintptr, x, y *int32) { *x, *y = 120, 80 }
	t.Cleanup(func() { api.GetWindowPosition = oldGetPos })

	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	scheduleWindowBoundsSaveAt(now)
	flushWindowBoundsIfDue(now.Add(200 * time.Millisecond))
	if _, ok := loadWindowBounds(a); ok {
		t.Fatal("window bounds flushed before 500ms debounce elapsed")
	}
	flushWindowBoundsIfDue(now.Add(windowBoundsSaveDelay))
	got, ok := loadWindowBounds(a)
	if !ok {
		t.Fatal("window bounds not persisted after debounce elapsed")
	}
	if got.X != 120 || got.Y != 80 || got.W != 1280 || got.H != 800 || got.Maximized || !got.Valid {
		t.Fatalf("unexpected persisted window bounds: %+v", got)
	}
}

func TestPerfP3SingleInstanceIPCRoundtrip(t *testing.T) {
	// Skip check: shouldUseSingleInstance must be false inside go test and headless modes.
	if shouldUseSingleInstance(launchOptions{live: true}) {
		t.Fatal("shouldUseSingleInstance must return false during go test")
	}
	if shouldUseSingleInstance(launchOptions{preview: true}) || shouldUseSingleInstance(launchOptions{bench: true}) {
		t.Fatal("shouldUseSingleInstance must return false for headless modes")
	}

	received := make(chan string, 4)
	id := fmt.Sprintf("test-%d-%d", os.Getpid(), time.Now().UnixNano())
	var mutexName, ipcAddr string
	if runtime.GOOS == "windows" {
		mutexName = `Local\ZaloGoSingleInstance_` + id
		ipcAddr = `\\.\pipe\ZaloGoIPC_` + id
	} else {
		ipcAddr = filepath.Join(t.TempDir(), "single.sock")
	}

	primary, isPrimary, err := acquireSingleInstanceNamed(mutexName, ipcAddr, "FOCUS", func(msg string) {
		received <- msg
	})
	if err != nil {
		t.Fatalf("primary acquireSingleInstanceNamed failed: %v", err)
	}
	if !isPrimary || primary == nil {
		t.Fatalf("expected first instance to be primary, got isPrimary=%v lock=%v", isPrimary, primary)
	}
	defer primary.Close()

	// Wait briefly for pipe/socket listener goroutine to be listening.
	// Second instance sends "FOCUS" and gets isPrimary=false.
	sec, secPrimary, err := acquireSingleInstanceNamed(mutexName, ipcAddr, "FOCUS", nil)
	if err != nil || secPrimary || sec != nil {
		t.Fatalf("expected second instance to forward and yield, got primary=%v lock=%v err=%v", secPrimary, sec, err)
	}
	select {
	case msg := <-received:
		if msg != "FOCUS" {
			t.Fatalf("primary received %q, want %q", msg, "FOCUS")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for FOCUS IPC message")
	}

	// Third instance forwards a zalo:// URI.
	const uri = "zalo://conversation?id=g123456"
	third, thirdPrimary, err := acquireSingleInstanceNamed(mutexName, ipcAddr, uri, nil)
	if err != nil || thirdPrimary || third != nil {
		t.Fatalf("expected third instance to forward URI, got primary=%v lock=%v err=%v", thirdPrimary, third, err)
	}
	select {
	case msg := <-received:
		if msg != uri {
			t.Fatalf("primary received %q, want %q", msg, uri)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for zalo:// IPC message")
	}

	// Closing primary cleanly releases the lock so a fresh primary can acquire it.
	if err := primary.Close(); err != nil {
		t.Fatalf("primary.Close failed: %v", err)
	}
	reacquired, rePrimary, err := acquireSingleInstanceNamed(mutexName, ipcAddr, "FOCUS", nil)
	if err != nil || !rePrimary || reacquired == nil {
		t.Fatalf("re-acquiring after Close failed: primary=%v lock=%v err=%v", rePrimary, reacquired, err)
	}
	_ = reacquired.Close()
}

func TestPerfP3OSThreadIDZeroAlloc(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	mainTID := currentOSThreadID()
	if mainTID <= 0 {
		t.Fatalf("expected positive OS thread ID, got %d", mainTID)
	}
	allocs := testing.AllocsPerRun(100, func() {
		if currentOSThreadID() != mainTID {
			t.Fatal("thread ID changed on locked OS thread")
		}
	})
	if allocs != 0 {
		t.Fatalf("currentOSThreadID allocated %.1f times per call, want 0", allocs)
	}

	other := make(chan int64, 1)
	go func() {
		other <- currentOSThreadID()
	}()
	if bgTID := <-other; bgTID == mainTID {
		t.Fatalf("background goroutine returned locked main OS thread ID %d", bgTID)
	}
}

func TestPerfP3SDLLiveWakeAndHitTest(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires local SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	oldW, oldH, oldLive := W, H, live
	defer func() { W, H, live = oldW, oldH, oldLive }()
	live = false
	W, H = 1000, 720

	initSDL(true)
	defer shutdown()

	if wakeEventType.Load() == 0 {
		t.Fatal("expected SDL_RegisterEvents to register wakeEventType")
	}
	if !nativeHitTestActive {
		t.Fatal("expected SDL_SetWindowHitTest to activate on SDL window")
	}
	clearWakeUI()
	wakeUI()
	var ev [64]byte
	found := false
	for i := 0; i < 32; i++ {
		if api.WaitEventTimeout(&ev, 100) == 0 {
			break
		}
		if isWakeEvent(binary.LittleEndian.Uint32(ev[:])) {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("wakeUI() did not deliver registered SDL user event to WaitEventTimeout")
	}
}

func TestPerfP3NoSpinGuardsAndShutdownReset(t *testing.T) {
	restoreSyncGlobals(t)
	oldViewer, oldSheet, oldCall, oldSocial := viewer, sheet, activeCall, social
	oldCrop := crop
	oldMax := windowMaximized
	oldLiveFlag := sdlWindowLive
	oldClip, oldHasClip := activeClip, hasActiveClip
	t.Cleanup(func() {
		viewer, sheet, activeCall, social = oldViewer, oldSheet, oldCall, oldSocial
		crop = oldCrop
		windowMaximized = oldMax
		sdlWindowLive = oldLiveFlag
		activeClip, hasActiveClip = oldClip, oldHasClip
	})

	base := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

	// Regression #1: shutdown() must reset windowHidden/windowMinimized/windowFocused/hasActiveClip
	// so hidden tests never leave stale hidden/clip state for subsequent tests.
	windowHidden = true
	windowMinimized = true
	windowMaximized = true
	windowFocused = false
	hasActiveClip = true
	activeClip = rr(10, 10, 100, 100)
	win = 0
	renderer = 0
	shutdown()
	if windowHidden || windowMinimized || windowMaximized || !windowFocused || hasActiveClip {
		t.Fatalf("shutdown() failed to reset window/clip globals: hidden=%v min=%v max=%v focused=%v clip=%v",
			windowHidden, windowMinimized, windowMaximized, windowFocused, hasActiveClip)
	}

	// Set up clean baseline globals.
	viewer, sheet, activeCall, social, crop = nil, nil, nil, nil, nil
	menuItems = nil
	modalTitle = ""
	gallery = -1
	expandedPhoto = ""
	toast = ""
	screenLock = screenLockState{}
	local = nil
	W, H = 1000, 720
	windowBoundsMu.Lock()
	windowBoundsPending = false
	windowBoundsSaveDue = time.Time{}
	windowBoundsMu.Unlock()

	// Regression #2: Pending Seen receipts while unfocused/minimized/hidden or for
	// non-selected chats MUST NOT cause wait == 0 busy-spin or 300ms wake loop.
	s := inbox.NewPrivate()
	defer s.Close()
	groups = &groupView{
		store: s,
		rows: []inbox.Row{
			{ID: "u10", Direct: true},
			{ID: "u20", Direct: true},
		},
		personal: &organizer{
			Sharing: shareActivity{Seen: true, Delivered: false},
			Labels:  map[model.ID]string{},
			Polls:   map[model.ID][]model.Poll{},
		},
	}
	selected = 0
	var wg sync.WaitGroup
	n := &network{
		ctx:     t.Context(),
		c:       newHiddenTestClient(t, nil),
		wg:      &wg,
		current: "u10",
		hidden:  knownHiddenState(),
	}
	n.sharing.incoming = make(chan incomingReceipt, 8)
	n.sharing.enabled.Store(true)
	n.sharing.pending = map[receiptKey]incomingReceipt{
		{"u10", "1001"}: {thread: "u10", msg: receiptMessage{Global: "1001", Client: "c1"}},
		{"u20", "2002"}: {thread: "u20", msg: receiptMessage{Global: "2002", Client: "c2"}},
	}
	online = n
	hits = []messageHit{{x: navEnd + 20, y: top + 20, w: 120, h: 40, m: inbox.Message{ID: "1001", ClientID: "c1"}}}
	win = 1
	sdlWindowLive = true

	// 2a. Unfocused with zero/past a.next and queued incoming receipt -> MUST NOT spin (wait > 0, 60s cap).
	windowFocused, windowHidden, windowMinimized = false, false, false
	n.sharing.next = time.Time{}
	n.sharing.incoming <- incomingReceipt{thread: "u10", msg: receiptMessage{Global: "1003", Client: "c3"}}
	if got := waitTimeoutMS(base, nextDeadline(base), idleSafetyCapMS); got <= 0 || got != idleSafetyCapMS {
		t.Fatalf("unfocused incoming/pending receipt spun/woke early: wait=%dms, want %dms", got, idleSafetyCapMS)
	}
	<-n.sharing.incoming
	// 2b. Minimized with future a.next -> MUST sleep 60s.
	windowFocused, windowHidden, windowMinimized = true, false, true
	n.sharing.next = base.Add(300 * time.Millisecond)
	if got := waitTimeoutMS(base, nextDeadline(base), idleSafetyCapMS); got != idleSafetyCapMS {
		t.Fatalf("minimized pending receipt woke early: wait=%dms, want %dms", got, idleSafetyCapMS)
	}
	// 2c. Focused, but pending receipt is only for non-selected chat u20 -> MUST sleep 60s.
	windowFocused, windowHidden, windowMinimized = true, false, false
	delete(n.sharing.pending, receiptKey{"u10", "1001"})
	if got := waitTimeoutMS(base, nextDeadline(base), idleSafetyCapMS); got != idleSafetyCapMS {
		t.Fatalf("non-selected chat pending receipt woke early: wait=%dms, want %dms", got, idleSafetyCapMS)
	}
	// 2d. Focused with visible pending receipt for current chat u10 and future a.next -> schedules 300ms.
	n.sharing.pending[receiptKey{"u10", "1001"}] = incomingReceipt{thread: "u10", msg: receiptMessage{Global: "1001", Client: "c1"}}
	n.sharing.next = base.Add(300 * time.Millisecond)
	if got := waitTimeoutMS(base, nextDeadline(base), idleSafetyCapMS); got != 300 {
		t.Fatalf("focused visible pending receipt wait=%dms, want 300ms", got)
	}
	// Clear sharing pending for subsequent checks.
	clear(n.sharing.pending)

	// Regression #3: Due reminder while modal/sheet/menu/photo/crop is open MUST NOT spin at wait=0.
	groups.personal.next = base.Add(-10 * time.Second).Unix()
	for _, tc := range []struct {
		name     string
		setup    func()
		teardown func()
	}{
		{"modal", func() { modalTitle = "Confirm" }, func() { modalTitle = "" }},
		{"sheet", func() { sheet = &deskSheet{} }, func() { sheet = nil }},
		{"social", func() { social = &socialDialog{} }, func() { social = nil }},
		{"menu", func() { menuItems = []menuEntry{{label: "x"}} }, func() { menuItems = nil }},
		{"crop", func() { crop = &chatCrop{} }, func() { crop = nil }},
		{"gallery", func() { gallery = 0 }, func() { gallery = -1 }},
		{"expandedPhoto", func() { expandedPhoto = "https://example.invalid/a.jpg" }, func() { expandedPhoto = "" }},
	} {
		tc.setup()
		got := waitTimeoutMS(base, nextDeadline(base), idleSafetyCapMS)
		tc.teardown()
		if got != idleSafetyCapMS {
			t.Fatalf("due reminder under open %s spun: wait=%dms, want %dms", tc.name, got, idleSafetyCapMS)
		}
	}
	// With all overlays closed, due reminder IS scheduled immediately.
	if got := waitTimeoutMS(base, nextDeadline(base), idleSafetyCapMS); got != 0 {
		t.Fatalf("due reminder with no overlays should fire immediately (wait=0), got %dms", got)
	}
	groups.personal.next = 0

	// Regression #4a: Visible expired message while online.expiryDue is in the future
	// clamps to online.expiryDue instead of spinning at wait=0.
	groups.page = []inbox.Message{{ID: "m1", Expires: base.Add(-50 * time.Millisecond).UnixMilli()}}
	n.expiryDue = base.Add(400 * time.Millisecond).UnixMilli()
	if got := waitTimeoutMS(base, nextDeadline(base), idleSafetyCapMS); got != 400 {
		t.Fatalf("expired visible msg before expiryDue should clamp to 400ms, got %dms", got)
	}
	// Regression #4b: When online == nil (or local != nil), TTL expiry does NOT schedule wait=0.
	online = nil
	if got := waitTimeoutMS(base, nextDeadline(base), idleSafetyCapMS); got != idleSafetyCapMS {
		t.Fatalf("TTL expiry with online==nil must not spin: wait=%dms, want %dms", got, idleSafetyCapMS)
	}
	groups.page = nil

	// Regression #4c: online.senders.want/renewWant with nil c/ctx/wg must not spin.
	online = &network{
		senders: senderProfileState{
			want:      []model.ID{"555"},
			due:       base.Add(-time.Second),
			renewWant: []model.ID{"666"},
			renewDue:  base.Add(-time.Second),
		},
	}
	if got := waitTimeoutMS(base, nextDeadline(base), idleSafetyCapMS); got != idleSafetyCapMS {
		t.Fatalf("senders.want with nil client/wg must not spin: wait=%dms, want %dms", got, idleSafetyCapMS)
	}
}

func TestMainLoopWaitBacksOffStaleDeadlines(t *testing.T) {
	var w mainLoopWait
	now := time.Now()
	for _, want := range []int32{1, 2, 4, 8, 16, activeAnimWaitMS, activeAnimWaitMS} {
		if got := w.timeout(now, now.Add(-time.Second)); got != want {
			t.Fatalf("overdue timer wait=%d want=%d", got, want)
		}
	}
	if got := w.timeout(now, now.Add(1500*time.Microsecond)); got != 2 {
		t.Fatalf("missed earlier wakeup %d", got)
	}
	if got := w.timeout(now, now); got != 1 {
		t.Fatalf("stale backoff carried into a new wakeup %d", got)
	}
	if got := w.timeout(now, time.Time{}); got != idleSafetyCapMS {
		t.Fatalf("idle timer woke early %d", got)
	}
}
