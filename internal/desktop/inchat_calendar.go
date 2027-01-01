package desktop

import (
	"strconv"
	"strings"
	"time"
)

// The server can enable the new range picker independently of its presets.
func inChatDatePickerFlags() (v2, presets bool) {
	if online == nil || online.c == nil {
		return false, true
	}
	cfg := online.c.ChatDisplayConfig()
	return cfg.DatePickerV2, !cfg.DatePickerDisablePresets
}

type inChatCalendar struct {
	v2, presets, expanded, changed bool
	month, cursor                  time.Time
	bound                          [2]time.Time
	fields                         [2]shellRect
	active                         int
	typing                         bool
	edit                           draftEditor
}

const inChatDayLayout = "02/01/2006"

func (p *inChatPanelState) openDates(v2, presets bool) {
	p.filters.open(inChatDatePicker)
	c := &p.filters.dates
	*c = inChatCalendar{v2: v2, presets: presets, expanded: v2}
	for i, ms := range [2]int64{p.filter.StartMS, p.filter.EndMS} {
		if ms != 0 {
			c.bound[i] = dayStart(time.UnixMilli(ms))
		}
	}
	c.show(c.bound[0])
}

func (c *inChatCalendar) show(d time.Time) {
	if d.IsZero() {
		d = time.Now()
	}
	c.month = time.Date(d.Year(), d.Month(), 1, 0, 0, 0, 0, d.Location())
}

// The original picker uses Date.setMonth (roll over) even for "30 ngày
// trước". The newer picker uses inclusive 7/30-day windows and clamps the
// three-month preset and PageUp/PageDown to the actual last local day.
func inChatShiftMonth(d time.Time, delta int) time.Time {
	m := time.Date(d.Year(), d.Month()+time.Month(delta), 1, 0, 0, 0, 0, d.Location())
	return m.AddDate(0, 0, min(d.Day(), m.AddDate(0, 1, -1).Day())-1)
}

func inChatDatePreset(now time.Time, v2 bool, kind string) (int64, int64) {
	if v2 {
		switch kind {
		case "week":
			return inChatPreset(now, 0, 6)
		case "month":
			return inChatPreset(now, 0, 29)
		default:
			_, end := dayBounds(now)
			return inChatShiftMonth(now, -3).UnixMilli(), end - 1
		}
	}
	switch kind {
	case "week":
		return inChatPreset(now, 0, 7)
	case "month":
		return inChatPreset(now, 1, 0)
	default:
		return inChatPreset(now, 3, 0)
	}
}

func (c *inChatCalendar) enabled(d, now time.Time) bool {
	if d.After(now) {
		return false
	}
	if c.active == 1 {
		return c.bound[0].IsZero() || !d.Before(c.bound[0])
	}
	return c.bound[1].IsZero() || !d.After(c.bound[1])
}

func (c *inChatCalendar) choose(d, now time.Time) {
	if !c.enabled(d, now) {
		return
	}
	c.typing = false
	c.bound[c.active] = d
	c.changed = true
	if c.v2 {
		c.show(d)
		c.active = 1 - c.active
	} else if c.bound[1-c.active].IsZero() {
		c.active = 1 - c.active
	}
}

func (c *inChatCalendar) issue(now time.Time) string {
	if c.typing && c.edit.text != "" {
		if len(c.edit.text) != 10 {
			return "incomplete"
		}
		if d, err := time.ParseInLocation(inChatDayLayout, c.edit.text, time.Local); err != nil || d.Year() < 100 {
			return "Định dạng không hợp lệ"
		}
	}
	if c.bound[0].After(now) || c.bound[1].After(now) {
		return "Không thể chọn ngày trong tương lai"
	}
	if !c.bound[1].IsZero() && c.bound[1].Before(c.bound[0]) {
		return "Ngày bắt đầu không được sau ngày kết thúc"
	}
	return ""
}

func (c *inChatCalendar) empty() bool { return c.bound[0].IsZero() && c.bound[1].IsZero() }

