package desktop

import (
	"encoding/binary"
	"math"
	"testing"

	"zalo-go/internal/inbox"
)

func TestWindowCaptionNoDragMatchesRenderedButtons(t *testing.T) {
	resetUITestState(t)
	for _, width := range []int{680, 1000, 1352, 1920} {
		layout := computeShellLayout(width, 824, true)
		for _, locked := range []bool{false, true} {
			start := layout.LockBtn.X
			if locked {
				start = layout.MinBtn.X
			}
			for _, maximized := range []bool{false, true} {
				hit := func(x, y int) uint32 {
					return classifyWindowHitTestState(x, y, width, 824, false, locked, maximized, false)
				}
				if got := hit(start-1, titleH/2); got != sdlHitTestDraggable {
					t.Fatalf("w=%d locked=%v max=%v: last title point hit %d", width, locked, maximized, got)
				}
				for _, b := range []shellRect{layout.LockBtn, layout.MinBtn, layout.MaxBtn, layout.CloseBtn} {
					if b.X < start {
						continue
					}
					// The outer resize border still owns the rightmost 6 px and the corner.
					for x := b.X; x < min(width-8, b.right()); x++ {
						for y := 0; y < titleH; y++ {
							if got := hit(x, y); got != sdlHitTestNormal {
								t.Fatalf("w=%d locked=%v max=%v: caption (%d,%d) intercepted: %d", width, locked, maximized, x, y, got)
							}
						}
					}
				}
			}
		}
	}
}

// Keep fake window pointers away from every SDL function that consults a native window.
func captionFixture(t *testing.T) *popoutChatWindow {
	t.Helper()
	oldAPI, oldWin, oldRenderer, oldScale := api, win, renderer, dpiScale
	oldMax, oldLogin, oldLock, oldHit, oldDrag, oldGX, oldGY := windowMaximized, windowInLoginMode, screenLock, nativeHitTestActive, dragging, grabX, grabY
	windowBoundsMu.Lock()
	oldBounds, oldPending, oldDue := windowBoundsState, windowBoundsPending, windowBoundsSaveDue
	windowBoundsMu.Unlock()
	t.Cleanup(func() {
		windowBoundsMu.Lock()
		windowBoundsState, windowBoundsPending, windowBoundsSaveDue = oldBounds, oldPending, oldDue
		windowBoundsMu.Unlock()
		api, win, renderer, dpiScale = oldAPI, oldWin, oldRenderer, oldScale
		windowMaximized, windowInLoginMode, screenLock, nativeHitTestActive, dragging, grabX, grabY = oldMax, oldLogin, oldLock, oldHit, oldDrag, oldGX, oldGY
	})
	resetMultiWinTestState(t)
	windowMaximized, windowInLoginMode, screenLock, nativeHitTestActive, dragging = false, false, screenLockState{}, true, false
	api.GetWindowFlags, api.GetWindowSize, api.GetWindowPosition, api.GetDisplayUsableBounds, api.GetRendererOutputSize = nil, nil, nil, nil, nil
	api.GetWindowID, api.GetWindowDisplayIndex, api.SetTextInputRect = nil, nil, nil
	api.MinimizeWindow, api.MaximizeWindow, api.RestoreWindow, api.ShowWindow, api.RaiseWindow = nil, nil, nil, nil, nil
	api.GetGlobalMouseState, api.SetWindowPosition = nil, nil
	win, renderer, mainWinID, dpiScale = 0x1337, 0, 1, 1.5
	windowFocused, windowMinimized, windowHidden = true, false, false
	forceMultiWindowForTest = true
	installMockPopoutFactory(t, 500)
	st := inbox.NewPrivate()
	t.Cleanup(func() { closeAllPopoutChats(); st.Close() })
	st.DescribeFriend("1", "Main chat", "")
	st.DescribeFriend("2", "Popout", "")
	installGroups(st, 2)
	choose(0)
	pc := openPopoutChat("u2")
	if pc == nil {
		t.Fatal("no child window")
	}
	pc.sub.onHitTest = hitTestPopoutChatSubWindow
	pc.sub.dpiScale = 1.25
	return pc
}

func captionEvent(t *testing.T, event [64]byte) {
	t.Helper()
	var mx, my int
	var dirty bool
	if keep, _ := handleLoopEvent(&event, &mx, &my, &dirty); !keep {
		t.Fatal("caption event quit the app")
	}
}

