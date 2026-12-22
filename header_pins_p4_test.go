package main

import (
	"image"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func installHeadlessDrawStub(t *testing.T) {
	t.Helper()
	oldAPI := api
	oldRenderer := renderer
	oldTextures := textures
	oldPages := pages
	oldClip := clipStack
	oldHasClip := hasActiveClip
	oldActiveClip := activeClip
	oldNextTex := uintptr(1)

	textures = make(map[key]*tex)
	pages = nil
	clipStack = nil
	hasActiveClip = false
	activeClip = rect{}
	renderer = 1
	api.SetRenderDrawColor = func(uintptr, uint8, uint8, uint8, uint8) int32 { return 0 }
	api.SetRenderDrawBlendMode = func(uintptr, int32) int32 { return 0 }
	api.RenderFillRect = func(uintptr, *rect) int32 { return 0 }
	api.RenderDrawRect = func(uintptr, *rect) int32 { return 0 }
	api.RenderDrawLine = func(uintptr, int32, int32, int32, int32) int32 { return 0 }
	api.RenderSetClipRect = func(uintptr, *rect) int32 { return 0 }
	api.RenderClear = func(uintptr) int32 { return 0 }
	api.RenderPresent = func(uintptr) {}
	api.CreateTexture = func(uintptr, uint32, int32, int32, int32) uintptr {
		oldNextTex++
		return oldNextTex
	}
	api.UpdateTexture = func(uintptr, *rect, *byte, int32) int32 { return 0 }
	api.SetTextureBlendMode = func(uintptr, int32) int32 { return 0 }
	api.SetTextureColorMod = func(uintptr, uint8, uint8, uint8) int32 { return 0 }
	api.SetTextureAlphaMod = func(uintptr, uint8) int32 { return 0 }
	api.SetTextureScaleMode = func(uintptr, int32) int32 { return 0 }
	api.DestroyTexture = func(uintptr) {}
	api.RenderCopy = func(uintptr, uintptr, *rect, *rect) int32 { return 0 }
	api.GetError = func() string { return "" }
	if fonts[0] == nil {
		_ = loadFontSlot(0)
		_ = loadFontSlot(1)
		_ = loadFontSlot(2)
	}

	t.Cleanup(func() {
		api = oldAPI
		renderer = oldRenderer
		textures = oldTextures
		pages = oldPages
		clipStack = oldClip
		hasActiveClip = oldHasClip
		activeClip = oldActiveClip
	})
}

func saveAndResetHeaderP4TestState(t *testing.T) {
	t.Helper()
	oldW, oldH := W, H
	oldLive := live
	oldOnline := online
	oldLocal := local
	oldGroups := groups
	oldPeople := people
	oldSelected := selected
	oldInfoOpen := infoOpen
	oldSearchInChat := searchInChat
	oldWasInfo := wasInfoOpenBeforeSearch
	oldPinOpen := pinOpen
	oldBoardIndex := boardIndex
	oldPinDropScroll := pinDropScroll
	oldPinUnread := pinUnreadDot
	oldActiveCall := activeCall
	oldHdrPaneX, oldHdrPaneW := hdrPaneX, hdrPaneW
	oldCompactFn, oldCompactClickFn := headerCompactBackFn, headerCompactBackClickFn
	oldContactRelations := contactRelations
	oldE2EEDismissed := e2eeBannerDismissed
	oldMuteDismissed := muteBannerDismissed
	oldMenuItems, oldMenuMeta := menuItems, menuMeta
	oldModalTitle, oldModalText, oldModalAction := modalTitle, modalText, modalAction
	oldToast, oldToastUntil := toast, toastUntil
	oldFocus, oldFindText, oldFindPreedit := focus, findText, findPreedit
	oldCompactShowChat := compactShowChat
	oldRP := rightPanel

	resetPeerHeaderCaches()
	resetThreadPolicies()
	resetChatHeaderRects()
	clearTooltipHover()
	_ = pollPeerHeaderDirty()
	contactRelations = newContactRelationBook()
	e2eeBannerDismissed = map[model.ID]bool{}
	muteBannerDismissed = map[model.ID]bool{}
	rightPanel = newRightPanelState()
	W, H = 1100, 760
	infoOpen = false
	searchInChat = false
	wasInfoOpenBeforeSearch = false
	pinOpen = false
	boardIndex = 0
	pinDropScroll = 0
	pinUnreadDot = false
	activeCall = nil
	hdrHasHover = false
	hdrPressedKey = ""
	headerCompactBackFn = nil
	headerCompactBackClickFn = nil
	compactShowChat = false
	toast = ""
	toastUntil = time.Time{}
	focus = ""
	findText = ""
	findPreedit = ""
	closeMenu()
	modalTitle, modalText, modalAction = "", "", nil

	t.Cleanup(func() {
		W, H = oldW, oldH
		live = oldLive
		online = oldOnline
		local = oldLocal
		groups = oldGroups
		people = oldPeople
		selected = oldSelected
		infoOpen = oldInfoOpen
		searchInChat = oldSearchInChat
		wasInfoOpenBeforeSearch = oldWasInfo
		pinOpen = oldPinOpen
		boardIndex = oldBoardIndex
		pinDropScroll = oldPinDropScroll
		pinUnreadDot = oldPinUnread
		activeCall = oldActiveCall
		hdrPaneX, hdrPaneW = oldHdrPaneX, oldHdrPaneW
		headerCompactBackFn, headerCompactBackClickFn = oldCompactFn, oldCompactClickFn
		contactRelations = oldContactRelations
		e2eeBannerDismissed = oldE2EEDismissed
		muteBannerDismissed = oldMuteDismissed
		menuItems, menuMeta = oldMenuItems, oldMenuMeta
		modalTitle, modalText, modalAction = oldModalTitle, oldModalText, oldModalAction
		toast, toastUntil = oldToast, oldToastUntil
		focus, findText, findPreedit = oldFocus, oldFindText, oldFindPreedit
		compactShowChat = oldCompactShowChat
		rightPanel = oldRP
		_ = pollPeerHeaderDirty()
		resetPeerHeaderCaches()
		resetThreadPolicies()
		resetChatHeaderRects()
		clearTooltipHover()
	})
}

func countVisiblePixels(im *image.RGBA) int {
	if im == nil {
		return 0
	}
	b := im.Bounds()
	n := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := im.RGBAAt(x, y)
			if c.A > 0 {
				n++
			}
		}
	}
	return n
}

