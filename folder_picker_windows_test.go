//go:build windows

package main

import (
	"runtime"
	"syscall"
	"testing"
	"unsafe"

	"github.com/go-ole/go-ole"
)

// Create the actual shell dialog and inspect its flags without showing it.
func TestProfileWindowsNativeFolderDialog(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := initFolderApartment(); err != nil {
		t.Fatal(err)
	}
	defer ole.CoUninitialize()
	dialog, err := newFolderDialog()
	if err != nil {
		t.Fatal(err)
	}
	defer dialog.Release()
	var flags uint32
	vt := (*folderDialogTable)(unsafe.Pointer(dialog.RawVTable))
	hr, _, _ := syscall.SyscallN(vt.getOptions, uintptr(unsafe.Pointer(dialog)), uintptr(unsafe.Pointer(&flags)))
	if int32(hr) < 0 || flags&folderPickFlags != folderPickFlags {
		t.Fatalf("folder options %#x, result %#x", flags, hr)
	}
}
