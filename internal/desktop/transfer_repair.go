package desktop

import (
	"context"
	"crypto/hmac"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/kami2k1/zalo-api/model"

	"zalo-go/internal/inbox"
	"zalo-go/internal/storage"
)

// Older Sync2 builds indexed the global partition as if it were a PC ID.
// Only a mapping from the active account can bind an opaque key to a chat.
type phoneHistoryBinding struct{ old, current model.ID }
type phoneRepairReport struct{ Threads, Moved, Duplicate, Hidden, Pending int }

func (a *archive) legacyPhoneKeys(ctx context.Context) ([]model.ID, error) {
	rows, err := a.reader().QueryContext(ctx, "SELECT thread,identity FROM thread_keys")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var keys []model.ID
	for rows.Next() {
		var tag, enc []byte
		if err = rows.Scan(&tag, &enc); err != nil {
			return nil, err
		}
		raw, e := a.aead.Open(nil, nil, enc, tag)
		if e != nil {
			return nil, e
		}
		id := model.ID(raw)
		clear(raw)
		if !hmac.Equal(a.tag(id.String())[:12], tag) {
			return nil, errors.New("invalid history index")
		}
		if len(id) < 2 || (id[0] != 'g' && id[0] != 'u') || validID(id[1:]) || !validTransferGlobal(id.String()[1:]) {
			continue
		}
		keys = append(keys, id)
	}
	return keys, rows.Err()
}

func (z *zaloTransferAPI) legacyPhoneBindings(ctx context.Context, a *archive, keys []model.ID) ([]phoneHistoryBinding, error) {
	if a == nil || z == nil || z.c == nil || z.c.SelfID() != a.owner || a.owner == "" {
		return nil, ErrTransferAccountMismatch
	}
	var direct []string
	hasGroups := false
	for _, id := range keys {
		if len(id) < 2 {
			continue
		}
		if id[0] == 'u' {
			direct = append(direct, id.String()[1:])
		} else if id[0] == 'g' {
			hasGroups = true
		}
	}
	users, err := z.ResolveGlobalUserIDs(ctx, direct)
	var groups map[string]model.ID
	var hidden hiddenSnapshot
	if hasGroups {
		var e error
		if e = a.readSetting(hiddenKey, &hidden); e == nil {
			groups, e = z.globalGroupDirectory(ctx)
		}
		if e != nil {
			groups = nil // a partial directory cannot rule out a collision
			err = errors.Join(err, e)
		}
	}
	cloud := cloudOfMeThreadID(z.c)
	left := a.MembershipChanges()
	var plans []phoneHistoryBinding
	for _, id := range keys {
		if len(id) < 2 {
			continue
		}
		raw := id.String()[1:]
		var to model.ID
		switch id[0] {
		case 'u':
			if uid := users[raw]; validID(uid) {
				to = "u" + uid
				if uid == a.owner {
					to = cloud
				}
			}
		case 'g':
			to = groups[raw]
			if !validID(to) || left[to] || hidden.Threads[to] {
				continue
			}
			// Old clients could strip one literal g each at request,
			// partition parsing and archive insertion. A competing full
			// ID vetoes a repair, never supplies a guessed destination.
			if groups["g"+raw] != "" || groups["gg"+raw] != "" || groups["ggg"+raw] != "" {
				continue
			}
		}
		if to != "" && to != id {
			plans = append(plans, phoneHistoryBinding{id, to})
		}
	}
	priority := func(b phoneHistoryBinding) int {
		if b.current == cloud {
			return 0
		}
		if b.old[0] == 'u' {
			return 1
		}
		return 2
	}
	slices.SortStableFunc(plans, func(x, y phoneHistoryBinding) int { return priority(x) - priority(y) })
	return plans, err
}

type legacyPhoneRow struct {
	seq, ts      int64
	hidden, kind int
	mid, body    []byte
}

