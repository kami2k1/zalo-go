package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
)

type object = map[string]json.RawMessage

func field(m object, keys ...string) string {
	for _, k := range keys {
		data := m[k]
		if len(data) == 0 {
			continue
		}
		var s string
		if json.Unmarshal(data, &s) == nil && s != "" {
			return s
		}
		if data[0] >= '0' && data[0] <= '9' {
			return string(data)
		}
	}
	return ""
}
func objects(raw json.RawMessage, keys ...string) []object {
	data := decodeObject(raw)
	var a []json.RawMessage
	if json.Unmarshal(data, &a) != nil {
		var wrap object
		if json.Unmarshal(data, &wrap) != nil {
			return nil
		}
		for _, k := range keys {
			if v := wrap[k]; len(v) > 0 && json.Unmarshal(decodeObject(v), &a) == nil && a != nil {
				break
			}
		}
	}
	var out []object
	for _, v := range a {
		var row object
		if json.Unmarshal(v, &row) != nil {
			row = object{"id": v}
		}
		if len(row) > 0 {
			out = append(out, row)
		}
	}
	return out
}
func validID(id model.ID) bool {
	if id == "" || id == "0" || len(id) > 32 {
		return false
	}
	return strings.Trim(id.String(), "0123456789") == ""
}
func writeAction(d *deskSheet, title, detail string, act func(context.Context, *zalo.Client) error, after func()) {
	confirm(title, detail, func() {
		if sheet != d {
			return
		}
		d.async(true, func(ctx context.Context, c *zalo.Client) (func(), error) {
			err := act(ctx, c)
			return func() {
				dismissSheet()
				notice("Đã cập nhật")
				if after != nil {
					after()
				}
			}, err
		})
	})
}
func directoryMenu() {
	d := newSheet("Danh bạ", nil)
	d.add("tab-msg-act", "Hội thoại ưu tiên", "", func() { switchFolder(false) })
	d.add("tab-msg-act", "Hội thoại khác", "", func() { switchFolder(true) })
	d.add("outline-add-new-contact", "Thêm bạn", "", func() { dismissSheet(); openSocial("lookup", -1) })
	d.add("outline-create-group", "Tạo nhóm", "", func() {
		if online != nil {
			createGroupFlow()
			return
		}
		dismissSheet()
		openSocial("create", -1)
	})
	for _, v := range []struct {
		title, icon string
		direct      bool
	}{{"Danh sách bạn bè", "tab-contact", true}, {"Nhóm và cộng đồng", "icon-outline-member", false}} {
		d.add(v.icon, v.title, "", func() {
			x := newSheet(v.title, directoryMenu)
			x.hint, x.search = "Tìm theo tên", true
			for i, r := range groups.rows {
				if hiddenChat(r.ID) || r.Left || r.Direct != v.direct || live && r.Direct && !r.Friend {
					continue
				}
				x.add(v.icon, people[i].name, "", func() { dismissSheet(); focusConversation(i) })
			}
		})
	}
	if online != nil {
		d.add("icon-lock-24", "Hội thoại ẩn", "Quản lý cuộc trò chuyện đã ẩn", hiddenConversations)
		d.add("tab-contact", "Bạn bè đang hoạt động", "", func() { contactDirectory(false) })
		d.add("tab-contact", "Bạn thân", "", func() { contactDirectory(true) })
		for _, v := range []struct{ k, title string }{{"suggest", "Gợi ý kết bạn"}, {"incoming", "Lời mời kết bạn đã nhận"}, {"sent", "Lời mời đã gửi"}, {"invites", "Lời mời vào nhóm"}, {"blocked", "Danh sách chặn"}} {
			d.add("tab-contact", v.title, "", func() { accountList(v.k, v.title) })
		}
		d.add("icon-outline-link", "Tham gia nhóm từ liên kết", "", joinLink)
	}
}

// onFriendRealtimeChanged is invoked whenever a real-time friend control event
// mutates friend/request state so the Contacts workspace refreshes immediately.
var onFriendRealtimeChanged func()