func TestHeaderP4PCAssetsAllEmbedded57(t *testing.T) {
	requireLocalAsset(t, "pc/light.png")
	names := allEmbeddedPCAssetNames()
	if len(names) < 57 {
		t.Fatalf("expected >= 57 embedded assets/pc/* files, got %d", len(names))
	}
	for _, name := range names {
		im, ok := loadPCAssetRGBA(name, 32, 32)
		if !ok || im == nil {
			t.Fatalf("loadPCAssetRGBA(%q, 32, 32) failed", name)
		}
		if im.Bounds().Dx() != 32 || im.Bounds().Dy() != 32 {
			t.Fatalf("loadPCAssetRGBA(%q) got bounds %v, want 32x32", name, im.Bounds())
		}
		if vis := countVisiblePixels(im); vis == 0 {
			t.Fatalf("loadPCAssetRGBA(%q) rasterized 0 visible pixels", name)
		}
		// Verify bare stem lookup (without .svg/.png extension) works too.
		stem := strings.TrimSuffix(strings.TrimSuffix(name, ".svg"), ".png")
		imStem, okStem := loadPCAssetRGBA(stem, 24, 24)
		if !okStem || imStem == nil || countVisiblePixels(imStem) == 0 {
			t.Fatalf("loadPCAssetRGBA stem %q failed", stem)
		}
	}

	// Verify Verified_24_Filled.svg renders gold #F59300 rosette + white checkmark.
	verIm, ok := loadPCAssetRGBA("Verified_24_Filled", 24, 24)
	if !ok || verIm == nil {
		t.Fatal("Verified_24_Filled failed to load")
	}
	goldPixels, whitePixels := 0, 0
	for y := 0; y < 24; y++ {
		for x := 0; x < 24; x++ {
			c := verIm.RGBAAt(x, y)
			if c.A > 200 && c.R > 210 && c.G > 110 && c.G < 180 && c.B < 40 {
				goldPixels++
			}
			if c.A > 200 && c.R > 235 && c.G > 235 && c.B > 235 {
				whitePixels++
			}
		}
	}
	if goldPixels < 20 || whitePixels < 15 {
		t.Fatalf("Verified_24_Filled missing gold/white rosette pixels: gold=%d white=%d", goldPixels, whitePixels)
	}

	// Verify e2ee-lock.svg (<pattern> + <use> + base64 PNG) renders rich non-empty pixels.
	e2eeIm, ok := loadPCAssetRGBA("e2ee-lock", 40, 40)
	if !ok || e2eeIm == nil || countVisiblePixels(e2eeIm) < 400 {
		t.Fatalf("e2ee-lock.svg pattern PNG rasterization failed: ok=%v vis=%d", ok, countVisiblePixels(e2eeIm))
	}

	// Verify fill-rule="evenodd" hollow ring on media-auto-downloading.svg (top-left of inner ring must be empty).
	dlIm, ok := loadPCAssetRGBA("media-auto-downloading", 34, 34)
	if !ok || dlIm == nil {
		t.Fatal("media-auto-downloading.svg failed")
	}
	// At (10, 12) in 34x34 (scaled 2x from 17x17 viewBox -> (5, 6), inside ring radius 6, outside arrow at x=6.6..10.6):
	if c := dlIm.RGBAAt(10, 12); c.A > 32 {
		t.Fatalf("evenodd hollow interior filled unexpectedly at (10,12): rgba=%+v", c)
	}

	// Verify unknown asset fails cleanly.
	if bad, ok := loadPCAssetRGBA("does-not-exist-asset", 24, 24); ok || bad != nil {
		t.Fatalf("expected missing asset to return nil, false; got %v, %v", bad, ok)
	}
}

