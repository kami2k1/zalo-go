package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// A restored preview is not proof of current membership. Only use an
// explicit group-info or leave error for this ID, never the group's name,
// a partial directory, a timeout or an error about another member.
type groupAvailability struct {
	owner  *network
	view   *groupView
	store  *inbox.Store
	id     model.ID
	joined uint64
}

func watchGroupAvailability(gid model.ID) groupAvailability {
	check := groupAvailability{owner: online, view: groups, id: normalizeGroupID(gid)}
	if check.view != nil {
		check.store = check.view.store
	}
	if check.owner != nil {
		check.joined = check.owner.membership.generation(check.id)
	}
	return check
}

func (check groupAvailability) current() bool {
	return check.sameMembership() && online == check.owner && groups == check.view && groups != nil && groups.store == check.store
}

// Worker-safe. A fresh directory read or quota lookup can take long enough
// for the account to leave and join again before the next write.
func (check groupAvailability) sameMembership() bool {
	return check.id != "" && check.owner != nil && !check.owner.closed.Load() && check.store != nil && !check.store.Left(check.id) &&
		check.owner.membership.generation(check.id) == check.joined
}

// SDL only. A late completion can dismiss its own stale dialog, never a
// different action opened meanwhile.
func (check groupAvailability) validDialog(d *deskSheet) bool {
	if sheet != d {
		return false
	}
	if !check.current() {
		dismissSheet()
		return false
	}
	return true
}

// A membership event from another device invalidates the picker and its
// confirmation. Leave the pending write alive until its own reply is known.
func dismissGroupDeparture(id model.ID) {
	matches := func(c *groupAvailability) bool {
		return c != nil && c.id == id && c.owner == online && c.view == groups
	}
	if dangerDialog != nil && matches(dangerDialog.departure) {
		modalTitle, modalText, modalAction, dangerDialog = "", "", nil, nil
	}
	if sheet != nil && matches(sheet.departure) && !(sheet.pending != nil && sheet.write) {
		dismissSheet()
	}
}

func missingGroupCode(err error) int {
	switch code := apiErrorCode(err); code {
	case 161, 164:
		return code
	}
	return 0
}

// SDL only. Keep the encrypted history and any draft. Do not silently
// select a second, possibly identically named group behind the dialog.
func (check groupAvailability) unavailable(code int) bool {
	return check.detachUnavailable(code, true)
}

func (check groupAvailability) detachUnavailable(code int, notify bool) bool {
	if (code != 161 && code != 164) || !check.current() {
		return false
	}
	active := groups.activeThreadID() == check.id
	removeGroupFromSidebar(check.id, false)
	if notify || active {
		notice(groupCodeMessage(code))
	}
	return true
}

// Each V4 snapshot starts a new round. Only retain group IDs, and reserve
// each missing preview once even if SQLite restoration and F5 overlap.
type groupPreviewReview struct {
	mu      sync.Mutex
	checked map[model.ID]bool
}

func (n *network) verifyRestoredGroups(ctx context.Context, a *archive, store *inbox.Store, listed map[string]model.GroupInfo) {
	if n == nil || n.c == nil || n.c.Group == nil || n.bgSyncActions == nil || n.closed.Load() ||
		a == nil || a.owner == "" || a.owner != n.c.SelfID() || store == nil || listed == nil {
		return
	}
	review := &groupPreviewReview{checked: make(map[model.ID]bool, len(listed))}
	for id := range listed {
		review.checked[model.ID(id)] = true
	}
	n.previewReview.Store(review)
	var saved []storedThread
	if a.readSetting(directoryKey, &saved) == nil {
		n.verifyMissingPreviews(ctx, a, store, saved)
	}
}

