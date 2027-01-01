package desktop

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"

	"zalo-go/internal/inbox"
	"zalo-go/internal/storage"
)

const documentFallbackWindowMS int64 = 60_000

// The PC's cloud list deduplicates by client ID and sender for display.
// That key does not establish that an archive row is safe to remove.
// Only promote simple text notes. A media label, a quote preview or a
// truncated payload cannot establish the identity of the underlying item.
func sameDocumentFallback(old, server inbox.Message, id, owner model.ID) bool {
	if old.ID == "" || old.ID != old.ClientID || old.ID != server.ClientID || server.ID == old.ID ||
		!validID(model.ID(old.ID)) || !validID(model.ID(server.ID)) || !old.Self || !server.Self ||
		old.GlobalID != "" && old.GlobalID != old.ID || !validID(model.ID(server.GlobalMsgID())) || server.GlobalMsgID() == old.ClientID ||
		old.UID != owner.String() || server.UID != owner.String() || old.ThreadID != id.String() ||
		server.ThreadID != id.String() || old.Recalled || server.Recalled || old.DeletedForMe || server.DeletedForMe ||
		old.Expired || server.Expired || old.Transient || server.Transient || old.Expires != 0 || server.Expires != 0 ||
		old.At <= 0 || server.At <= 0 || old.At > math.MaxInt64-documentFallbackWindowMS ||
		old.Pinned && !server.Pinned || old.TopicID != "" && old.TopicID != server.TopicID ||
		old.Reaction != "" && old.Reaction != server.Reaction ||
		old.Text != server.Text || strings.TrimSpace(old.Text) == "" {
		return false
	}
	for _, note := range []inbox.Message{old, server} {
		// A partial export may mark a generic preview as plain text. Let
		// Kind recognize those legacy labels before accepting the note.
		note.Plain = false
		if note.Extra != "" || note.Quote != "" || note.Image != 0 || note.Thumb != "" || note.Kind() != model.MsgTypeText {
			return false
		}
	}
	delta := old.At - server.At
	if delta < 0 {
		delta = -delta
	}
	return delta <= documentFallbackWindowMS
}

// Called only within the checkpoint transaction that just wrote the server
// page. A cancellation or a failed write must preserve the local fallback.
func (a *archive) reconcileDocumentFallbacks(tx *sql.Tx, batch []record) error {
	// Decide uniqueness before mutating any rows. INSERT OR IGNORE can
	// otherwise conceal two incompatible bodies for the same server ID.
	type candidateKey struct {
		thread model.ID
		client string
	}
	candidates := make(map[candidateKey]int)
	for i, r := range batch {
		m := r.msg
		if !a.isCloudThread(r.id) || r.recall || !m.Self || m.ID == "" || m.ClientID == "" || m.ClientID == m.ID || m.Transient {
			continue
		}
		key := candidateKey{r.id, m.ClientID}
		if j, found := candidates[key]; !found {
			candidates[key] = i
		} else if j >= 0 && batch[j].msg != m {
			candidates[key] = -1
		}
	}
	var lookup *sql.Stmt
	for _, i := range candidates {
		if i < 0 {
			continue
		}
		r := batch[i]
		m := r.msg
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
		if local.ID != m.ClientID || remote.ID != m.ID || remote.GlobalMsgID() != m.GlobalMsgID() ||
			!sameDocumentFallback(local, remote, r.id, a.owner) || !sameDocumentFallback(local, m, r.id, a.owner) {
			continue
		}
		// A different page may already have supplied another official ID
		// for this client ID. The history(thread,ts) index bounds the search.
		// In a busy window keep the fallback instead of scanning indefinitely.
		unique, err := func() (bool, error) {
			const maxNeighbors = 64
			rows, err := tx.Query(`SELECT mid,body FROM history
 WHERE thread=? AND ts BETWEEN ? AND ? AND hidden=0 AND seq<>? AND mid<>? LIMIT ?`,
				thread, local.At-documentFallbackWindowMS, local.At+documentFallbackWindowMS, seq, mid, maxNeighbors+1)
			if err != nil {
				return false, err
			}
			defer rows.Close()
			for n := 0; rows.Next(); n++ {
				if n == maxNeighbors {
					return false, nil
				}
				var key, body []byte
				if err := rows.Scan(&key, &body); err != nil {
					return false, err
				}
				other, err := decode(body, key)
				if err != nil || other.ClientID == local.ClientID || other.GlobalMsgID() == remote.GlobalMsgID() {
					return false, nil
				}
			}
			return true, rows.Err()
		}()
		if err != nil {
			return err
		}
		if !unique {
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
		// An unavailable SendToMe identity cannot finish a saved job.
		job, err := a.readDocumentJob(ctx)
		if err != nil {
			return err
		}
		if job != nil {
			return errDocumentHistory
		}
		return nil
	}
	a.SetCloudThread(id)
	if start {
		if err := a.ensureDocumentJob(id); err != nil {
			return err
		}
	}
	deferCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	seen := make(map[cloudCursor]bool)
	for {
		if err := deferCtx.Err(); err != nil {
			return err
		}
		job, err := a.readDocumentJob(deferCtx)
		if err != nil || job == nil {
			return err
		}
		from := cloudCursor{mid: job.From, old: job.Old}
		if job.Target == "" {
			// Convert a boolean checkpoint from the previous format.
			job.Target = id
			from, err = a.resumeDirectCloud(deferCtx, id)
			if err != nil {
				return err
			}
			if from.mid == "0" {
				from = cloudCursor{mid: zalo.MaxCloudMsgID}
			}
		} else if job.Target != id {
			return ErrTransferAccountMismatch
		}
		if phoneHistoryDiskFull(storage.VolumeSpace(a.dir)) {
			return &TransferError{Code: TransferErrPCLowStorage, Message: "PC storage full"}
		}
		if seen[from] {
			return errors.New("repeated My Documents cursor")
		}
		next, _, err := syncCloudPages(deferCtx, a, id, from, cloudReader(c), func(int, int) {}, job)
		if errors.Is(err, errDocumentHistorySuperseded) {
			// Another reader advanced the same cursor or a new import queued
			// a fresh first page. Re-read the durable state before fetching.
			clear(seen)
			continue
		}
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
			return nil
		}
	}
}
