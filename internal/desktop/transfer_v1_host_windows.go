//go:build windows && amd64

package desktop

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The reader processes account data. Only launch the exact signed builds
// whose API has been checked. Never execute a PATH shim, a shell profile,
// a downloaded helper or a native module shipped in a phone archive.
var v1Readers = []struct{ release, digest string }{
	{"26.12.20", "33d6a01264a8e1fe09400017d0e5794ffe8497c5ffb4f8dc1d8244e7362cf86f"},
	{"26.12.10", "e1e01629d380bbeae2ab1f5cf3d6757d37fbf60775a66ab8ffee4b3a716e1b79"},
}

const nodeV1Digest = "ba4e6d110e8c1592a1ecd390f6b05f3da124b13871a5be62b341a07a853c6c32"

func verifyV1Component(path, digest string) bool {
	if !filepath.IsAbs(path) || strings.HasPrefix(path, "\\\\") || len(digest) != 64 {
		return false
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > 192<<20 {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	h := sha256.New()
	if n, err := io.Copy(h, io.LimitReader(f, info.Size()+1)); err != nil || n != info.Size() || hex.EncodeToString(h.Sum(nil)) != digest {
		return false
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	file := windows.WinTrustFileInfo{Size: uint32(unsafe.Sizeof(windows.WinTrustFileInfo{})), FilePath: name}
	d := windows.WinTrustData{
		Size:     uint32(unsafe.Sizeof(windows.WinTrustData{})),
		UIChoice: windows.WTD_UI_NONE, UnionChoice: windows.WTD_CHOICE_FILE,
		StateAction: windows.WTD_STATEACTION_VERIFY, ProvFlags: windows.WTD_CACHE_ONLY_URL_RETRIEVAL,
		FileOrCatalogOrBlobOrSgnrOrCert: unsafe.Pointer(&file),
	}
	err = windows.WinVerifyTrustEx(windows.InvalidHWND, &windows.WINTRUST_ACTION_GENERIC_VERIFY_V2, &d)
	d.StateAction = windows.WTD_STATEACTION_CLOSE
	_ = windows.WinVerifyTrustEx(windows.InvalidHWND, &windows.WINTRUST_ACTION_GENERIC_VERIFY_V2, &d)
	return err == nil
}

func installedV1Reader() (bin, addon string, err error) {
	local, program := os.Getenv("LOCALAPPDATA"), os.Getenv("ProgramFiles")
	for _, v := range v1Readers {
		p := filepath.Join(local, "Programs", "Zalo", "Zalo-"+v.release, "resources", "app.asar.unpacked", "native", "nativelibs", "db-cross-v4", "prebuilt", "window", "electron_x86_64", "db-cross-v4-native.node")
		if verifyV1Component(p, v.digest) {
			addon = p
			break
		}
	}
	if addon == "" {
		return "", "", errV1ReaderUnavailable
	}
	for _, p := range []string{
		filepath.Join(program, "nodejs", "node.exe"),
		filepath.Join(local, "Author Software", "nvm", "installs", "v24.21.0", "node.exe"),
		filepath.Join(os.Getenv("NVM_HOME"), "v24.21.0", "node.exe"),
	} {
		if verifyV1Component(p, nodeV1Digest) {
			return p, addon, nil
		}
	}
	return "", "", errV1ReaderUnavailable
}
