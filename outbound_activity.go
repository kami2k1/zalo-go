package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

const (
	keepAliveInterval   = 2 * time.Minute
	activePingInterval  = 60 * time.Second
	idleDeactiveTimeout = 180 * time.Second
	statusHydrateTTL    = 30 * time.Second
)

type shareActivity struct {
	Typing, Delivered, Seen bool
	DefaultsApplied         bool `json:",omitempty"`
}

type presencePhase uint8

const (
	presenceInit presencePhase = iota
	presenceFgActive
	presenceBgActive
	presenceDeactive
)

type threadReceiptWatermark struct {
	deliveredMaxID string
	seenMaxID      string
	seenMaxTS      int64
	seenPeers      map[model.ID]bool
	deliveredPeers map[model.ID]bool
}

type receiptMessage = inbox.ReceiptInfo
type incomingReceipt struct {
	generation    uint64
	thread        model.ID
	msg           receiptMessage
	expires       int64
	opened, retry bool
}
type receiptBatch struct {
	thread model.ID
	seen   bool
	retry  bool
	items  []receiptMessage
}
type outgoingActivity struct {
	enabled            atomic.Bool
	generation         atomic.Uint64
	incoming           chan incomingReceipt
	pending            map[receiptKey]incomingReceipt
	delivered          []incomingReceipt
	next, typingDue    time.Time
	sending            <-chan error
	inFlightSeen       map[receiptKey]incomingReceipt
	retries            int
	keepAliveNext      time.Time
	keepAliveDone      <-chan error
	recentlyTyped      model.ID
	lastWarn           time.Time
	presenceState      presencePhase
	lastInteraction    time.Time
	activePingNext     time.Time
	activePingDone     <-chan error
	deactiveDone       <-chan error
	lastActivePingSent time.Time
	deactiveSent       bool
}

func defaultSeenReceiptAllowed() bool {
	snap := desktopOS.accountSettings.getSnapshot()
	if len(snap.Raw) > 0 {
		if raw, ok := snap.Raw["display_seen_status"]; ok && len(raw) > 0 {
			if n, ok := desktopJSONInt64(raw); ok {
				return n != 0
			}
			var b bool
			if json.Unmarshal(raw, &b) == nil {
				return b
			}
		}
	}
	return settingsUI.privacy.DisplaySeenStatus
}

// ensureDefaultSharing enables Typing, Delivered, and Seen receipts by default
// matching Real Zalo PC when the user has not explicitly customized sharing
// settings and server privacy allows Seen status.
func ensureDefaultSharing(o *organizer) {
	if o == nil || o.Sharing.DefaultsApplied {
		return
	}
	o.Sharing.DefaultsApplied = true
	if !o.Sharing.Typing {
		o.Sharing.Typing = true
	}
	if !o.Sharing.Delivered {
		o.Sharing.Delivered = true
	}
	if !o.Sharing.Seen && defaultSeenReceiptAllowed() {
		o.Sharing.Seen = true
	}
}

func (n *network) initSharing() {
	a := &n.sharing
	a.incoming = make(chan incomingReceipt, 512)
	o := personal()
	ensureDefaultSharing(o)
	a.enabled.Store(o.Sharing.Seen || o.Sharing.Delivered)
	now := time.Now()
	a.keepAliveNext = now.Add(keepAliveInterval)
	a.lastInteraction = now
	a.deactiveSent = false
	if windowFocused && !windowHidden && !windowMinimized && !screenLock.open() {
		a.presenceState = presenceFgActive
	} else {
		a.presenceState = presenceBgActive
	}
	a.activePingNext = now.Add(activePingInterval)
	// Real Zalo PC marks presence active on login with ActiveStatusBackground (0).
	if !screenLock.open() {
		n.triggerActivePing(now, zalo.ActiveStatusBackground)
	}
	_ = n.restoreOutbox()
	if groups != nil && groups.store != nil {
		n.ensureCloudOfMe(groups.store)
	}
}

func (n *network) triggerActivePing(now time.Time, status int) bool {
	if n == nil || n.c == nil || n.c.Profile == nil || n.wg == nil || n.ctx == nil || n.closed.Load() || connectionDown.Load() || screenLock.open() {
		return false
	}
	a := &n.sharing
	if a.activePingDone != nil {
		select {
		case <-a.activePingDone:
			a.activePingDone = nil
		default:
			return false
		}
	}
	a.lastActivePingSent = now
	a.deactiveSent = false
	done := make(chan error, 1)
	a.activePingDone = done
	c := n.c
	parent := n.ctx
	n.wg.Go(func() {
		req, stop := context.WithTimeout(parent, 6*time.Second)
		err := c.Profile.PingActive(req, status)
		stop()
		select {
		case done <- err:
			wakeUI()
		default:
		}
	})
	return true
}

