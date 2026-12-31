// Package inbox keeps one compact state per conversation. The core dispatcher
// owns incoming order. Drawing runs separately and consumes snapshots on demand.
package inbox

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"

	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
)

const (
	MaxPreview = 112
	MaxPage    = 32
	RecentIDs  = 4096
	MaxGroups  = 65536
)

type Row struct {
	Removed                             bool // hidden until the first message after a deletion
	ID                                  model.ID
	Name                                string
	Members                             int
	Preview                             string
	At                                  int64
	Pinned, Direct, Muted, Friend, Left bool
	Avatar                              string
	RecallVersion                       uint64
	LastID, LastClientID, LastGlobalID  string
	Unread, Received, Incoming          uint64
	UnreadReceipts                      []UnreadReceipt

	// Structured conversation-row preview & badge metadata (Wave 4A).
	LastSelf       bool
	LastSender     string
	LastSenderID   model.ID
	LastMsgType    string
	LastAction     string
	LastRecalled   bool
	LastMissedCall bool
	LastUrgency    int
	HasMention     bool
	LastE2EE       bool
	LastTransient  bool
	LastSkipUnread bool
	MarkOnly       bool
	IsCommunity    bool
	MemberAvatars  []string
	IsOA           bool
	OAVerified     bool
	IsE2EE         bool
	Blocked        bool
	Online         bool
}
type group struct {
	membershipChanged bool
	pinEdited         uint64
	deleted           DeletionBoundary
	deletedAtOpen     func(string) bool
	Row
	// Friend directory data stays in memory, outside Row, snapshots and
	// the message journal. Local aliases must never become a shared name.
	cardName, cardPhone, cardCover string
	prev, next                     int
	tail                           int64
	markOnly                       bool
	unreadRestored                 bool
	temporaryUnread                uint64
	previewEnd                     int64
	durableHead, durableGlobal     string
	durableAt                      int64
}
type identity struct {
	slot int
	id   model.ID
}
type Stats struct {
	Groups                                                   int
	Processed, Accepted, Duplicates, Rejected, Unread, Bytes uint64
	Err                                                      error
}

// Sink accepts ordered, immutable messages. Implementations must not call
// back into Store, as delivery is serialized with the in-memory journal.
type Sink interface {
	Put(model.ID, Message)
	Forget(model.ID, string)
}

// Implementations must use only in-memory state under the snapshot lock.
type messageDeletionSource interface {
	DeletedMessageFilter(model.ID) func(string) bool
}

type documentControlSource interface {
	// DocumentHidden is called under the journal lock and must not do I/O.
	DocumentHidden(id model.ID, mid, client, author string, self bool) bool
	RecordDocumentDeletes(model.ID, []model.Message) bool
}

// StatusSink is an optional extension of Sink that persists monotonic
// delivery/seen status updates to durable storage.
type StatusSink interface {
	SetStatus(model.ID, string, DeliveryStatus)
}

type oaFlagsState struct {
	isOA       bool
	oaVerified bool
}

type threadStatusWatermark struct {
	deliveredMaxID string
	seenMaxID      string
	seenMaxTS      int64
}

type statusIdentity struct {
	identity
	space byte
}

const (
	serverMessageID byte = iota
	cloudMessageID
	clientMessageID
)

type Store struct {
	sink                Sink
	deletedSource       messageDeletionSource
	documentSource      documentControlSource
	writer              sync.Mutex
	outOfOrder          bool
	reactions           map[identity][]Reactor
	selfReactIcon       map[identity]string
	pendingReactions    map[model.ID][]pendingReaction
	seenReactMsgIDs     map[reactionTarget]struct{}
	seenReactOrder      []reactionTarget
	seenReactNext       int
	pendingReactEchoes  map[string]time.Time
	statuses            map[statusIdentity]DeliveryStatus
	threadWatermarks    map[model.ID]threadStatusWatermark
	pendingOAFlags      map[model.ID]oaFlagsState
	mu                  sync.Mutex
	groups              []group
	pinned              []int // stable slots, highest pin priority first
	pinRevision         uint64
	lookup              map[model.ID]int
	marks               map[model.ID]bool
	first, last, active int
	seen                map[identity]struct{}
	echoes              map[identity]int64
	nextExpiry          atomic.Int64
	recent              [RecentIDs]identity
	pos                 int
	stats               Stats
	history             *journal
	revision            atomic.Uint64
	notify              chan struct{}
	onWake              atomic.Pointer[func()]
	recalled            map[identity]struct{}
	deletedMessages     map[identity]struct{}
	clearedMsgID        map[model.ID]string
	replayAfter         map[model.ID]string
	selfID              model.ID
	sendToMeID          model.ID
}

func normalizeBareUserID(id model.ID) model.ID {
	return model.ID(strings.TrimPrefix(strings.TrimSpace(id.String()), "u"))
}

func (s *Store) isSendToMeLocked(id model.ID) bool {
	if s == nil || s.sendToMeID.IsEmpty() || id.IsEmpty() {
		return false
	}
	return normalizeBareUserID(id) == s.sendToMeID
}

// SetSendToMeID records the account's SendToMe ("My Documents") thread ID and
// ensures it is never flagged as an Official Account.
func (s *Store) SetSendToMeID(id model.ID) {
	if s == nil {
		return
	}
	bare := normalizeBareUserID(id)
	if bare.IsEmpty() || bare == "0" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sendToMeID = bare
	tid := model.ID("u" + bare.String())
	delete(s.pendingOAFlags, tid)
	delete(s.pendingOAFlags, bare)
	if i, ok := s.lookup[tid]; ok {
		g := &s.groups[i]
		if g.IsOA || g.OAVerified {
			g.IsOA = false
			g.OAVerified = false
			s.change()
		}
	}
}

func newStore(capacity int, h *journal) *Store {
	return &Store{groups: make([]group, 0, capacity), lookup: make(map[model.ID]int, capacity), first: -1, last: -1, active: -1, seen: make(map[identity]struct{}, RecentIDs), history: h, notify: make(chan struct{}, 1)}
}
func NewPrivate() *Store { return newStore(128, memoryJournal()) }
func (s *Store) SetSink(sink Sink) {
	s.writer.Lock()
	defer s.writer.Unlock()
	s.sink = sink
	s.mu.Lock()
	s.deletedSource, _ = sink.(messageDeletionSource)
	s.documentSource, _ = sink.(documentControlSource)
	for i := range s.groups {
		g := &s.groups[i]
		g.deletedAtOpen = nil
		if s.deletedSource != nil {
			g.deletedAtOpen = s.deletedSource.DeletedMessageFilter(g.ID)
		}
	}
	s.mu.Unlock()
	if src, ok := sink.(membershipSink); ok {
		changes := src.MembershipChanges()
		s.mu.Lock()
		for id, left := range changes {
			i := s.register(id)
			if i < 0 || s.groups[i].Direct || s.groups[i].membershipChanged {
				continue
			}
			s.groups[i].Left = left
			if left {
				s.unpinLocked(i)
			}
		}
		if len(changes) > 0 {
			s.change()
		}
		s.mu.Unlock()
	}
	if src, ok := sink.(deletionSource); ok {
		// Restore before any archive previews or network backfill can run.
		cuts := src.DeletionBoundaries()
		s.mu.Lock()
		for id, b := range cuts {
			i := s.register(id)
			if i < 0 {
				continue
			}
			g := &s.groups[i]
			g.deleted = b
			g.Removed = g.LastID == "" || b.Covers(g.At, g.LastID)
			if g.Removed {
				s.unpinLocked(i)
			}
			s.rememberClear(id, b.ID)
		}
		if len(cuts) > 0 {
			s.change()
		}
		s.mu.Unlock()
	}
}
func (s *Store) Describe(id model.ID, name string, members int) {
	s.DescribeWithAvatar(id, name, members, "")
}
func (s *Store) DescribeWithAvatar(id model.ID, name string, members int, avatar string) {
	s.describe(id, name, members, avatar, false)
}

// SetGroupMeta updates community status and up to 4 member avatar URLs on a group row.
func (s *Store) SetGroupMeta(id model.ID, isCommunity bool, memberAvatars []string) {
	if id.IsEmpty() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := model.ID(id.StripGroupPrefix())
	i, ok := s.lookup[key]
	if !ok {
		return
	}
	g := &s.groups[i]
	changed := false
	if isCommunity && !g.IsCommunity {
		g.IsCommunity = true
		changed = true
	}
	if len(memberAvatars) > 0 {
		clean := make([]string, 0, min(4, len(memberAvatars)))
		for _, u := range memberAvatars {
			u = strings.TrimSpace(u)
			if u != "" && len(u) <= 2048 && !slices.Contains(clean, u) {
				clean = append(clean, u)
				if len(clean) >= 4 {
					break
				}
			}
		}
		if len(clean) > 0 && !slices.Equal(g.MemberAvatars, clean) {
			g.MemberAvatars = clean
			changed = true
		}
	}
	if changed {
		s.change()
	}
}

