package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

type profileRecord struct {
	UID         model.ID
	DisplayName string
	ZaloName    string
	Username    string
	Alias       string
	Avatar      string
	BgAvatar    string
	Cover       string
	Status      string
	Gender      int
	GenderSet   bool
	DOB         int64
	DOBISO      string
	DOBDisplay  string
	PhoneNumber string
	IsFriend    bool
	IsBlocked   bool
	IsClose     bool
	IsSelf      bool
	RequestSent bool
}

func (p *profileRecord) bestName() string {
	if p == nil {
		return "Người dùng Zalo"
	}
	if !p.IsSelf && strings.TrimSpace(p.Alias) != "" {
		return strings.TrimSpace(p.Alias)
	}
	for _, s := range []string{p.DisplayName, p.ZaloName, p.Username} {
		if v := strings.TrimSpace(s); v != "" {
			return v
		}
	}
	return "Người dùng Zalo"
}

func (p *profileRecord) genderLabel() string {
	if p == nil || !p.GenderSet {
		return "Chưa cập nhật"
	}
	switch p.Gender {
	case 0:
		return "Nam"
	case 1:
		return "Nữ"
	default:
		return "Chưa cập nhật"
	}
}

func (p *profileRecord) dobLabel() string {
	if p != nil && p.DOBDisplay != "" {
		return p.DOBDisplay
	}
	if p != nil && !p.IsSelf && !p.IsFriend {
		return "••/••/••••"
	}
	return "Chưa cập nhật"
}

func (p *profileRecord) phoneLabel() string {
	if p != nil && strings.TrimSpace(p.PhoneNumber) != "" {
		return strings.TrimSpace(p.PhoneNumber)
	}
	if p != nil && !p.IsSelf {
		return "••••••••••"
	}
	return "Chưa cập nhật"
}

type profileEditReq struct {
	Name   string
	DOB    string // YYYY-MM-DD or DD/MM/YYYY
	Gender int    // 0 = Nam, 1 = Nữ, -1 = unset
}

type avatarHistoryItem struct {
	PhotoID   string
	ThumbURL  string
	FullURL   string
	CreatedAt int64
}

type mutualGroupItem struct {
	GroupID     model.ID
	Name        string
	Avatar      string
	MemberCount int
	Slot        int
}

type multiInviteStatus int

const (
	inviteUnconfirmed multiInviteStatus = iota
	inviteSucceeded
	inviteFailed
)

type multiInviteEntry struct {
	GroupID   model.ID
	GroupName string
	Status    multiInviteStatus
	ErrorCode int64
	Detail    string
}

func multiInviteCounts(entries []multiInviteEntry) (succeeded, failed, unconfirmed int) {
	for _, e := range entries {
		switch e.Status {
		case inviteSucceeded:
			succeeded++
		case inviteFailed:
			failed++
		default:
			unconfirmed++
		}
	}
	return
}

type socialTask struct {
	action      string
	target      model.ID
	name        string
	members     []model.ID
	groups      []personChoice
	note        string
	customName  bool
	profileEdit profileEditReq
	photoID     string
	postSocial  int
	page        int
	count       int
	flag        bool
	fileName    string
	uploadBytes []byte
}
type socialResult struct {
	action         string
	person         *model.UserProfile
	group          *model.GroupInfo
	profile        *profileRecord
	avatars        []avatarHistoryItem
	avatarsHasMore bool
	avatarURL      string
	mutualGroups   []mutualGroupItem
	mutualErr      error
	inviteResults  []multiInviteEntry
	err            error
	errCode        int
	errDetail      string
}

func socialNumericID(id model.ID) bool {
	s := id.String()
	if s == "" || s == "0" || len(s) > 32 {
		return false
	}
	return strings.Trim(s, "0123456789") == ""
}

func socialStripUserID(id model.ID) model.ID {
	return model.ID(strings.TrimPrefix(strings.TrimSpace(id.String()), "u"))
}

func socialStripGroupID(raw string) (model.ID, bool) {
	s := strings.TrimSpace(raw)
	if s == "" || strings.HasPrefix(s, "u") || strings.HasPrefix(s, "U") {
		return "", false
	}
	gid := model.ID(model.ID(s).StripGroupPrefix())
	if !socialNumericID(gid) {
		return "", false
	}
	return gid, true
}

