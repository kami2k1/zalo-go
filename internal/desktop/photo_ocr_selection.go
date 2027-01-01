package desktop

import (
	"image"
	"slices"
	"strings"
	"unicode"
)

type photoOCRSelection struct {
	anchor, end           int // one-based word indices in reading order
	start                 image.Point
	down, dragged, double bool
}

func (s photoOCRSelection) contains(i int) bool {
	return s.end != 0 && i >= min(s.anchor, s.end) && i <= max(s.anchor, s.end)
}

type photoOCRHit struct {
	box  image.Rectangle
	text string
	line int
}

type photoOCRLayout struct {
	media    image.Rectangle
	rotation int
	words    []photoOCRHit
	lines    []image.Rectangle
	mask     []image.Rectangle
	hover    int
}

// lastMediaRect is the *visible* extent after SDL_RenderCopyEx. Rotate the
// logical OCR coordinates first, then fit to that extent, including pan.
func photoOCRMapBox(scan photoOCRScan, box, dst image.Rectangle, rotation int) image.Rectangle {
	w, h := scan.Width, scan.Height
	x0, y0, x1, y1 := box.Min.X, box.Min.Y, box.Max.X, box.Max.Y
	switch rotation {
	case 1:
		x0, y0, x1, y1 = h-y1, x0, h-y0, x1
		w, h = h, w
	case 2:
		x0, y0, x1, y1 = w-x1, h-y1, w-x0, h-y0
	case 3:
		x0, y0, x1, y1 = y0, w-x1, y1, w-x0
		w, h = h, w
	}
	x := func(n int) int { return dst.Min.X + (n*dst.Dx()+w/2)/w }
	y := func(n int) int { return dst.Min.Y + (n*dst.Dy()+h/2)/h }
	return image.Rect(x(x0), y(y0), x(x1), y(y1))
}

func (v *photoViewer) layoutOCR() *photoOCRLayout {
	o := v.ocr
	l := &o.layout
	if l.media == v.lastMediaRect && l.rotation == v.rotation && len(l.words) > 0 {
		return l
	}
	*l = photoOCRLayout{media: v.lastMediaRect, rotation: v.rotation, words: l.words[:0], lines: l.lines[:0]}
	for n, row := range o.scan.Lines {
		var line image.Rectangle
		for _, w := range row {
			b := photoOCRMapBox(o.scan, w.Box, l.media, l.rotation)
			line = line.Union(b)
			l.words = append(l.words, photoOCRHit{b, w.Text, n})
		}
		if !line.Empty() {
			l.lines = append(l.lines, line)
		}
	}
	return l
}

// The dim layer has holes over text, including the spaces between words.
// Split only at line boundaries and cache the disjoint bands until the
// image moves, rotates or resizes, so repeated paints do no image readback.
func (l *photoOCRLayout) makeMask() {
	ys := []int{l.media.Min.Y, l.media.Max.Y}
	for _, b := range l.lines {
		ys = append(ys, b.Min.Y, b.Max.Y)
	}
	slices.Sort(ys)
	ys = slices.Compact(ys)
	spans := slices.Clone(l.lines)
	slices.SortFunc(spans, func(a, b image.Rectangle) int { return a.Min.X - b.Min.X })
	l.mask = make([]image.Rectangle, 0, len(ys)*2)
	for i, top := range ys[:len(ys)-1] {
		bottom, left := ys[i+1], l.media.Min.X
		for _, b := range spans {
			if top >= b.Max.Y || bottom <= b.Min.Y {
				continue
			}
			if b.Min.X > left {
				l.mask = append(l.mask, image.Rect(left, top, b.Min.X, bottom))
			}
			left = max(left, b.Max.X)
		}
		if left < l.media.Max.X {
			l.mask = append(l.mask, image.Rect(left, top, l.media.Max.X, bottom))
		}
	}
}

