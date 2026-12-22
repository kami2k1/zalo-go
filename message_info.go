package main

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

type receiptKey struct{ thread, mid model.ID }
type receiptDetail struct {
	seen  bool
	peers map[model.ID]byte
}

func (a *activityState) trackReceipt(v activityEvent) {
	if v.mid == "" || v.id == "" {
		return
	}
	if a.byMessage == nil {
		a.byMessage = make(map[receiptKey]receiptDetail)
	}
	key := receiptKey{v.id, v.mid}
	entry, ok := a.byMessage[key]
	if !ok && len(a.byMessage) >= 1024 {
		for k := range a.byMessage {
			delete(a.byMessage, k)
			break
		}
	}
	if v.kind == readByPeer {
		entry.seen = true
	}
	for _, uid := range v.peers {
		if uid == "" || uid == "0" || len(uid) > 128 {
			continue
		}
		if entry.peers == nil {
			entry.peers = make(map[model.ID]byte)
		}
		if entry.peers[uid] == 0 && len(entry.peers) >= 512 {
			continue
		}
		entry.peers[uid] = max(v.kind, entry.peers[uid])
	}
	a.byMessage[key] = entry
}

type messagePerson struct {
	uid    model.ID
	detail string
}

type reactorEmojiGroup struct {
	emoji   string
	count   int
	members []inbox.Reactor
}

// messageInfoSnapshot holds the structured, sanitized metadata displayed in the
// Message Info sheet: exact sent timestamp, TTL expiry countdown, separated
// delivered/seen member lists, and per-emoji reactor groups.
type messageInfoSnapshot struct {
	threadID      model.ID
	threadName    string
	msgID         string
	globalMsgID   string
	senderName    string
	cardType      string
	excerpt       string
	recalled      bool
	expired       bool
	sentAtMS      int64
	sentExact     string
	expiresAtMS   int64
	expiresExact  string
	ttlRemaining  string
	deliveryLabel string
	seenPeers     []messagePerson
	deliveredOnly []messagePerson
	totalReactors int
	reactorGroups []reactorEmojiGroup
	hasQuote      bool
	quoteID       string
	quoteText     string
	hasAttachment bool
}

func formatTTLRemaining(remMS int64) string {
	if remMS <= 0 {
		return "Đã hết hạn"
	}
	sec := remMS / 1000
	if sec < 60 {
		return "Còn dưới 1 phút"
	}
	mins := sec / 60
	if mins < 60 {
		return fmt.Sprintf("Còn %d phút", mins)
	}
	hours := mins / 60
	remMins := mins % 60
	if hours < 24 {
		if remMins > 0 {
			return fmt.Sprintf("Còn %d giờ %d phút", hours, remMins)
		}
		return fmt.Sprintf("Còn %d giờ", hours)
	}
	days := hours / 24
	remHours := hours % 24
	if remHours > 0 {
		return fmt.Sprintf("Còn %d ngày %d giờ", days, remHours)
	}
	return fmt.Sprintf("Còn %d ngày", days)
}

func groupReactorsByEmoji(reactors []inbox.Reactor, fallbackEmoji string, fallbackCount int) ([]reactorEmojiGroup, int) {
	if len(reactors) == 0 {
		if fallbackEmoji == "" {
			return nil, 0
		}
		n := max(1, fallbackCount)
		return []reactorEmojiGroup{{
			emoji:   fallbackEmoji,
			count:   n,
			members: []inbox.Reactor{{User: inbox.SelfReactor, Emoji: fallbackEmoji}},
		}}, n
	}
	byEmoji := make(map[string][]inbox.Reactor, 6)
	counts := make(map[string]int, 6)
	total := 0
	for _, r := range reactors {
		if r.Emoji == "" {
			continue
		}
		n := max(1, r.Count)
		byEmoji[r.Emoji] = append(byEmoji[r.Emoji], r)
		counts[r.Emoji] += n
		total += n
	}
	groups := make([]reactorEmojiGroup, 0, len(byEmoji))
	for em, list := range byEmoji {
		slices.SortFunc(list, func(a, b inbox.Reactor) int {
			if a.When != b.When {
				if a.When > b.When {
					return -1
				}
				return 1
			}
			return strings.Compare(a.User.String(), b.User.String())
		})
		groups = append(groups, reactorEmojiGroup{
			emoji:   em,
			count:   counts[em],
			members: list,
		})
	}
	slices.SortFunc(groups, func(a, b reactorEmojiGroup) int {
		if a.count != b.count {
			if a.count > b.count {
				return -1
			}
			return 1
		}
		return strings.Compare(a.emoji, b.emoji)
	})
	return groups, total
}

