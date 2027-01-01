//go:build windows

package main

import (
	"context"
	"errors"
	"image"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modUser32  = windows.NewLazySystemDLL("user32.dll")
	modGDI32   = windows.NewLazySystemDLL("gdi32.dll")
	modShell32 = windows.NewLazySystemDLL("shell32.dll")
	modShcore  = windows.NewLazySystemDLL("shcore.dll")
	modKern32  = windows.NewLazySystemDLL("kernel32.dll")

	procRegisterClassExW       = modUser32.NewProc("RegisterClassExW")
	procUnregisterClassW       = modUser32.NewProc("UnregisterClassW")
	procCreateWindowExW        = modUser32.NewProc("CreateWindowExW")
	procDestroyWindow          = modUser32.NewProc("DestroyWindow")
	procDefWindowProcW         = modUser32.NewProc("DefWindowProcW")
	procGetMessageW            = modUser32.NewProc("GetMessageW")
	procTranslateMessage       = modUser32.NewProc("TranslateMessage")
	procDispatchMessageW       = modUser32.NewProc("DispatchMessageW")
	procPostMessageW           = modUser32.NewProc("PostMessageW")
	procPostQuitMessage        = modUser32.NewProc("PostQuitMessage")
	procShowWindow             = modUser32.NewProc("ShowWindow")
	procSetWindowPos           = modUser32.NewProc("SetWindowPos")
	procUpdateLayeredWindow    = modUser32.NewProc("UpdateLayeredWindow")
	procSetTimer               = modUser32.NewProc("SetTimer")
	procKillTimer              = modUser32.NewProc("KillTimer")
	procTrackMouseEvent        = modUser32.NewProc("TrackMouseEvent")
	procLoadCursorW            = modUser32.NewProc("LoadCursorW")
	procMonitorFromPoint       = modUser32.NewProc("MonitorFromPoint")
	procGetMonitorInfoW        = modUser32.NewProc("GetMonitorInfoW")
	procGetDpiForWindow        = modUser32.NewProc("GetDpiForWindow")
	procGetCursorPos           = modUser32.NewProc("GetCursorPos")
	procSetForegroundWindow    = modUser32.NewProc("SetForegroundWindow")
	procAllowSetForegroundWin  = modUser32.NewProc("AllowSetForegroundWindow")
	procRegisterWindowMessageW = modUser32.NewProc("RegisterWindowMessageW")
	procCreatePopupMenu        = modUser32.NewProc("CreatePopupMenu")
	procAppendMenuW            = modUser32.NewProc("AppendMenuW")
	procTrackPopupMenuEx       = modUser32.NewProc("TrackPopupMenuEx")
	procDestroyMenu            = modUser32.NewProc("DestroyMenu")
	procCreateIconIndirect     = modUser32.NewProc("CreateIconIndirect")
	procDestroyIcon            = modUser32.NewProc("DestroyIcon")
	procEnumWindows            = modUser32.NewProc("EnumWindows")
	procGetWindowThreadProcID  = modUser32.NewProc("GetWindowThreadProcessId")
	procGetClassNameW          = modUser32.NewProc("GetClassNameW")
	procIsWindowVisible        = modUser32.NewProc("IsWindowVisible")
	procIsIconic               = modUser32.NewProc("IsIconic")

	procCreateCompatibleDC = modGDI32.NewProc("CreateCompatibleDC")
	procDeleteDC           = modGDI32.NewProc("DeleteDC")
	procCreateDIBSection   = modGDI32.NewProc("CreateDIBSection")
	procCreateBitmap       = modGDI32.NewProc("CreateBitmap")
	procSelectObject       = modGDI32.NewProc("SelectObject")
	procDeleteObject       = modGDI32.NewProc("DeleteObject")

	procShellNotifyIconW = modShell32.NewProc("Shell_NotifyIconW")
	procGetDpiForMonitor = modShcore.NewProc("GetDpiForMonitor")
	procGetModuleHandleW = modKern32.NewProc("GetModuleHandleW")
)

