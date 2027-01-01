package desktop

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// TODO_PREVIEW uses a quoted chat message, not a private task comment API.
// See compact-app-pc.pretty.js:542387, 695660–695743 and 645374–645384.
type todoPreviewThread struct {
	network     *network
	id          model.ID
	mid         string
	origin      inbox.Message
	archivePage []inbox.Message
	loading     <-chan []inbox.Message
	revision    uint64
	comments    []todoCommentItem
	receipt     <-chan error
	submitted   string
}

func (p *todoPreviewState) loadThread() {
	p.thread = todoPreviewThread{}
	if !p.open || p.task.id != p.id || online == nil || online.c == nil || groups == nil {
		return
	}
	slot := resolveTaskThreadSlot(p.task)
	mid := field(p.task.extra, "msgId")
	if slot < 0 || !validID(model.ID(mid)) {
		return
	}
	id := groups.rows[slot].ID
	if !chatAccess(id) || groups.rows[slot].IsE2EE || online.isE2EE(id) {
		return
	}
	th := &p.thread
	th.network, th.id, th.mid = online, id, mid
	p.refreshThread(slot)
	if a := online.archive; a != nil && online.wg != nil {
		ch := make(chan []inbox.Message, 1)
		th.loading = ch
		parent := todoAsyncCtx()
		online.wg.Go(func() {
			ctx, cancel := context.WithTimeout(parent, 5*time.Second)
			defer cancel()
			found, _ := a.around(ctx, id, mid)
			ch <- found.page
			wakeUI()
		})
	}
}

func (p *todoPreviewState) refreshThread(slot int) {
	th := &p.thread
	if groups == nil || slot < 0 || slot >= len(groups.rows) || groups.rows[slot].ID != th.id {
		return
	}
	var page []inbox.Message
	if groups.store != nil {
		th.revision = groups.store.Revision()
		page, _, _ = groups.store.Page(slot, -1, inbox.MaxPage)
		groups.store.ApplyChanges(slot, th.archivePage)
	}
	if selected == slot {
		page = append(page, groups.page...)
	}
	page = append(page, th.archivePage...)
	th.comments = nil
	th.origin = inbox.Message{}
	for _, m := range page {
		if m.ID == th.mid && (m.ThreadID == "" || m.ThreadID == th.id.String()) {
			if m.Recalled || m.Transient || m.Expire(taskNowMS()) {
				return
			}
			if m.Self {
				m.UID = todoSelfID().String()
			}
			if expected := field(p.task.extra, "ownerMsgUId"); expected != "" && expected != "0" && m.UID != expected {
				return
			}
			th.origin = m
			break
		}
	}
	if th.origin.ID == "" {
		return
	}
	seen := map[string]bool{}
	for _, m := range page {
		if m.ID == "" || m.ID == th.mid || seen[m.ID] || (m.ThreadID != "" && m.ThreadID != th.id.String()) {
			continue
		}
		seen[m.ID] = true
		if m.Recalled || m.Transient || m.Expire(taskNowMS()) {
			continue
		}
		if target := messageQuoteTargetID(m); target != th.mid && target != th.origin.GlobalMsgID() {
			continue
		}
		author := m.Sender
		if m.Self {
			author = "Bạn"
		}
		th.comments = append(th.comments, todoCommentItem{ID: m.ID, Author: author, Text: m.Text, At: m.At})
	}
	slices.SortStableFunc(th.comments, func(a, b todoCommentItem) int {
		if a.At < b.At {
			return -1
		}
		if a.At > b.At {
			return 1
		}
		return 0
	})
}

func (p *todoPreviewState) pollThread() bool {
	th := &p.thread
	if th.network == nil {
		return false
	}
	if !p.open || online != th.network || p.task.id != p.id || !chatAccess(th.id) || online.isE2EE(th.id) {
		p.thread = todoPreviewThread{}
		return true
	}
	changed := false
	select {
	case page := <-th.loading:
		th.archivePage, th.loading = page, nil
		changed = true
	default:
	}
	select {
	case err := <-th.receipt:
		th.receipt = nil
		if err != nil {
			p.errMsg = "Không thể gửi bình luận"
		} else {
			if strings.TrimSpace(p.commentText) == th.submitted {
				p.commentText, p.commentPreedit = "", ""
			}
			p.errMsg = ""
			p.leftScrollY = max(0, p.leftContentH-p.leftViewH)
		}
		th.submitted = ""
		changed = true
	default:
	}
	if changed || (groups != nil && groups.store != nil && th.revision != groups.store.Revision()) {
		slot := resolveTaskThreadSlot(p.task)
		if slot < 0 || groups.rows[slot].ID != th.id {
			p.thread = todoPreviewThread{}
		} else {
			p.refreshThread(slot)
		}
		return true
	}
	return false
}

func (p *todoPreviewState) canComment() bool {
	th := &p.thread
	if !p.open || p.loading || p.id != p.task.id || online == nil || online.c == nil || th.network != online || th.receipt != nil || th.origin.ID == "" || th.mid != field(p.task.extra, "msgId") || !validID(model.ID(th.origin.UID)) {
		return false
	}
	slot := resolveTaskThreadSlot(p.task)
	if slot < 0 || groups.rows[slot].ID != th.id || !chatAccess(th.id) || online.isE2EE(th.id) {
		return false
	}
	row := groups.rows[slot]
	return !row.Blocked && !row.IsE2EE && canReplyMessage(th.origin, row, policyForThread(th.id), taskNowMS())
}

func (p *todoPreviewState) sendThreadComment(text string) {
	if p.thread.receipt != nil {
		return
	}
	p.pollThread()
	if !p.canComment() {
		p.errMsg = "Không thể trả lời tin nhắn gốc"
		return
	}
	row := groups.rows[resolveTaskThreadSlot(p.task)]
	done := make(chan error, 1)
	if online.submit(operation{action: "send", id: row.ID, direct: row.Direct, text: text, m: p.thread.origin, forwardDone: done}) {
		p.thread.receipt, p.thread.submitted = done, text
		p.errMsg = ""
	}
}
