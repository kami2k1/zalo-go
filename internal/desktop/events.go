package desktop

import (
	"bytes"
	"encoding/binary"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/kami2k1/zalo-api/model"
)

type uiHoverZone uint8

const (
	hoverNone uiHoverZone = iota
	hoverTitleBtn
	hoverNavItem
	hoverSearchField
	hoverSearchBtn
	hoverFilterBar
	hoverConvRow
	hoverHeaderBtn
	hoverTimelineBubble
	hoverTimelineFAB
	hoverComposerBtn
	hoverRightPanel
	hoverInactiveChat
)

type uiHoverTarget struct {
	zone uiHoverZone
	id   int
	sub  int
	msg  string
}

var dragging bool
var grabX, grabY int32
var windowFocused = true
var windowHidden bool
var windowMinimized bool
var uiHover uiHoverTarget
var pointerX, pointerY = -1, -1
var pointerInWindow bool
var shiftKeyDown bool

// SDL2 system cursors (SDL_SystemCursor) lazily bound from sdlHandle so
// timeline hover swaps seamlessly between ARROW / IBEAM / HAND with zero
// redundant FFI calls and safe headless fallback.
const (
	sdlCursorArrow int32 = 0
	sdlCursorIBeam int32 = 1
	sdlCursorHand  int32 = 11
)

var (
	cursorBindOnce     sync.Once
	sdlCreateSysCursor func(int32) uintptr
	sdlSetCursor       func(uintptr)
	sdlFreeCursor      func(uintptr)
	sdlGetDefaultCur   func() uintptr
	sdlGetModState     func() uint16
	sysCursors         [12]uintptr
	sysCursorsWin      uintptr
	sysCursorsRenderer uintptr
	sysCursorsDefCur   uintptr
	sysCursorsFrame    int
	activeSystemCursor int32 = -1
)

func bindSystemCursors() {
	if sdlHandle == 0 {
		return
	}
	cursorBindOnce.Do(func() {
		bind := func(fn any, sym string) {
			defer func() { _ = recover() }()
			purego.RegisterLibFunc(fn, sdlHandle, sym)
		}
		bind(&sdlCreateSysCursor, "SDL_CreateSystemCursor")
		bind(&sdlSetCursor, "SDL_SetCursor")
		bind(&sdlFreeCursor, "SDL_FreeCursor")
		bind(&sdlGetDefaultCur, "SDL_GetDefaultCursor")
		bind(&sdlGetModState, "SDL_GetModState")
	})
}

func setSystemCursor(kind int32) {
	if !sdlWindowLive || win == 0 {
		if sysCursorsWin != 0 || sysCursorsRenderer != 0 || sysCursorsDefCur != 0 {
			sysCursors = [12]uintptr{}
			sysCursorsWin = 0
			sysCursorsRenderer = 0
			sysCursorsDefCur = 0
			sysCursorsFrame = 0
		}
		activeSystemCursor = kind
		return
	}
	bindSystemCursors()
	var defCur uintptr
	if sdlGetDefaultCur != nil {
		defCur = sdlGetDefaultCur()
	}
	if win != sysCursorsWin || renderer != sysCursorsRenderer || defCur != sysCursorsDefCur || frame < sysCursorsFrame {
		sysCursors = [12]uintptr{}
		sysCursorsWin = win
		sysCursorsRenderer = renderer
		sysCursorsDefCur = defCur
		sysCursorsFrame = frame
		activeSystemCursor = -1
	} else if frame > sysCursorsFrame {
		sysCursorsFrame = frame
	}
	if kind == activeSystemCursor {
		return
	}
	activeSystemCursor = kind
	if sdlCreateSysCursor == nil || sdlSetCursor == nil || kind < 0 || int(kind) >= len(sysCursors) {
		return
	}
	if sysCursors[kind] == 0 {
		sysCursors[kind] = sdlCreateSysCursor(kind)
	}
	if sysCursors[kind] != 0 {
		sdlSetCursor(sysCursors[kind])
	}
}

func currentShiftHeld() bool {
	if shiftKeyDown {
		return true
	}
	if sdlWindowLive && win != 0 {
		bindSystemCursors()
		if sdlGetModState != nil {
			return sdlGetModState()&0x0003 != 0
		}
	}
	return false
}

func resolveTimelineCursor(x, y int) int32 {
	if x < 0 || y < 0 || x >= W || y >= H || screenLock.open() {
		return sdlCursorArrow
	}
	if networkBannerActive() && networkBannerRetryRect.contains(x, y) {
		return sdlCursorHand
	}
	if emptyListCTARect.W > 0 && emptyListCTARect.contains(x, y) {
		return sdlCursorHand
	}
	if settingsModalOpen() {
		if settingsUI.open {
			for i := len(settingsUI.hits) - 1; i >= 0; i-- {
				if rectHas(settingsUI.hits[i].r, x, y) {
					return sdlCursorHand
				}
			}
		}
		return sdlCursorArrow
	}
	if settings || filter || convMoreMenuOpen || mainPhotoOverlayOpen() || crop != nil ||
		shortcutsModalOpen() || todoModalOpen() || bizOverlayOpen() || anyWave5PopoverOpen() ||
		sheet != nil || social != nil || modalTitle != "" || len(menuItems) > 0 {
		return sdlCursorArrow
	}
	if stickerSuggestions.visible && stickerSuggestions.current() {
		r := stickerSuggestionRect()
		if r.contains(x, y) {
			if suggestionHit(x, y) >= 0 || suggestionSetting(r).contains(x, y) {
				return sdlCursorHand
			}
			return sdlCursorArrow
		}
	}
	if inactiveChatAt(x, y) {
		if inactiveChatGeometry().action(x, y) != 0 {
			return sdlCursorHand
		}
		return sdlCursorArrow
	}
	if welcomeCarouselVisible() {
		if welcomePrevRect.contains(x, y) || welcomeNextRect.contains(x, y) || welcomeCTARect.contains(x, y) {
			return sdlCursorHand
		}
		for _, dr := range welcomeDotRects {
			if dr.contains(x, y) {
				return sdlCursorHand
			}
		}
		return sdlCursorArrow
	}
	if isFullWidthNavTab(currentNavTab()) || selectedBlocked() || len(people) == 0 || selected < 0 {
		return sdlCursorArrow
	}
	cl := chatLeft()
	r := split()
	chatTop := top + networkBannerHeight()
	if x < cl || x >= r || y < chatTop {
		return sdlCursorArrow
	}
	compH := composerHeight()
	if y >= H-compH {
		if groups.picking() && groups.selection != nil {
			if groups.selection.cancelRect.W > 0 && timelineRectContains(groups.selection.cancelRect, x, y) {
				return sdlCursorHand
			}
			for _, bh := range groups.selection.btnHits {
				if !bh.btn.disabled && timelineRectContains(bh.r, x, y) {
					return sdlCursorHand
				}
			}
			return sdlCursorArrow
		}
		if composerReadOnly() {
			for _, h := range composerLockLinks {
				if h.rect.contains(x, y) {
					return sdlCursorHand
				}
			}
			return sdlCursorArrow
		}
		if y < H-compH+composerToolH {
			for _, btn := range composerToolbarButtons(cl, H-compH, r) {
				if btn.rect.contains(x, y) {
					return sdlCursorHand
				}
			}
			return sdlCursorArrow
		}
		if composerQuoteCloseRect.contains(x, y) || composerQuoteBodyRect.contains(x, y) ||
			composerUrgencyCloseRect.contains(x, y) || composerLinkCloseRect.contains(x, y) {
			return sdlCursorHand
		}
		if composerTrayCount() > 0 && composerTray.bounds.contains(x, y) {
			return sdlCursorHand
		}
		for _, h := range rtfBar.hits {
			if !h.disabled && h.rect.contains(x, y) {
				return sdlCursorHand
			}
		}
		emojiR, sendR := composerActionRects(cl, r, H)
		if emojiR.contains(x, y) || (sendR.contains(x, y) && (composerShowQuickEmoji() || composerCanSend())) {
			return sdlCursorHand
		}
		return sdlCursorIBeam
	}
	if groups != nil && !groups.atLatest() && timelineFabRect.W > 0 && timelineRectContains(timelineFabRect, x, y) {
		return sdlCursorHand
	}
	if groups != nil && timelineTextSel.showPopper && timelineTextSel.popperRect.W > 0 && timelineRectContains(timelineTextSel.popperRect, x, y) {
		return sdlCursorHand
	}
	if _, ok := friendPhotoAt(x, y); ok {
		return sdlCursorHand
	}
	if groups != nil && timelineReactPopup.open && timelineRectContains(timelineReactPopup.bounds, x, y) {
		return sdlCursorHand
	}
	for _, qr := range timelineQuickReactHits {
		if x >= qr.x && x < qr.x+qr.w && y >= qr.y && y < qr.y+qr.h {
			return sdlCursorHand
		}
	}
	for _, qa := range timelineQuickActions {
		if x >= qa.x && x < qa.x+qa.w && y >= qa.y && y < qa.y+qa.h {
			return sdlCursorHand
		}
	}
	for _, rh := range reactionHits {
		if x >= rh.x && x < rh.x+rh.w && y >= rh.y && y < rh.y+rh.h {
			return sdlCursorHand
		}
	}
	for _, st := range timelineStatusPills {
		if (st.state == "seen" || st.state == "failed") && x >= st.x && x < st.x+st.w && y >= st.y && y < st.y+st.h {
			return sdlCursorHand
		}
	}
	for _, ah := range timelineAvatarHits {
		if x >= ah.x && x < ah.x+ah.w && y >= ah.y && y < ah.y+ah.h {
			return sdlCursorHand
		}
	}
	for _, sh := range timelineSenderHits {
		if x >= sh.x && x < sh.x+sh.w && y >= sh.y && y < sh.y+sh.h {
			return sdlCursorHand
		}
	}
	for _, qb := range timelineQuoteBoxes {
		if x >= qb.x && x < qb.x+qb.w && y >= qb.y && y < qb.y+qb.h {
			return sdlCursorHand
		}
	}
	if _, overLink := timelineLinkSpanAt(x, y); overLink {
		return sdlCursorHand
	}
	if _, ok := cardHitAt(x, y); ok {
		return sdlCursorHand
	}
	if !groups.picking() {
		if _, _, ok := timelineTextHitAt(x, y); ok {
			return sdlCursorIBeam
		}
	}
	return sdlCursorArrow
}

// sdlCString converts a NUL-terminated UTF-8 C char buffer from an SDL_Event
// (such as SDL_TEXTINPUT or SDL_TEXTEDITING text[32]) into a Go string.
// SDL2 copies only up to the first NUL byte, leaving uninitialized stack bytes
// past the terminator; bytes.TrimRight MUST NEVER be used.
func sdlCString(b []byte) string {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		b = b[:i]
	}
	return string(b)
}

func setPlainComposition(dst *string, text string) bool {
	text = strings.NewReplacer("\r", "", "\n", " ", "\t", " ").Replace(text)
	if !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return false
	}
	if *dst == text {
		return false
	}
	*dst = text
	return true
}

func anyWave5PopoverOpen() bool {
	return userStatusPopoverOpen() || bizToolsPopoverOpen() || zcloudPopoverOpen() || bankCardPopoverOpen()
}

func setComposition(text string, start, length int) bool {
	if crop != nil || mainPhotoOverlayOpen() || modalTitle != "" {
		return false
	}
	if !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return false
	}
	if len(menuItems) > 0 {
		if chooser != nil {
			return chooser.setComposition(text, start, length)
		}
		return false
	}
	if sheet != nil {
		return sheet.setComposition(text, start, length)
	}
	if social != nil {
		return social.setComposition(text, start, length)
	}
	if shortcutsModalOpen() {
		return false
	}
	if settingsModalOpen() {
		return settingsModalSetComposition(text)
	}
	if bizOverlayOpen() {
		return bizModalSetComposition(text)
	}
	if todoModalOpen() {
		return todoModalSetComposition(text)
	}
	if anyWave5PopoverOpen() || mainPhotoOverlayOpen() {
		return false
	}
	switch focus {
	case "search":
		return setPlainComposition(&searchPreedit, text)
	case "find":
		if !searchInChat {
			return false
		}
		return setPlainComposition(&findPreedit, text)
	case "contact-search":
		return contactsWorkspace.setComposition(text, start, length)
	case "rpSearch":
		return rightPanelSetComposition(text)
	}
	if isDockedSidebarNavTab(currentNavTab()) && todoWorkspaceSetComposition(text) {
		return true
	}
	if isFullWidthNavTab(currentNavTab()) {
		return false
	}
	if selectedBlocked() || groups.picking() || composerReadOnly() || quickEmojiSettingOpen() {
		return false
	}
	if text != "" {
		focus = "draft"
	}
	if focus != "draft" && !currentDraft().composing() {
		return false
	}
	return currentDraft().setComposition(text, start, length)
}

