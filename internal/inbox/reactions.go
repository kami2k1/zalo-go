package inbox

import (
	"slices"
	"time"

	"github.com/kami2k1/zalo-api/model"
)

// Reactor represents a single (User, Emoji) cumulative reaction counter,
// matching Zalo PC's reactions[uid][rType] = count model.
// Count <= 0 is treated as 1 for backward compatibility with existing literals.
type Reactor struct {
	User     model.ID
	Emoji    string
	Count    int
	When     int64
	Envelope string
}

const (
	SelfReactor          model.ID = "@me"
	maxReactionCount     int      = 9001
	maxPendingReactSlots int      = 512
	maxPendingPerThread  int      = 32
	maxSeenReactMsgIDs   int      = 2048
	maxSelfEchoTracked   int      = 256
	selfEchoTTL                   = 30 * time.Second
)

type pendingReaction struct {
	msg        model.ID
	actor      model.ID
	icon       string
	at         time.Time
	reactMsgID string
	clear      bool
}

func reactionEmojiFromRType(rType int) (string, bool) {
	switch rType {
	case -1:
		return "", true
	case 0:
		return "😂", true
	case 2:
		return "😢", true
	case 3:
		return "👍", true
	case 5:
		return "❤️", true
	case 20:
		return "😡", true
	case 32:
		return "😮", true
	default:
		return "", false
	}
}

// ExpectSelfReactEcho registers a local clientId before sending a reaction HTTP
// request so the subsequent WS 612 self-echo is deduplicated without double counting.
func (s *Store) ExpectSelfReactEcho(clientID string) {
	if s == nil || clientID == "" || len(clientID) > 128 {
		return
	}
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pendingReactEchoes == nil {
		s.pendingReactEchoes = make(map[string]time.Time)
	}
	if len(s.pendingReactEchoes) >= maxSelfEchoTracked {
		for k, exp := range s.pendingReactEchoes {
			if !now.Before(exp) {
				delete(s.pendingReactEchoes, k)
			}
		}
		if len(s.pendingReactEchoes) >= maxSelfEchoTracked {
			for k := range s.pendingReactEchoes {
				delete(s.pendingReactEchoes, k)
				break
			}
		}
	}
	s.pendingReactEchoes[clientID] = now.Add(selfEchoTTL)
}

// CancelSelfReactEcho removes a previously registered echo expectation (e.g. on HTTP failure).
func (s *Store) CancelSelfReactEcho(clientID string) {
	if s == nil || clientID == "" {
		return
	}
	s.mu.Lock()
	delete(s.pendingReactEchoes, clientID)
	s.mu.Unlock()
}

func (s *Store) consumeSelfReactEcho(clientID string) bool {
	if s == nil || clientID == "" {
		return false
	}
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.pendingReactEchoes) == 0 {
		return false
	}
	exp, ok := s.pendingReactEchoes[clientID]
	if !ok {
		return false
	}
	delete(s.pendingReactEchoes, clientID)
	return now.Before(exp)
}

// One reaction envelope may name multiple targets in rMsg. Replays must
// be deduplicated for each target, including buffered startup events.
type reactionTarget struct {
	thread, message model.ID
	envelope        string
}

func (s *Store) recordSeenReactMsgLocked(k reactionTarget) bool {
	if k.envelope == "" || len(k.envelope) > 128 || len(k.thread) > 128 {
		return false
	}
	if s.seenReactMsgIDs == nil {
		s.seenReactMsgIDs = make(map[reactionTarget]struct{})
	}
	if _, dup := s.seenReactMsgIDs[k]; dup {
		return true
	}
	if len(s.seenReactOrder) == maxSeenReactMsgIDs {
		old := s.seenReactOrder[s.seenReactNext]
		delete(s.seenReactMsgIDs, old)
		s.seenReactOrder[s.seenReactNext] = k
		s.seenReactNext = (s.seenReactNext + 1) % maxSeenReactMsgIDs
	} else {
		s.seenReactOrder = append(s.seenReactOrder, k)
	}
	s.seenReactMsgIDs[k] = struct{}{}
	return false
}

func (s *Store) React(id, msg model.ID, icon string) {
	s.ReactBy(id, msg, SelfReactor, icon, time.Time{})
}