func buttonKinds(btns []headerActionBtn) []headerActionKind {
	out := make([]headerActionKind, len(btns))
	for i, b := range btns {
		out[i] = b.kind
	}
	return out
}

func sameKinds(a, b []headerActionKind) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestHeaderP4ActionButtonsMatrixAll7Types(t *testing.T) {
	saveAndResetHeaderP4TestState(t)
	live = true
	online = &network{}

	rows := []inbox.Row{
		{ID: "u101", Name: "Bạn Thân", Direct: true, Friend: true},
		{ID: "u102", Name: "Người Lạ", Direct: true, Friend: false},
		{ID: "201", Name: "Nhóm Nhỏ", Direct: false, Members: 12},
		{ID: "202", Name: "Nhóm Lớn", Direct: false, Members: 35},
		{ID: "203", Name: "Cộng Đồng", Direct: false, Members: 10, IsCommunity: true},
		{ID: "u104", Name: "Official Account", Direct: true, Friend: false, IsOA: true, OAVerified: true},
		{ID: "u105", Name: "Bị Chặn", Direct: true, Friend: false, Blocked: true},
		{ID: "204", Name: "Nhóm Đã Rời", Direct: false, Members: 8, Left: true},
		{ID: "u106", Name: "Zalo Bot", Direct: true, Friend: false},
		{ID: "u999", Name: "Cloud của tôi", Direct: true, Friend: true},
	}
	setPeerHeaderMeta("106", peerHeaderMeta{IsBot: true})

	groups = &groupView{rows: rows}
	people = make([]thread, len(rows))
	for i, r := range rows {
		people[i] = thread{name: r.Name, count: r.Members}
	}

	const right = 900
	cases := []struct {
		name      string
		slot      int
		wantKinds []headerActionKind
		wantAddIc string
	}{
		{"1-1 Friend", 0, []headerActionKind{hdrActInfo, hdrActSearch, hdrActVideoCall, hdrActVoiceCall}, ""},
		{"1-1 Stranger", 1, []headerActionKind{hdrActInfo, hdrActSearch}, ""},
		{"Group <= 20", 2, []headerActionKind{hdrActInfo, hdrActSearch, hdrActVideoCall, hdrActAddMember}, "Group_Create_24_Line"},
		{"Group > 20", 3, []headerActionKind{hdrActInfo, hdrActSearch, hdrActAddMember}, "Group_Create_24_Line"},
		{"Community", 4, []headerActionKind{hdrActInfo, hdrActSearch, hdrActAddMember}, "Community_Create_24_Line"},
		{"Official Account", 5, []headerActionKind{hdrActInfo, hdrActSearch}, ""},
		{"Blocked 1-1", 6, []headerActionKind{hdrActInfo, hdrActSearch}, ""},
		{"Left Group", 7, []headerActionKind{hdrActInfo}, ""},
		{"Zalo Bot", 8, []headerActionKind{hdrActInfo, hdrActSearch}, ""},
		{"Cloud của tôi", 9, []headerActionKind{hdrActInfo, hdrActSearch}, ""},
	}
	for _, tc := range cases {
		btns := headerActionButtons(tc.slot, right)
		got := buttonKinds(btns)
		if !sameKinds(got, tc.wantKinds) {
			t.Fatalf("%s: got button kinds %v, want %v", tc.name, got, tc.wantKinds)
		}
		// Verify exact 36px pitch & 32x32 geometry right-to-left starting at right-32.
		for idx, btn := range btns {
			wantCX := right - 32 - idx*36
			if btn.cx != wantCX || btn.rect.W != 32 || btn.rect.H != 32 {
				t.Fatalf("%s btn[%d]: cx=%d (want %d) rect=%+v", tc.name, idx, btn.cx, wantCX, btn.rect)
			}
			if btn.kind == hdrActAddMember && tc.wantAddIc != "" && btn.icon != tc.wantAddIc {
				t.Fatalf("%s AddMember icon=%q, want %q", tc.name, btn.icon, tc.wantAddIc)
			}
		}
	}

	// Active call disables Voice & Video call buttons with exact tooltip.
	activeCall = &callState{}
	friendBtns := headerActionButtons(0, right)
	for _, b := range friendBtns {
		if b.kind == hdrActVoiceCall || b.kind == hdrActVideoCall {
			if !b.disabled || b.tooltip != "Bạn đang ở trong một cuộc gọi khác" {
				t.Fatalf("activeCall must disable call button: %+v", b)
			}
		}
	}
}

