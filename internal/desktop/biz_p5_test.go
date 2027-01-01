package desktop

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"zalo-go/internal/inbox"
)

func resetWave5CState(t *testing.T) {
	t.Helper()
	prevSwitch := switchMainNavTab
	prevW, prevH := W, H
	prevToast := toast
	prevFocus := focus
	prevInfo := infoOpen
	W, H = 1280, 800
	toast = ""
	focus = ""
	infoOpen = false
	dismissSheet()
	closeTodoModals()
	closeBizModals()
	closeBizToolsPopover()
	closeZCloudPopover()
	closeBankCardPopover()
	resetZCloudState()
	resetStarredMessagesCache()
	todoWS = newTodoWorkspaceState()
	todoModals = newTodoModalState()
	catalogWS = &catalogWorkspaceState{
		sortCol:   catalogSortDate,
		pickedIDs: map[string]bool{},
	}
	catalogMod = &catalogModalState{
		fieldRects:   map[string]shellRect{},
		pickerPicked: map[string]bool{},
	}
	t.Cleanup(func() {
		switchMainNavTab = prevSwitch
		W, H = prevW, prevH
		toast = prevToast
		focus = prevFocus
		infoOpen = prevInfo
		dismissSheet()
		closeTodoModals()
		closeBizModals()
		closeBizToolsPopover()
		closeZCloudPopover()
		closeBankCardPopover()
		resetZCloudState()
		resetStarredMessagesCache()
		resetRightPanel()
	})
}

func clickTodoHit(t *testing.T, id string) {
	t.Helper()
	for _, h := range todoWS.hits {
		if h.id == id && h.r.W > 0 && h.r.H > 0 {
			if !todoWorkspaceClick(h.r.cx(), h.r.cy()) {
				t.Fatalf("todoWorkspaceClick(%q) returned false", id)
			}
			return
		}
	}
	for _, h := range todoWS.popHits {
		if h.id == id && h.r.W > 0 && h.r.H > 0 {
			if !todoWorkspaceClick(h.r.cx(), h.r.cy()) {
				t.Fatalf("todoWorkspaceClick(pop %q) returned false", id)
			}
			return
		}
	}
	t.Fatalf("todo workspace hit %q not found", id)
}

func clickTodoModalHit(t *testing.T, id string) {
	t.Helper()
	for _, h := range todoModals.hits {
		if h.id == id && h.r.W > 0 && h.r.H > 0 {
			if !todoModalClick(h.r.cx(), h.r.cy()) {
				t.Fatalf("todoModalClick(%q) returned false", id)
			}
			return
		}
	}
	t.Fatalf("todo modal hit %q not found", id)
}

func clickBizModalHit(t *testing.T, id string) {
	t.Helper()
	for _, h := range bizModals.hits {
		if h.id == id && h.r.W > 0 && h.r.H > 0 {
			if !bizModalClick(h.r.cx(), h.r.cy()) {
				t.Fatalf("bizModalClick(%q) returned false", id)
			}
			return
		}
	}
	for _, h := range catalogMod.hits {
		if h.id == id && h.r.W > 0 && h.r.H > 0 {
			if !bizModalClick(h.r.cx(), h.r.cy()) {
				t.Fatalf("bizModalClick(cat %q) returned false", id)
			}
			return
		}
	}
	t.Fatalf("biz modal hit %q not found", id)
}

// ============================================================================
// 1. Docked Zalo To-Do (.todo-view), TODO_PREVIEW (662x543), TODO_EDITOR (440px),
//    Docked STAR_TAB & BROADCAST_COMPOSE
// ============================================================================

