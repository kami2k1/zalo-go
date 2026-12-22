package main

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

const (
	titleH             = pcTitleBarH
	networkBannerH     = 32
	rowH               = pcConvRowPitch
	listY              = titleH + searchH + pcFilterBarH
	syncV2BannerH      = 28
	composerH          = pcComposerBarH + composerInputMinH // 90px baseline (40px bar + 50px single-line input)
	top                = titleH + headerH
	compactBreakpointW = 880
)

type mainNavTab uint8

const (
	TabMessages mainNavTab = iota
	TabContacts
	TabTodo
	TabStarred
	TabCatalog
	TabZCloud
)

var (
	activeNavTab     = TabMessages
	compactShowChat  bool
	enableTodoNavTab bool
	navPopover       string
	convMoreMenuOpen bool
	navLastMsgClick  time.Time
)

func currentNavTab() mainNavTab {
	if activeNavTab == TabContacts && !contactsOnly {
		activeNavTab = TabMessages
	} else if activeNavTab == TabMessages && contactsOnly {
		activeNavTab = TabContacts
	}
	return activeNavTab
}

func setActiveNavTab(tab mainNavTab) {
	prev := currentNavTab()
	activeNavTab = tab
	contactsOnly = tab == TabContacts
	if prev == TabContacts && tab != TabContacts && contactsWorkspace != nil {
		contactsWorkspace.close()
	}
	if tab == TabContacts && contactsWorkspace != nil {
		contactsWorkspace.onActivate()
	}
}

func switchMainNavTabByName(tab string) {
	navPopover = ""
	closeGlobalSearch()
	switch strings.ToLower(strings.TrimSpace(tab)) {
	case "contacts":
		compactShowChat = false
		setActiveNavTab(TabContacts)
	case "todo":
		setActiveNavTab(TabTodo)
	case "starred":
		setActiveNavTab(TabStarred)
	case "catalog":
		compactShowChat = false
		setActiveNavTab(TabCatalog)
	case "zcloud":
		compactShowChat = false
		setActiveNavTab(TabZCloud)
	default:
		setActiveNavTab(TabMessages)
	}
}

func isFullWidthNavTab(tab mainNavTab) bool {
	return tab == TabContacts || tab == TabCatalog || tab == TabZCloud
}

func isDockedSidebarNavTab(tab mainNavTab) bool {
	return tab == TabTodo || tab == TabStarred
}

func showTodoNavTab() bool { return enableTodoNavTab }

func init() {
	switchMainNavTab = switchMainNavTabByName
	headerCompactBackFn = func() bool {
		if isPopoutChatRenderTarget() {
			return false
		}
		return isCompactLayout(W) && compactShowChat
	}
	headerCompactBackClickFn = func() {
		compactShowChat = false
		infoOpen = false
	}
}

func isCompactLayout(w int) bool { return w <= compactBreakpointW }

func convPaneWidth() int {
	if isCompactLayout(W) {
		return max(pcConvListW, W-navW)
	}
	return pcConvListW
}

func convPaneRight() int { return navW + convPaneWidth() }

func chatLeft() int {
	if isPopoutChatRenderTarget() {
		return 0
	}
	if isCompactLayout(W) && compactShowChat {
		return navW
	}
	return navEnd
}

func shadeAlpha(light, dark uint8) uint8 {
	if theme == night {
		return dark
	}
	return light
}

// icoAlpha renders a zalo-font icon at 1:1 physical pixels with custom alpha modulation.
func icoAlpha(name string, x, y, sz int, c uint32, a uint8) {
	if a == 0 {
		return
	}
	if a == 255 {
		ico(name, x, y, sz, c)
		return
	}
	v, ok := icons[name]
	if !ok {
		panic("Missing icon " + name)
	}
	t := lettersFor(string(v), 2, sz, c, 0, false)
	if t == nil || t.id == 0 {
		return
	}
	if api.SetTextureAlphaMod != nil {
		check(api.SetTextureAlphaMod(t.id, a))
	}
	scale := currentDPIScale()
	px := int(math.Round(float64(x)*scale)) - t.pw/2
	py := int(math.Round(float64(y)*scale)) - t.ph/2
	t.drawPhysical(px, py, c)
	if api.SetTextureAlphaMod != nil {
		check(api.SetTextureAlphaMod(t.id, 255))
	}
}

type syncV2BannerInfo struct {
	active   bool
	label    string
	kind     string // "transfer", "background", "preload"
	tone     string // "syncing", "waiting", "paused", "success", "error"
	progress int    // 0..100 when actively transferring
	cta      string // optional right-side action text (e.g. "Thử lại", "Xem")
}

var (
	syncBannerRect         shellRect
	networkBannerRect      shellRect
	networkBannerRetryRect shellRect
	networkBannerHover     bool
	emptyListCTARect       shellRect
	emptyListCTAHovered    bool
)

func networkBannerActive() bool {
	return live && connectionDown.Load()
}

func networkBannerHeight() int {
	if networkBannerActive() {
		return networkBannerH
	}
	return 0
}

func mainContentTopY() int {
	if isPopoutChatRenderTarget() {
		return titleH
	}
	return titleH + networkBannerHeight()
}

func convListTopY() int {
	return listY + networkBannerHeight() + syncV2BannerHeight()
}

func drawNetworkDisconnectBanner() {
	networkBannerRect = shellRect{}
	networkBannerRetryRect = shellRect{}
	if !networkBannerActive() {
		return
	}
	p := theme
	bx, by, bw, bh := navW, titleH, max(0, W-navW), networkBannerH
	if bw <= 0 {
		return
	}
	networkBannerRect = shellRect{X: bx, Y: by, W: bw, H: bh}
	fill(bx, by, bw, bh, p.warnBg)
	fill(bx, by+bh-1, bw, 1, p.borderWarn)

	msg := "Không có kết nối internet. Vui lòng kiểm tra lại kết nối của máy tính"
	retryLabel := "Thử lại"
	retryW := width(retryLabel, pcFontFootnote, 1) + 18
	showRetry := bw >= 340
	maxTextW := bw - 44
	if showRetry {
		maxTextW -= retryW + 20
	}
	maxTextW = max(60, maxTextW)
	shown := trim(msg, maxTextW, pcFontSmall, 0)
	tw := width(shown, pcFontSmall, 0)
	totalW := 24 + tw
	startX := bx + (bw-totalW)/2
	if showRetry && startX+totalW > bx+bw-retryW-20 {
		startX = bx + 16
	}
	cy := by + bh/2
	ico("Connection_Lost_24_Line", startX+10, cy, 20, p.warning)
	str(startX+26, cy, pcFontSmall, shown, p.fg, 0)

	if showRetry {
		rrBtn := shellRect{X: bx + bw - retryW - 12, Y: by + (bh-22)/2, W: retryW, H: 22}
		networkBannerRetryRect = rrBtn
		bg := p.bg
		if networkBannerHover {
			bg = p.hover
		}
		box(rrBtn.X, rrBtn.Y, rrBtn.W, rrBtn.H, 4, bg)
		strokeBoxAlpha(rrBtn.X, rrBtn.Y, rrBtn.W, rrBtn.H, 4, p.borderWarn, 180)
		center(rrBtn.cx(), rrBtn.cy(), pcFontFootnote, retryLabel, p.fg, 1)
	}
}

func networkBannerClick(x, y int) bool {
	if !networkBannerActive() || !networkBannerRect.contains(x, y) {
		return false
	}
	if networkBannerRetryRect.contains(x, y) {
		if groups != nil {
			syncSelected()
		}
		wakeUI()
	}
	return true
}

func networkBannerHoverUpdate(x, y int) bool {
	next := networkBannerActive() && networkBannerRetryRect.contains(x, y)
	if next != networkBannerHover {
		networkBannerHover = next
		return true
	}
	return false
}

func currentSyncV2Banner() syncV2BannerInfo {
	if online == nil {
		return syncV2BannerInfo{}
	}
	if mgr := existingPhoneTransferForNetwork(online); mgr != nil {
		snap := mgr.Snapshot()
		if isActiveTransferState(snap.State) {
			label, _, tone := transferActivityText(snap, mgr.IsMobileIdle())
			cta := ""
			if snap.State == TransferWaitingConfirm {
				label, cta = "Xác nhận trên điện thoại", "Xem"
			}
			return syncV2BannerInfo{active: true, label: label, kind: "transfer", tone: tone, progress: snap.ProgressPercent, cta: cta}
		}
		if !mgr.BannerDismissed() {
			switch snap.State {
			case TransferCompleted:
				label := "Đồng bộ tin nhắn thành công"
				if snap.Mode == ModePCBackupUpload {
					label = "Sao lưu tin nhắn thành công"
				}
				return syncV2BannerInfo{active: true, label: label, kind: "transfer", tone: "success"}
			case TransferAckPending:
				return syncV2BannerInfo{active: true, label: "Chờ hoàn tất đồng bộ tin nhắn", kind: "transfer", tone: "waiting", cta: "Hoàn tất"}
			case TransferFailed:
				label := "Đồng bộ không thành công"
				if snap.Mode == ModePCBackupUpload {
					label = "Sao lưu không thành công"
				}
				return syncV2BannerInfo{active: true, label: label, kind: "transfer", tone: "error", cta: "Thử lại"}
			}
		}
	}
	if online.background.stop != nil {
		b := &online.background
		label := "Đang đồng bộ lịch sử nhóm..."
		if b.progress.Total > 0 {
			label = fmt.Sprintf("Đang đồng bộ nhóm… %d/%d", b.progress.Completed, b.progress.Total)
		}
		return syncV2BannerInfo{active: true, label: label, kind: "background", tone: "syncing"}
	}
	if online.preloading || online.directory.loading != nil {
		label := "Đang mở lịch sử trên máy…"
		percent := 0
		if p := online.reloadProgress.Load(); online.preloading && p != nil {
			label, percent = p.heading()
		}
		return syncV2BannerInfo{active: true, label: label, kind: "preload", tone: "syncing", progress: percent, cta: "Xem"}
	}
	if time.Now().Before(online.reloadBannerUntil) {
		if p := online.reloadProgress.Load(); p != nil && p.complete {
			tone := "success"
			if p.failed > 0 {
				tone = "error"
			}
			return syncV2BannerInfo{active: true, label: p.stage, kind: "preload", tone: tone, cta: "Chi tiết"}
		}
	}
	return syncV2BannerInfo{}
}

func syncV2BannerHeight() int {
	if currentSyncV2Banner().active {
		return syncV2BannerH
	}
	return 0
}

// shellRect is an axis-aligned rectangle in logical or scaled pixels used by
// the Zalo PC main shell and login shell geometry models.
type shellRect struct {
	X, Y, W, H int
}

func (r shellRect) contains(x, y int) bool {
	return r.W > 0 && r.H > 0 && x >= r.X && x < r.X+r.W && y >= r.Y && y < r.Y+r.H
}
func (r shellRect) cx() int     { return r.X + r.W/2 }
func (r shellRect) cy() int     { return r.Y + r.H/2 }
func (r shellRect) right() int  { return r.X + r.W }
func (r shellRect) bottom() int { return r.Y + r.H }

func scaleShellPx(px, dpiPct int) int {
	if dpiPct <= 0 || dpiPct == 100 {
		return px
	}
	return int(math.Round(float64(px) * float64(dpiPct) / 100.0))
}

func scaleShellRect(r shellRect, dpiPct int) shellRect {
	if dpiPct <= 0 || dpiPct == 100 {
		return r
	}
	x0 := scaleShellPx(r.X, dpiPct)
	y0 := scaleShellPx(r.Y, dpiPct)
	x1 := scaleShellPx(r.X+r.W, dpiPct)
	y1 := scaleShellPx(r.Y+r.H, dpiPct)
	return shellRect{X: x0, Y: y0, W: max(0, x1-x0), H: max(0, y1-y0)}
}

// shellLayout captures exact Zalo PC main shell geometry extracted from
// compact-app-pc.*.css and compact-app-pc.pretty.js.
type shellLayout struct {
	W, H, DPIPct    int
	CompactMode     bool
	CompactShowChat bool
	PanelDocked     bool
	PanelOverlay    bool
	SplitX          int

	TitleBar            shellRect
	NetworkBanner       shellRect
	LockBtn             shellRect
	MinBtn              shellRect
	MaxBtn              shellRect
	CloseBtn            shellRect
	NavRail             shellRect
	SelfAvatar          shellRect
	NavMessages         shellRect
	NavContacts         shellRect
	NavTodo             shellRect
	NavSettings         shellRect
	NavTools            shellRect
	NavScreenshot       shellRect
	NavCloud            shellRect
	NavZCloud           shellRect
	NavOverflow         shellRect
	NavDividerY         int
	ConvPane            shellRect
	SearchBar           shellRect
	SearchField         shellRect
	SearchClearBtn      shellRect
	CloseSearchBtn      shellRect
	AddFriendBtn        shellRect
	CreateGroupBtn      shellRect
	FilterBar           shellRect
	PriorityTab         shellRect
	OtherTab            shellRect
	LabelFilterBtn      shellRect
	LabelFilterClearBtn shellRect
	MoreFilterBtn       shellRect
	FilterPopup         shellRect
	MorePopup           shellRect
	ConvList            shellRect
	ChatHeader          shellRect
	HeaderAvatar        shellRect
	HeaderAddBtn        shellRect
	HeaderVoiceBtn      shellRect
	HeaderVideoBtn      shellRect
	HeaderSearchBtn     shellRect
	HeaderInfoBtn       shellRect
	Timeline            shellRect
	Composer            shellRect
	ComposerToolbar     shellRect
	ComposerInput       shellRect
	EmojiBtn            shellRect
	SendBtn             shellRect
	RightPanel          shellRect
	RightHeader         shellRect
	RightAvatar         shellRect
	RightActions        [3]shellRect
	RightMedia          [8]shellRect
	RightViewAll        shellRect
}

func computeFilterPillWidth() (pillW int, labelText string, active bool) {
	if groups != nil {
		labelText, active = groups.filterPillSummary(unread)
	} else if unread {
		labelText, active = "Chưa đọc", true
	} else {
		labelText, active = "Phân loại", false
	}
	if active {
		tw := width(labelText, pcFontSmall, 1)
		pillW = min(140, max(72, tw+32))
		return pillW, labelText, true
	}
	tw := width(labelText, pcFontSmall, 0)
	pillW = min(140, max(82, tw+28))
	return pillW, labelText, false
}

