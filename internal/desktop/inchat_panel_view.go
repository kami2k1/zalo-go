package desktop

import (
	"sort"
	"time"
	"unicode/utf8"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
	"zalo-go/internal/search"
)

const (
	inChatRowH   = 68
	inChatTitleH = 36
	inChatMoreH  = 40
)

type inChatGeometry struct {
	modern                                    bool
	mini                                      bool
	bar, input, close, sender, date, up, down shellRect
}

type inChatSidebar struct {
	bounds, body shellRect
	total        int
	rows         []inChatResultRow
}

type inChatResultRow struct {
	start, height int
	label, mid    string
	index         int
	file, more    bool
}

func (b *inChatSidebar) scrollTo(index, scroll int) int {
	for _, row := range b.rows {
		if row.mid != "" && row.index == index {
			return max(0, max(row.start+row.height-b.body.H, min(scroll, row.start)))
		}
	}
	return scroll
}

func inChatVisible() bool {
	return searchInChat && !screenLock.open() && !selectedBlocked() && selectedPopout() == nil &&
		groups != nil && selected >= 0 && selected < len(groups.rows) && len(people) > 0 &&
		(inChatIsChild() || !isFullWidthNavTab(currentNavTab()) && (!isCompactLayout(W) || compactShowChat))
}

func (p *inChatPanelState) layout() inChatGeometry {
	if !p.ui.LegacyUX {
		return p.modernLayout()
	}
	x, y, right := chatLeft(), mainContentTopY()+headerH, split()
	if inChatIsChild() {
		x, y, right = 0, top, W
	}
	g := inChatGeometry{mini: inChatIsChild() || isCompactLayout(W) || currentNavTab() != TabMessages}
	w := max(0, right-x)
	g.bar = shellRect{x, y, w, 80}
	pad := min(16, w/20)
	g.close = shellRect{right - pad - 58, y + 6, 58, 30}
	g.input = shellRect{x + pad, y + 6, max(0, w-pad*2-66), 30}
	end := right - pad
	if g.mini && p.ui.MiniJump && w >= 366 {
		g.down = shellRect{end - 28, y + 45, 28, 28}
		g.up = shellRect{end - 56, y + 45, 28, 28}
		end -= 60
	}
	start := x + pad
	if end-start >= 277 {
		start += 64
	}
	if !p.filters.hideSender {
		fw := min(145, max(0, (end-start-8)/2))
		g.sender = shellRect{start, y + 47, fw, 26}
		start += fw + 8
	}
	g.date = shellRect{start, y + 47, min(max(0, end-start), 157), 26}
	return g
}

func inChatSearchInput() (shellRect, string) {
	if inChatPanel.filters.active == inChatDatePicker {
		c := &inChatPanel.filters.dates
		if c.v2 && c.typing {
			return c.fields[c.active], c.edit.text
		}
		return shellRect{}, ""
	}
	if inChatPanel.filters.active == inChatSenderPicker && inChatPanel.filters.input.W > 0 {
		return inChatPanel.filters.input, inChatPanel.filters.needle
	}
	return inChatPanel.layout().input, findText
}

