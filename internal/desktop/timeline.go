package desktop

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/png"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

type messageHit struct {
	x, y, w, h int
	m          inbox.Message
}

var hits []messageHit

type quoteHit struct {
	x, y, w int
	mid     string
}

var quotedHits []quoteHit
var reactionHits []messageHit

// Extended timeline hit & layout metadata kept alongside the legacy slices so
// existing callers (desktop.go, actions.go, message_select.go) remain 100%
// backward-compatible while full-height quotes, quick actions, status pills,
// dividers, and layout tests have exact geometry.
type timelineQuoteBox struct {
	x, y, w, h int
	mid        string
}

type timelineQuickAction struct {
	x, y, w, h int
	kind       string // "quote", "forward", "react", "more", "retry"
	m          inbox.Message
}

type timelineQuickReactHit struct {
	x, y, w, h int
	m          inbox.Message
	own        bool
	activeEm   string
}

type timelineReactEmojiHit struct {
	x, y, w, h int
	emoji      string // "" means clear reaction
}

type timelineReactPopupState struct {
	open      bool
	msgID     string
	msg       inbox.Message
	anchorX   int
	anchorY   int
	own       bool
	hasReact  bool
	bounds    rect
	bridge    rect
	emojiHits []timelineReactEmojiHit
}

type timelineAvatarHit struct {
	x, y, w, h int
	m          inbox.Message
}

type timelineSenderHit struct {
	x, y, w, h int
	m          inbox.Message
}

// Cross-wave contract shared with message_cards.go (textView.draw) for
// in-bubble text selection, hover-only link underlines, and partial quote.
type timelineTextSpan struct {
	x, y, w, h int
	startByte  int
	endByte    int
	text       string
	fontSize   int
	fontStyle  int
	isLink     bool
	linkURL    string
}

type timelineTextBox struct {
	msgKey     string
	msg        inbox.Message
	x, y, w, h int
	fullText   string
	spans      []timelineTextSpan
}

type timelineTextSelection struct {
	msgKey       string
	msg          inbox.Message
	anchor       int
	focus        int
	dragging     bool
	dragMoved    bool
	startX       int
	startY       int
	clickCount   int
	lastClickAt  time.Time
	lastClickX   int
	lastClickY   int
	showPopper   bool
	popperRect   rect
	quoteBtnRect rect
	copyBtnRect  rect
}

type timelineDividerRect struct {
	x, y, w, h  int
	kind, label string // "date", "unread", "loading"
}

type timelineStatusRect struct {
	x, y, w, h          int
	state, label, msgID string
	msg                 inbox.Message
	seenUIDs            []model.ID
}

type timelineBubbleMeta struct {
	msgID      string
	x, y, w, h int
	self       bool
	hasAvatar  bool
	hasSender  bool
	hasStamp   bool
	hasQuote   bool
	recalled   bool
	expired    bool
	centered   bool
	isAlbum    bool
	albumCount int
}

var (
	timelineQuoteBoxes     []timelineQuoteBox
	timelineQuickActions   []timelineQuickAction
	timelineQuickReactHits []timelineQuickReactHit
	timelineAvatarHits     []timelineAvatarHit
	timelineSenderHits     []timelineSenderHit
	timelineTextBoxes      []timelineTextBox
	timelineTextSel        timelineTextSelection
	timelineReactPopup     timelineReactPopupState
	timelineDividers       []timelineDividerRect
	timelineStatusPills    []timelineStatusRect
	timelineTypingRect     rect
	timelineTypingText     string
	timelineBubbles        []timelineBubbleMeta
	timelinePinRect        rect
	timelineFabRect        rect
	timelineReplyRect      rect
	timelineFriendPhotos   []friendPhotoHit
	timelineUnreadBelow    uint64

	// Cross-wave live timeline hover coords for message_cards.go / message_cards_rich.go.
	timelineHoverX, timelineHoverY int
	timelineHasHover               bool

	// 100ms hover grace timer so moving across the gap to quick-actions or
	// reaction picker never collapses them.
	timelineHoverGraceMsg   string
	timelineHoverGraceUntil time.Time

	// Pending unread count captured on thread entry before markRead zeroes row.Unread.
	timelineUnreadPendingThread model.ID
	timelineUnreadPendingCount  uint64

	// P4B: Split pinned bar, expandable .topic-board-details dropdown & .list-chat-box-banner hits.
	pinBodyRect             rect
	pinExpandRect           rect
	pinMoreRect             rect
	pinScrimRect            rect
	pinDropdownRect         rect
	pinCollapseRect         rect
	pinDropListRect         rect
	pinBoardFooterRect      rect
	pinDropRows             []pinDropRowHit
	pinDropScroll           int
	pinUnreadDot            bool
	timelineBannerStackRect rect
	timelineBannerHits      []timelineBannerHit
	activeChatBanners       []chatBannerKind
	e2eeBannerDismissed     = map[model.ID]bool{}
	muteBannerDismissed     = map[model.ID]bool{}
)

type chatBannerKind uint8

const (
	bannerNone chatBannerKind = iota
	bannerPinTopic
	bannerBlocked
	bannerStranger
	bannerE2EE
	bannerMute
)

const chatBannerMaxCount = 2

type timelineBannerHit struct {
	r      rect
	kind   string
	action func()
}

type pinDropRowHit struct {
	idx      int
	rowRect  rect
	bodyRect rect
	moreRect rect
}

// Exact Zalo PC timeline layout metrics bound directly to style_gen.go tokens.
const (
	timelineGapSameSender = pcSpaceXXS    // .chat-item-spacing.--s1 (--space-xxs: 4px)
	timelineGapDiffSender = pcSpaceXS     // .chat-item-spacing.--s2 (8px)
	timelineGapDivider    = pcSpaceMD     // .chat-item-spacing.--s4 (16px)
	timelineAvatarGap     = 10            // .chat-content { margin-left: 10px }
	timelineGroupWindowMS = 300000        // 5-minute consecutive sender block window
	timelinePinBannerH    = 54            // .chat-group-topic__item (min-height: 50px, inside top+58 hit band)
	timelineReplyBarH     = 52            // .chat-box-input .quote-banner bar
	timelineSelectGutter  = 44            // left checkbox column when multi-selecting
	timelineStatusPillH   = pcStatusPillH // .bubble-message-status { height: 22px; border-radius: 12px }
	timelineReactionPillH = pcReactListH  // .message-reaction-container-v2 .reacts-list { height: 22px }
	timelineQuickBarH     = pcHoverActH   // .chat-message__actions { height: 24px }
	timelineQuickBarW     = 92            // legacy v1 constant kept for compatibility
	timelineQuickV2BtnSz  = 24            // v2 .MSABtn-btn 24x24 circular pill
	timelineQuickV2Gap    = 4             // gap between v2 circles
	timelineQuickV2W      = 80            // 3*24 + 2*4
	timelineFabSize       = 40            // .new-messages-container 40x40 circular FAB
	timelineHighlightMS   = 2400          // reply jump highlight duration
	timelinePulseMS       = 700           // initial --G20 pulse animation phase
	timelineHoverGraceMS  = 100           // 100ms grace window when leaving bubble hover band
	timelineSendDebounce  = 450           // ms delay before showing sending clock overlay
)

// Members of a contiguous album are separate searchable messages but occupy
// one physical row. Relative indices stay valid when new messages prepend.
type timelineAlbumSpan struct {
	before, size int
	head, tail   string
}

// Package-level timeline state kept outside groupView (groups.go is owned separately).
type timelineAnchorState struct {
	view             *groupView
	threadID         model.ID
	anchorID         string
	measured         map[string]int
	measuredThread   model.ID
	measuredWidth    int
	viewportHeight   int
	paintedAnchorID  string
	paintedAnchorH   int
	paintedAnchorBox int
	olderEdge        string
	albums           timelineAlbumCache
	documents        documentView
	jumpTile         string
	unreadThreadID   model.ID
	unreadBoundaryID string
	unreadExtra      uint64
	hoverOverride    bool
	hoverX, hoverY   int
}

var timelineState timelineAnchorState

type timelinePalette struct {
	quoteIncoming    uint32 // --white-quote
	quoteOutgoing    uint32 // --blue-quote
	quoteSelectedIn  uint32 // --white-quote-selected
	quoteSelectedOut uint32 // --blue-quote-selected
	quoteText        uint32 // --text-quote
	quoteLine        uint32 // --text-mention
	quoteThumbBg     uint32 // --layer-background-disabled
	reactionBg       uint32 // --reaction-background
	reactionBorder   uint32 // --border
	timestampBg      uint32 // --timestamp
	infoPillBg       uint32 // --bg-message-info
	unreadLine       uint32 // --accent-blue-border
	unreadText       uint32 // --accent-blue-text
	jumpBg           uint32 // --jump-to-message
	jumpPulseBg      uint32 // --accent-green-bg-subtle (--G20)
	jumpBorder       uint32 // --border-highlight
	errorPillBg      uint32 // --button-danger-tonal-normal
	errorPillFg      uint32 // --button-danger-tonal-text
	errorStatusBg    uint32 // --R30 (#f39b9b light / #7b0f0f dark) for failed status pill
	errorStatusFg    uint32 // --text-on-color (#ffffff) for failed status pill
	sideBtnBg        uint32 // --timestamp / --BA20 circular side indicator
	selectedIncoming uint32 // --white-message-selected
	selectedOutgoing uint32 // --blue-message-selected
	dividerLine      uint32 // --border hairline for date divider
	pinIconBg        uint32 // --button-primary-tonal-normal
	shadowOuter      uint32 // --divider-bold subtle outer edge
}

func currentTimelinePalette() timelinePalette {
	p := theme
	return timelinePalette{
		quoteIncoming:    p.recvQuoteBg,
		quoteOutgoing:    p.sentQuoteBg,
		quoteSelectedIn:  p.recvQuoteSelected,
		quoteSelectedOut: p.sentQuoteSelected,
		quoteText:        p.quoteFG,
		quoteLine:        p.mentionFG,
		quoteThumbBg:     p.bgDisabled,
		reactionBg:       p.reactBg,
		reactionBorder:   p.border,
		timestampBg:      p.stampPillBg,
		infoPillBg:       p.sysPillBg,
		unreadLine:       p.accents.blue.border,
		unreadText:       p.accents.blue.text,
		jumpBg:           p.jumpHighlight,
		jumpPulseBg:      p.accents.green.bgSubtle,
		jumpBorder:       p.borderAdmin,
		errorPillBg:      p.btnDangerTonal,
		errorPillFg:      p.btnDangerTonalFG,
		errorStatusBg: func() uint32 {
			if p == night {
				return 0x7b0f0f
			}
			return 0xf39b9b
		}(),
		errorStatusFg:    p.onColor,
		sideBtnBg:        p.stampPillBg,
		selectedIncoming: p.recvSelected,
		selectedOutgoing: p.sentSelected,
		dividerLine:      p.border,
		pinIconBg:        p.btnTonal,
		shadowOuter:      p.dividerBold,
	}
}

func (g *groupView) highlight(mid string) {
	// An explicit jump replaces the old wheel anchor before the next render.
	// A search result can name the imported placeholder. Resolve it only on
	// an explicit jump; a repaint must never move the reader's raw cursor.
	if g.pageOffset >= 0 && g.pageOffset < len(g.page) && g.page[g.pageOffset].ID == mid && g.page[g.pageOffset].HasProvisionalID() {
		thread := g.activeThreadID()
		if real := documentViewAliases(g.page, thread, online.documentViewOwner(thread))[mid]; real != "" {
			for i, m := range g.page {
				if m.ID == real {
					g.pageOffset, mid = i, real
					break
				}
			}
		}
	}
	g.scrollPixels = 0
	g.captureScrollAnchor()
	timelineState.jumpTile = mid
	g.highlightID = mid
	g.highlightUntil = time.Now().Add(timelineHighlightMS * time.Millisecond)
}

var replyTo *inbox.Message
var contactsOnly bool
var boardIndex int
var pinOpen bool

func (g *groupView) activeThreadID() model.ID {
	if g != nil && selected >= 0 && selected < len(g.rows) {
		return g.rows[selected].ID
	}
	return ""
}

func (g *groupView) isGroupChat() bool {
	if g != nil && selected >= 0 && selected < len(g.rows) {
		if g.rows[selected].Direct {
			return false
		}
		if g.rows[selected].Members > 0 || (live && g.rows[selected].ID != "") {
			return true
		}
	}
	return selected >= 0 && selected < len(people) && people[selected].count > 0
}

func (g *groupView) atLatest() bool {
	return !g.detached && g.pageOffset == 0 && g.scrollPixels == 0 && len(g.cursors) == 0
}

func (g *groupView) captureScrollAnchor() {
	if g == nil {
		return
	}
	timelineState.view = g
	timelineState.threadID = g.activeThreadID()
	if g.atLatest() || len(g.page) == 0 {
		timelineState.anchorID = ""
		timelineState.unreadExtra = 0
		return
	}
	idx := min(max(0, g.pageOffset), len(g.page)-1)
	timelineState.anchorID = g.page[idx].ID
}

// reconcileScrollAnchor keeps the bottom-most visible message pinned if g.page
// changed while scrolled up (for example, newer live messages prepended at
// index 0 or older history appended at the tail).
func (g *groupView) reconcileScrollAnchor() {
	if g == nil || len(g.page) == 0 {
		if g != nil {
			g.pageOffset = 0
		}
		timelineState.anchorID = ""
		return
	}
	tid := g.activeThreadID()
	if timelineState.view != g || timelineState.threadID != tid {
		timelineState.view = g
		timelineState.threadID = tid
		timelineState.albums = timelineAlbumCache{}
		timelineState.documents = documentView{}
		timelineState.anchorID = ""
		timelineState.unreadExtra = 0
		if !g.atLatest() {
			idx := min(max(0, g.pageOffset), len(g.page)-1)
			timelineState.anchorID = g.page[idx].ID
		}
		return
	}
	if g.atLatest() {
		timelineState.anchorID = ""
		timelineState.unreadExtra = 0
		return
	}
	if g.pageOffset < 0 {
		g.pageOffset = 0
	}
	if g.pageOffset >= len(g.page) {
		g.pageOffset = len(g.page) - 1
	}
	if timelineState.anchorID != "" && g.page[g.pageOffset].ID != timelineState.anchorID {
		for j, m := range g.page {
			if m.ID == timelineState.anchorID {
				g.pageOffset = j
				return
			}
		}
		// Anchor message was evicted or deleted; re-anchor to the clamped item.
		timelineState.anchorID = g.page[g.pageOffset].ID
	} else if timelineState.anchorID == "" {
		timelineState.anchorID = g.page[g.pageOffset].ID
	}
}

// mergeOlderHistory appends an older history page (chronologically earlier,
// stored at the tail of newest-first g.page) without disturbing the user's
// current scroll anchor.
func (g *groupView) mergeOlderHistory(older []inbox.Message) int {
	if g == nil || len(older) == 0 {
		return 0
	}
	wasAtLatest := g.atLatest()
	if !wasAtLatest {
		g.captureScrollAnchor()
	}
	seen := make(map[string]struct{}, len(g.page))
	for _, m := range g.page {
		if m.ID != "" {
			seen[m.ID] = struct{}{}
		}
	}
	added := 0
	for _, m := range older {
		if m.ID != "" {
			if _, ok := seen[m.ID]; ok {
				continue
			}
			seen[m.ID] = struct{}{}
		}
		g.page = append(g.page, m)
		added++
	}
	if !wasAtLatest {
		g.reconcileScrollAnchor()
	}
	return added
}

// mergeLiveMessages prepends newly received live messages at index 0 of
// newest-first g.page. When scrolled to the latest position, pageOffset stays
// at 0; when scrolled up, pageOffset shifts to keep the exact same anchor
// message pinned on screen and increments the unread-below counter.
func (g *groupView) mergeLiveMessages(incoming []inbox.Message) int {
	if g == nil || len(incoming) == 0 {
		return 0
	}
	wasAtLatest := g.atLatest()
	if !wasAtLatest {
		g.captureScrollAnchor()
	}
	seen := make(map[string]struct{}, len(g.page))
	for _, m := range g.page {
		if m.ID != "" {
			seen[m.ID] = struct{}{}
		}
	}
	fresh := make([]inbox.Message, 0, len(incoming))
	var unreadIncoming uint64
	for _, m := range incoming {
		if m.ID != "" {
			if _, ok := seen[m.ID]; ok {
				continue
			}
			seen[m.ID] = struct{}{}
		}
		fresh = append(fresh, m)
		if !m.Self {
			unreadIncoming++
		}
	}
	if len(fresh) == 0 {
		return 0
	}
	g.page = append(fresh, g.page...)
	if wasAtLatest {
		g.pageOffset = 0
		timelineState.anchorID = ""
		timelineState.unreadExtra = 0
	} else {
		g.pageOffset += len(fresh)
		g.reconcileScrollAnchor()
		timelineState.unreadExtra += unreadIncoming
	}
	return len(fresh)
}

func (g *groupView) setUnreadBoundary(mid string) {
	if g == nil {
		return
	}
	timelineState.unreadThreadID = g.activeThreadID()
	timelineState.unreadBoundaryID = mid
	timelineUnreadPendingThread = ""
	timelineUnreadPendingCount = 0
}

func captureThreadUnreadBoundary(tid model.ID, unread uint64) {
	timelineUnreadPendingThread = ""
	timelineUnreadPendingCount = 0
	if tid == "" || unread == 0 {
		return
	}
	timelineUnreadPendingThread = tid
	timelineUnreadPendingCount = unread
}

func (g *groupView) resolveUnreadBoundary(page []inbox.Message) string {
	tid := g.activeThreadID()
	if timelineState.unreadThreadID == tid && timelineState.unreadBoundaryID != "" {
		return timelineState.unreadBoundaryID
	}
	var wantCount uint64
	if timelineUnreadPendingThread == tid && timelineUnreadPendingCount > 0 {
		wantCount = timelineUnreadPendingCount
	} else if selected >= 0 && selected < len(g.rows) && g.rows[selected].Unread > 0 {
		wantCount = g.rows[selected].Unread
	}
	if wantCount > 0 && len(page) > 0 {
		want := int(min(wantCount, uint64(len(page))))
		count := 0
		for i := 0; i < len(page); i++ {
			if !page[i].Self && !page[i].Recalled {
				count++
				if count == want {
					if timelineUnreadPendingThread == tid {
						timelineState.unreadThreadID = tid
						timelineState.unreadBoundaryID = page[i].ID
						timelineUnreadPendingThread = ""
						timelineUnreadPendingCount = 0
					}
					return page[i].ID
				}
			}
		}
	}
	return ""
}

func timelinePointHovered(x, y, w, h int) bool {
	return timelineHasHover && timelineHoverX >= x && timelineHoverX < x+w && timelineHoverY >= y && timelineHoverY < y+h
}

func setTimelineHover(x, y int) {
	timelineState.hoverOverride = true
	timelineState.hoverX = x
	timelineState.hoverY = y
	timelineHoverX = x
	timelineHoverY = y
	timelineHasHover = x >= 0 && y >= 0
	timelineHoverGraceMsg = ""
	timelineHoverGraceUntil = time.Time{}
}

func clearTimelineHover() {
	timelineState.hoverOverride = false
	timelineState.hoverX = -1
	timelineState.hoverY = -1
	timelineHoverX = -1
	timelineHoverY = -1
	timelineHasHover = false
	timelineHoverGraceMsg = ""
	timelineHoverGraceUntil = time.Time{}
	timelineReactPopup = timelineReactPopupState{}
	timelineBannerStackRect = rect{}
	timelineBannerHits = timelineBannerHits[:0]
	pinBodyRect = rect{}
	pinExpandRect = rect{}
	pinMoreRect = rect{}
	pinScrimRect = rect{}
	pinDropdownRect = rect{}
	pinCollapseRect = rect{}
	pinDropListRect = rect{}
	pinBoardFooterRect = rect{}
	pinDropRows = pinDropRows[:0]
	pointerInWindow = false
	pointerX = -1
	pointerY = -1
}

func updateTimelineHoverGrace(msgID string, now time.Time) {
	if msgID == "" {
		return
	}
	timelineHoverGraceMsg = msgID
	timelineHoverGraceUntil = now.Add(timelineHoverGraceMS * time.Millisecond)
}

func timelineHoverGraceActive(msgID string, now time.Time) bool {
	return msgID != "" && timelineHoverGraceMsg == msgID && !timelineHoverGraceUntil.IsZero() && now.Before(timelineHoverGraceUntil)
}

func bubbleHoverBand(bx, by, bw, bh int, own bool, rightBound int) (minX, maxX, minY, maxY int) {
	sw := timelineQuickV2W
	sx := bx + bw + 8
	if own {
		sx = bx - sw - 8
	}
	paneLeft := chatPaneLeftEdge()
	if sx < paneLeft+8 {
		sx = paneLeft + 8
	}
	if sx+sw > rightBound-8 {
		sx = rightBound - sw - 8
	}
	sy := max(by, by+bh-8-timelineQuickV2BtnSz)
	minX = min(bx, sx-8)
	maxX = max(bx+bw, sx+sw+8)
	minY = min(by, sy-4)
	maxY = max(by+bh, by+bh+18)
	return minX, maxX, minY, maxY
}

func timelinePointInBubbleHover(msgID string, bx, by, bw, bh int, own bool, rightBound, x, y int) bool {
	minX, maxX, minY, maxY := bubbleHoverBand(bx, by, bw, bh, own, rightBound)
	if x >= minX && x <= maxX && y >= minY && y <= maxY {
		return true
	}
	if msgID != "" {
		if timelinePrevReactPopup.open && timelinePrevReactPopup.msgID == msgID {
			if timelineRectContains(timelinePrevReactPopup.bounds, x, y) || timelineRectContains(timelinePrevReactPopup.bridge, x, y) {
				return true
			}
		}
		if timelineReactPopup.open && timelineReactPopup.msgID == msgID {
			if timelineRectContains(timelineReactPopup.bounds, x, y) || timelineRectContains(timelineReactPopup.bridge, x, y) {
				return true
			}
		}
	}
	return false
}

// --- In-Bubble Text Selection & Partial Quote (P6A-05) ---

func registerTimelineTextBox(box timelineTextBox) {
	if len(box.spans) == 0 && box.fullText == "" {
		return
	}
	timelineTextBoxes = append(timelineTextBoxes, box)
}

func clearTimelineTextSelection() {
	timelineTextSel = timelineTextSelection{}
}

func timelineSelectionRange(msgKey string) (int, int, bool) {
	if msgKey == "" || timelineTextSel.msgKey != msgKey || timelineTextSel.anchor == timelineTextSel.focus {
		return 0, 0, false
	}
	lo, hi := timelineTextSel.anchor, timelineTextSel.focus
	if lo > hi {
		lo, hi = hi, lo
	}
	return lo, hi, lo < hi
}

func clampRuneBoundary(s string, off int) int {
	if off <= 0 {
		return 0
	}
	if off >= len(s) {
		return len(s)
	}
	for off > 0 && !utf8.RuneStart(s[off]) {
		off--
	}
	return off
}

func drawTimelineTextSelectionBG(msgKey string, runStartByte, runEndByte int, runText string, tx, cy, fs, styleIdx int) {
	lo, hi, ok := timelineSelectionRange(msgKey)
	if !ok || runText == "" {
		return
	}
	ovStart := max(lo, runStartByte)
	ovEnd := min(hi, runEndByte)
	if ovStart >= ovEnd {
		return
	}
	a := clampRuneBoundary(runText, ovStart-runStartByte)
	b := clampRuneBoundary(runText, ovEnd-runStartByte)
	if b <= a {
		return
	}
	sx := tx + safeTextWidth(runText[:a], fs, styleIdx)
	sw := max(4, safeTextWidth(runText[a:b], fs, styleIdx))
	fillRGBA(sx, cy-fs/2-2, sw, fs+4, theme.inputSelAlpha)
}