func socialJSONObj(raw json.RawMessage) map[string]json.RawMessage {
	data := decodeObject(raw)
	if len(data) == 0 {
		return nil
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(data, &m) != nil {
		return nil
	}
	return m
}

func socialJSONStr(m map[string]json.RawMessage, keys ...string) string {
	for _, k := range keys {
		data := m[k]
		if len(data) == 0 || string(data) == "null" {
			continue
		}
		var s string
		if json.Unmarshal(data, &s) == nil {
			if s != "" {
				return s
			}
			continue
		}
		var n json.Number
		if json.Unmarshal(data, &n) == nil && n.String() != "" {
			return n.String()
		}
	}
	return ""
}

func socialJSONInt64(m map[string]json.RawMessage, key string) (int64, bool) {
	if m == nil {
		return 0, false
	}
	data, exists := m[key]
	if !exists || len(data) == 0 || string(data) == "null" {
		return 0, false
	}
	var n int64
	if json.Unmarshal(data, &n) == nil {
		return n, true
	}
	var f float64
	if json.Unmarshal(data, &f) == nil && f == float64(int64(f)) {
		return int64(f), true
	}
	var s string
	if json.Unmarshal(data, &s) == nil {
		s = strings.TrimSpace(s)
		if s == "" {
			return 0, false
		}
		v, err := strconv.ParseInt(s, 10, 64)
		if err == nil {
			return v, true
		}
	}
	return 0, false
}

func socialJSONArray(raw json.RawMessage, keys ...string) []map[string]json.RawMessage {
	data := decodeObject(raw)
	if len(data) == 0 {
		return nil
	}
	var items []json.RawMessage
	if json.Unmarshal(data, &items) != nil {
		var wrap map[string]json.RawMessage
		if json.Unmarshal(data, &wrap) != nil {
			return nil
		}
		for _, k := range keys {
			if v := wrap[k]; len(v) > 0 && string(v) != "null" {
				if json.Unmarshal(decodeObject(v), &items) == nil && items != nil {
					break
				}
			}
		}
	}
	var out []map[string]json.RawMessage
	for _, v := range items {
		var row map[string]json.RawMessage
		if json.Unmarshal(v, &row) != nil {
			row = map[string]json.RawMessage{"id": v}
		}
		if len(row) > 0 {
			out = append(out, row)
		}
	}
	return out
}

func parseProfileDOB(raw string, ts int64, now time.Time) (string, string, bool) {
	s := strings.TrimSpace(raw)
	cutoff := now
	if cutoff.IsZero() {
		cutoff = time.Now()
	}
	if s != "" && !strings.Contains(s, "•") && !strings.Contains(s, "*") {
		for _, layout := range []string{"2/1/2006", "02/01/2006", "2006-01-02", "2-1-2006", "02-01-2006"} {
			if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
				if t.Year() >= 1900 && t.Before(cutoff) {
					return t.Format("2006-01-02"), t.Format("02/01/2006"), true
				}
			}
		}
	}
	if ts > 0 {
		sec := ts
		if sec > 1e11 {
			sec /= 1000
		}
		t := time.Unix(sec, 0).In(time.FixedZone("UTC+7", 7*3600))
		if t.Year() >= 1900 && t.Before(cutoff) {
			return t.Format("2006-01-02"), t.Format("02/01/2006"), true
		}
	}
	return "", "", false
}

func validateProfileEdit(req profileEditReq, now time.Time) (zalo.UpdateProfileReq, string, string, string) {
	name := strings.TrimSpace(req.Name)
	var nameErr, dobErr, generalErr string
	if name == "" {
		nameErr = "Bạn chưa nhập tên"
	} else if utf8.RuneCountInString(name) > 60 {
		nameErr = "Tên hiển thị tối đa 60 ký tự"
	}
	dobISO, _, dobOK := parseProfileDOB(req.DOB, 0, now)
	if !dobOK {
		dobErr = "Ngày sinh không hợp lệ (DD/MM/YYYY)"
	}
	if req.Gender != 0 && req.Gender != 1 {
		generalErr = "Vui lòng chọn giới tính"
	}
	if nameErr != "" || dobErr != "" || generalErr != "" {
		return zalo.UpdateProfileReq{}, nameErr, dobErr, generalErr
	}
	return zalo.UpdateProfileReq{
		Name:   name,
		DOB:    dobISO,
		Gender: req.Gender,
	}, "", "", ""
}

func sanitizeProfileURL(raw string) string {
	return normalizeTrustedAvatarURL(raw)
}

func profileFromAccount(me *model.AccountInfo) *profileRecord {
	if me == nil {
		return nil
	}
	rawObj := socialJSONObj(me.Raw)
	genderSet := me.Gender == 0 || me.Gender == 1
	if rawObj != nil {
		_, genderSet = socialJSONInt64(rawObj, "gender")
	}
	dobISO, dobDisp, _ := parseProfileDOB(me.SDob, me.DOB, time.Now())
	name := strings.TrimSpace(me.DisplayName)
	if name == "" {
		name = strings.TrimSpace(me.ZaloName)
	}
	avt := sanitizeProfileURL(me.Avatar)
	if avt == "" {
		avt = sanitizeProfileURL(me.BgAvatar)
	}
	return &profileRecord{
		UID:         me.UID,
		DisplayName: name,
		ZaloName:    strings.TrimSpace(me.ZaloName),
		Username:    strings.TrimSpace(me.Username),
		Avatar:      avt,
		BgAvatar:    sanitizeProfileURL(me.BgAvatar),
		Cover:       sanitizeProfileURL(me.Cover),
		Status:      strings.TrimSpace(me.Status),
		Gender:      me.Gender,
		GenderSet:   genderSet,
		DOB:         me.DOB,
		DOBISO:      dobISO,
		DOBDisplay:  dobDisp,
		PhoneNumber: strings.TrimSpace(me.PhoneNumber),
		IsSelf:      true,
	}
}

func profileFromUser(u *model.UserProfile, isSelf bool) *profileRecord {
	if u == nil {
		return nil
	}
	rawObj := socialJSONObj(u.Raw)
	genderSet := u.Gender == 0 || u.Gender == 1
	if rawObj != nil {
		_, genderSet = socialJSONInt64(rawObj, "gender")
	}
	dobISO, dobDisp, _ := parseProfileDOB(u.SDob, u.DOB, time.Now())
	name := strings.TrimSpace(u.DisplayName)
	if name == "" {
		name = strings.TrimSpace(u.ZaloName)
	}
	return &profileRecord{
		UID:         u.UID,
		DisplayName: name,
		ZaloName:    strings.TrimSpace(u.ZaloName),
		Username:    strings.TrimSpace(u.Username),
		Avatar:      sanitizeProfileURL(u.Avatar),
		Cover:       sanitizeProfileURL(u.Cover),
		Status:      strings.TrimSpace(u.Status),
		Gender:      u.Gender,
		GenderSet:   genderSet,
		DOB:         u.DOB,
		DOBISO:      dobISO,
		DOBDisplay:  dobDisp,
		PhoneNumber: strings.TrimSpace(u.PhoneNumber),
		IsFriend:    u.IsFr != 0,
		IsBlocked:   u.IsBlocked != 0,
		IsSelf:      isSelf,
	}
}

