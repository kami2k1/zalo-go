package desktop

import (
	"context"
	"slices"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// The PC getGroupPhoto command looks up the rest of an album in local
// history. Only the explicit whole-album command may add unseen siblings.
// A multi-selection or a hover download must keep exactly its selected IDs.
type albumHistoryTail struct {
	anchor  inbox.Message
	albumID string
	seen    map[string]bool
	missing int
}

func albumTail(items []inbox.Message) *albumHistoryTail {
	if len(items) == 0 {
		return nil
	}
	last := items[len(items)-1]
	card := last.Card()
	tail := &albumHistoryTail{anchor: last, albumID: card.AlbumID, seen: make(map[string]bool)}
	n, total := len(items), card.AlbumTotal
	if card.Type == inbox.MsgTypePhotoGroup {
		n = len(card.Items)
		for _, sub := range card.Items {
			if tail.albumID == "" {
				tail.albumID = sub.AlbumID
			}
			total = max(total, sub.AlbumTotal)
			if sub.AlbumItemID != "" {
				tail.seen[sub.AlbumItemID.String()] = true
			}
		}
	} else {
		for _, m := range items {
			if m.ID != "" {
				tail.seen[m.ID] = true
			}
			total = max(total, m.Card().AlbumTotal)
		}
	}
	if total <= n {
		return nil
	}
	tail.missing = total - n
	if len(tail.seen) != n {
		// With no child IDs there is no reliable way to exclude duplicates.
		tail.albumID = ""
	}
	tail.seen[last.ID] = true
	return tail
}

func (q *albumHistoryTail) read(ctx context.Context, a *archive, thread model.ID) ([]selectedMediaFile, int) {
	missing := q.missing
	if a == nil || q.albumID == "" || q.anchor.ID == "" || q.anchor.At <= 0 || q.anchor.ThreadID != "" && !sameViewerThread(thread.String(), q.anchor.ThreadID) {
		return nil, missing
	}
	var files []selectedMediaFile
	// The archive orders timestamp ties by its own local key. A sibling
	// with the same timestamp may be on the opposite side of the cursor.
	for _, newer := range []bool{true, false} {
		page, err := a.windowLimit(ctx, thread, q.anchor, newer, 128)
		if err != nil {
			break
		}
		if newer {
			slices.Reverse(page)
		}
		for _, m := range page {
			if ctx.Err() != nil {
				return nil, missing
			}
			if !newer && m.At < q.anchor.At {
				break
			}
			if m.ID == "" || q.seen[m.ID] || q.seen[m.GlobalMsgID()] || m.UID != q.anchor.UID || m.Self != q.anchor.Self ||
				!sameViewerThread(thread.String(), m.ThreadID) {
				continue
			}
			c := m.Card()
			if c.AlbumID != q.albumID || (c.Type != model.MsgTypePhoto && c.Type != inbox.MsgTypeDoodle && c.Type != model.MsgTypeVideo) {
				continue
			}
			q.seen[m.ID] = true
			missing--
			files = append(files, messageDownloadFiles(m, false, time.Now().UnixMilli())...)
			if missing == 0 {
				return files, 0
			}
		}
	}
	return files, missing
}