func TestHeaderP4ClickRoutingAndSearchInfoMutualExclusion(t *testing.T) {
	saveAndResetHeaderP4TestState(t)
	installHeadlessDrawStub(t)
	live = true
	online = &network{}
	rows := []inbox.Row{
		{ID: "301", Name: "Nhóm Dev", Direct: false, Members: 15},
		{ID: "u302", Name: "Người Lạ", Direct: true, Friend: false},
		{ID: "u999", Name: "Cloud của tôi", Direct: true, Friend: true},
	}
	setStrangerMutualGroupsCount("302", 3)
	groups = &groupView{rows: rows}
	people = []thread{
		{name: "Nhóm Dev", count: 15},
		{name: "Người Lạ", count: 0},
		{name: "Cloud của tôi", count: 0},
	}

	// 1. Group header: Search <-> Right Panel mutual exclusion + Members click -> rpMembers.
	selected = 0
	infoOpen = true
	drawChatHeaderV2(navEnd, titleH, split()-navEnd, headerH)
	if hdrMemberRect.W == 0 || hdrLabelRect.W == 0 {
		t.Fatalf("expected non-empty hdrMemberRect (%+v) and hdrLabelRect (%+v)", hdrMemberRect, hdrLabelRect)
	}
	// Label rect must NOT overlap member rect.
	if hdrLabelRect.X < hdrMemberRect.X+hdrMemberRect.W {
		t.Fatalf("hdrLabelRect overlaps hdrMemberRect: member=%+v label=%+v", hdrMemberRect, hdrLabelRect)
	}

	findAction := func(k headerActionKind) headerActionBtn {
		for _, b := range hdrActionRects {
			if b.kind == k {
				return b
			}
		}
		t.Fatalf("header action kind %v not found in %+v", k, hdrActionRects)
		return headerActionBtn{}
	}
	searchBtn := findAction(hdrActSearch)
	// Clicking Search closes infoOpen and remembers wasInfoOpenBeforeSearch.
	if !chatHeaderClick(searchBtn.cx, searchBtn.cy) {
		t.Fatal("chatHeaderClick on Search returned false")
	}
	if !searchInChat || infoOpen || !wasInfoOpenBeforeSearch {
		t.Fatalf("expected searchInChat=true, infoOpen=false, wasInfo=true; got %v %v %v", searchInChat, infoOpen, wasInfoOpenBeforeSearch)
	}
	// Redraw with expanded chat pane (infoOpen=false) and click Search again -> toggles OFF and restores infoOpen!
	drawChatHeaderV2(navEnd, titleH, split()-navEnd, headerH)
	searchBtn = findAction(hdrActSearch)
	if !chatHeaderClick(searchBtn.cx, searchBtn.cy) {
		t.Fatal("second chatHeaderClick on Search returned false")
	}
	if searchInChat || !infoOpen {
		t.Fatalf("expected searchInChat=false and restored infoOpen=true; got %v %v", searchInChat, infoOpen)
	}
	// Opening Search then clicking Info closes Search and opens Info.
	drawChatHeaderV2(navEnd, titleH, split()-navEnd, headerH)
	searchBtn = findAction(hdrActSearch)
	chatHeaderClick(searchBtn.cx, searchBtn.cy)
	drawChatHeaderV2(navEnd, titleH, split()-navEnd, headerH)
	infoBtn := findAction(hdrActInfo)
	chatHeaderClick(infoBtn.cx, infoBtn.cy)
	if searchInChat || !infoOpen {
		t.Fatalf("clicking Info must close Search and open Info; got search=%v info=%v", searchInChat, infoOpen)
	}

	// Clicking N thành viên opens docked rpMembers (NOT modal).
	infoOpen = false
	drawChatHeaderV2(navEnd, titleH, split()-navEnd, headerH)
	if !chatHeaderClick(int(hdrMemberRect.X)+4, int(hdrMemberRect.Y)+4) {
		t.Fatal("chatHeaderClick on hdrMemberRect returned false")
	}
	if !infoOpen || rightPanel.current() != rpMembers {
		t.Fatalf("clicking member count must open docked rpMembers; got infoOpen=%v screen=%v", infoOpen, rightPanel.current())
	}

	// 2. Stranger header: mutual groups click -> rpMutualGroups; blank call area -> zero ghost hitbox!
	selected = 1
	infoOpen = false
	drawChatHeaderV2(navEnd, titleH, split()-navEnd, headerH)
	if len(hdrActionRects) != 2 {
		t.Fatalf("stranger must have exactly 2 header buttons, got %d", len(hdrActionRects))
	}
	if hdrMemberRect.W == 0 || !hdrMemberIsMut {
		t.Fatalf("stranger with 3 mutual groups must expose clickable hdrMemberRect: %+v", hdrMemberRect)
	}
	chatHeaderClick(int(hdrMemberRect.X)+4, int(hdrMemberRect.Y)+4)
	if !infoOpen || rightPanel.current() != rpMutualGroups {
		t.Fatalf("clicking stranger mutual groups must open rpMutualGroups; got infoOpen=%v screen=%v", infoOpen, rightPanel.current())
	}

	// 3. Cloud của tôi header: clicking blank area where Call/AddMember sit on Friend/Group must be a no-op (zero ghost hitboxes!).
	selected = 2
	infoOpen = false
	searchInChat = false
	social = nil
	activeCall = nil
	drawChatHeaderV2(navEnd, titleH, split()-navEnd, headerH)
	if len(hdrActionRects) != 2 {
		t.Fatalf("Cloud header must have exactly 2 buttons, got %d", len(hdrActionRects))
	}
	cloudRight := split()
	for _, ghostX := range []int{cloudRight - 104, cloudRight - 140, cloudRight - 176} {
		chatHeaderClick(ghostX, titleH+headerH/2)
		if infoOpen || searchInChat || social != nil || activeCall != nil {
			t.Fatalf("Cloud ghost hitbox triggered at x=%d: info=%v search=%v social=%v call=%v", ghostX, infoOpen, searchInChat, social != nil, activeCall != nil)
		}
	}

	// 4. Compact back button visibility & click.
	backClicked := false
	headerCompactBackFn = func() bool { return true }
	headerCompactBackClickFn = func() { backClicked = true }
	W = 700
	drawChatHeaderV2(navW, titleH, W-navW, headerH)
	if hdrBackRect.W == 0 {
		t.Fatal("expected compact hdrBackRect when compact back enabled")
	}
	chatHeaderClick(int(hdrBackRect.X)+4, int(hdrBackRect.Y)+4)
	if !backClicked {
		t.Fatal("clicking hdrBackRect did not invoke compact back callback")
	}
}

