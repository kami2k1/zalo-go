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
	"unicode/utf8"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
)

const (
	groupTypeNormal          = 1
	groupTypeCommunity       = 2
	communityMemberThreshold = 100
	maxMemberMentionAll      = 99
	maxGroupNameRunes        = 50
	forbiddenGroupNameChars  = "`|!@#%*^$"
	rosterPageSize           = 50
	memberHydrateBatchMax    = 32
	blockedPageSize          = 50
)

var (
	errGroupIdentity               = errors.New("missing group identity")
	errGroupAdminRequired          = errors.New("not a group administrator")
	errGroupOwnerRequired          = errors.New("group owner required")
	errGroupMemberRequired         = errors.New("not a group member")
	errGroupSettingsChanged        = errors.New("settings changed")
	errStaleMemberTarget           = errors.New("membership or permissions changed")
	errOwnerMustTransfer           = errors.New("owner must transfer leader before leaving")
	errDisbandNameMismatch         = errors.New("group name mismatch")
	errGroupNameChanged            = errors.New("group name changed")
	errGroupNameTooLong            = errors.New("group name exceeds 50 characters")
	errGroupNameForbiddenChar      = errors.New("group name contains forbidden characters")
	errCommunityAlready            = errors.New("already a community")
	errCommunityQuotaExhausted     = errors.New("community quota reached")
	errCommunityUpgradeBlocked     = errors.New("community upgrade not eligible")
	errCommunityHasBot             = errors.New("group contains zalo bot")
	errInvalidInviteLink           = errors.New("invalid group invite link")
	errInvalidGroupTarget          = errors.New("invalid target")
	errInvalidGroupMembers         = errors.New("invalid group members")
	errCommunityNoBlockShare       = errors.New("community does not support block sharing")
	errLockViewMemberCommunityOnly = errors.New("lockViewMember is only available for communities")
	errE2EEHistoryUnsupported      = errors.New("message history is disabled for e2ee groups")
	errBotTargetForbidden          = errors.New("cannot appoint or transfer ownership to a bot")
)

// Optional runtime hook populated by E2EE router when active.
var groupE2EEStatusCheck func(model.ID) bool

type groupAdminRole int

const (
	groupAdminRoleNone groupAdminRole = iota
	groupAdminRoleMember
	groupAdminRoleDeputy
	groupAdminRoleLeader
)

func (r groupAdminRole) isAdmin() bool { return r == groupAdminRoleLeader || r == groupAdminRoleDeputy }
func (r groupAdminRole) isOwner() bool { return r == groupAdminRoleLeader }
func (r groupAdminRole) label() string {
	switch r {
	case groupAdminRoleLeader:
		return "Trưởng nhóm"
	case groupAdminRoleDeputy:
		return "Phó nhóm"
	case groupAdminRoleMember:
		return "Thành viên"
	default:
		return ""
	}
}

// Upstream Zalo PC (pretty.js:163648-163654): a group is a Community when
// type === 2 OR totalMember > 100 (grouptype_threshold).
func isCommunityGroup(g *model.GroupInfo) bool {
	if g == nil {
		return false
	}
	if g.Type == groupTypeCommunity {
		return true
	}
	if len(g.Raw) > 0 {
		var raw struct {
			Type int `json:"type"`
		}
		if json.Unmarshal(decodeObject(g.Raw), &raw) == nil && raw.Type == groupTypeCommunity {
			return true
		}
	}
	return groupMemberCount(g) > communityMemberThreshold
}

// Upstream Zalo PC (pretty.js:184218, 131736): Communities and groups with
// > 99 members forbid @All mentions.
func canMentionAllInGroup(g *model.GroupInfo) bool {
	if g == nil {
		return false
	}
	return !isCommunityGroup(g) && groupMemberCount(g) <= maxMemberMentionAll
}

// Upstream Zalo PC (pretty.js:418645-418651): isZaloBotByInfo checks
// e.type > 0 && Number(e.type).toString(2).length >= 4 (i.e. type >= 8).
func isZaloBotType(typ int) bool {
	return typ >= 8
}

func groupMemberTypes(g *model.GroupInfo) map[model.ID]int {
	if g == nil || len(g.Raw) == 0 {
		return nil
	}
	type memberWire struct {
		ID     model.ID `json:"id"`
		UID    model.ID `json:"uid"`
		UserID model.ID `json:"userId"`
		Type   int      `json:"type"`
		IsBot  bool     `json:"isBot"`
	}
	var raw struct {
		CurrentMems []memberWire `json:"currentMems"`
		TopMember   []memberWire `json:"topMember"`
		Members     []memberWire `json:"members"`
	}
	if json.Unmarshal(decodeObject(g.Raw), &raw) != nil {
		return nil
	}
	out := make(map[model.ID]int)
	for _, list := range [][]memberWire{raw.CurrentMems, raw.TopMember, raw.Members} {
		for _, m := range list {
			id := m.ID
			if id == "" {
				id = m.UID
			}
			if id == "" {
				id = m.UserID
			}
			if !validID(id) {
				continue
			}
			typ := m.Type
			if m.IsBot && typ < 8 {
				typ = 8
			}
			if typ > out[id] {
				out[id] = typ
			}
		}
	}
	return out
}

func isZaloBotMember(g *model.GroupInfo, uid model.ID) bool {
	if g == nil || !validID(uid) {
		return false
	}
	return isZaloBotType(groupMemberTypes(g)[uid])
}

func groupHasZaloBot(g *model.GroupInfo) bool {
	for _, typ := range groupMemberTypes(g) {
		if isZaloBotType(typ) {
			return true
		}
	}
	return false
}

func isGroupE2EEEnabled(g *model.GroupInfo) bool {
	if g == nil {
		return false
	}
	if len(g.Raw) > 0 {
		if m := boardObject(decodeObject(g.Raw)); m != nil {
			if cloudFlag(m["isE2EE"]) || cloudFlag(m["isE2ee"]) || cloudFlag(m["e2ee"]) {
				return true
			}
		}
	}
	if groupE2EEStatusCheck != nil && validID(model.ID(g.GroupID.StripGroupPrefix())) {
		return groupE2EEStatusCheck(model.ID(g.GroupID.StripGroupPrefix()))
	}
	return false
}

// Upstream Zalo PC (pretty.js:124009-124190): Communities, groups with > 100
// members, and groups with lockViewMember === 1 automatically force silent leave.
func shouldAutoSilentLeave(g *model.GroupInfo) bool {
	if g == nil {
		return false
	}
	return isCommunityGroup(g) || groupMemberCount(g) > communityMemberThreshold || g.Setting.LockViewMember != 0
}

// Upstream Zalo PC group_config (pretty.js:339747-339757):
// max_group_name_length = 50, forbids `|~|!|@|#|%|*|^|$.
func validateGroupName(name string) error {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return nil
	}
	if utf8.RuneCountInString(trimmed) > maxGroupNameRunes {
		return errGroupNameTooLong
	}
	if strings.ContainsAny(trimmed, forbiddenGroupNameChars) {
		return errGroupNameForbiddenChar
	}
	return nil
}

func groupMemberSet(g *model.GroupInfo) map[model.ID]bool {
	set := make(map[model.ID]bool)
	if g == nil {
		return set
	}
	add := func(id model.ID) {
		if validID(id) {
			set[id] = true
		}
	}
	add(g.CreatorID)
	for _, id := range g.AdminIDs {
		add(id)
	}
	for _, id := range g.MemberIDs {
		add(id)
	}
	if len(g.Raw) > 0 {
		var raw struct {
			CurrentMems, TopMember, Members []rosterWireProfile
			MemVerList                      []string
			MemberVerMap                    map[string]json.RawMessage
		}
		if json.Unmarshal(decodeObject(g.Raw), &raw) == nil {
			for _, m := range raw.MemVerList {
				id, _, _ := strings.Cut(m, "_")
				add(model.ID(id))
			}
			for _, list := range [][]rosterWireProfile{raw.CurrentMems, raw.TopMember, raw.Members} {
				for _, p := range list {
					add(p.bestID())
				}
			}
			for id := range raw.MemberVerMap {
				add(model.ID(id))
			}
		}
	}
	return set
}

func resolveGroupRole(g *model.GroupInfo, uid model.ID) groupAdminRole {
	if g == nil || !validID(uid) || !validID(g.CreatorID) {
		return groupAdminRoleNone
	}
	if g.CreatorID == uid {
		return groupAdminRoleLeader
	}
	if slices.Contains(g.AdminIDs, uid) {
		return groupAdminRoleDeputy
	}
	if groupMemberSet(g)[uid] {
		return groupAdminRoleMember
	}
	return groupAdminRoleNone
}

func groupMemberCount(g *model.GroupInfo) int {
	if g == nil {
		return 0
	}
	n := len(groupMemberSet(g))
	if g.TotalMember > n {
		return g.TotalMember
	}
	return n
}

// Group posting restriction (re-notes/37): lockSendMsg blocks ordinary members,
// while leader and deputies can still post. Missing metadata leaves permission unknown.
func canPostInGroup(g *model.GroupInfo, self model.ID) (allowed bool, known bool) {
	if g == nil || !validID(self) || !validID(g.CreatorID) {
		return false, false
	}
	role := resolveGroupRole(g, self)
	if role == groupAdminRoleNone {
		return false, false
	}
	if g.Setting.LockSendMsg == 0 {
		return true, true
	}
	return role.isAdmin(), true
}

func canChangeGroupInfo(g *model.GroupInfo, self model.ID) bool {
	role := resolveGroupRole(g, self)
	if role == groupAdminRoleNone {
		return false
	}
	return g.Setting.BlockName == 0 || role.isAdmin()
}

func canAddGroupMembers(g *model.GroupInfo, self model.ID) bool {
	role := resolveGroupRole(g, self)
	if role == groupAdminRoleNone {
		return false
	}
	return g.Setting.AddMemberOnly == 0 || role.isAdmin()
}

func canPinInGroup(g *model.GroupInfo, self model.ID) bool {
	role := resolveGroupRole(g, self)
	if role == groupAdminRoleNone {
		return false
	}
	return g.Setting.SetTopicOnly == 0 || role.isAdmin()
}

func canCreateGroupPost(g *model.GroupInfo, self model.ID) bool {
	role := resolveGroupRole(g, self)
	if role == groupAdminRoleNone {
		return false
	}
	return g.Setting.LockCreatePost == 0 || role.isAdmin()
}

func canCreateGroupPoll(g *model.GroupInfo, self model.ID) bool {
	role := resolveGroupRole(g, self)
	if role == groupAdminRoleNone {
		return false
	}
	return g.Setting.LockCreatePoll == 0 || role.isAdmin()
}

func canViewGroupMembers(g *model.GroupInfo, self model.ID) bool {
	role := resolveGroupRole(g, self)
	if role == groupAdminRoleNone {
		return false
	}
	return g.Setting.LockViewMember == 0 || role.isAdmin()
}

func canManageGroupTarget(g *model.GroupInfo, self, target model.ID) bool {
	if g == nil || !validID(self) || !validID(target) || self == target || target == g.CreatorID {
		return false
	}
	role := resolveGroupRole(g, self)
	if !role.isAdmin() {
		return false
	}
	if !role.isOwner() && slices.Contains(g.AdminIDs, target) {
		return false
	}
	return true
}

func apiErrorCode(err error) int {
	var apiErr *zalo.APIError
	if errors.As(err, &apiErr) {
		return apiErr.ErrorCode
	}
	return 0
}