func (n *network) handleFriend(v event.FriendControl) {
	if !validID(v.UID) || n.c == nil || v.UID == n.c.SelfID() {
		return
	}
	if n.friendRequests == nil {
		n.friendRequests = map[model.ID]string{}
	}
	switch v.Type {
	case event.FriendRequestReceived:
		if len(n.friendRequests) < 500 {
			n.friendRequests[v.UID] = v.Message
		}
		notice("Có lời mời kết bạn mới")
	case event.FriendAdded, event.FriendRequestAccepted:
		delete(n.friendRequests, v.UID)
		groups.store.DescribeFriend(v.UID, "", "")
	case event.FriendRemoved, event.FriendBlocked:
		groups.store.RemoveFriend(v.UID)
		delete(n.friendRequests, v.UID)
	case event.FriendRequestRejected, event.FriendRequestUndone:
		delete(n.friendRequests, v.UID)
	}
	if onFriendRealtimeChanged != nil {
		onFriendRealtimeChanged()
	}
}
func accountList(kind, title string) {
	d := newSheet(title, directoryMenu)
	d.hint, d.search = "Tìm theo tên", true
	reload := func() { accountList(kind, title) }
	seen := map[model.ID]bool{}
	add := func(id model.ID, name, detail string) {
		id = model.ID(id.StripGroupPrefix())
		if !validID(id) || seen[id] {
			return
		}
		seen[id] = true
		if name == "" {
			name = "Zalo · " + id.String()
		}
		d.add("tab-contact", name, detail, func() {
			x := newSheet(name, reload)
			offer := func(label string, fn func(context.Context, *zalo.Client) error, after func()) {
				x.add("tab-contact", label, "", func() { writeAction(x, label, name+"\n"+detail, fn, after) })
			}
			switch kind {
			case "suggest":
				x.add("outline-add-new-contact", "Kết bạn", detail, func() { requestFriend(id, name, reload) })
				offer("Bỏ qua gợi ý", func(ctx context.Context, c *zalo.Client) error {
					return c.Friend.RemoveRecommendV2(ctx, []model.ID{id})
				}, reload)
			case "incoming":
				offer("Đồng ý kết bạn", func(ctx context.Context, c *zalo.Client) error { return c.Friend.Accept(ctx, id) }, func() {
					delete(online.friendRequests, id)
					groups.store.DescribeFriend(id, name, "")
					groups.refresh()
				})
				offer("Từ chối lời mời", func(ctx context.Context, c *zalo.Client) error { return c.Friend.Reject(ctx, id) }, func() { delete(online.friendRequests, id) })
			case "sent":
				offer("Thu hồi lời mời", func(ctx context.Context, c *zalo.Client) error { return c.Friend.UndoRequest(ctx, id) }, reload)
			case "blocked":
				offer("Bỏ chặn", func(ctx context.Context, c *zalo.Client) error { return c.Friend.Unblock(ctx, id) }, reload)
			case "invites":
				x.add("icon-outline-member", name, "Đang tải thông tin nhóm…", nil)
				offer("Tham gia nhóm", func(ctx context.Context, c *zalo.Client) error { _, e := c.Group.JoinInviteBox(ctx, id); return e }, func() { showConversation(id, name, 0, "") })
				offer("Từ chối lời mời", func(ctx context.Context, c *zalo.Client) error {
					_, e := c.Group.DeleteInviteBox(ctx, []model.ID{id})
					return e
				}, reload)
				x.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
					info, err := c.Group.GetInviteBoxInfo(ctx, id, 10, 1)
					if err != nil || info == nil {
						return func() {
							if len(x.rows) > 0 {
								x.rows[0].detail = detail
							}
						}, nil
					}
					summary := fmt.Sprintf("%d thành viên", groupMemberCount(info))
					if isCommunityGroup(info) {
						summary = "Cộng đồng · " + summary
					}
					if info.Desc != "" {
						summary += " · " + info.Desc
					}
					return func() {
						if len(x.rows) == 0 {
							return
						}
						if info.Name != "" {
							x.rows[0].title = info.Name
						}
						x.rows[0].detail = summary
					}, nil
				})
			}
			if kind != "invites" {
				x.add("tab-msg-act", "Nhắn tin", "", func() { dismissSheet(); showConversation("u"+id, name, 0, "") })
			}
		})
	}
	if kind == "incoming" {
		for id, text := range online.friendRequests {
			add(id, "", text)
		}
	}
	d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
		var raw json.RawMessage
		var err error
		var keys []string
		switch kind {
		case "incoming", "suggest":
			raw, err = c.Friend.ListRecommendsV2(ctx)
			keys = []string{"recommItems", "requests", "friendRequests", "friendReqs", "reqs", "requestList"}
		case "sent":
			raw, err = c.Friend.ListSentRequests(ctx)
			keys = []string{"requested", "requestedList", "sentList", "friends", "list", "items"}
		case "blocked":
			raw, err = c.Friend.ListBlockedV2(ctx, zalo.FriendBlockListReq{Page: 1, Count: 100})
			keys = []string{"users", "blockedUsers", "blockList", "blockedList", "list", "items"}
		case "invites":
			raw, err = c.Group.ListInviteBox(ctx, zalo.GroupInviteBoxListReq{InvPerPage: 50})
			keys = []string{"invites", "groupInvites", "groups", "list", "items"}
		}
		rows := objects(raw, keys...)
		return func() {
			for _, r := range rows {
				detail := field(r, "message", "fReqInfo")
				if kind == "incoming" || kind == "suggest" {
					var pending bool
					r, detail, pending = recommendationData(r)
					if r == nil || (kind == "incoming") != pending {
						continue
					}
				}
				id := model.ID(field(r, "userId", "uid", "fid", "id"))
				if kind == "invites" {
					id = model.ID(field(r, "groupId", "grid", "id"))
				}
				add(id, field(r, "displayName", "dName", "zaloName", "groupName", "name"), detail)
			}
		}, err
	})
}

// peerOptions is retired in favor of the Zalo PC 400px Peer Profile modal.
func peerOptions(i int) {
	dismissSheet()
	openPeerProfile(i)
}

func joinLink() {
	form("Tham gia nhóm", "https://zalo.me/g/…", "", "Xem nhóm", directoryMenu, func(raw string) {
		link, err := validateGroupInviteLink(raw)
		if err != nil {
			sheet.status = "Liên kết nhóm không hợp lệ"
			return
		}
		d := sheet
		d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
			info, err := previewGroupByLink(ctx, c, link)
			if err != nil {
				if msg := groupErrorMessage(err); msg != "" {
					return func() { d.status = msg }, nil
				}
				return nil, err
			}
			kind := "Nhóm"
			if isCommunityGroup(info) {
				kind = "Cộng đồng"
			}
			extra := ""
			if info.Setting.JoinAppr != 0 {
				extra = "\nNhóm bật chế độ phê duyệt thành viên mới."
			}
			return func() {
				confirm("Tham gia nhóm", fmt.Sprintf("%s (%s · %d thành viên)\n%s%s", info.Name, kind, groupMemberCount(info), link, extra), func() {
					if sheet != d {
						return
					}
					d.async(true, func(ctx context.Context, c *zalo.Client) (func(), error) {
						res, err := joinGroupByLinkChecked(ctx, c, link, info)
						if err != nil {
							if msg := groupErrorMessage(err); msg != "" {
								return func() { d.status = msg }, nil
							}
							return nil, err
						}
						return func() {
							dismissSheet()
							if res.PendingApproval {
								notice("Đã gửi yêu cầu tham gia, chờ quản trị viên duyệt")
							} else if validID(res.GroupID) {
								showConversation(res.GroupID, res.GroupName, info.TotalMember, info.Avatar)
								notice("Đã tham gia nhóm")
							} else {
								notice("Đã gửi yêu cầu tham gia nhóm")
							}
						}, nil
					})
				})
			}, nil
		})
	})
}

