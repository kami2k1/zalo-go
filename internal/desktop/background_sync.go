package desktop

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

const queueKey = "group-sync/v1"
const retentionKey = "keep-history/v1"

// Track one checkpoint per group to detect cycles that span multiple batches.
type queueCycle struct {
	MID             string
	Old             bool
	Steps, Interval uint64
}
type groupQueue struct {
	Deferred                  int
	Cycles                    map[model.ID]queueCycle
	IDs                       []model.ID
	Total, Checked, Completed int
	Deep                      bool
}
type cloudProgress struct {
	Current                         model.ID
	Checked, Completed, Total, Page int
}
type cloudEnd struct {
	queue   groupQueue
	failure bool
}
type backgroundSync struct {
	queue                        groupQueue
	progress                     cloudProgress
	updates                      chan cloudProgress
	done                         chan cloudEnd
	stop                         context.CancelFunc
	panel                        *deskSheet
	stopping, failed, unreadable bool
	fetch                        cloudFetch
	stepDelay                    time.Duration
}

func (q *groupQueue) repeats(id model.ID, start, end cloudCursor) bool {
	id = model.ID(id.StripGroupPrefix())
	if q.Cycles == nil {
		q.Cycles = make(map[model.ID]queueCycle)
	}
	p := q.Cycles[id]
	if p.Interval == 0 {
		p = queueCycle{MID: start.mid, Old: start.old, Interval: 1}
	}
	if end == start || end.mid == p.MID && end.old == p.Old {
		return true
	}
	p.Steps++
	if p.Steps >= p.Interval {
		p.MID, p.Old, p.Steps = end.mid, end.old, 0
		if p.Interval < 1<<62 {
			p.Interval *= 2
		}
	}
	q.Cycles[id] = p
	return false
}

// Keep failed groups at the tail for an explicit retry. A group with a bad
// response should not prevent the other selected chats from being archived.
func (q *groupQueue) rotate(failed bool) {
	if len(q.IDs) == 0 || q.Deferred < 0 || q.Deferred >= len(q.IDs) {
		return
	}
	id := q.IDs[0]
	if failed {
		q.Deferred++
	}
	i := len(q.IDs) - q.Deferred
	if failed {
		i++
	}
	copy(q.IDs, q.IDs[1:i])
	q.IDs[i-1] = id
}
func (a *archive) readSetting(key string, v any) error {
	var blob []byte
	e := a.reader().QueryRow("SELECT v FROM preferences WHERE k=?", key).Scan(&blob)
	if errors.Is(e, sql.ErrNoRows) {
		return nil
	}
	if e != nil {
		return e
	}
	raw, e := a.aead.Open(nil, nil, blob, []byte(key))
	if e != nil {
		return e
	}
	defer clear(raw)
	return json.Unmarshal(raw, v)
}
func (a *archive) writeSetting(key string, v any) error {
	if v == nil {
		_, e := a.db.Exec("DELETE FROM preferences WHERE k=?", key)
		return e
	}
	b, e := json.Marshal(v)
	if e != nil {
		return e
	}
	defer clear(b)
	_, e = a.db.Exec("INSERT OR REPLACE INTO preferences(k,v) VALUES(?,?)", key, a.aead.Seal(nil, nil, b, []byte(key)))
	return e
}
func (a *archive) setRetention(all bool) error {
	a.flushMu.Lock()
	defer a.flushMu.Unlock()
	if e := a.writeSetting(retentionKey, all); e != nil {
		return e
	}
	a.keepAll.Store(all)
	return nil
}
func validateRestoredQueue(q *groupQueue) bool {
	if len(q.IDs) > inbox.MaxGroups || q.Completed < 0 || q.Checked < 0 || q.Deferred < 0 || q.Deferred > len(q.IDs) || q.Total != q.Completed+len(q.IDs) {
		return false
	}
	seen := make(map[model.ID]struct{}, len(q.IDs))
	for i, raw := range q.IDs {
		id := model.ID(raw.StripGroupPrefix())
		if !validID(id) {
			return false
		}
		if _, dup := seen[id]; dup {
			return false
		}
		seen[id] = struct{}{}
		q.IDs[i] = id
	}
	if len(q.Cycles) > 0 {
		clean := make(map[model.ID]queueCycle, len(q.Cycles))
		for rawID, c := range q.Cycles {
			if len(c.MID) > 128 || strings.TrimSpace(c.MID) != c.MID || strings.ContainsAny(c.MID, "\x00\r\n") || (c.Interval == 0 && c.Steps > 0) {
				return false
			}
			id := model.ID(rawID.StripGroupPrefix())
			if _, ok := seen[id]; ok {
				clean[id] = c
			}
		}
		if len(clean) == 0 {
			q.Cycles = nil
		} else {
			q.Cycles = clean
		}
	}
	return true
}

