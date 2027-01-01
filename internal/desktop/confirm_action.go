package desktop

// The leave and deletion dialogs use the destructive footer. Keep the
// silent-leave switch local to this confirmation, also when cancelled.
type dialogBox struct{ x, y, w, h int }

type destructiveDialog struct {
	label     string
	silent    *bool
	departure *groupAvailability
}

var dangerDialog *destructiveDialog

func confirmDanger(title, body, label string, silent *bool, act func()) {
	confirm(title, body, act)
	dangerDialog = &destructiveDialog{label: label, silent: silent}
}
func acceptDangerDialog() {
	fn := modalAction
	modalTitle, modalText, modalAction, dangerDialog = "", "", nil, nil
	if fn != nil {
		fn()
	}
}

func (d *destructiveDialog) layout() (panel, cancel, accept, toggle dialogBox, lines []string) {
	w := min(420, max(200, W-24))
	lines = wrapText(modalText, w-40, 4096)
	extra := 0
	if d.silent != nil {
		extra = 68
	}
	h := min(H-24, 54+32+max(1, len(lines))*21+extra+64)
	x, y := (W-w)/2, (H-h)/2
	panel = dialogBox{x, y, w, h}
	bw := max(72, width(d.label, pcFontBody, 1)+32)
	accept = dialogBox{x + w - 16 - bw, y + h - 50, bw, 36}
	cancel = dialogBox{accept.x - 80, y + h - 50, 72, 36}
	if extra > 0 {
		toggle = dialogBox{x + 20, y + h - 64 - extra, w - 40, extra}
	}
	return
}

func (d *destructiveDialog) draw() {
	a, c, b, t, ls := d.layout()
	p := theme
	tint(0, 0, W, H, 0x0b1728, 95)
	box(a.x, a.y, a.w, a.h, 8, p.bg)
	str(a.x+20, a.y+26, pcFont16, trim(modalTitle, a.w-60, pcFont16, 1), p.fg, 1)
	ico("Close_24_Line", a.x+a.w-26, a.y+26, 20, p.fg)
	fill(a.x, a.y+52, a.w, 1, p.line)
	show := max(1, (a.h-150-t.h)/21)
	modalOffset = min(max(0, modalOffset), max(0, len(ls)-show))
	for i := modalOffset; i < len(ls) && i < modalOffset+show; i++ {
		str(a.x+20, a.y+80+(i-modalOffset)*21, pcFontBody, ls[i], p.fg, 0)
	}
	if d.silent != nil {
		str(t.x, t.y+15, pcFontBody, trim("Rời nhóm trong im lặng", t.w-48, pcFontBody, 1), p.fg, 1)
		str(t.x, t.y+39, 13, trim("Chỉ trưởng/phó nhóm biết bạn rời nhóm.", t.w-45, 13, 0), p.sub, 0)
		drawZaloToggle(t.x+t.w-36, t.y+26, *d.silent, false)
	}
	fill(a.x, a.y+a.h-64, a.w, 1, p.line)
	box(c.x, c.y, c.w, c.h, 5, p.tile)
	center(c.x+c.w/2, c.y+18, pcFontBody, "Hủy", p.fg, 1)
	box(b.x, b.y, b.w, b.h, 5, p.err)
	center(b.x+b.w/2, b.y+18, pcFontBody, d.label, white, 1)
}

func (d *destructiveDialog) click(x, y int) {
	a, c, b, t, _ := d.layout()
	inside := func(r dialogBox) bool { return x >= r.x && x < r.x+r.w && y >= r.y && y < r.y+r.h }
	switch {
	case inside(b):
		acceptDangerDialog()
	case d.silent != nil && inside(t):
		*d.silent = !*d.silent
	case inside(c) || !inside(a) || (x >= a.x+a.w-48 && y < a.y+50):
		modalTitle, modalText, modalAction, dangerDialog = "", "", nil, nil
	}
}
