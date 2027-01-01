package desktop

import (
	"context"
	"crypto/sha256"
	"maps"
	"strconv"
	"sync/atomic"

	"github.com/kami2k1/zalo-api/model"
)

// Each explicit save, including a replacement, gets an independent texture.
// A negative HTTP result is URL-wide, but a local file belongs to exactly
// one account, conversation, message, timestamp and rendition.
type savedPhotoTile struct {
	disabled atomic.Bool
	texture  string
}

type savedPhotoOnly struct{}

var savedPhotoTileSeq atomic.Uint64

type savedRenditions map[[sha256.Size]byte]*savedPhotoTile

// Only the existing index writer can publish or evict a rendition. Readers
// see an immutable set for the message and never need an archive lock.
func (c *savedPhotoCache) setTile(key savedPhotoKey, present bool) {
	if !key.Message.valid() {
		return
	}
	prev := c.renditions(key.Message)
	if !present && len(prev) <= 1 {
		c.tiles.Delete(key.Message)
		return
	}
	next := maps.Clone(prev)
	if next == nil {
		next = make(savedRenditions)
	}
	if present {
		next[key.Source] = &savedPhotoTile{texture: "saved-photo:" + strconv.FormatUint(savedPhotoTileSeq.Add(1), 10)}
	} else {
		delete(next, key.Source)
	}
	c.tiles.Store(key.Message, next)
}

func (c *savedPhotoCache) renditions(ref savedPhotoMessage) savedRenditions {
	if c == nil {
		return nil
	}
	v, _ := c.tiles.Load(ref)
	set, _ := v.(savedRenditions)
	return set
}

func (r savedRenditions) lookup(link string) *savedPhotoTile {
	if len(r) == 0 {
		return nil
	}
	tile := r[savedPhotoSourceDigest(link)]
	if tile == nil || tile.disabled.Load() {
		return nil
	}
	return tile
}

// This is only an in-memory scheduling hint. The worker still checks the
// archive, membership, file identity and digest using savedPhotoCache.load.
func (c *savedPhotoCache) tile(ctx context.Context, link string) *savedPhotoTile {
	if c == nil || ctx == nil || ctx.Err() != nil || sessionPhotos(ctx) != c {
		return nil
	}
	ref, ok := ctx.Value(savedPhotoMessageKey{}).(savedPhotoMessage)
	if !ok || !ref.valid() {
		return nil
	}
	return c.renditions(ref).lookup(link)
}

func (a *avatarCache) savedGallerySources() savedRenditions {
	b := &a.savedPreview
	if b.frame != frame || b.thread == "" || a.imageContext == nil || a.imageContext.Err() != nil {
		return nil
	}
	// Archive groups use bare numbers, whereas saved file keys explicitly
	// distinguish a group from the direct conversation with the same ID.
	thread := model.ID(b.thread)
	if validID(thread) {
		thread = thread.WithGroupPrefix()
	}
	return sessionPhotos(a.imageContext).renditions(savedPhotoMessage{Thread: thread, MID: b.mid, At: b.at})
}
