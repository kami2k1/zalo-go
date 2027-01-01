package desktop

import (
	"slices"

	"zalo-go/internal/inbox"
)

// Inline albums have one timeline message, but a recall can name a child
// directly. Check all concrete child IDs under a single inbox lock. The input
// is a newly decoded list, so it can be compacted without mutating the page.
func checkRailChildren(entries []photoEntry, at int, store *inbox.Store, slot int) ([]photoEntry, int, int64, bool) {
	var checks []inbox.Message
	for _, e := range entries {
		if e.itemID != "" && e.itemID != "0" && e.itemID.String() != e.message.ID {
			checks = append(checks, inbox.Message{ID: e.itemID.String(), ThreadID: e.message.ThreadID, At: e.message.At})
		}
	}
	if len(checks) > 0 && store != nil && slot >= 0 {
		store.ApplyChanges(slot, checks)
	}
	out := entries[:0]
	nextExpiry := int64(0)
	selected, child := -1, 0
	for i, e := range entries {
		if e.itemID != "" && e.itemID != "0" && e.itemID.String() != e.message.ID {
			m := checks[child]
			child++
			if m.Recalled || m.DeletedForMe || m.Expired {
				if i == at {
					return nil, -1, 0, true
				}
				continue
			}
		}
		if i == at {
			selected = len(out)
		}
		nextExpiry = albumItemExpiry(nextExpiry, e.message.Expires)
		out = append(out, e)
	}
	clear(entries[len(out):])
	return out, selected, nextExpiry, len(checks) > 0
}

// Keep a visible slide at its previous pixel offset when history arrives.
// Counting rows isn't enough: dates and album boundaries have different gaps.
// Only search the old viewport, so a whole-page replacement stays bounded.
func (v *photoViewer) preserveRailPosition(previous, next []photoEntry) {
	if v.railAutoFollow || v.sample >= 0 || len(previous) == 0 || len(next) == 0 {
		return
	}
	if slices.Equal(previous, next) {
		return
	}
	if v.hoverKind == "rail" {
		v.hoverKind, v.hoverRailIdx = "", -1
	}
	oldItems, _ := v.layoutRail(previous, len(previous))
	newItems, contentHeight := v.layoutRail(next, len(next))
	bodyHeight := max(1, H-viewerHeaderH-viewerFooterH)
	v.railMaxScroll = max(0, contentHeight-bodyHeight)
	for _, anchor := range oldItems {
		if anchor.y >= v.railScroll+bodyHeight {
			break
		}
		if anchor.isHeader || anchor.y+anchor.h <= v.railScroll {
			continue
		}
		for _, it := range newItems {
			if !it.isHeader && it.entry.sameSelection(anchor.entry) {
				v.railScroll = min(v.railMaxScroll, max(0, v.railScroll+it.y-anchor.y))
				return
			}
		}
	}
	v.railScroll = min(v.railMaxScroll, max(0, v.railScroll))
}
