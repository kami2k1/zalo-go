package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// The SDL thread owns the view and its reusable index. The core callback only
// mutates Store. Group slots are stable even when a new message reorders rows.
type groupView struct {
	hasHiddenRows     bool
	other             bool
	incomingAtBottom  uint64
	highlightID       string
	highlightUntil    time.Time
	selection         *messageSelection
	personal          *organizer
	label             string
	labels            map[string]bool
	strangerOnly      bool
	syncedSingleLabel string
	store             *inbox.Store
	rows              []inbox.Row
	order, filtered   []int
	rev               uint64
	names             []string
	lastQuery         string
	lastUnread        bool
	lastOther         bool
	lastContacts      bool
	lastLabel         string
	lastLabelsSig     string
	lastStrangerOnly  bool
	lastOtherCount    int
	lastOnline        bool
	lastClockMinute   int64
	page              []inbox.Message
	repair            timelineRepairKey
	lastSelected      int
	lastReceived      uint64
	pageOffset        int
	// scrollPixels is the sub-message wheel position. pageOffset identifies
	// the message at the lower edge, while this value lets a large media card
	// move by browser-like pixel increments instead of one whole card per tick.
	scrollPixels   int
	older          int64
	pageError      error
	summary        string
	commonLabel    string
	status         string
	minutes        []int64
	totalUnread    uint64
	dbOffset       int
	board, history []inbox.Message
	cursors        []int64
	cursor         int64
	syncing        bool
	lastRecall     uint64
	noOlder        bool
	detached       bool
	senderPhotos   map[string]string
}

var groups *groupView

