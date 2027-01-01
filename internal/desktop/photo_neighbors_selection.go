package desktop

import (
	"cmp"
	"slices"
	"strings"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// The message source pages by time and message ID. The media repository
// pages by time and client ID. The final message key resolves any remaining
// tie without depending on an account's randomly keyed SQLite sort tags.
func compareViewerTime(a, b inbox.Message, media bool) int {
	if c := cmp.Compare(a.At, b.At); c != 0 {
		return c
	}
	if media {
		if c := strings.Compare(a.ClientID, b.ClientID); c != 0 {
			return c
		}
	}
	if c := compareMID(a.GlobalMsgID(), b.GlobalMsgID()); c != 0 {
		return c
	}
	return compareMID(a.ID, b.ID)
}

// ChatList's photo neighbors are photos, videos and doodles. An explicitly
// opened sticker or GIF can still be displayed by itself. Keep thumbnail-only
// rows from archives which predate typed message payloads.
func viewerRailMedia(m inbox.Message, kind model.MsgType) bool {
	return isViewerMediaType(kind) || (kind == model.MsgTypeText || kind == "") && !m.Plain && m.Extra == "" && mediaURL(m.Thumb)
}

type photoRailSourceKey struct {
	sender, client string
	at             int64
}

// The worker can give a phone copy an indexed ID before its real global ID
// arrives. Use a unique match to a real row only. Two server messages never
// collapse on a repeated client key, and another thread cannot supply a slide.
func photoRailKey(m inbox.Message) (photoRailSourceKey, bool) {
	if !isDecimalMID(m.ClientID) || trimZeroMID(m.ClientID) == "0" || m.UID == "" || m.UID == "-1" || m.UID == "0" && !m.Self || m.At <= 0 {
		return photoRailSourceKey{}, false
	}
	uid := m.UID
	if m.Self {
		uid = "self"
	}
	return photoRailSourceKey{uid, m.ClientID, m.At}, true
}

func samePromotedPhoto(a, b inbox.Message) bool {
	if !a.HasProvisionalID() || b.HasProvisionalID() || !isDecimalMID(b.GlobalMsgID()) || trimZeroMID(b.GlobalMsgID()) == "0" ||
		a.Recalled || a.DeletedForMe || a.Expired || b.Recalled || b.DeletedForMe || b.Expired ||
		a.ThreadID == "" || b.ThreadID == "" || !sameViewerThread(a.ThreadID, b.ThreadID) || a.Self != b.Self {
		return false
	}
	x, ok := photoRailKey(a)
	y, ok2 := photoRailKey(b)
	if !ok || !ok2 || x != y || a.UID != b.UID && (!a.Self || a.UID != "0" && b.UID != "0") {
		return false
	}
	ac, bc := a.Card(), b.Card()
	if ac.Type != bc.Type || !viewerRailMedia(a, ac.Type) || ac.AlbumID != bc.AlbumID || ac.AlbumIndex != bc.AlbumIndex || ac.AlbumTotal != bc.AlbumTotal || a.Text != b.Text {
		return false
	}
	if ac.Checksum != "" && bc.Checksum != "" {
		return strings.EqualFold(ac.Checksum, bc.Checksum)
	}
	return a.Extra == b.Extra && a.Thumb == b.Thumb ||
		ac.Type != inbox.MsgTypePhotoGroup && (ac.URL != "" && ac.URL == bc.URL || ac.OriginalURL != "" && ac.OriginalURL == bc.OriginalURL || ac.HDURL != "" && ac.HDURL == bc.HDURL)
}

// Never sort the timeline in place. A tie can cross the encrypted archive
// cursor, and the visible page can contain a different copy of the anchor.
func preparePhotoRail(page []inbox.Message, current photoEntry, media bool) ([]inbox.Message, photoEntry) {
	order := func(a, b inbox.Message) int { return compareViewerTime(b, a, media) }
	var copied, provisional bool
	for i, m := range page {
		if m.HasProvisionalID() {
			provisional = true
		}
		if i > 0 && m.At > 0 && m.At == page[i-1].At && order(page[i-1], m) > 0 {
			if !copied {
				page = slices.Clone(page)
				copied = true
			}
			start := i - 1
			for start > 0 && page[start-1].At == m.At {
				start--
			}
			end := i + 1
			for end < len(page) && page[end].At == m.At {
				end++
			}
			slices.SortStableFunc(page[start:end], order)
		}
	}
	if !provisional && !current.message.HasProvisionalID() {
		return page, current
	}
	type match struct {
		at       int
		conflict bool
	}
	canonical := make(map[photoRailSourceKey]match)
	for i, m := range page {
		if m.HasProvisionalID() || m.ID == "" || m.ID == "0" || m.Expired || m.Recalled || m.DeletedForMe {
			continue
		}
		if k, ok := photoRailKey(m); ok {
			prev, found := canonical[k]
			canonical[k] = match{i, found && (prev.conflict || page[prev.at].GlobalMsgID() != m.GlobalMsgID())}
		}
	}
	lookup := func(m inbox.Message) (inbox.Message, bool) {
		k, ok := photoRailKey(m)
		if !ok {
			return inbox.Message{}, false
		}
		ref, found := canonical[k]
		if !found || ref.conflict {
			return inbox.Message{}, false
		}
		next := page[ref.at]
		return next, samePromotedPhoto(m, next)
	}
	if current.message.HasProvisionalID() {
		if next, ok := lookup(current.message); ok {
			if promoted, valid := buildPhotoEntry(next, current.itemIndex); valid && (current.itemID == "" || current.itemID == promoted.itemID) {
				current = promoted
			}
		}
	}
	var out []inbox.Message
	for i, m := range page {
		if m.HasProvisionalID() && !m.Recalled && !m.DeletedForMe && !m.Expired {
			if _, ok := lookup(m); ok {
				if out == nil {
					out = make([]inbox.Message, i, len(page))
					copy(out, page[:i])
				}
				continue
			}
		}
		if out != nil {
			out = append(out, m)
		}
	}
	if out != nil {
		page = out
	}
	return page, current
}

// Only the originating conversation may add photos to a detached viewer.
// Do not load a disjoint newest page just because the user switched chats.
func (n *photoNeighbors) liveArrivals(slot int) {
	page, _, err := n.store.Page(slot, -1, inbox.MaxPage)
	if err != nil || len(page) == 0 {
		return
	}
	var fresh []inbox.Message
	for _, m := range page {
		if m.At <= 0 || m.ID == "" || !sameViewerThread(m.ThreadID, n.thread.String()) || m.At < n.latest.At || m.Transient || !messageSearchable(m, viewerNowFn().UnixMilli()) || !viewerRailMedia(m, m.Kind()) {
			continue
		}
		fresh = append(fresh, m)
	}
	if compareViewerTime(page[0], n.latest, false) > 0 {
		n.latest = inbox.Message{At: page[0].At, ID: page[0].ID, GlobalID: page[0].GlobalID}
	}
	if len(fresh) > 0 {
		n.arrivals = mergeHistory(fresh, n.arrivals)
		if len(n.arrivals) > photoNeighborsPerSide {
			clear(n.arrivals[photoNeighborsPerSide:])
			n.arrivals = n.arrivals[:photoNeighborsPerSide]
		}
	}
}

// Delete-only-me keeps the slider open on the next valid row, falling back
// to the preceding row at the end. The inbox also marks a private deletion
// as recalled. Only its explicit DeletedForMe bit permits this transition.
// A server recall, expiry or loss of access still closes the viewer.
func (v *photoViewer) showAfterRemoval(slot int, removed inbox.Message) bool {
	if v == nil || viewer != v || v.sample >= 0 || v.entry.itemIndex >= 0 || !removed.DeletedForMe || screenLock.open() || groups == nil || slot < 0 || slot >= len(groups.rows) {
		return false
	}
	row := groups.rows[slot]
	if row.ID == "" || row.Left || row.Removed || !chatAccess(row.ID) || v.nearby != nil && !v.nearby.active(slot) || !sameViewerThread(v.message.ThreadID, row.ID.String()) {
		return false
	}
	if online != nil {
		if a := online.currentArchive(); a != nil {
			if cut, ok := a.deletion(row.ID); ok && cut.Covers(v.message.At, v.message.ID) {
				return false
			}
		}
	}
	entries := v.railEntries
	if len(entries) == 0 {
		var page []inbox.Message
		switch {
		case v.panelSource != nil:
			page = v.panelSource.page
		case v.nearby != nil:
			page = v.nearby.merged
		case v.ownsTimeline():
			page = groups.page
		}
		entries, _ = collectPhotoEntries(page, photoEntry{})
	}
	if len(entries) == 0 {
		return false
	}
	// A deleted child adjacent to the removed photo is skipped as well.
	entries, _, _, _ = checkRailChildren(slices.Clone(entries), -1, groups.store, slot)
	now := viewerNowFn().UnixMilli()
	check := make([]inbox.Message, len(entries))
	for i, e := range entries {
		check[i] = e.message
	}
	if groups.store != nil {
		groups.store.ApplyChanges(slot, check)
	}
	valid := make([]photoEntry, 0, len(entries))
	next := -1
	for i, e := range entries {
		m := check[i]
		if e.message.ID == removed.ID || e.sameSelection(v.entry) {
			if next < 0 {
				next = len(valid)
			}
			continue
		}
		if m.ID == "" || m.ThreadID != "" && !sameViewerThread(m.ThreadID, row.ID.String()) || m.Transient || !messageSearchable(m, now) {
			continue
		}
		if next < 0 && compareViewerTime(m, v.message, v.panelSource != nil) > 0 {
			next = len(valid)
		}
		valid = append(valid, e)
	}
	if len(valid) == 0 {
		return false
	}
	if next < 0 || next >= len(valid) {
		next = len(valid) - 1
	}
	v.selectEntryWithFollow(valid[next], true)
	return viewer != nil && viewer != v
}
