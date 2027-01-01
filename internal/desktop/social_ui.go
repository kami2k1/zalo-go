package desktop

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func normalizeProfileLinkURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	low := strings.ToLower(s)
	if strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://") ||
		strings.HasPrefix(low, "zalo://") || strings.HasPrefix(low, "mailto:") || strings.HasPrefix(low, "tel:") {
		return s
	}
	if strings.Contains(s, "@") && !strings.ContainsAny(s, " /") {
		return "mailto:" + s
	}
	return "https://" + s
}

func firstProfileLinkInText(text string) string {
	s := strings.TrimSpace(text)
	if s == "" {
		return ""
	}
	if links := messageLinks(inbox.Message{Text: s}); len(links) > 0 {
		return links[0]
	}
	if email := extractFirstEmail(s); email != "" {
		return "mailto:" + email
	}
	if phone := extractFirstPhone(s); phone != "" {
		return "tel:" + phone
	}
	return ""
}

type dialogBounds struct{ x, y, w, h, list, count int }

type socialRect struct{ x, y, w, h int }

func (r socialRect) has(px, py int) bool {
	return r.w > 0 && r.h > 0 && px >= r.x && px < r.x+r.w && py >= r.y && py < r.y+r.h
}

const socialModalHdrH = 48

// Exact Zalo PC semantic colors matching compact-app-pc.*.css & UI-SPEC-EXACT.md §1.4/§2.9.
func socialCurtain() {
	alpha := uint8(140) // --curtain light: rgba(0,0,0,0.55)
	if theme.bg == night.bg {
		alpha = 153 // --curtain dark: rgba(0,0,0,0.60)
	}
	tint(0, 0, W, H, 0x000000, alpha)
}

func socialModalBox(x, y, w, h int) {
	box(x-1, y-1, w+2, h+2, 5, theme.line)
	box(x, y, w, h, 4, theme.bg)
}

func socialModalHeader(x, y, w int, title string, hasBack bool) {
	p := theme
	titleX := x + 16
	if hasBack {
		backR := socialRect{x + 8, y + 8, 32, 32}
		if backR.has(pointerX, pointerY) {
			box(backR.x, backR.y, backR.w, backR.h, 16, p.hover)
		}
		ico("Chevron_Left_24_Line", x+24, y+socialModalHdrH/2, 20, p.fg)
		titleX = x + 44
	}
	str(titleX, y+socialModalHdrH/2, 16, trim(title, w-80, 16, 1), p.fg, 1)
	closeR := socialRect{x + w - 40, y + 8, 32, 32}
	if closeR.has(pointerX, pointerY) {
		box(closeR.x, closeR.y, closeR.w, closeR.h, 16, p.hover)
	}
	ico("Close_24_Line", x+w-24, y+socialModalHdrH/2, 20, p.sub)
	fill(x, y+socialModalHdrH-1, w, 1, p.line)
}

func (d *socialDialog) hover(mx, my int) bool {
	if d == nil {
		return false
	}
	if d.hoverX == mx && d.hoverY == my {
		return false
	}
	d.hoverX, d.hoverY = mx, my
	return true
}

func (d *socialDialog) cursorInDialog(b dialogBounds) (int, int) {
	hx, hy := d.hoverX, d.hoverY
	if hx == 0 && hy == 0 && (pointerX >= 0 || pointerY >= 0) {
		hx, hy = pointerX, pointerY
	}
	return hx - b.x, hy - b.y
}

func socialPrimaryBtnBg(enabled bool) uint32 {
	if enabled {
		return shade(0x0068ff, 0x005ae0) // --button-primary-normal
	}
	return shade(0xadd1ff, 0x00378a) // --button-primary-disabled
}

func socialPrimaryBtnFG() uint32 {
	return shade(0xffffff, 0xdfe2e7) // --button-primary-text
}

func socialTonalBtnBg() uint32 {
	return shade(0xe5f1ff, 0x00378a) // --button-primary-tonal-normal
}

func socialTonalBtnFG() uint32 {
	return shade(0x0045ad, 0x8fbfff) // --button-primary-tonal-text
}

func socialSubtleSepBg() uint32 {
	return shade(0xebecf0, 0x1d2025) // --layer-background-subtle
}

func socialSuccessFG() uint32 {
	return shade(0x37b361, 0x6acd8b) // --text-success
}

func socialWarningFG() uint32 {
	return shade(0xe0ac00, 0xffcd29) // --text-warning
}

var socialAvatarPalette = [6]uint32{0x507fb4, 0x2ac5bb, 0x4bc377, 0xff7e29, 0xda62ac, 0x6f3fcf}

func socialFallbackAvatar(uid, name string, x, y, d int) {
	id := strings.TrimSpace(uid)
	id = strings.TrimPrefix(strings.TrimPrefix(id, "u:"), "u")
	if id == "" {
		drawFallbackAvatar(name, name, x, y, d)
		return
	}
	var h uint32 = 2166136261
	for i := 0; i < len(id); i++ {
		h ^= uint32(id[i])
		h *= 16777619
	}
	box(x, y, d, d, d/2, socialAvatarPalette[int(h)%len(socialAvatarPalette)])
	words := strings.Fields(strings.TrimSpace(name))
	var letters []rune
	if len(words) > 0 {
		r := []rune(strings.ToUpper(words[0]))
		if len(r) > 0 {
			letters = append(letters, r[0])
		}
		if len(words) > 1 {
			r2 := []rune(strings.ToUpper(words[len(words)-1]))
			if len(r2) > 0 {
				letters = append(letters, r2[0])
			}
		}
	}
	label := "#"
	if len(letters) > 0 {
		label = string(letters)
	}
	center(x+d/2, y+d/2, max(12, d*36/100), label, white, 1)
}

func (d *socialDialog) bounds() dialogBounds {
	w, h, start := 520, min(626, H-40), 143
	switch d.mode {
	case "create":
		start = 209
	case "contact":
		w, h = min(520, max(280, W-24)), min(626, max(310, H-28))
	case "newSample", "rename":
		w, h = 410, 225
	case "lookup":
		w, h = 430, 240
		if d.person != nil {
			h = 366
		}
	case "profile":
		w, h, start = 400, min(650, H-40), socialModalHdrH
	case "editProfile":
		w, h, start = 400, min(476, H-40), socialModalHdrH
	case "editStatus":
		w, h, start = 400, 256, socialModalHdrH
	case "editAlias":
		w, h, start = 400, 236, socialModalHdrH
	case "avatarHistory":
		w, h, start = 400, min(580, H-40), socialModalHdrH
	case "avatarCrop":
		w, h, start = 400, min(560, H-40), socialModalHdrH
	case "mutualGroups":
		w, h, start = 400, min(540, H-40), 143
	case "multiInvite":
		w, h, start = 480, min(600, H-40), 143
	case "multiInviteResult":
		w, h, start = 480, min(560, H-40), 116
	}
	count := max(0, (h-start-83)/50)
	if d.mode == "contact" {
		count = max(1, (h-start-102)/50)
	}
	if d.mode == "multiInviteResult" {
		count = max(1, (h-start-80)/54)
	}
	return dialogBounds{(W - w) / 2, (H - h) / 2, w, h, start, count}
}

func (d *socialDialog) listMode() bool {
	return d.mode == "create" || d.mode == "invite" || d.mode == "contact" || d.mode == "members" || d.mode == "mutualGroups" || d.mode == "multiInvite"
}

func (d *socialDialog) scroll(steps int) {
	switch d.mode {
	case "contact":
		if d.contacts != nil && steps != 0 {
			l := d.contactLayout()
			x, y := d.cursorInDialog(d.bounds())
			if l.selected.has(x, y) {
				d.contacts.first = max(0, min(d.contacts.first+steps, len(d.contacts.selected)-l.visible))
				return
			}
		}
	case "profile":
		b := d.bounds()
		lay := d.computeProfileLayout(b)
		maxScroll := max(0, lay.contentH-(b.h-socialModalHdrH))
		d.profileScroll = max(0, min(maxScroll, d.profileScroll+steps*28))
		return
	case "editProfile":
		if d.dobMenu != "" {
			items := d.dobDropdownItems(d.dobMenu)
			maxScr := max(0, len(items)*32-180)
			d.dobMenuScroll = max(0, min(maxScr, d.dobMenuScroll+steps*24))
		}
		return
	case "avatarHistory":
		b := d.bounds()
		lay := d.computeAvatarLayout(b)
		maxScroll := max(0, lay.contentH-lay.bodyH)
		d.avatarScroll = max(0, min(maxScroll, d.avatarScroll+steps*28))
		return
	case "multiInviteResult":
		b := d.bounds()
		d.offset = max(0, min(max(0, len(d.inviteResults)-b.count), d.offset+steps))
		return
	}
	if !d.listMode() {
		return
	}
	b := d.bounds()
	d.offset = max(0, min(len(d.filtered)-b.count, d.offset+steps))
	d.cursor = max(d.offset, min(d.cursor, d.offset+b.count-1, len(d.filtered)-1))
}

func (d *socialDialog) handleFieldShortcut(code int, ctrl bool) bool {
	ptr, _ := d.activeFieldPtr()
	if ptr == nil {
		return false
	}
	if ctrl {
		switch code {
		case 'a', 'A':
			d.clearComposition()
			d.allSelected = *ptr != ""
			return true
		case 'c', 'C':
			if *ptr != "" {
				copyText(*ptr)
			}
			return true
		case 'x', 'X':
			if *ptr != "" && copyText(*ptr) {
				d.clearActiveField()
			}
			return true
		case 'v', 'V':
			d.input(clipboard(), false)
			return true
		}
	}
	if code == 8 {
		d.input("", true)
		return true
	}
	if code == 127 && d.allSelected {
		d.clearActiveField()
		return true
	}
	return false
}

