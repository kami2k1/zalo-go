package desktop

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"time"

	"github.com/kami2k1/zalo-api/event"

	"github.com/kami2k1/zalo-api/model"
)

// The roster, directory and admin panel have separate requests. An older
// result must not restore privileges revoked by a later group update.
func olderGroupVersion(in, current string) bool {
	return in != "" && current != "" && isDecimalMID(in) && isDecimalMID(current) && compareMID(in, current) < 0
}

func publishVisibleGroupPolicy(g *model.GroupInfo, self model.ID) {
	if online == nil || online.c == nil || online.closed.Load() || self != online.c.SelfID() || !validID(self) || g == nil {
		return
	}
	if groups != nil && groups.store != nil && groups.store.Left(g.GroupID) {
		return
	}
	setGroupRolePolicy(g, self)
}

// The PC role check consults creatorId and the current topMember entry.
// The multi-info endpoint also supplies adminIds. Ignore partial directory
// summaries that do not contain settings rather than treating them as unlocks.
func groupPolicyFromInfo(g *model.GroupInfo, self model.ID) (threadPolicy, bool) {
	if g == nil || normalizeGroupID(g.GroupID) == "" || !validID(self) || (len(g.Raw) == 0 && !validID(g.CreatorID)) {
		return threadPolicy{}, false
	}
	p := threadPolicy{KnownGroup: true, CreatorID: g.CreatorID, AdminIDs: slices.Clone(g.AdminIDs),
		Setting: g.Setting, IsCommunity: g.Type == groupTypeCommunity || g.TotalMember > communityMemberThreshold, groupVersion: g.Version}
	if len(g.Raw) > 0 {
		var role struct {
			Setting    json.RawMessage `json:"setting"`
			Visibility int             `json:"visibility"`
		}
		if json.Unmarshal(g.Raw, &role) != nil || len(role.Setting) == 0 || role.Setting[0] != '{' {
			return threadPolicy{}, false
		}
		p.Visibility = role.Visibility
	}
	p.resolveRole(self)
	return p, true
}

func (p *threadPolicy) resolveRole(self model.ID) {
	switch {
	case self != "" && self == p.CreatorID:
		p.Role = roleLeader
	case self != "" && slices.Contains(p.AdminIDs, self):
		p.Role = roleDeputy
	default:
		p.Role = roleMember
	}
}

// Called on the UI thread. Group updates do not reset independent privacy
// settings like block-sharing or auto-delete.
func applyGroupPolicy(id model.ID, p threadPolicy) bool {
	if id == "" {
		return false
	}
	if !adminChatRestrictionEnabled() {
		p.Setting.LockSendMsg = 0
	}
	policyMu.Lock()
	defer policyMu.Unlock()
	old := threadPolicies[id]
	if olderGroupVersion(p.groupVersion, old.groupVersion) || p.groupVersion == "" && old.groupVersion != "" {
		return false
	}
	p.BlockSharing, p.AutoDeleteMS, p.KnownPrivacy = old.BlockSharing, old.AutoDeleteMS, old.KnownPrivacy
	threadPolicies[id] = p
	return true
}

func adminChatRestrictionEnabled() bool {
	return online == nil || online.c == nil || !online.c.ChatDisplayConfig().OnlyAdminChatDisabled
}

func publishPanelGroupPolicy(id model.ID, g *model.GroupInfo) {
	if g != nil && normalizeGroupID(g.GroupID) == normalizeGroupID(id) && online != nil && online.c != nil {
		publishVisibleGroupPolicy(g, online.c.SelfID())
	}
}

// Directory decoding happens off the SDL thread. Stage only the small
// permission record, scoped to this account, and wake once per batch.
type groupPolicyFeed struct {
	mu         sync.Mutex
	ready      map[model.ID]threadPolicy
	loading    map[model.ID]bool
	eventEpoch uint64
	changed    map[model.ID]uint64
}

func (n *network) groupPolicyEpoch() uint64 {
	if n == nil {
		return 0
	}
	q := &n.groupPolicy
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.eventEpoch
}

func (n *network) stageGroupPolicy(id model.ID, g model.GroupInfo, epoch uint64) {
	if n == nil || n.c == nil || n.closed.Load() || id == "" {
		return
	}
	if g.GroupID == "" {
		g.GroupID = id
	}
	if normalizeGroupID(g.GroupID) != id {
		return
	}
	self := n.c.SelfID()
	p, ok := groupPolicyFromInfo(&g, self)
	if !ok {
		return
	}
	// Decode outside the locks. Publish names under the same epoch and
	// version checks as permissions, including replies after a leave.
	entry := decodeDirectoryMentions(g, self)
	q := &n.groupPolicy
	q.mu.Lock()
	policyMu.RLock()
	currentVersion := threadPolicies[id].groupVersion
	policyMu.RUnlock()
	readyVersion := q.ready[id].groupVersion
	if n.closed.Load() || q.changed[id] > epoch || olderGroupVersion(p.groupVersion, readyVersion) ||
		olderGroupVersion(p.groupVersion, currentVersion) ||
		p.groupVersion == "" && (readyVersion != "" || currentVersion != "") {
		q.mu.Unlock()
		return
	}
	wake := q.ready == nil
	if wake {
		q.ready = make(map[model.ID]threadPolicy)
	}
	q.ready[id] = p
	n.mentionDirectory.replace(id, entry)
	q.mu.Unlock()
	if wake {
		wakeUI()
	}
}

