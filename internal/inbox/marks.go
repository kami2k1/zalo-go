package inbox

import "github.com/kami2k1/zalo-api/model"

// A phone-only preview may be newer than every incoming message and have a
// client-generated ID larger than the next server ID. Record the original
// ID of the last confirmed incoming message before clearing its receipt.
func (s *Store) rememberPreviewRead(g *group) {
	if !IsProvisionalID(g.LastID, g.LastClientID, g.LastGlobalID) {
		s.rememberClear(g.ID, g.LastID)
		return
	}
	for i := len(g.UnreadReceipts) - 1; i >= 0; i-- {
		r := g.UnreadReceipts[i]
		if mid := r.Global.String(); mid != "" && mid != "0" && !IsProvisionalID(mid, r.Client, r.Cursor) {
			s.rememberClear(g.ID, mid)
			return
		}
	}
}

// A manual mark contributes one badge only when there is no actual unread
// message. A remote refresh must never erase a new message received in flight.
func (s *Store) applyMark(g *group, enabled bool) {
	if enabled && g.Unread == 0 {
		g.markOnly = true
		g.MarkOnly = true
		g.Unread = 1
		s.stats.Unread++
	} else if !enabled && g.markOnly {
		g.markOnly = false
		g.MarkOnly = false
		g.Unread = 0
		g.UnreadReceipts = nil
		s.stats.Unread--
	}
}

// ReplaceMarks takes ownership of a successfully decoded server snapshot.
// Keep unknown IDs until their paged contact or group metadata arrives.
func (s *Store) ReplaceMarks(marks map[model.ID]bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.marks = marks
	for i := range s.groups {
		g := &s.groups[i]
		s.applyMark(g, marks[g.ID])
	}
	s.change()
}

func (s *Store) ConfirmMark(id model.ID, enabled bool, received uint64) {
	var badge UnreadCheckpoint
	s.lockUnread()
	defer s.unlockUnread(&badge)
	if enabled {
		if s.marks == nil {
			s.marks = map[model.ID]bool{}
		}
		s.marks[id] = true
	} else {
		delete(s.marks, id)
	}
	if i, ok := s.lookup[id]; ok {
		g := &s.groups[i]
		s.applyMark(g, enabled)
		if !enabled && received == g.Received {
			s.rememberPreviewRead(g)
			s.stats.Unread -= g.Unread
			g.Unread = 0
			g.temporaryUnread = 0
			g.UnreadReceipts = nil
			g.markOnly = false
			g.MarkOnly = false
			g.HasMention = false
			g.LastUrgency = 0
			badge = s.checkpoint(g)
		}
		s.change()
	}
}