func (n *network) triggerDeactive(now time.Time) bool {
	if n == nil || n.c == nil || n.c.Profile == nil || n.wg == nil || n.ctx == nil || n.closed.Load() || connectionDown.Load() {
		return false
	}
	a := &n.sharing
	a.presenceState = presenceDeactive
	a.deactiveSent = true
	a.activePingNext = time.Time{}
	if a.deactiveDone != nil {
		select {
		case <-a.deactiveDone:
			a.deactiveDone = nil
		default:
			return false
		}
	}
	done := make(chan error, 1)
	a.deactiveDone = done
	c := n.c
	parent := n.ctx
	n.wg.Go(func() {
		req, stop := context.WithTimeout(parent, 5*time.Second)
		err := c.Profile.DeactiveV2(req)
		stop()
		select {
		case done <- err:
			wakeUI()
		default:
		}
	})
	return true
}

// sendDeactiveSync performs a bounded synchronous DeactiveV2 call on clean
// logout or app exit so friends immediately see the session go offline.
func (n *network) sendDeactiveSync(timeout time.Duration) {
	if n == nil || n.c == nil || n.c.Profile == nil || connectionDown.Load() {
		return
	}
	a := &n.sharing
	if a.deactiveSent {
		return
	}
	a.deactiveSent = true
	a.presenceState = presenceDeactive
	a.activePingNext = time.Time{}
	if timeout <= 0 {
		timeout = 800 * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	_ = n.c.Profile.DeactiveV2(ctx)
}

func (n *network) onPresenceForeground(now time.Time) {
	if n == nil || screenLock.open() {
		return
	}
	a := &n.sharing
	a.lastInteraction = now
	a.presenceState = presenceFgActive
	a.deactiveSent = false
	a.activePingNext = now.Add(activePingInterval)
	n.triggerActivePing(now, zalo.ActiveStatusFirstForeground)
}

func (n *network) onPresenceBackground(now time.Time) {
	if n == nil {
		return
	}
	a := &n.sharing
	if a.presenceState != presenceDeactive {
		a.presenceState = presenceBgActive
		if a.activePingNext.IsZero() && !screenLock.open() {
			a.activePingNext = now.Add(activePingInterval)
		}
	}
	notifyBackgroundState(n)
}

func (n *network) onAppLockChanged(locked bool) {
	if n == nil {
		return
	}
	now := time.Now()
	if locked {
		n.triggerDeactive(now)
		return
	}
	n.onPresenceForeground(now)
}

func (n *network) onPresenceSendMessage(now time.Time) {
	if n == nil || screenLock.open() {
		return
	}
	a := &n.sharing
	wasDeactive := a.presenceState == presenceDeactive || a.deactiveSent
	a.lastInteraction = now
	a.presenceState = presenceFgActive
	a.deactiveSent = false
	a.activePingNext = now.Add(activePingInterval)
	if wasDeactive || a.lastActivePingSent.IsZero() || now.Sub(a.lastActivePingSent) >= 5*time.Second {
		n.triggerActivePing(now, zalo.ActiveStatusKeepForeground)
	}
}

func (n *network) notePresenceInteraction(now time.Time) {
	if n == nil {
		return
	}
	a := &n.sharing
	if !a.lastInteraction.IsZero() && now.Sub(a.lastInteraction) < time.Second && a.presenceState != presenceDeactive {
		return
	}
	wasDeactive := a.presenceState == presenceDeactive
	a.lastInteraction = now
	if wasDeactive && !screenLock.open() {
		a.deactiveSent = false
		a.activePingNext = now.Add(activePingInterval)
		if windowFocused && !windowHidden && !windowMinimized {
			a.presenceState = presenceFgActive
			n.triggerActivePing(now, zalo.ActiveStatusFirstForeground)
		} else {
			a.presenceState = presenceBgActive
			n.triggerActivePing(now, zalo.ActiveStatusBackground)
		}
	}
}

func (n *network) nextPresenceDeadline(now time.Time) time.Time {
	if n == nil || n.c == nil || n.c.Profile == nil || n.wg == nil || n.ctx == nil || n.closed.Load() || connectionDown.Load() || screenLock.open() {
		return time.Time{}
	}
	a := &n.sharing
	if a.presenceState == presenceDeactive || a.deactiveSent {
		return time.Time{}
	}
	var dl time.Time
	if !a.activePingNext.IsZero() && a.activePingDone == nil {
		dl = a.activePingNext
	}
	if !a.lastInteraction.IsZero() {
		idleAt := a.lastInteraction.Add(idleDeactiveTimeout)
		if dl.IsZero() || idleAt.Before(dl) {
			dl = idleAt
		}
	}
	_ = now
	return dl
}

func (n *network) tickPresence(now time.Time) bool {
	if n == nil {
		return false
	}
	a := &n.sharing
	changed := false
	if a.activePingDone != nil {
		select {
		case <-a.activePingDone:
			a.activePingDone = nil
		default:
		}
	}
	if a.deactiveDone != nil {
		select {
		case <-a.deactiveDone:
			a.deactiveDone = nil
		default:
		}
	}
	if n.c == nil || n.c.Profile == nil || n.wg == nil || n.ctx == nil || n.closed.Load() || connectionDown.Load() {
		return changed
	}
	if screenLock.open() {
		if !a.deactiveSent {
			n.triggerDeactive(now)
		}
		return changed
	}
	if a.presenceState == presenceDeactive {
		return changed
	}
	if a.lastInteraction.IsZero() {
		return changed
	}
	idle := now.Sub(a.lastInteraction)
	if idle >= idleDeactiveTimeout {
		if !a.deactiveSent {
			n.triggerDeactive(now)
		}
		return changed
	}
	if !a.activePingNext.IsZero() && !now.Before(a.activePingNext) {
		a.activePingNext = now.Add(activePingInterval)
		status := zalo.ActiveStatusKeepBackground
		if windowFocused && !windowHidden && !windowMinimized {
			a.presenceState = presenceFgActive
			status = zalo.ActiveStatusKeepForeground
		} else {
			a.presenceState = presenceBgActive
		}
		n.triggerActivePing(now, status)
	}
	return changed
}

func (n *network) queueReceipt(id model.ID, m model.Message) {
	a := &n.sharing
	generation := a.generation.Load()
	if !a.enabled.Load() || m.IsE2EE || m.MsgType == "" || m.MsgType == model.MsgTypeUndo || !validID(m.MsgID) || !validID(m.UIDFrom) || m.CliMsgID == "" || len(m.CliMsgID) > 128 || m.TimestampMS <= 0 {
		return
	}
	if isCloudOfMeThread(n.c, id) {
		return
	}
	v := incomingReceipt{generation: generation, thread: id, msg: inbox.ReceiptFromModel(id, m), expires: inbox.Expiry(m.TimestampMS, m.TTL)}
	select {
	case a.incoming <- v:
		wakeUI()
	default:
	}
}

// One pending entry owns both its visibility requirement and its retry state.
// A live event can race the user opening a previously unread conversation.
func (a *outgoingActivity) stageSeen(v incomingReceipt) {
	if a.pending == nil {
		a.pending = make(map[receiptKey]incomingReceipt)
	}
	key := receiptKey{v.thread, v.msg.Global}
	if prev, ok := a.pending[key]; ok {
		if prev.generation == v.generation && prev.msg.Client == v.msg.Client {
			if v.opened {
				prev.opened = true
				a.pending[key] = prev
				return
			}
			v.opened, v.retry = prev.opened, prev.retry
		}
	} else if len(a.pending) >= 4096 {
		for old := range a.pending {
			delete(a.pending, old)
			break
		}
	}
	a.pending[key] = v
}

// Capture only actual unread arrivals. The history page may also contain
// arbitrary older backfill or a more recent outgoing message.
func (n *network) queueUnreadSeen(r inbox.Row) {
	if n == nil || !n.sharing.enabled.Load() || !personal().Sharing.Seen || r.Unread == 0 || r.MarkOnly || r.Left || r.IsE2EE || r.LastE2EE || r.Blocked || n.isE2EE(r.ID) || isCloudOfMeThread(n.c, r.ID) {
		return
	}
	refs := r.UnreadReceipts
	if len(refs) == 0 && !r.LastSelf && !r.LastRecalled && !r.LastTransient && !r.LastSkipUnread && r.At > 0 {
		// An old archive can have a verified preview but no saved batch.
		typ := model.MsgType(r.LastMsgType)
		if typ == "" {
			typ = model.MsgTypeText
		}
		dest := r.ID
		if r.Direct {
			dest = "0"
		}
		refs = []inbox.UnreadReceipt{{ReceiptInfo: receiptMessage{Client: r.LastClientID, Global: model.ID(r.LastID), Sender: r.LastSenderID, Dest: dest, Type: typ, St: -1, At: -1, Cmd: -1, Timestamp: r.At}, Cursor: r.LastGlobalID}}
	}
	limit := int(min(r.Unread, inbox.MaxSeenBatch))
	for _, ref := range refs[max(0, len(refs)-limit):] {
		m := ref.ReceiptInfo
		if !validID(m.Global) || !validID(m.Sender) || m.Client == "" || len(m.Client) > 128 || m.Timestamp <= 0 || m.Type == model.MsgTypeUndo || m.Type == "" {
			continue
		}
		if (!r.Direct && m.Dest != r.ID) || (r.Direct && m.Sender.String() != strings.TrimPrefix(r.ID.String(), "u")) || (n.c != nil && m.Sender == n.c.SelfID()) {
			continue
		}
		n.sharing.stageSeen(incomingReceipt{generation: n.sharing.generation.Load(), thread: r.ID, msg: m, opened: true})
	}
}

func (a *outgoingActivity) updateSharing(opt shareActivity) {
	a.generation.Add(1)
	a.enabled.Store(opt.Seen || opt.Delivered)
	if !opt.Seen {
		clear(a.pending)
		a.retries = 0
	}
	if !opt.Delivered {
		a.delivered = nil
	}
}

func sharingSettings() {
	o := personal()
	ensureDefaultSharing(o)
	d := newSheet("Trạng thái nhắn tin", nil)
	for _, x := range []struct {
		value         *bool
		title, detail string
	}{
		{&o.Sharing.Typing, "Hiển thị đang soạn tin", "Khi bạn nhập nội dung trong ô soạn"},
		{&o.Sharing.Delivered, "Gửi xác nhận đã nhận", "Khi máy này nhận được tin mới"},
		{&o.Sharing.Seen, "Gửi xác nhận đã xem", "Khi bạn xem tin mới trong cửa sổ đang hoạt động"},
	} {
		icon := "icn-todo-list-checkbox-empty"
		if *x.value {
			icon = "icn-todo-list-checkbox-checked"
		}
		d.add(icon, x.title, x.detail, func() {
			apply := func() {
				*x.value = !*x.value
				o.Sharing.DefaultsApplied = true
				if !o.save() {
					*x.value = !*x.value
					return
				}
				if online != nil && x.value != &o.Sharing.Typing {
					online.sharing.updateSharing(o.Sharing)
				}
				sharingSettings()
			}
			if *x.value {
				apply()
			} else {
				confirm(x.title+"?", x.detail+". Người khác có thể thấy trạng thái của bạn trong chat cá nhân và nhóm.", apply)
			}
		})
	}
	d.add("outline-info", "Chỉ áp dụng trên máy này", "Không gửi xác nhận cho tin E2EE hoặc lịch sử tải về", nil)
}

func (n *network) notifyTyping() {
	if n == nil || groups == nil || selected < 0 || selected >= len(groups.rows) || !personal().Sharing.Typing || n.wg == nil || n.c == nil || connectionDown.Load() || selectedBlocked() || screenLock.open() {
		return
	}
	r := groups.rows[selected]
	if r.Left || r.ID != n.current || isCloudOfMeThread(n.c, r.ID) || n.sharing.recentlyTyped == r.ID && time.Now().Before(n.sharing.typingDue) {
		return
	}
	n.sharing.recentlyTyped = r.ID
	n.sharing.typingDue = time.Now().Add(4 * time.Second)
	n.wg.Go(func() {
		ctx, cancel := context.WithTimeout(n.ctx, 3*time.Second)
		defer cancel()
		if r.Direct {
			_ = n.c.Message.Typing(ctx, model.ID(strings.TrimPrefix(r.ID.String(), "u")))
		} else {
			_ = n.c.Group.Typing(ctx, r.ID)
		}
	})
}

func keepAliveOnce(ctx context.Context, c *zalo.Client) error {
	if c == nil || c.Message == nil {
		return errors.New("client unavailable")
	}
	return c.Message.KeepAlive(ctx)
}

func (n *network) drainActivity(now time.Time) {
	a := &n.sharing
	if a.incoming == nil {
		return
	}
	if a.sending != nil {
		select {
		case err := <-a.sending:
			a.sending = nil
			retry := err != nil && retryableSeenError(err)
			for k, v := range a.inFlightSeen {
				pending, found := a.pending[k]
				if !found || pending.generation != v.generation || pending.msg.Client != v.msg.Client {
					continue
				}
				if retry {
					pending.retry = true
					a.pending[k] = pending
				} else {
					delete(a.pending, k)
				}
			}
			if !retry {
				a.retries = 0
			} else if len(a.inFlightSeen) > 0 {
				a.retries = min(a.retries+1, 6)
				a.next = now.Add(time.Second << a.retries)
			}
			a.inFlightSeen = nil
			if err != nil && now.Sub(a.lastWarn) > time.Minute {
				notice("Không gửi được xác nhận tin nhắn")
				a.lastWarn = now
			}
		default:
		}
	}
	if !a.enabled.Load() {
		return
	}
	opt := personal().Sharing
drain:
	for range 128 {
		select {
		case v := <-a.incoming:
			if v.generation != a.generation.Load() || isCloudOfMeThread(n.c, v.thread) || n.isE2EE(v.thread) {
				continue
			}
			if opt.Delivered && len(a.delivered) < 1024 {
				a.delivered = append(a.delivered, v)
			}
			if opt.Seen {
				a.stageSeen(v)
			}
		default:
			break drain
		}
	}
	if a.sending != nil || now.Before(a.next) || connectionDown.Load() {
		return
	}
	a.next = now.Add(300 * time.Millisecond)
	var batch receiptBatch
	a.inFlightSeen = nil
	if view, visible := n.focusedSeenView(); opt.Seen && len(a.pending) > 0 && visible {
		thread := view.row.ID
		candidates := make(map[receiptKey]incomingReceipt)
		for k, v := range a.pending {
			if k.thread == thread && v.opened {
				candidates[k] = v
			}
		}
		for _, h := range view.hits {
			if k, v, ok := view.visibleSeen(a, h); ok {
				candidates[k] = v
			}
		}
		ordered := make([]incomingReceipt, 0, len(candidates))
		for k, v := range candidates {
			if v.expires > 0 && v.expires <= now.UnixMilli() || groups.store != nil && groups.store.WasRecalled(k.thread, v.msg.Global) {
				delete(a.pending, k)
				continue
			}
			ordered = append(ordered, v)
		}
		slices.SortFunc(ordered, func(a, b incomingReceipt) int {
			if a.msg.Timestamp != b.msg.Timestamp {
				if a.msg.Timestamp > b.msg.Timestamp {
					return -1
				}
				return 1
			}
			return compareMID(b.msg.Global.String(), a.msg.Global.String())
		})
		if len(ordered) > 0 {
			batch.seen, batch.thread, batch.retry = true, thread, ordered[0].retry
			a.inFlightSeen = make(map[receiptKey]incomingReceipt)
			for _, v := range ordered {
				if v.retry != batch.retry {
					continue
				}
				a.inFlightSeen[receiptKey{thread, v.msg.Global}] = v
				batch.items = append(batch.items, v.msg)
				if len(batch.items) == inbox.MaxSeenBatch {
					break
				}
			}
		}
	}
	if batch.seen && len(a.delivered) > 0 {
		sent := map[model.ID]bool{}
		for _, v := range batch.items {
			sent[v.Global] = true
		}
		a.delivered = slices.DeleteFunc(a.delivered, func(v incomingReceipt) bool { return v.thread == batch.thread && sent[v.msg.Global] })
	}
	if len(batch.items) == 0 && opt.Delivered && len(a.delivered) > 0 {
		batch.thread = a.delivered[0].thread
		more := a.delivered[:0]
		for _, v := range a.delivered {
			if v.expires > 0 && v.expires <= now.UnixMilli() {
				continue
			}
			if v.thread == batch.thread && len(batch.items) < 50 {
				batch.items = append(batch.items, v.msg)
			} else {
				more = append(more, v)
			}
		}
		clear(a.delivered[len(more):])
		a.delivered = more
	}
	if len(batch.items) == 0 || n.left(batch.thread) || isCloudOfMeThread(n.c, batch.thread) || n.wg == nil || n.c == nil || n.ctx == nil {
		return
	}
	done := make(chan error, 1)
	a.sending = done
	n.wg.Go(func() {
		ctx, cancel := context.WithTimeout(n.ctx, 6*time.Second)
		defer cancel()
		done <- sendReceipts(ctx, n.c, batch)
		wakeUI()
	})
}

func buildReceiptPayload(b receiptBatch) (zalo.ReceiptReq, bool, error) {
	direct := strings.HasPrefix(b.thread.String(), "u")
	payload := map[string]any{"data": b.items}
	if !direct {
		payload["grid"] = b.thread.StripGroupPrefix()
	} else if b.seen {
		payload["senderId"] = strings.TrimPrefix(b.thread.String(), "u")
	}
	if !b.seen {
		payload["seen"] = 0
	}
	raw, e := json.Marshal(payload)
	if e != nil {
		return zalo.ReceiptReq{}, direct, e
	}
	return zalo.ReceiptReq{MsgInfos: string(raw)}, direct, nil
}

func sendReceipts(ctx context.Context, c *zalo.Client, b receiptBatch) error {
	cfg := c.ReceiptConfig()
	if cfg.UseV1 || (b.seen && b.retry && cfg.RetryV1) {
		return sendReceiptsV1(ctx, c, b)
	}
	req, direct, e := buildReceiptPayload(b)
	if e != nil {
		return e
	}
	switch {
	case direct && b.seen:
		_, e = c.Message.MarkSeenV2(ctx, req)
	case direct:
		_, e = c.Message.MarkDeliveredV2(ctx, req)
	case b.seen:
		_, e = c.Group.MarkSeenV2(ctx, req)
	default:
		_, e = c.Group.MarkDeliveredV2(ctx, req)
	}
	return e
}

func retryableSeenError(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, zalo.ErrSessionExpired) || errors.Is(err, zalo.ErrNotAuthenticated) {
		return false
	}
	var apiErr *zalo.APIError
	return !errors.As(err, &apiErr) || apiErr == nil || apiErr.ErrorCode != 114 && apiErr.ErrorCode != -69
}

