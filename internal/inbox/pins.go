package inbox

import (
	"slices"

	"github.com/kami2k1/zalo-api/model"
)

// Pin applies a confirmed local edit. Pinning again after an unpin moves
// the conversation to the front, while duplicate events are idempotent.
func (s *Store) Pin(id model.ID, value bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := model.ID(id.StripGroupPrefix())
	i, ok := s.lookup[key]
	if !ok && value {
		i = s.register(key)
		ok = i >= 0
	}
	if !ok || s.groups[i].Pinned == value {
		return
	}
	if value {
		if s.groups[i].Left || s.groups[i].Removed {
			return
		}
		s.pinRevision++
		s.groups[i].pinEdited = s.pinRevision
		s.groups[i].Pinned = true
		s.pinned = slices.Insert(s.pinned, 0, i)
	} else {
		s.unpinLocked(i)
	}
	s.change()
}

func (s *Store) unpinLocked(i int) {
	if s.groups[i].Pinned {
		s.pinned = slices.DeleteFunc(s.pinned, func(slot int) bool { return slot == i })
		s.groups[i].Pinned = false
	}
	s.pinRevision++
	s.groups[i].pinEdited = s.pinRevision
}

func (s *Store) PinRevision() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pinRevision
}

func (s *Store) PinnedIDs() []model.ID {
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := make([]model.ID, len(s.pinned))
	for i, slot := range s.pinned {
		ids[i] = s.groups[slot].ID
	}
	return ids
}

// ReplacePins installs a complete, highest-priority-first list atomically.
// An edit made after the request started wins for that specific conversation.
func (s *Store) ReplacePins(ids []model.ID, requestedAt uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := make([]int, 0, len(ids))
	seen := make(map[int]bool, len(ids))
	for _, slot := range s.pinned {
		if s.groups[slot].pinEdited > requestedAt {
			next = append(next, slot)
			seen[slot] = true
		}
	}
	for _, id := range ids {
		i := s.register(model.ID(id.StripGroupPrefix()))
		if i < 0 || seen[i] {
			continue
		}
		g := &s.groups[i]
		if g.Left || g.Removed || g.pinEdited > requestedAt {
			continue
		}
		next = append(next, i)
		seen[i] = true
	}
	if slices.Equal(next, s.pinned) {
		return
	}
	for _, i := range s.pinned {
		s.groups[i].Pinned = false
	}
	for _, i := range next {
		s.groups[i].Pinned = true
	}
	s.pinned = next
	s.change()
}