func formatReactorBreakdown(groups []reactorEmojiGroup) string {
	if len(groups) == 0 {
		return ""
	}
	parts := make([]string, 0, min(6, len(groups)))
	for i := 0; i < min(6, len(groups)); i++ {
		parts = append(parts, fmt.Sprintf("%s %d", groups[i].emoji, groups[i].count))
	}
	return strings.Join(parts, " · ")
}

func deliveryStatusLabel(st inbox.DeliveryStatus) string {
	switch st {
	case inbox.StatusPending:
		return "Đang gửi"
	case inbox.StatusFailed:
		return "Gửi thất bại"
	case inbox.StatusDelivered:
		return "Đã nhận"
	case inbox.StatusSeen:
		return "Đã xem"
	case inbox.StatusSent:
		return "Đã gửi"
	default:
		return "Chưa có xác nhận trong phiên này"
	}
}

func buildMessageInfoSnapshot(
	m inbox.Message,
	threadID model.ID,
	threadName string,
	selfID model.ID,
	nowMS int64,
	receiptStatus string,
	detail receiptDetail,
	reactors []inbox.Reactor,
) messageInfoSnapshot {
	expired := m.Expired || (m.Expires > 0 && m.Expires <= nowMS) || m.Text == "Tin nhắn đã hết hạn"
	recalled := m.Recalled || expired
	x := m.Details()
	c := x.Card(m)

	sender := m.Sender
	if m.Self {
		sender = "Bạn"
	} else if sender == "" {
		sender = threadName
	}
	if sender == "" {
		sender = "Thành viên"
	}

	snap := messageInfoSnapshot{
		threadID:    threadID,
		threadName:  threadName,
		msgID:       m.ID,
		globalMsgID: m.GlobalMsgID(),
		senderName:  sender,
		recalled:    recalled,
		expired:     expired,
		sentAtMS:    m.At,
		expiresAtMS: m.Expires,
	}

	if m.At > 0 {
		snap.sentExact = time.UnixMilli(m.At).Format("15:04:05 · 02/01/2006")
	}
	if m.Expires > 0 {
		snap.expiresExact = time.UnixMilli(m.Expires).Format("15:04:05 · 02/01/2006")
		snap.ttlRemaining = formatTTLRemaining(m.Expires - nowMS)
	}

	if expired {
		snap.cardType = "Tin nhắn đã hết hạn"
		snap.excerpt = "Tin nhắn đã hết hạn"
	} else if recalled {
		snap.cardType = "Tin nhắn đã được thu hồi"
		snap.excerpt = "Tin nhắn đã được thu hồi"
	} else {
		snap.cardType = cardTypeLabel(c)
		snap.excerpt = excerpt(m.Text)
		if snap.excerpt == "" && c.Title != "" {
			snap.excerpt = excerpt(c.Title)
		}
		if snap.excerpt == "" {
			snap.excerpt = snap.cardType
		}
		if m.Quote != "" && x.QuoteID != "" {
			snap.hasQuote = true
			snap.quoteID = x.QuoteID
			snap.quoteText = excerpt(m.Quote)
		}
		if x.URL != "" || c.URL != "" || m.Thumb != "" {
			snap.hasAttachment = true
		}
	}

	// Separate seen vs delivered-only member lists (excluding self).
	for uid, kind := range detail.peers {
		if uid == "" || uid == "0" || (selfID != "" && uid == selfID) {
			continue
		}
		if kind == readByPeer {
			snap.seenPeers = append(snap.seenPeers, messagePerson{uid: uid, detail: "Đã xem"})
		} else {
			snap.deliveredOnly = append(snap.deliveredOnly, messagePerson{uid: uid, detail: "Đã nhận"})
		}
	}
	slices.SortFunc(snap.seenPeers, func(a, b messagePerson) int { return strings.Compare(a.uid.String(), b.uid.String()) })
	slices.SortFunc(snap.deliveredOnly, func(a, b messagePerson) int { return strings.Compare(a.uid.String(), b.uid.String()) })

	switch {
	case len(snap.seenPeers) > 0 || detail.seen:
		snap.deliveryLabel = "Đã xem"
	case len(snap.deliveredOnly) > 0:
		snap.deliveryLabel = "Đã nhận"
	case receiptStatus != "":
		snap.deliveryLabel = receiptStatus
	default:
		snap.deliveryLabel = deliveryStatusLabel(m.EffectiveStatus())
	}

	// Per-emoji reactor groups (wiped on recalled/expired tombstones).
	if !recalled && !expired {
		snap.reactorGroups, snap.totalReactors = groupReactorsByEmoji(reactors, m.Reaction, m.ReactionCount)
	}
	return snap
}

