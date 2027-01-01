package desktop

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func dayStartIn(t time.Time, loc *time.Location) time.Time {
	if loc == nil {
		loc = time.Local
	}
	y, m, d := t.In(loc).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, loc)
}

func dayStart(t time.Time) time.Time {
	return dayStartIn(t, time.Local)
}

// dayBounds returns the half-open millisecond interval [start, stop) for the
// local calendar day containing t in t's timezone, accurately spanning 23-hour
// and 25-hour DST transition days.
func dayBounds(t time.Time) (int64, int64) {
	loc := t.Location()
	if loc == nil {
		loc = time.Local
	}
	start := dayStartIn(t, loc)
	stop := start.AddDate(0, 0, 1)
	return start.UnixMilli(), stop.UnixMilli()
}

func dateLabelIn(t, now time.Time, loc *time.Location) string {
	if loc == nil {
		loc = time.Local
	}
	today := dayStartIn(now, loc)
	target := dayStartIn(t, loc)
	if target.Equal(today) {
		return "Hôm nay"
	}
	if target.Equal(today.AddDate(0, 0, -1)) {
		return "Hôm qua"
	}
	return target.Format("02/01/2006")
}

func dateLabel(t time.Time) string {
	return dateLabelIn(t, time.Now(), time.Local)
}

func countTimestampsInMonth(timestamps []int64, first time.Time) [32]int {
	var counts [32]int
	loc := first.Location()
	if loc == nil {
		loc = time.Local
	}
	year, month := first.Year(), first.Month()
	for _, ts := range timestamps {
		dt := time.UnixMilli(ts).In(loc)
		if dt.Year() == year && dt.Month() == month {
			d := dt.Day()
			if d >= 1 && d <= 31 {
				counts[d]++
			}
		}
	}
	return counts
}

func findLocalEndOfDayMessage(db *sampleDB, cid int, day time.Time) (string, error) {
	start, stop := dayBounds(day)
	var mid string
	err := db.QueryRow(
		"SELECT id FROM messages WHERE cid=? AND at>=? AND at<? AND body<>'Tin nhắn đã thu hồi' ORDER BY at DESC,id DESC LIMIT 1",
		cid, start, stop,
	).Scan(&mid)
	return mid, err
}

