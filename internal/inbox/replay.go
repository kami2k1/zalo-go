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

// ReplayCursor is available during startup before the archive has finished
// hydrating the corresponding sidebar row.
func (s *Store) ReplayCursor(id model.ID) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.replayAfter[id]
}

// Called once for a verified, visible archive row. A newer online preview can
// arrive first. A server clear or an explicit local read wins over the disk.
func (s *Store) RestoreUnread(id model.ID, last string, count uint64, saved ...UnreadReceipt) {
	if count == 0 || last == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	i, ok := s.lookup[id]
	if !ok || i == s.active {
		return
	}
	g := &s.groups[i]
	lastMsgID := last
	if g.latestGlobal() == last {
		lastMsgID = g.LastID
	} else if len(saved) > 0 {
		lastMsgID = saved[len(saved)-1].Global.String()
	}
	if compareMsgID(lastMsgID, s.clearedMsgID[id]) <= 0 {
		return
	}
	if g.unreadRestored || g.Left || g.LastRecalled || g.LastE2EE || g.LastID == "" {
		return
	}
	g.unreadRestored = true
	if g.markOnly {
		s.applyMark(g, false)
	}
	// Incoming messages can race the directory scan. Receipts above the
	// directory's last message cannot already be part of its saved total.
	// When the whole receipt window is newer, the count can be greater
	// than the retained 50 items. Merge that count once per store.
	var newer uint64
	for _, v := range g.UnreadReceipts {
		if compareMsgID(v.Watermark(), last) > 0 {
			newer++
		}
	}
	if newer == MaxSeenBatch && last == s.replayAfter[id] {
		newer = max(newer, g.Unread)
	}
	if len(saved) > MaxSeenBatch {
		saved = saved[len(saved)-MaxSeenBatch:]
	}
	for _, v := range saved {
		if v.Global.IsEmpty() || compareMsgID(v.Watermark(), last) > 0 {
			continue
		}
		if s.recalledMessage(i, Message{ID: v.Global.String(), GlobalID: v.Cursor}) {
			if count > 0 {
				count--
			}
			continue
		}
		g.rememberUnread(v)
	}
	if newer <= ^uint64(0)-count {
		count += newer
	}
	count = max(count, uint64(len(g.UnreadReceipts)))
	if count > g.Unread {
		delta := count - g.Unread
		g.Unread = count
		s.stats.Unread += delta
	}
	s.removeUnreadBefore(g, s.clearedMsgID[id])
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
	var badge UnreadCheckpoint
	s.lockUnread()
	defer s.unlockUnread(&badge)
	i, ok := s.lookup[id]
	if !ok || i == s.active {
		return
	}
	g := &s.groups[i]
	if g.Unread != 0 || g.Left || g.LastSelf || g.LastSkipUnread || g.LastRecalled || g.LastE2EE || g.IsE2EE || g.IsOA || g.LastSenderID == "" || g.LastSenderID == "0" || g.LastClientID == "" || g.previewEnd != 0 || s.isSendToMeLocked(id) {
		return
	}
	// The saved delivery cursor may equal this preview even if the user
	// never opened it. Only an actual local or remote read supersedes last.
	if compareMsgID(g.LastID, s.clearedMsgID[id]) <= 0 {
		return
	}
	g.Unread = 1
	s.stats.Unread++
	badge = s.checkpoint(g)
	s.change()
}
