package desktop

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

const (
	mentionAllID    model.ID = "-1"
	mentionAllTag            = "@All"
	mentionTypeUser          = 0
	mentionTypeAll           = 1
)

// Zalo PC RTF color palette (compact-app-pc.pretty.js module jLRg).
const (
	rtfColorBlack  uint32 = 0x050a19
	rtfColorGreen  uint32 = 0x15a85f
	rtfColorYellow uint32 = 0xf7b503
	rtfColorOrange uint32 = 0xf27806
	rtfColorRed    uint32 = 0xdb342e
)

type rtfColorChoice struct {
	code  string
	label string
	hex   uint32
}

var rtfColors = []rtfColorChoice{
	{code: "c_db342e", label: "Màu chữ: Đỏ", hex: rtfColorRed},
	{code: "c_f27806", label: "Màu chữ: Cam", hex: rtfColorOrange},
	{code: "c_f7b503", label: "Màu chữ: Vàng", hex: rtfColorYellow},
	{code: "c_15a85f", label: "Màu chữ: Xanh lá", hex: rtfColorGreen},
	{code: "c_000000", label: "Màu chữ: Mặc định", hex: 0},
}

type rtfFontSizeChoice struct {
	code  string
	label string
	size  uint8
}

var rtfFontSizeChoices = []rtfFontSizeChoice{
	{code: "f_20", label: "Rất lớn", size: 20},
	{code: "f_18", label: "Lớn", size: 18},
	{code: "f_15", label: "Trung bình", size: 15},
	{code: "f_13", label: "Nhỏ", size: 13},
}

// Offsets in the wire format count UTF-16 code units. The editor keeps
// grapheme indices and converts only at edit boundaries.
type richText struct {
	styles   []model.StyleSpan
	mentions []model.Mention
	urgency  model.Urgency
}

type charStyle struct {
	bits   byte   // bit0=b, bit1=i, bit2=u, bit3=s
	color  uint32 // 0 = default, else 0xRRGGBB
	list   byte   // 0 = none, 1 = lst_1 (unordered), 2 = lst_2 (ordered)
	size   uint8  // 0 = default (15), else 12..40
	indent uint8  // 0 = none, else 1..200
}

func units(s string) int {
	n := 0
	for _, c := range s {
		n += utf16.RuneLen(c)
	}
	return n
}

func parseStyle(s string) (charStyle, bool) {
	if s == "" {
		return charStyle{}, false
	}
	var cs charStyle
	for _, raw := range strings.Split(s, ",") {
		if raw == "" {
			return charStyle{}, false
		}
		if len(raw) == 1 {
			if idx := strings.IndexByte(styleCodes, raw[0]); idx >= 0 {
				cs.bits |= 1 << idx
				continue
			}
			return charStyle{}, false
		}
		switch {
		case raw == "lst_1":
			cs.list = 1
		case raw == "lst_2":
			cs.list = 2
		case strings.HasPrefix(raw, "c_") && len(raw) == 8:
			v, err := strconv.ParseUint(raw[2:], 16, 32)
			if err != nil {
				return charStyle{}, false
			}
			if uint32(v) == 0 || uint32(v) == rtfColorBlack {
				return charStyle{}, false
			}
			cs.color = uint32(v)
		case strings.HasPrefix(raw, "f_"):
			v, err := strconv.Atoi(raw[2:])
			if err != nil || v < 12 || v > 40 || v == 15 {
				return charStyle{}, false
			}
			cs.size = uint8(v)
		case strings.HasPrefix(raw, "ind_"):
			v, err := strconv.Atoi(raw[4:])
			if err != nil || v < 1 || v > 200 {
				return charStyle{}, false
			}
			cs.indent = uint8(v)
		default:
			return charStyle{}, false
		}
	}
	return cs, cs != (charStyle{})
}

func (cs charStyle) encode() string {
	var codes []string
	switch cs.list {
	case 1:
		codes = append(codes, "lst_1")
	case 2:
		codes = append(codes, "lst_2")
	}
	for k, v := range styleCodes {
		if cs.bits&(1<<k) != 0 {
			codes = append(codes, string(v))
		}
	}
	if cs.size != 0 && cs.size != 15 {
		codes = append(codes, fmt.Sprintf("f_%d", cs.size))
	}
	if cs.indent != 0 {
		codes = append(codes, fmt.Sprintf("ind_%d", cs.indent))
	}
	if cs.color != 0 && cs.color != rtfColorBlack {
		codes = append(codes, fmt.Sprintf("c_%06x", cs.color&0xffffff))
	}
	return strings.Join(codes, ",")
}

func (cs *charStyle) merge(other charStyle) {
	cs.bits |= other.bits
	if other.color != 0 {
		cs.color = other.color
	}
	if other.list != 0 {
		cs.list = other.list
	}
	if other.size != 0 {
		cs.size = other.size
	}
	if other.indent != 0 {
		cs.indent = other.indent
	}
}

func encodeStyleMarks(marks []charStyle) []model.StyleSpan {
	var spans []model.StyleSpan
	for i := 0; i < len(marks); {
		j := i + 1
		for j < len(marks) && marks[j] == marks[i] {
			j++
		}
		if marks[i] != (charStyle{}) {
			if st := marks[i].encode(); st != "" {
				spans = append(spans, model.StyleSpan{Start: i, Len: j - i, Style: st})
			}
		}
		i = j
	}
	return spans
}

func coalesceStyles(spans []model.StyleSpan) []model.StyleSpan {
	if len(spans) <= 1 {
		return spans
	}
	out := spans[:0]
	for _, s := range spans {
		if s.Len <= 0 || s.Style == "" {
			continue
		}
		if n := len(out); n > 0 && out[n-1].Start+out[n-1].Len == s.Start && out[n-1].Style == s.Style {
			out[n-1].Len += s.Len
			continue
		}
		out = append(out, s)
	}
	return out
}

func (e *draftEditor) adjustRich(i, j int, insert string) {
	if len(e.mentions)+len(e.styles) == 0 {
		return
	}
	a, b := units(e.text[:i]), units(e.text[:j])
	delta := units(insert) - (b - a)
	var mentions []model.Mention
	for _, m := range e.mentions {
		if m.Offset >= b {
			m.Offset += delta
		} else if m.Offset+m.Length > a {
			continue
		}
		mentions = append(mentions, m)
	}
	e.mentions = mentions
	var spans []model.StyleSpan
	for _, s := range e.styles {
		end := s.Start + s.Len
		switch {
		case s.Start >= b:
			s.Start += delta
		case end <= a:
		case s.Start < a && end > b:
			s.Len += delta
		case s.Start < a:
			s.Len = a - s.Start
		case end > b:
			s.Start = b + delta
			s.Len = end - b
		default:
			continue
		}
		if s.Len > 0 {
			spans = append(spans, s)
		}
	}
	e.styles = coalesceStyles(spans)
}

// snapRichToGraphemes ensures no style or mention span splits a Unicode
// grapheme cluster (surrogate pairs, Vietnamese combining marks, or ZWJ emoji)
// after an edit merges adjacent code points into one grapheme cluster.
func (e *draftEditor) snapRichToGraphemes() {
	if len(e.mentions)+len(e.styles) == 0 {
		return
	}
	total := units(e.text)
	if total == 0 {
		e.mentions = nil
		e.styles = nil
		return
	}
	boundary := make([]bool, total+1)
	gStart := make([]int, total)
	gEnd := make([]int, total)
	pos := 0
	for k := 0; k < e.end(); k++ {
		boundary[pos] = true
		w := units(e.part(k, k+1))
		for u := pos; u < pos+w && u < total; u++ {
			gStart[u] = pos
			gEnd[u] = pos + w
		}
		pos += w
	}
	boundary[pos] = true
	if len(e.mentions) > 0 {
		var validMentions []model.Mention
		for _, m := range e.mentions {
			if m.Offset >= 0 && m.Length > 0 && m.Offset+m.Length <= pos && boundary[m.Offset] && boundary[m.Offset+m.Length] {
				validMentions = append(validMentions, m)
			}
		}
		e.mentions = validMentions
	}
	if len(e.styles) > 0 {
		needsSnap := false
		for _, s := range e.styles {
			if s.Start < 0 || s.Len <= 0 || s.Start+s.Len > pos || !boundary[s.Start] || !boundary[s.Start+s.Len] {
				needsSnap = true
				break
			}
		}
		if needsSnap {
			marks := make([]charStyle, pos)
			for _, s := range e.styles {
				cs, ok := parseStyle(s.Style)
				if !ok || s.Len <= 0 || s.Start >= pos || s.Start+s.Len <= 0 {
					continue
				}
				lo := max(0, s.Start)
				hi := min(pos, s.Start+s.Len)
				if lo >= hi {
					continue
				}
				lo = gStart[lo]
				if hi < pos && !boundary[hi] {
					hi = gEnd[hi]
				}
				for u := lo; u < hi && u < pos; u++ {
					marks[u].merge(cs)
				}
			}
			spans := encodeStyleMarks(marks)
			if len(spans) <= 128 {
				e.styles = spans
			}
		}
	}
}

// In plain-text mode keyboard formatting only converts a selection.
// Ctrl+I on a collapsed caret focuses the editor. Once RTF is active these
// shortcuts can change the pending style without editing existing text.
func (e *draftEditor) formatShortcut(code int, shift, alt bool) bool {
	if alt || e.composing() || shift {
		return false
	}
	switch code {
	case 'b', 'i', 'u':
	default:
		return false
	}
	a, b := e.span()
	if !e.rtfMode && a == b {
		if code == 'i' {
			focus = "draft"
		}
		return true
	}
	e.toggleStyle(string(rune(code)))
	if !e.rtfMode {
		closeAllComposerPopovers()
		e.rtfMode = true
		e.lines = nil
	}
	return true
}

func (e *draftEditor) selectedUnits() (int, int) {
	a, b := e.span()
	if a == b {
		a, b = 0, e.end()
	}
	return units(e.part(0, a)), units(e.part(0, b))
}

const styleCodes = "bius"

func styleBits(s string) byte {
	cs, _ := parseStyle(s)
	return cs.bits
}

func (e *draftEditor) styleMarks() []charStyle {
	buf := make([]charStyle, units(e.text))
	for _, s := range e.styles {
		cs, ok := parseStyle(s.Style)
		if !ok {
			continue
		}
		for j := max(0, s.Start); j < min(len(buf), s.Start+s.Len); j++ {
			buf[j].merge(cs)
		}
	}
	return buf
}

func (e *draftEditor) marks() []byte {
	sm := e.styleMarks()
	buf := make([]byte, len(sm))
	for i, cs := range sm {
		buf[i] = cs.bits
	}
	return buf
}

func lineRangesUTF16(text string, a, b int) [][2]int {
	total := units(text)
	a = max(0, min(total, a))
	b = max(a, min(total, b))
	var ranges [][2]int
	lineStart := 0
	pos := 0
	flush := func(lineEnd int) {
		if lineEnd > lineStart && lineEnd > a && lineStart < b {
			ranges = append(ranges, [2]int{lineStart, lineEnd})
		}
	}
	for _, r := range text {
		w := utf16.RuneLen(r)
		if r == '\n' {
			flush(pos)
			lineStart = pos + w
		}
		pos += w
	}
	flush(pos)
	return ranges
}

func paragraphRangeAtCaretUTF16(text string, caretU int) [][2]int {
	total := units(text)
	caretU = max(0, min(total, caretU))
	lineStart := 0
	pos := 0
	for _, r := range text {
		w := utf16.RuneLen(r)
		if r == '\n' {
			if caretU >= lineStart && caretU <= pos {
				if pos > lineStart {
					return [][2]int{{lineStart, pos}}
				}
				return nil
			}
			lineStart = pos + w
		}
		pos += w
	}
	if caretU >= lineStart && caretU <= pos && pos > lineStart {
		return [][2]int{{lineStart, pos}}
	}
	return nil
}

