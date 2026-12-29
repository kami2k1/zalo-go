package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// PC renders a 40px conversation inside a 48px virtual row. Keep hit
// testing, scrolling and painting on the same geometry.
type forwardLayout struct {
	x, y, w, h                                                                       int
	close, search, labels, list, picked, clear, preview, caption, note, cancel, send rect
	tabs                                                                             [3]rect
	photo, file                                                                      rect
	rowH                                                                             int
}

func (l forwardLayout) rows() int { return max(1, int(l.list.H)/l.rowH) }
func (l forwardLayout) pickedHeader() int {
	if l.picked.H < 68 {
		return 0
	}
	return 34
}
func (l forwardLayout) pickedRows() int { return max(1, (int(l.picked.H)-l.pickedHeader())/34) }

func (p *forwardDialog) layout() forwardLayout {
	w, h := min(520, max(274, W-30)), min(656, max(324, H-28))
	x, y := (W-w)/2, (H-h)/2
	l := forwardLayout{x: x, y: y, w: w, h: h, rowH: 48}
	l.close = rr(x+w-44, y+4, 40, 40)
	l.search = rr(x+16, y+58, w-32, sheetInputH)
	topY := y + 102
	if strings.TrimSpace(p.query) == "" {
		n := 3
		if p.broadcast != nil {
			n = 2
		}
		avail := w - 32
		space := min(avail-88, []int{0, 0, 172, 296}[n])
		used := 0
		for i := range l.tabs {
			if p.broadcast != nil && i == 1 {
				continue
			}
			tw := space / n
			if n == 3 {
				cuts := [4]int{0, space * 28 / 100, space * 73 / 100, space}
				tw = cuts[i+1] - cuts[i]
			}
			l.tabs[i] = rr(x+16+used, topY, tw, 34)
			used += tw
		}
		l.labels = rr(x+16+used, topY, avail-used, 34)
		topY += 38
	}
	foot := y + h - 60
	l.send = rr(x+w-148, foot+12, 132, 36)
	l.cancel = rr(x+w-232, foot+12, 76, 36)
	l.note = rr(x+16, foot-48, w-32, sheetInputH)
	bottom := int(l.note.Y) - 8
	if p.caption {
		l.caption = rr(x+16, bottom-32, w-32, 32)
		bottom -= 32
	}
	ph := 56
	if h < 460 || p.broadcast != nil {
		ph = 36
	}
	gap := 12
	if p.broadcast != nil && p.broadcast.config.Attachments && bottom-ph-gap-topY < 40 {
		// Leave one selectable row even on a short window.
		l.search.Y -= 5
		for i, r := range l.tabs {
			if r.W > 0 {
				l.tabs[i].Y -= 10
			}
		}
		l.labels.Y -= 10
		topY -= 10
		ph, gap = 30, 6
	}
	if bottom-ph-gap-topY < 40 && bottom-topY >= 76 {
		ph, gap = 30, 6
	}
	if bottom-ph-gap-topY < 40 {
		ph = 0
	}
	if ph > 0 {
		l.preview = rr(x+16, bottom-ph, w-32, ph)
		if p.broadcast != nil && p.broadcast.config.Attachments {
			l.photo = rr(x+w-94, bottom-ph, 38, ph)
			l.file = rr(x+w-54, bottom-ph, 38, ph)
			l.preview.W -= 80
		}
		bottom -= ph + gap
	}
	listW := w - 26
	if len(p.picked) > 0 {
		side := min(190, max(114, w*38/100))
		listW -= side + 8
		l.picked = rr(x+w-13-side, topY, side, max(34, bottom-topY))
		if l.pickedHeader() != 0 {
			l.clear = rr(x+w-60, topY, 46, 32)
		}
	}
	l.list = rr(x+13, topY, listW, max(1, bottom-topY))
	if l.list.H < int32(l.rowH) {
		l.rowH = max(1, int(l.list.H))
	}
	return l
}

func (p *forwardDialog) hovered(r rect) bool { return sheetRectContains(r, p.hoverX, p.hoverY) }