func computeShellLayout(w, h int, info bool) shellLayout {
	compact := isCompactLayout(w)
	docked := info && w >= 1190
	overlay := info && w < 1190
	splitX := w
	if docked {
		splitX = w - rightW
	}
	detX := w - rightW
	bannerH := networkBannerHeight()
	contentY := titleH + bannerH
	listTop := listY + bannerH
	chatTop := top + bannerH
	compH := composerHeightFor(w, h)
	bottom := h - compH
	mediaY := chatTop + 349

	convW := pcConvListW
	if compact {
		convW = max(pcConvListW, w-navW)
	}
	convR := navW + convW
	chatX := navEnd
	if compact {
		chatX = navW
	}

	navX := (navW - pcNavIconBox) / 2
	navMsg := shellRect{navX, pcNavAvatarH + (navH-pcNavIconBox)/2, pcNavIconBox, pcNavIconBox}
	navContacts := shellRect{navX, pcNavAvatarH + navH + (navH-pcNavIconBox)/2, pcNavIconBox, pcNavIconBox}
	var navTodo shellRect
	topBottom := navContacts.bottom()
	if showTodoNavTab() {
		navTodo = shellRect{navX, pcNavAvatarH + 2*navH + (navH-pcNavIconBox)/2, pcNavIconBox, pcNavIconBox}
		topBottom = navTodo.bottom()
	}

	// Bottom stack with exact 12px bottom padding (pcNavBottomPad):
	// Settings cy=h-40, Tools cy=h-96, Screenshot cy=h-152,
	// Divider at y=h-188 (BELOW Cloud của tôi & ABOVE Screenshot),
	// Cloud của tôi cy=h-224, zCloud cy=h-280.
	setCY := h - pcNavBottomPad - navH/2
	toolsCY := setCY - navH
	shotCY := toolsCY - navH
	divY := h - 188
	cloudCY := h - 224
	zcloudCY := h - 280

	navSettings := shellRect{navX, setCY - pcNavIconBox/2, pcNavIconBox, pcNavIconBox}
	navTools := shellRect{navX, toolsCY - pcNavIconBox/2, pcNavIconBox, pcNavIconBox}
	navShot := shellRect{navX, shotCY - pcNavIconBox/2, pcNavIconBox, pcNavIconBox}
	navCloud := shellRect{navX, cloudCY - pcNavIconBox/2, pcNavIconBox, pcNavIconBox}
	navZCloud := shellRect{navX, zcloudCY - pcNavIconBox/2, pcNavIconBox, pcNavIconBox}
	var navOverflow shellRect
	if h < 540 || navZCloud.Y < topBottom+16 {
		// Fold overflowing bottom storage items into overflow "..." button above divider.
		navZCloud = shellRect{}
		if navCloud.Y < topBottom+16 {
			navCloud = shellRect{}
			navOverflow = shellRect{navX, shotCY - navH - pcNavIconBox/2, pcNavIconBox, pcNavIconBox}
			if navOverflow.Y < topBottom+8 {
				navOverflow = shellRect{navX, topBottom + 8, pcNavIconBox, pcNavIconBox}
			}
			divY = 0
		} else {
			// Keep Cloud or replace top slot with overflow so user can reach zCloud + Cloud.
			navOverflow = navCloud
			navCloud = shellRect{}
		}
	}

	// Search bar dynamic width: idle 232px + Add/Group; active 244px + "Đóng" (64x32).
	sy := contentY + (searchH-fieldH)/2
	activeSrch := searchActive()
	closeSearchBtn := shellRect{convR - pcSearchPadX - 64, sy, 64, fieldH}
	addFriendBtn := shellRect{convR - pcSearchPadX - 30 - 7 - 30, contentY + (searchH-pcSearchBtnSz)/2, pcSearchBtnSz, pcSearchBtnSz}
	createGroupBtn := shellRect{convR - pcSearchPadX - 30, contentY + (searchH-pcSearchBtnSz)/2, pcSearchBtnSz, pcSearchBtnSz}
	fieldW := max(120, addFriendBtn.X-8-(navW+pcSearchPadX))
	if activeSrch {
		fieldW = max(120, closeSearchBtn.X-4-(navW+pcSearchPadX))
	}
	searchField := shellRect{navW + pcSearchPadX, sy, fieldW, fieldH}
	searchClear := shellRect{searchField.right() - 26, sy + 4, 24, 24}

	// Filter bar: Ưu tiên | Khác (20px gap) when PriorityOtherSplit is enabled, or single Tất cả tab when OFF.
	// ZERO standalone funnel icon!
	splitTabs := settingsUI.prefs.PriorityOtherSplit
	priLabel := "Ưu tiên"
	if !splitTabs {
		priLabel = "Tất cả"
	}
	priW := width(priLabel, pcFontBody, 1)
	if priW <= 0 {
		priW = 49
	}
	othW := width("Khác", pcFontBody, 1)
	if othW <= 0 {
		othW = 34
	}
	priX := navW + 16
	othX := priX + priW + 20
	priTab := shellRect{priX, contentY + searchH, priW + 10, pcFilterBarH}
	var othTab shellRect
	tabRightEdge := priTab.right()
	if splitTabs {
		othTab = shellRect{othX - 10, contentY + searchH, othW + 20, pcFilterBarH}
		tabRightEdge = othTab.right()
	}
	moreBtn := shellRect{convR - 16 - 24, contentY + searchH + (pcFilterBarH-pcFilterPillH)/2, 24, pcFilterPillH}
	pillW, _, pillActive := computeFilterPillWidth()
	maxPillW := max(68, min(140, moreBtn.X-4-(tabRightEdge+4)))
	if pillW > maxPillW {
		pillW = maxPillW
	}
	labelBtn := shellRect{moreBtn.X - 4 - pillW, contentY + searchH + (pcFilterBarH-pcFilterPillH)/2, pillW, pcFilterPillH}
	var labelClearBtn shellRect
	if pillActive {
		labelClearBtn = shellRect{labelBtn.right() - 20, labelBtn.Y + 2, 18, 20}
	}
	popW := 268
	popX := max(navW+8, min(convR-8-popW, labelBtn.right()-popW))
	popH := labelFilterPopoverHeight()
	filterPopup := shellRect{popX, listTop + 2, popW, popH}
	morePopW := 196
	morePopX := max(navW+8, convR-8-morePopW)
	morePopH := convMorePopoverHeight()
	morePopup := shellRect{morePopX, listTop + 2, morePopW, morePopH}

	var netBanner shellRect
	if bannerH > 0 {
		netBanner = shellRect{navW, titleH, max(0, w-navW), bannerH}
	}

	l := shellLayout{
		W:                   w,
		H:                   h,
		DPIPct:              100,
		CompactMode:         compact,
		CompactShowChat:     compact && compactShowChat,
		PanelDocked:         docked,
		PanelOverlay:        overlay,
		SplitX:              splitX,
		TitleBar:            shellRect{navW, 0, max(0, w-navW), titleH},
		NetworkBanner:       netBanner,
		LockBtn:             shellRect{w - 4*pcTitleBtnW, 0, pcTitleBtnW, titleH},
		MinBtn:              shellRect{w - 3*pcTitleBtnW, 0, pcTitleBtnW, titleH},
		MaxBtn:              shellRect{w - 2*pcTitleBtnW, 0, pcTitleBtnW, titleH},
		CloseBtn:            shellRect{w - pcTitleBtnW, 0, pcTitleBtnW, titleH},
		NavRail:             shellRect{0, 0, navW, h},
		SelfAvatar:          shellRect{(navW - avaL) / 2, pcNavAvatarTop, avaL, avaL},
		NavMessages:         navMsg,
		NavContacts:         navContacts,
		NavTodo:             navTodo,
		NavSettings:         navSettings,
		NavTools:            navTools,
		NavScreenshot:       navShot,
		NavCloud:            navCloud,
		NavZCloud:           navZCloud,
		NavOverflow:         navOverflow,
		NavDividerY:         divY,
		ConvPane:            shellRect{navW, contentY, convW, max(0, h-contentY)},
		SearchBar:           shellRect{navW, contentY, convW, searchH},
		SearchField:         searchField,
		SearchClearBtn:      searchClear,
		CloseSearchBtn:      closeSearchBtn,
		AddFriendBtn:        addFriendBtn,
		CreateGroupBtn:      createGroupBtn,
		FilterBar:           shellRect{navW, contentY + searchH, convW, pcFilterBarH},
		PriorityTab:         priTab,
		OtherTab:            othTab,
		LabelFilterBtn:      labelBtn,
		LabelFilterClearBtn: labelClearBtn,
		MoreFilterBtn:       moreBtn,
		FilterPopup:         filterPopup,
		MorePopup:           morePopup,
		ConvList:            shellRect{navW, listTop, convW, max(0, h-listTop)},
		ChatHeader:          shellRect{chatX, contentY, max(0, splitX-chatX), headerH},
		HeaderAvatar:        shellRect{chatX + pcHeaderPadX, contentY + (headerH-avaL)/2, avaL, avaL},
		HeaderAddBtn:        shellRect{splitX - 208, contentY + (headerH-pcBtnMdH)/2, pcBtnMdH, pcBtnMdH},
		HeaderVoiceBtn:      shellRect{splitX - 168, contentY + (headerH-pcBtnMdH)/2, pcBtnMdH, pcBtnMdH},
		HeaderVideoBtn:      shellRect{splitX - 128, contentY + (headerH-pcBtnMdH)/2, pcBtnMdH, pcBtnMdH},
		HeaderSearchBtn:     shellRect{splitX - 88, contentY + (headerH-pcBtnMdH)/2, pcBtnMdH, pcBtnMdH},
		HeaderInfoBtn:       shellRect{splitX - 48, contentY + (headerH-pcBtnMdH)/2, pcBtnMdH, pcBtnMdH},
		Timeline:            shellRect{chatX, chatTop, max(0, splitX-chatX), max(0, bottom-chatTop)},
		Composer:            shellRect{chatX, bottom, max(0, splitX-chatX), compH},
		ComposerToolbar:     shellRect{chatX, bottom, max(0, splitX-chatX), pcComposerBarH},
		ComposerInput:       shellRect{chatX, bottom + pcComposerBarH, max(0, splitX-chatX), max(0, compH-pcComposerBarH)},
		EmojiBtn:            shellRect{splitX - 12 - composerActionBtnSz - composerActionBtnGap - composerActionBtnSz, h - composerInputPadY - composerActionBtnSz, composerActionBtnSz, composerActionBtnSz},
		SendBtn:             shellRect{splitX - 12 - composerActionBtnSz, h - composerInputPadY - composerActionBtnSz, composerActionBtnSz, composerActionBtnSz},
		RightPanel:          shellRect{detX, contentY, rightW, max(0, h-contentY)},
		RightHeader:         shellRect{detX, contentY, rightW, headerH},
		RightAvatar:         shellRect{detX + (rightW-pcAvaXL)/2, chatTop + 14, pcAvaXL, pcAvaXL},
		RightViewAll:        shellRect{detX + 16, mediaY + 218, rightW - 32, pcBtnMdH},
	}
	for i := 0; i < 3; i++ {
		xx := detX + 68 + i*104
		l.RightActions[i] = shellRect{xx - pcInfoToolW/2, chatTop + 114, pcInfoToolW, pcInfoToolH}
	}
	for j := 0; j < 8; j++ {
		l.RightMedia[j] = shellRect{detX + 16 + j%4*79, mediaY + 51 + j/4*79, 72, 72}
	}
	return l
}

func computeScaledShellLayout(w, h, dpiPct int, info bool) shellLayout {
	l := computeShellLayout(w, h, info)
	if dpiPct <= 0 || dpiPct == 100 {
		return l
	}
	l.DPIPct = dpiPct
	l.W = scaleShellPx(l.W, dpiPct)
	l.H = scaleShellPx(l.H, dpiPct)
	l.SplitX = scaleShellPx(l.SplitX, dpiPct)
	l.NavDividerY = scaleShellPx(l.NavDividerY, dpiPct)
	l.TitleBar = scaleShellRect(l.TitleBar, dpiPct)
	l.NetworkBanner = scaleShellRect(l.NetworkBanner, dpiPct)
	l.LockBtn = scaleShellRect(l.LockBtn, dpiPct)
	l.MinBtn = scaleShellRect(l.MinBtn, dpiPct)
	l.MaxBtn = scaleShellRect(l.MaxBtn, dpiPct)
	l.CloseBtn = scaleShellRect(l.CloseBtn, dpiPct)
	l.NavRail = scaleShellRect(l.NavRail, dpiPct)
	l.SelfAvatar = scaleShellRect(l.SelfAvatar, dpiPct)
	l.NavMessages = scaleShellRect(l.NavMessages, dpiPct)
	l.NavContacts = scaleShellRect(l.NavContacts, dpiPct)
	l.NavTodo = scaleShellRect(l.NavTodo, dpiPct)
	l.NavSettings = scaleShellRect(l.NavSettings, dpiPct)
	l.NavTools = scaleShellRect(l.NavTools, dpiPct)
	l.NavScreenshot = scaleShellRect(l.NavScreenshot, dpiPct)
	l.NavCloud = scaleShellRect(l.NavCloud, dpiPct)
	l.NavZCloud = scaleShellRect(l.NavZCloud, dpiPct)
	l.NavOverflow = scaleShellRect(l.NavOverflow, dpiPct)
	l.ConvPane = scaleShellRect(l.ConvPane, dpiPct)
	l.SearchBar = scaleShellRect(l.SearchBar, dpiPct)
	l.SearchField = scaleShellRect(l.SearchField, dpiPct)
	l.SearchClearBtn = scaleShellRect(l.SearchClearBtn, dpiPct)
	l.CloseSearchBtn = scaleShellRect(l.CloseSearchBtn, dpiPct)
	l.AddFriendBtn = scaleShellRect(l.AddFriendBtn, dpiPct)
	l.CreateGroupBtn = scaleShellRect(l.CreateGroupBtn, dpiPct)
	l.FilterBar = scaleShellRect(l.FilterBar, dpiPct)
	l.PriorityTab = scaleShellRect(l.PriorityTab, dpiPct)
	l.OtherTab = scaleShellRect(l.OtherTab, dpiPct)
	l.LabelFilterBtn = scaleShellRect(l.LabelFilterBtn, dpiPct)
	l.LabelFilterClearBtn = scaleShellRect(l.LabelFilterClearBtn, dpiPct)
	l.MoreFilterBtn = scaleShellRect(l.MoreFilterBtn, dpiPct)
	l.FilterPopup = scaleShellRect(l.FilterPopup, dpiPct)
	l.MorePopup = scaleShellRect(l.MorePopup, dpiPct)
	l.ConvList = scaleShellRect(l.ConvList, dpiPct)
	l.ChatHeader = scaleShellRect(l.ChatHeader, dpiPct)
	l.HeaderAvatar = scaleShellRect(l.HeaderAvatar, dpiPct)
	l.HeaderAddBtn = scaleShellRect(l.HeaderAddBtn, dpiPct)
	l.HeaderVoiceBtn = scaleShellRect(l.HeaderVoiceBtn, dpiPct)
	l.HeaderVideoBtn = scaleShellRect(l.HeaderVideoBtn, dpiPct)
	l.HeaderSearchBtn = scaleShellRect(l.HeaderSearchBtn, dpiPct)
	l.HeaderInfoBtn = scaleShellRect(l.HeaderInfoBtn, dpiPct)
	l.Timeline = scaleShellRect(l.Timeline, dpiPct)
	l.Composer = scaleShellRect(l.Composer, dpiPct)
	l.ComposerToolbar = scaleShellRect(l.ComposerToolbar, dpiPct)
	l.ComposerInput = scaleShellRect(l.ComposerInput, dpiPct)
	l.EmojiBtn = scaleShellRect(l.EmojiBtn, dpiPct)
	l.SendBtn = scaleShellRect(l.SendBtn, dpiPct)
	l.RightPanel = scaleShellRect(l.RightPanel, dpiPct)
	l.RightHeader = scaleShellRect(l.RightHeader, dpiPct)
	l.RightAvatar = scaleShellRect(l.RightAvatar, dpiPct)
	l.RightViewAll = scaleShellRect(l.RightViewAll, dpiPct)
	for i := range l.RightActions {
		l.RightActions[i] = scaleShellRect(l.RightActions[i], dpiPct)
	}
	for i := range l.RightMedia {
		l.RightMedia[i] = scaleShellRect(l.RightMedia[i], dpiPct)
	}
	return l
}

// loginShellLayout mirrors login-startup.f32c58b63b6f4273a8a4.css QR login card
// geometry (420x644 default window, 40px login titlebar, 250x250 QR v2 frame,
// 264x264 r=24 expired overlay mask, 96x96 scanned avatar confirmation).
type loginShellLayout struct {
	W, H, DPIPct int
	TitleBar     shellRect
	MenuBtn      shellRect
	MinBtn       shellRect
	CloseBtn     shellRect
	Logo         shellRect
	QRFrame      shellRect
	QRImage      shellRect
	QRMask       shellRect
	ReloadCircle shellRect
	ScannedAva   shellRect
	Instructions shellRect
}

func computeLoginShellLayout(w, h, dpiPct int) loginShellLayout {
	if w <= 0 {
		w = 420
	}
	if h <= 0 {
		h = 644
	}
	cx := w / 2
	qrX := cx - pcLoginQRBox/2
	qrY := 204
	instrW := min(pcLoginInstrMaxW, max(0, w-2*pcLoginPadX))
	l := loginShellLayout{
		W:            w,
		H:            h,
		DPIPct:       100,
		TitleBar:     shellRect{0, 0, w, pcLoginTitleH},
		MenuBtn:      shellRect{0, 0, pcLoginTitleH, pcLoginTitleH},
		MinBtn:       shellRect{w - 2*pcLoginWinBtnW, 0, pcLoginWinBtnW, pcLoginWinBtnH},
		CloseBtn:     shellRect{w - pcLoginWinBtnW, 0, pcLoginWinBtnW, pcLoginWinBtnH},
		Logo:         shellRect{cx - pcLoginLogoW/2, 100, pcLoginLogoW, pcLoginLogoH},
		QRFrame:      shellRect{qrX, qrY, pcLoginQRBox, pcLoginQRBox},
		QRImage:      shellRect{cx - pcLoginQRImg/2, qrY + (pcLoginQRBox-pcLoginQRImg)/2, pcLoginQRImg, pcLoginQRImg},
		QRMask:       shellRect{cx - pcLoginQRMask/2, qrY - (pcLoginQRMask-pcLoginQRBox)/2, pcLoginQRMask, pcLoginQRMask},
		ReloadCircle: shellRect{cx - pcLoginReloadSz/2, qrY + (pcLoginQRBox-pcLoginReloadSz)/2, pcLoginReloadSz, pcLoginReloadSz},
		ScannedAva:   shellRect{cx - pcLoginScanAva/2, 232, pcLoginScanAva, pcLoginScanAva},
		Instructions: shellRect{cx - instrW/2, 508, instrW, 88},
	}
	if dpiPct <= 0 || dpiPct == 100 {
		return l
	}
	l.DPIPct = dpiPct
	l.W = scaleShellPx(l.W, dpiPct)
	l.H = scaleShellPx(l.H, dpiPct)
	l.TitleBar = scaleShellRect(l.TitleBar, dpiPct)
	l.MenuBtn = scaleShellRect(l.MenuBtn, dpiPct)
	l.MinBtn = scaleShellRect(l.MinBtn, dpiPct)
	l.CloseBtn = scaleShellRect(l.CloseBtn, dpiPct)
	l.Logo = scaleShellRect(l.Logo, dpiPct)
	l.QRFrame = scaleShellRect(l.QRFrame, dpiPct)
	l.QRImage = scaleShellRect(l.QRImage, dpiPct)
	l.QRMask = scaleShellRect(l.QRMask, dpiPct)
	l.ReloadCircle = scaleShellRect(l.ReloadCircle, dpiPct)
	l.ScannedAva = scaleShellRect(l.ScannedAva, dpiPct)
	l.Instructions = scaleShellRect(l.Instructions, dpiPct)
	return l
}

