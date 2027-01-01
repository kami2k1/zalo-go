package desktop

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
)

// ============================================================================
// Wave 5C: zCloud 336px Anchored Promo/Grace Popover & Full 2-Pane ZCLOUD_PAGE
// ============================================================================

const (
	zcloudPromoDismissKey = "zcloud-promo-dismissed-v1"
	zcloudAutoOffloadKey  = "zcloud-auto-offload-v1"
	zcloudPopoverW        = 336
	zcloudSidebarW        = 344
	zcloudFreeQuotaBytes  = int64(500) << 20 // 500 MiB baseline display quota
)

type zcloudTab int

const (
	zcloudTabData zcloudTab = iota
	zcloudTabMyCloud
	zcloudTabPlan
	zcloudTabSupport
)

type zcloudSortCol int

const (
	zcloudSortSize zcloudSortCol = iota
	zcloudSortName
	zcloudSortRecent
)

type zcloudHit struct {
	r       shellRect
	id      string
	onClick func(mx, my int)
}

func (h zcloudHit) contains(x, y int) bool { return h.r.contains(x, y) }

type zcloudBreakdownResult struct {
	bd  LocalStorageBreakdown
	err error
}

type zcloudPopoverState struct {
	open           bool
	anchor         rect
	bounds         shellRect
	graceMode      bool
	graceDaysLeft  int
	graceUsedBytes int64
	graceQuota     int64
	hits           []zcloudHit
	hoverID        string
}

type zcloudWorkspaceState struct {
	tab          zcloudTab
	sortCol      zcloudSortCol
	sortAsc      bool
	autoOffload  bool
	prefsLoaded  bool
	loading      bool
	loaded       bool
	breakdown    LocalStorageBreakdown
	errMsg       string
	scrollY      int
	contentH     int
	viewH        int
	bounds       shellRect
	hits         []zcloudHit
	hoverID      string
	breakdownCh  chan zcloudBreakdownResult
	snackbarText string
}

var (
	zcloudPop = &zcloudPopoverState{}
	zcloudWS  = &zcloudWorkspaceState{
		tab:     zcloudTabData,
		sortCol: zcloudSortSize,
	}
	zcloudDismissCache struct {
		loaded    bool
		dismissed bool
	}
)

// --- Persistence Helpers ---

func zcloudPromoDismissed() bool {
	if zcloudDismissCache.loaded {
		return zcloudDismissCache.dismissed
	}
	var dismissed bool
	if local != nil {
		dismissed = local.pref(zcloudPromoDismissKey) == "1"
	} else if online != nil && online.archive != nil {
		_ = online.archive.readSettingQueued(zcloudPromoDismissKey, &dismissed)
	}
	zcloudDismissCache.dismissed = dismissed
	zcloudDismissCache.loaded = true
	return dismissed
}

func setZCloudPromoDismissed(v bool) {
	zcloudDismissCache.dismissed = v
	zcloudDismissCache.loaded = true
	if local != nil {
		if v {
			local.savePref(zcloudPromoDismissKey, "1")
		} else {
			local.savePref(zcloudPromoDismissKey, "0")
		}
		return
	}
	if online != nil && online.archive != nil {
		_ = online.archive.QueueSetting(zcloudPromoDismissKey, v)
	}
}

func resetZCloudState() {
	zcloudDismissCache.loaded = false
	zcloudDismissCache.dismissed = false
	zcloudPop = &zcloudPopoverState{}
	zcloudWS = &zcloudWorkspaceState{
		tab:     zcloudTabData,
		sortCol: zcloudSortSize,
	}
}

func (ws *zcloudWorkspaceState) loadPrefs() {
	if ws.prefsLoaded {
		return
	}
	ws.prefsLoaded = true
	if local != nil {
		ws.autoOffload = local.pref(zcloudAutoOffloadKey) == "1"
	} else if online != nil && online.archive != nil {
		var on bool
		if online.archive.readSettingQueued(zcloudAutoOffloadKey, &on) == nil {
			ws.autoOffload = on
		}
	}
}

func (ws *zcloudWorkspaceState) setAutoOffload(on bool) {
	ws.autoOffload = on
	ws.prefsLoaded = true
	if local != nil {
		if on {
			local.savePref(zcloudAutoOffloadKey, "1")
		} else {
			local.savePref(zcloudAutoOffloadKey, "0")
		}
		return
	}
	if online != nil && online.archive != nil {
		_ = online.archive.QueueSetting(zcloudAutoOffloadKey, on)
	}
}

// ============================================================================
// Cross-Wave Public Entrypoints (Contract with Wave 5A)
// ============================================================================

func setZCloudGracePeriod(daysLeft int, usedBytes, quotaBytes int64) {
	zcloudPop.graceMode = daysLeft > 0
	zcloudPop.graceDaysLeft = daysLeft
	zcloudPop.graceUsedBytes = usedBytes
	zcloudPop.graceQuota = quotaBytes
}

