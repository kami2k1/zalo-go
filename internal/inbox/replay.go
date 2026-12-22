package inbox

import "github.com/kami2k1/zalo-api/model"

func (r Row) latestGlobal() string {
	if r.LastGlobalID != "" {
		return r.LastGlobalID
	}
	return r.LastID
}

func (s *Store) rememberClear(id model.ID, mid string) {
	if mid == "" {
		return
	}
	if s.clearedMsgID == nil {
		s.clearedMsgID = map[model.ID]string{}
	}
	if compareMsgID(mid, s.clearedMsgID[id]) > 0 {
		s.clearedMsgID[id] = mid
	}
}

// Initialize before listening to offline queues. A saved cursor is a delivery
// boundary, not a seen watermark. It must not erase a saved unread count.
func (s *Store) SetReplayCursors(cursors map[model.ID]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.replayAfter = cursors
}

// Called once for a verified, visible archive row. A newer online preview can
// arrive first. A server clear or an explicit local read wins over the disk.
func (s *Store) RestoreUnread(id model.ID, last string, count uint64) {
	if count == 0 || last == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	i, ok := s.lookup[id]
	if !ok || i == s.active || compareMsgID(last, s.clearedMsgID[id]) <= 0 {
		return
	}
	g := &s.groups[i]
	if g.Left || g.LastRecalled || g.LastE2EE || g.LastID == "" {
		return
	}
	if g.markOnly {
		s.applyMark(g, false)
	}
	g.Unread += count
	s.stats.Unread += count
	s.change()
}

// ReconcileLastSeen also handles the first upgrade from an older archive
// without unread metadata. A server watermark below the latest incoming
// message proves at least one unread, never an exact count for unseen pages.
func (s *Store) ReconcileLastSeen(id model.ID, last string) {
	if last == "" || last == "0" {
		return
	}
	s.ClearUnreadUpTo(id, last)
	s.mu.Lock()
	defer s.mu.Unlock()
	i, ok := s.lookup[id]
	if !ok || i == s.active {
		return
	}
	g := &s.groups[i]
	if g.Unread != 0 || g.Left || g.LastSelf || g.LastRecalled || g.LastE2EE || g.IsE2EE || g.IsOA || g.LastSenderID == "" || g.LastSenderID == "0" || g.LastClientID == "" || g.previewEnd != 0 || s.isSendToMeLocked(id) {
		return
	}
	if compareMsgID(g.latestGlobal(), s.clearedMsgID[id]) <= 0 || compareMsgID(g.latestGlobal(), s.replayAfter[id]) <= 0 {
		return
	}
	g.Unread = 1
	s.stats.Unread++
	s.change()
}
