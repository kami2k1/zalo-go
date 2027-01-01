package desktop

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"testing"
)

// Compare the embedded bytes (including the V2 runtime) and Windows icon
// with the reviewed file list so a Git ignore rule cannot silently drop them.
func TestBundledDesktopAssets(t *testing.T) {
	manifest, err := os.ReadFile(desktopTestPath("docs/assets.sha256"))
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(string(manifest)), "\n") {
		want, name, ok := strings.Cut(strings.TrimSuffix(line, "\r"), "  ")
		if !ok || seen[name] || !fs.ValidPath(name) {
			t.Fatalf("invalid manifest entry %q", name)
		}
		seen[name] = true
		var data []byte
		if name == "tools/app.ico" {
			data, err = os.ReadFile(desktopTestPath(name))
		} else {
			data, err = files.ReadFile(name)
		}
		if err != nil {
			t.Fatal(err)
		}
		if fmt.Sprintf("%x", sha256.Sum256(data)) != want {
			t.Errorf("unexpected content in %s", name)
		}
	}
	if err := fs.WalkDir(files, "assets", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && !seen[path] {
			t.Errorf("unlisted asset %s", path)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !seen["tools/app.ico"] || !seen["assets/logo-new.svg"] || wordmark().Bounds().Empty() {
		t.Fatal("missing logo or Windows icon")
	}
}
