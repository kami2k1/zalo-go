package desktop

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/ebitengine/purego"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// Keep message bodies out of the taskbar, alert queue and operating system.
type alertOptions struct {
	Silent, HideName, NoFlash bool
	NoSound                   bool `json:",omitempty"`
	Until                     int64
}

type snoozeChoice struct {
	label string
	end   time.Time
}

// incomingAlert carries lightweight in-RAM metadata for rendering the native
// bottom-right corner popup card (never written to OS notification stores).
type incomingAlert struct {
	ThreadID    model.ID
	MsgID       string
	SenderUID   model.ID
	SenderName  string
	Preview     string
	Urgency     int // 0=normal, 1=important ("Quan trọng - "), 2=urgent ("Khẩn cấp - ")
	MentionMe   bool
	MentionAll  bool
	Direct      bool
	TimestampMS int64
}

type pendingPopupAlert struct {
	alert  incomingAlert
	count  int
	locked bool
}

type desktopAlerts struct {
	incoming         chan model.ID
	metaMu           sync.Mutex
	incomingMeta     []incomingAlert
	pendingPopups    []pendingPopupAlert
	current          model.ID
	slot             int
	count            int
	until, lastFlash time.Time
	lastGlobalSound  time.Time
	lastSoundByConv  map[model.ID]time.Time
	title            string
	mute             muteState
}

var flashWindow func(uintptr, int32) int32
var alertSound func()

func bindFlash(h uintptr) {
	// Older SDL2 versions can work without taskbar flashing support.
	defer func() {
		if recover() != nil {
			flashWindow = nil
		}
	}()
	purego.RegisterLibFunc(&flashWindow, h, "SDL_FlashWindow")
}

func alertOpts() alertOptions {
	if groups == nil {
		return alertOptions{}
	}
	return personal().Alerts
}

func (o alertOptions) snoozedAt(now time.Time) bool {
	return o.Until > now.Unix()
}

func (o alertOptions) quietAt(now time.Time) bool {
	return screenLock.open() || o.Silent || o.snoozedAt(now)
}

func snoozeChoices(now time.Time) []snoozeChoice {
	loc := now.Location()
	if loc == nil {
		loc = time.Local
	}
	now = now.In(loc)
	return []snoozeChoice{
		{label: "Trong 1 giờ", end: now.Add(time.Hour)},
		{label: "Trong 4 giờ", end: now.Add(4 * time.Hour)},
		{label: "Đến 8 giờ sáng", end: nextMorningTime(now)},
	}
}

func (n *network) isHiddenChat(id model.ID) bool {
	if n == nil {
		return false
	}
	return !n.hidden.ready || n.hidden.snapshot.Threads[id]
}

func (n *network) isHiddenLockedAt(id model.ID, now time.Time) bool {
	if n == nil {
		return false
	}
	if !n.hidden.ready {
		return true
	}
	if !n.hidden.snapshot.Threads[id] {
		return false
	}
	return n.hidden.unlockedUntil.IsZero() || !now.Before(n.hidden.unlockedUntil)
}

func clipAlertPreview(s string, maxRunes int) string {
	s = collapseSingleLine(s)
	if s == "" || maxRunes <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	var b strings.Builder
	b.Grow(maxRunes * 2)
	count := 0
	for _, r := range s {
		if count >= maxRunes {
			break
		}
		b.WriteRune(r)
		count++
	}
	return strings.TrimSpace(b.String()) + "…"
}

