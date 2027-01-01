//go:build windows

package desktop

import (
	"fmt"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procGetWindowTextWShare   = modUser32.NewProc("GetWindowTextW")
	procGetWindowRectShare    = modUser32.NewProc("GetWindowRect")
	procGetWindowLongPtrShare = modUser32.NewProc("GetWindowLongPtrW")
	procShareCloaked          = windows.NewLazySystemDLL("dwmapi.dll").NewProc("DwmGetWindowAttribute")
	// EnumWindows invokes the callback synchronously. NewCallback allocates a
	// permanent trampoline, so register it once and serialize enumerations.
	shareWindowCallback = windows.NewCallback(collectShareWindow)
	shareWindows        struct {
		sync.Mutex
		items []screenShareSource
	}
)

func shareWindowOwner(hwnd uintptr) uint32 {
	if hwnd == 0 {
		return 0
	}
	if visible, _, _ := procIsWindowVisible.Call(hwnd); visible == 0 {
		return 0
	}
	if iconic, _, _ := procIsIconic.Call(hwnd); iconic != 0 {
		return 0
	}
	var pid uint32
	procGetWindowThreadProcID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid == 0 || pid == windows.GetCurrentProcessId() {
		return 0
	}
	// Exclude tool windows, hidden UWP frames and windows on other desktops.
	const gwlExStyle, wsExToolWindow, dwmwaCloaked = 0xffffffec, 0x80, 14
	if style, _, _ := procGetWindowLongPtrShare.Call(hwnd, gwlExStyle); style&wsExToolWindow != 0 {
		return 0
	}
	if procShareCloaked.Find() == nil {
		var cloaked uint32
		if hr, _, _ := procShareCloaked.Call(hwnd, dwmwaCloaked, uintptr(unsafe.Pointer(&cloaked)), unsafe.Sizeof(cloaked)); hr == 0 && cloaked != 0 {
			return 0
		}
	}
	return pid
}

func windowShareSource(hwnd uintptr, pid uint32, title string, w, h int32) screenShareSource {
	return screenShareSource{
		label: "Cửa sổ: " + title, detail: fmt.Sprintf("Ứng dụng · %d × %d", w, h),
		args:      []string{"-f", "gdigrab", "-framerate", "24", "-draw_mouse", "1", "-i", fmt.Sprintf("hwnd=0x%x", hwnd)},
		available: func() bool { return pid != 0 && shareWindowOwner(hwnd) == pid },
	}
}

func collectShareWindow(hwnd, _ uintptr) uintptr {
	pid := shareWindowOwner(hwnd)
	if pid == 0 {
		return 1
	}
	var title [512]uint16
	n, _, _ := procGetWindowTextWShare.Call(hwnd, uintptr(unsafe.Pointer(&title[0])), uintptr(len(title)))
	if n == 0 {
		return 1
	}
	name := strings.TrimSpace(windows.UTF16ToString(title[:n]))
	if name == "" {
		return 1
	}
	var r struct{ left, top, right, bottom int32 }
	if ok, _, _ := procGetWindowRectShare.Call(hwnd, uintptr(unsafe.Pointer(&r))); ok == 0 {
		return 1
	}
	w, h := r.right-r.left, r.bottom-r.top
	if w >= 320 && h >= 200 {
		shareWindows.items = append(shareWindows.items, windowShareSource(hwnd, pid, name, w, h))
	}
	return 1
}

func listApplicationShareSources() []screenShareSource {
	shareWindows.Lock()
	defer shareWindows.Unlock()
	procEnumWindows.Call(shareWindowCallback, 0)
	items := shareWindows.items
	shareWindows.items = nil
	// HWND is the actual capture identity. Titles are only display labels,
	// and identical labels need a visible disambiguator in the chooser.
	totals, counts := map[string]int{}, map[string]int{}
	for _, s := range items {
		totals[s.label]++
	}
	for i, s := range items {
		if totals[s.label] > 1 {
			counts[s.label]++
			items[i].detail += fmt.Sprintf(" · Cửa sổ %d/%d", counts[s.label], totals[s.label])
		}
	}
	return items
}