func sendReceiptsV1(ctx context.Context, c *zalo.Client, b receiptBatch) error {
	req, direct, e := buildReceiptPayload(b)
	if e != nil {
		return e
	}
	switch {
	case direct && b.seen:
		_, e = c.Message.MarkSeen(ctx, req)
	case direct:
		_, e = c.Message.MarkDelivered(ctx, req)
	case b.seen:
		_, e = c.Group.MarkSeen(ctx, req)
	default:
		_, e = c.Group.MarkDelivered(ctx, req)
	}
	return e
}

func reachedMessage(cursor, mid string) bool {
	if !validID(model.ID(cursor)) || !validID(model.ID(mid)) {
		return false
	}
	cursor, mid = strings.TrimLeft(cursor, "0"), strings.TrimLeft(mid, "0")
	return len(cursor) > len(mid) || len(cursor) == len(mid) && cursor >= mid
}

func readStatus(raw json.RawMessage, thread model.ID, mid string, allowed map[model.ID]bool, out map[model.ID]byte) {
	wantThread := strings.TrimPrefix(thread.StripGroupPrefix(), "u")
	for _, s := range objects(raw, "statusInfos") {
		if id := field(s, "tId", "threadId"); id != "" {
			gotThread := strings.TrimPrefix(model.ID(id).StripGroupPrefix(), "u")
			if gotThread != wantThread {
				continue
			}
		}
		for _, m := range objects(s["ids"]) {
			uid := model.ID(field(m, "id", "uid"))
			if len(allowed) > 0 && !allowed[uid] {
				continue
			}
			if !validID(uid) {
				continue
			}
			if reachedMessage(field(m, "seen"), mid) {
				out[uid] = readByPeer
			} else if reachedMessage(field(m, "deliver"), mid) {
				out[uid] = max(out[uid], delivered)
			}
		}
	}
}

