package desktop

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
)

const (
	dailyReply          = "RRULE:FREQ=DAILY;"
	autoReplyPrefKey    = "autoreply-v1"
	autoReplyMaxContent = 2000
	autoReplyMaxUIDs    = 50
)

var replyScopes = []string{
	"Tất cả mọi người",
	"Người lạ",
	"Bạn bè cụ thể",
	"Bạn bè ngoại trừ",
}

var replyScopeDescriptions = []string{
	"Trả lời tất cả bạn bè và người lạ",
	"Trả lời những người chưa là bạn bè",
	"Chỉ trả lời cho một số bạn bè được lựa chọn",
	"Trả lời cho tất cả bạn bè, trừ một số người",
}

type autoReplyRecord struct {
	Req     zalo.AutoReplyReq `json:"req"`
	CanEdit bool              `json:"canEdit"`
}

type autoReplySnapshot struct {
	Owner    model.ID          `json:"owner"`
	Version  int               `json:"version"`
	SyncedAt int64             `json:"syncedAt"`
	Loaded   bool              `json:"loaded"`
	Rules    []autoReplyRecord `json:"rules"`
}

var autoReplyCache struct {
	mu   sync.Mutex
	snap autoReplySnapshot
}

func resetAutoReplyCache() {
	autoReplyCache.mu.Lock()
	autoReplyCache.snap = autoReplySnapshot{}
	autoReplyCache.mu.Unlock()
}

func cloneAutoReplyReq(a zalo.AutoReplyReq) zalo.AutoReplyReq {
	out := a
	out.UIDs = slices.Clone(a.UIDs)
	out.Recurrence = slices.Clone(a.Recurrence)
	return out
}

func cloneAutoReplyRecords(list []autoReplyRecord) []autoReplyRecord {
	if len(list) == 0 {
		return nil
	}
	out := make([]autoReplyRecord, len(list))
	for i, rec := range list {
		out[i] = autoReplyRecord{
			Req:     cloneAutoReplyReq(rec.Req),
			CanEdit: rec.CanEdit,
		}
	}
	return out
}

func loadAutoReplyArchive(a *archive, owner model.ID) (autoReplySnapshot, error) {
	if a == nil || owner.IsEmpty() {
		return autoReplySnapshot{}, nil
	}
	var data []byte
	err := a.db.QueryRow("SELECT v FROM preferences WHERE k=?", autoReplyPrefKey).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return autoReplySnapshot{}, nil
	}
	if err != nil {
		return autoReplySnapshot{}, err
	}
	plain, err := a.aead.Open(nil, nil, data, []byte(autoReplyPrefKey))
	if err != nil {
		return autoReplySnapshot{}, err
	}
	defer clear(plain)
	var snap autoReplySnapshot
	if err := json.Unmarshal(plain, &snap); err != nil {
		return autoReplySnapshot{}, err
	}
	if snap.Owner != "" && snap.Owner != owner {
		return autoReplySnapshot{}, nil
	}
	snap.Owner = owner
	return snap, nil
}

