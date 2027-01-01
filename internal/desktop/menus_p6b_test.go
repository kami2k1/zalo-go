package desktop

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func saveMenusP6BState(t *testing.T) {
	t.Helper()
	saveMenusTestState(t)
	oldNavPop := navPopover
	oldExit := exitRequested
	oldSearchInChat := searchInChat
	oldFindText := findText
	oldQuery := query
	oldTimelineSel := timelineTextSel
	oldSettingsOpen := settingsUI.open
	oldSettingsSub := settingsUI.subpage
	oldSettingsLang := settingsUI.prefs.Language
	oldSignOutOpen := signOutUI.open
	oldSetClip := api.SetClipboardText
	oldGetClip := api.GetClipboardText
	oldFree := api.Free
	oldCopyImg := copyImageToClipboardFn
	oldReveal := revealFileStartFn
	clearFileTransfers()
	resetStarredMessagesCache()
	navPopover = ""
	exitRequested = false
	searchInChat = false
	findText = ""
	query = ""
	timelineTextSel = timelineTextSelection{}
	closeSettingsModal()
	closeShortcutsModal()
	signOutUI.open = false
	t.Cleanup(func() {
		closeMenu()
		closeSettingsModal()
		closeShortcutsModal()
		signOutUI.open = oldSignOutOpen
		settingsUI.open = oldSettingsOpen
		settingsUI.subpage = oldSettingsSub
		settingsUI.prefs.Language = oldSettingsLang
		navPopover = oldNavPop
		exitRequested = oldExit
		searchInChat = oldSearchInChat
		findText = oldFindText
		query = oldQuery
		timelineTextSel = oldTimelineSel
		api.SetClipboardText = oldSetClip
		api.GetClipboardText = oldGetClip
		api.Free = oldFree
		copyImageToClipboardFn = oldCopyImg
		revealFileStartFn = oldReveal
		clearFileTransfers()
		resetStarredMessagesCache()
	})
}

func TestP6BDisabledItemsGuardedEverywhere(t *testing.T) {
	saveMenusP6BState(t)
	W, H = 1200, 800

	var fired []string
	var b menuBuilder
	b.addSubtitle("Nhóm tiêu đề")
	b.addDisabled("Copy_24_Line", "Mục bị khóa đầu", func() { fired = append(fired, "disabled0") })
	b.add("Copy_24_Line", "Mục hợp lệ 1", func() { fired = append(fired, "ok1") })
	b.addDisabled("Trash_24_Line", "Mục bị khóa giữa", func() { fired = append(fired, "disabledMid") })
	b.add("Share_24_Line", "Mục hợp lệ 2", func() { fired = append(fired, "ok2") })
	b.addDisabled("Info_24_Line", "Mục bị khóa cuối", func() { fired = append(fired, "disabledEnd") })
	popupStyled(200, 200, b.items)

	// 1. Hover over subtitle & disabled items must never arm activeItem; menuHit returns -1.
	for _, idx := range []int{0, 1, 3, 5} {
		ry, ok := menuRowY(idx)
		if !ok {
			t.Fatalf("row %d not visible", idx)
		}
		if hit := menuHit(menuX+30, ry+10); hit != -1 {
			t.Fatalf("menuHit on disabled/subtitle row %d = %d, want -1", idx, hit)
		}
		menuHoverMotion(menuX+30, ry+10)
		if activeItem != -1 {
			t.Fatalf("hover on disabled/subtitle row %d set activeItem=%d, want -1", idx, activeItem)
		}
		// Clicking disabled/subtitle row must NOT invoke action and must NOT close menu.
		if !overlayClick(menuX+30, ry+10) {
			t.Fatalf("overlayClick on row %d returned false", idx)
		}
		if len(menuItems) == 0 {
			t.Fatalf("clicking disabled/subtitle row %d closed the menu", idx)
		}
		if len(fired) != 0 {
			t.Fatalf("clicking disabled/subtitle row %d fired %v", idx, fired)
		}
	}

	// 2. Keyboard navigation (Home/End/Down/Up/PgDn/PgUp) skips disabled & subtitle rows.
	menuKeyHandle(keyHome, false, false, false)
	if activeItem != 2 {
		t.Fatalf("Home landed on %d, want 2 (first enabled)", activeItem)
	}
	menuKeyHandle(keyDownArrow, false, false, false)
	if activeItem != 4 {
		t.Fatalf("Down skipped disabled? activeItem=%d, want 4", activeItem)
	}
	menuKeyHandle(keyDownArrow, false, false, false)
	if activeItem != 2 {
		t.Fatalf("Down wrap skipped disabled? activeItem=%d, want 2", activeItem)
	}
	menuKeyHandle(keyUpArrow, false, false, false)
	if activeItem != 4 {
		t.Fatalf("Up wrap skipped disabled? activeItem=%d, want 4", activeItem)
	}
	menuKeyHandle(keyEnd, false, false, false)
	if activeItem != 4 {
		t.Fatalf("End landed on %d, want 4 (last enabled)", activeItem)
	}
	menuKeyHandle(1073741899, false, false, false) // PgUp
	if activeItem != 2 {
		t.Fatalf("PgUp landed on %d, want 2", activeItem)
	}
	menuKeyHandle(1073741902, false, false, false) // PgDn
	if activeItem != 4 {
		t.Fatalf("PgDn landed on %d, want 4", activeItem)
	}

	// 3. Forced activeItem on disabled row: Enter and Space must NOT fire or close.
	activeItem = 3
	menuKeyHandle(13, false, false, false)
	menuKeyHandle(32, false, false, false)
	if len(fired) != 0 || len(menuItems) == 0 {
		t.Fatalf("Enter/Space on disabled row executed or closed: fired=%v items=%d", fired, len(menuItems))
	}

	// 4. Hover valid item then leave window (-1,-1) resets activeItem = -1.
	y2, _ := menuRowY(2)
	if !menuHoverMotion(menuX+30, y2+10) || activeItem != 2 {
		t.Fatalf("hover on enabled row 2 failed: activeItem=%d", activeItem)
	}
	if !menuHoverMotion(-1, -1) || activeItem != -1 {
		t.Fatalf("window leave did not reset activeItem to -1: activeItem=%d", activeItem)
	}

	// 5. Space activates enabled item cleanly.
	activeItem = 4
	menuKeyHandle(32, false, false, false)
	if !slices.Equal(fired, []string{"ok2"}) || len(menuItems) != 0 {
		t.Fatalf("Space on enabled row 4 failed: fired=%v items=%d", fired, len(menuItems))
	}
}

