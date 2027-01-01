package desktop

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
)

// go test compiles in a temporary directory away from dist/SDL2.dll.
// Keep production lookup unchanged. Only accept build.ps1's pinned runtime.
func init() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	if _, err = os.Stat(filepath.Join(filepath.Dir(exe), "SDL2.dll")); !os.IsNotExist(err) {
		return
	}
	dll, err := filepath.Abs(desktopTestPath("dist/SDL2.dll"))
	if err != nil {
		return
	}
	data, err := os.ReadFile(dll)
	if err == nil && fmt.Sprintf("%x", sha256.Sum256(data)) == "b37740a72a7a9706216df9f0134894bb7a850b356fd149398c67d874cbcfacb4" {
		testSDLRuntime = dll
	}
}
