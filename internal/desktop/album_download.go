package desktop

import (
	"slices"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func albumItemExpiry(parent, child int64) int64 {
	if parent > 0 && (child <= 0 || parent < child) {
		return parent
	}
	return child
}

func albumMenuFiles(m inbox.Message, c inbox.Card, x, y int) []inbox.Message {
	if c.Type == inbox.MsgTypePhotoGroup {
		return []inbox.Message{m}
	}
	if c.AlbumID == "" {
		return nil
	}
	h, ok := cardHitAt(x, y)
	if !ok || h.action != "album_photo" || len(h.album) < 2 || h.parentMsg.ID != "" {
		// The row overflow button is beside the tiles, outside their hit
		// rectangles. Resolve its same-sender run using the timeline rules.
		if groups != nil && m.ID != "" && conversationSlotForMessage(m) == selected {
			for _, run := range inbox.GroupAlbums(groups.page) {
				if run.AlbumID != c.AlbumID {
					continue
				}
				for _, idx := range run.Indices {
					row := groups.page[idx]
					if row.ID == m.ID && row.ClientID == m.ClientID && row.UID == m.UID && row.Self == m.Self && sameViewerThread(row.ThreadID, m.ThreadID) {
						members := make([]inbox.Message, len(run.Indices))
						for i, j := range run.Indices {
							members[i] = groups.page[j]
						}
						return members
					}
				}
			}
		}
		if c.AlbumTotal > 1 {
			return []inbox.Message{m}
		}
		return nil
	}
	found := false
	for _, s := range h.album {
		if s.UID != m.UID || s.Self != m.Self || !sameViewerThread(s.ThreadID, m.ThreadID) || s.Card().AlbumID != c.AlbumID {
			return nil
		}
		if s.ID == m.ID && s.ClientID == m.ClientID {
			found = true
		}
	}
	if !found {
		return nil
	}
	return slices.Clone(h.album)
}

func albumItemAvailable(c inbox.Card, now int64) bool {
	return !c.Recalled && !c.Expired && !c.DeletedForEveryone && !c.CloudExpired && c.Type != model.MsgTypeUndo &&
		c.Type != model.MsgTypeDelete && c.Type != inbox.MsgTypeDeleteAll && (c.AlbumItemExpires == 0 || c.AlbumItemExpires > now)
}

type selectedMediaFile struct {
	source         inbox.Message
	itemID         model.ID
	itemIndex      int
	kind           model.MsgType
	name, checksum string
	links          []string
	expires        int64
}

func sourceChoices(kind model.MsgType, candidates ...string) []string {
	var links []string
	for _, s := range candidates {
		if !mediaURL(s) {
			continue
		}
		if kind == model.MsgTypePhoto || kind == inbox.MsgTypeDoodle {
			s = photoCompatibilityURL(s)
		}
		if !slices.Contains(links, s) {
			links = append(links, s)
		}
	}
	return links
}

func selectedFileForCard(m inbox.Message, c inbox.Card, index int, block bool, now int64) (selectedMediaFile, bool) {
	f := selectedMediaFile{source: m, itemID: c.AlbumItemID, itemIndex: index, kind: c.Type, name: c.FileName, checksum: c.Checksum, expires: albumItemExpiry(m.Expires, c.AlbumItemExpires)}
	if !albumItemAvailable(c, now) || (block && c.Type != model.MsgTypeFile) {
		return f, false
	}
	switch c.Type {
	case model.MsgTypePhoto, inbox.MsgTypeDoodle:
		f.links = sourceChoices(c.Type, c.HDURL, c.OriginalURL, c.URL)
		if f.name == "" {
			f.name = "image.jpg"
		}
	case model.MsgTypeVideo:
		f.links = sourceChoices(c.Type, c.URL, c.HDURL)
		if f.name == "" {
			f.name = "video.mp4"
		}
	case model.MsgTypeGIF:
		f.links = sourceChoices(c.Type, c.AnimURL, c.URL)
		f.name = "animation.gif"
	case model.MsgTypeFile:
		f.links = sourceChoices(c.Type, c.URL)
		if f.name == "" {
			f.name = c.Title
		}
		if f.name == "" {
			f.name = "attachment.bin"
		}
	}
	return f, len(f.links) > 0
}

func messageDownloadFiles(m inbox.Message, block bool, now int64) []selectedMediaFile {
	if m.DeletedForMe || m.Recalled || m.Expired || m.Transient || isMessageExpired(m, now) {
		return nil
	}
	x := m.Details()
	if libraryMediaMarkedExpired(x.Payload, now) {
		return nil
	}
	c := x.Card(m)
	if c.Type != inbox.MsgTypePhotoGroup {
		if f, ok := selectedFileForCard(m, c, -1, block, now); ok {
			return []selectedMediaFile{f}
		}
		return nil
	}
	var result []selectedMediaFile
	if !block && albumItemAvailable(c, now) {
		for i, sub := range c.Items {
			if f, ok := selectedFileForCard(m, sub, i, false, now); ok {
				result = append(result, f)
			}
		}
	}
	return result
}

func selectedDownloadFiles(items []inbox.Message, thread model.ID, block bool) []selectedMediaFile {
	now := time.Now().UnixMilli()
	var files []selectedMediaFile
	for _, m := range items {
		if m.ThreadID != "" && !sameViewerThread(m.ThreadID, thread.String()) {
			continue
		}
		if m.ThreadID == "" {
			m.ThreadID = thread.String()
		}
		files = append(files, messageDownloadFiles(m, block, now)...)
	}
	return files
}

// Unlike the group command, the hover action belongs to a single tile.
// Resolve synthetic UI identities back to the parent and original wire slot.
func downloadAlbumTile(h cardSubHit) {
	m, index := h.msg, -1
	if h.parentMsg.ID != "" {
		m, index = h.parentMsg, h.index
		parent := m.Card()
		if parent.Type != inbox.MsgTypePhotoGroup || index < 0 || index >= len(parent.Items) {
			return
		}
		if expected := syntheticItemMessage(m, parent.Items[index], index); expected.ID != h.msg.ID ||
			expected.UID != h.msg.UID || expected.ThreadID != h.msg.ThreadID || expected.Extra != h.msg.Extra {
			return
		}
	} else if h.index < 0 || h.index >= len(h.album) || h.album[h.index] != m {
		return
	}
	slot := conversationSlotForMessage(m)
	if slot < 0 || m.ID == "" {
		return
	}
	thread := groups.rows[slot].ID
	for _, f := range selectedDownloadFiles([]inbox.Message{m}, thread, blockSharingActive(thread)) {
		if f.itemIndex == index {
			saveMediaAs(f, thread, nil, "")
			return
		}
	}
}
