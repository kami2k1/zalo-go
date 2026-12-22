package main

import (
	"errors"
	"image"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

func winGlobalMem(kernel *windows.LazyDLL) globalMem {
	globalSize := kernel.NewProc("GlobalSize")
	globalLock := kernel.NewProc("GlobalLock")
	globalUnlock := kernel.NewProc("GlobalUnlock")
	rtlMove := kernel.NewProc("RtlMoveMemory")
	return globalMem{
		size: func(h uintptr) uintptr {
			n, _, _ := globalSize.Call(h)
			return n
		},
		lock: func(h uintptr) uintptr {
			p, _, _ := globalLock.Call(h)
			return p
		},
		unlock: func(h uintptr) {
			globalUnlock.Call(h)
		},
		copy: func(dst []byte, src uintptr) {
			if len(dst) == 0 {
				return
			}
			rtlMove.Call(uintptr(unsafe.Pointer(&dst[0])), src, uintptr(len(dst)))
			runtime.KeepAlive(dst)
		},
	}
}

func clipboardMedia() ([]string, *image.NRGBA, error) {
	user := windows.NewLazySystemDLL("user32.dll")
	kernel := windows.NewLazySystemDLL("kernel32.dll")
	open, _, _ := user.NewProc("OpenClipboard").Call(0)
	if open == 0 {
		return nil, nil, errors.New("clipboard busy")
	}
	defer user.NewProc("CloseClipboard").Call()
	get := user.NewProc("GetClipboardData")
	if drop, _, _ := get.Call(15); drop != 0 {
		query := windows.NewLazySystemDLL("shell32.dll").NewProc("DragQueryFileW")
		n, _, _ := query.Call(drop, 0xffffffff, 0, 0)
		if n > maxAttachments {
			return nil, nil, errors.New("too many files")
		}
		var paths []string
		for i := uintptr(0); i < n; i++ {
			count, _, _ := query.Call(drop, i, 0, 0)
			if count == 0 || count > 32767 {
				return nil, nil, errors.New("bad path")
			}
			buf := make([]uint16, count+1)
			actual, _, _ := query.Call(drop, i, uintptr(unsafe.Pointer(&buf[0])), count+1)
			if actual != count {
				return nil, nil, errors.New("partial clipboard path")
			}
			paths = append(paths, windows.UTF16ToString(buf))
		}
		return paths, nil, nil
	}
	pngName, _ := windows.UTF16PtrFromString("PNG")
	pngType, _, _ := user.NewProc("RegisterClipboardFormatW").Call(uintptr(unsafe.Pointer(pngName)))
	runtime.KeepAlive(pngName)
	im, err := readClipboardImages(pngType, func(format uintptr) uintptr {
		h, _, _ := get.Call(format)
		return h
	}, winGlobalMem(kernel), maxClipboardImageBytes)
	return nil, im, err
}