func toggleCodeOnPending(pending *charStyle, code string) bool {
	if code == "c_000000" || code == fmt.Sprintf("c_%06x", rtfColorBlack) {
		pending.color = 0
		return true
	}
	if code == "f_15" {
		pending.size = 0
		return true
	}
	cs, ok := parseStyle(code)
	if !ok {
		return false
	}
	switch {
	case cs.bits != 0:
		if pending.bits&cs.bits == cs.bits {
			pending.bits &^= cs.bits
		} else {
			pending.bits |= cs.bits
		}
	case cs.color != 0:
		if pending.color == cs.color {
			pending.color = 0
		} else {
			pending.color = cs.color
		}
	case cs.list != 0:
		if pending.list == cs.list {
			pending.list = 0
		} else {
			pending.list = cs.list
		}
	case cs.size != 0:
		if pending.size == cs.size {
			pending.size = 0
		} else {
			pending.size = cs.size
		}
	case cs.indent != 0:
		if pending.indent == cs.indent {
			pending.indent = 0
		} else {
			pending.indent = cs.indent
		}
	}
	return true
}

func (e *draftEditor) toggleRTFMode() {
	if composerReadOnly() {
		return
	}
	if e.rtfMode {
		e.exitRTFMode()
		return
	}
	closeAllComposerPopovers()
	e.rtfMode = true
	e.rtfExpanded = false
	e.lines = nil
	focus = "draft"
}

func (e *draftEditor) exitRTFMode() {
	e.rtfMode = false
	e.rtfExpanded = false
	rtfBar.subPop = ""
	e.lines = nil
}

func (e *draftEditor) toggleRTFExpand() {
	if !e.rtfMode {
		e.rtfMode = true
	}
	e.rtfExpanded = !e.rtfExpanded
	e.lines = nil
	focus = "draft"
}

func (e *draftEditor) activeRTFStyle() charStyle {
	selA, selB := e.span()
	if e.end() == 0 {
		return e.pendingStyle
	}
	if selA == selB && e.rtfMode && e.hasPendingStyle {
		return e.pendingStyle
	}
	sm := e.styleMarks()
	if len(sm) == 0 {
		return e.pendingStyle
	}
	if selA != selB {
		aU, bU := units(e.part(0, selA)), units(e.part(0, selB))
		if aU < bU && bU <= len(sm) {
			cur := sm[aU]
			for j := aU + 1; j < bU; j++ {
				cur.bits &= sm[j].bits
				if cur.color != sm[j].color {
					cur.color = 0
				}
				if cur.size != sm[j].size {
					cur.size = 0
				}
				if cur.list != sm[j].list {
					cur.list = 0
				}
				if cur.indent != sm[j].indent {
					cur.indent = 0
				}
			}
			return cur
		}
	}
	caretU := units(e.part(0, e.head))
	idx := min(len(sm)-1, max(0, caretU-1))
	return sm[idx]
}

func (e *draftEditor) toggleStyle(code string) {
	selA, selB := e.span()
	// Empty draft OR caret-only inline toggle inside --rtf-mode: update pending typing style (NO toast!).
	if e.end() == 0 {
		if toggleCodeOnPending(&e.pendingStyle, code) {
			e.hasPendingStyle = true
			e.lines = nil
			focus = "draft"
		}
		return
	}
	isBlock := code == "lst_1" || code == "lst_2" || strings.HasPrefix(code, "ind_")
	if selA == selB && e.rtfMode && !isBlock {
		base := e.activeRTFStyle()
		if toggleCodeOnPending(&base, code) {
			e.pendingStyle = base
			e.hasPendingStyle = true
			focus = "draft"
		}
		return
	}

	a, b := e.selectedUnits()
	marks := e.styleMarks()
	if code == "c_000000" || code == fmt.Sprintf("c_%06x", rtfColorBlack) {
		for j := a; j < b; j++ {
			marks[j].color = 0
		}
		e.pendingStyle.color = 0
	} else if code == "f_15" {
		for j := a; j < b; j++ {
			marks[j].size = 0
		}
		e.pendingStyle.size = 0
	} else {
		cs, ok := parseStyle(code)
		if !ok {
			return
		}
		switch {
		case cs.bits != 0:
			unset := true
			for _, v := range marks[a:b] {
				if v.bits&cs.bits != cs.bits {
					unset = false
					break
				}
			}
			for j := a; j < b; j++ {
				if unset {
					marks[j].bits &^= cs.bits
				} else {
					marks[j].bits |= cs.bits
				}
			}
		case cs.color != 0:
			unset := true
			for _, v := range marks[a:b] {
				if v.color != cs.color {
					unset = false
					break
				}
			}
			for j := a; j < b; j++ {
				if unset {
					marks[j].color = 0
				} else {
					marks[j].color = cs.color
				}
			}
		case cs.list != 0:
			var lines [][2]int
			if selA == selB && e.rtfMode {
				lines = paragraphRangeAtCaretUTF16(e.text, units(e.part(0, e.head)))
			} else {
				lines = lineRangesUTF16(e.text, a, b)
			}
			if len(lines) == 0 {
				toggleCodeOnPending(&e.pendingStyle, code)
				e.hasPendingStyle = true
				return
			}
			unset := true
			for _, lr := range lines {
				for j := lr[0]; j < lr[1]; j++ {
					if marks[j].list != cs.list {
						unset = false
						break
					}
				}
				if !unset {
					break
				}
			}
			for _, lr := range lines {
				for j := lr[0]; j < lr[1]; j++ {
					if unset {
						marks[j].list = 0
					} else {
						marks[j].list = cs.list
					}
				}
			}
		case cs.size != 0:
			unset := true
			for _, v := range marks[a:b] {
				if v.size != cs.size {
					unset = false
					break
				}
			}
			for j := a; j < b; j++ {
				if unset {
					marks[j].size = 0
				} else {
					marks[j].size = cs.size
				}
			}
		case cs.indent != 0:
			unset := true
			for _, v := range marks[a:b] {
				if v.indent != cs.indent {
					unset = false
					break
				}
			}
			for j := a; j < b; j++ {
				if unset {
					marks[j].indent = 0
				} else {
					marks[j].indent = cs.indent
				}
			}
		}
	}
	spans := encodeStyleMarks(marks)
	if len(spans) > 128 {
		notice("Có quá nhiều đoạn định dạng")
		return
	}
	if !e.standalone {
		preserveActiveDraftOnce = false
	}
	e.undo = pushEdit(e.undo, e.editState)
	e.redo = nil
	e.styles = spans
	e.lines = nil
	focus = "draft"
}

func (e *draftEditor) adjustIndent(delta int) {
	if delta == 0 {
		return
	}
	if e.end() == 0 {
		cur := int(e.pendingStyle.indent)
		next := max(0, min(5, cur+delta))
		e.pendingStyle.indent = uint8(next)
		e.hasPendingStyle = true
		e.lines = nil
		focus = "draft"
		return
	}
	selA, selB := e.span()
	var lines [][2]int
	if selA == selB {
		lines = paragraphRangeAtCaretUTF16(e.text, units(e.part(0, e.head)))
	} else {
		lines = lineRangesUTF16(e.text, units(e.part(0, selA)), units(e.part(0, selB)))
	}
	if len(lines) == 0 {
		cur := int(e.pendingStyle.indent)
		e.pendingStyle.indent = uint8(max(0, min(5, cur+delta)))
		e.hasPendingStyle = true
		return
	}
	marks := e.styleMarks()
	changed := false
	for _, lr := range lines {
		for j := lr[0]; j < lr[1]; j++ {
			cur := int(marks[j].indent)
			if cur > 10 {
				cur = cur / 18
			}
			next := max(0, min(5, cur+delta))
			if uint8(next) != marks[j].indent {
				marks[j].indent = uint8(next)
				changed = true
			}
		}
	}
	if !changed {
		return
	}
	spans := encodeStyleMarks(marks)
	if len(spans) > 128 {
		notice("Có quá nhiều đoạn định dạng")
		return
	}
	if !e.standalone {
		preserveActiveDraftOnce = false
	}
	e.undo = pushEdit(e.undo, e.editState)
	e.redo = nil
	e.styles = spans
	e.lines = nil
	focus = "draft"
}

func (e *draftEditor) clearFormatting() {
	selA, selB := e.span()
	if !e.standalone {
		preserveActiveDraftOnce = false
	}
	e.undo = pushEdit(e.undo, e.editState)
	e.redo = nil
	if selA != selB && e.end() > 0 {
		aU, bU := units(e.part(0, selA)), units(e.part(0, selB))
		marks := e.styleMarks()
		for j := max(0, aU); j < min(len(marks), bU); j++ {
			marks[j] = charStyle{}
		}
		e.styles = encodeStyleMarks(marks)
	} else {
		e.styles = nil
	}
	e.pendingStyle = charStyle{}
	e.hasPendingStyle = false
	e.lines = nil
	focus = "draft"
}

func (e *draftEditor) paintLine(tx, cy int, l draftLine) {
	if len(e.styles)+len(e.mentions) == 0 {
		str(tx, cy, pcFontInput, e.part(l.start, l.end), theme.fg, 0)
		return
	}
	styles := e.styleMarks()
	mentioned := make([]bool, len(styles))
	for _, m := range e.mentions {
		for k := max(0, m.Offset); k < min(len(mentioned), m.Offset+m.Length); k++ {
			mentioned[k] = true
		}
	}
	type paintKey struct {
		bits    byte
		color   uint32
		size    uint8
		mention bool
	}
	keyAt := func(p int) paintKey {
		if p < 0 || p >= len(styles) {
			return paintKey{}
		}
		return paintKey{
			bits:    styles[p].bits,
			color:   styles[p].color,
			size:    styles[p].size,
			mention: mentioned[p],
		}
	}
	pos := units(e.part(0, l.start))
	for a := l.start; a < l.end; {
		k := keyAt(pos)
		b := a + 1
		pos += units(e.part(a, b))
		for b < l.end && keyAt(pos) == k {
			pos += units(e.part(b, b+1))
			b++
		}
		x := tx
		fg := theme.fg
		if k.color != 0 {
			fg = k.color
		}
		if k.mention {
			fg = theme.accent
		}
		style := rtfFontStyle(k.bits)
		sz := pcFontInput
		if k.size >= 12 && k.size <= 40 {
			sz = int(k.size)
		}
		seg := e.part(a, b)
		w := width(seg, sz, style)
		tx += w
		str(x, cy, sz, seg, fg, style)
		if k.bits&4 != 0 {
			fill(x, cy+sz/2+2, w, 1, fg)
		}
		if k.bits&8 != 0 {
			fill(x, cy, w, 1, fg)
		}
		a = b
	}
}

// formatMenu is retired from blocking modal into inline --rtf-mode toggle.
func formatMenu() {
	currentDraft().toggleRTFMode()
}

// ============================================================================
// Inline .rtf-tools-v2 Toolbar + Size / Color / Overflow Popovers (P6B-02)
// ============================================================================

type rtfToolID string

const (
	rtfToolBold      rtfToolID = "bold"
	rtfToolItalic    rtfToolID = "italic"
	rtfToolUnderline rtfToolID = "underline"
	rtfToolStrike    rtfToolID = "strike"
	rtfToolSize      rtfToolID = "size"
	rtfToolColor     rtfToolID = "color"
	rtfToolErase     rtfToolID = "erase"
	rtfToolBullet    rtfToolID = "bullet"
	rtfToolNumber    rtfToolID = "number"
	rtfToolIncIndent rtfToolID = "inc-indent"
	rtfToolDecIndent rtfToolID = "dec-indent"
	rtfToolUndo      rtfToolID = "undo"
	rtfToolRedo      rtfToolID = "redo"
	rtfToolMore      rtfToolID = "more"
	rtfToolExpand    rtfToolID = "expand"
)

type rtfToolSpec struct {
	id   rtfToolID
	icon string
	tip  string
}

