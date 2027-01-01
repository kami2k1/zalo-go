package desktop

import (
	"fmt"
	"image"
	"image/draw"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	qrcode "github.com/skip2/go-qrcode"
	"zalo-go/internal/inbox"
)

// ============================================================================
// Wave 5C: Main Nav Tab Hook, 312px 3-Col Business Tools Popover,
// 345px Bank Card Composer Popover, QUICK_MESSAGE_MANAGER/MODIFIER (.qrsc),
// 600px Auto Reply (ar-manage / popupEditor), 420x500 Bank Account Manager &
// Consolidated Bank Transfer Detail Modal with VietQR Preview
// ============================================================================

// switchMainNavTab is wired by Wave 5A (scene.go/desktop.go) so Wave 5C can switch
// the active left-rail workspace cleanly ("messages", "contacts", "todo", "starred", "catalog", "zcloud").
var switchMainNavTab func(tab string)

const (
	bizToolsPopoverW   = 312
	bizToolsTileW      = 88
	bizToolsTileH      = 90
	bankCardPopoverW   = 345
	bankCardManagerW   = 420
	bankCardManagerH   = 500
	autoReplyModalW    = 600
	autoReplyModalH    = 520
	quickMsgModalW     = 540
	quickMsgModalH     = 540
	transferDetailW    = 392
	transferDetailH    = 516
	vietQRTexType      = 17
	bankCardTipPrefKey = "bank-card-onboard-seen-v1"
)

type bizHit struct {
	r       shellRect
	id      string
	onClick func(mx, my int)
}

func (h bizHit) contains(x, y int) bool { return h.r.contains(x, y) }

// --- 1. Business Tools 312px 3-Col Tile-Grid Popover (.lb-more-menu) ---

type bizToolTileSpec struct {
	id       string
	icon     string
	label    string
	pkgTag   string // "BASIC", "PRO", "BETA", ""
	reddot   bool
	onSelect func()
}

type bizToolsPopoverState struct {
	open    bool
	anchor  rect
	bounds  shellRect
	hits    []bizHit
	hoverID string
}

var bizToolsPop = &bizToolsPopoverState{}

// bizToolsUpstreamItems returns the EXACT 5 upstream Zalo PC LEFTBAR_TOOLSMENU items.
// Call History (Lịch sử cuộc gọi) is explicitly excluded.
func bizToolsUpstreamItems() []bizToolTileSpec {
	return []bizToolTileSpec{
		{
			id:     "quickmsg",
			icon:   "Quickmsg_24_Line",
			label:  "Tin nhắn nhanh",
			pkgTag: "BASIC",
			onSelect: func() {
				closeBizToolsPopover()
				openQuickMsgManagerModal()
			},
		},
		{
			id:     "catalog",
			icon:   "Catalog_24_Line",
			label:  "Danh mục sản phẩm",
			pkgTag: "PRO",
			onSelect: func() {
				closeBizToolsPopover()
				openCatalogWorkspace()
			},
		},
		{
			id:     "autoreply",
			icon:   "AutoReply_24_Line",
			label:  "Trả lời tự động",
			pkgTag: "PRO",
			onSelect: func() {
				closeBizToolsPopover()
				openAutoReplyManagerModal()
			},
		},
		{
			id:    "starred",
			icon:  "Star_24_Line",
			label: "Tin nhắn đánh dấu",
			onSelect: func() {
				closeBizToolsPopover()
				openStarredWorkspace()
			},
		},
		{
			id:     "broadcast",
			icon:   "Broadcast_24_Line",
			label:  "Gửi tin đồng thời",
			pkgTag: "BETA",
			reddot: true,
			onSelect: func() {
				closeBizToolsPopover()
				openBroadcastModal()
			},
		},
	}
}

func openBizToolsPopover(anchor rect) {
	closeMenu()
	closeUserStatusPopover()
	closeZCloudPopover()
	closeBankCardPopover()
	if bizToolsPop.open {
		closeBizToolsPopover()
		wakeUI()
		return
	}
	bizToolsPop.anchor = anchor
	bizToolsPop.open = true
	bizToolsPop.hoverID = ""
	wakeUI()
}

func bizToolsPopoverOpen() bool { return bizToolsPop.open }

func closeBizToolsPopover() {
	bizToolsPop.open = false
	bizToolsPop.hits = nil
}

func computeBizToolsPopoverBounds(anchor rect) shellRect {
	popW := bizToolsPopoverW
	// Title (38px) + 2 rows of 90px tiles with 8px gap + 12px bottom pad = 242px
	popH := 244
	px := int(anchor.X) + int(anchor.W) + 10
	if px <= 10 {
		px = navW + 10
	}
	if px+popW > W-12 {
		px = max(12, W-popW-12)
	}
	py := int(anchor.Y) + int(anchor.H) - popH
	if py < titleH+8 {
		py = titleH + 8
	}
	if py+popH > H-12 {
		py = max(titleH+8, H-popH-12)
	}
	return shellRect{X: px, Y: py, W: popW, H: popH}
}

func drawBizToolsPopover() {
	if !bizToolsPop.open {
		return
	}
	p := theme
	r := computeBizToolsPopoverBounds(bizToolsPop.anchor)
	bizToolsPop.bounds = r
	bizToolsPop.hits = bizToolsPop.hits[:0]

	tdShadow(r.X, r.Y, r.W, r.H, 8, shadowOverlay)
	tdBox(r.X, r.Y, r.W, r.H, 8, p.bg)
	tdStroke(r.X, r.Y, r.W, r.H, 8, p.border)

	// .more-pop-title
	title := "Công cụ"
	if online != nil && online.c != nil {
		title = "Công cụ zBusiness"
	}
	tdStr(r.X+16, r.Y+24, pcFontBody, title, p.fg, 1)

	tiles := bizToolsUpstreamItems()
	gridX := r.X + 12
	gridY := r.Y + 42
	for i, tile := range tiles {
		tile := tile
		col := i % 3
		row := i / 3
		tx := gridX + col*(bizToolsTileW+8) + 4
		ty := gridY + row*(bizToolsTileH+8) + 4
		tr := shellRect{X: tx, Y: ty, W: bizToolsTileW, H: bizToolsTileH}
		bg := p.surfaceOverlay
		if bizToolsPop.hoverID == tile.id {
			bg = p.hover
		}
		tdBox(tr.X, tr.Y, tr.W, tr.H, 6, bg)
		// 32px blue icon (.more-pop-item__icon)
		tdIco(tile.icon, tr.cx(), tr.Y+30, 30, p.accent)
		// Package badge (.z-pkg-tag)
		if tile.pkgTag != "" {
			tagBg := p.btnTonal
			tagFg := p.accent
			if tile.pkgTag == "PRO" {
				tagBg = p.warnBg
				tagFg = p.warning
			} else if tile.pkgTag == "BETA" {
				tagBg = p.successBg
				tagFg = p.success
			}
			tw := tdWidth(tile.pkgTag, 9, 1) + 8
			tdBox(tr.right()-tw-4, tr.Y+4, tw, 14, 3, tagBg)
			tdCenter(tr.right()-tw/2-4, tr.Y+11, 9, tile.pkgTag, tagFg, 1)
		}
		if tile.reddot {
			tdCircle(tr.X+6, tr.Y+6, 6, p.redDot)
		}
		// 2-line centered label
		lines := tdWrap(tile.label, tr.W-10, pcFont12, 0, 2)
		ly := tr.Y + 56
		if len(lines) == 1 {
			ly = tr.Y + 62
		}
		for li, ln := range lines {
			tdCenter(tr.cx(), ly+li*14, pcFont12, ln, p.fg, 0)
		}
		bizToolsPop.hits = append(bizToolsPop.hits, bizHit{
			r:  tr,
			id: tile.id,
			onClick: func(int, int) {
				if tile.onSelect != nil {
					tile.onSelect()
				}
			},
		})
	}
}

func bizToolsPopoverClick(x, y int) bool {
	if !bizToolsPop.open {
		return false
	}
	if !bizToolsPop.bounds.contains(x, y) {
		closeBizToolsPopover()
		return true
	}
	for i := len(bizToolsPop.hits) - 1; i >= 0; i-- {
		if bizToolsPop.hits[i].contains(x, y) {
			if bizToolsPop.hits[i].onClick != nil {
				bizToolsPop.hits[i].onClick(x, y)
			}
			return true
		}
	}
	return true
}

func bizToolsPopoverHover(x, y int) bool {
	if !bizToolsPop.open {
		return false
	}
	prev := bizToolsPop.hoverID
	bizToolsPop.hoverID = ""
	if bizToolsPop.bounds.contains(x, y) {
		for i := len(bizToolsPop.hits) - 1; i >= 0; i-- {
			if bizToolsPop.hits[i].contains(x, y) {
				bizToolsPop.hoverID = bizToolsPop.hits[i].id
				break
			}
		}
	}
	return bizToolsPop.hoverID != prev
}

// --- 2. 345px Bank Card Composer Popover (SEND_BANK_CARD_MENU_TOOLBAR) ---

type bankSyncAsyncResult struct {
	snap   transferSnapshot
	status accountToolLoadStatus
	err    accountToolError
}

type bankCardPopoverState struct {
	open     bool
	anchor   rect
	bounds   shellRect
	loading  bool
	snap     transferSnapshot
	status   accountToolLoadStatus
	lastErr  accountToolError
	scrollY  int
	contentH int
	viewH    int
	hits     []bizHit
	hoverID  string
	syncCh   chan bankSyncAsyncResult
}

var bankCardPop = &bankCardPopoverState{}

func bankCardOnboardingTip() (string, int) {
	return "Gửi nhanh số tài khoản nhận tiền chỉ với 1 cú nhấp", 314
}

func openBankCardPopover(anchor rect) {
	closeMenu()
	closeUserStatusPopover()
	closeBizToolsPopover()
	closeZCloudPopover()
	if bankCardPop.open {
		closeBankCardPopover()
		wakeUI()
		return
	}
	snap, st, ae := currentTransferSnapshot()
	bankCardPop.anchor = anchor
	bankCardPop.open = true
	bankCardPop.snap = snap
	bankCardPop.status = st
	bankCardPop.lastErr = ae
	bankCardPop.scrollY = 0
	bankCardPop.hoverID = ""
	if online != nil && local == nil {
		bankCardPop.triggerSync()
	}
	wakeUI()
}

func (bp *bankCardPopoverState) triggerSync() {
	if online == nil || online.c == nil {
		return
	}
	bp.loading = true
	ch := make(chan bankSyncAsyncResult, 1)
	bp.syncCh = ch
	ctx := todoAsyncCtx()
	c := online.c
	arch := online.archive
	go func() {
		next, ae := syncTransferAccounts(ctx, c, arch)
		nextSt := toolStateReady
		if !ae.IsZero() {
			if ae.Kind == toolErrBusinessRequired {
				nextSt = toolStateBusinessGated
			} else {
				nextSt = toolStateError
			}
		} else if len(next.Accounts) == 0 {
			nextSt = toolStateEmpty
		}
		ch <- bankSyncAsyncResult{snap: next, status: nextSt, err: ae}
		wakeUI()
	}()
}

func drainBankCardPopoverSync() bool {
	if bankCardPop.syncCh == nil {
		return false
	}
	select {
	case res := <-bankCardPop.syncCh:
		bankCardPop.syncCh = nil
		bankCardPop.loading = false
		bankCardPop.snap = res.snap
		bankCardPop.status = res.status
		bankCardPop.lastErr = res.err
		if bankCardPop.status == toolStateUnloaded {
			if _, curSt, curErr := currentTransferSnapshot(); curSt != toolStateUnloaded {
				bankCardPop.status = curSt
				if bankCardPop.lastErr.IsZero() && !curErr.IsZero() {
					bankCardPop.lastErr = curErr
				}
			}
		}
		return true
	default:
		return false
	}
}

func bankCardPopoverOpen() bool { return bankCardPop.open }

func closeBankCardPopover() {
	bankCardPop.open = false
	bankCardPop.hits = nil
}

func computeBankCardPopoverBounds(anchor rect, popH int) shellRect {
	popW := bankCardPopoverW
	px := int(anchor.X)
	if px < navEnd+8 {
		px = navEnd + 8
	}
	if px+popW > W-12 {
		px = max(12, W-popW-12)
	}
	py := int(anchor.Y) - popH - 4
	if py < titleH+8 {
		py = max(titleH+8, int(anchor.Y)+int(anchor.H)+4)
	}
	if py+popH > H-12 {
		py = max(titleH+8, H-popH-12)
	}
	return shellRect{X: px, Y: py, W: popW, H: popH}
}