func groupCodeMessage(code int) string {
	switch code {
	case 119:
		return "Bị người dùng này chặn"
	case 161:
		return "Nhóm không tồn tại"
	case 162:
		return "Loại nhóm không hợp lệ"
	case 164:
		return "Bạn không còn là thành viên của nhóm này"
	case 166:
		return "Chỉ có trưởng/phó nhóm thực hiện được tính năng này."
	case 168, 171:
		return "Lỗi không xác định"
	case 170:
		return "Đã bị từ chối bởi người khác"
	case 172:
		return "Nhóm đã vượt quá số lượng thành viên cho phép"
	case 173:
		return "Có vài người đã vượt quá số nhóm cho phép, không đủ số người để tạo nhóm (tối thiểu là 3)"
	case 175:
		return "Tất cả những người này đã chặn bạn"
	case 177:
		return "Bạn đã vượt quá số nhóm cho phép"
	case 178:
		return "Đã được duyệt bởi người khác"
	case 181:
		return "Có vài người đã chặn bạn, không đủ số người để tạo nhóm (tối thiểu là 3)"
	case zalo.GroupJoinCodeLinkNotFound:
		return "Link tham gia không tồn tại."
	case zalo.GroupJoinCodeLinkExpired:
		return "Link tham gia đã hết hạn."
	case zalo.GroupJoinCodeWaitingApproval:
		return "Đã gửi yêu cầu tham gia nhóm. Vui lòng chờ trưởng/phó nhóm duyệt."
	case 254:
		return "Bạn không có quyền tạo nhóm vào lúc này"
	case zalo.GroupJoinCodeNoPermission:
		return "Bạn không có quyền tham gia nhóm vào lúc này."
	case zalo.GroupJoinCodeNoModifyPermission:
		return "Bạn không có quyền thực hiện thay đổi trong nhóm vào lúc này."
	case 280, 282, 284, 285, 286:
		return "Không thể thực hiện do giới hạn Tin nhắn tự xóa"
	case 281:
		return "Không thể thêm vì người này đã đạt giới hạn trò chuyện có Tin nhắn tự xóa"
	case 283:
		return "Tin nhắn tự xóa chỉ dành cho nhóm nhỏ. Tắt tính năng này để thêm thành viên mới"
	case 804:
		return "Nhóm đang khóa gửi tin nhắn đối với thành viên"
	case 830:
		return "Loại nhóm này không hỗ trợ tính năng Chặn chia sẻ"
	case 833:
		return "Không thể thêm vì người này đã đạt giới hạn trò chuyện có Chặn chia sẻ"
	case 33333:
		return "Nhóm có tài khoản bot nên tạm thời chưa thể nâng cấp lên cộng đồng. Xóa bot khỏi nhóm và thử lại."
	}
	return ""
}

func groupErrorMessage(err error) string {
	if err == nil {
		return ""
	}
	if code := apiErrorCode(err); code != 0 {
		var apiErr *zalo.APIError
		if errors.As(err, &apiErr) && len(apiErr.Data) > 0 {
			m := boardObject(decodeObject(apiErr.Data))
			if msg := field(m, "error_message_localize", "error_message", "message"); msg != "" {
				return msg
			}
		}
		if msg := groupCodeMessage(code); msg != "" {
			return fmt.Sprintf("%s (%d)", msg, code)
		}
		return fmt.Sprintf("Thao tác không thành công (%d)", code)
	}
	switch {
	case errors.Is(err, errGroupOwnerRequired):
		return "Chỉ trưởng nhóm mới có thể thực hiện tính năng này."
	case errors.Is(err, errGroupAdminRequired):
		return "Chỉ có trưởng/phó nhóm thực hiện được tính năng này."
	case errors.Is(err, errGroupMemberRequired):
		return "Bạn không phải là thành viên của nhóm này."
	case errors.Is(err, errGroupSettingsChanged):
		return "Cài đặt nhóm vừa thay đổi. Vui lòng tải lại trước khi thử tiếp."
	case errors.Is(err, errStaleMemberTarget):
		return "Danh sách thành viên hoặc quyền quản trị đã thay đổi. Vui lòng tải lại."
	case errors.Is(err, errOwnerMustTransfer):
		return "Trưởng nhóm cần chuyển quyền trưởng nhóm trước khi rời nhóm."
	case errors.Is(err, errDisbandNameMismatch):
		return "Tên chưa trùng khớp chính xác với tên nhóm."
	case errors.Is(err, errGroupNameChanged):
		return "Tên nhóm vừa thay đổi. Vui lòng kiểm tra lại trước khi giải tán."
	case errors.Is(err, errGroupNameTooLong):
		return fmt.Sprintf("Tên nhóm tối đa %d ký tự.", maxGroupNameRunes)
	case errors.Is(err, errGroupNameForbiddenChar):
		return "Tên nhóm không được chứa ký tự đặc biệt (` | ! @ # % * ^ $)."
	case errors.Is(err, errCommunityAlready):
		return "Nhóm này đã là cộng đồng."
	case errors.Is(err, errCommunityQuotaExhausted):
		return "Tài khoản đã đạt giới hạn số lượng cộng đồng được sở hữu."
	case errors.Is(err, errCommunityUpgradeBlocked):
		return "Chưa thể nâng cấp nhóm lên cộng đồng."
	case errors.Is(err, errCommunityHasBot):
		return groupCodeMessage(33333)
	case errors.Is(err, errInvalidInviteLink):
		return "Liên kết nhóm không hợp lệ."
	case errors.Is(err, errCommunityNoBlockShare):
		return "Cộng đồng không hỗ trợ tính năng Chặn chia sẻ tin nhắn."
	case errors.Is(err, errLockViewMemberCommunityOnly):
		return "Ẩn danh sách thành viên chỉ áp dụng cho cộng đồng."
	case errors.Is(err, errE2EEHistoryUnsupported):
		return "Không thể bật/tắt lịch sử tin nhắn khi nhóm đang bật mã hóa đầu cuối."
	case errors.Is(err, errBotTargetForbidden):
		return "Không thể bổ nhiệm phó nhóm hoặc chuyển quyền trưởng nhóm cho tài khoản bot."
	case errors.Is(err, errInvalidGroupMembers):
		return "Chọn ít nhất 2 bạn bè hợp lệ để tạo nhóm."
	case errors.Is(err, errInvalidGroupTarget):
		return "Thành viên được chọn không hợp lệ."
	case errors.Is(err, errGroupIdentity):
		return "Không xác minh được thông tin nhóm."
	default:
		return ""
	}
}

func groupWriteAction(d *deskSheet, title, detail string, act func(context.Context, *zalo.Client) error, after func()) {
	confirm(title, detail, func() {
		if sheet != d {
			return
		}
		d.async(true, func(ctx context.Context, c *zalo.Client) (func(), error) {
			err := act(ctx, c)
			if err != nil {
				if msg := groupErrorMessage(err); msg != "" {
					return func() { d.status = msg }, nil
				}
				return nil, err
			}
			return func() {
				dismissSheet()
				notice("Đã cập nhật")
				if after != nil {
					after()
				}
			}, nil
		})
	})
}

// Keep IDs instead of list positions. Incoming traffic may reorder conversations.
func chooseMany(title string, options []personChoice, initial []model.ID, back func(), next func([]personChoice)) {
	d := newSheet(title, back)
	d.hint, d.search, d.keepFirst, d.ok = "Tìm theo tên", true, true, "Tiếp tục"
	picked := make(map[model.ID]bool)
	for _, id := range initial {
		picked[id] = true
	}
	var list []personChoice
	known := map[model.ID]bool{}
	for _, p := range options {
		if !validID(p.id) || known[p.id] {
			continue
		}
		known[p.id] = true
		list = append(list, p)
	}
	var redraw func()
	d.add("outline-add-list", "Chọn tất cả kết quả", "", func() {
		hits := slices.Clone(d.filtered())
		selectAll := slices.ContainsFunc(hits, func(n int) bool { return n > 0 && !picked[list[n-1].id] })
		for _, n := range hits {
			if n > 0 {
				picked[list[n-1].id] = selectAll
			}
		}
		redraw()
	})
	for _, p := range list {
		d.add("", p.name, p.role, func() { picked[p.id] = !picked[p.id]; redraw() })
	}
	redraw = func() {
		n := 0
		for j, p := range list {
			icon := "icn-todo-list-checkbox-empty"
			if picked[p.id] {
				icon = "icn-todo-list-checkbox-checked"
				n++
			}
			d.rows[j+1].icon = icon
		}
		d.rows[0].detail = fmt.Sprintf("Đã chọn %d / %d · Bấm lần nữa để bỏ chọn", n, len(list))
		d.title = fmt.Sprintf("%s (%d)", title, n)
		d.status = ""
	}
	redraw()
	d.accept = func(string) {
		var out []personChoice
		for _, p := range list {
			if picked[p.id] {
				out = append(out, p)
			}
		}
		if len(out) == 0 {
			d.status = "Chọn ít nhất một mục"
			return
		}
		next(out)
	}
}

func selectionSummary(list []personChoice) ([]model.ID, string) {
	ids := make([]model.ID, 0, len(list))
	var b strings.Builder
	for _, p := range list {
		ids = append(ids, p.id)
		fmt.Fprintf(&b, "\n• %s", p.name)
	}
	return ids, b.String()
}

func adminInfo(ctx context.Context, c *zalo.Client, gid model.ID, ownerOnly bool) (*model.GroupInfo, error) {
	if c == nil || c.Group == nil {
		return nil, errGroupIdentity
	}
	g, e := c.Group.GetInfo(ctx, gid)
	if e != nil {
		return nil, e
	}
	if g == nil || g.GroupID.StripGroupPrefix() != gid.StripGroupPrefix() || !validID(c.SelfID()) || !validID(g.CreatorID) {
		return nil, errGroupIdentity
	}
	if ownerOnly {
		if g.CreatorID != c.SelfID() {
			return nil, fmt.Errorf("%w: %w", errGroupOwnerRequired, errGroupAdminRequired)
		}
		return g, nil
	}
	if g.CreatorID != c.SelfID() && !slices.Contains(g.AdminIDs, c.SelfID()) {
		return nil, errGroupAdminRequired
	}
	return g, nil
}

func eligibleMembers(g *model.GroupInfo, me model.ID, peers []personChoice) []personChoice {
	owner := g != nil && g.CreatorID == me
	if g == nil || (!owner && !slices.Contains(g.AdminIDs, me)) {
		return nil
	}
	return slices.DeleteFunc(groupRoster(g, peers), func(v personChoice) bool {
		return !validID(v.id) || v.id == me || v.id == g.CreatorID || !owner && slices.Contains(g.AdminIDs, v.id)
	})
}

// --- All 13 core model.GroupSetting flags (F-099) ---

type groupSettingEntry struct {
	key        string
	label      string
	tip        string
	flag       *int
	inverted   bool // wire 1 = restricted to admins only; wire 0 = all members allowed
	isDuration bool
}

var banDurationChoices = []struct {
	seconds int
	label   string
}{
	{0, "Tắt"},
	{86400, "1 ngày"},
	{259200, "3 ngày"},
	{604800, "7 ngày"},
	{2592000, "30 ngày"},
}

func formatBanDuration(seconds int) string {
	if seconds <= 0 {
		return "Tắt"
	}
	for _, opt := range banDurationChoices {
		if opt.seconds == seconds {
			return opt.label
		}
	}
	if seconds%86400 == 0 {
		return fmt.Sprintf("%d ngày", seconds/86400)
	}
	if seconds%3600 == 0 {
		return fmt.Sprintf("%d giờ", seconds/3600)
	}
	return fmt.Sprintf("%d giây", seconds)
}