func TestWave5CTodoWorkspacePreviewEditorAndBackLoopRemoval(t *testing.T) {
	resetWave5CState(t)
	testSampleSocial(t)
	sampleGroup(t)

	// P5C-21: accountTasks() must NOT have a back-loop to personalList("task").
	accountTasks()
	if sheet == nil || sheet.goBack != nil {
		t.Fatalf("accountTasks() still has back-loop: sheet=%+v", sheet)
	}
	dismissSheet()

	switchedTab := ""
	switchMainNavTab = func(tab string) { switchedTab = tab }

	openTodoWorkspace()
	if switchedTab != "todo" {
		t.Fatalf("openTodoWorkspace did not switch nav tab to todo, got %q", switchedTab)
	}

	// Populate tasks directly into workspace to test tabs, sub-pills, filter popover, search & cards.
	nowMS := taskNowMS()
	me := todoSelfID()
	todoWS.tasks = []remoteTask{
		{
			id:          "t1",
			creator:     me,
			title:       "Hoàn thiện báo cáo quý",
			description: "Kiểm tra số liệu doanh thu tháng 12",
			due:         nowMS - 3600_000, // overdue!
			status:      taskStatusDoing,
			dingTimes:   2,
			assignees:   []taskPerson{{uid: me, status: taskStatusDoing}, {uid: "200", status: taskStatusWaiting}},
		},
		{
			id:        "t2",
			creator:   me,
			title:     "Gửi mẫu hợp đồng",
			due:       nowMS + 86400_000,
			status:    taskStatusWaiting,
			assignees: []taskPerson{{uid: me, status: taskStatusWaiting}},
		},
	}

	// Render docked 344px sidebar (.todo-view)
	drawTodoWorkspace(navW, titleH, pcConvListW, H-titleH)
	if todoWS.bounds.W != pcConvListW {
		t.Fatalf("expected 344px docked .todo-view width, got %d", todoWS.bounds.W)
	}

	// Test weekly summary toggle (.fa-pie-chart)
	clickTodoHit(t, "hdr:summary")
	if !todoWS.showSummary {
		t.Fatal("weekly summary chart did not toggle on")
	}
	drawTodoWorkspace(navW, titleH, pcConvListW, H-titleH)

	// Test #todo-list-more filter popover (Quá hạn / Chưa nhận / Đang làm)
	clickTodoHit(t, "filter:more")
	if !todoWS.filterPopOpen {
		t.Fatal("#todo-list-more filter popover did not open")
	}
	drawTodoWorkspace(navW, titleH, pcConvListW, H-titleH)
	clickTodoHit(t, fmt.Sprintf("fpop:%d", taskSectionOverdue))
	if todoWS.sec != taskSectionOverdue || todoWS.filterPopOpen {
		t.Fatalf("expected taskSectionOverdue active and popover closed, got sec=%v open=%v", todoWS.sec, todoWS.filterPopOpen)
	}
	drawTodoWorkspace(navW, titleH, pcConvListW, H-titleH)
	// Return via .todo-filter-title-back arrow
	clickTodoHit(t, "filter:back")
	if todoWS.sec != taskSectionDoing {
		t.Fatalf("expected filter back arrow to return to Chưa xong, got %v", todoWS.sec)
	}

	// Test inline search input + filtering
	todoWS.tasks = []remoteTask{
		{id: "t1", creator: me, title: "Hoàn thiện báo cáo quý", status: taskStatusDoing, assignees: []taskPerson{{uid: me, status: taskStatusDoing}}},
		{id: "t2", creator: me, title: "Gửi mẫu hợp đồng", status: taskStatusWaiting, assignees: []taskPerson{{uid: me, status: taskStatusWaiting}}},
	}
	drawTodoWorkspace(navW, titleH, pcConvListW, H-titleH)
	clickTodoHit(t, "search:box")
	todoWorkspaceTextInput("hợp đồng")
	if got := todoWS.filteredTasks(); len(got) != 1 || got[0].id != "t2" {
		t.Fatalf("search filter mismatch: got %+v", got)
	}
	todoWorkspaceKey(27, 0) // Esc unfocuses search
	todoWS.searchQuery = ""

	// Click task card -> opens 662x543 2-column TODO_PREVIEW modal
	drawTodoWorkspace(navW, titleH, pcConvListW, H-titleH)
	clickTodoHit(t, "task:t1")
	if !todoModalOpen() || !todoModals.preview.open || todoModals.preview.id != "t1" {
		t.Fatalf("expected TODO_PREVIEW modal for t1, got open=%v id=%q", todoModals.preview.open, todoModals.preview.id)
	}
	drawTodoModals()
	if todoModals.bounds.W != todoPreviewModalW || todoModals.bounds.H != todoPreviewModalH {
		t.Fatalf("TODO_PREVIEW dimensions mismatch: got %dx%d want %dx%d", todoModals.bounds.W, todoModals.bounds.H, todoPreviewModalW, todoPreviewModalH)
	}
	// Submit comment in left panel of TODO_PREVIEW
	clickTodoModalHit(t, "pv:cmtInput")
	todoModalTextInput("Đã đối soát số liệu xong")
	todoModalKey(13, 0)
	if cmts := loadTodoComments("t1"); len(cmts) == 0 || cmts[len(cmts)-1].Text != "Đã đối soát số liệu xong" {
		t.Fatalf("TODO_PREVIEW comment did not persist: %+v", cmts)
	}
	todoModalKey(27, 0) // Esc closes modal
	if todoModalOpen() {
		t.Fatal("Esc did not close TODO_PREVIEW modal")
	}

	// Open 440px unified TODO_EDITOR modal and create a task
	drawTodoWorkspace(navW, titleH, pcConvListW, H-titleH)
	clickTodoHit(t, "hdr:create")
	if !todoModals.editor.open {
		t.Fatal("TODO_EDITOR modal did not open from + button")
	}
	drawTodoModals()
	if todoModals.bounds.W != todoEditorModalW {
		t.Fatalf("TODO_EDITOR width mismatch: got %d want %d", todoModals.bounds.W, todoEditorModalW)
	}
	todoModalTextInput("Chuẩn bị slide demo")
	clickTodoModalHit(t, "ed:ppl:assignees")
	drawTodoModals()
	clickTodoModalHit(t, "ed:pick:assignees:"+me.String())
	clickTodoModalHit(t, "ed:ppl:assignees") // collapse inline assignee checklist
	drawTodoModals()
	clickTodoModalHit(t, fmt.Sprintf("ed:due:%d", taskDateTomorrow))
	drawTodoModals()
	clickTodoModalHit(t, "ed:submit")
	if todoModals.editor.open {
		t.Fatalf("TODO_EDITOR did not close after valid submit: err=%q", todoModals.editor.errMsg)
	}
}

