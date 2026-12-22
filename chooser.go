package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// Keep the original slot order while a picker is open. Incoming messages
// reorder the sidebar and must never change the target under the pointer.
type listChooser struct {
	order, matches             []int
	label                      func(int) string
	choose                     func(int)
	icon, hint, query, preedit string
	x, y, start                int
}

var chooser *listChooser

const choiceRows = 10

func choiceCapacity() int { return min(choiceRows, max(1, menuCapacity()-1)) }

func (c *listChooser) filter() {
	raw := strings.TrimSpace(c.query)
	qLower := strings.ToLower(raw)
	qFold := searchFold(raw)
	c.matches = c.matches[:0]
	for _, slot := range c.order {
		lbl := c.label(slot)
		if qLower == "" || strings.Contains(strings.ToLower(lbl), qLower) || (qFold != "" && strings.Contains(searchFold(lbl), qFold)) {
			c.matches = append(c.matches, slot)
		}
	}
	c.start = 0
	c.show()
}

func (c *listChooser) show() {
	c.showWithHover(-1, -1, false)
}

func (c *listChooser) showWithHover(mouseX, mouseY int, preserveMouse bool) {
	limit := choiceCapacity()
	c.start = max(0, min(c.start, len(c.matches)-limit))
	end := min(c.start+limit, len(c.matches))
	label := c.query + c.preedit
	if label == "" {
		label = c.hint
	}
	var b menuBuilder
	// Search header row is strictly non-clickable/disabled (P-05).
	b.addDisabled("outline-search", label, nil)
	for _, slot := range c.matches[c.start:end] {
		s := slot
		b.add(c.icon, c.label(s), func() { c.choose(s) })
	}
	if len(c.matches) == 0 {
		// Empty-result placeholder row is strictly non-clickable/disabled (P-05).
		b.addDisabled("", "Không có kết quả", nil)
	}
	popupChooser(c, c.x, c.y, b.items)
	if preserveMouse {
		// Wheel scroll keeps hover under cursor instead of resetting activeItem = 1.
		activeItem = menuHit(mouseX, mouseY)
		return
	}
	if len(c.matches) > 0 {
		activeItem = 1
	} else {
		activeItem = -1
	}
}

func (c *listChooser) move(step int) {
	limit := choiceCapacity()
	if len(c.matches) == 0 {
		return
	}
	idx := max(0, min(len(c.matches)-1, c.start+max(0, activeItem-1)+step))
	if idx < c.start || idx >= c.start+limit {
		c.start = max(0, idx-limit+1)
		if step < 0 {
			c.start = idx
		}
		c.show()
	}
	activeItem = idx - c.start + 1
}

func (c *listChooser) setComposition(text string, _, _ int) bool {
	text = strings.NewReplacer("\r", "", "\n", " ", "\t", " ").Replace(text)
	if !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return false
	}
	if c.preedit == text {
		return false
	}
	c.preedit = text
	c.show()
	return true
}

func (c *listChooser) text(s string) {
	c.preedit = ""
	s = strings.NewReplacer("\r", "", "\n", " ", "\t", " ").Replace(s)
	if s == "" || !utf8.ValidString(s) || strings.ContainsRune(s, 0) {
		return
	}
	if len(c.query)+len(s) <= 120 {
		c.query += s
		c.filter()
	}
}

func (c *listChooser) key(code int, ctrl bool) bool {
	if code == 27 && c.preedit != "" {
		c.preedit = ""
		c.show()
		return true
	}
	switch code {
	case 8:
		c.preedit = ""
		deleteLast(&c.query)
		c.filter()
	case keyHome:
		c.move(-len(c.matches))
	case keyEnd:
		c.move(len(c.matches))
	case 1073741899:
		c.move(-choiceCapacity())
	case 1073741902:
		c.move(choiceCapacity())
	case 1073741906:
		c.move(-1)
	case 1073741905:
		c.move(1)
	case 118:
		if ctrl {
			c.text(clipboard())
		}
	case 13:
		if len(c.matches) == 0 {
			return true
		}
		if activeItem < 1 {
			activeItem = 1
		}
		return false
	case 27:
		return false
	}
	return true
}

