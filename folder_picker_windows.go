//go:build windows

package main

import (
	"errors"
	"runtime"
	"syscall"
	"unsafe"

	"github.com/go-ole/go-ole"
	"golang.org/x/sys/windows"
)

// Layout of IModalWindow and the IFileDialog methods through GetResult.
type folderDialogTable struct {
	ole.IUnknownVtbl
	show, setFileTypes, setFileTypeIndex, getFileTypeIndex                            uintptr
	advise, unadvise, setOptions, getOptions                                          uintptr
	setDefaultFolder, setFolder, getFolder, getCurrentSelection                       uintptr
	setFileName, getFileName, setTitle, setOKButtonLabel, setFileNameLabel, getResult uintptr
}

type folderItemTable struct {
	ole.IUnknownVtbl
	bindToHandler, getParent, getDisplayName uintptr
}

const (
	folderPickFlags = 0x20 | 0x40 | 0x800 | 0x02000000 // Pick folders, file system only, path must exist, don't add to recent.
	folderCancelled = 0x800704c7
	folderPathName  = 0x80058000 // SIGDN_FILESYSPATH
)

func newFolderDialog() (*ole.IUnknown, error) {
	d, err := ole.CreateInstance(ole.NewGUID("{DC1C5A9C-E88A-4DDE-A5A1-60F82A20AEF7}"), ole.NewGUID("{D57C7288-D4AD-4768-BE02-9D969532D960}"))
	if err != nil {
		return nil, err
	}
	vt := (*folderDialogTable)(unsafe.Pointer(d.RawVTable))
	var opts uint32
	hr, _, _ := syscall.SyscallN(vt.getOptions, uintptr(unsafe.Pointer(d)), uintptr(unsafe.Pointer(&opts)))
	if int32(hr) >= 0 {
		hr, _, _ = syscall.SyscallN(vt.setOptions, uintptr(unsafe.Pointer(d)), uintptr(opts|folderPickFlags))
	}
	if int32(hr) >= 0 {
		title, _ := windows.UTF16PtrFromString("Chọn thư mục")
		hr, _, _ = syscall.SyscallN(vt.setTitle, uintptr(unsafe.Pointer(d)), uintptr(unsafe.Pointer(title)))
		runtime.KeepAlive(title)
	}
	if int32(hr) < 0 {
		d.Release()
		return nil, ole.NewError(hr)
	}
	return d, nil
}

func initFolderApartment() error {
	if err := ole.CoInitializeEx(0, ole.COINIT_APARTMENTTHREADED); err != nil {
		var oe *ole.OleError
		if !errors.As(err, &oe) || oe.Code() != 1 {
			return err
		}
	}
	return nil
}

func chooseFolder() (string, error) {
	return chooseFolderAt("", mediaSaveDialogOwner())
}

func setFolderDialogPath(d *ole.IUnknown, dir string) error {
	name, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}
	var item *ole.IUnknown
	iid := ole.NewGUID("{43826D1E-E718-42EE-BC55-A1E261C37BFE}")
	proc := windows.NewLazySystemDLL("shell32.dll").NewProc("SHCreateItemFromParsingName")
	hr, _, _ := proc.Call(uintptr(unsafe.Pointer(name)), 0, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&item)))
	runtime.KeepAlive(name)
	runtime.KeepAlive(iid)
	if int32(hr) < 0 {
		return ole.NewError(hr)
	}
	if item == nil {
		return errors.New("missing initial folder")
	}
	defer item.Release()
	vt := (*folderDialogTable)(unsafe.Pointer(d.RawVTable))
	hr, _, _ = syscall.SyscallN(vt.setFolder, uintptr(unsafe.Pointer(d)), uintptr(unsafe.Pointer(item)))
	if int32(hr) < 0 {
		return ole.NewError(hr)
	}
	return nil
}

func chooseFolderAt(initial string, owner uintptr) (string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := initFolderApartment(); err != nil {
		return "", err
	}
	defer ole.CoUninitialize()
	d, err := newFolderDialog()
	if err != nil {
		return "", err
	}
	defer d.Release()
	if initial != "" {
		// A disconnected drive must not prevent choosing a new destination.
		_ = setFolderDialogPath(d, initial)
	}
	vt := (*folderDialogTable)(unsafe.Pointer(d.RawVTable))
	hr, _, _ := syscall.SyscallN(vt.show, uintptr(unsafe.Pointer(d)), owner)
	if uint32(hr) == folderCancelled {
		return "", nil
	}
	if int32(hr) < 0 {
		return "", ole.NewError(hr)
	}
	var item *ole.IUnknown
	hr, _, _ = syscall.SyscallN(vt.getResult, uintptr(unsafe.Pointer(d)), uintptr(unsafe.Pointer(&item)))
	if int32(hr) < 0 || item == nil {
		return "", errors.New("missing folder selection")
	}
	defer item.Release()
	ivt := (*folderItemTable)(unsafe.Pointer(item.RawVTable))
	var path *uint16
	hr, _, _ = syscall.SyscallN(ivt.getDisplayName, uintptr(unsafe.Pointer(item)), folderPathName, uintptr(unsafe.Pointer(&path)))
	if int32(hr) < 0 || path == nil {
		return "", errors.New("folder has no file system path")
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(path))
	return windows.UTF16PtrToString(path), nil
}
