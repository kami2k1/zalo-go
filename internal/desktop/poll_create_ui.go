package desktop

import (
	"fmt"
	"time"
	"unicode/utf8"
)

type pollCreateLayout struct {
	x, y, w, h, top, bottom, maxScroll                              int
	question, add, close, cancel, create, gear, deadline, clearDate rect
	options, remove                                                 []rect
	settings                                                        [5]rect
	compact                                                         bool
}

func (l pollCreateLayout) field(i int) rect {
	if i == 0 {
		return l.question
	}
	return l.options[i-1]
}
func (p *pollEditor) layout() pollCreateLayout {
	var l pollCreateLayout
	l.w = min(480, max(260, W-24))
	l.compact = W < 838
	if p.settings && !l.compact {
		l.w = min(836, W-36)
	}
	formW := min(448, l.w-32)
	bodyH := 198 + 46*len(p.req.Options) + 56
	for i := range p.req.Options {
		if p.duplicate(i) {
			bodyH += 20
		}
	}
	if p.settings {
		if l.compact {
			bodyH += 382
		} else {
			bodyH = max(bodyH, 388)
		}
	}
	l.h = min(max(200, H-24), bodyH+113)
	l.x, l.y = (W-l.w)/2, (H-l.h)/2
	l.top, l.bottom = l.y+49, l.y+l.h-64
	l.maxScroll = max(0, bodyH-(l.bottom-l.top))
	p.offset = min(max(0, p.offset), l.maxScroll)
	left, top := l.x+16, l.top-p.offset
	l.question = rr(left, top+42, formW, 104)
	y := top + 198
	for i := range p.req.Options {
		w := formW
		remove := rect{}
		if i >= pollMinOptions {
			remove = rr(left+w-33, y+3, 30, 32)
		}
		l.options = append(l.options, rr(left, y, w, sheetInputH))
		l.remove = append(l.remove, remove)
		y += 46
		if p.duplicate(i) {
			y += 20
		}
	}
	l.add = rr(left, y, formW, 36)
	if p.settings {
		sx, sy, sw := left+formW+26, top, l.w-formW-58
		if l.compact {
			sx, sy, sw = left, y+56, formW
		}
		l.deadline = rr(sx, sy+42, sw, 38)
		l.clearDate = rr(sx+sw-35, sy+45, 32, 32)
		for i := range l.settings {
			yy := sy + 134 + i*38
			if i >= 3 {
				yy += 42
			}
			l.settings[i] = rr(sx, yy, sw, 36)
		}
	}
	l.close = rr(l.x+l.w-43, l.y+5, 38, 38)
	l.gear = rr(left, l.bottom+14, 36, 36)
	l.create = rr(l.x+l.w-150, l.bottom+14, 134, 36)
	l.cancel = rr(int(l.create.X)-78, l.bottom+14, 70, 36)
	return l
}

