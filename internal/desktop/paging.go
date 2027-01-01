package desktop

import (
	"slices"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

const historyWindow = 4 * inbox.MaxPage

// Store.Page returns at most 32 rows. Its continuation can still contain
// live messages newer than a delayed archive snapshot. Joining the two
// slices immediately would leave a hole that neither edge can page into.
// Walk only the in-memory journal here. SQLite paging stays on the worker.
func readTimelineWindow(s *inbox.Store, slot int, cursor int64, history []inbox.Message) ([]inbox.Message, int64, bool, error) {
	page, next, evicted, err := s.PageWithRetention(slot, cursor, inbox.MaxPage)
	if !live || cursor >= 0 {
		return page, next, false, err
	}
	return joinTimelineWindow(s, slot, page, next, evicted, err, history)
}

func joinTimelineWindow(s *inbox.Store, slot int, page []inbox.Message, next int64, evicted bool, err error, history []inbox.Message) ([]inbox.Message, int64, bool, error) {
	archived := online != nil && online.archive != nil
	if archived && len(history) > 0 && len(page) > 0 {
		oldest := history[len(history)-1].At
		for i := 1; i < historyWindow/inbox.MaxPage && next >= 0 && err == nil && page[len(page)-1].At >= oldest; i++ {
			var more []inbox.Message
			more, next, evicted, err = s.PageWithRetention(slot, next, inbox.MaxPage)
			page = append(page, more...)
		}
		// The first RAM page may straddle a gap, and a continuation
		// fetched above may introduce it too. Clip only after walking the
		// journal so an old tail cannot leapfrog the next SQL cursor.
		if len(history) >= inbox.MaxPage {
			page = keepArchiveHead(online.archive, history[len(history)-1], page)
		}
		// Never append an older, disconnected slice after a wrapped link
		// or a page with deleted messages at the end of the scan budget.
		if len(page) > 0 && (evicted || next >= 0) && page[len(page)-1].At > oldest {
			tail := page[len(page)-1]
			if !slices.ContainsFunc(history, func(m inbox.Message) bool { return m.ID == tail.ID }) {
				if i := slices.IndexFunc(history, func(m inbox.Message) bool { return m.At <= tail.At }); i >= 0 {
					history = history[:i]
				}
			}
		}
	}
	s.ApplyChanges(slot, history)
	page = mergeHistory(page, history)
	if archived && len(page) > historyWindow {
		// Keep the newest *contiguous* range. The previous snapshot stays
		// available separately and the next edge can resume from SQLite.
		page = slices.Clone(page[:historyWindow])
	}
	return page, next, evicted && archived, err
}

type timelineRepairKey struct {
	thread model.ID
	head   string
}

func (pc *popoutChatWindow) readLatestWindow() {
	var evicted bool
	pc.tl.page, pc.tl.older, evicted, pc.tl.pageError = readTimelineWindow(groups.store, pc.slot, -1, pc.tl.history)
	if evicted {
		pc.tl.noOlder = false
		repairEvictedHead(pc, groups.rows[pc.slot], pc.tl.page)
	}
}

// When even the newest live row was evicted there is no correct edge to
// scroll from. Ask the existing background reader for a fresh head once.
func repairEvictedHead(pc *popoutChatWindow, row inbox.Row, page []inbox.Message) {
	if online == nil || online.archive == nil || online.closed.Load() || row.LastID == "" || row.Removed || row.Left ||
		!chatAccess(row.ID) || len(page) != 0 && (page[0].ID == row.LastID || page[0].At > row.At) {
		return
	}
	key := timelineRepairKey{row.ID, row.LastID}
	if pc != nil {
		if pc.tl.repair != key && pc.requestArchiveWindow(inbox.Message{}, false, false) {
			pc.tl.repair = key
		}
		return
	}
	if groups != nil && !groups.syncing && online.current == row.ID && groups.repair != key && online.ctx != nil && online.wg != nil {
		groups.repair = key
		online.schedule(row.ID)
	}
}

// filterPageMessages deduplicates incoming page items by exact string msgId,
// filters out records on the wrong side of the anchor edge (e.g. live messages
// leaking into an older page or stale older messages leaking into a newer
// page), propagates monotonic recalls onto already-visible messages, and
// preserves tie order for identical timestamps without mutating incoming.
func filterPageMessages(incoming, existing []inbox.Message, edge inbox.Message, newer bool) []inbox.Message {
	if len(incoming) == 0 {
		return nil
	}
	existingIdx := make(map[string]int, len(existing))
	for i, m := range existing {
		if m.ID != "" {
			existingIdx[m.ID] = i
		}
	}
	seen := make(map[string]struct{}, len(incoming))
	out := make([]inbox.Message, 0, len(incoming))
	for _, m := range incoming {
		if m.ID == "" {
			continue
		}
		if idx, ok := existingIdx[m.ID]; ok {
			if m.Recalled && !existing[idx].Recalled {
				existing[idx].Recall()
			}
			continue
		}
		if m.ID == edge.ID {
			continue
		}
		if newer {
			if m.At < edge.At {
				continue
			}
		} else {
			if m.At > edge.At {
				continue
			}
		}
		if _, dup := seen[m.ID]; dup {
			continue
		}
		seen[m.ID] = struct{}{}
		out = append(out, m)
	}
	slices.SortStableFunc(out, func(a, b inbox.Message) int {
		if a.At > b.At {
			return -1
		}
		if a.At < b.At {
			return 1
		}
		return 0
	})
	return out
}

// Older pages can always be read back from the archive, so retain a small
// window around the reader and keep the most recent sync separately.
func (g *groupView) extendPage(r syncResult, edge inbox.Message, archived bool) {
	if len(g.page) == 0 {
		return
	}
	pos := len(g.page) - 1
	if r.newer {
		pos = 0
	}
	keepAnchor := !r.newer && timelineState.view == g && timelineState.threadID == g.activeThreadID() &&
		timelineState.olderEdge != "" && timelineState.olderEdge == edge.ID
	if keepAnchor {
		timelineState.olderEdge = ""
	}
	atEdge := g.pageOffset == pos
	if !atEdge && timelineState.documents.projected(g.page, g.pageOffset) {
		first, after := g.timelineRow(g.pageOffset)
		atEdge = pos >= first && pos < after
	}
	if (!keepAnchor && !atEdge) || g.page[pos].ID != edge.ID {
		return
	}
	if !r.historyOK && len(r.history) == 0 {
		notice("Chưa tải được lịch sử trò chuyện")
		return
	}
	anchor := g.page[pos]
	if r.newer {
		newer := filterPageMessages(r.history, g.page, anchor, true)
		if len(newer) == 0 {
			if !r.historyOK {
				notice("Chưa tải được lịch sử trò chuyện")
				return
			}
			g.latest()
			return
		}
		merged := make([]inbox.Message, 0, len(newer)+len(g.page))
		merged = append(merged, newer...)
		merged = append(merged, g.page...)
		offset := len(newer) - 1
		if len(merged) > historyWindow {
			if offset < historyWindow {
				merged = slices.Clone(merged[:historyWindow])
			} else {
				// Keep the newest-adjacent window closest to anchor so no
				// messages are skipped and pageOffset stays in bounds.
				start := len(newer) - historyWindow
				merged = slices.Clone(merged[start:len(newer)])
				offset = len(merged) - 1
			}
		}
		g.page = merged
		g.pageOffset = offset
		g.noOlder = false
	} else {
		// An overlapping server response may include the cursor itself,
		// messages already on screen, or even a more recent live message.
		older := filterPageMessages(r.history, g.page, anchor, false)
		if len(older) == 0 {
			if r.historyOK {
				g.noOlder = true
			} else {
				notice("Chưa tải được lịch sử trò chuyện")
			}
			return
		}
		g.noOlder = false
		oldLen := len(g.page)
		merged := make([]inbox.Message, 0, oldLen+len(older))
		merged = append(merged, g.page...)
		merged = append(merged, older...)
		offset := oldLen
		if keepAnchor {
			offset = min(max(0, g.pageOffset), oldLen-1)
		}
		if !archived {
			g.history = mergeHistory(g.history, older)
			if len(g.history) > 2*historyWindow {
				g.history = slices.Clone(g.history[:2*historyWindow])
			}
		} else if excess := len(merged) - historyWindow; excess > 0 {
			start := min(excess, offset)
			end := start + historyWindow
			merged = slices.Clone(merged[start:end])
			offset -= start
			g.detached = g.detached || start > 0
		}
		g.page = merged
		g.pageOffset = offset
	}
	// Crossing an edge starts a new card. Preloading while the old page
	// still fills the viewport must instead preserve its exact position.
	if !keepAnchor {
		g.scrollPixels = 0
	}
	g.captureScrollAnchor()
	if g.store != nil && selected >= 0 {
		g.store.ApplyChanges(selected, g.page)
	}
}