func groupOptions(i int) {
	r, name := groups.rows[i], people[i].name
	if r.Direct {
		peerOptions(i)
		return
	}
	d := newSheet("Quản lý nhóm", nil)
	d.add("icon-outline-member", "Thành viên", name, func() { manageRoster(i) })
	d.add("outline-add-member", "Thêm thành viên", "", func() {
		if online != nil {
			addGroupMembers(i)
			return
		}
		dismissSheet()
		openSocial("invite", i)
	})
	d.add("edit-name", "Đổi tên nhóm", "", func() { dismissSheet(); openSocial("rename", i) })
	d.add("outline-poll", "Bình chọn", "", func() { pollList(i) })
	d.add("outline-settings", "Quyền của thành viên", "", func() { groupSettings(i) })
	d.add("outline-tag", "Phân loại", "", func() { labelMenu(i) })
	if online == nil {
		return
	}
	d.add("chatbar-photo", "Đổi ảnh nhóm", "", func() { changeAvatar(i) })
	d.add("icon-outline-admin", "Trưởng & phó nhóm", "", func() { ownerAdminPanel(i) })
	d.add("outline-add-new-contact", "Duyệt thành viên", "", func() { reviewMembers(i, false) })
	d.add("icon-outline-block", "Thành viên bị chặn", "", func() { reviewMembers(i, true) })
	d.add("icon-outline-link", "Liên kết tham gia nhóm", "", func() { inviteLink(i) })
	d.add("Community_16_Filled", "Nâng cấp lên cộng đồng", "", func() { communityUpgrade(i) })
	d.add("BlockSharing_24_Line", "Quyền riêng tư & chặn chia sẻ", "", func() { threadPrivacy(i) })
	leaveLabel := "Rời nhóm"
	if r.IsCommunity {
		leaveLabel = "Rời cộng đồng"
	}
	d.remove(leaveLabel, func() { beginGroupDeparture(r.ID) })
}

func inviteLink(i int) {
	row := groups.rows[i]
	id, name := row.ID, people[i].name
	d := newSheet("Liên kết tham gia nhóm", func() { groupOptions(i) })
	again := func() { inviteLink(i) }
	d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
		g, gErr := c.Group.GetInfo(ctx, id)
		l, lErr := c.Group.GetLinkDetail(ctx, id)
		if gErr != nil && lErr != nil {
			return nil, lErr
		}
		role := resolveGroupRole(g, c.SelfID())
		active, expired := linkIsActive(l, time.Now().UnixMilli())
		return func() {
			stateText := "Đang tắt"
			if active {
				stateText = "Đang bật · " + l.Link
			} else if expired {
				stateText = "Liên kết đã hết hạn. Tạo liên kết mới để tiếp tục dùng."
			}
			if role.isAdmin() {
				toggleLabel := "Bật"
				if active {
					toggleLabel = "Tắt"
				}
				d.add("icon-outline-link", "Cho phép dùng link tham gia nhóm", stateText, func() {
					detail := name + "\n" + toggleLabel + " liên kết tham gia nhóm."
					if active {
						detail = name + "\nLiên kết hiện tại sẽ không còn dùng để tham gia nhóm."
					}
					groupWriteAction(d, toggleLabel+" link tham gia nhóm", detail, func(ctx context.Context, c *zalo.Client) error {
						_, err := toggleGroupLink(ctx, c, id, !active)
						return err
					}, again)
				})
			} else {
				d.add("icon-outline-link", "Cho phép dùng link tham gia nhóm", stateText, nil)
				d.status = "Chỉ trưởng/phó nhóm có thể bật, tắt hoặc đổi liên kết nhóm."
			}
			if active && l != nil && l.Link != "" {
				d.add("icon-outline-share", "Chia sẻ liên kết", l.Link, func() {
					openGroupLinkShare(row, l.Link, func() {
						if slot := callSlot(id); slot >= 0 {
							inviteLink(slot)
						}
					})
				})
				d.add("outline-copy", "Sao chép liên kết", l.Link, func() {
					copyText(l.Link)
					notice("Đã sao chép liên kết nhóm")
				})
			}
			if role.isAdmin() {
				d.add("icon-outline-sync", "Tạo liên kết mới", "Liên kết cũ sẽ hết hiệu lực", func() {
					groupWriteAction(d, "Đổi liên kết nhóm", name+"\nLiên kết cũ sẽ hết hiệu lực.", func(ctx context.Context, c *zalo.Client) error {
						_, err := resetGroupLinkChecked(ctx, c, id)
						return err
					}, again)
				})
				if active {
					d.remove("Vô hiệu hóa liên kết", func() {
						groupWriteAction(d, "Vô hiệu hóa liên kết", name, func(ctx context.Context, c *zalo.Client) error {
							_, err := toggleGroupLink(ctx, c, id, false)
							return err
						}, again)
					})
				}
			}
		}, nil
	})
}