func saveAutoReplyArchive(a *archive, snap autoReplySnapshot) error {
	if a == nil || snap.Owner.IsEmpty() {
		return nil
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	defer clear(raw)
	_, err = a.db.Exec(
		"INSERT OR REPLACE INTO preferences(k,v) VALUES(?,?)",
		autoReplyPrefKey,
		a.aead.Seal(nil, nil, raw, []byte(autoReplyPrefKey)),
	)
	return err
}

func currentAutoReplyOwner() model.ID {
	if online != nil && online.c != nil {
		return online.c.SelfID()
	}
	return ""
}

func loadCachedAutoReplies() (autoReplySnapshot, bool) {
	owner := currentAutoReplyOwner()
	if owner.IsEmpty() {
		return autoReplySnapshot{}, false
	}
	autoReplyCache.mu.Lock()
	if autoReplyCache.snap.Loaded && autoReplyCache.snap.Owner == owner {
		snap := autoReplyCache.snap
		snap.Rules = cloneAutoReplyRecords(snap.Rules)
		autoReplyCache.mu.Unlock()
		return snap, true
	}
	if autoReplyCache.snap.Owner != "" && autoReplyCache.snap.Owner != owner {
		autoReplyCache.snap = autoReplySnapshot{}
	}
	autoReplyCache.mu.Unlock()

	if online == nil || online.archive == nil {
		return autoReplySnapshot{}, false
	}
	snap, err := loadAutoReplyArchive(online.archive, owner)
	if err != nil || !snap.Loaded {
		return autoReplySnapshot{}, false
	}
	autoReplyCache.mu.Lock()
	autoReplyCache.snap = autoReplySnapshot{
		Owner:    owner,
		Version:  snap.Version,
		SyncedAt: snap.SyncedAt,
		Loaded:   true,
		Rules:    cloneAutoReplyRecords(snap.Rules),
	}
	autoReplyCache.mu.Unlock()
	return snap, true
}

func storeCachedAutoReplies(owner model.ID, version int, rules []autoReplyRecord) {
	if owner.IsEmpty() {
		return
	}
	snap := autoReplySnapshot{
		Owner:    owner,
		Version:  version,
		SyncedAt: time.Now().UnixMilli(),
		Loaded:   true,
		Rules:    cloneAutoReplyRecords(rules),
	}
	autoReplyCache.mu.Lock()
	autoReplyCache.snap = autoReplySnapshot{
		Owner:    snap.Owner,
		Version:  snap.Version,
		SyncedAt: snap.SyncedAt,
		Loaded:   true,
		Rules:    cloneAutoReplyRecords(snap.Rules),
	}
	autoReplyCache.mu.Unlock()
	if online != nil && online.archive != nil {
		_ = saveAutoReplyArchive(online.archive, snap)
	}
}

func updateCachedAutoReplyRule(owner model.ID, updated zalo.AutoReplyReq, deleted bool) {
	if owner.IsEmpty() || updated.ID <= 0 {
		return
	}
	autoReplyCache.mu.Lock()
	if !autoReplyCache.snap.Loaded || autoReplyCache.snap.Owner != owner {
		autoReplyCache.mu.Unlock()
		return
	}
	rules := cloneAutoReplyRecords(autoReplyCache.snap.Rules)
	ver := autoReplyCache.snap.Version
	autoReplyCache.mu.Unlock()
	if deleted {
		rules = slices.DeleteFunc(rules, func(r autoReplyRecord) bool { return r.Req.ID == updated.ID })
	} else {
		found := false
		for i := range rules {
			if rules[i].Req.ID == updated.ID {
				rules[i].Req = cloneAutoReplyReq(updated)
				found = true
				break
			}
		}
		if !found {
			rules = append(rules, autoReplyRecord{Req: cloneAutoReplyReq(updated), CanEdit: true})
		}
	}
	storeCachedAutoReplies(owner, ver, rules)
}

func isBusinessPermissionError(err error) bool {
	if err == nil {
		return false
	}
	var apiErr *zalo.APIError
	if errors.As(err, &apiErr) {
		switch apiErr.ErrorCode {
		case 401, 403, 825, -403, -401, 2001, 2002, 2003, 12031:
			return true
		}
		msg := strings.ToLower(apiErr.Message)
		for _, kw := range []string{"permission", "forbidden", "business", "upgrade", "not allowed", "not support", "unauthorized", "access denied", "not register", "not enable", "chưa đăng ký", "không có quyền"} {
			if strings.Contains(msg, kw) {
				return true
			}
		}
	}
	msg := strings.ToLower(err.Error())
	for _, kw := range []string{"permission denied", "forbidden", "business account", "not allowed", "access denied"} {
		if strings.Contains(msg, kw) {
			return true
		}
	}
	return false
}

func businessErrorMessage(err error, fallback string) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, context.Canceled) {
		return "Đã hủy thao tác."
	}
	if errors.Is(err, zalo.ErrSessionExpired) || errors.Is(err, zalo.ErrNotAuthenticated) {
		return "Phiên đăng nhập đã hết hạn. Vui lòng đăng nhập lại."
	}
	if errors.Is(err, zalo.ErrRateLimited) {
		return "Thao tác quá nhanh, vui lòng thử lại sau ít phút."
	}
	var apiErr *zalo.APIError
	if errors.As(err, &apiErr) {
		msg := strings.ToLower(apiErr.Message)
		if strings.Contains(msg, "max active") || strings.Contains(msg, "active rule") {
			return "Đã đạt số lượng trả lời tự động hoạt động tối đa."
		}
		if strings.Contains(msg, "max rule") || strings.Contains(msg, "limit") && strings.Contains(msg, "rule") {
			return "Đã đạt số lượng trả lời tự động tối đa."
		}
		if strings.Contains(msg, "min") && strings.Contains(msg, "catalog") {
			return "Không thể xóa. Vui lòng giữ lại ít nhất 1 danh mục."
		}
		if strings.Contains(msg, "limit") && strings.Contains(msg, "catalog") {
			return "Đã đạt giới hạn số lượng danh mục. Vui lòng xóa bớt và thử lại."
		}
		if strings.Contains(msg, "limit") && strings.Contains(msg, "product") {
			return "Đã đạt giới hạn số lượng sản phẩm. Vui lòng xóa bớt và thử lại."
		}
		if apiErr.ErrorCode == 825 {
			return "Tính năng hiện đang không khả dụng hoặc yêu cầu tài khoản Zalo Business."
		}
		if isBusinessPermissionError(err) {
			return "Tài khoản chưa có quyền sử dụng dịch vụ này (yêu cầu Zalo Business)."
		}
		if apiErr.Message != "" {
			return fmt.Sprintf("Lỗi dịch vụ (%d): %s", apiErr.ErrorCode, apiErr.Message)
		}
		return fmt.Sprintf("Dịch vụ trả về mã lỗi %d. Vui lòng thử lại.", apiErr.ErrorCode)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "Không có kết nối, vui lòng thử lại."
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return "Không có kết nối, vui lòng thử lại."
	}
	low := strings.ToLower(err.Error())
	for _, kw := range []string{"no such host", "connection refused", "network", "timeout", "eof", "reset by peer", "dial tcp", "tls:"} {
		if strings.Contains(low, kw) {
			return "Không có kết nối, vui lòng thử lại."
		}
	}
	if fallback != "" {
		return fallback
	}
	return "Chưa xác nhận được kết quả. Kiểm tra trước khi thử lại."
}

