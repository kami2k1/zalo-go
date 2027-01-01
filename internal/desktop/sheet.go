package desktop

import (
	"context"
	"sort"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	zalo "github.com/kami2k1/zalo-api"
)

type sheetControl uint8

const (
	sheetControlAuto sheetControl = iota
	sheetControlNone
	sheetControlToggle
	sheetControlCheckbox
	sheetControlRadio
)

// sheetPanel allows custom Zalo PC popovers (e.g. GIF/sticker docks) to attach
// cleanly to deskSheet without compile-order coupling.
type sheetPanel interface {
	draw(d *deskSheet)
	click(d *deskSheet, x, y int, right bool)
	scroll(d *deskSheet, delta int)
	key(d *deskSheet, code int, ctrl bool) bool
	onInput(d *deskSheet)
	poll(d *deskSheet) bool
	close()
}

// Optional capability interfaces implemented by rich sheet panels without
// breaking lightweight test doubles implementing sheetPanel.
type sheetPanelHoverer interface {
	hover(d *deskSheet, x, y int) bool
}

type sheetPanelAnimator interface {
	animating() bool
}

type sheetPanelPopover interface {
	isPopover() bool
	popoverRect() (int, int, int, int)
}

type sheetPanelKeyMods interface {
	keyMods(d *deskSheet, code int, ctrl, shift bool) bool
}

var (
	lastMediaDockDismissTrigger string
	lastMediaDockDismissAt      time.Time
)

func consumeRecentMediaDockDismiss(trigger string) bool {
	if trigger == "" || lastMediaDockDismissTrigger != trigger {
		return false
	}
	if time.Since(lastMediaDockDismissAt) > 35*time.Millisecond {
		lastMediaDockDismissTrigger = ""
		return false
	}
	lastMediaDockDismissTrigger = ""
	lastMediaDockDismissAt = time.Time{}
	return true
}

func (d *deskSheet) isPopover() bool {
	if d == nil {
		return false
	}
	if d.emojis != nil {
		return true
	}
	if d.panel != nil {
		if pp, ok := any(d.panel).(sheetPanelPopover); ok {
			return pp.isPopover()
		}
	}
	return false
}

func (d *deskSheet) popoverBounds() (int, int, int, int) {
	if d == nil {
		return 0, 0, 0, 0
	}
	if d.emojis != nil {
		return d.emojis.popoverRect()
	}
	if d.panel != nil {
		if pp, ok := any(d.panel).(sheetPanelPopover); ok {
			return pp.popoverRect()
		}
	}
	return 0, 0, 0, 0
}

// mediaDockAnimating reports whether the open media dock or panel is actively
// animating (playing visible GIFs, hover sticker animation, or pending search
// debounce) so the main SDL event loop clamps nextDeadline to 16-20ms ONLY
// while actively animating (0% idle CPU when closed/unfocused/idle).
func mediaDockAnimating() bool {
	if sheet == nil {
		return false
	}
	if sheet.emojis != nil && sheet.emojis.animating() {
		return true
	}
	if sheet.panel != nil {
		if anim, ok := any(sheet.panel).(sheetPanelAnimator); ok && anim.animating() {
			return true
		}
	}
	return false
}

// mediaDockActiveTrigger returns "sticker", "emoji", "gif", or "" when closed
// so the composer can highlight the active Sticker/Emoji trigger button.
func mediaDockActiveTrigger() string {
	if sheet == nil {
		return ""
	}
	if sheet.emojis != nil {
		switch sheet.emojis.mode {
		case popoverTabSticker:
			return "sticker"
		case popoverTabEmoji:
			return "emoji"
		case popoverTabGIF:
			return "gif"
		}
	}
	if sheet.panel != nil {
		if _, ok := any(sheet.panel).(*gifPanel); ok {
			return "gif"
		}
	}
	return ""
}

// sheetHover routes mouse motion (and (-1,-1) hover-exit) into the active
// sheet, unified media dock, or custom sheetPanel and returns true if a repaint
// is needed.
func sheetHover(x, y int) bool {
	if sheet == nil {
		return false
	}
	return sheet.hover(x, y)
}

// sheetRightClick routes right-clicks into the open media dock or custom
// sheetPanel (emoji favorites, sticker/GIF pause/resume, outside dismiss).
func sheetRightClick(x, y int) bool {
	if sheet == nil || modalTitle != "" {
		return false
	}
	if sheet.emojis != nil {
		sheet.emojis.click(sheet, x, y, true)
		return true
	}
	if sheet.panel != nil {
		sheet.panel.click(sheet, x, y, true)
		return true
	}
	return false
}

// sheetOutsideClickPassThrough dismisses a non-modal .media-dock popover when a
// left-click lands outside its bounds and returns true so the click passes
// through to the underlying UI target instead of being swallowed.
func sheetOutsideClickPassThrough(x, y int) bool {
	if sheet == nil || modalTitle != "" || len(menuItems) > 0 {
		return false
	}
	if !sheet.isPopover() {
		return false
	}
	px, py, pw, ph := sheet.popoverBounds()
	if x >= px && x < px+pw && y >= py && y < py+ph {
		return false
	}
	lastMediaDockDismissTrigger = mediaDockActiveTrigger()
	lastMediaDockDismissAt = time.Now()
	sheet.close(false)
	focus = "draft"
	return true
}