func (n *network) restoreQueue() {
	if n == nil || n.archive == nil {
		return
	}
	n.background.unreadable = false
	n.background.failed = false
	var q groupQueue
	if e := n.archive.readSetting(queueKey, &q); e != nil || !validateRestoredQueue(&q) {
		n.background.queue = groupQueue{}
		n.background.unreadable = true
		return
	}
	n.background.queue = q
	n.background.failed = q.Deferred > 0
}
func (a *archive) saveQueue(q groupQueue) error {
	if len(q.IDs) == 0 {
		return a.writeSetting(queueKey, nil)
	}
	return a.writeSetting(queueKey, q)
}

func (n *network) pauseBackground() bool {
	if n == nil || n.background.stop == nil {
		return false
	}
	n.background.stopping = true
	n.background.stop()
	return true
}

func (n *network) removeQueuedGroup(id model.ID) error {
	if n == nil || n.archive == nil {
		return errors.New("missing archive")
	}
	b := &n.background
	if b.stop != nil {
		return errors.New("background sync running")
	}
	target := model.ID(id.StripGroupPrefix())
	j := -1
	for i, existing := range b.queue.IDs {
		if model.ID(existing.StripGroupPrefix()) == target {
			j = i
			break
		}
	}
	if j < 0 {
		return errors.New("group not in queue")
	}
	q := b.queue
	if j >= len(q.IDs)-q.Deferred && q.Deferred > 0 {
		q.Deferred--
	}
	q.IDs = slices.Delete(slices.Clone(q.IDs), j, j+1)
	if q.Total > 0 {
		q.Total--
	}
	if len(q.Cycles) > 0 {
		q.Cycles = maps.Clone(q.Cycles)
		delete(q.Cycles, target)
		delete(q.Cycles, id)
		if len(q.Cycles) == 0 {
			q.Cycles = nil
		}
	}
	if e := n.archive.saveQueue(q); e != nil {
		return e
	}
	b.queue = q
	if q.Deferred == 0 {
		b.failed = false
	}
	return nil
}

func (n *network) discardQueue() error {
	if n == nil || n.archive == nil {
		return errors.New("missing archive")
	}
	b := &n.background
	if b.stop != nil {
		return errors.New("background sync running")
	}
	if e := n.archive.saveQueue(groupQueue{}); e != nil {
		return e
	}
	*b = backgroundSync{fetch: b.fetch, stepDelay: b.stepDelay}
	return nil
}