func drawBankCardPopover() {
	if !bankCardPop.open {
		return
	}
	drainBankCardPopoverSync()
	p := theme
	bp := bankCardPop
	bp.hits = bp.hits[:0]

	// Determine state & height
	state := "populated"
	popH := 230
	switch {
	case bp.loading && len(bp.snap.Accounts) == 0:
		state = "loading"
		popH = 264
	case (bp.status == toolStateError || bp.status == toolStateBusinessGated) && len(bp.snap.Accounts) == 0:
		state = "error"
		popH = 250
	case len(bp.snap.Accounts) == 0:
		state = "empty"
		popH = 260
	default:
		listH := min(168, len(bp.snap.Accounts)*56)
		popH = 44 + listH + 12
	}

	r := computeBankCardPopoverBounds(bp.anchor, popH)
	bp.bounds = r
	tdShadow(r.X, r.Y, r.W, r.H, 6, shadowOverlay)
	tdBox(r.X, r.Y, r.W, r.H, 6, p.bg)
	tdStroke(r.X, r.Y, r.W, r.H, 6, p.border)

	// Header row
	tdStr(r.X+14, r.Y+22, pcFontSmall, "Gửi nhanh số tài khoản", p.fg, 1)
	if state == "populated" {
		mgrR := shellRect{X: r.right() - 74, Y: r.Y + 10, W: 62, H: 24}
		if bp.hoverID == "bp:mgr" {
			tdBox(mgrR.X, mgrR.Y, mgrR.W, mgrR.H, 4, p.btnTonal)
		}
		tdCenter(mgrR.cx(), mgrR.cy(), pcFont12, "Quản lý", p.accent, 1)
		bp.hits = append(bp.hits, bizHit{
			r:  mgrR,
			id: "bp:mgr",
			onClick: func(int, int) {
				bp.open = false
				openBankAccountManagerModal("list")
			},
		})
	}
	tdFill(r.X, r.Y+42, r.W, 1, p.lightLine)

	switch state {
	case "loading":
		for i := 0; i < 4; i++ {
			ry := r.Y + 52 + i*50
			tdBox(r.X+14, ry, 32, 32, 4, p.tile)
			tdBox(r.X+56, ry+4, 148, 12, 4, p.tile)
			tdBox(r.X+56, ry+20, 210, 10, 4, p.subtle)
		}
	case "error":
		tdCircle(r.cx()-32, r.Y+64, 64, p.errBg)
		tdIco("Alert_24_Line", r.cx(), r.Y+96, 28, p.err)
		errTxt := bp.lastErr.UserMessage
		if errTxt == "" {
			errTxt = "Không tải được danh sách số tài khoản"
		}
		tdCenter(r.cx(), r.Y+148, pcFontSmall, tdTrim(errTxt, r.W-36, pcFontSmall, 0), p.sub, 0)
		retryR := shellRect{X: r.cx() - 41, Y: r.Y + 180, W: 82, H: 32}
		tdBox(retryR.X, retryR.Y, retryR.W, retryR.H, 4, p.tile)
		tdCenter(retryR.cx(), retryR.cy(), pcFontSmall, "Thử lại", p.fg, 1)
		bp.hits = append(bp.hits, bizHit{
			r:       retryR,
			id:      "bp:retry",
			onClick: func(int, int) { bp.triggerSync() },
		})
	case "empty":
		tdCircle(r.cx()-34, r.Y+60, 68, p.infoBg)
		tdIco("Bank_24_Line", r.cx(), r.Y+94, 30, p.accent)
		tdCenter(r.cx(), r.Y+146, pcFontSmall, "Chưa có số tài khoản nào được lưu", p.fg, 1)
		tdCenter(r.cx(), r.Y+166, pcFont12, "Thêm tài khoản ngân hàng để gửi nhanh vào chat", p.sub, 0)
		addR := shellRect{X: r.cx() - 62, Y: r.Y + 194, W: 124, H: 34}
		tdBox(addR.X, addR.Y, addR.W, addR.H, 6, p.btnTonal)
		tdIco("Plus_24_Line", addR.X+22, addR.cy(), 15, p.btnTonalFG)
		tdStr(addR.X+36, addR.cy(), pcFontSmall, "Thêm ngay", p.btnTonalFG, 1)
		bp.hits = append(bp.hits, bizHit{
			r:  addR,
			id: "bp:addEmpty",
			onClick: func(int, int) {
				bp.open = false
				openBankAccountManagerModal("create")
			},
		})
	default:
		listY := r.Y + 46
		listH := r.bottom() - listY - 6
		bp.viewH = listH
		tdClipPush(r.X, listY, r.W, listH)
		iy := listY + 2 - bp.scrollY
		for idx, acct := range bp.snap.Accounts {
			acct := acct
			rowR := shellRect{X: r.X + 8, Y: iy, W: r.W - 16, H: 52}
			id := fmt.Sprintf("bp:acc:%d:%d", idx, acct.AccountID)
			if rowR.bottom() >= listY && rowR.Y < listY+listH {
				if bp.hoverID == id {
					tdBox(rowR.X, rowR.Y, rowR.W, rowR.H, 6, p.hover)
				}
				drawBankLogoBox(acct.BankLogo, rowR.X+8, rowR.Y+10, 32)
				numX := rowR.X + 48
				tdStr(numX, rowR.Y+18, pcFontBody, acct.BankNumber, p.fg, 1)
				if acct.IsDefault {
					px := numX + tdWidth(acct.BankNumber, pcFontBody, 1) + 8
					pw := tdWidth("Mặc định", 11, 1) + 10
					if px+pw < rowR.right()-6 {
						tdBox(px, rowR.Y+9, pw, 18, 4, p.subtle)
						tdCenter(px+pw/2, rowR.Y+18, 11, "Mặc định", p.sub, 1)
					}
				}
				sub := formatBankAccountSubtitle(acct, bp.snap.Banks)
				tdStr(numX, rowR.Y+37, pcFontSmall, tdTrim(sub, rowR.W-60, pcFontSmall, 0), p.sub, 0)
				bp.hits = append(bp.hits, bizHit{
					r:  clipRectY(rowR, listY, listY+listH),
					id: id,
					onClick: func(int, int) {
						bp.open = false
						confirmAndSendBankCard(selected, acct, bp.snap.Banks)
					},
				})
			}
			iy += 56
		}
		bp.contentH = len(bp.snap.Accounts)*56 + 4
		tdClipPop()
		if bp.contentH > bp.viewH {
			tdScrollbar(r.right()-6, listY+2, max(16, listH-4), bp.contentH, bp.viewH, bp.scrollY)
		}
	}
}

func drawBankLogoBox(logoURL string, x, y, sz int) {
	p := theme
	tdBox(x, y, sz, sz, 4, p.subtle)
	if todoCanDraw() && mediaURL(logoURL) {
		if t := previewTexture(logoURL); t != nil {
			drawPreview(t, x, y, sz, sz)
			return
		}
	}
	tdIco("Bank_24_Line", x+sz/2, y+sz/2, max(14, sz*60/100), p.accent)
}

func confirmAndSendBankCard(slot int, acct bankAccountItem, banks []bankConfigItem) {
	if groups == nil || slot < 0 || slot >= len(groups.rows) || slot >= len(people) {
		notice("Chọn một cuộc trò chuyện để gửi số tài khoản")
		return
	}
	row := groups.rows[slot]
	recipient := people[slot].name
	bank := findBankByBIN(banks, acct.BIN)
	bankLabel := acct.BankName
	if bankLabel == "" && bank != nil {
		bankLabel = bank.ShortName
	}
	body := fmt.Sprintf("Người nhận: %s\nNgân hàng: %s (BIN %d)\nSố tài khoản: %s\nChủ tài khoản: %s\n\nChỉ chia sẻ thông tin tài khoản nhận tiền, không tự động thực hiện giao dịch chuyển tiền.", recipient, bankLabel, acct.BIN, acct.BankNumber, acct.HolderName)
	confirm("Gửi thẻ tài khoản nhận tiền", body, func() {
		if local != nil {
			card := buildTransferCardData(acct, bank, "")
			text := fmt.Sprintf("[Thông tin nhận tiền] %s · %s · %s", card.BankName, card.AccountNumber, card.HolderName)
			if local.post(slot, text, "", -1) {
				notice("Đã gửi thẻ thông tin nhận tiền")
			}
			return
		}
		if online == nil || online.c == nil {
			notice("Cần kết nối tài khoản để gửi thẻ nhận tiền")
			return
		}
		req := transferSendCardReq{
			Account:   acct,
			Bank:      bank,
			ThreadID:  row.ID,
			IsGroup:   !row.Direct,
			Confirmed: true,
		}
		ctx := todoAsyncCtx()
		c := online.c
		go func() {
			_, ae := sendTransferCard(ctx, c, req)
			msg := "Đã gửi thẻ tài khoản nhận tiền"
			if !ae.IsZero() {
				msg = ae.UserMessage
			}
			select {
			case bizModals.toastCh <- msg:
			default:
			}
			wakeUI()
		}()
	})
}

func bankCardPopoverClick(x, y int) bool {
	if !bankCardPop.open {
		return false
	}
	if !bankCardPop.bounds.contains(x, y) {
		closeBankCardPopover()
		return true
	}
	for i := len(bankCardPop.hits) - 1; i >= 0; i-- {
		if bankCardPop.hits[i].contains(x, y) {
			if bankCardPop.hits[i].onClick != nil {
				bankCardPop.hits[i].onClick(x, y)
			}
			return true
		}
	}
	return true
}

func bankCardPopoverWheel(x, y, dy int) bool {
	if !bankCardPop.open || !bankCardPop.bounds.contains(x, y) {
		return false
	}
	maxS := max(0, bankCardPop.contentH-bankCardPop.viewH)
	bankCardPop.scrollY = max(0, min(maxS, bankCardPop.scrollY-dy*28))
	return true
}

func bankCardPopoverHover(x, y int) bool {
	if !bankCardPop.open {
		return false
	}
	prev := bankCardPop.hoverID
	bankCardPop.hoverID = ""
	if bankCardPop.bounds.contains(x, y) {
		for i := len(bankCardPop.hits) - 1; i >= 0; i-- {
			if bankCardPop.hits[i].contains(x, y) {
				bankCardPop.hoverID = bankCardPop.hits[i].id
				break
			}
		}
	}
	return bankCardPop.hoverID != prev
}

// ============================================================================
// Unified Business Modal Overlay Host:
//   - QUICK_MESSAGE_MANAGER (.qrsc) & QUICK_MESSAGE_MODIFIER
//   - 600px Auto Reply (ar-manage) & popupEditor
//   - 420x500 BANK_ACCOUNT_MANAGEMENT (LIST / CREATE / EDIT)
//   - Consolidated Bank Transfer Detail Modal (with VietQR)
//   - Delegates Catalog Modals (CREATE_PRODUCT_POPUP / CATALOG_LIST / Share)
// ============================================================================

type bizModalKind int

const (
	bizModalNone bizModalKind = iota
	bizModalQuickMsgList
	bizModalQuickMsgEdit
	bizModalAutoReplyList
	bizModalAutoReplyEdit
	bizModalBankManager
	bizModalTransferDetail
)

type bizAsyncEvent struct {
	apply  func()
	notice string
	err    string
}

type bizModalHost struct {
	kind       bizModalKind
	bounds     shellRect
	hits       []bizHit
	hoverID    string
	scrollY    int
	contentH   int
	viewH      int
	busy       bool
	errMsg     string
	activeFld  string
	preedit    string
	fieldRects map[string]shellRect
	asyncCh    chan bizAsyncEvent
	toastCh    chan string

	// Quick Messages (.qrsc)
	qmSnap   quickMsgSnapshot
	qmStatus accountToolLoadStatus
	qmSearch string
	qmDraft  quickMsgDraft

	// Auto Reply (ar-manage / popupEditor)
	arRules       []autoReplyRecord
	arSynced      bool
	arDraft       zalo.AutoReplyReq
	arTimePreset  int // 0=Cả ngày, 1=12:00-13:30, 2=18:00-07:30, 3=Tùy chọn
	arStartStr    string
	arEndStr      string
	arPickFriends bool

	// Bank Account Management (420x500 stack modal)
	bkPage       string // "list", "create", "edit"
	bkSnap       transferSnapshot
	bkStatus     accountToolLoadStatus
	bkEditing    bankAccountItem
	bkBankDrop   bool
	bkBankSearch string

	// Consolidated Transfer Card Detail Modal
	trCard inbox.TransferCard
}

var bizModals = &bizModalHost{
	fieldRects: map[string]shellRect{},
	toastCh:    make(chan string, 8),
}

func openQuickMsgManagerModal() {
	closeCatalogModals()
	snap, st, ae := currentQuickMsgSnapshot()
	m := bizModals
	m.kind = bizModalQuickMsgList
	m.qmSnap = snap
	m.qmStatus = st
	m.qmSearch = ""
	m.scrollY = 0
	m.activeFld = "qmSearch"
	m.preedit = ""
	m.errMsg = ""
	if !ae.IsZero() {
		m.errMsg = ae.UserMessage
	}
	if online != nil && local == nil {
		m.syncQuickMessagesAsync(false)
	}
	wakeUI()
}

func openQuickMsgModifierModal(draft quickMsgDraft) {
	closeCatalogModals()
	m := bizModals
	m.kind = bizModalQuickMsgEdit
	m.qmDraft = draft
	m.activeFld = "qmKey"
	m.preedit = ""
	m.errMsg = ""
	m.scrollY = 0
	wakeUI()
}

func openAutoReplyManagerModal() {
	closeCatalogModals()
	m := bizModals
	m.kind = bizModalAutoReplyList
	m.scrollY = 0
	m.activeFld = ""
	m.preedit = ""
	m.errMsg = ""
	if cached, ok := loadCachedAutoReplies(); ok {
		m.arRules = cached.Rules
		m.arSynced = true
	} else {
		m.arRules = nil
		m.arSynced = false
	}
	if online != nil && online.c != nil {
		m.syncAutoRepliesAsync()
	}
	wakeUI()
}

func openAutoReplyEditorModal(req zalo.AutoReplyReq) {
	closeCatalogModals()
	req = cloneAutoReplyReq(req)
	m := bizModals
	m.kind = bizModalAutoReplyEdit
	m.arDraft = req
	m.arStartStr = time.UnixMilli(req.StartTime).In(time.Local).Format("15:04")
	m.arEndStr = time.UnixMilli(req.EndTime).In(time.Local).Format("15:04")
	m.arTimePreset = 3
	if m.arStartStr == "00:00" && m.arEndStr == "00:00" {
		m.arTimePreset = 0
	} else if m.arStartStr == "12:00" && m.arEndStr == "13:30" {
		m.arTimePreset = 1
	} else if m.arStartStr == "18:00" && m.arEndStr == "07:30" {
		m.arTimePreset = 2
	}
	m.arPickFriends = false
	m.activeFld = "arContent"
	m.preedit = ""
	m.errMsg = ""
	m.scrollY = 0
	wakeUI()
}

func openBankAccountManagerModal(initialPage string) {
	closeCatalogModals()
	snap, st, ae := currentTransferSnapshot()
	m := bizModals
	m.kind = bizModalBankManager
	m.bkSnap = snap
	m.bkStatus = st
	m.bkPage = initialPage
	if m.bkPage == "" {
		m.bkPage = "list"
	}
	m.bkEditing = bankAccountItem{}
	m.bkBankDrop = false
	m.bkBankSearch = ""
	m.scrollY = 0
	m.activeFld = ""
	if m.bkPage == "create" {
		m.activeFld = "bkNum"
	}
	m.preedit = ""
	m.errMsg = ""
	if !ae.IsZero() {
		m.errMsg = ae.UserMessage
	}
	if online != nil && local == nil {
		m.syncBankAccountsAsync()
	}
	wakeUI()
}