// A sheet is owned by the SDL thread. Workers return immutable data and
// never mutate a screen that may have been closed or replaced.
type sheetRow struct {
	person                     *personChoice
	title, detail, icon, image string
	danger                     bool
	pick                       func()
	control                    sheetControl
	checked                    bool
	disabled                   bool
	badge                      string
	progressPercent            int
}
type recordMeter struct {
	started time.Time
	level   atomic.Int32
	last    int64
}
type deskSheet struct {
	departure                      *groupAvailability
	secret                         bool
	secretMax                      int
	hidden                         bool
	entry                          draftEditor
	entryOffset                    int
	inputBlur                      bool
	keepFirst                      bool
	animation                      *gifPlayer
	emojis                         *emojiPanel
	panel                          sheetPanel
	download                       func()
	library                        *chatLibrary
	preview                        *tex
	release                        func()
	calendar                       *chatCalendar
	player                         *clipPlayer
	recording                      *recordMeter
	title, hint, input, ok, status string
	cancelLabel                    string
	dangerPrimary                  bool
	tabs                           []string
	activeTab                      int
	onTab                          func(int)
	rows                           []sheetRow
	filterBuf                      []int
	search                         bool
	at, scroll                     int
	hoverRow                       int
	hoverBtn                       int // 0=none, 1=primary, 2=cancel, 3=close, 4=back
	hoverTab                       int
	goBack                         func()
	backOnDismiss                  bool
	accept                         func(string)
	pending                        <-chan sheetReply
	jumpRead                       bool
	progress                       <-chan string
	interrupt                      func()
	cancel                         context.CancelFunc
	write                          bool
}
type sheetReply struct {
	apply func()
	err   error
}

var sheet *deskSheet

const (
	sheetHeaderH = pcModalHdrH // 48px (.zl-modal__dialog__header)
	sheetFooterH = 64
	sheetRowH    = 52
	sheetModalR  = pcModalR // 4px (.zl-modal__dialog)
	sheetBtnR    = pcBtnR   // 3px (.z--btn--v2)
	sheetInputY  = 58
	sheetInputH  = 38
	sheetTabH    = 38
)

func newSheet(title string, back func()) *deskSheet {
	dismissSheet()
	closeMenu()
	sheet = &deskSheet{title: title, goBack: back, hoverRow: -1, hoverTab: -1}
	return sheet
}

func dismissSheet() {
	if sheet != nil {
		if sheet.secret {
			sheet.input = ""
			sheet.entry = draftEditor{}
		}
		if sheet.panel != nil {
			sheet.panel.close()
			sheet.panel = nil
		}
		if sheet.preview != nil {
			destroyTexture(sheet.preview.id)
			sheet.preview = nil
		}
		if sheet.release != nil {
			sheet.release()
			sheet.release = nil
		} else if sheet.emojis != nil {
			sheet.emojis.release()
		}
		sheet.emojis = nil
		if sheet.cancel != nil {
			sheet.cancel()
		}
		if sheet.player != nil {
			sheet.player.video.destroy()
		}
	}
	sheet = nil
}

func (d *deskSheet) close(back bool) {
	if d.pending != nil && d.write {
		return
	}
	dismissSheet()
	if (back || d.backOnDismiss) && d.goBack != nil {
		d.goBack()
	}
}

func (d *deskSheet) add(icon, title, detail string, fn func()) {
	d.rows = append(d.rows, sheetRow{title: title, detail: detail, icon: icon, pick: fn})
}

func (d *deskSheet) addDisabled(icon, title, detail string) {
	d.rows = append(d.rows, sheetRow{title: title, detail: detail, icon: icon, disabled: true})
}

func (d *deskSheet) remove(title string, fn func()) {
	d.rows = append(d.rows, sheetRow{title: title, icon: "outline-trash", danger: true, pick: fn})
}

func (d *deskSheet) addToggle(icon, title, detail string, on bool, fn func()) {
	d.rows = append(d.rows, sheetRow{
		title: title, detail: detail, icon: icon, pick: fn,
		control: sheetControlToggle, checked: on,
	})
}

func (d *deskSheet) addCheckbox(icon, title, detail string, checked bool, fn func()) {
	d.rows = append(d.rows, sheetRow{
		title: title, detail: detail, icon: icon, pick: fn,
		control: sheetControlCheckbox, checked: checked,
	})
}

func (d *deskSheet) addRadio(title, detail string, selected bool, fn func()) {
	d.rows = append(d.rows, sheetRow{
		title: title, detail: detail, pick: fn,
		control: sheetControlRadio, checked: selected,
	})
}

func (d *deskSheet) setTabs(tabs []string, active int, onTab func(int)) {
	d.tabs = append([]string(nil), tabs...)
	if len(d.tabs) > 0 {
		d.activeTab = max(0, min(active, len(d.tabs)-1))
	} else {
		d.activeTab = 0
	}
	d.onTab = onTab
}

func (d *deskSheet) setDangerPrimary(danger bool) { d.dangerPrimary = danger }
func (d *deskSheet) setCancelLabel(label string)  { d.cancelLabel = label }

func form(title, hint, value, ok string, back func(), apply func(string)) *deskSheet {
	d := newSheet(title, back)
	d.hint, d.input, d.ok, d.accept = hint, value, ok, apply
	return d
}

func (d *deskSheet) async(write bool, fn func(context.Context, *zalo.Client) (func(), error)) {
	d.asyncFor(write, 22*time.Second, fn)
}

func (d *deskSheet) asyncFor(write bool, timeout time.Duration, fn func(context.Context, *zalo.Client) (func(), error)) {
	if d != sheet || d.pending != nil {
		return
	}
	if online == nil || online.c == nil || online.wg == nil {
		d.status = "Cần kết nối tài khoản"
		return
	}
	c := online.c
	ctx, stop := context.WithTimeout(online.ctx, timeout)
	ch := make(chan sheetReply, 1)
	d.write, d.pending, d.cancel, d.status = write, ch, stop, ""
	online.wg.Go(func() {
		defer stop()
		action, err := fn(ctx, c)
		ch <- sheetReply{action, err}
		wakeUI()
	})
}

