package desktop

import (
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Read the identity of this test process only, without accessing another
// application or requiring a particular taskbar layout on the host.
func TestWindowsTaskbarIdentity(t *testing.T) {
	get := modShell32.NewProc("GetCurrentProcessExplicitAppUserModelID")
	if err := get.Find(); err != nil {
		t.Skip("this Windows shell does not implement AppUserModelID")
	}
	var id *uint16
	hr, _, _ := get.Call(uintptr(unsafe.Pointer(&id)))
	if hr != 0 || id == nil {
		t.Fatalf("no explicit taskbar identity: HRESULT=%08x", uint32(hr))
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(id))
	if windows.UTF16PtrToString(id) != "Kami2k1.ZaloGo" {
		t.Fatal("inherited a different application's taskbar identity")
	}
}