func TestP6BTwoLevelCascadingGearMenuHoverAndKeyboard(t *testing.T) {
	saveMenusP6BState(t)
	W, H = 1280, 820

	settingsMenu()
	if !settingsMenuOpen() || navPopover != "settings" {
		t.Fatalf("settingsMenu did not set active gear state: open=%v pop=%q", settingsMenuOpen(), navPopover)
	}
	wantTop := []string{"Thông tin tài khoản", "Cài đặt", "Dữ liệu", "Ngôn ngữ", "Hỗ trợ", "Đăng xuất", "Thoát"}
	if !slices.Equal(menusLabels(), wantTop) {
		t.Fatalf("Gear top items=%v want %v", menusLabels(), wantTop)
	}
	// Verify iconless red Đăng xuất & iconless Thoát
	if menuItems[5].icon != "" || !menuMeta[5].danger || !menuMeta[5].sepBefore {
		t.Fatalf("Đăng xuất must be iconless danger with sepBefore: item=%+v meta=%+v", menuItems[5], menuMeta[5])
	}
	if menuItems[6].icon != "" || menuMeta[6].danger {
		t.Fatalf("Thoát must be iconless normal: item=%+v meta=%+v", menuItems[6], menuMeta[6])
	}

	// Hover "Dữ liệu" (index 2) -> opens Level 1 submenu
	yData, ok := menuRowY(2)
	if !ok {
		t.Fatal("Dữ liệu row not visible")
	}
	if !menuHoverMotion(menuX+40, yData+10) {
		t.Fatal("hovering Dữ liệu did not dirty state")
	}
	if len(menuSubStack) != 1 {
		t.Fatalf("expected 1 submenu level after hovering Dữ liệu, got %d", len(menuSubStack))
	}
	l1 := menuSubStack[0]
	var l1Labels []string
	for _, it := range l1.items {
		l1Labels = append(l1Labels, it.label)
	}
	wantL1 := []string{"Đồng bộ và sao lưu", "Quản lý dữ liệu", "Khác"}
	if !slices.Equal(l1Labels, wantL1) {
		t.Fatalf("Dữ liệu submenu=%v want %v", l1Labels, wantL1)
	}
	if !l1.meta[2].sepBefore || !l1.meta[2].hasSubmenu {
		t.Fatalf("Khác must have sepBefore & hasSubmenu: %+v", l1.meta[2])
	}

	// Clicking SUBMENU parent "Dữ liệu" must keep menu + submenu open (P6B-14)
	overlayClick(menuX+40, yData+10)
	if len(menuItems) == 0 || len(menuSubStack) != 1 {
		t.Fatalf("clicking SUBMENU parent closed menu: items=%d subs=%d", len(menuItems), len(menuSubStack))
	}

	// Hover "Khác" (index 2 in Level 1) -> opens Level 2 submenu (Xuất dữ liệu, Nhập dữ liệu)
	yOther, _, okOther := levelRowRect(l1, 2)
	if !okOther {
		t.Fatal("Khác row not visible in Level 1")
	}
	if !menuHoverMotion(l1.x+40, yOther+10) {
		t.Fatal("hovering Khác did not open Level 2")
	}
	if len(menuSubStack) != 2 {
		t.Fatalf("expected 2 cascading submenu levels (Dữ liệu -> Khác), got %d", len(menuSubStack))
	}
	l2 := menuSubStack[1]
	var l2Labels []string
	for _, it := range l2.items {
		l2Labels = append(l2Labels, it.label)
	}
	if !slices.Equal(l2Labels, []string{"Xuất dữ liệu", "Nhập dữ liệu"}) {
		t.Fatalf("Khác Level-2 submenu=%v want [Xuất dữ liệu, Nhập dữ liệu]", l2Labels)
	}

	// ArrowLeft / Esc unwinds one submenu level at a time before closing root
	menuKeyHandle(keyLeft, false, false, false)
	if len(menuSubStack) != 1 || len(menuItems) == 0 {
		t.Fatalf("ArrowLeft should close Level 2 only: subs=%d items=%d", len(menuSubStack), len(menuItems))
	}
	menuKeyHandle(27, false, false, false)
	if len(menuSubStack) != 0 || len(menuItems) == 0 {
		t.Fatalf("Esc on Level 1 should close Level 1 only: subs=%d items=%d", len(menuSubStack), len(menuItems))
	}
	menuKeyHandle(27, false, false, false)
	if len(menuItems) != 0 || navPopover != "" {
		t.Fatalf("Esc on root should close Gear menu and clear navPopover: items=%d pop=%q", len(menuItems), navPopover)
	}

	// Keyboard traversal: Gear -> Dữ liệu -> ArrowRight -> Khác -> Enter -> Xuất dữ liệu
	settingsMenu()
	menuKeyHandle(keyDownArrow, false, false, false) // 0: Thông tin tài khoản
	menuKeyHandle(keyDownArrow, false, false, false) // 1: Cài đặt
	menuKeyHandle(keyDownArrow, false, false, false) // 2: Dữ liệu
	menuKeyHandle(keyRight, false, false, false)     // open Level 1
	if len(menuSubStack) != 1 || menuSubStack[0].active != 0 {
		t.Fatalf("ArrowRight on Dữ liệu failed: subs=%d", len(menuSubStack))
	}
	menuKeyHandle(keyEnd, false, false, false) // Khác
	menuKeyHandle(13, false, false, false)     // Enter on SUBMENU parent opens Level 2!
	if len(menuSubStack) != 2 || menuSubStack[1].active != 0 {
		t.Fatalf("Enter on Khác should open Level 2: subs=%d", len(menuSubStack))
	}
	menuKeyHandle(13, false, false, false) // Enter on Xuất dữ liệu
	if !settingsModalOpen() || settingsUI.tab != settingsTabStorage {
		t.Fatalf("Xuất dữ liệu did not open Settings Storage tab: open=%v tab=%d", settingsModalOpen(), settingsUI.tab)
	}
	closeSettingsModal()

	// Verify Ngôn ngữ & Hỗ trợ submenus + Phím tắt + Đăng xuất + Thoát
	settingsMenu()
	yLang, _ := menuRowY(3)
	menuHoverMotion(menuX+40, yLang+10)
	if len(menuSubStack) != 1 || len(menuSubStack[0].items) != 2 || menuSubStack[0].items[0].label != "Tiếng Việt" || menuSubStack[0].items[1].label != "English" {
		t.Fatalf("Ngôn ngữ submenu mismatch: %+v", menuSubStack)
	}
	yHelp, _ := menuRowY(4)
	menuHoverMotion(menuX+40, yHelp+10)
	if len(menuSubStack) != 1 {
		t.Fatal("Hỗ trợ submenu did not open")
	}
	var helpLabels []string
	for _, it := range menuSubStack[0].items {
		helpLabels = append(helpLabels, it.label)
	}
	if !slices.Equal(helpLabels, []string{"Thông tin phiên bản", "Liên hệ", "Gửi file log", "Phím tắt"}) {
		t.Fatalf("Hỗ trợ submenu=%v", helpLabels)
	}
	// Click Phím tắt -> opens shortcuts modal
	yShort, _, _ := levelRowRect(menuSubStack[0], 3)
	overlayClick(menuSubStack[0].x+30, yShort+10)
	if !shortcutsModalOpen() {
		t.Fatal("clicking Phím tắt did not open shortcuts modal")
	}
	closeShortcutsModal()

	// Click iconless red Đăng xuất -> opens confirmSignOutModal
	settingsMenu()
	yOut, _ := menuRowY(5)
	overlayClick(menuX+30, yOut+10)
	if !signOutUI.open {
		t.Fatal("Đăng xuất did not open confirmSignOutModal")
	}
	signOutUI.open = false

	// Quit must leave authentication and the unread archive intact.
	desktop := resetDesktopTestState(t)
	host := &mockWindowHost{}
	desktop.window = host
	settingsMenu()
	yQuit, _ := menuRowY(6)
	overlayClick(menuX+30, yQuit+10)
	if exitRequested || !desktop.quitting || host.quitCalls != 1 {
		t.Fatal("Thoát must close the host once without signing out")
	}
}