func openTransferCardDetailModal(card inbox.TransferCard) {
	closeCatalogModals()
	m := bizModals
	m.kind = bizModalTransferDetail
	m.trCard = card
	m.scrollY = 0
	m.activeFld = ""
	m.preedit = ""
	m.errMsg = ""
	wakeUI()
}

func closeBizModals() {
	bizModals.kind = bizModalNone
	bizModals.hits = nil
	bizModals.activeFld = ""
	bizModals.preedit = ""
	closeCatalogModals()
}

func bizOverlayOpen() bool {
	return bizModals.kind != bizModalNone || catalogModalOpen()
}

func bizModalPoll() bool {
	changed := false
	if drainBankCardPopoverSync() {
		changed = true
	}
	for {
		select {
		case msg := <-bizModals.toastCh:
			if msg != "" {
				notice(msg)
				changed = true
			}
		default:
			goto doneToast
		}
	}
doneToast:
	if bizModals.asyncCh != nil {
		select {
		case ev := <-bizModals.asyncCh:
			bizModals.asyncCh = nil
			bizModals.busy = false
			if ev.apply != nil {
				ev.apply()
			}
			if ev.err != "" {
				bizModals.errMsg = ev.err
			} else if ev.notice != "" {
				notice(ev.notice)
			}
			changed = true
		default:
		}
	}
	return changed
}

func (m *bizModalHost) syncQuickMessagesAsync(force bool) {
	if online == nil || online.c == nil {
		return
	}
	m.busy = true
	ch := make(chan bizAsyncEvent, 1)
	m.asyncCh = ch
	ctx := todoAsyncCtx()
	c := online.c
	arch := online.archive
	go func() {
		next, ae := syncQuickMessages(ctx, c, arch, force)
		ev := bizAsyncEvent{
			apply: func() {
				_, st, _ := currentQuickMsgSnapshot()
				m.qmSnap = next
				m.qmStatus = st
			},
		}
		if !ae.IsZero() {
			ev.err = ae.UserMessage
		}
		ch <- ev
		wakeUI()
	}()
}

func (m *bizModalHost) syncAutoRepliesAsync() {
	if online == nil || online.c == nil {
		return
	}
	m.busy = true
	ch := make(chan bizAsyncEvent, 1)
	m.asyncCh = ch
	ctx := todoAsyncCtx()
	c := online.c
	go func() {
		raw, err := c.AutoReply.List(ctx, 0)
		if err != nil {
			ch <- bizAsyncEvent{err: businessErrorMessage(err, "Không tải được danh sách trả lời tự động.")}
			wakeUI()
			return
		}
		ver, records, parsed := parseAutoReplyList(raw)
		if !parsed {
			ch <- bizAsyncEvent{err: "Dữ liệu trả lời tự động không đúng định dạng."}
			wakeUI()
			return
		}
		owner := c.SelfID()
		ch <- bizAsyncEvent{
			apply: func() {
				storeCachedAutoReplies(owner, ver, records)
				m.arRules = records
				m.arSynced = true
				m.errMsg = ""
			},
		}
		wakeUI()
	}()
}

func (m *bizModalHost) syncBankAccountsAsync() {
	if online == nil || online.c == nil {
		return
	}
	m.busy = true
	ch := make(chan bizAsyncEvent, 1)
	m.asyncCh = ch
	ctx := todoAsyncCtx()
	c := online.c
	arch := online.archive
	go func() {
		next, ae := syncTransferAccounts(ctx, c, arch)
		ev := bizAsyncEvent{
			apply: func() {
				_, st, _ := currentTransferSnapshot()
				m.bkSnap = next
				m.bkStatus = st
			},
		}
		if !ae.IsZero() {
			ev.err = ae.UserMessage
		}
		ch <- ev
		wakeUI()
	}()
}

func drawBizModals() {
	bizModalPoll()
	if catalogModalOpen() {
		drawCatalogModals()
		return
	}
	if bizModals.kind == bizModalNone {
		return
	}
	bizModals.hits = bizModals.hits[:0]
	bizModals.fieldRects = map[string]shellRect{}
	switch bizModals.kind {
	case bizModalQuickMsgList:
		drawQuickMsgManagerModal()
	case bizModalQuickMsgEdit:
		drawQuickMsgModifierModal()
	case bizModalAutoReplyList:
		drawAutoReplyManagerModal()
	case bizModalAutoReplyEdit:
		drawAutoReplyEditorModal()
	case bizModalBankManager:
		drawBankManagerModal()
	case bizModalTransferDetail:
		drawTransferDetailModal()
	}
}

func (m *bizModalHost) addHit(r shellRect, id string, fn func(mx, my int)) {
	m.hits = append(m.hits, bizHit{r: r, id: id, onClick: fn})
}

// --- (A) QUICK_MESSAGE_MANAGER (.qrsc, 74px .qri rows) & QUICK_MESSAGE_MODIFIER ---

func drawQuickMsgManagerModal() {
	p := theme
	m := bizModals
	mw := min(quickMsgModalW, max(360, W-32))
	mh := min(quickMsgModalH, max(360, H-32))
	mx := (W - mw) / 2
	my := (H - mh) / 2
	m.bounds = shellRect{X: mx, Y: my, W: mw, H: mh}

	tdCurtain()
	tdShadow(mx, my, mw, mh, 6, shadowOverlay)
	tdBox(mx, my, mw, mh, 6, p.bg)
	tdStroke(mx, my, mw, mh, 6, p.border)

	// .qrsc__header (48px): "Tin nhắn nhanh (j/G)" + right "Tạo mới" + X
	hdrH := 48
	title := fmt.Sprintf("Tin nhắn nhanh (%d/%d)", len(m.qmSnap.Items), m.qmSnap.maxLimit())
	tdStr(mx+16, my+hdrH/2, pcFont16, title, p.fg, 1)

	closeR := shellRect{X: mx + mw - 38, Y: my + 10, W: 28, H: 28}
	if m.hoverID == "qm:close" {
		tdBox(closeR.X, closeR.Y, closeR.W, closeR.H, 14, p.hover)
	}
	tdIco("Close_24_Line", closeR.cx(), closeR.cy(), 18, p.sub)
	m.addHit(closeR, "qm:close", func(int, int) { closeBizModals() })

	if m.qmStatus != toolStateBusinessGated {
		createR := shellRect{X: mx + mw - 128, Y: my + 10, W: 82, H: 28}
		cBg := p.btnTonal
		if m.hoverID == "qm:create" {
			cBg = p.btnTonalHover
		}
		tdBox(createR.X, createR.Y, createR.W, createR.H, 4, cBg)
		tdCenter(createR.cx(), createR.cy(), pcFontSmall, "+ Tạo mới", p.btnTonalFG, 1)
		m.addHit(createR, "qm:create", func(int, int) {
			if len(m.qmSnap.Items) >= m.qmSnap.maxLimit() {
				m.errMsg = fmt.Sprintf("Đạt giới hạn %d tin nhắn nhanh.", m.qmSnap.maxLimit())
				return
			}
			openQuickMsgModifierModal(quickMsgDraft{})
		})
	}
	tdFill(mx, my+hdrH-1, mw, 1, p.line)

	// Search bar
	curY := my + hdrH + 10
	sr := shellRect{X: mx + 16, Y: curY, W: mw - 32, H: 34}
	m.fieldRects["qmSearch"] = sr
	tdBox(sr.X, sr.Y, sr.W, sr.H, 17, p.field)
	if m.activeFld == "qmSearch" {
		tdStroke(sr.X, sr.Y, sr.W, sr.H, 17, p.inputFocusBorder)
	}
	tdIco("Search_24_Line", sr.X+16, sr.cy(), 16, p.sub)
	sDisp := m.qmSearch
	if m.activeFld == "qmSearch" {
		sDisp += m.preedit
	}
	if sDisp == "" {
		tdStr(sr.X+32, sr.cy(), pcFontSmall, "Tìm phím tắt (/...) hoặc nội dung...", p.soft, 0)
	} else {
		tdStr(sr.X+32, sr.cy(), pcFontSmall, tdTrim(sDisp, sr.W-48, pcFontSmall, 0), p.fg, 0)
	}
	m.addHit(sr, "qm:search", func(int, int) { m.activeFld = "qmSearch" })
	curY += 44

	if m.errMsg != "" {
		tdBox(mx+16, curY, mw-32, 28, 4, p.errBg)
		tdStr(mx+24, curY+14, pcFont12, tdTrim(m.errMsg, mw-48, pcFont12, 0), p.err, 0)
		curY += 34
	}

	// Scrollable 74px .qri rows
	listY := curY
	listH := max(60, my+mh-listY-12)
	m.viewH = listH
	items := matchQuickMessages(m.qmSnap.Items, m.qmSearch)

	tdClipPush(mx, listY, mw, listH)
	if len(items) == 0 {
		tdCircle(mx+mw/2-28, listY+40, 56, p.infoBg)
		tdIco("Quickmsg_24_Line", mx+mw/2, listY+68, 28, p.accent)
		tdCenter(mx+mw/2, listY+116, pcFontBody, "Chưa có tin nhắn nhanh nào", p.fg, 1)
		tdCenter(mx+mw/2, listY+138, pcFont12, "Nhấn Tạo mới để tạo phím tắt / cho tin nhắn thường dùng", p.sub, 0)
		m.contentH = 180
	} else {
		iy := listY + 2 - m.scrollY
		for idx, it := range items {
			it := it
			rowR := shellRect{X: mx + 12, Y: iy, W: mw - 24, H: 74}
			id := fmt.Sprintf("qri:%d:%d", idx, it.ID)
			hovered := m.hoverID == id || strings.HasPrefix(m.hoverID, id+":")
			if rowR.bottom() >= listY && rowR.Y < listY+listH {
				bg := p.bg
				if hovered {
					bg = p.hover
				}
				tdBox(rowR.X, rowR.Y, rowR.W, rowR.H, 6, bg)
				tdFill(rowR.X+8, rowR.bottom()-1, rowR.W-16, 1, p.lightLine)

				// Optional 50x50 thumbnail
				textX := rowR.X + 12
				if media := it.firstMedia(); media != nil {
					thumbR := shellRect{X: rowR.X + 12, Y: rowR.Y + 12, W: 50, H: 50}
					tdBox(thumbR.X, thumbR.Y, thumbR.W, thumbR.H, 4, p.tile)
					if todoCanDraw() {
						if u := media.previewURL(); u != "" {
							if tex := previewTexture(u); tex != nil {
								drawPreview(tex, thumbR.X, thumbR.Y, thumbR.W, thumbR.H)
							} else {
								tdIco("chatbar-photo", thumbR.cx(), thumbR.cy(), 20, p.sub)
							}
						} else {
							tdIco("chatbar-photo", thumbR.cx(), thumbR.cy(), 20, p.sub)
						}
					}
					textX = thumbR.right() + 12
				}
				textMaxW := rowR.right() - textX - 80

				// /keyword pill
				kwLbl := "/" + it.Keyword
				kwW := tdWidth(kwLbl, pcFontSmall, 1) + 14
				tdBox(textX, rowR.Y+10, kwW, 22, 4, p.btnTonal)
				tdCenter(textX+kwW/2, rowR.Y+21, pcFontSmall, kwLbl, p.accent, 1)

				// Content preview
				body := it.Text
				if body == "" && it.hasMedia() {
					body = "[Ảnh đính kèm]"
				}
				tdStr(textX, rowR.Y+48, pcFontSmall, tdTrim(body, textMaxW, pcFontSmall, 0), p.sub, 0)

				// Base click: insert directly into composer draft
				m.addHit(clipRectY(rowR, listY, listY+listH), id, func(int, int) {
					if len(people) > 0 {
						closeBizModals()
						focus = "draft"
						quickMsgReplaceInEditor(currentDraft(), it)
					}
				})

				// Inline hover Edit + Delete buttons (no intermediate detail screen!)
				editR := shellRect{X: rowR.right() - 68, Y: rowR.Y + 23, W: 28, H: 28}
				delR := shellRect{X: rowR.right() - 36, Y: rowR.Y + 23, W: 28, H: 28}
				if hovered {
					if m.hoverID == id+":edit" {
						tdBox(editR.X, editR.Y, editR.W, editR.H, 14, p.tileHover)
					}
					if m.hoverID == id+":del" {
						tdBox(delR.X, delR.Y, delR.W, delR.H, 14, p.btnDangerTonal)
					}
					tdIco("icon-outline-edit", editR.cx(), editR.cy(), 16, p.fg)
					tdIco("outline-trash", delR.cx(), delR.cy(), 16, p.err)
				}
				m.addHit(clipRectY(editR, listY, listY+listH), id+":edit", func(int, int) {
					draft := quickMsgDraft{ID: it.ID, Keyword: it.Keyword, Text: it.Text, Params: it.Params}
					if it.Media != nil {
						draft.Media = &quickMsgMedia{Items: slices.Clone(it.Media.Items)}
					}
					openQuickMsgModifierModal(draft)
				})
				m.addHit(clipRectY(delR, listY, listY+listH), id+":del", func(int, int) {
					m.deleteQuickMsg(it)
				})
			}
			iy += 74
		}
		m.contentH = len(items)*74 + 8
	}
	tdClipPop()
	if m.contentH > m.viewH {
		tdScrollbar(mx+mw-7, listY+2, max(20, listH-4), m.contentH, m.viewH, m.scrollY)
	}
}

func (m *bizModalHost) deleteQuickMsg(it quickMsgItem) {
	confirm("Xóa tin nhắn nhanh", "Xóa phím tắt /"+it.Keyword+"?", func() {
		if local != nil {
			snap := loadSampleQuickMessages()
			snap.Items = slices.DeleteFunc(snap.Items, func(v quickMsgItem) bool { return v.ID == it.ID })
			snap.Version++
			snap.LastSyncMS = time.Now().UnixMilli()
			saveSampleQuickMessages(snap)
			m.qmSnap = snap
			notice("Đã xóa tin nhắn nhanh")
			return
		}
		if online == nil || online.c == nil {
			return
		}
		m.busy = true
		ch := make(chan bizAsyncEvent, 1)
		m.asyncCh = ch
		ctx := todoAsyncCtx()
		c := online.c
		arch := online.archive
		go func() {
			next, ae := deleteAccountQuickMsg(ctx, c, arch, it.ID)
			if !ae.IsZero() {
				ch <- bizAsyncEvent{err: ae.UserMessage}
			} else {
				ch <- bizAsyncEvent{
					notice: "Đã xóa tin nhắn nhanh",
					apply:  func() { m.qmSnap = next },
				}
			}
			wakeUI()
		}()
	})
}

