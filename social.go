package main

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

type personChoice struct {
	id                 model.ID
	slot               int
	name, avatar, role string
	missing            bool
}
type sharedPhotoThumb struct {
	Thumb   string
	Full    string
	Caption string
}

type socialDialog struct {
	mode, field, title, query, note, msg string
	preedit                              string
	preeditStart, preeditLen             int
	allSelected                          bool
	slot, offset, cursor                 int
	hoverX, hoverY                       int
	target                               model.ID
	targetName                           string
	choices                              []personChoice
	filtered                             []int
	picked                               map[model.ID]bool
	cancel                               context.CancelFunc
	done                                 chan socialResult
	job                                  socialTask
	person                               *model.UserProfile
	profiles                             chan map[model.ID]personChoice
	stopProfiles                         context.CancelFunc

	// Profile modal, avatar history, mutual groups & multi-group invite state
	backMode       string
	profile        *profileRecord
	profileSelf    bool
	profileIsOA    bool
	oaVerified     bool
	oaProfile      *model.OAProfile
	oaDone         chan oaSocialResult
	oaCancel       context.CancelFunc
	shareContactID model.ID
	shareContactNm string
	profileScroll  int
	profileLoaded  bool
	profileErr     string
	sharedPhotos   []sharedPhotoThumb
	hasIncomingReq bool
	incomingReqMsg string
	editName       string
	editDOB        string
	editDay        int
	editMonth      int
	editYear       int
	dobMenu        string // "", "day", "month", "year"
	dobMenuScroll  int
	editGender     int
	editNameErr    string
	editDOBErr     string
	editOrigName   string
	editOrigDOB    string
	editOrigGender int
	avatars        []avatarHistoryItem
	avatarPage     int
	avatarHasMore  bool
	avatarSelected int
	avatarScroll   int
	avatarPostFeed bool
	avatarLoaded   bool
	avatarErr      string
	cropBytes      []byte
	cropName       string
	cropZoom       float64
	mutualGroups   []mutualGroupItem
	mutualLoaded   bool
	mutualErr      string
	inviteResults  []multiInviteEntry
	inviteTargetID model.ID
	inviteTargetNm string
	inviteRetrying bool
}

type oaSocialResult struct {
	action  string
	oa      *model.OAProfile
	blocked bool
	err     error
}

var social *socialDialog

func openSocial(mode string, slot int) {
	if groups == nil || local == nil && online == nil || social != nil {
		return
	}
	switch mode {
	case "selfProfile":
		openSelfProfile()
		return
	case "profile":
		if slot < 0 {
			openSelfProfile()
		} else {
			openPeerProfile(slot)
		}
		return
	case "editProfile":
		openSelfProfile()
		if social != nil {
			social.enterEditProfile()
		}
		return
	case "avatarHistory":
		openAvatarHistoryModal()
		return
	case "mutualGroups":
		openMutualGroupsModal(slot)
		return
	case "multiInvite":
		openMultiInviteModal(slot)
		return
	}
	d := &socialDialog{mode: mode, slot: slot, field: "search", picked: map[model.ID]bool{}, editGender: -1, avatarSelected: -1}
	if slot >= 0 && slot < len(groups.rows) {
		d.target = groups.rows[slot].ID
		d.targetName = people[slot].name
	}
	for i, r := range groups.rows {
		if mode == "lookup" || mode == "rename" {
			break
		}
		if mode == "members" {
			if !r.Direct {
				continue
			}
		} else if !isFriendRow(r, live) {
			continue
		}
		id := r.ID
		if live {
			id = normalizeUserID(r.ID)
		}
		if id == "" || id == "0" && live {
			continue
		}
		name := r.Name
		if i < len(people) && people[i].name != "" {
			name = people[i].name
		}
		if live {
			name = contactAliases.resolveName(id, name)
		}
		d.choices = append(d.choices, personChoice{id: id, slot: i, name: name, avatar: r.Avatar})
		if mode == "create" && slot == i {
			d.picked[id] = true
		}
	}
	slices.SortStableFunc(d.choices, func(a, b personChoice) int { return strings.Compare(a.name, b.name) })
	closeMenu()
	social = d
	switch mode {
	case "create", "rename":
		d.field = "name"
		if mode == "rename" {
			d.title = d.targetName
		}
	case "lookup":
		if local != nil {
			d.mode = "newSample"
			d.field = "name"
		}
	case "invite", "members":
		if local != nil {
			d.setMembers(local.roster(slot))
		} else {
			d.run(socialTask{action: "members", target: d.target})
		}
	}
	d.filter()
}

func sampleSelfProfile() *profileRecord {
	name := "Trúc Nguyễn"
	bio := ""
	dobRaw := "15/08/1996"
	gender := 1
	phone := "+84 900 123 456"
	if local != nil {
		if v := strings.TrimSpace(local.pref("sample-account")); v != "" {
			name = v
		}
		bio = strings.TrimSpace(local.pref("sample-bio"))
		if v := strings.TrimSpace(local.pref("sample-dob")); v != "" {
			dobRaw = v
		}
		if v := strings.TrimSpace(local.pref("sample-gender")); v == "0" {
			gender = 0
		} else if v == "1" {
			gender = 1
		}
		if v := strings.TrimSpace(local.pref("sample-phone")); v != "" {
			phone = v
		}
	}
	dobISO, dobDisp, _ := parseProfileDOB(dobRaw, 0, time.Now())
	return &profileRecord{
		UID:         "self",
		DisplayName: name,
		ZaloName:    name,
		Status:      bio,
		Gender:      gender,
		GenderSet:   true,
		DOBISO:      dobISO,
		DOBDisplay:  dobDisp,
		PhoneNumber: phone,
		IsSelf:      true,
	}
}

func openSelfProfile() {
	if groups == nil || local == nil && online == nil || social != nil {
		return
	}
	closeMenu()
	d := &socialDialog{
		mode:           "profile",
		slot:           -1,
		profileSelf:    true,
		picked:         map[model.ID]bool{},
		editGender:     -1,
		avatarSelected: -1,
	}
	social = d
	if local != nil {
		d.profile = sampleSelfProfile()
		d.profileLoaded = true
		return
	}
	var selfID model.ID
	if online != nil && online.c != nil {
		selfID = online.c.SelfID()
	}
	d.profile = &profileRecord{
		UID:         selfID,
		DisplayName: profileName,
		ZaloName:    profileName,
		Avatar:      sanitizeProfileURL(profileAvatar),
		IsSelf:      true,
	}
	d.run(socialTask{action: "selfProfile"})
}

func openPeerProfile(slot int) {
	if groups == nil || local == nil && online == nil || social != nil {
		return
	}
	if slot < 0 || slot >= len(groups.rows) || slot >= len(people) || !groups.rows[slot].Direct {
		return
	}
	r := groups.rows[slot]
	uid := socialStripUserID(r.ID)
	if live && (!socialNumericID(uid) || online != nil && online.c != nil && uid == online.c.SelfID()) {
		return
	}
	closeMenu()
	isOA := isThreadOARow(r)
	isOAVerified := isThreadOAVerifiedRow(r)
	d := &socialDialog{
		mode:           "profile",
		slot:           slot,
		target:         uid,
		targetName:     people[slot].name,
		profileSelf:    false,
		profileIsOA:    isOA,
		oaVerified:     isOAVerified,
		picked:         map[model.ID]bool{},
		editGender:     -1,
		avatarSelected: -1,
	}
	d.profile = &profileRecord{
		UID:         uid,
		DisplayName: people[slot].name,
		ZaloName:    people[slot].name,
		Avatar:      sanitizeProfileURL(r.Avatar),
		IsFriend:    !isOA && (!live || r.Friend),
		IsBlocked:   r.Blocked || isPeerBlocked(uid),
	}
	if !isOA && online != nil && online.friendRequests != nil {
		if msg, ok := online.friendRequests[uid]; ok {
			d.hasIncomingReq = true
			d.incomingReqMsg = strings.TrimSpace(msg)
		}
	}
	d.loadSharedPhotos(slot, r.ID)
	social = d
	if isOA {
		if local != nil {
			d.oaProfile = &model.OAProfile{
				UID:         uid,
				DisplayName: people[slot].name,
				Avatar:      sanitizeProfileURL(r.Avatar),
				OAInfo: &model.OAInfo{
					Description: "Tài khoản Official Account trên Zalo",
				},
			}
			d.profileLoaded = true
			return
		}
		d.runOAInfo(uid)
		return
	}
	if local != nil {
		d.profile.Gender = slot % 2
		d.profile.GenderSet = true
		d.profile.DOBISO = "1995-05-12"
		d.profile.DOBDisplay = "12/05/1995"
		d.profileLoaded = true
		d.loadSampleMutualGroups(slot)
		return
	}
	d.run(socialTask{action: "peerProfile", target: uid})
}

func (d *socialDialog) runOAInfo(uid model.ID) {
	if online == nil || online.c == nil || online.c.Profile == nil {
		d.profileLoaded = true
		return
	}
	if d.oaCancel != nil {
		d.oaCancel()
	}
	baseCtx := online.ctx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(baseCtx, 12*time.Second)
	ch := make(chan oaSocialResult, 1)
	d.oaDone, d.oaCancel = ch, cancel
	c := online.c
	go func() {
		defer cancel()
		oa, err := c.Profile.GetOAInfo(ctx, uid.String())
		ch <- oaSocialResult{action: "oaInfo", oa: oa, err: err}
		wakeUI()
	}()
}