var infoCollapsed = map[string]bool{}

func isInfoSectionCollapsed(section string) bool {
	return infoCollapsed[section]
}

func toggleInfoSection(section string) {
	infoCollapsed[section] = !infoCollapsed[section]
}

type thread struct {
	name, preview, when string
	photo, count        int
	tag                 uint32
	pending             bool
}

var people = []thread{
	{"Ăn vặt hội", "Bạn: Thế mới hay đó, ai mà dám làm t…", "Hôm qua", 1, 12, 0, false},
	{"My Phan", "Xem giúp mình report này đi", "Vài giây", 5, 0, 0, true},
	{"Tiến Nguyễn", "Chưa xong nữa", "Vài giây", 2, 0, 0, true},
	{"Giang Ngô", "Ok nha, cuối tuần gặp", "1 phút", 0, 0, pcLabelColors[4], false},
	{"Hưng Đàm", "Em vào được rồi nhé chị", "12 phút", 4, 0, 0, false},
	{"Thu Đông", "10 điểm", "20 phút", 3, 0, 0, false},
	{"Phong Nguyễn", "Đừng dẫn mấy đứa nhỏ ra", "1 giờ", 6, 0, 0, false},
	{"Thông tin quản lý", "Jacob: Thứ sáu này họp", "1 giờ", 12, 5, pcLabelColors[2], false},
	{"[Zed] Marketing team", "Thành: Dạ thanks anh", "5 giờ", 10, 7, pcLabelColors[3], false},
	{"Xuân Tùng", "Để mình review nha, có gì báo lại với", "Hôm qua", 9, 0, 0, false},
	{"Diệp Chi", "Cho mình xin địa chỉ với nhé", "Hôm qua", 8, 0, 0, false},
	{"Gia đình", "Mẹ: Mai về ăn cơm nha con", "T. Hai", 14, 6, 0, false},
}

func visibleRows() []int {
	if groups != nil {
		return groups.visible()
	}
	var result []int
	for i, v := range people {
		if unread && !v.pending {
			continue
		}
		if query != "" && !strings.Contains(strings.ToLower(v.name), strings.ToLower(query)) {
			continue
		}
		result = append(result, i)
	}
	return result
}
func panel() bool {
	if isPopoutChatRenderTarget() {
		return false
	}
	if selected < 0 || selected >= len(people) {
		return false
	}
	return (groups == nil || local != nil || live && len(people) > 0) && infoOpen && W >= 1190
}
func panelOverlay() bool {
	if isPopoutChatRenderTarget() {
		return false
	}
	if selected < 0 || selected >= len(people) {
		return false
	}
	return groups != nil && len(people) > 0 && W < 1190 && infoOpen && (local != nil || live)
}
func detailsLeft() int { return W - rightW }
func split() int {
	if isPopoutChatRenderTarget() {
		return W
	}
	if panel() {
		return W - rightW
	}
	return W
}
func shade(a, b uint32) uint32 {
	if theme == night {
		return b
	}
	return a
}

func isSelectedDirect() bool {
	if groups != nil && selected >= 0 && selected < len(groups.rows) {
		return groups.rows[selected].Direct
	}
	if selected >= 0 && selected < len(people) {
		return people[selected].count == 0
	}
	return true
}

func isCloudThreadSlot(i int) bool {
	if groups == nil || i < 0 || i >= len(groups.rows) {
		return false
	}
	id := groups.rows[i].ID
	if online != nil && online.c != nil && isCloudOfMeThread(online.c, id) {
		return true
	}
	return i < len(people) && isCloudOfMeTitle(people[i].name)
}

func threadLabelName(i int) string {
	if groups == nil || i < 0 || i >= len(groups.rows) {
		return ""
	}
	if name, _, ok := groups.conversationLabelChip(groups.rows[i].ID); ok {
		return name
	}
	return ""
}

func folderUnreadCounts() (priorityUnread, otherUnread uint64) {
	p, o, _ := folderUnreadSummary()
	return p, o
}

func folderUnreadSummary() (priorityUnread, otherUnread uint64, otherAllMuted bool) {
	if groups == nil {
		for _, v := range people {
			if v.pending {
				priorityUnread++
			}
		}
		return priorityUnread, 0, false
	}
	otherHasUnmuted := false
	for _, r := range groups.rows {
		if r.Left || hiddenChat(r.ID) {
			continue
		}
		cnt := r.Unread
		if cnt == 0 && r.MarkOnly {
			cnt = 1
		}
		if cnt == 0 {
			continue
		}
		if groups.otherChat(r.ID) {
			otherUnread += cnt
			if !r.Muted && (online == nil || !online.isMuted(r.ID)) {
				otherHasUnmuted = true
			}
		} else {
			priorityUnread += cnt
		}
	}
	return priorityUnread, otherUnread, otherUnread > 0 && !otherHasUnmuted
}

func hasHiddenUnread() bool {
	if groups == nil {
		return false
	}
	for _, r := range groups.rows {
		if hiddenChat(r.ID) && (r.Unread > 0 || r.MarkOnly) {
			return true
		}
	}
	return false
}

func pendingContactRequestsCount() int {
	n := 0
	if contactsWorkspace != nil {
		n += contactsWorkspace.unreadFriendReqCount()
		n += contactsWorkspace.unreadGroupInvitesCount()
	} else if online != nil {
		n += len(online.friendRequests)
	}
	return n
}

func hasFailedOutboxFor(id model.ID) bool {
	if online == nil || id.IsEmpty() {
		return false
	}
	for _, item := range online.outbox {
		if item.op.id == id && (item.failed || item.state == deliveryFailed) {
			return true
		}
	}
	return false
}

// navUnreadLabel formats the Zalo PC left-rail counter (maxCount = 5 -> "5+").
func navUnreadLabel(n uint64) string {
	if n == 0 {
		return ""
	}
	if n > 5 {
		return "5+"
	}
	return strconv.FormatUint(n, 10)
}

func unreadBadgeGlyph(n uint64) string {
	switch {
	case n == 1:
		return "1_24_Line"
	case n == 2:
		return "2_24_Line"
	case n == 3:
		return "3_24_Line"
	case n == 4:
		return "4_24_Line"
	case n == 5:
		return "5_24_Line"
	case n > 5:
		return "5_Plus_24_Line"
	default:
		return ""
	}
}

// The local Zalo icon font has special 1..5+ glyphs. Material Icons does
// not, so use the text face for counters in a stock community build.
func drawUnreadNumber(n uint64, icon string, cx, cy, size int, ink uint32) {
	if fontFiles[2] == "fonts/MaterialIcons-Regular.ttf" {
		center(cx, cy, 11, navUnreadLabel(n), ink, 1)
		return
	}
	ico(icon, cx, cy, size, ink)
}

// drawNavUnreadBadge anchors the Messages unread badge inside the 48x48 .mmi-icon-wr pill
// ([8..56]): (34, 102, 16, 16) for 1..5 and (30, 102, 23, 16) for 5+ with 2px state-matched outline.
func drawNavUnreadBadge(n uint64, outlineColor uint32) {
	ic := unreadBadgeGlyph(n)
	if ic == "" {
		return
	}
	p := theme
	x, w := 34, badgeH
	if n > 5 {
		x, w = 30, 23
	}
	y := 102
	cy := y + badgeH/2
	box(x-pcNavUnreadOutline, y-pcNavUnreadOutline, w+2*pcNavUnreadOutline, badgeH+2*pcNavUnreadOutline, (badgeH+2*pcNavUnreadOutline)/2, outlineColor)
	box(x, y, w, badgeH, badgeH/2, p.badgeRed)
	drawUnreadNumber(n, ic, x+w/2, cy, 16, p.onColor)
}

// drawNavDotBadge renders the 10x10 Contacts red dot anchored at (38, 161) with 2px state-matched outline.
func drawNavDotBadge(x, y int, outlineColor uint32) {
	p := theme
	box(x-pcNavUnreadOutline, y-pcNavUnreadOutline, pcBadgeDotLg+2*pcNavUnreadOutline, pcBadgeDotLg+2*pcNavUnreadOutline, (pcBadgeDotLg+2*pcNavUnreadOutline)/2, outlineColor)
	circle(x, y, pcBadgeDotLg, p.badgeRed)
}

// drawNavContactsNewBadge renders the upstream Zalo PC Contacts rail "N" red pill
// (compact-app-pc.pretty.js:502478 unreadCount: y ? "N" : 0) anchored at (34, 158).
func drawNavContactsNewBadge(outlineColor uint32) {
	p := theme
	x, y, w := 34, 158, badgeH
	box(x-pcNavUnreadOutline, y-pcNavUnreadOutline, w+2*pcNavUnreadOutline, badgeH+2*pcNavUnreadOutline, (badgeH+2*pcNavUnreadOutline)/2, outlineColor)
	box(x, y, w, badgeH, badgeH/2, p.badgeRed)
	center(x+w/2, y+badgeH/2, pcFont10, "N", p.onColor, 1)
}

// drawConvUnreadBadge renders the Zalo PC conversation-list unread badge using unreadBadgeFor:
// 10px dot for manual mark-as-unread only (MarkOnly), or 16px count pill ("1".."5", "5+") for real unread.
func drawConvUnreadBadge(info unreadBadgeInfo, rightX, cy int) int {
	if info.Kind == unreadBadgeNone {
		return 0
	}
	p := theme
	bg := p.badgeRed
	if info.Muted {
		bg = p.badgeMuted
	}
	if info.Kind == unreadBadgeDot {
		circle(rightX-pcBadgeDotLg, cy-pcBadgeDotLg/2, pcBadgeDotLg, bg)
		return pcBadgeDotLg
	}
	w := badgeH
	if info.Count > zaloPCMaxUnreadBadge {
		w = 23
	}
	box(rightX-w, cy-badgeH/2, w, badgeH, badgeH/2, bg)
	if ic := unreadBadgeGlyph(info.Count); ic != "" {
		drawUnreadNumber(info.Count, ic, rightX-w/2, cy, 14, p.onColor)
	}
	return w
}

func user(i, x, y, d int) {
	if i < 0 || i >= len(people) {
		return
	}
	p := theme
	t := people[i]
	isCloud := isCloudThreadSlot(i)
	if live {
		var row inbox.Row
		var rowID, link string
		if groups != nil && i < len(groups.rows) {
			row = groups.rows[i]
			rowID = row.ID.String()
			link = conversationAvatar(row)
		}
		if link != "" && photos != nil && photos.showOwner(rowID, link, x, y, d) {
			circleStroke(x, y, d, p.borderAlpha.rgb, p.borderAlpha.a)
			return
		}
		if isCloud {
			circle(x, y, d, p.btnPrimary)
			ico(cloudOfMeIconForOnline(true), x+d/2, y+d/2, max(16, d*56/100), p.onColor)
			circleStroke(x, y, d, p.borderAlpha.rgb, p.borderAlpha.a)
			return
		}
		// 2x2 group member avatar collage when group lacks a custom avatar.
		if !row.Direct && link == "" && len(row.MemberAvatars) >= 2 && d >= 32 {
			s := d / 2
			for j := 0; j < 4; j++ {
				xx, yy := x+j%2*s, y+j/2*s
				if j == 3 && (row.Members > 4 || len(row.MemberAvatars) < 4) {
					box(xx, yy, s, s, s/2, p.tile)
					label := strconv.Itoa(max(row.Members, len(row.MemberAvatars)))
					if row.Members > 99 {
						label = "99+"
					}
					center(xx+s/2, yy+s/2, max(10, s/2-1), label, p.fg, 1)
				} else if j < len(row.MemberAvatars) && photos != nil && photos.showOwner(rowID+":m"+strconv.Itoa(j), row.MemberAvatars[j], xx, yy, s) {
					// rendered real member photo
				} else {
					drawFallbackAvatar(rowID+":m"+strconv.Itoa(j), t.name, xx, yy, s)
				}
				circleStroke(xx, yy, s, p.bg, 255)
			}
			return
		}
		drawFallbackAvatar(rowID, t.name, x, y, d)
		circleStroke(x, y, d, p.borderAlpha.rgb, p.borderAlpha.a)
		return
	}
	if isCloud {
		circle(x, y, d, p.btnPrimary)
		ico(cloudOfMeIconForOnline(true), x+d/2, y+d/2, max(16, d*56/100), p.onColor)
		circleStroke(x, y, d, p.borderAlpha.rgb, p.borderAlpha.a)
		return
	}
	if t.count == 0 {
		avatar(t.photo, x, y, d)
		circleStroke(x, y, d, p.borderAlpha.rgb, p.borderAlpha.a)
		return
	}
	s := d / 2
	for j := 0; j < 4; j++ {
		xx, yy := x+j%2*s, y+j/2*s
		if j == 3 {
			box(xx, yy, s, s, s/2, p.tile)
			center(xx+s/2, yy+s/2, max(10, s/2), strconv.Itoa(t.count), p.fg, 1)
		} else {
			avatar((t.photo+j+2)%16, xx, yy, s)
		}
		circleStroke(xx, yy, s, p.bg, 255)
	}
}

func drawConvAvatarOverlays(i, ax, ay, d int, rowBg uint32) {
	if groups == nil || i < 0 || i >= len(groups.rows) {
		return
	}
	r := groups.rows[i]
	p := theme
	if r.Blocked {
		bx, by := ax+d-15, ay+d-15
		circle(bx, by, 16, rowBg)
		ico("Block_24_Line", bx+8, by+8, 12, p.err)
		return
	}
	if isThreadOARow(r) && isThreadOAVerifiedRow(r) {
		bx, by := ax+d-15, ay+d-15
		if !drawPCAsset("Verified_24_Filled.svg", bx, by, 16, 16) {
			circle(bx, by, 16, 0xf59300)
			ico("check", bx+8, by+8, 9, white)
		}
		return
	}
	if r.Direct && r.Friend && r.Online {
		dx, dy := ax+d-11, ay+d-11
		circle(dx-2, dy-2, 14, rowBg)
		circle(dx, dy, 10, p.onlineDot)
	}
}