func (p *forwardDialog) draw(d *deskSheet) {
	l := p.layout()
	x, y, w, h := l.x, l.y, l.w, l.h
	pal, c := theme, chromeTokens()
	tint(0, 0, W, H, c.curtainRGB, c.curtainA)
	drawOverlayShadow(x, y, w, h, sheetModalR)
	box(x, y, w, h, sheetModalR, pal.bg)
	strokeBoxAlpha(x, y, w, h, sheetModalR, c.borderRGB, c.borderA)
	str(x+16, y+24, 16, d.title, pal.fg, 1)
	if p.hovered(l.close) {
		circle(x+w-38, y+10, 28, pal.hover)
	}
	ico("Close_24_Line", x+w-24, y+24, 20, pal.sub)
	fill(x+1, y+48, w-2, 1, pal.line)
	for i, r := range []rect{l.search, l.note} {
		field := d
		if p.noteFocus != (i == 1) {
			field = &deskSheet{inputBlur: true, search: i == 0, hint: "Tìm kiếm...", input: p.query}
			if i == 1 {
				field.hint, field.input = p.noteHint(), p.note
			}
		}
		field.drawEntry(sheetBounds{x: x, y: int(r.Y) - sheetInputY, w: w})
	}
	if l.tabs[0].W > 0 {
		for i, label := range []string{"Gần đây", "Nhóm trò chuyện", "Bạn bè"} {
			r := l.tabs[i]
			if r.W == 0 {
				continue
			}
			color := pal.fg
			if i == p.tab || p.hovered(r) {
				color = pal.accent
			}
			center(int(r.X+r.W/2), int(r.Y)+16, 14, truncateText(label, max(1, int(r.W)-6), 14, 0), color, 0)
			if i == p.tab {
				fill(int(r.X)+4, int(r.Y+r.H)-2, int(r.W)-8, 2, pal.accent)
			}
		}
		r := l.labels
		label, color := "Phân loại", pal.sub
		if caption := p.labelCaption(); caption != "" {
			label, color = caption, pal.accent
		}
		if len(groups.accountLabels()) == 0 {
			color = pal.soft
		}
		str(int(r.X)+5, int(r.Y)+16, 13, truncateText(label, int(r.W)-24, 13, 0), color, 0)
		ico("Chevron_Down_24_Line", int(r.X+r.W)-8, int(r.Y)+16, 14, color)
		fill(x+13, int(r.Y+r.H), w-26, 1, pal.lightLine)
	}
	p.drawRecipients(l)
	if l.picked.W > 0 {
		p.drawPicked(l)
	}
	if l.preview.H > 0 && p.broadcast != nil {
		p.drawBroadcastContent(l)
	} else if l.preview.H > 0 {
		r := l.preview
		rx, ry, rw, rh := int(r.X), int(r.Y), int(r.W), int(r.H)
		fill(x+13, ry-8, w-26, 1, pal.line)
		box(rx, ry, rw, rh, 4, pal.field)
		m := p.items[0]
		name, icon := forwardPreview(m)
		if p.capture != nil {
			name, icon = fmt.Sprintf("Ảnh chụp màn hình · %d × %d", p.capture.w, p.capture.h), "chatbar-photo"
		}
		if len(p.items) > 1 {
			name, icon = fmt.Sprintf("Chia sẻ %d tin nhắn", len(p.items)), "Multicheck_24_Line"
			if p.kind == shareProduct {
				name = fmt.Sprintf("%d sản phẩm", len(p.items))
			}
		}
		left := rx + 12
		if icon != "" {
			sz := min(40, rh-8)
			if p.capture != nil {
				if d.preview == nil {
					d.setImage(p.capture.thumb)
				}
				drawPreviewCover(d.preview, left, ry+(rh-sz)/2, sz, sz)
			} else if len(p.items) == 1 && (forwardCaptionMedia(m) || messageKind(m) == model.MsgTypeLink || messageKind(m) == model.MsgTypeContact) {
				drawForwardThumbnail(m, left, ry+(rh-sz)/2, sz, icon)
			} else {
				ico(icon, left+sz/2, ry+rh/2, 22, pal.accent)
			}
			left += sz + 10
		}
		if len(p.items) == 1 && p.capture == nil && forwardCaptionMedia(m) {
			card := m.Card()
			var desc []string
			if card.Size > 0 {
				desc = append(desc, dataSize(card.Size))
			}
			if card.Width > 0 && card.Height > 0 {
				desc = append(desc, fmt.Sprintf("%d × %d", card.Width, card.Height))
			}
			if p.withCaption {
				if caption := messageCaption(m); caption != "" {
					desc = append(desc, caption)
				}
			}
			name = strings.Join(desc, " · ")
		}
		name = strings.Join(strings.Fields(name), " ")
		lineY := ry + rh/2
		if len(p.items) == 1 && p.capture == nil {
			subtitle := forwardSubtitle(m)
			if name == "" || rh < 48 && forwardCaptionMedia(m) {
				name = subtitle
			} else if rh >= 48 {
				str(left, ry+rh/2-10, 13, truncateText(subtitle, rx+rw-left-12, 13, 1), pal.sub, 1)
				lineY += 10
			}
		}
		str(left, lineY, 14, truncateText(name, rx+rw-left-12, 14, 0), pal.fg, 0)
	}
	if l.caption.W > 0 {
		cy := int(l.caption.Y) + 16
		drawZaloToggle(x+16, cy, p.withCaption, p.busy())
		str(x+61, cy, 14, "Đính kèm mô tả", pal.fg, 0)
	}
	foot := y + h - 60
	fill(x+1, foot, w-2, 1, pal.line)
	if d.status != "" || d.pending != nil {
		msg, col := d.status, pal.err
		if p.send != nil {
			col = pal.accent
		}
		if d.pending != nil {
			msg, col = "Đang kiểm tra…", pal.sub
		}
		if w >= 438 && width(msg, 12, 0) < w-251 {
			str(x+16, foot+30, 12, msg, col, 0)
		} else {
			by := int(l.list.Y+l.list.H) - 26
			box(x+14, by, w-28, 26, 4, pal.field)
			center(x+w/2, by+13, 12, truncateText(msg, w-40, 12, 0), col, 0)
		}
	}
	cancelBG := c.btnSecondary
	if p.hovered(l.cancel) {
		cancelBG = c.btnSecondaryHover
	}
	cancelText := d.cancelLabel
	if p.send != nil {
		cancelText = "Dừng"
	}
	box(int(l.cancel.X), int(l.cancel.Y), int(l.cancel.W), 36, sheetBtnR, cancelBG)
	center(int(l.cancel.X+l.cancel.W/2), foot+30, 16, cancelText, c.btnSecondaryFG, 1)
	sendBG, sendFG := c.btnPrimary, c.btnPrimaryFG
	if len(p.picked) == 0 || len(p.picked) > p.recipientLimit() || !p.hasContent() || p.busy() {
		sendBG, sendFG = pal.field, pal.soft
	} else if p.hovered(l.send) {
		sendBG = c.btnPrimaryHover
	}
	box(int(l.send.X), int(l.send.Y), int(l.send.W), 36, sheetBtnR, sendBG)
	center(int(l.send.X+l.send.W/2), foot+30, 16, d.ok, sendFG, 1)
}