func groupSettingEntries(s *model.GroupSetting) []groupSettingEntry {
	return []groupSettingEntry{
		{key: "joinAppr", label: "Chế độ phê duyệt thành viên mới", tip: "Khi bật, thành viên mới phải được Trưởng/phó nhóm duyệt mới có thể tham gia nhóm.", flag: &s.JoinAppr},
		{key: "signAdminMsg", label: "Đánh dấu tin nhắn từ trưởng/phó nhóm", tip: "Khi bật, tin nhắn từ Trưởng/phó nhóm sẽ có ký hiệu chìa khóa.", flag: &s.SignAdminMsg},
		{key: "enableMsgHistory", label: "Cho phép thành viên mới đọc tin nhắn gần nhất", tip: "Khi bật, thành viên mới sẽ xem được các tin nhắn trong nhóm trước khi họ tham gia.", flag: &s.EnableMsgHistory},
		{key: "addMemberOnly", label: "Chỉ trưởng/phó nhóm được thêm thành viên", tip: "Hạn chế quyền thêm thành viên mới chỉ dành cho quản trị viên.", flag: &s.AddMemberOnly},
		{key: "blockName", label: "Thay đổi tên & ảnh đại diện của nhóm", tip: "Tắt để chỉ trưởng/phó nhóm được đổi tên và ảnh đại diện.", flag: &s.BlockName, inverted: true},
		{key: "setTopicOnly", label: "Ghim tin nhắn, ghi chú, bình chọn", tip: "Tắt để chỉ trưởng/phó nhóm được ghim nội dung lên đầu hội thoại.", flag: &s.SetTopicOnly, inverted: true},
		{key: "lockCreatePost", label: "Tạo mới ghi chú, nhắc hẹn", tip: "Tắt để chỉ trưởng/phó nhóm được tạo ghi chú và nhắc hẹn.", flag: &s.LockCreatePost, inverted: true},
		{key: "lockCreatePoll", label: "Tạo mới bình chọn", tip: "Tắt để chỉ trưởng/phó nhóm được tạo bình chọn.", flag: &s.LockCreatePoll, inverted: true},
		{key: "lockSendMsg", label: "Gửi tin nhắn", tip: "Tắt để chỉ trưởng/phó nhóm được gửi tin nhắn trong nhóm.", flag: &s.LockSendMsg, inverted: true},
		{key: "lockViewMember", label: "Ẩn danh sách thành viên", tip: "Khi bật, thành viên thường không xem được danh sách thành viên khác.", flag: &s.LockViewMember},
		{key: "bannFeature", label: "Hạn chế tính năng nhóm", tip: "Áp dụng chế độ hạn chế tính năng cho nhóm.", flag: &s.BannFeature},
		{key: "dirtyMedia", label: "Lọc nội dung media nhạy cảm", tip: "Tự động hạn chế hiển thị ảnh/video nhạy cảm trong nhóm.", flag: &s.DirtyMedia},
		{key: "banDuration", label: "Thời hạn lọc media nhạy cảm", tip: "Khoảng thời gian áp dụng lọc nội dung media nhạy cảm.", flag: &s.BanDuration, isDuration: true},
	}
}

func (e groupSettingEntry) stateLabel() string {
	if e.flag == nil {
		return ""
	}
	if e.isDuration {
		return formatBanDuration(*e.flag)
	}
	if e.inverted {
		if *e.flag != 0 {
			return "Chỉ trưởng/phó nhóm"
		}
		return "Tất cả thành viên"
	}
	if *e.flag != 0 {
		return "Bật"
	}
	return "Tắt"
}

func (e groupSettingEntry) toggleConfirmTitle() string {
	if e.flag == nil {
		return "Cập nhật cài đặt"
	}
	if e.inverted {
		if *e.flag == 0 {
			return "Giới hạn chỉ trưởng/phó nhóm"
		}
		return "Cho phép tất cả thành viên"
	}
	if *e.flag == 0 {
		return "Bật cài đặt"
	}
	return "Tắt cài đặt"
}

func updateGroupSettingChecked(ctx context.Context, c *zalo.Client, gid model.ID, expected, next model.GroupSetting) (*model.GroupInfo, error) {
	g, err := adminInfo(ctx, c, gid, false)
	if err != nil {
		return nil, err
	}
	if g.Setting != expected {
		return nil, errGroupSettingsChanged
	}
	if next.LockViewMember != expected.LockViewMember && !isCommunityGroup(g) {
		return nil, errLockViewMemberCommunityOnly
	}
	if next.EnableMsgHistory != expected.EnableMsgHistory && isGroupE2EEEnabled(g) {
		return nil, errE2EEHistoryUnsupported
	}
	if err := c.Group.UpdateSetting(ctx, gid, next); err != nil {
		return nil, err
	}
	g.Setting = next
	return g, nil
}

func updateGroupBlockShareChecked(ctx context.Context, c *zalo.Client, gid model.ID, block bool) error {
	g, err := adminInfo(ctx, c, gid, false)
	if err != nil {
		return err
	}
	if block && isCommunityGroup(g) {
		return errCommunityNoBlockShare
	}
	_, err = c.Conv.UpdateBlockSharing(ctx, zalo.BlockSharingReq{
		ThreadID: model.ID(gid.StripGroupPrefix()),
		IsGroup:  true,
		Enabled:  block,
	})
	return err
}

func countPendingApprovals(ctx context.Context, c *zalo.Client, gid model.ID) (int, error) {
	if c == nil || c.Group == nil {
		return 0, errGroupIdentity
	}
	raw, err := c.Group.ListPendingMembers(ctx, gid)
	if err != nil {
		return 0, err
	}
	entries := objects(raw, "pendingMembers", "pendingMems", "pendingUsers", "pendingMemberList", "members", "users", "items", "list", "uids")
	seen := make(map[model.ID]bool, len(entries))
	for _, r := range entries {
		uid := model.ID(field(r, "uid", "userId", "id", "memberId"))
		if validID(uid) && uid != c.SelfID() {
			seen[uid] = true
		}
	}
	return len(seen), nil
}

// --- Batch operations with per-item result reporting & mid-operation role verification (F-094, F-096) ---

type groupBatchAction string

const (
	batchKick         groupBatchAction = "kick"
	batchBlock        groupBatchAction = "block"
	batchUnblock      groupBatchAction = "unblock"
	batchApprove      groupBatchAction = "approve"
	batchReject       groupBatchAction = "reject"
	batchInvite       groupBatchAction = "invite"
	batchAddDeputy    groupBatchAction = "add_deputy"
	batchRemoveDeputy groupBatchAction = "remove_deputy"
)

type memberOpStatus int

const (
	memberOpOK memberOpStatus = iota
	memberOpPendingApproval
	memberOpSkipped
	memberOpDenied
	memberOpFailed
)

type memberOpResult struct {
	ID     model.ID
	Name   string
	Status memberOpStatus
	Code   int
	Detail string
}

type groupBatchReport struct {
	Action    groupBatchAction
	GroupID   model.ID
	GroupName string
	Role      groupAdminRole
	Items     []memberOpResult
	Succeeded int
	Pending   int
	Skipped   int
	Denied    int
	Failed    int
	Aborted   bool
	AbortMsg  string
}

func (r *groupBatchReport) record(item memberOpResult) {
	r.Items = append(r.Items, item)
	switch item.Status {
	case memberOpOK:
		r.Succeeded++
	case memberOpPendingApproval:
		r.Pending++
	case memberOpSkipped:
		r.Skipped++
	case memberOpDenied:
		r.Denied++
	default:
		r.Failed++
	}
}

func batchActionVerb(action groupBatchAction) string {
	switch action {
	case batchKick:
		return "Đã xóa khỏi nhóm"
	case batchBlock:
		return "Đã chặn khỏi nhóm"
	case batchUnblock:
		return "Đã bỏ chặn"
	case batchApprove:
		return "Đã duyệt vào nhóm"
	case batchReject:
		return "Đã từ chối yêu cầu"
	case batchInvite:
		return "Đã thêm vào nhóm"
	case batchAddDeputy:
		return "Đã bổ nhiệm phó nhóm"
	case batchRemoveDeputy:
		return "Đã gỡ quyền phó nhóm"
	default:
		return "Thành công"
	}
}

func batchReportHeading(action groupBatchAction) string {
	switch action {
	case batchKick:
		return "Kết quả xóa thành viên"
	case batchBlock:
		return "Kết quả chặn thành viên"
	case batchUnblock:
		return "Kết quả bỏ chặn"
	case batchApprove:
		return "Kết quả duyệt thành viên"
	case batchReject:
		return "Kết quả từ chối yêu cầu"
	case batchInvite:
		return "Kết quả thêm thành viên"
	case batchAddDeputy:
		return "Kết quả bổ nhiệm phó nhóm"
	case batchRemoveDeputy:
		return "Kết quả gỡ quyền phó nhóm"
	default:
		return "Kết quả thao tác nhóm"
	}
}