func forwardMenu(m inbox.Message, x, y int) {
	if groups == nil || selected < 0 || selected >= len(groups.rows) {
		return
	}
	srcID := groups.rows[selected].ID
	if blockSharingActive(srcID) {
		notice(blockSharingBlockedNotice)
		return
	}
	if !canForwardMessage(m, false, time.Now().UnixMilli()) {
		notice("Không thể chuyển tiếp tin nhắn này")
		return
	}
	order := make([]int, 0, len(groups.order))
	for _, i := range groups.order {
		if i != selected && i < len(groups.rows) && !hiddenChat(groups.rows[i].ID) && !groups.rows[i].Left {
			order = append(order, i)
		}
	}
	if len(order) == 0 {
		notice("Chưa có hội thoại khác")
		return
	}
	pick := func(i int) {
		if i < 0 || i >= len(groups.rows) || i >= len(people) || groups.rows[i].Left {
			return
		}
		if blockSharingActive(srcID) {
			notice(blockSharingBlockedNotice)
			return
		}
		name := people[i].name
		if online != nil {
			r := groups.rows[i]
			op, _, err := buildForwardOperation(r, m)
			if err != nil {
				notice("Không thể chuyển tiếp tin nhắn này")
				return
			}
			preview := m.Text
			if preview == "" {
				preview = m.Card().Title
			}
			confirm("Chuyển tiếp tin nhắn", "Gửi nội dung này tới "+name+"?\n\n"+preview, func() {
				if online != nil {
					online.submit(op)
				}
			})
		} else if local != nil && local.forwardMessage(i, m) {
			notice("Đã chuyển tiếp tới " + name)
		}
	}
	showChoices(x, y, order, "Share_24_Line", "Tìm người nhận", func(i int) string { return people[i].name }, pick)
}

func fetchOffPageMessages(ctx context.Context, c *zalo.Client, id model.ID, mid string) ([]inbox.Message, int, bool) {
	if c == nil || id == "" || mid == "" {
		return nil, -1, false
	}
	var raw json.RawMessage
	var err error
	raw, err = c.Cloud.RangeGetV2(ctx, map[string]any{
		"groupId":     id.StripGroupPrefix(),
		"globalMsgId": mid,
		"count":       50,
		"msgJump":     1,
	})
	if err != nil {
		raw, err = c.Group.GetHistory(ctx, id, mid, 32)
		if err != nil {
			return nil, -1, false
		}
	}
	page, ok := decodeHistory(raw, c.SelfID(), id)
	if !ok || len(page) == 0 {
		return nil, -1, false
	}
	idx := -1
	for j, m := range page {
		if m.ID == mid {
			idx = j
			break
		}
	}
	if idx < 0 {
		return nil, -1, false
	}
	return page, idx, true
}

func jumpToMessage(slot int, id model.ID, mid, fallback string) {
	if groups == nil || slot < 0 || slot >= len(groups.rows) || groups.rows[slot].ID != id {
		notice("Hội thoại đã thay đổi")
		return
	}
	if !chatAccess(id) {
		notice("Mở khóa hội thoại trước khi xem tin nhắn")
		return
	}
	now := time.Now().UnixMilli()
	if slot == selected && mid != "" {
		for j, m := range groups.page {
			if m.ID == mid && messageSearchable(m, now) {
				dismissSheet()
				groups.pageOffset = j
				groups.highlight(mid)
				return
			}
		}
		for j, m := range groups.history {
			if m.ID == mid && messageSearchable(m, now) {
				dismissSheet()
				groups.page = slices.Clone(groups.history)
				groups.pageOffset = j
				groups.detached = true
				groups.highlight(mid)
				return
			}
		}
	}
	if local != nil {
		jumpMessage(slot, id, mid, fallback)
		return
	}
	if online == nil || mid == "" || online.archive != nil {
		jumpMessage(slot, id, mid, fallback)
		return
	}
	row := groups.rows[slot]
	if online.c == nil || row.Direct || row.Left || !validID(model.ID(mid)) {
		jumpMessage(slot, id, mid, fallback)
		return
	}
	d := sheet
	if d == nil {
		d = newSheet("Đi tới tin nhắn gốc", nil)
	}
	n := online
	d.asyncFor(false, 12*time.Second, func(ctx context.Context, c *zalo.Client) (func(), error) {
		page, idx, ok := fetchOffPageMessages(ctx, c, id, mid)
		return func() {
			if online != n || groups == nil || slot < 0 || slot >= len(groups.rows) || groups.rows[slot].ID != id || !chatAccess(id) {
				dismissSheet()
				return
			}
			if !ok {
				dismissSheet()
				if fallback != "" {
					confirm("Tin nhắn đã ghim", fallback, nil)
				} else {
					notice("Không tìm được tin nhắn gốc")
				}
				return
			}
			dismissSheet()
			focusConversation(slot)
			if groups.store != nil {
				groups.store.ApplyChanges(slot, page)
			}
			groups.page = page
			groups.history = mergeHistory(groups.history, page)
			groups.pageOffset = idx
			groups.detached = true
			groups.highlight(mid)
		}, nil
	})
}

