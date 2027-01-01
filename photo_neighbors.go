package main

import (
	"context"
	"slices"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// A detached photo window keeps its own conversation and cursor. Never use
// the selected chat's history loader to populate this local window.
type photoNeighbors struct {
	owner                  *network
	archive                *archive
	store                  *inbox.Store
	thread                 model.ID
	cancel                 context.CancelFunc
	pending                <-chan []inbox.Message
	archived, live, merged []inbox.Message
	revision               uint64
	dirty                  bool
}

const (
	photoNeighborsPerSide = 20
	// A text-only chat may contain millions of rows. Keep work on opening
	// one image bounded while allowing several intervening pages of text.
	photoNeighborScanPages = 16
)

// The archive's indexed (timestamp, message tag) cursor is strict at both
// ends, including for many messages in the same millisecond.
func readPhotoNeighbors(ctx context.Context, a *archive, thread model.ID, anchor inbox.Message) ([]inbox.Message, error) {
	if a == nil || thread == "" || anchor.ID == "" || anchor.At <= 0 || anchor.Transient ||
		(anchor.ThreadID != "" && !sameViewerThread(anchor.ThreadID, thread.String())) {
		return nil, nil
	}
	now := time.Now().UnixMilli()
	sides := [2][]inbox.Message{}
	for side := range sides {
		newer := side == 1
		cursor := anchor
		for range photoNeighborScanPages {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			page, err := a.window(ctx, thread, cursor, newer)
			if err != nil {
				return nil, err
			}
			if newer {
				slices.Reverse(page)
			}
			for _, m := range page {
				if m.ID == anchor.ID || m.ID == "" || m.Transient || m.DeletedForMe || m.Recalled || m.Expired || m.Expire(now) ||
					!sameViewerThread(m.ThreadID, thread.String()) {
					continue
				}
				if m.Thumb == "" && !isViewerMediaType(m.Details().Type) {
					continue
				}
				if _, ok := buildPhotoEntry(m, -1); !ok {
					continue
				}
				sides[side] = append(sides[side], m)
				if len(sides[side]) >= photoNeighborsPerSide {
					break
				}
			}
			if len(page) < inbox.MaxPage || len(sides[side]) >= photoNeighborsPerSide {
				break
			}
			next := page[len(page)-1]
			if next.ID == "" || (next.At == cursor.At && next.ID == cursor.ID) {
				break
			}
			cursor = next
		}
	}
	slices.Reverse(sides[1])
	out := append(sides[1], anchor)
	out = append(out, sides[0]...)
	if err := a.redact(ctx, thread, out); err != nil {
		return nil, err
	}
	return out, nil
}

// The selected album item may expire independently from the enclosing
// message. Validate both before touching a cached rail or opening SQLite.
func (v *photoViewer) hasLiveAnchor(now int64) bool {
	return v != nil && messageSearchable(v.message, now) && messageSearchable(v.entry.message, now)
}

func (v *photoViewer) startNeighbors(slot int) {
	if v.nearby != nil || v.sample >= 0 || v.panelSource != nil || v.message.ID == "" || v.message.At <= 0 ||
		v.message.Transient || !v.hasLiveAnchor(viewerNowFn().UnixMilli()) ||
		online == nil || online.ctx == nil || online.wg == nil || online.closed.Load() || groups == nil ||
		groups.store == nil || slot < 0 || slot >= len(groups.rows) {
		return
	}
	row := groups.rows[slot]
	if row.ID == "" || row.Left || row.Removed || !chatAccess(row.ID) || screenLock.open() {
		return
	}
	a := online.currentArchive()
	if a == nil {
		return
	}
	ctx, cancel := context.WithTimeout(online.ctx, 3*time.Second)
	ch := make(chan []inbox.Message, 1)
	v.nearby = &photoNeighbors{owner: online, archive: a, thread: row.ID, store: groups.store, cancel: cancel, pending: ch, dirty: true}
	m, tid := v.message, row.ID
	online.wg.Go(func() {
		defer cancel()
		page, err := readPhotoNeighbors(ctx, a, tid, m)
		if err != nil {
			page = nil
		}
		ch <- page
		wakeUI()
	})
}

func (n *photoNeighbors) active(slot int) bool {
	return n != nil && online == n.owner && !n.owner.closed.Load() && n.owner.ctx.Err() == nil &&
		n.owner.currentArchive() == n.archive && groups != nil && groups.store == n.store && slot >= 0 &&
		slot < len(groups.rows) && groups.rows[slot].ID == n.thread && !groups.rows[slot].Left &&
		!groups.rows[slot].Removed && !screenLock.open() && chatAccess(n.thread)
}

func (v *photoViewer) pollNeighbors() bool {
	n := v.nearby
	if n == nil || n.pending == nil {
		return false
	}
	select {
	case rows := <-n.pending:
		n.pending = nil
		if len(rows) == 0 || !n.active(conversationSlotForMessage(v.message)) {
			return false
		}
		for _, m := range rows {
			if m.ID == v.message.ID && (m.DeletedForMe || m.Recalled || m.Expired) {
				v.message.DeletedForMe = true
				return true
			}
		}
		n.archived, n.dirty = rows, true
		return true
	default:
		return false
	}
}

// Keep a snapshot of the timeline that was visible when the viewer opened.
// A later selection, a different account or a stale newest page cannot replace
// that snapshot. Only parse cards again when the underlying messages change.
func (n *photoNeighbors) page(slot int, current inbox.Message, visible []inbox.Message) ([]inbox.Message, bool) {
	if !n.active(slot) {
		return nil, false
	}
	if !slices.Equal(n.live, visible) && len(visible) > 0 {
		for _, m := range visible {
			if m.ID == current.ID && (m.ThreadID == "" || sameViewerThread(m.ThreadID, n.thread.String())) {
				n.live = slices.Clone(visible)
				n.dirty = true
				break
			}
		}
	}
	rev := n.store.Revision()
	if n.dirty || rev != n.revision {
		n.dirty, n.revision = false, rev
		// A tombstone wins over either copy. mergeHistory normally drops
		// deletions, which would otherwise let the archived copy reappear.
		hidden := make(map[string]bool)
		for _, page := range [][]inbox.Message{n.live, n.archived} {
			for _, m := range page {
				if m.Recalled || m.DeletedForMe || m.Expired {
					hidden[m.ID] = true
				}
			}
		}
		n.merged = mergeHistory(slices.Clone(n.live), n.archived)
		n.merged = slices.DeleteFunc(n.merged, func(m inbox.Message) bool {
			return hidden[m.ID] || m.ThreadID != "" && !sameViewerThread(m.ThreadID, n.thread.String())
		})
		n.store.ApplyChanges(slot, n.merged)
		if hidden[current.ID] {
			current.DeletedForMe = true
			n.merged = []inbox.Message{current}
		}
	}
	return n.merged, true
}

// Keep the previous rail in view between two rapid arrow presses. The
// worker will extend it around the new anchor without retaining the old
// request, its renderer or a reference to an unrelated conversation.
func (v *photoViewer) resumeNeighbors(previous *photoNeighbors) {
	slot := conversationSlotForMessage(v.message)
	if !previous.active(slot) || v.panelSource != nil || v.message.ID == "" {
		return
	}
	for i, m := range previous.merged {
		if m.ID != v.message.ID || m.At != v.message.At || m.Recalled || m.DeletedForMe || m.Expired {
			continue
		}
		v.startNeighbors(slot)
		if v.nearby != nil {
			from, to := max(0, i-photoNeighborsPerSide), min(len(previous.merged), i+photoNeighborsPerSide+1)
			v.nearby.archived = slices.Clone(previous.merged[from:to])
		}
		return
	}
}
