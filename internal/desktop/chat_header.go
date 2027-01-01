package desktop

import (
	"fmt"
	"strconv"
	"time"

	"zalo-go/internal/inbox"
)

type headerActionKind uint8

const (
	hdrActInfo headerActionKind = iota + 1
	hdrActSearch
	hdrActVideoCall
	hdrActVoiceCall
	hdrActAddMember
)

type headerActionBtn struct {
	kind     headerActionKind
	icon     string
	tooltip  string
	rect     rect
	cx, cy   int
	active   bool
	disabled bool
}

var (
	hdrPaneX         int
	hdrPaneW         int
	hdrDrawW         int
	hdrDrawTopY      int
	hdrDrawInfoOpen  bool
	hdrLastSlot      int = -1
	hdrBackRect      rect
	hdrAvatarRect    rect
	hdrE2EERect      rect
	hdrTitleRect     rect
	hdrTitleEditRect rect
	hdrMemberRect    rect
	hdrLabelRect     rect
	hdrActionRects   []headerActionBtn

	hdrMemberTooltip string
	hdrMemberIsMut   bool
	hdrLabelTooltip  string

	hdrHoverX     int
	hdrHoverY     int
	hdrHasHover   bool
	hdrPressedKey string

	// Optional hooks for compact single-pane navigation (wired by shell/tests).
	headerCompactBackFn      func() bool
	headerCompactBackClickFn func()
)

func resetChatHeaderRects() {
	hdrBackRect = rect{}
	hdrAvatarRect = rect{}
	hdrE2EERect = rect{}
	hdrTitleRect = rect{}
	hdrTitleEditRect = rect{}
	hdrMemberRect = rect{}
	hdrLabelRect = rect{}
	hdrActionRects = hdrActionRects[:0]
	hdrMemberTooltip = ""
	hdrMemberIsMut = false
	hdrLabelTooltip = ""
}

func isCompactHeaderBackVisible(x int) bool {
	if headerCompactBackFn != nil {
		return headerCompactBackFn()
	}
	return W > 0 && W <= 880 && x <= navW+2
}

func headerRowForSlot(slot int) (inbox.Row, bool) {
	if groups != nil && slot >= 0 && slot < len(groups.rows) {
		return groups.rows[slot], true
	}
	return inbox.Row{}, false
}

func headerIsDirect(slot int, row inbox.Row, hasRow bool) bool {
	if hasRow {
		return row.Direct
	}
	if slot >= 0 && slot < len(people) {
		return people[slot].count == 0
	}
	return true
}

func headerMemberCount(slot int, row inbox.Row, hasRow bool) int {
	if hasRow && row.Members > 0 {
		return row.Members
	}
	if slot >= 0 && slot < len(people) && people[slot].count > 0 {
		return people[slot].count
	}
	return 0
}

func headerIsCommunity(row inbox.Row, hasRow bool) bool {
	if !hasRow || row.Direct {
		return false
	}
	return row.IsCommunity || isCommunityThread(row.ID)
}

func headerCanEditTitle(slot int, row inbox.Row, hasRow bool) bool {
	if isCloudThreadSlot(slot) {
		return false
	}
	if hasRow {
		if row.Left || isThreadOARow(row) || isThreadBotRow(row) {
			return false
		}
		if row.Direct {
			return true
		}
		pol := policyForThread(row.ID)
		if pol.KnownGroup && pol.Setting.BlockName != 0 && !isAdminRole(pol.Role) {
			return false
		}
		return true
	}
	return slot >= 0 && slot < len(people)
}

