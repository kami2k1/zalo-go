//go:build windows

package desktop

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"math"
	"os/exec"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/sys/windows"
)

const (
	winNIMAdd    = 0x00000000
	winNIMModify = 0x00000001
	winNIMDelete = 0x00000002

	winNIFMessage = 0x00000001
	winNIFIcon    = 0x00000002
	winNIFTip     = 0x00000004

	winMFString    = 0x00000000
	winMFGrayed    = 0x00000001
	winMFSeparator = 0x00000800

	winTPMRightButton = 0x0002
	winTPMNoNotify    = 0x0080
	winTPMReturnCmd   = 0x0100

	winTrayIconUID = 1
)

// Keep the main window, chat popouts and photo viewer under the same stable
// Windows taskbar identity regardless of the launcher or executable directory.
// The shell requires this before the first window is presented.
func init() {
	set := modShell32.NewProc("SetCurrentProcessExplicitAppUserModelID")
	if set.Find() != nil {
		return
	}
	id, _ := windows.UTF16PtrFromString("Kami2k1.ZaloGo")
	set.Call(uintptr(unsafe.Pointer(id)))
	runtime.KeepAlive(id)
}

type winNotifyIconDataW struct {
	cbSize           uint32
	hWnd             uintptr
	uID              uint32
	uFlags           uint32
	uCallbackMessage uint32
	hIcon            uintptr
	szTip            [128]uint16
	dwState          uint32
	dwStateMask      uint32
	szInfo           [256]uint16
	uVersion         uint32
	szInfoTitle      [64]uint16
	dwInfoFlags      uint32
	guidItem         windows.GUID
	hBalloonIcon     uintptr
}

type winIconInfo struct {
	fIcon    int32
	xHotspot uint32
	yHotspot uint32
	hbmMask  uintptr
	hbmColor uintptr
}

func hideExecWindow(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
}

func createHICONFromNRGBA(im *image.NRGBA) uintptr {
	if im == nil {
		return 0
	}
	w, h := im.Bounds().Dx(), im.Bounds().Dy()
	if w <= 0 || h <= 0 {
		return 0
	}
	dc, _, _ := procCreateCompatibleDC.Call(0)
	if dc == 0 {
		return 0
	}
	defer procDeleteDC.Call(dc)

	var bi winBitmapInfo
	bi.bmiHeader.biSize = uint32(unsafe.Sizeof(bi.bmiHeader))
	bi.bmiHeader.biWidth = int32(w)
	bi.bmiHeader.biHeight = -int32(h)
	bi.bmiHeader.biPlanes = 1
	bi.bmiHeader.biBitCount = 32
	bi.bmiHeader.biCompression = 0

	var bitsPtr unsafe.Pointer
	hColor, _, _ := procCreateDIBSection.Call(dc, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bitsPtr)), 0, 0)
	if hColor == 0 || bitsPtr == nil {
		if hColor != 0 {
			_, _, _ = procDeleteObject.Call(hColor)
		}
		return 0
	}
	defer procDeleteObject.Call(hColor)

	dst := unsafe.Slice((*byte)(bitsPtr), w*h*4)
	for y := 0; y < h; y++ {
		sRow := im.Pix[y*im.Stride : y*im.Stride+w*4]
		dRow := dst[y*w*4 : (y+1)*w*4]
		for x := 0; x < w*4; x += 4 {
			dRow[x] = sRow[x+2]   // B
			dRow[x+1] = sRow[x+1] // G
			dRow[x+2] = sRow[x]   // R
			dRow[x+3] = sRow[x+3] // A
		}
	}

	hMask, _, _ := procCreateBitmap.Call(uintptr(w), uintptr(h), 1, 1, 0)
	if hMask == 0 {
		return 0
	}
	defer procDeleteObject.Call(hMask)

	ii := winIconInfo{
		fIcon:    1,
		hbmMask:  hMask,
		hbmColor: hColor,
	}
	hIcon, _, _ := procCreateIconIndirect.Call(uintptr(unsafe.Pointer(&ii)))
	return hIcon
}

func loadTrayAppIconImages() (normal *image.NRGBA, unread *image.NRGBA) {
	const dim = 32
	base := image.NewNRGBA(image.Rect(0, 0, dim, dim))
	if raw, err := files.ReadFile("assets/app.png"); err == nil && len(raw) > 0 {
		if src, err := png.Decode(bytes.NewReader(raw)); err == nil {
			xdraw.BiLinear.Scale(base, base.Bounds(), src, src.Bounds(), xdraw.Src, nil)
		}
	}
	// Clone and draw crisp Zalo PC unread red-dot overlay in top-right corner.
	dot := image.NewNRGBA(image.Rect(0, 0, dim, dim))
	copy(dot.Pix, base.Pix)
	cx, cy := float64(dim)-7.5, 7.5
	outerR := 6.8
	innerR := 5.2
	for y := 0; y < dim; y++ {
		for x := 0; x < dim; x++ {
			d := math.Hypot(float64(x)+0.5-cx, float64(y)+0.5-cy)
			if d > outerR+0.8 {
				continue
			}
			off := y*dot.Stride + x*4
			if cov := clamp01(outerR + 0.5 - d); cov > 0 {
				blendNRGBAOver(dot.Pix[off:off+4], 0xff, 0xff, 0xff, uint8(math.Round(cov*255.0)))
			}
			if cov := clamp01(innerR + 0.5 - d); cov > 0 {
				blendNRGBAOver(dot.Pix[off:off+4], 0xd5, 0x34, 0x34, uint8(math.Round(cov*255.0)))
			}
		}
	}
	return base, dot
}

