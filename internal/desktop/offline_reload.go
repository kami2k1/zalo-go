package desktop

import (
	"context"
	"errors"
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
	reactionReads   []event.ReactionRead
	valid           bool
	received, added int
	groups          map[model.ID]string
}

// Published as immutable snapshots. The SDL thread alone owns sheets.
type reloadProgress struct {
	stage                                       string
	received, added, pages, done, total, failed int
	complete                                    bool
	seenPending                                 bool
	pending                                     int
	issue                                       string
	published                                   time.Time
}

func (p reloadProgress) heading() (string, int) {
	if p.total > 0 && !p.complete && p.done < p.total {
		pct := p.done * 100 / p.total
		return fmt.Sprintf("%d%% · %d/%d nhóm · %d tin mới", pct, p.done, p.total, p.added), pct
	}
	return p.stage, 0
}

func (n *network) publishReload(p reloadProgress) {
	// Keep the pointer stable between refreshes, even on an unrelated UI tick.
	p.published = time.Now()
	if prev := n.reloadProgress.Load(); prev != nil && !p.complete && !prev.complete &&
		prev.stage == p.stage && prev.failed == p.failed && p.published.Sub(prev.published) < 100*time.Millisecond {
		return
	}
	n.reloadProgress.Store(&p)
	wakeUI()
}