func TestHeaderP4PresenceFormattingAndBlockedTracking(t *testing.T) {
	saveAndResetHeaderP4TestState(t)
	now := time.Date(2026, 12, 18, 15, 0, 0, 0, time.Local)

	setPeerPresence("u501", true, 0)
	if txt, on := formatPeerPresence("u501", now); txt != "Vừa truy cập" || !on {
		t.Fatalf("online=true: got (%q, %v)", txt, on)
	}
	setPeerPresence("u502", false, now.Add(-2*time.Minute).UnixMilli())
	if txt, on := formatPeerPresence("u502", now); txt != "Vừa truy cập" || !on {
		t.Fatalf("<=3m: got (%q, %v)", txt, on)
	}
	setPeerPresence("u503", false, now.Add(-15*time.Minute).UnixMilli())
	if txt, on := formatPeerPresence("u503", now); txt != "Truy cập 15 phút trước" || on {
		t.Fatalf("15m: got (%q, %v)", txt, on)
	}
	setPeerPresence("u504", false, now.Add(-5*time.Hour).UnixMilli())
	if txt, on := formatPeerPresence("u504", now); txt != "Truy cập 5 giờ trước" || on {
		t.Fatalf("5h: got (%q, %v)", txt, on)
	}
	setPeerPresence("u505", false, time.Date(2026, 12, 17, 10, 0, 0, 0, time.Local).UnixMilli())
	if txt, on := formatPeerPresence("u505", now); txt != "Truy cập hôm qua" || on {
		t.Fatalf("yesterday: got (%q, %v)", txt, on)
	}
	setPeerPresence("u506", false, time.Date(2026, 12, 5, 10, 0, 0, 0, time.Local).UnixMilli())
	if txt, on := formatPeerPresence("u506", now); txt != "Truy cập 5/12/2026" || on {
		t.Fatalf("older date: got (%q, %v)", txt, on)
	}

	// Blocked user suppresses presence completely.
	contactRelations.setBlocked("501", true)
	if txt, on := formatPeerPresence("u501", now); txt != "" || on {
		t.Fatalf("blocked peer must hide presence, got (%q, %v)", txt, on)
	}

	// pollPeerHeaderDirty reports true once and atomically resets.
	peerHeaderDirty.Store(true)
	if !pollPeerHeaderDirty() {
		t.Fatal("expected pollPeerHeaderDirty() == true after Store(true)")
	}
	if pollPeerHeaderDirty() {
		t.Fatal("expected pollPeerHeaderDirty() == false on second call")
	}
}

func TestHeaderP4CompactModeTimelineLeftAlignment(t *testing.T) {
	saveAndResetHeaderP4TestState(t)
	installHeadlessDrawStub(t)
	W, H = 760, 720
	compactShowChat = true
	groups = &groupView{
		rows: []inbox.Row{
			{ID: "g901", Name: "Nhóm Compact", Direct: false, Members: 4},
		},
		page: []inbox.Message{
			{ID: "m1", UID: "u2", Sender: "Lan", Plain: true, Text: "Xin chào ở chế độ thu gọn", At: time.Now().UnixMilli()},
		},
	}
	people = []thread{{name: "Nhóm Compact", count: 4}}
	selected = 0
	replyTo = &groups.page[0]
	defer func() { replyTo = nil }()

	groups.drawChat(split(), H-composerH)
	drawComposerHeading(chatLeft(), split(), H-composerHeight()+composerToolH)
	if len(hits) == 0 {
		t.Fatal("expected message bubble hit in compact mode")
	}
	if hits[0].x >= navEnd {
		t.Fatalf("compact mode incoming bubble x=%d must align to chatLeft()=%d, not navEnd=%d", hits[0].x, chatLeft(), navEnd)
	}
	if int(timelineReplyRect.X) != chatLeft() {
		t.Fatalf("compact mode reply banner X=%d must equal chatLeft()=%d", timelineReplyRect.X, chatLeft())
	}
}