func scene() {
	frame++
	evict()
	p := theme
	check(api.SetRenderDrawColor(renderer, uint8(p.bg>>16), uint8(p.bg>>8), uint8(p.bg), 255))
	check(api.RenderClear(renderer))
	if screenLock.open() {
		screenLock.draw()
		syncTextInputRect()
		return
	}
	drawTitleBar()
	nav()
	drawNetworkDisconnectBanner()
	bodyTop := mainContentTopY()
	bodyH := max(0, H-bodyTop)
	curTab := currentNavTab()
	switch curTab {
	case TabContacts:
		drawLeftSearchBar(pcConvListW)
		contactsWorkspace.drawMainShell(navW, bodyTop, W-navW, bodyH)
		if globalSearch.active {
			drawInlineSearchPane(navW, bodyTop+searchH, pcConvListW, max(0, H-bodyTop-searchH))
			drawGlobalSearchEmptyOverlay(navW, bodyTop+searchH, pcConvListW, max(0, H-bodyTop-searchH))
			fill(navEnd-1, bodyTop, 1, bodyH, p.line)
		}
	case TabCatalog:
		drawCatalogWorkspace(navW, bodyTop, W-navW, bodyH)
	case TabZCloud:
		drawZCloudWorkspace(navW, bodyTop, W-navW, bodyH)
	case TabTodo, TabStarred:
		if isCompactLayout(W) {
			if compactShowChat {
				chat()
			} else {
				drawTodoWorkspace(navW, bodyTop, max(pcConvListW, W-navW), bodyH)
			}
		} else {
			drawTodoWorkspace(navW, bodyTop, pcConvListW, bodyH)
			chat()
		}
		if !selectedBlocked() && (!isCompactLayout(W) || compactShowChat) && (panel() || panelOverlay()) {
			if panelOverlay() {
				scrimX := chatLeft()
				tint(scrimX, bodyTop, W-scrimX, bodyH, p.scrim.rgb, p.scrim.a)
				fill(detailsLeft(), bodyTop, rightW, bodyH, p.bg)
			}
			drawRightPanel(detailsLeft(), bodyTop, rightW, bodyH)
			if panelOverlay() {
				ico("Close_24_Line", W-24, bodyTop+headerH/2, 18, p.fg)
			}
		}
	default:
		if isCompactLayout(W) {
			if compactShowChat {
				chat()
			} else {
				list()
			}
		} else {
			list()
			chat()
		}
		if !selectedBlocked() && (!isCompactLayout(W) || compactShowChat) && (panel() || panelOverlay()) {
			if panelOverlay() {
				scrimX := chatLeft()
				tint(scrimX, bodyTop, W-scrimX, bodyH, p.scrim.rgb, p.scrim.a)
				fill(detailsLeft(), bodyTop, rightW, bodyH, p.bg)
			}
			drawRightPanel(detailsLeft(), bodyTop, rightW, bodyH)
			if panelOverlay() {
				ico("Close_24_Line", W-24, bodyTop+headerH/2, 18, p.fg)
			}
		}
	}
	if filter {
		drawLabelFilterPopover()
	}
	if convMoreMenuOpen {
		drawConvMorePopover()
	}
	drawDragDropOverlays()
	drawComposerInlinePopovers()
	drawOverlays()
	drawInChatSearchEmptyPanel()
	if online != nil {
		online.alerts.draw()
	}
	if crop != nil && crop.overlay == nil {
		crop.draw()
	}
	if mainPhotoOverlayOpen() {
		if v := currentPhoto(); v != nil {
			v.draw()
		}
	}
	drawFloatingCallWidgets()
	syncTextInputRect()
}

func titlebarUnfocusedInk(p palette) uint32 {
	if p == night {
		return 0x595b5c
	}
	return 0xa0a2a4
}

func drawTitleBar() {
	p := theme
	shell := computeShellLayout(W, H, infoOpen)
	fill(navW, 0, W-navW, titleH, p.titleBar)
	ink := p.fg
	if !windowFocused {
		ink = titlebarUnfocusedInk(p)
	}
	title := "Zalo"
	if !live {
		title = "Zalo - Trúc Nguyễn"
	}
	if groups != nil {
		title = groups.summary
		if live {
			if profileName != "" {
				title = "Zalo - " + profileName
			} else {
				title = "Zalo"
			}
		}
	}
	str(navW+16, titleH/2, pcFontFootnote, trim(title, max(40, W-navW-4*pcTitleBtnW-24), pcFontFootnote, 1), ink, 1)

	// 1. Titlebar Padlock button (🔒, 52x24, hidden when screenLock is active).
	if !screenLock.open() {
		if uiHover.zone == hoverTitleBtn && uiHover.id == 0 {
			fill(shell.LockBtn.X, shell.LockBtn.Y, shell.LockBtn.W, shell.LockBtn.H, p.tileHover)
		}
		ico("Lock_24_Line", shell.LockBtn.cx(), shell.LockBtn.cy(), pcTitleIconSz, ink)
	}
	// 2. Minimize (—, 52x24).
	if uiHover.zone == hoverTitleBtn && uiHover.id == 1 {
		fill(shell.MinBtn.X, shell.MinBtn.Y, shell.MinBtn.W, shell.MinBtn.H, p.tileHover)
	}
	ico("Minus_24_Line", shell.MinBtn.cx(), shell.MinBtn.cy(), pcTitleIconSz, ink)
	// 3. Maximize / Restore (unmax: Minimize_24_Line single □; max: Maximize_24_Line double ❐).
	isMax := windowMaximized
	if !sdlWindowLive && win != 0 && api.GetWindowFlags != nil {
		isMax = api.GetWindowFlags(win)&sdlWindowFlagMaximized != 0
	}
	maxIcon := "Minimize_24_Line"
	if isMax {
		maxIcon = "Maximize_24_Line"
	}
	if uiHover.zone == hoverTitleBtn && uiHover.id == 2 {
		fill(shell.MaxBtn.X, shell.MaxBtn.Y, shell.MaxBtn.W, shell.MaxBtn.H, p.tileHover)
	}
	ico(maxIcon, shell.MaxBtn.cx(), shell.MaxBtn.cy(), pcTitleIconSz, ink)
	// 4. Close (×, 52x24, --R60 badgeRed hover + white glyph).
	closeInk := ink
	if uiHover.zone == hoverTitleBtn && uiHover.id == 3 {
		fill(shell.CloseBtn.X, shell.CloseBtn.Y, shell.CloseBtn.W, shell.CloseBtn.H, p.badgeRed)
		closeInk = p.onColor
	}
	ico("Close_24_Line", shell.CloseBtn.cx(), shell.CloseBtn.cy(), pcTitleIconSz, closeInk)
}

// --- Inline Phân loại ▾ Multi-Select Popover & Conv ... Action Popover (P4A-04, P4A-05, P4A-06) ---

type filterPopoverHit struct {
	rect    shellRect
	key     string
	onClick func()
}

type filterPopoverLabelItem struct {
	key   string
	name  string
	color uint32
}

var (
	labelPopoverHits     []filterPopoverHit
	labelPopoverHoverKey string
	convMoreHits         []filterPopoverHit
	convMoreHoverKey     string
)

func labelFilterPopoverItems() []filterPopoverLabelItem {
	if groups != nil && (online != nil || live) {
		acct := groups.accountLabels()
		out := make([]filterPopoverLabelItem, 0, len(acct))
		for _, l := range acct {
			text := resolveLabelText(l)
			if l.ID <= 0 || text == "" {
				continue
			}
			out = append(out, filterPopoverLabelItem{
				key:   labelKey(l),
				name:  text,
				color: parseLabelColor(l.Color),
			})
		}
		return out
	}
	out := make([]filterPopoverLabelItem, 0, len(labelNames))
	for i, name := range labelNames {
		c := uint32(0x0068ff)
		if i < len(labelColors) {
			c = labelColors[i]
		}
		out = append(out, filterPopoverLabelItem{key: name, name: name, color: c})
	}
	return out
}

func labelFilterPopoverHeight() int {
	items := labelFilterPopoverItems()
	// Padding top/bot (12) + Status header (26) + 2 radios (72) + sep (9)
	// + Tag header (26) + N labels + 1 stranger (36*(N+1)) + sep (9) + Manage footer (40).
	h := 12 + 26 + 72 + 9 + 26 + (len(items)+1)*36 + 9 + 40
	return min(max(220, h), max(220, H-listY-16))
}

func buildLabelFilterPopoverHits() (shellRect, []filterPopoverHit) {
	shell := computeShellLayout(W, H, infoOpen)
	pop := shell.FilterPopup
	var out []filterPopoverHit
	y := pop.Y + 6 + 26 // after top padding + "Theo trạng thái" header
	out = append(out, filterPopoverHit{
		rect: shellRect{pop.X + 6, y, pop.W - 12, 36},
		key:  "status:all",
		onClick: func() {
			unread = false
			offset = 0
			if groups != nil {
				groups.filter()
			}
		},
	})
	y += 36
	out = append(out, filterPopoverHit{
		rect: shellRect{pop.X + 6, y, pop.W - 12, 36},
		key:  "status:unread",
		onClick: func() {
			unread = true
			offset = 0
			if groups != nil {
				groups.filter()
			}
		},
	})
	y += 36 + 9 + 26 // sep + "Theo thẻ phân loại" header
	footerH := 40
	maxListBottom := pop.bottom() - footerH - 9
	for _, it := range labelFilterPopoverItems() {
		item := it
		if y+36 > maxListBottom {
			break
		}
		out = append(out, filterPopoverHit{
			rect: shellRect{pop.X + 6, y, pop.W - 12, 36},
			key:  "tag:" + item.key,
			onClick: func() {
				if groups != nil {
					groups.toggleLabel(item.key)
				}
			},
		})
		y += 36
	}
	if y+36 <= maxListBottom {
		out = append(out, filterPopoverHit{
			rect: shellRect{pop.X + 6, y, pop.W - 12, 36},
			key:  "tag:stranger",
			onClick: func() {
				if groups != nil {
					groups.toggleStrangerOnly()
				}
			},
		})
	}
	footerY := pop.bottom() - footerH
	out = append(out, filterPopoverHit{
		rect: shellRect{pop.X + 6, footerY, pop.W - 12, footerH - 4},
		key:  "manage",
		onClick: func() {
			filter = false
			if online != nil || live {
				manageAccountLabels(-1)
			} else {
				labelMenu(-1)
			}
		},
	})
	return pop, out
}

func drawLabelFilterPopover() {
	p := theme
	pop, built := buildLabelFilterPopoverHits()
	labelPopoverHits = built

	shadowBox(pop.X, pop.Y, pop.W, pop.H, pcMenuR, shadowOverlay)
	box(pop.X, pop.Y, pop.W, pop.H, pcMenuR, p.bg)
	strokeBoxAlpha(pop.X, pop.Y, pop.W, pop.H, pcMenuR, p.borderAlpha.rgb, p.borderAlpha.a)

	curY := pop.Y + 6
	str(pop.X+14, curY+13, pcFontFootnote, "Theo trạng thái", p.sub, 1)
	curY += 26

	drawRadioRow := func(key, label string, selected bool) {
		r := shellRect{pop.X + 6, curY, pop.W - 12, 36}
		if labelPopoverHoverKey == key {
			box(r.X, r.Y, r.W, r.H, pcMenuItemR, p.hover)
		}
		radioIcon, radioColor := "radio-unchecked", p.label
		if selected {
			radioIcon, radioColor = "radio-checked", p.accent
		}
		ico(radioIcon, pop.X+22, curY+18, 16, radioColor)
		str(pop.X+40, curY+18, pcFontBody, label, p.fg, 0)
		curY += 36
	}
	drawRadioRow("status:all", "Tất cả", !unread)
	drawRadioRow("status:unread", "Chưa đọc", unread)

	fill(pop.X+12, curY+4, pop.W-24, 1, p.dividerBold)
	curY += 9
	str(pop.X+14, curY+13, pcFontFootnote, "Theo thẻ phân loại", p.sub, 1)
	curY += 26

	footerH := 40
	maxListBottom := pop.bottom() - footerH - 9
	for _, it := range labelFilterPopoverItems() {
		if curY+36 > maxListBottom {
			break
		}
		key := "tag:" + it.key
		r := shellRect{pop.X + 6, curY, pop.W - 12, 36}
		if labelPopoverHoverKey == key {
			box(r.X, r.Y, r.W, r.H, pcMenuItemR, p.hover)
		}
		checked := groups != nil && groups.hasLabelSelected(it.key)
		cbIcon, cbColor := "sq-checkbox-unchecked", p.label
		if checked {
			cbIcon, cbColor = "sq-checkbox-checked", p.accent
		}
		ico(cbIcon, pop.X+22, curY+18, 16, cbColor)
		tagCol := it.color
		if tagCol == 0 {
			tagCol = p.accent
		}
		ico("Tag_24_Filled", pop.X+44, curY+18, 16, tagCol)
		str(pop.X+62, curY+18, pcFontBody, trim(it.name, pop.W-76, pcFontBody, 0), p.fg, 0)
		curY += 36
	}
	if curY+36 <= maxListBottom {
		r := shellRect{pop.X + 6, curY, pop.W - 12, 36}
		if labelPopoverHoverKey == "tag:stranger" {
			box(r.X, r.Y, r.W, r.H, pcMenuItemR, p.hover)
		}
		checked := groups != nil && groups.strangerOnly
		cbIcon, cbColor := "sq-checkbox-unchecked", p.label
		if checked {
			cbIcon, cbColor = "sq-checkbox-checked", p.accent
		}
		ico(cbIcon, pop.X+22, curY+18, 16, cbColor)
		ico("Stranger_24_Filled", pop.X+44, curY+18, 16, p.label)
		str(pop.X+62, curY+18, pcFontBody, trim("Tin nhắn từ người lạ", pop.W-76, pcFontBody, 0), p.fg, 0)
	}

	footerY := pop.bottom() - footerH
	fill(pop.X+12, footerY-5, pop.W-24, 1, p.dividerBold)
	fr := shellRect{pop.X + 6, footerY, pop.W - 12, footerH - 4}
	if labelPopoverHoverKey == "manage" {
		box(fr.X, fr.Y, fr.W, fr.H, pcMenuItemR, p.hover)
	}
	center(pop.cx(), fr.cy(), pcFontBody, "Quản lý thẻ phân loại", p.fg, 1)
}

func labelFilterPopoverClick(x, y int) bool {
	if !filter {
		return false
	}
	pop, built := buildLabelFilterPopoverHits()
	labelPopoverHits = built
	if !pop.contains(x, y) {
		filter = false
		labelPopoverHoverKey = ""
		return true
	}
	for _, h := range built {
		if h.rect.contains(x, y) {
			if h.onClick != nil {
				h.onClick()
			}
			return true
		}
	}
	return true
}

func labelFilterPopoverHover(x, y int) bool {
	if !filter {
		if labelPopoverHoverKey != "" {
			labelPopoverHoverKey = ""
			return true
		}
		return false
	}
	_, built := buildLabelFilterPopoverHits()
	next := ""
	for _, h := range built {
		if h.rect.contains(x, y) {
			next = h.key
			break
		}
	}
	if next != labelPopoverHoverKey {
		labelPopoverHoverKey = next
		return true
	}
	return false
}

func convMorePopoverHeight() int {
	rows := 1
	if online != nil || live {
		rows = 2
	}
	return 12 + rows*pcMenuItemH
}

func buildConvMorePopoverHits() (shellRect, []filterPopoverHit) {
	shell := computeShellLayout(W, H, infoOpen)
	pop := shell.MorePopup
	var out []filterPopoverHit
	y := pop.Y + 6
	out = append(out, filterPopoverHit{
		rect: shellRect{pop.X + 6, y, pop.W - 12, pcMenuItemH},
		key:  "more:mark-read",
		onClick: func() {
			convMoreMenuOpen = false
			other := groups != nil && groups.other
			markFolderRead(other)
		},
	})
	y += pcMenuItemH
	if online != nil || live {
		out = append(out, filterPopoverHit{
			rect: shellRect{pop.X + 6, y, pop.W - 12, pcMenuItemH},
			key:  "more:broadcast",
			onClick: func() {
				convMoreMenuOpen = false
				openBroadcastModal()
			},
		})
	}
	return pop, out
}

func drawConvMorePopover() {
	p := theme
	pop, built := buildConvMorePopoverHits()
	convMoreHits = built
	shadowBox(pop.X, pop.Y, pop.W, pop.H, pcMenuR, shadowOverlay)
	box(pop.X, pop.Y, pop.W, pop.H, pcMenuR, p.bg)
	strokeBoxAlpha(pop.X, pop.Y, pop.W, pop.H, pcMenuR, p.borderAlpha.rgb, p.borderAlpha.a)

	labels := []struct {
		key, text string
	}{
		{"more:mark-read", "Đánh dấu đã đọc"},
	}
	if online != nil || live {
		labels = append(labels, struct{ key, text string }{"more:broadcast", "Gửi tin đồng thời"})
	}
	y := pop.Y + 6
	for _, item := range labels {
		r := shellRect{pop.X + 6, y, pop.W - 12, pcMenuItemH}
		if convMoreHoverKey == item.key {
			box(r.X, r.Y, r.W, r.H, pcMenuItemR, p.hover)
		}
		str(pop.X+16, y+pcMenuItemH/2, pcFontBody, item.text, p.fg, 0)
		y += pcMenuItemH
	}
}

func convMorePopoverClick(x, y int) bool {
	if !convMoreMenuOpen {
		return false
	}
	pop, built := buildConvMorePopoverHits()
	convMoreHits = built
	if !pop.contains(x, y) {
		convMoreMenuOpen = false
		convMoreHoverKey = ""
		return true
	}
	for _, h := range built {
		if h.rect.contains(x, y) {
			if h.onClick != nil {
				h.onClick()
			}
			return true
		}
	}
	return true
}

func convMorePopoverHover(x, y int) bool {
	if !convMoreMenuOpen {
		if convMoreHoverKey != "" {
			convMoreHoverKey = ""
			return true
		}
		return false
	}
	_, built := buildConvMorePopoverHits()
	next := ""
	for _, h := range built {
		if h.rect.contains(x, y) {
			next = h.key
			break
		}
	}
	if next != convMoreHoverKey {
		convMoreHoverKey = next
		return true
	}
	return false
}

