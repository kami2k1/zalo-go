package desktop

import "fmt"

type contactPickerLayout struct {
	list, selected, phone, cancel, send socialRect
	visible                             int
}

func (d *socialDialog) contactLayout() contactPickerLayout {
	b := d.bounds()
	listH := b.count * 50
	l := contactPickerLayout{
		list:   socialRect{12, b.list, b.w - 24, listH},
		phone:  socialRect{16, b.h - 99, b.w - 32, 32},
		cancel: socialRect{b.w - 235, b.h - 50, 73, 36},
		send:   socialRect{b.w - 154, b.h - 50, 138, 36},
	}
	if d.contacts != nil && len(d.contacts.selected) > 0 {
		side := min(190, b.w*38/100)
		l.list.w -= side + 8
		l.selected = socialRect{b.w - 12 - side, b.list, side, listH}
		l.visible = max(1, listH/42)
	}
	return l
}

func (d *socialDialog) clickContacts(b dialogBounds, x, y int) bool {
	if d.contacts == nil {
		return true
	}
	l := d.contactLayout()
	switch {
	case l.cancel.has(x, y):
		d.close()
	case d.contactBusy():
	case l.send.has(x, y):
		d.submitContacts()
	case l.phone.has(x, y):
		d.toggleContactPhone()
	case l.selected.has(x, y):
		j := (y - l.selected.y) / 42
		idx := d.contacts.first + j
		if j < l.visible && idx < len(d.contacts.selected) {
			d.toggleContact(d.contacts.selected[idx])
		}
	case l.list.has(x, y):
		d.selectAt(d.offset + (y-l.list.y)/50)
	case y >= b.list-80 && y < b.list-35:
		return false // common search entry and clear affordance
	}
	return true
}

func (d *socialDialog) drawContacts(b dialogBounds) {
	p := d.contacts
	if p == nil || !p.current() {
		return
	}
	d.scroll(0)
	l := d.contactLayout()
	x, y := b.x, b.y
	busy := d.contactBusy()
	str(x+17, y+b.list-17, 14, trim("Gửi tới "+d.targetName, b.w-147, 14, 1), theme.fg, 1)
	end(x+b.w-17, y+b.list-17, 13, fmt.Sprintf("Đã chọn %d/%d", len(p.selected), contactShareLimit), theme.accent, 1)
	list := l.list
	left, top := x+list.x, y+list.y
	clipPush(left, top, list.w, list.h)
	if len(d.filtered) == 0 {
		center(left+list.w/2, top+25, 14, trim("Không có kết quả", list.w-8, 14, 0), theme.sub, 0)
	}
	hx, hy := d.cursorInDialog(b)
	for i := d.offset; i < min(len(d.filtered), d.offset+b.count); i++ {
		c := d.choices[d.filtered[i]]
		card, ok := p.cardFor(c)
		cy := top + (i-d.offset)*50 + 25
		if i == d.cursor && d.field == "search" || l.list.has(hx, hy) && (hy-list.y)/50 == i-d.offset {
			box(left, cy-24, list.w-5, 48, 4, theme.hover)
		}
		drawZaloCheckbox(left+5, cy, d.picked[c.id], false, busy || !ok && !d.picked[c.id])
		if !ok {
			str(left+32, cy, 13, trim("Không khả dụng", list.w-44, 13, 0), theme.soft, 0)
			continue
		}
		tx := left + 33
		if list.w >= 150 {
			drawContactAvatar(c.slot, c.id.String(), c.name, c.avatar, tx, cy-18, 36)
			tx += 45
		}
		avail := max(1, left+list.w-tx-12)
		nameY := cy
		if card.phone != "" {
			nameY -= 9
			str(tx, cy+10, 12, trim(card.phone, avail, 12, 0), theme.sub, 0)
		}
		str(tx, nameY, 14, trim(c.name, avail, 14, 0), theme.fg, 0)
	}
	if len(d.filtered) > b.count {
		drawScrollbar(left+list.w-4, top+2, list.h-4, len(d.filtered), b.count, d.offset)
	}
	clipPop()
	if l.selected.w > 0 {
		s := l.selected
		sx, sy := x+s.x, y+s.y
		box(sx, sy, s.w, s.h, 5, theme.field)
		p.first = max(0, min(p.first, len(p.selected)-l.visible))
		clipPush(sx, sy, s.w, s.h)
		for i := p.first; i < min(len(p.selected), p.first+l.visible); i++ {
			c := p.selected[i]
			card, ok := p.cardFor(c)
			cy := sy + 21 + (i-p.first)*42
			box(sx+5, cy-18, s.w-11, 36, 8, theme.bg)
			tx := sx + 12
			if ok && s.w >= 155 {
				drawContactAvatar(c.slot, c.id.String(), c.name, c.avatar, tx, cy-13, 26)
				tx += 32
			}
			name := c.name
			if !ok {
				name = "Không khả dụng"
			}
			avail := max(1, sx+s.w-tx-34)
			ty := cy
			if card.phone != "" {
				ty -= 8
				str(tx, cy+8, 11, trim(card.phone, avail, 11, 0), theme.sub, 0)
			}
			str(tx, ty, 13, trim(name, avail, 13, 0), theme.fg, 0)
			ico("Close_24_Line", sx+s.w-20, cy, 14, theme.sub)
		}
		if len(p.selected) > l.visible {
			drawScrollbar(sx+s.w-4, sy+2, s.h-4, len(p.selected), l.visible, p.first)
		}
		clipPop()
	}
	py := y + l.phone.y + 16
	drawZaloCheckbox(x+l.phone.x, py, p.withPhone, false, busy)
	str(x+l.phone.x+27, py, 14, "Gửi kèm số điện thoại", theme.fg, 0)
	fill(x, y+b.h-64, b.w, 1, theme.line)
	status, color := d.msg, theme.err
	if p.codes != nil {
		status, color = "Đang lấy mã QR…", theme.accent
	} else if p.ack != nil {
		status, color = fmt.Sprintf("Đang gửi %d/%d…", p.completed+1, len(p.cards)), theme.accent
	}
	if status != "" {
		if width(status, 12, 0) < l.cancel.x-25 {
			str(x+16, y+l.send.y+18, 12, status, color, 0)
		} else {
			box(left, top+list.h-26, b.w-24, 26, 4, theme.field)
			center(x+b.w/2, top+list.h-13, 12, trim(status, b.w-38, 12, 0), color, 0)
		}
	}
	cancelText := "Hủy"
	if p.ack != nil {
		cancelText = "Dừng"
	}
	box(x+l.cancel.x, y+l.cancel.y, l.cancel.w, l.cancel.h, 5, theme.tile)
	center(x+l.cancel.x+l.cancel.w/2, y+l.cancel.y+18, 14, cancelText, theme.fg, 1)
	box(x+l.send.x, y+l.send.y, l.send.w, l.send.h, 5, socialPrimaryBtnBg(!busy && len(p.selected) > 0))
	center(x+l.send.x+l.send.w/2, y+l.send.y+18, 14, "Gửi danh thiếp", socialPrimaryBtnFG(), 1)
}
