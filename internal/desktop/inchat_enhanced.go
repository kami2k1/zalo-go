package desktop

import (
	"github.com/kami2k1/zalo-api/model"
	"time"
)

const (
	inChatLongRowH   = 88
	inChatWideMoreH  = 56
	inChatModernBarH = 164
)

// The compact backdrop preserves the same conversation's criteria. The
// next visit re-runs the query, so no result rows survive dismissal.
type inChatSavedQuery struct {
	owner      *network
	view       *groupView
	id         model.ID
	membership uint64
	filter     inChatFilter
	senderName string
}

func (q *inChatSavedQuery) available() bool {
	return q != nil && q.owner == online && q.view == groups && groups != nil &&
		selected >= 0 && selected < len(groups.rows) && groups.rows[selected].ID == q.id &&
		!screenLock.open() && chatAccess(q.id) &&
		(online == nil || !online.closed.Load() && q.membership == online.membership.generation(q.id))
}

func (p *inChatPanelState) dismiss() {
	q := &inChatSavedQuery{owner: p.owner, view: p.view, id: p.id, membership: p.membership, filter: p.filter, senderName: p.filters.senderName}
	q.filter.Query = findText
	closeChatSearch()
	if q.available() {
		p.saved = q
	}
}

func (p *inChatPanelState) restoreQuery(q *inChatSavedQuery) {
	if !q.available() || p.ui.LegacyUX {
		return
	}
	findText = q.filter.Query
	p.filter, p.filters.senderName = q.filter, q.senderName
	p.changed(time.Now())
}

func (p *inChatPanelState) debounce() time.Duration {
	if p.ui.LegacyUX {
		return inChatDelay
	}
	return inChatEnhancedDelay
}

func (p *inChatPanelState) filterChanged() {
	p.changed(time.Now())
	if !p.ui.LegacyUX && p.hasFilter() {
		p.start()
	}
}

func (p *inChatPanelState) initialLimits() (int, int) {
	if p.ui.LegacyUX {
		return inChatInitialCount, inChatInitialCount
	}
	h := p.sidebar.body.H - inChatTitleH
	if h <= 0 {
		n := p.ui.MaxInitial
		if n < 1 {
			n = inChatInitialCount
		}
		return n, n
	}
	return (2*h + 3*inChatLongRowH - 1) / (3 * inChatLongRowH), (h + 3*inChatRowH - 1) / (3 * inChatRowH)
}

func (p *inChatPanelState) moreLimit(file bool) int {
	if p.ui.LegacyUX {
		return inChatPageCount
	}
	h := p.sidebar.body.H
	if h <= 0 {
		if p.ui.MaxMore < 1 {
			return inChatPageCount
		}
		return p.ui.MaxMore
	}
	row := inChatLongRowH
	if file {
		row = inChatRowH
	}
	return (h+row-1)/row + p.ui.BonusMore
}

// Use the info column on wide main windows. A narrower window keeps
// the full chat width and paints a dismissible panel over its right edge.
func inChatDocked() bool {
	return searchInChat && !inChatPanel.ui.LegacyUX && inChatPanel.id != "" && W >= 1190 && !inChatIsChild()
}

func (p *inChatPanelState) modernLayout() inChatGeometry {
	y, left := mainContentTopY(), navW
	if inChatIsChild() {
		y, left = titleH, 0
	}
	x := max(min(left, W), W-rightW)
	w := max(0, W-x)
	g := inChatGeometry{modern: true, mini: inChatIsChild() || W < 1190}
	g.bar = shellRect{x, y, w, min(max(0, H-y), inChatModernBarH)}
	g.close = shellRect{max(x, W-50), y + 17, min(w, 34), 34}
	g.input = shellRect{x + 16, y + 84, max(0, w-32), 32}
	from, to := x+16, W-16
	if w >= 300 {
		from += 62
	}
	if !p.filters.hideSender {
		chip := max(0, (to-from-4)/2)
		g.sender = shellRect{from, y + 126, chip, 28}
		from += chip + 4
	}
	g.date = shellRect{from, y + 126, max(0, to-from), 28}
	if p.filters.hideSender {
		g.date.W = min(158, g.date.W)
	}
	return g
}

func (p *inChatPanelState) backdrop(x, y int) bool {
	g := p.controls
	left := navW
	if inChatIsChild() {
		left = 0
	}
	return g.modern && g.mini && x >= left && x < g.bar.X && y >= g.bar.Y && y < H
}
