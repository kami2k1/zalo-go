package desktop

import (
	"errors"
	"fmt"
	"github.com/ebitengine/purego"
	"image"
	"image/png"
	"math"
	"os"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"
)

type rect struct{ X, Y, W, H int32 }

func rr(x, y, w, h int) rect { return rect{int32(x), int32(y), int32(w), int32(h)} }

type rendererInfo struct {
	Name         *byte
	Flags, Count uint32
	Formats      [16]uint32
	MaxW, MaxH   int32
}

var api struct {
	ShowSimpleMessageBox           func(uint32, string, string, uintptr) int32
	SetMainReady                   func()
	Init                           func(uint32) int32
	WasInit                        func(uint32) uint32
	InitSubSystem                  func(uint32) int32
	GetNumAudioDevices             func(int32) int32
	GetAudioDeviceName             func(int32, int32) *byte
	OpenAudioDevice                func(*byte, int32, *audioSpec, *audioSpec, int32) uint32
	CloseAudioDevice               func(uint32)
	GetAudioDeviceStatus           func(uint32) int32
	PauseAudioDevice               func(uint32, int32)
	QueueAudio                     func(uint32, *byte, uint32) int32
	DequeueAudio                   func(uint32, *byte, uint32) uint32
	ClearQueuedAudio               func(uint32)
	GetQueuedAudioSize             func(uint32) uint32
	Quit                           func()
	GetError                       func() string
	SetHint                        func(string, string) int32
	GetHint                        func(string) *byte
	CreateWindow                   func(string, int32, int32, int32, int32, uint32) uintptr
	SetWindowIcon                  func(uintptr, uintptr)
	CreateRGBSurfaceWithFormatFrom func(*byte, int32, int32, int32, int32, uint32) uintptr
	FreeSurface                    func(uintptr)
	SetWindowSize                  func(uintptr, int32, int32)
	SetClipboardText               func(string) int32
	GetClipboardText               func() *byte
	Free                           func(*byte)
	SetWindowMinimumSize           func(uintptr, int32, int32)
	SetWindowMaximumSize           func(uintptr, int32, int32)
	SetWindowResizable             func(uintptr, int32)
	SetWindowHitTest               func(uintptr, uintptr, uintptr) int32
	SetWindowTitle                 func(uintptr, string)
	GetWindowID                    func(uintptr) uint32
	GetWindowSize                  func(uintptr, *int32, *int32)
	GetWindowPosition              func(uintptr, *int32, *int32)
	SetWindowPosition              func(uintptr, int32, int32)
	GetWindowDisplayIndex          func(uintptr) int32
	GetDisplayDPI                  func(int32, *float32, *float32, *float32) int32
	GetGlobalMouseState            func(*int32, *int32) uint32
	GetWindowFlags                 func(uintptr) uint32
	GetDisplayUsableBounds         func(int32, *rect) int32
	GetNumVideoDisplays            func() int32
	GetDisplayBounds               func(int32, *rect) int32
	ShowWindow                     func(uintptr)
	HideWindow                     func(uintptr)
	RaiseWindow                    func(uintptr)
	SetWindowAlwaysOnTop           func(uintptr, int32)
	MinimizeWindow                 func(uintptr)
	MaximizeWindow                 func(uintptr)
	RestoreWindow                  func(uintptr)
	DestroyWindow                  func(uintptr)
	CreateRenderer                 func(uintptr, int32, uint32) uintptr
	GetRendererInfo                func(uintptr, *rendererInfo) int32
	GetRendererOutputSize          func(uintptr, *int32, *int32) int32
	RenderSetScale                 func(uintptr, float32, float32) int32
	DestroyRenderer                func(uintptr)
	SetRenderDrawColor             func(uintptr, uint8, uint8, uint8, uint8) int32
	SetRenderDrawBlendMode         func(uintptr, int32) int32
	RenderFillRect                 func(uintptr, *rect) int32
	RenderDrawRect                 func(uintptr, *rect) int32
	RenderDrawLine                 func(uintptr, int32, int32, int32, int32) int32
	RenderSetClipRect              func(uintptr, *rect) int32
	RenderClear                    func(uintptr) int32
	RenderPresent                  func(uintptr)
	RenderReadPixels               func(uintptr, *rect, uint32, *byte, int32) int32
	CreateTexture                  func(uintptr, uint32, int32, int32, int32) uintptr
	UpdateTexture                  func(uintptr, *rect, *byte, int32) int32
	UpdateYUVTexture               func(uintptr, *rect, *byte, int32, *byte, int32, *byte, int32) int32
	SetTextureBlendMode            func(uintptr, int32) int32
	SetTextureColorMod             func(uintptr, uint8, uint8, uint8) int32
	SetTextureAlphaMod             func(uintptr, uint8) int32
	SetTextureScaleMode            func(uintptr, int32) int32
	DestroyTexture                 func(uintptr)
	RenderCopy                     func(uintptr, uintptr, *rect, *rect) int32
	RenderCopyEx                   func(uintptr, uintptr, *rect, *rect, float64, uintptr, int32) int32
	PollEvent                      func(*[64]byte) int32
	WaitEvent                      func(*[64]byte) int32
	WaitEventTimeout               func(*[64]byte, int32) int32
	PushEvent                      func(*[64]byte) int32
	RegisterEvents                 func(int32) uint32
	StartTextInput                 func()
	StopTextInput                  func()
	SetTextInputRect               func(*rect)
}