func drawQuickMsgModifierModal() {
	p := theme
	m := bizModals
	mw := min(460, max(340, W-32))
	mh := min(440, max(340, H-32))
	mx := (W - mw) / 2
	my := (H - mh) / 2
	m.bounds = shellRect{X: mx, Y: my, W: mw, H: mh}

	tdCurtain()
	tdShadow(mx, my, mw, mh, 6, shadowOverlay)
	tdBox(mx, my, mw, mh, 6, p.bg)
	tdStroke(mx, my, mw, mh, 6, p.border)

	hdrH := 48
	footH := 56
	title := "Tạo tin nhắn nhanh"
	okLbl := "Thêm"
	if m.qmDraft.ID > 0 {
		title = "Chỉnh sửa tin nhắn nhanh"
		okLbl = "Lưu"
	}
	backR := shellRect{X: mx + 10, Y: my + 10, W: 28, H: 28}
	tdIco("Chevron_Left_24_Line", backR.cx(), backR.cy(), 18, p.fg)
	m.addHit(backR, "qme:back", func(int, int) { openQuickMsgManagerModal() })
	tdStr(mx+42, my+hdrH/2, pcFont16, title, p.fg, 1)
	closeR := shellRect{X: mx + mw - 38, Y: my + 10, W: 28, H: 28}
	tdIco("Close_24_Line", closeR.cx(), closeR.cy(), 18, p.sub)
	m.addHit(closeR, "qme:close", func(int, int) { closeBizModals() })
	tdFill(mx, my+hdrH-1, mw, 1, p.line)

	cy := my + hdrH + 14
	ix := mx + 16
	iw := mw - 32
	if m.errMsg != "" {
		tdBox(ix, cy, iw, 28, 4, p.errBg)
		tdStr(ix+10, cy+14, pcFont12, tdTrim(m.errMsg, iw-20, pcFont12, 0), p.err, 0)
		cy += 36
	}

	// Phím tắt
	tdStr(ix, cy+8, pcFont12, "Phím tắt (không chứa dấu cách) *", p.sub, 1)
	tdEnd(ix+iw, cy+8, 11, fmt.Sprintf("%d/%d", utf8.RuneCountInString(m.qmDraft.Keyword), quickMsgMaxKeywordLen), p.soft, 0)
	cy += 20
	kwR := shellRect{X: ix, Y: cy, W: iw, H: 36}
	m.fieldRects["qmKey"] = kwR
	tdBox(kwR.X, kwR.Y, kwR.W, kwR.H, 4, p.inputOutlineBg)
	tdStroke(kwR.X, kwR.Y, kwR.W, kwR.H, 4, map[bool]uint32{true: p.inputFocusBorder, false: p.border}[m.activeFld == "qmKey"])
	tdStr(kwR.X+10, kwR.cy(), pcFontBody, "/", p.accent, 1)
	kwDisp := m.qmDraft.Keyword
	if m.activeFld == "qmKey" {
		kwDisp += m.preedit
	}
	if kwDisp == "" {
		tdStr(kwR.X+22, kwR.cy(), pcFontSmall, "xinchao", p.soft, 0)
	} else {
		tdStr(kwR.X+22, kwR.cy(), pcFontSmall, tdTrim(kwDisp, kwR.W-34, pcFontSmall, 0), p.fg, 0)
	}
	m.addHit(kwR, "qme:key", func(int, int) { m.activeFld = "qmKey" })
	cy += 48

	// Nội dung
	tdStr(ix, cy+8, pcFont12, "Nội dung tin nhắn *", p.sub, 1)
	tdEnd(ix+iw, cy+8, 11, fmt.Sprintf("%d/%d", utf8.RuneCountInString(m.qmDraft.Text), quickMsgMaxContentLen), p.soft, 0)
	cy += 20
	txtR := shellRect{X: ix, Y: cy, W: iw, H: 112}
	m.fieldRects["qmText"] = txtR
	tdBox(txtR.X, txtR.Y, txtR.W, txtR.H, 4, p.inputOutlineBg)
	tdStroke(txtR.X, txtR.Y, txtR.W, txtR.H, 4, map[bool]uint32{true: p.inputFocusBorder, false: p.border}[m.activeFld == "qmText"])
	tDisp := m.qmDraft.Text
	if m.activeFld == "qmText" {
		tDisp += m.preedit
	}
	if tDisp == "" {
		tdStr(txtR.X+10, txtR.Y+16, pcFontSmall, "Nhập nội dung tin nhắn nhanh...", p.soft, 0)
	} else {
		lines := tdWrap(tDisp, txtR.W-20, pcFontSmall, 0, 5)
		for i, ln := range lines {
			tdStr(txtR.X+10, txtR.Y+14+i*19, pcFontSmall, ln, p.fg, 0)
		}
	}
	m.addHit(txtR, "qme:txt", func(int, int) { m.activeFld = "qmText" })
	cy += 124

	// Photo attachment preview / picker
	if m.qmDraft.hasMedia() {
		media := m.qmDraft.Media.Items[0]
		tdBox(ix, cy, iw, 54, 6, p.subtle)
		tdIco("chatbar-photo", ix+22, cy+27, 20, p.accent)
		tdStr(ix+42, cy+27, pcFontSmall, tdTrim(media.label(), iw-110, pcFontSmall, 0), p.fg, 0)
		rmR := shellRect{X: ix + iw - 34, Y: cy + 13, W: 26, H: 26}
		tdIco("Close_24_Line", rmR.cx(), rmR.cy(), 16, p.err)
		m.addHit(rmR, "qme:rmImg", func(int, int) {
			m.qmDraft.Media = nil
			m.qmDraft.RemovedMedia = true
		})
	} else {
		addImgR := shellRect{X: ix, Y: cy, W: 148, H: 34}
		tdBox(addImgR.X, addImgR.Y, addImgR.W, addImgR.H, 6, p.tile)
		tdIco("chatbar-photo", addImgR.X+18, addImgR.cy(), 16, p.fg)
		tdStr(addImgR.X+34, addImgR.cy(), pcFontSmall, "Thêm ảnh đính kèm", p.fg, 0)
		m.addHit(addImgR, "qme:addImg", func(int, int) {
			path, err := chooseFile(true)
			if err != nil || path == "" {
				return
			}
			meta, err := inspectQuickMsgPhotoMeta(path)
			if err != nil {
				m.errMsg = friendlyErrorVN(err, "Không thể đọc ảnh đính kèm")
				return
			}
			m.qmDraft.Media = &quickMsgMedia{Items: []quickMsgMediaItem{meta}}
			m.qmDraft.RemovedMedia = false
		})
	}

	// Footer
	footY := my + mh - footH
	tdFill(mx, footY, mw, 1, p.line)
	cancelR := shellRect{X: mx + mw - 180, Y: footY + 12, W: 76, H: 32}
	saveR := shellRect{X: mx + mw - 96, Y: footY + 12, W: 80, H: 32}
	tdBox(cancelR.X, cancelR.Y, cancelR.W, cancelR.H, 4, p.tile)
	tdCenter(cancelR.cx(), cancelR.cy(), pcFontBody, "Hủy", p.fg, 1)
	m.addHit(cancelR, "qme:cancel", func(int, int) { openQuickMsgManagerModal() })

	canSave := !m.busy && strings.TrimSpace(m.qmDraft.Keyword) != "" && (strings.TrimSpace(m.qmDraft.Text) != "" || m.qmDraft.hasMedia())
	tdBox(saveR.X, saveR.Y, saveR.W, saveR.H, 4, socialPrimaryBtnBg(canSave))
	tdCenter(saveR.cx(), saveR.cy(), pcFontBody, okLbl, socialPrimaryBtnFG(), 1)
	m.addHit(saveR, "qme:save", func(int, int) { m.submitQuickMsg() })
}

func (m *bizModalHost) submitQuickMsg() {
	if m.busy {
		return
	}
	valid, err := validateQuickMsgDraft(m.qmDraft, m.qmSnap.Items, m.qmSnap.maxLimit())
	if err != nil {
		m.errMsg = friendlyErrorVN(err, "Vui lòng kiểm tra lại nội dung tin nhắn nhanh")
		return
	}
	m.errMsg = ""
	if local != nil {
		cur := loadSampleQuickMessages()
		now := time.Now().UnixMilli()
		it := quickMsgItem{ID: valid.ID, Keyword: valid.Keyword, Text: valid.Text, Params: valid.Params, Version: cur.Version + 1, UpdatedAt: now}
		if valid.hasMedia() {
			it.Type = 1
			it.Media = &quickMsgMedia{Items: slices.Clone(valid.Media.Items)}
		}
		if it.ID == 0 {
			maxID := 0
			for _, x := range cur.Items {
				if x.ID > maxID {
					maxID = x.ID
				}
			}
			it.ID = maxID + 1
		}
		next := upsertQuickMsgInSnapshot(cur, it, cur.Version+1, now)
		saveSampleQuickMessages(next)
		openQuickMsgManagerModal()
		notice("Đã lưu tin nhắn nhanh")
		return
	}
	if online == nil || online.c == nil {
		m.errMsg = "Cần kết nối tài khoản"
		return
	}
	m.busy = true
	ch := make(chan bizAsyncEvent, 1)
	m.asyncCh = ch
	ctx := todoAsyncCtx()
	c := online.c
	arch := online.archive
	go func() {
		var (
			next quickMsgSnapshot
			ae   accountToolError
		)
		if valid.ID == 0 {
			next, _, ae = createAccountQuickMsg(ctx, c, arch, valid)
		} else {
			next, _, ae = updateAccountQuickMsg(ctx, c, arch, valid)
		}
		if !ae.IsZero() {
			ch <- bizAsyncEvent{err: ae.UserMessage}
		} else {
			ch <- bizAsyncEvent{
				notice: "Đã lưu tin nhắn nhanh",
				apply: func() {
					m.qmSnap = next
					m.kind = bizModalQuickMsgList
				},
			}
		}
		wakeUI()
	}()
}

// --- (B) 600px Auto Reply (ar-manage) & Unified popupEditor ---

