package desktop

import (
	"context"
	"crypto/md5"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"net"
	"slices"
	"strings"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
)

const (
	hiddenKey             = "hidden-chats/v1"
	hiddenPINLength       = 4
	hiddenUnlockDuration  = 3 * time.Minute
	hiddenLockoutDuration = 30 * time.Second
	hiddenMaxFailures     = 5
	hiddenRefreshInterval = 15 * time.Minute
	hiddenRetryInterval   = 15 * time.Second
)

// hiddenNow is overridden in tests for deterministic 3-minute expiry and lockout checks.
var hiddenNow = time.Now

type hiddenPhase uint8

const (
	hiddenUnloaded hiddenPhase = iota
	hiddenLoading
	hiddenReady
	hiddenError
	hiddenOffline
)

func (p hiddenPhase) String() string {
	switch p {
	case hiddenUnloaded:
		return "unloaded"
	case hiddenLoading:
		return "loading"
	case hiddenReady:
		return "ready"
	case hiddenError:
		return "error"
	case hiddenOffline:
		return "offline"
	default:
		return "unknown"
	}
}

type hiddenSnapshot struct {
	PIN     string
	Threads map[model.ID]bool
}

type hiddenResult struct {
	snapshot   hiddenSnapshot
	err        error
	generation uint64
}

type hiddenState struct {
	snapshot                   hiddenSnapshot
	pending                    <-chan hiddenResult
	ready, failed              bool
	phase                      hiddenPhase
	lastErr                    error
	errReason                  string
	refreshOffline             bool
	next, unlockedUntil, retry time.Time
	failures                   int
	generation                 uint64
}

func validHiddenPINCode(pin string) bool {
	return len(pin) == hiddenPINLength && strings.Trim(pin, "0123456789") == ""
}

func validHiddenPINHash(hash string) bool {
	if hash == "" {
		return true
	}
	b, err := hex.DecodeString(hash)
	return err == nil && len(b) == md5.Size
}

func hashHiddenPIN(pin string) string {
	sum := md5.Sum([]byte(pin))
	return hex.EncodeToString(sum[:])
}

func hiddenConvID(threadID model.ID, isGroup bool) (model.ID, bool) {
	raw := strings.TrimSpace(threadID.String())
	if raw == "" {
		return "", false
	}
	if isGroup {
		if strings.HasPrefix(raw, "u") {
			return "", false
		}
		id := model.ID(model.ID(raw).StripGroupPrefix())
		if !validID(id) {
			return "", false
		}
		return id, true
	}
	if strings.HasPrefix(raw, "g") {
		return "", false
	}
	id := model.ID(strings.TrimPrefix(raw, "u"))
	if !validID(id) {
		return "", false
	}
	return model.ID("u" + id.String()), true
}

func hiddenIsGroup(v object) (bool, bool) {
	if g := boardNumber(v, "is_group", -1); g == 0 || g == 1 {
		return g == 1, true
	}
	var b bool
	if len(v["is_group"]) > 0 && json.Unmarshal(v["is_group"], &b) == nil {
		return b, true
	}
	return false, false
}

func isHiddenOfflineError(err error) bool {
	if err == nil {
		return false
	}
	if connectionDown.Load() {
		return true
	}
	if errors.Is(err, context.Canceled) {
		return false
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}
	msg := strings.ToLower(err.Error())
	for _, token := range []string{"offline", "no such host", "connection refused", "network is unreachable", "no route to host", "connection reset", "broken pipe", "dial tcp"} {
		if strings.Contains(msg, token) {
			return true
		}
	}
	return false
}