func businessWriteAction(d *deskSheet, title, detail, okNotice, errFallback string, act func(context.Context, *zalo.Client) error, after func()) {
	confirm(title, detail, func() {
		if sheet != d {
			return
		}
		d.async(true, func(ctx context.Context, c *zalo.Client) (func(), error) {
			if err := act(ctx, c); err != nil {
				msg := businessErrorMessage(err, errFallback)
				return func() { d.status = msg }, nil
			}
			return func() {
				dismissSheet()
				if okNotice != "" {
					notice(okNotice)
				} else {
					notice("Đã cập nhật")
				}
				if after != nil {
					after()
				}
			}, nil
		})
	})
}

func newDefaultAutoReply(now time.Time) zalo.AutoReplyReq {
	start := now.Truncate(time.Minute).Add(10 * time.Minute)
	return zalo.AutoReplyReq{
		Enable:     false,
		StartTime:  start.UnixMilli(),
		EndTime:    start.Add(50 * time.Minute).UnixMilli(),
		Scope:      0,
		Recurrence: []string{dailyReply},
	}
}

func parseRecurrenceField(raw json.RawMessage) ([]string, bool) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return []string{dailyReply}, true
	}
	decoded := decodeObject(raw)
	var list []string
	if json.Unmarshal(decoded, &list) == nil {
		clean := make([]string, 0, len(list))
		for _, item := range list {
			item = strings.TrimSpace(item)
			if item != "" {
				clean = append(clean, item)
			}
		}
		if len(clean) == 0 {
			return []string{dailyReply}, true
		}
		return clean, true
	}
	var single string
	if json.Unmarshal(raw, &single) == nil {
		single = strings.TrimSpace(single)
		if single != "" && strings.HasPrefix(strings.ToUpper(single), "RRULE:") {
			return []string{single}, true
		}
	}
	return nil, false
}