func drawAutoReplyManagerModal() {
	p := theme
	m := bizModals
	mw := min(autoReplyModalW, max(420, W-32))
	mh := min(autoReplyModalH, max(360, H-32))
	mx := (W - mw) / 2
	my := (H - mh) / 2
	m.bounds = shellRect{X: mx, Y: my, W: mw, H: mh}

	tdCurtain()
	tdShadow(mx, my, mw, mh, 6, shadowOverlay)
	tdBox(mx, my, mw, mh, 6, p.bg)
	tdStroke(mx, my, mw, mh, 6, p.border)

	hdrH := 48
	tdStr(mx+16, my+hdrH/2, pcFont16, "Tin nhắn trả lời tự động", p.fg, 1)
	closeR := shellRect{X: mx + mw - 38, Y: my + 10, W: 28, H: 28}
	if m.hoverID == "ar:close" {
		tdBox(closeR.X, closeR.Y, closeR.W, closeR.H, 14, p.hover)
	}
	tdIco("Close_24_Line", closeR.cx(), closeR.cy(), 18, p.sub)
	m.addHit(closeR, "ar:close", func(int, int) { closeBizModals() })
	tdFill(mx, my+hdrH-1, mw, 1, p.line)

	// Sub-header: Description + Quota + Tạo mới button
	curY := my + hdrH + 12
	tdStr(mx+16, curY+8, pcFontSmall, "Tự động gửi tin nhắn khi bạn vắng mặt hoặc ngoài giờ làm việc.", p.sub, 0)
	curY += 28
	tdStr(mx+16, curY+14, pcFontSmall, fmt.Sprintf("Danh sách (%d)", len(m.arRules)), p.fg, 1)
	createR := shellRect{X: mx + mw - 104, Y: curY, W: 88, H: 28}
	cBg := p.btnTonal
	if m.hoverID == "ar:create" {
		cBg = p.btnTonalHover
	}
	tdBox(createR.X, createR.Y, createR.W, createR.H, 4, cBg)
	tdCenter(createR.cx(), createR.cy(), pcFontSmall, "+ Tạo mới", p.btnTonalFG, 1)
	m.addHit(createR, "ar:create", func(int, int) {
		openAutoReplyEditorModal(newDefaultAutoReply(time.Now()))
	})
	curY += 36

	if m.errMsg != "" {
		tdBox(mx+16, curY, mw-32, 28, 4, p.errBg)
		tdStr(mx+24, curY+14, pcFont12, tdTrim(m.errMsg, mw-48, pcFont12, 0), p.err, 0)
		curY += 34
	}

	// Scrollable 80px .ar-item 2-row grid cards
	listY := curY
	listH := max(80, my+mh-listY-12)
	m.viewH = listH
	tdClipPush(mx, listY, mw, listH)
	if len(m.arRules) == 0 {
		// Empty artwork (P5C-25)
		tdCircle(mx+mw/2-30, listY+40, 60, p.infoBg)
		tdIco("AutoReply_24_Line", mx+mw/2, listY+70, 30, p.accent)
		tdCenter(mx+mw/2, listY+122, pcFontBody, "Chưa có tin trả lời tự động nào.", p.fg, 1)
		tdCenter(mx+mw/2, listY+144, pcFont12, "Nhấn Tạo mới để thiết lập khung giờ và đối tượng nhận tin.", p.sub, 0)
		m.contentH = 190
	} else {
		iy := listY + 4 - m.scrollY
		for idx, rec := range m.arRules {
			rec := rec
			a := cloneAutoReplyReq(rec.Req)
			rowR := shellRect{X: mx + 16, Y: iy, W: mw - 32, H: 80}
			id := fmt.Sprintf("ar:row:%d:%d", idx, a.ID)
			hovered := m.hoverID == id || strings.HasPrefix(m.hoverID, id+":")
			if rowR.bottom() >= listY && rowR.Y < listY+listH {
				// .ar-item.-disable styling when !Enable
				bg := p.bg
				ink := p.fg
				if !a.Enable {
					bg = p.subtle
					ink = p.sub
				} else if hovered {
					bg = p.hover
				}
				tdBox(rowR.X, rowR.Y, rowR.W, rowR.H, 6, bg)
				tdStroke(rowR.X, rowR.Y, rowR.W, rowR.H, 6, p.borderSubtle)

				// Row 1: Time-range badge + clickable Audience Scope chip + inline Toggle switch
				timeStr := replyHours(a)
				tw := min(210, tdWidth(timeStr, pcFont12, 1)+16)
				tdBox(rowR.X+12, rowR.Y+12, tw, 22, 4, p.infoBg)
				tdStr(rowR.X+20, rowR.Y+23, pcFont12, tdTrim(timeStr, tw-12, pcFont12, 1), p.accent, 1)

				scopeStr := replyScopes[a.Scope]
				if a.Scope >= 2 && len(a.UIDs) > 0 {
					scopeStr += fmt.Sprintf(" (%d)", len(a.UIDs))
				}
				sw := min(180, tdWidth(scopeStr, pcFont12, 0)+20)
				scR := shellRect{X: rowR.X + 12 + tw + 8, Y: rowR.Y + 12, W: sw, H: 22}
				tdBox(scR.X, scR.Y, scR.W, scR.H, 11, p.tile)
				tdCenter(scR.cx(), scR.cy(), pcFont12, tdTrim(scopeStr, sw-12, pcFont12, 0), p.fg, 0)

				// Inline Toggle Switch (size m)
				togR := shellRect{X: rowR.right() - 52, Y: rowR.Y + 12, W: 38, H: 22}
				if todoCanDraw() {
					drawInfoToggle(togR.X, togR.cy(), a.Enable)
				}

				// Row 2: Reply text preview + Edit / Delete icons
				tdStr(rowR.X+12, rowR.Y+56, pcFontBody, tdTrim(a.Content, rowR.W-96, pcFontBody, 0), ink, 0)
				editR := shellRect{X: rowR.right() - 72, Y: rowR.Y + 44, W: 28, H: 28}
				delR := shellRect{X: rowR.right() - 40, Y: rowR.Y + 44, W: 28, H: 28}
				if hovered || !todoCanDraw() {
					if m.hoverID == id+":edit" {
						tdBox(editR.X, editR.Y, editR.W, editR.H, 14, p.tileHover)
					}
					if m.hoverID == id+":del" {
						tdBox(delR.X, delR.Y, delR.W, delR.H, 14, p.btnDangerTonal)
					}
					if rec.CanEdit {
						tdIco("icon-outline-edit", editR.cx(), editR.cy(), 16, p.fg)
					}
					tdIco("outline-trash", delR.cx(), delR.cy(), 16, p.err)
				}

				// Hits: base row -> editor; scope chip -> editor with friends picker; toggle -> inline toggle; edit/del
				m.addHit(clipRectY(rowR, listY, listY+listH), id, func(int, int) {
					if rec.CanEdit {
						openAutoReplyEditorModal(a)
					}
				})
				m.addHit(clipRectY(scR, listY, listY+listH), id+":scope", func(int, int) {
					if rec.CanEdit {
						openAutoReplyEditorModal(a)
						if a.Scope >= 2 {
							m.arPickFriends = true
						}
					}
				})
				m.addHit(clipRectY(togR, listY, listY+listH), id+":toggle", func(int, int) {
					m.toggleAutoReplyInline(a)
				})
				if rec.CanEdit {
					m.addHit(clipRectY(editR, listY, listY+listH), id+":edit", func(int, int) { openAutoReplyEditorModal(a) })
				}
				m.addHit(clipRectY(delR, listY, listY+listH), id+":del", func(int, int) { m.deleteAutoReplyInline(a) })
			}
			iy += 88
		}
		m.contentH = len(m.arRules)*88 + 12
	}
	tdClipPop()
	if m.contentH > m.viewH {
		tdScrollbar(mx+mw-7, listY+2, max(20, listH-4), m.contentH, m.viewH, m.scrollY)
	}
}

func (m *bizModalHost) toggleAutoReplyInline(a zalo.AutoReplyReq) {
	updated := cloneAutoReplyReq(a)
	updated.Enable = !updated.Enable
	if online == nil || online.c == nil {
		for i := range m.arRules {
			if m.arRules[i].Req.ID == updated.ID {
				m.arRules[i].Req = updated
			}
		}
		notice(map[bool]string{true: "Đã bật tin trả lời tự động", false: "Đã tắt tin trả lời tự động"}[updated.Enable])
		return
	}
	m.busy = true
	ch := make(chan bizAsyncEvent, 1)
	m.asyncCh = ch
	ctx := todoAsyncCtx()
	c := online.c
	go func() {
		if _, err := c.AutoReply.Update(ctx, updated); err != nil {
			ch <- bizAsyncEvent{err: businessErrorMessage(err, "Không cập nhật được trạng thái trả lời tự động.")}
		} else {
			owner := c.SelfID()
			ch <- bizAsyncEvent{
				notice: map[bool]string{true: "Đã bật tin trả lời tự động", false: "Đã tắt tin trả lời tự động"}[updated.Enable],
				apply: func() {
					updateCachedAutoReplyRule(owner, updated, false)
					for i := range m.arRules {
						if m.arRules[i].Req.ID == updated.ID {
							m.arRules[i].Req = updated
						}
					}
				},
			}
		}
		wakeUI()
	}()
}

func (m *bizModalHost) deleteAutoReplyInline(a zalo.AutoReplyReq) {
	confirm("Xóa tin trả lời tự động", a.Content, func() {
		if online == nil || online.c == nil {
			m.arRules = slices.DeleteFunc(m.arRules, func(r autoReplyRecord) bool { return r.Req.ID == a.ID })
			m.kind = bizModalAutoReplyList
			notice("Đã xóa tin trả lời tự động")
			return
		}
		m.busy = true
		ch := make(chan bizAsyncEvent, 1)
		m.asyncCh = ch
		ctx := todoAsyncCtx()
		c := online.c
		go func() {
			if _, err := c.AutoReply.Delete(ctx, a.ID); err != nil {
				ch <- bizAsyncEvent{err: businessErrorMessage(err, "Không xóa được tin trả lời tự động.")}
			} else {
				owner := c.SelfID()
				ch <- bizAsyncEvent{
					notice: "Đã xóa tin trả lời tự động",
					apply: func() {
						updateCachedAutoReplyRule(owner, a, true)
						m.arRules = slices.DeleteFunc(m.arRules, func(r autoReplyRecord) bool { return r.Req.ID == a.ID })
						m.kind = bizModalAutoReplyList
					},
				}
			}
			wakeUI()
		}()
	})
}

func drawAutoReplyEditorModal() {
	p := theme
	m := bizModals
	mw := min(510, max(380, W-32))
	mh := min(540, max(400, H-32))
	mx := (W - mw) / 2
	my := (H - mh) / 2
	m.bounds = shellRect{X: mx, Y: my, W: mw, H: mh}

	tdCurtain()
	tdShadow(mx, my, mw, mh, 6, shadowOverlay)
	tdBox(mx, my, mw, mh, 6, p.bg)
	tdStroke(mx, my, mw, mh, 6, p.border)

	hdrH := 48
	footH := 56
	title := "Tạo mới tin trả lời tự động"
	okLbl := "Tạo"
	if m.arDraft.ID > 0 {
		title = "Chỉnh sửa tin trả lời tự động"
		okLbl = "Lưu"
	}
	backR := shellRect{X: mx + 10, Y: my + 10, W: 28, H: 28}
	tdIco("Chevron_Left_24_Line", backR.cx(), backR.cy(), 18, p.fg)
	m.addHit(backR, "are:back", func(int, int) { openAutoReplyManagerModal() })
	tdStr(mx+42, my+hdrH/2, pcFont16, title, p.fg, 1)
	closeR := shellRect{X: mx + mw - 38, Y: my + 10, W: 28, H: 28}
	tdIco("Close_24_Line", closeR.cx(), closeR.cy(), 18, p.sub)
	m.addHit(closeR, "are:close", func(int, int) { closeBizModals() })
	tdFill(mx, my+hdrH-1, mw, 1, p.line)

	bodyY := my + hdrH
	bodyH := mh - hdrH - footH
	m.viewH = bodyH
	tdClipPush(mx, bodyY, mw, bodyH)

	cy := bodyY + 14 - m.scrollY
	ix := mx + 16
	iw := mw - 32
	if m.errMsg != "" {
		tdBox(ix, cy, iw, 28, 4, p.errBg)
		tdStr(ix+10, cy+14, pcFont12, tdTrim(m.errMsg, iw-20, pcFont12, 0), p.err, 0)
		cy += 36
	}

	// 1. Nội dung + live char counter
	tdStr(ix, cy+8, pcFont12, "Nội dung tin trả lời *", p.sub, 1)
	tdEnd(ix+iw, cy+8, 11, fmt.Sprintf("%d/%d", utf8.RuneCountInString(m.arDraft.Content), autoReplyMaxContent), p.soft, 0)
	cy += 20
	cntR := shellRect{X: ix, Y: cy, W: iw, H: 90}
	m.fieldRects["arContent"] = cntR
	tdBox(cntR.X, cntR.Y, cntR.W, cntR.H, 4, p.inputOutlineBg)
	tdStroke(cntR.X, cntR.Y, cntR.W, cntR.H, 4, map[bool]uint32{true: p.inputFocusBorder, false: p.border}[m.activeFld == "arContent"])
	cDisp := m.arDraft.Content
	if m.activeFld == "arContent" {
		cDisp += m.preedit
	}
	if cDisp == "" {
		tdStr(cntR.X+10, cntR.Y+16, pcFontSmall, "Nhập nội dung tin nhắn tự động trả lời...", p.soft, 0)
	} else {
		lines := tdWrap(cDisp, cntR.W-20, pcFontSmall, 0, 4)
		for i, ln := range lines {
			tdStr(cntR.X+10, cntR.Y+14+i*19, pcFontSmall, ln, p.fg, 0)
		}
	}
	m.addHit(clipRectY(cntR, bodyY, bodyY+bodyH), "are:content", func(int, int) { m.activeFld = "arContent" })
	cy += 102

	// 2. Thời gian áp dụng (presets + custom start/end + "ngày hôm sau")
	tdStr(ix, cy+8, pcFont12, "Thời gian áp dụng", p.sub, 1)
	cy += 22
	presets := []struct {
		idx           int
		label, fm, to string
	}{
		{0, "Cả ngày", "00:00", "00:00"},
		{1, "12:00 – 13:30", "12:00", "13:30"},
		{2, "18:00 – 07:30", "18:00", "07:30"},
		{3, "Tùy chọn", "", ""},
	}
	px := ix
	for _, pr := range presets {
		pr := pr
		pw := tdWidth(pr.label, pcFont12, 1) + 18
		if px+pw > ix+iw {
			px = ix
			cy += 30
		}
		prR := shellRect{X: px, Y: cy, W: pw, H: 26}
		bg, fg := p.subtle, p.sub
		if m.arTimePreset == pr.idx {
			bg, fg = p.btnTonal, p.accent
		}
		tdBox(prR.X, prR.Y, prR.W, prR.H, 13, bg)
		tdCenter(prR.cx(), prR.cy(), pcFont12, pr.label, fg, 1)
		m.addHit(clipRectY(prR, bodyY, bodyY+bodyH), fmt.Sprintf("are:tm:%d", pr.idx), func(int, int) {
			m.arTimePreset = pr.idx
			if pr.fm != "" {
				m.arStartStr = pr.fm
				m.arEndStr = pr.to
				replyWindow(&m.arDraft, pr.fm, pr.to)
				m.arDraft.Recurrence = []string{dailyReply}
			}
		})
		px += pw + 6
	}
	cy += 34

	// Start / End custom inputs + "ngày hôm sau" indicator
	startR := shellRect{X: ix, Y: cy, W: 112, H: 32}
	endR := shellRect{X: ix + 136, Y: cy, W: 112, H: 32}
	m.fieldRects["arStart"] = startR
	m.fieldRects["arEnd"] = endR
	tdBox(startR.X, startR.Y, startR.W, startR.H, 4, p.inputOutlineBg)
	tdStroke(startR.X, startR.Y, startR.W, startR.H, 4, map[bool]uint32{true: p.inputFocusBorder, false: p.border}[m.activeFld == "arStart"])
	tdCenter(startR.cx(), startR.cy(), pcFontSmall, m.arStartStr, p.fg, 0)
	tdCenter(ix+124, cy+16, pcFontSmall, "→", p.sub, 0)
	tdBox(endR.X, endR.Y, endR.W, endR.H, 4, p.inputOutlineBg)
	tdStroke(endR.X, endR.Y, endR.W, endR.H, 4, map[bool]uint32{true: p.inputFocusBorder, false: p.border}[m.activeFld == "arEnd"])
	tdCenter(endR.cx(), endR.cy(), pcFontSmall, m.arEndStr, p.fg, 0)
	m.addHit(clipRectY(startR, bodyY, bodyY+bodyH), "are:start", func(int, int) { m.activeFld = "arStart"; m.arTimePreset = 3 })
	m.addHit(clipRectY(endR, bodyY, bodyY+bodyH), "are:end", func(int, int) { m.activeFld = "arEnd"; m.arTimePreset = 3 })

	if isOvernightTimeStrings(m.arStartStr, m.arEndStr) {
		tdBox(endR.right()+8, cy+4, 98, 24, 12, p.warnBg)
		tdCenter(endR.right()+57, cy+16, 11, "ngày hôm sau", p.warning, 1)
	}
	cy += 44

	// 3. Gửi cho (Audience radio buttons + inline friend selector)
	tdStr(ix, cy+8, pcFont12, "Gửi cho", p.sub, 1)
	cy += 22
	for k, lbl := range replyScopes {
		k, lbl := k, lbl
		rrRadio := shellRect{X: ix, Y: cy, W: iw, H: 30}
		selectedScope := m.arDraft.Scope == k
		ic, icC := "radio-unchecked", p.sub
		if selectedScope {
			ic, icC = "radio-checked", p.accent
		}
		tdIco(ic, rrRadio.X+12, rrRadio.cy(), 16, icC)
		txt := lbl
		if k >= 2 && selectedScope {
			txt += fmt.Sprintf(" (%d người)", len(m.arDraft.UIDs))
		}
		tdStr(rrRadio.X+30, rrRadio.cy(), pcFontSmall, txt, p.fg, 0)
		m.addHit(clipRectY(rrRadio, bodyY, bodyY+bodyH), fmt.Sprintf("are:sc:%d", k), func(int, int) {
			m.arDraft.Scope = k
			if k < 2 {
				m.arDraft.UIDs = nil
				m.arPickFriends = false
			} else {
				m.arPickFriends = true
			}
		})
		cy += 32
	}
	if m.arDraft.Scope >= 2 && m.arPickFriends && groups != nil {
		me := todoSelfID()
		for j, r := range groups.rows {
			if !r.Direct || !r.Friend || r.Left {
				continue
			}
			uid := model.ID(strings.TrimPrefix(r.ID.String(), "u"))
			if !validID(uid) || uid == me {
				continue
			}
			name := r.Name
			if j < len(people) && people[j].name != "" {
				name = people[j].name
			}
			picked := slices.Contains(m.arDraft.UIDs, uid)
			frR := shellRect{X: ix + 20, Y: cy, W: iw - 20, H: 30}
			ic, icC := "sq-checkbox-unchecked", p.sub
			if picked {
				ic, icC = "sq-checkbox-checked", p.accent
			}
			tdIco(ic, frR.X+12, frR.cy(), 15, icC)
			tdStr(frR.X+28, frR.cy(), pcFont12, tdTrim(name, frR.W-36, pcFont12, 0), p.fg, 0)
			m.addHit(clipRectY(frR, bodyY, bodyY+bodyH), "are:fr:"+uid.String(), func(int, int) {
				if idx := slices.Index(m.arDraft.UIDs, uid); idx >= 0 {
					m.arDraft.UIDs = slices.Delete(m.arDraft.UIDs, idx, idx+1)
				} else if len(m.arDraft.UIDs) < autoReplyMaxUIDs {
					m.arDraft.UIDs = append(m.arDraft.UIDs, uid)
				}
			})
			cy += 32
		}
	}

	m.contentH = (cy - (bodyY - m.scrollY)) + 16
	tdClipPop()
	if m.contentH > m.viewH {
		tdScrollbar(mx+mw-7, bodyY+4, max(20, bodyH-8), m.contentH, m.viewH, m.scrollY)
	}

	// Footer
	footY := my + mh - footH
	tdFill(mx, footY, mw, 1, p.line)
	if m.arDraft.ID > 0 {
		delR := shellRect{X: mx + 16, Y: footY + 12, W: 32, H: 32}
		tdBox(delR.X, delR.Y, delR.W, delR.H, 4, p.btnDangerTonal)
		tdIco("outline-trash", delR.cx(), delR.cy(), 16, p.err)
		m.addHit(delR, "are:del", func(int, int) { m.deleteAutoReplyInline(m.arDraft) })
	}
	cancelR := shellRect{X: mx + mw - 180, Y: footY + 12, W: 76, H: 32}
	saveR := shellRect{X: mx + mw - 96, Y: footY + 12, W: 80, H: 32}
	tdBox(cancelR.X, cancelR.Y, cancelR.W, cancelR.H, 4, p.tile)
	tdCenter(cancelR.cx(), cancelR.cy(), pcFontBody, "Hủy", p.fg, 1)
	m.addHit(cancelR, "are:cancel", func(int, int) { openAutoReplyManagerModal() })

	canSave := !m.busy && strings.TrimSpace(m.arDraft.Content) != ""
	tdBox(saveR.X, saveR.Y, saveR.W, saveR.H, 4, socialPrimaryBtnBg(canSave))
	tdCenter(saveR.cx(), saveR.cy(), pcFontBody, okLbl, socialPrimaryBtnFG(), 1)
	m.addHit(saveR, "are:save", func(int, int) { m.submitAutoReply() })
}