func (d *socialDialog) toggleBlockOA() {
	if d.profile == nil || !d.profileIsOA || d.oaDone != nil {
		return
	}
	name := d.profile.bestName()
	uid := socialStripUserID(d.profile.UID)
	wantBlock := !d.profile.IsBlocked
	title, body := "Chặn OA", "Bạn sẽ không nhận tin nhắn từ "+name+" nữa."
	if !wantBlock {
		title, body = "Bỏ chặn OA", "Cho phép "+name+" gửi tin nhắn trở lại?"
	}
	confirm(title, body, func() {
		if local != nil || online == nil || online.c == nil || online.c.Profile == nil {
			d.profile.IsBlocked = wantBlock
			setPeerBlockedMeta(uid, wantBlock)
			if groups != nil && groups.store != nil {
				groups.store.SetBlocked("u"+uid, wantBlock)
			}
			if wantBlock {
				notice("Đã chặn tin nhắn từ Official Account")
			} else {
				notice("Đã bỏ chặn Official Account")
			}
			return
		}
		baseCtx := online.ctx
		if baseCtx == nil {
			baseCtx = context.Background()
		}
		ctx, cancel := context.WithTimeout(baseCtx, 12*time.Second)
		ch := make(chan oaSocialResult, 1)
		d.oaDone, d.oaCancel = ch, cancel
		c := online.c
		go func() {
			defer cancel()
			var err error
			if wantBlock {
				err = c.Profile.BlockOA(ctx, uid)
			} else {
				err = c.Profile.UnblockOA(ctx, uid)
			}
			ch <- oaSocialResult{action: "oaBlock", blocked: wantBlock, err: err}
			wakeUI()
		}()
	})
}

// openShareContactPicker opens a conversation recipient picker pre-bound with
// contactUID so sharing a peer's contact card sends it to the chosen recipient
// rather than back into the peer's own chat.
func openShareContactPicker(contactUID model.ID, contactName string, sourceSlot int) {
	if groups == nil || (local == nil && online == nil) || social != nil {
		return
	}
	cleanContact := socialStripUserID(contactUID)
	if strings.TrimSpace(contactName) == "" {
		contactName = "Liên hệ"
	}
	d := &socialDialog{
		mode:           "shareContact",
		slot:           sourceSlot,
		field:          "search",
		shareContactID: cleanContact,
		shareContactNm: contactName,
		picked:         map[model.ID]bool{},
		editGender:     -1,
		avatarSelected: -1,
	}
	for i, r := range groups.rows {
		if r.Left || isCloudThreadSlot(i) || isCloudThread(r.ID) || isThreadOARow(r) {
			continue
		}
		if r.Direct {
			if i == sourceSlot || (cleanContact != "" && socialStripUserID(r.ID) == cleanContact) {
				continue
			}
			if live && !r.Friend {
				continue
			}
		}
		name := r.Name
		if i < len(people) && people[i].name != "" {
			name = people[i].name
		}
		if r.Direct && live {
			name = contactAliases.resolveName(normalizeUserID(r.ID), name)
		}
		role := ""
		if !r.Direct {
			role = "Nhóm"
			if r.IsCommunity || isCommunityThread(r.ID) {
				role = "Cộng đồng"
			}
		}
		d.choices = append(d.choices, personChoice{id: r.ID, slot: i, name: name, avatar: r.Avatar, role: role})
	}
	slices.SortStableFunc(d.choices, func(a, b personChoice) int { return strings.Compare(a.name, b.name) })
	closeMenu()
	social = d
	d.filter()
}

func (d *socialDialog) loadSharedPhotos(slot int, threadID model.ID) {
	d.sharedPhotos = nil
	add := func(m inbox.Message) {
		if len(d.sharedPhotos) >= 4 || m.Recalled {
			return
		}
		thumb := strings.TrimSpace(m.Thumb)
		if thumb == "" {
			return
		}
		d.sharedPhotos = append(d.sharedPhotos, sharedPhotoThumb{
			Thumb:   thumb,
			Full:    thumb,
			Caption: m.Text,
		})
	}
	if groups != nil && slot >= 0 && slot == selected {
		for i := len(groups.page) - 1; i >= 0 && len(d.sharedPhotos) < 4; i-- {
			add(groups.page[i])
		}
	}
	if len(d.sharedPhotos) < 4 && online != nil && online.archive != nil && !threadID.IsEmpty() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		list, err := online.archive.page(ctx, threadID, inbox.Message{})
		cancel()
		if err == nil {
			for i := len(list) - 1; i >= 0 && len(d.sharedPhotos) < 4; i-- {
				add(list[i])
			}
		}
	}
}

func openProfileByUser(u *model.UserProfile, backMode string) {
	if u == nil || u.UID.IsEmpty() || u.UID == "0" {
		return
	}
	uid := socialStripUserID(u.UID)
	isSelf := online != nil && online.c != nil && uid == online.c.SelfID()
	slot := -1
	if groups != nil {
		for i, r := range groups.rows {
			if r.Direct && socialStripUserID(r.ID) == uid {
				slot = i
				break
			}
		}
	}
	d := social
	if d == nil {
		closeMenu()
		d = &socialDialog{picked: map[model.ID]bool{}, editGender: -1, avatarSelected: -1}
		social = d
	}
	d.backMode = backMode
	d.mode = "profile"
	d.slot = slot
	d.target = uid
	d.targetName = profileLabel(u)
	d.profileSelf = isSelf
	d.profile = profileFromUser(u, isSelf)
	d.profileLoaded = true
	d.profileScroll = 0
	d.profileErr = ""
	d.msg = ""
	d.mutualGroups = nil
	d.mutualLoaded = false
	d.mutualErr = ""
	d.hasIncomingReq = false
	d.incomingReqMsg = ""
	if online != nil && online.friendRequests != nil && !isSelf {
		if msg, ok := online.friendRequests[uid]; ok {
			d.hasIncomingReq = true
			d.incomingReqMsg = strings.TrimSpace(msg)
		}
	}
	var threadID model.ID
	if slot >= 0 && groups != nil && slot < len(groups.rows) {
		threadID = groups.rows[slot].ID
	} else if !isSelf && socialNumericID(uid) {
		threadID = "u" + uid
	}
	d.loadSharedPhotos(slot, threadID)
	if online != nil && online.c != nil && !isSelf && socialNumericID(uid) {
		d.run(socialTask{action: "peerProfile", target: uid})
	}
}

func openAvatarHistoryModal() {
	if groups == nil || local == nil && online == nil || social != nil {
		return
	}
	closeMenu()
	d := &socialDialog{
		mode:           "avatarHistory",
		slot:           -1,
		profileSelf:    true,
		picked:         map[model.ID]bool{},
		editGender:     -1,
		avatarSelected: -1,
	}
	if local != nil {
		d.profile = sampleSelfProfile()
	} else {
		d.profile = &profileRecord{DisplayName: profileName, Avatar: sanitizeProfileURL(profileAvatar), IsSelf: true}
	}
	social = d
	d.enterAvatarHistory(0)
}

func openMutualGroupsModal(slot int) {
	if groups == nil || local == nil && online == nil || social != nil {
		return
	}
	if slot < 0 || slot >= len(groups.rows) || slot >= len(people) || !groups.rows[slot].Direct {
		return
	}
	r := groups.rows[slot]
	uid := socialStripUserID(r.ID)
	if live && (!socialNumericID(uid) || online != nil && online.c != nil && uid == online.c.SelfID()) {
		return
	}
	closeMenu()
	d := &socialDialog{
		mode:           "mutualGroups",
		slot:           slot,
		target:         uid,
		targetName:     people[slot].name,
		picked:         map[model.ID]bool{},
		editGender:     -1,
		avatarSelected: -1,
		profile: &profileRecord{
			UID:         uid,
			DisplayName: people[slot].name,
			ZaloName:    people[slot].name,
			Avatar:      sanitizeProfileURL(r.Avatar),
			IsFriend:    !live || r.Friend,
		},
	}
	social = d
	d.enterMutualGroups()
}

func openMultiInviteModal(slot int) {
	if groups == nil || local == nil && online == nil || social != nil {
		return
	}
	if slot < 0 || slot >= len(groups.rows) || !groups.rows[slot].Direct {
		return
	}
	r := groups.rows[slot]
	uid := socialStripUserID(r.ID)
	if live && (!socialNumericID(uid) || online != nil && online.c != nil && uid == online.c.SelfID()) {
		return
	}
	closeMenu()
	d := &socialDialog{
		mode:           "multiInvite",
		slot:           slot,
		target:         uid,
		targetName:     people[slot].name,
		picked:         map[model.ID]bool{},
		editGender:     -1,
		avatarSelected: -1,
		profile: &profileRecord{
			UID:         uid,
			DisplayName: people[slot].name,
			Avatar:      sanitizeProfileURL(r.Avatar),
			IsFriend:    !live || r.Friend,
		},
	}
	social = d
	d.enterMultiInvite()
}