func captionMouse(wid uint32, kind uint32, x, y int, scale float64, clicks byte) [64]byte {
	ev := makeMultiWinEvent(kind, wid)
	ev[16], ev[18] = 1, clicks
	binary.LittleEndian.PutUint32(ev[20:24], uint32(int32(math.Round(float64(x)*scale))))
	binary.LittleEndian.PutUint32(ev[24:28], uint32(int32(math.Round(float64(y)*scale))))
	return ev
}

func TestWindowCaptionCallbackFollowsNativeTargetAtMixedDPI(t *testing.T) {
	pc := captionFixture(t)
	mainPtr, w := win, W
	sub := pc.sub
	for _, scale := range []float64{1, 1.25, 1.5, 2} {
		dpiScale = scale
		check := func(ptr uintptr, x int, s float64, want uint32) {
			t.Helper()
			area := sdlPoint{X: int32(math.Round(float64(x) * s)), Y: int32(math.Round(float64(titleH/2) * s))}
			if got := nativeWindowHitTest(ptr, &area, 0); got != uintptr(want) {
				t.Fatalf("native target %#x x=%d scale=%v hit=%d want=%d", ptr, x, s, got, want)
			}
		}
		check(mainPtr, w-4*pcTitleBtnW, scale, sdlHitTestNormal)
		check(sub.win, sub.w-3*pcTitleBtnW, sub.dpiScale, sdlHitTestNormal)
		check(sub.win, sub.w-3*pcTitleBtnW-1, sub.dpiScale, sdlHitTestDraggable)
		withRenderTarget(sub, func() {
			check(mainPtr, w-4*pcTitleBtnW-1, scale, sdlHitTestDraggable)
			check(mainPtr, w-3*pcTitleBtnW+1, scale, sdlHitTestNormal)
			check(sub.win, sub.w-3*pcTitleBtnW+1, sub.dpiScale, sdlHitTestNormal)
			mainWinID = 0
			api.GetWindowID = func(wp uintptr) uint32 {
				if wp == mainPtr {
					return 1
				}
				return sub.windowID
			}
			if got := mainWindowID(); got != 1 {
				t.Fatalf("cached child ID as main: %d", got)
			}
		})
	}
}

func TestDesktopCaptionClickMinimizeAndRestoreAtDPI(t *testing.T) {
	pc := captionFixture(t)
	l := computeShellLayout(W, H, infoOpen)
	var minimized uintptr
	api.MinimizeWindow = func(w uintptr) { minimized = w }
	focus, draft = "draft", "preserve text"
	for _, locked := range []bool{false, true} {
		if locked {
			screenLock.mode = "unlock"
		}
		minimized = 0
		captionEvent(t, captionMouse(mainWinID, 0x401, l.MinBtn.cx(), l.MinBtn.bottom()-1, dpiScale, 1))
		if minimized != win || pc.sub.minimized || dragging || focus != "draft" || draft != "preserve text" {
			t.Fatalf("locked=%v target=%#x child minimized=%v drag=%v focus=%q draft=%q", locked, minimized, pc.sub.minimized, dragging, focus, draft)
		}
	}
	screenLock.mode = ""
	ev := makeMultiWinEvent(0x200, mainWinID)
	ev[12] = sdlWindowEventMinimized
	captionEvent(t, ev)
	if !windowMinimized || windowFocused {
		t.Fatal("main did not minimize")
	}
	ev[12] = sdlWindowEventRestored
	captionEvent(t, ev)
	if windowMinimized || windowHidden {
		t.Fatal("main did not restore")
	}
	nativeHitTestActive = false
	captionEvent(t, captionMouse(mainWinID, 0x401, navW+100, titleH/2, dpiScale, 1))
	if !dragging {
		t.Fatal("fallback main drag not started")
	}
	ev[12] = sdlWindowEventFocusLost
	captionEvent(t, ev)
	if dragging {
		t.Fatal("main window still dragging after focus loss")
	}
}