func (d *deskSheet) poll() bool {
	if d == nil {
		return false
	}
	if d.emojis != nil && d.emojis.poll(d) {
		return true
	}
	if d.panel != nil && d.panel.poll(d) {
		return true
	}
	if d.animation.tick(d.preview) {
		return true
	}
	if d.player != nil {
		return d.player.tick()
	}
	if m := d.recording; m != nil && len(d.rows) > 0 {
		if t := time.Since(m.started).Milliseconds() / 100; t != m.last {
			m.last = t
			d.rows[0].title = "Đang ghi âm · " + clockTime(min(time.Since(m.started), time.Minute)) + " / 01:00"
			return true
		}
	}
	select {
	case s := <-d.progress:
		if len(d.rows) > 0 {
			d.rows[0].title = s
		}
		return true
	default:
	}
	select {
	case r := <-d.pending:
		d.pending, d.cancel, d.jumpRead = nil, nil, false
		if d.interrupt != nil {
			d.interrupt = nil
			d.recording = nil
			d.ok = "Đóng"
			d.rows = nil
		}
		if r.err != nil {
			if d.title == "Tin nhắn thoại" && len(d.rows) == 0 {
				d.status = "Chưa ghi được âm thanh. Kiểm tra micrô và FFmpeg."
				return true
			}
			if d.write {
				d.status = "Chưa xác nhận được kết quả. Kiểm tra trước khi thử lại."
			} else {
				d.status = "Không tải được dữ liệu. Vui lòng thử lại."
			}
		} else if r.apply != nil {
			r.apply()
		}
		return true
	default:
		return false
	}
}

func (d *deskSheet) filtered() []int {
	q := ""
	if d.search {
		q = searchFold(strings.TrimSpace(d.input))
	}
	out := d.filterBuf[:0]
	if cap(out) < len(d.rows) {
		out = make([]int, 0, len(d.rows))
	}
	for i, r := range d.rows {
		if q == "" || d.keepFirst && i == 0 || strings.Contains(searchFold(r.title+" "+r.detail), q) || r.icon == "caret-down" {
			out = append(out, i)
		}
	}
	d.filterBuf = out
	return out
}

type sheetBounds struct{ x, y, w, h, start, shown int }

func (d *deskSheet) tabsY() int {
	y := sheetHeaderH + 4
	if d.hint != "" {
		y = sheetInputY + sheetInputH + 10
	}
	return y
}

func (d *deskSheet) bounds() sheetBounds {
	if p, ok := d.panel.(*pinNoticePanel); ok {
		b := p.layout().box
		return sheetBounds{x: b.X, y: b.Y, w: b.W, h: b.H}
	}
	if p, ok := d.panel.(*pollEditor); ok {
		l := p.layout()
		return sheetBounds{x: l.x, y: l.y, w: l.w, h: l.h}
	}
	if p, ok := d.panel.(*forwardDialog); ok {
		l := p.layout()
		return sheetBounds{l.x, l.y, l.w, l.h, int(l.list.Y) - l.y, l.rows()}
	}
	w := min(520, max(280, W-36))
	start := sheetHeaderH + 8
	if d.hint != "" {
		start += 52 // input sits at y+58..y+96, leaving room for library tabs at y+108..y+152
	}
	if d.library != nil {
		start += 46
	} else if len(d.tabs) > 0 {
		start += sheetTabH + 6
	}
	if d.preview != nil {
		start += 224
	}
	extraBottom := sheetFooterH + 22
	if d.recording != nil {
		extraBottom += 52
	}
	h := min(max(220, H-42), start+extraBottom+sheetRowH*min(9, max(1, len(d.rows))))
	shown := max(1, (h-start-sheetFooterH-18)/sheetRowH)
	return sheetBounds{(W - w) / 2, (H - h) / 2, w, h, start, shown}
}

type sheetFooterMetrics struct {
	primary, cancel rect
	hasCancel       bool
	primaryLabel    string
	cancelLabel     string
	danger          bool
}

func (d *deskSheet) isDestructivePrimary() bool {
	if d.dangerPrimary {
		return true
	}
	if d.accept == nil {
		return false
	}
	ok := strings.ToLower(strings.TrimSpace(d.ok))
	for _, prefix := range []string{"xóa", "giải tán", "rời", "chặn", "thu hồi"} {
		if strings.HasPrefix(ok, prefix) {
			return true
		}
	}
	return false
}

func (d *deskSheet) footerMetrics(b sheetBounds) sheetFooterMetrics {
	ok := d.ok
	if ok == "" {
		ok = "Đóng"
	}
	const btnH = 36
	const padR = 16
	const gap = 15 // .zl-modal__footer__button--cancel { margin-right: 15px }
	btnY := b.h - sheetFooterH + (sheetFooterH-btnH)/2
	pw := min(b.w-32, max(108, width(ok, pcFont16, 1)+32))
	px := b.w - padR - pw
	m := sheetFooterMetrics{
		primary:      rr(px, btnY, pw, btnH),
		primaryLabel: ok,
		danger:       d.isDestructivePrimary(),
	}
	if d.accept != nil || d.cancelLabel != "" {
		cl := d.cancelLabel
		if cl == "" {
			cl = "Hủy"
		}
		cw := min(max(84, width(cl, pcFont16, 1)+32), max(84, px-gap-16))
		m.hasCancel = true
		m.cancelLabel = cl
		m.cancel = rr(px-gap-cw, btnY, cw, btnH)
	}
	return m
}

func (d *deskSheet) inputRect(b sheetBounds) rect {
	return rr(16, sheetInputY, b.w-32, sheetInputH)
}

func (d *deskSheet) inputClearRect(b sheetBounds) rect {
	in := d.inputRect(b)
	return rr(int(in.X+in.W)-32, int(in.Y)+5, 28, 28)
}

func (d *deskSheet) inputFocused() bool {
	return d.hint != "" && !d.inputBlur && (d.pending == nil || d.library != nil)
}

func (d *deskSheet) rowAccessory(r sheetRow) (kind sheetControl, checked bool, showDetail bool) {
	if r.control != sheetControlAuto {
		return r.control, r.checked, r.detail != ""
	}
	if r.pick != nil && (r.detail == "Bật" || r.detail == "Tắt") {
		return sheetControlToggle, r.detail == "Bật", false
	}
	if r.pick != nil && r.detail == "Đã chọn" {
		return sheetControlNone, true, false
	}
	if r.pick != nil && strings.HasSuffix(r.detail, "· Đã chọn") {
		return sheetControlNone, true, true
	}
	return sheetControlNone, false, r.detail != ""
}