func (d *socialDialog) key(code int, ctrl bool) {
	if code == 27 {
		if d.preedit != "" {
			d.clearComposition()
			return
		}
		if d.mode == "editProfile" && d.dobMenu != "" {
			d.dobMenu = ""
			return
		}
		if d.mode == "editProfile" {
			d.cancelEditProfile()
		} else if d.backMode != "" {
			d.goBack()
		} else {
			d.close()
		}
		return
	}
	if d.done != nil || d.contactBusy() {
		return
	}
	switch d.mode {
	case "profile":
		switch code {
		case 1073741905: // Down
			d.scroll(1)
		case 1073741906: // Up
			d.scroll(-1)
		}
		return
	case "editProfile":
		if d.dobMenu != "" {
			if code == 1073741905 {
				d.scroll(1)
			} else if code == 1073741906 {
				d.scroll(-1)
			}
			return
		}
		if d.handleFieldShortcut(code, ctrl) {
			return
		}
		switch code {
		case 13:
			if d.profileEditDirty() && strings.TrimSpace(d.editName) != "" {
				d.submitEditProfile()
			}
		}
		return
	case "avatarCrop":
		if code == 13 {
			d.confirmAvatarCropUpload()
		}
		return
	case "editStatus", "editAlias":
		if d.handleFieldShortcut(code, ctrl) {
			return
		}
		if code == 13 {
			d.commit()
		}
		return
	case "avatarHistory":
		if len(d.avatars) == 0 {
			return
		}
		switch code {
		case 1073741903: // Right
			if d.avatarSelected < 0 {
				d.avatarSelected = 0
			} else if d.avatarSelected+1 < len(d.avatars) {
				d.avatarSelected++
			}
		case 1073741904: // Left
			if d.avatarSelected > 0 {
				d.avatarSelected--
			}
		case 1073741905: // Down
			if d.avatarSelected < 0 {
				d.avatarSelected = 0
			} else {
				d.avatarSelected = min(len(d.avatars)-1, d.avatarSelected+4)
			}
		case 1073741906: // Up
			if d.avatarSelected >= 4 {
				d.avatarSelected -= 4
			}
		case 13:
			d.reuseSelectedAvatar()
		case 127: // Delete
			if d.avatarSelected >= 0 {
				d.deleteAvatarAt(d.avatarSelected)
			}
		}
		return
	case "multiInviteResult":
		switch code {
		case 1073741905:
			d.scroll(1)
		case 1073741906:
			d.scroll(-1)
		case 13:
			d.close()
		}
		return
	}

	if d.handleFieldShortcut(code, ctrl) {
		return
	}
	switch code {
	case 9:
		if d.mode == "create" {
			if d.field == "name" {
				d.setField("search")
			} else {
				d.setField("name")
			}
		}
		if d.mode == "lookup" && d.person != nil {
			if d.field == "search" {
				d.setField("note")
			} else {
				d.setField("search")
			}
		}
	case 1073741905, 1073741906:
		delta := 1
		if code == 1073741906 {
			delta = -1
		}
		d.cursor = max(0, min(len(d.filtered)-1, d.cursor+delta))
		d.offset = max(0, min(d.cursor, max(d.offset, d.cursor-d.bounds().count+1)))
	case 13:
		if d.mode == "lookup" && d.field == "search" && d.person != nil {
			d.person = nil
			d.note = ""
		}
		if d.listMode() && d.field == "search" && !ctrl {
			d.selectAt(d.cursor)
		} else if d.mode == "create" && d.field == "name" && !ctrl {
			d.setField("search")
		} else {
			d.commit()
		}
	}
}

type profileActionRow struct {
	icon     string
	label    string
	disabled bool
	danger   bool
	rect     socialRect
	act      func()
}

type profileInfoRow struct {
	label    string
	value    string
	sub      string
	linkURL  string
	editable bool
	rect     socialRect
}

type profileLayout struct {
	cover        socialRect
	avatar       socialRect
	avatarEdit   socialRect
	nameEdit     socialRect
	strangerWarn socialRect
	sayHiBox     socialRect
	reqRejectBtn socialRect
	reqAcceptBtn socialRect
	primaryLeft  socialRect
	primaryMain  socialRect
	unblockStrip socialRect
	unblockBtn   socialRect
	infoCardY    int
	infoRows     []profileInfoRow
	updateBtn    socialRect
	photosCardY  int
	photoCells   []socialRect
	actionCardY  int
	actions      []profileActionRow
	retryBtn     socialRect
	contentH     int
}

func (d *socialDialog) computeProfileLayout(b dialogBounds) profileLayout {
	w := b.w
	lay := profileLayout{}
	p := d.profile
	if p == nil {
		p = &profileRecord{DisplayName: d.targetName, IsSelf: d.profileSelf}
	}
	y := socialModalHdrH
	lay.cover = socialRect{0, y, w, 171}
	coverBottom := y + 171
	// .pi-info-layout__mini-info-container { margin-top: -16px } + .zl-avatar--xxll (80x80)
	lay.avatar = socialRect{16, coverBottom - 16, 80, 80}
	if d.profileSelf {
		// Upstream .pi-mini-info-section__ava-icon: 24x24 flush bottom-right of avatar.
		lay.avatarEdit = socialRect{lay.avatar.x + lay.avatar.w - 24, lay.avatar.y + lay.avatar.h - 24, 24, 24}
	}
	nameCY := coverBottom + 26
	displayName := trim(p.bestName(), w-112-44, 18, 1)
	if !d.profileIsOA {
		editX := min(w-32, 112+width(displayName, 18, 1)+16)
		lay.nameEdit = socialRect{editX - 14, nameCY - 14, 28, 28}
	}

	curY := coverBottom + 64 + 12 // avatar bottom + 12px padding
	if d.profileIsOA {
		if p.IsBlocked {
			lay.unblockStrip = socialRect{16, curY, w - 32, 40}
			lay.unblockBtn = socialRect{w - 16 - 92, curY + 6, 84, 28}
			curY += 52
		} else {
			lay.primaryMain = socialRect{16, curY, w - 32, 36}
			curY += 36 + 16
		}
	} else if !d.profileSelf {
		if p.IsBlocked {
			// Compact blocked "Bỏ chặn" inline strip (.friend-profile__block-friend)
			lay.unblockStrip = socialRect{16, curY, w - 32, 40}
			lay.unblockBtn = socialRect{w - 16 - 78, curY + 6, 70, 28}
			curY += 52
		} else {
			if !p.IsFriend {
				lay.strangerWarn = socialRect{16, curY, w - 32, 34}
				curY += 42
			}
			if !p.IsFriend && d.hasIncomingReq {
				msg := d.incomingReqMsg
				if msg == "" {
					msg = "Xin chào, mình muốn kết bạn với bạn."
				}
				msgLines := wrapText(msg, w-56, 3)
				boxH := max(44, len(msgLines)*18+20)
				lay.sayHiBox = socialRect{16, curY, w - 32, boxH}
				curY += boxH + 10
				bw := (w - 32 - 12) / 2
				lay.reqRejectBtn = socialRect{16, curY, bw, 36}
				lay.reqAcceptBtn = socialRect{16 + bw + 12, curY, bw, 36}
				curY += 36 + 14
			} else {
				bw := (w - 32 - 12) / 2
				lay.primaryLeft = socialRect{16, curY, bw, 36}
				lay.primaryMain = socialRect{16 + bw + 12, curY, bw, 36}
				curY += 36 + 16
			}
		}
	} else {
		curY += 4
	}
	// 6px separator strip (.pi-info-layout__primary-info-container { margin-bottom: 6px })
	curY += 6
	lay.infoCardY = curY
	curY += 40 // section title "Thông tin cá nhân" / "Thông tin chi tiết"

	addRow := func(label, value, sub, linkURL string, editable bool) {
		valLines := wrapText(value, w-132, 4)
		rowH := max(26, len(valLines)*20+6)
		if sub != "" {
			subLines := wrapText(sub, w-32, 3)
			rowH += len(subLines)*17 + 6
		}
		lay.infoRows = append(lay.infoRows, profileInfoRow{
			label:    label,
			value:    value,
			sub:      sub,
			linkURL:  linkURL,
			editable: editable,
			rect:     socialRect{16, curY, w - 32, rowH},
		})
		curY += rowH + 6
	}

	if d.profileIsOA {
		desc := "Tài khoản Official Account trên Zalo"
		var oaInfo *model.OAInfo
		if d.oaProfile != nil && d.oaProfile.OAInfo != nil {
			oaInfo = d.oaProfile.OAInfo
			if strings.TrimSpace(oaInfo.Description) != "" {
				desc = strings.TrimSpace(oaInfo.Description)
			}
		}
		addRow("Mô tả", desc, "", firstProfileLinkInText(desc), false)
		if oaInfo != nil {
			if oaInfo.Category != nil && strings.TrimSpace(oaInfo.Category.Value) != "" {
				lbl := strings.TrimSpace(oaInfo.Category.Label)
				if lbl == "" {
					lbl = "Danh mục"
				}
				addRow(lbl, strings.TrimSpace(oaInfo.Category.Value), "", "", false)
			}
			if oaInfo.Website != nil && strings.TrimSpace(oaInfo.Website.Value) != "" {
				lbl := strings.TrimSpace(oaInfo.Website.Label)
				if lbl == "" {
					lbl = "Website"
				}
				rawSite := strings.TrimSpace(oaInfo.Website.Value)
				addRow(lbl, rawSite, "", normalizeProfileLinkURL(rawSite), false)
			}
			if oaInfo.Hotline != nil && strings.TrimSpace(oaInfo.Hotline.Value) != "" {
				lbl := strings.TrimSpace(oaInfo.Hotline.Label)
				if lbl == "" {
					lbl = "Hotline"
				}
				rawPhone := strings.TrimSpace(oaInfo.Hotline.Value)
				addRow(lbl, rawPhone, "", "tel:"+rawPhone, false)
			}
			if oaInfo.Address != nil && strings.TrimSpace(oaInfo.Address.Value) != "" {
				lbl := strings.TrimSpace(oaInfo.Address.Label)
				if lbl == "" {
					lbl = "Địa chỉ"
				}
				addRow(lbl, strings.TrimSpace(oaInfo.Address.Value), "", "", false)
			}
			if oaInfo.OpenTime != nil && strings.TrimSpace(oaInfo.OpenTime.Value) != "" {
				lbl := strings.TrimSpace(oaInfo.OpenTime.Label)
				if lbl == "" {
					lbl = "Giờ mở cửa"
				}
				addRow(lbl, strings.TrimSpace(oaInfo.OpenTime.Value), "", "", false)
			}
		}
		curY += 10
		curY += 6
		lay.actionCardY = curY
		addAction := func(icon, label string, disabled, danger bool, fn func()) {
			lay.actions = append(lay.actions, profileActionRow{
				icon: icon, label: label, disabled: disabled, danger: danger,
				rect: socialRect{0, curY, w, 44}, act: fn,
			})
			curY += 44
		}
		blockLabel := "Chặn OA"
		if p.IsBlocked {
			blockLabel = "Bỏ chặn OA"
		}
		addAction("Block_24_Line", blockLabel, false, false, func() { d.toggleBlockOA() })
		addAction("Warning_24_Line", "Báo xấu", false, false, func() { d.reportPeer() })
		curY += 12
	} else {
		// Hide empty Bio row on Self Profile (render only when Status is non-empty).
		if bio := strings.TrimSpace(p.Status); bio != "" {
			addRow("Bio", bio, "", firstProfileLinkInText(bio), d.profileSelf)
		}
		if !d.profileSelf && p.Alias != "" && p.ZaloName != "" && p.Alias != p.ZaloName {
			addRow("Tên Zalo", p.ZaloName, "", "", false)
		}
		if !d.profileSelf && p.Alias != "" {
			addRow("Tên gợi nhớ", p.Alias, "", "", false)
		}
		addRow("Giới tính", p.genderLabel(), "", "", false)
		addRow("Ngày sinh", p.dobLabel(), "", "", false)
		phoneSub := ""
		if d.profileSelf {
			phoneSub = "Chỉ bạn bè có lưu số của bạn trong danh bạ máy xem được số này"
		}
		addRow("Điện thoại", p.phoneLabel(), phoneSub, "", false)

		if d.profileSelf {
			// Upstream Self Profile ends with 1px separator + single full-width "Cập nhật" CTA.
			curY += 8
			lay.updateBtn = socialRect{16, curY, w - 32, 38}
			curY += 50
		} else {
			curY += 10
			// Shared Photos ("Hình ảnh") card: 4-col 84x84 grid or 84px centered empty state.
			curY += 6
			lay.photosCardY = curY
			curY += 38 // "Hình ảnh" header
			const thumbSz = 84
			const thumbGap = 8
			gridStartX := (w - (4*thumbSz + 3*thumbGap)) / 2
			for idx := range min(4, len(d.sharedPhotos)) {
				lay.photoCells = append(lay.photoCells, socialRect{gridStartX + idx*(thumbSz+thumbGap), curY, thumbSz, thumbSz})
			}
			curY += thumbSz + 16

			curY += 6 // 6px separator before action list
			lay.actionCardY = curY
			mutualLabel := fmt.Sprintf("Nhóm chung (%d)", len(d.mutualGroups))
			mutualDisabled := d.mutualLoaded && d.mutualErr == "" && len(d.mutualGroups) == 0
			if !d.mutualLoaded && d.done != nil {
				mutualLabel = "Nhóm chung (Đang tải…)"
			} else if d.mutualErr != "" {
				mutualLabel = "Nhóm chung (Thử tải lại)"
			}
			addAction := func(icon, label string, disabled, danger bool, fn func()) {
				lay.actions = append(lay.actions, profileActionRow{
					icon: icon, label: label, disabled: disabled, danger: danger,
					rect: socialRect{0, curY, w, 44}, act: fn,
				})
				curY += 44
			}
			if d.showPeerGroups() {
				addAction("icon-outline-nhom-chung", mutualLabel, mutualDisabled, false, func() { d.enterMutualGroups() })
			}
			addAction("Namecard_24_Line", "Chia sẻ danh thiếp", !p.IsFriend, false, func() {
				if !p.IsFriend {
					return
				}
				slot := d.slot
				d.close()
				openShareContactPicker(p, slot)
			})
			blockLabel := "Chặn tin nhắn và cuộc gọi"
			if p.IsBlocked {
				blockLabel = "Bỏ chặn"
			}
			addAction("Block_24_Line", blockLabel, false, false, func() { d.toggleBlockPeer() })
			addAction("Warning_24_Line", "Báo xấu", false, false, func() { d.reportPeer() })
			if p.IsFriend {
				addAction("Trash_24_Line", "Xóa khỏi danh sách bạn bè", false, false, func() { d.removeFriendPeer() })
			}
			curY += 12
		}
	}

	if d.profileErr != "" {
		lay.retryBtn = socialRect{w/2 - 54, curY + 8, 108, 34}
		curY += 54
	}
	lay.contentH = curY - socialModalHdrH
	return lay
}