type blockedMembersPage struct {
	Items   []personChoice
	Page    int
	HasMore bool
	Total   int
}

func fetchBlockedMembersPage(ctx context.Context, c *zalo.Client, gid model.ID, page, count int) (*blockedMembersPage, error) {
	if page <= 0 {
		page = 1
	}
	if count <= 0 {
		count = blockedPageSize
	}
	if _, err := adminInfo(ctx, c, gid, false); err != nil {
		return nil, err
	}
	raw, err := c.Group.ListBlockedMembers(ctx, gid, page, count)
	if err != nil {
		return nil, err
	}
	entries := objects(raw, "blocked_members", "blockUsers", "blockedMems", "blockedUsers", "blockMems", "blockedMembers", "members", "users", "items", "list", "uids")
	out := &blockedMembersPage{Page: page}
	if meta := boardObject(decodeObject(raw)); meta != nil {
		if total := int(boardNumber(meta, "total", boardNumber(meta, "totalCount", -1))); total >= 0 {
			out.Total = total
		}
		if rawMore, ok := meta["has_more"]; ok {
			out.HasMore = cloudFlag(rawMore)
		} else if rawMore, ok := meta["hasMore"]; ok {
			out.HasMore = cloudFlag(rawMore)
		} else if rawMore, ok := meta["more"]; ok {
			out.HasMore = cloudFlag(rawMore)
		}
	}
	seen := make(map[model.ID]bool, len(entries))
	for _, r := range entries {
		uid := model.ID(field(r, "uid", "userId", "id", "memberId"))
		if !validID(uid) || uid == c.SelfID() || seen[uid] {
			continue
		}
		seen[uid] = true
		who := field(r, "displayName", "dName", "dpn", "zaloName", "name")
		av := normalizeTrustedAvatarURL(field(r, "avatar", "avt", "avatar_120", "avatar_25", "avatarUrl", "fullAvt"))
		missing := av == ""
		if who == "" {
			who = "Thành viên " + uid.String()
			missing = true
		}
		out.Items = append(out.Items, personChoice{
			id:      uid,
			slot:    -1,
			name:    who,
			avatar:  av,
			role:    "Đã bị chặn",
			missing: missing,
		})
	}
	if !out.HasMore && len(entries) >= count {
		out.HasMore = true
	}
	if out.Total == 0 {
		out.Total = len(out.Items)
	}
	_, _ = hydrateMissingMembers(ctx, c, out.Items, 0, len(out.Items))
	return out, nil
}

func fetchPendingMembers(ctx context.Context, c *zalo.Client, gid model.ID) ([]personChoice, error) {
	if _, err := adminInfo(ctx, c, gid, false); err != nil {
		return nil, err
	}
	raw, err := c.Group.ListPendingMembers(ctx, gid)
	if err != nil {
		return nil, err
	}
	entries := objects(raw, "pendingMembers", "pendingMems", "pendingUsers", "pendingMemberList", "members", "users", "items", "list", "uids")
	var list []personChoice
	seen := make(map[model.ID]bool, len(entries))
	for _, r := range entries {
		uid := model.ID(field(r, "uid", "userId", "id", "memberId"))
		if !validID(uid) || uid == c.SelfID() || seen[uid] {
			continue
		}
		seen[uid] = true
		who := field(r, "displayName", "dName", "dpn", "zaloName", "name")
		av := normalizeTrustedAvatarURL(field(r, "avatar", "avt", "avatar_120", "avatar_25", "avatarUrl", "fullAvt"))
		missing := av == ""
		if who == "" {
			who = "Thành viên " + uid.String()
			missing = true
		}
		detail := field(r, "message", "msg")
		if inviter := boardObject(r["user_submit"]); inviter != nil {
			if by := field(inviter, "dpn", "dName", "displayName", "name"); by != "" {
				if detail != "" {
					detail = "Mời bởi " + by + " · " + detail
				} else {
					detail = "Mời bởi " + by
				}
			}
		}
		list = append(list, personChoice{
			id:      uid,
			slot:    -1,
			name:    who,
			avatar:  av,
			role:    detail,
			missing: missing,
		})
	}
	_, _ = hydrateMissingMembers(ctx, c, list, 0, len(list))
	return list, nil
}

func reviewMembers(i int, blocked bool) { reviewMemberPage(i, blocked, 1) }