func (d *deskSheet) scrollBy(delta int) {
	if d.panel != nil {
		d.panel.scroll(d, delta)
		return
	}
	if d.emojis != nil {
		d.emojis.scroll(d, delta)
		return
	}
	if d.calendar != nil {
		if delta > 0 {
			d.calendar.month(1)
		} else if delta < 0 {
			d.calendar.month(-1)
		}
		return
	}
	a := d.filtered()
	d.clamp(a, delta)
}

func (d *deskSheet) clamp(a []int, delta int) {
	n := d.bounds().shown
	d.scroll = min(max(0, len(a)-n), max(0, d.scroll+delta))
	if len(a) == 0 {
		d.at = 0
		return
	}
	d.at = max(d.scroll, min(d.at, d.scroll+n-1, len(a)-1))
}

func sheetRectContains(r rect, x, y int) bool {
	return x >= int(r.X) && x < int(r.X+r.W) && y >= int(r.Y) && y < int(r.Y+r.H)
}

// hover updates hover feedback for modal chrome, media dock, and custom panels
// and returns true if hover visuals changed.
func (d *deskSheet) hover(x, y int) bool {
	if d == nil {
		return false
	}
	if d.emojis != nil {
		return d.emojis.hover(d, x, y)
	}
	if d.panel != nil {
		if hp, ok := any(d.panel).(sheetPanelHoverer); ok {
			return hp.hover(d, x, y)
		}
		return false
	}
	if d.calendar != nil || d.player != nil || (activeCall != nil && activeCall.screen == d) {
		return false
	}
	b := d.bounds()
	lx, ly := x-b.x, y-b.y
	prevRow, prevBtn, prevTab := d.hoverRow, d.hoverBtn, d.hoverTab
	d.hoverRow, d.hoverBtn, d.hoverTab = -1, 0, -1
	if lx >= 0 && lx < b.w && ly >= 0 && ly < b.h {
		fm := d.footerMetrics(b)
		switch {
		case ly < sheetHeaderH && lx >= b.w-44:
			d.hoverBtn = 3
		case ly < sheetHeaderH && lx < 44 && d.goBack != nil:
			d.hoverBtn = 4
		case sheetRectContains(fm.primary, lx, ly):
			d.hoverBtn = 1
		case fm.hasCancel && sheetRectContains(fm.cancel, lx, ly):
			d.hoverBtn = 2
		case d.library == nil && len(d.tabs) > 0 && ly >= d.tabsY() && ly < d.tabsY()+sheetTabH:
			tw := max(1, (b.w-32)/len(d.tabs))
			if lx >= 16 && lx < b.w-16 {
				idx := (lx - 16) / tw
				if idx >= 0 && idx < len(d.tabs) {
					d.hoverTab = idx
				}
			}
		case ly >= b.start && ly < b.start+sheetRowH*b.shown:
			idx := d.scroll + (ly-b.start)/sheetRowH
			if idx >= 0 && idx < len(d.filtered()) {
				d.hoverRow = idx
			}
		}
	}
	return prevRow != d.hoverRow || prevBtn != d.hoverBtn || prevTab != d.hoverTab
}

func drawZaloToggle(x, cy int, on, disabled bool) {
	c := chromeTokens()
	const tw, th, tr = 36, 20, 10
	bg := c.toggleOff
	if on {
		bg = c.toggleOn
	}
	var a uint8 = 255
	if disabled {
		a = 128
	}
	boxAlpha(x, cy-th/2, tw, th, tr, bg, a)
	kx := x + 2
	if on {
		kx = x + tw - 18
	}
	circleAlpha(kx, cy-8, 16, c.toggleKnob, 255)
	circleStroke(kx, cy-8, 16, 0x000000, 26)
}

func drawZaloCheckbox(x, cy int, checked, danger, disabled bool) {
	c := chromeTokens()
	const sz = 18
	top := cy - sz/2
	var a uint8 = 255
	if disabled {
		a = 128
	}
	if checked {
		bg := c.toggleOn
		if danger {
			bg = c.btnDanger
		}
		boxAlpha(x, top, sz, sz, 4, bg, a)
		ico("Check_16_Line", x+sz/2, cy, 13, white)
	} else {
		boxAlpha(x, top, sz, sz, 4, theme.bg, 255)
		strokeBoxAlpha(x, top, sz, sz, 4, c.toggleOff, a)
	}
}

func drawZaloRadio(x, cy int, selected, disabled bool) {
	c := chromeTokens()
	const sz = 18
	top := cy - sz/2
	var a uint8 = 255
	if disabled {
		a = 128
	}
	if selected {
		circleAlpha(x, top, sz, theme.bg, 255)
		circleStroke(x, top, sz, c.toggleOn, a)
		circleStroke(x+1, top+1, sz-2, c.toggleOn, a)
		circleAlpha(x+5, cy-4, 8, c.toggleOn, a)
	} else {
		circleAlpha(x, top, sz, theme.bg, 255)
		circleStroke(x, top, sz, c.toggleOff, a)
	}
}

