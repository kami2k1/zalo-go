package desktop

import (
	"fmt"
	"strings"
	"time"
)

func (p *pollEditor) click(d *deskSheet, x, y int, right bool) {
	if right || d.pending != nil {
		return
	}
	hit := func(r rect) bool { return sheetRectContains(r, x, y) }
	if p.discard {
		_, no, yes := pollDiscardLayout()
		if hit(no) {
			p.discard = false
		} else if hit(yes) {
			d.close(false)
		}
		return
	}
	l := p.layout()
	if p.calendar {
		p.calendarClick(l, x, y)
		return
	}
	switch {
	case hit(l.close) || hit(l.cancel):
		p.cancel()
		return
	case hit(l.gear):
		p.settings = !p.settings
		l = p.layout()
		if p.settings && l.compact {
			// Begin at the date label. Opening settings must not cut off
			// the first visible heading on short windows.
			p.offset = min(l.maxScroll, max(0, p.offset+int(l.deadline.Y)-l.top-42))
		} else {
			p.offset = 0
		}
		return
	case hit(l.create):
		if _, msg := validateCreatePollReq(p.req, pollNowMS()); msg == "" {
			p.submit()
		}
		return
	case y < l.top || y >= l.bottom:
		return
	case hit(l.question):
		p.focus(0)
		e := d.entryEditor()
		lines, first, _ := p.pollLines(d, int(l.question.W)-24)
		row := lines[min(len(lines)-1, first+min(3, max(0, (y-int(l.question.Y)-7)/19)))]
		n := row.start
		for n < row.end && width(d.entryPart(row.start, n), 14, 0)+width(d.entryPart(row.start, n+1), 14, 0) <= 2*(x-int(l.question.X)-12) {
			n++
		}
		e.move(n, false)
		return
	case hit(l.add):
		p.appendOption()
		return
	}
	for i, r := range l.options {
		if i >= pollMinOptions && hit(l.remove[i]) {
			p.removeOption(i)
			return
		}
		if hit(r) {
			p.focus(i + 1)
			d.placeInput(x-int(r.X)+16, false)
			d.entry.selecting = false
			return
		}
	}
	if !p.settings {
		return
	}
	if hit(l.deadline) {
		if p.req.ExpiredTime > 0 && hit(l.clearDate) {
			p.req.ExpiredTime = 0
			return
		}
		p.month = pollNow().In(time.Local).Truncate(time.Minute).Add(time.Hour)
		if p.req.ExpiredTime > 0 {
			p.month = time.UnixMilli(p.req.ExpiredTime).In(time.Local)
		}
		p.calendar = true
		return
	}
	for i, r := range l.settings {
		if !hit(r) {
			continue
		}
		switch i {
		case 0:
			if p.canPin {
				p.req.PinAct = !p.req.PinAct
			}
		case 1:
			p.req.AllowMultiChoices = !p.req.AllowMultiChoices
		case 2:
			if !p.req.HideVotePreview {
				p.req.AllowAddNewOption = !p.req.AllowAddNewOption
			}
		case 3:
			p.req.HideVotePreview = !p.req.HideVotePreview
		case 4:
			p.req.IsAnonymous = !p.req.IsAnonymous
		}
		return
	}
}
func pollDiscardLayout() (rect, rect, rect) {
	w, h := min(404, W-20), 178
	x, y := (W-w)/2, (H-h)/2
	return rr(x, y, w, h), rr(x+w-258, y+126, 76, 36), rr(x+w-174, y+126, 158, 36)
}
func (p *pollEditor) drawDiscard() {
	r, no, yes := pollDiscardLayout()
	x, y, w := int(r.X), int(r.Y), int(r.W)
	c := chromeTokens()
	tint(0, 0, W, H, c.curtainRGB, c.curtainA)
	drawOverlayShadow(x, y, w, 178, sheetModalR)
	box(x, y, w, 178, sheetModalR, theme.bg)
	str(x+16, y+24, 16, "Hủy bình chọn", theme.fg, 1)
	fill(x+1, y+48, w-2, 1, theme.line)
	str(x+16, y+78, 14, "Bạn có muốn huỷ bình chọn đang tạo?", theme.fg, 0)
	p.button(no, "Không", false, false)
	p.button(yes, "Hủy tạo bình chọn", true, false)
}

// The date picker is local to this draft. Navigating months must not write
// an expiry value until a future time is confirmed.
type pollDateLayout struct {
	body, prev, next, lessHour, moreHour, lessMinute, moreMinute, ok rect
	days                                                             [42]rect
}