type rtfToolHit struct {
	spec     rtfToolSpec
	rect     shellRect
	disabled bool
	active   bool
}

type rtfSubHit struct {
	key     string
	rect    shellRect
	onClick func()
}

type rtfToolsState struct {
	hits         []rtfToolHit
	hoverID      rtfToolID
	subPop       string // "", "size", "color", "more"
	subAnchor    shellRect
	subBounds    shellRect
	subHits      []rtfSubHit
	subHoverKey  string
	overflowList []rtfToolID
}

var rtfBar rtfToolsState

func rtfToolMeta(id rtfToolID, hasSel bool) rtfToolSpec {
	switch id {
	case rtfToolBold:
		return rtfToolSpec{id, "Bold_24_Line", "In đậm (Ctrl+B)"}
	case rtfToolItalic:
		return rtfToolSpec{id, "Italic_24_Line", "In nghiêng (Ctrl+I)"}
	case rtfToolUnderline:
		return rtfToolSpec{id, "Underline_24_Line", "Gạch chân (Ctrl+U)"}
	case rtfToolStrike:
		return rtfToolSpec{id, "Strikethrough_24_Line", "Gạch ngang chữ"}
	case rtfToolSize:
		return rtfToolSpec{id, "Titlecase_24_Line", "Cỡ chữ"}
	case rtfToolColor:
		return rtfToolSpec{id, "Textcolor_24_Line", "Đổi màu chữ"}
	case rtfToolErase:
		tip := "Bỏ tất cả định dạng"
		if hasSel {
			tip = "Bỏ định dạng nội dung đã chọn"
		}
		return rtfToolSpec{id, "Erase_24_Line", tip}
	case rtfToolBullet:
		return rtfToolSpec{id, "Bullet-list_24_Line", "Gạch đầu dòng"}
	case rtfToolNumber:
		return rtfToolSpec{id, "Number-list_24_Line", "Đánh số"}
	case rtfToolIncIndent:
		return rtfToolSpec{id, "IncreaseIndent_24_Line", "Lùi đầu dòng (Tab)"}
	case rtfToolDecIndent:
		return rtfToolSpec{id, "DecreaseIndent_24_Line", "Bỏ lùi đầu dòng (Shift+Tab)"}
	case rtfToolUndo:
		return rtfToolSpec{id, "Undo_24_Line", "Hoàn tác (Ctrl+Z)"}
	case rtfToolRedo:
		return rtfToolSpec{id, "Redo_24_Line", "Khôi phục hoàn tác (Ctrl+Y)"}
	case rtfToolMore:
		return rtfToolSpec{id, "More_24_Line", "Thêm định dạng"}
	case rtfToolExpand:
		if currentDraft().rtfExpanded {
			return rtfToolSpec{id, "Collapse_24_Line", "Thu gọn"}
		}
		return rtfToolSpec{id, "Expand_24_Line", "Mở rộng"}
	default:
		return rtfToolSpec{}
	}
}

// rtfToolsForWidth implements Zalo PC jLRg responsive breakpoints (656 / 576 / 496px).
func rtfToolsForWidth(barW int) (inline []rtfToolID, overflow []rtfToolID) {
	switch {
	case barW >= 656:
		return []rtfToolID{
			rtfToolBold, rtfToolItalic, rtfToolUnderline, rtfToolStrike,
			rtfToolSize, rtfToolColor, rtfToolErase,
			rtfToolBullet, rtfToolNumber, rtfToolIncIndent, rtfToolDecIndent,
			rtfToolUndo, rtfToolRedo,
		}, nil
	case barW >= 576:
		return []rtfToolID{
			rtfToolBold, rtfToolItalic, rtfToolUnderline, rtfToolStrike,
			rtfToolColor, rtfToolSize, rtfToolErase,
			rtfToolBullet, rtfToolNumber, rtfToolIncIndent, rtfToolMore,
		}, []rtfToolID{rtfToolDecIndent, rtfToolUndo, rtfToolRedo}
	case barW >= 496:
		return []rtfToolID{
			rtfToolBold, rtfToolItalic, rtfToolUnderline, rtfToolStrike,
			rtfToolColor, rtfToolSize, rtfToolErase, rtfToolBullet, rtfToolMore,
		}, []rtfToolID{rtfToolNumber, rtfToolIncIndent, rtfToolDecIndent, rtfToolUndo, rtfToolRedo}
	default:
		return []rtfToolID{
			rtfToolBold, rtfToolItalic, rtfToolUnderline, rtfToolStrike,
			rtfToolColor, rtfToolSize, rtfToolMore,
		}, []rtfToolID{rtfToolErase, rtfToolBullet, rtfToolNumber, rtfToolIncIndent, rtfToolDecIndent, rtfToolUndo, rtfToolRedo}
	}
}

func rtfToolActiveAndDisabled(id rtfToolID, e *draftEditor, cs charStyle) (active, disabled bool) {
	switch id {
	case rtfToolBold:
		return cs.bits&1 != 0, false
	case rtfToolItalic:
		return cs.bits&2 != 0, false
	case rtfToolUnderline:
		return cs.bits&4 != 0, false
	case rtfToolStrike:
		return cs.bits&8 != 0, false
	case rtfToolSize:
		return rtfBar.subPop == "size" || (cs.size != 0 && cs.size != 15), false
	case rtfToolColor:
		return rtfBar.subPop == "color" || cs.color != 0, false
	case rtfToolBullet:
		return cs.list == 1, false
	case rtfToolNumber:
		return cs.list == 2, false
	case rtfToolIncIndent:
		return cs.indent > 0, false
	case rtfToolUndo:
		return false, len(e.undo) == 0
	case rtfToolRedo:
		return false, len(e.redo) == 0
	case rtfToolMore:
		return rtfBar.subPop == "more", false
	case rtfToolExpand:
		return e.rtfExpanded, false
	}
	return false, false
}

func runRTFTool(id rtfToolID, anchor shellRect) {
	e := currentDraft()
	switch id {
	case rtfToolBold:
		e.toggleStyle("b")
	case rtfToolItalic:
		e.toggleStyle("i")
	case rtfToolUnderline:
		e.toggleStyle("u")
	case rtfToolStrike:
		e.toggleStyle("s")
	case rtfToolSize:
		if rtfBar.subPop == "size" {
			rtfBar.subPop = ""
		} else {
			rtfBar.subPop = "size"
			rtfBar.subAnchor = anchor
		}
	case rtfToolColor:
		if rtfBar.subPop == "color" {
			rtfBar.subPop = ""
		} else {
			rtfBar.subPop = "color"
			rtfBar.subAnchor = anchor
		}
	case rtfToolErase:
		e.clearFormatting()
	case rtfToolBullet:
		e.toggleStyle("lst_1")
	case rtfToolNumber:
		e.toggleStyle("lst_2")
	case rtfToolIncIndent:
		e.adjustIndent(1)
	case rtfToolDecIndent:
		e.adjustIndent(-1)
	case rtfToolUndo:
		e.restore(&e.undo, &e.redo)
	case rtfToolRedo:
		e.restore(&e.redo, &e.undo)
	case rtfToolMore:
		if rtfBar.subPop == "more" {
			rtfBar.subPop = ""
		} else {
			rtfBar.subPop = "more"
			rtfBar.subAnchor = anchor
		}
	case rtfToolExpand:
		e.toggleRTFExpand()
	}
}

func drawRTFToolsBar(cl, r, btnY int) {
	e := currentDraft()
	rtfBar.hits = rtfBar.hits[:0]
	if !e.rtfMode {
		rtfBar.subPop = ""
		return
	}
	p := theme
	barW := r - cl
	inline, overflow := rtfToolsForWidth(barW)
	rtfBar.overflowList = overflow
	selA, selB := e.span()
	hasSel := selA != selB
	cs := e.activeRTFStyle()
	emojiR, _ := composerActionRects(cl, r, H)
	maxRight := emojiR.X - 8

	x := cl + 12
	const btnSz = pcRTFBtnSz // 30
	const gap = 4
	hoverFill := shade(0xe5e7eb, 0x38404a)

	for _, id := range inline {
		if x+btnSz > maxRight-46 {
			break
		}
		spec := rtfToolMeta(id, hasSel)
		active, disabled := rtfToolActiveAndDisabled(id, e, cs)
		br := shellRect{x, btnY, btnSz, btnSz}
		ink := p.iconPrimary
		if disabled {
			ink = p.iconDisabled
		} else if active {
			box(br.X, br.Y, br.W, br.H, 4, p.btnTonal)
			ink = p.accent
		} else if rtfBar.hoverID == id {
			box(br.X, br.Y, br.W, br.H, 4, hoverFill)
		}
		ico(spec.icon, br.cx(), br.cy(), pcRTFIconSz, ink)
		if id == rtfToolColor {
			indCol := p.fg
			if cs.color != 0 {
				indCol = cs.color
			}
			box(br.cx()-9, br.Y+22, 18, 2, 1, indCol)
		}
		rtfBar.hits = append(rtfBar.hits, rtfToolHit{spec: spec, rect: br, disabled: disabled, active: active})
		x += btnSz + gap
	}

	// 8px gap + 2x16px .rtf-separator + 8px gap + Expand_24_Line (30x30, 21px icon).
	sepX := x + 4
	if sepX+2+8+btnSz <= maxRight {
		fill(sepX, btnY+(btnSz-16)/2, 2, 16, shade(0xd4d7de, 0x60708a))
		exX := sepX + 2 + 8
		spec := rtfToolMeta(rtfToolExpand, hasSel)
		active, _ := rtfToolActiveAndDisabled(rtfToolExpand, e, cs)
		er := shellRect{exX, btnY, btnSz, btnSz}
		ink := p.iconPrimary
		if active {
			box(er.X, er.Y, er.W, er.H, 4, p.btnTonal)
			ink = p.accent
		} else if rtfBar.hoverID == rtfToolExpand {
			box(er.X, er.Y, er.W, er.H, 4, hoverFill)
		}
		ico(spec.icon, er.cx(), er.cy(), 21, ink)
		rtfBar.hits = append(rtfBar.hits, rtfToolHit{spec: spec, rect: er, active: active})
	}
}