func openZCloudPopover(anchor rect) {
	closeMenu()
	closeUserStatusPopover()
	closeBizToolsPopover()
	closeBankCardPopover()
	if zcloudPop.open {
		closeZCloudPopover()
		wakeUI()
		return
	}
	// If user already dismissed the promo and is not in grace-period warning,
	// clicking the zCloud rail icon goes straight to the full ZCLOUD_PAGE workspace.
	if zcloudPromoDismissed() && !zcloudPop.graceMode {
		openZCloudWorkspace()
		return
	}
	zcloudPop.anchor = anchor
	zcloudPop.open = true
	zcloudPop.hoverID = ""
	wakeUI()
}

func openZCloudWorkspace() {
	closeZCloudPopover()
	closeMenu()
	closeUserStatusPopover()
	closeBizToolsPopover()
	closeBankCardPopover()
	zcloudWS.loadPrefs()
	if switchMainNavTab != nil {
		switchMainNavTab("zcloud")
	}
	zcloudWS.refreshBreakdown()
	wakeUI()
}

func zcloudPopoverOpen() bool {
	return zcloudPop.open
}

func closeZCloudPopover() {
	zcloudPop.open = false
	zcloudPop.hits = nil
}

// ============================================================================
// 336px Anchored ZCLOUD_PROMO_CONTENT / Grace-Period Popover
// ============================================================================

func computeZCloudPopoverBounds(anchor rect) shellRect {
	popW := zcloudPopoverW
	popH := 304
	if zcloudPop.graceMode {
		popH = 316
	}
	px := int(anchor.X) + int(anchor.W) + 10
	if px <= 10 {
		px = navW + 10
	}
	if px+popW > W-12 {
		px = max(12, W-popW-12)
	}
	py := int(anchor.Y) + int(anchor.H)/2 - popH/2
	if py+popH > H-12 {
		py = H - popH - 12
	}
	if py < titleH+8 {
		py = titleH + 8
	}
	return shellRect{X: px, Y: py, W: popW, H: popH}
}

func drawZCloudPopover() {
	if !zcloudPop.open {
		return
	}
	p := theme
	r := computeZCloudPopoverBounds(zcloudPop.anchor)
	zcloudPop.bounds = r
	zcloudPop.hits = zcloudPop.hits[:0]

	tdShadow(r.X, r.Y, r.W, r.H, 8, shadowOverlay)
	// Inverse-subtle deep navy card matching .zcloud-promo-content
	bg := uint32(0x16243d)
	if zcloudPop.graceMode {
		bg = uint32(0x2a1d15)
	}
	tdBox(r.X, r.Y, r.W, r.H, 8, bg)
	tdStroke(r.X, r.Y, r.W, r.H, 8, p.border)

	// Dismiss X button (top-right)
	closeR := shellRect{X: r.right() - 36, Y: r.Y + 10, W: 26, H: 26}
	if zcloudPop.hoverID == "zc:close" {
		tdBoxAlpha(closeR.X, closeR.Y, closeR.W, closeR.H, 13, white, 36)
	}
	tdIco("Close_24_Line", closeR.cx(), closeR.cy(), 16, white)
	zcloudPop.hits = append(zcloudPop.hits, zcloudHit{
		r:  closeR,
		id: "zc:close",
		onClick: func(int, int) {
			zcloudPop.open = false
		},
	})

	// Hero artwork (assets/pc/on-cloud.svg or z-cloud-no.svg for grace)
	artName := "on-cloud.svg"
	if zcloudPop.graceMode {
		artName = "z-cloud-no.svg"
	}
	artDrawn := false
	if todoCanDraw() {
		artDrawn = drawPCAsset(artName, r.X+(r.W-76)/2, r.Y+18, 76, 62)
	}
	if !artDrawn {
		tdCircle(r.X+(r.W-56)/2, r.Y+20, 56, 0x0068ff)
		tdIco("zCloud_24_Filled", r.cx(), r.Y+48, 28, white)
	}

	if zcloudPop.graceMode {
		title := fmt.Sprintf("zCloud hết hạn sau %d ngày", max(1, zcloudPop.graceDaysLeft))
		tdCenter(r.cx(), r.Y+104, pcFont16, title, white, 1)
		used := dataSize(zcloudPop.graceUsedBytes)
		quota := dataSize(max(zcloudFreeQuotaBytes, zcloudPop.graceQuota))
		sub1 := fmt.Sprintf("Đang sử dụng %s / %s miễn phí.", used, quota)
		sub2 := "Gia hạn hoặc dọn dẹp để tránh mất tệp trên zCloud."
		tdCenter(r.cx(), r.Y+132, pcFontSmall, sub1, 0xd4d7de, 0)
		tdCenter(r.cx(), r.Y+152, pcFont12, sub2, 0x9facbc, 0)

		// Storage bar inside grace popover
		barR := shellRect{X: r.X + 20, Y: r.Y + 174, W: r.W - 40, H: 8}
		tdBox(barR.X, barR.Y, barR.W, barR.H, 4, 0x3b485e)
		fillW := barR.W * 85 / 100
		if zcloudPop.graceQuota > 0 {
			fillW = int(min(int64(barR.W), max(12, zcloudPop.graceUsedBytes*int64(barR.W)/zcloudPop.graceQuota)))
		}
		tdBox(barR.X, barR.Y, fillW, barR.H, 4, 0xff7e29)

		ctaR := shellRect{X: r.X + 20, Y: r.Y + 204, W: r.W - 40, H: 36}
		tdBox(ctaR.X, ctaR.Y, ctaR.W, ctaR.H, 6, 0x0068ff)
		tdCenter(ctaR.cx(), ctaR.cy(), pcFontBody, "Xem dữ liệu & Gia hạn", white, 1)
		zcloudPop.hits = append(zcloudPop.hits, zcloudHit{
			r:  ctaR,
			id: "zc:open",
			onClick: func(int, int) {
				openZCloudWorkspace()
			},
		})
	} else {
		tdCenter(r.cx(), r.Y+104, pcFont16, "Lưu trữ an toàn với zCloud", white, 1)
		tdCenter(r.cx(), r.Y+132, pcFontSmall, "Tự động sao lưu tin nhắn, ảnh, video và tệp", 0xd4d7de, 0)
		tdCenter(r.cx(), r.Y+152, pcFontSmall, "đồng bộ mượt mà giữa mọi thiết bị Zalo.", 0xd4d7de, 0)

		// Primary CTA -> Full ZCLOUD_PAGE
		ctaR := shellRect{X: r.X + 20, Y: r.Y + 186, W: r.W - 40, H: 36}
		ctaBg := uint32(0x0068ff)
		if zcloudPop.hoverID == "zc:open" {
			ctaBg = 0x3384ff
		}
		tdBox(ctaR.X, ctaR.Y, ctaR.W, ctaR.H, 6, ctaBg)
		tdCenter(ctaR.cx(), ctaR.cy(), pcFontBody, "Mở quản lý zCloud", white, 1)
		zcloudPop.hits = append(zcloudPop.hits, zcloudHit{
			r:  ctaR,
			id: "zc:open",
			onClick: func(int, int) {
				openZCloudWorkspace()
			},
		})
	}

	// Secondary dismiss persistence CTA ("Không hiện lại thông báo này")
	disR := shellRect{X: r.X + 20, Y: r.bottom() - 48, W: r.W - 40, H: 32}
	if zcloudPop.hoverID == "zc:dismiss" {
		tdBoxAlpha(disR.X, disR.Y, disR.W, disR.H, 6, white, 20)
	}
	tdCenter(disR.cx(), disR.cy(), pcFont12, "Không hiện lại · Mở thẳng zCloud lần sau", 0x9facbc, 0)
	zcloudPop.hits = append(zcloudPop.hits, zcloudHit{
		r:  disR,
		id: "zc:dismiss",
		onClick: func(int, int) {
			setZCloudPromoDismissed(true)
			zcloudPop.open = false
			openZCloudWorkspace()
		},
	})
}

