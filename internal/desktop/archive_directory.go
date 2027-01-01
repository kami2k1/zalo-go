package desktop

import (
	"context"
	"crypto/hmac"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

const directoryKey = "chat-names/v1"

type storedThread struct {
	ID   model.ID
	Name string
	Left bool
	// Source is the local archive key of the preview. Only Last may be
	// used to page cloud history. Older versions only stored Last.
	Source   string                `json:",omitempty"`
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
		v.Source = r.LastID
		if inbox.IsProvisionalID(r.LastID, r.LastClientID, r.LastGlobalID) || inbox.IsProvisionalID(r.LastGlobalID, "", "") {
			v.Last = ""
		} else if r.LastGlobalID != "" && r.LastGlobalID != "0" {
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
	checkpoints := make(map[int]inbox.UnreadCheckpoint)
	if err := a.mergeUnreadCheckpoints(&names, checkpoints); err != nil {
		return nil, err
	}
	// A legacy fallback ID looks like an ordinary number. Check just the
	// keyed row when neither the directory nor a distinct global ID
	// establishes the source. Never scan the history at startup.
	lookup, err := a.reader().Prepare("SELECT body FROM history WHERE thread=? AND mid=? AND hidden=0")
	if err != nil {
		return nil, err
	}
	defer lookup.Close()
	cursors := make(map[model.ID]string, len(names))
	for i := range names {
		v := &names[i]
		verified := v.Source != "" && v.Last != ""
		state, hasState := checkpoints[i]
		if hasState {
			verified = verified && v.Source == state.Head && v.Last == state.Last
			v.Source, v.Last = state.Head, state.Last
			v.Left, v.Unread, v.Receipts = state.Left, state.Count, state.Receipts
		}
		if err := a.repairDirectoryCursor(lookup, v, verified); err != nil {
			return nil, err
		}
		if v.Last == "" && v.Unread > 0 && !v.Left {
			// A long run of phone-only rows can exceed the bounded lookup.
			// An earlier confirmed incoming receipt still proves that a real
			// message was present. Do not lose its badge on restart.
			for j := len(v.Receipts) - 1; j >= 0; j-- {
				r := v.Receipts[j]
				mid, global := r.Global.String(), r.Watermark()
				if !validID(r.Global) || !validID(model.ID(global)) || inbox.IsProvisionalID(mid, r.Client, global) {
					continue
				}
				var body []byte
				if err := lookup.QueryRow(a.tag(v.ID.String())[:12], a.tag(mid)).Scan(&body); err != nil {
					if errors.Is(err, sql.ErrNoRows) {
						continue
					}
					return nil, err
				}
				v.Source, v.Last = mid, global
				break
			}
		}
		if hasState {
			if state.Read == state.Head && state.Head != v.Source {
				// Reading a phone-only preview cannot clear later server IDs.
				state.Read = v.Source
			}
			state.Head, state.Last = v.Source, v.Last
			s.SeedUnread(state)
		}
		if v.Last != "" && len(v.Last) <= 128 {
			cursors[v.ID] = v.Last
		}
	}
	s.SetReplayCursors(cursors)
	return names, nil
}

func (a *archive) repairDirectoryCursor(lookup *sql.Stmt, v *storedThread, verified bool) error {
	source := v.Source
	if source == "" {
		source = v.Last
	}
	if source == "" {
		return nil
	}
	pending := v.Last == "" || inbox.IsProvisionalID(source, "", "") || inbox.IsProvisionalID(v.Last, "", "")
	if !pending && (verified || source != v.Last) && !a.isCloudThread(v.ID) {
		return nil
	}
	thread := a.tag(v.ID.String())[:12:12]
	mid := a.tag(source)
	var enc []byte
	var head inbox.Message
	if err := lookup.QueryRow(thread, mid).Scan(&enc); err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		// Last in the old cache may be a genuine global alias. Confirm
		// that alias on its own index. A deleted fallback leaves no proof.
		if !pending && v.Source == "" {
			var present int
			err = a.reader().QueryRow("SELECT 1 FROM history WHERE thread=? AND global_mid=? AND hidden=0 LIMIT 1", thread, mid).Scan(&present)
			if err == nil {
				return nil
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		v.Source, v.Last = "", ""
		return nil
	}
	raw, err := a.aead.Open(nil, nil, enc, append(thread, mid...))
	if err != nil {
		return err
	}
	err = json.Unmarshal(raw, &head)
	clear(raw)
	if err != nil {
		return err
	}
	if !pending && !head.HasProvisionalID() && !inbox.IsProvisionalID(head.GlobalID, "", "") && !a.hiddenHistoryRow(v.ID, head) {
		return nil
	}
	// Stay below the saved head. A newer arrival can already be in the
	// archive without being included in the directory's unread count.
	m, err := a.serverMessageBefore(context.Background(), v.ID, head)
	if err != nil {
		return err
	}
	v.Source, v.Last = m.ID, m.GlobalMsgID()
	return nil
}

func unreadAAD(tag []byte) []byte {
	return append([]byte("unread/v1/"), tag...)
}

func (a *archive) mergeUnreadCheckpoints(names *[]storedThread, checkpoints map[int]inbox.UnreadCheckpoint) error {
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
		checkpoints[i] = state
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
		var hiddenHeads []model.ID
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
			if a.hiddenHistoryRow(id, m) {
				hiddenHeads = append(hiddenHeads, id)
				continue
			}
			v := known[id]
			s.RestorePreview(id, v.Name, v.Left, m)
			if !v.Left && !m.Recalled && !m.Transient && m.Expires == 0 && (m.HasProvisionalID() || compareMID(m.GlobalMsgID(), v.Last) >= 0) {
				// Old directories stored only a count. Recover the verified
				// last incoming message without guessing which older history was read.
				if len(v.Receipts) == 0 && v.Unread > 0 && !m.Self && !m.SkipUnread && !m.HasProvisionalID() && m.GlobalMsgID() == v.Last && (m.ThreadID == "" || m.ThreadID == id.String()) {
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
		// Release the directory cursor before looking behind a filtered
		// preview. A read-only archive may have a single connection.
		for _, id := range hiddenHeads {
			page, err := a.windowLimit(ctx, id, inbox.Message{}, false, 1)
			if err != nil {
				return err
			}
			if len(page) == 0 {
				continue
			}
			v, m := known[id], page[0]
			s.RestorePreview(id, v.Name, v.Left, m)
			if !v.Left && v.Last == m.GlobalMsgID() && !m.Transient && !m.Recalled && !m.Expired {
				s.RestoreUnread(id, v.Last, v.Unread, v.Receipts...)
			}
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