func nav() {
	p := theme
	shell := computeShellLayout(W, H, infoOpen)
	fill(0, 0, navW, H, p.nav)
	if p == night {
		fill(navW-1, 0, 1, H, p.borderSubtle)
	}

	// Self account avatar (.nav__tabs__zalo: 48x48 centered at y=32, 1px ring, NO green online dot!).
	avaX, avaY := shell.SelfAvatar.X, shell.SelfAvatar.Y
	if live {
		if photos == nil || !photos.showOwner("self", profileAvatar, avaX, avaY, avaL) {
			if strings.TrimSpace(profileName) != "" {
				drawFallbackAvatar("self", profileName, avaX, avaY, avaL)
			} else {
				circle(avaX, avaY, avaL, p.navOn)
				ico("User_24_Filled", navW/2, avaY+avaL/2, 24, p.navFG)
			}
		}
	} else {
		avatar(14, avaX, avaY, avaL)
	}
	if p == night {
		circleStroke(avaX, avaY, avaL, white, 38)
	} else {
		circleStroke(avaX, avaY, avaL, white, 255)
	}

	// Top tabs driven by explicit activeNavTab enum (replaces legacy "việc" substring hack).
	curTab := currentNavTab()
	msgActive := curTab == TabMessages
	contactActive := curTab == TabContacts
	todoActive := curTab == TabTodo

	drawNavPill := func(r shellRect, hoverID int, active bool, onIcon, offIcon string, sz int, alpha uint8) {
		if r.W <= 0 || r.H <= 0 {
			return
		}
		hovered := uiHover.zone == hoverNavItem && uiHover.id == hoverID
		if hovered {
			box(r.X, r.Y, r.W, r.H, pcNavIconR, p.navHover)
		} else if active {
			box(r.X, r.Y, r.W, r.H, pcNavIconR, p.navOn)
		}
		ic := offIcon
		if active {
			ic = onIcon
		}
		icoAlpha(ic, r.cx(), r.cy(), sz, p.navFG, alpha)
	}

	drawNavPill(shell.NavMessages, 1, msgActive, "Message_28_Filled", "Message_28_Line", pcNavIconSz, 255)
	drawNavPill(shell.NavContacts, 2, contactActive, "Contact_28_Filled", "Contact_28_Line", pcNavIconSz, 255)
	if shell.NavTodo.H > 0 {
		drawNavPill(shell.NavTodo, 3, todoActive, "Todo_28_Filled", "Todo_28_Line", pcNavIconSz, 255)
	}

	// Messages unread badge (anchored inside 48x48 pill, state-matched 2px outline on normal/selected/hover).
	msgHovered := uiHover.zone == hoverNavItem && uiHover.id == 1
	msgOutline := p.nav
	if msgHovered {
		msgOutline = p.navHover
	} else if msgActive {
		msgOutline = p.navOn
	}
	var totalUnread uint64
	if groups != nil {
		totalUnread = groups.totalUnread
	} else {
		totalUnread = 6 // static showcase renders "5+" like original Zalo PC
	}
	drawNavUnreadBadge(totalUnread, msgOutline)

	// Contacts "N" red pill badge when pending friend requests or group invitations > 0.
	if pendingContactRequestsCount() > 0 {
		contactHovered := uiHover.zone == hoverNavItem && uiHover.id == 2
		contactOutline := p.nav
		if contactHovered {
			contactOutline = p.navHover
		} else if contactActive {
			contactOutline = p.navOn
		}
		drawNavContactsNewBadge(contactOutline)
	}

	// Bottom utility & storage stack (12px bottom pad):
	// Settings (H-40), Tools (H-96), Screenshot (H-152),
	// Divider at y=H-188 (BELOW Cloud của tôi & ABOVE Screenshot),
	// Cloud của tôi (H-224, MyDocs_24_Line, active: false),
	// zCloud (H-280, zCloud_24_Line @ 87.5% alpha=223).
	popActive := func(name string) bool {
		return navPopover == name && (len(menuItems) > 0 || settings)
	}
	settingsActive := settings || settingsModalOpen() || settingsMenuOpen() || popActive("settings")
	toolsActive := curTab == TabCatalog || curTab == TabStarred || bizToolsPopoverOpen() || popActive("tools")
	zcloudActive := curTab == TabZCloud || zcloudPopoverOpen() || popActive("zcloud")
	drawNavPill(shell.NavSettings, 9, settingsActive, "Setting_28_Filled", "Setting_28_Line", pcNavIconSz, 255)
	drawNavPill(shell.NavTools, 8, toolsActive, "Biztool_28_Filled", "Biztool_28_Line", pcNavIconSz, 255)
	drawNavPill(shell.NavScreenshot, 7, false, "Screenshot_28_Line", "Screenshot_28_Line", pcNavIconSz, 255)
	if shell.NavDividerY > 0 {
		tint(13, shell.NavDividerY, 38, 1, white, shadeAlpha(90, 26))
	}
	if shell.NavCloud.H > 0 {
		// My Documents shortcut below separate Zalo Cloud — active: false so Messages stays highlighted cleanly.
		drawNavPill(shell.NavCloud, 6, false, cloudOfMeIconForOnline(true), cloudOfMeIconForOnline(false), pcNavIconSz, 255)
	}
	if shell.NavZCloud.H > 0 {
		drawNavPill(shell.NavZCloud, 5, zcloudActive, "zCloud_24_Filled", "zCloud_24_Line", pcNavIconSz, 223)
	}
	if shell.NavOverflow.H > 0 {
		drawNavPill(shell.NavOverflow, 10, popActive("overflow"), "MoreH_24_Line", "MoreH_24_Line", pcNavIconSz, 255)
	}
}

func myDocumentsDisplayName() string {
	if online != nil && online.c != nil {
		return cloudOfMeDisplayName(online.c)
	}
	return cloudOfMeTitle
}

func openNavOverflowMenu(anchor shellRect) {
	var b menuBuilder
	b.add("zCloud_24_Line", "Zalo Cloud", func() {
		navPopover = "zcloud"
		openZCloudPopover(shellRectToRect(anchor))
	})
	b.add(cloudOfMeIconForOnline(false), myDocumentsDisplayName(), func() {
		openCloudShortcut()
	})
	b.add("Biztool_28_Line", "Danh sách công cụ", func() {
		navPopover = "tools"
		openBizToolsPopover(shellRectToRect(anchor))
	})
	if showTodoNavTab() {
		b.add("Todo_28_Line", "To-Do", func() {
			compactShowChat = false
			closeGlobalSearch()
			openTodoWorkspace()
		})
	}
	b.add("Screenshot_28_Line", "Chụp màn hình", func() {
		startCropWithMode(false)
	})
	popupStyled(anchor.right()+6, anchor.Y, b.items)
	menuKindTag = "nav_overflow"
}

// convPreviewMeta holds structured mini-icon + clean text for a conversation row preview.
type convPreviewMeta struct {
	iconName  string
	iconColor uint32
	text      string
	italic    bool
	noPrefix  bool
}

func isCallPreviewRow(r inbox.Row) bool {
	if r.LastMissedCall || model.MsgType(r.LastMsgType) == inbox.MsgTypeCall {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(r.LastAction)) {
	case "recommened.calling", "recommened.calltime", "recommened.receivecall", "recommened.misscall":
		return true
	}
	return false
}

func isSystemOrPollPreview(r inbox.Row) bool {
	switch model.MsgType(r.LastMsgType) {
	case inbox.MsgTypePoll, inbox.MsgTypeGroupEvent, inbox.MsgTypeInfoChat, inbox.MsgTypeKickGroup, inbox.MsgTypeDisbandGroup, inbox.MsgTypePinEvent, inbox.MsgTypeTopicEvent:
		return true
	}
	return isCallPreviewRow(r)
}

func convSenderPrefix(r inbox.Row) string {
	if r.Received == 0 || r.LastRecalled || isSystemOrPollPreview(r) {
		return ""
	}
	if r.LastSelf {
		return "Bạn: "
	}
	if !r.Direct && r.LastSender != "" {
		return r.LastSender + ": "
	}
	return ""
}

func stripBracketPrefix(raw, prefix, fallback string) string {
	s := strings.TrimSpace(raw)
	if s == prefix {
		return fallback
	}
	if strings.HasPrefix(s, prefix+" ") {
		rest := strings.TrimSpace(strings.TrimPrefix(s, prefix+" "))
		if rest != "" {
			return rest
		}
		return fallback
	}
	if s == "" {
		return fallback
	}
	return s
}

func convPreviewIcon(r inbox.Row, fallbackText string, isUnread bool) convPreviewMeta {
	p := theme
	raw := r.Preview
	if raw == "" {
		raw = fallbackText
	}
	raw = inbox.SanitizePreviewText(raw, r.LastMsgType, nil, r.LastSelf)
	if r.LastRecalled || strings.TrimSpace(raw) == "Tin nhắn đã thu hồi" {
		return convPreviewMeta{text: "Tin nhắn đã thu hồi", italic: true}
	}
	if r.LastMissedCall {
		ic := p.label
		if isUnread {
			ic = p.err
		}
		return convPreviewMeta{
			iconName:  "Miss-Call",
			iconColor: ic,
			text:      stripBracketPrefix(raw, "[Cuộc gọi]", "Cuộc gọi nhỡ"),
			noPrefix:  true,
		}
	}
	act := strings.ToLower(strings.TrimSpace(r.LastAction))
	callIcon := func(text string) convPreviewMeta {
		clean := stripBracketPrefix(text, "[Cuộc gọi]", "Cuộc gọi")
		icon := "outline-call"
		if strings.Contains(strings.ToLower(clean), "video") {
			icon = "icon-outline-video"
		}
		return convPreviewMeta{
			iconName:  icon,
			iconColor: p.label,
			text:      clean,
			noPrefix:  true,
		}
	}
	switch act {
	case "recommened.link":
		return convPreviewMeta{iconName: "icon-outline-link", iconColor: p.label, text: stripBracketPrefix(raw, "[Liên kết]", "Liên kết")}
	case "recommend.gif":
		return convPreviewMeta{iconName: "combined-shape", iconColor: p.label, text: "GIF"}
	case "recommened.user":
		return convPreviewMeta{iconName: "icon-outline-contact", iconColor: p.label, text: stripBracketPrefix(raw, "[Danh thiếp]", "Danh thiếp")}
	case "recommened.calling", "recommened.calltime", "recommened.receivecall":
		return callIcon(raw)
	case "recommened.misscall":
		ic := p.label
		if isUnread {
			ic = p.err
		}
		return convPreviewMeta{
			iconName:  "Miss-Call",
			iconColor: ic,
			text:      stripBracketPrefix(raw, "[Cuộc gọi]", "Cuộc gọi nhỡ"),
			noPrefix:  true,
		}
	}
	switch model.MsgType(r.LastMsgType) {
	case inbox.MsgTypeCall:
		return callIcon(raw)
	case model.MsgTypeSticker:
		return convPreviewMeta{iconName: "icon-outline-sticker", iconColor: p.label, text: "Sticker"}
	case model.MsgTypePhoto, inbox.MsgTypePhotoGroup, inbox.MsgTypeDoodle:
		return convPreviewMeta{iconName: "icon-outline-picture", iconColor: p.label, text: stripBracketPrefix(raw, "[Hình ảnh]", "Hình ảnh")}
	case model.MsgTypeVideo:
		return convPreviewMeta{iconName: "icon-outline-video-2", iconColor: p.label, text: stripBracketPrefix(raw, "[Video]", "Video")}
	case model.MsgTypeGIF:
		return convPreviewMeta{iconName: "combined-shape", iconColor: p.label, text: "GIF"}
	case model.MsgTypeVoice:
		return convPreviewMeta{iconName: "icon-outline-voice-msg", iconColor: p.label, text: "Tin nhắn thoại"}
	case model.MsgTypeFile:
		if strings.HasPrefix(strings.ToLower(act), "folder") {
			return convPreviewMeta{iconName: "icon-outline-folder", iconColor: p.label, text: stripBracketPrefix(raw, "[Tệp]", "Thư mục")}
		}
		return convPreviewMeta{iconName: "icon-outline-file", iconColor: p.label, text: stripBracketPrefix(raw, "[Tệp]", "Tệp")}
	case model.MsgTypeContact:
		return convPreviewMeta{iconName: "icon-outline-contact", iconColor: p.label, text: stripBracketPrefix(raw, "[Danh thiếp]", "Danh thiếp")}
	case model.MsgTypeLink:
		return convPreviewMeta{iconName: "icon-outline-link", iconColor: p.label, text: stripBracketPrefix(raw, "[Liên kết]", "Liên kết")}
	case model.MsgTypeLocation:
		return convPreviewMeta{iconName: "icon-outline-location", iconColor: p.label, text: stripBracketPrefix(raw, "[Vị trí]", "Vị trí")}
	case inbox.MsgTypePoll:
		return convPreviewMeta{iconName: "icon-outline-poll", iconColor: p.label, text: stripBracketPrefix(raw, "[Bình chọn]", "Bình chọn"), noPrefix: true}
	case inbox.MsgTypeReminder, inbox.MsgTypeReminderDone:
		return convPreviewMeta{iconName: "icon-outline-reminder", iconColor: p.label, text: stripBracketPrefix(raw, "[Nhắc hẹn]", "Nhắc hẹn")}
	}
	if r.LastUrgency == 2 {
		return convPreviewMeta{iconName: "icon-solid-alert", iconColor: p.err, text: raw}
	}
	if r.LastUrgency == 1 {
		return convPreviewMeta{iconName: "icon-solid-important", iconColor: p.orangeDot, text: raw}
	}
	return convPreviewMeta{text: raw}
}

// drawLeftSearchBar renders the shared 64px top #contact-search bar for both
// Messages (list) and full-bleed 2-pane Contacts (#ContactTabV2, flush with right 64px header).
func drawLeftSearchBar(paneW int) {
	p := theme
	shell := computeShellLayout(W, H, infoOpen)
	barY := mainContentTopY()
	fill(navW, barY, paneW, searchH, p.bg)

	// Recompute search field/buttons cleanly against the requested paneW (344px in Contacts mode).
	paneR := navW + paneW
	sy := barY + (searchH-fieldH)/2
	activeSrch := searchActive()
	closeBtn := shellRect{paneR - pcSearchPadX - 64, sy, 64, fieldH}
	addBtn := shellRect{paneR - pcSearchPadX - 30 - 7 - 30, barY + (searchH-pcSearchBtnSz)/2, pcSearchBtnSz, pcSearchBtnSz}
	grpBtn := shellRect{paneR - pcSearchPadX - 30, barY + (searchH-pcSearchBtnSz)/2, pcSearchBtnSz, pcSearchBtnSz}
	fieldW := max(120, addBtn.X-8-(navW+pcSearchPadX))
	if activeSrch {
		fieldW = max(120, closeBtn.X-4-(navW+pcSearchPadX))
	}
	sf := shellRect{navW + pcSearchPadX, sy, fieldW, fieldH}
	clearBtn := shellRect{sf.right() - 26, sy + 4, 24, 24}
	if paneW == shell.ConvPane.W {
		sf = shell.SearchField
		clearBtn = shell.SearchClearBtn
		closeBtn = shell.CloseSearchBtn
		addBtn = shell.AddFriendBtn
		grpBtn = shell.CreateGroupBtn
	}
	sx, sw := sf.X, sf.W
	if focus == "search" {
		box(sx, sy, sw, fieldH, fieldRadius, p.inputFocusBorder)
		box(sx+1, sy+1, sw-2, fieldH-2, fieldRadius-1, p.fieldFocus)
	} else if uiHover.zone == hoverSearchField {
		box(sx, sy, sw, fieldH, fieldRadius, p.fieldHover)
	} else {
		box(sx, sy, sw, fieldH, fieldRadius, p.field)
	}
	searchIconColor := p.iconPrimary
	if hasHiddenUnread() {
		searchIconColor = p.err
	}
	ico("outline-search", sx+15, barY+searchH/2, 15, searchIconColor)
	composingSearch := focus == "search" && searchPreedit != ""
	textStartX := sx + 30
	textMaxW := sw - 38
	if query != "" {
		textMaxW = sw - 58
	}
	textMaxW = max(40, textMaxW)
	clipPush(textStartX-2, sy, textMaxW, fieldH)
	if query == "" && !composingSearch {
		str(textStartX, barY+searchH/2, pcFontBody, "Tìm kiếm", p.soft, 0)
		if focus == "search" {
			fill(textStartX, sy+7, 1, 18, p.fg)
		}
	} else if composingSearch {
		baseW := width(query, pcFontBody, 0)
		preW := width(searchPreedit, pcFontBody, 0)
		shift := max(0, baseW+preW-(textMaxW-4))
		tx := textStartX - shift
		if query != "" {
			str(tx, barY+searchH/2, pcFontBody, query, p.fg, 0)
		}
		px := tx + baseW
		str(px, barY+searchH/2, pcFontBody, searchPreedit, p.fg, 0)
		fill(px, sy+24, max(1, preW), 1, p.accent)
		fill(min(textStartX+textMaxW-4, px+preW), sy+7, 1, 18, p.fg)
	} else {
		str(textStartX, barY+searchH/2, pcFontBody, query, p.fg, 0)
		if focus == "search" {
			caretX := textStartX + min(textMaxW-4, width(query, pcFontBody, 0))
			fill(caretX, sy+7, 1, 18, p.fg)
		}
	}
	clipPop()
	if query != "" {
		clearInk := p.label
		if uiHover.zone == hoverSearchBtn && uiHover.id == 1 {
			clearInk = p.accent
		}
		ico("solid-close", clearBtn.cx(), clearBtn.cy(), 14, clearInk)
	}
	if activeSrch {
		cb := closeBtn
		if uiHover.zone == hoverSearchBtn && uiHover.id == 4 {
			box(cb.X, cb.Y, cb.W, cb.H, 4, p.hover)
		}
		center(cb.cx(), cb.cy(), pcFontBody, "Đóng", p.fg, 1)
	} else {
		ab := addBtn
		if uiHover.zone == hoverSearchBtn && uiHover.id == 2 {
			box(ab.X-1, ab.Y-1, ab.W+2, ab.H+2, 4, p.hover)
		}
		ico("outline-add-new-contact-2", ab.cx(), ab.cy(), pcSearchBtnIconSz, p.iconPrimary)
		gb := grpBtn
		if uiHover.zone == hoverSearchBtn && uiHover.id == 3 {
			box(gb.X-1, gb.Y-1, gb.W+2, gb.H+2, 4, p.hover)
		}
		ico("outline-create-group", gb.cx(), gb.cy(), pcSearchBtnIconSz, p.iconPrimary)
	}
}

