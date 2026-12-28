package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// The phone export can omit a server ID and leave only a local client ID.
// The cloud copy is authoritative only if both records describe the same
// outgoing note. Identical text, time or client ID alone is insufficient.
func sameDocumentFallback(old, server inbox.Message, id, owner model.ID) bool {
	if old.ID == "" || old.ID != old.ClientID || old.ID != server.ClientID || server.ID == old.ID ||
		!validID(model.ID(old.ID)) || !validID(model.ID(server.ID)) || !old.Self || !server.Self ||
		old.UID != owner.String() || server.UID != owner.String() || old.ThreadID != id.String() ||
		server.ThreadID != id.String() || old.Recalled || server.Recalled || old.DeletedForMe || server.DeletedForMe ||
		old.Transient || server.Transient || old.Expires != 0 || server.Expires != 0 || old.At <= 0 || server.At <= 0 {
		return false
	}
	delta := old.At - server.At
	if delta < 0 {
		delta = -delta
	}
	return delta <= 60000 && old.Text != "" && old.Text == server.Text && old.Kind() == server.Kind()
}

// Called only within the checkpoint transaction that just wrote the server
// page. A cancellation or a failed write must preserve the local fallback.
func (a *archive) reconcileDocumentFallbacks(tx *sql.Tx, batch []record) error {
	var lookup *sql.Stmt
	for _, r := range batch {
		m := r.msg
		if !a.isCloudThread(r.id) || r.recall || !m.Self || m.ID == "" || m.ClientID == "" || m.ClientID == m.ID || m.Transient {
			continue
		}
		if lookup == nil {
			var err error
			lookup, err = tx.Prepare(`SELECT l.seq,l.body,s.body FROM history l JOIN history s ON s.thread=l.thread
       WHERE l.thread=? AND l.mid=? AND s.mid=? AND l.hidden=0 AND s.hidden=0`)
			if err != nil {
				return err
			}
			defer lookup.Close()
		}
		thread := a.tag(r.id.String())[:12:12]
		cli, mid := a.tag(m.ClientID), a.tag(m.ID)
		var seq int64
		var from, to []byte
		err := lookup.QueryRow(thread, cli, mid).Scan(&seq, &from, &to)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		decode := func(body, key []byte) (inbox.Message, error) {
			var result inbox.Message
			plain, e := a.aead.Open(nil, nil, body, append(thread, key...))
			if e != nil {
				return result, e
			}
			defer clear(plain)
			e = json.Unmarshal(plain, &result)
			return result, e
		}
		local, e := decode(from, cli)
		if e != nil {
			return e
		}
		remote, e := decode(to, mid)
		if e != nil {
			return e
		}
		if local.ID != m.ClientID || remote.ID != m.ID || !sameDocumentFallback(local, remote, r.id, a.owner) {
			continue
		}
		if _, e = tx.Exec("DELETE FROM history WHERE seq=? AND thread=? AND mid=? AND hidden=0", seq, thread, cli); e != nil {
			return e
		}
	}
	return nil
}

const pendingDocumentHistoryKey = "phone-history/documents-pending/v1"

// The phone and the PC's /cm history do not always contain the same notes.
// Fetch the supported SendToMe history separately, without replaying it as
// live notifications, changing unread counts or sending read receipts.
func (a *archive) syncDocumentHistory(ctx context.Context, c *zalo.Client, start bool) error {
	if a == nil || c == nil || c.SelfID() != a.owner || a.owner == "" {
		return ErrTransferAccountMismatch
	}
	id := cloudOfMeThreadID(c)
	if id == "" {
		return nil
	}
	a.SetCloudThread(id)
	if start {
		if err := a.writeSetting(pendingDocumentHistoryKey, true); err != nil {
			return err
		}
	} else {
		var pending bool
		if err := a.readSetting(pendingDocumentHistoryKey, &pending); err != nil || !pending {
			return err
		}
	}
	deferCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	from, err := a.resumeDirectCloud(deferCtx, id)
	if err != nil {
		return err
	}
	if start || from.mid == "0" {
		from = cloudCursor{mid: zalo.MaxCloudMsgID}
	}
	seen := make(map[cloudCursor]bool)
	for {
		if err := deferCtx.Err(); err != nil {
			return err
		}
		if phoneHistoryDiskFull(archiveVolumeSpace(a.dir)) {
			return &TransferError{Code: TransferErrPCLowStorage, Message: "PC storage full"}
		}
		if seen[from] {
			return errors.New("repeated My Documents cursor")
		}
		next, _, err := syncCloud(deferCtx, a, id, from, cloudReader(c), func(int, int) {})
		if errors.Is(err, errCloudSyncBusy) {
			select {
			case <-deferCtx.Done():
				return deferCtx.Err()
			case <-time.After(250 * time.Millisecond):
				continue
			}
		}
		if err != nil {
			return err
		}
		seen[from] = true
		if next.mid == "" {
			return a.writeSetting(pendingDocumentHistoryKey, nil)
		}
		from = next
	}
}
