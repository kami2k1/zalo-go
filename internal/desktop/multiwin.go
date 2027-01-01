package desktop

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/draw"
	"image/png"
	"math"
	"os"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"

	"github.com/kami2k1/zalo-api/model"
)

// subWindowKind identifies the role of a secondary native OS SDL2 window.
type subWindowKind int

const (
	subWinNone subWindowKind = iota
	subWinPhoto
	subWinCall
	subWinChat
	subWinCrop
)

// Tight per-sub-window texture eviction caps to guarantee < 50 MB total RSS
// even with Main + Call + Photo + 5 Pop-Out Chat windows open simultaneously.
const (
	subEvictSoftEntries = 96
	subEvictHardEntries = 128
	subEvictSoftPixels  = 192 << 10 // ~768 KiB RGBA
	subEvictHardPixels  = 512 << 10 // ~2 MiB RGBA

	sdlWindowPosUndefined = 0x1fff0000
	sdlWindowPosCentered  = 0x2fff0000

	// Real Zalo PC "Zalo Photo" (MediaViewer v2) window constants.
	ptvWinTitle     = "Zalo Photo"
	ptvWinMinW      = 760
	ptvWinMinH      = 480
	ptvWinMaxW      = 1920
	ptvWinMaxH      = 1080
	ptvWinFallbackW = 1000
	ptvWinFallbackH = 850
	ptvBoundsKey    = "ptv-bounds/v1"

	// Real Zalo PC "Zalo Call" (ZCallMainWindowVideo_v2 / ZCallGroupWindow) detached OS window constants.
	callWinDefaultTitle = "Zalo Call"
	callWinVoiceW       = 452
	callWinVoiceH       = 695
	callWinVoiceMinW    = 420
	callWinVoiceMinH    = 400
	callWinDefaultW     = 960
	callWinDefaultH     = 540
	callWinMinW         = 480
	callWinMinH         = 360
	callWinHeaderH      = 0

	// Real Zalo PC "ZCalleeWindow" (Incoming Call) separate always-on-top OS window constants.
	incomingCallWinTitle     = "Zalo Call"
	incomingCallWinW         = 344
	incomingCallVoiceH       = 232
	incomingCallVideoH       = 291
	incomingCallMargin       = 10
	sdlWindowFlagAlwaysOnTop = 0x00008000
)

// sdlSubWindow represents an independent native OS window (SDL_Window +
// SDL_Renderer + isolated texture cache + per-monitor DPI scale) running on
// the single locked SDL main thread.
type sdlSubWindow struct {
	win         uintptr
	renderer    uintptr
	windowID    uint32
	kind        subWindowKind
	threadID    model.ID
	w, h        int
	minW, minH  int
	dpiScale    float64
	textures    map[key]*tex
	pages       []atlasPage
	frame       int
	wheel       wheelMotion
	clipStack   []rect
	textBGStack []uint32
	bgRegions   []bgRegion
	bgRegionsFr int

	dirty           bool
	focused         bool
	minimized       bool
	maximized       bool
	hidden          bool
	hiddenByLock    bool
	title           string
	openerWinID     uint32
	nativeHitTest   bool
	mouseX, mouseY  int
	pointerInWindow bool
	hoverTitleBtn   int
	closing         bool
	syncedMediaGen  uint64
	syncedMainLen   int

	onDraw    func(sub *sdlSubWindow)
	onEvent   func(sub *sdlSubWindow, ev [64]byte) bool
	onClose   func(sub *sdlSubWindow)
	onHitTest func(sub *sdlSubWindow, lx, ly int) uint32
}

type ptvOverlayState struct {
	sheet          *deskSheet
	menuItems      []menuEntry
	menuMeta       []menuItemStyle
	menuX, menuY   int
	activeItem     int
	menuStart      int
	menuBoxW       int
	menuFixedH     int
	menuFixedForH  int
	menuOpenSubIdx int
	menuSubStack   []*menuLevel
	menuKindTag    string
	chooser        *listChooser
	modalTitle     string
	modalText      string
	modalAction    func()
	modalOffset    int
}

// Multi-window registry, context-swap globals, and cross-wave hooks for popout_chat.go.
var (
	forceMultiWindowForTest bool
	testSingleWindowMode    bool
	subWindowHiddenForTest  bool

	// Hooks registered by popout_chat.go for subWinChat windows.
	onPopoutChatEvent     func(sub *sdlSubWindow, ev [64]byte) bool
	onPopoutChatDraw      func(sub *sdlSubWindow)
	onPopoutChatClose     func(sub *sdlSubWindow)
	onPopoutChatHitTest   func(sub *sdlSubWindow, lx, ly int) uint32
	onPopoutChatAnimating func(sub *sdlSubWindow) bool

	subWindowsByID  = map[uint32]*sdlSubWindow{}
	subWindowsByPtr = map[uintptr]*sdlSubWindow{}
	subWindowOrder  []*sdlSubWindow

	// Active render-target tracking (non-nil ONLY while inside withRenderTarget).
	activePaintSub  *sdlSubWindow
	mainTexturesRef map[key]*tex
	mainRendererRef uintptr
	mainWinRef      uintptr
	// SDL can re-enter the main hit-test callback while a child owns W/H and dpiScale.
	mainHitWidth, mainHitHeight int
	mainHitDPI                  float64
	mainHitForward              rect

	// Singleton secondary OS windows for Photo Viewer ("Zalo Photo"), Call ("Zalo Call"),
	// and Incoming Call ("ZCalleeWindow").
	ptvSubWin          *sdlSubWindow
	callSubWin         *sdlSubWindow
	incomingCallSubWin *sdlSubWindow

	// Isolated per-sub-window overlay states so dialogs/menus opened inside
	// "Zalo Photo" or "Zalo Call" render ONLY inside that window.
	callSubSheet       *deskSheet
	callSubSheetActive bool
	ptvOverlay         ptvOverlayState
	ptvSubSheetActive  bool

	// Cached PTV window bounds (persisted to ptv-bounds/v1).
	ptvBoundsMu    sync.Mutex
	ptvBoundsState windowBounds

	// Cached decoded app icon for secondary OS windows.
	subAppIconOnce  sync.Once
	subAppIconNRGBA *image.NRGBA
)

func loadSubAppIconNRGBA() *image.NRGBA {
	subAppIconOnce.Do(func() {
		raw, err := files.ReadFile("assets/app.png")
		if err != nil {
			return
		}
		src, err := png.Decode(bytes.NewReader(raw))
		if err != nil {
			return
		}
		im := image.NewNRGBA(src.Bounds())
		draw.Draw(im, im.Bounds(), src, image.Point{}, draw.Src)
		subAppIconNRGBA = im
	})
	return subAppIconNRGBA
}

func setWindowIconFor(targetWin uintptr) {
	if targetWin == 0 || api.CreateRGBSurfaceWithFormatFrom == nil || api.SetWindowIcon == nil {
		return
	}
	im := loadSubAppIconNRGBA()
	if im == nil || len(im.Pix) == 0 {
		return
	}
	var pin runtime.Pinner
	pin.Pin(&im.Pix[0])
	defer pin.Unpin()
	surface := api.CreateRGBSurfaceWithFormatFrom(&im.Pix[0], int32(im.Bounds().Dx()), int32(im.Bounds().Dy()), 32, int32(im.Stride), rgba32)
	if surface != 0 {
		api.SetWindowIcon(targetWin, surface)
		if api.FreeSurface != nil {
			api.FreeSurface(surface)
		}
	}
}

func shouldHideSubWindowOSInTests() bool {
	if subWindowHiddenForTest {
		return true
	}
	if testing.Testing() && (windowHidden || os.Getenv("TEST_GPU") == "1") {
		return true
	}
	return false
}

// multiWindowEnabled returns true in live interactive GUI runs when SDL is
// active and single-window mode is not forced. In existing headless unit tests
// and TEST_GPU=1 single-window tests it returns false unless
// forceMultiWindowForTest (or ZALO_MULTIWIN_TEST=1) is explicitly enabled.
func multiWindowEnabled() bool {
	if testSingleWindowMode {
		return false
	}
	if forceMultiWindowForTest {
		return true
	}
	if !sdlWindowLive || win == 0 || renderer == 0 {
		return false
	}
	if api.CreateWindow == nil || api.CreateRenderer == nil || api.GetWindowID == nil {
		return false
	}
	if testing.Testing() || os.Getenv("TEST_GPU") == "1" {
		return os.Getenv("ZALO_MULTIWIN_TEST") == "1"
	}
	if windowHidden && !desktopOS.isHiddenToTray() {
		return false
	}
	if os.Getenv("ZALO_SINGLE_WINDOW") == "1" {
		return false
	}
	return true
}

func registerSubWindow(sub *sdlSubWindow) {
	if sub == nil {
		return
	}
	if sub.textures == nil {
		sub.textures = make(map[key]*tex, 64)
	}
	if sub.dpiScale < 1.0 {
		sub.dpiScale = currentDPIScale()
	}
	if sub.windowID != 0 {
		subWindowsByID[sub.windowID] = sub
	}
	if sub.win != 0 {
		subWindowsByPtr[sub.win] = sub
	}
	for _, existing := range subWindowOrder {
		if existing == sub {
			return
		}
	}
	subWindowOrder = append(subWindowOrder, sub)
}

func unregisterSubWindow(sub *sdlSubWindow) {
	if sub == nil {
		return
	}
	if sub.windowID != 0 && subWindowsByID[sub.windowID] == sub {
		delete(subWindowsByID, sub.windowID)
	}
	if sub.win != 0 && subWindowsByPtr[sub.win] == sub {
		delete(subWindowsByPtr, sub.win)
	}
	for i, existing := range subWindowOrder {
		if existing == sub {
			copy(subWindowOrder[i:], subWindowOrder[i+1:])
			subWindowOrder[len(subWindowOrder)-1] = nil
			subWindowOrder = subWindowOrder[:len(subWindowOrder)-1]
			break
		}
	}
}

func subWindowByID(id uint32) *sdlSubWindow {
	if id == 0 {
		return nil
	}
	return subWindowsByID[id]
}

func activeSubWindows() []*sdlSubWindow {
	if len(subWindowOrder) == 0 {
		return nil
	}
	out := make([]*sdlSubWindow, len(subWindowOrder))
	copy(out, subWindowOrder)
	return out
}