type editProfileLayout struct {
	nameBox     socialRect
	maleRadio   socialRect
	femaleRadio socialRect
	dobDay      socialRect
	dobMonth    socialRect
	dobYear     socialRect
	cancelBtn   socialRect
	submitBtn   socialRect
}

func (d *socialDialog) computeEditProfileLayout(b dialogBounds) editProfileLayout {
	w, h := b.w, b.h
	gap := 8
	colW := (w - 32 - 2*gap) / 3
	return editProfileLayout{
		nameBox:     socialRect{16, 94, w - 32, 36},
		maleRadio:   socialRect{16, 200, 90, 28},
		femaleRadio: socialRect{126, 200, 90, 28},
		dobDay:      socialRect{16, 272, colW, 36},
		dobMonth:    socialRect{16 + colW + gap, 272, colW, 36},
		dobYear:     socialRect{16 + 2*(colW+gap), 272, w - 32 - 2*(colW+gap), 36},
		cancelBtn:   socialRect{w - 224, h - 52, 86, 36},
		submitBtn:   socialRect{w - 130, h - 52, 114, 36},
	}
}

func (d *socialDialog) dobDropdownItems(kind string) []int {
	switch kind {
	case "day":
		n := profileDaysInMonth(d.editYear, d.editMonth)
		out := make([]int, n)
		for i := range n {
			out[i] = i + 1
		}
		return out
	case "month":
		out := make([]int, 12)
		for i := range 12 {
			out[i] = i + 1
		}
		return out
	case "year":
		maxYear := time.Now().Year() - 14
		if maxYear < 1950 {
			maxYear = 2010
		}
		out := make([]int, 0, maxYear-1900+1)
		for yr := maxYear; yr >= 1900; yr-- {
			out = append(out, yr)
		}
		return out
	default:
		return nil
	}
}

type avatarHistoryLayout struct {
	uploadBtn      socialRect
	gridTop        int
	cells          []socialRect
	deleteBadges   []socialRect
	retryBtn       socialRect
	prevPageBtn    socialRect
	nextPageBtn    socialRect
	postFeedToggle socialRect
	cancelBtn      socialRect
	reuseBtn       socialRect
	bodyH          int
	contentH       int
}

func (d *socialDialog) computeAvatarLayout(b dialogBounds) avatarHistoryLayout {
	w, h := b.w, b.h
	const footerH = 68
	footerTop := h - footerH
	bodyH := max(120, footerTop-socialModalHdrH)
	lay := avatarHistoryLayout{
		uploadBtn:      socialRect{16, socialModalHdrH + 16, w - 32, 40},
		gridTop:        socialModalHdrH + 100,
		postFeedToggle: socialRect{16, footerTop + (footerH-24)/2, 178, 24},
		cancelBtn:      socialRect{w - 196, footerTop + (footerH-38)/2, 76, 38},
		reuseBtn:       socialRect{w - 112, footerTop + (footerH-38)/2, 96, 38},
		bodyH:          bodyH,
	}
	const cellSize = 68
	const gap = 24
	const cols = 4
	startX := (w - (cols*cellSize + (cols-1)*gap)) / 2
	for i := range d.avatars {
		col := i % cols
		row := i / cols
		cx := startX + col*(cellSize+gap)
		cy := lay.gridTop + row*(cellSize+20)
		lay.cells = append(lay.cells, socialRect{cx, cy, cellSize, cellSize})
		lay.deleteBadges = append(lay.deleteBadges, socialRect{cx + cellSize - 18, cy - 4, 22, 22})
	}
	rows := (len(d.avatars) + cols - 1) / cols
	curY := lay.gridTop + rows*(cellSize+20) + 12
	if d.avatarErr != "" && len(d.avatars) == 0 {
		lay.retryBtn = socialRect{w/2 - 54, lay.gridTop + 56, 108, 34}
		curY = lay.gridTop + 110
	}
	if d.avatarPage > 0 || d.avatarHasMore {
		if d.avatarPage > 0 {
			lay.prevPageBtn = socialRect{16, curY, 110, 32}
		}
		if d.avatarHasMore {
			lay.nextPageBtn = socialRect{w - 126, curY, 110, 32}
		}
		curY += 44
	}
	lay.contentH = max(bodyH, curY-socialModalHdrH)
	return lay
}

func (d *socialDialog) click(x, y int) {
	b := d.bounds()
	x, y = x-b.x, y-b.y
	if x < 0 || x >= b.w || y < 0 || y >= b.h || y < socialModalHdrH && x >= b.w-48 {
		if d.mode == "editProfile" {
			d.cancelEditProfile()
		} else {
			d.close()
		}
		return
	}
	if y < socialModalHdrH && x < 48 && d.backMode != "" {
		if d.mode == "editProfile" {
			d.cancelEditProfile()
		} else {
			d.goBack()
		}
		return
	}
	if d.done != nil {
		return
	}

	switch d.mode {
	case "contact":
		if d.clickContacts(b, x, y) {
			return
		}
	case "profile":
		d.clickProfile(b, x, y)
		return
	case "editProfile":
		d.clickEditProfile(b, x, y)
		return
	case "editStatus", "editAlias":
		if y >= b.h-52 && y <= b.h-14 {
			if x >= b.w-139 && x < b.w-16 {
				d.commit()
			} else if x >= b.w-240 && x < b.w-146 {
				d.goBack()
			}
			return
		}
		if d.mode == "editStatus" {
			d.field = "note"
		} else {
			d.field = "name"
		}
		return
	case "avatarHistory":
		d.clickAvatarHistory(b, x, y)
		return
	case "avatarCrop":
		d.clickAvatarCrop(b, x, y)
		return
	case "multiInviteResult":
		d.clickMultiInviteResult(b, x, y)
		return
	}

	if y >= b.h-52 && y <= b.h-14 {
		if x >= b.w-139 && x < b.w-16 {
			if d.mode == "members" || d.mode == "mutualGroups" {
				d.close()
			} else {
				d.commit()
			}
		} else if x >= b.w-240 && x < b.w-146 {
			if d.mode == "lookup" && d.person != nil && d.person.IsFr != 0 {
				return
			}
			if d.mode == "lookup" && d.person != nil {
				d.message()
			} else if d.backMode != "" {
				d.goBack()
			} else {
				d.close()
			}
		}
		return
	}
	if d.listMode() {
		if d.mode == "create" && y >= 53 && y < 120 {
			d.setField("name")
			return
		}
		if y >= b.list-80 && y < b.list-35 {
			d.setField("search")
			if d.query != "" && x >= b.w-46 && x < b.w-17 {
				d.clearActiveField()
			}
			return
		}
		if d.mode == "mutualGroups" && d.mutualErr != "" && len(d.filtered) == 0 && y >= b.list+76 && y < b.list+116 {
			d.enterMutualGroups()
			return
		}
		if y >= b.list && y < b.list+b.count*50 {
			d.selectAt(d.offset + (y-b.list)/50)
		}
	} else if d.mode == "lookup" {
		if y >= 62 && y < 115 {
			d.setField("search")
			if d.query != "" && x >= b.w-48 && x < b.w-20 {
				d.clearActiveField()
			}
		} else if d.person != nil && y >= 132 && y < 184 && x >= b.w-120 && x < b.w-18 {
			openProfileByUser(d.person, "lookup")
		} else if d.person != nil && y >= 195 && y < 270 {
			d.setField("note")
		}
	} else {
		d.setField("name")
	}
}

func (d *socialDialog) clickProfile(b dialogBounds, x, y int) {
	if y < socialModalHdrH {
		return
	}
	sy := y + d.profileScroll
	lay := d.computeProfileLayout(b)
	p := d.profile
	if d.profileSelf && lay.avatarEdit.has(x, sy) {
		d.enterAvatarHistory(0)
		return
	}
	if lay.avatar.has(x, sy) && p != nil {
		if p.Avatar != "" {
			d.viewProfilePhoto(p.Avatar)
		} else if d.profileSelf {
			d.enterAvatarHistory(0)
		}
		return
	}
	if lay.cover.has(x, sy) && p != nil && p.Cover != "" {
		d.viewProfilePhoto(p.Cover)
		return
	}
	if lay.nameEdit.has(x, sy) && !d.profileIsOA {
		if d.profileSelf {
			d.enterEditProfile()
		} else {
			d.enterEditAlias()
		}
		return
	}
	if d.profileIsOA && p != nil {
		if p.IsBlocked && (lay.unblockBtn.has(x, sy) || lay.unblockStrip.has(x, sy)) {
			d.toggleBlockOA()
			return
		}
		if !p.IsBlocked && lay.primaryMain.has(x, sy) {
			d.messagePeer()
			return
		}
	} else if !d.profileSelf && p != nil {
		if p.IsBlocked && (lay.unblockBtn.has(x, sy) || lay.unblockStrip.has(x, sy)) {
			d.toggleBlockPeer()
			return
		}
		if !p.IsBlocked {
			if !p.IsFriend && d.hasIncomingReq {
				if lay.reqRejectBtn.has(x, sy) {
					d.rejectIncomingFriendPeer()
					return
				}
				if lay.reqAcceptBtn.has(x, sy) {
					d.acceptIncomingFriendPeer()
					return
				}
			} else {
				if lay.primaryLeft.has(x, sy) {
					if p.IsFriend {
						if d.slot >= 0 {
							slot := d.slot
							d.close()
							launchCall(slot, false)
						} else {
							d.enterMultiInvite()
						}
					} else {
						d.addOrUndoFriendPeer()
					}
					return
				}
				if lay.primaryMain.has(x, sy) {
					d.messagePeer()
					return
				}
			}
		}
	}
	for _, row := range lay.infoRows {
		if !row.rect.has(x, sy) {
			continue
		}
		if row.editable && x >= b.w-42 {
			d.enterEditStatus()
			return
		}
		if row.linkURL != "" {
			openInlineLinkDirect(row.linkURL)
			return
		}
		if row.editable {
			d.enterEditStatus()
			return
		}
	}
	if d.profileSelf {
		if lay.updateBtn.has(x, sy) {
			d.enterEditProfile()
			return
		}
	} else {
		for idx, cell := range lay.photoCells {
			if cell.has(x, sy) && idx < len(d.sharedPhotos) {
				sp := d.sharedPhotos[idx]
				openPhoto(inbox.Message{Thumb: sp.Full, Text: sp.Caption, Transient: true})
				return
			}
		}
		for _, a := range lay.actions {
			if a.rect.has(x, sy) && !a.disabled && a.act != nil {
				a.act()
				return
			}
		}
	}
	if d.profileErr != "" && lay.retryBtn.has(x, sy) {
		d.profileErr = ""
		if d.profileSelf {
			d.run(socialTask{action: "selfProfile"})
		} else if d.profileIsOA {
			d.runOAInfo(d.target)
		} else {
			d.run(socialTask{action: "peerProfile", target: d.target})
		}
	}
}