func (p *inChatPanelState) side(g inChatGeometry) inChatSidebar {
	b := inChatSidebar{rows: p.sidebar.rows, total: p.sidebar.total}
	if p.reflow || b.rows == nil && p.count() > 0 || g.modern && p.sidebar.bounds.W != g.bar.W {
		p.reflow = false
		b.rows = b.rows[:0]
		b.total = 0
		add := func(r inChatResultRow) {
			r.start = b.total
			b.rows = append(b.rows, r)
			b.total += r.height
		}
		for i, items := range [][]inbox.Message{p.result.Messages, p.result.Files} {
			if len(items) == 0 {
				continue
			}
			label, offset, more := "Tin nhắn", 0, p.result.MoreMessages
			if i == 1 {
				label, offset, more = "File", len(p.result.Messages), p.result.MoreFiles
				if offset > 0 {
					if g.modern {
						b.total += 8
					} else {
						b.total++
					}
				}
			}
			add(inChatResultRow{label: label, height: inChatTitleH})
			for j := range items {
				height := inChatRowH
				chars := max(8, (g.bar.W-82)/9)
				if g.modern && i == 0 && (len(items[j].Text) > chars*4 || utf8.RuneCountInString(items[j].Text) > chars) {
					height = inChatLongRowH
				}
				add(inChatResultRow{mid: items[j].ID, index: offset + j, file: i == 1, height: height})
			}
			if more && (!g.modern || i == 1 || len(p.result.Files) > 0) {
				h := inChatMoreH
				if g.modern {
					h = inChatWideMoreH
				}
				add(inChatResultRow{more: true, file: i == 1, height: h})
			}
		}
	}
	if g.modern {
		b.bounds = shellRect{g.bar.X, g.bar.Y, g.bar.W, max(0, H-g.bar.Y)}
		b.body = shellRect{g.bar.X, g.bar.bottom(), g.bar.W, max(0, H-g.bar.bottom())}
	} else if g.mini {
		if p.collapsed || !p.hasFilter() {
			return b
		}
		h := min(b.total, 200)
		if p.count() == 0 {
			if p.pending != nil || !p.due.IsZero() {
				h = 140
			} else {
				h = 100
			}
		}
		b.bounds = shellRect{g.bar.X, g.bar.bottom(), g.bar.W, min(h, max(0, H-g.bar.bottom()))}
		b.body = b.bounds
	} else {
		topY := mainContentTopY()
		b.bounds = shellRect{navW, topY, navEnd - navW, max(0, H-topY)}
		b.body = shellRect{navW, topY + 100, navEnd - navW, max(0, H-topY-100)}
	}
	return b
}

func (p *inChatPanelState) interactive() bool {
	if !inChatVisible() || sheet != nil || social != nil || modalTitle != "" || crop != nil || !inChatIsChild() && (mainPhotoOverlayOpen() || settingsModalOpen() || shortcutsModalOpen() || todoModalOpen() || bizOverlayOpen() || anyWave5PopoverOpen()) || !p.bind() {
		return false
	}
	// SDL can dispatch a second click in the same batch as Ctrl+Shift+F or
	// a resize, before the new panel has had its first presentation.
	g := p.layout()
	if p.reflow || p.controls != g || !g.mini && p.sidebar.bounds.H == 0 {
		p.controls, p.sidebar = g, p.side(g)
	}
	return true
}

func inChatSearchCovers(x, y int) bool {
	p := &inChatPanel
	return p.interactive() && (p.controls.bar.contains(x, y) || p.sidebar.bounds.contains(x, y) || p.filters.bounds.contains(x, y) || p.backdrop(x, y))
}

func inChatSearchClick(x, y int) bool {
	p := &inChatPanel
	if !p.interactive() {
		return false
	}
	g := p.controls
	if p.filters.active != "" {
		if p.filters.bounds.contains(x, y) {
			p.pickAt(x, y)
			return true
		}
		p.filters.close()
		if !g.bar.contains(x, y) {
			return true
		}
	}
	if g.bar.contains(x, y) {
		focus = "find"
		p.selectAll = false
		switch {
		case g.close.contains(x, y):
			closeChatSearch()
		case g.input.contains(x, y):
			p.collapsed = false
			if x >= g.input.right()-25 && findText != "" {
				findText, findPreedit = "", ""
				p.changed(time.Now())
			} else {
				p.editField(false).place(g.input, x)
			}
		case g.sender.contains(x, y):
			if x >= g.sender.right()-23 && p.filter.Sender != "" {
				p.pickSender(personChoice{})
			} else {
				p.filters.open(inChatSenderPicker)
			}
		case g.date.contains(x, y):
			if x >= g.date.right()-23 && (p.filter.StartMS != 0 || p.filter.EndMS != 0) {
				p.pickDates(0, 0)
			} else {
				p.openDates(inChatDatePickerFlags())
			}
		case g.up.contains(x, y):
			if p.count() > 1 && p.chosen != p.lastID() {
				p.step(1)
			}
		case g.down.contains(x, y):
			if p.count() > 1 && p.chosen != "" && p.chosen != p.firstID() {
				p.step(-1)
			}
		}
		return true
	}
	if !p.sidebar.bounds.contains(x, y) {
		if p.backdrop(x, y) {
			p.dismiss()
			return true
		}
		return false
	}
	if p.sidebar.body.contains(x, y) {
		offset := y - p.sidebar.body.Y + p.scroll
		for _, r := range p.sidebar.rows {
			if offset < r.start || offset >= r.start+r.height {
				continue
			}
			if r.more {
				p.load(r.file)
			} else if r.mid != "" {
				p.jump(r.mid)
			}
			break
		}
	}
	return true
}