const rgba32 = 0x16762004

var renderer, win uintptr
var mainWinID uint32
var W, H = 1352, 824

func mainWindowID() uint32 {
	if mainWinID != 0 {
		return mainWinID
	}
	if mw := mainWindowPtr(); mw != 0 && api.GetWindowID != nil {
		mainWinID = api.GetWindowID(mw)
		return mainWinID
	}
	return 0
}

// DPI scaling & SDL main-thread safety state.
// dpiScale defaults to 1.0 (100% DPI) so logical coordinates remain 1:1 unless
// explicitly scaled (1.0 / 1.25 / 1.5 / 2.0) via setDPIScale.
var dpiScale = 1.0
var rendererDriver string
var sdlMainGID atomic.Int64
var sdlTexAlive atomic.Int64
var sdlThreadLocked bool

var sdlQueueMu sync.Mutex
var sdlQueue []func()

var (
	hitTestOnce        sync.Once
	hitTestCallbackPtr uintptr
)

func currentGoroutineID() int64 {
	return currentOSThreadID()
}

func nativeWindowHitTest(wPtr uintptr, area *sdlPoint, _ uintptr) uintptr {
	if area == nil {
		return uintptr(sdlHitTestNormal)
	}
	if sub := subWindowsByPtr[wPtr]; wPtr != 0 && sub != nil {
		if sub.onHitTest == nil {
			return uintptr(sdlHitTestNormal)
		}
		s := subWindowCoordScale(sub)
		return uintptr(sub.onHitTest(sub, int(math.Round(float64(area.X)/s)), int(math.Round(float64(area.Y)/s))))
	}
	mw := mainWindowPtr()
	if wPtr != 0 && mw != 0 && wPtr != mw {
		return uintptr(sdlHitTestNormal)
	}
	w, h := W, H
	forward := forwardCaptionOverlap(sheet, w, h)
	var scale float64
	if activePaintSub != nil && mainWinRef != 0 {
		w, h = mainHitWidth, mainHitHeight
		forward = mainHitForward
		scale = subWindowCoordScale(&sdlSubWindow{win: mw, renderer: mainRendererRef, dpiScale: mainHitDPI})
	} else {
		scale = windowCoordScale()
	}
	lx, ly := int(math.Round(float64(area.X)/scale)), int(math.Round(float64(area.Y)/scale))
	overlayOpen := crop != nil || photoOpenInMain() || len(menuItems) > 0 || settings || filter || rectHas(forward, lx, ly)
	return uintptr(classifyWindowHitTestState(lx, ly, w, h, windowInLoginMode, screenLock.open(), windowMaximized, overlayOpen))
}