func parsePeerProfile(raw json.RawMessage, targetUID model.ID) (*profileRecord, error) {
	if !socialNumericID(targetUID) {
		return nil, errors.New("invalid target uid")
	}
	data := decodeObject(raw)
	if len(data) == 0 {
		return nil, errors.New("empty profile response")
	}
	var candidate json.RawMessage
	var obj map[string]json.RawMessage
	if json.Unmarshal(data, &obj) == nil && obj != nil {
		for _, container := range []string{"changed_profiles", "profiles", "users"} {
			if sub := socialJSONObj(obj[container]); sub != nil {
				if entry := sub[targetUID.String()]; len(entry) > 0 {
					candidate = entry
					break
				}
				if entry := sub[targetUID.String()+"_0"]; len(entry) > 0 {
					candidate = entry
					break
				}
			}
		}
		if len(candidate) == 0 {
			if entry := obj[targetUID.String()]; len(entry) > 0 && entry[0] == '{' {
				candidate = entry
			}
		}
		if len(candidate) == 0 && (len(obj["userId"]) > 0 || len(obj["uid"]) > 0 || len(obj["displayName"]) > 0 || len(obj["zaloName"]) > 0) {
			candidate = data
		}
	} else {
		var list []json.RawMessage
		if json.Unmarshal(data, &list) == nil {
			for _, item := range list {
				m := socialJSONObj(item)
				uid := model.ID(socialJSONStr(m, "userId", "uid", "id"))
				if uid == targetUID {
					candidate = item
					break
				}
			}
		}
	}
	if len(candidate) == 0 {
		return nil, errors.New("profile not found for target uid")
	}
	var up model.UserProfile
	if err := json.Unmarshal(candidate, &up); err != nil {
		return nil, err
	}
	up.Raw = append(json.RawMessage(nil), candidate...)
	m := socialJSONObj(candidate)
	if up.UID.IsEmpty() {
		up.UID = model.ID(socialJSONStr(m, "userId", "uid", "id"))
	}
	if up.UID.IsEmpty() {
		up.UID = targetUID
	}
	if up.UID != targetUID {
		return nil, errors.New("mismatched profile uid")
	}
	if up.DisplayName == "" {
		up.DisplayName = socialJSONStr(m, "displayName", "dName", "zaloName")
	}
	if up.Avatar == "" {
		up.Avatar = socialJSONStr(m, "avatar", "avt")
	}
	if up.Cover == "" {
		up.Cover = socialJSONStr(m, "cover", "coverPhoto")
	}
	if up.PhoneNumber == "" {
		up.PhoneNumber = socialJSONStr(m, "phoneNumber", "phone")
	}
	rec := profileFromUser(&up, false)
	if alias := socialJSONStr(m, "alias", "aliasName"); alias != "" {
		rec.Alias = strings.TrimSpace(alias)
	}
	if v, ok := socialJSONInt64(m, "isCloseFriend"); ok && v != 0 {
		rec.IsClose = true
	}
	return rec, nil
}

func parseAvatarHistory(raw json.RawMessage) []avatarHistoryItem {
	rows := socialJSONArray(raw, "photos", "avatars", "items", "list", "photoList")
	seen := make(map[string]bool, len(rows))
	var out []avatarHistoryItem
	for _, r := range rows {
		id := strings.TrimSpace(socialJSONStr(r, "photoId", "id"))
		if id == "" || seen[id] {
			continue
		}
		thumb := sanitizeProfileURL(socialJSONStr(r, "thumb", "thumbUrl", "url", "avatar", "hdUrl"))
		full := sanitizeProfileURL(socialJSONStr(r, "hdUrl", "url", "photoUrl", "avatar"))
		if full == "" {
			full = thumb
		}
		if thumb == "" {
			thumb = full
		}
		if thumb == "" {
			continue
		}
		seen[id] = true
		ts, _ := socialJSONInt64(r, "createTime")
		if ts == 0 {
			ts, _ = socialJSONInt64(r, "createdAt")
		}
		out = append(out, avatarHistoryItem{
			PhotoID:   id,
			ThumbURL:  thumb,
			FullURL:   full,
			CreatedAt: ts,
		})
	}
	return out
}

func parseDeleteAvatarResult(raw json.RawMessage, photoID string) error {
	obj := socialJSONObj(raw)
	if obj == nil {
		return nil
	}
	if code, ok := socialJSONInt64(obj, "error_code"); ok && code != 0 {
		return fmt.Errorf("delete avatar error %d", code)
	}
	if failed := socialJSONArray(obj["failed"], "items", "list"); len(failed) > 0 {
		for _, f := range failed {
			if socialJSONStr(f, "photoId", "id") == photoID {
				return errors.New("server rejected avatar deletion")
			}
		}
	}
	if errMap := socialJSONObj(obj["error_map"]); errMap != nil {
		if v, ok := socialJSONInt64(errMap, photoID); ok && v != 0 {
			return fmt.Errorf("delete avatar error %d", v)
		}
	}
	return nil
}