func (c *inChatCalendar) canApply(pref inChatFilter, now time.Time) bool {
	if !c.v2 {
		return c.changed
	}
	return (!c.empty() || pref.StartMS != 0 || pref.EndMS != 0) && c.issue(now) == ""
}

func (p *inChatPanelState) applyDates(now time.Time) {
	c := &p.filters.dates
	if !c.canApply(p.filter, now) {
		return
	}
	var start, end int64
	if !c.bound[0].IsZero() {
		start, _ = dayBounds(c.bound[0])
	}
	last := c.bound[1]
	if last.IsZero() && c.v2 && start != 0 {
		last = now
	}
	if !last.IsZero() {
		_, end = dayBounds(last)
		end--
	}
	p.pickDates(start, end)
}

func (p *inChatPanelState) clickDate(h inChatPickerHit, x int) {
	c := &p.filters.dates
	now := time.Now()
	c.cursor = time.Time{}
	switch h.key {
	case "week", "month", "quarter":
		start, end := inChatDatePreset(now, c.v2, h.key)
		if !c.v2 {
			p.pickDates(start, end)
			return
		}
		c.bound = [2]time.Time{dayStart(time.UnixMilli(start)), dayStart(time.UnixMilli(end))}
		c.show(c.bound[0])
		c.active, c.typing = 0, false
	case "start", "end":
		side := 0
		if h.key == "end" {
			side = 1
		}
		if !c.v2 && !c.bound[side].IsZero() && x >= h.rect.right()-25 {
			c.bound[side] = time.Time{}
			c.changed = true
			if !c.expanded {
				p.applyDates(now)
			}
			return
		}
		c.expanded = true
		if c.v2 {
			c.focusField(side, x)
		} else {
			c.active = side
		}
	case "prev", "next":
		c.typing = false
		delta := -1
		if h.key == "next" {
			delta = 1
		}
		if v := c.month.AddDate(0, delta, 0); !v.After(now) {
			c.month = v
		}
	case "day":
		c.choose(c.month.AddDate(0, 0, h.day-1), now)
	case "reset":
		c.active, c.typing = 0, false
		c.bound = [2]time.Time{}
	case "cancel":
		p.filters.close()
	case "confirm":
		p.applyDates(now)
	}
}

func (c *inChatCalendar) fieldText(side int) string {
	if c.typing && c.active == side {
		return c.edit.text
	}
	if d := c.bound[side]; !d.IsZero() {
		return d.Format(inChatDayLayout)
	}
	return ""
}

func (c *inChatCalendar) focusField(side, x int) {
	if !c.typing || side != c.active {
		c.typing = false
		c.edit = draftEditor{standalone: true, editState: editState{text: c.fieldText(side)}}
		c.edit.index()
		c.active, c.typing = side, true
	}
	c.cursor = time.Time{}
	pos := c.edit.end()
	if x >= 0 {
		x -= c.fields[side].X + 8
		for n := 0; n < c.edit.end(); n++ {
			if x*2 < width(c.edit.part(0, n), 14, 0)+width(c.edit.part(0, n+1), 14, 0) {
				pos = n
				break
			}
		}
	}
	c.edit.move(pos, false)
}

// Keep pasted and typed dates in the same local day/month/year format.
// A first digit that cannot begin a two-digit day/month is zero-padded.
func inChatMaskDate(raw string, advance bool) string {
	var out strings.Builder
	var part string
	segment := 0
	for _, r := range raw {
		if segment == 2 {
			if r >= '0' && r <= '9' && len(part) < 4 {
				part += string(r)
			}
			continue
		}
		maximum := [2]int{31, 12}[segment]
		if r == '/' {
			if part == "" || part == "0" {
				continue
			}
		} else {
			if r < '0' || r > '9' {
				continue
			}
			v, _ := strconv.Atoi(part + string(r))
			if v > maximum || part != "" && v == 0 {
				continue
			}
			part += string(r)
			if len(part) < 2 && v*10 <= maximum {
				continue
			}
		}
		if len(part) == 1 {
			part = "0" + part
		}
		out.WriteString(part)
		out.WriteByte('/')
		segment++
		part = ""
	}
	out.WriteString(part)
	if !advance {
		return strings.TrimSuffix(out.String(), "/")
	}
	return out.String()
}