func installWindowHitTestFor(targetWin uintptr) bool {
	if targetWin == 0 || api.SetWindowHitTest == nil {
		return false
	}
	hitTestOnce.Do(func() {
		hitTestCallbackPtr = purego.NewCallback(nativeWindowHitTest)
	})
	return hitTestCallbackPtr != 0 && api.SetWindowHitTest(targetWin, hitTestCallbackPtr, 0) == 0
}

func installWindowHitTest() {
	nativeHitTestActive = installWindowHitTestFor(win)
}

func onSDLThread() bool {
	owner := sdlMainGID.Load()
	return owner == 0 || currentGoroutineID() == owner
}

func assertSDLMainThread() {
	if !onSDLThread() {
		panic("SDL graphics call off main thread")
	}
}

// runOnSDLThread schedules a callback to run on the SDL main thread. If already
// executing on the SDL main thread (or before SDL is initialized), fn runs inline.
func runOnSDLThread(fn func()) {
	if fn == nil {
		return
	}
	if onSDLThread() {
		fn()
		return
	}
	sdlQueueMu.Lock()
	sdlQueue = append(sdlQueue, fn)
	sdlQueueMu.Unlock()
	wakeUI()
}

// drainSDLQueue executes queued main-thread callbacks and returns how many ran.
func drainSDLQueue() int {
	assertSDLMainThread()
	sdlQueueMu.Lock()
	if len(sdlQueue) == 0 {
		sdlQueueMu.Unlock()
		return 0
	}
	pending := sdlQueue
	sdlQueue = nil
	sdlQueueMu.Unlock()
	for _, fn := range pending {
		fn()
	}
	return len(pending)
}

func currentDPIScale() float64 {
	if dpiScale < 1.0 || math.IsNaN(dpiScale) || math.IsInf(dpiScale, 0) {
		return 1.0
	}
	return dpiScale
}

func dpiScalePercent() int {
	return int(math.Round(currentDPIScale() * 100))
}

func scalePx(px int) int {
	return int(math.Round(float64(px) * currentDPIScale()))
}

func normalizeDPIScale(scale float64) float64 {
	if math.IsNaN(scale) || math.IsInf(scale, 0) || scale < 1.0 {
		return 1.0
	}
	if scale > 3.0 {
		scale = 3.0
	}
	return math.Round(scale*20) / 20
}

// detectDisplayDPI returns the OS display scale factor snapped to standard
// Windows/desktop steps (1.0, 1.25, 1.5, 1.75, 2.0, ...), defaulting to 1.0.
func detectDisplayDPI(display int) float64 {
	if api.GetDisplayDPI == nil || renderer == 0 {
		return 1.0
	}
	var ddpi, hdpi, vdpi float32
	if api.GetDisplayDPI(int32(display), &ddpi, &hdpi, &vdpi) != 0 {
		return 1.0
	}
	dpi := float64(ddpi)
	if dpi <= 0 {
		dpi = float64(hdpi)
	}
	if dpi <= 0 {
		return 1.0
	}
	snapped := math.Round((dpi/96.0)*4) / 4
	return normalizeDPIScale(snapped)
}

func applyRendererScale() {
	if renderer == 0 || api.RenderSetScale == nil {
		return
	}
	assertSDLMainThread()
	s := float32(currentDPIScale())
	check(api.RenderSetScale(renderer, s, s))
}

// setDPIScale configures logical-to-physical DPI scaling (e.g. 1.0, 1.25, 1.5)
// and safely flushes & destroys cached scaled textures so typography and vector
// primitives re-rasterize crisply at the new physical resolution.
func setDPIScale(scale float64) {
	s := normalizeDPIScale(scale)
	if math.Abs(s-currentDPIScale()) < 0.001 {
		dpiScale = s
		if renderer != 0 {
			applyRendererScale()
		}
		return
	}
	dpiScale = s
	// Keep rasterFaces & extraRasterFaces shared across monitors (keyed by DPI);
	// only evict if cache grows unexpectedly large.
	if len(rasterFaces) > 128 {
		clear(rasterFaces)
	}
	if len(extraRasterFaces) > 128 {
		clear(extraRasterFaces)
	}
	if renderer != 0 {
		assertSDLMainThread()
		clearScaledTextures()
		applyRendererScale()
	}
}