func zcloudPopoverClick(x, y int) bool {
	if !zcloudPop.open {
		return false
	}
	if !zcloudPop.bounds.contains(x, y) {
		closeZCloudPopover()
		return true
	}
	for i := len(zcloudPop.hits) - 1; i >= 0; i-- {
		if zcloudPop.hits[i].contains(x, y) {
			if zcloudPop.hits[i].onClick != nil {
				zcloudPop.hits[i].onClick(x, y)
			}
			return true
		}
	}
	return true
}

func zcloudPopoverHover(x, y int) bool {
	if !zcloudPop.open {
		return false
	}
	prev := zcloudPop.hoverID
	zcloudPop.hoverID = ""
	if zcloudPop.bounds.contains(x, y) {
		for i := len(zcloudPop.hits) - 1; i >= 0; i-- {
			if zcloudPop.hits[i].contains(x, y) {
				zcloudPop.hoverID = zcloudPop.hits[i].id
				break
			}
		}
	}
	return zcloudPop.hoverID != prev
}

// ============================================================================
// Full 2-Pane ZCLOUD_PAGE Workspace (344px cloud-tool-sidebar + Main Canvas)
// ============================================================================

func (ws *zcloudWorkspaceState) refreshBreakdown() {
	ws.loadPrefs()
	if online != nil && online.archive != nil {
		ws.loading = true
		ch := make(chan zcloudBreakdownResult, 1)
		ws.breakdownCh = ch
		arch := online.archive
		ctx := todoAsyncCtx()
		go func() {
			bd, err := arch.StorageBreakdown(ctx)
			ch <- zcloudBreakdownResult{bd: bd, err: err}
			wakeUI()
		}()
		return
	}
	// Sample/offline fallback metrics built from groups.rows so UI always renders real data.
	bd := LocalStorageBreakdown{RefreshedAt: time.Now().UnixMilli()}
	if groups != nil {
		for i, r := range groups.rows {
			name := r.Name
			if i < len(people) && people[i].name != "" {
				name = people[i].name
			}
			msgCount := int64(max(1, r.Received))
			if local != nil {
				var n int64
				if local.QueryRow("SELECT count(*) FROM messages WHERE cid=?", i).Scan(&n) == nil {
					msgCount = n
				}
			}
			estBytes := msgCount * 1024
			isMyDocs := isCloudOfMeTitle(name)
			if !isMyDocs && online != nil && online.c != nil && isCloudOfMeThread(online.c, r.ID) {
				isMyDocs = true
			}
			bd.Threads = append(bd.Threads, ThreadStorageStat{
				Thread:       r.ID,
				Name:         name,
				Direct:       r.Direct,
				Cloud:        isMyDocs,
				MessageCount: msgCount,
				BodyBytes:    estBytes,
				LastAt:       r.At,
			})
			bd.TotalMessages += msgCount
			bd.ArchiveBytes += estBytes
			if isMyDocs {
				bd.CloudMessages += msgCount
			} else if r.Direct {
				bd.DirectMessages += msgCount
			} else {
				bd.GroupMessages += msgCount
			}
		}
		bd.TotalThreads = len(bd.Threads)
		bd.TotalDiskBytes = bd.ArchiveBytes
	}
	ws.breakdown = bd
	ws.loaded = true
	ws.loading = false
}