func executeGroupBatch(ctx context.Context, c *zalo.Client, gid model.ID, groupName string, action groupBatchAction, targets []personChoice) (*groupBatchReport, error) {
	if c == nil || c.Group == nil {
		return nil, errGroupIdentity
	}
	if len(targets) == 0 {
		return nil, errInvalidGroupTarget
	}
	report := &groupBatchReport{Action: action, GroupID: gid, GroupName: groupName}

	var g *model.GroupInfo
	var err error
	switch action {
	case batchAddDeputy, batchRemoveDeputy:
		g, err = adminInfo(ctx, c, gid, true)
	case batchKick, batchBlock, batchUnblock, batchApprove, batchReject:
		g, err = adminInfo(ctx, c, gid, false)
	case batchInvite:
		g, err = c.Group.GetInfo(ctx, gid)
		if err == nil && (g == nil || g.GroupID.StripGroupPrefix() != gid.StripGroupPrefix() || !validID(c.SelfID()) || !validID(g.CreatorID)) {
			err = errGroupIdentity
		}
		if err == nil {
			role := resolveGroupRole(g, c.SelfID())
			if role == groupAdminRoleNone {
				err = errGroupMemberRequired
			} else if g.Setting.AddMemberOnly != 0 && !role.isAdmin() {
				err = errGroupAdminRequired
			}
		}
	default:
		return nil, errors.New("unknown group action")
	}
	if err != nil {
		return nil, err
	}
	if report.GroupName == "" {
		report.GroupName = g.Name
	}

	me := c.SelfID()
	role := resolveGroupRole(g, me)
	report.Role = role
	members := groupMemberSet(g)
	seen := make(map[model.ID]bool, len(targets))

	for idx, target := range targets {
		name := target.name
		if name == "" {
			name = target.id.String()
		}
		if !validID(target.id) || seen[target.id] {
			report.record(memberOpResult{ID: target.id, Name: name, Status: memberOpSkipped, Detail: "Bỏ qua mục không hợp lệ hoặc trùng lặp"})
			continue
		}
		seen[target.id] = true

		if target.id == me || target.id == g.CreatorID {
			report.record(memberOpResult{ID: target.id, Name: name, Status: memberOpDenied, Detail: "Không thể thao tác với trưởng nhóm hoặc chính bạn"})
			continue
		}

		// Pre-call per-member validation against freshly fetched group state.
		switch action {
		case batchKick, batchBlock:
			if !members[target.id] {
				report.record(memberOpResult{ID: target.id, Name: name, Status: memberOpSkipped, Detail: "Không còn là thành viên nhóm"})
				continue
			}
			if !canManageGroupTarget(g, me, target.id) {
				report.record(memberOpResult{ID: target.id, Name: name, Status: memberOpDenied, Detail: "Phó nhóm không thể thao tác với phó nhóm khác"})
				continue
			}
		case batchInvite:
			if members[target.id] {
				report.record(memberOpResult{ID: target.id, Name: name, Status: memberOpSkipped, Detail: "Đã là thành viên nhóm"})
				continue
			}
		case batchAddDeputy:
			if !members[target.id] {
				report.record(memberOpResult{ID: target.id, Name: name, Status: memberOpSkipped, Detail: "Không còn là thành viên nhóm"})
				continue
			}
			if isZaloBotMember(g, target.id) {
				report.record(memberOpResult{ID: target.id, Name: name, Status: memberOpDenied, Detail: "Không thể bổ nhiệm tài khoản bot làm phó nhóm"})
				continue
			}
			if slices.Contains(g.AdminIDs, target.id) {
				report.record(memberOpResult{ID: target.id, Name: name, Status: memberOpSkipped, Detail: "Đã là phó nhóm"})
				continue
			}
		case batchRemoveDeputy:
			if !slices.Contains(g.AdminIDs, target.id) {
				report.record(memberOpResult{ID: target.id, Name: name, Status: memberOpSkipped, Detail: "Không còn giữ quyền phó nhóm"})
				continue
			}
		}

		if ctx.Err() != nil {
			report.Aborted = true
			report.AbortMsg = "Thao tác bị hủy"
			for _, rem := range targets[idx:] {
				if seen[rem.id] && rem.id != target.id {
					continue
				}
				remName := rem.name
				if remName == "" {
					remName = rem.id.String()
				}
				report.record(memberOpResult{ID: rem.id, Name: remName, Status: memberOpFailed, Detail: "Chưa thực hiện do thao tác bị hủy"})
			}
			break
		}

		var callErr error
		switch action {
		case batchKick:
			callErr = c.Group.Kick(ctx, gid, []model.ID{target.id})
		case batchBlock:
			callErr = c.Group.AddBlockedMembers(ctx, gid, []model.ID{target.id})
		case batchUnblock:
			callErr = c.Group.RemoveBlockedMembers(ctx, gid, []model.ID{target.id})
		case batchApprove:
			callErr = c.Group.ReviewPendingMembers(ctx, gid, []model.ID{target.id}, true)
		case batchReject:
			callErr = c.Group.ReviewPendingMembers(ctx, gid, []model.ID{target.id}, false)
		case batchInvite:
			callErr = c.Group.Invite(ctx, zalo.GroupInviteReq{
				GroupID:     gid,
				UIDs:        []model.ID{target.id},
				MemberTypes: []int{-1},
			})
		case batchAddDeputy:
			callErr = c.Group.AddAdmins(ctx, gid, []model.ID{target.id})
		case batchRemoveDeputy:
			callErr = c.Group.RemoveAdmins(ctx, gid, []model.ID{target.id})
		}

		if callErr == nil {
			if action == batchInvite && g.Setting.JoinAppr != 0 && !role.isAdmin() {
				report.record(memberOpResult{ID: target.id, Name: name, Status: memberOpPendingApproval, Detail: "Đã gửi yêu cầu, chờ trưởng/phó nhóm duyệt"})
			} else {
				report.record(memberOpResult{ID: target.id, Name: name, Status: memberOpOK, Detail: batchActionVerb(action)})
			}
			continue
		}

		code := apiErrorCode(callErr)
		detail := groupErrorMessage(callErr)
		if detail == "" {
			detail = "Không thể thực hiện thao tác"
		}
		if code == 166 || code == 161 {
			// Mid-operation permission revocation or group removal: stop remaining items immediately.
			report.record(memberOpResult{ID: target.id, Name: name, Status: memberOpDenied, Code: code, Detail: detail})
			report.Aborted = true
			report.AbortMsg = detail
			for _, rem := range targets[idx+1:] {
				remName := rem.name
				if remName == "" {
					remName = rem.id.String()
				}
				if !validID(rem.id) || seen[rem.id] {
					continue
				}
				seen[rem.id] = true
				report.record(memberOpResult{ID: rem.id, Name: remName, Status: memberOpDenied, Code: code, Detail: "Đã dừng: " + detail})
			}
			break
		}
		report.record(memberOpResult{ID: target.id, Name: name, Status: memberOpFailed, Code: code, Detail: detail})
	}
	return report, nil
}

func showBatchReport(report *groupBatchReport, back func()) {
	if report == nil {
		if back != nil {
			back()
		}
		return
	}
	title := batchReportHeading(report.Action)
	total := len(report.Items)
	okCount := report.Succeeded + report.Pending
	if report.GroupName != "" {
		title = fmt.Sprintf("%s (%d/%d) · %s", title, okCount, total, report.GroupName)
	} else {
		title = fmt.Sprintf("%s (%d/%d)", title, okCount, total)
	}
	d := newSheet(title, back)
	if report.Aborted && report.AbortMsg != "" {
		d.status = report.AbortMsg
	} else if report.Failed+report.Denied > 0 {
		d.status = fmt.Sprintf("Thành công %d · Chờ duyệt %d · Bỏ qua %d · Lỗi/từ chối %d", report.Succeeded, report.Pending, report.Skipped, report.Failed+report.Denied)
	}
	for _, item := range report.Items {
		switch item.Status {
		case memberOpOK:
			d.add("icn-todo-list-checkbox-checked", item.Name, item.Detail, nil)
		case memberOpPendingApproval:
			d.add("outline-clock", item.Name, item.Detail, nil)
		case memberOpSkipped:
			d.add("alert-circle", item.Name, item.Detail, nil)
		default:
			d.rows = append(d.rows, sheetRow{title: item.Name, detail: item.Detail, icon: "icon-outline-block", danger: true})
		}
	}
}

func batchMembers(i int, list []personChoice, mode string, back func()) {
	gid, name := groups.rows[i].ID, people[i].name
	type batchOpt struct {
		label  string
		action groupBatchAction
		danger bool
	}
	title := "Duyệt thành viên"
	opts := []batchOpt{
		{label: "Đồng ý", action: batchApprove},
		{label: "Từ chối", action: batchReject, danger: true},
	}
	if mode == "blocklist" {
		title = "Bỏ chặn thành viên"
		opts = []batchOpt{{label: "Bỏ chặn", action: batchUnblock}}
	}
	if mode == "roster" {
		title = "Quản lý thành viên"
		opts = []batchOpt{
			{label: "Xóa khỏi nhóm", action: batchKick, danger: true},
			{label: "Chặn tham gia nhóm", action: batchBlock, danger: true},
		}
	}
	var selectList func([]model.ID)
	selectList = func(prev []model.ID) {
		chooseMany(title, list, prev, back, func(chosen []personChoice) {
			ids, names := selectionSummary(chosen)
			x := newSheet(fmt.Sprintf("%d thành viên · %s", len(ids), name), func() { selectList(ids) })
			for _, opt := range opts {
				o := opt
				run := func() {
					confirm(o.label, fmt.Sprintf("%s · %d người%s", name, len(ids), names), func() {
						if sheet != x {
							return
						}
						x.async(true, func(ctx context.Context, c *zalo.Client) (func(), error) {
							report, err := executeGroupBatch(ctx, c, gid, name, o.action, chosen)
							if err != nil {
								if msg := groupErrorMessage(err); msg != "" {
									return func() { x.status = msg }, nil
								}
								return nil, err
							}
							return func() { showBatchReport(report, back) }, nil
						})
					})
				}
				if o.danger {
					x.remove(o.label, run)
				} else {
					x.add("icon-outline-member", o.label, name, run)
				}
			}
			for _, p := range chosen {
				x.add("tab-contact", p.name, p.role, nil)
			}
		})
	}
	selectList(nil)
}

// --- Create Group (>=2 friends, optional name, partial-error reporting) & Add Members (F-094) ---

type groupCreateResult struct {
	Group       *model.GroupInfo
	Name        string
	NameChanged bool
	ExistGroup  bool
	Report      *groupBatchReport
}

func friendCandidates(exclude map[model.ID]bool) []personChoice {
	if groups == nil {
		return nil
	}
	var self model.ID
	if online != nil && online.c != nil {
		self = online.c.SelfID()
	}
	var out []personChoice
	seen := make(map[model.ID]bool)
	for j, r := range groups.rows {
		if !r.Direct || live && !r.Friend {
			continue
		}
		uid := model.ID(strings.TrimPrefix(r.ID.String(), "u"))
		if !validID(uid) || uid == self || exclude[uid] || seen[uid] {
			continue
		}
		seen[uid] = true
		out = append(out, personChoice{id: uid, slot: j, name: people[j].name, avatar: r.Avatar})
	}
	slices.SortStableFunc(out, func(a, b personChoice) int { return strings.Compare(a.name, b.name) })
	return out
}