func parseAutoReplyList(raw json.RawMessage) (version int, records []autoReplyRecord, ok bool) {
	decoded := decodeObject(raw)
	if len(decoded) == 0 {
		return 0, nil, false
	}
	root := boardObject(decoded)
	if root != nil {
		version = int(boardNumber(root, "version", 0))
	}
	var arr []json.RawMessage
	recognized := false
	if json.Unmarshal(decoded, &arr) == nil {
		recognized = true
	} else if root != nil {
		for _, key := range []string{"item", "rules", "autoReplies", "autoReplyList", "items", "list", "replies"} {
			if v, exists := root[key]; exists {
				if strings.TrimSpace(string(v)) == "null" {
					recognized = true
					break
				}
				if json.Unmarshal(decodeObject(v), &arr) == nil {
					recognized = true
					break
				}
			}
		}
	}
	if !recognized {
		return 0, nil, false
	}
	list := objects(raw, "item", "rules", "autoReplies", "autoReplyList", "items", "list", "replies")
	for _, r := range list {
		a := zalo.AutoReplyReq{
			ID:        int(boardNumber(r, "id", 0)),
			Content:   field(r, "content"),
			Scope:     int(boardNumber(r, "scope", -1)),
			Enable:    cloudFlag(r["enable"]),
			StartTime: boardNumber(r, "startTime", -1),
			EndTime:   boardNumber(r, "endTime", -1),
		}
		if a.ID <= 0 || a.Content == "" {
			continue
		}
		rec, recOK := parseRecurrenceField(r["recurrence"])
		a.Recurrence = rec
		canEdit := recOK && len(a.Recurrence) > 0 && a.Scope >= 0 && a.Scope < len(replyScopes) && a.StartTime >= 0 && a.EndTime >= 0
		if rawUIDs := strings.TrimSpace(string(r["uids"])); rawUIDs != "" && rawUIDs != "null" {
			if json.Unmarshal(decodeObject(r["uids"]), &a.UIDs) != nil {
				canEdit = false
			}
		}
		if a.Scope == 2 && len(a.UIDs) == 0 {
			canEdit = false
		}
		for _, id := range a.UIDs {
			if !validID(id) {
				canEdit = false
			}
		}
		records = append(records, autoReplyRecord{Req: a, CanEdit: canEdit})
	}
	return version, records, true
}

func isDailyRecurrence(rec []string) bool {
	return len(rec) == 0 || slices.Equal(rec, []string{dailyReply})
}

func isAllDayReply(a zalo.AutoReplyReq) bool {
	diff := a.EndTime - a.StartTime
	if diff < 0 {
		diff = -diff
	}
	if diff >= 24*time.Hour.Milliseconds() || diff < 1000 {
		return true
	}
	start, end := time.UnixMilli(a.StartTime).Local(), time.UnixMilli(a.EndTime).Local()
	return start.Hour() == end.Hour() && start.Minute() == end.Minute()
}

func isOvernightReply(a zalo.AutoReplyReq) bool {
	if isAllDayReply(a) {
		return false
	}
	start, end := time.UnixMilli(a.StartTime).Local(), time.UnixMilli(a.EndTime).Local()
	startMin := start.Hour()*60 + start.Minute()
	endMin := end.Hour()*60 + end.Minute()
	return startMin > endMin
}

func replyHours(a zalo.AutoReplyReq) string {
	return replyHoursIn(a, time.Local)
}

func replyHoursIn(a zalo.AutoReplyReq, loc *time.Location) string {
	if loc == nil {
		loc = time.Local
	}
	diff := a.EndTime - a.StartTime
	if diff < 0 {
		diff = -diff
	}
	start, end := time.UnixMilli(a.StartTime).In(loc), time.UnixMilli(a.EndTime).In(loc)
	if diff >= 24*time.Hour.Milliseconds() || diff < 1000 || (start.Hour() == end.Hour() && start.Minute() == end.Minute()) {
		return "Cả ngày"
	}
	text := start.Format("15:04") + " đến " + end.Format("15:04")
	if start.Hour()*60+start.Minute() > end.Hour()*60+end.Minute() {
		text += " (hôm sau)"
	}
	return text
}

func replyWindow(a *zalo.AutoReplyReq, start, end string) bool {
	return replyWindowAt(a, start, end, time.Now())
}

func replyWindowAt(a *zalo.AutoReplyReq, start, end string, now time.Time) bool {
	loc := now.Location()
	if loc == nil {
		loc = time.Local
	}
	t, e := time.ParseInLocation("15:04", strings.TrimSpace(start), loc)
	u, f := time.ParseInLocation("15:04", strings.TrimSpace(end), loc)
	if e != nil || f != nil {
		return false
	}
	// Match Zalo PC renewTsRange (compact-app-pc.pretty.js:136829-136847):
	// anchor on yesterday local midnight so RRULE:FREQ=DAILY takes effect
	// immediately across daytime, all-day, and overnight windows.
	base := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc).AddDate(0, 0, -1)
	from := time.Date(base.Year(), base.Month(), base.Day(), t.Hour(), t.Minute(), 0, 0, loc)
	to := time.Date(base.Year(), base.Month(), base.Day(), u.Hour(), u.Minute(), 0, 0, loc)
	if !to.After(from) {
		to = to.AddDate(0, 0, 1)
	}
	a.StartTime, a.EndTime = from.UnixMilli(), to.UnixMilli()
	return true
}