func (v *photoViewer) drawOCR() {
	o := v.ocr
	if !v.ocrReady(o) || v.lastMediaRect.Empty() {
		return
	}
	l := v.layoutOCR()
	if o.dim {
		if l.mask == nil {
			l.makeMask()
		}
		for _, b := range l.mask {
			tint(b.Min.X, b.Min.Y, b.Dx(), b.Dy(), 0, 115)
		}
	}
	for i, w := range l.words {
		b := w.box
		if o.selection.contains(i + 1) {
			tint(b.Min.X, b.Min.Y, b.Dx(), b.Dy(), 0x005ae0, 128)
		} else if l.hover == i+1 {
			drawDashedBorderRect(b.Min.X, b.Min.Y, b.Dx(), b.Dy(), 1, 0x66a6ff)
		}
	}
}

func (l *photoOCRLayout) wordAt(pt image.Point, closest bool) int {
	best, index := 0, 0
	for i, w := range l.words {
		b := w.box
		if b.Empty() {
			continue
		}
		if pt.In(b) {
			return i + 1
		}
		if closest {
			dx := max(b.Min.X-pt.X, pt.X-b.Max.X, 0)
			dy := max(b.Min.Y-pt.Y, pt.Y-b.Max.Y, 0)
			if d := dx*dx + dy*dy; index == 0 || d < best {
				best, index = d, i+1
			}
		}
	}
	return index
}

func (v *photoViewer) ocrMouseDown(x, y int, double bool) bool {
	if !v.ocrReady(v.ocr) {
		return false
	}
	pt := image.Pt(x, y)
	i := v.layoutOCR().wordAt(pt, false)
	v.ocr.selection = photoOCRSelection{}
	if i == 0 {
		return false
	}
	v.ocr.selection = photoOCRSelection{anchor: i, start: pt, down: true, double: double}
	v.dragging = false
	return true
}

func (v *photoViewer) ocrMotion(x, y int, left bool) bool {
	if v.ocr == nil || !v.ocr.selection.down {
		return false
	}
	if !v.ocrReady(v.ocr) || !left {
		v.ocr.selection.down = false
		return true
	}
	s := &v.ocr.selection
	dx, dy := x-s.start.X, y-s.start.Y
	if s.dragged || dx*dx+dy*dy >= 9 {
		s.dragged = true
		s.end = v.layoutOCR().wordAt(image.Pt(x, y), true)
	}
	return true
}

func (v *photoViewer) ocrMouseUp() bool {
	if v.ocr == nil || !v.ocr.selection.down {
		return false
	}
	s := &v.ocr.selection
	s.down = false
	if !v.ocrReady(v.ocr) || s.dragged {
		return true
	}
	if s.double {
		s.end = s.anchor
		return true
	}
	word := v.layoutOCR().words[s.anchor-1]
	if _, url := photoOCRTarget(word.text); url != "" {
		openExternalLinkSafe(url)
	}
	return true
}

func (v *photoViewer) ocrHover(pt image.Point, canvas int) bool {
	if !v.ocrReady(v.ocr) {
		return false
	}
	l := v.layoutOCR()
	i := 0
	if pt.X < canvas && pt.Y >= viewerHeaderH && pt.Y < H-viewerFooterH && !pt.In(v.captionBoxRect) {
		i = l.wordAt(pt, false)
	}
	if i == l.hover {
		return false
	}
	if i > 0 && !v.ocr.selection.down {
		if label, _ := photoOCRTarget(l.words[i-1].text); label == photoOCRCopySelection {
			i = 0
		}
	} else {
		i = 0
	}
	changed := l.hover != i
	l.hover = i
	return changed
}

func (v *photoViewer) ocrSelectedText() string {
	if !v.ocrReady(v.ocr) || v.ocr.selection.end == 0 {
		return ""
	}
	s := v.ocr.selection
	words := v.layoutOCR().words
	lo, hi := min(s.anchor, s.end), max(s.anchor, s.end)
	if lo < 1 || hi > len(words) {
		return ""
	}
	var line strings.Builder
	var rows []string
	for i := lo - 1; i < hi; i++ {
		w := words[i]
		if i >= lo && w.line != words[i-1].line {
			rows = append(rows, strings.TrimRightFunc(line.String(), unicode.IsSpace))
			line.Reset()
		}
		line.WriteString(w.text)
	}
	rows = append(rows, strings.TrimRightFunc(line.String(), unicode.IsSpace))
	return strings.Join(rows, "\n")
}