const (
	winWSExTopmost    = 0x00000008
	winWSExToolWindow = 0x00000080
	winWSExLayered    = 0x00080000
	winWSExNoActivate = 0x08000000
	winWSPopup        = 0x80000000

	winSWHide    = 0
	winSWRestore = 9

	winSWPNoActivate = 0x0010
	winSWPShowWindow = 0x0040
	winHWNDTopmost   = ^uintptr(0) // (HWND)-1

	winULWAlpha   = 0x00000002
	winACSrcOver  = 0x00
	winACSrcAlpha = 0x01

	winWMNull          = 0x0000
	winWMDestroy       = 0x0002
	winWMSettingChange = 0x001A
	winWMMouseActivate = 0x0021
	winWMDisplayChange = 0x007E
	winWMTimer         = 0x0113
	winWMMouseMove     = 0x0200
	winWMLButtonUp     = 0x0202
	winWMLButtonDblClk = 0x0203
	winWMRButtonUp     = 0x0205
	winWMContextMenu   = 0x007B
	winWMMouseLeave    = 0x02A3

	winMANoActivate = 3
	winTMELeave     = 0x00000002
	winIDCHand      = 32649

	winMonitorDefaultPrimary = 1
	winMDTEffectiveDPI       = 0

	winWMApp             = 0x8000
	winWMAppShowNotif    = winWMApp + 1
	winWMAppHideNotif    = winWMApp + 2
	winWMAppAvatarNotif  = winWMApp + 3
	winWMAppTrayCallback = winWMApp + 10
	winWMAppTrayUpdate   = winWMApp + 11
	winWMAppTrayAdd      = winWMApp + 12
	winWMAppTrayRemove   = winWMApp + 13
	winWMAppShutdown     = winWMApp + 20

	winPopupTimerID = 1
)

type winPoint struct {
	X, Y int32
}

type winSize struct {
	CX, CY int32
}

type winRect struct {
	Left, Top, Right, Bottom int32
}

type winBlendFunction struct {
	BlendOp             byte
	BlendFlags          byte
	SourceConstantAlpha byte
	AlphaFormat         byte
}

type winMonitorInfo struct {
	cbSize    uint32
	rcMonitor winRect
	rcWork    winRect
	dwFlags   uint32
}

type winBitmapInfoHeader struct {
	biSize          uint32
	biWidth         int32
	biHeight        int32
	biPlanes        uint16
	biBitCount      uint16
	biCompression   uint32
	biSizeImage     uint32
	biXPelsPerMeter int32
	biYPelsPerMeter int32
	biClrUsed       uint32
	biClrImportant  uint32
}

type winBitmapInfo struct {
	bmiHeader winBitmapInfoHeader
	bmiColors [1]uint32
}

type winWndClassExW struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     uintptr
	hIcon         uintptr
	hCursor       uintptr
	hbrBackground uintptr
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       uintptr
}

type winTrackMouseEvent struct {
	cbSize      uint32
	dwFlags     uint32
	hwndTrack   uintptr
	dwHoverTime uint32
}

type winMsg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      winPoint
}

func supportsVersionedNotifications() bool {
	return windows.RtlGetVersion().MajorVersion >= 10
}

type winPopupPayload struct {
	seq          uint64
	id           string
	spec         notifRenderSpec
	dismissAfter time.Duration
}

type winPopupAvatarPayload struct {
	id string
	im *image.NRGBA
}