func sanitizeDefaultGroupName(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if strings.ContainsRune(forbiddenGroupNameChars, r) {
			continue
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

func buildDefaultGroupName(chosen []personChoice) string {
	names := make([]string, 0, len(chosen))
	for _, p := range chosen {
		clean := sanitizeDefaultGroupName(p.name)
		if clean == "" {
			clean = p.id.String()
		}
		names = append(names, clean)
	}
	name := strings.Join(names, ", ")
	if utf8.RuneCountInString(name) > maxGroupNameRunes {
		name = string([]rune(name)[:maxGroupNameRunes-1]) + "…"
	}
	if name == "" {
		name = "Nhóm mới"
	}
	return name
}

func parseCreateGroupReport(info *model.GroupInfo, groupName string, chosen []personChoice) *groupBatchReport {
	report := &groupBatchReport{Action: batchInvite, GroupName: groupName}
	if info != nil {
		report.GroupID = model.ID(info.GroupID.StripGroupPrefix())
	}
	var wire struct {
		SuccessMembers []model.ID                 `json:"successMembers"`
		SucessMembers  []model.ID                 `json:"sucessMembers"`
		ErrorMembers   []model.ID                 `json:"errorMembers"`
		ErrorData      map[string]json.RawMessage `json:"error_data"`
	}
	if info != nil && len(info.Raw) > 0 {
		_ = json.Unmarshal(decodeObject(info.Raw), &wire)
	}
	okSet := make(map[model.ID]bool)
	for _, id := range wire.SuccessMembers {
		okSet[id] = true
	}
	for _, id := range wire.SucessMembers {
		okSet[id] = true
	}
	errCodeByID := make(map[model.ID]int)
	for codeStr, rawList := range wire.ErrorData {
		code, _ := strconv.Atoi(codeStr)
		var ids []model.ID
		if json.Unmarshal(decodeObject(rawList), &ids) == nil {
			for _, id := range ids {
				errCodeByID[id] = code
			}
		}
	}
	errSet := make(map[model.ID]bool)
	for _, id := range wire.ErrorMembers {
		errSet[id] = true
	}
	for _, p := range chosen {
		name := p.name
		if name == "" {
			name = p.id.String()
		}
		if code, hasCode := errCodeByID[p.id]; hasCode {
			detail := groupCodeMessage(code)
			if detail == "" {
				detail = fmt.Sprintf("Không thể thêm thành viên (%d)", code)
			} else {
				detail = fmt.Sprintf("%s (%d)", detail, code)
			}
			report.record(memberOpResult{ID: p.id, Name: name, Status: memberOpFailed, Code: code, Detail: detail})
			continue
		}
		if errSet[p.id] {
			report.record(memberOpResult{ID: p.id, Name: name, Status: memberOpFailed, Detail: "Không thể thêm thành viên vào nhóm"})
			continue
		}
		if len(okSet) > 0 && !okSet[p.id] {
			report.record(memberOpResult{ID: p.id, Name: name, Status: memberOpFailed, Detail: "Chưa xác nhận được trạng thái tham gia"})
			continue
		}
		report.record(memberOpResult{ID: p.id, Name: name, Status: memberOpOK, Detail: "Đã thêm vào nhóm"})
	}
	return report
}

func createGroupChecked(ctx context.Context, c *zalo.Client, customName string, chosen []personChoice) (*groupCreateResult, error) {
	if c == nil || c.Group == nil {
		return nil, errGroupIdentity
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	me := c.SelfID()
	seen := make(map[model.ID]bool, len(chosen))
	ids := make([]model.ID, 0, len(chosen))
	cleanChosen := make([]personChoice, 0, len(chosen))
	for _, p := range chosen {
		if !validID(p.id) || p.id == me || seen[p.id] {
			return nil, errInvalidGroupMembers
		}
		seen[p.id] = true
		ids = append(ids, p.id)
		cleanChosen = append(cleanChosen, p)
	}
	if len(ids) < 2 {
		return nil, errInvalidGroupMembers
	}
	trimmed := strings.TrimSpace(customName)
	nameChanged := trimmed != ""
	if nameChanged {
		if err := validateGroupName(trimmed); err != nil {
			return nil, err
		}
	}
	finalName := trimmed
	if !nameChanged {
		finalName = buildDefaultGroupName(cleanChosen)
	}
	sources := make([]int, len(ids))
	for i := range sources {
		sources[i] = -1
	}
	info, err := c.Group.Create(ctx, zalo.CreateGroupReq{
		Name:        finalName,
		MemberIDs:   ids,
		MemberTypes: sources,
		ClientID:    strconv.FormatInt(time.Now().UnixMilli(), 10),
		NameChanged: nameChanged,
		GroupType:   groupTypeNormal,
	})
	if err != nil {
		return nil, err
	}
	if info == nil || !validID(model.ID(info.GroupID.StripGroupPrefix())) {
		return nil, errGroupIdentity
	}
	name := info.Name
	if name == "" {
		name = finalName
	}
	var rawMeta struct {
		ExistGroup bool `json:"existGroup"`
	}
	_ = json.Unmarshal(decodeObject(info.Raw), &rawMeta)
	return &groupCreateResult{
		Group:       info,
		Name:        name,
		NameChanged: nameChanged,
		ExistGroup:  rawMeta.ExistGroup,
		Report:      parseCreateGroupReport(info, name, cleanChosen),
	}, nil
}

func createGroupFlow() {
	friends := friendCandidates(nil)
	var pickFriends func([]model.ID)
	pickFriends = func(prev []model.ID) {
		chooseMany("Tạo nhóm mới", friends, prev, directoryMenu, func(chosen []personChoice) {
			if len(chosen) < 2 {
				sheet.status = "Chọn ít nhất 2 bạn bè để tạo nhóm"
				return
			}
			ids, names := selectionSummary(chosen)
			defaultName := buildDefaultGroupName(chosen)
			f := form("Tên nhóm (không bắt buộc)", "Để trống để dùng tên tự động: "+defaultName, "", "Tạo nhóm", func() { pickFriends(ids) }, func(input string) {
				custom := strings.TrimSpace(input)
				if err := validateGroupName(custom); err != nil {
					sheet.status = groupErrorMessage(err)
					return
				}
				display := custom
				if display == "" {
					display = defaultName
				}
				d := sheet
				confirm("Tạo nhóm mới", fmt.Sprintf("Tạo nhóm “%s” với %d bạn bè?%s", display, len(chosen), names), func() {
					if sheet != d {
						return
					}
					d.async(true, func(ctx context.Context, c *zalo.Client) (func(), error) {
						res, err := createGroupChecked(ctx, c, custom, chosen)
						if err != nil {
							if msg := groupErrorMessage(err); msg != "" {
								return func() { d.status = msg }, nil
							}
							return nil, err
						}
						return func() {
							gid := model.ID(res.Group.GroupID.StripGroupPrefix())
							dismissSheet()
							showConversation(gid, res.Name, max(res.Group.TotalMember, res.Report.Succeeded+1), res.Group.Avatar)
							if res.Report.Failed > 0 {
								showBatchReport(res.Report, nil)
							} else {
								notice("Đã tạo nhóm " + res.Name)
							}
						}, nil
					})
				})
			})
			f.add("icon-outline-member", fmt.Sprintf("Đã chọn %d bạn bè", len(chosen)), "Tên nhóm có thể để trống", nil)
		})
	}
	pickFriends(nil)
}

func addGroupMembers(i int) {
	gid, name := groups.rows[i].ID, people[i].name
	back := func() { groupOptions(i) }
	d := newSheet("Thêm thành viên · "+name, back)
	d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
		g, err := c.Group.GetInfo(ctx, gid)
		if err != nil {
			return nil, err
		}
		if g == nil || g.GroupID.StripGroupPrefix() != gid.StripGroupPrefix() || !validID(c.SelfID()) || !validID(g.CreatorID) {
			return nil, errGroupIdentity
		}
		if !canAddGroupMembers(g, c.SelfID()) {
			return func() { d.status = "Chỉ có trưởng/phó nhóm thực hiện được tính năng này." }, nil
		}
		existing := groupMemberSet(g)
		return func() {
			candidates := friendCandidates(existing)
			if len(candidates) == 0 {
				d.status = "Không còn bạn bè nào có thể thêm vào nhóm"
				return
			}
			var selectFriends func([]model.ID)
			selectFriends = func(prev []model.ID) {
				chooseMany("Thêm thành viên", candidates, prev, back, func(chosen []personChoice) {
					ids, names := selectionSummary(chosen)
					x := newSheet(fmt.Sprintf("Thêm %d thành viên · %s", len(ids), name), func() { selectFriends(ids) })
					x.add("outline-add-member", "Xác nhận thêm vào nhóm", name, func() {
						confirm("Thêm thành viên", fmt.Sprintf("Thêm %d bạn bè vào nhóm “%s”?%s", len(ids), name, names), func() {
							if sheet != x {
								return
							}
							x.async(true, func(ctx context.Context, c *zalo.Client) (func(), error) {
								report, err := executeGroupBatch(ctx, c, gid, name, batchInvite, chosen)
								if err != nil {
									if msg := groupErrorMessage(err); msg != "" {
										return func() { x.status = msg }, nil
									}
									return nil, err
								}
								info, infoErr := c.Group.GetInfo(ctx, gid)
								return func() {
									if infoErr == nil && info != nil && groups != nil && groups.store != nil {
										publishPanelGroupPolicy(gid, info)
										groups.store.DescribeWithAvatar(gid, info.Name, info.TotalMember, info.Avatar)
									}
									showBatchReport(report, back)
								}, nil
							})
						})
					})
					for _, p := range chosen {
						x.add("tab-contact", p.name, "Bạn bè", nil)
					}
				})
			}
			selectFriends(nil)
		}, nil
	})
}

// --- Large Member Pagination, Search & Non-Friend-Safe Hydration (F-095) ---

func visibleGroupRoster(g *model.GroupInfo, self model.ID, peers []personChoice) ([]personChoice, bool) {
	if g == nil {
		return nil, false
	}
	list := groupRoster(g, peers)
	if g.Setting.LockViewMember == 0 || resolveGroupRole(g, self).isAdmin() {
		return list, false
	}
	filtered := make([]personChoice, 0, len(g.AdminIDs)+2)
	for _, p := range list {
		if p.id == g.CreatorID || p.id == self || slices.Contains(g.AdminIDs, p.id) {
			filtered = append(filtered, p)
		}
	}
	return filtered, true
}

func filterRosterMembers(list []personChoice, q string) []personChoice {
	needle := searchFold(strings.TrimSpace(q))
	if needle == "" {
		return list
	}
	out := make([]personChoice, 0, len(list))
	for _, p := range list {
		if strings.Contains(searchFold(p.name+" "+p.role+" "+p.id.String()), needle) {
			out = append(out, p)
		}
	}
	return out
}

func sliceRosterPage(list []personChoice, page, pageSize int) ([]personChoice, int, int) {
	if pageSize <= 0 {
		pageSize = rosterPageSize
	}
	totalPages := max(1, (len(list)+pageSize-1)/pageSize)
	if page < 1 {
		page = 1
	}
	if page > totalPages {
		page = totalPages
	}
	start := (page - 1) * pageSize
	if start >= len(list) {
		return nil, page, totalPages
	}
	end := min(len(list), start+pageSize)
	return list[start:end], page, totalPages
}

func extractGroupMemVerMap(g *model.GroupInfo) map[model.ID]string {
	if g == nil || len(g.Raw) == 0 {
		return nil
	}
	var raw struct {
		MemVerList []string `json:"memVerList"`
	}
	if json.Unmarshal(decodeObject(g.Raw), &raw) != nil || len(raw.MemVerList) == 0 {
		return nil
	}
	out := make(map[model.ID]string, len(raw.MemVerList))
	for _, entry := range raw.MemVerList {
		idStr, _, ok := strings.Cut(entry, "_")
		uid := model.ID(idStr)
		if ok && validID(uid) {
			out[uid] = entry
		}
	}
	return out
}

// Hydrate missing display names & avatars in bounded batches without mutating
// the account's friend list or converting non-friends into friends.
func hydrateMissingMembers(ctx context.Context, c *zalo.Client, list []personChoice, start, limit int) (int, error) {
	return hydrateMissingMembersWithVersions(ctx, c, list, start, limit, nil)
}

func hydrateMissingMembersWithVersions(ctx context.Context, c *zalo.Client, list []personChoice, start, limit int, memVer map[model.ID]string) (int, error) {
	if c == nil || c.Profile == nil || start < 0 || start >= len(list) || limit <= 0 {
		return 0, nil
	}
	end := min(len(list), start+limit)
	var missing []model.ID
	seen := make(map[model.ID]bool)
	for i := start; i < end; i++ {
		needsHydrate := list[i].missing || (list[i].avatar == "" && list[i].slot < 0)
		if needsHydrate && validID(list[i].id) && !seen[list[i].id] {
			seen[list[i].id] = true
			missing = append(missing, list[i].id)
		}
	}
	if len(missing) == 0 {
		return 0, nil
	}
	resolved := make(map[model.ID]personChoice, len(missing))
	var fallbackIDs []model.ID
	var versionedEntries []string
	var versionedIDs []model.ID
	for _, id := range missing {
		if entry, ok := memVer[id]; ok && entry != "" {
			versionedEntries = append(versionedEntries, entry)
			versionedIDs = append(versionedIDs, id)
		} else {
			fallbackIDs = append(fallbackIDs, id)
		}
	}
	// Prefer ProfileService.GetGroupMembers (CORE-0452) when memVerList entries exist.
	for startIdx := 0; startIdx < len(versionedEntries); startIdx += memberHydrateBatchMax {
		if ctx.Err() != nil {
			return len(resolved), ctx.Err()
		}
		stopIdx := min(len(versionedEntries), startIdx+memberHydrateBatchMax)
		raw, err := c.Profile.GetGroupMembers(ctx, versionedEntries[startIdx:stopIdx])
		if err != nil {
			fallbackIDs = append(fallbackIDs, versionedIDs[startIdx:stopIdx]...)
			continue
		}
		parsed := memberProfiles(raw, versionedIDs[startIdx:stopIdx])
		for id, prof := range parsed {
			resolved[id] = prof
		}
		for _, id := range versionedIDs[startIdx:stopIdx] {
			if _, ok := parsed[id]; !ok {
				fallbackIDs = append(fallbackIDs, id)
			}
		}
	}
	for chunk := range slices.Chunk(fallbackIDs, memberHydrateBatchMax) {
		if ctx.Err() != nil {
			return len(resolved), ctx.Err()
		}
		raw, err := c.Profile.GetMiniProfiles(ctx, chunk)
		if err != nil {
			return len(resolved), err
		}
		for id, prof := range memberProfiles(raw, chunk) {
			resolved[id] = prof
		}
	}
	updated := 0
	for i := start; i < end; i++ {
		if !list[i].missing && !(list[i].avatar == "" && list[i].slot < 0) {
			continue
		}
		list[i].missing = false
		if prof, ok := resolved[list[i].id]; ok {
			if prof.name != "" && (list[i].name == "" || strings.HasPrefix(list[i].name, "Thành viên ")) {
				list[i].name = prof.name
			}
			if av := normalizeTrustedAvatarURL(prof.avatar); av != "" {
				list[i].avatar = av
			}
			updated++
		}
	}
	return updated, nil
}

// --- Deputy & Leader Transfer with Stale-List Guard (F-097) ---

func addDeputyChecked(ctx context.Context, c *zalo.Client, gid, uid model.ID) error {
	if !validID(uid) || !validID(model.ID(gid.StripGroupPrefix())) {
		return errInvalidGroupTarget
	}
	g, err := adminInfo(ctx, c, gid, true)
	if err != nil {
		return err
	}
	if uid == c.SelfID() || uid == g.CreatorID {
		return errInvalidGroupTarget
	}
	if isZaloBotMember(g, uid) {
		return errBotTargetForbidden
	}
	if !groupMemberSet(g)[uid] {
		return errStaleMemberTarget
	}
	if slices.Contains(g.AdminIDs, uid) {
		return errStaleMemberTarget
	}
	return c.Group.AddAdmins(ctx, gid, []model.ID{uid})
}

func removeDeputyChecked(ctx context.Context, c *zalo.Client, gid, uid model.ID) error {
	if !validID(uid) || !validID(model.ID(gid.StripGroupPrefix())) {
		return errInvalidGroupTarget
	}
	g, err := adminInfo(ctx, c, gid, true)
	if err != nil {
		return err
	}
	if uid == c.SelfID() || uid == g.CreatorID {
		return errInvalidGroupTarget
	}
	if !slices.Contains(g.AdminIDs, uid) {
		return errStaleMemberTarget
	}
	return c.Group.RemoveAdmins(ctx, gid, []model.ID{uid})
}

func transferGroupOwner(ctx context.Context, c *zalo.Client, gid, newOwnerID model.ID, expectedVersion string) error {
	g, err := validateOwnerTransfer(ctx, c, gid, newOwnerID, expectedVersion)
	if err != nil {
		return err
	}
	if isCommunityGroup(g) {
		quota, err := c.Group.CheckQuotaCommunityMember(ctx, gid, newOwnerID)
		if err != nil {
			return err
		}
		if !quota.CanUpgrade {
			return errCommunityQuotaExhausted
		}
	}
	return c.Group.ChangeOwner(ctx, gid, newOwnerID)
}

// The leave dialog checks a community candidate before confirmation. Its
// final read still has to verify the owner, candidate and current group.
func validateOwnerTransfer(ctx context.Context, c *zalo.Client, gid, newOwnerID model.ID, expectedVersion string) (*model.GroupInfo, error) {
	if !validID(newOwnerID) || !validID(model.ID(gid.StripGroupPrefix())) {
		return nil, errInvalidGroupTarget
	}
	g, err := departureGroupInfo(ctx, c, gid)
	if err != nil {
		return nil, err
	}
	if g.CreatorID != c.SelfID() {
		return nil, fmt.Errorf("%w: %w", errGroupOwnerRequired, errGroupAdminRequired)
	}
	if newOwnerID == c.SelfID() || newOwnerID == g.CreatorID {
		return nil, errInvalidGroupTarget
	}
	if isZaloBotMember(g, newOwnerID) {
		return nil, errBotTargetForbidden
	}
	// Stale-list guard: target MUST still be in the freshly fetched group roster.
	members := groupMemberSet(g)
	if !members[newOwnerID] {
		return nil, errStaleMemberTarget
	}
	if expectedVersion != "" && g.Version != "" && g.Version != expectedVersion && g.TotalMember > len(members) {
		return nil, errStaleMemberTarget
	}
	return g, nil
}

func sortOwnerTransferCandidates(g *model.GroupInfo, self model.ID, list []personChoice) []personChoice {
	var deputies, members []personChoice
	types := groupMemberTypes(g)
	for _, p := range list {
		if !validID(p.id) || p.id == self || (g != nil && (p.id == g.CreatorID || isZaloBotType(types[p.id]))) {
			continue
		}
		if g != nil && slices.Contains(g.AdminIDs, p.id) {
			p.role = "Phó nhóm"
			deputies = append(deputies, p)
		} else {
			p.role = "Thành viên"
			members = append(members, p)
		}
	}
	byName := func(a, b personChoice) int { return strings.Compare(a.name, b.name) }
	slices.SortStableFunc(deputies, byName)
	slices.SortStableFunc(members, byName)
	return append(deputies, members...)
}

func ownerAdminPanel(i int) {
	gid, name := groups.rows[i].ID, people[i].name
	back := func() { groupOptions(i) }
	reload := func() { ownerAdminPanel(i) }
	d := newSheet("Trưởng & phó nhóm · "+name, back)
	var peers []personChoice
	for j, r := range groups.rows {
		if r.Direct {
			peers = append(peers, personChoice{slot: j, id: model.ID(strings.TrimPrefix(r.ID.String(), "u")), name: people[j].name, avatar: r.Avatar})
		}
	}
	d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
		g, err := c.Group.GetInfo(ctx, gid)
		if err != nil {
			return nil, err
		}
		if g == nil || g.GroupID.StripGroupPrefix() != gid.StripGroupPrefix() || !validID(g.CreatorID) {
			return nil, errGroupIdentity
		}
		list := groupRoster(g, peers)
		_, _ = hydrateMissingMembers(ctx, c, list, 0, min(len(list), rosterPageSize))
		me := c.SelfID()
		owner := g.CreatorID == me
		return func() {
			if desc := strings.TrimSpace(g.Desc); desc != "" {
				d.add("outline-info", "Mô tả nhóm", desc, func() {
					openGroupDescriptionSheet(name, desc, reload)
				})
			}
			if owner {
				var regular []personChoice
				for _, p := range list {
					if validID(p.id) && p.id != me && p.id != g.CreatorID && !slices.Contains(g.AdminIDs, p.id) && !isZaloBotMember(g, p.id) {
						regular = append(regular, p)
					}
				}
				d.add("icon-outline-admin", "Thêm phó nhóm", fmt.Sprintf("%d thành viên đủ điều kiện", len(regular)), func() {
					if len(regular) == 0 {
						d.status = "Không có thành viên để bổ nhiệm phó nhóm"
						return
					}
					chooseMany("Thêm phó nhóm", regular, nil, reload, func(chosen []personChoice) {
						_, names := selectionSummary(chosen)
						x := sheet
						confirm("Thêm phó nhóm", fmt.Sprintf("Bổ nhiệm %d phó nhóm cho %s?%s", len(chosen), name, names), func() {
							if sheet != x {
								return
							}
							x.async(true, func(ctx context.Context, c *zalo.Client) (func(), error) {
								report, err := executeGroupBatch(ctx, c, gid, name, batchAddDeputy, chosen)
								if err != nil {
									if msg := groupErrorMessage(err); msg != "" {
										return func() { x.status = msg }, nil
									}
									return nil, err
								}
								return func() { showBatchReport(report, reload) }, nil
							})
						})
					})
				})
				d.add("crown", "Chuyển quyền trưởng nhóm", "Chọn trưởng nhóm mới từ danh sách hiện tại", func() {
					transferLeaderSheet(i, g, list, reload)
				})
			} else {
				d.status = "Chỉ trưởng nhóm mới có thể bổ nhiệm phó nhóm hoặc chuyển quyền."
			}
			for _, p := range list {
				if p.id == g.CreatorID {
					role := "Trưởng nhóm"
					if p.id == me {
						role = "Trưởng nhóm · Bạn"
					}
					d.add("crown", p.name, role, nil)
				}
			}
			for _, p := range list {
				if p.id != g.CreatorID && slices.Contains(g.AdminIDs, p.id) {
					member := p
					role := "Phó nhóm"
					if member.id == me {
						role = "Phó nhóm · Bạn"
					}
					var pick func()
					if owner && member.id != me {
						pick = func() {
							x := newSheet(member.name, reload)
							x.remove("Gỡ quyền phó nhóm", func() {
								groupWriteAction(x, "Gỡ quyền phó nhóm", "Xóa quyền phó nhóm của "+member.name+"?", func(ctx context.Context, c *zalo.Client) error {
									return removeDeputyChecked(ctx, c, gid, member.id)
								}, reload)
							})
						}
					}
					d.add("icon-outline-admin", member.name, role, pick)
				}
			}
		}, nil
	})
}