func reviewMemberPage(i int, blocked bool, page int) {
	id, name := groups.rows[i].ID, people[i].name
	title := "Duyệt thành viên"
	if blocked {
		title = fmt.Sprintf("Thành viên bị chặn · Trang %d", max(1, page))
	}
	d := newSheet(title, func() { groupOptions(i) })
	reload := func() { reviewMemberPage(i, blocked, page) }
	d.hint, d.search = "Tìm theo tên", true
	d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
		if blocked {
			bp, err := fetchBlockedMembersPage(ctx, c, id, page, blockedPageSize)
			if err != nil {
				if msg := groupErrorMessage(err); msg != "" {
					return func() { d.status = msg }, nil
				}
				return nil, err
			}
			return func() {
				if bp.Total > 0 {
					d.title = fmt.Sprintf("Thành viên bị chặn (%d) · Trang %d", bp.Total, bp.Page)
				}
				d.add("icon-outline-block", "Thêm vào danh sách chặn", "Chọn thành viên từ danh sách nhóm", func() {
					openBlockCandidates(i, reload)
				})
				if len(bp.Items) > 0 {
					d.add("icon-outline-member", "Chọn nhiều để bỏ chặn", fmt.Sprintf("%d thành viên trên trang này", len(bp.Items)), func() {
						batchMembers(i, bp.Items, "blocklist", reload)
					})
				}
				if bp.Page > 1 {
					d.add("caret-up", "Trang trước", fmt.Sprintf("Trang %d", bp.Page-1), func() { reviewMemberPage(i, true, bp.Page-1) })
				}
				for _, m := range bp.Items {
					member := m
					img := ""
					if avatarURL(member.avatar) {
						img = member.avatar
					}
					d.rows = append(d.rows, sheetRow{
						title:  member.name,
						detail: member.role,
						icon:   "tab-contact",
						image:  img,
						pick: func() {
							x := newSheet(member.name, reload)
							x.add("icon-outline-member", "Bỏ chặn", name, func() {
								groupWriteAction(x, "Bỏ chặn", member.name+" · "+name, func(ctx context.Context, c *zalo.Client) error {
									if _, err := adminInfo(ctx, c, id, false); err != nil {
										return err
									}
									return c.Group.RemoveBlockedMembers(ctx, id, []model.ID{member.id})
								}, reload)
							})
						},
					})
				}
				if len(bp.Items) == 0 {
					d.status = "Không có thành viên bị chặn"
				}
				if bp.HasMore {
					d.add("caret-down", "Trang sau", fmt.Sprintf("Trang %d", bp.Page+1), func() { reviewMemberPage(i, true, bp.Page+1) })
				}
			}, nil
		}

		list, err := fetchPendingMembers(ctx, c, id)
		if err != nil {
			if msg := groupErrorMessage(err); msg != "" {
				return func() { d.status = msg }, nil
			}
			return nil, err
		}
		return func() {
			if len(list) > 0 {
				d.title = fmt.Sprintf("Duyệt thành viên (%d)", len(list))
				d.add("icon-outline-member", "Chọn nhiều thành viên", "Duyệt hoặc từ chối nhiều yêu cầu", func() {
					batchMembers(i, list, "pending", reload)
				})
			}
			for _, m := range list {
				member := m
				img := ""
				if avatarURL(member.avatar) {
					img = member.avatar
				}
				d.rows = append(d.rows, sheetRow{
					title:  member.name,
					detail: member.role,
					icon:   "tab-contact",
					image:  img,
					pick: func() {
						x := newSheet(member.name, reload)
						for j, label := range []string{"Đồng ý", "Từ chối"} {
							approve := j == 0
							actionLabel := label
							run := func() {
								groupWriteAction(x, actionLabel, member.name+" · "+name, func(ctx context.Context, c *zalo.Client) error {
									if _, err := adminInfo(ctx, c, id, false); err != nil {
										return err
									}
									return c.Group.ReviewPendingMembers(ctx, id, []model.ID{member.id}, approve)
								}, reload)
							}
							if approve {
								x.add("icon-outline-member", actionLabel, name, run)
							} else {
								x.remove(actionLabel, run)
							}
						}
					},
				})
			}
			if len(list) == 0 {
				d.status = "Không có yêu cầu chờ duyệt"
			}
		}, nil
	})
}

func openBlockCandidates(i int, back func()) {
	gid, name := groups.rows[i].ID, people[i].name
	d := newSheet("Thêm vào danh sách chặn · "+name, back)
	var peers []personChoice
	for j, r := range groups.rows {
		if r.Direct {
			peers = append(peers, personChoice{slot: j, id: model.ID(strings.TrimPrefix(r.ID.String(), "u")), name: people[j].name, avatar: r.Avatar})
		}
	}
	d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
		g, err := adminInfo(ctx, c, gid, false)
		if err != nil {
			if msg := groupErrorMessage(err); msg != "" {
				return func() { d.status = msg }, nil
			}
			return nil, err
		}
		candidates := eligibleMembers(g, c.SelfID(), peers)
		_, _ = hydrateMissingMembers(ctx, c, candidates, 0, min(len(candidates), rosterPageSize))
		return func() {
			if len(candidates) == 0 {
				d.status = "Không có thành viên nào để chặn"
				return
			}
			chooseMany("Chặn tham gia nhóm", candidates, nil, back, func(chosen []personChoice) {
				_, names := selectionSummary(chosen)
				x := sheet
				confirm("Chặn tham gia nhóm", fmt.Sprintf("%s · %d người%s", name, len(chosen), names), func() {
					if sheet != x {
						return
					}
					x.async(true, func(ctx context.Context, c *zalo.Client) (func(), error) {
						report, err := executeGroupBatch(ctx, c, gid, name, batchBlock, chosen)
						if err != nil {
							if msg := groupErrorMessage(err); msg != "" {
								return func() { x.status = msg }, nil
							}
							return nil, err
						}
						return func() { showBatchReport(report, back) }, nil
					})
				})
			})
		}, nil
	})
}

type rosterViewState struct {
	group  *model.GroupInfo
	all    []personChoice
	self   model.ID
	hidden bool
	query  string
}