func (d *socialDialog) loadSampleMutualGroups(slot int) {
	d.mutualGroups = nil
	d.mutualErr = ""
	d.mutualLoaded = true
	if local == nil || local.DB == nil || slot < 0 {
		return
	}
	for _, gidSlot := range local.commonGroups(slot) {
		if gidSlot < 0 || gidSlot >= len(groups.rows) || gidSlot >= len(people) {
			continue
		}
		if groups.rows[gidSlot].Direct {
			continue
		}
		d.mutualGroups = append(d.mutualGroups, mutualGroupItem{
			GroupID:     model.ID(strconv.Itoa(gidSlot)),
			Name:        people[gidSlot].name,
			MemberCount: people[gidSlot].count,
			Slot:        gidSlot,
		})
	}
}

func (d *socialDialog) enterEditProfile() {
	if !d.profileSelf {
		return
	}
	if d.profile == nil {
		if local != nil {
			d.profile = sampleSelfProfile()
		} else {
			d.profile = &profileRecord{DisplayName: profileName, IsSelf: true}
		}
	}
	name := d.profile.DisplayName
	if name == "" {
		name = d.profile.ZaloName
	}
	gender := -1
	if d.profile.GenderSet && (d.profile.Gender == 0 || d.profile.Gender == 1) {
		gender = d.profile.Gender
	}
	d.backMode = "profile"
	d.mode = "editProfile"
	d.field = "editName"
	d.editName = name
	d.editDOB = d.profile.DOBDisplay
	d.syncDOBPartsFromString()
	d.dobMenu = ""
	d.dobMenuScroll = 0
	d.editGender = gender
	d.editOrigName = name
	d.editOrigDOB = d.profile.DOBDisplay
	d.editOrigGender = gender
	d.editNameErr = ""
	d.editDOBErr = ""
	d.msg = ""
}

func profileDaysInMonth(year, month int) int {
	if month < 1 || month > 12 {
		return 31
	}
	if year < 1900 {
		year = 2000
	}
	return time.Date(year, time.Month(month+1), 0, 0, 0, 0, 0, time.UTC).Day()
}

func (d *socialDialog) syncDOBPartsFromString() {
	parts := strings.Split(strings.TrimSpace(d.editDOB), "/")
	if len(parts) == 3 {
		day, e1 := strconv.Atoi(strings.TrimSpace(parts[0]))
		mon, e2 := strconv.Atoi(strings.TrimSpace(parts[1]))
		yr, e3 := strconv.Atoi(strings.TrimSpace(parts[2]))
		if e1 == nil && e2 == nil && e3 == nil && day >= 1 && day <= 31 && mon >= 1 && mon <= 12 && yr >= 1900 && yr <= 2100 {
			d.editDay, d.editMonth, d.editYear = day, mon, yr
			return
		}
	}
	// Fallback default valid DOB parts
	if d.editDay <= 0 {
		d.editDay = 1
	}
	if d.editMonth <= 0 {
		d.editMonth = 1
	}
	if d.editYear <= 0 {
		d.editYear = 2000
	}
}

func (d *socialDialog) setEditDOBPart(day, month, year int) {
	if year < 1900 {
		year = 2000
	}
	if month < 1 {
		month = 1
	} else if month > 12 {
		month = 12
	}
	maxDay := profileDaysInMonth(year, month)
	if day < 1 {
		day = 1
	} else if day > maxDay {
		day = maxDay
	}
	d.editDay, d.editMonth, d.editYear = day, month, year
	d.editDOB = fmt.Sprintf("%02d/%02d/%04d", day, month, year)
	d.editDOBErr = ""
	d.msg = ""
}

func (d *socialDialog) profileEditDirty() bool {
	return strings.TrimSpace(d.editName) != strings.TrimSpace(d.editOrigName) ||
		strings.TrimSpace(d.editDOB) != strings.TrimSpace(d.editOrigDOB) ||
		d.editGender != d.editOrigGender
}

func (d *socialDialog) cancelEditProfile() {
	if d.done != nil {
		return
	}
	if d.profileEditDirty() {
		confirm("Hủy thay đổi?", "Các thay đổi thông tin cá nhân chưa được lưu sẽ bị mất.", func() {
			d.goBack()
		})
		return
	}
	d.goBack()
}

func (d *socialDialog) submitEditProfile() {
	if d.done != nil || modalTitle != "" {
		return
	}
	req, nameErr, dobErr, genErr := validateProfileEdit(profileEditReq{
		Name:   d.editName,
		DOB:    d.editDOB,
		Gender: d.editGender,
	}, time.Now())
	d.editNameErr = nameErr
	d.editDOBErr = dobErr
	d.msg = genErr
	if nameErr != "" || dobErr != "" || genErr != "" {
		return
	}
	_, dobDisplay, _ := parseProfileDOB(req.DOB, 0, time.Now())
	genderLabel := "Nam"
	if req.Gender == 1 {
		genderLabel = "Nữ"
	}
	confirm("Cập nhật thông tin tài khoản?", req.Name+"\n"+dobDisplay+" · "+genderLabel, func() {
		if local != nil {
			local.savePref("sample-account", req.Name)
			local.savePref("sample-dob", dobDisplay)
			local.savePref("sample-gender", strconv.Itoa(req.Gender))
			groups.summary = "Zalo - " + req.Name
			if d.profile != nil {
				d.profile.DisplayName = req.Name
				d.profile.ZaloName = req.Name
				d.profile.DOBISO = req.DOB
				d.profile.DOBDisplay = dobDisplay
				d.profile.Gender = req.Gender
				d.profile.GenderSet = true
			}
			d.editOrigName = req.Name
			d.editOrigDOB = dobDisplay
			d.editOrigGender = req.Gender
			d.goBack()
			notice("Cập nhật thông tin thành công")
			return
		}
		d.run(socialTask{
			action:      "updateProfile",
			profileEdit: profileEditReq{Name: req.Name, DOB: req.DOB, Gender: req.Gender},
		})
	})
}

func (d *socialDialog) enterEditStatus() {
	if !d.profileSelf {
		return
	}
	d.backMode = "profile"
	d.mode = "editStatus"
	d.field = "note"
	d.note = ""
	if d.profile != nil {
		d.note = d.profile.Status
	}
	d.msg = ""
}

func (d *socialDialog) enterEditAlias() {
	if d.profileSelf || d.profile == nil {
		return
	}
	d.backMode = "profile"
	d.mode = "editAlias"
	d.field = "name"
	d.title = d.profile.Alias
	if d.title == "" {
		d.title = d.profile.bestName()
	}
	d.msg = ""
}

func (d *socialDialog) enterAvatarHistory(page int) {
	if d.mode == "profile" {
		d.backMode = "profile"
	}
	d.mode = "avatarHistory"
	d.avatarPage = max(0, page)
	d.avatarSelected = -1
	d.avatarScroll = 0
	d.avatarErr = ""
	d.msg = ""
	if local != nil {
		d.avatars = []avatarHistoryItem{
			{PhotoID: "sample-ava-1", ThumbURL: "sample:14", FullURL: "sample:14"},
			{PhotoID: "sample-ava-2", ThumbURL: "sample:5", FullURL: "sample:5"},
			{PhotoID: "sample-ava-3", ThumbURL: "sample:8", FullURL: "sample:8"},
			{PhotoID: "sample-ava-4", ThumbURL: "sample:11", FullURL: "sample:11"},
		}
		d.avatarLoaded = true
		d.avatarHasMore = false
		return
	}
	d.avatarLoaded = false
	d.avatars = nil
	d.run(socialTask{action: "listAvatars", page: d.avatarPage, count: 30})
}

func (d *socialDialog) selectAvatar(idx int) {
	if d.done != nil || idx < 0 || idx >= len(d.avatars) {
		return
	}
	d.avatarSelected = idx
	d.msg = ""
}

func (d *socialDialog) reuseSelectedAvatar() {
	if d.done != nil || modalTitle != "" {
		return
	}
	if d.avatarSelected < 0 || d.avatarSelected >= len(d.avatars) {
		d.msg = "Chọn ảnh đại diện bạn muốn dùng lại"
		return
	}
	item := d.avatars[d.avatarSelected]
	postSocial := 0
	if d.avatarPostFeed {
		postSocial = 1
	}
	confirm("Đặt lại ảnh đại diện", "Sử dụng ảnh đã chọn làm ảnh đại diện tài khoản?", func() {
		if local != nil {
			if d.profile != nil {
				d.profile.Avatar = item.FullURL
			}
			d.goBack()
			notice("Đổi ảnh đại diện thành công")
			return
		}
		d.run(socialTask{action: "reuseAvatar", photoID: item.PhotoID, postSocial: postSocial})
	})
}

func (d *socialDialog) deleteAvatarAt(idx int) {
	if d.done != nil || modalTitle != "" || idx < 0 || idx >= len(d.avatars) {
		return
	}
	item := d.avatars[idx]
	confirm("Xóa ảnh đại diện?", "Ảnh này sẽ bị xóa khỏi danh sách ảnh đại diện cũ trên tài khoản.", func() {
		if local != nil {
			d.avatars = slices.Delete(d.avatars, idx, idx+1)
			if d.avatarSelected == idx {
				d.avatarSelected = -1
			} else if d.avatarSelected > idx {
				d.avatarSelected--
			}
			notice("Đã xóa ảnh đại diện")
			return
		}
		d.run(socialTask{action: "deleteAvatar", photoID: item.PhotoID})
	})
}