// winShellHost runs ONE dedicated Win32 UI goroutine (runtime.LockOSThread +
// kernel-blocked GetMessageW = 0.00% idle CPU) hosting BOTH the singleton
// bottom-right layered notification popup and the Shell_NotifyIconW system tray.
type winShellHost struct {
	mu        sync.Mutex
	refs      int
	readyDone chan struct{}
	readyErr  error
	done      chan struct{}

	popupHwnd uintptr
	trayHwnd  uintptr
	hInst     uintptr

	// Submissions up to hideSeq are protected by popupMu. The visible
	// sequence and bitmap below it belong to the Win32 UI thread.
	popupMu       sync.Mutex
	popupSeq      uint64
	pendingPopup  *winPopupPayload
	pendingAvatar *winPopupAvatarPayload
	dispatchedID  string
	hideSeq       uint64
	activeSeq     uint64
	activeID      string
	activeSpec    notifRenderSpec
	activeMetrics notifMetrics
	timer         notifPopupTimer
	trackingLeave bool
	closeHovered  bool

	// Reusable GDI DIBSection surface (owned strictly by Win32 UI thread).
	memDC   uintptr
	dibBmp  uintptr
	oldBmp  uintptr
	dibBits []byte
	dibW    int
	dibH    int

	// System tray state (shared via trayMu, applied on Win32 UI thread).
	trayMu          sync.Mutex
	trayRegistered  bool
	trayCallback    func(trayAction)
	trayState       trayState
	trayMsgCreated  uint32
	trayIconNormal  uintptr
	trayIconUnread  uintptr
	trayShowingIcon uintptr
	captureKeys     winScreenshotKeys
}

var (
	winHostMu         sync.Mutex
	activeWinHost     *winShellHost
	winHostClassOnce  sync.Once
	winHostPopupCB    uintptr
	winHostTrayCB     uintptr
	winHostEnumCB     uintptr
	winHostFoundMain  atomic.Uintptr
	winHostClassPopup = "ZaloGoNotifPopup"
	winHostClassTray  = "ZaloGoTrayHost"
)

func getCurrentWinHost() *winShellHost {
	winHostMu.Lock()
	h := activeWinHost
	winHostMu.Unlock()
	return h
}

func acquireWinShellHost() (*winShellHost, error) {
	winHostMu.Lock()
	if activeWinHost != nil {
		h := activeWinHost
		h.refs++
		readyDone := h.readyDone
		winHostMu.Unlock()
		<-readyDone
		if h.readyErr != nil {
			winHostMu.Lock()
			if activeWinHost == h {
				h.refs--
				if h.refs <= 0 {
					activeWinHost = nil
				}
			}
			winHostMu.Unlock()
			return nil, h.readyErr
		}
		return h, nil
	}
	h := &winShellHost{
		readyDone: make(chan struct{}),
		done:      make(chan struct{}),
		refs:      1,
	}
	activeWinHost = h
	winHostMu.Unlock()

	go h.runLoop()
	<-h.readyDone
	if h.readyErr != nil {
		winHostMu.Lock()
		if activeWinHost == h {
			h.refs--
			if h.refs <= 0 {
				activeWinHost = nil
			}
		}
		winHostMu.Unlock()
		return nil, h.readyErr
	}
	return h, nil
}

func releaseWinShellHost(h *winShellHost) {
	if h == nil {
		return
	}
	<-h.readyDone
	winHostMu.Lock()
	if activeWinHost != h {
		winHostMu.Unlock()
		return
	}
	h.refs--
	if h.refs > 0 {
		winHostMu.Unlock()
		return
	}
	activeWinHost = nil
	trayHwnd := h.trayHwnd
	popupHwnd := h.popupHwnd
	winHostMu.Unlock()

	if trayHwnd != 0 {
		_, _, _ = procPostMessageW.Call(trayHwnd, winWMAppShutdown, 0, 0)
	} else if popupHwnd != 0 {
		_, _, _ = procPostMessageW.Call(popupHwnd, winWMAppShutdown, 0, 0)
	}
	select {
	case <-h.done:
	case <-time.After(2 * time.Second):
	}
}

func initWinHostCallbacks() {
	winHostClassOnce.Do(func() {
		winHostPopupCB = syscall.NewCallback(winPopupWndProc)
		winHostTrayCB = syscall.NewCallback(winTrayWndProc)
		winHostEnumCB = syscall.NewCallback(winEnumMainWindowProc)
	})
}

