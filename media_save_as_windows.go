package main

import (
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// GetActiveWindow is local to the calling UI thread. Capture the owner
// before opening the native dialog on a dedicated worker thread.
func mediaSaveDialogOwner() uintptr {
	owner, _, _ := windows.NewLazySystemDLL("user32.dll").NewProc("GetActiveWindow").Call()
	return owner
}

func chooseMediaSavePath(initial string, owner uintptr) (string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	return winMediaSavePath(initial, owner, func(dlg *openFileName) (bool, error) {
		dll := windows.NewLazySystemDLL("comdlg32.dll")
		ok, _, _ := dll.NewProc("GetSaveFileNameW").Call(uintptr(unsafe.Pointer(dlg)))
		if ok == 0 {
			n, _, _ := dll.NewProc("CommDlgExtendedError").Call()
			return false, winCommDlgError(n)
		}
		return true, nil
	})
}

func winMediaSavePath(initial string, owner uintptr, show func(*openFileName) (bool, error)) (string, error) {
	ext := strings.TrimPrefix(filepath.Ext(initial), ".")
	filters := utf16.Encode([]rune(strings.Join(mediaSaveFilters(ext), "\x00") + "\x00\x00"))
	title := utf16.Encode([]rune("Lưu về máy\x00"))
	defaultExt := utf16.Encode([]rune(ext + "\x00"))
	buf := make([]uint16, winPickerBufLen)
	copy(buf[:len(buf)-1], utf16.Encode([]rune(initial)))
	// Do not let the dialog touch a candidate file. The worker creates
	// exactly one new file under the chosen directory with O_EXCL.
	const ofnNoTestFileCreate = 0x00010000
	dlg := openFileName{
		owner: owner, filter: &filters[0], filterIndex: 1,
		name: &buf[0], nameSize: uint32(len(buf)), caption: &title[0],
		defaultExt: &defaultExt[0],
		flags:      ofnExplorer | ofnHideReadOnly | ofnNoChangeDir | ofnPathMustExist | ofnDontAddToRecent | ofnNoTestFileCreate,
	}
	dlg.size = uint32(unsafe.Sizeof(dlg))
	ok, err := show(&dlg)
	runtime.KeepAlive(&dlg)
	runtime.KeepAlive(filters)
	runtime.KeepAlive(defaultExt)
	runtime.KeepAlive(title)
	runtime.KeepAlive(buf)
	if !ok || err != nil {
		return "", err
	}
	// A Save As dialog writes one NUL-terminated path. Bytes after that
	// terminator may still be part of the longer original suggestion.
	if n := slices.Index(buf, uint16(0)); n >= 0 {
		buf = buf[:n+1]
	}
	paths, err := parseWinOpenFileBuffer(buf, false)
	if err != nil || len(paths) == 0 {
		return "", err
	}
	return paths[0], nil
}