func must(e error) {
	if e != nil {
		panic(e)
	}
}
func check(n int32) {
	if n < 0 {
		panic(api.GetError())
	}
}

var sdlOnce sync.Once
var sdlHandle uintptr

func bindSDL() {
	sdlOnce.Do(func() {
		h := library()
		sdlHandle = h
		rt := reflect.ValueOf(&api).Elem()
		for i := 0; i < rt.NumField(); i++ {
			name := rt.Type().Field(i).Name
			if name == "Free" {
				name = "free"
			}
			if name == "SetWindowAlwaysOnTop" {
				func() {
					defer func() { _ = recover() }()
					purego.RegisterLibFunc(rt.Field(i).Addr().Interface(), h, "SDL_"+name)
				}()
				continue
			}
			purego.RegisterLibFunc(rt.Field(i).Addr().Interface(), h, "SDL_"+name)
		}
		bindDraw(h)
		bindFlash(h)
		bindOpenURL(h)
		rawCreate, rawDestroy := api.CreateTexture, api.DestroyTexture
		api.CreateTexture = func(r uintptr, format uint32, access, w, h int32) uintptr {
			assertSDLMainThread()
			id := rawCreate(r, format, access, w, h)
			if id != 0 {
				sdlTexAlive.Add(1)
			}
			return id
		}
		api.DestroyTexture = func(id uintptr) {
			if id == 0 {
				return
			}
			assertSDLMainThread()
			rawDestroy(id)
			sdlTexAlive.Add(-1)
		}
		api.SetMainReady()
	})
}

func initSDL(hidden bool) {
	low := slices.Contains(os.Args, "--low-memory") || !slices.Contains(os.Args, "--gpu")
	if err := tryInitSDLMode(hidden, !low); err != nil {
		panic(err.Error())
	}
}

const (
	sdlHintIMEShowUI          = "SDL_IME_SHOW_UI"
	sdlHintIMEInternalEditing = "SDL_IME_INTERNAL_EDITING"
)

var (
	lastTextInputRect rect
	lastTextInputWin  uintptr
	hasTextInputRect  bool
)

