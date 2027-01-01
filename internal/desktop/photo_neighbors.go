package desktop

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
	arrivals               []inbox.Message
	latest                 inbox.Message
	revision               uint64
	dirty                  bool
}

const photoNeighborsPerSide = 20

// A media query returns the nearest pictures in time, even when several
// pages of ordinary text lie in between. The SQL cursor is a storage tag,
// not a presentation key. Finish timestamp ties on both sides of the
// cursor before trimming to the twenty closest images in either direction.
func readPhotoNeighbors(ctx context.Context, a *archive, thread model.ID, anchor inbox.Message) ([]inbox.Message, error) {
	return scanPhotoNeighbors(ctx, a, thread, anchor, nil)
}

func scanPhotoNeighbors(ctx context.Context, a *archive, thread model.ID, anchor inbox.Message, progress func([]inbox.Message)) ([]inbox.Message, error) {
	if a == nil || thread == "" || anchor.ID == "" || anchor.At <= 0 || anchor.Transient ||
		(anchor.ThreadID != "" && !sameViewerThread(anchor.ThreadID, thread.String())) {
		return nil, nil
	}
	now := time.Now().UnixMilli()
	const chunk = 4 * inbox.MaxPage
	limit := time.Now().Add(2500 * time.Millisecond)
	if deadline, ok := ctx.Deadline(); ok && deadline.Before(limit) {
		limit = deadline
	}
	type cursor struct {
		msg  inbox.Message
		done bool
	}
	cursors := [2]cursor{{msg: anchor}, {msg: anchor}}
	var before, after []inbox.Message
	take := func(m inbox.Message) {
		if compareViewerTime(m, anchor, false) < 0 {
			before = append(before, m)
		} else {
			after = append(after, m)
		}
	}
	sortSide := func(rows []inbox.Message, forward bool) []inbox.Message {
		slices.SortFunc(rows, func(a, b inbox.Message) int {
			if forward {
				return compareViewerTime(a, b, false)
			}
			return compareViewerTime(b, a, false)
		})
		if len(rows) > photoNeighborsPerSide {
			clear(rows[photoNeighborsPerSide:])
			rows = rows[:photoNeighborsPerSide]
		}
		return rows
	}
	snapshot := func() ([]inbox.Message, error) {
		out := make([]inbox.Message, 0, len(before)+1+len(after))
		for i := len(after) - 1; i >= 0; i-- {
			out = append(out, after[i])
		}
		out = append(out, anchor)
		out = append(out, before...)
		if err := a.redact(ctx, thread, out); err != nil {
			return nil, err
		}
		return out, nil
	}
	lastCount := 0
	for round := 0; !cursors[0].done || !cursors[1].done; round++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		for side := range cursors {
			c := &cursors[side]
			if c.done {
				continue
			}
			forward := side == 1
			page, err := a.windowLimit(ctx, thread, c.msg, forward, chunk)
			if err != nil {
				return nil, err
			}
			if forward {
				slices.Reverse(page)
			}
			for _, m := range page {
				if m.ID == "" || m.ID == anchor.ID || m.Transient || !messageSearchable(m, now) || !sameViewerThread(m.ThreadID, thread.String()) || !viewerRailMedia(m, m.Kind()) {
					continue
				}
				if _, ok := buildPhotoEntry(m, -1); ok {
					take(m)
				}
			}
			if len(page) < chunk {
				c.done = true
				continue
			}
			next := page[len(page)-1]
			c.done = next.ID == "" || next.At == c.msg.At && next.ID == c.msg.ID
			c.msg = next
		}
		before, after = sortSide(before, false), sortSide(after, true)
		if len(before) == photoNeighborsPerSide && cursors[0].msg.At < before[len(before)-1].At {
			cursors[0].done = true
		}
		if len(after) == photoNeighborsPerSide && cursors[1].msg.At > after[len(after)-1].At {
			cursors[1].done = true
		}
		if cursors[0].done && cursors[1].done || !time.Now().Before(limit) {
			break
		}
		count := len(before) + len(after)
		if progress != nil && count > lastCount {
			rows, err := snapshot()
			if err != nil {
				return nil, err
			}
			progress(rows)
			lastCount = count
		}
		// Sparse chats should neither starve neighboring slides nor keep a
		// CPU core busy while their archive is scanned in the background.
		if round >= 3 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(8 * time.Millisecond):
			}
		}
	}
	return snapshot()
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
	n := v.nearby
	n.revision = n.store.Revision()
	n.latest = inbox.Message{At: m.At, ID: m.ID, GlobalID: m.GlobalID}
	if head, _, err := n.store.Page(slot, -1, 1); err == nil && len(head) > 0 && compareViewerTime(head[0], n.latest, false) > 0 {
		n.latest = inbox.Message{At: head[0].At, ID: head[0].ID, GlobalID: head[0].GlobalID}
	}
	online.wg.Go(func() {
		defer cancel()
		defer close(ch)
		publish := func(rows []inbox.Message) {
			select {
			case <-ch:
			default:
			}
			ch <- rows
			wakeUI()
		}
		if page, err := scanPhotoNeighbors(ctx, a, tid, m, publish); err == nil {
			publish(page)
		}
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
	case rows, ok := <-n.pending:
		if !ok {
			n.pending = nil
			return false
		}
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
			if (m.ID == current.ID || samePromotedPhoto(current, m)) && (m.ThreadID == "" || sameViewerThread(m.ThreadID, n.thread.String())) {
				n.live = slices.Clone(visible)
				n.dirty = true
				break
			}
		}
	}
	rev := n.store.Revision()
	if n.dirty || rev != n.revision {
		if rev != n.revision {
			n.liveArrivals(slot)
		}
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
		if len(n.arrivals) > 0 {
			n.merged = mergeHistory(n.merged, n.arrivals)
		}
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
