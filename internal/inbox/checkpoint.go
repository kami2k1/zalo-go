package inbox

import "github.com/kami2k1/zalo-api/model"

// UnreadCheckpoint is persisted alongside the message transaction. Last is
// the cloud paging boundary. Head and Read are original message IDs.
type UnreadCheckpoint struct {
	ID       model.ID
	Last     string
	Head     string
	Read     string          `json:",omitempty"`
	Count    uint64          `json:",omitempty"`
	Receipts []UnreadReceipt `json:",omitempty"`
	Left     bool            `json:",omitempty"`
}

// An empty message records only a read/clear. The archive coalesces updates
// within a batch in the same order as the serialized journal writes.
type UnreadSink interface {
	PutWithUnread(model.ID, Message, UnreadCheckpoint)
}

func (s *Store) checkpoint(g *group) UnreadCheckpoint {
	if g.LastID == "" || g.LastE2EE || g.IsE2EE || s.isSendToMeLocked(g.ID) {
		return UnreadCheckpoint{}
	}
	v := UnreadCheckpoint{ID: g.ID, Head: g.LastID, Last: g.latestGlobal(), Read: s.clearedMsgID[g.ID], Left: g.Left}
	// A temporary preview must not prevent a read of the permanent history
	// behind it from reaching disk. Never store the temporary message's ID.
	if g.LastTransient {
		if g.durableHead == "" {
			return UnreadCheckpoint{}
		}
		v.Head, v.Last = g.durableHead, g.durableGlobal
		if compareMsgID(v.Read, v.Head) > 0 {
			v.Read = v.Head
		}
	}
	if !g.Left && !g.markOnly {
		v.Count = g.Unread - min(g.Unread, g.temporaryUnread)
		v.Receipts = g.UnreadReceipts
	}
	return v
}

func (g *group) rememberDurable(m Message) {
	if m.ID == "" || m.Transient || m.Expired || m.Expires != 0 || m.At < g.durableAt {
		return
	}
	if m.At == g.durableAt && compareMsgID(m.GlobalMsgID(), g.durableGlobal) < 0 {
		return
	}
	g.durableHead, g.durableGlobal, g.durableAt = m.ID, m.GlobalMsgID(), m.At
}

// Serialize local/remote reads with ingestion, but release the snapshot lock
// before sending anything to a potentially full disk queue.
func (s *Store) lockUnread() {
	s.writer.Lock()
	s.mu.Lock()
}

func (s *Store) unlockUnread(v *UnreadCheckpoint) {
	s.mu.Unlock()
	defer s.writer.Unlock()
	if sink, ok := s.sink.(UnreadSink); ok && v.ID != "" {
		sink.PutWithUnread(v.ID, Message{}, *v)
	}
}

// Seed verified unread rows before the listener starts. A large directory is
// hydrated asynchronously, so a new message may arrive before RestorePreview.
// Install the old total first to avoid persisting just that new arrival.
func (s *Store) SeedUnread(v UnreadCheckpoint) {
	if v.ID == "" || v.Last == "" || v.Head == "" || len(v.Receipts) > MaxSeenBatch {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rememberClear(v.ID, v.Read)
	if v.Count == 0 || v.Left || s.isSendToMeLocked(v.ID) || compareMsgID(v.Head, s.clearedMsgID[v.ID]) <= 0 {
		return
	}
	i := s.register(v.ID)
	if i < 0 || i == s.active {
		return
	}
	g := &s.groups[i]
	if g.unreadRestored || g.Received > 0 || g.Left || g.IsE2EE {
		return
	}
	if g.markOnly {
		s.applyMark(g, false)
	}
	if g.deleted.At > 0 && (g.deleted.ID == "" || g.deleted.Covers(0, v.Head)) {
		return
	}
	g.Removed = false
	g.LastID, g.LastGlobalID = v.Head, v.Last
	g.durableHead, g.durableGlobal = v.Head, v.Last
	g.unreadRestored = true
	g.Unread, g.UnreadReceipts = v.Count, v.Receipts
	s.stats.Unread += v.Count
	s.removeUnreadBefore(g, s.clearedMsgID[v.ID])
	s.change()
}