func TestP6BViewportFlipGeometryScrollStabilityAndPrimitives(t *testing.T) {
	saveMenusP6BState(t)
	W, H = 900, 600

	// 1. Horizontal + Vertical viewport flip in positionPopup (P-01)
	var b menuBuilder
	b.add("Copy_24_Line", "Mục thứ nhất", func() {})
	b.add("Share_24_Line", "Mục thứ hai", func() {})
	b.addSubmenuLazy("More_24_Line", "Mục có menu con", nil, func() []styledMenuEntry {
		var s1 menuBuilder
		s1.add("", "Con cấp 1 A", func() {})
		s1.addSubmenuLazy("", "Con cấp 1 B", nil, func() []styledMenuEntry {
			var s2 menuBuilder
			s2.add("", "Con cấp 2", func() {})
			return s2.items
		})
		return s1.items
	})
	rightClickX, rightClickY := W-16, H-16
	popupStyled(rightClickX, rightClickY, b.items)
	w := currentMenuWidth()
	if w != currentMenuW() {
		t.Fatalf("currentMenuWidth()=%d != currentMenuW()=%d", w, currentMenuW())
	}
	if menuX != rightClickX-w {
		t.Fatalf("horizontal flip failed: menuX=%d want %d (clickX=%d w=%d)", menuX, rightClickX-w, rightClickX, w)
	}
	h := menuHeightFor(0)
	if menuY != rightClickY-h {
		t.Fatalf("vertical flip failed: menuY=%d want %d (clickY=%d h=%d)", menuY, rightClickY-h, rightClickY, h)
	}

	// 40px vertical pitch check (36px row + 4px gap)
	y0, _ := menuRowY(0)
	y1, _ := menuRowY(1)
	if y1-y0 != menuPitch || menuPitch != 40 {
		t.Fatalf("vertical pitch = %d, want 40", y1-y0)
	}

	// AM4K submenu flip left & up when parent is at right/bottom edge
	ySub, _ := menuRowY(2)
	menuHoverMotion(menuX+20, ySub+10)
	if len(menuSubStack) != 1 {
		t.Fatalf("submenu did not open near viewport edge: subs=%d", len(menuSubStack))
	}
	sub1 := menuSubStack[0]
	if sub1.x+sub1.w > menuX {
		t.Fatalf("AM4K left flip failed: sub1=[%d..%d] parentX=%d W=%d", sub1.x, sub1.x+sub1.w, menuX, W)
	}
	if sub1.y < titleH+4 || sub1.y+levelBoxHeight(sub1) > H-6 {
		t.Fatalf("AM4K vertical clamp failed: sub1.y=%d h=%d H=%d", sub1.y, levelBoxHeight(sub1), H)
	}

	// 2. Scroll height stability across separators (P-02) + full-list hasIcon scan (P-03) + outside wheel block (P-09)
	H = 300
	var longB menuBuilder
	for i := range 16 {
		if i == 3 || i == 7 || i == 11 {
			longB.sep()
		}
		icon := ""
		if i == 0 {
			icon = "Copy_24_Line" // only row 0 has an icon!
		}
		longB.add(icon, "Mục cuộn "+strconv.Itoa(i), func() {})
	}
	popupStyled(120, 80, longB.items)
	baseH := menuHeightFor(menuStart)
	baseY := menuY

	// Outside wheel scroll must NOT move menuStart (blocks background bleed)
	if !menuWheelScroll(menuX+currentMenuW()+120, menuY+20, -1) {
		t.Fatal("outside menuWheelScroll must return true to block background bleed")
	}
	if menuStart != 0 {
		t.Fatalf("outside wheel unexpectedly scrolled menu: menuStart=%d", menuStart)
	}

	// Inside wheel scroll past separators must keep box height & menuY 100% stable (0px jitter)
	for range 5 {
		menuWheelScroll(menuX+20, menuY+20, -1)
		if curH := menuHeightFor(menuStart); curH != baseH {
			t.Fatalf("scroll height jitter: got %d want stable %d (menuStart=%d)", curH, baseH, menuStart)
		}
		if menuY != baseY {
			t.Fatalf("menuY shifted during scroll: got %d want %d", menuY, baseY)
		}
	}
	if menuStart == 0 {
		t.Fatal("inside wheel did not scroll long menu")
	}
	// Even with row 0 scrolled offscreen, full-list hasIcon must remain true!
	if vm := levelVisualMetrics(menuItems, menuMeta); !vm.hasIcon {
		t.Fatal("full-list hasIcon scan failed when row 0 scrolled out of view")
	}

	// 3. Verify SUBTITLE / radio / multi / dockTop / dockBot layout primitives
	H = 320
	var pB menuBuilder
	pB.addDockTop("", "Tiêu đề cố định trên", menuItemStyle{kind: menuItemSubtitle, disabled: true}, nil)
	pB.addRadio("Tất cả", true, true, func() {})
	pB.addRadio("Chưa đọc", false, true, func() {})
	pB.sep()
	for i := range 8 {
		pB.addMulti("Tag_24_Filled", "Thẻ "+strconv.Itoa(i), 0x0068ff, i%2 == 0, true, func() {})
	}
	pB.addDockBot("", "Quản lý thẻ phân loại", menuItemStyle{}, func() {})
	popupStyled(100, 60, pB.items)
	rows, scrollable, _, _ := layoutLevelRows(rootMenuLevel())
	if !scrollable {
		t.Fatal("expected dockTop/dockBot list to scroll middle section at H=320")
	}
	if rows[0].idx != 0 || !rows[0].docked {
		t.Fatalf("dockTop row not pinned first: %+v", rows[0])
	}
	lastRow := rows[len(rows)-1]
	if lastRow.idx != len(menuItems)-1 || !lastRow.docked {
		t.Fatalf("dockBot row not pinned last: %+v", lastRow)
	}
}