func (d *socialDialog) dobDropdownRect(lay editProfileLayout, kind string) socialRect {
	anchor := lay.dobDay
	switch kind {
	case "month":
		anchor = lay.dobMonth
	case "year":
		anchor = lay.dobYear
	}
	items := d.dobDropdownItems(kind)
	mh := min(180, len(items)*32+8)
	return socialRect{anchor.x, anchor.y + anchor.h + 4, anchor.w, mh}
}

func (d *socialDialog) clickEditProfile(b dialogBounds, x, y int) {
	lay := d.computeEditProfileLayout(b)
	if d.dobMenu != "" {
		mr := d.dobDropdownRect(lay, d.dobMenu)
		if mr.has(x, y) {
			items := d.dobDropdownItems(d.dobMenu)
			idx := (y - mr.y - 4 + d.dobMenuScroll) / 32
			if idx >= 0 && idx < len(items) {
				d.syncDOBPartsFromString()
				val := items[idx]
				switch d.dobMenu {
				case "day":
					d.setEditDOBPart(val, d.editMonth, d.editYear)
				case "month":
					d.setEditDOBPart(d.editDay, val, d.editYear)
				case "year":
					d.setEditDOBPart(d.editDay, d.editMonth, val)
				}
			}
			d.dobMenu = ""
			return
		}
		d.dobMenu = ""
	}
	switch {
	case lay.nameBox.has(x, y):
		d.setField("editName")
	case lay.maleRadio.has(x, y):
		d.editGender = 0
		d.msg = ""
	case lay.femaleRadio.has(x, y):
		d.editGender = 1
		d.msg = ""
	case lay.dobDay.has(x, y):
		d.syncDOBPartsFromString()
		d.dobMenu = "day"
		d.dobMenuScroll = 0
	case lay.dobMonth.has(x, y):
		d.syncDOBPartsFromString()
		d.dobMenu = "month"
		d.dobMenuScroll = 0
	case lay.dobYear.has(x, y):
		d.syncDOBPartsFromString()
		d.dobMenu = "year"
		d.dobMenuScroll = 0
	case lay.cancelBtn.has(x, y):
		d.cancelEditProfile()
	case lay.submitBtn.has(x, y):
		if d.done == nil && d.profileEditDirty() && strings.TrimSpace(d.editName) != "" {
			d.submitEditProfile()
		}
	}
}

func (d *socialDialog) clickAvatarHistory(b dialogBounds, x, y int) {
	lay := d.computeAvatarLayout(b)
	footerTop := b.h - 68
	if y >= footerTop {
		switch {
		case lay.postFeedToggle.has(x, y):
			d.avatarPostFeed = !d.avatarPostFeed
		case lay.cancelBtn.has(x, y):
			if d.backMode != "" {
				d.goBack()
			} else {
				d.close()
			}
		case lay.reuseBtn.has(x, y):
			if d.avatarSelected >= 0 && d.avatarSelected < len(d.avatars) {
				d.reuseSelectedAvatar()
			}
		}
		return
	}
	if y < socialModalHdrH {
		return
	}
	sy := y + d.avatarScroll
	if lay.uploadBtn.has(x, sy) {
		d.uploadNewAvatar()
		return
	}
	if d.avatarErr != "" && lay.retryBtn.has(x, sy) {
		d.enterAvatarHistory(d.avatarPage)
		return
	}
	if d.avatarPage > 0 && lay.prevPageBtn.has(x, sy) {
		d.enterAvatarHistory(d.avatarPage - 1)
		return
	}
	if d.avatarHasMore && lay.nextPageBtn.has(x, sy) {
		d.enterAvatarHistory(d.avatarPage + 1)
		return
	}
	// Check corner delete badges BEFORE cell selection so clicking X triggers delete confirmation!
	for i, badge := range lay.deleteBadges {
		if badge.has(x, sy) {
			d.deleteAvatarAt(i)
			return
		}
	}
	for i, cell := range lay.cells {
		if cell.has(x, sy) {
			d.selectAvatar(i)
			return
		}
	}
}

func (d *socialDialog) clickAvatarCrop(b dialogBounds, x, y int) {
	w, h := b.w, b.h
	// Zoom - / + controls
	minusR := socialRect{w/2 - 120, h - 114, 32, 32}
	plusR := socialRect{w/2 + 88, h - 114, 32, 32}
	cancelR := socialRect{w - 196, h - 52, 76, 36}
	submitR := socialRect{w - 112, h - 52, 96, 36}
	switch {
	case minusR.has(x, y):
		d.cropZoom = max(1.0, d.cropZoom-0.2)
	case plusR.has(x, y):
		d.cropZoom = min(3.0, d.cropZoom+0.2)
	case cancelR.has(x, y):
		d.goBack()
	case submitR.has(x, y):
		d.confirmAvatarCropUpload()
	}
}

func (d *socialDialog) clickMultiInviteResult(b dialogBounds, x, y int) {
	if y >= b.h-52 && y <= b.h-14 {
		if x >= b.w-136 && x < b.w-16 {
			d.close()
			return
		}
		_, failCount, unconfCount := multiInviteCounts(d.inviteResults)
		if failCount+unconfCount > 0 && x >= b.w-274 && x < b.w-146 {
			d.retryMultiInvite()
			return
		}
	}
}