// SetOAFlags updates only OA identity and verification flags without clobbering
// Blocked/Online/IsE2EE. If the thread is not yet registered, flags are buffered
// and applied automatically when the thread registers.
func (s *Store) SetOAFlags(id model.ID, isOA, oaVerified bool) {
	if s == nil || id.IsEmpty() {
		return
	}
	if oaVerified {
		isOA = true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := model.ID(id.StripGroupPrefix())
	if s.isSendToMeLocked(key) {
		delete(s.pendingOAFlags, key)
		if i, ok := s.lookup[key]; ok {
			g := &s.groups[i]
			if g.IsOA || g.OAVerified {
				g.IsOA = false
				g.OAVerified = false
				s.change()
			}
		}
		return
	}
	i, ok := s.lookup[key]
	if !ok {
		if s.pendingOAFlags == nil {
			s.pendingOAFlags = make(map[model.ID]oaFlagsState)
		}
		if len(s.pendingOAFlags) >= MaxGroups {
			return
		}
		cur := s.pendingOAFlags[key]
		cur.isOA = cur.isOA || isOA
		cur.oaVerified = cur.oaVerified || oaVerified
		s.pendingOAFlags[key] = cur
		return
	}
	g := &s.groups[i]
	nextOA := g.IsOA || isOA
	nextVer := g.OAVerified || oaVerified
	if g.IsOA == nextOA && g.OAVerified == nextVer {
		return
	}
	g.IsOA = nextOA
	g.OAVerified = nextVer
	if nextOA {
		g.cardName, g.cardPhone, g.cardCover = "", "", ""
	}
	s.change()
}

// SetPeerFlags updates direct-peer flags (OA, verified, blocked, online, E2EE) on an existing row.
func (s *Store) SetPeerFlags(id model.ID, isOA, oaVerified, blocked, online, isE2EE bool) {
	if id.IsEmpty() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := model.ID(id.StripGroupPrefix())
	if s.isSendToMeLocked(key) {
		isOA = false
		oaVerified = false
	}
	i, ok := s.lookup[key]
	if !ok {
		return
	}
	g := &s.groups[i]
	if g.IsOA == isOA && g.OAVerified == oaVerified && g.Blocked == blocked && g.Online == online && g.IsE2EE == isE2EE {
		return
	}
	g.IsOA = isOA
	g.OAVerified = oaVerified
	g.Blocked = blocked
	if blocked || isOA || oaVerified {
		g.cardName, g.cardPhone, g.cardCover = "", "", ""
	}
	g.Online = online
	g.IsE2EE = isE2EE
	s.change()
}

// SetBlocked updates the blocked flag on a direct conversation row.
func (s *Store) SetBlocked(id model.ID, blocked bool) {
	if id.IsEmpty() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := model.ID(id.StripGroupPrefix())
	i, ok := s.lookup[key]
	if !ok {
		return
	}
	if s.groups[i].Blocked != blocked {
		s.groups[i].Blocked = blocked
		if blocked {
			s.groups[i].cardName, s.groups[i].cardPhone, s.groups[i].cardCover = "", "", ""
		}
		s.change()
	}
}

// SetOnline updates the online presence flag on a direct conversation row.
func (s *Store) SetOnline(id model.ID, online bool) {
	if id.IsEmpty() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := model.ID(id.StripGroupPrefix())
	i, ok := s.lookup[key]
	if !ok {
		return
	}
	if s.groups[i].Online != online {
		s.groups[i].Online = online
		s.change()
	}
}

// SetE2EE updates the E2EE flag on a conversation row.
func (s *Store) SetE2EE(id model.ID, enabled bool) {
	if id.IsEmpty() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := model.ID(id.StripGroupPrefix())
	i, ok := s.lookup[key]
	if !ok {
		return
	}
	if s.groups[i].IsE2EE != enabled {
		s.groups[i].IsE2EE = enabled
		s.change()
	}
}

// A direct message does not imply friendship. Only the directory and an
// explicit friendship flag on a profile may promote a peer to a contact.
func (s *Store) RemoveFriend(uid model.ID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i, ok := s.lookup["u"+uid]; ok {
		s.groups[i].Friend = false
		s.groups[i].cardName, s.groups[i].cardPhone, s.groups[i].cardCover = "", "", ""
		s.change()
	}
}

// SetFriendCard stores only fields supplied by the current account's friend
// list. Empty fields replace old values when a contact hides their number.
func (s *Store) SetFriendCard(uid model.ID, name, phone string) {
	s.SetFriendDetails(uid, name, phone, "")
}

// SetFriendDetails keeps the directory cover in memory, outside Row and archive snapshots.
func (s *Store) SetFriendDetails(uid model.ID, name, phone, cover string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i, ok := s.lookup["u"+uid]; ok && s.groups[i].Friend && !s.groups[i].Blocked && !s.groups[i].IsOA && !s.groups[i].OAVerified {
		s.groups[i].cardName = short(name)
		s.groups[i].cardPhone = phone
		if len(cover) > 2048 {
			cover = ""
		}
		if s.groups[i].cardCover != cover {
			s.groups[i].cardCover = cover
			s.change()
		}
	}
}

func (s *Store) FriendCover(uid model.ID) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i, ok := s.lookup["u"+uid]; ok && s.groups[i].Friend && !s.groups[i].Blocked && !s.groups[i].IsOA && !s.groups[i].OAVerified {
		return s.groups[i].cardCover
	}
	return ""
}

func (s *Store) FriendCard(uid model.ID) (name, phone string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i, ok := s.lookup["u"+uid]; ok && s.groups[i].Friend && !s.groups[i].Blocked && !s.groups[i].IsOA && !s.groups[i].OAVerified {
		return s.groups[i].cardName, s.groups[i].cardPhone
	}
	return "", ""
}

func (s *Store) DescribeFriend(uid model.ID, name, avatar string) {
	if uid.IsEmpty() || uid == "0" {
		return
	}
	s.describe("u"+uid, name, 0, avatar, true)
}

func (s *Store) describe(id model.ID, name string, members int, avatar string, friend bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.register(model.ID(id.StripGroupPrefix()))
	if i < 0 {
		return
	}
	s.groups[i].Direct = strings.HasPrefix(id.String(), "u")
	if friend {
		s.groups[i].Friend = true
	}
	if avatar != "" && len(avatar) <= 2048 {
		s.groups[i].Avatar = avatar
	}
	if name != "" {
		s.groups[i].Name = short(name)
	}
	if members > 0 {
		s.groups[i].Members = members
	}
	s.change()
}
func (s *Store) Close() error {
	s.writer.Lock()
	defer s.writer.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.groups {
		s.groups[i].cardName, s.groups[i].cardPhone, s.groups[i].cardCover = "", "", ""
	}
	if s.history == nil {
		return nil
	}
	clear(s.history.buf)
	s.history = nil
	return nil
}
func (s *Store) Revision() uint64         { return s.revision.Load() }
func (s *Store) Changes() <-chan struct{} { return s.notify }
func (s *Store) change() {
	s.revision.Add(1)
	select {
	case s.notify <- struct{}{}:
	default:
	}
	if fn := s.onWake.Load(); fn != nil && *fn != nil {
		(*fn)()
	}
}
func (s *Store) register(id model.ID) int {
	if i, ok := s.lookup[id]; ok {
		return i
	}
	if len(s.groups) >= MaxGroups || len(id) == 0 || len(id) > 128 {
		return -1
	}
	i := len(s.groups)
	s.groups = append(s.groups, group{Row: Row{ID: id, Direct: strings.HasPrefix(id.String(), "u")}, prev: s.last, next: -1, tail: -1})
	if s.deletedSource != nil {
		s.groups[i].deletedAtOpen = s.deletedSource.DeletedMessageFilter(id)
	}
	if s.last >= 0 {
		s.groups[s.last].next = i
	} else {
		s.first = i
	}
	s.last = i
	s.lookup[id] = i
	s.applyMark(&s.groups[i], s.marks[id])
	if flags, ok := s.pendingOAFlags[id]; ok {
		if !s.isSendToMeLocked(id) {
			s.groups[i].IsOA = s.groups[i].IsOA || flags.isOA
			s.groups[i].OAVerified = s.groups[i].OAVerified || flags.oaVerified
		}
		delete(s.pendingOAFlags, id)
	}
	s.flushPendingReactionsLocked(id, i)
	return i
}
func (s *Store) Seed(n int) []model.ID {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n < 0 || n > MaxGroups {
		panic("invalid seed count")
	}
	ids := make([]model.ID, n)
	for i := range ids {
		ids[i] = model.ID(strconv.Itoa(i + 1))
		s.register(ids[i])
	}
	s.change()
	return ids
}
func (s *Store) promote(i int) {
	if i == s.first {
		return
	}
	g := &s.groups[i]
	s.groups[g.prev].next = g.next
	if g.next >= 0 {
		s.groups[g.next].prev = g.prev
	} else {
		s.last = g.prev
	}
	g.next = s.first
	g.prev = -1
	s.groups[s.first].prev = i
	s.first = i
}
func short(v string) string {
	if len(v) <= MaxPreview {
		return v
	}
	n := MaxPreview
	for n > 0 && !utf8.RuneStart(v[n]) {
		n--
	}
	return strings.Clone(v[:n])
}

// canonicalDirectThreadID normalizes direct-chat and Cloud của tôi peer IDs
// identically to sync.go so idTo="0" and self-sent Cloud của tôi events never
// split into a phantom u<selfID> thread alongside u<sendToMeID>.
func canonicalDirectThreadID(c *zalo.Client, peer model.ID, isSelf bool) model.ID {
	raw := model.ID(strings.TrimPrefix(strings.TrimSpace(peer.String()), "u"))
	var selfID, sendToMeID model.ID
	if c != nil {
		selfID = model.ID(strings.TrimPrefix(strings.TrimSpace(c.SelfID().String()), "u"))
		sendToMeID = model.ID(strings.TrimPrefix(strings.TrimSpace(c.SendToMeID().String()), "u"))
	}
	if raw == "" || raw == "0" {
		if !isSelf {
			return ""
		}
		if sendToMeID != "" && sendToMeID != "0" {
			return model.ID("u" + sendToMeID.String())
		}
		if selfID != "" && selfID != "0" {
			return model.ID("u" + selfID.String())
		}
		return ""
	}
	if (selfID != "" && raw == selfID) || (sendToMeID != "" && raw == sendToMeID) {
		if sendToMeID != "" && sendToMeID != "0" {
			return model.ID("u" + sendToMeID.String())
		}
		if selfID != "" && selfID != "0" {
			return model.ID("u" + selfID.String())
		}
	}
	return model.ID("u" + raw.String())
}

func (s *Store) Bind(c *zalo.Client) func() {
	if c != nil {
		s.mu.Lock()
		s.selfID = normalizeBareUserID(c.SelfID())
		if s2m := normalizeBareUserID(c.SendToMeID()); !s2m.IsEmpty() && s2m != "0" {
			s.sendToMeID = s2m
			tid := model.ID("u" + s2m.String())
			delete(s.pendingOAFlags, tid)
			delete(s.pendingOAFlags, s2m)
			if idx, ok := s.lookup[tid]; ok {
				s.groups[idx].IsOA = false
				s.groups[idx].OAVerified = false
			}
		}
		s.mu.Unlock()
	}
	groupOff := c.Handle.OnGroupMessage(func(_ context.Context, v event.GroupMessage) {
		if !v.MsgType.IsHistoryControl() {
			if v.Offline {
				s.Replay(v, "")
			} else {
				s.Add(v)
			}
		}
	})
	directOff := c.Handle.OnMessage(func(_ context.Context, v event.Message) {
		if v.MsgType == model.MsgTypeUndo {
			return
		}
		peer := v.UIDFrom
		if v.IsSelf {
			peer = v.IDTo
		}
		id := canonicalDirectThreadID(c, peer, v.IsSelf)
		if id == "" {
			return
		}
		if v.MsgType == model.MsgTypeDelete {
			if v.IsSelf {
				s.ApplyDocumentDelete(id, v.Message)
			}
			return
		}
		ev := event.GroupMessage{GroupID: id, Message: v.Message, IsSelf: v.IsSelf}
		if v.Offline {
			s.Replay(ev, "")
		} else {
			s.Add(ev)
		}
	})
	clearOff := c.Handle.OnClearUnread(func(_ context.Context, v event.ClearUnread) {
		id := model.ID(v.ConvID.StripGroupPrefix())
		if !v.IsGroup && !strings.HasPrefix(v.ConvID.String(), "g") {
			id = canonicalDirectThreadID(c, v.ConvID, true)
		}
		if id == "" {
			return
		}
		if !v.HasMessageCursor() {
			return
		}
		s.clearUnreadUpTo(id, v.LastMsgID.String(), true)
	})
	undoOff := c.Handle.OnUndo(func(_ context.Context, v event.Undo) {
		id := v.GroupID
		if !v.IsGroup {
			peer := v.UIDFrom
			if v.IsSelf {
				peer = v.IDTo
			}
			id = canonicalDirectThreadID(c, peer, v.IsSelf)
		}
		s.Recall(id, v.GlobalMsgID)
	})
	reactionOff := c.Handle.OnReaction(func(_ context.Context, v event.Reaction) {
		id := v.GroupID
		if !v.IsGroup {
			peer := v.SenderID
			if v.IsSelf {
				peer = v.TargetID
			}
			id = canonicalDirectThreadID(c, peer, v.IsSelf)
		}
		isSelfActor := v.IsSelf || v.SenderID == c.SelfID() || v.SenderID == "0"
		if isSelfActor && v.ReactClientID != "" && s.consumeSelfReactEcho(v.ReactClientID) {
			return
		}
		targetMsgID := v.MsgID
		if targetMsgID.IsEmpty() || targetMsgID == "0" {
			targetMsgID = model.ID(v.CliMsgID)
		}
		if targetMsgID.IsEmpty() {
			return
		}
		actor := v.SenderID
		if isSelfActor {
			actor = SelfReactor
		}
		if v.RType == -1 {
			s.ClearReactions(id, targetMsgID, actor)
			return
		}
		icon, ok := ReactionEmoji[v.Icon]
		if !ok || icon == "" {
			if mapped, mappedOK := reactionEmojiFromRType(v.RType); mappedOK {
				icon, ok = mapped, true
			}
		}
		if ok {
			if icon == "" {
				s.ClearReactions(id, targetMsgID, actor)
			} else {
				s.AddReaction(id, targetMsgID, actor, icon, v.Timestamp, v.ReactMsgID.String())
			}
		}
	})
	deliveredOff := c.Handle.OnDelivered(func(_ context.Context, v event.Delivered) {
		id := receiptThreadIDForClient(c, v.ConvID, v.IsGroup)
		if !id.IsEmpty() {
			s.ApplyReceipt(id, v.MsgID, v.CliMsgID, v.GlobalOnly, v.Timestamp, StatusDelivered)
		}
	})
	seenOff := c.Handle.OnSeen(func(_ context.Context, v event.Seen) {
		id := receiptThreadIDForClient(c, v.ConvID, v.IsGroup)
		if !id.IsEmpty() {
			s.ApplyReceipt(id, v.MsgID, v.CliMsgID, v.GlobalOnly, v.Timestamp, StatusSeen)
		}
	})
	return func() {
		groupOff()
		directOff()
		clearOff()
		undoOff()
		reactionOff()
		deliveredOff()
		seenOff()
	}
}

