package desktop

import (
	"context"
	"errors"
	"slices"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// A directory import updates the preview. When the latest ID hasn't
// changed there is no reason for a normal live event to reload the open
// child. Capture each window's position on SDL and fill it on the same
// worker as the main conversation before announcing visible completion.
type transferredChildPage struct {
	pc         *popoutChatWindow
	id         model.ID
	membership uint64
	anchor     inbox.Message
	archiveCh  chan popoutArchivePageResult
	pages      importedWindow
	err        error
}

func captureTransferredChildren(n *network) []transferredChildPage {
	if len(popoutChats) == 0 || screenLock.open() {
		return nil
	}
	var pages []transferredChildPage
	for _, pc := range popoutChats {
		if pc == nil || pc.sub == nil || pc.sub.closing || !pc.canDisplay() || !jumpTargetAvailable(pc.slot, pc.threadID) {
			continue
		}
		p := transferredChildPage{pc: pc, id: pc.threadID, membership: n.membership.generation(pc.threadID), archiveCh: pc.tl.archiveCh}
		if !pc.atLatest() && len(pc.tl.page) != 0 {
			m := pc.tl.page[min(max(0, pc.tl.pageOffset), len(pc.tl.page)-1)]
			p.anchor = inbox.Message{At: m.At, ID: m.ID}
		}
		pages = append(pages, p)
	}
	return pages
}

func (p *transferredChildPage) read(ctx context.Context, a *archive) {
	p.err = p.pages.read(ctx, a, p.id, p.anchor)
}

func (p *transferredChildPage) apply(n *network, a *archive) (bool, error) {
	pc := p.pc
	if !slices.Contains(popoutChats, pc) || pc.sub == nil || pc.sub.closing || pc.threadID != p.id ||
		screenLock.open() || n.membership.generation(p.id) != p.membership || !pc.canDisplay() || !jumpTargetAvailable(pc.slot, p.id) {
		return false, nil
	}
	if p.err != nil {
		return false, p.err
	}
	retry := false
	withChildChatContext(pc, func() {
		if !groups.atLatest() && len(groups.page) != 0 && !groups.hasTransferAnchor(p.anchor) {
			retry = true
			return
		}
		// A previous initial read can otherwise arrive next tick and
		// replace the just-imported history with its pre-import page.
		if p.archiveCh != nil && pc.tl.archiveCh == p.archiveCh && !groups.syncing {
			pc.tl.archiveCh = nil
		}
		p.err = groups.showTransferredPage(a, p.id, p.pages, p.anchor)
	})
	pc.sub.dirty = true
	return retry, p.err
}

func applyTransferredChildren(n *network, a *archive, pages []transferredChildPage) (bool, error) {
	var err error
	again := false
	for i := range pages {
		retry, e := pages[i].apply(n, a)
		again = again || retry
		err = errors.Join(err, e)
	}
	return again, err
}
