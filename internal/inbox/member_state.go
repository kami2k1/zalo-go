package inbox

import "github.com/kami2k1/zalo-api/model"

// Preserve the stable slot and history so a departure never remaps an
// outstanding operation to a different conversation.
func (s *Store) SetLeft(id model.ID, left bool) {
	var badge UnreadCheckpoint
	s.lockUnread()
	defer s.unlockUnread(&badge)
	i, ok := s.lookup[model.ID(id.StripGroupPrefix())]
	if !ok || s.groups[i].Direct {
		return
	}
	g := &s.groups[i]
	g.Left = left
	if left {
		g.Pinned = false
		s.stats.Unread -= g.Unread
		g.Unread = 0
		g.temporaryUnread = 0
		g.UnreadReceipts = nil
		g.markOnly = false
		g.MarkOnly = false
		delete(s.marks, g.ID)
	}
	badge = s.checkpoint(g)
	s.change()
}

// SetRemoved hides a conversation after the server-side delete operation has
// completed. It deliberately reuses the durable Left bit so an in-flight
// preview or restore cannot make the deleted row visible again during this
// session. Unlike SetLeft it also accepts direct conversations.
func (s *Store) SetRemoved(id model.ID, removed bool) {
	var badge UnreadCheckpoint
	s.lockUnread()
	defer s.unlockUnread(&badge)
	id = model.ID(id.StripGroupPrefix())
	i, ok := s.lookup[id]
	if !ok {
		return
	}
	g := &s.groups[i]
	if g.Left == removed {
		return
	}
	g.Left = removed
	if removed {
		g.Pinned = false
		s.stats.Unread -= g.Unread
		g.Unread = 0
		g.temporaryUnread = 0
		g.UnreadReceipts = nil
		g.markOnly = false
		g.MarkOnly = false
		delete(s.marks, g.ID)
	}
	badge = s.checkpoint(g)
	s.change()
}
func (s *Store) Left(id model.ID) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	i, ok := s.lookup[model.ID(id.StripGroupPrefix())]
	return ok && s.groups[i].Left
}
