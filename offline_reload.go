package main

import (
	"context"
	"fmt"
	"slices"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

var openingLocalHistory = reloadProgress{stage: "Đang mở lịch sử trên máy…"}

type previewResult struct {
	valid           bool
	received, added int
	groups          map[model.ID]string
}

// Published as immutable snapshots. The SDL thread alone owns sheets.
type reloadProgress struct {
	stage                                       string
	received, added, pages, done, total, failed int
	complete                                    bool
}

func (p reloadProgress) heading() (string, int) {
	if p.total > 0 && !p.complete && p.done < p.total {
		pct := p.done * 100 / p.total
		return fmt.Sprintf("%d%% · %d/%d nhóm · %d tin mới", pct, p.done, p.total, p.added), pct
	}
	return p.stage, 0
}

func (n *network) publishReload(p reloadProgress) {
	n.reloadProgress.Store(&p)
	wakeUI()
}

func (n *network) showReloadSheet() {
	d := newSheet("Tin nhắn khi máy tắt", nil)
	n.reloadSheet = d
	n.reloadDisplayed = nil
	n.updateReloadSheet()
}

func (n *network) updateReloadSheet() bool {
	if n.reloadSheet == nil {
		return false
	}
	if sheet != n.reloadSheet {
		n.reloadSheet, n.reloadDisplayed = nil, nil
		return false
	}
	p := n.reloadProgress.Load()
	if p == nil {
		p = &openingLocalHistory
	}
	received := n.offlineReceived.Load()
	if n.reloadDisplayed == p && n.offlineDisplayed == received {
		return false
	}
	n.reloadDisplayed = p
	n.offlineDisplayed = received
	d := n.reloadSheet
	d.rows = nil
	title, percent := p.heading()
	detail := fmt.Sprintf("Đã nhận %d tin · Thêm %d tin sau khi lọc trùng", p.received, p.added)
	if p.complete && p.failed == 0 && p.added == 0 {
		detail = "Không có tin mới trong lượt tải này"
	}
	d.add("icon-outline-sync", title, detail, nil)
	d.rows[0].progressPercent = percent
	d.add("Backup_24_Line", fmt.Sprintf("Hàng đợi ngoại tuyến · %d tin", received), "Tổng tin máy chủ gửi trong phiên, có thể trùng", nil)
	if p.total > 0 {
		desc := fmt.Sprintf("Đã tải %d trang lịch sử", p.pages)
		if p.failed > 0 {
			desc += fmt.Sprintf(" · %d mục cần thử lại", p.failed)
		}
		d.add("Backup_24_Line", fmt.Sprintf("Đã kiểm tra %d/%d nhóm", p.done, p.total), desc, nil)
	}
	if p.complete {
		d.add("icon-outline-sync", "Tải lại tin mới", "Kiểm tra máy chủ và tải tiếp phần còn thiếu", syncSelected)
	}
	if phoneTransferAvailableForNetwork(n) {
		d.add("Backup_24_Line", "Đồng bộ từ điện thoại", "Chọn Tự động, V1 hoặc V2", phoneTransferMenu)
	}
	closeLabel := "Thu gọn"
	if p.complete {
		closeLabel = "Đóng"
	}
	d.add("Close_24_Line", closeLabel, "", dismissSheet)
	return true
}

const offlineWorkKey = "offline-group-recovery/v1"

type offlineGroupGap struct {
	After string
	Next  string
	Old   bool
}
type offlineWork struct {
	Queues map[string]string
	Groups map[model.ID]offlineGroupGap
}

func groupMessageQueue(key string) bool {
	cmd, _, ok := zalo.ParseQueueKey(key)
	return ok && (cmd == 511 || cmd == 711) || key == "511" || key == "711"
}

// Keep the pre-overflow cursor until the server identifies the affected
// groups. The ordinary queue can already have advanced by that point.
func (n *network) reloadMessages(s *inbox.Store, a *archive, overflow map[string]string) bool {
	p := reloadProgress{stage: "Đang tải tin mới từ máy chủ"}
	work := offlineWork{}
	if a != nil {
		if err := a.readSetting(offlineWorkKey, &work); err != nil {
			p.failed++
			work = offlineWork{}
		}
	}
	hadPending := len(work.Queues) > 0 || len(work.Groups) > 0
	if work.Queues == nil {
		work.Queues = make(map[string]string)
	}
	if work.Groups == nil {
		work.Groups = make(map[model.ID]offlineGroupGap)
	}
	for k, last := range overflow {
		if _, ok := work.Queues[k]; !ok && groupMessageQueue(k) {
			work.Queues[k] = last
		}
	}
	if a != nil && len(overflow) > 0 {
		if err := a.writeSetting(offlineWorkKey, work); err != nil {
			p.failed++
		}
	}
	req, cancel := context.WithTimeout(n.ctx, 16*time.Second)
	cursors := preloadLastMsgCursors(req, s, a)
	raw, err := n.c.Conv.GetLastMsgs(req, cursors.wire)
	result := previewResult{}
	if err == nil {
		result = applyPreviewsSnapshot(raw, n.c.SelfID(), cloudOfMeUID(n.c), s, cursors)
	}
	cancel()
	cursors.ctx = n.ctx // overflow IDs can arrive after the initial HTTP request
	if !result.valid {
		p.failed++
	}
	p.received, p.added = result.received, result.added
	if a != nil && n.ctx.Err() == nil {
		enqueue := func(id model.ID, latest string, overflowed bool) {
			if !validID(id) || isCloudOfMeThread(n.c, id) {
				return
			}
			after := cursors.before(id)
			if !overflowed && after != "" && compareMID(latest, after) <= 0 {
				return
			}
			if _, exists := work.Groups[id]; !exists {
				work.Groups[id] = offlineGroupGap{After: after}
			}
		}
		for id, mid := range result.groups {
			enqueue(id, mid, false)
		}
		if len(work.Queues) > 0 {
			p.stage = "Đang tìm nhóm có tin ngoại tuyến"
			n.publishReload(p)
		}
		for k, last := range work.Queues {
			if !groupMessageQueue(k) {
				delete(work.Queues, k)
				continue
			}
			if last == "" || last == "0" {
				last = "1"
			}
			q, stop := context.WithTimeout(n.ctx, 8*time.Second)
			ids, e := fetchGroupOfflineCM(q, n.c, k, "-1", last)
			stop()
			if e != nil {
				p.failed++
				continue
			}
			for _, id := range ids {
				enqueue(id, "", true)
			}
			delete(work.Queues, k)
		}
		rows, order, _ := s.Snapshot(nil, nil)
		ids := make([]model.ID, 0, len(work.Groups))
		included := make(map[model.ID]bool)
		for _, i := range order {
			r := rows[i]
			if _, ok := work.Groups[r.ID]; !ok {
				continue
			}
			if r.Left || r.Direct || r.IsE2EE || r.LastE2EE || r.Blocked {
				delete(work.Groups, r.ID)
				continue
			}
			ids = append(ids, r.ID)
			included[r.ID] = true
		}
		for id := range work.Groups {
			if !included[id] {
				ids = append(ids, id)
			}
		}
		p.total = len(ids)
		if hadPending || len(overflow) > 0 || len(ids) > 0 {
			if e := a.writeSetting(offlineWorkKey, work); e != nil {
				p.failed++
			}
		}
		if p.total > 0 {
			p.stage = "Đang tải bù lịch sử nhóm"
			n.publishReload(p)
			// Reconcile to the cursor captured before the preview changed.
			// A failed page remains pending for F5 or the following login.
			ctx, stop := context.WithTimeout(n.ctx, 90*time.Second)
			for _, id := range ids {
				if ctx.Err() != nil {
					p.failed += p.total - p.done
					break
				}
				gap := work.Groups[id]
				finished := n.fillOfflineGroup(ctx, s, a, id, &gap, &p)
				if finished {
					delete(work.Groups, id)
				} else {
					work.Groups[id] = gap
					p.failed++
				}
				if a.Flush() != nil || a.writeSetting(offlineWorkKey, work) != nil {
					p.failed++
					break
				}
				p.done++
				n.publishReload(p)
			}
			stop()
		}
		if result.valid && n.ctx.Err() == nil {
			p.stage = "Đang cập nhật trạng thái đã đọc"
			n.publishReload(p)
			n.reconcileStoredUnread(s)
		}
	}
	p.complete = true
	switch {
	case !result.valid:
		p.stage = "Không tải được danh sách tin mới"
	case p.failed > 0:
		p.stage = "Còn dữ liệu chưa tải xong"
	default:
		p.stage = fmt.Sprintf("Đã cập nhật · %d tin mới", p.added)
	}
	n.publishReload(p)
	return result.valid && p.failed == 0
}

func (n *network) fillOfflineGroup(ctx context.Context, s *inbox.Store, a *archive, id model.ID, gap *offlineGroupGap, p *reloadProgress) bool {
	if !validID(id) || isCloudOfMeThread(n.c, id) || n.isE2EE(id) {
		return true
	}
	if gap.Next == "" {
		gap.Next = zalo.MaxCloudMsgID
	}
	for range 20 {
		if ctx.Err() != nil {
			return false
		}
		req, cancel := context.WithTimeout(ctx, 10*time.Second)
		params := zalo.CloudHistoryReq{GroupID: id, GlobalMsgID: model.ID(gap.Next), Count: 50}
		var page zalo.CloudHistoryPage
		var err error
		if gap.Old {
			page, err = n.c.Cloud.FetchOldV2(req, params)
		} else {
			page, err = n.c.Cloud.FetchRecentV2(req, params)
		}
		cancel()
		if err != nil {
			return false
		}
		batch, err := convertCloudPage(page, id, n.c.SelfID(), false)
		if err != nil || a.redact(ctx, id, batch.messages) != nil {
			return false
		}
		for _, mid := range batch.recalls {
			s.Recall(id, model.ID(mid))
		}
		originals := make(map[model.ID]model.Message, len(page.Messages))
		for _, m := range page.Messages {
			if !m.IsE2EE && m.IDTo.StripGroupPrefix() == id.String() && m.MsgType != model.MsgTypeUndo {
				originals[m.MsgID] = m
			}
		}
		slices.SortStableFunc(batch.messages, func(a, b inbox.Message) int { return compareMID(a.GlobalMsgID(), b.GlobalMsgID()) })
		reached := false
		for _, msg := range batch.messages {
			if gap.After != "" && compareMID(msg.GlobalMsgID(), gap.After) <= 0 {
				reached = true
				continue
			}
			if msg.Recalled || msg.Expired || msg.Transient {
				continue
			}
			m, ok := originals[model.ID(msg.ID)]
			if !ok {
				continue
			}
			m.IsGroup = true
			p.received++
			if s.Replay(event.GroupMessage{GroupID: id, Message: m, IsSelf: msg.Self}, gap.After) {
				p.added++
			}
		}
		p.pages++
		n.publishReload(*p)
		if seg, ok := batch.segment(gap.Next); ok && len(batch.messages) > 0 {
			if a.Flush() != nil || a.UpsertCloudSegment(id, seg) != nil {
				return false
			}
		}
		// A previously unknown group has no local boundary. Fetch only its
		// first non-empty page and let normal scrolling retrieve older history.
		transition := batch.isOld && !gap.Old && len(batch.messages) == 0
		if reached || !transition && (!batch.more || gap.After == "" && len(batch.messages) > 0) {
			n.recentChecked.Store(id, true)
			n.signalUpdate(id)
			return true
		}
		next := batch.next.mid
		if next == "" || next == "0" {
			next = gap.Next
		}
		if compareMID(next, gap.Next) >= 0 && !(batch.isOld && !gap.Old) {
			return false
		}
		gap.Next, gap.Old = next, gap.Old || batch.isOld
	}
	return false
}