func TestP6BSlimIconlessThreadMenuAndCascadingSubmenus(t *testing.T) {
	saveMenusP6BState(t)
	W, H = 1280, 820
	c := newMenusMockClient(t, func(r *http.Request) (*http.Response, error) {
		return menusJSONResp(r, `{"error_code":0,"data":{}}`), nil
	})
	online = &network{c: c, hidden: knownHiddenState(), requests: make(chan operation, 8), ctx: context.Background(), wg: &sync.WaitGroup{}}
	local = nil
	live = true

	groups = &groupView{
		rows: []inbox.Row{
			{ID: "u200", Direct: true, Friend: true, Name: "Minh Thư"},
			{ID: "100", Name: "Nhóm Sản Phẩm"},
			{ID: "u999000", Direct: true, Name: "Cloud của tôi"},
		},
		order: []int{0, 1, 2},
	}
	applyAccountLabels([]model.Label{
		{ID: 1, Text: "Khách hàng", Color: "#d91b1b", Conversations: []string{"200"}},
		{ID: 2, Text: "Công việc", Color: "#0068ff"},
	})
	people = []thread{{name: "Minh Thư"}, {name: "Nhóm Sản Phẩm"}, {name: "Cloud của tôi"}}

	threadMenu(0, 220, 200)
	// Every top-level row must be iconless
	for _, it := range menuItems {
		if it.icon != "" {
			t.Fatalf("threadMenu row %q must be iconless, got %q", it.label, it.icon)
		}
	}
	// Right-panel bloat rows must be removed
	for _, bloat := range []string{"Xem thành viên", "Thêm thành viên", "Đổi tên nhóm", "Tin nhắn tự xóa", "Chặn chia sẻ", "Tìm tin nhắn", "Quản lý nhóm", "Sao chép tên", "Quyền riêng tư", "Dữ liệu trò chuyện", "Đồng bộ tin nhắn"} {
		if menusHasLabel(bloat) {
			t.Fatalf("bloated Right-Panel item %q leaked into threadMenu", bloat)
		}
	}
	// Required upstream rows present
	for _, want := range []string{"Xem thông tin", "Ghim hội thoại", "Phân loại", "Đánh dấu chưa đọc", "Tắt thông báo", "Ẩn trò chuyện", "Xóa hội thoại", "Chặn người này", "Xóa bạn", "Báo xấu"} {
		if !menusHasLabel(want) {
			t.Fatalf("threadMenu missing %q; got %v", want, menusLabels())
		}
	}
	if st, ok := menusFindStyle("Xóa bạn"); !ok || !st.danger {
		t.Fatalf("Xóa bạn must be danger: %+v", st)
	}
	if st, ok := menusFindStyle("Xóa hội thoại"); !ok || !st.danger {
		t.Fatalf("Xóa hội thoại must be danger: %+v", st)
	}

	// Hover "Phân loại" -> Level 1 opens with colored Tag_24_Filled + Check_24_Line + sticky Quản lý thẻ phân loại
	labelIdx := slices.Index(menusLabels(), "Phân loại")
	yLabel, _ := menuRowY(labelIdx)
	menuHoverMotion(menuX+30, yLabel+10)
	if len(menuSubStack) != 1 {
		t.Fatalf("hovering Phân loại did not open submenu: subs=%d", len(menuSubStack))
	}
	lSub := menuSubStack[0]
	if len(lSub.items) != 3 {
		t.Fatalf("expected 2 labels + sticky footer in Phân loại submenu, got %d (%+v)", len(lSub.items), lSub.items)
	}
	if lSub.items[0].icon != "Tag_24_Filled" || lSub.meta[0].iconColor == 0 || !lSub.meta[0].checked {
		t.Fatalf("assigned label 0 must have colored Tag_24_Filled + checked: item=%+v meta=%+v", lSub.items[0], lSub.meta[0])
	}
	if lSub.items[2].label != "Quản lý thẻ phân loại" || !lSub.meta[2].dockBot {
		t.Fatalf("Phân loại footer must be sticky dockBot Quản lý thẻ phân loại: item=%+v meta=%+v", lSub.items[2], lSub.meta[2])
	}

	// Hover "Tắt thông báo" -> Level 1 opens with exact 4 iconless upstream rows
	muteIdx := slices.Index(menusLabels(), "Tắt thông báo")
	yMute, _ := menuRowY(muteIdx)
	menuHoverMotion(menuX+30, yMute+10)
	if len(menuSubStack) != 1 {
		t.Fatalf("hovering Tắt thông báo did not open submenu: subs=%d", len(menuSubStack))
	}
	var muteLabels []string
	for _, it := range menuSubStack[0].items {
		if it.icon != "" {
			t.Fatalf("mute submenu row %q must be iconless, got %q", it.label, it.icon)
		}
		muteLabels = append(muteLabels, it.label)
	}
	wantMute := []string{"Trong 1 giờ", "Trong 4 giờ", "Cho đến 8:00 AM", "Cho đến khi được mở lại"}
	if !slices.Equal(muteLabels, wantMute) {
		t.Fatalf("Tắt thông báo submenu=%v want %v", muteLabels, wantMute)
	}

	// Direct muteMenu(0, ...) uses same menuBuilder + iconless labels
	muteMenu(0, 220, 200)
	if !slices.Equal(menusLabels(), wantMute) {
		t.Fatalf("muteMenu labels=%v want %v", menusLabels(), wantMute)
	}
}