func receiptThreadIDForClient(c *zalo.Client, convID model.ID, isGroup bool) model.ID {
	if convID.IsEmpty() || convID == "0" {
		return ""
	}
	if isGroup || strings.HasPrefix(convID.String(), "g") {
		return model.ID(convID.StripGroupPrefix())
	}
	return canonicalDirectThreadID(c, convID, true)
}

func receiptThreadID(convID model.ID, isGroup bool) model.ID {
	return receiptThreadIDForClient(nil, convID, isGroup)
}

// MarkStatus records a monotonic delivery status transition for a message and
// forwards it to an optional StatusSink.
func (s *Store) MarkStatus(id, msg model.ID, status DeliveryStatus) {
	s.markStatus(id, msg, 0, status, serverMessageID, false)
}

// ApplyReceipt keeps client IDs and cloud pagination IDs exact. Only an
// original msgId can advance the conversation's server read cursor.
func (s *Store) ApplyReceipt(id, msg model.ID, client string, globalOnly bool, ts int64, status DeliveryStatus) {
	if msg != "" && msg != "0" && globalOnly {
		s.markStatus(id, msg, 0, status, cloudMessageID, false)
	} else if (msg == "" || msg == "0") && client != "" && client != "0" {
		s.markStatus(id, model.ID(client), 0, status, clientMessageID, false)
	} else {
		s.MarkStatusUpTo(id, msg, ts, status)
	}
}

// MarkStatusUpTo records a monotonic delivery/seen status transition for msg
// AND advances the per-thread monotonic Delivered/Seen watermark so earlier
// outgoing messages automatically reflect Delivered/Seen even when only the
// newest msgId or timestamp was pushed by the server.
func (s *Store) MarkStatusUpTo(id, msg model.ID, ts int64, status DeliveryStatus) {
	s.markStatus(id, msg, ts, status, serverMessageID, true)
}

func (s *Store) markStatus(id, msg model.ID, ts int64, status DeliveryStatus, space byte, cumulative bool) {
	if s == nil || id.IsEmpty() || status == StatusNone || len(msg) > 128 {
		return
	}
	if msg == "0" {
		msg = ""
	}
	if msg.IsEmpty() && ts <= 0 {
		return
	}
	s.writer.Lock()
	defer s.writer.Unlock()
	var persistID model.ID
	var finalStatus DeliveryStatus
	defer func() {
		if space == serverMessageID && persistID != "" && !msg.IsEmpty() && finalStatus != StatusNone {
			if ss, ok := s.sink.(StatusSink); ok {
				ss.SetStatus(persistID, msg.String(), finalStatus)
			}
		}
	}()
	s.mu.Lock()
	defer s.mu.Unlock()
	threadKey := model.ID(id.StripGroupPrefix())
	changed := false

	// Advance monotonic per-thread watermarks for Delivered/Seen even if slot
	// has not registered yet (e.g. startup 518/519 offline receipts).
	if cumulative && (msg == "" || strings.Trim(msg.String(), "0123456789") == "") && (status == StatusDelivered || status == StatusSeen) {
		if s.threadWatermarks == nil {
			s.threadWatermarks = make(map[model.ID]threadStatusWatermark)
		}
		if _, exists := s.threadWatermarks[threadKey]; !exists && len(s.threadWatermarks) >= MaxGroups {
			for k := range s.threadWatermarks {
				delete(s.threadWatermarks, k)
				break
			}
		}
		wm := s.threadWatermarks[threadKey]
		wmChanged := false
		if !msg.IsEmpty() {
			ms := msg.String()
			if wm.deliveredMaxID == "" || compareMsgID(ms, wm.deliveredMaxID) > 0 {
				wm.deliveredMaxID = ms
				wmChanged = true
			}
			if status == StatusSeen && (wm.seenMaxID == "" || compareMsgID(ms, wm.seenMaxID) > 0) {
				wm.seenMaxID = ms
				wmChanged = true
			}
		}
		// A receipt's arrival time may be later than a newer unread message.
		if msg.IsEmpty() && status == StatusSeen && ts > wm.seenMaxTS {
			wm.seenMaxTS = ts
			wmChanged = true
		}
		if wmChanged {
			s.threadWatermarks[threadKey] = wm
			changed = true
		}
	}

	slot, ok := s.lookup[threadKey]
	if !ok {
		if changed {
			s.change()
		}
		return
	}
	if !msg.IsEmpty() {
		key := statusIdentity{identity{slot, msg}, space}
		if _, gone := s.recalled[key.identity]; !gone {
			if s.statuses == nil {
				s.statuses = make(map[statusIdentity]DeliveryStatus)
			}
			prev := s.statuses[key]
			next := MergeStatus(prev, status)
			if next != prev {
				if _, exists := s.statuses[key]; !exists && len(s.statuses) >= RecentIDs {
					for k := range s.statuses {
						delete(s.statuses, k)
						break
					}
				}
				s.statuses[key] = next
				persistID = s.groups[slot].ID
				finalStatus = next
				changed = true
			}
		}
	}
	if changed {
		s.groups[slot].RecallVersion++
		s.change()
	}
}
func (s *Store) Recall(id, msg model.ID) { s.removeMessage(id, msg, false) }

// DeleteForMe removes the row from this timeline. Recall leaves a placeholder.
func (s *Store) DeleteForMe(id, msg model.ID) { s.removeMessage(id, msg, true) }

func (s *Store) removeMessage(id, msg model.ID, onlyMe bool) {
	s.writer.Lock()
	defer s.writer.Unlock()
	var key model.ID
	var badge UnreadCheckpoint
	defer func() {
		if key != "" && s.sink != nil {
			if sink, ok := s.sink.(UnreadSink); ok && badge.ID != "" {
				sink.PutWithUnread(key, Message{ID: msg.String(), At: time.Now().UnixMilli(), Recalled: true, DeletedForMe: onlyMe}, badge)
			} else if onlyMe {
				s.sink.Put(key, Message{ID: msg.String(), At: time.Now().UnixMilli(), Recalled: true, DeletedForMe: true})
			} else {
				s.sink.Forget(key, msg.String())
			}
		}
	}()
	s.mu.Lock()
	defer s.mu.Unlock()
	if id.IsEmpty() || msg.IsEmpty() || msg == "0" || len(msg) > 128 {
		return
	}
	i := s.register(model.ID(id.StripGroupPrefix()))
	if i < 0 {
		return
	}
	g := &s.groups[i]
	key = g.ID
	// Only server undo can identify the original by its cloud ID. A private
	// deletion already targets the exact original ID selected in the UI.
	s.rememberRecalled(i, msg)
	if !onlyMe {
		if mid := g.originalMessageID(msg); mid != msg {
			msg = mid
			s.rememberRecalled(i, msg)
		}
	}
	if onlyMe {
		if s.deletedMessages == nil {
			s.deletedMessages = make(map[identity]struct{})
		}
		if len(s.deletedMessages) >= RecentIDs {
			for old := range s.deletedMessages {
				delete(s.deletedMessages, old)
				break
			}
		}
		s.deletedMessages[identity{i, msg}] = struct{}{}
	}
	g.RecallVersion++
	s.removeRecalledUnread(g, msg)
	if onlyMe && g.LastID == msg.String() {
		s.previousPreview(i)
	} else if g.LastID == msg.String() {
		g.previewEnd = 0
		g.Preview = "Tin nhắn đã thu hồi"
		g.LastRecalled = true
		g.LastMsgType = ""
		g.LastAction = ""
		g.LastMissedCall = false
		g.LastUrgency = 0
	}
	badge = s.checkpoint(g)
	if onlyMe && badge.ID == "" && g.LastID == "" && !g.IsE2EE && !s.isSendToMeLocked(g.ID) {
		badge = UnreadCheckpoint{ID: g.ID, Head: msg.String(), Last: msg.String(), Read: msg.String(), Left: g.Left}
	}
	s.change()
}

// Called while the writer and store locks are held. Never hit disk here.
func (s *Store) previousPreview(i int) {
	g := &s.groups[i]
	g.At, g.LastID, g.Preview, g.previewEnd = 0, "", "", 0
	g.durableHead, g.durableGlobal, g.durableAt = "", "", 0
	applyRestoredMessageMeta(g, Message{})
	g.LastE2EE = false
	s.outOfOrder = true
	if s.history == nil {
		return
	}
	for cursor := g.tail; cursor >= 0; {
		list, next, err := s.history.page(i, cursor, MaxPage)
		if err != nil || len(list) == 0 {
			return
		}
		for _, m := range list {
			if s.messageDeleted(i, m) || m.Expired {
				continue
			}
			if s.recalledMessage(i, m) {
				m.Recall()
			}
			g.At, g.LastID, g.Preview, g.previewEnd = m.At, m.ID, short(SanitizeRestoredPreview(m)), m.Expires
			applyRestoredMessageMeta(g, m)
			g.rememberDurable(m)
			return
		}
		if next == cursor {
			return
		}
		cursor = next
	}
}

func (s *Store) messageDeleted(i int, m Message) bool {
	if m.DeletedForMe {
		return true
	}
	if i < 0 || i >= len(s.groups) {
		return false
	}
	if s.documentSource != nil && s.documentSource.DocumentHidden(s.groups[i].ID, m.ID, m.ClientID, m.UID, m.Self) {
		return true
	}
	if s.groups[i].deleted.Covers(m.At, m.ID) {
		return true
	}
	return s.deletedForMe(i, model.ID(m.ID))
}