func timelineFindTextBox(msgKey string) (timelineTextBox, bool) {
	for _, b := range timelineTextBoxes {
		if b.msgKey == msgKey {
			return b, true
		}
	}
	return timelineTextBox{}, false
}

func timelineSelectedSubstring() string {
	lo, hi, ok := timelineSelectionRange(timelineTextSel.msgKey)
	if !ok {
		return ""
	}
	src := timelineTextSel.msg.Text
	if box, found := timelineFindTextBox(timelineTextSel.msgKey); found && box.fullText != "" {
		src = box.fullText
	}
	lo = clampRuneBoundary(src, lo)
	hi = clampRuneBoundary(src, hi)
	if hi <= lo {
		return ""
	}
	return src[lo:hi]
}

func timelineTextSpanOffsetAtX(sp timelineTextSpan, x int) int {
	if sp.text == "" || x <= sp.x {
		return sp.startByte
	}
	if x >= sp.x+sp.w {
		return sp.endByte
	}
	relX := x - sp.x
	bestByte := 0
	bestDist := relX
	for i := range sp.text {
		if i == 0 {
			continue
		}
		px := safeTextWidth(sp.text[:i], sp.fontSize, sp.fontStyle)
		d := absInt(relX - px)
		if d < bestDist {
			bestDist = d
			bestByte = i
		}
		if px > relX+bestDist {
			break
		}
	}
	if dEnd := absInt(relX - sp.w); dEnd < bestDist {
		return sp.endByte
	}
	return min(sp.endByte, sp.startByte+bestByte)
}

func timelineTextOffsetAt(box timelineTextBox, x, y int) (int, bool) {
	if len(box.spans) == 0 {
		return 0, false
	}
	// Group spans by visual row (y) and choose the exact hit row or vertically closest row.
	bestRowDist := 1 << 30
	bestRowY := box.spans[0].y
	for _, sp := range box.spans {
		var d int
		if y >= sp.y && y < sp.y+sp.h {
			d = 0
		} else if y < sp.y {
			d = sp.y - y
		} else {
			d = y - (sp.y + sp.h)
		}
		if d < bestRowDist {
			bestRowDist = d
			bestRowY = sp.y
		}
	}
	var rowSpans []timelineTextSpan
	for _, sp := range box.spans {
		if absInt(sp.y-bestRowY) <= 4 {
			rowSpans = append(rowSpans, sp)
		}
	}
	if len(rowSpans) == 0 {
		return 0, false
	}
	first := rowSpans[0]
	last := rowSpans[len(rowSpans)-1]
	if x <= first.x {
		return first.startByte, true
	}
	if x >= last.x+last.w {
		return last.endByte, true
	}
	for _, sp := range rowSpans {
		if x >= sp.x && x <= sp.x+sp.w {
			return timelineTextSpanOffsetAtX(sp, x), true
		}
	}
	// Between spans on the same line: pick closest span edge.
	bestSp := rowSpans[0]
	bestDX := 1 << 30
	for _, sp := range rowSpans {
		cx := sp.x + sp.w/2
		if d := absInt(x - cx); d < bestDX {
			bestDX = d
			bestSp = sp
		}
	}
	return timelineTextSpanOffsetAtX(bestSp, x), true
}

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) || r == '_'
}

func timelineWordBounds(s string, off int) (int, int) {
	if s == "" {
		return 0, 0
	}
	off = clampRuneBoundary(s, off)
	if off >= len(s) {
		_, sz := utf8.DecodeLastRuneInString(s)
		off = max(0, len(s)-sz)
	}
	r, sz := utf8.DecodeRuneInString(s[off:])
	wantWord := isWordRune(r)
	lo := off
	for lo > 0 {
		pr, psz := utf8.DecodeLastRuneInString(s[:lo])
		if isWordRune(pr) != wantWord || pr == '\n' {
			break
		}
		lo -= psz
	}
	hi := off + sz
	for hi < len(s) {
		nr, nsz := utf8.DecodeRuneInString(s[hi:])
		if isWordRune(nr) != wantWord || nr == '\n' {
			break
		}
		hi += nsz
	}
	return lo, hi
}

func timelineParagraphBounds(s string, off int) (int, int) {
	if s == "" {
		return 0, 0
	}
	off = clampRuneBoundary(s, off)
	lo := off
	for lo > 0 && s[lo-1] != '\n' {
		lo--
	}
	hi := off
	for hi < len(s) && s[hi] != '\n' {
		hi++
	}
	return lo, hi
}

func timelineCopySelection() bool {
	sub := timelineSelectedSubstring()
	if sub == "" {
		return false
	}
	if groups != nil && selected >= 0 && selected < len(groups.rows) && blockSharingActive(groups.rows[selected].ID) {
		notice(blockSharingBlockedNotice)
		return true
	}
	copyText(sub)
	return true
}

func timelineQuoteSelectedExcerpt() bool {
	sub := strings.TrimSpace(timelineSelectedSubstring())
	if sub == "" {
		return false
	}
	m := timelineTextSel.msg
	if m.Recalled || m.Expired {
		clearTimelineTextSelection()
		return false
	}
	if groups != nil && selected >= 0 && selected < len(groups.rows) {
		row := groups.rows[selected]
		if !canReplyMessage(m, row, policyForThread(row.ID), time.Now().UnixMilli()) {
			clearTimelineTextSelection()
			return false
		}
	}
	if online != nil {
		online.cancelReply()
	}
	cp := m
	cp.Text = sub
	replyTo = &cp
	focus = "draft"
	clearTimelineTextSelection()
	return true
}

func timelinePartialPopperClick(x, y int) bool {
	if !timelineTextSel.showPopper || timelineTextSel.anchor == timelineTextSel.focus {
		return false
	}
	if timelineTextSel.quoteBtnRect.W > 0 && timelineRectContains(timelineTextSel.quoteBtnRect, x, y) {
		return timelineQuoteSelectedExcerpt()
	}
	if timelineTextSel.copyBtnRect.W > 0 && timelineRectContains(timelineTextSel.copyBtnRect, x, y) {
		timelineCopySelection()
		clearTimelineTextSelection()
		return true
	}
	if timelineTextSel.popperRect.W > 0 && timelineRectContains(timelineTextSel.popperRect, x, y) {
		return true
	}
	return false
}

func timelineTextHitAt(x, y int) (timelineTextBox, int, bool) {
	for i := len(timelineTextBoxes) - 1; i >= 0; i-- {
		box := timelineTextBoxes[i]
		for _, sp := range box.spans {
			if x >= sp.x-4 && x <= sp.x+sp.w+4 && y >= sp.y && y < sp.y+sp.h {
				if off, ok := timelineTextOffsetAt(box, x, y); ok {
					return box, off, true
				}
			}
		}
	}
	return timelineTextBox{}, 0, false
}

func timelineLinkSpanAt(x, y int) (timelineTextSpan, bool) {
	for i := len(timelineTextBoxes) - 1; i >= 0; i-- {
		for _, sp := range timelineTextBoxes[i].spans {
			if sp.isLink && x >= sp.x && x < sp.x+sp.w && y >= sp.y && y < sp.y+sp.h {
				return sp, true
			}
		}
	}
	return timelineTextSpan{}, false
}

// timelineTextMouseDown begins drag-selection or performs double-click word /
// triple-click paragraph selection inside a timeline text bubble. Returns true
// when the click was fully consumed (popper click, double/triple-click select).
func timelineTextMouseDown(x, y int, sdlClicks int) bool {
	if groups == nil || groups.picking() || len(people) == 0 || selected < 0 || selected >= len(groups.rows) {
		clearTimelineTextSelection()
		return false
	}
	if timelinePartialPopperClick(x, y) {
		return true
	}
	// Do not start text selection if pointer is on FAB, banners, quick-actions,
	// quick-react popup, or links/mentions on single-click.
	if (!groups.atLatest() && timelineFabRect.W > 0 && timelineRectContains(timelineFabRect, x, y)) ||
		(timelineBannerStackRect.W > 0 && timelineRectContains(timelineBannerStackRect, x, y)) ||
		(pinOpen && len(groups.board) > 0) {
		clearTimelineTextSelection()
		return false
	}
	if timelineReactPopup.open && timelineRectContains(timelineReactPopup.bounds, x, y) {
		return false
	}
	for _, qa := range timelineQuickActions {
		if x >= qa.x && x < qa.x+qa.w && y >= qa.y && y < qa.y+qa.h {
			return false
		}
	}
	for _, qr := range timelineQuickReactHits {
		if x >= qr.x && x < qr.x+qr.w && y >= qr.y && y < qr.y+qr.h {
			return false
		}
	}
	box, off, ok := timelineTextHitAt(x, y)
	if !ok {
		clearTimelineTextSelection()
		return false
	}
	// Clicking an inline link without dragging should open the link immediately.
	if _, overLink := timelineLinkSpanAt(x, y); overLink && sdlClicks <= 1 {
		clearTimelineTextSelection()
		return false
	}
	now := time.Now()
	clicks := sdlClicks
	if clicks <= 1 {
		if !timelineTextSel.lastClickAt.IsZero() && now.Sub(timelineTextSel.lastClickAt) <= 450*time.Millisecond &&
			absInt(x-timelineTextSel.lastClickX) <= 6 && absInt(y-timelineTextSel.lastClickY) <= 6 {
			clicks = timelineTextSel.clickCount + 1
			if clicks > 3 {
				clicks = 1
			}
		} else {
			clicks = 1
		}
	}
	timelineTextSel.lastClickAt = now
	timelineTextSel.lastClickX = x
	timelineTextSel.lastClickY = y
	timelineTextSel.clickCount = clicks
	timelineTextSel.msgKey = box.msgKey
	timelineTextSel.msg = box.msg
	timelineTextSel.startX = x
	timelineTextSel.startY = y
	timelineTextSel.dragMoved = false
	src := box.fullText
	if src == "" {
		src = box.msg.Text
	}
	switch {
	case clicks >= 3:
		lo, hi := timelineParagraphBounds(src, off)
		timelineTextSel.anchor = lo
		timelineTextSel.focus = hi
		timelineTextSel.dragging = false
		timelineTextSel.showPopper = lo < hi
		return true
	case clicks == 2:
		lo, hi := timelineWordBounds(src, off)
		timelineTextSel.anchor = lo
		timelineTextSel.focus = hi
		timelineTextSel.dragging = false
		timelineTextSel.showPopper = lo < hi
		return true
	default:
		timelineTextSel.anchor = off
		timelineTextSel.focus = off
		timelineTextSel.dragging = true
		timelineTextSel.showPopper = false
		return false
	}
}

func timelineTextMouseMove(x, y int) bool {
	if !timelineTextSel.dragging || timelineTextSel.msgKey == "" {
		return false
	}
	box, ok := timelineFindTextBox(timelineTextSel.msgKey)
	if !ok {
		return false
	}
	if !timelineTextSel.dragMoved && absInt(x-timelineTextSel.startX) <= 3 && absInt(y-timelineTextSel.startY) <= 3 {
		return false
	}
	timelineTextSel.dragMoved = true
	if off, valid := timelineTextOffsetAt(box, x, y); valid && off != timelineTextSel.focus {
		timelineTextSel.focus = off
		timelineTextSel.showPopper = false
		return true
	}
	return false
}

func timelineTextMouseUp(x, y int) bool {
	if !timelineTextSel.dragging {
		return false
	}
	timelineTextSel.dragging = false
	if timelineTextSel.dragMoved && timelineTextSel.anchor != timelineTextSel.focus {
		timelineTextSel.showPopper = true
		return true
	}
	// Plain click without drag clears empty selection.
	if timelineTextSel.anchor == timelineTextSel.focus {
		timelineTextSel.msgKey = ""
		timelineTextSel.showPopper = false
	}
	return false
}

func drawPartialQuotePopper(paneLeft, right, topEdge, bottom, hoverX, hoverY int, hasHover bool) {
	timelineTextSel.popperRect = rect{}
	timelineTextSel.quoteBtnRect = rect{}
	timelineTextSel.copyBtnRect = rect{}
	if !timelineTextSel.showPopper || timelineTextSel.anchor == timelineTextSel.focus {
		return
	}
	lo, hi, ok := timelineSelectionRange(timelineTextSel.msgKey)
	if !ok {
		return
	}
	tbox, found := timelineFindTextBox(timelineTextSel.msgKey)
	if !found || len(tbox.spans) == 0 {
		return
	}
	minX, maxX := 1<<30, -1<<30
	minY, maxY := 1<<30, -1<<30
	for _, sp := range tbox.spans {
		if sp.endByte <= lo || sp.startByte >= hi {
			continue
		}
		if sp.x < minX {
			minX = sp.x
		}
		if sp.x+sp.w > maxX {
			maxX = sp.x + sp.w
		}
		if sp.y < minY {
			minY = sp.y
		}
		if sp.y+sp.h > maxY {
			maxY = sp.y + sp.h
		}
	}
	if minX >= maxX || minY >= maxY {
		return
	}
	p := theme
	canQuoteSel := true
	if groups != nil && selected >= 0 && selected < len(groups.rows) {
		row := groups.rows[selected]
		canQuoteSel = canReplyMessage(timelineTextSel.msg, row, policyForThread(row.ID), time.Now().UnixMilli())
	}
	const popH = 32
	qLabel := "Trích dẫn"
	cLabel := "Sao chép"
	qW := 0
	if canQuoteSel {
		qW = 10 + 16 + 6 + width(qLabel, 13, 0) + 12
	}
	cW := 10 + 16 + 6 + width(cLabel, 13, 0) + 12
	sepW := 0
	if canQuoteSel {
		sepW = 1
	}
	popW := qW + sepW + cW
	px := (minX+maxX)/2 - popW/2
	if px < paneLeft+8 {
		px = paneLeft + 8
	}
	if px+popW > right-8 {
		px = right - popW - 8
	}
	py := minY - popH - 8
	if py < topEdge+4 {
		py = min(bottom-popH-4, maxY+8)
	}
	timelineTextSel.popperRect = rr(px, py, popW, popH)
	drawOverlayShadow(px, py, popW, popH, 6)
	box(px, py, popW, popH, 6, p.bg)
	curX := px
	if canQuoteSel {
		qr := rr(curX, py, qW, popH)
		timelineTextSel.quoteBtnRect = qr
		if hasHover && timelineRectContains(qr, hoverX, hoverY) {
			box(curX+2, py+2, qW-4, popH-4, 4, p.hover)
		}
		ico("Quote_24_Filled", curX+18, py+popH/2, 14, p.iconPrimary)
		str(curX+30, py+popH/2, 13, qLabel, p.fg, 0)
		curX += qW
		fill(curX, py+6, 1, popH-12, p.line)
		curX++
	}
	cr := rr(curX, py, cW, popH)
	timelineTextSel.copyBtnRect = cr
	if hasHover && timelineRectContains(cr, hoverX, hoverY) {
		box(curX+2, py+2, cW-4, popH-4, 4, p.hover)
	}
	ico("Copy_24_Line", curX+18, py+popH/2, 14, p.iconPrimary)
	str(curX+30, py+popH/2, 13, cLabel, p.fg, 0)
}

// PC 26.12.20 attaches the double click to the entire message row, not
// just the painted bubble. Keep normal hits unchanged for single clicks,
// selection, context menus, media, and read receipts.
func timelineReplyHit(x, y int) (inbox.Message, bool) {
	if _, ok := cardHitAt(x, y); ok {
		return inbox.Message{}, false
	}
	for _, sh := range timelineSenderHits {
		if x >= sh.x && x < sh.x+sh.w && y >= sh.y && y < sh.y+sh.h {
			return inbox.Message{}, false
		}
	}
	// The large emoji renderer registers the same spans as plain text.
	for _, box := range timelineTextBoxes {
		for _, sp := range box.spans {
			if x >= sp.x && x < sp.x+sp.w && y >= sp.y && y < sp.y+sp.h {
				return inbox.Message{}, false
			}
		}
	}
	for i := len(hits) - 1; i >= 0; i-- {
		h := hits[i]
		if y < h.y || y >= h.y+h.h {
			continue
		}
		inside := x >= h.x && x < h.x+h.w
		for _, b := range timelineBubbles {
			if y < b.y || y >= b.y+b.h {
				continue
			}
			// Tile hits inside photo groups are independent media actions.
			if b.isAlbum || b.centered {
				return inbox.Message{}, false
			}
			if b.msgID != h.m.ID || b.x != h.x || b.y != h.y || b.w != h.w || b.h != h.h {
				continue
			}
			if timelineState.view != groups || timelineState.threadID != groups.activeThreadID() {
				return inbox.Message{}, false
			}
			if !inside {
				if b.self {
					inside = x >= chatPaneLeftEdge()+chatPad && x < b.x
				} else {
					inside = x >= b.x+b.w && x < split()-chatPad
				}
			}
			break
		}
		if inside {
			return h.m, true
		}
	}
	return inbox.Message{}, false
}

func timelineDoubleClickReply(x, y int) bool {
	if !settingsUI.prefs.DoubleClickReply || groups == nil || groups.picking() || selected < 0 || selected >= len(groups.rows) {
		return false
	}
	m, ok := timelineReplyHit(x, y)
	if !ok || m.LocalID != "" || m.DeletedForMe || m.Transient {
		return false
	}
	status := m.EffectiveStatus()
	if status == inbox.StatusNone {
		status = deliveryStatusFromLabel(m.SendState)
	}
	if status == inbox.StatusFailed || status == inbox.StatusPending {
		return false
	}
	row := groups.rows[selected]
	now := time.Now()
	if row.Removed || !canReplyMessage(m, row, policyForThread(row.ID), now.UnixMilli()) {
		return false
	}
	if online != nil {
		online.cancelReply()
	}
	replyTo = &m
	focus = "draft"
	clearTimelineTextSelection()
	// A one-second reply highlight must not jump to the message or reset
	// the wheel anchor, unlike a search result or pin jump.
	if timelineState.view == groups && timelineState.threadID == row.ID {
		groups.highlightID = m.ID
		groups.highlightUntil = now.Add(time.Second)
	}
	return true
}

func timelineCursorPos() (int, int, bool) {
	if timelineState.hoverOverride {
		if timelineState.hoverX < 0 || timelineState.hoverY < 0 {
			return -1, -1, false
		}
		return timelineState.hoverX, timelineState.hoverY, true
	}
	if pointerInWindow && pointerX >= 0 && pointerY >= 0 && pointerX < W && pointerY < H {
		return pointerX, pointerY, true
	}
	if windowHidden || windowMinimized || win == 0 || api.GetGlobalMouseState == nil || api.GetWindowPosition == nil {
		return -1, -1, false
	}
	var gx, gy, wx, wy int32
	api.GetGlobalMouseState(&gx, &gy)
	api.GetWindowPosition(win, &wx, &wy)
	x, y := int(gx-wx), int(gy-wy)
	if x < 0 || y < 0 || x >= W || y >= H {
		return -1, -1, false
	}
	return x, y, true
}

// timelineClick handles partial-quote popper, FAB, hover emoji picker,
// quick-react 1-click thumbs-up, quick-action strip clicks, retry/seen status
// pills, reaction pills, sender name clicks, full-height quote banners, and
// interactive card sub-hits.
func timelineClick(x, y int) bool {
	if groups == nil || len(people) == 0 || selected < 0 || selected >= len(groups.rows) {
		return false
	}
	if timelinePartialPopperClick(x, y) {
		return true
	}
	if !groups.atLatest() && timelineFabRect.W > 0 && timelineRectContains(timelineFabRect, x, y) {
		groups.latest()
		return true
	}
	if hit, ok := friendPhotoAt(x, y); ok {
		openPhoto(inbox.Message{Thumb: hit.url, Text: "[Hình ảnh]", Transient: true})
		return true
	}
	if timelineReactPopup.open && timelineRectContains(timelineReactPopup.bounds, x, y) {
		for _, eh := range timelineReactPopup.emojiHits {
			if x >= eh.x && x < eh.x+eh.w && y >= eh.y && y < eh.y+eh.h {
				sendTimelineReaction(timelineReactPopup.msg, eh.emoji)
				timelineReactPopup = timelineReactPopupState{}
				return true
			}
		}
		return true
	}
	for _, qr := range timelineQuickReactHits {
		if x >= qr.x && x < qr.x+qr.w && y >= qr.y && y < qr.y+qr.h {
			// Single-click sends default thumbs-up (👍) or repeats user's active reaction.
			em := "👍"
			if qr.activeEm != "" {
				em = qr.activeEm
			}
			sendTimelineReaction(qr.m, em)
			timelineReactPopup = timelineReactPopupState{}
			return true
		}
	}
	for _, qa := range timelineQuickActions {
		if x >= qa.x && x < qa.x+qa.w && y >= qa.y && y < qa.y+qa.h {
			m := qa.m
			switch qa.kind {
			case "quote":
				if !m.Recalled && !m.Expired {
					if online != nil {
						online.cancelReply()
					}
					cp := m
					replyTo = &cp
					focus = "draft"
				}
				return true
			case "forward":
				if !m.Recalled && !m.Expired {
					forwardMenu(m, qa.x, qa.y)
				}
				return true
			case "react":
				reactMenu(m, qa.x, qa.y)
				return true
			case "more":
				messageMenu(m, qa.x, qa.y)
				return true
			case "retry":
				if m.LocalID != "" && online != nil {
					online.pendingMenu(m.LocalID, qa.x, qa.y)
					return true
				}
				return false
			}
		}
	}
	for _, h := range reactionHits {
		if x >= h.x && x < h.x+h.w && y >= h.y && y < h.y+h.h {
			showReactors(h.m)
			return true
		}
	}
	for _, st := range timelineStatusPills {
		if x >= st.x && x < st.x+st.w && y >= st.y && y < st.y+st.h {
			if st.state == "failed" && st.msg.LocalID != "" && online != nil {
				online.pendingMenu(st.msg.LocalID, x, y)
				return true
			}
			if st.state == "seen" && st.msg.ID != "" {
				messageInfo(st.msg)
				return true
			}
		}
	}
	for _, sh := range timelineSenderHits {
		if x >= sh.x && x < sh.x+sh.w && y >= sh.y && y < sh.y+sh.h {
			openTimelineSenderProfile(sh.m)
			return true
		}
	}
	for _, q := range timelineQuoteBoxes {
		if x >= q.x && x < q.x+q.w && y >= q.y && y < q.y+q.h {
			if groups != nil && selected >= 0 && selected < len(groups.rows) {
				jumpMessage(selected, groups.rows[selected].ID, q.mid, "")
			}
			return true
		}
	}
	if activateCardHit(x, y) {
		return true
	}
	return false
}

func openTimelineSenderProfile(m inbox.Message) {
	if groups == nil || selected < 0 || selected >= len(groups.rows) {
		return
	}
	row := groups.rows[selected]
	if row.Direct {
		if !isCloudThreadSlot(selected) {
			openPeerProfile(selected)
		}
		return
	}
	uid := normalizeUserID(model.ID(m.UID))
	if uid == "" {
		return
	}
	if isSelfUID(uid) {
		openSelfProfile()
		return
	}
	target := model.ID("u" + uid.String())
	for i, r := range groups.rows {
		if r.ID == target {
			openPeerProfile(i)
			return
		}
	}
	avt := ""
	if online != nil {
		avt = online.senderPhoto(uid.String())
	}
	if avt == "" && groups.senderPhotos != nil {
		avt = groups.senderPhotos[uid.String()]
	}
	openProfileByUser(&model.UserProfile{
		UID:         uid,
		DisplayName: m.Sender,
		Avatar:      avt,
	}, "")
}