func messageInfo(m inbox.Message) {
	if groups == nil || selected < 0 || selected >= len(groups.rows) {
		return
	}
	id := groups.rows[selected].ID
	threadName := ""
	if selected < len(people) {
		threadName = people[selected].name
	}
	var selfID model.ID
	var receiptStatus string
	var detail receiptDetail
	if online != nil {
		if online.c != nil {
			selfID = online.c.SelfID()
		}
		best := inbox.MergeStatus(m.Status, deliveryStatusFromLabel(online.receipt(id, m.ID)))
		if gid := m.GlobalMsgID(); gid != "" && gid != m.ID {
			best = inbox.MergeStatus(best, deliveryStatusFromLabel(online.receipt(id, gid)))
		}
		best = inbox.MergeStatus(best, online.threadReceiptStatus(id, m))
		receiptStatus = labelFromDeliveryStatus(best)
		detail = online.activity.byMessage[receiptKey{id, model.ID(m.ID)}]
	}
	var reactors []inbox.Reactor
	if groups.store != nil && (m.ID != "" || m.GlobalID != "") {
		reactors = groups.store.ReactorsForMessage(selected, m)
	}
	nowMS := time.Now().UnixMilli()
	snap := buildMessageInfoSnapshot(m, id, threadName, selfID, nowMS, receiptStatus, detail, reactors)

	d := newSheet("Thông tin tin nhắn", nil)
	d.add("tab-contact", snap.senderName, snap.cardType+" · "+snap.excerpt, nil)
	if snap.sentAtMS > 0 {
		d.add("outline-calendar", "Thời gian gửi", snap.sentExact, func() { calendarAt(time.UnixMilli(snap.sentAtMS)) })
	}
	if snap.msgID != "" || snap.globalMsgID != "" {
		idText := snap.msgID
		if snap.globalMsgID != "" && snap.globalMsgID != snap.msgID {
			idText = snap.msgID + " · Global " + snap.globalMsgID
		}
		copyVal := snap.globalMsgID
		if copyVal == "" {
			copyVal = snap.msgID
		}
		d.add("outline-info", "Mã tin nhắn", idText, func() {
			copyText(copyVal)
			notice("Đã sao chép mã tin nhắn")
		})
	}
	if snap.expiresAtMS > 0 {
		d.add("icon-outline-expired-time", "Tự xóa lúc", snap.expiresExact+" · "+snap.ttlRemaining, nil)
	}

	// Delivery / Seen / Delivered member lists.
	if m.Self {
		if online != nil && validID(model.ID(m.ID)) && !snap.recalled && !snap.expired && !m.Transient {
			d.add("icon-outline-sync", "Lấy trạng thái từ tài khoản", "Cập nhật danh sách đã xem và đã nhận", func() { serverReceipts(m) })
		}
		summary := snap.deliveryLabel
		if len(snap.seenPeers) > 0 || len(snap.deliveredOnly) > 0 {
			summary = fmt.Sprintf("%s · %d đã xem, %d đã nhận", snap.deliveryLabel, len(snap.seenPeers), len(snap.deliveredOnly))
		}
		d.add("outline-info", "Trạng thái gửi", summary, nil)
		if len(snap.seenPeers) > 0 {
			seenRows := slices.Clone(snap.seenPeers)
			d.add("Eye_On_24_Line", fmt.Sprintf("Đã xem (%d)", len(seenRows)), "Xem danh sách thành viên đã đọc", func() {
				showMessagePeople(fmt.Sprintf("Đã xem (%d)", len(seenRows)), seenRows, func() { messageInfo(m) })
			})
		}
		if len(snap.deliveredOnly) > 0 {
			delivRows := slices.Clone(snap.deliveredOnly)
			d.add("Duo_Check_24_Line", fmt.Sprintf("Đã nhận (%d)", len(delivRows)), "Xem danh sách thành viên đã nhận", func() {
				showMessagePeople(fmt.Sprintf("Đã nhận (%d)", len(delivRows)), delivRows, func() { messageInfo(m) })
			})
		}
	}

	// Per-emoji reactor summary and drill-down rows.
	if snap.totalReactors > 0 {
		d.add("chatbar-emoji", fmt.Sprintf("Cảm xúc (%d)", snap.totalReactors), formatReactorBreakdown(snap.reactorGroups), func() { showReactors(m) })
		for _, g := range snap.reactorGroups {
			grp := g
			d.add("chatbar-emoji", fmt.Sprintf("%s  %d lượt", grp.emoji, grp.count), "Xem người thả cảm xúc này", func() {
				showReactorsByEmoji(m, grp.emoji, func() { messageInfo(m) })
			})
		}
	}

	if snap.hasQuote {
		d.add("outline-reply", "Đi tới tin nhắn gốc", snap.quoteText, func() { jumpMessage(selected, id, snap.quoteID, "") })
	}
	if snap.hasAttachment {
		d.add("chatbar-attach", "Tệp đính kèm", "", func() { attachmentMenu(m) })
	}
	d.add("tab-msg-act", "Xem trong hội thoại", threadName, func() { jumpMessage(selected, id, m.ID, "") })
}