func hiddenErrorReason(err error) string {
	if err == nil {
		return ""
	}
	if isHiddenOfflineError(err) {
		return "Không có kết nối mạng"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "Quá thời gian phản hồi từ máy chủ"
	}
	switch err.Error() {
	case "missing hidden conversation list":
		return "Phản hồi danh sách hội thoại ẩn không hợp lệ"
	case "invalid hidden PIN":
		return "Mã PIN hội thoại ẩn từ máy chủ không hợp lệ"
	case "invalid hidden identity":
		return "Dữ liệu hội thoại ẩn không hợp lệ"
	case "hidden PIN changed":
		return "Mã PIN ẩn hội thoại đã thay đổi trên thiết bị khác"
	default:
		return "Không thể đồng bộ từ tài khoản Zalo"
	}
}

func (h *hiddenState) state() hiddenPhase {
	if h == nil {
		return hiddenUnloaded
	}
	if h.phase != hiddenUnloaded {
		return h.phase
	}
	// Preserve compatibility with struct literals such as knownHiddenState(){ready: true}.
	if h.ready {
		return hiddenReady
	}
	if h.pending != nil {
		return hiddenLoading
	}
	if h.failed {
		return hiddenError
	}
	return hiddenUnloaded
}

func (h *hiddenState) unlocked(now time.Time) bool {
	if h == nil || h.state() != hiddenReady || screenLock.open() {
		return false
	}
	return !h.unlockedUntil.IsZero() && now.Before(h.unlockedUntil)
}

func (h *hiddenState) hasPIN() bool {
	return h != nil && h.state() == hiddenReady && h.snapshot.PIN != "" && validHiddenPINHash(h.snapshot.PIN)
}

func (h *hiddenState) statusMessage() string {
	if h == nil {
		return "Chưa tải trạng thái hội thoại ẩn"
	}
	switch h.state() {
	case hiddenUnloaded:
		return "Chưa tải trạng thái hội thoại ẩn"
	case hiddenLoading:
		return "Đang tải trạng thái hội thoại ẩn…"
	case hiddenOffline:
		return "Đang ngoại tuyến — chưa tải được danh sách hội thoại ẩn"
	case hiddenError:
		if h.errReason != "" {
			return "Chưa tải được hội thoại ẩn: " + h.errReason
		}
		return "Chưa tải được trạng thái hội thoại ẩn"
	case hiddenReady:
		if h.failed && h.refreshOffline {
			return "Đang ngoại tuyến · Đang dùng danh sách hội thoại ẩn đã lưu"
		}
		if h.failed {
			if h.errReason != "" {
				return "Chưa đồng bộ mới nhất (" + h.errReason + ") · Dùng danh sách đã lưu"
			}
			return "Chưa đồng bộ mới nhất · Đang dùng danh sách hội thoại ẩn đã lưu"
		}
		return ""
	default:
		return "Chưa tải trạng thái hội thoại ẩn"
	}
}

func (h *hiddenState) relock() bool {
	if h == nil {
		return false
	}
	wasUnlocked := !h.unlockedUntil.IsZero()
	h.unlockedUntil = time.Time{}
	if sheet != nil && sheet.hidden && !sheet.write {
		dismissSheet()
	}
	closeHiddenViews()
	return wasUnlocked
}

func (h *hiddenState) verifyPIN(pin string, now time.Time) (bool, string) {
	if h == nil || h.state() != hiddenReady {
		return false, h.statusMessage()
	}
	if screenLock.open() {
		return false, "Mở khóa ứng dụng trước khi mở hội thoại ẩn"
	}
	if !h.retry.IsZero() && now.Before(h.retry) {
		return false, "Thử lại sau giây lát"
	}
	if !validHiddenPINCode(pin) {
		return false, "Nhập đúng 4 chữ số"
	}
	want, err := hex.DecodeString(h.snapshot.PIN)
	if err != nil || len(want) != md5.Size {
		return false, "Mã PIN ẩn hội thoại chưa sẵn sàng"
	}
	sum := md5.Sum([]byte(pin))
	if subtle.ConstantTimeCompare(sum[:], want) != 1 {
		h.failures++
		if h.failures >= hiddenMaxFailures {
			h.retry = now.Add(hiddenLockoutDuration)
			return false, "Thử lại sau 30 giây"
		}
		return false, "Mã PIN không đúng"
	}
	h.failures, h.retry = 0, time.Time{}
	h.unlockedUntil = now.Add(hiddenUnlockDuration)
	return true, ""
}

