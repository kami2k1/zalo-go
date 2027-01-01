package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"math"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// Zalo PC photo album layout constants bound directly to style_gen.go
// (extracted from compact-app-pc.pretty.js modules GNa3 and VQf9).
const (
	albumMaxWidth           = pcAlbumMaxW
	albumMinContainerWidth  = pcAlbumMinW
	albumMinTileWidth       = pcAlbumMinItemW
	albumVideoMinTileWidth  = pcAlbumMinVideoW
	albumMinRowHeight       = pcAlbumMinH
	albumTargetRowHeight    = pcAlbumTargetH
	albumMaxRowHeightThresh = pcAlbumMaxRowThresh
	albumFallbackRowHeight  = pcAlbumMaxRowClamp
	albumMaxMergedRowItems  = pcAlbumMaxMerged
	albumLowerRatio         = 0.32
	albumLowerCropRatio     = 0.36
	albumUpperRatio         = 4.0
	albumUpperCropRatio     = 2.75
	albumDynamicLimit       = pcAlbumDynLimit
	albumSquareTileSize     = pcAlbumSqTile
	albumSquareMaxCols      = 9999 // upstream VQf9.square_layout_max_col
	albumSpacing            = pcAlbumGap
	albumMaxVisibleTiles    = 9999 // upstream GzlV renders all tiles with zero 12-tile cap
)

// Upstream Zalo PC V2 dynamic media card bounds (Photo / Video / GIF).
const (
	mediaMinWidth  = 160
	mediaMaxWidth  = 798
	mediaMinHeight = 110
	mediaMaxHeight = 368
)

const (
	multilineCollapseLines = 12
	multilineCollapseRunes = 650
	multilineExpandedCap   = 80
	rawFallbackInlineMax   = 140
	rawFallbackSheetMax    = 2048
)

// cardPalette holds exact Zalo PC light/dark tokens derived from style_gen.go
// and compact-app-pc.*.css CSS custom properties.
type cardPalette struct {
	surface         uint32
	surfaceSubtle   uint32
	surfaceDisabled uint32
	divider         uint32
	fg              uint32
	sub             uint32
	soft            uint32
	accent          uint32
	mention         uint32
	mentionPillBg   uint32
	pollBarFill     uint32
	pollBarTrack    uint32
	pollCheck       uint32
	voiceWaveActive uint32
	voiceWaveIdle   uint32
	voiceBtnBg      uint32
	contactUserBg   uint32
	contactUserTone uint32
	contactOABg     uint32
	sysPillBg       uint32
	errRed          uint32
	okGreen         uint32
	undoText        uint32
	hdBadgeBg       uint32
	hdBadgeFg       uint32
	mapBg           uint32
	mapRoad         uint32
	mapWater        uint32
}

func cardColors() cardPalette {
	p := theme
	return cardPalette{
		surface:         p.bg,
		surfaceSubtle:   p.subtle,
		surfaceDisabled: p.bgDisabled,
		divider:         p.line,
		fg:              p.fg,
		sub:             p.sub,
		soft:            p.soft,
		accent:          p.accent,
		mention:         p.mentionFG,
		mentionPillBg:   p.btnTonal,
		pollBarFill:     p.accents.blue.borderSubtle,
		pollBarTrack:    p.subtle,
		pollCheck:       p.accents.blue.bg,
		voiceWaveActive: p.inputFocusBorder,
		voiceWaveIdle:   shade(0xb6c6dc, 0x455365),
		voiceBtnBg:      p.btnPrimary,
		contactUserBg:   shade(0x0e68dd, 0x094490),
		contactUserTone: shade(0x1778f2, 0x1051a8),
		contactOABg:     shade(0x0b5ed7, 0x083e8c),
		sysPillBg:       p.sysPillBg,
		errRed:          p.err,
		okGreen:         p.success,
		undoText:        p.fgDisabled,
		hdBadgeBg:       shade(0xffffff, 0x282d33),
		hdBadgeFg:       p.fg,
		mapBg:           shade(0xe8eff5, 0x1f2833),
		mapRoad:         shade(0xffffff, 0x2f3b4a),
		mapWater:        shade(0xbcd9f5, 0x1a385c),
	}
}

func cardBubbleBg(own bool) uint32 {
	if own {
		return theme.sent
	}
	return theme.received
}

// cardState represents the explicit visual/network lifecycle of a message card.
type cardState uint8

const (
	cardStateReady cardState = iota
	cardStateLoading
	cardStateError
	cardStateExpired
	cardStateRecalled
)

// albumTile stores the exact computed geometry and payload of one photo/video
// tile inside a Zalo PC multi-photo album (F-036).
type albumTile struct {
	x, y, w, h         int
	radius             int
	rTL, rTR, rBR, rBL int
	contain            bool
	index              int
	msg                inbox.Message
	card               inbox.Card
	preview            *tex
	moreCount          int
	recalled           bool
	failed             bool
	loading            bool
	isVideo            bool
	isHD               bool
}

// cardSubHit records an interactive sub-region painted inside a message card
// or text bubble during the current frame.
type cardSubHit struct {
	x, y, w, h int
	msg        inbox.Message
	parentMsg  inbox.Message
	action     string
	index      int
	data       string
	album      []inbox.Message
}

var (
	cardHits      []cardSubHit
	cardHitsFrame int
)

func resetCardHits() {
	cardHits = cardHits[:0]
	cardHitsFrame = frame
}

func recordCardHit(h cardSubHit) {
	if cardHitsFrame != frame {
		cardHits = cardHits[:0]
		cardHitsFrame = frame
	}
	if h.w <= 0 || h.h <= 0 {
		return
	}
	if len(cardHits) < 512 {
		cardHits = append(cardHits, h)
	}
}

func cardHitAt(x, y int) (cardSubHit, bool) {
	if cardHitsFrame != frame {
		return cardSubHit{}, false
	}
	for i := len(cardHits) - 1; i >= 0; i-- {
		h := cardHits[i]
		if x >= h.x && x < h.x+h.w && y >= h.y && y < h.y+h.h {
			return h, true
		}
	}
	return cardSubHit{}, false
}

// Per-message ephemeral UI states (bounded maps, SDL main-thread owned).
type fileTransferStatus uint8

const (
	fileTransferIdle fileTransferStatus = iota
	fileTransferDownloading
	fileTransferDone
	fileTransferError
	fileTransferCancelled
)

type fileTransferState struct {
	status     fileTransferStatus
	progress   int // 0..100
	downloaded int64
	total      int64
	localPath  string
	errMsg     string
	cancel     context.CancelFunc
}

type voiceCardPlayback struct {
	msgID    string
	playing  bool
	progress float64 // 0..1
	started  time.Time
}

var (
	expandedTextMessages = map[string]bool{}
	expandedVTTMessages  = map[string]bool{}
	pausedGIFMessages    = map[string]bool{}
	fileCardMu           sync.Mutex
	fileCardTransfers    = map[string]*fileTransferState{}
	reminderResponses    = map[string]string{} // "accept" | "decline"
	voicePlayback        voiceCardPlayback
)

func messageStateKey(m inbox.Message) string {
	if m.ID != "" {
		return m.ID
	}
	if m.ClientID != "" {
		return "cli:" + m.ClientID
	}
	if m.At > 0 {
		return "at:" + strconv.FormatInt(m.At, 10)
	}
	return ""
}

func isTextExpanded(mid string) bool {
	return mid != "" && expandedTextMessages[mid]
}

func toggleTextExpanded(mid string) bool {
	if mid == "" {
		return false
	}
	if len(expandedTextMessages) >= 512 {
		clear(expandedTextMessages)
	}
	next := !expandedTextMessages[mid]
	if next {
		expandedTextMessages[mid] = true
	} else {
		delete(expandedTextMessages, mid)
	}
	return next
}

func isVTTExpanded(mid string) bool {
	return mid != "" && expandedVTTMessages[mid]
}

func toggleVTTExpanded(mid string) bool {
	if mid == "" {
		return false
	}
	if len(expandedVTTMessages) >= 256 {
		clear(expandedVTTMessages)
	}
	next := !expandedVTTMessages[mid]
	if next {
		expandedVTTMessages[mid] = true
	} else {
		delete(expandedVTTMessages, mid)
	}
	return next
}

func isGIFPaused(mid string) bool {
	return mid != "" && pausedGIFMessages[mid]
}

func toggleGIFPause(mid string) bool {
	if mid == "" {
		return false
	}
	if len(pausedGIFMessages) >= 256 {
		clear(pausedGIFMessages)
	}
	next := !pausedGIFMessages[mid]
	if next {
		pausedGIFMessages[mid] = true
	} else {
		delete(pausedGIFMessages, mid)
	}
	return next
}

func getFileTransfer(mid string) *fileTransferState {
	if mid == "" {
		return nil
	}
	fileCardMu.Lock()
	st := fileCardTransfers[mid]
	if st == nil {
		fileCardMu.Unlock()
		return nil
	}
	cp := *st
	fileCardMu.Unlock()
	return &cp
}

func setFileTransfer(mid string, st *fileTransferState) {
	if mid == "" {
		return
	}
	fileCardMu.Lock()
	defer fileCardMu.Unlock()
	if len(fileCardTransfers) >= 256 {
		clear(fileCardTransfers)
	}
	if st == nil {
		delete(fileCardTransfers, mid)
		return
	}
	cp := *st
	fileCardTransfers[mid] = &cp
}

func clearFileTransfers() {
	fileCardMu.Lock()
	clear(fileCardTransfers)
	fileCardMu.Unlock()
}

// templateRow holds a parsed key-value or summary section for OA/Zinstant cards (F-054).
type templateRow struct {
	label, value string
}

// cardView is shared by measurement, painting and clicks. It never creates an
// action from a preview label; every action uses the preserved typed payload.
type cardView struct {
	card                               inbox.Card
	msg                                inbox.Message
	title, subtitle, icon, cta, action string
	badge                              string
	state                              cardState
	own                                bool
	frameless                          bool
	centered                           bool
	noStamp                            bool
	outsideStamp                       bool
	recalled                           bool
	expired                            bool
	w, h                               int
	preview                            *tex
	stickerSrc                         rect
	stickerAnim                        bool
	gifPaused                          bool
	gifURL                             string
	mediaW, mediaH                     int
	filePreviewH                       int
	captionLines                       []string
	captionHasTime                     bool
	albumTiles                         []albumTile
	albumMsgs                          []inbox.Message
	albumTotal                         int
	waveform                           []int
	templateRows                       []templateRow
	templateUnsupported                bool
	isGroupInvite                      bool
	maxWidth                           int
	richData                           any
}

// textLineRun is a styled span inside a wrapped text line (F-033 / F-034).
type textLineRun struct {
	text          string
	style         charStyle
	mention       bool
	mentionUID    model.ID
	linkURL       string
	linkTruncated bool
	width         int
	startByte     int
	endByte       int
}

type textRenderedLine struct {
	prefix string // bullet "• " or ordered "1. "
	indent int
	runs   []textLineRun
	width  int
	height int
}

// textView renders F-033 multiline text (with expand/collapse, inline URLs,
// emoji-only large glyphs, drag text selection) and F-034 formatted rich text
// (styles, colors, lists, urgency) + clickable mention pills.
type textView struct {
	msg        inbox.Message
	fullText   string
	urgency    model.Urgency
	lines      []textRenderedLine
	totalLines int
	expandable bool
	expanded   bool
	emojiOnly  bool
	frameless  bool
	w, h       int
}

func textCardPresentation(m inbox.Message, x inbox.Extra, maxWidth int) *textView {
	if m.Recalled || m.Expired || m.Expire(time.Now().UnixMilli()) {
		return nil
	}
	if maxWidth < 80 {
		maxWidth = 80
	}
	innerW := max(60, maxWidth-24)
	raw := strings.ReplaceAll(m.Text, "\r\n", "\n")
	tv := &textView{
		msg:     m,
		urgency: x.Urgency,
	}
	keyID := messageStateKey(m)
	tv.expanded = isTextExpanded(keyID)

	// Detect 1..3 emoji-only messages (Zalo PC frameless large-emoji presentation).
	if len(x.Styles) == 0 && len(x.Mentions) == 0 && x.Urgency == 0 && isSmallEmojiOnlyText(raw) {
		trimmed := displayText(strings.TrimSpace(raw))
		ew := safeTextWidth(trimmed, 34, 0)
		tv.emojiOnly = true
		tv.frameless = true
		tv.fullText = trimmed
		tv.totalLines = 1
		tv.lines = []textRenderedLine{{
			runs:   []textLineRun{{text: trimmed, width: ew, startByte: 0, endByte: len(trimmed)}},
			width:  ew,
			height: 40,
		}}
		tv.w = min(maxWidth, max(44, ew+8))
		tv.h = 44
		return tv
	}

	totalU16 := units(raw)
	styles := make([]charStyle, totalU16)
	for _, s := range x.Styles {
		cs, ok := parseStyle(s.Style)
		if !ok || s.Len <= 0 {
			continue
		}
		for j := max(0, s.Start); j < min(totalU16, s.Start+s.Len); j++ {
			styles[j].merge(cs)
		}
	}
	mentions := make([]model.ID, totalU16)
	mentionOn := make([]bool, totalU16)
	for _, mn := range x.Mentions {
		if mn.Length <= 0 {
			continue
		}
		for j := max(0, mn.Offset); j < min(totalU16, mn.Offset+mn.Length); j++ {
			mentionOn[j] = true
			mentions[j] = mn.UID
		}
	}

	paragraphs := strings.Split(raw, "\n")
	allLines := make([]textRenderedLine, 0, len(paragraphs))
	var fullBuf strings.Builder
	uPos := 0
	orderedNum := 0
	for pIdx, para := range paragraphs {
		if pIdx > 0 {
			uPos++ // '\n' is 1 UTF-16 code unit
			fullBuf.WriteByte('\n')
		}
		paraLen := units(para)
		var listKind byte
		var indentPx int
		if uPos < len(styles) && paraLen > 0 {
			listKind = styles[uPos].list
			if styles[uPos].indent > 0 {
				indentPx = min(48, int(styles[uPos].indent))
			}
		}
		prefix := ""
		switch listKind {
		case 1:
			prefix = "• "
			orderedNum = 0
		case 2:
			orderedNum++
			prefix = strconv.Itoa(orderedNum) + ". "
		default:
			orderedNum = 0
		}
		prefixW := 0
		if prefix != "" {
			prefixW = safeTextWidth(prefix, 15, 0)
		}
		availW := max(48, innerW-indentPx-prefixW)

		if para == "" {
			allLines = append(allLines, textRenderedLine{prefix: prefix, indent: indentPx, width: prefixW, height: 22})
			continue
		}
		wrapped := wrapStyledParagraph(para, uPos, styles, mentionOn, mentions, availW)
		for lIdx, lineRuns := range wrapped {
			if lIdx > 0 && fullBuf.Len() > 0 && !strings.HasSuffix(fullBuf.String(), " ") && !strings.HasSuffix(fullBuf.String(), "\n") {
				// Preserve word separation across soft wraps when trailing space was elided.
				if len(lineRuns) > 0 && !strings.HasPrefix(lineRuns[0].text, " ") {
					fullBuf.WriteByte(' ')
				}
			}
			for rIdx := range lineRuns {
				startB := fullBuf.Len()
				fullBuf.WriteString(lineRuns[rIdx].text)
				lineRuns[rIdx].startByte = startB
				lineRuns[rIdx].endByte = fullBuf.Len()
			}
			lp := ""
			if lIdx == 0 {
				lp = prefix
			}
			lineW := indentPx + prefixW
			lineH := 22
			for _, r := range lineRuns {
				lineW += r.width
				if r.style.size > 15 {
					lineH = max(lineH, int(r.style.size)+6)
				}
			}
			allLines = append(allLines, textRenderedLine{
				prefix: lp,
				indent: indentPx,
				runs:   lineRuns,
				width:  lineW,
				height: lineH,
			})
			if len(allLines) >= multilineExpandedCap+2 {
				break
			}
		}
		uPos += paraLen
		if len(allLines) >= multilineExpandedCap+2 {
			break
		}
	}

	tv.fullText = fullBuf.String()
	tv.totalLines = len(allLines)
	runeCount := utf8.RuneCountInString(raw)
	tv.expandable = tv.totalLines > multilineCollapseLines || runeCount > multilineCollapseRunes
	limit := tv.totalLines
	if tv.expandable && !tv.expanded {
		limit = min(tv.totalLines, multilineCollapseLines)
	} else if limit > multilineExpandedCap {
		limit = multilineExpandedCap
	}
	tv.lines = allLines[:limit]

	w := 48
	h := 0
	if tv.urgency > 0 {
		w = max(w, 134)
		h += 24
	}
	for _, l := range tv.lines {
		w = max(w, l.width+24)
		h += l.height
	}
	if tv.expandable {
		w = max(w, 120)
		h += 26
	}
	tv.w = min(maxWidth, w)
	tv.h = max(22, h)
	return tv
}