func TestHeaderP4BannerStackPriorityMax2(t *testing.T) {
	saveAndResetHeaderP4TestState(t)
	installHeadlessDrawStub(t)
	live = true
	online = &network{
		mutes:        map[model.ID]int64{"u601": time.Date(2026, 12, 18, 20, 30, 0, 0, time.Local).Unix()},
		isE2EEThread: func(id model.ID) bool { return id == "u601" },
	}
	groups = &groupView{
		rows: []inbox.Row{
			{ID: "u601", Name: "Người Lạ", Direct: true, Friend: false, Muted: true, Blocked: false},
		},
		board: []inbox.Message{
			{ID: "m1", Sender: "A", Text: "Pin 1"},
		},
	}
	people = []thread{{name: "Người Lạ"}}
	selected = 0

	// 1. Pin + Stranger + E2EE + Mute -> strictly capped at max_num=2: [Pin, Stranger].
	got := computeChatBanners(groups)
	if len(got) != 2 || got[0] != bannerPinTopic || got[1] != bannerStranger {
		t.Fatalf("expected [Pin, Stranger], got %v", got)
	}

	// 2. Blocked takes priority over Stranger (never shows Stranger when Blocked).
	groups.rows[0].Blocked = true
	got = computeChatBanners(groups)
	if len(got) != 2 || got[0] != bannerPinTopic || got[1] != bannerBlocked {
		t.Fatalf("expected [Pin, Blocked], got %v", got)
	}

	// 3. No Pin + Unblocked Stranger + E2EE + Mute -> [Stranger, E2EE].
	groups.rows[0].Blocked = false
	groups.board = nil
	got = computeChatBanners(groups)
	if len(got) != 2 || got[0] != bannerStranger || got[1] != bannerE2EE {
		t.Fatalf("expected [Stranger, E2EE], got %v", got)
	}

	// 4. Dismiss E2EE via clicking the banner close button -> Mute promoted into slot 2 -> [Stranger, Mute].
	tp := currentTimelinePalette()
	drawChatBannerStack(groups, 900, tp, -1, -1, false)
	clickedDismiss := false
	for _, h := range timelineBannerHits {
		if h.kind == "e2ee:dismiss" {
			if !timelineBannerOrPinClick(int(h.r.X)+4, int(h.r.Y)+4) {
				t.Fatal("clicking e2ee:dismiss hit returned false")
			}
			clickedDismiss = true
			break
		}
	}
	if !clickedDismiss || !e2eeBannerDismissed["u601"] {
		t.Fatalf("expected e2ee:dismiss button click to dismiss E2EE banner; clicked=%v dismissed=%v", clickedDismiss, e2eeBannerDismissed["u601"])
	}
	got = computeChatBanners(groups)
	if len(got) != 2 || got[0] != bannerStranger || got[1] != bannerMute {
		t.Fatalf("expected [Stranger, Mute] after E2EE dismiss, got %v", got)
	}

	// 5. Timed mute message formats HH:mm; permanent mute (-1) shows "cho đến khi mở lại".
	if msg := muteBannerMessage(groups.rows[0]); !strings.Contains(msg, "20:30") {
		t.Fatalf("timed mute message missing 20:30: %q", msg)
	}
	online.mutes["u601"] = -1
	if msg := muteBannerMessage(groups.rows[0]); !strings.Contains(msg, "cho đến khi mở lại") {
		t.Fatalf("permanent mute message mismatch: %q", msg)
	}

	// 6. Clicking Blocked banner "Bỏ chặn" unblocks peer cleanly (offline/headless).
	online = nil
	groups.rows[0].Blocked = true
	contactRelations.setBlocked("601", true)
	drawChatBannerStack(groups, 900, tp, -1, -1, false)
	clickedUnblock := false
	for _, h := range timelineBannerHits {
		if strings.Contains(h.kind, "Bỏ chặn") {
			timelineBannerOrPinClick(int(h.r.X)+4, int(h.r.Y)+4)
			clickedUnblock = true
			break
		}
	}
	if !clickedUnblock || contactRelations.isBlocked("601") {
		t.Fatalf("clicking Blocked banner Bỏ chặn failed: clicked=%v stillBlocked=%v", clickedUnblock, contactRelations.isBlocked("601"))
	}
}