func (s *Store) deletedForMe(i int, id model.ID) bool {
	if _, ok := s.deletedMessages[identity{i, id}]; ok {
		return true
	}
	check := s.groups[i].deletedAtOpen
	return check != nil && check(id.String())
}

func (s *Store) rememberRecalled(i int, msg model.ID) {
	if s.recalled == nil {
		s.recalled = make(map[identity]struct{})
	}
	if len(s.recalled) >= RecentIDs {
		for k := range s.recalled {
			delete(s.recalled, k)
			break
		}
	}
	key := identity{i, msg}
	s.recalled[key] = struct{}{}
	delete(s.reactions, key)
	delete(s.selfReactIcon, key)
	delete(s.statuses, statusIdentity{key, serverMessageID})
}

func (s *Store) recalledMessage(i int, m Message) bool {
	if _, ok := s.recalled[identity{i, model.ID(m.ID)}]; ok {
		return true
	}
	if m.GlobalID != "" && m.GlobalID != m.ID {
		_, ok := s.recalled[identity{i, model.ID(m.GlobalID)}]
		return ok && !s.deletedForMe(i, model.ID(m.GlobalID))
	}
	return false
}

var ReactionEmoji = map[model.ReactionIcon]string{
	model.ReactLike: "👍", model.ReactHeart: "❤️", model.ReactHaha: "😂", model.ReactWow: "😮", model.ReactCry: "😢", model.ReactAngry: "😡", model.ReactClear: "",
}

func (s *Store) Mark(i int, unread bool) {
	var badge UnreadCheckpoint
	s.lockUnread()
	defer s.unlockUnread(&badge)
	if i < 0 || i >= len(s.groups) {
		return
	}
	g := &s.groups[i]
	if unread {
		if g.Unread == 0 {
			g.markOnly = true
			g.MarkOnly = true
			g.Unread = 1
			s.stats.Unread++
		}
	} else {
		s.rememberPreviewRead(g)
		s.stats.Unread -= g.Unread
		g.Unread = 0
		g.temporaryUnread = 0
		g.UnreadReceipts = nil
		g.markOnly = false
		g.MarkOnly = false
		g.HasMention = false
		g.LastUrgency = 0
		delete(s.marks, g.ID)
		badge = s.checkpoint(g)
	}
	s.change()
}

func isWirePlaceholderTitle(s string) bool {
	return strings.EqualFold(strings.TrimSpace(s), "sendBubbleMessage")
}

func isRawJSONLeak(s string) bool {
	trimmed := strings.TrimSpace(s)
	return strings.HasPrefix(trimmed, "[{") || strings.HasPrefix(trimmed, "{\"")
}

func extractOAPreview(raw json.RawMessage) (string, string) {
	items := payloadArray(raw)
	if len(items) == 0 {
		if obj := payloadObject(raw); obj != nil {
			if elems := payloadArray(obj["elements"]); len(elems) > 0 {
				items = elems
			} else {
				t := payloadText(obj, "title", "description", "text", "header")
				if isWirePlaceholderTitle(t) {
					t = ""
				}
				return t, payloadText(obj, "thumb", "thumbUrl", "thumbnail", "image", "banner", "cover")
			}
		}
	}
	if len(items) == 0 {
		return "", ""
	}
	var fallbackTitle, fallbackThumb string
	for idx, rawItem := range items {
		obj := payloadObject(rawItem)
		if obj == nil {
			continue
		}
		itemType := strings.ToLower(payloadText(obj, "type"))
		subParams := payloadObject(obj["params"])
		get := func(keys ...string) string {
			if s := payloadText(obj, keys...); s != "" && !isWirePlaceholderTitle(s) {
				return s
			}
			if s := payloadText(subParams, keys...); s != "" && !isWirePlaceholderTitle(s) {
				return s
			}
			return ""
		}
		title := get("title", "description", "text", "header")
		thumb := get("thumb", "thumbUrl", "thumbnail", "image", "banner", "cover")
		if itemType == "l.a.header.full" || itemType == "l.a.header.only" || strings.Contains(itemType, "header") {
			if title != "" {
				return title, thumb
			}
			if fallbackThumb == "" && thumb != "" {
				fallbackThumb = thumb
			}
		}
		if fallbackTitle == "" && title != "" {
			fallbackTitle = title
		}
		if idx == 0 && fallbackThumb == "" && thumb != "" {
			fallbackThumb = thumb
		}
	}
	return fallbackTitle, fallbackThumb
}

// FormatCallPreview builds a clean localized Vietnamese call preview from the
// wire payload and action, NEVER returning Zalo's raw "sendBubbleMessage" placeholder.
func FormatCallPreview(obj map[string]json.RawMessage, action string, isSelf bool) string {
	var p map[string]json.RawMessage
	if obj != nil {
		p = payloadObject(obj["params"])
	}
	act := strings.ToLower(strings.TrimSpace(action))
	cc := parseCallCard(obj, p, act, 0)
	caller := isSelf
	if cc != nil && cc.HasIsCaller {
		caller = cc.IsCaller
	}
	isVideo := cc != nil && (cc.CallType == "video" || cc.CallType == "group_video")
	noun := "Cuộc gọi thoại"
	if isVideo {
		noun = "Cuộc gọi video"
	}
	if cc != nil && (act == "recommened.misscall" || cc.Missed) {
		if caller {
			return noun + " đi"
		}
		return noun + " nhỡ"
	}
	if cc != nil && (act == "recommened.calltime" || cc.DurationSec > 0) {
		if caller {
			return noun + " đi"
		}
		if cc.Direction == "incoming" || (cc.HasIsCaller && !cc.IsCaller) {
			return noun + " đến"
		}
		return noun
	}
	if act == "recommened.calling" {
		if cc != nil {
			switch cc.Reason {
			case 1:
				return "Người nhận bận"
			case 3:
				return "Người nhận từ chối"
			case 4, 5:
				return "Bạn đã hủy cuộc gọi"
			}
		}
		return noun + " đi"
	}
	if act == "recommened.receivecall" {
		return noun + " đến"
	}
	return noun
}

// SanitizePreviewText heals raw JSON array/object leaks and wire placeholders
// such as "sendBubbleMessage" for both live ingest and legacy archived rows.
func SanitizePreviewText(raw string, msgType string, payload json.RawMessage, isSelf bool) string {
	trimmed := strings.TrimSpace(raw)
	if isWirePlaceholderTitle(trimmed) {
		if len(payload) > 0 {
			if obj := payloadObject(payload); obj != nil {
				act := payloadText(obj, "action")
				if act != "" || msgType == string(MsgTypeCall) || msgType == string(model.MsgTypeContact) {
					return FormatCallPreview(obj, act, isSelf)
				}
			}
		}
		return "Cuộc gọi"
	}
	if isRawJSONLeak(trimmed) {
		if title, _ := extractOAPreview(json.RawMessage(trimmed)); title != "" {
			return title
		}
		if len(payload) > 0 {
			if title, _ := extractOAPreview(payload); title != "" {
				return title
			}
		}
		if obj := payloadObject(json.RawMessage(trimmed)); obj != nil {
			if t := payloadText(obj, "title", "description", "text", "msg", "customMsg", "message"); t != "" && !isWirePlaceholderTitle(t) {
				return t
			}
		}
		if msgType == string(MsgTypeOA) {
			return "[Tin nhắn Official Account]"
		}
		return "[Tin nhắn]"
	}
	return raw
}

// SanitizeRestoredPreview cleans a restored archive Message's preview text,
// repairing legacy archived raw JSON or "sendBubbleMessage" entries in-place.
func SanitizeRestoredPreview(m Message) string {
	x := m.Details()
	if isWirePlaceholderTitle(m.Text) {
		if len(x.Payload) > 0 {
			if obj := payloadObject(x.Payload); obj != nil {
				act := payloadText(obj, "action")
				return FormatCallPreview(obj, act, m.Self)
			}
		}
		c := m.Card()
		if c.Call != nil {
			isVideo := c.Call.CallType == "video" || c.Call.CallType == "group_video"
			noun := "Cuộc gọi thoại"
			if isVideo {
				noun = "Cuộc gọi video"
			}
			if c.Call.Missed && !m.Self {
				return noun + " nhỡ"
			}
			if m.Self {
				return noun + " đi"
			}
			return noun
		}
		return "Cuộc gọi"
	}
	if isRawJSONLeak(m.Text) {
		c := m.Card()
		if c.Template != nil && c.Template.Title != "" && !isRawJSONLeak(c.Template.Title) {
			return c.Template.Title
		}
		return SanitizePreviewText(m.Text, string(x.Type), x.Payload, m.Self)
	}
	if strings.TrimSpace(m.Text) == "[Tin nhắn Official Account]" && x.Type != MsgTypeOA {
		if title := extractArrayPreviewFallback(payloadArray(x.Payload), x.Type); title != "" {
			return title
		}
		return "[Tin nhắn]"
	}
	return m.Text
}

func extractArrayPreviewFallback(arr []json.RawMessage, msgType model.MsgType) string {
	switch msgType {
	case model.MsgTypePhoto, MsgTypePhotoGroup, MsgTypeDoodle:
		return "[Hình ảnh]"
	case model.MsgTypeVideo:
		return "[Video]"
	case model.MsgTypeFile:
		return "[Tệp]"
	case model.MsgTypeLink:
		return "[Liên kết]"
	case model.MsgTypeSticker:
		return "[Sticker]"
	case model.MsgTypeVoice:
		return "[Tin nhắn thoại]"
	case model.MsgTypeGIF:
		return "[GIF]"
	case MsgTypeECard:
		return "[Thiệp]"
	}
	for _, rawItem := range arr {
		item := payloadObject(rawItem)
		if item == nil {
			continue
		}
		subParams := payloadObject(item["params"])
		if fn := payloadText(item, "fileName", "filename", "file_name"); fn != "" {
			return "[Tệp] " + fn
		}
		if fn := payloadText(subParams, "fileName", "filename", "file_name"); fn != "" {
			return "[Tệp] " + fn
		}
		if payloadText(item, "fileUrl", "file_url") != "" || payloadText(subParams, "fileUrl", "file_url") != "" {
			return "[Tệp]"
		}
		if payloadText(item, "thumb", "thumbUrl", "thumbnail", "image", "photo", "oriUrl", "normalUrl") != "" ||
			payloadText(subParams, "thumb", "thumbUrl", "thumbnail", "image", "photo", "oriUrl", "normalUrl") != "" {
			return "[Hình ảnh]"
		}
		if payloadText(item, "href", "url") != "" || payloadText(subParams, "href", "url") != "" {
			return "[Liên kết]"
		}
	}
	return "[Tin nhắn]"
}

// Content keeps attachment URLs out of the text preview while extracting
// thumbnail URLs and accurate fallback labels without dropping typed payloads.
func Content(m model.Message) (string, string) {
	return ContentFor(m, false)
}