func (h *winShellHost) runLoop() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(h.done)

	initWinHostCallbacks()
	hInst, _, _ := procGetModuleHandleW.Call(0)
	h.hInst = hInst

	taskbarMsgName, _ := syscall.UTF16PtrFromString("TaskbarCreated")
	msgID, _, _ := procRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(taskbarMsgName)))
	h.trayMsgCreated = uint32(msgID)

	popupClassPtr, _ := syscall.UTF16PtrFromString(winHostClassPopup)
	handCursor, _, _ := procLoadCursorW.Call(0, winIDCHand)
	popupWC := winWndClassExW{
		cbSize:        uint32(unsafe.Sizeof(winWndClassExW{})),
		lpfnWndProc:   winHostPopupCB,
		hInstance:     hInst,
		hCursor:       handCursor,
		lpszClassName: popupClassPtr,
	}
	_, _, _ = procRegisterClassExW.Call(uintptr(unsafe.Pointer(&popupWC)))

	trayClassPtr, _ := syscall.UTF16PtrFromString(winHostClassTray)
	trayWC := winWndClassExW{
		cbSize:        uint32(unsafe.Sizeof(winWndClassExW{})),
		lpfnWndProc:   winHostTrayCB,
		hInstance:     hInst,
		lpszClassName: trayClassPtr,
	}
	_, _, _ = procRegisterClassExW.Call(uintptr(unsafe.Pointer(&trayWC)))

	// Unowned WS_POPUP with WS_EX_LAYERED | WS_EX_TOPMOST | WS_EX_TOOLWINDOW | WS_EX_NOACTIVATE.
	emptyTitle, _ := syscall.UTF16PtrFromString("")
	popupExStyle := uintptr(winWSExTopmost | winWSExToolWindow | winWSExLayered | winWSExNoActivate)
	popupHwnd, _, errPopup := procCreateWindowExW.Call(
		popupExStyle,
		uintptr(unsafe.Pointer(popupClassPtr)),
		uintptr(unsafe.Pointer(emptyTitle)),
		winWSPopup,
		0, 0, 1, 1,
		0, 0, hInst, 0,
	)
	if popupHwnd == 0 {
		h.readyErr = errors.New("CreateWindowExW popup failed: " + errPopup.Error())
		close(h.readyDone)
		return
	}

	// Top-level hidden window (NOT HWND_MESSAGE) so explorer WM_TASKBARCREATED reaches us.
	trayTitle, _ := syscall.UTF16PtrFromString("Zalo Tray")
	trayHwnd, _, errTray := procCreateWindowExW.Call(
		winWSExToolWindow,
		uintptr(unsafe.Pointer(trayClassPtr)),
		uintptr(unsafe.Pointer(trayTitle)),
		winWSPopup,
		0, 0, 0, 0,
		0, 0, hInst, 0,
	)
	if trayHwnd == 0 {
		_, _, _ = procDestroyWindow.Call(popupHwnd)
		h.readyErr = errors.New("CreateWindowExW tray failed: " + errTray.Error())
		close(h.readyDone)
		return
	}

	h.popupHwnd = popupHwnd
	h.trayHwnd = trayHwnd
	h.captureKeys.init(trayHwnd)
	h.initTrayIcons()
	close(h.readyDone)

	var msg winMsg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		r := int32(ret)
		if r <= 0 {
			break
		}
		_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}

	h.captureKeys.release()
	h.removeTrayIconLocked()
	h.destroyTrayIcons()
	h.destroyPopupSurface()
	if h.popupHwnd != 0 {
		_, _, _ = procDestroyWindow.Call(h.popupHwnd)
		h.popupHwnd = 0
	}
	if h.trayHwnd != 0 {
		_, _, _ = procDestroyWindow.Call(h.trayHwnd)
		h.trayHwnd = 0
	}
	_, _, _ = procUnregisterClassW.Call(uintptr(unsafe.Pointer(popupClassPtr)), hInst)
	_, _, _ = procUnregisterClassW.Call(uintptr(unsafe.Pointer(trayClassPtr)), hInst)
}