// extractStatusWatermarks parses GET_STATUS_MSG / GET_STATUS_MSG_GROUP wire
// statusInfos[].ids[] cursors into monotonic thread-level (maxDeliverID, maxSeenID)
// plus peer lists so opening a thread immediately hydrates Delivered/Seen states.
func extractStatusWatermarks(raw json.RawMessage, thread model.ID, allowed map[model.ID]bool, selfID model.ID) (maxDeliverID, maxSeenID string, seenPeers, deliveredPeers []model.ID) {
	wantThread := strings.TrimPrefix(thread.StripGroupPrefix(), "u")
	cleanSelf := model.ID(strings.TrimPrefix(strings.TrimSpace(selfID.String()), "u"))
	seenSet := map[model.ID]bool{}
	delivSet := map[model.ID]bool{}
	for _, s := range objects(raw, "statusInfos") {
		if id := field(s, "tId", "threadId"); id != "" {
			gotThread := strings.TrimPrefix(model.ID(id).StripGroupPrefix(), "u")
			if gotThread != wantThread {
				continue
			}
		}
		for _, m := range objects(s["ids"]) {
			uid := model.ID(field(m, "id", "uid"))
			if !validID(uid) || (cleanSelf != "" && uid == cleanSelf) {
				continue
			}
			if len(allowed) > 0 && !allowed[uid] {
				continue
			}
			if seenCursor := strings.TrimSpace(field(m, "seen")); validID(model.ID(seenCursor)) {
				if maxSeenID == "" || compareMID(seenCursor, maxSeenID) > 0 {
					maxSeenID = seenCursor
				}
				if !seenSet[uid] {
					seenSet[uid] = true
					seenPeers = append(seenPeers, uid)
				}
			}
			if delivCursor := strings.TrimSpace(field(m, "deliver")); validID(model.ID(delivCursor)) {
				if maxDeliverID == "" || compareMID(delivCursor, maxDeliverID) > 0 {
					maxDeliverID = delivCursor
				}
				if !delivSet[uid] {
					delivSet[uid] = true
					deliveredPeers = append(deliveredPeers, uid)
				}
			}
		}
	}
	if maxSeenID != "" && (maxDeliverID == "" || compareMID(maxSeenID, maxDeliverID) > 0) {
		maxDeliverID = maxSeenID
	}
	slices.Sort(seenPeers)
	slices.Sort(deliveredPeers)
	return maxDeliverID, maxSeenID, seenPeers, deliveredPeers
}