func TestP6BUpstreamMessageMenuAndPendingMenu(t *testing.T) {
	saveMenusP6BState(t)
	W, H = 1280, 820
	now := time.Now().UnixMilli()
	c := newMenusMockClient(t, func(r *http.Request) (*http.Response, error) {
		return menusJSONResp(r, `{"error_code":0,"data":{}}`), nil
	})
	online = &network{c: c, hidden: knownHiddenState(), requests: make(chan operation, 8), ctx: context.Background(), wg: &sync.WaitGroup{}}
	local = nil
	live = true

	groups = &groupView{
		rows: []inbox.Row{
			{ID: "100", Name: "Nhóm Kỹ Thuật"},
		},
		order: []int{0},
	}
	people = []thread{{name: "Nhóm Kỹ Thuật"}}
	selected = 0

	// 1. Text message with partial selection + link + email + phone
	txtMsg := inbox.Message{
		ID: "701", ClientID: "c701", UID: "777", Self: true, Plain: true, At: now - 1000,
		Text: "Liên hệ dev@example.com hoặc 0909123456 tại https://zalo.me",
	}
	groups.page = []inbox.Message{txtMsg}
	timelineTextSel = timelineTextSelection{
		msgKey: messageStateKey(txtMsg),
		msg:    txtMsg,
		anchor: 0,
		focus:  12,
	}
	messageMenu(txtMsg, 500, 300)
	for _, want := range []string{"Trả lời", "Trích dẫn", "Chia sẻ", "Copy nội dung đã chọn", "Dịch", "Ghim tin nhắn", "Đánh dấu tin nhắn", "Chọn nhiều tin nhắn", "Xem chi tiết", "Tùy chọn khác", "Thu hồi", "Xóa chỉ ở phía tôi"} {
		if !menusHasLabel(want) {
			t.Fatalf("upstream text messageMenu missing %q; got %v", want, menusLabels())
		}
	}
	for _, extra := range []string{"Copy tin nhắn", "Copy link", "Copy email", "Copy số 0909123456"} {
		if menusHasLabel(extra) {
			t.Errorf("plain selection showed an unrelated command %q", extra)
		}
	}
	// Verify icons on promoted items
	for lbl, wantIcon := range map[string]string{
		"Trích dẫn":         "PartialQuote_24_Line",
		"Chia sẻ":           "Share_24_Line",
		"Dịch":              "Translate_24_Line",
		"Đánh dấu tin nhắn": "Star_24_Line",
		"Xem chi tiết":      "Info_24_Line",
	} {
		idx := slices.Index(menusLabels(), lbl)
		if idx < 0 || menuItems[idx].icon != wantIcon {
			t.Fatalf("item %q icon=%q want %q", lbl, menuItems[idx].icon, wantIcon)
		}
	}

	// Click "Đánh dấu tin nhắn" -> toggles starred state, re-open shows "Bỏ đánh dấu tin nhắn"
	starIdx := slices.Index(menusLabels(), "Đánh dấu tin nhắn")
	menuItems[starIdx].action()
	if !isMessageStarred("100", "701") {
		t.Fatal("Đánh dấu tin nhắn did not star message")
	}
	messageMenu(txtMsg, 500, 300)
	if !menusHasLabel("Bỏ đánh dấu tin nhắn") {
		t.Fatalf("starred message should show Bỏ đánh dấu tin nhắn; got %v", menusLabels())
	}

	// 2. Photo message: Copy hình ảnh, Chỉnh sửa ảnh, and Tùy chọn khác hover submenu across media!
	photoMsg := makeTypedInboxMsg("702", "c702", "888", false, now-1000, model.MsgTypePhoto, "[Hình ảnh]", map[string]any{
		"href": "https://cdn.zadn.vn/photo.jpg", "thumb": "https://cdn.zadn.vn/photo_t.jpg",
	})
	groups.page = []inbox.Message{photoMsg}
	copiedImg := false
	copyImageToClipboardFn = func(m inbox.Message) bool { copiedImg = (m.ID == "702"); return true }
	messageMenu(photoMsg, 500, 300)
	for _, want := range []string{"Chia sẻ", "Copy hình ảnh", "Lưu về máy", "Chỉnh sửa ảnh", "Tùy chọn khác"} {
		if !menusHasLabel(want) {
			t.Fatalf("photo messageMenu missing %q; got %v", want, menusLabels())
		}
	}
	copyIdx := slices.Index(menusLabels(), "Copy hình ảnh")
	menuItems[copyIdx].action()
	if !copiedImg {
		t.Fatal("Copy hình ảnh did not invoke copy image action")
	}

	// Hover Tùy chọn khác on photo message -> Level 1 opens with Giao việc / Lưu vào Cloud của tôi / Tạo nhắc hẹn
	messageMenu(photoMsg, 500, 300)
	moreIdx := slices.Index(menusLabels(), "Tùy chọn khác")
	yMore, _ := menuRowY(moreIdx)
	menuHoverMotion(menuX+30, yMore+10)
	if len(menuSubStack) != 1 {
		t.Fatalf("Tùy chọn khác submenu did not open on photo message: subs=%d", len(menuSubStack))
	}
	var moreLabels []string
	for _, it := range menuSubStack[0].items {
		moreLabels = append(moreLabels, it.label)
	}
	if !slices.Equal(moreLabels, []string{"Giao việc", "Lưu vào Cloud của tôi", "Tạo nhắc hẹn"}) {
		t.Fatalf("Tùy chọn khác submenu=%v", moreLabels)
	}
	// Click direct "Lưu vào Cloud của tôi" -> submits direct forward op to Cloud của tôi (u999000)
	yCloud, _, _ := levelRowRect(menuSubStack[0], 1)
	overlayClick(menuSubStack[0].x+30, yCloud+10)
	select {
	case op := <-online.requests:
		if op.action != "forward" || op.id != "u999000" {
			t.Fatalf("Lưu vào Cloud của tôi queued %+v, want forward to u999000", op)
		}
	default:
		t.Fatal("Lưu vào Cloud của tôi did not queue direct forward operation")
	}

	// 3. Downloaded File message -> Hiển thị trong thư mục invokes revealInFileManager
	tmpFile := filepath.Join(t.TempDir(), "report.pdf")
	if err := os.WriteFile(tmpFile, []byte("pdf"), 0600); err != nil {
		t.Fatal(err)
	}
	fileMsg := makeTypedInboxMsg("703", "c703", "888", false, now-1000, model.MsgTypeFile, "[Tệp]", map[string]any{
		"href": "https://cdn.zadn.vn/report.pdf", "title": "report.pdf",
	})
	setFileTransfer(messageStateKey(fileMsg), &fileTransferState{status: fileTransferDone, localPath: tmpFile})
	var revealedExe string
	var revealedArgs []string
	revealFileStartFn = func(exe string, args ...string) error {
		revealedExe, revealedArgs = exe, args
		return nil
	}
	messageMenu(fileMsg, 500, 300)
	if !menusHasLabel("Hiển thị trong thư mục") {
		t.Fatalf("downloaded file messageMenu missing Hiển thị trong thư mục; got %v", menusLabels())
	}
	revIdx := slices.Index(menusLabels(), "Hiển thị trong thư mục")
	if menuItems[revIdx].icon != "Folder_24_Line" {
		t.Fatalf("Hiển thị trong thư mục icon=%q want Folder_24_Line", menuItems[revIdx].icon)
	}
	menuItems[revIdx].action()
	if revealedExe == "" || len(revealedArgs) == 0 {
		t.Fatal("Hiển thị trong thư mục did not invoke revealInFileManager")
	}

	// 4. Failed pendingMenu uses menuBuilder: Retry_24_Line "Gửi lại" & danger Trash_24_Line "Xóa"
	op := operation{action: "send", id: "100", text: "Tin lỗi"}
	if !online.submit(op) {
		t.Fatal("submit failed")
	}
	q := <-online.requests
	online.finishPending(result{op: q, err: zalo.ErrGroupChatLocked})
	online.pendingMenu(q.localID, 200, 200)
	if len(menuItems) != 3 {
		t.Fatalf("pendingMenu len=%d want 3", len(menuItems))
	}
	if menuItems[0].icon != "Retry_24_Line" || menuItems[0].label != "Gửi lại" {
		t.Fatalf("pendingMenu[0]=%+v want Retry_24_Line Gửi lại", menuItems[0])
	}
	if menuItems[1].icon != "Trash_24_Line" || menuItems[1].label != "Xóa" || !menuMeta[1].danger {
		t.Fatalf("pendingMenu[1]=%+v meta=%+v want danger Trash_24_Line Xóa", menuItems[1], menuMeta[1])
	}
}