// headerActionButtons computes the single canonical right-to-left slice of
// visible Chat Header action buttons (32x32, 36px pitch, r=3). Used for
// rendering, hover hit-testing, tooltips, click dispatch, and dynamic titleMaxW
// so hidden buttons can NEVER leave ghost click hitboxes.
func headerActionButtons(slot, right int) []headerActionBtn {
	row, hasRow := headerRowForSlot(slot)
	isCloud := isCloudThreadSlot(slot)
	isLeft := hasRow && row.Left
	direct := headerIsDirect(slot, row, hasRow)
	isBlocked := hasRow && isThreadBlockedRow(row)
	isOA := hasRow && isThreadOARow(row)
	isBot := hasRow && isThreadBotRow(row)
	isComm := headerIsCommunity(row, hasRow)
	isFriend := direct && (!live || !hasRow || row.Friend) && !isCloud && !isOA && !isBot && !isBlocked && !isLeft
	memberCount := headerMemberCount(slot, row, hasRow)
	inOtherCall := activeCall != nil

	cy := mainContentTopY() + headerH/2
	cx := right - pcHeaderPadX - pcBtnMdH/2 // right - 32
	const pitch = 36

	out := make([]headerActionBtn, 0, 5)
	add := func(kind headerActionKind, icon, tip string, active, disabled bool) {
		r := rr(cx-pcBtnMdH/2, cy-pcBtnMdH/2, pcBtnMdH, pcBtnMdH)
		out = append(out, headerActionBtn{
			kind:     kind,
			icon:     icon,
			tooltip:  tip,
			rect:     r,
			cx:       cx,
			cy:       cy,
			active:   active,
			disabled: disabled,
		})
		cx -= pitch
	}

	// 1. Right Info Panel — ALWAYS shown.
	infoIcon := "outline-right-bar"
	if infoOpen {
		infoIcon = "outline-right-bar-active"
	}
	add(hdrActInfo, infoIcon, "Thông tin hội thoại", infoOpen, false)

	// 2. Search in Chat — all threads EXCEPT Left/Kicked.
	if !isLeft {
		add(hdrActSearch, "outline-search", "Tìm kiếm tin nhắn", searchInChat, false)
	}

	// 3. Video Call — 1-1 Friend OR normal Group with <= 20 members (NEVER Community/Stranger/OA/Cloud/Blocked/Left).
	showVideo := isFriend || (!direct && !isComm && !isLeft && memberCount <= 20)
	if showVideo {
		tip := "Cuộc gọi video"
		if inOtherCall {
			tip = "Bạn đang ở trong một cuộc gọi khác"
		}
		add(hdrActVideoCall, "icon-outline-video", tip, false, inOtherCall)
	}

	// 4. Voice Call — 1-1 Friend ONLY.
	if isFriend {
		tip := "Cuộc gọi thoại"
		if inOtherCall {
			tip = "Bạn đang ở trong một cuộc gọi khác"
		}
		add(hdrActVoiceCall, "outline-call", tip, false, inOtherCall)
	}

	// 5. Add Member — Group or Community (NOT Left).
	if !direct && !isLeft {
		ic := "Group_Create_24_Line"
		addTip := "Thêm bạn vào nhóm"
		if isComm {
			ic = "Community_Create_24_Line"
			addTip = "Thêm bạn vào cộng đồng"
		}
		add(hdrActAddMember, ic, addTip, false, false)
	}

	return out
}

func headerActionKey(k headerActionKind) string {
	switch k {
	case hdrActInfo:
		return "hdr:info"
	case hdrActSearch:
		return "hdr:search"
	case hdrActVideoCall:
		return "hdr:video"
	case hdrActVoiceCall:
		return "hdr:voice"
	case hdrActAddMember:
		return "hdr:add"
	default:
		return ""
	}
}

func drawHeaderActionButtonV2(btn headerActionBtn, hovered, pressed bool) {
	p := theme
	ink := p.iconPrimary
	bx, by, bw, bh := int(btn.rect.X), int(btn.rect.Y), int(btn.rect.W), int(btn.rect.H)
	switch {
	case btn.disabled:
		ink = p.fgDisabled
		if p == night {
			ink = p.badgeMuted
		}
	case btn.active:
		bg := uint32(0xe5f1ff)
		if p == night {
			bg = 0x002152 // upstream --button-tertiary-neutral-focus-bg Dark
		}
		box(bx, by, bw, bh, pcBtnR, bg)
		ink = p.accent
	case pressed:
		bg := uint32(0xd4d7de) // upstream --button-tertiary-neutral-pressed Light
		if p == night {
			bg = 0x1d2025 // upstream --button-tertiary-neutral-pressed Dark
		}
		box(bx, by, bw, bh, pcBtnR, bg)
	case hovered:
		bg := uint32(0xe5e7eb) // upstream --button-tertiary-neutral-hover Light
		if p == night {
			bg = 0x38404a // upstream --button-tertiary-neutral-hover Dark
		}
		box(bx, by, bw, bh, pcBtnR, bg)
	}
	ico(btn.icon, btn.cx, btn.cy, 20, ink)
}

