package desktop

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// A board record can have only a sender and a client ID. Retain a scoped
// keyed tag before the original body is erased. No content, link, plaintext
// client ID or sender is stored. A replay tag uses another namespace.
const suppressedPinPrefix byte = 3

type pinSuppressionKey [29]byte
type pinSuppressionBatch []pinSuppressionKey

func (a *archive) pinPairTag(m inbox.Message) []byte {
	if m.ClientID == "" || m.ClientID == "0" || m.UID == "" && !m.Self {
		return nil
	}
	uid := m.UID
	if m.Self || uid == a.owner.String() {
		uid = "0"
	}
	tag := make([]byte, 17)
	tag[0] = suppressedPinPrefix
	copy(tag[1:], a.tag("board-pair:"+strconv.Itoa(len(uid))+":"+uid+m.ClientID))
	return tag
}

func pinBlockKey(thread, tag []byte) (key pinSuppressionKey) {
	copy(key[:12], thread)
	copy(key[12:], tag)
	return key
}

// A direct match read before a commit may still be waiting on the SDL
// queue. Keep direct ID invalidations for the current process only. On
// restart the history row itself is already a tombstone. This namespace
// must stay separate from the (sender, client) ambiguity guard.
func activePinIDKey(thread, mid []byte) (key pinSuppressionKey) {
	copy(key[:12], thread)
	copy(key[13:], mid)
	return key
}

func (a *archive) pinIDSuppressed(id model.ID, mid string) bool {
	if a == nil || !a.hasPinBlocks.Load() || mid == "" || mid == "0" {
		return false
	}
	_, ok := a.pinBlocks.Load(activePinIDKey(a.tag(id.String())[:12], a.tag(mid)))
	return ok
}

// The UI rechecks this set on completion and while the notice is open.
// It must never wait for a database connection or see a rolled-back marker.
func (a *archive) pinPairSuppressed(id model.ID, pin inbox.Message) bool {
	if a == nil || !a.hasPinBlocks.Load() {
		return false
	}
	tag := a.pinPairTag(pin)
	if tag == nil {
		return false
	}
	_, ok := a.pinBlocks.Load(pinBlockKey(a.tag(id.String())[:12], tag))
	return ok
}

func (a *archive) publishSuppressedPins(batch pinSuppressionBatch) {
	for _, key := range batch {
		a.pinBlocks.Store(key, struct{}{})
	}
	if len(batch) > 0 {
		a.hasPinBlocks.Store(true)
	}
}

func (a *archive) loadSuppressedPins() error {
	if a.queue == nil {
		// A diagnostic reader can open a legacy archive without upgrading it.
		var present bool
		if err := a.db.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='history_suppressed')").Scan(&present); err != nil || !present {
			return err
		}
	}
	rows, err := a.db.Query("SELECT thread,tag FROM history_suppressed WHERE substr(tag,1,1)=x'03'")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var thread, tag []byte
		if err := rows.Scan(&thread, &tag); err != nil {
			return err
		}
		if len(thread) != 12 || len(tag) != 17 {
			return errors.New("invalid suppressed pin tag")
		}
		a.pinBlocks.Store(pinBlockKey(thread, tag), struct{}{})
		a.hasPinBlocks.Store(true)
	}
	return rows.Err()
}

func (a *archive) rememberSuppressedMessage(ctx context.Context, tx *sql.Tx, thread []byte, m inbox.Message, pending *pinSuppressionBatch) error {
	for _, tag := range [][]byte{a.pinPairTag(m), a.sync2DeletedTag(m)} {
		if tag == nil {
			continue
		}
		if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO history_suppressed(thread,tag) VALUES(?,?)", thread, tag); err != nil {
			return err
		}
		if tag[0] == suppressedPinPrefix {
			*pending = append(*pending, pinBlockKey(thread, tag))
		}
	}
	return nil
}

// Match the one-hop history triggers. A private delete only erases its own
// primary ID. Server recalls can also clear aliases, unless the target is
// itself an alias. The same transaction must include earlier buffered rows.
func (a *archive) suppressBeforeRecall(ctx context.Context, tx *sql.Tx, thread, mid []byte, server bool, pending *pinSuppressionBatch) error {
	*pending = append(*pending, activePinIDKey(thread, mid))
	query := "SELECT mid,body FROM history WHERE thread=? AND hidden=0 AND mid=?"
	args := []any{thread, mid}
	if server {
		query += " UNION ALL SELECT mid,body FROM history WHERE thread=? AND hidden=0 AND global_mid=? AND mid<>? AND NOT EXISTS(SELECT 1 FROM history WHERE thread=? AND mid=? AND global_mid IS NOT NULL)"
		args = append(args, thread, mid, mid, thread, mid)
	}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	var aad [28]byte
	copy(aad[:12], thread)
	for rows.Next() {
		var key, body []byte
		if err := rows.Scan(&key, &body); err != nil {
			return err
		}
		if len(key) != 16 || len(body) == 0 {
			continue
		}
		if !bytes.Equal(key, mid) {
			*pending = append(*pending, activePinIDKey(thread, key))
		}
		copy(aad[12:], key)
		raw, e := a.aead.Open(nil, nil, body, aad[:])
		if e != nil {
			// Damage to an old body must not prevent a requested erasure.
			continue
		}
		var m inbox.Message
		e = json.Unmarshal(raw, &m)
		clear(raw)
		if e != nil {
			continue
		}
		if err := a.rememberSuppressedMessage(ctx, tx, thread, m, pending); err != nil {
			return err
		}
	}
	return rows.Err()
}