func TestWave5CStarredSidebarAndBroadcastModal(t *testing.T) {
	resetWave5CState(t)
	testSampleSocial(t)
	i := sampleGroup(t)
	tid := groups.rows[i].ID

	// Star a message and verify persistence + docked STAR_TAB rendering
	starred := starMessageToggle(tid, people[i].name, inbox.Message{ID: "m-star-1", Sender: "Lan", Text: "Mã hợp đồng #2026", At: time.Now().UnixMilli()})
	if !starred || !isMessageStarred(tid, "m-star-1") {
		t.Fatal("starMessageToggle did not star message")
	}
	resetStarredMessagesCache()
	if !isMessageStarred(tid, "m-star-1") {
		t.Fatal("starred message did not persist in local pref store")
	}

	switchedTab := ""
	switchMainNavTab = func(tab string) { switchedTab = tab }
	openStarredWorkspace()
	if switchedTab != "starred" || todoWS.mode != todoModeStarred {
		t.Fatalf("openStarredWorkspace mismatch: tab=%q mode=%v", switchedTab, todoWS.mode)
	}
	drawTodoWorkspace(navW, titleH, pcConvListW, H-titleH)
	foundStarHit := false
	for _, h := range todoWS.hits {
		if strings.Contains(h.id, "m-star-1") {
			foundStarHit = true
			break
		}
	}
	if !foundStarHit {
		t.Fatalf("starred message missing from docked STAR_TAB hits: %+v", todoWS.hits)
	}

	// Open BROADCAST_COMPOSE modal, pick target, type message, and send in sample mode
	openBroadcastModal()
	p := requireForwardDialog(t)
	if p.broadcast == nil || len(p.matches) == 0 {
		t.Fatal("missing broadcast friend list")
	}
	p.toggle(tid)
	if len(p.picked) != 0 {
		t.Fatal("broadcast included a group")
	}
	dst := p.recipients[p.matches[0]].slot
	p.toggle(p.matches[0])
	p.focusInput(true)
	sheet.typeText("Thông báo lịch nghỉ lễ")
	p.confirm()
	if sheet != nil {
		t.Fatalf("broadcast modal did not close after sample send: err=%q", sheet.status)
	}
	var target, count int
	if err := local.QueryRow("SELECT cid,count(*) FROM messages WHERE body=?", "Thông báo lịch nghỉ lễ").Scan(&target, &count); err != nil || target != dst || count != 1 {
		t.Fatalf("broadcast row %d count %d error %v", target, count, err)
	}
}

// ============================================================================
// 2. zCloud 336px Popover, Full ZCLOUD_PAGE Workspace & Clean openCloudOfMe()
// ============================================================================