func timelineRectContains(r rect, x, y int) bool {
	return x >= int(r.X) && x < int(r.X+r.W) && y >= int(r.Y) && y < int(r.Y+r.H)
}

func (g *groupView) resetScroll() {
	if selected >= 0 && selected < len(g.rows) {
		g.incomingAtBottom = g.rows[selected].Incoming
	}
	g.detached = false
	g.noOlder = false
	g.pageOffset = 0
	g.scrollPixels = 0
	timelineState.measured = nil
	timelineState.paintedAnchorID, timelineState.paintedAnchorH = "", 0
	timelineState.olderEdge = ""
	timelineState.albums = timelineAlbumCache{}
	timelineState.documents = documentView{}
	timelineState.jumpTile = ""
	g.dbOffset = 0
	g.cursors = nil
	g.cursor = -1
	boardIndex = 0
	pinOpen = false
	pinDropScroll = 0
	timelineState.view = g
	timelineState.threadID = g.activeThreadID()
	timelineState.anchorID = ""
	timelineState.unreadExtra = 0
	if timelineState.unreadThreadID != timelineState.threadID {
		timelineState.unreadBoundaryID = ""
	}
}

func (g *groupView) latest() {
	if online != nil && childChatContext == nil {
		online.cancelSearch()
	}
	if live && online != nil && childChatContext == nil && (g.detached || online.before.ID != "") {
		// Invalidate a late page so it cannot jump back after the user returns.
		online.schedule(online.current)
	}
	g.resetScroll()
	if local != nil {
		local.loadPage()
	} else if g.store != nil {
		g.read(-1)
	}
}

func (g *groupView) scroll(delta int) {
	g.scrollWithStep(delta, 2)
}

// scrollWheel applies a mouse/trackpad wheel delta to the timeline. SDL's
// wheel y value is a device-dependent tick count, while the keyboard path
// above intentionally moves two messages per unit. Keeping a separate wheel
// path prevents a high-resolution wheel packet from jumping through a large
// portion of the conversation in one event. Pixel progress is retained until
// the current card has actually crossed the viewport edge, so a 300px photo
// does not jump by its full height on a single wheel tick.
func (g *groupView) scrollWheel(delta int) {
	g.scrollWheelPixels(normalizeTimelineWheel(delta) * timelineWheelPixels)
}

func (g *groupView) scrollWheelPixels(delta int) {
	if delta == 0 {
		return
	}
	if online != nil && childChatContext == nil {
		online.cancelSearch()
	}
	if g == nil || len(g.page) == 0 || delta < 0 && g.atLatest() {
		return
	}
	g.pageOffset = min(max(0, g.pageOffset), len(g.page)-1)
	timelineState.jumpTile = ""
	distance := absInt(delta)
	if delta > 0 {
		distance = g.limitOlderScroll(distance)
		if distance == 0 {
			return
		}
		g.scrollPixels += distance
		for {
			first, after := g.timelineRow(g.pageOffset)
			extent := g.timelineScrollExtent(first)
			if g.scrollPixels < extent {
				break
			}
			g.scrollPixels -= extent
			if after < len(g.page) {
				g.pageOffset = after
				g.captureScrollAnchor()
				continue
			}
			// At the oldest loaded item. Keep the partial pixel position while
			// requesting more history, then let the existing paging path replace
			// the page when data arrives.
			g.scrollPixels = extent - 1
			if live && online != nil && len(g.cursors) == 0 {
				if !g.syncing && !g.noOlder {
					g.requestTimelineEdge(false)
				}
			} else if g.older >= 0 && len(g.cursors) < 256 && (local != nil || g.store != nil) {
				prev, next := g.cursor, g.older
				if local != nil {
					g.dbOffset += 64
					local.loadPage()
				} else if g.store != nil {
					g.read(next)
				}
				if len(g.page) > 0 {
					g.cursors = append(g.cursors, prev)
					g.pageOffset = 0
					g.scrollPixels = 0
					g.captureScrollAnchor()
				}
			}
			break
		}
		g.captureScrollAnchor()
		return
	}

	g.scrollPixels -= distance
	// refresh defers new messages while the reader is scrolled up. Landing
	// exactly at the bottom must reload them just like scrolling past it.
	for g.scrollPixels < 0 || g.atLatest() {
		first, _ := g.timelineRow(g.pageOffset)
		if first > 0 {
			g.pageOffset, _ = g.timelineRow(first - 1)
			g.scrollPixels += g.timelineScrollExtent(g.pageOffset)
			g.captureScrollAnchor()
			continue
		}
		// There is no newer loaded page. Reuse the normal latest transition
		// and do not leave a negative pixel offset for the renderer.
		g.scrollPixels = 0
		if g.detached && online != nil && online.archive != nil {
			if !g.syncing {
				g.requestTimelineEdge(true)
			}
			break
		}
		if len(g.cursors) > 0 {
			j := len(g.cursors) - 1
			cursor := g.cursors[j]
			g.cursors = g.cursors[:j]
			if local != nil {
				g.dbOffset = max(0, g.dbOffset-64)
				local.loadPage()
			} else if g.store != nil {
				g.read(cursor)
			}
			g.pageOffset = max(0, len(g.page)-1)
			g.scrollPixels = 0
			g.captureScrollAnchor()
		} else {
			g.latest()
		}
		break
	}
	g.captureScrollAnchor()
}

func (g *groupView) requestTimelineEdge(newer bool) {
	if online == nil || len(g.page) == 0 {
		return
	}
	edge := g.page[len(g.page)-1]
	if newer {
		edge = g.page[0]
	}
	if pc := childChatContext; pc != nil {
		if pc.requestArchiveWindow(edge, newer, true) {
			g.syncing = true
		}
		return
	}
	if !newer {
		online.earlier(edge)
		return
	}
	online.schedule(online.current)
	online.before = inbox.Message{ID: edge.ID, At: edge.At}
	online.newer = true
	online.due = time.Now()
}

const timelineWheelPixels = 48

// Return the half-open range occupied by a painted row. Navigation may have
// selected an individual album member, so keep pageOffset as the search
// cursor until the reader actually crosses into the adjacent row.
func (g *groupView) timelineRow(index int) (int, int) {
	if timelineState.view == g && timelineState.threadID == g.activeThreadID() && index >= 0 && index < len(g.page) {
		docs := &timelineState.documents
		page, pos := g.page, index
		projected := docs.projected(page, index)
		if projected {
			page, pos = docs.visible, docs.paint[index]
		}
		lo, hi := pos, pos+1
		if span, ok := timelineState.albums.rows[page[pos].ID]; ok {
			start := pos - span.before
			end := start + span.size
			if start >= 0 && end <= len(page) && page[start].ID == span.head && page[end-1].ID == span.tail {
				lo, hi = start, end
			}
		}
		if projected {
			return docs.starts[lo], docs.starts[hi]
		}
		return lo, hi
	}
	return index, index + 1
}

// The anchor is at the bottom of the chat. Moving the oldest message to
// that edge would leave a blank viewport, even in a three-message chat.
// Count only the painted portion on screen and any rows still above it.
func (g *groupView) olderScrollRoom(limit int) (int, bool) {
	if timelineState.view != g || timelineState.measuredThread != g.activeThreadID() ||
		timelineState.measuredWidth != split()-chatPaneLeftEdge() || timelineState.viewportHeight <= 0 ||
		len(timelineState.measured) == 0 || g.pageOffset < 0 || g.pageOffset >= len(g.page) {
		return limit, false
	}
	room := -timelineState.viewportHeight - g.scrollPixels
	for i := g.pageOffset; i < len(g.page); {
		first, after := g.timelineRow(i)
		i = after
		m := timelineState.documents.message(g.page, first)
		h, ok := timelineState.measured[m.ID]
		if !ok {
			// A new page has no measurements yet. Reserve a single line
			// per unseen row until the next paint measures its full extent.
			h = timelineWheelPixels
		}
		room += h
		if room >= limit {
			return limit, true
		}
	}
	return max(0, room), true
}

func (g *groupView) limitOlderScroll(distance int) int {
	if !live || online == nil || len(g.cursors) != 0 {
		return distance
	}
	room, measured := g.olderScrollRoom(distance)
	if !measured || room >= distance {
		return distance
	}
	if !g.noOlder && !g.syncing {
		g.requestTimelineEdge(false)
		if g.syncing {
			timelineState.olderEdge = g.page[len(g.page)-1].ID
		}
	}
	return room
}

// Prefer the exact distance between painted items, including wrapped text,
// date dividers and reactions. Use the card layout before the first paint.
func (g *groupView) timelineScrollExtent(index int) int {
	if g == nil || index < 0 || index >= len(g.page) {
		return timelineWheelPixels
	}
	m := timelineState.documents.message(g.page, index)
	if timelineState.measuredThread == g.activeThreadID() && timelineState.measuredWidth == split()-chatPaneLeftEdge() && m.ID != "" {
		if h, ok := timelineState.measured[m.ID]; ok {
			return max(1, h)
		}
	}
	maxW := max(110, min(630, (split()-chatPaneLeftEdge())*78/100-24))
	h := 64
	if card := cardPresentation(m, m.Details(), maxW); card != nil {
		h = card.h
	}
	return max(timelineWheelPixels, h+timelineGapDivider)
}

// normalizeTimelineWheel bounds a single SDL wheel event. Trackpads and some
// Windows mouse drivers report bursts larger than one tick. The browser
// implementation consumes those as incremental scrollTop updates, so the
// native view must not turn one packet into dozens of message-row moves.
func normalizeTimelineWheel(delta int) int {
	const maxWheelUnits = 3
	if delta > maxWheelUnits {
		return maxWheelUnits
	}
	if delta < -maxWheelUnits {
		return -maxWheelUnits
	}
	return delta
}

func (g *groupView) scrollWithStep(delta, rowsPerUnit int) {
	if online != nil && childChatContext == nil {
		online.cancelSearch()
	}
	if len(g.page) == 0 {
		return
	}
	// Keyboard paging is discrete. Clear any partial wheel position before
	// applying its historical row-step behavior.
	g.scrollPixels = 0
	timelineState.jumpTile = ""
	if rowsPerUnit < 1 {
		rowsPerUnit = 1
	}
	g.pageOffset = min(max(0, g.pageOffset), len(g.page)-1)
	for i := 0; i < min(12, absInt(delta)*rowsPerUnit); i++ {
		first, after := g.timelineRow(g.pageOffset)
		if delta > 0 {
			if live && online != nil && len(timelineState.measured) != 0 {
				extent := g.timelineScrollExtent(first)
				if room := g.limitOlderScroll(extent); room < extent {
					g.scrollPixels = room
					g.captureScrollAnchor()
					break
				}
			}
			if after < len(g.page) {
				g.pageOffset = after
				g.captureScrollAnchor()
				continue
			}
			if live && online != nil && len(g.cursors) == 0 {
				if g.syncing {
					break
				}
				if !g.noOlder {
					g.requestTimelineEdge(false)
					break
				}
				if online.archive != nil {
					break
				}
			}
			if g.older < 0 || len(g.cursors) >= 256 {
				break
			}
			prev := g.cursor
			next := g.older
			if local != nil {
				g.dbOffset += 64
				local.loadPage()
			} else if g.store != nil {
				g.read(next)
			}
			if len(g.page) == 0 {
				g.latest()
				break
			}
			g.cursors = append(g.cursors, prev)
			g.pageOffset = 0
			g.captureScrollAnchor()
		} else {
			if first > 0 {
				g.pageOffset, _ = g.timelineRow(first - 1)
				if g.atLatest() && local == nil {
					if selected >= 0 && selected < len(g.rows) {
						g.incomingAtBottom = g.rows[selected].Incoming
					}
					timelineState.anchorID = ""
					timelineState.unreadExtra = 0
					if g.store != nil {
						g.read(-1)
					}
				} else {
					g.captureScrollAnchor()
				}
				continue
			}
			if g.detached && online != nil && online.archive != nil {
				if !g.syncing {
					g.requestTimelineEdge(true)
				}
				break
			}
			if len(g.cursors) == 0 {
				g.latest()
				break
			}
			j := len(g.cursors) - 1
			cursor := g.cursors[j]
			g.cursors = g.cursors[:j]
			if local != nil {
				g.dbOffset = max(0, g.dbOffset-64)
				local.loadPage()
			} else if g.store != nil {
				g.read(cursor)
			}
			g.pageOffset = max(0, len(g.page)-1)
			g.captureScrollAnchor()
		}
	}
}