func parseMutualGroups(raw json.RawMessage, peerUID model.ID, rows []inbox.Row, names []string) []mutualGroupItem {
	data := decodeObject(raw)
	if len(data) == 0 {
		return nil
	}
	// GetRelatedGroups may key its payload by peer UID (e.g. {"25": {"groupIds": [...]}}).
	// Unwrap ONLY the matching peer UID so map keys are never confused with group IDs.
	if obj := socialJSONObj(data); obj != nil {
		if entry, ok := obj[peerUID.String()]; ok && len(entry) > 0 && string(entry) != "null" {
			data = decodeObject(entry)
		} else if sub := socialJSONObj(obj["groupIdMap"]); sub != nil {
			if entry, ok := sub[peerUID.String()]; ok && len(entry) > 0 && string(entry) != "null" {
				data = decodeObject(entry)
			} else {
				return nil
			}
		} else {
			hasKnownList := false
			for _, k := range []string{"relatedGroups", "groupIds", "groups", "items", "list"} {
				if len(obj[k]) > 0 {
					hasKnownList = true
					break
				}
			}
			if !hasKnownList {
				// Map contains only unrelated UIDs or empty object — never interpret keys as group IDs.
				return nil
			}
		}
	}

	knownGroups := make(map[model.ID]struct {
		slot    int
		name    string
		avatar  string
		members int
	})
	for i, r := range rows {
		if r.Direct {
			continue // Strictly exclude direct chats to prevent UID/groupId confusion.
		}
		gid, ok := socialStripGroupID(r.ID.String())
		if !ok {
			continue
		}
		label := r.Name
		if i < len(names) && names[i] != "" {
			label = names[i]
		}
		knownGroups[gid] = struct {
			slot    int
			name    string
			avatar  string
			members int
		}{slot: i, name: label, avatar: r.Avatar, members: r.Members}
	}

	items := socialJSONArray(data, "relatedGroups", "groupIds", "groups", "items", "list")
	seen := make(map[model.ID]bool, len(items))
	var out []mutualGroupItem
	for _, r := range items {
		rawID := socialJSONStr(r, "groupId", "grid", "id")
		gid, ok := socialStripGroupID(rawID)
		if !ok || seen[gid] {
			continue
		}
		seen[gid] = true
		item := mutualGroupItem{
			GroupID: gid,
			Name:    strings.TrimSpace(socialJSONStr(r, "name", "groupName")),
			Avatar:  sanitizeProfileURL(socialJSONStr(r, "avatar", "avt")),
			Slot:    -1,
		}
		if cnt, ok := socialJSONInt64(r, "totalMember"); ok && cnt > 0 {
			item.MemberCount = int(cnt)
		}
		if k, found := knownGroups[gid]; found {
			item.Slot = k.slot
			if k.name != "" {
				item.Name = k.name
			}
			if item.Avatar == "" {
				item.Avatar = k.avatar
			}
			if item.MemberCount == 0 {
				item.MemberCount = k.members
			}
		}
		if item.Name == "" {
			item.Name = "Nhóm " + gid.String()
		}
		out = append(out, item)
	}
	return out
}

func multiInviteErrorText(code int64, serverMsg string) string {
	if msg := strings.TrimSpace(serverMsg); msg != "" {
		return fmt.Sprintf("%s (Mã %d)", msg, code)
	}
	switch code {
	case 165, 166:
		return fmt.Sprintf("Thành viên đã ở trong nhóm (Mã %d)", code)
	case 170, 171:
		return fmt.Sprintf("Không có quyền thêm thành viên (Mã %d)", code)
	case 172, 173:
		return fmt.Sprintf("Nhóm đã đạt số thành viên tối đa (Mã %d)", code)
	case 174, 175:
		return fmt.Sprintf("Cần kết bạn hoặc người dùng chặn lời mời (Mã %d)", code)
	case 176:
		return fmt.Sprintf("Đang chờ trưởng/phó nhóm duyệt (Mã %d)", code)
	default:
		return fmt.Sprintf("Không thành công · Mã %d", code)
	}
}

// parseMultiInviteResult maps each requested group to an explicit per-group ACK state:
// inviteSucceeded ONLY when server explicitly returns error_code == 0 for that group,
// inviteFailed when server reports a non-zero error in grid_error_map or grid_message_map,
// and inviteUnconfirmed whenever the group is missing or lacks an explicit ACK.
func parseMultiInviteResult(raw json.RawMessage, targets []personChoice) []multiInviteEntry {
	root := socialJSONObj(raw)
	var messages, failures map[string]json.RawMessage
	if root != nil {
		messages = socialJSONObj(root["grid_message_map"])
		failures = socialJSONObj(root["grid_error_map"])
	}
	lookup := func(m map[string]json.RawMessage, gid model.ID) (json.RawMessage, bool) {
		if m == nil {
			return nil, false
		}
		if v, ok := m[gid.String()]; ok && len(v) > 0 && string(v) != "null" {
			return v, true
		}
		if v, ok := m[gid.WithGroupPrefix().String()]; ok && len(v) > 0 && string(v) != "null" {
			return v, true
		}
		return nil, false
	}
	parseCodeAndMsg := func(v json.RawMessage) (int64, string, bool) {
		if obj := socialJSONObj(v); obj != nil {
			code, ok := socialJSONInt64(obj, "error_code")
			if !ok {
				code, ok = socialJSONInt64(obj, "errorCode")
			}
			msg := socialJSONStr(obj, "error_message", "errorMessage", "message")
			return code, msg, ok
		}
		wrap := map[string]json.RawMessage{"v": v}
		code, ok := socialJSONInt64(wrap, "v")
		return code, "", ok
	}

	out := make([]multiInviteEntry, 0, len(targets))
	seen := make(map[model.ID]bool, len(targets))
	for _, p := range targets {
		gid, ok := socialStripGroupID(p.id.String())
		if !ok || seen[gid] {
			continue
		}
		seen[gid] = true
		entry := multiInviteEntry{
			GroupID:   gid,
			GroupName: p.name,
			Status:    inviteUnconfirmed,
			Detail:    "Chưa xác nhận từ máy chủ",
		}
		if entry.GroupName == "" {
			entry.GroupName = "Nhóm " + gid.String()
		}
		if rawErr, hasErr := lookup(failures, gid); hasErr {
			code, msg, hasCode := parseCodeAndMsg(rawErr)
			if hasCode && code != 0 {
				entry.Status = inviteFailed
				entry.ErrorCode = code
				entry.Detail = multiInviteErrorText(code, msg)
				out = append(out, entry)
				continue
			}
			if !hasCode {
				// Non-empty failure entry without numeric code still means failed, never succeeded.
				entry.Status = inviteFailed
				entry.Detail = "Không thành công"
				if msg != "" {
					entry.Detail = msg
				}
				out = append(out, entry)
				continue
			}
		}
		if rawMsg, hasMsg := lookup(messages, gid); hasMsg {
			code, msg, hasCode := parseCodeAndMsg(rawMsg)
			if hasCode {
				entry.ErrorCode = code
				if code == 0 {
					entry.Status = inviteSucceeded
					entry.Detail = "Đã mời vào nhóm"
				} else {
					entry.Status = inviteFailed
					entry.Detail = multiInviteErrorText(code, msg)
				}
			}
		}
		out = append(out, entry)
	}
	return out
}