func reactorPeopleRows(list []inbox.Reactor) []messagePerson {
	rows := make([]messagePerson, 0, len(list))
	for _, p := range list {
		detail := p.Emoji
		if p.Count > 1 {
			detail = fmt.Sprintf("%s ×%d", p.Emoji, p.Count)
		}
		if p.When > 0 {
			detail += " · " + time.UnixMilli(p.When).Format("15:04 02/01")
		}
		rows = append(rows, messagePerson{uid: p.User, detail: detail})
	}
	return rows
}

func showReactors(m inbox.Message) {
	if m.Recalled || m.Expired || m.Expire(time.Now().UnixMilli()) {
		return
	}
	var raw []inbox.Reactor
	if groups != nil && groups.store != nil && (m.ID != "" || m.GlobalID != "") && selected >= 0 && selected < len(groups.rows) {
		raw = groups.store.ReactorsForMessage(selected, m)
	}
	grouped, total := groupReactorsByEmoji(raw, m.Reaction, m.ReactionCount)
	if len(grouped) <= 1 {
		title := "Cảm xúc"
		var rows []messagePerson
		if len(grouped) == 1 {
			title = fmt.Sprintf("Cảm xúc %s (%d)", grouped[0].emoji, grouped[0].count)
			rows = reactorPeopleRows(grouped[0].members)
		}
		showMessagePeople(title, rows, func() { messageInfo(m) })
		return
	}
	d := newSheet(fmt.Sprintf("Cảm xúc (%d)", total), func() { messageInfo(m) })
	allRows := make([]messagePerson, 0, total)
	for _, g := range grouped {
		allRows = append(allRows, reactorPeopleRows(g.members)...)
	}
	d.add("chatbar-emoji", fmt.Sprintf("Tất cả (%d)", total), formatReactorBreakdown(grouped), func() {
		showMessagePeople(fmt.Sprintf("Tất cả cảm xúc (%d)", total), allRows, func() { showReactors(m) })
	})
	for _, g := range grouped {
		grp := g
		d.add("chatbar-emoji", fmt.Sprintf("%s  (%d)", grp.emoji, grp.count), "Xem danh sách theo biểu cảm", func() {
			showMessagePeople(fmt.Sprintf("Cảm xúc %s (%d)", grp.emoji, grp.count), reactorPeopleRows(grp.members), func() { showReactors(m) })
		})
	}
}

