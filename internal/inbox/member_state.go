package inbox

import "github.com/kami2k1/zalo-api/model"

// Membership is independent of history. An empty group or encrypted
// conversation may never have a durable unread checkpoint.
type membershipSink interface {
	MembershipChanges() map[model.ID]bool
	SaveMembership(model.ID, bool)
}

// Preserve the stable slot and history so a departure never remaps an
// outstanding operation to a different conversation.
func (s *Store) SetLeft(id model.ID, left bool) {
	s.updateMembership(id, left, false)
}

// ConfirmJoined accepts a current directory result only for a departure
// restored from disk. A live leave received during this fetch always wins.
func (s *Store) ConfirmJoined(id model.ID) {
	s.updateMembership(id, false, true)
}

func (s *Store) updateMembership(id model.ID, left, fromDirectory bool) {
	var badge UnreadCheckpoint
	s.lockUnread()
	defer s.unlockUnread(&badge)
	id = model.ID(id.StripGroupPrefix())
	i, ok := s.lookup[id]
	if !ok && !fromDirectory && len(id) > 0 && id[0] != 'u' {
		i = s.register(id)
		ok = i >= 0
	}
	if !ok || s.groups[i].Direct {
		return
	}
	g := &s.groups[i]
	if fromDirectory && (!g.Left || g.membershipChanged) {
		return
	}
	g.membershipChanged = true
	if sink, ok := s.sink.(membershipSink); ok {
		sink.SaveMembership(id, left)
	}
	g.Left = left
	if left {
		s.unpinLocked(i)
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

// DeletionBoundary records exactly which history was visible when the user
// confirmed deletion. A later delivery must remain visible, even if the
// request to remove the earlier history is still in flight.
type DeletionBoundary struct {
	At int64
	ID string
}

func (b DeletionBoundary) Covers(at int64, id string) bool {
	if b.At <= 0 {
		return false
	}
	// The same original msgId can carry a different timestamp on another
	// device. A cloud cursor is independent and must never be matched here.
	if b.ID != "" && b.ID != "0" && id == b.ID {
		return true
	}
	if at > 0 && at != b.At {
		return at < b.At
	}
	return b.ID == "" || id == "" || compareMsgID(id, b.ID) <= 0
}

type deletionSource interface {
	DeletionBoundaries() map[model.ID]DeletionBoundary
}

// ClearThrough detaches the old messages from the RAM journal without
// confusing a history deletion with a membership change or removing a friend.
func (s *Store) ClearThrough(id model.ID, b DeletionBoundary) {
	if b.At <= 0 || id == "" {
		return
	}
	var badge UnreadCheckpoint
	s.lockUnread()
	defer s.unlockUnread(&badge)
	i := s.register(model.ID(id.StripGroupPrefix()))
	if i < 0 {
		return
	}
	g := &s.groups[i]
	if g.deleted.At >= b.At && g.deleted.Covers(b.At, b.ID) {
		return
	}
	g.deleted = b
	s.rememberClear(g.ID, b.ID)
	delete(s.marks, g.ID)
	s.unpinLocked(i)
	g.markOnly, g.MarkOnly = false, false
	s.stats.Unread -= g.Unread
	if g.LastID == "" || b.Covers(g.At, g.LastID) {
		r := g.Row
		g.Row = Row{ID: r.ID, Name: r.Name, Members: r.Members, Direct: r.Direct, Muted: r.Muted, Friend: r.Friend, Left: r.Left, Avatar: r.Avatar, Removed: true, IsCommunity: r.IsCommunity, MemberAvatars: r.MemberAvatars, IsOA: r.IsOA, OAVerified: r.OAVerified, IsE2EE: r.IsE2EE, Blocked: r.Blocked, Online: r.Online, RecallVersion: r.RecallVersion + 1}
		g.tail, g.previewEnd = -1, 0
		g.durableHead, g.durableGlobal, g.durableAt = "", "", 0
		g.temporaryUnread, g.unreadRestored = 0, false
		if s.active == i {
			s.active = -1
		}
		delete(s.threadWatermarks, g.ID)
		delete(s.replayAfter, g.ID)
	} else {
		// Preserve arrivals after the cutoff, including same-millisecond IDs.
		keep := make([]UnreadReceipt, 0, len(g.UnreadReceipts))
		for _, r := range g.UnreadReceipts {
			if !b.Covers(r.Timestamp, r.Global.String()) {
				keep = append(keep, r)
			}
		}
		g.UnreadReceipts = keep
		g.Unread = uint64(len(keep)) + g.temporaryUnread
		s.stats.Unread += g.Unread
		g.RecallVersion++
		badge = s.checkpoint(g)
	}
	s.outOfOrder = true
	s.change()
}

func (s *Store) Left(id model.ID) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	i, ok := s.lookup[model.ID(id.StripGroupPrefix())]
	return ok && s.groups[i].Left
}