func isOvernightTimeStrings(startStr, endStr string) bool {
	t, e1 := time.Parse("15:04", strings.TrimSpace(startStr))
	u, e2 := time.Parse("15:04", strings.TrimSpace(endStr))
	if e1 != nil || e2 != nil {
		return false
	}
	if t.Equal(u) {
		return false // 00:00 -> 00:00 is "Cả ngày"
	}
	return u.Before(t)
}

func (m *bizModalHost) submitAutoReply() {
	if m.busy {
		return
	}
	req := cloneAutoReplyReq(m.arDraft)
	if !replyWindow(&req, m.arStartStr, m.arEndStr) {
		m.errMsg = "Nhập khung giờ theo định dạng HH:MM (ví dụ 18:00)"
		return
	}
	if errMsg := validateAutoReply(&req); errMsg != "" {
		m.errMsg = errMsg
		return
	}
	m.errMsg = ""
	if online == nil || online.c == nil {
		if req.ID == 0 {
			req.ID = int(time.Now().Unix() % 100000)
			m.arRules = append([]autoReplyRecord{{Req: req, CanEdit: true}}, m.arRules...)
		} else {
			for i := range m.arRules {
				if m.arRules[i].Req.ID == req.ID {
					m.arRules[i].Req = req
				}
			}
		}
		m.kind = bizModalAutoReplyList
		notice("Đã lưu tin trả lời tự động")
		return
	}
	m.busy = true
	ch := make(chan bizAsyncEvent, 1)
	m.asyncCh = ch
	ctx := todoAsyncCtx()
	c := online.c
	go func() {
		var err error
		if req.ID == 0 {
			_, err = c.AutoReply.Create(ctx, req)
		} else {
			_, err = c.AutoReply.Update(ctx, req)
		}
		if err != nil {
			ch <- bizAsyncEvent{err: businessErrorMessage(err, "Không lưu được tin trả lời tự động.")}
		} else {
			owner := c.SelfID()
			ch <- bizAsyncEvent{
				notice: "Đã lưu tin trả lời tự động",
				apply: func() {
					if req.ID > 0 {
						updateCachedAutoReplyRule(owner, req, false)
					}
					openAutoReplyManagerModal()
				},
			}
		}
		wakeUI()
	}()
}

// --- (C) 420x500 BANK_ACCOUNT_MANAGEMENT Stack Modal (LIST / CREATE / EDIT) ---

func drawBankManagerModal() {
	p := theme
	m := bizModals
	mw := min(bankCardManagerW, max(340, W-32))
	mh := min(bankCardManagerH, max(380, H-32))
	mx := (W - mw) / 2
	my := (H - mh) / 2
	m.bounds = shellRect{X: mx, Y: my, W: mw, H: mh}

	tdCurtain()
	tdShadow(mx, my, mw, mh, 6, shadowOverlay)
	tdBox(mx, my, mw, mh, 6, p.bg)
	tdStroke(mx, my, mw, mh, 6, p.border)

	hdrH := 48
	isForm := m.bkPage == "create" || m.bkPage == "edit"
	title := "Quản lý số tài khoản"
	if m.bkPage == "create" {
		title = "Thêm tài khoản ngân hàng"
	} else if m.bkPage == "edit" {
		title = "Chỉnh sửa tài khoản"
	}
	if isForm {
		backR := shellRect{X: mx + 10, Y: my + 10, W: 28, H: 28}
		tdIco("Chevron_Left_24_Line", backR.cx(), backR.cy(), 18, p.fg)
		m.addHit(backR, "bk:back", func(int, int) {
			m.bkPage = "list"
			m.bkBankDrop = false
			m.errMsg = ""
			m.scrollY = 0
		})
		tdStr(mx+42, my+hdrH/2, pcFont16, title, p.fg, 1)
	} else {
		tdStr(mx+16, my+hdrH/2, pcFont16, title, p.fg, 1)
	}
	closeR := shellRect{X: mx + mw - 38, Y: my + 10, W: 28, H: 28}
	tdIco("Close_24_Line", closeR.cx(), closeR.cy(), 18, p.sub)
	m.addHit(closeR, "bk:close", func(int, int) { closeBizModals() })
	tdFill(mx, my+hdrH-1, mw, 1, p.line)

	if !isForm {
		drawBankManagerListPage(mx, my+hdrH, mw, mh-hdrH)
		return
	}
	drawBankManagerFormPage(mx, my+hdrH, mw, mh-hdrH)
}

func drawBankManagerListPage(x, y, w, h int) {
	p := theme
	m := bizModals
	footH := 64
	listH := max(60, h-footH)
	m.viewH = listH

	tdClipPush(x, y, w, listH)
	cy := y + 10 - m.scrollY
	if m.errMsg != "" {
		tdBox(x+16, cy, w-32, 28, 4, p.errBg)
		tdStr(x+24, cy+14, pcFont12, tdTrim(m.errMsg, w-48, pcFont12, 0), p.err, 0)
		cy += 36
	}
	if len(m.bkSnap.Accounts) == 0 {
		tdCircle(x+w/2-28, cy+44, 56, p.infoBg)
		tdIco("Bank_24_Line", x+w/2, cy+72, 28, p.accent)
		tdCenter(x+w/2, cy+122, pcFontBody, "Chưa có số tài khoản nào", p.fg, 1)
		tdCenter(x+w/2, cy+144, pcFont12, "Thêm tài khoản ngân hàng để gửi nhanh trong cuộc trò chuyện", p.sub, 0)
		m.contentH = 190
	} else {
		for idx, acct := range m.bkSnap.Accounts {
			acct := acct
			rowR := shellRect{X: x + 12, Y: cy, W: w - 24, H: 64}
			id := fmt.Sprintf("bk:row:%d:%d", idx, acct.AccountID)
			hovered := m.hoverID == id || strings.HasPrefix(m.hoverID, id+":")
			if rowR.bottom() >= y && rowR.Y < y+listH {
				bg := p.bg
				if hovered {
					bg = p.hover
				}
				tdBox(rowR.X, rowR.Y, rowR.W, rowR.H, 6, bg)
				tdStroke(rowR.X, rowR.Y, rowR.W, rowR.H, 6, p.borderSubtle)
				drawBankLogoBox(acct.BankLogo, rowR.X+12, rowR.Y+16, 32)
				numX := rowR.X + 54
				tdStr(numX, rowR.Y+22, pcFontBody, acct.BankNumber, p.fg, 1)
				if acct.IsDefault {
					px := numX + tdWidth(acct.BankNumber, pcFontBody, 1) + 8
					pw := tdWidth("Mặc định", 11, 1) + 10
					if px+pw < rowR.right()-70 {
						tdBox(px, rowR.Y+13, pw, 18, 4, p.subtle)
						tdCenter(px+pw/2, rowR.Y+22, 11, "Mặc định", p.sub, 1)
					}
				}
				sub := formatBankAccountSubtitle(acct, m.bkSnap.Banks)
				tdStr(numX, rowR.Y+44, pcFontSmall, tdTrim(sub, rowR.W-126, pcFontSmall, 0), p.sub, 0)

				// Base click opens consolidated Transfer Card Detail modal
				m.addHit(clipRectY(rowR, y, y+listH), id, func(int, int) {
					bank := findBankByBIN(m.bkSnap.Banks, acct.BIN)
					openTransferCardDetailModal(buildTransferCardData(acct, bank, ""))
				})

				// Hover-reveal Edit & Delete icons
				editR := shellRect{X: rowR.right() - 68, Y: rowR.Y + 18, W: 28, H: 28}
				delR := shellRect{X: rowR.right() - 36, Y: rowR.Y + 18, W: 28, H: 28}
				if hovered || !todoCanDraw() {
					if m.hoverID == id+":edit" {
						tdBox(editR.X, editR.Y, editR.W, editR.H, 14, p.tileHover)
					}
					if m.hoverID == id+":del" {
						tdBox(delR.X, delR.Y, delR.W, delR.H, 14, p.btnDangerTonal)
					}
					tdIco("icon-outline-edit", editR.cx(), editR.cy(), 16, p.fg)
					tdIco("outline-trash", delR.cx(), delR.cy(), 16, p.err)
				}
				m.addHit(clipRectY(editR, y, y+listH), id+":edit", func(int, int) {
					m.bkEditing = acct
					m.bkPage = "edit"
					m.bkBankDrop = false
					m.errMsg = ""
					m.activeFld = "bkNum"
				})
				m.addHit(clipRectY(delR, y, y+listH), id+":del", func(int, int) {
					m.deleteBankAccountInline(acct)
				})
			}
			cy += 72
		}
		m.contentH = (cy - (y - m.scrollY)) + 12
	}
	tdClipPop()
	if m.contentH > m.viewH {
		tdScrollbar(x+w-7, y+4, max(20, listH-8), m.contentH, m.viewH, m.scrollY)
	}

	// Sticky bottom full-width CTA ("Thêm tài khoản ngân hàng", primary-tonal, Plus_24_Line)
	fy := y + h - footH
	tdFill(x, fy, w, 1, p.line)
	ctaR := shellRect{X: x + 16, Y: fy + 12, W: w - 32, H: 40}
	cBg := p.btnTonal
	if m.hoverID == "bk:addBtn" {
		cBg = p.btnTonalHover
	}
	tdBox(ctaR.X, ctaR.Y, ctaR.W, ctaR.H, 6, cBg)
	tdIco("Plus_24_Line", ctaR.cx()-96, ctaR.cy(), 16, p.btnTonalFG)
	tdCenter(ctaR.cx()+10, ctaR.cy(), pcFontBody, "Thêm tài khoản ngân hàng", p.btnTonalFG, 1)
	m.addHit(ctaR, "bk:addBtn", func(int, int) {
		m.bkEditing = bankAccountItem{}
		m.bkPage = "create"
		m.bkBankDrop = false
		m.bkBankSearch = ""
		m.errMsg = ""
		m.activeFld = "bkNum"
	})
}

