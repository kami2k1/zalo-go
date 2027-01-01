package desktop

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"golang.org/x/text/collate"
	"golang.org/x/text/language"
	"zalo-go/internal/inbox"
)

const (
	blockedListPageSize  = 50
	mutualGroupsPageSize = 20
)

func requestFriend(id model.ID, name string, back func()) {
	id = normalizeUserID(id)
	if online == nil || online.c == nil || id == "" || isSelfOrCloudUID(id) {
		return
	}
	if contactRelations.isBlocked(id) {
		notice("Người dùng này đang nằm trong danh sách chặn")
		return
	}
	form("Kết bạn · "+name, "Lời chào", "Xin chào, mình kết bạn nhé!", "Gửi lời mời", back, func(text string) {
		if utf8.RuneCountInString(text) > 150 {
			sheet.status = "Lời chào tối đa 150 ký tự"
			return
		}
		writeAction(sheet, "Gửi lời mời kết bạn?", name+"\n"+text, func(ctx context.Context, c *zalo.Client) error {
			_, e := c.Friend.SendRequest(ctx, zalo.FriendRequestReq{ToUID: id, Message: text})
			return e
		}, func() { notice("Đã gửi lời mời kết bạn") })
	})
}

func friendRequestMessage(r object) (string, int64) {
	var msg string
	var ts int64
	if info := boardObject(r["recommInfo"]); info != nil {
		msg = field(info, "message", "sourceName", "description")
	}
	if freq := boardObject(r["fReqInfo"]); freq != nil {
		if msg == "" {
			msg = field(freq, "message", "msg", "content")
		}
		ts = boardNumber(freq, "time", boardNumber(freq, "ts", 0))
	} else if msg == "" {
		msg = field(r, "fReqInfo")
	}
	if msg == "" {
		msg = field(r, "message", "friendRequestMsg")
	}
	if ts == 0 {
		ts = boardNumber(r, "recommTime", boardNumber(r, "time", 0))
	}
	if ts > 0 && ts < 1e11 {
		ts *= 1000
	}
	return strings.TrimSpace(msg), ts
}

func recommendationData(r object) (object, string, bool) {
	if data := boardObject(r["dataInfo"]); data != nil {
		if k := field(r, "recommItemType"); k != "" && k != "1" {
			return nil, "", false
		}
		r = data
	}
	desc, _ := friendRequestMessage(r)
	typ := field(r, "recommType", "friendRequestType")
	_, hasFreq := r["fReqInfo"]
	pending := typ == "2" || typ == "" && (hasFreq || field(r, "type", "action") == "req" || cloudFlag(r["isRequest"]))
	if !pending && typ != "1" {
		return nil, "", false
	}
	return r, desc, pending
}

// --- Phone / @username Lookup (F-089) ---

// normalizeLookupInput matches Zalo PC phone/@username lookup rules:
// leading '@' forces username search; Vietnamese domestic numbers starting with
// '0' are normalized via zalo.NormalizeVNPhone (compact-app-pc.pretty.js:303431).
func normalizeLookupInput(raw string) (key string, isUsername bool, ok bool) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", false, false
	}
	if strings.HasPrefix(v, "@") {
		u := strings.TrimSpace(v[1:])
		if u == "" || strings.ContainsAny(u, " \t\r\n") {
			return "", true, false
		}
		return u, true, true
	}
	norm := zalo.NormalizeVNPhone(v)
	if norm == "" {
		return "", false, false
	}
	if strings.Trim(norm, "0123456789") != "" {
		if strings.ContainsAny(v, " \t\r\n") {
			return "", true, false
		}
		return v, true, true
	}
	if len(norm) < 7 || len(norm) > 15 {
		return "", false, false
	}
	if !strings.HasPrefix(v, "+") && strings.HasPrefix(norm, "0") && (len(norm) == 9 || len(norm) == 11) {
		norm = "84" + norm[1:]
	}
	return norm, false, true
}

// normalizeUserProfile normalizes UID and validates avatar URLs.
// Snake_case and camelCase wire fields are decoded natively by zalo-api's
// model.UserProfile.UnmarshalJSON.
func normalizeUserProfile(p *model.UserProfile) *model.UserProfile {
	if p == nil {
		return nil
	}
	out := *p
	if out.UID.IsEmpty() && len(out.Raw) > 0 {
		var decoded model.UserProfile
		if json.Unmarshal(decodeObject(out.Raw), &decoded) == nil {
			raw := out.Raw
			out = decoded
			out.Raw = raw
		}
	}
	out.UID = normalizeUserID(out.UID)
	if out.Avatar != "" && !avatarURL(out.Avatar) {
		out.Avatar = ""
	}
	return &out
}

type friendRelationStatus struct {
	IsFriend         bool
	IsRequesting     bool
	IsRequested      bool
	AddFriendPrivacy bool
	IsSeenFriendReq  bool
}

func decodeRequestStatus(raw json.RawMessage) friendRelationStatus {
	row := boardObject(decodeObject(raw))
	if row == nil {
		return friendRelationStatus{}
	}
	flag := func(keys ...string) bool {
		for _, k := range keys {
			if v, ok := row[k]; ok {
				if cloudFlag(v) || boardNumber(row, k, 0) > 0 {
					return true
				}
			}
		}
		return false
	}
	return friendRelationStatus{
		IsFriend:         flag("isFriend", "is_friend", "isFr", "is_fr"),
		IsRequesting:     flag("isRequesting", "is_requesting"),
		IsRequested:      flag("isRequested", "is_requested"),
		AddFriendPrivacy: flag("addFriendPrivacy", "add_friend_privacy"),
		IsSeenFriendReq:  flag("isSeenFriendReq", "is_seen_friend_req"),
	}
}

func lookupErrorMessage(err error) string {
	if err == nil {
		return ""
	}
	var apiErr *zalo.APIError
	if errors.As(err, &apiErr) {
		switch apiErr.ErrorCode {
		case 210, 212, 216, 302:
			return "Số điện thoại chưa đăng ký tài khoản hoặc không cho phép tìm kiếm."
		case 221:
			return "Bạn đã tìm kiếm quá nhiều lần. Vui lòng thử lại sau."
		case 312:
			return "Bạn đã vượt quá giới hạn tìm kiếm trong giờ."
		case 313:
			return "Bạn đã vượt quá giới hạn tìm kiếm trong ngày."
		case 219, 114, -148:
			return "Số điện thoại không hợp lệ."
		case zalo.CodeBlockedByUser:
			return "Không thể tìm kiếm tài khoản này do cài đặt chặn."
		}
	}
	if errors.Is(err, zalo.ErrStrangerLinkForbidden) {
		return "Không thể gửi liên kết cho người lạ."
	}
	if errors.Is(err, zalo.ErrBlockedByUser) {
		return "Không thể tìm kiếm tài khoản này do cài đặt chặn."
	}
	if errors.Is(err, zalo.ErrRateLimited) {
		return "Bạn đã tìm kiếm quá nhiều lần. Vui lòng thử lại sau."
	}
	return "Không tìm thấy tài khoản. Kiểm tra lại thông tin."
}

type contactLookupResult struct {
	Profile           *model.UserProfile
	Status            friendRelationStatus
	IsSelf            bool
	IsBlocked         bool
	PrivacyRestricted bool
	DisplayName       string
	Message           string
}

// lookupContact queries a peer by phone number or @username without ever
// auto-sending a friend request and without promoting strangers to friends.
func lookupContact(ctx context.Context, c *zalo.Client, rawQuery string) (contactLookupResult, error) {
	if c == nil || c.Friend == nil {
		return contactLookupResult{}, errors.New("friend service unavailable")
	}
	key, isUsername, ok := normalizeLookupInput(rawQuery)
	if !ok {
		return contactLookupResult{Message: "Nhập số điện thoại hợp lệ hoặc @tên tài khoản"}, errors.New("invalid lookup query")
	}
	var prof *model.UserProfile
	var err error
	if isUsername {
		prof, err = c.Friend.SearchByUsername(ctx, key)
	} else {
		prof, err = c.Friend.GetProfile(ctx, key, 0)
	}
	if err != nil {
		return contactLookupResult{Message: lookupErrorMessage(err)}, err
	}
	prof = normalizeUserProfile(prof)
	if prof == nil || prof.UID == "" {
		return contactLookupResult{Message: "Không tìm thấy tài khoản. Kiểm tra lại thông tin."}, errors.New("account not found")
	}
	res := contactLookupResult{
		Profile:     prof,
		DisplayName: profileLabel(prof),
	}
	if prof.UID == normalizeUserID(c.SelfID()) {
		res.IsSelf = true
		res.Message = "Đây là tài khoản của chính bạn"
		return res, nil
	}
	if prof.IsBlocked != 0 || contactRelations.isBlocked(prof.UID) {
		res.IsBlocked = true
		res.Message = "Tài khoản này đang nằm trong danh sách chặn"
		return res, nil
	}
	if prof.IsFr != 0 {
		res.Status.IsFriend = true
	}
	if ctx.Err() == nil {
		reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		rawStatus, stErr := c.Friend.GetRequestStatus(reqCtx, prof.UID)
		cancel()
		if stErr == nil {
			st := decodeRequestStatus(rawStatus)
			if st.IsFriend {
				res.Status.IsFriend = true
			}
			res.Status.IsRequesting = st.IsRequesting
			res.Status.IsRequested = st.IsRequested
			res.Status.AddFriendPrivacy = st.AddFriendPrivacy
			res.Status.IsSeenFriendReq = st.IsSeenFriendReq
			res.PrivacyRestricted = st.AddFriendPrivacy
		}
	}
	realName := profileLabel(prof)
	if realName != "" && realName != "Người dùng Zalo" {
		if res.Status.IsFriend {
			contactAliases.recordRealName(prof.UID, realName)
		} else {
			strangerDirectory.record(prof.UID, realName, prof.Avatar)
		}
	}
	res.DisplayName = contactAliases.resolveName(prof.UID, realName)
	switch {
	case res.Status.IsFriend:
		res.Message = "Đã là bạn bè"
	case res.Status.IsRequesting:
		res.Message = "Đã gửi lời mời kết bạn cho bạn"
	case res.Status.IsRequested:
		res.Message = "Đã gửi lời mời kết bạn"
	case res.PrivacyRestricted:
		res.Message = "Người dùng này chặn nhận lời mời kết bạn"
	default:
		res.Message = "Chưa kết bạn"
	}
	return res, nil
}

func openContactLookup(back func()) {
	if back == nil {
		back = directoryMenu
	}
	d := form("Thêm bạn", "Số điện thoại (cách nhau bằng dấu phẩy) hoặc @tên tài khoản", "", "Tìm kiếm", back, func(input string) {
		cur := sheet
		if cur == nil {
			return
		}
		if strings.ContainsAny(input, ",;\n") {
			parts := strings.FieldsFunc(input, func(r rune) bool { return r == ',' || r == ';' || r == '\n' })
			cur.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
				profs, err := lookupMultiplePhones(ctx, c, parts)
				if err != nil {
					return func() { cur.status = lookupErrorMessage(err) }, nil
				}
				return func() {
					showMultiLookupResults(profs, func() { openContactLookup(back) })
				}, nil
			})
			return
		}
		if _, _, ok := normalizeLookupInput(input); !ok {
			cur.status = "Nhập số điện thoại hợp lệ hoặc @tên tài khoản"
			return
		}
		cur.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
			res, err := lookupContact(ctx, c, input)
			if err != nil {
				return func() { cur.status = res.Message }, nil
			}
			return func() {
				showLookupResult(res, func() { openContactLookup(back) })
			}, nil
		})
	})
	d.rows = nil
}

func showMultiLookupResults(profs []*model.UserProfile, back func()) {
	x := newSheet(fmt.Sprintf("Kết quả tìm kiếm (%d)", len(profs)), back)
	for _, p := range profs {
		prof := p
		name := contactAliases.resolveName(prof.UID, profileLabel(prof))
		sub := "Chưa kết bạn"
		if prof.IsFr != 0 {
			sub = "Đã là bạn bè"
		}
		x.rows = append(x.rows, sheetRow{
			title:  name,
			detail: sub,
			image:  prof.Avatar,
			icon:   "tab-contact",
			pick: func() {
				showLookupResult(contactLookupResult{
					Profile:     prof,
					Status:      friendRelationStatus{IsFriend: prof.IsFr != 0},
					DisplayName: name,
					Message:     sub,
				}, func() { showMultiLookupResults(profs, back) })
			},
		})
	}
	if len(profs) == 0 {
		x.status = "Không tìm thấy tài khoản phù hợp"
	}
}

func showLookupResult(res contactLookupResult, back func()) {
	if res.Profile == nil {
		return
	}
	p := res.Profile
	name := res.DisplayName
	if name == "" {
		name = profileLabel(p)
	}
	x := newSheet(name, back)
	x.rows = append(x.rows, sheetRow{title: name, detail: res.Message, image: p.Avatar, icon: "tab-contact"})
	if res.IsSelf {
		return
	}
	if res.IsBlocked {
		x.add("icon-outline-block", "Bỏ chặn", "", func() {
			var arch *archive
			if online != nil {
				arch = online.archive
			}
			writeAction(x, "Bỏ chặn", name, func(ctx context.Context, c *zalo.Client) error {
				return unblockContact(ctx, c, arch, p.UID)
			}, back)
		})
		return
	}
	// Always allow opening a direct chat without auto-sending a friend request.
	x.add("tab-msg-act", "Nhắn tin", "Mở cuộc trò chuyện mà không tự gửi lời mời kết bạn", func() {
		dismissSheet()
		openDirectChat(p.UID, profileLabel(p), p.Avatar, res.Status.IsFriend)
	})
	switch {
	case res.Status.IsFriend:
		x.add("edit-name", "Đặt tên gợi nhớ", contactAliases.get(p.UID), func() {
			contactAliasEditorByUID(p.UID, name, func() { showLookupResult(res, back) })
		})
		x.add("icon-outline-nhom-chung", "Nhóm chung", "", func() {
			openMutualGroupsByUID(p.UID, name, 0, func() { showLookupResult(res, back) })
		})
		x.add("icon-outline-block", "Chặn xem nhật ký", "", func() {
			writeAction(x, "Chặn xem nhật ký", name, func(ctx context.Context, c *zalo.Client) error {
				return setBlockFeed(ctx, c, p.UID, true)
			}, back)
		})
	case res.Status.IsRequesting:
		x.add("outline-add-new-contact", "Đồng ý kết bạn", "", func() {
			writeAction(x, "Đồng ý kết bạn", name, func(ctx context.Context, c *zalo.Client) error {
				return acceptFriendRequest(ctx, c, groups.store, p.UID, profileLabel(p), p.Avatar)
			}, back)
		})
		x.remove("Từ chối lời mời", func() {
			writeAction(x, "Từ chối lời mời", name, func(ctx context.Context, c *zalo.Client) error {
				return rejectFriendRequest(ctx, c, p.UID)
			}, back)
		})
	case res.Status.IsRequested:
		x.remove("Thu hồi lời mời", func() {
			writeAction(x, "Thu hồi lời mời kết bạn?", name, func(ctx context.Context, c *zalo.Client) error {
				return undoSentFriendRequest(ctx, c, p.UID)
			}, back)
		})
	case !res.PrivacyRestricted:
		x.add("outline-add-new-contact", "Kết bạn", "", func() {
			requestFriend(p.UID, name, func() { showLookupResult(res, back) })
		})
	}
	x.add("icon-outline-sync", "Xác minh quan hệ bạn bè", "", func() {
		x.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
			var store *inbox.Store
			if groups != nil {
				store = groups.store
			}
			isFr, err := verifyFriendStatus(ctx, c, store, p.UID)
			if err != nil {
				return nil, err
			}
			return func() {
				res.Status.IsFriend = isFr
				if isFr {
					res.Message = "Đã là bạn bè"
				} else {
					res.Message = "Chưa kết bạn"
				}
				if groups != nil {
					groups.refresh()
				}
				showLookupResult(res, back)
			}, nil
		})
	})
	x.add("icon-outline-link", "Lấy mã QR liên hệ", "", func() {
		openContactQR(p.UID, name, func() { showLookupResult(res, back) })
	})
	x.remove("Báo xấu", func() {
		openReportAbuseSheet(p.UID, name, func() { showLookupResult(res, back) })
	})
}

func openContactQR(uid model.ID, name string, back func()) {
	uid = normalizeUserID(uid)
	if uid == "" {
		return
	}
	d := newSheet("Mã QR · "+name, back)
	d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
		qrs, err := fetchContactQRs(ctx, c, []model.ID{uid})
		if err != nil {
			return nil, err
		}
		link := qrs[uid]
		return func() {
			if link == "" {
				d.status = "Không có mã QR cho liên hệ này"
				return
			}
			d.add("icon-outline-link", "Sao chép liên kết QR", link, func() {
				copyText(link)
				notice("Đã sao chép liên kết QR")
			})
		}, nil
	})
}

func openReportAbuseSheet(uid model.ID, name string, back func()) {
	uid = normalizeUserID(uid)
	if uid == "" || isSelfOrCloudUID(uid) {
		return
	}
	d := newSheet("Báo xấu · "+name, back)
	for _, r := range []struct {
		code  int
		label string
	}{{1, "Nội dung nhạy cảm / làm phiền"}, {2, "Tin rác / quảng cáo"}, {3, "Lừa đảo / giả mạo"}} {
		reason := r
		d.add("icon-outline-block", reason.label, "", func() {
			writeAction(d, "Gửi báo xấu?", name+"\n"+reason.label, func(ctx context.Context, c *zalo.Client) error {
				return reportContactAbuse(ctx, c, uid, reason.code, reason.label)
			}, back)
		})
	}
}

// --- Incoming / Outgoing Requests & Friend Suggestions (F-090) ---

type friendRequestEntry struct {
	UID          model.ID
	DisplayName  string
	Avatar       string
	Message      string
	TimeMS       int64
	SourceCode   int
	SourceName   string
	MutualGroups int
	IsIncoming   bool
	IsSent       bool
	IsSuggestion bool
	HasGreeting  bool // Only a non-empty recommInfo.message enables accept/reject on a suggestion.
	Expired      bool
}

// JS subtraction with an absent key returns NaN, which Array.sort treats as a
// tie. Do not move known values across a missing key or use a non-transitive
// Go comparator. Within a run of missing sources PC still compares the names.
func sortFriendCenterRuns(rows []friendRequestEntry, known func(friendRequestEntry) bool, compare func(a, b friendRequestEntry) int) {
	for len(rows) > 1 {
		end := 1
		present := known(rows[0])
		for end < len(rows) && known(rows[end]) == present {
			end++
		}
		slices.SortStableFunc(rows[:end], compare)
		rows = rows[end:]
	}
}

func decodeRecommendations(raw json.RawMessage, selfID model.ID) (incoming []friendRequestEntry, suggestions []friendRequestEntry) {
	self := normalizeUserID(selfID)
	rows := objects(raw, "recommItems", "requests", "friendRequests", "friendReqs", "reqs", "requestList", "items", "list")
	// PC builds one recommFrObj per UID before splitting requests from suggestions.
	// Keep the first invitation or explicit message, otherwise use the latest item.
	type recommendation struct {
		data    object
		msg     string
		pending bool
	}
	byID := make(map[model.ID]recommendation, len(rows))
	order := make([]model.ID, 0, len(rows))
	for _, r := range rows {
		data, msg, pending := recommendationData(r)
		if data == nil {
			continue
		}
		uid := normalizeUserID(model.ID(field(data, "userId", "uid", "fid", "id")))
		if uid == "" || uid == self {
			continue
		}
		if prev, exists := byID[uid]; exists {
			if prev.pending || field(boardObject(prev.data["recommInfo"]), "message") != "" {
				continue
			}
		} else {
			order = append(order, uid)
		}
		byID[uid] = recommendation{data, msg, pending}
	}
	ordered := make([]friendRequestEntry, 0, len(order))
	for _, uid := range order {
		rec := byID[uid]
		data, msg, pending := rec.data, rec.msg, rec.pending
		name := strings.TrimSpace(field(data, "displayName", "display_name", "dName", "zaloName", "zalo_name", "name"))
		avatar := field(data, "avatar", "avt")
		if avatar != "" && !avatarURL(avatar) {
			avatar = ""
		}
		_, ts := friendRequestMessage(data)
		recommTime := boardNumber(data, "recommTime", 0)
		if t := cmp.Or(recommTime, boardNumber(data, "friendRequestFetchTime", 0)); t != 0 {
			ts = t
			if ts > 0 && ts < 1e11 {
				ts *= 1000
			}
		}
		expired := pending && recommTime == -1 && msg == ""
		if expired {
			msg = "Lời mời đã hết hạn"
		}
		srcCode := int(boardNumber(data, "recommSrc", -1))
		var srcName string
		info := boardObject(data["recommInfo"])
		if info != nil {
			srcCode = int(boardNumber(info, "source", -1))
			srcName = strings.TrimSpace(field(info, "sourceName", "description"))
		}
		if srcName == "" {
			srcName = strings.TrimSpace(field(data, "sourceName", "recommSrcName"))
		}
		mutual := int(boardNumber(data, "commonGroupCount", boardNumber(data, "numCommonGroups", boardNumber(data, "mutualGroups", 0))))
		if mutual == 0 && info != nil {
			mutual = int(boardNumber(info, "commonGroupCount", boardNumber(info, "numCommonGroups", boardNumber(info, "mutualGroups", 0))))
		}
		if name != "" {
			strangerDirectory.record(uid, name, avatar)
		}
		entry := friendRequestEntry{
			UID:          uid,
			DisplayName:  contactAliases.resolveName(uid, name),
			Avatar:       avatar,
			Message:      msg,
			TimeMS:       ts,
			SourceCode:   srcCode,
			SourceName:   srcName,
			MutualGroups: mutual,
			IsIncoming:   pending,
			IsSuggestion: !pending,
			HasGreeting:  field(info, "message") != "",
			Expired:      expired,
		}
		if entry.DisplayName == "" {
			entry.DisplayName = "Zalo · " + uid.String()
		}
		ordered = append(ordered, entry)
	}
	// getListRecommendedFriend sorts the entire set. getModelV2 then sorts
	// only incoming cards, preserving the source/name order when times tie.
	if len(ordered) > 1 {
		names := collate.New(language.Vietnamese)
		sortFriendCenterRuns(ordered, func(e friendRequestEntry) bool { return e.SourceCode >= 0 }, func(a, b friendRequestEntry) int {
			if a.SourceCode != b.SourceCode {
				return cmp.Compare(a.SourceCode, b.SourceCode)
			}
			return names.CompareString(a.DisplayName, b.DisplayName)
		})
	}
	for _, entry := range ordered {
		if src := boardNumber(byID[entry.UID].data, "friendSrc", 0); src > 0 {
			entry.SourceCode = int(src)
		}
		if entry.IsIncoming {
			incoming = append(incoming, entry)
		} else {
			suggestions = append(suggestions, entry)
		}
	}
	sortFriendCenterRuns(incoming, func(e friendRequestEntry) bool { return e.TimeMS != 0 }, func(a, b friendRequestEntry) int {
		return cmp.Compare(b.TimeMS, a.TimeMS)
	})
	return incoming, suggestions
}