func transferLeaderSheet(i int, g *model.GroupInfo, roster []personChoice, back func()) {
	gid, name := groups.rows[i].ID, people[i].name
	var me model.ID
	if online != nil && online.c != nil {
		me = online.c.SelfID()
	}
	candidates := sortOwnerTransferCandidates(g, me, roster)
	d := newSheet("Chuyển quyền trưởng nhóm", back)
	d.hint, d.search = "Tìm thành viên", true
	if len(candidates) == 0 {
		d.status = "Không có thành viên nào để chuyển quyền trưởng nhóm"
		return
	}
	expectedVer := ""
	if g != nil {
		expectedVer = g.Version
	}
	for _, p := range candidates {
		member := p
		icon := "tab-contact"
		if member.role == "Phó nhóm" {
			icon = "icon-outline-admin"
		}
		d.add(icon, member.name, member.role, func() {
			detail := fmt.Sprintf("Chuyển quyền trưởng nhóm “%s” cho %s?\nBạn sẽ trở thành thành viên thường.", name, member.name)
			groupWriteAction(d, "Chuyển quyền trưởng nhóm", detail, func(ctx context.Context, c *zalo.Client) error {
				return transferGroupOwner(ctx, c, gid, member.id, expectedVer)
			}, back)
		})
	}
}

// --- Tokenized Clickable Group Descriptions ---

type groupDescToken struct {
	Text   string
	Target string // non-empty when clickable (link, zalo.me/g/..., phone, email, zalo://)
}

// tokenizeGroupDescription splits a group description into plain text and
// clickable link/phone/email/zalo:// tokens for in-app routing via routeLink.
func tokenizeGroupDescription(desc string) []groupDescToken {
	desc = strings.TrimSpace(desc)
	if desc == "" {
		return nil
	}
	var out []groupDescToken
	lines := strings.Split(desc, "\n")
	for li, line := range lines {
		if li > 0 {
			out = append(out, groupDescToken{Text: "\n"})
		}
		parts := strings.SplitAfter(line, " ")
		for _, tok := range parts {
			raw := strings.TrimSuffix(tok, " ")
			space := ""
			if strings.HasSuffix(tok, " ") {
				space = " "
			}
			if pref, linkText, suff, target, ok := extractInlineLinkToken(raw); ok {
				if pref != "" {
					out = append(out, groupDescToken{Text: pref})
				}
				out = append(out, groupDescToken{Text: linkText, Target: target})
				if suff+space != "" {
					out = append(out, groupDescToken{Text: suff + space})
				}
				continue
			}
			if tok != "" {
				out = append(out, groupDescToken{Text: tok})
			}
		}
	}
	return out
}

func openGroupDescriptionSheet(groupName, desc string, back func()) {
	title := "Mô tả nhóm"
	if strings.TrimSpace(groupName) != "" {
		title = "Mô tả · " + groupName
	}
	d := newSheet(title, back)
	d.add("outline-info", "Mô tả nhóm", strings.TrimSpace(desc), func() {
		copyText(strings.TrimSpace(desc))
		notice("Đã sao chép mô tả nhóm")
	})
	seen := map[string]bool{}
	for _, tok := range tokenizeGroupDescription(desc) {
		if tok.Target == "" || seen[tok.Target] {
			continue
		}
		seen[tok.Target] = true
		target := tok.Target
		label := tok.Text
		icon := "icon-outline-link"
		if isZaloGroupInviteURL(target) {
			icon = "Group_24_Line"
		} else if _, _, isPhone := parseZaloPhoneLink(target); isPhone {
			icon = "Call_24_Line"
		} else if strings.HasPrefix(strings.ToLower(target), "mailto:") {
			icon = "Mail_24_Line"
		}
		d.add(icon, label, target, func() {
			dismissSheet()
			routeLink(target)
		})
	}
}

