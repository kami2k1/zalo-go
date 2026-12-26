package inbox

import "github.com/kami2k1/zalo-api/model"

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
			s.stats.Unread -= g.Unread
			g.Unread = 0
			g.temporaryUnread = 0
			g.UnreadReceipts = nil
			g.markOnly = false
			g.MarkOnly = false
			g.HasMention = false
			g.LastUrgency = 0
			s.rememberClear(id, g.LastID)
			badge = s.checkpoint(g)
		}
		s.change()
	}
}