func validateAutoReply(a *zalo.AutoReplyReq) string {
	a.Content = strings.TrimSpace(a.Content)
	if a.Content == "" {
		return "Nội dung không được để trống."
	}
	if utf8.RuneCountInString(a.Content) > autoReplyMaxContent {
		return "Nhập từ 1 đến 2.000 ký tự"
	}
	if a.Scope < 0 || a.Scope >= len(replyScopes) {
		return "Đối tượng nhận tin không hợp lệ"
	}
	if a.Scope < 2 {
		a.UIDs = nil
	} else {
		if a.Scope == 2 && len(a.UIDs) == 0 {
			return "Chọn ít nhất một người nhận"
		}
		if len(a.UIDs) > autoReplyMaxUIDs {
			return "Chọn tối đa 50 người"
		}
		for _, id := range a.UIDs {
			if !validID(id) {
				return "Danh sách người nhận không hợp lệ"
			}
		}
	}
	if len(a.Recurrence) == 0 {
		a.Recurrence = []string{dailyReply}
	}
	return ""
}

func autoReplyRecurrenceLabel(rec []string) string {
	if isDailyRecurrence(rec) {
		return "Hàng ngày"
	}
	return "Lịch có sẵn · " + strings.Join(rec, ", ")
}

func populateAutoReplyRows(d *deskSheet, records []autoReplyRecord, synced bool) {
	if len(d.rows) > 1 {
		d.rows = d.rows[:1]
	}
	if synced {
		d.title = fmt.Sprintf("Danh sách trả lời tự động (%d)", len(records))
	}
	if len(records) == 0 {
		if synced {
			d.add("outline-info", "Chưa có tin trả lời tự động nào.", "Nhấn Tạo mới để tạo tin trả lời tự động.", nil)
		}
		return
	}
	for _, rec := range records {
		rec := rec
		a := cloneAutoReplyReq(rec.Req)
		badge := "Đang tắt"
		if a.Enable {
			badge = "Đang bật"
		}
		status := badge
		if rec.CanEdit {
			status += " · " + replyHours(a) + " · " + replyScopes[a.Scope]
			if !isDailyRecurrence(a.Recurrence) {
				status += " · Lịch nâng cao"
			}
		}
		d.add("chatbar-quick-reply", a.Content, status, func() {
			if rec.CanEdit {
				editReply(a)
				return
			}
			x := newSheet("Tin nhắn trả lời tự động", autoReplies)
			x.add("outline-search", "Xem nội dung", "Không thể chỉnh sửa lịch chưa nhận diện", func() { confirm("Nội dung tin", a.Content, nil) })
			deleteReply(x, a)
		})
		d.rows[len(d.rows)-1].badge = badge
	}
}

func autoReplies() {
	d := newSheet("Tin nhắn trả lời tự động", nil)
	d.add("outline-add-list", "Tạo mới tin trả lời tự động", "Mặc định tắt cho đến khi bạn bật và lưu", func() {
		editReply(newDefaultAutoReply(time.Now()))
	})
	if cached, ok := loadCachedAutoReplies(); ok {
		populateAutoReplyRows(d, cached.Rules, true)
	}
	d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
		raw, err := c.AutoReply.List(ctx, 0)
		if err != nil {
			msg := businessErrorMessage(err, "Không tải được danh sách trả lời tự động.")
			return func() {
				if d != sheet {
					return
				}
				d.status = msg
			}, nil
		}
		version, records, parsed := parseAutoReplyList(raw)
		if !parsed {
			return func() {
				if d != sheet {
					return
				}
				d.status = "Dữ liệu trả lời tự động không đúng định dạng."
			}, nil
		}
		owner := c.SelfID()
		return func() {
			storeCachedAutoReplies(owner, version, records)
			if d != sheet {
				return
			}
			d.status = ""
			populateAutoReplyRows(d, records, true)
		}, nil
	})
}