func ContentFor(m model.Message, isSelf bool) (string, string) {
	if IsPlainText(m) {
		if isRawJSONLeak(m.Content) || isWirePlaceholderTitle(m.Content) {
			return SanitizePreviewText(m.Content, string(m.MsgType), m.RawContent, isSelf), ""
		}
		return m.Content, ""
	}
	obj := payloadObject(m.RawContent)
	rawThumb := func() string {
		if m.Attachment != nil && m.Attachment.Thumb != "" {
			return m.Attachment.Thumb
		}
		if obj != nil {
			if u := payloadText(obj, "thumb", "thumbUrl", "thumbnail", "poster"); u != "" {
				return u
			}
		}
		return ""
	}
	boundThumb := func(u string) string {
		if len(u) > 2048 {
			return ""
		}
		return u
	}
	if m.MsgType == MsgTypeOA {
		title, thumb := extractOAPreview(m.RawContent)
		if title == "" && m.Content != "" && !isRawJSONLeak(m.Content) && !isWirePlaceholderTitle(m.Content) {
			title = m.Content
		}
		if title == "" {
			title = "[Tin nhắn Official Account]"
		}
		if thumb == "" {
			thumb = rawThumb()
		}
		return title, boundThumb(thumb)
	}
	if arr := payloadArray(m.RawContent); len(arr) > 0 {
		title, thumb := extractOAPreview(m.RawContent)
		if title == "" && m.Content != "" && !isRawJSONLeak(m.Content) && !isWirePlaceholderTitle(m.Content) {
			title = m.Content
		}
		if title == "" {
			title = extractArrayPreviewFallback(arr, m.MsgType)
		}
		if thumb == "" {
			thumb = rawThumb()
		}
		return title, boundThumb(thumb)
	}
	if m.MsgType == MsgTypeZinstant || m.MsgType == MsgTypeZinstantV2 {
		if m.MsgType == MsgTypeZinstantV2 {
			if preview := zinstantPreview(payloadObject(obj["zinstant_msg"])); preview != "" {
				return preview, boundThumb(rawThumb())
			}
		}
		p := payloadObject(obj["params"])
		z := payloadObject(obj["zinstant_data"])
		for _, cand := range []string{
			payloadText(obj, "title", "customMsg", "description", "text"),
			payloadText(z, "title", "customMsg", "description", "text"),
			payloadText(p, "title", "customMsg", "description", "text"),
		} {
			if cand != "" && !isRawJSONLeak(cand) && !isWirePlaceholderTitle(cand) {
				return cand, boundThumb(rawThumb())
			}
		}
		if m.Content != "" && !isRawJSONLeak(m.Content) && !isWirePlaceholderTitle(m.Content) {
			return m.Content, boundThumb(rawThumb())
		}
		return "[Tin nhắn Media]", boundThumb(rawThumb())
	}
	if m.MsgType == MsgTypeECard {
		p := payloadObject(obj["params"])
		for _, cand := range []string{
			payloadText(p, "previewTxt", "title", "msg", "description"),
			payloadText(obj, "previewTxt", "title", "msg", "description"),
		} {
			if cand != "" && !isRawJSONLeak(cand) && !isWirePlaceholderTitle(cand) {
				return cand, boundThumb(rawThumb())
			}
		}
		if m.Content != "" && !isRawJSONLeak(m.Content) && !isWirePlaceholderTitle(m.Content) {
			return m.Content, boundThumb(rawThumb())
		}
		return "[Thiệp]", boundThumb(rawThumb())
	}
	if m.MsgType == model.MsgTypeText || m.MsgType == "" {
		// Object payload under webchat (e.g. msginfo.actionlist).
		if title := payloadText(obj, "title", "description", "message"); title != "" && !isWirePlaceholderTitle(title) {
			return title, ""
		}
		if m.Content != "" && !isRawJSONLeak(m.Content) && !isWirePlaceholderTitle(m.Content) {
			return m.Content, ""
		}
		return "[Thông báo]", ""
	}
	if m.MsgType == model.MsgTypeLink {
		if m.Link != nil && m.Link.Title != "" && !isWirePlaceholderTitle(m.Link.Title) {
			return m.Link.Title, boundThumb(m.Link.ThumbURL)
		}
		if title := payloadText(obj, "title"); title != "" && !isWirePlaceholderTitle(title) {
			return title, boundThumb(rawThumb())
		}
		if m.Content != "" && !isRawJSONLeak(m.Content) && !isWirePlaceholderTitle(m.Content) {
			return m.Content, boundThumb(rawThumb())
		}
		return "[Liên kết]", boundThumb(rawThumb())
	}
	if m.MsgType == model.MsgTypePhoto || m.MsgType == MsgTypeDoodle || m.MsgType == MsgTypePhotoGroup {
		thumb := rawThumb()
		if thumb == "" && m.Attachment != nil {
			thumb = m.Attachment.Href
		}
		if thumb == "" && obj != nil {
			thumb = payloadText(obj, "href", "normalUrl", "oriUrl", "url")
		}
		return "[Hình ảnh]", boundThumb(thumb)
	}
	if m.MsgType == model.MsgTypeFile {
		name := ""
		if m.Attachment != nil {
			name = m.Attachment.Title
		}
		if name == "" && obj != nil {
			name = payloadText(obj, "title", "fileName", "filename", "file_name")
		}
		if name != "" {
			return "[Tệp] " + name, ""
		}
		return "[Tệp]", ""
	}
	if m.MsgType == model.MsgTypeContact {
		act := ""
		if m.Attachment != nil {
			act = m.Attachment.Action
		}
		if act == "" && obj != nil {
			act = payloadText(obj, "action")
		}
		switch act {
		case "recommened.link":
			if title := payloadText(obj, "title"); title != "" && !isWirePlaceholderTitle(title) {
				return title, boundThumb(rawThumb())
			}
			if m.Attachment != nil && m.Attachment.Title != "" && !isWirePlaceholderTitle(m.Attachment.Title) {
				return m.Attachment.Title, boundThumb(rawThumb())
			}
			return "[Liên kết]", boundThumb(rawThumb())
		case "recommend.gif":
			return "[GIF]", boundThumb(rawThumb())
		case "recommened.misscall", "recommened.calltime", "recommened.calling", "recommened.receivecall":
			return FormatCallPreview(obj, act, isSelf), ""
		}
		if m.Attachment != nil && m.Attachment.Title != "" && !isWirePlaceholderTitle(m.Attachment.Title) {
			return "[Danh thiếp] " + m.Attachment.Title, ""
		}
		if title := payloadText(obj, "title", "displayName", "name"); title != "" && !isWirePlaceholderTitle(title) {
			return "[Danh thiếp] " + title, ""
		}
		if strings.HasPrefix(m.Content, "[Danh thiếp]") {
			return m.Content, ""
		}
		return "[Danh thiếp]", ""
	}
	if m.MsgType == model.MsgTypeSticker {
		url := rawThumb()
		if url == "" && len(m.RawContent) < 16384 {
			var item model.StickerItem
			if json.Unmarshal(m.RawContent, &item) == nil {
				url = item.StickerURL
				if url == "" {
					url = item.StickerWebp
				}
			}
		}
		if url == "" && obj != nil {
			url = payloadText(obj, "stickerUrl", "stickerWebpUrl", "href", "url")
		}
		return "[Sticker]", boundThumb(url)
	}
	if m.MsgType == model.MsgTypeVoice {
		return "[Tin nhắn thoại]", ""
	}
	if m.MsgType == model.MsgTypeVideo || m.MsgType == model.MsgTypeGIF {
		label := "[Video]"
		if m.MsgType == model.MsgTypeGIF {
			label = "[GIF]"
		}
		return label, boundThumb(rawThumb())
	}
	if m.MsgType == model.MsgTypeLocation {
		if title := payloadText(obj, "title", "address"); title != "" {
			return "[Vị trí] " + title, boundThumb(rawThumb())
		}
		return "[Vị trí]", boundThumb(rawThumb())
	}
	if m.MsgType == MsgTypePoll {
		p := payloadObject(obj["params"])
		if q := payloadText(obj, "question", "title"); q != "" {
			return "[Bình chọn] " + q, ""
		}
		if q := payloadText(p, "question", "title"); q != "" {
			return "[Bình chọn] " + q, ""
		}
		return "[Bình chọn]", ""
	}
	if m.MsgType == MsgTypeReminder || m.MsgType == MsgTypeReminderDone {
		if title := payloadText(obj, "title", "content"); title != "" {
			return "[Nhắc hẹn] " + title, ""
		}
		return "[Nhắc hẹn]", ""
	}
	if m.MsgType == MsgTypeNotePin || m.MsgType == MsgTypePinEvent || m.MsgType == MsgTypeTopicEvent {
		if title := payloadText(obj, "title", "body", "content"); title != "" {
			return title, ""
		}
		return "[Ghi chú]", ""
	}
	if m.MsgType == MsgTypeProduct || m.MsgType == MsgTypeCatalogProd {
		if title := payloadText(obj, "product_name", "title", "name"); title != "" {
			return "[Sản phẩm] " + title, boundThumb(rawThumb())
		}
		return "[Sản phẩm]", boundThumb(rawThumb())
	}
	if m.MsgType == MsgTypeTransfer || m.MsgType == MsgTypeTransferCard {
		return "[Chuyển khoản]", ""
	}
	if m.MsgType == MsgTypeForward || m.MsgType == MsgTypeShareForward || m.MsgType == MsgTypeMultiForward {
		if title := payloadText(obj, "title", "bundleTitle"); title != "" {
			return "[Chuyển tiếp] " + title, ""
		}
		return "[Chuyển tiếp]", ""
	}
	if m.MsgType == MsgTypeCall {
		return FormatCallPreview(obj, payloadText(obj, "action"), isSelf), ""
	}
	if m.MsgType == MsgTypeDelete || m.MsgType == MsgTypeDeleteAll {
		return "Tin nhắn đã bị xóa", ""
	}
	if m.Content != "" && !isWirePlaceholderTitle(m.Content) {
		clean := SanitizePreviewText(m.Content, string(m.MsgType), m.RawContent, isSelf)
		if clean != "" {
			return clean, boundThumb(rawThumb())
		}
	}
	if title := payloadText(obj, "title", "description"); title != "" && !isWirePlaceholderTitle(title) {
		return title, boundThumb(rawThumb())
	}
	return "[" + string(m.MsgType) + "]", boundThumb(rawThumb())
}

// FromModel converts a core wire model.Message into a lossless inbox.Message,
// preserving exact >2^53 string IDs, typed Extra/Card payloads, quote metadata,
// TTL expiration, and delivery status.
func FromModel(m model.Message, threadID model.ID, isSelf bool) Message {
	at := m.TimestampMS
	if at == 0 && !m.Timestamp.IsZero() {
		at = m.Timestamp.UnixMilli()
	}
	body, thumb := ContentFor(m, isSelf)
	item := Message{
		ID:         m.MsgID.String(),
		ClientID:   m.CliMsgID,
		GlobalID:   extractDistinctGlobalID(m),
		ThreadID:   threadID.String(),
		UID:        m.UIDFrom.String(),
		Sender:     short(m.SenderName),
		At:         at,
		Self:       isSelf,
		Plain:      IsPlainText(m),
		Text:       body,
		Thumb:      thumb,
		Extra:      Metadata(m),
		Transient:  m.IsE2EE || m.TTL != 0,
		Expires:    Expiry(at, m.TTL),
		Status:     StatusFromWire(m.Status, isSelf),
		SkipUnread: m.SkipUnread,
	}
	if m.Quote != nil {
		qText := m.Quote.Msg
		if qText == "" {
			qText = quoteFallbackPreview(*m.Quote)
		}
		item.Quote = short(qText)
	}
	return item
}