func manageRoster(i int) {
	id := groups.rows[i].ID
	if local != nil {
		d := newSheet("Quản lý thành viên", func() { groupOptions(i) })
		d.hint, d.search = "Tìm thành viên", true
		renderSampleRoster(i, d, local.roster(i))
		return
	}
	var peers []personChoice
	for j, r := range groups.rows {
		if r.Direct {
			peers = append(peers, personChoice{slot: j, id: model.ID(strings.TrimPrefix(r.ID.String(), "u")), name: people[j].name, avatar: r.Avatar})
		}
	}
	d := newSheet("Quản lý thành viên", func() { groupOptions(i) })
	d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
		g, e := c.Group.GetInfo(ctx, id)
		if e != nil {
			return nil, e
		}
		if g == nil || g.GroupID.StripGroupPrefix() != id.StripGroupPrefix() {
			return nil, errGroupIdentity
		}
		me := c.SelfID()
		list, hidden := visibleGroupRoster(g, me, peers)
		st := &rosterViewState{group: g, all: list, self: me, hidden: hidden}
		return func() {
			groups.store.DescribeWithAvatar(id, g.Name, g.TotalMember, g.Avatar)
			renderRosterPage(i, st, 1)
		}, nil
	})
}

func renderSampleRoster(i int, d *deskSheet, list []personChoice) {
	for _, v := range list {
		member := v
		if member.id == "self" {
			d.add("tab-contact", member.name, "Bạn", nil)
			continue
		}
		d.add("tab-contact", member.name, member.role, func() {
			x := newSheet(member.name, func() { manageRoster(i) })
			if member.slot >= 0 {
				x.add("tab-msg-act", "Nhắn tin", "", func() {
					dismissSheet()
					focusConversation(member.slot)
				})
			}
			if member.role == "Trưởng nhóm" || member.slot < 0 {
				return
			}
			action := func(act, label string) {
				x.add("icon-outline-member", label, people[i].name, func() {
					detail := member.name + " · " + people[i].name
					confirm(label, detail, func() {
						if sampleRole(i, member, act) {
							manageRoster(i)
						}
					})
				})
			}
			if member.role == "Phó nhóm" {
				action("demote", "Gỡ quyền phó nhóm")
			} else {
				action("promote", "Bổ nhiệm phó nhóm")
			}
			action("kick", "Xóa khỏi nhóm")
		})
	}
}

func renderRosterPage(i int, st *rosterViewState, page int) {
	id := groups.rows[i].ID
	g := st.group
	me := st.self
	role := resolveGroupRole(g, me)
	owner, admin := role.isOwner(), role.isAdmin()

	filtered := filterRosterMembers(st.all, st.query)
	pageItems, curPage, totalPages := sliceRosterPage(filtered, page, rosterPageSize)
	title := fmt.Sprintf("Thành viên (%d)", max(len(st.all), g.TotalMember))
	if totalPages > 1 {
		title = fmt.Sprintf("Thành viên (%d) · Trang %d/%d", len(filtered), curPage, totalPages)
	}
	if st.query != "" {
		title = fmt.Sprintf("Tìm “%s” (%d) · Trang %d/%d", st.query, len(filtered), curPage, totalPages)
	}
	d := newSheet(title, func() { groupOptions(i) })
	d.hint, d.search = "Lọc nhanh trang này", true

	populate := func(items []personChoice) {
		if st.hidden {
			d.status = "Danh sách thành viên đang được ẩn bởi quản trị viên."
		}
		if len(st.all) > rosterPageSize || st.query != "" {
			searchDetail := "Tìm theo tên hoặc UID trên toàn bộ danh sách"
			if st.query != "" {
				searchDetail = "Đang lọc: " + st.query + " · Bấm để đổi hoặc xóa bộ lọc"
			}
			d.add("outline-search", "Tìm trong toàn bộ thành viên", searchDetail, func() {
				form("Tìm thành viên", "Nhập tên hoặc UID (để trống để xem tất cả)", st.query, "Tìm", func() { renderRosterPage(i, st, curPage) }, func(q string) {
					st.query = strings.TrimSpace(q)
					renderRosterPage(i, st, 1)
				})
			})
		}
		if admin {
			if candidates := eligibleMembers(g, me, st.all); len(candidates) > 0 {
				d.add("icon-outline-member", "Chọn nhiều thành viên", "Xóa hoặc chặn tham gia nhóm", func() {
					batchMembers(i, candidates, "roster", func() { manageRoster(i) })
				})
			}
		}
		if owner {
			d.add("icon-outline-admin", "Trưởng & phó nhóm", "Bổ nhiệm phó nhóm hoặc chuyển quyền trưởng nhóm", func() {
				ownerAdminPanel(i)
			})
			if g.Name != "" {
				d.remove("Giải tán nhóm", func() { disbandGroup(i, id, g.Name) })
			}
		}
		if curPage > 1 {
			d.add("caret-up", "Trang trước", fmt.Sprintf("Trang %d / %d", curPage-1, totalPages), func() { renderRosterPage(i, st, curPage-1) })
		}
		for _, v := range items {
			member := v
			img := ""
			if avatarURL(member.avatar) {
				img = member.avatar
			}
			icon := "tab-contact"
			if member.role == "Trưởng nhóm" {
				icon = "crown"
			} else if member.role == "Phó nhóm" {
				icon = "icon-outline-admin"
			}
			if member.id == me {
				detail := "Bạn"
				if member.role != "" {
					detail = member.role + " · Bạn"
				}
				d.rows = append(d.rows, sheetRow{title: member.name, detail: detail, icon: icon, image: img})
				continue
			}
			detail := member.role
			if detail == "" && member.slot < 0 {
				detail = "Thành viên"
			}
			d.rows = append(d.rows, sheetRow{
				title:  member.name,
				detail: detail,
				icon:   icon,
				image:  img,
				pick: func() {
					x := newSheet(member.name, func() { renderRosterPage(i, st, curPage) })
					x.add("User_24_Line", "Xem thông tin cá nhân", "", func() {
						dismissSheet()
						if member.slot >= 0 {
							openPeerProfile(member.slot)
						} else {
							openProfileByUser(&model.UserProfile{
								UID:         member.id,
								DisplayName: member.name,
								ZaloName:    member.name,
								Avatar:      member.avatar,
							}, "")
						}
					})
					x.add("tab-msg-act", "Nhắn tin", "", func() {
						dismissSheet()
						if member.slot >= 0 {
							focusConversation(member.slot)
						} else {
							// Open direct chat window without marking non-friend as friend.
							showConversation("u"+member.id, member.name, 0, member.avatar)
						}
					})
					if !canManageGroupTarget(g, me, member.id) {
						return
					}
					action := func(act, label string, danger bool) {
						run := func() {
							detail := member.name + " · " + people[i].name
							groupWriteAction(x, label, detail, func(ctx context.Context, c *zalo.Client) error {
								return memberWrite(ctx, c, id, member.id, act)
							}, func() { manageRoster(i) })
						}
						if danger {
							x.remove(label, run)
						} else {
							x.add("icon-outline-admin", label, people[i].name, run)
						}
					}
					if owner {
						if member.role == "Phó nhóm" {
							action("demote", "Gỡ quyền phó nhóm", false)
						} else {
							action("promote", "Bổ nhiệm phó nhóm", false)
						}
						action("owner", "Chuyển quyền trưởng nhóm", false)
					}
					action("kick", "Xóa khỏi nhóm", true)
					action("block", "Chặn tham gia nhóm", true)
				},
			})
		}
		if curPage < totalPages {
			d.add("caret-down", "Trang sau", fmt.Sprintf("Trang %d / %d", curPage+1, totalPages), func() { renderRosterPage(i, st, curPage+1) })
		}
	}

	needsHydrate := slices.ContainsFunc(pageItems, func(p personChoice) bool { return p.missing || (p.avatar == "" && p.slot < 0) })
	if !needsHydrate || online == nil || online.c == nil {
		populate(pageItems)
		return
	}
	// Copy slice for async hydration without mutating UI thread state directly;
	// non-friends are hydrated ONLY in memory for this sheet, never added to friend list.
	batchCopy := slices.Clone(pageItems)
	memVer := extractGroupMemVerMap(g)
	d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
		_, _ = hydrateMissingMembersWithVersions(ctx, c, batchCopy, 0, len(batchCopy), memVer)
		byID := make(map[model.ID]personChoice, len(batchCopy))
		for _, p := range batchCopy {
			byID[p.id] = p
		}
		return func() {
			for k := range st.all {
				if v, ok := byID[st.all[k].id]; ok {
					st.all[k].name = v.name
					st.all[k].avatar = v.avatar
					st.all[k].missing = v.missing
				}
			}
			populate(batchCopy)
		}, nil
	})
}