// findArchiveEndOfDayMessage scans the local day's stored rows newest-first and
// returns the latest non-recalled, non-transient message so recalled/TTL tail rows
// never mask valid earlier messages on the same day.
func findArchiveEndOfDayMessage(ctx context.Context, a *archive, id model.ID, day time.Time) (string, error) {
	start, stop := dayBounds(day)
	tag := a.tag(id.String())[:12:12]
	rows, err := a.db.QueryContext(
		ctx,
		"SELECT mid,body FROM history WHERE thread=? AND hidden=0 AND ts>=? AND ts<? ORDER BY ts DESC,seq DESC",
		tag, start, stop,
	)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	for rows.Next() {
		var hash, enc []byte
		if err = rows.Scan(&hash, &enc); err != nil {
			return "", err
		}
		raw, err := a.aead.Open(nil, nil, enc, append(tag, hash...))
		if err != nil {
			return "", err
		}
		var m inbox.Message
		unmarshalErr := json.Unmarshal(raw, &m)
		clear(raw)
		if unmarshalErr != nil {
			return "", unmarshalErr
		}
		if !m.Recalled && !m.Transient && m.ID != "" && m.At >= start && m.At < stop {
			return m.ID, nil
		}
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	return "", sql.ErrNoRows
}

// Dates are calendar days in c.location(), including when a day has 23 or 25 hours.
// Count by timestamp only; decrypt rows on the day the user opens.
type chatCalendar struct {
	first, cursor time.Time
	loc           *time.Location
	slot          int
	thread        model.ID
	counts        [32]int
	view          *deskSheet
}

func (c *chatCalendar) location() *time.Location {
	if c != nil && c.loc != nil {
		return c.loc
	}
	return time.Local
}

func openCalendar() {
	date := time.Now()
	if groups != nil && groups.pageOffset >= 0 && groups.pageOffset < len(groups.page) && groups.page[groups.pageOffset].At > 0 {
		date = time.UnixMilli(groups.page[groups.pageOffset].At)
	}
	calendarAt(date)
}

func calendarAt(date time.Time) {
	loc := date.Location()
	if loc == nil {
		loc = time.Local
	}
	calendarAtIn(date, loc)
}

func calendarAtIn(date time.Time, loc *time.Location) {
	if groups == nil || selected < 0 || selected >= len(groups.rows) {
		return
	}
	if local == nil && (online == nil || online.archive == nil) {
		notice("Cần bật lưu lịch sử trên máy để tìm theo ngày")
		return
	}
	if loc == nil {
		loc = time.Local
	}
	date = dayStartIn(date, loc)
	if date.Year() < 1970 || date.Year() > 9999 {
		return
	}
	d := newSheet("Tìm theo ngày", nil)
	first := time.Date(date.Year(), date.Month(), 1, 0, 0, 0, 0, loc)
	c := &chatCalendar{first: first, cursor: date, loc: loc, slot: selected, thread: groups.rows[selected].ID, view: d}
	d.calendar = c
	start, stop := c.first.UnixMilli(), c.first.AddDate(0, 1, 0).UnixMilli()
	if local != nil {
		rows, err := local.Query("SELECT at FROM messages WHERE cid=? AND at>=? AND at<? AND body<>'Tin nhắn đã thu hồi'", selected, start, stop)
		if err != nil {
			d.status = "Không đọc được tin trên máy"
			return
		}
		defer rows.Close()
		var tsList []int64
		for rows.Next() {
			var ts int64
			if rows.Scan(&ts) != nil {
				d.status = "Không đọc được tin trên máy"
				return
			}
			tsList = append(tsList, ts)
		}
		if rows.Err() != nil {
			d.status = "Không đọc được tin trên máy"
			return
		}
		c.counts = countTimestampsInMonth(tsList, c.first)
		return
	}
	a, id := online.archive, c.thread
	d.async(false, func(ctx context.Context, _ *zalo.Client) (func(), error) {
		rows, err := a.db.QueryContext(ctx, "SELECT ts FROM history WHERE thread=? AND hidden=0 AND ts>=? AND ts<?", a.tag(id.String())[:12], start, stop)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var tsList []int64
		for rows.Next() {
			var ts int64
			if err = rows.Scan(&ts); err != nil {
				return nil, err
			}
			tsList = append(tsList, ts)
		}
		if err = rows.Err(); err != nil {
			return nil, err
		}
		counts := countTimestampsInMonth(tsList, first)
		return func() { c.counts = counts }, nil
	})
}

func (c *chatCalendar) openDay(day int) {
	if c.view != sheet || groups == nil || c.slot != selected || selected < 0 || selected >= len(groups.rows) || groups.rows[selected].ID != c.thread || day < 1 || day > c.length() || c.view.pending != nil {
		return
	}
	c.cursor = time.Date(c.first.Year(), c.first.Month(), day, 0, 0, 0, 0, c.location())
	c.view.status = ""
	if c.counts[day] == 0 {
		c.view.status = "Không có tin đã lưu trong ngày này"
		return
	}
	jump := func(mid string) {
		if c.view == sheet && groups != nil && c.slot == selected && selected >= 0 && selected < len(groups.rows) && groups.rows[selected].ID == c.thread {
			dismissSheet()
			groups.selection = nil
			searchInChat = false
			focus = ""
			jumpMessage(c.slot, c.thread, mid, "")
		}
	}
	if local != nil {
		mid, err := findLocalEndOfDayMessage(local, c.slot, c.cursor)
		if err != nil {
			c.view.status = "Tin nhắn không còn trên máy"
			return
		}
		jump(mid)
		return
	}
	a, id, targetDay := online.archive, c.thread, c.cursor
	c.view.async(false, func(ctx context.Context, _ *zalo.Client) (func(), error) {
		mid, err := findArchiveEndOfDayMessage(ctx, a, id, targetDay)
		if err == sql.ErrNoRows {
			return func() { c.view.status = "Tin nhắn không còn trên máy" }, nil
		}
		if err != nil {
			return nil, err
		}
		return func() { jump(mid) }, nil
	})
}

func (c *chatCalendar) length() int { return c.first.AddDate(0, 1, -1).Day() }

// Zalo PC #calendar-v3 starts each week on Sunday (CN, T2..T7).
func (c *chatCalendar) offset() int { return int(c.first.Weekday()) }

func (c *chatCalendar) month(delta int) {
	first := c.first.AddDate(0, delta, 0)
	if first.Year() < 1970 || first.Year() > 9999 {
		return
	}
	n := min(c.cursor.Day(), first.AddDate(0, 1, -1).Day())
	calendarAtIn(time.Date(first.Year(), first.Month(), n, 0, 0, 0, 0, c.location()), c.location())
}

func (c *chatCalendar) move(delta int) {
	t := c.cursor.AddDate(0, 0, delta)
	if t.Year() < 1970 || t.Year() > 9999 {
		return
	}
	if t.Month() != c.first.Month() || t.Year() != c.first.Year() {
		calendarAtIn(t, c.location())
		return
	}
	c.cursor = t
	c.view.status = ""
}

func (c *chatCalendar) jumpLastActiveDay() {
	for day := c.length(); day >= 1; day-- {
		if c.counts[day] > 0 {
			c.cursor = time.Date(c.first.Year(), c.first.Month(), day, 0, 0, 0, 0, c.location())
			c.view.status = ""
			return
		}
	}
	c.cursor = time.Date(c.first.Year(), c.first.Month(), c.length(), 0, 0, 0, 0, c.location())
	c.view.status = ""
}

const (
	calendarW    = 392
	calendarH    = 458
	calGridLeft  = 28
	calGridTop   = 134
	calCellW     = 48
	calCellH     = 40
	calGridRows  = 6
	calGridCols  = 7
	calFooterTop = 378
)

// Exact Zalo PC #calendar-v3 layout using extracted style_gen.go palette tokens
// (compact-app-pc.*.css & compact-app-pc.pretty.js).
func (c *chatCalendar) draw() {
	x, y := (W-calendarW)/2, (H-calendarH)/2
	p := theme
	tint(0, 0, W, H, p.scrim.rgb, p.scrim.a)
	shadowBox(x, y, calendarW, calendarH, pcModalR, shadowOverlay)
	box(x, y, calendarW, calendarH, pcModalR, p.bg)
	strokeBox(x, y, calendarW, calendarH, pcModalR, p.border)

	// Modal header (.zl-modal__dialog__header, height 48px)
	str(x+18, y+pcModalHdrH/2, 16, "Tìm theo ngày", p.fg, 1)
	ico("Close_24_Line", x+calendarW-24, y+pcModalHdrH/2, 18, p.sub)
	fill(x, y+pcModalHdrH, calendarW, 1, p.line)

	// .cal-title (height 48px): left month/year label + right prev/next buttons
	str(x+18, y+73, 15, fmt.Sprintf("Tháng %d, %d", c.first.Month(), c.first.Year()), p.fg, 1)
	box(x+calendarW-82, y+59, 28, 28, pcModalR, p.hover)
	ico("icon-solid-left", x+calendarW-68, y+73, 15, p.iconPrimary)
	box(x+calendarW-46, y+59, 28, 28, pcModalR, p.hover)
	ico("icon-solid-right", x+calendarW-32, y+73, 15, p.iconPrimary)
	fill(x, y+97, calendarW, 1, p.line)

	// .cal-weekday-v3 (CN T2 T3 T4 T5 T6 T7)
	for col, s := range []string{"CN", "T2", "T3", "T4", "T5", "T6", "T7"} {
		center(x+calGridLeft+col*calCellW+calCellW/2, y+118, 13, s, p.sub, 1)
	}

	// .cal-content: full 6x7 calendar grid including out-month dates
	today := dayStartIn(time.Now(), c.location())
	off := c.offset()
	daysCount := c.length()
	for idx := range calGridRows * calGridCols {
		row, col := idx/calGridCols, idx%calGridCols
		cx := x + calGridLeft + col*calCellW + calCellW/2
		cy := y + calGridTop + row*calCellH + calCellH/2
		dayNum := idx - off + 1
		if dayNum < 1 || dayNum > daysCount {
			other := c.first.AddDate(0, 0, dayNum-1)
			center(cx, cy-1, 13, fmt.Sprint(other.Day()), p.fgDisabled, 0)
			continue
		}
		hasMsgs := c.counts[dayNum] > 0
		isCursor := dayNum == c.cursor.Day()
		isToday := time.Date(c.first.Year(), c.first.Month(), dayNum, 0, 0, 0, 0, c.location()).Equal(today)
		ink := p.soft
		style := 0
		dot := p.activeBg
		if hasMsgs {
			ink, style = p.fg, 1
		}
		switch {
		case isCursor:
			box(cx-18, cy-17, 36, 34, pcModalR, p.activeBg)
			ink, dot, style = p.onColor, p.onColor, 1
		case isToday:
			fillCol := p.bg
			if hasMsgs {
				fillCol = p.btnTonal
			}
			box(cx-18, cy-17, 36, 34, pcModalR, fillCol)
			strokeBox(cx-18, cy-17, 36, 34, pcModalR, p.borderFocus)
			ink, style = p.accent, 1
		case hasMsgs:
			box(cx-18, cy-17, 36, 34, pcModalR, p.btnTonal)
		}
		center(cx, cy-2, 14, fmt.Sprint(dayNum), ink, style)
		if hasMsgs {
			box(cx-2, cy+10, 4, 4, 2, dot)
		}
	}

	// .cal-footer
	fill(x, y+calFooterTop, calendarW, 1, p.line)
	curDay := c.cursor.Day()
	label := fmt.Sprintf("%s · %d tin trên máy", dateLabelIn(c.cursor, time.Now(), c.location()), c.counts[curDay])
	ink := p.sub
	if c.view.pending != nil {
		label = "Đang tải lịch sử…"
	} else if c.view.status != "" {
		label, ink = c.view.status, p.err
	}
	str(x+18, y+398, 13, trim(label, calendarW-36, 13, 0), ink, 0)

	// Action buttons: Hôm nay / Nhập ngày / Đi tới (exact --button-primary-normal / --button-secondary-neutral-normal)
	box(x+16, y+416, 88, 30, pcBtnR, p.tile)
	center(x+60, y+431, 13, "Hôm nay", p.fg, 1)
	box(x+112, y+416, 96, 30, pcBtnR, p.tile)
	center(x+160, y+431, 13, "Nhập ngày", p.fg, 1)
	goBg, goInk := p.tile, p.fgDisabled
	if c.counts[curDay] > 0 && c.view.pending == nil {
		goBg, goInk = p.btnPrimary, p.btnPrimaryFG
	}
	box(x+calendarW-106, y+416, 90, 30, pcBtnR, goBg)
	center(x+calendarW-61, y+431, 13, "Đi tới", goInk, 1)
}

func (c *chatCalendar) click(mx, my int) {
	x, y := mx-(W-calendarW)/2, my-(H-calendarH)/2
	switch {
	case x < 0 || x >= calendarW || y < 0 || y >= calendarH || (y < 48 && x >= calendarW-48):
		c.view.close(false)
	case y >= 48 && y < 97 && x >= calendarW-86 && x < calendarW-50:
		c.month(-1)
	case y >= 48 && y < 97 && x >= calendarW-50 && x < calendarW-14:
		c.month(1)
	case y >= calGridTop && y < calGridTop+calGridRows*calCellH && x >= calGridLeft && x < calGridLeft+calGridCols*calCellW:
		row := (y - calGridTop) / calCellH
		col := (x - calGridLeft) / calCellW
		dayNum := row*calGridCols + col - c.offset() + 1
		if dayNum < 1 || dayNum > c.length() {
			target := c.first.AddDate(0, 0, dayNum-1)
			calendarAtIn(target, c.location())
			return
		}
		c.openDay(dayNum)
	case y >= 412 && y <= 450 && x >= 16 && x <= 104:
		calendarAtIn(time.Now(), c.location())
	case y >= 412 && y <= 450 && x >= 112 && x <= 208:
		loc := c.location()
		form("Nhập ngày", "Ngày/tháng/năm", c.cursor.Format("02/01/2006"), "Tìm", func() { calendarAtIn(c.cursor, loc) }, func(s string) {
			date, e := time.ParseInLocation("2/1/2006", s, loc)
			if e != nil || date.Year() < 1970 || date.Year() > 9999 {
				sheet.status = "Nhập theo mẫu 25/12/2026"
				return
			}
			calendarAtIn(date, loc)
		})
	case y >= 412 && y <= 450 && x >= calendarW-106 && x <= calendarW-16:
		c.openDay(c.cursor.Day())
	}
}

func (c *chatCalendar) key(code int) {
	switch code {
	case 27:
		c.view.close(false)
	case keyRight:
		c.move(1)
	case keyLeft:
		c.move(-1)
	case keyDownArrow:
		c.move(7)
	case keyUpArrow:
		c.move(-7)
	case 1073741899:
		c.month(-1)
	case 1073741902:
		c.month(1)
	case keyHome:
		calendarAtIn(time.Now(), c.location())
	case keyEnd:
		c.jumpLastActiveDay()
	case 13, 32:
		c.openDay(c.cursor.Day())
	}
}
