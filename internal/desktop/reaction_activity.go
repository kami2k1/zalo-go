package desktop

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
)

// Reaction envelopes have independent IDs. No code here modifies message
// unread counts, normal read receipts, or the outgoing message status.
type reactionNotice struct {
	key           receiptKey
	generation    uint64
	read, removed bool
}

type reactionResult struct {
	reads     []event.ReactionRead
	seen      receiptKey
	delivered []receiptKey
	err       error
}

type reactionActivity struct {
	incoming                   chan reactionNotice
	pending, delivered         map[receiptKey]bool
	cleared                    map[model.ID]model.ID
	candidate                  receiptKey
	seenDue, deliverDue, retry time.Time
	result                     <-chan reactionResult
	reconcile                  bool
}

func (n *network) listenReactionActivity(add func(func())) {
	ch := make(chan reactionNotice, 512)
	n.sharing.reactions.incoming = ch
	push := func(v reactionNotice) {
		if n.closed.Load() || v.key.thread == "" || !validID(v.key.mid) || trimZeroMID(v.key.mid.String()) == "0" {
			return
		}
		select {
		case ch <- v:
			wakeUI()
		default:
		}
	}
	add(n.c.Handle.OnReaction(func(_ context.Context, v event.Reaction) {
		if !n.sharing.enabled.Load() || v.IsSelf || v.SenderID == n.c.SelfID() || !validID(v.SenderID) {
			return
		}
		id := activityID(v.GroupID, true)
		if !v.IsGroup {
			id = directThreadID(n.c, v.SenderID, false)
		}
		push(reactionNotice{key: receiptKey{id, v.ReactMsgID}, generation: n.sharing.generation.Load(), removed: v.RType == -1})
	}))
	add(n.c.Handle.OnReactionRead(func(_ context.Context, v event.ReactionRead) {
		push(reactionNotice{key: receiptKey{activityID(v.ConvID, v.IsGroup), v.LastReactionID}, read: true})
	}))
}

func (r *reactionActivity) reset(opt shareActivity) {
	if !opt.Seen {
		r.pending = nil
		r.seenDue = time.Time{}
		r.candidate = receiptKey{}
	}
	if !opt.Delivered {
		r.delivered = nil
		r.deliverDue = time.Time{}
	}
}

func (r *reactionActivity) clearThrough(key receiptKey) {
	if r.cleared == nil {
		r.cleared = make(map[model.ID]model.ID)
	}
	if compareMID(r.cleared[key.thread].String(), key.mid.String()) >= 0 {
		return
	}
	if len(r.cleared) >= 2048 {
		for id := range r.cleared {
			delete(r.cleared, id)
			break
		}
	}
	r.cleared[key.thread] = key.mid
	for k := range r.pending {
		if k.thread == key.thread && compareMID(k.mid.String(), key.mid.String()) <= 0 {
			delete(r.pending, k)
		}
	}
}

func (r *reactionActivity) deadline() time.Time {
	if r.result != nil {
		return time.Time{}
	}
	if !r.retry.IsZero() {
		return r.retry
	}
	return earlierDeadline(r.seenDue, r.deliverDue)
}

func (r *reactionActivity) visible(v chatReadView) receiptKey {
	var key receiptKey
	for _, h := range v.reactions {
		if !h.m.Self || !v.visible(h) || h.m.LastPeerReaction == "" {
			continue
		}
		k := receiptKey{v.row.ID, model.ID(h.m.LastPeerReaction)}
		if r.pending[k] && (key.mid == "" || compareMID(k.mid.String(), key.mid.String()) > 0) {
			key = k
		}
	}
	return key
}