func decodeHiddenSnapshot(raw json.RawMessage) (hiddenSnapshot, error) {
	row := boardObject(decodeObject(raw))
	pin := strings.TrimSpace(field(row, "pin"))
	var threads []object
	if row == nil || json.Unmarshal(decodeObject(row["threads"]), &threads) != nil || threads == nil {
		return hiddenSnapshot{}, errors.New("missing hidden conversation list")
	}
	if !validHiddenPINHash(pin) {
		return hiddenSnapshot{}, errors.New("invalid hidden PIN")
	}
	pin = strings.ToLower(pin)
	result := hiddenSnapshot{PIN: pin, Threads: make(map[model.ID]bool, len(threads))}
	for _, v := range threads {
		isGroup, ok := hiddenIsGroup(v)
		if !ok {
			return hiddenSnapshot{}, errors.New("invalid hidden identity")
		}
		id, ok := hiddenConvID(model.ID(field(v, "thread_id")), isGroup)
		if !ok {
			return hiddenSnapshot{}, errors.New("invalid hidden identity")
		}
		result.Threads[id] = true
	}
	return result, nil
}

func readHidden(ctx context.Context, c *zalo.Client) (hiddenSnapshot, error) {
	if c == nil {
		return hiddenSnapshot{}, errors.New("offline")
	}
	raw, e := c.Conv.ListHidden(ctx)
	if e != nil {
		return hiddenSnapshot{}, e
	}
	return decodeHiddenSnapshot(raw)
}

func (n *network) initHidden() {
	if n == nil {
		return
	}
	h := &n.hidden
	if n.archive != nil {
		var v hiddenSnapshot
		if n.archive.readSetting(hiddenKey, &v) == nil && v.Threads != nil && validHiddenPINHash(v.PIN) {
			v.PIN = strings.ToLower(v.PIN)
			h.snapshot = v
			h.ready = true
			h.phase = hiddenReady
			h.failed = false
			h.refreshOffline = false
			h.lastErr = nil
			h.errReason = ""
		}
	}
	n.refreshHidden()
}

func (n *network) refreshHidden() {
	if n == nil {
		return
	}
	h := &n.hidden
	if h.pending != nil {
		return
	}
	if n.c == nil || n.wg == nil || connectionDown.Load() {
		if !h.ready {
			h.phase = hiddenOffline
			h.failed = true
			h.lastErr = errors.New("offline")
			h.errReason = "Không có kết nối mạng"
		} else {
			h.phase = hiddenReady
			h.refreshOffline = true
		}
		return
	}
	if !h.ready {
		h.phase = hiddenLoading
		h.failed = false
		h.lastErr = nil
		h.errReason = ""
	} else {
		h.phase = hiddenReady
		h.refreshOffline = false
	}
	result := make(chan hiddenResult, 1)
	h.pending = result
	generation := h.generation
	baseCtx := n.ctx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	n.wg.Go(func() {
		ctx, stop := context.WithTimeout(baseCtx, 15*time.Second)
		defer stop()
		v, e := readHidden(ctx, n.c)
		result <- hiddenResult{v, e, generation}
		wakeUI()
	})
}