func (p *inChatPanelState) firstID() string { m, _ := p.row(0); return m.ID }
func (p *inChatPanelState) lastID() string  { m, _ := p.row(p.count() - 1); return m.ID }

func inChatSearchRightClick(x, y int) bool {
	if !inChatSearchCovers(x, y) {
		return false
	}
	c := &inChatPanel.filters.dates
	dates := inChatPanel.filters.active == inChatDatePicker
	if !dates && inChatPanel.filters.active == "" && inChatPanel.backdrop(x, y) {
		inChatPanel.dismiss()
		return true
	}
	if dates && c.v2 {
		for side, r := range c.fields {
			if r.contains(x, y) && (!c.typing || c.active != side) {
				c.focusField(side, x)
			}
		}
	}
	r, input := inChatSearchInput()
	if !r.contains(x, y) {
		return true
	}
	focus = "find"
	id, child, which := inChatPanel.id, childChatContext, inChatPanel.filters.active
	side := c.active
	valid := func() bool {
		return child == childChatContext && id == inChatPanel.id && inChatPanel.current() && inChatPanel.filters.active == which && (!dates || side == inChatPanel.filters.dates.active)
	}
	// Resolve the current window at activation. The main and popout editors
	// share the SDL globals only for the duration of one dispatched event.
	var e *draftEditor
	if dates {
		e = &c.edit
	} else {
		e = &inChatPanel.editField(which == inChatSenderPicker).draftEditor
	}
	a, b := e.span()
	selection := e.part(a, b)
	openTextInputContextMenu("find", x, y, selection != "", input != "", clipboardHasText(), false,
		func() {
			if valid() && copyText(selection) {
				inChatSearchKey(8, false, false, false)
			}
		},
		func() {
			if valid() {
				copyText(selection)
			}
		},
		func() {
			if valid() {
				pasteFindClipboard()
			}
		},
		func() {
			if valid() {
				inChatSearchKey('a', true, false, false)
			}
		})
	return true
}

func inChatSearchWheel(x, y, ticks, pixels int) bool {
	p := &inChatPanel
	if !inChatSearchCovers(x, y) {
		return false
	}
	if pixels == 0 {
		pixels = ticks * timelineWheelPixels
	}
	if p.filters.active != "" {
		if p.filters.bounds.contains(x, y) && p.filters.active == inChatSenderPicker {
			p.filters.scroll = min(p.filters.maxScroll, max(0, p.filters.scroll-pixels))
		}
		return true
	}
	if !p.sidebar.body.contains(x, y) {
		return true
	}
	maxScroll := max(0, p.sidebar.total-p.sidebar.body.H)
	p.scroll = min(maxScroll, max(0, p.scroll-pixels))
	if pixels < 0 && p.scroll == maxScroll && p.pending == nil {
		if len(p.result.Files) == 0 && p.result.MoreMessages {
			p.load(false)
		}
		if !p.controls.modern && len(p.result.Messages) == 0 && p.result.MoreFiles {
			p.load(true)
		}
	}
	return true
}

func inChatHovered(r shellRect) bool {
	return pointerInWindow && r.contains(pointerX, pointerY) && len(menuItems) == 0
}