func drawRTFSubPopover() {
	if rtfBar.subPop == "" || !currentDraft().rtfMode {
		rtfBar.subBounds = shellRect{}
		rtfBar.subHits = nil
		return
	}
	p := theme
	e := currentDraft()
	cs := e.activeRTFStyle()
	rtfBar.subHits = rtfBar.subHits[:0]

	switch rtfBar.subPop {
	case "size":
		const popW = 152
		const rowH = 34
		popH := 12 + len(rtfFontSizeChoices)*rowH
		px := max(chatLeft()+8, min(split()-popW-8, rtfBar.subAnchor.X))
		py := max(titleH+8, rtfBar.subAnchor.Y-popH-6)
		rtfBar.subBounds = shellRect{px, py, popW, popH}
		shadowBox(px, py, popW, popH, pcMenuR, shadowOverlay)
		box(px, py, popW, popH, pcMenuR, p.bg)
		strokeBoxAlpha(px, py, popW, popH, pcMenuR, p.borderAlpha.rgb, p.borderAlpha.a)
		curSz := cs.size
		if curSz == 0 {
			curSz = 15
		}
		for i, ch := range rtfFontSizeChoices {
			ch := ch
			rrItem := shellRect{px + 6, py + 6 + i*rowH, popW - 12, rowH}
			key := "size:" + ch.code
			if rtfBar.subHoverKey == key {
				box(rrItem.X, rrItem.Y, rrItem.W, rrItem.H, 4, p.hover)
			}
			str(rrItem.X+10, rrItem.cy(), int(ch.size), ch.label, p.fg, 0)
			if curSz == ch.size {
				ico("Check_24_Line", rrItem.right()-14, rrItem.cy(), 16, p.accent)
			}
			rtfBar.subHits = append(rtfBar.subHits, rtfSubHit{
				key:  key,
				rect: rrItem,
				onClick: func() {
					e.toggleStyle(ch.code)
					rtfBar.subPop = ""
				},
			})
		}

	case "color":
		// .text-color-menu: horizontal 5 swatches (20x20, r=2, 8px gap, 2px active highlight border).
		const sw = 20
		const gap = 8
		const pad = 10
		popW := pad*2 + len(rtfColors)*sw + (len(rtfColors)-1)*gap
		popH := pad*2 + sw
		px := max(chatLeft()+8, min(split()-popW-8, rtfBar.subAnchor.cx()-popW/2))
		py := max(titleH+8, rtfBar.subAnchor.Y-popH-6)
		rtfBar.subBounds = shellRect{px, py, popW, popH}
		shadowBox(px, py, popW, popH, pcMenuR, shadowOverlay)
		box(px, py, popW, popH, pcMenuR, p.bg)
		strokeBoxAlpha(px, py, popW, popH, pcMenuR, p.borderAlpha.rgb, p.borderAlpha.a)
		for i, ch := range rtfColors {
			ch := ch
			sr := shellRect{px + pad + i*(sw+gap), py + pad, sw, sw}
			fillCol := ch.hex
			if fillCol == 0 {
				fillCol = rtfColorBlack
			}
			active := cs.color == ch.hex
			if active {
				box(sr.X-2, sr.Y-2, sr.W+4, sr.H+4, 3, p.accent)
			} else if rtfBar.subHoverKey == "color:"+ch.code {
				box(sr.X-2, sr.Y-2, sr.W+4, sr.H+4, 3, p.hover)
			}
			box(sr.X, sr.Y, sr.W, sr.H, 2, fillCol)
			if fillCol == rtfColorBlack && p == night {
				strokeBoxAlpha(sr.X, sr.Y, sr.W, sr.H, 2, p.borderAlpha.rgb, 140)
			}
			rtfBar.subHits = append(rtfBar.subHits, rtfSubHit{
				key:  "color:" + ch.code,
				rect: sr,
				onClick: func() {
					e.toggleStyle(ch.code)
					rtfBar.subPop = ""
				},
			})
		}

	case "more":
		if len(rtfBar.overflowList) == 0 {
			rtfBar.subPop = ""
			return
		}
		const popW = 216
		const rowH = 34
		popH := 12 + len(rtfBar.overflowList)*rowH
		px := max(chatLeft()+8, min(split()-popW-8, rtfBar.subAnchor.X))
		py := max(titleH+8, rtfBar.subAnchor.Y-popH-6)
		rtfBar.subBounds = shellRect{px, py, popW, popH}
		shadowBox(px, py, popW, popH, pcMenuR, shadowOverlay)
		box(px, py, popW, popH, pcMenuR, p.bg)
		strokeBoxAlpha(px, py, popW, popH, pcMenuR, p.borderAlpha.rgb, p.borderAlpha.a)
		selA, selB := e.span()
		hasSel := selA != selB
		for i, id := range rtfBar.overflowList {
			id := id
			spec := rtfToolMeta(id, hasSel)
			active, disabled := rtfToolActiveAndDisabled(id, e, cs)
			rrItem := shellRect{px + 6, py + 6 + i*rowH, popW - 12, rowH}
			key := "more:" + string(id)
			if !disabled && rtfBar.subHoverKey == key {
				box(rrItem.X, rrItem.Y, rrItem.W, rrItem.H, 4, p.hover)
			}
			ink := p.fg
			if disabled {
				ink = p.fgDisabled
			} else if active {
				ink = p.accent
			}
			ico(spec.icon, rrItem.X+16, rrItem.cy(), 18, ink)
			str(rrItem.X+36, rrItem.cy(), pcFontSmall, trim(spec.tip, popW-54, pcFontSmall, 0), ink, 0)
			if !disabled {
				rtfBar.subHits = append(rtfBar.subHits, rtfSubHit{
					key:  key,
					rect: rrItem,
					onClick: func() {
						rtfBar.subPop = ""
						runRTFTool(id, rtfBar.subAnchor)
					},
				})
			}
		}
	}
}

func rtfToolsHover(x, y int) (key, tip string, anchor shellRect, changed bool) {
	if !currentDraft().rtfMode {
		prev := rtfBar.hoverID != ""
		rtfBar.hoverID = ""
		return "", "", shellRect{}, prev
	}
	var next rtfToolID
	for _, h := range rtfBar.hits {
		if h.rect.contains(x, y) {
			next = h.spec.id
			tip = h.spec.tip
			anchor = h.rect
			break
		}
	}
	changed = next != rtfBar.hoverID
	rtfBar.hoverID = next
	if next != "" {
		return "rtf:" + string(next), tip, anchor, changed
	}
	return "", "", shellRect{}, changed
}

func rtfToolsClick(x, y int) bool {
	if !currentDraft().rtfMode {
		return false
	}
	for _, h := range rtfBar.hits {
		if h.rect.contains(x, y) {
			if !h.disabled {
				runRTFTool(h.spec.id, h.rect)
			}
			return true
		}
	}
	return false
}

// ============================================================================
// Inline @mention Token Replacement & .mention-popover (P6B-03)
// ============================================================================

func (e *draftEditor) mentionAll() bool {
	return e.mention(personChoice{id: mentionAllID, name: "All"})
}

// findMentionTokenAt locates an active `@<query>` token ending at grapheme index head.
func (e *draftEditor) findMentionTokenAt(head int) (start int, query string, ok bool) {
	if len(e.cuts) == 0 {
		e.index()
	}
	head = min(e.end(), max(0, head))
	if head == 0 {
		return 0, "", false
	}
	left := e.part(0, head)
	at := strings.LastIndexByte(left, '@')
	if at < 0 || at > 0 && left[at-1] != ' ' && left[at-1] != '\n' {
		return 0, "", false
	}
	start, ok = slices.BinarySearch(e.cuts, at)
	if !ok {
		return 0, "", false
	}
	query = left[at+1:]
	if query != "" && (query[0] == ' ' || query[0] == '\t' || query[0] == '\n') {
		return 0, "", false
	}
	if len(e.mentions) > 0 {
		a, b := units(left[:at]), units(left)
		for _, m := range e.mentions {
			if a < m.Offset+m.Length && b > m.Offset {
				return 0, "", false
			}
		}
	}
	return start, strings.Join(strings.Fields(query), " "), true
}

func (e *draftEditor) mention(p personChoice) bool {
	return e.insertMention(p, -1)
}

func (e *draftEditor) insertMention(p personChoice, implicitStart int) bool {
	if len(e.cuts) == 0 {
		e.index()
	}
	isAll := p.id == mentionAllID
	name := strings.TrimSpace(p.name)
	if isAll {
		name = "All"
	}
	if name == "" || !utf8.ValidString(name) || strings.ContainsAny(name, "\r\n\x00") || p.id == "" || len(p.id) > 128 || len(e.mentions) >= 50 {
		return false
	}
	a, b := e.span()
	if implicitStart >= 0 && implicitStart <= b {
		a = implicitStart
	} else if a == b {
		if tokStart, _, ok := e.findMentionTokenAt(a); ok {
			a = tokStart
		}
	} else if a > 0 && e.part(a-1, a) == "@" {
		a--
	}
	tag := "@" + name
	mType := mentionTypeUser
	if isAll {
		tag = mentionAllTag
		mType = mentionTypeAll
	}
	off := units(e.part(0, a))
	if len(e.text)-len(e.part(a, b))+len(tag)+1 > draftLimit {
		return false
	}
	before := e.text
	e.replace(a, b, tag+" ")
	if e.text == before {
		return false
	}
	e.mentions = append(slices.Clone(e.mentions), model.Mention{UID: p.id, Offset: off, Length: units(tag), Type: mType})
	slices.SortFunc(e.mentions, func(a, b model.Mention) int { return a.Offset - b.Offset })
	return true
}

type mentionPopItemKind uint8

const (
	mentionItemAll mentionPopItemKind = iota
	mentionItemMember
	mentionItemCmd
)

type mentionPopItem struct {
	kind   mentionPopItemKind
	person personChoice
	cmd    string // "@GIF" or "@STICKER"
	sub    string
}

type mentionRosterFetchRes struct {
	account  *zalo.Client
	info     *model.GroupInfo
	threadID model.ID
	items    []personChoice
	selfID   model.ID
}

type mentionPopoverState struct {
	open          bool
	threadID      model.ID
	slot          int
	tokenStart    int
	tokenEnd      int
	query         string
	items         []mentionPopItem
	selected      int
	scroll        int
	hoverIdx      int
	bounds        shellRect
	privacyNotice string
	loadedRoster  []personChoice
	loadedThread  model.ID
	implicit      bool
	next          implicitMentionCheck
	selfID        model.ID
	loadingThread model.ID
	fetchCh       chan mentionRosterFetchRes
}

var mentionPop = mentionPopoverState{hoverIdx: -1}

func enrichMentionAvatar(p *personChoice) {
	if p == nil || p.id == "" {
		return
	}
	if p.avatar == "" && groups != nil && groups.senderPhotos != nil {
		p.avatar = normalizeTrustedAvatarURL(groups.senderPhotos[p.id.String()])
	}
	if p.avatar == "" && online != nil {
		p.avatar = normalizeTrustedAvatarURL(online.senderPhoto(p.id.String()))
	}
	if p.avatar == "" && groups != nil {
		uidKey := model.ID("u" + p.id.String())
		for j, r := range groups.rows {
			if r.Direct && r.ID == uidKey {
				p.slot = j
				p.avatar = normalizeTrustedAvatarURL(r.Avatar)
				break
			}
		}
	}
}

func gatherGroupRosterForMention(slot int) ([]personChoice, model.ID, bool) {
	if groups == nil || slot < 0 || slot >= len(groups.rows) {
		return nil, "", false
	}
	row := groups.rows[slot]
	if row.Direct {
		return nil, "", false
	}
	if local != nil {
		list := slices.Clone(local.roster(slot))
		for i := range list {
			enrichMentionAvatar(&list[i])
		}
		return list, "self", true
	}
	var selfID model.ID
	if online != nil && online.c != nil {
		selfID = online.c.SelfID()
	}
	if rightPanel.threadID == row.ID && len(rightPanel.members.all) > 0 {
		return rightPanel.members.all, selfID, true
	}
	if mentionPop.loadedThread == row.ID && selfID != "" && mentionPop.selfID == selfID {
		return mentionPop.loadedRoster, selfID, true
	}
	if online != nil {
		if v := online.mentionDirectory.lookup(row.ID); len(v.people) > 0 {
			return v.people, selfID, true
		}
	}
	if mentionPop.implicit {
		return nil, selfID, false
	}
	// Kick off non-blocking roster + avatar hydration in live mode.
	if online != nil && online.c != nil && mentionPop.loadingThread != row.ID {
		mentionPop.loadingThread = row.ID
		ch := make(chan mentionRosterFetchRes, 1)
		mentionPop.fetchCh = ch
		var peers []personChoice
		for j, r := range groups.rows {
			if r.Direct && j < len(people) {
				peers = append(peers, personChoice{
					slot:   j,
					id:     model.ID(strings.TrimPrefix(r.ID.String(), "u")),
					name:   people[j].name,
					avatar: r.Avatar,
				})
			}
		}
		tid := row.ID
		c := online.c
		baseCtx := online.ctx
		if baseCtx == nil {
			baseCtx = context.Background()
		}
		go func() {
			reqCtx, cancel := context.WithTimeout(baseCtx, 12*time.Second)
			defer cancel()
			g, err := c.Group.GetInfo(reqCtx, tid)
			if err != nil || g == nil || g.GroupID.StripGroupPrefix() != tid.StripGroupPrefix() {
				ch <- mentionRosterFetchRes{threadID: tid, account: c}
				wakeUI()
				return
			}
			items, _ := visibleGroupRoster(g, c.SelfID(), peers)
			_, _ = hydrateMissingMembers(reqCtx, c, items, 0, min(len(items), 40))
			ch <- mentionRosterFetchRes{threadID: tid, items: items, selfID: c.SelfID(), info: g, account: c}
			wakeUI()
		}()
	}
	return nil, selfID, false
}