func socialAPIError(err error) (int, string) {
	if err == nil {
		return 0, ""
	}
	if errors.Is(err, context.Canceled) {
		return 0, "Đã hủy thao tác"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return 0, "Quá thời gian phản hồi từ máy chủ. Kiểm tra kết nối rồi thử lại."
	}
	var apiErr *zalo.APIError
	if errors.As(err, &apiErr) {
		if msg := strings.TrimSpace(apiErr.Message); msg != "" {
			return apiErr.ErrorCode, fmt.Sprintf("%s (Mã %d)", msg, apiErr.ErrorCode)
		}
		return apiErr.ErrorCode, fmt.Sprintf("Máy chủ từ chối yêu cầu (Mã %d)", apiErr.ErrorCode)
	}
	return 0, ""
}

const (
	socialGroupMaxNameRunes   = 50
	socialGroupForbiddenChars = "`~!@#%*^$"
)

// validateSocialGroupName enforces upstream Zalo PC group_config rules
// (compact-app-pc.pretty.js:339754-339756: max_group_name_length=50 and
// group_name_regex "`|~|!|@|#|%|\\*|\\^|\\$").
func validateSocialGroupName(raw string) (string, string) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", "Vui lòng nhập tên nhóm"
	}
	if utf8.RuneCountInString(name) > socialGroupMaxNameRunes {
		return "", fmt.Sprintf("Tên nhóm tối đa %d ký tự", socialGroupMaxNameRunes)
	}
	if strings.ContainsAny(name, socialGroupForbiddenChars) {
		return "", "Tên nhóm không được chứa ký tự đặc biệt (` ~ ! @ # % * ^ $)"
	}
	return name, ""
}

func sanitizeAutoGroupName(names []string) string {
	joined := strings.Join(names, ", ")
	var b strings.Builder
	b.Grow(len(joined))
	for _, r := range joined {
		if strings.ContainsRune(socialGroupForbiddenChars, r) {
			continue
		}
		b.WriteRune(r)
	}
	clean := strings.TrimSpace(b.String())
	if clean == "" {
		return "Nhóm mới"
	}
	runes := []rune(clean)
	if len(runes) > socialGroupMaxNameRunes {
		return strings.TrimSpace(string(runes[:socialGroupMaxNameRunes-1])) + "…"
	}
	return clean
}

func lookupKey(raw string) (string, bool) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", false
	}
	if strings.HasPrefix(v, "@") {
		return strings.TrimSpace(v[1:]), true
	}
	norm := zalo.NormalizeVNPhone(v)
	if norm == "" {
		return "", false
	}
	if strings.Trim(norm, "0123456789") != "" {
		return v, true
	}
	if len(norm) < 7 || len(norm) > 15 {
		return "", false
	}
	return norm, false
}

