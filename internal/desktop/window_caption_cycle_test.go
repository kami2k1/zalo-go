package desktop

import (
	"os"
	"runtime"
	"testing"

	"zalo-go/internal/inbox"
)

func TestPopoutFirstWindowSizeAndCascadeReset(t *testing.T) {
	first := captionFixture(t)
	closePopoutChat(first)
	dpiScale = 1
	api.GetWindowPosition = func(_ uintptr, x, y *int32) { *x, *y = 100, 60 }
	api.GetDisplayUsableBounds = func(_ int32, b *rect) int32 { *b = rect{0, 0, 1920, 1040}; return 0 }
	W = 800
	pc := openPopoutChat("u2")
	if pc == nil {
		t.Fatal("missing compact child")
	}
	if pc.sub.w != 470 || pc.sub.h != 570 || pc.posX != 900 || pc.posY != 92 {
		t.Errorf("first compact child at (%d,%d) %dx%d, want (900,92) 470x570", pc.posX, pc.posY, pc.sub.w, pc.sub.h)
	}
	W = 1100
	next := openPopoutChat("u1")
	if next == nil {
		t.Fatal("missing second child")
	}
	if next.sub.w != 470 || next.sub.h != 570 || next.posX != 918 || next.posY != 124 {
		t.Errorf("second child at (%d,%d) %dx%d, want (918,124) 470x570", next.posX, next.posY, next.sub.w, next.sub.h)
	}
	closeAllPopoutChats()
	pc = openPopoutChat("u2")
	if pc == nil {
		t.Fatal("missing child after final close")
	}
	if pc.sub.w != 600 || pc.sub.h != 650 || pc.posX != 100+navW+pcConvListW || pc.posY != 92 {
		t.Errorf("first child after final close should use the current main window (%d,%d) %dx%d", pc.posX, pc.posY, pc.sub.w, pc.sub.h)
	}
}

func TestPopoutShareCloseOverCaption(t *testing.T) {
	pc := captionFixture(t)
	sub := pc.sub
	sub.w, sub.h = 470, 570
	d := &deskSheet{title: "Chia sẻ"}
	p := &forwardDialog{owner: d}
	d.panel = p
	pc.comp.sheet = d
	var closeRect rect
	withRenderTarget(sub, func() { closeRect = p.layout().close })
	x, y := int(closeRect.X+closeRect.W)-7, int(closeRect.Y)+3
	if y >= titleH || classifyPopoutTitleBtn(x, y, sub.w) != 3 || !sheetRectContains(closeRect, x, y) {
		t.Fatal("fixture did not overlap the popout caption close button")
	}
	captionEvent(t, captionMouse(sub.windowID, 0x400, x, y, sub.dpiScale, 1))
	if pc.hoverTitleBtn != 0 {
		t.Error("hovering the dialog highlighted the underlying window control")
	}
	captionEvent(t, captionMouse(sub.windowID, 0x401, x, y, sub.dpiScale, 1))
	if pc.sub != sub || sub.closing || findPopoutChatByThreadID(pc.threadID) != pc || pc.comp.sheet != nil {
		t.Fatal("closing the share dialog also closed the conversation")
	}
	captionEvent(t, captionMouse(sub.windowID, 0x401, x, y, sub.dpiScale, 1))
	if pc.sub != nil || !sub.closing {
		t.Fatal("window control did not reactivate after dismiss")
	}
}

func TestMainForwardOverlayDoesNotClickOrDragCaption(t *testing.T) {
	pc := captionFixture(t)
	W, H = 550, 680
	parent := win
	p := &forwardDialog{}
	sheet = &deskSheet{title: "Chia sẻ", panel: p}
	p.owner = sheet
	l := p.layout()
	x, y := int(l.close.X+l.close.W)-7, int(l.close.Y)+3
	if !computeShellLayout(W, H, infoOpen).CloseBtn.contains(x, y) || !sheetRectContains(l.close, x, y) {
		t.Fatal("fixture did not exercise overlapping buttons")
	}
	hit := func(px, py int) uint32 {
		return uint32(nativeWindowHitTest(parent, &sdlPoint{X: int32(float64(px) * 1.5), Y: int32(float64(py) * 1.5)}, 0))
	}
	if hit(200, 20) != sdlHitTestNormal || classifyWindowHitTest(300, 30) != sdlHitTestNormal {
		t.Error("native drag stole a point inside the share panel")
	}
	if hit(200, 8) != sdlHitTestDraggable {
		t.Error("uncovered title must still drag")
	}
	if resolveUIHover(x, y).zone == hoverTitleBtn {
		t.Error("hover reached the title button behind the dialog")
	}
	withRenderTarget(pc.sub, func() {
		withChildChatContext(pc, func() {
			if hit(200, 20) != sdlHitTestNormal {
				t.Error("child paint lost the main dialog hit region")
			}
		})
	})
	if !clickOpts(x, y, 1, false) || sheet != nil || dragging || win != parent {
		t.Fatal("click on share close reached the main window control")
	}
	if hit(200, 20) != sdlHitTestDraggable || resolveUIHover(x, y).zone != hoverTitleBtn {
		t.Fatal("caption was not restored after closing share")
	}
}

