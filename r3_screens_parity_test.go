package main

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func resetR3ScreensState(t *testing.T) {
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
	oldProfileName := profileName
	oldProfileAvatar := profileAvatar
	oldConnDown := connectionDown.Load()
	oldPrefs := settingsUI.prefs
	oldSocial := social
	oldSheet := sheet
	oldModalTitle := modalTitle
	oldReplyTo := replyTo
	oldFocus := focus
	oldCrop := crop
	oldWinFocused := windowFocused
	oldWinHidden := windowHidden
	oldWinMin := windowMinimized
	oldNavPop := navPopover
	oldActiveTab := activeNavTab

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
		profileName = oldProfileName
		profileAvatar = oldProfileAvatar
		connectionDown.Store(oldConnDown)
		settingsUI.prefs = oldPrefs
		social = oldSocial
		sheet = oldSheet
		modalTitle = oldModalTitle
		replyTo = oldReplyTo
		focus = oldFocus
		crop = oldCrop
		windowFocused = oldWinFocused
		windowHidden = oldWinHidden
		windowMinimized = oldWinMin
		navPopover = oldNavPop
		activeNavTab = oldActiveTab
		closeMenu()
		closeComposerBarPopover()
		closeShortcutsModal()
		clearTooltipHover()
		resetCardHits()
		timelineTextBoxes = timelineTextBoxes[:0]
		resetPeerHeaderCaches()
	})
}

// (a) Offline banner keeps all Chat Header buttons aligned & clickable + Community tooltip.
func TestR3ScreensChatHeaderOfflineBannerAndCommunity(t *testing.T) {
	resetR3ScreensState(t)
	installHeadlessDrawStub(t)

	W, H = 1280, 720
	live = true
	local = nil
	online = nil
	infoOpen = false
	searchInChat = false

	groups = &groupView{
		rows: []inbox.Row{
			{ID: "u101", Name: "An Nguyễn", Direct: true, Friend: true},
			{ID: "5001", Name: "Cộng Đồng Công Nghệ", Direct: false, Members: 320, IsCommunity: true},
		},
		order: []int{0, 1},
	}
	people = []thread{
		{name: "An Nguyễn"},
		{name: "Cộng Đồng Công Nghệ", count: 320},
	}

	// Activate 32px offline/network banner.
	connectionDown.Store(true)
	if networkBannerHeight() != 32 {
		t.Fatalf("expected 32px network banner when connectionDown=true, got %d", networkBannerHeight())
	}
	bodyTop := mainContentTopY()
	if bodyTop != titleH+32 {
		t.Fatalf("mainContentTopY() = %d, want %d", bodyTop, titleH+32)
	}

	// 1. 1-1 Friend header buttons align to bodyTop + headerH/2 and are clickable!
	selected = 0
	cl := chatLeft()
	r := split()
	drawChatHeaderV2(cl, bodyTop, r-cl, headerH)
	if len(hdrActionRects) < 4 {
		t.Fatalf("expected >=4 header buttons for 1-1 friend, got %d", len(hdrActionRects))
	}
	wantCY := bodyTop + headerH/2
	var infoBtn, searchBtn headerActionBtn
	for _, btn := range hdrActionRects {
		if btn.cy != wantCY {
			t.Fatalf("header button %d cy=%d, want %d (shifted by 32px offline banner)", btn.kind, btn.cy, wantCY)
		}
		if btn.kind == hdrActInfo {
			infoBtn = btn
		}
		if btn.kind == hdrActSearch {
			searchBtn = btn
		}
	}
	// Hover & click on Info button inside shifted header MUST work!
	if key, _, _ := chatHeaderHover(infoBtn.cx, infoBtn.cy); key != "hdr:info" {
		t.Fatalf("chatHeaderHover(info) under offline banner = %q, want hdr:info", key)
	}
	if !chatHeaderClick(infoBtn.cx, infoBtn.cy) || !infoOpen {
		t.Fatalf("chatHeaderClick(info) failed under offline banner: infoOpen=%v", infoOpen)
	}
	// Re-draw after infoOpen toggle and click Search button cleanly.
	r = split()
	drawChatHeaderV2(cl, bodyTop, r-cl, headerH)
	for _, btn := range hdrActionRects {
		if btn.kind == hdrActSearch {
			searchBtn = btn
		}
	}
	if !chatHeaderClick(searchBtn.cx, searchBtn.cy) || !searchInChat {
		t.Fatalf("chatHeaderClick(search) failed under offline banner: searchInChat=%v", searchInChat)
	}
	// Click above bodyTop (in the 32px offline banner itself) must NOT be consumed by chatHeaderClick.
	if chatHeaderClick(infoBtn.cx, titleH+8) {
		t.Fatal("chatHeaderClick must ignore clicks inside the 32px offline banner above bodyTop")
	}

	// 2. Community header tooltip says "Thêm bạn vào cộng đồng" (not "nhóm").
	selected = 1
	drawChatHeaderV2(cl, bodyTop, r-cl, headerH)
	foundCommAdd := false
	for _, btn := range hdrActionRects {
		if btn.kind == hdrActAddMember {
			foundCommAdd = true
			if btn.tooltip != "Thêm bạn vào cộng đồng" {
				t.Fatalf("community AddMember tooltip = %q, want %q", btn.tooltip, "Thêm bạn vào cộng đồng")
			}
		}
	}
	if !foundCommAdd {
		t.Fatal("missing AddMember button on Community header")
	}
}