func zcloudWorkspacePoll() bool {
	if zcloudWS.breakdownCh == nil {
		return false
	}
	select {
	case res := <-zcloudWS.breakdownCh:
		zcloudWS.breakdownCh = nil
		zcloudWS.loading = false
		zcloudWS.loaded = true
		if res.err != nil {
			zcloudWS.errMsg = "Không đọc được thống kê dữ liệu trên máy"
		} else {
			zcloudWS.errMsg = ""
			zcloudWS.breakdown = res.bd
		}
		return true
	default:
		return false
	}
}

func (ws *zcloudWorkspaceState) addHit(r shellRect, id string, fn func(mx, my int)) {
	ws.hits = append(ws.hits, zcloudHit{r: r, id: id, onClick: fn})
}

func drawZCloudWorkspace(x, y, w, h int) {
	if w <= 0 || h <= 0 {
		return
	}
	ws := zcloudWS
	ws.loadPrefs()
	if !ws.loaded && !ws.loading {
		ws.refreshBreakdown()
	}
	ws.bounds = shellRect{X: x, Y: y, W: w, H: h}
	ws.hits = ws.hits[:0]

	p := theme
	sideW := min(zcloudSidebarW, max(220, w*36/100))
	if w >= 720 {
		sideW = zcloudSidebarW
	}
	mainX := x + sideW
	mainW := max(0, w-sideW)

	// --- 1. Left 344px cloud-tool-sidebar ---
	tdFill(x, y, sideW, h, p.bg)
	tdFill(x+sideW-1, y, 1, h, p.line)

	// 64px Header
	hdrH := 64
	tdIco("zCloud_24_Filled", x+28, y+hdrH/2, 24, p.accent)
	tdStr(x+48, y+hdrH/2, pcFont18, "zCloud", p.fg, 1)
	backR := shellRect{X: x + sideW - 40, Y: y + (hdrH-28)/2, W: 28, H: 28}
	if ws.hoverID == "zc:back" {
		tdBox(backR.X, backR.Y, backR.W, backR.H, 14, p.hover)
	}
	tdIco("Close_24_Line", backR.cx(), backR.cy(), 18, p.sub)
	ws.addHit(backR, "zc:back", func(int, int) {
		if switchMainNavTab != nil {
			switchMainNavTab("messages")
		}
	})
	tdFill(x, y+hdrH-1, sideW-1, 1, p.lightLine)

	// Embedded Quota Progress Card (Fo.a)
	bd := ws.breakdown
	qCard := shellRect{X: x + 12, Y: y + hdrH + 12, W: sideW - 25, H: 84}
	tdBox(qCard.X, qCard.Y, qCard.W, qCard.H, 8, p.infoBg)
	tdStroke(qCard.X, qCard.Y, qCard.W, qCard.H, 8, p.borderSubtle)
	tdStr(qCard.X+12, qCard.Y+18, pcFontSmall, "Dung lượng đã dùng", p.fg, 1)
	tdEnd(qCard.right()-12, qCard.Y+18, pcFont12, fmt.Sprintf("%s / %s", dataSize(bd.TotalDiskBytes), dataSize(zcloudFreeQuotaBytes)), p.accent, 1)
	drawSegmentedStorageBar(qCard.X+12, qCard.Y+36, qCard.W-24, 8, bd)
	tdStr(qCard.X+12, qCard.Y+62, 11, fmt.Sprintf("%d hội thoại · %d tin nhắn đã lưu", bd.TotalThreads, bd.TotalMessages), p.sub, 0)

	var curClient *zalo.Client
	if online != nil {
		curClient = online.c
	}
	// 4 Exact Navigation Tabs
	navItems := []struct {
		tab   zcloudTab
		icon  string
		label string
	}{
		{zcloudTabData, "Storage_24_Line", "Dữ liệu trò chuyện"},
		{zcloudTabMyCloud, cloudOfMeIcon(curClient, false), cloudOfMeDisplayName(curClient)},
		{zcloudTabPlan, "upgrade-account", "Thông tin gói zCloud"},
		{zcloudTabSupport, "ChatHelp_24_Line", "Hỗ trợ"},
	}
	ny := qCard.bottom() + 14
	for _, it := range navItems {
		it := it
		nr := shellRect{X: x + 8, Y: ny, W: sideW - 17, H: 46}
		id := fmt.Sprintf("zc:tab:%d", it.tab)
		active := ws.tab == it.tab
		if active {
			tdBox(nr.X, nr.Y, nr.W, nr.H, 6, p.selected)
		} else if ws.hoverID == id {
			tdBox(nr.X, nr.Y, nr.W, nr.H, 6, p.hover)
		}
		icColor := p.iconPrimary
		if active {
			icColor = p.accent
		}
		tdIco(it.icon, nr.X+22, nr.cy(), 20, icColor)
		tdStr(nr.X+42, nr.cy(), pcFontBody, it.label, p.fg, map[bool]int{true: 1, false: 0}[active])
		ws.addHit(nr, id, func(int, int) {
			ws.tab = it.tab
			ws.scrollY = 0
		})
		ny += 50
	}

	// --- 2. Right Main Canvas ---
	tdFill(mainX, y, mainW, h, p.chat)
	tdFill(mainX, y, mainW, hdrH, p.bg)
	tdFill(mainX, y+hdrH-1, mainW, 1, p.line)

	pageTitle := navItems[int(ws.tab)].label
	tdStr(mainX+20, y+hdrH/2, pcFont18, pageTitle, p.fg, 1)

	// Top-right refresh button
	refR := shellRect{X: mainX + mainW - 122, Y: y + (hdrH-32)/2, W: 102, H: 32}
	refBg := p.btnTonal
	if ws.hoverID == "zc:refresh" {
		refBg = p.btnTonalHover
	}
	tdBox(refR.X, refR.Y, refR.W, refR.H, 6, refBg)
	tdIco("icon-outline-sync", refR.X+18, refR.cy(), 15, p.btnTonalFG)
	tdStr(refR.X+32, refR.cy(), pcFontSmall, "Làm mới", p.btnTonalFG, 1)
	ws.addHit(refR, "zc:refresh", func(int, int) { ws.refreshBreakdown() })

	bodyY := y + hdrH
	bodyH := max(0, h-hdrH)
	ws.viewH = bodyH

	tdClipPush(mainX, bodyY, mainW, bodyH)
	switch ws.tab {
	case zcloudTabData:
		ws.drawDataCanvas(mainX, bodyY, mainW, bodyH, bd)
	case zcloudTabMyCloud:
		ws.drawMyCloudCanvas(mainX, bodyY, mainW, bodyH, bd)
	case zcloudTabPlan:
		ws.drawPlanCanvas(mainX, bodyY, mainW, bodyH, bd)
	case zcloudTabSupport:
		ws.drawSupportCanvas(mainX, bodyY, mainW, bodyH, bd)
	}
	tdClipPop()

	if ws.contentH > ws.viewH {
		tdScrollbar(mainX+mainW-7, bodyY+4, max(20, bodyH-8), ws.contentH, ws.viewH, ws.scrollY)
	}

	// Bottom Download / Background Sync Snackbar (El)
	ws.drawSyncSnackbar(mainX, y+h-56, mainW)
}