func activeTextInputRect() (rect, bool) {
	if screenLock.open() {
		bx, by, iw, _, bh := appLockBarRect()
		return rr(bx+14, by, max(1, iw-28), bh), true
	}
	if modalTitle != "" || mainPhotoOverlayOpen() || crop != nil || quickEmojiSettingOpen() {
		return rect{}, false
	}
	if len(menuItems) > 0 {
		if chooser != nil {
			return rr(menuX+36, menuY+6, max(1, currentMenuWidth()-48), max(16, menuH-12)), true
		}
		return rect{}, false
	}
	if sheet != nil {
		return sheet.textInputRect()
	}
	if social != nil {
		return social.textInputRect()
	}
	if shortcutsModalOpen() {
		return rect{}, false
	}
	if settingsModalOpen() {
		return settingsModalActiveTextRect()
	}
	if bizOverlayOpen() {
		return bizModalActiveTextRect()
	}
	if todoModalOpen() {
		return todoModalActiveTextRect()
	}
	if anyWave5PopoverOpen() || mainPhotoOverlayOpen() {
		return rect{}, false
	}
	if isDockedSidebarNavTab(currentNavTab()) {
		if r, ok := todoWorkspaceActiveTextRect(); ok {
			return r, true
		}
	}
	if !isFullWidthNavTab(currentNavTab()) && (panel() || panelOverlay()) && !selectedBlocked() {
		if r, ok := rightPanelActiveTextRect(); ok {
			return r, true
		}
	}
	switch focus {
	case "search":
		shell := computeShellLayout(W, H, infoOpen)
		sf := shell.SearchField
		textMaxW := max(40, sf.W-38)
		if query != "" {
			textMaxW = max(40, sf.W-58)
		}
		cx := sf.X + 30 + min(textMaxW-4, width(query+searchPreedit, pcFontBody, 0))
		return rr(cx, sf.Y+7, 2, 18), true
	case "find":
		if !searchInChat {
			return rect{}, false
		}
		r, _ := inChatSearchInput()
		if inChatPanel.filters.active == inChatDatePicker {
			if r.W <= 0 {
				return rect{}, false
			}
			return rr(inChatPanel.filters.dates.caretX(), r.cy()-9, 2, 18), true
		}
		_, cx := inChatPanel.editField(inChatPanel.filters.active == inChatSenderPicker).measure(r, findPreedit)
		return rr(cx, r.cy()-9, 2, 18), true
	case "contact-search":
		return contactsWorkspace.textInputRect()
	case "draft":
		if selectedBlocked() || groups.picking() || composerReadOnly() {
			return rect{}, false
		}
		return currentDraft().caretRect(), true
	}
	if contactsWorkspace.searchFocused {
		return contactsWorkspace.textInputRect()
	}
	return rect{}, false
}

func syncTextInputRect() {
	if r, ok := activeTextInputRect(); ok {
		setTextInputRect(r)
	}
}

func shellRectToRect(r shellRect) rect {
	return rr(r.X, r.Y, r.W, r.H)
}

func updateShellHoverTooltip(target uiHoverTarget, shell shellLayout, x, y int, now time.Time) {
	switch target.zone {
	case hoverTitleBtn:
		if target.id == 0 {
			tip := "Thiết lập mã khóa ứng dụng"
			if screenLock.enabled() {
				tip = "Khóa màn hình Zalo"
			}
			setTooltipHover("title:lock", tip, shellRectToRect(shell.LockBtn), now)
			return
		}
	case hoverNavItem:
		switch target.id {
		case 0:
			name := strings.TrimSpace(profileName)
			if name == "" {
				if live {
					name = "Tài khoản"
				} else {
					name = "Trúc Nguyễn"
				}
			}
			setTooltipHover("nav:self", name, shellRectToRect(shell.SelfAvatar), now)
			return
		case 1:
			setTooltipHover("nav:msg", "Tin nhắn", shellRectToRect(shell.NavMessages), now)
			return
		case 2:
			setTooltipHover("nav:contacts", "Danh bạ", shellRectToRect(shell.NavContacts), now)
			return
		case 3:
			setTooltipHover("nav:todo", "To-Do", shellRectToRect(shell.NavTodo), now)
			return
		case 5:
			setTooltipHover("nav:zcloud", "Zalo Cloud", shellRectToRect(shell.NavZCloud), now)
			return
		case 6:
			setTooltipHover("nav:cloud", myDocumentsDisplayName(), shellRectToRect(shell.NavCloud), now)
			return
		case 7:
			setTooltipHover("nav:screenshot", "Chụp màn hình KHÔNG kèm cửa sổ Zalo", shellRectToRect(shell.NavScreenshot), now)
			return
		case 8:
			setTooltipHover("nav:tools", "Công cụ", shellRectToRect(shell.NavTools), now)
			return
		case 9:
			setTooltipHover("nav:settings", "Cài đặt", shellRectToRect(shell.NavSettings), now)
			return
		case 10:
			setTooltipHover("nav:overflow", "Thêm", shellRectToRect(shell.NavOverflow), now)
			return
		}
	case hoverSearchBtn:
		switch target.id {
		case 2:
			setTooltipHover("search:add", "Thêm bạn", shellRectToRect(shell.AddFriendBtn), now)
			return
		case 3:
			setTooltipHover("search:group", "Tạo nhóm chat", shellRectToRect(shell.CreateGroupBtn), now)
			return
		}
	case hoverHeaderBtn:
		if key, tip, tipRect := chatHeaderHover(x, y); key != "" && tip != "" {
			setTooltipHover(key, tip, tipRect, now)
			return
		}
	case hoverComposerBtn:
		cl := chatLeft()
		r := split()
		compH := composerHeight()
		if target.id == 10 {
			emojiR, _ := composerActionRects(cl, r, H)
			setTooltipHover("comp:emoji", "Biểu cảm", shellRectToRect(emojiR), now)
			return
		}
		if target.id == 11 {
			_, sendR := composerActionRects(cl, r, H)
			if composerShowQuickEmoji() {
				setTooltipHover("comp:quick-emoji", "Gửi nhanh biểu tượng cảm xúc", shellRectToRect(sendR), now)
				return
			}
			if composerCanSend() {
				setTooltipHover("comp:send", "Gửi", shellRectToRect(sendR), now)
				return
			}
		}
		btns := composerToolbarButtons(cl, H-compH, r)
		if target.id >= 0 && target.id < len(btns) {
			b := btns[target.id]
			setTooltipHover("comp:"+b.id, b.tip, shellRectToRect(b.rect), now)
			return
		}
	case hoverTimelineBubble:
		if key, tip, tipRect, ok := timelineReactionTooltipAt(x, y); ok {
			setTooltipHover(key, tip, tipRect, now)
			return
		}
		if key, tip, tipRect, ok := timelineSeenTooltipAt(x, y); ok {
			setTooltipHover(key, tip, tipRect, now)
			return
		}
	}
	clearTooltipHover()
}

func convRowMoreHit(x, y int) (int, bool) {
	if currentNavTab() != TabMessages || globalSearch.active {
		return -1, false
	}
	if isCompactLayout(W) && compactShowChat {
		return -1, false
	}
	paneR := convPaneRight()
	convY := convListTopY()
	if x < navW || x >= paneR || y < convY || y >= H {
		return -1, false
	}
	a := visibleRows()
	visIdx := (y - convY + offset) / rowH
	if visIdx < 0 || visIdx >= len(a) {
		return -1, false
	}
	ry := convY + visIdx*rowH - offset
	if x >= paneR-36 && x <= paneR-12 && y >= ry+13 && y <= ry+37 {
		return a[visIdx], true
	}
	return a[visIdx], false
}

func resolveUIHover(x, y int) uiHoverTarget {
	if x < 0 || y < 0 || x >= W || y >= H {
		return uiHoverTarget{}
	}
	if settings || filter || convMoreMenuOpen || mainPhotoOverlayOpen() || crop != nil || screenLock.open() ||
		settingsModalOpen() || shortcutsModalOpen() || todoModalOpen() || bizOverlayOpen() ||
		userStatusPopoverOpen() || bizToolsPopoverOpen() || bankCardPopoverOpen() || zcloudPopoverOpen() {
		return uiHoverTarget{}
	}
	shell := computeShellLayout(W, H, infoOpen)
	if y < titleH && x >= navW {
		if rectHas(forwardCaptionOverlap(sheet, W, H), x, y) {
			return uiHoverTarget{}
		}
		switch {
		case shell.CloseBtn.contains(x, y):
			return uiHoverTarget{zone: hoverTitleBtn, id: 3}
		case shell.MaxBtn.contains(x, y):
			return uiHoverTarget{zone: hoverTitleBtn, id: 2}
		case shell.MinBtn.contains(x, y):
			return uiHoverTarget{zone: hoverTitleBtn, id: 1}
		case !screenLock.open() && shell.LockBtn.contains(x, y):
			return uiHoverTarget{zone: hoverTitleBtn, id: 0}
		}
		return uiHoverTarget{}
	}
	if x < navW {
		inNav := func(r shellRect) bool { return r.H > 0 && y >= r.Y-4 && y < r.Y+r.H+4 }
		switch {
		case inNav(shell.NavSettings):
			return uiHoverTarget{zone: hoverNavItem, id: 9}
		case inNav(shell.NavTools):
			return uiHoverTarget{zone: hoverNavItem, id: 8}
		case inNav(shell.NavScreenshot):
			return uiHoverTarget{zone: hoverNavItem, id: 7}
		case inNav(shell.NavCloud):
			return uiHoverTarget{zone: hoverNavItem, id: 6}
		case inNav(shell.NavZCloud):
			return uiHoverTarget{zone: hoverNavItem, id: 5}
		case inNav(shell.NavOverflow):
			return uiHoverTarget{zone: hoverNavItem, id: 10}
		case inNav(shell.SelfAvatar) || y < shell.NavMessages.Y-4:
			return uiHoverTarget{zone: hoverNavItem, id: 0}
		case inNav(shell.NavMessages):
			return uiHoverTarget{zone: hoverNavItem, id: 1}
		case inNav(shell.NavContacts):
			return uiHoverTarget{zone: hoverNavItem, id: 2}
		case inNav(shell.NavTodo):
			return uiHoverTarget{zone: hoverNavItem, id: 3}
		}
		return uiHoverTarget{}
	}
	bodyTop := mainContentTopY()
	listTop := listY + networkBannerHeight()
	chatTop := top + networkBannerHeight()
	if y < bodyTop {
		return uiHoverTarget{}
	}
	curTab := currentNavTab()
	if curTab == TabContacts {
		if x < navEnd && y < bodyTop+searchH {
			if query != "" && shell.SearchClearBtn.contains(x, y) {
				return uiHoverTarget{zone: hoverSearchBtn, id: 1}
			}
			if searchActive() {
				if shell.CloseSearchBtn.contains(x, y) {
					return uiHoverTarget{zone: hoverSearchBtn, id: 4}
				}
			} else {
				if shell.AddFriendBtn.contains(x, y) {
					return uiHoverTarget{zone: hoverSearchBtn, id: 2}
				}
				if shell.CreateGroupBtn.contains(x, y) {
					return uiHoverTarget{zone: hoverSearchBtn, id: 3}
				}
			}
			if shell.SearchField.contains(x, y) {
				return uiHoverTarget{zone: hoverSearchField}
			}
		}
		return uiHoverTarget{}
	}
	if isFullWidthNavTab(curTab) {
		return uiHoverTarget{}
	}
	paneVisible := !isCompactLayout(W) || !compactShowChat
	chatVisible := !isCompactLayout(W) || compactShowChat
	paneR := shell.ConvPane.right()
	if isDockedSidebarNavTab(curTab) && paneVisible && x < paneR {
		return uiHoverTarget{}
	}
	if paneVisible && x < paneR {
		switch {
		case y < bodyTop+searchH:
			if query != "" && shell.SearchClearBtn.contains(x, y) {
				return uiHoverTarget{zone: hoverSearchBtn, id: 1}
			}
			if searchActive() {
				if shell.CloseSearchBtn.contains(x, y) {
					return uiHoverTarget{zone: hoverSearchBtn, id: 4}
				}
			} else {
				if shell.AddFriendBtn.contains(x, y) {
					return uiHoverTarget{zone: hoverSearchBtn, id: 2}
				}
				if shell.CreateGroupBtn.contains(x, y) {
					return uiHoverTarget{zone: hoverSearchBtn, id: 3}
				}
			}
			if shell.SearchField.contains(x, y) {
				return uiHoverTarget{zone: hoverSearchField}
			}
			return uiHoverTarget{}
		case globalSearch.active || contactsOnly:
			return uiHoverTarget{}
		case y < listTop:
			switch {
			case shell.PriorityTab.contains(x, y):
				return uiHoverTarget{zone: hoverFilterBar, id: 1}
			case shell.OtherTab.contains(x, y):
				return uiHoverTarget{zone: hoverFilterBar, id: 2}
			case shell.LabelFilterClearBtn.H > 0 && shell.LabelFilterClearBtn.contains(x, y):
				return uiHoverTarget{zone: hoverFilterBar, id: 6}
			case shell.LabelFilterBtn.contains(x, y):
				return uiHoverTarget{zone: hoverFilterBar, id: 4}
			case shell.MoreFilterBtn.contains(x, y):
				return uiHoverTarget{zone: hoverFilterBar, id: 5}
			}
			return uiHoverTarget{}
		default:
			if r, overMore := convRowMoreHit(x, y); r >= 0 {
				sub := 0
				if overMore {
					sub = 1
				}
				return uiHoverTarget{zone: hoverConvRow, id: r, sub: sub}
			}
		}
		return uiHoverTarget{}
	}
	if inactiveChatAt(x, y) {
		return uiHoverTarget{zone: hoverInactiveChat, id: inactiveChatGeometry().action(x, y)}
	}
	if !chatVisible || selectedBlocked() || len(people) == 0 || selected < 0 {
		return uiHoverTarget{}
	}
	if (panel() || panelOverlay()) && x >= detailsLeft() && y >= bodyTop {
		if panelOverlay() && y < chatTop && x >= W-48 {
			return uiHoverTarget{zone: hoverRightPanel, id: 99}
		}
		return uiHoverTarget{zone: hoverRightPanel, id: 1}
	}
	cl := chatLeft()
	r := split()
	if x < cl || x >= r {
		return uiHoverTarget{}
	}
	if y >= bodyTop && y < chatTop {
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
			case "hdr:back":
				hid = 6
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
			for i, btn := range composerToolbarButtons(cl, H-compH, r) {
				if btn.rect.right() > r-4 {
					break
				}
				if btn.rect.contains(x, y) {
					return uiHoverTarget{zone: hoverComposerBtn, id: i}
				}
			}
			return uiHoverTarget{}
		}
		emojiR, sendR := composerActionRects(cl, r, H)
		if sendR.contains(x, y) {
			return uiHoverTarget{zone: hoverComposerBtn, id: 11}
		}
		if emojiR.contains(x, y) {
			return uiHoverTarget{zone: hoverComposerBtn, id: 10}
		}
		return uiHoverTarget{}
	}
	if groups != nil && !groups.atLatest() && timelineFabRect.W > 0 && timelineRectContains(timelineFabRect, x, y) {
		return uiHoverTarget{zone: hoverTimelineFAB, id: 1}
	}
	if pinOpen && groups != nil && len(groups.board) > 0 {
		if pinCollapseRect.W > 0 && timelineRectContains(pinCollapseRect, x, y) {
			return uiHoverTarget{zone: hoverTimelineBubble, id: -6, sub: 1}
		}
		if pinBoardFooterRect.W > 0 && timelineRectContains(pinBoardFooterRect, x, y) {
			return uiHoverTarget{zone: hoverTimelineBubble, id: -6, sub: 2}
		}
		for idx, pr := range pinDropRows {
			if timelineRectContains(pr.moreRect, x, y) {
				return uiHoverTarget{zone: hoverTimelineBubble, id: -6, sub: 1000 + idx}
			}
			if timelineRectContains(pr.rowRect, x, y) {
				return uiHoverTarget{zone: hoverTimelineBubble, id: -6, sub: 100 + idx}
			}
		}
		return uiHoverTarget{}
	}
	if groups != nil && timelineBannerStackRect.W > 0 && timelineRectContains(timelineBannerStackRect, x, y) {
		if pinMoreRect.W > 0 && timelineRectContains(pinMoreRect, x, y) {
			return uiHoverTarget{zone: hoverTimelineBubble, id: -5, sub: 1}
		}
		if pinExpandRect.W > 0 && timelineRectContains(pinExpandRect, x, y) {
			return uiHoverTarget{zone: hoverTimelineBubble, id: -5, sub: 2}
		}
		for idx, bh := range timelineBannerHits {
			if bh.r.W > 0 && timelineRectContains(bh.r, x, y) {
				return uiHoverTarget{zone: hoverTimelineBubble, id: -5, sub: 10 + idx}
			}
		}
		return uiHoverTarget{}
	}
	if groups.picking() {
		for i, b := range timelineBubbles {
			if !b.recalled && !b.expired && y >= b.y-4 && y < b.y+b.h+4 {
				return uiHoverTarget{zone: hoverTimelineBubble, id: -3, sub: i + 1, msg: b.msgID}
			}
		}
		return uiHoverTarget{}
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
		if timelinePointInBubbleHover(b.msgID, b.x, b.y, b.w, b.h, b.self, r, x, y) {
			return uiHoverTarget{zone: hoverTimelineBubble, id: i, sub: 0, msg: b.msgID}
		}
	}
	return uiHoverTarget{}
}