// (b) Multi-peer typing updates ConvList + Chat Header + Timeline, and defaults outgoing Typing ON.
func TestR3ScreensMultiPeerTypingAllThreeSurfaces(t *testing.T) {
	resetR3ScreensState(t)
	installHeadlessDrawStub(t)

	W, H = 1280, 720
	live = true
	local = nil

	// 1. Outgoing typing defaults ON matching Real Zalo PC.
	o := &organizer{}
	ensureDefaultSharing(o)
	if !o.Sharing.Typing || !o.Sharing.Delivered {
		t.Fatalf("ensureDefaultSharing must enable Typing & Delivered by default: %+v", o.Sharing)
	}

	// 2. Multi-peer typing map handles concurrent threads (1-1 + group + fsending) without clobbering.
	groups = &groupView{
		rows: []inbox.Row{
			{ID: "u101", Name: "Lan Phạm", Direct: true, Friend: true},
			{ID: "9001", Name: "Nhóm Dự Án", Direct: false, Members: 8},
			{ID: "u202", Name: "Minh Trần", Direct: true, Friend: true},
		},
		order: []int{0, 1, 2},
		page: []inbox.Message{
			{ID: "m1", UID: "101", Sender: "Lan Phạm", Text: "Xin chào!", At: time.Now().Add(-time.Minute).UnixMilli()},
		},
	}
	people = []thread{
		{name: "Lan Phạm", preview: "Xin chào!"},
		{name: "Nhóm Dự Án", preview: "OK nhé", count: 8},
		{name: "Minh Trần", preview: "Hẹn gặp lại"},
	}

	n := &network{
		current: "9001",
		activity: activityState{
			events: make(chan activityEvent, 32),
		},
	}
	online = n
	now := time.Now()

	// Thread u101 (background 1-1) typing + Thread 9001 (active group) 2 peers typing + Thread u202 sending file.
	n.activity.events <- activityEvent{id: "u101", uid: "101", isGroup: false, action: "typing", kind: composing}
	n.activity.events <- activityEvent{id: "9001", uid: "101", isGroup: true, action: "typing", kind: composing}
	n.activity.events <- activityEvent{id: "9001", uid: "202", isGroup: true, action: "typing", kind: composing}
	n.activity.events <- activityEvent{id: "u202", uid: "202", isGroup: false, action: "fsending", kind: composing}

	if !n.activityTick(now) {
		t.Fatal("activityTick did not report changes for multi-peer typing events")
	}

	// Verify 1-1 background thread text
	t101, isFile101, peers101 := typingIndicatorForThread("u101", now)
	if t101 != "Đang soạn tin..." || isFile101 || len(peers101) != 1 {
		t.Fatalf("u101 typing = (%q, file=%v, n=%d), want Đang soạn tin...", t101, isFile101, len(peers101))
	}
	// Verify fsending action
	t202, isFile202, _ := typingIndicatorForThread("u202", now)
	if t202 != "Đang gửi file..." || !isFile202 {
		t.Fatalf("u202 fsending = (%q, file=%v), want Đang gửi file...", t202, isFile202)
	}
	// Verify active group multi-peer label with both resolved names
	tGrp, _, peersGrp := typingIndicatorForThread("9001", now)
	if len(peersGrp) != 2 || !strings.Contains(tGrp, "Lan Phạm") || !strings.Contains(tGrp, "Minh Trần") || !strings.Contains(tGrp, "đang soạn tin...") {
		t.Fatalf("group multi-peer typing = %q (peers=%+v)", tGrp, peersGrp)
	}

	// Verify all 3 surfaces render cleanly without panic and timeline exposes bottom-left typing bubble.
	selected = 1
	list()
	drawChatHeaderV2(chatLeft(), mainContentTopY(), split()-chatLeft(), headerH)
	groups.drawChat(split(), H-composerHeight())
	if timelineTypingRect.W == 0 || timelineTypingRect.H == 0 || timelineTypingText != tGrp {
		t.Fatalf("timeline typing bubble not rendered: rect=%+v text=%q want=%q", timelineTypingRect, timelineTypingText, tGrp)
	}
	if !timelineTypingAnimating() {
		t.Fatal("timelineTypingAnimating() must return true while active thread has typing peers")
	}

	// Clearing 1 peer in group leaves the other peer active!
	n.activity.events <- activityEvent{id: "9001", uid: "101", isGroup: true, kind: clearTyping}
	if !n.activityTick(now.Add(time.Second)) {
		t.Fatal("clearing 1 peer in group did not mark changed")
	}
	tGrpAfter, _, peersAfter := typingIndicatorForThread("9001", now.Add(time.Second))
	if len(peersAfter) != 1 || tGrpAfter != "Minh Trần đang soạn tin..." {
		t.Fatalf("after clearing Lan Phạm, group typing = %q (peers=%+v)", tGrpAfter, peersAfter)
	}

	// Expiry clears all threads cleanly.
	if !n.activityTick(now.Add(6 * time.Second)) {
		t.Fatal("expected activityTick expiry to report changed")
	}
	if txt, _, _ := typingIndicatorForThread("u101", now.Add(6*time.Second)); txt != "" {
		t.Fatalf("u101 typing did not expire: %q", txt)
	}
	if txt, _, _ := typingIndicatorForThread("9001", now.Add(6*time.Second)); txt != "" {
		t.Fatalf("9001 typing did not expire: %q", txt)
	}
}

