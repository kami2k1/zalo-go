package desktop

import (
	"errors"
	"strings"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

const (
	seenRetrySetting = "seen_retry_v1"
	maxPendingSeen   = 4096
	maxSeenAttempts  = 26 // the next delay already exceeds the largest valid account window
)

// PC queues the first retry immediately. Further failures use consecutive
// Fibonacci numbers in 30-second units (1, 2, 3, 5, ...). The normal send
// throttle and the account's absolute deadline still apply.
func seenRetryDelay(failures uint8) time.Duration {
	if failures <= 1 {
		return 0
	}
	prev, next := 30*time.Second, 60*time.Second
	for i := uint8(2); i < min(failures, maxSeenAttempts); i++ {
		prev, next = next, prev+next
	}
	return prev
}

// The account archive stores only wire metadata for reads that passed the
// presentation gate. Unopened arrivals and delivery notifications stay in RAM.
type savedSeenRetry struct {
	Thread                          model.ID
	Message                         receiptMessage
	ConfirmedMS, RetryAtMS, Expires int64
	Attempts                        uint8
}

type savedSeenQueue struct {
	Owner model.ID
	Items []savedSeenRetry
}

func (a *outgoingActivity) evictUnconfirmedSeen(opened bool) bool {
	var fallback receiptKey
	for k, v := range a.pending {
		if v.confirmedMS != 0 {
			continue
		}
		if !v.opened {
			delete(a.pending, k)
			return true
		}
		fallback = k
	}
	if opened && fallback.thread != "" {
		delete(a.pending, fallback)
		return true
	}
	return false
}

func (a *outgoingActivity) confirmSeen(k receiptKey, now time.Time) {
	if v, ok := a.pending[k]; ok && v.confirmedMS == 0 {
		v.confirmedMS = now.UnixMilli()
		a.pending[k] = v
		a.confirmedCount++
		a.retryDirty = true
	}
}

func (a *outgoingActivity) removeSeen(k receiptKey) {
	if a.pending[k].confirmedMS > 0 {
		a.confirmedCount--
		a.retryDirty = true
	}
	delete(a.pending, k)
}

func (n *network) applyReceiptSharing(opt shareActivity) {
	n.sharing.updateSharing(opt)
	n.saveSeenRetries()
}

// Called on the desktop thread after the session's workers have exited.
// An acknowledgement that succeeded after the final frame must not replay.
func (n *network) finishSeenRetries(signingOut bool) {
	if n == nil || n.archive == nil {
		return
	}
	if signingOut {
		_ = n.archive.QueueSetting(seenRetrySetting, nil)
		return
	}
	n.consumeReceiptResult(time.Now(), true)
	n.saveSeenRetries()
}

func (n *network) canRetrySeen(err error) bool {
	if n.c == nil || !retryableSeenError(err) {
		return false
	}
	policy := n.c.ReceiptConfig()
	var api *zalo.APIError
	if errors.As(err, &api) && api != nil {
		return policy.CanRetrySeenCode(api.ErrorCode)
	}
	return policy.SeenRetryWindow() > 0
}

func (n *network) seenRetryExpired(v incomingReceipt, now time.Time) bool {
	return n.c == nil || seenExpiredAt(v, now.UnixMilli(), n.c.ReceiptConfig().SeenRetryWindow().Milliseconds())
}

func seenExpiredAt(v incomingReceipt, now, window int64) bool {
	return window <= 0 || v.confirmedMS <= 0 || v.confirmedMS > now ||
		now-v.confirmedMS >= window || v.expires > 0 && now >= v.expires
}

func (n *network) saveSeenRetries() {
	a := &n.sharing
	if !a.retryDirty || n.archive == nil || n.c == nil || n.archive.owner == "" || n.archive.owner != n.c.SelfID() {
		return
	}
	q := savedSeenQueue{Owner: n.archive.owner}
	for _, v := range a.pending {
		if v.confirmedMS > 0 {
			q.Items = append(q.Items, savedSeenRetry{v.thread, v.msg, v.confirmedMS, v.retryAtMS, v.expires, v.attempts})
		}
	}
	var payload any
	if len(q.Items) > 0 {
		payload = q
	}
	if n.archive.QueueSetting(seenRetrySetting, payload) == nil {
		a.retryDirty = false
	}
}

func (r savedSeenRetry) valid(owner model.ID) bool {
	m := r.Message
	if r.Attempts > maxSeenAttempts || r.Expires < 0 || r.RetryAtMS < 0 || !validID(m.Global) ||
		!validID(m.Sender) || m.Sender == owner || m.Client == "" || len(m.Client) > 128 ||
		m.Type == "" || len(m.Type) > 128 || m.Type.IsHistoryControl() || m.Timestamp <= 0 {
		return false
	}
	if strings.HasPrefix(r.Thread.String(), "u") {
		return r.Thread.String() == "u"+m.Sender.String() && (m.Dest == "0" || m.Dest == owner)
	}
	return validID(r.Thread) && m.Dest == r.Thread
}

func (n *network) restoreSeenRetries(now time.Time) {
	if n.archive == nil || n.c == nil || n.archive.owner == "" || n.archive.owner != n.c.SelfID() {
		return
	}
	var q savedSeenQueue
	if n.archive.readSettingQueued(seenRetrySetting, &q) != nil || len(q.Items) == 0 {
		return
	}
	a := &n.sharing
	window := n.c.ReceiptConfig().SeenRetryWindow().Milliseconds()
	if personal().Sharing.Seen && q.Owner == n.archive.owner && len(q.Items) <= maxPendingSeen && window > 0 {
		for _, item := range q.Items {
			v := incomingReceipt{generation: a.generation.Load(), thread: item.Thread, msg: item.Message, expires: item.Expires, opened: true,
				retry: item.Attempts > 0, confirmedMS: item.ConfirmedMS, retryAtMS: item.RetryAtMS, attempts: item.Attempts}
			if !item.valid(q.Owner) || seenExpiredAt(v, now.UnixMilli(), window) || isCloudOfMeThread(n.c, v.thread) || n.isE2EE(v.thread) {
				continue
			}
			a.stageSeen(v)
		}
	}
	if a.confirmedCount != len(q.Items) {
		a.retryDirty = true
		n.saveSeenRetries()
	}
}

// Only the successful ReadDisplayed call can qualify a read while offline.
// A message merely queued from the socket has no such proof.
func (n *network) keepOfflineDisplayed(r inbox.Row) {
	if n.c == nil || !personal().Sharing.Seen || n.c.ReceiptConfig().SeenRetryWindow() <= 0 {
		return
	}
	now := time.Now()
	a := &n.sharing
	confirm := func(mid model.ID, client string) {
		k := receiptKey{r.ID, mid}
		if v, ok := a.pending[k]; ok && v.opened && v.msg.Client == client {
			a.confirmSeen(k, now)
		}
	}
	if len(r.UnreadReceipts) == 0 {
		confirm(model.ID(r.LastID), r.LastClientID)
	} else {
		for _, ref := range r.UnreadReceipts {
			confirm(ref.Global, ref.Client)
		}
	}
	n.saveSeenRetries()
}

// A deadline belongs to a previously presented batch. It must neither block
// the currently visible chat nor poll a locked or still unknown conversation.
func (n *network) nextSeenRetry(now time.Time, prune bool) (model.ID, time.Time) {
	a := &n.sharing
	if a.confirmedCount == 0 || groups == nil || groups.store == nil || n.c == nil || screenLock.open() ||
		!personal().Sharing.Seen || connectionDown.Load() {
		return "", time.Time{}
	}
	ms := now.UnixMilli()
	window := n.c.ReceiptConfig().SeenRetryWindow().Milliseconds()
	var thread model.ID
	var earliest time.Time
	for k, v := range a.pending {
		if v.confirmedMS == 0 {
			continue
		}
		if seenExpiredAt(v, ms, window) || isCloudOfMeThread(n.c, k.thread) || n.isE2EE(k.thread) {
			if prune {
				a.removeSeen(k)
			}
			continue
		}
		if n.isHiddenLockedAt(k.thread, now) {
			continue
		}
		dueMS := max(v.retryAtMS, v.confirmedMS)
		if !prune {
			// Wake once at expiry to forget the record even when the next
			// attempt is scheduled beyond its lifetime.
			dueMS = min(dueMS, v.confirmedMS+window)
			if v.expires > 0 {
				dueMS = min(dueMS, v.expires)
			}
		}
		due := time.UnixMilli(dueMS)
		if !earliest.IsZero() && !due.Before(earliest) && (!prune || due.After(now)) {
			continue
		}
		if !due.After(now) {
			known, allowed := groups.store.SeenRetryAllowed(k.thread, k.mid, v.msg.Timestamp)
			if !known {
				continue
			}
			if !allowed {
				if prune {
					a.removeSeen(k)
				}
				continue
			}
		}
		if earliest.IsZero() || due.Before(earliest) {
			earliest, thread = due, k.thread
		}
	}
	return thread, earliest
}

func (n *network) seenRetryDeadline(now time.Time) time.Time {
	a := &n.sharing
	if a.confirmedCount == 0 || a.incoming == nil || a.sending != nil || !a.enabled.Load() || n.wg == nil || n.ctx == nil || n.ctx.Err() != nil {
		return time.Time{}
	}
	_, due := n.nextSeenRetry(now, false)
	if !due.IsZero() && due.Before(a.next) {
		due = a.next
	}
	return due
}

func (n *network) seenCandidates(now time.Time) (model.ID, map[receiptKey]incomingReceipt) {
	a := &n.sharing
	thread, due := n.nextSeenRetry(now, true)
	if thread != "" && !due.After(now) {
		candidates := make(map[receiptKey]incomingReceipt)
		for k, v := range a.pending {
			if k.thread == thread && v.confirmedMS > 0 && v.retryAtMS <= now.UnixMilli() {
				candidates[k] = v
			}
		}
		return thread, candidates
	}
	view, visible := n.focusedSeenView()
	if !visible {
		return "", nil
	}
	thread = view.row.ID
	candidates := make(map[receiptKey]incomingReceipt)
	for k, v := range a.pending {
		if k.thread == thread && v.opened && v.confirmedMS == 0 {
			candidates[k] = v
		}
	}
	for _, h := range view.hits {
		if k, v, ok := view.visibleSeen(a, h); ok && v.confirmedMS == 0 {
			candidates[k] = v
		}
	}
	return thread, candidates
}