func (h *winShellHost) initTrayIcons() {
	normalImg, unreadImg := loadTrayAppIconImages()
	h.trayIconNormal = createHICONFromNRGBA(normalImg)
	h.trayIconUnread = createHICONFromNRGBA(unreadImg)
	h.trayShowingIcon = h.trayIconNormal
}

func (h *winShellHost) destroyTrayIcons() {
	if h.trayIconNormal != 0 {
		_, _, _ = procDestroyIcon.Call(h.trayIconNormal)
		h.trayIconNormal = 0
	}
	if h.trayIconUnread != 0 {
		_, _, _ = procDestroyIcon.Call(h.trayIconUnread)
		h.trayIconUnread = 0
	}
	h.trayShowingIcon = 0
}

func (h *winShellHost) fillNotifyIconData(st trayState) winNotifyIconDataW {
	var nid winNotifyIconDataW
	nid.cbSize = uint32(unsafe.Sizeof(nid))
	nid.hWnd = h.trayHwnd
	nid.uID = winTrayIconUID
	nid.uFlags = winNIFMessage | winNIFIcon | winNIFTip
	nid.uCallbackMessage = winWMAppTrayCallback

	icon := h.trayIconNormal
	if st.BadgeCount > 0 && !st.Locked && h.trayIconUnread != 0 {
		icon = h.trayIconUnread
	}
	nid.hIcon = icon
	h.trayShowingIcon = icon

	tip := st.Tooltip
	if tip == "" {
		tip = "Zalo"
	}
	if utf16, err := syscall.UTF16FromString(tip); err == nil {
		n := min(len(utf16), len(nid.szTip)-1)
		copy(nid.szTip[:n], utf16[:n])
		nid.szTip[n] = 0
	}
	return nid
}

func notifyTrayIcon(op uintptr, nid *winNotifyIconDataW) bool {
	ok, _, _ := procShellNotifyIconW.Call(op, uintptr(unsafe.Pointer(nid)))
	return ok != 0
}

// An accepted PostMessage is not proof that Explorer created the icon.
// Only the shell thread calls Shell_NotifyIconW. SDL observes the result
// atomically, including a failed re-registration after TaskbarCreated.
func (h *winShellHost) setTrayReady(ready bool) {
	if h.trayRegistered.Swap(ready) && !ready {
		wakeUI()
	}
}

func (h *winShellHost) syncTrayIcon(notify func(uintptr, *winNotifyIconDataW) bool, recreate bool) {
	h.trayMu.Lock()
	st, wanted := h.trayState, h.trayCallback != nil
	h.trayMu.Unlock()
	if !wanted {
		return
	}
	if h.trayHwnd == 0 {
		h.setTrayReady(false)
		return
	}
	nid := h.fillNotifyIconData(st)
	if nid.hIcon == 0 {
		h.setTrayReady(false)
		return
	}
	ok := !recreate && h.trayRegistered.Load() && notify(winNIMModify, &nid)
	if !ok {
		ok = notify(winNIMAdd, &nid)
	}
	h.setTrayReady(ok)
}

func (h *winShellHost) removeTrayIconLocked() {
	if h.trayHwnd == 0 || !h.trayRegistered.Load() {
		return
	}
	var nid winNotifyIconDataW
	nid.cbSize = uint32(unsafe.Sizeof(nid))
	nid.hWnd = h.trayHwnd
	nid.uID = winTrayIconUID
	notifyTrayIcon(winNIMDelete, &nid)
	h.setTrayReady(false)
}