// --- Invite Link Lifecycle & Community Quota / Upgrade (F-098) ---

func validateGroupInviteLink(raw string) (string, error) {
	canonical, ok := normalizeZaloGroupLink(raw)
	if !ok {
		return "", errInvalidInviteLink
	}
	return canonical, nil
}

func linkIsActive(l *model.GroupLink, nowMS int64) (active bool, expired bool) {
	if l == nil || l.Link == "" || l.Enabled == 0 {
		return false, false
	}
	if l.ExpirationDate > 0 {
		exp := l.ExpirationDate
		if exp < 1e11 {
			exp *= 1000
		}
		if exp < nowMS {
			return false, true
		}
	}
	return true, false
}

func toggleGroupLink(ctx context.Context, c *zalo.Client, gid model.ID, enable bool) (*model.GroupLink, error) {
	if _, err := adminInfo(ctx, c, gid, false); err != nil {
		return nil, err
	}
	if enable {
		return c.Group.ResetLink(ctx, gid)
	}
	if err := c.Group.DisableLink(ctx, gid); err != nil {
		return nil, err
	}
	return &model.GroupLink{Enabled: 0}, nil
}

func resetGroupLinkChecked(ctx context.Context, c *zalo.Client, gid model.ID) (*model.GroupLink, error) {
	if _, err := adminInfo(ctx, c, gid, false); err != nil {
		return nil, err
	}
	return c.Group.ResetLink(ctx, gid)
}

func previewGroupByLink(ctx context.Context, c *zalo.Client, rawLink string) (*model.GroupInfo, error) {
	if c == nil || c.Group == nil {
		return nil, errGroupIdentity
	}
	link, err := validateGroupInviteLink(rawLink)
	if err != nil {
		return nil, err
	}
	info, err := c.Group.GetInfoByLinkAll(ctx, link)
	if err != nil {
		return nil, err
	}
	if info == nil || strings.TrimSpace(info.Name) == "" {
		return nil, errGroupIdentity
	}
	return info, nil
}

type groupJoinResult struct {
	GroupID         model.ID
	GroupName       string
	PendingApproval bool
	AlreadyMember   bool
	Raw             json.RawMessage
}

func joinGroupByLinkChecked(ctx context.Context, c *zalo.Client, rawLink string, preview *model.GroupInfo) (groupJoinResult, error) {
	if c == nil || c.Group == nil {
		return groupJoinResult{}, errGroupIdentity
	}
	link, err := validateGroupInviteLink(rawLink)
	if err != nil {
		return groupJoinResult{}, err
	}
	res := groupJoinResult{}
	if preview != nil {
		res.GroupID = model.ID(preview.GroupID.StripGroupPrefix())
		res.GroupName = preview.Name
	}
	raw, err := c.Group.JoinByLink(ctx, link)
	if err != nil {
		if zalo.IsGroupJoinWaitingApproval(err) {
			res.PendingApproval = true
			return res, nil
		}
		if zalo.IsGroupJoinAlreadyMember(err) {
			res.AlreadyMember = true
			return res, nil
		}
		return groupJoinResult{}, err
	}
	res.Raw = raw
	if preview != nil && preview.Setting.JoinAppr != 0 {
		res.PendingApproval = true
	}
	if m := boardObject(decodeObject(raw)); m != nil {
		if id := model.ID(model.ID(field(m, "groupId", "grid", "id")).StripGroupPrefix()); validID(id) {
			res.GroupID = id
		}
		if name := field(m, "name", "groupName"); name != "" {
			res.GroupName = name
		}
		if cloudFlag(m["pending"]) || cloudFlag(m["isPending"]) || cloudFlag(m["joinAppr"]) || field(m, "status") == "pending" {
			res.PendingApproval = true
		}
		if cloudFlag(m["alreadyMember"]) || field(m, "status") == "already_joined" {
			res.AlreadyMember = true
		}
	}
	return res, nil
}

type communityQuotaStatus struct {
	IsCommunity    bool
	IsOwner        bool
	CanUpgrade     bool
	Quota          int
	Used           int
	Remaining      int
	MaxMembers     int
	CurrentMembers int
	NeedKYC        bool
	Reason         string
	Raw            json.RawMessage
}

func parseCommunityQuotaResponse(raw json.RawMessage, status *communityQuotaStatus) {
	m := boardObject(decodeObject(raw))
	// Numerical counters alone cannot authorize the upgrade.
	status.CanUpgrade = string(m["canUpgr"]) == "true" || string(m["canUpgr"]) == "1"
	if q := int(boardNumber(m, "quota", boardNumber(m, "maxCommunity", boardNumber(m, "limit", -1)))); q >= 0 {
		status.Quota = q
	}
	if u := int(boardNumber(m, "used", boardNumber(m, "usedQuota", boardNumber(m, "current", boardNumber(m, "totalCommunity", -1))))); u >= 0 {
		status.Used = u
	}
	if rem := int(boardNumber(m, "remaining", boardNumber(m, "remain", -1))); rem >= 0 {
		status.Remaining = rem
	} else if status.Quota > 0 {
		status.Remaining = max(0, status.Quota-status.Used)
	}
	if mm := int(boardNumber(m, "maxMember", boardNumber(m, "max_expand_member", boardNumber(m, "memberLimit", -1)))); mm > 0 {
		status.MaxMembers = mm
	}
	if cloudFlag(m["needKyc"]) || cloudFlag(m["needVerify"]) || cloudFlag(m["requireKyc"]) {
		status.NeedKYC = true
	}
	if rawCan, ok := m["canUpgrade"]; ok && !cloudFlag(rawCan) {
		status.CanUpgrade = false
	}
	if rawElig, ok := m["eligible"]; ok && !cloudFlag(rawElig) {
		status.CanUpgrade = false
	}
	if msg := field(m, "error_message_localize", "reason", "message"); msg != "" && status.Reason == "" {
		status.Reason = msg
	}
}

func inspectCommunityUpgrade(ctx context.Context, c *zalo.Client, gid model.ID) (*communityQuotaStatus, error) {
	if c == nil || c.Group == nil {
		return nil, errGroupIdentity
	}
	g, err := c.Group.GetInfo(ctx, gid)
	if err != nil {
		return nil, err
	}
	if g == nil || g.GroupID.StripGroupPrefix() != gid.StripGroupPrefix() || !validID(c.SelfID()) || !validID(g.CreatorID) {
		return nil, errGroupIdentity
	}
	status := &communityQuotaStatus{
		IsCommunity:    isCommunityGroup(g),
		IsOwner:        g.CreatorID == c.SelfID(),
		MaxMembers:     g.MaxMember,
		CurrentMembers: groupMemberCount(g),
		Remaining:      -1,
	}
	if status.IsCommunity {
		status.CanUpgrade = false
		status.Reason = "Nhóm này đã là cộng đồng."
		return status, nil
	}
	if !status.IsOwner {
		status.CanUpgrade = false
		status.Reason = "Chỉ trưởng nhóm mới có thể nâng cấp lên cộng đồng."
		return status, nil
	}
	if groupHasZaloBot(g) {
		status.CanUpgrade = false
		status.Reason = groupCodeMessage(33333)
		return status, nil
	}
	raw, err := c.Group.GetCommunityQuota(ctx, gid)
	if err != nil {
		return nil, err
	}
	status.Raw = raw
	parseCommunityQuotaResponse(raw, status)
	if status.NeedKYC {
		status.CanUpgrade = false
		if status.Reason == "" {
			status.Reason = "Định danh tài khoản của bạn để tiếp tục nâng cấp cộng đồng."
		}
	} else if (status.Quota > 0 && status.Used >= status.Quota) || status.Remaining == 0 {
		status.CanUpgrade = false
		if status.Reason == "" {
			status.Reason = "Tài khoản đã đạt giới hạn số lượng cộng đồng."
		}
	} else if !status.CanUpgrade && status.Reason == "" {
		status.Reason = "Chưa đủ điều kiện nâng cấp lên cộng đồng."
	}
	if status.CanUpgrade {
		// The profile verification status uses VERIFIED = 1. The OA
		// badge on a group member is independent of this check.
		raw, err := c.Profile.GetVerificationStatus(ctx)
		if err != nil {
			return nil, err
		}
		var verification struct {
			Status *int `json:"status"`
		}
		if json.Unmarshal(decodeObject(raw), &verification) != nil || verification.Status == nil {
			status.CanUpgrade = false
			status.Reason = "Không xác định được trạng thái định danh tài khoản."
		} else if *verification.Status != 1 {
			status.CanUpgrade = false
			status.NeedKYC = true
			status.Reason = "Định danh tài khoản của bạn để tiếp tục nâng cấp cộng đồng."
		}
	}
	return status, nil
}

func upgradeGroupToCommunity(ctx context.Context, c *zalo.Client, gid model.ID) (json.RawMessage, error) {
	status, err := inspectCommunityUpgrade(ctx, c, gid)
	if err != nil {
		return nil, err
	}
	if status.IsCommunity {
		return nil, errCommunityAlready
	}
	if !status.IsOwner {
		return nil, errGroupOwnerRequired
	}
	if !status.CanUpgrade {
		if status.Reason == groupCodeMessage(33333) {
			return nil, errCommunityHasBot
		}
		if (status.Quota > 0 && status.Used >= status.Quota) || status.Remaining == 0 {
			return nil, errCommunityQuotaExhausted
		}
		return nil, errCommunityUpgradeBlocked
	}
	return c.Group.UpgradeCommunity(ctx, gid)
}

func communityUpgrade(i int) {
	gid, name := groups.rows[i].ID, people[i].name
	back := func() { groupOptions(i) }
	again := func() { communityUpgrade(i) }
	d := newSheet("Nâng cấp lên cộng đồng", back)
	d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
		st, err := inspectCommunityUpgrade(ctx, c, gid)
		if err != nil {
			if msg := groupErrorMessage(err); msg != "" {
				return func() { d.status = msg }, nil
			}
			return nil, err
		}
		return func() {
			kind := "Nhóm thường"
			if st.IsCommunity {
				kind = "Cộng đồng"
				d.title = "Thông tin cộng đồng"
			}
			d.add("Community_16_Filled", name, fmt.Sprintf("%s · %d thành viên", kind, st.CurrentMembers), nil)
			if st.Quota > 0 {
				d.add("icon-outline-admin", "Hạn mức cộng đồng", fmt.Sprintf("Đã dùng %d / %d (còn %d)", st.Used, st.Quota, max(0, st.Quota-st.Used)), nil)
			}
			if st.MaxMembers > 0 {
				d.add("icon-outline-member", "Quy mô thành viên tối đa", fmt.Sprintf("%d thành viên", st.MaxMembers), nil)
			}
			if st.CanUpgrade {
				detail := fmt.Sprintf("Nâng cấp nhóm “%s” lên cộng đồng để mở rộng quy mô thành viên.", name)
				d.add("Community_Create_24_Line", "Nâng cấp lên cộng đồng", "Không thể hoàn tác về nhóm thường", func() {
					groupWriteAction(d, "Nâng cấp lên cộng đồng", detail, func(ctx context.Context, c *zalo.Client) error {
						_, err := upgradeGroupToCommunity(ctx, c, gid)
						return err
					}, func() {
						notice("Đã nâng cấp nhóm lên cộng đồng")
						again()
					})
				})
			} else if st.Reason != "" {
				d.status = st.Reason
				if reason := groupDecisionContent(boardObject(decodeObject(st.Raw))["content"], personChoice{}); reason != "" {
					d.status = reason
				}
			}
		}, nil
	})
}

// --- Silent Leave & Disband Validation (F-099) ---

func leaveGroupChecked(ctx context.Context, c *zalo.Client, gid model.ID, silent bool) error {
	return leaveGroupInMembership(ctx, c, gid, silent, nil)
}