func (p *pollEditor) over(r rect) bool { return sheetRectContains(r, p.hoverX, p.hoverY) }
func (p *pollEditor) textInputRect() (rect, bool) {
	l := p.layout()
	r := l.field(p.field)
	if p.calendar || p.discard || p.owner.pending != nil || int(r.Y+r.H) <= l.top || int(r.Y) >= l.bottom {
		return rect{}, false
	}
	d := p.owner
	e := d.entryEditor()
	x, y := int(r.X)+12, int(r.Y)+7
	if p.field == 0 {
		lines, first, at := p.pollLines(d, int(r.W)-24)
		x += width(d.entryPart(lines[at].start, e.head), 14, 0)
		y += (at - first) * 19
	} else {
		x += width(d.entryPart(0, e.head), 14, 0) - d.entryOffset
	}
	return rr(min(x+width(e.preedit, 14, 0), int(r.X+r.W)-10), max(l.top, min(y, l.bottom-18)), 2, 20), true
}
func (p *pollEditor) draw(d *deskSheet) {
	l := p.layout()
	x, y, w, h := l.x, l.y, l.w, l.h
	t, c := theme, chromeTokens()
	tint(0, 0, W, H, c.curtainRGB, c.curtainA)
	drawOverlayShadow(x, y, w, h, sheetModalR)
	box(x, y, w, h, sheetModalR, t.bg)
	strokeBoxAlpha(x, y, w, h, sheetModalR, c.borderRGB, c.borderA)
	str(x+16, y+24, 16, d.title, t.fg, 1)
	if p.over(l.close) {
		circle(x+w-38, y+10, 28, t.hover)
	}
	ico("Close_24_Line", x+w-24, y+24, 20, t.sub)
	fill(x+1, y+48, w-2, 1, t.line)
	clipPush(x+1, l.top, w-2, l.bottom-l.top)
	q := l.question
	str(int(q.X), int(q.Y)-18, 14, "Chủ đề bình chọn", t.fg, 1)
	p.drawQuestion(q)
	str(int(q.X), int(l.options[0].Y)-19, 14, "Các lựa chọn", t.fg, 1)
	for i, r := range l.options {
		if int(r.Y) > l.bottom || int(r.Y+r.H)+26 < l.top {
			continue
		}
		field := d
		if p.field != i+1 {
			field = &deskSheet{inputBlur: true, hint: fmt.Sprintf("Lựa chọn %d", i+1), input: p.req.Options[i]}
		}
		b := sheetBounds{x: int(r.X) - 16, y: int(r.Y) - sheetInputY, w: int(r.W) + 32}
		reserve := 0
		if i >= pollMinOptions {
			reserve = 30
		}
		field.drawEntryInset(b, reserve)
		if i >= pollMinOptions {
			a := l.remove[i]
			col := t.soft
			if p.over(a) {
				col = t.fg
			}
			box(int(a.X), int(a.Y), int(a.W), int(a.H), 3, c.inputOutlineBG)
			ico("circleX-icon", int(a.X)+15, int(a.Y)+16, 16, col)
		}
		if p.duplicate(i) {
			str(int(r.X), int(r.Y+r.H)+11, 12, "Phương án được thêm đã tồn tại", t.err, 0)
		}
	}
	if len(l.options) < pollMaxOptions {
		fg := t.accent
		if !p.allowAdd() {
			fg = t.soft
		} else if p.over(l.add) {
			box(int(l.add.X), int(l.add.Y), int(l.add.W), 36, 4, t.hover)
		}
		center(int(l.add.X+l.add.W/2), int(l.add.Y)+18, 14, "+  Thêm lựa chọn", fg, 1)
	}
	if p.settings {
		p.drawSettings(l)
	}
	clipPop()
	if l.maxScroll > 0 {
		drawScrollbar(x+w-8, l.top, l.bottom-l.top, l.maxScroll+l.bottom-l.top, l.bottom-l.top, p.offset)
	}
	fill(x+1, l.bottom, w-2, 1, t.line)
	gear := t.sub
	if p.settings {
		gear = t.accent
	}
	if p.settings || p.over(l.gear) {
		box(int(l.gear.X), int(l.gear.Y), 36, 36, sheetBtnR, t.field)
	}
	ico("outline-settings", int(l.gear.X)+18, int(l.gear.Y)+18, 22, gear)
	p.button(l.cancel, d.cancelLabel, false, d.pending != nil)
	_, msg := validateCreatePollReq(p.req, pollNowMS())
	p.button(l.create, d.ok, true, d.pending != nil || msg != "")
	if d.status != "" {
		avail := int(l.cancel.X) - x - 67
		if avail > 90 {
			str(x+60, l.bottom+32, 12, truncateText(d.status, avail, 12, 0), t.err, 0)
		} else {
			box(x+8, l.bottom-32, w-16, 30, 4, t.bg)
			center(x+w/2, l.bottom-17, 12, truncateText(d.status, w-26, 12, 0), t.err, 0)
		}
	}
	if p.calendar {
		p.drawCalendar(l)
	}
	if p.discard {
		p.drawDiscard()
	}
}
func (p *pollEditor) button(r rect, text string, primary, disabled bool) {
	t, c := theme, chromeTokens()
	bg, fg := c.btnSecondary, c.btnSecondaryFG
	if primary {
		bg, fg = c.btnPrimary, c.btnPrimaryFG
	}
	if disabled {
		bg, fg = t.field, t.soft
	} else if p.over(r) {
		if primary {
			bg = c.btnPrimaryHover
		} else {
			bg = c.btnSecondaryHover
		}
	}
	box(int(r.X), int(r.Y), int(r.W), int(r.H), sheetBtnR, bg)
	center(int(r.X+r.W/2), int(r.Y+r.H/2), 15, text, fg, 1)
}
func (p *pollEditor) drawSettings(l pollCreateLayout) {
	t := theme
	a := l.deadline
	x, y, w := int(a.X), int(a.Y), int(a.W)
	str(x, y-18, 14, "Thời hạn bình chọn", t.fg, 1)
	col, caption := t.sub, "Không thời hạn"
	if p.req.ExpiredTime > 0 {
		col = t.fg
		caption = time.UnixMilli(p.req.ExpiredTime).In(time.Local).Format("15:04  02/01/2006")
	}
	strokeBox(x, y, w, 38, 4, t.line)
	ico("outline-calendar", x+18, y+19, 17, t.sub)
	str(x+36, y+19, 14, truncateText(caption, w-74, 14, 0), col, 0)
	if p.req.ExpiredTime > 0 {
		ico("circleX-icon", x+w-19, y+19, 16, t.sub)
	}
	fill(x, y+51, w, 1, t.line)
	str(x, y+72, 14, "Thiết lập nâng cao", t.fg, 1)
	title := [5]string{"Ghim lên đầu trò chuyện", "Chọn nhiều phương án", "Có thể thêm phương án", "Ẩn kết quả khi chưa bình chọn", "Ẩn người bình chọn"}
	value := [5]bool{p.req.PinAct, p.req.AllowMultiChoices, p.req.AllowAddNewOption && !p.req.HideVotePreview, p.req.HideVotePreview, p.req.IsAnonymous}
	for i, r := range l.settings {
		cy := int(r.Y) + 18
		disabled := i == 0 && !p.canPin || i == 2 && p.req.HideVotePreview
		if i == 3 {
			fill(x, cy-56, w, 1, t.line)
			str(x, cy-34, 14, "Bình chọn ẩn danh", t.fg, 1)
		}
		col := t.fg
		if disabled {
			col = t.soft
		}
		str(x, cy, 14, truncateText(title[i], w-46, 14, 0), col, 0)
		drawZaloToggle(x+w-36, cy, value[i], disabled)
	}
}
func (p *pollEditor) pollLines(d *deskSheet, w int) (lines []draftLine, first, at int) {
	e := d.entryEditor()
	// SDL asks for the caret position during idle and mouse events. Reuse
	// line breaks until the question or its available width changes.
	if p.measuredQuestion != d.input || p.questionWidth != w || p.questionLines == nil {
		p.measuredQuestion, p.questionWidth = d.input, w
		start := 0
		for i := 0; i < e.end(); i++ {
			newline := d.entryPart(i, i+1) == "\n"
			if newline || i > start && width(d.entryPart(start, i+1), 14, 0) > w {
				lines = append(lines, draftLine{start, i})
				start = i
				if newline {
					start++
				}
			}
		}
		p.questionLines = append(lines, draftLine{start, e.end()})
	}
	lines = p.questionLines
	for i, l := range lines {
		if e.head >= l.start {
			at = i
		}
	}
	return lines, max(0, at-3), at
}
func (p *pollEditor) drawQuestion(r rect) {
	d, t, c := p.owner, theme, chromeTokens()
	if p.field != 0 {
		d = &deskSheet{inputBlur: true, hint: "Đặt câu hỏi bình chọn", input: p.req.Question}
	}
	x, y, w := int(r.X), int(r.Y), int(r.W)
	col := t.line
	if d.inputFocused() {
		col = c.inputFocusBorder
	}
	box(x, y, w, 104, 4, c.inputOutlineBG)
	strokeBox(x, y, w, 104, 4, col)
	e := d.entryEditor()
	clipPush(x+10, y+5, w-20, 78)
	if d.input == "" && e.preedit == "" {
		str(x+12, y+17, 14, d.hint, t.soft, 0)
	}
	lines, first, at := p.pollLines(d, w-24)
	a, b := e.span()
	for i := first; i < min(len(lines), first+4); i++ {
		line := lines[i]
		cy := y + 17 + (i-first)*19
		if left, right := max(a, line.start), min(b, line.end); left < right {
			fill(x+12+width(d.entryPart(line.start, left), 14, 0), cy-9, width(d.entryPart(left, right), 14, 0), 19, c.selectionBG)
		}
		s := d.entryPart(line.start, line.end)
		if i == at && d.inputFocused() {
			prefix := d.entryPart(line.start, e.head)
			s = prefix + e.preedit + d.entryPart(e.head, line.end)
			fill(x+12+width(prefix+e.preedit, 14, 0), cy-9, 1, 18, t.fg)
		}
		str(x+12, cy, 14, s, t.fg, 0)
	}
	clipPop()
	text := fmt.Sprintf("%d/%d", utf8.RuneCountInString(d.input), pollMaxQuestionRunes)
	str(x+w-12-width(text, 12, 0), y+90, 12, text, t.sub, 0)
}