// decodeSentRequests handles both array payloads and Zalo PC's UID-keyed map
// response from /api/friend/requested/list (compact-app-pc.pretty.js:573315).
func decodeSentRequests(raw json.RawMessage, selfID model.ID) []friendRequestEntry {
	self := normalizeUserID(selfID)
	rows := objects(raw, "requested", "requestedList", "sentList", "friends", "list", "items")
	if len(rows) == 0 {
		if root := boardObject(decodeObject(raw)); root != nil {
			// Check nested map container or direct UID-keyed map.
			containers := []object{root}
			for _, k := range []string{"requested", "requestedList", "sentList", "data"} {
				if sub := boardObject(decodeObject(root[k])); sub != nil {
					containers = append([]object{sub}, containers...)
					break
				}
			}
			for _, m := range containers {
				keys := make([]string, 0, len(m))
				for k := range m {
					keys = append(keys, k)
				}
				slices.Sort(keys)
				for _, k := range keys {
					sub := boardObject(m[k])
					if sub == nil {
						continue
					}
					if field(sub, "userId", "uid", "fid", "id") == "" && normalizeUserID(model.ID(k)) != "" {
						rawKey, _ := json.Marshal(k)
						sub["userId"] = rawKey
					}
					rows = append(rows, sub)
				}
				if len(rows) > 0 {
					break
				}
			}
		}
	}
	seen := make(map[model.ID]bool, len(rows))
	out := make([]friendRequestEntry, 0, len(rows))
	for _, r := range rows {
		uid := normalizeUserID(model.ID(field(r, "userId", "uid", "fid", "id")))
		if uid == "" || uid == self || seen[uid] {
			continue
		}
		seen[uid] = true
		name := strings.TrimSpace(field(r, "displayName", "display_name", "dName", "zaloName", "zalo_name", "name"))
		avatar := field(r, "avatar", "avt")
		if avatar != "" && !avatarURL(avatar) {
			avatar = ""
		}
		msg, ts := friendRequestMessage(r)
		if name != "" {
			strangerDirectory.record(uid, name, avatar)
		}
		shown := contactAliases.resolveName(uid, name)
		if shown == "" {
			shown = "Zalo · " + uid.String()
		}
		out = append(out, friendRequestEntry{
			UID:         uid,
			DisplayName: shown,
			Avatar:      avatar,
			Message:     msg,
			TimeMS:      ts,
			IsSent:      true,
		})
	}
	return out
}

func answerFriendRequest(ctx context.Context, c *zalo.Client, uid model.ID, accept bool) error {
	if c == nil || c.Friend == nil {
		return errors.New("friend service unavailable")
	}
	uid = normalizeUserID(uid)
	if uid == "" || uid == normalizeUserID(c.SelfID()) {
		return errors.New("invalid user id")
	}
	if accept {
		return c.Friend.Accept(ctx, uid)
	}
	return c.Friend.Reject(ctx, uid)
}

func acceptFriendRequest(ctx context.Context, c *zalo.Client, s *inbox.Store, uid model.ID, name, avatar string) error {
	uid = normalizeUserID(uid)
	if err := answerFriendRequest(ctx, c, uid, true); err != nil {
		return err
	}
	if online != nil && online.c == c {
		delete(online.friendRequests, uid)
	}
	recordAcceptedFriend(s, uid, name, avatar)
	return nil
}

func recordAcceptedFriend(s *inbox.Store, uid model.ID, name, avatar string) {
	realName := strings.TrimSpace(name)
	if realName != "" {
		contactAliases.recordRealName(uid, realName)
	}
	if s != nil {
		s.DescribeFriend(uid, contactAliases.resolveName(uid, realName), avatar)
	}
}

func rejectFriendRequest(ctx context.Context, c *zalo.Client, uid model.ID) error {
	uid = normalizeUserID(uid)
	if err := answerFriendRequest(ctx, c, uid, false); err != nil {
		return err
	}
	if online != nil && online.c == c {
		delete(online.friendRequests, uid)
	}
	return nil
}

func undoSentFriendRequest(ctx context.Context, c *zalo.Client, uid model.ID) error {
	if c == nil || c.Friend == nil {
		return errors.New("friend service unavailable")
	}
	uid = normalizeUserID(uid)
	if uid == "" || uid == normalizeUserID(c.SelfID()) {
		return errors.New("invalid user id")
	}
	return c.Friend.UndoRequest(ctx, uid)
}

func dismissFriendSuggestion(ctx context.Context, c *zalo.Client, uid model.ID) error {
	if c == nil || c.Friend == nil {
		return errors.New("friend service unavailable")
	}
	uid = normalizeUserID(uid)
	if uid == "" || uid == normalizeUserID(c.SelfID()) {
		return errors.New("invalid user id")
	}
	if err := c.Friend.RemoveRecommendV2(ctx, []model.ID{uid}); err != nil {
		return c.Friend.RemoveRecommend(ctx, uid)
	}
	return nil
}

func fetchFriendCenterLists(ctx context.Context, c *zalo.Client, markRead bool) (incoming, sent, suggestions []friendRequestEntry, err error) {
	if c == nil || c.Friend == nil {
		return nil, nil, nil, errors.New("friend service unavailable")
	}
	rawRec, errRec := c.Friend.ListRecommendsV2(ctx)
	rawSent, errSent := c.Friend.ListSentRequests(ctx)
	if errRec != nil && errSent != nil {
		return nil, nil, nil, errRec
	}
	selfID := c.SelfID()
	if errRec == nil {
		incoming, suggestions = decodeRecommendations(rawRec, selfID)
	}
	if errSent == nil {
		sent = decodeSentRequests(rawSent, selfID)
	}
	if ctx.Err() == nil {
		reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		if ts, tsErr := fetchLastReadContactTab(reqCtx, c); tsErr == nil && ts > 0 {
			contactsWorkspace.lastReadTabTS.Store(ts)
		}
		cancel()
	}
	// Enrich incoming requests & suggestions missing context hints via MultiGetContexts.
	var needCtx []model.ID
	for _, item := range incoming {
		if item.Message == "" && !item.Expired {
			needCtx = append(needCtx, item.UID)
		}
	}
	for _, item := range suggestions {
		if item.Message == "" {
			needCtx = append(needCtx, item.UID)
		}
	}
	if len(needCtx) > 0 && ctx.Err() == nil {
		reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		ctxs, ctxErr := fetchFriendContexts(reqCtx, c, needCtx)
		cancel()
		if ctxErr == nil && len(ctxs) > 0 {
			for i := range incoming {
				if incoming[i].Message == "" && ctxs[incoming[i].UID] != "" {
					incoming[i].Message = ctxs[incoming[i].UID]
				}
			}
			for i := range suggestions {
				if suggestions[i].Message == "" && ctxs[suggestions[i].UID] != "" {
					suggestions[i].Message = ctxs[suggestions[i].UID]
				}
			}
		}
	}
	if markRead && len(incoming) > 0 && ctx.Err() == nil {
		uids := make([]model.ID, 0, len(incoming))
		for _, item := range incoming {
			uids = append(uids, item.UID)
		}
		reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		_ = c.Friend.ReadRequests(reqCtx, uids)
		_ = c.Friend.ReadContactTab(reqCtx, time.Now().UnixMilli())
		cancel()
	}
	return incoming, sent, suggestions, nil
}

func openFriendRequestsSheet(tab string, back func()) {
	if back == nil {
		back = directoryMenu
	}
	title := "Lời mời kết bạn đã nhận"
	switch tab {
	case "sent":
		title = "Lời mời đã gửi"
	case "suggest":
		title = "Gợi ý kết bạn"
	default:
		tab = "incoming"
	}
	reload := func() { openFriendRequestsSheet(tab, back) }
	d := newSheet(title, back)
	d.hint, d.search = "Tìm theo tên", true
	d.add("icon-outline-sync", "Tải lại", "", reload)
	d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
		incoming, sent, suggestions, err := fetchFriendCenterLists(ctx, c, tab == "incoming")
		if err != nil {
			return nil, err
		}
		var list []friendRequestEntry
		switch tab {
		case "incoming":
			list = incoming
		case "sent":
			list = sent
		case "suggest":
			list = suggestions
		}
		return func() {
			seen := make(map[model.ID]bool, len(list))
			appendEntry := func(e friendRequestEntry) {
				if e.UID == "" || seen[e.UID] {
					return
				}
				seen[e.UID] = true
				d.rows = append(d.rows, sheetRow{
					title:  e.DisplayName,
					detail: e.Message,
					image:  e.Avatar,
					icon:   "tab-contact",
					pick: func() {
						x := newSheet(e.DisplayName, reload)
						if e.Message != "" {
							x.rows = append(x.rows, sheetRow{title: e.DisplayName, detail: e.Message, image: e.Avatar, icon: "tab-contact"})
						}
						switch tab {
						case "incoming":
							x.add("outline-add-new-contact", "Đồng ý kết bạn", "", func() {
								writeAction(x, "Đồng ý kết bạn", e.DisplayName, func(ctx context.Context, c *zalo.Client) error {
									return acceptFriendRequest(ctx, c, groups.store, e.UID, e.DisplayName, e.Avatar)
								}, func() { groups.refresh(); reload() })
							})
							x.remove("Từ chối lời mời", func() {
								writeAction(x, "Từ chối lời mời", e.DisplayName, func(ctx context.Context, c *zalo.Client) error {
									return rejectFriendRequest(ctx, c, e.UID)
								}, reload)
							})
						case "sent":
							x.remove("Thu hồi lời mời", func() {
								writeAction(x, "Thu hồi lời mời kết bạn?", e.DisplayName, func(ctx context.Context, c *zalo.Client) error {
									return undoSentFriendRequest(ctx, c, e.UID)
								}, reload)
							})
						case "suggest":
							x.add("outline-add-new-contact", "Kết bạn", e.Message, func() {
								requestFriend(e.UID, e.DisplayName, reload)
							})
							x.add("icon-outline-nhom-chung", "Nhóm chung", "", func() {
								openMutualGroupsByUID(e.UID, e.DisplayName, 0, reload)
							})
							x.remove("Bỏ qua gợi ý", func() {
								writeAction(x, "Bỏ qua gợi ý", e.DisplayName, func(ctx context.Context, c *zalo.Client) error {
									return dismissFriendSuggestion(ctx, c, e.UID)
								}, reload)
							})
						}
						x.add("tab-msg-act", "Nhắn tin", "", func() {
							dismissSheet()
							openDirectChat(e.UID, e.DisplayName, e.Avatar, false)
						})
					},
				})
			}
			for _, e := range list {
				appendEntry(e)
			}
			if tab == "incoming" && online != nil {
				for uid, msg := range online.friendRequests {
					uid = normalizeUserID(uid)
					if uid == "" || seen[uid] {
						continue
					}
					cachedName, cachedAvatar, _ := strangerDirectory.lookup(uid)
					if cachedName == "" {
						cachedName = "Zalo · " + uid.String()
					}
					appendEntry(friendRequestEntry{UID: uid, DisplayName: cachedName, Avatar: cachedAvatar, Message: msg, IsIncoming: true})
				}
			}
			if len(d.rows) == 1 {
				switch tab {
				case "incoming":
					d.status = "Chưa có lời mời kết bạn nào"
				case "sent":
					d.status = "Chưa có lời mời đã gửi"
				default:
					d.status = "Chưa có gợi ý kết bạn"
				}
			}
		}, nil
	})
}

// --- Block / Unblock & Best Friends / Active Friends (F-091) ---

type blockedContactEntry struct {
	UID         model.ID
	DisplayName string
	Avatar      string
}

type blockedListPage struct {
	Items      []blockedContactEntry
	HasMore    bool
	HasMoreSet bool
	Version    int64
	Page       int
}

// decodeBlockedPage decodes /api/friend/blocklistv2 exact Zalo PC response
// (`{"profiles": [...], "has_more": bool, "version": ...}`) plus fallbacks.
func decodeBlockedPage(raw json.RawMessage, page int, selfID model.ID) (blockedListPage, bool) {
	data := decodeObject(raw)
	if len(data) == 0 {
		return blockedListPage{}, false
	}
	self := normalizeUserID(selfID)
	out := blockedListPage{Page: max(1, page)}
	var env object
	var rows []object
	if json.Unmarshal(data, &env) == nil && env != nil {
		out.Version = boardNumber(env, "version", 0)
		if v, ok := env["has_more"]; ok {
			out.HasMore = cloudFlag(v)
			out.HasMoreSet = true
		} else if v, ok := env["hasMore"]; ok {
			out.HasMore = cloudFlag(v)
			out.HasMoreSet = true
		}
		found := false
		for _, k := range []string{"profiles", "users", "blockedUsers", "blockList", "blockedList", "list", "items"} {
			if rawList, ok := env[k]; ok && len(rawList) > 0 {
				var arr []json.RawMessage
				if json.Unmarshal(decodeObject(rawList), &arr) == nil {
					found = true
					for _, item := range arr {
						var obj object
						if json.Unmarshal(item, &obj) != nil {
							obj = object{"id": item}
						}
						if len(obj) > 0 {
							rows = append(rows, obj)
						}
					}
					break
				}
			}
		}
		if !found && env["profiles"] == nil && env["users"] == nil && env["has_more"] == nil && env["version"] == nil {
			return blockedListPage{}, false
		}
	} else {
		rows = objects(data)
		if rows == nil {
			var arr []json.RawMessage
			if json.Unmarshal(data, &arr) != nil {
				return blockedListPage{}, false
			}
		}
	}
	seen := make(map[model.ID]bool, len(rows))
	for _, r := range rows {
		uid := normalizeUserID(model.ID(field(r, "userId", "uid", "fid", "id")))
		if uid == "" || uid == self || seen[uid] {
			continue
		}
		seen[uid] = true
		name := strings.TrimSpace(field(r, "displayName", "display_name", "dName", "zaloName", "zalo_name", "name"))
		if name == "" {
			name = contactAliases.resolveName(uid, "Zalo · "+uid.String())
		}
		avatar := field(r, "avatar", "avt")
		if avatar != "" && !avatarURL(avatar) {
			avatar = ""
		}
		out.Items = append(out.Items, blockedContactEntry{UID: uid, DisplayName: name, Avatar: avatar})
	}
	return out, true
}

func fetchBlockedPage(ctx context.Context, c *zalo.Client, page, count int) (blockedListPage, error) {
	if c == nil || c.Friend == nil {
		return blockedListPage{}, errors.New("friend service unavailable")
	}
	if page <= 0 {
		page = 1
	}
	if count <= 0 {
		count = blockedListPageSize
	}
	raw, err := c.Friend.ListBlockedV2(ctx, zalo.FriendBlockListReq{Page: page, Count: count})
	if err != nil {
		return blockedListPage{}, err
	}
	res, ok := decodeBlockedPage(raw, page, c.SelfID())
	if !ok {
		return blockedListPage{}, errors.New("invalid blocked list response")
	}
	if !res.HasMoreSet {
		res.HasMore = len(res.Items) >= count
	}
	return res, nil
}

func fetchAllBlockedFriends(ctx context.Context, c *zalo.Client, a *archive) ([]blockedContactEntry, error) {
	var all []blockedContactEntry
	seen := make(map[model.ID]bool)
	var version int64
	for page := 1; page <= 20; page++ {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		res, err := fetchBlockedPage(ctx, c, page, blockedListPageSize)
		if err != nil {
			return nil, err
		}
		if res.Version > 0 {
			version = res.Version
		}
		before := len(seen)
		for _, item := range res.Items {
			if !seen[item.UID] {
				seen[item.UID] = true
				all = append(all, item)
			}
		}
		if !res.HasMore || len(res.Items) == 0 || len(seen) == before {
			break
		}
	}
	ids := make([]model.ID, 0, len(all))
	for _, item := range all {
		ids = append(ids, item.UID)
	}
	contactRelations.replaceBlocked(ids, version)
	_ = contactRelations.persist(a)
	return all, nil
}

func blockContact(ctx context.Context, c *zalo.Client, s *inbox.Store, a *archive, uid model.ID) error {
	if c == nil || c.Friend == nil {
		return errors.New("friend service unavailable")
	}
	uid = normalizeUserID(uid)
	if uid == "" || uid == normalizeUserID(c.SelfID()) {
		return errors.New("invalid contact id")
	}
	if err := c.Friend.Block(ctx, uid); err != nil {
		return err
	}
	contactRelations.setBlocked(uid, true)
	if s != nil {
		s.RemoveFriend(uid)
	}
	_ = contactRelations.persist(a)
	return nil
}

func unblockContact(ctx context.Context, c *zalo.Client, a *archive, uid model.ID) error {
	if c == nil || c.Friend == nil {
		return errors.New("friend service unavailable")
	}
	uid = normalizeUserID(uid)
	if uid == "" || uid == normalizeUserID(c.SelfID()) {
		return errors.New("invalid contact id")
	}
	if err := c.Friend.Unblock(ctx, uid); err != nil {
		return err
	}
	contactRelations.setBlocked(uid, false)
	_ = contactRelations.persist(a)
	return nil
}

func openBlockedList(page int, back func()) {
	if back == nil {
		back = directoryMenu
	}
	if page < 1 {
		page = 1
	}
	again := func() { openBlockedList(page, back) }
	d := newSheet("Danh sách chặn", back)
	d.hint, d.search = "Tìm theo tên", true
	if page > 1 {
		d.add("caret-up", "Trang trước", fmt.Sprintf("Trang %d", page-1), func() { openBlockedList(page-1, back) })
	}
	d.add("icon-outline-block", "Chặn thêm bạn bè", "", func() {
		picker := newSheet("Chọn bạn để chặn", again)
		picker.hint, picker.search = "Tìm bạn bè", true
		for _, p := range friendPickerChoices(nil) {
			choice := p
			picker.rows = append(picker.rows, sheetRow{
				title: choice.name,
				image: choice.avatar,
				icon:  "tab-contact",
				pick: func() {
					var arch *archive
					if online != nil {
						arch = online.archive
					}
					writeAction(picker, "Chặn người này?", choice.name, func(ctx context.Context, c *zalo.Client) error {
						return blockContact(ctx, c, groups.store, arch, choice.id)
					}, func() { groups.refresh(); openBlockedList(1, back) })
				},
			})
		}
		if len(picker.rows) == 0 {
			picker.status = "Chưa có bạn bè phù hợp"
		}
	})
	d.add("icon-outline-block", "Chặn / Bỏ chặn Official Account", "", func() {
		openOABlockManager(again)
	})
	d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
		res, err := fetchBlockedPage(ctx, c, page, blockedListPageSize)
		if err != nil {
			return nil, err
		}
		if page == 1 && !res.HasMore {
			ids := make([]model.ID, 0, len(res.Items))
			for _, item := range res.Items {
				ids = append(ids, item.UID)
			}
			contactRelations.replaceBlocked(ids, res.Version)
			if online != nil {
				_ = contactRelations.persist(online.archive)
			}
		}
		return func() {
			for _, item := range res.Items {
				entry := item
				d.rows = append(d.rows, sheetRow{
					title:  entry.DisplayName,
					detail: "Đang bị chặn",
					image:  entry.Avatar,
					icon:   "icon-outline-block",
					pick: func() {
						x := newSheet(entry.DisplayName, again)
						x.add("icon-outline-block", "Bỏ chặn", "", func() {
							var arch *archive
							if online != nil {
								arch = online.archive
							}
							writeAction(x, "Bỏ chặn", entry.DisplayName, func(ctx context.Context, c *zalo.Client) error {
								return unblockContact(ctx, c, arch, entry.UID)
							}, again)
						})
					},
				})
			}
			if res.HasMore {
				d.add("caret-down", "Trang tiếp", fmt.Sprintf("Trang %d", page+1), func() { openBlockedList(page+1, back) })
			}
			if len(res.Items) == 0 {
				d.status = "Danh sách chặn đang trống"
			}
		}, nil
	})
}

func openOABlockManager(back func()) {
	d := newSheet("Chặn Official Account", back)
	for _, block := range []bool{true, false} {
		on := block
		label := "Chặn Official Account theo ID"
		ok := "Chặn OA"
		if !on {
			label = "Bỏ chặn Official Account theo ID"
			ok = "Bỏ chặn OA"
		}
		d.add("icon-outline-block", label, "", func() {
			form(label, "Nhập OA ID", "", ok, func() { openOABlockManager(back) }, func(input string) {
				oaID := normalizeUserID(model.ID(input))
				if oaID == "" {
					sheet.status = "OA ID không hợp lệ"
					return
				}
				writeAction(sheet, ok+"?", "OA "+oaID.String(), func(ctx context.Context, c *zalo.Client) error {
					return setOABlock(ctx, c, oaID, on)
				}, back)
			})
		})
	}
}

func decodeDirectoryFriends(raw json.RawMessage, selfID model.ID) ([]blockedContactEntry, bool) {
	data := decodeObject(raw)
	if len(data) == 0 {
		return nil, false
	}
	self := normalizeUserID(selfID)
	list := objects(data, "onlines", "friends", "closeFriends", "closedFriends", "closeFriendIds", "profiles", "userIds", "uids", "items", "list")
	if list == nil {
		var env object
		if json.Unmarshal(data, &env) != nil {
			return nil, false
		}
	}
	seen := make(map[model.ID]bool, len(list))
	out := make([]blockedContactEntry, 0, len(list))
	for _, v := range list {
		uid := normalizeUserID(model.ID(field(v, "userId", "uid", "id", "fid")))
		if uid == "" || uid == self || seen[uid] || contactRelations.isBlocked(uid) {
			continue
		}
		seen[uid] = true
		name := strings.TrimSpace(field(v, "displayName", "display_name", "dName", "zaloName", "zalo_name", "name"))
		avatar := field(v, "avatar", "avt")
		if avatar != "" && !avatarURL(avatar) {
			avatar = ""
		}
		out = append(out, blockedContactEntry{UID: uid, DisplayName: name, Avatar: avatar})
	}
	return out, true
}

// isVerifiedFriendUID verifies whether a UID is a genuine friend in inbox.Store
// (strict Friend vs Stranger check for Best Friends / close-friend actions).
func isVerifiedFriendUID(s *inbox.Store, uid model.ID) bool {
	uid = normalizeUserID(uid)
	if uid == "" || isSelfUID(uid) || contactRelations.isBlocked(uid) {
		return false
	}
	if s == nil {
		return false
	}
	target := model.ID("u" + uid.String())
	rows, _, _ := s.Snapshot(nil, nil)
	for _, r := range rows {
		if r.ID == target {
			return r.Direct && r.Friend && !r.Left
		}
	}
	return false
}

func fetchCloseFriends(ctx context.Context, c *zalo.Client, s *inbox.Store, a *archive) ([]blockedContactEntry, error) {
	if c == nil || c.Profile == nil {
		return nil, errors.New("profile service unavailable")
	}
	raw, err := c.Profile.GetCloseFriends(ctx)
	if err != nil {
		return nil, err
	}
	entries, ok := decodeDirectoryFriends(raw, c.SelfID())
	if !ok {
		return nil, errors.New("invalid close friends response")
	}
	// If store already has friend rows loaded, filter out any non-friend/stranger rows.
	hasLoadedFriends := false
	knownFriends := make(map[model.ID]inbox.Row)
	if s != nil {
		rows, _, _ := s.Snapshot(nil, nil)
		for _, r := range rows {
			if r.Direct && r.Friend {
				hasLoadedFriends = true
				if uid := normalizeUserID(r.ID); uid != "" {
					knownFriends[uid] = r
				}
			}
		}
	}
	filtered := make([]blockedContactEntry, 0, len(entries))
	ids := make([]model.ID, 0, len(entries))
	for _, e := range entries {
		if hiddenChat(model.ID("u" + e.UID.String())) {
			continue
		}
		if hasLoadedFriends {
			r, isFr := knownFriends[e.UID]
			if !isFr {
				continue
			}
			if e.DisplayName == "" {
				e.DisplayName = r.Name
			}
			if e.Avatar == "" && avatarURL(r.Avatar) {
				e.Avatar = r.Avatar
			}
		}
		e.DisplayName = contactAliases.resolveName(e.UID, e.DisplayName)
		if e.DisplayName == "" {
			e.DisplayName = "Bạn bè · " + e.UID.String()
		}
		filtered = append(filtered, e)
		ids = append(ids, e.UID)
	}
	contactRelations.replaceCloseFriends(ids)
	_ = contactRelations.persist(a)
	return filtered, nil
}

func setCloseFriend(ctx context.Context, c *zalo.Client, s *inbox.Store, a *archive, uid model.ID, isClose bool) error {
	if c == nil || c.Friend == nil {
		return errors.New("friend service unavailable")
	}
	uid = normalizeUserID(uid)
	if uid == "" || uid == normalizeUserID(c.SelfID()) {
		return errors.New("invalid contact id")
	}
	if isClose {
		if contactRelations.isBlocked(uid) {
			return errors.New("cannot mark blocked contact as close friend")
		}
		if s != nil && !isVerifiedFriendUID(s, uid) {
			return errors.New("stranger cannot be added to close friends")
		}
	}
	if err := c.Friend.UpdateCloseFriend(ctx, uid, isClose); err != nil {
		return err
	}
	contactRelations.setCloseFriend(uid, isClose)
	_ = contactRelations.persist(a)
	return nil
}