func markSubWindowsDirty(kinds ...subWindowKind) {
	if len(subWindowOrder) == 0 {
		return
	}
	for _, sub := range subWindowOrder {
		if sub == nil || sub.closing {
			continue
		}
		if len(kinds) == 0 {
			sub.dirty = true
			continue
		}
		for _, k := range kinds {
			if sub.kind == k {
				sub.dirty = true
				break
			}
		}
	}
}

func markSubWindowsDirtyForMedia(texType int) {
	if len(subWindowOrder) == 0 {
		return
	}
	for _, sub := range subWindowOrder {
		if sub == nil || sub.closing {
			continue
		}
		if subAcceptsMediaTexType(sub.kind, texType) {
			sub.dirty = true
		}
	}
}

func subWindowCoordScale(sub *sdlSubWindow) float64 {
	if sub == nil {
		return windowCoordScale()
	}
	s := normalizeDPIScale(sub.dpiScale)
	if s <= 1.0 {
		return 1.0
	}
	if sub.win != 0 && sub.renderer != 0 && api.GetWindowSize != nil && api.GetRendererOutputSize != nil {
		var ww, wh, rw, rh int32
		api.GetWindowSize(sub.win, &ww, &wh)
		if api.GetRendererOutputSize(sub.renderer, &rw, &rh) == 0 && ww > 0 && rw > 0 {
			if float64(rw)/float64(ww) >= 1.2 {
				return 1.0
			}
		}
	}
	return s
}

func subWindowToLogicalPx(sub *sdlSubWindow, v int) int {
	s := subWindowCoordScale(sub)
	if s <= 1.0 {
		return v
	}
	return int(math.Round(float64(v) / s))
}

func logicalToSubWindowPx(sub *sdlSubWindow, v int) int {
	s := subWindowCoordScale(sub)
	if s <= 1.0 {
		return v
	}
	return int(math.Round(float64(v) * s))
}

func activeOpenerWindowID() uint32 {
	if activePaintSub != nil && activePaintSub.windowID != 0 {
		return activePaintSub.windowID
	}
	for _, sub := range subWindowOrder {
		if sub != nil && !sub.closing && sub.kind == subWinChat && sub.focused && sub.windowID != 0 {
			return sub.windowID
		}
	}
	return mainWindowID()
}

func mainWindowPtr() uintptr {
	if activePaintSub != nil && mainWinRef != 0 {
		return mainWinRef
	}
	return win
}

func windowPtrByID(id uint32) uintptr {
	if id == 0 {
		return 0
	}
	if sub := subWindowByID(id); sub != nil && !sub.closing && sub.win != 0 {
		return sub.win
	}
	if id == mainWindowID() {
		return mainWindowPtr()
	}
	return 0
}

func raiseWindowByID(id uint32) {
	if id == 0 {
		return
	}
	if sub := subWindowByID(id); sub != nil && !sub.closing && sub.win != 0 {
		sub.raise()
		return
	}
	if mw := mainWindowPtr(); id == mainWindowID() && mw != 0 {
		if !shouldHideSubWindowOSInTests() {
			if windowMinimized && api.RestoreWindow != nil {
				api.RestoreWindow(mw)
			}
			if api.ShowWindow != nil {
				api.ShowWindow(mw)
			}
			if api.RaiseWindow != nil {
				api.RaiseWindow(mw)
			}
		}
	}
}

// --- sdlSubWindow methods ---

func (sub *sdlSubWindow) close() {
	if sub == nil || sub.closing {
		return
	}
	if sub.onClose != nil {
		sub.onClose(sub)
		return
	}
	switch sub.kind {
	case subWinPhoto:
		closePhoto()
	case subWinCall:
		if activeCall != nil {
			activeCall.hangup()
		} else {
			closeCallSubWindow()
		}
	case subWinChat:
		if onPopoutChatClose != nil {
			onPopoutChatClose(sub)
			return
		}
		destroySubWindow(sub)
	default:
		destroySubWindow(sub)
	}
}

func (sub *sdlSubWindow) show() {
	if sub == nil || sub.closing {
		return
	}
	sub.hidden = false
	sub.dirty = true
	if sub.win != 0 && !shouldHideSubWindowOSInTests() && api.ShowWindow != nil {
		api.ShowWindow(sub.win)
	}
}

func (sub *sdlSubWindow) hide() {
	if sub == nil || sub.closing {
		return
	}
	sub.hidden = true
	sub.focused = false
	if sub.win != 0 && api.HideWindow != nil {
		api.HideWindow(sub.win)
	}
}

func (sub *sdlSubWindow) raise() {
	if sub == nil || sub.closing {
		return
	}
	sub.hidden = false
	if sub.win != 0 && !shouldHideSubWindowOSInTests() {
		// A taskbar minimize can reach SDL before its queued window event
		// reaches the Go loop. Show/Raise alone won't restore an iconic window.
		minimized := sub.minimized
		if !minimized && api.GetWindowFlags != nil {
			minimized = api.GetWindowFlags(sub.win)&sdlWindowFlagMinimized != 0
		}
		if minimized && api.RestoreWindow != nil {
			api.RestoreWindow(sub.win)
			sub.minimized = false
		}
		if api.ShowWindow != nil {
			api.ShowWindow(sub.win)
		}
		if api.RaiseWindow != nil {
			api.RaiseWindow(sub.win)
		}
	} else {
		sub.minimized = false
	}
	sub.dirty = true
}

func (sub *sdlSubWindow) minimize() {
	if sub == nil || sub.closing {
		return
	}
	sub.minimized = true
	sub.focused = false
	if sub.win != 0 && api.MinimizeWindow != nil {
		api.MinimizeWindow(sub.win)
	}
}

func (sub *sdlSubWindow) maximize() {
	if sub == nil || sub.closing {
		return
	}
	sub.maximized = true
	sub.minimized = false
	sub.hidden = false
	if sub.win != 0 && api.MaximizeWindow != nil {
		api.MaximizeWindow(sub.win)
		sub.syncSize()
	}
	sub.dirty = true
}

func (sub *sdlSubWindow) restore() {
	if sub == nil || sub.closing {
		return
	}
	sub.maximized = false
	sub.minimized = false
	sub.hidden = false
	if sub.win != 0 && api.RestoreWindow != nil {
		api.RestoreWindow(sub.win)
		sub.syncSize()
	}
	sub.dirty = true
}

func (sub *sdlSubWindow) toggleMaximize() {
	if sub == nil || sub.closing {
		return
	}
	isMax := sub.maximized
	if sub.win != 0 && api.GetWindowFlags != nil {
		if api.GetWindowFlags(sub.win)&sdlWindowFlagMaximized != 0 {
			isMax = true
		}
	}
	if isMax {
		sub.restore()
	} else {
		sub.maximize()
	}
}

func (sub *sdlSubWindow) setTitle(title string) {
	if sub == nil {
		return
	}
	sub.title = title
	if sub.win != 0 && api.SetWindowTitle != nil && !sub.hiddenByLock {
		api.SetWindowTitle(sub.win, title)
	}
}

func (sub *sdlSubWindow) applyLogicalSize(w, h int) bool {
	changed := sub.w != w || sub.h != h
	sub.w, sub.h = w, h
	// Caption clicks can synchronously resize the native window while its
	// renderer is bound. Do not write the previous size back on return.
	if activePaintSub == sub {
		W, H = w, h
	}
	return changed
}

func (sub *sdlSubWindow) syncSize() bool {
	if sub == nil || sub.win == 0 || api.GetWindowSize == nil {
		return false
	}
	if sub.kind == subWinCall && sub.renderer != 0 && api.GetRendererOutputSize != nil {
		var rw, rh int32
		if api.GetRendererOutputSize(sub.renderer, &rw, &rh) == 0 && rw > 0 && rh > 0 {
			s := normalizeDPIScale(sub.dpiScale)
			lw := int(math.Ceil(float64(rw) / s))
			lh := int(math.Ceil(float64(rh) / s))
			if lw > 0 && lh > 0 {
				return sub.applyLogicalSize(lw, lh)
			}
		}
	}
	var pw, ph int32
	api.GetWindowSize(sub.win, &pw, &ph)
	if pw <= 0 || ph <= 0 {
		return false
	}
	lw, lh := subWindowToLogicalPx(sub, int(pw)), subWindowToLogicalPx(sub, int(ph))
	if lw <= 0 || lh <= 0 {
		return false
	}
	return sub.applyLogicalSize(lw, lh)
}

func (sub *sdlSubWindow) syncDPI() bool {
	if sub == nil || sub.closing || sub.win == 0 || sub.renderer == 0 {
		return false
	}
	disp := 0
	if api.GetWindowDisplayIndex != nil {
		if idx := api.GetWindowDisplayIndex(sub.win); idx >= 0 {
			disp = int(idx)
		}
	}
	next := detectDisplayDPI(disp)
	prev := normalizeDPIScale(sub.dpiScale)
	if math.Abs(next-prev) < 0.001 {
		return false
	}
	sub.dpiScale = next
	withRenderTarget(sub, func() {
		dpiScale = next
		clearScaledTextures()
		applyRendererScale()
	})
	if sub.minW > 0 && sub.minH > 0 && api.SetWindowMinimumSize != nil {
		api.SetWindowMinimumSize(sub.win, int32(logicalToSubWindowPx(sub, sub.minW)), int32(logicalToSubWindowPx(sub, sub.minH)))
	}
	if !sub.maximized && !sub.minimized && !sub.hidden && api.SetWindowSize != nil && sub.w > 0 && sub.h > 0 {
		api.SetWindowSize(sub.win, int32(logicalToSubWindowPx(sub, sub.w)), int32(logicalToSubWindowPx(sub, sub.h)))
	}
	sub.syncSize()
	sub.dirty = true
	return true
}

func (sub *sdlSubWindow) draw(fn func()) {
	if sub == nil || sub.closing || fn == nil {
		return
	}
	if sub.kind == subWinCall {
		sub.syncSize()
	}
	withRenderTarget(sub, func() {
		frame++
		evict()
		fn()
	})
}