// drawGlobalSearchEmptyOverlay upgrades the zero-result inline Global Search pane
// with upstream assets/pc/search-empty.png (160x130) + title + subtext without editing all_search.go.
func drawGlobalSearchEmptyOverlay(x, y, w, h int) {
	if strings.TrimSpace(query) == "" || len(globalSearch.navigable) > 0 || globalSearch.asyncRunning {
		return
	}
	viewH := globalSearch.viewH
	if viewH < 120 {
		return
	}
	bodyY := y + h - viewH
	p := theme
	fill(x, bodyY, w, viewH, p.bg)
	cx := x + w/2
	imgW, imgH := min(160, w-48), 130
	imgH = min(imgH, max(64, imgW*260/318))
	imgW = imgH * 318 / 260
	imgY := bodyY + 48
	if !drawPCAsset("search-empty.png", cx-imgW/2, imgY, imgW, imgH) {
		ico("outline-search", cx, imgY+imgH/2, 42, p.border)
	}
	titleY := imgY + imgH + 18
	center(cx, titleY, pcFontBody, "Không tìm thấy kết quả", p.fg, 1)
	center(cx, titleY+22, pcFontSmall, "Vui lòng thử lại từ khóa khác", p.sub, 0)
}

func drawConvListEmptyState(x, y, w, h int) {
	p := theme
	emptyListCTARect = shellRect{}
	cx := x + w/2
	maxTextW := min(248, max(120, w-36))

	hasLabelFilter := groups != nil && (groups.label != "" || len(groups.labels) > 0 || groups.strangerOnly)
	switch {
	case strings.TrimSpace(query) != "":
		imgW, imgH := min(160, w-48), 130
		imgH = min(imgH, max(64, imgW*260/318))
		imgW = imgH * 318 / 260
		imgY := y + 48
		if !drawPCAsset("search-empty.png", cx-imgW/2, imgY, imgW, imgH) {
			ico("outline-search", cx, imgY+imgH/2, 42, p.border)
		}
		ty := imgY + imgH + 18
		center(cx, ty, pcFontBody, "Không tìm thấy kết quả", p.fg, 1)
		center(cx, ty+22, pcFontSmall, "Vui lòng thử lại từ khóa khác", p.sub, 0)

	case hasLabelFilter:
		imgY := y + 30
		imgSz := 120
		if !drawPCAsset("empty-label.png", cx-imgSz/2, imgY, imgSz, imgSz) {
			ico("Tag_24_Filled", cx, imgY+imgSz/2, 44, p.border)
		}
		ty := imgY + imgSz + 16
		center(cx, ty, pcFontBody, "Không có kết quả phù hợp", p.fg, 1)
		multi := unread || len(groups.labels) > 1 || (groups.strangerOnly && len(groups.labels) > 0)
		body := "Phân loại hội thoại để ghi nhớ và nhận biết dễ dàng hơn"
		if multi {
			body = "Vui lòng thử lại với điều kiện phân loại khác"
		}
		nextY := drawLoginCenteredWrapped(cx, ty+24, maxTextW, pcFontSmall, 0, 19, 3, body, p.sub)
		ctaLabel := "Gắn thẻ trò chuyện"
		ctaW := min(w-40, max(148, width(ctaLabel, pcFontBody, 1)+28))
		ctaR := shellRect{X: cx - ctaW/2, Y: nextY + 10, W: ctaW, H: 32}
		emptyListCTARect = ctaR
		bg := p.btnTonal
		if emptyListCTAHovered {
			bg = p.btnTonalHover
		}
		box(ctaR.X, ctaR.Y, ctaR.W, ctaR.H, 4, bg)
		center(ctaR.cx(), ctaR.cy(), pcFontBody, ctaLabel, p.btnTonalFG, 1)

	case unread:
		imgY := y + 30
		imgSz := 120
		if !drawPCAsset("empty-unread.png", cx-imgSz/2, imgY, imgSz, imgSz) {
			ico("Message_28_Line", cx, imgY+imgSz/2, 44, p.border)
		}
		ty := imgY + imgSz + 16
		center(cx, ty, pcFontBody, "Không có kết quả phù hợp", p.fg, 1)
		drawLoginCenteredWrapped(cx, ty+24, maxTextW, pcFontSmall, 0, 19, 2, "Không có tin nhắn chưa đọc", p.sub)

	case groups != nil && groups.other:
		imgY := y + 30
		imgSz := 120
		if !drawPCAsset("archivechat-empty.png", cx-imgSz/2, imgY, imgSz, imgSz) {
			ico("empty-list", cx, imgY+imgSz/2, 56, p.border)
		}
		ty := imgY + imgSz + 16
		nextY := drawLoginCenteredWrapped(cx, ty, maxTextW, pcFontBody, 1, 20, 2, "Tách riêng các trò chuyện không ưu tiên", p.fg)
		drawLoginCenteredWrapped(cx, nextY+6, maxTextW, pcFontSmall, 0, 19, 3,
			"Thêm các trò chuyện ít quan trọng vào đây để dễ quản lý và tránh bị làm phiền", p.sub)

	default:
		// Upstream .conv-list-empty-wrapper (padding-top: 80px) + 96px fa-empty-list (--N30)
		ico("empty-list", cx, y+118, 96, p.border)
		center(cx, y+184, pcFontBody, "Chưa có hội thoại", p.sub, 1)
	}
}

func convListEmptyCTAClick(x, y int) bool {
	if emptyListCTARect.W <= 0 || !emptyListCTARect.contains(x, y) {
		return false
	}
	if online != nil || live {
		manageAccountLabels(-1)
	} else {
		labelMenu(-1)
	}
	return true
}

func convListEmptyCTAHover(x, y int) bool {
	next := emptyListCTARect.W > 0 && emptyListCTARect.contains(x, y)
	if next != emptyListCTAHovered {
		emptyListCTAHovered = next
		return true
	}
	return false
}

func list() {
	p := theme
	shell := computeShellLayout(W, H, infoOpen)
	paneW := shell.ConvPane.W
	paneR := shell.ConvPane.right()
	barTop := mainContentTopY()
	listBaseY := listY + networkBannerHeight()
	fill(navW, barTop, paneW, H-barTop, p.bg)

	// Top search bar (#contact-search: height 64px, padding 0 16px).
	drawLeftSearchBar(paneW)

	// Inline Global Search & Recent Search Pane takes over below search bar when active.
	if globalSearch.active {
		drawInlineSearchPane(navW, barTop+searchH, paneW, max(0, H-barTop-searchH))
		drawGlobalSearchEmptyOverlay(navW, barTop+searchH, paneW, max(0, H-barTop-searchH))
		fill(paneR-1, barTop, 1, H-barTop, p.line)
		return
	}

	// Filter & Tab Bar (.msg-filters-bar.ver3, height 32px):
	// STRICTLY 4 controls: Ưu tiên | Khác (or Tất cả when PriorityOtherSplit=false) + dynamic Phân loại ▾ (with inline ×) + ... (NO funnel icon!).
	tabY := barTop + searchH + pcFilterBarH/2
	splitTabs := settingsUI.prefs.PriorityOtherSplit
	isOther := splitTabs && groups != nil && groups.other
	priX := shell.PriorityTab.X
	if splitTabs {
		priColor, othColor := p.accent, p.sub
		if isOther {
			priColor, othColor = p.sub, p.accent
		}
		priLabel := "Ưu tiên"
		othLabel := "Khác"
		priW := width(priLabel, pcFontBody, 1)
		othX := priX + priW + 20
		othW := width(othLabel, pcFontBody, 1)
		str(priX, tabY, pcFontBody, priLabel, priColor, 1)
		str(othX, tabY, pcFontBody, othLabel, othColor, 1)
		priUnread, othUnread, otherAllMuted := folderUnreadSummary()
		if priUnread > 0 && isOther {
			circle(priX+priW+4, tabY-7, 6, p.redDot)
		}
		if othUnread > 0 && !isOther {
			othDot := p.redDot
			if otherAllMuted {
				othDot = p.badgeMuted
			}
			circle(othX+othW+4, tabY-7, 6, othDot)
		}
		if isOther {
			fill(othX, listBaseY-1-pcTabIndicatorH, othW, pcTabIndicatorH, p.borderFocus)
		} else {
			fill(priX, listBaseY-1-pcTabIndicatorH, priW, pcTabIndicatorH, p.borderFocus)
		}
	} else {
		allLabel := "Tất cả"
		allW := width(allLabel, pcFontBody, 1)
		str(priX, tabY, pcFontBody, allLabel, p.accent, 1)
		fill(priX, listBaseY-1-pcTabIndicatorH, allW, pcTabIndicatorH, p.borderFocus)
	}

	// Dynamic "Phân loại ▾" pill (idle hover p.hover; active p.infoBg + p.accent + inline × clear).
	_, pillText, pillActive := computeFilterPillWidth()
	lb := shell.LabelFilterBtn
	if pillActive {
		box(lb.X, lb.Y, lb.W, lb.H, pcFilterPillR, p.infoBg)
		str(lb.X+8, tabY, pcFontSmall, trim(pillText, max(24, lb.W-28), pcFontSmall, 1), p.accent, 1)
		clearInk := p.accent
		if uiHover.zone == hoverFilterBar && uiHover.id == 6 {
			circle(shell.LabelFilterClearBtn.cx()-8, shell.LabelFilterClearBtn.cy()-8, 16, p.btnTonalHover)
		}
		ico("solid-close", shell.LabelFilterClearBtn.cx(), tabY, 12, clearInk)
	} else {
		if filter || (uiHover.zone == hoverFilterBar && uiHover.id == 4) {
			box(lb.X, lb.Y, lb.W, lb.H, pcFilterPillR, p.hover)
		}
		str(lb.X+8, tabY, pcFontSmall, pillText, p.fg, 0)
		ico("Chevron_Down_24_Line", lb.right()-11, tabY, 12, p.label)
	}

	// More "..." button (solid-more, 24x24 circular pill).
	mb := shell.MoreFilterBtn
	moreInk := p.label
	if convMoreMenuOpen {
		box(mb.X, mb.Y, mb.W, mb.H, pcFilterPillR, p.infoBg)
		moreInk = p.accent
	} else if uiHover.zone == hoverFilterBar && uiHover.id == 5 {
		box(mb.X, mb.Y, mb.W, mb.H, pcFilterPillR, p.hover)
	}
	ico("solid-more", mb.cx(), mb.cy(), 18, moreInk)
	fill(navW, listBaseY-1, paneW, 1, p.dividerBold)

	// Persistent 28px background Sync banner above ConvList (0px when idle/dismissed).
	syncBannerRect = shellRect{}
	convY := listBaseY
	if banner := currentSyncV2Banner(); banner.active {
		bg := p.infoBg
		ink := p.accent
		ic := "icon-outline-sync"
		switch banner.tone {
		case "success":
			ink = p.success
			ic = "Check_Circle_24_Filled"
		case "error":
			bg = p.surfaceSubtle
			ink = p.err
			ic = "Warning_Circle_24_Line"
		case "paused":
			bg = p.warnBg
			ink = p.warning
			ic = "Warning_Circle_24_Line"
		}
		fill(navW, listBaseY, paneW, syncV2BannerH, bg)
		if banner.tone == "syncing" && banner.progress > 0 {
			barW := max(4, paneW*min(100, banner.progress)/100)
			fill(navW, listBaseY+syncV2BannerH-2, barW, 2, p.accent)
		}
		ico(ic, navW+16, listBaseY+syncV2BannerH/2, 14, ink)
		ctaReserve := 16
		if banner.cta != "" {
			ctaW := width(banner.cta, 12, 1)
			end(navW+paneW-12, listBaseY+syncV2BannerH/2, 12, banner.cta, p.accent, 1)
			ctaReserve = ctaW + 24
		}
		str(navW+28, listBaseY+syncV2BannerH/2, 12, trim(banner.label, max(40, paneW-28-ctaReserve), 12, 1), ink, 1)
		fill(navW, listBaseY+syncV2BannerH-1, paneW, 1, p.line)
		syncBannerRect = shellRect{X: navW, Y: listBaseY, W: paneW, H: syncV2BannerH}
		convY = listBaseY + syncV2BannerH
	}

	// Virtualized conversation list (rowH = pcConvRowPitch = 78px, inner box 70px).
	viewH := max(0, H-convY)
	clipPush(navW, convY, paneW, viewH)
	rows := visibleRows()
	emptyListCTARect = shellRect{}
	if len(rows) == 0 {
		drawConvListEmptyState(navW, convY, paneW, viewH)
	}
	totalH := len(rows) * rowH
	offset = min(offset, max(0, totalH-viewH))
	start := offset / rowH
	stop := min(len(rows), (offset+viewH+rowH-1)/rowH)
	for j := start; j < stop; j++ {
		i := rows[j]
		v := people[i]
		y := convY + rowH*j - offset
		x := navW + rowX
		var row inbox.Row
		hasRow := groups != nil && i >= 0 && i < len(groups.rows)
		if hasRow {
			row = groups.rows[i]
		}
		pinned := groups == nil && i < 2 || hasRow && row.Pinned
		muted := hasRow && (row.Muted || (online != nil && online.isMuted(row.ID)))
		var realUnread uint64
		var markOnly bool
		if hasRow {
			markOnly = row.MarkOnly
			if !markOnly {
				realUnread = row.Unread
			}
		} else if v.pending {
			realUnread = 1
		}
		badgeInfo := unreadBadgeFor(realUnread, markOnly, muted)
		isUnread := badgeInfo.isUnread()

		bg := p.bg
		if i == selected && (!isCompactLayout(W) || compactShowChat) {
			bg = p.selected
		} else if i == hovering {
			bg = p.hover
		} else if pinned {
			bg = p.pinned
		}
		if bg != p.bg {
			box(x, y+rowY, paneW-rowX*2, rowH-2*rowY, rowR, bg)
		}
		avaX, avaY := x+rowPad, y+(rowH-avaL)/2
		user(i, avaX, avaY, avaL)
		drawConvAvatarOverlays(i, avaX, avaY, avaL, bg)

		nameWeight, bodyWeight, bc := 0, 0, p.sub
		if isUnread {
			nameWeight, bodyWeight, bc = 1, 0, p.fg
		}
		// Exact 60px avatar column: 48px avatar + 12px gap (navW + 76).
		titleX := x + rowPad + avaL + 12
		titleCY := y + 25
		bodyCY := y + 52

		// Pending draft / failed outbox lookup for top-right & bottom-left.
		pendingDraft := ""
		failedSend := false
		if hasRow {
			failedSend = hasFailedOutboxFor(row.ID)
			if i != selected {
				if online != nil {
					pendingDraft = online.drafts[row.ID]
				} else if local != nil {
					pendingDraft = local.drafts[i]
				}
			}
		}

		// Top row right: hover "..." button (with circular hover fill) OR [Notif_Off_24_Filled] + [Gửi lỗi / Chưa gửi / Timestamp].
		rightReserve := 24
		if i == hovering {
			rightReserve = 36
			moreCX, moreCY := paneR-24, titleCY
			if uiHover.zone == hoverConvRow && uiHover.id == i && uiHover.sub == 1 {
				box(moreCX-10, moreCY-10, 20, 20, 10, p.tileHover)
			}
			ico("MoreH_24_Line", moreCX, moreCY, 18, p.label)
		} else {
			statusText := v.when
			statusColor := p.label
			statusWeight := 0
			if failedSend {
				statusText = "Gửi lỗi"
				statusColor = p.err
			} else if pendingDraft != "" {
				statusText = "Chưa gửi"
				statusColor = p.err
			} else if isUnread {
				statusColor = p.fg
				statusWeight = 1
			}
			tw := width(statusText, pcFontFootnote, statusWeight)
			if statusText != "" {
				end(paneR-16, titleCY, pcFontFootnote, statusText, statusColor, statusWeight)
			}
			rightReserve = tw + 24
			if muted {
				muteCX := paneR - 16 - tw - 11
				if statusText == "" {
					muteCX = paneR - 23
				}
				ico("Notif_Off_24_Filled", muteCX, titleCY, 14, p.label)
				rightReserve += 18
			}
		}

		// Top row left: optional E2EE lock + Community indicator + display name.
		nameX := titleX
		if hasRow && (row.IsE2EE || (online != nil && online.isE2EE(row.ID))) {
			ico("e2ee-solid-lock", nameX+7, titleCY, 14, p.label)
			nameX += 18
		}
		if hasRow && row.IsCommunity {
			ico("Community_16_Filled", nameX+9, titleCY, 18, p.label)
			nameX += 22
		}
		nameW := max(40, paneR-nameX-rightReserve)
		name := trim(v.name, nameW, pcFontChatTitle, nameWeight)
		str(nameX, titleCY, pcFontChatTitle, name, p.fg, nameWeight)

		// Bottom row right: MUTUAL EXCLUSION — Unread (optional Urgency/Mention + badge) OR Pin (never both, no mute here!).
		rightEdge := paneR - 16
		if isUnread {
			bw := drawConvUnreadBadge(badgeInfo, rightEdge, bodyCY)
			rightEdge -= bw + 6
			if hasRow {
				switch {
				case row.LastUrgency == 2:
					ico("Alert_24_Filled", rightEdge-8, bodyCY, 16, p.err)
					rightEdge -= 20
				case row.LastUrgency == 1:
					ico("Important_24_Filled", rightEdge-8, bodyCY, 16, p.orangeDot)
					rightEdge -= 20
				case row.HasMention:
					ico("Mention_24_Line", rightEdge-8, bodyCY, 16, p.accent)
					rightEdge -= 20
				}
			}
		} else if pinned {
			ico("Pin_24_Filled", rightEdge-8, bodyCY, 15, p.label)
			rightEdge -= 20
		}

		// Bottom row left: [Label Tag] [Sender Prefix] [14px Mini Media Icon] [Clean Preview Text].
		tx := titleX
		if v.tag != 0 {
			ico("Tag_24_Filled", tx+7, bodyCY, 14, v.tag)
			tx += 19
		}
		maxW := max(24, rightEdge-tx-4)
		convTypingText := ""
		if hasRow && !isCloudThreadSlot(i) {
			convTypingText, _, _ = typingIndicatorForThread(row.ID, time.Now())
		}
		if pendingDraft != "" {
			str(tx, bodyCY, pcFontBody, trim(excerpt(pendingDraft), maxW, pcFontBody, 0), bc, 0)
		} else if convTypingText != "" {
			if maxW > 20 {
				ico("icon-outline-chat", tx+7, bodyCY, 14, p.accent)
				tx += 18
				maxW -= 18
			}
			str(tx, bodyCY, pcFontBody, trim(convTypingText, maxW, pcFontBody, 0), p.accent, 0)
		} else if sent[i] != "" {
			str(tx, bodyCY, pcFontBody, trim("Bạn: "+sent[i], maxW, pcFontBody, bodyWeight), bc, bodyWeight)
		} else if hasRow {
			meta := convPreviewIcon(row, v.preview, isUnread)
			prefix := ""
			if !meta.noPrefix {
				prefix = convSenderPrefix(row)
			}
			if prefix != "" {
				pw := width(prefix, pcFontBody, bodyWeight)
				if pw < maxW-12 {
					str(tx, bodyCY, pcFontBody, prefix, bc, bodyWeight)
					tx += pw
					maxW -= pw
				}
			}
			if meta.iconName != "" && maxW > 20 {
				ico(meta.iconName, tx+7, bodyCY, 14, meta.iconColor)
				tx += 18
				maxW -= 18
			}
			style := bodyWeight
			if meta.italic {
				style = 5
			}
			str(tx, bodyCY, pcFontBody, trim(meta.text, maxW, pcFontBody, style), bc, style)
		} else {
			str(tx, bodyCY, pcFontBody, trim(v.preview, maxW, pcFontBody, bodyWeight), bc, bodyWeight)
		}
	}
	drawScrollbar(paneR-6, convY+2, viewH-4, totalH, viewH, offset)
	clipPop()
	fill(paneR-1, barTop, 1, H-barTop, p.line)
}