func drawGroupCollageAvatar(row inbox.Row, slot, x, y, d int) bool {
	if !live || len(row.MemberAvatars) < 2 {
		return false
	}
	p := theme
	n := len(row.MemberAvatars)
	memberCount := headerMemberCount(slot, row, true)
	drawMini := func(idx, mx, my, md int) {
		link := sanitizeAvatarURL(row.MemberAvatars[idx])
		owner := fmt.Sprintf("grp:%s:%d", row.ID.String(), idx)
		if photos == nil || !photos.showOwner(owner, link, mx, my, md) {
			drawFallbackAvatar(owner, "", mx, my, md)
		}
		circleStroke(mx, my, md, p.bg, 255)
	}
	switch {
	case n == 2:
		md := max(16, d*2/3) // 32px for 48px avatar
		drawMini(0, x, y+d-md, md)
		drawMini(1, x+d-md, y, md)
	case n == 3:
		md := max(14, d*7/12) // 28px for 48px avatar
		drawMini(0, x+(d-md)/2, y, md)
		drawMini(1, x, y+d-md, md)
		drawMini(2, x+d-md, y+d-md, md)
	default:
		md := max(14, d*13/24) // 26px for 48px avatar
		drawMini(0, x, y, md)
		drawMini(1, x+d-md, y, md)
		drawMini(2, x, y+d-md, md)
		if memberCount > 4 {
			rx, ry := x+d-md, y+d-md
			box(rx, ry, md, md, md/2, p.tile)
			center(rx+md/2, ry+md/2, max(10, md*42/100), strconv.Itoa(memberCount), p.fg, 1)
			circleStroke(rx, ry, md, p.bg, 255)
		} else {
			drawMini(3, x+d-md, y+d-md, md)
		}
	}
	return true
}

func drawHeaderAvatarOverlays(row inbox.Row, hasRow, isCloud, isFriend, isBlocked, isOAVerified bool, ax, ay int, now time.Time) {
	p := theme
	if isBlocked {
		bx, by := ax+avaL-15, ay+avaL-15
		circle(bx, by, 16, p.bg)
		ico("Block_24_Line", bx+8, by+8, 16, p.err)
		return
	}
	if isOAVerified {
		vx, vy := ax+avaL-16, ay+avaL-16
		circle(vx, vy, 16, p.bg)
		if !drawPCAsset("Verified_24_Filled", vx, vy, 16, 16) {
			ico("Verified_24_Filled", vx+8, vy+8, 16, 0xf59300)
		}
		return
	}
	if hasRow && !isCloud && policyForThread(row.ID).AutoDeleteMS > 0 {
		tx, ty := ax+avaL-15, ay+avaL-15
		circle(tx, ty, 17, p.iconPrimary)
		ico("Stopwatch_16_Line", tx+8, ty+8, 14, p.bg)
		return
	}
	if isFriend && hasRow && (row.Online || isPeerOnline(row.ID, now)) {
		// 12x12 green dot (#37B361 / #6ACD8B) with 1.5px background ring.
		dx, dy := ax+avaL-12, ay+avaL-12
		circle(dx-2, dy-2, 16, p.bg)
		circle(dx, dy, 12, p.onlineDot)
	}
}

func drawHeaderLabelChip(slot int, tagColor uint32, tx, subY, maxRight int, hoverX, hoverY int, hasHover bool) {
	if tx+20 >= maxRight {
		return
	}
	p := theme
	if tagColor != 0 {
		ln := threadLabelName(slot)
		iconW := 16
		labelW := 0
		shown := ""
		if ln != "" && tx+iconW+6 < maxRight {
			shown = trim(ln, max(24, maxRight-tx-iconW-6), pcFontSmall, 0)
			labelW = width(shown, pcFontSmall, 0) + 5
		}
		hdrLabelRect = rr(tx, subY-10, iconW+labelW, 20)
		hdrLabelTooltip = ln
		if hdrLabelTooltip == "" {
			hdrLabelTooltip = "Phân loại"
		}
		ico("solid-tag", tx+8, subY, 16, tagColor)
		if shown != "" {
			str(tx+iconW+5, subY, pcFontSmall, shown, p.fg, 0)
		}
		return
	}
	// Upstream: unlabeled threads render icon-only outline-tag (NO literal "Phân loại" text!).
	hdrLabelRect = rr(tx, subY-10, 20, 20)
	hdrLabelTooltip = "Phân loại"
	ink := p.sub
	if hasHover && timelineRectContains(hdrLabelRect, hoverX, hoverY) {
		ink = p.accent
	}
	ico("outline-tag", tx+9, subY, 16, ink)
}