func drawSegmentedStorageBar(x, y, w, h int, bd LocalStorageBreakdown) {
	p := theme
	tdBox(x, y, w, h, h/2, p.tile)
	totalRef := max(zcloudFreeQuotaBytes, bd.TotalDiskBytes)
	if totalRef <= 0 || bd.TotalDiskBytes <= 0 {
		return
	}
	segs := []struct {
		bytes int64
		color uint32
	}{
		{bd.ArchiveBytes, 0x0068ff},   // Tin nhắn & CSDL mã hóa
		{bd.DownloadsBytes, 0x37b361}, // Tệp & Ảnh tải về
		{bd.ExportsBytes, 0xff7e29},   // Tệp xuất
		{bd.StagingBytes, 0x6f3fcf},   // Bộ nhớ đệm đồng bộ
	}
	cx := x
	for _, seg := range segs {
		if seg.bytes <= 0 {
			continue
		}
		sw := int(seg.bytes * int64(w) / totalRef)
		if sw < 4 {
			sw = 4
		}
		if cx+sw > x+w {
			sw = x + w - cx
		}
		if sw <= 0 {
			break
		}
		tdBox(cx, y, sw, h, min(h/2, sw/2), seg.color)
		cx += sw + 1
	}
}

func (ws *zcloudWorkspaceState) drawDataCanvas(x, y, w, h int, bd LocalStorageBreakdown) {
	p := theme
	pad := 20
	cw := max(260, w-2*pad)
	cx := x + pad
	cy := y + 16 - ws.scrollY

	// Card 1: Segmented Storage Breakdown + Legend (Wo)
	c1H := 124
	tdBox(cx, cy, cw, c1H, 8, p.bg)
	tdStroke(cx, cy, cw, c1H, 8, p.borderSubtle)
	tdStr(cx+16, cy+22, pcFont16, "Phân bổ dung lượng lưu trữ", p.fg, 1)
	tdEnd(cx+cw-16, cy+22, pcFont16, dataSize(bd.TotalDiskBytes), p.accent, 1)
	drawSegmentedStorageBar(cx+16, cy+44, cw-32, 12, bd)

	// Legend (.cloud-legend__legends)
	legends := []struct {
		label string
		bytes int64
		color uint32
	}{
		{"Tin nhắn", bd.ArchiveBytes, 0x0068ff},
		{"Tệp tải về", bd.DownloadsBytes, 0x37b361},
		{"Tệp xuất", bd.ExportsBytes, 0xff7e29},
		{"Bộ nhớ đệm", bd.StagingBytes, 0x6f3fcf},
	}
	lx := cx + 16
	ly := cy + 76
	for _, lg := range legends {
		txt := fmt.Sprintf("%s (%s)", lg.label, dataSize(lg.bytes))
		tw := tdWidth(txt, pcFont12, 0) + 22
		if lx+tw > cx+cw-16 {
			lx = cx + 16
			ly += 20
		}
		tdCircle(lx, ly-4, 8, lg.color)
		tdStr(lx+14, ly, pcFont12, txt, p.sub, 0)
		lx += tw + 14
	}
	cy += c1H + 14

	// Card 2: Auto-Offload & Cache Control (.cloud-tool__setting__offload)
	c2H := 76
	tdBox(cx, cy, cw, c2H, 8, p.bg)
	tdStroke(cx, cy, cw, c2H, 8, p.borderSubtle)
	tdStr(cx+16, cy+24, pcFontBody, "Tự động tối ưu dung lượng trên máy", p.fg, 1)
	tdStr(cx+16, cy+48, pcFont12, "Tự động giải phóng bộ nhớ đệm sau khi đồng bộ an toàn lên zCloud", p.sub, 0)
	togR := shellRect{X: cx + cw - 58, Y: cy + 26, W: 42, H: 24}
	if todoCanDraw() {
		drawInfoToggle(togR.X, togR.cy(), ws.autoOffload)
	}
	ws.addHit(clipRectY(togR, y, y+h), "zc:offload", func(int, int) {
		ws.setAutoOffload(!ws.autoOffload)
	})
	if online != nil && online.archive != nil {
		cleanR := shellRect{X: cx + cw - 188, Y: cy + 22, W: 120, H: 32}
		tdBox(cleanR.X, cleanR.Y, cleanR.W, cleanR.H, 6, p.tile)
		tdCenter(cleanR.cx(), cleanR.cy(), pcFont12, "Dọn bộ nhớ đệm", p.fg, 1)
		ws.addHit(clipRectY(cleanR, y, y+h), "zc:compact", func(int, int) {
			if err := online.archive.CompactCache(); err != nil {
				notice("Không dọn được bộ nhớ đệm")
			} else {
				notice("Đã tối ưu bộ nhớ đệm cục bộ")
				ws.refreshBreakdown()
			}
		})
	}
	cy += c2H + 14

	// Card 3: Sortable 3-Column Conversation Storage Table (qo)
	threads := slices.Clone(bd.Threads)
	sort.SliceStable(threads, func(i, j int) bool {
		var less bool
		switch ws.sortCol {
		case zcloudSortName:
			less = strings.ToLower(threads[i].Name) < strings.ToLower(threads[j].Name)
		case zcloudSortRecent:
			less = threads[i].LastAt < threads[j].LastAt
		default:
			less = threads[i].BodyBytes < threads[j].BodyBytes
		}
		if ws.sortAsc {
			return less
		}
		return !less
	})

	rowCount := len(threads)
	tblH := 44 + max(1, rowCount)*56 + 12
	tdBox(cx, cy, cw, tblH, 8, p.bg)
	tdStroke(cx, cy, cw, tblH, 8, p.borderSubtle)

	colRecentW := 150
	colSizeW := 136
	colConvW := max(120, cw-colSizeW-colRecentW)

	// Sortable Header Row
	hdrY := cy
	tdFill(cx+1, hdrY+43, cw-2, 1, p.lightLine)
	drawSortHdr := func(col zcloudSortCol, hx, hw int, label string, alignRight bool) {
		hr := shellRect{X: hx, Y: hdrY, W: hw, H: 44}
		arrow := ""
		if ws.sortCol == col {
			if ws.sortAsc {
				arrow = " ▲"
			} else {
				arrow = " ▼"
			}
		}
		clr := p.sub
		if ws.sortCol == col {
			clr = p.accent
		}
		if alignRight {
			tdEnd(hr.right()-14, hr.cy(), pcFont12, label+arrow, clr, 1)
		} else {
			tdStr(hr.X+16, hr.cy(), pcFont12, label+arrow, clr, 1)
		}
		ws.addHit(clipRectY(hr, y, y+h), fmt.Sprintf("zc:sort:%d", col), func(int, int) {
			if ws.sortCol == col {
				ws.sortAsc = !ws.sortAsc
			} else {
				ws.sortCol = col
				ws.sortAsc = false
			}
		})
	}
	drawSortHdr(zcloudSortName, cx, colConvW, "Hội thoại", false)
	drawSortHdr(zcloudSortSize, cx+colConvW, colSizeW, "Dung lượng", true)
	drawSortHdr(zcloudSortRecent, cx+colConvW+colSizeW, colRecentW, "Tin nhắn gần nhất", true)

	ry := hdrY + 46
	if len(threads) == 0 {
		tdCenter(cx+cw/2, ry+28, pcFontSmall, "Chưa có dữ liệu hội thoại được lưu trên máy", p.sub, 0)
		ry += 56
	} else {
		for idx, th := range threads {
			th := th
			rrRow := shellRect{X: cx + 6, Y: ry, W: cw - 12, H: 52}
			id := fmt.Sprintf("zc:row:%d:%s", idx, th.Thread)
			if rrRow.bottom() >= y && rrRow.Y < y+h {
				if ws.hoverID == id {
					tdBox(rrRow.X, rrRow.Y, rrRow.W, rrRow.H, 6, p.hover)
				}
				slot := findThreadSlotByID(th.Thread)
				if todoCanDraw() {
					drawMemberAvatar(slot, th.Thread.String(), th.Name, "", rrRow.X+10, rrRow.Y+6, 40)
				}
				name := th.Name
				if name == "" {
					name = th.Thread.String()
				}
				tdStr(rrRow.X+60, rrRow.Y+18, pcFontBody, tdTrim(name, colConvW-74, pcFontBody, 1), p.fg, 1)
				tdStr(rrRow.X+60, rrRow.Y+36, pcFont12, fmt.Sprintf("%d tin nhắn", th.MessageCount), p.sub, 0)
				tdEnd(cx+colConvW+colSizeW-14, rrRow.cy(), pcFontSmall, dataSize(th.BodyBytes), p.fg, 1)
				lastStr := "—"
				if th.LastAt > 0 {
					lastStr = time.UnixMilli(th.LastAt).In(time.Local).Format("02/01/2006")
				}
				tdEnd(cx+cw-14, rrRow.cy(), pcFont12, lastStr, p.sub, 0)
				ws.addHit(clipRectY(rrRow, y, y+h), id, func(int, int) {
					if th.Cloud {
						openCloudOfMe()
						return
					}
					if s := findThreadSlotByID(th.Thread); s >= 0 {
						if switchMainNavTab != nil {
							switchMainNavTab("messages")
						}
						focusConversation(s)
					}
				})
			}
			ry += 56
		}
	}
	cy += tblH + 24
	ws.contentH = (cy - (y - ws.scrollY)) + 40
}