func (sub *sdlSubWindow) present() {
	if sub == nil || sub.closing || sub.renderer == 0 || api.RenderPresent == nil {
		return
	}
	assertSDLMainThread()
	api.RenderPresent(sub.renderer)
}

// --- Zero-Alloc Re-Entrant Render Target Context Swap ---

type paintSnapshot struct {
	win, renderer  uintptr
	w, h           int
	dpiScale       float64
	textures       map[key]*tex
	pages          []atlasPage
	frame          int
	clipStack      []rect
	activeClip     rect
	hasActiveClip  bool
	currentTextBG  uint32
	textBGStack    []uint32
	bgRegions      []bgRegion
	bgRegionsFrame int
	prevSub        *sdlSubWindow
	prevMainTex    map[key]*tex
	prevMainRend   uintptr
	prevMainWin    uintptr
}

// withRenderTarget executes fn on the SDL main thread with all paint.go/sdl.go
// globals temporarily bound to sub's SDL_Window, SDL_Renderer, logical (w, h),
// per-monitor dpiScale, clip stack, and isolated texture map. Safe across
// panics and nested/re-entrant calls.
func withRenderTarget(sub *sdlSubWindow, fn func()) {
	if sub == nil || fn == nil {
		return
	}
	assertSDLMainThread()
	if activePaintSub == sub {
		if sub.textures == nil {
			sub.textures = make(map[key]*tex, 64)
			textures = sub.textures
		}
		if !sub.closing {
			syncSubSharedMediaTextures(sub)
		}
		fn()
		return
	}

	snap := paintSnapshot{
		win:            win,
		renderer:       renderer,
		w:              W,
		h:              H,
		dpiScale:       dpiScale,
		textures:       textures,
		pages:          pages,
		frame:          frame,
		clipStack:      clipStack,
		activeClip:     activeClip,
		hasActiveClip:  hasActiveClip,
		currentTextBG:  currentTextBG,
		textBGStack:    textBGStack,
		bgRegions:      bgRegions,
		bgRegionsFrame: bgRegionsFrame,
		prevSub:        activePaintSub,
		prevMainTex:    mainTexturesRef,
		prevMainRend:   mainRendererRef,
		prevMainWin:    mainWinRef,
	}

	if activePaintSub == nil {
		mainTexturesRef = textures
		mainRendererRef = renderer
		mainWinRef = win
		mainHitWidth, mainHitHeight, mainHitDPI = W, H, dpiScale
		mainHitForward = forwardCaptionOverlap(sheet, W, H)
	} else {
		// Flush outer sub-window live state before nesting into a different sub-window.
		outer := activePaintSub
		outer.w = W
		outer.h = H
		outer.dpiScale = dpiScale
		outer.textures = textures
		outer.pages = pages
		outer.frame = frame
		outer.bgRegions = bgRegions
		outer.bgRegionsFr = bgRegionsFrame
	}

	if sub.textures == nil {
		sub.textures = make(map[key]*tex, 64)
	}
	if sub.dpiScale < 1.0 {
		sub.dpiScale = currentDPIScale()
	}

	win = sub.win
	renderer = sub.renderer
	W = sub.w
	H = sub.h
	dpiScale = sub.dpiScale
	textures = sub.textures
	pages = sub.pages
	frame = sub.frame
	clipStack = sub.clipStack[:0]
	activeClip = rect{}
	hasActiveClip = false
	currentTextBG = 0
	textBGStack = sub.textBGStack[:0]
	bgRegions = sub.bgRegions[:0]
	bgRegionsFrame = sub.bgRegionsFr
	activePaintSub = sub

	defer func() {
		if !sub.closing {
			sub.w = W
			sub.h = H
			sub.dpiScale = dpiScale
			sub.textures = textures
			sub.pages = pages
			sub.frame = frame
			sub.clipStack = clipStack[:0]
			sub.textBGStack = textBGStack[:0]
			sub.bgRegions = bgRegions
			sub.bgRegionsFr = bgRegionsFrame
		}

		win = snap.win
		renderer = snap.renderer
		W = snap.w
		H = snap.h
		dpiScale = snap.dpiScale
		textures = snap.textures
		pages = snap.pages
		frame = snap.frame
		clipStack = snap.clipStack
		activeClip = snap.activeClip
		hasActiveClip = snap.hasActiveClip
		currentTextBG = snap.currentTextBG
		textBGStack = snap.textBGStack
		bgRegions = snap.bgRegions
		bgRegionsFrame = snap.bgRegionsFrame
		activePaintSub = snap.prevSub
		mainTexturesRef = snap.prevMainTex
		mainRendererRef = snap.prevMainRend
		mainWinRef = snap.prevMainWin
	}()

	if !sub.closing {
		syncSubSharedMediaTextures(sub)
	}
	fn()
}

// --- Creation & Leak-Free Teardown ---

func createSubWindow(kind subWindowKind, title string, x, y, w, h, minW, minH int, frameless, resizable bool, openerWinID uint32) (*sdlSubWindow, error) {
	assertSDLMainThread()
	if api.CreateWindow == nil || api.CreateRenderer == nil {
		return nil, errors.New("SDL multi-window unavailable")
	}
	if minW > 0 && w < minW {
		w = minW
	}
	if minH > 0 && h < minH {
		h = minH
	}
	if w < 100 {
		w = 480
	}
	if h < 100 {
		h = 360
	}

	// Pick initial DPI scale from opener window's monitor (falls back to main).
	initScale := currentDPIScale()
	if openerSub := subWindowByID(openerWinID); openerSub != nil && openerSub.dpiScale >= 1.0 {
		initScale = openerSub.dpiScale
	}
	coordScale := windowCoordScale()
	if openerSub := subWindowByID(openerWinID); openerSub != nil {
		coordScale = subWindowCoordScale(openerSub)
	}
	if kind == subWinCrop {
		coordScale = 1
		initScale = 1
	}
	toWinPx := func(v int) int32 {
		if coordScale <= 1.0 {
			return int32(v)
		}
		return int32(math.Round(float64(v) * coordScale))
	}

	var px, py int32
	if x == sdlWindowPosCentered || x == sdlWindowPosUndefined || (x == -1 && y == -1) {
		px = sdlWindowPosCentered
	} else {
		px = toWinPx(x)
	}
	if y == sdlWindowPosCentered || y == sdlWindowPosUndefined || (x == -1 && y == -1) {
		py = sdlWindowPosCentered
	} else {
		py = toWinPx(y)
	}
	pw := max(1, int(toWinPx(w)))
	ph := max(1, int(toWinPx(h)))

	flags := uint32(sdlWindowFlagAllowHiDPI)
	if frameless {
		flags |= sdlWindowFlagBorderless
	}
	if resizable {
		flags |= sdlWindowFlagResizable
	}
	if kind == subWinCrop {
		flags |= sdlWindowFlagAlwaysOnTop
	}
	if shouldHideSubWindowOSInTests() || kind == subWinCrop {
		flags |= sdlWindowFlagHidden
	}

	subWin := api.CreateWindow(title, px, py, int32(pw), int32(ph), flags)
	if subWin == 0 {
		errMsg := "SDL_CreateWindow failed"
		if api.GetError != nil {
			if s := api.GetError(); s != "" {
				errMsg = s
			}
		}
		return nil, errors.New(errMsg)
	}

	setWindowIconFor(subWin)
	if minW > 0 && minH > 0 && api.SetWindowMinimumSize != nil {
		api.SetWindowMinimumSize(subWin, toWinPx(minW), toWinPx(minH))
	}

	rendFlags := uint32(1) // SDL_RENDERER_SOFTWARE
	if accelerated {
		rendFlags = 2 // SDL_RENDERER_ACCELERATED
	}
	subRend := api.CreateRenderer(subWin, -1, rendFlags)
	if subRend == 0 && rendFlags != 1 {
		// Graceful software fallback if GPU context limit is hit.
		subRend = api.CreateRenderer(subWin, -1, 1)
	}
	if subRend == 0 {
		errMsg := "SDL_CreateRenderer failed"
		if api.GetError != nil {
			if s := api.GetError(); s != "" {
				errMsg = s
			}
		}
		if api.DestroyWindow != nil {
			api.DestroyWindow(subWin)
		}
		return nil, errors.New(errMsg)
	}
	if api.SetRenderDrawBlendMode != nil {
		_ = api.SetRenderDrawBlendMode(subRend, 1)
	}

	var wid uint32
	if api.GetWindowID != nil {
		wid = api.GetWindowID(subWin)
	}

	subScale := initScale
	if kind != subWinCrop && api.GetWindowDisplayIndex != nil {
		if disp := api.GetWindowDisplayIndex(subWin); disp >= 0 {
			if detected := detectDisplayDPI(int(disp)); detected >= 1.0 {
				subScale = detected
			}
		}
	}
	if subScale != 1.0 && api.RenderSetScale != nil {
		s := float32(subScale)
		_ = api.RenderSetScale(subRend, s, s)
	}

	// Dark initial frame clear prevents any white flash on creation.
	if (kind == subWinPhoto || kind == subWinCall) && api.SetRenderDrawColor != nil && api.RenderClear != nil {
		if kind == subWinCall {
			_ = api.SetRenderDrawColor(subRend, 0x1a, 0x1a, 0x1a, 255)
		} else {
			_ = api.SetRenderDrawColor(subRend, 0x1f, 0x1f, 0x1f, 255)
		}
		_ = api.RenderClear(subRend)
		if api.RenderPresent != nil {
			api.RenderPresent(subRend)
		}
	}

	sub := &sdlSubWindow{
		win:         subWin,
		renderer:    subRend,
		windowID:    wid,
		kind:        kind,
		w:           w,
		h:           h,
		minW:        minW,
		minH:        minH,
		dpiScale:    subScale,
		textures:    make(map[key]*tex, 64),
		bgRegionsFr: -1,
		dirty:       true,
		focused:     !shouldHideSubWindowOSInTests(),
		title:       title,
		openerWinID: openerWinID,
		mouseX:      -1,
		mouseY:      -1,
	}
	if kind == subWinChat {
		sub.onHitTest = func(s *sdlSubWindow, lx, ly int) uint32 {
			if onPopoutChatHitTest != nil {
				return onPopoutChatHitTest(s, lx, ly)
			}
			return classifySubWindowHitTest(lx, ly, s.w, s.h, titleH, 3*popoutTitleBtnW, s.maximized)
		}
	}
	registerSubWindow(sub)
	if kind == subWinCrop {
		return sub, nil
	}
	if frameless {
		sub.nativeHitTest = installWindowHitTestFor(subWin)
	}
	sub.syncSize()
	return sub, nil
}