func memberWrite(ctx context.Context, c *zalo.Client, g, u model.ID, act string) error {
	if c == nil || c.Group == nil || !validID(u) || u == c.SelfID() || !validID(model.ID(g.StripGroupPrefix())) {
		return errInvalidGroupTarget
	}
	switch act {
	case "promote":
		return addDeputyChecked(ctx, c, g, u)
	case "demote":
		return removeDeputyChecked(ctx, c, g, u)
	case "owner":
		return transferGroupOwner(ctx, c, g, u, "")
	case "kick", "block":
		info, err := adminInfo(ctx, c, g, false)
		if err != nil {
			return err
		}
		if !canManageGroupTarget(info, c.SelfID(), u) {
			return errGroupAdminRequired
		}
		if !groupMemberSet(info)[u] {
			return errStaleMemberTarget
		}
		ids := []model.ID{u}
		if act == "kick" {
			return c.Group.Kick(ctx, g, ids)
		}
		return c.Group.AddBlockedMembers(ctx, g, ids)
	}
	return errors.New("invalid member action")
}

func sampleRole(i int, p personChoice, act string) bool {
	key := fmt.Sprintf("admin/%d/%s", i, p.id)
	if p.slot < 0 {
		return false
	}
	if act == "promote" || act == "demote" {
		return local.exec("INSERT OR REPLACE INTO prefs(key,value) VALUES(?,?)", key, strconv.FormatBool(act == "promote"))
	}
	if act != "kick" {
		return false
	}
	tx, e := local.Begin()
	if e != nil {
		return false
	}
	defer tx.Rollback()
	r, e := tx.Exec("DELETE FROM thread_members WHERE cid=? AND uid=?", i, p.slot)
	if e != nil {
		return false
	}
	if n, _ := r.RowsAffected(); n != 1 {
		return false
	}
	if _, e = tx.Exec("UPDATE threads SET members=max(members-1,1) WHERE id=?", i); e != nil {
		return false
	}
	if _, e = tx.Exec("DELETE FROM prefs WHERE key=?", key); e != nil {
		return false
	}
	if tx.Commit() != nil {
		return false
	}
	local.reload()
	return true
}

