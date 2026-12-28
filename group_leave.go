package main

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// Resolve membership before showing the modal. The owner chooses a successor
// before confirmation. Neither changing the owner nor leaving is a preview.
func beginGroupDeparture(gid model.ID) {
	gid = model.ID(gid.StripGroupPrefix())
	owner, view := online, groups
	if owner == nil || owner.c == nil || view == nil || view.store == nil || !validID(gid) || view.store.Left(gid) {
		return
	}
	d := newSheet("Rời nhóm", nil)
	var peers []personChoice
	for j, r := range view.rows {
		if r.Direct && j < len(people) {
			peers = append(peers, personChoice{slot: j, id: model.ID(strings.TrimPrefix(r.ID.String(), "u")), name: people[j].name, avatar: r.Avatar})
		}
	}
	d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
		g, err := c.Group.GetInfo(ctx, gid)
		if err != nil {
			return nil, err
		}
		if g == nil || g.GroupID.StripGroupPrefix() != gid.String() || !validID(c.SelfID()) || !validID(g.CreatorID) {
			return nil, errGroupIdentity
		}
		last := groupMemberCount(g) == 1
		choose := g.CreatorID == c.SelfID() && !last
		var members []personChoice
		if choose {
			members = sortOwnerTransferCandidates(g, c.SelfID(), groupRoster(g, peers))
			_, _ = hydrateMissingMembers(ctx, c, members, 0, min(rosterPageSize, len(members)))
		}
		return func() {
			if online != owner || groups != view || sheet != d {
				return
			}
			if view.store.Left(gid) {
				dismissSheet()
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
					if sheet != d || online != owner || groups != view {
						return
					}
					showGroupDeparture(gid, g, p, isCommunityGroup(g), false)
				})
			}
		}, nil
	})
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
		// Freeze the boundary before a slow RPC. A later join may already
		// have delivered a new conversation when the old reply returns.
		cut := inbox.DeletionBoundary{At: time.Now().UnixMilli()}
		d := newSheet(label, nil)
		d.async(true, func(ctx context.Context, c *zalo.Client) (func(), error) {
			changed := false
			if next.id != "" {
				if err := transferGroupOwner(ctx, c, gid, next.id, info.Version); err != nil {
					return departureError(d, err, false)
				}
				changed = true
			}
			// Before a normal leave, recheck that we have not become the
			// owner while the dialog was open. ChangeOwner already did so.
			var err error
			if changed {
				err = c.Group.Leave(ctx, gid, silent)
			} else {
				err = leaveGroupChecked(ctx, c, gid, silent)
			}
			if err != nil {
				return departureError(d, err, changed)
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
				if owner.restore == gid {
					owner.restore = ""
				}
				owner.saver.dirty = true
				owner.directory.next = time.Time{}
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
}

func departureError(d *deskSheet, err error, changed bool) (func(), error) {
	if changed {
		return func() { d.status = "Đã chuyển quyền. Chưa xác nhận được việc rời nhóm." }, nil
	}
	if msg := groupErrorMessage(err); msg != "" {
		return func() { d.status = msg }, nil
	}
	return nil, err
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