func releaseVideoSurfacesForRenderer(targetRend uintptr) {
	if targetRend == 0 {
		return
	}
	if activeCall != nil && activeCall.bridge != nil {
		b := activeCall.bridge
		for _, surf := range []*videoSurface{b.surface, b.selfSurface, b.screenSurface} {
			if surf != nil && surf.texture != 0 && surf.texRenderer == targetRend {
				surf.destroyTextureOnly()
			}
		}
	}
	if viewer != nil && viewer.videoPlayer != nil && viewer.videoPlayer.video != nil {
		if viewer.videoPlayer.video.texture != 0 && viewer.videoPlayer.video.texRenderer == targetRend {
			viewer.videoPlayer.video.destroyTextureOnly()
		}
	}
}

func destroySubWindow(sub *sdlSubWindow) {
	if sub == nil || sub.closing {
		return
	}
	assertSDLMainThread()
	if previews != nil {
		delete(previews.previewViews, sub)
	}
	sub.closing = true
	unregisterSubWindow(sub)
	if ptvSubWin == sub {
		ptvSubWin = nil
	}
	if callSubWin == sub {
		callSubWin = nil
	}
	if incomingCallSubWin == sub {
		incomingCallSubWin = nil
	}

	oldWin := sub.win
	oldRend := sub.renderer

	if oldRend != 0 {
		// Release any renderer-affine video/PTV textures before destroying renderer.
		releaseVideoSurfacesForRenderer(oldRend)
		if viewer != nil && viewer.texRenderer == oldRend {
			if viewer.full != nil {
				destroyTexture(viewer.full.id)
				viewer.full = nil
			}
			for _, t := range viewer.railThumbs {
				if t != nil {
					destroyTexture(t.id)
				}
			}
			clear(viewer.railThumbs)
			viewer.texRenderer = 0
		}
		for k, tx := range sub.textures {
			if tx != nil && !tx.packed && tx.id != 0 {
				destroyTexture(tx.id)
			}
			delete(sub.textures, k)
		}
		for _, p := range sub.pages {
			if p.id != 0 {
				destroyTexture(p.id)
			}
		}
		sub.pages = nil
		if api.DestroyRenderer != nil {
			api.DestroyRenderer(oldRend)
		}
		sub.renderer = 0
	} else {
		clear(sub.textures)
		sub.pages = nil
	}

	if oldWin != 0 {
		if lastTextInputWin == oldWin {
			lastTextInputWin = 0
			hasTextInputRect = false
		}
		if api.DestroyWindow != nil {
			api.DestroyWindow(oldWin)
		}
		sub.win = 0
	}
	sub.windowID = 0
	sub.dirty = false
	sub.focused = false
	sub.hidden = true
}

func destroyAllSubWindows() {
	if crop != nil && crop.overlay != nil {
		closeCrop()
	}
	if len(subWindowOrder) == 0 && ptvSubWin == nil && callSubWin == nil && incomingCallSubWin == nil {
		return
	}
	// 1. Cleanly close Photo Viewer first so viewer.full / railThumbs / videoPlayer
	//    destroy cleanly on ptvSubWin.renderer before SDL_DestroyRenderer.
	if ptvSubWin != nil {
		closePhoto()
		if ptvSubWin != nil {
			destroySubWindow(ptvSubWin)
		}
	}
	// 2. Cleanly close Call and Incoming Call sub-windows (releasing any call video surfaces on their renderers).
	if incomingCallSubWin != nil {
		closeIncomingCallSubWindow()
	}
	if callSubWin != nil {
		closeCallSubWindow()
	}
	// 3. Flush and destroy all remaining sub-windows (Pop-Out Chats, etc.).
	list := activeSubWindows()
	for _, sub := range list {
		if sub == nil || sub.closing {
			continue
		}
		if sub.kind == subWinChat {
			if sub.onClose != nil {
				sub.onClose(sub)
			} else if onPopoutChatClose != nil {
				onPopoutChatClose(sub)
			} else if onPopoutChatEvent != nil {
				var closeEv [64]byte
				binary.LittleEndian.PutUint32(closeEv[:4], 0x200)
				binary.LittleEndian.PutUint32(closeEv[8:12], sub.windowID)
				closeEv[12] = sdlWindowEventClose
				onPopoutChatEvent(sub, closeEv)
			}
		}
		if !sub.closing {
			destroySubWindow(sub)
		}
	}
	clear(subWindowsByID)
	clear(subWindowsByPtr)
	subWindowOrder = nil
	ptvSubWin = nil
	callSubWin = nil
	incomingCallSubWin = nil
	callSubSheet = nil
	ptvOverlay = ptvOverlayState{}
}

// --- Event Window-ID Extraction & Sub-Window Hit-Test ---

// sdlEventWindowID extracts the target SDL windowID from any window-scoped
// SDL_Event buffer using exact 64-bit C struct offsets (ev[8:12] for
// Window/Key/Text/Mouse/Wheel; ev[16:20] on 64-bit for SDL_DropEvent).
func sdlEventWindowID(ev *[64]byte) (uint32, bool) {
	if ev == nil {
		return 0, false
	}
	evType := binary.LittleEndian.Uint32(ev[:4])
	switch evType {
	case 0x200, 0x300, 0x301, 0x302, 0x303, 0x400, 0x401, 0x402, 0x403:
		return binary.LittleEndian.Uint32(ev[8:12]), true
	case 0x1000, 0x1001, 0x1002, 0x1003:
		off := 8 + int(unsafe.Sizeof(uintptr(0)))
		return binary.LittleEndian.Uint32(ev[off : off+4]), true
	default:
		return 0, false
	}
}

// classifySubWindowHitTest returns the SDL_HitTestResult for logical (x, y)
// inside a frameless secondary OS window of logical size (w, h).
func classifySubWindowHitTest(x, y, w, h, titleBarH, buttonsW int, maximized bool) uint32 {
	if w <= 0 || h <= 0 || x < 0 || y < 0 || x >= w || y >= h {
		return sdlHitTestNormal
	}
	const (
		topResizeH   = 4
		edgeResizePx = 6
		cornerPx     = 8
	)
	btnLeft := max(0, w-buttonsW)
	if !maximized {
		inTopLeft := x < cornerPx && y < cornerPx
		inTopRight := x >= w-cornerPx && y < cornerPx
		inBottomLeft := x < cornerPx && y >= h-cornerPx
		inBottomRight := x >= w-cornerPx && y >= h-cornerPx
		switch {
		case inTopLeft:
			return sdlHitTestResizeTopLeft
		case inTopRight:
			return sdlHitTestResizeTopRight
		case inBottomLeft:
			return sdlHitTestResizeBottomLeft
		case inBottomRight:
			return sdlHitTestResizeBottomRight
		case y < topResizeH && x < btnLeft:
			return sdlHitTestResizeTop
		case x < edgeResizePx:
			return sdlHitTestResizeLeft
		case x >= w-edgeResizePx:
			return sdlHitTestResizeRight
		case y >= h-edgeResizePx:
			return sdlHitTestResizeBottom
		}
	}
	dragTop := topResizeH
	if maximized {
		dragTop = 0
	}
	if y >= dragTop && y < titleBarH && x < btnLeft {
		return sdlHitTestDraggable
	}
	return sdlHitTestNormal
}

// --- Multi-Window Render Loop, Animation Gate & App Lock Lifecycle ---

// multiWindowHasAnimatingSub returns true ONLY when at least one visible,
// non-minimized secondary OS window has active animation (video/GIF/call/etc.)
// so all-idle multi-window sessions sleep at 0.00% CPU.
func multiWindowHasAnimatingSub() bool {
	if ptvSubWin != nil && !ptvSubWin.closing && !ptvSubWin.hidden && !ptvSubWin.minimized && photoViewerAnimating() {
		return true
	}
	if callSubWin != nil && !callSubWin.closing && !callSubWin.hidden && !callSubWin.minimized && activeCall != nil {
		return true
	}
	if incomingCallSubWin != nil && !incomingCallSubWin.closing && !incomingCallSubWin.hidden && !incomingCallSubWin.minimized && activeIncomingCallOffer() != nil {
		return true
	}
	for _, sub := range subWindowOrder {
		if sub == nil || sub.closing || sub.hidden || sub.minimized {
			continue
		}
		if sub.kind == subWinChat && onPopoutChatAnimating != nil && onPopoutChatAnimating(sub) {
			return true
		}
	}
	return false
}

// renderAllDirtySubWindows renders and presents each dirty, visible,
// non-minimized secondary window using its isolated renderer via withRenderTarget.
func renderAllDirtySubWindows() {
	if len(subWindowOrder) == 0 {
		return
	}
	var snap [12]*sdlSubWindow
	n := copy(snap[:], subWindowOrder)
	for i := 0; i < n; i++ {
		sub := snap[i]
		if sub == nil || sub.closing || sub.win == 0 || sub.renderer == 0 {
			continue
		}
		if !shouldRenderFrame(sub.dirty, sub.hidden, sub.minimized) {
			continue
		}
		drawFn := sub.onDraw
		if drawFn == nil {
			switch sub.kind {
			case subWinPhoto:
				drawFn = drawPhotoSubWindow
			case subWinCall:
				drawFn = drawCallSubWindow
			case subWinChat:
				drawFn = onPopoutChatDraw
			}
		}
		if drawFn == nil {
			continue
		}
		sub.draw(func() {
			drawFn(sub)
		})
		if !sub.closing {
			sub.present()
			sub.dirty = false
		}
	}
}

func closePhotoSubWindow() {
	if ptvSubWin != nil || photoOpen() {
		closePhoto()
	}
}