func mainChatExposed() bool {
	// The search toolbar and mini results can cover the unread head. Wait
	// for a fresh unobscured presentation before acknowledging it.
	if searchInChat || selectedPopout() != nil || !windowHasInputFocus() {
		return false
	}
	if dragDropOverlay.active || pinOpen && groups != nil && len(groups.board) > 0 || anyComposerInlinePopoverOpen() {
		return false
	}
	if screenLock.open() || selectedBlocked() || isFullWidthNavTab(currentNavTab()) || isCompactLayout(W) && !compactShowChat {
		return false
	}
	if sheet != nil || modalTitle != "" || social != nil || mainPhotoOverlayOpen() || panelOverlay() || crop != nil || len(menuItems) > 0 || filter || convMoreMenuOpen || settings ||
		settingsModalOpen() || shortcutsModalOpen() || todoModalOpen() || bizOverlayOpen() ||
		userStatusPopoverOpen() || bizToolsPopoverOpen() || bankCardPopoverOpen() || zcloudPopoverOpen() {
		return false
	}
	return true
}

func windowActiveForSeen() bool {
	if !mainChatExposed() {
		return false
	}
	if online != nil && groups != nil && selected >= 0 && selected < len(groups.rows) {
		id := groups.rows[selected].ID
		if isCloudOfMeThread(online.c, id) || online.isE2EE(id) {
			return false
		}
	}
	return true
}

func canSendTyping() bool {
	if online == nil || groups == nil || selected < 0 || selected >= len(groups.rows) {
		return false
	}
	if selectedPopout() != nil || !personal().Sharing.Typing || connectionDown.Load() || screenLock.open() || selectedBlocked() {
		return false
	}
	if windowHidden || windowMinimized || !windowFocused {
		return false
	}
	if focus != "draft" || strings.TrimSpace(draft) == "" {
		return false
	}
	r := groups.rows[selected]
	if r.Left || selectedSendLocked() || r.ID != online.current || isCloudOfMeThread(online.c, r.ID) || online.isE2EE(r.ID) {
		return false
	}
	return true
}

func toggle() {
	if theme == day {
		theme = night
	} else {
		theme = day
	}
}
func maximize() {
	isMax := windowMaximized
	if !sdlWindowLive && win != 0 && api.GetWindowFlags != nil {
		isMax = api.GetWindowFlags(win)&sdlWindowFlagMaximized != 0
	}
	if isMax {
		api.RestoreWindow(win)
	} else {
		api.MaximizeWindow(win)
	}
}
func rowAt(x, y int) int {
	if currentNavTab() != TabMessages || globalSearch.active {
		return -1
	}
	if isCompactLayout(W) && compactShowChat {
		return -1
	}
	convY := convListTopY()
	if x < navW || x >= convPaneRight() || y < convY || y >= H {
		return -1
	}
	a := visibleRows()
	n := (y - convY + offset) / rowH
	if n < 0 || n >= len(a) {
		return -1
	}
	return a[n]
}
func choose(i int) {
	if i < 0 || i >= len(people) || groups != nil && i < len(groups.rows) && groups.rows[i].Left {
		return
	}
	if online != nil && groups != nil && i < len(groups.rows) && !chatAccess(groups.rows[i].ID) {
		requireHiddenPIN(directoryMenu, func() { choose(i) })
		return
	}
	if local != nil {
		local.saveDraft()
	}
	if online != nil {
		if groups != nil && selected >= 0 && selected < len(groups.rows) {
			online.cancelSearch()
			online.saveDraft(groups.rows[selected].ID, draft)
			online.resetTypingDebounce()
		}
		online.restore = ""
		online.passiveRestore = ""
	}
	composerTyping.stopForSwitch()
	closeAllComposerPopovers()
	stickerSuggestionHide()
	clearComposerTray()
	resetComposerLinkPreview()
	dragDropOverlay = dragDropOverlayState{}
	replyTo = nil
	searchInChat = false
	wasInfoOpenBeforeSearch = false
	findText = ""
	findPreedit = ""
	resetInChatSearchState()
	searchPreedit = ""
	uiHover = uiHoverTarget{}
	clearTimelineTextSelection()
	timelineReactPopup = timelineReactPopupState{}
	timelineHoverGraceMsg = ""
	timelineHoverGraceUntil = time.Time{}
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
	if groups != nil {
		if i < len(groups.rows) && groups.rows[i].Unread > 0 {
			captureThreadUnreadBoundary(groups.rows[i].ID, groups.rows[i].Unread)
		} else {
			captureThreadUnreadBoundary("", 0)
		}
		groups.selection = nil
		groups.highlightID = ""
		groups.resetScroll()
		groups.history = nil
		groups.noOlder = false
		groups.board = nil
	}
	editor = draftEditor{}
	selected = i
	resetRightPanel()
	people[i].pending = false
	draft = ""
	reacted = false
	focus = ""
	if local != nil {
		local.selectThread(i)
		return
	}
	if online != nil && groups != nil && i < len(groups.rows) {
		online.openDraft(groups.rows[i].ID)
		online.schedule(groups.rows[i].ID)
	}
	if groups != nil {
		groups.pageOffset = 0
		groups.scrollPixels = 0
		groups.lastSelected = -1
		if groups.store != nil {
			if online == nil {
				groups.store.Select(i)
			} else {
				// Refresh the page even if the store revision hasn't changed.
				// Only mark it read after a focused window has presented it.
				groups.store.Select(-1)
				groups.summary = ""
			}
			groups.refresh()
		}
	}
}
func submit() {
	stickerSuggestionHide()
	if len(people) == 0 || selected < 0 || selectedBlocked() || composerReadOnly() {
		return
	}
	hasText := strings.TrimSpace(draft) != ""
	hasMedia := composerTrayCount() > 0
	if groups.picking() || (!hasText && !hasMedia) {
		return
	}
	closeAllComposerPopovers()
	if hasMedia {
		if !sendComposerStagedMedia() || composerTrayCount() > 0 || !hasText {
			return
		}
	}
	if online != nil && online.lookupReply != nil {
		notice("Đang khôi phục tin trả lời")
		return
	}
	if !validReply() {
		replyTo = nil
		notice("Tin gốc không còn khả dụng. Kiểm tra bản nháp trước khi gửi.")
		return
	}
	defer func() {
		if draft == "" {
			rtfMode := editor.rtfMode
			editor = draftEditor{rtfMode: rtfMode}
			resetComposerLinkPreview()
		}
	}()
	if local != nil {
		quote := ""
		if replyTo != nil {
			quote = replyTo.Text
		}
		if !local.post(selected, draft, quote, -1) {
			notice("Không thể lưu tin nhắn")
		}
		return
	}
	if live {
		if online == nil || groups == nil || selected < 0 || selected >= len(groups.rows) {
			return
		}
		r := groups.rows[selected]
		op := operation{action: "send", id: r.ID, direct: r.Direct, text: draft, richText: currentDraft().richText}
		if replyTo != nil && len(op.styles) > 0 {
			notice("Bỏ định dạng hoặc hủy trả lời trước khi gửi")
			return
		}
		if r.Direct {
			op.mentions = nil
		}
		if replyTo != nil {
			op.m = *replyTo
		}
		if online.submit(op) {
			replyTo = nil
			draft = ""
			online.storeDraft(r.ID, "", "")
			online.resetTypingDebounce()
			composerTyping.stopForSend(r.ID)
			groups.latest()
		}
		return
	}
	if selected >= 0 && strings.TrimSpace(draft) != "" {
		sent[selected] = draft
		draft = ""
	}
}
func click(x, y int, double bool) bool {
	clicks := 1
	if double {
		clicks = 2
	}
	return clickOpts(x, y, clicks, currentShiftHeld())
}