func contactDirectory(closeOnly bool) {
	title := "Bạn bè đang hoạt động"
	if closeOnly {
		title = "Bạn thân"
	}
	again := func() { contactDirectory(closeOnly) }
	d := newSheet(title, directoryMenu)
	d.hint, d.search = "Tìm bạn bè", true
	d.add("icon-outline-sync", "Tải lại danh sách", "", again)
	if closeOnly {
		d.add("outline-add-new-contact", "Thêm bạn thân", "Chỉ chọn từ danh sách bạn bè", func() {
			exclude := make(map[model.ID]bool)
			for _, uid := range contactRelations.closeFriendIDs() {
				exclude[uid] = true
			}
			picker := newSheet("Thêm bạn thân", again)
			picker.hint, picker.search = "Tìm bạn bè", true
			for _, p := range friendPickerChoices(exclude) {
				choice := p
				picker.rows = append(picker.rows, sheetRow{
					title: choice.name,
					image: choice.avatar,
					icon:  "tab-contact",
					pick: func() {
						var arch *archive
						if online != nil {
							arch = online.archive
						}
						writeAction(picker, "Thêm vào bạn thân", choice.name, func(ctx context.Context, c *zalo.Client) error {
							return setCloseFriend(ctx, c, groups.store, arch, choice.id, true)
						}, again)
					},
				})
			}
			if len(picker.rows) == 0 {
				picker.status = "Chưa có bạn bè phù hợp"
			}
		})
	}
	headerRows := len(d.rows)
	d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
		var arch *archive
		if online != nil {
			arch = online.archive
		}
		var entries []blockedContactEntry
		pcWebActive := make(map[model.ID]bool)
		var err error
		if closeOnly {
			entries, err = fetchCloseFriends(ctx, c, groups.store, arch)
		} else {
			var raw json.RawMessage
			raw, err = c.Profile.GetOnlineFriends(ctx)
			if err == nil {
				var ok bool
				entries, ok = decodeDirectoryFriends(raw, c.SelfID())
				if !ok {
					err = errors.New("invalid online friends response")
				}
			}
			if ctx.Err() == nil {
				reqCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
				rawPC, pcErr := c.Profile.GetActivePCWeb(reqCtx)
				cancel()
				if pcErr == nil {
					if pcList, ok := decodeDirectoryFriends(rawPC, c.SelfID()); ok {
						seenPC := make(map[model.ID]bool, len(entries))
						for _, e := range entries {
							seenPC[e.UID] = true
						}
						for _, e := range pcList {
							pcWebActive[e.UID] = true
							if !seenPC[e.UID] {
								entries = append(entries, e)
								seenPC[e.UID] = true
							}
						}
						if err != nil && len(entries) > 0 {
							err = nil
						}
					}
				}
			}
		}
		if err != nil {
			return nil, err
		}
		return func() {
			known := map[model.ID]int{}
			if groups != nil {
				for i, r := range groups.rows {
					if isFriendRow(r, live) {
						if uid := normalizeUserID(r.ID); uid != "" {
							known[uid] = i
						}
					}
				}
			}
			seen := map[model.ID]bool{}
			for _, v := range entries {
				id := v.UID
				if seen[id] || id == "" || isSelfUID(id) || contactRelations.isBlocked(id) || hiddenChat(model.ID("u"+id.String())) {
					continue
				}
				seen[id] = true
				name, img := v.DisplayName, v.Avatar
				slot, ok := known[id]
				if ok && slot < len(people) && slot < len(groups.rows) {
					name = contactAliases.resolveName(id, people[slot].name)
					if groups.rows[slot].Avatar != "" {
						img = groups.rows[slot].Avatar
					}
				} else {
					name = contactAliases.resolveName(id, name)
				}
				if name == "" {
					name = "Bạn bè · " + id.String()
				}
				sub := "Đang hoạt động"
				if closeOnly {
					sub = "Bạn thân"
				} else if pcWebActive[id] {
					sub = "Đang hoạt động · PC/Web"
				}
				if !avatarURL(img) {
					img = ""
				}
				d.rows = append(d.rows, sheetRow{title: name, detail: sub, image: img, icon: "tab-contact", pick: func() {
					x := newSheet(name, again)
					x.add("tab-msg-act", "Nhắn tin", "", func() {
						dismissSheet()
						if ok {
							focusConversation(slot)
						} else {
							openDirectChat(id, name, img, true)
						}
					})
					if ok {
						x.add("outline-settings", "Tùy chọn liên hệ", "", func() { peerOptions(slot) })
					}
					x.add("edit-name", "Đặt tên gợi nhớ", contactAliases.get(id), func() {
						contactAliasEditorByUID(id, name, again)
					})
					x.add("icon-outline-nhom-chung", "Nhóm chung", "", func() {
						openMutualGroupsByUID(id, name, 0, again)
					})
					if closeOnly {
						x.remove("Bỏ khỏi bạn thân", func() {
							writeAction(x, "Bỏ khỏi bạn thân", name, func(ctx context.Context, c *zalo.Client) error {
								return setCloseFriend(ctx, c, groups.store, arch, id, false)
							}, again)
						})
					}
				}})
			}
			if len(d.rows) == headerRows {
				d.status = "Chưa có bạn bè trong danh sách"
			}
		}, nil
	})
}

// --- Mutual Groups with Pagination & Strict GroupID Isolation (F-093) ---

type mutualGroupEntry struct {
	GroupID model.ID
	Name    string
	Avatar  string
	Members int
	Slot    int
}

// relatedGroupRows parses /api/friend/group/related in exact Zalo PC format
// (`{"groupRelateds": {"<uid>": ["gid1", ...]}}`) as well as direct map/array
// shapes. Direct user-prefixed IDs ("u...") are strictly rejected.
func relatedGroupRows(raw json.RawMessage, peerUID model.ID) ([]mutualGroupEntry, bool) {
	data := decodeObject(raw)
	if len(data) == 0 {
		return nil, false
	}
	peer := normalizeUserID(peerUID)
	if peer == "" {
		return nil, false
	}
	target := data
	var root object
	if json.Unmarshal(data, &root) == nil && root != nil {
		switch {
		case root["groupRelateds"] != nil || root["groupIdMap"] != nil:
			sub := root["groupRelateds"]
			if sub == nil {
				sub = root["groupIdMap"]
			}
			rel := boardObject(decodeObject(sub))
			if rel == nil {
				return nil, false
			}
			v, ok := rel[peer.String()]
			if !ok {
				return []mutualGroupEntry{}, true
			}
			target = decodeObject(v)
		case root[peer.String()] != nil:
			target = decodeObject(root[peer.String()])
		}
	}
	if len(target) == 0 || string(target) == "null" {
		return nil, false
	}
	var rawItems []json.RawMessage
	if json.Unmarshal(target, &rawItems) != nil {
		var wrap object
		if json.Unmarshal(target, &wrap) != nil {
			return nil, false
		}
		found := false
		for _, k := range []string{"relatedGroups", "groupIds", "groups", "items", "list"} {
			if v := wrap[k]; len(v) > 0 && json.Unmarshal(decodeObject(v), &rawItems) == nil && rawItems != nil {
				found = true
				break
			}
		}
		if !found {
			return nil, false
		}
	}
	seen := make(map[model.ID]bool, len(rawItems))
	out := make([]mutualGroupEntry, 0, len(rawItems))
	for _, item := range rawItems {
		var gid model.ID
		var name, avatar string
		var members int
		var s string
		if json.Unmarshal(item, &s) == nil {
			gid = normalizeGroupID(model.ID(s))
		} else if len(item) > 0 && item[0] >= '0' && item[0] <= '9' {
			gid = normalizeGroupID(model.ID(string(item)))
		} else {
			var obj object
			if json.Unmarshal(item, &obj) == nil && obj != nil {
				gid = normalizeGroupID(model.ID(field(obj, "groupId", "grid", "id")))
				name = strings.TrimSpace(field(obj, "name", "groupName"))
				avatar = field(obj, "avt", "avatar")
				members = int(boardNumber(obj, "totalMember", 0))
			}
		}
		if gid == "" || seen[gid] {
			continue
		}
		seen[gid] = true
		if avatar != "" && !avatarURL(avatar) {
			avatar = ""
		}
		out = append(out, mutualGroupEntry{
			GroupID: gid,
			Name:    name,
			Avatar:  avatar,
			Members: members,
			Slot:    -1,
		})
	}
	return out, true
}

// Capture the visible directory on SDL before starting a metadata read.
// Network workers never inspect a newly selected account's timeline.
type relatedDirectory struct {
	hidden map[model.ID]bool
	locked bool
	groups map[model.ID]mutualGroupEntry
}

func captureRelatedDirectory() relatedDirectory {
	d := relatedDirectory{groups: make(map[model.ID]mutualGroupEntry)}
	if online != nil {
		d.locked = online.hidden.state() != hiddenReady
		d.hidden = maps.Clone(online.hidden.snapshot.Threads)
	}
	if groups != nil {
		for i, r := range groups.rows {
			gid := normalizeGroupID(r.ID)
			if gid == "" || r.Direct {
				continue
			}
			name := r.Name
			if i < len(people) && people[i].name != "" {
				name = people[i].name
			}
			d.groups[gid] = mutualGroupEntry{GroupID: gid, Slot: i, Name: name, Avatar: r.Avatar, Members: r.Members}
		}
	}
	return d
}

func (d relatedDirectory) decode(raw json.RawMessage, uid model.ID) ([]mutualGroupEntry, bool) {
	rows, ok := relatedGroupRows(raw, uid)
	if !ok || d.locked {
		return nil, false
	}
	visible := rows[:0]
	for _, g := range rows {
		if d.hidden[g.GroupID] {
			continue
		}
		if m, ok := d.groups[g.GroupID]; ok {
			g.Slot = m.Slot
			if m.Name != "" {
				g.Name = m.Name
			}
			if g.Avatar == "" && avatarURL(m.Avatar) {
				g.Avatar = m.Avatar
			}
			if g.Members == 0 {
				g.Members = m.Members
			}
		}
		visible = append(visible, g)
	}
	return visible, true
}

func fetchMutualGroups(ctx context.Context, c *zalo.Client, peerUID model.ID) ([]mutualGroupEntry, error) {
	return captureRelatedDirectory().fetch(ctx, c, peerUID)
}

func (d relatedDirectory) fetch(ctx context.Context, c *zalo.Client, peerUID model.ID) ([]mutualGroupEntry, error) {
	if c == nil || c.Friend == nil {
		return nil, errors.New("friend service unavailable")
	}
	peer := normalizeUserID(peerUID)
	if peer == "" || peer == normalizeUserID(c.SelfID()) {
		return nil, errors.New("invalid peer id")
	}
	raw, err := c.Friend.GetRelatedGroups(ctx, []model.ID{peer})
	if err != nil {
		return nil, err
	}
	list, ok := d.decode(raw, peer)
	if !ok {
		return nil, errors.New("invalid related groups response")
	}
	// Hydrate any missing group names in bounded batches via Group.GetMultiInfoV2.
	var missing []string
	for _, g := range list {
		if g.Name == "" {
			missing = append(missing, g.GroupID.String())
		}
	}
	if len(missing) > 0 && c.Group != nil && ctx.Err() == nil {
		hydrated := make(map[model.ID]model.GroupInfo, len(missing))
		for batch := range slices.Chunk(missing, 40) {
			versions := make(map[string]string, len(batch))
			for _, id := range batch {
				versions[id] = "0"
			}
			reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			info, e := c.Group.GetMultiInfoV2(reqCtx, versions)
			cancel()
			if (e != nil || len(info) == 0) && ctx.Err() == nil {
				reqCtx, cancel = context.WithTimeout(ctx, 10*time.Second)
				info, e = c.Group.GetMultiInfo(reqCtx, versions)
				cancel()
			}
			if e == nil {
				for id, g := range info {
					if g.GroupID != "" {
						id = g.GroupID.String()
					}
					if gid := normalizeGroupID(model.ID(id)); gid != "" {
						hydrated[gid] = g
					}
				}
			}
		}
		for i := range list {
			if info, ok := hydrated[list[i].GroupID]; ok {
				if list[i].Name == "" && info.Name != "" {
					list[i].Name = info.Name
				}
				if list[i].Avatar == "" && avatarURL(info.Avatar) {
					list[i].Avatar = info.Avatar
				}
				if list[i].Members == 0 && info.TotalMember > 0 {
					list[i].Members = info.TotalMember
				}
			}
		}
	}
	for i := range list {
		if list[i].Name == "" {
			list[i].Name = "Nhóm " + list[i].GroupID.String()
		}
	}
	slices.SortStableFunc(list, func(a, b mutualGroupEntry) int {
		if cmp := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); cmp != 0 {
			return cmp
		}
		return strings.Compare(a.GroupID.String(), b.GroupID.String())
	})
	return list, nil
}

func paginateMutualGroups(all []mutualGroupEntry, page, pageSize int) ([]mutualGroupEntry, int) {
	if pageSize <= 0 {
		pageSize = mutualGroupsPageSize
	}
	if len(all) == 0 {
		return nil, 1
	}
	totalPages := (len(all) + pageSize - 1) / pageSize
	if page < 0 {
		page = 0
	}
	if page >= totalPages {
		page = totalPages - 1
	}
	start := page * pageSize
	end := min(len(all), start+pageSize)
	return all[start:end], totalPages
}

func openMutualGroups(slot int, back func()) {
	if groups == nil || slot < 0 || slot >= len(groups.rows) || !groups.rows[slot].Direct {
		return
	}
	if local != nil {
		ids := local.commonGroups(slot)
		entries := make([]mutualGroupEntry, 0, len(ids))
		for _, i := range ids {
			if i >= 0 && i < len(people) && i < len(groups.rows) && !groups.rows[i].Direct {
				entries = append(entries, mutualGroupEntry{
					GroupID: groups.rows[i].ID,
					Name:    people[i].name,
					Members: people[i].count,
					Slot:    i,
				})
			}
		}
		renderMutualGroupsPage(people[slot].name, entries, 0, back)
		return
	}
	uid := normalizeUserID(groups.rows[slot].ID)
	name := ""
	if slot < len(people) {
		name = people[slot].name
	}
	openMutualGroupsByUID(uid, name, 0, back)
}

func openMutualGroupsByUID(peerUID model.ID, peerName string, page int, back func()) {
	uid := normalizeUserID(peerUID)
	if uid == "" {
		return
	}
	title := "Nhóm chung"
	if peerName != "" {
		title = "Nhóm chung · " + peerName
	}
	d := newSheet(title, back)
	d.hint, d.search = "Tìm nhóm chung", true
	view := captureRelatedDirectory()
	d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
		list, err := view.fetch(ctx, c, uid)
		if err != nil {
			return nil, err
		}
		return func() {
			renderMutualGroupsPage(peerName, slices.DeleteFunc(list, func(g mutualGroupEntry) bool { return hiddenChat(g.GroupID) }), page, back)
		}, nil
	})
}

func renderMutualGroupsPage(peerName string, all []mutualGroupEntry, page int, back func()) {
	title := fmt.Sprintf("Nhóm chung (%d)", len(all))
	if peerName != "" {
		title = fmt.Sprintf("Nhóm chung · %s (%d)", peerName, len(all))
	}
	d := newSheet(title, back)
	d.hint, d.search = "Tìm nhóm chung", true
	slice, totalPages := paginateMutualGroups(all, page, mutualGroupsPageSize)
	if page > 0 {
		d.add("caret-up", "Trang trước", fmt.Sprintf("Trang %d / %d", page, totalPages), func() {
			renderMutualGroupsPage(peerName, all, page-1, back)
		})
	}
	for _, g := range slice {
		entry := g
		detail := ""
		if entry.Members > 0 {
			detail = fmt.Sprintf("%d thành viên", entry.Members)
		}
		d.rows = append(d.rows, sheetRow{
			title:  entry.Name,
			detail: detail,
			image:  entry.Avatar,
			icon:   "icon-outline-member",
			pick: func() {
				dismissSheet()
				openRelatedGroup(entry.GroupID, entry.Name, entry.Members, entry.Avatar)
			},
		})
	}
	if page+1 < totalPages {
		d.add("caret-down", "Trang tiếp", fmt.Sprintf("Trang %d / %d", page+2, totalPages), func() {
			renderMutualGroupsPage(peerName, all, page+1, back)
		})
	}
	if len(all) == 0 {
		d.status = "Không có nhóm chung"
	}
}

// A directory refresh can reassign a slot while the results are open.
func openRelatedGroup(id model.ID, name string, members int, avatar string) {
	gid := normalizeGroupID(id)
	if groups == nil || gid == "" || hiddenChat(gid) || online != nil && online.closed.Load() {
		return
	}
	for i, r := range groups.rows {
		if r.Direct || normalizeGroupID(r.ID) != gid {
			continue
		}
		if !r.Left && !r.Removed {
			focusConversation(i)
		}
		return
	}
	showConversation(gid, name, members, avatar)
}

// --- Alias / Tên gợi nhớ UI (F-065) ---

func contactAliasEditor(slot int, back func()) {
	if groups == nil || slot < 0 || slot >= len(groups.rows) || !groups.rows[slot].Direct {
		return
	}
	if local != nil {
		alias, realName := local.sampleAlias(slot)
		curName := people[slot].name
		if realName == "" {
			realName = curName
		}
		d := form("Đặt tên gợi nhớ", "Nhập tên gợi nhớ (để trống để bỏ)", alias, "Lưu", back, func(input string) {
			input = strings.TrimSpace(input)
			if utf8.RuneCountInString(input) > maxAliasRunes {
				sheet.status = "Nhập tối đa 80 ký tự"
				return
			}
			if input == "" {
				if local.removeSampleAlias(slot) {
					dismissSheet()
					notice("Đã xóa tên gợi nhớ")
				}
				return
			}
			if local.setSampleAlias(slot, input) {
				dismissSheet()
				notice("Đã cập nhật tên gợi nhớ")
			}
		})
		if alias != "" {
			d.remove("Xóa tên gợi nhớ (trở về "+realName+")", func() {
				if local.removeSampleAlias(slot) {
					dismissSheet()
					notice("Đã xóa tên gợi nhớ")
				}
			})
		}
		return
	}
	uid := normalizeUserID(groups.rows[slot].ID)
	name := ""
	if slot < len(people) {
		name = people[slot].name
	}
	contactAliasEditorByUID(uid, name, back)
}

func contactAliasEditorByUID(uid model.ID, currentName string, back func()) {
	uid = normalizeUserID(uid)
	if uid == "" || isSelfOrCloudUID(uid) {
		return
	}
	curAlias := contactAliases.get(uid)
	realName := contactAliases.realName(uid)
	if realName == "" && curAlias == "" {
		realName = strings.TrimSpace(currentName)
	}
	d := form("Đặt tên gợi nhớ", "Nhập tên gợi nhớ (để trống để bỏ)", curAlias, "Lưu", back, func(input string) {
		input = strings.TrimSpace(input)
		if utf8.RuneCountInString(input) > maxAliasRunes {
			sheet.status = "Nhập tối đa 80 ký tự"
			return
		}
		var arch *archive
		if online != nil {
			arch = online.archive
		}
		var store *inbox.Store
		if groups != nil {
			store = groups.store
		}
		curSheet := sheet
		if input == "" {
			if curAlias == "" {
				dismissSheet()
				return
			}
			confirm("Xóa tên gợi nhớ?", "Trở về tên gốc "+realName+"?", func() {
				if sheet != curSheet {
					return
				}
				curSheet.async(true, func(ctx context.Context, c *zalo.Client) (func(), error) {
					err := removeContactAlias(ctx, c, store, arch, uid)
					if err != nil {
						return func() { curSheet.status = aliasErrorMessage(err) }, nil
					}
					return func() {
						if groups != nil {
							groups.refresh()
						}
						dismissSheet()
						notice("Đã xóa tên gợi nhớ")
						if back != nil {
							back()
						}
					}, nil
				})
			})
			return
		}
		confirm("Đặt tên gợi nhớ", currentName+" → "+input, func() {
			if sheet != curSheet {
				return
			}
			curSheet.async(true, func(ctx context.Context, c *zalo.Client) (func(), error) {
				err := setContactAlias(ctx, c, store, arch, uid, input)
				if err != nil {
					return func() { curSheet.status = aliasErrorMessage(err) }, nil
				}
				return func() {
					if groups != nil {
						groups.refresh()
					}
					dismissSheet()
					notice("Đã cập nhật tên gợi nhớ")
					if back != nil {
						back()
					}
				}, nil
			})
		})
	})
	if curAlias != "" {
		label := "Xóa tên gợi nhớ"
		if realName != "" {
			label = "Xóa tên gợi nhớ (trở về " + realName + ")"
		}
		d.remove(label, func() {
			var arch *archive
			if online != nil {
				arch = online.archive
			}
			var store *inbox.Store
			if groups != nil {
				store = groups.store
			}
			confirm("Xóa tên gợi nhớ?", "Trở về tên gốc "+realName+"?", func() {
				if sheet != d {
					return
				}
				d.async(true, func(ctx context.Context, c *zalo.Client) (func(), error) {
					err := removeContactAlias(ctx, c, store, arch, uid)
					if err != nil {
						return func() { d.status = aliasErrorMessage(err) }, nil
					}
					return func() {
						if groups != nil {
							groups.refresh()
						}
						dismissSheet()
						notice("Đã xóa tên gợi nhớ")
						if back != nil {
							back()
						}
					}, nil
				})
			})
		})
	}
}

func openAliasManager(back func()) {
	if back == nil {
		back = directoryMenu
	}
	again := func() { openAliasManager(back) }
	d := newSheet("Tên gợi nhớ", back)
	d.hint, d.search = "Tìm tên gợi nhớ", true
	d.add("icon-outline-sync", "Đồng bộ tên gợi nhớ", "", again)
	d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
		var arch *archive
		if online != nil {
			arch = online.archive
		}
		var store *inbox.Store
		if groups != nil {
			store = groups.store
		}
		err := contactAliases.sync(ctx, c, store, arch)
		items := contactAliases.all()
		return func() {
			if groups != nil {
				groups.refresh()
			}
			if err != nil && len(items) == 0 {
				d.status = "Không tải được danh sách tên gợi nhớ"
				return
			}
			for _, item := range items {
				entry := item
				real := contactAliases.realName(entry.UID)
				detail := "Tên gốc: " + real
				if real == "" {
					detail = "UID: " + entry.UID.String()
				}
				d.add("edit-name", entry.Alias, detail, func() {
					contactAliasEditorByUID(entry.UID, entry.Alias, again)
				})
			}
			if len(items) == 0 {
				d.status = "Chưa có tên gợi nhớ nào"
			}
		}, nil
	})
}

func lastOnline(i int) {
	if groups == nil || i < 0 || i >= len(groups.rows) || !groups.rows[i].Direct {
		return
	}
	id := normalizeUserID(groups.rows[i].ID)
	if id == "" {
		return
	}
	d := newSheet(people[i].name, func() { peerOptions(i) })
	d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
		raw, err := c.Profile.GetLastOnline(ctx, id, 1)
		if err != nil {
			return nil, err
		}
		row := boardObject(decodeObject(raw))
		value := field(row, "lastOnline", "lastOnlineTime", "lastActionTime", "lastActiveTime")
		label := "Không có thông tin hoạt động"
		if cloudFlag(row["isOnline"]) || cloudFlag(row["online"]) {
			label = "Đang hoạt động"
		} else if value != "" {
			ts := model.ID(value)
			if n, e := ts.Int64(); e == nil && n > 0 {
				if n < 1e11 {
					n *= 1000
				}
				if n > 946684800000 && n < time.Now().Add(time.Minute).UnixMilli() {
					label = "Truy cập " + time.UnixMilli(n).Format("15:04 · 02/01/2006")
				}
			}
		}
		return func() {
			d.add("outline-clock", label, "Tùy thuộc cài đặt riêng tư của liên hệ", nil)
			d.add("icon-outline-sync", "Cập nhật", "", func() { lastOnline(i) })
		}, nil
	})
}