func (n *network) pollHidden(now time.Time) bool {
	if n == nil {
		return false
	}
	h := &n.hidden
	changed := false
	if !h.unlockedUntil.IsZero() && (screenLock.open() || !now.Before(h.unlockedUntil)) {
		if h.relock() {
			changed = true
		}
	}
	if h.pending == nil {
		if connectionDown.Load() {
			if !h.ready && h.state() != hiddenOffline {
				h.phase = hiddenOffline
				h.failed = true
				h.lastErr = errors.New("offline")
				h.errReason = "Không có kết nối mạng"
				changed = true
			}
		} else if n.c != nil && n.wg != nil {
			if h.state() == hiddenOffline {
				h.next = now.Add(hiddenRefreshInterval)
				n.refreshHidden()
				changed = true
			} else if !now.Before(h.next) {
				h.next = now.Add(hiddenRefreshInterval)
				n.refreshHidden()
			}
		}
	}
	select {
	case r := <-h.pending:
		h.pending = nil
		if r.generation != h.generation {
			if !h.ready {
				h.next = now
			} else {
				h.next = now.Add(hiddenRefreshInterval)
			}
			return changed
		}
		if r.err != nil {
			offline := isHiddenOfflineError(r.err)
			h.failed = true
			h.lastErr = r.err
			h.errReason = hiddenErrorReason(r.err)
			if h.ready {
				h.phase = hiddenReady
				h.refreshOffline = offline
				h.next = now.Add(hiddenRefreshInterval)
			} else {
				if offline {
					h.phase = hiddenOffline
				} else {
					h.phase = hiddenError
				}
				h.next = now.Add(hiddenRetryInterval)
			}
			return true
		}
		h.next = now.Add(hiddenRefreshInterval)
		if n.applyHiddenSnapshot(r.snapshot) {
			changed = true
		}
		return changed
	default:
		return changed
	}
}

func (n *network) applyHiddenSnapshot(v hiddenSnapshot) bool {
	if n == nil {
		return false
	}
	h := &n.hidden
	if v.Threads == nil {
		v.Threads = map[model.ID]bool{}
	}
	v.PIN = strings.ToLower(v.PIN)
	dataChanged := !h.ready || h.snapshot.PIN != v.PIN || !maps.Equal(h.snapshot.Threads, v.Threads)
	statusChanged := h.phase != hiddenReady || h.failed || h.refreshOffline || h.lastErr != nil || h.errReason != ""
	if !dataChanged && !statusChanged {
		return false
	}
	pinChanged := h.snapshot.PIN != v.PIN
	if pinChanged {
		h.unlockedUntil = time.Time{}
	}
	h.ready = true
	h.phase = hiddenReady
	h.failed = false
	h.refreshOffline = false
	h.lastErr = nil
	h.errReason = ""
	if !dataChanged {
		return true
	}
	h.snapshot = v
	if n.archive != nil {
		if e := n.archive.writeSetting(hiddenKey, v); e != nil {
			notice("Chưa lưu được danh sách hội thoại ẩn")
		}
	}
	if online == n {
		if pinChanged && sheet != nil && sheet.hidden && !sheet.write {
			dismissSheet()
		}
		if groups != nil {
			groups.filter()
			offset = 0
		}
		if selectedBlocked() {
			closeHiddenViews()
		}
	}
	return true
}

// applyHiddenControlEvent applies a cross-device hidden conversation update
// ("add_remove", "change_pin", or "reset") cleanly without stale races.
func (n *network) applyHiddenControlEvent(action string, add, remove []model.HiddenConv, newPIN string) bool {
	if n == nil {
		return false
	}
	h := &n.hidden
	if h.state() != hiddenReady {
		n.refreshHidden()
		return false
	}
	next := hiddenSnapshot{
		PIN:     h.snapshot.PIN,
		Threads: maps.Clone(h.snapshot.Threads),
	}
	if next.Threads == nil {
		next.Threads = map[model.ID]bool{}
	}
	switch action {
	case "add_remove":
		changed := false
		for _, item := range add {
			if id, ok := hiddenConvID(model.ID(item.ThreadID), item.IsGroup != 0); ok {
				if !next.Threads[id] {
					next.Threads[id] = true
					changed = true
				}
			}
		}
		for _, item := range remove {
			if id, ok := hiddenConvID(model.ID(item.ThreadID), item.IsGroup != 0); ok {
				if next.Threads[id] {
					delete(next.Threads, id)
					changed = true
				}
			}
		}
		if !changed {
			return false
		}
	case "change_pin":
		pin := strings.ToLower(strings.TrimSpace(newPIN))
		if pin == "" || !validHiddenPINHash(pin) {
			return false
		}
		next.PIN = pin
	case "reset":
		next = hiddenSnapshot{PIN: "", Threads: map[model.ID]bool{}}
		h.failures, h.retry = 0, time.Time{}
	default:
		return false
	}
	h.generation++
	n.applyHiddenSnapshot(next)
	return true
}