func (n *network) recordThreadStatusWatermark(thread model.ID, mid model.ID, ts int64, kind byte, peers []model.ID) bool {
	if n == nil || thread == "" || (kind != delivered && kind != readByPeer) {
		return false
	}
	tid := normalizeOutboxThread(thread)
	ms := strings.TrimSpace(mid.String())
	if ms == "0" {
		ms = ""
	}
	if ms == "" && ts <= 0 {
		return false
	}
	n.receiptMu.Lock()
	defer n.receiptMu.Unlock()
	if n.receiptMarks == nil {
		n.receiptMarks = make(map[model.ID]threadReceiptWatermark)
	}
	wm := n.receiptMarks[tid]
	changed := false
	if ms != "" {
		if wm.deliveredMaxID == "" || compareMID(ms, wm.deliveredMaxID) > 0 {
			wm.deliveredMaxID = ms
			changed = true
		}
		if kind == readByPeer && (wm.seenMaxID == "" || compareMID(ms, wm.seenMaxID) > 0) {
			wm.seenMaxID = ms
			changed = true
		}
	}
	if kind == readByPeer && ts > wm.seenMaxTS {
		wm.seenMaxTS = ts
		changed = true
	}
	for _, uid := range peers {
		if !validID(uid) {
			continue
		}
		if kind == readByPeer {
			if wm.seenPeers == nil {
				wm.seenPeers = make(map[model.ID]bool)
			}
			if !wm.seenPeers[uid] && len(wm.seenPeers) < 512 {
				wm.seenPeers[uid] = true
				changed = true
			}
		} else {
			if wm.deliveredPeers == nil {
				wm.deliveredPeers = make(map[model.ID]bool)
			}
			if !wm.deliveredPeers[uid] && len(wm.deliveredPeers) < 512 {
				wm.deliveredPeers[uid] = true
				changed = true
			}
		}
	}
	if changed {
		n.receiptMarks[tid] = wm
	}
	return changed
}