func drawBankManagerFormPage(x, y, w, h int) {
	p := theme
	m := bizModals
	footH := 56
	bodyH := max(60, h-footH)
	m.viewH = bodyH

	tdClipPush(x, y, w, bodyH)
	cy := y + 16 - m.scrollY
	ix := x + 16
	iw := w - 32
	if m.errMsg != "" {
		tdBox(ix, cy, iw, 28, 4, p.errBg)
		tdStr(ix+10, cy+14, pcFont12, tdTrim(m.errMsg, iw-20, pcFont12, 0), p.err, 0)
		cy += 36
	}

	// 1. Searchable Bank Dropdown
	tdStr(ix, cy+8, pcFont12, "Ngân hàng *", p.sub, 1)
	cy += 22
	bankLbl := "Chọn ngân hàng"
	if b := findBankByBIN(m.bkSnap.Banks, m.bkEditing.BIN); b != nil {
		bankLbl = b.ShortName
		if b.Name != "" && b.Name != b.ShortName {
			bankLbl += " · " + b.Name
		}
	} else if m.bkEditing.BankName != "" {
		bankLbl = m.bkEditing.BankName
	}
	selR := shellRect{X: ix, Y: cy, W: iw, H: 38}
	tdBox(selR.X, selR.Y, selR.W, selR.H, 4, p.inputOutlineBg)
	tdStroke(selR.X, selR.Y, selR.W, selR.H, 4, map[bool]uint32{true: p.inputFocusBorder, false: p.border}[m.bkBankDrop])
	if m.bkEditing.BIN > 0 {
		drawBankLogoBox(m.bkEditing.BankLogo, selR.X+8, selR.Y+7, 24)
		tdStr(selR.X+40, selR.cy(), pcFontSmall, tdTrim(bankLbl, selR.W-66, pcFontSmall, 0), p.fg, 0)
	} else {
		tdStr(selR.X+12, selR.cy(), pcFontSmall, bankLbl, p.soft, 0)
	}
	tdIco("Chevron_Down_24_Line", selR.right()-16, selR.cy(), 14, p.sub)
	m.addHit(clipRectY(selR, y, y+bodyH), "bk:bankDrop", func(int, int) {
		m.bkBankDrop = !m.bkBankDrop
		if m.bkBankDrop {
			m.activeFld = "bkSearch"
		}
	})
	cy += 44

	if m.bkBankDrop {
		// Search box inside dropdown
		bsR := shellRect{X: ix, Y: cy, W: iw, H: 32}
		m.fieldRects["bkSearch"] = bsR
		tdBox(bsR.X, bsR.Y, bsR.W, bsR.H, 4, p.field)
		tdStroke(bsR.X, bsR.Y, bsR.W, bsR.H, 4, p.inputFocusBorder)
		tdIco("Search_24_Line", bsR.X+14, bsR.cy(), 14, p.sub)
		dispS := m.bkBankSearch
		if m.activeFld == "bkSearch" {
			dispS += m.preedit
		}
		if dispS == "" {
			tdStr(bsR.X+28, bsR.cy(), pcFont12, "Tìm ngân hàng (VD: VCB, MB, Techcombank)...", p.soft, 0)
		} else {
			tdStr(bsR.X+28, bsR.cy(), pcFont12, dispS, p.fg, 0)
		}
		m.addHit(clipRectY(bsR, y, y+bodyH), "bk:searchBox", func(int, int) { m.activeFld = "bkSearch" })
		cy += 36

		banks := searchBanks(m.bkSnap.Banks, m.bkBankSearch)
		if len(banks) == 0 {
			banks = defaultVietnameseBanksFallback()
		}
		limit := min(5, len(banks))
		for i := 0; i < limit; i++ {
			b := banks[i]
			br := shellRect{X: ix, Y: cy, W: iw, H: 38}
			bg := p.surfaceOverlay
			if b.BIN == m.bkEditing.BIN {
				bg = p.selected
			} else if m.hoverID == fmt.Sprintf("bk:opt:%d", b.BIN) {
				bg = p.hover
			}
			tdBox(br.X, br.Y, br.W, br.H, 4, bg)
			drawBankLogoBox(b.Logo, br.X+6, br.Y+7, 24)
			tdStr(br.X+36, br.Y+13, pcFont12, b.ShortName, p.fg, 1)
			tdStr(br.X+36, br.Y+27, 11, tdTrim(b.Name, br.W-66, 11, 0), p.sub, 0)
			if b.BIN == m.bkEditing.BIN {
				tdIco("Check_24_Line", br.right()-16, br.cy(), 14, p.accent)
			}
			m.addHit(clipRectY(br, y, y+bodyH), fmt.Sprintf("bk:opt:%d", b.BIN), func(int, int) {
				m.bkEditing.BIN = b.BIN
				m.bkEditing.BankName = b.ShortName
				m.bkEditing.BankLogo = b.Logo
				m.bkBankDrop = false
				m.activeFld = "bkNum"
			})
			cy += 40
		}
		cy += 6
	}

	// 2. Account Number Input (maxLength 19, alphanumeric validation)
	tdStr(ix, cy+8, pcFont12, "Số tài khoản *", p.sub, 1)
	tdEnd(ix+iw, cy+8, 11, fmt.Sprintf("%d/%d", len(m.bkEditing.BankNumber), bankNumberMaxLen), p.soft, 0)
	cy += 22
	numR := shellRect{X: ix, Y: cy, W: iw, H: 36}
	m.fieldRects["bkNum"] = numR
	_, _, numErr := validateBankAccountInput(1, m.bkEditing.BankNumber, "VALID HOLDER")
	numInvalid := m.bkEditing.BankNumber != "" && numErr != nil
	tdBox(numR.X, numR.Y, numR.W, numR.H, 4, p.inputOutlineBg)
	bClr := p.border
	if numInvalid {
		bClr = p.borderErr
	} else if m.activeFld == "bkNum" {
		bClr = p.inputFocusBorder
	}
	tdStroke(numR.X, numR.Y, numR.W, numR.H, 4, bClr)
	nDisp := m.bkEditing.BankNumber
	if m.activeFld == "bkNum" {
		nDisp += m.preedit
	}
	if nDisp == "" {
		tdStr(numR.X+10, numR.cy(), pcFontSmall, "Nhập số tài khoản ngân hàng", p.soft, 0)
	} else {
		tdStr(numR.X+10, numR.cy(), pcFontBody, nDisp, p.fg, 0)
	}
	m.addHit(clipRectY(numR, y, y+bodyH), "bk:num", func(int, int) { m.activeFld = "bkNum"; m.bkBankDrop = false })
	cy += 42
	if numInvalid {
		tdStr(ix, cy+6, 11, friendlyErrorVN(numErr, "Số tài khoản không hợp lệ"), p.err, 0)
		cy += 18
	}

	// 3. Holder Name Input (maxLength 50, auto-uppercased, min 5 chars)
	tdStr(ix, cy+8, pcFont12, "Tên chủ tài khoản (không dấu, in hoa) *", p.sub, 1)
	cy += 22
	holR := shellRect{X: ix, Y: cy, W: iw, H: 36}
	m.fieldRects["bkHolder"] = holR
	_, _, holErr := validateBankAccountInput(1, "0123456789", m.bkEditing.HolderName)
	holInvalid := m.bkEditing.HolderName != "" && holErr != nil
	tdBox(holR.X, holR.Y, holR.W, holR.H, 4, p.inputOutlineBg)
	bClr = p.border
	if holInvalid {
		bClr = p.borderErr
	} else if m.activeFld == "bkHolder" {
		bClr = p.inputFocusBorder
	}
	tdStroke(holR.X, holR.Y, holR.W, holR.H, 4, bClr)
	hDisp := strings.ToUpper(m.bkEditing.HolderName)
	if m.activeFld == "bkHolder" {
		hDisp += strings.ToUpper(m.preedit)
	}
	if hDisp == "" {
		tdStr(holR.X+10, holR.cy(), pcFontSmall, "VD: NGUYEN VAN A", p.soft, 0)
	} else {
		tdStr(holR.X+10, holR.cy(), pcFontBody, tdTrim(hDisp, holR.W-20, pcFontBody, 0), p.fg, 0)
	}
	m.addHit(clipRectY(holR, y, y+bodyH), "bk:holder", func(int, int) { m.activeFld = "bkHolder"; m.bkBankDrop = false })
	cy += 42
	if holInvalid {
		tdStr(ix, cy+6, 11, friendlyErrorVN(holErr, "Tên chủ tài khoản không hợp lệ"), p.err, 0)
		cy += 18
	}

	m.contentH = (cy - (y - m.scrollY)) + 16
	tdClipPop()

	// Footer
	fy := y + h - footH
	tdFill(x, fy, w, 1, p.line)
	_, _, allErr := validateBankAccountInput(m.bkEditing.BIN, m.bkEditing.BankNumber, m.bkEditing.HolderName)
	canSubmit := !m.busy && allErr == nil
	okLbl := "Thêm"
	if m.bkPage == "edit" {
		okLbl = "Lưu thay đổi"
	}
	cancelR := shellRect{X: x + w - 216, Y: fy + 12, W: 76, H: 32}
	saveR := shellRect{X: x + w - 132, Y: fy + 12, W: 116, H: 32}
	tdBox(cancelR.X, cancelR.Y, cancelR.W, cancelR.H, 4, p.tile)
	tdCenter(cancelR.cx(), cancelR.cy(), pcFontBody, "Hủy", p.fg, 1)
	m.addHit(cancelR, "bk:cancel", func(int, int) { m.bkPage = "list"; m.errMsg = "" })
	tdBox(saveR.X, saveR.Y, saveR.W, saveR.H, 4, socialPrimaryBtnBg(canSubmit))
	tdCenter(saveR.cx(), saveR.cy(), pcFontSmall, okLbl, socialPrimaryBtnFG(), 1)
	m.addHit(saveR, "bk:save", func(int, int) { m.submitBankAccount() })
}

func defaultVietnameseBanksFallback() []bankConfigItem {
	return []bankConfigItem{
		{BIN: 970436, ShortName: "Vietcombank", Name: "Ngân hàng Ngoại thương Việt Nam", SearchKeyword: "VCB Vietcombank"},
		{BIN: 970407, ShortName: "Techcombank", Name: "Ngân hàng Kỹ thương Việt Nam", SearchKeyword: "TCB Techcombank"},
		{BIN: 970422, ShortName: "MBBank", Name: "Ngân hàng Quân đội", SearchKeyword: "MB MBBank"},
		{BIN: 970418, ShortName: "BIDV", Name: "Ngân hàng Đầu tư và Phát triển Việt Nam", SearchKeyword: "BIDV"},
		{BIN: 970415, ShortName: "VietinBank", Name: "Ngân hàng Công thương Việt Nam", SearchKeyword: "CTG VietinBank"},
		{BIN: 970416, ShortName: "ACB", Name: "Ngân hàng Á Châu", SearchKeyword: "ACB"},
		{BIN: 970423, ShortName: "TPBank", Name: "Ngân hàng Tiên Phong", SearchKeyword: "TPB TPBank"},
		{BIN: 970432, ShortName: "VPBank", Name: "Ngân hàng Việt Nam Thịnh Vượng", SearchKeyword: "VPB VPBank"},
	}
}

func (m *bizModalHost) submitBankAccount() {
	if m.busy {
		return
	}
	num, holder, err := validateBankAccountInput(m.bkEditing.BIN, m.bkEditing.BankNumber, m.bkEditing.HolderName)
	if err != nil {
		m.errMsg = friendlyErrorVN(err, "Thông tin tài khoản ngân hàng chưa hợp lệ")
		return
	}
	cur := m.bkEditing
	cur.BankNumber = num
	cur.HolderName = holder
	if local != nil {
		snap := loadSampleTransferSnapshot()
		if cur.AccountID == 0 {
			var maxID int64 = 100
			for _, it := range snap.Accounts {
				if it.AccountID > maxID {
					maxID = it.AccountID
				}
			}
			cur.AccountID = maxID + 1
			cur.ID = strconv.FormatInt(cur.AccountID, 10)
			cur.IsDefault = len(snap.Accounts) == 0
			snap.Accounts = append(snap.Accounts, cur)
			notice("Đã thêm số tài khoản")
		} else {
			for i := range snap.Accounts {
				if snap.Accounts[i].AccountID == cur.AccountID {
					cur.IsDefault = snap.Accounts[i].IsDefault
					snap.Accounts[i] = cur
					break
				}
			}
			notice("Đã lưu chỉnh sửa")
		}
		saveSampleTransferSnapshot(snap)
		m.bkSnap = snap
		m.bkPage = "list"
		m.errMsg = ""
		return
	}
	if online == nil || online.c == nil {
		m.errMsg = "Cần kết nối tài khoản"
		return
	}
	m.busy = true
	ch := make(chan bizAsyncEvent, 1)
	m.asyncCh = ch
	ctx := todoAsyncCtx()
	c := online.c
	arch := online.archive
	go func() {
		var (
			next transferSnapshot
			ae   accountToolError
		)
		if cur.AccountID == 0 {
			next, _, ae = createTransferAccount(ctx, c, arch, cur.BIN, num, holder)
		} else {
			next, _, ae = updateTransferAccount(ctx, c, arch, cur.AccountID, cur.BIN, num, holder)
		}
		if !ae.IsZero() {
			ch <- bizAsyncEvent{err: ae.UserMessage}
		} else {
			msg := "Đã lưu chỉnh sửa"
			if cur.AccountID == 0 {
				msg = "Đã thêm số tài khoản"
			}
			ch <- bizAsyncEvent{
				notice: msg,
				apply: func() {
					m.bkSnap = next
					m.bkPage = "list"
					m.errMsg = ""
				},
			}
		}
		wakeUI()
	}()
}

func (m *bizModalHost) deleteBankAccountInline(acct bankAccountItem) {
	if acct.IsDefault && len(m.bkSnap.Accounts) > 1 {
		m.errMsg = errCannotDeleteDefaultBank.Error()
		return
	}
	confirm("Xóa số tài khoản", fmt.Sprintf("Xóa tài khoản %s • %s?", acct.BankName, acct.BankNumber), func() {
		if local != nil {
			cur := loadSampleTransferSnapshot()
			cur.Accounts = slices.DeleteFunc(cur.Accounts, func(it bankAccountItem) bool { return it.AccountID == acct.AccountID })
			saveSampleTransferSnapshot(cur)
			m.bkSnap = cur
			notice("Đã xóa số tài khoản")
			return
		}
		if online == nil || online.c == nil {
			return
		}
		m.busy = true
		ch := make(chan bizAsyncEvent, 1)
		m.asyncCh = ch
		ctx := todoAsyncCtx()
		c := online.c
		arch := online.archive
		go func() {
			next, ae := deleteTransferAccount(ctx, c, arch, acct)
			if !ae.IsZero() {
				ch <- bizAsyncEvent{err: ae.UserMessage}
			} else {
				ch <- bizAsyncEvent{
					notice: "Đã xóa số tài khoản",
					apply:  func() { m.bkSnap = next },
				}
			}
			wakeUI()
		}()
	})
}