func hideSubWindowsForAppLock() {
	closeCrop()
	closePhotoSubWindow()
	closeIncomingCallSubWindow()
	for _, sub := range subWindowOrder {
		if sub == nil || sub.closing || sub.kind == subWinCall {
			continue
		}
		if !sub.hidden {
			sub.hiddenByLock = true
			if sub.win != 0 && api.SetWindowTitle != nil {
				api.SetWindowTitle(sub.win, "Zalo")
			}
			sub.hide()
		}
	}
}

func restoreSubWindowsAfterAppLock() {
	for _, sub := range subWindowOrder {
		if sub == nil || sub.closing || !sub.hiddenByLock {
			continue
		}
		sub.hiddenByLock = false
		if sub.win != 0 && api.SetWindowTitle != nil && sub.title != "" {
			api.SetWindowTitle(sub.win, sub.title)
		}
		sub.show()
	}
}

// --- Unified Secondary-Window Event Dispatcher ---

// handleSubWindowEvent processes any SDL event targeting a secondary OS window.
// Returns true if the event caused visual state changes (sub.dirty is always
// updated directly for the target sub-window; SDL_WINDOWEVENT_CLOSE closes
// ONLY that secondary window and NEVER terminates the main application).
func handleSubWindowEvent(sub *sdlSubWindow, ev [64]byte) bool {
	if sub == nil || sub.closing {
		return false
	}
	evType := binary.LittleEndian.Uint32(ev[:4])
	// Ignore stale input but allow a click to activate a visible viewer.
	if sub.kind == subWinPhoto {
		switch evType {
		case 0x300, 0x302, 0x303:
			if !sub.focused || sub.hidden || sub.minimized || sub.hiddenByLock {
				return false
			}
		case 0x400, 0x401, 0x403:
			if sub.hidden || sub.minimized || sub.hiddenByLock {
				return false
			}
		}
	}
	if evType == 0x403 && sub.kind != subWinChat {
		mx, my, ticks, _ := sub.wheel.read(&ev, sub, sub.mouseX, sub.mouseY)
		sub.mouseX, sub.mouseY = mx, my
		if ticks == 0 {
			return false
		}
		binary.LittleEndian.PutUint32(ev[20:], uint32(int32(ticks)))
	}

	// Delegate subWinChat events (including SDL_WINDOWEVENT_CLOSE so draft
	// flush & popoutChats removal run cleanly outside withRenderTarget).
	if sub.kind == subWinChat {
		dpiChanged := false
		if evType == 0x200 {
			switch ev[12] {
			case sdlWindowEventMoved, sdlWindowEventDisplayChanged:
				dpiChanged = sub.syncDPI()
			case sdlWindowEventResized, sdlWindowEventSizeChanged, sdlWindowEventMaximized, sdlWindowEventRestored:
				sub.syncSize()
			}
		}
		handler := sub.onEvent
		if handler == nil {
			handler = onPopoutChatEvent
		}
		if handler == nil {
			if evType == 0x1000 || evType == 0x1001 {
				releaseDropText(&ev)
			}
			if evType == 0x200 && ev[12] == sdlWindowEventClose {
				sub.close()
				return true
			}
			return dpiChanged
		}
		changed := handler(sub, ev)
		if (changed || dpiChanged) && !sub.closing {
			sub.dirty = true
		}
		return changed || dpiChanged
	}

	// The desktop picker spans monitors at 1:1 pixels. A move across the
	// primary monitor must not rescale its renderer to that screen's DPI.
	if sub.kind == subWinCrop && evType == 0x200 {
		switch ev[12] {
		case sdlWindowEventClose, sdlWindowEventDisplayChanged:
			sub.close()
		case sdlWindowEventShown, sdlWindowEventExposed:
			sub.hidden = false
			sub.dirty = true
		case sdlWindowEventHidden:
			sub.hidden = true
		case sdlWindowEventSizeChanged, sdlWindowEventResized:
			if int(binary.LittleEndian.Uint32(ev[16:])) != sub.w || int(binary.LittleEndian.Uint32(ev[20:])) != sub.h {
				sub.close()
			}
		}
		return true
	}
	// Common OS window lifecycle handling for Photo / Call / generic sub-windows.
	if evType == 0x200 {
		if sub.kind == subWinCall && sub == callSubWin && activeCall != nil {
			switch ev[12] {
			case sdlWindowEventHidden, sdlWindowEventMinimized, sdlWindowEventFocusLost:
				// SDL can deliver Space-up to another window after focus changes.
				activeCall.handlePTTUp()
			}
		}
		switch ev[12] {
		case sdlWindowEventShown, sdlWindowEventExposed:
			sub.hidden = false
			sub.dirty = true
			return true
		case sdlWindowEventHidden:
			sub.hidden = true
			sub.focused = false
			return false
		case sdlWindowEventMoved:
			changed := sub.syncDPI()
			if sub.kind == subWinPhoto {
				recordPTVBoundsFromSub(sub)
			}
			if changed {
				sub.dirty = true
			}
			return changed
		case sdlWindowEventResized, sdlWindowEventSizeChanged:
			sub.syncSize()
			if sub.kind == subWinPhoto {
				recordPTVBoundsFromSub(sub)
			}
			sub.dirty = true
			return true
		case sdlWindowEventMinimized:
			sub.minimized = true
			sub.focused = false
			return false
		case sdlWindowEventMaximized:
			sub.maximized = true
			sub.minimized = false
			sub.hidden = false
			sub.syncSize()
			if sub.kind == subWinPhoto {
				recordPTVBoundsFromSub(sub)
			}
			sub.dirty = true
			return true
		case sdlWindowEventRestored:
			sub.minimized = false
			sub.maximized = false
			sub.hidden = false
			sub.syncSize()
			if sub.kind == subWinPhoto {
				recordPTVBoundsFromSub(sub)
			}
			sub.dirty = true
			return true
		case sdlWindowEventEnter:
			sub.pointerInWindow = true
			return false
		case sdlWindowEventLeave:
			sub.pointerInWindow = false
			sub.mouseX, sub.mouseY = -1, -1
			sub.hoverTitleBtn = 0
			sub.dirty = true
			switch sub.kind {
			case subWinPhoto:
				withRenderTarget(sub, func() {
					photoViewerHover(-1, -1)
				})
			case subWinCall:
				withRenderTarget(sub, func() {
					floatingCallMotion(-1, -1, false)
				})
			}
			return true
		case sdlWindowEventFocusGained:
			sub.focused = true
			sub.hidden = false
			sub.minimized = false
			sub.dirty = true
			return true
		case sdlWindowEventFocusLost:
			sub.focused = false
			sub.dirty = true
			return true
		case sdlWindowEventDisplayChanged:
			if sub.syncDPI() {
				sub.dirty = true
				return true
			}
			return false
		case sdlWindowEventClose:
			sub.close()
			return true
		default:
			return false
		}
	}

	// Non-chat windows do not accept drag-drop payloads: release SDL's heap string.
	if evType == 0x1000 || evType == 0x1001 {
		releaseDropText(&ev)
		return false
	}

	if sub.onEvent != nil {
		// Incoming call popup actions (Accept/Decline/Dismiss) close incomingCallSubWin
		// and may open callSubWin, so run its event handler outside withRenderTarget.
		if sub == incomingCallSubWin {
			changed := sub.onEvent(sub, ev)
			if changed && !sub.closing {
				sub.dirty = true
			}
			return changed
		}
		changed := false
		withRenderTarget(sub, func() {
			changed = sub.onEvent(sub, ev)
		})
		if changed && !sub.closing {
			sub.dirty = true
		}
		return changed
	}

	switch sub.kind {
	case subWinPhoto:
		changed := false
		withRenderTarget(sub, func() {
			changed = handlePhotoSubWindowEvent(sub, ev)
		})
		if changed && !sub.closing {
			sub.dirty = true
		}
		return changed
	case subWinCall:
		changed := false
		withRenderTarget(sub, func() {
			changed = handleCallSubWindowEvent(sub, ev)
		})
		if changed && !sub.closing {
			sub.dirty = true
		}
		return changed
	}
	return false
}

// =============================================================================
// Detached "Zalo Photo" Native OS Window Manager (Real Zalo PC Parity)
// =============================================================================

func photoOpenInMain() bool {
	return photoOpen() && ptvSubWin == nil
}

func loadPTVWindowBounds(a *archive) (windowBounds, bool) {
	ptvBoundsMu.Lock()
	cached := ptvBoundsState
	ptvBoundsMu.Unlock()
	if cached.Valid && cached.W >= ptvWinMinW && cached.H >= ptvWinMinH {
		return cached, true
	}
	if a == nil {
		return windowBounds{}, false
	}
	var b windowBounds
	if err := a.readSettingQueued(ptvBoundsKey, &b); err != nil || !b.Valid || b.W <= 0 || b.H <= 0 {
		return windowBounds{}, false
	}
	ptvBoundsMu.Lock()
	ptvBoundsState = b
	ptvBoundsMu.Unlock()
	return b, true
}

func savePTVWindowBounds(a *archive, b windowBounds) {
	if !b.Valid || b.W <= 0 || b.H <= 0 {
		return
	}
	ptvBoundsMu.Lock()
	ptvBoundsState = b
	ptvBoundsMu.Unlock()
	if a != nil {
		_ = a.QueueSetting(ptvBoundsKey, b)
	}
}

func recordPTVBoundsFromSub(sub *sdlSubWindow) {
	if sub == nil || sub.closing || sub.minimized || sub.hidden {
		return
	}
	ptvBoundsMu.Lock()
	b := ptvBoundsState
	ptvBoundsMu.Unlock()
	b.Maximized = sub.maximized
	if !sub.maximized {
		if sub.w >= ptvWinMinW && sub.h >= ptvWinMinH {
			b.W = sub.w
			b.H = sub.h
			b.Valid = true
		}
		if sub.win != 0 && api.GetWindowPosition != nil {
			var px, py int32
			api.GetWindowPosition(sub.win, &px, &py)
			b.X = subWindowToLogicalPx(sub, int(px))
			b.Y = subWindowToLogicalPx(sub, int(py))
		}
	} else if !b.Valid && sub.w >= ptvWinMinW && sub.h >= ptvWinMinH {
		b.W = sub.w
		b.H = sub.h
		b.Valid = true
	}
	if b.Valid {
		var arch *archive
		if online != nil {
			arch = online.archive
		}
		savePTVWindowBounds(arch, b)
	}
}