func (n *network) drainReactions(now time.Time) {
	r := &n.sharing.reactions
	if n.closed.Load() || n.ctx == nil || n.wg == nil || n.c == nil || r.incoming == nil {
		return
	}
	if r.result == nil && len(r.incoming) == 0 && len(r.pending) == 0 && len(r.delivered) == 0 && r.seenDue.IsZero() && r.retry.IsZero() {
		return
	}
	opt := personal().Sharing
	r.reset(opt)
	if r.result != nil {
		select {
		case done := <-r.result:
			r.result = nil
			for _, v := range done.reads {
				r.clearThrough(receiptKey{activityID(v.ConvID, v.IsGroup), v.LastReactionID})
			}
			if done.err != nil && retryableSeenError(done.err) {
				r.retry = now.Add(3 * time.Second)
			} else {
				if done.seen.thread != "" {
					if done.err == nil {
						r.clearThrough(done.seen)
					} else {
						delete(r.pending, done.seen)
					}
				}
				for _, key := range done.delivered {
					delete(r.delivered, key)
				}
				if len(r.delivered) == 0 {
					r.deliverDue = time.Time{}
				}
			}
		default:
		}
	}
	for i := len(r.incoming); i > 0; i-- {
		v := <-r.incoming
		k := v.key
		if v.read {
			r.clearThrough(k)
			continue
		}
		if v.generation != n.sharing.generation.Load() || n.isE2EE(k.thread) || isCloudOfMeThread(n.c, k.thread) {
			continue
		}
		if opt.Delivered && len(r.delivered) < 2048 {
			if r.delivered == nil {
				r.delivered = make(map[receiptKey]bool)
			}
			if r.deliverDue.IsZero() {
				r.deliverDue = now.Add(30 * time.Minute)
			}
			r.delivered[k] = true
		}
		if opt.Seen && !v.removed && len(r.pending) < 2048 && compareMID(k.mid.String(), r.cleared[k.thread].String()) > 0 {
			if r.pending == nil {
				r.pending = make(map[receiptKey]bool)
			}
			r.pending[k] = true
		}
	}
	if r.result != nil || connectionDown.Load() || now.Before(r.retry) {
		return
	}
	r.retry = time.Time{}
	if r.reconcile && len(r.pending) > 0 {
		r.reconcile = false
		threads := map[model.ID]bool{}
		for key := range r.pending {
			if !n.isE2EE(key.thread) {
				threads[key.thread] = true
			}
		}
		if len(threads) > 0 {
			n.startReactionRequest(func(ctx context.Context, c *zalo.Client) reactionResult {
				return reactionResult{reads: fetchReactionCursors(ctx, c, threads)}
			})
			return
		}
	}
	var visible receiptKey
	if opt.Seen && len(r.pending) > 0 {
		if view, ok := n.focusedSeenView(); ok {
			visible = r.visible(view)
		}
	}
	if visible != r.candidate {
		r.candidate = visible
		r.seenDue = time.Time{}
		if visible.thread != "" {
			r.seenDue = now.Add(100 * time.Millisecond)
		}
	}
	if !r.seenDue.IsZero() && !now.Before(r.seenDue) && visible.thread != "" {
		r.seenDue = time.Time{}
		r.candidate = receiptKey{}
		n.startReactionRequest(func(ctx context.Context, c *zalo.Client) reactionResult {
			var err error
			ids := []model.ID{visible.mid}
			if strings.HasPrefix(visible.thread.String(), "u") {
				_, err = c.Message.ReactSeen(ctx, zalo.ReactReceiptReq{SenderID: resolveDirectPeer(c, visible.thread), ReactInfos: ids})
			} else {
				_, err = c.Group.ReactSeen(ctx, zalo.GroupReactReceiptReq{GroupID: visible.thread, ReactInfos: ids})
			}
			return reactionResult{seen: visible, err: err}
		})
		return
	}
	if len(r.delivered) == 0 || now.Before(r.deliverDue) {
		return
	}
	var batch []receiptKey
	var ids []model.ID
	var group model.ID
	for k := range r.delivered {
		if n.isE2EE(k.thread) || isCloudOfMeThread(n.c, k.thread) {
			delete(r.delivered, k)
			continue
		}
		dest := k.thread
		if strings.HasPrefix(dest.String(), "u") {
			dest = ""
		}
		if len(batch) > 0 && dest != group {
			continue
		}
		group = dest
		batch = append(batch, k)
		ids = append(ids, k.mid)
		if len(batch) >= 100 {
			break
		}
	}
	if len(batch) == 0 {
		r.deliverDue = time.Time{}
		return
	}
	n.startReactionRequest(func(ctx context.Context, c *zalo.Client) reactionResult {
		var err error
		if group != "" {
			_, err = c.Group.ReactDelivered(ctx, zalo.GroupReactReceiptReq{GroupID: group, ReactInfos: ids})
		} else {
			_, err = c.Message.ReactDelivered(ctx, zalo.ReactReceiptReq{ReactInfos: ids})
		}
		return reactionResult{delivered: batch, err: err}
	})
}

func (n *network) startReactionRequest(fn func(context.Context, *zalo.Client) reactionResult) {
	ch := make(chan reactionResult, 1)
	n.sharing.reactions.result = ch
	n.wg.Go(func() {
		ctx, cancel := context.WithTimeout(n.backgroundSyncContext(), 12*time.Second)
		defer cancel()
		ch <- fn(ctx, n.c)
		wakeUI()
	})
}

func fetchReactionCursors(ctx context.Context, c *zalo.Client, threads map[model.ID]bool) []event.ReactionRead {
	var out []event.ReactionRead
	for batch := 0; batch < 10 && len(threads) > 0 && ctx.Err() == nil; batch++ {
		var req zalo.LastSeenReactReq
		allow := map[model.ID]bool{}
		for id := range threads {
			if strings.HasPrefix(id.String(), "u") {
				if len(req.UserIDs) >= 50 {
					continue
				}
				req.UserIDs = append(req.UserIDs, resolveDirectPeer(c, id))
			} else {
				if len(req.GroupIDs) >= 50 {
					continue
				}
				req.GroupIDs = append(req.GroupIDs, id)
			}
			allow[id] = true
			delete(threads, id)
		}
		raw, err := c.Message.GetLastSeenReact(ctx, req)
		if err != nil {
			break
		}
		var resp struct {
			Rows []json.RawMessage `json:"clearUnreadInfo"`
		}
		if json.Unmarshal(decodeObject(raw), &resp) != nil {
			continue
		}
		for _, item := range resp.Rows {
			if v, ok := event.DecodeReactionRead(item); ok && allow[activityID(v.ConvID, v.IsGroup)] {
				out = append(out, v)
			}
		}
	}
	return out
}

func (p previewResult) dispatchReactionReads(ctx context.Context, c *zalo.Client) {
	if c == nil || c.Handle == nil {
		return
	}
	for _, read := range p.reactionReads {
		_ = c.Handle.Dispatch(ctx, read)
	}
}