// All writes are submitted by the confirmation callback. The worker owns
// only a snapshot of the selected IDs, never the mutable conversation order.
func runSocial(ctx context.Context, c *zalo.Client, job socialTask) socialResult {
	out := socialResult{action: job.action}
	invalid := errors.New("invalid dialog input")
	if ctx.Err() != nil {
		out.err = ctx.Err()
		out.errCode, out.errDetail = socialAPIError(out.err)
		return out
	}
	if c == nil {
		out.err = errors.New("client unavailable")
		return out
	}
	switch job.action {
	case "lookup":
		key, username := lookupKey(job.name)
		if key == "" {
			out.err = invalid
			break
		}
		if username {
			out.person, out.err = c.Friend.SearchByUsername(ctx, key)
		} else {
			out.person, out.err = c.Friend.GetProfile(ctx, key, 0)
		}
		if out.err != nil {
			out.errDetail = lookupErrorMessage(out.err)
			out.person = nil
			break
		}
		out.person = normalizeUserProfile(out.person)
		if out.person == nil || out.person.UID.IsEmpty() || out.person.UID == "0" || out.person.IsBlocked != 0 || out.person.UID == normalizeUserID(c.SelfID()) {
			out.person = nil
			out.err = invalid
		}
	case "friend":
		uid := socialStripUserID(job.target)
		if !socialNumericID(uid) || uid == c.SelfID() {
			out.err = invalid
			break
		}
		_, out.err = c.Friend.SendRequest(ctx, zalo.FriendRequestReq{ToUID: uid, Message: job.note})
	case "undoFriend":
		uid := socialStripUserID(job.target)
		if !socialNumericID(uid) || uid == c.SelfID() {
			out.err = invalid
			break
		}
		out.err = c.Friend.UndoRequest(ctx, uid)
	case "block":
		uid := socialStripUserID(job.target)
		if !socialNumericID(uid) || uid == c.SelfID() {
			out.err = invalid
			break
		}
		out.err = c.Friend.Block(ctx, uid)
	case "unblock":
		uid := socialStripUserID(job.target)
		if !socialNumericID(uid) || uid == c.SelfID() {
			out.err = invalid
			break
		}
		out.err = c.Friend.Unblock(ctx, uid)
	case "removeFriend":
		uid := socialStripUserID(job.target)
		if !socialNumericID(uid) || uid == c.SelfID() {
			out.err = invalid
			break
		}
		out.err = c.Friend.Remove(ctx, uid)
	case "closeFriend":
		uid := socialStripUserID(job.target)
		if !socialNumericID(uid) || uid == c.SelfID() {
			out.err = invalid
			break
		}
		out.err = c.Friend.UpdateCloseFriend(ctx, uid, job.flag)
	case "selfProfile":
		me, err := c.Profile.GetMe(ctx)
		if err != nil {
			out.err = err
			break
		}
		if me == nil || (!me.UID.IsEmpty() && !c.SelfID().IsEmpty() && me.UID != c.SelfID()) {
			out.err = errors.New("mismatched self profile")
			break
		}
		out.profile = profileFromAccount(me)
	case "peerProfile":
		uid := socialStripUserID(job.target)
		if !socialNumericID(uid) || uid == c.SelfID() {
			out.err = invalid
			break
		}
		raw, err := c.Profile.GetProfilesV2(ctx, []string{uid.String() + "_0"}, 0)
		if err != nil {
			out.err = err
			break
		}
		rec, err := parsePeerProfile(raw, uid)
		if err != nil {
			out.err = err
			break
		}
		out.profile = rec
		if relRaw, relErr := c.Friend.GetRelatedGroups(ctx, []model.ID{uid}); relErr != nil {
			out.mutualErr = relErr
		} else {
			out.mutualGroups = parseMutualGroups(relRaw, uid, nil, nil)
		}
	case "updateProfile":
		req, nameErr, dobErr, genErr := validateProfileEdit(job.profileEdit, time.Now())
		if nameErr != "" || dobErr != "" || genErr != "" {
			out.err = invalid
			if nameErr != "" {
				out.errDetail = nameErr
			} else if dobErr != "" {
				out.errDetail = dobErr
			} else {
				out.errDetail = genErr
			}
			break
		}
		out.err = c.Profile.Update(ctx, req)
	case "updateStatus":
		if utf8.RuneCountInString(job.note) > 300 {
			out.err = invalid
			out.errDetail = "Bio tối đa 300 ký tự"
			break
		}
		out.err = c.Profile.SetStatus(ctx, job.note)
	case "updateAlias":
		uid := socialStripUserID(job.target)
		alias := strings.TrimSpace(job.name)
		if !socialNumericID(uid) || uid == c.SelfID() || utf8.RuneCountInString(alias) > 80 {
			out.err = invalid
			break
		}
		if alias == "" {
			out.err = c.Alias.Remove(ctx, uid)
		} else {
			out.err = c.Alias.Update(ctx, uid, alias)
		}
	case "listAvatars":
		page := max(0, job.page)
		count := job.count
		if count <= 0 {
			count = 30
		}
		raw, err := c.Profile.ListAvatars(ctx, page, count)
		if err != nil {
			out.err = err
			break
		}
		out.avatars = parseAvatarHistory(raw)
		out.avatarsHasMore = len(out.avatars) >= count
	case "reuseAvatar":
		photoID := strings.TrimSpace(job.photoID)
		if photoID == "" {
			out.err = invalid
			break
		}
		postSocial := 0
		if job.postSocial != 0 {
			postSocial = 1
		}
		raw, err := c.Profile.ReuseAvatar(ctx, photoID, postSocial)
		if err != nil {
			out.err = err
			break
		}
		if obj := socialJSONObj(raw); obj != nil {
			out.avatarURL = sanitizeProfileURL(socialJSONStr(obj, "avatar", "url", "photoUrl", "hdUrl"))
		}
	case "deleteAvatar":
		photoID := strings.TrimSpace(job.photoID)
		if photoID == "" {
			out.err = invalid
			break
		}
		raw, err := c.Profile.DeleteAvatars(ctx, []string{photoID})
		if err != nil {
			out.err = err
			break
		}
		if err := parseDeleteAvatarResult(raw, photoID); err != nil {
			out.err = err
		}
	case "uploadAvatar":
		if len(job.uploadBytes) == 0 || strings.TrimSpace(job.fileName) == "" {
			out.err = invalid
			break
		}
		cfg, kind, err := image.DecodeConfig(bytes.NewReader(job.uploadBytes))
		if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 8192 || cfg.Height > 8192 || (kind != "jpeg" && kind != "png") {
			out.err = errors.New("unsupported profile picture")
			out.errDetail = "Chỉ hỗ trợ ảnh JPEG hoặc PNG hợp lệ"
			break
		}
		raw, err := c.Profile.UploadAvatar(ctx, zalo.UploadAvatarReq{FileName: job.fileName, Content: job.uploadBytes})
		if err != nil {
			out.err = err
			break
		}
		if obj := socialJSONObj(raw); obj != nil {
			out.avatarURL = sanitizeProfileURL(socialJSONStr(obj, "avatar", "url", "photoUrl", "hdUrl"))
		}
	case "mutualGroups":
		uid := socialStripUserID(job.target)
		if !socialNumericID(uid) || uid == c.SelfID() {
			out.err = invalid
			break
		}
		raw, err := c.Friend.GetRelatedGroups(ctx, []model.ID{uid})
		if err != nil {
			out.err = err
			break
		}
		out.mutualGroups = parseMutualGroups(raw, uid, nil, nil)
	case "multiInvite":
		uid := socialStripUserID(job.target)
		if !socialNumericID(uid) || uid == c.SelfID() || len(job.groups) == 0 {
			out.err = invalid
			break
		}
		var gids []model.ID
		var cleanTargets []personChoice
		seen := make(map[model.ID]bool, len(job.groups))
		for _, g := range job.groups {
			gid, ok := socialStripGroupID(g.id.String())
			if !ok || seen[gid] {
				out.err = invalid
				return out
			}
			seen[gid] = true
			gids = append(gids, gid)
			g.id = gid
			cleanTargets = append(cleanTargets, g)
		}
		raw, err := c.Group.MultiInvite(ctx, gids, uid, -1, 0)
		if err != nil {
			out.err = err
			break
		}
		out.inviteResults = parseMultiInviteResult(raw, cleanTargets)
	case "members":
		out.group, out.err = c.Group.GetInfo(ctx, job.target)
		if out.err == nil && (out.group == nil || out.group.GroupID.StripGroupPrefix() != job.target.StripGroupPrefix()) {
			out.err = invalid
		}
	case "rename":
		if strings.TrimSpace(job.name) == "" {
			out.err = invalid
			break
		}
		out.err = c.Group.UpdateInfo(ctx, zalo.UpdateGroupInfoReq{GroupID: job.target, Name: job.name})
	case "create", "invite":
		seen := make(map[model.ID]bool)
		sources := make([]int, len(job.members))
		for i, id := range job.members {
			if id.IsEmpty() || id == "0" || id == c.SelfID() || seen[id] {
				out.err = invalid
				return out
			}
			seen[id] = true
			sources[i] = -1 // Existing contact, as in MEMBERS_TRACKING_SOURCE.friend.
		}
		if job.action == "invite" {
			if len(job.members) == 0 || job.target.IsEmpty() || job.target == "0" {
				out.err = invalid
				break
			}
			out.err = c.Group.Invite(ctx, zalo.GroupInviteReq{GroupID: job.target, UIDs: job.members, MemberTypes: sources})
		} else {
			if len(job.members) < 2 || strings.TrimSpace(job.name) == "" {
				out.err = invalid
				break
			}
			out.group, out.err = c.Group.Create(ctx, zalo.CreateGroupReq{MemberIDs: job.members, MemberTypes: sources, Name: job.name, NameChanged: job.customName, GroupType: 1, ClientID: strconv.FormatInt(time.Now().UnixMilli(), 10)})
			if out.err == nil && (out.group == nil || out.group.GroupID.IsEmpty() || out.group.GroupID == "0") {
				out.err = errors.New("missing group id")
			}
		}
	default:
		out.err = invalid
	}
	if out.err != nil && out.errDetail == "" {
		out.errCode, out.errDetail = socialAPIError(out.err)
	}
	return out
}