func buildIncomingAlert(id model.ID, m model.Message, direct bool, selfID model.ID) incomingAlert {
	body, _ := inbox.Content(m)
	meta := inbox.Message{Extra: inbox.Metadata(m)}.Details()
	mentionMe, mentionAll := false, false
	checkMentions := func(list []model.Mention) {
		for _, mn := range list {
			if mn.UID == "-1" || mn.Type == 1 {
				mentionAll = true
			}
			if selfID != "" && mn.UID == selfID {
				mentionMe = true
			}
		}
	}
	checkMentions(m.Mentions)
	checkMentions(meta.Mentions)
	ts := m.TimestampMS
	if ts == 0 && !m.Timestamp.IsZero() {
		ts = m.Timestamp.UnixMilli()
	}
	return incomingAlert{
		ThreadID:    id,
		MsgID:       m.MsgID.String(),
		SenderUID:   m.UIDFrom,
		SenderName:  strings.TrimSpace(m.SenderName),
		Preview:     clipAlertPreview(body, 160),
		Urgency:     int(meta.Urgency),
		MentionMe:   mentionMe,
		MentionAll:  mentionAll,
		Direct:      direct || strings.HasPrefix(id.String(), "u"),
		TimestampMS: ts,
	}
}

// queueIncoming records rich metadata for an incoming live message, preserves
// the model.ID test channel seam, and wakes the UI event loop immediately.
func (a *desktopAlerts) queueIncoming(id model.ID, m model.Message, direct bool) {
	var selfID model.ID
	if online != nil && online.c != nil {
		selfID = online.c.SelfID()
	}
	a.queueIncomingWithSelf(id, m, direct, selfID)
}

func (a *desktopAlerts) queueIncomingWithSelf(id model.ID, m model.Message, direct bool, selfID model.ID) {
	if a == nil || id == "" {
		return
	}
	ev := buildIncomingAlert(id, m, direct, selfID)
	a.metaMu.Lock()
	if len(a.incomingMeta) >= 128 {
		copy(a.incomingMeta, a.incomingMeta[1:])
		a.incomingMeta = a.incomingMeta[:127]
	}
	a.incomingMeta = append(a.incomingMeta, ev)
	ch := a.incoming
	a.metaMu.Unlock()
	if ch != nil {
		select {
		case ch <- id:
		default:
		}
	}
	wakeUI()
}

func (n *network) listenAlerts() {
	ch := make(chan model.ID, 128)
	n.alerts.incoming = ch
	n.listenMutes()
	if n.c == nil || n.c.Handle == nil {
		return
	}
	selfID := n.c.SelfID()
	queue := func(id model.ID, m model.Message, self, direct bool) {
		if self || (selfID != "" && m.UIDFrom == selfID) || m.TTL != 0 && (m.TimestampMS <= 0 || m.TTL <= 0 || m.TimestampMS <= time.Now().UnixMilli()-m.TTL) || m.MsgID.IsEmpty() || id.IsEmpty() || m.MsgType.IsHistoryControl() || m.UIDFrom == "0" || len(id) > 128 {
			return
		}
		n.queueReceipt(id, m)
		n.alerts.queueIncomingWithSelf(id, m, direct, selfID)
	}
	n.c.Handle.OnGroupMessage(func(_ context.Context, m event.GroupMessage) {
		if !m.Offline {
			queue(model.ID(m.GroupID.StripGroupPrefix()), m.Message, m.IsSelf, false)
		}
	})
	n.c.Handle.OnMessage(func(_ context.Context, m event.Message) {
		if !m.Offline && m.UIDFrom != "" {
			queue(model.ID("u"+strings.TrimPrefix(m.UIDFrom.String(), "u")), m.Message, m.IsSelf, true)
		}
	})
}

const (
	alertBannerDuration      = 4500 * time.Millisecond
	alertFlashCooldown       = 4 * time.Second
	alertGlobalSoundCooldown = 500 * time.Millisecond
)

func (a *desktopAlerts) flash() {
	a.flashAt(time.Now())
}

func (a *desktopAlerts) flashAt(now time.Time) {
	if win == 0 || flashWindow == nil {
		return
	}
	if api.GetWindowFlags != nil && api.GetWindowFlags(win)&0x200 != 0 {
		return
	}
	if !a.lastFlash.IsZero() {
		if d := now.Sub(a.lastFlash); d >= 0 && d < alertFlashCooldown {
			return
		}
	}
	a.lastFlash = now
	flashWindow(win, 1)
}