func profileMode(raw json.RawMessage) {
	m := boardObject(raw)
	current := boardNumber(m, "user_mode", boardNumber(m, "mode", -1))
	d := newSheet("Trạng thái hoạt động", myProfile)
	for k, label := range []string{"Đang hoạt động", "Tạm vắng", "Đang bận", "Ẩn trạng thái"} {
		icon := "icn-todo-list-checkbox-empty"
		if int64(k) == current {
			icon = "icn-todo-list-checkbox-checked"
		}
		d.add(icon, label, "", func() {
			writeAction(d, "Cập nhật trạng thái hoạt động", label, func(ctx context.Context, c *zalo.Client) error { return c.Profile.SetMode(ctx, k) }, myProfile)
		})
	}
}

func startEditProfile(me *model.AccountInfo) {
	if me == nil {
		return
	}
	req := zalo.UpdateProfileReq{Name: me.ZaloName, Gender: me.Gender}
	if req.Name == "" {
		req.Name = me.DisplayName
	}
	if len(boardObject(me.Raw)["gender"]) == 0 {
		req.Gender = -1
	}
	for _, format := range []string{"02/01/2006", "2/1/2006", "2006-01-02"} {
		if t, e := time.Parse(format, me.SDob); e == nil {
			req.DOB = t.Format("2006-01-02")
			break
		}
	}
	if req.DOB == "" && me.DOB != 0 {
		sec := me.DOB
		if sec > 1e11 {
			sec /= 1000
		}
		dob := time.Unix(sec, 0).In(time.FixedZone("UTC+7", 7*3600))
		if dob.Year() >= 1900 && dob.Before(time.Now()) {
			req.DOB = dob.Format("2006-01-02")
		}
	}
	editProfile(req)
}

func editProfile(req zalo.UpdateProfileReq) {
	d := newSheet("Cập nhật thông tin", myProfile)
	again := func() { editProfile(req) }
	d.add("edit-name", "Tên hiển thị", req.Name, func() {
		form("Tên hiển thị", "Nhập tên", req.Name, "Lưu", again, func(s string) {
			if s == "" || utf8.RuneCountInString(s) > 60 {
				sheet.status = "Nhập tên từ 1 đến 60 ký tự"
				return
			}
			req.Name = s
			again()
		})
	})
	dob := ""
	if t, e := time.Parse("2006-01-02", req.DOB); e == nil {
		dob = t.Format("02/01/2006")
	}
	d.add("outline-calendar", "Ngày sinh", dob, func() {
		form("Ngày sinh", "Ngày/tháng/năm", dob, "Lưu", again, func(s string) {
			t, e := time.ParseInLocation("2/1/2006", s, time.Local)
			if e != nil || t.Year() < 1900 || !t.Before(time.Now()) {
				sheet.status = "Ngày sinh không hợp lệ"
				return
			}
			req.DOB = t.Format("2006-01-02")
			again()
		})
	})
	genders := []string{"Nam", "Nữ"}
	gender := "Chưa chọn"
	if req.Gender >= 0 && req.Gender < 2 {
		gender = genders[req.Gender]
	}
	d.add("tab-contact", "Giới tính", gender, func() {
		x := newSheet("Giới tính", again)
		for k, label := range genders {
			x.add("tab-contact", label, "", func() { req.Gender = k; again() })
		}
	})
	d.add("icn-todo-list-checkbox-checked", "Cập nhật", "", func() {
		if req.Name == "" || dob == "" || req.Gender < 0 || req.Gender > 1 {
			d.status = "Kiểm tra tên, ngày sinh và giới tính"
			return
		}
		writeAction(d, "Cập nhật thông tin tài khoản?", req.Name+"\n"+dob+" · "+gender, func(ctx context.Context, c *zalo.Client) error { return c.Profile.Update(ctx, req) }, myProfile)
	})
}

func avatarPage(page int) {
	d := newSheet("Ảnh đại diện đã dùng", myProfile)
	again := func() { avatarPage(page) }
	if page > 0 {
		d.add("caret-up", "Trang trước", "", func() { avatarPage(page - 1) })
	}
	d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
		raw, e := c.Profile.ListAvatars(ctx, page, 30)
		items := objects(raw, "photos", "avatars", "items", "list", "photoList")
		return func() {
			for j, r := range items {
				id, url := field(r, "photoId", "id"), field(r, "thumb", "thumbUrl", "url", "avatar", "hdUrl")
				if id == "" || !avatarURL(url) {
					continue
				}
				full := field(r, "hdUrl", "url", "photoUrl", "avatar")
				if !avatarURL(full) {
					full = url
				}
				label := fmt.Sprintf("Ảnh đại diện %d", page*30+j+1)
				d.rows = append(d.rows, sheetRow{title: label, detail: "Xem ảnh và tùy chọn", image: url, pick: func() {
					x := newSheet(label, again)
					x.rows = append(x.rows, sheetRow{title: "Xem ảnh", image: url, pick: func() { openPhoto(inbox.Message{Thumb: full, Text: "[Hình ảnh]", Transient: true}) }})
					x.add("chatbar-photo", "Đặt làm ảnh đại diện", "", func() {
						writeAction(x, "Đặt lại ảnh đại diện", label, func(ctx context.Context, c *zalo.Client) error { _, e := c.Profile.ReuseAvatar(ctx, id, 0); return e }, myProfile)
					})
					x.remove("Xóa ảnh khỏi album", func() {
						writeAction(x, "Xóa ảnh đại diện?", label+"\nẢnh này sẽ bị xóa khỏi album trên tài khoản.", func(ctx context.Context, c *zalo.Client) error {
							_, e := c.Profile.DeleteAvatars(ctx, []string{id})
							return e
						}, again)
					})
				}})
			}
			if len(items) >= 30 {
				d.add("caret-down", "Trang tiếp", "", func() { avatarPage(page + 1) })
			}
		}, e
	})
}

// --- Audited Friend & Profile Contract Helpers (CORE-0294/0296/0305..0307/0434/0441/0470..0471/0476/0480) ---

func fetchLastReadContactTab(ctx context.Context, c *zalo.Client) (int64, error) {
	if c == nil || c.Friend == nil {
		return 0, errors.New("friend service unavailable")
	}
	raw, err := c.Friend.GetLastReadContactTab(ctx)
	if err != nil {
		return 0, err
	}
	row := boardObject(decodeObject(raw))
	ts := boardNumber(row, "ts", boardNumber(row, "lastSeenTs", boardNumber(row, "lastReadTs", 0)))
	if ts > 0 && ts < 1e11 {
		ts *= 1000
	}
	return ts, nil
}

func countUnreadFriendRequests(incoming []friendRequestEntry, lastReadTS int64) int {
	n := 0
	for _, r := range incoming {
		if r.Expired {
			continue
		}
		if lastReadTS <= 0 || r.TimeMS <= 0 || r.TimeMS > lastReadTS {
			n++
		}
	}
	return n
}

func setBlockFeed(ctx context.Context, c *zalo.Client, uid model.ID, block bool) error {
	if c == nil || c.Friend == nil {
		return errors.New("friend service unavailable")
	}
	uid = normalizeUserID(uid)
	if uid == "" || uid == normalizeUserID(c.SelfID()) {
		return errors.New("invalid contact id")
	}
	return c.Friend.BlockFeed(ctx, uid, block)
}

func lookupMultiplePhones(ctx context.Context, c *zalo.Client, phones []string) ([]*model.UserProfile, error) {
	if c == nil || c.Friend == nil {
		return nil, errors.New("friend service unavailable")
	}
	normalized := make([]string, 0, len(phones))
	seen := make(map[string]bool, len(phones))
	for _, raw := range phones {
		key, isUser, ok := normalizeLookupInput(raw)
		if !ok || isUser || seen[key] {
			continue
		}
		seen[key] = true
		normalized = append(normalized, key)
	}
	if len(normalized) == 0 {
		return nil, errors.New("no valid phone numbers")
	}
	raw, err := c.Friend.MultiGetProfiles(ctx, normalized)
	if err != nil {
		return nil, err
	}
	data := decodeObject(raw)
	var rows []json.RawMessage
	if json.Unmarshal(data, &rows) != nil {
		if env := boardObject(data); env != nil {
			for _, k := range []string{"profiles", "users", "items", "list"} {
				if v := env[k]; len(v) > 0 && json.Unmarshal(decodeObject(v), &rows) == nil {
					break
				}
			}
			if len(rows) == 0 {
				keys := make([]string, 0, len(env))
				for k := range env {
					keys = append(keys, k)
				}
				slices.Sort(keys)
				for _, k := range keys {
					rows = append(rows, env[k])
				}
			}
		}
	}
	self := normalizeUserID(c.SelfID())
	seenUID := make(map[model.ID]bool, len(rows))
	out := make([]*model.UserProfile, 0, len(rows))
	for _, item := range rows {
		var p model.UserProfile
		if json.Unmarshal(item, &p) != nil {
			continue
		}
		p.Raw = append(json.RawMessage(nil), item...)
		np := normalizeUserProfile(&p)
		if np == nil || np.UID == "" || np.UID == self || seenUID[np.UID] {
			continue
		}
		seenUID[np.UID] = true
		if np.IsFr == 0 {
			strangerDirectory.record(np.UID, profileLabel(np), np.Avatar)
		}
		out = append(out, np)
	}
	return out, nil
}

func fetchFriendContexts(ctx context.Context, c *zalo.Client, uids []model.ID) (map[model.ID]string, error) {
	if c == nil || c.Friend == nil {
		return nil, errors.New("friend service unavailable")
	}
	clean := make([]model.ID, 0, len(uids))
	for _, id := range uids {
		if uid := normalizeUserID(id); uid != "" {
			clean = append(clean, uid)
		}
	}
	if len(clean) == 0 {
		return nil, errors.New("no valid user ids")
	}
	raw, err := c.Friend.MultiGetContexts(ctx, clean)
	if err != nil {
		return nil, err
	}
	out := make(map[model.ID]string, len(clean))
	data := decodeObject(raw)
	if env := boardObject(data); env != nil {
		if sub := boardObject(decodeObject(env["contexts"])); sub != nil {
			env = sub
		}
		for k, v := range env {
			uid := normalizeUserID(model.ID(k))
			if uid == "" {
				continue
			}
			var s string
			if json.Unmarshal(v, &s) == nil && s != "" {
				out[uid] = s
			} else if obj := boardObject(v); obj != nil {
				if desc := field(obj, "description", "sourceName", "context", "message", "source"); desc != "" {
					out[uid] = desc
				}
			}
		}
	}
	return out, nil
}

func fetchContactQRs(ctx context.Context, c *zalo.Client, uids []model.ID) (map[model.ID]string, error) {
	if c == nil || c.Friend == nil {
		return nil, errors.New("friend service unavailable")
	}
	clean := make([]model.ID, 0, len(uids))
	for _, id := range uids {
		if uid := normalizeUserID(id); uid != "" {
			clean = append(clean, uid)
		}
	}
	if len(clean) == 0 {
		return nil, errors.New("no valid user ids")
	}
	raw, err := c.Friend.MultiGetQR(ctx, clean)
	if err != nil {
		return nil, err
	}
	out := make(map[model.ID]string, len(clean))
	if env := boardObject(decodeObject(raw)); env != nil {
		if sub := boardObject(decodeObject(env["qrs"])); sub != nil {
			env = sub
		}
		for k, v := range env {
			uid := normalizeUserID(model.ID(k))
			if uid == "" {
				continue
			}
			var s string
			if json.Unmarshal(v, &s) == nil && s != "" {
				out[uid] = s
			} else if obj := boardObject(v); obj != nil {
				if link := field(obj, "qrCodeUrl", "qr_code_url", "qrUrl", "url", "qr", "link"); link != "" {
					out[uid] = link
				}
			}
		}
	}
	return out, nil
}

func verifyFriendStatus(ctx context.Context, c *zalo.Client, s *inbox.Store, uid model.ID) (bool, error) {
	if c == nil || c.Profile == nil {
		return false, errors.New("profile service unavailable")
	}
	uid = normalizeUserID(uid)
	if uid == "" || uid == normalizeUserID(c.SelfID()) {
		return false, errors.New("invalid contact id")
	}
	raw, err := c.Profile.VerifyFriend(ctx, uid)
	if err != nil {
		return false, err
	}
	row := boardObject(decodeObject(raw))
	if sub := boardObject(decodeObject(row["changed_profiles"])); sub != nil {
		if p := boardObject(sub[uid.String()]); p != nil {
			row = p
		}
	}
	isFr := cloudFlag(row["isFr"]) || cloudFlag(row["isFriend"]) || boardNumber(row, "isFr", 0) > 0 || boardNumber(row, "is_fr", 0) > 0
	if s != nil {
		if isFr {
			name := field(row, "displayName", "dName", "zaloName")
			avt := field(row, "avatar", "avt")
			if avt != "" && !avatarURL(avt) {
				avt = ""
			}
			if name != "" {
				contactAliases.recordRealName(uid, name)
			}
			s.DescribeFriend(uid, contactAliases.resolveName(uid, name), avt)
		} else {
			s.RemoveFriend(uid)
		}
	}
	return isFr, nil
}

func setOABlock(ctx context.Context, c *zalo.Client, oaID model.ID, block bool) error {
	if c == nil || c.Profile == nil {
		return errors.New("profile service unavailable")
	}
	oaID = normalizeUserID(oaID)
	if oaID == "" {
		return errors.New("invalid oa id")
	}
	if block {
		return c.Profile.BlockOA(ctx, oaID)
	}
	return c.Profile.UnblockOA(ctx, oaID)
}

func reportContactAbuse(ctx context.Context, c *zalo.Client, uid model.ID, reason int, content string) error {
	if c == nil || c.Profile == nil {
		return errors.New("profile service unavailable")
	}
	uid = normalizeUserID(uid)
	if uid == "" || uid == normalizeUserID(c.SelfID()) {
		return errors.New("invalid target id")
	}
	payload := map[string]any{
		"idTo":    uid.String(),
		"reason":  reason,
		"content": strings.TrimSpace(content),
	}
	if _, err := c.Profile.ReportAbuseV2(ctx, payload); err != nil {
		_, err = c.Profile.ReportAbuse(ctx, payload)
		return err
	}
	return nil
}

// --- 100% Zalo PC 2-Pane Contacts View (#ContactTabV2 + .contact-pages.page-container, P5A-01..P5A-14) ---

const (
	contactLeftMenuW     = pcConvListW // 344px
	contactMenuItemH     = 56
	contactMenuItemGap   = 4
	contactHeaderH       = 64 // .head__page__contact__tab (flush with #contact-search)
	contactTitleRowH     = 64 // .card-list-title ("Bạn bè (N)" / "Nhóm và cộng đồng (N)")
	contactFilterH       = 64 // .contact-filter-wrapper (wide)
	contactFilterCompH   = 112
	contactAlphaRowH     = 32 // .contact-item-v2-alpha__section
	contactAlphaSpacerH  = 24 // .contact-item-v2-last--section
	contactListRowPitch  = 72 // outer virtualized row pitch
	contactListRowH      = 64 // inner clickable box (margin: 4px 8px; r=6)
	contactCardW         = 295
	contactCardGap       = 10
	contactGroupInvGap   = 16
	contactReceivedCardH = 184
	contactSentCardH     = 108
	contactSuggestCardH  = 106
	contactGroupInvCardH = 148
)

type contactSection int

const (
	contactSectionFriends contactSection = iota
	contactSectionGroups
	contactSectionFriendReqs
	contactSectionGroupInvs
)

type contactFriendSort uint8

const (
	contactSortAlphaAsc  contactFriendSort = iota // "Tên (A-Z)" (default)
	contactSortAlphaDesc                          // "Tên (Z-A)"
)

type contactGroupSort uint8

const (
	contactGroupSortActDesc   contactGroupSort = iota // "Hoạt động (mới → cũ)" (default)
	contactGroupSortActAsc                            // "Hoạt động (cũ → mới)"
	contactGroupSortAlphaAsc                          // "Tên (A-Z)"
	contactGroupSortAlphaDesc                         // "Tên (Z-A)"
)

type contactGroupFilterKind uint8

const (
	contactGroupFilterAll contactGroupFilterKind = iota
	contactGroupFilterLabel
	contactGroupFilterAdminGroup
	contactGroupFilterAdminCommunity
)

type contactMenuItem struct {
	sec   contactSection
	icon  string
	title string
	badge int
}

type contactGroupChoice struct {
	personChoice
	rowID       model.ID
	at          int64
	members     int
	isCommunity bool
}

type groupInviteEntry struct {
	GroupID       model.ID
	Name          string
	Avatar        string
	IsCommunity   bool
	InviterUID    model.ID
	InviterName   string
	ExpiredTS     int64
	PendingReview bool
	MemberCount   int
}

type contactHitRect struct {
	x, y, w, h int
	hoverKey   string
	onClick    func(right bool)
}

type contactCenterPanel struct {
	section       contactSection
	query         string // synced alias for active tab query (friends/groups)
	friendQuery   string
	groupQuery    string
	searchFocused bool
	searchAllSel  bool
	preedit       string
	preeditStart  int
	preeditLen    int
	searchBoxRect rect

	// Friends tab sort/filter
	friendSort    contactFriendSort
	friendLabelID int
	sortDesc      bool // kept synced with friendSort for callers/tests

	// Groups tab sort/filter
	groupSort      contactGroupSort
	groupFilter    contactGroupFilterKind
	groupFilterLbl int

	// Requests & Group Invites UI state
	sentExpanded     bool
	suggestCollapsed bool

	// Scroll & hover
	scrollY    int
	maxScroll  int
	hoverKey   string
	hits       []contactHitRect
	lastBounds rect

	// Data & async state
	mu               sync.Mutex
	pendingUI        []func()
	incoming         []friendRequestEntry
	sent             []friendRequestEntry
	suggestions      []friendRequestEntry
	related          *friendCenterGroups
	groupInvites     []groupInviteEntry
	groupInvsHasMore bool
	groupInvsLastID  string
	groupInvsPage    int
	groupInvsUnread  int
	lastReadTabTS    atomic.Int64
	reqsLoaded       bool
	reqsLoading      bool
	reqsLastFetch    time.Time
	groupInvsLoaded  bool
	groupInvsLoading bool
	groupInvsLast    time.Time
	realtimeDirty    bool
	status           string
}

var contactsWorkspace = newContactCenterPanel()

func init() {
	onFriendRealtimeChanged = func() {
		contactsWorkspace.markRealtimeDirty()
	}
}

func newContactCenterPanel() *contactCenterPanel {
	return &contactCenterPanel{
		section:    contactSectionFriends,
		friendSort: contactSortAlphaAsc,
		groupSort:  contactGroupSortActDesc,
	}
}

func alphaSectionKey(name string) string {
	folded := strings.TrimSpace(searchFold(name))
	if folded == "" {
		return "#"
	}
	r, _ := utf8.DecodeRuneInString(folded)
	if r >= 'a' && r <= 'z' {
		return strings.ToUpper(string(r))
	}
	if r >= 'A' && r <= 'Z' {
		return string(r)
	}
	return "#"
}

func friendSourceLabel(code int, raw string) string {
	if s := strings.TrimSpace(raw); s != "" {
		return s
	}
	switch code {
	case 21, 31:
		return "Từ nhóm trò chuyện"
	case 32:
		return "Từ danh thiếp"
	case 40, 41, 85, 91, 93, 94:
		return "Từ số điện thoại"
	case 42:
		return "Từ Zing Me"
	case 43:
		return "Từ Facebook"
	case 44:
		return "Từ Google"
	case 80:
		return "Từ tìm quanh đây"
	case 83:
		return "Từ quét bạn ở gần"
	case 84:
		return "Từ phòng cùng Wi-Fi"
	case 86, 92:
		return "Từ username"
	case 90:
		return "Từ gợi ý kết bạn"
	case 95:
		return "Bạn đồng nghiệp"
	case 96:
		return "Có thể bạn quen"
	case 342:
		return "Từ Kết Đôi"
	default:
		return "Muốn kết bạn"
	}
}

func decodeGroupInvites(raw json.RawMessage) (items []groupInviteEntry, hasMore bool, lastGroup string) {
	data := decodeObject(raw)
	if len(data) == 0 {
		return nil, false, ""
	}
	root := boardObject(data)
	if root != nil {
		if sub := boardObject(decodeObject(root["data"])); sub != nil {
			root = sub
		}
		hasMore = cloudFlag(root["hasMore"]) || cloudFlag(root["has_more"]) || boardNumber(root, "hasMore", 0) > 0 || boardNumber(root, "has_more", 0) > 0
		lastGroup = strings.TrimSpace(field(root, "lastGroup", "last_group", "lastGroupId"))
	}
	rows := objects(data, "invitations", "invites", "groupInvites", "groups", "list", "items")
	seen := make(map[model.ID]bool, len(rows))
	out := make([]groupInviteEntry, 0, len(rows))
	for _, r := range rows {
		info := r
		if sub := boardObject(r["groupInfo"]); sub != nil {
			info = sub
		} else if sub := boardObject(r["info"]); sub != nil {
			info = sub
		}
		gid := normalizeGroupID(model.ID(field(info, "groupId", "grid", "id")))
		if gid == "" {
			gid = normalizeGroupID(model.ID(field(r, "groupId", "grid", "id")))
		}
		if gid == "" || seen[gid] {
			continue
		}
		seen[gid] = true
		name := strings.TrimSpace(field(info, "name", "groupName", "displayName"))
		if name == "" {
			name = strings.TrimSpace(field(r, "name", "groupName", "displayName"))
		}
		if name == "" {
			name = "Nhóm " + gid.String()
		}
		avt := field(info, "avatar", "avt", "fullAvt", "groupAvatar")
		if avt == "" {
			avt = field(r, "avatar", "avt", "fullAvt", "groupAvatar")
		}
		if avt != "" && !avatarURL(avt) {
			avt = ""
		}
		isComm := boardNumber(info, "type", 0) == 2 || boardNumber(info, "groupType", 0) == 2 ||
			cloudFlag(info["isCommunity"]) || boardNumber(r, "type", 0) == 2 || cloudFlag(r["isCommunity"])
		inviterUID := normalizeUserID(model.ID(field(r, "inviterId", "inviterUid", "creatorId", "fromUid", "senderId", "uid")))
		inviterName := strings.TrimSpace(field(r, "inviterName", "creatorName", "fromName", "senderName"))
		invObj := boardObject(r["inviterInfo"])
		if invObj == nil {
			invObj = boardObject(r["inviter"])
		}
		if invObj != nil {
			if inviterUID == "" {
				inviterUID = normalizeUserID(model.ID(field(invObj, "userId", "uid", "id")))
			}
			if inviterName == "" {
				inviterName = strings.TrimSpace(field(invObj, "displayName", "dName", "zaloName", "name"))
			}
		}
		expTS := boardNumber(r, "expiredTime", boardNumber(r, "expireTime", boardNumber(r, "expiredTs", boardNumber(info, "expiredTime", 0))))
		if expTS > 0 && expTS < 1e11 {
			expTS *= 1000
		}
		if expTS > 0 && expTS <= time.Now().UnixMilli() {
			continue
		}
		statusStr := strings.ToUpper(strings.TrimSpace(field(r, "status", "state", "inviteStatus")))
		pendingReview := boardNumber(r, "type", 0) == 1 || boardNumber(r, "invitationType", 0) == 1 || cloudFlag(r["pendingReview"]) || cloudFlag(r["isPending"]) || cloudFlag(r["waitApprove"]) ||
			statusStr == "PENDING_REVIEW" || statusStr == "WAITING_APPROVAL" || boardNumber(r, "status", 0) == 2
		memberCount := int(boardNumber(info, "totalMember", boardNumber(info, "memberCount", boardNumber(r, "totalMember", 0))))
		out = append(out, groupInviteEntry{
			GroupID:       gid,
			Name:          name,
			Avatar:        avt,
			IsCommunity:   isComm,
			InviterUID:    inviterUID,
			InviterName:   inviterName,
			ExpiredTS:     expTS,
			PendingReview: pendingReview,
			MemberCount:   memberCount,
		})
	}
	if hasMore && lastGroup == "" && len(out) > 0 {
		lastGroup = out[len(out)-1].GroupID.String()
	}
	return out, hasMore, lastGroup
}

func resolveContactDisplayName(uid model.ID) string {
	uid = normalizeUserID(uid)
	if uid == "" {
		return ""
	}
	if alias := contactAliases.get(uid); alias != "" {
		return alias
	}
	if groups != nil {
		target := model.ID("u" + uid.String())
		for i, r := range groups.rows {
			if r.ID == target {
				if i < len(people) && people[i].name != "" {
					return people[i].name
				}
				if r.Name != "" {
					return r.Name
				}
				break
			}
		}
	}
	if name, _, ok := strangerDirectory.lookup(uid); ok && name != "" {
		return name
	}
	return ""
}