// computePTVInitialBounds implements Real Zalo PC's 80% x 16:9 sizing formula
// clamped to [760..1920] x [480..min(1080, availH)] on the opener's monitor,
// or restores persisted bounds / isMaximized from ptv-bounds/v1.
func computePTVInitialBounds(openerWinID uint32) (x, y, w, h int, maximized bool) {
	disp := 0
	openerSub := subWindowByID(openerWinID)
	if api.GetWindowDisplayIndex != nil {
		targetWin := mainWindowPtr()
		if openerSub != nil && openerSub.win != 0 {
			targetWin = openerSub.win
		}
		if targetWin != 0 {
			if idx := api.GetWindowDisplayIndex(targetWin); idx >= 0 {
				disp = int(idx)
			}
		}
	}
	usable, hasUsable := displayUsableBoundsForOpener(disp, openerSub)

	var arch *archive
	if online != nil {
		arch = online.archive
	}
	if saved, ok := loadPTVWindowBounds(arch); ok {
		clamped := clampWindowBounds(saved, usable, ptvWinMinW, ptvWinMinH)
		if clamped.Valid {
			return clamped.X, clamped.Y, clamped.W, clamped.H, clamped.Maximized
		}
	}

	if hasUsable && usable.W > 0 && usable.H > 0 {
		availW, availH := int(usable.W), int(usable.H)
		// At high scaling the usable area can be smaller than the normal
		// minimum. Keep the complete caption reachable on that monitor.
		w = min(availW, ptvWinMaxW, max(ptvWinMinW, (availW*8)/10))
		h = min(availH, ptvWinMaxH, max(ptvWinMinH, (w*9)/16))
		x = int(usable.X) + max(0, (availW-w)/2)
		y = int(usable.Y) + max(0, (availH-h)/2)
		return x, y, w, h, false
	}

	return sdlWindowPosCentered, sdlWindowPosCentered, ptvWinFallbackW, ptvWinFallbackH, false
}

func ensurePhotoSubWindow(openerWinID uint32) (*sdlSubWindow, bool) {
	if !multiWindowEnabled() {
		return nil, false
	}
	if openerWinID == 0 {
		openerWinID = activeOpenerWindowID()
	}
	if ptvSubWin != nil && !ptvSubWin.closing && ptvSubWin.win != 0 && ptvSubWin.renderer != 0 {
		if openerWinID != 0 && openerWinID != ptvSubWin.windowID {
			ptvSubWin.openerWinID = openerWinID
		}
		ptvSubWin.raise()
		return ptvSubWin, true
	}
	x, y, w, h, wantMax := computePTVInitialBounds(openerWinID)
	sub, err := createSubWindow(subWinPhoto, ptvWinTitle, x, y, w, h, min(w, ptvWinMinW), min(h, ptvWinMinH), true, true, openerWinID)
	if err != nil {
		return nil, false
	}
	sub.onDraw = drawPhotoSubWindow
	sub.onEvent = handlePhotoSubWindowEvent
	sub.onClose = func(s *sdlSubWindow) {
		closePhoto()
	}
	sub.onHitTest = photoSubWindowHitTest
	ptvSubWin = sub
	if wantMax && !shouldHideSubWindowOSInTests() {
		sub.maximize()
	}
	return sub, true
}

func photoSubWindowHitTest(sub *sdlSubWindow, lx, ly int) uint32 {
	if sub == nil {
		return sdlHitTestNormal
	}
	if viewer != nil && viewer.videoFullscreen {
		return sdlHitTestNormal
	}
	if len(ptvOverlay.menuItems) > 0 || ptvOverlay.modalTitle != "" || ptvOverlay.sheet != nil {
		return sdlHitTestNormal
	}
	btnsW := 132 // Min (44) + Max (44) + Close (44)
	if viewer != nil && viewer.sample < 0 && viewer.entry.hasDistinctHD() {
		btnsW = 178 // Include HD toggle pill so it stays clickable
	}
	return classifySubWindowHitTest(lx, ly, sub.w, sub.h, viewerHeaderH, btnsW, sub.maximized)
}

func withPTVSubSheet(fn func()) {
	if fn == nil {
		return
	}
	if ptvSubSheetActive {
		fn()
		return
	}
	ptvSubSheetActive = true
	saved := ptvOverlayState{
		sheet:          sheet,
		menuItems:      menuItems,
		menuMeta:       menuMeta,
		menuX:          menuX,
		menuY:          menuY,
		activeItem:     activeItem,
		menuStart:      menuStart,
		menuBoxW:       menuBoxW,
		menuFixedH:     menuFixedH,
		menuFixedForH:  menuFixedForH,
		menuOpenSubIdx: menuOpenSubIdx,
		menuSubStack:   menuSubStack,
		menuKindTag:    menuKindTag,
		chooser:        chooser,
		modalTitle:     modalTitle,
		modalText:      modalText,
		modalAction:    modalAction,
		modalOffset:    modalOffset,
	}
	sheet = ptvOverlay.sheet
	menuItems = ptvOverlay.menuItems
	menuMeta = ptvOverlay.menuMeta
	menuX = ptvOverlay.menuX
	menuY = ptvOverlay.menuY
	activeItem = ptvOverlay.activeItem
	menuStart = ptvOverlay.menuStart
	menuBoxW = ptvOverlay.menuBoxW
	menuFixedH = ptvOverlay.menuFixedH
	menuFixedForH = ptvOverlay.menuFixedForH
	menuOpenSubIdx = ptvOverlay.menuOpenSubIdx
	menuSubStack = ptvOverlay.menuSubStack
	menuKindTag = ptvOverlay.menuKindTag
	chooser = ptvOverlay.chooser
	modalTitle = ptvOverlay.modalTitle
	modalText = ptvOverlay.modalText
	modalAction = ptvOverlay.modalAction
	modalOffset = ptvOverlay.modalOffset
	defer func() {
		ptvOverlay = ptvOverlayState{
			sheet:          sheet,
			menuItems:      menuItems,
			menuMeta:       menuMeta,
			menuX:          menuX,
			menuY:          menuY,
			activeItem:     activeItem,
			menuStart:      menuStart,
			menuBoxW:       menuBoxW,
			menuFixedH:     menuFixedH,
			menuFixedForH:  menuFixedForH,
			menuOpenSubIdx: menuOpenSubIdx,
			menuSubStack:   menuSubStack,
			menuKindTag:    menuKindTag,
			chooser:        chooser,
			modalTitle:     modalTitle,
			modalText:      modalText,
			modalAction:    modalAction,
			modalOffset:    modalOffset,
		}
		sheet = saved.sheet
		menuItems = saved.menuItems
		menuMeta = saved.menuMeta
		menuX = saved.menuX
		menuY = saved.menuY
		activeItem = saved.activeItem
		menuStart = saved.menuStart
		menuBoxW = saved.menuBoxW
		menuFixedH = saved.menuFixedH
		menuFixedForH = saved.menuFixedForH
		menuOpenSubIdx = saved.menuOpenSubIdx
		menuSubStack = saved.menuSubStack
		menuKindTag = saved.menuKindTag
		chooser = saved.chooser
		modalTitle = saved.modalTitle
		modalText = saved.modalText
		modalAction = saved.modalAction
		modalOffset = saved.modalOffset
		ptvSubSheetActive = false
	}()
	fn()
}

func drawPhotoSubWindow(sub *sdlSubWindow) {
	if sub == nil || sub.closing {
		return
	}
	if !photoOpen() {
		fill(0, 0, W, H, viewerCanvasBg)
		return
	}
	withPTVSubSheet(func() {
		if v := currentPhoto(); v != nil {
			v.draw()
		} else {
			fill(0, 0, W, H, viewerCanvasBg)
		}
	})
}

func handlePhotoSubWindowEvent(sub *sdlSubWindow, ev [64]byte) bool {
	if sub == nil || sub.closing || !photoOpen() {
		return false
	}
	val := func(pos int) int { return int(int32(binary.LittleEndian.Uint32(ev[pos:]))) }
	evType := binary.LittleEndian.Uint32(ev[:4])
	changed := false
	withPTVSubSheet(func() {
		switch evType {
		case 0x400: // SDL_MOUSEMOTION
			lx, ly := subWindowToLogicalPx(sub, val(20)), subWindowToLogicalPx(sub, val(24))
			sub.mouseX, sub.mouseY = lx, ly
			sub.pointerInWindow = true
			leftHeld := val(16)&1 != 0
			if sheet != nil {
				if sheet.entry.selecting && leftHeld {
					sheet.placeInput(lx-sheet.bounds().x, true)
					changed = true
					return
				}
				if sheetHover(lx, ly) {
					changed = true
				}
				return
			}
			changed = photoViewerMotion(lx, ly, leftHeld)
		case 0x401: // SDL_MOUSEBUTTONDOWN
			lx, ly := subWindowToLogicalPx(sub, val(20)), subWindowToLogicalPx(sub, val(24))
			if lx < 0 || ly < 0 || lx >= sub.w || ly >= sub.h {
				return
			}
			sub.mouseX, sub.mouseY = lx, ly
			if sheet != nil {
				sheet.entry.selecting = false
			}
			if ev[16] == 3 {
				changed = photoViewerRightClick(lx, ly)
				return
			}
			if ev[16] == 1 {
				clicks := int(ev[18])
				if clicks < 1 {
					clicks = 1
				}
				double := clicks >= 2
				// Double-click on detached header drag area toggles OS Maximize/Restore.
				if double && ly < viewerHeaderH && photoSubWindowHitTest(sub, lx, ly) == sdlHitTestDraggable && len(menuItems) == 0 && modalTitle == "" && sheet == nil {
					sub.toggleMaximize()
					changed = true
					return
				}
				if v := currentPhoto(); v != nil {
					v.click(lx, ly, double)
					changed = true
				}
			}
		case 0x402: // SDL_MOUSEBUTTONUP
			if sheet != nil {
				sheet.entry.selecting = false
			}
			changed = photoViewerMouseUp()
		case 0x403: // SDL_MOUSEWHEEL
			dy := val(20)
			if sheet != nil && dy != 0 {
				sheet.scrollBy(-3 * dy)
				changed = true
				return
			}
			changed = photoViewerWheel(sub.mouseX, sub.mouseY, dy)
		case 0x300: // SDL_KEYDOWN
			ctrl := ev[24]&0xc0 != 0
			shift := ev[24]&3 != 0
			alt := ev[25]&3 != 0
			sym := val(20)
			if alt && sym == 1073741885 { // Alt+F4 closes ONLY "Zalo Photo"
				closePhoto()
				changed = true
				return
			}
			changed = photoViewerKeyWithMods(sym, ctrl, shift)
		case 0x303: // SDL_TEXTINPUT
			s := sdlCString(ev[12:44])
			if s == "" {
				return
			}
			if sheet != nil {
				sheet.typeText(s)
				changed = true
			} else if chooser != nil && len(menuItems) > 0 {
				chooser.text(s)
				changed = true
			}
		}
	})
	return changed
}

