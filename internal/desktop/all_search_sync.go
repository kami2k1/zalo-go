package desktop

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/kami2k1/zalo-api/model"
)

// PC batches recent-contact edits for five seconds. A server version is a
// cursor, so a local edit must never advance it. The SDL thread owns this state.
type recentSearchSession struct {
	store                                      *recentSearchStore
	n                                          *network
	loading, loaded, scheduled, sending, ready bool
	added                                      []recentSearchEntry
	removed                                    map[model.ID]bool
}

func (s *recentSearchStore) syncSession(n *network) *recentSearchSession {
	if n == nil || n.c == nil || n.c.Setting == nil || n.ctx == nil || n.wg == nil || n.bgSyncActions == nil || !n.c.ChatDisplayConfig().RecentSearchSync {
		s.session = nil
		return nil
	}
	if s.session == nil || s.session.n != n {
		s.session = &recentSearchSession{store: s, n: n}
	}
	r := s.session
	if !r.loading && !r.loaded {
		r.loading = true
		version := s.currentVersion()
		n.wg.Go(func() {
			ctx, cancel := context.WithTimeout(n.ctx, 10*time.Second)
			defer cancel()
			raw, err := n.c.Setting.ListRecentSearchAt(ctx, version)
			r.post(func() {
				r.loading = false
				if err != nil {
					return
				}
				reply, err := decodeRecentSearch(raw)
				if err != nil {
					return
				}
				r.loaded = true
				r.merge(reply, raw)
				r.flush()
			})
		})
	}
	return r
}

// Never apply a reply to another account, even after a fast sign-out/sign-in.
func (r *recentSearchSession) post(fn func()) {
	n := r.n
	select {
	case <-n.ctx.Done():
	case n.bgSyncActions <- func() {
		if online == n && r.store.session == r && n.ctx.Err() == nil && n.c.ChatDisplayConfig().RecentSearchSync {
			fn()
		}
	}:
		wakeUI()
	}
}

func (r *recentSearchSession) changed(entry recentSearchEntry, add bool) {
	r.added = slices.DeleteFunc(r.added, func(e recentSearchEntry) bool { return e.ID == entry.ID })
	if add {
		delete(r.removed, entry.ID)
		r.added = append([]recentSearchEntry{entry}, r.added...)
	} else {
		if r.removed == nil {
			r.removed = map[model.ID]bool{}
		}
		r.removed[entry.ID] = true
	}
	if r.scheduled {
		return
	}
	r.scheduled = true
	r.n.wg.Go(func() {
		timer := time.NewTimer(5 * time.Second)
		defer timer.Stop()
		select {
		case <-r.n.ctx.Done():
		case <-timer.C:
			r.post(func() { r.scheduled = false; r.ready = true; r.flush() })
		}
	})
}

func (r *recentSearchSession) merge(reply searchRecentSnapshot, raw json.RawMessage) {
	// A 212/no-change response is {}, not an authoritative empty list.
	var fields map[string]json.RawMessage
	if json.Unmarshal(decodeObject(raw), &fields) != nil || reply.Version < r.store.currentVersion() {
		return
	}
	if _, ok := fields["list_recent"]; !ok || string(fields["list_recent"]) == "null" {
		if reply.Version > r.store.currentVersion() {
			r.store.storeEntries(r.store.visibleEntries(), reply.Version, r.n)
		}
		return
	}
	list := slices.Clone(r.added)
	seen := map[model.ID]bool{}
	for _, e := range list {
		seen[e.ID] = true
	}
	for _, item := range reply.ListRecent {
		e, ok := decodeRecentSearchEntry(item)
		if ok && !seen[e.ID] && !r.removed[e.ID] && recentEntryVisible(e.ID) {
			list = append(list, e)
			seen[e.ID] = true
		}
	}
	list = slices.DeleteFunc(list, func(e recentSearchEntry) bool { return !recentEntryVisible(e.ID) })
	r.store.storeEntries(list, reply.Version, r.n)
}

func recentSearchWire(entries []recentSearchEntry, version int64) map[string]any {
	list := make([]map[string]any, 0, len(entries))
	for _, e := range entries {
		id := strings.TrimPrefix(e.ID.String(), "u")
		if e.Type == 1 {
			id = e.ID.StripGroupPrefix()
		}
		if id == "" || e.Type < 0 || e.Type > 2 {
			continue
		}
		item := map[string]any{"id": id, "type": e.Type}
		if e.UpdatedAt > 0 {
			item["last_update_time"] = e.UpdatedAt
		}
		list = append(list, item)
	}
	// enable_kw is off in the PC build. Names, avatar URLs, local keys and
	// unrelated response fields never belong in the update body.
	return map[string]any{"version": version, "list_recent": list, "list_keyword": []string{}}
}

func (r *recentSearchSession) flush() {
	if !r.loaded || r.sending || !r.ready || !r.n.c.ChatDisplayConfig().RecentSearchSync {
		return
	}
	r.sending, r.ready = true, false
	payload := recentSearchWire(r.store.visibleEntries(), r.store.currentVersion())
	r.added, r.removed = nil, nil
	n := r.n
	n.wg.Go(func() {
		ctx, cancel := context.WithTimeout(n.ctx, 10*time.Second)
		defer cancel()
		raw, err := n.c.Setting.UpdateRecentSearch(ctx, payload)
		r.post(func() {
			r.sending = false
			if err == nil {
				if reply, err := decodeRecentSearch(raw); err == nil && reply.Version > r.store.currentVersion() {
					r.merge(reply, raw)
				}
			}
			r.flush()
		})
	})
}