func applyHidden(v hiddenSnapshot) {
	if online == nil {
		return
	}
	online.applyHiddenSnapshot(v)
}

func hiddenChat(id model.ID) bool {
	if online == nil {
		return false
	}
	h := &online.hidden
	if h.state() != hiddenReady {
		return true
	}
	return h.snapshot.Threads[id]
}

func chatAccessAt(id model.ID, now time.Time) bool {
	if online == nil {
		return true
	}
	h := &online.hidden
	if h.state() != hiddenReady {
		return false
	}
	if !h.snapshot.Threads[id] {
		return true
	}
	return h.unlocked(now)
}

func chatAccess(id model.ID) bool {
	return chatAccessAt(id, hiddenNow())
}

func selectedBlocked() bool {
	return groups != nil && selected >= 0 && selected < len(groups.rows) && !chatAccess(groups.rows[selected].ID)
}

func closeHiddenViews() {
	if !selectedBlocked() {
		return
	}
	closeMenu()
	keepHiddenPrompt := sheet != nil && sheet.hidden && (sheet.secret || online != nil && online.hidden.state() != hiddenReady)
	if sheet != nil && !sheet.write && !keepHiddenPrompt {
		dismissSheet()
	}
	modalTitle, modalText = "", ""
	modalAction = nil
	closePhoto()
	closeCrop()
	infoOpen = false
	focus = ""
	if groups != nil {
		groups.selection = nil
	}
	hits = nil
}

func hiddenPIN(title string, back func(), apply func(string)) {
	d := form(title, "Mã PIN ẩn hội thoại (4 chữ số)", "", "Tiếp tục", back, nil)
	d.secret, d.hidden = true, true
	d.accept = func(pin string) {
		if !validHiddenPINCode(pin) {
			d.status = "Nhập đúng 4 chữ số"
			return
		}
		apply(pin)
	}
}

func retryHidden(back, next func()) {
	if online == nil {
		return
	}
	online.hidden.next = time.Time{}
	online.refreshHidden()
	if online.hidden.state() == hiddenReady {
		requireHiddenPIN(back, next)
		return
	}
	showHiddenUnavailableSheet(back, next)
}

func showHiddenUnavailableSheet(back, next func()) {
	if online == nil {
		return
	}
	h := &online.hidden
	d := newSheet("Hội thoại ẩn", back)
	d.hidden = true
	switch h.state() {
	case hiddenLoading:
		d.add("icon-outline-sync", "Đang tải danh sách hội thoại ẩn…", "Vui lòng chờ đồng bộ từ tài khoản Zalo", nil)
		d.status = ""
	case hiddenOffline:
		d.add("icon-outline-sync", "Thử tải lại", "Kiểm tra kết nối mạng rồi đồng bộ lại", func() { retryHidden(back, next) })
		d.status = h.statusMessage()
	case hiddenError:
		d.add("icon-outline-sync", "Thử lại", "Tải lại danh sách hội thoại ẩn từ tài khoản Zalo", func() { retryHidden(back, next) })
		d.status = h.statusMessage()
	default:
		d.add("icon-outline-sync", "Tải danh sách hội thoại ẩn", "Đồng bộ trạng thái hội thoại ẩn và mã PIN 4 chữ số", func() { retryHidden(back, next) })
		d.status = h.statusMessage()
	}
}