func (n *network) drainGroupPolicies() bool {
	if n != online || n.closed.Load() {
		return false
	}
	q := &n.groupPolicy
	q.mu.Lock()
	ready := q.ready
	q.ready = nil
	q.mu.Unlock()
	changed := false
	for id, p := range ready {
		if groups != nil && groups.store != nil && groups.store.Left(id) {
			continue
		}
		if applyGroupPolicy(id, p) {
			changed = true
		}
	}
	return changed
}

func (n *network) groupPolicyChanged(id model.ID) {
	q := &n.groupPolicy
	q.mu.Lock()
	n.mentionDirectory.replace(id, mentionDirectoryEntry{})
	q.eventEpoch++
	if q.changed == nil {
		q.changed = make(map[model.ID]uint64)
	}
	q.changed[id] = q.eventEpoch
	delete(q.ready, id)
	q.mu.Unlock()
}

// A list containing only versions or summary rows cannot establish send
// permissions. Request full info only on entering that group, once in flight.
func (n *network) requestUnknownGroupPolicy(id model.ID) {
	if n != online || n.c == nil || n.c.Group == nil || n.ctx == nil || n.wg == nil ||
		n.closed.Load() || !n.connected.Load() || normalizeGroupID(id) == "" || n.left(id) {
		return
	}
	policyMu.RLock()
	known := threadPolicies[id].KnownGroup
	policyMu.RUnlock()
	if known {
		return
	}
	q := &n.groupPolicy
	q.mu.Lock()
	if q.loading[id] || q.ready[id].KnownGroup {
		q.mu.Unlock()
		return
	}
	if q.loading == nil {
		q.loading = make(map[model.ID]bool)
	}
	q.loading[id] = true
	epoch := q.eventEpoch
	q.mu.Unlock()
	check := watchGroupAvailability(id)
	n.wg.Go(func() {
		defer func() { q.mu.Lock(); delete(q.loading, id); q.mu.Unlock() }()
		ctx, cancel := context.WithTimeout(n.ctx, 10*time.Second)
		defer cancel()
		g, err := n.c.Group.GetInfo(ctx, id)
		if err == nil && g != nil && ctx.Err() == nil {
			n.stageGroupPolicy(id, *g, epoch)
		} else if code := missingGroupCode(err); code != 0 && ctx.Err() == nil {
			n.postTransferCompletion(func() {
				check.unavailable(code)
			})
		}
	})
}

func (n *network) forgetGroupPolicy(id model.ID) {
	n.groupPolicyChanged(id)
	policyMu.Lock()
	p := threadPolicies[id]
	if p.KnownPrivacy {
		threadPolicies[id] = threadPolicy{BlockSharing: p.BlockSharing, AutoDeleteMS: p.AutoDeleteMS, KnownPrivacy: true}
	} else {
		delete(threadPolicies, id)
	}
	policyMu.Unlock()
}

// Group worker actions update the cached record even if the panel is
// closed. add_admin with an empty member list can transfer ownership.
func (n *network) applyGroupControl(v *event.GroupControl) bool {
	if n != online || n.c == nil || n.closed.Load() || v == nil {
		return false
	}
	id := normalizeGroupID(v.GroupID)
	if id == "" || n.left(id) {
		return false
	}
	p := policyForThread(id)
	if olderGroupVersion(v.Version.String(), p.groupVersion) {
		return false
	}
	switch v.Type {
	case event.GroupSettingUpdate:
		if len(v.GroupSetting) == 0 || v.GroupSetting[0] != '{' || json.Unmarshal(v.GroupSetting, &p.Setting) != nil {
			return false
		}
		p.KnownGroup = true
	case event.GroupAdminAdded, event.GroupAdminRemoved, event.GroupOwnerChanged:
		for _, member := range v.UpdateMembers {
			uid := member.UID
			if !validID(uid) {
				continue
			}
			if v.Type == event.GroupAdminRemoved {
				p.AdminIDs = slices.DeleteFunc(p.AdminIDs, func(x model.ID) bool { return x == uid })
			} else if v.Type == event.GroupAdminAdded && !slices.Contains(p.AdminIDs, uid) {
				p.AdminIDs = append(p.AdminIDs, uid)
			}
		}
	default:
		return false
	}
	if validID(v.CreatorID) {
		p.CreatorID = v.CreatorID
	}
	if v.Version != "" {
		p.groupVersion = v.Version.String()
	}
	p.resolveRole(n.c.SelfID())
	n.groupPolicyChanged(id)
	if !applyGroupPolicy(id, p) {
		return false
	}
	if rightPanel != nil && rightPanel.threadID == id {
		rp := rightPanel
		rp.admin.setting = p.Setting
		rp.admin.isAdmin = isAdminRole(p.Role)
		rp.admin.isOwner = p.Role == roleLeader
		for _, g := range []*model.GroupInfo{rp.groupInfo, rp.admin.group} {
			if g != nil && normalizeGroupID(g.GroupID) == id {
				g.CreatorID = p.CreatorID
				g.AdminIDs = slices.Clone(p.AdminIDs)
				g.Setting = p.Setting
				g.Version = p.groupVersion
			}
		}
	}
	if !p.KnownGroup && n.current == id {
		n.requestUnknownGroupPolicy(id)
	}
	return true
}