func (h *winShellHost) ensurePopupSurface(w, hgt int) bool {
	if w <= 0 || hgt <= 0 {
		return false
	}
	if h.memDC != 0 && h.dibBmp != 0 && h.dibW == w && h.dibH == hgt && len(h.dibBits) == w*hgt*4 {
		return true
	}
	h.destroyPopupSurface()
	dc, _, _ := procCreateCompatibleDC.Call(0)
	if dc == 0 {
		return false
	}
	var bi winBitmapInfo
	bi.bmiHeader.biSize = uint32(unsafe.Sizeof(bi.bmiHeader))
	bi.bmiHeader.biWidth = int32(w)
	bi.bmiHeader.biHeight = -int32(hgt) // top-down DIB
	bi.bmiHeader.biPlanes = 1
	bi.bmiHeader.biBitCount = 32
	bi.bmiHeader.biCompression = 0 // BI_RGB

	var bitsPtr unsafe.Pointer
	bmp, _, _ := procCreateDIBSection.Call(dc, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bitsPtr)), 0, 0)
	if bmp == 0 || bitsPtr == nil {
		if bmp != 0 {
			_, _, _ = procDeleteObject.Call(bmp)
		}
		_, _, _ = procDeleteDC.Call(dc)
		return false
	}
	old, _, _ := procSelectObject.Call(dc, bmp)
	h.memDC = dc
	h.dibBmp = bmp
	h.oldBmp = old
	h.dibW = w
	h.dibH = hgt
	h.dibBits = unsafe.Slice((*byte)(bitsPtr), w*hgt*4)
	return true
}

func (h *winShellHost) destroyPopupSurface() {
	if len(h.dibBits) > 0 {
		clear(h.dibBits)
		h.dibBits = nil
	}
	if h.memDC != 0 {
		if h.oldBmp != 0 {
			_, _, _ = procSelectObject.Call(h.memDC, h.oldBmp)
			h.oldBmp = 0
		}
		if h.dibBmp != 0 {
			_, _, _ = procDeleteObject.Call(h.dibBmp)
			h.dibBmp = 0
		}
		_, _, _ = procDeleteDC.Call(h.memDC)
		h.memDC = 0
	}
	h.dibW, h.dibH = 0, 0
}

func queryPrimaryWorkAreaAndScale(hwnd uintptr) (winRect, float64) {
	// MonitorFromPoint({0, 0}, MONITOR_DEFAULTTOPRIMARY): on amd64 POINT(0,0) packs to 0.
	hMon, _, _ := procMonitorFromPoint.Call(0, winMonitorDefaultPrimary)
	var mi winMonitorInfo
	mi.cbSize = uint32(unsafe.Sizeof(mi))
	if hMon != 0 {
		_, _, _ = procGetMonitorInfoW.Call(hMon, uintptr(unsafe.Pointer(&mi)))
	}
	if mi.rcWork.Right <= mi.rcWork.Left || mi.rcWork.Bottom <= mi.rcWork.Top {
		mi.rcWork = winRect{Left: 0, Top: 0, Right: 1920, Bottom: 1040}
	}
	dpi := uint32(96)
	if hMon != 0 && procGetDpiForMonitor.Find() == nil {
		var dx, dy uint32
		if hr, _, _ := procGetDpiForMonitor.Call(hMon, winMDTEffectiveDPI, uintptr(unsafe.Pointer(&dx)), uintptr(unsafe.Pointer(&dy))); hr == 0 && dx >= 96 {
			dpi = dx
		}
	}
	if dpi == 96 && hwnd != 0 && procGetDpiForWindow.Find() == nil {
		if d, _, _ := procGetDpiForWindow.Call(hwnd); d >= 96 {
			dpi = uint32(d)
		}
	}
	return mi.rcWork, sanitizeNotifScale(float64(dpi) / 96.0)
}

func computeWinPopupPosition(rcWork winRect, m notifMetrics) (int32, int32) {
	winX := rcWork.Right - int32(m.margin) - int32(m.cardW) - int32(m.padL)
	winY := rcWork.Bottom - int32(m.margin) - int32(m.cardH) - int32(m.padT)
	return winX, winY
}