// A preview can arrive after login from F5 or a phone transfer. Check new
// rows when the directory writer already has a snapshot. A missing listing
// never proves departure and a failed lookup can still be retried on click.
func (n *network) verifyMissingPreviews(ctx context.Context, a *archive, store *inbox.Store, saved []storedThread) {
	review := n.previewReview.Load()
	if review == nil || ctx == nil || ctx.Err() != nil || n.closed.Load() || len(saved) > inbox.MaxGroups ||
		a == nil || store == nil || a != n.currentArchive() || n.c == nil || a.owner != n.c.SelfID() {
		return
	}
	var ids []model.ID
	review.mu.Lock()
	for _, row := range saved {
		if len(ids) >= 12 {
			break
		}
		id := row.ID
		if row.Left || row.Last == "" || !validID(id) || review.checked[id] {
			continue
		}
		review.checked[id] = true
		ids = append(ids, id)
	}
	review.mu.Unlock()
	for _, id := range ids {
		if ctx.Err() != nil || n.previewReview.Load() != review || n.closed.Load() {
			return
		}
		if store.Left(id) {
			continue
		}
		joined := n.membership.generation(id)
		req, cancel := context.WithTimeout(ctx, 5*time.Second)
		_, err := n.c.Group.GetInfo(req, id)
		expired := req.Err() != nil
		cancel()
		code := missingGroupCode(err)
		if expired || code == 0 {
			continue
		}
		n.postTransferCompletion(func() {
			if online != n || groups == nil || groups.store != store || n.currentArchive() != a || n.previewReview.Load() != review {
				return
			}
			check := groupAvailability{owner: n, view: groups, store: store, id: id, joined: joined}
			check.detachUnavailable(code, false)
		})
	}
}

func (check groupAvailability) failedDeparture(d *deskSheet, err error) (func(), error) {
	if code := missingGroupCode(err); code != 0 {
		return func() {
			if sheet == d && online == check.owner && groups == check.view {
				dismissSheet()
				check.unavailable(code)
			}
		}, nil
	}
	return func() {
		if !check.validDialog(d) {
			return
		}
		if msg := groupDecisionError(err, personChoice{}); msg != "" {
			d.status = msg
		} else if apiErrorCode(err) == 167 {
			d.status = "Không thể rời nhóm."
		} else if msg := groupErrorMessage(err); msg != "" {
			d.status = msg
		} else if d.write {
			d.status = "Chưa xác nhận được việc rời nhóm. Kiểm tra trước khi thử lại."
		} else {
			d.status = "Không thể tải thông tin nhóm. Vui lòng thử lại."
		}
	}, nil
}

// The PC group worker retries only getgi/v2 code 112, with a fresh budget
// for each page. Never retry change-owner or leave on this path.
func departurePage(ctx context.Context, c *zalo.Client, gid model.ID, page int) (*model.GroupInfo, error) {
	for attempt := 1; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		g, err := c.Group.GetInfoPage(ctx, gid, page, 100)
		if err == nil && (g == nil || g.GroupID.StripGroupPrefix() != gid.StripGroupPrefix()) {
			return nil, errGroupIdentity
		}
		if attempt == 3 || apiErrorCode(err) != zalo.CodeRetryLater {
			return g, err
		}
	}
}

// Only a departing owner needs the entire roster. A second fresh read
// before the write must be able to find a successor beyond page one too.
func departureGroupInfo(ctx context.Context, c *zalo.Client, gid model.ID) (*model.GroupInfo, error) {
	if c == nil || c.Group == nil || !validID(c.SelfID()) {
		return nil, errGroupIdentity
	}
	g, err := departurePage(ctx, c, gid, 1)
	if err != nil {
		return nil, err
	}
	if !validID(g.CreatorID) {
		return nil, errGroupIdentity
	}
	if g.CreatorID != c.SelfID() || g.HasMoreMember == 0 && len(g.Admins) == 0 {
		return g, nil
	}
	root := boardObject(g.Raw)
	if root == nil {
		return nil, errGroupIdentity
	}
	var profiles []json.RawMessage
	var members, admins []model.ID
	memberSeen, adminSeen, profileSeen := map[model.ID]bool{}, map[model.ID]bool{}, map[model.ID]bool{}
	add := func(id model.ID, seen map[model.ID]bool, list *[]model.ID) {
		if validID(id) && !seen[id] {
			seen[id] = true
			*list = append(*list, id)
		}
	}
	part := g
	for page := 1; ; page++ {
		if page > 1 {
			part, err = departurePage(ctx, c, gid, page)
			if err != nil {
				return nil, err
			}
			if part.CreatorID != "" && part.CreatorID != g.CreatorID ||
				part.Version != "" && g.Version != "" && part.Version != g.Version {
				return nil, errStaleMemberTarget
			}
		}
		before := len(members) + len(admins) + len(profileSeen)
		for _, id := range part.MemberIDs {
			add(id, memberSeen, &members)
		}
		for _, id := range part.AdminIDs {
			add(id, adminSeen, &admins)
		}
		var raw struct{ CurrentMems, Admins, TopMember, Members []json.RawMessage }
		if json.Unmarshal(part.Raw, &raw) != nil {
			return nil, errGroupIdentity
		}
		for _, a := range part.Admins {
			add(a.UID, adminSeen, &admins)
		}
		for _, list := range [][]json.RawMessage{raw.CurrentMems, raw.Admins, raw.TopMember, raw.Members} {
			for _, p := range list {
				var person rosterWireProfile
				if json.Unmarshal(p, &person) != nil || !validID(person.bestID()) {
					continue
				}
				profileSeen[person.bestID()] = true
				// Keep role and bot flags even on a repeated profile. The
				// existing groupRoster deduplicates choices by user ID.
				profiles = append(profiles, p)
			}
		}
		if before == len(members)+len(admins)+len(profileSeen) && page > 1 {
			return nil, errStaleMemberTarget
		}
		if part.HasMoreMember == 0 {
			break
		}
	}
	g.MemberIDs, g.AdminIDs, g.HasMoreMember = members, admins, 0
	root["currentMems"], err = json.Marshal(profiles)
	if err != nil {
		return nil, err
	}
	g.Raw, err = json.Marshal(root)
	return g, err
}