func formatGroupInviteExpiry(expiredTS int64, now time.Time) string {
	if expiredTS <= 0 {
		return ""
	}
	rem := time.Until(time.UnixMilli(expiredTS))
	if !now.IsZero() {
		rem = time.UnixMilli(expiredTS).Sub(now)
	}
	if rem <= 0 {
		return "Lời mời đã hết hạn"
	}
	hours := int(rem.Hours())
	if hours >= 24 {
		days := hours / 24
		return fmt.Sprintf("Hết hạn sau %d ngày", days)
	}
	if hours >= 1 {
		return fmt.Sprintf("Hết hạn sau %d giờ", hours)
	}
	mins := max(1, int(rem.Minutes()))
	return fmt.Sprintf("Hết hạn sau %d phút", mins)
}

func (p *contactCenterPanel) postUI(fn func()) {
	if p == nil || fn == nil {
		return
	}
	p.mu.Lock()
	p.pendingUI = append(p.pendingUI, fn)
	p.mu.Unlock()
	wakeUI()
}

func (p *contactCenterPanel) markRealtimeDirty() {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.realtimeDirty = true
	p.mu.Unlock()
	wakeUI()
}

func (p *contactCenterPanel) unreadFriendReqCount() int {
	if p == nil {
		return 0
	}
	n := countUnreadFriendRequests(p.incoming, p.lastReadTabTS.Load())
	if online != nil && len(online.friendRequests) > n && p.lastReadTabTS.Load() == 0 {
		n = len(online.friendRequests)
	}
	return n
}

func (p *contactCenterPanel) unreadGroupInvitesCount() int {
	if p == nil {
		return 0
	}
	return p.groupInvsUnread
}

func (p *contactCenterPanel) hasUnreadBadge() bool {
	if p == nil {
		return false
	}
	return p.unreadFriendReqCount() > 0 || p.groupInvsUnread > 0
}

// EXACT 4 Real Zalo PC left menu items (#ContactTabV2 — ZERO improvised tabs).
func (p *contactCenterPanel) menuItems() []contactMenuItem {
	return []contactMenuItem{
		{contactSectionFriends, "Friend_List_24_Line", "Danh sách bạn bè", 0},
		{contactSectionGroups, "Community_List_24_Line", "Danh sách nhóm và cộng đồng", 0},
		{contactSectionFriendReqs, "FriendReq_24_Line", "Lời mời kết bạn", p.unreadFriendReqCount()},
		{contactSectionGroupInvs, "CommunityRequest_24_Line", "Lời mời vào nhóm và cộng đồng", p.groupInvsUnread},
	}
}

func (p *contactCenterPanel) headerIcon() string {
	switch p.section {
	case contactSectionFriends:
		return "Friend_List_24_Line"
	case contactSectionGroups:
		return "Community_List_24_Line"
	case contactSectionFriendReqs:
		return "FriendReq_24_Line"
	case contactSectionGroupInvs:
		return "CommunityRequest_24_Line"
	default:
		return "Friend_List_24_Line"
	}
}

// headerTitle returns the clean Real Zalo PC section header title (NO count, NO "Thêm bạn" CTA).
func (p *contactCenterPanel) headerTitle() string {
	switch p.section {
	case contactSectionFriends:
		return "Danh sách bạn bè"
	case contactSectionGroups:
		return "Danh sách nhóm và cộng đồng"
	case contactSectionFriendReqs:
		return "Lời mời kết bạn"
	case contactSectionGroupInvs:
		return "Lời mời vào nhóm và cộng đồng"
	default:
		return "Danh bạ"
	}
}

func (p *contactCenterPanel) activeQuery() string {
	switch p.section {
	case contactSectionGroups:
		return p.groupQuery
	default:
		if p.friendQuery != "" || p.query == "" {
			return p.friendQuery
		}
		return p.query
	}
}

func (p *contactCenterPanel) setActiveQuery(s string) {
	switch p.section {
	case contactSectionGroups:
		p.groupQuery = s
	default:
		p.friendQuery = s
	}
	p.query = s
}

func (p *contactCenterPanel) onActivate() {
	if p == nil {
		return
	}
	now := time.Now()
	if !p.reqsLoaded || now.Sub(p.reqsLastFetch) > 45*time.Second {
		p.loadRequestsAsync(p.section == contactSectionFriendReqs)
	} else if p.section == contactSectionFriendReqs && p.unreadFriendReqCount() > 0 {
		p.loadRequestsAsync(true)
	}
	if !p.groupInvsLoaded || now.Sub(p.groupInvsLast) > 45*time.Second {
		p.loadGroupInvitesAsync(false)
	}
}

func (p *contactCenterPanel) selectSection(sec contactSection) {
	if p == nil {
		return
	}
	p.section = sec
	p.scrollY = 0
	p.maxScroll = 0
	p.status = ""
	p.blurSearch()
	p.query = p.activeQuery()
	switch sec {
	case contactSectionFriendReqs:
		if len(p.incoming) > 0 {
			p.lastReadTabTS.Store(time.Now().UnixMilli())
		}
		p.loadRequestsAsync(true)
	case contactSectionGroupInvs:
		p.groupInvsUnread = 0
		if !p.groupInvsLoaded || time.Since(p.groupInvsLast) > 30*time.Second {
			p.loadGroupInvitesAsync(false)
		}
	}
}

func (p *contactCenterPanel) blurSearch() {
	p.searchFocused = false
	p.searchAllSel = false
	p.preedit = ""
	p.preeditStart = 0
	p.preeditLen = 0
	if focus == "contact-search" {
		focus = ""
	}
}

func (p *contactCenterPanel) loadRequestsAsync(markRead bool) {
	if p == nil || online == nil || online.c == nil || online.ctx == nil {
		return
	}
	p.mu.Lock()
	if p.reqsLoading {
		p.mu.Unlock()
		return
	}
	p.reqsLoading = true
	p.mu.Unlock()

	n := online
	c, baseCtx := n.c, n.ctx
	self := c.SelfID()
	go func() {
		ctx, cancel := context.WithTimeout(baseCtx, 15*time.Second)
		incoming, sent, suggestions, err := fetchFriendCenterLists(ctx, c, markRead)
		cancel()
		p.postUI(func() {
			p.mu.Lock()
			p.reqsLoading = false
			p.mu.Unlock()
			if err != nil || online != n || n.closed.Load() || baseCtx.Err() != nil || n.c != c || c.SelfID() != self {
				return
			}
			p.reqsLoaded = true
			p.reqsLastFetch = time.Now()
			p.incoming = incoming
			p.sent = sent
			p.suggestions = suggestions
			p.loadFriendCenterGroups(n)
			if markRead {
				p.lastReadTabTS.Store(time.Now().UnixMilli())
			}
		})
	}()
}

// The request and suggestion cards share a single optional lookup. A missing
// response must not look like a successful lookup with zero groups.
type friendCenterGroups struct {
	session context.Context
	self    model.ID
	cancel  context.CancelFunc
	byUID   map[model.ID][]model.ID
}

func (p *contactCenterPanel) friendCenterIDs(self model.ID) []model.ID {
	ids := make([]model.ID, 0, len(p.incoming)+len(p.suggestions))
	seen := make(map[model.ID]bool, cap(ids))
	for _, list := range [][]friendRequestEntry{p.incoming, p.suggestions} {
		for _, item := range list {
			uid := normalizeUserID(item.UID)
			if uid != "" && uid != self && !seen[uid] {
				seen[uid] = true
				ids = append(ids, uid)
			}
		}
	}
	return ids
}

func decodeFriendCenterGroups(raw json.RawMessage, uids []model.ID) map[model.ID][]model.ID {
	root := boardObject(decodeObject(raw))
	related := boardObject(decodeObject(root["groupRelateds"]))
	if related == nil {
		return nil
	}
	out := make(map[model.ID][]model.ID, len(related))
	for _, uid := range uids {
		b, ok := related[uid.String()]
		if !ok {
			continue // No entry means zero on the card, without replacing a cached profile.
		}
		if string(b) == "null" {
			out[uid] = []model.ID{}
			continue
		}
		rows, ok := relatedGroupRows(b, uid)
		if !ok {
			return nil
		}
		ids := make([]model.ID, 0, len(rows))
		for _, row := range rows {
			ids = append(ids, row.GroupID)
		}
		out[uid] = ids
	}
	return out
}

func (p *contactCenterPanel) loadFriendCenterGroups(n *network) {
	if p.related != nil && p.related.cancel != nil {
		p.related.cancel()
	}
	p.related = nil
	if p.section != contactSectionFriendReqs || n == nil || n != online || n.ctx == nil || n.ctx.Err() != nil ||
		n.closed.Load() || n.c == nil || n.c.Friend == nil || !n.c.ChatDisplayConfig().CommonGroupsFriendList {
		return
	}
	c := n.c
	self := c.SelfID()
	ids := p.friendCenterIDs(self)
	if len(ids) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(n.ctx, 10*time.Second)
	batch := &friendCenterGroups{session: n.ctx, self: self, cancel: cancel}
	p.related = batch
	go func() {
		defer cancel()
		raw, err := c.Friend.GetRelatedGroups(ctx, ids)
		var byUID map[model.ID][]model.ID
		if err == nil && ctx.Err() == nil {
			byUID = decodeFriendCenterGroups(raw, ids)
		}
		p.postUI(func() {
			if p.related != batch || online != n || n.closed.Load() || batch.session.Err() != nil ||
				n.c != c || c.SelfID() != self || !c.ChatDisplayConfig().CommonGroupsFriendList {
				return
			}
			batch.cancel = nil
			batch.byUID = byUID
			if byUID != nil {
				n.refreshPeerGroups(byUID)
			}
		})
	}()
}

func (b *friendCenterGroups) ready() bool {
	return b != nil && b.byUID != nil && b.session.Err() == nil && online != nil && online.ctx == b.session &&
		!online.closed.Load() && online.c != nil && online.c.SelfID() == b.self &&
		online.c.ChatDisplayConfig().CommonGroupsFriendList && online.hidden.state() == hiddenReady
}

func (b *friendCenterGroups) label(uid model.ID) (string, bool) {
	count := 0
	for _, gid := range b.byUID[uid] {
		if !hiddenChat(gid) {
			count++
		}
	}
	if count == 0 {
		return "Chưa có nhóm chung", false
	}
	return fmt.Sprintf("%d nhóm chung", count), true
}

func (p *contactCenterPanel) openFriendCenterGroups(batch *friendCenterGroups, entry friendRequestEntry) {
	if p.related != batch || !batch.ready() || social != nil || !entry.IsSuggestion || hiddenChat("u"+entry.UID) {
		return
	}
	var items []mutualGroupItem
	for _, gid := range batch.byUID[entry.UID] {
		if !hiddenChat(gid) {
			items = append(items, mutualGroupItem{GroupID: gid, Name: "Nhóm " + gid.String(), Slot: -1})
		}
	}
	if len(items) == 0 {
		return
	}
	if groups != nil {
		items = hydrateMutualGroupMetadata(items, groups.rows, people)
	}
	closeMenu()
	social = &socialDialog{
		mode: "mutualGroups", field: "search", slot: -1, target: entry.UID, targetName: entry.DisplayName,
		profile:      &profileRecord{UID: entry.UID, DisplayName: entry.DisplayName, Avatar: entry.Avatar},
		mutualLoaded: true, mutualGroups: items, picked: map[model.ID]bool{}, editGender: -1, avatarSelected: -1,
	}
	social.syncMutualChoices()
}

// PC includes hidden peers in the metadata request but filters them out of
// MULTI_ITEM. Keep the original list intact for later visibility changes.
func (p *contactCenterPanel) visibleSuggestions() []friendRequestEntry {
	if online == nil {
		return p.suggestions
	}
	if online.hidden.state() != hiddenReady {
		return nil
	}
	hidden := func(e friendRequestEntry) bool { return hiddenChat("u" + e.UID) }
	if len(online.hidden.snapshot.Threads) > 0 && slices.ContainsFunc(p.suggestions, hidden) {
		return slices.DeleteFunc(slices.Clone(p.suggestions), hidden)
	}
	return p.suggestions
}

// PC starts at page zero. The continuation uses the number of displayed
// invitations and the last raw group ID, including after an item is removed.
func (p *contactCenterPanel) groupInvitePage(loadMore bool) zalo.GroupInviteBoxListReq {
	req := zalo.GroupInviteBoxListReq{InvPerPage: 12, MPage: 1, MCount: 10}
	if loadMore {
		req.Page = len(p.groupInvites) / req.InvPerPage
		req.LastGroup = strings.TrimPrefix(p.groupInvsLastID, "g")
	}
	return req
}

func (p *contactCenterPanel) loadGroupInvitesAsync(loadMore bool) {
	if p == nil || online == nil || online.c == nil || online.ctx == nil {
		return
	}
	p.mu.Lock()
	if p.groupInvsLoading {
		p.mu.Unlock()
		return
	}
	p.groupInvsLoading = true
	p.mu.Unlock()

	c := online.c
	baseCtx := online.ctx
	req := p.groupInvitePage(loadMore)
	owner := online
	go func() {
		ctx, cancel := context.WithTimeout(baseCtx, 15*time.Second)
		raw, err := c.Group.ListInviteBox(ctx, req)
		cancel()
		if err != nil {
			p.postUI(func() {
				p.mu.Lock()
				p.groupInvsLoading = false
				p.mu.Unlock()
			})
			return
		}
		items, hasMore, lastGroup := decodeGroupInvites(raw)
		p.postUI(func() {
			p.mu.Lock()
			p.groupInvsLoading = false
			p.mu.Unlock()
			if online != owner || baseCtx.Err() != nil {
				return
			}
			// Aliases and contacts are UI-owned. Resolve them only after posting.
			for i, inv := range items {
				if inv.InviterUID != "" {
					if localName := resolveContactDisplayName(inv.InviterUID); localName != "" && localName != inv.InviterUID.String() {
						items[i].InviterName = localName
					}
				}
			}
			wasLoaded := p.groupInvsLoaded
			p.groupInvsLoaded = true
			p.groupInvsLast = time.Now()
			p.groupInvsHasMore = hasMore
			p.groupInvsLastID = lastGroup
			if loadMore {
				p.groupInvsPage = req.Page
				seen := make(map[model.ID]bool, len(p.groupInvites))
				for _, cur := range p.groupInvites {
					seen[cur.GroupID] = true
				}
				for _, it := range items {
					if !seen[it.GroupID] {
						seen[it.GroupID] = true
						p.groupInvites = append(p.groupInvites, it)
					}
				}
			} else {
				p.groupInvsPage = req.Page
				prevCount := len(p.groupInvites)
				p.groupInvites = items
				if p.section == contactSectionGroupInvs {
					p.groupInvsUnread = 0
				} else if !wasLoaded {
					p.groupInvsUnread = len(items)
				} else if len(items) > prevCount {
					p.groupInvsUnread += len(items) - prevCount
				}
			}
		})
	}()
}

func (p *contactCenterPanel) pollWorkspace() bool {
	if p == nil {
		return false
	}
	p.mu.Lock()
	var cbs []func()
	if len(p.pendingUI) > 0 {
		cbs = p.pendingUI
		p.pendingUI = nil
	}
	rtDirty := p.realtimeDirty
	p.realtimeDirty = false
	p.mu.Unlock()

	changed := false
	for _, fn := range cbs {
		if fn != nil {
			fn()
			changed = true
		}
	}
	if rtDirty {
		changed = true
		if online != nil && online.c != nil {
			p.loadRequestsAsync(contactsOnly && p.section == contactSectionFriendReqs)
		}
	}
	return changed
}

func (p *contactCenterPanel) rowMatchesLabelID(rowID model.ID, labelID int) bool {
	if labelID <= 0 || groups == nil {
		return true
	}
	l, ok := groups.accountLabelByID(labelID)
	if !ok {
		return false
	}
	convKey := labelConversation(rowID)
	return slices.Contains(l.Conversations, convKey) || slices.Contains(l.Conversations, rowID.String())
}

func (p *contactCenterPanel) filteredFriends() []personChoice {
	base := friendPickerChoices(nil)
	qRaw := p.friendQuery
	if qRaw == "" && p.section == contactSectionFriends {
		qRaw = p.query
	}
	q := searchFold(strings.TrimSpace(qRaw))
	out := make([]personChoice, 0, len(base))
	for _, c := range base {
		if p.friendLabelID > 0 {
			rowID := model.ID("u" + c.id.String())
			if c.slot >= 0 && groups != nil && c.slot < len(groups.rows) {
				rowID = groups.rows[c.slot].ID
			}
			if !p.rowMatchesLabelID(rowID, p.friendLabelID) {
				continue
			}
		}
		if q != "" && !strings.Contains(searchFold(c.name), q) {
			continue
		}
		out = append(out, c)
	}
	slices.SortStableFunc(out, func(a, b personChoice) int {
		ka, kb := alphaSectionKey(a.name), alphaSectionKey(b.name)
		if ka != kb {
			if ka == "#" {
				return 1
			}
			if kb == "#" {
				return -1
			}
			return strings.Compare(ka, kb)
		}
		if cmp := strings.Compare(searchFold(a.name), searchFold(b.name)); cmp != 0 {
			return cmp
		}
		if cmp := strings.Compare(strings.ToLower(a.name), strings.ToLower(b.name)); cmp != 0 {
			return cmp
		}
		return strings.Compare(a.id.String(), b.id.String())
	})
	if p.friendSort == contactSortAlphaDesc || p.sortDesc {
		slices.Reverse(out)
	}
	return out
}

func (p *contactCenterPanel) filteredGroupChoices() []contactGroupChoice {
	if groups == nil {
		return nil
	}
	qRaw := p.groupQuery
	if qRaw == "" && p.section == contactSectionGroups {
		qRaw = p.query
	}
	q := searchFold(strings.TrimSpace(qRaw))
	out := make([]contactGroupChoice, 0, len(groups.rows))
	for i, r := range groups.rows {
		if r.Direct || r.Left || hiddenChat(r.ID) {
			continue
		}
		name := r.Name
		if i < len(people) && people[i].name != "" {
			name = people[i].name
		}
		if q != "" && !strings.Contains(searchFold(name), q) {
			continue
		}
		policy := policyForThread(r.ID)
		isComm := r.IsCommunity || policy.IsCommunity
		switch p.groupFilter {
		case contactGroupFilterLabel:
			if !p.rowMatchesLabelID(r.ID, p.groupFilterLbl) {
				continue
			}
		case contactGroupFilterAdminGroup:
			if isComm || !isAdminRole(policy.Role) {
				continue
			}
		case contactGroupFilterAdminCommunity:
			if !isComm || !isAdminRole(policy.Role) {
				continue
			}
		}
		role := ""
		if r.Members > 0 {
			role = fmt.Sprintf("%d thành viên", r.Members)
		}
		out = append(out, contactGroupChoice{
			personChoice: personChoice{
				id:     normalizeGroupID(r.ID),
				slot:   i,
				name:   name,
				avatar: r.Avatar,
				role:   role,
			},
			rowID:       r.ID,
			at:          r.At,
			members:     r.Members,
			isCommunity: isComm,
		})
	}
	slices.SortStableFunc(out, func(a, b contactGroupChoice) int {
		switch p.groupSort {
		case contactGroupSortActDesc:
			if a.at != b.at {
				if a.at > b.at {
					return -1
				}
				return 1
			}
		case contactGroupSortActAsc:
			if a.at != b.at {
				if a.at < b.at {
					return -1
				}
				return 1
			}
		case contactGroupSortAlphaDesc:
			if cmp := strings.Compare(searchFold(a.name), searchFold(b.name)); cmp != 0 {
				return -cmp
			}
		case contactGroupSortAlphaAsc:
			if cmp := strings.Compare(searchFold(a.name), searchFold(b.name)); cmp != 0 {
				return cmp
			}
		}
		if cmp := strings.Compare(searchFold(a.name), searchFold(b.name)); cmp != 0 {
			return cmp
		}
		return strings.Compare(a.id.String(), b.id.String())
	})
	return out
}

func (p *contactCenterPanel) filteredGroups() []personChoice {
	items := p.filteredGroupChoices()
	out := make([]personChoice, len(items))
	for i, it := range items {
		out[i] = it.personChoice
	}
	return out
}

func (p *contactCenterPanel) addHit(x, y, w, h int, fn func(right bool)) {
	p.addHitHover(x, y, w, h, "", fn)
}

func (p *contactCenterPanel) addHitHover(x, y, w, h int, hoverKey string, fn func(right bool)) {
	if fn == nil || w <= 0 || h <= 0 {
		return
	}
	p.hits = append(p.hits, contactHitRect{x: x, y: y, w: w, h: h, hoverKey: hoverKey, onClick: fn})
}

func (p *contactCenterPanel) addHitClipped(x, y, w, h, clipTop, clipBot int, hoverKey string, fn func(right bool)) {
	if fn == nil || w <= 0 || h <= 0 {
		return
	}
	iy0 := max(y, clipTop)
	iy1 := min(y+h, clipBot)
	if iy1 <= iy0 {
		return
	}
	p.hits = append(p.hits, contactHitRect{x: x, y: iy0, w: w, h: iy1 - iy0, hoverKey: hoverKey, onClick: fn})
}

func drawContactAvatar(slot int, ownerKey, name, avatarLink string, x, y, d int) {
	pal := theme
	if slot >= 0 && slot < len(people) {
		user(slot, x, y, d)
		return
	}
	if avatarLink != "" && photos != nil && photos.showOwner(ownerKey, avatarLink, x, y, d) {
		circleStroke(x, y, d, pal.borderAlpha.rgb, pal.borderAlpha.a)
		return
	}
	drawFallbackAvatar(ownerKey, name, x, y, d)
	circleStroke(x, y, d, pal.borderAlpha.rgb, pal.borderAlpha.a)
}

// drawMainShell renders the full-bleed 2-pane Zalo PC Contacts workspace inside (x, y, w, h),
// leaving the top 64px (#contact-search) of the left 344px pane intact (drawn by drawLeftSearchBar).
func (p *contactCenterPanel) drawMainShell(x, y, w, h int) {
	p.drawWorkspace(x, y, w, h, false)
}

// drawRect renders the standalone 2-pane Contacts workspace (used by tests and sheetPanel).
func (p *contactCenterPanel) drawRect(x, y, w, h int) {
	p.drawWorkspace(x, y, w, h, true)
}

