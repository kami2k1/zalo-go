package main

import "errors"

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
	s := groups.store
	ctx := n.backgroundSyncContext()
	n.wg.Go(func() {
		err := a.restoreDirectory(ctx, s)
		n.postTransferCompletion(func() {
			if groups == nil || groups.store != s || n.currentArchive() != a {
				if done != nil {
					done(errors.New("phiên dữ liệu đã thay đổi"))
				}
				return
			}
			if err != nil {
				if done != nil {
					done(err)
				} else {
					notice("Đã lưu tin nhắn nhưng chưa cập nhật được danh sách hội thoại. Hãy thử tải lại.")
				}
				return
			}
			groups.refresh()
			n.refreshPreviews()
			if n.current != "" {
				n.schedule(n.current)
			}
			if done != nil {
				done(nil)
			}
		})
	})
}
