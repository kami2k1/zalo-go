package main

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

const (
	inChatSearchIdle = iota
	inChatSearchSearching
	inChatSearchFound
	inChatSearchNoResult
)

var (
	inChatSearchState  int
	inChatSearchQuery  string
	inChatSearchThread model.ID
	inChatSearchCard   shellRect
)

func resetInChatSearchState() {
	inChatSearchState = inChatSearchIdle
	inChatSearchQuery = ""
	inChatSearchThread = ""
	inChatSearchCard = shellRect{}
}

func markInChatSearchFound(id model.ID, q string) {
	inChatSearchState = inChatSearchFound
	inChatSearchQuery = q
	inChatSearchThread = id
}

func markInChatSearchNoResult(id model.ID, q string) {
	inChatSearchState = inChatSearchNoResult
	inChatSearchQuery = q
	inChatSearchThread = id
}

func pasteFindClipboard() bool {
	if !searchInChat || api.GetClipboardText == nil {
		return false
	}
	raw := clipboard()
	if raw == "" {
		return false
	}
	clean := strings.TrimSpace(strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ", "\t", " ").Replace(raw))
	if clean == "" {
		return false
	}
	findPreedit = ""
	runes := []rune(findText + clean)
	if len(runes) > 120 {
		runes = runes[:120]
	}
	findText = string(runes)
	inChatSearchState = inChatSearchIdle
	return true
}

func drawInChatSearchEmptyPanel() {
	inChatSearchCard = shellRect{}
	if !searchInChat || social != nil || sheet != nil || modalTitle != "" || len(menuItems) > 0 {
		return
	}
	if selectedBlocked() || selected < 0 || len(people) == 0 || isFullWidthNavTab(currentNavTab()) {
		return
	}
	if isCompactLayout(W) && !compactShowChat {
		return
	}
	var curID model.ID
	if groups != nil && selected >= 0 && selected < len(groups.rows) {
		curID = groups.rows[selected].ID
	}
	q := strings.TrimSpace(findText)
	showNoKeyword := q == "" && findPreedit == ""
	showNoResult := q != "" && inChatSearchState == inChatSearchNoResult && inChatSearchQuery == findText && (inChatSearchThread == "" || inChatSearchThread == curID)
	if !showNoKeyword && !showNoResult {
		return
	}
	p := theme
	cardW := 334
	cardH := 228
	x := max(chatLeft()+8, split()-342)
	y := top + networkBannerHeight() + 54
	if y+cardH > H-composerHeight()-8 {
		cardH = max(140, H-composerHeight()-8-y)
	}
	if cardH < 140 {
		return
	}
	inChatSearchCard = shellRect{X: x, Y: y, W: cardW, H: cardH}
	shadowBox(x, y, cardW, cardH, 8, shadowOverlay)
	box(x, y, cardW, cardH, 8, p.bg)
	strokeBoxAlpha(x, y, cardW, cardH, 8, p.borderAlpha.rgb, p.borderAlpha.a)

	cx := x + cardW/2
	imgH := min(116, max(72, cardH-96))
	imgW := imgH * 300 / 311
	imgY := y + 18
	if showNoKeyword {
		if !drawPCAsset("search_empty_keyword_state.png", cx-imgW/2, imgY, imgW, imgH) {
			ico("outline-search", cx, imgY+imgH/2, 42, p.border)
		}
		drawLoginCenteredWrapped(cx, imgY+imgH+18, cardW-44, pcFontSmall, 0, 18, 3,
			"Hãy nhập từ khóa để bắt đầu tìm kiếm tin nhắn và file trong trò chuyện", p.sub)
		return
	}
	if !drawPCAsset("search_empty_state.png", cx-imgW/2, imgY, imgW, imgH) {
		ico("outline-search", cx, imgY+imgH/2, 42, p.border)
	}
	titleY := imgY + imgH + 18
	center(cx, titleY, pcFontBody, "Không tìm thấy kết quả", p.fg, 1)
	center(cx, titleY+22, pcFontSmall, "Vui lòng thử lại từ khóa khác", p.sub, 0)
}

var historySearchTimeout = 20 * time.Second

type historyMatch struct {
	page  []inbox.Message
	index int
	err   error
}
type historySearch struct {
	view                 *groupView
	store                *inbox.Store
	sequence, membership uint64
	id                   model.ID
	query                string
	folded               string
	dir                  int
	cancel               context.CancelFunc
	result               chan historyMatch
}

func (n *network) cancelSearch() {
	if n.search != nil {
		n.search.cancel()
		n.search = nil
	}
}

func messageSearchable(m inbox.Message, now int64) bool {
	return !m.Recalled && !m.DeletedForMe && !m.Expired && (m.Expires == 0 || m.Expires > now)
}

// A delete can arrive while an archive read is in flight. Recheck the whole
// page before displaying it, keeping the target attached to its message.
func (r *historyMatch) prepareForDisplay(store *inbox.Store, slot int, id model.ID, a *archive, now int64) bool {
	if r.index < 0 || r.index >= len(r.page) {
		return false
	}
	if store != nil {
		store.ApplyChanges(slot, r.page)
	}
	// Clearing a conversation is tracked by a boundary, not by individual
	// tombstones. It can race a completed SQLite read waiting on SDL.
	boundary, cleared := a.deletion(id)
	removed := func(m *inbox.Message) bool {
		return m.DeletedForMe || m.ThreadID != "" && m.ThreadID != id.String() || cleared && boundary.Covers(m.At, m.ID)
	}
	if removed(&r.page[r.index]) || !messageSearchable(r.page[r.index], now) {
		return false
	}
	target := r.index
	dst := r.page[:0]
	for i := range r.page {
		if i == target {
			r.index = len(dst)
		}
		if !removed(&r.page[i]) {
			r.page[i].Expire(now)
			dst = append(dst, r.page[i])
		}
	}
	clear(r.page[len(dst):])
	r.page = dst
	return true
}

// Search one encrypted page at a time. Release SQLite between pages so the
// writer can continue, and never build an index containing plaintext.
func (a *archive) find(ctx context.Context, id model.ID, q string, edge inbox.Message, dir int) historyMatch {
	q = normalizeSearchQuery(q)
	if q == "" || id == "" {
		return historyMatch{}
	}
	newer := dir < 0
	wrapped := false
	first := edge.ID
	now := time.Now().UnixMilli()
	for {
		if err := ctx.Err(); err != nil {
			return historyMatch{err: err}
		}
		page, err := a.window(ctx, id, edge, newer)
		if err != nil {
			return historyMatch{err: err}
		}
		for i := range page {
			j := i
			if newer {
				j = len(page) - 1 - i
			}
			m := page[j]
			if !m.Transient && messageSearchable(m, now) && strings.Contains(searchFold(m.Text), q) {
				// Keep enough preceding messages to fill the area above the hit.
				if len(page)-j < 10 {
					older, err := a.page(ctx, id, page[len(page)-1])
					if err != nil {
						return historyMatch{err: err}
					}
					page = append(page, older...)
				}
				if err := a.redact(ctx, id, page); err != nil {
					return historyMatch{err: err}
				}
				if messageSearchable(page[j], time.Now().UnixMilli()) {
					return historyMatch{page: page, index: j}
				}
			}
			if wrapped && m.ID == first {
				return historyMatch{}
			}
			edge = inbox.Message{ID: m.ID, At: m.At}
		}
		if len(page) < inbox.MaxPage {
			if wrapped || first == "" {
				break
			}
			wrapped = true
			edge = inbox.Message{}
		}
	}
	return historyMatch{}
}

func (n *network) searchHistory(q string, dir int) {
	n.cancelSearch()
	if dir != 1 && dir != -1 {
		return
	}
	g := groups
	if g == nil || selected < 0 || selected >= len(g.rows) {
		return
	}
	id := g.rows[selected].ID
	if !jumpTargetAvailable(selected, id) || screenLock.open() {
		return
	}
	if !chatAccess(id) {
		notice("Mở khóa hội thoại trước khi tìm kiếm")
		return
	}
	q = normalizeSearchQuery(q)
	if q == "" {
		return
	}
	now := time.Now().UnixMilli()
	start := g.pageOffset + dir
	if start < 0 && dir > 0 {
		start = 0
	} else if start >= len(g.page) && dir < 0 {
		start = len(g.page) - 1
	}
	for i := start; i >= 0 && i < len(g.page); i += dir {
		if messageSearchable(g.page[i], now) && strings.Contains(searchFold(g.page[i].Text), q) {
			g.pageOffset = i
			g.highlight(g.page[i].ID)
			markInChatSearchFound(id, findText)
			return
		}
	}
	if n.archive == nil || n.wg == nil {
		for step := 1; step <= len(g.page); step++ {
			i := (g.pageOffset + step*dir + len(g.page)) % len(g.page)
			if i >= 0 && i < len(g.page) && messageSearchable(g.page[i], now) && strings.Contains(searchFold(g.page[i].Text), q) {
				g.pageOffset = i
				g.highlight(g.page[i].ID)
				markInChatSearchFound(id, findText)
				return
			}
		}
		markInChatSearchNoResult(id, findText)
		notice("Không tìm thấy tin nhắn")
		return
	}
	inChatSearchState = inChatSearchSearching
	inChatSearchQuery = findText
	inChatSearchThread = id
	var edge inbox.Message
	if len(g.page) > 0 {
		i := len(g.page) - 1
		if dir < 0 {
			i = 0
		}
		edge = inbox.Message{ID: g.page[i].ID, At: g.page[i].At}
	}
	parent := n.ctx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, historySearchTimeout)
	req := &historySearch{
		id: id, query: findText, folded: q, dir: dir, cancel: cancel, result: make(chan historyMatch, 1),
		view: g, store: g.store, sequence: n.sequence, membership: n.membership.generation(id),
	}
	n.search = req
	archive := n.archive
	n.wg.Go(func() {
		defer cancel()
		req.result <- archive.find(ctx, id, q, edge, dir)
		wakeUI()
	})
}

