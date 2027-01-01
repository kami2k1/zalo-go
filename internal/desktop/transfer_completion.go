package desktop

import (
	"errors"
	"slices"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// postTransferCompletion is used by transfer workers for the final result.
// Progress updates may be coalesced by postBgSyncUI, but a completed import
// must reach the SDL thread even when its queue is temporarily full.
func (n *network) postTransferCompletion(fn func()) bool {
	if n == nil || fn == nil || n.bgSyncActions == nil || n.closed.Load() {
		return false
	}
	ctx := n.backgroundSyncContext()
	if ctx.Err() != nil {
		return false
	}
	select {
	case n.bgSyncActions <- func() {
		if online != n || n.closed.Load() || ctx.Err() != nil {
			return
		}
		fn()
	}:
		wakeUI()
		return true
	case <-ctx.Done():
		return false
	}
}

// refreshTransferredHistory imports the archive directory into the live
// sidebar after a phone transfer. Asking the server for fresh previews alone
// cannot expose a newly imported direct conversation in the current process.
// Existing archive restoration preserves message identity and unread counts.
func (n *network) refreshTransferredHistory() {
	n.refreshTransferredHistoryWithDone(nil)
}

var errDocumentHistory = errors.New("chưa tải xong lịch sử My Documents")

// The protocol ACK applies to the phone's package. Before advertising UI
// success, also reconcile My Documents with its separate PC history route.
// A retry resumes a pending cloud cursor and re-reads local storage.
func (n *network) refreshPhoneHistory(mgr *PhoneTransferManager, retry bool, done func(error)) {
	if n == nil || online != n || n.closed.Load() || mgr == nil || n.wg == nil {
		done(errors.New("phiên đồng bộ đã đóng"))
		return
	}
	s := mgr.Snapshot()
	api, ok := mgr.api.(*zaloTransferAPI)
	a := n.currentArchive()
	if !ok || api.c == nil || api.c != n.c || a == nil || s.State != TransferCompleted ||
		(s.Mode != ModePhoneTransferV1 && s.Mode != ModePhoneTransferV2) {
		n.refreshTransferredHistoryWithDone(done)
		return
	}
	ctx := n.backgroundSyncContext()
	n.wg.Go(func() {
		// The ACK already queued a fresh cursor. Only an account that
		// acquired SendToMe late needs to start one here.
		cause := a.syncDocumentHistory(ctx, api.c, !retry && mgr.documentTarget() == "")
		n.postTransferCompletion(func() {
			if n.currentArchive() != a || n.c != api.c {
				done(errors.New("phiên dữ liệu đã thay đổi"))
				return
			}
			n.refreshTransferredHistoryWithDone(func(err error) {
				if cause != nil {
					err = errors.Join(err, errDocumentHistory)
				}
				done(err)
			})
		})
	})
}

// refreshTransferredHistoryWithDone restores the archive and then notifies the
// SDL queue. A caller can delay its success notice until the visible sidebar
// and current chat have consumed the imported rows.
func (n *network) refreshTransferredHistoryWithDone(done func(error)) {
	if n == nil || online != n || n.closed.Load() || n.wg == nil || groups == nil || groups.store == nil {
		if done != nil {
			done(errors.New("không thể cập nhật lịch sử hiện tại"))
		}
		return
	}
	a := n.currentArchive()
	if a == nil {
		if done != nil {
			done(errors.New("không có kho lịch sử hiện tại"))
		}
		return
	}
	g := groups
	aStore := g.store
	ctx := n.backgroundSyncContext()
	// The active row and scroll position belong to SDL. Never read them on
	// the archive worker. A directory restore only installs sidebar previews.
	var load func(bool)
	load = func(directory bool) {
		id := transferViewThread(g)
		children := captureTransferredChildren(n)
		var anchor inbox.Message
		if id != "" {
			anchor = g.transferPageAnchor()
		}
		n.wg.Go(func() {
			var directoryErr, pageErr error
			var pages importedWindow
			if directory {
				directoryErr = a.restoreDirectory(ctx, aStore)
			}
			if directoryErr == nil && id != "" {
				pageErr = pages.read(ctx, a, id, anchor)
			}
			if directoryErr == nil {
				for i := range children {
					children[i].read(ctx, a)
				}
			}
			n.postTransferCompletion(func() {
				if groups != g || g.store != aStore || n.currentArchive() != a {
					if done != nil {
						done(errors.New("phiên dữ liệu đã thay đổi"))
					}
					return
				}
				if directoryErr == nil {
					g.refresh()
					if directory {
						refreshPopoutPins(n, "")
						n.refreshConversationPins()
					}
					if directory && done != nil {
						n.refreshPreviews()
					}
					retryChildren, childErr := applyTransferredChildren(n, a, children)
					// A chat switch or paging away from the original window can
					// invalidate the read. Retarget the page without repeating
					// the directory scan or moving the user's scroll position.
					if retryChildren || transferViewThread(g) != id || id != "" && pageErr == nil && g.transferPageAnchor().ID != "" && !g.hasTransferAnchor(anchor) {
						load(false)
						return
					}
					if pageErr == nil && id != "" {
						pageErr = g.showTransferredPage(a, id, pages, anchor)
						if pageErr == nil && g.atLatest() && n.current == id && n.before.ID == "" && !n.newer {
							n.schedule(id)
						}
					}
					pageErr = errors.Join(pageErr, childErr)
				}
				err := errors.Join(directoryErr, pageErr)
				if done != nil {
					done(err)
				} else if err != nil {
					notice(transferHistoryWarning)
				}
			})
		})
	}
	load(true)
}

// transferViewThread is called only on SDL, before dispatch and again before
// display. A hidden chat may have been locked while SQLite was reading.
func transferViewThread(g *groupView) model.ID {
	id := g.activeThreadID()
	if !live || id == "" || g.rows[selected].Removed || g.rows[selected].Left || !chatAccess(id) {
		return ""
	}
	return id
}

const transferHistoryWarning = "Đã lưu tin nhắn nhưng chưa cập nhật được lịch sử trò chuyện. Hãy thử tải lại."

func (g *groupView) transferPageAnchor() inbox.Message {
	if g.atLatest() || len(g.page) == 0 {
		return inbox.Message{}
	}
	edge := g.page[min(max(0, g.pageOffset), len(g.page)-1)]
	return inbox.Message{ID: edge.ID, At: edge.At}
}

func (g *groupView) hasTransferAnchor(anchor inbox.Message) bool {
	current := g.transferPageAnchor()
	return anchor.ID != "" && current.ID == anchor.ID && current.At == anchor.At
}

func (g *groupView) showTransferredPage(a *archive, id model.ID, pages importedWindow, anchor inbox.Message) error {
	// A local delete or recall can race the read. Keep the same protections
	// as the normal history path, including live messages received meanwhile.
	newest := a.afterDeletion(id, pages.newest)
	g.store.ApplyChanges(selected, newest)
	g.history = mergeLatestArchive(a, newest, a.afterDeletion(id, g.history))
	if len(g.history) > 256 {
		g.history = g.history[:256]
	}
	g.noOlder = false
	if g.atLatest() {
		g.read(-1)
		return g.pageError
	}
	// Never mix a disconnected latest window into a detached older page.
	// Fill only from a boundary still present in the visible history, and
	// leave pagination, the pixel offset and the live unread counter alone.
	if g.hasTransferAnchor(anchor) {
		g.captureScrollAnchor()
		g.page = pages.around(a, id, g.page, anchor)
		g.store.ApplyChanges(selected, g.page)
		g.page = slices.DeleteFunc(g.page, func(m inbox.Message) bool { return m.DeletedForMe })
		g.reconcileScrollAnchor()
	}
	return nil
}