func (d *socialDialog) uploadNewAvatar() {
	if d.done != nil || modalTitle != "" {
		return
	}
	if online == nil || online.c == nil {
		d.msg = "Cần kết nối tài khoản để tải ảnh lên"
		return
	}
	path, err := chooseFile(true)
	if err != nil {
		d.msg = "Không mở được hộp chọn ảnh"
		return
	}
	if path == "" {
		return
	}
	att, err := inspectAttachment(path, true)
	if err != nil {
		d.msg = "Chọn ảnh JPEG/PNG tối đa 8 MiB"
		return
	}
	raw, rerr := att.read()
	if rerr != nil {
		d.msg = "Không đọc được tệp ảnh"
		return
	}
	d.cropBytes = raw
	d.cropName = att.info.Name()
	d.cropZoom = 1.0
	d.backMode = "avatarHistory"
	d.mode = "avatarCrop"
	d.msg = ""
}

func (d *socialDialog) confirmAvatarCropUpload() {
	if d.done != nil || len(d.cropBytes) == 0 {
		return
	}
	name, raw := d.cropName, d.cropBytes
	d.cropBytes = nil
	d.cropName = ""
	d.mode = "avatarHistory"
	d.backMode = "profile"
	d.run(socialTask{action: "uploadAvatar", fileName: name, uploadBytes: raw})
}

func (d *socialDialog) syncMutualChoices() {
	d.choices = d.choices[:0]
	for _, g := range d.mutualGroups {
		role := ""
		if g.MemberCount > 0 {
			role = fmt.Sprintf("%d thành viên", g.MemberCount)
		}
		d.choices = append(d.choices, personChoice{
			id:     g.GroupID,
			slot:   g.Slot,
			name:   g.Name,
			avatar: g.Avatar,
			role:   role,
		})
	}
	d.filter()
}

func (d *socialDialog) enterMutualGroups() {
	if d.mode == "profile" {
		d.backMode = "profile"
	}
	d.mode = "mutualGroups"
	d.field = "search"
	d.query = ""
	d.msg = ""
	if local != nil {
		d.loadSampleMutualGroups(d.slot)
		d.syncMutualChoices()
		return
	}
	if d.mutualLoaded && d.mutualErr == "" {
		d.mutualGroups = hydrateMutualGroupMetadata(d.mutualGroups, groups.rows, people)
		d.syncMutualChoices()
		return
	}
	uid := d.target
	if d.profile != nil && !d.profile.UID.IsEmpty() {
		uid = socialStripUserID(d.profile.UID)
	}
	d.mutualLoaded = false
	d.mutualErr = ""
	d.choices = nil
	d.filter()
	d.run(socialTask{action: "mutualGroups", target: uid})
}

func (d *socialDialog) openMutualGroup(item mutualGroupItem) {
	if local != nil {
		if item.Slot >= 0 && item.Slot < len(groups.rows) && !groups.rows[item.Slot].Direct {
			d.close()
			focusConversation(item.Slot)
		} else {
			d.msg = "Không tìm thấy nhóm chung này"
		}
		return
	}
	gid, ok := socialStripGroupID(item.GroupID.String())
	if !ok {
		d.msg = "Mã nhóm không hợp lệ"
		return
	}
	d.close()
	for i, r := range groups.rows {
		if r.Direct {
			continue // Strictly skip direct conversations to avoid UID/groupId confusion.
		}
		if rowGID, ok := socialStripGroupID(r.ID.String()); ok && rowGID == gid {
			focusConversation(i)
			return
		}
	}
	showConversation(gid, item.Name, item.MemberCount, item.Avatar)
}

func (d *socialDialog) enterMultiInvite() {
	if d.profile != nil && d.profile.IsBlocked {
		d.msg = "Cần bỏ chặn để thêm vào nhiều nhóm khác"
		return
	}
	if live && d.profile != nil && !d.profile.IsFriend {
		d.msg = "Cần kết bạn để thêm vào nhiều nhóm khác"
		return
	}
	if d.mode == "profile" {
		d.backMode = "profile"
	}
	peerUID := socialStripUserID(d.target)
	peerName := d.targetName
	if d.profile != nil {
		if !d.profile.UID.IsEmpty() {
			peerUID = socialStripUserID(d.profile.UID)
		}
		peerName = d.profile.bestName()
	}
	d.mode = "multiInvite"
	d.field = "search"
	d.query = ""
	d.msg = ""
	d.inviteTargetID = peerUID
	d.inviteTargetNm = peerName
	d.picked = map[model.ID]bool{}
	d.choices = nil
	d.inviteResults = nil
	d.inviteRetrying = false

	alreadyIn := make(map[model.ID]bool, len(d.mutualGroups))
	for _, g := range d.mutualGroups {
		alreadyIn[g.GroupID] = true
	}
	for i, r := range groups.rows {
		if r.Direct || r.Left || hiddenChat(r.ID) {
			continue
		}
		gid, ok := socialStripGroupID(r.ID.String())
		if !ok {
			if local != nil {
				gid = model.ID(strconv.Itoa(i))
			} else {
				continue
			}
		}
		if alreadyIn[gid] {
			continue
		}
		role := ""
		if i < len(people) && people[i].count > 0 {
			role = fmt.Sprintf("%d thành viên", people[i].count)
		}
		d.choices = append(d.choices, personChoice{
			id:     gid,
			slot:   i,
			name:   people[i].name,
			avatar: r.Avatar,
			role:   role,
		})
	}
	slices.SortStableFunc(d.choices, func(a, b personChoice) int { return strings.Compare(a.name, b.name) })
	d.filter()
}

func (d *socialDialog) retryMultiInvite() {
	if d.done != nil || modalTitle != "" || d.mode != "multiInviteResult" {
		return
	}
	var retryGroups []personChoice
	var names []string
	for _, e := range d.inviteResults {
		if e.Status == inviteFailed || e.Status == inviteUnconfirmed {
			retryGroups = append(retryGroups, personChoice{id: e.GroupID, name: e.GroupName})
			names = append(names, e.GroupName)
		}
	}
	if len(retryGroups) == 0 {
		return
	}
	confirm("Thử mời lại vào nhóm", fmt.Sprintf("Mời lại %s vào %d nhóm?\n%s", d.inviteTargetNm, len(retryGroups), strings.Join(names, ", ")), func() {
		d.inviteRetrying = true
		d.run(socialTask{action: "multiInvite", target: d.inviteTargetID, groups: retryGroups})
	})
}

func (d *socialDialog) goBack() {
	if d.done != nil && !socialReadOnlyAction(d.job.action) {
		return
	}
	if d.cancel != nil {
		d.cancel()
		d.done = nil
		d.cancel = nil
	}
	d.msg = ""
	switch d.backMode {
	case "profile":
		d.mode = "profile"
		d.backMode = ""
		d.field = ""
		d.dobMenu = ""
	case "avatarHistory":
		d.mode = "avatarHistory"
		d.backMode = "profile"
		d.cropBytes = nil
		d.cropName = ""
	case "members":
		d.mode = "members"
		d.backMode = ""
		d.field = "search"
	case "lookup":
		d.mode = "lookup"
		d.backMode = ""
		d.field = "note"
	default:
		d.close()
	}
}

func socialReadOnlyAction(action string) bool {
	switch action {
	case "lookup", "members", "selfProfile", "peerProfile", "listAvatars", "mutualGroups":
		return true
	default:
		return false
	}
}

func (d *socialDialog) setMembers(list []personChoice) {
	if d.mode == "members" {
		d.choices = list
	} else {
		joined := make(map[model.ID]bool, len(list))
		for _, p := range list {
			joined[p.id] = true
		}
		d.choices = slices.DeleteFunc(d.choices, func(p personChoice) bool { return joined[p.id] })
	}
	d.filter()
}
func (d *socialDialog) filter() {
	raw := strings.TrimSpace(d.query)
	qLower := strings.ToLower(raw)
	qFold := searchFold(raw)
	d.filtered = d.filtered[:0]
	for i, p := range d.choices {
		if qLower == "" || strings.Contains(strings.ToLower(p.name), qLower) || (qFold != "" && strings.Contains(searchFold(p.name), qFold)) {
			d.filtered = append(d.filtered, i)
		}
	}
	d.offset, d.cursor = 0, 0
}
func (d *socialDialog) run(job socialTask) {
	if d.done != nil || online == nil || online.c == nil {
		return
	}
	d.job = job
	if job.action == "lookup" {
		d.person = nil
	}
	ctx, cancel := context.WithTimeout(online.ctx, 18*time.Second)
	done := make(chan socialResult, 1)
	d.done, d.cancel, d.msg = done, cancel, ""
	c := online.c
	online.wg.Go(func() { defer cancel(); done <- runSocial(ctx, c, job) })
}
func (d *socialDialog) close() {
	if d.done != nil && !socialReadOnlyAction(d.job.action) {
		return
	}
	if d.cancel != nil {
		d.cancel()
	}
	if d.oaCancel != nil {
		d.oaCancel()
	}
	if d.stopProfiles != nil {
		d.stopProfiles()
	}
	if social == d {
		social = nil
	}
}
func (d *socialDialog) poll() bool {
	if d.oaDone != nil {
		select {
		case res := <-d.oaDone:
			d.oaDone = nil
			d.oaCancel = nil
			d.handleOAResult(res)
			return true
		default:
		}
	}
	if d.mode == "members" && d.done == nil && online != nil && online.c != nil {
		return d.pollProfiles()
	}
	select {
	case res := <-d.done:
		d.done = nil
		d.cancel = nil
		if res.err != nil {
			d.handleError(res)
			return true
		}
		d.handleSuccess(res)
		return true
	default:
		return false
	}
}

