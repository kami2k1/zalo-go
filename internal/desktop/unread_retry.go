package desktop

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"sync/atomic"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// The preview worker and a standalone cursor retry share n.preloading. Only
// one can own this state until its completion channel hands it back to SDL.
// A reconnect may occur during either HTTP request, hence the atomic timestamp.
type unreadRetryState struct {
	pending     []model.ID
	checked     map[model.ID]string
	due         time.Time
	backoff     unreadLookupBackoff
	reconnectNS atomic.Int64
	consumedNS  int64
	done        chan bool
}

type unreadLookupBackoff struct {
	timeout, stop, unavailable int
}

func (b *unreadLookupBackoff) next(err error) time.Duration {
	step := func(index *int, values ...time.Duration) time.Duration {
		d := values[*index]
		*index = min(*index+1, len(values)-1)
		return d
	}
	jitter := func(window time.Duration) time.Duration {
		return time.Second + time.Duration(rand.Int64N(window.Milliseconds()))*time.Millisecond
	}
	var api *zalo.APIError
	if errors.As(err, &api) {
		switch api.ErrorCode {
		case -69:
			return step(&b.stop, 30*time.Minute, time.Hour) + jitter(10*time.Minute)
		case 112:
			return step(&b.unavailable, 5*time.Second, 10*time.Second, 20*time.Second, 40*time.Second, time.Minute)
		}
	}
	var networkErr net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &networkErr) && networkErr.Timeout()) {
		return step(&b.timeout, 10*time.Second, 40*time.Second, 5*time.Minute, 30*time.Minute) + jitter(10*time.Second)
	}
	return time.Hour
}

func (r *unreadRetryState) reconnected(now time.Time) {
	r.reconnectNS.Store(now.Add(2 * time.Second).UnixNano())
}

func (n *network) unreadRetryDeadline() time.Time {
	r := &n.unreadRetry
	if n.preloading || n.preloadAgain || len(r.pending) == 0 || n.closed.Load() || n.ctx == nil || n.ctx.Err() != nil ||
		n.wg == nil || n.c == nil || groups == nil || groups.store == nil || connectionDown.Load() {
		return time.Time{}
	}
	if ns := r.reconnectNS.Load(); ns != r.consumedNS {
		return time.Unix(0, ns)
	}
	return r.due
}

// Revalidate membership and privacy against the current directory. A reconnect
// also runs get-last-msgs; only new or changed heads should join the failed IDs.
func (n *network) unreadRetryIDs(rows []inbox.Row, order []int, includeFresh bool) []model.ID {
	r := &n.unreadRetry
	heads := make(map[model.ID]string, len(order))
	for _, i := range order {
		if row := rows[i]; n.canReconcileUnread(row) {
			heads[row.ID] = row.LastID
		}
	}
	ids := make([]model.ID, 0, len(r.pending))
	for _, id := range r.pending {
		if _, ok := heads[id]; ok {
			ids = append(ids, id)
			delete(heads, id)
		}
	}
	if includeFresh {
		for _, id := range n.unreadReconcileIDs(rows, order) {
			if head, ok := heads[id]; ok {
				if checked, done := r.checked[id]; !done || checked != head {
					ids = append(ids, id)
				}
			}
		}
	}
	return ids
}

var errUnreadWaiting = errors.New("get-last-seen: retry scheduled")

func (n *network) lookupUnreadCursors(s *inbox.Store, retry bool) error {
	r := &n.unreadRetry
	rows, order, _ := s.Snapshot(nil, nil)
	ns := r.reconnectNS.Load()
	var ids []model.ID
	if retry || len(r.pending) > 0 {
		ids = n.unreadRetryIDs(rows, order, !retry)
		due := r.due
		if ns != r.consumedNS {
			due = time.Unix(0, ns)
		}
		if !retry && len(ids) > 0 && time.Now().Before(due) {
			r.pending = ids
			return errUnreadWaiting
		}
	} else {
		ids = n.unreadReconcileIDs(rows, order)
		r.checked = nil
	}
	r.consumedNS = ns
	var seen []unreadLastSeenInfo
	var err error
	if len(ids) > 0 {
		ctx, cancel := context.WithTimeout(n.ctx, 15*time.Second)
		seen, r.pending, err = fetchUnreadBatches(ctx, n.c, ids)
		cancel()
	} else {
		r.pending = nil
	}
	for _, item := range seen {
		s.ReconcileLastSeen(item.ThreadID, item.LastMsgID.String())
	}
	if err == nil || n.ctx.Err() != nil {
		r.pending, r.checked, r.due, r.backoff = nil, nil, time.Time{}, unreadLookupBackoff{}
		return err
	}
	if len(ids) > len(r.pending) {
		// At least one batch succeeded. Reset the delay before scoring a
		// subsequent failure and remember heads even for empty replies.
		r.backoff = unreadLookupBackoff{}
		if r.checked == nil {
			r.checked = make(map[model.ID]string)
		}
		// A fresh head on an earlier, successful thread may have arrived
		// during this retry. Only advance the IDs we actually requested.
		completed := make(map[model.ID]bool, len(ids))
		for _, id := range ids {
			completed[id] = true
		}
		for _, id := range r.pending {
			delete(completed, id)
		}
		for _, i := range order {
			row := rows[i]
			if completed[row.ID] {
				r.checked[row.ID] = row.LastID
			}
		}
	}
	r.due = time.Now().Add(r.backoff.next(err))
	return err
}

func (n *network) tickUnreadRetry(now time.Time) bool {
	r := &n.unreadRetry
	select {
	case ok := <-r.done:
		r.done = nil
		n.preloading = false
		if p := n.reloadProgress.Load(); ok && p != nil && p.complete && p.seenPending {
			updated := *p
			updated.seenPending = false
			if updated.failed == 0 && updated.pending == 0 {
				updated.stage = fmt.Sprintf("Đã cập nhật · %d tin mới", updated.added)
			}
			n.publishReload(updated)
		}
		return true
	default:
	}
	if due := n.unreadRetryDeadline(); due.IsZero() || now.Before(due) {
		return false
	}
	n.preloading = true
	done := make(chan bool, 1)
	r.done = done
	s := groups.store
	n.wg.Go(func() {
		done <- n.lookupUnreadCursors(s, true) == nil
		wakeUI()
	})
	return true
}