func (h *winShellHost) commitPopupBitmap(hwnd uintptr, show bool) {
	rcWork, scale := queryPrimaryWorkAreaAndScale(hwnd)
	spec := h.activeSpec
	spec.Scale = scale
	spec.CloseHovered = h.closeHovered
	m := computeNotifMetrics(scale)
	h.activeMetrics = m

	if !h.ensurePopupSurface(m.canvasW, m.canvasH) {
		return
	}
	img := renderNotificationCard(spec)
	rgbaToPremulBGRA(img, h.dibBits)

	winX, winY := computeWinPopupPosition(rcWork, m)
	ptDst := winPoint{X: winX, Y: winY}
	ptSrc := winPoint{X: 0, Y: 0}
	sz := winSize{CX: int32(m.canvasW), CY: int32(m.canvasH)}
	blend := winBlendFunction{
		BlendOp:             winACSrcOver,
		BlendFlags:          0,
		SourceConstantAlpha: 255,
		AlphaFormat:         winACSrcAlpha,
	}
	_, _, _ = procUpdateLayeredWindow.Call(
		hwnd,
		0,
		uintptr(unsafe.Pointer(&ptDst)),
		uintptr(unsafe.Pointer(&sz)),
		h.memDC,
		uintptr(unsafe.Pointer(&ptSrc)),
		0,
		uintptr(unsafe.Pointer(&blend)),
		winULWAlpha,
	)
	if show {
		_, _, _ = procSetWindowPos.Call(
			hwnd,
			winHWNDTopmost,
			uintptr(int(winX)),
			uintptr(int(winY)),
			uintptr(m.canvasW),
			uintptr(m.canvasH),
			winSWPNoActivate|winSWPShowWindow,
		)
	}
}

func (h *winShellHost) hidePopupWindow(hwnd uintptr) {
	_, _, _ = procKillTimer.Call(hwnd, winPopupTimerID)
	h.timer.Hide()
	h.trackingLeave = false
	h.closeHovered = false
	h.activeID = ""
	h.activeSeq = 0
	h.activeSpec = notifRenderSpec{}
	if len(h.dibBits) > 0 {
		clear(h.dibBits)
	}
	_, _, _ = procShowWindow.Call(hwnd, winSWHide)
}

func winEnumMainWindowProc(hwnd, lparam uintptr) uintptr {
	var pid uint32
	_, _, _ = procGetWindowThreadProcID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid != uint32(lparam) {
		return 1
	}
	h := getCurrentWinHost()
	if h != nil && (hwnd == h.popupHwnd || hwnd == h.trayHwnd) {
		return 1
	}
	var cls [64]uint16
	n, _, _ := procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&cls[0])), uintptr(len(cls)))
	if n > 0 {
		name := syscall.UTF16ToString(cls[:n])
		if name == winHostClassPopup || name == winHostClassTray {
			return 1
		}
		if name == "SDL_app" {
			winHostFoundMain.Store(hwnd)
			return 0
		}
	}
	return 1
}

// bringMainWindowToFrontWin32 restores & focuses the SDL main window directly
// during WM_LBUTTONUP (while Windows grants foreground rights to our click).
func bringMainWindowToFrontWin32() {
	pid := windows.GetCurrentProcessId()
	_, _, _ = procAllowSetForegroundWin.Call(uintptr(pid))
	winHostFoundMain.Store(0)
	_, _, _ = procEnumWindows.Call(winHostEnumCB, uintptr(pid))
	mainHwnd := winHostFoundMain.Load()
	if mainHwnd == 0 {
		return
	}
	if vis, _, _ := procIsWindowVisible.Call(mainHwnd); vis != 0 {
		if iconic, _, _ := procIsIconic.Call(mainHwnd); iconic != 0 {
			_, _, _ = procShowWindow.Call(mainHwnd, winSWRestore)
		}
		_, _, _ = procSetForegroundWindow.Call(mainHwnd)
	}
}

func winPopupWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	h := getCurrentWinHost()
	if h == nil {
		ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
		return ret
	}
	switch msg {
	case winWMMouseActivate:
		return winMANoActivate

	case winWMAppShowNotif:
		h.popupMu.Lock()
		p := h.pendingPopup
		h.pendingPopup = nil
		if p != nil && p.seq > h.hideSeq {
			h.dispatchedID = p.id
		}
		hideSeq := h.hideSeq
		h.popupMu.Unlock()
		if p == nil || p.seq <= hideSeq {
			return 0
		}
		h.activeSeq = p.seq
		h.activeID = p.id
		h.activeSpec = p.spec
		h.closeHovered = false
		h.commitPopupBitmap(hwnd, true)
		_, _, _ = procKillTimer.Call(hwnd, winPopupTimerID)
		h.timer.Show(time.Now(), p.dismissAfter)
		if p.dismissAfter > 0 {
			_, _, _ = procSetTimer.Call(hwnd, winPopupTimerID, uintptr(max(1, p.dismissAfter.Milliseconds())), 0)
		}
		return 0

	case winWMAppHideNotif:
		if h.shouldHidePopup() {
			h.hidePopupWindow(hwnd)
		}
		return 0

	case winWMAppAvatarNotif:
		h.popupMu.Lock()
		p := h.pendingAvatar
		h.pendingAvatar = nil
		h.popupMu.Unlock()
		if h.applyPopupAvatar(p) {
			h.commitPopupBitmap(hwnd, false)
		}
		return 0

	case winWMDisplayChange, winWMSettingChange:
		if h.timer.visible && h.activeID != "" {
			h.commitPopupBitmap(hwnd, true)
		}
		return 0

	case winWMMouseMove:
		if !h.timer.visible {
			return 0
		}
		x := int(int16(lParam & 0xFFFF))
		y := int(int16((lParam >> 16) & 0xFFFF))
		if !h.trackingLeave {
			tme := winTrackMouseEvent{
				cbSize:    uint32(unsafe.Sizeof(winTrackMouseEvent{})),
				dwFlags:   winTMELeave,
				hwndTrack: hwnd,
			}
			_, _, _ = procTrackMouseEvent.Call(uintptr(unsafe.Pointer(&tme)))
			h.trackingLeave = true
		}
		inClose := image.Pt(x, y).In(h.activeMetrics.closeHit)
		if inClose != h.closeHovered {
			h.closeHovered = inClose
			h.commitPopupBitmap(hwnd, false)
		}
		return 0

	case winWMMouseLeave:
		h.trackingLeave = false
		if h.closeHovered {
			h.closeHovered = false
			if h.timer.visible {
				h.commitPopupBitmap(hwnd, false)
			}
		}
		return 0

	case winWMLButtonUp:
		if !h.timer.visible {
			return 0
		}
		x := int(int16(lParam & 0xFFFF))
		y := int(int16((lParam >> 16) & 0xFFFF))
		pt := image.Pt(x, y)
		inClose := pt.In(h.activeMetrics.closeHit)
		if !inClose && !pt.In(h.activeMetrics.cardHit) {
			return 0
		}
		clickedID := h.activeID
		h.hidePopupWindow(hwnd)
		if !inClose && clickedID != "" {
			bringMainWindowToFrontWin32()
			desktopOS.queueNotificationClick(clickedID)
			wakeUI()
		}
		return 0

	case winWMTimer:
		if wParam == winPopupTimerID {
			now := time.Now()
			if h.timer.expired(now) {
				h.hidePopupWindow(hwnd)
			} else if remaining := h.timer.remainingMS(now); remaining > 0 {
				_, _, _ = procSetTimer.Call(hwnd, winPopupTimerID, uintptr(remaining), 0)
			}
		}
		return 0

	case winWMAppShutdown:
		h.hidePopupWindow(hwnd)
		_, _, _ = procPostQuitMessage.Call(0)
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
}

// winPopupNotifyDriver implements osNotifyDriver via the dedicated Win32
// layered popup host (< 0.05ms non-blocking Show, 0.00% idle CPU).
type winPopupNotifyDriver struct {
	mu   sync.Mutex
	host *winShellHost
}

func newNativePopupDriver() osNotifyDriver {
	return &winPopupNotifyDriver{}
}