func leaveGroupInMembership(ctx context.Context, c *zalo.Client, gid model.ID, silent bool, check *groupAvailability) error {
	g, err := departureGroupInfo(ctx, c, gid)
	if err != nil {
		return err
	}
	// Original Zalo PC rule: owner must transfer leader before leaving when other members remain.
	if g.CreatorID == c.SelfID() && groupMemberCount(g) > 1 {
		return errOwnerMustTransfer
	}
	// Upstream Zalo PC rule (pretty.js:124009-124190): Communities, >100 member groups,
	// and groups with lockViewMember=1 automatically force silent leave.
	if shouldAutoSilentLeave(g) {
		silent = true
	}
	if check != nil && !check.sameMembership() {
		return errStaleMemberTarget
	}
	return c.Group.Leave(ctx, gid, silent)
}

func markLeft(gid model.ID) {
	removeGroupFromSidebar(gid, true)
}

func removeGroupFromSidebar(gid model.ID, selectNext bool) {
	if groups == nil || groups.store == nil {
		return
	}
	gid = model.ID(gid.StripGroupPrefix())
	if !validID(gid) {
		return
	}
	dismissGroupDeparture(gid)
	closePopoutChat(findPopoutChatByThreadID(gid))
	groups.store.SetLeft(gid, true)
	if online != nil {
		online.removePeerGroup(gid)
		online.forgetGroupPolicy(gid)
		delete(online.pins, gid)
		if online.restore == gid {
			online.restore = ""
		}
		online.saver.dirty = true
		online.directory.next = time.Time{}
	}
	groups.refresh()
	if selected >= 0 && selected < len(groups.rows) && groups.rows[selected].ID == gid {
		if !selectNext {
			clearDepartedConversation(gid)
			return
		}
		// Raw store order also contains hidden conversations. A departure must
		// never select one implicitly or open its PIN prompt as a side effect.
		for _, slot := range groups.visible() {
			if slot >= 0 && slot < len(groups.rows) && !groups.rows[slot].Left && !hiddenChat(groups.rows[slot].ID) && chatAccess(groups.rows[slot].ID) {
				focusConversation(slot)
				// Choosing a replacement automatically is not a read gesture.
				if online != nil && selected == slot && online.current == groups.rows[slot].ID {
					online.passiveRestore = online.current
				}
				return
			}
		}
		clearDepartedConversation(gid)
	}
}

// A stable slot survives a membership change. Detach the UI and pending
// page request before switching away, so the last
// accessible group can be left without retaining its composer or opening a
// hidden replacement. The PC GroupWorker similarly removes the active
// conversation after LEAVE_GROUP (pretty.js:246183-246189,246567-246578).
func clearDepartedConversation(gid model.ID) {
	if local != nil {
		local.saveDraft()
	}
	if online != nil {
		online.saveDraft(gid, draft)
		online.resetTypingDebounce()
		// Invalidate in-flight pages before detaching from this thread. No
		// replacement fetch may run for the empty conversation ID.
		online.schedule("")
		online.due = time.Time{}
		online.restore, online.passiveRestore = "", ""
	}
	stickerSuggestionHide()
	composerTyping.stopForSwitch()
	closeAllComposerPopovers()
	clearComposerTray()
	resetComposerLinkPreview()
	clearTimelineTextSelection()
	closeMenu()
	draft, focus, findText, findPreedit = "", "", "", ""
	editor = draftEditor{}
	replyTo = nil
	searchInChat = false
	resetInChatSearchState()
	selected = -1
	groups.store.Select(-1)
	groups.selection = nil
	groups.page, groups.history, groups.board = nil, nil, nil
	groups.pageError = nil
	groups.lastSelected = -1
	groups.lastReceived, groups.lastRecall, groups.incomingAtBottom = 0, 0, 0
	groups.older = -1
	groups.highlightID = ""
	groups.syncing = false
	groups.resetScroll()
	infoOpen, compactShowChat = false, false
	hits = nil
	resetRightPanel()
}

// Exact case-sensitive, diacritic-sensitive match against group name.
func validateDisbandName(typed, expected string) bool {
	if typed == "" || strings.TrimSpace(expected) == "" {
		return false
	}
	return typed == expected
}

func disbandGroupChecked(ctx context.Context, c *zalo.Client, gid model.ID, typedName, expectedName string) error {
	if !validateDisbandName(typedName, expectedName) {
		return errDisbandNameMismatch
	}
	g, err := adminInfo(ctx, c, gid, true)
	if err != nil {
		return err
	}
	if !validateDisbandName(typedName, g.Name) || g.Name != expectedName {
		return errGroupNameChanged
	}
	return c.Group.Disperse(ctx, gid)
}

func disbandGroup(i int, gid model.ID, name string) {
	form("Giải tán nhóm", "Nhập chính xác tên nhóm để tiếp tục", "", "Tiếp tục", func() { manageRoster(i) }, func(input string) {
		if sheet == nil {
			return
		}
		// Use raw sheet.input to forbid leading/trailing whitespace drift while still matching exact group name.
		rawInput := input
		if sheet.input != "" {
			rawInput = sheet.input
		}
		if !validateDisbandName(rawInput, name) {
			sheet.status = "Tên chưa trùng khớp chính xác với tên nhóm"
			return
		}
		groupWriteAction(sheet, "Giải tán nhóm", name+"\nMời tất cả mọi người rời nhóm và xóa tin nhắn? Nhóm đã giải tán sẽ KHÔNG THỂ khôi phục.", func(ctx context.Context, c *zalo.Client) error {
			return disbandGroupChecked(ctx, c, gid, rawInput, name)
		}, func() { markLeft(gid); notice("Đã giải tán nhóm") })
	})
	sheet.add("icon-outline-member", name, "Chỉ trưởng nhóm có thể giải tán nhóm", nil)
}

func multiInvitePeer(uid model.ID, name string, back func()) {
	var list []personChoice
	for j, r := range groups.rows {
		gid := model.ID(r.ID.StripGroupPrefix())
		if !hiddenChat(r.ID) && !r.Direct && !r.Left && validID(gid) {
			list = append(list, personChoice{id: gid, name: people[j].name})
		}
	}
	chooseMany("Mời vào nhóm", list, nil, back, func(chosen []personChoice) {
		d := sheet
		ids, names := selectionSummary(chosen)
		confirm("Mời vào nhóm", fmt.Sprintf("Mời %s vào %d nhóm?%s", name, len(ids), names), func() {
			if d != sheet {
				return
			}
			d.async(true, func(ctx context.Context, c *zalo.Client) (func(), error) {
				if uid == c.SelfID() || !validID(uid) {
					return nil, errors.New("invalid member")
				}
				raw, e := c.Group.MultiInvite(ctx, ids, uid, -1, 0)
				result := boardObject(decodeObject(raw))
				return func() { multiInviteResults(name, chosen, result, back) }, e
			})
		})
	})
}

func multiInviteResults(name string, list []personChoice, result object, back func()) {
	d := newSheet("Kết quả mời vào nhóm", back)
	messages, failures := boardObject(result["grid_message_map"]), boardObject(result["grid_error_map"])
	count := 0
	for _, p := range list {
		key := p.id.String()
		status := "Chưa có xác nhận từ máy chủ"
		entry := boardObject(messages[key])
		code := boardNumber(entry, "error_code", -999999)
		if raw := failures[key]; len(raw) > 0 {
			if v := boardObject(raw); v != nil {
				code = boardNumber(v, "error_code", -999999)
			} else {
				code = boardNumber(failures, key, -999999)
			}
		}
		if code == 0 {
			status = "Đã ghi nhận lời mời"
			count++
		} else if code != -999999 {
			status = fmt.Sprintf("Không thành công · Mã %d", code)
		}
		d.add("icon-outline-member", p.name, status, nil)
	}
	d.title = fmt.Sprintf("Đã ghi nhận %d/%d · %s", count, len(list), name)
}

func multiKickPeerChecked(ctx context.Context, c *zalo.Client, groupIDs []model.ID, uid model.ID) (object, error) {
	if c == nil || c.Group == nil || !validID(uid) || uid == c.SelfID() || len(groupIDs) == 0 {
		return nil, errInvalidGroupTarget
	}
	allowed := make([]model.ID, 0, len(groupIDs))
	denied := make(map[string]int)
	for _, gid := range groupIDs {
		clean := model.ID(gid.StripGroupPrefix())
		if !validID(clean) {
			continue
		}
		g, err := adminInfo(ctx, c, clean, false)
		if err != nil {
			if code := apiErrorCode(err); code != 0 {
				denied[clean.String()] = code
			} else {
				denied[clean.String()] = 166
			}
			continue
		}
		if !canManageGroupTarget(g, c.SelfID(), uid) {
			denied[clean.String()] = 166
			continue
		}
		allowed = append(allowed, clean)
	}
	result := object{}
	if len(allowed) > 0 {
		raw, err := c.Group.MultiKick(ctx, allowed, []model.ID{uid})
		if err != nil {
			return nil, err
		}
		if parsed := boardObject(decodeObject(raw)); parsed != nil {
			result = parsed
		}
	}
	if len(denied) > 0 {
		failures := boardObject(result["grid_error_map"])
		if failures == nil {
			failures = object{}
		}
		for gid, code := range denied {
			b, _ := json.Marshal(code)
			failures[gid] = b
		}
		b, _ := json.Marshal(failures)
		result["grid_error_map"] = b
	}
	return result, nil
}

func multiKickPeer(uid model.ID, name string, back func()) {
	var list []personChoice
	for j, r := range groups.rows {
		gid := model.ID(r.ID.StripGroupPrefix())
		if !hiddenChat(r.ID) && !r.Direct && !r.Left && validID(gid) {
			list = append(list, personChoice{id: gid, name: people[j].name})
		}
	}
	chooseMany("Xóa khỏi nhiều nhóm", list, nil, back, func(chosen []personChoice) {
		d := sheet
		ids, names := selectionSummary(chosen)
		confirm("Xóa khỏi nhiều nhóm", fmt.Sprintf("Xóa %s khỏi %d nhóm?%s", name, len(ids), names), func() {
			if d != sheet {
				return
			}
			d.async(true, func(ctx context.Context, c *zalo.Client) (func(), error) {
				result, err := multiKickPeerChecked(ctx, c, ids, uid)
				if err != nil {
					if msg := groupErrorMessage(err); msg != "" {
						return func() { d.status = msg }, nil
					}
					return nil, err
				}
				return func() { multiKickResults(name, chosen, result, back) }, nil
			})
		})
	})
}

func multiKickResults(name string, list []personChoice, result object, back func()) {
	d := newSheet("Kết quả xóa khỏi nhóm", back)
	messages, failures := boardObject(result["grid_message_map"]), boardObject(result["grid_error_map"])
	count := 0
	for _, p := range list {
		key := p.id.String()
		status := "Chưa có xác nhận từ máy chủ"
		entry := boardObject(messages[key])
		code := boardNumber(entry, "error_code", -999999)
		if raw := failures[key]; len(raw) > 0 {
			if v := boardObject(raw); v != nil {
				code = boardNumber(v, "error_code", -999999)
			} else {
				code = boardNumber(failures, key, -999999)
			}
		}
		if code == 0 {
			status = "Đã xóa khỏi nhóm"
			count++
		} else if code != -999999 {
			if msg := groupCodeMessage(int(code)); msg != "" {
				status = fmt.Sprintf("%s (%d)", msg, code)
			} else {
				status = fmt.Sprintf("Không thành công · Mã %d", code)
			}
		}
		d.add("icon-outline-member", p.name, status, nil)
	}
	d.title = fmt.Sprintf("Đã xóa khỏi %d/%d nhóm · %s", count, len(list), name)
}