func (p *pollEditor) dateLayout(l pollCreateLayout) pollDateLayout {
	var a pollDateLayout
	w, h := min(296, W-12), min(346, H-8)
	x := max(6, min(W-w-6, int(l.deadline.X+l.deadline.W)-w))
	y := max(4, min(int(l.deadline.Y+l.deadline.H)+3, H-h-4))
	a.body = rr(x, y, w, h)
	a.prev, a.next = rr(x+6, y+4, 32, 32), rr(x+w-38, y+4, 32, 32)
	cw, rh := (w-16)/7, (h-118)/6
	for i := range a.days {
		a.days[i] = rr(x+8+(i%7)*cw, y+63+(i/7)*rh, cw, rh)
	}
	yy := y + h - 46
	a.lessHour, a.moreHour = rr(x+6, yy, 24, 32), rr(x+56, yy, 24, 32)
	a.lessMinute, a.moreMinute = rr(x+89, yy, 24, 32), rr(x+139, yy, 24, 32)
	a.ok = rr(x+w-110, yy, 100, 32)
	return a
}
func pollCenter(r rect, text string, col uint32) {
	center(int(r.X+r.W/2), int(r.Y+r.H/2), 14, text, col, 0)
}
func (p *pollEditor) dateAt(idx int) time.Time {
	m := p.month
	first := time.Date(m.Year(), m.Month(), 1, m.Hour(), m.Minute(), 0, 0, m.Location())
	return first.AddDate(0, 0, idx-int(first.Weekday()))
}
func (p *pollEditor) drawCalendar(l pollCreateLayout) {
	a, t := p.dateLayout(l), theme
	x, y, w, h := int(a.body.X), int(a.body.Y), int(a.body.W), int(a.body.H)
	drawOverlayShadow(x, y, w, h, 5)
	box(x, y, w, h, 5, t.bg)
	strokeBox(x, y, w, h, 5, t.line)
	center(x+w/2, y+20, 14, fmt.Sprintf("Tháng %d, %d", p.month.Month(), p.month.Year()), t.fg, 1)
	pollCenter(a.prev, "‹", t.fg)
	pollCenter(a.next, "›", t.fg)
	today := pollNow().In(time.Local)
	for i, r := range a.days {
		if i < 7 {
			center(int(r.X+r.W/2), y+50, 13, []string{"CN", "T2", "T3", "T4", "T5", "T6", "T7"}[i], t.sub, 1)
		}
		date := p.dateAt(i)
		if date.Month() != p.month.Month() {
			continue
		}
		col := t.fg
		if date.Format("20060102") < today.Format("20060102") {
			col = t.soft
		} else if date.Day() == p.month.Day() {
			box(int(r.X)+1, int(r.Y)+1, int(r.W)-2, int(r.H)-2, 6, t.accent)
			col = chromeTokens().btnPrimaryFG
		} else if p.over(r) {
			box(int(r.X)+1, int(r.Y)+1, int(r.W)-2, int(r.H)-2, 6, t.hover)
		}
		pollCenter(r, fmt.Sprint(date.Day()), col)
	}
	fill(x+8, y+h-54, w-16, 1, t.line)
	for _, b := range []rect{a.lessHour, a.lessMinute} {
		pollCenter(b, "−", t.accent)
	}
	for _, b := range []rect{a.moreHour, a.moreMinute} {
		pollCenter(b, "+", t.accent)
	}
	center(x+43, y+h-30, 14, p.month.Format("15"), t.fg, 1)
	center(x+84, y+h-30, 14, ":", t.sub, 1)
	center(x+126, y+h-30, 14, p.month.Format("04"), t.fg, 1)
	p.button(a.ok, "Xác nhận", true, !p.month.After(today))
}
func (p *pollEditor) shiftMonth(delta int) {
	day := p.month.Day()
	m := p.month.AddDate(0, 0, 1-day).AddDate(0, delta, 0)
	p.month = m.AddDate(0, 0, min(day, m.AddDate(0, 1, -1).Day())-1)
}
func (p *pollEditor) calendarClick(l pollCreateLayout, x, y int) {
	a := p.dateLayout(l)
	hit := func(r rect) bool { return sheetRectContains(r, x, y) }
	switch {
	case !hit(a.body):
		p.calendar = false
	case hit(a.ok):
		p.calendarKey(13)
	case hit(a.prev):
		p.shiftMonth(-1)
	case hit(a.next):
		p.shiftMonth(1)
	case hit(a.lessHour):
		p.month = p.month.Add(-time.Hour)
	case hit(a.moreHour):
		p.month = p.month.Add(time.Hour)
	case hit(a.lessMinute):
		p.month = p.month.Add(-time.Minute)
	case hit(a.moreMinute):
		p.month = p.month.Add(time.Minute)
	default:
		for i, r := range a.days {
			date := p.dateAt(i)
			if hit(r) && date.Month() == p.month.Month() && strings.Compare(date.Format("20060102"), pollNow().In(time.Local).Format("20060102")) >= 0 {
				p.month = date
				break
			}
		}
	}
}
func (p *pollEditor) calendarKey(k int) bool {
	switch k {
	case 13:
		if p.month.After(pollNow()) {
			p.req.ExpiredTime = p.month.UnixMilli()
			p.calendar = false
			p.owner.status = ""
		}
	case keyUpArrow:
		p.month = p.month.AddDate(0, 0, -7)
	case keyDownArrow:
		p.month = p.month.AddDate(0, 0, 7)
	case 1073741903:
		p.month = p.month.AddDate(0, 0, 1)
	case 1073741904:
		p.month = p.month.AddDate(0, 0, -1)
	}
	return true
}