func (d *winPopupNotifyDriver) ensureHost() (*winShellHost, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.host != nil {
		return d.host, nil
	}
	h, err := acquireWinShellHost()
	if err != nil {
		return nil, err
	}
	d.host = h
	return h, nil
}

func (*winPopupNotifyDriver) replacesInPlace() bool { return true }

// Executed on the Win32 thread. Refreshes never resurrect a dismissed popup,
// reset its hover/timer state, or apply an older avatar to a newer message.
func (h *winShellHost) applyPopupAvatar(p *winPopupAvatarPayload) bool {
	if p == nil || p.im == nil || p.im.Bounds().Empty() || !h.timer.visible || h.activeID != p.id {
		return false
	}
	h.activeSpec.Avatar = p.im
	h.activeSpec.AvatarKind = notifAvatarPhoto
	return true
}

func (d *winPopupNotifyDriver) UpdateAvatar(_ context.Context, id string, im *image.NRGBA) bool {
	if id == "" || im == nil || im.Bounds().Empty() {
		return false
	}
	d.mu.Lock()
	h := d.host
	d.mu.Unlock()
	if h == nil {
		return false
	}
	h.popupMu.Lock()
	h.pendingAvatar = &winPopupAvatarPayload{id: id, im: im}
	hwnd := h.popupHwnd
	h.popupMu.Unlock()
	if hwnd == 0 {
		return false
	}
	ok, _, _ := procPostMessageW.Call(hwnd, winWMAppAvatarNotif, 0, 0)
	return ok != 0
}

func (d *winPopupNotifyDriver) Show(_ context.Context, n osNotification) (string, error) {
	h, err := d.ensureHost()
	if err != nil {
		return "", err
	}
	spec := notifRenderSpec{
		Title:       n.Title,
		TitlePrefix: n.TitlePrefix,
		Body:        n.Body,
		LabelColor:  n.LabelColor,
		Avatar:      n.Avatar,
		AvatarKind:  n.AvatarKind,
		AvatarKey:   n.AvatarKey,
		Dark:        n.Dark,
		Scale:       1.0,
	}
	h.popupMu.Lock()
	h.popupSeq++
	seq := h.popupSeq
	h.pendingAvatar = nil
	h.pendingPopup = &winPopupPayload{
		seq:          seq,
		id:           n.ID,
		spec:         spec,
		dismissAfter: n.lifetime(),
	}
	hwnd := h.popupHwnd
	h.popupMu.Unlock()
	if hwnd == 0 {
		return "", errors.New("popup window unavailable")
	}
	_, _, _ = procPostMessageW.Call(hwnd, winWMAppShowNotif, uintptr(seq), 0)
	return n.ID, nil
}

// Win32 can process a queued Show before an older Hide. Only dismiss
// a visible payload covered by the latest targeted cancellation.
func (h *winShellHost) shouldHidePopup() bool {
	h.popupMu.Lock()
	hideSeq := h.hideSeq
	h.popupMu.Unlock()
	return h.activeSeq != 0 && h.activeSeq <= hideSeq
}

func (d *winPopupNotifyDriver) Close(_ context.Context, id string) error {
	d.mu.Lock()
	h := d.host
	d.mu.Unlock()
	if h == nil {
		return nil
	}
	h.popupMu.Lock()
	latest := h.dispatchedID
	if h.pendingPopup != nil {
		latest = h.pendingPopup.id
	}
	if id != "" && id != latest {
		h.popupMu.Unlock()
		return nil
	}
	h.dispatchedID = ""
	h.pendingAvatar = nil
	h.popupSeq++
	h.hideSeq = h.popupSeq
	h.pendingPopup = nil
	hwnd := h.popupHwnd
	h.popupMu.Unlock()
	if hwnd != 0 {
		_, _, _ = procPostMessageW.Call(hwnd, winWMAppHideNotif, 0, 0)
	}
	return nil
}

func (d *winPopupNotifyDriver) shutdown() {
	d.mu.Lock()
	h := d.host
	d.host = nil
	d.mu.Unlock()
	if h != nil {
		releaseWinShellHost(h)
	}
}
