package desktop

import (
	"sort"
	"strings"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// The board can retain a display snapshot even when the original message
// is outside local history. The PC presents that snapshot in VIEW_NOTICE,
// without editing, pinning or deletion actions (470569–580, 779710–828).
type pinNoticeContent struct {
	Kind                         int
	Sender, Title, Thumb, Action string
}

func (v pinNoticeContent) presentation() (tag, text, icon string) {
	switch v.Kind {
	case 1:
		return "", v.Title, ""
	case 31:
		return "[Tin nhắn thoại]", "", "Mic_24_Line"
	case 32:
		if v.Action == "sticker" {
			return "[Sticker]", v.Title, "Sticker_24_Line"
		}
		return "[Hình ảnh]", v.Title, "Photo_24_Line"
	case 36:
		return "[Sticker]", "", "Sticker_24_Line"
	case 37:
		return "[Vẽ hình]", "", "Photo_24_Line"
	case 38:
		switch v.Action {
		case "recommened.link":
			return "[Link]", v.Title, "Link_24_Line"
		case "recommened.user", "recommened.vip":
			return "[Danh thiếp]", v.Title, "Contact_24_Line"
		case "recommened.stickerset":
			return "[Bộ sticker]", v.Title, "Sticker_24_Line"
		}
	case 43:
		return "[Vị trí]", v.Title, "Location_24_Line"
	case 44:
		return "[Video]", "", "Video_24_Line"
	case 46:
		if v.Action == "folder" {
			return "[Thư mục]", v.Title, "Folder_24_Line"
		}
		return "[File]", v.Title, "File_24_Line"
	case 49:
		return "[GIF]", "", "Photo_24_Line"
	}
	// Includes unsupported, recalled, vanished and deleted message types.
	return "", "", ""
}

type pinNoticePanel struct {
	owner                           *network
	client                          *zalo.Client
	view                            *groupView
	store                           *inbox.Store
	archive                         *archive
	slot                            int
	id                              model.ID
	pin                             inbox.Message
	member                          uint64
	tracked                         bool
	sender, tag, text, thumb, icon  string
	lines                           []pinTextLine
	lineWidth, offset, anchor, head int
}

func pinNoticeValid(slot int, id model.ID, pin inbox.Message) bool {
	if slot != selected || id == "" || !jumpTargetAvailable(slot, id) || screenLock.open() || !chatAccess(id) ||
		pin.ThreadID != "" && pin.ThreadID != id.String() || !messageSearchable(pin, time.Now().UnixMilli()) {
		return false
	}
	if online != nil {
		if online.closed.Load() || !jumpAccountMatches(online) {
			return false
		}
		if cut, ok := online.archive.deletion(id); ok && (pin.At == 0 || cut.Covers(pin.At, pin.ID)) {
			return false
		}
		if a := online.archive; a != nil {
			// Board snapshots expose senderUid but have no chat Self bit.
			// Resolve it on the local copy before checking My Documents.
			pin.Self = pin.Self || pin.UID == "0" || pin.UID != "" && pin.UID == a.owner.String()
			if a.pinIDSuppressed(id, pin.ID) || a.pinPairSuppressed(id, pin) || a.hiddenHistoryRow(id, pin) {
				return false
			}
		}
	}
	if s := groups.store; s != nil {
		for _, mid := range [...]string{pin.ID, pin.ClientID} {
			if mid != "" && mid != "0" && s.WasRecalled(id, model.ID(mid)) {
				return false
			}
		}
	}
	var self string
	if online != nil && online.c != nil {
		self = online.c.SelfID().String()
	}
	for _, rows := range [][]inbox.Message{groups.page, groups.history} {
		for i := range rows {
			m := &rows[i]
			if m.ThreadID != "" && m.ThreadID != id.String() {
				continue
			}
			if pin.ID != "" && pin.ID != "0" && (pin.ID == m.ID || pin.ID == m.GlobalID) || clientPinMatches(pin, *m, self) {
				if !messageSearchable(*m, time.Now().UnixMilli()) {
					return false
				}
			}
		}
	}
	return true
}

// A board opened from the panel need not be in the banner. If its
// topic is present, never downgrade an edited or recalled banner to an
// untracked snapshot just because its display flags no longer match.
func matchPinBanner(board []inbox.Message, pin inbox.Message) (present, valid bool) {
	if pin.TopicID == "" {
		return false, false
	}
	for _, m := range board {
		if m.TopicID != pin.TopicID || m.ID != pin.ID || m.ClientID != pin.ClientID || m.UID != pin.UID {
			continue
		}
		present = true
		if m.Text != pin.Text || m.Extra != pin.Extra ||
			!messageSearchable(m, time.Now().UnixMilli()) {
			return true, false
		}
	}
	return present, present
}

func (p *pinNoticePanel) onBoard() bool {
	_, valid := matchPinBanner(p.view.board, p.pin)
	return valid
}

func (p *pinNoticePanel) current() bool {
	return p.view != nil && p.view == groups && p.store == groups.store && p.owner == online &&
		(online == nil || online.c == p.client && online.archive == p.archive && online.membership.generation(p.id) == p.member) &&
		(!p.tracked || p.onBoard()) && pinNoticeValid(p.slot, p.id, p.pin)
}

func showPinNotice(slot int, id model.ID, pin inbox.Message, v pinNoticeContent) bool {
	if !pinNoticeValid(slot, id, pin) {
		return false
	}
	tag, text, icon := v.presentation()
	if tag == "" && strings.TrimSpace(text) == "" {
		return false
	}
	sender := v.Sender
	if pin.UID != "" {
		uid := model.ID(pin.UID)
		if name := resolveTimelineUserDisplayName(uid); name != "" && name != normalizeUserID(uid).String() {
			sender = name
		}
	}
	p := &pinNoticePanel{view: groups, store: groups.store, owner: online, slot: slot, id: id, pin: pin, sender: sender, tag: tag, text: text, icon: icon}
	if online != nil {
		p.client, p.archive, p.member = online.c, online.archive, online.membership.generation(id)
	}
	if len(v.Thumb) <= 2048 && mediaURL(v.Thumb) {
		p.thumb = v.Thumb
	}
	present, valid := matchPinBanner(groups.board, pin)
	if present && !valid {
		return false
	}
	p.tracked = present
	d := newSheet("Tin nhắn", nil)
	d.panel = p
	d.hidden = hiddenChat(id)
	return true
}

// Store byte offsets in the unmodified title. A visual line break must
// not alter copied text, including accents, ZWJ emoji and original CRLF.
type pinTextLine struct{ start, end int }

const pinTextHeight = 21

func (p *pinNoticePanel) wrap(maxW int) {
	if p.lineWidth == maxW {
		return
	}
	p.lineWidth = maxW
	p.lines = p.lines[:0]
	for start := 0; start < len(p.text); {
		end := strings.IndexAny(p.text[start:], "\r\n")
		if end < 0 {
			end = len(p.text)
		} else {
			end += start
		}
		if start == end {
			p.lines = append(p.lines, pinTextLine{start, start})
		}
		parts := displayClusters(p.text[start:end])
		bounds := make([]int, len(parts)+1)
		bounds[0] = start
		for i, part := range parts {
			bounds[i+1] = bounds[i] + len(part)
		}
		for i := 0; i < len(parts); {
			// Constrain each width measurement to the next visual line.
			count := 1
			for count < len(parts)-i && width(p.text[bounds[i]:bounds[i+count]], 14, 0) <= maxW {
				count = min(2*count, len(parts)-i)
			}
			take := max(1, sort.Search(count, func(j int) bool { return width(p.text[bounds[i]:bounds[i+j+1]], 14, 0) > maxW }))
			if i+take < len(parts) {
				for j := take; j > 0; j-- {
					if c := parts[i+j-1]; c == " " || c == "\t" || c == "-" {
						take = j
						break
					}
				}
			}
			p.lines = append(p.lines, pinTextLine{bounds[i], bounds[i+take]})
			i += take
		}
		start = end + 1
		if start < len(p.text) && p.text[end] == '\r' && p.text[start] == '\n' {
			start++
		}
	}
}

type pinNoticeLayout struct {
	box, body, copyButton, closeButton, xButton, thumb, content shellRect
	senderY, tagY, total                                        int
}

func (p *pinNoticePanel) layout() pinNoticeLayout {
	var l pinNoticeLayout
	w := min(443, max(120, W-24))
	textW := w - 24
	hasThumb := p.icon != "" || p.thumb != ""
	if hasThumb {
		textW -= 60
	}
	p.wrap(max(1, textW))
	top := 10
	if p.sender != "" {
		top += 22
	}
	textH := pinTextHeight * len(p.lines)
	if p.tag != "" {
		textH += pinTextHeight
	}
	if hasThumb {
		textH = max(50, textH)
	}
	l.total = top + textH + 10
	bodyH := min(max(32, H-sheetHeaderH-sheetFooterH-24), min(200, max(100, l.total)))
	p.offset = min(max(0, p.offset), max(0, l.total-bodyH))
	h := bodyH + sheetHeaderH + sheetFooterH
	x, y := (W-w)/2, (H-h)/2
	l.box = shellRect{x, y, w, h}
	l.body = shellRect{x + 1, y + sheetHeaderH, w - 2, bodyH}
	l.copyButton = shellRect{x + 16, y + h - 50, 36, 36}
	l.closeButton = shellRect{x + w - 104, y + h - 50, 88, 36}
	l.xButton = shellRect{x + w - 40, y + 8, 32, 32}
	l.senderY = l.body.Y + 19 - p.offset
	tx, ty := x+16, l.body.Y+top-p.offset
	if hasThumb {
		l.thumb = shellRect{tx, ty, 50, 50}
		tx += 60
	}
	if p.tag != "" {
		l.tagY = ty + pinTextHeight/2
		if p.text == "" {
			l.tagY = ty + textH/2
		}
		ty += pinTextHeight
	}
	l.content = shellRect{tx, ty, textW, len(p.lines) * pinTextHeight}
	return l
}

func (p *pinNoticePanel) point(l pinNoticeLayout, x, y int) int {
	if y < l.content.Y {
		return 0
	}
	i := (y - l.content.Y) / pinTextHeight
	if i >= len(p.lines) {
		return len(p.text)
	}
	row := p.lines[i]
	if x <= l.content.X {
		return row.start
	}
	s := p.text[row.start:row.end]
	parts := displayClusters(s)
	ends := make([]int, len(parts)+1)
	for i, c := range parts {
		ends[i+1] = ends[i] + len(c)
	}
	n := sort.Search(len(parts), func(i int) bool {
		return width(s[:ends[i]], 14, 0)+width(s[:ends[i+1]], 14, 0) > 2*(x-l.content.X)
	})
	return row.start + ends[n]
}

func (p *pinNoticePanel) drag(x, y int) {
	l := p.layout()
	if y < l.body.Y {
		p.offset -= pinTextHeight
		l = p.layout()
	} else if y >= l.body.bottom() {
		p.offset += pinTextHeight
		l = p.layout()
	}
	p.head = p.point(l, x, y)
}

func (p *pinNoticePanel) copy(d *deskSheet, selectionOnly bool) {
	if sheet != d || !p.current() {
		return
	}
	a, b := min(p.anchor, p.head), max(p.anchor, p.head)
	if a == b && !selectionOnly {
		a, b = 0, len(p.text)
	}
	if a < b && copyText(p.text[a:b]) {
		notice("Đã copy nội dung")
	}
}

func (p *pinNoticePanel) draw(d *deskSheet) {
	if !p.current() {
		return
	}
	l := p.layout()
	b, c, pal := l.box, chromeTokens(), theme
	tint(0, 0, W, H, c.curtainRGB, c.curtainA)
	drawOverlayShadow(b.X, b.Y, b.W, b.H, sheetModalR)
	box(b.X, b.Y, b.W, b.H, sheetModalR, pal.bg)
	strokeBoxAlpha(b.X, b.Y, b.W, b.H, sheetModalR, c.borderRGB, c.borderA)
	str(b.X+16, b.Y+24, 16, d.title, pal.fg, 1)
	if d.hoverBtn == 3 {
		box(l.xButton.X, l.xButton.Y, 32, 32, 4, pal.hover)
	}
	ico("Close_24_Line", l.xButton.cx(), l.xButton.cy(), 20, pal.sub)
	fill(l.body.X, l.body.Y, l.body.W, l.body.H, pal.hover)
	fill(l.body.X, l.body.Y, l.body.W, 1, pal.line)
	fill(l.body.X, l.body.bottom(), l.body.W, 1, pal.line)
	clipPush(l.body.X, l.body.Y+1, l.body.W, l.body.H-2)
	if p.sender != "" {
		center(b.cx(), l.senderY, 12, truncateText("Từ "+p.sender, b.W-30, 12, 0), pal.sub, 0)
	}
	if r := l.thumb; r.W > 0 && r.Y < l.body.bottom() && r.bottom() > l.body.Y {
		var t *tex
		if previews != nil && p.thumb != "" {
			t = previews.squarePhotoTile([4]string{p.thumb}, r.W, 0, 0)
		}
		if t != nil {
			drawRoundedTex(t, r.X, r.Y, r.W, r.H, 4, 4, 4, 4, true)
		} else {
			box(r.X, r.Y, r.W, r.H, 4, pal.bg)
			strokeBoxAlpha(r.X, r.Y, r.W, r.H, 4, c.borderRGB, c.borderA)
			ico(p.icon, r.cx(), r.cy(), 26, pal.sub)
		}
	}
	if p.tag != "" {
		str(l.content.X, l.tagY, 14, p.tag, pal.fg, 0)
	}
	a, bEnd := min(p.anchor, p.head), max(p.anchor, p.head)
	first := max(0, (l.body.Y-l.content.Y)/pinTextHeight)
	for i := first; i < len(p.lines); i++ {
		y := l.content.Y + i*pinTextHeight
		if y >= l.body.bottom() {
			break
		}
		row := p.lines[i]
		from, to := max(row.start, a), min(row.end, bEnd)
		if from < to {
			x1 := width(p.text[row.start:from], 14, 0)
			x2 := width(p.text[row.start:to], 14, 0)
			tint(l.content.X+x1, y, max(1, x2-x1), pinTextHeight, pal.accent, 60)
		}
		str(l.content.X, y+10, 14, p.text[row.start:row.end], pal.fg, 0)
	}
	clipPop()
	if l.total > l.body.H {
		drawScrollbar(l.body.right()-6, l.body.Y, l.body.H, l.total, l.body.H, p.offset)
	}
	r := l.closeButton
	bg := c.btnSecondary
	if d.hoverBtn == 1 {
		bg = c.btnSecondaryHover
	}
	box(r.X, r.Y, r.W, r.H, sheetBtnR, bg)
	center(r.cx(), r.cy(), 16, "Đóng", c.btnSecondaryFG, 1)
	r = l.copyButton
	fg := pal.fg
	if p.text == "" {
		fg = pal.sub
	} else if d.hoverBtn == 2 {
		box(r.X, r.Y, r.W, r.H, 4, c.btnSecondaryHover)
	}
	ico("Copy_24_Line", r.cx(), r.cy(), 22, fg)
}

func (p *pinNoticePanel) hover(d *deskSheet, x, y int) bool {
	old := d.hoverBtn
	d.hoverBtn = 0
	l := p.layout()
	switch {
	case l.closeButton.contains(x, y):
		d.hoverBtn = 1
	case l.copyButton.contains(x, y) && p.text != "":
		d.hoverBtn = 2
	case l.xButton.contains(x, y):
		d.hoverBtn = 3
	}
	return old != d.hoverBtn
}

func (p *pinNoticePanel) click(d *deskSheet, x, y int, right bool) {
	if sheet != d || !p.current() {
		return
	}
	l := p.layout()
	if right {
		if l.body.contains(x, y) && l.content.contains(x, y) && p.text != "" {
			var m menuBuilder
			label := "Copy nội dung"
			if p.anchor != p.head {
				label = "Copy nội dung đã chọn"
			}
			m.add("Copy_24_Line", label, func() { p.copy(d, false) })
			popupStyled(x, y, m.items)
		}
		return
	}
	switch {
	case l.closeButton.contains(x, y) || l.xButton.contains(x, y) || !l.box.contains(x, y):
		dismissSheet()
	case l.copyButton.contains(x, y):
		p.copy(d, false)
	case l.body.contains(x, y) && l.content.contains(x, y):
		p.anchor = p.point(l, x, y)
		p.head = p.anchor
		d.entry.selecting = true
	default:
		p.anchor, p.head = 0, 0
	}
}

func (p *pinNoticePanel) scroll(_ *deskSheet, delta int) {
	p.offset += delta * pinTextHeight
	p.layout()
}
func (p *pinNoticePanel) key(d *deskSheet, code int, ctrl bool) bool {
	switch {
	case code == 27:
		dismissSheet()
	case ctrl && code == 'c':
		p.copy(d, true)
	case ctrl && code == 'a':
		p.anchor, p.head = 0, len(p.text)
	}
	return true
}
func (*pinNoticePanel) onInput(*deskSheet) {}
func (p *pinNoticePanel) close()           { *p = pinNoticePanel{} }
func (p *pinNoticePanel) poll(d *deskSheet) bool {
	if !p.current() && sheet == d {
		closeMenu()
		dismissSheet()
		return true
	}
	return false
}