func requireHiddenPIN(back, next func()) {
	if online == nil || screenLock.open() {
		return
	}
	h := &online.hidden
	if h.state() != hiddenReady {
		showHiddenUnavailableSheet(back, next)
		return
	}
	if h.unlocked(hiddenNow()) || (h.snapshot.PIN == "" && len(h.snapshot.Threads) == 0) {
		next()
		return
	}
	if h.snapshot.PIN == "" {
		showHiddenUnavailableSheet(back, next)
		return
	}
	hiddenPIN("Mở hội thoại ẩn", back, func(pin string) {
		ok, msg := h.verifyPIN(pin, hiddenNow())
		if !ok {
			if sheet != nil {
				sheet.input = ""
				sheet.entry = draftEditor{}
				sheet.status = msg
			}
			return
		}
		dismissSheet()
		next()
	})
}

func hiddenThreadName(id model.ID) string {
	if groups != nil {
		for j, r := range groups.rows {
			if r.ID == id && j < len(people) && people[j].name != "" {
				return people[j].name
			}
		}
	}
	return "Hội thoại " + id.String()
}

func hiddenConversations() {
	if online == nil {
		return
	}
	requireHiddenPIN(directoryMenu, func() {
		d := newSheet("Hội thoại ẩn", directoryMenu)
		d.hidden = true
		d.hint, d.search, d.keepFirst = "Tìm theo tên", true, true
		d.add("icon-lock-24", "Đổi mã PIN", "Mã PIN 4 chữ số ẩn hội thoại trên tài khoản Zalo", changeHiddenPIN)
		if online.hidden.failed {
			d.status = online.hidden.statusMessage()
			d.add("icon-outline-sync", "Đồng bộ lại danh sách ẩn", "Thử tải mới nhất từ tài khoản Zalo", func() {
				online.hidden.next = time.Time{}
				online.refreshHidden()
				hiddenConversations()
			})
		}
		ids := make([]model.ID, 0, len(online.hidden.snapshot.Threads))
		for id := range online.hidden.snapshot.Threads {
			ids = append(ids, id)
		}
		slices.SortFunc(ids, func(a, b model.ID) int {
			if c := strings.Compare(strings.ToLower(hiddenThreadName(a)), strings.ToLower(hiddenThreadName(b))); c != 0 {
				return c
			}
			return strings.Compare(a.String(), b.String())
		})
		for _, id := range ids {
			name := hiddenThreadName(id)
			d.add("tab-msg-act", name, "", func() {
				if !chatAccess(id) {
					hiddenConversations()
					return
				}
				x := newSheet(name, hiddenConversations)
				x.hidden = true
				x.add("tab-msg-act", "Mở cuộc trò chuyện", "", func() {
					if !chatAccess(id) {
						hiddenConversations()
						return
					}
					dismissSheet()
					showConversation(id, name, 0, "")
				})
				x.add("icon-lock-24", "Bỏ ẩn cuộc trò chuyện", "Hiển thị lại trong danh sách", func() { changeHidden(x, id, name, false, hiddenConversations) })
			})
		}
		if len(ids) == 0 {
			d.add("outline-info", "Không có hội thoại ẩn", "", nil)
		}
		if online.hidden.snapshot.PIN != "" {
			d.remove("Xóa mã PIN ẩn hội thoại", func() { resetHiddenPIN(d, hiddenConversations) })
		}
	})
}

