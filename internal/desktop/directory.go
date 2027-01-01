package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

var connectionDown atomic.Bool
var directoryState atomic.Int32

const (
	loading int32 = iota
	loaded
	unavailable
	partial
)

type contactSyncState int32

const (
	contactSyncUnloaded contactSyncState = iota
	contactSyncLoading
	contactSyncLoaded
	contactSyncError
)

const (
	aliasSettingKey     = "contact-aliases/v1"
	relationSettingKey  = "contact-relations/v1"
	maxAliasRunes       = 80
	maxStrangerCacheLen = 4096
)

// The key in gridInfoMap and the optional groupId in its row both denote
// the local PC group. A conflicting row cannot be attached to either one.
func groupInfoMapID(key string, g model.GroupInfo) model.ID {
	id := normalizeGroupID(model.ID(key))
	if id == "" || (g.GroupID != "" && normalizeGroupID(g.GroupID) != id) {
		return ""
	}
	return id
}

func directory(raw json.RawMessage) (map[string]model.GroupInfo, bool) {
	var response struct {
		Versions map[string]json.RawMessage `json:"gridVerMap"`
		Info     map[string]json.RawMessage `json:"gridInfoMap"`
		List     []json.RawMessage          `json:"groupList"`
		Data     json.RawMessage            `json:"data"`
	}
	if json.Unmarshal(raw, &response) != nil {
		return nil, false
	}
	if response.Versions == nil && response.Info == nil && response.List == nil && len(response.Data) > 0 {
		if json.Unmarshal(response.Data, &response) != nil {
			return nil, false
		}
	}
	out := make(map[string]model.GroupInfo)
	for id := range response.Versions {
		gid := normalizeGroupID(model.ID(id))
		if gid != "" {
			out[gid.String()] = model.GroupInfo{}
		}
	}
	consistent := true
	add := func(key string, value json.RawMessage) {
		var info model.GroupInfo
		// A partial summary can contain unsupported member shapes. Keep
		// its ID for the normal detail request without inventing settings.
		if json.Unmarshal(value, &info) != nil {
			var ids struct{ GroupID, Grid model.ID }
			_ = json.Unmarshal(value, &ids)
			info = model.GroupInfo{GroupID: ids.GroupID}
			if info.GroupID == "" {
				info.GroupID = ids.Grid
			}
		} else {
			info.Raw = value
		}
		gid := normalizeGroupID(info.GroupID)
		if key != "" {
			gid = groupInfoMapID(key, info)
			if gid == "" {
				consistent = false
				return
			}
		}
		if gid == "" {
			return
		}
		info.GroupID = gid
		if info.Avatar == "" {
			info.Avatar = info.FullAvatar
		}
		if prev := out[gid.String()]; len(prev.Raw) != 0 {
			a, b := groupTransferID(prev), groupTransferID(info)
			if a != "" && b != "" && a != b {
				consistent = false
				return
			}
		}
		out[gid.String()] = info
	}
	for k, v := range response.Info {
		add(k, v)
	}
	for _, v := range response.List {
		add("", v)
	}
	delete(out, "")
	if !consistent {
		return nil, false
	}
	return out, response.Versions != nil || response.Info != nil || response.List != nil
}

// extractGroupMemberAvatars extracts up to 4 member avatar URLs from raw group info JSON
// (supporting avts, currentMems, topMember, and members shapes) for 2x2 collage rendering.
func extractGroupMemberAvatars(raw json.RawMessage) []string {
	if len(raw) == 0 {
		return nil
	}
	var obj struct {
		Avts        []string          `json:"avts"`
		CurrentMems []json.RawMessage `json:"currentMems"`
		TopMember   []json.RawMessage `json:"topMember"`
		Members     []json.RawMessage `json:"members"`
	}
	if json.Unmarshal(raw, &obj) != nil {
		return nil
	}
	var out []string
	addURL := func(u string) {
		u = sanitizeAvatarURL(u)
		if u == "" || slices.Contains(out, u) || len(out) >= 4 {
			return
		}
		out = append(out, u)
	}
	for _, u := range obj.Avts {
		addURL(u)
	}
	for _, list := range [][]json.RawMessage{obj.CurrentMems, obj.TopMember, obj.Members} {
		for _, item := range list {
			if len(out) >= 4 {
				return out
			}
			var m struct {
				Avatar   string `json:"avatar"`
				Avt      string `json:"avt"`
				Avatar25 string `json:"avatar_25"`
				FullAvt  string `json:"fullAvt"`
			}
			if json.Unmarshal(item, &m) == nil {
				for _, cand := range []string{m.Avatar, m.Avt, m.Avatar25, m.FullAvt} {
					if cand != "" {
						addURL(cand)
						break
					}
				}
			}
		}
	}
	return out
}