func pollMentionRosterFetch() bool {
	if mentionPop.fetchCh == nil {
		return false
	}
	select {
	case res := <-mentionPop.fetchCh:
		mentionPop.fetchCh = nil
		mentionPop.loadingThread = ""
		if online == nil || online.c != res.account || online.closed.Load() {
			return false
		}
		active := mentionPop.open && mentionPop.threadID == res.threadID && mentionPop.slot == selected
		if res.info == nil {
			if active && len(mentionPop.items) == 0 {
				closeInlineMentionPopover()
				return true
			}
			return false
		}
		mentionPop.loadedRoster = res.items
		mentionPop.loadedThread = res.threadID
		mentionPop.selfID = res.selfID
		publishVisibleGroupPolicy(res.info, res.selfID)
		if active {
			rebuildMentionPopoverItems()
			if len(mentionPop.items) == 0 {
				closeInlineMentionPopover()
			}
		}
		return active
	default:
		return false
	}
}

func rebuildMentionPopoverItems() {
	if !mentionPop.open || groups == nil || mentionPop.slot < 0 || mentionPop.slot >= len(groups.rows) {
		mentionPop.items = nil
		return
	}
	row := groups.rows[mentionPop.slot]
	e := currentDraft()
	mentioned := make(map[model.ID]bool, len(e.mentions))
	for _, m := range e.mentions {
		mentioned[m.UID] = true
	}
	q := mentionPop.query
	items := make([]mentionPopItem, 0, 16)
	mentionPop.privacyNotice = ""

	if !row.Direct {
		policy := policyForThread(row.ID)
		isAdmin := isAdminRole(policy.Role)
		roster, selfID, known := gatherGroupRosterForMention(mentionPop.slot)
		var c *zalo.Client
		if online != nil {
			c = online.c
		}
		cfg := c.ChatDisplayConfig()
		lockMembers := policy.KnownGroup && policy.Setting.LockViewMember != 0 && !isAdmin
		if rightPanel.threadID == row.ID && rightPanel.groupInfo != nil && local == nil {
			isAdmin = resolveGroupRole(rightPanel.groupInfo, selfID).isAdmin()
			lockMembers = rightPanel.groupInfo.Setting.LockViewMember != 0 && !isAdmin
		} else if online != nil && !policy.KnownGroup {
			entry := online.mentionDirectory.lookup(row.ID)
			isAdmin, lockMembers = entry.admin, entry.locked
		}
		// @All follows the account setting and the community policy, not
		// the local hidden-conversation PIN (which is unrelated to membership).
		allowAll := known && len(roster) > 0 && !mentioned[mentionAllID] &&
			canMentionEveryone(cfg, isAdmin, policy.Visibility != 0, row.IsCommunity || policy.IsCommunity, max(row.Members, len(roster)))
		if allowAll && matchMentionWords("All", q, mentionPop.implicit) {
			items = append(items, mentionPopItem{kind: mentionItemAll, person: personChoice{id: mentionAllID, name: "All"}, sub: "Báo cho cả nhóm"})
		}

		if lockMembers {
			if row.IsCommunity {
				mentionPop.privacyNotice = "Cộng đồng chỉ cho phép nhắc đến trưởng/phó cộng đồng"
			} else {
				mentionPop.privacyNotice = "Nhóm chỉ cho phép nhắc đến trưởng/phó nhóm"
			}
		}

		for _, p := range roster {
			if p.id == "" || p.id == selfID || p.id == mentionAllID || mentioned[p.id] {
				continue
			}
			if local == nil && !validID(p.id) {
				continue
			}
			if lockMembers {
				isLeaderOrDeputy := p.role == "Trưởng nhóm" || p.role == "Phó nhóm" || p.id == policy.CreatorID || slices.Contains(policy.AdminIDs, p.id)
				if !isLeaderOrDeputy {
					continue
				}
			}
			if !matchMentionWords(p.name, q, mentionPop.implicit) {
				continue
			}
			items = append(items, mentionPopItem{
				kind:   mentionItemMember,
				person: p,
			})
		}
	}

	sortMentionNames(items)
	// Command suggestions (@GIF, @STICKER) at col 0 when 0 mentions exist.
	if !e.rtfMode && !mentionPop.implicit && mentionPop.tokenStart == 0 && len(e.mentions) == 0 && units(e.text) <= 9 && (e.text == "" || strings.HasPrefix(e.text, "@")) {
		for _, cmd := range []struct{ tag, sub string }{
			{"@GIF", "Tìm kiếm GIF"},
			{"@STICKER", "Tìm sticker"},
		} {
			if strings.HasPrefix(strings.ToLower(cmd.tag), strings.TrimSpace(strings.ToLower(e.text))) {
				items = append(items, mentionPopItem{
					kind: mentionItemCmd,
					cmd:  cmd.tag,
					sub:  cmd.sub,
				})
			}
		}
	}

	mentionPop.items = items
	if len(items) == 0 {
		mentionPop.selected = 0
		mentionPop.scroll = 0
	} else {
		if mentionPop.selected < 0 || mentionPop.selected >= len(items) {
			mentionPop.selected = 0
		}
	}
}

func openInlineMentionPopover(slot int) {
	if groups == nil || slot < 0 || slot >= len(groups.rows) || composerReadOnly() {
		return
	}
	e := currentDraft()
	focus = "draft"
	closeQuickMsgPopovers()
	closeComposerBarPopover()
	tokStart, query, ok := e.findMentionTokenAt(e.head)
	if !ok {
		tokStart = e.head
		query = ""
	}
	cancelImplicitMention()
	mentionPop.implicit = false
	mentionPop.open = true
	mentionPop.slot = slot
	mentionPop.threadID = groups.rows[slot].ID
	mentionPop.tokenStart = tokStart
	mentionPop.tokenEnd = e.head
	mentionPop.query = query
	mentionPop.selected = 0
	mentionPop.scroll = 0
	mentionPop.hoverIdx = -1
	rebuildMentionPopoverItems()
}

func closeInlineMentionPopover() {
	cancelImplicitMention()
	mentionPop.implicit = false
	mentionPop.open = false
	mentionPop.items = nil
	mentionPop.hoverIdx = -1
	mentionPop.bounds = shellRect{}
}

func commitMentionPopoverItem(idx int) bool {
	if !mentionPop.open || idx < 0 || idx >= len(mentionPop.items) {
		return false
	}
	it := mentionPop.items[idx]
	slot := mentionPop.slot
	if groups == nil || slot != selected || slot < 0 || slot >= len(groups.rows) || groups.rows[slot].ID != mentionPop.threadID || composerReadOnly() || selectedBlocked() || focus != "draft" {
		closeInlineMentionPopover()
		return false
	}
	e := currentDraft()
	if e.composing() || e.head != mentionPop.tokenEnd {
		closeInlineMentionPopover()
		return false
	}
	switch it.kind {
	case mentionItemAll, mentionItemMember:
		start := -1
		if mentionPop.implicit {
			a, q, ok := e.nameAtCaret()
			if !ok || a != mentionPop.tokenStart || q != mentionPop.query || !settingsUI.prefs.MentionSuggest {
				closeInlineMentionPopover()
				return false
			}
			start = a
		}
		if !e.insertMention(it.person, start) {
			return false
		}
		closeInlineMentionPopover()
		focus = "draft"
		return true
	case mentionItemCmd:
		a := mentionPop.tokenStart
		b := min(e.end(), max(a, e.head))
		e.replace(a, b, "")
		closeInlineMentionPopover()
		if it.cmd == "@GIF" {
			gifPicker(slot, gifQuery{})
		} else {
			stickerPicker(slot, "")
		}
		return true
	}
	return false
}

// mentionPicker is retired from blocking modal into inline .mention-popover (P6B-03).
func mentionPicker(i int) {
	if groups == nil || i < 0 || i >= len(groups.rows) || groups.rows[i].Direct {
		return
	}
	openInlineMentionPopover(i)
}

func drawInlineMentionPopover() {
	if !mentionPop.open {
		mentionPop.bounds = shellRect{}
		return
	}
	p := theme
	cl := chatLeft()
	r := split()
	const popW = pcMentionPopW  // 300
	const rowH = pcMentionItemH // 48
	const privacyH = 50
	const maxH = pcMentionPopH // 300

	headerH := 0
	if mentionPop.privacyNotice != "" {
		headerH = privacyH
	}
	bodyRows := len(mentionPop.items)
	if bodyRows == 0 {
		bodyRows = 1
	}
	popH := min(maxH, headerH+bodyRows*rowH+12)
	e := currentDraft()
	cr := e.caretRect()
	px := max(cl+8, min(r-popW-8, int(cr.X)-16))
	compTop := H - composerHeight()
	py := max(titleH+8, compTop-popH-8)
	mentionPop.bounds = shellRect{px, py, popW, popH}

	shadowBox(px, py, popW, popH, pcMenuR, shadowOverlay)
	box(px, py, popW, popH, pcMenuR, p.bg)
	strokeBoxAlpha(px, py, popW, popH, pcMenuR, p.borderAlpha.rgb, p.borderAlpha.a)

	curY := py + 6
	if headerH > 0 {
		box(px+8, curY, popW-16, privacyH-8, 4, p.infoBg)
		ico("Info_24_Line", px+22, curY+(privacyH-8)/2, 16, p.accent)
		str(px+36, curY+(privacyH-8)/2, pcFontFootnote, trim(mentionPop.privacyNotice, popW-52, pcFontFootnote, 0), p.sub, 0)
		curY += privacyH
	}

	if len(mentionPop.items) == 0 {
		msg := "Không tìm thấy thành viên"
		if mentionPop.loadingThread == mentionPop.threadID && mentionPop.threadID != "" {
			msg = "Đang tải danh sách thành viên…"
		}
		center(px+popW/2, curY+rowH/2, pcFontBody, msg, p.sub, 0)
		return
	}

	availH := max(rowH, popH-headerH-12)
	vis := max(1, availH/rowH)
	maxScroll := max(0, len(mentionPop.items)-vis)
	mentionPop.scroll = max(0, min(maxScroll, mentionPop.scroll))
	activeBg := shade(0xebecf0, 0x293a57) // --N15

	clipPush(px+1, curY, popW-2, availH)
	for i := mentionPop.scroll; i < min(len(mentionPop.items), mentionPop.scroll+vis); i++ {
		it := mentionPop.items[i]
		ry := curY + (i-mentionPop.scroll)*rowH
		if i == mentionPop.selected {
			box(px+6, ry+2, popW-12, rowH-4, 6, activeBg)
		}
		ax, ay := px+16, ry+(rowH-avaS)/2
		switch it.kind {
		case mentionItemAll:
			if !drawPCAssetRounded("icn_mentionall.png", ax, ay, avaS, avaS, avaS/2, avaS/2, avaS/2, avaS/2, true) {
				circle(ax, ay, avaS, p.btnTonal)
				ico("icon-mention", ax+avaS/2, ay+avaS/2, 18, p.accent)
			}
			lbl := "Báo cho cả nhóm"
			str(ax+avaS+12, ry+rowH/2, pcFontBody, lbl, p.fg, 0)
			lw := width(lbl, pcFontBody, 0)
			str(ax+avaS+12+lw+4, ry+rowH/2, pcFontBody, "· @All", p.sub, 0)
		case mentionItemCmd:
			circle(ax, ay, avaS, p.btnTonal)
			ic := "Sticker_24_Line"
			if it.cmd == "@GIF" {
				ic = "Photo_24_Line"
			}
			ico(ic, ax+avaS/2, ay+avaS/2, 18, p.accent)
			tx := ax + avaS + 12
			str(tx, ry+rowH/2, pcFontBody, it.sub, p.fg, 0)
			str(tx+width(it.sub, pcFontBody, 0)+4, ry+rowH/2, pcFontBody, "· "+it.cmd, p.sub, 0)
		default:
			drawn := false
			if it.person.avatar != "" && photos != nil && photos.showOwner("m:"+it.person.id.String(), it.person.avatar, ax, ay, avaS) {
				drawn = true
			} else if it.person.slot >= 0 && it.person.slot < len(people) {
				user(it.person.slot, ax, ay, avaS)
				drawn = true
			}
			if !drawn {
				drawFallbackAvatar(it.person.id.String(), it.person.name, ax, ay, avaS)
			}
			circleStroke(ax, ay, avaS, p.borderAlpha.rgb, p.borderAlpha.a)
			tx := ax + avaS + 12
			maxW := popW - (tx - px) - 14
			if it.sub != "" {
				str(tx, ry+16, pcFontBody, trim(it.person.name, maxW, pcFontBody, 0), p.fg, 0)
				str(tx, ry+34, pcFontFootnote, trim(it.sub, maxW, pcFontFootnote, 0), p.sub, 0)
			} else {
				str(tx, ry+rowH/2, pcFontBody, trim(it.person.name, maxW, pcFontBody, 0), p.fg, 0)
			}
		}
	}
	clipPop()
	if len(mentionPop.items) > vis {
		drawScrollbar(px+popW-6, curY+2, availH-4, len(mentionPop.items)*rowH, availH, mentionPop.scroll*rowH)
	}
}

