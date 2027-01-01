package desktop

import (
	"os"
	"path/filepath"
)

// Support both go test (package directory) and a compiled UI test executable
// started at the module root. No production path depends on the checkout.
func desktopTestPath(relative string) string {
	if _, err := os.Stat("go.mod"); err == nil {
		return filepath.FromSlash(relative)
	}
	return filepath.Join("..", "..", filepath.FromSlash(relative))
}