func installGroups(s *inbox.Store, n int) {
	groups = &groupView{store: s, order: make([]int, 0, n), rows: make([]inbox.Row, 0, n), filtered: make([]int, 0, n), lastSelected: -1}
	people = make([]thread, 0, n)
	selected = 0
	offset = 0
	hovering = -1
	query = ""
	unread = false
	infoOpen = false
	if live {
		s.Select(-1)
	} else {
		s.Select(0)
	}
	groups.refresh()
}
func (g *groupView) refresh() {
	if g.rev == g.store.Revision() && g.summary != "" {
		return
	}
	// Snapshot can reorder rows when a new message arrives. Preserve the
	// conversation identity that is currently open instead of reusing its old
	// numeric slot. Without this, an incoming message can make the visible chat
	// jump to another conversation until the user opens it again.
	var selectedID model.ID
	if selected >= 0 && selected < len(g.rows) {
		selectedID = g.rows[selected].ID
	}
	anchor := -1
	if offset > 0 && offset/rowH < len(g.visible()) {
		anchor = g.visible()[offset/rowH]
	}
	g.rows, g.order, g.rev = g.store.Snapshot(g.rows, g.order)
	if selectedID != "" {
		newSelected := -1
		for i := range g.rows {
			if g.rows[i].ID == selectedID {
				newSelected = i
				break
			}
		}
		if newSelected >= 0 {
			selected = newSelected
		}
	}
	for i := len(people); i < len(g.rows); i++ {
		name := "Nhóm chưa tải tên"
		preview := ""
		if !live {
			name = fmt.Sprintf("Nhóm %04d", i+1)
			preview = "Chưa có tin nhắn"
		}
		people = append(people, thread{name: name, photo: i % 16, count: 4 + i%47, preview: preview})
		g.names = append(g.names, strings.ToLower(name))
		g.minutes = append(g.minutes, -1)
	}
	if live && g.senderPhotos == nil {
		g.senderPhotos = make(map[string]string)
	}
	g.hasHiddenRows = false
	for i, v := range g.rows {
		if v.Left || v.Removed {
			g.hasHiddenRows = true
		}
		if live {
			if online != nil {
				g.rows[i].Muted = online.mutes[v.ID] != 0
			}
			if v.Direct && v.Avatar != "" {
				g.senderPhotos[strings.TrimPrefix(v.ID.String(), "u")] = v.Avatar
			}
			name := v.Name
			if name == "" {
				name = "Nhóm chưa tải tên"
				if v.Direct {
					name = "Tin nhắn cá nhân"
				}
			}
			if people[i].name != name {
				people[i].name = name
				g.names[i] = strings.ToLower(name)
			}
			people[i].count = v.Members
			if v.Received == 0 {
				people[i].preview = ""
			}
		} else if v.Name != "" && people[i].name != v.Name {
			people[i].name = v.Name
			g.names[i] = strings.ToLower(v.Name)
		}
		if online != nil {
			people[i].tag = g.accountLabelColor(v.ID)
		} else if g.personal != nil {
			people[i].tag = labelColor(g.personal.Labels[v.ID])
		}
		people[i].pending = v.Unread > 0 || v.MarkOnly
		if v.Received > 0 {
			people[i].preview = v.Preview
			nowMin := time.Now().Unix() / 60
			if m := v.At / 60000; g.minutes[i] != m || (live && g.lastClockMinute != nowMin) {
				if live {
					people[i].when = clockLabel(v.At)
				} else {
					people[i].when = time.UnixMilli(v.At).Format("15:04")
				}
				g.minutes[i] = m
			}
		}
	}
	g.lastClockMinute = time.Now().Unix() / 60
	g.filter()
	if anchor >= 0 {
		for j, i := range g.visible() {
			if i == anchor {
				offset = j*rowH + offset%rowH
				break
			}
		}
	}
	st := g.store.Stats()
	g.totalUnread = g.unmutedTotalUnread()
	if live {
		if profileName != "" {
			g.summary = "Zalo - " + profileName
		} else {
			g.summary = "Zalo"
		}
	} else {
		g.summary = "Zalo - Trúc Nguyễn"
	}
	if st.Err != nil || st.Rejected != 0 {
		g.summary += fmt.Sprintf("   ·   %d tin lỗi lưu", st.Rejected)
	}
	if selected < 0 || selected >= len(g.rows) {
		g.page = nil
		g.lastSelected = -1
		g.lastReceived = 0
		g.lastRecall = 0
		g.incomingAtBottom = 0
	} else if g.lastSelected != selected || g.lastReceived != g.rows[selected].Received || g.lastRecall != g.rows[selected].RecallVersion {
		recalled := g.lastRecall != g.rows[selected].RecallVersion
		g.lastRecall = g.rows[selected].RecallVersion
		g.lastSelected = selected
		g.lastReceived = g.rows[selected].Received
		if g.atLatest() {
			g.incomingAtBottom = g.rows[selected].Incoming
			g.read(-1)
		} else if recalled {
			g.store.ApplyChanges(selected, g.page)
			g.store.ApplyChanges(selected, g.history)
			g.page = slices.DeleteFunc(g.page, func(m inbox.Message) bool { return m.DeletedForMe })
			g.history = slices.DeleteFunc(g.history, func(m inbox.Message) bool { return m.DeletedForMe })
		}
	}
}
func (g *groupView) read(cursor int64) {
	if g == nil || g.store == nil || selected < 0 || selected >= len(g.rows) {
		if g != nil {
			g.page = nil
			g.older = -1
			g.cursor = cursor
			g.pageError = nil
		}
		return
	}
	var evicted bool
	g.page, g.older, evicted, g.pageError = readTimelineWindow(g.store, selected, cursor, g.history)
	g.cursor = cursor
	if live && cursor < 0 {
		r := g.rows[selected]
		if evicted {
			repairEvictedHead(childChatContext, r, g.page)
		}
		var c *zalo.Client
		if online != nil {
			c = online.c
		}
		cloudSupported, _ := isCloudHistorySupported(c, r.ID)
		if !evicted && !cloudSupported && g.older < 0 && len(g.page) < inbox.MaxPage {
			g.noOlder = true
		} else {
			g.noOlder = false
		}
	}
}
func (g *groupView) unmutedTotalUnread() uint64 {
	if g == nil {
		return 0
	}
	var total uint64
	for _, r := range g.rows {
		if r.Left || r.Removed || hiddenChat(r.ID) || r.Muted {
			continue
		}
		if online != nil && online.isMuted(r.ID) {
			continue
		}
		if r.Unread > 0 {
			total += r.Unread
		} else if r.MarkOnly {
			total++
		}
	}
	return total
}

// refreshClockLabels updates relative conversation timestamps once per minute
// so "Vài giây" / "X phút" / "X giờ" stay live without per-frame work.
func (g *groupView) refreshClockLabels(now time.Time) bool {
	if g == nil || (!live && local == nil) {
		return false
	}
	minBucket := now.Unix() / 60
	if g.lastClockMinute == minBucket {
		return false
	}
	g.lastClockMinute = minBucket
	changed := false
	for i, v := range g.rows {
		if i >= len(people) || v.At <= 0 {
			continue
		}
		if v.Received == 0 && local == nil {
			continue
		}
		next := clockLabelAt(v.At, now)
		if people[i].when != next {
			people[i].when = next
			changed = true
		}
	}
	return changed
}