func extractDistinctGlobalID(m model.Message) string {
	if !m.GlobalMsgID.IsEmpty() {
		gid := m.GlobalMsgID.String()
		if gid != "" && gid != m.MsgID.String() && len(gid) <= 128 {
			return gid
		}
	}
	if len(m.Raw) == 0 {
		return ""
	}
	obj := payloadObject(m.Raw)
	if obj == nil {
		return ""
	}
	gid := payloadText(obj, "globalMsgId", "global_msg_id", "realMsgId")
	if gid == "" || gid == m.MsgID.String() || len(gid) > 128 {
		return ""
	}
	return gid
}

func quoteFallbackPreview(q model.QuoteData) string {
	qp := buildQuotePreview(q)
	if qp == nil {
		return ""
	}
	switch qp.MsgType {
	case model.MsgTypePhoto:
		return "[Hình ảnh]"
	case model.MsgTypeVideo:
		return "[Video]"
	case model.MsgTypeVoice:
		return "[Tin nhắn thoại]"
	case model.MsgTypeSticker:
		return "[Sticker]"
	case model.MsgTypeGIF:
		return "[GIF]"
	case model.MsgTypeFile:
		if qp.FileName != "" {
			return "[Tệp] " + qp.FileName
		}
		return "[Tệp]"
	case model.MsgTypeContact:
		if qp.Title != "" {
			return "[Danh thiếp] " + qp.Title
		}
		return "[Danh thiếp]"
	case model.MsgTypeLocation:
		return "[Vị trí]"
	case model.MsgTypeLink:
		if qp.Title != "" {
			return qp.Title
		}
		return "[Liên kết]"
	default:
		return qp.Title
	}
}

// insertOrdered inserts an older or equal-timestamp message into slot's RAM
// journal chain in newest-first timestamp order without disturbing newer heads.
// It returns both the updated chain tail (newTail) and the exact journal offset
// of the inserted message (itemOff) so callers like Store.Echo never confuse
// the newest head offset with the newly inserted entry.
func (j *journal) insertOrdered(slot int, tail int64, m Message, keepExistingNewerOnTie, trackOffsets bool) (newTail, itemOff int64, moved map[int64]int64, inserted, duplicate bool, err error) {
	const maxRechain = MaxPage * 2
	var records [maxRechain][]byte
	count, size := 0, 0
	anchor := int64(-1)
	for cur := tail; cur >= 0; {
		rec, stepErr := j.nextRecord(slot, cur)
		if stepErr != nil {
			return tail, -1, nil, false, false, stepErr
		}
		if rec.h == nil {
			break
		}
		if m.ID != "" && string(rec.h[rec.payload:rec.payload+int(rec.h[33])]) == m.ID {
			return tail, -1, nil, false, true, nil
		}
		at := int64(binary.LittleEndian.Uint64(rec.h[16:]))
		if at < m.At || (!keepExistingNewerOnTie && at == m.At) {
			anchor = rec.off
			break
		}
		if count == maxRechain {
			// Older than the recent RAM window. The sink still gets the item.
			return tail, -1, nil, false, false, nil
		}
		records[count] = rec.h
		size += len(rec.h)
		count++
		cur = rec.prev
	}
	// Re-link encoded records without converting every string to a Message
	// and back. Copy before appending because the ring can wrap mid-move.
	var saved []byte
	if size > 0 {
		if size > 64<<10 {
			saved = make([]byte, 0, size)
		} else {
			if cap(j.scratch) < size {
				j.scratch = make([]byte, 0, min(64<<10, max(4096, 2*size)))
			}
			saved = j.scratch[:0]
		}
		for _, h := range records[:count] {
			saved = append(saved, h...)
		}
		defer clear(saved)
	}
	off, appErr := j.append(slot, anchor, m)
	if appErr != nil {
		return tail, -1, nil, false, false, appErr
	}
	itemOff = off
	curTail := off
	if count > 0 && trackOffsets {
		moved = make(map[int64]int64, count)
	}
	for k := count - 1; k >= 0; k-- {
		n := len(records[k])
		size -= n
		record := saved[size : size+n]
		prevOff := int64(binary.LittleEndian.Uint64(record))
		j.supersede(slot, prevOff)
		nextOff, h := j.reserve(int64(n))
		copy(h, record)
		binary.LittleEndian.PutUint64(h, uint64(nextOff))
		binary.LittleEndian.PutUint64(h[8:], uint64(curTail))
		if trackOffsets {
			moved[prevOff] = nextOff
		}
		curTail = nextOff
	}
	return curTail, itemOff, moved, true, false, nil
}

func (s *Store) Add(v event.GroupMessage)      { s.add(v, true, false) }
func (s *Store) Backfill(v event.GroupMessage) { s.add(v, false, false) }
func (s *Store) add(v event.GroupMessage, notify, echo bool) {
	s.ingest(v, ingestOptions{notify: notify, echo: echo})
}

// Replay counts only new arrivals relative to a known cursor. Ordinary
// history pages and first-time previews without a read boundary stay silent.
func (s *Store) Replay(v event.GroupMessage, cursor string) bool {
	return s.ingest(v, ingestOptions{replay: true, cursor: cursor})
}

// PageReplay coalesces UI changes for one worker. Each message still
// releases the snapshot lock before disk I/O. Live messages keep their own
// immediate wakeups. Call Publish after processing the last item.
type PageReplay struct {
	store    *Store
	interval time.Duration
	next     time.Time
	pending  bool
}

func (s *Store) NewPageReplay(interval time.Duration) *PageReplay {
	return &PageReplay{store: s, interval: interval}
}

// Preview accepts the newest row for one conversation. Unlike a checked
// history page, a preload response can repeat an already persisted head.
// Reconcile it with the saved high-water mark even when coalescing redraws.
func (b *PageReplay) Preview(v event.GroupMessage, cursor string, reconcile bool) bool {
	if !b.store.ingest(v, ingestOptions{replay: reconcile, cursor: cursor, batch: true}) {
		return false
	}
	b.changed()
	return true
}

func (b *PageReplay) ReplayPage(page []event.GroupMessage, cursor string) int {
	added := 0
	for _, v := range page {
		if b.store.ingest(v, ingestOptions{replay: true, cursor: cursor, checkedPage: true, batch: true}) {
			added++
		}
	}
	if added > 0 {
		b.changed()
	}
	return added
}

func (b *PageReplay) changed() {
	b.pending = true
	if now := time.Now(); !now.Before(b.next) {
		b.Publish()
		b.next = now.Add(b.interval)
	}
}

func (b *PageReplay) Publish() {
	if b.pending {
		b.pending = false
		b.store.change()
	}
}

type ingestOptions struct {
	notify, echo, replay, checkedPage, batch bool
	cursor                                   string
}

