package desktop

import (
	"zalo-go/internal/inbox"
)

func (p *inChatPanelState) drawModernBar() {
	g, t := p.controls, theme
	a := g.bar
	clipPush(a.X, a.Y, a.W, a.H)
	defer clipPop()
	fill(a.X+1, a.Y, max(0, a.W-1), a.H, t.bg)
	fill(a.X, a.Y+67, a.W, 1, t.line)
	title := "Tìm kiếm trong trò chuyện"
	center(a.cx(), a.Y+33, 18, trim(title, max(1, a.W-104), 18, 1), t.fg, 1)
	if inChatHovered(g.close) {
		box(g.close.X, g.close.Y, g.close.W, g.close.H, 17, t.hover)
	}
	ico("Close_24_Line", g.close.cx(), g.close.cy(), 18, t.fg)
	drawInChatInput(g.input, findText, "Nhập từ khóa để tìm kiếm", p.filters.active == "")
	if g.input.W >= 268 {
		str(g.input.X, g.date.cy(), 13, "Lọc theo:", t.sub, 0)
	}
	chip := func(r shellRect, label, icon string, active bool) {
		if r.W < 32 {
			return
		}
		bg, fg, post := t.subtle, t.fg, "caret-down"
		if active {
			bg, fg, post = t.infoBg, t.accent, "Close_24_Line"
		} else if inChatHovered(r) {
			bg = t.hover
		}
		box(r.X, r.Y, r.W, r.H, 3, bg)
		textX := r.X + 9
		if r.W >= 108 {
			ico(icon, r.X+14, r.cy(), 15, fg)
			textX += 16
		}
		str(textX, r.cy(), 13, trim(label, max(1, r.right()-textX-24), 13, 0), fg, 0)
		ico(post, r.right()-13, r.cy(), 12, fg)
	}
	sender := "Người gửi"
	if p.filter.Sender != "" {
		sender = p.filters.senderName
	}
	chip(g.sender, sender, "User_24_Line", p.filter.Sender != "")
	chip(g.date, p.dateLabel(), "Calendar_16_Line", p.filter.StartMS != 0 || p.filter.EndMS != 0)
}

func (p *inChatPanelState) drawModernEmpty() {
	r, t := p.sidebar.body, theme
	if r.W < 80 || r.H < 28 {
		return
	}
	clipPush(r.X, r.Y, r.W, r.H)
	defer clipPop()
	if p.loading {
		n, files := p.initialLimits()
		y := r.Y
		for section, count := range []int{n, files} {
			if y >= r.bottom() {
				break
			}
			box(r.X+16, y+16, 72, 12, 5, t.subtle)
			y += inChatTitleH
			for i := 0; i < count && y < r.bottom(); i++ {
				box(r.X+16, y+14, 40, 40, 20, t.subtle)
				box(r.X+66, y+16, 78, 12, 5, t.subtle)
				box(r.X+66, y+38, max(1, r.W-96), 12, 5, t.subtle)
				y += inChatRowH
			}
			if section == 0 {
				y += inChatWideMoreH
			}
		}
		return
	}
	waiting := p.pending != nil || !p.due.IsZero()
	noResult := !waiting && p.hasFilter()
	asset := "search_empty_keyword_state.png"
	if noResult {
		asset = "search_empty_state.png"
	}
	y := r.Y + min(32, max(4, (r.H-80)/3))
	s := min(r.W*2/5, max(0, r.bottom()-y-92))
	if s >= 32 {
		if !drawPCAsset(asset, r.cx()-s/2, y, s, s) {
			ico("outline-search", r.cx(), y+s/2, 38, t.sub)
		}
		y += s + 16
	}
	if p.result.Err != nil {
		center(r.cx(), y+9, 14, trim("Không tìm được trong lịch sử trên máy", r.W-16, 14, 0), t.err, 0)
	} else if noResult {
		center(r.cx(), y+9, 14, "Không tìm thấy kết quả", t.fg, 1)
		center(r.cx(), y+32, 14, "Vui lòng thử lại từ khóa khác", t.sub, 0)
	} else {
		for i, s := range wrapText("Hãy nhập từ khóa để bắt đầu tìm kiếm tin nhắn và file trong trò chuyện", max(32, r.W-80), 4) {
			center(r.cx(), y+9+i*21, 14, s, t.sub, 0)
		}
	}
}

func (p *inChatPanelState) drawModernRow(r shellRect, m inbox.Message, file, last bool) {
	t := theme
	if p.chosen == m.ID {
		fill(r.X+1, r.Y, max(0, r.W-1), r.H, t.selected)
	} else if inChatHovered(r) && p.sidebar.body.contains(pointerX, pointerY) {
		fill(r.X+1, r.Y, max(0, r.W-1), r.H, t.hover)
	}
	name := m.Sender
	if m.Self || m.UID == "0" {
		name = "Bạn"
	}
	if name == "" && groups.rows[selected].Direct {
		name = groups.rows[selected].Name
	}
	if name == "" {
		name = m.UID
	}
	x, w := r.X+66, max(1, r.W-82)
	stamp := clockLabel(m.At)
	if !last {
		fill(x, r.bottom()-1, w+16, 1, t.line)
	}
	stampX := r.right() - 16 - width(stamp, 12, 0)
	metaW := max(1, stampX-x-6)
	v := p.rowPreview(m, file, w)
	if file {
		if !drawPCAsset(v.icon, r.X+16, r.Y+14, 40, 40) {
			ico("icon-outline-file", r.X+36, r.cy(), 23, t.accent)
		}
		v.drawText(x, r.Y+24, w, 1, 1, true)
		str(x, r.Y+46, 13, trim(v.prefix+name, metaW, 13, 0), t.sub, 0)
		str(stampX, r.Y+46, 12, stamp, t.sub, 0)
		return
	}
	p.drawSender(r.X+16, r.Y+14, m, name)
	str(x, r.Y+23, 13, trim(name, metaW, 13, 0), t.sub, 0)
	str(stampX, r.Y+23, 12, stamp, t.sub, 0)
	rows := 1
	if r.H > inChatRowH {
		rows = 2
	}
	v.drawText(x, r.Y+46, w, 0, rows, false)
}

func (p *inChatPanelState) drawSender(x, y int, m inbox.Message, name string) {
	photo := ""
	if online != nil && !groups.rows[selected].Direct && m.UID != "" && m.UID != "0" && !m.Self {
		photo = online.senderPhoto(m.UID)
	}
	switch {
	case m.Self || m.UID == "0":
		drawInChatSelf(x, y, 40)
	case groups.rows[selected].Direct:
		user(selected, x, y, 40)
	default:
		drawMemberAvatar(-1, m.UID, name, photo, x, y, 40)
	}
}