// tryInitSDLMode initializes SDL2 in either CPU software mode (useGPU=false)
// or hardware-accelerated mode (useGPU=true: Direct3D11 on Windows, OpenGL on Linux).
func tryInitSDLMode(hidden, useGPU bool) error {
	bindSDL()
	h := sdlHandle
	low := !useGPU
	if !sdlThreadLocked {
		runtime.LockOSThread()
		sdlThreadLocked = true
	}
	unlockOnErr := func() {
		unregisterWakeEvent()
		nativeHitTestActive = false
		sdlWindowLive = false
		if sdlThreadLocked {
			sdlThreadLocked = false
			runtime.UnlockOSThread()
		}
	}
	// Do not pin the Windows system clock to 1 kHz (timeBeginPeriod(1)).
	api.SetHint("SDL_TIMER_RESOLUTION", "0")
	if low {
		api.SetHint("SDL_RENDER_DRIVER", "software")
		api.SetHint("SDL_FRAMEBUFFER_ACCELERATION", "0")
	} else {
		api.SetHint("SDL_RENDER_DRIVER", gpuPreference())
		api.SetHint("SDL_FRAMEBUFFER_ACCELERATION", "1")
	}
	api.SetHint("SDL_RENDER_SCALE_QUALITY", "0")
	api.SetHint("SDL_WINDOWS_DPI_AWARENESS", "permonitorv2")
	// Enable native OS IME candidate UI positioned via SDL_SetTextInputRect while
	// keeping SDL_TEXTEDITING flowing for inline preedit (compatible with Windows
	// Telex/VNI TSF/IMM and Unikey/EVKey synthetic backspace+WM_CHAR injection).
	api.SetHint(sdlHintIMEShowUI, "1")
	api.SetHint(sdlHintIMEInternalEditing, "0")
	if api.Init(0x20) < 0 {
		errMsg := api.GetError()
		unlockOnErr()
		return errors.New(errMsg)
	}
	registerWakeEvent()
	flags := sdlWindowFlagBorderless | sdlWindowFlagAllowHiDPI
	if !live {
		flags |= sdlWindowFlagResizable
	}
	if hidden {
		flags |= sdlWindowFlagHidden
	} else {
		var b rect
		if api.GetDisplayUsableBounds(0, &b) == 0 {
			W = min(W, int(b.W))
			H = min(H, int(b.H))
		}
	}
	if slices.Contains(os.Args, "--compact") && !live {
		W, H = mainWinDefaultW, mainWinDefaultH
	}
	if live {
		W, H = loginWinW, loginWinH
	}
	win = api.CreateWindow("Zalo Go", 0x2fff0000, 0x2fff0000, int32(W), int32(H), flags)
	if win == 0 {
		errMsg := api.GetError()
		api.Quit()
		unlockOnErr()
		return errors.New(errMsg)
	}
	mainWinID = 0
	if api.GetWindowID != nil {
		mainWinID = api.GetWindowID(win)
	}
	setWindowIcon()
	if live {
		applyLoginWindowConstraints()
	} else {
		applyMainWindowConstraints()
	}
	installWindowHitTest()
	if low {
		renderer = api.CreateRenderer(win, -1, 1)
	} else {
		renderer = api.CreateRenderer(win, -1, 2)
	}
	if renderer == 0 {
		errMsg := api.GetError()
		api.DestroyWindow(win)
		win = 0
		api.Quit()
		unlockOnErr()
		if !low && runtime.GOOS == "linux" {
			softwareFallback(errMsg)
		}
		return errors.New(errMsg)
	}
	var info rendererInfo
	if api.GetRendererInfo(renderer, &info) < 0 {
		errMsg := api.GetError()
		api.DestroyRenderer(renderer)
		api.DestroyWindow(win)
		renderer, win = 0, 0
		api.Quit()
		unlockOnErr()
		return errors.New(errMsg)
	}
	accelerated = info.Flags&2 != 0
	if !low && !accelerated {
		api.DestroyRenderer(renderer)
		api.DestroyWindow(win)
		renderer, win = 0, 0
		api.Quit()
		unlockOnErr()
		return errors.New("Hardware rendering unavailable")
	}
	var driver string
	if info.Name != nil {
		driver = goString(info.Name)
	}
	rendererDriver = driver
	fmt.Printf("driver=%s,flags=0x%x,accelerated=%t,os=%s,size=%dx%d\n", driver, info.Flags, info.Flags&2 != 0, runtime.GOOS, W, H)
	if runtime.GOOS == "linux" && driver == "opengl" {
		var getProc func(string) uintptr
		purego.RegisterLibFunc(&getProc, h, "SDL_GL_GetProcAddress")
		if addr := getProc("glGetString"); addr != 0 {
			var glString func(uint32) string
			purego.RegisterFunc(&glString, addr)
			name := glString(0x1f01)
			fmt.Println("GL renderer:", name)
			lower := strings.ToLower(name)
			if strings.Contains(lower, "llvmpipe") || strings.Contains(lower, "softpipe") || strings.Contains(lower, "software rasterizer") || strings.Contains(lower, "swrast") {
				softwareFallback("OpenGL uses software rendering")
			}
		}
	}
	sdlMainGID.Store(currentGoroutineID())
	sdlTexAlive.Store(0)
	sdlWindowLive = true
	windowHidden = hidden
	windowMinimized = false
	windowMaximized = false
	windowFocused = !hidden
	clipStack = clipStack[:0]
	activeClip = rect{}
	hasActiveClip = false
	check(api.SetRenderDrawBlendMode(renderer, 1))
	if !hidden {
		syncWindowDisplayDPI()
	} else if currentDPIScale() != 1.0 {
		applyRendererScale()
	}
	return nil
}

