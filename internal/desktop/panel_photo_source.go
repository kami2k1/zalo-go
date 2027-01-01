package desktop

import (
	"slices"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// A viewer opened from the group panel follows the collection the user
// clicked, even when the visible chat is on another page or changes later.
type panelPhotoSource struct {
	thread   model.ID
	page     []inbox.Message
	entries  []photoEntry
	revision uint64
	expires  int64
}

func openPanelMedia(thread model.ID, page []inbox.Message, m inbox.Message) {
	if thread == "" || (m.ThreadID != "" && !sameViewerThread(m.ThreadID, thread.String())) || !chatAccess(thread) {
		return
	}
	m.ThreadID = thread.String()
	entry, ok := buildPhotoEntry(m, 0)
	if !ok {
		return
	}
	// The PC media-store viewer starts with a small window around the
	// selected message in newest-first order, before expanding albums.
	if len(page) > 50 {
		at := slices.IndexFunc(page, func(item inbox.Message) bool {
			return item.GlobalMsgID() == m.GlobalMsgID() && item.ID == m.ID
		})
		if at < 0 {
			return
		}
		page = slices.Clone(page[max(0, at-20):min(len(page), at+20)])
	}
	src := &panelPhotoSource{thread: thread, page: page}
	entries, i := src.neighbors(entry)
	if i < 0 {
		notice("Tin nhắn không còn khả dụng")
		return
	}
	openPhotoEntryFrom(entries[i], false, 0, true, src)
}

// The page belongs to this viewer. Decode the album structure once per
// revision, reapplying any recalls, deletions and expiry before navigation.
func (s *panelPhotoSource) neighbors(current photoEntry) ([]photoEntry, int) {
	if groups == nil || !chatAccess(s.thread) {
		return nil, -1
	}
	var rev uint64
	if groups.store != nil {
		rev = groups.store.Revision()
	}
	now := viewerNowFn().UnixMilli()
	if s.entries == nil || rev != s.revision || (s.expires != 0 && s.expires <= now) {
		slot := -1
		for i, r := range groups.rows {
			if r.ID == s.thread && !r.Left && !r.Removed {
				slot = i
				break
			}
		}
		if slot < 0 {
			return nil, -1
		}
		if groups.store != nil {
			groups.store.ApplyChanges(slot, s.page)
		}
		s.revision = rev
		s.expires = 0
		page := s.page[:0]
		for _, m := range s.page {
			if (m.ThreadID != "" && !sameViewerThread(m.ThreadID, s.thread.String())) || m.DeletedForMe || m.Recalled || m.Expired || m.Expire(now) {
				continue
			}
			m.ThreadID = s.thread.String()
			page = append(page, m)
		}
		clear(s.page[len(page):])
		s.page = page
		s.entries, _ = collectPhotoEntries(page, photoEntry{})
		s.entries, _, s.expires, _ = checkRailChildren(s.entries, -1, groups.store, slot)
	}
	promoted := -1
	for i, e := range s.entries {
		if current.sameSelection(e) {
			return s.entries, i
		}
		if current.itemIndex == e.itemIndex && (current.itemID == "" || current.itemID == e.itemID) && samePromotedPhoto(current.message, e.message) {
			if promoted != -1 {
				promoted = -2
			} else {
				promoted = i
			}
		}
	}
	if promoted >= 0 {
		return s.entries, promoted
	}
	return nil, -1
}