func (n *network) pollSearch(id model.ID) bool {
	req := n.search
	if req == nil {
		return false
	}
	if !searchInChat || findText != req.query || req.id != id || n != online || n.closed.Load() ||
		groups == nil || groups != req.view || groups.store != req.store || req.sequence != n.sequence ||
		!jumpTargetAvailable(selected, id) || req.membership != n.membership.generation(id) || screenLock.open() || !chatAccess(id) {
		n.cancelSearch()
		if n == online && inChatSearchState == inChatSearchSearching && inChatSearchThread == req.id && inChatSearchQuery == req.query {
			resetInChatSearchState()
		}
		return true
	}
	select {
	case r := <-req.result:
		n.cancelSearch()
		if r.err != nil {
			resetInChatSearchState()
			if errors.Is(r.err, context.DeadlineExceeded) {
				notice("Tìm kiếm trong lịch sử đã quá thời gian")
			} else if !errors.Is(r.err, context.Canceled) {
				notice("Không tìm được trong lịch sử trên máy")
			}
			return true
		}
		now := time.Now().UnixMilli()
		if len(r.page) == 0 {
			// Newly arrived or temporary messages may exist only in RAM.
			q := req.folded
			if q == "" {
				q = normalizeSearchQuery(req.query)
			}
			dir := req.dir
			if dir != 1 && dir != -1 {
				dir = 1
			}
			if q != "" && len(groups.page) > 0 {
				base := groups.pageOffset
				if base < 0 || base >= len(groups.page) {
					base = 0
					if dir < 0 {
						base = len(groups.page) - 1
					}
				}
				for step := 1; step <= len(groups.page); step++ {
					j := (base + step*dir + len(groups.page)) % len(groups.page)
					m := groups.page[j]
					if messageSearchable(m, now) && strings.Contains(searchFold(m.Text), q) {
						groups.pageOffset = j
						groups.highlight(m.ID)
						markInChatSearchFound(id, req.query)
						return true
					}
				}
			}
			markInChatSearchNoResult(id, req.query)
			notice("Không tìm thấy tin nhắn")
			return true
		}
		if r.index < 0 || r.index >= len(r.page) {
			markInChatSearchNoResult(id, req.query)
			notice("Không tìm thấy tin nhắn")
			return true
		}
		if !r.prepareForDisplay(groups.store, selected, id, n.archive, now) {
			markInChatSearchNoResult(id, req.query)
			notice("Tin nhắn đã thu hồi")
			return true
		}
		if n.before.ID != "" {
			n.schedule(id)
		}
		groups.page = r.page
		groups.pageOffset = r.index
		markInChatSearchFound(id, req.query)
		groups.noOlder = false
		groups.detached = true
		groups.cursors = nil
		groups.highlight(r.page[r.index].ID)
		return true
	default:
		return false
	}
}