func reorderBoardPin(ctx context.Context, c *zalo.Client, row inbox.Row, topics []boardTopic, version int64, fromIdx, toIdx int) ([]boardTopic, error) {
	if fromIdx < 0 || fromIdx >= len(topics) || toIdx < 0 || toIdx >= len(topics) {
		return nil, errors.New("pin index out of range")
	}
	if row.Left {
		return nil, errors.New("left group")
	}
	reordered := slices.Clone(topics)
	if fromIdx != toIdx {
		item := reordered[fromIdx]
		reordered = slices.Delete(reordered, fromIdx, fromIdx+1)
		reordered = slices.Insert(reordered, toIdx, item)
	}
	refs := make([]map[string]any, 0, len(reordered))
	for _, t := range reordered {
		if !validID(t.ID) {
			return nil, fmt.Errorf("invalid topic id %q", t.ID)
		}
		refs = append(refs, map[string]any{"topicId": t.ID, "topicType": t.Kind})
	}
	if c == nil {
		return nil, zalo.ErrNotAuthenticated
	}
	if row.Direct {
		payload := map[string]any{
			"conversationId": strings.TrimPrefix(row.ID.String(), "u"),
			"version":        version,
			"topics":         refs,
		}
		if _, err := c.Board.ReorderFriendBoard(ctx, payload); err != nil {
			return nil, err
		}
		return reordered, nil
	}
	if _, err := c.Board.UpdatePinOrder(ctx, row.ID, refs, int(version)); err != nil {
		return nil, err
	}
	return reordered, nil
}

func unpinBoardIndices(ctx context.Context, c *zalo.Client, row inbox.Row, topics []boardTopic, version int64, indices []int) ([]boardTopic, error) {
	if row.Left {
		return nil, errors.New("left group")
	}
	if c == nil {
		return nil, zalo.ErrNotAuthenticated
	}
	picked := make(map[int]bool, len(indices))
	var refs []map[string]any
	for _, idx := range indices {
		if idx < 0 || idx >= len(topics) || picked[idx] {
			continue
		}
		t := topics[idx]
		if !validID(t.ID) {
			return nil, fmt.Errorf("invalid topic id %q", t.ID)
		}
		picked[idx] = true
		refs = append(refs, map[string]any{"topicId": t.ID, "topicType": t.Kind})
	}
	if len(refs) == 0 {
		return slices.Clone(topics), nil
	}
	if row.Direct {
		payload := map[string]any{
			"conversationId": strings.TrimPrefix(row.ID.String(), "u"),
			"version":        version,
			"topics":         refs,
		}
		if _, err := c.Board.MultiUnpinFriendBoard(ctx, payload); err != nil {
			return nil, err
		}
	} else {
		payload := map[string]any{
			"grid":         row.ID.StripGroupPrefix(),
			"topics":       refs,
			"boardVersion": version,
		}
		if _, err := c.Board.MultiUnpin(ctx, payload); err != nil {
			return nil, err
		}
	}
	remaining := make([]boardTopic, 0, len(topics)-len(picked))
	for j, t := range topics {
		if !picked[j] {
			remaining = append(remaining, t)
		}
	}
	return remaining, nil
}

func openPins() {
	if groups == nil || len(groups.board) == 0 {
		notice("Chưa có tin nhắn ghim")
		return
	}
	board := slices.Clone(groups.board)
	order := make([]int, len(board))
	for i := range order {
		order[i] = i
	}
	pick := func(i int) {
		m := board[i]
		for j, current := range groups.board {
			if current.ID == m.ID && current.TopicID == m.TopicID && (m.ID != "" || j == i) {
				boardIndex = j
				if online != nil && current.ID == "" {
					if selected >= 0 && selected < len(groups.rows) {
						managePins(selected)
					}
					return
				}
				if selected >= 0 && selected < len(groups.rows) && (local != nil || online != nil) {
					jumpToMessage(selected, groups.rows[selected].ID, current.ID, current.Text)
				} else {
					confirm("Tin nhắn đã ghim", current.Text, nil)
				}
				return
			}
		}
		notice("Tin nhắn này không còn được ghim")
	}
	showChoices(split()-260, top+54, order, "Pin_24_Line", "Tìm tin đã ghim", func(i int) string { return board[i].Text }, pick)
}

func showChoices(x, y int, order []int, icon, hint string, label func(int) string, pick func(int)) {
	if len(order) <= 12 {
		var b menuBuilder
		for _, i := range order {
			slot := i
			b.add(icon, label(slot), func() { pick(slot) })
		}
		popupStyled(x, y, b.items)
		return
	}
	c := &listChooser{x: x, y: max(titleH, min(y, H-(choiceCapacity()+1)*menuPitch-18)), order: order, label: label, choose: pick, icon: icon, hint: hint}
	c.filter()
}

func closeMenu() {
	if menuKindTag == "settings" && navPopover == "settings" {
		navPopover = ""
	}
	menuStart = 0
	menuItems = nil
	menuMeta = nil
	menuBoxW = menuW
	menuFixedH = 0
	menuFixedForH = 0
	menuOpenSubIdx = -1
	menuSubStack = nil
	menuKindTag = ""
	chooser = nil
	activeItem = -1
}
