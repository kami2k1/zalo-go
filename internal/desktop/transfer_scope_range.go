package desktop

import (
	"cmp"
	"slices"

	"github.com/kami2k1/zalo-api/event"

	"zalo-go/internal/syncwire"
)

// One entry per advertised range, never a second copy of the messages.
// Keep the original query because the timeout cursor advances in arrival
// order, while the phone can deliver multiple verified pages out of order.
type syncV2Window struct {
	upper int64
	// Retries consume committed files in arrival order. A scope's lower
	// edge can predate its oldest actual row, so keep separate cursors.
	retryRowEnd int64
	limit       int
	pages       []syncV2RangePage
}

type syncV2RangePage struct {
	from, to int64
	index    int
	first    bool
	rows     *syncV2PageRows
}

// A file may contain several protobuf fragments for the same conversation.
// Retain timestamps only for finite queries. Never retain a Sync2Message,
// the protobuf backing buffer, or the body of a previously imported row.
type syncV2PageRows struct {
	count int
	times []int64
}

type syncV2BatchRows map[string]*syncV2PageRows

// Use the original query here. Files can arrive before a newer page and
// must be checked again in coverage order after the last file is committed.
func (c *syncV2Coverage) rowsInQuery(rows syncV2BatchRows, partition string, messages []syncwire.Sync2Message) {
	if c == nil {
		return
	}
	r := rows[partition]
	if r == nil {
		r = &syncV2PageRows{}
		rows[partition] = r // an explicitly empty partition is still an answer
	}
	if _, limited := c.remaining[partition]; !limited {
		r.count += len(messages)
		return
	}
	upper := c.cursor[partition]
	if w := c.windows[partition]; w != nil {
		upper = w.upper
	}
	for i := range messages {
		ts := int64(messages[i].Timestamp)
		if ts >= c.from && ts <= upper {
			if r.times == nil {
				r.times = make([]int64, 0, len(messages)-i)
			}
			r.times = append(r.times, ts)
		}
	}
	r.count = len(r.times)
}

// PC filterData and executeGetAllQuery read rows in descending time order.
// The next file can count rows only through the oldest accepted timestamp
// minus one. Peers at the same timestamp inside a single file all count.
func (r *syncV2PageRows) through(upper int64) (count int, next int64) {
	if r == nil {
		return 0, upper
	}
	if len(r.times) == 0 {
		return r.count, upper
	}
	next = upper
	for _, ts := range r.times {
		if ts <= upper {
			count++
			next = min(next, ts-1)
		}
	}
	return count, next
}

func (c *syncV2Coverage) rangeWindow(partition string) *syncV2Window {
	if c.windows == nil {
		c.windows = make(map[string]*syncV2Window)
	}
	w := c.windows[partition]
	if w == nil {
		upper := c.cursor[partition]
		w = &syncV2Window{upper: upper, retryRowEnd: upper, limit: c.remaining[partition]}
		c.windows[partition] = w
	}
	return w
}

func (c *syncV2Coverage) recordRange(s event.SyncV2Scope, index int, first bool, rows *syncV2PageRows) {
	w := c.rangeWindow(s.Partition)
	to := s.To
	if to == 0 {
		to = syncV2MaxSafeTS
	}
	w.pages = append(w.pages, syncV2RangePage{from: s.From, to: to, index: index, first: first, rows: rows})
}

// PC shared-worker findEncryptInfo / executeGetAllQuery. Count only scopes
// covering the current upper edge. An explicit full range can be empty and
// a configured limit can stop a partial range without reaching time zero.
// A response which never advertised a scope has no window at all.
func (w *syncV2Window) hasMore(from int64) bool {
	if w.upper < from {
		return false
	}
	if len(w.pages) == 0 {
		return true
	}
	pages := slices.Clone(w.pages)
	// expanseScopeIfNeeded bridges adjacent files for the same partition.
	// An intervening file for another conversation does not close a gap.
	slices.SortStableFunc(pages, func(a, b syncV2RangePage) int { return cmp.Compare(a.index, b.index) })
	for i := 1; i < len(pages); i++ {
		prev, next := pages[i-1], &pages[i]
		if next.first && next.index == prev.index+1 && prev.from > next.from {
			next.to = prev.from - 1
		}
	}
	slices.SortFunc(pages, func(a, b syncV2RangePage) int {
		if v := cmp.Compare(b.to, a.to); v != 0 {
			return v
		}
		return cmp.Compare(a.from, b.from)
	})
	end, left, rowEnd := w.upper, w.limit, w.upper
	// Some older phones send the newest real timestamp instead of the
	// open-ended MAX_SAFE_INTEGER. Only normalize the initial head. A
	// finite retry cursor must actually connect to its previous page.
	if end == syncV2MaxSafeTS {
		end = min(end, pages[0].to)
	}
	var counted map[int]bool
	if left > 0 && len(pages) > 1 {
		counted = make(map[int]bool)
	}
	for _, page := range pages {
		if page.to < end || page.from > end {
			continue
		}
		if page.from <= from {
			return false
		}
		// Rows are counted per file and partition, not per scope. The
		// same file can advertise more than one range for the same chat.
		if left > 0 && !counted[page.index] {
			n, next := page.rows.through(rowEnd)
			left -= n
			rowEnd = next
			if left <= 0 {
				return false
			}
			if counted != nil && page.index >= 0 {
				counted[page.index] = true
			}
		}
		// The complete file covers this entire interval, including any
		// empty time below its last row. The next millisecond is inclusive.
		end = page.from - 1
	}
	return true
}

func (c *syncV2Coverage) openRanges() int {
	if c == nil {
		return 0
	}
	pending := 0
	for _, w := range c.windows {
		if w.hasMore(c.from) {
			pending++
		}
	}
	return pending
}