func (ws *zcloudWorkspaceState) drawMyCloudCanvas(x, y, w, h int, bd LocalStorageBreakdown) {
	p := theme
	pad := 20
	cw := max(260, w-2*pad)
	cx := x + pad
	cy := y + 20 - ws.scrollY

	cardH := 232
	tdBox(cx, cy, cw, cardH, 8, p.bg)
	tdStroke(cx, cy, cw, cardH, 8, p.borderSubtle)
	var curClient *zalo.Client
	if online != nil {
		curClient = online.c
	}
	myDocsName := cloudOfMeDisplayName(curClient)
	if !todoCanDraw() || !drawPCAsset("on-cloud.svg", cx+20, cy+20, 72, 58) {
		tdCircle(cx+24, cy+22, 52, p.infoBg)
		tdIco(cloudOfMeIcon(curClient, false), cx+50, cy+48, 26, p.accent)
	}
	tdStr(cx+108, cy+34, pcFont18, myDocsName, p.fg, 1)
	tdStr(cx+108, cy+58, pcFontSmall, "Lưu và đồng bộ tin nhắn, ảnh, video và tệp cá nhân giữa mọi thiết bị.", p.sub, 0)
	tdStr(cx+20, cy+108, pcFontBody, fmt.Sprintf("Tin nhắn %s đã lưu trên máy: %d tin nhắn", myDocsName, bd.CloudMessages), p.fg, 0)
	tdStr(cx+20, cy+132, pcFont12, fmt.Sprintf("Nhấn nút bên dưới để mở trực tiếp hội thoại %s.", myDocsName), p.sub, 0)

	openR := shellRect{X: cx + 20, Y: cy + 164, W: 216, H: 38}
	tdBox(openR.X, openR.Y, openR.W, openR.H, 6, p.btnPrimary)
	tdCenter(openR.cx(), openR.cy(), pcFontBody, "Mở "+myDocsName, p.btnPrimaryFG, 1)
	ws.addHit(clipRectY(openR, y, y+h), "zc:openCloud", func(int, int) {
		openCloudOfMe()
	})
	ws.contentH = cardH + 40
}