func forwardSubtitle(m inbox.Message) string {
	switch messageKind(m) {
	case model.MsgTypePhoto:
		return "Chia sẻ hình ảnh"
	case model.MsgTypeVideo:
		return "Chia sẻ video"
	case model.MsgTypeVoice:
		return "Chia sẻ tin nhắn thoại"
	case model.MsgTypeGIF:
		return "Chia sẻ GIF"
	case model.MsgTypeSticker:
		return "Chia sẻ sticker"
	case model.MsgTypeFile:
		return "Chia sẻ file"
	case model.MsgTypeLink:
		return "Chia sẻ link"
	case model.MsgTypeContact:
		return "Chia sẻ danh thiếp"
	case model.MsgTypeLocation:
		return "Chia sẻ vị trí"
	}
	return "Chia sẻ tin nhắn"
}

func forwardPreview(m inbox.Message) (string, string) {
	switch messageKind(m) {
	case model.MsgTypePhoto:
		return "Hình ảnh", "chatbar-photo"
	case model.MsgTypeVideo:
		return "Video", "icon-outline-video"
	case model.MsgTypeVoice:
		return "Tin nhắn thoại", "Speaker_s2_24_Filled"
	case model.MsgTypeGIF:
		return "Ảnh GIF", "chatbar-photo"
	case model.MsgTypeSticker:
		return "Nhãn dán", "sort-sticker"
	case model.MsgTypeFile:
		if name := m.Card().FileName; name != "" {
			return name, "Download_24_Line"
		}
		return "Tệp", "Download_24_Line"
	case model.MsgTypeLink:
		if title := m.Card().Title; title != "" {
			return title, "Share_24_Line"
		}
		return m.Card().URL, "Share_24_Line"
	case model.MsgTypeLocation:
		return "Vị trí", "Share_24_Line"
	case model.MsgTypeContact:
		return "Danh thiếp · " + m.Card().Title, "Share_24_Line"
	}
	return m.Text, ""
}

