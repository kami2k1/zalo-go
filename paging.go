package main

import (
	"slices"
	"zalo-go/internal/inbox"
)

const historyWindow = 4 * inbox.MaxPage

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