func setChatHeaderPressed(x, y int, down bool) {
	if !down {
		hdrPressedKey = ""
		return
	}
	if hdrBackRect.W > 0 && timelineRectContains(hdrBackRect, x, y) {
		hdrPressedKey = "hdr:back"
		return
	}
	for _, btn := range hdrActionRects {
		if !btn.disabled && timelineRectContains(btn.rect, x, y) {
			hdrPressedKey = headerActionKey(btn.kind)
			return
		}
	}
	hdrPressedKey = ""
}

// drawChatHeaderV2 renders the complete Zalo PC 68px Chat Header (#header)
// across all 8 thread variants, avatar overlays, hover alias pencil, E2EE lock,
// compact back button, and canonical right-to-left action buttons.
func drawChatHeaderV2(x, y, w, h int) {
	hdrPaneX = x
	hdrPaneW = w
	hdrDrawW = W
	hdrDrawTopY = y
	hdrDrawInfoOpen = infoOpen
	hdrLastSlot = selected
	resetChatHeaderRects()
	if w <= 0 || h <= 0 || len(people) == 0 || selected < 0 || selected >= len(people) {
		return
	}

	p := theme
	r := x + w
	slot := selected
	v := people[slot]
	row, hasRow := headerRowForSlot(slot)
	isCloud := isCloudThreadSlot(slot)
	isLeft := hasRow && row.Left
	direct := headerIsDirect(slot, row, hasRow)
	isBlocked := hasRow && isThreadBlockedRow(row)
	isOA := hasRow && isThreadOARow(row)
	isOAVerified := hasRow && isThreadOAVerifiedRow(row)
	isBot := hasRow && isThreadBotRow(row)
	isComm := headerIsCommunity(row, hasRow)
	isStranger := hasRow && isThreadStrangerRow(row)
	isFriend := direct && (!live || !hasRow || row.Friend) && !isCloud && !isOA && !isBot && !isBlocked && !isLeft
	isE2EE := hasRow && !isCloud && isThreadE2EERow(row)
	now := time.Now()

	hoverX, hoverY, hasHover := timelineCursorPos()
	if !hasHover && hdrHasHover {
		hoverX, hoverY, hasHover = hdrHoverX, hdrHoverY, true
	}

	// Background + bottom 1px --divider-bold border.
	fill(x, y, w, h, p.bg)
	fill(x, y+h-1, w, 1, p.dividerBold)

	// Compact mode back button (.conv-back-btn: 32x32 circle, icon-solid-left).
	avaX := x + pcHeaderPadX
	if isCompactHeaderBackVisible(x) {
		bx := x + 8
		by := y + (h-pcBtnMdH)/2
		hdrBackRect = rr(bx, by, pcBtnMdH, pcBtnMdH)
		if hdrPressedKey == "hdr:back" {
			bg := uint32(0xd4d7de)
			if p == night {
				bg = 0x1d2025
			}
			box(bx, by, pcBtnMdH, pcBtnMdH, pcBtnMdH/2, bg)
		} else if hasHover && timelineRectContains(hdrBackRect, hoverX, hoverY) {
			bg := uint32(0xe5e7eb)
			if p == night {
				bg = 0x38404a
			}
			box(bx, by, pcBtnMdH, pcBtnMdH, pcBtnMdH/2, bg)
		}
		ico("icon-solid-left", bx+pcBtnMdH/2, by+pcBtnMdH/2, 18, p.iconPrimary)
		avaX = x + 46
	}

	// 48x48 Avatar + live 2/3/4 collage + Blocked / OA Verified / TTL / Online overlays.
	ay := y + (h-avaL)/2
	hdrAvatarRect = rr(avaX, ay, avaL, avaL)
	if !direct && live && hasRow && conversationAvatar(row) == "" && len(row.MemberAvatars) >= 2 {
		drawGroupCollageAvatar(row, slot, avaX, ay, avaL)
	} else {
		user(slot, avaX, ay, avaL)
	}
	drawHeaderAvatarOverlays(row, hasRow, isCloud, isFriend, isBlocked, isOAVerified, avaX, ay, now)

	// Canonical right-to-left action buttons (32x32, 36px pitch, r=3).
	btns := headerActionButtons(slot, r)
	hdrActionRects = append(hdrActionRects[:0], btns...)
	btnsLeft := r - pcHeaderPadX
	for _, btn := range btns {
		bKey := headerActionKey(btn.kind)
		hovered := hasHover && timelineRectContains(btn.rect, hoverX, hoverY)
		pressed := hdrPressedKey == bKey
		drawHeaderActionButtonV2(btn, hovered, pressed)
		if int(btn.rect.X) < btnsLeft {
			btnsLeft = int(btn.rect.X)
		}
	}
	contentMaxRight := btnsLeft - 10

	// Title row: x = avaX + 48 + 12 (exact 12px gap after avatar).
	titleX := avaX + avaL + 12
	titleCY := y + 22
	titleStartX := titleX
	if isE2EE {
		hdrE2EERect = rr(titleX-2, titleCY-9, 18, 18)
		ico("e2ee-solid-lock-2", titleX+6, titleCY, 16, p.iconPrimary)
		titleX += 20
	}

	canEdit := headerCanEditTitle(slot, row, hasRow)
	editReserve := 0
	if canEdit {
		editReserve = 34 // 8px gap + 24px circle + 2px pad
	}
	titleMaxW := max(48, contentMaxRight-titleX-editReserve)
	shownTitle := trim(v.name, titleMaxW, pcFont18, 1)
	str(titleX, titleCY, pcFont18, shownTitle, p.fg, 1)
	titleW := width(shownTitle, pcFont18, 1)

	bandW := min(max(40, contentMaxRight-titleStartX), (titleX-titleStartX)+titleW+editReserve)
	hdrTitleRect = rr(titleStartX, y+8, bandW, 28)

	if canEdit {
		pencilX := titleX + titleW + 8
		pencilY := titleCY - 12
		if pencilX+24 <= contentMaxRight+4 {
			candidate := rr(pencilX, pencilY, 24, 24)
			titleHovered := hasHover && (timelineRectContains(hdrTitleRect, hoverX, hoverY) || timelineRectContains(candidate, hoverX, hoverY))
			if titleHovered {
				hdrTitleEditRect = candidate
				pBg := p.tile
				if timelineRectContains(candidate, hoverX, hoverY) {
					pBg = p.tileHover
				}
				box(pencilX, pencilY, 24, 24, 12, pBg)
				ico("icon-outline-edit", pencilX+12, pencilY+12, 16, p.fg)
			}
		}
	}

	// Subtitle row (y + 48, exact 8 thread variants).
	subX := avaX + avaL + 12
	subY := y + 48
	subAvail := max(48, contentMaxRight-subX)

	switch {
	case live && isLeft:
		str(subX, subY, pcFontBody, "Đã rời nhóm", p.sub, 0)

	case online != nil && hasRow && func() bool { t, _, _ := typingIndicatorForThread(row.ID, now); return t != "" }():
		typText, _, _ := typingIndicatorForThread(row.ID, now)
		str(subX, subY, pcFontBody, trim(typText, subAvail, pcFontBody, 0), p.accent, 0)

	case isCloud:
		desc := "Lưu và đồng bộ dữ liệu giữa các thiết bị"
		tagReserve := 0
		if contentMaxRight-subX > 180 {
			tagReserve = 34
		}
		shownDesc := trim(desc, max(48, subAvail-tagReserve), pcFontBody, 0)
		str(subX, subY, pcFontBody, shownDesc, p.sub, 0)
		divX := subX + width(shownDesc, pcFontBody, 0) + 10
		if divX+24 < contentMaxRight {
			fill(divX, subY-6, 1, 12, p.line)
			drawHeaderLabelChip(slot, v.tag, divX+10, subY, contentMaxRight, hoverX, hoverY, hasHover)
		}

	case !direct && isComm:
		// Community: "Cộng đồng • 👥 N thành viên" (collapses to "Cộng đồng • 👥 N" when w < 540).
		curX := subX
		commLabel := "Cộng đồng"
		str(curX, subY, pcFontBody, commLabel, p.sub, 0)
		curX += width(commLabel, pcFontBody, 0) + 6
		center(curX+2, subY, pcFontBody, "•", p.scrollThumb, 0)
		curX += 10

		mc := headerMemberCount(slot, row, hasRow)
		fullMemLabel := fmt.Sprintf("%d thành viên", mc)
		if mc == 0 {
			fullMemLabel = "Thành viên"
		}
		shownMem := fullMemLabel
		if w < 540 && mc > 0 {
			shownMem = strconv.Itoa(mc)
		}
		memW := 22 + width(shownMem, pcFontBody, 0)
		hdrMemberRect = rr(curX, subY-10, memW, 20)
		hdrMemberTooltip = fullMemLabel
		hdrMemberIsMut = false
		memInk := p.sub
		if hasHover && timelineRectContains(hdrMemberRect, hoverX, hoverY) {
			memInk = p.accent
		}
		ico("outline-contact", curX+9, subY, 18, memInk)
		str(curX+22, subY, pcFontBody, shownMem, memInk, 0)

		divX := curX + memW + 10
		if divX+24 < contentMaxRight {
			fill(divX, subY-6, 1, 12, p.line)
			drawHeaderLabelChip(slot, v.tag, divX+10, subY, contentMaxRight, hoverX, hoverY, hasHover)
		}

	case !direct:
		// Normal Group: outline-contact + "N thành viên" + divider + label chip.
		mc := headerMemberCount(slot, row, hasRow)
		memLabel := "Nhóm"
		if mc > 0 {
			memLabel = fmt.Sprintf("%d thành viên", mc)
		}
		memW := 22 + width(memLabel, pcFontBody, 0)
		hdrMemberRect = rr(subX, subY-10, memW, 20)
		hdrMemberTooltip = memLabel
		hdrMemberIsMut = false
		memInk := p.fg
		icoInk := p.label
		if hasHover && timelineRectContains(hdrMemberRect, hoverX, hoverY) {
			memInk = p.accent
			icoInk = p.accent
		}
		ico("outline-contact", subX+9, subY, 18, icoInk)
		str(subX+22, subY, pcFontBody, memLabel, memInk, 0)

		divX := subX + memW + 10
		if divX+24 < contentMaxRight {
			fill(divX, subY-6, 1, 12, p.line)
			drawHeaderLabelChip(slot, v.tag, divX+10, subY, contentMaxRight, hoverX, hoverY, hasHover)
		}

	case isBot:
		botTag := "Tài khoản Bot"
		str(subX, subY, pcFontSmall, botTag, p.sub, 0)
		divX := subX + width(botTag, pcFontSmall, 0) + 10
		if divX+24 < contentMaxRight {
			fill(divX, subY-6, 1, 12, p.line)
			drawHeaderLabelChip(slot, v.tag, divX+10, subY, contentMaxRight, hoverX, hoverY, hasHover)
		}

	case isOA:
		oaTag := "Official Account"
		str(subX, subY, pcFontSmall, oaTag, p.sub, 0)
		divX := subX + width(oaTag, pcFontSmall, 0) + 10
		if divX+24 < contentMaxRight {
			fill(divX, subY-6, 1, 12, p.line)
			drawHeaderLabelChip(slot, v.tag, divX+10, subY, contentMaxRight, hoverX, hoverY, hasHover)
		}

	case isStranger:
		// 1-1 Stranger: NGƯỜI LẠ pill (h=20, #B5B5B5/#595959) + divider + mutual groups + label chip.
		if live && hasRow {
			requestStrangerMutualGroups(row.ID)
		}
		pillText := "NGƯỜI LẠ"
		pw := max(48, width(pillText, pcFontBadge, 1)+10)
		pillBg := uint32(0xb5b5b5)
		if p == night {
			pillBg = 0x595959
		}
		box(subX, subY-10, pw, 20, 4, pillBg)
		center(subX+pw/2, subY, pcFontBadge, pillText, p.onColor, 1)

		curX := subX + pw + 10
		if curX+24 < contentMaxRight {
			fill(curX, subY-6, 1, 12, p.line)
			curX += 10
			mutCnt, mutKnown := strangerMutualGroupsCount(row.ID)
			if mutKnown && rowShowsPeerGroups(row) {
				var mutLabel string
				if mutCnt > 0 {
					mutLabel = fmt.Sprintf("Nhóm chung (%d)", mutCnt)
				} else {
					mutLabel = "Không có nhóm chung"
				}
				mw := 20 + width(mutLabel, pcFontBody, 0)
				if curX+mw < contentMaxRight-20 {
					mutInk := p.sub
					if mutCnt > 0 {
						hdrMemberRect = rr(curX, subY-10, mw, 20)
						hdrMemberTooltip = mutLabel
						hdrMemberIsMut = true
						if hasHover && timelineRectContains(hdrMemberRect, hoverX, hoverY) {
							mutInk = p.accent
						}
					}
					ico("icn-commongroup", curX+8, subY, 16, mutInk)
					str(curX+20, subY, pcFontBody, mutLabel, mutInk, 0)
					curX += mw + 10
					if curX+24 < contentMaxRight {
						fill(curX, subY-6, 1, 12, p.line)
						curX += 10
					}
				}
			}
			drawHeaderLabelChip(slot, v.tag, curX, subY, contentMaxRight, hoverX, hoverY, hasHover)
		}

	case isBlocked:
		// Blocked 1-1: last-seen hidden, label chip only.
		drawHeaderLabelChip(slot, v.tag, subX, subY, contentMaxRight, hoverX, hoverY, hasHover)

	default:
		// 1-1 Friend: throttled GetLastOnline presence + divider + label chip (icon-only outline-tag when unlabeled).
		if live && hasRow {
			requestPeerPresence(row.ID)
		}
		curX := subX
		if hasRow {
			if presText, _ := formatPeerPresence(row.ID, now); presText != "" {
				shownPres := trim(presText, max(48, contentMaxRight-curX-34), pcFontBody, 0)
				str(curX, subY, pcFontBody, shownPres, p.sub, 0)
				curX += width(shownPres, pcFontBody, 0) + 10
				if curX+24 < contentMaxRight {
					fill(curX, subY-6, 1, 12, p.line)
					curX += 10
				}
			}
		}
		drawHeaderLabelChip(slot, v.tag, curX, subY, contentMaxRight, hoverX, hoverY, hasHover)
	}
}

