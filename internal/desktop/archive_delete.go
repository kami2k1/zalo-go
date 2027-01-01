package desktop

import (
	"bytes"
	"crypto/hmac"
	"encoding/json"
	"errors"
	"github.com/kami2k1/zalo-api/model"
	"slices"
	"time"
	"zalo-go/internal/inbox"
)

type archiveDeletion struct {
	ID  model.ID
	Cut inbox.DeletionBoundary
}

func (a *archive) deletion(id model.ID) (inbox.DeletionBoundary, bool) {
	if a != nil {
		if v, ok := a.deletions.Load(model.ID(id.StripGroupPrefix())); ok {
			return v.(inbox.DeletionBoundary), true
		}
	}
	return inbox.DeletionBoundary{}, false
}

func (a *archive) DeletionBoundaries() map[model.ID]inbox.DeletionBoundary {
	cuts := make(map[model.ID]inbox.DeletionBoundary)
	a.deletions.Range(func(k, v any) bool { cuts[k.(model.ID)] = v.(inbox.DeletionBoundary); return true })
	return cuts
}

func (a *archive) loadDeletions() error {
	if err := a.loadSuppressedPins(); err != nil {
		return err
	}
	if err := a.loadDeletedMessages(); err != nil {
		return err
	}
	rows, err := a.db.Query("SELECT thread,body FROM thread_deletions")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var tag, enc []byte
		if err := rows.Scan(&tag, &enc); err != nil {
			return err
		}
		raw, err := a.aead.Open(nil, nil, enc, append([]byte("deleted/"), tag...))
		if err != nil {
			return err
		}
		var d archiveDeletion
		err = json.Unmarshal(raw, &d)
		clear(raw)
		if err != nil || d.Cut.At <= 0 || d.ID == "" || !hmac.Equal(a.tag(d.ID.String())[:12], tag) {
			return errors.New("invalid archive deletion boundary")
		}
		a.deletions.Store(d.ID, d.Cut)
	}
	return rows.Err()
}

// A live event does not go through the cloud page's SQLite redaction step.
// Keep only the keyed IDs of private deletions, in index order, so neither
// event handlers nor the renderer have to query disk.
func (a *archive) loadDeletedMessages() error {
	rows, err := a.db.Query("SELECT thread,mid FROM history WHERE hidden=2 ORDER BY thread,mid")
	if err != nil {
		return err
	}
	defer rows.Close()
	var tags map[[12]byte][][16]byte
	for rows.Next() {
		var thread, mid []byte
		if err := rows.Scan(&thread, &mid); err != nil {
			return err
		}
		if len(thread) != 12 || len(mid) != 16 {
			return errors.New("invalid private deletion tag")
		}
		if tags == nil {
			tags = make(map[[12]byte][][16]byte)
		}
		key := [12]byte(thread)
		tags[key] = append(tags[key], [16]byte(mid))
	}
	if err := rows.Err(); err != nil {
		return err
	}
	a.deletedAtOpen = tags
	return nil
}

// DeletedMessageFilter is bound once per thread. Unaffected threads pay no
// hashing cost on delivery or while paging through the timeline.
func (a *archive) DeletedMessageFilter(id model.ID) func(string) bool {
	if len(a.deletedAtOpen) == 0 {
		return nil
	}
	mids := a.deletedAtOpen[[12]byte(a.tag(id.String()))]
	if len(mids) == 0 {
		return nil
	}
	return func(mid string) bool {
		_, found := slices.BinarySearchFunc(mids, a.tag(mid), func(v [16]byte, key []byte) int {
			return bytes.Compare(v[:], key)
		})
		return found
	}
}

func (a *archive) ClearThreadHistory(id model.ID) error {
	return a.ClearHistoryThrough(id, inbox.DeletionBoundary{At: time.Now().UnixMilli()})
}

// ClearHistoryThrough serializes the boundary with history writes. The
// timestamp index handles the bulk delete. Only ties require reading the
// original ID because SQL stores a keyed hash, not the sortable message ID.
func (a *archive) ClearHistoryThrough(id model.ID, b inbox.DeletionBoundary) error {
	id = model.ID(id.StripGroupPrefix())
	if a == nil || a.db == nil || id == "" || b.At <= 0 {
		return errors.New("invalid archive deletion")
	}
	if err := a.Flush(); err != nil {
		return err
	}
	a.flushMu.Lock()
	defer a.flushMu.Unlock()
	if prev, ok := a.deletion(id); ok && prev.At >= b.At && prev.Covers(b.At, b.ID) {
		return nil
	}
	tag := a.tag(id.String())[:12:12]
	raw, err := json.Marshal(archiveDeletion{id, b})
	if err != nil {
		return err
	}
	sealed := a.aead.Seal(nil, nil, raw, append([]byte("deleted/"), tag...))
	clear(raw)
	tx, err := a.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("INSERT OR REPLACE INTO thread_deletions(thread,body) VALUES(?,?)", tag, sealed); err != nil {
		return err
	}
	if _, err = tx.Exec("DELETE FROM history WHERE thread=? AND ts<?", tag, b.At); err != nil {
		return err
	}
	// An imported copy of the preview can be newer by timestamp. The
	// (thread,mid) unique index identifies that one original message.
	if b.ID != "" && b.ID != "0" {
		if _, err = tx.Exec("DELETE FROM history WHERE thread=? AND mid=?", tag, a.tag(b.ID)); err != nil {
			return err
		}
	}
	rows, err := tx.Query("SELECT mid,body FROM history WHERE thread=? AND ts=?", tag, b.At)
	if err != nil {
		return err
	}
	defer rows.Close()
	var victims [][]byte
	for rows.Next() {
		var mid, enc []byte
		if err = rows.Scan(&mid, &enc); err != nil {
			return err
		}
		if len(enc) == 0 || b.ID == "" {
			victims = append(victims, mid)
			continue
		}
		raw, err := a.aead.Open(nil, nil, enc, append(tag, mid...))
		if err != nil {
			return err
		}
		var m inbox.Message
		err = json.Unmarshal(raw, &m)
		clear(raw)
		if err != nil {
			return err
		}
		if b.Covers(m.At, m.ID) {
			victims = append(victims, mid)
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if err = rows.Close(); err != nil {
		return err
	}
	for _, mid := range victims {
		if _, err = tx.Exec("DELETE FROM history WHERE thread=? AND mid=?", tag, mid); err != nil {
			return err
		}
	}
	for _, stmt := range []string{
		"DELETE FROM thread_unread WHERE thread=?",
		"DELETE FROM cloud_segments WHERE thread=?",
		"DELETE FROM thread_keys WHERE thread=?1 AND NOT EXISTS (SELECT 1 FROM history WHERE thread=?1 AND hidden=0)",
	} {
		if _, err = tx.Exec(stmt, tag); err != nil {
			return err
		}
	}
	if _, err = tx.Exec("DELETE FROM preferences WHERE k=?", a.checkpointKey(id)); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	a.deletions.Store(id, b)
	return nil
}

// A response already in flight when the deletion committed must not get
// merged into the visible timeline, even when the write path rejected it.
func (a *archive) afterDeletion(id model.ID, list []inbox.Message) []inbox.Message {
	b, ok := a.deletion(id)
	if v := a.documents.index.Load(); !ok && (v == nil || v.Thread != id) {
		return list
	}
	return slices.DeleteFunc(list, func(m inbox.Message) bool { return ok && b.Covers(m.At, m.ID) || a.hiddenDocumentRow(id, m) })
}