func TestP6BTextInputAndFilterLabelContextMenus(t *testing.T) {
	saveMenusP6BState(t)
	W, H = 1280, 820

	// 1. Uniform iconless openTextInputContextMenu with disabled states
	var cutCalled, copyCalled, pasteCalled, selAllCalled bool
	openTextInputContextMenu(
		"test", 300, 300,
		false, true, false, false,
		func() { cutCalled = true },
		func() { copyCalled = true },
		func() { pasteCalled = true },
		func() { selAllCalled = true },
	)
	wantInput := []string{"Cắt", "Sao chép", "Dán", "Chọn tất cả"}
	if !slices.Equal(menusLabels(), wantInput) {
		t.Fatalf("input menu=%v want %v", menusLabels(), wantInput)
	}
	for _, it := range menuItems {
		if it.icon != "" {
			t.Fatalf("input menu item %q must be iconless, got %q", it.label, it.icon)
		}
	}
	if !menuMeta[0].disabled || !menuMeta[1].disabled || !menuMeta[2].disabled || menuMeta[3].disabled {
		t.Fatalf("unexpected disabled flags: %+v", menuMeta)
	}
	// Clicking disabled Cắt does nothing and keeps menu open
	y0, _ := menuRowY(0)
	overlayClick(menuX+20, y0+10)
	if cutCalled || copyCalled || pasteCalled || len(menuItems) == 0 {
		t.Fatalf("disabled input menu item executed or closed: cut=%v items=%d", cutCalled, len(menuItems))
	}
	// Clicking enabled Chọn tất cả executes and closes
	y3, _ := menuRowY(3)
	overlayClick(menuX+20, y3+10)
	if !selAllCalled || len(menuItems) != 0 {
		t.Fatalf("enabled Chọn tất cả did not execute: selAll=%v items=%d", selAllCalled, len(menuItems))
	}

	// 2. openContext right-click targeting: Composer excludes x >= split()-100, Find intercepts before bubbles, Search opens menu
	groups = &groupView{
		rows:  []inbox.Row{{ID: "u200", Direct: true, Name: "An"}},
		order: []int{0},
	}
	people = []thread{{name: "An"}}
	selected = 0
	live = false
	local = nil
	online = nil
	draft = "Xin chào"

	// Right-click over Emoji/Send area (x >= split()-100) must NOT open draft menu
	closeMenu()
	openContext(split()-40, H-30)
	if len(menuItems) != 0 {
		t.Fatalf("right-click on composer right buttons must not open draft menu, got %v", menusLabels())
	}

	// Right-click over composer text area (x < split()-100) opens uniform iconless draft input menu
	openContext(navEnd+60, H-30)
	if !slices.Equal(menusLabels(), wantInput) || menuKindTag != "input:draft" {
		t.Fatalf("composer text right-click=%v tag=%q", menusLabels(), menuKindTag)
	}
	closeMenu()

	// Right-click over Sidebar Search box opens search input menu
	shell := computeShellLayout(W, H, infoOpen)
	openContext(shell.SearchField.cx(), shell.SearchField.cy())
	if !slices.Equal(menusLabels(), wantInput) || menuKindTag != "input:search" {
		t.Fatalf("sidebar search right-click=%v tag=%q", menusLabels(), menuKindTag)
	}
	closeMenu()

	// Right-click over In-Chat Find box intercepts BEFORE obscured message bubble behind it!
	// Bind a fresh conversation just as the header action does. Flipping
	// the visibility bit alone leaves a stale owner on repeated SDL runs.
	startFind()
	t.Cleanup(closeChatSearch)
	findText = "abc"
	obscuredMsg := inbox.Message{ID: "901", Text: "Tin bị che", Plain: true, At: time.Now().UnixMilli()}
	field := inChatPanel.layout().input
	hits = []messageHit{{x: field.X, y: field.Y, w: field.W, h: field.H, m: obscuredMsg}}
	openContext(field.cx(), field.cy())
	if !slices.Equal(menusLabels(), wantInput) || menuKindTag != "input:find" {
		t.Fatalf("in-chat find right-click leaked to bubble: items=%v tag=%q", menusLabels(), menuKindTag)
	}
	closeMenu()

	// Right-click over deskSheet text input opens uniform iconless input menu
	form("Đặt tên", "Nhập tên mới", "Nhóm A", "Lưu", nil, func(string) {})
	if rSheet, ok := sheet.textInputRect(); ok {
		openContext(int(rSheet.X)+12, int(rSheet.Y)+8)
		if !slices.Equal(menusLabels(), wantInput) || menuKindTag != "input:sheet" {
			t.Fatalf("sheet input right-click=%v tag=%q", menusLabels(), menuKindTag)
		}
		closeMenu()
	} else {
		t.Fatal("form sheet did not report textInputRect")
	}
	dismissSheet()

	// Right-click over socialDialog text input opens uniform iconless input menu
	social = &socialDialog{mode: "add", query: "0901234567"}
	if rSoc, ok := social.textInputRect(); ok {
		openContext(int(rSoc.X)+12, int(rSoc.Y)+8)
		if !slices.Equal(menusLabels(), wantInput) || menuKindTag != "input:social" {
			t.Fatalf("social input right-click=%v tag=%q", menusLabels(), menuKindTag)
		}
		closeMenu()
	}
	social = nil

	// 3. openFilterLabelContextMenu opens upstream FILTER_LABEL menu with danger delete
	applyAccountLabels([]model.Label{{ID: 9, Text: "VIP", Color: "#d91b1b"}})
	openFilterLabelContextMenu("label:9", 260, 120)
	wantFilter := []string{"Thêm hội thoại vào phân loại", "Đặt lại tên phân loại", "Xóa phân loại này"}
	if !slices.Equal(menusLabels(), wantFilter) {
		t.Fatalf("filter label context menu=%v want %v", menusLabels(), wantFilter)
	}
	if !menuMeta[2].danger || !menuMeta[2].sepBefore {
		t.Fatalf("Xóa phân loại này must be danger with sepBefore: %+v", menuMeta[2])
	}
}