func (c *inChatCalendar) updateField() {
	s := c.edit.text
	if s == "" {
		c.bound[c.active] = time.Time{}
		return
	}
	if len(s) != 10 {
		return
	}
	d, err := time.ParseInLocation(inChatDayLayout, s, time.Local)
	if err == nil && d.Year() >= 100 {
		c.bound[c.active] = d
		c.show(d)
	}
}

func (c *inChatCalendar) replace(a, b int, s string) {
	e := &c.edit
	if a < 0 || b < a || b > len(e.text) {
		return
	}
	prefix := e.text[:a] + s
	raw := prefix + e.text[b:]
	caret := len(prefix)
	if b == len(e.text) {
		raw = inChatMaskDate(raw, s != "")
		caret = len(raw)
	} else {
		// Preserve the other two segments when editing in the middle.
		parts := strings.Split(raw, "/")
		for i := range parts {
			limit := 2
			if i == 2 {
				limit = 4
			}
			parts[i] = parts[i][:min(len(parts[i]), limit)]
		}
		raw = strings.Join(parts[:min(len(parts), 3)], "/")
	}
	if raw != e.text {
		e.replace(0, e.end(), raw)
		e.move(min(caret, e.end()), false)
		c.updateField()
	}
}

func (c *inChatCalendar) text(s string) {
	if !c.v2 || !c.typing {
		return
	}
	s = strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' || r == '/' {
			return r
		}
		return -1
	}, s)
	if s != "" {
		a, b := c.edit.span()
		c.replace(a, b, s[:min(16, len(s))])
	}
}

func (c *inChatCalendar) key(code int, ctrl, shift bool) {
	if !c.v2 {
		return
	}
	if code == 9 {
		if c.typing && (c.active == 0 && !shift || c.active == 1 && shift) {
			c.focusField(1-c.active, -1)
		} else if c.typing {
			c.typing = false
			c.cursor = c.defaultCursor()
		} else if shift {
			c.focusField(1, -1)
		} else {
			c.focusField(0, -1)
		}
		return
	}
	if c.typing {
		e := &c.edit
		a, b := e.span()
		switch {
		case ctrl && code == 'v':
			pasteFindClipboard()
		case code == keyHome:
			e.move(0, shift)
		case code == keyEnd:
			e.move(e.end(), shift)
		case code == 8 || code == 127:
			if a == b {
				if code == 8 {
					for a > 0 && e.text[a-1] == '/' {
						a--
					}
					if a > 0 {
						a--
					}
				} else {
					for b < len(e.text) && e.text[b] == '/' {
						b++
					}
					if b < len(e.text) {
						b++
					}
				}
			}
			if a != b {
				c.replace(a, b, "")
			}
		default:
			if e.key(code, ctrl, shift) {
				c.updateField()
			}
		}
		return
	}
	d := c.cursor
	if d.IsZero() {
		d = c.defaultCursor()
	}
	switch code {
	case keyLeft:
		d = d.AddDate(0, 0, -1)
	case keyRight:
		d = d.AddDate(0, 0, 1)
	case keyUpArrow:
		d = d.AddDate(0, 0, -7)
	case keyDownArrow:
		d = d.AddDate(0, 0, 7)
	case 1073741899:
		d = inChatShiftMonth(d, -1)
	case 1073741902:
		d = inChatShiftMonth(d, 1)
	case 13, ' ':
		if !c.cursor.IsZero() {
			c.choose(d, time.Now())
		}
		return
	default:
		return
	}
	c.show(d)
	c.cursor = d
}

func (c *inChatCalendar) defaultCursor() time.Time {
	d := c.bound[0]
	if d.Year() == c.month.Year() && d.Month() == c.month.Month() {
		return d
	}
	return c.month
}
