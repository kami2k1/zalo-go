//go:build windows && amd64

package desktop

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Windows ignores the Unix 0700 mode on Mkdir. Apply an inheritable,
// protected DACL to the empty session directory before any data is written.
// Use the same handle for inspection and modification, never following a
// junction or symlink at the target or changing an existing tree.
func protectV1Directory(dir string) error {
	if !filepath.IsAbs(dir) {
		return os.ErrInvalid
	}
	name, err := windows.UTF16PtrFromString(filepath.Clean(dir))
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(name,
		windows.FILE_LIST_DIRECTORY|windows.FILE_READ_ATTRIBUTES|windows.READ_CONTROL|windows.WRITE_DAC,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(h), dir)
	defer f.Close()
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return err
	}
	if info.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != windows.FILE_ATTRIBUTE_DIRECTORY {
		return os.ErrInvalid
	}
	if entries, err := f.Readdirnames(1); len(entries) != 0 || err != io.EOF {
		return os.ErrInvalid
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	sddl := "D:P(A;OICI;FA;;;SY)"
	if sid := user.User.Sid.String(); sid != "S-1-5-18" {
		sddl += "(A;OICI;FA;;;" + sid + ")"
	}
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return err
	}
	acl, _, err := sd.DACL()
	if err != nil || acl == nil {
		return os.ErrPermission
	}
	if err := windows.SetSecurityInfo(h, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil); err != nil {
		return err
	}
	// Some removable and virtual volumes do not persist Windows ACLs.
	got, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	flags, _, err := got.Control()
	if err != nil || flags&windows.SE_DACL_PROTECTED == 0 {
		return os.ErrPermission
	}
	applied, _, err := got.DACL()
	if err != nil || applied == nil || applied.AceCount != acl.AceCount {
		return os.ErrPermission
	}
	return nil
}

// The private job has one non-inheritable handle owned by this process.
// A crash closes it even while the worker is blocked inside a native call.
// Bind immediately after Start, before sending anything through the pipe.
func bindV1Child(cmd *exec.Cmd) (func(), error) {
	if cmd == nil || cmd.Process == nil {
		return nil, os.ErrInvalid
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	release := sync.OnceFunc(func() { _ = windows.CloseHandle(job) })
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		release()
		return nil, err
	}
	// WithHandle keeps the original child identity stable through assignment.
	var assignErr error
	if err = cmd.Process.WithHandle(func(h uintptr) {
		assignErr = windows.AssignProcessToJobObject(job, windows.Handle(h))
	}); err == nil {
		err = assignErr
	}
	if err != nil {
		release()
		return nil, err
	}
	return release, nil
}