func (s *Store) ReactBy(id, msg, actor model.ID, icon string, at time.Time) {
	if icon == "" {
		s.ClearReactions(id, msg, actor)
		return
	}
	s.AddReaction(id, msg, actor, icon, at, "")
}

// AddReaction increments actor's cumulative count for (msg, icon) by +1.
// If the thread is not registered yet (e.g. startup offline WS 610/611 frames),
// the reaction is buffered in pendingReactions and flushed on register().
func (s *Store) AddReaction(id, msg, actor model.ID, icon string, at time.Time, reactMsgID string) {
	if id.IsEmpty() || msg.IsEmpty() || actor.IsEmpty() || len(actor) > 128 || len(msg) > 128 {
		return
	}
	if icon == "" {
		s.ClearReactions(id, msg, actor)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	threadKey := model.ID(id.StripGroupPrefix())
	if reactMsgID != "" && s.recordSeenReactMsgLocked(reactionTarget{threadKey, msg, reactMsgID}) {
		return
	}
	slot, ok := s.lookup[threadKey]
	if !ok {
		s.bufferPendingReactionLocked(threadKey, pendingReaction{
			msg: msg, actor: actor, icon: icon, at: at, reactMsgID: reactMsgID,
		})
		return
	}
	if s.applyAddReactionLocked(slot, msg, actor, icon, at, reactMsgID) {
		s.change()
	}
}

// ClearReactions removes ALL reactions belonging to actor on (id, msg),
// matching Zalo PC's rType == -1 clear semantics.
func (s *Store) ClearReactions(id, msg, actor model.ID) {
	if id.IsEmpty() || msg.IsEmpty() || actor.IsEmpty() || len(actor) > 128 || len(msg) > 128 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	threadKey := model.ID(id.StripGroupPrefix())
	slot, ok := s.lookup[threadKey]
	if !ok {
		s.bufferPendingReactionLocked(threadKey, pendingReaction{
			msg: msg, actor: actor, clear: true,
		})
		return
	}
	if s.applyClearReactionsLocked(slot, msg, actor) {
		s.change()
	}
}

// DecrementReaction rolls back a single optimistic +1 reaction on HTTP error.
func (s *Store) DecrementReaction(id, msg, actor model.ID, icon string) {
	if id.IsEmpty() || msg.IsEmpty() || actor.IsEmpty() || icon == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	slot, ok := s.lookup[model.ID(id.StripGroupPrefix())]
	if !ok {
		return
	}
	key := identity{slot, msg}
	people := s.reactions[key]
	idx := slices.IndexFunc(people, func(p Reactor) bool { return p.User == actor && p.Emoji == icon })
	if idx < 0 {
		return
	}
	cnt := max(1, people[idx].Count)
	if cnt > 1 {
		people[idx].Count = cnt - 1
	} else {
		people = slices.Delete(people, idx, idx+1)
	}
	if len(people) == 0 {
		delete(s.reactions, key)
	} else {
		s.reactions[key] = people
	}
	if actor == SelfReactor {
		s.recomputeSelfIconLocked(key, people)
	}
	s.groups[slot].RecallVersion++
	s.change()
}

// SelfReactorsSnapshot returns a copy of SelfReactor's entries for (id, msg)
// so an optimistic clear can be rolled back cleanly on HTTP error.
func (s *Store) SelfReactorsSnapshot(id, msg model.ID) []Reactor {
	if s == nil || id.IsEmpty() || msg.IsEmpty() {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	slot, ok := s.lookup[model.ID(id.StripGroupPrefix())]
	if !ok {
		return nil
	}
	var out []Reactor
	for _, p := range s.reactions[identity{slot, msg}] {
		if p.User == SelfReactor && p.Emoji != "" {
			out = append(out, p)
		}
	}
	return out
}

// RestoreSelfReactions restores a previously snapshotted set of SelfReactor entries
// when an optimistic clear fails on the server.
func (s *Store) RestoreSelfReactions(id, msg model.ID, saved []Reactor) {
	if s == nil || id.IsEmpty() || msg.IsEmpty() || len(saved) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	slot, ok := s.lookup[model.ID(id.StripGroupPrefix())]
	if !ok {
		return
	}
	key := identity{slot, msg}
	if s.reactions == nil {
		s.reactions = make(map[identity][]Reactor)
	}
	people := slices.DeleteFunc(slices.Clone(s.reactions[key]), func(p Reactor) bool { return p.User == SelfReactor })
	for _, p := range saved {
		if p.Emoji == "" {
			continue
		}
		p.User = SelfReactor
		p.Count = max(1, p.Count)
		people = append(people, p)
	}
	s.reactions[key] = people
	s.recomputeSelfIconLocked(key, people)
	s.groups[slot].RecallVersion++
	s.change()
}

func (s *Store) bufferPendingReactionLocked(threadKey model.ID, pr pendingReaction) {
	if s.pendingReactions == nil {
		s.pendingReactions = make(map[model.ID][]pendingReaction)
	}
	if _, exists := s.pendingReactions[threadKey]; !exists && len(s.pendingReactions) >= maxPendingReactSlots {
		for k := range s.pendingReactions {
			delete(s.pendingReactions, k)
			break
		}
	}
	list := s.pendingReactions[threadKey]
	if len(list) >= maxPendingPerThread {
		list = slices.Delete(list, 0, 1)
	}
	s.pendingReactions[threadKey] = append(list, pr)
}

func (s *Store) flushPendingReactionsLocked(threadKey model.ID, slot int) {
	if len(s.pendingReactions) == 0 {
		return
	}
	list := s.pendingReactions[threadKey]
	if len(list) == 0 {
		return
	}
	delete(s.pendingReactions, threadKey)
	for _, pr := range list {
		if pr.clear {
			s.applyClearReactionsLocked(slot, pr.msg, pr.actor)
		} else {
			s.applyAddReactionLocked(slot, pr.msg, pr.actor, pr.icon, pr.at, pr.reactMsgID)
		}
	}
}

func (s *Store) applyAddReactionLocked(slot int, msg, actor model.ID, icon string, at time.Time, envelope string) bool {
	key := identity{slot, msg}
	if _, gone := s.recalled[key]; gone {
		return false
	}
	if s.reactions == nil {
		s.reactions = make(map[identity][]Reactor)
	}
	people, exists := s.reactions[key]
	if !exists && len(s.reactions) >= RecentIDs {
		for k := range s.reactions {
			delete(s.reactions, k)
			delete(s.selfReactIcon, k)
			break
		}
	}
	stamp := int64(0)
	if !at.IsZero() {
		stamp = at.UnixMilli()
	}
	idx := slices.IndexFunc(people, func(p Reactor) bool { return p.User == actor && p.Emoji == icon })
	if idx >= 0 {
		old := people[idx]
		old.Count = min(max(1, old.Count)+1, maxReactionCount)
		if stamp > old.When {
			old.When = stamp
		}
		if compareMsgID(envelope, old.Envelope) > 0 {
			old.Envelope = envelope
		}
		people[idx] = old
	} else {
		if len(people) >= 512 {
			people = slices.Delete(people, 0, 1)
		}
		people = append(people, Reactor{User: actor, Emoji: icon, Count: 1, When: stamp, Envelope: envelope})
	}
	s.reactions[key] = people
	if actor == SelfReactor {
		if s.selfReactIcon == nil {
			s.selfReactIcon = make(map[identity]string)
		}
		s.selfReactIcon[key] = icon
	}
	s.groups[slot].RecallVersion++
	return true
}

func (s *Store) applyClearReactionsLocked(slot int, msg, actor model.ID) bool {
	key := identity{slot, msg}
	if _, gone := s.recalled[key]; gone {
		return false
	}
	people := s.reactions[key]
	if len(people) == 0 {
		return false
	}
	next := slices.DeleteFunc(slices.Clone(people), func(p Reactor) bool { return p.User == actor })
	if len(next) == len(people) {
		return false
	}
	if len(next) == 0 {
		delete(s.reactions, key)
	} else {
		s.reactions[key] = next
	}
	if actor == SelfReactor {
		delete(s.selfReactIcon, key)
	}
	s.groups[slot].RecallVersion++
	return true
}

func (s *Store) recomputeSelfIconLocked(key identity, people []Reactor) {
	if s.selfReactIcon == nil {
		return
	}
	best := ""
	bestWhen := int64(-1)
	for _, p := range people {
		if p.User == SelfReactor && p.Emoji != "" {
			if p.When >= bestWhen {
				bestWhen = p.When
				best = p.Emoji
			}
		}
	}
	if best == "" {
		delete(s.selfReactIcon, key)
	} else {
		s.selfReactIcon[key] = best
	}
}

func (s *Store) reactionKeysForMessage(slot int, m Message) []identity {
	var keys [3]identity
	n := 0
	add := func(raw string) {
		if raw == "" || raw == "0" {
			return
		}
		id := model.ID(raw)
		for i := 0; i < n; i++ {
			if keys[i].id == id {
				return
			}
		}
		keys[n] = identity{slot, id}
		n++
	}
	add(m.ID)
	add(m.GlobalID)
	add(m.ClientID)
	return keys[:n]
}

func (s *Store) reactionsForMessageLocked(slot int, m Message) []Reactor {
	keys := s.reactionKeysForMessage(slot, m)
	if len(keys) == 0 {
		return nil
	}
	if len(keys) == 1 {
		return s.reactions[keys[0]]
	}
	var merged []Reactor
	for _, k := range keys {
		list := s.reactions[k]
		if len(list) == 0 {
			continue
		}
		if merged == nil {
			merged = slices.Clone(list)
			continue
		}
		for _, p := range list {
			idx := slices.IndexFunc(merged, func(cur Reactor) bool { return cur.User == p.User && cur.Emoji == p.Emoji })
			if idx >= 0 {
				merged[idx].Count = min(max(1, merged[idx].Count)+max(1, p.Count), maxReactionCount)
				if compareMsgID(p.Envelope, merged[idx].Envelope) > 0 {
					merged[idx].Envelope = p.Envelope
				}
				if p.When > merged[idx].When {
					merged[idx].When = p.When
				}
			} else {
				merged = append(merged, p)
			}
		}
	}
	return merged
}

func (s *Store) Reactors(slot int, mid string) []Reactor {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Reactor
	for _, p := range s.reactions[identity{slot, model.ID(mid)}] {
		if p.Emoji != "" {
			if p.Count <= 0 {
				p.Count = 1
			}
			out = append(out, p)
		}
	}
	return out
}

// ReactorsForMessage looks up reactions across m.ID, m.GlobalID, and m.ClientID.
func (s *Store) ReactorsForMessage(slot int, m Message) []Reactor {
	s.mu.Lock()
	defer s.mu.Unlock()
	raw := s.reactionsForMessageLocked(slot, m)
	if len(raw) == 0 {
		return nil
	}
	out := make([]Reactor, 0, len(raw))
	for _, p := range raw {
		if p.Emoji != "" {
			if p.Count <= 0 {
				p.Count = 1
			}
			out = append(out, p)
		}
	}
	return out
}

// SelfReaction returns the current user's active reaction icon for (slot, mid),
// or "" if the current user has not reacted to this message.
func (s *Store) SelfReaction(slot int, mid string) string {
	if s == nil || mid == "" {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := identity{slot, model.ID(mid)}
	if icon := s.selfReactIcon[key]; icon != "" {
		return icon
	}
	best := ""
	bestWhen := int64(-1)
	for _, p := range s.reactions[key] {
		if p.User == SelfReactor && p.Emoji != "" && p.When >= bestWhen {
			bestWhen = p.When
			best = p.Emoji
		}
	}
	return best
}

// SelfReactionForMessage returns the current user's active reaction icon across
// m.ID, m.GlobalID, and m.ClientID.
func (s *Store) SelfReactionForMessage(slot int, m Message) string {
	if s == nil {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, k := range s.reactionKeysForMessage(slot, m) {
		if icon := s.selfReactIcon[k]; icon != "" {
			return icon
		}
	}
	best := ""
	bestWhen := int64(-1)
	for _, p := range s.reactionsForMessageLocked(slot, m) {
		if p.User == SelfReactor && p.Emoji != "" && p.When >= bestWhen {
			bestWhen = p.When
			best = p.Emoji
		}
	}
	return best
}

func applyReactions(m *Message, people []Reactor) {
	m.Reaction, m.ReactionCount, m.LastPeerReaction = "", 0, ""
	bestWhen := int64(-1)
	for _, p := range people {
		if p.Emoji != "" {
			n := max(1, p.Count)
			m.ReactionCount += n
			if p.User != SelfReactor && compareMsgID(p.Envelope, m.LastPeerReaction) > 0 {
				m.LastPeerReaction = p.Envelope
			}
			if m.Reaction == "" || p.When >= bestWhen {
				bestWhen = p.When
				m.Reaction = p.Emoji
			}
		}
	}
}
