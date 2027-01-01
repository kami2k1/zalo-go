package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// The PC profile, stranger header and chat information panel all consume
// profile/extra (11864). friend/group/related (11439) belongs to Friend Center.
// Keep only the display fields, scoped to the current network and account.
type peerExtra struct {
	photos []sharedPhotoThumb
	card   friendExtras
	groups []mutualGroupItem
}

func (v peerExtra) clone() peerExtra {
	v.groups = slices.Clone(v.groups)
	v.photos = slices.Clone(v.photos)
	return v
}

var errProfileExtra = errors.New("invalid profile extra response")

func decodePeerExtra(raw json.RawMessage, uid model.ID) (peerExtra, error) {
	obj := socialJSONObj(raw)
	if obj == nil || !socialNumericID(uid) {
		return peerExtra{}, errProfileExtra
	}
	for _, k := range []string{"uid", "userId", "profile_id", "profileId"} {
		if _, ok := obj[k]; ok && normalizeUserID(model.ID(socialJSONStr(obj, k))) != uid {
			return peerExtra{}, errProfileExtra
		}
	}
	// An empty profile and a profile with photos only have no mutual groups.
	// Never interpret another user's contact-center map as profile data.
	if len(obj) > 0 && obj["groupIds"] == nil && obj["photos"] == nil && obj["photoMetas"] == nil && obj["userId"] == nil && obj["uid"] == nil {
		return peerExtra{}, errProfileExtra
	}
	v := peerExtra{groups: []mutualGroupItem{}}
	if b := decodeObject(obj["groupIds"]); len(b) > 0 && string(b) != "null" {
		if b[0] != '[' {
			return peerExtra{}, errProfileExtra
		}
		v.groups = parseMutualGroups(b, uid, nil, nil)
		if v.groups == nil {
			return peerExtra{}, errProfileExtra
		}
	}
	var photos []string
	if b := obj["photos"]; len(b) > 0 && json.Unmarshal(b, &photos) == nil {
		v.card = decodeFriendExtras(raw)
		for _, url := range photos {
			if link := sanitizeProfileURL(url); link != "" {
				v.photos = append(v.photos, sharedPhotoThumb{Thumb: link, Full: link})
				if len(v.photos) == 4 {
					break
				}
			}
		}
	}
	return v, nil
}

type peerExtraKey struct{ self, uid model.ID }
type peerExtraEntry struct {
	done    chan struct{}
	value   peerExtra
	err     error
	expires time.Time
}
type peerExtraCache struct {
	mu      sync.Mutex
	entries map[peerExtraKey]*peerExtraEntry
}

func (pc *peerExtraCache) hasEntries() bool {
	pc.mu.Lock()
	defer pc.mu.Unlock()
	return len(pc.entries) > 0
}

// A member-specific notification is not proof that our own account left.
// A confirmed departure, however, removes the group from every cached peer.
func (n *network) removePeerGroup(gid model.ID) {
	n.updatePeerMembership(gid, nil, false)
}

func (n *network) applyPeerMembership(ctrl *event.GroupControl) bool {
	if ctrl == nil || n != online || n.c == nil || n.closed.Load() || len(ctrl.UpdateMembers) == 0 {
		return false
	}
	id := normalizeGroupID(ctrl.GroupID)
	if id == "" || n.left(id) || olderGroupVersion(ctrl.Version.String(), policyForThread(id).groupVersion) {
		return false
	}
	add := ctrl.Type == event.GroupMemberAdded || ctrl.Type == event.GroupMemberJoined
	if !add && ctrl.Type != event.GroupMemberLeft && ctrl.Type != event.GroupMemberRemoved && ctrl.Type != event.GroupMemberKicked && ctrl.Type != event.GroupMemberBlocked {
		return false
	}
	targets := make(map[model.ID]bool, len(ctrl.UpdateMembers))
	for _, m := range ctrl.UpdateMembers {
		targets[m.UID] = true
	}
	return n.updatePeerMembership(id, targets, add)
}

func (n *network) updatePeerMembership(gid model.ID, targets map[model.ID]bool, add bool) bool {
	if n == nil || n != online || n.c == nil || n.closed.Load() || gid == "" {
		return false
	}
	self, now := n.c.SelfID(), time.Now()
	updates := make(map[model.ID][]model.ID)
	pc := &n.peerExtras
	pc.mu.Lock()
	for key, e := range pc.entries {
		if key.self != self || targets != nil && !targets[key.uid] || !e.expires.After(now) {
			continue
		}
		found := slices.ContainsFunc(e.value.groups, func(g mutualGroupItem) bool { return g.GroupID == gid })
		if found == add {
			continue
		}
		ids := make([]model.ID, 0, len(e.value.groups)+1)
		for _, g := range e.value.groups {
			if g.GroupID != gid {
				ids = append(ids, g.GroupID)
			}
		}
		if add {
			ids = append(ids, gid)
		}
		updates[key.uid] = ids
	}
	pc.mu.Unlock()
	n.refreshPeerGroups(updates)
	return len(updates) > 0
}

func visiblePeerGroup(gid model.ID) bool {
	return !hiddenChat(gid) && (online == nil || !online.left(gid))
}

func peerExtraEligible(c *zalo.Client, uid model.ID) bool {
	return c != nil && c.Profile != nil && socialNumericID(uid) && uid != c.SelfID() && !isCloudOfMeThread(c, uid)
}

func peerGroupsEnabled(c *zalo.Client, uid model.ID) bool {
	return peerExtraEligible(c, uid) && c.ChatDisplayConfig().CommonGroupsProfile
}