func toggleAutoReply(d *deskSheet, a zalo.AutoReplyReq) {
	updated := cloneAutoReplyReq(a)
	updated.Enable = !updated.Enable
	title := "Bật trả lời tự động"
	okMsg := "Đã bật tin trả lời tự động"
	detail := updated.Content + "\n" + replyHours(updated) + " · " + autoReplyRecurrenceLabel(updated.Recurrence) + "\nZalo sẽ tự gửi tin cho đối tượng đã chọn trong khung giờ này."
	if !updated.Enable {
		title = "Tắt trả lời tự động"
		okMsg = "Đã tắt tin trả lời tự động"
		detail = updated.Content
	}
	businessWriteAction(d, title, detail, okMsg, "Không cập nhật được trạng thái trả lời tự động.", func(ctx context.Context, c *zalo.Client) error {
		if _, err := c.AutoReply.Update(ctx, updated); err != nil {
			return err
		}
		updateCachedAutoReplyRule(c.SelfID(), updated, false)
		return nil
	}, autoReplies)
}

func deleteReply(d *deskSheet, a zalo.AutoReplyReq) {
	d.remove("Xóa tin trả lời tự động", func() {
		businessWriteAction(d, "Xóa tin trả lời tự động", a.Content, "Đã xóa tin trả lời tự động", "Không xóa được tin trả lời tự động.", func(ctx context.Context, c *zalo.Client) error {
			if _, e := c.AutoReply.Delete(ctx, a.ID); e != nil {
				return e
			}
			updateCachedAutoReplyRule(c.SelfID(), a, true)
			return nil
		}, autoReplies)
	})
}

func replyAudience(a zalo.AutoReplyReq) {
	a = cloneAutoReplyReq(a)
	d := newSheet("Gửi trả lời khi nhận được tin nhắn từ", func() { editReply(a) })
	for k, label := range replyScopes {
		k, label := k, label
		d.addRadio(label, replyScopeDescriptions[k], k == a.Scope, func() {
			if k < 2 {
				a.Scope = k
				a.UIDs = nil
				editReply(a)
				return
			}
			var list []personChoice
			if groups != nil {
				var selfID model.ID
				if online != nil && online.c != nil {
					selfID = online.c.SelfID()
				}
				for j, r := range groups.rows {
					if !r.Direct || !r.Friend || r.Left {
						continue
					}
					id := model.ID(strings.TrimPrefix(r.ID.String(), "u"))
					if validID(id) && id != selfID {
						name := id.String()
						if j < len(people) && people[j].name != "" {
							name = people[j].name
						}
						list = append(list, personChoice{id: id, name: name})
					}
				}
			}
			for _, id := range a.UIDs {
				list = append(list, personChoice{id: id, name: "Liên hệ " + id.String(), role: "Đã có trong danh sách"})
			}
			if k == 3 && len(list) == 0 {
				a.Scope = k
				a.UIDs = nil
				editReply(a)
				return
			}
			chooseMany(label, list, a.UIDs, func() { replyAudience(a) }, func(chosen []personChoice) {
				if len(chosen) > autoReplyMaxUIDs {
					sheet.status = "Chọn tối đa 50 người"
					return
				}
				a.Scope = k
				a.UIDs, _ = selectionSummary(chosen)
				editReply(a)
			})
		})
	}
	if a.Scope == 3 && len(a.UIDs) > 0 {
		d.add("outline-trash", "Xóa danh sách ngoại trừ (gửi mọi bạn bè)", "", func() {
			a.UIDs = nil
			editReply(a)
		})
	}
}

