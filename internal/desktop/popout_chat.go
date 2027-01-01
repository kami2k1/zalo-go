package desktop

import (
	"context"
	"encoding/binary"
	"strings"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

const (
	maxPopoutChatWindows = 5
	popoutChatDefaultW   = 600
	popoutChatCompactW   = 520
	popoutChatDefaultH   = 650
	popoutChatMinW       = 470
	popoutChatMinH       = 570
	popoutCascadeStepX   = 18
	popoutCascadeStepY   = 32
	popoutTitleBtnW      = pcTitleBtnW
)

type popoutArchivePageResult struct {
	edge               inbox.Message
	pageRequest, newer bool
	threadID           model.ID
	msgs               []inbox.Message
	err                error
}

type popoutChatTimelineState struct {
	page               []inbox.Message
	repair             timelineRepairKey
	history            []inbox.Message
	board              []inbox.Message
	pageOffset         int
	scrollPixels       int
	older              int64
	cursor             int64
	cursors            []int64
	dbOffset           int
	noOlder            bool
	detached           bool
	syncing            bool
	pageError          error
	lastReceived       uint64
	lastRecall         uint64
	lastOutboxLen      int
	incomingAtBottom   uint64
	highlightID        string
	highlightUntil     time.Time
	selection          *messageSelection
	anchor             timelineAnchorState
	pinOpen            bool
	boardIndex         int
	pinBodyRect        rect
	pinExpandRect      rect
	pinMoreRect        rect
	pinScrimRect       rect
	pinDropdownRect    rect
	pinCollapseRect    rect
	pinDropListRect    rect
	pinBoardFooterRect rect
	pinDropRows        []pinDropRowHit
	pinDropScroll      int
	pinUnreadDot       bool
	archiveCh          chan popoutArchivePageResult
}

type popoutChatHitsState struct {
	hits             []messageHit
	visibleBottom    int
	quotedHits       []quoteHit
	reactionHits     []messageHit
	quoteBoxes       []timelineQuoteBox
	quickActions     []timelineQuickAction
	quickReactHits   []timelineQuickReactHit
	avatarHits       []timelineAvatarHit
	senderHits       []timelineSenderHit
	textBoxes        []timelineTextBox
	textSel          timelineTextSelection
	reactPopup       timelineReactPopupState
	prevReactPopup   timelineReactPopupState
	dividers         []timelineDividerRect
	statusPills      []timelineStatusRect
	bubbles          []timelineBubbleMeta
	pinRect          rect
	fabRect          rect
	replyRect        rect
	friendPhotos     []friendPhotoHit
	unreadBelow      uint64
	bannerStackRect  rect
	bannerHits       []timelineBannerHit
	activeBanners    []chatBannerKind
	cardHits         []cardSubHit
	cardHitsFrame    int
	hoverX, hoverY   int
	hasHover         bool
	hoverGraceMsg    string
	hoverGraceUntil  time.Time
	uiHover          uiHoverTarget
	hdrPaneX         int
	hdrPaneW         int
	hdrDrawW         int
	hdrDrawInfoOpen  bool
	hdrLastSlot      int
	hdrBackRect      rect
	hdrAvatarRect    rect
	hdrE2EERect      rect
	hdrTitleRect     rect
	hdrTitleEditRect rect
	hdrMemberRect    rect
	hdrLabelRect     rect
	hdrActionRects   []headerActionBtn
	hdrMemberTooltip string
	hdrMemberIsMut   bool
	hdrLabelTooltip  string
	hdrHoverX        int
	hdrHoverY        int
	hdrHasHover      bool
	hdrPressedKey    string
}

type hoverTooltipSnap struct {
	key      string
	text     string
	anchor   rect
	since    time.Time
	wakeTim  *time.Timer
	lastRect rect
}

func swapHoverTooltip(next hoverTooltipSnap) hoverTooltipSnap {
	hoverTooltip.mu.Lock()
	prev := hoverTooltipSnap{
		key:      hoverTooltip.key,
		text:     hoverTooltip.text,
		anchor:   hoverTooltip.anchor,
		since:    hoverTooltip.since,
		wakeTim:  hoverTooltip.wakeTim,
		lastRect: hoverTooltip.lastRect,
	}
	hoverTooltip.key = next.key
	hoverTooltip.text = next.text
	hoverTooltip.anchor = next.anchor
	hoverTooltip.since = next.since
	hoverTooltip.wakeTim = next.wakeTim
	hoverTooltip.lastRect = next.lastRect
	hoverTooltip.mu.Unlock()
	return prev
}

type popoutChatComposerState struct {
	draft            string
	editor           draftEditor
	focus            string
	replyTo          *inbox.Message
	linkPrev         composerLinkPreviewState
	quoteBodyRect    shellRect
	quoteCloseRect   shellRect
	urgencyCloseRect shellRect
	linkCloseRect    shellRect
	lockLinks        []lockBarLinkHit
	lockHoverKey     string
	rtfBar           rtfToolsState
	mentionPop       mentionPopoverState
	suggestions      stickerSuggestionState
	quickPop         quickMsgPopoverState
	composerBarPop   composerBarPopState
	quickEmojiPop    quickEmojiSettingState
	composerTray     composerMediaTrayState
	dragDropOverlay  dragDropOverlayState
	collectingFiles  bool
	droppedFiles     []string
	sheet            *deskSheet
	menuItems        []menuEntry
	menuMeta         []menuItemStyle
	menuX            int
	menuY            int
	activeItem       int
	menuStart        int
	menuBoxW         int
	menuFixedH       int
	menuFixedForH    int
	menuOpenSubIdx   int
	menuSubStack     []*menuLevel
	menuKindTag      string
	chooser          *listChooser
	hoverTooltip     hoverTooltipSnap
	reacted          bool
}

type popoutChatWindow struct {
	sub             *sdlSubWindow
	threadID        model.ID
	slot            int
	title           string
	posX, posY      int
	hoverTitleBtn   int // 0=none, 1=min, 2=max, 3=close
	mouseX, mouseY  int
	pointerInWindow bool
	dragging        bool
	grabX, grabY    int32
	lastLocalRev    uint64
	pins            popoutPinState
	search          popoutSearchState
	tl              popoutChatTimelineState
	hits            popoutChatHitsState
	comp            popoutChatComposerState
}

var (
	popoutChats           []*popoutChatWindow
	popoutMainDirty       bool
	popoutLocalReloadRev  uint64
	popoutLastCascadeX    int
	popoutLastCascadeY    int
	popoutCascadeMainW    int
	popoutHasCascadePos   bool
	popoutSubWinCreateFn  func(kind subWindowKind, title string, x, y, w, h, minW, minH int, frameless, resizable bool, openerWinID uint32) (*sdlSubWindow, error)
	popoutSubWinDestroyFn func(sub *sdlSubWindow)
)

func init() {
	onPopoutChatDraw = drawPopoutChatSubWindow
	onPopoutChatEvent = handlePopoutChatSubEvent
	onPopoutChatClose = closePopoutChatBySub
	onPopoutChatHitTest = hitTestPopoutChatSubWindow
	onPopoutChatAnimating = isPopoutChatSubAnimating
}

func closePopoutChatBySub(sub *sdlSubWindow) {
	if pc := findPopoutChatBySub(sub); pc != nil {
		closePopoutChat(pc)
		return
	}
	if sub != nil && !sub.closing {
		destroySubWindow(sub)
	}
}

func hitTestPopoutChatSubWindow(sub *sdlSubWindow, lx, ly int) uint32 {
	if sub == nil {
		return sdlHitTestNormal
	}
	if pc := findPopoutChatBySub(sub); pc != nil {
		if len(pc.comp.menuItems) > 0 || pc.comp.sheet != nil {
			return sdlHitTestNormal
		}
	}
	return classifySubWindowHitTest(lx, ly, sub.w, sub.h, titleH, 3*popoutTitleBtnW, sub.maximized)
}

func isPopoutChatSubAnimating(sub *sdlSubWindow) bool {
	if sub == nil || sub.closing || sub.hidden || sub.minimized || !sub.focused {
		return false
	}
	pc := findPopoutChatBySub(sub)
	if pc == nil {
		return false
	}
	anim := false
	withChildChatContext(pc, func() {
		anim = timelineMediaAnimating() || mediaDockAnimating()
	})
	return anim
}

func isPopoutChatRenderTarget() bool {
	return activePaintSub != nil && activePaintSub.kind == subWinChat
}

// mainPhotoOverlayOpen reports whether the Photo/Video Viewer is currently
// rendered as an inline overlay inside the Main Window (single-window / test
// mode) rather than in its own detached "Zalo Photo" native OS window.
func mainPhotoOverlayOpen() bool {
	if !photoOpenInMain() {
		return false
	}
	return findSubWindowByKind(subWinPhoto) == nil
}

func findSubWindowByKind(kind subWindowKind) *sdlSubWindow {
	for _, sub := range activeSubWindows() {
		if sub != nil && sub.kind == kind {
			return sub
		}
	}
	return nil
}

func slotByThreadID(id model.ID) int {
	if id == "" || groups == nil {
		return -1
	}
	for i, r := range groups.rows {
		if r.ID == id {
			return i
		}
	}
	return -1
}

func pruneClosedPopoutChats() {
	if len(popoutChats) == 0 {
		return
	}
	n := 0
	for _, pc := range popoutChats {
		if pc == nil || pc.sub == nil || pc.sub.closing {
			if pc != nil {
				pc.pins.stop()
				pc.search.cancelJump()
				pc.search.panel.reset()
				pc.comp.suggestions.cancelLookup()
			}
			continue
		}
		popoutChats[n] = pc
		n++
	}
	for i := n; i < len(popoutChats); i++ {
		popoutChats[i] = nil
	}
	popoutChats = popoutChats[:n]
	if len(popoutChats) == 0 {
		popoutHasCascadePos = false
	}
}

func findPopoutChatByThreadID(id model.ID) *popoutChatWindow {
	pruneClosedPopoutChats()
	if id == "" {
		return nil
	}
	for _, pc := range popoutChats {
		if pc != nil && pc.threadID == id {
			return pc
		}
	}
	return nil
}

func findPopoutChatBySub(sub *sdlSubWindow) *popoutChatWindow {
	if sub == nil {
		return nil
	}
	for _, pc := range popoutChats {
		if pc != nil && pc.sub == sub {
			return pc
		}
	}
	return nil
}

func findPopoutChatByWindowID(wid uint32) *popoutChatWindow {
	if wid == 0 {
		return nil
	}
	for _, pc := range popoutChats {
		if pc != nil && pc.sub != nil && pc.sub.windowID == wid {
			return pc
		}
	}
	return nil
}

func isThreadFocusedInAnyWindow(id model.ID) bool {
	if id == "" {
		return false
	}
	if mainWindowFocused() && selectedPopout() == nil && groups != nil && selected >= 0 && selected < len(groups.rows) && groups.rows[selected].ID == id {
		return true
	}
	for _, pc := range popoutChats {
		if pc != nil && pc.threadID == id && pc.sub != nil && pc.sub.focused && !pc.sub.hidden && !pc.sub.minimized {
			return true
		}
	}
	return false
}

func countOutboxForThread(id model.ID) int {
	if online == nil || id == "" {
		return 0
	}
	n := 0
	for _, item := range online.outbox {
		if item.op.id == id {
			n++
		}
	}
	return n
}

func (pc *popoutChatWindow) atLatest() bool {
	if pc == nil {
		return true
	}
	return !pc.tl.detached && pc.tl.pageOffset == 0 && pc.tl.scrollPixels == 0 && len(pc.tl.cursors) == 0
}

// The PC window manager starts beside the conversation list or the right
// edge of a narrow main window. Apply the offset to the first child too.
func computePopoutChatBounds(workArea rect, mainX, mainY, mainW, prevCount, prevX, prevY int) (x, y, w, h int) {
	w = popoutChatDefaultW
	h = popoutChatDefaultH
	narrow := mainW > 0 && mainW <= 800
	if narrow {
		w, h = popoutChatMinW, popoutChatMinH
	} else if workArea.W > 0 && int(workArea.W) <= 1536 {
		w = popoutChatCompactW
	}
	if workArea.W > 0 {
		w = min(w, int(workArea.W))
	}
	if workArea.H > 0 {
		h = min(h, int(workArea.H))
	}
	if prevCount <= 0 || workArea.W > 0 && workArea.H > 0 && !rectHas(workArea, prevX, prevY) {
		x = mainX + navW + pcConvListW
		if narrow {
			x = mainX + mainW
		}
		y = mainY + popoutCascadeStepY
	} else {
		x = prevX + popoutCascadeStepX
		y = prevY + popoutCascadeStepY
	}
	if workArea.W > 0 && workArea.H > 0 {
		waX, waY, waW, waH := int(workArea.X), int(workArea.Y), int(workArea.W), int(workArea.H)
		if y+h > waY+waH {
			y = waY + popoutCascadeStepY
		}
		if x+w > waX+waW {
			x, y = mainX-w, mainY
		}
		maxX := max(waX, waX+waW-w)
		maxY := max(waY, waY+waH-h)
		if x < waX {
			x = waX
		} else if x > maxX {
			x = maxX
		}
		if y < waY {
			y = waY
		} else if y > maxY {
			y = maxY
		}
	}
	return x, y, w, h
}

func currentMainDisplayWorkAreaAndPos() (workArea rect, mainX, mainY int) {
	workArea = rect{X: 0, Y: 0, W: 1920, H: 1040}
	mainX, mainY = 120, 60
	mw := mainWindowPtr()
	if mw == 0 {
		return workArea, mainX, mainY
	}
	if api.GetWindowPosition != nil {
		var px, py int32
		api.GetWindowPosition(mw, &px, &py)
		mainX = windowToLogicalPx(int(px))
		mainY = windowToLogicalPx(int(py))
	}
	if api.GetDisplayUsableBounds != nil {
		disp := int32(0)
		if api.GetWindowDisplayIndex != nil {
			if idx := api.GetWindowDisplayIndex(mw); idx >= 0 {
				disp = idx
			}
		}
		var b rect
		if api.GetDisplayUsableBounds(disp, &b) == 0 && b.W > 0 && b.H > 0 {
			workArea = rect{
				X: int32(windowToLogicalPx(int(b.X))),
				Y: int32(windowToLogicalPx(int(b.Y))),
				W: int32(windowToLogicalPx(int(b.W))),
				H: int32(windowToLogicalPx(int(b.H))),
			}
		}
	}
	return workArea, mainX, mainY
}

func newPopoutChatWindow(sub *sdlSubWindow, threadID model.ID, slot int, title string, x, y int) *popoutChatWindow {
	return &popoutChatWindow{
		sub:          sub,
		threadID:     threadID,
		slot:         slot,
		title:        title,
		posX:         x,
		posY:         y,
		mouseX:       -1,
		mouseY:       -1,
		lastLocalRev: popoutLocalReloadRev,
		hits: popoutChatHitsState{
			hdrLastSlot: -1,
			hoverX:      -1,
			hoverY:      -1,
			hdrHoverX:   -1,
			hdrHoverY:   -1,
		},
		comp: popoutChatComposerState{
			focus:          "draft",
			menuBoxW:       menuW,
			menuOpenSubIdx: -1,
			quickPop:       quickMsgPopoverState{hoverIdx: -1},
			composerBarPop: composerBarPopState{hoverIdx: -1, hoverHelpIdx: -1},
			quickEmojiPop:  quickEmojiSettingState{hoverIdx: -1},
			composerTray:   composerMediaTrayState{hoverIdx: -1},
		},
	}
}

func openPopoutChatSlot(slot int) *popoutChatWindow {
	if groups == nil || slot < 0 || slot >= len(groups.rows) {
		return nil
	}
	return openPopoutChat(groups.rows[slot].ID)
}

// openPopoutChat opens (or raises if already open) an independent native OS
// pop-out chat window for threadID. Up to 5 concurrent pop-out chat windows
// are allowed (matching Real Zalo PC _maxChild = 5).
func openPopoutChat(threadID model.ID) *popoutChatWindow {
	if threadID == "" || groups == nil {
		return nil
	}
	slot := slotByThreadID(threadID)
	if slot < 0 || slot >= len(groups.rows) || slot >= len(people) || groups.rows[slot].Left || groups.rows[slot].Removed {
		return nil
	}
	if online != nil && !chatAccess(threadID) {
		requireHiddenPIN(directoryMenu, func() { openPopoutChat(threadID) })
		return nil
	}
	if existing := findPopoutChatByThreadID(threadID); existing != nil {
		if existing.sub != nil {
			existing.sub.raise()
		}
		return existing
	}
	if len(popoutChats) >= maxPopoutChatWindows {
		notice("Chỉ mở được tối đa 5 cửa sổ trò chuyện cùng lúc")
		return nil
	}
	if popoutSubWinCreateFn == nil && !multiWindowEnabled() {
		return nil
	}

	workArea, mainX, mainY := currentMainDisplayWorkAreaAndPos()
	prevCount := len(popoutChats)
	prevX, prevY := popoutLastCascadeX, popoutLastCascadeY
	cascadeMainW := popoutCascadeMainW
	if !popoutHasCascadePos || prevCount == 0 {
		prevCount = 0
		cascadeMainW = W
		if activePaintSub != nil && mainHitWidth > 0 {
			cascadeMainW = mainHitWidth
		}
	}
	x, y, w, h := computePopoutChatBounds(workArea, mainX, mainY, cascadeMainW, prevCount, prevX, prevY)

	name := people[slot].name
	winTitle := "Zalo"
	if name != "" {
		winTitle = "Zalo - " + name
	}

	createFn := createSubWindow
	if popoutSubWinCreateFn != nil {
		createFn = popoutSubWinCreateFn
	}
	sub, err := createFn(subWinChat, winTitle, x, y, w, h, min(w, popoutChatMinW), min(h, popoutChatMinH), true, true, mainWindowID())
	if err != nil || sub == nil {
		return nil
	}
	sub.threadID = threadID
	sub.dirty = true

	pc := newPopoutChatWindow(sub, threadID, slot, name, x, y)
	initPopoutChatState(pc)
	takeSelectedComposer(pc)

	popoutChats = append(popoutChats, pc)
	popoutLastCascadeX, popoutLastCascadeY = x, y
	popoutCascadeMainW = cascadeMainW
	popoutHasCascadePos = true
	return pc
}

func initPopoutChatState(pc *popoutChatWindow) {
	if pc == nil || groups == nil || pc.slot < 0 || pc.slot >= len(groups.rows) {
		return
	}
	row := groups.rows[pc.slot]
	pc.tl.lastReceived = row.Received
	pc.tl.lastRecall = row.RecallVersion
	pc.tl.lastOutboxLen = countOutboxForThread(pc.threadID)
	pc.tl.incomingAtBottom = row.Incoming

	if local != nil {
		wasSelected := pc.slot == selected
		withChildChatContext(pc, func() {
			local.loadPage()
			if !wasSelected {
				if d := local.drafts[pc.slot]; d != "" {
					openDraft(d, "")
				}
			}
		})
		return
	}
	pc.initPins()
	if groups.store != nil {
		pc.tl.page, pc.tl.older, _, pc.tl.pageError = readTimelineWindow(groups.store, pc.slot, -1, nil)
		if online != nil && online.archive != nil {
			// The journal can predate a completed phone import, even when
			// all 32 slots are occupied. Reopen from the archive head and
			// keep one overlap row for the surviving RAM boundary.
			limit := inbox.MaxPage
			if len(pc.tl.page) > 0 {
				limit++
			}
			pc.requestArchiveWindowLimit(inbox.Message{}, false, false, limit)
		}
	}
	if online != nil && pc.slot != selected && online.drafts[pc.threadID] != "" {
		withChildChatContext(pc, func() {
			online.openDraft(pc.threadID)
		})
	}
}

// A child chat owns its own paging cursor. A wheel event here cannot
// cancel a request in the main window or change the selected thread there.
func (pc *popoutChatWindow) requestArchiveWindow(edge inbox.Message, newer, pageRequest bool) bool {
	return pc.requestArchiveWindowLimit(edge, newer, pageRequest, inbox.MaxPage)
}

func (pc *popoutChatWindow) requestArchiveWindowLimit(edge inbox.Message, newer, pageRequest bool, limit int) bool {
	if pc == nil || online == nil || online.archive == nil || pc.tl.archiveCh != nil {
		return false
	}
	ch := make(chan popoutArchivePageResult, 1)
	pc.tl.archiveCh = ch
	arch, tid, parent := online.archive, pc.threadID, online.ctx
	if parent == nil {
		parent = context.Background()
	}
	fetch := func() {
		ctx, cancel := context.WithTimeout(parent, 3*time.Second)
		defer cancel()
		msgs, err := documentViewWindowLimit(ctx, arch, tid, edge, newer, limit)
		ch <- popoutArchivePageResult{threadID: tid, edge: edge, pageRequest: pageRequest, newer: newer, msgs: msgs, err: err}
		wakeUI()
	}
	if online.wg != nil {
		online.wg.Go(fetch)
	} else {
		go fetch()
	}
	return true
}

func (pc *popoutChatWindow) applyArchiveWindow(res popoutArchivePageResult) {
	if pc == nil || res.threadID != pc.threadID || groups == nil {
		return
	}
	pc.tl.syncing = false
	if res.pageRequest {
		withChildChatContext(pc, func() {
			groups.extendPage(syncResult{newer: res.newer, history: res.msgs, historyOK: res.err == nil}, res.edge, true)
		})
	} else if res.err == nil && len(res.msgs) > 0 {
		if res.edge.ID == "" {
			pc.tl.history = res.msgs
		} else {
			// The initial archive page was read immediately below this
			// exact row. Keep that overlap even after its RAM link expired.
			pc.tl.history = mergeHistory([]inbox.Message{res.edge}, res.msgs)
		}
		if groups.store != nil {
			if pc.atLatest() {
				pc.readLatestWindow()
			} else {
				// Continue from the frozen page, not a fresh head. Messages
				// arriving after the reader scrolled must not move the anchor.
				withChildChatContext(pc, func() {
					groups.captureScrollAnchor()
					groups.page, groups.older, _, groups.pageError = joinTimelineWindow(groups.store, pc.slot, groups.page, groups.older, false, groups.pageError, groups.history)
					groups.reconcileScrollAnchor()
				})
			}
		}
	}
	if pc.sub != nil {
		pc.sub.dirty = true
	}
}

// flushPopoutChatDraft writes the pop-out chat's unsent draft back into
// online.drafts / archive (or local SQLite) without disturbing Main Window's
// own active draft or selection.
func flushPopoutChatDraft(pc *popoutChatWindow) {
	if pc == nil || pc.threadID == "" || !pc.sameSession() {
		return
	}
	if online != nil {
		withChildChatContext(pc, func() {
			online.saveDraft(pc.threadID, pc.comp.draft)
		})
		if online.archive != nil && !online.saver.blocked {
			if online.saver.pending == nil {
				mainSelID := online.current
				if groups != nil && selected >= 0 && selected < len(groups.rows) {
					mainSelID = groups.rows[selected].ID
				}
				if err := online.archive.savePrefs(online.preferences(mainSelID)); err != nil {
					online.saver.dirty = true
				}
			} else {
				online.saver.dirty = true
			}
		}
		popoutMainDirty = true
		return
	}
	if local != nil && pc.slot >= 0 {
		withChildChatContext(pc, func() {
			local.saveDraft()
		})
		popoutMainDirty = true
	}
}

func flushAllPopoutChatDrafts() {
	for _, pc := range popoutChats {
		flushPopoutChatDraft(pc)
	}
}

// isMediaDockSheet reports whether d hosts shared Main-Renderer media caches
// (Emoji/Sticker/GIF dock, standalone GIF panel, or sticker pack preview).
// Polling and dismissing these sheets MUST stay on the Main Renderer so global
// gifAnims / stickerMedia textures are never created on a secondary renderer.
func isMediaDockSheet(d *deskSheet) bool {
	if d == nil {
		return false
	}
	if d.emojis != nil {
		return true
	}
	if d.panel != nil {
		switch any(d.panel).(type) {
		case *gifPanel, *stickerPackPreviewPanel:
			return true
		}
	}
	return false
}

func closePopoutChat(pc *popoutChatWindow) {
	if pc == nil {
		return
	}
	idx := -1
	for i, cur := range popoutChats {
		if cur == pc {
			idx = i
			break
		}
	}
	if idx < 0 {
		return
	}

	pc.pins.stop()
	pc.search.cancelJump()
	pc.search.panel.reset()
	flushPopoutChatDraft(pc)
	if pc.sameSession() {
		returnSelectedComposer(pc)
	}
	pc.comp.suggestions.cancelLookup()

	if timer := pc.comp.mentionPop.next.timer; timer != nil {
		timer.Stop()
	}
	if pc.comp.hoverTooltip.wakeTim != nil {
		pc.comp.hoverTooltip.wakeTim.Stop()
		pc.comp.hoverTooltip.wakeTim = nil
	}

	sub := pc.sub
	if pc.comp.sheet != nil {
		mediaDock := isMediaDockSheet(pc.comp.sheet)
		dismissFn := func() {
			withChildChatContext(pc, func() {
				dismissSheet()
			})
		}
		if !mediaDock && sub != nil && sub.renderer != 0 && !sub.closing {
			withRenderTarget(sub, dismissFn)
		} else {
			dismissFn()
		}
		pc.comp.sheet = nil
	}

	popoutChats = append(popoutChats[:idx], popoutChats[idx+1:]...)
	if len(popoutChats) == 0 {
		popoutHasCascadePos = false
	}
	pc.sub = nil

	if sub != nil && !sub.closing {
		if popoutSubWinDestroyFn != nil {
			popoutSubWinDestroyFn(sub)
		} else {
			destroySubWindow(sub)
		}
	}
	popoutMainDirty = true
}

func closeAllPopoutChats() {
	for len(popoutChats) > 0 {
		closePopoutChat(popoutChats[len(popoutChats)-1])
	}
}

// withChildChatContext swaps all main-thread chat, timeline, header, hit-test,
// and composer globals to pc for the duration of fn, writing back pc's updated
// state and restoring Main Window's exact state on return (even across panics).
func withChildChatContext(pc *popoutChatWindow, fn func()) {
	if pc == nil || fn == nil {
		return
	}
	if pc.slot < 0 {
		pc.slot = slotByThreadID(pc.threadID)
	}

	prevChildContext := childChatContext
	if prevChildContext == nil {
		captureMainThread = activeComposerThreadID()
		defer func() { captureMainThread = "" }()
	}
	childChatContext = pc
	defer func() { childChatContext = prevChildContext }()
	// Save Main Window shell/selection/overlay state.
	prevSelected := selected
	prevInfoOpen := infoOpen
	prevCompactShowChat := compactShowChat
	prevNavTab := activeNavTab
	prevContactsOnly := contactsOnly
	prevSocial := social
	prevModalTitle := modalTitle
	prevDangerDialog := dangerDialog
	prevModalText := modalText
	prevModalAction := modalAction
	prevModalOffset := modalOffset
	prevCrop := crop
	prevSettings := settings
	prevFilter := filter
	prevConvMore := convMoreMenuOpen
	prevSearchInChat := searchInChat
	prevFindText := findText
	prevFindPreedit := findPreedit
	prevRestoreInfo := wasInfoOpenBeforeSearch
	prevPanel, prevSearchState := inChatPanel, inChatSearchState
	prevSearchQuery, prevSearchThread, prevSearchCard := inChatSearchQuery, inChatSearchThread, inChatSearchCard
	prevPointerX, prevPointerY := pointerX, pointerY
	prevPointerIn := pointerInWindow
	prevUIHover := uiHover
	prevReacted := reacted
	prevToast := toast
	prevToastUntil := toastUntil

	// Save Main Window groupView timeline fields.
	var (
		prevPage             []inbox.Message
		prevHistory          []inbox.Message
		prevBoard            []inbox.Message
		prevPageOffset       int
		prevScrollPixels     int
		prevOlder            int64
		prevCursor           int64
		prevCursors          []int64
		prevDBOffset         int
		prevNoOlder          bool
		prevDetached         bool
		prevSyncing          bool
		prevPageError        error
		prevLastSelected     int
		prevLastReceived     uint64
		prevLastRecall       uint64
		prevIncomingAtBottom uint64
		prevHighlightID      string
		prevHighlightUntil   time.Time
		prevSelection        *messageSelection
	)
	if groups != nil {
		prevPage = groups.page
		prevHistory = groups.history
		prevBoard = groups.board
		prevPageOffset = groups.pageOffset
		prevScrollPixels = groups.scrollPixels
		prevOlder = groups.older
		prevCursor = groups.cursor
		prevCursors = groups.cursors
		prevDBOffset = groups.dbOffset
		prevNoOlder = groups.noOlder
		prevDetached = groups.detached
		prevSyncing = groups.syncing
		prevPageError = groups.pageError
		prevLastSelected = groups.lastSelected
		prevLastReceived = groups.lastReceived
		prevLastRecall = groups.lastRecall
		prevIncomingAtBottom = groups.incomingAtBottom
		prevHighlightID = groups.highlightID
		prevHighlightUntil = groups.highlightUntil
		prevSelection = groups.selection
	}

	// Save Main Window timeline & hit globals.
	prevTimelineState := timelineState
	prevPinOpen := pinOpen
	prevBoardIndex := boardIndex
	prevPinBodyRect := pinBodyRect
	prevPinExpandRect := pinExpandRect
	prevPinMoreRect := pinMoreRect
	prevPinScrimRect := pinScrimRect
	prevPinDropdownRect := pinDropdownRect
	prevPinCollapseRect := pinCollapseRect
	prevPinDropListRect := pinDropListRect
	prevPinBoardFooterRect := pinBoardFooterRect
	prevPinDropRows := pinDropRows
	prevPinDropScroll := pinDropScroll
	prevPinUnreadDot := pinUnreadDot

	prevHits := hits
	prevQuotedHits := quotedHits
	prevReactionHits := reactionHits
	prevQuoteBoxes := timelineQuoteBoxes
	prevQuickActions := timelineQuickActions
	prevQuickReactHits := timelineQuickReactHits
	prevAvatarHits := timelineAvatarHits
	prevSenderHits := timelineSenderHits
	prevTextBoxes := timelineTextBoxes
	prevTextSel := timelineTextSel
	prevReactPopup := timelineReactPopup
	prevPrevReactPopup := timelinePrevReactPopup
	prevDividers := timelineDividers
	prevStatusPills := timelineStatusPills
	prevBubbles := timelineBubbles
	prevPinRect := timelinePinRect
	prevFabRect := timelineFabRect
	prevReplyRect := timelineReplyRect
	prevFriendPhotos := timelineFriendPhotos
	prevUnreadBelow := timelineUnreadBelow
	prevBannerStackRect := timelineBannerStackRect
	prevBannerHits := timelineBannerHits
	prevActiveBanners := activeChatBanners
	prevCardHits := cardHits
	prevCardHitsFrame := cardHitsFrame
	prevHoverX, prevHoverY := timelineHoverX, timelineHoverY
	prevHasHover := timelineHasHover
	prevHoverGraceMsg := timelineHoverGraceMsg
	prevHoverGraceUntil := timelineHoverGraceUntil

	// Save Main Window header hit globals.
	prevHdrPaneX := hdrPaneX
	prevHdrPaneW := hdrPaneW
	prevHdrDrawW := hdrDrawW
	prevHdrDrawInfoOpen := hdrDrawInfoOpen
	prevHdrLastSlot := hdrLastSlot
	prevHdrBackRect := hdrBackRect
	prevHdrAvatarRect := hdrAvatarRect
	prevHdrE2EERect := hdrE2EERect
	prevHdrTitleRect := hdrTitleRect
	prevHdrTitleEditRect := hdrTitleEditRect
	prevHdrMemberRect := hdrMemberRect
	prevHdrLabelRect := hdrLabelRect
	prevHdrActionRects := hdrActionRects
	prevHdrMemberTooltip := hdrMemberTooltip
	prevHdrMemberIsMut := hdrMemberIsMut
	prevHdrLabelTooltip := hdrLabelTooltip
	prevHdrHoverX := hdrHoverX
	prevHdrHoverY := hdrHoverY
	prevHdrHasHover := hdrHasHover
	prevHdrPressedKey := hdrPressedKey

	// Save Main Window composer & child-local overlay globals.
	prevDraft := draft
	prevEditor := editor
	prevFocus := focus
	prevReplyTo := replyTo
	prevLinkPrev := composerLinkPrev
	prevQuoteBodyRect := composerQuoteBodyRect
	prevQuoteCloseRect := composerQuoteCloseRect
	prevUrgencyCloseRect := composerUrgencyCloseRect
	prevLinkCloseRect := composerLinkCloseRect
	prevLockLinks := composerLockLinks
	prevLockHoverKey := composerLockHoverKey
	prevRTFBar := rtfBar
	prevMentionPop := mentionPop
	prevSuggestions := stickerSuggestions
	prevQuickPop := quickPop
	prevComposerBarPop := composerBarPop
	prevQuickEmojiPop := quickEmojiPop
	prevComposerTray := composerTray
	prevDragDropOverlay := dragDropOverlay
	prevCollectingFiles := collectingFiles
	prevDroppedFiles := droppedFiles
	prevSheet := sheet
	prevMenuItems := menuItems
	prevMenuMeta := menuMeta
	prevMenuX := menuX
	prevMenuY := menuY
	prevActiveItem := activeItem
	prevMenuStart := menuStart
	prevMenuBoxW := menuBoxW
	prevMenuFixedH := menuFixedH
	prevMenuFixedForH := menuFixedForH
	prevMenuOpenSubIdx := menuOpenSubIdx
	prevMenuSubStack := menuSubStack
	prevMenuKindTag := menuKindTag
	prevChooser := chooser
	prevHoverTooltip := swapHoverTooltip(pc.comp.hoverTooltip)

	// Install pc's isolated context.
	selected = pc.slot
	infoOpen = false
	compactShowChat = true
	activeNavTab = TabMessages
	contactsOnly = false
	social = nil
	modalTitle, modalText, modalAction, modalOffset = "", "", nil, 0
	dangerDialog = nil
	crop = nil
	settings = false
	filter = false
	convMoreMenuOpen = false
	searchInChat, wasInfoOpenBeforeSearch = pc.search.open, pc.search.restoreInfo
	findText, findPreedit = pc.search.text, pc.search.preedit
	inChatPanel, inChatSearchState = pc.search.panel, pc.search.status
	inChatSearchQuery, inChatSearchThread, inChatSearchCard = pc.search.query, pc.search.thread, pc.search.card
	pointerX, pointerY = pc.mouseX, pc.mouseY
	pointerInWindow = pc.pointerInWindow
	uiHover = pc.hits.uiHover
	reacted = pc.comp.reacted

	if groups != nil {
		groups.page = pc.tl.page
		groups.history = pc.tl.history
		groups.board = pc.tl.board
		groups.pageOffset = pc.tl.pageOffset
		groups.scrollPixels = pc.tl.scrollPixels
		groups.older = pc.tl.older
		groups.cursor = pc.tl.cursor
		groups.cursors = pc.tl.cursors
		groups.dbOffset = pc.tl.dbOffset
		groups.noOlder = pc.tl.noOlder
		groups.detached = pc.tl.detached
		groups.syncing = pc.tl.syncing
		groups.pageError = pc.tl.pageError
		groups.lastSelected = pc.slot
		groups.lastReceived = pc.tl.lastReceived
		groups.lastRecall = pc.tl.lastRecall
		groups.incomingAtBottom = pc.tl.incomingAtBottom
		groups.highlightID = pc.tl.highlightID
		groups.highlightUntil = pc.tl.highlightUntil
		groups.selection = pc.tl.selection
	}

	timelineState = pc.tl.anchor
	pinOpen = pc.tl.pinOpen
	boardIndex = pc.tl.boardIndex
	pinBodyRect = pc.tl.pinBodyRect
	pinExpandRect = pc.tl.pinExpandRect
	pinMoreRect = pc.tl.pinMoreRect
	pinScrimRect = pc.tl.pinScrimRect
	pinDropdownRect = pc.tl.pinDropdownRect
	pinCollapseRect = pc.tl.pinCollapseRect
	pinDropListRect = pc.tl.pinDropListRect
	pinBoardFooterRect = pc.tl.pinBoardFooterRect
	pinDropRows = pc.tl.pinDropRows
	pinDropScroll = pc.tl.pinDropScroll
	pinUnreadDot = pc.tl.pinUnreadDot

	hits = pc.hits.hits
	quotedHits = pc.hits.quotedHits
	reactionHits = pc.hits.reactionHits
	timelineQuoteBoxes = pc.hits.quoteBoxes
	timelineQuickActions = pc.hits.quickActions
	timelineQuickReactHits = pc.hits.quickReactHits
	timelineAvatarHits = pc.hits.avatarHits
	timelineSenderHits = pc.hits.senderHits
	timelineTextBoxes = pc.hits.textBoxes
	timelineTextSel = pc.hits.textSel
	timelineReactPopup = pc.hits.reactPopup
	timelinePrevReactPopup = pc.hits.prevReactPopup
	timelineDividers = pc.hits.dividers
	timelineStatusPills = pc.hits.statusPills
	timelineBubbles = pc.hits.bubbles
	timelinePinRect = pc.hits.pinRect
	timelineFabRect = pc.hits.fabRect
	timelineReplyRect = pc.hits.replyRect
	timelineFriendPhotos = pc.hits.friendPhotos
	timelineUnreadBelow = pc.hits.unreadBelow
	timelineBannerStackRect = pc.hits.bannerStackRect
	timelineBannerHits = pc.hits.bannerHits
	activeChatBanners = pc.hits.activeBanners
	cardHits = pc.hits.cardHits
	cardHitsFrame = pc.hits.cardHitsFrame
	timelineHoverX, timelineHoverY = pc.hits.hoverX, pc.hits.hoverY
	timelineHasHover = pc.hits.hasHover
	timelineHoverGraceMsg = pc.hits.hoverGraceMsg
	timelineHoverGraceUntil = pc.hits.hoverGraceUntil

	hdrPaneX = pc.hits.hdrPaneX
	hdrPaneW = pc.hits.hdrPaneW
	hdrDrawW = pc.hits.hdrDrawW
	hdrDrawInfoOpen = pc.hits.hdrDrawInfoOpen
	hdrLastSlot = pc.hits.hdrLastSlot
	hdrBackRect = pc.hits.hdrBackRect
	hdrAvatarRect = pc.hits.hdrAvatarRect
	hdrE2EERect = pc.hits.hdrE2EERect
	hdrTitleRect = pc.hits.hdrTitleRect
	hdrTitleEditRect = pc.hits.hdrTitleEditRect
	hdrMemberRect = pc.hits.hdrMemberRect
	hdrLabelRect = pc.hits.hdrLabelRect
	hdrActionRects = pc.hits.hdrActionRects
	hdrMemberTooltip = pc.hits.hdrMemberTooltip
	hdrMemberIsMut = pc.hits.hdrMemberIsMut
	hdrLabelTooltip = pc.hits.hdrLabelTooltip
	hdrHoverX = pc.hits.hdrHoverX
	hdrHoverY = pc.hits.hdrHoverY
	hdrHasHover = pc.hits.hdrHasHover
	hdrPressedKey = pc.hits.hdrPressedKey

	draft = pc.comp.draft
	editor = pc.comp.editor
	focus = pc.comp.focus
	replyTo = pc.comp.replyTo
	composerLinkPrev = pc.comp.linkPrev
	composerQuoteBodyRect = pc.comp.quoteBodyRect
	composerQuoteCloseRect = pc.comp.quoteCloseRect
	composerUrgencyCloseRect = pc.comp.urgencyCloseRect
	composerLinkCloseRect = pc.comp.linkCloseRect
	composerLockLinks = pc.comp.lockLinks
	composerLockHoverKey = pc.comp.lockHoverKey
	rtfBar = pc.comp.rtfBar
	mentionPop = pc.comp.mentionPop
	stickerSuggestions = pc.comp.suggestions
	quickPop = pc.comp.quickPop
	composerBarPop = pc.comp.composerBarPop
	quickEmojiPop = pc.comp.quickEmojiPop
	composerTray = pc.comp.composerTray
	dragDropOverlay = pc.comp.dragDropOverlay
	collectingFiles = pc.comp.collectingFiles
	droppedFiles = pc.comp.droppedFiles
	sheet = pc.comp.sheet
	menuItems = pc.comp.menuItems
	menuMeta = pc.comp.menuMeta
	menuX = pc.comp.menuX
	menuY = pc.comp.menuY
	activeItem = pc.comp.activeItem
	menuStart = pc.comp.menuStart
	menuBoxW = pc.comp.menuBoxW
	menuFixedH = pc.comp.menuFixedH
	menuFixedForH = pc.comp.menuFixedForH
	menuOpenSubIdx = pc.comp.menuOpenSubIdx
	menuSubStack = pc.comp.menuSubStack
	menuKindTag = pc.comp.menuKindTag
	chooser = pc.comp.chooser

	defer func() {
		// Write back pc's updated state.
		if req := pc.search.jump; req != nil && !req.notification && (!searchInChat || findText != pc.search.text) {
			pc.search.cancelJump()
		}
		pc.search.open, pc.search.restoreInfo = searchInChat, wasInfoOpenBeforeSearch
		pc.search.text, pc.search.preedit = findText, findPreedit
		pc.search.panel, pc.search.status = inChatPanel, inChatSearchState
		pc.search.query, pc.search.thread, pc.search.card = inChatSearchQuery, inChatSearchThread, inChatSearchCard
		if groups != nil {
			pc.tl.page = groups.page
			pc.tl.history = groups.history
			pc.tl.board = groups.board
			pc.tl.pageOffset = groups.pageOffset
			pc.tl.scrollPixels = groups.scrollPixels
			pc.tl.older = groups.older
			pc.tl.cursor = groups.cursor
			pc.tl.cursors = groups.cursors
			pc.tl.dbOffset = groups.dbOffset
			pc.tl.noOlder = groups.noOlder
			pc.tl.detached = groups.detached
			pc.tl.syncing = groups.syncing
			pc.tl.pageError = groups.pageError
			pc.tl.lastReceived = groups.lastReceived
			pc.tl.lastRecall = groups.lastRecall
			pc.tl.incomingAtBottom = groups.incomingAtBottom
			pc.tl.highlightID = groups.highlightID
			pc.tl.highlightUntil = groups.highlightUntil
			pc.tl.selection = groups.selection
		}

		pc.tl.anchor = timelineState
		pc.tl.pinOpen = pinOpen
		pc.tl.boardIndex = boardIndex
		pc.tl.pinBodyRect = pinBodyRect
		pc.tl.pinExpandRect = pinExpandRect
		pc.tl.pinMoreRect = pinMoreRect
		pc.tl.pinScrimRect = pinScrimRect
		pc.tl.pinDropdownRect = pinDropdownRect
		pc.tl.pinCollapseRect = pinCollapseRect
		pc.tl.pinDropListRect = pinDropListRect
		pc.tl.pinBoardFooterRect = pinBoardFooterRect
		pc.tl.pinDropRows = pinDropRows
		pc.tl.pinDropScroll = pinDropScroll
		pc.tl.pinUnreadDot = pinUnreadDot

		pc.hits.hits = hits
		pc.hits.quotedHits = quotedHits
		pc.hits.reactionHits = reactionHits
		pc.hits.quoteBoxes = timelineQuoteBoxes
		pc.hits.quickActions = timelineQuickActions
		pc.hits.quickReactHits = timelineQuickReactHits
		pc.hits.avatarHits = timelineAvatarHits
		pc.hits.senderHits = timelineSenderHits
		pc.hits.textBoxes = timelineTextBoxes
		pc.hits.textSel = timelineTextSel
		pc.hits.reactPopup = timelineReactPopup
		pc.hits.prevReactPopup = timelinePrevReactPopup
		pc.hits.dividers = timelineDividers
		pc.hits.statusPills = timelineStatusPills
		pc.hits.bubbles = timelineBubbles
		pc.hits.pinRect = timelinePinRect
		pc.hits.fabRect = timelineFabRect
		pc.hits.replyRect = timelineReplyRect
		pc.hits.friendPhotos = timelineFriendPhotos
		pc.hits.unreadBelow = timelineUnreadBelow
		pc.hits.bannerStackRect = timelineBannerStackRect
		pc.hits.bannerHits = timelineBannerHits
		pc.hits.activeBanners = activeChatBanners
		pc.hits.cardHits = cardHits
		pc.hits.cardHitsFrame = cardHitsFrame
		pc.hits.hoverX, pc.hits.hoverY = timelineHoverX, timelineHoverY
		pc.hits.hasHover = timelineHasHover
		pc.hits.hoverGraceMsg = timelineHoverGraceMsg
		pc.hits.hoverGraceUntil = timelineHoverGraceUntil
		pc.hits.uiHover = uiHover

		pc.hits.hdrPaneX = hdrPaneX
		pc.hits.hdrPaneW = hdrPaneW
		pc.hits.hdrDrawW = hdrDrawW
		pc.hits.hdrDrawInfoOpen = hdrDrawInfoOpen
		pc.hits.hdrLastSlot = hdrLastSlot
		pc.hits.hdrBackRect = hdrBackRect
		pc.hits.hdrAvatarRect = hdrAvatarRect
		pc.hits.hdrE2EERect = hdrE2EERect
		pc.hits.hdrTitleRect = hdrTitleRect
		pc.hits.hdrTitleEditRect = hdrTitleEditRect
		pc.hits.hdrMemberRect = hdrMemberRect
		pc.hits.hdrLabelRect = hdrLabelRect
		pc.hits.hdrActionRects = hdrActionRects
		pc.hits.hdrMemberTooltip = hdrMemberTooltip
		pc.hits.hdrMemberIsMut = hdrMemberIsMut
		pc.hits.hdrLabelTooltip = hdrLabelTooltip
		pc.hits.hdrHoverX = hdrHoverX
		pc.hits.hdrHoverY = hdrHoverY
		pc.hits.hdrHasHover = hdrHasHover
		pc.hits.hdrPressedKey = hdrPressedKey

		pc.comp.draft = draft
		pc.comp.editor = editor
		pc.comp.focus = focus
		pc.comp.replyTo = replyTo
		pc.comp.linkPrev = composerLinkPrev
		pc.comp.quoteBodyRect = composerQuoteBodyRect
		pc.comp.quoteCloseRect = composerQuoteCloseRect
		pc.comp.urgencyCloseRect = composerUrgencyCloseRect
		pc.comp.linkCloseRect = composerLinkCloseRect
		pc.comp.lockLinks = composerLockLinks
		pc.comp.lockHoverKey = composerLockHoverKey
		pc.comp.rtfBar = rtfBar
		pc.comp.mentionPop = mentionPop
		pc.comp.suggestions = stickerSuggestions
		pc.comp.quickPop = quickPop
		pc.comp.composerBarPop = composerBarPop
		pc.comp.quickEmojiPop = quickEmojiPop
		pc.comp.composerTray = composerTray
		pc.comp.dragDropOverlay = dragDropOverlay
		pc.comp.collectingFiles = collectingFiles
		pc.comp.droppedFiles = droppedFiles

		// Keep activeCall.screen owned by Main in single-window fallback.
		newCallSheet := activeCall != nil && sheet != nil && sheet == activeCall.screen
		if newCallSheet {
			pc.comp.sheet = nil
		} else {
			pc.comp.sheet = sheet
		}

		pc.comp.menuItems = menuItems
		pc.comp.menuMeta = menuMeta
		pc.comp.menuX = menuX
		pc.comp.menuY = menuY
		pc.comp.activeItem = activeItem
		pc.comp.menuStart = menuStart
		pc.comp.menuBoxW = menuBoxW
		pc.comp.menuFixedH = menuFixedH
		pc.comp.menuFixedForH = menuFixedForH
		pc.comp.menuOpenSubIdx = menuOpenSubIdx
		pc.comp.menuSubStack = menuSubStack
		pc.comp.menuKindTag = menuKindTag
		pc.comp.chooser = chooser
		pc.comp.hoverTooltip = swapHoverTooltip(prevHoverTooltip)
		pc.comp.reacted = reacted

		// Promote any newly created main-window modals (social / confirm / crop / fallback call sheet).
		openedMainOverlay := false
		if social != nil {
			openedMainOverlay = true
		} else {
			social = prevSocial
		}
		if modalTitle != "" {
			openedMainOverlay = true
		} else {
			modalTitle = prevModalTitle
			dangerDialog = prevDangerDialog
			modalText = prevModalText
			modalAction = prevModalAction
			modalOffset = prevModalOffset
		}
		if crop != nil {
			// A virtual-desktop selector already has its own focused window.
			// Raising the main chat here steals keyboard focus from that picker.
			openedMainOverlay = openedMainOverlay || crop.overlay == nil
		} else {
			crop = prevCrop
		}
		if !newCallSheet {
			sheet = prevSheet
		} else {
			openedMainOverlay = true
		}
		if toast != prevToast || toastUntil != prevToastUntil {
			popoutMainDirty = true
		}

		// Restore Main Window globals.
		selected = prevSelected
		infoOpen = prevInfoOpen
		compactShowChat = prevCompactShowChat
		activeNavTab = prevNavTab
		contactsOnly = prevContactsOnly
		settings = prevSettings
		filter = prevFilter
		convMoreMenuOpen = prevConvMore
		searchInChat = prevSearchInChat
		findText = prevFindText
		findPreedit = prevFindPreedit
		wasInfoOpenBeforeSearch = prevRestoreInfo
		inChatPanel, inChatSearchState = prevPanel, prevSearchState
		inChatSearchQuery, inChatSearchThread, inChatSearchCard = prevSearchQuery, prevSearchThread, prevSearchCard
		pointerX, pointerY = prevPointerX, prevPointerY
		pointerInWindow = prevPointerIn
		uiHover = prevUIHover
		reacted = prevReacted

		if groups != nil {
			groups.page = prevPage
			groups.history = prevHistory
			groups.board = prevBoard
			groups.pageOffset = prevPageOffset
			groups.scrollPixels = prevScrollPixels
			groups.older = prevOlder
			groups.cursor = prevCursor
			groups.cursors = prevCursors
			groups.dbOffset = prevDBOffset
			groups.noOlder = prevNoOlder
			groups.detached = prevDetached
			groups.syncing = prevSyncing
			groups.pageError = prevPageError
			groups.lastSelected = prevLastSelected
			groups.lastReceived = prevLastReceived
			groups.lastRecall = prevLastRecall
			groups.incomingAtBottom = prevIncomingAtBottom
			groups.highlightID = prevHighlightID
			groups.highlightUntil = prevHighlightUntil
			groups.selection = prevSelection
		}

		timelineState = prevTimelineState
		pinOpen = prevPinOpen
		boardIndex = prevBoardIndex
		pinBodyRect = prevPinBodyRect
		pinExpandRect = prevPinExpandRect
		pinMoreRect = prevPinMoreRect
		pinScrimRect = prevPinScrimRect
		pinDropdownRect = prevPinDropdownRect
		pinCollapseRect = prevPinCollapseRect
		pinDropListRect = prevPinDropListRect
		pinBoardFooterRect = prevPinBoardFooterRect
		pinDropRows = prevPinDropRows
		pinDropScroll = prevPinDropScroll
		pinUnreadDot = prevPinUnreadDot

		hits = prevHits
		quotedHits = prevQuotedHits
		reactionHits = prevReactionHits
		timelineQuoteBoxes = prevQuoteBoxes
		timelineQuickActions = prevQuickActions
		timelineQuickReactHits = prevQuickReactHits
		timelineAvatarHits = prevAvatarHits
		timelineSenderHits = prevSenderHits
		timelineTextBoxes = prevTextBoxes
		timelineTextSel = prevTextSel
		timelineReactPopup = prevReactPopup
		timelinePrevReactPopup = prevPrevReactPopup
		timelineDividers = prevDividers
		timelineStatusPills = prevStatusPills
		timelineBubbles = prevBubbles
		timelinePinRect = prevPinRect
		timelineFabRect = prevFabRect
		timelineReplyRect = prevReplyRect
		timelineFriendPhotos = prevFriendPhotos
		timelineUnreadBelow = prevUnreadBelow
		timelineBannerStackRect = prevBannerStackRect
		timelineBannerHits = prevBannerHits
		activeChatBanners = prevActiveBanners
		cardHits = prevCardHits
		cardHitsFrame = prevCardHitsFrame
		timelineHoverX, timelineHoverY = prevHoverX, prevHoverY
		timelineHasHover = prevHasHover
		timelineHoverGraceMsg = prevHoverGraceMsg
		timelineHoverGraceUntil = prevHoverGraceUntil

		hdrPaneX = prevHdrPaneX
		hdrPaneW = prevHdrPaneW
		hdrDrawW = prevHdrDrawW
		hdrDrawInfoOpen = prevHdrDrawInfoOpen
		hdrLastSlot = prevHdrLastSlot
		hdrBackRect = prevHdrBackRect
		hdrAvatarRect = prevHdrAvatarRect
		hdrE2EERect = prevHdrE2EERect
		hdrTitleRect = prevHdrTitleRect
		hdrTitleEditRect = prevHdrTitleEditRect
		hdrMemberRect = prevHdrMemberRect
		hdrLabelRect = prevHdrLabelRect
		hdrActionRects = prevHdrActionRects
		hdrMemberTooltip = prevHdrMemberTooltip
		hdrMemberIsMut = prevHdrMemberIsMut
		hdrLabelTooltip = prevHdrLabelTooltip
		hdrHoverX = prevHdrHoverX
		hdrHoverY = prevHdrHoverY
		hdrHasHover = prevHdrHasHover
		hdrPressedKey = prevHdrPressedKey

		draft = prevDraft
		editor = prevEditor
		focus = prevFocus
		replyTo = prevReplyTo
		composerLinkPrev = prevLinkPrev
		composerQuoteBodyRect = prevQuoteBodyRect
		composerQuoteCloseRect = prevQuoteCloseRect
		composerUrgencyCloseRect = prevUrgencyCloseRect
		composerLinkCloseRect = prevLinkCloseRect
		composerLockLinks = prevLockLinks
		composerLockHoverKey = prevLockHoverKey
		rtfBar = prevRTFBar
		mentionPop = prevMentionPop
		stickerSuggestions = prevSuggestions
		quickPop = prevQuickPop
		composerBarPop = prevComposerBarPop
		quickEmojiPop = prevQuickEmojiPop
		composerTray = prevComposerTray
		dragDropOverlay = prevDragDropOverlay
		collectingFiles = prevCollectingFiles
		droppedFiles = prevDroppedFiles
		menuItems = prevMenuItems
		menuMeta = prevMenuMeta
		menuX = prevMenuX
		menuY = prevMenuY
		activeItem = prevActiveItem
		menuStart = prevMenuStart
		menuBoxW = prevMenuBoxW
		menuFixedH = prevMenuFixedH
		menuFixedForH = prevMenuFixedForH
		menuOpenSubIdx = prevMenuOpenSubIdx
		menuSubStack = prevMenuSubStack
		menuKindTag = prevMenuKindTag
		chooser = prevChooser

		if openedMainOverlay && (crop == nil || crop.overlay == nil) {
			popoutMainDirty = true
			if mw := mainWindowPtr(); mw != 0 {
				desktopOS.showFromTray()
				if api.RaiseWindow != nil {
					api.RaiseWindow(mw)
				}
			}
		}
	}()

	fn()
}

func (pc *popoutChatWindow) submit() {
	if pc == nil {
		return
	}
	withChildChatContext(pc, func() {
		submit()
	})
	pc.tl.lastOutboxLen = countOutboxForThread(pc.threadID)
	if pc.sub != nil {
		pc.sub.dirty = true
	}
	popoutMainDirty = true
}

func classifyPopoutTitleBtn(x, y, w int) int {
	if y < 0 || y >= titleH || x < 0 || x >= w {
		return 0
	}
	if x >= w-popoutTitleBtnW {
		return 3 // Close
	}
	if x >= w-2*popoutTitleBtnW {
		return 2 // Max / Restore
	}
	if x >= w-3*popoutTitleBtnW {
		return 1 // Min
	}
	return 0
}

func drawPopoutTitleBar(pc *popoutChatWindow) {
	p := theme
	fill(0, 0, W, titleH, p.titleBar)
	ink := p.fg
	if pc.sub != nil && !pc.sub.focused {
		ink = titlebarUnfocusedInk(p)
	}
	title := "Zalo"
	if pc.title != "" {
		title = pc.title
	}
	btnTotalW := 3 * popoutTitleBtnW
	maxTitleW := max(60, W-2*(btnTotalW+12))
	center(W/2, titleH/2, pcFontFootnote, trim(title, maxTitleW, pcFontFootnote, 1), ink, 1)

	hoverBg := shade(0xc6cad2, 0x38404a)
	minX := W - 3*popoutTitleBtnW
	maxX := W - 2*popoutTitleBtnW
	closeX := W - popoutTitleBtnW

	// 1. Minimize (—)
	if pc.hoverTitleBtn == 1 {
		fill(minX, 0, popoutTitleBtnW, titleH, hoverBg)
	}
	ico("Minus_24_Line", minX+popoutTitleBtnW/2, titleH/2, pcTitleIconSz, ink)

	// 2. Maximize / Restore (□ / ❐)
	maxIcon := "Minimize_24_Line"
	if pc.sub != nil && pc.sub.maximized {
		maxIcon = "Maximize_24_Line"
	}
	if pc.hoverTitleBtn == 2 {
		fill(maxX, 0, popoutTitleBtnW, titleH, hoverBg)
	}
	ico(maxIcon, maxX+popoutTitleBtnW/2, titleH/2, pcTitleIconSz, ink)

	// 3. Close (× — NO padlock button in child chat windows!)
	closeInk := ink
	if pc.hoverTitleBtn == 3 {
		fill(closeX, 0, popoutTitleBtnW, titleH, 0xc31818)
		closeInk = p.onColor
	}
	ico("Close_24_Line", closeX+popoutTitleBtnW/2, titleH/2, pcTitleIconSz, closeInk)
}

func drawPopoutChatSubWindow(sub *sdlSubWindow) {
	pc := findPopoutChatBySub(sub)
	if pc == nil {
		return
	}
	pc.slot = slotByThreadID(pc.threadID)
	if !pc.canDisplay() {
		return
	}
	if name := people[pc.slot].name; name != "" && name != pc.title {
		pc.title = name
		sub.setTitle("Zalo - " + name)
	}

	p := theme
	check(api.SetRenderDrawColor(renderer, uint8(p.bg>>16), uint8(p.bg>>8), uint8(p.bg), 255))
	check(api.RenderClear(renderer))

	withChildChatContext(pc, func() {
		drawPopoutTitleBar(pc)
		chat()
		pc.hits.visibleBottom = H - composerHeight()
		drawDragDropOverlays()
		drawComposerInlinePopovers()
		drawInChatSearchPanel()
		if sheet != nil {
			sheet.draw()
		}
		if len(menuItems) > 0 {
			drawMenuLevel(rootMenuLevel(), true)
			for _, subLv := range menuSubStack {
				drawMenuLevel(subLv, false)
			}
		}
		if toast != "" && time.Now().Before(toastUntil) {
			tw := min(W-30, width(toast, 14, 0)+36)
			box((W-tw)/2, H-92, tw, 38, 19, 0x344050)
			center(W/2, H-73, 14, trim(toast, tw-22, 14, 0), white, 0)
		}
		drawHoverTooltip(time.Now())
		if !sub.maximized {
			strokeBox(0, 0, W, H, 0, p.line)
		}
		if sub.focused {
			syncTextInputRect()
		}
	})
}

func canSendTypingInPopout(pc *popoutChatWindow) bool {
	if pc == nil || pc.sub == nil || online == nil || groups == nil || pc.slot < 0 || pc.slot >= len(groups.rows) {
		return false
	}
	if !personal().Sharing.Typing || connectionDown.Load() || screenLock.open() || selectedBlocked() {
		return false
	}
	if pc.sub.hidden || pc.sub.minimized || !pc.sub.focused {
		return false
	}
	if focus != "draft" || strings.TrimSpace(draft) == "" {
		return false
	}
	r := groups.rows[pc.slot]
	if r.Left || selectedSendLocked() || isCloudOfMeThread(online.c, r.ID) || online.isE2EE(r.ID) {
		return false
	}
	return true
}

func resolvePopoutUIHover(pc *popoutChatWindow, x, y int) uiHoverTarget {
	if x < 0 || y < 0 || x >= W || y >= H || screenLock.open() {
		return uiHoverTarget{}
	}
	if y < titleH {
		if b := classifyPopoutTitleBtn(x, y, W); b > 0 {
			return uiHoverTarget{zone: hoverTitleBtn, id: b}
		}
		return uiHoverTarget{}
	}
	if selectedBlocked() || len(people) == 0 || selected < 0 {
		return uiHoverTarget{}
	}
	chatTop := titleH + headerH
	if y < chatTop {
		if key, _, _ := chatHeaderHover(x, y); key != "" {
			hid := 1
			switch key {
			case "hdr:add":
				hid = 1
			case "hdr:voice":
				hid = 2
			case "hdr:video":
				hid = 3
			case "hdr:search":
				hid = 4
			case "hdr:info":
				hid = 5
			case "hdr:edit":
				hid = 7
			case "hdr:members":
				hid = 8
			case "hdr:label":
				hid = 9
			case "hdr:e2ee":
				hid = 10
			}
			return uiHoverTarget{zone: hoverHeaderBtn, id: hid, msg: key}
		}
		return uiHoverTarget{}
	}
	compH := composerHeight()
	if y >= H-compH {
		if groups.picking() && groups.selection != nil {
			if groups.selection.cancelRect.W > 0 && timelineRectContains(groups.selection.cancelRect, x, y) {
				return uiHoverTarget{zone: hoverTimelineBubble, id: -2, sub: 99}
			}
			for idx, bh := range groups.selection.btnHits {
				if !bh.btn.disabled && timelineRectContains(bh.r, x, y) {
					return uiHoverTarget{zone: hoverTimelineBubble, id: -2, sub: idx + 1}
				}
			}
			return uiHoverTarget{}
		}
		if composerReadOnly() {
			return uiHoverTarget{}
		}
		if y < H-compH+composerToolH {
			for i, btn := range composerToolbarButtons(0, H-compH, W) {
				if btn.rect.right() > W-4 {
					break
				}
				if btn.rect.contains(x, y) {
					return uiHoverTarget{zone: hoverComposerBtn, id: i}
				}
			}
			return uiHoverTarget{}
		}
		emojiR, sendR := composerActionRects(0, W, H)
		if emojiR.contains(x, y) {
			return uiHoverTarget{zone: hoverComposerBtn, id: 10}
		}
		if sendR.contains(x, y) {
			return uiHoverTarget{zone: hoverComposerBtn, id: 11}
		}
		return uiHoverTarget{}
	}
	if groups != nil && !groups.atLatest() && timelineFabRect.W > 0 && timelineRectContains(timelineFabRect, x, y) {
		return uiHoverTarget{zone: hoverTimelineFAB, id: 1}
	}
	if groups != nil && timelineTextSel.showPopper && timelineTextSel.popperRect.W > 0 && timelineRectContains(timelineTextSel.popperRect, x, y) {
		sub := 1
		if timelineTextSel.quoteBtnRect.W > 0 && timelineRectContains(timelineTextSel.quoteBtnRect, x, y) {
			sub = 2
		} else if timelineTextSel.copyBtnRect.W > 0 && timelineRectContains(timelineTextSel.copyBtnRect, x, y) {
			sub = 3
		}
		return uiHoverTarget{zone: hoverTimelineBubble, id: -7, sub: sub, msg: timelineTextSel.msgKey}
	}
	if timelineReactPopup.open && timelineRectContains(timelineReactPopup.bounds, x, y) {
		for idx, eh := range timelineReactPopup.emojiHits {
			if x >= eh.x && x < eh.x+eh.w && y >= eh.y && y < eh.y+eh.h {
				return uiHoverTarget{zone: hoverTimelineBubble, id: -4, sub: idx + 1, msg: timelineReactPopup.msgID}
			}
		}
		return uiHoverTarget{zone: hoverTimelineBubble, id: -4, sub: 0, msg: timelineReactPopup.msgID}
	}
	for k, qa := range timelineQuickActions {
		if x >= qa.x && x < qa.x+qa.w && y >= qa.y && y < qa.y+qa.h {
			return uiHoverTarget{zone: hoverTimelineBubble, id: 0, sub: k + 1, msg: qa.m.ID}
		}
	}
	for k, qr := range timelineQuickReactHits {
		if x >= qr.x && x < qr.x+qr.w && y >= qr.y && y < qr.y+qr.h {
			return uiHoverTarget{zone: hoverTimelineBubble, id: -8, sub: k + 1, msg: qr.m.ID}
		}
	}
	for k, rh := range reactionHits {
		if x >= rh.x && x < rh.x+rh.w && y >= rh.y && y < rh.y+rh.h {
			return uiHoverTarget{zone: hoverTimelineBubble, id: -9, sub: k + 1, msg: rh.m.ID}
		}
	}
	for k, st := range timelineStatusPills {
		if st.state == "seen" && len(st.seenUIDs) > 0 && x >= st.x && x < st.x+st.w && y >= st.y && y < st.y+st.h {
			return uiHoverTarget{zone: hoverTimelineBubble, id: -10, sub: k + 1, msg: st.msgID}
		}
	}
	if sp, ok := timelineLinkSpanAt(x, y); ok {
		return uiHoverTarget{zone: hoverTimelineBubble, id: -11, sub: sp.startByte + 1, msg: sp.linkURL}
	}
	if cardHitsFrame == frame {
		for k := len(cardHits) - 1; k >= 0; k-- {
			sh := cardHits[k]
			if x >= sh.x && x < sh.x+sh.w && y >= sh.y && y < sh.y+sh.h {
				return uiHoverTarget{zone: hoverTimelineBubble, id: -12, sub: k + 1, msg: sh.msg.ID + ":" + sh.action}
			}
		}
	}
	for i, b := range timelineBubbles {
		if b.recalled || b.expired {
			continue
		}
		if timelinePointInBubbleHover(b.msgID, b.x, b.y, b.w, b.h, b.self, W, x, y) {
			return uiHoverTarget{zone: hoverTimelineBubble, id: i, sub: 0, msg: b.msgID}
		}
	}
	return uiHoverTarget{}
}

func handoffPopoutToMain(threadID model.ID, action string) {
	slot := slotByThreadID(threadID)
	if slot < 0 {
		return
	}
	desktopOS.showFromTray()
	if mw := mainWindowPtr(); mw != 0 && api.RaiseWindow != nil {
		api.RaiseWindow(mw)
	}
	if action == "sticker-settings" {
		openSettingsModal(settingsTabUtilities)
		popoutMainDirty = true
		return
	}
	setActiveNavTab(TabMessages)
	choose(slot)
	if isCompactLayout(W) {
		compactShowChat = true
	}
	switch action {
	case "info":
		closeChatSearch()
		wasInfoOpenBeforeSearch = false
		infoOpen = true
	case "members":
		openRightPanelScreen(rpMembers)
	case "mutual":
		openRightPanelScreen(rpMutualGroups)
	}
	popoutMainDirty = true
}

func togglePopoutMaximize(sub *sdlSubWindow) {
	if sub == nil || sub.closing {
		return
	}
	sub.toggleMaximize()
}

func stampPhotoOpenerIfDetached(openerWinID uint32) {
	if openerWinID == 0 || !photoOpen() {
		return
	}
	if ptv := findSubWindowByKind(subWinPhoto); ptv != nil {
		ptv.openerWinID = openerWinID
	}
}

func handlePopoutChatSubEvent(sub *sdlSubWindow, ev [64]byte) bool {
	evType := binary.LittleEndian.Uint32(ev[:4])
	pc := findPopoutChatBySub(sub)
	if pc == nil || !pc.sameSession() {
		if evType == 0x1000 || evType == 0x1001 {
			releaseDropText(&ev)
		}
		return false
	}
	val := func(pos int) int { return int(int32(binary.LittleEndian.Uint32(ev[pos:]))) }

	// SDL may still have queued input for the previous window. Keep key-up
	// and mouse-up for cleanup, and allow a click to activate a visible chat
	// before its focus-gained event arrives.
	keyboardActive := sub.focused && !sub.hidden && !sub.minimized
	switch evType {
	case 0x300, 0x302, 0x303: // key down, IME preedit and text
		endingComposition := evType == 0x302 && ev[12] == 0
		if !keyboardActive && !endingComposition {
			return false
		}
	case 0x400, 0x401, 0x403: // motion, button down and wheel
		if sub.hidden || sub.minimized {
			return false
		}
	}

	switch evType {
	case 0x200: // SDL_WINDOWEVENT
		switch ev[12] {
		case sdlWindowEventHidden, sdlWindowEventMinimized, sdlWindowEventFocusLost,
			sdlWindowEventMaximized, sdlWindowEventRestored:
			pc.dragging = false
			pc.hoverTitleBtn = 0
		}
		switch ev[12] {
		case sdlWindowEventClose:
			closePopoutChat(pc)
			return false
		case sdlWindowEventShown, sdlWindowEventExposed:
			sub.hidden = false
			return true
		case sdlWindowEventHidden:
			sub.hidden = true
			sub.focused = false
			return false
		case sdlWindowEventMinimized:
			sub.minimized = true
			sub.focused = false
			return false
		case sdlWindowEventMaximized:
			sub.maximized = true
			sub.minimized = false
			sub.hidden = false
			pc.comp.menuItems = nil
			pc.comp.menuSubStack = nil
			return true
		case sdlWindowEventRestored:
			sub.minimized = false
			sub.maximized = false
			sub.hidden = false
			pc.comp.menuItems = nil
			pc.comp.menuSubStack = nil
			return true
		case sdlWindowEventResized, sdlWindowEventSizeChanged:
			pc.comp.menuItems = nil
			pc.comp.menuSubStack = nil
			return true
		case sdlWindowEventEnter:
			pc.pointerInWindow = true
			return false
		case sdlWindowEventLeave:
			pc.pointerInWindow = false
			pc.mouseX, pc.mouseY = -1, -1
			pc.hoverTitleBtn = 0
			withRenderTarget(sub, func() {
				withChildChatContext(pc, func() {
					timelineHasHover = false
					timelineHoverX, timelineHoverY = -1, -1
					timelineHoverGraceMsg = ""
					timelineHoverGraceUntil = time.Time{}
					uiHover = uiHoverTarget{}
					clearTooltipHover()
					menuHoverMotion(-1, -1)
					sheetHover(-1, -1)
					composerTrayHover(-1, -1)
					composerLockBarHover(-1, -1)
					composerHeadingHover(-1, -1)
					rtfToolsHover(-1, -1)
					composerInlinePopoverHover(-1, -1)
					setSystemCursor(sdlCursorArrow)
				})
			})
			return true
		case sdlWindowEventFocusGained:
			sub.focused = true
			sub.hidden = false
			sub.minimized = false
			withRenderTarget(sub, func() {
				withChildChatContext(pc, func() {
					if online != nil {
						online.onPresenceForeground(time.Now())
					}
					syncTextInputRect()
				})
			})
			return true
		case sdlWindowEventFocusLost:
			sub.focused = false
			if online != nil {
				online.resetTypingDebounce()
			}
			return true
		}
		return false

	case 0x301: // SDL_KEYUP
		shiftKeyDown = ev[24]&3 != 0
		return false

	case 0x300: // SDL_KEYDOWN
		if online != nil {
			online.notePresenceInteraction(time.Now())
		}
		shiftKeyDown = ev[24]&3 != 0
		code := val(20)
		if code == 1073741912 {
			code = 13
		}
		ctrlMod := ev[24]&0xc0 != 0
		shiftMod := ev[24]&3 != 0
		altMod := ev[25]&3 != 0

		// Ctrl+W or Alt+F4 closes ONLY this pop-out chat window.
		if (ctrlMod && !shiftMod && !altMod && (code == 'w' || code == 'W')) ||
			(altMod && !ctrlMod && code == 1073741885) {
			closePopoutChat(pc)
			return false
		}
		// Ctrl+L engages App Lock globally.
		if ctrlMod && !shiftMod && !altMod && (code == 'l' || code == 'L') {
			openAppLockSetupOrLock()
			popoutMainDirty = true
			return false
		}
		dirty := false
		withRenderTarget(sub, func() {
			withChildChatContext(pc, func() {
				dirty = handlePopoutChatKey(pc, code, ctrlMod, shiftMod, altMod)
				syncTextInputRect()
			})
		})
		return dirty

	case 0x302: // SDL_TEXTEDITING (Vietnamese IME preedit)
		changed := false
		withRenderTarget(sub, func() {
			withChildChatContext(pc, func() {
				if setComposition(sdlCString(ev[12:44]), val(44), val(48)) {
					if keyboardActive {
						syncTextInputRect()
					}
					changed = true
				}
			})
		})
		return changed

	case 0x303: // SDL_TEXTINPUT (Vietnamese IME / UTF-8 input)
		s := sdlCString(ev[12:44])
		if s == "" {
			return false
		}
		withRenderTarget(sub, func() {
			withChildChatContext(pc, func() {
				if sheet == nil && len(menuItems) == 0 && inChatSearchText(s) {
					syncTextInputRect()
					return
				}
				before := draft
				appendInput(s)
				if online != nil {
					if draft != before && canSendTypingInPopout(pc) {
						online.notifyTyping()
					} else if strings.TrimSpace(draft) == "" {
						online.resetTypingDebounce()
						composerTyping.stopForClear()
					}
				} else if strings.TrimSpace(draft) == "" {
					composerTyping.stopForClear()
				}
				syncTextInputRect()
			})
		})
		return true

	case 0x400: // SDL_MOUSEMOTION
		dirty := false
		withRenderTarget(sub, func() {
			mx, my := windowToLogicalPx(val(20)), windowToLogicalPx(val(24))
			pc.mouseX, pc.mouseY = mx, my
			pc.pointerInWindow = true
			leftHeld := val(16)&1 != 0

			if !leftHeld {
				pc.dragging = false
			}
			nextTitleBtn := classifyPopoutTitleBtn(mx, my, W)
			if nextTitleBtn != 0 && rectHas(forwardCaptionOverlap(pc.comp.sheet, sub.w, sub.h), mx, my) {
				nextTitleBtn = 0
			}
			if nextTitleBtn != pc.hoverTitleBtn {
				pc.hoverTitleBtn = nextTitleBtn
				dirty = true
			}
			if pc.dragging && leftHeld && win != 0 && api.GetGlobalMouseState != nil && api.SetWindowPosition != nil {
				var gx, gy int32
				api.GetGlobalMouseState(&gx, &gy)
				api.SetWindowPosition(win, gx-pc.grabX, gy-pc.grabY)
			}

			withChildChatContext(pc, func() {
				pointerX, pointerY = mx, my
				pointerInWindow = true
				if len(menuItems) > 0 {
					if menuHoverMotion(mx, my) {
						dirty = true
					}
					return
				}
				if sheet != nil && sheet.entry.selecting && leftHeld {
					sheet.dragSelection(mx, my)
					syncTextInputRect()
					dirty = true
					return
				}
				if sheet != nil {
					if sheetHover(mx, my) {
						dirty = true
					}
					return
				}
				if inChatSearchCovers(mx, my) {
					timelineHasHover = false
					clearTooltipHover()
					dirty = true
					return
				}
				if editor.selecting && focus == "draft" && leftHeld {
					currentDraft().mouse(mx, my, true, false)
					syncTextInputRect()
					dirty = true
					return
				}
				if !leftHeld && stickerSuggestions.visible && stickerSuggestions.current() && stickerSuggestionRect().contains(mx, my) {
					timelineHasHover = false
					setSystemCursor(sdlCursorHand)
					dirty = stickerSuggestions.tickMotion(stickerMedia.clock())
					return
				}
				if leftHeld {
					if voiceScrubMotion(mx, my) {
						dirty = true
						return
					}
					if groups.picking() && groups.selection.dragMove(mx, my) {
						dirty = true
						return
					}
					if timelineTextMouseMove(mx, my) {
						setSystemCursor(sdlCursorIBeam)
						dirty = true
						return
					}
				}
				timelineHoverX, timelineHoverY, timelineHasHover = mx, my, true
				if dragDropOverlay.active {
					setDragDropOverlay(true, mx, my)
					dirty = true
				}
				setSystemCursor(resolveTimelineCursor(mx, my))
				nextHover := resolvePopoutUIHover(pc, mx, my)
				nowMotion := time.Now()
				if nextHover.zone == hoverHeaderBtn {
					if key, tip, tipRect := chatHeaderHover(mx, my); key != "" && tip != "" {
						setTooltipHover(key, tip, tipRect, nowMotion)
					} else {
						clearTooltipHover()
					}
				} else if nextHover.zone == hoverComposerBtn {
					compH := composerHeight()
					if nextHover.id == 10 {
						emojiR, _ := composerActionRects(0, W, H)
						setTooltipHover("comp:emoji", "Biểu cảm", shellRectToRect(emojiR), nowMotion)
					} else if nextHover.id == 11 {
						_, sendR := composerActionRects(0, W, H)
						if composerShowQuickEmoji() {
							setTooltipHover("comp:quick-emoji", "Gửi nhanh biểu tượng cảm xúc", shellRectToRect(sendR), nowMotion)
						} else if composerCanSend() {
							setTooltipHover("comp:send", "Gửi", shellRectToRect(sendR), nowMotion)
						} else {
							clearTooltipHover()
						}
					} else {
						btns := composerToolbarButtons(0, H-compH, W)
						if nextHover.id >= 0 && nextHover.id < len(btns) {
							setTooltipHover("comp:"+btns[nextHover.id].id, btns[nextHover.id].tip, shellRectToRect(btns[nextHover.id].rect), nowMotion)
						}
					}
				} else if nextHover.zone == hoverTimelineBubble {
					if key, tip, tipRect, ok := timelineReactionTooltipAt(mx, my); ok {
						setTooltipHover(key, tip, tipRect, nowMotion)
					} else if key, tip, tipRect, ok := timelineSeenTooltipAt(mx, my); ok {
						setTooltipHover(key, tip, tipRect, nowMotion)
					} else {
						clearTooltipHover()
					}
				} else {
					clearTooltipHover()
				}
				if popChanged, tipK, tipT, tipR := composerInlinePopoverHover(mx, my); popChanged || tipK != "" {
					if popChanged {
						dirty = true
					}
					if tipK != "" && tipT != "" {
						setTooltipHover(tipK, tipT, shellRectToRect(tipR), nowMotion)
					}
				}
				if hk, htip, hr, hchg := composerHeadingHover(mx, my); hchg || hk != "" {
					if hchg {
						dirty = true
					}
					if hk != "" && htip != "" {
						setTooltipHover(hk, htip, shellRectToRect(hr), nowMotion)
					}
				}
				if rk, rtip, rrRect, rchg := rtfToolsHover(mx, my); rchg || rk != "" {
					if rchg {
						dirty = true
					}
					if rk != "" && rtip != "" {
						setTooltipHover(rk, rtip, shellRectToRect(rrRect), nowMotion)
					}
				}
				if composerTrayHover(mx, my) {
					dirty = true
				}
				if _, lockChg := composerLockBarHover(mx, my); lockChg {
					dirty = true
				}
				if nextHover.zone == hoverTimelineBubble && nextHover.msg != "" && (nextHover.id == -4 || nextHover.id == -8) {
					timelineHoverGraceMsg = nextHover.msg
					timelineHoverGraceUntil = nowMotion.Add(timelineHoverGraceMS * time.Millisecond)
				}
				if online != nil {
					online.notePresenceInteraction(nowMotion)
				}
				if nextHover != uiHover {
					if nextHover.zone == hoverTimelineBubble && nextHover.msg != "" && nextHover.msg != timelineHoverGraceMsg {
						timelineHoverGraceMsg = nextHover.msg
						timelineHoverGraceUntil = nowMotion.Add(timelineHoverGraceMS * time.Millisecond)
					} else if nextHover.zone != hoverTimelineBubble && nextHover.zone != hoverNone {
						timelineHoverGraceMsg = ""
						timelineHoverGraceUntil = time.Time{}
					}
					uiHover = nextHover
					dirty = true
				}
			})
		})
		return dirty

	case 0x401: // SDL_MOUSEBUTTONDOWN
		if online != nil {
			online.notePresenceInteraction(time.Now())
		}
		mx, my := subWindowToLogicalPx(sub, val(20)), subWindowToLogicalPx(sub, val(24))
		if mx < 0 || my < 0 || mx >= sub.w || my >= sub.h {
			return false
		}
		pc.mouseX, pc.mouseY = mx, my
		pc.pointerInWindow = true
		btn := ev[16]
		clicks := max(1, int(ev[18]))
		// A caption action can synchronously change the native window size.
		// Do it before binding the child renderer so its old W/H are never
		// written back over the new geometry by withRenderTarget.
		if my < titleH && !rectHas(forwardCaptionOverlap(pc.comp.sheet, sub.w, sub.h), mx, my) {
			if btn != 1 {
				return false
			}
			pc.dragging = false
			switch classifyPopoutTitleBtn(mx, my, sub.w) {
			case 3:
				closePopoutChat(pc)
				return false
			case 2:
				togglePopoutMaximize(sub)
			case 1:
				pc.hoverTitleBtn = 0
				sub.minimize()
			default:
				if clicks == 2 {
					togglePopoutMaximize(sub)
				} else if !sub.nativeHitTest {
					pc.dragging = true
					pc.grabX, pc.grabY = int32(val(20)), int32(val(24))
				}
			}
			return true
		}
		var handoffMain string
		wasPhotoOpen := photoOpen()
		withRenderTarget(sub, func() {
			withChildChatContext(pc, func() {
				if sheet != nil {
					sheet.entry.selecting = false
				}
				editor.selecting = false

				if btn == 3 {
					if sheetRightClick(mx, my) {
						return
					}
					if inChatSearchRightClick(mx, my) {
						syncTextInputRect()
						return
					}
					if stickerSuggestions.visible && stickerSuggestions.current() && stickerSuggestionRect().contains(mx, my) {
						stickerSuggestionHide()
						return
					}
					if !composerReadOnly() && !groups.picking() && composerShowQuickEmoji() {
						_, sendR := composerActionRects(0, W, H)
						if sendR.contains(mx, my) {
							openQuickEmojiSettingPopover(sendR)
							return
						}
					}
					if timelinePinRightClick(mx, my) {
						syncTextInputRect()
						return
					}
					openContext(mx, my)
					syncTextInputRect()
					return
				}

				if btn != 1 {
					return
				}
				setChatHeaderPressed(mx, my, true)
				sheetOutsideClickPassThrough(mx, my)
				if overlayClick(mx, my) {
					syncTextInputRect()
					return
				}
				if composerInlinePopoverClick(mx, my) {
					syncTextInputRect()
					return
				}
				if stickerSuggestions.visible && stickerSuggestions.current() {
					r := stickerSuggestionRect()
					if r.contains(mx, my) && suggestionSetting(r).contains(mx, my) {
						stickerSuggestionHide()
						handoffMain = "sticker-settings"
						return
					}
					if stickerSuggestionClick(mx, my) {
						syncTextInputRect()
						return
					}
				}

				// Search is local. The shared info and member panels use Main.
				if my >= titleH && my < titleH+headerH {
					btns := hdrActionRects
					if chatHeaderRectsStale(selected) || len(btns) == 0 {
						btns = headerActionButtons(selected, W)
					}
					for _, hb := range btns {
						if !timelineRectContains(hb.rect, mx, my) {
							continue
						}
						if hb.kind == hdrActInfo {
							handoffMain = "info"
							return
						}
						if hb.kind == hdrActSearch {
							toggleChatSearch()
							syncTextInputRect()
							return
						}
					}
					if hdrMemberRect.W > 0 && timelineRectContains(hdrMemberRect, mx, my) {
						if hdrMemberIsMut {
							handoffMain = "mutual"
						} else {
							handoffMain = "members"
						}
						return
					}
					chatHeaderClick(mx, my)
					syncTextInputRect()
					return
				}

				// Timeline & composer body.
				if groups != nil && chatContentClickOpts(mx, my, clicks, currentShiftHeld()) {
					syncTextInputRect()
					return
				}
				if my >= H-composerHeight() && composerReadOnly() {
					composerLockBarClick(mx, my)
					return
				}
				if my >= H-composerInputHeight() && !composerReadOnly() {
					if composerHeadingClick(mx, my) || composerTrayClick(mx, my) || rtfToolsClick(mx, my) {
						syncTextInputRect()
						return
					}
					emojiR, sendR := composerActionRects(0, W, H)
					if emojiR.contains(mx, my) {
						closeAllComposerPopovers()
						emojiPicker(mx, my)
						syncTextInputRect()
						return
					}
					if sendR.contains(mx, my) {
						focus = "draft"
						if composerShowQuickEmoji() {
							if local != nil || online != nil {
								qe := quickEmojiForSelected()
								draft = qe
								submit()
								if draft == qe {
									draft = ""
									editor = draftEditor{}
								}
								popoutMainDirty = true
							} else {
								reacted = !reacted
							}
						} else if composerCanSend() {
							submit()
							popoutMainDirty = true
						}
						syncTextInputRect()
						return
					}
					focus = "draft"
					currentDraft().mouse(mx, my, false, clicks == 2)
					syncTextInputRect()
					return
				}
				if groups != nil && !groups.atLatest() && timelineFabRect.W > 0 && timelineRectContains(timelineFabRect, mx, my) {
					groups.latest()
				}
				syncTextInputRect()
			})
		})

		if photoOpen() && (!wasPhotoOpen || findSubWindowByKind(subWinPhoto) != nil) {
			if gallery >= 0 && viewer == nil {
				_ = currentPhoto()
			}
			stampPhotoOpenerIfDetached(sub.windowID)
		}
		if handoffMain != "" {
			handoffPopoutToMain(pc.threadID, handoffMain)
		}
		return true

	case 0x402: // SDL_MOUSEBUTTONUP
		dirty := false
		withRenderTarget(sub, func() {
			mx, my := windowToLogicalPx(val(20)), windowToLogicalPx(val(24))
			pc.dragging = false
			withChildChatContext(pc, func() {
				setChatHeaderPressed(-1, -1, false)
				if voiceScrubEnd() {
					dirty = true
				}
				if groups.picking() {
					groups.selection.dragEnd()
					dirty = true
				}
				if timelineTextMouseUp(mx, my) {
					dirty = true
				}
				if sheet != nil {
					sheet.entry.selecting = false
				}
				editor.selecting = false
			})
		})
		return dirty

	case 0x403: // SDL_MOUSEWHEEL
		mx, my, dy, pixels := sub.wheel.read(&ev, sub, pc.mouseX, pc.mouseY)
		pc.mouseX, pc.mouseY = mx, my
		if dy == 0 && pixels == 0 {
			return false
		}
		dirty := false
		withRenderTarget(sub, func() {
			withChildChatContext(pc, func() {
				if len(menuItems) > 0 {
					if chooser != nil {
						chooser.start -= dy * 3
						chooser.show()
						dirty = true
					} else if menuWheelScroll(mx, my, dy) {
						dirty = true
					}
					return
				}
				if composerInlinePopoverWheel(mx, my, dy) {
					dirty = true
					return
				}
				if composerTrayWheel(mx, my, dy) {
					dirty = true
					return
				}
				if sheet != nil {
					sheet.scrollBy(-3 * dy)
					dirty = true
					return
				}
				if inChatSearchWheel(mx, my, dy, pixels) {
					dirty = true
					return
				}
				if stickerSuggestionWheel(mx, my, dy) || timelinePinWheel(mx, my, dy) {
					dirty = true
					return
				}
				if my >= H-composerInputHeight() && !composerReadOnly() && !groups.picking() && selected >= 0 {
					if currentDraft().wheelScroll(dy) {
						dirty = true
					}
					return
				}
				if groups != nil && selected >= 0 && my >= titleH+headerH && my < H-composerHeight() {
					groups.scrollWheelPixels(pixels)
					dirty = true
				}
			})
		})
		return dirty

	case 0x1001:
		releaseDropText(&ev)
		return false
	case 0x1002:
		withRenderTarget(sub, func() {
			withChildChatContext(pc, func() {
				collectingFiles = true
				droppedFiles = nil
				setDragDropOverlay(true, pc.mouseX, pc.mouseY)
			})
		})
		return true
	case 0x1000:
		withRenderTarget(sub, func() {
			withChildChatContext(pc, func() {
				dropFile(&ev)
			})
		})
		return true
	case 0x1003:
		withRenderTarget(sub, func() {
			withChildChatContext(pc, func() {
				collectingFiles = false
				files := droppedFiles
				droppedFiles = nil
				dropFilesAt(files, pc.mouseX, pc.mouseY)
			})
		})
		return true
	}
	return false
}

func handlePopoutChatKey(pc *popoutChatWindow, code int, ctrl, shift, alt bool) bool {
	if len(menuItems) > 0 {
		if chooser != nil && chooser.key(code, ctrl) {
			return true
		}
		menuKeyHandle(code, ctrl, shift, alt)
		return true
	}
	if sheet != nil {
		sheet.keyMods(code, ctrl, shift)
		return true
	}
	if ctrl && !alt && (code == 'f' || code == 'F') {
		if !searchInChat {
			startFind()
		} else {
			focus = "find"
			inChatPanel.selectAll = true
		}
		return true
	}
	if inChatSearchKey(code, ctrl, shift, alt) {
		return true
	}
	if code == 27 && timelinePinEsc() {
		return true
	}
	if groups != nil && len(people) > 0 && selected >= 0 && (code == 1073741899 || code == 1073741902) {
		if code == 1073741899 {
			groups.scroll(3)
		} else {
			groups.scroll(-3)
		}
		return true
	}
	if groups != nil && len(people) > 0 && selected >= 0 && ctrl && code == keyEnd && focus != "draft" {
		groups.latest()
		return true
	}
	if groups.picking() {
		switch {
		case code == 27:
			groups.selection = nil
		case ctrl && code == 'a':
			groups.selection.addVisible()
		case ctrl && code == 'c':
			groups.selection.copy()
		case code == 127:
			groups.selection.remove()
		}
		return true
	}
	if composerInlinePopoverKey(code, ctrl, shift) {
		return true
	}
	if !ctrl && !shift && !alt && stickerSuggestionKey(code) {
		return true
	}
	if !composerReadOnly() && !selectedBlocked() && selected >= 0 && len(people) > 0 && ctrl && shift && !alt && (code == 'x' || code == 'X') {
		currentDraft().toggleRTFMode()
		if currentDraft().rtfMode {
			focus = "draft"
		}
		return true
	}
	if !composerReadOnly() && !selectedBlocked() && selected >= 0 && len(people) > 0 && ctrl && !shift && !alt && (code == 'i' || code == 'I') && focus != "draft" {
		focus = "draft"
		return true
	}
	if focus == "draft" && !composerReadOnly() && alt && !ctrl && code == 13 {
		currentDraft().key(13, false, true)
		return true
	}
	if focus == "draft" && !composerReadOnly() && ctrl && groups != nil && selected >= 0 && selected < len(groups.rows) {
		if code == 'm' && !groups.rows[selected].Direct {
			openInlineMentionPopover(selected)
			return true
		}
		if currentDraft().formatShortcut(code, shift, alt) {
			return true
		}
	}
	if focus == "draft" && selected >= 0 && len(people) > 0 && !composerReadOnly() && code == 27 && !currentDraft().composing() && currentDraft().rtfMode {
		currentDraft().exitRTFMode()
		return true
	}
	if focus == "draft" && selected >= 0 && len(people) > 0 && !composerReadOnly() && currentDraft().key(code, ctrl, shift) {
		return true
	}
	if ctrl && (code == 'c' || code == 'C') && timelineSelectedSubstring() != "" {
		if timelineCopySelection() {
			return true
		}
	}
	if code == 27 && timelineSelectedSubstring() != "" {
		clearTimelineTextSelection()
		return true
	}
	if ctrl && !alt && (code == 118 || code == 'V') {
		pasteDraft()
		return true
	}
	if code == 27 && replyTo != nil {
		replyTo = nil
		return true
	}
	switch code {
	case 13:
		submit()
		popoutMainDirty = true
		return true
	case 8:
		if selected >= 0 && len(people) > 0 && !composerReadOnly() {
			currentDraft().key(8, ctrl, shift)
			return true
		}
	}
	return false
}

// tickPopoutChatWindows synchronizes every open Pop-Out Chat window against
// shared inbox.Store, archive, local SQLite, outbox, unread clear, and child
// timers without dirtying unaffected windows.
func tickPopoutChatWindows(now time.Time, mainDirty *bool) {
	pruneClosedPopoutChats()
	if len(popoutChats) == 0 {
		return
	}
	var snapshot [maxPopoutChatWindows]*popoutChatWindow
	n := copy(snapshot[:], popoutChats)
	for i := 0; i < n; i++ {
		pc := snapshot[i]
		if pc == nil || pc.sub == nil {
			continue
		}
		pc.slot = slotByThreadID(pc.threadID)
		if !pc.canDisplay() {
			closePopoutChat(pc)
			continue
		}
		pc.pollPins()
		if pc.search.open && !pc.sub.hidden && !pc.sub.minimized {
			withChildChatContext(pc, func() {
				if tickInChatSearch(now) {
					pc.sub.dirty = true
				}
			})
		}
		if pc.pollSearchJump() {
			pc.sub.dirty = true
		}
		if name := people[pc.slot].name; name != "" && name != pc.title {
			pc.title = name
			pc.sub.setTitle("Zalo - " + name)
			pc.sub.dirty = true
		}

		// Drain async older archive fetch.
		if pc.tl.archiveCh != nil {
			select {
			case res := <-pc.tl.archiveCh:
				pc.tl.archiveCh = nil
				pc.applyArchiveWindow(res)
			default:
			}
		}

		if groups != nil && pc.slot < len(groups.rows) {
			row := groups.rows[pc.slot]
			outboxCnt := countOutboxForThread(pc.threadID)
			localChanged := local != nil && pc.lastLocalRev != popoutLocalReloadRev
			if row.Received != pc.tl.lastReceived || row.RecallVersion != pc.tl.lastRecall || outboxCnt != pc.tl.lastOutboxLen || localChanged {
				received := row.Received > pc.tl.lastReceived
				pc.tl.lastReceived = row.Received
				pc.tl.lastRecall = row.RecallVersion
				pc.tl.lastOutboxLen = outboxCnt
				pc.lastLocalRev = popoutLocalReloadRev
				if local != nil {
					withChildChatContext(pc, func() {
						local.loadPage()
					})
				} else if groups.store != nil {
					if !pc.atLatest() {
						withChildChatContext(pc, func() {
							groups.refreshScrolledWindow(row, received, true)
						})
					}
					if pc.atLatest() {
						pc.readLatestWindow()
						pc.tl.incomingAtBottom = row.Incoming
					}
				}
				pc.sub.dirty = true
			}

			if online == nil && pc.sub.focused && !pc.sub.hidden && !pc.sub.minimized && !screenLock.open() &&
				!pc.search.open && pc.atLatest() && groups.store != nil && row.Unread > 0 && row.LastID != "" {
				groups.store.ClearUnreadUpTo(pc.threadID, row.LastID)
				if mainDirty != nil {
					*mainDirty = true
				}
				pc.sub.dirty = true
			}
		}

		if pc.tl.highlightID != "" && !now.Before(pc.tl.highlightUntil) {
			pc.tl.highlightID = ""
			pc.sub.dirty = true
		}
		if pc.hits.hoverGraceMsg != "" && !pc.hits.hoverGraceUntil.IsZero() && !now.Before(pc.hits.hoverGraceUntil) {
			pc.hits.hoverGraceMsg = ""
			pc.hits.hoverGraceUntil = time.Time{}
			pc.sub.dirty = true
		}
		if pc.comp.sheet != nil {
			mediaDock := isMediaDockSheet(pc.comp.sheet)
			changed := false
			pollSheet := func() {
				withChildChatContext(pc, func() {
					if sheet != nil && sheet.poll() {
						changed = true
					}
				})
			}
			if !mediaDock && pc.sub.renderer != 0 {
				withRenderTarget(pc.sub, pollSheet)
			} else {
				pollSheet()
			}
			if changed {
				if mediaDock {
					bumpMainMediaTexGen()
				}
				pc.sub.dirty = true
			}
		}
		if !pc.sub.hidden && !pc.sub.minimized && pc.sub.focused {
			withChildChatContext(pc, func() {
				if stickerSuggestions.owner != nil {
					withRenderTarget(pc.sub, func() {
						if stickerSuggestionPoll() {
							pc.sub.dirty = true
						}
					})
				}
				if pollComposerPopovers() {
					pc.sub.dirty = true
				}
				if tickTimelineMedia(now) {
					pc.sub.dirty = true
				}
			})
		}
	}
	if popoutMainDirty && mainDirty != nil {
		popoutMainDirty = false
		*mainDirty = true
	}
}

func markAllSubWindowsDirty() {
	markSubWindowsDirty()
}

func popoutChatsAnimating() bool {
	for _, pc := range popoutChats {
		if pc == nil || pc.sub == nil || pc.sub.hidden || pc.sub.minimized || !pc.sub.focused {
			continue
		}
		anim := false
		withChildChatContext(pc, func() {
			anim = timelineMediaAnimating() || mediaDockAnimating()
		})
		if anim {
			return true
		}
	}
	return false
}

func popoutChatNextDeadline(now time.Time) time.Time {
	var dl time.Time
	for _, pc := range popoutChats {
		if pc == nil || pc.sub == nil || pc.sub.hidden || pc.sub.minimized {
			continue
		}
		if pc.tl.highlightID != "" && !pc.tl.highlightUntil.IsZero() {
			dl = earlierDeadline(dl, pc.tl.highlightUntil)
		}
		if pc.search.open && !screenLock.open() {
			dl = earlierDeadline(dl, pc.search.panel.deadline())
		}
		if pc.hits.hoverGraceMsg != "" && !pc.hits.hoverGraceUntil.IsZero() {
			dl = earlierDeadline(dl, pc.hits.hoverGraceUntil)
		}
		if pc.sub.focused && !pc.sub.closing && pc.comp.suggestions.owner != nil {
			if pc.comp.suggestions.pending {
				dl = earlierDeadline(dl, pc.comp.suggestions.due)
			} else if pc.comp.suggestions.visible {
				withRenderTarget(pc.sub, func() {
					withChildChatContext(pc, func() {
						dl = earlierDeadline(dl, stickerSuggestions.motionDeadline())
					})
				})
			}
		}
	}
	_ = now
	return dl
}