// ============================================================================
// Inline / .qrs-popover & Toolbar .qrcb-popover Quick Messages (P6B-04)
// ============================================================================

type quickMsgPopoverState struct {
	open         bool
	kind         string // "slash" (.qrs-popover) or "toolbar" (.qrcb-popover)
	anchor       shellRect
	bounds       shellRect
	query        string
	items        []quickMsgItem
	totalCount   int
	selected     int
	scroll       int
	hoverIdx     int
	hoverBtn     string // "", "close", "manage", "create"
	closeRect    shellRect
	manageRect   shellRect
	createRect   shellRect
	useCount     int
	tutDismissed bool
	syncLoading  bool
}

var quickPop = quickMsgPopoverState{hoverIdx: -1}

func openInlineQuickSlashPopover(query string) {
	if composerReadOnly() {
		return
	}
	snap, _, _ := currentQuickMsgSnapshot()
	matches := matchQuickMessages(snap.Items, query)
	closeInlineMentionPopover()
	closeComposerBarPopover()
	quickPop.open = true
	quickPop.kind = "slash"
	quickPop.query = strings.TrimPrefix(strings.TrimSpace(query), "/")
	quickPop.items = matches
	quickPop.totalCount = len(snap.Items)
	quickPop.selected = 0
	quickPop.scroll = 0
	quickPop.hoverIdx = -1
	quickPop.hoverBtn = ""
	if len(snap.Items) == 0 && online != nil && local == nil && !quickPop.syncLoading {
		triggerQuickMsgLazySync()
	}
}

func openInlineQuickToolbarPopover(anchor shellRect) {
	if composerReadOnly() {
		return
	}
	if quickPop.open && quickPop.kind == "toolbar" {
		closeQuickMsgPopovers()
		return
	}
	closeAllComposerPopovers()
	snap, _, _ := currentQuickMsgSnapshot()
	items := matchQuickMessages(snap.Items, "")
	quickPop.open = true
	quickPop.kind = "toolbar"
	quickPop.anchor = anchor
	quickPop.query = ""
	quickPop.items = items
	quickPop.totalCount = len(snap.Items)
	quickPop.selected = -1
	quickPop.scroll = 0
	quickPop.hoverIdx = -1
	quickPop.hoverBtn = ""
	if len(snap.Items) == 0 && online != nil && local == nil && !quickPop.syncLoading {
		triggerQuickMsgLazySync()
	}
}

func triggerQuickMsgLazySync() {
	if online == nil || online.c == nil || quickPop.syncLoading {
		return
	}
	quickPop.syncLoading = true
	c := online.c
	arch := online.archive
	baseCtx := online.ctx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	go func() {
		reqCtx, cancel := context.WithTimeout(baseCtx, 10*time.Second)
		_, _ = syncQuickMessages(reqCtx, c, arch, false)
		cancel()
		runOnSDLThread(func() {
			quickPop.syncLoading = false
			if quickPop.open {
				snap, _, _ := currentQuickMsgSnapshot()
				quickPop.items = matchQuickMessages(snap.Items, quickPop.query)
				quickPop.totalCount = len(snap.Items)
			}
		})
	}()
}

func closeQuickMsgPopovers() {
	quickPop.open = false
	quickPop.kind = ""
	quickPop.items = nil
	quickPop.hoverIdx = -1
	quickPop.hoverBtn = ""
	quickPop.bounds = shellRect{}
}

func commitQuickMsgItem(idx int) bool {
	if !quickPop.open || idx < 0 || idx >= len(quickPop.items) {
		return false
	}
	item := quickPop.items[idx]
	wasSlash := quickPop.kind == "slash"
	closeQuickMsgPopovers()
	focus = "draft"
	media, _ := quickMsgReplaceInEditor(currentDraft(), item)
	if media != nil {
		stageQuickMsgMediaInComposer(media)
	}
	if wasSlash {
		quickPop.useCount++
	}
	return true
}

func drawInlineQuickMsgPopover() {
	if !quickPop.open {
		quickPop.bounds = shellRect{}
		return
	}
	p := theme
	cl := chatLeft()
	r := split()
	const rowH = 74
	quickPop.closeRect = shellRect{}
	quickPop.manageRect = shellRect{}
	quickPop.createRect = shellRect{}

	if quickPop.kind == "slash" {
		// .qrs-popover: 40% width clamped to [368..528], 48px header/tutorial, 74px .qri rows.
		popW := max(368, min(528, (r-cl)*40/100))
		if popW > r-cl-20 {
			popW = max(260, r-cl-20)
		}
		const hdrH = 48
		visRows := min(4, max(1, len(quickPop.items)))
		popH := hdrH + visRows*rowH + 6
		px := cl + 10
		if px+popW > r-8 {
			px = max(cl+8, r-popW-8)
		}
		py := max(titleH+8, H-composerHeight()-popH-8)
		quickPop.bounds = shellRect{px, py, popW, popH}

		shadowBox(px, py, popW, popH, pcMenuR, shadowOverlay)
		box(px, py, popW, popH, pcMenuR, p.bg)
		strokeBoxAlpha(px, py, popW, popH, pcMenuR, p.borderAlpha.rgb, p.borderAlpha.a)

		// Header (48px)
		closeR := shellRect{px + popW - 32, py + 12, 24, 24}
		quickPop.closeRect = closeR
		if quickPop.hoverBtn == "close" {
			circle(closeR.X, closeR.Y, 24, p.hover)
		}
		ico("Close_24_Line", closeR.cx(), closeR.cy(), 16, p.sub)

		if quickPop.useCount < 5 && !quickPop.tutDismissed {
			circle(px+12, py+10, 28, p.accents.yellow.bg)
			ico("lightbulb", px+26, py+24, 16, p.fg)
			tutW := max(80, closeR.X-(px+48)-6)
			str(px+48, py+16, pcFontFootnote, trim("Bấm phím ↑ ↓ để chọn, Enter để chèn", tutW, pcFontFootnote, 0), p.fg, 0)
			str(px+48, py+32, pcFontFootnote, trim("vào khung soạn thảo, Esc để ẩn.", tutW, pcFontFootnote, 0), p.sub, 0)
		} else {
			str(px+12, py+hdrH/2, pcFontBody, "Tin nhắn nhanh", p.fg, 1)
		}
		fill(px, py+hdrH-1, popW, 1, p.border)

		bodyY := py + hdrH
		if len(quickPop.items) == 0 {
			center(px+popW/2, bodyY+rowH/2, pcFontSmall, trim("Không có tin nhắn nhanh phù hợp. Vui lòng thử từ khóa khác", popW-24, pcFontSmall, 0), p.sub, 0)
			return
		}
		drawQuickMsgRows(px, bodyY, popW, visRows*rowH, rowH)
		return
	}

	// Toolbar .qrcb-popover (QM_DASHBOARD, exact 378px width, "Tin nhắn nhanh (N)" + "Quản lý", 255px body).
	popW := min(378, max(280, r-cl-16))
	const hdrH = 44
	const bodyH = 255
	tipH := 0
	if len(quickPop.items) > 0 && len(quickPop.items) <= 3 {
		tipH = 34
	}
	popH := hdrH + bodyH + tipH
	px := max(cl+8, min(r-popW-8, quickPop.anchor.X))
	py := max(titleH+8, quickPop.anchor.Y-popH-4)
	quickPop.bounds = shellRect{px, py, popW, popH}

	shadowBox(px, py, popW, popH, pcMenuR, shadowOverlay)
	box(px, py, popW, popH, pcMenuR, p.bg)
	strokeBoxAlpha(px, py, popW, popH, pcMenuR, p.borderAlpha.rgb, p.borderAlpha.a)

	str(px+12, py+hdrH/2, pcFontBody, fmt.Sprintf("Tin nhắn nhanh (%d)", quickPop.totalCount), p.fg, 1)
	manageLabel := "Quản lý"
	mw := width(manageLabel, pcFontBody, 1) + 16
	mr := shellRect{px + popW - 8 - mw, py + (hdrH-28)/2, mw, 28}
	quickPop.manageRect = mr
	if quickPop.hoverBtn == "manage" {
		box(mr.X, mr.Y, mr.W, mr.H, 4, p.btnTonal)
	}
	center(mr.cx(), mr.cy(), pcFontBody, manageLabel, p.accent, 1)
	fill(px, py+hdrH-1, popW, 1, p.border)

	bodyY := py + hdrH
	if len(quickPop.items) == 0 {
		ico("Quick-msg", px+popW/2, bodyY+88, 36, p.sub)
		center(px+popW/2, bodyY+128, pcFontBody, "Chưa có tin nhắn nhanh", p.sub, 0)
		cr := shellRect{px + (popW-168)/2, bodyY + 150, 168, 32}
		quickPop.createRect = cr
		btnBg := p.btnTonal
		if quickPop.hoverBtn == "create" {
			btnBg = p.btnTonalHover
		}
		box(cr.X, cr.Y, cr.W, cr.H, 4, btnBg)
		center(cr.cx(), cr.cy(), pcFontBody, "Tạo tin nhắn nhanh", p.accent, 1)
		return
	}
	drawQuickMsgRows(px, bodyY, popW, bodyH, rowH)
	if tipH > 0 {
		ty := bodyY + bodyH
		fill(px, ty, popW, 1, p.lightLine)
		str(px+12, ty+tipH/2, pcFontFootnote, trim("Gợi ý: Nhập / vào ô chat để hiển thị danh sách tin nhắn nhanh.", popW-24, pcFontFootnote, 0), p.sub, 0)
	}
}

