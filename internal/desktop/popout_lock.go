package desktop

// The main window shows the inactive-conversation view while its editor
// and timeline belong to another window. Only SDL accesses this context.
var childChatContext *popoutChatWindow

func selectedPopout() *popoutChatWindow {
	if childChatContext != nil || isPopoutChatRenderTarget() || len(popoutChats) == 0 || groups == nil || selected < 0 || selected >= len(groups.rows) {
		return nil
	}
	id := groups.rows[selected].ID
	for _, pc := range popoutChats {
		if pc != nil && pc.threadID == id && pc.sub != nil && !pc.sub.closing {
			return pc
		}
	}
	return nil
}

func inactiveChatAt(x, y int) bool {
	return len(popoutChats) > 0 && !isFullWidthNavTab(currentNavTab()) &&
		(!isCompactLayout(W) || compactShowChat) && x >= chatLeft() && x < split() &&
		y >= mainContentTopY() && y < H && !panelOverlay() && !selectedBlocked() && selectedPopout() != nil
}

const (
	inactiveFocus = iota + 1
	inactiveHere
	inactiveBack
)

type inactiveChatLayout struct {
	image, child, here, back shellRect
}

func inactiveChatGeometry() inactiveChatLayout {
	left, top := chatLeft(), mainContentTopY()
	w, h := max(1, split()-left), H-top
	var g inactiveChatLayout
	if isCompactLayout(W) {
		g.back = shellRect{left + 5, top + 5, min(w-10, 258), 38}
		top += 46
		h -= 46
	}
	imgW := max(0, min(380, min(w-28, (h-178)*948/688)))
	imgH := imgW * 688 / 948
	mid := left + w/2
	y := top + max(0, (h-imgH-156)/2-40)
	g.image = shellRect{mid - imgW/2, y, imgW, imgH}
	buttonW := max(1, min(w-24, 285))
	g.child = shellRect{mid - buttonW/2, y + imgH + 66, buttonW, 40}
	g.here = shellRect{g.child.X, g.child.Y + 50, buttonW, 40}
	return g
}

func (g inactiveChatLayout) action(x, y int) int {
	switch {
	case g.child.contains(x, y):
		return inactiveFocus
	case g.here.contains(x, y):
		return inactiveHere
	case g.back.W > 0 && g.back.contains(x, y):
		return inactiveBack
	}
	return 0
}

func drawInactiveChat() {
	p := theme
	left, top := chatLeft(), mainContentTopY()
	w := split() - left
	mid := left + w/2
	hits, reactionHits = nil, nil
	timelineReplyRect = rect{}
	resetChatHeaderRects()
	fill(left, top, w, H-top, p.tile)
	clipPush(left, top, w, H-top)
	defer clipPop()
	g := inactiveChatGeometry()
	if g.back.W > 0 {
		str(g.back.X+8, g.back.Y+19, 15, "‹  Quay về danh sách hội thoại", p.fg, 1)
	}
	im := g.image
	if im.W > 0 {
		drawPCAsset("multi-window-unactive", im.X, im.Y, im.W, im.H)
	}
	lines := wrapLines("Hội thoại này đang được mở tại cửa sổ riêng", max(1, w-24), 14, 0, 2)
	for i, line := range lines {
		center(mid, im.Y+im.H+19+i*22, 14, line, p.fg, 0)
	}
	b := g.child
	box(b.X, b.Y, b.W, b.H, 5, p.accent)
	if uiHover.zone == hoverInactiveChat && uiHover.id == inactiveFocus {
		boxAlpha(b.X, b.Y, b.W, b.H, 5, 0, 22)
	}
	center(mid, b.Y+20, 15, trim("Hiển thị tại cửa sổ riêng", max(1, b.W-8), 15, 1), white, 1)
	b = g.here
	if uiHover.zone == hoverInactiveChat && uiHover.id == inactiveHere {
		box(b.X, b.Y, b.W, b.H, 5, p.line)
	}
	center(mid, b.Y+20, 15, "Hiển thị tại đây", p.fg, 1)
}

func clickInactiveChat(x, y int) bool {
	if !inactiveChatAt(x, y) {
		return false
	}
	pc := selectedPopout()
	switch inactiveChatGeometry().action(x, y) {
	case inactiveFocus:
		pc.comp.focus = "draft"
		openPopoutChat(pc.threadID)
	case inactiveHere:
		closePopoutChat(pc)
		focus = "draft"
	case inactiveBack:
		compactShowChat = false
		focus = ""
	}
	return true
}

func takeSelectedComposer(pc *popoutChatWindow) {
	if pc.slot != selected {
		return
	}
	composerTyping.stopForSwitch()
	closeAllComposerPopovers()
	stickerSuggestionHide()
	pc.comp.draft, pc.comp.editor, pc.comp.replyTo = draft, editor, replyTo
	pc.comp.composerTray, pc.comp.linkPrev, pc.comp.rtfBar = composerTray, composerLinkPrev, rtfBar
	draft, editor, replyTo = "", draftEditor{}, nil
	composerTray, composerLinkPrev, rtfBar = composerMediaTrayState{hoverIdx: -1}, composerLinkPreviewState{}, rtfToolsState{}
	hits, reactionHits = nil, nil
	if focus == "draft" {
		focus = ""
	}
	infoOpen = false
	popoutMainDirty = true
}

func returnSelectedComposer(pc *popoutChatWindow) {
	if childChatContext != nil || groups == nil || selected < 0 || selected >= len(groups.rows) || groups.rows[selected].ID != pc.threadID {
		return
	}
	draft, editor, replyTo = pc.comp.draft, pc.comp.editor, pc.comp.replyTo
	composerTray, composerLinkPrev, rtfBar = pc.comp.composerTray, pc.comp.linkPrev, pc.comp.rtfBar
	hits, reactionHits = nil, nil
}