func (d *deskSheet) draw() {
	if d.panel != nil {
		d.panel.draw(d)
		return
	}
	if d.emojis != nil {
		d.emojis.draw(d)
		return
	}
	if d.calendar != nil {
		d.calendar.draw()
		return
	}
	if d.player != nil {
		d.player.draw()
		return
	}
	if activeCall != nil && activeCall.screen == d {
		activeCall.draw()
		return
	}
	b := d.bounds()
	x, y, w, h := b.x, b.y, b.w, b.h
	p := theme
	c := chromeTokens()

	// Authentic Zalo PC modal backdrop (--curtain) + elevation shadow + 1px border.
	tint(0, 0, W, H, c.curtainRGB, c.curtainA)
	drawOverlayShadow(x, y, w, h, sheetModalR)
	box(x, y, w, h, sheetModalR, p.bg)
	strokeBoxAlpha(x, y, w, h, sheetModalR, c.borderRGB, c.borderA)

	// Header (.zl-modal__dialog__header: 48px height, title + close X + 1px divider).
	hdrCY := y + sheetHeaderH/2
	tx := x + 16
	if d.goBack != nil {
		if d.hoverBtn == 4 {
			circle(x+10, hdrCY-14, 28, p.hover)
		}
		ico("Chevron_Left_24_Line", x+24, hdrCY, 20, p.fg)
		tx = x + 44
	}
	titleMaxW := x + w - 48 - tx
	str(tx, hdrCY, 16, truncateText(d.title, titleMaxW, 16, 1), p.fg, 1)
	if d.hoverBtn == 3 {
		circle(x+w-38, hdrCY-14, 28, p.hover)
	}
	closeColor := p.sub
	if d.hoverBtn == 3 {
		closeColor = p.fg
	}
	ico("Close_24_Line", x+w-24, hdrCY, 20, closeColor)
	fill(x+1, y+sheetHeaderH, w-2, 1, p.line)

	// Input / Search field (.zl-group-input / .zl-group-input__search).
	if d.hint != "" {
		d.drawEntry(b)
	}

	// Tabs: either chatLibrary's built-in tabs or native Zalo PC .tab-main tabs.
	if d.library != nil {
		d.library.draw(b)
	} else if len(d.tabs) > 0 {
		ty := y + d.tabsY()
		tw := max(1, (w-32)/len(d.tabs))
		fill(x+16, ty+sheetTabH-1, w-32, 1, p.line)
		for i, label := range d.tabs {
			tx0 := x + 16 + i*tw
			active := i == d.activeTab
			ink := p.sub
			if active || i == d.hoverTab {
				ink = p.accent
			}
			center(tx0+tw/2, ty+sheetTabH/2-1, 14, truncateText(label, tw-10, 14, 1), ink, 1)
			if active {
				indW := min(tw-12, max(28, width(label, 14, 1)+8))
				fill(tx0+(tw-indW)/2, ty+sheetTabH-2, indW, 2, c.toggleOn)
			}
		}
	}

	// Preview image/animation viewport.
	if t := d.preview; t != nil {
		top := y + b.start - 224
		box(x+16, top, w-32, 218, 6, p.field)
		strokeBoxAlpha(x+16, top, w-32, 218, 6, c.borderSubtleRGB, c.borderSubtleA)
		pw, ph := t.w, t.h
		if d.animation != nil || pw > w-32 || ph > 218 {
			ratio := min(float64(w-32)/float64(pw), 218/float64(ph))
			pw, ph = max(1, int(float64(pw)*ratio)), max(1, int(float64(ph)*ratio))
		}
		drawPreview(t, x+(w-pw)/2, top+(218-ph)/2, pw, ph)
	}

	// Scrollable row viewport.
	a := d.filtered()
	d.clamp(a, 0)
	rowAreaH := sheetRowH * b.shown
	clipPush(x+1, y+b.start, w-2, rowAreaH)
	for j := d.scroll; j < min(d.scroll+b.shown, len(a)); j++ {
		r := d.rows[a[j]]
		rowTop := y + b.start + (j-d.scroll)*sheetRowH
		cy := rowTop + sheetRowH/2
		isHot := (j == d.at || j == d.hoverRow) && r.pick != nil && !r.disabled
		if isHot {
			box(x+8, rowTop+2, w-16, sheetRowH-4, 6, p.hover)
		}
		col := p.fg
		if r.danger {
			col = p.err
		}
		if r.disabled {
			col = p.soft
		}
		kind, checked, showDetail := d.rowAccessory(r)
		left := x + 18
		if kind == sheetControlCheckbox {
			drawZaloCheckbox(left, cy, checked, r.danger, r.disabled)
			left += 28
		} else if kind == sheetControlRadio {
			drawZaloRadio(left, cy, checked, r.disabled)
			left += 28
		}
		if who := r.person; who != nil {
			drawMemberAvatar(-1, who.id.String(), who.name, who.avatar, left, cy-16, 32)
			left += 42
		} else if r.image != "" {
			if t := previewTexture(r.image); t != nil {
				drawPreview(t, left, cy-20, 40, 40)
				strokeBoxAlpha(left, cy-20, 40, 40, 6, c.borderSubtleRGB, c.borderSubtleA)
			} else {
				box(left, cy-19, 38, 38, 6, p.tile)
			}
			left += 50
		} else if r.icon != "" {
			ico(r.icon, left+10, cy, 20, col)
			left += 34
		}
		rightReserve := 24
		switch {
		case kind == sheetControlToggle:
			drawZaloToggle(x+w-54, cy, checked, r.disabled)
			rightReserve = 66
		case kind == sheetControlNone && checked:
			ico("Check_24_Line", x+w-28, cy, 18, p.accent)
			rightReserve = 46
		case r.badge != "":
			bw := max(26, width(r.badge, 12, 1)+14)
			box(x+w-18-bw, cy-10, bw, 20, 10, c.btnTonal)
			center(x+w-18-bw/2, cy, 12, r.badge, c.btnTonalFG, 1)
			rightReserve = bw + 28
		case kind == sheetControlNone && r.pick != nil:
			ico("Chevron_Right_24_Line", x+w-26, cy, 16, p.sub)
			rightReserve = 42
		}
		availW := max(24, x+w-rightReserve-left)
		yy := cy
		if showDetail {
			yy = cy - 9
			str(left, cy+10, 13, truncateText(r.detail, availW, 13, 0), p.sub, 0)
		}
		str(left, yy, 14, truncateText(r.title, availW, 14, 0), col, 0)
		if r.progressPercent > 0 {
			py := rowTop + sheetRowH - 5
			fill(left, py, availW, 3, p.line)
			fill(left, py, max(1, availW*min(100, r.progressPercent)/100), 3, p.accent)
		}
		if j+1 < min(d.scroll+b.shown, len(a)) && !isHot {
			fill(x+18, rowTop+sheetRowH-1, w-36, 1, p.lightLine)
		}
	}
	if len(a) > b.shown {
		drawScrollbar(x+w-7, y+b.start+4, rowAreaH-8, len(a), b.shown, d.scroll)
	}
	if len(a) == 0 && d.pending == nil && d.accept == nil && d.status == "" {
		center(x+w/2, y+b.start+28, 14, "Không có kết quả", p.sub, 0)
	}
	clipPop()

	// Voice meter / async progress / error strip cleanly above footer.
	footerTop := y + h - sheetFooterH
	if d.recording != nil {
		bars(x+36, footerTop-28, w-72, int(d.recording.level.Load()), p.accent, p.line)
	} else if d.pending != nil {
		center(x+w/2, footerTop-14, 13, "Đang xử lý…", p.sub, 0)
	} else if d.status != "" {
		box(x+16, footerTop-28, w-32, 22, 4, c.errorBG)
		ico("alert-circle", x+28, footerTop-17, 14, p.err)
		str(x+40, footerTop-17, 12, truncateText(d.status, w-62, 12, 0), p.err, 0)
	}

	// Footer (.zl-modal__footer.footer-sep + .z--btn--v2 primary/secondary/danger).
	fill(x+1, footerTop, w-2, 1, p.line)
	fm := d.footerMetrics(b)
	if fm.hasCancel {
		bg := c.btnSecondary
		if d.hoverBtn == 2 {
			bg = c.btnSecondaryHover
		}
		box(x+int(fm.cancel.X), y+int(fm.cancel.Y), int(fm.cancel.W), int(fm.cancel.H), sheetBtnR, bg)
		center(x+int(fm.cancel.X)+int(fm.cancel.W)/2, y+int(fm.cancel.Y)+int(fm.cancel.H)/2, pcFont16, fm.cancelLabel, c.btnSecondaryFG, 1)
	}
	pBG, pFG := c.btnPrimary, c.btnPrimaryFG
	if fm.danger {
		pBG, pFG = c.btnDanger, c.btnDangerFG
		if d.hoverBtn == 1 {
			pBG = c.btnDangerHover
		}
	} else if d.hoverBtn == 1 {
		pBG = c.btnPrimaryHover
	}
	box(x+int(fm.primary.X), y+int(fm.primary.Y), int(fm.primary.W), int(fm.primary.H), sheetBtnR, pBG)
	center(x+int(fm.primary.X)+int(fm.primary.W)/2, y+int(fm.primary.Y)+int(fm.primary.H)/2, pcFont16, fm.primaryLabel, pFG, 1)
}

