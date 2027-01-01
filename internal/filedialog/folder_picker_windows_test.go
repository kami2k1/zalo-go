//go:build windows

package filedialog

import (
	"golang.org/x/sys/windows"
	"path/filepath"
	"runtime"
	"strings"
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
	initial := t.TempDir()
	if err := setFolderDialogPath(dialog, initial); err != nil {
		t.Fatal(err)
	}
	var item *ole.IUnknown
	hr, _, _ = syscall.SyscallN(vt.getFolder, uintptr(unsafe.Pointer(dialog)), uintptr(unsafe.Pointer(&item)))
	if int32(hr) < 0 || item == nil {
		t.Fatalf("get folder %#x", hr)
	}
	defer item.Release()
	var path *uint16
	ivt := (*folderItemTable)(unsafe.Pointer(item.RawVTable))
	hr, _, _ = syscall.SyscallN(ivt.getDisplayName, uintptr(unsafe.Pointer(item)), folderPathName, uintptr(unsafe.Pointer(&path)))
	if int32(hr) < 0 || path == nil {
		t.Fatalf("display name %#x", hr)
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(path))
	if !strings.EqualFold(filepath.Clean(windows.UTF16PtrToString(path)), filepath.Clean(initial)) {
		t.Fatal("initial folder was ignored")
	}

}