func drawInChatSearchPanel() {
	p := &inChatPanel
	inChatSearchCard = shellRect{}
	if !inChatVisible() || !p.bind() {
		return
	}
	p.validateResults(time.Now(), false)
	g := p.layout()
	p.controls = g
	p.sidebar = p.side(g)
	p.scroll = min(max(0, p.sidebar.total-p.sidebar.body.H), max(0, p.scroll))
	inChatSearchCard = p.sidebar.bounds
	if g.bar.W <= 0 || g.bar.Y >= H {
		return
	}
	if g.modern {
		p.drawResults()
		p.drawModernBar()
		p.drawPicker()
		return
	}
	t := theme
	a := g.bar
	clipPush(a.X, a.Y, a.W, a.H)
	fill(a.X, a.Y, a.W, a.H, t.bg)
	fill(a.X, a.Y, a.W, 1, t.line)
	drawInChatInput(g.input, findText, "Tìm tin nhắn", p.filters.active == "")
	if inChatHovered(g.close) {
		box(g.close.X, g.close.Y, g.close.W, g.close.H, 15, t.hover)
	}
	center(g.close.cx(), g.close.cy(), 14, "Đóng", t.fg, 1)
	first := g.sender
	if first.W == 0 {
		first = g.date
	}
	if first.X-g.input.X >= 64 {
		str(g.input.X, first.cy(), 12, "Lọc theo:", t.fg, 1)
	}
	if g.sender.W > 0 {
		name := "Người gửi"
		if p.filter.Sender != "" {
			name = p.filters.senderName
		}
		drawInChatChip(g.sender, name, p.filter.Sender != "")
	}
	drawInChatChip(g.date, p.dateLabel(), p.filter.StartMS != 0 || p.filter.EndMS != 0)
	if g.up.W > 0 {
		up, down := t.soft, t.soft
		if p.count() > 1 && p.chosen != p.lastID() {
			up = t.fg
		}
		if p.count() > 1 && p.chosen != "" && p.chosen != p.firstID() {
			down = t.fg
		}
		ico("caret-up", g.up.cx(), g.up.cy(), 14, up)
		ico("caret-down", g.down.cx(), g.down.cy(), 14, down)
	}
	fill(a.X, a.bottom()-1, a.W, 1, t.line)
	clipPop()
	p.drawResults()
	p.drawPicker()
}

func (e *inChatEdit) measure(r shellRect, pre string) (left, caret int) {
	w := max(1, r.W-56)
	head := width(e.part(0, e.head), 14, 0)
	preW := width(pre, 14, 0)
	e.offset = min(max(0, width(e.text, 14, 0)+preW-w), max(head+preW-w, min(e.offset, head)))
	return r.X + 30 - e.offset, r.X + 30 - e.offset + head + preW
}

func (e *inChatEdit) place(r shellRect, x int) {
	findPreedit = ""
	left, _ := e.measure(r, "")
	i := sort.Search(e.end(), func(j int) bool {
		return width(e.part(0, j), 14, 0)+width(e.part(0, j+1), 14, 0) > 2*(x-left)
	})
	e.move(i, false)
}

func drawInChatInput(r shellRect, value, hint string, active bool) {
	if r.W <= 0 {
		return
	}
	t := theme
	clipPush(r.X, r.Y, r.W, r.H)
	defer clipPop()
	box(r.X, r.Y, r.W, r.H, r.H/2, t.subtle)
	ico("outline-search", r.X+16, r.cy(), 16, t.sub)
	if value != "" {
		ico("Close_24_Line", r.right()-14, r.cy(), 14, t.sub)
	}
	x, w := r.X+30, max(1, r.W-56)
	clipPush(x, r.Y, w+1, r.H)
	defer clipPop()
	editing := active && focus == "find"
	pre := ""
	if editing {
		pre = findPreedit
	}
	e := inChatPanel.editField(active && inChatPanel.filters.active == inChatSenderPicker)
	left, caret := e.measure(r, pre)
	if value == "" && pre == "" {
		str(x, r.cy(), 14, hint, t.soft, 0)
	}
	if a, b := e.span(); editing && a != b {
		l := width(e.part(0, a), 14, 0)
		fill(left+l, r.cy()-10, max(1, width(e.part(0, b), 14, 0)-l), 20, chromeTokens().selectionBG)
	}
	if pre != "" {
		preW := width(pre, 14, 0)
		str(left, r.cy(), 14, e.part(0, e.head), t.fg, 0)
		str(caret-preW, r.cy(), 14, pre, t.fg, 0)
		fill(caret-preW, r.cy()+9, max(1, preW), 1, t.accent)
		str(caret, r.cy(), 14, e.part(e.head, e.end()), t.fg, 0)
	} else {
		str(left, r.cy(), 14, value, t.fg, 0)
	}
	if editing {
		fill(caret, r.cy()-9, 1, 18, t.fg)
	}
}

func drawInChatChip(r shellRect, label string, active bool) {
	if r.W < 24 {
		return
	}
	bg, fg, icon := theme.subtle, theme.fg, "caret-down"
	if active {
		bg, fg, icon = theme.infoBg, theme.accent, "Close_24_Line"
	} else if inChatHovered(r) {
		bg = theme.hover
	}
	box(r.X, r.Y, r.W, r.H, 13, bg)
	str(r.X+10, r.cy(), 13, trim(label, r.W-32, 13, 0), fg, 0)
	ico(icon, r.right()-13, r.cy(), 12, fg)
}