func absInt(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func wrapText(text string, maxWidth, limit int) []string {
	if limit < 1 {
		return nil
	}
	text = displayText(strings.ReplaceAll(text, "\r\n", "\n"))
	lines := make([]string, 0, 3)
	for len(lines) < limit {
		part, after, newline := strings.Cut(text, "\n")
		if part == "" {
			lines = append(lines, "")
		}
		for len(part) > 0 && len(lines) < limit {
			end := min(len(part), max(32, maxWidth))
			for end < len(part) && !utf8.RuneStart(part[end]) {
				end--
			}
			if width(part[:end], 15, 0) > maxWidth {
				rs := []rune(part[:end])
				l, r := 1, len(rs)
				for l < r {
					mid := (l + r + 1) / 2
					if width(string(rs[:mid]), 15, 0) <= maxWidth {
						l = mid
					} else {
						r = mid - 1
					}
				}
				end = len(string(rs[:l]))
				if b := strings.LastIndexByte(part[:end], ' '); b > 0 && b > end/2 {
					end = b
				}
			}
			lines = append(lines, part[:end])
			part = strings.TrimLeft(part[end:], " \t")
		}
		if len(lines) == limit && (part != "" || newline) {
			lines[limit-1] = trim(lines[limit-1]+"…", maxWidth, 15, 0)
			break
		}
		if !newline {
			break
		}
		text = after
	}
	return lines
}

func initialAvatar(name string, x, y, d int) {
	r, _ := utf8.DecodeRuneInString(strings.TrimSpace(name))
	box(x, y, d, d, d/2, theme.selected)
	if r != utf8.RuneError {
		center(x+d/2, y+d/2, d*2/5, strings.ToUpper(string(r)), theme.accent, 1)
	} else {
		ico("tab-contact", x+d/2, y+d/2, d/2, theme.accent)
	}
}

func timelineSenderKey(m inbox.Message) string {
	if m.Self {
		return "@self"
	}
	if m.UID != "" {
		return "u:" + m.UID
	}
	return "n:" + m.Sender
}

func timelineIsCenteredMessage(m inbox.Message, x inbox.Extra) bool {
	if m.Recalled || m.Expired {
		return false
	}
	switch x.Kind(m) {
	case inbox.MsgTypeGroupEvent, inbox.MsgTypeInfoChat, inbox.MsgTypeKickGroup, inbox.MsgTypeDisbandGroup,
		inbox.MsgTypePinEvent, inbox.MsgTypeTopicEvent, inbox.MsgTypeNotePin, inbox.MsgTypeECard,
		inbox.MsgTypePoll, inbox.MsgTypeReminder, inbox.MsgTypeReminderDone:
		return true
	}
	return false
}

func timelineSameBlock(older, newer inbox.Message) bool {
	if older.Self != newer.Self {
		return false
	}
	if older.Recalled != newer.Recalled || older.Expired != newer.Expired {
		return false
	}
	if timelineSenderKey(older) != timelineSenderKey(newer) {
		return false
	}
	if older.At > 0 && newer.At > 0 {
		if dayStart(time.UnixMilli(older.At)) != dayStart(time.UnixMilli(newer.At)) {
			return false
		}
		gap := newer.At - older.At
		if gap < 0 || gap > timelineGroupWindowMS {
			return false
		}
	}
	if timelineIsCenteredMessage(older, older.Details()) || timelineIsCenteredMessage(newer, newer.Details()) {
		return false
	}
	return true
}

type timelineQuoteView struct {
	show     bool
	vanished bool
	targetID string
	sender   string
	body     string
	thumbURL string
	kind     model.MsgType
	hasThumb bool
	h        int
}

func buildTimelineQuote(g *groupView, m inbox.Message, x inbox.Extra, page []inbox.Message) timelineQuoteView {
	if m.Recalled || m.Expired {
		return timelineQuoteView{}
	}
	qi := x.QuoteInfo()
	if m.Quote == "" && qi == nil {
		return timelineQuoteView{}
	}
	q := timelineQuoteView{show: true, targetID: x.QuoteID}
	if qi != nil {
		if q.targetID == "" && !qi.MsgID.IsEmpty() {
			q.targetID = qi.MsgID.String()
		}
		q.sender = qi.SenderName
		q.kind = qi.MsgType
		q.thumbURL = qi.Thumbnail
		if q.thumbURL == "" && (q.kind == model.MsgTypePhoto || q.kind == model.MsgTypeSticker || q.kind == model.MsgTypeGIF) {
			q.thumbURL = qi.URL
		}
		switch q.kind {
		case model.MsgTypePhoto:
			q.body = qi.Description
			if q.body == "" {
				q.body = qi.Text
			}
			if q.body == "" {
				q.body = "[Hình ảnh]"
			}
		case model.MsgTypeVideo:
			q.body = qi.Title
			if q.body == "" {
				q.body = "[Video]"
			}
		case model.MsgTypeSticker:
			q.body = "[Sticker]"
		case model.MsgTypeGIF:
			q.body = "[GIF]"
		case model.MsgTypeFile:
			if qi.FileName != "" {
				q.body = "[Tệp] " + qi.FileName
			} else if qi.Title != "" {
				q.body = "[Tệp] " + qi.Title
			} else {
				q.body = "[Tệp đính kèm]"
			}
		case model.MsgTypeVoice:
			q.body = "[Tin nhắn thoại]"
		case model.MsgTypeLink:
			q.body = qi.Title
			if q.body == "" {
				q.body = qi.URL
			}
		case model.MsgTypeContact:
			q.body = qi.Title
			if q.body == "" {
				q.body = "[Danh thiếp]"
			}
		case model.MsgTypeLocation:
			q.body = qi.Title
			if q.body == "" {
				q.body = "[Vị trí]"
			}
		default:
			q.body = qi.Text
			if q.body == "" {
				q.body = qi.Title
			}
		}
	}
	if q.body == "" {
		q.body = m.Quote
	}
	// Resolve missing sender or recalled tombstone status from loaded page.
	if q.targetID != "" {
		for _, cand := range page {
			if cand.ID == q.targetID {
				if cand.Recalled || cand.Expired {
					q.vanished = true
				}
				if q.sender == "" {
					if cand.Self {
						q.sender = "Bạn"
					} else {
						q.sender = cand.Sender
					}
				}
				break
			}
		}
	}
	if q.kind == model.MsgTypeUndo ||
		q.body == "Tin nhắn đã thu hồi" ||
		q.body == "Tin nhắn đã được thu hồi" ||
		q.body == "Tin nhắn đã hết hạn" {
		q.vanished = true
	}
	if q.vanished {
		q.sender = ""
		q.body = "Tin nhắn đã được thu hồi"
		q.hasThumb = false
		q.targetID = ""
		q.h = 34
		return q
	}
	switch q.kind {
	case model.MsgTypePhoto, model.MsgTypeVideo, model.MsgTypeSticker, model.MsgTypeGIF, model.MsgTypeFile, model.MsgTypeVoice, model.MsgTypeLocation:
		q.hasThumb = true
		q.h = 52
	default:
		if q.thumbURL != "" {
			q.hasThumb = true
			q.h = 52
		} else if q.sender != "" {
			q.h = 46
		} else {
			q.h = 36
		}
	}
	return q
}

func drawQuoteThumbnail(q timelineQuoteView, x, y int, tp timelinePalette) {
	p := theme
	switch q.kind {
	case model.MsgTypeVoice:
		box(x, y+1, 38, 38, 19, tp.quoteThumbBg)
		ico("videocall_sound_on", x+19, y+20, 17, p.accent)
	case model.MsgTypeFile:
		box(x+2, y, 34, 40, 4, tp.quoteThumbBg)
		ico("File_24_Line", x+19, y+20, 18, p.accent)
	case model.MsgTypeLocation:
		if !drawPCAssetRounded("chat_bubble_map.png", x, y, 40, 40, 4, 4, 4, 4, true) {
			box(x, y, 40, 40, 4, tp.quoteThumbBg)
			ico("Location_24_Line", x+20, y+20, 18, p.accent)
		}
	default:
		if t := previewTexture(q.thumbURL); t != nil {
			drawRoundedTex(t, x, y, 40, 40, 4, 4, 4, 4, true)
		} else {
			box(x, y, 40, 40, 4, tp.quoteThumbBg)
			ic := "Photo_24_Line"
			switch q.kind {
			case model.MsgTypeVideo:
				ic = "Video_24_Line"
			case model.MsgTypeSticker:
				ic = "Sticker_24_Line"
			case model.MsgTypeGIF:
				ic = "icon-gif"
			}
			ico(ic, x+20, y+20, 18, p.sub)
		}
		if q.kind == model.MsgTypeVideo {
			box(x+11, y+11, 18, 18, 9, p.toastBg)
			ico("Play_24_Filled", x+20, y+20, 10, p.onColor)
		}
	}
}

func drawTimelineQuote(q timelineQuoteView, x, y, w int, own, isSelected bool, tp timelinePalette) {
	p := theme
	bg := tp.quoteIncoming
	if isSelected {
		if own {
			bg = tp.quoteSelectedOut
		} else {
			bg = tp.quoteSelectedIn
		}
	} else if own {
		bg = tp.quoteOutgoing
	}
	box(x, y, w, q.h, pcQuoteCardR, bg)
	lineCol := tp.quoteLine
	if q.vanished {
		lineCol = p.soft
	}
	fill(x+8, y+7, pcQuoteLineW, q.h-14, lineCol)
	tx := x + 18
	if q.vanished {
		str(tx, y+q.h/2, 14, trim(q.body, w-26, 14, 0), p.soft, 0)
		return
	}
	if q.hasThumb {
		drawQuoteThumbnail(q, tx, y+(q.h-40)/2, tp)
		tx += 48
	}
	avail := max(30, x+w-tx-8)
	if q.sender != "" {
		str(tx, y+15, 13, trim(q.sender, avail, 13, 1), p.fg, 1)
		str(tx, y+34, 14, trim(displayText(q.body), avail, 14, 0), tp.quoteText, 0)
	} else {
		str(tx, y+q.h/2, 14, trim(displayText(q.body), avail, 14, 0), tp.quoteText, 0)
	}
}

type timelineDeliveryInfo struct {
	show  bool
	state string // "sending", "sent", "delivered", "seen", "failed"
	icon  string
	label string
}

func classifyDeliveryLabel(raw string, localID, msgID string) (state, icon, label string) {
	lower := strings.ToLower(strings.TrimSpace(raw))
	switch {
	case strings.Contains(lower, "chưa thành công") || strings.Contains(lower, "chưa gửi") || strings.Contains(lower, "thất bại") || strings.Contains(lower, "lỗi"):
		return "failed", "Warning_Circle_24_Line", "Chưa gửi được"
	case strings.Contains(lower, "đang gửi") || localID != "":
		return "sending", "Clock_24_Line", "Đang gửi"
	case strings.Contains(lower, "đã xem"):
		return "seen", "Eye_On_24_Line", "Đã xem"
	case strings.Contains(lower, "đã nhận"):
		return "delivered", "Duo_Check_24_Line", "Đã nhận"
	case strings.Contains(lower, "đã gửi") || msgID != "":
		return "sent", "Check_24_Line", "Đã gửi"
	default:
		return "", "", ""
	}
}

func deliveryStatusFromLabel(raw string) inbox.DeliveryStatus {
	lower := strings.ToLower(strings.TrimSpace(raw))
	switch {
	case lower == "":
		return inbox.StatusNone
	case strings.Contains(lower, "thất bại") || strings.Contains(lower, "lỗi"):
		return inbox.StatusFailed
	case strings.Contains(lower, "đang gửi") || strings.Contains(lower, "chờ gửi"):
		return inbox.StatusPending
	case strings.Contains(lower, "đã xem"):
		return inbox.StatusSeen
	case strings.Contains(lower, "đã nhận"):
		return inbox.StatusDelivered
	case strings.Contains(lower, "đã gửi"):
		return inbox.StatusSent
	default:
		return inbox.StatusNone
	}
}

func labelFromDeliveryStatus(st inbox.DeliveryStatus) string {
	switch st {
	case inbox.StatusFailed:
		return "Gửi thất bại"
	case inbox.StatusPending:
		return "Đang gửi"
	case inbox.StatusSeen:
		return "Đã xem"
	case inbox.StatusDelivered:
		return "Đã nhận"
	case inbox.StatusSent:
		return "Đã gửi"
	default:
		return ""
	}
}

func resolveTimelineDelivery(g *groupView, m inbox.Message, idx int, page []inbox.Message, latestVisibleIdx int) timelineDeliveryInfo {
	if !m.Self || m.Recalled || m.Expired {
		return timelineDeliveryInfo{}
	}
	best := inbox.MergeStatus(deliveryStatusFromLabel(m.SendState), m.Status)
	if online != nil && g != nil && selected >= 0 && selected < len(g.rows) {
		tid := g.rows[selected].ID
		if m.ID != "" && !m.HasProvisionalID() {
			best = inbox.MergeStatus(best, deliveryStatusFromLabel(online.receipt(tid, m.ID)))
		}
		best = inbox.MergeStatus(best, online.threadReceiptStatus(tid, m))
	}
	raw := labelFromDeliveryStatus(best)
	if raw == "" {
		raw = m.SendState
	}
	if raw == "" && m.ID != "" {
		raw = "Đã gửi"
	}
	state, icon, label := classifyDeliveryLabel(raw, m.LocalID, m.ID)
	if state == "" {
		return timelineDeliveryInfo{}
	}
	// Match Zalo PC's isShowMessageStatus():
	// - always show on failed messages
	// - show on sending messages when last in sending run
	// - show sent/delivered/seen on the newest visible message in the chat
	show := false
	switch state {
	case "failed":
		show = true
	case "sending":
		if idx == latestVisibleIdx || idx == 0 {
			show = true
		} else {
			nextState, _, _ := classifyDeliveryLabel(page[idx-1].SendState, page[idx-1].LocalID, page[idx-1].ID)
			show = !page[idx-1].Self || nextState != "sending"
		}
	default:
		if (idx == 0 || idx == latestVisibleIdx) && g.atLatest() {
			show = true
		}
	}
	if !show {
		return timelineDeliveryInfo{}
	}
	return timelineDeliveryInfo{show: true, state: state, icon: icon, label: label}
}

func resolveSeenPeerUIDsForMsg(g *groupView, m inbox.Message) ([]model.ID, bool) {
	uids, locked := resolveSeenPeerUIDs(g, m.ID)
	if locked || len(uids) > 0 || online == nil || g == nil || selected < 0 || selected >= len(g.rows) {
		return uids, locked
	}
	row := g.rows[selected]
	var selfID model.ID
	if online.c != nil {
		selfID = online.c.SelfID()
	}
	for _, uid := range online.threadWatermarkSeenPeers(row.ID, m) {
		if uid != "" && uid != selfID {
			uids = append(uids, uid)
		}
	}
	if len(uids) == 0 && row.Direct && !isCloudThreadSlot(selected) && row.ID != "" {
		if peerUID := normalizeUserID(row.ID); peerUID != "" {
			uids = []model.ID{peerUID}
		}
	}
	slices.SortFunc(uids, func(a, b model.ID) int { return strings.Compare(a.String(), b.String()) })
	return uids, false
}

func resolveSeenPeerUIDs(g *groupView, msgID string) ([]model.ID, bool) {
	if g == nil || selected < 0 || selected >= len(g.rows) {
		return nil, false
	}
	row := g.rows[selected]
	// Respect group LockViewMember privacy flag: hide individual member seen
	// avatars for non-admins and fall back to Eye_On_24_Line + "Đã xem".
	if !canShowReceiptPeers(online, row) {
		return nil, true
	}
	var seenUIDs []model.ID
	if online != nil && msgID != "" {
		rawTID := row.ID
		tid := normalizeOutboxThread(rawTID)
		detail, ok := online.activity.byMessage[receiptKey{tid, model.ID(msgID)}]
		if !ok && rawTID != tid {
			detail, ok = online.activity.byMessage[receiptKey{rawTID, model.ID(msgID)}]
		}
		if ok && len(detail.peers) > 0 {
			var selfID model.ID
			if online.c != nil {
				selfID = online.c.SelfID()
			}
			for uid, kind := range detail.peers {
				if kind == readByPeer && uid != "" && uid != selfID {
					seenUIDs = append(seenUIDs, uid)
				}
			}
		}
	}
	// 1-1 peer fallback: if message is seen in a 1-1 DM without explicit peers map,
	// synthesize the peer UID so .seen-msg-stt renders the peer's 15x15 avatar.
	if len(seenUIDs) == 0 && row.Direct && !isCloudThreadSlot(selected) && row.ID != "" {
		peerUID := normalizeUserID(row.ID)
		if peerUID != "" {
			seenUIDs = []model.ID{peerUID}
		}
	}
	slices.SortFunc(seenUIDs, func(a, b model.ID) int { return strings.Compare(a.String(), b.String()) })
	return seenUIDs, false
}

func drawTimelineStatusPill(g *groupView, d timelineDeliveryInfo, rightEdge, topY int, m inbox.Message, tp timelinePalette) int {
	if !d.show {
		return 0
	}
	p := theme
	msgID := m.ID
	// Zalo PC .seen-msg-stt: compact 15x15 circular seen avatars right-aligned.
	// Total slots NEVER exceed 4: if len(seenUIDs) > 4, show 3 avatars + "+N" pill!
	if d.state == "seen" && g != nil && selected >= 0 && selected < len(g.rows) {
		seenUIDs, locked := resolveSeenPeerUIDsForMsg(g, m)
		if !locked && len(seenUIDs) > 0 && selected >= 0 && selected < len(g.rows) {
			const avaSz = pcSeenAvaSz
			const maxSlots = 4
			shown := len(seenUIDs)
			extra := 0
			if len(seenUIDs) > maxSlots {
				shown = maxSlots - 1 // 3 avatars + 1 "+N" pill = 4 total slots
				extra = len(seenUIDs) - shown
			}
			curRight := rightEdge
			ay := topY + (timelineStatusPillH-avaSz)/2
			if extra > 0 {
				more := "+" + strconv.Itoa(extra)
				mw := max(18, width(more, 11, 1)+8)
				curRight -= mw
				boxRGBA(curRight, ay, mw, avaSz, 8, p.borderAlpha)
				center(curRight+mw/2, ay+avaSz/2, 11, more, p.sub, 1)
				curRight -= 3
			}
			row := g.rows[selected]
			for j := shown - 1; j >= 0; j-- {
				uid := seenUIDs[j]
				curRight -= avaSz
				link := ""
				if row.Direct && normalizeUserID(row.ID) == uid {
					link = row.Avatar
				}
				if link == "" && g.senderPhotos != nil {
					link = g.senderPhotos[uid.String()]
				}
				if link == "" && online != nil {
					link = online.senderPhoto(uid.String())
				}
				if photos != nil && link != "" && photos.showOwner("u:"+uid.String(), link, curRight, ay, avaSz) {
					// drawn real avatar
				} else if row.Direct && !live && selected < len(people) {
					user(selected, curRight, ay, avaSz)
				} else {
					name := uid.String()
					if row.Direct && selected < len(people) && people[selected].name != "" {
						name = people[selected].name
					}
					drawFallbackAvatar(uid.String(), name, curRight, ay, avaSz)
				}
				if j > 0 {
					curRight -= 3
				}
			}
			totalW := rightEdge - curRight
			timelineStatusPills = append(timelineStatusPills, timelineStatusRect{
				x: curRight, y: topY, w: totalW, h: timelineStatusPillH,
				state: d.state, label: d.label, msgID: msgID, msg: m, seenUIDs: seenUIDs,
			})
			return totalW
		}
	}
	fg := p.onColor
	textW := width(d.label, 12, 0)
	pillW := 6 + 14 + 4 + textW + 8
	px := rightEdge - pillW
	if d.state == "failed" {
		// Upstream .bubble-message-status.--error: --R30 (#f39b9b light / #7b0f0f dark) + white text.
		box(px, topY, pillW, timelineStatusPillH, pcStatusPillR, tp.errorStatusBg)
		fg = tp.errorStatusFg
	} else {
		boxRGBA(px, topY, pillW, timelineStatusPillH, pcStatusPillR, p.stampAlpha)
	}
	ico(d.icon, px+13, topY+timelineStatusPillH/2, 13, fg)
	str(px+24, topY+timelineStatusPillH/2, 12, d.label, fg, 0)
	timelineStatusPills = append(timelineStatusPills, timelineStatusRect{
		x: px, y: topY, w: pillW, h: timelineStatusPillH,
		state: d.state, label: d.label, msgID: msgID, msg: m,
	})
	return pillW
}

func timelineMatchUID(a, b model.ID) bool {
	na := normalizeUserID(a)
	nb := normalizeUserID(b)
	if na != "" && nb != "" {
		return na == nb
	}
	sa := strings.TrimPrefix(strings.TrimSpace(a.String()), "u")
	sb := strings.TrimPrefix(strings.TrimSpace(b.String()), "u")
	return sa != "" && sa == sb
}

func timelineSenderGroupRole(g *groupView, m inbox.Message) string {
	if g == nil || selected < 0 || selected >= len(g.rows) {
		return ""
	}
	row := g.rows[selected]
	if row.Direct || row.ID == "" {
		return ""
	}
	policy := policyForThread(row.ID)
	if !policy.KnownGroup {
		return ""
	}
	var uid model.ID
	if m.Self {
		if online != nil && online.c != nil {
			uid = online.c.SelfID()
		}
		if uid == "" && m.UID != "" {
			uid = model.ID(m.UID)
		}
	} else {
		uid = model.ID(m.UID)
	}
	if strings.TrimSpace(uid.String()) == "" {
		if m.Self {
			switch policy.Role {
			case roleLeader:
				return "Trưởng nhóm"
			case roleDeputy:
				return "Phó nhóm"
			}
		}
		return ""
	}
	if policy.CreatorID != "" && timelineMatchUID(policy.CreatorID, uid) {
		return "Trưởng nhóm"
	}
	for _, adm := range policy.AdminIDs {
		if timelineMatchUID(adm, uid) {
			return "Phó nhóm"
		}
	}
	return ""
}

func isAdminHighlightedMessage(g *groupView, m inbox.Message) bool {
	if g == nil || m.Recalled || m.Expired || selected < 0 || selected >= len(g.rows) {
		return false
	}
	row := g.rows[selected]
	if row.Direct || row.ID == "" {
		return false
	}
	policy := policyForThread(row.ID)
	if !policy.KnownGroup || policy.Setting.SignAdminMsg == 0 {
		return false
	}
	return timelineSenderGroupRole(g, m) != ""
}

func drawTimelineBubble(x, y, w, h int, own, isFirst, isSelected, adminHighlight bool, highlightRemain time.Duration, tp timelinePalette) {
	fillCol := theme.received
	if own {
		fillCol = theme.sent
	}
	if isSelected {
		fillCol = tp.selectedIncoming
		if own {
			fillCol = tp.selectedOutgoing
		}
	}
	// Clean uniform 8px .card.shadow-bubble across normal, selected, and
	// highlighted states (no jagged 2-step pixel tail, no harsh accent outline on select).
	drawBubbleShadow(x, y, w, h, cardR)
	box(x, y, w, h, cardR, fillCol)
	if highlightRemain > 0 {
		strokeBox(x-1, y-1, w+2, h+2, cardR+1, tp.jumpBorder)
		strokeBox(x, y, w, h, cardR, tp.jumpBorder)
	} else if adminHighlight {
		strokeBox(x, y, w, h, cardR, theme.borderAdmin)
	}
}

type pcReactionDef struct {
	emoji     string
	assetName string
	icon      model.ReactionIcon
	label     string
}

var pcReactions = [6]pcReactionDef{
	{emoji: "👍", assetName: "Like_24_emoji", icon: model.ReactLike, label: "Thích"},
	{emoji: "❤️", assetName: "Heart_24_emoji", icon: model.ReactHeart, label: "Yêu thích"},
	{emoji: "😂", assetName: "Smile_24_emoji", icon: model.ReactHaha, label: "Haha"},
	{emoji: "😮", assetName: "Surprised_24_emoji", icon: model.ReactWow, label: "Wow"},
	{emoji: "😢", assetName: "Cry_24_emoji", icon: model.ReactCry, label: "Buồn"},
	{emoji: "😡", assetName: "Rage_24_emoji", icon: model.ReactAngry, label: "Phẫn nộ"},
}

func reactionSVGName(em string) string {
	switch em {
	case "👍", "/-strong":
		return "Like_24_emoji"
	case "❤️", "❤", "/-heart":
		return "Heart_24_emoji"
	case "😂", "😆", ":>":
		return "Smile_24_emoji"
	case "😮", "😲", ":o":
		return "Surprised_24_emoji"
	case "😢", "😭", ":-((":
		return "Cry_24_emoji"
	case "😡", "😠", ":-h":
		return "Rage_24_emoji"
	default:
		return ""
	}
}

func drawReactionEmojiIcon(em string, x, y, sz int) {
	if asset := reactionSVGName(em); asset != "" && drawPCAsset(asset, x, y, sz, sz) {
		return
	}
	str(x, y+sz/2, max(10, sz-2), em, theme.fg, 0)
}

// Real Zalo PC default-react-icon-thumb (28x31 grey outline thumbs-up from compact-app-pc.pretty.js:796943).
const defaultReactThumbB64 = "iVBORw0KGgoAAAANSUhEUgAAABwAAAAfCAMAAADDR10IAAAAPFBMVEUAAABnfZpnfJpofJdmfJlmfJlogJhlfZlmfJhnfZhwgJ9mfZlnfJplfZhmfJlmfJpmfZpqgJpggJ9mfJndveUgAAAAE3RSTlMAn79A34Ag72AwEK+QcFDPjzAQ2pt2uwAAAMVJREFUKM99kFsWgyAMREMIJIivdva/13qwth4l3t/LDEnoRGHVkKmPYEMcC5QokMGRmd6C5NQWogniyEj0Brq9C+Je/ph0pfX/zC3DsJ6s4Baf72rgfRIGOIRFltMhi0CtlQt2/qeKCinHO0uTxahHf1bwdYERiWwNRoxKV8ImAYRNxs7W5ssR7MsM+PL1JNmtbcHiJxXRl/VhzyyYXRkg5Eqg/GTK9y2JpsoTVQDKdU0Hq26RA2Nc4HPVEOeUxvBlbDN8AA6FDheMcrmLAAAAAElFTkSuQmCC"

var (
	defaultReactThumbOnce sync.Once
	defaultReactThumbMask *image.NRGBA
)

func loadDefaultReactThumbMask() *image.NRGBA {
	defaultReactThumbOnce.Do(func() {
		raw, err := base64.StdEncoding.DecodeString(defaultReactThumbB64)
		if err != nil {
			return
		}
		im, err := png.Decode(bytes.NewReader(raw))
		if err != nil || im == nil {
			return
		}
		b := im.Bounds()
		dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
		for y := 0; y < b.Dy(); y++ {
			for x := 0; x < b.Dx(); x++ {
				_, _, _, a := im.At(b.Min.X+x, b.Min.Y+y).RGBA()
				off := y*dst.Stride + x*4
				dst.Pix[off+0] = 0xff
				dst.Pix[off+1] = 0xff
				dst.Pix[off+2] = 0xff
				dst.Pix[off+3] = uint8(a >> 8)
			}
		}
		defaultReactThumbMask = dst
	})
	return defaultReactThumbMask
}

func quickReactUsesOutlineIcon(activeEm string) bool {
	return strings.TrimSpace(activeEm) == ""
}

func drawUnreactedQuickReactIcon(cx, cy int) {
	ink := theme.sub
	if renderer != 0 {
		if mask := loadDefaultReactThumbMask(); mask != nil {
			const drawW, drawH = 13, 14
			themeTag := 0
			if theme == night {
				themeTag = 1
			}
			k := key{17, drawW, drawH + themeTag*4096, "default-react-thumb"}
			tx := textures[k]
			if tx == nil || tx.id == 0 {
				b := mask.Bounds()
				tinted := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
				r := uint8(ink >> 16)
				g := uint8(ink >> 8)
				bl := uint8(ink)
				for i := 0; i < len(mask.Pix); i += 4 {
					tinted.Pix[i+0] = r
					tinted.Pix[i+1] = g
					tinted.Pix[i+2] = bl
					tinted.Pix[i+3] = mask.Pix[i+3]
				}
				tx = uploadScaled(k, tinted, drawW, drawH, true)
			}
			if tx != nil && tx.id != 0 {
				tx.draw(cx-drawW/2, cy-drawH/2, white)
				return
			}
		}
	}
	ico("Like_24_emoji", cx, cy, 14, ink)
}

func formatReactionTotalText(total int) string {
	if total > 9000 {
		return "9k+"
	}
	return strconv.Itoa(total)
}

func resolveReactionIcon(emoji string) (model.ReactionIcon, bool) {
	if emoji == "" {
		return model.ReactClear, true
	}
	for _, def := range pcReactions {
		if def.emoji == emoji {
			return def.icon, true
		}
	}
	for k, v := range inbox.ReactionEmoji {
		if v == emoji {
			return k, true
		}
	}
	return "", false
}

func sendTimelineReaction(m inbox.Message, emoji string) {
	now := time.Now().UnixMilli()
	slot := conversationSlotForMessage(m)
	if m.Recalled || isMessageExpired(m, now) || slot < 0 {
		return
	}
	row := groups.rows[slot]
	if row.Removed || !chatAccess(row.ID) {
		return
	}
	if row.Left || (online != nil && groups.store != nil && groups.store.Left(row.ID)) {
		notice("Bạn đã rời nhóm này")
		return
	}
	if local != nil {
		local.exec("UPDATE messages SET reaction=? WHERE id=?", emoji, m.ID)
		local.loadPage()
		return
	}
	targetID := model.ID(m.GlobalMsgID())
	if targetID.IsEmpty() {
		targetID = model.ID(m.ID)
	}
	if online != nil {
		icon, ok := resolveReactionIcon(emoji)
		if !ok {
			return
		}
		cid := online.nextReactClientID()
		cidStr := strconv.FormatInt(cid, 10)
		var prevSelf []inbox.Reactor
		appliedOptimistic := false
		if groups.store != nil && !targetID.IsEmpty() {
			if icon == model.ReactClear {
				prevSelf = groups.store.SelfReactorsSnapshot(row.ID, targetID)
				groups.store.ExpectSelfReactEcho(cidStr)
				groups.store.ClearReactions(row.ID, targetID, inbox.SelfReactor)
			} else {
				groups.store.ExpectSelfReactEcho(cidStr)
				groups.store.AddReaction(row.ID, targetID, inbox.SelfReactor, emoji, time.Now(), "")
			}
			appliedOptimistic = true
			groups.refresh()
		}
		op := operation{
			action:           "react",
			id:               row.ID,
			direct:           row.Direct,
			m:                m,
			icon:             icon,
			reactClientID:    cid,
			optimisticReact:  appliedOptimistic,
			prevSelfReactors: prevSelf,
		}
		if !online.submit(op) && appliedOptimistic && groups.store != nil {
			groups.store.CancelSelfReactEcho(cidStr)
			if icon == model.ReactClear {
				groups.store.RestoreSelfReactions(row.ID, targetID, prevSelf)
			} else {
				groups.store.DecrementReaction(row.ID, targetID, inbox.SelfReactor, emoji)
			}
			groups.refresh()
		}
		return
	}
	// In-memory store fallback (unit tests / offline preview).
	if groups.store != nil && !targetID.IsEmpty() {
		groups.store.ReactBy(row.ID, targetID, inbox.SelfReactor, emoji, time.Now())
		groups.refresh()
	}
}

func timelineReactionTooltipAt(x, y int) (string, string, rect, bool) {
	if groups == nil || selected < 0 || selected >= len(groups.rows) {
		return "", "", rect{}, false
	}
	for _, h := range reactionHits {
		if x >= h.x && x < h.x+h.w && y >= h.y && y < h.y+h.h {
			var names []string
			if groups.store != nil && (h.m.ID != "" || h.m.GlobalID != "") {
				reactors := groups.store.ReactorsForMessage(selected, h.m)
				seen := map[string]bool{}
				for _, r := range reactors {
					label := resolveTimelineUserDisplayName(r.User)
					if label == "" {
						label = r.User.String()
					}
					if label != "" && !seen[label] {
						seen[label] = true
						names = append(names, label)
					}
				}
			}
			tip := ""
			if len(names) == 0 {
				if h.m.ReactionCount > 0 {
					tip = fmt.Sprintf("%d lượt cảm xúc", h.m.ReactionCount)
				}
			} else if len(names) <= 4 {
				tip = strings.Join(names, ", ")
			} else {
				tip = fmt.Sprintf("%s và %d người khác", strings.Join(names[:4], ", "), len(names)-4)
			}
			if tip != "" {
				return "react:" + h.m.ID, tip, rr(h.x, h.y, h.w, h.h), true
			}
		}
	}
	return "", "", rect{}, false
}

func timelineSeenTooltipAt(x, y int) (string, string, rect, bool) {
	for _, st := range timelineStatusPills {
		if st.state == "seen" && len(st.seenUIDs) > 0 && x >= st.x && x < st.x+st.w && y >= st.y && y < st.y+st.h {
			names := make([]string, 0, min(4, len(st.seenUIDs)))
			for i, uid := range st.seenUIDs {
				if i >= 4 {
					break
				}
				names = append(names, resolveTimelineUserDisplayName(uid))
			}
			tip := "Đã xem: " + strings.Join(names, ", ")
			if len(st.seenUIDs) > 4 {
				tip += fmt.Sprintf(" và %d người khác", len(st.seenUIDs)-4)
			}
			return "seen:" + st.msgID, tip, rr(st.x, st.y, st.w, st.h), true
		}
	}
	return "", "", rect{}, false
}

func resolveTimelineUserDisplayName(uid model.ID) string {
	s := normalizeUserID(uid).String()
	if s == "" {
		return ""
	}
	if isSelfUID(model.ID(s)) || s == "self" {
		if profileName != "" {
			return profileName
		}
		return "Bạn"
	}
	if groups != nil {
		for _, r := range groups.rows {
			if r.Direct && normalizeUserID(r.ID).String() == s && r.Name != "" {
				return r.Name
			}
		}
	}
	if online != nil && online.senders.entries != nil {
		if e, ok := online.senders.entries[model.ID(s)]; ok && e.person.name != "" {
			return e.person.name
		}
	}
	return s
}

var timelinePrevReactPopup timelineReactPopupState

func collectReactionSummary(g *groupView, m inbox.Message) ([]string, int) {
	if m.Recalled || m.Expired {
		return nil, 0
	}
	slot := selected
	if g != nil && g == groups && m.ThreadID != "" {
		slot = conversationSlotForMessage(m)
	}
	if g != nil && g.store != nil && (m.ID != "" || m.GlobalID != "") && slot >= 0 && slot < len(g.rows) {
		reactors := g.store.ReactorsForMessage(slot, m)
		if len(reactors) > 0 {
			counts := make(map[string]int, 6)
			order := make([]string, 0, 6)
			total := 0
			for _, r := range reactors {
				if r.Emoji == "" {
					continue
				}
				n := max(1, r.Count)
				if counts[r.Emoji] == 0 {
					order = append(order, r.Emoji)
				}
				counts[r.Emoji] += n
				total += n
			}
			slices.SortStableFunc(order, func(a, b string) int {
				if counts[a] > counts[b] {
					return -1
				}
				if counts[a] < counts[b] {
					return 1
				}
				return 0
			})
			if len(order) > 3 {
				order = order[:3]
			}
			return order, total
		}
	}
	if m.Reaction == "" {
		return nil, 0
	}
	return []string{m.Reaction}, max(1, m.ReactionCount)
}

func drawReactionPill(emojis []string, total int, bx, bw, topY int, own bool, m inbox.Message, hovered, pinnedQuickReact, canReact bool, hoverX, hoverY int, hasHover bool, tp timelinePalette) {
	p := theme
	hasPill := len(emojis) > 0 && total > 0
	showQuick := canReact && (hovered || pinnedQuickReact)

	var pillW int
	var countText string
	if hasPill {
		countText = formatReactionTotalText(total)
		pillW = 6 + len(emojis)*20 - 4 + 5 + width(countText, 13, 0) + 6
	}

	// Real Zalo PC v2 CSS (.message-reaction-container-v2, .message-reaction-container-v2.me):
	// BOTH incoming and outgoing bubbles right-align at bottom-right
	// (right: 4px; bottom: -13px; left: auto; flex-direction: row)
	// so the reaction pill never overlaps the bottom-left .card-send-time timestamp.
	var rx, qrx int
	if showQuick && hasPill {
		qrx = bx + bw - 24 - 4
		rx = qrx - 4 - pillW
		if rx < bx+4 {
			rx = bx + 4
			qrx = rx + pillW + 4
		}
	} else if hasPill {
		rx = max(bx+4, bx+bw-pillW-4)
	} else if showQuick {
		qrx = bx + bw - 24 - 4
	}

	if hasPill {
		drawBubbleShadow(rx, topY, pillW, timelineReactionPillH, timelineReactionPillH/2)
		box(rx, topY, pillW, timelineReactionPillH, timelineReactionPillH/2, tp.reactionBg)
		if p == night {
			strokeBoxAlpha(rx, topY, pillW, timelineReactionPillH, timelineReactionPillH/2, p.border, 150)
		}
		ex := rx + 6
		for _, em := range emojis {
			drawReactionEmojiIcon(em, ex, topY+(timelineReactionPillH-16)/2, 16)
			ex += 20
		}
		end(rx+pillW-6, topY+timelineReactionPillH/2, 13, countText, p.sub, 0)
		reactionHits = append(reactionHits, messageHit{rx, topY, pillW, timelineReactionPillH, m})
	}

	if showQuick {
		qy := topY - 1
		drawBubbleShadow(qrx, qy, 24, 24, 12)
		box(qrx, qy, 24, 24, 12, tp.reactionBg)
		if p == night {
			strokeBoxAlpha(qrx, qy, 24, 24, 12, p.border, 150)
		}
		// Self-only active reaction icon and Clear button eligibility (Real Zalo PC: reactedList["0"]).
		activeEm := ""
		if local != nil {
			activeEm = m.Reaction
		} else if groups != nil && groups.store != nil && selected >= 0 && selected < len(groups.rows) {
			activeEm = groups.store.SelfReactionForMessage(selected, m)
		}
		if quickReactUsesOutlineIcon(activeEm) {
			drawUnreactedQuickReactIcon(qrx+12, qy+12)
		} else {
			drawReactionEmojiIcon(activeEm, qrx+4, qy+4, 16)
		}
		qrRect := rr(qrx, qy, 24, 24)
		timelineQuickReactHits = append(timelineQuickReactHits, timelineQuickReactHit{
			x: qrx, y: qy, w: 24, h: 24, m: m, own: own, activeEm: activeEm,
		})
		// Open hover .reaction-emoji-list pill when pointer hovers quick-react circle
		// OR stays within the already-open popup/bridge for this message.
		openPop := hasHover && (timelineRectContains(qrRect, hoverX, hoverY) ||
			(timelinePrevReactPopup.open && timelinePrevReactPopup.msgID == m.ID && m.ID != "" &&
				(timelineRectContains(timelinePrevReactPopup.bounds, hoverX, hoverY) || timelineRectContains(timelinePrevReactPopup.bridge, hoverX, hoverY))))
		if openPop {
			timelineReactPopup = timelineReactPopupState{
				open:     true,
				msgID:    m.ID,
				msg:      m,
				anchorX:  qrx + 12,
				anchorY:  qy,
				own:      own,
				hasReact: activeEm != "",
			}
		}
	}
}

func drawReactionPickerPopup(paneLeft, right, topEdge, hoverX, hoverY int, hasHover bool, tp timelinePalette) {
	if !timelineReactPopup.open {
		return
	}
	p := theme
	const popH = 36
	const itemSz = 26
	const gap = 4
	count := len(pcReactions)
	hasClear := timelineReactPopup.hasReact
	popW := 10 + count*itemSz + (count-1)*gap + 10
	if hasClear {
		popW += gap + 22
	}
	px := timelineReactPopup.anchorX - popW/2
	if timelineReactPopup.own {
		px = timelineReactPopup.anchorX + 12 - popW
	}
	if px < paneLeft+8 {
		px = paneLeft + 8
	}
	if px+popW > right-8 {
		px = right - popW - 8
	}
	py := timelineReactPopup.anchorY - popH - 6
	if py < topEdge+4 {
		py = topEdge + 4
	}
	timelineReactPopup.bounds = rr(px, py, popW, popH)
	bridgeTop := min(py+popH, timelineReactPopup.anchorY)
	bridgeBot := max(py+popH, timelineReactPopup.anchorY+24)
	timelineReactPopup.bridge = rr(px, bridgeTop, popW, max(12, bridgeBot-bridgeTop))
	timelineReactPopup.emojiHits = timelineReactPopup.emojiHits[:0]

	drawOverlayShadow(px, py, popW, popH, popH/2)
	box(px, py, popW, popH, popH/2, tp.reactionBg)

	cx := px + 10
	for _, def := range pcReactions {
		hr := rr(cx, py+(popH-itemSz)/2, itemSz, itemSz)
		ey := py + (popH-22)/2
		if hasHover && timelineRectContains(hr, hoverX, hoverY) {
			circle(cx, py+(popH-itemSz)/2, itemSz, p.hover)
			ey -= 2 // subtle hover bounce lift
		}
		drawReactionEmojiIcon(def.emoji, cx+2, ey, 22)
		timelineReactPopup.emojiHits = append(timelineReactPopup.emojiHits, timelineReactEmojiHit{
			x: int(hr.X), y: int(hr.Y), w: int(hr.W), h: int(hr.H), emoji: def.emoji,
		})
		cx += itemSz + gap
	}
	if hasClear {
		hr := rr(cx, py+(popH-22)/2, 22, 22)
		if hasHover && timelineRectContains(hr, hoverX, hoverY) {
			circle(cx, py+(popH-22)/2, 22, p.hover)
		}
		ico("Close_24_Line", cx+11, py+popH/2, 13, p.sub)
		timelineReactPopup.emojiHits = append(timelineReactPopup.emojiHits, timelineReactEmojiHit{
			x: int(hr.X), y: int(hr.Y), w: int(hr.W), h: int(hr.H), emoji: "",
		})
	}
}

func drawHoverActionStrip(bx, by, bw, bh int, own bool, rightBound, hoverX, hoverY int, m inbox.Message, canReply, canForward bool, tp timelinePalette) {
	p := theme
	type v2Btn struct {
		kind, icon string
	}
	var buttons []v2Btn
	if canReply {
		buttons = append(buttons, v2Btn{"quote", "Quote_24_Filled"})
	}
	if canForward {
		buttons = append(buttons, v2Btn{"forward", "Share_24_Filled"})
	}
	buttons = append(buttons, v2Btn{"more", "MoreH_24_Line"})
	if len(buttons) == 0 {
		return
	}
	btnSz := timelineQuickV2BtnSz
	gap := timelineQuickV2Gap
	sw := len(buttons)*btnSz + (len(buttons)-1)*gap
	sx := bx + bw + 8
	if own {
		sx = bx - sw - 8
	}
	paneLeft := chatPaneLeftEdge()
	if sx < paneLeft+8 {
		sx = paneLeft + 8
	}
	if sx+sw > rightBound-8 {
		sx = rightBound - sw - 8
	}
	// Official v2 .floating-menu-wrapper: bottom: 8px outside bubble.
	sy := max(by, by+bh-8-btnSz)
	for k, btn := range buttons {
		cx := sx + k*(btnSz+gap)
		btnHovered := hoverX >= cx && hoverX < cx+btnSz && hoverY >= sy && hoverY < sy+btnSz
		drawBubbleShadow(cx, sy, btnSz, btnSz, btnSz/2)
		if btnHovered {
			box(cx, sy, btnSz, btnSz, btnSz/2, p.bg)
		} else {
			boxRGBA(cx, sy, btnSz, btnSz, btnSz/2, p.floatingMenuAlpha)
		}
		ink := p.sub
		if btnHovered {
			ink = p.accent
		}
		ico(btn.icon, cx+btnSz/2, sy+btnSz/2, 14, ink)
		timelineQuickActions = append(timelineQuickActions, timelineQuickAction{cx, sy, btnSz, btnSz, btn.kind, m})
	}
}

func drawDateDivider(middle, y int, rightBound int, label string, tp timelinePalette) int {
	p := theme
	dw := width(label, 13, 0) + 24
	pillH := 22
	pillY := y - pillH - 4
	lineY := pillY + pillH/2
	leftStart := chatPaneLeftEdge() + 60
	rightEnd := rightBound - 60
	if middle-dw/2-12 > leftStart {
		fillRGBA(leftStart, lineY, middle-dw/2-12-leftStart, 1, p.borderAlpha)
	}
	if rightEnd > middle+dw/2+12 {
		fillRGBA(middle+dw/2+12, lineY, rightEnd-(middle+dw/2+12), 1, p.borderAlpha)
	}
	boxRGBA(middle-dw/2, pillY, dw, pillH, pcDatePillR, p.stampAlpha)
	center(middle, lineY, 13, label, p.onColor, 0)
	timelineDividers = append(timelineDividers, timelineDividerRect{
		x: middle - dw/2, y: pillY, w: dw, h: pillH, kind: "date", label: label,
	})
	return pillY - timelineGapDivider
}

func drawStickyDateIsland(middle, topEdge int, label string) {
	if label == "" {
		return
	}
	p := theme
	dw := width(label, 13, 0) + 24
	pillH := 22
	pillY := topEdge + 8
	boxRGBA(middle-dw/2, pillY, dw, pillH, pcDatePillR, p.stampAlpha)
	center(middle, pillY+pillH/2, 13, label, p.onColor, 0)
}

func drawUnreadDivider(middle, y int, rightBound int, tp timelinePalette) int {
	p := theme
	label := "Tin nhắn chưa đọc"
	dw := width(label, 12, 1) + 24
	pillH := 22
	pillY := y - pillH - 4
	lineY := pillY + pillH/2
	leftStart := chatPaneLeftEdge() + 12
	rightEnd := rightBound - 12
	if middle-dw/2-8 > leftStart {
		fill(leftStart, lineY, middle-dw/2-8-leftStart, 1, tp.unreadLine)
	}
	if rightEnd > middle+dw/2+8 {
		fill(middle+dw/2+8, lineY, rightEnd-(middle+dw/2+8), 1, tp.unreadLine)
	}
	boxRGBA(middle-dw/2, pillY, dw, pillH, pillH/2, p.sysPillAlpha)
	center(middle, lineY, 12, label, tp.unreadText, 1)
	timelineDividers = append(timelineDividers, timelineDividerRect{
		x: middle - dw/2, y: pillY, w: dw, h: pillH, kind: "unread", label: label,
	})
	return pillY - timelineGapDivider
}

func drawTopLoadingPill(middle, topEdge int, tp timelinePalette) {
	const label = "Đang tải tin nhắn cũ..."
	pillH := 24
	dw := width(label, 12, 1) + 36
	px := middle - dw/2
	py := topEdge + 8
	box(px, py, dw, pillH, pillH/2, tp.infoPillBg)
	ico("icon-outline-sync", px+15, py+pillH/2, 13, theme.accent)
	str(px+26, py+pillH/2, 12, label, theme.accent, 1)
	timelineDividers = append(timelineDividers, timelineDividerRect{
		x: px, y: py, w: dw, h: pillH, kind: "loading", label: label,
	})
}

func (g *groupView) drawIncomingAvatar(m inbox.Message, x, y int) {
	c := chromeTokens()
	drawRingAndBadge := func() {
		circleStroke(x, y, avaM, c.borderSubtleRGB, c.borderSubtleA)
		if role := timelineSenderGroupRole(g, m); role != "" {
			drawAdminKeyBadge(role, x, y, avaM)
		}
		timelineAvatarHits = append(timelineAvatarHits, timelineAvatarHit{x: x, y: y, w: avaM, h: avaM, m: m})
	}
	if live && selected >= 0 && selected < len(g.rows) && g.rows[selected].Direct {
		row := g.rows[selected]
		if photos == nil || !photos.showOwner(row.ID.String(), row.Avatar, x, y, avaM) {
			name := m.Sender
			if name == "" && selected < len(people) {
				name = people[selected].name
			}
			drawFallbackAvatar(row.ID.String(), name, x, y, avaM)
		}
		drawRingAndBadge()
		return
	}
	if live {
		link := g.senderPhotos[m.UID]
		if link == "" && online != nil {
			link = online.senderPhoto(m.UID)
		}
		owner := "u:" + m.UID
		if m.UID == "" {
			owner = "n:" + m.Sender
		}
		if photos == nil || !photos.showOwner(owner, link, x, y, avaM) {
			drawFallbackAvatar(m.UID, m.Sender, x, y, avaM)
		}
		drawRingAndBadge()
		return
	}
	if selected >= 0 && selected < len(people) && people[selected].count > 0 {
		a := 0
		for _, peer := range sampleThreads {
			if peer.name == m.Sender {
				a = peer.photo
				break
			}
		}
		avatar(a, x, y, avaM)
		drawRingAndBadge()
		return
	}
	if selected >= 0 && selected < len(people) {
		user(selected, x, y, avaM)
	} else {
		drawFallbackAvatar(m.UID, m.Sender, x, y, avaM)
	}
	drawRingAndBadge()
}

func chatPaneLeftEdge() int {
	return chatLeft()
}

func isThreadBlockedRow(row inbox.Row) bool {
	if !row.Direct || row.ID == "" || isCloudThread(row.ID) {
		return false
	}
	return row.Blocked || isPeerBlocked(row.ID)
}

func isThreadOARow(row inbox.Row) bool {
	if !row.Direct || row.ID == "" || isCloudThread(row.ID) {
		return false
	}
	return row.IsOA || getPeerHeaderMeta(row.ID).IsOA
}

func isThreadOAVerifiedRow(row inbox.Row) bool {
	if !row.Direct || row.ID == "" || isCloudThread(row.ID) {
		return false
	}
	return row.OAVerified || getPeerHeaderMeta(row.ID).OAVerified
}

func isThreadBotRow(row inbox.Row) bool {
	if !row.Direct || row.ID == "" || isCloudThread(row.ID) {
		return false
	}
	return getPeerHeaderMeta(row.ID).IsBot
}

func isThreadStrangerRow(row inbox.Row) bool {
	if !live || !row.Direct || row.Friend || row.Left || row.ID == "" {
		return false
	}
	if isCloudThread(row.ID) || isCloudThreadSlot(selected) || isThreadBlockedRow(row) || isThreadOARow(row) || isThreadBotRow(row) {
		return false
	}
	return true
}

func isThreadE2EERow(row inbox.Row) bool {
	if row.ID == "" || isCloudThread(row.ID) {
		return false
	}
	return row.IsE2EE || (online != nil && online.isE2EE(row.ID))
}

// computeChatBanners resolves the prioritized .list-chat-box-banner stack
// capped at max_num = 2 (upstream gA descending order):
// PinTopic (66) -> Blocked (66) -> Stranger (65) -> E2EE (64) -> Mute (63).
func computeChatBanners(g *groupView) []chatBannerKind {
	if g == nil || selected < 0 || selected >= len(g.rows) {
		return nil
	}
	row := g.rows[selected]
	isCloud := isCloudThreadSlot(selected)
	out := make([]chatBannerKind, 0, chatBannerMaxCount)
	push := func(k chatBannerKind) {
		if len(out) < chatBannerMaxCount {
			out = append(out, k)
		}
	}
	if len(g.board) > 0 {
		push(bannerPinTopic)
	}
	if isThreadBlockedRow(row) {
		push(bannerBlocked)
	} else if isThreadStrangerRow(row) {
		push(bannerStranger)
	}
	if row.Direct && !isCloud && isThreadE2EERow(row) && !e2eeBannerDismissed[row.ID] {
		push(bannerE2EE)
	}
	if row.Muted && !isCloud && !row.Left && !muteBannerDismissed[row.ID] {
		push(bannerMute)
	}
	return out
}

func bannerItemHeight(k chatBannerKind) int {
	switch k {
	case bannerPinTopic:
		return 50
	case bannerBlocked:
		return 54
	case bannerStranger:
		return 44
	case bannerE2EE:
		return 88
	case bannerMute:
		return 40
	default:
		return 0
	}
}

func chatBannerStackHeight(g *groupView) int {
	list := computeChatBanners(g)
	if len(list) == 0 {
		return 0
	}
	// Single pinned topic preserves exact timelinePinBannerH (54px = 4px top margin + 50px row).
	if len(list) == 1 && list[0] == bannerPinTopic {
		return timelinePinBannerH
	}
	total := 6 // top inset
	for i, k := range list {
		if i > 0 {
			if k == bannerE2EE || list[i-1] == bannerE2EE {
				total += 6
			} else {
				total += 1
			}
		}
		total += bannerItemHeight(k)
	}
	return total
}

func pinnedTopicVisual(m inbox.Message) (icon string, ink uint32, title string) {
	p := theme
	switch m.Details().Kind(m) {
	case inbox.MsgTypePoll:
		return "Poll_24_Line", p.accents.green.icon, "Bình chọn"
	case inbox.MsgTypeReminder, inbox.MsgTypeReminderDone:
		return "Reminder_24_Line", p.accents.red.icon, "Nhắc hẹn"
	case inbox.MsgTypeNotePin:
		return "TextDoc_24_Line", p.accents.orange.icon, "Ghi chú"
	default:
		return "Message_28_Line", p.accent, "Tin nhắn"
	}
}

func drawBannerActionBtn(x, y, h int, label, styleKind string, hoverX, hoverY int, hasHover bool, onClick func()) int {
	p := theme
	padX := 12
	w := max(52, width(label, pcFontBody, 1)+padX*2)
	r := rr(x, y, w, h)
	hovered := hasHover && timelineRectContains(r, hoverX, hoverY)
	bg := p.tile
	fg := p.fg
	switch styleKind {
	case "secondary":
		bg = p.btnTonal
		fg = p.btnTonalFG
		if hovered {
			bg = p.btnTonalHover
		}
	case "danger":
		bg = p.btnDangerTonal
		fg = p.btnDangerTonalFG
		if hovered {
			bg = p.btnDangerTonalHover
		}
	default:
		if hovered {
			bg = p.tileHover
		}
	}
	box(x, y, w, h, pcBtnR, bg)
	center(x+w/2, y+h/2, pcFontSmall, label, fg, 1)
	timelineBannerHits = append(timelineBannerHits, timelineBannerHit{r: r, kind: styleKind + ":" + label, action: onClick})
	return w
}

func measureBannerBtnW(label string) int {
	return max(52, width(label, pcFontBody, 1)+24)
}

func drawPinnedRowContent(m inbox.Message, cardX, rowY, bodyRight int) {
	p := theme
	pinIcon, pinFg, pinTitle := pinnedTopicVisual(m)
	// Upstream Zalo PC: plain 20x20 colored topic icon at margin-left 16px (NO 32px tinted circle).
	ico(pinIcon, cardX+26, rowY+25, 20, pinFg)

	tx := cardX + 44
	textW := max(48, bodyRight-tx-8)
	str(tx, rowY+16, pcFontSmall, trim(pinTitle, textW, pcFontSmall, 1), p.fg, 1)

	row2X := tx
	row2W := textW
	senderPrefix := ""
	if strings.TrimSpace(m.Sender) != "" {
		senderPrefix = strings.TrimSpace(m.Sender) + ": "
		sw := width(senderPrefix, pcFontSmall, 0)
		if sw < row2W-24 {
			str(row2X, rowY+35, pcFontSmall, senderPrefix, p.fg, 0)
			row2X += sw
			row2W -= sw
			senderPrefix = ""
		}
	}
	// Optional 18x18 rounded media/file thumbnail preview when m.Thumb is available.
	thumb := m.Thumb
	if thumb == "" {
		thumb = m.Card().Thumbnail
	}
	if thumb != "" && row2W > 28 {
		if t := previewTexture(thumb); t != nil {
			drawPreview(t, row2X, rowY+26, 18, 18)
			strokeBoxAlpha(row2X, rowY+26, 18, 18, 4, p.borderAlpha.rgb, p.borderAlpha.a)
			row2X += 22
			row2W -= 22
		}
	}
	snippet := senderPrefix + displayText(m.Text)
	str(row2X, rowY+35, pcFontSmall, trim(snippet, max(24, row2W), pcFontSmall, 0), p.fg, 0)
}

func drawPinnedBannerCard(g *groupView, cardX, rowY, cardW, outerTop, outerH int, hoverX, hoverY int, hasHover bool) {
	p := theme
	boardIndex = min(max(0, boardIndex), len(g.board)-1)
	m := g.board[boardIndex]
	timelinePinRect = rr(cardX, outerTop, cardW, outerH)

	// Right controls (ALWAYS More_24_Line on far right + "+N ghim v" 8px to its left when len > 1).
	moreX := cardX + cardW - 12 - 24
	moreY := rowY + 13
	pinMoreRect = rr(moreX, moreY, 24, 24)
	moreHoverBg := p.iconHoverBg
	if p == night {
		moreHoverBg = p.tileHover
	}
	if hasHover && timelineRectContains(pinMoreRect, hoverX, hoverY) {
		box(moreX, moreY, 24, 24, 4, moreHoverBg)
	}
	ico("More_24_Line", moreX+12, moreY+12, 16, p.sub)

	bodyRight := moreX - 8
	pinExpandRect = rect{}
	if len(g.board) > 1 {
		badge := fmt.Sprintf("+%d ghim", len(g.board)-1)
		bw := width(badge, pcFontSmall, 1) + 28
		bx := moreX - 8 - bw
		by := rowY + 13
		pinExpandRect = rr(bx, by, bw, 24)
		btnBg := p.bg
		if hasHover && timelineRectContains(pinExpandRect, hoverX, hoverY) {
			btnBg = moreHoverBg
		}
		box(bx-1, by-1, bw+2, 26, pcBtnR+1, p.scrollThumb)
		box(bx, by, bw, 24, pcBtnR, btnBg)
		str(bx+8, by+12, pcFontSmall, badge, p.fg, 1)
		ico("Chevron_Down_24_Line", bx+bw-11, by+12, 14, p.sub)
		if pinUnreadDot {
			circle(bx+bw-4, by-4, 8, p.badgeRed)
		}
		bodyRight = bx - 8
	}
	pinBodyRect = rr(cardX, rowY, max(40, bodyRight-cardX), 50)
	drawPinnedRowContent(m, cardX, rowY, bodyRight)
}

func openBannerReportFlow(uid model.ID, name string) {
	if online == nil || online.c == nil || uid == "" {
		notice("Chưa kết nối để báo xấu")
		return
	}
	form("Báo xấu · "+name, "Nhập lý do báo xấu", "", "Gửi báo xấu", nil, func(reason string) {
		reason = strings.TrimSpace(reason)
		if reason == "" {
			reason = "Làm phiền / lừa đảo"
		}
		writeAction(sheet, "Xác nhận báo xấu", name+"\n"+reason, func(ctx context.Context, c *zalo.Client) error {
			return reportContactAbuse(ctx, c, uid, 1, reason)
		}, func() {
			notice("Đã gửi báo xấu")
		})
	})
}

func blockPeerFromBanner(slot int, uid model.ID, name string) {
	uid = normalizeHeaderUID(uid)
	if uid == "" {
		return
	}
	confirm("Chặn người này?", "Người này sẽ không thể gửi tin nhắn hay gọi điện cho bạn.", func() {
		if online == nil || online.c == nil {
			contactRelations.setBlocked(uid, true)
			setPeerBlockedMeta(uid, true)
			if groups != nil && groups.store != nil {
				groups.store.RemoveFriend(uid)
				groups.store.SetBlocked("u"+uid, true)
				groups.refresh()
			}
			notice("Đã chặn " + name)
			return
		}
		ctx := online.ctx
		client := online.c
		arch := online.archive
		store := groups.store
		go func() {
			reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			err := blockContact(reqCtx, client, store, arch, uid)
			cancel()
			runOnSDLThread(func() {
				if err != nil {
					notice("Không thể chặn người này")
					return
				}
				setPeerBlockedMeta(uid, true)
				if groups != nil && groups.store != nil {
					groups.store.SetBlocked("u"+uid, true)
				}
				if groups != nil {
					groups.refresh()
				}
				notice("Đã chặn " + name)
			})
		}()
	})
}

func unblockPeerFromBanner(slot int, uid model.ID, name string) {
	uid = normalizeHeaderUID(uid)
	if uid == "" {
		return
	}
	if online == nil || online.c == nil {
		contactRelations.setBlocked(uid, false)
		setPeerBlockedMeta(uid, false)
		if groups != nil && groups.store != nil {
			groups.store.SetBlocked("u"+uid, false)
			groups.refresh()
		}
		notice("Đã bỏ chặn " + name)
		return
	}
	ctx := online.ctx
	client := online.c
	arch := online.archive
	go func() {
		reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := unblockContact(reqCtx, client, arch, uid)
		cancel()
		runOnSDLThread(func() {
			if err != nil {
				notice("Không thể bỏ chặn")
				return
			}
			setPeerBlockedMeta(uid, false)
			if groups != nil && groups.store != nil {
				groups.store.SetBlocked("u"+uid, false)
				groups.refresh()
			}
			notice("Đã bỏ chặn " + name)
		})
	}()
}

func acceptStrangerFromBanner(slot int, uid model.ID, name string) {
	uid = normalizeHeaderUID(uid)
	if uid == "" {
		return
	}
	if online == nil || online.c == nil {
		if groups != nil && groups.store != nil {
			groups.store.DescribeFriend(uid, name, "")
			groups.refresh()
		}
		notice("Đã đồng ý kết bạn")
		return
	}
	ctx := online.ctx
	client := online.c
	go func() {
		reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := client.Friend.Accept(reqCtx, uid)
		cancel()
		runOnSDLThread(func() {
			if err != nil {
				notice("Không thể đồng ý lời mời kết bạn")
				return
			}
			if online != nil && online.friendRequests != nil {
				delete(online.friendRequests, uid)
			}
			setPeerSentFriendRequest(uid, false)
			if groups != nil && groups.store != nil {
				groups.store.DescribeFriend(uid, name, "")
				groups.refresh()
			}
			notice("Đã trở thành bạn bè với " + name)
		})
	}()
}

func undoStrangerReqFromBanner(uid model.ID, name string) {
	uid = normalizeHeaderUID(uid)
	if uid == "" {
		return
	}
	confirm("Hủy lời mời kết bạn?", "Thu hồi yêu cầu kết bạn đã gửi tới "+name+"?", func() {
		if online == nil || online.c == nil {
			setPeerSentFriendRequest(uid, false)
			notice("Đã hủy yêu cầu kết bạn")
			return
		}
		ctx := online.ctx
		client := online.c
		go func() {
			reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			err := client.Friend.UndoRequest(reqCtx, uid)
			cancel()
			runOnSDLThread(func() {
				if err != nil {
					notice("Không thể hủy yêu cầu kết bạn")
					return
				}
				setPeerSentFriendRequest(uid, false)
				notice("Đã hủy yêu cầu kết bạn")
			})
		}()
	})
}

func drawBlockedBannerCard(slot int, row inbox.Row, cardX, rowY, cardW int, hoverX, hoverY int, hasHover bool) {
	p := theme
	uid := normalizeHeaderUID(row.ID)
	name := ""
	if slot >= 0 && slot < len(people) {
		name = people[slot].name
	}
	ico("Block_24_Line", cardX+26, rowY+27, 20, p.iconPrimary)

	reportW := measureBannerBtnW("Báo xấu")
	unblockW := measureBannerBtnW("Bỏ chặn")
	rx := cardX + cardW - 12 - reportW
	ux := rx - 8 - unblockW
	btnY := rowY + (54-pcBtnSmH)/2
	drawBannerActionBtn(ux, btnY, pcBtnSmH, "Bỏ chặn", "neutral", hoverX, hoverY, hasHover, func() {
		unblockPeerFromBanner(slot, uid, name)
	})
	drawBannerActionBtn(rx, btnY, pcBtnSmH, "Báo xấu", "danger", hoverX, hoverY, hasHover, func() {
		openBannerReportFlow(uid, name)
	})

	tx := cardX + 44
	tw := max(48, ux-tx-10)
	str(tx, rowY+18, pcFontBody, trim("Bạn đã chặn người này", tw, pcFontBody, 1), p.fg, 1)
	str(tx, rowY+37, pcFontSmall, trim("Người này sẽ không thể trả lời tin nhắn của bạn", tw, pcFontSmall, 0), p.sub, 0)
}

func drawStrangerBannerCard(slot int, row inbox.Row, cardX, rowY, cardW int, hoverX, hoverY int, hasHover bool) {
	p := theme
	uid := normalizeHeaderUID(row.ID)
	name := ""
	if slot >= 0 && slot < len(people) {
		name = people[slot].name
	}
	hasIncoming := online != nil && online.friendRequests != nil && func() bool { _, ok := online.friendRequests[uid]; return ok }()
	hasSent := isPeerSentFriendRequest(uid)

	iconName := "AddUser_24_Line"
	desc := "Gửi yêu cầu kết bạn tới người này"
	primaryLabel := "Gửi kết bạn"
	primaryStyle := "neutral"
	primaryAction := func() {
		if online != nil && online.c != nil {
			requestFriend(uid, name, nil)
		} else {
			setPeerSentFriendRequest(uid, true)
			notice("Đã gửi lời mời kết bạn")
		}
	}
	if hasIncoming {
		iconName = "FriendReq_24_Line"
		desc = "Đang chờ được đồng ý kết bạn"
		primaryLabel = "Đồng ý"
		primaryStyle = "secondary"
		primaryAction = func() { acceptStrangerFromBanner(slot, uid, name) }
	} else if hasSent {
		iconName = "FriendReq_24_Line"
		desc = "Bạn đã gửi yêu cầu kết bạn và đang chờ người này đồng ý"
		primaryLabel = "Hủy kết bạn"
		primaryStyle = "neutral"
		primaryAction = func() { undoStrangerReqFromBanner(uid, name) }
	}

	ico(iconName, cardX+26, rowY+22, 20, p.iconPrimary)

	// Right controls: optional [Chặn] (on wide panes), primary CTA, and [...] menu (Chặn người này / Báo xấu).
	btnY := rowY + (44-pcBtnSmH)/2
	moreX := cardX + cardW - 12 - 24
	moreRect := rr(moreX, btnY, 24, 24)
	moreHoverBg := p.iconHoverBg
	if p == night {
		moreHoverBg = p.tileHover
	}
	if hasHover && timelineRectContains(moreRect, hoverX, hoverY) {
		box(moreX, btnY, 24, 24, pcBtnR, moreHoverBg)
	}
	ico("More_24_Line", moreX+12, btnY+12, 16, p.sub)
	timelineBannerHits = append(timelineBannerHits, timelineBannerHit{
		r:    moreRect,
		kind: "stranger:more",
		action: func() {
			var b menuBuilder
			b.add("Block_24_Line", "Chặn người này", func() { blockPeerFromBanner(slot, uid, name) })
			b.addDanger("Warning_Circle_24_Line", "Báo xấu", func() { openBannerReportFlow(uid, name) })
			popupStyled(moreX-160, btnY+28, b.items)
		},
	})

	rightCursor := moreX - 8
	if cardW >= 540 && !hasSent {
		blkW := measureBannerBtnW("Chặn")
		blkX := rightCursor - blkW
		drawBannerActionBtn(blkX, btnY, pcBtnSmH, "Chặn", "neutral", hoverX, hoverY, hasHover, func() {
			blockPeerFromBanner(slot, uid, name)
		})
		rightCursor = blkX - 8
	}
	priW := measureBannerBtnW(primaryLabel)
	priX := max(cardX+44, rightCursor-priW)
	if priX+priW > rightCursor {
		priX = max(cardX+12, rightCursor-priW)
	}
	drawBannerActionBtn(priX, btnY, pcBtnSmH, primaryLabel, primaryStyle, hoverX, hoverY, hasHover, primaryAction)

	tx := cardX + 44
	if tw := priX - tx - 10; tw >= 32 {
		str(tx, rowY+22, pcFontSmall, trim(desc, tw, pcFontSmall, 0), p.fg, 0)
	}
}

func drawE2EEBannerCard(row inbox.Row, cardX, rowY, cardW int, hoverX, hoverY int, hasHover bool) {
	p := theme
	cardBg := p.surfaceSubtle
	if p == night {
		cardBg = p.subtle
	}
	box(cardX, rowY, cardW, 88, 6, cardBg)
	if !drawPCAsset("e2ee-lock", cardX+12, rowY+24, 40, 40) {
		ico("e2ee-solid-lock-2", cardX+32, rowY+44, 28, p.accent)
	}

	// Close button (top-right 24x24).
	closeX := cardX + cardW - 8 - 24
	closeY := rowY + 8
	closeRect := rr(closeX, closeY, 24, 24)
	closeHoverBg := p.iconHoverBg
	if p == night {
		closeHoverBg = p.tileHover
	}
	if hasHover && timelineRectContains(closeRect, hoverX, hoverY) {
		box(closeX, closeY, 24, 24, 12, closeHoverBg)
	}
	ico("Close_24_Line", closeX+12, closeY+12, 13, p.sub)
	timelineBannerHits = append(timelineBannerHits, timelineBannerHit{
		r:    closeRect,
		kind: "e2ee:dismiss",
		action: func() {
			e2eeBannerDismissed[row.ID] = true
		},
	})

	tx := cardX + 62
	tw := max(80, closeX-tx-8)
	const desc = "Để bảo mật tin nhắn tốt hơn, Zalo luôn mã hóa đầu cuối các trò chuyện 2 người"
	lines := wrapText(desc, tw, 2)
	ly := rowY + 20
	for _, ln := range lines {
		str(tx, ly, pcFontSmall, trim(ln, tw, pcFontSmall, 0), p.fg, 0)
		ly += 18
	}
	const linkLabel = "Xem chi tiết"
	lw := width(linkLabel, pcFontSmall, 1)
	linkY := min(rowY+66, ly+4)
	linkRect := rr(tx, linkY-9, lw+4, 18)
	linkInk := p.link
	if hasHover && timelineRectContains(linkRect, hoverX, hoverY) {
		linkInk = p.linkHover
	}
	str(tx, linkY, pcFontSmall, linkLabel, linkInk, 1)
	timelineBannerHits = append(timelineBannerHits, timelineBannerHit{
		r:    linkRect,
		kind: "e2ee:details",
		action: func() {
			confirm("Mã hóa đầu cuối", "Tin nhắn trong cuộc trò chuyện này được mã hóa đầu cuối giữa hai thiết bị. Chỉ bạn và người nhận mới có thể đọc nội dung.", nil)
		},
	})
}

func muteBannerMessage(row inbox.Row) string {
	if online != nil && online.mutes != nil {
		if until := online.mutes[row.ID]; until > 0 {
			return "Tin nhắn trò chuyện này sẽ KHÔNG được thông báo cho đến " + time.Unix(until, 0).Format("15:04")
		}
	}
	return "Tin nhắn trong hội thoại sẽ KHÔNG được thông báo cho đến khi mở lại"
}

func drawMuteBannerCard(slot int, row inbox.Row, cardX, rowY, cardW int, hoverX, hoverY int, hasHover bool) {
	p := theme
	ico("Notif_Off_24_Line", cardX+26, rowY+20, 20, p.iconPrimary)

	btnY := rowY + (40-pcBtnSmH)/2
	unmuteW := measureBannerBtnW("Mở lại")
	ux := cardX + cardW - 12 - unmuteW
	drawBannerActionBtn(ux, btnY, pcBtnSmH, "Mở lại", "neutral", hoverX, hoverY, hasHover, func() {
		muteMenu(slot, ux, btnY)
	})

	tx := cardX + 44
	tw := max(48, ux-tx-10)
	str(tx, rowY+20, pcFontSmall, trim(muteBannerMessage(row), tw, pcFontSmall, 0), p.fg, 0)
}

// drawChatBannerStack renders the prioritized .list-chat-box-banner stack (max_num = 2)
// and returns total reserved vertical height below top.
func drawChatBannerStack(g *groupView, right int, tp timelinePalette, hoverX, hoverY int, hasHover bool) int {
	timelineBannerHits = timelineBannerHits[:0]
	timelineBannerStackRect = rect{}
	timelinePinRect = rect{}
	pinBodyRect = rect{}
	pinExpandRect = rect{}
	pinMoreRect = rect{}

	list := computeChatBanners(g)
	activeChatBanners = list
	if len(list) == 0 || g == nil || selected < 0 || selected >= len(g.rows) {
		return 0
	}
	p := theme
	row := g.rows[selected]
	paneLeft := chatPaneLeftEdge()
	cardX := paneLeft + 6
	cardW := max(0, right-paneLeft-12)
	if cardW < 40 {
		return 0
	}

	topInset := 6
	if len(list) == 1 && list[0] == bannerPinTopic {
		topInset = 4
	}
	curY := top + topInset
	stackStartY := curY

	// Group consecutive non-E2EE banners inside one rounded .list-chat-box-banner__content card.
	for i := 0; i < len(list); {
		k := list[i]
		if k == bannerE2EE {
			if i > 0 {
				curY += 6
			}
			eh := bannerItemHeight(k)
			clipPush(cardX, curY, cardW, eh)
			drawE2EEBannerCard(row, cardX, curY, cardW, hoverX, hoverY, hasHover)
			clipPop()
			curY += eh
			i++
			continue
		}
		if i > 0 {
			curY += 6
		}
		// Measure contiguous non-E2EE run.
		runEnd := i
		runH := 0
		for runEnd < len(list) && list[runEnd] != bannerE2EE {
			if runEnd > i {
				runH += 1
			}
			runH += bannerItemHeight(list[runEnd])
			runEnd++
		}
		// Card frame: subtle bottom shadow + 4px rounded --layer-background surface.
		box(cardX, curY+1, cardW, runH, 4, p.dividerBold)
		box(cardX, curY, cardW, runH, 4, p.bg)
		clipPush(cardX, curY, cardW, runH)
		for j := i; j < runEnd; j++ {
			itemKind := list[j]
			if j > i {
				fill(cardX, curY, cardW, 1, p.line)
				curY++
			}
			ih := bannerItemHeight(itemKind)
			switch itemKind {
			case bannerPinTopic:
				outerTop := curY
				outerH := ih
				if len(list) == 1 {
					outerTop = top
					outerH = timelinePinBannerH
				}
				drawPinnedBannerCard(g, cardX, curY, cardW, outerTop, outerH, hoverX, hoverY, hasHover)
			case bannerBlocked:
				drawBlockedBannerCard(selected, row, cardX, curY, cardW, hoverX, hoverY, hasHover)
			case bannerStranger:
				drawStrangerBannerCard(selected, row, cardX, curY, cardW, hoverX, hoverY, hasHover)
			case bannerMute:
				drawMuteBannerCard(selected, row, cardX, curY, cardW, hoverX, hoverY, hasHover)
			}
			curY += ih
		}
		clipPop()
		i = runEnd
	}
	timelineBannerStackRect = rr(cardX, stackStartY, cardW, curY-stackStartY)
	return curY - top
}

func drawExpandedPinDropdown(g *groupView, right, bottom int, hoverX, hoverY int, hasHover bool) {
	pinScrimRect = rect{}
	pinDropdownRect = rect{}
	pinCollapseRect = rect{}
	pinDropListRect = rect{}
	pinBoardFooterRect = rect{}
	pinDropRows = pinDropRows[:0]

	if !pinOpen || g == nil || len(g.board) == 0 {
		return
	}
	p := theme
	paneLeft := chatPaneLeftEdge()
	scrimH := max(0, bottom-top)
	pinScrimRect = rr(paneLeft, top, right-paneLeft, scrimH)
	tint(paneLeft, top, right-paneLeft, scrimH, p.scrim.rgb, p.scrim.a)

	cardX := paneLeft + 6
	cardY := top + 6
	cardW := max(180, right-paneLeft-12)
	const headerBarH = 32
	const rowItemH = 50
	maxListH := 225 // 4.5 * 50px when H >= 720
	if H > 0 && H < 720 {
		maxListH = 175 // 3.5 * 50px when H < 720
	}
	totalListH := len(g.board) * rowItemH
	listH := min(totalListH, maxListH)
	hasFooter := g.isGroupChat()
	footerH := 0
	if hasFooter {
		footerH = 34
	}
	cardH := headerBarH + listH + footerH
	if avail := scrimH - 12; avail > headerBarH+footerH+rowItemH && cardH > avail {
		listH = avail - headerBarH - footerH
		cardH = headerBarH + listH + footerH
	}
	pinDropdownRect = rr(cardX, cardY, cardW, cardH)

	// Elevation shadow + dropdown card.
	tint(cardX+2, cardY+4, cardW, cardH, p.shadowOverlay.rgb, 58)
	box(cardX-1, cardY-1, cardW+2, cardH+2, 5, p.line)
	box(cardX, cardY, cardW, cardH, 4, p.bg)

	// Header bar (32px, subtle background).
	hdrBg := p.surfaceSubtle
	if p == night {
		hdrBg = p.subtle
	}
	box(cardX, cardY, cardW, headerBarH, 4, hdrBg)
	fill(cardX, cardY+headerBarH-4, cardW, 4, hdrBg)
	fill(cardX, cardY+headerBarH-1, cardW, 1, p.line)
	str(cardX+12, cardY+headerBarH/2, pcFontSmall, fmt.Sprintf("Danh sách ghim (%d)", len(g.board)), p.fg, 1)

	collapseLabel := "Thu gọn"
	cw := width(collapseLabel, pcFontSmall, 0) + 28
	cx := cardX + cardW - 8 - cw
	cy := cardY + 4
	pinCollapseRect = rr(cx, cy, cw, 24)
	if hasHover && timelineRectContains(pinCollapseRect, hoverX, hoverY) {
		hbg := p.iconHoverBg
		if p == night {
			hbg = p.tileHover
		}
		box(cx, cy, cw, 24, pcBtnR, hbg)
	}
	str(cx+6, cardY+headerBarH/2, pcFontSmall, collapseLabel, p.fg, 0)
	ico("Chevron_Up_24_Line", cx+cw-11, cardY+headerBarH/2, 16, p.fg)

	// Scrollable 50px pin rows.
	listY := cardY + headerBarH
	pinDropListRect = rr(cardX, listY, cardW, listH)
	maxScroll := max(0, totalListH-listH)
	pinDropScroll = min(max(0, pinDropScroll), maxScroll)

	moreHoverBg := p.iconHoverBg
	if p == night {
		moreHoverBg = p.tileHover
	}

	clipPush(cardX, listY, cardW, listH)
	for idx, m := range g.board {
		ry := listY + idx*rowItemH - pinDropScroll
		if ry+rowItemH <= listY || ry >= listY+listH {
			continue
		}
		rRect := rr(cardX, ry, cardW, rowItemH)
		moreX := cardX + cardW - 12 - 24
		moreY := ry + 13
		mRect := rr(moreX, moreY, 24, 24)
		bRect := rr(cardX, ry, max(40, moreX-cardX-6), rowItemH)

		rowHovered := hasHover && timelineRectContains(pinDropListRect, hoverX, hoverY) && timelineRectContains(rRect, hoverX, hoverY)
		if rowHovered {
			fill(cardX, ry, cardW, rowItemH, p.hover)
		}
		if hasHover && timelineRectContains(mRect, hoverX, hoverY) && timelineRectContains(pinDropListRect, hoverX, hoverY) {
			box(moreX, moreY, 24, 24, 4, moreHoverBg)
		}
		drawPinnedRowContent(m, cardX, ry, moreX-6)
		ico("More_24_Line", moreX+12, moreY+12, 16, p.sub)
		if idx < len(g.board)-1 {
			fill(cardX+16, ry+rowItemH-1, cardW-32, 1, p.line)
		}
		pinDropRows = append(pinDropRows, pinDropRowHit{
			idx:      idx,
			rowRect:  rRect,
			bodyRect: bRect,
			moreRect: mRect,
		})
	}
	if totalListH > listH {
		drawScrollbar(cardX+cardW-6, listY+2, listH-4, totalListH, listH, pinDropScroll)
	}
	clipPop()

	// Optional Group Board footer bar.
	if hasFooter {
		fy := listY + listH
		pinBoardFooterRect = rr(cardX, fy, cardW, footerH)
		fill(cardX, fy, cardW, 1, p.line)
		if hasHover && timelineRectContains(pinBoardFooterRect, hoverX, hoverY) {
			fill(cardX, fy+1, cardW, footerH-1, p.hover)
		}
		center(cardX+cardW/2, fy+footerH/2, pcFontSmall, "Xem bảng tin nhóm", p.accent, 1)
	}
}

// timelineBannerOrPinClick handles clicks on the expanded .topic-board-details
// dropdown/scrim, the split pinned topic bar (body jump / +N ghim expand / ... menu),
// and all .list-chat-box-banner buttons (Stranger / Blocked / E2EE / Mute).
func timelineBannerOrPinClick(x, y int) bool {
	if groups == nil || selected < 0 || selected >= len(groups.rows) {
		return false
	}
	if pinOpen {
		if pinCollapseRect.W > 0 && timelineRectContains(pinCollapseRect, x, y) {
			pinOpen = false
			return true
		}
		if pinBoardFooterRect.W > 0 && timelineRectContains(pinBoardFooterRect, x, y) {
			pinOpen = false
			openRightPanelScreen(rpBoard)
			return true
		}
		if pinDropListRect.W > 0 && timelineRectContains(pinDropListRect, x, y) {
			for _, row := range pinDropRows {
				if timelineRectContains(row.moreRect, x, y) {
					openPinnedTopicMenu(row.idx, x, y)
					return true
				}
				if timelineRectContains(row.bodyRect, x, y) {
					openPinnedTopicItem(selected, row.idx)
					return true
				}
			}
			return true
		}
		if pinDropdownRect.W > 0 && timelineRectContains(pinDropdownRect, x, y) {
			return true
		}
		// Clicking anywhere on scrim (or outside dropdown) collapses pinOpen.
		pinOpen = false
		return pinScrimRect.W > 0 && timelineRectContains(pinScrimRect, x, y)
	}
	if len(groups.board) > 0 {
		if pinMoreRect.W > 0 && timelineRectContains(pinMoreRect, x, y) {
			boardIndex = min(max(0, boardIndex), len(groups.board)-1)
			openPinnedTopicMenu(boardIndex, x, y)
			return true
		}
		if pinExpandRect.W > 0 && timelineRectContains(pinExpandRect, x, y) {
			pinOpen = !pinOpen
			pinUnreadDot = false
			pinDropScroll = 0
			return true
		}
		if pinBodyRect.W > 0 && timelineRectContains(pinBodyRect, x, y) {
			boardIndex = min(max(0, boardIndex), len(groups.board)-1)
			openPinnedTopicItem(selected, boardIndex)
			return true
		}
	}
	for _, h := range timelineBannerHits {
		if h.r.W > 0 && timelineRectContains(h.r, x, y) {
			if h.action != nil {
				h.action()
			}
			return true
		}
	}
	if timelineBannerStackRect.W > 0 && timelineRectContains(timelineBannerStackRect, x, y) {
		return true
	}
	return false
}

// timelinePinRightClick handles right-click on either the single-pin bar or any
// row inside the expanded .topic-board-details dropdown.
func timelinePinRightClick(x, y int) bool {
	if groups == nil || len(groups.board) == 0 {
		return false
	}
	if pinOpen {
		if pinDropListRect.W > 0 && timelineRectContains(pinDropListRect, x, y) {
			for _, row := range pinDropRows {
				if timelineRectContains(row.rowRect, x, y) {
					openPinnedTopicMenu(row.idx, x, y)
					return true
				}
			}
		}
		return false
	}
	if timelinePinRect.W > 0 && timelineRectContains(timelinePinRect, x, y) {
		boardIndex = min(max(0, boardIndex), len(groups.board)-1)
		openPinnedTopicMenu(boardIndex, x, y)
		return true
	}
	return false
}

// timelinePinWheel scrolls the expanded .topic-board-details dropdown list.
func timelinePinWheel(x, y, dy int) bool {
	if !pinOpen || groups == nil || len(groups.board) == 0 {
		return false
	}
	if pinDropListRect.W <= 0 || !timelineRectContains(pinDropListRect, x, y) {
		return false
	}
	totalH := len(groups.board) * 50
	maxScroll := max(0, totalH-int(pinDropListRect.H))
	if maxScroll <= 0 {
		return true
	}
	pinDropScroll = min(maxScroll, max(0, pinDropScroll-dy*36))
	return true
}

// timelinePinEsc collapses the expanded pinned dropdown on Escape.
func timelinePinEsc() bool {
	if !pinOpen {
		return false
	}
	pinOpen = false
	return true
}

func drawPinnedBanner(g *groupView, right int, tp timelinePalette) {
	hoverX, hoverY, hasHover := timelineCursorPos()
	drawChatBannerStack(g, right, tp, hoverX, hoverY, hasHover)
}

func drawReplyComposerBanner(right, bottom int, tp timelinePalette) {
	p := theme
	paneLeft := chatPaneLeftEdge()
	fill(paneLeft, bottom, right-paneLeft, timelineReplyBarH, p.bg)
	fill(paneLeft, bottom, right-paneLeft, 1, p.line)
	timelineReplyRect = rr(paneLeft, bottom, right-paneLeft, timelineReplyBarH)
	innerX, innerY, innerW, innerH := paneLeft+12, bottom+6, right-paneLeft-24, timelineReplyBarH-12
	box(innerX, innerY, innerW, innerH, pcQuoteBannerR, p.surfaceSubtle)
	fill(innerX+8, innerY+6, pcQuoteLineW, innerH-12, tp.quoteLine)
	tx := innerX + 18
	rCard := replyTo.Card()
	if replyTo.Thumb != "" || rCard.Thumbnail != "" {
		thumb := replyTo.Thumb
		if thumb == "" {
			thumb = rCard.Thumbnail
		}
		if t := previewTexture(thumb); t != nil {
			drawRoundedTex(t, tx, innerY+4, 32, 32, 4, 4, 4, 4, true)
			tx += 40
		} else {
			box(tx, innerY+4, 32, 32, 4, tp.quoteThumbBg)
			ico("Photo_24_Line", tx+16, innerY+20, 15, p.sub)
			tx += 40
		}
	} else if rCard.Type == model.MsgTypeLocation {
		if !drawPCAssetRounded("chat_bubble_map.png", tx, innerY+4, 32, 32, 4, 4, 4, 4, true) {
			box(tx, innerY+4, 32, 32, 4, tp.quoteThumbBg)
			ico("Location_24_Line", tx+16, innerY+20, 15, p.accent)
		}
		tx += 40
	} else if rCard.Type == model.MsgTypeFile || rCard.Type == model.MsgTypeVoice || rCard.Type == model.MsgTypeVideo || rCard.Type == model.MsgTypeSticker {
		box(tx, innerY+4, 32, 32, 4, tp.quoteThumbBg)
		ic := "File_24_Line"
		switch rCard.Type {
		case model.MsgTypeVoice:
			ic = "videocall_sound_on"
		case model.MsgTypeVideo:
			ic = "Video_24_Line"
		case model.MsgTypeSticker:
			ic = "Sticker_24_Line"
		}
		ico(ic, tx+16, innerY+20, 15, p.accent)
		tx += 40
	}
	ico("Quote_24_Filled", tx+6, innerY+12, 12, p.sub)
	sender := replyTo.Sender
	if replyTo.Self {
		sender = "chính bạn"
	}
	avail := max(40, right-tx-56)
	str(tx+16, innerY+12, 13, trim("Trả lời "+sender, avail-16, 13, 1), p.fg, 1)
	previewText := quotePreviewLabel(*replyTo)
	if previewText == "" {
		previewText = displayText(replyTo.Text)
	}
	str(tx, innerY+30, 13, trim(previewText, avail, 13, 0), tp.quoteText, 0)
	ico("Close_24_Line", right-26, bottom+timelineReplyBarH/2, 16, p.sub)
}

func drawScrollToBottomFAB(g *groupView, right, bottom int, hoverX, hoverY int, hasHover bool, tp timelinePalette) {
	p := theme
	fx := right - 16 - timelineFabSize
	fy := bottom - 16 - timelineFabSize
	timelineFabRect = rr(fx, fy, timelineFabSize, timelineFabSize)
	drawOverflowShadow(fx, fy, timelineFabSize, timelineFabSize, timelineFabSize/2)
	bg := p.bg
	iconCol := p.sub
	if hasHover && timelineRectContains(timelineFabRect, hoverX, hoverY) {
		bg = p.hover
		iconCol = p.accent
	}
	box(fx, fy, timelineFabSize, timelineFabSize, timelineFabSize/2, bg)
	ico("Chevron_Double_Down_32_Line", fx+timelineFabSize/2, fy+timelineFabSize/2, 22, iconCol)
	var unreadBelow uint64
	if selected >= 0 && selected < len(g.rows) {
		if c := g.rows[selected].Incoming; c > g.incomingAtBottom {
			unreadBelow = c - g.incomingAtBottom
		}
	}
	if timelineState.unreadExtra > unreadBelow {
		unreadBelow = timelineState.unreadExtra
	}
	timelineUnreadBelow = unreadBelow
	if unreadBelow > 0 {
		label := strconv.FormatUint(unreadBelow, 10)
		if unreadBelow > 99 {
			label = "99+"
		}
		const bh = 18
		bw := max(18, width(label, 12, 1)+10)
		bx := fx + timelineFabSize/2 - bw/2
		by := fy - 8
		box(bx, by, bw, bh, bh/2, pcBrandBlue)
		center(bx+bw/2, by+bh/2, 12, label, p.onColor, 1)
	}
}

func timelineCanReactMsg(m inbox.Message, row inbox.Row, nowMS int64) bool {
	if online != nil || local != nil {
		return canReactMessage(m, row, nowMS)
	}
	return !row.Left && !m.Recalled && !isMessageExpired(m, nowMS) && !isCallMessage(m) && !isSystemOrSpecialCard(m) && m.ID != ""
}

func drawMediaSendingOrFailedOverlay(x, y, w, h int, state string, m inbox.Message, nowMS int64) {
	p := theme
	if state == "sending" && m.At > 0 && nowMS-m.At < timelineSendDebounce {
		return
	}
	boxRGBA(x, y, w, h, cardR, p.scrimSubtle)
	ovSz := 48
	if min(w, h) < 72 {
		ovSz = 40
	}
	cx, cy := x+w/2, y+h/2
	ox, oy := cx-ovSz/2, cy-ovSz/2
	boxRGBA(ox, oy, ovSz, ovSz, ovSz/2, p.controlAlpha)
	if state == "failed" {
		ico("Retry_24_Line", cx, cy, 22, p.onColor)
		timelineQuickActions = append(timelineQuickActions, timelineQuickAction{ox, oy, ovSz, ovSz, "retry", m})
	} else {
		ico("Clock_24_Line", cx, cy, 20, p.onColor)
	}
}

func (g *groupView) drawChat(right, bottom int) {
	resetCardHits()
	hits = hits[:0]
	quotedHits = quotedHits[:0]
	reactionHits = reactionHits[:0]
	timelineQuoteBoxes = timelineQuoteBoxes[:0]
	timelineQuickActions = timelineQuickActions[:0]
	timelineQuickReactHits = timelineQuickReactHits[:0]
	timelineAvatarHits = timelineAvatarHits[:0]
	timelineSenderHits = timelineSenderHits[:0]
	timelineTextBoxes = timelineTextBoxes[:0]
	timelinePrevReactPopup = timelineReactPopup
	timelineReactPopup = timelineReactPopupState{}
	timelineDividers = timelineDividers[:0]
	timelineStatusPills = timelineStatusPills[:0]
	timelineBubbles = timelineBubbles[:0]
	timelinePinRect = rect{}
	pinBodyRect = rect{}
	pinExpandRect = rect{}
	pinMoreRect = rect{}
	pinScrimRect = rect{}
	pinDropdownRect = rect{}
	pinCollapseRect = rect{}
	pinDropListRect = rect{}
	pinBoardFooterRect = rect{}
	pinDropRows = pinDropRows[:0]
	timelineBannerStackRect = rect{}
	timelineBannerHits = timelineBannerHits[:0]
	activeChatBanners = nil
	timelineFabRect = rect{}
	timelineFriendPhotos = timelineFriendPhotos[:0]
	timelineTypingRect = rect{}
	timelineTypingText = ""
	timelineUnreadBelow = 0

	p := theme
	tp := currentTimelinePalette()
	paneLeft := chatPaneLeftEdge()
	middle := (paneLeft + right) / 2
	if g.pageError != nil {
		center(middle, bottom-90, 14, "Không đọc được tin nhắn", p.err, 1)
		return
	}

	g.reconcileScrollAnchor()
	picking := g.picking()
	isGroup := g.isGroupChat()
	thread := g.activeThreadID()
	owner := online.documentViewOwner(thread)
	documents := &timelineState.documents
	page := documents.prepare(g.page, thread, owner)
	if online != nil && g.atLatest() && selected >= 0 && selected < len(g.rows) {
		page = online.pendingViewPage(thread, page, owner != "")
	}
	origBottom := bottom
	topEdge := top + chatBannerStackHeight(g)
	hoverX0, hoverY0, hasHover0 := timelineCursorPos()
	overlayBlocked := len(menuItems) > 0 || sheet != nil || modalTitle != "" || social != nil || pinOpen
	if overlayBlocked {
		hasHover0 = false
	}
	timelineHoverX, timelineHoverY, timelineHasHover = hoverX0, hoverY0, hasHover0 && !picking
	if len(page) == 0 {
		timelineState.albums = timelineAlbumCache{}
		label := "Chưa có tin nhắn"
		if g.syncing {
			label = "Đang tải lịch sử tin nhắn..."
		}
		centerY := (bottom + topEdge) / 2
		if !g.drawFriendStartCard(middle, right, bottom-18, topEdge, 0) {
			center(middle, centerY, 14, label, p.sub, 0)
		}
		if g.atLatest() && selected >= 0 && selected < len(g.rows) {
			leftBase := paneLeft + chatPad + avaM + timelineAvatarGap
			drawTimelineTypingBubble(leftBase, bottom, max(120, right-leftBase-32), g.rows[selected], isCloudThreadSlot(selected), time.Now(), tp)
		}
		drawChatBannerStack(g, right, tp, hoverX0, hoverY0, hasHover0)
		if pinOpen {
			drawExpandedPinDropdown(g, right, origBottom, hoverX0, hoverY0, hasHover0)
		}
		return
	}

	now := time.Now()
	nowMS := now.UnixMilli()
	albums := &timelineState.albums
	albums.prepare(page, nowMS)
	page = albums.page
	albumSkipped := albums.skipped
	offset := g.pageOffset
	if documents.projected(g.page, offset) {
		offset = documents.paint[offset]
	}
	startIdx := min(max(0, offset), len(page)-1)
	jumpTile := documents.canonical(timelineState.jumpTile)
	highlightID := documents.canonical(g.highlightID)
	timelineState.jumpTile = ""
	// Search, pin and reply jumps can target a non-leading album member.
	// Paint its entire card, leaving the exact search cursor intact.
	for startIdx > 0 && albumSkipped[startIdx] {
		startIdx--
	}
	// Find newest visible non-skipped, non-centered message index for delivery status eligibility.
	latestVisibleIdx := 0
	for j := 0; j < len(page); j++ {
		if albumSkipped[j] {
			continue
		}
		if !timelineIsCenteredMessage(page[j], page[j].Details()) {
			latestVisibleIdx = j
			break
		}
	}

	unreadBoundaryID := g.resolveUnreadBoundary(page)
	if span, ok := timelineState.albums.rows[unreadBoundaryID]; ok {
		unreadBoundaryID = span.head
	}
	hoverX, hoverY, hasHover := hoverX0, hoverY0, hasHover0
	var curRow inbox.Row
	var curPolicy threadPolicy
	isCloud := false
	blockShare := false
	if selected >= 0 && selected < len(g.rows) {
		curRow = g.rows[selected]
		curPolicy = policyForThread(curRow.ID)
		isCloud = isCloudThreadSlot(selected)
		blockShare = blockSharingActive(curRow.ID)
	}

	// Official Zalo PC --audit-message-spacing: padding-bottom 24px, 40px incoming avatar (avaM).
	y := bottom - 24 + g.scrollPixels
	timelineState.viewportHeight = bottom - 24 - topEdge
	avatarX := paneLeft + chatPad
	leftBase := paneLeft + chatPad + avaM + timelineAvatarGap
	if picking {
		avatarX = paneLeft + timelineSelectGutter
		leftBase = paneLeft + timelineSelectGutter + avaM + timelineAvatarGap
	}
	maxWOut := max(110, min(630, (right-paneLeft)*78/100-24))
	maxWIn := max(110, min(maxWOut, right-leftBase-96))
	if picking {
		maxWOut = min(maxWOut, max(110, right-leftBase-chatPad))
		maxWIn = min(maxWIn, max(110, right-leftBase-chatPad))
	}
	if g.atLatest() && curRow.ID != "" {
		if reserved := drawTimelineTypingBubble(leftBase, bottom, maxWIn, curRow, isCloud, now, tp); reserved > 0 {
			y -= reserved
		}
	}

	var topVisibleDateLabel string
	var anyDateNearTop bool

	widthChanged := timelineState.measuredThread == curRow.ID && timelineState.measuredWidth != right-paneLeft
	if timelineState.measuredThread != curRow.ID {
		timelineState.paintedAnchorID, timelineState.paintedAnchorH = "", 0
	}
	if timelineState.measured == nil || timelineState.measuredThread != curRow.ID || timelineState.measuredWidth != right-paneLeft || len(timelineState.measured) > 2*historyWindow {
		timelineState.measured = make(map[string]int)
		timelineState.measuredThread, timelineState.measuredWidth = curRow.ID, right-paneLeft
	}
	previousID, previousBottom := "", y
	// Late photo dimensions, recalls and edits can reflow a card without
	// changing the width. Preserve its visible top edge before painting.
	// Do this only on reflow: the gap below the next row is scrollable too.
	keepAnchorVisible := func(index, bodyHeight int) {
		if index != startIdx {
			return
		}
		height := previousBottom - y
		prior, priorBox := timelineState.paintedAnchorH, timelineState.paintedAnchorBox
		same := previousID != "" && timelineState.paintedAnchorID == previousID && prior > 0
		timelineState.paintedAnchorID, timelineState.paintedAnchorH = previousID, bodyHeight
		timelineState.paintedAnchorBox = height
		if g.scrollPixels <= 0 || jumpTile != "" {
			return
		}
		next := g.scrollPixels
		// The footer can disappear on the first wheel tick. That is not
		// reflow of the message itself and must not consume the wheel input.
		if same && bodyHeight != prior {
			next = max(1, min(height-1, next+height-priorBox))
		} else if widthChanged && next >= height {
			next = max(1, height-1)
		}
		shift := next - g.scrollPixels
		g.scrollPixels = next
		previousBottom += shift
		y += shift
	}
	for i := startIdx; i < len(page) && y > topEdge; i++ {
		if albumSkipped[i] {
			continue
		}
		if previousID != "" {
			timelineState.measured[previousID] = previousBottom - y
		}
		previousID, previousBottom = page[i].ID, y
		m := page[i]
		extra := m.Details()
		incoming := !m.Self
		maxW := maxWIn
		if m.Self {
			maxW = maxWOut
		}
		isSelected := false
		if picking && m.ID != "" && !m.Recalled {
			_, isSelected = g.selection.items[m.ID]
		}

		// Find chronologically previous (older, visually above) and next (newer, visually below)
		// non-skipped messages for exact consecutive sender grouping.
		olderIdx := i + 1
		for olderIdx < len(page) && albumSkipped[olderIdx] {
			olderIdx++
		}
		newerIdx := i - 1
		for newerIdx >= 0 && albumSkipped[newerIdx] {
			newerIdx--
		}
		unreadAbove := unreadBoundaryID != "" && m.ID == unreadBoundaryID
		unreadBelowItem := newerIdx >= 0 && unreadBoundaryID != "" && page[newerIdx].ID == unreadBoundaryID
		dateAbove := m.At > 0 && (olderIdx < len(page) && dayStart(time.UnixMilli(m.At)) != dayStart(time.UnixMilli(page[olderIdx].At)) || olderIdx >= len(page) && g.older < 0 && (local != nil || g.noOlder))
		isFirstInBlock := olderIdx >= len(page) || unreadAbove || dateAbove || !timelineSameBlock(page[olderIdx], m)
		isLastInBlock := newerIdx < 0 || unreadBelowItem || !timelineSameBlock(m, page[newerIdx])
		isFirstThreadOfBlock := olderIdx >= len(page) || dateAbove || unreadAbove

		if m.At > 0 {
			topVisibleDateLabel = dateLabel(time.UnixMilli(m.At))
		}

		// Check whether this item is a multi-photo album run (F-036).
		album, isAlbum := albums.heads[i]
		var card *cardView
		if isAlbum {
			card = album.card(page, maxW)
		} else {
			card = cardPresentation(m, extra, maxW)
			card.preparePreview()
		}
		// Centered cards (system events, note/pin, ecard, group polls, group reminders).
		if card != nil && card.centered {
			y -= card.h
			keepAnchorVisible(i, card.h)
			px := middle - card.w/2
			if px < paneLeft+chatPad {
				px = paneLeft + chatPad
			}
			card.draw(px, y, card.w)
			hits = append(hits, messageHit{px, y, card.w, card.h, m})
			timelineBubbles = append(timelineBubbles, timelineBubbleMeta{
				msgID: m.ID, x: px, y: y, w: card.w, h: card.h, centered: true,
			})
			// Collapse double 16px gaps when divider immediately follows above.
			if unreadAbove {
				y = drawUnreadDivider(middle, y-4, right, tp)
			}
			if dateAbove {
				prevY := y
				if unreadAbove {
					prevY += timelineGapDivider - 4
				} else {
					prevY -= 4
				}
				y = drawDateDivider(middle, prevY, right, dateLabel(time.UnixMilli(m.At)), tp)
				if prevY-26 >= topEdge-12 && prevY-26 <= topEdge+48 {
					anyDateNearTop = true
				}
			}
			if !unreadAbove && !dateAbove {
				y -= timelineGapDivider
			}
			if olderIdx >= len(page) {
				g.drawFriendStartCard(middle, right, y, topEdge, len(page))
			}
			continue
		}

		recalled := m.Recalled || (card != nil && card.recalled)
		expired := m.Expired || (card != nil && card.expired)
		delivery := resolveTimelineDelivery(g, m, i, page, latestVisibleIdx)
		if recalled || expired {
			delivery = timelineDeliveryInfo{}
		}

		var highlightRemain time.Duration
		var targetTile *albumTile
		if isAlbum && card != nil && highlightID != "" {
			for j := range card.albumTiles {
				if card.albumTiles[j].msg.ID == highlightID && !card.albumTiles[j].recalled {
					targetTile = &card.albumTiles[j]
					break
				}
			}
		}
		if !picking && m.ID != "" && (m.ID == highlightID || targetTile != nil) && !recalled && !expired && now.Before(g.highlightUntil) {
			highlightRemain = time.Until(g.highlightUntil)
		}

		emojis, reactTotal := collectReactionSummary(g, m)
		if recalled || expired {
			emojis, reactTotal = nil, 0
		}
		hasReactions := len(emojis) > 0 && reactTotal > 0
		canReact := !picking && !recalled && !expired && timelineCanReactMsg(m, curRow, nowMS)
		canReply := !picking && !recalled && !expired && canReplyMessage(m, curRow, curPolicy, nowMS)
		canForward := !picking && !recalled && !expired && canForwardMessage(m, blockShare, nowMS)
		pinnedQuickReact := canReact && incoming && (i == latestVisibleIdx || i == 0) && g.atLatest() && !isCloud && !isThreadOARow(curRow)

		sender := incoming && isGroup && m.Sender != "" && isFirstInBlock
		stamp := isLastInBlock || (isFirstInBlock && isFirstThreadOfBlock) || delivery.state == "failed" || m.LocalID != ""
		adminHL := isAdminHighlightedMessage(g, m)

		drawSenderPill := func(sx, sy, swMax int) {
			sn := trim(m.Sender, max(80, swMax), 13, 0)
			sw := width(sn, 13, 0) + 16
			boxRGBA(sx, sy-24, sw, 20, 10, p.sysPillAlpha)
			str(sx+8, sy-14, 13, sn, p.sub, 0)
			timelineSenderHits = append(timelineSenderHits, timelineSenderHit{x: sx, y: sy - 24, w: sw, h: 20, m: m})
		}

		drawMultiSelectRow := func(rowY, rowH int) {
			if !picking || m.ID == "" || recalled || expired {
				return
			}
			cbX, cbY := paneLeft+22, rowY+min(22, rowH/2)
			icon, ink := "ic_checkbox_circle_normal", p.sub
			if isSelected {
				tint(paneLeft, rowY-4, right-paneLeft, rowH+8, p.accent, 26)
				icon, ink = "ic_checkbox_circle_selected", p.accent
			} else if hasHover && hoverX >= paneLeft && hoverX < right && hoverY >= rowY-4 && hoverY < rowY+rowH+4 {
				// Checkbox hover preview (.select-btn:hover > .hover-unselected-msg).
				circleAlpha(cbX-11, cbY-11, 22, p.accent, 34)
				ink = p.accent
			}
			ico(icon, cbX, cbY, 22, ink)
		}

		drawJumpWash := func(rowY, rowH int) {
			if highlightRemain <= 0 {
				return
			}
			elapsed := timelineHighlightMS*time.Millisecond - highlightRemain
			washCol := tp.jumpBg
			if elapsed < timelinePulseMS*time.Millisecond {
				washCol = tp.jumpPulseBg
			}
			fill(paneLeft, rowY-4, right-paneLeft, rowH+8, washCol)
		}

		// Frameless cards (photo, album, video, GIF, sticker, contact, location, call, OA/Zinstant).
		if card != nil && card.frameless {
			showMediaStamp := !card.noStamp && stamp && m.At > 0
			hasFooterRow := showMediaStamp || delivery.show
			footerGap := 4
			if hasReactions || pinnedQuickReact {
				footerGap = 16
			}
			if hasFooterRow {
				y -= timelineStatusPillH + footerGap
			} else if hasReactions {
				y -= 13
			}
			w := card.w
			x := leftBase
			if m.Self {
				x = right - chatPad - w
			}
			y -= card.h
			if i == startIdx && targetTile != nil && targetTile.msg.ID == jumpTile {
				// A tall album may start above the viewport. Reveal the target
				// once, preserving the measured row height and later wheel input.
				if shift := topEdge - (y + targetTile.y); shift > 0 {
					g.scrollPixels += shift
					previousBottom += shift
					y += shift
					g.captureScrollAnchor()
				}
			}
			keepAnchorVisible(i, card.h)
			cardY := y
			if targetTile == nil {
				drawJumpWash(cardY, card.h)
			}
			if sender {
				drawSenderPill(x, cardY, w)
			}
			drawMultiSelectRow(cardY, card.h)
			hasAvatar := incoming && isFirstInBlock
			if hasAvatar {
				g.drawIncomingAvatar(m, avatarX, cardY)
			}
			if highlightRemain > 0 && targetTile == nil {
				strokeBox(x-1, cardY-1, w+2, card.h+2, cardR+1, tp.jumpBorder)
				strokeBox(x, cardY, w, card.h, cardR, tp.jumpBorder)
			}
			card.draw(x, cardY, w)
			if highlightRemain > 0 && targetTile != nil {
				tile := targetTile
				strokeBox(x+tile.x, cardY+tile.y, tile.w, tile.h, tile.radius, tp.jumpBorder)
				strokeBox(x+tile.x+1, cardY+tile.y+1, tile.w-2, tile.h-2, max(0, tile.radius-1), tp.jumpBorder)
			}
			if m.Self && !picking && (delivery.state == "failed" || delivery.state == "sending") {
				drawMediaSendingOrFailedOverlay(x, cardY, w, card.h, delivery.state, m, nowMS)
			}
			// Unified single-row translucent .bubble-message-time-status below frameless media.
			if hasFooterRow {
				rowY := cardY + card.h + footerGap
				if m.Self {
					statusW := 0
					if delivery.show {
						statusW = drawTimelineStatusPill(g, delivery, x+w, rowY, m, tp)
					}
					if showMediaStamp {
						ts := time.UnixMilli(m.At).Format("15:04")
						tw := width(ts, 12, 0) + 16
						tx := x + w - tw
						if statusW > 0 {
							tx = x + w - statusW - 4 - tw
						}
						boxRGBA(tx, rowY, tw, timelineStatusPillH, pcStatusPillR, p.stampAlpha)
						center(tx+tw/2, rowY+timelineStatusPillH/2, 12, ts, p.onColor, 0)
					}
				} else if showMediaStamp {
					ts := time.UnixMilli(m.At).Format("15:04")
					tw := width(ts, 12, 0) + 16
					boxRGBA(x, rowY, tw, timelineStatusPillH, pcStatusPillR, p.stampAlpha)
					center(x+tw/2, rowY+timelineStatusPillH/2, 12, ts, p.onColor, 0)
				}
			}
			directHover := hasHover && !picking && !recalled && !expired &&
				timelinePointInBubbleHover(m.ID, x, cardY, w, card.h, m.Self, right, hoverX, hoverY)
			if directHover {
				updateTimelineHoverGrace(m.ID, now)
			}
			hovered := directHover || (!picking && !recalled && !expired && timelineHoverGraceActive(m.ID, now))
			if hasReactions || hovered || pinnedQuickReact {
				drawReactionPill(emojis, reactTotal, x, w, cardY+card.h-9, m.Self, m, hovered, pinnedQuickReact, canReact, hoverX, hoverY, hasHover, tp)
			}
			if hovered {
				drawHoverActionStrip(x, cardY, w, card.h, m.Self, right, hoverX, hoverY, m, canReply, canForward, tp)
			}
			if len(card.albumTiles) > 0 {
				for _, tb := range card.albumTiles {
					hits = append(hits, messageHit{x + tb.x, cardY + tb.y, tb.w, tb.h, tb.msg})
				}
			} else {
				hits = append(hits, messageHit{x, cardY, w, card.h, m})
			}
			timelineBubbles = append(timelineBubbles, timelineBubbleMeta{
				msgID: m.ID, x: x, y: cardY, w: w, h: card.h,
				self: m.Self, hasAvatar: hasAvatar, hasSender: sender,
				hasStamp: showMediaStamp, isAlbum: len(card.albumTiles) > 0,
				albumCount: len(card.albumTiles),
			})
			if sender {
				y -= 24
			}
			if unreadAbove {
				y = drawUnreadDivider(middle, y, right, tp)
			}
			if dateAbove {
				prevY := y
				if unreadAbove {
					prevY += timelineGapDivider - 4
				}
				y = drawDateDivider(middle, prevY, right, dateLabel(time.UnixMilli(m.At)), tp)
				if prevY-26 >= topEdge-12 && prevY-26 <= topEdge+48 {
					anyDateNearTop = true
				}
			} else if olderIdx < len(page) && !unreadAbove {
				if isFirstInBlock {
					y -= timelineGapDiffSender
				} else {
					y -= timelineGapSameSender
				}
			}
			if olderIdx >= len(page) {
				g.drawFriendStartCard(middle, right, y, topEdge, len(page))
			}
			continue
		}

		// Framed message bubble (text/rich text, voice, file, link, product, transfer, forward, tombstone/unknown).
		quote := buildTimelineQuote(g, m, extra, page)
		if recalled || expired {
			quote = timelineQuoteView{}
		}

		var tv *textView
		var linkTV *textView
		var lines []string
		if card == nil {
			tv = textCardPresentation(m, extra, maxW)
			if tv == nil {
				bodyText := m.Text
				if expired {
					bodyText = "Tin nhắn đã hết hạn"
				} else if recalled {
					bodyText = "Tin nhắn đã được thu hồi"
				}
				lines = wrapText(bodyText, maxW-2*cardPad, max(3, (bottom-topEdge-120)/22))
			}
		} else if card.card.Type == model.MsgTypeLink && !recalled && !expired && strings.TrimSpace(m.Text) != "" {
			// P6A-16 (LK-01): Render sender m.Text above link preview card.
			linkTV = textCardPresentation(m, extra, maxW)
		}

		var preview *tex
		if !recalled && !expired && card == nil {
			preview = previewTexture(m.Thumb)
		}

		framelessEmoji := tv != nil && tv.frameless && !quote.show && !recalled && !expired
		framelessPhoto := preview != nil || (!recalled && !expired && m.Image > 0)
		framelessItem := framelessPhoto || framelessEmoji

		// Reserve space below bubble for status pill / frameless timestamp / reactions.
		showLegacyMediaStamp := framelessItem && stamp && m.At > 0
		if framelessItem {
			hasFooterRow := showLegacyMediaStamp || delivery.show
			footerGap := 4
			if hasReactions || pinnedQuickReact {
				footerGap = 16
			}
			if hasFooterRow {
				y -= timelineStatusPillH + footerGap
			} else if hasReactions {
				y -= 13
			}
		} else {
			if delivery.show {
				statusGap := 4
				if hasReactions || pinnedQuickReact {
					statusGap = 16
				}
				y -= timelineStatusPillH + statusGap
			} else if hasReactions {
				y -= 13
			}
		}

		// Measure bubble dimensions matching Zalo PC .card / .card--text.
		w, h := 40, 2*cardPad+len(lines)*22
		if card != nil {
			w, h = card.w, card.h
			if linkTV != nil {
				w = max(w, linkTV.w)
				h += linkTV.h + 6
			}
		} else if tv != nil {
			if framelessEmoji {
				w, h = tv.w, tv.h
			} else {
				w, h = tv.w, 2*cardPad+tv.h
			}
		}
		if !framelessItem {
			for _, line := range lines {
				w = max(w, width(line, 15, 0)+2*cardPad)
			}
			if sender {
				if card == nil {
					w = max(w, min(maxW, width(m.Sender, 13, 0)+2*cardPad))
				}
				h += 20
			}
			if quote.show {
				h += quote.h + 8
				quoteMinW := 180
				if quote.hasThumb {
					quoteMinW = 240
				}
				w = max(w, min(maxW, max(quoteMinW, width(quote.body, 14, 0)+76)))
			}
			if stamp && (card == nil || !card.noStamp) {
				h += 20
				w = max(w, 72)
			}
			// Enforce Zalo PC .pin-react (60px) and .has-status (90px) bubble min-widths.
			if hasReactions {
				w = max(w, 60)
			}
			if delivery.show {
				w = max(w, 90)
			}
			w = min(maxW, w)
		} else if framelessPhoto {
			if preview != nil {
				w = min(260, maxW, preview.w)
				h = max(1, w*preview.h/preview.w)
				if h > 320 {
					h = 320
					w = max(1, h*preview.w/preview.h)
				}
			} else if m.Image > 0 {
				w = min(240, maxW)
				h = w
				if m.Image == 1 {
					h = w * 316 / 240
				}
			}
		}

		x := leftBase
		if m.Self {
			x = right - chatPad - w
		}
		y -= h
		keepAnchorVisible(i, h)

		drawJumpWash(y, h)

		// Floating sender name pill above frameless media/emoji in group chats.
		mediaSenderPill := framelessItem && sender
		if mediaSenderPill {
			drawSenderPill(x, y, w)
		}

		drawMultiSelectRow(y, h)

		// Incoming sender avatar shown ONCE on the first message of the block (kept visible in multi-select).
		hasAvatar := incoming && isFirstInBlock
		if hasAvatar {
			g.drawIncomingAvatar(m, avatarX, y)
		}

		// Side circular indicator for outgoing failed / sending framed bubbles (debounced).
		if !framelessPhoto && m.Self && !picking && (delivery.state == "failed" || (delivery.state == "sending" && (m.At == 0 || nowMS-m.At >= timelineSendDebounce))) {
			sx := x - 32
			sy := y + max(0, h/2-12)
			if sx >= paneLeft+8 {
				boxRGBA(sx, sy, 24, 24, 12, p.stampAlpha)
				if delivery.state == "failed" {
					ico("Retry_24_Line", sx+12, sy+12, 14, p.onColor)
					timelineQuickActions = append(timelineQuickActions, timelineQuickAction{sx, sy, 24, 24, "retry", m})
				} else {
					ico("Clock_24_Line", sx+12, sy+12, 13, p.onColor)
				}
			}
		}

		if preview != nil {
			if highlightRemain > 0 {
				strokeBox(x-1, y-1, w+2, h+2, cardR+1, tp.jumpBorder)
				strokeBox(x, y, w, h, cardR, tp.jumpBorder)
			}
			drawRoundedTex(preview, x, y, w, h, cardR, cardR, cardR, cardR, false)
			if m.Text == "[Video]" && avatarURL(extra.URL) {
				if !drawPCAsset("Play-Circle-Opacity.svg", x+w/2-20, y+h/2-20, 40, 40) {
					boxRGBA(x+w/2-20, y+h/2-20, 40, 40, 20, p.controlAlpha)
					ico("Play_24_Filled", x+w/2, y+h/2, 20, p.onColor)
				}
			}
			if m.Self && !picking && (delivery.state == "failed" || delivery.state == "sending") {
				drawMediaSendingOrFailedOverlay(x, y, w, h, delivery.state, m, nowMS)
			}
		} else if !recalled && !expired && m.Image > 0 {
			if highlightRemain > 0 {
				strokeBox(x-1, y-1, w+2, h+2, cardR+1, tp.jumpBorder)
				strokeBox(x, y, w, h, cardR, tp.jumpBorder)
			}
			photo(pic(m.Image-1), x, y, w, h, cardR)
		} else if framelessEmoji {
			if highlightRemain > 0 {
				strokeBox(x-1, y-1, w+2, h+2, cardR+1, tp.jumpBorder)
				strokeBox(x, y, w, h, cardR, tp.jumpBorder)
			}
			tv.draw(x, y, w)
		} else {
			drawTimelineBubble(x, y, w, h, m.Self, isFirstInBlock && !recalled && !expired, isSelected, adminHL, highlightRemain, tp)
			if card != nil {
				contentTop := y
				if sender {
					sn := trim(m.Sender, w-2*cardPad, 13, 0)
					str(x+cardPad, y+cardPad+4, 13, sn, p.sub, 0)
					timelineSenderHits = append(timelineSenderHits, timelineSenderHit{x: x + cardPad, y: y + cardPad - 4, w: min(w-2*cardPad, width(sn, 13, 0)+4), h: 18, m: m})
					contentTop = y + 20
				}
				if quote.show {
					qx, qy, qw := x+cardPad-3, contentTop+8, w-2*(cardPad-3)
					drawTimelineQuote(quote, qx, qy, qw, m.Self, isSelected, tp)
					if !quote.vanished && quote.targetID != "" && quote.targetID != m.ID {
						quotedHits = append(quotedHits, quoteHit{qx, qy, qw, quote.targetID})
						timelineQuoteBoxes = append(timelineQuoteBoxes, timelineQuoteBox{qx, qy, qw, quote.h, quote.targetID})
					}
					contentTop += quote.h + 8
				}
				if linkTV != nil {
					linkTV.draw(x, contentTop+cardPad/2, w)
					contentTop += linkTV.h + 6
				}
				card.draw(x, contentTop, w)
			} else {
				topY := y + cardPad
				if sender {
					sn := trim(m.Sender, w-2*cardPad, 13, 0)
					str(x+cardPad, topY+7, 13, sn, p.sub, 0)
					timelineSenderHits = append(timelineSenderHits, timelineSenderHit{x: x + cardPad, y: topY - 2, w: min(w-2*cardPad, width(sn, 13, 0)+4), h: 18, m: m})
					topY += 20
				}
				if quote.show {
					qx, qy, qw := x+cardPad-3, topY, w-2*(cardPad-3)
					drawTimelineQuote(quote, qx, qy, qw, m.Self, isSelected, tp)
					if !quote.vanished && quote.targetID != "" && quote.targetID != m.ID {
						quotedHits = append(quotedHits, quoteHit{qx, qy, qw, quote.targetID})
						timelineQuoteBoxes = append(timelineQuoteBoxes, timelineQuoteBox{qx, qy, qw, quote.h, quote.targetID})
					}
					topY += quote.h + 8
				}
				if tv != nil {
					tv.draw(x, topY, w)
					topY += tv.h
				} else {
					ink := p.fg
					if recalled || expired {
						ink = p.soft
					}
					msgKey := messageStateKey(m)
					tbox := timelineTextBox{msgKey: msgKey, msg: m, x: x + cardPad, y: topY, w: w - 2*cardPad, h: len(lines) * 22}
					var fullBuf strings.Builder
					curByte := 0
					for li, line := range lines {
						if li > 0 {
							fullBuf.WriteByte('\n')
							curByte++
						}
						if !recalled && !expired {
							drawTimelineTextSelectionBG(msgKey, curByte, curByte+len(line), line, x+cardPad, topY+10, 15, 0)
						}
						str(x+cardPad, topY+10, 15, line, ink, 0)
						if !recalled && !expired {
							lw := safeTextWidth(line, 15, 0)
							tbox.spans = append(tbox.spans, timelineTextSpan{
								x: x + cardPad, y: topY, w: lw, h: 22,
								startByte: curByte, endByte: curByte + len(line),
								text: line, fontSize: 15, fontStyle: 0,
							})
						}
						fullBuf.WriteString(line)
						curByte += len(line)
						topY += 22
					}
					if !recalled && !expired && len(tbox.spans) > 0 {
						tbox.fullText = fullBuf.String()
						registerTimelineTextBox(tbox)
					}
				}
			}
			if stamp && (card == nil || !card.noStamp) && m.At > 0 {
				// Official Zalo PC inside-bubble timestamp ALWAYS uses --N90 (p.bubbleTime).
				str(x+cardPad, y+h-14, 12, time.UnixMilli(m.At).Format("15:04"), p.bubbleTime, 0)
			}
		}

		// Unified single-row translucent .bubble-message-time-status for frameless media/emoji.
		if framelessItem && (showLegacyMediaStamp || delivery.show) {
			footerGap := 4
			if hasReactions || pinnedQuickReact {
				footerGap = 16
			}
			rowY := y + h + footerGap
			if m.Self {
				statusW := 0
				if delivery.show {
					statusW = drawTimelineStatusPill(g, delivery, x+w, rowY, m, tp)
				}
				if showLegacyMediaStamp {
					ts := time.UnixMilli(m.At).Format("15:04")
					tw := width(ts, 12, 0) + 16
					tx := x + w - tw
					if statusW > 0 {
						tx = x + w - statusW - 4 - tw
					}
					boxRGBA(tx, rowY, tw, timelineStatusPillH, pcStatusPillR, p.stampAlpha)
					center(tx+tw/2, rowY+timelineStatusPillH/2, 12, ts, p.onColor, 0)
				}
			} else if showLegacyMediaStamp {
				ts := time.UnixMilli(m.At).Format("15:04")
				tw := width(ts, 12, 0) + 16
				boxRGBA(x, rowY, tw, timelineStatusPillH, pcStatusPillR, p.stampAlpha)
				center(x+tw/2, rowY+timelineStatusPillH/2, 12, ts, p.onColor, 0)
			}
		} else if delivery.show {
			statusGap := 4
			if hasReactions || pinnedQuickReact {
				statusGap = 16
			}
			drawTimelineStatusPill(g, delivery, x+w, y+h+statusGap, m, tp)
		}

		// Hover quick-action strip & bottom-corner reaction pill.
		directHover := hasHover && !picking && !recalled && !expired &&
			timelinePointInBubbleHover(m.ID, x, y, w, h, m.Self, right, hoverX, hoverY)
		if directHover {
			updateTimelineHoverGrace(m.ID, now)
		}
		hovered := directHover || (!picking && !recalled && !expired && timelineHoverGraceActive(m.ID, now))
		if hasReactions || hovered || pinnedQuickReact {
			drawReactionPill(emojis, reactTotal, x, w, y+h-9, m.Self, m, hovered, pinnedQuickReact, canReact, hoverX, hoverY, hasHover, tp)
		}
		if hovered {
			drawHoverActionStrip(x, y, w, h, m.Self, right, hoverX, hoverY, m, canReply, canForward, tp)
		}

		hits = append(hits, messageHit{x, y, w, h, m})
		timelineBubbles = append(timelineBubbles, timelineBubbleMeta{
			msgID: m.ID, x: x, y: y, w: w, h: h,
			self: m.Self, hasAvatar: hasAvatar, hasSender: sender,
			hasStamp: stamp, hasQuote: quote.show, recalled: recalled, expired: expired,
		})

		if mediaSenderPill {
			y -= 24
		}

		// Unread divider above the oldest unread message.
		if unreadAbove {
			y = drawUnreadDivider(middle, y, right, tp)
		}

		// Date divider when calendar day changes or at oldest start of history.
		if dateAbove {
			prevY := y
			if unreadAbove {
				prevY += timelineGapDivider - 4
			}
			y = drawDateDivider(middle, prevY, right, dateLabel(time.UnixMilli(m.At)), tp)
			if prevY-26 >= topEdge-12 && prevY-26 <= topEdge+48 {
				anyDateNearTop = true
			}
		} else if olderIdx < len(page) && !unreadAbove {
			if isFirstInBlock {
				y -= timelineGapDiffSender
			} else {
				y -= timelineGapSameSender
			}
		}
		if olderIdx >= len(page) {
			g.drawFriendStartCard(middle, right, y, topEdge, len(page))
		}
	}

	if previousID != "" {
		timelineState.measured[previousID] = previousBottom - y
	}
	if g.syncing && len(page) > 0 {
		drawTopLoadingPill(middle, topEdge, tp)
	} else if !g.atLatest() && !anyDateNearTop && topVisibleDateLabel != "" {
		drawStickyDateIsland(middle, topEdge, topVisibleDateLabel)
	}
	drawReactionPickerPopup(paneLeft, right, topEdge, hoverX, hoverY, hasHover, tp)
	drawPartialQuotePopper(paneLeft, right, topEdge, bottom, hoverX, hoverY, hasHover)
	drawChatBannerStack(g, right, tp, hoverX, hoverY, hasHover)
	if !g.atLatest() {
		drawScrollToBottomFAB(g, right, bottom, hoverX, hoverY, hasHover, tp)
	}
	if pinOpen {
		drawExpandedPinDropdown(g, right, origBottom, hoverX, hoverY, hasHover)
	}
}

func timelineTypingAnimating() bool {
	if online == nil || groups == nil || selected < 0 || selected >= len(groups.rows) || !groups.atLatest() {
		return false
	}
	if isCloudThreadSlot(selected) {
		return false
	}
	row := groups.rows[selected]
	text, _, _ := typingIndicatorForThread(row.ID, time.Now())
	return text != ""
}

func drawTimelineTypingBubble(leftBase, bottom, maxW int, row inbox.Row, isCloud bool, now time.Time, tp timelinePalette) int {
	if isCloud || row.ID == "" {
		return 0
	}
	typText, _, _ := typingIndicatorForThread(row.ID, now)
	if typText == "" {
		return 0
	}
	p := theme
	bh := 28
	textMax := max(48, maxW-54)
	shown := trim(typText, textMax, 12, 0)
	bw := min(max(86, 44+width(shown, 12, 0)+14), max(86, maxW))
	bx := leftBase
	by := bottom - bh - 8
	drawBubbleShadow(bx, by, bw, bh, bh/2)
	box(bx, by, bw, bh, bh/2, p.received)
	if p == night {
		strokeBoxAlpha(bx, by, bw, bh, bh/2, p.border, 120)
	}
	phase := int((now.UnixMilli() / 260) % 3)
	for d := 0; d < 3; d++ {
		dotX := bx + 12 + d*8
		dotY := by + bh/2 - 2
		dotCol := p.sub
		if d == phase {
			dotY -= 2
			dotCol = p.accent
		}
		circle(dotX, dotY, 4, dotCol)
	}
	str(bx+40, by+bh/2, 12, shown, p.sub, 0)
	timelineTypingRect = rr(bx, by, bw, bh)
	timelineTypingText = typText
	return bh + 10
}