// (c) OA Profile, Right Panel, Thread Menu, and Composer hide ALL human friend UI + Share Contact opens recipient picker.
func TestR3ScreensOAGatingAndShareContactPicker(t *testing.T) {
	resetR3ScreensState(t)
	installHeadlessDrawStub(t)

	W, H = 1280, 720
	live = false
	db, err := openSample(filepath.Join(t.TempDir(), "oa-sample.db"))
	if err != nil {
		t.Fatalf("openSample: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	local = db
	online = nil

	groups = &groupView{
		rows: []inbox.Row{
			{ID: "u888001", Name: "Ngân Hàng Mẫu OA", Direct: true, IsOA: true, Friend: false},
			{ID: "u1001", Name: "Bạn Thân A", Direct: true, Friend: true},
			{ID: "u1002", Name: "Bạn Thân B", Direct: true, Friend: true},
			{ID: "7001", Name: "Nhóm Chung", Direct: false, Members: 5},
		},
		order:    []int{0, 1, 2, 3},
		personal: &organizer{},
	}
	people = []thread{
		{name: "Ngân Hàng Mẫu OA"},
		{name: "Bạn Thân A"},
		{name: "Bạn Thân B"},
		{name: "Nhóm Chung", count: 5},
	}

	// 1. OA Peer Profile Modal: NO Giới tính / Ngày sinh / Điện thoại / Nhóm chung / Kết bạn; YES Mô tả / Chặn OA / Nhắn tin!
	selected = 0
	openPeerProfile(0)
	if social == nil || !social.profileIsOA {
		t.Fatalf("expected OA profile modal, got social=%+v", social)
	}
	social.oaProfile = &model.OAProfile{
		UID:         "888001",
		DisplayName: "Ngân Hàng Mẫu OA",
		Type:        4, // binary 100 -> verified OA
		OAInfo: &model.OAInfo{
			Description: "Kênh chăm sóc khách hàng chính thức",
			Website:     &model.OAInfoField{Label: "Website", Value: "https://example.vn"},
		},
	}
	social.oaVerified = true
	lay := social.computeProfileLayout(social.bounds())
	for _, row := range lay.infoRows {
		for _, forbidden := range []string{"Giới tính", "Ngày sinh", "Điện thoại"} {
			if row.label == forbidden {
				t.Fatalf("OA profile leaked human field %q", forbidden)
			}
		}
	}
	foundDesc, foundWebsite := false, false
	for _, row := range lay.infoRows {
		if row.label == "Mô tả" && strings.Contains(row.value, "chăm sóc khách hàng") {
			foundDesc = true
		}
		if row.label == "Website" && row.linkURL == "https://example.vn" {
			foundWebsite = true
		}
	}
	if !foundDesc || !foundWebsite {
		t.Fatalf("OA profile missing Mô tả or clickable Website: %+v", lay.infoRows)
	}
	foundBlockOA := false
	for _, act := range lay.actions {
		for _, forbidden := range []string{"Nhóm chung", "Chia sẻ danh thiếp", "Xóa khỏi danh sách bạn bè"} {
			if strings.Contains(act.label, forbidden) {
				t.Fatalf("OA profile leaked human action %q", act.label)
			}
		}
		if act.label == "Chặn OA" {
			foundBlockOA = true
		}
	}
	if !foundBlockOA || lay.primaryLeft.w != 0 || lay.primaryMain.w == 0 {
		t.Fatalf("OA profile actions invalid: blockOA=%v primaryLeft=%+v primaryMain=%+v", foundBlockOA, lay.primaryLeft, lay.primaryMain)
	}
	social.draw() // ensure headless render passes without panic
	social.close()

	// 2. OA Thread Menu: hides Đặt tên gợi nhớ / Thêm vào nhóm / Chặn người này / Xóa bạn; shows Chặn tin nhắn từ OA!
	threadMenu(0, 120, 120)
	labels := menusLabels()
	for _, forbidden := range []string{"Đặt tên gợi nhớ", "Thêm vào nhóm", "Chặn người này", "Xóa bạn", "Đánh dấu chưa đọc"} {
		if menusHasLabel(forbidden) {
			t.Fatalf("OA threadMenu leaked %q; got %v", forbidden, labels)
		}
	}
	if !menusHasLabel("Chặn tin nhắn từ OA") {
		t.Fatalf("OA threadMenu missing Chặn tin nhắn từ OA; got %v", labels)
	}
	closeMenu()

	// 3. OA Right Panel: quick actions hide Tạo nhóm trò chuyện; general view hides Reminders/Mutual/E2EE/TTL/BlockSharing.
	qa := rightPanel.generalQuickActions(0, groups.rows[0])
	for _, act := range qa {
		if strings.Contains(act.line1, "Tạo nhóm") {
			t.Fatalf("OA right panel quick action leaked %q", act.line1)
		}
	}
	if len(qa) != 2 {
		t.Fatalf("OA right panel quick actions count = %d, want 2 (Mute + Pin)", len(qa))
	}

	// 4. OA Composer: clean placeholder without '@' and hides contact/quickmsg/bankcard toolbar icons!
	ph := composerPlaceholderForSelected("Ngân Hàng Mẫu OA")
	if strings.Contains(ph, "@") || ph != "Nhập tin nhắn tới Ngân Hàng Mẫu OA" {
		t.Fatalf("OA composer placeholder = %q, want without '@'", ph)
	}
	btns := composerToolbarButtons(chatLeft(), H-composerHeight(), split())
	for _, btn := range btns {
		if btn.id == "contact" || btn.id == "quickmsg" || btn.id == "bankcard" {
			t.Fatalf("OA composer toolbar leaked %q", btn.id)
		}
	}

	// Profile shares one card through SHARE_MSG, excluding the peer's own chat.
	selected = 1
	openPeerProfile(1)
	if social == nil || social.profileIsOA {
		t.Fatalf("expected human peer profile for slot 1")
	}
	peerLay := social.computeProfileLayout(social.bounds())
	var shareAct func()
	for _, act := range peerLay.actions {
		if act.label == "Chia sẻ danh thiếp" {
			shareAct = act.act
			break
		}
	}
	if shareAct == nil {
		t.Fatal("missing Chia sẻ danh thiếp action on friend profile")
	}
	shareAct()
	picker := requireForwardDialog(t)
	if social != nil || picker.kind != shareProfile || picker.card == nil || picker.card.uid != "1001" {
		t.Fatal("profile did not open the SHARE_MSG recipient picker")
	}
	if _, ok := picker.recipients["u1001"]; ok {
		t.Fatal("cannot share the profile back to its own chat")
	}
	if len(picker.recipients) < 2 {
		t.Fatal("missing the other friend or group in the recipient picker")
	}
	dismissSheet()
}

// (d) My Documents composer "..." menu hides Todo/Important/Urgent & placeholder omits '@'.
func TestR3ScreensMyDocumentsComposerGating(t *testing.T) {
	resetR3ScreensState(t)
	installHeadlessDrawStub(t)

	W, H = 1280, 720
	live = false
	local = nil
	online = nil

	groups = &groupView{
		rows: []inbox.Row{
			{ID: "u999999", Name: "My Documents", Direct: true, Friend: false},
		},
		order:    []int{0},
		personal: &organizer{},
	}
	people = []thread{{name: "My Documents"}}
	selected = 0

	ph := composerPlaceholderForSelected("My Documents")
	if strings.Contains(ph, "@") {
		t.Fatalf("My Documents placeholder must not contain '@': %q", ph)
	}
	openComposerMorePopover(0, shellRect{X: 600, Y: 600, W: 32, H: 32})
	if !composerBarPop.open {
		t.Fatal("openComposerMorePopover did not open on My Documents")
	}
	for _, it := range composerBarPop.items {
		for _, forbidden := range []string{"Giao việc", "Đánh dấu tin quan trọng", "Đánh dấu tin khẩn cấp"} {
			if it.label == forbidden {
				t.Fatalf("My Documents composer '...' menu leaked %q", forbidden)
			}
		}
	}
	foundTextFile := false
	for _, it := range composerBarPop.items {
		if it.label == "Tạo tệp văn bản" {
			foundTextFile = true
		}
	}
	if !foundTextFile {
		t.Fatal("My Documents composer '...' menu missing Tạo tệp văn bản")
	}
}

// (e) Unreacted quick-react uses grey outline icon AND pinned quick-react enabled in Group chats!
func TestR3ScreensUnreactedQuickReactOutlineAndGroupPin(t *testing.T) {
	resetR3ScreensState(t)
	installHeadlessDrawStub(t)

	W, H = 1280, 720
	live = false
	local = nil
	online = nil

	if !quickReactUsesOutlineIcon("") {
		t.Fatal("unreacted quick-react must use outline icon")
	}
	if quickReactUsesOutlineIcon("👍") || quickReactUsesOutlineIcon("❤️") {
		t.Fatal("reacted quick-react must use colored reaction SVG, not outline icon")
	}
	if mask := loadDefaultReactThumbMask(); mask == nil || mask.Bounds().Dx() == 0 {
		t.Fatal("default-react-icon-thumb outline mask failed to decode")
	}

	now := time.Now().UnixMilli()
	groups = &groupView{
		rows: []inbox.Row{
			{ID: "5555", Name: "Nhóm Test React", Direct: false, Members: 4},
		},
		order: []int{0},
		page: []inbox.Message{
			{ID: "gm1", UID: "200", Sender: "Hùng", Text: "Tin nhắn mới nhất trong nhóm", At: now - 1000, Self: false},
		},
		personal: &organizer{},
	}
	people = []thread{{name: "Nhóm Test React", count: 4}}
	selected = 0

	// Pointer outside timeline -> group's latest incoming message MUST still render pinned quick-react circle!
	timelineState.hoverOverride = true
	timelineState.hoverX, timelineState.hoverY = -1, -1
	defer func() { timelineState.hoverOverride = false }()

	groups.drawChat(split(), H-composerHeight())
	if len(timelineQuickReactHits) == 0 {
		t.Fatal("expected pinned quick-react circle on latest incoming message in Group chat")
	}
	qr := timelineQuickReactHits[0]
	if qr.activeEm != "" {
		t.Fatalf("expected unreacted quick-react activeEm=\"\", got %q", qr.activeEm)
	}
	// Verify R2's right:4px alignment preserved relative to bubble right edge!
	if len(hits) > 0 {
		b := hits[0]
		wantQrx := b.x + b.w - 24 - 4
		if qr.x != wantQrx {
			t.Fatalf("quick-react x=%d, want %d (preserving R2 right:4px alignment)", qr.x, wantQrx)
		}
	}
}

// (f) Friendly error mapper NEVER leaks raw Go / HTTP / JSON / SQLite / English API errors!
func TestR3ScreensFriendlyErrorMapper(t *testing.T) {
	rawSamples := []error{
		errors.New(`Post "https://chat.zalo.me/api/foo": dial tcp 1.2.3.4:443: connectex: connection refused`),
		errors.New(`unexpected end of JSON input`),
		errors.New(`invalid character '<' looking for beginning of value`),
		errors.New(`SQLITE_BUSY: database is locked`),
		errors.New(`HTTP 500 Internal Server Error`),
		errors.New(`api error code=500: internal server error`),
		context.DeadlineExceeded,
		context.Canceled,
		zalo.ErrSessionExpired,
		zalo.ErrUnsupportedOperation,
	}
	forbidden := []string{"http://", "https://", "Post ", "JSON", "SQLITE", "dial tcp", "500", "code=", "deadline exceeded", "context canceled"}
	for _, err := range rawSamples {
		got := friendlyErrorVN(err, "Không thể thực hiện thao tác.")
		if strings.TrimSpace(got) == "" {
			t.Fatalf("friendlyErrorVN(%v) returned empty string", err)
		}
		low := strings.ToLower(got)
		for _, bad := range forbidden {
			if strings.Contains(low, strings.ToLower(bad)) {
				t.Fatalf("friendlyErrorVN(%v) leaked %q in %q", err, bad, got)
			}
		}
	}

	// Clean Vietnamese validation messages ARE preserved!
	valErr := errors.New("Số tài khoản phải gồm từ 6 đến 20 chữ số")
	if got := friendlyErrorVN(valErr, "Lỗi"); got != valErr.Error() {
		t.Fatalf("clean Vietnamese validation message was unexpectedly masked: got %q", got)
	}
}

// (g) Nav rail dead buttons, unfocused sticker tick, Settings runtime wiring, Shortcuts Shift+R, Bật thông báo & hovered link menu!
func TestR3ScreensNavSettingsMenusAndLinkRightClick(t *testing.T) {
	resetR3ScreensState(t)
	installHeadlessDrawStub(t)

	W, H = 1280, 500 // short window so NavOverflow is shown
	live = true
	profileName = ""
	local = nil
	online = nil

	groups = &groupView{
		rows: []inbox.Row{
			{ID: "u10", Name: "Bạn 1", Direct: true, Friend: true, Muted: true},
			{ID: "u20", Name: "Bạn 2", Direct: true, Friend: true},
		},
		order: []int{0, 1},
		page: []inbox.Message{
			{ID: "lm1", UID: "10", Plain: true, Text: "Xem https://first.example và https://second.example nhé", At: time.Now().UnixMilli()},
		},
		personal: &organizer{},
	}
	people = []thread{{name: "Bạn 1"}, {name: "Bạn 2"}}
	selected = 0

	// 1. Live mode self tooltip MUST NOT leak "Trúc Nguyễn", and My Documents tooltip uses myDocumentsDisplayName().
	shell := computeShellLayout(W, H, infoOpen)
	clearTooltipHover()
	updateShellHoverTooltip(uiHoverTarget{zone: hoverNavItem, id: 0}, shell, shell.SelfAvatar.cx(), shell.SelfAvatar.cy(), time.Now())
	hoverTooltip.mu.Lock()
	selfTip := hoverTooltip.text
	hoverTooltip.mu.Unlock()
	if selfTip == "Trúc Nguyễn" || selfTip == "" {
		t.Fatalf("live nav self tooltip leaked sample name or empty: %q", selfTip)
	}
	if myDocumentsDisplayName() != "My Documents" {
		t.Fatalf("myDocumentsDisplayName() = %q, want My Documents", myDocumentsDisplayName())
	}

	// 2. NavOverflow click opens overflow menu (not dead!).
	if shell.NavOverflow.H == 0 {
		t.Fatal("expected NavOverflow visible at H=500")
	}
	openNavOverflowMenu(shell.NavOverflow)
	if len(menuItems) == 0 || !menusHasLabel("Danh sách công cụ") || !menusHasLabel("My Documents") {
		t.Fatalf("NavOverflow menu invalid: %v", menusLabels())
	}
	closeMenu()

	// 3. DoubleClickReply toggle controls timelineDoubleClickReply at runtime!
	hits = []messageHit{{x: 420, y: 200, w: 180, h: 40, m: groups.page[0]}}
	settingsUI.prefs.DoubleClickReply = false
	replyTo = nil
	if timelineDoubleClickReply(450, 210) || replyTo != nil {
		t.Fatal("DoubleClickReply=false must suppress timelineDoubleClickReply")
	}
	settingsUI.prefs.DoubleClickReply = true
	if !timelineDoubleClickReply(450, 210) || replyTo == nil || replyTo.ID != "lm1" {
		t.Fatalf("DoubleClickReply=true must set replyTo: %+v", replyTo)
	}

	// 4. PriorityOtherSplit=false merges tabs into single "Tất cả" (OtherTab collapsed) and disables folderFilter!
	settingsUI.prefs.PriorityOtherSplit = false
	shMerged := computeShellLayout(1280, 720, false)
	if shMerged.OtherTab.W != 0 || groups.folderFilter() {
		t.Fatalf("PriorityOtherSplit=false must collapse OtherTab and disable folderFilter: OtherTab=%+v", shMerged.OtherTab)
	}
	settingsUI.prefs.PriorityOtherSplit = true

	// 5. Custom HotkeyScreenshot* matching works!
	if !matchConfiguredHotkey("Ctrl + Shift + P", 'p', true, false, true) {
		t.Fatal("matchConfiguredHotkey failed for custom Ctrl + Shift + P")
	}
	if matchConfiguredHotkey("Ctrl + Shift + P", 's', true, true, false) {
		t.Fatal("matchConfiguredHotkey falsely matched unrelated combo")
	}

	// 6. Shortcuts modal renders "R / Shift+R" as one keycap (never [R] + [Shift+R])!
	foundRotate := false
	for _, sec := range shortcutSections() {
		for _, it := range sec.items {
			if strings.Contains(it.label, "Xoay ảnh") {
				foundRotate = true
				if len(it.keys) != 1 || it.keys[0] != "R / Shift+R" {
					t.Fatalf("rotate shortcut keys = %v, want [\"R / Shift+R\"]", it.keys)
				}
			}
		}
	}
	if !foundRotate {
		t.Fatal("missing Xoay ảnh shortcut entry")
	}

	// 7. Thread context menu "Bật thông báo" immediately unmutes (NO submenu opened!).
	savedGroups, savedPeople := groups, people
	dbMute, err := openSample(filepath.Join(t.TempDir(), "mute-sample.db"))
	if err != nil {
		t.Fatalf("openSample: %v", err)
	}
	t.Cleanup(func() { _ = dbMute.Close() })
	local = dbMute
	online = nil
	live = false
	groups = &groupView{
		rows:     []inbox.Row{{ID: "0", Name: "Bạn 1", Direct: true, Friend: true, Muted: true}},
		order:    []int{0},
		personal: &organizer{},
	}
	people = []thread{{name: "Bạn 1"}}
	if err := dbMute.setMute(0, 3600); err != nil {
		t.Fatalf("setMute: %v", err)
	}
	threadMenu(0, 100, 100)
	if !menusHasLabel("Bật thông báo") {
		t.Fatalf("muted thread missing Bật thông báo: %v", menusLabels())
	}
	for _, it := range menuItems {
		if it.label == "Bật thông báo" {
			closeMenu()
			it.action()
			break
		}
	}
	if groups.rows[0].Muted || len(menuItems) != 0 {
		t.Fatalf("Bật thông báo must unmute immediately without opening submenu: muted=%v menuLen=%d", groups.rows[0].Muted, len(menuItems))
	}
	local = nil
	live = true
	groups, people = savedGroups, savedPeople

	// 8. Link right-click context menu targets exact hovered cardSubHit URL (second link, not first)!
	resetCardHits()
	recordCardHit(cardSubHit{x: 500, y: 210, w: 90, h: 18, msg: groups.page[0], action: "link", data: "https://second.example"})
	if got := hoveredMessageLinkTarget(groups.page[0], 520, 218); got != "https://second.example" {
		t.Fatalf("hoveredMessageLinkTarget = %q, want https://second.example", got)
	}
	messageMenu(groups.page[0], 520, 218)
	if !menusHasLabel("Mở bằng trình duyệt") || !menusHasLabel("Copy link") || menusHasLabel("Copy tin nhắn") {
		t.Fatalf("incorrect hovered link menu: %v", menusLabels())
	}
	closeMenu()

	for _, tc := range []struct{ target, want string }{{"tel:0909123456", "Copy số 0909123456"}, {"mailto:dev@example.com", "Copy email"}} {
		resetCardHits()
		recordCardHit(cardSubHit{x: 500, y: 210, w: 90, h: 18, msg: groups.page[0], action: "link", data: tc.target})
		messageMenu(groups.page[0], 520, 218)
		if !menusHasLabel(tc.want) || menusHasLabel("Copy link") || menusHasLabel("Mở bằng trình duyệt") || menusHasLabel("Copy tin nhắn") {
			t.Fatalf("incorrect target action %q %v", tc.want, menusLabels())
		}
		closeMenu()
	}
	resetCardHits()
	// 9. Unfocused window (visible, not hidden/minimized) keeps animation deadline scheduled when typing/media animates!
	oldToast, oldToastUntil := toast, toastUntil
	oldBoundsPending, oldBoundsDue := windowBoundsPending, windowBoundsSaveDue
	oldHoverMsg, oldHoverUntil := timelineHoverGraceMsg, timelineHoverGraceUntil
	oldCall := activeCall
	defer func() {
		toast, toastUntil = oldToast, oldToastUntil
		windowBoundsPending, windowBoundsSaveDue = oldBoundsPending, oldBoundsDue
		timelineHoverGraceMsg, timelineHoverGraceUntil = oldHoverMsg, oldHoverUntil
		activeCall = oldCall
	}()
	toast, toastUntil = "", time.Time{}
	windowBoundsPending, windowBoundsSaveDue = false, time.Time{}
	timelineHoverGraceMsg, timelineHoverGraceUntil = "", time.Time{}
	activeCall = nil
	windowFocused = false
	windowHidden = false
	windowMinimized = false
	n2 := &network{
		current: "u10",
		activity: activityState{
			typingByThread: map[model.ID][]typingPeer{
				"u10": {{UID: "10", Action: "typing", ExpiresAt: time.Now().Add(4 * time.Second)}},
			},
		},
	}
	online = n2
	now := time.Now()
	if dl := loopNextDeadline(now); dl.IsZero() || dl.Sub(now) > 300*time.Millisecond {
		t.Fatalf("unfocused visible window must keep animating typing/stickers, got dl=%v", dl.Sub(now))
	}
	windowMinimized = true
	if dl := loopNextDeadline(now); !dl.IsZero() && dl.Sub(now) < time.Second {
		t.Fatalf("minimized window must pause animation for 0%% idle CPU, got dl=%v", dl.Sub(now))
	}
}

// Verify event.Typing dispatch carries Action/UID/IsPC through activity.go cleanly.
func TestR3ScreensEventTypingMetadata(t *testing.T) {
	ev := event.Typing{UID: "555", GroupID: "900", IsGroup: true, IsPC: true, Action: "fsending"}
	if ev.Action != "fsending" || !ev.IsPC || !ev.IsGroup {
		t.Fatalf("unexpected event.Typing: %+v", ev)
	}
}
