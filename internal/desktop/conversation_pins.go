package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// The old preference contained a map of local overrides. It can recover
// membership, but only a new snapshot can recover the original priority.
func cachedPinOrder(p accountPrefs) []model.ID {
	if len(p.PinOrder) != 0 {
		return p.PinOrder
	}
	var ids []model.ID
	for id, pinned := range p.Pins {
		if pinned {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

func (n *network) conversationPins() (map[model.ID]bool, []model.ID) {
	if n.pinStore == nil {
		return maps.Clone(n.pins), nil
	}
	order := n.pinStore.PinnedIDs()
	pins := make(map[model.ID]bool, len(order))
	for _, id := range order {
		pins[id] = true
	}
	return pins, order
}

func conversationPinID(key string) (model.ID, bool) {
	if len(key) < 2 || !validID(model.ID(key[1:])) {
		return "", false
	}
	switch key[0] {
	case 'u':
		return model.ID(key), true
	case 'g':
		return model.ID(key[1:]), true
	}
	return "", false
}

// The server lists high priority first within each tab. A missing or
// malformed list is not an instruction to erase the local pin cache.
func decodeConversationPins(raw json.RawMessage) ([]model.ID, bool) {
	var data struct{ Conversations, OtherTabConvs []string }
	if json.Unmarshal(decodeObject(raw), &data) != nil || data.Conversations == nil {
		return nil, false
	}
	count := len(data.Conversations) + len(data.OtherTabConvs)
	if count > inbox.MaxGroups {
		return nil, false
	}
	ids := make([]model.ID, 0, count)
	for _, tab := range [][]string{data.Conversations, data.OtherTabConvs} {
		for _, key := range tab {
			if key == "m1" { // PC media box
				continue
			}
			id, ok := conversationPinID(key)
			if !ok {
				return nil, false
			}
			ids = append(ids, id)
		}
	}
	return ids, true
}

type pinControlState struct {
	mu        sync.Mutex
	fetchedAt int64
	latest    map[model.ID]int64
	flight    chan struct{}
	again     bool
	fresh     bool
	failures  int
	next      time.Time
}

// PinDataManager retries a timed-out GET after 5s, 10s, ..., 25s. A
// disconnected client waits for reconnect. Code 212 means the account has
// no server snapshot; never upload the local cache from this read path.
func pinRetryDelay(err error, failures int) time.Duration {
	if failures < 1 || failures > 5 || errors.Is(err, context.Canceled) {
		return 0
	}
	code := apiErrorCode(err)
	if code == -69 || code == 212 {
		return 0
	}
	var timeout interface{ Timeout() bool }
	if code == 112 || errors.Is(err, context.DeadlineExceeded) || errors.As(err, &timeout) && timeout.Timeout() {
		return time.Duration(failures) * 5 * time.Second
	}
	return time.Hour
}

func (n *network) pinListDeadline() time.Time {
	if n.closed.Load() || n.backgroundSyncContext().Err() != nil {
		return time.Time{}
	}
	p := &n.pinEvents
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.next
}

// The boot task can load synchronously. Reconnect, import and the SDL
// timer always schedule a worker. A newer invalidation supersedes the GET
// in progress; all concurrent invalidations share a single follow-up GET.
func (n *network) beginPinList(force bool, due time.Time) (<-chan struct{}, bool) {
	p := &n.pinEvents
	p.mu.Lock()
	defer p.mu.Unlock()
	if n.pinStore == nil || n.c == nil || n.c.Conv == nil || n.closed.Load() || n.backgroundSyncContext().Err() != nil {
		return nil, false
	}
	if !due.IsZero() && (p.next.IsZero() || due.Before(p.next)) {
		return nil, false
	}
	if force {
		p.failures = 0
	} else if due.IsZero() && p.fresh {
		return nil, false
	}
	if p.flight != nil {
		p.again = p.again || force
		return p.flight, false
	}
	p.flight = make(chan struct{})
	p.next, p.fresh = time.Time{}, false
	return p.flight, true
}

func (n *network) loadPinned(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	if _, start := n.beginPinList(true, time.Time{}); start {
		n.fetchConversationPins(ctx)
	}
}

func (n *network) refreshConversationPins() {
	n.queuePinList(true, time.Time{})
}

func (n *network) queuePinList(force bool, due time.Time) <-chan struct{} {
	if n == nil || n.wg == nil || n.ctx == nil {
		return nil
	}
	// close takes bindMu before releasing the session and waiting for workers.
	n.bindMu.Lock()
	defer n.bindMu.Unlock()
	if n.closed.Load() || n.ctx.Err() != nil {
		return nil
	}
	done, start := n.beginPinList(force, due)
	if start {
		n.wg.Go(func() { n.fetchConversationPins(n.backgroundSyncContext()) })
	}
	return done
}

func (n *network) fetchConversationPins(ctx context.Context) {
	p, s := &n.pinEvents, n.pinStore
	for {
		req, stop := context.WithTimeout(ctx, 12*time.Second)
		started := time.Now().UnixMilli()
		revision := s.PinRevision()
		var raw json.RawMessage
		err := req.Err()
		if err == nil && !n.closed.Load() {
			raw, err = n.c.Conv.ListPinned(req)
		}
		if req.Err() != nil {
			err = req.Err()
		}
		stop()
		ids, ok := decodeConversationPins(raw)
		p.mu.Lock()
		live := ctx.Err() == nil && !n.closed.Load() && n.backgroundSyncContext().Err() == nil
		if live && p.again {
			p.again = false
			p.mu.Unlock()
			continue
		}
		if live && err == nil && ok && started >= p.fetchedAt {
			n.installPinListLocked(ids, revision, started)
			p.fresh, p.failures = true, 0
			p.next = time.Now().Add(24 * time.Hour)
		} else if live {
			p.failures++
			if d := pinRetryDelay(err, p.failures); d > 0 {
				p.next = time.Now().Add(d)
			}
		}
		close(p.flight)
		p.flight, p.again = nil, false
		p.mu.Unlock()
		wakeUI() // include the new retry/refresh deadline even on failure
		return
	}
}

// Called by the operation worker, never by SDL. Wait for an existing
// request instead of racing a stale cache against an update on the phone.
func (n *network) prepareConversationPin(ctx context.Context, op operation) (bool, error) {
	if done := n.queuePinList(false, time.Time{}); done != nil {
		select {
		case <-done:
		case <-ctx.Done():
			return false, ctx.Err()
		}
	}
	p := &n.pinEvents
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.fresh || n.closed.Load() || ctx.Err() != nil || n.backgroundSyncContext().Err() != nil {
		return false, errors.New("không tải được danh sách ghim hội thoại")
	}
	return slices.Contains(n.pinStore.PinnedIDs(), op.id) != (op.action == "threadPin"), nil
}

func (n *network) installPinListLocked(ids []model.ID, revision uint64, started int64) {
	p, s := &n.pinEvents, n.pinStore
	p.fetchedAt = started
	// A control may arrive after the list request left the PC. Preserve
	// that edit even if an unpin referred to a row not yet in the cache.
	for id, ts := range p.latest {
		if ts <= started {
			delete(p.latest, id)
		}
	}
	if len(p.latest) > 0 {
		current := s.PinnedIDs()
		newer := slices.DeleteFunc(current, func(id model.ID) bool { return p.latest[id] == 0 })
		ids = append(newer, slices.DeleteFunc(ids, func(id model.ID) bool { return p.latest[id] > 0 })...)
	}
	s.ReplacePins(ids, revision)
	n.postBgSyncUI(func() { n.saver.dirty = true })
}

func (n *network) listenConversationPins(s *inbox.Store, addSub func(func())) {
	n.pinStore = s
	if s == nil {
		return
	}
	addSub(n.c.Handle.OnControlEvent(func(_ context.Context, v event.ControlEvent) {
		if !n.closed.Load() && v.ActType == "pinned_convers" && v.Action == "update" {
			n.applyConversationPinUpdate(v.Data)
		}
	}))
}

func (n *network) applyConversationPinUpdate(raw json.RawMessage) {
	var item struct {
		TS     model.ID
		Action int
		PinIDs []string
	}
	if json.Unmarshal(decodeObject(raw), &item) != nil || (item.Action != 1 && item.Action != 2) || len(item.PinIDs) == 0 || len(item.PinIDs) > inbox.MaxGroups {
		return
	}
	ts, err := strconv.ParseInt(item.TS.String(), 10, 64)
	if err != nil || ts <= 0 {
		return
	}
	ts = normalizeTimestampMS(ts)
	p := &n.pinEvents
	p.mu.Lock()
	defer p.mu.Unlock()
	if ts <= p.fetchedAt || n.closed.Load() {
		return
	}
	if p.latest == nil {
		p.latest = make(map[model.ID]int64)
	}
	changed := false
	for _, key := range item.PinIDs {
		id, ok := conversationPinID(key)
		if !ok {
			continue
		}
		if ts <= p.latest[id] {
			continue
		}
		p.latest[id] = ts
		n.pinStore.Pin(id, item.Action == 1)
		changed = true
	}
	if changed {
		n.postBgSyncUI(func() { n.saver.dirty = true })
	}
}