func (d *socialDialog) draw() {
	switch d.mode {
	case "profile":
		d.drawProfile()
		return
	case "editProfile":
		d.drawEditProfile()
		return
	case "avatarHistory":
		d.drawAvatarHistory()
		return
	case "avatarCrop":
		d.drawAvatarCrop()
		return
	case "multiInviteResult":
		d.drawMultiInviteResult()
		return
	}

	p := theme
	b := d.bounds()
	x, y, w, h := b.x, b.y, b.w, b.h
	title, ok := "Tạo nhóm", "Tạo nhóm"
	switch d.mode {
	case "lookup":
		title, ok = "Thêm bạn", "Tìm kiếm"
		if d.person != nil {
			ok = "Kết bạn"
			if d.person.IsFr != 0 {
				ok = "Nhắn tin"
			}
		}
	case "newSample":
		title, ok = "Thêm bạn", "Thêm bạn"
	case "rename":
		title, ok = "Đổi tên nhóm", "Xác nhận"
	case "invite":
		title, ok = "Thêm thành viên", "Xác nhận"
	case "contact":
		title, ok = "Gửi danh thiếp", "Gửi danh thiếp"
	case "members":
		title, ok = "Thành viên nhóm", "Đóng"
	case "mutualGroups":
		title, ok = fmt.Sprintf("Nhóm chung (%d)", len(d.mutualGroups)), "Đóng"
	case "multiInvite":
		title, ok = "Thêm vào nhóm", "Xác nhận"
	case "editStatus":
		title, ok = "Cập nhật Bio", "Lưu"
	case "editAlias":
		title, ok = "Đặt tên gợi nhớ", "Xác nhận"
	}
	socialCurtain()
	socialModalBox(x, y, w, h)
	socialModalHeader(x, y, w, title, d.backMode != "")
	input := func(left, cy, length int, field, s, hint string, search bool) {
		ink := p.fg
		edge := p.line
		focused := d.field == field && d.done == nil
		if d.field == field {
			edge = p.accent
		}
		pillRight := left + length
		if search {
			box(left, cy-18, length, 36, 18, edge)
			box(left+1, cy-17, length-2, 34, 17, p.bg)
			ico("outline-search", left+19, cy, 17, p.sub)
			left += 36
			length -= 50
			if s != "" {
				length -= 18
			}
		} else {
			fill(left, cy+18, length, 1, edge)
		}
		composing := focused && d.preedit != ""
		if s == "" && !composing {
			ink = p.soft
			v := trim(hint, max(16, length-3), 14, 0)
			str(left, cy, 14, v, ink, 0)
			if focused {
				fill(left, cy-9, 1, 18, p.fg)
			}
		} else if composing {
			maxW := max(16, length-3)
			pre := trim(d.preedit, maxW, 14, 0)
			preW := width(pre, 14, 0)
			base := ""
			if s != "" && !d.allSelected {
				base = trim(s, max(0, maxW-preW), 14, 0)
			}
			baseW := width(base, 14, 0)
			if base != "" {
				str(left, cy, 14, base, p.fg, 0)
			}
			str(left+baseW, cy, 14, pre, p.fg, 0)
			fill(left+baseW, cy+8, max(1, preW), 1, p.accent)
			fill(left+baseW+preW, cy-9, 1, 18, p.fg)
		} else {
			v := trim(s, max(16, length-3), 14, 0)
			vw := width(v, 14, 0)
			if focused && d.allSelected && vw > 0 {
				fill(left, cy-9, vw, 18, shade(0xb6d9ff, 0x285484))
			}
			str(left, cy, 14, v, ink, 0)
			if focused {
				fill(left+vw, cy-9, 1, 18, p.fg)
			}
		}
		if search && s != "" {
			ico("solid-close", pillRight-16, cy, 14, p.label)
		}
	}
	if d.mode == "create" {
		box(x+17, y+64, 42, 42, 21, p.tile)
		ico("outline-create-group", x+38, y+85, 22, p.fg)
		input(x+75, y+84, w-94, "name", d.title, "Nhập tên nhóm", false)
	}
	if d.listMode() {
		searchHint := "Tìm theo tên"
		if d.mode == "mutualGroups" {
			searchHint = "Tìm nhóm chung"
		} else if d.mode == "multiInvite" {
			searchHint = "Tìm theo tên nhóm"
		} else if d.mode == "contact" {
			searchHint = "Tìm kiếm bạn bè"
		}
		input(x+17, y+b.list-60, w-34, "search", d.query, searchHint, true)
		if d.mode == "contact" {
			d.drawContacts(b)
			return
		}
		subtitle := "Danh bạ"
		if d.mode == "members" {
			subtitle = d.targetName
			if d.done == nil {
				subtitle = fmt.Sprintf("%s  (%d)", d.targetName, len(d.choices))
			}
		}
		if d.mode == "invite" {
			subtitle = d.targetName
		}
		if d.mode == "mutualGroups" {
			subtitle = d.targetName
			if d.profile != nil {
				subtitle = d.profile.bestName()
			}
		}
		if d.mode == "multiInvite" {
			subtitle = "Mời " + d.inviteTargetNm
		}
		str(x+20, y+b.list-18, 14, trim(subtitle, w-160, 14, 1), p.fg, 1)
		if d.mode == "create" || d.mode == "invite" || d.mode == "multiInvite" {
			end(x+w-20, y+b.list-18, 13, fmt.Sprintf("Đã chọn %d", len(d.picked)), p.accent, 1)
		}
		d.scroll(0)
		for j := d.offset; (d.done == nil || (d.job.action != "members" && d.job.action != "mutualGroups")) && j < min(len(d.filtered), d.offset+b.count); j++ {
			row := d.choices[d.filtered[j]]
			cy := y + b.list + (j-d.offset)*50 + 25
			if j == d.cursor && d.field == "search" {
				box(x+8, cy-24, w-16, 48, 5, p.hover)
			}
			left := x + 20
			if d.mode == "create" || d.mode == "invite" || d.mode == "multiInvite" {
				if d.picked[row.id] {
					box(left, cy-9, 18, 18, 9, p.accent)
					ico("check", left+9, cy, 11, white)
				} else {
					box(left, cy-9, 18, 18, 9, p.soft)
					box(left+1, cy-8, 16, 16, 8, p.bg)
				}
				left += 32
			}
			drawMemberAvatar(row.slot, row.id.String(), row.name, row.avatar, left, cy-20, 40)
			if d.mode != "mutualGroups" {
				drawAdminKeyBadge(row.role, left, cy-20, 40)
			}
			nameMax := w - (left - x) - 165
			if d.mode == "mutualGroups" {
				nameMax = w - (left - x) - 96
			}
			str(left+52, cy, 15, trim(row.name, max(80, nameMax), 15, 0), p.fg, 0)
			if row.role != "" && d.mode != "mutualGroups" {
				end(x+w-24, cy, 13, row.role, p.sub, 0)
			} else if d.mode == "mutualGroups" {
				ico("Chevron_Right_24_Line", x+w-24, cy, 16, p.sub)
			}
		}
		if len(d.filtered) > b.count && (d.done == nil || (d.job.action != "members" && d.job.action != "mutualGroups")) {
			span := b.count * 50
			thumb := max(18, span*b.count/len(d.filtered))
			box(x+w-8, y+b.list+d.offset*(span-thumb)/(len(d.filtered)-b.count), 4, thumb, 2, p.line)
		} else if len(d.filtered) == 0 && d.done == nil {
			label := "Không có kết quả"
			if d.query == "" {
				switch d.mode {
				case "mutualGroups":
					if d.mutualErr != "" {
						label = d.mutualErr
					} else {
						label = "Chưa có nhóm chung"
					}
				case "multiInvite":
					label = "Chưa có nhóm phù hợp để mời"
				default:
					label = "Chưa có liên hệ phù hợp"
				}
			}
			center(x+w/2, y+b.list+52, 14, trim(label, w-36, 14, 0), p.sub, 0)
			if d.mode == "mutualGroups" && d.mutualErr != "" {
				box(x+w/2-52, y+b.list+78, 104, 34, 5, p.tile)
				center(x+w/2, y+b.list+95, 14, "Thử lại", p.fg, 1)
			}
		}
	} else if d.mode == "lookup" {
		input(x+20, y+91, w-40, "search", d.query, "Số điện thoại hoặc @tên tài khoản", true)
		if d.person != nil {
			name := profileLabel(d.person)
			if photos == nil || !photos.show(d.person.Avatar, x+22, y+134, 48) {
				socialFallbackAvatar(d.person.UID.String(), name, x+22, y+134, 48)
			}
			str(x+84, y+157, 16, trim(name, w-210, 16, 1), p.fg, 1)
			box(x+w-116, y+143, 96, 28, 5, p.tile)
			center(x+w-68, y+157, 13, "Xem hồ sơ", p.accent, 1)
			if d.person.IsFr == 0 {
				input(x+22, y+227, w-44, "note", d.note, "Nhập lời nhắn kết bạn", false)
			} else {
				str(x+22, y+226, 14, "Đã là bạn bè", p.sub, 0)
			}
		}
	} else if d.mode == "editStatus" {
		str(x+20, y+76, 14, "Giới thiệu ngắn (tối đa 300 ký tự)", p.sub, 0)
		input(x+20, y+116, w-40, "note", d.note, "Nhập Bio của bạn (để trống để xóa)", false)
	} else if d.mode == "editAlias" {
		str(x+20, y+76, 14, "Tên gợi nhớ sẽ hiển thị riêng với bạn", p.sub, 0)
		input(x+20, y+114, w-40, "name", d.title, "Nhập tên gợi nhớ (để trống để xóa)", false)
	} else {
		hint := "Nhập tên nhóm"
		if d.mode == "newSample" {
			hint = "Nhập tên bạn trong dữ liệu mẫu"
		}
		input(x+20, y+95, w-40, "name", d.title, hint, false)
	}
	status, ink := d.msg, p.err
	if d.done != nil {
		status, ink = "Đang xử lý…", p.sub
	}
	if status != "" {
		str(x+18, y+h-78, 13, trim(status, w-36, 13, 0), ink, 0)
	}
	if d.mode != "members" {
		fill(x, y+h-65, w, 1, p.line)
		if d.mode != "mutualGroups" && !(d.person != nil && d.person.IsFr != 0) {
			caption := "Hủy"
			if d.person != nil {
				caption = "Nhắn tin"
			}
			box(x+w-240, y+h-51, 94, 36, 5, p.tile)
			center(x+w-193, y+h-33, 14, caption, p.fg, 1)
		}
		enabled := !(d.done != nil || d.mode == "create" && len(d.picked) < 2 || (d.mode == "invite" || d.mode == "multiInvite") && len(d.picked) == 0 || (d.mode == "newSample" || d.mode == "rename") && strings.TrimSpace(d.title) == "")
		box(x+w-136, y+h-51, 118, 36, 4, socialPrimaryBtnBg(enabled))
		center(x+w-77, y+h-33, 14, ok, socialPrimaryBtnFG(), 1)
	}
}

