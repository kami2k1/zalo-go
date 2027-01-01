package desktop

import (
	"encoding/binary"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func resetMultiWinTestState(t *testing.T) {
	t.Helper()
	resetUITestState(t)

	oldForce := forceMultiWindowForTest
	oldSingle := testSingleWindowMode
	oldHiddenSub := subWindowHiddenForTest
	oldCreateFn := popoutSubWinCreateFn
	oldDestroyFn := popoutSubWinDestroyFn
	oldMainWinID := mainWinID
	oldWinFocused := windowFocused
	oldWinHidden := windowHidden
	oldWinMinimized := windowMinimized
	oldToast, oldToastUntil := toast, toastUntil
	oldReplyTo := replyTo
	oldActiveCall := activeCall
	oldExpanded := expandedPhoto
	oldViewer := viewer

	closeAllPopoutChats()
	destroyAllSubWindows()
	popoutMainDirty = false
	popoutHasCascadePos = false
	popoutLastCascadeX, popoutLastCascadeY = 0, 0

	t.Cleanup(func() {
		closeAllPopoutChats()
		destroyAllSubWindows()
		forceMultiWindowForTest = oldForce
		testSingleWindowMode = oldSingle
		subWindowHiddenForTest = oldHiddenSub
		popoutSubWinCreateFn = oldCreateFn
		popoutSubWinDestroyFn = oldDestroyFn
		mainWinID = oldMainWinID
		windowFocused = oldWinFocused
		windowHidden = oldWinHidden
		windowMinimized = oldWinMinimized
		toast, toastUntil = oldToast, oldToastUntil
		replyTo = oldReplyTo
		activeCall = oldActiveCall
		expandedPhoto = oldExpanded
		viewer = oldViewer
		popoutMainDirty = false
		popoutHasCascadePos = false
		popoutLastCascadeX, popoutLastCascadeY = 0, 0
	})
}

func installMockPopoutFactory(t *testing.T, startWID uint32) *uint32 {
	t.Helper()
	nextWID := startWID
	popoutSubWinCreateFn = func(kind subWindowKind, title string, x, y, w, h, minW, minH int, frameless, resizable bool, openerWinID uint32) (*sdlSubWindow, error) {
		wid := nextWID
		nextWID++
		sub := &sdlSubWindow{
			win:         uintptr(0x5000 + wid),
			windowID:    wid,
			kind:        kind,
			w:           w,
			h:           h,
			minW:        minW,
			minH:        minH,
			dpiScale:    1.0,
			textures:    make(map[key]*tex),
			dirty:       true,
			focused:     true,
			title:       title,
			openerWinID: openerWinID,
			mouseX:      -1,
			mouseY:      -1,
		}
		registerSubWindow(sub)
		return sub, nil
	}
	popoutSubWinDestroyFn = func(sub *sdlSubWindow) {
		if sub == nil {
			return
		}
		sub.closing = true
		unregisterSubWindow(sub)
		sub.win = 0
		sub.renderer = 0
		sub.windowID = 0
		sub.hidden = true
		sub.focused = false
	}
	return &nextWID
}

func makeMultiWinEvent(evType uint32, wid uint32) [64]byte {
	var ev [64]byte
	binary.LittleEndian.PutUint32(ev[0:4], evType)
	if evType >= 0x1000 && evType <= 0x1003 {
		off := 8 + int(unsafe.Sizeof(uintptr(0)))
		binary.LittleEndian.PutUint32(ev[off:off+4], wid)
	} else {
		binary.LittleEndian.PutUint32(ev[8:12], wid)
	}
	return ev
}

// =============================================================================
// Tier 1 — Headless Multi-Window Logic, Routing, Isolation & Lifecycle Tests
// =============================================================================

func TestMultiWinEventWindowIDOffsets(t *testing.T) {
	// Standard Window/Keyboard/Text/Mouse/Wheel events store windowID at ev[8:12].
	for _, evType := range []uint32{0x200, 0x300, 0x301, 0x302, 0x303, 0x400, 0x401, 0x402, 0x403} {
		var ev [64]byte
		binary.LittleEndian.PutUint32(ev[0:4], evType)
		binary.LittleEndian.PutUint32(ev[8:12], 0x12345678)
		binary.LittleEndian.PutUint32(ev[16:20], 0xdeadbeef)

		got, ok := eventWindowID(&ev)
		if !ok || got != 0x12345678 {
			t.Fatalf("event 0x%x: eventWindowID = (0x%x, %v), want (0x12345678, true)", evType, got, ok)
		}
		got2, ok2 := sdlEventWindowID(&ev)
		if !ok2 || got2 != got {
			t.Fatalf("event 0x%x: sdlEventWindowID = (0x%x, %v) != eventWindowID", evType, got2, ok2)
		}
	}

	// SDL_DropEvent (0x1000..0x1003) stores char* file at ev[8:8+ptrSize] and windowID at ev[16:20] on 64-bit.
	ptrSize := int(unsafe.Sizeof(uintptr(0)))
	for _, evType := range []uint32{0x1000, 0x1001, 0x1002, 0x1003} {
		var ev [64]byte
		binary.LittleEndian.PutUint32(ev[0:4], evType)
		// Put a sentinel fake pointer in ev[8:16] to verify we NEVER confuse pointer bits for windowID.
		binary.LittleEndian.PutUint32(ev[8:12], 0xCAFEBABE)
		binary.LittleEndian.PutUint32(ev[8+ptrSize:12+ptrSize], 77)

		got, ok := eventWindowID(&ev)
		if !ok || got != 77 {
			t.Fatalf("drop event 0x%x (ptrSize=%d): eventWindowID = (%d, %v), want (77, true)", evType, ptrSize, got, ok)
		}
	}

	// SDL_QUIT (0x100) has no windowID.
	var quitEv [64]byte
	binary.LittleEndian.PutUint32(quitEv[0:4], 0x100)
	if _, ok := eventWindowID(&quitEv); ok {
		t.Fatal("SDL_QUIT (0x100) must not report a windowID")
	}
}

func TestMultiWinBatchMotionCoalescingDifferentWindows(t *testing.T) {
	resetMultiWinTestState(t)
	mainWinID = 1

	var subEvents []int
	sub := &sdlSubWindow{
		win:      0x2002,
		windowID: 2,
		kind:     subWinChat,
		w:        600,
		h:        650,
		dpiScale: 1.0,
		onEvent: func(s *sdlSubWindow, ev [64]byte) bool {
			x := int(int32(binary.LittleEndian.Uint32(ev[20:24])))
			subEvents = append(subEvents, x)
			return true
		},
	}
	registerSubWindow(sub)

	makeMotion := func(wid uint32, x, y int32) [64]byte {
		ev := makeMultiWinEvent(0x400, wid)
		binary.LittleEndian.PutUint32(ev[20:24], uint32(x))
		binary.LittleEndian.PutUint32(ev[24:28], uint32(y))
		return ev
	}

	// Queue: Main(100) -> Main(150) [coalesced to 150] -> Sub(200) -> Sub(240) [coalesced to 240] -> Main(300).
	queue := []*[64]byte{
		func() *[64]byte { e := makeMotion(1, 150, 80); return &e }(),
		func() *[64]byte { e := makeMotion(2, 200, 90); return &e }(),
		func() *[64]byte { e := makeMotion(2, 240, 95); return &e }(),
		func() *[64]byte { e := makeMotion(1, 300, 110); return &e }(),
	}
	qIdx := 0
	// SDL can be bound for the first time inside another multi-window test.
	// Restore this function only when we actually mock it.
	oldPollEvent := api.PollEvent
	t.Cleanup(func() { api.PollEvent = oldPollEvent })
	api.PollEvent = func(dst *[64]byte) int32 {
		if qIdx >= len(queue) {
			return 0
		}
		*dst = *queue[qIdx]
		qIdx++
		return 1
	}

	first := makeMotion(1, 100, 50)
	mx, my := 0, 0
	dirty := false
	if !processEventBatch(&first, &mx, &my, &dirty) {
		t.Fatal("processEventBatch unexpectedly returned false")
	}
	if len(subEvents) != 1 || subEvents[0] != 240 {
		t.Fatalf("expected sub-window to receive coalesced x=240 without being overwritten by Main, got %v", subEvents)
	}
	if mx != 300 || my != 110 {
		t.Fatalf("expected Main window final mouse=(300,110), got (%d,%d)", mx, my)
	}
}

func TestMultiWinCloseChildNeverQuitsMain(t *testing.T) {
	resetMultiWinTestState(t)
	mainWinID = 1
	forceMultiWindowForTest = true
	installMockPopoutFactory(t, 20)

	s := inbox.NewPrivate()
	defer s.Close()
	s.DescribeFriend("1", "Minh Anh", "")
	installGroups(s, 1)

	// 1. Pop-Out Chat SDL_WINDOWEVENT_CLOSE closes ONLY that pop-out and keeps Main alive.
	pc := openPopoutChat("u1")
	if pc == nil || pc.sub == nil {
		t.Fatal("failed to open mock pop-out chat")
	}
	chatWID := pc.sub.windowID

	// 2. Photo sub-window SDL_WINDOWEVENT_CLOSE closes ONLY photo sub-window.
	photoClosed := false
	photoSub := &sdlSubWindow{
		win:      0x3001,
		windowID: 30,
		kind:     subWinPhoto,
		w:        1000,
		h:        700,
		dpiScale: 1.0,
		onClose: func(s *sdlSubWindow) {
			photoClosed = true
			s.closing = true
			unregisterSubWindow(s)
		},
	}
	registerSubWindow(photoSub)

	// 3. Call sub-window SDL_WINDOWEVENT_CLOSE closes ONLY call sub-window.
	callClosed := false
	callSub := &sdlSubWindow{
		win:      0x3002,
		windowID: 31,
		kind:     subWinCall,
		w:        760,
		h:        540,
		dpiScale: 1.0,
		onClose: func(s *sdlSubWindow) {
			callClosed = true
			s.closing = true
			unregisterSubWindow(s)
		},
	}
	registerSubWindow(callSub)

	for _, tc := range []struct {
		name string
		wid  uint32
	}{
		{"Pop-Out Chat", chatWID},
		{"Zalo Photo", 30},
		{"Zalo Call", 31},
	} {
		ev := makeMultiWinEvent(0x200, tc.wid)
		ev[12] = sdlWindowEventClose
		mx, my := 0, 0
		dirty := false
		keepRunning, _ := handleLoopEvent(&ev, &mx, &my, &dirty)
		if !keepRunning {
			t.Fatalf("SDL_WINDOWEVENT_CLOSE on %s (wid=%d) illegally quit Main window", tc.name, tc.wid)
		}
	}

	if len(popoutChats) != 0 || subWindowByID(chatWID) != nil {
		t.Fatalf("pop-out chat did not close cleanly: len=%d", len(popoutChats))
	}
	if !photoClosed || subWindowByID(30) != nil {
		t.Fatalf("photo sub-window did not close cleanly: photoClosed=%v", photoClosed)
	}
	if !callClosed || subWindowByID(31) != nil {
		t.Fatalf("call sub-window did not close cleanly: callClosed=%v", callClosed)
	}
}

func TestMultiWinPopoutCapCascadeDedupAndEntrypoints(t *testing.T) {
	resetMultiWinTestState(t)
	mainWinID = 1
	forceMultiWindowForTest = true
	installMockPopoutFactory(t, 100)

	// 1. Cascade geometry & compact display threshold (>1536 -> 600x650, <=1536 -> 520x650, min 470x570).
	waWide := rect{X: 0, Y: 0, W: 1920, H: 1040}
	x0, y0, w0, h0 := computePopoutChatBounds(waWide, 100, 60, 1100, 0, 0, 0)
	if w0 != 600 || h0 != 650 {
		t.Fatalf("wide display pop-out size = %dx%d, want 600x650", w0, h0)
	}
	x1, y1, w1, h1 := computePopoutChatBounds(waWide, 100, 60, 1100, 1, x0, y0)
	if w1 != 600 || h1 != 650 || x1 != x0+18 || y1 != y0+32 {
		t.Fatalf("cascade step 1 = (%d,%d %dx%d), want (%d,%d 600x650)", x1, y1, w1, h1, x0+18, y0+32)
	}

	waSmall := rect{X: 0, Y: 0, W: 1366, H: 728}
	_, _, ws, hs := computePopoutChatBounds(waSmall, 40, 20, 1100, 0, 0, 0)
	if ws != 520 || hs != 650 {
		t.Fatalf("<=1536 display pop-out size = %dx%d, want 520x650", ws, hs)
	}

	// Setup 6 conversations in shared inbox.Store.
	s := inbox.NewPrivate()
	defer s.Close()
	uids := []model.ID{"101", "102", "103", "104", "105", "106"}
	names := []string{"An", "Bình", "Chi", "Dũng", "Em", "Phúc"}
	for i := range uids {
		s.DescribeFriend(uids[i], names[i], "")
	}
	installGroups(s, len(uids))
	online = &network{hidden: knownHiddenState(), drafts: map[model.ID]string{}}
	live = true

	// 2. Entrypoint 1: threadMenu contains iconless "Mở cửa sổ riêng" that opens pop-out #1!
	threadMenu(0, 220, 200)
	popoutIdx := -1
	for idx, it := range menuItems {
		if it.icon != "" {
			t.Fatalf("threadMenu row %q must be iconless, got icon=%q", it.label, it.icon)
		}
		if it.label == "Mở cửa sổ riêng" {
			popoutIdx = idx
		}
	}
	if popoutIdx < 0 {
		t.Fatalf("threadMenu missing 'Mở cửa sổ riêng'")
	}
	menuItems[popoutIdx].action()
	closeMenu()
	if len(popoutChats) != 1 || popoutChats[0].threadID != "u101" {
		t.Fatalf("threadMenu action did not open u101 pop-out: len=%d", len(popoutChats))
	}

	// 3. Deduplication: re-opening u101 raises existing window instead of opening a 2nd copy.
	pc1 := popoutChats[0]
	pc1.sub.hidden = true
	pc1.sub.minimized = true
	pc1Again := openPopoutChat("u101")
	if pc1Again != pc1 || len(popoutChats) != 1 || pc1.sub.hidden || pc1.sub.minimized {
		t.Fatalf("deduplication failed: same=%v len=%d hidden=%v min=%v", pc1Again == pc1, len(popoutChats), pc1.sub.hidden, pc1.sub.minimized)
	}

	// 4. Entrypoint 2: Ctrl+Shift+O pops out currently selected thread (u102).
	choose(1)
	if !keyWithModsAlt('o', true, true, false) {
		t.Fatal("Ctrl+Shift+O returned false")
	}
	if len(popoutChats) != 2 || findPopoutChatByThreadID("u102") == nil {
		t.Fatalf("Ctrl+Shift+O did not open u102 pop-out: len=%d", len(popoutChats))
	}

	// 5. A plain conversation-row double-click only selects the row. Pop-out
	// creation is explicit through the context menu or Ctrl+Shift+O.
	vis := visibleRows()
	row2Pos := -1
	for pos, slotIdx := range vis {
		if groups.rows[slotIdx].ID == "u103" {
			row2Pos = pos
			break
		}
	}
	if row2Pos < 0 {
		t.Fatal("u103 not found in visibleRows")
	}
	clickX := navW + 80
	clickY := convListTopY() + row2Pos*rowH + rowH/2
	if !clickOpts(clickX, clickY, 2, false) || selected != vis[row2Pos] {
		t.Fatalf("double-click did not select u103: slot=%d", selected)
	}
	if len(popoutChats) != 2 || findPopoutChatByThreadID("u103") != nil {
		t.Fatalf("double-click unexpectedly opened u103 pop-out: len=%d", len(popoutChats))
	}

	// 6. Open #3, #4 and #5 explicitly, then assert #6 is rejected cleanly.
	if openPopoutChat("u103") == nil || openPopoutChat("u104") == nil || openPopoutChat("u105") == nil {
		t.Fatalf("expected explicit pop-outs 3-5 to open, got len=%d", len(popoutChats))
	}
	toast = ""
	if sixth := openPopoutChat("u106"); sixth != nil || len(popoutChats) != maxPopoutChatWindows {
		t.Fatalf("6th pop-out must be capped at 5: sixth=%v len=%d", sixth, len(popoutChats))
	}
	if !strings.Contains(toast, "5") {
		t.Fatalf("expected 5-window cap toast, got %q", toast)
	}
}

func TestMultiWinChildChatIsolationLiveSyncAndDraftFlushToArchive(t *testing.T) {
	resetMultiWinTestState(t)
	mainWinID = 1
	forceMultiWindowForTest = true
	installMockPopoutFactory(t, 200)

	arch, err := openArchive(t.TempDir(), "multiwin-draft-user")
	if err != nil {
		t.Fatal(err)
	}
	defer arch.close()

	s := inbox.NewPrivate()
	defer s.Close()
	s.DescribeFriend("10", "Main Thread", "")
	s.DescribeFriend("20", "Popout One", "")
	s.DescribeFriend("30", "Popout Two", "")
	s.Add(event.GroupMessage{GroupID: "u10", Message: model.Message{MsgID: "m10-1", SenderName: "Main Thread", Content: "Main msg 1", TimestampMS: 1000}})
	s.Add(event.GroupMessage{GroupID: "u20", Message: model.Message{MsgID: "m20-1", SenderName: "Popout One", Content: "Child1 msg 1", TimestampMS: 1100}})
	s.Add(event.GroupMessage{GroupID: "u30", Message: model.Message{MsgID: "m30-1", SenderName: "Popout Two", Content: "Child2 msg 1", TimestampMS: 1200}})

	installGroups(s, 3)
	live = true
	online = &network{
		archive:    arch,
		hidden:     knownHiddenState(),
		drafts:     map[model.ID]string{},
		draftMarks: map[model.ID]string{},
	}

	// Set distinct Main Window selection, draft, replyTo, scroll offset.
	choose(0)
	draft = "Main unsent draft"
	focus = "draft"
	replyTo = &inbox.Message{ID: "m10-1", Text: "Main msg 1"}
	groups.pageOffset = 2

	pc1 := openPopoutChat("u20")
	pc2 := openPopoutChat("u30")
	if pc1 == nil || pc2 == nil {
		t.Fatal("failed to open pop-out chats")
	}

	// Type independent drafts & replyTo inside pc1 and pc2 via withChildChatContext.
	withChildChatContext(pc1, func() {
		if selected != 1 {
			t.Fatalf("pc1 selected=%d, want 1", selected)
		}
		if draft != "" || replyTo != nil || groups.pageOffset != 0 {
			t.Fatalf("Main state leaked into pc1: draft=%q replyTo=%v pageOffset=%d", draft, replyTo, groups.pageOffset)
		}
		draft = "Child 1 draft"
		editor = draftEditor{editState: editState{text: draft}}
		replyTo = &inbox.Message{ID: "m20-1", Text: "Child1 msg 1"}
		groups.pageOffset = 5
	})

	withChildChatContext(pc2, func() {
		if selected != 2 || draft != "" {
			t.Fatalf("pc1/Main state leaked into pc2: selected=%d draft=%q", selected, draft)
		}
		draft = "Nháp tiếng Việt cần lưu vào archive"
		editor = draftEditor{editState: editState{text: draft}}
	})

	// Verify Main Window globals were 100% untouched!
	if selected != 0 || draft != "Main unsent draft" || replyTo == nil || replyTo.ID != "m10-1" || groups.pageOffset != 2 {
		t.Fatalf("withChildChatContext corrupted Main globals: sel=%d draft=%q reply=%+v off=%d", selected, draft, replyTo, groups.pageOffset)
	}

	// Inject a new live message into shared inbox.Store for u20 and run tickPopoutChatWindows.
	s.Add(event.GroupMessage{GroupID: "u20", Message: model.Message{MsgID: "m20-2", SenderName: "Popout One", Content: "Live incoming sync!", TimestampMS: 2000}})
	groups.refresh()
	mainDirty := false
	pc1.tl.pageOffset = 0 // back at latest so live sync refreshes page
	tickPopoutChatWindows(time.Now(), &mainDirty)

	foundLive := false
	for _, m := range pc1.tl.page {
		if m.ID == "m20-2" && m.Text == "Live incoming sync!" {
			foundLive = true
			break
		}
	}
	if !foundLive {
		t.Fatalf("tickPopoutChatWindows did not live-sync m20-2 into pc1.tl.page: %+v", pc1.tl.page)
	}

	// Closing pc2 flushes its unsent draft to BOTH online.drafts["u30"] AND encrypted SQLite archive!
	closePopoutChat(pc2)
	if online.drafts["u30"] != "Nháp tiếng Việt cần lưu vào archive" {
		t.Fatalf("online.drafts[u30] = %q, want flushed draft", online.drafts["u30"])
	}
	prefs, err := arch.prefs()
	if err != nil {
		t.Fatalf("arch.prefs failed: %v", err)
	}
	if prefs.Drafts["u30"] != "Nháp tiếng Việt cần lưu vào archive" {
		t.Fatalf("archive prefs.Drafts[u30] = %q, want flushed draft", prefs.Drafts["u30"])
	}
	// Main draft still untouched!
	if draft != "Main unsent draft" || selected != 0 {
		t.Fatalf("closing pc2 disturbed Main draft/selected: sel=%d draft=%q", selected, draft)
	}
}

func TestMultiWinAppLockHidesPopoutsClosesPTVAndRestoresOnUnlock(t *testing.T) {
	resetMultiWinTestState(t)
	resetDesktopTestState(t)
	fastAppLockPBKDF2(t)

	mainWinID = 1
	forceMultiWindowForTest = true
	installMockPopoutFactory(t, 300)

	s := inbox.NewPrivate()
	defer s.Close()
	s.DescribeFriend("1", "Alice", "")
	s.DescribeFriend("2", "Bob", "")
	installGroups(s, 2)

	arch, err := openArchive(t.TempDir(), "multiwin-lock-user")
	if err != nil {
		t.Fatal(err)
	}
	defer arch.close()
	online = &network{archive: arch, hidden: knownHiddenState(), drafts: map[model.ID]string{}}

	salt := make([]byte, 16)
	screenLock.prefs = screenLockPrefs{Salt: salt, Verifier: pinVerifier([]byte("1234"), salt), PassLen: 4}

	// Open 2 Pop-Out Chats AND a detached Photo Viewer sub-window.
	pc1 := openPopoutChat("u1")
	pc2 := openPopoutChat("u2")
	if pc1 == nil || pc2 == nil {
		t.Fatal("failed to open pop-outs")
	}
	expandedPhoto = "https://cdn.zadn.vn/private.jpg"
	ptvSubWin = &sdlSubWindow{
		win:      0x4001,
		windowID: 350,
		kind:     subWinPhoto,
		w:        900,
		h:        600,
		dpiScale: 1.0,
		title:    ptvWinTitle,
	}
	registerSubWindow(ptvSubWin)

	// Engage App Lock -> MUST close PTV AND hide both Pop-Out Chats (marking hiddenByLock)!
	screenLock.start("unlock")
	if !screenLock.open() {
		t.Fatal("screenLock did not engage")
	}
	if ptvSubWin != nil || photoOpen() {
		t.Fatalf("AppLock did not close detached PTV: ptvSubWin=%v photoOpen=%v", ptvSubWin, photoOpen())
	}
	if !pc1.sub.hidden || !pc1.sub.hiddenByLock || !pc2.sub.hidden || !pc2.sub.hiddenByLock {
		t.Fatalf("AppLock did not hide pop-out chats: pc1=(hidden=%v,byLock=%v) pc2=(hidden=%v,byLock=%v)",
			pc1.sub.hidden, pc1.sub.hiddenByLock, pc2.sub.hidden, pc2.sub.hiddenByLock)
	}

	// Unlock with valid passcode -> restores BOTH Pop-Out Chats while PTV stays closed!
	typeLockDigits(&screenLock, "1234")
	enter := makeSDLKeyDownEvent(13, false)
	screenLock.event(&enter)
	if screenLock.open() {
		t.Fatalf("screenLock failed to unlock: warning=%q", screenLock.warning)
	}
	if pc1.sub.hidden || pc1.sub.hiddenByLock || pc2.sub.hidden || pc2.sub.hiddenByLock {
		t.Fatalf("Unlock did not restore pop-out chats: pc1=(hidden=%v,byLock=%v) pc2=(hidden=%v,byLock=%v)",
			pc1.sub.hidden, pc1.sub.hiddenByLock, pc2.sub.hidden, pc2.sub.hiddenByLock)
	}
	if ptvSubWin != nil || photoOpen() {
		t.Fatal("PTV must remain closed after AppLock unlock")
	}
}

func TestMultiWinIdleDeadlineZeroCPUAndMinimizedMainSubWake(t *testing.T) {
	resetMultiWinTestState(t)
	mainWinID = 1
	forceMultiWindowForTest = true
	installMockPopoutFactory(t, 400)

	s := inbox.NewPrivate()
	defer s.Close()
	s.DescribeFriend("1", "Idle One", "")
	s.DescribeFriend("2", "Idle Two", "")
	installGroups(s, 2)

	pc1 := openPopoutChat("u1")
	pc2 := openPopoutChat("u2")
	if pc1 == nil || pc2 == nil {
		t.Fatal("failed to open idle pop-outs")
	}

	now := time.Now()
	windowHidden = false
	windowMinimized = false
	windowFocused = true
	toast = ""

	// 1. All windows idle -> 0.00% CPU (full 60,000ms idleSafetyCapMS sleep).
	dl := loopNextDeadline(now)
	if got := waitTimeoutMS(now, dl, idleSafetyCapMS); got != idleSafetyCapMS {
		t.Fatalf("all-idle multi-window waitTimeoutMS = %d, want %d (0.00%% idle CPU)", got, idleSafetyCapMS)
	}

	// 2. Main minimized, visible detached Call window active -> MUST wake promptly (<= 33ms)!
	windowMinimized = true
	windowFocused = false
	activeCall = &callState{video: true}
	callSubWin = &sdlSubWindow{
		win:      0x4100,
		windowID: 450,
		kind:     subWinCall,
		w:        760,
		h:        540,
		dpiScale: 1.0,
	}
	registerSubWindow(callSubWin)

	if !multiWindowHasAnimatingSub() {
		t.Fatal("expected multiWindowHasAnimatingSub() == true for visible active call sub-window")
	}
	dlAnim := loopNextDeadline(now)
	if got := waitTimeoutMS(now, dlAnim, idleSafetyCapMS); got > 33 {
		t.Fatalf("minimized Main + visible Call waitTimeoutMS = %d, want <= 33ms", got)
	}

	// 3. When Call sub-window is hidden/minimized and Main is minimized -> returns to deep sleep if no floating mini-bar.
	callSubWin.hidden = true
	activeCall = nil
	if multiWindowHasAnimatingSub() {
		t.Fatal("expected multiWindowHasAnimatingSub() == false when all sub-windows idle/hidden")
	}
}

func TestMultiWinHitTestAndNotifSuppression(t *testing.T) {
	resetMultiWinTestState(t)
	mainWinID = 1
	forceMultiWindowForTest = true
	installMockPopoutFactory(t, 500)

	s := inbox.NewPrivate()
	defer s.Close()
	s.DescribeFriend("1", "Main Chat", "")
	s.DescribeFriend("2", "Popout Chat", "")
	installGroups(s, 2)
	choose(0)

	pc := openPopoutChat("u2")
	if pc == nil {
		t.Fatal("failed to open pop-out")
	}

	// Hit-test classification on 600x650 pop-out chat window.
	if got := hitTestPopoutChatSubWindow(pc.sub, 2, 2); got != sdlHitTestResizeTopLeft {
		t.Fatalf("top-left corner hit-test = %d, want ResizeTopLeft(%d)", got, sdlHitTestResizeTopLeft)
	}
	if got := hitTestPopoutChatSubWindow(pc.sub, 200, 12); got != sdlHitTestDraggable {
		t.Fatalf("titlebar drag strip hit-test = %d, want Draggable(%d)", got, sdlHitTestDraggable)
	}
	if got := hitTestPopoutChatSubWindow(pc.sub, 580, 12); got != sdlHitTestNormal {
		t.Fatalf("close button hit-test = %d, want Normal(%d)", got, sdlHitTestNormal)
	}
	if got := hitTestPopoutChatSubWindow(pc.sub, 300, 300); got != sdlHitTestNormal {
		t.Fatalf("body hit-test = %d, want Normal(%d)", got, sdlHitTestNormal)
	}

	// Notification suppression when Main is unfocused but Pop-Out Chat for u2 IS focused.
	windowFocused = false
	pc.sub.focused = true
	pc.sub.hidden = false
	pc.sub.minimized = false
	if !isThreadFocusedInAnyWindow("u2") {
		t.Fatal("expected isThreadFocusedInAnyWindow(u2) == true when u2 pop-out is focused")
	}
	if isThreadFocusedInAnyWindow("u1") {
		t.Fatal("expected isThreadFocusedInAnyWindow(u1) == false when Main is unfocused")
	}
}

// =============================================================================
// Tier 2 — Live SDL2 Multi-Window GPU/Software Integration Test (TEST_GPU=1)
// =============================================================================

func TestMultiWinSDL2LiveWindowsRenderAndZeroTextureLeak(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("set TEST_GPU=1 to run live SDL2 multi-window integration test")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	resetMultiWinTestState(t)

	initSDL(true)
	defer func() {
		closeAllPopoutChats()
		closePhotoSubWindow()
		closeCallSubWindow()
		destroyAllSubWindows()
		shutdown()
		if alive := sdlTexAlive.Load(); alive != 0 {
			t.Errorf("SDL texture leak after multi-window shutdown: sdlTexAlive=%d, want 0", alive)
		}
	}()

	forceMultiWindowForTest = true
	subWindowHiddenForTest = true

	s := inbox.NewPrivate()
	defer s.Close()
	s.DescribeFriend("1001", "Trúc Nguyễn", "")
	s.DescribeFriend("1002", "Minh Quân", "")
	s.Describe("2001", "Nhóm Multi-Window", 6)
	nowMS := time.Now().UnixMilli()
	s.Add(event.GroupMessage{GroupID: "u1001", Message: model.Message{MsgID: "m1", SenderName: "Trúc Nguyễn", Content: "Xin chào từ cửa sổ chính!", TimestampMS: nowMS - 5000}})
	s.Add(event.GroupMessage{GroupID: "u1002", Message: model.Message{MsgID: "m2", SenderName: "Minh Quân", Content: "Tin nhắn trong cửa sổ tách riêng!", TimestampMS: nowMS - 3000}})
	s.Add(event.GroupMessage{GroupID: "2001", Message: model.Message{MsgID: "m3", SenderName: "Lan", Content: "Nhóm thảo luận đa cửa sổ", TimestampMS: nowMS - 1000}})
	installGroups(s, 3)
	choose(0)

	mainWID := mainWindowID()
	if mainWID == 0 {
		t.Fatal("expected non-zero mainWindowID() after initSDL(true)")
	}

	// Upload a shared avatar texture on Main to exercise cross-renderer texture bridging.
	avImg := image.NewNRGBA(image.Rect(0, 0, 48, 48))
	for y := 0; y < 48; y++ {
		for x := 0; x < 48; x++ {
			avImg.SetNRGBA(x, y, color.NRGBA{R: 20, G: 110, B: 245, A: 255})
		}
	}
	sharedKey := key{typ: 6, size: 48, mode: 0, val: "https://ava.zadn.vn/mw-test.png"}
	upload(sharedKey, avImg)
	if textures[sharedKey] == nil || textures[sharedKey].srcNRGBA == nil {
		t.Fatal("expected Main renderer avatar texture to retain srcNRGBA for cross-renderer bridging")
	}

	// 1. Open Pop-Out Chat #1 ("u1002") and Pop-Out Chat #2 ("2001") as REAL SDL_Window + SDL_Renderer!
	pc1 := openPopoutChat("u1002")
	pc2 := openPopoutChat("2001")
	if pc1 == nil || pc1.sub == nil || pc1.sub.win == 0 || pc1.sub.renderer == 0 {
		t.Fatalf("failed to create live SDL2 Pop-Out Chat #1: %+v", pc1)
	}
	if pc2 == nil || pc2.sub == nil || pc2.sub.win == 0 || pc2.sub.renderer == 0 {
		t.Fatalf("failed to create live SDL2 Pop-Out Chat #2: %+v", pc2)
	}

	// 2. Open REAL detached "Zalo Photo" window FROM inside Pop-Out Chat #1 (verifying openerWinID == pc1.sub.windowID)!
	photoMsg := inbox.Message{
		ID:     "m-photo-mw",
		Sender: "Minh Quân",
		Text:   "[Hình ảnh]",
		Thumb:  "https://cdn.zadn.vn/mw-photo-thumb.jpg",
		Extra:  `{"url":"https://cdn.zadn.vn/mw-photo-full.jpg"}`,
	}
	withRenderTarget(pc1.sub, func() {
		withChildChatContext(pc1, func() {
			openPhoto(photoMsg)
		})
	})
	stampPhotoOpenerIfDetached(pc1.sub.windowID)
	ptvSub := ptvSubWin
	if ptvSub == nil || ptvSub.win == 0 || ptvSub.renderer == 0 {
		t.Fatalf("openPhoto from Pop-Out #1 did not spawn detached live SDL2 Zalo Photo sub-window: ptvSubWin=%+v", ptvSub)
	}
	if ptvSub.title != ptvWinTitle {
		t.Fatalf("detached PTV title=%q, want %q", ptvSub.title, ptvWinTitle)
	}
	if mainPhotoOverlayOpen() {
		t.Fatal("mainPhotoOverlayOpen() must be false when Zalo Photo is detached")
	}

	// 3. Open REAL detached "Zalo Call - Minh Quân" native OS window via activeCall.show()
	//    (verifying portrait 1-1 Voice size, native OS titlebar, Main unlocked, minimize/restore)!
	activeCall = &callState{name: "Minh Quân", status: "Đang đổ chuông ...", video: false, phase: callRinging}
	activeCall.show()
	callSub := callSubWin
	if callSub == nil || callSub.win == 0 || callSub.renderer == 0 {
		t.Fatalf("activeCall.show() did not spawn detached live SDL2 Zalo Call sub-window: callSubWin=%+v", callSub)
	}
	if callSub.title != "Zalo Call - Minh Quân" {
		t.Fatalf("detached Zalo Call title=%q want %q", callSub.title, "Zalo Call - Minh Quân")
	}
	if callSub.onHitTest != nil {
		t.Fatal("detached Zalo Call must use native OS titlebar (onHitTest == nil), not custom frameless hit-test")
	}
	if callSub.h <= callSub.w {
		t.Fatalf("detached 1-1 Voice Call must open in portrait orientation (~452x695), got %dx%d", callSub.w, callSub.h)
	}
	_, _, vw, vh, vminW, vminH := computeCallInitialBoundsFor(&callState{name: "Minh Quân", video: true}, mainWID)
	if vw <= vh || vminW != callWinMinW || vminH != callWinMinH {
		t.Fatalf("1-1 Video Call must compute 16:9 landscape bounds (min %dx%d), got %dx%d (min %dx%d)", callWinMinW, callWinMinH, vw, vh, vminW, vminH)
	}
	if activeCall.screen != nil {
		t.Fatal("detached Zalo Call must not hijack Main window modal deskSheet")
	}
	activeCall.minimize()
	if !callSub.hidden || !activeCall.isMinimized() {
		t.Fatalf("activeCall.minimize() did not hide Zalo Call sub-window: hidden=%v min=%v", callSub.hidden, activeCall.isMinimized())
	}
	activeCall.show()
	if callSub.hidden || activeCall.isMinimized() {
		t.Fatalf("activeCall.show() did not restore Zalo Call sub-window: hidden=%v min=%v", callSub.hidden, activeCall.isMinimized())
	}

	// 4. Verify all 5 live OS windows have distinct, non-zero SDL windowIDs!
	seenWIDs := map[uint32]string{mainWID: "Main"}
	for _, entry := range []struct {
		name string
		sub  *sdlSubWindow
	}{
		{"Pop-Out #1", pc1.sub},
		{"Pop-Out #2", pc2.sub},
		{"Zalo Photo", ptvSub},
		{"Zalo Call", callSub},
	} {
		wid := entry.sub.windowID
		if wid == 0 {
			t.Fatalf("%s has zero windowID", entry.name)
		}
		if prev, dup := seenWIDs[wid]; dup {
			t.Fatalf("%s shares duplicate windowID %d with %s", entry.name, wid, prev)
		}
		seenWIDs[wid] = entry.name
		if subWindowByID(wid) != entry.sub {
			t.Fatalf("subWindowByID(%d) did not return %s", wid, entry.name)
		}
	}
	if ptvSub.openerWinID != pc1.sub.windowID {
		t.Fatalf("Zalo Photo openerWinID=%d, want Pop-Out #1 windowID=%d", ptvSub.openerWinID, pc1.sub.windowID)
	}

	// 5. Render frames across ALL 5 live SDL renderers (Main + Photo + Call + 2 Pop-Out Chats) in both Day & Night themes!
	for _, th := range []palette{day, night} {
		theme = th
		scene()
		api.RenderPresent(renderer)

		markSubWindowsDirty()
		renderAllDirtySubWindows()
	}
	theme = day

	// Verify isolated per-renderer texture maps (sub-window textures populated independently from Main).
	if len(pc1.sub.textures) == 0 || len(pc2.sub.textures) == 0 {
		t.Fatalf("expected pop-out renderers to own their own textures: pc1=%d pc2=%d", len(pc1.sub.textures), len(pc2.sub.textures))
	}
	if pc1.sub.textures[sharedKey] == nil {
		t.Fatal("expected shared avatar texture to bridge onto Pop-Out #1 renderer via withRenderTarget")
	}
	if pc1.sub.textures[sharedKey].id == textures[sharedKey].id {
		t.Fatal("cross-renderer texture safety violated: Pop-Out #1 reused Main renderer's SDL_Texture handle!")
	}

	// Verify Vietnamese IME preedit (0x302) + text commit (0x303) + lastTextInputWin tracking on Pop-Out #1!
	focusEv := makeMultiWinEvent(0x200, pc1.sub.windowID)
	focusEv[12] = sdlWindowEventFocusGained
	mx, my := 0, 0
	dirty := false
	handleLoopEvent(&focusEv, &mx, &my, &dirty)

	editEv := makeMultiWinEvent(0x302, pc1.sub.windowID)
	copy(editEv[12:44], "cha")
	binary.LittleEndian.PutUint32(editEv[44:48], 0)
	binary.LittleEndian.PutUint32(editEv[48:52], 3)
	handleLoopEvent(&editEv, &mx, &my, &dirty)
	if !pc1.comp.editor.composing() {
		t.Fatal("Pop-Out #1 SDL_TEXTEDITING did not set IME composition state")
	}
	if editor.composing() {
		t.Fatal("Pop-Out #1 IME composition leaked into Main window editor")
	}

	txtEv := makeMultiWinEvent(0x303, pc1.sub.windowID)
	copy(txtEv[12:44], "Xin chào")
	handleLoopEvent(&txtEv, &mx, &my, &dirty)
	if pc1.comp.draft != "Xin chào" {
		t.Fatalf("Pop-Out #1 SDL_TEXTINPUT draft=%q, want %q", pc1.comp.draft, "Xin chào")
	}
	if draft != "" {
		t.Fatalf("Pop-Out #1 text input leaked into Main draft=%q", draft)
	}
	if lastTextInputWin != pc1.sub.win {
		t.Fatalf("lastTextInputWin=0x%x, want Pop-Out #1 win=0x%x", lastTextInputWin, pc1.sub.win)
	}

	// Verify right-click composer context menu & mouse wheel inside Pop-Out #1 stay isolated from Main!
	rcEv := makeMultiWinEvent(0x401, pc1.sub.windowID)
	rcEv[16] = 3 // right button
	binary.LittleEndian.PutUint32(rcEv[20:24], uint32(int32(120)))
	binary.LittleEndian.PutUint32(rcEv[24:28], uint32(int32(pc1.sub.h-24)))
	handleLoopEvent(&rcEv, &mx, &my, &dirty)
	if len(pc1.comp.menuItems) == 0 {
		t.Fatal("right-click inside Pop-Out #1 composer did not open child context menu")
	}
	if len(menuItems) != 0 {
		t.Fatalf("Pop-Out #1 context menu leaked into Main menuItems (len=%d)", len(menuItems))
	}
	// Render frame with child context menu open on Pop-Out #1 renderer.
	pc1.sub.dirty = true
	renderAllDirtySubWindows()

	// Dismiss child menu with Esc, then verify wheel scroll on Pop-Out #1 timeline.
	escEv := makeMultiWinEvent(0x300, pc1.sub.windowID)
	binary.LittleEndian.PutUint32(escEv[20:24], uint32(27))
	handleLoopEvent(&escEv, &mx, &my, &dirty)
	if len(pc1.comp.menuItems) != 0 {
		t.Fatalf("Esc did not dismiss Pop-Out #1 menu: len=%d", len(pc1.comp.menuItems))
	}
	wheelEv := makeMultiWinEvent(0x403, pc1.sub.windowID)
	binary.LittleEndian.PutUint32(wheelEv[20:24], uint32(1))
	pc1.mouseX, pc1.mouseY = 200, 200
	handleLoopEvent(&wheelEv, &mx, &my, &dirty)

	// Open unified Emoji/Sticker/GIF media dock inside Pop-Out #1, poll via tickPopoutChatWindows
	// (must stay on Main Renderer), render on Pop-Out #1, then close Pop-Out #1 cleanly with 0 leaks!
	withRenderTarget(pc1.sub, func() {
		withChildChatContext(pc1, func() {
			emojiPicker(pc1.sub.w-70, pc1.sub.h-24)
		})
	})
	if pc1.comp.sheet == nil || !isMediaDockSheet(pc1.comp.sheet) {
		t.Fatalf("expected media-dock sheet inside Pop-Out #1, got %+v", pc1.comp.sheet)
	}
	mainDirty := false
	tickPopoutChatWindows(time.Now(), &mainDirty)
	pc1.sub.dirty = true
	renderAllDirtySubWindows()

	// 6. Close Pop-Out #1 via synthetic SDL_WINDOWEVENT_CLOSE and confirm Main stays alive!
	closeEv := makeMultiWinEvent(0x200, pc1.sub.windowID)
	closeEv[12] = sdlWindowEventClose
	keepRunning, _ := handleLoopEvent(&closeEv, &mx, &my, &dirty)
	if !keepRunning {
		t.Fatal("closing live Pop-Out #1 via SDL_WINDOWEVENT_CLOSE must NOT exit Main")
	}
	if len(popoutChats) != 1 || popoutChats[0] != pc2 {
		t.Fatalf("expected only Pop-Out #2 remaining, got len=%d", len(popoutChats))
	}

	// Clean up remaining sub-windows cleanly (deferred shutdown verifies sdlTexAlive == 0).
	activeCall = nil
	closeCallSubWindow()
	closePhotoSubWindow()
	closeAllPopoutChats()
	if len(activeSubWindows()) != 0 {
		t.Fatalf("expected 0 active sub-windows after teardown, got %d", len(activeSubWindows()))
	}
}

func TestMultiWinNestedClosePhotoAndCallNoStateResurrection(t *testing.T) {
	resetMultiWinTestState(t)
	mainWinID = 1
	forceMultiWindowForTest = true

	// 1. Nested closePhoto() via Alt+F4 inside handlePhotoSubWindowEvent (which holds withPTVSubSheet)
	//    must cleanly dismiss active ptvOverlay sheet/menu/modal WITHOUT resurrecting stale state.
	ptvSheetReleased := 0
	expandedPhoto = "https://cdn.zadn.vn/nested-close.jpg"
	ptvSubWin = &sdlSubWindow{
		win:      0x4501,
		windowID: 551,
		focused:  true,
		kind:     subWinPhoto,
		w:        960,
		h:        600,
		dpiScale: 1.0,
		title:    ptvWinTitle,
	}
	registerSubWindow(ptvSubWin)
	ptvOverlay = ptvOverlayState{
		sheet:      &deskSheet{title: "PTV Info", release: func() { ptvSheetReleased++ }},
		menuItems:  []menuEntry{{label: "Lưu ảnh"}},
		modalTitle: "OCR",
		modalText:  "Sample text",
	}

	altF4Photo := makeMultiWinEvent(0x300, 551)
	binary.LittleEndian.PutUint32(altF4Photo[20:24], uint32(1073741885))
	altF4Photo[25] = 1 // Alt modifier
	handleSubWindowEvent(ptvSubWin, altF4Photo)

	if ptvSubWin != nil || photoOpen() {
		t.Fatalf("Alt+F4 did not close detached PTV: ptvSubWin=%v photoOpen=%v", ptvSubWin, photoOpen())
	}
	if ptvSubSheetActive {
		t.Fatal("ptvSubSheetActive leaked true after nested closePhoto")
	}
	if ptvSheetReleased != 1 {
		t.Fatalf("ptvOverlay sheet release count = %d, want 1", ptvSheetReleased)
	}
	if ptvOverlay.sheet != nil || len(ptvOverlay.menuItems) != 0 || ptvOverlay.modalTitle != "" {
		t.Fatalf("nested closePhoto resurrected stale ptvOverlay state: sheet=%v menu=%d modal=%q",
			ptvOverlay.sheet, len(ptvOverlay.menuItems), ptvOverlay.modalTitle)
	}

	// 2. Nested closeCallSubWindow() via Alt+F4 inside handleCallSubWindowEvent (which holds withCallSubSheet)
	//    must call dismissSheet() on callSubSheet and NEVER resurrect it on unwind.
	callSheetReleased := 0
	activeCall = &callState{name: "Nested Call", status: "Đang gọi…"}
	callSubWin = &sdlSubWindow{
		win:      0x4502,
		windowID: 552,
		kind:     subWinCall,
		w:        callWinDefaultW,
		h:        callWinDefaultH,
		dpiScale: 1.0,
		title:    callWinDefaultTitle,
	}
	registerSubWindow(callSubWin)
	callSubSheet = &deskSheet{title: "Thiết bị gọi", release: func() { callSheetReleased++ }}

	altF4Call := makeMultiWinEvent(0x300, 552)
	binary.LittleEndian.PutUint32(altF4Call[20:24], uint32(1073741885))
	altF4Call[25] = 1 // Alt modifier
	handleSubWindowEvent(callSubWin, altF4Call)

	if callSubWin != nil || activeCall != nil {
		t.Fatalf("Alt+F4 did not hangup/close detached Call: callSubWin=%v activeCall=%v", callSubWin, activeCall)
	}
	if callSubSheetActive {
		t.Fatal("callSubSheetActive leaked true after nested closeCallSubWindow")
	}
	if callSheetReleased != 1 {
		t.Fatalf("callSubSheet release count = %d, want 1", callSheetReleased)
	}
	if callSubSheet != nil {
		t.Fatalf("nested closeCallSubWindow resurrected stale callSubSheet: %+v", callSubSheet)
	}
}

func TestMultiWinMainWindowModalPromotionTargetsMainWin(t *testing.T) {
	resetMultiWinTestState(t)
	oldWin := win
	oldRaise := api.RaiseWindow
	oldHost := desktopOS.window
	defer func() {
		win = oldWin
		api.RaiseWindow = oldRaise
		desktopOS.window = oldHost
	}()

	const fakeMainWin = uintptr(0xAAA0)
	win = fakeMainWin
	mainWinID = 1
	forceMultiWindowForTest = true
	installMockPopoutFactory(t, 600)

	s := inbox.NewPrivate()
	defer s.Close()
	s.DescribeFriend("1", "Modal Target", "")
	installGroups(s, 1)

	pc := openPopoutChat("u1")
	if pc == nil || pc.sub == nil || pc.sub.win == fakeMainWin {
		t.Fatalf("failed to create distinct pop-out window handle: %+v", pc)
	}

	var raisedPtrs []uintptr
	api.RaiseWindow = func(w uintptr) {
		raisedPtrs = append(raisedPtrs, w)
	}
	desktopOS.window = nil // isolate api.RaiseWindow check first

	// Promote a Main confirm modal from INSIDE withRenderTarget(pc.sub) + withChildChatContext(pc).
	withRenderTarget(pc.sub, func() {
		if win != pc.sub.win {
			t.Fatalf("expected swapped win=0x%x inside withRenderTarget, got 0x%x", pc.sub.win, win)
		}
		if got := mainWindowPtr(); got != fakeMainWin {
			t.Fatalf("mainWindowPtr() inside withRenderTarget = 0x%x, want Main 0x%x", got, fakeMainWin)
		}
		withChildChatContext(pc, func() {
			modalTitle = "Xác nhận xóa"
			modalText = "Xóa tin nhắn này?"
		})
	})

	if len(raisedPtrs) == 0 {
		t.Fatal("promoting Main modal from Pop-Out did not call api.RaiseWindow")
	}
	for _, ptr := range raisedPtrs {
		if ptr != fakeMainWin {
			t.Fatalf("modal promotion raised wrong window 0x%x (sub=0x%x), want Main 0x%x", ptr, pc.sub.win, fakeMainWin)
		}
	}
	if modalTitle != "Xác nhận xóa" {
		t.Fatalf("promoted modalTitle=%q, want 'Xác nhận xóa'", modalTitle)
	}
	modalTitle, modalText = "", ""
}

func TestMultiWinPopoutMediaDockPollAndDismissStayOnMainRenderer(t *testing.T) {
	resetMultiWinTestState(t)
	oldRend := renderer
	defer func() { renderer = oldRend }()

	const mainRend = uintptr(0x1111)
	const subRend = uintptr(0x7777)
	renderer = mainRend
	mainWinID = 1
	forceMultiWindowForTest = true
	installMockPopoutFactory(t, 700)

	s := inbox.NewPrivate()
	defer s.Close()
	s.DescribeFriend("1", "Media Dock Chat", "")
	installGroups(s, 1)

	if !isMediaDockSheet(&deskSheet{emojis: &emojiPanel{}}) {
		t.Fatal("expected sheet with emojis != nil to be classified as media-dock sheet")
	}
	if !isMediaDockSheet(&deskSheet{panel: &gifPanel{}}) {
		t.Fatal("expected sheet with *gifPanel to be classified as media-dock sheet")
	}
	if !isMediaDockSheet(&deskSheet{panel: &stickerPackPreviewPanel{}}) {
		t.Fatal("expected sheet with *stickerPackPreviewPanel to be classified as media-dock sheet")
	}
	if isMediaDockSheet(&deskSheet{title: "Plain sheet"}) {
		t.Fatal("plain sheet must not be classified as media-dock sheet")
	}

	pc := openPopoutChat("u1")
	if pc == nil || pc.sub == nil {
		t.Fatal("failed to open pop-out chat")
	}
	pc.sub.renderer = subRend

	var createRenderers []uintptr
	var destroyRenderers []uintptr
	ops := gifTextureOps{
		create: func(im *image.NRGBA) *tex {
			createRenderers = append(createRenderers, renderer)
			return &tex{id: 0x99, w: im.Bounds().Dx(), h: im.Bounds().Dy()}
		},
		update: func(t *tex, im *image.NRGBA) bool {
			createRenderers = append(createRenderers, renderer)
			return true
		},
		destroy: func(t *tex) {
			destroyRenderers = append(destroyRenderers, renderer)
		},
	}
	mediaCache := newGIFCache(gifCacheConfig{texOps: &ops})
	// Queue a decoded static image into mediaCache.done so tick() invokes texOps.create during poll()!
	testURL := "https://media.giphy.com/mw-test.gif"
	img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	mediaCache.entries[testURL] = &gifCacheEntry{
		url:     testURL,
		state:   gifStateLoading,
		visible: true,
	}
	mediaCache.pending[testURL] = 1
	mediaCache.done <- gifDecodedResult{
		url:    testURL,
		gen:    1,
		static: img,
	}

	gp := &gifPanel{
		cache:     mediaCache,
		ownsCache: true,
		ctrl:      newGIFPickerController(nil, t.Context(), nil, ""),
	}

	var releaseRend uintptr
	pc.comp.sheet = &deskSheet{
		title: "Biểu cảm",
		emojis: &emojiPanel{
			mode: popoverTabGIF,
			gifs: gp,
		},
		release: func() {
			releaseRend = renderer
			gp.close()
		},
	}

	// 1. tickPopoutChatWindows MUST poll media-dock sheet on Main Renderer (never subRend)!
	mainDirty := false
	tickPopoutChatWindows(time.Now(), &mainDirty)
	if renderer != mainRend || activePaintSub != nil {
		t.Fatalf("after tickPopoutChatWindows: renderer=0x%x activePaintSub=%v, want Main 0x%x nil", renderer, activePaintSub, mainRend)
	}
	if len(createRenderers) == 0 {
		t.Fatal("expected gifCache.tick() inside tickPopoutChatWindows to invoke texOps.create")
	}
	for _, r := range createRenderers {
		if r != mainRend {
			t.Fatalf("media-dock sheet.poll() created GIF texture on renderer 0x%x (sub=0x%x), want Main 0x%x", r, subRend, mainRend)
		}
	}

	// 2. closePopoutChat MUST dismiss media-dock sheet on Main Renderer (never subRend)!
	closePopoutChat(pc)
	if releaseRend != mainRend {
		t.Fatalf("media-dock dismissSheet ran on renderer 0x%x (sub=0x%x), want Main 0x%x", releaseRend, subRend, mainRend)
	}
	if len(destroyRenderers) == 0 {
		t.Fatal("expected gifPanel.close() to destroy cached GIF texture")
	}
	for _, r := range destroyRenderers {
		if r != mainRend {
			t.Fatalf("gifPanel.close() destroyed GIF texture on renderer 0x%x, want Main 0x%x", r, mainRend)
		}
	}
}

func TestMainInactiveWhileChildOwnsConversation(t *testing.T) {
	resetMultiWinTestState(t)
	mainWinID = 1
	forceMultiWindowForTest = true
	installMockPopoutFactory(t, 1800)
	s := inbox.NewPrivate()
	defer s.Close()
	s.DescribeFriend("101", "An", "")
	s.DescribeFriend("102", "Bình", "")
	installGroups(s, 2)
	online = &network{current: "u101", hidden: knownHiddenState(), drafts: map[model.ID]string{}}
	windowFocused, windowHidden, windowMinimized = true, false, false
	activeNavTab = TabMessages
	live = true
	selected = 0
	focus = "draft"
	draft = "Nháp gốc"
	pc := openPopoutChat("u101")
	if pc == nil || pc.comp.draft != "Nháp gốc" || selectedPopout() != pc || !composerReadOnly() {
		t.Fatal("child did not acquire the selected editor")
	}
	pc.sub.focused = false
	if mainChatExposed() || isThreadFocusedInAnyWindow("u101") {
		t.Fatal("covered main chat treated as exposed")
	}
	if _, ok := online.focusedReadView(); ok {
		t.Fatal("inactive window can acknowledge a message")
	}
	withChildChatContext(pc, func() {
		if selectedPopout() != nil || composerReadOnly() {
			t.Fatal("editor blocked in child")
		}
		draft = "Nháp sửa ở cửa sổ riêng"
	})
	online.saveDraft("u101", draft)
	if online.drafts["u101"] != pc.comp.draft {
		t.Fatal("main autosave overwrote child draft")
	}
	choose(1)
	if selectedPopout() != nil {
		t.Fatal("different conversation covered")
	}
	choose(0)
	pc.sub.hidden, pc.sub.minimized = true, true
	g := inactiveChatGeometry()
	if !clickOpts(g.child.X+12, g.child.Y+16, 1, false) || pc.sub.hidden || pc.sub.minimized || len(popoutChats) != 1 {
		t.Fatal("focus action lost target")
	}
	if !clickOpts(g.here.X+12, g.here.Y+16, 1, false) || len(popoutChats) != 0 || draft != "Nháp sửa ở cửa sổ riêng" || selected != 0 {
		t.Fatalf("return to main failed draft=%q selected=%d", draft, selected)
	}
	pc = openPopoutChat("u101")
	pc.comp.draft = ""
	closePopoutChat(pc)
	if online.drafts["u101"] != "" || draft != "" {
		t.Fatal("child-cleared draft resurrected on return")
	}
}

func TestInactiveWindowSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("SDL required")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	resetMultiWinTestState(t)
	live = false
	initSDL(true)
	defer shutdown()
	oldW, oldH := W, H
	defer func() { W, H = oldW, oldH }()
	for _, sz := range [][2]int{{1100, 800}, {820, 560}, {470, 450}, {375, 370}} {
		W, H = sz[0], sz[1]
		compactShowChat = true
		fill(0, 0, W, H, theme.bg)
		drawInactiveChat()
		g := inactiveChatGeometry()
		if g.child.X < chatLeft() || g.here.Y+g.here.H > H || g.here.X+g.here.W > W || g.child.Y+g.child.H > g.here.Y {
			t.Fatalf("controls clipped at %v %+v", sz, g)
		}
		if W == 1100 {
			if folder := os.Getenv("ZALO_SYNC_PREVIEW_DIR"); folder != "" {
				snap(filepath.Join(folder, "inactive-window.png"))
			}
		}
	}
}