func (d *socialDialog) handleOAResult(res oaSocialResult) {
	switch res.action {
	case "oaInfo":
		d.profileLoaded = true
		if res.err != nil {
			d.profileErr = friendlyErrorVN(res.err, "Không tải được thông tin Official Account.")
			d.msg = d.profileErr
			return
		}
		d.profileErr = ""
		if res.oa != nil {
			d.oaProfile = res.oa
			d.oaVerified = d.oaVerified || res.oa.IsVerified()
			if d.profile == nil {
				d.profile = &profileRecord{UID: res.oa.UID}
			}
			if strings.TrimSpace(res.oa.DisplayName) != "" {
				d.profile.DisplayName = strings.TrimSpace(res.oa.DisplayName)
			}
			if strings.TrimSpace(res.oa.ZaloName) != "" {
				d.profile.ZaloName = strings.TrimSpace(res.oa.ZaloName)
			}
			if av := sanitizeProfileURL(res.oa.Avatar); av != "" {
				d.profile.Avatar = av
			}
			if cv := sanitizeProfileURL(res.oa.Cover); cv != "" {
				d.profile.Cover = cv
			}
			if res.oa.OAStatus != nil {
				d.profile.IsBlocked = res.oa.IsBlocked()
			}
			d.profile.IsFriend = false
		}
	case "oaBlock":
		if res.err != nil {
			d.msg = friendlyErrorVN(res.err, "Không thể cập nhật trạng thái chặn Official Account.")
			return
		}
		if d.profile != nil {
			d.profile.IsBlocked = res.blocked
			uid := socialStripUserID(d.profile.UID)
			setPeerBlockedMeta(uid, res.blocked)
			if groups != nil && groups.store != nil {
				groups.store.SetBlocked("u"+uid, res.blocked)
			}
		}
		if res.blocked {
			notice("Đã chặn tin nhắn từ Official Account")
		} else {
			notice("Đã bỏ chặn Official Account")
		}
	}
}

func (d *socialDialog) handleError(res socialResult) {
	switch res.action {
	case "lookup":
		d.msg = "Không tìm thấy tài khoản. Kiểm tra lại thông tin."
	case "members":
		d.choices = nil
		d.filter()
		d.msg = "Không tải được danh sách thành viên."
	case "selfProfile", "peerProfile":
		d.profileLoaded = true
		d.profileErr = "Không tải được thông tin tài khoản."
		if res.errDetail != "" {
			d.profileErr = res.errDetail
		}
		d.msg = d.profileErr
	case "updateProfile":
		d.msg = "Cập nhật thông tin thất bại. Vui lòng thử lại."
		if res.errDetail != "" {
			d.msg = res.errDetail
		}
	case "updateStatus":
		d.msg = "Không cập nhật được Bio. Vui lòng thử lại."
		if res.errDetail != "" {
			d.msg = res.errDetail
		}
	case "updateAlias":
		d.msg = "Không cập nhật được tên gợi nhớ. Vui lòng thử lại."
		if res.errDetail != "" {
			d.msg = res.errDetail
		}
	case "listAvatars":
		d.avatarLoaded = true
		d.avatarErr = "Không tải được danh sách ảnh đại diện cũ."
		if res.errDetail != "" {
			d.avatarErr = res.errDetail
		}
		d.msg = d.avatarErr
	case "reuseAvatar":
		d.msg = "Không thể đặt lại ảnh đại diện. Vui lòng thử lại."
		if res.errDetail != "" {
			d.msg = res.errDetail
		}
	case "deleteAvatar":
		d.msg = "Xóa ảnh không thành công. Vui lòng thử lại sau."
		if res.errDetail != "" {
			d.msg = res.errDetail
		}
	case "uploadAvatar":
		d.msg = "Tải ảnh đại diện thất bại. Vui lòng thử lại."
		if res.errDetail != "" {
			d.msg = res.errDetail
		}
	case "mutualGroups":
		d.mutualLoaded = true
		d.mutualErr = "Không tải được danh sách nhóm chung."
		if res.errDetail != "" {
			d.mutualErr = res.errDetail
		}
		d.msg = d.mutualErr
	case "multiInvite":
		// Server did not ACK: mark EVERY attempted group as unconfirmed — never report confirmed!
		unconfirmed := make([]multiInviteEntry, 0, len(d.job.groups))
		for _, g := range d.job.groups {
			gid, _ := socialStripGroupID(g.id.String())
			if gid == "" {
				gid = g.id
			}
			unconfirmed = append(unconfirmed, multiInviteEntry{
				GroupID:   gid,
				GroupName: g.name,
				Status:    inviteUnconfirmed,
				Detail:    "Chưa xác nhận từ máy chủ",
			})
		}
		if d.inviteRetrying && len(d.inviteResults) > 0 {
			d.mergeInviteResults(unconfirmed)
		} else {
			d.inviteResults = unconfirmed
		}
		d.inviteRetrying = false
		d.mode = "multiInviteResult"
		d.offset, d.cursor = 0, 0
		d.msg = "Chưa xác nhận được kết quả từ máy chủ. Kiểm tra lại trước khi thử tiếp."
		if res.errDetail != "" {
			d.msg = res.errDetail
		}
	default:
		d.msg = "Chưa xác nhận được kết quả. Kiểm tra lại trước khi thử tiếp."
		if res.errDetail != "" {
			d.msg = res.errDetail
		}
	}
}

func (d *socialDialog) mergeInviteResults(updated []multiInviteEntry) {
	byID := make(map[model.ID]multiInviteEntry, len(updated))
	for _, e := range updated {
		byID[e.GroupID] = e
	}
	for i, cur := range d.inviteResults {
		if next, ok := byID[cur.GroupID]; ok {
			d.inviteResults[i] = next
		}
	}
}

func syncSelfProfileAvatar(name, newAvatar string) {
	if name != "" {
		profileName = name
	}
	if newAvatar != "" {
		profileAvatar = newAvatar
	}
	if photos != nil && photos.account != nil {
		select {
		case photos.account <- profile{name: profileName, avatar: profileAvatar}:
		default:
		}
	}
}