func (n *network) threadReceiptStatus(thread model.ID, m inbox.Message) inbox.DeliveryStatus {
	if n == nil || thread == "" || !m.Self || m.Recalled || m.Expired {
		return inbox.StatusNone
	}
	tid := normalizeOutboxThread(thread)
	n.receiptMu.RLock()
	wm, ok := n.receiptMarks[tid]
	n.receiptMu.RUnlock()
	if !ok {
		return inbox.StatusNone
	}
	mid := strings.TrimSpace(m.GlobalMsgID())
	if mid == "" {
		mid = strings.TrimSpace(m.ID)
	}
	if wm.seenMaxID != "" && mid != "" && compareMID(mid, wm.seenMaxID) <= 0 {
		return inbox.StatusSeen
	}
	if wm.seenMaxTS > 0 && m.At > 0 && m.At <= wm.seenMaxTS {
		return inbox.StatusSeen
	}
	if wm.deliveredMaxID != "" && mid != "" && compareMID(mid, wm.deliveredMaxID) <= 0 {
		return inbox.StatusDelivered
	}
	return inbox.StatusNone
}

func (n *network) threadWatermarkSeenPeers(thread model.ID, m inbox.Message) []model.ID {
	if n == nil || thread == "" {
		return nil
	}
	tid := normalizeOutboxThread(thread)
	n.receiptMu.RLock()
	wm, ok := n.receiptMarks[tid]
	if !ok || len(wm.seenPeers) == 0 {
		n.receiptMu.RUnlock()
		return nil
	}
	mid := strings.TrimSpace(m.GlobalMsgID())
	if mid == "" {
		mid = strings.TrimSpace(m.ID)
	}
	reached := (wm.seenMaxID != "" && mid != "" && compareMID(mid, wm.seenMaxID) <= 0) ||
		(wm.seenMaxTS > 0 && m.At > 0 && m.At <= wm.seenMaxTS)
	if !reached {
		n.receiptMu.RUnlock()
		return nil
	}
	out := make([]model.ID, 0, len(wm.seenPeers))
	for uid := range wm.seenPeers {
		out = append(out, uid)
	}
	n.receiptMu.RUnlock()
	slices.Sort(out)
	return out
}