func storageWarning() {
	api.ShowSimpleMessageBox(0x20, "Zalo Go", "Không hoàn tất được thao tác với dữ liệu trên máy. Kiểm tra dung lượng và quyền truy cập.", win)
}

func setTextInputRect(r rect) {
	if (renderer == 0 && win == 0) || api.SetTextInputRect == nil {
		return
	}
	assertSDLMainThread()
	scaled := rr(scalePx(int(r.X)), scalePx(int(r.Y)), max(1, scalePx(int(r.W))), max(1, scalePx(int(r.H))))
	if hasTextInputRect && lastTextInputWin == win && lastTextInputRect == scaled {
		return
	}
	lastTextInputWin = win
	lastTextInputRect = scaled
	hasTextInputRect = true
	api.SetTextInputRect(&scaled)
}

func shutdown() {
	unregisterWakeEvent()
	mainWheel = wheelMotion{}
	nativeHitTestActive = false
	windowInLoginMode = false
	windowMaximized = false
	windowHidden = false
	windowMinimized = false
	windowFocused = true
	sdlWindowLive = false
	activeClip = rect{}
	hasActiveClip = false
	if renderer == 0 && win == 0 {
		destroyAllSubWindows()
		mainWinID = 0
		lastTextInputWin = 0
		clear(textures)
		pages = nil
		clipStack = nil
		sdlMainGID.Store(0)
		if sdlThreadLocked {
			sdlThreadLocked = false
			runtime.UnlockOSThread()
		}
		return
	}
	assertSDLMainThread()
	drainSDLQueue()
	dismissSheet()
	closePhoto()
	destroyAllSubWindows()
	for k, tx := range textures {
		if tx != nil && !tx.packed && tx.id != 0 {
			destroyTexture(tx.id)
		}
		delete(textures, k)
	}
	for _, p := range pages {
		if p.id != 0 {
			destroyTexture(p.id)
		}
	}
	if renderer != 0 {
		api.DestroyRenderer(renderer)
		renderer = 0
	}
	if win != 0 {
		api.DestroyWindow(win)
		win = 0
	}
	mainWinID = 0
	api.Quit()
	clear(textures)
	pages = nil
	clipStack = nil
	clear(rasterFaces)
	clear(extraRasterFaces)
	glyphMask, glyphPixels = image.Alpha{}, image.NRGBA{}
	accelerated = false
	rendererDriver = ""
	dpiScale = 1.0
	frame = 0
	lastTextInputRect = rect{}
	lastTextInputWin = 0
	hasTextInputRect = false
	sdlMainGID.Store(0)
	if sdlThreadLocked {
		sdlThreadLocked = false
		runtime.UnlockOSThread()
	}
}

func snap(path string) {
	assertSDLMainThread()
	ow, oh := int32(W), int32(H)
	if api.GetRendererOutputSize != nil {
		var rw, rh int32
		if api.GetRendererOutputSize(renderer, &rw, &rh) == 0 && rw > 0 && rh > 0 {
			ow, oh = rw, rh
		}
	}
	pix := image.NewRGBA(image.Rect(0, 0, int(ow), int(oh)))
	check(api.RenderReadPixels(renderer, nil, rgba32, &pix.Pix[0], int32(pix.Stride)))
	f, e := os.Create(path)
	must(e)
	must(png.Encode(f, pix))
	must(f.Close())
}

func goString(p *byte) string {
	var b []byte
	for i := 0; i < 128; i++ {
		v := *(*byte)(unsafe.Add(unsafe.Pointer(p), i))
		if v == 0 {
			break
		}
		b = append(b, v)
	}
	return string(b)
}