func (d *socialDialog) drawProfile() {
	p := theme
	b := d.bounds()
	x, y, w, h := b.x, b.y, b.w, b.h
	lay := d.computeProfileLayout(b)
	maxScroll := max(0, lay.contentH-(h-socialModalHdrH))
	d.profileScroll = max(0, min(maxScroll, d.profileScroll))
	sy := y - d.profileScroll

	socialCurtain()
	socialModalBox(x, y, w, h)
	hdrTitle := "Thông tin tài khoản"
	if d.profileIsOA {
		hdrTitle = "Thông tin OA"
	}
	socialModalHeader(x, y, w, hdrTitle, d.backMode != "")

	prof := d.profile
	if prof == nil {
		prof = &profileRecord{DisplayName: d.targetName, IsSelf: d.profileSelf}
	}

	clip(x, y+socialModalHdrH, w, h-socialModalHdrH)
	// Base subtle canvas behind separated cards (.pi-info-layout)
	fill(x, y+socialModalHdrH, w, h-socialModalHdrH, socialSubtleSepBg())

	// Cover photo (.pi-info-cover: width 100%, height 171px)
	cov := lay.cover
	if prof.Cover != "" {
		if t := previewTexture(prof.Cover); t != nil {
			srcW, srcH := t.w, t.h
			// Center-crop cover photo to fill 400x171 without stretching.
			cropW, cropH := srcW, srcW*cov.h/cov.w
			if cropH > srcH {
				cropH = srcH
				cropW = srcH * cov.w / cov.h
			}
			src := rr((srcW-cropW)/2, (srcH-cropH)/2, max(1, cropW), max(1, cropH))
			dst := rr(x+cov.x, sy+cov.y, cov.w, cov.h)
			check(api.RenderCopy(renderer, t.id, &src, &dst))
		} else {
			fill(x+cov.x, sy+cov.y, cov.w, cov.h, shade(0xcfe4ff, 0x1e2e42))
		}
	} else {
		fill(x+cov.x, sy+cov.y, cov.w, cov.h, shade(0xd6e8ff, 0x1d2d42))
		fill(x+cov.x, sy+cov.y+112, cov.w, 59, shade(0xc2dcfb, 0x172435))
	}
	tint(x+cov.x, sy+cov.y+cov.h-44, cov.w, 44, 0x081322, 28)

	// Primary info container background (starts at bottom of cover, ends before 6px separator)
	primTop := sy + cov.y + cov.h
	primH := lay.infoCardY - 6 - (cov.y + cov.h)
	fill(x, primTop, w, max(0, primH), p.bg)

	// Circular avatar overlapping cover (.zl-avatar--xxll: 80x80, 2px white ring in light)
	av := lay.avatar
	hx, hy := d.cursorInDialog(b)
	hsy := hy + d.profileScroll
	ringCol := uint32(white)
	if theme == night {
		ringCol = p.border
	}
	box(x+av.x-2, sy+av.y-2, av.w+4, av.h+4, (av.w+4)/2, ringCol)
	d.drawProfileAvatar(prof, x+av.x, sy+av.y, av.w)

	// Avatar corner badge (.pi-mini-info-section__ava-icon: 24x24 flush bottom-right)
	if d.profileSelf {
		ed := lay.avatarEdit
		edBg := p.bg
		if ed.has(hx, hsy) {
			edBg = p.hover
		}
		box(x+ed.x-1, sy+ed.y-1, ed.w+2, ed.h+2, (ed.w+2)/2, p.borderSubtle)
		box(x+ed.x, sy+ed.y, ed.w, ed.h, ed.w/2, edBg)
		ico("Camera_24_Line", x+ed.x+ed.w/2, sy+ed.y+ed.h/2, 13, p.fg)
	} else if d.profileIsOA && d.oaVerified {
		vx, vy := x+av.x+56, sy+av.y+56
		box(vx, vy, 24, 24, 12, p.bg)
		if !drawPCAsset("Verified_24_Filled", vx+3, vy+3, 18, 18) {
			ico("Verified_24_Filled", vx+12, vy+12, 18, 0xf59300)
		}
	} else if prof.IsBlocked {
		bx, by := x+av.x+56, sy+av.y+56
		box(bx, by, 24, 24, 12, p.bg)
		ico("Block_24_Line", bx+12, by+12, 16, p.err)
	}

	// Display name + edit icon (transparent until hovered per upstream tertiary-neutral)
	nameCY := primTop + 26
	displayName := trim(prof.bestName(), w-112-44, 18, 1)
	str(x+112, nameCY, 18, displayName, p.fg, 1)
	if !d.profileIsOA {
		ne := lay.nameEdit
		if ne.has(hx, hsy) {
			box(x+ne.x, sy+ne.y, ne.w, ne.h, ne.w/2, p.hover)
		}
		ico("Edit_1_24_Line", x+ne.x+ne.w/2, sy+ne.y+ne.h/2, 16, p.fg)
		if !d.profileSelf && prof.Alias != "" && prof.ZaloName != "" && prof.Alias != prof.ZaloName {
			str(x+112, nameCY+23, 12, trim("Tên Zalo: "+prof.ZaloName, w-128, 12, 0), p.sub, 0)
		}
	} else {
		subLabel := "Official Account"
		subInk := p.sub
		if d.oaVerified {
			subLabel = "Đã xác thực · Official Account"
			subInk = 0xd98200
		}
		str(x+112, nameCY+23, 12, trim(subLabel, w-128, 12, 0), subInk, 0)
	}

	// Peer / OA primary actions (.pi-primary-action-section)
	if d.profileIsOA {
		if prof.IsBlocked {
			us := lay.unblockStrip
			box(x+us.x, sy+us.y, us.w, us.h, 6, p.field)
			str(x+us.x+12, sy+us.y+us.h/2, 13, "Bạn đã chặn tin nhắn từ OA này", p.sub, 0)
			ub := lay.unblockBtn
			linkInk := p.link
			if ub.has(hx, hsy) {
				linkInk = p.linkHover
			}
			center(x+ub.x+ub.w/2, sy+ub.y+ub.h/2, 13, "Bỏ chặn OA", linkInk, 1)
			lw := width("Bỏ chặn OA", 13, 1)
			fill(x+ub.x+ub.w/2-lw/2, sy+ub.y+ub.h/2+8, lw, 1, linkInk)
		} else {
			pm := lay.primaryMain
			pmBg := socialTonalBtnBg()
			if pm.has(hx, hsy) {
				pmBg = p.btnTonalHover
			}
			box(x+pm.x, sy+pm.y, pm.w, pm.h, 4, pmBg)
			center(x+pm.x+pm.w/2, sy+pm.y+pm.h/2, 14, "Nhắn tin", socialTonalBtnFG(), 1)
		}
	} else if !d.profileSelf {
		if prof.IsBlocked {
			// Compact inline blocked strip ("Bạn đã chặn người này" + underlined "Bỏ chặn")
			us := lay.unblockStrip
			box(x+us.x, sy+us.y, us.w, us.h, 6, p.field)
			str(x+us.x+12, sy+us.y+us.h/2, 13, "Bạn đã chặn người này", p.sub, 0)
			ub := lay.unblockBtn
			linkInk := p.link
			if ub.has(hx, hsy) {
				linkInk = p.linkHover
			}
			center(x+ub.x+ub.w/2, sy+ub.y+ub.h/2, 13, "Bỏ chặn", linkInk, 1)
			lw := width("Bỏ chặn", 13, 1)
			fill(x+ub.x+ub.w/2-lw/2, sy+ub.y+ub.h/2+8, lw, 1, linkInk)
		} else {
			if !prof.IsFriend && lay.strangerWarn.h > 0 {
				sw := lay.strangerWarn
				box(x+sw.x, sy+sw.y, sw.w, sw.h, 6, p.warnBg)
				ico("Warning_24_Line", x+sw.x+16, sy+sw.y+sw.h/2, 16, p.warning)
				str(x+sw.x+32, sy+sw.y+sw.h/2, 12, trim("Người lạ · Cẩn trọng khi chia sẻ thông tin", sw.w-42, 12, 0), p.fg, 0)
			}
			if !prof.IsFriend && d.hasIncomingReq {
				sh := lay.sayHiBox
				box(x+sh.x, sy+sh.y, sh.w, sh.h, 5, p.border)
				box(x+sh.x+1, sy+sh.y+1, sh.w-2, sh.h-2, 4, p.bg)
				msg := d.incomingReqMsg
				if msg == "" {
					msg = "Xin chào, mình muốn kết bạn với bạn."
				}
				for idx, ln := range wrapText(msg, sh.w-24, 3) {
					str(x+sh.x+12, sy+sh.y+16+idx*18, 13, ln, p.fg, 0)
				}
				rj := lay.reqRejectBtn
				rjBg := p.tile
				if rj.has(hx, hsy) {
					rjBg = p.tileHover
				}
				box(x+rj.x, sy+rj.y, rj.w, rj.h, 4, rjBg)
				center(x+rj.x+rj.w/2, sy+rj.y+rj.h/2, 14, "Từ chối", p.fg, 1)

				ac := lay.reqAcceptBtn
				acBg := socialPrimaryBtnBg(true)
				if ac.has(hx, hsy) {
					acBg = p.btnPrimaryHover
				}
				box(x+ac.x, sy+ac.y, ac.w, ac.h, 4, acBg)
				center(x+ac.x+ac.w/2, sy+ac.y+ac.h/2, 14, "Đồng ý", socialPrimaryBtnFG(), 1)
			} else {
				pl := lay.primaryLeft
				pm := lay.primaryMain
				leftLabel := "Kết bạn"
				if prof.IsFriend {
					leftLabel = "Gọi điện"
					if d.slot < 0 {
						leftLabel = "Mời vào nhóm"
					}
				} else if prof.RequestSent {
					leftLabel = "Hủy kết bạn"
				}
				plBg := p.tile
				if pl.has(hx, hsy) {
					plBg = p.tileHover
				}
				box(x+pl.x, sy+pl.y, pl.w, pl.h, 4, plBg)
				center(x+pl.x+pl.w/2, sy+pl.y+pl.h/2, 14, leftLabel, p.fg, 1)

				pmBg := socialTonalBtnBg()
				if pm.has(hx, hsy) {
					pmBg = p.btnTonalHover
				}
				box(x+pm.x, sy+pm.y, pm.w, pm.h, 4, pmBg)
				center(x+pm.x+pm.w/2, sy+pm.y+pm.h/2, 14, "Nhắn tin", socialTonalBtnFG(), 1)
			}
		}
	}

	// Info card ("Thông tin cá nhân" / "Thông tin chi tiết" for OA)
	cardTop := sy + lay.infoCardY
	cardEnd := sy + lay.contentH + socialModalHdrH
	if !d.profileSelf && lay.photosCardY > 0 {
		cardEnd = sy + lay.photosCardY - 6
	} else if d.profileIsOA && lay.actionCardY > 0 {
		cardEnd = sy + lay.actionCardY - 6
	}
	fill(x, cardTop, w, max(0, cardEnd-cardTop), p.bg)
	infoTitle := "Thông tin cá nhân"
	if d.profileIsOA {
		infoTitle = "Thông tin chi tiết"
	}
	str(x+16, cardTop+20, 15, infoTitle, p.fg, 1)

	for _, row := range lay.infoRows {
		ry := sy + row.rect.y
		str(x+16, ry+12, 14, row.label, p.sub, 0)
		valInk := p.fg
		if row.linkURL != "" {
			valInk = p.link
			if row.rect.has(hx, hsy) {
				valInk = p.linkHover
			}
		} else if row.value == "Chưa cập nhật" || strings.Contains(row.value, "•") {
			valInk = p.soft
		}
		lines := wrapText(row.value, w-138, 4)
		for idx, ln := range lines {
			str(x+116, ry+12+idx*20, 14, ln, valInk, 0)
		}
		if row.editable {
			ico("Edit_1_24_Line", x+w-24, ry+12, 15, p.sub)
		}
		if row.sub != "" {
			subY := ry + max(26, len(lines)*20+6) + 2
			for idx, ln := range wrapText(row.sub, w-32, 3) {
				str(x+16, subY+idx*17, 12, ln, p.sub, 0)
			}
		}
	}

	if d.profileSelf {
		// Upstream Self Profile ends cleanly with 1px divider + full-width "Cập nhật" button.
		ub := lay.updateBtn
		fill(x+16, sy+ub.y-6, w-32, 1, p.lightLine)
		if ub.has(hx, hsy) {
			box(x+ub.x, sy+ub.y, ub.w, ub.h, 5, p.hover)
		}
		lbl := "Cập nhật"
		lw := width(lbl, 14, 1)
		ico("Edit_1_24_Line", x+ub.x+ub.w/2-lw/2-12, sy+ub.y+ub.h/2, 17, p.fg)
		str(x+ub.x+ub.w/2-lw/2+2, sy+ub.y+ub.h/2, 14, lbl, p.fg, 1)
	} else {
		// Shared Photos ("Hình ảnh") card (omitted on OA Profile)
		if lay.photosCardY > 0 {
			phTop := sy + lay.photosCardY
			phEnd := sy + lay.actionCardY - 6
			fill(x, phTop, w, max(0, phEnd-phTop), p.bg)
			str(x+16, phTop+19, 15, "Hình ảnh", p.fg, 1)
			if len(lay.photoCells) == 0 {
				center(x+w/2, phTop+38+42, 13, "Chưa có ảnh nào được chia sẻ", p.sub, 0)
			} else {
				for idx, cell := range lay.photoCells {
					tx, ty := x+cell.x, sy+cell.y
					box(tx, ty, cell.w, cell.h, 8, p.field)
					if idx < len(d.sharedPhotos) {
						if t := previewTexture(d.sharedPhotos[idx].Thumb); t != nil {
							src := rr(0, 0, t.w, t.h)
							dst := rr(tx, ty, cell.w, cell.h)
							check(api.RenderCopy(renderer, t.id, &src, &dst))
						} else {
							ico("Photo_24_Line", tx+cell.w/2, ty+cell.h/2, 24, p.sub)
						}
					}
					if cell.has(hx, hsy) {
						boxAlpha(tx, ty, cell.w, cell.h, 8, 0x000000, 32)
					}
				}
			}
		}

		// Peer action section (.pi-action-section) with hover feedback
		actTop := sy + lay.actionCardY
		actEnd := sy + lay.contentH + socialModalHdrH
		fill(x, actTop, w, max(0, actEnd-actTop), p.bg)
		for _, a := range lay.actions {
			ry := sy + a.rect.y
			if !a.disabled && a.rect.has(hx, hsy) {
				fill(x, ry, w, a.rect.h, p.hover)
			}
			ink := p.fg
			iconInk := p.sub
			if a.disabled {
				ink = p.soft
				iconInk = p.soft
			} else if a.danger {
				ink = p.err
				iconInk = p.err
			}
			ico(a.icon, x+28, ry+a.rect.h/2, 19, iconInk)
			str(x+52, ry+a.rect.h/2, 14, trim(a.label, w-80, 14, 0), ink, 0)
		}
	}

	if d.done != nil || d.oaDone != nil {
		box(x+16, sy+lay.contentH+8, w-32, 28, 4, p.field)
		center(x+w/2, sy+lay.contentH+22, 13, "Đang tải thông tin…", p.sub, 0)
	} else if d.profileErr != "" {
		center(x+w/2, sy+lay.retryBtn.y-12, 13, trim(d.profileErr, w-32, 13, 0), p.err, 0)
		rb := lay.retryBtn
		box(x+rb.x, sy+rb.y, rb.w, rb.h, 5, p.tile)
		center(x+rb.x+rb.w/2, sy+rb.y+rb.h/2, 14, "Thử lại", p.fg, 1)
	} else if d.msg != "" {
		box(x+16, y+h-36, w-32, 28, 5, p.bg)
		center(x+w/2, y+h-22, 13, trim(d.msg, w-40, 13, 0), p.err, 0)
	}

	if maxScroll > 0 {
		trackH := h - (socialModalHdrH + 12)
		thumbH := max(24, trackH*(h-socialModalHdrH)/lay.contentH)
		thumbY := y + socialModalHdrH + 6 + (trackH-thumbH)*d.profileScroll/maxScroll
		box(x+w-6, thumbY, 4, thumbH, 2, p.line)
	}
	unclip()
}