func drawForwardThumbnail(m inbox.Message, x, y, size int, icon string) {
	if m.Image > 0 {
		rpPhoto(pic((m.Image-1)%8), x, y, size, size, 4)
	} else if thumb := rpMediaThumbURL(m); thumb != "" {
		if t := previewTexture(thumb); t != nil {
			side := min(t.w, t.h)
			src, dst := rr((t.w-side)/2, (t.h-side)/2, side, side), rr(x, y, size, size)
			check(api.RenderCopy(renderer, t.id, &src, &dst))
		} else {
			ico(icon, x+size/2, y+size/2, 20, theme.sub)
		}
	} else {
		ico(icon, x+size/2, y+size/2, 20, theme.sub)
	}
	if messageKind(m) == model.MsgTypeVideo {
		boxAlpha(x, y, size, size, 4, 0, 92)
		ico("icon-play", x+size/2, y+size/2, 14, white)
	}
}

func (p *forwardDialog) labelCaption() string {
	id := p.label
	if len(p.labels) > 1 {
		return fmt.Sprintf("%d thẻ", len(p.labels))
	}
	if len(p.labels) == 1 {
		id = p.labels[0]
	}
	if id != 0 {
		if label, ok := groups.accountLabelByID(id); ok {
			return resolveLabelText(label)
		}
	}
	return ""
}

// Group and friend tabs interleave 29px letter headers and 48px people.
// 199774-797 and 199864-887. Header rows never become keyboard selections.
const forwardLetterHeight = 29

func (p *forwardDialog) letter(l forwardLayout, j int) byte {
	if p.tab == 0 || p.broadcast != nil || l.tabs[0].W == 0 || int(l.list.H) < l.rowH+forwardLetterHeight {
		return 0
	}
	letter := p.recipients[p.matches[j]].section()
	if j != 0 && p.recipients[p.matches[j-1]].section() == letter {
		return 0
	}
	return letter
}

func (p *forwardDialog) rowHeight(l forwardLayout, j int) int {
	if p.letter(l, j) != 0 {
		return l.rowH + forwardLetterHeight
	}
	return l.rowH
}

func (p *forwardDialog) pageEnd(l forwardLayout, first int) int {
	h, j := int(l.list.H), first
	for j < len(p.matches) {
		h -= p.rowHeight(l, j)
		if h < 0 {
			break
		}
		j++
	}
	return j
}

func (p *forwardDialog) pageStart(l forwardLayout, end int) int {
	h, j := int(l.list.H), end
	for j > 0 {
		h -= p.rowHeight(l, j-1)
		if h < 0 {
			break
		}
		j--
	}
	return j
}

