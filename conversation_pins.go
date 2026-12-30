package main

import (
	"context"
	"encoding/json"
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
}

func (n *network) loadPinned(ctx context.Context) {
	s := n.pinStore
	if s == nil || n.c == nil || n.c.Conv == nil || n.closed.Load() {
		return
	}
	req, stop := context.WithTimeout(ctx, 12*time.Second)
	defer stop()
	started := time.Now().UnixMilli()
	revision := s.PinRevision()
	raw, err := n.c.Conv.ListPinned(req)
	if err != nil {
		return
	}
	ids, ok := decodeConversationPins(raw)
	if !ok || req.Err() != nil || n.closed.Load() {
		return
	}
	p := &n.pinEvents
	p.mu.Lock()
	defer p.mu.Unlock()
	if started < p.fetchedAt {
		return
	}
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