func clickOpts(x, y, clicks int, shift bool) bool {
	double := clicks == 2
	if floatingCallClick(x, y) {
		return true
	}
	if crop != nil {
		crop.click(x, y)
		return true
	}
	if mainPhotoOverlayOpen() {
		if v := currentPhoto(); v != nil {
			v.click(x, y, double)
		}
		return true
	}
	// Window controls are outside the chat. They must not blur the composer,
	// dismiss a chat overlay or activate a conversation behind the title bar.
	if y >= 0 && y < titleH && x >= navW && x < W && !rectHas(forwardCaptionOverlap(sheet, W, H), x, y) {
		shell := computeShellLayout(W, H, infoOpen)
		dragging = false
		switch {
		case shell.CloseBtn.contains(x, y):
			if desktopOS.handleCloseRequest() {
				return false
			}
			return true
		case shell.MaxBtn.contains(x, y):
			maximize()
		case shell.MinBtn.contains(x, y):
			sdlWindowHost{}.Minimize()
		case !screenLock.open() && shell.LockBtn.contains(x, y):
			openAppLockSetupOrLock()
		case double:
			maximize()
		default:
			if !nativeHitTestActive {
				dragging = true
				grabX = int32(logicalToWindowPx(x))
				grabY = int32(logicalToWindowPx(y))
			}
		}
		return true
	}
	// 6B-2: Dismiss non-modal .media-dock popover when clicking outside and pass the click through.
	sheetOutsideClickPassThrough(x, y)
	if overlayClick(x, y) {
		return true
	}
	if composerInlinePopoverClick(x, y) {
		return true
	}
	if online != nil && online.alerts.click(x, y) {
		return true
	}
	if labelFilterPopoverClick(x, y) {
		return true
	}
	if convMorePopoverClick(x, y) {
		return true
	}
	if settings {
		settings = false
		navPopover = ""
		return true
	}
	if networkBannerClick(x, y) {
		return true
	}
	if clickInactiveChat(x, y) {
		return true
	}
	if stickerSuggestionClick(x, y) {
		return true
	}
	acknowledgeRestoredChatAt(x, y)
	if groups != nil && desktopClickOpts(x, y, clicks, shift) {
		return true
	}
	bodyTop := mainContentTopY()
	listTop := listY + networkBannerHeight()
	chatTop := top + networkBannerHeight()
	if !isFullWidthNavTab(currentNavTab()) && panelOverlay() && y >= bodyTop {
		if x < detailsLeft() || (y < chatTop && x >= W-48) {
			infoOpen = false
			return true
		}
		return rightPanelClick(x, y) || true
	}
	focus = ""
	navPopover = ""
	shell := computeShellLayout(W, H, infoOpen)
	paneVisible := !isCompactLayout(W) || !compactShowChat
	chatVisible := !isCompactLayout(W) || compactShowChat
	paneR := shell.ConvPane.right()
	cl := chatLeft()
	curTab := currentNavTab()
	switch {
	case x < navW:
		hit := func(r shellRect) bool { return r.H > 0 && y >= r.Y-4 && y < r.Y+r.H+4 }
		switch {
		case hit(shell.NavSettings):
			navPopover = "settings"
			settingsMenu()
		case hit(shell.NavTools):
			navPopover = "tools"
			openBizToolsPopover(shellRectToRect(shell.NavTools))
		case hit(shell.NavScreenshot):
			startSidebarCapture()
		case hit(shell.NavOverflow):
			navPopover = "overflow"
			openNavOverflowMenu(shell.NavOverflow)
		case hit(shell.NavZCloud):
			navPopover = "zcloud"
			openZCloudPopover(shellRectToRect(shell.NavZCloud))
		case hit(shell.NavCloud):
			openCloudShortcut()
		case hit(shell.SelfAvatar) || y < shell.NavMessages.Y-4:
			navPopover = "self"
			openUserStatusPopover(shellRectToRect(shell.SelfAvatar))
		case hit(shell.NavMessages):
			now := time.Now()
			isDoubleMsg := !navLastMsgClick.IsZero() && now.Sub(navLastMsgClick) <= 450*time.Millisecond
			navLastMsgClick = now
			if isDoubleMsg && currentNavTab() == TabMessages && !searchActive() {
				if jumpNextUnreadConversation() {
					return true
				}
			}
			compactShowChat = false
			setActiveNavTab(TabMessages)
			closeGlobalSearch()
			unread = false
			offset = 0
		case hit(shell.NavContacts):
			compactShowChat = false
			closeGlobalSearch()
			setActiveNavTab(TabContacts)
			unread = false
			offset = 0
		case hit(shell.NavTodo):
			compactShowChat = false
			closeGlobalSearch()
			openTodoWorkspace()
		}
	case curTab == TabContacts && x >= navW && y >= bodyTop:
		if x < navEnd && y < bodyTop+searchH {
			contactsWorkspace.blurSearch()
			if searchActive() {
				if shell.CloseSearchBtn.contains(x, y) {
					closeGlobalSearch()
					return true
				}
				if query != "" && shell.SearchClearBtn.contains(x, y) {
					query = ""
					searchPreedit = ""
					offset = 0
					focus = "search"
					globalSearch.active = true
					globalSearch.selIdx = 0
					globalSearch.scrollOff = 0
					globalSearch.recompute(true)
					return true
				}
			}
			openGlobalSearch()
			return true
		}
		if globalSearch.active && x < navEnd {
			globalSearch.click(x, y)
			return true
		}
		contactsWorkspace.clickAt(x, y, false)
		return true
	case curTab == TabCatalog && x >= navW && y >= bodyTop:
		catalogWorkspaceClick(x, y)
		return true
	case curTab == TabZCloud && x >= navW && y >= bodyTop:
		zcloudWorkspaceClick(x, y)
		return true
	case isDockedSidebarNavTab(curTab) && paneVisible && x < paneR && y >= bodyTop:
		todoWorkspaceClick(x, y)
		return true
	case paneVisible && x < paneR:
		switch {
		case y < bodyTop+searchH:
			if searchActive() {
				if shell.CloseSearchBtn.contains(x, y) {
					closeGlobalSearch()
					return true
				}
				if query != "" && shell.SearchClearBtn.contains(x, y) {
					query = ""
					searchPreedit = ""
					offset = 0
					focus = "search"
					globalSearch.active = true
					globalSearch.selIdx = 0
					globalSearch.scrollOff = 0
					if groups != nil {
						groups.filter()
					}
					globalSearch.recompute(true)
					return true
				}
			}
			openGlobalSearch()
		case globalSearch.active:
			globalSearch.click(x, y)
		case !contactsOnly && y < listTop:
			switch {
			case shell.PriorityTab.contains(x, y):
				selectConversationTab(false)
				offset = 0
			case shell.OtherTab.contains(x, y):
				selectConversationTab(true)
				offset = 0
			case shell.LabelFilterClearBtn.H > 0 && shell.LabelFilterClearBtn.contains(x, y):
				clearConversationPill()
				filter = false
			case shell.LabelFilterBtn.contains(x, y):
				convMoreMenuOpen = false
				filter = !filter
			case shell.MoreFilterBtn.contains(x, y):
				filter = false
				convMoreMenuOpen = !convMoreMenuOpen
			}
		case convListEmptyCTAClick(x, y):
			return true
		default:
			if i, overMore := convRowMoreHit(x, y); i >= 0 {
				if overMore {
					if groups != nil {
						threadMenu(i, x, y)
					}
					return true
				}
				choose(i)
				if isCompactLayout(W) {
					compactShowChat = true
				}
			}
		}
	case !chatVisible:
		return true
	case (len(people) == 0 || selected < 0) && x >= cl && y >= bodyTop:
		welcomeCarouselClick(x, y)
	case y < chatTop && x >= cl && x < split():
		if chatHeaderClick(x, y) {
			return true
		}
	case (panel() || panelOverlay()) && x >= detailsLeft() && y >= bodyTop:
		if rightPanelClick(x, y) {
			return true
		}
	case y >= H-composerHeight() && composerReadOnly():
		composerLockBarClick(x, y)
	case y >= H-composerInputHeight() && !composerReadOnly():
		if composerHeadingClick(x, y) || composerTrayClick(x, y) || rtfToolsClick(x, y) {
			return true
		}
		emojiR, sendR := composerActionRects(cl, split(), H)
		if emojiR.contains(x, y) {
			closeAllComposerPopovers()
			emojiPicker(x, y)
			return true
		}
		if sendR.contains(x, y) {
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
				} else {
					reacted = !reacted
				}
			} else if composerCanSend() {
				submit()
			}
			return true
		}
		focus = "draft"
		currentDraft().mouse(x, y, false, double)
	case groups != nil:
		if !groups.atLatest() && timelineFabRect.W > 0 && timelineRectContains(timelineFabRect, x, y) {
			groups.latest()
		}
	case selected == 3:
		bottom := H - composerHeight()
		if sent[selected] != "" {
			bottom -= 78
		}
		if x >= cl+56 && x <= cl+296 && y >= bottom-574 && y < bottom-258 {
			gallery = 0
		}
		if x > split()-95 && y > bottom-70 && y < bottom-38 {
			reacted = !reacted
		}
	}
	return true
}
func switchAdjacentConversation(delta int) bool {
	if groups == nil || delta == 0 {
		return false
	}
	a := visibleRows()
	if len(a) == 0 {
		return false
	}
	targetPos := -1
	if selected < 0 {
		if delta > 0 {
			targetPos = 0
		} else {
			targetPos = len(a) - 1
		}
	} else {
		for j, idx := range a {
			if idx == selected {
				next := j + delta
				if next >= 0 && next < len(a) {
					targetPos = next
				}
				break
			}
		}
	}
	if targetPos < 0 || targetPos >= len(a) {
		return false
	}
	choose(a[targetPos])
	convY := convListTopY()
	offset = max(0, max((targetPos+1)*rowH-H+convY, min(offset, targetPos*rowH)))
	return true
}

// conversationWheelOffset applies one wheel packet to the conversation list.
// Keep the calculation in one place so high-resolution Windows wheel bursts
// cannot turn into a large jump while the visible rows are being refreshed.
func conversationWheelOffset(current, maximum, wheelDelta int) int {
	maximum = max(0, maximum)
	return min(maximum, max(0, current-48*normalizeTimelineWheel(wheelDelta)))
}

func runFindNextWithPanelState(dir int) {
	if strings.TrimSpace(findText) == "" {
		resetInChatSearchState()
		return
	}
	prevToast := toast
	toast = ""
	findNext(dir)
	if online == nil || online.archive == nil {
		if toast == "Không tìm thấy tin nhắn" {
			var id model.ID
			if groups != nil && selected >= 0 && selected < len(groups.rows) {
				id = groups.rows[selected].ID
			}
			markInChatSearchNoResult(id, findText)
		} else if toast == "" {
			var id model.ID
			if groups != nil && selected >= 0 && selected < len(groups.rows) {
				id = groups.rows[selected].ID
			}
			markInChatSearchFound(id, findText)
			toast = prevToast
		}
	}
}

