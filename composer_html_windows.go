package main

import (
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Called only in response to Paste in the rich-text editor.
func init() {
	composerHTMLClipboard = func() []byte {
		user := windows.NewLazySystemDLL("user32.dll")
		name, _ := windows.UTF16PtrFromString("HTML Format")
		format, _, _ := user.NewProc("RegisterClipboardFormatW").Call(uintptr(unsafe.Pointer(name)))
		runtime.KeepAlive(name)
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
		raw, _ := winGlobalMem(windows.NewLazySystemDLL("kernel32.dll")).read(handle, maxComposerHTML)
		return raw
	}
}