func (d *deskSheet) selectAt(i int) {
	a := d.filtered()
	if i < 0 || i >= len(a) || d.pending != nil {
		return
	}
	r := d.rows[a[i]]
	if r.disabled {
		return
	}
	d.at = i
	if fn := r.pick; fn != nil {
		fn()
	}
}

func (d *deskSheet) commit() {
	if d.pending != nil {
		if d.interrupt != nil {
			d.interrupt()
		}
		return
	}
	if d.accept != nil {
		d.accept(strings.TrimSpace(d.input))
	} else {
		d.close(false)
	}
}

func (d *deskSheet) click(x, y int) {
	if d == nil {
		return
	}
	if d.panel != nil {
		d.panel.click(d, x, y, false)
		return
	}
	if d.emojis != nil {
		d.emojis.click(d, x, y, false)
		return
	}
	if d.calendar != nil {
		d.calendar.click(x, y)
		return
	}
	if d.player != nil {
		d.player.click(d, x, y)
		return
	}
	if activeCall != nil && activeCall.screen == d {
		activeCall.click(x, y)
		return
	}
	b := d.bounds()
	lx, ly := x-b.x, y-b.y
	if d.library != nil && d.library.click(d, b, lx, ly) {
		return
	}
	fm := d.footerMetrics(b)
	in := d.inputRect(b)
	switch {
	case lx < 0 || lx >= b.w || ly < 0 || ly >= b.h || ly < sheetHeaderH && lx >= b.w-44:
		d.close(false)
	case ly < sheetHeaderH && lx < 44 && d.goBack != nil:
		d.close(true)
	case d.hint != "" && sheetRectContains(in, lx, ly):
		d.inputBlur = false
		if d.search && d.input != "" && sheetRectContains(d.inputClearRect(b), lx, ly) {
			e := d.entryEditor()
			e.replace(0, e.end(), "")
			d.applyEntry()
			return
		}
		d.placeInput(lx, false)
	case d.library == nil && len(d.tabs) > 0 && ly >= d.tabsY() && ly < d.tabsY()+sheetTabH && lx >= 16 && lx < b.w-16:
		tw := max(1, (b.w-32)/len(d.tabs))
		idx := (lx - 16) / tw
		if idx >= 0 && idx < len(d.tabs) && idx != d.activeTab {
			d.activeTab = idx
			d.at, d.scroll = 0, 0
			if d.onTab != nil {
				d.onTab(idx)
			}
		}
	case sheetRectContains(fm.primary, lx, ly):
		d.commit()
	case fm.hasCancel && sheetRectContains(fm.cancel, lx, ly):
		d.close(true)
	case ly >= b.start && ly < b.start+sheetRowH*b.shown:
		d.selectAt(d.scroll + (ly-b.start)/sheetRowH)
	}
}

func (d *deskSheet) drawEntry(b sheetBounds) {
	d.drawEntryInset(b, 0)
}