func (p *contactCenterPanel) drawWorkspace(x, y, w, h int, fillTopLeft bool) {
	p.hits = p.hits[:0]
	p.lastBounds = rr(x, y, w, h)
	p.searchBoxRect = rect{}
	pal := theme

	leftW := contactLeftMenuW
	if w < 700 {
		leftW = min(contactLeftMenuW, max(220, w/3))
	}
	rightX := x + leftW
	rightW := max(0, w-leftW)

	// Left pane (.contact-tab-v2 > .menu-contact): top 64px belongs to #contact-search.
	if fillTopLeft {
		fill(x, y, leftW, searchH, pal.bg)
	}
	fill(x, y+searchH, leftW, max(0, h-searchH), pal.bg)
	fill(rightX-1, y, 1, h, pal.dividerBold)

	// Exact 4 vertical menu items starting flush below #contact-search (y + 64 + 4).
	my := y + searchH + contactMenuItemGap
	for _, item := range p.menuItems() {
		if my+contactMenuItemH > y+h {
			break
		}
		ix, iw := x+8, leftW-16
		hk := fmt.Sprintf("menu:%d", item.sec)
		if p.section == item.sec {
			box(ix, my, iw, contactMenuItemH, 6, pal.selected)
		} else if p.hoverKey == hk {
			box(ix, my, iw, contactMenuItemH, 6, pal.hover)
		}
		// Upstream CSS: both normal AND selected items use --text-primary (NOT blue!).
		ico(item.icon, ix+26, my+contactMenuItemH/2, 20, pal.fg)
		titleMaxW := iw - 64
		if item.badge > 0 {
			titleMaxW -= 20
		}
		str(ix+48, my+contactMenuItemH/2, pcFontBody, trim(item.title, max(24, titleMaxW), pcFontBody, 0), pal.fg, 0)
		if item.badge > 0 {
			// Red .menu__unread-dot on right edge of menu item.
			circle(ix+iw-20, my+contactMenuItemH/2-4, 8, pal.badgeRed)
		}
		sec := item.sec
		p.addHitHover(ix, my, iw, contactMenuItemH, hk, func(_ bool) {
			p.selectSection(sec)
		})
		my += contactMenuItemH + contactMenuItemGap
	}

	if rightW < 120 {
		return
	}

	// Right pane (.contact-pages.page-container):
	// Top 64px header (.head__page__contact__tab) flush with #contact-search (24px icon + title ONLY).
	fill(rightX, y, rightW, contactHeaderH, pal.bg)
	fill(rightX, y+contactHeaderH-1, rightW, 1, pal.dividerBold)
	ico(p.headerIcon(), rightX+31, y+contactHeaderH/2, 24, pal.fg)
	str(rightX+54, y+contactHeaderH/2, pcFont16, trim(p.headerTitle(), max(40, rightW-74), pcFont16, 1), pal.fg, 1)

	bodyY := y + contactHeaderH
	bodyH := max(0, h-contactHeaderH)
	fill(rightX, bodyY, rightW, bodyH, pal.surfaceSubtle)
	if bodyH <= 0 {
		return
	}

	switch p.section {
	case contactSectionFriends:
		p.drawFriendsPage(rightX, bodyY, rightW, bodyH)
	case contactSectionGroups:
		p.drawGroupsPage(rightX, bodyY, rightW, bodyH)
	case contactSectionFriendReqs:
		p.drawFriendRequestsPage(rightX, bodyY, rightW, bodyH)
	case contactSectionGroupInvs:
		p.drawGroupInvitationsPage(rightX, bodyY, rightW, bodyH)
	}
}

func (p *contactCenterPanel) friendSortLabel() string {
	if p.friendSort == contactSortAlphaDesc || p.sortDesc {
		return "Tên (Z-A)"
	}
	return "Tên (A-Z)"
}

func (p *contactCenterPanel) friendFilterLabel() string {
	if p.friendLabelID > 0 && groups != nil {
		if l, ok := groups.accountLabelByID(p.friendLabelID); ok {
			if t := resolveLabelText(l); t != "" {
				return t
			}
		}
	}
	return "Tất cả"
}

func (p *contactCenterPanel) groupSortLabel() string {
	switch p.groupSort {
	case contactGroupSortActAsc:
		return "Hoạt động (cũ → mới)"
	case contactGroupSortAlphaAsc:
		return "Tên (A-Z)"
	case contactGroupSortAlphaDesc:
		return "Tên (Z-A)"
	default:
		return "Hoạt động (mới → cũ)"
	}
}

func (p *contactCenterPanel) groupFilterLabel() string {
	switch p.groupFilter {
	case contactGroupFilterLabel:
		if p.groupFilterLbl > 0 && groups != nil {
			if l, ok := groups.accountLabelByID(p.groupFilterLbl); ok {
				if t := resolveLabelText(l); t != "" {
					return t
				}
			}
		}
		return "Phân loại"
	case contactGroupFilterAdminGroup:
		return "Nhóm tôi quản lý"
	case contactGroupFilterAdminCommunity:
		return "Cộng đồng tôi quản lý"
	default:
		return "Tất cả"
	}
}

func (p *contactCenterPanel) openLabelFilterSubmenu(isGroups bool, anchorX, anchorY int) {
	var b menuBuilder
	var labels []model.Label
	if groups != nil {
		labels = groups.accountLabels()
	}
	activeID := p.friendLabelID
	if isGroups {
		if p.groupFilter == contactGroupFilterLabel {
			activeID = p.groupFilterLbl
		} else {
			activeID = 0
		}
	}
	for _, l := range labels {
		lbl := l
		text := resolveLabelText(lbl)
		if lbl.ID <= 0 || text == "" {
			continue
		}
		st := menuItemStyle{
			checked:   activeID == lbl.ID,
			iconColor: parseLabelColor(lbl.Color),
		}
		b.push("Tag_24_Filled", text, func() {
			if isGroups {
				p.groupFilter = contactGroupFilterLabel
				p.groupFilterLbl = lbl.ID
			} else {
				p.friendLabelID = lbl.ID
			}
			p.scrollY = 0
		}, st)
	}
	if len(b.items) == 0 {
		b.addDisabled("outline-tag", "Chưa có thẻ phân loại", nil)
	}
	b.sep()
	b.add("outline-tag", "Quản lý thẻ phân loại", func() {
		if online != nil || live {
			manageAccountLabels(-1)
		} else {
			labelMenu(-1)
		}
	})
	popupStyled(anchorX, anchorY, b.items)
}

func (p *contactCenterPanel) openSortDropdown(isGroups bool, anchorX, anchorY int) {
	var b menuBuilder
	if !isGroups {
		curDesc := p.friendSort == contactSortAlphaDesc || p.sortDesc
		b.push("", "Tên (A-Z)", func() {
			p.friendSort = contactSortAlphaAsc
			p.sortDesc = false
			p.scrollY = 0
		}, menuItemStyle{checked: !curDesc})
		b.push("", "Tên (Z-A)", func() {
			p.friendSort = contactSortAlphaDesc
			p.sortDesc = true
			p.scrollY = 0
		}, menuItemStyle{checked: curDesc})
	} else {
		opts := []struct {
			mode  contactGroupSort
			label string
		}{
			{contactGroupSortActDesc, "Hoạt động (mới → cũ)"},
			{contactGroupSortActAsc, "Hoạt động (cũ → mới)"},
			{contactGroupSortAlphaAsc, "Tên (A-Z)"},
			{contactGroupSortAlphaDesc, "Tên (Z-A)"},
		}
		for _, opt := range opts {
			m := opt.mode
			b.push("", opt.label, func() {
				p.groupSort = m
				p.scrollY = 0
			}, menuItemStyle{checked: p.groupSort == m})
		}
	}
	popupStyled(anchorX, anchorY, b.items)
}

func (p *contactCenterPanel) openFilterDropdown(isGroups bool, anchorX, anchorY int) {
	var b menuBuilder
	if !isGroups {
		b.push("", "Tất cả", func() {
			p.friendLabelID = 0
			p.scrollY = 0
		}, menuItemStyle{checked: p.friendLabelID == 0})
		b.push("", "Phân loại", func() {
			p.openLabelFilterSubmenu(false, anchorX, anchorY)
		}, menuItemStyle{hasSubmenu: true, checked: p.friendLabelID > 0})
	} else {
		b.push("", "Tất cả", func() {
			p.groupFilter = contactGroupFilterAll
			p.groupFilterLbl = 0
			p.scrollY = 0
		}, menuItemStyle{checked: p.groupFilter == contactGroupFilterAll})
		b.push("", "Phân loại", func() {
			p.openLabelFilterSubmenu(true, anchorX, anchorY)
		}, menuItemStyle{hasSubmenu: true, checked: p.groupFilter == contactGroupFilterLabel})
		b.push("", "Nhóm tôi quản lý", func() {
			p.groupFilter = contactGroupFilterAdminGroup
			p.groupFilterLbl = 0
			p.scrollY = 0
		}, menuItemStyle{checked: p.groupFilter == contactGroupFilterAdminGroup})
		b.push("", "Cộng đồng tôi quản lý", func() {
			p.groupFilter = contactGroupFilterAdminCommunity
			p.groupFilterLbl = 0
			p.scrollY = 0
		}, menuItemStyle{checked: p.groupFilter == contactGroupFilterAdminCommunity})
	}
	popupStyled(anchorX, anchorY, b.items)
}

// drawFilterBar renders the shared 1fr 1fr filter bar (64px wide, 112px stacked < 520px).
func (p *contactCenterPanel) drawFilterBar(x, y, w int, isGroups bool) int {
	pal := theme
	compact := w < 520
	barH := contactFilterH
	if compact {
		barH = contactFilterCompH
	}
	innerW := max(120, w-32)
	var searchRect, sortRect, filterRect shellRect
	if compact {
		searchRect = shellRect{x + 16, y + 16, innerW, 32}
		dropW := max(80, (innerW-8)/2)
		sortRect = shellRect{x + 16, y + 64, dropW, 32}
		filterRect = shellRect{x + 16 + dropW + 8, y + 64, innerW - dropW - 8, 32}
	} else {
		halfW := max(120, (innerW-8)/2)
		searchRect = shellRect{x + 16, y + 16, halfW, 32}
		rightHalfW := max(120, innerW-halfW-8)
		dropW := max(60, (rightHalfW-8)/2)
		sortRect = shellRect{x + 16 + halfW + 8, y + 16, dropW, 32}
		filterRect = shellRect{sortRect.right() + 8, y + 16, max(60, rightHalfW-dropW-8), 32}
	}

	// 1. Outline search input ("Tìm bạn" / "Tìm kiếm...")
	p.searchBoxRect = rr(searchRect.X, searchRect.Y, searchRect.W, searchRect.H)
	q := p.activeQuery()
	placeholder := "Tìm bạn"
	if isGroups {
		placeholder = "Tìm kiếm..."
	}
	sBg := pal.inputOutlineBg
	if p.hoverKey == "filter:search" && !p.searchFocused {
		sBg = pal.hover
	}
	box(searchRect.X, searchRect.Y, searchRect.W, searchRect.H, 6, sBg)
	if p.searchFocused {
		strokeBox(searchRect.X, searchRect.Y, searchRect.W, searchRect.H, 6, pal.inputFocusBorder)
	} else {
		strokeBox(searchRect.X, searchRect.Y, searchRect.W, searchRect.H, 6, pal.borderSubtle)
	}
	ico("outline-search", searchRect.X+16, searchRect.cy(), 15, pal.sub)
	textMaxW := max(24, searchRect.W-44)
	if q != "" {
		textMaxW = max(24, searchRect.W-64)
	}
	composing := p.searchFocused && p.preedit != ""
	if q == "" && !composing {
		str(searchRect.X+32, searchRect.cy(), pcFontBody, trim(placeholder, textMaxW, pcFontBody, 0), pal.soft, 0)
		if p.searchFocused {
			fill(searchRect.X+32, searchRect.Y+7, 1, 18, pal.fg)
		}
	} else if composing {
		pre := trim(p.preedit, textMaxW, pcFontBody, 0)
		preW := width(pre, pcFontBody, 0)
		base := ""
		if q != "" && !p.searchAllSel {
			base = trim(q, max(0, textMaxW-preW), pcFontBody, 0)
		}
		baseW := width(base, pcFontBody, 0)
		if base != "" {
			str(searchRect.X+32, searchRect.cy(), pcFontBody, base, pal.fg, 0)
		}
		str(searchRect.X+32+baseW, searchRect.cy(), pcFontBody, pre, pal.fg, 0)
		fill(searchRect.X+32+baseW, searchRect.Y+24, max(1, preW), 1, pal.accent)
		fill(searchRect.X+32+baseW+preW, searchRect.Y+7, 1, 18, pal.fg)
	} else {
		shown := trim(q, textMaxW, pcFontBody, 0)
		sw := width(shown, pcFontBody, 0)
		if p.searchFocused && p.searchAllSel && sw > 0 {
			fill(searchRect.X+32, searchRect.Y+7, sw, 18, pal.inputSelBg)
		}
		str(searchRect.X+32, searchRect.cy(), pcFontBody, shown, pal.fg, 0)
		if p.searchFocused {
			fill(searchRect.X+32+sw, searchRect.Y+7, 1, 18, pal.fg)
		}
	}
	p.addHitHover(searchRect.X, searchRect.Y, searchRect.W, searchRect.H, "filter:search", func(_ bool) {
		p.searchFocused = true
		p.searchAllSel = false
		focus = "contact-search"
	})
	if q != "" {
		clearInk := pal.label
		if p.hoverKey == "filter:clear" {
			clearInk = pal.accent
		}
		ico("solid-close", searchRect.right()-16, searchRect.cy(), 14, clearInk)
		p.addHitHover(searchRect.right()-28, searchRect.Y, 28, searchRect.H, "filter:clear", func(_ bool) {
			p.setActiveQuery("")
			p.preedit = ""
			p.searchAllSel = false
			p.scrollY = 0
			p.searchFocused = true
			focus = "contact-search"
		})
	}

	// 2. Sort dropdown button
	drawDropBtn := func(r shellRect, hoverKey, leadIcon, label string, active bool, onClick func()) {
		bg := pal.inputOutlineBg
		if p.hoverKey == hoverKey {
			bg = pal.hover
		}
		box(r.X, r.Y, r.W, r.H, 5, bg)
		borderCol := pal.field
		if theme == night {
			borderCol = pal.borderSubtle
		}
		ink := pal.fg
		if active {
			borderCol = pal.inputFocusBorder
			ink = pal.accent
		}
		strokeBox(r.X, r.Y, r.W, r.H, 5, borderCol)
		ico(leadIcon, r.X+16, r.cy(), 16, ink)
		str(r.X+30, r.cy(), pcFontBody, trim(label, max(24, r.W-54), pcFontBody, 0), ink, 0)
		ico("Chevron_Down_24_Line", r.right()-14, r.cy(), 14, pal.sub)
		p.addHitHover(r.X, r.Y, r.W, r.H, hoverKey, func(_ bool) { onClick() })
	}

	sortLabel := p.friendSortLabel()
	sortActive := p.friendSort != contactSortAlphaAsc || p.sortDesc
	if isGroups {
		sortLabel = p.groupSortLabel()
		sortActive = p.groupSort != contactGroupSortActDesc
	}
	drawDropBtn(sortRect, "filter:sort", "sort-kb", sortLabel, sortActive, func() {
		p.openSortDropdown(isGroups, sortRect.X, sortRect.bottom()+4)
	})

	fltLabel := p.friendFilterLabel()
	fltActive := p.friendLabelID > 0
	if isGroups {
		fltLabel = p.groupFilterLabel()
		fltActive = p.groupFilter != contactGroupFilterAll
	}
	drawDropBtn(filterRect, "filter:filter", "filter", fltLabel, fltActive, func() {
		p.openFilterDropdown(isGroups, filterRect.X, filterRect.bottom()+4)
	})

	return barH
}

func (p *contactCenterPanel) openRowLabelMenu(rowID model.ID, slot, x, y int) {
	if groups == nil {
		return
	}
	if online == nil && !live {
		labelMenu(slot)
		return
	}
	labels := groups.accountLabels()
	convKey := labelConversation(rowID)
	var b menuBuilder
	for _, l := range labels {
		lbl := l
		text := resolveLabelText(lbl)
		if lbl.ID <= 0 || text == "" {
			continue
		}
		assigned := slices.Contains(lbl.Conversations, convKey) || slices.Contains(lbl.Conversations, rowID.String())
		st := menuItemStyle{
			checked:   assigned,
			iconColor: parseLabelColor(lbl.Color),
		}
		b.push("Tag_24_Filled", text, func() {
			if online == nil || online.c == nil || online.ctx == nil {
				labelMenu(slot)
				return
			}
			cur := cloneAccountLabels(groups.accountLabels())
			ver, hasVer := online.labels.version, online.labels.hasVersion
			add, remove := []string{convKey}, []string{}
			if assigned {
				add, remove = remove, add
			}
			c := online.c
			baseCtx := online.ctx
			go func() {
				ctx, cancel := context.WithTimeout(baseCtx, 12*time.Second)
				snap, err := assignAccountLabel(ctx, c, cur, ver, hasVer, lbl.ID, add, remove)
				cancel()
				p.postUI(func() {
					if err != nil {
						notice("Không thể cập nhật phân loại")
						return
					}
					applyAccountLabelSnapshot(snap)
					notice("Đã cập nhật thẻ phân loại")
				})
			}()
		}, st)
	}
	if len(b.items) == 0 {
		b.addDisabled("outline-tag", "Chưa có thẻ phân loại", nil)
	}
	b.sep()
	b.add("outline-tag", "Quản lý thẻ phân loại", func() { manageAccountLabels(slot) })
	popupStyled(x, y, b.items)
}

func (p *contactCenterPanel) openFriendChat(choice personChoice) {
	p.close()
	dismissSheet()
	if choice.slot >= 0 && groups != nil && choice.slot < len(groups.rows) {
		focusConversation(choice.slot)
		if isCompactLayout(W) {
			compactShowChat = true
		}
		return
	}
	if openDirectChat(choice.id, choice.name, choice.avatar, true) && isCompactLayout(W) {
		compactShowChat = true
	}
}

// openContactRowMenu opens the exact native Zalo PC "Contact" zmenu for a friend row.
func (p *contactCenterPanel) openContactRowMenu(choice personChoice, x, y int) {
	rowID := model.ID("u" + choice.id.String())
	if choice.slot >= 0 && groups != nil && choice.slot < len(groups.rows) {
		rowID = groups.rows[choice.slot].ID
	}
	var b menuBuilder
	b.add("User_24_Line", "Xem thông tin", func() {
		if choice.slot >= 0 && groups != nil && choice.slot < len(groups.rows) {
			openPeerProfile(choice.slot)
			return
		}
		openProfileByUser(&model.UserProfile{
			UID:         choice.id,
			DisplayName: choice.name,
			Avatar:      choice.avatar,
			IsFr:        1,
		}, "")
	})
	b.sep()
	b.addSubmenu("outline-tag", "Phân loại", func() {
		p.openRowLabelMenu(rowID, choice.slot, x, y)
	})
	b.add("Edit_1_24_Line", "Đặt tên gợi nhớ", func() {
		if choice.slot >= 0 && groups != nil && choice.slot < len(groups.rows) {
			contactAliasEditor(choice.slot, nil)
		} else {
			contactAliasEditorByUID(choice.id, choice.name, nil)
		}
	})
	b.sep()
	blocked := contactRelations.isBlocked(choice.id)
	if blocked {
		b.add("Block_24_Line", "Bỏ chặn", func() {
			confirm("Bỏ chặn", "Bỏ chặn "+choice.name+"?", func() {
				if online == nil || online.c == nil || online.ctx == nil {
					contactRelations.setBlocked(choice.id, false)
					return
				}
				c, arch, baseCtx := online.c, online.archive, online.ctx
				go func() {
					ctx, cancel := context.WithTimeout(baseCtx, 12*time.Second)
					err := unblockContact(ctx, c, arch, choice.id)
					cancel()
					p.postUI(func() {
						if err != nil {
							notice("Không thể bỏ chặn")
							return
						}
						if groups != nil {
							groups.refresh()
						}
						notice("Đã bỏ chặn " + choice.name)
					})
				}()
			})
		})
	} else {
		b.add("Block_24_Line", "Chặn người này", func() {
			confirm("Chặn người này", "Bạn có chắc muốn chặn "+choice.name+"?", func() {
				if online == nil || online.c == nil || online.ctx == nil {
					contactRelations.setBlocked(choice.id, true)
					return
				}
				var st *inbox.Store
				if groups != nil {
					st = groups.store
				}
				c, arch, baseCtx := online.c, online.archive, online.ctx
				go func() {
					ctx, cancel := context.WithTimeout(baseCtx, 12*time.Second)
					err := blockContact(ctx, c, st, arch, choice.id)
					cancel()
					p.postUI(func() {
						if err != nil {
							notice("Không thể chặn người dùng này")
							return
						}
						if groups != nil {
							groups.refresh()
						}
						notice("Đã chặn " + choice.name)
					})
				}()
			})
		})
	}
	b.sep()
	b.addDanger("Trash_24_Line", "Xóa bạn", func() {
		confirm("Xóa bạn", "Bạn có chắc muốn xóa "+choice.name+" khỏi danh sách bạn bè?", func() {
			if online == nil || online.c == nil || online.ctx == nil {
				if groups != nil && groups.store != nil {
					groups.store.RemoveFriend(choice.id)
					groups.refresh()
				}
				return
			}
			c, baseCtx := online.c, online.ctx
			go func() {
				ctx, cancel := context.WithTimeout(baseCtx, 12*time.Second)
				err := c.Friend.Remove(ctx, choice.id)
				cancel()
				p.postUI(func() {
					if err != nil {
						notice("Không thể xóa bạn")
						return
					}
					if groups != nil && groups.store != nil {
						groups.store.RemoveFriend(choice.id)
						groups.refresh()
					}
					notice("Đã xóa " + choice.name + " khỏi danh sách bạn bè")
				})
			}()
		})
	})
	popupStyled(x, y, b.items)
}

// openGroupRowMenu opens the exact native Zalo PC "Group" zmenu for a group row.
func (p *contactCenterPanel) openGroupRowMenu(choice contactGroupChoice, x, y int) {
	var b menuBuilder
	b.addSubmenu("outline-tag", "Phân loại", func() {
		p.openRowLabelMenu(choice.rowID, choice.slot, x, y)
	})
	b.sep()
	leaveLabel := "Rời nhóm"
	if choice.isCommunity {
		leaveLabel = "Rời cộng đồng"
	}
	b.addDanger("Exit_24_Line", leaveLabel, func() {
		if online == nil {
			notice("Cần kết nối tài khoản để rời nhóm")
			return
		}
		beginGroupDeparture(choice.rowID)
	})
	popupStyled(x, y, b.items)
}

func (p *contactCenterPanel) drawEmptySearchState(x, y, w, h int, title, sub string) {
	pal := theme
	cy := y + min(110, max(64, h/3))
	cx := x + w/2
	circle(cx-26, cy-38, 52, pal.hover)
	ico("outline-search", cx, cy-12, 24, pal.sub)
	center(cx, cy+30, pcFontBody, title, pal.fg, 1)
	if sub != "" {
		center(cx, cy+54, pcFontBody, sub, pal.sub, 0)
	}
}

