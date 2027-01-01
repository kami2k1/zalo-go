package clipboard

import (
	"encoding/binary"
	"errors"
	"image"
	"runtime"
	"strings"
	"unicode/utf16"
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

func registered(user *windows.LazyDLL, name string) uintptr {
	p, _ := windows.UTF16PtrFromString(name)
	id, _, _ := user.NewProc("RegisterClipboardFormatW").Call(uintptr(unsafe.Pointer(p)))
	runtime.KeepAlive(p)
	return id
}

// ReadHTML reads only the registered HTML channel in the rich text editor.
func ReadHTML(limit uintptr) []byte {
	user := windows.NewLazySystemDLL("user32.dll")
	format := registered(user, "HTML Format")
	if format == 0 {
		return nil
	}
	open, _, _ := user.NewProc("OpenClipboard").Call(0)
	if open == 0 {
		return nil
	}
	defer user.NewProc("CloseClipboard").Call()
	handle, _, _ := user.NewProc("GetClipboardData").Call(format)
	if handle == 0 {
		return nil
	}
	raw, _ := winGlobalMem(windows.NewLazySystemDLL("kernel32.dll")).read(handle, limit)
	return raw
}

func matchesText(raw []byte, text string) bool {
	if len(raw) < 2 || len(text) == 0 {
		return false
	}
	units := make([]uint16, 0, len(raw)/2)
	defer func() { clear(units) }()
	for len(raw) >= 2 {
		u := binary.LittleEndian.Uint16(raw)
		if u == 0 {
			return strings.ReplaceAll(string(utf16.Decode(units)), "\r", "") == strings.ReplaceAll(text, "\r", "")
		}
		units = append(units, u)
		raw = raw[2:]
	}
	return false
}

// ReadOfficeImage requires the same clipboard selection to contain text,
// RTF and bitmap data. A browser image with alt text must not trigger it.
func ReadOfficeImage(text string) *image.NRGBA {
	user := windows.NewLazySystemDLL("user32.dll")
	available := user.NewProc("IsClipboardFormatAvailable")
	has := func(f uintptr) bool {
		if f == 0 {
			return false
		}
		ok, _, _ := available.Call(f)
		return ok != 0
	}
	rtf := registered(user, "Rich Text Format")
	if !has(rtf) || !has(13) || has(15) {
		return nil
	}
	pngType := registered(user, "PNG")
	if !has(pngType) && !has(8) && !has(17) {
		return nil
	}
	open, _, _ := user.NewProc("OpenClipboard").Call(0)
	if open == 0 {
		return nil
	}
	defer user.NewProc("CloseClipboard").Call()
	if !has(rtf) || has(15) {
		return nil
	}
	get := user.NewProc("GetClipboardData")
	read := func(format uintptr) uintptr { h, _, _ := get.Call(format); return h }
	mem := winGlobalMem(windows.NewLazySystemDLL("kernel32.dll"))
	raw, err := mem.read(read(13), 256<<10)
	defer clear(raw)
	if err != nil || !matchesText(raw, text) {
		return nil
	}
	im, _ := readClipboardImages(pngType, read, mem, maxClipboardImageBytes)
	return im
}

// ReadMedia prioritizes file drops before decoding an image.
func ReadMedia(maxAttachments int) ([]string, *image.NRGBA, error) {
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
		if maxAttachments < 1 || n > uintptr(maxAttachments) {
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
	pngType := registered(user, "PNG")
	im, err := readClipboardImages(pngType, func(format uintptr) uintptr {
		h, _, _ := get.Call(format)
		return h
	}, winGlobalMem(kernel), maxClipboardImageBytes)
	return nil, im, err
}