// Reserve the trailing part of a field for its inline action.
func (d *deskSheet) drawEntryInset(b sheetBounds, reserve int) {
	p, c := theme, chromeTokens()
	x, y := b.x, b.y
	in := d.inputRect(b)
	ix, iy, iw, ih := x+int(in.X), y+int(in.Y), int(in.W), int(in.H)
	inCY := iy + ih/2
	radius := 4
	fieldBG := c.inputOutlineBG
	if d.search {
		radius = ih / 2
		fieldBG = p.field
	}
	focused := d.inputFocused()
	if focused {
		ringRGB, ringA := c.inputFocusRingRGB, c.inputFocusRingA
		if d.status != "" && !d.search {
			ringRGB, ringA = p.err, 56
		}
		boxAlpha(ix-2, iy-2, iw+4, ih+4, radius+2, ringRGB, ringA)
	}
	box(ix, iy, iw, ih, radius, fieldBG)
	if focused {
		bCol := c.inputFocusBorder
		if d.status != "" && !d.search {
			bCol = p.err
		}
		strokeBox(ix, iy, iw, ih, radius, bCol)
	} else {
		strokeBoxAlpha(ix, iy, iw, ih, radius, c.borderSubtleRGB, c.borderSubtleA)
	}
	left := ix + 12
	if d.search {
		ico("outline-search", ix+18, inCY, 16, p.sub)
		left = ix + 34
	}
	rightPad := 12 + reserve
	if d.search && d.input != "" && focused {
		clr := d.inputClearRect(b)
		ico("circleX-icon", x+int(clr.X)+int(clr.W)/2, inCY, 15, p.soft)
		rightPad = 34
	}
	length := max(16, ix+iw-rightPad-left)
	e := d.entryEditor()
	composing := !d.secret && e.composing()
	if d.input == "" && !composing {
		str(left, inCY, 14, truncateText(d.hint, length, 14, 0), p.soft, 0)
	}
	clipPush(left, iy+3, length+3, ih-6)
	head := width(d.entryPart(0, e.head), 14, 0)
	preW := 0
	if composing {
		preW = width(e.preedit, 14, 0)
	}
	totalW := width(d.entryPart(0, e.end()), 14, 0) + preW
	d.entryOffset = min(max(0, totalW-length), max(head+preW-length, min(d.entryOffset, head)))
	dx := left - d.entryOffset
	if a, endPos := e.span(); a != endPos {
		l, r := width(d.entryPart(0, a), 14, 0), width(d.entryPart(0, endPos), 14, 0)
		fill(dx+l, inCY-10, max(1, r-l), 20, c.selectionBG)
	}
	if composing {
		prefix := d.entryPart(0, e.head)
		suffix := d.entryPart(e.head, e.end())
		str(dx, inCY, 14, prefix, p.fg, 0)
		px := dx + head
		str(px, inCY, 14, e.preedit, p.fg, 0)
		fill(px, inCY+8, max(1, preW), 1, p.accent)
		if suffix != "" {
			str(px+preW, inCY, 14, suffix, p.fg, 0)
		}
		if focused {
			fill(px+preW, inCY-9, 1, 18, p.fg)
		}
	} else {
		str(dx, inCY, 14, d.entryPart(0, e.end()), p.fg, 0)
		if focused {
			fill(dx+head, inCY-9, 1, 18, p.fg)
		}
	}
	clipPop()
}

func (d *deskSheet) entryPart(a, b int) string {
	if d.secret {
		return strings.Repeat("●", b-a)
	}
	return d.entry.part(a, b)
}

func (d *deskSheet) entryEditor() *draftEditor {
	e := &d.entry
	if e.text != d.input || len(e.cuts) == 0 {
		*e = draftEditor{standalone: true, editState: editState{text: d.input}}
		e.index()
		e.move(e.end(), false)
		d.entryOffset = 0
	}
	return e
}

// Body text selections need both coordinates. Entry editors are single-line.
func (d *deskSheet) dragSelection(x, y int) {
	if p, ok := d.panel.(*pinNoticePanel); ok {
		p.drag(x, y)
		return
	}
	d.placeInput(x-d.bounds().x, true)
}

func (d *deskSheet) placeInput(x int, extend bool) {
	if d.pending != nil && d.library == nil {
		return
	}
	if d.emojis != nil && d.emojis.acceptsSearchInput() {
		d.inputBlur = false
		d.emojis.placeSearch(d, x+d.bounds().x, extend)
		d.entryEditor().selecting = true
		return
	}
	d.inputBlur = false
	e := d.entryEditor()
	leftOffset := 28 // input X (16) + text padding (12)
	if d.search {
		leftOffset = 50 // input X (16) + search icon offset (34)
	}
	x += d.entryOffset - leftOffset
	n := sort.Search(e.end(), func(j int) bool { return width(d.entryPart(0, j), 14, 0)+width(d.entryPart(0, j+1), 14, 0) > 2*x })
	e.move(n, extend)
	e.selecting = true
}

func (d *deskSheet) applyEntry() {
	if d.emojis != nil && !d.emojis.acceptsSearchInput() {
		return
	}
	if d.input == d.entry.text {
		return
	}
	d.input = d.entry.text
	if d.secret {
		d.entry.undo, d.entry.redo = nil, nil
	}
	if d.panel != nil {
		d.panel.onInput(d)
	}
	if d.emojis != nil {
		d.emojis.collect(d)
	}
	d.at, d.scroll, d.status = 0, 0, ""
}

func (d *deskSheet) typeText(t string) {
	if p, ok := d.panel.(*forwardDialog); ok && p.busy() {
		return
	}
	if d.emojis != nil && !d.emojis.acceptsSearchInput() {
		return
	}
	if d.panel != nil {
		if tp, ok := any(d.panel).(interface{ typeText(string) bool }); ok {
			tp.typeText(t)
			return
		}
	}
	if d.hint == "" || d.pending != nil && d.library == nil {
		return
	}
	t = strings.NewReplacer("\r", "", "\n", " ", "\t", " ").Replace(t)
	if !utf8.ValidString(t) || strings.ContainsRune(t, 0) {
		return
	}
	d.inputBlur = false
	if d.emojis != nil {
		d.emojis.searchFocused = true
	}
	e := d.entryEditor()
	if d.secret {
		if strings.Trim(t, "0123456789") != "" {
			return
		}
		limit := d.secretMax
		if limit <= 0 {
			limit = 4
		}
		a, b := e.span()
		if e.end()-(b-a)+len(t) > limit {
			return
		}
	}
	e.insert(t)
	d.applyEntry()
}

func (d *deskSheet) setComposition(text string, start, length int) bool {
	if p, ok := d.panel.(*forwardDialog); ok && p.busy() {
		return false
	}
	if d.emojis != nil && !d.emojis.acceptsSearchInput() {
		return false
	}
	if d.panel != nil {
		if cp, ok := any(d.panel).(interface{ setComposition(string, int, int) bool }); ok {
			return cp.setComposition(text, start, length)
		}
	}
	if d.hint == "" || d.secret || (d.pending != nil && d.library == nil) {
		return false
	}
	text = strings.NewReplacer("\r", "", "\n", " ", "\t", " ").Replace(text)
	if !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return false
	}
	if text != "" {
		d.inputBlur = false
		if d.emojis != nil {
			d.emojis.searchFocused = true
		}
	}
	return d.entryEditor().setComposition(text, start, length)
}