func chatHeaderRectsStale(slot int) bool {
	if hdrPaneW <= 0 || hdrLastSlot != slot || hdrDrawW != W || hdrDrawTopY != mainContentTopY() || hdrDrawInfoOpen != infoOpen {
		return true
	}
	return false
}

// chatHeaderHover updates hover state and returns (key, tooltip, anchorRect)
// for the shared 400ms hover tooltip renderer.
func chatHeaderHover(x, y int) (key string, tooltip string, tipRect rect) {
	if len(people) == 0 || selected < 0 || selected >= len(people) {
		hdrHasHover = false
		return "", "", rect{}
	}
	curLeft, curRight := chatLeft(), split()
	stale := chatHeaderRectsStale(selected)
	paneLeft, paneRight := hdrPaneX, hdrPaneX+hdrPaneW
	if stale {
		paneLeft, paneRight = curLeft, curRight
	}
	bodyTop := mainContentTopY()
	if y < bodyTop || y >= bodyTop+headerH || x < paneLeft || x >= paneRight {
		hdrHasHover = false
		return "", "", rect{}
	}
	hdrHoverX = x
	hdrHoverY = y
	hdrHasHover = true

	btns := hdrActionRects
	if stale || len(btns) == 0 {
		btns = headerActionButtons(selected, paneRight)
	}
	if !stale && hdrBackRect.W > 0 && timelineRectContains(hdrBackRect, x, y) {
		return "hdr:back", "Quay lại", hdrBackRect
	}
	for _, btn := range btns {
		if timelineRectContains(btn.rect, x, y) {
			return headerActionKey(btn.kind), btn.tooltip, btn.rect
		}
	}
	if stale {
		return "", "", rect{}
	}
	if hdrTitleEditRect.W > 0 && timelineRectContains(hdrTitleEditRect, x, y) {
		return "hdr:edit", "Chỉnh sửa", hdrTitleEditRect
	}
	if hdrE2EERect.W > 0 && timelineRectContains(hdrE2EERect, x, y) {
		return "hdr:e2ee", "Hội thoại mã hoá đầu cuối", hdrE2EERect
	}
	if hdrTitleRect.W > 0 && timelineRectContains(hdrTitleRect, x, y) {
		row, hasRow := headerRowForSlot(selected)
		if headerCanEditTitle(selected, row, hasRow) {
			return "hdr:title", "", hdrTitleRect
		}
	}
	if hdrMemberRect.W > 0 && timelineRectContains(hdrMemberRect, x, y) && hdrMemberTooltip != "" {
		return "hdr:members", hdrMemberTooltip, hdrMemberRect
	}
	if hdrLabelRect.W > 0 && timelineRectContains(hdrLabelRect, x, y) && hdrLabelTooltip != "" {
		return "hdr:label", hdrLabelTooltip, hdrLabelRect
	}
	return "", "", rect{}
}