func (s *Store) ingest(v event.GroupMessage, opt ingestOptions) (accepted bool) {
	// A deletion/undo envelope has IDs of its own. It cannot supply a
	// preview, an unread, an outbox confirmation or a replay boundary.
	if v.MsgType.IsHistoryControl() {
		return false
	}
	notify, echo, replay, cursor := opt.notify, opt.echo, opt.replay, opt.cursor
	// Backpressure applies to ingestion only. UI snapshots never wait for disk.
	s.writer.Lock()
	defer s.writer.Unlock()
	var persist model.ID
	var item Message
	var badge UnreadCheckpoint
	defer func() {
		if persist != "" {
			if sink, ok := s.sink.(UnreadSink); ok && badge.ID != "" {
				sink.PutWithUnread(persist, item, badge)
			} else {
				s.sink.Put(persist, item)
			}
		}
	}()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stats.Processed++
	if s.stats.Err != nil || s.history == nil {
		s.stats.Rejected++
		return
	}
	i := s.register(model.ID(v.GroupID.StripGroupPrefix()))
	if i < 0 || len(v.MsgID) > 128 {
		s.stats.Rejected++
		return
	}
	key := identity{i, v.MsgID}
	prior, replacing := s.echoes[key]
	if key.id != "" {
		if _, ok := s.seen[key]; ok && (!replacing || echo) {
			s.stats.Duplicates++
			return
		}
	}
	g := &s.groups[i]
	at := v.TimestampMS
	if at == 0 && !v.Timestamp.IsZero() {
		at = v.Timestamp.UnixMilli()
	}
	// With no server timestamp, compare known original IDs before assigning
	// the local arrival time. An undated replay is not necessarily new.
	comparable := at != 0 || g.deleted.ID != "" && v.MsgID != ""
	if comparable && g.deleted.Covers(at, v.MsgID.String()) || s.deletedForMe(i, v.MsgID) ||
		s.documentSource != nil && s.documentSource.DocumentHidden(g.ID, v.MsgID.String(), v.CliMsgID, v.UIDFrom.String(), v.IsSelf) {
		s.stats.Duplicates++
		return
	}
	if at == 0 {
		at = time.Now().UnixMilli()
	}
	isSendToMe := s.isSendToMeLocked(g.ID)
	if strings.HasPrefix(g.ID.String(), "u") {
		g.Direct = true
		if !v.IsSelf && v.SenderName != "" && !isSendToMe {
			g.Name = short(v.SenderName)
		}
		if isSendToMe {
			g.IsOA = false
			g.OAVerified = false
		} else if v.MsgType == MsgTypeOA {
			g.IsOA = true
			g.cardName, g.cardPhone, g.cardCover = "", "", ""
		}
	}
	item = FromModel(v.Message, g.ID, v.IsSelf)
	if isSendToMe && strings.TrimSpace(item.Text) == "[Tin nhắn Official Account]" {
		if item.Thumb != "" {
			item.Text = "[Hình ảnh]"
		} else {
			item.Text = extractArrayPreviewFallback(payloadArray(v.RawContent), v.MsgType)
		}
	}
	item.At = at
	item.Transient = echo || v.IsE2EE || v.TTL != 0
	item.Expires = Expiry(v.TimestampMS, v.TTL)
	if echo && item.Status == StatusNone {
		if item.ID != "" {
			item.Status = StatusSent
		} else {
			item.Status = StatusPending
		}
	}
	body := item.Text
	if s.recalledMessage(i, item) {
		s.rememberRecalled(i, v.MsgID)
		item.Recall()
		body = item.Text
	}
	if item.Expires != 0 && item.Expire(time.Now().UnixMilli()) {
		body = item.Text
	}
	// Slot i already owns g.ID, so omit ThreadID from the RAM ring record
	// and restore it on Page() and Sink.Put() to keep the 2 MiB ring compact.
	ringItem := item
	ringItem.ThreadID = ""
	olderInsert := !replacing && g.tail >= 0 && g.At != 0 && (at < g.At || (!notify && at == g.At))
	var off int64
	itemOff := int64(-1)
	var e error
	if olderInsert {
		var moved map[int64]int64
		var inserted, dup bool
		off, itemOff, moved, inserted, dup, e = s.history.insertOrdered(i, g.tail, ringItem, !notify, len(s.echoes) > 0)
		if dup {
			s.stats.Duplicates++
			return
		}
		if e != nil {
			s.stats.Rejected++
			if !errors.Is(e, ErrTooLarge) {
				s.stats.Err = e
			}
			s.change()
			return
		}
		if inserted {
			g.tail = off
			if len(moved) > 0 && len(s.echoes) > 0 {
				for ek, eo := range s.echoes {
					if ek.slot == i {
						if nextOff, ok := moved[eo]; ok {
							s.echoes[ek] = nextOff
						}
					}
				}
			}
		}
	} else {
		off, e = s.history.append(i, g.tail, ringItem)
		if e != nil {
			s.stats.Rejected++
			if !errors.Is(e, ErrTooLarge) {
				s.stats.Err = e
			}
			s.change()
			return
		}
		g.tail = off
		itemOff = off
	}
	if replacing {
		s.history.supersede(i, prior)
		delete(s.echoes, key)
	} else if key.id != "" {
		if old := s.recent[s.pos]; old.id != "" {
			delete(s.seen, old)
			if len(s.echoes) > 0 {
				delete(s.echoes, old)
			}
		}
		if echo && itemOff >= 0 {
			if s.echoes == nil {
				s.echoes = map[identity]int64{}
			}
			s.echoes[key] = itemOff
		}
		s.recent[s.pos] = key
		s.seen[key] = struct{}{}
		s.pos = (s.pos + 1) % RecentIDs
	}
	if s.sink != nil && item.ID != "" && !item.Transient {
		persist = g.ID
	}
	g.Removed = false
	g.rememberDurable(item)
	g.Received++
	alreadyCleared := false
	if replay && !item.Expired && !v.IsE2EE && !isSendToMe && v.UIDFrom != "" && v.UIDFrom != "0" {
		// A resumed page has an explicit lower boundary and has already
		// been checked against disk. The startup head may lie above a gap.
		if prev := s.replayAfter[g.ID]; prev != "" && (cursor == "" || !opt.checkedPage && compareMsgID(prev, cursor) > 0) {
			cursor = prev
		}
		// Cloud paging uses globalMsgId. PC clearUnreads.lastMsgId (and
		// sendSeen.gmi) refer to the original msgId, in a different space.
		if cursor != "" {
			notify = compareMsgID(item.GlobalMsgID(), cursor) > 0
		} else if read := s.clearedMsgID[g.ID]; read != "" {
			notify = compareMsgID(item.ID, read) > 0
		}
	}
	if item.ID != "" && len(s.clearedMsgID) > 0 {
		if cut := s.clearedMsgID[g.ID]; cut != "" && compareMsgID(item.ID, cut) <= 0 {
			alreadyCleared = true
		}
	}
	notify = notify && !item.SkipUnread
	if notify && !replacing && !item.Recalled && !g.Left && !v.IsSelf && !alreadyCleared {
		g.Incoming++
	}
	if notify && !replacing && !item.Recalled && !g.Left && !v.IsSelf && !alreadyCleared && i != s.active {
		if g.markOnly {
			g.markOnly = false
			g.MarkOnly = false
		} else {
			g.Unread++
			s.stats.Unread++
		}
		if item.Transient || item.Expired {
			g.temporaryUnread++
		} else if item.ID != "" && !isSendToMe {
			info := ReceiptFromModel(g.ID, v.Message)
			info.Timestamp = at
			g.rememberUnread(UnreadReceipt{ReceiptInfo: info, Cursor: item.GlobalID})
		}
		if messageMentionsSelf(v.Mentions, s.selfID) {
			g.HasMention = true
		}
	}
	updateHead := g.At == 0 || at > g.At || (notify && at == g.At) || (replacing && g.LastID == item.ID)
	if updateHead {
		if replacing && at < g.At {
			at = g.At
		}
		g.previewEnd = item.Expires
		if g.previewEnd > 0 {
			s.recordExpiry(g.previewEnd)
		}
		if s.first >= 0 && s.groups[s.first].At > at {
			s.outOfOrder = true
		}
		g.At = at
		g.LastID = v.MsgID.String()
		g.Preview = short(body)
		applyLastMessageMeta(g, v.Message, item)
		s.promote(i)
	} else if notify && !replacing && !item.Recalled && !g.Left && !v.IsSelf && !alreadyCleared && i != s.active {
		if u := int(item.Details().Urgency); u > g.LastUrgency {
			g.LastUrgency = u
		}
	}
	if persist != "" && (notify || replay || updateHead) {
		badge = s.checkpoint(g)
	}
	s.stats.Accepted++
	if !opt.batch {
		s.change()
	}
	return true
}
func (s *Store) Select(i int) { s.SelectAndRead(i) }

// SelectAndRead captures the unread messages under the same lock as clearing
// the badge. The UI snapshot may predate a server clear or a new arrival.
func (s *Store) SelectAndRead(i int) Row {
	if i < 0 {
		// Shifting focus does not write any history. Do not wait for a
		// backed-up archive queue on every tab or conversation change.
		s.mu.Lock()
		s.active = -1
		s.mu.Unlock()
		return Row{}
	}
	var badge UnreadCheckpoint
	s.lockUnread()
	defer s.unlockUnread(&badge)
	if i >= len(s.groups) {
		s.active = -1
		return Row{}
	}
	s.active = i
	g := &s.groups[i]
	before := s.readLocked(g)
	if before.Unread > 0 && !before.MarkOnly {
		badge = s.checkpoint(g)
	}
	return before
}

// ReadDisplayed consumes only the row the renderer actually showed. A message
// arriving between layout and presentation must wait for the next frame.
// Live windows never reserve an active slot: focus, lock state and viewport
// can change independently of the selected conversation.
func (s *Store) ReadDisplayed(i int, shown Row) Row {
	var badge UnreadCheckpoint
	s.lockUnread()
	defer s.unlockUnread(&badge)
	if i < 0 || i >= len(s.groups) {
		return Row{}
	}
	g := &s.groups[i]
	if g.ID != shown.ID || g.LastID != shown.LastID || g.Received != shown.Received ||
		g.RecallVersion != shown.RecallVersion || g.Unread == 0 || g.Unread != shown.Unread ||
		g.markOnly || shown.MarkOnly || g.Left || g.Blocked {
		return Row{}
	}
	before := s.readLocked(g)
	badge = s.checkpoint(g)
	return before
}

func (s *Store) readLocked(g *group) Row {
	before := g.Row
	if !g.markOnly && g.LastID != "" {
		s.rememberPreviewRead(g)
	}
	s.stats.Unread -= g.Unread
	g.Unread = 0
	g.temporaryUnread = 0
	g.UnreadReceipts = nil
	g.markOnly = false
	g.MarkOnly = false
	g.HasMention = false
	g.LastUrgency = 0
	s.applyMark(g, s.marks[g.ID])
	s.change()
	return before
}

func compareMsgID(a, b string) int {
	a = strings.TrimSpace(a)
	b = strings.TrimSpace(b)
	if a == b {
		return 0
	}
	if a == "" {
		return -1
	}
	if b == "" {
		return 1
	}
	if strings.Trim(a, "0123456789") == "" && strings.Trim(b, "0123456789") == "" {
		a, b = strings.TrimLeft(a, "0"), strings.TrimLeft(b, "0")
		if len(a) != len(b) {
			return len(a) - len(b)
		}
	}
	return strings.Compare(a, b)
}

// ClearUnreadUpTo records a server clear-unread watermark (e.g. from
// Conv.GetLastMsgs clearUnreads) so messages at or before lastMsgID are
// cleared and subsequent offline replays do not inflate unread badges.
func (s *Store) ClearUnreadUpTo(id model.ID, lastMsgID string) {
	s.clearUnreadUpTo(id, lastMsgID, false)
}

func (s *Store) clearUnreadUpTo(id model.ID, lastMsgID string, remote bool) {
	id = model.ID(id.StripGroupPrefix())
	lastMsgID = strings.TrimSpace(lastMsgID)
	if id == "" || id == "0" {
		return
	}
	var badge UnreadCheckpoint
	s.lockUnread()
	defer s.unlockUnread(&badge)
	previous := s.clearedMsgID[id]
	s.rememberClear(id, lastMsgID)
	if remote {
		delete(s.marks, id)
	}
	if i, ok := s.lookup[id]; ok {
		g := &s.groups[i]
		if g.markOnly && !remote {
			return
		}
		if lastMsgID != "" && g.LastID != "" && compareMsgID(g.LastID, lastMsgID) > 0 {
			prior := g.Unread
			s.removeUnreadBefore(g, lastMsgID)
			if prior != g.Unread || previous != s.clearedMsgID[id] {
				badge = s.checkpoint(g)
			}
			return
		}
		if lastMsgID == "" || g.LastID == "" || compareMsgID(g.LastID, lastMsgID) <= 0 {
			if g.Unread > 0 || g.markOnly {
				s.stats.Unread -= g.Unread
				g.Unread = 0
				g.temporaryUnread = 0
				g.UnreadReceipts = nil
				g.markOnly = false
				g.MarkOnly = false
				g.HasMention = false
				g.LastUrgency = 0
				badge = s.checkpoint(g)
				s.change()
			} else if previous != s.clearedMsgID[id] {
				// Imported history can have no badge yet. Persist a newer read
				// watermark so a stale reply cannot revive it after restart.
				badge = s.checkpoint(g)
			}
		}
	}
}
func (s *Store) Stats() Stats {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.stats
	v.Groups = len(s.groups)
	if s.history != nil {
		v.Bytes = uint64(s.history.end)
	}
	return v
}

// Snapshot reuses both caller-owned buffers. Indices never change even when
// a group is promoted. The UI can keep a stable selection while rows move.
func (s *Store) Snapshot(rows []Row, order []int) ([]Row, []int, uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cap(rows) < len(s.groups) {
		rows = make([]Row, len(s.groups), max(len(s.groups), cap(rows)*2))
	}
	rows = rows[:len(s.groups)]
	order = order[:0]
	if s.outOfOrder {
		for i := s.first; i >= 0; i = s.groups[i].next {
			order = append(order, i)
		}
		slices.SortStableFunc(order, func(i, j int) int {
			if s.groups[i].At > s.groups[j].At {
				return -1
			}
			if s.groups[i].At < s.groups[j].At {
				return 1
			}
			return 0
		})
		for j, i := range order {
			g := &s.groups[i]
			g.prev, g.next = -1, -1
			if j > 0 {
				g.prev = order[j-1]
			} else {
				s.first = i
			}
			if j+1 < len(order) {
				g.next = order[j+1]
			} else {
				s.last = i
			}
		}
		order = order[:0]
		s.outOfOrder = false
	}
	// Messages can promote a conversation in the activity list, but its
	// place in the pinned section is determined by pin priority alone.
	order = append(order, s.pinned...)
	for i := s.first; i >= 0; i = s.groups[i].next {
		row := s.groups[i].Row
		if s.isSendToMeLocked(row.ID) {
			row.IsOA = false
			row.OAVerified = false
			if strings.TrimSpace(row.Preview) == "[Tin nhắn Official Account]" {
				row.Preview = "[Tin nhắn]"
			}
		}
		rows[i] = row
		if !rows[i].Pinned {
			order = append(order, i)
		}
	}
	return rows, order, s.revision.Load()
}
func (s *Store) Flush() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.history == nil {
		return os.ErrClosed
	}
	return s.stats.Err
}