// drawFriendsPage renders Page 1: "Danh sách bạn bè" (P5A-06).
func (p *contactCenterPanel) drawFriendsPage(x, y, w, h int) {
	pal := theme
	items := p.filteredFriends()

	// 64px count title row on subtle canvas ("Bạn bè (N)")
	str(x+16, y+contactTitleRowH/2, pcFontBody, fmt.Sprintf("Bạn bè (%d)", len(items)), pal.fg, 1)

	cardX, cardY := x+16, y+contactTitleRowH
	cardW, cardH := max(0, w-32), max(0, h-contactTitleRowH-16)
	if cardW <= 0 || cardH <= 0 {
		return
	}
	box(cardX, cardY, cardW, cardH, 6, pal.bg)

	filterH := p.drawFilterBar(cardX, cardY, cardW, false)
	listY := cardY + filterH
	listH := max(0, cardH-filterH)
	if listH <= 0 {
		return
	}

	if len(items) == 0 {
		if strings.TrimSpace(p.activeQuery()) != "" || p.friendLabelID > 0 {
			p.drawEmptySearchState(cardX, listY, cardW, listH, "Không tìm thấy kết quả", "Vui lòng thử lại từ khóa hoặc bộ lọc khác")
		} else {
			p.drawEmptySearchState(cardX, listY, cardW, listH, "Chưa có bạn bè nào", "")
		}
		p.maxScroll = 0
		p.scrollY = 0
		return
	}

	clipPush(cardX, listY, cardW, listH)
	defer clipPop()

	cy := listY - p.scrollY
	totalH := 0
	lastLetter := ""
	stickyLetter := ""

	for i, item := range items {
		choice := item
		letter := alphaSectionKey(choice.name)
		isSectionStart := letter != lastLetter
		isSectionEnd := i+1 >= len(items) || alphaSectionKey(items[i+1].name) != letter

		if isSectionStart {
			lastLetter = letter
			if cy <= listY {
				stickyLetter = letter
			}
			if cy+contactAlphaRowH >= listY && cy <= listY+listH {
				str(cardX+16, cy+contactAlphaRowH/2, pcFont16, letter, pal.fg, 1)
			}
			cy += contactAlphaRowH
			totalH += contactAlphaRowH
		}

		if cy+contactListRowPitch >= listY && cy <= listY+listH {
			innerX, innerY := cardX+8, cy+4
			innerW, innerH := max(0, cardW-16), contactListRowH
			rowHK := fmt.Sprintf("fr:%s", choice.id)
			moreHK := fmt.Sprintf("fr-more:%s", choice.id)
			if p.hoverKey == rowHK || p.hoverKey == moreHK {
				box(innerX, innerY, innerW, innerH, 6, pal.hover)
			}

			// 48px .zavatar-l circular real avatar
			avX, avY := innerX+16, innerY+(innerH-avaL)/2
			rowID := model.ID("u" + choice.id.String())
			if choice.slot >= 0 && groups != nil && choice.slot < len(groups.rows) {
				rowID = groups.rows[choice.slot].ID
			}
			drawContactAvatar(choice.slot, rowID.String(), choice.name, choice.avatar, avX, avY, avaL)

			// Display name + optional label tag (NO fake "Bạn thân" pill!)
			textX := avX + avaL + 12
			moreX, moreY := innerX+innerW-48, innerY+(innerH-32)/2
			nameMaxW := max(40, moreX-textX-12)
			var labelName string
			var labelColor uint32
			var hasLabel bool
			if groups != nil {
				labelName, labelColor, hasLabel = groups.conversationLabelChip(rowID)
			}
			if hasLabel && labelName != "" {
				str(textX, innerY+22, pcFont16, trim(choice.name, nameMaxW, pcFont16, 1), pal.fg, 1)
				if labelColor == 0 {
					labelColor = pal.accent
				}
				ico("Tag_24_Filled", textX+7, innerY+44, 13, labelColor)
				str(textX+18, innerY+44, pcFont13, trim(labelName, max(24, nameMaxW-20), pcFont13, 0), pal.sub, 0)
			} else {
				str(textX, innerY+innerH/2, pcFont16, trim(choice.name, nameMaxW, pcFont16, 1), pal.fg, 1)
			}

			// Right "..." button (ic_them / MoreH_24_Line)
			if p.hoverKey == moreHK {
				box(moreX, moreY, 32, 32, 6, pal.tileHover)
			}
			ico("MoreH_24_Line", moreX+16, moreY+16, 20, pal.sub)

			// Subtle divider between rows within same letter section (omitted on section end)
			if !isSectionEnd {
				fill(textX, cy+contactListRowPitch-1, max(0, cardX+cardW-textX-24), 1, pal.lightLine)
			}

			// Viewport-clipped hits (row body first, "..." button on top)
			rowClickX := innerX + innerW - 220
			rowClickY := innerY + innerH
			p.addHitClipped(innerX, innerY, innerW, innerH, listY, listY+listH, rowHK, func(right bool) {
				if right {
					p.openContactRowMenu(choice, max(cardX+16, rowClickX), min(H-120, rowClickY))
					return
				}
				p.openFriendChat(choice)
			})
			p.addHitClipped(moreX, moreY, 32, 32, listY, listY+listH, moreHK, func(_ bool) {
				p.openContactRowMenu(choice, max(cardX+16, moreX-180), moreY+34)
			})
		}

		cy += contactListRowPitch
		totalH += contactListRowPitch
		if isSectionEnd && i+1 < len(items) {
			cy += contactAlphaSpacerH
			totalH += contactAlphaSpacerH
		}
	}

	// Sticky A–Z header while scrolled past the top of a section (P5A-14)
	if p.scrollY > 0 && stickyLetter != "" {
		fill(cardX, listY, cardW-8, contactAlphaRowH, pal.bg)
		str(cardX+16, listY+contactAlphaRowH/2, pcFont16, stickyLetter, pal.fg, 1)
	}

	p.maxScroll = max(0, totalH-listH)
	if p.scrollY > p.maxScroll {
		p.scrollY = p.maxScroll
	}
	drawScrollbar(cardX+cardW-6, listY+4, max(0, listH-8), totalH, listH, p.scrollY)
}

// drawGroupsPage renders Page 2: "Danh sách nhóm và cộng đồng" (P5A-07).
func (p *contactCenterPanel) drawGroupsPage(x, y, w, h int) {
	pal := theme
	items := p.filteredGroupChoices()

	// 64px count title row on subtle canvas ("Nhóm và cộng đồng (N)")
	str(x+16, y+contactTitleRowH/2, pcFontBody, fmt.Sprintf("Nhóm và cộng đồng (%d)", len(items)), pal.fg, 1)

	cardX, cardY := x+16, y+contactTitleRowH
	cardW, cardH := max(0, w-32), max(0, h-contactTitleRowH-16)
	if cardW <= 0 || cardH <= 0 {
		return
	}
	box(cardX, cardY, cardW, cardH, 6, pal.bg)

	filterH := p.drawFilterBar(cardX, cardY, cardW, true)
	listY := cardY + filterH
	listH := max(0, cardH-filterH)
	if listH <= 0 {
		return
	}

	if len(items) == 0 {
		if strings.TrimSpace(p.activeQuery()) != "" || p.groupFilter != contactGroupFilterAll {
			p.drawEmptySearchState(cardX, listY, cardW, listH, "Không tìm thấy kết quả", "Vui lòng thử lại từ khóa hoặc bộ lọc khác")
		} else {
			p.drawEmptySearchState(cardX, listY, cardW, listH, "Chưa có nhóm và cộng đồng nào", "")
		}
		p.maxScroll = 0
		p.scrollY = 0
		return
	}

	clipPush(cardX, listY, cardW, listH)
	defer clipPop()

	cy := listY - p.scrollY
	totalH := 0

	for i, item := range items {
		choice := item
		if cy+contactListRowPitch >= listY && cy <= listY+listH {
			innerX, innerY := cardX+8, cy+4
			innerW, innerH := max(0, cardW-16), contactListRowH
			rowHK := fmt.Sprintf("grp:%s", choice.rowID)
			memHK := fmt.Sprintf("grp-mem:%s", choice.rowID)
			moreHK := fmt.Sprintf("grp-more:%s", choice.rowID)
			if p.hoverKey == rowHK || p.hoverKey == memHK || p.hoverKey == moreHK {
				box(innerX, innerY, innerW, innerH, 6, pal.hover)
			}

			// 48px .zavatar-l group avatar
			avX, avY := innerX+16, innerY+(innerH-avaL)/2
			drawContactAvatar(choice.slot, choice.rowID.String(), choice.name, choice.avatar, avX, avY, avaL)

			textX := avX + avaL + 12
			moreX, moreY := innerX+innerW-48, innerY+(innerH-32)/2
			nameMaxW := max(40, moreX-textX-12)

			// Line 1: optional Community badge + Group Display Name
			nameX := textX
			if choice.isCommunity {
				ico("Community_16_Filled", nameX+9, innerY+22, 18, pal.label)
				nameX += 22
				nameMaxW = max(24, nameMaxW-22)
			}
			str(nameX, innerY+22, pcFont16, trim(choice.name, nameMaxW, pcFont16, 1), pal.fg, 1)

			// Line 2: clickable "N thành viên" + optional colored Tag_24_Filled label
			subX := textX
			subY := innerY + 44
			memText := choice.role
			if memText == "" && choice.members > 0 {
				memText = fmt.Sprintf("%d thành viên", choice.members)
			}
			var memRect shellRect
			if memText != "" {
				memColor := pal.sub
				if p.hoverKey == memHK {
					memColor = pal.accent
				}
				mw := width(memText, pcFont13, 0)
				str(subX, subY, pcFont13, memText, memColor, 0)
				if p.hoverKey == memHK {
					fill(subX, subY+8, mw, 1, pal.accent)
				}
				memRect = shellRect{subX, subY - 10, mw + 4, 20}
				subX += mw + 12
			}
			if groups != nil {
				if lblName, lblCol, ok := groups.conversationLabelChip(choice.rowID); ok && lblName != "" {
					if lblCol == 0 {
						lblCol = pal.accent
					}
					remW := moreX - subX - 12
					if remW > 32 {
						ico("Tag_24_Filled", subX+7, subY, 13, lblCol)
						str(subX+18, subY, pcFont13, trim(lblName, max(16, remW-18), pcFont13, 0), pal.sub, 0)
					}
				}
			}

			// Right "..." button
			if p.hoverKey == moreHK {
				box(moreX, moreY, 32, 32, 6, pal.tileHover)
			}
			ico("MoreH_24_Line", moreX+16, moreY+16, 20, pal.sub)

			if i+1 < len(items) {
				fill(textX, cy+contactListRowPitch-1, max(0, cardX+cardW-textX-24), 1, pal.lightLine)
			}

			rowClickX := innerX + innerW - 220
			rowClickY := innerY + innerH
			p.addHitClipped(innerX, innerY, innerW, innerH, listY, listY+listH, rowHK, func(right bool) {
				if right {
					p.openGroupRowMenu(choice, max(cardX+16, rowClickX), min(H-120, rowClickY))
					return
				}
				p.close()
				dismissSheet()
				if choice.slot >= 0 {
					focusConversation(choice.slot)
					if isCompactLayout(W) {
						compactShowChat = true
					}
				}
			})
			if memRect.W > 0 {
				p.addHitClipped(memRect.X, memRect.Y, memRect.W, memRect.H, listY, listY+listH, memHK, func(_ bool) {
					p.close()
					dismissSheet()
					if choice.slot >= 0 {
						focusConversation(choice.slot)
						if isCompactLayout(W) {
							compactShowChat = true
						}
						openRightPanelScreen(rpMembers)
					}
				})
			}
			p.addHitClipped(moreX, moreY, 32, 32, listY, listY+listH, moreHK, func(_ bool) {
				p.openGroupRowMenu(choice, max(cardX+16, moreX-180), moreY+34)
			})
		}

		cy += contactListRowPitch
		totalH += contactListRowPitch
	}

	p.maxScroll = max(0, totalH-listH)
	if p.scrollY > p.maxScroll {
		p.scrollY = p.maxScroll
	}
	drawScrollbar(cardX+cardW-6, listY+4, max(0, listH-8), totalH, listH, p.scrollY)
}

func (p *contactCenterPanel) openEntryProfile(entry friendRequestEntry) {
	if groups != nil {
		target := model.ID("u" + entry.UID.String())
		for i, r := range groups.rows {
			if r.ID == target {
				openPeerProfile(i)
				return
			}
		}
	}
	openProfileByUser(&model.UserProfile{
		UID:         entry.UID,
		DisplayName: entry.DisplayName,
		Avatar:      entry.Avatar,
	}, "")
}

func (p *contactCenterPanel) removeIncomingUID(uid model.ID) {
	p.incoming = slices.DeleteFunc(p.incoming, func(e friendRequestEntry) bool { return e.UID == uid })
}

func (p *contactCenterPanel) removeSentUID(uid model.ID) {
	p.sent = slices.DeleteFunc(p.sent, func(e friendRequestEntry) bool { return e.UID == uid })
}

func (p *contactCenterPanel) removeSuggestionUID(uid model.ID) {
	p.suggestions = slices.DeleteFunc(p.suggestions, func(e friendRequestEntry) bool { return e.UID == uid })
}

func (p *contactCenterPanel) removeGroupInviteID(gid model.ID) {
	p.groupInvites = slices.DeleteFunc(p.groupInvites, func(e groupInviteEntry) bool { return e.GroupID == gid })
}

func (p *contactCenterPanel) inlineAcceptFriend(entry friendRequestEntry) {
	p.answerCard(entry, true)
}

func (p *contactCenterPanel) inlineRejectFriend(entry friendRequestEntry) {
	n := online
	confirm("Từ chối lời mời", "Bạn có chắc muốn từ chối lời mời kết bạn từ "+entry.DisplayName+"?", func() {
		if n == online {
			p.answerCard(entry, false)
		}
	})
}

// Only a verified, visible direct conversation can replace the invitation
// action with Chat. A stranger may also have an existing conversation.
func friendCenterChatSlot(uid model.ID) int {
	slot := slotByThreadID("u" + uid)
	if slot < 0 || slot >= len(people) {
		return -1
	}
	row := groups.rows[slot]
	if !row.Direct || !row.Friend || row.Left || row.Removed || hiddenChat(row.ID) || contactRelations.isBlocked(uid) {
		return -1
	}
	return slot
}

func (p *contactCenterPanel) openFriendCenterChat(uid model.ID) bool {
	slot := friendCenterChatSlot(uid)
	if slot < 0 {
		return false
	}
	p.close()
	focusConversation(slot)
	if isCompactLayout(W) {
		compactShowChat = true
	}
	return true
}

func (p *contactCenterPanel) answerCard(entry friendRequestEntry, accept bool) {
	n := online
	active := p.section == contactSectionFriendReqs && currentNavTab() == TabContacts
	apply := func() {
		p.removeIncomingUID(entry.UID)
		p.removeSuggestionUID(entry.UID)
		if n != nil {
			delete(n.friendRequests, entry.UID)
		}
		if !accept {
			notice("Đã từ chối lời mời kết bạn")
			return
		}
		if groups != nil && groups.store != nil {
			recordAcceptedFriend(groups.store, entry.UID, entry.DisplayName, entry.Avatar)
			groups.refresh()
		}
		// The renderer selects the new conversation on success. Never navigate
		// away from a different page while a delayed request is completing.
		if active && p.section == contactSectionFriendReqs && currentNavTab() == TabContacts &&
			sheet == nil && social == nil && modalTitle == "" && p.openFriendCenterChat(entry.UID) {
			return
		}
		notice("Đã trở thành bạn bè với " + entry.DisplayName)
	}
	if n == nil || n.c == nil || n.ctx == nil {
		apply()
		return
	}
	c, baseCtx := n.c, n.ctx
	if n.closed.Load() || baseCtx.Err() != nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(baseCtx, 12*time.Second)
		err := answerFriendRequest(ctx, c, entry.UID, accept)
		cancel()
		p.postUI(func() {
			if n != online || n.c != c || baseCtx.Err() != nil || n.closed.Load() {
				return
			}
			if err != nil {
				if accept {
					notice("Không thể đồng ý lời mời kết bạn")
				} else {
					notice("Không thể từ chối lời mời kết bạn")
				}
				return
			}
			apply()
		})
	}()
}

func (p *contactCenterPanel) inlineUndoSentFriend(entry friendRequestEntry) {
	confirm("Thu hồi lời mời", "Bạn thực sự muốn thu hồi lời mời kết bạn đã gửi đến "+entry.DisplayName+"?", func() {
		if online == nil || online.c == nil || online.ctx == nil {
			p.removeSentUID(entry.UID)
			notice("Đã thu hồi lời mời kết bạn")
			return
		}
		c, baseCtx := online.c, online.ctx
		go func() {
			ctx, cancel := context.WithTimeout(baseCtx, 12*time.Second)
			err := undoSentFriendRequest(ctx, c, entry.UID)
			cancel()
			p.postUI(func() {
				if err != nil {
					notice("Không thể thu hồi lời mời")
					return
				}
				p.removeSentUID(entry.UID)
				notice("Đã thu hồi lời mời kết bạn")
			})
		}()
	})
}

func (p *contactCenterPanel) inlineDismissSuggestion(entry friendRequestEntry) {
	if online == nil || online.c == nil || online.ctx == nil {
		p.removeSuggestionUID(entry.UID)
		return
	}
	c, baseCtx := online.c, online.ctx
	go func() {
		ctx, cancel := context.WithTimeout(baseCtx, 12*time.Second)
		err := dismissFriendSuggestion(ctx, c, entry.UID)
		cancel()
		p.postUI(func() {
			if err != nil {
				notice("Không thể bỏ qua gợi ý")
				return
			}
			p.removeSuggestionUID(entry.UID)
		})
	}()
}

// drawFriendRequestsPage renders Page 3: "Lời mời kết bạn" (P5A-08).
func (p *contactCenterPanel) drawFriendRequestsPage(x, y, w, h int) {
	pal := theme
	// Responsive columns: <=550 -> 1, 551..700 -> 2, >700 -> 3.
	cols := 3
	if w <= 550 {
		cols = 1
	} else if w <= 700 {
		cols = 2
	}
	innerX := x + 16
	innerW := max(180, w-32)
	cardW := max(180, (innerW-(cols-1)*contactCardGap)/cols)

	clipPush(x, y, w, h)
	defer clipPop()

	cy := y - p.scrollY
	totalH := 0

	// Empty Incoming Banner (shown when len(incoming) == 0, even if sent/suggestions exist below).
	if len(p.incoming) == 0 {
		const emptyH = 220
		if cy+emptyH >= y && cy <= y+h {
			cx := x + w/2
			artW, artH := 123, 100
			artX, artY := cx-artW/2, cy+38
			box(artX, artY, artW, artH, 12, pal.bg)
			strokeBox(artX, artY, artW, artH, 12, pal.borderSubtle)
			circle(cx-24, artY+22, 48, pal.infoBg)
			ico("FriendReq_24_Line", cx, artY+46, 28, pal.accent)
			center(cx, artY+artH+24, pcFontBody, "Bạn không có lời mời nào", pal.sub, 1)
		}
		cy += emptyH
		totalH += emptyH
	}

	batch := p.related
	relatedH := 0
	if batch.ready() {
		relatedH = 20
	}
	drawCardBase := func(cx, cy, cardW, cardH int, entry friendRequestEntry, subtitle string, onChat func()) {
		cardHK := fmt.Sprintf("req-card:%s", entry.UID)
		chatHK := fmt.Sprintf("req-chat:%s", entry.UID)
		box(cx, cy, cardW, cardH, 6, pal.bg)
		if p.hoverKey == cardHK {
			strokeBox(cx, cy, cardW, cardH, 6, pal.borderSubtle)
		}
		// 48px circular real avatar
		drawContactAvatar(-1, "u"+entry.UID.String(), entry.DisplayName, entry.Avatar, cx+16, cy+16, avaL)
		// Name + subtitle
		textX := cx + 16 + avaL + 12
		textMaxW := max(40, cardW-(textX-cx)-44)
		str(textX, cy+29, pcFont16, trim(entry.DisplayName, textMaxW, pcFont16, 1), pal.fg, 1)
		if subtitle != "" {
			str(textX, cy+51, pcFont13, trim(subtitle, textMaxW, pcFont13, 0), pal.sub, 0)
		}
		// Click card body -> Peer Profile modal (registered before buttons/chat icon)
		p.addHitClipped(cx, cy, cardW, cardH, y, y+h, cardHK, func(_ bool) {
			p.openEntryProfile(entry)
		})
		// Only MULTI_ITEM shows this link. The entire recommendation set,
		// including requests, is used to refresh existing profile caches.
		// Register the link last so it wins over the card in reverse hit tests.
		if relatedH > 0 && entry.IsSuggestion {
			label, clickable := batch.label(entry.UID)
			label = trim(label, max(40, cardW-(textX-cx)-12), pcFont13, 0)
			key := "sug-mut:" + entry.UID.String()
			col := pal.sub
			if clickable {
				sw := width(label, pcFont13, 0)
				if p.hoverKey == key {
					col = pal.accent
					fill(textX, cy+79, sw, 1, col)
				}
				p.addHitClipped(textX, cy+61, sw+4, relatedH, y, y+h, key, func(_ bool) {
					p.openFriendCenterGroups(batch, entry)
				})
			}
			str(textX, cy+71, pcFont13, label, col, 0)
		}
		// Top-right circular go-to-chat icon (icon-outline-go-to-chat)
		if onChat != nil {
			chatX, chatY := cx+cardW-42, cy+12
			if p.hoverKey == chatHK {
				circle(chatX, chatY, 32, pal.hover)
			}
			ico("icon-outline-go-to-chat", chatX+16, chatY+16, 20, pal.sub)
			p.addHitClipped(chatX, chatY, 32, 32, y, y+h, chatHK, func(_ bool) { onChat() })
		}
	}

	// Section 1: Lời mời đã nhận (N)
	if len(p.incoming) > 0 {
		if cy+contactTitleRowH >= y && cy <= y+h {
			str(innerX, cy+contactTitleRowH/2, pcFontBody, fmt.Sprintf("Lời mời đã nhận (%d)", len(p.incoming)), pal.fg, 1)
		}
		cy += contactTitleRowH
		totalH += contactTitleRowH

		rows := (len(p.incoming) + cols - 1) / cols
		for i, item := range p.incoming {
			entry := item
			col := i % cols
			row := i / cols
			cx := innerX + col*(cardW+contactCardGap)
			ry := cy + row*(contactReceivedCardH+contactCardGap)
			if ry+contactReceivedCardH >= y && ry <= y+h {
				sub := ""
				if entry.TimeMS > 0 {
					sub = time.UnixMilli(entry.TimeMS).Format("02/01")
				}
				if src := friendSourceLabel(entry.SourceCode, entry.SourceName); src != "" {
					if sub != "" {
						sub += " - " + src
					} else {
						sub = src
					}
				}
				drawCardBase(cx, ry, cardW, contactReceivedCardH, entry, sub, func() {
					p.close()
					dismissSheet()
					openDirectChat(entry.UID, entry.DisplayName, entry.Avatar, false)
				})
				// 48px greeting message box
				msgX, msgY, msgW, msgH := cx+16, ry+76, cardW-32, 48
				box(msgX, msgY, msgW, msgH, 4, pal.subtleBg)
				strokeBox(msgX, msgY, msgW, msgH, 4, pal.borderSubtle)
				if entry.Expired {
					str(msgX+10, msgY+msgH/2, pcFont14, trim("Lời chào đã hết hạn", msgW-20, pcFont14, 3), pal.soft, 3)
				} else if !hiddenChat("u" + entry.UID) {
					msg := strings.TrimSpace(entry.Message)
					if msg == "" {
						msg = fmt.Sprintf("Xin chào, mình là %s. Kết bạn với mình nhé!", entry.DisplayName)
					}
					lines := wrapText(msg, max(40, msgW-20), 2)
					if len(lines) == 1 {
						str(msgX+10, msgY+msgH/2, pcFont14, trim(lines[0], msgW-20, pcFont14, 0), pal.fg, 0)
					} else if len(lines) >= 2 {
						str(msgX+10, msgY+15, pcFont13, trim(lines[0], msgW-20, pcFont13, 0), pal.fg, 0)
						str(msgX+10, msgY+33, pcFont13, trim(lines[1], msgW-20, pcFont13, 0), pal.fg, 0)
					}
				}
				// CTA row: [Từ chối] + [Đồng ý]
				btnW := max(60, (cardW-40)/2)
				btnY := ry + contactReceivedCardH - 48
				rejHK := fmt.Sprintf("in-rej:%s", entry.UID)
				accHK := fmt.Sprintf("in-acc:%s", entry.UID)
				rejBg := pal.tile
				if p.hoverKey == rejHK {
					rejBg = pal.tileHover
				}
				accBg := pal.btnTonal
				if p.hoverKey == accHK {
					accBg = pal.btnTonalHover
				}
				box(cx+16, btnY, btnW, 32, 4, rejBg)
				center(cx+16+btnW/2, btnY+16, pcFont14, "Từ chối", pal.fg, 1)
				box(cx+24+btnW, btnY, btnW, 32, 4, accBg)
				center(cx+24+btnW+btnW/2, btnY+16, pcFont14, "Đồng ý", pal.btnTonalFG, 1)
				p.addHitClipped(cx+16, btnY, btnW, 32, y, y+h, rejHK, func(_ bool) {
					p.inlineRejectFriend(entry)
				})
				p.addHitClipped(cx+24+btnW, btnY, btnW, 32, y, y+h, accHK, func(_ bool) {
					p.inlineAcceptFriend(entry)
				})
			}
		}
		secH := rows*(contactReceivedCardH+contactCardGap) + 8
		cy += secH
		totalH += secH
	}

	// Section 2: Lời mời đã gửi (N) — default 1-row collapse + [Xem thêm]
	if len(p.sent) > 0 {
		if cy+contactTitleRowH >= y && cy <= y+h {
			str(innerX, cy+contactTitleRowH/2, pcFontBody, fmt.Sprintf("Lời mời đã gửi (%d)", len(p.sent)), pal.fg, 1)
		}
		cy += contactTitleRowH
		totalH += contactTitleRowH

		shown := len(p.sent)
		if !p.sentExpanded && shown > cols {
			shown = cols
		}
		rows := (shown + cols - 1) / cols
		for i := 0; i < shown; i++ {
			entry := p.sent[i]
			col := i % cols
			row := i / cols
			cx := innerX + col*(cardW+contactCardGap)
			ry := cy + row*(contactSentCardH+contactCardGap)
			if ry+contactSentCardH >= y && ry <= y+h {
				sub := "Bạn đã gửi lời mời"
				if entry.TimeMS > 0 {
					sub = time.UnixMilli(entry.TimeMS).Format("02/01")
				}
				drawCardBase(cx, ry, cardW, contactSentCardH, entry, sub, func() {
					p.close()
					dismissSheet()
					openDirectChat(entry.UID, entry.DisplayName, entry.Avatar, false)
				})
				btnY := ry + contactSentCardH - 40
				undoHK := fmt.Sprintf("sent-undo:%s", entry.UID)
				undoBg := pal.tile
				if p.hoverKey == undoHK {
					undoBg = pal.tileHover
				}
				box(cx+16, btnY, cardW-32, 32, 4, undoBg)
				center(cx+cardW/2, btnY+16, pcFont14, "Thu hồi lời mời", pal.fg, 1)
				p.addHitClipped(cx+16, btnY, cardW-32, 32, y, y+h, undoHK, func(_ bool) {
					p.inlineUndoSentFriend(entry)
				})
			}
		}
		secH := rows*(contactSentCardH+contactCardGap) + 4
		cy += secH
		totalH += secH

		if !p.sentExpanded && len(p.sent) > cols {
			const moreRowH = 56
			if cy+moreRowH >= y && cy <= y+h {
				bw, bh := 132, 34
				bx, by := x+(w-bw)/2, cy+(moreRowH-bh)/2
				bg := pal.tile
				if p.hoverKey == "sent:more" {
					bg = pal.tileHover
				}
				box(bx, by, bw, bh, 4, bg)
				center(bx+bw/2, by+bh/2, pcFont14, "Xem thêm", pal.fg, 1)
				p.addHitClipped(bx, by, bw, bh, y, y+h, "sent:more", func(_ bool) {
					p.sentExpanded = true
				})
			}
			cy += moreRowH
			totalH += moreRowH
		}
	}

	// Section 3: Gợi ý kết bạn (N) — collapsible header w/ rotating chevron
	if suggestions := p.visibleSuggestions(); len(suggestions) > 0 {
		if cy+contactTitleRowH >= y && cy <= y+h {
			title := fmt.Sprintf("Gợi ý kết bạn (%d)", len(suggestions))
			tw := width(title, pcFontBody, 1)
			str(innerX, cy+contactTitleRowH/2, pcFontBody, title, pal.fg, 1)
			chev := "Chevron_Down_24_Line"
			if !p.suggestCollapsed {
				chev = "Chevron_Up_24_Line"
			}
			ico(chev, innerX+tw+16, cy+contactTitleRowH/2, 16, pal.sub)
			p.addHitClipped(innerX, cy+12, tw+36, contactTitleRowH-24, y, y+h, "suggest:toggle", func(_ bool) {
				p.suggestCollapsed = !p.suggestCollapsed
			})
		}
		cy += contactTitleRowH
		totalH += contactTitleRowH

		if !p.suggestCollapsed {
			for row := range slices.Chunk(suggestions, cols) {
				cardH := contactSuggestCardH + relatedH
				if slices.ContainsFunc(row, func(e friendRequestEntry) bool { return e.HasGreeting }) {
					cardH += 26
				}
				ry := cy
				cy += cardH + contactCardGap
				totalH += cardH + contactCardGap
				if ry+cardH < y || ry > y+h {
					continue
				}
				for col, entry := range row {
					cx := innerX + col*(cardW+contactCardGap)
					sub := friendSourceLabel(entry.SourceCode, entry.SourceName)
					drawCardBase(cx, ry, cardW, cardH, entry, sub, nil)
					btnW := max(60, (cardW-40)/2)
					btnY := ry + cardH - 40
					if entry.HasGreeting {
						// PC keeps these entries in the suggestion grid but renders
						// the invitation actions and the sender's own message.
						center(cx+cardW/2, btnY-15, pcFont14, trim("“"+entry.Message+"”", cardW-32, pcFont14, 0), pal.sub, 0)
						reject := "sug-rej:" + entry.UID.String()
						rejectX, rejectY := cx+cardW-38, ry+8
						if p.hoverKey == reject {
							circle(rejectX, rejectY, 30, pal.hover)
						}
						ico("Close_24_Line", rejectX+15, rejectY+15, 16, pal.sub)
						p.addHitClipped(rejectX, rejectY, 30, 30, y, y+h, reject, func(_ bool) { p.inlineRejectFriend(entry) })
					}
					if entry.HasGreeting || friendCenterChatSlot(entry.UID) >= 0 {
						btnX := cx + (cardW-btnW)/2
						key, label := "sug-chat:"+entry.UID.String(), "Nhắn tin"
						if entry.HasGreeting {
							key, label = "sug-acc:"+entry.UID.String(), "Đồng ý"
						}
						bg := pal.btnTonal
						if p.hoverKey == key {
							bg = pal.btnTonalHover
						}
						box(btnX, btnY, btnW, 32, 4, bg)
						center(btnX+btnW/2, btnY+16, pcFont14, label, pal.btnTonalFG, 1)
						p.addHitClipped(btnX, btnY, btnW, 32, y, y+h, key, func(_ bool) {
							if entry.HasGreeting {
								p.inlineAcceptFriend(entry)
							} else {
								p.openFriendCenterChat(entry.UID)
							}
						})
						continue
					}
					disHK := fmt.Sprintf("sug-dis:%s", entry.UID)
					addHK := fmt.Sprintf("sug-add:%s", entry.UID)
					disBg := pal.tile
					if p.hoverKey == disHK {
						disBg = pal.tileHover
					}
					addBg := pal.btnTonal
					if p.hoverKey == addHK {
						addBg = pal.btnTonalHover
					}
					box(cx+16, btnY, btnW, 32, 4, disBg)
					center(cx+16+btnW/2, btnY+16, pcFont14, "Bỏ qua", pal.fg, 1)
					box(cx+24+btnW, btnY, btnW, 32, 4, addBg)
					center(cx+24+btnW+btnW/2, btnY+16, pcFont14, "Kết bạn", pal.btnTonalFG, 1)
					p.addHitClipped(cx+16, btnY, btnW, 32, y, y+h, disHK, func(_ bool) {
						p.inlineDismissSuggestion(entry)
					})
					p.addHitClipped(cx+24+btnW, btnY, btnW, 32, y, y+h, addHK, func(_ bool) {
						requestFriend(entry.UID, entry.DisplayName, nil)
					})
				}
			}
			totalH += 16
		}
	}

	p.maxScroll = max(0, totalH-h)
	if p.scrollY > p.maxScroll {
		p.scrollY = p.maxScroll
	}
	drawScrollbar(x+w-6, y+4, max(0, h-8), totalH, h, p.scrollY)
}