// hydrateThreadStatus queries GET_STATUS_MSG (1-1) or GET_STATUS_MSG_GROUP (Group)
// once per thread per statusHydrateTTL so opening any conversation immediately
// reflects remote Delivered/Seen states without waiting for a fresh WS push.
func (n *network) hydrateThreadStatus(id model.ID) {
	if n == nil || id == "" || n.c == nil || n.wg == nil || n.ctx == nil || n.closed.Load() || connectionDown.Load() {
		return
	}
	if isCloudOfMeThread(n.c, id) || isThreadOAID(id) || n.left(id) {
		return
	}
	now := time.Now()
	tid := normalizeOutboxThread(id)
	n.receiptMu.Lock()
	if n.statusHydratedAt == nil {
		n.statusHydratedAt = make(map[model.ID]time.Time)
	}
	if last, ok := n.statusHydratedAt[tid]; ok && now.Sub(last) < statusHydrateTTL {
		n.receiptMu.Unlock()
		return
	}
	n.statusHydratedAt[tid] = now
	n.receiptMu.Unlock()

	c := n.c
	parent := n.ctx
	var store *inbox.Store
	if groups != nil {
		store = groups.store
	}
	direct := strings.HasPrefix(tid.String(), "u")
	n.wg.Go(func() {
		ctx, cancel := context.WithTimeout(parent, 8*time.Second)
		defer cancel()
		var maxDeliv, maxSeen string
		var seenPeers, delivPeers []model.ID
		if direct {
			peer := resolveDirectPeer(c, tid)
			if !validID(peer) {
				return
			}
			st, err := c.Message.GetStatus(ctx, peer, "", "")
			if err != nil || st == nil {
				return
			}
			maxDeliv, maxSeen, seenPeers, delivPeers = extractStatusWatermarks(st.Raw, peer, map[model.ID]bool{peer: true}, c.SelfID())
		} else {
			if c.Group == nil {
				return
			}
			info, err := c.Group.GetInfo(ctx, tid)
			if err != nil || info == nil || info.GroupID.StripGroupPrefix() != tid.StripGroupPrefix() {
				return
			}
			roster := groupRoster(info, nil)
			if len(roster) == 0 || len(roster) > 100 {
				return
			}
			ids := make([]model.ID, 0, len(roster))
			allow := make(map[model.ID]bool, len(roster))
			for _, p := range roster {
				if validID(p.id) && p.id != c.SelfID() {
					ids = append(ids, p.id)
					allow[p.id] = true
				}
			}
			if len(ids) == 0 {
				return
			}
			raw, err := c.Group.GetMemberStatus(ctx, tid, ids)
			if err != nil {
				return
			}
			maxDeliv, maxSeen, seenPeers, delivPeers = extractStatusWatermarks(raw, tid, allow, c.SelfID())
		}
		updated := false
		if maxDeliv != "" {
			if n.recordThreadStatusWatermark(tid, model.ID(maxDeliv), 0, delivered, delivPeers) {
				updated = true
			}
			if store != nil {
				store.MarkStatusUpTo(tid, model.ID(maxDeliv), 0, inbox.StatusDelivered)
			}
		}
		if maxSeen != "" {
			if n.recordThreadStatusWatermark(tid, model.ID(maxSeen), 0, readByPeer, seenPeers) {
				updated = true
			}
			if store != nil {
				store.MarkStatusUpTo(tid, model.ID(maxSeen), 0, inbox.StatusSeen)
			}
		}
		if updated {
			wakeUI()
		}
	})
}