func (ws *zcloudWorkspaceState) drawPlanCanvas(x, y, w, h int, bd LocalStorageBreakdown) {
	p := theme
	pad := 20
	cw := max(260, w-2*pad)
	cx := x + pad
	cy := y + 20 - ws.scrollY

	cardH := 264
	tdBox(cx, cy, cw, cardH, 8, p.bg)
	tdStroke(cx, cy, cw, cardH, 8, p.borderSubtle)
	tdStr(cx+20, cy+26, pcFont18, "Gói zCloud hiện tại · Miễn phí", p.fg, 1)
	tdStr(cx+20, cy+52, pcFontSmall, fmt.Sprintf("Dung lượng đang dùng: %s / %s", dataSize(bd.TotalDiskBytes), dataSize(zcloudFreeQuotaBytes)), p.sub, 0)
	drawSegmentedStorageBar(cx+20, cy+74, cw-40, 12, bd)

	perks := []string{
		"• Tự động sao lưu tin nhắn, hình ảnh, video và tài liệu",
		"• Đồng bộ nhanh lịch sử trò chuyện giữa điện thoại và Zalo PC",
		"• Dễ dàng xem và dọn dẹp dung lượng theo từng hội thoại",
	}
	py := cy + 112
	for _, pk := range perks {
		tdStr(cx+20, py, pcFontSmall, pk, p.fg, 0)
		py += 24
	}
	ctaR := shellRect{X: cx + 20, Y: cy + 202, W: 196, H: 36}
	tdBox(ctaR.X, ctaR.Y, ctaR.W, ctaR.H, 6, p.btnTonal)
	tdCenter(ctaR.cx(), ctaR.cy(), pcFontSmall, "Quản lý dữ liệu trò chuyện", p.btnTonalFG, 1)
	ws.addHit(clipRectY(ctaR, y, y+h), "zc:planData", func(int, int) { ws.tab = zcloudTabData })
	ws.contentH = cardH + 40
}