func (p *inChatPanelState) drawResults() {
	b, t := p.sidebar, theme
	r := b.bounds
	if r.W <= 0 || r.H <= 0 {
		return
	}
	if p.controls.mini {
		shadowBox(r.X, r.Y, r.W, r.H, 1, shadowOverlay)
	}
	clipPush(r.X, r.Y, r.W, r.H)
	defer clipPop()
	fill(r.X, r.Y, r.W, r.H, t.bg)
	fill(r.right()-1, r.Y, 1, r.H, t.line)
	if p.controls.modern {
		fill(r.X, r.Y, 1, r.H, t.line)
	} else if !p.controls.mini {
		str(r.X+12, r.Y+26, 16, "Kết quả tìm kiếm", t.fg, 1)
		label := "Danh sách kết quả phù hợp trong hội thoại"
		if !p.hasFilter() {
			label = "Nhập nội dung cần tìm trong hội thoại"
		}
		for i, s := range wrapText(label, r.W-24, 2) {
			str(r.X+12, r.Y+52+i*20, 14, s, t.fg, 0)
		}
	}
	if p.count() == 0 {
		if p.controls.modern {
			p.drawModernEmpty()
			return
		}
		if p.pending != nil || !p.due.IsZero() {
			y := min(r.bottom()-22, b.body.Y+66)
			ico("icon-outline-sync", r.cx(), y-28, 24, t.accent)
			center(r.cx(), y, 14, "Đang tìm kiếm...", t.sub, 0)
			return
		}
		y := b.body.Y + 32
		if !p.controls.mini {
			size := min(160, max(0, b.body.H-135))
			if size > 30 {
				y = b.body.Y + min(80, max(8, b.body.H-size-105))
				if !drawPCAsset("search_empty_keyword_state.png", r.cx()-size/2, y, size, size*311/300) {
					ico("outline-search", r.cx(), y+size/2, 42, t.border)
				}
				y += size + 40
			}
		}
		if p.result.Err != nil {
			center(r.cx(), y, 14, "Không tìm được trong lịch sử trên máy", t.err, 0)
		} else if p.hasFilter() {
			center(r.cx(), y, 14, "Không tìm thấy kết quả", t.fg, 1)
			center(r.cx(), y+23, 13, "Vui lòng thử lại từ khóa khác", t.sub, 0)
		}
		return
	}
	if b.body.H <= 0 {
		return
	}
	clipPush(b.body.X, b.body.Y, b.body.W, b.body.H)
	first := sort.Search(len(b.rows), func(i int) bool { return b.rows[i].start+b.rows[i].height > p.scroll })
	for _, row := range b.rows[first:] {
		y := b.body.Y + row.start - p.scroll
		if y+row.height <= b.body.Y {
			continue
		}
		if y >= b.body.bottom() {
			break
		}
		hit := shellRect{r.X, y, r.W, row.height}
		switch {
		case row.label != "":
			if p.controls.modern {
				if row.start > 0 {
					fill(r.X, y-8, r.W, 8, t.subtle)
				}
				str(r.X+16, y+25, 13, row.label, t.fg, 1)
			} else {
				str(r.X+12, hit.cy(), 14, row.label, t.sub, 1)
			}
		case row.more:
			bg := t.subtle
			if inChatHovered(hit) {
				bg = t.hover
			}
			cy := hit.cy()
			if p.controls.modern {
				box(r.X+16, y+8, r.W-32, 32, 6, bg)
				cy = y + 24
			} else {
				box(r.X+12, y+6, r.W-24, 28, 5, bg)
			}
			if p.pending != nil && (!p.controls.modern || p.loading && p.loadingFiles == row.file) {
				ico("icon-outline-sync", hit.cx(), cy, 18, t.sub)
			} else {
				center(hit.cx(), cy, 13, "Xem thêm", t.fg, 1)
			}
		default:
			if m, ok := p.row(row.index); ok {
				if p.controls.modern {
					p.drawModernRow(hit, m, row.file, row.index == len(p.result.Messages)-1 || row.index == p.count()-1)
				} else {
					p.drawRow(hit, m, row.file)
				}
			}
		}
	}
	clipPop()
	drawScrollbar(b.body.right()-7, b.body.Y, b.body.H, b.total, b.body.H, p.scroll)
}