func TestWave5CZCloudPopoverWorkspaceAndOpenCloudOfMe(t *testing.T) {
	resetWave5CState(t)
	testSampleSocial(t)
	sampleGroup(t)

	switchedTab := ""
	switchMainNavTab = func(tab string) { switchedTab = tab }

	// 1. 336px ZCLOUD_PROMO_CONTENT popover + dismiss persistence
	anchor := rr(8, 420, 48, 48)
	openZCloudPopover(anchor)
	if !zcloudPopoverOpen() {
		t.Fatal("zCloud promo popover did not open")
	}
	drawZCloudPopover()
	if zcloudPop.bounds.W != zcloudPopoverW {
		t.Fatalf("expected zCloud popover width 336, got %d", zcloudPop.bounds.W)
	}

	// Grace-period warning variant
	setZCloudGracePeriod(5, 450<<20, 500<<20)
	drawZCloudPopover()
	if !zcloudPop.graceMode || zcloudPop.bounds.W != zcloudPopoverW {
		t.Fatalf("grace period popover state mismatch: %+v", zcloudPop)
	}
	setZCloudGracePeriod(0, 0, 0)
	drawZCloudPopover()

	// Click dismiss persistence CTA -> persists dismiss + opens ZCLOUD_PAGE
	var disHit zcloudHit
	for _, h := range zcloudPop.hits {
		if h.id == "zc:dismiss" {
			disHit = h
			break
		}
	}
	if disHit.r.W == 0 {
		t.Fatal("missing zc:dismiss hit in zCloud promo popover")
	}
	zcloudPopoverClick(disHit.r.cx(), disHit.r.cy())
	if !zcloudPromoDismissed() || zcloudPopoverOpen() || switchedTab != "zcloud" {
		t.Fatalf("dismiss did not persist & open ZCLOUD_PAGE: dismissed=%v pop=%v tab=%q", zcloudPromoDismissed(), zcloudPopoverOpen(), switchedTab)
	}

	// Re-clicking NavZCloud after dismissal opens ZCLOUD_PAGE directly instead of promo popover
	switchedTab = ""
	openZCloudPopover(anchor)
	if zcloudPopoverOpen() || switchedTab != "zcloud" {
		t.Fatalf("dismissed zCloud promo reappeared: pop=%v tab=%q", zcloudPopoverOpen(), switchedTab)
	}

	// 2. Full 2-pane ZCLOUD_PAGE workspace with real StorageBreakdown metrics + 4 tabs + auto-offload
	root := t.TempDir()
	arch, err := openArchive(root, "8888")
	if err != nil {
		t.Fatal(err)
	}
	defer arch.close()
	if err := arch.flush([]record{{id: "g100", msg: inbox.Message{ID: "m1", Text: "Dữ liệu dự án lớn", At: time.Now().UnixMilli()}}}); err != nil {
		t.Fatalf("arch.flush: %v", err)
	}
	bd, err := arch.StorageBreakdown(t.Context())
	if err != nil {
		t.Fatalf("StorageBreakdown: %v", err)
	}
	zcloudWS.breakdown = bd
	zcloudWS.loaded = true

	drawZCloudWorkspace(navW, titleH, W-navW, H-titleH)
	// Verify all 4 sidebar tabs exist and auto-offload toggles cleanly
	for tab := zcloudTabData; tab <= zcloudTabSupport; tab++ {
		wantID := fmt.Sprintf("zc:tab:%d", tab)
		found := false
		for _, h := range zcloudWS.hits {
			if h.id == wantID {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("ZCLOUD_PAGE missing nav tab %s", wantID)
		}
	}
	// Toggle auto-offload
	for _, h := range zcloudWS.hits {
		if h.id == "zc:offload" {
			zcloudWorkspaceClick(h.r.cx(), h.r.cy())
			break
		}
	}
	if !zcloudWS.autoOffload {
		t.Fatal("zCloud auto-offload toggle did not turn on")
	}
	// Sort conversation table by name
	for _, h := range zcloudWS.hits {
		if h.id == fmt.Sprintf("zc:sort:%d", zcloudSortName) {
			zcloudWorkspaceClick(h.r.cx(), h.r.cy())
			break
		}
	}
	if zcloudWS.sortCol != zcloudSortName {
		t.Fatalf("expected zcloudSortName, got %v", zcloudWS.sortCol)
	}

	// 3. P5C-07: openCloudOfMe() NEVER silently falls back to personalList("saved")
	dismissSheet()
	ok := openCloudOfMe()
	if sheet != nil && sheet.title == "Tin nhắn đã lưu" {
		t.Fatal("openCloudOfMe() fell back to local personalList('saved')!")
	}
	_ = ok
}

// ============================================================================
// 3. Business Tools 312px 3-Col Popover (5 Exact Items, NO Call History)
// ============================================================================

func TestWave5CBizToolsPopover5ExactTilesNoCallHistory(t *testing.T) {
	resetWave5CState(t)
	testSampleSocial(t)
	sampleGroup(t)

	items := bizToolsUpstreamItems()
	if len(items) != 5 {
		t.Fatalf("expected EXACT 5 upstream business tools items, got %d", len(items))
	}
	wantLabels := []string{"Tin nhắn nhanh", "Danh mục sản phẩm", "Trả lời tự động", "Tin nhắn đánh dấu", "Gửi tin đồng thời"}
	for i, want := range wantLabels {
		if items[i].label != want {
			t.Fatalf("tile %d: got %q want %q", i, items[i].label, want)
		}
		if strings.Contains(strings.ToLower(items[i].label), "cuộc gọi") {
			t.Fatalf("forbidden Call History item found in Business Tools: %q", items[i].label)
		}
	}

	anchor := rr(8, H-120, 48, 48)
	openBizToolsPopover(anchor)
	if !bizToolsPopoverOpen() {
		t.Fatal("bizToolsPopover did not open")
	}
	drawBizToolsPopover()
	if bizToolsPop.bounds.W != bizToolsPopoverW {
		t.Fatalf("expected 312px bizToolsPopover width, got %d", bizToolsPop.bounds.W)
	}

	// Click tile 1 -> opens .qrsc QUICK_MESSAGE_MANAGER modal
	var qmHit bizHit
	for _, h := range bizToolsPop.hits {
		if h.id == "quickmsg" {
			qmHit = h
			break
		}
	}
	bizToolsPopoverClick(qmHit.r.cx(), qmHit.r.cy())
	if bizToolsPopoverOpen() || !bizOverlayOpen() || bizModals.kind != bizModalQuickMsgList {
		t.Fatalf("clicking QuickMsg tile did not open QUICK_MESSAGE_MANAGER: pop=%v kind=%v", bizToolsPopoverOpen(), bizModals.kind)
	}
	closeBizModals()

	// Click tile 3 -> opens 600px ar-manage Auto Reply modal
	openBizToolsPopover(anchor)
	drawBizToolsPopover()
	for _, h := range bizToolsPop.hits {
		if h.id == "autoreply" {
			bizToolsPopoverClick(h.r.cx(), h.r.cy())
			break
		}
	}
	if bizModals.kind != bizModalAutoReplyList {
		t.Fatalf("clicking AutoReply tile did not open ar-manage modal, got %v", bizModals.kind)
	}
	closeBizModals()
}

// ============================================================================
// 4. QuickMsg .qrsc, 600px AutoReply, 2-Pane Catalog & Bank Card 345px/420x500
// ============================================================================

func TestWave5CQuickMsgAutoReplyCatalogAndBankCardFlows(t *testing.T) {
	resetWave5CState(t)
	testSampleSocial(t)
	sampleGroup(t)

	// 1. Quick Messages .qrsc Manager & Unified Modifier
	openQuickMsgManagerModal()
	drawBizModals()
	if bizModals.bounds.W != quickMsgModalW {
		t.Fatalf("expected QuickMsg modal width %d, got %d", quickMsgModalW, bizModals.bounds.W)
	}
	clickBizModalHit(t, "qm:create")
	if bizModals.kind != bizModalQuickMsgEdit {
		t.Fatal("did not switch to QUICK_MESSAGE_MODIFIER")
	}
	drawBizModals()
	bizModalTextInput("camon")
	clickBizModalHit(t, "qme:txt")
	bizModalTextInput("Cảm ơn quý khách đã ủng hộ!")
	drawBizModals()
	clickBizModalHit(t, "qme:save")
	if bizModals.kind != bizModalQuickMsgList || len(bizModals.qmSnap.Items) == 0 {
		t.Fatalf("QuickMsg modifier did not save and return to manager: kind=%v items=%d err=%q", bizModals.kind, len(bizModals.qmSnap.Items), bizModals.errMsg)
	}
	closeBizModals()

	// 2. 600px Auto Reply ar-manage + Inline Toggle + Unified Editor w/ overnight "ngày hôm sau"
	openAutoReplyManagerModal()
	rule := newDefaultAutoReply(time.Now())
	rule.ID = 42
	rule.Content = "Shop tạm nghỉ trưa, sẽ phản hồi lúc 13h30"
	rule.Enable = false
	bizModals.arRules = []autoReplyRecord{{Req: rule, CanEdit: true}}
	bizModals.arSynced = true
	drawBizModals()
	if bizModals.bounds.W != autoReplyModalW {
		t.Fatalf("expected 600px ar-manage width, got %d", bizModals.bounds.W)
	}
	clickBizModalHit(t, "ar:row:0:42:toggle")
	if !bizModals.arRules[0].Req.Enable {
		t.Fatal("inline toggle did not enable Auto Reply rule")
	}
	clickBizModalHit(t, "ar:row:0:42:edit")
	if bizModals.kind != bizModalAutoReplyEdit {
		t.Fatal("edit icon did not open Auto Reply popupEditor")
	}
	drawBizModals()
	// Select overnight preset 18:00 -> 07:30
	clickBizModalHit(t, "are:tm:2")
	if !isOvernightTimeStrings(bizModals.arStartStr, bizModals.arEndStr) {
		t.Fatalf("expected overnight indicator for %s..%s", bizModals.arStartStr, bizModals.arEndStr)
	}
	clickBizModalHit(t, "are:save")
	if bizModals.kind != bizModalAutoReplyList {
		t.Fatalf("Auto Reply editor did not save back to list: err=%q", bizModals.errMsg)
	}
	closeBizModals()

	// 3. Full 2-Pane Product Catalog Workspace + Bulk Selection + CREATE_PRODUCT_POPUP + 500x660 CATALOG_LIST Picker
	switchedTab := ""
	switchMainNavTab = func(tab string) { switchedTab = tab }
	openCatalogWorkspace()
	if switchedTab != "catalog" {
		t.Fatalf("expected nav tab catalog, got %q", switchedTab)
	}
	catalogWS.catalogs = []catalogItem{{id: "cat1", name: "Phụ kiện công nghệ", total: "2", path: "c/tech"}}
	catalogWS.selectedCatID = "cat1"
	catalogWS.products = []catalogProductRow{
		{id: "p1", name: "Chuột không dây", price: "350000", currency: "₫", createTime: 1734500000000},
		{id: "p2", name: "Bàn phím cơ", price: "1250000", currency: "₫", createTime: 1734600000000},
	}
	drawCatalogWorkspace(navW, titleH, W-navW, H-titleH)
	// Sort by Price
	for _, h := range catalogWS.hits {
		if h.id == fmt.Sprintf("cat:sort:%d", catalogSortPrice) {
			catalogWorkspaceClick(h.r.cx(), h.r.cy())
			break
		}
	}
	sorted := catalogWS.filteredSortedProducts()
	if sorted[0].id != "p2" {
		t.Fatalf("expected highest price product p2 first on DESC sort, got %+v", sorted)
	}
	// Select product via checkbox -> sticky bulk bar appears
	drawCatalogWorkspace(navW, titleH, W-navW, H-titleH)
	for _, h := range catalogWS.hits {
		if h.id == "prod:0:p2:chk" {
			catalogWorkspaceClick(h.r.cx(), h.r.cy())
			break
		}
	}
	if len(catalogWS.pickedIDs) != 1 || !catalogWS.pickedIDs["p2"] {
		t.Fatalf("checkbox did not pick p2: %+v", catalogWS.pickedIDs)
	}
	// Open 500x660 Composer CATALOG_LIST 2-step picker
	openComposerCatalogPicker()
	if !bizOverlayOpen() || !catalogModalOpen() || catalogMod.kind != catModalComposerPicker {
		t.Fatal("openComposerCatalogPicker did not open CATALOG_LIST modal")
	}
	drawBizModals()
	if catalogMod.bounds.W != catalogPickerModalW || catalogMod.bounds.H != catalogPickerModalH {
		t.Fatalf("CATALOG_LIST dimensions mismatch: got %dx%d want %dx%d", catalogMod.bounds.W, catalogMod.bounds.H, catalogPickerModalW, catalogPickerModalH)
	}
	clickBizModalHit(t, "pk:cat:0:cat1")
	if catalogMod.pickerStep != 1 {
		t.Fatal("clicking catalog did not advance CATALOG_LIST picker to step 1")
	}
	drawBizModals()
	clickBizModalHit(t, "pk:pr:0:p1")
	drawBizModals()
	clickBizModalHit(t, "pk:send")
	if catalogModalOpen() {
		t.Fatalf("CATALOG_LIST picker did not close after sending product card")
	}

	// 4. 345px Bank Card Composer Popover (empty -> 420x500 Manager CREATE -> populated popover -> detail w/ VietQR)
	saveSampleTransferSnapshot(transferSnapshot{
		Banks: defaultVietnameseBanksFallback(),
	})
	openBankCardPopover(rr(520, H-84, 32, 32))
	if !bankCardPopoverOpen() {
		t.Fatal("bankCardPopover did not open")
	}
	drawBankCardPopover()
	if bankCardPop.bounds.W != bankCardPopoverW {
		t.Fatalf("expected 345px bankCardPopover width, got %d", bankCardPop.bounds.W)
	}
	// Click "Thêm ngay" in empty popover -> opens 420x500 BANK_ACCOUNT_MANAGEMENT on CREATE page
	for _, h := range bankCardPop.hits {
		if h.id == "bp:addEmpty" {
			bankCardPopoverClick(h.r.cx(), h.r.cy())
			break
		}
	}
	if bizModals.kind != bizModalBankManager || bizModals.bkPage != "create" {
		t.Fatalf("expected BANK_ACCOUNT_MANAGEMENT create page, got kind=%v page=%q", bizModals.kind, bizModals.bkPage)
	}
	drawBizModals()
	if bizModals.bounds.W != bankCardManagerW || bizModals.bounds.H != bankCardManagerH {
		t.Fatalf("BANK_ACCOUNT_MANAGEMENT size mismatch: got %dx%d want %dx%d", bizModals.bounds.W, bizModals.bounds.H, bankCardManagerW, bankCardManagerH)
	}
	// Pick bank via searchable dropdown, fill valid account number & holder name, submit
	clickBizModalHit(t, "bk:bankDrop")
	drawBizModals()
	bizModalTextInput("vcb")
	drawBizModals()
	clickBizModalHit(t, "bk:opt:970436")
	bizModalTextInput("0123456789")
	clickBizModalHit(t, "bk:holder")
	bizModalTextInput("nguyen van a")
	drawBizModals()
	clickBizModalHit(t, "bk:save")
	if bizModals.bkPage != "list" || len(bizModals.bkSnap.Accounts) != 1 {
		t.Fatalf("bank account create failed: page=%q accounts=%d err=%q", bizModals.bkPage, len(bizModals.bkSnap.Accounts), bizModals.errMsg)
	}
	// Click saved account row -> opens consolidated Transfer Card Detail Modal with VietQR
	drawBizModals()
	clickBizModalHit(t, fmt.Sprintf("bk:row:0:%d", bizModals.bkSnap.Accounts[0].AccountID))
	if bizModals.kind != bizModalTransferDetail {
		t.Fatalf("expected consolidated transfer detail modal, got %v", bizModals.kind)
	}
	qr := buildVietQRPayload(bizModals.trCard)
	if !strings.HasPrefix(qr, "000201") || !strings.Contains(qr, "970436") || !strings.Contains(qr, "0123456789") {
		t.Fatalf("invalid EMVCo VietQR payload: %q", qr)
	}
	closeBizModals()

	// Re-open 345px popover in populated state & verify 1-click opens explicit confirmation gate
	openBankCardPopover(rr(520, H-84, 32, 32))
	drawBankCardPopover()
	for _, h := range bankCardPop.hits {
		if strings.HasPrefix(h.id, "bp:acc:0:") {
			bankCardPopoverClick(h.r.cx(), h.r.cy())
			break
		}
	}
	if modalTitle != "Gửi thẻ tài khoản nhận tiền" {
		t.Fatalf("expected confirmation modal when sending bank card from popover, got %q", modalTitle)
	}
	modalTitle, modalText, modalAction = "", "", nil

	// 5. Verify inline .chat-box-bar Bank Card (#8), Attach -> Chọn Sản phẩm (#3), and inline More (#9 -> Giao việc).
	switchedTab = ""
	btns := composerToolbarButtons(chatLeft(), H-composerHeight(), split())
	click(btns[8].rect.cx(), btns[8].rect.cy(), false)
	if !bankCardPopoverOpen() {
		t.Fatal("toolbar Bank Card button did not open Bank Card popover")
	}
	drawBankCardPopover()
	if !bankCardPopoverClick(1, 1) || bankCardPopoverOpen() {
		t.Fatal("bankCardPopover outside-click must close popover and return true")
	}

	click(btns[2].rect.cx(), btns[2].rect.cy(), false)
	if !composerBarPop.open || composerBarPop.kind != "attach" {
		t.Fatal("Attach button did not open inline attach popover")
	}
	composerBarPop.items[2].onClick()
	if !catalogModalOpen() || catalogMod.kind != catModalComposerPicker {
		t.Fatalf("Attach 'Chọn Sản phẩm' did not open composer catalog picker: open=%v kind=%v", catalogModalOpen(), catalogMod.kind)
	}
	closeBizModals()

	composeMore(0)
	if !composerBarPop.open || composerBarPop.kind != "more" {
		t.Fatalf("composeMore did not open inline More popover: open=%v kind=%q", composerBarPop.open, composerBarPop.kind)
	}
	foundAssign := false
	for _, it := range composerBarPop.items {
		if it.label == "Tin nhắn đã lưu" {
			t.Fatal("composeMore still exposes legacy local 'Tin nhắn đã lưu'")
		}
		if it.label == "Giao việc" {
			foundAssign = true
			it.onClick()
			break
		}
	}
	if !foundAssign {
		t.Fatal("composeMore missing 'Giao việc'")
	}
	closeTodoModals()

	// 6. Verify outside-click consumption & mutual exclusion on BizTools + zCloud popovers
	openUserStatusPopover(rr(8, 36, 48, 48))
	if !userStatusPopoverOpen() {
		t.Fatal("expected userStatusPopover open before mutual-exclusion check")
	}
	openBizToolsPopover(rr(8, H-150, 48, 48))
	if userStatusPopoverOpen() || !bizToolsPopoverOpen() {
		t.Fatalf("openBizToolsPopover must close userStatusPopover: user=%v biz=%v", userStatusPopoverOpen(), bizToolsPopoverOpen())
	}
	drawBizToolsPopover()
	if !bizToolsPopoverClick(1, 1) || bizToolsPopoverOpen() {
		t.Fatal("bizToolsPopover outside-click must close popover and return true")
	}

	resetZCloudState()
	openUserStatusPopover(rr(8, 36, 48, 48))
	openZCloudPopover(rr(8, H-210, 48, 48))
	if userStatusPopoverOpen() || !zcloudPopoverOpen() {
		t.Fatalf("openZCloudPopover must close userStatusPopover: user=%v zc=%v", userStatusPopoverOpen(), zcloudPopoverOpen())
	}
	drawZCloudPopover()
	if !zcloudPopoverClick(1, 1) || zcloudPopoverOpen() {
		t.Fatal("zcloudPopover outside-click must close popover and return true")
	}

	// 7. Verify bizModalPoll() drains bankCardPop.syncCh without requiring drawBankCardPopover()
	openBankCardPopover(rr(520, H-84, 32, 32))
	bankCardPop.loading = true
	syncCh := make(chan bankSyncAsyncResult, 1)
	bankCardPop.syncCh = syncCh
	syncCh <- bankSyncAsyncResult{
		snap: transferSnapshot{
			Accounts: []bankAccountItem{{AccountID: 77, BIN: 970436, BankNumber: "99887766", HolderName: "NGUYEN B"}},
		},
		status: toolStateReady,
	}
	if !bizModalPoll() {
		t.Fatal("bizModalPoll must return true when draining bankCardPop.syncCh")
	}
	if bankCardPop.loading || bankCardPop.syncCh != nil || len(bankCardPop.snap.Accounts) != 1 || bankCardPop.snap.Accounts[0].AccountID != 77 {
		t.Fatalf("bizModalPoll did not apply bankCardPop sync result: loading=%v accounts=%+v", bankCardPop.loading, bankCardPop.snap.Accounts)
	}
	closeBankCardPopover()
}