func (d *socialDialog) drawProfileAvatar(prof *profileRecord, ax, ay, size int) {
	if strings.HasPrefix(prof.Avatar, "sample:") {
		if idx, err := strconv.Atoi(strings.TrimPrefix(prof.Avatar, "sample:")); err == nil {
			avatar(idx, ax, ay, size)
			return
		}
	}
	if d.profileSelf && local != nil {
		avatar(14, ax, ay, size)
		return
	}
	if !d.profileSelf && local != nil && d.slot >= 0 && d.slot < len(people) {
		user(d.slot, ax, ay, size)
		return
	}
	if prof.Avatar != "" && photos != nil && photos.show(prof.Avatar, ax, ay, size) {
		return
	}
	socialFallbackAvatar(prof.UID.String(), prof.bestName(), ax, ay, size)
}

func (d *socialDialog) drawEditProfile() {
	p := theme
	b := d.bounds()
	x, y, w, h := b.x, b.y, b.w, b.h
	lay := d.computeEditProfileLayout(b)

	socialCurtain()
	socialModalBox(x, y, w, h)
	socialModalHeader(x, y, w, "Cập nhật thông tin cá nhân", true)

	drawBoxInput := func(r socialRect, field, val, hint, errMsg string) {
		edge := p.line
		focused := d.field == field && d.done == nil
		if errMsg != "" {
			edge = p.err
		} else if d.field == field {
			edge = p.accent
		}
		box(x+r.x, y+r.y, r.w, r.h, 5, edge)
		box(x+r.x+1, y+r.y+1, r.w-2, r.h-2, 4, p.bg)
		composing := focused && d.preedit != ""
		maxW := max(16, r.w-22)
		if val == "" && !composing {
			v := trim(hint, maxW, 14, 0)
			str(x+r.x+10, y+r.y+r.h/2, 14, v, p.soft, 0)
			if focused {
				fill(x+r.x+10, y+r.y+9, 1, 18, p.fg)
			}
		} else if composing {
			pre := trim(d.preedit, maxW, 14, 0)
			preW := width(pre, 14, 0)
			base := ""
			if val != "" && !d.allSelected {
				base = trim(val, max(0, maxW-preW), 14, 0)
			}
			baseW := width(base, 14, 0)
			if base != "" {
				str(x+r.x+10, y+r.y+r.h/2, 14, base, p.fg, 0)
			}
			str(x+r.x+10+baseW, y+r.y+r.h/2, 14, pre, p.fg, 0)
			fill(x+r.x+10+baseW, y+r.y+r.h/2+8, max(1, preW), 1, p.accent)
			fill(x+r.x+10+baseW+preW, y+r.y+9, 1, 18, p.fg)
		} else {
			v := trim(val, maxW, 14, 0)
			vw := width(v, 14, 0)
			if focused && d.allSelected && vw > 0 {
				fill(x+r.x+10, y+r.y+9, vw, 18, shade(0xb6d9ff, 0x285484))
			}
			str(x+r.x+10, y+r.y+r.h/2, 14, v, p.fg, 0)
			if focused {
				fill(x+r.x+10+vw, y+r.y+9, 1, 18, p.fg)
			}
		}
		if errMsg != "" {
			str(x+r.x, y+r.y+r.h+12, 12, trim(errMsg, r.w, 12, 0), p.err, 0)
		}
	}

	// Tên hiển thị
	str(x+16, y+78, 14, "Tên hiển thị", p.fg, 0)
	drawBoxInput(lay.nameBox, "editName", d.editName, "Nhập tên hiển thị", d.editNameErr)

	// Section: Thông tin cá nhân
	str(x+16, y+174, 15, "Thông tin cá nhân", p.fg, 1)

	// Gender radio buttons (Nam / Nữ)
	drawRadio := func(r socialRect, label string, checked bool) {
		icon := "radio-unchecked"
		ink := p.soft
		if checked {
			icon = "radio-checked"
			ink = p.accent
		}
		ico(icon, x+r.x+10, y+r.y+r.h/2, 20, ink)
		str(x+r.x+28, y+r.y+r.h/2, 14, label, p.fg, 0)
	}
	drawRadio(lay.maleRadio, "Nam", d.editGender == 0)
	drawRadio(lay.femaleRadio, "Nữ", d.editGender == 1)

	// Ngày sinh: 3 side-by-side dropdowns (Ngày / Tháng / Năm)
	d.syncDOBPartsFromString()
	hx, hy := d.cursorInDialog(b)
	str(x+16, y+254, 14, "Ngày sinh", p.fg, 0)
	drawDOBSelect := func(r socialRect, text string, active bool) {
		edge := p.line
		if d.editDOBErr != "" {
			edge = p.err
		} else if active || r.has(hx, hy) {
			edge = p.accent
		}
		box(x+r.x, y+r.y, r.w, r.h, 5, edge)
		box(x+r.x+1, y+r.y+1, r.w-2, r.h-2, 4, p.bg)
		str(x+r.x+10, y+r.y+r.h/2, 14, text, p.fg, 0)
		ico("Chevron_Down_24_Line", x+r.x+r.w-14, y+r.y+r.h/2, 14, p.sub)
	}
	drawDOBSelect(lay.dobDay, fmt.Sprintf("%02d", d.editDay), d.dobMenu == "day")
	drawDOBSelect(lay.dobMonth, fmt.Sprintf("%02d", d.editMonth), d.dobMenu == "month")
	drawDOBSelect(lay.dobYear, fmt.Sprintf("%04d", d.editYear), d.dobMenu == "year")
	if d.editDOBErr != "" {
		str(x+16, y+318, 12, trim(d.editDOBErr, w-32, 12, 0), p.err, 0)
	}

	// Status / server error
	if d.done != nil {
		str(x+16, y+h-82, 13, "Đang cập nhật thông tin…", p.sub, 0)
	} else if d.msg != "" {
		str(x+16, y+h-82, 13, trim(d.msg, w-32, 13, 0), p.err, 0)
	}

	// Sticky footer (.pi-footer-section, 68px)
	fill(x, y+h-68, w, 1, p.line)
	cb := lay.cancelBtn
	cbBg := p.tile
	if cb.has(hx, hy) {
		cbBg = p.tileHover
	}
	box(x+cb.x, y+cb.y, cb.w, cb.h, 5, cbBg)
	center(x+cb.x+cb.w/2, y+cb.y+cb.h/2, 14, "Hủy", p.fg, 1)

	sb := lay.submitBtn
	canSubmit := d.done == nil && d.profileEditDirty() && strings.TrimSpace(d.editName) != ""
	sbBg := socialPrimaryBtnBg(canSubmit)
	if canSubmit && sb.has(hx, hy) {
		sbBg = p.btnPrimaryHover
	}
	box(x+sb.x, y+sb.y, sb.w, sb.h, 4, sbBg)
	center(x+sb.x+sb.w/2, y+sb.y+sb.h/2, 14, "Cập nhật", socialPrimaryBtnFG(), 1)

	// Open DOB dropdown menu above modal content
	if d.dobMenu != "" {
		mr := d.dobDropdownRect(lay, d.dobMenu)
		items := d.dobDropdownItems(d.dobMenu)
		drawOverlayShadow(x+mr.x, y+mr.y, mr.w, mr.h, 6)
		box(x+mr.x-1, y+mr.y-1, mr.w+2, mr.h+2, 7, p.border)
		box(x+mr.x, y+mr.y, mr.w, mr.h, 6, p.bg)
		clipPush(x+mr.x, y+mr.y+4, mr.w, mr.h-8)
		curVal := d.editDay
		if d.dobMenu == "month" {
			curVal = d.editMonth
		} else if d.dobMenu == "year" {
			curVal = d.editYear
		}
		for i, val := range items {
			ry := mr.y + 4 + i*32 - d.dobMenuScroll
			if ry+32 < mr.y || ry > mr.y+mr.h {
				continue
			}
			itemR := socialRect{mr.x + 4, ry, mr.w - 8, 30}
			if val == curVal {
				box(x+itemR.x, y+itemR.y, itemR.w, itemR.h, 4, p.selected)
			} else if itemR.has(hx, hy) {
				box(x+itemR.x, y+itemR.y, itemR.w, itemR.h, 4, p.hover)
			}
			lbl := fmt.Sprintf("%02d", val)
			if d.dobMenu == "year" {
				lbl = fmt.Sprintf("%04d", val)
			}
			str(x+itemR.x+10, y+itemR.y+15, 13, lbl, p.fg, 0)
		}
		clipPop()
	}
}