// Page returns newest first. Cursor -1 begins at the latest record. A stale
// cursor stops at the retention boundary instead of returning another group.
func (s *Store) Page(i int, cursor int64, limit int) ([]Message, int64, error) {
	page, next, _, err := s.PageWithRetention(i, cursor, limit)
	return page, next, err
}

// PageWithRetention distinguishes the beginning of a chat from a journal
// link overwritten by a busy thread. A client with an archive can then page
// across that boundary instead of joining two disconnected snapshots.
func (s *Store) PageWithRetention(i int, cursor int64, limit int) ([]Message, int64, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.history == nil {
		return nil, -1, false, os.ErrClosed
	}
	if i < 0 || i >= len(s.groups) || limit < 1 {
		return nil, -1, false, nil
	}
	if cursor < 0 {
		cursor = s.groups[i].tail
	}
	page, next, evicted, err := s.history.pageBoundary(i, cursor, min(limit, MaxPage))
	if b := s.groups[i].deleted; b.At > 0 {
		old := len(page)
		page = slices.DeleteFunc(page, func(m Message) bool { return b.Covers(m.At, m.ID) })
		if len(page) != old {
			next = -1
			evicted = false
		}
	}
	s.decorate(i, page)
	if len(s.deletedMessages) > 0 || s.groups[i].deletedAtOpen != nil || s.documentSource != nil && s.isSendToMeLocked(s.groups[i].ID) {
		page = slices.DeleteFunc(page, func(m Message) bool { return m.DeletedForMe })
	}
	return page, next, evicted, err
}
func (m *Message) Recall() {
	m.Recalled = true
	m.Expired = false
	m.Text = "Tin nhắn đã thu hồi"
	m.Quote, m.Reaction, m.Thumb, m.Extra = "", "", "", ""
	m.ReactionCount = 0
	m.Plain = false
	m.Image = 0
	m.Pinned = false
	m.TopicID = ""
	m.Status = StatusNone
}
func (s *Store) decorate(i int, page []Message) {
	expirePage(page)
	var threadID string
	var wm threadStatusWatermark
	hasWM := false
	if i >= 0 && i < len(s.groups) {
		threadID = s.groups[i].ID.String()
		if len(s.threadWatermarks) > 0 {
			wm, hasWM = s.threadWatermarks[s.groups[i].ID]
		}
	}
	for n, m := range page {
		if threadID != "" && page[n].ThreadID == "" {
			page[n].ThreadID = threadID
		}
		if s.messageDeleted(i, m) {
			page[n].Recall()
			page[n].DeletedForMe = true
		} else if s.recalledMessage(i, m) {
			page[n].Recall()
		} else {
			if people := s.reactionsForMessageLocked(i, page[n]); len(people) > 0 && !page[n].Recalled {
				applyReactions(&page[n], people)
			}
			if !page[n].Recalled && page[n].Self && !page[n].Expired {
				provisional := m.HasProvisionalID()
				for space, id := range [...]string{serverMessageID: m.ID, cloudMessageID: m.GlobalMsgID(), clientMessageID: m.ClientID} {
					if provisional && byte(space) != clientMessageID {
						continue
					}
					if st, ok := s.statuses[statusIdentity{identity{i, model.ID(id)}, byte(space)}]; ok {
						page[n].Status = MergeStatus(page[n].Status, st)
					}
				}
				if hasWM && !provisional {
					mid := page[n].ID
					numeric := mid != "" && mid != "0" && strings.Trim(mid, "0123456789") == ""
					if wm.seenMaxID != "" && numeric && compareMsgID(mid, wm.seenMaxID) <= 0 {
						page[n].Status = MergeStatus(page[n].Status, StatusSeen)
					} else if wm.seenMaxID == "" && wm.seenMaxTS > 0 && page[n].At > 0 && page[n].At < wm.seenMaxTS {
						page[n].Status = MergeStatus(page[n].Status, StatusSeen)
					} else if wm.deliveredMaxID != "" && numeric && compareMsgID(mid, wm.deliveredMaxID) <= 0 {
						page[n].Status = MergeStatus(page[n].Status, StatusDelivered)
					}
				}
			}
		}
	}
}

// ApplyChanges also covers messages that only exist in a server or disk page.
func (s *Store) ApplyChanges(i int, page []Message) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.decorate(i, page)
}

func messageMentionsSelf(mentions []model.Mention, selfID model.ID) bool {
	if len(mentions) == 0 {
		return false
	}
	cleanSelf := strings.TrimPrefix(strings.TrimSpace(selfID.String()), "u")
	for _, m := range mentions {
		uid := strings.TrimPrefix(strings.TrimSpace(m.UID.String()), "u")
		if uid == "-1" {
			return true
		}
		if cleanSelf != "" && uid == cleanSelf {
			return true
		}
		if cleanSelf == "" && uid != "" {
			return true
		}
	}
	return false
}

func isMissedCallMeta(msgType, action string, rawPayload json.RawMessage, preview string) bool {
	actLower := strings.ToLower(strings.TrimSpace(action))
	if actLower == "recommened.misscall" || strings.Contains(actLower, "misscall") {
		return true
	}
	if msgType == string(MsgTypeCall) {
		if obj := payloadObject(rawPayload); obj != nil {
			if st := strings.ToLower(payloadText(obj, "status", "callStatus", "reason", "type")); strings.Contains(st, "miss") || strings.Contains(st, "no_answer") || strings.Contains(st, "cancel") || strings.Contains(st, "reject") {
				return true
			}
		}
	}
	lower := strings.ToLower(strings.TrimSpace(preview))
	return strings.Contains(lower, "cuộc gọi nhỡ") || strings.Contains(lower, "gọi nhỡ") ||
		strings.Contains(lower, "cuộc gọi video nhỡ") || strings.Contains(lower, "cuộc gọi thoại nhỡ")
}

func inferMsgTypeFromPreview(preview string) (msgType string, action string) {
	p := strings.TrimSpace(preview)
	switch {
	case p == "[Sticker]":
		return string(model.MsgTypeSticker), ""
	case p == "[Hình ảnh]" || strings.HasPrefix(p, "[Hình ảnh] "):
		return string(model.MsgTypePhoto), ""
	case p == "[Video]" || strings.HasPrefix(p, "[Video] "):
		return string(model.MsgTypeVideo), ""
	case p == "[GIF]":
		return string(model.MsgTypeGIF), ""
	case p == "[Tin nhắn thoại]":
		return string(model.MsgTypeVoice), ""
	case p == "[Tệp]" || strings.HasPrefix(p, "[Tệp] "):
		return string(model.MsgTypeFile), ""
	case p == "[Danh thiếp]" || strings.HasPrefix(p, "[Danh thiếp] "):
		return string(model.MsgTypeContact), "recommened.user"
	case p == "[Vị trí]" || strings.HasPrefix(p, "[Vị trí] "):
		return string(model.MsgTypeLocation), ""
	case p == "[Bình chọn]" || strings.HasPrefix(p, "[Bình chọn] "):
		return string(MsgTypePoll), ""
	case p == "[Nhắc hẹn]" || strings.HasPrefix(p, "[Nhắc hẹn] "):
		return string(MsgTypeReminder), ""
	case p == "[Liên kết]" || strings.HasPrefix(p, "[Liên kết] "):
		return string(model.MsgTypeLink), ""
	case p == "[Cuộc gọi]" || p == "Cuộc gọi thoại" || p == "Cuộc gọi video" ||
		p == "Cuộc gọi thoại đi" || p == "Cuộc gọi video đi" ||
		p == "Cuộc gọi thoại đến" || p == "Cuộc gọi video đến" ||
		p == "Cuộc gọi thoại nhỡ" || p == "Cuộc gọi video nhỡ" ||
		strings.Contains(strings.ToLower(p), "cuộc gọi nhỡ"):
		return string(MsgTypeCall), ""
	default:
		return "", ""
	}
}

func applyLastMessageMeta(g *group, m model.Message, item Message) {
	g.LastClientID, g.LastGlobalID = item.ClientID, item.GlobalID
	g.LastSkipUnread = item.SkipUnread
	g.LastSelf = item.Self
	g.LastTransient = item.Transient || item.Expired
	sender := item.Sender
	if sender == "" {
		sender = short(m.SenderName)
	}
	g.LastSender = sender
	if item.UID != "" {
		g.LastSenderID = model.ID(item.UID)
	} else {
		g.LastSenderID = m.UIDFrom
	}
	g.LastRecalled = item.Recalled
	g.LastE2EE = m.IsE2EE
	if m.IsE2EE {
		g.IsE2EE = true
	}
	x := item.Details()
	msgType := string(m.MsgType)
	if msgType == "" && x.Type != "" {
		msgType = string(x.Type)
	}
	action := ""
	if m.Attachment != nil && m.Attachment.Action != "" {
		action = m.Attachment.Action
	}
	if action == "" {
		if obj := payloadObject(m.RawContent); obj != nil {
			action = payloadText(obj, "action")
		}
	}
	if action == "" && len(x.Payload) > 0 {
		if obj := payloadObject(x.Payload); obj != nil {
			action = payloadText(obj, "action")
		}
	}
	if msgType == "" || msgType == string(model.MsgTypeText) {
		if infType, infAct := inferMsgTypeFromPreview(item.Text); infType != "" {
			msgType = infType
			if action == "" {
				action = infAct
			}
		}
	}
	g.LastMsgType = msgType
	g.LastAction = action
	rawPayload := x.Payload
	if len(rawPayload) == 0 {
		rawPayload = m.RawContent
	}
	g.LastMissedCall = !item.Recalled && isMissedCallMeta(msgType, action, rawPayload, item.Text)
	urg := int(x.Urgency)
	if g.Unread > 0 && !g.markOnly {
		if urg > g.LastUrgency {
			g.LastUrgency = urg
		}
	} else {
		g.LastUrgency = urg
	}
}

func applyRestoredMessageMeta(g *group, m Message) {
	g.LastClientID, g.LastGlobalID = m.ClientID, m.GlobalID
	g.LastSkipUnread = m.SkipUnread
	g.LastSelf = m.Self
	g.LastTransient = m.Transient || m.Expired
	g.LastSender = short(m.Sender)
	g.LastSenderID = model.ID(m.UID)
	g.LastRecalled = m.Recalled
	x := m.Details()
	msgType := string(x.Type)
	action := ""
	if len(x.Payload) > 0 {
		if obj := payloadObject(x.Payload); obj != nil {
			action = payloadText(obj, "action")
		}
	}
	if msgType == "" || msgType == string(model.MsgTypeText) {
		if infType, infAct := inferMsgTypeFromPreview(m.Text); infType != "" {
			msgType = infType
			if action == "" {
				action = infAct
			}
		}
	}
	g.LastMsgType = msgType
	g.LastAction = action
	g.LastMissedCall = !m.Recalled && isMissedCallMeta(msgType, action, x.Payload, m.Text)
	g.LastE2EE = m.Transient && m.Expires == 0 && strings.Contains(strings.ToLower(m.Text), "mã hóa")
	if g.LastE2EE {
		g.IsE2EE = true
	}
	urg := int(x.Urgency)
	if g.Unread > 0 && !g.markOnly {
		if urg > g.LastUrgency {
			g.LastUrgency = urg
		}
	} else {
		g.LastUrgency = urg
	}
}