// Resolve membership before showing the modal. The owner chooses a successor
// before confirmation. Neither changing the owner nor leaving is a preview.
func beginGroupDeparture(gid model.ID) {
	gid = model.ID(gid.StripGroupPrefix())
	owner, view := online, groups
	if owner == nil || owner.c == nil || view == nil || view.store == nil || !validID(gid) || view.store.Left(gid) {
		return
	}
	d := newSheet("Rời nhóm", nil)
	check := watchGroupAvailability(gid)
	d.departure = &check
	var peers []personChoice
	for j, r := range view.rows {
		if r.Direct && j < len(people) {
			peers = append(peers, personChoice{slot: j, id: model.ID(strings.TrimPrefix(r.ID.String(), "u")), name: people[j].name, avatar: r.Avatar})
		}
	}
	d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
		g, err := departureGroupInfo(ctx, c, gid)
		if err != nil {
			return check.failedDeparture(d, err)
		}
		last := groupMemberCount(g) == 1
		choose := g.CreatorID == c.SelfID() && !last
		var members []personChoice
		if choose {
			members = sortOwnerTransferCandidates(g, c.SelfID(), groupRoster(g, peers))
			_, _ = hydrateMissingMembers(ctx, c, members, 0, min(rosterPageSize, len(members)))
		}
		return func() {
			if !check.validDialog(d) {
				return
			}
			if !choose {
				dismissSheet()
				showGroupDeparture(gid, g, personChoice{}, isCommunityGroup(g), last)
				return
			}
			d.title = "Chuyển quyền trưởng nhóm"
			if isCommunityGroup(g) {
				d.title = "Chuyển quyền trưởng cộng đồng"
			}
			d.hint, d.search = "Tìm thành viên", true
			if len(members) == 0 {
				d.status = "Không có thành viên nào để chuyển quyền trưởng nhóm"
				return
			}
			for _, p := range members {
				d.add("tab-contact", p.name, p.role, func() {
					if sheet != d || !check.current() {
						return
					}
					check.confirmSuccessor(d, g, p)
				})
			}
		}, nil
	})
}

// PC checks a specific candidate before opening the final confirmation.
// "othersCanUpgr" only allows a different selection, never this candidate.
func (check groupAvailability) confirmSuccessor(d *deskSheet, info *model.GroupInfo, next personChoice) {
	if !isCommunityGroup(info) {
		showGroupDeparture(check.id, info, next, false, false)
		return
	}
	d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
		quota, err := c.Group.CheckQuotaCommunityMember(ctx, check.id, next.id)
		return func() {
			if !check.validDialog(d) {
				return
			}
			switch {
			case err != nil:
				d.status = successorFailure(err, next)
			case !quota.CanUpgrade:
				d.status = groupDecisionContent(quota.Content, next)
				if d.status == "" {
					d.status = "Không thể chọn trưởng cộng đồng mới."
				}
			default:
				showGroupDeparture(check.id, info, next, true, false)
			}
		}, nil
	})
}