func changeHidden(d *deskSheet, id model.ID, name string, hide bool, back func()) {
	if online == nil {
		return
	}
	title := "Bỏ ẩn cuộc trò chuyện"
	if hide {
		title = "Ẩn cuộc trò chuyện"
	}
	expectedPIN := online.hidden.snapshot.PIN
	writeAction(d, title, name, func(ctx context.Context, c *zalo.Client) error {
		current, e := readHidden(ctx, c)
		if e != nil {
			return e
		}
		if expectedPIN != current.PIN {
			return errors.New("hidden PIN changed")
		}
		if hide && current.PIN == "" {
			return errors.New("hidden PIN not configured")
		}
		isGroup := !strings.HasPrefix(id.String(), "u")
		rawID := strings.TrimPrefix(id.String(), "u")
		if isGroup {
			rawID = model.ID(rawID).StripGroupPrefix()
		}
		v := model.HiddenConv{ThreadID: rawID, IsGroup: boolInt(isGroup)}
		var add, remove []model.HiddenConv
		if hide {
			add = []model.HiddenConv{v}
		} else {
			remove = []model.HiddenConv{v}
		}
		if _, e = c.Conv.AddRemoveHidden(ctx, add, remove); e != nil {
			return e
		}
		return nil
	}, func() {
		h := &online.hidden
		h.generation++
		v := hiddenSnapshot{PIN: h.snapshot.PIN, Threads: maps.Clone(h.snapshot.Threads)}
		if v.Threads == nil {
			v.Threads = map[model.ID]bool{}
		}
		if hide {
			v.Threads[id] = true
			h.unlockedUntil = time.Time{}
		} else {
			delete(v.Threads, id)
		}
		applyHidden(v)
		if hide && selectedBlocked() && groups != nil {
			for _, j := range groups.order {
				if j >= 0 && j < len(groups.rows) && !hiddenChat(groups.rows[j].ID) {
					focusConversation(j)
					break
				}
			}
		}
		if back != nil {
			back()
		}
	})
}

func hideConversation(i int, d *deskSheet) {
	if online == nil || groups == nil || i < 0 || i >= len(groups.rows) || groups.rows[i].Left {
		return
	}
	id, name := groups.rows[i].ID, hiddenThreadName(groups.rows[i].ID)
	back := func() { threadPrivacy(i) }
	requireHiddenPIN(back, func() {
		if online.hidden.snapshot.PIN == "" {
			createHiddenPIN(func() { threadPrivacy(i) })
			return
		}
		x := newSheet("Ẩn cuộc trò chuyện", back)
		x.hidden = true
		x.add("icon-lock-24", name, "Vẫn nhận tin trong danh sách ẩn", func() { changeHidden(x, id, name, true, directoryMenu) })
	})
}

func changeHiddenPIN() {
	requireHiddenPIN(hiddenConversations, func() { createHiddenPIN(hiddenConversations) })
}

func createHiddenPIN(back func()) {
	hiddenPIN("Đặt mã PIN ẩn hội thoại", back, func(first string) {
		hiddenPIN("Nhập lại mã PIN", back, func(pin string) {
			if subtle.ConstantTimeCompare([]byte(first), []byte(pin)) != 1 {
				if sheet != nil {
					sheet.input = ""
					sheet.entry = draftEditor{}
					sheet.status = "Hai mã PIN khác nhau"
				}
				return
			}
			hash := hashHiddenPIN(pin)
			d := sheet
			writeAction(d, "Lưu mã PIN ẩn hội thoại", "Mã PIN 4 chữ số mới áp dụng cho hội thoại ẩn trên tài khoản Zalo.", func(ctx context.Context, c *zalo.Client) error {
				return c.Conv.UpdateHiddenPIN(ctx, hash)
			}, func() {
				h := &online.hidden
				h.generation++
				v := hiddenSnapshot{PIN: hash, Threads: maps.Clone(h.snapshot.Threads)}
				applyHidden(v)
				h.failures, h.retry = 0, time.Time{}
				h.unlockedUntil = hiddenNow().Add(hiddenUnlockDuration)
				if back != nil {
					back()
				}
			})
		})
	})
}

func resetHiddenPIN(d *deskSheet, back func()) {
	if online == nil {
		return
	}
	writeAction(d, "Xóa mã PIN ẩn hội thoại", "Xóa mã PIN 4 chữ số trên tài khoản Zalo và bỏ ẩn tất cả hội thoại đang ẩn.", func(ctx context.Context, c *zalo.Client) error {
		return c.Conv.ResetHidden(ctx)
	}, func() {
		h := &online.hidden
		h.generation++
		h.failures, h.retry = 0, time.Time{}
		h.unlockedUntil = time.Time{}
		applyHidden(hiddenSnapshot{PIN: "", Threads: map[model.ID]bool{}})
		if back != nil {
			back()
		}
	})
}