func (d *socialDialog) handleSuccess(res socialResult) {
	switch res.action {
	case "lookup":
		d.person = res.person
		d.field = "note"
	case "members":
		d.setMembers(groupRoster(res.group, d.choices))
		if res.group.TotalMember > 0 && groups != nil && groups.store != nil {
			groups.store.DescribeWithAvatar(d.target, res.group.Name, res.group.TotalMember, res.group.Avatar)
		}
	case "selfProfile":
		d.profileLoaded = true
		d.profileErr = ""
		if res.profile != nil {
			d.profile = res.profile
			syncSelfProfileAvatar(res.profile.bestName(), res.profile.Avatar)
			if d.mode == "editProfile" && !d.profileEditDirty() {
				name := res.profile.DisplayName
				if name == "" {
					name = res.profile.ZaloName
				}
				gender := -1
				if res.profile.GenderSet && (res.profile.Gender == 0 || res.profile.Gender == 1) {
					gender = res.profile.Gender
				}
				d.editName, d.editOrigName = name, name
				d.editDOB, d.editOrigDOB = res.profile.DOBDisplay, res.profile.DOBDisplay
				d.editGender, d.editOrigGender = gender, gender
			}
		}
	case "peerProfile":
		d.profileLoaded = true
		d.profileErr = ""
		if res.profile != nil {
			if d.profile != nil && res.profile.Alias == "" && d.profile.Alias != "" {
				res.profile.Alias = d.profile.Alias
			}
			if d.slot >= 0 && d.slot < len(groups.rows) && groups.rows[d.slot].Friend {
				res.profile.IsFriend = true
			}
			d.profile = res.profile
		}
		if res.mutualErr != nil {
			d.mutualLoaded = true
			d.mutualErr = "Không tải được danh sách nhóm chung."
		} else {
			d.mutualLoaded = true
			d.mutualErr = ""
			if groups != nil {
				d.mutualGroups = hydrateMutualGroupMetadata(res.mutualGroups, groups.rows, people)
			} else {
				d.mutualGroups = res.mutualGroups
			}
		}
	case "updateProfile":
		req := d.job.profileEdit
		dobISO, dobDisp, _ := parseProfileDOB(req.DOB, 0, time.Now())
		if d.profile != nil {
			d.profile.DisplayName = req.Name
			d.profile.ZaloName = req.Name
			d.profile.DOBISO = dobISO
			d.profile.DOBDisplay = dobDisp
			d.profile.Gender = req.Gender
			d.profile.GenderSet = true
		}
		profileName = req.Name
		d.editOrigName = req.Name
		d.editOrigDOB = dobDisp
		d.editOrigGender = req.Gender
		d.editNameErr, d.editDOBErr, d.msg = "", "", ""
		notice("Cập nhật thông tin thành công")
		if d.backMode == "profile" {
			d.mode = "profile"
			d.backMode = ""
			d.field = ""
			d.run(socialTask{action: "selfProfile"})
		} else {
			d.close()
		}
	case "updateStatus":
		if d.profile != nil {
			d.profile.Status = d.job.note
		}
		notice("Đã cập nhật Bio")
		d.goBack()
	case "updateAlias":
		alias := strings.TrimSpace(d.job.name)
		if d.profile != nil {
			d.profile.Alias = alias
			if groups != nil && groups.store != nil && socialNumericID(d.profile.UID) {
				groups.store.Describe("u"+d.profile.UID, d.profile.bestName(), 0)
			}
		}
		if alias == "" {
			notice("Đã xóa tên gợi nhớ")
		} else {
			notice("Đã cập nhật tên gợi nhớ")
		}
		d.goBack()
	case "listAvatars":
		d.avatarLoaded = true
		d.avatarErr = ""
		d.avatars = res.avatars
		d.avatarHasMore = res.avatarsHasMore
		d.avatarSelected = -1
		d.avatarScroll = 0
	case "reuseAvatar":
		newURL := res.avatarURL
		if newURL == "" && d.avatarSelected >= 0 && d.avatarSelected < len(d.avatars) {
			newURL = d.avatars[d.avatarSelected].FullURL
		}
		if newURL != "" {
			syncSelfProfileAvatar("", newURL)
			if d.profile != nil {
				d.profile.Avatar = newURL
			}
		}
		notice("Đổi ảnh đại diện thành công")
		if d.backMode == "profile" {
			d.mode = "profile"
			d.backMode = ""
			d.field = ""
			d.run(socialTask{action: "selfProfile"})
		} else {
			d.enterAvatarHistory(d.avatarPage)
		}
	case "deleteAvatar":
		deletedID := d.job.photoID
		d.avatars = slices.DeleteFunc(d.avatars, func(a avatarHistoryItem) bool { return a.PhotoID == deletedID })
		d.avatarSelected = -1
		notice("Đã xóa ảnh đại diện")
		// Refresh authoritative list from server after deletion ACK.
		d.run(socialTask{action: "listAvatars", page: d.avatarPage, count: 30})
	case "uploadAvatar":
		if res.avatarURL != "" {
			syncSelfProfileAvatar("", res.avatarURL)
			if d.profile != nil {
				d.profile.Avatar = res.avatarURL
			}
		}
		notice("Đổi ảnh đại diện thành công")
		d.run(socialTask{action: "listAvatars", page: 0, count: 30})
	case "mutualGroups":
		d.mutualLoaded = true
		d.mutualErr = ""
		if groups != nil {
			d.mutualGroups = hydrateMutualGroupMetadata(res.mutualGroups, groups.rows, people)
		} else {
			d.mutualGroups = res.mutualGroups
		}
		if d.mode == "mutualGroups" {
			d.syncMutualChoices()
		}
	case "multiInvite":
		if d.inviteRetrying && len(d.inviteResults) > 0 {
			d.mergeInviteResults(res.inviteResults)
		} else {
			d.inviteResults = res.inviteResults
		}
		d.inviteRetrying = false
		d.mode = "multiInviteResult"
		d.offset, d.cursor = 0, 0
		okCount, failCount, unconfCount := multiInviteCounts(d.inviteResults)
		// Add explicitly confirmed groups into mutualGroups cache.
		existing := make(map[model.ID]bool, len(d.mutualGroups))
		for _, g := range d.mutualGroups {
			existing[g.GroupID] = true
		}
		for _, e := range d.inviteResults {
			if e.Status == inviteSucceeded && !existing[e.GroupID] {
				existing[e.GroupID] = true
				d.mutualGroups = append(d.mutualGroups, mutualGroupItem{GroupID: e.GroupID, Name: e.GroupName, Slot: -1})
			}
		}
		if groups != nil {
			d.mutualGroups = hydrateMutualGroupMetadata(d.mutualGroups, groups.rows, people)
		}
		if okCount > 0 && failCount == 0 && unconfCount == 0 {
			notice(fmt.Sprintf("Đã mời vào %d nhóm", okCount))
		} else if unconfCount > 0 {
			d.msg = fmt.Sprintf("Có %d nhóm chưa nhận được xác nhận từ máy chủ", unconfCount)
		}
	case "friend":
		if d.mode == "profile" && d.profile != nil {
			d.profile.RequestSent = true
			notice("Đã gửi lời mời kết bạn")
		} else {
			d.close()
			notice("Đã gửi lời mời kết bạn")
		}
	case "undoFriend":
		if d.profile != nil {
			d.profile.RequestSent = false
		}
		notice("Đã thu hồi lời mời kết bạn")
	case "block":
		if d.profile != nil {
			d.profile.IsBlocked = true
			d.profile.IsFriend = false
			if groups != nil && groups.store != nil {
				groups.store.RemoveFriend(d.profile.UID)
			}
		}
		notice("Đã chặn người dùng")
	case "unblock":
		if d.profile != nil {
			d.profile.IsBlocked = false
		}
		notice("Đã bỏ chặn người dùng")
	case "removeFriend":
		if d.profile != nil {
			d.profile.IsFriend = false
			d.profile.IsClose = false
			if groups != nil && groups.store != nil {
				groups.store.RemoveFriend(d.profile.UID)
			}
		}
		notice("Đã xóa khỏi danh sách bạn bè")
	case "closeFriend":
		if d.profile != nil {
			d.profile.IsClose = d.job.flag
		}
		if d.job.flag {
			notice("Đã thêm vào bạn thân")
		} else {
			notice("Đã bỏ khỏi bạn thân")
		}
	case "invite":
		d.close()
		notice("Đã gửi yêu cầu thêm thành viên")
		if online != nil && online.c != nil {
			id := d.target
			n, s := online, groups.store
			n.wg.Go(func() {
				ctx, stop := context.WithTimeout(n.ctx, 12*time.Second)
				defer stop()
				if info, e := n.c.Group.GetInfo(ctx, id); e == nil && info != nil {
					s.DescribeWithAvatar(id, info.Name, info.TotalMember, info.Avatar)
				}
			})
		}
	case "create":
		info := res.group
		name := info.Name
		if name == "" {
			name = d.job.name
		}
		d.close()
		showConversation(model.ID(info.GroupID.StripGroupPrefix()), name, info.TotalMember, info.Avatar)
		notice("Đã mở cuộc trò chuyện nhóm")
	case "rename":
		if groups != nil && groups.store != nil {
			groups.store.Describe(d.target, d.job.name, 0)
		}
		d.close()
		notice("Đã đổi tên nhóm")
	}
}

func showConversation(id model.ID, name string, count int, avatar string) {
	if groups == nil || groups.store == nil {
		return
	}
	if !strings.HasPrefix(id.String(), "u") {
		id = model.ID(id.StripGroupPrefix())
	}
	groups.store.DescribeWithAvatar(id, name, count, avatar)
	groups.refresh()
	for i, r := range groups.rows {
		if r.ID == id {
			focusConversation(i)
			return
		}
	}
	notice("Không thể mở hội thoại")
}
func focusConversation(i int) {
	if i < 0 || i >= len(groups.rows) {
		return
	}
	groups.other = groups.otherChat(groups.rows[i].ID)
	groups.label = ""
	contactsOnly, unread = false, false
	query = ""
	groups.filter()
	choose(i)
	offset = 0
	for j, slot := range groups.visible() {
		if slot == i {
			offset = max(0, (j+1)*rowH-(H-listY))
			break
		}
	}
	if panelOverlay() {
		infoOpen = false
	}
	focus = "draft"
}
func profileLabel(p *model.UserProfile) string {
	if p.DisplayName != "" {
		return p.DisplayName
	}
	if p.ZaloName != "" {
		return p.ZaloName
	}
	if p.Username != "" {
		return p.Username
	}
	return "Người dùng Zalo"
}
func (d *socialDialog) clearComposition() {
	d.preedit = ""
	d.preeditStart = 0
	d.preeditLen = 0
}

func (d *socialDialog) activeFieldPtr() (*string, int) {
	if d == nil || d.done != nil {
		return nil, 0
	}
	if d.mode == "profile" || d.mode == "avatarHistory" || d.mode == "avatarCrop" || d.mode == "multiInviteResult" {
		return nil, 0
	}
	limit := 120
	switch d.field {
	case "editName":
		return &d.editName, 60
	case "editDOB":
		return &d.editDOB, 10
	case "name":
		limit = 100
		if d.mode == "create" || d.mode == "rename" {
			limit = socialGroupMaxNameRunes
		} else if d.mode == "editAlias" {
			limit = 80
		}
		return &d.title, limit
	case "note":
		limit = 150
		if d.mode == "editStatus" {
			limit = 300
		}
		return &d.note, limit
	default:
		return &d.query, limit
	}
}