func loadGroups(ctx context.Context, c *zalo.Client, s *inbox.Store) {
	var arch *archive
	var owner *network
	if v, ok := activeNetworks.Load(c); ok {
		owner, _ = v.(*network)
		if owner != nil {
			arch = owner.currentArchive()
		}
	}
	var epoch uint64
	if owner != nil {
		epoch = owner.groupPolicyEpoch()
	}
	if arch != nil {
		_ = contactAliases.restore(arch, s)
		_ = contactRelations.restore(arch)
	}

	req, stop := context.WithTimeout(ctx, 20*time.Second)
	raw, err := c.Group.ListV4(req)
	stop()
	index, ok := directory(raw)
	authoritative := err == nil && ok
	// V4 supplies membership IDs even when it contains no names. Do the
	// individual confirmation reads before optional name/transfer-ID hydration.
	// An incomplete response to getmg-v2 must not suppress those checks.
	// A valid empty list is possible after leaving the last group elsewhere.
	// Only an explicit per-group lookup can actually detach a cached row.
	if authoritative && owner != nil && owner.wg != nil && arch != nil && ctx.Err() == nil {
		owner.wg.Go(func() { owner.verifyRestoredGroups(ctx, arch, s, index) })
	}
	if err != nil || !ok {
		index = make(map[string]model.GroupInfo)
		for page := 1; page <= 100; page++ {
			req, stop = context.WithTimeout(ctx, 20*time.Second)
			raw, err = c.Group.ListV3(req, page)
			stop()
			batch, valid := directory(raw)
			if err != nil || !valid {
				if len(index) == 0 {
					directoryState.Store(unavailable)
					if ctx.Err() == nil {
						_ = contactAliases.sync(ctx, c, s, arch)
					}
					return
				}
				break
			}
			before := len(index)
			for id, info := range batch {
				index[id] = info
			}
			if len(batch) < 100 || len(index) == before {
				break
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(250 * time.Millisecond):
			}
		}
	}
	ids := make([]string, 0, len(index))
	for id := range index {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	transferGroups := make(map[string]model.ID, len(index))
	rememberGroup := func(gid model.ID, info model.GroupInfo) {
		if global := groupTransferID(info); global != "" {
			if prior, exists := transferGroups[global]; exists && prior != gid {
				authoritative = false
				return
			}
			transferGroups[global] = gid
		}
	}
	pending := make([]string, 0, len(ids))
	for _, id := range ids {
		v := index[id]
		gid := model.ID(id)
		rememberGroup(gid, v)
		if owner != nil {
			owner.stageGroupPolicy(gid, v, epoch)
		}
		s.DescribeWithAvatar(gid, v.Name, v.TotalMember, v.Avatar)

		if s.Left(gid) {
			s.ConfirmJoined(gid)
		}
		memberAvts := extractGroupMemberAvatars(v.Raw)
		if v.Type == 2 || len(memberAvts) > 0 {
			s.SetGroupMeta(gid, v.Type == 2, memberAvts)
		}
		if v.Name == "" {
			pending = append(pending, id)
		}
	}
	missing := false
	first := true
	for batch := range slices.Chunk(pending, 40) {
		if !first {
			select {
			case <-ctx.Done():
				return
			case <-time.After(350 * time.Millisecond):
			}
		}
		first = false
		versions := make(map[string]string, len(batch))
		for _, id := range batch {
			versions[id] = "0"
		}
		req, stop = context.WithTimeout(ctx, 20*time.Second)
		info, e := c.Group.GetMultiInfoV2(req, versions)
		stop()
		if (e != nil || len(info) == 0) && ctx.Err() == nil {
			req, stop = context.WithTimeout(ctx, 20*time.Second)
			info, e = c.Group.GetMultiInfo(req, versions)
			stop()
		}
		if e != nil || len(info) == 0 {
			missing = true
			break
		}
		if len(info) < len(batch) {
			missing = true
		}
		for id, g := range info {
			gid := groupInfoMapID(id, g)
			if _, requested := versions[gid.String()]; !requested {
				missing = true
				continue
			}
			rememberGroup(gid, g)
			avt := g.Avatar
			if avt == "" {
				avt = g.FullAvatar
			}
			if owner != nil {
				owner.stageGroupPolicy(gid, g, epoch)
			}
			s.DescribeWithAvatar(gid, g.Name, g.TotalMember, avt)

			memberAvts := extractGroupMemberAvatars(g.Raw)
			if g.Type == 2 || len(memberAvts) > 0 {
				s.SetGroupMeta(gid, g.Type == 2, memberAvts)
			}
		}
	}
	if authoritative && !missing && len(transferGroups) == len(index) && !slices.ContainsFunc(ids, func(id string) bool { return s.Left(model.ID(id)) }) {
		if mgr := existingPhoneTransferForNetwork(owner); mgr != nil {
			if api, ok := mgr.api.(*zaloTransferAPI); ok && api.c == c {
				api.identityCache.rememberGroups(transferGroups)
			}
		}
	}
	if missing {
		directoryState.Store(partial)
	} else {
		directoryState.Store(loaded)
	}
	if ctx.Err() == nil {
		_ = contactAliases.sync(ctx, c, s, arch)
	}
}

// normalizeUserID returns a clean numeric user ID without any "u" prefix.
// Group-prefixed IDs ("g...") and malformed IDs are rejected so user IDs and
// group IDs can never be confused.
func normalizeUserID(id model.ID) model.ID {
	raw := strings.TrimSpace(id.String())
	if raw == "" || strings.HasPrefix(raw, "g") {
		return ""
	}
	raw = strings.TrimPrefix(raw, "u")
	uid := model.ID(raw)
	if !validID(uid) {
		return ""
	}
	return uid
}

// normalizeGroupID returns a clean numeric group ID without any "g" prefix.
// Direct-chat user-prefixed IDs ("u...") are explicitly rejected.
func normalizeGroupID(id model.ID) model.ID {
	raw := strings.TrimSpace(id.String())
	if raw == "" || strings.HasPrefix(raw, "u") {
		return ""
	}
	raw = strings.TrimPrefix(raw, "g")
	gid := model.ID(raw)
	if !validID(gid) {
		return ""
	}
	return gid
}

func isCloudUID(uid model.ID) bool {
	if online == nil || online.c == nil {
		return false
	}
	clean := normalizeUserID(uid)
	cloud := normalizeUserID(online.c.SendToMeID())
	return clean != "" && cloud != "" && clean == cloud
}

func isSelfUID(uid model.ID) bool {
	if online == nil || online.c == nil {
		return false
	}
	clean := normalizeUserID(uid)
	return clean != "" && clean == normalizeUserID(online.c.SelfID())
}

func isSelfOrCloudUID(uid model.ID) bool {
	return isSelfUID(uid) || isCloudUID(uid)
}

// isFriendRow enforces strict Friend vs Stranger separation across all friend
// pickers (group create/invite, business card, best friends, contact list).
// Hydrated group members and strangers with open direct chats have Friend=false
// in live mode and must never leak into friend pickers. Self and Cloud của tôi
// are also strictly excluded.
func isFriendRow(r inbox.Row, isLive bool) bool {
	if !r.Direct || r.Left || hiddenChat(r.ID) {
		return false
	}
	if !isLive {
		return r.ID != ""
	}
	if !r.Friend {
		return false
	}
	uid := normalizeUserID(r.ID)
	if uid == "" || isSelfOrCloudUID(uid) || contactRelations.isBlocked(uid) {
		return false
	}
	return true
}

// friendPickerChoices builds a strictly filtered friend list for pickers
// (group invite, business card, best friends). Strangers, hydrated group
// members, hidden chats, blocked contacts, and self are never included.
func friendPickerChoices(exclude map[model.ID]bool) []personChoice {
	if groups == nil {
		return nil
	}
	out := make([]personChoice, 0, len(groups.rows))
	seen := make(map[model.ID]bool, len(groups.rows))
	for i, r := range groups.rows {
		if !isFriendRow(r, live) {
			continue
		}
		id := r.ID
		if live {
			id = normalizeUserID(r.ID)
		}
		if id == "" || seen[id] || exclude[id] {
			continue
		}
		seen[id] = true
		name := r.Name
		if i < len(people) && people[i].name != "" {
			name = people[i].name
		}
		if live {
			name = contactAliases.resolveName(id, name)
		}
		out = append(out, personChoice{id: id, slot: i, name: name, avatar: r.Avatar})
	}
	slices.SortStableFunc(out, func(a, b personChoice) int {
		if cmp := strings.Compare(strings.ToLower(a.name), strings.ToLower(b.name)); cmp != 0 {
			return cmp
		}
		return strings.Compare(a.id.String(), b.id.String())
	})
	return out
}

// strangerProfileCache stores hydrated non-friend / group-member names and
// avatars without ever promoting a stranger to Row.Friend in inbox.Store.
type strangerProfile struct {
	name   string
	avatar string
}

type strangerProfileStore struct {
	mu      sync.RWMutex
	entries map[model.ID]strangerProfile
}

var strangerDirectory = &strangerProfileStore{entries: make(map[model.ID]strangerProfile)}

func (s *strangerProfileStore) reset() {
	s.mu.Lock()
	clear(s.entries)
	s.mu.Unlock()
}

func (s *strangerProfileStore) record(uid model.ID, displayName, avatar string) {
	uid = normalizeUserID(uid)
	if uid == "" {
		return
	}
	displayName = strings.TrimSpace(displayName)
	avatar = strings.TrimSpace(avatar)
	if avatar != "" && !avatarURL(avatar) {
		avatar = ""
	}
	if displayName == "" && avatar == "" {
		return
	}
	s.mu.Lock()
	if len(s.entries) >= maxStrangerCacheLen {
		if _, exists := s.entries[uid]; !exists {
			for k := range s.entries {
				delete(s.entries, k)
				break
			}
		}
	}
	cur := s.entries[uid]
	if displayName != "" {
		cur.name = displayName
	}
	if avatar != "" {
		cur.avatar = avatar
	}
	s.entries[uid] = cur
	s.mu.Unlock()
	if displayName != "" {
		contactAliases.recordRealName(uid, displayName)
	}
}

func (s *strangerProfileStore) lookup(uid model.ID) (name, avatar string, ok bool) {
	uid = normalizeUserID(uid)
	if uid == "" {
		return "", "", false
	}
	s.mu.RLock()
	v, ok := s.entries[uid]
	s.mu.RUnlock()
	return v.name, v.avatar, ok
}

// openDirectChat opens a 1-1 chat for a peer without auto-sending a friend
// request and without promoting a stranger to a friend.
func openDirectChat(uid model.ID, name, avatar string, verifiedFriend bool) bool {
	if groups == nil || groups.store == nil {
		return false
	}
	uid = normalizeUserID(uid)
	if uid == "" || isSelfUID(uid) {
		return false
	}
	if avatar != "" && !avatarURL(avatar) {
		avatar = ""
	}
	realName := strings.TrimSpace(name)
	if realName != "" {
		contactAliases.recordRealName(uid, realName)
	}
	shown := contactAliases.resolveName(uid, realName)
	if shown == "" {
		shown = "Người dùng Zalo"
	}
	if verifiedFriend {
		groups.store.DescribeFriend(uid, shown, avatar)
	} else {
		strangerDirectory.record(uid, realName, avatar)
		groups.store.DescribeWithAvatar("u"+uid, shown, 0, avatar)
	}
	groups.refresh()
	target := model.ID("u" + uid.String())
	for i, r := range groups.rows {
		if r.ID == target {
			focusConversation(i)
			return true
		}
	}
	notice("Không thể mở hội thoại")
	return false
}

// contactRelationBook caches and persists per-account blocked and close-friend
// UIDs so block/unblock and best-friend states survive restarts.
type persistedRelations struct {
	Blocked        []model.ID `json:"blocked,omitempty"`
	CloseFriends   []model.ID `json:"close_friends,omitempty"`
	BlockedVersion int64      `json:"blocked_version,omitempty"`
}

type contactRelationBook struct {
	mu             sync.RWMutex
	blocked        map[model.ID]bool
	closeFriends   map[model.ID]bool
	blockedVersion int64
	blockedState   contactSyncState
	closeState     contactSyncState
}

func newContactRelationBook() *contactRelationBook {
	return &contactRelationBook{
		blocked:      make(map[model.ID]bool),
		closeFriends: make(map[model.ID]bool),
	}
}

var contactRelations = newContactRelationBook()

func (b *contactRelationBook) reset() {
	b.mu.Lock()
	clear(b.blocked)
	clear(b.closeFriends)
	b.blockedVersion = 0
	b.blockedState = contactSyncUnloaded
	b.closeState = contactSyncUnloaded
	b.mu.Unlock()
}

func (b *contactRelationBook) isBlocked(uid model.ID) bool {
	uid = normalizeUserID(uid)
	if uid == "" {
		return false
	}
	b.mu.RLock()
	v := b.blocked[uid]
	b.mu.RUnlock()
	return v
}

func (b *contactRelationBook) isCloseFriend(uid model.ID) bool {
	uid = normalizeUserID(uid)
	if uid == "" {
		return false
	}
	b.mu.RLock()
	v := b.closeFriends[uid] && !b.blocked[uid]
	b.mu.RUnlock()
	return v
}

func (b *contactRelationBook) setBlocked(uid model.ID, on bool) {
	uid = normalizeUserID(uid)
	if uid == "" {
		return
	}
	b.mu.Lock()
	if on {
		b.blocked[uid] = true
		delete(b.closeFriends, uid)
	} else {
		delete(b.blocked, uid)
	}
	b.mu.Unlock()
}

func (b *contactRelationBook) setCloseFriend(uid model.ID, on bool) {
	uid = normalizeUserID(uid)
	if uid == "" {
		return
	}
	b.mu.Lock()
	if on {
		if !b.blocked[uid] {
			b.closeFriends[uid] = true
		}
	} else {
		delete(b.closeFriends, uid)
	}
	b.mu.Unlock()
}

func (b *contactRelationBook) replaceBlocked(uids []model.ID, version int64) {
	b.mu.Lock()
	clear(b.blocked)
	for _, uid := range uids {
		uid = normalizeUserID(uid)
		if uid != "" {
			b.blocked[uid] = true
			delete(b.closeFriends, uid)
		}
	}
	if version > 0 {
		b.blockedVersion = version
	}
	b.blockedState = contactSyncLoaded
	b.mu.Unlock()
}

func (b *contactRelationBook) replaceCloseFriends(uids []model.ID) {
	b.mu.Lock()
	clear(b.closeFriends)
	for _, uid := range uids {
		uid = normalizeUserID(uid)
		if uid != "" && !b.blocked[uid] {
			b.closeFriends[uid] = true
		}
	}
	b.closeState = contactSyncLoaded
	b.mu.Unlock()
}

func (b *contactRelationBook) closeFriendIDs() []model.ID {
	b.mu.RLock()
	out := make([]model.ID, 0, len(b.closeFriends))
	for uid := range b.closeFriends {
		if !b.blocked[uid] {
			out = append(out, uid)
		}
	}
	b.mu.RUnlock()
	slices.Sort(out)
	return out
}

func (b *contactRelationBook) blockedIDs() []model.ID {
	b.mu.RLock()
	out := make([]model.ID, 0, len(b.blocked))
	for uid := range b.blocked {
		out = append(out, uid)
	}
	b.mu.RUnlock()
	slices.Sort(out)
	return out
}

func (b *contactRelationBook) persist(a *archive) error {
	if a == nil {
		return nil
	}
	b.mu.RLock()
	snap := persistedRelations{
		Blocked:        make([]model.ID, 0, len(b.blocked)),
		CloseFriends:   make([]model.ID, 0, len(b.closeFriends)),
		BlockedVersion: b.blockedVersion,
	}
	for uid := range b.blocked {
		snap.Blocked = append(snap.Blocked, uid)
	}
	for uid := range b.closeFriends {
		if !b.blocked[uid] {
			snap.CloseFriends = append(snap.CloseFriends, uid)
		}
	}
	b.mu.RUnlock()
	slices.Sort(snap.Blocked)
	slices.Sort(snap.CloseFriends)
	return a.writeSetting(relationSettingKey, snap)
}

func (b *contactRelationBook) restore(a *archive) error {
	if a == nil {
		return nil
	}
	var snap persistedRelations
	if err := a.readSetting(relationSettingKey, &snap); err != nil {
		return err
	}
	b.mu.Lock()
	for _, uid := range snap.Blocked {
		uid = normalizeUserID(uid)
		if uid != "" {
			b.blocked[uid] = true
			delete(b.closeFriends, uid)
		}
	}
	for _, uid := range snap.CloseFriends {
		uid = normalizeUserID(uid)
		if uid != "" && !b.blocked[uid] {
			b.closeFriends[uid] = true
		}
	}
	if snap.BlockedVersion > 0 {
		b.blockedVersion = snap.BlockedVersion
	}
	b.mu.Unlock()
	return nil
}

// contactAliasBook manages contact aliases (Tên gợi nhớ / F-065) separately
// from each contact's real profile name so setting an alias updates every view
// and removing an alias cleanly restores the real display name, including
// across restarts.
type aliasEntry struct {
	UID   model.ID
	Alias string
}

type aliasPage struct {
	Items      []aliasEntry
	HasMore    bool
	HasMoreSet bool
	Version    int64
}

type persistedAliases struct {
	Aliases   map[model.ID]string `json:"aliases"`
	RealNames map[model.ID]string `json:"real_names"`
	Version   int64               `json:"version,omitempty"`
}

type contactAliasBook struct {
	mu        sync.RWMutex
	aliases   map[model.ID]string
	realNames map[model.ID]string
	version   int64
	syncState contactSyncState
}

func newContactAliasBook() *contactAliasBook {
	return &contactAliasBook{
		aliases:   make(map[model.ID]string),
		realNames: make(map[model.ID]string),
	}
}

var contactAliases = newContactAliasBook()

func (b *contactAliasBook) reset() {
	b.mu.Lock()
	clear(b.aliases)
	clear(b.realNames)
	b.version = 0
	b.syncState = contactSyncUnloaded
	b.mu.Unlock()
}

func (b *contactAliasBook) state() contactSyncState {
	b.mu.RLock()
	st := b.syncState
	b.mu.RUnlock()
	return st
}

func (b *contactAliasBook) get(uid model.ID) string {
	uid = normalizeUserID(uid)
	if uid == "" {
		return ""
	}
	b.mu.RLock()
	v := b.aliases[uid]
	b.mu.RUnlock()
	return v
}

func (b *contactAliasBook) realName(uid model.ID) string {
	uid = normalizeUserID(uid)
	if uid == "" {
		return ""
	}
	b.mu.RLock()
	v := b.realNames[uid]
	b.mu.RUnlock()
	return v
}

func (b *contactAliasBook) recordRealName(uid model.ID, name string) {
	uid = normalizeUserID(uid)
	name = strings.TrimSpace(name)
	if uid == "" || name == "" {
		return
	}
	b.mu.Lock()
	// Never overwrite the original real name with the currently active alias.
	if alias := b.aliases[uid]; alias != "" && alias == name {
		b.mu.Unlock()
		return
	}
	b.realNames[uid] = name
	b.mu.Unlock()
}

// resolveName follows Zalo PC precedence (pretty.js:197821-197950):
// aliasName > real/fallback name, NEVER applied to self (myUid) or Cloud của tôi (sendToMeId).
func (b *contactAliasBook) resolveName(uid model.ID, fallback string) string {
	uid = normalizeUserID(uid)
	fallback = strings.TrimSpace(fallback)
	if uid == "" {
		return fallback
	}
	if isCloudUID(uid) {
		return "Cloud của tôi"
	}
	if isSelfUID(uid) {
		if fallback != "" {
			return fallback
		}
		b.mu.RLock()
		real := b.realNames[uid]
		b.mu.RUnlock()
		return real
	}
	b.mu.RLock()
	alias := b.aliases[uid]
	real := b.realNames[uid]
	b.mu.RUnlock()
	if alias != "" {
		return alias
	}
	if fallback != "" {
		return fallback
	}
	return real
}

func (b *contactAliasBook) all() []aliasEntry {
	b.mu.RLock()
	out := make([]aliasEntry, 0, len(b.aliases))
	for uid, alias := range b.aliases {
		if alias != "" {
			out = append(out, aliasEntry{UID: uid, Alias: alias})
		}
	}
	b.mu.RUnlock()
	slices.SortStableFunc(out, func(a, c aliasEntry) int {
		if cmp := strings.Compare(strings.ToLower(a.Alias), strings.ToLower(c.Alias)); cmp != 0 {
			return cmp
		}
		return strings.Compare(a.UID.String(), c.UID.String())
	})
	return out
}

func decodeAliasPage(raw json.RawMessage, selfID model.ID) (aliasPage, bool) {
	data := decodeObject(raw)
	if len(data) == 0 {
		return aliasPage{}, false
	}
	self := normalizeUserID(selfID)
	var page aliasPage
	var rows []object
	var env object
	if json.Unmarshal(data, &env) == nil && env != nil {
		page.Version = boardNumber(env, "updateTime", boardNumber(env, "version", 0))
		if v, ok := env["hasMore"]; ok {
			page.HasMore = cloudFlag(v)
			page.HasMoreSet = true
		} else if v, ok := env["has_more"]; ok {
			page.HasMore = cloudFlag(v)
			page.HasMoreSet = true
		}
		foundList := false
		for _, k := range []string{"items", "aliases", "aliasList", "list", "data"} {
			if rawList, ok := env[k]; ok && len(rawList) > 0 {
				var arr []json.RawMessage
				if json.Unmarshal(decodeObject(rawList), &arr) == nil {
					foundList = true
					for _, item := range arr {
						var obj object
						if json.Unmarshal(item, &obj) == nil && len(obj) > 0 {
							rows = append(rows, obj)
						}
					}
					break
				}
			}
		}
		if !foundList {
			// Also accept direct map {"uid": "alias"} or {"uid": {"alias": ...}}.
			var arr []json.RawMessage
			if json.Unmarshal(data, &arr) != nil {
				recognized := false
				for k, v := range env {
					uid := normalizeUserID(model.ID(k))
					if uid == "" || uid == self {
						continue
					}
					var s string
					if json.Unmarshal(v, &s) == nil {
						recognized = true
						if s = strings.TrimSpace(s); s != "" {
							page.Items = append(page.Items, aliasEntry{UID: uid, Alias: s})
						}
						continue
					}
					var obj object
					if json.Unmarshal(v, &obj) == nil && obj != nil {
						recognized = true
						if s = strings.TrimSpace(field(obj, "alias", "aliasName", "name")); s != "" {
							page.Items = append(page.Items, aliasEntry{UID: uid, Alias: s})
						}
					}
				}
				if recognized || env["items"] != nil || env["updateTime"] != nil || env["hasMore"] != nil {
					return page, true
				}
				return aliasPage{}, false
			}
		}
	} else {
		var arr []json.RawMessage
		if json.Unmarshal(data, &arr) != nil {
			return aliasPage{}, false
		}
		for _, item := range arr {
			var obj object
			if json.Unmarshal(item, &obj) == nil && len(obj) > 0 {
				rows = append(rows, obj)
			}
		}
	}
	seen := make(map[model.ID]bool, len(rows))
	for _, r := range rows {
		uid := normalizeUserID(model.ID(field(r, "userId", "friendId", "userid", "uid", "fid", "id")))
		alias := strings.TrimSpace(field(r, "alias", "aliasName", "name"))
		if uid == "" || uid == self || alias == "" || seen[uid] {
			continue
		}
		seen[uid] = true
		page.Items = append(page.Items, aliasEntry{UID: uid, Alias: alias})
	}
	return page, true
}

func aliasErrorMessage(err error) string {
	if err == nil {
		return ""
	}
	var apiErr *zalo.APIError
	if errors.As(err, &apiErr) {
		switch apiErr.ErrorCode {
		case 237:
			return "Danh sách tên gợi nhớ đã đầy"
		case 221:
			return "Bạn thao tác quá nhanh, vui lòng thử lại sau"
		case 239:
			return "Không hỗ trợ đặt tên gợi nhớ cho người lạ"
		case zalo.CodeStrangerLink:
			return "Không thể gửi liên kết cho người lạ"
		}
	}
	if errors.Is(err, zalo.ErrStrangerLinkForbidden) {
		return "Không thể gửi liên kết cho người lạ"
	}
	if errors.Is(err, zalo.ErrRateLimited) {
		return "Bạn thao tác quá nhanh, vui lòng thử lại sau"
	}
	return "Không cập nhật được tên gợi nhớ. Vui lòng thử lại."
}

func (b *contactAliasBook) persist(a *archive) error {
	if a == nil {
		return nil
	}
	b.mu.RLock()
	snap := persistedAliases{
		Aliases:   make(map[model.ID]string, len(b.aliases)),
		RealNames: make(map[model.ID]string, len(b.realNames)),
		Version:   b.version,
	}
	for k, v := range b.aliases {
		if v != "" {
			snap.Aliases[k] = v
		}
	}
	for k, v := range b.realNames {
		if v != "" {
			snap.RealNames[k] = v
		}
	}
	b.mu.RUnlock()
	return a.writeSetting(aliasSettingKey, snap)
}

func (b *contactAliasBook) restore(a *archive, s *inbox.Store) error {
	if a == nil {
		return nil
	}
	var snap persistedAliases
	if err := a.readSetting(aliasSettingKey, &snap); err != nil {
		return err
	}
	b.mu.Lock()
	for uid, real := range snap.RealNames {
		uid = normalizeUserID(uid)
		real = strings.TrimSpace(real)
		if uid != "" && real != "" {
			b.realNames[uid] = real
		}
	}
	for uid, alias := range snap.Aliases {
		uid = normalizeUserID(uid)
		alias = strings.TrimSpace(alias)
		if uid != "" && alias != "" {
			b.aliases[uid] = alias
		}
	}
	if snap.Version > 0 {
		b.version = snap.Version
	}
	b.mu.Unlock()
	if s != nil {
		b.applyToStore(s, nil)
	}
	return nil
}

// applyToStore synchronizes alias and restored-real-name updates into existing
// rows in inbox.Store without ever registering phantom rows for contacts that
// are not yet in the store.
func (b *contactAliasBook) applyToStore(s *inbox.Store, removed []model.ID) {
	if s == nil {
		return
	}
	rows, _, _ := s.Snapshot(nil, nil)
	existing := make(map[model.ID]inbox.Row, len(rows))
	for _, r := range rows {
		if r.Direct {
			if uid := normalizeUserID(r.ID); uid != "" {
				existing[uid] = r
			}
		}
	}
	type renameOp struct {
		uid  model.ID
		name string
	}
	var ops []renameOp

	b.mu.Lock()
	// Capture real names from existing rows before applying aliases.
	for uid, r := range existing {
		cur := strings.TrimSpace(r.Name)
		if cur == "" {
			continue
		}
		if alias := b.aliases[uid]; alias == "" || cur != alias {
			if b.realNames[uid] == "" {
				b.realNames[uid] = cur
			}
		}
	}
	for uid, alias := range b.aliases {
		if alias == "" || isSelfOrCloudUID(uid) {
			continue
		}
		if r, ok := existing[uid]; ok && r.Name != alias {
			ops = append(ops, renameOp{uid: uid, name: alias})
		}
	}
	for _, uid := range removed {
		uid = normalizeUserID(uid)
		if uid == "" || b.aliases[uid] != "" {
			continue
		}
		if r, ok := existing[uid]; ok {
			real := b.realNames[uid]
			if real == "" {
				if cached, _, found := strangerDirectory.lookup(uid); found {
					real = cached
				}
			}
			if real != "" && r.Name != real {
				ops = append(ops, renameOp{uid: uid, name: real})
			}
		}
	}
	b.mu.Unlock()

	for _, op := range ops {
		s.Describe("u"+op.uid, op.name, 0)
	}
}

// sync fetches the complete account alias list using AliasService.ListV2 with
// paginated AliasService.List continuation/fallback. On error, existing cached
// aliases are strictly preserved and never wiped.
func (b *contactAliasBook) sync(ctx context.Context, c *zalo.Client, s *inbox.Store, a *archive) error {
	if c == nil || c.Alias == nil {
		return errors.New("alias service unavailable")
	}
	b.mu.Lock()
	b.syncState = contactSyncLoading
	b.mu.Unlock()

	const pageSize = 100
	selfID := c.SelfID()
	collected := make(map[model.ID]string)
	var version int64

	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	raw, err := c.Alias.ListV2(reqCtx)
	cancel()
	startPage := 1
	needMore := true
	if err == nil {
		if p, ok := decodeAliasPage(raw, selfID); ok {
			version = p.Version
			for _, item := range p.Items {
				collected[item.UID] = item.Alias
			}
			startPage = 2
			if p.HasMoreSet {
				needMore = p.HasMore
			} else {
				needMore = len(p.Items) >= pageSize
			}
		} else {
			err = errors.New("invalid alias list v2 response")
		}
	}

	if err != nil || needMore {
		for page := startPage; page <= 50; page++ {
			if ctx.Err() != nil {
				b.mu.Lock()
				b.syncState = contactSyncError
				b.mu.Unlock()
				return ctx.Err()
			}
			reqCtx, cancel = context.WithTimeout(ctx, 15*time.Second)
			raw, err = c.Alias.List(reqCtx, page, pageSize)
			cancel()
			if err != nil {
				// Official Zalo PC treats error_code 212 on subsequent pages as end of pagination.
				var apiErr *zalo.APIError
				if errors.As(err, &apiErr) && apiErr.ErrorCode == 212 && len(collected) > 0 {
					err = nil
					break
				}
				b.mu.Lock()
				b.syncState = contactSyncError
				b.mu.Unlock()
				return err
			}
			p, ok := decodeAliasPage(raw, selfID)
			if !ok {
				b.mu.Lock()
				b.syncState = contactSyncError
				b.mu.Unlock()
				return errors.New("invalid alias list response")
			}
			if version == 0 && p.Version > 0 {
				version = p.Version
			}
			before := len(collected)
			for _, item := range p.Items {
				collected[item.UID] = item.Alias
			}
			hasNext := len(p.Items) >= pageSize
			if p.HasMoreSet {
				hasNext = p.HasMore
			}
			if !hasNext || len(p.Items) == 0 || (len(collected) == before && !p.HasMore) {
				break
			}
		}
	}

	// Capture current real names before updating the alias map so removed
	// aliases can restore the true display name cleanly.
	if s != nil {
		rows, _, _ := s.Snapshot(nil, nil)
		b.mu.Lock()
		for _, r := range rows {
			if !r.Direct {
				continue
			}
			uid := normalizeUserID(r.ID)
			cur := strings.TrimSpace(r.Name)
			if uid != "" && cur != "" {
				if oldAlias := b.aliases[uid]; oldAlias == "" || cur != oldAlias {
					b.realNames[uid] = cur
				}
			}
		}
		b.mu.Unlock()
	}

	cloudID := normalizeUserID(c.SendToMeID())
	delete(collected, normalizeUserID(selfID))
	if cloudID != "" {
		delete(collected, cloudID)
	}
	var removed []model.ID
	b.mu.Lock()
	for uid := range b.aliases {
		if collected[uid] == "" {
			removed = append(removed, uid)
		}
	}
	clear(b.aliases)
	for uid, alias := range collected {
		b.aliases[uid] = alias
	}
	if version > 0 {
		b.version = version
	}
	b.syncState = contactSyncLoaded
	b.mu.Unlock()

	if s != nil {
		b.applyToStore(s, removed)
	}
	_ = b.persist(a)
	return nil
}

// setContactAlias updates or removes (when alias is blank) a contact's alias
// through AliasService.Update / AliasService.Remove and only mutates local
// store and encrypted persistence after server ACK.
func setContactAlias(ctx context.Context, c *zalo.Client, s *inbox.Store, a *archive, uid model.ID, alias string) error {
	if c == nil || c.Alias == nil {
		return errors.New("alias service unavailable")
	}
	uid = normalizeUserID(uid)
	if uid == "" || uid == normalizeUserID(c.SelfID()) || (c.SendToMeID() != "" && uid == normalizeUserID(c.SendToMeID())) {
		return errors.New("invalid contact id")
	}
	alias = strings.TrimSpace(alias)
	if alias == "" {
		return removeContactAlias(ctx, c, s, a, uid)
	}
	if utf8.RuneCountInString(alias) > maxAliasRunes {
		return errors.New("alias exceeds 80 characters")
	}
	// Preserve the contact's real display name before setting an alias.
	if s != nil && contactAliases.realName(uid) == "" {
		rows, _, _ := s.Snapshot(nil, nil)
		target := model.ID("u" + uid.String())
		for _, r := range rows {
			if r.ID == target && strings.TrimSpace(r.Name) != "" {
				contactAliases.recordRealName(uid, r.Name)
				break
			}
		}
	}
	if err := c.Alias.Update(ctx, uid, alias); err != nil {
		return err
	}
	contactAliases.mu.Lock()
	contactAliases.aliases[uid] = alias
	contactAliases.mu.Unlock()
	if s != nil {
		contactAliases.applyToStore(s, nil)
	}
	_ = contactAliases.persist(a)
	return nil
}

// removeContactAlias removes a contact's alias via AliasService.Remove and
// cleanly restores the contact's real display name everywhere.
func removeContactAlias(ctx context.Context, c *zalo.Client, s *inbox.Store, a *archive, uid model.ID) error {
	if c == nil || c.Alias == nil {
		return errors.New("alias service unavailable")
	}
	uid = normalizeUserID(uid)
	if uid == "" || uid == normalizeUserID(c.SelfID()) || (c.SendToMeID() != "" && uid == normalizeUserID(c.SendToMeID())) {
		return errors.New("invalid contact id")
	}
	if err := c.Alias.Remove(ctx, uid); err != nil {
		return err
	}
	contactAliases.mu.Lock()
	delete(contactAliases.aliases, uid)
	real := contactAliases.realNames[uid]
	contactAliases.mu.Unlock()

	if real == "" {
		if cached, _, ok := strangerDirectory.lookup(uid); ok && cached != "" {
			real = cached
		}
	}
	if real == "" && c.Profile != nil && ctx.Err() == nil {
		reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		raw, err := c.Profile.GetMiniProfiles(reqCtx, []model.ID{uid})
		cancel()
		if err == nil {
			if m := memberProfiles(raw, []model.ID{uid}); len(m) > 0 && m[uid].name != "" {
				real = m[uid].name
				contactAliases.recordRealName(uid, real)
			}
		}
	}
	if s != nil {
		contactAliases.applyToStore(s, []model.ID{uid})
	}
	_ = contactAliases.persist(a)
	return nil
}
