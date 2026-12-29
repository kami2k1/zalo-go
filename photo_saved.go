package main

import (
	"context"
	"crypto/sha256"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"
)

const savedPhotoLimit = 128

// A session owns one cache. Only a completed, explicit save may add a path.
// No directory lookup, persisted index or image bytes are kept here.
type savedPhotoCache struct {
	mu      sync.Mutex
	entries map[string]*savedPhotoFile
	order   []string
}

type savedPhotoFile struct {
	path string
	info os.FileInfo
	sum  [sha256.Size]byte
}

func validSavedPhotoInfo(info os.FileInfo) bool {
	return info != nil && info.Mode().IsRegular() && info.Size() > 0 && info.Size() <= maxViewerBytes
}

func sameSavedPhotoFile(a, b os.FileInfo) bool {
	return validSavedPhotoInfo(a) && validSavedPhotoInfo(b) &&
		a.Size() == b.Size() && a.ModTime().Equal(b.ModTime()) && os.SameFile(a, b)
}

// Check both the open handle and its directory entry before and after I/O.
// A rename or symlink substitution can leave an open handle unchanged.
func (p *savedPhotoFile) matches(f *os.File) bool {
	info, err := f.Stat()
	if err != nil || !sameSavedPhotoFile(p.info, info) {
		return false
	}
	link, err := os.Lstat(p.path)
	return err == nil && sameSavedPhotoFile(info, link)
}

func (c *savedPhotoCache) remember(sourceURL, path string) {
	if c == nil || !avatarURL(sourceURL) || !filepath.IsAbs(path) {
		return
	}
	link, err := os.Lstat(path)
	if err != nil || !validSavedPhotoInfo(link) {
		return
	}
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !sameSavedPhotoFile(link, info) {
		return
	}
	saved := &savedPhotoFile{path: path, info: info}
	hash := sha256.New()
	n, err := io.Copy(hash, io.LimitReader(f, info.Size()+1))
	if err != nil || n != info.Size() || !saved.matches(f) {
		return
	}
	saved.sum = [sha256.Size]byte(hash.Sum(nil))

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[string]*savedPhotoFile)
	}
	if _, exists := c.entries[sourceURL]; !exists {
		if len(c.order) == savedPhotoLimit {
			delete(c.entries, c.order[0])
			c.order = slices.Delete(c.order, 0, 1)
		}
		c.order = append(c.order, sourceURL)
	}
	c.entries[sourceURL] = saved
}

func (c *savedPhotoCache) load(ctx context.Context, sourceURL string) []byte {
	if c == nil || ctx == nil || ctx.Err() != nil || !avatarURL(sourceURL) {
		return nil
	}
	c.mu.Lock()
	saved := c.entries[sourceURL]
	c.mu.Unlock()
	if saved == nil {
		return nil
	}
	data := saved.read(ctx)
	c.mu.Lock()
	defer c.mu.Unlock()
	// A competing save or eviction supersedes this read. Cancellation never
	// invalidates another viewer's entry.
	if ctx.Err() != nil || c.entries[sourceURL] != saved {
		return nil
	}
	if data == nil {
		delete(c.entries, sourceURL)
		if i := slices.Index(c.order, sourceURL); i >= 0 {
			c.order = slices.Delete(c.order, i, i+1)
		}
	}
	return data
}

func (p *savedPhotoFile) read(ctx context.Context) []byte {
	link, err := os.Lstat(p.path)
	if err != nil || !sameSavedPhotoFile(p.info, link) {
		return nil
	}
	f, err := os.Open(p.path)
	if err != nil {
		return nil
	}
	defer f.Close()
	if !p.matches(f) || ctx.Err() != nil {
		return nil
	}
	data := make([]byte, int(p.info.Size()))
	for off := 0; off < len(data); {
		end := min(off+(64<<10), len(data))
		if _, err := io.ReadFull(f, data[off:end]); err != nil || ctx.Err() != nil {
			return nil
		}
		off = end
	}
	if sha256.Sum256(data) != p.sum || !p.matches(f) || ctx.Err() != nil {
		return nil
	}
	return data
}
