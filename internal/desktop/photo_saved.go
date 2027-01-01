package desktop

import (
	"context"
	"crypto/sha256"
	"io"
	"os"
	"slices"
	"sync"

	"zalo-go/internal/inbox"
	"zalo-go/internal/storage"
)

const savedPhotoLimit = 128

// A session owns one cache. Only a completed, explicit save may add a path.
// life protects the account association through shutdown. mu guards the FIFO,
// never a file read or a SQLite query.
type savedPhotoCache struct {
	life    sync.RWMutex
	archive *archive
	store   *inbox.Store
	closed  bool
	mu      sync.Mutex
	entries map[savedPhotoKey]*savedPhotoFile
	order   []savedPhotoKey
	// The renderer may consult these opaque keys without waiting for the
	// file reads, archive lookups or settings writes protected by life/mu.
	tiles sync.Map // savedPhotoMessage -> savedRenditions
	// Last Save As folder in this login. Accessed only on the SDL thread.
	dialogDir string
}

type savedPhotoFile struct {
	savedPhotoMetadata
	info os.FileInfo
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
	link, err := os.Lstat(p.Path)
	return err == nil && sameSavedPhotoFile(info, link)
}

func (c *savedPhotoCache) remember(sourceURL, path string) {
	c.rememberFor(context.Background(), sourceURL, path)
}

func (c *savedPhotoCache) rememberFor(ctx context.Context, sourceURL, path string) {
	if c == nil || !safeSavedPhotoPath(path) {
		return
	}
	c.life.RLock()
	defer c.life.RUnlock()
	key, ok := c.key(ctx, sourceURL)
	if !ok {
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
	saved := &savedPhotoFile{info: info, savedPhotoMetadata: savedPhotoMetadata{
		Path: path, Size: info.Size(), MTime: info.ModTime().UnixNano(), Identity: storage.FileIdentity(f, info),
	}}
	hash := sha256.New()
	n, err := io.Copy(hash, io.LimitReader(f, info.Size()+1))
	if err != nil || n != info.Size() || !saved.matches(f) {
		return
	}
	saved.Sum = [sha256.Size]byte(hash.Sum(nil))
	status := c.availability(ctx, key)
	// A just-received message may still be in the archive's write queue.
	// Only an explicit save may request a flush, never a preview lookup.
	if status == savedPhotoMissing && ctx.Err() == nil && c.archive.Flush() == nil {
		status = c.availability(ctx, key)
	}
	if ctx.Err() != nil || status != savedPhotoVisible {
		return
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[savedPhotoKey]*savedPhotoFile)
	}
	if _, exists := c.entries[key]; !exists {
		if len(c.order) == savedPhotoLimit {
			c.setTile(c.order[0], false)
			delete(c.entries, c.order[0])
			c.order = slices.Delete(c.order, 0, 1)
		}
		c.order = append(c.order, key)
	}
	c.entries[key] = saved
	c.setTile(key, true)
	c.persistLocked()
}

func (c *savedPhotoCache) load(ctx context.Context, sourceURL string) []byte {
	if c == nil {
		return nil
	}
	c.life.RLock()
	defer c.life.RUnlock()
	key, ok := c.key(ctx, sourceURL)
	if !ok {
		return nil
	}
	c.mu.Lock()
	saved := c.entries[key]
	c.mu.Unlock()
	if saved == nil {
		return nil
	}
	var data []byte
	status := c.availability(ctx, key)
	if status == savedPhotoVisible {
		data = saved.read(ctx)
		if data != nil {
			status = c.availability(ctx, key)
			if status != savedPhotoVisible {
				data = nil
			}
		}
	}
	if status == savedPhotoUnknown {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	// A competing save or eviction supersedes this read. Cancellation never
	// invalidates another viewer's entry.
	if ctx.Err() != nil || c.entries[key] != saved {
		return nil
	}
	if data == nil {
		c.setTile(key, false)
		delete(c.entries, key)
		if i := slices.Index(c.order, key); i >= 0 {
			c.order = slices.Delete(c.order, i, i+1)
		}
		c.persistLocked()
	}
	return data
}

func (p savedPhotoFile) read(ctx context.Context) []byte {
	link, err := os.Lstat(p.Path)
	if err != nil || !validSavedPhotoInfo(link) || link.Size() != p.Size || link.ModTime().UnixNano() != p.MTime ||
		(p.info != nil && !sameSavedPhotoFile(p.info, link)) {
		return nil
	}
	f, err := os.Open(p.Path)
	if err != nil {
		return nil
	}
	defer f.Close()
	if p.info == nil {
		// Reopened after a restart. Validate the persistent OS identity
		// before trusting the current handle as this read's snapshot.
		p.info, err = f.Stat()
		if err != nil || !sameSavedPhotoFile(link, p.info) || p.Identity == [2]uint64{} || storage.FileIdentity(f, p.info) != p.Identity {
			return nil
		}
	}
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
	if sha256.Sum256(data) != p.Sum || !p.matches(f) || ctx.Err() != nil {
		return nil
	}
	return data
}