// Keep the old key until its last row is moved. Each committed page is
// independently restartable, even after a crash or an interrupted login.
func (a *archive) rebindPhonePage(ctx context.Context, b phoneHistoryBinding, users map[string]model.ID, limit int) (phoneRepairReport, bool, error) {
	var report phoneRepairReport
	if len(b.old) < 2 || !validTransferGlobal(b.old.String()[1:]) || validID(b.old[1:]) || limit < 1 || limit > 1024 ||
		!((b.old[0] == 'g' && validID(b.current)) || (b.old[0] == 'u' && len(b.current) > 1 && b.current[0] == 'u' && validID(b.current[1:]))) {
		return report, false, errors.New("invalid phone history binding")
	}
	src, dst := a.tag(b.old.String())[:12:12], a.tag(b.current.String())[:12:12]
	if hmac.Equal(src, dst) {
		return report, false, errors.New("ambiguous conversation binding")
	}
	if phoneHistoryDiskFull(storage.VolumeSpace(a.dir)) {
		return report, false, &TransferError{Code: TransferErrPCLowStorage, Message: "PC storage full"}
	}
	a.flushMu.Lock()
	defer a.flushMu.Unlock()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return report, false, err
	}
	defer tx.Rollback()
	var identity []byte
	if err := tx.QueryRowContext(ctx, "SELECT identity FROM thread_keys WHERE thread=?", src).Scan(&identity); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return report, true, nil
		}
		return report, false, err
	}
	rawID, err := a.aead.Open(nil, nil, identity, src)
	if err != nil || model.ID(rawID) != b.old {
		clear(rawID)
		return report, false, errors.New("old conversation index mismatch")
	}
	clear(rawID)
	rows, err := tx.QueryContext(ctx, "SELECT seq,ts,hidden,kind,mid,body FROM history WHERE thread=? ORDER BY ts DESC LIMIT ?", src, limit)
	if err != nil {
		return report, false, err
	}
	defer rows.Close()
	var page []legacyPhoneRow
	for rows.Next() {
		var row legacyPhoneRow
		if err = rows.Scan(&row.seq, &row.ts, &row.hidden, &row.kind, &row.mid, &row.body); err != nil {
			return report, false, err
		}
		page = append(page, row)
	}
	if err = rows.Err(); err != nil {
		return report, false, err
	}
	if err = rows.Close(); err != nil {
		return report, false, err
	}
	kind := a.classifyThreadKind(b.current)
	if kind == threadKindGroup {
		kind = threadKindPhoneGroup
	}
	cut, deleted := a.deletion(b.current)
	seal := a.aead.Seal(nil, nil, []byte(b.current), dst)
	if _, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO thread_keys(thread,identity) VALUES(?,?)", dst, seal); err != nil {
		return report, false, err
	}
	var dstIdentity []byte
	if err = tx.QueryRowContext(ctx, "SELECT identity FROM thread_keys WHERE thread=?", dst).Scan(&dstIdentity); err != nil {
		return report, false, err
	}
	destID, err := a.aead.Open(nil, nil, dstIdentity, dst)
	if err != nil || model.ID(destID) != b.current {
		clear(destID)
		return report, false, errors.New("destination conversation index mismatch")
	}
	clear(destID)
	// UPDATE bypasses the normal BEFORE INSERT recall-alias trigger. Apply
	// exactly the same condition here. A delete-for-me applies to its own
	// original ID only, never to an unrelated global-ID collision.
	move, err := tx.PrepareContext(ctx, `UPDATE OR IGNORE history SET thread=?1,kind=?2,body=?3
		WHERE seq=?4 AND thread=?5 AND (global_mid IS NULL OR NOT EXISTS (
			SELECT 1 FROM history t WHERE t.thread=?1 AND t.mid=history.global_mid AND t.hidden=1))`)
	if err != nil {
		return report, false, err
	}
	defer move.Close()
	drop, err := tx.PrepareContext(ctx, "DELETE FROM history WHERE seq=? AND thread=?")
	if err != nil {
		return report, false, err
	}
	defer drop.Close()
	for _, row := range page {
		if ctx.Err() != nil {
			return report, false, ctx.Err()
		}
		if len(row.mid) != 16 || row.hidden < 0 || row.hidden > 2 || (row.kind != threadKindDirect && row.kind != threadKindPhoneGroup && row.kind != threadKindGroup && row.kind != threadKindCloud) {
			return report, false, errors.New("invalid legacy row")
		}
		if row.hidden != 0 {
			// Tombstones have no message body. Move their original keyed ID,
			// preserving delete-for-me (2) over recall (1).
			if _, err = tx.ExecContext(ctx, `INSERT INTO history(thread,mid,ts,hidden,kind) VALUES(?,?,?,?,?)
				ON CONFLICT(thread,mid) DO UPDATE SET hidden=MAX(history.hidden,excluded.hidden),body=NULL`, dst, row.mid, row.ts, row.hidden, kind); err != nil {
				return report, false, err
			}
			if row.hidden == 1 {
				if _, err = tx.ExecContext(ctx, "UPDATE history SET hidden=1,body=NULL WHERE thread=? AND global_mid=? AND hidden=0", dst, row.mid); err != nil {
					return report, false, err
				}
			}
			report.Hidden++
		} else {
			plain, e := a.aead.Open(nil, nil, row.body, append(src, row.mid...))
			if e != nil {
				return report, false, e
			}
			var msg inbox.Message
			e = json.Unmarshal(plain, &msg)
			clear(plain)
			if e != nil || msg.ID == "" || !hmac.Equal(a.tag(msg.ID), row.mid) || (msg.ThreadID != "" && msg.ThreadID != b.old.String()) || msg.At != row.ts {
				return report, false, errors.New("invalid legacy message binding")
			}
			if deleted && cut.Covers(msg.At, msg.ID) {
				report.Hidden++
			} else {
				msg.ThreadID = b.current.String()
				if uid := users[msg.UID]; validID(uid) {
					msg.UID = uid.String()
					msg.Self = uid == a.owner
				}
				if msg.Self {
					msg.UID = a.owner.String()
				}
				body, e := json.Marshal(msg)
				if e != nil {
					return report, false, e
				}
				enc := a.aead.Seal(nil, nil, body, append(dst, row.mid...))
				clear(body)
				res, e := move.ExecContext(ctx, dst, kind, enc, row.seq, src)
				if e != nil {
					return report, false, e
				}
				n, e := res.RowsAffected()
				if e != nil {
					return report, false, e
				}
				if n == 1 {
					report.Moved++
					continue
				}
				// An existing live copy or a deletion always wins. Never drop a
				// row merely because an unrelated SQLite constraint fired.
				var existing int
				if err = tx.QueryRowContext(ctx, `SELECT hidden FROM history WHERE thread=?1 AND
					(mid=?2 OR (hidden=1 AND mid=(SELECT global_mid FROM history WHERE seq=?3 AND thread=?4)))
					ORDER BY hidden DESC LIMIT 1`, dst, row.mid, row.seq, src).Scan(&existing); err != nil {
					return report, false, err
				}
				if existing == 0 && kind == threadKindPhoneGroup {
					if _, err = tx.ExecContext(ctx, "UPDATE history SET kind=? WHERE thread=? AND mid=? AND kind IN (0,1)", kind, dst, row.mid); err != nil {
						return report, false, err
					}
				}
				if existing != 0 {
					report.Hidden++
				} else {
					report.Duplicate++
				}
			}
		}
		if _, err = drop.ExecContext(ctx, row.seq, src); err != nil {
			return report, false, err
		}
	}
	done := len(page) < limit
	if done {
		if _, err = tx.ExecContext(ctx, "DELETE FROM thread_keys WHERE thread=?1 AND NOT EXISTS(SELECT 1 FROM history WHERE thread=?1)", src); err != nil {
			return report, false, err
		}
		report.Threads = 1
	}
	if err = tx.Commit(); err != nil {
		return phoneRepairReport{}, false, err
	}
	return report, done, nil
}

