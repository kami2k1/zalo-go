//go:build windows && amd64

package desktop

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestV1IsolationStageACL(t *testing.T) {
	dir := t.TempDir()
	stage := filepath.Join(dir, "phiên đồng bộ")
	if err := os.Mkdir(stage, 0700); err != nil {
		t.Fatal(err)
	}
	if err := protectV1Directory(stage); err != nil {
		t.Fatal(err)
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	check := func(name string, inherited bool) {
		t.Helper()
		sd, err := windows.GetNamedSecurityInfo(name, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
		if err != nil {
			t.Fatal(err)
		}
		control, _, err := sd.Control()
		if err != nil || !inherited && control&windows.SE_DACL_PROTECTED == 0 {
			t.Fatalf("unprotected stage DACL: %v", err)
		}
		acl, _, err := sd.DACL()
		if err != nil || acl == nil || acl.AceCount == 0 {
			t.Fatalf("missing stage DACL: %v", err)
		}
		want := map[string]bool{"S-1-5-18": true, user.User.Sid.String(): true}
		for i := uint32(0); i < uint32(acl.AceCount); i++ {
			var ace *windows.ACCESS_ALLOWED_ACE
			if err := windows.GetAce(acl, i, &ace); err != nil {
				t.Fatal(err)
			}
			if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || ace.Mask != 0x1f01ff ||
				(ace.Header.AceFlags&windows.INHERITED_ACE != 0) != inherited {
				t.Fatal("unexpected type, access or inheritance")
			}
			sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart)).String()
			if !want[sid] {
				t.Fatal("unexpected or duplicate principal")
			}
			delete(want, sid)
		}
		if len(want) != 0 {
			t.Fatal("missing principal")
		}
	}
	check(stage, false)
	db := filepath.Join(stage, "phone-db")
	if err := os.Mkdir(db, 0700); err != nil {
		t.Fatal(err)
	}
	check(db, true)
	file := filepath.Join(db, "fixture.db")
	if err := os.WriteFile(file, []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	check(file, true)
	for _, bad := range []string{"", ".", file, db, stage, filepath.Join(dir, "missing")} {
		if protectV1Directory(bad) == nil {
			t.Fatal("accepted a file, missing path, relative path or non-empty directory")
		}
	}
}

func TestV1IsolationRejectsDirectoryLink(t *testing.T) {
	parent := t.TempDir()
	target := filepath.Join(parent, "empty")
	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(parent, "link")
	// A local junction needs no Developer Mode or symlink privilege.
	if err := os.Mkdir(link, 0700); err != nil {
		t.Fatal(err)
	}
	name, err := windows.UTF16PtrFromString(link)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(name, windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		t.Fatal(err)
	}
	path, err := windows.UTF16FromString(`\??\` + target)
	if err != nil {
		_ = windows.CloseHandle(h)
		t.Fatal(err)
	}
	data := make([]byte, 16, 16+2*(len(path)+1))
	for _, char := range append(path, 0) {
		data = binary.LittleEndian.AppendUint16(data, char)
	}
	binary.LittleEndian.PutUint32(data, windows.IO_REPARSE_TAG_MOUNT_POINT)
	binary.LittleEndian.PutUint16(data[4:], uint16(len(data)-8))
	binary.LittleEndian.PutUint16(data[10:], uint16(2*len(path)-2))
	binary.LittleEndian.PutUint16(data[12:], uint16(2*len(path)))
	var written uint32
	err = windows.DeviceIoControl(h, windows.FSCTL_SET_REPARSE_POINT, &data[0], uint32(len(data)), nil, 0, &written, nil)
	_ = windows.CloseHandle(h)
	if err != nil {
		t.Fatal(err)
	}
	dest, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if linked, err := os.Stat(link); err != nil || !os.SameFile(linked, dest) {
		t.Fatalf("invalid junction fixture: %v", err)
	}
	if protectV1Directory(link) == nil {
		t.Fatal("accepted reparse point")
	}
}

// A disposable copy of this test process needs no installed reader or account.
func TestV1IsolationChild(t *testing.T) {
	if os.Getenv("ZALO_GO_V1_JOB_TEST") != "1" {
		return
	}
	_, _ = os.Stdout.Write([]byte{1})
	if _, err := io.ReadFull(os.Stdin, make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
}

func TestV1IsolationJob(t *testing.T) {
	for _, cmd := range []*exec.Cmd{nil, {}} {
		if _, err := bindV1Child(cmd); err == nil {
			t.Fatal("accepted missing process")
		}
	}
	for _, tc := range []string{"kill-on-close", "release-after-wait"} {
		t.Run(tc, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestV1IsolationChild$")
			cmd.Env = []string{"SystemRoot=" + os.Getenv("SystemRoot"), "ZALO_GO_V1_JOB_TEST=1"}
			in, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			out, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if cmd.ProcessState == nil {
					cancel()
					_ = cmd.Wait()
				}
			}()
			release, err := bindV1Child(cmd)
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			var ready [1]byte
			if _, err := io.ReadFull(out, ready[:]); err != nil || ready[0] != 1 {
				t.Fatalf("fixture failed to start: %v", err)
			}
			if tc == "kill-on-close" {
				// Wait must finish with the input pipe still open. Job termination
				// can produce a zero exit status, unlike Process.Kill.
				release()
				var ee *exec.ExitError
				if err := cmd.Wait(); err != nil && !errors.As(err, &ee) || ctx.Err() != nil {
					t.Fatalf("job close did not stop child: %v, context %v", err, ctx.Err())
				}
			} else {
				if _, err := in.Write([]byte{1}); err != nil {
					t.Fatal(err)
				}
				if err := cmd.Wait(); err != nil {
					t.Fatal(err)
				}
				release()
			}
		})
	}
}