func (d *socialDialog) setField(f string) {
	if d.field != f {
		d.field = f
		d.allSelected = false
		d.clearComposition()
	}
}

func (d *socialDialog) setComposition(text string, start, length int) bool {
	ptr, _ := d.activeFieldPtr()
	if ptr == nil {
		return false
	}
	text = strings.NewReplacer("\n", " ", "\r", "", "\t", " ").Replace(text)
	if !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return false
	}
	if d.preedit == text && d.preeditStart == start && d.preeditLen == length {
		return false
	}
	d.preedit = text
	d.preeditStart = start
	d.preeditLen = length
	if text != "" {
		d.msg = ""
	}
	return true
}

func (d *socialDialog) clearActiveField() {
	ptr, _ := d.activeFieldPtr()
	if ptr == nil {
		return
	}
	d.clearComposition()
	d.allSelected = false
	*ptr = ""
	d.afterFieldEdit(ptr)
}

func (d *socialDialog) afterFieldEdit(ptr *string) {
	d.msg = ""
	if ptr == &d.editName {
		d.editNameErr = ""
	}
	if ptr == &d.editDOB {
		d.editDOBErr = ""
	}
	if ptr == &d.query {
		d.person = nil
		d.note = ""
		d.filter()
	}
}

func (d *socialDialog) input(s string, erase bool) {
	ptr, limit := d.activeFieldPtr()
	if ptr == nil {
		return
	}
	d.clearComposition()
	if erase {
		if d.allSelected {
			*ptr = ""
			d.allSelected = false
		} else {
			deleteLast(ptr)
		}
	} else {
		s = strings.NewReplacer("\n", " ", "\r", "", "\t", " ").Replace(s)
		if !utf8.ValidString(s) || strings.ContainsRune(s, 0) {
			return
		}
		if s == "" {
			return
		}
		base := *ptr
		if d.allSelected {
			base = ""
		}
		if utf8.RuneCountInString(base)+utf8.RuneCountInString(s) > limit {
			d.msg = fmt.Sprintf("Tối đa %d ký tự", limit)
			return
		}
		*ptr = base + s
		d.allSelected = false
	}
	d.afterFieldEdit(ptr)
}
func (d *socialDialog) selectAt(pos int) {
	if pos < 0 || pos >= len(d.filtered) || d.done != nil {
		return
	}
	p := d.choices[d.filtered[pos]]
	d.cursor = pos
	switch d.mode {
	case "mutualGroups":
		for _, g := range d.mutualGroups {
			if g.GroupID == p.id {
				d.openMutualGroup(g)
				return
			}
		}
		d.openMutualGroup(mutualGroupItem{GroupID: p.id, Name: p.name, Avatar: p.avatar, Slot: p.slot})
	case "members":
		if p.slot < 0 && local != nil {
			confirm("Thành viên nhóm", p.name, nil)
			return
		}
		if p.slot >= 0 {
			openProfileByUser(&model.UserProfile{
				UID:         p.id,
				DisplayName: p.name,
				ZaloName:    p.name,
				Avatar:      p.avatar,
			}, "members")
			return
		}
		if online != nil && online.c != nil && online.c.SelfID() != p.id {
			openProfileByUser(&model.UserProfile{
				UID:         p.id,
				DisplayName: p.name,
				ZaloName:    p.name,
				Avatar:      p.avatar,
			}, "members")
		}
	case "shareContact":
		destSlot, destID, destName := p.slot, p.id, p.name
		contactID, contactName := d.shareContactID, d.shareContactNm
		confirm("Chia sẻ danh thiếp", "Gửi danh thiếp của "+contactName+" tới "+destName+"?", func() {
			if groups == nil || destSlot < 0 || destSlot >= len(groups.rows) || groups.rows[destSlot].ID != destID {
				d.msg = "Hội thoại đích không còn khả dụng"
				return
			}
			destRow := groups.rows[destSlot]
			text := "[Danh thiếp] " + contactName
			if local != nil {
				oldDraft, oldReply := draft, replyTo
				ok := local.post(destSlot, text, "", -1)
				draft, replyTo = oldDraft, oldReply
				local.saveDraft()
				if ok {
					d.close()
					notice("Đã chia sẻ danh thiếp tới " + destName)
				}
			} else if online != nil && online.submit(operation{action: "contact", id: destRow.ID, direct: destRow.Direct, contact: contactID, text: text}) {
				d.close()
				notice("Đã chia sẻ danh thiếp tới " + destName)
			}
		})
	case "contact":
		slot, target, id, name := d.slot, d.target, p.id, p.name
		destination := d.targetName
		confirm("Gửi danh thiếp", "Gửi danh thiếp của "+name+" tới "+destination+"?", func() {
			if slot < 0 || slot >= len(groups.rows) || groups.rows[slot].ID != target {
				d.msg = "Hội thoại đã thay đổi"
				return
			}
			text := "[Danh thiếp] " + name
			if local != nil {
				oldDraft, oldReply := draft, replyTo
				ok := local.post(slot, text, "", -1)
				draft, replyTo = oldDraft, oldReply
				local.saveDraft()
				if ok {
					d.close()
				}
			} else if online != nil && online.submit(operation{action: "contact", id: target, direct: groups.rows[slot].Direct, contact: id, text: text}) {
				d.close()
			}
		})
	default:
		if d.picked[p.id] {
			delete(d.picked, p.id)
		} else {
			d.picked[p.id] = true
		}
		d.msg = ""
	}
}
func (d *socialDialog) commit() {
	if d.done != nil || modalTitle != "" {
		return
	}
	switch d.mode {
	case "editProfile":
		d.submitEditProfile()
		return
	case "editStatus":
		status := strings.TrimSpace(d.note)
		if utf8.RuneCountInString(status) > 300 {
			d.msg = "Bio tối đa 300 ký tự"
			return
		}
		detail := status
		if detail == "" {
			detail = "Xóa Bio hiện tại"
		}
		confirm("Cập nhật Bio?", detail, func() {
			if local != nil {
				local.savePref("sample-bio", status)
				if d.profile != nil {
					d.profile.Status = status
				}
				d.goBack()
				notice("Đã cập nhật Bio")
				return
			}
			d.run(socialTask{action: "updateStatus", note: status})
		})
		return
	case "editAlias":
		alias := strings.TrimSpace(d.title)
		if utf8.RuneCountInString(alias) > 80 {
			d.msg = "Tên gợi nhớ tối đa 80 ký tự"
			return
		}
		title, body := "Đặt tên gợi nhớ", d.profile.bestName()+" → "+alias
		if alias == "" {
			title, body = "Xóa tên gợi nhớ", "Khôi phục về tên gốc của "+d.profile.ZaloName+"?"
		}
		confirm(title, body, func() {
			if local != nil {
				if d.slot >= 0 && alias != "" {
					if local.exec("UPDATE threads SET name=? WHERE id=?", alias, d.slot) {
						local.reload()
					}
				}
				if d.profile != nil {
					d.profile.Alias = alias
				}
				d.goBack()
				notice("Đã cập nhật tên gợi nhớ")
				return
			}
			d.run(socialTask{action: "updateAlias", target: d.profile.UID, name: alias})
		})
		return
	case "avatarHistory":
		d.reuseSelectedAvatar()
		return
	case "mutualGroups":
		d.selectAt(d.cursor)
		return
	case "multiInvite":
		var selectedGroups []personChoice
		var names []string
		for _, p := range d.choices {
			if d.picked[p.id] {
				selectedGroups = append(selectedGroups, p)
				names = append(names, p.name)
			}
		}
		if len(selectedGroups) == 0 {
			d.msg = "Chọn ít nhất 1 nhóm để mời"
			return
		}
		confirm("Thêm vào nhóm", fmt.Sprintf("Mời %s vào %d nhóm?\n%s", d.inviteTargetNm, len(selectedGroups), strings.Join(names, ", ")), func() {
			if local != nil {
				var entries []multiInviteEntry
				for _, g := range selectedGroups {
					gidSlot, _ := strconv.Atoi(g.id.String())
					_, err := local.applySocial(socialTask{action: "invite", target: model.ID(strconv.Itoa(gidSlot)), members: []model.ID{model.ID(strconv.Itoa(d.slot))}})
					if err != nil {
						entries = append(entries, multiInviteEntry{GroupID: g.id, GroupName: g.name, Status: inviteFailed, Detail: "Không thể thêm vào nhóm mẫu"})
					} else {
						entries = append(entries, multiInviteEntry{GroupID: g.id, GroupName: g.name, Status: inviteSucceeded, Detail: "Đã mời vào nhóm"})
					}
				}
				local.reload()
				d.inviteResults = entries
				d.mode = "multiInviteResult"
				d.offset, d.cursor = 0, 0
				return
			}
			d.run(socialTask{action: "multiInvite", target: d.inviteTargetID, groups: selectedGroups})
		})
		return
	case "multiInviteResult":
		d.close()
		return
	case "profile":
		return
	}

	job := socialTask{action: d.mode, target: d.target, name: strings.TrimSpace(d.title)}
	var names []string
	for _, p := range d.choices {
		if d.picked[p.id] {
			job.members = append(job.members, p.id)
			names = append(names, p.name)
		}
	}
	var title, body string
	switch d.mode {
	case "members", "contact", "shareContact":
		d.selectAt(d.cursor)
		return
	case "lookup":
		if d.person == nil {
			job.name = strings.TrimSpace(d.query)
			if key, _ := lookupKey(job.name); key == "" {
				d.msg = "Nhập số điện thoại hoặc tên tài khoản"
				return
			}
			d.run(job)
			return
		}
		if d.person.IsFr != 0 {
			d.message()
			return
		}
		job.action, job.target, job.note = "friend", d.person.UID, strings.TrimSpace(d.note)
		title, body = "Gửi lời mời kết bạn", "Kết bạn với "+profileLabel(d.person)+"?\n"+job.note
	case "newSample":
		if job.name == "" {
			d.msg = "Vui lòng nhập tên"
			return
		}
		d.save(job)
		return
	case "rename":
		validName, nameErr := validateSocialGroupName(job.name)
		if nameErr != "" {
			d.msg = nameErr
			return
		}
		job.name = validName
		title, body = "Đổi tên nhóm", "Đổi tên nhóm “"+d.targetName+"” thành “"+job.name+"”?"
	case "create":
		if len(names) < 2 {
			d.msg = "Chọn ít nhất 2 người để tạo nhóm"
			return
		}
		job.customName = job.name != ""
		if job.customName {
			validName, nameErr := validateSocialGroupName(job.name)
			if nameErr != "" {
				d.msg = nameErr
				return
			}
			job.name = validName
		} else {
			job.name = sanitizeAutoGroupName(names)
		}
		title = "Tạo nhóm"
		body = fmt.Sprintf("Tạo nhóm “%s” với %d người?\n%s", job.name, len(names), strings.Join(names, ", "))
	case "invite":
		if len(names) == 0 {
			d.msg = "Chọn người bạn muốn thêm"
			return
		}
		title = "Thêm thành viên"
		body = fmt.Sprintf("Mời %d người vào nhóm “%s”?\n%s", len(names), d.targetName, strings.Join(names, ", "))
	default:
		return
	}
	confirm(title, body, func() { d.save(job) })
}