func drawQuickMsgRows(px, bodyY, popW, bodyH, rowH int) {
	p := theme
	vis := max(1, bodyH/rowH)
	maxScroll := max(0, len(quickPop.items)-vis)
	quickPop.scroll = max(0, min(maxScroll, quickPop.scroll))

	clipPush(px+1, bodyY, popW-2, bodyH)
	for i := quickPop.scroll; i < min(len(quickPop.items), quickPop.scroll+vis+1); i++ {
		it := quickPop.items[i]
		ry := bodyY + (i-quickPop.scroll)*rowH
		if ry >= bodyY+bodyH {
			break
		}
		if i == quickPop.selected || i == quickPop.hoverIdx {
			fill(px+1, ry, popW-2, rowH, p.hover)
		}
		// Right 50x50 thumbnail if attached media exists.
		rightReserve := 12
		if m := it.firstMedia(); m != nil {
			thumbX, thumbY := px+popW-12-50, ry+12
			if u := m.previewURL(); u != "" {
				if t := previewTexture(u); t != nil {
					drawRoundedTex(t, thumbX, thumbY, 50, 50, 4, 4, 4, 4, true)
				} else {
					box(thumbX, thumbY, 50, 50, 4, p.surfaceSubtle)
					ico("Photo_24_Line", thumbX+25, thumbY+25, 20, p.sub)
				}
			} else {
				box(thumbX, thumbY, 50, 50, 4, p.surfaceSubtle)
				ico("Photo_24_Line", thumbX+25, thumbY+25, 20, p.sub)
			}
			rightReserve = 74
		}
		textMax := max(40, popW-12-rightReserve)
		// /keyword chip (height 24px, r=4, p.surfaceSubtle)
		kw := "/" + it.Keyword
		kwW := min(textMax, width(kw, pcFontSmall, 1)+16)
		box(px+12, ry+12, kwW, 24, 4, p.surfaceSubtle)
		str(px+20, ry+24, pcFontSmall, trim(kw, kwW-16, pcFontSmall, 1), p.fg, 1)
		// 1-line body snippet
		snippet := excerpt(it.Text)
		if snippet == "" && it.hasMedia() {
			snippet = "[Hình ảnh]"
		}
		str(px+12, ry+52, pcFontSmall, trim(snippet, textMax, pcFontSmall, 0), p.sub, 0)
		if i+1 < len(quickPop.items) {
			fill(px+12, ry+rowH-1, popW-24, 1, p.lightLine)
		}
	}
	clipPop()
	if len(quickPop.items) > vis {
		drawScrollbar(px+popW-6, bodyY+2, bodyH-4, len(quickPop.items)*rowH, bodyH, quickPop.scroll*rowH)
	}
}

// ============================================================================
// Inline .chat-box-bar Popovers: Attach, Screenshot ▾, More (+ ? Help Tooltips)
// ============================================================================

var screenshotWithZalo = true

// Only choosing a mode in the main composer changes the account default.
// The two keyboard shortcuts and the sidebar each request a single capture.
func chooseScreenshotMode(withZalo bool) {
	if childChatContext == nil {
		screenshotWithZalo = withZalo
		settingsUI.prefs.ScreenshotWithoutZalo = !withZalo
		saveSettingsModalPrefs()
	}
	startCropWithMode(withZalo)
}

type composerBarPopItem struct {
	icon      string
	label     string
	checked   bool
	sepBefore bool
	danger    bool
	helpTip   string
	onClick   func()
}

type composerBarPopState struct {
	open         bool
	kind         string // "attach", "screenshot", "more"
	anchor       shellRect
	bounds       shellRect
	items        []composerBarPopItem
	hoverIdx     int
	hoverHelpIdx int
	rowRects     []shellRect
	helpRects    []shellRect
}

var composerBarPop = composerBarPopState{hoverIdx: -1, hoverHelpIdx: -1}

func closeComposerBarPopover() {
	composerBarPop.open = false
	composerBarPop.kind = ""
	composerBarPop.items = nil
	composerBarPop.hoverIdx = -1
	composerBarPop.hoverHelpIdx = -1
	composerBarPop.bounds = shellRect{}
	composerBarPop.rowRects = nil
	composerBarPop.helpRects = nil
}

func openComposerAttachPopover(anchor shellRect) {
	if composerReadOnly() {
		return
	}
	if composerBarPop.open && composerBarPop.kind == "attach" {
		closeComposerBarPopover()
		return
	}
	closeAllComposerPopovers()
	items := []composerBarPopItem{
		{
			icon:  "File_24_Line",
			label: "Chọn File",
			onClick: func() {
				closeComposerBarPopover()
				if local != nil {
					selectAttachments(false)
				} else {
					selectAttachments(false)
				}
			},
		},
		{
			icon:  "Folder_24_Line",
			label: "Chọn Thư mục",
			onClick: func() {
				closeComposerBarPopover()
				selectFolderAttachments()
			},
		},
		{
			icon:  "Catalog_24_Line",
			label: "Chọn Sản phẩm",
			onClick: func() {
				closeComposerBarPopover()
				openComposerCatalogPicker()
			},
		},
	}
	composerBarPop = composerBarPopState{
		open:         true,
		kind:         "attach",
		anchor:       anchor,
		items:        items,
		hoverIdx:     -1,
		hoverHelpIdx: -1,
	}
}

func openScreenshotModePopover(anchor shellRect) {
	if composerBarPop.open && composerBarPop.kind == "screenshot" {
		closeComposerBarPopover()
		return
	}
	closeAllComposerPopovers()
	items := []composerBarPopItem{
		{
			icon:    "ScreenshotZ_28_Line",
			label:   "Chụp kèm với cửa sổ Zalo (" + activeScreenshotHotkeyLabel(true) + ")",
			checked: screenshotWithZalo,
			onClick: func() {
				closeComposerBarPopover()
				chooseScreenshotMode(true)
			},
		},
		{
			icon:    "Screenshot_28_Line",
			label:   "Chụp KHÔNG kèm cửa sổ Zalo (" + activeScreenshotHotkeyLabel(false) + ")",
			checked: !screenshotWithZalo,
			onClick: func() {
				closeComposerBarPopover()
				chooseScreenshotMode(false)
			},
		},
	}
	composerBarPop = composerBarPopState{
		open:         true,
		kind:         "screenshot",
		anchor:       anchor,
		items:        items,
		hoverIdx:     -1,
		hoverHelpIdx: -1,
	}
}

func toggleComposerUrgency(target model.Urgency) {
	e := currentDraft()
	if !e.standalone {
		preserveActiveDraftOnce = false
	}
	e.undo = pushEdit(e.undo, e.editState)
	e.redo = nil
	if e.urgency == target {
		e.urgency = model.UrgencyNormal
	} else {
		e.urgency = target
	}
	focus = "draft"
}

func openComposerMorePopover(slot int, anchor shellRect) {
	if composerReadOnly() || groups == nil || slot < 0 || slot >= len(groups.rows) {
		return
	}
	if composerBarPop.open && composerBarPop.kind == "more" {
		closeComposerBarPopover()
		return
	}
	closeAllComposerPopovers()
	row := groups.rows[slot]
	isGroup := !row.Direct
	isOA := isThreadOARow(row)
	isCloud := isCloudThreadSlot(slot) || isCloudThread(row.ID)
	e := currentDraft()
	items := make([]composerBarPopItem, 0, 8)

	if isGroup {
		items = append(items, composerBarPopItem{
			icon:  "Poll_24_Line",
			label: "Tạo bình chọn",
			onClick: func() {
				closeComposerBarPopover()
				startCreatePollFrom(slot, pollSourceChatBar)
			},
		})
	}
	if !isOA {
		items = append(items, composerBarPopItem{
			icon:  "Reminder_24_Line",
			label: "Tạo nhắc hẹn",
			onClick: func() {
				closeComposerBarPopover()
				if local != nil {
					boardHomeTab(slot, boardTabReminders)
					return
				}
				editBoardTopic(slot, boardTopic{
					Kind:  topicKindReminder,
					Start: reminderQuickTime("in30Minutes", time.Now(), time.Local).UnixMilli(),
				}, nil)
			},
		})
	}
	if isGroup {
		items = append(items, composerBarPopItem{
			icon:  "TextDoc_24_Line",
			label: "Tạo ghi chú",
			onClick: func() {
				closeComposerBarPopover()
				if local != nil {
					boardHomeTab(slot, boardTabNotes)
					return
				}
				editBoardTopic(slot, boardTopic{Kind: topicKindNote, Start: -1}, nil)
			},
		})
	}
	if !isOA && !isCloud {
		items = append(items, composerBarPopItem{
			icon:  "AddTodo_24_Line",
			label: "Giao việc",
			onClick: func() {
				closeComposerBarPopover()
				openTodoEditorForThread(slot, inbox.Message{})
			},
		})
	}
	items = append(items, composerBarPopItem{
		icon:  "FileEdit_24_Line",
		label: "Tạo tệp văn bản",
		onClick: func() {
			closeComposerBarPopover()
			openComposerTextFileModal(slot)
		},
	})
	if !isOA && !isCloud {
		items = append(items,
			composerBarPopItem{
				icon:      "Important_24_Line",
				label:     "Đánh dấu tin quan trọng",
				sepBefore: true,
				checked:   e.urgency == model.UrgencyImportant,
				helpTip:   "Tin nhắn được đánh dấu quan trọng",
				onClick: func() {
					closeComposerBarPopover()
					toggleComposerUrgency(model.UrgencyImportant)
				},
			},
			composerBarPopItem{
				icon:    "Alert_24_Line",
				label:   "Đánh dấu tin khẩn cấp",
				checked: e.urgency == model.UrgencyUrgent,
				helpTip: "Người nhận được thông báo 5 lần trong 10 phút",
				onClick: func() {
					closeComposerBarPopover()
					toggleComposerUrgency(model.UrgencyUrgent)
				},
			},
		)
	}
	composerBarPop = composerBarPopState{
		open:         true,
		kind:         "more",
		anchor:       anchor,
		items:        items,
		hoverIdx:     -1,
		hoverHelpIdx: -1,
	}
}

// composeMore is retired from 15-item blocking sheet into inline More_24_Line popover (P6B-01).
func composeMore(i int) {
	cl := chatLeft()
	r := split()
	barY := H - composerHeight()
	anchor := shellRect{cl + 376, barY + 4, 32, 32}
	for _, btn := range composerToolbarButtons(cl, barY, r) {
		if btn.id == "more" {
			anchor = btn.rect
			break
		}
	}
	openComposerMorePopover(i, anchor)
}

func drawComposerBarPopover() {
	if !composerBarPop.open || len(composerBarPop.items) == 0 {
		composerBarPop.bounds = shellRect{}
		return
	}
	p := theme
	const rowH = 38
	const sepH = 9
	maxLabelW := 140
	hasHelp := false
	hasCheck := false
	for _, it := range composerBarPop.items {
		w := width(it.label, pcFontBody, 0)
		if w > maxLabelW {
			maxLabelW = w
		}
		if it.helpTip != "" {
			hasHelp = true
		}
		if it.checked {
			hasCheck = true
		}
	}
	extraRight := 20
	if hasHelp || hasCheck {
		extraRight = 46
	}
	popW := max(210, min(312, 46+maxLabelW+extraRight))
	popH := 12
	for _, it := range composerBarPop.items {
		if it.sepBefore {
			popH += sepH
		}
		popH += rowH
	}
	px := max(chatLeft()+8, min(split()-popW-8, composerBarPop.anchor.X))
	py := max(titleH+8, composerBarPop.anchor.Y-popH-4)
	composerBarPop.bounds = shellRect{px, py, popW, popH}
	composerBarPop.rowRects = make([]shellRect, len(composerBarPop.items))
	composerBarPop.helpRects = make([]shellRect, len(composerBarPop.items))

	shadowBox(px, py, popW, popH, pcMenuR, shadowOverlay)
	box(px, py, popW, popH, pcMenuR, p.bg)
	strokeBoxAlpha(px, py, popW, popH, pcMenuR, p.borderAlpha.rgb, p.borderAlpha.a)

	yy := py + 6
	for i, it := range composerBarPop.items {
		if it.sepBefore {
			fill(px+12, yy+sepH/2, popW-24, 1, p.lightLine)
			yy += sepH
		}
		rrItem := shellRect{px + 6, yy, popW - 12, rowH}
		composerBarPop.rowRects[i] = rrItem
		if composerBarPop.hoverIdx == i {
			box(rrItem.X, rrItem.Y, rrItem.W, rrItem.H, 4, p.hover)
		}
		iconCol := p.iconPrimary
		textCol := p.fg
		if it.icon == "Important_24_Line" || it.icon == "Alert_24_Line" {
			iconCol = p.err
		}
		if it.checked {
			textCol = p.accent
		}
		ico(it.icon, rrItem.X+18, rrItem.cy(), 20, iconCol)
		textMax := rrItem.W - 44
		if it.helpTip != "" || it.checked {
			textMax -= 28
		}
		str(rrItem.X+38, rrItem.cy(), pcFontBody, trim(it.label, max(40, textMax), pcFontBody, 0), textCol, 0)
		if it.helpTip != "" {
			hr := shellRect{rrItem.right() - 24, rrItem.cy() - 10, 20, 20}
			composerBarPop.helpRects[i] = hr
			hCol := p.label
			if composerBarPop.hoverHelpIdx == i {
				hCol = p.accent
			}
			ico("icon-outline-ask", hr.cx(), hr.cy(), 16, hCol)
			if it.checked {
				ico("Check_24_Line", hr.X-14, rrItem.cy(), 16, p.accent)
			}
		} else if it.checked {
			ico("Check_24_Line", rrItem.right()-16, rrItem.cy(), 16, p.accent)
		}
		yy += rowH
	}
}

