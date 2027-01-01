package desktop

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"unsafe"
)

var (
	kernel32TIDOnce sync.Once
	kernel32TIDProc uintptr
	testSDLRuntime  string // set only by the Windows test harness
)

func currentOSThreadID() int64 {
	kernel32TIDOnce.Do(func() {
		if dll, err := syscall.LoadDLL("kernel32.dll"); err == nil {
			if proc, err := dll.FindProc("GetCurrentThreadId"); err == nil {
				kernel32TIDProc = proc.Addr()
			}
		}
	})
	if kernel32TIDProc == 0 {
		return 0
	}
	v, _, _ := syscall.SyscallN(kernel32TIDProc)
	return int64(uint32(v))
}

func library() uintptr {
	p, e := os.Executable()
	must(e)
	dllPath := filepath.Join(filepath.Dir(p), "SDL2.dll")
	if testSDLRuntime != "" {
		dllPath = testSDLRuntime
	}
	h, e := syscall.LoadLibrary(dllPath)
	if e != nil {
		must(fmt.Errorf("load %s: %w", dllPath, e))
	}
	return uintptr(h)
}
func gpuPreference() string          { return "direct3d11" }
func softwareFallback(reason string) { panic(reason) }

// Keep frequently issued drawing, window-query, and event-loop calls off the
// purego reflection path using direct syscall.SyscallN dispatch.
func bindDraw(h uintptr) {
	proc := func(name string) uintptr {
		f, e := syscall.GetProcAddress(syscall.Handle(h), "SDL_"+name)
		must(e)
		return f
	}
	copyRect := proc("RenderCopy")
	modColor := proc("SetTextureColorMod")
	modAlpha := proc("SetTextureAlphaMod")
	fillRect := proc("RenderFillRect")
	drawColor := proc("SetRenderDrawColor")
	setClip := proc("RenderSetClipRect")
	renderClear := proc("RenderClear")
	renderPresent := proc("RenderPresent")
	waitEventTimeout := proc("WaitEventTimeout")
	waitEvent := proc("WaitEvent")
	pollEvent := proc("PollEvent")
	pushEvent := proc("PushEvent")
	getWinFlags := proc("GetWindowFlags")
	getGlobalMouse := proc("GetGlobalMouseState")
	getWinPos := proc("GetWindowPosition")
	getWinID := proc("GetWindowID")
	showWin := proc("ShowWindow")
	hideWin := proc("HideWindow")
	raiseWin := proc("RaiseWindow")
	alwaysOnTop, _ := syscall.GetProcAddress(syscall.Handle(h), "SDL_SetWindowAlwaysOnTop")

	api.RenderCopy = func(r, t uintptr, src, dst *rect) int32 {
		v, _, _ := syscall.SyscallN(copyRect, r, t, uintptr(unsafe.Pointer(src)), uintptr(unsafe.Pointer(dst)))
		return int32(v)
	}
	api.SetTextureColorMod = func(t uintptr, r, g, b uint8) int32 {
		v, _, _ := syscall.SyscallN(modColor, t, uintptr(r), uintptr(g), uintptr(b))
		return int32(v)
	}
	api.SetTextureAlphaMod = func(t uintptr, a uint8) int32 {
		v, _, _ := syscall.SyscallN(modAlpha, t, uintptr(a))
		return int32(v)
	}
	api.RenderFillRect = func(r uintptr, dst *rect) int32 {
		v, _, _ := syscall.SyscallN(fillRect, r, uintptr(unsafe.Pointer(dst)))
		return int32(v)
	}
	api.SetRenderDrawColor = func(r uintptr, cr, cg, cb, ca uint8) int32 {
		v, _, _ := syscall.SyscallN(drawColor, r, uintptr(cr), uintptr(cg), uintptr(cb), uintptr(ca))
		return int32(v)
	}
	api.RenderSetClipRect = func(r uintptr, clip *rect) int32 {
		v, _, _ := syscall.SyscallN(setClip, r, uintptr(unsafe.Pointer(clip)))
		return int32(v)
	}
	api.RenderClear = func(r uintptr) int32 {
		v, _, _ := syscall.SyscallN(renderClear, r)
		return int32(v)
	}
	api.RenderPresent = func(r uintptr) {
		_, _, _ = syscall.SyscallN(renderPresent, r)
	}
	api.WaitEventTimeout = func(ev *[64]byte, timeout int32) int32 {
		v, _, _ := syscall.SyscallN(waitEventTimeout, uintptr(unsafe.Pointer(ev)), uintptr(uint32(timeout)))
		return int32(v)
	}
	api.WaitEvent = func(ev *[64]byte) int32 {
		v, _, _ := syscall.SyscallN(waitEvent, uintptr(unsafe.Pointer(ev)))
		return int32(v)
	}
	api.PollEvent = func(ev *[64]byte) int32 {
		v, _, _ := syscall.SyscallN(pollEvent, uintptr(unsafe.Pointer(ev)))
		return int32(v)
	}
	api.PushEvent = func(ev *[64]byte) int32 {
		v, _, _ := syscall.SyscallN(pushEvent, uintptr(unsafe.Pointer(ev)))
		return int32(v)
	}
	api.GetWindowFlags = func(w uintptr) uint32 {
		v, _, _ := syscall.SyscallN(getWinFlags, w)
		return uint32(v)
	}
	api.GetGlobalMouseState = func(x, y *int32) uint32 {
		v, _, _ := syscall.SyscallN(getGlobalMouse, uintptr(unsafe.Pointer(x)), uintptr(unsafe.Pointer(y)))
		return uint32(v)
	}
	api.GetWindowPosition = func(w uintptr, x, y *int32) {
		_, _, _ = syscall.SyscallN(getWinPos, w, uintptr(unsafe.Pointer(x)), uintptr(unsafe.Pointer(y)))
	}
	api.GetWindowID = func(w uintptr) uint32 {
		v, _, _ := syscall.SyscallN(getWinID, w)
		return uint32(v)
	}
	api.ShowWindow = func(w uintptr) {
		_, _, _ = syscall.SyscallN(showWin, w)
	}
	api.HideWindow = func(w uintptr) {
		_, _, _ = syscall.SyscallN(hideWin, w)
	}
	api.RaiseWindow = func(w uintptr) {
		_, _, _ = syscall.SyscallN(raiseWin, w)
	}
	if alwaysOnTop != 0 {
		api.SetWindowAlwaysOnTop = func(w uintptr, onTop int32) {
			_, _, _ = syscall.SyscallN(alwaysOnTop, w, uintptr(uint32(onTop)))
		}
	}
}