func TestHeaderP4PinnedBarSplitRectsDropdownAndTopicMenu(t *testing.T) {
	saveAndResetHeaderP4TestState(t)
	installHeadlessDrawStub(t)
	live = false
	groups = &groupView{
		rows: []inbox.Row{
			{ID: "g700", Name: "Nhóm QA", Direct: false, Members: 8},
		},
		board: []inbox.Message{
			{ID: "p1", TopicID: "t1", Sender: "An", Text: "Lịch họp thứ 6"},
			{ID: "p2", TopicID: "t2", Sender: "Bình", Text: "Danh sách kiểm thử"},
			{ID: "p3", TopicID: "t3", Sender: "Chi", Text: "Bản phát hành v4"},
		},
	}
	people = []thread{{name: "Nhóm QA", count: 8}}
	selected = 0
	tp := currentTimelinePalette()

	// Multi-pin single bar must record 3 non-overlapping split hit rects.
	drawChatBannerStack(groups, 900, tp, -1, -1, false)
	if timelinePinRect.Y != top || timelinePinRect.H != timelinePinBannerH {
		t.Fatalf("expected timelinePinRect Y=%d H=%d, got %+v", top, timelinePinBannerH, timelinePinRect)
	}
	if pinBodyRect.W <= 0 || pinExpandRect.W <= 0 || pinMoreRect.W <= 0 {
		t.Fatalf("expected all 3 split pin hit rects non-empty: body=%+v expand=%+v more=%+v", pinBodyRect, pinExpandRect, pinMoreRect)
	}
	if pinBodyRect.X+pinBodyRect.W > pinExpandRect.X || pinExpandRect.X+pinExpandRect.W > pinMoreRect.X {
		t.Fatalf("split pin rects overlap: body=%+v expand=%+v more=%+v", pinBodyRect, pinExpandRect, pinMoreRect)
	}

	// Clicking +2 ghim toggles pinOpen = true.
	if !timelineBannerOrPinClick(int(pinExpandRect.X)+4, int(pinExpandRect.Y)+4) || !pinOpen {
		t.Fatalf("clicking pinExpandRect must set pinOpen=true")
	}

	// Render expanded .topic-board-details dropdown.
	drawExpandedPinDropdown(groups, 900, H-composerH, -1, -1, false)
	if len(pinDropRows) != 3 || pinCollapseRect.W == 0 || pinBoardFooterRect.W == 0 || pinScrimRect.W == 0 {
		t.Fatalf("expanded pin dropdown incomplete: rows=%d collapse=%+v footer=%+v scrim=%+v", len(pinDropRows), pinCollapseRect, pinBoardFooterRect, pinScrimRect)
	}

	// Right-click on row 2 (idx > 0) opens dedicated topic menu WITH "Đưa lên đầu" and danger "Bỏ ghim".
	row2 := pinDropRows[2]
	if !timelinePinRightClick(int(row2.bodyRect.X)+10, int(row2.bodyRect.Y)+10) {
		t.Fatal("timelinePinRightClick on expanded row 2 returned false")
	}
	hasMoveTop, hasCopy, hasBoard, hasUnpinDanger := false, false, false, false
	for i, it := range menuItems {
		switch it.label {
		case "Đưa lên đầu":
			hasMoveTop = true
		case "Copy":
			hasCopy = true
		case "Mở bảng tin nhóm":
			hasBoard = true
		case "Bỏ ghim":
			if i < len(menuMeta) && menuMeta[i].danger {
				hasUnpinDanger = true
			}
		}
	}
	if !hasMoveTop || !hasCopy || !hasBoard || !hasUnpinDanger {
		t.Fatalf("topic menu for idx=2 missing items: moveTop=%v copy=%v board=%v unpinDanger=%v", hasMoveTop, hasCopy, hasBoard, hasUnpinDanger)
	}
	closeMenu()

	// Move idx 2 to top -> "p3" becomes index 0.
	movePinnedTopicToTop(0, 2)
	if groups.board[0].ID != "p3" {
		t.Fatalf("movePinnedTopicToTop failed: board[0]=%q, want p3", groups.board[0].ID)
	}

	// Right-click on row 0 must NOT include "Đưa lên đầu".
	row0 := pinDropRows[0]
	timelinePinRightClick(int(row0.bodyRect.X)+10, int(row0.bodyRect.Y)+10)
	for _, it := range menuItems {
		if it.label == "Đưa lên đầu" {
			t.Fatal("row 0 topic menu must not include 'Đưa lên đầu'")
		}
	}
	closeMenu()

	// Collapse via Thu gọn button.
	if !timelineBannerOrPinClick(int(pinCollapseRect.X)+4, int(pinCollapseRect.Y)+4) || pinOpen {
		t.Fatal("clicking pinCollapseRect must collapse pinOpen")
	}

	// Re-open and collapse via scrim click outside dropdown.
	pinOpen = true
	drawExpandedPinDropdown(groups, 900, H-composerH, -1, -1, false)
	if !timelineBannerOrPinClick(int(pinScrimRect.X)+20, int(pinDropdownRect.Y+pinDropdownRect.H)+40) || pinOpen {
		t.Fatal("clicking scrim outside dropdown must collapse pinOpen")
	}

	// Re-open and collapse via Esc.
	pinOpen = true
	if !timelinePinEsc() || pinOpen {
		t.Fatal("timelinePinEsc must collapse pinOpen")
	}
}