// ============================================================================
// Unified Inline Composer Popover Lifecycle (Sync, Draw, Click, Hover, Key, Wheel)
// ============================================================================

func anyComposerInlinePopoverOpen() bool {
	return mentionPop.open || quickPop.open || composerBarPop.open || quickEmojiPop.open || rtfBar.subPop != ""
}

func closeAllComposerPopovers() {
	closeInlineMentionPopover()
	closeQuickMsgPopovers()
	closeComposerBarPopover()
	closeQuickEmojiSettingPopover()
	rtfBar.subPop = ""
}

func syncComposerInlinePopovers() {
	if focus != "draft" || composerReadOnly() || groups == nil || selected < 0 || selected >= len(groups.rows) {
		closeInlineMentionPopover()
		if quickPop.kind == "slash" {
			closeQuickMsgPopovers()
		}
		return
	}
	e := currentDraft()
	if len(e.cuts) == 0 {
		e.index()
	}
	cancelImplicitMention()
	row := groups.rows[selected]
	eligible := e.head == e.anchor && !e.composing() && !isThreadOARow(row) && !isCloudThreadSlot(selected) && !isCloudThread(row.ID)
	// A literal @ is independent of the automatic-name preference.
	if eligible {
		if start, q, ok := e.findMentionTokenAt(e.head); ok && (!row.Direct || start == 0 && len(e.mentions) == 0) {
			if quickPop.kind == "slash" {
				closeQuickMsgPopovers()
			}
			showMentionMatches(selected, start, e.head, q, false)
			return
		}
	}
	if mentionPop.open {
		closeInlineMentionPopover()
	}
	if eligible && !row.Direct && settingsUI.prefs.MentionSuggest {
		scheduleImplicitMention(e, row.ID)
	}

	// 2. Check live `/` quick-message autocomplete trigger via account_tools.go helper.
	cursorByte := e.cuts[min(max(0, e.head), e.end())]
	if trig, ok := shouldTriggerQuickMsgSlash(e.text, cursorByte); ok {
		openInlineQuickSlashPopover(trig.Query)
		return
	}
	if quickPop.kind == "slash" {
		closeQuickMsgPopovers()
	}
}

func pollComposerPopovers() bool {
	changed := pollMentionRosterFetch()
	return pollImplicitMention(time.Now()) || changed
}

func drawComposerInlinePopovers() {
	drawRTFSubPopover()
	drawComposerBarPopover()
	drawInlineQuickMsgPopover()
	drawInlineMentionPopover()
	drawQuickEmojiSettingPopover()
}

func composerInlinePopoverClick(x, y int) bool {
	if quickEmojiPop.open {
		return quickEmojiSettingClick(x, y)
	}
	if rtfBar.subPop != "" {
		if !rtfBar.subBounds.contains(x, y) {
			rtfBar.subPop = ""
			return false // allow outside click to pass through cleanly
		}
		for _, h := range rtfBar.subHits {
			if h.rect.contains(x, y) {
				if h.onClick != nil {
					h.onClick()
				}
				return true
			}
		}
		return true
	}
	if composerBarPop.open {
		if !composerBarPop.bounds.contains(x, y) {
			closeComposerBarPopover()
			return false // pass through outside click to target
		}
		for i, rrItem := range composerBarPop.rowRects {
			if rrItem.contains(x, y) && i < len(composerBarPop.items) {
				if composerBarPop.items[i].onClick != nil {
					composerBarPop.items[i].onClick()
				}
				return true
			}
		}
		return true
	}
	if mentionPop.open {
		if !mentionPop.bounds.contains(x, y) {
			closeInlineMentionPopover()
			return false
		}
		if idx := mentionHitAt(x, y); idx >= 0 {
			commitMentionPopoverItem(idx)
		}
		return true
	}
	if quickPop.open {
		if !quickPop.bounds.contains(x, y) {
			if quickPop.kind == "slash" {
				suppressQuickMsgSlashFor(currentDraft().text)
			}
			closeQuickMsgPopovers()
			return false
		}
		if quickPop.closeRect.contains(x, y) {
			if quickPop.kind == "slash" {
				quickPop.tutDismissed = true
				suppressQuickMsgSlashFor(currentDraft().text)
			}
			closeQuickMsgPopovers()
			return true
		}
		if quickPop.manageRect.contains(x, y) || quickPop.createRect.contains(x, y) {
			closeQuickMsgPopovers()
			openQuickMsgManagerModal()
			return true
		}
		hdrH := 44
		if quickPop.kind == "slash" {
			hdrH = 48
		}
		bodyY := quickPop.bounds.Y + hdrH
		if y >= bodyY {
			idx := quickPop.scroll + (y-bodyY)/74
			if idx >= 0 && idx < len(quickPop.items) {
				commitQuickMsgItem(idx)
			}
		}
		return true
	}
	return false
}

func composerInlinePopoverHover(x, y int) (changed bool, tipKey, tipText string, tipRect shellRect) {
	if quickEmojiPop.open {
		return quickEmojiSettingHover(x, y), "", "", shellRect{}
	}
	if rtfBar.subPop != "" {
		next := ""
		for _, h := range rtfBar.subHits {
			if h.rect.contains(x, y) {
				next = h.key
				break
			}
		}
		if next != rtfBar.subHoverKey {
			rtfBar.subHoverKey = next
			return true, "", "", shellRect{}
		}
		return false, "", "", shellRect{}
	}
	if composerBarPop.open {
		nextIdx := -1
		nextHelp := -1
		for i, rrItem := range composerBarPop.rowRects {
			if rrItem.contains(x, y) {
				nextIdx = i
				if i < len(composerBarPop.helpRects) && composerBarPop.helpRects[i].contains(x, y) {
					nextHelp = i
					tipKey = fmt.Sprintf("more:help:%d", i)
					tipText = composerBarPop.items[i].helpTip
					tipRect = composerBarPop.helpRects[i]
				}
				break
			}
		}
		if nextIdx != composerBarPop.hoverIdx || nextHelp != composerBarPop.hoverHelpIdx {
			composerBarPop.hoverIdx = nextIdx
			composerBarPop.hoverHelpIdx = nextHelp
			return true, tipKey, tipText, tipRect
		}
		return false, tipKey, tipText, tipRect
	}
	if mentionPop.open {
		next := mentionHitAt(x, y)
		if next != mentionPop.hoverIdx {
			mentionPop.hoverIdx = next
			if next >= 0 {
				mentionPop.selected = next
			}
			return true, "", "", shellRect{}
		}
		return false, "", "", shellRect{}
	}
	if quickPop.open {
		nextIdx := -1
		nextBtn := ""
		if quickPop.closeRect.contains(x, y) {
			nextBtn = "close"
		} else if quickPop.manageRect.contains(x, y) {
			nextBtn = "manage"
		} else if quickPop.createRect.contains(x, y) {
			nextBtn = "create"
		} else if quickPop.bounds.contains(x, y) {
			hdrH := 44
			if quickPop.kind == "slash" {
				hdrH = 48
			}
			bodyY := quickPop.bounds.Y + hdrH
			if y >= bodyY {
				idx := quickPop.scroll + (y-bodyY)/74
				if idx >= 0 && idx < len(quickPop.items) {
					nextIdx = idx
				}
			}
		}
		if nextIdx != quickPop.hoverIdx || nextBtn != quickPop.hoverBtn {
			quickPop.hoverIdx = nextIdx
			quickPop.hoverBtn = nextBtn
			return true, "", "", shellRect{}
		}
		return false, "", "", shellRect{}
	}
	return false, "", "", shellRect{}
}

func composerInlinePopoverWheel(x, y, dy int) bool {
	if quickEmojiPop.open {
		return true
	}
	if mentionPop.open && mentionPop.bounds.contains(x, y) {
		mentionPop.scroll = max(0, min(len(mentionPop.items)-mentionVisibleRows(), mentionPop.scroll-dy))
		return true
	}
	if quickPop.open && quickPop.bounds.contains(x, y) {
		quickPop.scroll = max(0, quickPop.scroll-dy)
		return true
	}
	return false
}

func composerInlinePopoverKey(code int, ctrl, shift bool) bool {
	if quickEmojiPop.open {
		if code == 27 {
			closeQuickEmojiSettingPopover()
		}
		return true
	}
	if rtfBar.subPop != "" && code == 27 {
		rtfBar.subPop = ""
		return true
	}
	if composerBarPop.open {
		switch code {
		case 27:
			closeComposerBarPopover()
			return true
		case keyUpArrow:
			if len(composerBarPop.items) > 0 {
				if composerBarPop.hoverIdx <= 0 {
					composerBarPop.hoverIdx = len(composerBarPop.items) - 1
				} else {
					composerBarPop.hoverIdx--
				}
			}
			return true
		case keyDownArrow:
			if len(composerBarPop.items) > 0 {
				composerBarPop.hoverIdx = (composerBarPop.hoverIdx + 1) % len(composerBarPop.items)
			}
			return true
		case 13:
			if composerBarPop.hoverIdx >= 0 && composerBarPop.hoverIdx < len(composerBarPop.items) {
				if fn := composerBarPop.items[composerBarPop.hoverIdx].onClick; fn != nil {
					fn()
				}
				return true
			}
		}
		return false
	}
	if mentionPop.open && !ctrl {
		if code == 13 && shift {
			closeInlineMentionPopover()
			return false
		}
		switch code {
		case 27:
			closeInlineMentionPopover()
			return true
		case keyUpArrow:
			stepMentionSelection(-1)
			return true
		case keyDownArrow:
			stepMentionSelection(1)
			return true
		case 9, 13:
			if len(mentionPop.items) > 0 {
				return commitMentionPopoverItem(mentionPop.selected)
			}
		}
	}
	if quickPop.open && quickPop.kind == "slash" && !ctrl {
		switch code {
		case 27:
			suppressQuickMsgSlashFor(currentDraft().text)
			closeQuickMsgPopovers()
			return true
		case keyUpArrow:
			if len(quickPop.items) > 0 {
				quickPop.selected = (quickPop.selected - 1 + len(quickPop.items)) % len(quickPop.items)
				if quickPop.selected < quickPop.scroll {
					quickPop.scroll = quickPop.selected
				}
			}
			return true
		case keyDownArrow:
			if len(quickPop.items) > 0 {
				quickPop.selected = (quickPop.selected + 1) % len(quickPop.items)
				if quickPop.selected >= quickPop.scroll+4 {
					quickPop.scroll = quickPop.selected - 3
				}
			}
			return true
		case 13:
			if len(quickPop.items) > 0 && quickPop.selected >= 0 && quickPop.selected < len(quickPop.items) {
				return commitQuickMsgItem(quickPop.selected)
			}
		}
	}
	if quickPop.open && quickPop.kind == "toolbar" && code == 27 {
		closeQuickMsgPopovers()
		return true
	}
	return false
}
