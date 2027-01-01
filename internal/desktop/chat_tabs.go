package desktop

import (
	"context"
	"strings"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// The red dots on the conversation tabs have independent milestones.
// Neither advancing a tab nor receiving a subtab clear is a message read.
type tabMark struct {
	ID   string `json:"id,omitempty"`
	Time int64  `json:"time,omitempty"`
}
type tabMarks [2]tabMark

func tabIndex(other bool) int {
	if other {
		return 1
	}
	return 0
}
func tabWireID(i int) zalo.ChatTab {
	if i == 1 {
		return zalo.ChatTabOther
	}
	return zalo.ChatTabFocused
}

func goodTabID(id string) bool {
	return len(id) > 0 && len(id) <= 128 && isDecimalMID(id) && strings.Trim(id, "0") != ""
}

func (m *tabMark) merge(v tabMark) bool {
	old := *m
	if goodTabID(v.ID) && (!goodTabID(m.ID) || compareMID(v.ID, m.ID) > 0) {
		m.ID = v.ID
	}
	if v.Time > m.Time {
		m.Time = v.Time
	}
	return old != *m
}

func (m tabMark) newerThan(seen tabMark, byTime bool) bool {
	if byTime && seen.Time > 0 {
		return m.Time > seen.Time
	}
	return goodTabID(m.ID) && (!goodTabID(seen.ID) || compareMID(m.ID, seen.ID) > 0)
}

func rowTabMark(r *inbox.Row) tabMark {
	if r.Unread == 0 || r.Left || r.Removed || r.MarkOnly || r.ID == "" || hiddenChat(r.ID) {
		return tabMark{}
	}
	// Use the last incoming unread, even behind a self-sent or temporary
	// preview. The display timestamp of that preview is not a read cursor.
	if n := len(r.UnreadReceipts); n > 0 {
		last := r.UnreadReceipts[n-1]
		if id := last.Watermark(); goodTabID(id) {
			return tabMark{ID: id, Time: max(0, last.Timestamp)}
		}
	}
	if !r.LastSelf && !r.LastSkipUnread && !r.LastTransient && !r.LastRecalled && goodTabID(r.LastID) {
		return tabMark{ID: r.LastID, Time: max(0, r.At)}
	}
	return tabMark{}
}

func tabUseTime() bool {
	return online != nil && online.c != nil && online.c.ReceiptConfig().TabSeenByTime
}

// The PC red-dot decision ignores muted conversations. Their individual
// badges and the unread filter remain untouched.
func chatTabDots() (dots [2]bool) {
	if groups == nil {
		return dots
	}
	var marks tabMarks
	if groups.personal != nil {
		marks = groups.personal.TabSeen
	}
	timed := tabUseTime()
	now := time.Now().Unix()
	for i := range groups.rows {
		r := &groups.rows[i]
		if r.Unread == 0 || r.Muted || (online != nil && online.isMutedAt(r.ID, now)) {
			continue
		}
		tab := tabIndex(groups.otherChat(r.ID))
		if !dots[tab] && rowTabMark(r).newerThan(marks[tab], timed) {
			dots[tab] = true
		}
		if dots[0] && dots[1] {
			break
		}
	}
	return dots
}

func (m *tabMarks) accept(v zalo.TabSeen, timed bool) bool {
	if v.Tab != zalo.ChatTabFocused && v.Tab != zalo.ChatTabOther {
		return false
	}
	t := v.TimestampMS
	if !timed {
		t = 0
	}
	return m[tabIndex(v.Tab == zalo.ChatTabOther)].merge(tabMark{ID: v.MessageID.String(), Time: t})
}

type chatTabSync struct {
	visibilityKnown, visible bool
	needPull                 bool
	connectionMS             int64
	pending                  tabMarks
	sending                  <-chan tabMarks
	pulling                  <-chan []zalo.TabSeen
}

// Call only for a user-visible tab transition. Both the old tab and
// destination are acknowledged up to the latest observed incoming message.
func visitChatTabs(from, to bool) {
	if groups == nil || !settingsUI.prefs.PriorityOtherSplit || childChatContext != nil || screenLock.open() {
		return
	}
	o := personal()
	var latest tabMarks
	for i := range groups.rows {
		r := &groups.rows[i]
		if r.Unread == 0 {
			continue
		}
		other := groups.otherChat(r.ID)
		if other == from || other == to {
			latest[tabIndex(other)].merge(rowTabMark(r))
		}
	}
	changed := false
	for i, v := range latest {
		if v.ID == "" {
			continue
		}
		advanced := o.TabSeen[i].merge(v)
		changed = changed || advanced
		if online != nil && (advanced || from != to && tabIndex(to) == i) {
			online.tabs.pending[i].merge(o.TabSeen[i])
		}
	}
	if changed {
		o.save()
	}
	if online != nil {
		online.sendTabMarks()
	}
}

func (n *network) tabTransportReady() bool {
	return n != nil && n.c != nil && n.wg != nil && n.ctx != nil && n.ctx.Err() == nil && !n.closed.Load()
}
func (n *network) sendTabMarks() {
	if !n.tabTransportReady() || n.tabs.sending != nil || n.tabs.pending == (tabMarks{}) {
		return
	}
	var request []zalo.TabSeen
	batch := n.tabs.pending
	for i, v := range batch {
		if v.ID != "" {
			request = append(request, zalo.TabSeen{Tab: tabWireID(i), MessageID: model.ID(v.ID), TimestampMS: v.Time})
		}
	}
	if len(request) == 0 {
		return
	}
	done := make(chan tabMarks, 1)
	n.tabs.sending = done
	n.tabs.pending = tabMarks{}
	n.wg.Go(func() {
		ctx, cancel := context.WithTimeout(n.ctx, 10*time.Second)
		defer cancel()
		if n.c.Conv.MarkTabsSeen(ctx, request) == nil {
			batch = tabMarks{}
		}
		done <- batch
		wakeUI()
	})
}

// Run after store -> list refresh. F5 may finish before the first socket
// connects, or while its last unread rows are still waiting to be displayed.
// The epoch also covers a missed UI event during a burst of reconnects.
func (n *network) pullTabMarks() {
	if !n.tabTransportReady() || !n.connected.Load() || n.tabs.pulling != nil || n.preloading ||
		n.preloadAgain || !settingsUI.prefs.PriorityOtherSplit || groups == nil || screenLock.open() {
		return
	}
	connectionMS := n.connectedAtMS.Load()
	if !n.tabs.needPull && n.tabs.connectionMS == connectionMS {
		return
	}
	n.tabs.connectionMS = connectionMS
	n.tabs.needPull = false
	var tabs []zalo.ChatTab
	for i, on := range chatTabDots() {
		if on {
			tabs = append(tabs, tabWireID(i))
		}
	}
	if len(tabs) == 0 {
		return
	}
	done := make(chan []zalo.TabSeen, 1)
	n.tabs.pulling = done
	n.wg.Go(func() {
		v, _ := n.c.Conv.GetLastSeenTabs(n.ctx, tabs)
		done <- v
		wakeUI()
	})
}

func (n *network) applyTabMarks(list []zalo.TabSeen) bool {
	if n != online || groups == nil || len(list) == 0 {
		return false
	}
	o := personal()
	changed := false
	timed := tabUseTime()
	for _, v := range list {
		if o.TabSeen.accept(v, timed) {
			changed = true
		}
	}
	if changed {
		o.save()
	}
	return changed
}

// The renderer acknowledges the visible list on entering/leaving search,
// a different sidebar tab, or background. No list scan on idle ticks.
func (n *network) trackTabVisibility() {
	if n != online || groups == nil || childChatContext != nil || screenLock.open() || !settingsUI.prefs.PriorityOtherSplit {
		n.tabs.visibilityKnown = false
		return
	}
	visible := windowFocused && !windowHidden && !windowMinimized && currentNavTab() == TabMessages && !searchActive() && (!isCompactLayout(W) || !compactShowChat)
	changed := n.tabs.visibilityKnown && n.tabs.visible != visible
	n.tabs.visibilityKnown, n.tabs.visible = true, visible
	if changed {
		visitChatTabs(groups.other, groups.other)
	}
}

func (n *network) pollTabMarks() bool {
	n.trackTabVisibility()
	select {
	case failed := <-n.tabs.sending:
		n.tabs.sending = nil
		haveNew := n.tabs.pending != (tabMarks{})
		for i, v := range failed {
			n.tabs.pending[i].merge(v)
		}
		// Keep a failed batch for the next user event or reconnect.
		// Avoid an unbounded retry loop if a service is down.
		if haveNew {
			n.sendTabMarks()
		}
	default:
	}
	select {
	case v := <-n.tabs.pulling:
		n.tabs.pulling = nil
		return n.applyTabMarks(v)
	default:
	}
	return false
}

func conversationTabLabels() (string, string) {
	if settingsUI.prefs.PriorityOtherSplit {
		return "Ưu tiên", "Khác"
	}
	return "Tất cả", "Chưa đọc"
}

func clearConversationPill() {
	keepUnread := unread && !settingsUI.prefs.PriorityOtherSplit
	if groups != nil {
		groups.clearFilterLabelsAndStatus()
	}
	unread = keepUnread
	if keepUnread && groups != nil {
		groups.filter()
	}
}

func selectConversationTab(second bool) {
	filter, convMoreMenuOpen = false, false
	if settingsUI.prefs.PriorityOtherSplit {
		if groups != nil {
			groups.clearFilterLabelsAndStatus()
			switchFolder(second)
		}
		return
	}
	unread, offset = second, 0
	if groups != nil {
		groups.other = false
		groups.filter()
	}
}