// --- (D) Consolidated Bank Transfer Card Detail Modal + Scannable VietQR (P5C-09) ---

// buildVietQRPayload builds a standard EMVCo NAPAS 247 VietQR string with CRC-16/CCITT-FALSE
// when tr.QRData is absent so users can scan directly from their banking app.
func buildVietQRPayload(card inbox.TransferCard) string {
	if q := strings.TrimSpace(card.QRData); q != "" {
		return q
	}
	bin := strings.TrimSpace(card.BankBIN)
	acc := strings.TrimSpace(card.AccountNumber)
	if bin == "" || acc == "" {
		return ""
	}
	tlv := func(id, val string) string {
		return fmt.Sprintf("%s%02d%s", id, len(val), val)
	}
	beneficiary := tlv("00", bin) + tlv("01", acc)
	merchantInfo := tlv("00", "A000000727") + tlv("01", beneficiary) + tlv("02", "QRIBFTTA")
	var b strings.Builder
	b.WriteString(tlv("00", "01"))
	b.WriteString(tlv("01", "11"))
	b.WriteString(tlv("38", merchantInfo))
	b.WriteString(tlv("53", "704"))
	if amt := strings.TrimSpace(card.Amount); amt != "" && strings.Trim(amt, "0123456789") == "" {
		b.WriteString(tlv("54", amt))
	}
	b.WriteString(tlv("58", "VN"))
	if note := strings.TrimSpace(card.Note); note != "" {
		if len(note) > 60 {
			note = note[:60]
		}
		b.WriteString(tlv("62", tlv("08", note)))
	}
	b.WriteString("6304")
	raw := b.String()
	return raw + fmt.Sprintf("%04X", crc16CCITTFalse([]byte(raw)))
}

func crc16CCITTFalse(data []byte) uint16 {
	var crc uint16 = 0xFFFF
	for _, b := range data {
		crc ^= uint16(b) << 8
		for i := 0; i < 8; i++ {
			if crc&0x8000 != 0 {
				crc = (crc << 1) ^ 0x1021
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}

func vietQRTexture(payload string, sz int) *tex {
	if payload == "" || sz <= 0 || !todoCanDraw() {
		return nil
	}
	k := key{vietQRTexType, sz, 0, payload}
	if t := textures[k]; t != nil {
		t.frame = frame
		return t
	}
	qr, err := qrcode.New(payload, qrcode.Medium)
	if err != nil {
		return nil
	}
	qr.DisableBorder = false
	src := qr.Image(sz)
	nrgba := image.NewNRGBA(src.Bounds())
	draw.Draw(nrgba, nrgba.Bounds(), src, image.Point{}, draw.Src)
	return uploadScaled(k, nrgba, sz, sz, false)
}

func drawTransferDetailModal() {
	p := theme
	m := bizModals
	card := m.trCard
	mw := min(transferDetailW, max(340, W-32))
	mh := min(transferDetailH, max(400, H-32))
	mx := (W - mw) / 2
	my := (H - mh) / 2
	m.bounds = shellRect{X: mx, Y: my, W: mw, H: mh}

	tdCurtain()
	tdShadow(mx, my, mw, mh, 6, shadowOverlay)
	tdBox(mx, my, mw, mh, 6, p.bg)
	tdStroke(mx, my, mw, mh, 6, p.border)

	hdrH := 48
	tdStr(mx+16, my+hdrH/2, pcFont16, "Thông tin tài khoản nhận tiền", p.fg, 1)
	closeR := shellRect{X: mx + mw - 38, Y: my + 10, W: 28, H: 28}
	tdIco("Close_24_Line", closeR.cx(), closeR.cy(), 18, p.sub)
	m.addHit(closeR, "tr:close", func(int, int) { closeBizModals() })
	tdFill(mx, my+hdrH-1, mw, 1, p.line)

	cy := my + hdrH + 16
	ix := mx + 18
	iw := mw - 36

	// Bank header row (logo + name + BIN)
	bankName := card.BankName
	if bankName == "" && card.BankBIN != "" {
		bankName = "Mã ngân hàng " + card.BankBIN
	}
	logoURL := ""
	if binInt, err := strconv.Atoi(strings.TrimSpace(card.BankBIN)); err == nil && binInt > 0 {
		snap, _, _ := currentTransferSnapshot()
		if b := findBankByBIN(snap.Banks, binInt); b != nil {
			logoURL = b.Logo
			if bankName == "" {
				bankName = b.ShortName
			}
		}
	}
	tdBox(ix, cy, iw, 56, 8, p.infoBg)
	drawBankLogoBox(logoURL, ix+12, cy+10, 36)
	tdStr(ix+58, cy+20, pcFontBody, tdTrim(bankName, iw-72, pcFontBody, 1), p.fg, 1)
	if card.BankBIN != "" {
		tdStr(ix+58, cy+40, pcFont12, "NAPAS BIN: "+card.BankBIN, p.sub, 0)
	}
	cy += 68

	// VietQR Preview Card
	qrPayload := buildVietQRPayload(card)
	qrSize := 156
	qrBoxR := shellRect{X: mx + (mw-qrSize-20)/2, Y: cy, W: qrSize + 20, H: qrSize + 20}
	tdBox(qrBoxR.X, qrBoxR.Y, qrBoxR.W, qrBoxR.H, 8, white)
	tdStroke(qrBoxR.X, qrBoxR.Y, qrBoxR.W, qrBoxR.H, 8, p.borderSubtle)
	if qrTex := vietQRTexture(qrPayload, qrSize); qrTex != nil {
		drawPreview(qrTex, qrBoxR.X+10, qrBoxR.Y+10, qrSize, qrSize)
	} else {
		tdIco("qrcode-icon", qrBoxR.cx(), qrBoxR.cy()-8, 44, p.accent)
		tdCenter(qrBoxR.cx(), qrBoxR.cy()+26, 11, "VietQR", p.sub, 1)
	}
	cy += qrBoxR.H + 14

	// Account Number + 1-click Copy button
	drawInfoRow := func(id, label, value, copyNotice string) {
		if value == "" {
			return
		}
		tdBox(ix, cy, iw, 46, 6, p.subtle)
		tdStr(ix+12, cy+14, 11, label, p.sub, 0)
		tdStr(ix+12, cy+32, pcFontBody, tdTrim(value, iw-92, pcFontBody, 1), p.fg, 1)
		cpR := shellRect{X: ix + iw - 74, Y: cy + 9, W: 64, H: 28}
		tdBox(cpR.X, cpR.Y, cpR.W, cpR.H, 4, p.btnTonal)
		tdCenter(cpR.cx(), cpR.cy(), pcFont12, "Sao chép", p.btnTonalFG, 1)
		m.addHit(cpR, id, func(int, int) {
			if copyText(value) {
				notice(copyNotice)
			}
		})
		cy += 54
	}
	drawInfoRow("tr:cpNum", "Số tài khoản", card.AccountNumber, "Đã sao chép số tài khoản")
	drawInfoRow("tr:cpHolder", "Chủ tài khoản", card.HolderName, "Đã sao chép tên chủ tài khoản")
	if card.Amount != "" || card.Note != "" {
		meta := strings.TrimSpace(strings.Join([]string{formatMoney(card.Amount, "₫"), card.Note}, " · "))
		tdStr(ix, cy+8, pcFont12, tdTrim(meta, iw, pcFont12, 0), p.sub, 0)
		cy += 22
	}

	// Copy all CTA + Read-only safety notice
	allR := shellRect{X: ix, Y: my + mh - 74, W: iw, H: 36}
	tdBox(allR.X, allR.Y, allR.W, allR.H, 6, p.btnPrimary)
	tdCenter(allR.cx(), allR.cy(), pcFontBody, "Sao chép toàn bộ thông tin", p.btnPrimaryFG, 1)
	m.addHit(allR, "tr:cpAll", func(int, int) {
		full := strings.TrimSpace(strings.Join([]string{bankName, card.AccountNumber, card.HolderName}, "\n"))
		if copyText(full) {
			notice("Đã sao chép thông tin nhận tiền")
		}
	})
	tdCenter(mx+mw/2, my+mh-20, 11, "Chỉ hiển thị và sao chép · Zalo không tự động thực hiện giao dịch", p.soft, 0)
}

// ============================================================================
// Biz Modal Event Routing (Contract with Wave 5A)
// ============================================================================

func bizModalClick(x, y int) bool {
	if catalogModalOpen() {
		return catalogModalClick(x, y)
	}
	if bizModals.kind == bizModalNone {
		return false
	}
	if !bizModals.bounds.contains(x, y) {
		if !bizModals.busy {
			closeBizModals()
		}
		return true
	}
	for i := len(bizModals.hits) - 1; i >= 0; i-- {
		if bizModals.hits[i].contains(x, y) {
			if bizModals.hits[i].onClick != nil {
				bizModals.hits[i].onClick(x, y)
			}
			return true
		}
	}
	return true
}

func bizModalWheel(x, y, dy int) bool {
	if catalogModalOpen() {
		return catalogModalWheel(x, y, dy)
	}
	if bizModals.kind == bizModalNone {
		return false
	}
	maxS := max(0, bizModals.contentH-bizModals.viewH)
	bizModals.scrollY = max(0, min(maxS, bizModals.scrollY-dy*32))
	return true
}

func bizModalHover(x, y int) bool {
	if catalogModalOpen() {
		return catalogModalHover(x, y)
	}
	if bizModals.kind == bizModalNone {
		return false
	}
	prev := bizModals.hoverID
	bizModals.hoverID = ""
	if bizModals.bounds.contains(x, y) {
		for i := len(bizModals.hits) - 1; i >= 0; i-- {
			if bizModals.hits[i].contains(x, y) {
				bizModals.hoverID = bizModals.hits[i].id
				break
			}
		}
	}
	return bizModals.hoverID != prev
}

func (m *bizModalHost) activeFieldPtr() (*string, bool) {
	switch m.activeFld {
	case "qmSearch":
		return &m.qmSearch, false
	case "qmKey":
		return &m.qmDraft.Keyword, false
	case "qmText":
		return &m.qmDraft.Text, true
	case "arContent":
		return &m.arDraft.Content, true
	case "arStart":
		return &m.arStartStr, false
	case "arEnd":
		return &m.arEndStr, false
	case "bkSearch":
		return &m.bkBankSearch, false
	case "bkNum":
		return &m.bkEditing.BankNumber, false
	case "bkHolder":
		return &m.bkEditing.HolderName, false
	default:
		return nil, false
	}
}

func bizModalKey(code int, mods uint16) bool {
	if catalogModalOpen() {
		return catalogModalKey(code, mods)
	}
	if bizModals.kind == bizModalNone {
		return false
	}
	m := bizModals
	ctrl := mods&0x00C0 != 0
	if code == 27 { // Esc
		if m.preedit != "" {
			m.preedit = ""
			return true
		}
		if m.kind == bizModalBankManager && m.bkBankDrop {
			m.bkBankDrop = false
			return true
		}
		if m.kind == bizModalBankManager && m.bkPage != "list" {
			m.bkPage = "list"
			return true
		}
		if m.kind == bizModalQuickMsgEdit {
			openQuickMsgManagerModal()
			return true
		}
		if m.kind == bizModalAutoReplyEdit {
			openAutoReplyManagerModal()
			return true
		}
		if !m.busy {
			closeBizModals()
		}
		return true
	}
	dst, multiline := m.activeFieldPtr()
	if dst == nil {
		return true
	}
	if code == 13 && multiline && !ctrl {
		*dst += "\n"
		return true
	}
	if code == 8 { // Backspace
		m.preedit = ""
		*dst = popLastRune(*dst)
		return true
	}
	if ctrl && (code == 'v' || code == 'V') {
		v := clipboard()
		if !multiline {
			v = sanitizeSingleLine(v)
		}
		if m.activeFld == "bkHolder" {
			v = strings.ToUpper(v)
		}
		*dst += v
		return true
	}
	return true
}

func bizModalTextInput(text string) bool {
	if catalogModalOpen() {
		return catalogModalTextInput(text)
	}
	if bizModals.kind == bizModalNone || text == "" {
		return false
	}
	m := bizModals
	dst, multiline := m.activeFieldPtr()
	if dst == nil {
		return true
	}
	m.preedit = ""
	if !multiline {
		text = sanitizeSingleLine(text)
	}
	switch m.activeFld {
	case "bkNum":
		if len(*dst)+len(text) > bankNumberMaxLen {
			return true
		}
	case "bkHolder":
		text = strings.ToUpper(text)
		if utf8.RuneCountInString(*dst)+utf8.RuneCountInString(text) > bankHolderMaxLen {
			return true
		}
	case "arStart", "arEnd":
		if len(*dst)+len(text) > 5 {
			return true
		}
	}
	*dst += text
	return true
}

func bizModalSetComposition(text string) bool {
	if catalogModalOpen() {
		return catalogModalSetComposition(text)
	}
	if bizModals.kind == bizModalNone {
		return false
	}
	if dst, _ := bizModals.activeFieldPtr(); dst == nil {
		return false
	}
	return setPlainComposition(&bizModals.preedit, text)
}

func bizModalActiveTextRect() (rect, bool) {
	if catalogModalOpen() {
		return catalogModalActiveTextRect()
	}
	if bizModals.kind == bizModalNone || bizModals.activeFld == "" {
		return rect{}, false
	}
	if r, ok := bizModals.fieldRects[bizModals.activeFld]; ok && r.W > 0 {
		return rr(r.X+10, r.Y+8, max(2, r.W-20), 20), true
	}
	return rect{}, false
}
