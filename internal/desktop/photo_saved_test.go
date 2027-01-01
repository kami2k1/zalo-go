package desktop

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

const savedPhotoTestURL = "https://photo.zadn.vn/image.jpg?time=1000000001"

type savedPhotoTestMode struct {
	os.FileInfo
	mode os.FileMode
}

func (i savedPhotoTestMode) Mode() os.FileMode { return i.mode }

func TestSavedPhotoCacheRejectsNonRegularModes(t *testing.T) {
	// Creating a real file symlink may require a privilege on Windows.
	path := filepath.Join(t.TempDir(), "fixture")
	writeSavedPhotoFixture(t, path, []byte("image"))
	info, err := os.Lstat(path)
	if err != nil || !validSavedPhotoInfo(info) {
		t.Fatal("invalid regular file fixture", err)
	}
	for _, mode := range []os.FileMode{os.ModeSymlink, os.ModeNamedPipe, os.ModeDevice, os.ModeSocket, os.ModeIrregular} {
		if validSavedPhotoInfo(savedPhotoTestMode{info, mode | 0600}) {
			t.Errorf("accepted non-regular mode %v", mode)
		}
	}
}

func writeSavedPhotoFixture(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestSavedPhotoCacheSessionAndCancellation(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "saved.jpg")
	want := bytes.Repeat([]byte("saved"), 16000)
	writeSavedPhotoFixture(t, path, want)
	var c, other savedPhotoCache
	if c.load(ctx, savedPhotoTestURL) != nil {
		t.Fatal("found a file before an explicit save")
	}
	c.remember(savedPhotoTestURL, path)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if c.load(cancelled, savedPhotoTestURL) != nil || c.load(nil, savedPhotoTestURL) != nil {
		t.Fatal("invalid context returned data")
	}
	if other.load(ctx, savedPhotoTestURL) != nil || c.load(ctx, savedPhotoTestURL+"&another=1") != nil {
		t.Fatal("save crossed a session or source URL boundary")
	}
	got := c.load(ctx, savedPhotoTestURL)
	if !bytes.Equal(got, want) {
		t.Fatal("saved bytes unavailable after cancellation")
	}
	got[0] ^= 0xff
	if !bytes.Equal(c.load(ctx, savedPhotoTestURL), want) {
		t.Fatal("caller mutation affected a later read")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "saved.jpg" {
		t.Fatal("cache wrote an unexpected file")
	}
}

func TestSavedPhotoCacheRejectsUnsafeSourcesAndPaths(t *testing.T) {
	var c savedPhotoCache
	ctx := context.Background()
	dir := t.TempDir()
	file := filepath.Join(dir, "file.jpg")
	writeSavedPhotoFixture(t, file, []byte("file"))
	var absent *savedPhotoCache
	absent.remember(savedPhotoTestURL, file)
	if absent.load(ctx, savedPhotoTestURL) != nil {
		t.Fatal("nil cache returned data")
	}
	for _, link := range []string{"", "file:///a.jpg", "https://example.invalid/a", "https://user@photo.zadn.vn/a"} {
		c.remember(link, file)
		if c.load(ctx, link) != nil {
			t.Fatal("accepted invalid source URL")
		}
	}
	empty := filepath.Join(dir, "empty")
	writeSavedPhotoFixture(t, empty, nil)
	large := filepath.Join(dir, "large")
	writeSavedPhotoFixture(t, large, nil)
	if err := os.Truncate(large, maxViewerBytes+1); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"", "relative.jpg", dir, empty, large, filepath.Join(dir, "missing")} {
		c.remember(savedPhotoTestURL, path)
	}
	if len(c.entries) != 0 || len(c.order) != 0 {
		t.Fatal("invalid save was indexed")
	}
}

func TestSavedPhotoCacheRejectsChangedFile(t *testing.T) {
	for _, change := range []string{"delete", "grow", "mtime", "replace", "overwrite", "symlink"} {
		t.Run(change, func(t *testing.T) {
			var c savedPhotoCache
			dir := t.TempDir()
			path := filepath.Join(dir, "saved.jpg")
			old := filepath.Join(dir, "old.jpg")
			want := []byte("image a")
			writeSavedPhotoFixture(t, path, want)
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			c.remember(savedPhotoTestURL, path)
			if !bytes.Equal(c.load(context.Background(), savedPhotoTestURL), want) {
				t.Fatal("valid fixture was not loaded")
			}
			when := info.ModTime()
			switch change {
			case "delete":
				err = os.Remove(path)
			case "grow":
				err = os.Truncate(path, int64(len(want)+1))
			case "mtime":
				err = os.Chtimes(path, when, when.Add(time.Hour))
			case "replace", "overwrite":
				if change == "replace" {
					// Keep the old file alive so the replacement has a new ID.
					if err := os.Rename(path, old); err != nil {
						t.Fatal(err)
					}
					writeSavedPhotoFixture(t, path, want)
				} else {
					writeSavedPhotoFixture(t, path, []byte("image b"))
				}
				err = os.Chtimes(path, when, when)
			case "symlink":
				if err := os.Rename(path, old); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(old, path); err != nil {
					t.Skipf("creating a symlink is unavailable: %v", err)
				}
				var other savedPhotoCache
				other.remember(savedPhotoTestURL, path)
				if len(other.entries) != 0 {
					t.Fatal("registered a symlink")
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			if c.load(context.Background(), savedPhotoTestURL) != nil || len(c.entries) != 0 {
				t.Fatal("kept or returned a modified file")
			}
		})
	}
}

func TestSavedPhotoCacheFIFOAndReplacement(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	first, second := filepath.Join(dir, "one"), filepath.Join(dir, "two")
	writeSavedPhotoFixture(t, first, []byte("one"))
	writeSavedPhotoFixture(t, second, []byte("two"))
	url := func(i int) string { return fmt.Sprintf("https://photo.zadn.vn/%d", i) }
	var c savedPhotoCache
	for i := 0; i < 128; i++ {
		c.remember(url(i), first)
	}
	c.remember(url(1), second)
	c.remember(url(128), first)
	if len(c.entries) != 128 || len(c.order) != 128 || c.load(ctx, url(0)) != nil {
		t.Fatal("cache did not evict the first distinct save")
	}
	if string(c.load(ctx, url(1))) != "two" || string(c.load(ctx, url(128))) != "one" {
		t.Fatal("lost the replacement or latest file")
	}
}

func TestSavedPhotoCacheConcurrentAccess(t *testing.T) {
	var c savedPhotoCache
	ctx := context.Background()
	dir := t.TempDir()
	paths := []string{filepath.Join(dir, "first"), filepath.Join(dir, "second")}
	for i, path := range paths {
		writeSavedPhotoFixture(t, path, []byte{byte(i)})
	}
	var wg sync.WaitGroup
	for i := range 6 {
		wg.Go(func() {
			for j := range 10 {
				c.remember(savedPhotoTestURL, paths[(i+j)%2])
				data := c.load(ctx, savedPhotoTestURL)
				if data != nil && (len(data) != 1 || data[0] > 1) {
					t.Error("read an unrelated file")
				}
			}
		})
	}
	wg.Wait()
	if len(c.entries) != 1 || len(c.order) != 1 || len(c.load(ctx, savedPhotoTestURL)) != 1 {
		t.Fatal("same URL was lost or duplicated under contention")
	}
}