// chatHeaderClick dispatches Chat Header V2 clicks using ONLY the recorded
// canonical hit rects (zero ghost hitboxes on Cloud/OA/Stranger/Left!).
func chatHeaderClick(x, y int) bool {
	bodyTop := mainContentTopY()
	if y < bodyTop || y >= bodyTop+headerH {
		return false
	}
	if len(people) == 0 || selected < 0 || selected >= len(people) {
		paneLeft, paneRight := chatLeft(), split()
		return x >= paneLeft && x < paneRight
	}
	slot := selected
	stale := chatHeaderRectsStale(slot)
	paneLeft, paneRight := hdrPaneX, hdrPaneX+hdrPaneW
	if stale {
		paneLeft, paneRight = chatLeft(), split()
	}
	if x < paneLeft || x >= paneRight {
		return false
	}
	row, hasRow := headerRowForSlot(slot)
	isCloud := isCloudThreadSlot(slot)
	isLeft := hasRow && row.Left

	// 1. Compact back button.
	if !stale && hdrBackRect.W > 0 && timelineRectContains(hdrBackRect, x, y) {
		if headerCompactBackClickFn != nil {
			headerCompactBackClickFn()
		}
		return true
	}

	// 2. Canonical right-to-left action buttons.
	btns := hdrActionRects
	if stale || len(btns) == 0 {
		btns = headerActionButtons(slot, paneRight)
	}
	for _, btn := range btns {
		if !timelineRectContains(btn.rect, x, y) {
			continue
		}
		if btn.disabled {
			if btn.tooltip != "" {
				notice(btn.tooltip)
			}
			return true
		}
		switch btn.kind {
		case hdrActInfo:
			if isLeft {
				notice("Bạn đã rời khỏi nhóm này")
				return true
			}
			if !infoOpen {
				closeChatSearch()
				wasInfoOpenBeforeSearch = false
				infoOpen = true
			} else {
				infoOpen = false
			}
			return true
		case hdrActSearch:
			toggleChatSearch()
			return true
		case hdrActVideoCall:
			launchCall(slot, true)
			return true
		case hdrActVoiceCall:
			launchCall(slot, false)
			return true
		case hdrActAddMember:
			openSocial("invite", slot)
			return true
		}
		return true
	}

	if stale {
		avaRect := rr(paneLeft+pcHeaderPadX, bodyTop+(headerH-avaL)/2, avaL, avaL)
		if timelineRectContains(avaRect, x, y) {
			if isLeft {
				notice("Bạn đã rời khỏi nhóm này")
				return true
			}
			if isCloud || !headerIsDirect(slot, row, hasRow) {
				openRightPanelScreen(rpGeneral)
			} else {
				openPeerProfile(slot)
			}
			return true
		}
		return true
	}

	// 3. Hover alias / group-name edit pencil.
	if hdrTitleEditRect.W > 0 && timelineRectContains(hdrTitleEditRect, x, y) && headerCanEditTitle(slot, row, hasRow) {
		if headerIsDirect(slot, row, hasRow) {
			openThreadAliasEditor(slot)
		} else {
			openSocial("rename", slot)
		}
		return true
	}

	// 4. Avatar click -> Peer Profile modal (1-1) / Docked Info Panel (Group/Cloud) / Kicked toast (Left).
	if hdrAvatarRect.W > 0 && timelineRectContains(hdrAvatarRect, x, y) {
		if isLeft {
			notice("Bạn đã rời khỏi nhóm này")
			return true
		}
		if isCloud {
			openRightPanelScreen(rpGeneral)
			return true
		}
		if headerIsDirect(slot, row, hasRow) {
			openPeerProfile(slot)
		} else {
			openRightPanelScreen(rpGeneral)
		}
		return true
	}

	// 5. Label chip / outline-tag click -> serverLabelMenu / labelMenu (checked BEFORE member count, zero overlap!).
	if hdrLabelRect.W > 0 && timelineRectContains(hdrLabelRect, x, y) {
		if live && online != nil {
			serverLabelMenu(slot)
		} else {
			labelMenu(slot)
		}
		return true
	}

	// 6. Member count / Mutual groups click -> Docked Right Panel sub-view (rpMembers / rpMutualGroups).
	if hdrMemberRect.W > 0 && timelineRectContains(hdrMemberRect, x, y) {
		if isLeft {
			notice("Bạn đã rời khỏi nhóm này")
			return true
		}
		if hdrMemberIsMut {
			openRightPanelScreen(rpMutualGroups)
		} else {
			openRightPanelScreen(rpMembers)
		}
		return true
	}

	return true
}
