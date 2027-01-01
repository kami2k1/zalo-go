package desktop

import (
	"context"
	"slices"
	"strings"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// The archive is paged by its physical (timestamp, message tag) order. The
// remote store returns an opaque continuation. A displayed row after sorting,
// deduplication or filtering cannot act as a cursor for either source.
type libraryCursor struct {
	local                 inbox.Message
	server                model.ID
	localDone, serverDone bool
	recent                [8]model.ID
}

func (p libraryCursor) more() bool { return !p.localDone || !p.serverDone }

func (p *libraryCursor) advanceServer(next model.ID, more bool) {
	p.serverDone = !more || next.IsEmpty() || next == p.server || slices.Contains(p.recent[:], next)
	if !p.serverDone {
		copy(p.recent[1:], p.recent[:len(p.recent)-1])
		p.recent[0] = p.server
	}
	if !next.IsEmpty() {
		p.server = next
	}
}

type libraryPage struct {
	items []inbox.Message
	next  libraryCursor
	note  string
}

// Capture filter inputs on the UI thread. A worker only reads these values,
// even when the user switches chats, changes accounts or opens another tab.
type libraryQuery struct {
	tab, dateFilter, typeFilter int
	senderUID, self             model.ID
	senderFilter, needle        string
}

func (l *chatLibrary) mediaQuery() libraryQuery {
	q := libraryQuery{tab: l.tab, dateFilter: l.dateFilter, typeFilter: l.typeFilter, senderUID: l.senderUID, senderFilter: l.senderFilter}
	if online != nil && online.c != nil {
		q.self = online.c.SelfID()
	}
	return q
}

func (rp *rightPanelState) mediaQuery() libraryQuery {
	l := chatLibrary{tab: rp.media.tab, dateFilter: rp.media.dateFilter, typeFilter: rp.media.typeFilter, senderUID: rp.media.senderUID, senderFilter: rp.media.senderFilter}
	q := l.mediaQuery()
	if q.tab != libraryTabMedia {
		q.needle = searchFold(strings.TrimSpace(rp.search.query))
	}
	return q
}

func (q libraryQuery) matches(m inbox.Message, now time.Time) bool {
	l := chatLibrary{tab: q.tab, dateFilter: q.dateFilter, typeFilter: q.typeFilter, senderUID: q.senderUID, senderFilter: q.senderFilter}
	if !l.matchesFiltersFor(m, now, q.self) {
		return false
	}
	if q.needle == "" {
		return true
	}
	c := m.Card()
	return strings.Contains(searchFold(m.Text+" "+m.Sender+" "+c.FileName+" "+c.Title+" "+c.URL+" "+c.Domain), q.needle)
}

// Keep one pass bounded in very sparse chats. An explicit continuation
// remains available even if every inspected row was excluded.
const libraryScanRows = 16 * 1024

func readLocalLibrary(ctx context.Context, a *archive, id model.ID, q libraryQuery, p *libraryCursor, visible []inbox.Message, limit int, removed map[string]bool) ([]inbox.Message, error) {
	if p.localDone {
		return nil, nil
	}
	if limit <= 0 {
		limit = 100
	}
	now := time.Now()
	start := p.local
	accepted := func(m inbox.Message) bool {
		return !m.DeletedForMe && !m.Recalled && !m.Expired && !m.Transient && !removed[m.GlobalMsgID()] && q.matches(m, now)
	}
	seen := make(map[string]int)
	var items []inbox.Message
	p.localDone = true
	if a != nil {
		const chunk = 4 * inbox.MaxPage
		oldest, _ := (&chatLibrary{dateFilter: q.dateFilter}).dateRangeMS(now)
	scan:
		for scanned := 0; ; {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			page, err := a.windowLimit(ctx, id, p.local, false, chunk)
			if err != nil {
				return nil, err
			}
			for _, m := range page {
				// Indexed history is newest first. The PC date predicate
				// stops the scan as soon as it passes the lower bound.
				if oldest > 0 && m.At < oldest {
					break scan
				}
				if seen[m.ID] == 0 && accepted(m) {
					if len(items) >= limit {
						p.localDone = false
						break
					}
					seen[m.ID] = len(items) + 1
					items = append(items, m)
				}
				p.local = inbox.Message{ID: m.ID, At: m.At}
			}
			scanned += len(page)
			if !p.localDone || len(page) < chunk {
				break
			}
			if scanned >= libraryScanRows {
				p.localDone = false
				break
			}
		}
	}
	// The RAM page may contain a just-arrived row anywhere inside this
	// window. An incoming row need not be newer than the first archived one.
	if start.ID == "" {
		for _, m := range visible {
			if m.ThreadID != "" && id != "" && !sameViewerThread(m.ThreadID, id.String()) {
				continue
			}
			if idx := seen[m.ID]; m.ID != "" && idx != 0 {
				items[idx-1] = mergeHistoryCopy(items[idx-1], m, now.UnixMilli())
				continue
			}
			if !accepted(m) || !p.localDone && m.At > 0 && m.At < p.local.At {
				continue
			}
			if m.ID != "" {
				seen[m.ID] = len(items) + 1
			}
			items = append(items, m)
		}
	}
	if a != nil {
		if err := a.redact(ctx, id, items); err != nil {
			return nil, err
		}
	}
	return items, nil
}

// A stale preview or server page must never reintroduce an item removed
// on this device while its archive write is pending. Scope live tombstones
// to the selected chat, and never mutate the persisted removal index.
func libraryExclusions(a *archive, id model.ID, visible []inbox.Message) (map[string]bool, error) {
	removed, err := removedLibraryItems(a, id)
	if err != nil {
		return nil, err
	}
	now := time.Now().UnixMilli()
	for _, m := range visible {
		if m.ThreadID != "" && !sameViewerThread(m.ThreadID, id.String()) {
			continue
		}
		key := m.GlobalMsgID()
		if key == "" || key == "0" || !(m.DeletedForMe || m.Recalled || m.Expired || m.Expires > 0 && m.Expires <= now) {
			continue
		}
		if removed == nil {
			removed = make(map[string]bool)
		}
		removed[key] = true
	}
	return removed, nil
}

func readLibraryPage(ctx context.Context, c *zalo.Client, a *archive, id model.ID, direct bool, q libraryQuery, start libraryCursor, initial []inbox.Message, limit int) (libraryPage, error) {
	page := libraryPage{next: start}
	removed, err := libraryExclusions(a, id, initial)
	if err != nil {
		return libraryPage{}, err
	}
	localItems, err := readLocalLibrary(ctx, a, id, q, &page.next, initial, limit, removed)
	if err != nil {
		return libraryPage{}, err
	}
	var server []inbox.Message
	if !supportsMediaStore(c, id, direct) {
		page.next.serverDone = true
	}
	now := time.Now()
	// Remote filtering is not available on every server version. Skip a
	// small number of wholly irrelevant pages, then require an explicit
	// continuation instead of polling the server indefinitely.
	for batch := 0; !page.next.serverDone && batch < 3; batch++ {
		if err := ctx.Err(); err != nil {
			return libraryPage{}, err
		}
		rows, more, next, err := fetchServerMediaStore(ctx, c, id, direct, q.tab, 50, page.next.server)
		if err != nil {
			if ctx.Err() != nil {
				return libraryPage{}, ctx.Err()
			}
			page.next.serverDone = true
			if !isHTTPNotFound(err) {
				if len(localItems) > 0 {
					page.note = "Đang hiển thị kho lưu trữ trên máy"
				} else {
					page.note = "Chưa tải được dữ liệu từ máy chủ"
				}
			}
			break
		}
		page.next.advanceServer(next, more)
		if a != nil && len(rows) > 0 {
			if err := a.redact(ctx, id, rows); err != nil {
				return libraryPage{}, err
			}
		}
		matched := false
		for _, m := range rows {
			if removed[m.GlobalMsgID()] {
				continue
			}
			if m.DeletedForMe || m.Recalled || m.Expired || q.matches(m, now) {
				server = append(server, m)
				if !m.DeletedForMe && !m.Recalled && !m.Expired {
					matched = true
				}
			}
		}
		if matched {
			break
		}
	}
	page.items = mergeLibraryItems(localItems, server)
	if err := filterRemovedMedia(a, id, &page.items); err != nil {
		return libraryPage{}, err
	}
	return page, nil
}

// Simple callers only need merged rows. Interactive paging retains the
// entire libraryCursor returned by readLibraryPage.
func loadMediaStorePage(ctx context.Context, c *zalo.Client, a *archive, id model.ID, direct bool, tab int, start inbox.Message, serverCursor model.ID, initial []inbox.Message) ([]inbox.Message, bool, model.ID, string) {
	page, err := readLibraryPage(ctx, c, a, id, direct, libraryQuery{tab: tab}, libraryCursor{local: start, server: serverCursor}, initial, libraryLocalLimit(tab, 60))
	if err != nil {
		return nil, false, "", "Chưa tải được kho lưu trữ"
	}
	return page.items, page.next.more(), page.next.server, page.note
}

// PC getValidMediasOfConv fixes the image repository's local page size
// at fifty. Files and links keep the limit requested by the caller.
func libraryLocalLimit(tab, requested int) int {
	if tab == libraryTabMedia {
		return 50
	}
	return requested
}