// Called by the UI only. Do not look at global SDL state from the worker.
func rowShowsPeerGroups(row inbox.Row) bool {
	if !row.Direct || row.IsOA || isThreadOARow(row) || isThreadBotRow(row) {
		return false
	}
	return local != nil || online == nil || online.c == nil || peerGroupsEnabled(online.c, normalizeUserID(row.ID))
}

func (pc *peerExtraCache) get(ctx context.Context, c *zalo.Client, uid model.ID, now time.Time) (peerExtra, error) {
	if !peerExtraEligible(c, uid) {
		return peerExtra{}, errProfileExtra
	}
	if pc == nil {
		pc = &peerExtraCache{}
	}
	key := peerExtraKey{c.SelfID(), uid}
	for {
		if err := ctx.Err(); err != nil {
			return peerExtra{}, err
		}
		pc.mu.Lock()
		if pc.entries == nil {
			pc.entries = make(map[peerExtraKey]*peerExtraEntry)
		}
		if e := pc.entries[key]; e != nil && (e.expires.IsZero() || now.Before(e.expires)) {
			pc.mu.Unlock()
			select {
			case <-ctx.Done():
				return peerExtra{}, ctx.Err()
			case <-e.done:
				// A closed panel may have owned the fetch. A still-open profile
				// can retry under its own deadline.
				if errors.Is(e.err, context.Canceled) || errors.Is(e.err, context.DeadlineExceeded) {
					continue
				}
				return e.value.clone(), e.err
			}
		}
		delete(pc.entries, key)
		if len(pc.entries) >= 128 {
			var oldest peerExtraKey
			var ts time.Time
			for k, v := range pc.entries {
				if !v.expires.IsZero() && (ts.IsZero() || v.expires.Before(ts)) {
					oldest, ts = k, v.expires
				}
			}
			if ts.IsZero() {
				pc.mu.Unlock()
				return peerExtra{}, errors.New("profile lookup queue full")
			}
			delete(pc.entries, oldest)
		}
		e := &peerExtraEntry{done: make(chan struct{})}
		pc.entries[key] = e
		pc.mu.Unlock()
		raw, err := c.Profile.GetExtraFor(ctx, uid)
		var v peerExtra
		if err == nil {
			v, err = decodePeerExtra(raw, uid)
		}
		if err == nil {
			err = ctx.Err()
		}
		pc.mu.Lock()
		if err != nil {
			if pc.entries[key] == e {
				delete(pc.entries, key)
			}
		} else {
			e.expires = now.Add(peerMutualGroupsTTL)
			v.card.expires = e.expires
		}
		e.value, e.err = v, err
		close(e.done)
		pc.mu.Unlock()
		return v.clone(), err
	}
}

func (pc *peerExtraCache) groups(ctx context.Context, c *zalo.Client, uid model.ID) ([]mutualGroupItem, error) {
	if !peerGroupsEnabled(c, uid) {
		return nil, errProfileExtra
	}
	v, err := pc.get(ctx, c, uid, time.Now())
	return v.groups, err
}

// Apply an explicit Friend Center update only to existing profile entries.
// Replace the immutable entry so readers waiting on the old one can finish.
// An update must not extend the photo TTL or populate uncached profiles.
func (n *network) refreshPeerGroups(groupsByUID map[model.ID][]model.ID) {
	if n == nil || n != online || n.c == nil || n.closed.Load() || len(groupsByUID) == 0 {
		return
	}
	now := time.Now()
	self := n.c.SelfID()
	for uid, ids := range groupsByUID {
		if !socialNumericID(uid) || uid == self {
			continue
		}
		pc := &n.peerExtras
		key := peerExtraKey{self, uid}
		pc.mu.Lock()
		entry := pc.entries[key]
		if entry == nil || !entry.expires.After(now) {
			pc.mu.Unlock()
			continue
		}
		next := *entry
		next.value.groups = make([]mutualGroupItem, 0, len(ids))
		seen := make(map[model.ID]bool, len(ids))
		for _, id := range ids {
			gid := normalizeGroupID(id)
			if gid == "" || seen[gid] {
				continue
			}
			seen[gid] = true
			next.value.groups = append(next.value.groups, mutualGroupItem{GroupID: gid, Name: "Nhóm " + gid.String(), Slot: -1})
		}
		pc.entries[key] = &next
		pc.mu.Unlock()
		n.presentPeerGroups(uid, next.value.groups)
	}
}

func (n *network) presentPeerGroups(uid model.ID, items []mutualGroupItem) {
	if n != online || !peerGroupsEnabled(n.c, uid) {
		return
	}
	peerMetaMu.Lock()
	if meta, ok := peerHeaderBook[uid]; ok && meta.MutualKnown {
		meta.MutualIDs = make([]model.ID, 0, len(items))
		for _, g := range items {
			meta.MutualIDs = append(meta.MutualIDs, g.GroupID)
		}
		meta.MutualGroups = len(meta.MutualIDs)
		peerHeaderBook[uid] = meta
	}
	peerMetaMu.Unlock()
	if rp := rightPanel; rp != nil && rp.threadID == "u"+uid && rp.mutualKnown {
		rp.mutualSource = items
		if rp.mutual.loaded && groups != nil {
			rp.mutual.items = hydrateMutualGroupMetadata(items, groups.rows, people)
		}
	}
	if d := social; d != nil && d.mutualLoaded && socialStripUserID(d.target) == uid && (d.mode == "profile" || d.mode == "mutualGroups") {
		d.mutualGroups = visibleMutualItems(slices.Clone(items))
		if groups != nil {
			d.mutualGroups = hydrateMutualGroupMetadata(d.mutualGroups, groups.rows, people)
		}
		if d.mode == "mutualGroups" {
			d.syncMutualChoices()
		}
	}
	peerHeaderDirty.Store(true)
}
