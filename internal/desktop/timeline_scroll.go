package desktop

import (
	"slices"

	"zalo-go/internal/inbox"
)

// Use the previous viewport, as PC does. A jump, an older page or a
// measurement from a different layout cannot establish the distance to
// the newest message.
func (g *groupView) nearIncomingHead(row inbox.Row) bool {
	if online == nil || !live || g.detached || len(g.cursors) > 0 || g.pageOffset < 0 || g.pageOffset >= len(g.page) ||
		g.scrollPixels < 0 || row.ID == "" || row.ID != g.activeThreadID() ||
		row.Incoming <= g.incomingAtBottom || row.LastID == "" || row.LastID == g.page[0].ID || g.page[0].ID == "" ||
		row.LastSelf || row.LastSkipUnread || row.LastRecalled || row.Left || row.Removed ||
		timelineState.view != g || timelineState.threadID != row.ID || timelineState.measuredThread != row.ID ||
		timelineState.viewportHeight <= 0 || timelineState.measuredWidth != split()-chatPaneLeftEdge() || len(timelineState.measured) == 0 {
		return false
	}
	if g.highlightID != "" || timelineState.jumpTile != "" || g.picking() || searchInChat ||
		sheet != nil && sheet.jumpRead || screenLock.open() || !chatAccess(row.ID) {
		return false
	}
	if pc := childChatContext; pc != nil {
		if pc.search.jump != nil {
			return false
		}
	} else if online.search != nil || globalSearch.active {
		return false
	}
	threshold := online.c.ChatDisplayConfig().AutoScrollThreshold()
	distance := g.scrollPixels
	anchor, _ := g.timelineRow(g.pageOffset)
	if distance >= threshold || timelineState.measured[timelineState.documents.message(g.page, anchor).ID] <= 0 {
		return false
	}
	// Count each album or projected My Documents pair only once.
	for i := 0; i < anchor; {
		first, after := g.timelineRow(i)
		m := timelineState.documents.message(g.page, first)
		h, ok := timelineState.measured[m.ID]
		if !ok || h <= 0 || after <= i {
			return false
		}
		distance += h
		if distance >= threshold {
			return false
		}
		i = after
	}
	return true
}

// This changes the viewport only. The read path still needs a matching hit
// in a focused, presented window before acknowledging the new message.
func (g *groupView) refreshScrolledWindow(row inbox.Row, received, decorate bool) {
	if received && g.nearIncomingHead(row) {
		g.pageOffset, g.scrollPixels = 0, 0
		g.captureScrollAnchor()
		return
	}
	if !decorate || g.store == nil {
		return
	}
	g.captureScrollAnchor()
	anchor := timelineState.anchorID
	g.store.ApplyChanges(selected, g.page)
	g.store.ApplyChanges(selected, g.history)
	deleted := func(m inbox.Message) bool { return m.DeletedForMe }
	g.page = slices.DeleteFunc(g.page, deleted)
	g.history = slices.DeleteFunc(g.history, deleted)
	g.reconcileScrollAnchor()
	if timelineState.anchorID != anchor {
		// A replacement row cannot inherit a partial offset from a deleted
		// image. Realign it before the next wheel event, not only at paint time.
		g.scrollPixels = 0
		g.captureScrollAnchor()
	}
}
