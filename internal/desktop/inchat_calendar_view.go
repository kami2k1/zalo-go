package desktop

import (
	"fmt"
	"time"
)

func (c *inChatCalendar) size() (int, int) {
	if c.v2 {
		if !c.presets {
			return 284, 464
		}
		if W < 458 {
			return 284, 506
		}
		return 446, 464
	}
	if c.expanded {
		return 312, 528
	}
	return 312, 220
}

func (f *inChatPicker) drawDates(pref inChatFilter) {
	c, r, t := &f.dates, f.bounds, theme
	if r.W < 120 || r.H < 110 {
		return
	}
	now := time.Now()
	add := func(key string, a shellRect) {
		f.hits = append(f.hits, inChatPickerHit{rect: a, key: key})
	}
	presets := []struct{ key, old, new string }{
		{"week", "7 ngày trước", "7 ngày qua"}, {"month", "30 ngày trước", "30 ngày qua"}, {"quarter", "3 tháng trước", "3 tháng qua"},
	}
	if c.v2 && c.presets {
		side := r.W > 284
		if side {
			fill(r.right()-285, r.Y, 1, r.H, t.line)
		}
		for i, it := range presets {
			sw := (r.W - 12) / 3
			a := shellRect{r.X + 6 + sw*i, r.Y + 6, sw, 32}
			if side {
				a = shellRect{r.X + 16, r.Y + 8 + i*44, 130, 40}
			}
			add(it.key, a)
			start, stop := inChatDatePreset(now, true, it.key)
			if !c.empty() && start == c.bound[0].UnixMilli() && dayStart(time.UnixMilli(stop)).Equal(c.bound[1]) {
				box(a.X, a.Y, a.W, a.H, 6, t.selected)
			} else if inChatHovered(a) {
				box(a.X, a.Y, a.W, a.H, 6, t.hover)
			}
			if side {
				str(a.X+10, a.cy(), 14, it.new, t.fg, 1)
			} else {
				center(a.cx(), a.cy(), 12, trim(it.new, a.W-6, 12, 1), t.fg, 1)
			}
		}
		if side {
			r.X, r.W = r.right()-284, 284
		} else {
			r.Y += 42
			r.H -= 42
		}
	}
	if !c.v2 {
		if !c.expanded || r.H >= 470 {
			str(r.X+14, r.Y+17, 13, "Gợi ý thời gian", t.sub, 1)
			for i, it := range presets {
				a := shellRect{r.X + 6, r.Y + 32 + i*35, r.W - 12, 34}
				add(it.key, a)
				if inChatHovered(a) {
					box(a.X, a.Y, a.W, a.H, 5, t.hover)
				}
				str(a.X+10, a.cy(), 14, it.old, t.fg, 0)
			}
			fill(r.X, r.Y+141, r.W, 1, t.line)
			r.Y += 145
			r.H -= 145
		}
		str(r.X+12, r.Y+14, 13, "Chọn khoảng thời gian", t.sub, 1)
		c.drawFields(r, 31, now, add)
		if !c.expanded {
			return
		}
		r.Y += 70
		r.H -= 70
	}
	if r.H < 145 {
		return
	}
	button := func(key string, a shellRect, label string, disabled bool) {
		fg := t.fg
		if disabled {
			fg = t.fgDisabled
		} else {
			add(key, a)
		}
		if key == "prev" || key == "next" {
			icon := "icon-solid-left"
			if key == "next" {
				icon = "icon-solid-right"
			}
			if !disabled && inChatHovered(a) {
				box(a.X, a.Y, a.W, a.H, 6, t.hover)
			}
			ico(icon, a.cx(), a.cy(), 16, fg)
			return
		}
		bg := t.tile
		if disabled {
			bg = t.bgDisabled
		} else if key == "confirm" {
			fg = chromeTokens().btnPrimaryFG
			bg = t.accent
		} else if inChatHovered(a) {
			bg = t.hover
		}
		box(a.X, a.Y, a.W, a.H, 7, bg)
		center(a.cx(), a.cy(), 14, label, fg, 1)
	}
	prev, next := shellRect{r.X + 7, r.Y + 6, 32, 30}, shellRect{r.right() - 39, r.Y + 6, 32, 30}
	if c.v2 {
		center(r.cx(), r.Y+21, 16, fmt.Sprintf("Tháng %d - %d", c.month.Month(), c.month.Year()), t.fg, 1)
		c.drawFields(r, 44, now, add)
	} else {
		str(r.X+13, r.Y+21, 15, fmt.Sprintf("Tháng %d, %d", c.month.Month(), c.month.Year()), t.fg, 1)
		prev.X = next.X - 36
	}
	button("prev", prev, "", !c.v2 && c.month.Year() <= 1982)
	button("next", next, "", c.month.AddDate(0, 1, 0).After(now))
	top, foot := 42, 49
	if c.v2 {
		top, foot = 100, 68
	}
	body := shellRect{r.X + 8, r.Y + top, r.W - 16, r.H - top - foot}
	if c.v2 {
		body.X += 8
		body.W -= 16
	}
	f.drawDays(body, now)
	enabled := c.canApply(pref, now)
	if c.v2 {
		fill(r.X+16, r.bottom()-62, r.W-32, 1, t.line)
		w := (r.W - 44) / 2
		button("reset", shellRect{r.X + 16, r.bottom() - 51, w, 39}, "Đặt lại", c.empty())
		button("confirm", shellRect{r.right() - 16 - w, r.bottom() - 51, w, 39}, "Xác nhận", !enabled)
	} else {
		button("cancel", shellRect{r.right() - 190, r.bottom() - 40, 76, 32}, "Hủy", false)
		button("confirm", shellRect{r.right() - 106, r.bottom() - 40, 94, 32}, "Xác nhận", !enabled)
	}
}