func (p *inChatPanelState) drawRow(r shellRect, m inbox.Message, file bool) {
	t := theme
	if p.chosen == m.ID {
		fill(r.X, r.Y, r.W, r.H, t.selected)
	} else if inChatHovered(r) && p.sidebar.body.contains(pointerX, pointerY) {
		fill(r.X, r.Y, r.W, r.H, t.hover)
	}
	name := m.Sender
	if m.Self || m.UID == "0" {
		name = "Bạn"
	}
	if name == "" && groups.rows[selected].Direct {
		name = groups.rows[selected].Name
	}
	if name == "" {
		name = m.UID
	}
	x, right := r.X+64, r.right()-14
	stamp := clockLabel(m.At)
	dateX := right - width(stamp, 12, 0)
	titleWidth := max(0, dateX-x-7)
	snippetWidth := max(0, right-x)
	str(dateX, r.Y+21, 12, stamp, t.sub, 0)
	if file {
		text := p.rowPreview(m, true, titleWidth)
		if !drawPCAsset(text.icon, r.X+12, r.Y+14, 40, 40) {
			ico("icon-outline-file", r.X+32, r.cy(), 24, t.accent)
		}
		text.drawText(x, r.Y+21, titleWidth, 1, 1, true)
		str(x, r.Y+46, 14, trim(text.prefix+name, snippetWidth, 14, 0), t.fg, 0)
	} else {
		p.drawSender(r.X+12, r.Y+14, m, name)
		text := p.rowPreview(m, false, snippetWidth)
		str(x, r.Y+21, 14, trim(name, titleWidth, 14, 1), t.fg, 1)
		text.drawText(x, r.Y+46, snippetWidth, 0, 1, false)
	}
}

func drawInChatSelf(x, y, d int) {
	if !live {
		avatar(14, x, y, d)
		return
	}
	if photos != nil && profileAvatar != "" && photos.showOwner("self", profileAvatar, x, y, d) {
		return
	}
	drawFallbackAvatar("self", profileName, x, y, d)
}

type inChatPreviewKey struct {
	mid  string
	file bool
}

type inChatPreview struct {
	start, end         int
	width              int
	line, prefix, icon string
}

func (p *inChatPanelState) rowPreview(m inbox.Message, file bool, w int) inChatPreview {
	key := inChatPreviewKey{mid: m.ID, file: file}
	if preview, ok := p.preview[key]; ok && preview.width == w {
		return preview
	}
	a := inChatPreview{width: w}
	var title string
	if file {
		title = inChatFileName(m)
		a.icon = fileAssetIconName(title)
		if n := m.Card().Size; n > 0 {
			a.prefix = formatAttachmentSize(n) + " - "
		}
	} else {
		title = inChatMessageText(m)
		switch m.Kind() {
		case model.MsgTypeFile:
			title = inChatFileName(m)
		case model.MsgTypeVideo:
			a.prefix = "[Video] "
		case model.MsgTypePhoto:
			a.prefix = "[Hình ảnh] "
		case model.MsgTypeContact:
			if m.Card().Action == "recommened.link" {
				a.prefix = "[Link] "
			} else {
				a.prefix = "[Danh thiếp] "
			}
		}
	}
	columns := max(8, w/8)
	if !p.ui.LegacyUX && p.ui.MaxPreview > 0 {
		if file {
			columns = min(columns, p.ui.MaxFilePreview)
		} else {
			columns = min(2*columns, max(8, p.ui.MaxPreview-utf8.RuneCountInString(a.prefix)))
		}
	}
	limit := 0
	if !p.ui.LegacyUX && p.ui.MaxPreview > 0 {
		limit = max(1, p.ui.MaxPreview+p.ui.BonusPreview-utf8.RuneCountInString(a.prefix))
		if file {
			limit = p.ui.MaxFilePreview
		}
	}
	a.line, a.start, a.end = search.Snippet(title, p.filter.Query, columns, limit)
	if len(p.preview) >= 64 || p.preview == nil {
		p.preview = make(map[inChatPreviewKey]inChatPreview, 16)
	}
	p.preview[key] = a
	return a
}