func TestHeaderP4HoverTooltip400msDwellAndClamp(t *testing.T) {
	saveAndResetHeaderP4TestState(t)
	t0 := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	anchor := rr(W-24, titleH+18, 32, 32)

	setTooltipHover("hdr:info", "Thông tin hội thoại", anchor, t0)
	if _, _, ok := tooltipVisibleAt(t0.Add(399 * time.Millisecond)); ok {
		t.Fatal("tooltip must not appear before 400ms dwell")
	}
	// Moving inside same target key preserves original dwell timestamp.
	setTooltipHover("hdr:info", "Thông tin hội thoại", anchor, t0.Add(350*time.Millisecond))
	if text, _, ok := tooltipVisibleAt(t0.Add(400 * time.Millisecond)); !ok || text != "Thông tin hội thoại" {
		t.Fatalf("tooltip must appear at 400ms dwell: ok=%v text=%q", ok, text)
	}
	// Switching to a new target key resets dwell timer.
	setTooltipHover("hdr:search", "Tìm kiếm tin nhắn", anchor, t0.Add(410*time.Millisecond))
	if _, _, ok := tooltipVisibleAt(t0.Add(600 * time.Millisecond)); ok {
		t.Fatal("switching tooltip key must reset 400ms dwell timer")
	}
	if _, _, ok := tooltipVisibleAt(t0.Add(820 * time.Millisecond)); !ok {
		t.Fatal("new tooltip key must appear after 400ms")
	}

	// Clamping to window bounds near right/bottom edges.
	tr := computeTooltipRect("Thông tin hội thoại", rr(W-10, H-10, 32, 32))
	if int(tr.X) < 6 || int(tr.X+tr.W) > W-6 || int(tr.Y) < titleH+4 || int(tr.Y+tr.H) > H-6 {
		t.Fatalf("tooltip rect escaped window bounds (W=%d H=%d): %+v", W, H, tr)
	}
}

func TestHeaderP4SDLLiveAssetAndHeaderRender(t *testing.T) {
	if os.Getenv("TEST_GPU") == "" {
		t.Skip("SDL scenario")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	initSDL(true)
	defer shutdown()
	saveAndResetHeaderP4TestState(t)

	// Render PC assets into real SDL textures (typ=16) and verify cache creation + eviction.
	if !drawPCAsset("Verified_24_Filled", 10, 10, 16, 16) {
		t.Fatal("drawPCAsset(Verified_24_Filled) failed on live SDL renderer")
	}
	if !drawPCAsset("e2ee-lock", 30, 10, 40, 40) {
		t.Fatal("drawPCAsset(e2ee-lock) failed on live SDL renderer")
	}
	foundTyp16 := 0
	for k := range textures {
		if k.typ == pcAssetTexType {
			foundTyp16++
		}
	}
	if foundTyp16 < 2 {
		t.Fatalf("expected >=2 typ=16 cached PC asset textures, got %d", foundTyp16)
	}
	evictPCAssetTextures(1)
	remainingTyp16 := 0
	for k := range textures {
		if k.typ == pcAssetTexType {
			remainingTyp16++
		}
	}
	if remainingTyp16 != 1 {
		t.Fatalf("evictPCAssetTextures(1) left %d textures, want 1", remainingTyp16)
	}

	// Render full Chat Header V2 + Banner Stack + Expanded Pin Dropdown + Hover Tooltip on live SDL2.
	live = true
	online = &network{
		isE2EEThread: func(id model.ID) bool { return id == "u801" },
	}
	groups = &groupView{
		rows: []inbox.Row{
			{ID: "u801", Name: "OA Verified", Direct: true, Friend: false, IsOA: true, OAVerified: true, IsE2EE: true},
		},
		board: []inbox.Message{
			{ID: "m1", TopicID: "t1", Sender: "OA", Text: "Thông báo quan trọng"},
			{ID: "m2", TopicID: "t2", Sender: "OA", Text: "Cập nhật phiên bản mới"},
		},
	}
	people = []thread{{name: "OA Verified"}}
	selected = 0
	drawChatHeaderV2(navEnd, titleH, W-navEnd, headerH)
	tp := currentTimelinePalette()
	drawChatBannerStack(groups, W, tp, -1, -1, false)
	pinOpen = true
	drawExpandedPinDropdown(groups, W, H-composerH, -1, -1, false)
	t0 := time.Now().Add(-500 * time.Millisecond)
	setTooltipHover("hdr:info", "Thông tin hội thoại", hdrActionRects[0].rect, t0)
	drawHoverTooltip(time.Now())
}
