//go:build windows || linux

package storage

import (
	"os"
	"path/filepath"
	"testing"
)

func TestVolumeSpaceAndFileIdentity(t *testing.T) {
	dir := t.TempDir()
	total, free := VolumeSpace(dir)
	if total == 0 || free > total {
		t.Fatal("invalid filesystem size")
	}
	for _, invalid := range []string{"", filepath.Join(dir, "missing")} {
		if capacity, available := VolumeSpace(invalid); capacity != 0 || available != 0 {
			t.Fatal("missing volume reported available space")
		}
	}
	open := func(name string) [2]uint64 {
		f, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_RDWR, 0600)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			t.Fatal(err)
		}
		return FileIdentity(f, info)
	}
	id := open("a")
	if id == [2]uint64{} || id != open("a") || id == open("b") {
		t.Fatal("identity must survive reopen and distinguish two files")
	}
}