func hydrateMutualGroupMetadata(list []mutualGroupItem, rows []inbox.Row, names []thread) []mutualGroupItem {
	byID := make(map[model.ID]int, len(rows))
	for i, r := range rows {
		if r.Direct {
			continue // Never confuse a direct chat slot with a group slot.
		}
		if gid, ok := socialStripGroupID(r.ID.String()); ok {
			byID[gid] = i
		}
	}
	out := slices.Clone(list)
	for i := range out {
		if slot, ok := byID[out[i].GroupID]; ok {
			out[i].Slot = slot
			if slot < len(names) && names[slot].name != "" {
				out[i].Name = names[slot].name
			}
			if out[i].Avatar == "" {
				out[i].Avatar = rows[slot].Avatar
			}
			if out[i].MemberCount == 0 {
				out[i].MemberCount = rows[slot].Members
			}
		}
	}
	return out
}

func (d *sampleDB) applySocial(job socialTask) (int, error) {
	tx, err := d.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var i int
	switch job.action {
	case "newSample", "create":
		if err = tx.QueryRow("SELECT coalesce(max(id),-1)+1 FROM threads").Scan(&i); err != nil {
			return 0, err
		}
		count := 0
		if job.action == "create" {
			count = len(job.members) + 1
		}
		_, err = tx.Exec("INSERT INTO threads(id,name,photo,members) VALUES(?,?,?,?)", i, job.name, i%16, count)
	case "invite", "rename":
		i, err = strconv.Atoi(job.target.String())
		if err != nil {
			return 0, err
		}
		var count int
		err = tx.QueryRow("SELECT members FROM threads WHERE id=? AND members>0", i).Scan(&count)
		if err == nil && job.action == "rename" {
			_, err = tx.Exec("UPDATE threads SET name=? WHERE id=?", job.name, i)
		}
	default:
		return 0, errors.New("unsupported sample operation")
	}
	if err != nil {
		return 0, err
	}
	for _, id := range job.members {
		r, e := tx.Exec("INSERT OR IGNORE INTO thread_members(cid,uid) SELECT ?,id FROM threads WHERE id=? AND members=0", i, id.String())
		if e != nil {
			return 0, e
		}
		if count, _ := r.RowsAffected(); count != 1 {
			return 0, errors.New("invalid or duplicate sample contact")
		}
	}
	if job.action == "invite" {
		if _, err = tx.Exec("UPDATE threads SET members=members+? WHERE id=?", len(job.members), i); err != nil {
			return 0, err
		}
	}
	return i, tx.Commit()
}

func (d *sampleDB) memberList(i int) []personChoice {
	rows, err := d.Query("SELECT t.id,t.name FROM threads t JOIN thread_members m ON t.id=m.uid WHERE m.cid=? ORDER BY t.name", i)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var list []personChoice
	for rows.Next() {
		var p personChoice
		if rows.Scan(&p.slot, &p.name) == nil {
			p.id = model.ID(strconv.Itoa(p.slot))
			list = append(list, p)
		}
	}
	return list
}

type rosterWireProfile struct {
	ID              model.ID `json:"id"`
	UID             model.ID `json:"uid"`
	UserID          model.ID `json:"userId"`
	DisplayName     string   `json:"displayName"`
	DName           string   `json:"dName"`
	Dpn             string   `json:"dpn"`
	ZaloName        string   `json:"zaloName"`
	Name            string   `json:"name"`
	Avatar          string   `json:"avatar"`
	Avt             string   `json:"avt"`
	Avatar120       string   `json:"avatar_120"`
	Avatar25        string   `json:"avatar_25"`
	AvatarURL       string   `json:"avatarUrl"`
	AvatarURLSnake  string   `json:"avatar_url"`
	FullAvt         string   `json:"fullAvt"`
	FullAvatarSnake string   `json:"full_avatar"`
}

func (w rosterWireProfile) bestID() model.ID {
	for _, id := range []model.ID{w.ID, w.UID, w.UserID} {
		if !id.IsEmpty() && id != "0" {
			return id
		}
	}
	return ""
}