func keyDown(code int, ctrl bool) bool { return keyWithModsAlt(code, ctrl, false, false) }
func keyWithMods(code int, ctrl, shift bool) bool {
	return keyWithModsAlt(code, ctrl, shift, false)
}
func keyWithModsAlt(code int, ctrl, shift, alt bool) bool {
	if code == 1073741912 {
		code = 13
	}
	if ctrl && !shift && !alt && (code == 'q' || code == 'Q') {
		return false
	}
	if ctrl && !shift && !alt && (code == 'l' || code == 'L') {
		openAppLockSetupOrLock()
		return true
	}
	if quickEmojiSettingOpen() && modalTitle == "" && !screenLock.open() && !mainPhotoOverlayOpen() && crop == nil {
		return composerInlinePopoverKey(code, ctrl, shift)
	}
	if code == 27 && floatingCallEsc() {
		return true
	}
	if crop != nil {
		cropKeyWithMods(code, ctrl, shift)
		return true
	}
	if mainPhotoOverlayOpen() {
		photoViewerKeyWithMods(code, ctrl, shift)
		return true
	}
	if modalTitle != "" {
		switch code {
		case 27:
			modalTitle = ""
			modalAction = nil
			dangerDialog = nil
		case keyUpArrow:
			modalOffset--
		case keyDownArrow:
			modalOffset++
		case 1073741899:
			modalOffset -= max(1, (modalHeight()-130)/21)
		case 1073741902:
			modalOffset += max(1, (modalHeight()-130)/21)
		case keyHome:
			modalOffset = 0
		case keyEnd:
			modalOffset = 4096
		}
		return true
	}
	if len(menuItems) > 0 {
		if chooser != nil && chooser.key(code, ctrl) {
			return true
		}
		return menuKeyHandle(code, ctrl, shift, alt)
	}
	if sheet != nil {
		if code == 1073741886 && !ctrl && !shift && !alt && online != nil && sheet == online.reloadSheet {
			syncSelected()
			return true
		}
		if activeCall != nil && sheet == activeCall.screen && !ctrl && !alt && floatingCallKey(code) {
			return true
		}
		sheet.keyMods(code, ctrl, shift)
		return true
	}
	if social != nil {
		social.key(code, ctrl)
		return true
	}
	var keyMods uint16
	if ctrl {
		keyMods |= 0x00c0
	}
	if shift {
		keyMods |= 0x0003
	}
	if alt {
		keyMods |= 0x0300
	}
	if shortcutsModalOpen() {
		shortcutsModalKey(code, keyMods)
		return true
	}
	if settingsModalOpen() {
		settingsModalKey(code, keyMods)
		return true
	}
	if bizOverlayOpen() {
		bizModalKey(code, keyMods)
		return true
	}
	if todoModalOpen() {
		todoModalKey(code, keyMods)
		return true
	}
	if anyWave5PopoverOpen() {
		if code == 27 {
			closeUserStatusPopover()
			closeBizToolsPopover()
			closeBankCardPopover()
			closeZCloudPopover()
			navPopover = ""
		}
		return true
	}
	if groups != nil && code == 1073741886 && !ctrl && !shift && !alt {
		syncSelected()
		return true
	}
	// Windows dispatches registered chords through the tray host. Do not
	// also capture locally, or let the same chord invoke a second action.
	if !mainPhotoOverlayOpen() {
		withCombo := settingsUI.prefs.HotkeyScreenshotWithWin
		if strings.TrimSpace(withCombo) == "" {
			withCombo = "Ctrl + Alt + S"
		}
		noCombo := settingsUI.prefs.HotkeyScreenshotNoWin
		if strings.TrimSpace(noCombo) == "" {
			noCombo = "Ctrl + Alt + A"
		}
		if matchConfiguredHotkey(withCombo, code, ctrl, alt, shift) {
			if activeScreenshotKeys == nil {
				startCropWithMode(true)
			}
			return true
		}
		if matchConfiguredHotkey(noCombo, code, ctrl, alt, shift) {
			if activeScreenshotKeys == nil {
				startCropWithMode(false)
			}
			return true
		}
	}
	// Global Tab Navigation: Alt+1 (Messages), Alt+2 (Contacts/Friends), Alt+3 (Contacts/Groups).
	if alt && !ctrl && !shift && !mainPhotoOverlayOpen() {
		switch code {
		case '1':
			compactShowChat = false
			closeGlobalSearch()
			setActiveNavTab(TabMessages)
			if groups != nil {
				groups.filter()
			}
			return true
		case '2':
			compactShowChat = false
			closeGlobalSearch()
			setActiveNavTab(TabContacts)
			if contactsWorkspace != nil {
				contactsWorkspace.selectSection(contactSectionFriends)
			}
			if groups != nil {
				groups.filter()
			}
			return true
		case '3':
			compactShowChat = false
			closeGlobalSearch()
			setActiveNavTab(TabContacts)
			if contactsWorkspace != nil {
				contactsWorkspace.selectSection(contactSectionGroups)
			}
			if groups != nil {
				groups.filter()
			}
			return true
		case 1073741906: // Alt+Up switches conversation even while typing in composer!
			if !isFullWidthNavTab(currentNavTab()) {
				switchAdjacentConversation(-1)
				return true
			}
		case 1073741905: // Alt+Down switches conversation even while typing in composer!
			if !isFullWidthNavTab(currentNavTab()) {
				switchAdjacentConversation(1)
				return true
			}
		}
	}
	// Global Create Group: Ctrl+N.
	if ctrl && !shift && !alt && !mainPhotoOverlayOpen() && (code == 'n' || code == 'N') {
		openSocial("create", -1)
		return true
	}
	// Global In-Chat Find: Ctrl+Shift+F (properly guarded with !selectedBlocked()).
	if ctrl && shift && !alt && !mainPhotoOverlayOpen() && (code == 'f' || code == 'F') {
		if !isFullWidthNavTab(currentNavTab()) && !selectedBlocked() && selected >= 0 && len(people) > 0 {
			resetInChatSearchState()
			startFind()
		}
		return true
	}
	// Global Pop-Out Chat: Ctrl+Shift+O opens the selected conversation in a separate OS window.
	if ctrl && shift && !alt && !mainPhotoOverlayOpen() && (code == 'o' || code == 'O') {
		if !isFullWidthNavTab(currentNavTab()) && !selectedBlocked() && groups != nil && selected >= 0 && selected < len(groups.rows) {
			openPopoutChat(groups.rows[selected].ID)
		}
		return true
	}
	// Dismiss topmost Settings / Filter / ConvMore popovers BEFORE panelOverlay, searchInChat, or replyTo!
	if code == 27 && (settings || filter || convMoreMenuOpen) {
		settings = false
		filter = false
		convMoreMenuOpen = false
		navPopover = ""
		return true
	}
	if !isFullWidthNavTab(currentNavTab()) && selectedBlocked() && focus != "search" {
		if ctrl && !shift && !alt && (code == 'f' || code == 'F' || code == 'k' || code == 'K') {
			openGlobalSearch()
		} else if code == 13 {
			hiddenConversations()
		}
		return true
	}
	if code == 27 && !isFullWidthNavTab(currentNavTab()) && timelinePinEsc() {
		return true
	}
	if !mainPhotoOverlayOpen() && !isFullWidthNavTab(currentNavTab()) && (panel() || panelOverlay()) && !selectedBlocked() {
		if rightPanelKey(code, keyMods) {
			return true
		}
	}
	if !mainPhotoOverlayOpen() && ctrl && !shift && !alt && (code == 'k' || code == 'K') {
		openGlobalSearch()
		return true
	}
	if !mainPhotoOverlayOpen() && currentNavTab() == TabContacts && ctrl && !shift && !alt && (code == 'f' || code == 'F') && contactsWorkspace.supportsInlineSearch() {
		closeGlobalSearch()
		contactsWorkspace.searchFocused = true
		focus = "contact-search"
		return true
	}
	if !mainPhotoOverlayOpen() && ctrl && !shift && !alt && (code == 'f' || code == 'F') {
		openGlobalSearch()
		return true
	}
	if ctrl && !alt && (code == 'v' || code == 'V') && (focus == "search" || globalSearch.active) {
		pasteSearchClipboard()
		return true
	}
	if code != 27 && focus == "find" && !mainPhotoOverlayOpen() && inChatSearchKey(code, ctrl, shift, alt) {
		return true
	}
	if !mainPhotoOverlayOpen() && (globalSearch.active || focus == "search") {
		if globalSearch.key(code, ctrl) {
			return true
		}
	}
	if !mainPhotoOverlayOpen() && currentNavTab() == TabContacts {
		if focus == "contact-search" && contactsWorkspace.handleKey(code, ctrl, shift) {
			return true
		}
		switch code {
		case 1073741899:
			contactsWorkspace.scrollPage(-1)
			return true
		case 1073741902:
			contactsWorkspace.scrollPage(1)
			return true
		case 27:
			if contactsWorkspace.handleKey(code, ctrl, shift) {
				return true
			}
			if globalSearch.active || focus != "" || query != "" {
				closeGlobalSearch()
				focus = ""
				return true
			}
			return true
		case 13, 8, 127, 1073741906, 1073741905:
			return true
		}
	}
	if !mainPhotoOverlayOpen() && currentNavTab() == TabCatalog {
		if catalogWorkspaceKey(code, keyMods) {
			return true
		}
		return true
	}
	if !mainPhotoOverlayOpen() && isFullWidthNavTab(currentNavTab()) {
		if code == 27 && (globalSearch.active || focus != "" || query != "") {
			closeGlobalSearch()
			focus = ""
		}
		return true
	}
	if !mainPhotoOverlayOpen() && isDockedSidebarNavTab(currentNavTab()) && todoWorkspaceKey(code, keyMods) {
		return true
	}
	if groups != nil && len(people) > 0 && selected >= 0 && (code == 1073741899 || code == 1073741902) {
		if online != nil && mainChatExposed() {
			online.passiveRestore = ""
		}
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
	if ctrl && !shift && !alt && (code == 'g' || code == 'G') && groups != nil && selected >= 0 && len(people) > 0 {
		openCalendar()
		return true
	}
	if groups.picking() && focus != "search" {
		switch {
		case code == 27:
			groups.selection = nil
		case ctrl && code == 'a':
			groups.selection.addVisible()
		case ctrl && code == 'c':
			groups.selection.copy()
		case code == 127:
			groups.selection.remove()
		case ctrl && !shift && code == 'f':
			openGlobalSearch()
		}
		return true
	}
	if mainPhotoOverlayOpen() && gallery >= 0 && code != 27 && code != 1073741903 && code != 1073741904 {
		return true
	}
	if !mainPhotoOverlayOpen() && focus == "contact-search" {
		if contactsWorkspace.handleKey(code, ctrl, shift) {
			return true
		}
	}
	if !mainPhotoOverlayOpen() && !isFullWidthNavTab(currentNavTab()) && composerInlinePopoverKey(code, ctrl, shift) {
		return true
	}
	// Global Ctrl+Shift+X toggles inline RTF mode in composer.
	if !mainPhotoOverlayOpen() && !isFullWidthNavTab(currentNavTab()) && !composerReadOnly() && !selectedBlocked() && !groups.picking() && selected >= 0 && len(people) > 0 && ctrl && shift && !alt && (code == 'x' || code == 'X') {
		currentDraft().toggleRTFMode()
		if currentDraft().rtfMode {
			focus = "draft"
		}
		return true
	}
	// Global Ctrl+I focuses composer when unfocused (upstream dual behavior; keeps Italic toggle when draft focused).
	if !mainPhotoOverlayOpen() && !isFullWidthNavTab(currentNavTab()) && !composerReadOnly() && !selectedBlocked() && !groups.picking() && selected >= 0 && len(people) > 0 && ctrl && !shift && !alt && (code == 'i' || code == 'I') && focus != "draft" {
		focus = "draft"
		return true
	}
	if !mainPhotoOverlayOpen() && focus == "draft" && !composerReadOnly() && alt && !ctrl && code == 13 {
		// Alt+Enter inserts newline in composer (matching upstream Zalo PC).
		currentDraft().key(13, false, true)
		return true
	}
	if !mainPhotoOverlayOpen() && focus == "draft" && !composerReadOnly() && ctrl && groups != nil && len(people) > 0 && selected >= 0 && selected < len(groups.rows) {
		if code == 'm' && !groups.rows[selected].Direct {
			openInlineMentionPopover(selected)
			return true
		}
		if currentDraft().formatShortcut(code, shift, alt) {
			return true
		}
	}
	if !mainPhotoOverlayOpen() && focus == "draft" && selected >= 0 && len(people) > 0 && !composerReadOnly() && code == 27 && !currentDraft().composing() && currentDraft().rtfMode {
		currentDraft().exitRTFMode()
		return true
	}
	if !mainPhotoOverlayOpen() && focus == "draft" && !ctrl && !alt && !shift && !composerReadOnly() && !currentDraft().composing() && stickerSuggestionKey(code) {
		return true
	}
	if !mainPhotoOverlayOpen() && focus == "draft" && selected >= 0 && len(people) > 0 && !composerReadOnly() && currentDraft().key(code, ctrl, shift) {
		return true
	}
	if ctrl && (code == 'c' || code == 'C') && !mainPhotoOverlayOpen() && focus != "search" && focus != "find" && timelineSelectedSubstring() != "" {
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
	if code == 27 && (panel() || panelOverlay()) && !mainPhotoOverlayOpen() {
		if rightPanelBack() {
			return true
		}
		if panelOverlay() {
			infoOpen = false
			// The user explicitly dismissed this panel. A subsequent Escape
			// closing the search must not restore it above the draft reply.
			wasInfoOpenBeforeSearch = false
			return true
		}
	}
	if (code == 27 || focus != "find") && inChatSearchKey(code, ctrl, shift, alt) {
		return true
	}
	if code == 27 && replyTo != nil {
		replyTo = nil
		return true
	}
	if groups != nil && !mainPhotoOverlayOpen() && focus != "search" && !alt && (code == 1073741906 || code == 1073741905) {
		if code == 1073741906 {
			switchAdjacentConversation(-1)
		} else {
			switchAdjacentConversation(1)
		}
		return true
	}
	switch {
	case ctrl && code == 100 || code == 1073741883:
		toggle()
	case ctrl && !shift && !alt && code == 102:
		openGlobalSearch()
	case code == 27:
		if focus == "search" && searchPreedit != "" {
			searchPreedit = ""
		} else if mainPhotoOverlayOpen() && gallery >= 0 {
			gallery = -1
		} else if settings || filter || convMoreMenuOpen {
			settings = false
			filter = false
			convMoreMenuOpen = false
			navPopover = ""
		} else if globalSearch.active || focus != "" || query != "" {
			closeGlobalSearch()
			focus = ""
		} else {
			// Idle Esc NEVER terminates the application (use Ctrl+Q or titlebar Close).
			return true
		}
	case code == 13:
		if focus == "search" {
			searchPreedit = ""
			if a := visibleRows(); len(a) > 0 {
				choose(a[0])
				query = ""
				offset = 0
			} else if strings.TrimSpace(query) != "" {
				allSearch(query)
			}
		} else {
			submit()
		}
	case code == 8:
		if focus == "search" {
			searchPreedit = ""
			deleteLast(&query)
		} else if selected >= 0 && len(people) > 0 && !composerReadOnly() {
			currentDraft().key(8, ctrl, shift)
		}
	case code == 1073741903 && mainPhotoOverlayOpen() && gallery >= 0:
		gallery = (gallery + 1) % 8
	case code == 1073741904 && mainPhotoOverlayOpen() && gallery >= 0:
		gallery = (gallery + 7) % 8
	}
	return true
}
func loop(done <-chan error, stay bool) {
	api.StartTextInput()
	defer api.StopTextInput()
	defer startScreenshotKeys()()
	defer closeCrop()
	defer closePhoto()
	defer dismissSheet()
	defer closeAllPopoutChats()
	defer flushWindowBoundsNow()
	defer func() {
		if activeCall != nil {
			activeCall.hangup()
		}
	}()
	if done != nil {
		rawDone := done
		bridged := make(chan error, 1)
		stopBridge := make(chan struct{})
		done = bridged
		go func() {
			select {
			case err := <-rawDone:
				bridged <- err
				wakeUI()
			case <-stopBridge:
			}
		}()
		defer close(stopBridge)
	}
	dirty := true
	liveSelected := false
	lastDirState := int32(-1)
	lastConnDown := false
	lastEmptyGroups := false
	statusInitialized := false
	lastTooltipVisible := false
	var loopWait mainLoopWait
	var mouseX, mouseY int
	defer func() {
		if online != nil {
			online.sendDeactiveSync(800 * time.Millisecond)
		}
	}()
	for {
		clearWakeUI()
		if drainSDLQueue() > 0 {
			dirty = true
		}
		if exitRequested {
			return
		}
		now := time.Now()
		flushWindowBoundsIfDue(now)
		if _, _, tipVis := tooltipVisibleAt(now); tipVis != lastTooltipVisible {
			lastTooltipVisible = tipVis
			dirty = true
		}
		if groups != nil && groups.refreshClockLabels(now) {
			dirty = true
		}
		if globalSearch.poll() {
			dirty = true
		}
		if rightPanelPoll() {
			dirty = true
		}
		if contactsWorkspace.pollWorkspace() {
			dirty = true
		}
		if settingsModalPoll() {
			dirty = true
		}
		if todoWorkspacePoll() {
			dirty = true
		}
		if zcloudWorkspacePoll() {
			dirty = true
		}
		if catalogWorkspacePoll() {
			dirty = true
		}
		if bizModalPoll() {
			dirty = true
		}
		if pollComposerPopovers() {
			dirty = true
		}
		if pollPeerHeaderDirty() {
			dirty = true
		}
		if screenLock.idle(now) {
			dirty = true
		}
		if groups != nil && groups.highlightID != "" && !now.Before(groups.highlightUntil) {
			groups.highlightID = ""
			dirty = true
		}
		if timelineHoverGraceMsg != "" && !timelineHoverGraceUntil.IsZero() && !now.Before(timelineHoverGraceUntil) {
			timelineHoverGraceMsg = ""
			timelineHoverGraceUntil = time.Time{}
			dirty = true
		}
		if !windowHidden && !windowMinimized && tickTimelineMedia(now) {
			dirty = true
		}
		if welcomeCarouselTick(now) {
			dirty = true
		}
		if tickInChatSearch(now) {
			dirty = true
		}
		if toast != "" && !now.Before(toastUntil) {
			toast = ""
			dirty = true
		}
		if checkReminders(now.Unix()) {
			dirty = true
		}
		if online != nil && online.tickCalls() {
			dirty = true
		}
		if tickCall() {
			dirty = true
		}
		if pollPhoto() {
			dirty = true
		}
		if sheet != nil && sheet.poll() {
			dirty = true
		}
		if social != nil && social.poll() {
			dirty = true
		}
		if local != nil && !now.Before(nextSampleCheck) {
			nextSampleCheck = now.Add(time.Second)
			local.autosave(now)
			if local.changed() || local.expireMutes(now.Unix()) {
				local.reload()
				popoutLocalReloadRev++
				dirty = true
			}
		}
		if groups != nil && local == nil {
			if live {
				dirState := directoryState.Load()
				connDown := connectionDown.Load()
				emptyGroups := len(people) == 0 && groups.store != nil && groups.store.Stats().Groups == 0
				if !statusInitialized || dirState != lastDirState || connDown != lastConnDown || emptyGroups != lastEmptyGroups {
					statusInitialized = true
					lastDirState = dirState
					lastConnDown = connDown
					lastEmptyGroups = emptyGroups
					status := "Đang tải danh sách nhóm…"
					switch dirState {
					case loaded:
						status = "Đã tải danh sách nhóm"
						if emptyGroups {
							status = "Tài khoản chưa có nhóm"
						}
					case unavailable:
						status = "Chưa tải được danh sách nhóm"
					case partial:
						status = "Một số tên nhóm chưa tải được"
					}
					if connDown {
						status += "  ·  Mất kết nối tin mới"
					}
					if groups.status != status {
						groups.status = status
						dirty = true
					}
				}
			}
			if stickerSuggestionPoll() {
				dirty = true
			}
			if online != nil && online.tick() {
				dirty = true
			}
			if groups.rev != groups.store.Revision() {
				groups.refresh()
				dirty = true
			}
			if online != nil {
				online.pullTabMarks()
			}
			if live && len(people) > 0 && !liveSelected {
				if selected >= 0 && selected < len(groups.rows) {
					if online != nil {
						online.openDraft(groups.rows[selected].ID)
					}
				}
				liveSelected = true
			}
			if previews != nil && previews.collect() {
				dirty = true
				markAllSubWindowsDirty()
				if viewer != nil && viewer.waitPreview != "" {
					pollPhoto()
				}
			}
			if photos != nil && photos.collect() {
				dirty = true
				markAllSubWindowsDirty()
			}
			if stickerMedia != nil && stickerMedia.collect() {
				bumpMainMediaTexGen()
				dirty = true
				markAllSubWindowsDirty()
			}
			if online != nil && online.restore != "" && !online.preloading && online.directory.loading == nil && len(groups.rows) > 0 && online.checkRev != groups.rev {
				online.checkRev = groups.rev
				for i, r := range groups.rows {
					if r.ID == online.restore {
						if r.Unread > 0 {
							online.restore = ""
							break
						}
						restoreChatSelection(i)
						dirty = true
						break
					}
				}
			}
			if online != nil && online.alerts.tick(online) {
				dirty = true
			}
			if groups.rev != groups.store.Revision() {
				groups.refresh()
				dirty = true
			}
		}
		select {
		case err := <-done:
			done = nil
			must(err)
			if groups != nil {
				groups.refresh()
				dirty = true
			}
			if !stay {
				if shouldRenderFrame(dirty, windowHidden, windowMinimized) {
					scene()
					api.RenderPresent(renderer)
				}
				return
			}
		default:
		}
		tickPopoutChatWindows(now, &dirty)
		if shouldRenderFrame(dirty, windowHidden, windowMinimized) {
			scene()
			api.RenderPresent(renderer)
			dirty = false
		}
		renderAllDirtySubWindows()
		if previews != nil {
			previews.prioritizeVisiblePreviews()
		}
		if online != nil && online.readPresentedChat() {
			dirty = true
			continue
		}
		if online != nil {
			online.drainReactions(time.Now())
		}
		if online != nil && online.hasPendingActivity() {
			online.drainActivitySafely(time.Now())
		}
		now = time.Now()
		dl := loopNextDeadline(now)
		wait := loopWait.timeout(now, dl)
		var ev [64]byte
		if api.WaitEventTimeout(&ev, wait) == 0 {
			continue
		}
		if !processEventBatch(&ev, &mouseX, &mouseY, &dirty) {
			return
		}
	}
}

// loopNextDeadline computes the combined Main + multi-window wakeup deadline.
// When all windows are idle, it returns zero so the event loop sleeps up to
// idleSafetyCapMS (60s) at 0.00% CPU; when any visible sub-window is animating
// (even with Main minimized), it schedules timely frames.
func loopNextDeadline(now time.Time) time.Time {
	dl := nextDeadline(now)
	if timelineHoverGraceMsg != "" && !timelineHoverGraceUntil.IsZero() {
		dl = earlierDeadline(dl, timelineHoverGraceUntil)
	}
	if wdl := welcomeCarouselDeadline(now); !wdl.IsZero() {
		dl = earlierDeadline(dl, wdl)
	}
	if !windowHidden && !windowMinimized && (timelineMediaAnimating() || mediaDockAnimating() || (mainPhotoOverlayOpen() && photoViewerAnimating())) {
		dl = earlierDeadline(dl, now.Add(20*time.Millisecond))
	} else if !windowHidden && !windowMinimized && timelineTypingAnimating() {
		dl = earlierDeadline(dl, now.Add(260*time.Millisecond))
	}
	if floatingCallAnimating() {
		if (activeCall != nil && activeCall.video) || cameraPreviewActive() || micTestActive() {
			dl = earlierDeadline(dl, now.Add(33*time.Millisecond))
		} else {
			dl = earlierDeadline(dl, now.Add(250*time.Millisecond))
		}
	}
	if pdl := popoutChatNextDeadline(now); !pdl.IsZero() {
		dl = earlierDeadline(dl, pdl)
	}
	if multiWindowHasAnimatingSub() || popoutChatsAnimating() {
		dl = earlierDeadline(dl, now.Add(20*time.Millisecond))
	}
	return dl
}

// eventWindowID extracts the SDL2 target windowID from a 64-byte SDL_Event.
// Standard Window/Keyboard/Text/Mouse/Wheel events carry windowID at ev[8:12],
// while SDL_DropEvent (0x1000..0x1003) stores char* file at ev[8:16] on 64-bit
// systems and windowID at ev[16:20] (8 + sizeof(uintptr)).
func eventWindowID(ev *[64]byte) (uint32, bool) {
	if ev == nil {
		return 0, false
	}
	evType := binary.LittleEndian.Uint32(ev[:4])
	switch evType {
	case 0x200, 0x300, 0x301, 0x302, 0x303, 0x400, 0x401, 0x402, 0x403:
		return binary.LittleEndian.Uint32(ev[8:12]), true
	case 0x1000, 0x1001, 0x1002, 0x1003:
		off := 8 + int(unsafe.Sizeof(uintptr(0)))
		return binary.LittleEndian.Uint32(ev[off : off+4]), true
	default:
		return 0, false
	}
}

// processEventBatch drains queued SDL events in a single loop turn, coalescing
// consecutive 0x400 (SDL_MOUSEMOTION) events for the same windowID so only the
// final cursor position per window performs hit-testing and hover resolution.
func processEventBatch(first *[64]byte, mouseX, mouseY *int, dirty *bool) bool {
	ev := *first
	var pendingMotion [64]byte
	hasPendingMotion := false
	flushMotion := func() (bool, bool) {
		if !hasPendingMotion {
			return true, false
		}
		hasPendingMotion = false
		return handleLoopEvent(&pendingMotion, mouseX, mouseY, dirty)
	}
	for processed := 0; ; processed++ {
		evType := binary.LittleEndian.Uint32(ev[:])
		if evType == 0x400 {
			if hasPendingMotion {
				prevWID, _ := eventWindowID(&pendingMotion)
				curWID, _ := eventWindowID(&ev)
				if prevWID != curWID {
					keepRunning, stopBatch := flushMotion()
					if !keepRunning {
						return false
					}
					if stopBatch {
						return true
					}
				}
			}
			pendingMotion = ev
			hasPendingMotion = true
		} else {
			keepRunning, stopBatch := flushMotion()
			if !keepRunning {
				return false
			}
			if stopBatch {
				return true
			}
			keepRunning, stopBatch = handleLoopEvent(&ev, mouseX, mouseY, dirty)
			if !keepRunning {
				return false
			}
			if stopBatch {
				return true
			}
		}
		if processed >= 63 {
			break
		}
		ev = [64]byte{}
		if api.PollEvent == nil || api.PollEvent(&ev) == 0 {
			break
		}
	}
	keepRunning, _ := flushMotion()
	return keepRunning
}

func handleLoopEvent(ev *[64]byte, mouseX, mouseY *int, dirty *bool) (keepRunning bool, stopBatch bool) {
	val := func(pos int) int { return int(int32(binary.LittleEndian.Uint32(ev[pos:]))) }
	evType := binary.LittleEndian.Uint32(ev[:])
	if activeScreenshotKeys != nil && evType == 0x200 {
		activeScreenshotKeys.windowEvent(uint32(val(8)), ev[12])
	}
	if isWakeEvent(evType) {
		clearWakeUI()
		return true, false
	}
	switch evType {
	case 0x300, 0x302, 0x303, 0x400, 0x401, 0x403:
		screenLock.lastInput = time.Now()
	}
	if wid, hasWID := eventWindowID(ev); hasWID && wid != 0 && wid != mainWindowID() {
		sub := subWindowByID(wid)
		if sub == nil {
			if mainWindowID() != 0 {
				if evType == 0x1000 || evType == 0x1001 {
					releaseDropText(ev)
				}
				return true, false
			}
		} else {
			if screenLock.open() {
				if evType == 0x1000 || evType == 0x1001 {
					releaseDropText(ev)
				} else if evType == 0x200 {
					if handleSubWindowEvent(sub, *ev) {
						sub.dirty = true
					}
				}
				return true, false
			}
			if handleSubWindowEvent(sub, *ev) {
				sub.dirty = true
			}
			if popoutMainDirty {
				popoutMainDirty = false
				*dirty = true
			}
			if evType == 0x200 && ev[12] == sdlWindowEventClose {
				return true, true
			}
			return true, false
		}
	}
	if screenLock.open() {
		if !screenLock.event(ev) {
			return false, true
		}
		*dirty = true
		return true, true
	}
	// Minimize/restore can leave input from the chat in the event queue.
	// Only the picker's window can edit or accept a desktop selection.
	if crop != nil && crop.overlay != nil {
		switch evType {
		case 0x300, 0x301, 0x302, 0x303, 0x400, 0x401, 0x402, 0x403:
			return true, false
		}
	}
	// Windows can deliver the last preedit, Enter or a shortcut after focus
	// has moved to another chat. Allow the IME to end its old composition.
	switch evType {
	case 0x300, 0x302, 0x303:
		if (!windowFocused || windowHidden || windowMinimized) && !(evType == 0x302 && ev[12] == 0) {
			return true, false
		}
	case 0x400, 0x401, 0x403:
		if windowHidden || windowMinimized {
			return true, false
		}
	}
	switch evType {
	case 0x1001:
		releaseDropText(ev)
	case 0x1002:
		collectingFiles = true
		droppedFiles = nil
		setDragDropOverlay(true, *mouseX, *mouseY)
		*dirty = true
	case 0x1003:
		collectingFiles = false
		files := droppedFiles
		droppedFiles = nil
		dropFilesAt(files, *mouseX, *mouseY)
		*dirty = true
	case 0x1000:
		dropFile(ev)
		*dirty = true
	case 0x100:
		return false, true
	case 0x200:
		switch ev[12] {
		case sdlWindowEventShown, sdlWindowEventExposed:
			windowHidden = false
			*dirty = true
		case sdlWindowEventHidden:
			dragging = false
			windowHidden = true
			windowFocused = false
			if online != nil {
				online.resetTypingDebounce()
			}
		case sdlWindowEventMoved:
			if syncWindowDisplayDPI() {
				*dirty = true
			}
			scheduleWindowBoundsSave()
		case sdlWindowEventResized, sdlWindowEventSizeChanged:
			if syncWindowSize() {
				closeMenu()
				if crop != nil && crop.overlay == nil {
					closeCrop()
				}
			}
			scheduleWindowBoundsSave()
			*dirty = true
		case sdlWindowEventMinimized:
			dragging = false
			windowMinimized = true
			windowFocused = false
			if online != nil {
				online.resetTypingDebounce()
			}
		case sdlWindowEventMaximized:
			windowMaximized = true
			windowMinimized = false
			windowHidden = false
			if syncWindowSize() {
				closeMenu()
				if crop != nil && crop.overlay == nil {
					closeCrop()
				}
			}
			scheduleWindowBoundsSave()
			*dirty = true
		case sdlWindowEventRestored:
			windowMinimized = false
			windowMaximized = false
			windowHidden = false
			if syncWindowSize() {
				closeMenu()
				if crop != nil && crop.overlay == nil {
					closeCrop()
				}
			}
			scheduleWindowBoundsSave()
			*dirty = true
		case sdlWindowEventEnter:
			pointerInWindow = true
		case sdlWindowEventLeave:
			pointerInWindow = false
			pointerX, pointerY = -1, -1
			timelineHasHover = false
			timelineHoverX, timelineHoverY = -1, -1
			timelineHoverGraceMsg = ""
			timelineHoverGraceUntil = time.Time{}
			setSystemCursor(sdlCursorArrow)
			if hovering != -1 {
				hovering = -1
				*dirty = true
			}
			if uiHover.zone != hoverNone {
				uiHover = uiHoverTarget{}
				*dirty = true
			}
			clearTooltipHover()
			if rightPanelHover(-1, -1) {
				*dirty = true
			}
			if globalSearch.hover(-1, -1) {
				*dirty = true
			}
			if labelFilterPopoverHover(-1, -1) {
				*dirty = true
			}
			if convMorePopoverHover(-1, -1) {
				*dirty = true
			}
			if menuHoverMotion(-1, -1) {
				*dirty = true
			}
			if sheetHover(-1, -1) {
				*dirty = true
			}
			if composerTrayHover(-1, -1) {
				*dirty = true
			}
			if _, changed := composerLockBarHover(-1, -1); changed {
				*dirty = true
			}
			if _, _, _, changed := composerHeadingHover(-1, -1); changed {
				*dirty = true
			}
			if _, _, _, changed := rtfToolsHover(-1, -1); changed {
				*dirty = true
			}
			if changed, _, _, _ := composerInlinePopoverHover(-1, -1); changed {
				*dirty = true
			}
			if social != nil && social.hover(-1, -1) {
				*dirty = true
			}
			if contactsWorkspace.hoverAt(-1, -1) {
				*dirty = true
			}
			if settingsModalHover(-1, -1) {
				*dirty = true
			}
			if userStatusPopoverHover(-1, -1) {
				*dirty = true
			}
			if todoWorkspaceHover(-1, -1) {
				*dirty = true
			}
			if todoModalHover(-1, -1) {
				*dirty = true
			}
			if zcloudWorkspaceHover(-1, -1) {
				*dirty = true
			}
			if catalogWorkspaceHover(-1, -1) {
				*dirty = true
			}
			if zcloudPopoverHover(-1, -1) {
				*dirty = true
			}
			if bizToolsPopoverHover(-1, -1) {
				*dirty = true
			}
			if bankCardPopoverHover(-1, -1) {
				*dirty = true
			}
			if bizModalHover(-1, -1) {
				*dirty = true
			}
			if networkBannerHoverUpdate(-1, -1) {
				*dirty = true
			}
			if convListEmptyCTAHover(-1, -1) {
				*dirty = true
			}
			if welcomeCarouselHover(-1, -1) {
				*dirty = true
			}
			if mainPhotoOverlayOpen() && photoViewerHover(-1, -1) {
				*dirty = true
			}
			if floatingCallMotion(-1, -1, false) {
				*dirty = true
			}
		case sdlWindowEventFocusGained:
			wasFocused := windowFocused
			windowFocused = true
			windowHidden = false
			windowMinimized = false
			if !wasFocused {
				if online != nil {
					online.onPresenceForeground(time.Now())
				}
				*dirty = true
			}
		case sdlWindowEventFocusLost:
			dragging = false
			shiftKeyDown = false
			mainWheel = wheelMotion{}
			wasFocused := windowFocused
			windowFocused = false
			stickerSuggestionHide()
			if online != nil {
				online.resetTypingDebounce()
				if wasFocused {
					online.onPresenceBackground(time.Now())
				}
			}
			if wasFocused {
				*dirty = true
			}
		case sdlWindowEventClose:
			if desktopOS.handleCloseRequest() {
				return false, true
			}
			return true, true
		case sdlWindowEventDisplayChanged:
			if syncWindowDisplayDPI() {
				*dirty = true
			}
		}
	case 0x301:
		shiftKeyDown = ev[24]&3 != 0
	case 0x300:
		if online != nil {
			online.notePresenceInteraction(time.Now())
		}
		shiftKeyDown = ev[24]&3 != 0
		ctrlMod := ev[24]&0xc0 != 0
		shiftMod := ev[24]&3 != 0
		altMod := ev[25]&3 != 0
		if !keyWithModsAlt(val(20), ctrlMod, shiftMod, altMod) {
			return false, true
		}
		syncTextInputRect()
		*dirty = true
	case 0x302:
		if setComposition(sdlCString(ev[12:44]), val(44), val(48)) {
			syncTextInputRect()
			*dirty = true
		}
	case 0x303:
		if crop != nil {
			break
		}
		s := sdlCString(ev[12:44])
		if modalTitle == "" && sheet == nil && social == nil && len(menuItems) == 0 && !mainPhotoOverlayOpen() {
			if shortcutsModalOpen() {
				break
			}
			if settingsModalOpen() {
				if settingsModalTextInput(s) {
					syncTextInputRect()
					*dirty = true
				}
				break
			}
			if bizOverlayOpen() {
				if bizModalTextInput(s) {
					syncTextInputRect()
					*dirty = true
				}
				break
			}
			if todoModalOpen() {
				if todoModalTextInput(s) {
					syncTextInputRect()
					*dirty = true
				}
				break
			}
			if anyWave5PopoverOpen() {
				break
			}
		}
		if focus == "search" && sheet == nil && social == nil && modalTitle == "" && len(menuItems) == 0 && !mainPhotoOverlayOpen() {
			if appendSearchInput(s) {
				syncTextInputRect()
				*dirty = true
			}
			break
		}
		if sheet == nil && social == nil && modalTitle == "" && len(menuItems) == 0 && !mainPhotoOverlayOpen() && isDockedSidebarNavTab(currentNavTab()) && todoWorkspaceTextInput(s) {
			syncTextInputRect()
			*dirty = true
			break
		}
		if sheet == nil && social == nil && modalTitle == "" && len(menuItems) == 0 && !mainPhotoOverlayOpen() && currentNavTab() == TabCatalog && catalogWorkspaceTextInput(s) {
			syncTextInputRect()
			*dirty = true
			break
		}
		if sheet == nil && social == nil && modalTitle == "" && len(menuItems) == 0 && !mainPhotoOverlayOpen() && !isFullWidthNavTab(currentNavTab()) && (panel() || panelOverlay()) && rightPanelTextInput(s) {
			syncTextInputRect()
			*dirty = true
			break
		}
		before := draft
		appendInput(s)
		if online != nil {
			if draft != before && mainChatExposed() {
				online.passiveRestore = ""
			}
			if draft != before && canSendTyping() {
				online.notifyTyping()
			} else if strings.TrimSpace(draft) == "" {
				online.resetTypingDebounce()
				composerTyping.stopForClear()
			}
		} else if strings.TrimSpace(draft) == "" {
			composerTyping.stopForClear()
		}
		syncTextInputRect()
		*dirty = true
	case 0x400:
		*mouseX, *mouseY = windowToLogicalPx(val(20)), windowToLogicalPx(val(24))
		pointerX, pointerY = *mouseX, *mouseY
		pointerInWindow = true
		leftHeld := val(16)&1 != 0
		if floatingCallMotion(*mouseX, *mouseY, leftHeld) {
			*dirty = true
		}
		if floatingCallUI.miniDragging || floatingCallUI.selfPipDragging {
			break
		}
		if mainPhotoOverlayOpen() {
			if photoViewerMotion(*mouseX, *mouseY, leftHeld) {
				*dirty = true
			}
			break
		}
		if crop != nil {
			if cropMotion(*mouseX, *mouseY, leftHeld) {
				*dirty = true
			}
			break
		}
		if modalTitle != "" {
			break
		}
		if len(menuItems) > 0 {
			if menuHoverMotion(*mouseX, *mouseY) {
				*dirty = true
			}
			break
		}
		if stickerSuggestions.visible && stickerSuggestions.current() && stickerSuggestionRect().contains(*mouseX, *mouseY) && !leftHeld {
			*dirty = true
			break
		}
		if sheet != nil && sheet.entry.selecting && val(16)&1 != 0 {
			sheet.dragSelection(*mouseX, *mouseY)
			syncTextInputRect()
			*dirty = true
			break
		}
		if sheet != nil {
			if sheetHover(*mouseX, *mouseY) {
				*dirty = true
			}
			break
		}
		if social != nil {
			if social.hover(*mouseX, *mouseY) {
				*dirty = true
			}
			break
		}
		if shortcutsModalOpen() {
			break
		}
		if settingsModalOpen() {
			if settingsModalHover(*mouseX, *mouseY) {
				*dirty = true
			}
			break
		}
		if bizOverlayOpen() {
			if bizModalHover(*mouseX, *mouseY) {
				*dirty = true
			}
			break
		}
		if todoModalOpen() {
			if todoModalHover(*mouseX, *mouseY) {
				*dirty = true
			}
			break
		}
		if bankCardPopoverOpen() {
			if bankCardPopoverHover(*mouseX, *mouseY) {
				*dirty = true
			}
			break
		}
		if zcloudPopoverOpen() {
			if zcloudPopoverHover(*mouseX, *mouseY) {
				*dirty = true
			}
			break
		}
		if bizToolsPopoverOpen() {
			if bizToolsPopoverHover(*mouseX, *mouseY) {
				*dirty = true
			}
			break
		}
		if userStatusPopoverOpen() {
			if userStatusPopoverHover(*mouseX, *mouseY) {
				*dirty = true
			}
			break
		}
		if len(menuItems) == 0 && inChatSearchCovers(*mouseX, *mouseY) {
			uiHover = uiHoverTarget{}
			hovering = -1
			timelineHasHover = false
			setTooltipHover("", "", rect{}, time.Now())
			r, _ := inChatSearchInput()
			if r.contains(*mouseX, *mouseY) {
				setSystemCursor(sdlCursorIBeam)
			} else {
				setSystemCursor(sdlCursorHand)
			}
			*dirty = true
			break
		}
		if editor.selecting && focus == "draft" && val(16)&1 != 0 {
			currentDraft().mouse(*mouseX, *mouseY, true, false)
			syncTextInputRect()
			*dirty = true
			break
		}
		if val(16)&1 != 0 {
			if voiceScrubMotion(*mouseX, *mouseY) {
				*dirty = true
				break
			}
			if groups.picking() && groups.selection.dragMove(*mouseX, *mouseY) {
				*dirty = true
				break
			}
			if timelineTextMouseMove(*mouseX, *mouseY) {
				setSystemCursor(sdlCursorIBeam)
				*dirty = true
				break
			}
		}
		if val(16)&1 == 0 {
			dragging = false
		}
		if dragging && !nativeHitTestActive && val(16)&1 != 0 && win != 0 && api.GetGlobalMouseState != nil && api.SetWindowPosition != nil {
			var mx, my int32
			api.GetGlobalMouseState(&mx, &my)
			api.SetWindowPosition(win, mx-grabX, my-grabY)
		}
		timelineHoverX, timelineHoverY, timelineHasHover = *mouseX, *mouseY, true
		if dragDropOverlay.active {
			setDragDropOverlay(true, *mouseX, *mouseY)
			*dirty = true
		}
		setSystemCursor(resolveTimelineCursor(*mouseX, *mouseY))
		h := rowAt(*mouseX, *mouseY)
		nextHover := resolveUIHover(*mouseX, *mouseY)
		shell := computeShellLayout(W, H, infoOpen)
		nowMotion := time.Now()
		updateShellHoverTooltip(nextHover, shell, *mouseX, *mouseY, nowMotion)
		if popChanged, tipK, tipT, tipR := composerInlinePopoverHover(*mouseX, *mouseY); popChanged || tipK != "" {
			if popChanged {
				*dirty = true
			}
			if tipK != "" && tipT != "" {
				setTooltipHover(tipK, tipT, shellRectToRect(tipR), nowMotion)
			}
		}
		if hk, htip, hr, hchg := composerHeadingHover(*mouseX, *mouseY); hchg || hk != "" {
			if hchg {
				*dirty = true
			}
			if hk != "" && htip != "" {
				setTooltipHover(hk, htip, shellRectToRect(hr), nowMotion)
			}
		}
		if rk, rtip, rrRect, rchg := rtfToolsHover(*mouseX, *mouseY); rchg || rk != "" {
			if rchg {
				*dirty = true
			}
			if rk != "" && rtip != "" {
				setTooltipHover(rk, rtip, shellRectToRect(rrRect), nowMotion)
			}
		}
		if composerTrayHover(*mouseX, *mouseY) {
			*dirty = true
		}
		if _, lockChg := composerLockBarHover(*mouseX, *mouseY); lockChg {
			*dirty = true
		}
		if labelFilterPopoverHover(*mouseX, *mouseY) {
			*dirty = true
		}
		if convMorePopoverHover(*mouseX, *mouseY) {
			*dirty = true
		}
		if networkBannerHoverUpdate(*mouseX, *mouseY) {
			*dirty = true
		}
		if convListEmptyCTAHover(*mouseX, *mouseY) {
			*dirty = true
		}
		if welcomeCarouselHover(*mouseX, *mouseY) {
			*dirty = true
		}
		if globalSearch.hover(*mouseX, *mouseY) {
			*dirty = true
		}
		switch currentNavTab() {
		case TabContacts:
			if *mouseX >= navW && *mouseY >= titleH && (!globalSearch.active || *mouseX >= navEnd) {
				if contactsWorkspace.hoverAt(*mouseX, *mouseY) {
					*dirty = true
				}
			} else if contactsWorkspace.hoverAt(-1, -1) {
				*dirty = true
			}
		case TabCatalog:
			if catalogWorkspaceHover(*mouseX, *mouseY) {
				*dirty = true
			}
		case TabZCloud:
			if zcloudWorkspaceHover(*mouseX, *mouseY) {
				*dirty = true
			}
		case TabTodo, TabStarred:
			if todoWorkspaceHover(*mouseX, *mouseY) {
				*dirty = true
			}
		}
		if !isFullWidthNavTab(currentNavTab()) && (panel() || panelOverlay()) && rightPanelHover(*mouseX, *mouseY) {
			*dirty = true
		}
		if nextHover.zone == hoverTimelineBubble && nextHover.msg != "" && (nextHover.id == -4 || nextHover.id == -8) {
			timelineHoverGraceMsg = nextHover.msg
			timelineHoverGraceUntil = time.Now().Add(timelineHoverGraceMS * time.Millisecond)
		}
		if online != nil {
			online.notePresenceInteraction(time.Now())
		}
		if h != hovering || nextHover != uiHover {
			if nextHover.zone == hoverTimelineBubble && nextHover.msg != "" && nextHover.msg != timelineHoverGraceMsg {
				// Immediately drop previous bubble's grace when moving onto a different bubble.
				timelineHoverGraceMsg = nextHover.msg
				timelineHoverGraceUntil = time.Now().Add(timelineHoverGraceMS * time.Millisecond)
			} else if nextHover.zone != hoverTimelineBubble && nextHover.zone != hoverNone {
				timelineHoverGraceMsg = ""
				timelineHoverGraceUntil = time.Time{}
			}
			hovering = h
			uiHover = nextHover
			*dirty = true
		}
	case 0x401:
		if online != nil {
			online.notePresenceInteraction(time.Now())
		}
		mx, my := windowToLogicalPx(val(20)), windowToLogicalPx(val(24))
		if sheet != nil {
			sheet.entry.selecting = false
		}
		editor.selecting = false
		if quickEmojiSettingOpen() && ev[16] == 3 && crop == nil && modalTitle == "" && sheet == nil && !screenLock.open() {
			// The picker is a modal. Do not open a context menu on the chat behind it.
			break
		}
		if crop != nil && ev[16] == 3 {
			closeCrop()
			*dirty = true
			break
		}
		if mainPhotoOverlayOpen() && ev[16] == 3 {
			if photoViewerRightClick(mx, my) {
				syncTextInputRect()
				*dirty = true
			}
			break
		}
		if ev[16] == 3 && stickerSuggestions.visible && stickerSuggestions.current() && stickerSuggestionRect().contains(mx, my) {
			stickerSuggestionHide()
			*dirty = true
			break
		}
		if ev[16] == 3 && sheetRightClick(mx, my) {
			*dirty = true
			break
		}
		if ev[16] == 3 && inactiveChatAt(mx, my) {
			break
		}
		if ev[16] == 3 {
			noModalOrPop := !settingsModalOpen() && !shortcutsModalOpen() && !todoModalOpen() && !bizOverlayOpen() &&
				!userStatusPopoverOpen() && !bizToolsPopoverOpen() && !zcloudPopoverOpen() && !bankCardPopoverOpen()
			if noModalOrPop && !isFullWidthNavTab(currentNavTab()) {
				if inChatSearchRightClick(mx, my) {
					syncTextInputRect()
					*dirty = true
					break
				}
				// Filter label chip / popover label row right-click -> 6B-3 openFilterLabelContextMenu.
				if filter {
					for _, lh := range labelPopoverHits {
						if strings.HasPrefix(lh.key, "tag:") && lh.key != "tag:stranger" && lh.rect.contains(mx, my) {
							openFilterLabelContextMenu(strings.TrimPrefix(lh.key, "tag:"), mx, my)
							*dirty = true
							return true, false
						}
					}
				}
				shellRC := computeShellLayout(W, H, infoOpen)
				if (!isCompactLayout(W) || !compactShowChat) && !globalSearch.active && !contactsOnly && shellRC.LabelFilterBtn.contains(mx, my) {
					if groups != nil && groups.label != "" {
						openFilterLabelContextMenu(groups.label, mx, my)
						*dirty = true
						break
					}
				}
				// Right-click on Quick-Like button opens EMOJI_SETTING instead of draftMenu.
				if (!isCompactLayout(W) || compactShowChat) && !composerReadOnly() && !groups.picking() && composerShowQuickEmoji() {
					_, sendR := composerActionRects(chatLeft(), split(), H)
					if sendR.contains(mx, my) {
						openQuickEmojiSettingPopover(sendR)
						*dirty = true
						break
					}
				}
				if (panel() || panelOverlay()) && mx >= detailsLeft() && my >= titleH && rightPanelRightClick(mx, my) {
					syncTextInputRect()
					*dirty = true
					break
				}
				if timelinePinRightClick(mx, my) {
					syncTextInputRect()
					*dirty = true
					break
				}
			}
			openContext(mx, my)
			syncTextInputRect()
			*dirty = true
			break
		}
		if ev[16] == 1 {
			if !isFullWidthNavTab(currentNavTab()) && !settingsModalOpen() && !shortcutsModalOpen() && !todoModalOpen() && !bizOverlayOpen() {
				setChatHeaderPressed(mx, my, true)
			}
			clicks := int(ev[18])
			if clicks < 1 {
				clicks = 1
			}
			if !clickOpts(mx, my, clicks, currentShiftHeld()) {
				return false, true
			}
		}
		syncTextInputRect()
		*dirty = true
	case 0x402:
		setChatHeaderPressed(-1, -1, false)
		if floatingCallMouseUp() {
			*dirty = true
		}
		if mainPhotoOverlayOpen() && photoViewerMouseUp() {
			*dirty = true
		}
		if cropMouseUp(windowToLogicalPx(val(20)), windowToLogicalPx(val(24))) {
			*dirty = true
		}
		if voiceScrubEnd() {
			*dirty = true
		}
		if groups.picking() {
			groups.selection.dragEnd()
		}
		if timelineTextMouseUp(windowToLogicalPx(val(20)), windowToLogicalPx(val(24))) {
			*dirty = true
		}
		if sheet != nil {
			sheet.entry.selecting = false
		}
		editor.selecting = false
		dragging = false
	case 0x403:
		mx, my, ticks, pixels := mainWheel.read(ev, nil, *mouseX, *mouseY)
		*mouseX, *mouseY = mx, my
		// Existing modal controls consume discrete wheel ticks. Only the
		// conversation list and timeline use sub-tick pixel movement.
		if ticks == 0 && pixels == 0 {
			break
		}
		if mainPhotoOverlayOpen() {
			if photoViewerWheel(*mouseX, *mouseY, ticks) {
				*dirty = true
			}
			break
		}
		if crop != nil {
			break
		}
		if modalTitle != "" {
			modalOffset -= 3 * ticks
			*dirty = true
			break
		}
		if len(menuItems) > 0 {
			if chooser != nil {
				chooser.start -= ticks * 3
				chooser.show()
				*dirty = true
			} else if menuWheelScroll(*mouseX, *mouseY, ticks) {
				*dirty = true
			}
			break
		}
		if composerInlinePopoverWheel(*mouseX, *mouseY, ticks) {
			*dirty = true
			break
		}
		if composerTrayWheel(*mouseX, *mouseY, ticks) {
			*dirty = true
			break
		}
		if sheet != nil {
			if activeCall != nil && sheet == activeCall.screen && activeCall.scrollDevices(ticks) {
				*dirty = true
				break
			}
			sheet.scrollBy(-3 * ticks)
			*dirty = true
			break
		}
		if social != nil {
			social.scroll(-3 * ticks)
			*dirty = true
			break
		}
		if shortcutsModalOpen() {
			if shortcutsModalWheel(*mouseX, *mouseY, ticks) {
				*dirty = true
			}
			break
		}
		if settingsModalOpen() {
			if settingsModalWheel(*mouseX, *mouseY, ticks) {
				*dirty = true
			}
			break
		}
		if bizOverlayOpen() {
			if bizModalWheel(*mouseX, *mouseY, ticks) {
				*dirty = true
			}
			break
		}
		if todoModalOpen() {
			if todoModalWheel(*mouseX, *mouseY, ticks) {
				*dirty = true
			}
			break
		}
		if bankCardPopoverOpen() {
			if bankCardPopoverWheel(*mouseX, *mouseY, ticks) {
				*dirty = true
			}
			break
		}
		if userStatusPopoverOpen() || bizToolsPopoverOpen() || zcloudPopoverOpen() {
			break
		}
		if inChatSearchWheel(*mouseX, *mouseY, ticks, pixels) {
			*dirty = true
			break
		}
		if stickerSuggestionWheel(*mouseX, *mouseY, ticks) {
			*dirty = true
			break
		}
		if inactiveChatAt(*mouseX, *mouseY) {
			break
		}
		acknowledgeRestoredChatAt(*mouseX, *mouseY)
		switch currentNavTab() {
		case TabContacts:
			if globalSearch.active && *mouseX >= navW && *mouseX < navEnd && *mouseY >= titleH+searchH {
				if globalSearch.wheel(ticks) {
					*dirty = true
				}
			} else if *mouseX >= navEnd && *mouseY >= titleH+contactHeaderH {
				contactsWorkspace.scrollBy(-ticks)
				*dirty = true
			}
			break
		case TabCatalog:
			if catalogWorkspaceWheel(*mouseX, *mouseY, ticks) {
				*dirty = true
			}
			break
		case TabZCloud:
			if zcloudWorkspaceWheel(*mouseX, *mouseY, ticks) {
				*dirty = true
			}
			break
		case TabTodo, TabStarred:
			if (!isCompactLayout(W) || !compactShowChat) && *mouseX >= navW && *mouseX < convPaneRight() && *mouseY >= titleH {
				if todoWorkspaceWheel(*mouseX, *mouseY, ticks) {
					*dirty = true
				}
				break
			}
			if timelinePinWheel(*mouseX, *mouseY, ticks) {
				*dirty = true
				break
			}
			if (panel() || panelOverlay()) && *mouseX >= detailsLeft() && *mouseY >= titleH && rightPanelWheel(*mouseX, *mouseY, ticks) {
				*dirty = true
				break
			}
			if (!isCompactLayout(W) || compactShowChat) && *mouseX >= chatLeft() && *mouseX < split() && *mouseY >= H-composerInputHeight() && !composerReadOnly() && !groups.picking() && selected >= 0 {
				if currentDraft().wheelScroll(ticks) {
					*dirty = true
				}
				break
			}
			if groups != nil && selected >= 0 && (!isCompactLayout(W) || compactShowChat) && *mouseX >= chatLeft() && *mouseX < split() && *mouseY >= top && *mouseY < H-composerHeight() {
				groups.scrollWheelPixels(pixels)
				*dirty = true
			}
			break
		default:
			if timelinePinWheel(*mouseX, *mouseY, ticks) {
				*dirty = true
				break
			}
			bodyTop := mainContentTopY()
			chatTop := top + networkBannerHeight()
			convY := convListTopY()
			if (panel() || panelOverlay()) && *mouseX >= detailsLeft() && *mouseY >= bodyTop && rightPanelWheel(*mouseX, *mouseY, ticks) {
				*dirty = true
				break
			}
			if globalSearch.active && (!isCompactLayout(W) || !compactShowChat) && *mouseX >= navW && *mouseX < convPaneRight() && *mouseY >= bodyTop+searchH {
				if globalSearch.wheel(ticks) {
					*dirty = true
				}
				break
			}
			if (!isCompactLayout(W) || compactShowChat) && *mouseX >= chatLeft() && *mouseX < split() && *mouseY >= H-composerInputHeight() && !composerReadOnly() && !groups.picking() && selected >= 0 {
				if currentDraft().wheelScroll(ticks) {
					*dirty = true
				}
				break
			}
			if groups != nil && selected >= 0 && (!isCompactLayout(W) || compactShowChat) && *mouseX >= chatLeft() && *mouseX < split() && *mouseY >= chatTop && *mouseY < H-composerHeight() {
				groups.scrollWheelPixels(pixels)
				*dirty = true
			} else if (!isCompactLayout(W) || !compactShowChat) && *mouseX >= navW && *mouseX < convPaneRight() && *mouseY >= convY {
				offset = min(max(0, len(visibleRows())*rowH-H+convY), max(0, offset-pixels))
				*dirty = true
			}
		}
	}
	return true, false
}

func matchConfiguredHotkey(combo string, code int, ctrl, alt, shift bool) bool {
	combo = strings.TrimSpace(combo)
	if combo == "" || code < 32 || code > 126 {
		return false
	}
	var wantCtrl, wantAlt, wantShift bool
	var wantKey string
	for _, rawPart := range strings.Split(combo, "+") {
		part := strings.TrimSpace(rawPart)
		if part == "" {
			continue
		}
		switch strings.ToLower(part) {
		case "ctrl", "control":
			wantCtrl = true
		case "alt":
			wantAlt = true
		case "shift":
			wantShift = true
		default:
			wantKey = strings.ToUpper(part)
		}
	}
	if wantKey == "" || (!wantCtrl && !wantAlt) {
		return false
	}
	if ctrl != wantCtrl || alt != wantAlt || shift != wantShift {
		return false
	}
	return strings.ToUpper(string(rune(code))) == wantKey
}