func wrapStyledParagraph(para string, baseU16 int, styles []charStyle, mentionOn []bool, mentionUID []model.ID, maxW int) [][]textLineRun {
	type unitChunk struct {
		s      string
		st     charStyle
		isMent bool
		uid    model.ID
	}
	// Tokenize into styled chunks split by spaces so wrapping preserves Vietnamese
	// words, combining marks, and mention spans cleanly.
	var chunks []unitChunk
	pos := 0
	uPos := baseU16
	for pos < len(para) {
		r, sz := utf8.DecodeRuneInString(para[pos:])
		var st charStyle
		var isMent bool
		var uid model.ID
		if uPos < len(styles) {
			st = styles[uPos]
			isMent = mentionOn[uPos]
			uid = mentionUID[uPos]
		}
		uLen := lenUTF16Rune(r)
		start := pos
		pos += sz
		uPos += uLen
		// Group consecutive runes with identical style/mention up to a whitespace boundary.
		if r != ' ' {
			for pos < len(para) {
				nr, nsz := utf8.DecodeRuneInString(para[pos:])
				if nr == ' ' {
					break
				}
				var nst charStyle
				var nisMent bool
				var nuid model.ID
				if uPos < len(styles) {
					nst = styles[uPos]
					nisMent = mentionOn[uPos]
					nuid = mentionUID[uPos]
				}
				if nst != st || nisMent != isMent || nuid != uid {
					break
				}
				pos += nsz
				uPos += lenUTF16Rune(nr)
			}
		}
		chunks = append(chunks, unitChunk{s: para[start:pos], st: st, isMent: isMent, uid: uid})
	}

	measureRun := func(s string, st charStyle, isMent bool) int {
		fs := 15
		if st.size >= 12 && st.size <= 24 {
			fs = int(st.size)
		}
		styleIdx := runFontStyle(st, isMent)
		w := safeTextWidth(s, fs, styleIdx)
		if isMent {
			w += 8
		}
		return w
	}

	var lines [][]textLineRun
	var cur []textLineRun
	curW := 0
	flush := func() {
		if len(cur) > 0 {
			lines = append(lines, coalesceTextRuns(cur))
			cur = nil
			curW = 0
		}
	}

	appendToken := func(disp string, st charStyle, isMent bool, uid model.ID, linkURL string, linkTruncated bool) {
		if disp == "" {
			return
		}
		cw := measureRun(disp, st, isMent)
		if curW > 0 && curW+cw > maxW {
			if disp == " " {
				flush()
				return
			}
			flush()
		}
		if cw > maxW && len([]rune(disp)) > 1 {
			rs := []rune(disp)
			for len(rs) > 0 {
				cut := 1
				for cut < len(rs) && measureRun(string(rs[:cut+1]), st, isMent) <= maxW {
					cut++
				}
				part := string(rs[:cut])
				pw := measureRun(part, st, isMent)
				if curW > 0 && curW+pw > maxW {
					flush()
				}
				cur = append(cur, textLineRun{text: part, style: st, mention: isMent, mentionUID: uid, linkURL: linkURL, linkTruncated: linkTruncated, width: pw})
				curW += pw
				rs = rs[cut:]
				if len(rs) > 0 {
					flush()
				}
			}
			return
		}
		cur = append(cur, textLineRun{text: disp, style: st, mention: isMent, mentionUID: uid, linkURL: linkURL, linkTruncated: linkTruncated, width: cw})
		curW += cw
	}

	for _, ch := range chunks {
		disp := displayText(ch.s)
		if !ch.isMent && disp != " " {
			if pref, linkText, suff, target, ok := extractInlineLinkToken(disp); ok {
				shownLink, truncated := truncateInlineLinkDisplay(linkText)
				appendToken(pref, ch.st, false, "", "", false)
				appendToken(shownLink, ch.st, false, "", target, truncated)
				appendToken(suff, ch.st, false, "", "", false)
				continue
			}
		}
		appendToken(disp, ch.st, ch.isMent, ch.uid, "", false)
	}
	flush()
	if len(lines) == 0 {
		return [][]textLineRun{{}}
	}
	return lines
}

func coalesceTextRuns(runs []textLineRun) []textLineRun {
	if len(runs) <= 1 {
		return runs
	}
	out := make([]textLineRun, 0, len(runs))
	for _, r := range runs {
		if n := len(out); n > 0 && out[n-1].style == r.style && out[n-1].mention == r.mention && out[n-1].mentionUID == r.mentionUID && out[n-1].linkURL == r.linkURL && out[n-1].linkTruncated == r.linkTruncated {
			out[n-1].text += r.text
			out[n-1].width += r.width
			continue
		}
		out = append(out, r)
	}
	return out
}

func isSmallEmojiOnlyText(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" || strings.ContainsRune(s, '\n') {
		return false
	}
	count := 0
	for _, r := range s {
		if r == ' ' || r == '\u200d' || r == '\ufe0f' || (r >= 0x1f3fb && r <= 0x1f3ff) {
			continue
		}
		if (r >= 0x1f300 && r <= 0x1faff) || (r >= 0x2600 && r <= 0x27bf) {
			count++
			if count > 3 {
				return false
			}
			continue
		}
		return false
	}
	return count >= 1 && count <= 3
}

func runFontStyle(st charStyle, mention bool) int {
	rtfBold := st.bits&1 != 0
	italic := st.bits&2 != 0
	if rtfBold {
		if italic {
			return 8
		}
		return 7
	}
	if mention {
		if italic {
			return 6
		}
		return 1
	}
	if italic {
		return 5
	}
	return 0
}

func lenUTF16Rune(r rune) int {
	if r >= 0x10000 {
		return 2
	}
	return 1
}

func safeTextWidth(s string, sz, style int) int {
	if s == "" {
		return 0
	}
	if renderer == 0 {
		return len([]rune(s)) * max(6, sz*56/100)
	}
	return width(s, sz, style)
}