func (a *archive) repairPhoneHistory(ctx context.Context, z *zaloTransferAPI, progress func(phoneRepairReport)) (phoneRepairReport, error) {
	var report phoneRepairReport
	if a == nil || z == nil || z.c == nil || z.c.SelfID() != a.owner || a.owner == "" {
		return report, ErrTransferAccountMismatch
	}
	keys, err := a.legacyPhoneKeys(ctx)
	if err != nil || len(keys) == 0 {
		return report, err
	}
	plans, planErr := z.legacyPhoneBindings(ctx, a, keys)
	report.Pending = len(keys)
	if len(plans) == 0 {
		return report, planErr
	}
	// The owner is usually absent from the direct conversation list. Without
	// this lookup every restored sent message can appear on the wrong side.
	self, err := z.globalUsers(ctx, []model.ID{a.owner})
	if err != nil {
		return report, err
	}
	if self[a.owner.String()] == "" {
		return report, errors.New("owner partition unavailable")
	}
	z.identityCache.mu.Lock()
	users := make(map[string]model.ID, len(z.identityCache.users))
	for k, v := range z.identityCache.users {
		users[k] = v
	}
	z.identityCache.mu.Unlock()
	cloud := cloudOfMeThreadID(z.c)
	if cloud != "" {
		a.SetCloudThread(cloud)
	}
	for _, p := range plans {
		if p.current == cloud {
			if err := a.ensureDocumentJob(cloud); err != nil {
				return report, err
			}
		}
		for {
			if p.old[0] == 'g' {
				a.membershipMu.Lock()
				left := a.membership[p.current]
				a.membershipMu.Unlock()
				if left {
					break
				}
			}
			part, done, e := a.rebindPhonePage(ctx, p, users, 384)
			if e != nil {
				return report, e
			}
			report.Moved += part.Moved
			report.Duplicate += part.Duplicate
			report.Hidden += part.Hidden
			if done {
				report.Threads++
				report.Pending--
				if p.current == cloud {
					if err := a.syncDocumentHistory(ctx, z.c, true); err != nil {
						planErr = errors.Join(planErr, err)
					}
				}
				if progress != nil {
					progress(report)
				}
				break
			}
			// Yield the single writer between transactions to live messages.
			select {
			case <-ctx.Done():
				return report, ctx.Err()
			case <-time.After(3 * time.Millisecond):
			}
		}
	}
	return report, planErr
}