func (h *winShellHost) showTrayContextMenu(hwnd uintptr) {
	h.trayMu.Lock()
	menuItems := append([]trayMenuItem(nil), h.trayState.Menu...)
	cb := h.trayCallback
	h.trayMu.Unlock()
	if len(menuItems) == 0 {
		menuItems = []trayMenuItem{
			{ID: trayActionOpen, Label: "Mở Zalo", Enabled: true},
			{ID: trayActionHide, Label: "Ẩn xuống khay hệ thống", Enabled: true},
			{ID: trayActionQuit, Label: "Thoát", Enabled: true},
		}
	}

	hMenu, _, _ := procCreatePopupMenu.Call()
	if hMenu == 0 {
		return
	}
	defer procDestroyMenu.Call(hMenu)

	cmdToAction := make(map[uint32]trayAction, len(menuItems))
	for i, item := range menuItems {
		if item.ID == trayActionQuit && i > 0 {
			_, _, _ = procAppendMenuW.Call(hMenu, winMFSeparator, 0, 0)
		}
		cmdID := uint32(i + 1)
		cmdToAction[cmdID] = item.ID
		flags := uintptr(winMFString)
		if !item.Enabled {
			flags |= winMFGrayed
		}
		labelPtr, _ := syscall.UTF16PtrFromString(item.Label)
		_, _, _ = procAppendMenuW.Call(hMenu, flags, uintptr(cmdID), uintptr(unsafe.Pointer(labelPtr)))
	}

	var pt winPoint
	_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	_, _, _ = procSetForegroundWindow.Call(hwnd)
	cmd, _, _ := procTrackPopupMenuEx.Call(
		hMenu,
		winTPMRightButton|winTPMReturnCmd|winTPMNoNotify,
		uintptr(int(pt.X)),
		uintptr(int(pt.Y)),
		hwnd,
		0,
	)
	_, _, _ = procPostMessageW.Call(hwnd, winWMNull, 0, 0)
	if act, ok := cmdToAction[uint32(cmd)]; ok && cb != nil {
		if act == trayActionOpen {
			allowSDLForeground()
		}
		cb(act)
		wakeUI()
	}
}

func winTrayWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	// The last owner detaches activeWinHost before requesting shutdown.
	// PostQuitMessage must still run on the thread that owns this HWND.
	if msg == winWMAppShutdown {
		_, _, _ = procPostQuitMessage.Call(0)
		return 0
	}
	h := getCurrentWinHost()
	if h == nil || h.trayHwnd != hwnd {
		ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
		return ret
	}
	if h.trayMsgCreated != 0 && msg == h.trayMsgCreated {
		h.syncTrayIcon(notifyTrayIcon, true)
		return 0
	}
	switch msg {
	case winWMAppScreenshotKeys:
		h.captureKeys.drain()
		return 0
	case winWMHotkey:
		h.captureKeys.press(wParam, lParam)
		return 0
	case winWMAppTrayAdd, winWMAppTrayUpdate:
		h.syncTrayIcon(notifyTrayIcon, false)
		return 0
	case winWMAppTrayRemove:
		h.removeTrayIconLocked()
		return 0
	case winWMAppTrayCallback:
		ev := uint32(lParam & 0xFFFF)
		switch ev {
		case winWMLButtonUp, winWMLButtonDblClk:
			h.trayMu.Lock()
			cb := h.trayCallback
			h.trayMu.Unlock()
			if cb != nil {
				allowSDLForeground()
				cb(trayActionOpen)
				wakeUI()
			}
		case winWMRButtonUp, winWMContextMenu:
			h.showTrayContextMenu(hwnd)
		}
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
}

// winTrayBackend implements trayBackend via Shell_NotifyIconW on the shared
// Win32 UI thread created by winShellHost.
type winTrayBackend struct {
	mu   sync.Mutex
	host *winShellHost
}

func newNativeTray() trayBackend {
	return &winTrayBackend{}
}

func (b *winTrayBackend) Start(onAction func(trayAction)) error {
	h, err := acquireWinShellHost()
	if err != nil {
		return err
	}
	b.mu.Lock()
	b.host = h
	b.mu.Unlock()

	h.trayMu.Lock()
	h.trayCallback = onAction
	if h.trayState.Tooltip == "" {
		h.trayState = trayState{
			Tooltip: "Zalo",
			Menu: []trayMenuItem{
				{ID: trayActionOpen, Label: "Mở Zalo", Enabled: true},
				{ID: trayActionHide, Label: "Ẩn xuống khay hệ thống", Enabled: true},
				{ID: trayActionQuit, Label: "Thoát", Enabled: true},
			},
		}
	}
	hwnd := h.trayHwnd
	h.trayMu.Unlock()

	if hwnd != 0 {
		if ok, _, _ := procPostMessageW.Call(hwnd, winWMAppTrayAdd, 0, 0); ok != 0 {
			return nil
		}
	}
	_ = b.Close()
	return errors.New("could not queue tray registration")
}

func (b *winTrayBackend) Ready() bool {
	b.mu.Lock()
	h := b.host
	b.mu.Unlock()
	return h != nil && h.trayRegistered.Load()
}

func (b *winTrayBackend) Update(state trayState) error {
	b.mu.Lock()
	h := b.host
	b.mu.Unlock()
	if h == nil {
		return nil
	}
	h.trayMu.Lock()
	h.trayState = state
	hwnd := h.trayHwnd
	h.trayMu.Unlock()
	if hwnd != 0 {
		_, _, _ = procPostMessageW.Call(hwnd, winWMAppTrayUpdate, 0, 0)
	}
	return nil
}

func (b *winTrayBackend) Close() error {
	b.mu.Lock()
	h := b.host
	b.host = nil
	b.mu.Unlock()
	if h == nil {
		return nil
	}
	h.trayMu.Lock()
	h.trayCallback = nil
	hwnd := h.trayHwnd
	h.trayMu.Unlock()
	if hwnd != 0 {
		_, _, _ = procPostMessageW.Call(hwnd, winWMAppTrayRemove, 0, 0)
	}
	releaseWinShellHost(h)
	return nil
}