// =============================================================================
// Detached "Zalo Call" Native OS Window Manager (Real Zalo PC Parity)
// =============================================================================

func callSubWindowTitle(a *callState) string {
	if a != nil {
		if name := strings.TrimSpace(a.name); name != "" {
			return callWinDefaultTitle + " - " + name
		}
	}
	return callWinDefaultTitle
}

// Keep 16:9 when the available area can contain it. Clamping only the
// height to the 360px minimum distorted the initial size on narrow displays.
func videoCallWindowSize(availW, availH int) (int, int) {
	const minLandscapeW = (callWinMinH*16 + 8) / 9
	width := min(max(minLandscapeW, availW/2), availW, availH*16/9)
	return max(callWinMinW, width), max(callWinMinH, width*9/16)
}

func computeCallInitialBoundsFor(a *callState, openerWinID uint32) (x, y, w, h, minW, minH int) {
	disp := 0
	if api.GetWindowDisplayIndex != nil {
		targetWin := mainWindowPtr()
		if openerSub := subWindowByID(openerWinID); openerSub != nil && openerSub.win != 0 {
			targetWin = openerSub.win
		}
		if targetWin != 0 {
			if idx := api.GetWindowDisplayIndex(targetWin); idx >= 0 {
				disp = int(idx)
			}
		}
	}
	voice1v1 := a != nil && !a.video && !a.isGroup
	if voice1v1 {
		w, h = callWinVoiceW, callWinVoiceH
		minW, minH = callWinVoiceMinW, callWinVoiceMinH
	} else {
		w, h = callWinDefaultW, callWinDefaultH
		minW, minH = callWinMinW, callWinMinH
	}
	if usable, ok := displayUsableLogicalBounds(disp); ok && usable.W > 0 && usable.H > 0 {
		availW, availH := int(usable.W), int(usable.H)
		if voice1v1 {
			h = min(callWinVoiceH, max(minH, availH-40))
			w = max(minW, h*callWinVoiceW/callWinVoiceH)
			if w > availW {
				w = max(minW, availW)
			}
			if h > availH {
				h = max(minH, availH)
			}
		} else {
			w, h = videoCallWindowSize(availW, availH)
		}
		x = int(usable.X) + max(0, (availW-w)/2)
		y = int(usable.Y) + max(0, (availH-h)/2)
		return x, y, w, h, minW, minH
	}
	return sdlWindowPosCentered, sdlWindowPosCentered, w, h, minW, minH
}

func computeCallInitialBounds(openerWinID uint32) (x, y, w, h int) {
	x, y, w, h, _, _ = computeCallInitialBoundsFor(activeCall, openerWinID)
	return x, y, w, h
}

func resizeCallSubWindowForCall(a *callState) {
	sub := callSubWin
	if a == nil || sub == nil || sub.closing || sub.win == 0 {
		return
	}
	x, y, w, h, minW, minH := computeCallInitialBoundsFor(a, sub.openerWinID)
	modeChanged := sub.minW != minW || sub.minH != minH
	sub.minW, sub.minH = minW, minH
	if api.SetWindowMinimumSize != nil {
		api.SetWindowMinimumSize(sub.win, int32(logicalToSubWindowPx(sub, minW)), int32(logicalToSubWindowPx(sub, minH)))
	}
	if modeChanged && !sub.maximized && !sub.minimized {
		if api.SetWindowSize != nil {
			api.SetWindowSize(sub.win, int32(logicalToSubWindowPx(sub, w)), int32(logicalToSubWindowPx(sub, h)))
		}
		if x != sdlWindowPosCentered && x != sdlWindowPosUndefined && y != sdlWindowPosCentered && y != sdlWindowPosUndefined && api.SetWindowPosition != nil {
			api.SetWindowPosition(sub.win, int32(logicalToSubWindowPx(sub, x)), int32(logicalToSubWindowPx(sub, y)))
		}
		sub.syncSize()
	}
	sub.dirty = true
}

func ensureCallSubWindow(a *callState) (*sdlSubWindow, bool) {
	if a == nil || !multiWindowEnabled() {
		return nil, false
	}
	openerID := activeOpenerWindowID()
	title := callSubWindowTitle(a)
	if callSubWin != nil && !callSubWin.closing && callSubWin.win != 0 && callSubWin.renderer != 0 {
		callSubWin.setTitle(title)
		resizeCallSubWindowForCall(a)
		callSubWin.raise()
		return callSubWin, true
	}
	x, y, w, h, minW, minH := computeCallInitialBoundsFor(a, openerID)
	// Real Zalo PC (ZaloCall.exe): standard native OS titlebar ("Zalo Call - <Name>"),
	// portrait 452x695 for 1-1 voice, 16:9 960x540 for video/group — NO fake 48px dark header!
	sub, err := createSubWindow(subWinCall, title, x, y, w, h, minW, minH, false, true, openerID)
	if err != nil {
		return nil, false
	}
	sub.onDraw = drawCallSubWindow
	sub.onEvent = handleCallSubWindowEvent
	sub.onClose = func(s *sdlSubWindow) {
		if activeCall != nil {
			activeCall.hangup()
		} else {
			dismissAfterCall()
			closeCallSubWindow()
		}
	}
	callSubWin = sub
	return sub, true
}

func closeCallSubWindow() {
	sub := callSubWin
	if sub != nil && !sub.closing {
		withRenderTarget(sub, func() {
			withCallSubSheet(func() {
				if sheet != nil {
					dismissSheet()
				}
			})
		})
		callSubSheet = nil
		destroySubWindow(sub)
		callSubWin = nil
		return
	}
	if callSubSheet != nil || (callSubSheetActive && sheet != nil) {
		withCallSubSheet(func() {
			if sheet != nil {
				dismissSheet()
			}
		})
		callSubSheet = nil
	}
	if sub != nil {
		destroySubWindow(sub)
	}
	callSubWin = nil
}

func callSubWindowHeaderButtonsW(a *callState) int {
	// Close + Min + Max + Settings = 4 * 34 + 16 = 152px; Group adds 3 * 34 = +102px.
	if a != nil && a.isGroup {
		return 254
	}
	return 152
}

func callSubWindowHitTest(sub *sdlSubWindow, lx, ly int) uint32 {
	if sub == nil {
		return sdlHitTestNormal
	}
	if callSubSheet != nil {
		return sdlHitTestNormal
	}
	btnsW := callSubWindowHeaderButtonsW(activeCall)
	return classifySubWindowHitTest(lx, ly, sub.w, sub.h, callWinHeaderH, btnsW, sub.maximized)
}

func withCallSubSheet(fn func()) {
	if fn == nil {
		return
	}
	if callSubSheetActive {
		fn()
		return
	}
	callSubSheetActive = true
	saved := sheet
	sheet = callSubSheet
	defer func() {
		callSubSheet = sheet
		sheet = saved
		callSubSheetActive = false
	}()
	fn()
}

func drawCallSubWindow(sub *sdlSubWindow) {
	if sub == nil || sub.closing {
		return
	}
	if activeCall == nil {
		if afterCall != nil {
			afterCall.draw(0, 0, W, H, true)
			return
		}
		fill(0, 0, W, H, callWinStage)
		return
	}
	withCallSubSheet(func() {
		activeCall.draw()
		if sheet != nil {
			sheet.draw()
		}
		if toast != "" && time.Now().Before(toastUntil) {
			tw := min(W-30, width(toast, 14, 0)+36)
			ty := H - 94
			if activeCall != nil && activeCall.bridge != nil && (activeCall.bridge.muted.Load() || activeCall.bridge.audio.muted.Load()) {
				ty = H - 142
			}
			box((W-tw)/2, ty, tw, 36, 18, 0x344050)
			center(W/2, ty+18, 14, trim(toast, tw-22, 14, 0), white, 0)
		}
	})
}