func TestMainForwardOverlayDrawnAboveCaptionSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("hidden SDL required")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	resetUITestState(t)
	forwardFixture(t)
	people = make([]thread, len(groups.rows))
	for i, r := range groups.rows {
		people[i].name = r.Name
	}
	live = false
	initSDL(true)
	defer shutdown()
	oldHover := uiHover
	defer func() { uiHover = oldHover }()
	W, H = 550, 680
	uiHover = uiHoverTarget{zone: hoverTitleBtn, id: 3}
	// Keep a red hover behind the dialog to make the draw order observable.
	x, y := W-42, 23
	pixel := func() uint32 {
		scene()
		q := readRendererRectNRGBA(t, renderer, int(float64(x)*dpiScale), int(float64(y)*dpiScale), 1, 1).NRGBAAt(0, 0)
		return uint32(q.R)<<16 | uint32(q.G)<<8 | uint32(q.B)
	}
	if got := pixel(); got != theme.badgeRed {
		t.Fatalf("caption baseline #%06x, want #%06x", got, theme.badgeRed)
	}
	openForwardMessageSheet(inbox.Message{ID: "9", ThreadID: "100", Text: "Test"}, "100")
	p := requireForwardDialog(t)
	if !sheetRectContains(p.layout().close, x, y) {
		t.Fatal("pixel outside the forward close button")
	}
	if got := pixel(); got != theme.bg {
		t.Fatalf("forward overlay pixel #%06x, want #%06x", got, theme.bg)
	}
	if !clickOpts(x, y, 1, false) || sheet != nil {
		t.Fatal("failed to dismiss the rendered dialog")
	}
}

func TestPhotoCaptionResizeAndDelayedInputSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("hidden SDL required")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	resetMultiWinTestState(t)
	initSDL(true)
	defer shutdown()
	forceMultiWindowForTest, subWindowHiddenForTest = true, true
	oldGallery, oldOverlay := gallery, ptvOverlay
	ptvBoundsMu.Lock()
	oldBounds := ptvBoundsState
	ptvBoundsState = windowBounds{}
	ptvBoundsMu.Unlock()
	defer func() {
		closePhotoSubWindow()
		gallery, ptvOverlay = oldGallery, oldOverlay
		ptvBoundsMu.Lock()
		ptvBoundsState = oldBounds
		ptvBoundsMu.Unlock()
	}()
	parent, width, height := win, W, H
	for round := 0; round < 2; round++ {
		s, ok := ensurePhotoSubWindow(mainWindowID())
		if !ok {
			t.Fatal("cannot open hidden viewer")
		}
		gallery, expandedPhoto, viewer = 0, "", &photoViewer{sample: 0, zoom: 100}
		s.focused = true
		old := api
		defer func() { api = old }()
		oldW, oldH := s.w, s.h
		maxW, maxH := oldW+300, oldH+140
		sizeW, sizeH := oldW, oldH
		api.GetWindowFlags = func(_ uintptr) uint32 { return 0 }
		api.GetWindowSize = func(w uintptr, x, y *int32) {
			if w != s.win {
				old.GetWindowSize(w, x, y)
				return
			}
			*x, *y = int32(sizeW), int32(sizeH)
		}
		s.dpiScale = 1
		api.MaximizeWindow = func(w uintptr) {
			if w != s.win {
				t.Fatal("maximized main")
			}
			sizeW, sizeH = maxW, maxH
		}
		api.RestoreWindow = func(w uintptr) {
			if w != s.win {
				t.Fatal("restored main")
			}
			sizeW, sizeH = oldW, oldH
		}
		click := func(x, y int, count byte) { captionEvent(t, captionMouse(s.windowID, 0x401, x, y, 1, count)) }
		windowEvent := func(kind byte) { e := makeMultiWinEvent(0x200, s.windowID); e[12] = kind; captionEvent(t, e) }
		click(oldW-66, 16, 1)
		if !s.maximized || s.w != maxW || s.h != maxH {
			t.Errorf("cycle %d maximize kept stale view %dx%d, native size %dx%d", round, s.w, s.h, maxW, maxH)
		}
		windowEvent(sdlWindowEventMaximized)
		click(130, 16, 2)
		if s.maximized || s.w != oldW || s.h != oldH {
			t.Errorf("cycle %d restore kept stale view %dx%d, native size %dx%d", round, s.w, s.h, oldW, oldH)
		}
		windowEvent(sdlWindowEventRestored)
		if win != parent || W != width || H != height {
			t.Fatal("viewer overwrote parent geometry")
		}
		windowEvent(sdlWindowEventMinimized)
		click(oldW-24, 10, 1)
		if s.closing || ptvSubWin != s {
			t.Fatalf("cycle %d stale click closed the minimized viewer", round)
		}
		windowEvent(sdlWindowEventRestored)
		windowEvent(sdlWindowEventFocusGained)
		windowEvent(sdlWindowEventFocusLost)
		altF4 := makeMultiWinEvent(0x300, s.windowID)
		altF4[20], altF4[23], altF4[25] = 61, 64, 1
		captionEvent(t, altF4)
		if s.closing {
			t.Fatal("stale Alt+F4 closed a viewer that lost focus")
		}
		windowEvent(sdlWindowEventFocusGained)
		click(oldW-24, -1, 1)
		if s.closing {
			t.Fatal("click outside the top edge closed the viewer")
		}
		api = old
		click(oldW-24, 10, 1)
		if !s.closing || ptvSubWin != nil || photoOpen() || win != parent {
			t.Fatal("close did not release only the viewer")
		}
	}
}