func TestP6BChooserWheelScrollAndNonClickableRows(t *testing.T) {
	saveMenusP6BState(t)
	W, H = 1280, 720

	order := make([]int, 30)
	for i := range order {
		order[i] = i
	}
	var picked []int
	showChoices(300, 180, order, "Share_24_Line", "Tìm người nhận", func(i int) string {
		return "Người nhận " + strconv.Itoa(i)
	}, func(i int) {
		picked = append(picked, i)
	})
	if chooser == nil {
		t.Fatal("expected listChooser for 30 items")
	}

	// 1. Search header row 0 is strictly disabled & non-clickable
	if !menuMeta[0].disabled {
		t.Fatalf("chooser search header row 0 must be disabled: %+v", menuMeta[0])
	}
	y0, _ := menuRowY(0)
	if hit := menuHit(menuX+30, y0+10); hit != -1 {
		t.Fatalf("menuHit on chooser header row 0 = %d, want -1", hit)
	}
	overlayClick(menuX+30, y0+10)
	if chooser == nil || len(picked) != 0 {
		t.Fatalf("clicking chooser header closed chooser or picked item: chooser=%v picked=%v", chooser != nil, picked)
	}

	// 2. Wheel scroll inside chooser must NOT reset activeItem to 1!
	y4, ok4 := menuRowY(4)
	if !ok4 {
		t.Fatal("chooser row 4 not visible")
	}
	menuHoverMotion(menuX+30, y4+10)
	if activeItem != 4 {
		t.Fatalf("hover row 4 activeItem=%d want 4", activeItem)
	}
	if !menuWheelScroll(menuX+30, y4+10, -1) {
		t.Fatal("menuWheelScroll inside chooser returned false")
	}
	if chooser.start == 0 {
		t.Fatal("chooser did not scroll on wheel")
	}
	if activeItem != 4 {
		t.Fatalf("chooser wheel scroll reset activeItem to %d instead of preserving hovered row 4", activeItem)
	}

	// 3. Empty query shows strictly disabled "Không có kết quả" row
	chooser.text("khong-ton-tai-xyz")
	if len(chooser.matches) != 0 || len(menuItems) != 2 || menuItems[1].label != "Không có kết quả" {
		t.Fatalf("unexpected empty chooser state: matches=%d items=%v", len(chooser.matches), menusLabels())
	}
	if !menuMeta[1].disabled || activeItem != -1 {
		t.Fatalf("empty row must be disabled with activeItem=-1: meta=%+v active=%d", menuMeta[1], activeItem)
	}
	yEmpty, _ := menuRowY(1)
	overlayClick(menuX+30, yEmpty+10)
	menuKeyHandle(13, false, false, false)
	if chooser == nil || len(picked) != 0 {
		t.Fatalf("clicking/Enter on empty chooser row closed or picked: chooser=%v picked=%v", chooser != nil, picked)
	}
}