func (a *desktopAlerts) playSoundIfReady(id model.ID, now time.Time) {
	if alertSound == nil || activeCall != nil || id == "" {
		return
	}
	// Global 500ms throttle across all conversations (matching Zalo PC JDlE.playNoti
	// _.throttle(..., 500)) so simultaneous threads never cut off a chime mid-attack.
	if !a.lastGlobalSound.IsZero() {
		if d := now.Sub(a.lastGlobalSound); d >= 0 && d < alertGlobalSoundCooldown {
			return
		}
	}
	if interval := currentPopupSoundInterval(); interval > 0 {
		if a.lastSoundByConv == nil {
			a.lastSoundByConv = make(map[model.ID]time.Time)
		}
		if prev, ok := a.lastSoundByConv[id]; ok && !prev.IsZero() {
			if d := now.Sub(prev); d >= 0 && d < interval {
				return
			}
		}
		a.lastSoundByConv[id] = now
	}
	a.lastGlobalSound = now
	alertSound()
}

func (a *desktopAlerts) soundAt(id model.ID, now time.Time) {
	if screenLock.open() {
		return
	}
	a.playSoundIfReady(id, now)
}

// soundLockedAt plays the notification chime when App Lock is engaged (matching
// Zalo PC compact-app-pc.pretty.js:229402), respecting sound limits and activeCall.
func (a *desktopAlerts) soundLockedAt(id model.ID, now time.Time) {
	a.playSoundIfReady(id, now)
}

func (a *desktopAlerts) shouldSuppressAt(n *network, id model.ID, opt alertOptions, now time.Time) bool {
	if id == "" || opt.quietAt(now) {
		return true
	}
	return a.shouldSuppressThreadAt(n, id, now)
}

// shouldSuppressPopupAt enforces zero leak for Silent, snoozed, Hidden Chats,
// and Muted threads while ALLOWING masked notifications when App Lock is open.
func (a *desktopAlerts) shouldSuppressPopupAt(n *network, id model.ID, opt alertOptions, now time.Time) bool {
	if id == "" || opt.Silent || opt.snoozedAt(now) {
		return true
	}
	return a.shouldSuppressThreadAt(n, id, now)
}

func (a *desktopAlerts) shouldSuppressThreadAt(n *network, id model.ID, now time.Time) bool {
	if n != nil {
		if n.isHiddenChat(id) || n.isHiddenLockedAt(id, now) || n.isMutedAt(id, now.Unix()) {
			return true
		}
	} else if hiddenChat(id) {
		return true
	}
	return false
}

func (a *desktopAlerts) enqueuePendingPopup(p pendingPopupAlert) {
	a.metaMu.Lock()
	defer a.metaMu.Unlock()
	if n := len(a.pendingPopups); n > 0 && a.pendingPopups[n-1].alert.ThreadID == p.alert.ThreadID && a.pendingPopups[n-1].locked == p.locked {
		a.pendingPopups[n-1].alert = p.alert
		a.pendingPopups[n-1].count += p.count
		return
	}
	if len(a.pendingPopups) >= 8 {
		copy(a.pendingPopups, a.pendingPopups[1:])
		a.pendingPopups = a.pendingPopups[:7]
	}
	a.pendingPopups = append(a.pendingPopups, p)
}

func (a *desktopAlerts) takePendingPopups() []pendingPopupAlert {
	a.metaMu.Lock()
	defer a.metaMu.Unlock()
	if len(a.pendingPopups) == 0 {
		return nil
	}
	out := a.pendingPopups
	a.pendingPopups = nil
	return out
}