func (v *photoViewer) ocrKeyDown(code int) bool {
	o := v.ocr
	if o == nil {
		return false
	}
	switch code {
	case 'a', 'A':
		if !v.ocrReady(o) {
			return false
		}
		o.selection = photoOCRSelection{anchor: 1, end: len(v.layoutOCR().words)}
		return true
	case 'c', 'C':
		if o.selection.end == 0 {
			return false
		}
		// Never fall through to copying the image when a selection is revoked.
		if text := v.ocrSelectedText(); text != "" {
			copyText(text)
		}
		return true
	}
	return false
}

const photoOCRCopySelection = "Copy nội dung đã chọn"

func photoOCRTarget(text string) (label, url string) {
	token := strings.TrimSpace(text)
	prefix, core, suffix, target, ok := extractInlineLinkToken(token)
	if ok && prefix == "" && suffix == "" && core == token {
		switch {
		case strings.HasPrefix(target, "tel:"):
			return "Copy số " + token, ""
		case strings.HasPrefix(target, "mailto:"):
			return "Copy email", ""
		default:
			if _, ok := parseWebAddress(target); ok && !isDangerousURL(target) {
				return "Copy link", target
			}
		}
	}
	return photoOCRCopySelection, ""
}

// Menu actions must be bound to the same word range and frame. No text is
// copied into a closure that could survive a recall or account switch.
func (v *photoViewer) addOCRCopy(b *menuBuilder, includeOpen bool) {
	o := v.ocr
	text := v.ocrSelectedText()
	if text == "" {
		return
	}
	sel := o.selection
	label, url := photoOCRTarget(text)
	current := func() string {
		if v.ocr != o || sel != o.selection {
			return ""
		}
		return v.ocrSelectedText()
	}
	b.add("Copy_24_Line", label, func() {
		if text := current(); text != "" {
			copyText(text)
		}
	})
	if includeOpen && url != "" {
		b.add("Link_24_Line", "Mở bằng trình duyệt", func() {
			if _, url := photoOCRTarget(current()); url != "" {
				openExternalLinkSafe(url)
			}
		})
	}
}

func (v *photoViewer) addOCRMenu(b *menuBuilder, x, y int, entry photoEntry) {
	if v == nil || !v.entry.sameSelection(entry) {
		return
	}
	a, show := v.ocrAction()
	if !show {
		return
	}
	if a.disabled {
		b.addDisabled(a.icon, a.tooltip, nil)
		return
	}
	o := v.ocr
	if _, _, copySelected := photoViewerOCRSettings(); copySelected && o.selection.contains(v.layoutOCR().wordAt(image.Pt(x, y), false)) {
		v.addOCRCopy(b, false)
	}
	b.add(a.icon, a.tooltip, func() {
		if o == v.ocr && v.ocrReady(o) {
			v.runOCR()
		}
	})
}

func (v *photoViewer) ocrContextMenu(x, y int) bool {
	if !v.ocrReady(v.ocr) || image.Pt(x, y).In(v.captionBoxRect) {
		return false
	}
	l := v.layoutOCR()
	i := l.wordAt(image.Pt(x, y), false)
	if i == 0 {
		return false
	}
	_, _, copySelected := photoViewerOCRSettings()
	s := &v.ocr.selection
	if s.contains(i) {
		if copySelected {
			return false
		}
	} else {
		label, _ := photoOCRTarget(l.words[i-1].text)
		if label == photoOCRCopySelection && !copySelected {
			return false
		}
		*s = photoOCRSelection{anchor: i, end: i}
		if label == photoOCRCopySelection {
			return false
		}
	}
	var b menuBuilder
	v.addOCRCopy(&b, true)
	if len(b.items) == 0 {
		return false
	}
	popupStyled(x, y, b.items)
	menuKindTag = "ptv"
	return true
}