func (ws *zcloudWorkspaceState) drawSupportCanvas(x, y, w, h int, bd LocalStorageBreakdown) {
	p := theme
	pad := 20
	cw := max(260, w-2*pad)
	cx := x + pad
	cy := y + 20 - ws.scrollY

	cardH := 240
	tdBox(cx, cy, cw, cardH, 8, p.bg)
	tdStroke(cx, cy, cw, cardH, 8, p.borderSubtle)
	tdStr(cx+20, cy+26, pcFont16, "Hỗ trợ & Bảo mật dữ liệu zCloud", p.fg, 1)
	dirText := bd.ArchiveDir
	if dirText == "" {
		dirText = "(Chưa có thư mục lưu trữ trên máy)"
	}
	tdStr(cx+20, cy+56, pcFont12, "Thư mục lưu trữ trên máy:", p.sub, 1)
	tdStr(cx+20, cy+76, pcFontSmall, tdTrim(dirText, cw-140, pcFontSmall, 0), p.fg, 0)
	if bd.ArchiveDir != "" {
		cpR := shellRect{X: cx + cw - 110, Y: cy + 62, W: 90, H: 28}
		tdBox(cpR.X, cpR.Y, cpR.W, cpR.H, 4, p.tile)
		tdCenter(cpR.cx(), cpR.cy(), pcFont12, "Sao chép", p.fg, 1)
		ws.addHit(clipRectY(cpR, y, y+h), "zc:copyDir", func(int, int) {
			if copyText(bd.ArchiveDir) {
				notice("Đã sao chép đường dẫn lưu trữ")
			}
		})
	}

	tdStr(cx+20, cy+114, pcFontSmall, "Dữ liệu tin nhắn trên máy được bảo vệ bằng khóa riêng của thiết bị.", p.sub, 0)
	tdStr(cx+20, cy+138, pcFontSmall, "Bạn có thể kéo lịch sử 1-1 từ điện thoại hoặc tải lịch sử nhóm bất cứ lúc nào.", p.sub, 0)

	if phoneTransferAvailableForNetwork(online) {
		ptR := shellRect{X: cx + 20, Y: cy + 174, W: 210, H: 36}
		tdBox(ptR.X, ptR.Y, ptR.W, ptR.H, 6, p.btnPrimary)
		tdCenter(ptR.cx(), ptR.cy(), pcFontSmall, "Đồng bộ lịch sử từ điện thoại", p.btnPrimaryFG, 1)
		ws.addHit(clipRectY(ptR, y, y+h), "zc:phoneTransfer", func(int, int) { phoneTransferMenu() })
	}
	ws.contentH = cardH + 40
}

func (ws *zcloudWorkspaceState) drawSyncSnackbar(x, y, w int) {
	info := currentSyncV2Banner()
	label := ws.snackbarText
	if info.active {
		label = info.label
	}
	if label == "" || w < 240 {
		return
	}
	p := theme
	sw := min(420, w-40)
	sx := x + (w-sw)/2
	tdShadow(sx, y, sw, 40, 8, shadowOverlay)
	tdBox(sx, y, sw, 40, 8, p.toastBg)
	tdIco("sync-download-1", sx+20, y+20, 16, 0x66a6ff)
	tdStr(sx+38, y+20, pcFontSmall, tdTrim(label, sw-52, pcFontSmall, 0), white, 0)
}

func findThreadSlotByID(id model.ID) int {
	if groups == nil || id == "" {
		return -1
	}
	for i, r := range groups.rows {
		if r.ID == id {
			return i
		}
	}
	return -1
}

// --- zCloud Workspace Event Handlers ---

func zcloudWorkspaceClick(x, y int) bool {
	ws := zcloudWS
	if !ws.bounds.contains(x, y) {
		return false
	}
	for i := len(ws.hits) - 1; i >= 0; i-- {
		if ws.hits[i].contains(x, y) {
			if ws.hits[i].onClick != nil {
				ws.hits[i].onClick(x, y)
			}
			return true
		}
	}
	return true
}

func zcloudWorkspaceWheel(x, y, dy int) bool {
	ws := zcloudWS
	if !ws.bounds.contains(x, y) {
		return false
	}
	maxS := max(0, ws.contentH-ws.viewH)
	ws.scrollY = max(0, min(maxS, ws.scrollY-dy*36))
	return true
}

func zcloudWorkspaceHover(x, y int) bool {
	ws := zcloudWS
	prev := ws.hoverID
	ws.hoverID = ""
	if ws.bounds.contains(x, y) {
		for i := len(ws.hits) - 1; i >= 0; i-- {
			if ws.hits[i].contains(x, y) {
				ws.hoverID = ws.hits[i].id
				break
			}
		}
	}
	return ws.hoverID != prev
}