func serverReceipts(m inbox.Message) {
	if groups == nil || selected < 0 || selected >= len(groups.rows) {
		return
	}
	r := groups.rows[selected]
	owner := online
	d := newSheet("Trạng thái trên tài khoản", func() { messageInfo(m) })
	if owner != nil && isCloudOfMeThread(owner.c, r.ID) {
		status := owner.receipt(r.ID, m.ID)
		if status == "" && m.ID != "" {
			status = deliveryLabel(deliverySent)
		}
		d.add("Cloud_28_Line", cloudOfMeTitle, status, nil)
		d.add("outline-info", "Tin lưu trữ cá nhân", "Cloud của tôi không có biên nhận từ người nhận khác", nil)
		return
	}
	d.asyncFor(false, time.Minute, func(ctx context.Context, c *zalo.Client) (func(), error) {
		out := map[model.ID]byte{}
		if r.Direct {
			peer := model.ID(strings.TrimPrefix(r.ID.String(), "u"))
			status, e := c.Message.GetStatus(ctx, peer, model.ID(m.ID), m.ClientID)
			if e != nil || status == nil {
				return nil, errors.New("status unavailable")
			}
			readStatus(status.Raw, peer, m.ID, map[model.ID]bool{peer: true}, out)
		} else {
			var ids []model.ID
			info, e := c.Group.GetInfo(ctx, r.ID)
			if e == nil && info != nil && info.GroupID.StripGroupPrefix() == r.ID.StripGroupPrefix() {
				for _, p := range groupRoster(info, nil) {
					if validID(p.id) && p.id != c.SelfID() {
						ids = append(ids, p.id)
					}
				}
			}
			if len(ids) > 0 {
				for part := range slices.Chunk(ids, 100) {
					raw, e := c.Group.GetMemberStatus(ctx, r.ID, part)
					if e != nil {
						return nil, e
					}
					allow := make(map[model.ID]bool, len(part))
					for _, id := range part {
						allow[id] = true
					}
					readStatus(raw, r.ID, m.ID, allow, out)
				}
			} else {
				status, e := c.Group.GetStatus(ctx, r.ID, model.ID(m.ID), m.ClientID)
				if e != nil || status == nil {
					return nil, errors.New("group unavailable")
				}
				readStatus(status.Raw, r.ID, m.ID, nil, out)
				delete(out, c.SelfID())
			}
		}
		return func() {
			if online == nil || online != owner {
				return
			}
			if len(out) == 0 {
				d.status = "Chưa có xác nhận cho tin này"
				return
			}
			var rows []messagePerson
			for _, level := range []byte{readByPeer, delivered} {
				var ids []model.ID
				for uid, k := range out {
					if k == level {
						ids = append(ids, uid)
					}
				}
				if len(ids) == 0 {
					continue
				}
				slices.Sort(ids)
				owner.recordReceipt(r.ID, model.ID(m.ID), m.ClientID, level, ids)
				label := "Đã nhận"
				if level == readByPeer {
					label = "Đã xem"
				}
				for _, id := range ids {
					rows = append(rows, messagePerson{id, label})
				}
			}
			showMessagePeople(fmt.Sprintf("Đã nhận và đã xem · %d", len(rows)), rows, func() { messageInfo(m) })
		}, nil
	})
}