func groupSettings(i int) {
	id := groups.rows[i].ID
	name := people[i].name
	d := newSheet("Quyền của thành viên", func() { groupOptions(i) })
	back := func() { groupSettings(i) }
	key := "settings/" + id.String()

	show := func(s model.GroupSetting, editable bool, isCommunity bool, isE2EE bool, linkDetail *model.GroupLink, blockShareKnown bool, blockShareOn bool, pendingCount int) {
		entries := groupSettingEntries(&s)
		if !editable {
			d.status = "Tính năng chỉ dành cho quản trị viên"
		}
		for _, item := range entries {
			v := item
			if v.key == "lockSendMsg" && !adminChatRestrictionEnabled() {
				continue
			}
			state := v.stateLabel()
			rowEditable := editable
			if v.key == "lockViewMember" && !isCommunity && online != nil {
				rowEditable = false
				state = "Chỉ áp dụng cho cộng đồng"
			}
			if v.key == "enableMsgHistory" && isE2EE {
				rowEditable = false
				state = "Không hỗ trợ trên nhóm E2EE"
			}
			var pick func()
			if rowEditable {
				if v.isDuration {
					pick = func() {
						x := newSheet(v.label, back)
						for _, opt := range banDurationChoices {
							choice := opt
							mark := ""
							if *v.flag == choice.seconds {
								mark = "Đã chọn"
							}
							x.add("outline-clock", choice.label, mark, func() {
								confirm("Cập nhật thời hạn", name+"\n"+v.label+": "+choice.label, func() {
									if sheet != x {
										return
									}
									nextSetting := s
									nextSetting.BanDuration = choice.seconds
									if local != nil {
										b, _ := json.Marshal(nextSetting)
										local.savePref(key, string(b))
										back()
										return
									}
									x.async(true, func(ctx context.Context, c *zalo.Client) (func(), error) {
										if _, err := updateGroupSettingChecked(ctx, c, id, s, nextSetting); err != nil {
											if msg := groupErrorMessage(err); msg != "" {
												return func() { x.status = msg }, nil
											}
											return nil, err
										}
										return back, nil
									})
								})
							})
						}
					}
				} else {
					pick = func() {
						confirmTitle := v.toggleConfirmTitle()
						confirmBody := name + "\n" + v.label
						if v.key == "joinAppr" && *v.flag != 0 && pendingCount > 0 {
							confirmTitle = "Tắt tính năng phê duyệt"
							confirmBody = fmt.Sprintf("Toàn bộ %d yêu cầu tham gia hiện tại sẽ bị xóa. Bạn có muốn tiếp tục?", pendingCount)
						}
						confirm(confirmTitle, confirmBody, func() {
							if sheet != d {
								return
							}
							orig := *v.flag
							*v.flag = boolInt(orig == 0)
							nextSetting := s
							*v.flag = orig
							if local != nil {
								b, _ := json.Marshal(nextSetting)
								local.savePref(key, string(b))
								back()
								return
							}
							d.async(true, func(ctx context.Context, c *zalo.Client) (func(), error) {
								if _, err := updateGroupSettingChecked(ctx, c, id, s, nextSetting); err != nil {
									if msg := groupErrorMessage(err); msg != "" {
										return func() { d.status = msg }, nil
									}
									return nil, err
								}
								return back, nil
							})
						})
					}
				}
			}
			d.add("outline-settings", v.label, state, pick)
		}

		if online != nil {
			linkState := "Đang tắt"
			if active, expired := linkIsActive(linkDetail, time.Now().UnixMilli()); active {
				linkState = "Bật · " + linkDetail.Link
			} else if expired {
				linkState = "Đã hết hạn"
			}
			d.add("icon-outline-link", "Cho phép dùng link tham gia nhóm", linkState, func() { inviteLink(i) })

			shareState := "Chưa rõ"
			if isCommunity {
				shareState = "Không hỗ trợ trên cộng đồng"
			} else if blockShareKnown {
				if blockShareOn {
					shareState = "Đang chặn chia sẻ"
				} else {
					shareState = "Cho phép chia sẻ"
				}
			}
			var sharePick func()
			if editable && !isCommunity {
				nextBlock := !blockShareOn
				actionLabel := "Chặn chia sẻ tin nhắn"
				if !nextBlock {
					actionLabel = "Cho phép chia sẻ tin nhắn"
				}
				sharePick = func() {
					groupWriteAction(d, actionLabel, name, func(ctx context.Context, c *zalo.Client) error {
						return updateGroupBlockShareChecked(ctx, c, id, nextBlock)
					}, back)
				}
			}
			d.add("BlockSharing_24_Line", "Chặn chia sẻ tin nhắn", shareState, sharePick)
		}
	}

	if local != nil {
		var s model.GroupSetting
		_ = json.Unmarshal([]byte(local.pref(key)), &s)
		show(s, true, false, false, nil, false, false, 0)
		return
	}
	d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
		g, e := c.Group.GetInfo(ctx, id)
		if e != nil {
			return nil, e
		}
		var wire struct{ Setting *model.GroupSetting }
		if g == nil || g.GroupID.StripGroupPrefix() != id.StripGroupPrefix() || json.Unmarshal(g.Raw, &wire) != nil || wire.Setting == nil {
			return nil, errors.New("no group settings")
		}
		role := resolveGroupRole(g, c.SelfID())
		editable := role.isAdmin()
		isComm := isCommunityGroup(g)
		isE2EE := isGroupE2EEEnabled(g)
		linkDetail, _ := c.Group.GetLinkDetail(ctx, id)
		var shareKnown, shareOn bool
		if rawShare, sErr := c.Conv.GetBlockSharing(ctx); sErr == nil {
			if v, ok := privacySetting(rawShare, model.ID(id.StripGroupPrefix()), true, "isEnabled"); ok {
				shareKnown, shareOn = true, v != 0
			}
		}
		pendingCount := 0
		if editable && g.Setting.JoinAppr != 0 {
			if n, pErr := countPendingApprovals(ctx, c, id); pErr == nil {
				pendingCount = n
			}
		}
		return func() {
			publishPanelGroupPolicy(id, g)
			if shareKnown {
				setBlockSharingPolicy(id, shareOn)
			}
			show(g.Setting, editable, isComm, isE2EE, linkDetail, shareKnown, shareOn, pendingCount)
		}, nil
	})
}