// Run after login, off the SDL thread. Missing memberships remain untouched.
// No socket operations, read receipts or notification events are generated.
func (n *network) repairImportedThreads(ctx context.Context, a *archive) {
	if n == nil || n.c == nil || a == nil || n.closed.Load() {
		return
	}
	var api *zaloTransferAPI
	if mgr := existingPhoneTransferForNetwork(n); mgr != nil {
		api, _ = mgr.api.(*zaloTransferAPI)
	}
	if api == nil || api.c != n.c {
		api = NewZaloTransferAPI(n.c)
	}
	refresh := func() {
		n.postTransferCompletion(func() {
			if n.currentArchive() == a {
				n.refreshTransferredHistory()
			}
		})
	}
	// Startup resumes pending SendToMe jobs with the phone checkpoint, so
	// this legacy rebind pass cannot race it or acknowledge the phone again.
	var last time.Time
	report, err := a.repairPhoneHistory(ctx, api, func(r phoneRepairReport) {
		if r.Threads == 1 || time.Since(last) > 30*time.Second {
			refresh()
			last = time.Now()
		}
	})
	if ctx.Err() != nil {
		return
	}
	if report.Threads > 1 {
		refresh()
	}
	if err != nil {
		n.postTransferCompletion(func() {
			if n.currentArchive() == a {
				notice("Một số hội thoại cũ chưa được khôi phục. Ứng dụng sẽ thử lại khi mở lần sau.")
			}
		})
	}
}