func (c *inChatCalendar) drawFields(r shellRect, y int, now time.Time, add func(string, shellRect)) {
	t := theme
	pad, gap, h := 12, 8, 32
	if c.v2 {
		pad, gap, h = 16, 24, 39
		center(r.cx(), r.Y+y+h/2, 14, "–", t.sub, 0)
	}
	w := (r.W - 2*pad - gap) / 2
	issue := c.issue(now)
	if issue == "incomplete" {
		issue = ""
	}
	for side, key := range []string{"start", "end"} {
		a := shellRect{r.X + pad + side*(w+gap), r.Y + y, w, h}
		c.fields[side] = a
		add(key, a)
		active := c.expanded && c.active == side
		line := t.line
		if active || inChatHovered(a) {
			line = t.accent
		}
		if issue != "" && active {
			line = t.badgeRed
		}
		strokeBox(a.X, a.Y, a.W, a.H, 6, line)
		txt, fg := c.fieldText(side), t.fg
		if txt == "" {
			txt = [2]string{"Từ ngày", "Đến ngày"}[side]
			fg = t.sub
		}
		if !c.v2 {
			icon := "outline-calendar"
			if !c.bound[side].IsZero() && inChatHovered(a) {
				icon = "Close_24_Line"
			}
			ico(icon, a.right()-15, a.cy(), 15, t.sub)
		}
		clipPush(a.X+4, a.Y, a.W-8, a.H)
		if active && c.typing {
			if l, h := c.edit.span(); l != h {
				x := a.X + 8 + width(c.edit.part(0, l), 14, 0)
				fill(x, a.cy()-10, width(c.edit.part(l, h), 14, 0), 20, chromeTokens().selectionBG)
			}
		}
		str(a.X+8, a.cy(), 14, txt, fg, 0)
		if active && c.typing {
			fill(c.caretX(), a.cy()-9, 1, 18, t.fg)
		}
		clipPop()
	}
	if c.v2 && issue != "" {
		str(r.X+16, r.Y+y+h+9, 11, trim(issue, r.W-32, 11, 0), t.badgeRed, 0)
	}
}

func (c *inChatCalendar) caretX() int {
	return c.fields[c.active].X + 8 + width(c.edit.part(0, c.edit.head), 14, 0)
}

func (f *inChatPicker) drawDays(body shellRect, now time.Time) {
	c, t := &f.dates, theme
	if body.W < 70 || body.H < 84 {
		return
	}
	first := 0
	if c.v2 {
		first = 1
	}
	cw, ch := body.W/7, body.H/7
	left := body.X + (body.W-cw*7)/2
	for i := 0; i < 7; i++ {
		s := []string{"CN", "T2", "T3", "T4", "T5", "T6", "T7"}[(first+i)%7]
		center(left+i*cw+cw/2, body.Y+ch/2, min(14, ch-1), s, t.sub, 1)
	}
	offset := (int(c.month.Weekday()) + 7 - first) % 7
	today := dayStart(now)
	for pos := 0; pos < 42; pos++ {
		day := pos - offset + 1
		d := c.month.AddDate(0, 0, day-1)
		a := shellRect{left + pos%7*cw, body.Y + (1+pos/7)*ch, cw, ch}
		enabled := c.enabled(d, now)
		if enabled {
			f.hits = append(f.hits, inChatPickerHit{rect: a, key: "day", day: day})
		}
		fg := t.fg
		if d.Month() != c.month.Month() {
			fg = t.sub
		}
		if !enabled {
			fg = t.fgDisabled
		}
		if d.Equal(today) {
			fg = t.accent
		}
		s := max(10, min(cw, ch)-2)
		x, y := a.cx()-s/2, a.cy()-s/2
		if !c.bound[0].IsZero() && d.After(c.bound[0]) && d.Before(c.bound[1]) {
			fill(a.X, y, a.W, s, t.infoBg)
		}
		if d.Equal(c.bound[0]) || d.Equal(c.bound[1]) {
			if c.v2 && !c.bound[0].IsZero() && c.bound[0].Before(c.bound[1]) {
				if d.Equal(c.bound[0]) {
					fill(a.cx(), y, a.right()-a.cx(), s, t.infoBg)
				} else {
					fill(a.X, y, a.cx()-a.X, s, t.infoBg)
				}
			}
			box(x, y, s, s, s/2, t.accent)
			fg = chromeTokens().btnPrimaryFG
		} else if enabled && inChatHovered(a) {
			box(x, y, s, s, s/2, t.hover)
		}
		if d.Equal(c.cursor) {
			strokeBox(x, y, s, s, s/2, t.accent)
		}
		center(a.cx(), a.cy(), min(14, ch-1), fmt.Sprint(d.Day()), fg, 0)
	}
}