func (p *forwardDialog) recipientAt(l forwardLayout, y int) int {
	y -= int(l.list.Y)
	for j, end := p.first, p.pageEnd(l, p.first); j < end; j++ {
		y -= p.rowHeight(l, j)
		if y < 0 {
			if y >= -l.rowH {
				return j
			}
			break
		}
	}
	return -1
}

func (p *forwardDialog) drawRecipients(l forwardLayout) {
	r := l.list
	x, y, w, h := int(r.X), int(r.Y), int(r.W), int(r.H)
	p.first = min(p.first, p.pageStart(l, len(p.matches)))
	end := p.pageEnd(l, p.first)
	clipPush(x, y, w, h)
	if len(p.matches) == 0 {
		if p.query != "" && h >= 54 {
			center(x+w/2, y+h/2-11, 14, truncateText("Không tìm thấy kết quả", w-12, 14, 1), theme.fg, 1)
			center(x+w/2, y+h/2+11, 13, truncateText("Vui lòng thử lại từ khóa khác", w-12, 13, 0), theme.sub, 0)
		} else {
			center(x+w/2, y+h/2, 14, truncateText("Không tìm thấy kết quả", w-12, 14, 0), theme.sub, 0)
		}
	}
	ty := y
	for j := p.first; j < end; j++ {
		id := p.matches[j]
		t := p.recipients[id]
		if letter := p.letter(l, j); letter != 0 {
			str(x+12, ty+forwardLetterHeight/2, 13, string(letter), theme.fg, 1)
			ty += forwardLetterHeight
		}
		cy := ty + l.rowH/2
		if !p.noteFocus && j == p.at || p.noteFocus && p.hovered(rr(x, ty, w-6, l.rowH)) {
			box(x, cy-min(40, l.rowH)/2, w-6, min(40, l.rowH), 4, theme.hover)
		}
		ty += l.rowH
		if t.slot < 0 || t.slot >= len(groups.rows) || groups.rows[t.slot].ID != id || hiddenChat(id) {
			continue
		}
		disabled := forwardBlockedReason(groups.rows[t.slot]) != ""
		drawZaloCheckbox(x+4, cy, slices.Contains(p.picked, id), false, p.busy() || disabled)
		drawContactAvatar(t.slot, id.String(), t.name, groups.rows[t.slot].Avatar, x+32, cy-16, 32)
		color := theme.fg
		if disabled {
			color = theme.soft
		}
		str(x+76, cy, 14, truncateText(t.name, max(1, w-89), 14, 0), color, 0)
	}
	if len(p.matches) > end-p.first {
		drawScrollbar(x+w-5, y+2, max(1, h-4), len(p.matches), end-p.first, p.first)
	}
	clipPop()
}

func (p *forwardDialog) drawPicked(l forwardLayout) {
	r := l.picked
	x, y, w, h := int(r.X), int(r.Y), int(r.W), int(r.H)
	box(x, y, w, h, 4, theme.field)
	clipPush(x, y, w, h)
	count := fmt.Sprintf("Đã chọn: %d/%d", len(p.picked), p.recipientLimit())
	if w < 166 {
		count = fmt.Sprintf("%d/%d", len(p.picked), p.recipientLimit())
	}
	header := l.pickedHeader()
	if header > 0 {
		str(x+9, y+16, 13, count, theme.fg, 1)
		center(int(l.clear.X)+23, y+16, 13, "Xóa", theme.accent, 0)
	}
	p.pickedFirst = min(p.pickedFirst, max(0, len(p.picked)-l.pickedRows()))
	for j := p.pickedFirst; j < min(len(p.picked), p.pickedFirst+l.pickedRows()); j++ {
		id := p.picked[j]
		t := p.recipients[id]
		cy := y + header + 17 + (j-p.pickedFirst)*34
		if t.slot < 0 || t.slot >= len(groups.rows) || groups.rows[t.slot].ID != id || hiddenChat(id) {
			continue
		}
		box(x+6, cy-14, w-14, 28, 14, theme.bg)
		drawContactAvatar(t.slot, id.String(), t.name, groups.rows[t.slot].Avatar, x+9, cy-11, 22)
		str(x+36, cy, 13, truncateText(t.name, max(1, w-69), 13, 0), theme.fg, 0)
		ico("Close_24_Line", x+w-21, cy, 14, theme.sub)
	}
	if len(p.picked) > l.pickedRows() && h > header+6 {
		drawScrollbar(x+w-5, y+header, h-header-4, len(p.picked), l.pickedRows(), p.pickedFirst)
	}
	clipPop()
}

