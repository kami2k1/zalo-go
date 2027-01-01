package desktop

import (
	"context"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// The panel and its async work belong to the native child window. Neither
// the main conversation nor its current search changes when a child jumps.
type popoutSearchState struct {
	open, restoreInfo    bool
	text, preedit, query string
	status               int
	thread               model.ID
	card                 shellRect
	panel                inChatPanelState
	jump                 *popoutSearchJump
}

type popoutSearchJump struct {
	owner        *network
	client       *zalo.Client
	notification bool
	view         *groupView
	store        *inbox.Store
	archive      *archive
	membership   uint64
	mid          string
	id           model.ID
	cancel       context.CancelFunc
	result       chan historyMatch
}

func (s *popoutSearchState) cancelJump() {
	if s.jump != nil {
		s.jump.cancel()
		s.jump = nil
	}
}

// A successful explicit jump supersedes the previous wheel request and
// any outstanding search. The worker sends to a buffered, per-request
// channel, so dropping that channel never blocks it or affects main.
func finishChildJump(id model.ID) {
	if pc := childChatContext; pc != nil && pc.threadID == id {
		pc.search.cancelJump()
		pc.tl.archiveCh = nil
		groups.syncing = false
		timelineState.olderEdge = ""
	}
}

// With childChatContext installed, reuse the same local page and exact-ID
// checks as the main view. For disk reads keep an independent cancellation
// token, so switching the main conversation has no effect on this window.
func (pc *popoutChatWindow) jumpToSearchResult(slot int, id model.ID, mid string) {
	pc.jumpToExactMessage(slot, id, mid, false)
}

func (pc *popoutChatWindow) jumpToExactMessage(slot int, id model.ID, mid string, notification bool) {
	if pc != childChatContext || pc.threadID != id || pc.slot != slot || !pc.canDisplay() {
		return
	}
	pc.search.cancelJump()
	if sheet != nil && sheet.jumpRead && !sheet.write {
		dismissSheet()
	}
	if jumpLoadedMessage(slot, id, mid, false) {
		return
	}
	if local != nil {
		jumpSearchResult(slot, id, mid)
		return
	}
	n := online
	if n == nil || n.archive == nil || n.closed.Load() {
		notice("Không tìm được tin nhắn trên máy")
		return
	}
	ctx, cancel := context.WithTimeout(n.backgroundSyncContext(), historySearchTimeout)
	req := &popoutSearchJump{owner: n, client: n.c, notification: notification, view: groups, store: groups.store, archive: n.archive,
		membership: n.membership.generation(id), mid: mid, id: id, cancel: cancel, result: make(chan historyMatch, 1)}
	pc.search.jump = req
	lookup := func() {
		defer cancel()
		hit, err := req.archive.aroundMessage(ctx, id, mid, false)
		if err != nil {
			hit.err = err
		}
		req.result <- hit
		wakeUI()
	}
	if n.wg != nil {
		n.wg.Go(lookup)
	} else {
		go lookup()
	}
}

func (pc *popoutChatWindow) pollSearchJump() bool {
	req := pc.search.jump
	if req == nil {
		return false
	}
	if pc.sub == nil || pc.sub.closing || online == nil || online != req.owner || online.c != req.client || online.closed.Load() || !jumpAccountMatches(online) || groups != req.view || groups.store != req.store || online.archive != req.archive ||
		req.id != pc.threadID || online.membership.generation(req.id) != req.membership || screenLock.open() || !pc.canDisplay() || !jumpTargetAvailable(pc.slot, req.id) {
		pc.search.cancelJump()
		return false
	}
	select {
	case hit := <-req.result:
		pc.search.cancelJump()
		withChildChatContext(pc, func() {
			if hit.err != nil || hit.index < 0 || hit.index >= len(hit.page) || hit.page[hit.index].ID != req.mid ||
				suppressedJumpTarget(req.archive, req.id, hit.page[hit.index]) ||
				!hit.prepareForDisplay(req.store, pc.slot, req.id, req.archive, time.Now().UnixMilli()) {
				notice("Tin nhắn không còn trên máy")
				return
			}
			finishChildJump(req.id)
			groups.page, groups.pageOffset = hit.page, hit.index
			groups.scrollPixels = 0
			groups.noOlder = false
			groups.detached = true
			groups.cursors = nil
			groups.highlight(req.mid)
		})
		return true
	default:
		return false
	}
}