func showReactorsByEmoji(m inbox.Message, emoji string, back func()) {
	if m.Recalled || m.Expired || m.Expire(time.Now().UnixMilli()) {
		return
	}
	var raw []inbox.Reactor
	if groups != nil && groups.store != nil && (m.ID != "" || m.GlobalID != "") && selected >= 0 && selected < len(groups.rows) {
		raw = groups.store.ReactorsForMessage(selected, m)
	}
	grouped, _ := groupReactorsByEmoji(raw, m.Reaction, m.ReactionCount)
	for _, g := range grouped {
		if g.emoji == emoji {
			showMessagePeople(fmt.Sprintf("Cảm xúc %s (%d)", g.emoji, g.count), reactorPeopleRows(g.members), back)
			return
		}
	}
	showMessagePeople("Cảm xúc "+emoji, nil, back)
}

func showMessagePeople(title string, rows []messagePerson, back func()) {
	d := newSheet(title, back)
	d.hint, d.search = "Tìm theo tên", true
	if len(rows) == 0 {
		d.add("outline-info", "Chưa có thông tin trong phiên này", "", nil)
		return
	}
	names := make(map[model.ID]string)
	avatars := make(map[model.ID]string)
	if groups != nil {
		for i, r := range groups.rows {
			if r.Direct && i < len(people) {
				uid := model.ID(strings.TrimPrefix(r.ID.String(), "u"))
				names[uid] = people[i].name
				if r.Avatar != "" {
					avatars[uid] = r.Avatar
				}
			}
		}
	}
	missing := make(map[model.ID][]int)
	var ids []model.ID
	seenMissing := make(map[model.ID]bool)
	for _, r := range rows {
		name := names[r.uid]
		avatar := avatars[r.uid]
		if avatar == "" && groups != nil && groups.senderPhotos != nil {
			avatar = groups.senderPhotos[r.uid.String()]
		}
		if avatar == "" && online != nil {
			avatar = online.senderPhoto(r.uid.String())
		}
		if r.uid == inbox.SelfReactor {
			name = "Bạn"
		}
		if name == "" {
			name = "Thành viên"
			if validID(r.uid) {
				rowIdx := len(d.rows)
				missing[r.uid] = append(missing[r.uid], rowIdx)
				if !seenMissing[r.uid] && len(ids) < 32 {
					seenMissing[r.uid] = true
					ids = append(ids, r.uid)
				}
			}
		}
		d.rows = append(d.rows, sheetRow{
			title:  name,
			detail: r.detail,
			image:  avatar,
			icon:   "tab-contact",
		})
	}
	if len(ids) == 0 || online == nil {
		return
	}
	d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
		raw, e := c.Profile.GetMiniProfiles(ctx, ids)
		if e != nil {
			return nil, nil
		}
		resolved := memberProfiles(raw, ids)
		return func() {
			for id, p := range resolved {
				for _, idx := range missing[id] {
					if idx >= 0 && idx < len(d.rows) {
						if p.name != "" {
							d.rows[idx].title = p.name
						}
						if p.avatar != "" {
							d.rows[idx].image = p.avatar
						}
					}
				}
			}
		}, nil
	})
}