// PC resets focus and selects the full search query when the picked set
// changes, so typing the next recipient replaces the previous query.
func (p *forwardDialog) refocusSearch() {
	if p.broadcast != nil || p.owner == nil {
		return
	}
	p.focusInput(false)
	e := p.owner.entryEditor()
	e.move(0, false)
	e.move(e.end(), true)
}

func (p *forwardDialog) focusInput(note bool) {
	d := p.owner
	if p.noteFocus != note {
		p.noteFocus = note
		d.entry, d.entryOffset = draftEditor{}, 0
		if note {
			d.search, d.hint, d.input = false, p.noteHint(), p.note
		} else {
			d.search, d.hint, d.input = true, "Tìm kiếm...", p.query
		}
	}
	d.inputBlur = false
}

func (p *forwardDialog) onInput(d *deskSheet) {
	if p.noteFocus {
		p.note = d.input
		return
	}
	p.query = d.input
	p.filter()
}

func (p *forwardDialog) textInputRect() (rect, bool) {
	d, l := p.owner, p.layout()
	r, pad := l.search, 34
	if p.noteFocus {
		r, pad = l.note, 12
	}
	e := d.entryEditor()
	x := int(r.X) + pad + max(0, width(d.entryPart(0, e.head), 14, 0)+width(e.preedit, 14, 0)-d.entryOffset)
	return rr(min(x, int(r.X+r.W)-12), int(r.Y)+6, 2, int(r.H)-12), true
}

func (p *forwardDialog) cancel() {
	if p.send != nil {
		p.send.stopping = true
		p.owner.status = "Đang dừng sau lượt này…"
		return
	}
	p.owner.close(true)
}

func (p *forwardDialog) labelMenu(r rect) {
	labels := groups.accountLabels()
	if len(labels) == 0 {
		return
	}
	var b menuBuilder
	if p.broadcast == nil {
		for idx, item := range labels {
			id := item.ID
			b.addMulti("", resolveLabelText(item), 0, slices.Contains(p.labels, id), true, func() {
				if p.owner != sheet || p.busy() {
					return
				}
				if i := slices.Index(p.labels, id); i >= 0 {
					p.labels = slices.Delete(p.labels, i, i+1)
				} else {
					p.labels = append(p.labels, id)
				}
				if idx < len(menuMeta) {
					menuMeta[idx].checked = slices.Contains(p.labels, id)
				}
				p.filter()
			})
		}
		popupStyled(int(r.X), int(r.Y+r.H), b.items)
		return
	}
	add := func(id int, name string) {
		icon := ""
		if id == p.label {
			icon = "Check_24_Line"
		}
		b.add(icon, name, func() {
			if p.owner != sheet || p.busy() {
				return
			}
			p.label = id
			p.filter()
		})
	}
	add(0, "Tất cả")
	for _, item := range labels {
		add(item.ID, resolveLabelText(item))
	}
	popupStyled(int(r.X), int(r.Y+r.H), b.items)
}