func handleCallSubWindowEvent(sub *sdlSubWindow, ev [64]byte) bool {
	if sub == nil || sub.closing {
		return false
	}
	val := func(pos int) int { return int(int32(binary.LittleEndian.Uint32(ev[pos:]))) }
	evType := binary.LittleEndian.Uint32(ev[:4])
	if activeCall == nil {
		if afterCall == nil {
			return false
		}
		switch evType {
		case 0x400: // SDL_MOUSEMOTION
			lx, ly := subWindowToLogicalPx(sub, val(20)), subWindowToLogicalPx(sub, val(24))
			sub.mouseX, sub.mouseY = lx, ly
			sub.pointerInWindow = true
			return afterCall.motion(0, 0, W, H, lx, ly)
		case 0x401: // SDL_MOUSEBUTTONDOWN
			if ev[16] == 1 {
				lx, ly := subWindowToLogicalPx(sub, val(20)), subWindowToLogicalPx(sub, val(24))
				sub.mouseX, sub.mouseY = lx, ly
				return afterCall.click(0, 0, W, H, lx, ly)
			}
		case 0x300: // SDL_KEYDOWN
			alt := ev[25]&3 != 0
			sym := val(20)
			if sym == 27 || (alt && sym == 1073741885) {
				dismissAfterCall()
				return true
			}
		}
		return false
	}
	changed := false
	withCallSubSheet(func() {
		switch evType {
		case 0x400: // SDL_MOUSEMOTION
			lx, ly := subWindowToLogicalPx(sub, val(20)), subWindowToLogicalPx(sub, val(24))
			sub.mouseX, sub.mouseY = lx, ly
			sub.pointerInWindow = true
			leftHeld := val(16)&1 != 0
			if sheet != nil {
				if sheet.entry.selecting && leftHeld {
					sheet.placeInput(lx-sheet.bounds().x, true)
					changed = true
					return
				}
				changed = sheetHover(lx, ly)
				return
			}
			changed = floatingCallMotion(lx, ly, leftHeld)
		case 0x401: // SDL_MOUSEBUTTONDOWN
			lx, ly := subWindowToLogicalPx(sub, val(20)), subWindowToLogicalPx(sub, val(24))
			sub.mouseX, sub.mouseY = lx, ly
			if sheet != nil {
				sheet.entry.selecting = false
				if ev[16] == 1 {
					sheet.click(lx, ly)
					changed = true
				}
				return
			}
			if ev[16] == 1 {
				clicks := int(ev[18])
				if clicks >= 2 && ly < H-callBottomBarH && !activeCall.hasOpenPopup() {
					sub.toggleMaximize()
					activeCall.mu.Lock()
					activeCall.maximized = sub.maximized
					activeCall.mu.Unlock()
					changed = true
					return
				}
				activeCall.click(lx, ly)
				changed = true
			}
		case 0x402: // SDL_MOUSEBUTTONUP
			if sheet != nil {
				sheet.entry.selecting = false
			}
			changed = floatingCallMouseUp()
		case 0x403: // SDL_MOUSEWHEEL
			dy := val(20)
			if sheet == nil && activeCall.scrollDevices(dy) {
				changed = true
			} else if sheet != nil && dy != 0 {
				sheet.scrollBy(-3 * dy)
				changed = true
			}
		case 0x300: // SDL_KEYDOWN
			ctrl := ev[24]&0xc0 != 0
			alt := ev[25]&3 != 0
			sym := val(20)
			if alt && sym == 1073741885 { // Alt+F4 hangs up call & closes "Zalo Call"
				activeCall.hangup()
				changed = true
				return
			}
			if sheet != nil {
				sheet.key(sym, ctrl)
				changed = true
				return
			}
			if sym == 27 { // Esc closes device/more popup first, otherwise minimizes call to Mini-PiP
				if activeCall.closeActivePopup() {
					changed = true
					return
				}
				activeCall.minimize()
				changed = true
				return
			}
			if !ctrl && !alt && sym == 32 { // Spacebar Push-to-Talk while muted
				if activeCall.handlePTTDown(true) {
					changed = true
				}
				return
			}
			if !ctrl && !alt && floatingCallKey(sym) {
				changed = true
			}
		case 0x301: // SDL_KEYUP
			sym := val(20)
			if sym == 32 && activeCall.handlePTTUp() {
				changed = true
			}
		case 0x303: // SDL_TEXTINPUT
			if sheet != nil {
				if s := sdlCString(ev[12:44]); s != "" {
					sheet.typeText(s)
					changed = true
				}
			}
		}
	})
	return changed
}

// =============================================================================
// Detached "ZCalleeWindow" Incoming Call OS Window Manager (Real Zalo PC Parity)
// Borderless, always-on-top, bottom-right (10px inset), 344x232 (voice) / 344x291 (video/group).
// =============================================================================

func computeIncomingCallWindowBounds(o *callOffer) (x, y, w, h int) {
	isVidOrGrp := o != nil && o.call != nil && (o.call.IsVideo || o.call.IsGroup)
	w = incomingCallWinW
	h = incomingCallVoiceH
	if isVidOrGrp {
		h = incomingCallVideoH
	}
	disp := 0
	if api.GetWindowDisplayIndex != nil {
		if mw := mainWindowPtr(); mw != 0 {
			if idx := api.GetWindowDisplayIndex(mw); idx >= 0 {
				disp = int(idx)
			}
		}
	}
	if usable, ok := displayUsableLogicalBounds(disp); ok && usable.W > 0 && usable.H > 0 {
		availW, availH := int(usable.W), int(usable.H)
		if w > availW {
			w = max(260, availW)
		}
		if h > availH {
			h = max(200, availH)
		}
		x = int(usable.X) + max(0, availW-w-incomingCallMargin)
		y = int(usable.Y) + max(0, availH-h-incomingCallMargin)
		return x, y, w, h
	}
	return sdlWindowPosCentered, sdlWindowPosCentered, w, h
}

func ensureIncomingCallSubWindow(o *callOffer) (*sdlSubWindow, bool) {
	if o == nil || o.call == nil || !multiWindowEnabled() {
		return nil, false
	}
	x, y, w, h := computeIncomingCallWindowBounds(o)
	if incomingCallSubWin != nil && !incomingCallSubWin.closing && incomingCallSubWin.win != 0 && incomingCallSubWin.renderer != 0 {
		sub := incomingCallSubWin
		if sub.w != w || sub.h != h {
			sub.minW, sub.minH = w, h
			if api.SetWindowMinimumSize != nil {
				api.SetWindowMinimumSize(sub.win, int32(logicalToSubWindowPx(sub, w)), int32(logicalToSubWindowPx(sub, h)))
			}
			if api.SetWindowSize != nil {
				api.SetWindowSize(sub.win, int32(logicalToSubWindowPx(sub, w)), int32(logicalToSubWindowPx(sub, h)))
			}
			if x != sdlWindowPosCentered && y != sdlWindowPosCentered && api.SetWindowPosition != nil {
				api.SetWindowPosition(sub.win, int32(logicalToSubWindowPx(sub, x)), int32(logicalToSubWindowPx(sub, y)))
			}
			sub.syncSize()
		}
		if api.SetWindowAlwaysOnTop != nil {
			api.SetWindowAlwaysOnTop(sub.win, 1)
		}
		sub.raise()
		sub.dirty = true
		return sub, true
	}

	sub, err := createSubWindow(subWinCall, incomingCallWinTitle, x, y, w, h, w, h, true, false, mainWindowID())
	if err != nil {
		return nil, false
	}
	if api.SetWindowAlwaysOnTop != nil {
		api.SetWindowAlwaysOnTop(sub.win, 1)
	}
	// Clear initial frame to Zalo Incoming Blue #3989FF so no dark/white flash appears.
	if sub.renderer != 0 && api.SetRenderDrawColor != nil && api.RenderClear != nil {
		_ = api.SetRenderDrawColor(sub.renderer, 0x39, 0x89, 0xFF, 255)
		_ = api.RenderClear(sub.renderer)
		if api.RenderPresent != nil {
			api.RenderPresent(sub.renderer)
		}
	}
	sub.onDraw = drawIncomingCallSubWindow
	sub.onEvent = handleIncomingCallSubWindowEvent
	sub.onClose = func(s *sdlSubWindow) {
		if offer := activeIncomingCallOffer(); offer != nil && online != nil {
			online.ignoreIncomingOffer(offer)
		} else {
			closeIncomingCallSubWindow()
		}
	}
	sub.onHitTest = func(*sdlSubWindow, int, int) uint32 {
		return sdlHitTestNormal
	}
	incomingCallSubWin = sub
	sub.dirty = true
	return sub, true
}

func closeIncomingCallSubWindow() {
	sub := incomingCallSubWin
	incomingCallSubWin = nil
	if sub != nil && !sub.closing {
		destroySubWindow(sub)
	}
}

func drawIncomingCallSubWindow(sub *sdlSubWindow) {
	if sub == nil || sub.closing {
		return
	}
	offer := activeIncomingCallOffer()
	if offer == nil {
		fill(0, 0, W, H, callWinIncomingBlue)
		return
	}
	drawFloatingIncomingCallPopup(offer)
}

func handleIncomingCallSubWindowEvent(sub *sdlSubWindow, ev [64]byte) bool {
	if sub == nil || sub.closing {
		return false
	}
	offer := activeIncomingCallOffer()
	if offer == nil {
		closeIncomingCallSubWindow()
		return true
	}
	val := func(pos int) int { return int(int32(binary.LittleEndian.Uint32(ev[pos:]))) }
	evType := binary.LittleEndian.Uint32(ev[:4])
	switch evType {
	case 0x400: // SDL_MOUSEMOTION
		lx, ly := subWindowToLogicalPx(sub, val(20)), subWindowToLogicalPx(sub, val(24))
		sub.mouseX, sub.mouseY = lx, ly
		sub.pointerInWindow = true
		changed := false
		withRenderTarget(sub, func() {
			changed = floatingCallMotion(lx, ly, val(16)&1 != 0)
		})
		return changed
	case 0x401: // SDL_MOUSEBUTTONDOWN
		if ev[16] != 1 {
			return false
		}
		lx, ly := subWindowToLogicalPx(sub, val(20)), subWindowToLogicalPx(sub, val(24))
		sub.mouseX, sub.mouseY = lx, ly
		var g incomingPopupGeom
		withRenderTarget(sub, func() {
			g = incomingPopupGeometry(offer)
		})
		if !rectContainsPt(g.card, lx, ly) {
			return false
		}
		switch {
		case rectContainsPt(g.dismissBtn, lx, ly):
			if online != nil {
				online.ignoreIncomingOffer(offer)
			} else {
				closeIncomingCallSubWindow()
			}
			return true
		case rectContainsPt(g.declineBtn, lx, ly):
			if online != nil {
				online.declineIncomingOffer(offer)
			} else {
				closeIncomingCallSubWindow()
			}
			return true
		case g.hasVideoAccept && rectContainsPt(g.acceptNoCamBtn, lx, ly):
			if online != nil {
				online.acceptIncomingOfferOpts(offer, true, true)
			}
			return true
		case rectContainsPt(g.acceptBtn, lx, ly):
			if online != nil {
				online.acceptIncomingOfferOpts(offer, g.hasVideoAccept, false)
			}
			return true
		}
		return true
	case 0x300: // SDL_KEYDOWN
		alt := ev[25]&3 != 0
		sym := val(20)
		if sym == 27 { // Esc declines incoming call
			if online != nil {
				return online.declineIncomingOffer(offer)
			}
			closeIncomingCallSubWindow()
			return true
		}
		if alt && sym == 1073741885 { // Alt+F4 dismisses ("Bỏ qua") incoming popup
			if online != nil {
				online.ignoreIncomingOffer(offer)
			} else {
				closeIncomingCallSubWindow()
			}
			return true
		}
	}
	return false
}