func trim(s string, w, sz, style int) string {
	if width(s, sz, style) <= w {
		return s
	}
	chars := []rune(s)
	lo, hi := 0, len(chars)
	for lo < hi {
		m := (lo + hi + 1) / 2
		if width(string(chars[:m])+"…", sz, style) <= w {
			lo = m
		} else {
			hi = m - 1
		}
	}
	return string(chars[:lo]) + "…"
}

func drawHeaderIconBtn(name string, cx, cy int, active, hovered bool) {
	p := theme
	ink := p.iconPrimary
	if active {
		box(cx-pcBtnMdH/2, cy-pcBtnMdH/2, pcBtnMdH, pcBtnMdH, 4, p.btnTonal)
		ink = p.accent
	} else if hovered {
		box(cx-pcBtnMdH/2, cy-pcBtnMdH/2, pcBtnMdH, pcBtnMdH, 4, p.hover)
	}
	ico(name, cx, cy, 20, ink)
}

// --- Welcome / No-Conversation-Selected Carousel (.chat-onboard, P6C-21+) ---

type welcomeSlide struct {
	asset    string
	imgW     int
	imgH     int
	title    string
	subtitle string
	ctaLabel string
	onCTA    func()
}

const welcomeAutoplayInterval = 6 * time.Second

var (
	welcomeSlides = []welcomeSlide{
		{
			asset:    "inapp-welcome-screen-04.png",
			imgW:     1876,
			imgH:     1126,
			title:    "Trải nghiệm xuyên suốt",
			subtitle: "Kết nối và giải quyết công việc trên mọi thiết bị với dữ liệu luôn được đồng bộ",
		},
		{
			asset:    "inapp-welcome-screen-03.png",
			imgW:     1876,
			imgH:     1126,
			title:    "Gửi File nặng?",
			subtitle: `Đã có Zalo PC "xử" hết`,
		},
		{
			asset:    "inapp-welcome-screen-06-darkmode.png",
			imgW:     1826,
			imgH:     1326,
			title:    "Giao diện Dark Mode",
			subtitle: "Thư giãn và bảo vệ mắt với chế độ giao diện tối trên Zalo PC",
			ctaLabel: "Thử ngay",
			onCTA:    toggle,
		},
		{
			asset:    "inapp-welcome-screen-e2ee-06.svg",
			imgW:     380,
			imgH:     228,
			title:    "Mã hóa đầu cuối",
			subtitle: "Nội dung tin nhắn được mã hóa trong suốt quá trình gửi và nhận",
		},
	}
	welcomeSlideIdx   int
	welcomeNextAutoAt time.Time
	welcomeHovered    bool
	welcomeHoverPart  string
	welcomeAreaRect   shellRect
	welcomePrevRect   shellRect
	welcomeNextRect   shellRect
	welcomeCTARect    shellRect
	welcomeDotRects   []shellRect
)

func welcomeCarouselVisible() bool {
	if isFullWidthNavTab(currentNavTab()) {
		return false
	}
	if isCompactLayout(W) && !compactShowChat {
		return false
	}
	return len(people) == 0 || selected < 0
}

func welcomeCarouselAdvance(delta int) {
	n := len(welcomeSlides)
	if n == 0 {
		return
	}
	welcomeSlideIdx = ((welcomeSlideIdx+delta)%n + n) % n
	welcomeNextAutoAt = time.Now().Add(welcomeAutoplayInterval)
}

func welcomeCarouselSelect(idx int) {
	if idx < 0 || idx >= len(welcomeSlides) {
		return
	}
	welcomeSlideIdx = idx
	welcomeNextAutoAt = time.Now().Add(welcomeAutoplayInterval)
}

func welcomeCarouselTick(now time.Time) bool {
	if !welcomeCarouselVisible() || !windowFocused || windowHidden || windowMinimized || welcomeHovered {
		welcomeNextAutoAt = time.Time{}
		return false
	}
	if welcomeNextAutoAt.IsZero() {
		welcomeNextAutoAt = now.Add(welcomeAutoplayInterval)
		return false
	}
	if !now.Before(welcomeNextAutoAt) {
		welcomeCarouselAdvance(1)
		return true
	}
	return false
}

func welcomeCarouselDeadline(now time.Time) time.Time {
	if !welcomeCarouselVisible() || !windowFocused || windowHidden || windowMinimized || welcomeHovered {
		return time.Time{}
	}
	if welcomeNextAutoAt.IsZero() {
		return now.Add(welcomeAutoplayInterval)
	}
	return welcomeNextAutoAt
}

func drawWelcomeCarousel(x, y, w, h int) {
	p := theme
	fill(x, y, w, h, p.bg)
	welcomeAreaRect = shellRect{X: x, Y: y, W: w, H: h}
	welcomePrevRect = shellRect{}
	welcomeNextRect = shellRect{}
	welcomeCTARect = shellRect{}
	welcomeDotRects = welcomeDotRects[:0]

	if w < 160 || h < 200 || len(welcomeSlides) == 0 {
		return
	}
	if welcomeSlideIdx < 0 || welcomeSlideIdx >= len(welcomeSlides) {
		welcomeSlideIdx = 0
	}
	slide := welcomeSlides[welcomeSlideIdx]
	cx := x + w/2
	headerMaxW := min(415, max(160, w-40))

	// Vertical budget adapts cleanly from 550x680 compact up to 1440x900 wide.
	imgMaxW := min(380, max(180, w-120))
	imgMaxH := min(228, max(110, h-320))
	imgW := imgMaxW
	imgH := imgW * slide.imgH / max(1, slide.imgW)
	if imgH > imgMaxH {
		imgH = imgMaxH
		imgW = max(1, imgH*slide.imgW/max(1, slide.imgH))
	}

	contentH := 92 + imgH + 108
	if slide.ctaLabel != "" {
		contentH += 36
	}
	startY := y + max(28, (h-contentH)/2)

	// Header: "Chào mừng đến với " (regular) + "Zalo PC!" (semibold), 22px.
	prefix := "Chào mừng đến với "
	brand := "Zalo PC!"
	pw := width(prefix, 22, 0)
	bw := width(brand, 22, 1)
	if pw+bw <= w-32 {
		tx := cx - (pw+bw)/2
		str(tx, startY, 22, prefix, p.fg, 0)
		str(tx+pw, startY, 22, brand, p.fg, 1)
	} else {
		center(cx, startY, 20, trim(prefix+brand, w-32, 20, 1), p.fg, 1)
	}
	subEndY := drawLoginCenteredWrapped(cx, startY+32, headerMaxW, pcFontBody, 0, 20, 3,
		"Khám phá những tiện ích hỗ trợ làm việc và trò chuyện cùng người thân, bạn bè được tối ưu hoá cho máy tính của bạn.", p.sub)

	if len(people) == 0 && groups != nil && strings.TrimSpace(groups.status) != "" {
		center(cx, subEndY+6, pcFontFootnote, trim(groups.status, headerMaxW, pcFontFootnote, 0), p.soft, 0)
		subEndY += 18
	}

	// Slideshow artwork + prev/next circular buttons.
	imgY := subEndY + 22
	imgX := cx - imgW/2
	if !drawPCAsset(slide.asset, imgX, imgY, imgW, imgH) {
		box(imgX, imgY, imgW, imgH, 12, p.subtle)
		ico("Message_28_Filled", cx, imgY+imgH/2, 48, p.accent)
	}

	arrowSz := 36
	arrowY := imgY + imgH/2 - arrowSz/2
	prevX := max(x+14, imgX-arrowSz-18)
	nextX := min(x+w-14-arrowSz, imgX+imgW+18)
	welcomePrevRect = shellRect{X: prevX, Y: arrowY, W: arrowSz, H: arrowSz}
	welcomeNextRect = shellRect{X: nextX, Y: arrowY, W: arrowSz, H: arrowSz}
	if welcomeHoverPart == "prev" {
		box(welcomePrevRect.X, welcomePrevRect.Y, arrowSz, arrowSz, arrowSz/2, p.hover)
	}
	ico("chevron-left", welcomePrevRect.cx(), welcomePrevRect.cy(), 18, p.label)
	if welcomeHoverPart == "next" {
		box(welcomeNextRect.X, welcomeNextRect.Y, arrowSz, arrowSz, arrowSz/2, p.hover)
	}
	ico("chevron-right", welcomeNextRect.cx(), welcomeNextRect.cy(), 18, p.label)

	// Slide title + subtitle + optional CTA.
	titleY := imgY + imgH + 22
	center(cx, titleY, pcFont18, trim(slide.title, max(160, w-64), pcFont18, 1), p.accent, 1)
	capEndY := drawLoginCenteredWrapped(cx, titleY+26, min(460, max(160, w-64)), pcFontBody, 0, 20, 2, slide.subtitle, p.fg)

	dotsY := capEndY + 18
	if slide.ctaLabel != "" {
		ctaW := max(108, width(slide.ctaLabel, pcFontBody, 1)+28)
		ctaR := shellRect{X: cx - ctaW/2, Y: capEndY + 6, W: ctaW, H: 32}
		welcomeCTARect = ctaR
		bg := p.btnPrimary
		if welcomeHoverPart == "cta" {
			bg = p.btnPrimaryHover
		}
		box(ctaR.X, ctaR.Y, ctaR.W, ctaR.H, 4, bg)
		center(ctaR.cx(), ctaR.cy(), pcFontBody, slide.ctaLabel, p.btnPrimaryFG, 1)
		dotsY = ctaR.bottom() + 18
	}

	// Bottom pagination dots (.slideshow__bottom__dot.selected).
	dotSz := 8
	dotGap := 10
	n := len(welcomeSlides)
	totalDotsW := n*dotSz + (n-1)*dotGap
	dotStartX := cx - totalDotsW/2
	for i := 0; i < n; i++ {
		dx := dotStartX + i*(dotSz+dotGap)
		hitR := shellRect{X: dx - 4, Y: dotsY - 4, W: dotSz + 8, H: dotSz + 8}
		welcomeDotRects = append(welcomeDotRects, hitR)
		dotCol := p.tileHover
		if i == welcomeSlideIdx {
			dotCol = p.accent
		} else if welcomeHoverPart == fmt.Sprintf("dot:%d", i) {
			dotCol = p.label
		}
		circle(dx, dotsY, dotSz, dotCol)
	}
}

func welcomeCarouselClick(x, y int) bool {
	if !welcomeCarouselVisible() || !welcomeAreaRect.contains(x, y) {
		return false
	}
	if welcomePrevRect.contains(x, y) {
		welcomeCarouselAdvance(-1)
		return true
	}
	if welcomeNextRect.contains(x, y) {
		welcomeCarouselAdvance(1)
		return true
	}
	if welcomeCTARect.contains(x, y) && welcomeSlideIdx >= 0 && welcomeSlideIdx < len(welcomeSlides) {
		if fn := welcomeSlides[welcomeSlideIdx].onCTA; fn != nil {
			fn()
		}
		return true
	}
	for i, dr := range welcomeDotRects {
		if dr.contains(x, y) {
			welcomeCarouselSelect(i)
			return true
		}
	}
	return true
}

