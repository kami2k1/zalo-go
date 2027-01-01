package desktop

import (
	"slices"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// Signed URLs and thumbnails can change while a viewer stays open. Match
// the underlying message and media row, not a URL or the selected chat.
func sameViewerPhotoRecord(old, fresh inbox.Message) bool {
	if old.GlobalMsgID() == "" || old.GlobalMsgID() != fresh.GlobalMsgID() ||
		old.ThreadID == "" || !sameViewerThread(old.ThreadID, fresh.ThreadID) {
		return false
	}
	fresh.ThreadID = old.ThreadID
	x, y := old.Details(), fresh.Details()
	return x.Type == model.MsgTypePhoto && y.Type == model.MsgTypePhoto &&
		(x.MediaStoreID == "" || x.MediaStoreID == y.MediaStoreID) &&
		sameLibraryMedia(old, fresh, x, y, x.Card(old), y.Card(fresh))
}

// A retry or an explicit HD upgrade may reuse metadata already delivered
// for this conversation without changing filters or launching a sync.
func (v *photoViewer) refreshPhotoSources() {
	if v.entry.kind != model.MsgTypePhoto || v.entry.itemIndex >= 0 || v.message.ThreadID == "" ||
		groups == nil || screenLock.open() {
		return
	}
	slot := conversationSlotForMessage(v.message)
	if slot < 0 || groups.rows[slot].Left || groups.rows[slot].Removed || !chatAccess(groups.rows[slot].ID) {
		return
	}
	var pages [][]inbox.Message
	if v.panelSource == nil && v.ownsTimeline() {
		pages = append(pages, groups.page)
	}
	if sameViewerThread(v.message.ThreadID, rightPanel.threadID.String()) {
		if rightPanel.media.loadedThread == rightPanel.threadID {
			pages = append(pages, rightPanel.media.items)
		}
		pages = append(pages, rightPanel.mediaPrev)
	}
	now := viewerNowFn().UnixMilli()
	for _, page := range pages {
		var candidate inbox.Message
		for _, m := range page {
			if m.GlobalMsgID() != v.message.GlobalMsgID() {
				continue
			}
			if m.ThreadID == "" {
				m.ThreadID = v.message.ThreadID
			}
			if !sameViewerPhotoRecord(v.message, m) {
				continue
			}
			if candidate.ID != "" || m.Transient || libraryItemExpired(m, now) {
				return // ambiguous album row or tombstone
			}
			candidate = m
		}
		if candidate.ID == "" {
			continue
		}
		m := refreshLibraryPhoto(v.message, v.message.Details(), v.message.Card(), candidate.Card(), candidate.Details().MediaStoreID)
		entry, ok := buildPhotoEntry(m, -1)
		if !ok || entry.hdURL == v.entry.hdURL && entry.stdURL == v.entry.stdURL &&
			entry.originalURL == v.entry.originalURL && entry.thumb == v.entry.thumb {
			continue
		}
		// A newer thumbnail in the timeline must not stop an HD upgrade
		// from reaching a renewed HD link in the media panel.
		if v.full != nil && v.hdMode && photoCompatibilityURL(entry.hdURL) == photoCompatibilityURL(v.entry.hdURL) {
			continue
		}
		if s := v.panelSource; s != nil {
			// Preserve the side panel's snapshot, sort order, and filters.
			i := slices.IndexFunc(s.page, func(p inbox.Message) bool { return sameViewerPhotoRecord(v.message, p) })
			if i < 0 {
				return
			}
			s.page = slices.Clone(s.page)
			s.page[i], s.entries = m, nil
		}
		// Only default to HD if the previous record did not offer it.
		// Preserve an explicit choice of the standard rendition otherwise.
		if !mediaURL(v.entry.hdURL) && mediaURL(entry.hdURL) {
			v.hdMode = true
		}
		v.message, v.entry, v.link = m, entry, entry.primaryKey()
		v.railEntries = nil
		if viewer == v {
			expandedPhoto = v.link
		}
		return
	}
}