func TestP6BMenusRenderSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	saveMenusP6BState(t)
	initSDL(true)
	defer shutdown()
	W, H = 1000, 720

	// Render 2-level Gear menu (Dữ liệu -> Khác) in both Light & Dark themes
	for _, pal := range []palette{day, night} {
		theme = pal
		settingsMenu()
		yData, _ := menuRowY(2)
		menuHoverMotion(menuX+40, yData+10)
		if len(menuSubStack) != 1 {
			t.Fatal("SDL render: Level 1 submenu did not open")
		}
		yOther, _, _ := levelRowRect(menuSubStack[0], 2)
		menuHoverMotion(menuSubStack[0].x+40, yOther+10)
		if len(menuSubStack) != 2 {
			t.Fatal("SDL render: Level 2 submenu did not open")
		}
		drawOverlays()
		closeMenu()
	}

	// Render multi/radio/subtitle/dockBot menu
	var b menuBuilder
	b.addSubtitle("Theo trạng thái")
	b.addRadio("Tất cả", true, true, func() {})
	b.addRadio("Chưa đọc", false, true, func() {})
	b.sep()
	b.addSubtitle("Theo thẻ phân loại")
	b.addMulti("Tag_24_Filled", "Khách hàng", 0xd91b1b, true, true, func() {})
	b.addDockBot("", "Quản lý thẻ phân loại", menuItemStyle{}, func() {})
	popupStyled(200, 120, b.items)
	drawOverlays()
	closeMenu()
}