func (g *groupView) syncLabelCompat() {
	if g == nil {
		return
	}
	if g.label != g.syncedSingleLabel {
		if g.label == "" {
			g.labels = nil
			g.strangerOnly = false
			g.syncedSingleLabel = ""
		} else {
			g.labels = map[string]bool{g.label: true}
			g.syncedSingleLabel = g.label
		}
	}
	if len(g.labels) == 0 && g.label != "" {
		g.labels = map[string]bool{g.label: true}
		g.syncedSingleLabel = g.label
	}
}

func (g *groupView) syncSingleLabelMirror() {
	if g == nil {
		return
	}
	if len(g.labels) == 1 {
		for k := range g.labels {
			g.label = k
			g.syncedSingleLabel = k
		}
		return
	}
	g.label = ""
	g.syncedSingleLabel = ""
}

func (g *groupView) toggleLabel(key string) {
	if g == nil || key == "" {
		return
	}
	g.syncLabelCompat()
	if g.labels == nil {
		g.labels = make(map[string]bool)
	}
	if g.labels[key] {
		delete(g.labels, key)
	} else {
		g.labels[key] = true
	}
	g.syncSingleLabelMirror()
	offset = 0
	g.filter()
}

func (g *groupView) toggleStrangerOnly() {
	if g == nil {
		return
	}
	g.syncLabelCompat()
	g.strangerOnly = !g.strangerOnly
	offset = 0
	g.filter()
}

func (g *groupView) clearFilterLabelsAndStatus() {
	unread = false
	if g == nil {
		return
	}
	g.label = ""
	g.syncedSingleLabel = ""
	g.labels = nil
	g.strangerOnly = false
	offset = 0
	g.filter()
}

func (g *groupView) hasLabelSelected(key string) bool {
	if g == nil || key == "" {
		return false
	}
	g.syncLabelCompat()
	return g.labels[key]
}

