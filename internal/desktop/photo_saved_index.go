package desktop

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

const savedPhotoSetting = "saved-photo-index/v1"

type savedPhotoKey struct {
	Message savedPhotoMessage
	Source  [sha256.Size]byte
}

type savedPhotoMetadata struct {
	Path     string
	Size     int64
	MTime    int64
	Identity [2]uint64
	Sum      [sha256.Size]byte
}

type savedPhotoRecord struct {
	Key savedPhotoKey
	savedPhotoMetadata
}

type savedPhotoIndex struct {
	Owner model.ID
	Files []savedPhotoRecord
}

func safeSavedPhotoPath(path string) bool {
	return len(path) <= 4096 && filepath.IsAbs(path) && filepath.Clean(path) == path &&
		!strings.HasPrefix(path, "//") && !strings.HasPrefix(path, "\\\\") && !strings.ContainsRune(path, 0)
}

func (r savedPhotoMessage) valid() bool {
	return len(r.Thread) > 1 && (r.Thread[0] == 'u' || r.Thread[0] == 'g') && validID(r.Thread[1:]) &&
		r.MID != "" && r.MID != "0" && len(r.MID) <= 128 && r.At > 0
}

// Unscoped downloads are eligible only for a private, memory-only session.
// Include the complete query in the digest. Similar paths and renewed URLs
// must not silently acquire a file belonging to another attachment.
func (c *savedPhotoCache) key(ctx context.Context, sourceURL string) (savedPhotoKey, bool) {
	if c.closed || ctx == nil || ctx.Err() != nil || !avatarURL(sourceURL) {
		return savedPhotoKey{}, false
	}
	ref, scoped := ctx.Value(savedPhotoMessageKey{}).(savedPhotoMessage)
	if scoped && !ref.valid() || c.archive != nil && (!scoped || sessionPhotos(ctx) != c) {
		return savedPhotoKey{}, false
	}
	return savedPhotoKey{Message: ref, Source: savedPhotoSourceDigest(sourceURL)}, true
}

func savedPhotoSourceDigest(sourceURL string) [sha256.Size]byte {
	return sha256.Sum256([]byte(photoCompatibilityURL(sourceURL)))
}

// Loading an account reads one sealed setting. No file is opened until
// its exact message and rendition are requested by a worker.
func (c *savedPhotoCache) attach(a *archive, s *inbox.Store) {
	if c == nil || a == nil || a.owner.IsEmpty() || a.closedDB.Load() {
		return
	}
	c.life.Lock()
	defer c.life.Unlock()
	if c.closed || c.archive != nil {
		return
	}
	c.archive, c.store = a, s
	c.tiles.Clear()
	c.entries = make(map[savedPhotoKey]*savedPhotoFile)
	c.order = nil
	var idx savedPhotoIndex
	if a.readSettingQueued(savedPhotoSetting, &idx) != nil || idx.Owner != a.owner || len(idx.Files) > savedPhotoLimit {
		return
	}
	for _, r := range idx.Files {
		if !r.Key.Message.valid() || r.Key.Source == [sha256.Size]byte{} || !safeSavedPhotoPath(r.Path) ||
			r.Size <= 0 || r.Size > maxViewerBytes || r.Identity == [2]uint64{} || r.Sum == [sha256.Size]byte{} ||
			c.entries[r.Key] != nil {
			continue
		}
		c.entries[r.Key] = &savedPhotoFile{savedPhotoMetadata: r.savedPhotoMetadata}
		c.setTile(r.Key, true)
		c.order = append(c.order, r.Key)
	}
}

// QueueSetting seals a snapshot synchronously and coalesces SQLite writes.
// Serializing snapshots under mu prevents a concurrent stale write winning.
func (c *savedPhotoCache) persistLocked() {
	if c.archive == nil || c.archive.closedDB.Load() {
		return
	}
	idx := savedPhotoIndex{Owner: c.archive.owner, Files: make([]savedPhotoRecord, 0, len(c.order))}
	for _, k := range c.order {
		p := c.entries[k]
		if p.Identity != [2]uint64{} {
			idx.Files = append(idx.Files, savedPhotoRecord{Key: k, savedPhotoMetadata: p.savedPhotoMetadata})
		}
	}
	if len(idx.Files) == 0 {
		_ = c.archive.QueueSetting(savedPhotoSetting, nil)
	} else {
		_ = c.archive.QueueSetting(savedPhotoSetting, idx)
	}
}