func editReply(a zalo.AutoReplyReq) {
	a = cloneAutoReplyReq(a)
	title := "Tạo mới tin trả lời tự động"
	okLabel := "Tạo"
	if a.ID > 0 {
		title = "Chỉnh sửa tin trả lời tự động"
		okLabel = "Lưu"
	}
	d := newSheet(title, autoReplies)
	again := func() { editReply(a) }
	state := "Đang tắt"
	if a.Enable {
		state = "Đang bật"
	}
	if a.ID > 0 {
		quickLabel := "Bật trả lời tự động ngay"
		if a.Enable {
			quickLabel = "Tắt trả lời tự động ngay"
		}
		d.addToggle("outline-settings", quickLabel, state+" · Giữ nguyên nội dung và lịch hiện tại", a.Enable, func() { toggleAutoReply(d, a) })
	}
	d.addToggle("outline-settings", "Tự động trả lời", state, a.Enable, func() { a.Enable = !a.Enable; again() })
	d.add("edit-name", "Nội dung tin", a.Content, func() {
		form("Nội dung tin", "Nhập nội dung tin nhắn", a.Content, "Xong", again, func(text string) {
			trimmed := strings.TrimSpace(text)
			if trimmed == "" || utf8.RuneCountInString(trimmed) > autoReplyMaxContent {
				sheet.status = "Nhập từ 1 đến 2.000 ký tự"
				return
			}
			a.Content = trimmed
			again()
		})
	})
	audience := replyScopes[a.Scope]
	if a.Scope >= 2 {
		audience += fmt.Sprintf(" · %d người", len(a.UIDs))
	}
	d.add("tab-contact", "Đối tượng nhận tin", audience, func() { replyAudience(a) })
	recurrence := autoReplyRecurrenceLabel(a.Recurrence)
	d.add("outline-clock", replyHours(a), recurrence, func() {
		x := newSheet("Chọn thời gian gửi trả lời", again)
		if !isDailyRecurrence(a.Recurrence) {
			x.add("outline-calendar", "Giữ lịch hiện tại", recurrence, again)
			x.add("outline-clock", "Đổi khung giờ (giữ lịch có sẵn)", replyHours(a), func() {
				form("Giờ bắt đầu", "Ví dụ 22:00", time.UnixMilli(a.StartTime).Local().Format("15:04"), "Tiếp tục", again, func(from string) {
					if _, e := time.Parse("15:04", strings.TrimSpace(from)); e != nil {
						sheet.status = "Nhập giờ theo dạng 22:00"
						return
					}
					form("Giờ kết thúc", "Ví dụ 07:00", time.UnixMilli(a.EndTime).Local().Format("15:04"), "Xong", again, func(to string) {
						if !replyWindow(&a, from, to) {
							sheet.status = "Nhập giờ theo dạng 07:00"
							return
						}
						again()
					})
				})
			})
		}
		for _, v := range []struct{ title, from, to string }{
			{"Cả ngày", "00:00", "00:00"},
			{"12:00 đến 13:30", "12:00", "13:30"},
			{"18:00 đến 07:30 (hôm sau)", "18:00", "07:30"},
			{"Tùy chọn", "", ""},
		} {
			v := v
			set := func(from, to string) {
				if !replyWindow(&a, from, to) {
					sheet.status = "Nhập giờ theo dạng 18:00"
					return
				}
				a.Recurrence = []string{dailyReply}
				again()
			}
			detail := "Hàng ngày"
			if v.from != "" {
				detail += " · " + v.from + " – " + v.to
			}
			x.add("outline-clock", v.title, detail, func() {
				if v.from != "" {
					set(v.from, v.to)
					return
				}
				form("Bắt đầu hàng ngày", "Ví dụ 22:00", time.UnixMilli(a.StartTime).Local().Format("15:04"), "Tiếp tục", again, func(from string) {
					if _, e := time.Parse("15:04", strings.TrimSpace(from)); e != nil {
						sheet.status = "Ví dụ 22:00"
						return
					}
					form("Kết thúc hàng ngày", "Ví dụ 07:00", time.UnixMilli(a.EndTime).Local().Format("15:04"), "Xong", again, func(to string) { set(from, to) })
				})
			})
		}
	})
	d.add("outline-search", "Xem trước", a.Content, func() { confirm("Nội dung tin", a.Content, nil) })
	if a.ID > 0 {
		deleteReply(d, a)
	}
	d.ok = okLabel
	d.accept = func(string) {
		req := cloneAutoReplyReq(a)
		if errMsg := validateAutoReply(&req); errMsg != "" {
			d.status = errMsg
			return
		}
		detail := state + " · " + audience + "\n" + replyHours(req) + " · " + autoReplyRecurrenceLabel(req.Recurrence)
		if req.Enable {
			detail += "\nZalo sẽ tự gửi tin cho đối tượng đã chọn trong khung giờ này."
		}
		detail += "\n\n" + req.Content
		okNotice := "Tạo tin nhắn thành công"
		if req.ID > 0 {
			okNotice = "Chỉnh sửa tin nhắn thành công"
		}
		businessWriteAction(d, title, detail, okNotice, "Không lưu được tin trả lời tự động.", func(ctx context.Context, c *zalo.Client) error {
			if req.ID == 0 {
				_, e := c.AutoReply.Create(ctx, req)
				return e
			}
			if _, e := c.AutoReply.Update(ctx, req); e != nil {
				return e
			}
			updateCachedAutoReplyRule(c.SelfID(), req, false)
			return nil
		}, autoReplies)
	}
}