func (d *deskSheet) textInputRect() (rect, bool) {
	if d == nil {
		return rect{}, false
	}
	if d.panel != nil {
		if rp, ok := any(d.panel).(interface{ textInputRect() (rect, bool) }); ok {
			return rp.textInputRect()
		}
		if d.hint != "" {
			x, y, w, _ := gifPanelBounds()
			sx, sy, sw, sh := x+12, y+gifPanelSearchTop, w-24, gifPanelSearchH
			e := d.entryEditor()
			headW := width(d.entryPart(0, e.head), 13, 0)
			preW := width(e.preedit, 13, 0)
			cx := min(sx+sw-26, sx+36+max(0, headW+preW-d.entryOffset))
			return rr(cx, sy+6, 2, max(16, sh-12)), true
		}
		return rect{}, false
	}
	if d.emojis != nil {
		return d.emojis.textInputRect(d)
	}
	if d.calendar != nil || d.player != nil || (activeCall != nil && activeCall.screen == d) {
		return rect{}, false
	}
	if d.hint == "" || !d.inputFocused() {
		return rect{}, false
	}
	b := d.bounds()
	in := d.inputRect(b)
	ix, iy, iw, ih := b.x+int(in.X), b.y+int(in.Y), int(in.W), int(in.H)
	left := ix + 12
	if d.search {
		left = ix + 34
	}
	rightPad := 12
	if d.search && d.input != "" {
		rightPad = 34
	}
	length := max(16, ix+iw-rightPad-left)
	e := d.entryEditor()
	head := width(d.entryPart(0, e.head), 14, 0)
	preW := 0
	if !d.secret && e.composing() {
		preW = width(e.preedit, 14, 0)
	}
	cx := left + min(length, max(0, head+preW-d.entryOffset))
	return rr(cx, iy+ih/2-10, 2, 20), true
}

func (d *deskSheet) key(code int, ctrl bool) { d.keyMods(code, ctrl, false) }

func (d *deskSheet) keyMods(code int, ctrl, shift bool) {
	if d == nil {
		return
	}
	if code == 27 && d.hint != "" && d.entry.composing() {
		d.entry.cancelComposition()
		return
	}
	if d.panel != nil {
		if km, ok := any(d.panel).(sheetPanelKeyMods); ok {
			if km.keyMods(d, code, ctrl, shift) {
				return
			}
		} else if d.panel.key(d, code, ctrl) {
			return
		}
	}
	if d.emojis != nil && d.emojis.keyMods(d, code, ctrl, shift) {
		return
	}
	if d.calendar != nil {
		d.calendar.key(code)
		return
	}
	if d.player != nil {
		if kp, ok := any(d.player).(interface{ key(*deskSheet, int) }); ok {
			kp.key(d, code)
			return
		}
		switch code {
		case 27:
			d.close(true)
		case 13, 32:
			d.player.toggle()
		case 'm', 'M':
			d.player.track.muted.Store(!d.player.track.muted.Load())
		}
		return
	}
	if activeCall != nil && activeCall.screen == d {
		switch code {
		case 27:
			d.close(false)
		case 'm':
			activeCall.muteMic()
		case 'v':
			activeCall.pauseCamera()
		case 's':
			activeCall.muteSpeaker()
		case 13:
			if ctrl {
				activeCall.hangup()
			}
		}
		return
	}
	if code == 27 {
		d.close(true)
		return
	}
	if d.pending != nil && d.library == nil {
		if code == 13 && d.interrupt != nil {
			d.interrupt()
		}
		return
	}
	if code == 9 && len(d.tabs) > 1 && d.library == nil {
		step := 1
		if shift {
			step = len(d.tabs) - 1
		}
		d.activeTab = (d.activeTab + step) % len(d.tabs)
		d.at, d.scroll = 0, 0
		if d.onTab != nil {
			d.onTab(d.activeTab)
		}
		return
	}
	if d.hint != "" && (d.emojis == nil || d.emojis.acceptsSearchInput()) {
		if d.secret && ctrl && (code == 'c' || code == 'x' || code == 'z' || code == 'y') {
			return
		}
		e := d.entryEditor()
		switch {
		case ctrl && code == 'v':
			d.typeText(clipboard())
			return
		case code == keyHome || code == keyEnd:
			pos := 0
			if code == keyEnd {
				pos = e.end()
			}
			e.move(pos, shift)
			return
		case code == keyUpArrow || code == keyDownArrow || code == 13:
		case ctrl && code == 'c' && e.anchor == e.head && d.input != "":
			copyText(d.input)
			return
		default:
			if e.key(code, ctrl, shift) {
				d.applyEntry()
				return
			}
		}
	}
	if d.emojis != nil || d.panel != nil {
		return
	}
	switch code {
	case 32:
		if d.hint == "" {
			d.selectAt(d.at)
		}
	case 13:
		if d.accept != nil && (ctrl || d.hint != "" && !d.search || len(d.rows) == 0) {
			d.commit()
		} else {
			d.selectAt(d.at)
		}
	case keyUpArrow, keyDownArrow, keyHome, keyEnd, 1073741899, 1073741902:
		n := len(d.filtered())
		if n == 0 {
			return
		}
		switch code {
		case 1073741899:
			d.at -= d.bounds().shown
		case 1073741902:
			d.at += d.bounds().shown
		case keyUpArrow:
			d.at--
		case keyDownArrow:
			d.at++
		case keyHome:
			d.at = 0
		case keyEnd:
			d.at = n - 1
		}
		d.at = max(0, min(d.at, n-1))
		d.scroll = max(0, min(d.at, max(d.scroll, d.at-d.bounds().shown+1)))
	}
}