func (g *groupView) activeLabelKeys() []string {
	if g == nil {
		return nil
	}
	g.syncLabelCompat()
	if len(g.labels) == 0 {
		return nil
	}
	keys := make([]string, 0, len(g.labels))
	for k := range g.labels {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func (g *groupView) hasActiveLabelOrStranger() bool {
	if g == nil {
		return false
	}
	g.syncLabelCompat()
	return len(g.labels) > 0 || g.strangerOnly
}

func (g *groupView) labelsSignature() string {
	keys := g.activeLabelKeys()
	if len(keys) == 0 {
		return ""
	}
	return strings.Join(keys, ",")
}

func (g *groupView) labelDisplayName(key string) string {
	if id, ok := parseLabelFilterID(key); ok {
		if l, found := g.accountLabelByID(id); found {
			return resolveLabelText(l)
		}
		return "Phân loại"
	}
	if online != nil || live {
		return "Phân loại"
	}
	return key
}

// filterPillSummary formats the exact Zalo PC label-filter-preview pill text:
// idle: "Phân loại"
// unread only: "Chưa đọc"
// 1 label/stranger: "<LabelName>" / "Người lạ"
// >=2 labels/stranger: "N thẻ"
// unread + 1 tag: "Chưa đọc, <LabelName>"
// unread + >=2 tags: "Chưa đọc, N thẻ"
func (g *groupView) filterPillSummary(isUnread bool) (string, bool) {
	if g == nil {
		if isUnread {
			return "Chưa đọc", true
		}
		return "Phân loại", false
	}
	keys := g.activeLabelKeys()
	st := g.strangerOnly
	tagCount := len(keys)
	if st {
		tagCount++
	}
	if !isUnread && tagCount == 0 {
		return "Phân loại", false
	}
	singleName := ""
	if tagCount == 1 {
		if st {
			singleName = "Người lạ"
		} else {
			singleName = g.labelDisplayName(keys[0])
		}
	}
	switch {
	case isUnread && tagCount == 0:
		return "Chưa đọc", true
	case !isUnread && tagCount == 1:
		return singleName, true
	case !isUnread && tagCount >= 2:
		return fmt.Sprintf("%d thẻ", tagCount), true
	case isUnread && tagCount == 1:
		return "Chưa đọc, " + singleName, true
	default:
		return fmt.Sprintf("Chưa đọc, %d thẻ", tagCount), true
	}
}

func isStrangerRow(r inbox.Row) bool {
	if !r.Direct || r.Friend || r.IsOA || isThreadOARow(r) || isThreadBotRow(r) {
		return false
	}
	if online != nil && online.c != nil && isCloudOfMeThread(online.c, r.ID) {
		return false
	}
	return !strings.EqualFold(strings.TrimSpace(r.Name), "Cloud của tôi")
}

func (g *groupView) matchesSingleLabelKey(id model.ID, key string) bool {
	if g == nil || key == "" {
		return true
	}
	if online != nil || live || strings.HasPrefix(key, "label:") {
		targetID, ok := parseLabelFilterID(key)
		if !ok {
			return false
		}
		conv := labelConversation(id)
		if conv == "" {
			return false
		}
		for _, l := range g.accountLabels() {
			if l.ID == targetID {
				return slices.Contains(l.Conversations, conv)
			}
		}
		return false
	}
	return g.personal != nil && g.personal.Labels[id] == key
}

func (g *groupView) matchesRowFilters(r inbox.Row) bool {
	g.syncLabelCompat()
	if len(g.labels) == 0 && !g.strangerOnly {
		return true
	}
	if g.strangerOnly && isStrangerRow(r) {
		return true
	}
	for k := range g.labels {
		if g.matchesSingleLabelKey(r.ID, k) {
			return true
		}
	}
	return false
}

func (g *groupView) otherCount() int {
	if g.personal == nil {
		return 0
	}
	return len(g.personal.Folders.Other)
}
func (g *groupView) needsFilter() bool {
	g.syncLabelCompat()
	return online != nil || g.hasHiddenRows || unread || query != "" || contactsOnly || g.hasActiveLabelOrStranger() || g.folderFilter() && (g.other || g.otherCount() > 0)
}
func (g *groupView) filter() {
	g.syncLabelCompat()
	g.lastUnread = unread
	g.lastQuery = query
	g.lastOther = g.other
	g.lastContacts = contactsOnly
	g.lastLabel = g.label
	g.lastLabelsSig = g.labelsSignature()
	g.lastStrangerOnly = g.strangerOnly
	g.lastOtherCount = g.otherCount()
	g.lastOnline = online != nil
	if !g.needsFilter() {
		return
	}
	q := searchFold(query)
	g.filtered = g.filtered[:0]
	for _, i := range g.order {
		r := g.rows[i]
		// A departed or deleted conversation remains in the stable inbox slot
		// so old async work cannot be remapped, but it must leave the visible
		// conversation list immediately.
		if r.Left || r.Removed && !contactsOnly {
			continue
		}
		if hiddenChat(r.ID) {
			continue
		}
		if g.folderFilter() && g.otherChat(r.ID) != g.other {
			continue
		}
		if g.hasActiveLabelOrStranger() && !g.matchesRowFilters(r) {
			continue
		}
		rowUnread := r.Unread > 0 || r.MarkOnly
		if (!contactsOnly || r.Direct && (!live || r.Friend)) && (!unread || rowUnread) && (q == "" || strings.Contains(searchFold(g.names[i]), q) || strings.Contains(searchFold(r.Preview), q)) {
			g.filtered = append(g.filtered, i)
		}
	}
}
func (g *groupView) visible() []int {
	g.syncLabelCompat()
	if g.lastQuery != query || g.lastUnread != unread || g.lastOther != g.other || g.lastContacts != contactsOnly || g.lastLabel != g.label || g.lastLabelsSig != g.labelsSignature() || g.lastStrangerOnly != g.strangerOnly || g.lastOtherCount != g.otherCount() || g.lastOnline != (online != nil) {
		g.filter()
	}
	if !g.needsFilter() {
		return g.order
	}
	return g.filtered
}
func unreadBadge(n uint64, x, y int) {
	if n == 0 {
		return
	}
	label := strconv.FormatUint(n, 10)
	if n > 99 {
		label = "99+"
	}
	w := max(18, width(label, 11, 1)+10)
	box(x-w, y-9, w, 18, 9, theme.badgeRed)
	center(x-w/2, y, 11, label, theme.onColor, 1)
}