func (d *socialDialog) drawAvatarHistory() {
	p := theme
	b := d.bounds()
	x, y, w, h := b.x, b.y, b.w, b.h
	lay := d.computeAvatarLayout(b)
	maxScroll := max(0, lay.contentH-lay.bodyH)
	d.avatarScroll = max(0, min(maxScroll, d.avatarScroll))
	sy := y - d.avatarScroll
	footerTop := y + h - 68
	hx, hy := d.cursorInDialog(b)
	hsy := hy + d.avatarScroll

	socialCurtain()
	socialModalBox(x, y, w, h)
	socialModalHeader(x, y, w, "Cập nhật ảnh đại diện", d.backMode != "")

	// Scrollable body
	clip(x, y+socialModalHdrH, w, lay.bodyH)
	ub := lay.uploadBtn
	ubBg := socialTonalBtnBg()
	if ub.has(hx, hsy) {
		ubBg = p.btnTonalHover
	}
	box(x+ub.x, sy+ub.y, ub.w, ub.h, 4, ubBg)
	upLbl := "Tải lên từ máy tính"
	upW := width(upLbl, 14, 1)
	ico("Photo_24_Line", x+ub.x+ub.w/2-upW/2-14, sy+ub.y+ub.h/2, 20, socialTonalBtnFG())
	str(x+ub.x+ub.w/2-upW/2+2, sy+ub.y+ub.h/2, 14, upLbl, socialTonalBtnFG(), 1)

	str(x+16, sy+socialModalHdrH+80, 15, "Ảnh đại diện của tôi", p.fg, 1)

	if len(d.avatars) > 0 {
		for i, item := range d.avatars {
			cell := lay.cells[i]
			cx, cy := x+cell.x, sy+cell.y
			if i == d.avatarSelected {
				box(cx-3, cy-3, cell.w+6, cell.h+6, (cell.w+6)/2, p.accent)
				box(cx-1, cy-1, cell.w+2, cell.h+2, (cell.w+2)/2, p.bg)
			} else {
				box(cx-1, cy-1, cell.w+2, cell.h+2, (cell.w+2)/2, p.line)
			}
			drawn := false
			if strings.HasPrefix(item.ThumbURL, "sample:") {
				if idx, err := strconv.Atoi(strings.TrimPrefix(item.ThumbURL, "sample:")); err == nil {
					avatar(idx, cx, cy, cell.w)
					drawn = true
				}
			} else if photos != nil && photos.show(item.ThumbURL, cx, cy, cell.w) {
				drawn = true
			}
			if !drawn {
				box(cx, cy, cell.w, cell.h, cell.w/2, p.tile)
				ico("Photo_24_Line", cx+cell.w/2, cy+cell.h/2, 22, p.sub)
			}
			// Hover-reveal corner delete badge (.au-avatar-item:hover > .au-avatar-item__close-btn)
			badge := lay.deleteBadges[i]
			if cell.has(hx, hsy) || badge.has(hx, hsy) {
				box(x+badge.x, sy+badge.y, badge.w, badge.h, badge.w/2, p.line)
				box(x+badge.x+1, sy+badge.y+1, badge.w-2, badge.h-2, (badge.w-2)/2, p.bg)
				ico("Close_24_Line", x+badge.x+badge.w/2, sy+badge.y+badge.h/2, 12, p.fg)
			}
		}
		if d.avatarPage > 0 {
			pb := lay.prevPageBtn
			box(x+pb.x, sy+pb.y, pb.w, pb.h, 5, p.tile)
			center(x+pb.x+pb.w/2, sy+pb.y+pb.h/2, 13, "Trang trước", p.fg, 1)
		}
		if d.avatarHasMore {
			nb := lay.nextPageBtn
			box(x+nb.x, sy+nb.y, nb.w, nb.h, 5, p.tile)
			center(x+nb.x+nb.w/2, sy+nb.y+nb.h/2, 13, "Trang tiếp", p.fg, 1)
		}
	} else if d.done != nil {
		center(x+w/2, sy+lay.gridTop+44, 14, "Đang tải ảnh đại diện…", p.sub, 0)
	} else if d.avatarErr != "" {
		center(x+w/2, sy+lay.gridTop+32, 14, trim(d.avatarErr, w-36, 14, 0), p.err, 0)
		rb := lay.retryBtn
		box(x+rb.x, sy+rb.y, rb.w, rb.h, 5, p.tile)
		center(x+rb.x+rb.w/2, sy+rb.y+rb.h/2, 14, "Thử lại", p.fg, 1)
	} else {
		// Empty state illustration + copy
		box(x+w/2-42, sy+lay.gridTop+20, 84, 84, 42, p.field)
		ico("User_24_Line", x+w/2, sy+lay.gridTop+62, 38, p.soft)
		center(x+w/2, sy+lay.gridTop+124, 14, "Bạn chưa cập nhật ảnh đại diện nào", p.sub, 0)
	}
	unclip()

	// Single-row sticky footer (.au-submit-cta__container: Chia sẻ lên nhật ký | Hủy + Cập nhật)
	fill(x, footerTop, w, 1, p.line)
	pf := lay.postFeedToggle
	chkIcon := "ic_checkbox_normal"
	chkInk := p.sub
	if d.avatarPostFeed {
		chkIcon = "ic_checkbox_selected"
		chkInk = p.accent
	}
	ico(chkIcon, x+pf.x+10, y+pf.y+pf.h/2, 18, chkInk)
	str(x+pf.x+28, y+pf.y+pf.h/2, 13, "Chia sẻ lên nhật ký", p.fg, 0)

	if d.msg != "" && d.done == nil {
		str(x+16, footerTop-14, 12, trim(d.msg, w-32, 12, 0), p.err, 0)
	}

	cb := lay.cancelBtn
	cbBg := p.tile
	if cb.has(hx, hy) {
		cbBg = p.tileHover
	}
	box(x+cb.x, y+cb.y, cb.w, cb.h, 4, cbBg)
	center(x+cb.x+cb.w/2, y+cb.y+cb.h/2, 14, "Hủy", p.fg, 1)

	hasSel := d.avatarSelected >= 0 && d.avatarSelected < len(d.avatars) && d.done == nil
	rb := lay.reuseBtn
	rbBg := socialPrimaryBtnBg(hasSel)
	if hasSel && rb.has(hx, hy) {
		rbBg = p.btnPrimaryHover
	}
	box(x+rb.x, y+rb.y, rb.w, rb.h, 4, rbBg)
	center(x+rb.x+rb.w/2, y+rb.y+rb.h/2, 14, "Cập nhật", socialPrimaryBtnFG(), 1)
}

func (d *socialDialog) drawAvatarCrop() {
	p := theme
	b := d.bounds()
	x, y, w, h := b.x, b.y, b.w, b.h
	hx, hy := d.cursorInDialog(b)

	socialCurtain()
	socialModalBox(x, y, w, h)
	socialModalHeader(x, y, w, "Cập nhật ảnh đại diện", true)

	// Circular crop viewport
	stageH := max(260, h-socialModalHdrH-130)
	fill(x, y+socialModalHdrH, w, stageH, 0x16191d)
	dia := min(240, stageH-40)
	cx, cy := x+w/2, y+socialModalHdrH+stageH/2
	box(cx-dia/2-2, cy-dia/2-2, dia+4, dia+4, (dia+4)/2, white)
	box(cx-dia/2, cy-dia/2, dia, dia, dia/2, p.field)
	ico("Photo_24_Line", cx, cy-12, 42, p.accent)
	center(cx, cy+26, 13, trim(d.cropName, dia-24, 13, 0), p.fg, 0)

	// Scale slider bar (- [====] +)
	zoomY := y + h - 98
	minusR := socialRect{w/2 - 120, h - 114, 32, 32}
	plusR := socialRect{w/2 + 88, h - 114, 32, 32}
	box(x+minusR.x, y+minusR.y, minusR.w, minusR.h, 16, p.tile)
	center(x+minusR.x+16, y+minusR.y+16, 16, "-", p.fg, 1)
	fill(x+w/2-76, zoomY-2, 152, 4, p.line)
	frac := max(0.0, min(1.0, (d.cropZoom-1.0)/2.0))
	knobX := x + w/2 - 76 + int(frac*152)
	fill(x+w/2-76, zoomY-2, knobX-(x+w/2-76), 4, p.accent)
	circle(knobX-7, zoomY-7, 14, p.accent)
	box(x+plusR.x, y+plusR.y, plusR.w, plusR.h, 16, p.tile)
	center(x+plusR.x+16, y+plusR.y+16, 16, "+", p.fg, 1)

	fill(x, y+h-68, w, 1, p.line)
	cancelR := socialRect{w - 196, h - 52, 76, 36}
	submitR := socialRect{w - 112, h - 52, 96, 36}
	cbg := p.tile
	if cancelR.has(hx, hy) {
		cbg = p.tileHover
	}
	box(x+cancelR.x, y+cancelR.y, cancelR.w, cancelR.h, 4, cbg)
	center(x+cancelR.x+cancelR.w/2, y+cancelR.y+cancelR.h/2, 14, "Hủy", p.fg, 1)

	sbg := socialPrimaryBtnBg(true)
	if submitR.has(hx, hy) {
		sbg = p.btnPrimaryHover
	}
	box(x+submitR.x, y+submitR.y, submitR.w, submitR.h, 4, sbg)
	center(x+submitR.x+submitR.w/2, y+submitR.y+submitR.h/2, 14, "Cập nhật", socialPrimaryBtnFG(), 1)
}

func (d *socialDialog) drawMultiInviteResult() {
	p := theme
	b := d.bounds()
	x, y, w, h := b.x, b.y, b.w, b.h
	okCount, failCount, unconfCount := multiInviteCounts(d.inviteResults)

	socialCurtain()
	socialModalBox(x, y, w, h)
	socialModalHeader(x, y, w, "Kết quả mời vào nhóm", d.backMode != "")

	// Target & 3-bucket summary bar (Thành công / Thất bại / Chưa xác nhận)
	str(x+18, y+68, 14, trim("Liên hệ: "+d.inviteTargetNm, w-36, 14, 1), p.fg, 1)
	okInk := socialSuccessFG()
	warnInk := socialWarningFG()
	summaryX := x + 18
	s1 := fmt.Sprintf("Thành công: %d", okCount)
	s2 := fmt.Sprintf("Thất bại: %d", failCount)
	s3 := fmt.Sprintf("Chưa xác nhận: %d", unconfCount)
	str(summaryX, y+95, 13, s1, okInk, 1)
	summaryX += width(s1, 13, 1) + 16
	str(summaryX, y+95, 13, s2, p.err, 1)
	summaryX += width(s2, 13, 1) + 16
	str(summaryX, y+95, 13, s3, warnInk, 1)
	fill(x, y+110, w, 1, p.lightLine)

	// Per-group result rows
	d.offset = max(0, min(max(0, len(d.inviteResults)-b.count), d.offset))
	for j := d.offset; j < min(len(d.inviteResults), d.offset+b.count); j++ {
		e := d.inviteResults[j]
		ry := y + b.list + (j-d.offset)*54
		cy := ry + 27
		iconName := "icon_attention_circle"
		badgeInk := warnInk
		switch e.Status {
		case inviteSucceeded:
			iconName = "check_success"
			badgeInk = okInk
		case inviteFailed:
			iconName = "ic-error"
			badgeInk = p.err
		}
		ico(iconName, x+28, cy, 20, badgeInk)
		str(x+50, cy-9, 14, trim(e.GroupName, w-72, 14, 1), p.fg, 1)
		str(x+50, cy+11, 12, trim(e.Detail, w-72, 12, 0), badgeInk, 0)
		fill(x+50, ry+53, w-66, 1, p.lightLine)
	}
	if len(d.inviteResults) > b.count {
		span := b.count * 54
		thumb := max(18, span*b.count/len(d.inviteResults))
		box(x+w-8, y+b.list+d.offset*(span-thumb)/(len(d.inviteResults)-b.count), 4, thumb, 2, p.line)
	}

	if d.done != nil {
		str(x+18, y+h-78, 13, "Đang thử mời lại…", p.sub, 0)
	} else if d.msg != "" {
		str(x+18, y+h-78, 13, trim(d.msg, w-36, 13, 0), p.err, 0)
	}

	fill(x, y+h-65, w, 1, p.line)
	if retryN := failCount + unconfCount; retryN > 0 {
		box(x+w-274, y+h-51, 128, 36, 5, p.tile)
		center(x+w-210, y+h-33, 14, fmt.Sprintf("Thử lại (%d)", retryN), p.fg, 1)
	}
	box(x+w-136, y+h-51, 118, 36, 4, socialPrimaryBtnBg(true))
	center(x+w-77, y+h-33, 14, "Đóng", socialPrimaryBtnFG(), 1)
}

func (d *socialDialog) textInputRect() (rect, bool) {
	if d == nil || d.done != nil {
		return rect{}, false
	}
	ptr, _ := d.activeFieldPtr()
	if ptr == nil {
		return rect{}, false
	}
	b := d.bounds()
	x, y, w := b.x, b.y, b.w
	text := *ptr
	if d.allSelected && d.preedit != "" {
		text = ""
	}
	shown := text + d.preedit
	switch d.mode {
	case "editProfile":
		lay := d.computeEditProfileLayout(b)
		r := lay.nameBox
		dx := min(max(0, r.w-22), width(shown, 14, 0))
		return rr(x+r.x+10+dx, y+r.y+9, 2, 18), true
	case "lookup":
		if d.field == "note" && d.person != nil && d.person.IsFr == 0 {
			dx := min(max(0, w-48), width(shown, 14, 0))
			return rr(x+22+dx, y+218, 2, 18), true
		}
		dx := min(max(0, w-108), width(shown, 14, 0))
		return rr(x+56+dx, y+82, 2, 18), true
	case "editStatus":
		dx := min(max(0, w-44), width(shown, 14, 0))
		return rr(x+20+dx, y+107, 2, 18), true
	case "editAlias":
		dx := min(max(0, w-44), width(shown, 14, 0))
		return rr(x+20+dx, y+105, 2, 18), true
	default:
		if d.mode == "create" && d.field == "name" {
			dx := min(max(0, w-98), width(shown, 14, 0))
			return rr(x+75+dx, y+75, 2, 18), true
		}
		if d.listMode() {
			dx := min(max(0, w-102), width(shown, 14, 0))
			return rr(x+53+dx, y+b.list-69, 2, 18), true
		}
		dx := min(max(0, w-44), width(shown, 14, 0))
		return rr(x+20+dx, y+86, 2, 18), true
	}
}