func safeWrapText(s string, maxWidth, limit int) []string {
	if limit < 1 || s == "" {
		return nil
	}
	if renderer != 0 {
		return wrapText(s, maxWidth, limit)
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	charsPerLine := max(8, maxWidth/8)
	var lines []string
	for _, para := range strings.Split(s, "\n") {
		rs := []rune(para)
		if len(rs) == 0 {
			lines = append(lines, "")
			if len(lines) >= limit {
				break
			}
			continue
		}
		for len(rs) > 0 && len(lines) < limit {
			cut := min(len(rs), charsPerLine)
			lines = append(lines, string(rs[:cut]))
			rs = rs[cut:]
		}
		if len(lines) >= limit {
			break
		}
	}
	return lines
}

func (tv *textView) draw(x, y, w int) {
	if tv == nil {
		return
	}
	cp := cardColors()
	msgKey := messageStateKey(tv.msg)
	if tv.emojiOnly && len(tv.lines) > 0 && len(tv.lines[0].runs) > 0 {
		r := tv.lines[0].runs[0]
		drawTimelineTextSelectionBG(msgKey, r.startByte, r.endByte, r.text, x+4, y+22, 34, 0)
		str(x+4, y+22, 34, r.text, cp.fg, 0)
		registerTimelineTextBox(timelineTextBox{
			msgKey:   msgKey,
			msg:      tv.msg,
			x:        x,
			y:        y,
			w:        w,
			h:        tv.h,
			fullText: tv.fullText,
			spans: []timelineTextSpan{{
				x:         x + 4,
				y:         y,
				w:         r.width,
				h:         tv.h,
				startByte: r.startByte,
				endByte:   r.endByte,
				text:      r.text,
				fontSize:  34,
				fontStyle: 0,
			}},
		})
		return
	}
	cy := y + 10
	if tv.urgency > 0 {
		label := "Quan trọng"
		if tv.urgency == model.UrgencyUrgent {
			label = "Khẩn cấp"
		}
		bw := min(w-24, safeTextWidth(label, 12, 1)+28)
		tint(x+12, cy-9, bw, 18, cp.errRed, 28)
		ico("Important_24_Filled", x+22, cy, 13, cp.errRed)
		str(x+32, cy, 12, label, cp.errRed, 1)
		cy += 24
	}
	var spans []timelineTextSpan
	for i, line := range tv.lines {
		tx := x + 12 + line.indent
		if line.prefix != "" {
			str(tx, cy, 15, line.prefix, cp.sub, 1)
			tx += safeTextWidth(line.prefix, 15, 0)
		}
		for _, r := range line.runs {
			fs := 15
			if r.style.size >= 12 && r.style.size <= 24 {
				fs = int(r.style.size)
			}
			styleIdx := runFontStyle(r.style, r.mention)
			fg := cp.fg
			if r.style.color != 0 {
				if r.style.color == 0x050a19 && theme == night {
					fg = cp.fg
				} else {
					fg = r.style.color
				}
			}
			textX := tx
			if r.mention {
				textX = tx + 4
			}
			drawTimelineTextSelectionBG(msgKey, r.startByte, r.endByte, r.text, textX, cy, fs, styleIdx)
			if r.mention {
				fg = cp.mention
				pillH := fs + 5
				box(tx, cy-pillH/2, r.width, pillH, 4, cp.mentionPillBg)
				str(tx+4, cy, fs, r.text, fg, styleIdx)
				recordCardHit(cardSubHit{
					x: tx, y: cy - pillH/2, w: r.width, h: pillH,
					msg:    tv.msg,
					action: "mention",
					data:   r.mentionUID.String(),
				})
			} else if r.linkURL != "" {
				fg = cp.accent
				str(tx, cy, fs, r.text, fg, styleIdx)
				// Underline inline links on hover ONLY (P6A-06); show full-URL tooltip for >120-char links.
				if timelinePointHovered(tx, cy-fs/2-2, r.width, fs+6) {
					fill(tx, cy+fs/2+1, r.width, 1, fg)
					if r.linkTruncated || utf8.RuneCountInString(r.linkURL) > 120 {
						setTooltipHover("msglink:"+msgKey+":"+r.linkURL, r.linkURL, rr(tx, cy-fs/2-2, r.width, fs+6), time.Now())
					}
				}
				recordCardHit(cardSubHit{
					x: tx, y: cy - fs/2 - 2, w: r.width, h: fs + 6,
					msg:    tv.msg,
					action: "link",
					data:   r.linkURL,
				})
			} else {
				str(tx, cy, fs, r.text, fg, styleIdx)
			}
			if r.style.bits&4 != 0 && r.linkURL == "" {
				fill(tx, cy+fs/2+1, r.width, 1, fg)
			}
			if r.style.bits&8 != 0 {
				fill(tx, cy, r.width, 1, fg)
			}
			if r.endByte > r.startByte {
				spans = append(spans, timelineTextSpan{
					x:         textX,
					y:         cy - line.height/2,
					w:         r.width,
					h:         line.height,
					startByte: r.startByte,
					endByte:   r.endByte,
					text:      r.text,
					fontSize:  fs,
					fontStyle: styleIdx,
					isLink:    r.linkURL != "",
					linkURL:   r.linkURL,
				})
			}
			tx += r.width
		}
		if i == len(tv.lines)-1 && tv.expandable && !tv.expanded {
			str(min(x+w-20, tx+2), cy, 15, "…", cp.sub, 0)
		}
		cy += line.height
	}
	if len(spans) > 0 {
		registerTimelineTextBox(timelineTextBox{
			msgKey:   msgKey,
			msg:      tv.msg,
			x:        x,
			y:        y,
			w:        w,
			h:        tv.h,
			fullText: tv.fullText,
			spans:    spans,
		})
	}
	if tv.expandable {
		label := "Xem thêm"
		if tv.expanded {
			label = "Thu gọn"
		}
		btnY := cy - 2
		btnW := min(w-24, safeTextWidth(label, 13, 1)+12)
		str(x+12, btnY+8, 13, label, cp.accent, 1)
		recordCardHit(cardSubHit{
			x: x + 10, y: btnY - 2, w: btnW + 8, h: 22,
			msg:    tv.msg,
			action: "expand_text",
			data:   msgKey,
		})
	}
}

func previewFailed(link string) bool {
	if link == "" || previews == nil {
		return false
	}
	f, ok := previews.failures[link]
	return ok && (f.exhausted || f.permanent || f.attempts > 0)
}

func resolveProgressivePreview(primary, fallback string) (t *tex, failed bool, hasAny bool) {
	if !mediaURL(primary) {
		primary = ""
	}
	if !mediaURL(fallback) || fallback == primary {
		fallback = ""
	}
	if primary == "" {
		primary, fallback = fallback, ""
	}
	if primary == "" {
		return nil, true, false
	}
	if t = previewTexture(primary); t != nil {
		return t, false, true
	}
	if fallback != "" {
		if ft := previewTexture(fallback); ft != nil {
			return ft, false, true
		}
		if previewFailed(primary) && previewFailed(fallback) {
			return nil, true, true
		}
		return nil, false, true
	}
	return nil, previewFailed(primary), true
}

func (v *cardView) preparePreview() {
	if v == nil || v.recalled || v.expired {
		return
	}
	if v.action == "stickerset" {
		if mediaURL(v.card.Thumbnail) {
			v.preview = previewTexture(v.card.Thumbnail)
		}
		return
	}
	switch v.card.Type {
	case model.MsgTypePhoto, inbox.MsgTypeDoodle:
		if len(v.albumTiles) > 0 {
			return
		}
		previews.bindSavedPhotoMessage(v.msg, v.card)
		defer previews.clearPhotoBinding()
		t, failed, hasAny := resolvePhotoPreview(v.card, 0)
		v.preview = t
		if v.preview != nil {
			v.state = cardStateReady
			// A temporary thumbnail must not change the scroll geometry.
			if v.card.Width <= 0 || v.card.Height <= 0 {
				v.resizeMediaBox(v.preview.w, v.preview.h, mediaMinWidth, mediaMaxWidth, mediaMinHeight, mediaMaxHeight)
			}
		} else if !hasAny || failed {
			v.state = cardStateError
			v.subtitle, _ = photoPreviewFailure(v.msg, v.card, false)
		} else {
			v.state, v.subtitle = cardStateLoading, "Đang tải ảnh…"
		}
	case inbox.MsgTypePhotoGroup:
		// drawAlbum resolves tiles after layout, when the viewport is known.
		return
	case model.MsgTypeVideo:
		link := videoPosterURL(v.card.Thumbnail, v.card.URL, v.card.HDURL)
		v.preview = previewTexture(link)
		if v.preview != nil {
			if mediaURL(v.card.URL) {
				v.state = cardStateReady
			}
			v.resizeMediaBox(v.preview.w, v.preview.h, mediaMinWidth, mediaMaxWidth, mediaMinHeight, mediaMaxHeight)
		} else if !mediaURL(v.card.URL) {
			v.state = cardStateError
		}
	case model.MsgTypeGIF:
		animLink := v.card.AnimURL
		if animLink == "" {
			animLink = v.card.URL
		}
		thumbLink := v.card.Thumbnail
		if animLink == "" {
			animLink = thumbLink
		}
		v.gifURL = animLink
		if t, st, paused := timelineGIFTexture(animLink, thumbLink); t != nil {
			v.preview = t
			v.gifPaused = paused || isGIFPaused(messageStateKey(v.msg))
			if st == gifStateReady {
				v.state = cardStateReady
			} else {
				v.state = cardStateLoading
			}
			v.resizeMediaBox(v.preview.w, v.preview.h, mediaMinWidth, mediaMaxWidth, mediaMinHeight, mediaMaxHeight)
		} else if !mediaURL(animLink) && !mediaURL(thumbLink) {
			v.state = cardStateError
		} else if st == gifStateError || previewFailed(thumbLink) {
			v.state = cardStateError
		}
	case model.MsgTypeSticker:
		if v.card.Sticker != nil {
			t, src, anim, st := timelineStickerTextureStatus(v.card.Sticker, time.Now())
			switch st {
			case stickerTexReady:
				v.preview = t
				v.stickerSrc = src
				v.stickerAnim = anim
				v.state = cardStateReady
			case stickerTexLoading:
				v.state = cardStateLoading
			default:
				v.state = cardStateError
			}
			return
		}
		v.state = cardStateError
	case model.MsgTypeFile:
		if mediaURL(v.card.Thumbnail) {
			v.preview = previewTexture(v.card.Thumbnail)
			if v.preview != nil && v.preview.w > 0 && v.preview.h > 0 {
				availW := max(120, v.w-24)
				ph := min(198, max(80, availW*v.preview.h/v.preview.w))
				if v.filePreviewH != ph {
					v.h = v.h - v.filePreviewH
					if v.filePreviewH > 0 {
						v.h -= 8
					}
					v.filePreviewH = ph
					v.h += ph + 8
				}
			}
		}
	default:
		v.prepareRichPreview()
	}
}

func (t *albumTile) preparePreview() {
	t.preparePreviewFor(t.msg)
}

func (t *albumTile) preparePreviewFor(source inbox.Message) {
	c := t.card
	if t.isVideo {
		// The stream remains playable even if the optional poster is absent
		// or expired. An image retry button would swallow the Play action.
		t.preview, t.loading = nil, false
		t.failed = !mediaURL(c.URL) && !mediaURL(c.HDURL)
		if link := videoPosterURL(c.Thumbnail, c.URL, c.HDURL); link != "" && previews != nil {
			t.preview = previews.displayPreview(link, albumPreviewSide(t.w, t.h), true)
		}
		return
	}
	previews.bindSavedPhotoMessage(source, c)
	defer previews.clearPhotoBinding()
	im, failed, hasAny := resolvePhotoPreview(c, albumPreviewSide(t.w, t.h))
	t.preview = im
	t.failed = im == nil && (!hasAny || failed)
	t.loading = im == nil && !t.failed
}

func (v *cardView) stickerImageURL() string {
	if s := v.card.Sticker; s != nil {
		if mediaURL(s.SpriteURL) {
			return s.SpriteURL
		}
		if mediaURL(s.AnimURL) {
			return s.AnimURL
		}
		if mediaURL(s.URL) {
			return s.URL
		}
	}
	if mediaURL(v.card.AnimURL) {
		return v.card.AnimURL
	}
	if mediaURL(v.card.Thumbnail) {
		return v.card.Thumbnail
	}
	return v.card.URL
}

func (v *cardView) resizeMediaBox(sw, sh, minW, maxW, minH, maxH int) {
	if sw <= 0 || sh <= 0 {
		return
	}
	capW := min(v.maxWidth, maxW)
	if capW < 100 {
		capW = max(80, v.maxWidth)
	}
	floorW := min(minW, capW)
	w := min(capW, sw)
	if w < floorW {
		w = floorW
	}
	h := max(1, w*sh/sw)
	if h > maxH {
		h = maxH
		w = max(floorW, min(capW, h*sw/sh))
	}
	if h < minH {
		h = minH
	}
	v.mediaW, v.mediaH = w, h
	v.w = w
	v.h = h
	v.applyCaptionGeometry()
}

func (v *cardView) applyCaptionGeometry() {
	caption := strings.TrimSpace(v.card.Caption)
	if caption == "" || caption == "[Hình ảnh]" || caption == "[Video]" {
		v.captionLines = nil
		v.captionHasTime = false
		return
	}
	// Upstream -unlock-cap-width: widen narrow tall photo bubbles when caption is long.
	if v.w < 240 && safeTextWidth(caption, 14, 0) > max(60, v.w-24) {
		v.w = min(v.maxWidth, 240)
	}
	v.captionLines = safeWrapText(caption, max(60, v.w-24), 12)
	if len(v.captionLines) > 0 {
		// Upstream .img-msg-v2__ft padding: 7px 12px 10px + inside timestamp row.
		v.h = v.mediaH + 17 + len(v.captionLines)*19
		if v.msg.At > 0 {
			v.captionHasTime = true
			v.noStamp = true
			v.h += 18
		}
	}
}

func cardPresentation(m inbox.Message, x inbox.Extra, maxWidth int) *cardView {
	if maxWidth < 100 {
		maxWidth = 100
	}
	// F-055 Recalled & F-056 Expired TTL tombstones: wipe ALL old text/media/quote/actions.
	nowMS := time.Now().UnixMilli()
	if m.Recalled || m.Expired || (m.Expires > 0 && m.Expires <= nowMS) || x.Type == model.MsgTypeUndo || x.Type == inbox.MsgTypeDelete || x.Type == inbox.MsgTypeDeleteAll {
		return tombstonePresentation(m, x, maxWidth, nowMS)
	}

	c := x.Card(m)
	if c.Recalled || c.Expired {
		return tombstonePresentation(m, x, maxWidth, nowMS)
	}
	if c.Type == model.MsgTypeText {
		return nil
	}
	if c.Type == model.MsgTypeUndo || c.Type == inbox.MsgTypeDelete || c.Type == inbox.MsgTypeDeleteAll {
		return tombstonePresentation(m, x, maxWidth, nowMS)
	}

	v := &cardView{
		card:     c,
		msg:      m,
		title:    c.Title,
		subtitle: c.Description,
		own:      m.Self,
		state:    cardStateReady,
		w:        min(maxWidth, 306),
		h:        92,
		maxWidth: maxWidth,
	}

	if isStickerSetRecommendCard(c) {
		buildStickerSetRecommendCard(v, m, c, maxWidth)
		if v.w > maxWidth {
			v.w = maxWidth
		}
		return v
	}

	switch c.Type {
	case model.MsgTypePhoto, inbox.MsgTypeDoodle:
		buildPhotoCard(v, m, c, maxWidth)

	case inbox.MsgTypePhotoGroup:
		if len(c.Items) > 0 {
			msgs := make([]inbox.Message, len(c.Items))
			for idx, item := range c.Items {
				msgs[idx] = syntheticItemMessage(m, item, idx)
			}
			total := max(c.AlbumTotal, len(msgs))
			av := albumPresentation(msgs, total, maxWidth)
			av.msg = m
			av.card = c
			return av
		}
		buildPhotoCard(v, m, c, maxWidth)

	case model.MsgTypeVideo:
		buildVideoCard(v, c, maxWidth)

	case model.MsgTypeGIF:
		buildGIFCard(v, m, c, maxWidth)

	case model.MsgTypeSticker:
		buildStickerCard(v, c, maxWidth)

	case model.MsgTypeVoice:
		buildVoiceCard(v, m, c, maxWidth)

	case model.MsgTypeFile:
		buildFileCard(v, m, c, maxWidth)

	case model.MsgTypeLink:
		buildLinkCard(v, c, maxWidth)

	case model.MsgTypeContact:
		buildContactCard(v, m, c, maxWidth)

	case model.MsgTypeLocation:
		buildLocationCard(v, c, maxWidth)

	case inbox.MsgTypePoll:
		buildPollCard(v, c, maxWidth, nowMS)

	case inbox.MsgTypeReminder, inbox.MsgTypeReminderDone:
		buildReminderCard(v, m, c, maxWidth)

	case inbox.MsgTypeNotePin, inbox.MsgTypePinEvent, inbox.MsgTypeTopicEvent:
		buildNotePinCard(v, c, maxWidth)

	case inbox.MsgTypeProduct, inbox.MsgTypeCatalogProd:
		buildProductCard(v, c, maxWidth)

	case inbox.MsgTypeTransfer, inbox.MsgTypeTransferCard:
		buildTransferCard(v, c, maxWidth)

	case inbox.MsgTypeForward, inbox.MsgTypeShareForward, inbox.MsgTypeMultiForward:
		buildForwardCard(v, c, maxWidth)

	case inbox.MsgTypeGroupEvent, inbox.MsgTypeInfoChat, inbox.MsgTypeKickGroup, inbox.MsgTypeDisbandGroup:
		buildSystemEventCard(v, c, maxWidth)

	case inbox.MsgTypeCall:
		buildCallCard(v, c, maxWidth)

	case inbox.MsgTypeOA, inbox.MsgTypeZinstant, inbox.MsgTypeZinstantV2, inbox.MsgTypeECard:
		buildTemplateCard(v, c, maxWidth)

	default:
		buildUnknownCard(v, x, c, maxWidth)
	}

	if x.PayloadOmitted && !v.recalled && !v.expired && v.subtitle == "" {
		v.subtitle = "Dữ liệu thẻ vượt giới hạn lưu trên máy"
	}
	if v.w > maxWidth {
		v.w = maxWidth
	}
	if v.h < 32 {
		v.h = 32
	}
	return v
}

func buildPhotoCard(v *cardView, m inbox.Message, c inbox.Card, maxWidth int) {
	v.frameless = true
	v.icon = "chatbar-photo"
	v.title = "Hình ảnh"
	v.w = min(maxWidth, 240)
	v.mediaW = v.w
	v.mediaH = 160
	if c.Width > 0 && c.Height > 0 {
		v.resizeMediaBox(c.Width, c.Height, mediaMinWidth, mediaMaxWidth, mediaMinHeight, mediaMaxHeight)
	}
	if mediaURL(c.HDURL) {
		v.badge = "HD"
	}
	hasMedia := mediaURL(c.URL) || mediaURL(c.Thumbnail) || mediaURL(c.HDURL) || mediaURL(c.OriginalURL)
	if hasMedia {
		v.action, v.cta = "photo", "Xem ảnh"
		v.state = cardStateLoading
		v.subtitle = "Đang tải ảnh…"
	} else {
		v.state = cardStateError
		v.subtitle = "Ảnh chưa khả dụng"
	}
	v.h = v.mediaH
	v.applyCaptionGeometry()
}

// albumPresentation computes the exact Zalo PC multi-photo/video album grid (F-036)
// using the linear-partition DP row layout from compact-app-pc.pretty.js
// (modules GzlV, GNa3 & VQf9) for 1..10 items and the 90x90 square grid for >10 items.
func albumPresentation(msgs []inbox.Message, total int, maxWidth int) *cardView {
	if maxWidth < 120 {
		maxWidth = 120
	}
	if len(msgs) == 0 {
		return nil
	}
	if total < len(msgs) {
		total = len(msgs)
	}
	own := msgs[0].Self
	v := &cardView{
		card: inbox.Card{
			Type:       inbox.MsgTypePhotoGroup,
			IsAlbum:    true,
			AlbumTotal: total,
		},
		msg:        msgs[0],
		title:      fmt.Sprintf("Album (%d ảnh)", total),
		icon:       "chatbar-photo",
		action:     "album",
		own:        own,
		frameless:  true,
		state:      cardStateReady,
		albumMsgs:  slices.Clone(msgs),
		albumTotal: total,
		maxWidth:   maxWidth,
	}

	shown := msgs
	moreCount := max(0, total-len(msgs))
	if len(shown) > albumMaxVisibleTiles {
		moreCount = total - albumMaxVisibleTiles
		shown = shown[:albumMaxVisibleTiles]
	}

	cards := make([]inbox.Card, len(shown))
	dims := make([]albumDim, len(shown))
	for i, m := range shown {
		c := m.Card()
		cards[i] = c
		w, h := c.Width, c.Height
		if w <= 0 || h <= 0 {
			// Upstream VQf9.standard_ratio = 16/9 when dimensions are unknown.
			w, h = 160, 90
		}
		dims[i] = albumDim{
			w:       w,
			h:       h,
			isVideo: c.Type == model.MsgTypeVideo,
		}
	}

	containerW := min(maxWidth, albumMaxWidth)
	if maxWidth >= albumMinContainerWidth && containerW < albumMinContainerWidth {
		containerW = albumMinContainerWidth
	}
	rects, totalW, totalH := computeZaloAlbumLayout(dims, containerW, total > albumDynamicLimit, own)

	tiles := make([]albumTile, len(shown))
	for i, m := range shown {
		r := rects[i]
		c := cards[i]
		t := albumTile{
			x:        r.x,
			y:        r.y,
			w:        r.w,
			h:        r.h,
			radius:   r.radius,
			rTL:      r.rTL,
			rTR:      r.rTR,
			rBR:      r.rBR,
			rBL:      r.rBL,
			contain:  r.contain,
			index:    i,
			msg:      m,
			card:     c,
			recalled: m.Recalled || m.Expired,
			isVideo:  c.Type == model.MsgTypeVideo,
			isHD:     mediaURL(c.HDURL),
		}
		if i == len(shown)-1 && moreCount > 0 {
			t.moreCount = moreCount
		}
		if !t.recalled && !mediaURL(c.URL) && !mediaURL(c.Thumbnail) && !mediaURL(c.HDURL) && !mediaURL(c.OriginalURL) {
			t.failed = true
		} else if !t.recalled {
			t.loading = true
		}
		tiles[i] = t
	}
	v.albumTiles = tiles
	v.w = min(maxWidth, max(120, totalW))
	v.mediaW = v.w
	v.mediaH = max(80, totalH)
	v.h = v.mediaH

	// Optional album caption on the first item with a non-empty caption (matching re-notes/38).
	for _, c := range cards {
		if capText := strings.TrimSpace(c.Caption); capText != "" && capText != "[Hình ảnh]" && capText != "[Video]" {
			v.card.Caption = capText
			v.captionLines = safeWrapText(capText, max(60, v.w-24), 12)
			v.h += 18 + len(v.captionLines)*19
			if v.msg.At > 0 {
				v.captionHasTime = true
				v.noStamp = true
				v.h += 18
			}
			break
		}
	}
	return v
}

type albumDim struct {
	w, h    int
	isVideo bool
}

type albumRect struct {
	x, y, w, h         int
	radius             int
	rTL, rTR, rBR, rBL int
	contain            bool
}

func albumFitLossContain(srcW, srcH, dstW, dstH int) bool {
	if srcW <= 0 || srcH <= 0 || dstW <= 0 || dstH <= 0 {
		return false
	}
	srcAR := float64(srcW) / float64(srcH)
	dstAR := float64(dstW) / float64(dstH)
	ratio := srcAR / dstAR
	if ratio > 1.0 {
		ratio = 1.0 / ratio
	}
	lossPct := (1.0 - ratio) * 100.0
	return lossPct > float64(pcAlbumFitLoss)
}

// computeZaloAlbumLayout implements the exact Zalo PC media_group_layout
// algorithm (compact-app-pc.pretty.js module GzlV + GNa3 + VQf9), including
// outer-only 8px/0px corners for N<=10, uniform 6px 90x90 grid for N>10,
// acceptable_fit_loss=30 contain detection, and 270px scale floor.
func computeZaloAlbumLayout(items []albumDim, containerW int, forceSquare bool, alignRightLastRow bool) ([]albumRect, int, int) {
	n := len(items)
	if n == 0 {
		return nil, 0, 0
	}
	sp := albumSpacing

	// Square grid path: > 10 items (VQf9.dynamic_layout_limit = 10, square_layout_max_col = 9999).
	if forceSquare || n > albumDynamicLimit {
		tile := albumSquareTileSize
		cols := min(max(1, (containerW-sp)/(sp+tile)), albumSquareMaxCols, n)
		if cols < 2 && n >= 2 {
			cols = 2
			tile = max(48, (containerW-sp*(cols+1))/cols)
		}
		rows := (n + cols - 1) / cols
		totalW := cols*(sp+tile) + sp
		totalH := rows*(sp+tile) + sp
		rects := make([]albumRect, 0, n)
		for idx := 0; idx < n; idx++ {
			r := idx / cols
			c := idx % cols
			xOff := 0
			if alignRightLastRow && r == rows-1 {
				rem := n - r*cols
				if rem < cols {
					xOff = (cols - rem) * (tile + sp)
				}
			}
			rects = append(rects, albumRect{
				x:       sp + xOff + c*(tile+sp),
				y:       sp + r*(tile+sp),
				w:       tile,
				h:       tile,
				radius:  6,
				rTL:     6,
				rTR:     6,
				rBR:     6,
				rBL:     6,
				contain: albumFitLossContain(items[idx].w, items[idx].h, tile, tile),
			})
		}
		return rects, totalW, totalH
	}

	// Dynamic aspect-ratio layout path (1..10 items) at canonical 450px width,
	// then scaled by fullLayoutScale(layout, max(min(containerW, 450), 270) / 450).
	const baseW = albumMaxWidth
	ratios := make([]float64, n)
	sumTargetW := 0.0
	for i, it := range items {
		ar := float64(it.w) / float64(max(1, it.h))
		if it.isVideo && ar*albumTargetRowHeight <= albumVideoMinTileWidth {
			ar = float64(albumVideoMinTileWidth) / float64(albumTargetRowHeight)
		}
		if ar > albumUpperRatio {
			ar = albumUpperCropRatio
		} else if ar < albumLowerRatio {
			ar = albumLowerCropRatio
		}
		ratios[i] = ar
		sumTargetW += ar * float64(albumTargetRowHeight)
	}

	targetRows := int(math.Round(sumTargetW / float64(baseW)))
	if n > 4 {
		minRows := (n + 3) / 4
		if targetRows < minRows {
			targetRows = minRows
		}
	}

	var rawRects []albumRect
	totalW := baseW
	curY := sp

	if targetRows < 1 {
		sumR := 0.0
		for _, r := range ratios {
			sumR += r
		}
		avail := float64(baseW - sp*(n+1))
		rowH := int(math.Round(avail / max(0.1, sumR)))
		if rowH > albumMaxRowHeightThresh {
			rowH = clampInt(rowH, albumMinRowHeight, albumFallbackRowHeight)
		}
		if n == 1 && ratios[0] > 0 {
			maxAspectH := int(math.Round(avail / ratios[0]))
			if rowH > maxAspectH {
				rowH = maxAspectH
			}
		}
		rowH = max(albumMinRowHeight, rowH)
		curX := sp
		usedW := sp
		for i := 0; i < n; i++ {
			tw := max(albumMinTileWidth, int(math.Round(float64(rowH)*ratios[i])))
			if i == n-1 && curX+tw+sp > baseW {
				tw = max(albumMinTileWidth, baseW-sp-curX)
			}
			rawRects = append(rawRects, albumRect{x: curX, y: curY, w: tw, h: rowH, radius: pcAlbumRadius})
			curX += tw + sp
			usedW = curX
		}
		totalW = min(baseW, usedW)
		curY = rowH + 2*sp
	} else {
		parts := partitionRatiosDP(ratios, targetRows)
		var pending []float64
		for rowIdx, part := range parts {
			rowVals := append(append([]float64(nil), pending...), part...)
			sumPart := 0.0
			for _, v := range rowVals {
				sumPart += v
			}
			avail := float64(baseW - sp*(len(rowVals)+1))
			rowH := int(math.Round(avail / max(0.1, sumPart)))
			isLast := rowIdx == len(parts)-1
			if rowH > albumMaxRowHeightThresh {
				tooBig := !isLast && len(rowVals)+len(parts[rowIdx+1]) > albumMaxMergedRowItems
				if !isLast && !tooBig {
					pending = rowVals
					continue
				}
				rowH = albumFallbackRowHeight
			}
			if rowH > albumMaxRowHeightThresh {
				rowH = clampInt(rowH, albumMinRowHeight, albumFallbackRowHeight)
			} else {
				rowH = max(albumMinRowHeight, rowH)
			}
			if len(rowVals) == 1 {
				if rowVals[0] > 0 {
					maxAspectH := int(math.Round(avail / rowVals[0]))
					if rowH > maxAspectH {
						rowH = max(albumMinRowHeight, maxAspectH)
					}
				}
				if rowH > albumFallbackRowHeight {
					rowH = albumFallbackRowHeight
				}
			}

			// Enforce minimum tile width 88px by borrowing from wider siblings.
			widths := make([]int, len(rowVals))
			deficit := 0
			for j, r := range rowVals {
				w := int(math.Round(float64(rowH) * r))
				if w < albumMinTileWidth {
					deficit += albumMinTileWidth - w
				}
				widths[j] = w
			}
			rem := deficit
			for j := range widths {
				if widths[j] < albumMinTileWidth {
					widths[j] = albumMinTileWidth
				} else if rem > 0 {
					give := min(rem, widths[j]-albumMinTileWidth)
					widths[j] -= give
					rem -= give
				}
			}

			curX := sp
			for j := range rowVals {
				tw := widths[j]
				if j == len(rowVals)-1 {
					tw = max(albumMinTileWidth, baseW-sp-curX)
				}
				rawRects = append(rawRects, albumRect{x: curX, y: curY, w: tw, h: rowH, radius: pcAlbumRadius})
				curX += tw + sp
			}
			curY += rowH + sp
			pending = nil
		}
	}

	// Assign outer-corner-only 8px/0px border radii (GzlV:262501-262510) and fit-loss contain flags.
	minX, minY := math.MaxInt, math.MaxInt
	maxR, maxB := 0, 0
	for _, r := range rawRects {
		minX = min(minX, r.x)
		minY = min(minY, r.y)
		maxR = max(maxR, r.x+r.w)
		maxB = max(maxB, r.y+r.h)
	}
	for i := range rawRects {
		r := &rawRects[i]
		if r.x <= minX+2 && r.y <= minY+2 {
			r.rTL = pcAlbumRadius
		}
		if r.x+r.w >= maxR-2 && r.y <= minY+2 {
			r.rTR = pcAlbumRadius
		}
		if r.x <= minX+2 && r.y+r.h >= maxB-2 {
			r.rBL = pcAlbumRadius
		}
		if r.x+r.w >= maxR-2 && r.y+r.h >= maxB-2 {
			r.rBR = pcAlbumRadius
		}
		if i < len(items) {
			r.contain = albumFitLossContain(items[i].w, items[i].h, r.w, r.h)
		}
	}

	// Scale layout proportionally to fit containerW (preserving 270px floor when container allows).
	scaleTarget := containerW
	if containerW >= albumMinContainerWidth {
		scaleTarget = max(albumMinContainerWidth, min(containerW, albumMaxWidth))
	}
	scale := 1.0
	if scaleTarget < totalW && totalW > 0 {
		scale = float64(scaleTarget) / float64(totalW)
	}
	if scale < 0.999 {
		scaled := make([]albumRect, len(rawRects))
		scaleR := func(rad int) int {
			if rad <= 0 {
				return 0
			}
			return max(3, int(math.Round(float64(rad)*scale)))
		}
		for i, r := range rawRects {
			scaled[i] = albumRect{
				x:       int(math.Round(float64(r.x) * scale)),
				y:       int(math.Round(float64(r.y) * scale)),
				w:       max(24, int(math.Round(float64(r.w)*scale))),
				h:       max(24, int(math.Round(float64(r.h)*scale))),
				radius:  scaleR(r.radius),
				rTL:     scaleR(r.rTL),
				rTR:     scaleR(r.rTR),
				rBR:     scaleR(r.rBR),
				rBL:     scaleR(r.rBL),
				contain: r.contain,
			}
		}
		return scaled, max(1, int(math.Round(float64(totalW)*scale))), max(1, int(math.Round(float64(curY)*scale)))
	}
	return rawRects, totalW, curY
}

// partitionRatiosDP implements the exact linear-partition DP from compact-app-pc
// module GzlV (minimizing the maximum row aspect-ratio sum).
func partitionRatiosDP(vals []float64, k int) [][]float64 {
	n := len(vals)
	if k <= 0 || n == 0 {
		return nil
	}
	if k >= n {
		out := make([][]float64, n)
		for i, v := range vals {
			out[i] = []float64{v}
		}
		return out
	}
	if k == 1 {
		return [][]float64{slices.Clone(vals)}
	}
	prefix := make([]float64, n)
	prefix[0] = vals[0]
	for i := 1; i < n; i++ {
		prefix[i] = prefix[i-1] + vals[i]
	}
	dp := make([][]float64, n)
	split := make([][]int, n)
	for i := range dp {
		dp[i] = make([]float64, k)
		split[i] = make([]int, k)
		dp[i][0] = prefix[i]
	}
	for j := 0; j < k; j++ {
		dp[0][j] = vals[0]
	}
	for i := 1; i < n; i++ {
		for j := 1; j < k; j++ {
			best := math.Inf(1)
			bestIdx := 0
			for x := 0; x < i; x++ {
				cost := math.Max(dp[x][j-1], prefix[i]-prefix[x])
				if cost < best {
					best = cost
					bestIdx = x
				}
			}
			dp[i][j] = best
			split[i][j] = bestIdx
		}
	}
	out := make([][]float64, k)
	end := n - 1
	for j := k - 1; j >= 1; j-- {
		s := split[end][j]
		out[j] = slices.Clone(vals[s+1 : end+1])
		end = s
	}
	out[0] = slices.Clone(vals[:end+1])
	return out
}

func syntheticItemMessage(parent inbox.Message, item inbox.Card, idx int) inbox.Message {
	rawMap := map[string]any{
		"href":        item.URL,
		"thumb":       item.Thumbnail,
		"hdUrl":       item.HDURL,
		"description": item.Caption,
		"width":       item.Width,
		"height":      item.Height,
		"albumId":     item.AlbumID,
		"idInGroup":   idx,
		"total":       item.AlbumTotal,
	}
	if item.DurationMS > 0 {
		rawMap["duration"] = item.DurationMS
	}
	if item.FileName != "" {
		rawMap["fileName"] = item.FileName
	}
	if item.Checksum != "" {
		rawMap["checksum"] = item.Checksum
	}
	if item.PreviewThumb != "" {
		rawMap["previewThumb"] = item.PreviewThumb
	}
	if item.OriginalURL != "" {
		rawMap["oriUrl"] = item.OriginalURL
	}
	raw, _ := json.Marshal(rawMap)
	ex := (inbox.Extra{Version: 1, Type: item.Type, Payload: raw, URL: item.URL}).Encode()
	return inbox.Message{
		ID:           fmt.Sprintf("%s#%d", parent.ID, idx),
		Recalled:     parent.Recalled || item.Recalled || item.DeletedForEveryone,
		DeletedForMe: parent.DeletedForMe,
		Transient:    parent.Transient,
		Expired:      parent.Expired || item.Expired || item.CloudExpired,
		Expires:      albumItemExpiry(parent.Expires, item.AlbumItemExpires),
		ThreadID:     parent.ThreadID,
		ClientID:     parent.ClientID,
		UID:          parent.UID,
		Sender:       parent.Sender,
		At:           parent.At,
		Self:         parent.Self,
		Thumb:        item.Thumbnail,
		Text:         item.Caption,
		Extra:        ex,
	}
}

func buildVideoCard(v *cardView, c inbox.Card, maxWidth int) {
	v.frameless = true
	v.icon = "PlayCircle_24_Line"
	if v.title == "" {
		v.title = "Video"
	}
	v.w = min(maxWidth, 280)
	v.mediaW = v.w
	v.mediaH = 168
	if c.Width > 0 && c.Height > 0 {
		v.resizeMediaBox(c.Width, c.Height, mediaMinWidth, mediaMaxWidth, mediaMinHeight, mediaMaxHeight)
	}
	v.subtitle = cardMediaDescription(c)
	if c.DurationMS > 0 {
		v.badge = formatDurationMS(c.DurationMS)
	}
	if mediaURL(c.URL) {
		v.action, v.cta = "play", "Phát video"
		v.state = cardStateReady
	} else {
		v.state = cardStateError
		v.subtitle = "Video chưa khả dụng"
	}
	v.h = v.mediaH
	v.applyCaptionGeometry()
}

func buildGIFCard(v *cardView, m inbox.Message, c inbox.Card, maxWidth int) {
	v.frameless = true
	v.icon = "icon-gif"
	v.title = "GIF"
	v.badge = "GIF" // preserved as card metadata; drawGIF renders frameless with zero permanent badge overlay
	v.w = min(maxWidth, 220)
	v.mediaW = v.w
	v.mediaH = 156
	if c.Width > 0 && c.Height > 0 {
		v.resizeMediaBox(c.Width, c.Height, mediaMinWidth, mediaMaxWidth, mediaMinHeight, mediaMaxHeight)
	}
	animLink := c.AnimURL
	if animLink == "" {
		animLink = c.URL
	}
	if animLink == "" {
		animLink = c.Thumbnail
	}
	v.gifURL = animLink
	hasMedia := mediaURL(c.AnimURL) || mediaURL(c.URL) || mediaURL(c.Thumbnail)
	if hasMedia {
		v.action, v.cta = "photo", "Xem GIF"
		v.state = cardStateLoading
		if isGIFPaused(messageStateKey(m)) {
			v.subtitle = "Đã tạm dừng"
		} else {
			v.subtitle = "Đang phát GIF"
		}
	} else {
		v.state = cardStateError
		v.subtitle = "GIF chưa khả dụng"
	}
	v.h = v.mediaH
}

func buildStickerCard(v *cardView, c inbox.Card, maxWidth int) {
	v.frameless = true
	v.icon = "Sticker_24_Line"
	v.title = "Sticker"
	side := min(maxWidth, stickerTimelineSize)
	v.w, v.h = side, side
	v.mediaW, v.mediaH = side, side
	if c.Sticker != nil && c.Sticker.Animated {
		v.icon = "AiSticker_24_Line"
		v.badge = "Động" // preserved as metadata; drawSticker never stamps fake "Động"/"FX" boxes
	}
	if mediaURL(v.stickerImageURL()) {
		v.action = "sticker"
		v.state = cardStateLoading
	} else if c.Sticker != nil && (!c.Sticker.StickerID.IsEmpty() || !c.Sticker.PackID.IsEmpty()) {
		v.action = "sticker"
		v.state = cardStateReady
		v.subtitle = fmt.Sprintf("Gói #%s", c.Sticker.PackID)
	} else {
		v.state = cardStateError
		v.subtitle = "Sticker chưa khả dụng"
	}
}

func buildVoiceCard(v *cardView, m inbox.Message, c inbox.Card, maxWidth int) {
	v.icon = "Play_24_Filled"
	v.title = "Tin nhắn thoại"
	v.w = min(maxWidth, pcVoiceMaxW)
	v.h = 64
	durMS := c.DurationMS
	if durMS == 0 && c.Voice != nil {
		durMS = c.Voice.DurationMS
	}
	if durMS > 0 {
		v.badge = formatDurationMS(durMS)
	} else {
		v.badge = "0:00"
	}
	v.subtitle = cardMediaDescription(c)
	mid := messageStateKey(m)
	voiceLink := voiceURLFromCard(c)
	if decodedWF := inlineVoice.waveformFor(mid, voiceLink); len(decodedWF) > 0 {
		v.waveform = normalizeWaveform(decodedWF, 22)
	} else if c.Voice != nil && len(c.Voice.Waveform) > 0 {
		v.waveform = normalizeWaveform(c.Voice.Waveform, 22)
	} else {
		v.waveform = syntheticWaveform(mid, 22)
		if mediaURL(voiceLink) {
			inlineVoice.requestWaveformAsync(mid, voiceLink)
		}
	}
	if mediaURL(voiceLink) {
		v.action = "play"
		v.state = cardStateReady
	} else {
		v.state = cardStateError
		v.subtitle = "Tin nhắn thoại không khả dụng"
	}

	// Expand bubble height dynamically when inline Voice-to-Text (VTT) is visible.
	if rec, ok := inlineVoiceTranscript(activeVoiceVTTThreadID(), m); ok {
		v.h += voiceVTTExtraHeight(rec, mid, v.w)
	}
}

func voiceVTTExtraHeight(rec inlineTranscript, mid string, w int) int {
	innerW := max(100, w-30)
	switch rec.Phase {
	case v2tSubmitting, v2tAwaitingResult:
		return 34
	case v2tError:
		errText := rec.Error
		if errText == "" {
			errText = rec.StatusText
		}
		lines := max(1, len(safeWrapText(errText, innerW, 3)))
		h := 16 + lines*16
		if rec.CanRetry {
			h += 24
		}
		return h
	case v2tSuccess:
		allLines := safeWrapText(rec.Text, innerW, 24)
		shown := len(allLines)
		expandable := len(allLines) > 4 || rec.IsTruncated
		if !isVTTExpanded(mid) && shown > 4 {
			shown = 4
		}
		h := 16 + max(1, shown)*17
		if expandable {
			h += 20
		}
		return h
	default:
		return 0
	}
}

// fileSVGAssetForExt maps file extensions to ALL 19 official Zalo PC
// assets/pc/File_*_48_Colored.svg icons (upstream module YT5n.getIconFromExt).
func fileSVGAssetForExt(ext string, isFolder bool) string {
	if isFolder {
		return "File_Folder_48_Colored.svg"
	}
	clean := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(ext), "."))
	switch clean {
	case "":
		return "File_Empty_48_Colored.svg"
	case "ai":
		return "File_Ai_48_Colored.svg"
	case "html", "htm", "css", "js", "ts", "jsx", "tsx", "go", "py", "java", "c", "cpp", "h", "hpp", "rs", "rb", "php", "sh", "json", "yaml", "yml", "sql", "md":
		return "File_Code_48_Colored.svg"
	case "dmg":
		return "File_Dmg_48_Colored.svg"
	case "xls", "xlsx", "csv":
		return "File_Excel_48_Colored.svg"
	case "folder":
		return "File_Folder_48_Colored.svg"
	case "gif", "jpg", "jpeg", "png", "svg", "webp", "bmp", "heic":
		return "File_Image_48_Colored.svg"
	case "m4a", "mp4", "mov", "avi", "mkv", "webm", "wmv", "flv":
		return "File_Mov_48_Colored.svg"
	case "mp3", "mpg", "wav", "flac", "aac", "ogg", "wma":
		return "File_Music_48_Colored.svg"
	case "pdf":
		return "File_Pdf_48_Colored.svg"
	case "ppt", "pptx", "key":
		return "File_Powerpoint_48_Colored.svg"
	case "psd":
		return "File_Pts_48_Colored.svg"
	case "sketch":
		return "File_Sketch_48_Colored.svg"
	case "dll", "sys", "cfg", "ini", "exe", "msi":
		return "File_System_48_Colored.svg"
	case "txt", "log", "rtf":
		return "File_Txt_48_Colored.svg"
	case "doc", "docx":
		return "File_Word_48_Colored.svg"
	case "xml":
		return "File_Xml_48_Colored.svg"
	case "rar", "zip", "7z", "tar", "gz", "bz2":
		return "File_Zip_48_Colored.svg"
	default:
		return "File_Attachment_48_Colored.svg"
	}
}