func TestPopoutCaptionClickRestoreAndCloseNeverTargetsMain(t *testing.T) {
	pc := captionFixture(t)
	sub := pc.sub
	var minimized, maximized, restored uintptr
	api.MinimizeWindow = func(w uintptr) { minimized = w }
	api.MaximizeWindow = func(w uintptr) { maximized = w }
	api.RestoreWindow = func(w uintptr) { restored = w }
	api.GetWindowSize = func(w uintptr, x, y *int32) {
		if w != sub.win {
			t.Fatal("child queried main window size")
		}
		if sub.maximized {
			*x, *y = 1250, 1000
		} else {
			*x, *y = 750, 800
		}
	}
	click := func(x, y int, n byte) { captionEvent(t, captionMouse(sub.windowID, 0x401, x, y, sub.dpiScale, n)) }
	for _, point := range [][2]int{{-1, 12}, {sub.w, 12}, {sub.w - 1, -1}} {
		click(point[0], point[1], 1)
		if pc.dragging || sub.closing {
			t.Fatalf("invalid point %v affected caption", point)
		}
	}
	click(123, 12, 1)
	if !pc.dragging {
		t.Fatal("child fallback drag not started")
	}
	ev := makeMultiWinEvent(0x200, sub.windowID)
	ev[12] = sdlWindowEventFocusLost
	captionEvent(t, ev)
	if pc.dragging {
		t.Fatal("child still dragging after focus loss")
	}
	click(sub.w-3*pcTitleBtnW, titleH-1, 1)
	if minimized != sub.win || !sub.minimized || sub.focused || windowMinimized {
		t.Fatalf("wrong minimize target=%#x state=%v", minimized, sub.minimized)
	}
	// Use spies for all three OS calls to exercise their real ordering while
	// keeping the test entirely on fake window handles.
	t.Setenv("TEST_GPU", "")
	subWindowHiddenForTest = false
	var order string
	record := func(w uintptr, action string) {
		if w != sub.win {
			t.Fatalf("%s targeted the main window", action)
		}
		order += action
	}
	api.RestoreWindow = func(w uintptr) { restored = w; record(w, "restore ") }
	api.ShowWindow = func(w uintptr) { record(w, "show ") }
	api.RaiseWindow = func(w uintptr) { record(w, "raise ") }
	if got := openPopoutChat("u2"); got != pc || sub.minimized || sub.hidden || len(popoutChats) != 1 {
		t.Fatal("reopen did not restore existing chat")
	}
	if order != "restore show raise " {
		t.Fatalf("restore sequence %q", order)
	}
	restored = 0
	click(sub.w-2*pcTitleBtnW, 12, 1)
	if maximized != sub.win || !sub.maximized || sub.w != 1000 || sub.h != 800 {
		t.Fatalf("child maximize target=%#x size=%dx%d", maximized, sub.w, sub.h)
	}
	click(123, 12, 2)
	if restored != sub.win || sub.maximized || sub.w != 600 || sub.h != 640 {
		t.Fatalf("child restore target=%#x size=%dx%d", restored, sub.w, sub.h)
	}
	click(sub.w-pcTitleBtnW, 12, 1)
	if !sub.closing || findPopoutChatByThreadID("u2") != nil || win != 0x1337 {
		t.Fatal("close must remove only the child window")
	}
}

func TestPopoutCaptionLeftEdgeBelongsToChildComposer(t *testing.T) {
	pc := captionFixture(t)
	sub := pc.sub
	focus, draft = "draft", "unchanged main draft"
	pc.comp.focus = ""
	click := func(x, y int) {
		captionEvent(t, captionMouse(sub.windowID, 0x401, x, y, sub.dpiScale, 1))
		captionEvent(t, captionMouse(sub.windowID, 0x402, x, y, sub.dpiScale, 1))
	}
	// The draft and sticker button occupy pixels where the main sidebar would be.
	click(28, sub.h-24)
	if pc.comp.focus != "draft" || selected != 0 || draft != "unchanged main draft" || navPopover != "" || len(pc.comp.menuItems) > 0 {
		t.Fatalf("click fell into the main sidebar: child focus=%q main selection=%d draft=%q nav=%q", pc.comp.focus, selected, draft, navPopover)
	}
	var button shellRect
	withRenderTarget(sub, func() {
		withChildChatContext(pc, func() {
			for _, btn := range composerToolbarButtons(0, H-composerHeight(), W) {
				if btn.id == "sticker" {
					button = btn.rect
					break
				}
			}
		})
	})
	if button.W == 0 || button.cx() >= navW {
		t.Fatal("sticker button fixture is not in the main rail's footprint")
	}
	oldTrigger, oldAt := lastMediaDockDismissTrigger, lastMediaDockDismissAt
	t.Cleanup(func() { lastMediaDockDismissTrigger, lastMediaDockDismissAt = oldTrigger, oldAt })
	lastMediaDockDismissTrigger = ""
	click(button.cx(), button.cy())
	d := pc.comp.sheet
	if d == nil || d.emojis == nil || d.emojis.mode != popoverTabSticker || d.emojis.threadID != pc.threadID || sheet != nil || navPopover != "" {
		t.Fatalf("sticker panel must open only in the child, child sheet=%v main sheet=%v nav=%q", d != nil, sheet != nil, navPopover)
	}
}