func welcomeCarouselHover(x, y int) bool {
	if !welcomeCarouselVisible() {
		if welcomeHovered || welcomeHoverPart != "" {
			welcomeHovered = false
			welcomeHoverPart = ""
			return true
		}
		return false
	}
	inArea := welcomeAreaRect.contains(x, y)
	nextPart := ""
	if inArea {
		switch {
		case welcomePrevRect.contains(x, y):
			nextPart = "prev"
		case welcomeNextRect.contains(x, y):
			nextPart = "next"
		case welcomeCTARect.contains(x, y):
			nextPart = "cta"
		default:
			for i, dr := range welcomeDotRects {
				if dr.contains(x, y) {
					nextPart = fmt.Sprintf("dot:%d", i)
					break
				}
			}
		}
	}
	changed := inArea != welcomeHovered || nextPart != welcomeHoverPart
	welcomeHovered = inArea
	welcomeHoverPart = nextPart
	return changed
}

func chat() {
	p := theme
	cl := chatLeft()
	bodyTop := mainContentTopY()
	chatTop := bodyTop + headerH
	if len(people) == 0 || selected < 0 {
		hits = nil
		drawWelcomeCarousel(cl, bodyTop, W-cl, H-bodyTop)
		return
	}
	if selected >= len(people) {
		selected = len(people) - 1
		if selected < 0 {
			hits = nil
			drawWelcomeCarousel(cl, bodyTop, W-cl, H-bodyTop)
			return
		}
	}
	if selectedBlocked() {
		fill(cl, bodyTop, W-cl, H-bodyTop, p.chat)
		message := "Hội thoại ẩn · Mở từ danh bạ bằng mã PIN"
		if online != nil && !online.hidden.ready {
			message = "Đang tải trạng thái hội thoại ẩn…"
			if online.hidden.failed {
				message = "Chưa tải được danh sách hội thoại · Bấm để thử lại"
			}
		}
		center((cl+W)/2, H/2, pcFontChatTitle, message, p.sub, 1)
		hits = nil
		return
	}
	v := people[selected]
	r := split()

	// Chat Header (#header: height 68px, delegated to Wave 4B chat_header.go).
	drawChatHeaderV2(cl, bodyTop, r-cl, headerH)

	// Timeline canvas.
	compH := composerHeight()
	bottom := H - compH
	fill(cl, chatTop, r-cl, bottom-chatTop, p.chat)
	clipPush(cl, chatTop, r-cl, bottom-chatTop)
	if groups != nil {
		groups.drawChat(r, bottom)
	} else if selected == 3 {
		conversation(r, bottom)
	} else {
		mid := (cl + r) / 2
		boxAlpha(mid-47, bottom-223, 94, 23, pcDatePillR, p.stampAlpha.rgb, p.stampAlpha.a)
		center(mid, bottom-212, pcFontSmall, "Hôm nay", p.onColor, 0)
		user(selected, cl+chatPad, bottom-190, avaS)
		m := trim(v.preview, r-cl-120, pcFontInput, 0)
		bubble(cl+64, bottom-190, width(m, pcFontInput, 0)+24, 64, false)
		str(cl+76, bottom-168, pcFontInput, m, p.fg, 0)
		str(cl+76, bottom-143, pcFontFootnote, "14:40", p.bubbleTime, 0)
	}
	if m := sent[selected]; m != "" {
		m = trim(m, r-cl-128, pcFontInput, 0)
		w := width(m, pcFontInput, 0) + 24
		bubble(r-chatPad-w, bottom-72, w, 48, true)
		str(r-chatPad-w+12, bottom-48, pcFontInput, m, p.fg, 0)
	}
	clipPop()

	// Composer Chrome (.chat-box-bar + .chat-box-input).
	fill(cl, bottom, r-cl, compH, p.bg)
	fill(cl, bottom, r-cl, 1, p.dividerBold)
	if groups.picking() {
		timelineReplyRect = rect{}
		groups.selection.draw(r)
		return
	}
	if composerReadOnly() {
		timelineReplyRect = rect{}
		drawComposerLockBar(cl, r, bottom, compH)
		return
	}
	// 1. Exact 40px .chat-box-bar toolbar (padding: 0 8px, 32x32 btns, gap: 12px, 24px official icons).
	hoverFill := shade(0xe5e7eb, 0x38404a)
	for i, btn := range composerToolbarButtons(cl, bottom, r) {
		if btn.rect.right() > r-4 {
			break
		}
		active := composerToolbarBtnActive(btn.id)
		ink := p.iconPrimary
		if active {
			box(btn.rect.X, btn.rect.Y, btn.rect.W, btn.rect.H, 4, p.btnTonal)
			ink = p.accent
		} else if uiHover.zone == hoverComposerBtn && uiHover.id == i {
			box(btn.rect.X, btn.rect.Y, btn.rect.W, btn.rect.H, 4, hoverFill)
		}
		ico(btn.icon, btn.rect.cx(), btn.rect.cy(), btn.iconSz, ink)
	}

	// Top border of .chat-box-input (transitions to --border-focused when focused).
	if focus == "draft" {
		fill(cl, bottom+composerToolH, r-cl, 1, p.borderFocus)
	} else {
		fill(cl, bottom+composerToolH, r-cl, 1, p.lightLine)
	}

	// 2. .chat-box-input__heading (BELOW .chat-box-bar: Quote Banner + Urgency Chip + #linkPreview).
	drawComposerHeading(cl, r, bottom+composerToolH)

	// 3. .chat-input-container (Text Editor / Placeholders + .rtf-tools-v2 + Emoji + Send/Quick-Emoji).
	e := currentDraft()
	e.layout()
	emojiR, sendR := composerActionRects(cl, r, H)

	if e.rtfMode {
		drawRTFToolsBar(cl, r, emojiR.Y)
	}

	emojiActive := mediaDockActiveTrigger() == "emoji"
	emojiInk := p.iconPrimary
	if emojiActive {
		box(emojiR.X, emojiR.Y, emojiR.W, emojiR.H, 4, p.btnTonal)
		emojiInk = p.accent
	} else if uiHover.zone == hoverComposerBtn && uiHover.id == 10 {
		box(emojiR.X, emojiR.Y, emojiR.W, emojiR.H, 4, hoverFill)
	}
	ico("Emoji_24_Line", emojiR.cx(), emojiR.cy(), 24, emojiInk)

	showQuick := composerShowQuickEmoji()
	canSend := composerCanSend()
	if uiHover.zone == hoverComposerBtn && uiHover.id == 11 && (showQuick || canSend) {
		box(sendR.X, sendR.Y, sendR.W, sendR.H, 4, hoverFill)
	}
	if showQuick {
		qe := quickEmojiForSelected()
		if qe == "/-strong" {
			photo("like.png", sendR.cx()-11, sendR.cy()-11, 22, 22, 0)
		} else {
			center(sendR.cx(), sendR.cy(), 20, quickEmojiDisplay(qe), p.fg, 0)
		}
	} else {
		sendInk := p.iconDisabled
		if canSend {
			sendInk = shade(0x005ae0, 0x8fbfff) // --button-tertiary-primary-text
		}
		ico("Sent-msg_24_Line", sendR.cx(), sendR.cy(), 24, sendInk)
	}

	tx := draftX()
	composingDraft := e.composing()
	if draft == "" && !composingDraft {
		placeholder := composerPlaceholderForSelected(v.name)
		maxPH := max(24, r-cl-2*inputInset-74)
		if e.rtfMode {
			maxPH = max(24, r-cl-2*inputInset-8)
		}
		cy := e.lineY(0)
		str(tx, cy, pcFontInput, trim(placeholder, maxPH, pcFontInput, 0), p.soft, 0)
		if focus == "draft" {
			fill(tx, cy-10, 1, 21, p.fg)
		}
	} else {
		e.draw()
	}

	// 4. .chat-box-input__bottom (Inline .input-preview-area 72x72 media staging tray).
	if trayH := composerPreviewTrayHeight(); trayH > 0 {
		drawComposerPreviewTray(cl, r, H-trayH)
	}
}

type composerToolBtn struct {
	id     string
	icon   string
	iconSz int
	tip    string
	rect   shellRect
}

func composerPlaceholderForSelected(name string) string {
	if groups != nil && selected >= 0 && selected < len(groups.rows) {
		row := groups.rows[selected]
		if isCloudThreadSlot(selected) || isCloudThread(row.ID) {
			return "Nhập tin nhắn tới " + name
		}
		if isThreadOARow(row) {
			return "Nhập tin nhắn tới " + name
		}
		if row.IsE2EE || (online != nil && online.isE2EE(row.ID)) {
			return "Nhập @, tin nhắn mã hóa tới " + name
		}
		if policyForThread(row.ID).AutoDeleteMS > 0 {
			return "Nhập tin nhắn tự xóa gửi đến " + name
		}
	}
	return "Nhập @, tin nhắn tới " + name
}

func composerToolbarBtnActive(id string) bool {
	switch id {
	case "sticker":
		return mediaDockActiveTrigger() == "sticker"
	case "attach":
		return composerBarPop.open && composerBarPop.kind == "attach"
	case "contact":
		return social != nil && social.mode == "contact"
	case "screenshot_opt":
		return composerBarPop.open && composerBarPop.kind == "screenshot"
	case "rtf":
		return currentDraft().rtfMode
	case "quickmsg":
		return quickPop.open && quickPop.kind == "toolbar"
	case "bankcard":
		return bankCardPopoverOpen()
	case "more":
		return composerBarPop.open && composerBarPop.kind == "more"
	}
	return false
}

// composerToolbarButtons defines the exact left-to-right Zalo PC .chat-box-bar layout
// (padding: 0 8px, 32x32 btns, gap: 12px, Contact #4, Screenshot + flush 16px chevron #5, Bank Card #8).
func composerToolbarButtons(cl, barY, r int) []composerToolBtn {
	y := barY + (composerToolH-32)/2
	shotIcon := "Screenshot-Z_24_Line"
	shotTip := "Chụp kèm với cửa sổ Zalo (" + activeScreenshotHotkeyLabel(true) + ")"
	if !screenshotWithZalo {
		shotIcon = "Screenshot_24_Line"
		shotTip = "Chụp KHÔNG kèm cửa sổ Zalo (" + activeScreenshotHotkeyLabel(false) + ")"
	}
	chevIcon := "Chevron_Down_24_Filled"
	if composerBarPop.open && composerBarPop.kind == "screenshot" {
		chevIcon = "Chevron_Up_24_Filled"
	}
	isOA := false
	isCloud := false
	if groups != nil && selected >= 0 && selected < len(groups.rows) {
		row := groups.rows[selected]
		isOA = isThreadOARow(row)
		isCloud = isCloudThreadSlot(selected) || isCloudThread(row.ID)
	}
	attachTip := "Đính kèm File, Sản phẩm"
	if isOA || isCloud {
		attachTip = "Đính kèm File"
	}
	btns := make([]composerToolBtn, 0, 10)
	x := cl + 8
	add := func(id, icon string, sz, w int, tip string, gapAfter int) {
		btns = append(btns, composerToolBtn{
			id:     id,
			icon:   icon,
			iconSz: sz,
			tip:    tip,
			rect:   shellRect{x, y, w, 32},
		})
		x += w + gapAfter
	}
	add("sticker", "Sticker_24_Line", 24, 32, "Gửi Sticker", 12)
	add("photo", "Photo_24_Line", 24, 32, "Gửi hình ảnh", 12)
	add("attach", "Attach_24_Line", 24, 32, attachTip, 12)
	if !isOA && !isCloud {
		add("contact", "Namecard_24_Line", 24, 32, "Gửi danh thiếp", 12)
	}
	add("screenshot", shotIcon, 24, 32, shotTip, 0) // flush with chevron (ml-minus-12)
	add("screenshot_opt", chevIcon, 16, 16, "Chọn chế độ chụp màn hình", 12)
	add("rtf", "TextFormat_24_Line", 24, 32, "Định dạng tin nhắn (Ctrl+Shift+X)", 12)
	if !isOA {
		add("quickmsg", "Quick-msg", 24, 32, "Chèn tin nhắn nhanh", 12)
	}
	if !isOA && !isCloud {
		add("bankcard", "icon-outline-bank-card", 24, 32, "Gửi nhanh số tài khoản", 12)
	}
	add("more", "More_24_Line", 24, 32, "Tùy chọn thêm", 0)
	return btns
}

func bubble(x, y, w, h int, own bool) {
	p := theme
	c := p.received
	if own {
		c = p.sent
	}
	shadowBox(x, y, w, h, cardR, shadowBubble)
	box(x, y, w, h, cardR, c)
	if p == night && p.shadowBubbleInset.a > 0 {
		strokeBoxAlpha(x, y, w, h, cardR, p.shadowBubbleInset.rgb, p.shadowBubbleInset.a)
	}
}

func reaction(x, y int, love bool) {
	p := theme
	name := "like.png"
	if love {
		name = "heart.png"
	}
	shadowBox(x-68, y-11, 39, pcReactListH, pcReactListR, shadowBubble)
	box(x-68, y-11, 39, pcReactListH, pcReactListR, p.reactBg)
	photo(name, x-63, y-8, pcReactEmojiSz, pcReactEmojiSz, 0)
	n := "1"
	if reacted && love {
		n = "2"
	}
	str(x-44, y, pcFontFootnote, n, p.sub, 0)
	shadowBox(x-25, y-13, 26, 26, 13, shadowBubble)
	box(x-25, y-13, 26, 26, 13, p.reactBg)
	photo(name, x-21, y-9, 18, 18, 0)
}

func conversation(r, bottom int) {
	p := theme
	if sent[selected] != "" {
		bottom -= 78
	}
	cl := chatLeft()
	left := cl + chatPad + avaS + 8
	right := r - chatPad
	// The conversation is bottom anchored, like a chat scrolled to the latest message.
	start := bottom - 623
	user(selected, cl+chatPad, start, avaS)
	msg := "Quán này được nè, bà thấy sao?"
	bubble(left, start, width(msg, pcFontInput, 0)+2*cardPad, 44, false)
	str(left+cardPad, start+22, pcFontInput, msg, p.fg, 0)
	photo(pic(0), left, start+49, 240, 316, cardR)
	reaction(left+239, start+364, false)
	box(left, start+371, 45, 20, pcDatePillR, p.stampPillBg)
	center(left+22, start+381, pcFontFootnote, "14:40", p.onColor, 0)
	msg = "Nhìn đẹp ha, vậy T7 này nha"
	ww := width(msg, pcFontInput, 0) + 2*cardPad
	bubble(right-ww, bottom-229, ww, 45, true)
	str(right-ww+cardPad, bottom-207, pcFontInput, msg, p.fg, 0)
	user(selected, cl+chatPad, bottom-174, avaS)
	msg = "Ok luôn, hôm đó tui qua đón bà"
	bubble(left, bottom-174, width(msg, pcFontInput, 0)+2*cardPad, 45, false)
	str(left+cardPad, bottom-152, pcFontInput, msg, p.fg, 0)
	msg = "Ok nha, cuối tuần gặp"
	ww = width(msg, pcFontInput, 0) + 2*cardPad
	bubble(right-ww, bottom-121, ww, 67, true)
	str(right-ww+cardPad, bottom-100, pcFontInput, msg, p.fg, 0)
	str(right-ww+cardPad, bottom-72, pcFontFootnote, "14:45", p.bubbleTime, 0)
	reaction(right-3, bottom-53, true)
	box(right-82, bottom-35, 82, pcStatusPillH, pcStatusPillR, p.stampPillBg)
	ico("check", right-69, bottom-24, pcFontFootnote, p.onColor)
	ico("check", right-64, bottom-24, pcFontFootnote, p.onColor)
	str(right-54, bottom-24, pcFontFootnote, "Đã nhận", p.onColor, 0)
}

func drawInfoToggle(x, cy int, on bool) {
	p := theme
	bg := p.subtle
	knobX := x + 2
	if on {
		bg = p.activeBg
		knobX = x + 17
	}
	box(x, cy-10, 35, 20, 10, bg)
	circle(knobX, cy-8, 16, p.onColor)
}

func drawInfoSectionHeader(x, y int, key, title string) int {
	p := theme
	fill(x+1, y, rightW-1, pcInfoSecSepH, p.subtle)
	hdrCY := y + pcInfoSecSepH + pcInfoSecHdrH/2
	str(x+16, hdrCY, pcFont16, title, p.fg, 1)
	chevron := "icon-solid-down-1"
	if isInfoSectionCollapsed(key) {
		chevron = "solid-right-1"
	}
	ico(chevron, W-26, hdrCY, 12, p.label)
	return y + pcInfoSecSepH + pcInfoSecHdrH
}