func (n *network) startBackground(q groupQueue) {
	if n == nil || n.archive == nil || n.ctx == nil || n.wg == nil {
		return
	}
	b := &n.background
	if b.stop != nil || len(q.IDs) == 0 || b.unreadable {
		return
	}
	fetch := b.fetch
	if fetch == nil {
		if n.c == nil {
			return
		}
		fetch = cloudReader(n.c)
	}
	ids := make([]model.ID, 0, len(q.IDs))
	seen := make(map[model.ID]struct{}, len(q.IDs))
	for _, raw := range q.IDs {
		id := model.ID(raw.StripGroupPrefix())
		if !validID(id) {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	if len(ids) == 0 || len(ids) > inbox.MaxGroups {
		return
	}
	q.IDs = ids
	if q.Completed < 0 {
		q.Completed = 0
	}
	if q.Checked < 0 {
		q.Checked = 0
	}
	q.Total = q.Completed + len(q.IDs)
	q.Deferred = 0
	if len(q.Cycles) > 0 {
		cloned := make(map[model.ID]queueCycle, len(q.Cycles))
		for rawID, c := range q.Cycles {
			id := model.ID(rawID.StripGroupPrefix())
			if _, ok := seen[id]; ok {
				cloned[id] = c
			}
		}
		if len(cloned) == 0 {
			q.Cycles = nil
		} else {
			q.Cycles = cloned
		}
	}
	if e := n.archive.saveQueue(q); e != nil {
		notice("Không lưu được hàng đợi đồng bộ")
		return
	}
	delay := 250 * time.Millisecond
	if b.stepDelay < 0 {
		delay = 0
	} else if b.stepDelay > 0 {
		delay = b.stepDelay
	}
	ctx, stop := context.WithCancel(n.ctx)
	progress, done := make(chan cloudProgress, 1), make(chan cloudEnd, 1)
	*b = backgroundSync{
		queue:     groupQueue{Total: q.Total, Deep: q.Deep},
		progress:  cloudProgress{Total: q.Total, Checked: q.Checked, Completed: q.Completed},
		updates:   progress,
		done:      done,
		stop:      stop,
		fetch:     b.fetch,
		stepDelay: b.stepDelay,
	}
	a := n.archive
	n.wg.Go(func() {
		defer stop()
		finish := func(failed bool) { done <- cloudEnd{q, failed} }
		report := func(v cloudProgress) {
			select {
			case <-progress:
			default:
			}
			select {
			case progress <- v:
			default:
			}
		}
		failures := 0
		for len(q.IDs) > q.Deferred {
			if ctx.Err() != nil {
				finish(false)
				return
			}
			id := q.IDs[0]
			from, e := a.resumeCloud(ctx, id)
			if e != nil {
				if ctx.Err() != nil {
					finish(false)
					return
				}
				q.rotate(true)
				failures++
				if saveErr := a.saveQueue(q); saveErr != nil {
					finish(true)
					return
				}
				if failures >= 3 {
					finish(true)
					return
				}
				if len(q.IDs) == q.Deferred {
					break
				}
				continue
			}
			report(cloudProgress{id, q.Checked, q.Completed, q.Total, 0})
			cur, nmsg, e := syncCloud(ctx, a, id, from, func(parent context.Context, id model.ID, cursor cloudCursor) (cloudBatch, error) {
				req, cancel := context.WithTimeout(parent, 30*time.Second)
				defer cancel()
				return fetch(req, id, cursor)
			}, func(page, count int) { report(cloudProgress{id, q.Checked + count, q.Completed, q.Total, page}) })
			q.Checked += nmsg
			if e != nil && ctx.Err() != nil {
				_ = a.saveQueue(q)
				finish(false)
				return
			}
			stalled := cur.mid != "" && (cur == from || q.Deep && q.repeats(id, from, cur))
			if e != nil || stalled {
				q.rotate(true)
				failures++
			} else {
				failures = 0
				if cur.mid != "" && q.Deep {
					q.rotate(false)
				} else {
					delete(q.Cycles, id)
					q.IDs = q.IDs[1:]
					q.Completed++
				}
			}
			if e := a.saveQueue(q); e != nil {
				finish(true)
				return
			}
			if failures >= 3 {
				finish(true)
				return
			}
			if len(q.IDs) == q.Deferred {
				break
			}
			if delay > 0 {
				select {
				case <-ctx.Done():
					finish(false)
					return
				case <-time.After(delay):
				}
			} else if ctx.Err() != nil {
				finish(false)
				return
			}
		}
		finish(q.Deferred > 0)
	})
	if online == n {
		backgroundPanel()
	}
}

func (n *network) tickBackground() bool {
	b := &n.background
	if b.panel != nil && b.panel != sheet {
		b.panel = nil
	}
	select {
	case result := <-b.done:
		b.queue = result.queue
		b.stop, b.updates, b.done = nil, nil, nil
		b.failed, b.stopping = result.failure, false
		if b.panel != nil && sheet == b.panel && online == n {
			backgroundPanel()
		}
		if b.failed {
			notice("Đồng bộ bị gián đoạn. Có thể tải tiếp từ trang đã lưu.")
		} else if len(b.queue.IDs) == 0 {
			notice("Đã hoàn tất lượt đồng bộ nhóm")
		} else {
			notice("Đã tạm dừng đồng bộ")
		}
		return true
	default:
	}
	select {
	case info := <-b.updates:
		b.progress = info
		if b.panel != nil && sheet == b.panel && len(sheet.rows) > 0 {
			sheet.rows[0].title, sheet.rows[0].detail = b.summary()
			return true
		}
	default:
	}
	return false
}
func (b *backgroundSync) summary() (string, string) {
	if b.stop == nil {
		label := "Tạm dừng"
		if b.failed {
			label = "Bị gián đoạn"
		} else if len(b.queue.IDs) == 0 {
			label = "Đã xong"
		}
		return fmt.Sprintf("%s · %d/%d nhóm", label, b.queue.Completed, b.queue.Total), fmt.Sprintf("%d tin đã kiểm tra", b.queue.Checked)
	}
	p := b.progress
	name := "Đang tải"
	if groups != nil {
		if pos := callSlot(p.Current); pos >= 0 && pos < len(people) {
			name = people[pos].name
		}
	}
	return fmt.Sprintf("%d/%d nhóm · %d tin đã kiểm tra", p.Completed, p.Total, p.Checked), fmt.Sprintf("%s · Trang %d", name, p.Page)
}
func backgroundPanel() {
	if online == nil {
		return
	}
	b := &online.background
	d := newSheet("Đồng bộ nền", syncMenu)
	b.panel = d
	title, detail := b.summary()
	d.add("icon-outline-sync", title, detail, nil)
	if b.stop != nil {
		d.add("tab-msg-act", "Tiếp tục dùng Zalo", "Đóng bảng này vẫn tiếp tục tải", func() { dismissSheet() })
		if !b.stopping {
			d.add("outline-clock", "Tạm dừng", "Giữ lại các trang đã tải và danh sách nhóm", func() { online.pauseBackground(); backgroundPanel() })
		} else {
			d.add("outline-clock", "Đang dừng…", "", nil)
		}
	} else if len(b.queue.IDs) > 0 {
		d.add("icon-outline-sync", "Tiếp tục tải", "Bắt đầu từ trang đã lưu", func() { online.startBackground(b.queue) })
		d.add("icon-outline-member", fmt.Sprintf("Còn %d nhóm", len(b.queue.IDs)), fmt.Sprintf("%d nhóm cần thử lại", b.queue.Deferred), queueDetails)
		d.remove("Bỏ hàng đợi", func() {
			confirm("Bỏ hàng đợi đồng bộ?", "Tin đã lưu và vị trí tải trong từng nhóm vẫn được giữ lại.", func() {
				if e := online.discardQueue(); e != nil {
					d.status = "Không cập nhật được hàng đợi"
					return
				}
				syncMenu()
			})
		})
	} else {
		d.add("icon-outline-member", "Chọn nhóm khác", "", groupSyncPicker)
	}
}
func queueDetails() {
	if online == nil || online.archive == nil {
		return
	}
	b := &online.background
	if b.stop != nil {
		backgroundPanel()
		return
	}
	d := newSheet("Hàng đợi đồng bộ", backgroundPanel)
	d.hint, d.search = "Tìm theo tên nhóm", true
	for j, id := range b.queue.IDs {
		label := "Nhóm " + id.String()
		if groups != nil {
			if k := callSlot(id); k >= 0 && k < len(people) {
				label = people[k].name
			}
		}
		status := "Đang chờ"
		if j >= len(b.queue.IDs)-b.queue.Deferred {
			status = "Chưa tải được · Cần thử lại"
		}
		d.add("icon-outline-member", label, status, func() {
			confirm("Bỏ nhóm khỏi hàng đợi?", label+"\nVị trí tải và các tin đã lưu vẫn được giữ.", func() {
				if sheet != d || b.stop != nil || j >= len(b.queue.IDs) || b.queue.IDs[j] != id {
					return
				}
				if e := online.removeQueuedGroup(id); e != nil {
					d.status = "Không lưu được hàng đợi"
					return
				}
				if len(b.queue.IDs) == 0 {
					backgroundPanel()
				} else {
					queueDetails()
				}
			})
		})
	}
}
func chooseSyncMode(list []syncTarget) {
	if online == nil || online.archive == nil {
		return
	}
	b := &online.background
	if b.stop != nil || len(b.queue.IDs) > 0 {
		backgroundPanel()
		return
	}
	d := newSheet(fmt.Sprintf("Đồng bộ %d nhóm", len(list)), groupSyncPicker)
	d.add("icon-outline-sync", "Tải một lượt", "Tối đa 20 trang mỗi nhóm, đóng bảng để dừng", func() { cloudGroups(list) })
	if b.unreadable {
		d.status = "Không đọc được hàng đợi nền đã lưu"
		return
	}
	for _, deep := range []bool{false, true} {
		title, detail := "Tải nền một lượt", "Tối đa 20 trang mỗi nhóm"
		if deep {
			title, detail = "Tải nền đến hết lịch sử nhóm", "Luân phiên các nhóm đến khi máy chủ hết trang"
		}
		d.add("zCloud_24_Line", title, detail, func() {
			q := groupQueue{Total: len(list), Deep: deep}
			for _, v := range list {
				q.IDs = append(q.IDs, v.id)
			}
			note := fmt.Sprintf("%d nhóm · %s.\nCó thể tạm dừng trong Đồng bộ tin nhắn.", len(list), detail)
			if !online.archive.keepAll.Load() {
				note += "\nMáy giới hạn bộ nhớ đệm ở khoảng 100.000 tin. Tin nhóm cũ tải từ máy chủ có thể bị dọn."
			}
			confirm(title, note, func() { online.startBackground(q) })
		})
	}
	d.add("outline-settings", "Lưu trữ lịch sử trên máy", "", func() { retentionMenu(func() { chooseSyncMode(list) }) })
}
func retentionMenu(back func()) {
	if online == nil || online.archive == nil {
		return
	}
	a := online.archive
	d := newSheet("Lịch sử trên máy", back)
	for _, keep := range []bool{false, true} {
		title, sub := "Giới hạn bộ nhớ đệm ở 100.000 tin", "Chỉ dọn tin nhóm cũ tải từ máy chủ"
		if keep {
			title, sub = "Giữ toàn bộ lịch sử đã tải", "Có thể tốn nhiều dung lượng đĩa"
		}
		icon := "icn-todo-list-checkbox-empty"
		if a.keepAll.Load() == keep {
			icon = "icn-todo-list-checkbox-checked"
		}
		d.add(icon, title, sub, func() {
			if a.keepAll.Load() == keep {
				return
			}
			apply := func() {
				if e := a.setRetention(keep); e != nil {
					d.status = "Không thể lưu lựa chọn"
					return
				}
				retentionMenu(back)
			}
			if keep {
				apply()
			} else {
				confirm("Giới hạn lịch sử trên máy?", "Tin nhóm cũ tải từ máy chủ có thể bị xóa khỏi máy này. Tin đồng bộ từ điện thoại vẫn được giữ. Không thể hoàn tác.", apply)
			}
		})
	}
	d.add("outline-info", "Tin tự xóa và tin E2EE", "Không đưa vào kho lịch sử", nil)
}