// The server provides a localized format string plus info[].uid. Resolve
// names on the SDL thread, after validating which group the reply belongs to.
func groupDecisionContent(raw json.RawMessage, candidate personChoice) string {
	var content struct {
		Message string `json:"error_message_localize"`
		Info    []struct {
			UID model.ID `json:"uid"`
		} `json:"info"`
	}
	if len(raw) == 0 || len(raw) > 64<<10 || json.Unmarshal(raw, &content) != nil || len(content.Info) > 64 {
		return ""
	}
	message := strings.TrimSpace(content.Message)
	var pairs []string
	for i, p := range content.Info {
		name := ""
		if p.UID != "" && p.UID == candidate.id {
			name = candidate.name
		} else if online != nil {
			name = online.resolveTypingPeerName(p.UID)
		}
		if name == "" {
			name = "Thành viên"
		}
		pairs = append(pairs, fmt.Sprintf("%%%d$s", i+1), name)
	}
	if len(pairs) > 0 {
		message = strings.NewReplacer(pairs...).Replace(message)
	}
	return message
}

func groupDecisionError(err error, next personChoice) string {
	var apiErr *zalo.APIError
	if !errors.As(err, &apiErr) {
		return ""
	}
	return groupDecisionContent(boardObject(decodeObject(apiErr.Data))["content"], next)
}

func successorFailure(err error, next personChoice) string {
	if msg := groupDecisionError(err, next); msg != "" {
		return msg
	}
	// On change-owner the error concerns the proposed successor, not us.
	if apiErrorCode(err) == 164 && next.name != "" {
		return next.name + " vừa rời đi."
	}
	if msg := groupErrorMessage(err); msg != "" {
		return msg
	}
	return "Không thể chọn trưởng nhóm mới."
}