func (c *savedPhotoCache) shutdown(forget bool) {
	if c == nil {
		return
	}
	c.life.Lock()
	defer c.life.Unlock()
	if forget && c.archive != nil && !c.archive.closedDB.Load() {
		_ = c.archive.QueueSetting(savedPhotoSetting, nil)
	}
	c.closed = true
	c.tiles.Clear()
	c.entries, c.order, c.archive, c.store = nil, nil, nil, nil
}

func savedPhotoHasSource(card inbox.Card, source [sha256.Size]byte) bool {
	if card.Type == inbox.MsgTypePhotoGroup {
		for _, sub := range card.Items {
			if sub.Type != inbox.MsgTypePhotoGroup && savedPhotoHasSource(sub, source) {
				return true
			}
		}
		return false
	}
	if card.Type != model.MsgTypePhoto && card.Type != inbox.MsgTypeDoodle {
		return false
	}
	for _, s := range [...]string{card.URL, card.HDURL, card.OriginalURL, card.Thumbnail} {
		if s != "" && sha256.Sum256([]byte(photoCompatibilityURL(s))) == source {
			return true
		}
	}
	return false
}

type savedPhotoStatus byte

const (
	savedPhotoUnknown savedPhotoStatus = iota
	savedPhotoVisible
	savedPhotoMissing
	savedPhotoBlocked
)

// A saved copy never authorizes rendering on its own. Check the current
// tombstone, private deletion, group membership and hidden-chat list. Only
// an exact lookup against an existing cache item reaches the database.
func (c *savedPhotoCache) availability(ctx context.Context, key savedPhotoKey) savedPhotoStatus {
	a := c.archive
	if a == nil {
		return savedPhotoVisible
	}
	if a.closedDB.Load() || ctx.Err() != nil {
		return savedPhotoUnknown
	}
	ref := key.Message
	id := model.ID(ref.Thread.StripGroupPrefix())
	if cut, ok := a.deletion(id); ok && cut.Covers(ref.At, ref.MID) {
		return savedPhotoBlocked
	}
	a.membershipMu.Lock()
	left := a.membership[id]
	a.membershipMu.Unlock()
	if left || (c.store != nil && c.store.WasRecalled(id, model.ID(ref.MID))) {
		return savedPhotoBlocked
	}
	var hidden struct{ Threads map[model.ID]bool }
	if a.readSettingQueued(hiddenKey, &hidden) != nil || hidden.Threads == nil {
		return savedPhotoUnknown
	}
	if hidden.Threads[id] || hidden.Threads[ref.Thread] {
		return savedPhotoBlocked
	}
	thread := a.tag(id.String())[:12:12]
	mid := a.tag(ref.MID)
	var body []byte
	if err := a.reader().QueryRowContext(ctx,
		"SELECT body FROM history WHERE thread=? AND mid=? AND ts=? AND hidden=0",
		thread, mid, ref.At).Scan(&body); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return savedPhotoMissing
		}
		return savedPhotoUnknown
	}
	raw, err := a.aead.Open(nil, nil, body, append(thread, mid...))
	if err != nil {
		return savedPhotoUnknown
	}
	defer clear(raw)
	var m inbox.Message
	if json.Unmarshal(raw, &m) != nil || m.ID != ref.MID || m.At != ref.At ||
		(m.ThreadID != "" && !sameViewerThread(m.ThreadID, id.String())) ||
		m.Transient || m.Expires != 0 || m.DeletedForMe || m.Expired || m.Recalled {
		return savedPhotoBlocked
	}
	if c.store != nil && m.GlobalID != "" && m.GlobalID != m.ID && c.store.WasRecalled(id, model.ID(m.GlobalID)) {
		return savedPhotoBlocked
	}
	if !savedPhotoHasSource(m.Card(), key.Source) {
		return savedPhotoBlocked
	}
	return savedPhotoVisible
}
