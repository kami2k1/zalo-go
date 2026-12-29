package main

import (
	"context"
	"crypto/hmac"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

const directoryKey = "chat-names/v1"

type storedThread struct {
	ID       model.ID
	Name     string
	Left     bool
	Last     string                `json:",omitempty"`
	Unread   uint64                `json:",omitempty"`
	Receipts []inbox.UnreadReceipt `json:",omitempty"`
}
type directoryWriter struct {
	startedEmpty bool
	next         time.Time
	pending      <-chan error
	lastRevision uint64
	loading      chan error
	broken       bool
}

func storedNames(rows []inbox.Row) []storedThread {
	saved := make([]storedThread, 0, len(rows))
	for _, r := range rows {
		if r.ID == "" || r.Name == "" && !r.Left && r.LastID == "" {
			continue
		}
		v := storedThread{ID: r.ID, Name: r.Name, Left: r.Left, Last: r.LastID}
		if r.LastTransient || r.LastE2EE || r.IsE2EE {
			v.Last = ""
			saved = append(saved, v)
			continue
		}
		if r.LastGlobalID != "" {
			v.Last = r.LastGlobalID
		}
		if !r.Left && !r.MarkOnly && !r.LastRecalled {
			v.Unread = r.Unread
			if r.Unread > 0 {
				v.Receipts = r.UnreadReceipts
			}
		}
		saved = append(saved, v)
	}
	return saved
}
func (n *network) openDirectory(s *inbox.Store) {
	if n.archive == nil {
		return
	}
	var empty bool
	if n.archive.db.QueryRowContext(n.ctx, "SELECT NOT EXISTS(SELECT 1 FROM history WHERE hidden=0)").Scan(&empty) == nil {
		n.directory.startedEmpty = empty
	}
	ch := make(chan error, 1)
	n.directory.loading = ch
	names, err := n.archive.loadDirectoryCursors(s)
	if err != nil {
		ch <- err
		return
	}
	n.wg.Go(func() { ch <- n.archive.restoreDirectoryRows(n.ctx, s, names) })
}
func (n *network) saveDirectory(now time.Time) {
	if n.archive == nil || n.wg == nil {
		return
	}
	w := &n.directory
	if w.broken {
		return
	}
	if w.loading != nil {
		select {
		case e := <-w.loading:
			w.loading = nil
			if e != nil {
				w.broken = true
				notice("Chưa đọc được danh sách hội thoại trên máy")
				return
			}
		default:
			return
		}
	}
	if w.pending != nil {
		select {
		case e := <-w.pending:
			w.pending = nil
			if e != nil {
				w.lastRevision = 0
				notice("Chưa lưu được tên hội thoại")
			}
		default:
			return
		}
	}
	if now.Before(w.next) || w.lastRevision == groups.rev || len(groups.rows) == 0 {
		return
	}
	w.next = now.Add(30 * time.Second)
	w.lastRevision = groups.rev
	names := storedNames(groups.rows)
	ch := make(chan error, 1)
	w.pending = ch
	a, store := n.archive, groups.store
	n.wg.Go(func() {
		err := a.writeSetting(directoryKey, names)
		ch <- err
		if err == nil {
			n.verifyMissingPreviews(n.ctx, a, store, names)
		}
	})
}
func (a *archive) restoreDirectory(ctx context.Context, s *inbox.Store) error {
	names, err := a.loadDirectoryCursors(s)
	if err != nil {
		return err
	}
	return a.restoreDirectoryRows(ctx, s, names)
}

func (a *archive) loadDirectoryCursors(s *inbox.Store) ([]storedThread, error) {
	var names []storedThread
	if err := a.readSetting(directoryKey, &names); err != nil {
		return nil, err
	}
	if len(names) > inbox.MaxGroups {
		return nil, errors.New("invalid directory length")
	}
	// The periodic name cache may be older than the last committed message
	// transaction, including when the application did not shut down cleanly.
	if err := a.mergeUnreadCheckpoints(s, &names); err != nil {
		return nil, err
	}
	cursors := make(map[model.ID]string, len(names))
	for _, v := range names {
		if v.Last != "" && len(v.Last) <= 128 {
			cursors[v.ID] = v.Last
		}
	}
	s.SetReplayCursors(cursors)
	return names, nil
}

func unreadAAD(tag []byte) []byte {
	return append([]byte("unread/v1/"), tag...)
}

func (a *archive) mergeUnreadCheckpoints(s *inbox.Store, names *[]storedThread) error {
	rows, err := a.reader().Query(`SELECT u.thread,u.body FROM thread_unread u
		WHERE EXISTS (SELECT 1 FROM history h WHERE h.thread=u.thread AND h.hidden=0)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	slots := make(map[model.ID]int, len(*names))
	for i, v := range *names {
		slots[v.ID] = i
	}
	for rows.Next() {
		var tag, enc []byte
		if err := rows.Scan(&tag, &enc); err != nil {
			return err
		}
		raw, err := a.aead.Open(nil, nil, enc, unreadAAD(tag))
		if err != nil {
			return err
		}
		var state inbox.UnreadCheckpoint
		err = json.Unmarshal(raw, &state)
		clear(raw)
		if err != nil {
			return err
		}
		if !validID(model.ID(strings.TrimPrefix(state.ID.String(), "u"))) || !hmac.Equal(a.tag(state.ID.String())[:12], tag) ||
			state.Last == "" || state.Head == "" || len(state.Last) > 128 || len(state.Head) > 128 || len(state.Receipts) > inbox.MaxSeenBatch {
			continue
		}
		i, found := slots[state.ID]
		if !found {
			if len(*names) >= inbox.MaxGroups {
				continue
			}
			i = len(*names)
			*names = append(*names, storedThread{ID: state.ID})
			slots[state.ID] = i
		}
		v := &(*names)[i]
		v.Left, v.Last, v.Unread, v.Receipts = state.Left, state.Last, state.Count, state.Receipts
		s.SeedUnread(state)
	}
	return rows.Err()
}

func (a *archive) restoreDirectoryRows(ctx context.Context, s *inbox.Store, names []storedThread) error {
	known := map[model.ID]storedThread{}
	for _, v := range names {
		known[v.ID] = v
	}
	// Previous versions already have a keyed index but no identity table.
	// Populate missing bindings for conversations known from a prior run.
	if e := a.indexKnownThreads(ctx, names); e != nil {
		return e
	}
	var after []byte = []byte{}
	for {
		rows, e := a.reader().QueryContext(ctx, "SELECT k.thread,k.identity,h.mid,h.body FROM thread_keys k JOIN history h ON h.seq=(SELECT seq FROM history WHERE thread=k.thread AND hidden=0 ORDER BY ts DESC,mid DESC LIMIT 1) WHERE k.thread>? ORDER BY k.thread LIMIT 64", after)
		if e != nil {
			return e
		}
		count := 0
		for rows.Next() {
			var tag, encID, mid, body []byte
			if e = rows.Scan(&tag, &encID, &mid, &body); e != nil {
				break
			}
			count++
			after = tag
			raw, err := a.aead.Open(nil, nil, encID, tag)
			if err != nil {
				e = err
				break
			}
			id := model.ID(raw)
			clear(raw)
			if !validID(model.ID(strings.TrimPrefix(id.String(), "u"))) || !hmac.Equal(a.tag(id.String())[:12], tag) {
				continue
			}
			raw, err = a.aead.Open(nil, nil, body, append(tag[:len(tag):len(tag)], mid...))
			if err != nil {
				e = err
				break
			}
			var m inbox.Message
			err = json.Unmarshal(raw, &m)
			clear(raw)
			if err != nil {
				e = err
				break
			}
			v := known[id]
			s.RestorePreview(id, v.Name, v.Left, m)
			if !v.Left && !m.Recalled && !m.Transient && m.Expires == 0 && compareMID(m.GlobalMsgID(), v.Last) >= 0 {
				// Old directories stored only a count. Recover the verified
				// last incoming message without guessing which older history was read.
				if len(v.Receipts) == 0 && v.Unread > 0 && !m.Self && !m.SkipUnread && m.GlobalMsgID() == v.Last && (m.ThreadID == "" || m.ThreadID == id.String()) {
					typ := m.Details().Type
					if typ == "" {
						typ = model.MsgTypeText
					}
					dest := id
					if strings.HasPrefix(id.String(), "u") {
						dest = "0"
					}
					v.Receipts = []inbox.UnreadReceipt{{ReceiptInfo: inbox.ReceiptInfo{Client: m.ClientID, Global: model.ID(m.ID), Sender: model.ID(m.UID), Dest: dest, Type: typ, St: -1, At: -1, Cmd: -1, Timestamp: m.At}, Cursor: m.GlobalID}}
				}
				s.RestoreUnread(id, v.Last, v.Unread, v.Receipts...)
			}
		}
		if e == nil {
			e = rows.Err()
		}
		rows.Close()
		if e != nil {
			return e
		}
		if count < 64 {
			return nil
		}
	}
}
func (a *archive) indexKnownThreads(ctx context.Context, names []storedThread) error {
	for len(names) > 0 {
		chunk := names[:min(128, len(names))]
		names = names[len(chunk):]
		tx, e := a.db.BeginTx(ctx, nil)
		if e != nil {
			return e
		}
		for _, v := range chunk {
			tag := a.tag(v.ID.String())[:12:12]
			blob := a.aead.Seal(nil, nil, []byte(v.ID), tag)
			if _, e = tx.ExecContext(ctx, "INSERT OR IGNORE INTO thread_keys(thread,identity) SELECT ?,? WHERE EXISTS (SELECT 1 FROM history WHERE thread=?)", tag, blob, tag); e != nil {
				tx.Rollback()
				return e
			}
		}
		if e = tx.Commit(); e != nil {
			return e
		}
	}
	return nil
}