// Only an explicit, accepted departure deletes this device's conversation.
// A kick, a disband or an unsuccessful request must not use this path.
func showGroupDeparture(gid model.ID, info *model.GroupInfo, next personChoice, community, last bool) {
	owner, view, parent, sample := online, groups, sheet, local
	var joined uint64
	if owner != nil {
		joined = owner.membership.generation(gid)
	}
	label, title := "Rời nhóm", "Rời nhóm và xóa trò chuyện"
	body := "Bạn sẽ không thể xem lại tin nhắn trong nhóm này sau khi rời nhóm."
	silent := community || shouldAutoSilentLeave(info)
	var option *bool
	if community {
		title, label = "Rời cộng đồng và xóa trò chuyện", "Rời cộng đồng"
		body = "Bạn sẽ không thể xem lại tin nhắn trong cộng đồng này sau khi rời cộng đồng.\nChỉ trưởng/phó cộng đồng biết bạn rời cộng đồng."
	} else if silent {
		body += "\nChỉ trưởng/phó nhóm biết bạn rời nhóm."
	} else if !last {
		option = &silent
	}
	if next.id != "" {
		body = "Chuyển quyền cho " + next.name + ".\n" + body
	}
	confirmDanger(title, body, label, option, func() {
		if groups != view || online != owner || sheet != parent || view == nil || local != sample {
			return
		}
		if sample != nil {
			for slot, r := range view.rows {
				if r.ID == gid && !r.Direct {
					sample.exec("DELETE FROM messages WHERE cid=?", slot)
					sample.exec("UPDATE threads SET unread=0 WHERE id=?", slot)
					sample.reload()
					markLeft(gid)
					return
				}
			}
			return
		}
		if owner == nil || view.store == nil || view.store.Left(gid) || info == nil || owner.membership.generation(gid) != joined {
			return
		}
		store, cache := view.store, owner.archive
		check := groupAvailability{owner: owner, view: view, store: store, id: gid, joined: joined}
		// Freeze the boundary before a slow RPC. A later join may already
		// have delivered a new conversation when the old reply returns.
		cut := inbox.DeletionBoundary{At: time.Now().UnixMilli()}
		// The preview is already part of the confirmed conversation, even
		// when the desktop clock lags behind the timestamp on that message.
		// Keep the time cutoff local so a subsequent rejoin remains visible.
		if i := slotByThreadID(gid); i >= 0 {
			if id := view.rows[i].LastID; id != "" && id != "0" {
				cut.ID = id
			}
		}
		d := newSheet(label, nil)
		d.departure = &check
		d.async(true, func(ctx context.Context, c *zalo.Client) (func(), error) {
			var transferred *model.GroupInfo
			if next.id != "" {
				fresh, err := validateOwnerTransfer(ctx, c, gid, next.id, info.Version)
				if err != nil {
					return check.failedDeparture(d, err)
				}
				if !check.sameMembership() || community != isCommunityGroup(fresh) {
					return check.failedDeparture(d, errStaleMemberTarget)
				}
				if err := c.Group.ChangeOwner(ctx, gid, next.id); err != nil {
					return func() {
						if !check.validDialog(d) {
							return
						}
						d.status = successorFailure(err, next)
						if code := apiErrorCode(err); code == 164 || code == 186 {
							d.add("tab-contact", "Chọn lại trưởng nhóm", "", func() {
								if sheet == d && check.current() {
									beginGroupDeparture(gid)
								}
							})
						}
					}, nil
				}
				transferred = fresh
			}
			// Before a normal leave, recheck that we have not become the
			// owner while the dialog was open. ChangeOwner already did so.
			var err error
			if transferred != nil {
				if !check.sameMembership() {
					return check.failedDeparture(d, errStaleMemberTarget)
				}
				err = c.Group.Leave(ctx, gid, silent)
			} else {
				err = leaveGroupInMembership(ctx, c, gid, silent, &check)
			}
			if err != nil {
				if transferred == nil || missingGroupCode(err) != 0 {
					return check.failedDeparture(d, err)
				}
				return func() {
					if !check.validDialog(d) {
						return
					}
					// The ownership change succeeded independently of leaving.
					p := policyForThread(gid)
					if p.CreatorID == "" || p.CreatorID == c.SelfID() || p.CreatorID == next.id {
						owner.applyGroupControl(&event.GroupControl{Type: event.GroupOwnerChanged, GroupID: gid, CreatorID: next.id, Version: model.ID(transferred.Version)})
					}
					d.status = "Đã chuyển quyền. Chưa xác nhận được việc rời nhóm."
					if reason := groupDecisionError(err, next); reason != "" {
						d.status = "Đã chuyển quyền. " + reason
					}
				}, nil
			}
			// deleteGroup on PC disables a second synced deletion request.
			// Bound the local deletion to this departure, so a later rejoin
			// can deliver new messages to the same stable store slot.
			if !owner.membership.commitDeparture(store, gid, joined) {
				return func() {
					if sheet == d {
						dismissSheet()
					}
				}, nil
			}
			if cache != nil {
				err = cache.ClearHistoryThrough(gid, cut)
			}
			store.ClearThrough(gid, cut)
			return func() {
				if online != owner || groups != view {
					return
				}
				dismissSheet()
				// A rejoin can arrive after the leave RPC and before the
				// SDL callback. The store now owns the newer membership.
				if !store.Left(gid) {
					view.refresh()
					return
				}
				markLeft(gid)
				owner.storeDraft(gid, "", "")
				if err != nil {
					notice("Đã rời nhóm nhưng chưa xóa hết lịch sử trên máy.")
					return
				}
				if community {
					notice("Bạn đã rời cộng đồng.")
				} else {
					notice("Bạn đã rời nhóm.")
				}
			}, nil
		})
	})
	if owner != nil {
		check := watchGroupAvailability(gid)
		dangerDialog.departure = &check
	}
}

// The PC delete worker rejects a delayed leave/delete whose initial time
// predates the user's next join. Use server times between WS events, and
// a local generation for responses already in flight when a join arrived.
type groupMembershipClock struct {
	mu     sync.Mutex
	groups map[model.ID]membershipStamp
}

type membershipStamp struct {
	join   uint64
	at     int64
	joined bool
}

func (m *groupMembershipClock) generation(id model.ID) uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.groups[id].join
}

func (m *groupMembershipClock) accept(id model.ID, joined bool, at int64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	last := m.groups[id]
	if at > 0 && (last.at > at || last.at == at && (!joined || last.joined)) {
		return false
	}
	if joined {
		last.join++
	}
	last.joined = joined
	if at > 0 {
		last.at = at
	}
	if m.groups == nil {
		m.groups = make(map[model.ID]membershipStamp)
	}
	m.groups[id] = last
	return true
}

func (m *groupMembershipClock) commitDeparture(store *inbox.Store, id model.ID, generation uint64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if generation != m.groups[id].join {
		return false
	}
	store.SetLeft(id, true)
	return true
}