func (p *forwardDialog) click(d *deskSheet, x, y int, right bool) {
	if right {
		return
	}
	l := p.layout()
	hit := func(r rect) bool { return sheetRectContains(r, x, y) }
	switch {
	case hit(l.close) || hit(l.cancel):
		p.cancel()
	case p.busy():
		return
	case hit(l.send):
		p.confirm()
	case p.broadcast != nil && (hit(l.photo) || hit(l.file)):
		p.chooseBroadcastFiles(hit(l.photo))
	case p.broadcast != nil && hit(l.preview):
		p.broadcastFileMenu(l.preview)
	case hit(l.search) || hit(l.note):
		note := hit(l.note)
		p.focusInput(note)
		if !note && x >= int(l.search.X+l.search.W)-32 && p.query != "" {
			d.input, d.entry, d.entryOffset = "", draftEditor{}, 0
			p.onInput(d)
			return
		}
		d.placeInput(x-l.x, false)
	case hit(l.caption):
		p.withCaption = !p.withCaption
	case hit(l.labels):
		p.labelMenu(l.labels)
	case hit(l.clear):
		p.picked = nil
		p.pickedFirst = 0
		p.refocusSearch()
		d.status = ""
	case hit(l.picked):
		y -= int(l.picked.Y) + l.pickedHeader()
		if y >= 0 {
			j := p.pickedFirst + y/34
			if j < len(p.picked) && j < p.pickedFirst+l.pickedRows() {
				p.toggle(p.picked[j])
			}
		}
	case hit(l.list):
		if j := p.recipientAt(l, y); j >= 0 {
			p.at = j
			p.toggle(p.matches[j])
		}
	default:
		for i, r := range l.tabs {
			if hit(r) {
				p.tab = i
				p.filter()
				p.focusInput(false)
				return
			}
		}
		if !hit(rr(l.x, l.y, l.w, l.h)) {
			p.cancel()
		}
	}
}

func (p *forwardDialog) hover(_ *deskSheet, x, y int) bool {
	changed := p.hoverX != x || p.hoverY != y
	p.hoverX, p.hoverY = x, y
	if changed {
		p.trackRecipient(p.layout())
	}
	return changed
}

// The highlighted row is the target of Enter. A stationary pointer must
// not override keyboard navigation when the dialog is redrawn.
func (p *forwardDialog) trackRecipient(l forwardLayout) {
	if p.hovered(l.list) {
		if j := p.recipientAt(l, p.hoverY); j >= 0 {
			p.at = j
		}
	}
}

func (p *forwardDialog) scroll(_ *deskSheet, delta int) {
	l := p.layout()
	if p.hovered(l.picked) {
		p.pickedFirst = max(0, min(p.pickedFirst+delta, len(p.picked)-l.pickedRows()))
		return
	}
	if !p.hovered(l.list) {
		return
	}
	p.first = max(0, min(p.first+delta, p.pageStart(l, len(p.matches))))
	p.at = max(p.first, min(p.at, p.pageEnd(l, p.first)-1))
	p.trackRecipient(l)
}

func (p *forwardDialog) key(d *deskSheet, code int, ctrl bool) bool {
	return p.keyMods(d, code, ctrl, false)
}

func (p *forwardDialog) keyMods(d *deskSheet, code int, ctrl, shift bool) bool {
	switch {
	case code == 27:
		p.cancel()
	case p.busy():
		return true
	case code == 9:
		p.focusInput(!p.noteFocus)
	case code == 13 && d.entry.composing():
		return true
	case code == 13 && (ctrl || p.noteFocus):
		p.confirm()
	case code == 13:
		if p.at >= 0 && p.at < len(p.matches) {
			p.toggle(p.matches[p.at])
		}
	case p.noteFocus:
		return false
	case code == keyHome || code == keyEnd || code == keyDownArrow || code == keyUpArrow || code == 1073741899 || code == 1073741902:
		if shift || ctrl || len(p.matches) == 0 {
			return false
		}
		l := p.layout()
		rows := max(1, p.pageEnd(l, p.first)-p.first)
		switch code {
		case keyHome:
			p.at = 0
		case keyEnd:
			p.at = len(p.matches) - 1
		case keyUpArrow:
			p.at--
		case keyDownArrow:
			p.at++
		case 1073741899:
			p.at -= rows
		case 1073741902:
			p.at += rows
		}
		p.at = min(len(p.matches)-1, max(0, p.at))
		p.first = min(p.at, max(p.first, p.pageStart(l, p.at+1)))
	default:
		return false
	}
	return true
}