func (w rosterWireProfile) bestName() string {
	for _, s := range []string{w.DisplayName, w.DName, w.Dpn, w.ZaloName, w.Name} {
		if v := strings.TrimSpace(s); v != "" {
			return v
		}
	}
	return ""
}

func (w rosterWireProfile) bestAvatar() string {
	for _, s := range []string{w.Avatar, w.Avt, w.Avatar120, w.Avatar25, w.AvatarURL, w.AvatarURLSnake, w.FullAvt, w.FullAvatarSnake} {
		if clean := normalizeTrustedAvatarURL(s); clean != "" {
			return clean
		}
	}
	return ""
}

func groupRoster(info *model.GroupInfo, contacts []personChoice) []personChoice {
	if info == nil {
		return nil
	}
	var raw struct {
		CurrentMems, TopMember, Members []rosterWireProfile
		MemVerList                      []string
		MemberVerMap                    map[string]json.RawMessage
	}
	_ = json.Unmarshal(decodeObject(info.Raw), &raw)
	known := make(map[model.ID]personChoice, len(contacts)+len(raw.CurrentMems)+len(raw.TopMember))
	for _, p := range contacts {
		if p.id.IsEmpty() {
			continue
		}
		p.avatar = normalizeTrustedAvatarURL(p.avatar)
		known[p.id] = p
	}
	for _, list := range [][]rosterWireProfile{raw.CurrentMems, raw.TopMember, raw.Members} {
		for _, w := range list {
			uid := w.bestID()
			if uid.IsEmpty() {
				continue
			}
			name := w.bestName()
			av := w.bestAvatar()
			if existing, ok := known[uid]; ok {
				if (existing.name == "" || strings.HasPrefix(existing.name, "Thành viên ")) && name != "" {
					existing.name = name
				}
				if existing.avatar == "" && av != "" {
					existing.avatar = av
				}
				known[uid] = existing
			} else if name != "" || av != "" {
				known[uid] = personChoice{id: uid, slot: -1, name: name, avatar: av}
			}
		}
	}
	var selfID model.ID
	if online != nil && online.c != nil {
		selfID = online.c.SelfID()
	}
	var result []personChoice
	seen := map[model.ID]bool{}
	add := func(id model.ID, role string) {
		if seen[id] || id.IsEmpty() || id == "0" {
			return
		}
		seen[id] = true
		p, ok := known[id]
		if !ok {
			p = personChoice{id: id, slot: -1, missing: true, name: "Thành viên " + id.String()}
		}
		p.id = id
		p.avatar = normalizeTrustedAvatarURL(p.avatar)
		if p.avatar == "" && p.slot >= 0 && groups != nil && p.slot < len(groups.rows) {
			p.avatar = normalizeTrustedAvatarURL(groups.rows[p.slot].Avatar)
		}
		if !selfID.IsEmpty() && id == selfID {
			if (p.name == "" || strings.HasPrefix(p.name, "Thành viên ")) && strings.TrimSpace(profileName) != "" {
				p.name = strings.TrimSpace(profileName)
			}
			if p.avatar == "" {
				p.avatar = normalizeTrustedAvatarURL(profileAvatar)
			}
		}
		if p.name == "" {
			p.name = "Thành viên " + id.String()
		}
		// Hydrate whenever name is synthetic OR real avatar URL is still missing
		// (eliminating blue-circle placeholders even when a direct row lacked an avatar).
		if strings.HasPrefix(p.name, "Thành viên ") || (p.avatar == "" && (p.slot < 0 || live)) {
			p.missing = true
		} else {
			p.missing = false
		}
		p.role = role
		result = append(result, p)
	}
	add(info.CreatorID, "Trưởng nhóm")
	for _, id := range info.AdminIDs {
		add(id, "Phó nhóm")
	}
	for _, id := range info.MemberIDs {
		add(id, "")
	}
	for _, m := range raw.MemVerList {
		id, _, _ := strings.Cut(m, "_")
		add(model.ID(id), "")
	}
	for _, list := range [][]rosterWireProfile{raw.CurrentMems, raw.TopMember, raw.Members} {
		for _, w := range list {
			add(w.bestID(), "")
		}
	}
	for id := range raw.MemberVerMap {
		add(model.ID(id), "")
	}
	return result
}

// sortGroupMembersUpstream applies the exact Zalo PC member list ordering
// (compact-app-pc.pretty.js:528915-528942):
//  0. Creator (Trưởng nhóm)
//  1. Deputies (Phó nhóm), A-Z
//  2. Non-friends (neither friend, self, nor bot), A-Z
//  3. Friends / Self / Bots, A-Z
func sortGroupMembersUpstream(list []personChoice, g *model.GroupInfo, selfID model.ID) []personChoice {
	out := slices.Clone(list)
	memberTypes := groupMemberTypes(g)
	isFriend := func(p personChoice) bool {
		if p.slot >= 0 && groups != nil && p.slot < len(groups.rows) {
			return groups.rows[p.slot].Friend || !live
		}
		return false
	}
	rank := func(p personChoice) int {
		if p.role == "Trưởng nhóm" || (g != nil && !g.CreatorID.IsEmpty() && p.id == g.CreatorID) {
			return 0
		}
		if p.role == "Phó nhóm" || (g != nil && slices.Contains(g.AdminIDs, p.id)) {
			return 1
		}
		isSelf := (!selfID.IsEmpty() && p.id == selfID) || p.id == "self"
		isBot := isZaloBotType(memberTypes[p.id])
		if !isSelf && !isBot && !isFriend(p) {
			return 2
		}
		return 3
	}
	slices.SortStableFunc(out, func(a, b personChoice) int {
		ra, rb := rank(a), rank(b)
		if ra != rb {
			if ra < rb {
				return -1
			}
			return 1
		}
		ka, kb := searchFold(a.name), searchFold(b.name)
		if ka != kb {
			return strings.Compare(ka, kb)
		}
		return strings.Compare(a.id.String(), b.id.String())
	})
	return out
}