// trimPreserveExt truncates long filenames in the middle/stem while preserving
// the trailing .ext suffix (matching upstream .file-message__content-title-fileName).
func trimPreserveExt(name string, maxW, sz, style int) string {
	if name == "" || safeTextWidth(name, sz, style) <= maxW {
		return name
	}
	ext := filepath.Ext(name)
	if len(ext) == 0 || len(ext) > 8 || ext == name {
		if renderer == 0 {
			return truncateRunesSimple(name, maxW, sz)
		}
		return trim(name, maxW, sz, style)
	}
	stem := strings.TrimSuffix(name, ext)
	suffix := "…" + ext
	suffW := safeTextWidth(suffix, sz, style)
	if suffW >= maxW {
		if renderer == 0 {
			return truncateRunesSimple(name, maxW, sz)
		}
		return trim(name, maxW, sz, style)
	}
	avail := maxW - suffW
	rs := []rune(stem)
	lo, hi := 0, len(rs)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if safeTextWidth(string(rs[:mid]), sz, style) <= avail {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	if lo <= 0 {
		return suffix
	}
	return string(rs[:lo]) + suffix
}

func truncateRunesSimple(s string, maxW, sz int) string {
	charW := max(6, sz*56/100)
	maxChars := max(2, maxW/charW)
	rs := []rune(s)
	if len(rs) <= maxChars {
		return s
	}
	return string(rs[:maxChars-1]) + "…"
}

func buildFileCard(v *cardView, m inbox.Message, c inbox.Card, maxWidth int) {
	v.icon = "File_24_Filled"
	v.w = min(maxWidth, pcFileCardW)
	v.title = c.FileName
	if v.title == "" {
		v.title = c.Title
	}
	if v.title == "" {
		v.title = "Tệp đính kèm"
	}
	v.badge = strings.ToUpper(c.FileExt)
	if v.badge == "" && c.FileName != "" {
		v.badge = strings.ToUpper(strings.TrimPrefix(filepath.Ext(c.FileName), "."))
	}
	if len(v.badge) > 4 {
		v.badge = v.badge[:4]
	}
	if v.badge == "" {
		v.badge = "FILE"
	}
	v.subtitle = cardMediaDescription(c)
	if c.MIME != "" && v.subtitle == "" {
		v.subtitle = c.MIME
	}
	st := getFileTransfer(messageStateKey(m))
	// Compact upstream single-band height (73px = 12px pad + 49px band + 12px pad; no bottom CTA bar).
	v.h = 73
	if !mediaURL(c.URL) {
		v.state = cardStateError
		v.action = ""
		v.cta = ""
		v.subtitle = "Tệp chưa khả dụng"
		return
	}
	v.action = "attachment"
	switch {
	case st != nil && st.status == fileTransferDownloading:
		v.state = cardStateLoading
		v.cta = fmt.Sprintf("Đang tải %d%% · Hủy", st.progress)
	case st != nil && st.status == fileTransferDone:
		v.state = cardStateReady
		v.cta = "Mở tệp"
	case st != nil && (st.status == fileTransferError || st.status == fileTransferCancelled):
		v.state = cardStateError
		v.cta = "Thử lại"
	default:
		v.state = cardStateReady
		v.cta = "Tải xuống"
	}
}

func formatDurationMS(ms int64) string {
	if ms <= 0 {
		return "0:00"
	}
	return formatDurationSec(ms / 1000)
}

func formatDurationSec(sec int64) string {
	if sec < 0 {
		sec = 0
	}
	if sec >= 3600 {
		return fmt.Sprintf("%02d:%02d:%02d", sec/3600, (sec%3600)/60, sec%60)
	}
	return fmt.Sprintf("%d:%02d", sec/60, sec%60)
}

func normalizeWaveform(in []int, bars int) []int {
	out := make([]int, bars)
	if len(in) == 0 {
		return out
	}
	maxV := 1
	for _, v := range in {
		if v > maxV {
			maxV = v
		}
	}
	for i := 0; i < bars; i++ {
		srcIdx := i * len(in) / bars
		v := in[srcIdx]
		if v < 0 {
			v = 0
		}
		out[i] = clampInt(3+v*15/maxV, 3, 18)
	}
	return out
}

func interpolateWaveformBars(in []int, bars int) []int {
	if bars <= 0 {
		return nil
	}
	if len(in) == 0 {
		return make([]int, bars)
	}
	if len(in) == 1 {
		out := make([]int, bars)
		for i := range out {
			out[i] = clampInt(in[0], 3, 18)
		}
		return out
	}
	maxV := 1
	for _, v := range in {
		if v > maxV {
			maxV = v
		}
	}
	out := make([]int, bars)
	for i := 0; i < bars; i++ {
		pos := float64(i) * float64(len(in)-1) / float64(max(1, bars-1))
		lo := int(pos)
		hi := min(len(in)-1, lo+1)
		frac := pos - float64(lo)
		val := float64(in[lo])*(1.0-frac) + float64(in[hi])*frac
		if maxV > 22 {
			// Peak scale 0..100 -> bar height 3..18px.
			out[i] = clampInt(int(math.Round(3+val*15.0/float64(maxV))), 3, 18)
		} else {
			out[i] = clampInt(int(math.Round(val)), 3, 18)
		}
	}
	return out
}

func syntheticWaveform(seed string, bars int) []int {
	h := fnv.New32a()
	_, _ = h.Write([]byte(seed))
	s := h.Sum32()
	out := make([]int, bars)
	for i := 0; i < bars; i++ {
		s = s*1664525 + 1013904223
		env := 1.0 - math.Abs(float64(i)-float64(bars-1)/2.0)/float64(bars)
		val := int(float64(4+(s>>24)%14) * (0.55 + 0.45*env))
		out[i] = clampInt(val, 3, 18)
	}
	return out
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func cardMediaDescription(c inbox.Card) string {
	var parts []string
	if c.DurationMS > 0 {
		parts = append(parts, formatDurationMS(c.DurationMS))
	}
	if c.Size > 0 {
		size := fmt.Sprintf("%d B", c.Size)
		if c.Size >= 1<<20 {
			size = fmt.Sprintf("%.1f MB", float64(c.Size)/(1<<20))
		} else if c.Size >= 1<<10 {
			size = fmt.Sprintf("%.1f KB", float64(c.Size)/(1<<10))
		}
		parts = append(parts, size)
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, " · ")
}

func fileExtBadgeColor(ext string) uint32 {
	switch strings.ToLower(strings.TrimPrefix(ext, ".")) {
	case "doc", "docx":
		return 0x2c81c6
	case "xls", "xlsx", "csv":
		return 0x1f8b4c
	case "ppt", "pptx":
		return 0xff7351
	case "pdf":
		return 0xd93829
	case "zip", "rar", "7z", "tar", "gz":
		return 0x7c4dff
	case "mp3", "aac", "m4a", "wav", "ogg":
		return 0x00897b
	case "mp4", "mov", "avi", "mkv", "webm":
		return 0x5e35b1
	case "png", "jpg", "jpeg", "webp", "gif", "svg":
		return 0x0097a7
	default:
		return theme.accent
	}
}

// drawPreviewRounded renders a cached *tex with crisp AA per-corner rounding
// [tl, tr, br, bl] via paint.go's drawRoundedTex helper (P6A-02).
func drawPreviewRounded(t *tex, x, y, w, h, tl, tr, br, bl int, cover bool) {
	if t == nil || w < 1 || h < 1 || t.w < 1 || t.h < 1 || renderer == 0 {
		return
	}
	drawRoundedTex(t, x, y, w, h, tl, tr, br, bl, cover)
}

func drawPreviewCoverRounded(t *tex, x, y, w, h, tl, tr, br, bl int) {
	drawPreviewRounded(t, x, y, w, h, tl, tr, br, bl, true)
}

func drawPreviewCover(t *tex, x, y, w, h int) {
	if t == nil || w < 1 || h < 1 || t.w < 1 || t.h < 1 || renderer == 0 {
		return
	}
	t.frame = frame
	sw, sh := t.w, t.h
	sx, sy := 0, 0
	if sw*h > sh*w {
		nw := max(1, sh*w/h)
		sx = (sw - nw) / 2
		sw = nw
	} else {
		nh := max(1, sw*h/w)
		sy = (sh - nh) / 2
		sh = nh
	}
	src := rr(int(t.src.X)+sx, int(t.src.Y)+sy, sw, sh)
	dst := rr(x, y, w, h)
	check(api.SetTextureColorMod(t.id, 255, 255, 255))
	check(api.RenderCopy(renderer, t.id, &src, &dst))
}

func drawPreviewFrame(t *tex, frameIdx, totalFrames, x, y, w, h int) {
	if t == nil || w < 1 || h < 1 || t.w < 1 || t.h < 1 || renderer == 0 {
		return
	}
	t.frame = frame
	if totalFrames > 1 && t.w >= t.h*totalFrames {
		fw := t.w / totalFrames
		idx := frameIdx % totalFrames
		src := rr(int(t.src.X)+idx*fw, int(t.src.Y), fw, t.h)
		dst := stickerContainRect(x, y, w, h, fw, t.h)
		check(api.SetTextureColorMod(t.id, 255, 255, 255))
		check(api.RenderCopy(renderer, t.id, &src, &dst))
		return
	}
	dst := stickerContainRect(x, y, w, h, t.w, t.h)
	check(api.SetTextureColorMod(t.id, 255, 255, 255))
	check(api.RenderCopy(renderer, t.id, &t.src, &dst))
}

// drawCardFrame renders a rounded message card surface using the unified
// smooth bubble shadow helper in paint.go (P6A-07).
func drawCardFrame(x, y, w, h, r int, bg uint32) {
	drawBubbleShadow(x, y, w, h, r)
	box(x, y, w, h, r, bg)
}

func drawMediaLoadingRing(cx, cy, radius int, col uint32) {
	if radius < 4 || renderer == 0 {
		return
	}
	// Smooth 8-dot circular preloader ring matching upstream Hz ring spinner.
	phase := float64(time.Now().UnixMilli()%960) / 960.0 * 2 * math.Pi
	for i := 0; i < 8; i++ {
		ang := phase + float64(i)*(2*math.Pi/8.0)
		dx := int(math.Round(math.Cos(ang) * float64(radius)))
		dy := int(math.Round(math.Sin(ang) * float64(radius)))
		alpha := uint8(60 + i*26)
		circleAlpha(cx+dx-2, cy+dy-2, 4, col, alpha)
	}
}

func currentThreadBlockSharing() bool {
	if groups == nil || selected < 0 || selected >= len(groups.rows) {
		return false
	}
	return blockSharingActive(groups.rows[selected].ID)
}

func (v *cardView) draw(x, y, w int) {
	if v == nil || renderer == 0 {
		return
	}
	if w <= 0 {
		w = v.w
	}
	cp := cardColors()

	if v.recalled || v.expired {
		v.drawTombstone(x, y, w, cp)
		return
	}
	if v.action == "stickerset" {
		v.drawStickerSetRecommend(x, y, w, cp)
		return
	}

	switch v.card.Type {
	case model.MsgTypePhoto, inbox.MsgTypeDoodle:
		if len(v.albumTiles) > 0 {
			v.drawAlbum(x, y, w, cp)
			return
		}
		v.drawPhoto(x, y, w, cp)
	case inbox.MsgTypePhotoGroup:
		if len(v.albumTiles) > 0 {
			v.drawAlbum(x, y, w, cp)
		} else {
			v.drawPhoto(x, y, w, cp)
		}
	case model.MsgTypeVideo:
		v.drawVideo(x, y, w, cp)
	case model.MsgTypeGIF:
		v.drawGIF(x, y, w, cp)
	case model.MsgTypeSticker:
		v.drawSticker(x, y, w, cp)
	case model.MsgTypeVoice:
		v.drawVoice(x, y, w, cp)
	case model.MsgTypeFile:
		v.drawFile(x, y, w, cp)
	case model.MsgTypeLink:
		v.drawLink(x, y, w, cp)
	case model.MsgTypeContact:
		v.drawContact(x, y, w, cp)
	case model.MsgTypeLocation:
		v.drawLocation(x, y, w, cp)
	case inbox.MsgTypePoll:
		v.drawPoll(x, y, w, cp)
	case inbox.MsgTypeReminder, inbox.MsgTypeReminderDone:
		v.drawReminder(x, y, w, cp)
	case inbox.MsgTypeNotePin, inbox.MsgTypePinEvent, inbox.MsgTypeTopicEvent:
		v.drawNotePin(x, y, w, cp)
	case inbox.MsgTypeProduct, inbox.MsgTypeCatalogProd:
		v.drawProduct(x, y, w, cp)
	case inbox.MsgTypeTransfer, inbox.MsgTypeTransferCard:
		v.drawTransfer(x, y, w, cp)
	case inbox.MsgTypeForward, inbox.MsgTypeShareForward, inbox.MsgTypeMultiForward:
		v.drawForward(x, y, w, cp)
	case inbox.MsgTypeGroupEvent, inbox.MsgTypeInfoChat, inbox.MsgTypeKickGroup, inbox.MsgTypeDisbandGroup:
		v.drawSystemEvent(x, y, w, cp)
	case inbox.MsgTypeCall:
		v.drawCall(x, y, w, cp)
	case inbox.MsgTypeOA, inbox.MsgTypeZinstant, inbox.MsgTypeZinstantV2, inbox.MsgTypeECard:
		v.drawTemplate(x, y, w, cp)
	default:
		v.drawUnknown(x, y, w, cp)
	}
}

func photoUseCoverFit(srcW, srcH, boxW, boxH int) bool {
	if srcW <= 0 || srcH <= 0 || boxW <= 0 || boxH <= 0 {
		return false
	}
	// Permit only rounding to the next pixel. A 12% tolerance can remove
	// an entire column of text from the edge of a desktop screenshot.
	return absInt(srcW*boxH-srcH*boxW) <= max(srcW, srcH)
}

// Preserve the whole photo inside a minimum-size bubble. Passing cover=false
// alone to the generic rounded renderer stretches both axes to the given box.
func drawPhotoPreview(t *tex, x, y, w, h, tl, tr, br, bl int, cover bool) {
	if !cover && t != nil && t.w > 0 && t.h > 0 && w > 0 && h > 0 {
		if t.w*h > t.h*w {
			fit := max(1, (t.h*w+t.w/2)/t.w)
			y += (h - fit) / 2
			h = fit
		} else {
			fit := max(1, (t.w*h+t.h/2)/t.h)
			x += (w - fit) / 2
			w = fit
		}
	}
	drawPreviewRounded(t, x, y, w, h, tl, tr, br, bl, cover)
}

// The error overlay owns the click before the surrounding photo or album.
// Otherwise the viewer opens instead of retrying this tile, or a missing
// album child falls through to the first picture in the group.
func drawFailedPhoto(m inbox.Message, c inbox.Card, index, x, y, w, h int, cp cardPalette) {
	label, retry := photoPreviewFailure(m, c, index >= 0)
	if m.LocalID != "" && online != nil {
		label, retry = "Không gửi được ảnh", true
	}
	if c.Type == model.MsgTypeVideo {
		label, retry = "Video chưa khả dụng", false
	}
	cx, cy := x+w/2, y+h/2
	action, icon := "media_unavailable", "PhotoFailed_24_Line"
	if retry {
		action, icon = "media_retry", "Download-bold_24_Filled"
	}
	wide := w >= 142 && h >= 92
	if wide {
		cy -= 11
		if retry {
			cy -= 11
		}
	} else if retry && w >= 60 && h >= 54 {
		cy -= 10
	}
	ico(icon, cx, cy, min(24, min(w, h)/2), cp.sub)
	if wide {
		center(cx, cy+23, 12, trim(label, w-12, 12, 0), cp.sub, 0)
	}
	if retry && w >= 60 && h >= 54 {
		textY := cy + 22
		if wide {
			textY += 21
		}
		center(cx, textY, 12, "Thử lại", cp.accent, 1)
	}
	recordCardHit(cardSubHit{x: x, y: y, w: w, h: h, msg: m, action: action, index: index})
}

func (v *cardView) drawPhoto(x, y, w int, cp cardPalette) {
	mh := max(60, v.mediaH)
	const imgR = 6
	hasCaption := len(v.captionLines) > 0
	if hasCaption {
		drawCardFrame(x, y, w, v.h, imgR, cardBubbleBg(v.own))
	} else {
		drawCardFrame(x, y, w, mh, imgR, theme.tile)
	}
	br, bl := imgR, imgR
	if hasCaption {
		br, bl = 0, 0
	}
	if v.preview != nil {
		useCover := photoUseCoverFit(v.preview.w, v.preview.h, w, mh)
		drawPhotoPreview(v.preview, x, y, w, mh, imgR, imgR, br, bl, useCover)
	} else if v.state == cardStateError {
		drawFailedPhoto(v.msg, v.card, -1, x, y, w, mh, cp)
	} else if thumb := pendingPhotoPlaceholder(v.card); thumb != nil {
		drawPhotoPreview(thumb, x, y, w, mh, imgR, imgR, br, bl, photoUseCoverFit(thumb.w, thumb.h, w, mh))
		drawMediaLoadingRing(x+w/2, y+mh/2, 12, cp.accent)
	} else {
		drawMediaLoadingRing(x+w/2, y+mh/2-8, 12, cp.accent)
		center(x+w/2, y+mh/2+18, 12, "Đang tải ảnh…", cp.sub, 0)
	}

	picking := groups != nil && groups.picking()
	// Exact Zalo PC .img-msg-v2__hdb HD badge (26x16, r=4, top-left 4px,5px), hidden in multi-select.
	if v.badge == "HD" && !picking && v.state != cardStateError {
		box(x+4, y+5, 26, 16, 4, cp.hdBadgeBg)
		center(x+17, y+13, 10, "HD", cp.hdBadgeFg, 1)
	}

	if v.action == "photo" && v.state != cardStateError {
		recordCardHit(cardSubHit{x: x, y: y, w: w, h: mh, msg: v.msg, action: "photo"})
		// Hover-only rounded corner Forward & Download actions (never permanently stamped!).
		hovered := timelinePointHovered(x, y, w, mh)
		if hovered && !picking && !currentThreadBlockSharing() && w >= 100 && mh >= 64 {
			btnY := y + mh - 32
			canDL := mediaURL(v.card.URL) || mediaURL(v.card.HDURL)
			if canDL {
				dlX := x + w - 32
				boxAlpha(dlX, btnY, 26, 26, 6, 0x000000, 150)
				ico("Download_24_Line", dlX+13, btnY+13, 14, white)
				recordCardHit(cardSubHit{x: dlX, y: btnY, w: 26, h: 26, msg: v.msg, action: "photo_download"})
			}
			fwdX := x + w - 32
			if canDL {
				fwdX = x + w - 62
			}
			if fwdX >= x+6 {
				boxAlpha(fwdX, btnY, 26, 26, 6, 0x000000, 150)
				ico("Share_24_Filled", fwdX+13, btnY+13, 14, white)
				recordCardHit(cardSubHit{x: fwdX, y: btnY, w: 26, h: 26, msg: v.msg, action: "media_forward"})
			}
		}
	}

	if hasCaption {
		v.drawCaptionFooter(x, y+mh, w, cp)
	}
}

func (v *cardView) drawCaptionFooter(x, topY, w int, cp cardPalette) {
	cy := topY + 15
	for _, line := range v.captionLines {
		drawCaptionLineWithLinks(v.msg, line, x+12, cy, max(40, w-24), cp)
		cy += 19
	}
	if v.captionHasTime && v.msg.At > 0 {
		str(x+12, cy+2, 12, time.UnixMilli(v.msg.At).Format("15:04"), theme.bubbleTime, 0)
	}
}

func drawCaptionLineWithLinks(m inbox.Message, line string, x, cy, maxW int, cp cardPalette) {
	// Fast path when no URL/phone-like character exists in caption line.
	if !strings.ContainsAny(line, ".:@/0123456789+") {
		str(x, cy, 14, trim(line, maxW, 14, 0), cp.fg, 0)
		return
	}
	words := strings.SplitAfter(line, " ")
	tx := x
	rightEdge := x + maxW
	msgKey := messageStateKey(m)
	for _, tok := range words {
		if tx >= rightEdge {
			break
		}
		if pref, linkText, suff, target, ok := extractInlineLinkToken(strings.TrimSuffix(tok, " ")); ok {
			trailingSpace := ""
			if strings.HasSuffix(tok, " ") {
				trailingSpace = " "
			}
			if pref != "" {
				pw := safeTextWidth(pref, 14, 0)
				str(tx, cy, 14, pref, cp.fg, 0)
				tx += pw
			}
			shownLink, truncated := truncateInlineLinkDisplay(linkText)
			lw := safeTextWidth(shownLink, 14, 0)
			if tx+lw > rightEdge {
				shownLink = trim(shownLink, max(20, rightEdge-tx), 14, 0)
				lw = safeTextWidth(shownLink, 14, 0)
			}
			str(tx, cy, 14, shownLink, cp.accent, 0)
			if timelinePointHovered(tx, cy-8, lw, 18) {
				fill(tx, cy+8, lw, 1, cp.accent)
				if truncated || utf8.RuneCountInString(target) > 120 {
					setTooltipHover("msglink:"+msgKey+":"+target, target, rr(tx, cy-8, lw, 18), time.Now())
				}
			}
			recordCardHit(cardSubHit{x: tx, y: cy - 8, w: lw, h: 18, msg: m, action: "link", data: target})
			tx += lw
			rest := suff + trailingSpace
			if rest != "" && tx < rightEdge {
				str(tx, cy, 14, rest, cp.fg, 0)
				tx += safeTextWidth(rest, 14, 0)
			}
			continue
		}
		tw := safeTextWidth(tok, 14, 0)
		if tx+tw > rightEdge {
			tok = trim(tok, max(20, rightEdge-tx), 14, 0)
			tw = safeTextWidth(tok, 14, 0)
		}
		str(tx, cy, 14, tok, cp.fg, 0)
		tx += tw
	}
}

func (v *cardView) drawAlbum(x, y, w int, cp cardPalette) {
	gridH := max(60, v.mediaH)
	hasCaption := len(v.captionLines) > 0
	picking := groups != nil && groups.picking()
	blockShare := currentThreadBlockSharing()

	// Album grid itself is frameless (no bubble chrome behind inter-tile gaps).
	for i := range v.albumTiles {
		t := &v.albumTiles[i]
		tx, ty := x+t.x, y+t.y
		if tx+t.w <= 0 || ty+t.h <= 0 || tx >= W || ty >= H {
			continue
		}
		if hasActiveClip {
			visible := intersectRect(activeClip, rr(tx, ty, t.w, t.h))
			if visible.W <= 0 || visible.H <= 0 {
				continue
			}
		}
		tileR := max(t.rTL, max(t.rTR, max(t.rBR, t.rBL)))
		box(tx, ty, t.w, t.h, tileR, theme.tile)
		if t.recalled {
			box(tx, ty, t.w, t.h, tileR, cp.surfaceDisabled)
			center(tx+t.w/2, ty+t.h/2, 11, "Đã thu hồi", cp.undoText, 0)
			continue
		}
		// Preview textures belong to the current SDL renderer and frame.
		// Keep them out of the reusable layout, even after a resize.
		tile := *t
		t = &tile
		parentMsg := inbox.Message{}
		if v.card.Type == inbox.MsgTypePhotoGroup && t.index >= 0 && t.index < len(v.card.Items) {
			// A synthetic child has a display-only ID. The saved copy belongs
			// to the real album row and this child's exact source URL.
			parentMsg = v.msg
			t.preparePreviewFor(parentMsg)
		} else {
			t.preparePreview()
		}
		if t.preview != nil {
			drawPhotoPreview(t.preview, tx, ty, t.w, t.h, t.rTL, t.rTR, t.rBR, t.rBL, !t.contain)
		} else if t.failed {
			drawFailedPhoto(t.msg, t.card, t.index, tx, ty, t.w, t.h, cp)
			continue
		} else if thumb := pendingPhotoPlaceholder(t.card); thumb != nil {
			drawPhotoPreview(thumb, tx, ty, t.w, t.h, t.rTL, t.rTR, t.rBR, t.rBL, !t.contain)
			if t.loading {
				drawMediaLoadingRing(tx+t.w/2, ty+t.h/2, min(10, min(t.w, t.h)/5), cp.accent)
			}
		} else if t.loading {
			drawMediaLoadingRing(tx+t.w/2, ty+t.h/2, min(10, min(t.w, t.h)/5), cp.accent)
		}

		if t.isHD && !picking && t.w >= 48 && t.moreCount == 0 {
			box(tx+4, ty+4, 21, 14, 3, cp.hdBadgeBg)
			center(tx+14, ty+11, 10, "HD", cp.hdBadgeFg, 1)
		}
		if t.isVideo && t.moreCount == 0 {
			pSz := min(34, max(22, min(t.w, t.h)/2))
			if !drawPCAsset("Play-Circle-Opacity.svg", tx+t.w/2-pSz/2, ty+t.h/2-pSz/2, pSz, pSz) {
				circleAlpha(tx+t.w/2-pSz/2, ty+t.h/2-pSz/2, pSz, 0x000000, 115)
				ico("Play_24_Filled", tx+t.w/2+1, ty+t.h/2, max(12, pSz/2), white)
			}
			if t.card.DurationMS > 0 && t.w >= 54 {
				dur := formatDurationMS(t.card.DurationMS)
				dw := safeTextWidth(dur, 11, 1) + 8
				boxAlpha(tx+4, ty+4, dw, 16, 3, 0x000000, 155)
				str(tx+8, ty+12, 11, dur, white, 1)
			}
		}
		if t.moreCount > 0 {
			boxAlpha(tx, ty, t.w, t.h, tileR, 0x000000, 140)
			center(tx+t.w/2, ty+t.h/2, 20, fmt.Sprintf("+%d", t.moreCount), white, 1)
		}

		// Per-tile multi-select checkbox overlay when picking.
		if picking && t.msg.ID != "" {
			sel := groups.isSelected(t.msg.ID)
			cbIco := "ic_checkbox_circle_normal"
			var cbCol uint32 = white
			if sel {
				boxAlpha(tx, ty, t.w, t.h, tileR, theme.accent, 50)
				cbIco, cbCol = "ic_checkbox_circle_selected", theme.accent
			}
			circleAlpha(tx+t.w-22, ty+4, 18, 0x000000, 90)
			ico(cbIco, tx+t.w-13, ty+13, 16, cbCol)
		}

		recordCardHit(cardSubHit{
			x: tx, y: ty, w: t.w, h: t.h,
			msg:       t.msg,
			parentMsg: parentMsg,
			action:    "album_photo",
			index:     t.index,
			album:     v.albumMsgs,
		})

		// Hover-only per-tile Forward & Download buttons (never shown unhovered).
		if !picking && !blockShare && t.moreCount == 0 && t.w >= 68 && t.h >= 68 && timelinePointHovered(tx, ty, t.w, t.h) {
			btnY := ty + t.h - 28
			canDL := mediaURL(t.card.URL) || mediaURL(t.card.HDURL) || mediaURL(t.card.OriginalURL)
			if canDL {
				dlX := tx + t.w - 28
				boxAlpha(dlX, btnY, 24, 24, 6, 0x000000, 150)
				ico("Download_24_Line", dlX+12, btnY+12, 13, white)
				recordCardHit(cardSubHit{x: dlX, y: btnY, w: 24, h: 24, msg: t.msg, parentMsg: parentMsg, index: t.index, album: v.albumMsgs, action: "photo_download"})
			}
			fwdX := tx + t.w - 28
			if canDL {
				fwdX = tx + t.w - 54
			}
			if fwdX >= tx+4 {
				boxAlpha(fwdX, btnY, 24, 24, 6, 0x000000, 150)
				ico("Share_24_Filled", fwdX+12, btnY+12, 13, white)
				recordCardHit(cardSubHit{x: fwdX, y: btnY, w: 24, h: 24, msg: t.msg, action: "media_forward"})
			}
		}
	}

	if hasCaption {
		capTop := y + gridH + 4
		capH := max(30, v.h-gridH-4)
		drawCardFrame(x, capTop, w, capH, cardR, cardBubbleBg(v.own))
		v.drawCaptionFooter(x, capTop, w, cp)
	}
}

func (v *cardView) drawVideo(x, y, w int, cp cardPalette) {
	mh := max(90, v.mediaH)
	const vidR = 6
	hasCaption := len(v.captionLines) > 0
	if hasCaption {
		drawCardFrame(x, y, w, v.h, vidR, cardBubbleBg(v.own))
	} else {
		drawCardFrame(x, y, w, mh, vidR, 0x18202a)
	}
	br, bl := vidR, vidR
	if hasCaption {
		br, bl = 0, 0
	}
	if v.preview != nil {
		drawPreviewRounded(v.preview, x, y, w, mh, vidR, vidR, br, bl, true)
	} else if thumb := pendingPhotoPlaceholder(v.card); thumb != nil && v.state != cardStateError {
		drawPreviewRounded(thumb, x, y, w, mh, vidR, vidR, br, bl, true)
	} else {
		box(x, y, w, mh, vidR, 0x1b2430)
	}

	hovered := timelinePointHovered(x, y, w, mh)
	picking := groups != nil && groups.picking()
	if v.state == cardStateError {
		boxAlpha(x, y, w, mh, vidR, 0x000000, 90)
		ico("VideoFailed_24_Line", x+w/2, y+mh/2-10, 28, white)
		center(x+w/2, y+mh/2+16, 12, "Video chưa khả dụng", white, 0)
	} else {
		// Full-poster subtle scrim + hover darken (CSS .video-message__background-overlay).
		scrimAlpha := uint8(28)
		if hovered {
			scrimAlpha = 64
		}
		boxAlpha(x, y, w, mh, vidR, 0x000000, scrimAlpha)

		// Centered 40x40 translucent play button (Play-Circle-Opacity.svg) or loading ring.
		if v.state == cardStateLoading {
			circleAlpha(x+w/2-20, y+mh/2-20, 40, 0x000000, 125)
			drawMediaLoadingRing(x+w/2, y+mh/2, 12, white)
		} else {
			if !drawPCAsset("Play-Circle-Opacity.svg", x+w/2-20, y+mh/2-20, 40, 40) {
				circleAlpha(x+w/2-20, y+mh/2-20, 40, 0x000000, 115)
				ico("Play_24_Filled", x+w/2+2, y+mh/2, 20, white)
			}
		}

		// Top-left rounded duration pill (.video-message__floaty-duration-wrapper: top 6, left 6, h 18, r 3).
		if v.badge != "" {
			dw := safeTextWidth(v.badge, 12, 1) + 10
			boxAlpha(x+6, y+6, dw, 18, 3, 0x000000, 155)
			str(x+11, y+15, 12, v.badge, white, 1)
		}

		recordCardHit(cardSubHit{x: x, y: y, w: w, h: mh, msg: v.msg, action: "play"})

		// Hover-only Forward & Download corner actions.
		if hovered && !picking && !currentThreadBlockSharing() && w >= 110 && mh >= 80 {
			btnY := y + mh - 32
			if mediaURL(v.card.URL) {
				dlX := x + w - 32
				boxAlpha(dlX, btnY, 26, 26, 6, 0x000000, 150)
				ico("Download_24_Line", dlX+13, btnY+13, 14, white)
				recordCardHit(cardSubHit{x: dlX, y: btnY, w: 26, h: 26, msg: v.msg, action: "photo_download"})
				fwdX := x + w - 62
				if fwdX >= x+6 {
					boxAlpha(fwdX, btnY, 26, 26, 6, 0x000000, 150)
					ico("Share_24_Filled", fwdX+13, btnY+13, 14, white)
					recordCardHit(cardSubHit{x: fwdX, y: btnY, w: 26, h: 26, msg: v.msg, action: "media_forward"})
				}
			}
		}
	}

	if hasCaption {
		v.drawCaptionFooter(x, y+mh, w, cp)
	}
}

func (v *cardView) drawGIF(x, y, w int, cp cardPalette) {
	mh := max(80, v.mediaH)
	const gifR = 8
	drawCardFrame(x, y, w, mh, gifR, theme.tile)
	paused := v.gifPaused || isGIFPaused(messageStateKey(v.msg))

	drawn := false
	if v.gifURL != "" {
		if canvas, gen, ok := timelineGIFCanvas(v.gifURL); ok && canvas != nil {
			drawRoundedDynamicNRGBA("gif:"+v.gifURL, gen, canvas, x, y, w, mh, gifR, gifR, gifR, gifR, true)
			drawn = true
		}
	}
	if !drawn && v.preview != nil {
		drawPreviewRounded(v.preview, x, y, w, mh, gifR, gifR, gifR, gifR, true)
		drawn = true
	}

	if drawn {
		if paused {
			boxAlpha(x, y, w, mh, gifR, 0x000000, 80)
			circleAlpha(x+w/2-18, y+mh/2-18, 36, 0x000000, 140)
			ico("Play_24_Filled", x+w/2+1, y+mh/2, 18, white)
		}
	} else if v.state == cardStateError {
		ico("PhotoFailed_24_Line", x+w/2, y+mh/2-14, 24, cp.sub)
		center(x+w/2, y+mh/2+10, 12, "GIF chưa khả dụng", cp.sub, 0)
		if mediaURL(v.card.AnimURL) || mediaURL(v.card.URL) || mediaURL(v.card.Thumbnail) {
			box(x+w/2-34, y+mh/2+24, 68, 22, 11, cp.surface)
			center(x+w/2, y+mh/2+35, 12, "Thử lại", cp.accent, 1)
			recordCardHit(cardSubHit{x: x + w/2 - 34, y: y + mh/2 + 24, w: 68, h: 22, msg: v.msg, action: "media_retry"})
		}
		return
	} else {
		drawMediaLoadingRing(x+w/2, y+mh/2-8, 12, cp.accent)
		center(x+w/2, y+mh/2+18, 12, "Đang tải GIF…", cp.sub, 0)
	}

	// Frameless GIF with ZERO permanent "GIF" badge and ZERO permanent Play/Pause box.
	if v.action == "photo" {
		recordCardHit(cardSubHit{x: x, y: y, w: w, h: mh, msg: v.msg, action: "photo"})
		hovered := timelinePointHovered(x, y, w, mh)
		if (hovered || paused) && w >= 88 && mh >= 64 {
			btnX, btnY := x+w-32, y+mh-32
			boxAlpha(btnX, btnY, 26, 26, 6, 0x000000, 145)
			toggleIco := "Pause_24_Filled"
			if paused {
				toggleIco = "Play_24_Filled"
			}
			ico(toggleIco, btnX+13, btnY+13, 14, white)
			recordCardHit(cardSubHit{x: btnX, y: btnY, w: 26, h: 26, msg: v.msg, action: "gif_toggle"})
		}
	}
}

func (v *cardView) drawSticker(x, y, w int, cp cardPalette) {
	side := min(w, v.h)
	sc := v.card.Sticker
	hovered := timelinePointHovered(x, y, side, side)
	if sc != nil {
		now := time.Now()
		if timelineStickerHoverAndSync(sc, hovered, now, &v.preview, &v.stickerSrc, &v.stickerAnim) {
			v.state = cardStateReady
		}
	}
	if v.preview != nil {
		v.preview.frame = frame
		if v.stickerSrc.W > 0 && v.stickerSrc.H > 0 {
			src := v.stickerSrc
			dst := stickerContainRect(x, y, side, side, int(src.W), int(src.H))
			check(api.SetTextureColorMod(v.preview.id, 255, 255, 255))
			check(api.RenderCopy(renderer, v.preview.id, &src, &dst))
		} else if sc != nil && sc.Animated && sc.TotalFrames > 1 && isHorizontalSpriteStrip(v.preview.w, v.preview.h, sc.TotalFrames) {
			dur := sc.FrameDurationMS
			if dur < 30 {
				dur = 100
			}
			frameIdx := int((time.Now().UnixMilli() / int64(dur)) % int64(sc.TotalFrames))
			drawPreviewFrame(v.preview, frameIdx, sc.TotalFrames, x, y, side, side)
		} else {
			dst := stickerContainRect(x, y, side, side, v.preview.w, v.preview.h)
			check(api.SetTextureColorMod(v.preview.id, 255, 255, 255))
			check(api.RenderCopy(renderer, v.preview.id, &v.preview.src, &dst))
		}
		// Zero improvised "Động"/"FX" corner badges (official Zalo PC renders clean frameless stickers).
	} else {
		// Frameless 80% centered loading skeleton (no heavy bubble border).
		pad := side / 10
		box(x+pad, y+pad, side-2*pad, side-2*pad, 12, theme.tile)
		if v.state == cardStateError {
			ico(v.icon, x+side/2, y+side/2-10, 28, cp.sub)
			center(x+side/2, y+side/2+20, 11, "Chưa tải được", cp.sub, 0)
		} else {
			ico(v.icon, x+side/2, y+side/2, 32, cp.soft)
		}
	}
	if v.action == "sticker" {
		recordCardHit(cardSubHit{x: x, y: y, w: side, h: side, msg: v.msg, action: "sticker"})
	}
}

func (v *cardView) drawVoice(x, y, w int, cp cardPalette) {
	mid := messageStateKey(v.msg)
	now := time.Now()
	fallbackDur := voiceDurationFromCard(v.card)
	snap := inlineVoice.snapshot(mid, fallbackDur, now)
	voiceLink := voiceURLFromCard(v.card)
	unavailable := v.state == cardStateError || !mediaURL(voiceLink)

	// 1. Play/Pause/Replay/Loading circular button (40x40 at x+8, y+10).
	btnX, btnY := x+8, y+10
	btnColor := cp.voiceBtnBg
	if unavailable {
		btnColor = cp.soft
	}
	box(btnX, btnY, 40, 40, 20, btnColor)
	switch {
	case unavailable:
		ico("Mic-off_24_Filled", btnX+20, btnY+20, 18, white)
	case snap.state == inlineVoiceLoading:
		drawMediaLoadingRing(btnX+20, btnY+20, 10, white)
	case snap.state == inlineVoicePlaying:
		ico("Pause_24_Filled", btnX+20, btnY+20, 18, white)
	case snap.state == inlineVoiceEnded:
		ico("ReplayBtn_24_Filled", btnX+20, btnY+20, 18, white)
	default:
		ico("Play_24_Filled", btnX+21, btnY+20, 18, white)
	}
	if v.action == "play" && !unavailable {
		recordCardHit(cardSubHit{x: btnX, y: btnY, w: 40, h: 40, msg: v.msg, action: "voice_toggle"})
	}

	// 2. Waveform track (177px wide at w=265: x+52..x+229, 3px bars + 3px gaps + 3px playhead).
	vttBtnX, vttBtnY := x+w-30, y+10
	waveX := x + 52
	waveW := max(40, vttBtnX-6-waveX)
	waveMidY := y + 23
	if unavailable {
		str(waveX, y+22, 13, trim("Tin nhắn thoại không khả dụng", max(60, w-64), 13, 0), cp.sub, 0)
		str(waveX, y+42, 11, v.badge, cp.soft, 0)
		return
	}

	rawPeaks := inlineVoice.waveformFor(mid, voiceLink)
	if len(rawPeaks) == 0 {
		rawPeaks = v.waveform
	}
	if len(rawPeaks) == 0 {
		rawPeaks = syntheticWaveform(mid, inlineVoiceWaveBuckets)
	}
	const barW = 3
	const barPitch = 6 // 3px bar + 3px gap
	barCount := max(10, waveW/barPitch)
	bars := interpolateWaveformBars(rawPeaks, barCount)
	playedPx := int(math.Round(snap.progress * float64(waveW)))
	for i, bh := range bars {
		bx := waveX + i*barPitch
		if bx+barW > waveX+waveW {
			break
		}
		col := cp.voiceWaveIdle
		if (bx - waveX + barW/2) <= playedPx {
			col = cp.voiceWaveActive
		}
		box(bx, waveMidY-bh/2, barW, bh, 1, col)
	}
	// 3px vertical playhead cursor matching upstream --accent-blue-icon-bold.
	if snap.progress > 0 || snap.state == inlineVoicePlaying || snap.state == inlineVoicePaused {
		cursorX := waveX + clampInt(playedPx-1, 0, max(0, waveW-3))
		box(cursorX, waveMidY-11, 3, 22, 1, cp.accent)
	}
	recordCardHit(cardSubHit{x: waveX, y: y + 8, w: waveW, h: 28, msg: v.msg, action: "voice_seek"})

	// 3. Inline VTT toggle button (VoiceToText_PR_24_Line / Chevron_Up_24_Line).
	vttRec, hasVTT := inlineVoiceTranscript(activeVoiceVTTThreadID(), v.msg)
	vttBg := theme.vttBtnBg
	if timelinePointHovered(vttBtnX, vttBtnY, 24, 24) {
		vttBg = theme.vttBtnHover
	}
	box(vttBtnX, vttBtnY, 24, 24, 12, vttBg)
	vttIco := "VoiceToText_PR_24_Line"
	if hasVTT {
		vttIco = "Chevron_Up_24_Line"
	}
	ico(vttIco, vttBtnX+12, vttBtnY+12, 15, cp.accent)
	recordCardHit(cardSubHit{x: vttBtnX, y: vttBtnY, w: 24, h: 24, msg: v.msg, action: "voice_vtt_toggle"})

	// 4. Meta row below waveform: live elapsed/total mm:ss · cloud status + 1x/1.5x/2x speed pill.
	metaY := y + 48
	durText := v.badge
	if (snap.state == inlineVoicePlaying || snap.state == inlineVoicePaused) && snap.position > 0 {
		durText = formatDurationMS(snap.position.Milliseconds())
		if snap.duration > 0 {
			durText += " / " + formatDurationMS(snap.duration.Milliseconds())
		}
	} else if snap.duration > 0 {
		durText = formatDurationMS(snap.duration.Milliseconds())
	}
	str(waveX, metaY, 12, durText, cp.sub, 0)
	durW := safeTextWidth(durText, 12, 0)
	cloudX := waveX + durW + 6
	if cloudX+14 < x+w-46 {
		if !drawPCAsset("on-cloud.svg", cloudX, metaY-6, 12, 12) {
			ico("Cloud_24_Line", cloudX+6, metaY, 12, cp.soft)
		}
	}

	// Compact 1x / 1.5x / 2x playback speed pill.
	spdLbl := voiceSpeedLabel(snap.speed)
	spdW := max(30, safeTextWidth(spdLbl, 11, 1)+10)
	spdX := x + w - 8 - spdW
	spdY := metaY - 9
	spdBg := cp.surfaceSubtle
	if snap.speed > 1.01 || timelinePointHovered(spdX, spdY, spdW, 18) {
		spdBg = theme.btnTonal
	}
	box(spdX, spdY, spdW, 18, 9, spdBg)
	center(spdX+spdW/2, metaY, 11, spdLbl, cp.accent, 1)
	recordCardHit(cardSubHit{x: spdX, y: spdY, w: spdW, h: 18, msg: v.msg, action: "voice_speed"})

	// 5. Expanded inline Voice-to-Text block directly inside the voice bubble.
	if hasVTT {
		v.drawInlineVoiceVTT(x, y+62, w, vttRec, mid, cp)
	}
}

func (v *cardView) drawInlineVoiceVTT(x, topY, w int, rec inlineTranscript, mid string, cp cardPalette) {
	fill(x+10, topY, w-20, 1, cp.divider)
	innerX := x + 18
	innerW := max(80, w-28)
	barH := max(18, v.h-(topY-0))
	_ = barH

	switch rec.Phase {
	case v2tSubmitting, v2tAwaitingResult:
		// Animated 3-dot wave (upstream doWave) + status text.
		phase := float64(time.Now().UnixMilli()%900) / 900.0 * 2 * math.Pi
		for i := 0; i < 3; i++ {
			dy := int(math.Round(math.Sin(phase-float64(i)*0.9) * 2.5))
			circle(x+14+i*7, topY+15+dy, 4, cp.accent)
		}
		statusTxt := rec.StatusText
		if statusTxt == "" {
			statusTxt = "Đang nhận dạng giọng nói…"
		}
		str(x+40, topY+17, 12, trim(statusTxt, max(40, w-50), 12, 0), cp.sub, 0)

	case v2tError:
		errText := rec.Error
		if errText == "" {
			errText = rec.StatusText
		}
		lines := safeWrapText(errText, innerW, 3)
		fill(x+12, topY+8, 2, max(16, len(lines)*16), cp.errRed)
		cy := topY + 14
		for _, l := range lines {
			str(innerX, cy, 12, l, cp.errRed, 0)
			cy += 16
		}
		if rec.CanRetry {
			box(innerX, cy, 64, 20, 10, theme.btnTonal)
			center(innerX+32, cy+10, 11, "Thử lại", cp.accent, 1)
			recordCardHit(cardSubHit{x: innerX, y: cy, w: 64, h: 20, msg: v.msg, action: "voice_vtt_retry"})
		}

	case v2tSuccess:
		allLines := safeWrapText(rec.Text, innerW, 24)
		expanded := isVTTExpanded(mid)
		expandable := len(allLines) > 4 || rec.IsTruncated
		shown := allLines
		if !expanded && len(shown) > 4 {
			shown = shown[:4]
		}
		fill(x+12, topY+8, 2, max(16, len(shown)*17), cp.accent)
		cy := topY + 15
		for _, l := range shown {
			str(innerX, cy, 13, l, cp.fg, 0)
			cy += 17
		}
		if expandable {
			lbl := "Xem thêm"
			if expanded {
				lbl = "Thu gọn"
			}
			str(innerX, cy+4, 12, lbl, cp.accent, 1)
			bw := safeTextWidth(lbl, 12, 1) + 8
			recordCardHit(cardSubHit{x: innerX - 2, y: cy - 6, w: bw, h: 20, msg: v.msg, action: "voice_vtt_expand"})
		}
	}
}

func fileStatusTickSVG(v *cardView, st *fileTransferState) string {
	switch {
	case !mediaURL(v.card.URL):
		return "media-expired.svg"
	case st != nil && st.status == fileTransferDownloading:
		return "media-auto-downloading.svg"
	case st != nil && st.status == fileTransferDone:
		return "media-success-circle.svg"
	case st != nil && st.status == fileTransferError:
		return "media-expired.svg"
	case v.msg.Expires > 0 && v.msg.Expires-time.Now().UnixMilli() < 24*3600*1000:
		return "media-expired-soon.svg"
	default:
		return "on-cloud.svg"
	}
}

func (v *cardView) drawFile(x, y, w int, cp cardPalette) {
	bodyY := y
	// Optional top preview banner (.card--file__bubble, max-height 198px, r=4).
	if v.filePreviewH > 0 && v.preview != nil {
		drawPreviewRounded(v.preview, x+12, y+10, w-24, v.filePreviewH, 4, 4, 4, 4, true)
		bodyY = y + v.filePreviewH + 8
	}

	// Official 38x48 multi-path colored SVG icon (YT5n 19-icon registry).
	iconX, iconY := x+12, bodyY+12
	ext := v.card.FileExt
	if ext == "" && v.card.FileName != "" {
		ext = strings.TrimPrefix(filepath.Ext(v.card.FileName), ".")
	}
	isFolder := strings.EqualFold(ext, "folder") || strings.EqualFold(v.card.MIME, "inode/directory")
	svgAsset := fileSVGAssetForExt(ext, isFolder)
	if !drawPCAsset(svgAsset, iconX, iconY, 38, 48) {
		// Graceful fallback if renderer/assets unavailable.
		badgeCol := fileExtBadgeColor(v.badge)
		if v.state == cardStateError && !mediaURL(v.card.URL) {
			badgeCol = cp.soft
		}
		box(iconX, iconY, 38, 48, 6, badgeCol)
		center(iconX+19, iconY+24, 11, v.badge, white, 1)
	}

	st := getFileTransfer(messageStateKey(v.msg))
	// 15x15 bottom-right MIME status tick SVG (media-success-circle, on-cloud, etc.).
	tickSVG := fileStatusTickSVG(v, st)
	if tickSVG != "" {
		tickX, tickY := iconX+25, iconY+35
		circle(tickX-1, tickY-1, 17, cardBubbleBg(v.own))
		_ = drawPCAsset(tickSVG, tickX, tickY, 15, 15)
	}

	left := x + 60 // 12 pad + 38 icon + 10 gap
	fullTextW := max(60, w-72)
	cardHovered := timelinePointHovered(x, y, w, v.h)

	// Row 1: filename truncated with extension preserved (.pdf, .xlsx, .docx).
	str(left, bodyY+22, 14, trimPreserveExt(v.title, fullTextW, 14, 1), cp.fg, 1)

	// Row 2: either 8px download progress bar + % + Cancel X, OR size/status + inline 24x24 buttons.
	row2Y := bodyY + 46
	if st != nil && st.status == fileTransferDownloading {
		cancelX := x + w - 12 - 24
		cancelY := row2Y - 12
		pctText := fmt.Sprintf("%d%%", clampInt(st.progress, 0, 100))
		pctW := safeTextWidth(pctText, 11, 1) + 6
		barW := max(48, cancelX-6-pctW-left)
		barY := row2Y - 4
		box(left, barY, barW, 8, 4, cp.surfaceSubtle)
		fillW := max(8, barW*clampInt(st.progress, 0, 100)/100)
		box(left, barY, fillW, 8, 4, cp.accent)
		str(left+barW+5, row2Y, 11, pctText, cp.accent, 1)

		btnBg := cp.surface
		if timelinePointHovered(cancelX, cancelY, 24, 24) {
			btnBg = theme.tileHover
		}
		box(cancelX-1, cancelY-1, 26, 26, 5, cp.divider)
		box(cancelX, cancelY, 24, 24, 4, btnBg)
		ico("Close_24_Line", cancelX+12, cancelY+12, 14, cp.fg)
		recordCardHit(cardSubHit{x: cancelX, y: cancelY, w: 24, h: 24, msg: v.msg, action: "file_cancel"})
		return
	}

	subText := v.subtitle
	subCol := cp.sub
	type fileInlineBtn struct {
		ico    string
		action string
	}
	var btns []fileInlineBtn
	switch {
	case !mediaURL(v.card.URL):
		subCol = cp.errRed
	case st != nil && st.status == fileTransferDone:
		if cardHovered {
			subText = "Đã có trên máy"
		} else {
			subText = strings.TrimSpace(v.subtitle + " · Đã tải")
		}
		subCol = cp.okGreen
		btns = append(btns, fileInlineBtn{ico: "Folder_24_Line", action: "file_open"})
		if cardHovered {
			btns = append(btns, fileInlineBtn{ico: "Download_24_Line", action: "file_download"})
		}
	case st != nil && (st.status == fileTransferError || st.status == fileTransferCancelled):
		subText = "Tải thất bại"
		if st.status == fileTransferCancelled {
			subText = "Đã hủy tải"
		}
		subCol = cp.errRed
		btns = append(btns, fileInlineBtn{ico: "Retry_24_Line", action: "file_retry"})
	default:
		if cardHovered && online != nil && !currentThreadBlockSharing() {
			btns = append(btns, fileInlineBtn{ico: "Cloud_24_Line", action: "file_save_cloud"})
		}
		btns = append(btns, fileInlineBtn{ico: "Download_24_Line", action: "file_download"})
	}

	btnRight := x + w - 12
	btnAreaW := 0
	if len(btns) > 0 {
		btnAreaW = len(btns)*28 + 4
	}
	subW := max(40, fullTextW-btnAreaW)
	str(left, row2Y, 12, trim(subText, subW, 12, 0), subCol, 0)

	// Draw 24x24 inline action buttons right-aligned on the size/status row (zero bottom CTA bar!).
	for i := len(btns) - 1; i >= 0; i-- {
		b := btns[i]
		bx := btnRight - 24
		by := row2Y - 12
		btnBg := cp.surface
		if timelinePointHovered(bx, by, 24, 24) {
			btnBg = theme.tileHover
		}
		box(bx-1, by-1, 26, 26, 5, cp.divider)
		box(bx, by, 24, 24, 4, btnBg)
		ico(b.ico, bx+12, by+12, 14, cp.fg)
		recordCardHit(cardSubHit{x: bx, y: by, w: 24, h: 24, msg: v.msg, action: b.action})
		btnRight = bx - 6
	}
}

// cardTypeLabel returns a human-readable Vietnamese type label driven strictly
// from the structured inbox.Card.Type (never string-matching m.Text).
func cardTypeLabel(c inbox.Card) string {
	if c.Expired {
		return "Tin nhắn đã hết hạn"
	}
	if c.Recalled {
		return "Tin nhắn đã thu hồi"
	}
	if isStickerSetRecommendCard(c) {
		return "Bộ nhãn dán"
	}

	switch c.Type {
	case model.MsgTypeText, "":
		return "Văn bản"
	case model.MsgTypePhoto, inbox.MsgTypeDoodle:
		if c.IsAlbum {
			return "Album ảnh"
		}
		if c.HDURL != "" {
			return "Hình ảnh HD"
		}
		return "Hình ảnh"
	case inbox.MsgTypePhotoGroup:
		return "Album nhiều ảnh"
	case model.MsgTypeVideo:
		return "Video"
	case model.MsgTypeGIF:
		return "GIF"
	case model.MsgTypeSticker:
		if c.Sticker != nil && c.Sticker.Animated {
			return "Sticker động"
		}
		return "Sticker"
	case model.MsgTypeVoice:
		return "Tin nhắn thoại"
	case model.MsgTypeFile:
		return "Tệp đính kèm"
	case model.MsgTypeLink:
		return "Liên kết"
	case model.MsgTypeContact:
		return "Danh thiếp"
	case model.MsgTypeLocation:
		return "Vị trí"
	case inbox.MsgTypePoll:
		return "Bình chọn"
	case inbox.MsgTypeReminder, inbox.MsgTypeReminderDone:
		return "Nhắc hẹn"
	case inbox.MsgTypeNotePin, inbox.MsgTypePinEvent, inbox.MsgTypeTopicEvent:
		if c.NotePin != nil && (c.NotePin.Kind == "pin" || c.NotePin.Kind == "unpin") {
			return "Thông báo ghim"
		}
		return "Ghi chú"
	case inbox.MsgTypeProduct, inbox.MsgTypeCatalogProd:
		return "Sản phẩm"
	case inbox.MsgTypeTransfer, inbox.MsgTypeTransferCard:
		return "Thông tin chuyển khoản"
	case inbox.MsgTypeForward, inbox.MsgTypeShareForward, inbox.MsgTypeMultiForward:
		return "Gói tin nhắn chuyển tiếp"
	case inbox.MsgTypeGroupEvent, inbox.MsgTypeInfoChat, inbox.MsgTypeKickGroup, inbox.MsgTypeDisbandGroup:
		return "Thông báo nhóm"
	case inbox.MsgTypeCall:
		return "Cuộc gọi"
	case inbox.MsgTypeOA, inbox.MsgTypeZinstant, inbox.MsgTypeZinstantV2, inbox.MsgTypeECard:
		return "Thẻ tương tác OA / Zinstant"
	case model.MsgTypeUndo, inbox.MsgTypeDelete, inbox.MsgTypeDeleteAll:
		return "Tin nhắn đã thu hồi"
	default:
		return "Loại tin: " + string(c.Type)
	}
}

// timelineMediaAnimating reports whether any visible timeline media (GIF,
// animated sprite/WebP sticker, inline voice playback, or processing VTT)
// currently requires short animation frame scheduling in events.go.
func timelineMediaAnimating() bool {
	if sheet != nil {
		if sp, ok := sheet.panel.(*stickerPackPreviewPanel); ok && sp.hoverPlayer != nil && sp.hoverPlayer.playing && !sp.hoverPlayer.stopped && !sp.hoverPlayer.paused {
			return true
		}
	}
	return hasActiveTimelineGIFs() || hasActiveTimelineStickers() || inlineVoice.isAnimating() || hasProcessingInlineVTT()
}

// tickTimelineMedia collects decoded sticker/GIF payloads and advances all
// active visible timeline media animations on the SDL main thread.
func tickTimelineMedia(now time.Time) bool {
	changed := false
	if tickTimelineStickers(now) {
		changed = true
	}
	if tickTimelineGIFs(now) {
		changed = true
	}
	if tickInlineVoice(now) {
		changed = true
	}
	if hasProcessingInlineVTT() {
		changed = true
	}
	return changed
}

// activateCardHit resolves and executes an exact sub-region hit from cardHits.
func activateCardHit(x, y int) bool {
	if groups != nil && groups.picking() {
		return false
	}
	h, ok := cardHitAt(x, y)
	if !ok {
		return false
	}
	return executeCardSubHit(h, x, y)
}

// activateMessageCardAt tries exact sub-region hit execution first, then falls
// back to the card's primary action.
func activateMessageCardAt(m inbox.Message, x, y int) bool {
	if groups != nil && groups.picking() {
		return false
	}
	if m.Recalled || m.Expired || m.Expire(time.Now().UnixMilli()) {
		return false
	}
	if h, ok := cardHitAt(x, y); ok {
		if h.msg.ID == m.ID || h.action == "album_photo" || h.action == "media_retry" || h.action == "media_unavailable" || h.action == "photo_download" || h.action == "media_forward" {
			return executeCardSubHit(h, x, y)
		}
	}
	return activateMessageCard(m)
}

func executeCardSubHit(h cardSubHit, x, y int) bool {
	m := h.msg
	if h.action != "expand_text" && h.action != "media_retry" && m.LocalID != "" && online != nil {
		return false
	}
	if h.action != "expand_text" && h.action != "mention" && h.action != "link" {
		if m.Recalled || m.Expired || m.Expire(time.Now().UnixMilli()) {
			return false
		}
	}
	c := m.Card()
	switch h.action {
	case "expand_text":
		toggleTextExpanded(h.data)
		return true
	case "link":
		if h.data != "" {
			if isDangerousURL(h.data) {
				notice("Đường dẫn này không an toàn, vui lòng kiểm tra lại")
				return false
			}
			if openInlineLinkDirect(h.data) {
				return true
			}
			if _, ok := parseWebAddress(h.data); ok {
				linkDetails(m, h.data, nil)
				return true
			}
		}
		return activateMessageCard(m)
	case "stickerset":
		openStickerPackPreview(m, hydrateStickerSetRecommendCard(m, c))
		return true
	case "photo_download":
		if h.parentMsg.ID != "" || len(h.album) != 0 {
			downloadAlbumTile(h)
			return true
		}
		if slot := conversationSlotForMessage(m); slot >= 0 {
			saveMessageMediaAs(m, groups.rows[slot].ID)
		}
		return true
	case "media_forward":
		forwardMenu(m, x, y)
		return true
	case "mention":
		if h.data == mentionAllID.String() {
			notice("Nhắc đến tất cả thành viên")
			return true
		}
		if validID(model.ID(h.data)) {
			contactCard(m, inbox.Card{Type: model.MsgTypeContact, ContactID: model.ID(h.data), Title: "Thành viên"})
			return true
		}
		return false
	case "album_photo":
		openAlbumPhotoWithParent(h.parentMsg, h.album, h.index, m)
		return true
	case "media_unavailable":
		return true
	case "media_retry":
		if m.LocalID != "" && online != nil {
			online.pendingMenu(m.LocalID, x, y)
			return true
		}
		if c.Type == model.MsgTypePhoto || c.Type == inbox.MsgTypeDoodle || c.Type == inbox.MsgTypePhotoGroup {
			// A delayed click may land after a different rendition succeeded.
			// Clear only the failed checks. Never evict pixels or detach an
			// in-flight request shared with another visible message.
			for _, link := range photoPreviewSources(c, false) {
				if previews != nil && previews.failures[link].status != http.StatusGone {
					previews.clearFailure(link)
				}
			}
		} else if previews != nil {
			if c.Thumbnail != "" {
				previews.invalidate(c.Thumbnail)
			}
			if c.URL != "" {
				previews.invalidate(c.URL)
			}
			if c.HDURL != "" {
				previews.invalidate(c.HDURL)
			}
			if c.AnimURL != "" {
				previews.invalidate(c.AnimURL)
			}
		}
		if c.Type == model.MsgTypeGIF {
			if c.AnimURL != "" {
				invalidateTimelineGIF(c.AnimURL)
			}
			if c.URL != "" {
				invalidateTimelineGIF(c.URL)
			}
		}
		wakeUI()
		return true
	case "gif_toggle":
		paused := toggleGIFPause(messageStateKey(m))
		animLink := c.AnimURL
		if animLink == "" {
			animLink = c.URL
		}
		if animLink != "" {
			toggleTimelineGIF(animLink)
		}
		if paused {
			notice("Đã tạm dừng GIF")
		} else {
			notice("Đang phát GIF")
		}
		return true
	case "sticker":
		openStickerPackPreview(m, c)
		return true
	case "voice_toggle":
		return toggleVoiceCard(m, c)
	case "voice_seek":
		return inlineVoice.startScrub(m, c, rr(h.x, h.y, h.w, h.h), x)
	case "voice_speed":
		nextSpd := cycleInlineVoiceSpeed(m, c)
		notice("Tốc độ phát: " + voiceSpeedLabel(nextSpd))
		return true
	case "voice_vtt_toggle":
		return toggleInlineVoiceToText(m, c)
	case "voice_vtt_retry":
		return retryInlineVoiceToText(m, c)
	case "voice_vtt_expand":
		toggleVTTExpanded(messageStateKey(m))
		wakeUI()
		return true
	case "file_download", "file_retry":
		return startFileCardDownload(m, c)
	case "file_cancel":
		return cancelFileCardDownload(m)
	case "file_open":
		st := getFileTransfer(messageStateKey(m))
		if st != nil && st.localPath != "" {
			if err := revealInFileManager(st.localPath); err != nil {
				notice("Không mở được thư mục chứa tệp")
			}
			return true
		}
		attachmentMenu(m)
		return true
	case "file_save_cloud":
		if online != nil && online.c != nil {
			if uid := cloudOfMeUID(online.c); uid != "" {
				cloudRow := inbox.Row{ID: "u" + uid, Direct: true, Name: cloudOfMeTitle}
				if op, _, err := buildForwardOperation(cloudRow, m); err == nil {
					if online.submit(op) {
						notice("Đã lưu vào Cloud của tôi")
						return true
					}
				}
			}
		}
		forwardMenu(m, x, y)
		return true
	}
	if handled, ok := executeRichCardSubHit(h, x, y); handled {
		return ok
	}
	return activateMessageCard(m)
}

func activateMessageCard(m inbox.Message) bool {
	if m.Recalled || m.Expired || m.Expire(time.Now().UnixMilli()) {
		return false
	}
	v := cardPresentation(m, m.Details(), 340)
	if v == nil || v.recalled || v.expired || v.action == "" {
		return false
	}
	c := v.card
	switch v.action {
	case "photo":
		openPhoto(m)
		return true
	case "album":
		openAlbumPhotoWithParent(m, v.albumMsgs, 0, m)
		return true
	case "sticker":
		openStickerPackPreview(m, c)
		return true
	case "stickerset":
		openStickerPackPreview(m, hydrateStickerSetRecommendCard(m, c))
		return true
	case "play":
		if c.Type == model.MsgTypeVoice {
			return toggleVoiceCard(m, c)
		}
		openClip(m, c.URL, nil, func() { attachmentMenu(m) })
		return true
	case "attachment":
		st := getFileTransfer(messageStateKey(m))
		if st != nil && st.status == fileTransferDone && st.localPath != "" {
			if err := revealInFileManager(st.localPath); err != nil {
				notice("Không mở được thư mục chứa tệp")
			}
			return true
		}
		attachmentMenu(m)
		return true
	}
	if handled, ok := activateRichMessageCard(v, m); handled {
		return ok
	}
	unknownCardSheet(m, c)
	return true
}

func openAlbumPhoto(album []inbox.Message, index int, fallback inbox.Message) {
	openAlbumPhotoWithParent(inbox.Message{}, album, index, fallback)
}

func openAlbumPhotoWithParent(parent inbox.Message, album []inbox.Message, index int, fallback inbox.Message) {
	target := fallback
	if index >= 0 && index < len(album) {
		target = album[index]
	}
	if target.Recalled || target.Expired {
		notice("Ảnh đã thu hồi hoặc hết hạn")
		return
	}
	c := target.Card()
	// Preserve Lightbox prev/next across synthetic MsgTypePhotoGroup child items (P-13).
	if parent.ID != "" && parent.Card().Type == inbox.MsgTypePhotoGroup && index >= 0 && index < len(parent.Card().Items) {
		if mediaURL(c.URL) || mediaURL(c.Thumbnail) || mediaURL(c.HDURL) {
			openPhotoAt(parent, index)
			return
		}
	}
	if c.Type == model.MsgTypeVideo && mediaURL(c.URL) {
		openClip(target, c.URL, nil, func() { attachmentMenu(target) })
		return
	}
	if mediaURL(c.URL) || mediaURL(c.Thumbnail) || mediaURL(c.HDURL) {
		openPhoto(target)
		return
	}
	// Fallback album gallery sheet when URLs are offline/unavailable.
	d := newSheet(fmt.Sprintf("Album (%d ảnh)", max(1, len(album))), nil)
	for i, am := range album {
		ac := am.Card()
		lbl := fmt.Sprintf("Ảnh %d", i+1)
		if ac.Caption != "" {
			lbl += " · " + ac.Caption
		}
		detail := ""
		if ac.HDURL != "" {
			detail = "HD"
		}
		msgCopy := am
		d.rows = append(d.rows, sheetRow{
			title:  lbl,
			detail: detail,
			image:  ac.Thumbnail,
			icon:   "chatbar-photo",
			pick: func() {
				if mediaURL(msgCopy.Card().URL) || mediaURL(msgCopy.Card().Thumbnail) {
					openPhoto(msgCopy)
				}
			},
		})
	}
}

func toggleVoiceCard(m inbox.Message, c inbox.Card) bool {
	return inlineVoice.toggle(m, c)
}

func stickerCardSheet(m inbox.Message, c inbox.Card) {
	openStickerPackPreview(m, c)
}

// isStickerSetRecommendCard classifies Zalo shared sticker-pack cards
// (chat.recommended with action == "recommened.stickerset", compact-app-pc.pretty.js:45327).
func isStickerSetRecommendCard(c inbox.Card) bool {
	act := strings.ToLower(strings.TrimSpace(c.Action))
	return act == "recommened.stickerset" || act == "recommend.stickerset"
}

func hydrateStickerSetRecommendCard(m inbox.Message, c inbox.Card) inbox.Card {
	if c.Sticker != nil && (!c.Sticker.PackID.IsEmpty() || !c.Sticker.CateID.IsEmpty()) {
		return c
	}
	var packID, stickerID model.ID
	if c.Sticker != nil {
		packID = c.Sticker.PackID
		if packID.IsEmpty() {
			packID = c.Sticker.CateID
		}
		stickerID = c.Sticker.StickerID
	}
	parseObj := func(raw []byte) {
		if len(raw) == 0 {
			return
		}
		obj := boardObject(decodeObject(raw))
		if obj == nil {
			return
		}
		if packID.IsEmpty() {
			packID = model.ID(field(obj, "cateId", "catId", "packId", "cate_id", "id"))
		}
		if stickerID.IsEmpty() {
			stickerID = model.ID(field(obj, "stickerId", "sticker_id", "sid"))
		}
		if pRaw, ok := obj["params"]; ok && len(pRaw) > 0 {
			if sub := boardObject(decodeObject(pRaw)); sub != nil {
				if packID.IsEmpty() {
					packID = model.ID(field(sub, "cateId", "catId", "packId", "cate_id", "id"))
				}
				if stickerID.IsEmpty() {
					stickerID = model.ID(field(sub, "stickerId", "sticker_id", "sid"))
				}
			} else {
				var strVal string
				if json.Unmarshal(pRaw, &strVal) == nil {
					strVal = strings.TrimSpace(strVal)
					if strVal != "" && strings.Trim(strVal, "0123456789") == "" && packID.IsEmpty() {
						packID = model.ID(strVal)
					} else if strings.HasPrefix(strVal, "{") {
						if sub := boardObject(decodeObject([]byte(strVal))); sub != nil {
							if packID.IsEmpty() {
								packID = model.ID(field(sub, "cateId", "catId", "packId", "cate_id", "id"))
							}
							if stickerID.IsEmpty() {
								stickerID = model.ID(field(sub, "stickerId", "sticker_id", "sid"))
							}
						}
					}
				}
			}
		}
	}
	parseObj(c.RawPayload)
	if (packID.IsEmpty() || stickerID.IsEmpty()) && m.Extra != "" {
		parseObj(m.Details().Payload)
	}
	if packID.IsEmpty() && !c.ContactID.IsEmpty() {
		packID = c.ContactID
	}
	c.Sticker = &inbox.StickerCard{
		PackID:    packID,
		CateID:    packID,
		StickerID: stickerID,
		URL:       c.Thumbnail,
	}
	return c
}

func buildStickerSetRecommendCard(v *cardView, m inbox.Message, c inbox.Card, maxWidth int) {
	hc := hydrateStickerSetRecommendCard(m, c)
	v.card = hc
	v.action = "stickerset"
	v.icon = "Sticker_24_Line"
	v.title = strings.TrimSpace(hc.Title)
	if v.title == "" {
		v.title = "Bộ nhãn dán Zalo"
	}
	v.subtitle = strings.TrimSpace(hc.Description)
	if v.subtitle == "" {
		v.subtitle = "Nhấn để xem bộ nhãn dán"
	}
	v.cta = "Xem bộ nhãn dán"
	v.badge = "Sticker"
	v.w = min(maxWidth, 290)
	v.h = 84
}

func (v *cardView) drawStickerSetRecommend(x, y, w int, cp cardPalette) {
	drawCardFrame(x, y, w, v.h, cardR, cp.surface)
	const thumbSz = 60
	tx, ty := x+12, y+(v.h-thumbSz)/2
	box(tx, ty, thumbSz, thumbSz, 8, cp.surfaceSubtle)
	if v.preview != nil {
		drawPreviewRounded(v.preview, tx, ty, thumbSz, thumbSz, 8, 8, 8, 8, false)
	} else {
		ico("Sticker_24_Line", tx+thumbSz/2, ty+thumbSz/2, 26, cp.accent)
	}
	left := tx + thumbSz + 10
	tw := max(40, w-(left-x)-12)
	str(left, y+22, 14, trim(v.title, tw, 14, 1), cp.fg, 1)
	str(left, y+43, 13, trim(v.subtitle, tw, 13, 0), cp.sub, 0)
	str(left, y+64, 13, trim(v.cta, tw, 13, 1), cp.accent, 1)
	recordCardHit(cardSubHit{x: x, y: y, w: w, h: v.h, msg: v.msg, action: "stickerset"})
}

func startFileCardDownload(m inbox.Message, c inbox.Card) bool {
	return startFileCardDownloadFor(m, c, m)
}

func startFileCardDownloadFor(m inbox.Message, c inbox.Card, source inbox.Message) bool {
	if !mediaURL(c.URL) {
		notice("Tệp chưa khả dụng")
		return false
	}
	mid := messageStateKey(m)
	if online == nil || online.wg == nil || online.ctx == nil {
		// In offline/mock or test mode without live worker, open attachment sheet cleanly.
		attachmentMenu(m)
		return true
	}
	ctx, cancel := context.WithTimeout(withSavedPhotoMessage(online.ctx, model.ID(source.ThreadID), source), 3*time.Minute)
	st := &fileTransferState{status: fileTransferDownloading, progress: 0, total: c.Size, cancel: cancel}
	fileCardMu.Lock()
	if len(fileCardTransfers) >= 256 {
		clear(fileCardTransfers)
	}
	fileCardTransfers[mid] = st
	fileCardMu.Unlock()
	wakeUI()

	name := c.FileName
	if name == "" {
		name = "attachment"
	}
	link := c.URL
	expectedMD5 := c.Checksum
	knownSize := c.Size
	dest := activeDownloadTarget()
	online.wg.Go(func() {
		defer cancel()
		dlDir, err := dest.forSave()
		if err != nil {
			fileCardMu.Lock()
			st.status = fileTransferError
			st.errMsg = err.Error()
			fileCardMu.Unlock()
			wakeUI()
			return
		}
		lastPct := -1
		onProgress := func(downloaded, total int64) {
			effTotal := total
			if effTotal <= 0 {
				effTotal = knownSize
			}
			var pct int
			if effTotal > 0 {
				pct = clampInt(int(downloaded*100/effTotal), 1, 99)
			} else {
				// Indeterminate smooth ramp when server omits Content-Length and card lacks Size.
				pct = clampInt(int(min(int64(95), 5+downloaded/(64<<10))), 1, 95)
			}
			fileCardMu.Lock()
			st.downloaded = downloaded
			st.total = effTotal
			st.progress = pct
			fileCardMu.Unlock()
			if pct != lastPct {
				lastPct = pct
				wakeUI()
			}
		}
		path, err := downloadMediaFile(ctx, http.DefaultClient, dlDir, name, link, c.Type, expectedMD5, onProgress)
		fileCardMu.Lock()
		if err != nil {
			if ctx.Err() != nil {
				st.status = fileTransferCancelled
			} else {
				st.status = fileTransferError
				st.errMsg = err.Error()
			}
		} else {
			st.status = fileTransferDone
			st.progress = 100
			st.localPath = path
		}
		fileCardMu.Unlock()
		wakeUI()
	})
	return true
}

func cancelFileCardDownload(m inbox.Message) bool {
	mid := messageStateKey(m)
	if mid == "" {
		return false
	}
	fileCardMu.Lock()
	st := fileCardTransfers[mid]
	if st == nil {
		fileCardMu.Unlock()
		return false
	}
	cancelFn := st.cancel
	st.status = fileTransferCancelled
	fileCardMu.Unlock()
	if cancelFn != nil {
		cancelFn()
	}
	wakeUI()
	return true
}