func (d *socialDialog) messagePeer() {
	if d.profile == nil || d.profileSelf {
		return
	}
	p := d.profile
	slot := d.slot
	d.close()
	if slot >= 0 && slot < len(groups.rows) && groups.rows[slot].Direct {
		focusConversation(slot)
		return
	}
	if groups != nil && groups.store != nil && socialNumericID(p.UID) {
		if p.IsFriend {
			groups.store.DescribeFriend(p.UID, p.bestName(), p.Avatar)
		}
		showConversation("u"+p.UID, p.bestName(), 0, p.Avatar)
	}
}

func (d *socialDialog) viewProfilePhoto(urlStr string) {
	if urlStr != "" && avatarURL(urlStr) {
		openPhoto(inbox.Message{Thumb: urlStr, Text: "[Hình ảnh]", Transient: true})
	}
}

func (d *socialDialog) toggleBlockPeer() {
	if d.profile == nil || d.profileSelf || d.done != nil {
		return
	}
	name := d.profile.bestName()
	if d.profile.IsBlocked {
		confirm("Bỏ chặn", "Bỏ chặn tin nhắn và cuộc gọi từ "+name+"?", func() {
			if local != nil {
				d.profile.IsBlocked = false
				notice("Đã bỏ chặn người dùng")
				return
			}
			d.run(socialTask{action: "unblock", target: d.profile.UID})
		})
	} else {
		confirm("Chặn tin nhắn và cuộc gọi", "Chặn "+name+" nhắn tin và gọi điện cho bạn?", func() {
			if local != nil {
				d.profile.IsBlocked = true
				d.profile.IsFriend = false
				notice("Đã chặn người dùng")
				return
			}
			d.run(socialTask{action: "block", target: d.profile.UID})
		})
	}
}

func (d *socialDialog) removeFriendPeer() {
	if d.profile == nil || d.profileSelf || !d.profile.IsFriend || d.done != nil {
		return
	}
	name := d.profile.bestName()
	confirm("Xóa khỏi danh sách bạn bè", "Xóa "+name+" khỏi danh sách bạn bè?", func() {
		if local != nil {
			d.profile.IsFriend = false
			notice("Đã xóa khỏi danh sách bạn bè")
			return
		}
		d.run(socialTask{action: "removeFriend", target: d.profile.UID})
	})
}

func (d *socialDialog) addOrUndoFriendPeer() {
	if d.profile == nil || d.profileSelf || d.profile.IsFriend || d.done != nil {
		return
	}
	name := d.profile.bestName()
	if d.profile.RequestSent {
		confirm("Hủy lời mời kết bạn", "Thu hồi lời mời kết bạn đã gửi tới "+name+"?", func() {
			if local != nil {
				d.profile.RequestSent = false
				notice("Đã thu hồi lời mời kết bạn")
				return
			}
			d.run(socialTask{action: "undoFriend", target: d.profile.UID})
		})
		return
	}
	confirm("Kết bạn", "Gửi lời mời kết bạn tới "+name+"?", func() {
		if local != nil {
			d.profile.RequestSent = true
			notice("Đã gửi lời mời kết bạn")
			return
		}
		d.run(socialTask{action: "friend", target: d.profile.UID, note: "Xin chào, mình kết bạn nhé!"})
	})
}

func (d *socialDialog) acceptIncomingFriendPeer() {
	if d.profile == nil || d.profileSelf || d.done != nil {
		return
	}
	uid := socialStripUserID(d.profile.UID)
	name := d.profile.bestName()
	avatarURLStr := d.profile.Avatar
	if local != nil || online == nil || online.c == nil {
		d.profile.IsFriend = true
		d.hasIncomingReq = false
		d.incomingReqMsg = ""
		if online != nil && online.friendRequests != nil {
			delete(online.friendRequests, uid)
		}
		if onFriendRealtimeChanged != nil {
			onFriendRealtimeChanged()
		}
		notice("Đã đồng ý lời mời kết bạn")
		return
	}
	c := online.c
	d.hasIncomingReq = false
	d.profile.IsFriend = true
	delete(online.friendRequests, uid)
	online.wg.Go(func() {
		ctx, cancel := context.WithTimeout(online.ctx, 12*time.Second)
		defer cancel()
		if err := c.Friend.Accept(ctx, uid); err != nil {
			notice("Không thể đồng ý lời mời kết bạn")
			return
		}
		if groups != nil && groups.store != nil {
			groups.store.DescribeFriend(uid, name, avatarURLStr)
		}
		if onFriendRealtimeChanged != nil {
			onFriendRealtimeChanged()
		}
		notice("Đã đồng ý lời mời kết bạn")
		wakeUI()
	})
}

func (d *socialDialog) rejectIncomingFriendPeer() {
	if d.profile == nil || d.profileSelf || d.done != nil {
		return
	}
	uid := socialStripUserID(d.profile.UID)
	name := d.profile.bestName()
	confirm("Từ chối lời mời kết bạn", "Từ chối lời mời kết bạn từ "+name+"?", func() {
		d.hasIncomingReq = false
		d.incomingReqMsg = ""
		if online != nil && online.friendRequests != nil {
			delete(online.friendRequests, uid)
		}
		if local != nil || online == nil || online.c == nil {
			if onFriendRealtimeChanged != nil {
				onFriendRealtimeChanged()
			}
			notice("Đã từ chối lời mời kết bạn")
			return
		}
		c := online.c
		online.wg.Go(func() {
			ctx, cancel := context.WithTimeout(online.ctx, 12*time.Second)
			defer cancel()
			if err := c.Friend.Reject(ctx, uid); err != nil {
				notice("Không thể từ chối lời mời kết bạn")
				return
			}
			if onFriendRealtimeChanged != nil {
				onFriendRealtimeChanged()
			}
			notice("Đã từ chối lời mời kết bạn")
			wakeUI()
		})
	})
}

func (d *socialDialog) reportPeer() {
	if d.profile == nil || d.profileSelf || d.done != nil {
		return
	}
	name := d.profile.bestName()
	uid := d.profile.UID
	confirm("Báo xấu người dùng", "Gửi báo xấu tài khoản "+name+" đến Zalo?", func() {
		if online != nil && online.c != nil {
			c := online.c
			online.wg.Go(func() {
				ctx, cancel := context.WithTimeout(online.ctx, 10*time.Second)
				defer cancel()
				_ = submitAppFeedback(ctx, c, "Report user "+uid.String())
			})
		}
		notice("Đã gửi báo xấu")
	})
}

func (d *socialDialog) message() {
	if d.person == nil {
		return
	}
	p := d.person
	d.close()
	if p.IsFr != 0 {
		groups.store.DescribeFriend(p.UID, profileLabel(p), p.Avatar)
	}
	showConversation("u"+p.UID, profileLabel(p), 0, p.Avatar)
}
func (d *socialDialog) save(job socialTask) {
	if local != nil {
		i, e := local.applySocial(job)
		if e != nil {
			d.msg = "Không lưu được thay đổi"
			return
		}
		d.close()
		local.reload()
		focusConversation(i)
		return
	}
	d.run(job)
}