func (a *desktopAlerts) drainIncomingMeta() map[model.ID]incomingAlert {
	a.metaMu.Lock()
	if len(a.incomingMeta) == 0 {
		a.metaMu.Unlock()
		return nil
	}
	batch := a.incomingMeta
	a.incomingMeta = nil
	a.metaMu.Unlock()
	byThread := make(map[model.ID]incomingAlert, len(batch))
	for _, ev := range batch {
		if ev.ThreadID != "" {
			byThread[ev.ThreadID] = ev
		}
	}
	return byThread
}

func (a *desktopAlerts) tick(n *network) bool {
	return a.tickAt(n, time.Now())
}

func (a *desktopAlerts) tickAt(n *network, now time.Time) bool {
	if a.incoming == nil || groups == nil || len(groups.rows) == 0 {
		return false
	}
	opt := alertOpts()
	dirty := false
	if a.current != "" && (a.shouldSuppressAt(n, a.current, opt, now) || !now.Before(a.until) || a.slot < 0 || a.slot == selected || a.slot >= len(groups.rows) || groups.rows[a.slot].ID != a.current || groups.rows[a.slot].Left) {
		a.current = ""
		a.count = 0
		dirty = true
	}
	// Unified window title source (single mute/hidden/left/lock-aware counter in desktopOS).
	a.title = desktopOS.syncTitleAt(n, opt, now, a.title)

	focused := mainWindowFocused()
	locked := screenLock.open()
	metaByThread := a.drainIncomingMeta()

	var last model.ID
	var lastUrgency int
	count := 0

	var popupLast incomingAlert
	popupCount := 0

drain:
	for range 128 {
		select {
		case id := <-a.incoming:
			if a.shouldSuppressPopupAt(n, id, opt, now) {
				continue
			}
			idx := callSlot(id)
			if idx < 0 || idx >= len(groups.rows) || groups.rows[idx].Left {
				continue
			}
			meta, ok := metaByThread[id]
			if !ok {
				meta = incomingAlert{
					ThreadID: id,
					Direct:   groups.rows[idx].Direct,
				}
			}
			threadFocused := isThreadFocusedInAnyWindow(id)
			activeInWindow := threadFocused || (focused && ((n != nil && id == n.current) || idx == selected))
			// Bottom-right native popup fires whenever main window is unfocused,
			// minimized, or hidden in tray (INCLUDING currently selected chat!)
			// OR when App Lock is engaged; suppressed when focused (main or pop-out) & unlocked.
			if (!focused && !threadFocused) || locked {
				if popupLast.ThreadID != id {
					popupCount = 0
				}
				popupLast = meta
				popupCount++
			}
			if locked {
				// Locked sound/flash/popup are dispatched by desktopOS.tick()
				// with masked "Zalo" / "Bạn có tin nhắn mới" content so in-app
				// state stays clear while locked.
				continue
			}
			if activeInWindow || (n != nil && id == n.current) || idx == selected {
				if !opt.NoFlash && !activeInWindow {
					a.flashAt(now)
				}
				if !opt.NoSound && (!activeInWindow || meta.Urgency > 0) {
					a.soundAt(id, now)
				}
				continue
			}
			if id != last {
				count = 0
			}
			last = id
			lastUrgency = meta.Urgency
			count++
		default:
			break drain
		}
	}
	if popupLast.ThreadID != "" {
		a.enqueuePendingPopup(pendingPopupAlert{
			alert:  popupLast,
			count:  popupCount,
			locked: locked,
		})
		wakeUI()
	}
	if last == "" {
		return dirty
	}
	idx := callSlot(last)
	if idx < 0 || idx >= len(groups.rows) || idx == selected || groups.rows[idx].Left {
		return dirty
	}
	lastFocused := focused || isThreadFocusedInAnyWindow(last)
	if !opt.NoFlash && !lastFocused {
		a.flashAt(now)
	}
	if !opt.NoSound && (!lastFocused || lastUrgency > 0) {
		a.soundAt(last, now)
	}
	if a.current == last {
		count += a.count
	}
	a.current, a.count, a.slot, a.until = last, count, idx, now.Add(alertBannerDuration)
	return true
}