func TestWindowCaptionLockPreservesLogicalSizeAcrossRestore(t *testing.T) {
	captionFixture(t)
	screenLock.mode = "unlock"
	wantW, wantH := W, H
	api.GetWindowSize = func(w uintptr, x, y *int32) {
		if w != win {
			t.Fatal("lock queried child window size")
		}
		*x, *y = int32(float64(wantW)*dpiScale), int32(float64(wantH)*dpiScale)
	}
	ev := makeMultiWinEvent(0x200, mainWinID)
	for _, kind := range []byte{sdlWindowEventSizeChanged, sdlWindowEventMinimized, sdlWindowEventRestored, sdlWindowEventFocusGained} {
		ev[12] = kind
		captionEvent(t, ev)
		if W != wantW || H != wantH {
			t.Fatalf("event %d changed logical size to %dx%d, want %dx%d", kind, W, H, wantW, wantH)
		}
		if kind == sdlWindowEventMinimized && (!windowMinimized || windowFocused) {
			t.Fatal("lock lost minimize state")
		}
	}
	if windowMinimized || windowHidden || !windowFocused || !screenLock.open() {
		t.Fatal("restore did not preserve the locked window")
	}
	var minimized uintptr
	api.MinimizeWindow = func(w uintptr) { minimized = w }
	captionEvent(t, captionMouse(mainWinID, 0x401, wantW-3*pcTitleBtnW+10, titleH/2, dpiScale, 1))
	if minimized != win {
		t.Fatal("locked button not clickable after DPI-scaled restore")
	}
}

func TestPhotoViewerV2BoundsUseOpenerDPIAndKeepCaptionOnScreen(t *testing.T) {
	pc := captionFixture(t)
	ptvBoundsMu.Lock()
	old := ptvBoundsState
	ptvBoundsState = windowBounds{}
	ptvBoundsMu.Unlock()
	t.Cleanup(func() {
		ptvBoundsMu.Lock()
		ptvBoundsState = old
		ptvBoundsMu.Unlock()
	})
	// MediaViewer v2 uses 760×480. The separate legacy photo viewer used 600×400.
	if ptvWinMinW != 760 || ptvWinMinH != 480 {
		t.Fatalf("unexpected MediaViewer v2 minimum %dx%d", ptvWinMinW, ptvWinMinH)
	}
	dpiScale = 1.5
	pc.sub.dpiScale = 1.25
	api.GetWindowDisplayIndex = func(w uintptr) int32 {
		if w != pc.sub.win {
			t.Fatalf("expected opener display, got %#x", w)
		}
		return 2
	}
	for _, tc := range []struct {
		name          string
		usable        rect
		want          rect
		fromMaximized bool
	}{
		{"normal", rect{-2000, 0, 2000, 1250}, rect{-1440, 140, 1280, 720}, false},
		{"minimum", rect{0, 0, 950, 600}, rect{0, 0, 760, 480}, false},
		{"small", rect{-800, 0, 800, 500}, rect{-640, 0, 640, 400}, false},
		{"saved on larger display", rect{-800, 0, 800, 500}, rect{-640, 0, 640, 400}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api.GetDisplayUsableBounds = func(i int32, out *rect) int32 {
				if i != 2 {
					t.Fatalf("expected display 2, got %d", i)
				}
				*out = tc.usable
				return 0
			}
			if tc.fromMaximized {
				savePTVWindowBounds(nil, windowBounds{Valid: true, Maximized: true, W: 1200, H: 800})
			}
			x, y, w, h, maximized := computePTVInitialBounds(pc.sub.windowID)
			got := rect{int32(x), int32(y), int32(w), int32(h)}
			if got != tc.want || maximized != tc.fromMaximized {
				t.Fatalf("photo bounds %+v max=%v, want %+v max=%v", got, maximized, tc.want, tc.fromMaximized)
			}
			sub := &sdlSubWindow{kind: subWinPhoto, w: w, h: h, maximized: maximized}
			for _, x := range []int{w - 110, w - 66, w - 22} {
				if hit := photoSubWindowHitTest(sub, x, viewerHeaderH/2); hit != sdlHitTestNormal {
					t.Fatalf("photo caption x=%d intercepted: %d", x, hit)
				}
			}
		})
	}
}