func (p *contactCenterPanel) joinInvitationError(id model.ID, err error) string {
	var api *zalo.APIError
	if errors.As(err, &api) {
		switch api.ErrorCode {
		case 240:
			for i := range p.groupInvites {
				if p.groupInvites[i].GroupID == id {
					p.groupInvites[i].PendingReview = true
				}
			}
			return "Đang chờ trưởng/phó nhóm duyệt"
		case 178, 212, 228:
			p.removeGroupInviteID(id)
			if api.ErrorCode == 178 {
				return "Bạn đã là thành viên của nhóm"
			}
			if api.ErrorCode == 228 {
				return "Lời mời đã hết hạn"
			}
			return "Lời mời không còn tồn tại"
		}
	}
	return "Không thể tham gia nhóm"
}

func (p *contactCenterPanel) inlineJoinGroupInvite(inv groupInviteEntry) {
	if inv.PendingReview {
		return
	}
	if inv.ExpiredTS > 0 && inv.ExpiredTS <= time.Now().UnixMilli() {
		p.removeGroupInviteID(inv.GroupID)
		return
	}
	if online == nil || online.c == nil || online.ctx == nil {
		p.removeGroupInviteID(inv.GroupID)
		showConversation(inv.GroupID, inv.Name, inv.MemberCount, inv.Avatar)
		p.close()
		return
	}
	c, baseCtx := online.c, online.ctx
	go func() {
		ctx, cancel := context.WithTimeout(baseCtx, 12*time.Second)
		_, err := c.Group.JoinInviteBox(ctx, inv.GroupID)
		cancel()
		p.postUI(func() {
			if online == nil || online.c != c || baseCtx.Err() != nil {
				return
			}
			if err != nil {
				notice(p.joinInvitationError(inv.GroupID, err))
				return
			}
			p.removeGroupInviteID(inv.GroupID)
			p.close()
			showConversation(inv.GroupID, inv.Name, inv.MemberCount, inv.Avatar)
			notice("Đã tham gia " + inv.Name)
		})
	}()
}

func (p *contactCenterPanel) inlineDeclineGroupInvite(inv groupInviteEntry) {
	if online != nil && inv.PendingReview {
		return
	}
	if inv.ExpiredTS > 0 && inv.ExpiredTS <= time.Now().UnixMilli() {
		p.removeGroupInviteID(inv.GroupID)
		return
	}
	owner := online
	confirm("Từ chối lời mời vào nhóm", "Bạn có chắc muốn từ chối lời mời vào "+inv.Name+"?", func() {
		if owner != online {
			return
		}
		if online == nil || online.c == nil || online.ctx == nil {
			p.removeGroupInviteID(inv.GroupID)
			notice("Đã từ chối lời mời vào nhóm")
			return
		}
		c, baseCtx := online.c, online.ctx
		go func() {
			ctx, cancel := context.WithTimeout(baseCtx, 12*time.Second)
			_, err := c.Group.DeleteInviteBox(ctx, []model.ID{inv.GroupID})
			cancel()
			p.postUI(func() {
				if owner != online || baseCtx.Err() != nil {
					return
				}
				if err != nil {
					notice("Không thể từ chối lời mời vào nhóm")
					return
				}
				p.removeGroupInviteID(inv.GroupID)
				notice("Đã từ chối lời mời vào nhóm")
			})
		}()
	})
}

func showGroupInviteInfoDialog() {
	confirm("Lời mời vào nhóm và cộng đồng",
		"Bạn sẽ nhận được lời mời tại đây khi người không phải bạn bè mời bạn tham gia nhóm hoặc cộng đồng trên Zalo.",
		nil)
}

// drawGroupInvitationsPage renders Page 4: "Lời mời vào nhóm và cộng đồng" (P5A-04).
func (p *contactCenterPanel) drawGroupInvitationsPage(x, y, w, h int) {
	now := time.Now()
	p.groupInvites = slices.DeleteFunc(p.groupInvites, func(e groupInviteEntry) bool { return e.ExpiredTS > 0 && e.ExpiredTS <= now.UnixMilli() })
	pal := theme
	if len(p.groupInvites) == 0 {
		p.maxScroll = 0
		p.scrollY = 0
		cx := x + w/2
		cy := y + min(200, max(120, h/2-20))
		// 128x128 illustration card
		box(cx-64, cy-96, 128, 128, 16, pal.bg)
		strokeBox(cx-64, cy-96, 128, 128, 16, pal.borderSubtle)
		circle(cx-32, cy-64, 64, pal.infoBg)
		ico("CommunityRequest_24_Line", cx, cy-32, 36, pal.accent)
		center(cx, cy+56, pcFont15, "Không còn lời mời vào nhóm", pal.fg, 1)
		prefix := "Khi nào tôi nhận được lời mời? "
		link := "Tìm hiểu thêm"
		pw := width(prefix, pcFont13, 0)
		lw := width(link, pcFont13, 1)
		startX := cx - (pw+lw)/2
		str(startX, cy+80, pcFont13, prefix, pal.sub, 0)
		str(startX+pw, cy+80, pcFont13, link, pal.accent, 1)
		if p.hoverKey == "ginv:learn" {
			fill(startX+pw, cy+88, lw, 1, pal.accent)
		}
		p.addHitHover(startX+pw, cy+70, lw+4, 20, "ginv:learn", func(_ bool) {
			showGroupInviteInfoDialog()
		})
		return
	}

	// Responsive columns: <=540 -> 1, 541..768 -> 2, >=769 -> 3, 16px gap.
	cols := 3
	if w <= 540 {
		cols = 1
	} else if w <= 768 {
		cols = 2
	}
	innerX := x + 16
	innerW := max(180, w-32)
	cardW := max(180, (innerW-(cols-1)*contactGroupInvGap)/cols)

	clipPush(x, y, w, h)
	defer clipPop()

	cy := y - p.scrollY
	totalH := 0

	// 88px header block
	const hdrBlockH = 88
	if cy+hdrBlockH >= y && cy <= y+h {
		str(innerX, cy+30, pcFontBody, fmt.Sprintf("Lời mời đã nhận (%d)", len(p.groupInvites)), pal.fg, 1)
		prefix := "Khi nào tôi nhận được lời mời? "
		link := "Tìm hiểu thêm"
		pw := width(prefix, pcFont13, 0)
		lw := width(link, pcFont13, 1)
		str(innerX, cy+56, pcFont13, prefix, pal.sub, 0)
		str(innerX+pw, cy+56, pcFont13, link, pal.accent, 1)
		if p.hoverKey == "ginv:learn" {
			fill(innerX+pw, cy+64, lw, 1, pal.accent)
		}
		p.addHitClipped(innerX+pw, cy+46, lw+4, 20, y, y+h, "ginv:learn", func(_ bool) {
			showGroupInviteInfoDialog()
		})
	}
	cy += hdrBlockH
	totalH += hdrBlockH

	rows := (len(p.groupInvites) + cols - 1) / cols
	for i, item := range p.groupInvites {
		inv := item
		col := i % cols
		row := i / cols
		cx := innerX + col*(cardW+contactGroupInvGap)
		ry := cy + row*(contactGroupInvCardH+contactGroupInvGap)
		if ry+contactGroupInvCardH >= y && ry <= y+h {
			box(cx, ry, cardW, contactGroupInvCardH, 6, pal.bg)
			drawContactAvatar(-1, "g"+inv.GroupID.String(), inv.Name, inv.Avatar, cx+16, ry+16, avaL)
			textX := cx + 16 + avaL + 12
			textMaxW := max(40, cardW-(textX-cx)-16)
			nameX := textX
			if inv.IsCommunity {
				ico("Community_16_Filled", nameX+8, ry+28, 16, pal.label)
				nameX += 20
				textMaxW = max(24, textMaxW-20)
			}
			str(nameX, ry+28, pcFont16, trim(inv.Name, textMaxW, pcFont16, 1), pal.fg, 1)

			inviter := inv.InviterName
			if inviter == "" {
				inviter = "thành viên nhóm"
			}
			str(textX, ry+50, pcFont13, trim("Lời mời từ "+inviter, max(40, cardW-(textX-cx)-16), pcFont13, 0), pal.sub, 0)

			if inv.PendingReview {
				str(textX, ry+70, pcFont12, trim("Đang chờ trưởng/phó nhóm duyệt", max(40, cardW-(textX-cx)-16), pcFont12, 0), pal.warning, 0)
			} else if exp := formatGroupInviteExpiry(inv.ExpiredTS, now); exp != "" {
				str(textX, ry+70, pcFont12, trim(exp, max(40, cardW-(textX-cx)-16), pcFont12, 0), pal.soft, 0)
			}

			btnY := ry + contactGroupInvCardH - 48
			if inv.PendingReview {
				box(cx+16, btnY, cardW-32, 32, 4, pal.bgDisabled)
				center(cx+cardW/2, btnY+16, pcFont14, "Đã yêu cầu tham gia", pal.fgDisabled, 1)
			} else {
				btnW := max(60, (cardW-40)/2)
				decHK := fmt.Sprintf("ginv-dec:%s", inv.GroupID)
				joinHK := fmt.Sprintf("ginv-join:%s", inv.GroupID)
				decBg := pal.tile
				if p.hoverKey == decHK {
					decBg = pal.tileHover
				}
				joinBg := pal.btnTonal
				if p.hoverKey == joinHK {
					joinBg = pal.btnTonalHover
				}
				box(cx+16, btnY, btnW, 32, 4, decBg)
				center(cx+16+btnW/2, btnY+16, pcFont14, "Từ chối", pal.fg, 1)
				box(cx+24+btnW, btnY, btnW, 32, 4, joinBg)
				center(cx+24+btnW+btnW/2, btnY+16, pcFont14, "Tham gia", pal.btnTonalFG, 1)
				p.addHitClipped(cx+16, btnY, btnW, 32, y, y+h, decHK, func(_ bool) {
					p.inlineDeclineGroupInvite(inv)
				})
				p.addHitClipped(cx+24+btnW, btnY, btnW, 32, y, y+h, joinHK, func(_ bool) {
					p.inlineJoinGroupInvite(inv)
				})
			}
		}
	}
	gridH := rows*(contactGroupInvCardH+contactGroupInvGap) + 8
	cy += gridH
	totalH += gridH

	if p.groupInvsHasMore {
		const moreRowH = 56
		if cy+moreRowH >= y && cy <= y+h {
			bw, bh := 132, 34
			bx, by := x+(w-bw)/2, cy+(moreRowH-bh)/2
			bg := pal.tile
			if p.hoverKey == "ginv:more" {
				bg = pal.tileHover
			}
			box(bx, by, bw, bh, 4, bg)
			center(bx+bw/2, by+bh/2, pcFont14, "Xem thêm", pal.fg, 1)
			p.addHitClipped(bx, by, bw, bh, y, y+h, "ginv:more", func(_ bool) {
				p.loadGroupInvitesAsync(true)
			})
		}
		cy += moreRowH
		totalH += moreRowH
	}

	p.maxScroll = max(0, totalH-h)
	if p.scrollY > p.maxScroll {
		p.scrollY = p.maxScroll
	}
	drawScrollbar(x+w-6, y+4, max(0, h-8), totalH, h, p.scrollY)
}

func (p *contactCenterPanel) hoverAt(x, y int) bool {
	if p == nil {
		return false
	}
	next := ""
	if x >= 0 && y >= 0 {
		for i := len(p.hits) - 1; i >= 0; i-- {
			h := p.hits[i]
			if x >= h.x && x < h.x+h.w && y >= h.y && y < h.y+h.h {
				next = h.hoverKey
				break
			}
		}
	}
	if next != p.hoverKey {
		p.hoverKey = next
		return true
	}
	return false
}

func (p *contactCenterPanel) scrollBy(delta int) {
	if p == nil {
		return
	}
	p.scrollY = max(0, min(p.maxScroll, p.scrollY+delta*48))
}

func (p *contactCenterPanel) scrollPage(dir int) {
	if p == nil {
		return
	}
	step := max(120, int(p.lastBounds.H)-contactHeaderH-contactTitleRowH-contactFilterH)
	p.scrollY = max(0, min(p.maxScroll, p.scrollY+dir*step))
}

func (p *contactCenterPanel) clickAt(x, y int, right bool) bool {
	if p.searchFocused && (x < int(p.searchBoxRect.X) || x >= int(p.searchBoxRect.X+p.searchBoxRect.W) || y < int(p.searchBoxRect.Y) || y >= int(p.searchBoxRect.Y+p.searchBoxRect.H)) {
		p.blurSearch()
	}
	for i := len(p.hits) - 1; i >= 0; i-- {
		h := p.hits[i]
		if x >= h.x && x < h.x+h.w && y >= h.y && y < h.y+h.h {
			h.onClick(right)
			return true
		}
	}
	return false
}

// sheetPanel interface implementation (compatible with sheet.go).
func (p *contactCenterPanel) draw(d *deskSheet) {
	marginX, marginY := max(24, W/14), max(24, H/14)
	w := min(980, W-marginX*2)
	h := min(680, H-marginY*2)
	tint(0, 0, W, H, 0x081322, 107)
	p.drawRect((W-w)/2, (H-h)/2, w, h)
}

func (p *contactCenterPanel) click(d *deskSheet, x, y int, right bool) {
	b := p.lastBounds
	if x < int(b.X) || x >= int(b.X+b.W) || y < int(b.Y) || y >= int(b.Y+b.H) {
		d.close(false)
		return
	}
	p.clickAt(x, y, right)
}

func (p *contactCenterPanel) scroll(d *deskSheet, delta int) {
	p.scrollBy(delta)
}

func (p *contactCenterPanel) supportsInlineSearch() bool {
	return p.section == contactSectionFriends || p.section == contactSectionGroups
}

func (p *contactCenterPanel) typeText(s string) bool {
	if !p.supportsInlineSearch() {
		return false
	}
	s = strings.NewReplacer("\r", "", "\n", " ", "\t", " ").Replace(s)
	if !utf8.ValidString(s) || strings.ContainsRune(s, 0) {
		return false
	}
	p.preedit = ""
	p.preeditStart = 0
	p.preeditLen = 0
	if s == "" {
		return false
	}
	base := p.activeQuery()
	if p.searchAllSel {
		base = ""
	}
	if utf8.RuneCountInString(base)+utf8.RuneCountInString(s) > 120 {
		notice("Nội dung quá dài")
		return false
	}
	p.setActiveQuery(base + s)
	p.searchAllSel = false
	p.searchFocused = true
	p.scrollY = 0
	return true
}

func (p *contactCenterPanel) setComposition(text string, start, length int) bool {
	if !p.supportsInlineSearch() {
		return false
	}
	text = strings.NewReplacer("\r", "", "\n", " ", "\t", " ").Replace(text)
	if !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return false
	}
	if p.preedit == text && p.preeditStart == start && p.preeditLen == length {
		return false
	}
	p.preedit = text
	p.preeditStart = start
	p.preeditLen = length
	if text != "" {
		p.searchFocused = true
	}
	return true
}

func (p *contactCenterPanel) handleKey(code int, ctrl, _ bool) bool {
	if !p.supportsInlineSearch() {
		return false
	}
	q := p.activeQuery()
	if ctrl {
		switch code {
		case 'a', 'A':
			p.preedit = ""
			p.searchAllSel = q != ""
			return true
		case 'c', 'C':
			if q != "" {
				copyText(q)
			}
			return true
		case 'x', 'X':
			if q != "" && copyText(q) {
				p.setActiveQuery("")
				p.preedit = ""
				p.searchAllSel = false
				p.scrollY = 0
			}
			return true
		case 'v', 'V':
			p.typeText(clipboard())
			return true
		case 'f', 'F':
			p.searchFocused = true
			focus = "contact-search"
			return true
		}
	}
	switch code {
	case 13:
		p.preedit = ""
		return true
	case 27:
		if p.preedit != "" {
			p.preedit = ""
			return true
		}
		if q != "" {
			p.setActiveQuery("")
			p.searchAllSel = false
			p.scrollY = 0
			return true
		}
		if p.searchFocused {
			p.blurSearch()
			return true
		}
		return false
	case 8:
		p.preedit = ""
		if p.searchAllSel {
			p.setActiveQuery("")
			p.searchAllSel = false
		} else {
			deleteLast(&q)
			p.setActiveQuery(q)
		}
		p.scrollY = 0
		return true
	case 127:
		p.preedit = ""
		if p.searchAllSel {
			p.setActiveQuery("")
			p.searchAllSel = false
			p.scrollY = 0
			return true
		}
	}
	return false
}

func (p *contactCenterPanel) textInputRect() (rect, bool) {
	if p == nil || !p.searchFocused || p.searchBoxRect.W <= 0 {
		return rect{}, false
	}
	base := p.activeQuery()
	if p.searchAllSel && p.preedit != "" {
		base = ""
	}
	shown := base + p.preedit
	maxW := max(24, int(p.searchBoxRect.W)-44)
	if p.activeQuery() != "" {
		maxW = max(24, int(p.searchBoxRect.W)-64)
	}
	cx := int(p.searchBoxRect.X) + 32 + min(maxW, width(shown, pcFontBody, 0))
	return rr(cx, int(p.searchBoxRect.Y)+7, 2, 18), true
}

func (p *contactCenterPanel) key(d *deskSheet, code int, ctrl bool) bool {
	if p.searchFocused && p.handleKey(code, ctrl, false) {
		return true
	}
	if code == 27 {
		d.close(false)
		return true
	}
	if ctrl && (code == 'f' || code == 'F') && p.supportsInlineSearch() {
		p.searchFocused = true
		return true
	}
	return false
}

func (p *contactCenterPanel) onInput(d *deskSheet) {
	p.setActiveQuery(d.input)
	p.scrollY = 0
}

func (p *contactCenterPanel) poll(d *deskSheet) bool { return p.pollWorkspace() }

func (p *contactCenterPanel) close() {
	p.blurSearch()
	p.hoverKey = ""
}