func (a *desktopAlerts) visible() bool {
	return a.visibleAt(online, time.Now())
}

func (a *desktopAlerts) visibleAt(n *network, now time.Time) bool {
	if a.current == "" || groups == nil || a.slot < 0 || a.slot >= len(people) || a.slot >= len(groups.rows) || a.slot == selected {
		return false
	}
	if groups.rows[a.slot].ID != a.current || groups.rows[a.slot].Left {
		return false
	}
	if a.shouldSuppressAt(n, a.current, alertOpts(), now) {
		return false
	}
	return sheet == nil && modalTitle == "" && social == nil && crop == nil && !photoOpen() && len(menuItems) == 0 && !panelOverlay() && !searchInChat && !filter && !groups.picking() && now.Before(a.until)
}

func (a *desktopAlerts) renderContent(opt alertOptions, n *network) (title, body string, showAvatar bool) {
	body = fmt.Sprintf("%d tin nhắn mới", a.count)
	hide := opt.HideName || screenLock.open() || (n != nil && n.isHiddenChat(a.current)) || hiddenChat(a.current)
	if hide || a.slot < 0 || a.slot >= len(people) {
		return "Zalo", body, false
	}
	return people[a.slot].name, body, true
}

// draw is a no-op: the top-right in-app 328x70 banner is retired in favor of
// the native bottom-right 350x80 layered corner popup window.
func (a *desktopAlerts) draw() {}

// click is a no-op because the top-right in-app banner is retired; native
// popup clicks flow through desktopOS.queueNotificationClick.
func (a *desktopAlerts) click(mx, my int) bool {
	return false
}

func alertSettings() {
	if groups == nil {
		return
	}
	o := personal()
	d := newSheet("Thông báo", nil)
	opt := o.Alerts
	save := func() {
		o.Alerts = opt
		if o.save() {
			alertSettings()
		}
	}
	check := func(enabled bool) string {
		if enabled {
			return "ic_checkbox_circle_selected"
		}
		return "ic_checkbox_circle_normal"
	}
	d.add(check(!opt.Silent), "Báo tin nhắn mới", "Áp dụng cho hội thoại đang bật thông báo", func() { opt.Silent = !opt.Silent; save() })
	d.add(check(opt.HideName), "Ẩn tên người gửi và tên nhóm", "Luôn ẩn nội dung tin trong thông báo", func() { opt.HideName = !opt.HideName; save() })
	if alertSound != nil {
		d.add(check(!opt.NoSound), "Âm báo tin nhắn", "Phát âm báo khi có tin nhắn mới trên máy này", func() { opt.NoSound = !opt.NoSound; save() })
	}
	if flashWindow != nil {
		d.add(check(!opt.NoFlash), "Nháy biểu tượng cửa sổ", "Khi bạn đang dùng ứng dụng khác", func() { opt.NoFlash = !opt.NoFlash; save() })
	}
	now := time.Now()
	if opt.snoozedAt(now) {
		d.add("Notif_On_24_Line", "Kết thúc chế độ không làm phiền", "Đang tạm dừng đến "+time.Unix(opt.Until, 0).Format("15:04 · 02/01"), func() { opt.Until = 0; save() })
	} else {
		d.add("bell-slash", "Không làm phiền", "Chỉ tạm dừng báo tin trên máy này", func() {
			s := newSheet("Không làm phiền", alertSettings)
			for _, choice := range snoozeChoices(time.Now()) {
				end := choice.end
				s.add("bell-slash", choice.label, end.Format("15:04 · 02/01"), func() { opt.Until = end.Unix(); save() })
			}
		})
	}
	d.add("tab-msg-act", "Xem hội thoại chưa đọc", "", func() {
		dismissSheet()
		contactsOnly = false
		query, groups.label = "", ""
		unread = true
		offset = 0
		groups.filter()
	})
}