func (n *network) showReloadSheet() {
	if sheet == nil || sheet != n.reloadSheet {
		n.reloadSheet = newSheet("Tin nhắn khi máy tắt", nil)
	}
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
	var selectedAction string
	if d.at >= 0 && d.at < len(d.rows) && d.rows[d.at].pick != nil {
		selectedAction = d.rows[d.at].title
	}
	clear(d.rows)
	d.rows = d.rows[:0]
	title, percent := p.heading()
	detail := fmt.Sprintf("Đã nhận %d tin · Thêm %d tin sau khi lọc trùng", p.received, p.added)
	if p.complete && p.failed == 0 && p.pending == 0 && p.added == 0 {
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
		d.add("Backup_24_Line", fmt.Sprintf("Đã tải xong %d/%d nhóm", p.done, p.total), desc, nil)
	}
	if p.issue != "" {
		d.add("Info_24_Line", "Chi tiết lượt tải", p.issue, nil)
	}
	if p.seenPending {
		d.add("Info_24_Line", "Chưa đối chiếu xong dấu đã đọc", "Sẽ tự thử lại get-last-seen khi có kết nối", nil)
	}
	if n.reloadQueued {
		d.add("icon-outline-sync", "Đã nhận yêu cầu F5", "Sẽ kiểm tra lại một lần sau lượt này", nil)
	}
	if p.complete && !n.reloadQueued {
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
	// The retry and error rows appear and disappear asynchronously. Never
	// transfer keyboard focus to an unrelated action at the same index.
	if selectedAction != "" {
		d.at = max(0, slices.IndexFunc(d.rows, func(r sheetRow) bool { return r.pick != nil && r.title == selectedAction }))
	} else if d.at >= len(d.rows) || d.at >= 0 && d.rows[d.at].pick != nil {
		d.at = 0
	}
	d.scroll = min(d.scroll, max(0, len(d.rows)-d.bounds().shown))
	return true
}

const offlineWorkKey = "offline-group-recovery/v1"

// Bound the whole recovery separately from each HTTP request. Round-robin
// paging prevents a single long history from monopolizing the initial pass.
const offlineReloadTimeout = 10 * time.Minute
const offlinePagesPerTurn = 4

type offlinePageResult int

const (
	offlineMore offlinePageResult = iota
	offlineFinished
	offlineFailed
)

type offlineGroupGap struct {
	After  string
	Next   string
	Old    bool
	Resume *offlineGroupGap `json:",omitempty"`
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
		result.dispatchReactionReads(req, n.c)
	}
	cancel()
	cursors.ctx = n.ctx // overflow IDs can arrive after the initial HTTP request
	if !result.valid {
		p.failed++
		p.issue = "Không nhận được danh sách tin mới hợp lệ"
		if err != nil {
			p.issue = "Lỗi kết nối khi lấy danh sách tin mới"
		}
	}
	p.received, p.added = result.received, result.added
	// A preview may already be queued for SQLite when the window closes. Keep
	// its original boundary even if cancellation prevents any network work.
	if a != nil {
		enqueue := func(id model.ID, latest string, overflowed bool) {
			if !validID(id) || isCloudOfMeThread(n.c, id) {
				return
			}
			after := cursors.before(id)
			if !overflowed && after != "" && compareMID(latest, after) <= 0 {
				return
			}
			gap, exists := work.Groups[id]
			if !exists {
				work.Groups[id] = offlineGroupGap{After: after}
			} else if gap.Next != "" && gap.Next != zalo.MaxCloudMsgID && after != "" {
				// A newer preview may arrive while an older gap is pending.
				// Catch up from the head first, preserving the saved page.
				// Keep at most one suspended range across repeated reconnects.
				if gap.Resume == nil {
					prev := gap
					gap = offlineGroupGap{After: after, Resume: &prev}
				} else {
					gap.Next, gap.Old = "", false
				}
				work.Groups[id] = gap
			}
		}
		for id, mid := range result.groups {
			enqueue(id, mid, false)
		}
		if len(work.Queues) > 0 {
			// Keep preview gaps recoverable while overflow discovery is in flight.
			if len(result.groups) > 0 {
				if err := a.writeSetting(offlineWorkKey, work); err != nil {
					p.failed++
					p.issue = "Chưa lưu được tiến độ trên máy"
				}
			}
			p.stage = "Đang tìm nhóm có tin ngoại tuyến"
			n.publishReload(p)
		}
		for k, last := range work.Queues {
			if n.ctx.Err() != nil {
				break
			}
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
				p.issue = "Chưa lấy được danh sách nhóm ngoại tuyến"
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
		if p.total > 0 && n.ctx.Err() == nil {
			p.stage = "Đang tải bù lịch sử nhóm"
			n.publishReload(p)
			// Reconcile to the cursor captured before the preview changed.
			// A failed page remains pending for F5 or the following login.
			ctx, stop := context.WithTimeout(n.ctx, offlineReloadTimeout)
			replay := s.NewPageReplay(100 * time.Millisecond)
			for len(ids) > 0 {
				if ctx.Err() != nil {
					p.issue = "Hết thời gian tải · F5 để tiếp tục từ trang đã lưu"
					break
				}
				id := ids[0]
				ids = ids[1:]
				gap := work.Groups[id]
				switch n.fillOfflineGroup(ctx, s, replay, a, id, &gap, &p) {
				case offlineFinished:
					if gap.Resume != nil {
						work.Groups[id] = *gap.Resume
						ids = append(ids, id)
					} else {
						delete(work.Groups, id)
						p.done++
					}
				case offlineMore:
					work.Groups[id] = gap
					ids = append(ids, id)
				case offlineFailed:
					work.Groups[id] = gap
					p.failed++
				}
				if a.writeSetting(offlineWorkKey, work) != nil {
					p.failed++
					p.issue = "Chưa lưu được tiến độ trên máy"
					break
				}
				n.publishReload(p)
			}
			replay.Publish()
			stop()
		}
		p.pending = len(work.Groups)
	}
	// The remote read cursor is independent of local history persistence.
	if result.valid && n.ctx.Err() == nil {
		p.stage = "Đang đối chiếu trạng thái đã đọc"
		n.publishReload(p)
		p.seenPending = n.reconcileStoredUnread(s) != nil
	}
	p.complete = true
	switch {
	case !result.valid:
		p.stage = "Không tải được danh sách tin mới"
	case p.pending > 0:
		p.stage = fmt.Sprintf("Còn %d nhóm chưa tải xong", p.pending)
	case p.failed > 0:
		p.stage = "Còn dữ liệu chưa tải xong"
	case p.seenPending:
		p.stage = fmt.Sprintf("Đã tải %d tin mới · Còn chờ dấu đã đọc", p.added)
	default:
		p.stage = fmt.Sprintf("Đã cập nhật · %d tin mới", p.added)
	}
	n.publishReload(p)
	return result.valid && p.failed == 0 && p.pending == 0 && !p.seenPending
}

func (n *network) fillOfflineGroup(ctx context.Context, s *inbox.Store, pages *inbox.PageReplay, a *archive, id model.ID, gap *offlineGroupGap, p *reloadProgress) (result offlinePageResult) {
	if !validID(id) || isCloudOfMeThread(n.c, id) || n.isE2EE(id) {
		return offlineFinished
	}
	if gap.Next == "" {
		gap.Next = zalo.MaxCloudMsgID
	}
	// Flush the history before publishing any covered range or advancing
	// the persisted cursor. A failed disk write retries the whole turn.
	start := *gap
	var segments []cloudSegment
	defer func() {
		err := a.Flush()
		if err == nil {
			for _, seg := range mergeCloudSegments(segments) {
				if err = a.UpsertCloudSegment(id, seg); err != nil {
					break
				}
			}
		}
		if err != nil {
			*gap = start
			p.issue = "Không lưu được lịch sử trên máy"
			result = offlineFailed
		} else if result == offlineFinished && gap.Resume == nil {
			n.recentChecked.Store(id, true)
			n.signalUpdate(id)
		}
	}()
	for range offlinePagesPerTurn {
		if ctx.Err() != nil {
			return offlineMore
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
			p.issue = "Máy chủ chưa trả được lịch sử nhóm"
			switch {
			case errors.Is(err, zalo.ErrCloudSessionRejected):
				p.issue = "Máy chủ từ chối phiên tải lịch sử nhóm"
			case errors.Is(err, context.DeadlineExceeded):
				p.issue = "Hết thời gian chờ một trang lịch sử"
			}
			return offlineFailed
		}
		batch, err := convertCloudHistoryPage(page, id, n.c.SelfID(), cloudCursor{mid: gap.Next, old: gap.Old})
		stored := make(map[string]bool)
		if err != nil || a.inspectHistory(ctx, id, batch.messages, stored) != nil {
			p.issue = "Không xử lý được trang lịch sử nhóm"
			return offlineFailed
		}
		for _, mid := range batch.recalls {
			s.Recall(id, model.ID(mid))
		}
		originals := make(map[model.ID]model.Message, len(page.Messages))
		for _, m := range page.Messages {
			if !m.IsE2EE && m.IDTo.StripGroupPrefix() == id.String() && !m.MsgType.IsHistoryControl() {
				originals[m.MsgID] = m
			}
		}
		slices.SortStableFunc(batch.messages, func(a, b inbox.Message) int { return compareMID(a.GlobalMsgID(), b.GlobalMsgID()) })
		reached := false
		replay := make([]event.GroupMessage, 0, len(batch.messages))
		for _, msg := range batch.messages {
			if gap.After != "" && compareMID(msg.GlobalMsgID(), gap.After) <= 0 {
				reached = true
				continue
			}
			if msg.Recalled || msg.Expired || msg.Transient {
				continue
			}
			if stored[msg.ID] {
				p.received++
				continue
			}
			m, ok := originals[model.ID(msg.ID)]
			if !ok {
				continue
			}
			m.IsGroup = true
			replay = append(replay, event.GroupMessage{GroupID: id, Message: m, IsSelf: msg.Self})
		}
		p.received += len(replay)
		p.added += pages.ReplayPage(replay, gap.After)
		p.pages++
		n.publishReload(*p)
		if seg, ok := batch.segment(gap.Next); ok && len(batch.messages) > 0 {
			segments = append(segments, seg)
		}
		// A previously unknown group has no local boundary. Fetch only its
		// first non-empty page and let normal scrolling retrieve older history.
		if reached || !batch.more || gap.After == "" && len(batch.messages) > 0 {
			return offlineFinished
		}
		next := batch.next.mid
		if next == "" || next == "0" {
			next = gap.Next
		}
		if compareMID(next, gap.Next) >= 0 && !(batch.isOld && !gap.Old) {
			p.issue = "Máy chủ trả lại cùng mốc lịch sử"
			return offlineFailed
		}
		gap.Next, gap.Old = next, gap.Old || batch.isOld
	}
	return offlineMore
}
