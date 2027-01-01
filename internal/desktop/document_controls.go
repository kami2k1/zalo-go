package desktop

import (
	"context"
	"crypto/hmac"
	"encoding/json"
	"errors"
	"maps"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// The key belongs to this account's sealed preferences. This is a view over
// old data, not a request to erase history. Neither an envelope nor a row
// identified by that envelope is rewritten during recovery.
const documentControlKey = "documents/control-view/v1"

type documentControlIndex struct {
	Thread    model.ID
	Owner     model.ID
	Envelopes map[string]bool
	Targets   map[string]string // original message ID -> confirmed client ID
}

type documentControlView struct {
	mu       sync.Mutex
	index    atomic.Pointer[documentControlIndex]
	writable bool
}

func newDocumentControlIndex(id, owner model.ID) *documentControlIndex {
	return &documentControlIndex{Thread: id, Owner: owner, Envelopes: make(map[string]bool), Targets: make(map[string]string)}
}

// Only the self-authored, single-message form for this exact SendToMe
// conversation can hide an original. Never promote a conversation-wide
// boundary, an alias, a client-only match or a delete-for-everyone event.
func (v *documentControlIndex) observe(m model.Message) bool {
	if m.MsgType != model.MsgTypeDelete || m.IsGroup || m.IsE2EE || !validID(m.MsgID) ||
		(m.UIDFrom != "0" && m.UIDFrom != v.Owner) || m.TTL != 0 {
		return false
	}
	peer := model.ID(strings.TrimPrefix(v.Thread.String(), "u"))
	if !validID(peer) || m.IDTo != peer && m.IDTo != v.Thread && m.IDTo != v.Owner && m.IDTo != "0" {
		return false
	}
	changed := !v.Envelopes[m.MsgID.String()]
	v.Envelopes[m.MsgID.String()] = true
	for _, x := range m.DeleteTargets() {
		if !x.SinglePrivate() || !validID(x.GlobalMsgID) || !validID(x.ClientMsgID) || x.GlobalMsgID == m.MsgID ||
			x.UIDFrom != "0" && x.UIDFrom != v.Owner || x.UIDTo != peer && x.UIDTo != v.Thread {
			continue
		}
		key, cid := x.GlobalMsgID.String(), x.ClientMsgID.String()
		if prior, ok := v.Targets[key]; ok {
			if prior == cid || prior == "" {
				continue
			}
			// Contradictory commands cannot identify one private target safely.
			cid = ""
		}
		v.Targets[key] = cid
		changed = true
	}
	return changed
}

func (v *documentControlIndex) hidden(id model.ID, mid, cli, uid string, self bool) bool {
	if v == nil || id != v.Thread || mid == "" {
		return false
	}
	return self && cli != "" && (uid == "0" || uid == v.Owner.String()) && v.Targets[mid] == cli
}

func (a *archive) DocumentHidden(id model.ID, mid, cli, uid string, self bool) bool {
	return a != nil && a.documents.index.Load().hidden(id, mid, cli, uid, self)
}

func (a *archive) hiddenDocumentRow(id model.ID, m inbox.Message) bool {
	return (m.ThreadID == "" || m.ThreadID == id.String()) && a.DocumentHidden(id, m.ID, m.ClientID, m.UID, m.Self)
}

func (a *archive) hiddenHistoryRow(id model.ID, m inbox.Message) bool {
	if a.hiddenDocumentRow(id, m) {
		return true
	}
	if !strings.Contains(m.Extra, "chat.delete") && !strings.Contains(m.Extra, "chat.undo") {
		return false
	}
	return m.Details().Type.IsHistoryControl()
}

func (a *archive) documentEnvelope(id model.ID, mid model.ID) bool {
	if a == nil {
		return false
	}
	v := a.documents.index.Load()
	return v != nil && id == v.Thread && v.Envelopes[mid.String()]
}

// Called by the archive-opening worker before the store or outbox attaches.
// The first upgrade scans only the SendToMe thread through its keyed index.
// Later launches load the saved IDs. The diagnostic path is strictly read-only.
func (a *archive) prepareDocumentView(ctx context.Context, id model.ID, write bool) error {
	if a == nil || !validID(a.owner) || !strings.HasPrefix(id.String(), "u") || !validID(model.ID(id.String()[1:])) {
		return nil
	}
	a.SetCloudThread(id)
	a.documents.mu.Lock()
	defer a.documents.mu.Unlock()
	var cached documentControlIndex
	if err := a.readSettingQueued(documentControlKey, &cached); err != nil {
		return err
	}
	if cached.Thread == id && cached.Owner == a.owner && cached.Envelopes != nil && cached.Targets != nil {
		a.documents.writable = write
		a.documents.index.Store(&cached)
		return nil
	}
	view := newDocumentControlIndex(id, a.owner)
	tag := a.tag(id.String())[:12:12]
	rows, err := a.reader().QueryContext(ctx, "SELECT mid,body FROM history WHERE thread=? AND hidden=0", tag)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var mid, body []byte
		if err = rows.Scan(&mid, &body); err != nil {
			return err
		}
		raw, e := a.aead.Open(nil, nil, body, append(tag, mid...))
		if e != nil {
			return e
		}
		var m inbox.Message
		e = json.Unmarshal(raw, &m)
		clear(raw)
		if e != nil {
			return e
		}
		if !strings.Contains(m.Extra, string(model.MsgTypeDelete)) || m.ThreadID != "" && m.ThreadID != id.String() ||
			m.Recalled || m.Transient || m.Expired || m.Expires != 0 {
			continue
		}
		x := m.Details()
		if x.Type != model.MsgTypeDelete {
			continue
		}
		if !hmac.Equal(mid, a.tag(m.ID)) {
			return errors.New("inconsistent archived control identity")
		}
		// Even a malformed control is not a bubble. It provides no proof that
		// any other message should disappear.
		view.Envelopes[m.ID] = true
		if !m.Self || x.PayloadOmitted {
			continue
		}
		view.observe(model.Message{MsgType: x.Type, MsgID: model.ID(m.ID), UIDFrom: model.ID(m.UID), IDTo: id, RawContent: x.Payload})
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	a.documents.writable = write
	a.documents.index.Store(view)
	if write {
		return a.QueueSetting(documentControlKey, view)
	}
	return nil
}

// Keep journal and view readers lock-free. Publishing a new immutable map
// is necessary only if a page actually changes the set of instructions.
func (a *archive) RecordDocumentDeletes(id model.ID, events []model.Message) bool {
	if a == nil || len(events) == 0 {
		return false
	}
	a.documents.mu.Lock()
	defer a.documents.mu.Unlock()
	old := a.documents.index.Load()
	if old == nil || old.Thread != id || old.Owner != a.owner {
		return false
	}
	next := &documentControlIndex{Thread: id, Owner: a.owner, Envelopes: maps.Clone(old.Envelopes), Targets: maps.Clone(old.Targets)}
	changed := false
	for _, e := range events {
		changed = next.observe(e) || changed
	}
	if !changed {
		return false
	}
	a.documents.index.Store(next)
	if a.documents.writable {
		if err := a.QueueSetting(documentControlKey, next); err != nil {
			a.failed.Store(true)
		}
	}
	return true
}
