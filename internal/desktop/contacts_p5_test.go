package desktop

import (
	"encoding/binary"
	"encoding/json"
	"os"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestContactsP5ExactFourMenuTabs(t *testing.T) {
	testSocialState(t)
	resetContactsState(t)

	p := newContactCenterPanel()
	items := p.menuItems()
	if len(items) != 4 {
		t.Fatalf("expected exactly 4 Zalo PC Contacts tabs, got %d: %+v", len(items), items)
	}
	want := []struct {
		sec   contactSection
		icon  string
		title string
	}{
		{contactSectionFriends, "Friend_List_24_Line", "Danh sách bạn bè"},
		{contactSectionGroups, "Community_List_24_Line", "Danh sách nhóm và cộng đồng"},
		{contactSectionFriendReqs, "FriendReq_24_Line", "Lời mời kết bạn"},
		{contactSectionGroupInvs, "CommunityRequest_24_Line", "Lời mời vào nhóm và cộng đồng"},
	}
	for i, w := range want {
		if items[i].sec != w.sec || items[i].icon != w.icon || items[i].title != w.title {
			t.Fatalf("tab %d = %+v, want %+v", i, items[i], w)
		}
		p.section = w.sec
		if p.headerTitle() != w.title {
			t.Fatalf("headerTitle(%v) = %q, want clean title %q (no count)", w.sec, p.headerTitle(), w.title)
		}
		if p.headerIcon() != w.icon {
			t.Fatalf("headerIcon(%v) = %q, want %q", w.sec, p.headerIcon(), w.icon)
		}
	}

	// Unread badges on items 3 (Friend Requests) and 4 (Group Invitations).
	p.incoming = []friendRequestEntry{{UID: "501", DisplayName: "Đức Lê", TimeMS: time.Now().UnixMilli(), IsIncoming: true}}
	p.groupInvsUnread = 2
	items = p.menuItems()
	if items[2].badge != 1 || items[3].badge != 2 {
		t.Fatalf("expected unread badges (1, 2) on items 3 & 4, got (%d, %d)", items[2].badge, items[3].badge)
	}
	if !p.hasUnreadBadge() {
		t.Fatal("expected hasUnreadBadge() == true")
	}

	// Opening Friend Requests marks incoming read and clears its unread badge.
	p.selectSection(contactSectionFriendReqs)
	if p.unreadFriendReqCount() != 0 {
		t.Fatalf("expected 0 unread friend requests after opening tab, got %d", p.unreadFriendReqCount())
	}
	// Opening Group Invitations clears group invite unread badge.
	p.selectSection(contactSectionGroupInvs)
	if p.unreadGroupInvitesCount() != 0 || p.hasUnreadBadge() {
		t.Fatalf("expected 0 unread group invites after opening tab, got %d", p.unreadGroupInvitesCount())
	}
}

func TestContactsP5FriendsSortFilterAndMenu(t *testing.T) {
	testSocialState(t)
	resetContactsState(t)
	defer closeMenu()

	s := inbox.NewPrivate()
	defer s.Close()
	live = true
	s.DescribeFriend("22", "An Nguyễn", "")
	s.DescribeFriend("23", "Bình Trần", "")
	s.DescribeFriend("24", "Ánh Dương", "")
	s.DescribeWithAvatar("u99", "Người Lạ", 0, "")
	s.Describe("42", "Nhóm Thiết Kế", 8)
	installGroups(s, 5)
	applyAccountLabels([]model.Label{
		{ID: 10, Text: "Khách hàng", Color: "#0068ff", Conversations: []string{"u23"}},
		{ID: 11, Text: "Gia đình", Color: "#4bc377", Conversations: []string{"u22"}},
	})

	p := newContactCenterPanel()
	got := p.filteredFriends()
	if len(got) != 3 {
		t.Fatalf("expected 3 friends (no stranger/group), got %d: %+v", len(got), got)
	}
	// Default A-Z sort
	if got[0].id != "22" || got[1].id != "24" || got[2].id != "23" {
		t.Fatalf("unexpected A-Z friend order: %+v", got)
	}
	// Sort Z-A
	p.friendSort = contactSortAlphaDesc
	p.sortDesc = true
	got = p.filteredFriends()
	if got[0].id != "23" || got[2].id != "22" {
		t.Fatalf("unexpected Z-A friend order: %+v", got)
	}
	// Reset sort and filter by label ID 10 ("Khách hàng")
	p.friendSort = contactSortAlphaAsc
	p.sortDesc = false
	p.friendLabelID = 10
	got = p.filteredFriends()
	if len(got) != 1 || got[0].id != "23" {
		t.Fatalf("label filter failed: got %+v", got)
	}
	// Search query Vietnamese fold
	p.friendLabelID = 0
	p.setActiveQuery("anh")
	got = p.filteredFriends()
	if len(got) != 1 || got[0].id != "24" {
		t.Fatalf("Vietnamese folded search failed: got %+v", got)
	}

	// Native Zalo PC Contact zmenu preset
	p.setActiveQuery("")
	all := p.filteredFriends()
	p.openContactRowMenu(all[0], 500, 300)
	wantLabels := []string{"Xem thông tin", "Phân loại", "Đặt tên gợi nhớ", "Chặn người này", "Xóa bạn"}
	if len(menuItems) != len(wantLabels) {
		t.Fatalf("Contact zmenu len=%d want %d (%v)", len(menuItems), len(wantLabels), menusLabels())
	}
	for i, want := range wantLabels {
		if menuItems[i].label != want {
			t.Fatalf("Contact zmenu[%d] = %q, want %q", i, menuItems[i].label, want)
		}
	}
	if !menuMeta[1].hasSubmenu {
		t.Fatal("Phân loại must have hasSubmenu=true")
	}
	if !menuMeta[4].danger {
		t.Fatal("Xóa bạn must have danger=true")
	}

	// Blocked friend flips "Chặn người này" -> "Bỏ chặn"
	contactRelations.setBlocked(all[0].id, true)
	p.openContactRowMenu(all[0], 500, 300)
	if menuItems[3].label != "Bỏ chặn" {
		t.Fatalf("expected Bỏ chặn for blocked user, got %q", menuItems[3].label)
	}
}

func TestContactsP5GroupsSortFilterAndMenu(t *testing.T) {
	testSocialState(t)
	resetContactsState(t)
	resetThreadPolicies()
	defer closeMenu()

	s := inbox.NewPrivate()
	defer s.Close()
	live = true
	s.Describe("100", "Alpha Team", 5)
	s.Describe("200", "Beta Community", 42)
	s.Describe("300", "Gamma Squad", 12)
	s.SetGroupMeta("200", true, nil)
	installGroups(s, 3)

	// Assign distinct activity timestamps (At) so default sort (Hoạt động mới → cũ) is deterministic.
	for i := range groups.rows {
		switch groups.rows[i].ID {
		case "100":
			groups.rows[i].At = 1000
		case "200":
			groups.rows[i].At = 3000
		case "300":
			groups.rows[i].At = 2000
		}
	}
	setThreadPolicy("100", threadPolicy{Role: roleLeader, KnownGroup: true, IsCommunity: false})
	setThreadPolicy("200", threadPolicy{Role: roleDeputy, KnownGroup: true, IsCommunity: true})
	setThreadPolicy("300", threadPolicy{Role: roleMember, KnownGroup: true, IsCommunity: false})
	applyAccountLabels([]model.Label{
		{ID: 7, Text: "Dự án", Color: "#0068ff", Conversations: []string{"300"}},
	})

	p := newContactCenterPanel()
	p.selectSection(contactSectionGroups)

	// Default sort MUST be Hoạt động (mới → cũ): 200 (3000) -> 300 (2000) -> 100 (1000).
	if p.groupSort != contactGroupSortActDesc {
		t.Fatalf("expected default groupSort=contactGroupSortActDesc, got %v", p.groupSort)
	}
	got := p.filteredGroupChoices()
	if len(got) != 3 || got[0].id != "200" || got[1].id != "300" || got[2].id != "100" {
		t.Fatalf("expected activity desc order [200,300,100], got %+v", got)
	}

	// Hoạt động (cũ → mới)
	p.groupSort = contactGroupSortActAsc
	got = p.filteredGroupChoices()
	if got[0].id != "100" || got[1].id != "300" || got[2].id != "200" {
		t.Fatalf("expected activity asc order [100,300,200], got %+v", got)
	}

	// Tên (A-Z) & (Z-A)
	p.groupSort = contactGroupSortAlphaAsc
	got = p.filteredGroupChoices()
	if got[0].id != "100" || got[1].id != "200" || got[2].id != "300" {
		t.Fatalf("expected alpha asc order [100,200,300], got %+v", got)
	}
	p.groupSort = contactGroupSortAlphaDesc
	got = p.filteredGroupChoices()
	if got[0].id != "300" || got[1].id != "200" || got[2].id != "100" {
		t.Fatalf("expected alpha desc order [300,200,100], got %+v", got)
	}

	// Filters: AdminGroup -> 100, AdminCommunity -> 200, Label 7 -> 300
	p.groupFilter = contactGroupFilterAdminGroup
	if g := p.filteredGroupChoices(); len(g) != 1 || g[0].id != "100" {
		t.Fatalf("AdminGroup filter got %+v", g)
	}
	p.groupFilter = contactGroupFilterAdminCommunity
	if g := p.filteredGroupChoices(); len(g) != 1 || g[0].id != "200" {
		t.Fatalf("AdminCommunity filter got %+v", g)
	}
	p.groupFilter = contactGroupFilterLabel
	p.groupFilterLbl = 7
	if g := p.filteredGroupChoices(); len(g) != 1 || g[0].id != "300" {
		t.Fatalf("Label filter got %+v", g)
	}

	// Inline search + IME on Groups tab
	p.groupFilter = contactGroupFilterAll
	if !p.supportsInlineSearch() {
		t.Fatal("Groups tab must support inline search")
	}
	if !p.setComposition("be", 0, 2) || p.preedit != "be" {
		t.Fatal("Groups tab IME composition failed")
	}
	if !p.typeText("beta") {
		t.Fatal("Groups tab typeText failed")
	}
	if g := p.filteredGroupChoices(); len(g) != 1 || g[0].id != "200" {
		t.Fatalf("Groups tab search failed: got %+v", g)
	}

	// Group zmenu for Community ("Rời cộng đồng") vs normal Group ("Rời nhóm")
	p.setActiveQuery("")
	p.groupSort = contactGroupSortAlphaAsc
	all := p.filteredGroupChoices()
	p.openGroupRowMenu(all[0], 500, 300) // Alpha Team (group)
	if len(menuItems) != 2 || menuItems[0].label != "Phân loại" || menuItems[1].label != "Rời nhóm" || !menuMeta[1].danger {
		t.Fatalf("unexpected group zmenu: %v", menusLabels())
	}
	p.openGroupRowMenu(all[1], 500, 300) // Beta Community
	if len(menuItems) != 2 || menuItems[1].label != "Rời cộng đồng" || !menuMeta[1].danger {
		t.Fatalf("unexpected community zmenu: %v", menusLabels())
	}
}

func TestContactsP5FriendRequestsInlineActions(t *testing.T) {
	testSocialState(t)
	resetContactsState(t)

	s := inbox.NewPrivate()
	defer s.Close()
	live = true
	installGroups(s, 0)
	online = nil

	// Verify decodeRecommendations extracts SourceName and MutualGroups.
	raw := json.RawMessage(`{
		"recommItems": [
			{
				"recommItemType": "1",
				"dataInfo": {
					"userId": "501",
					"displayName": "Đức Lê",
					"recommType": "2",
					"recommTime": 1700000000,
					"recommInfo": {"source": 100, "sourceName": "Từ số điện thoại", "message": "Chào bạn!"}
				}
			},
			{
				"recommItemType": "1",
				"dataInfo": {
					"userId": "503",
					"displayName": "Khoa Vũ",
					"recommType": "1",
					"commonGroupCount": 3
				}
			}
		]
	}`)
	inc, sug := decodeRecommendations(raw, "999")
	if len(inc) != 1 || inc[0].SourceName != "Từ số điện thoại" || inc[0].Message != "Chào bạn!" {
		t.Fatalf("unexpected decoded incoming: %+v", inc)
	}
	if len(sug) != 1 || sug[0].MutualGroups != 3 {
		t.Fatalf("unexpected decoded suggestions: %+v", sug)
	}

	p := newContactCenterPanel()
	p.incoming = inc
	p.sent = []friendRequestEntry{{UID: "502", DisplayName: "Hương Phạm", IsSent: true}}
	p.suggestions = sug

	// Inline Accept (must NOT open deskSheet)
	p.inlineAcceptFriend(inc[0])
	if sheet != nil {
		t.Fatal("inlineAcceptFriend must not punt to deskSheet")
	}
	if len(p.incoming) != 0 {
		t.Fatalf("expected incoming empty after accept, got %d", len(p.incoming))
	}
	if len(p.filteredFriends()) != 1 || p.filteredFriends()[0].id != "501" {
		t.Fatalf("accepted friend not added to friends list: %+v", p.filteredFriends())
	}

	// Inline Reject uses confirm modal and removes on confirm
	p.incoming = []friendRequestEntry{{UID: "504", DisplayName: "Minh Anh", IsIncoming: true}}
	p.inlineRejectFriend(p.incoming[0])
	if modalTitle == "" || modalAction == nil {
		t.Fatal("inlineRejectFriend must request confirmation")
	}
	act := modalAction
	modalTitle, modalAction = "", nil
	act()
	if len(p.incoming) != 0 {
		t.Fatalf("expected incoming empty after confirmed reject, got %d", len(p.incoming))
	}

	// Inline Undo Sent uses confirm modal and removes on confirm
	p.inlineUndoSentFriend(p.sent[0])
	if modalTitle == "" || modalAction == nil {
		t.Fatal("inlineUndoSentFriend must request confirmation")
	}
	act = modalAction
	modalTitle, modalAction = "", nil
	act()
	if len(p.sent) != 0 {
		t.Fatalf("expected sent empty after confirmed undo, got %d", len(p.sent))
	}

	// Inline Dismiss suggestion removes immediately
	p.inlineDismissSuggestion(p.suggestions[0])
	if len(p.suggestions) != 0 {
		t.Fatalf("expected suggestions empty after dismiss, got %d", len(p.suggestions))
	}
}

func TestContactsP5GroupInvitationsDecodeAndActions(t *testing.T) {
	testSocialState(t)
	resetContactsState(t)

	s := inbox.NewPrivate()
	defer s.Close()
	live = true
	installGroups(s, 0)
	online = nil

	raw := json.RawMessage(`{
		"invitations": [
			{
				"groupInfo": {"groupId": "g701", "name": "Cộng đồng Go", "type": 2, "totalMember": 120},
				"inviter": {"userId": "22", "displayName": "An Nguyễn"},
				"expiredTime": 1893456000000
			},
			{
				"groupId": "702",
				"groupName": "Nhóm Chờ Duyệt",
				"inviterName": "Bình Trần",
				"status": "PENDING_REVIEW"
			}
		],
		"hasMore": true,
		"lastGroup": "702"
	}`)
	invs, hasMore, lastGroup := decodeGroupInvites(raw)
	if len(invs) != 2 || !hasMore || lastGroup != "702" {
		t.Fatalf("decodeGroupInvites mismatch: len=%d hasMore=%v lastGroup=%q", len(invs), hasMore, lastGroup)
	}
	if invs[0].GroupID != "701" || !invs[0].IsCommunity || invs[0].InviterName != "An Nguyễn" || invs[0].MemberCount != 120 {
		t.Fatalf("invite[0] mismatch: %+v", invs[0])
	}
	if invs[1].GroupID != "702" || !invs[1].PendingReview || invs[1].InviterName != "Bình Trần" {
		t.Fatalf("invite[1] mismatch: %+v", invs[1])
	}

	p := newContactCenterPanel()
	p.groupInvites = invs

	// Decline with confirm removes entry
	p.inlineDeclineGroupInvite(invs[1])
	if modalTitle == "" || modalAction == nil {
		t.Fatal("inlineDeclineGroupInvite must request confirmation")
	}
	act := modalAction
	modalTitle, modalAction = "", nil
	act()
	if len(p.groupInvites) != 1 || p.groupInvites[0].GroupID != "701" {
		t.Fatalf("expected only invite 701 remaining, got %+v", p.groupInvites)
	}

	// Join removes entry and opens group conversation (switches back to Messages)
	contactsOnly = true
	p.inlineJoinGroupInvite(p.groupInvites[0])
	if len(p.groupInvites) != 0 {
		t.Fatalf("expected 0 group invites after join, got %d", len(p.groupInvites))
	}
	if contactsOnly {
		t.Fatal("joining group invite should switch back to conversation view")
	}
}

func TestContactsP5FullBleedShellAndGuards(t *testing.T) {
	resetUITestState(t)
	resetContactsState(t)

	s := inbox.NewPrivate()
	defer s.Close()
	live = true
	s.DescribeFriend("22", "An Nguyễn", "")
	s.DescribeFriend("23", "Bình Trần", "")
	s.Describe("42", "Nhóm Thiết Kế", 8)
	installGroups(s, 3)
	online = &network{hidden: knownHiddenState(), ctx: t.Context(), wg: &sync.WaitGroup{}}

	oldTab := activeNavTab
	defer func() {
		setActiveNavTab(oldTab)
	}()

	setActiveNavTab(TabContacts)
	if !contactsOnly || currentNavTab() != TabContacts {
		t.Fatalf("setActiveNavTab(TabContacts) mismatch: contactsOnly=%v tab=%v", contactsOnly, currentNavTab())
	}
	if rowAt(navW+40, listY+20) != -1 {
		t.Fatal("rowAt must return -1 while Contacts workspace is active")
	}
	if windowActiveForSeen() {
		t.Fatal("windowActiveForSeen must return false while Contacts workspace is active")
	}

	// Keep groups.filter() intact when contactsOnly == true (member_profiles_test / sender_profiles_test invariant).
	groups.filter()
	vis := groups.visible()
	if len(vis) != 2 {
		t.Fatalf("groups.filter() with contactsOnly=true expected 2 friends, got %d", len(vis))
	}

	if os.Getenv("TEST_GPU") != "1" {
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	W, H = 1024, 768
	initSDL(true)
	defer shutdown()
	if win != 0 {
		applyMainWindowConstraints()
		api.SetWindowSize(win, 1024, 768)
		syncWindowSize()
	}
	W, H = 1024, 768
	infoOpen = true
	contactsWorkspace.incoming = []friendRequestEntry{
		{UID: "501", DisplayName: "Đức Lê", Message: "Xin chào!", TimeMS: time.Now().UnixMilli(), SourceCode: 100, IsIncoming: true},
	}
	contactsWorkspace.sent = []friendRequestEntry{
		{UID: "502", DisplayName: "Hương Phạm", IsSent: true},
		{UID: "503", DisplayName: "Lan Anh", IsSent: true},
		{UID: "504", DisplayName: "Minh Tú", IsSent: true},
		{UID: "505", DisplayName: "Quốc Bảo", IsSent: true},
	}
	contactsWorkspace.suggestions = []friendRequestEntry{
		{UID: "506", DisplayName: "Khoa Vũ", MutualGroups: 2, IsSuggestion: true},
	}
	contactsWorkspace.groupInvites = []groupInviteEntry{
		{GroupID: "701", Name: "Cộng đồng Go", IsCommunity: true, InviterName: "An Nguyễn", ExpiredTS: time.Now().Add(48 * time.Hour).UnixMilli()},
	}

	readPixel := func(x, y int) uint32 {
		b := rr(x, y, 1, 1)
		var px [4]byte
		check(api.RenderReadPixels(renderer, &b, rgba32, &px[0], 4))
		return uint32(px[0])<<16 | uint32(px[1])<<8 | uint32(px[2])
	}

	for _, pal := range []palette{day, night} {
		theme = pal
		contactsWorkspace.selectSection(contactSectionFriends)
		scene()
		// Right 64px header flush with #contact-search uses pal.bg; right subtle canvas uses pal.surfaceSubtle.
		if got := readPixel(navEnd+300, titleH+10); got != pal.bg {
			t.Fatalf("right contacts header pixel = #%06x, want #%06x", got, pal.bg)
		}
		if got := readPixel(navEnd+300, titleH+contactHeaderH+10); got != pal.surfaceSubtle {
			t.Fatalf("right contacts subtle canvas pixel = #%06x, want #%06x", got, pal.surfaceSubtle)
		}
		// Docked Right Info panel MUST be hidden even when infoOpen=true (far-right edge is contacts canvas, not info panel).
		if got := readPixel(W-10, titleH+contactHeaderH+10); got != pal.surfaceSubtle {
			t.Fatalf("far-right pixel = #%06x, want full-bleed contacts canvas #%06x (no docked right info panel)", got, pal.surfaceSubtle)
		}
		api.RenderPresent(renderer)

		// Render all 4 exact pages cleanly without panic.
		for _, sec := range []contactSection{contactSectionGroups, contactSectionFriendReqs, contactSectionGroupInvs} {
			contactsWorkspace.selectSection(sec)
			scene()
			api.RenderPresent(renderer)
		}
	}

	// Verify hover state updates on menu item hover.
	theme = day
	contactsWorkspace.selectSection(contactSectionFriends)
	scene()
	if !contactsWorkspace.hoverAt(navW+100, titleH+searchH+contactMenuItemGap+contactMenuItemH+contactMenuItemGap+20) {
		t.Fatal("expected hoverAt on 2nd menu item to change hover state")
	}
}

func TestWave5ShellWiringIntegration(t *testing.T) {
	resetUITestState(t)
	resetContactsState(t)
	defer func() {
		closeMenu()
		closeSettingsModal()
		closeShortcutsModal()
		closeUserStatusPopover()
		closeBizToolsPopover()
		closeZCloudPopover()
		closeBankCardPopover()
		setActiveNavTab(TabMessages)
	}()

	// 1. switchMainNavTab routes all 6 nav tabs cleanly.
	if switchMainNavTab == nil {
		t.Fatal("switchMainNavTab callback hook was not wired in init()")
	}
	for _, tc := range []struct {
		name string
		want mainNavTab
	}{
		{"contacts", TabContacts},
		{"todo", TabTodo},
		{"starred", TabStarred},
		{"catalog", TabCatalog},
		{"zcloud", TabZCloud},
		{"messages", TabMessages},
	} {
		switchMainNavTab(tc.name)
		if currentNavTab() != tc.want {
			t.Fatalf("switchMainNavTab(%q) -> %v, want %v", tc.name, currentNavTab(), tc.want)
		}
	}

	// 2. onFriendRealtimeChanged marks contactsWorkspace dirty and pollWorkspace drains it.
	if onFriendRealtimeChanged == nil {
		t.Fatal("onFriendRealtimeChanged hook was not wired in init()")
	}
	onFriendRealtimeChanged()
	if !contactsWorkspace.pollWorkspace() {
		t.Fatal("expected contactsWorkspace.pollWorkspace() == true after onFriendRealtimeChanged()")
	}

	// 3. NavSettings opens clean 6-group upstream Gear menu (no raw JSON dump or legacy flat 17-item list).
	shell := computeShellLayout(W, H, infoOpen)
	click(shell.NavSettings.cx(), shell.NavSettings.cy(), false)
	wantGear := []string{"Thông tin tài khoản", "Cài đặt", "Dữ liệu", "Ngôn ngữ", "Hỗ trợ", "Đăng xuất", "Thoát"}
	if len(menuItems) != len(wantGear) {
		t.Fatalf("Gear menu len=%d want %d (%v)", len(menuItems), len(wantGear), menusLabels())
	}
	for i, w := range wantGear {
		if menuItems[i].label != w {
			t.Fatalf("Gear menu[%d]=%q want %q", i, menuItems[i].label, w)
		}
	}
	// Trigger "Cài đặt" -> opens 10-tab Settings modal (Tab 0)
	act := menuItems[1].action
	closeMenu()
	act()
	if !settingsModalOpen() {
		t.Fatal("clicking Cài đặt in Gear menu must open Settings modal")
	}
	closeSettingsModal()

	// 4. SelfAvatar -> 280px User Status popover
	click(shell.SelfAvatar.cx(), shell.SelfAvatar.cy(), false)
	if !userStatusPopoverOpen() {
		t.Fatal("clicking SelfAvatar must open User Status popover")
	}
	keyDown(27, false)
	if userStatusPopoverOpen() {
		t.Fatal("Esc must close User Status popover")
	}

	// 5. NavTools -> 312px Business Tools popover
	click(shell.NavTools.cx(), shell.NavTools.cy(), false)
	if !bizToolsPopoverOpen() {
		t.Fatal("clicking NavTools must open Business Tools popover")
	}
	keyDown(27, false)
	if bizToolsPopoverOpen() {
		t.Fatal("Esc must close Business Tools popover")
	}

	// 6. NavZCloud -> 336px zCloud promo popover
	click(shell.NavZCloud.cx(), shell.NavZCloud.cy(), false)
	if !zcloudPopoverOpen() {
		t.Fatal("clicking NavZCloud must open zCloud popover")
	}
	keyDown(27, false)
	if zcloudPopoverOpen() {
		t.Fatal("Esc must close zCloud popover")
	}

	// 7. Ctrl+L when app lock not configured -> opens 404px Create App Lock modal (via openAppLockSetupOrLock)
	keyDown('l', true)
	if !settingsModalOpen() {
		t.Fatal("Ctrl+L when App Lock disabled must open Create App Lock modal")
	}
	closeSettingsModal()
}

func TestWave5EventGatingSocialHoverAndZOrder(t *testing.T) {
	testSampleSocial(t)
	resetContactsState(t)

	// 1. social.hover wired on 0x400 mouse motion and sdlWindowEventLeave.
	openSelfProfile()
	if social == nil {
		t.Fatal("expected self profile modal to open")
	}
	var mx, my int
	dirty := false
	var ev [64]byte
	binary.LittleEndian.PutUint32(ev[0:], 0x400)
	binary.LittleEndian.PutUint32(ev[20:], 320)
	binary.LittleEndian.PutUint32(ev[24:], 240)
	handleLoopEvent(&ev, &mx, &my, &dirty)
	if !dirty || social.hoverX != 320 || social.hoverY != 240 {
		t.Fatalf("expected social.hover(320,240), got dirty=%v hover=(%d,%d)", dirty, social.hoverX, social.hoverY)
	}
	dirty = false
	ev = [64]byte{}
	binary.LittleEndian.PutUint32(ev[0:], 0x200)
	ev[12] = sdlWindowEventLeave
	handleLoopEvent(&ev, &mx, &my, &dirty)
	if !dirty || social.hoverX != -1 || social.hoverY != -1 {
		t.Fatalf("expected social.hover(-1,-1) on leave, got dirty=%v hover=(%d,%d)", dirty, social.hoverX, social.hoverY)
	}
	social = nil

	// 2. Ctrl+Shift+F is blocked while Wave 5 modals or popovers are open.
	sendCtrlShiftF := func() {
		var ke [64]byte
		binary.LittleEndian.PutUint32(ke[0:], 0x300)
		binary.LittleEndian.PutUint32(ke[20:], 102)
		ke[24] = 0x41 // KMOD_LCTRL | KMOD_LSHIFT
		d := false
		handleLoopEvent(&ke, &mx, &my, &d)
	}
	searchInChat = false
	openSettingsModal(settingsTabGeneral)
	sendCtrlShiftF()
	if searchInChat {
		t.Fatal("Ctrl+Shift+F must be blocked while Settings modal is open")
	}
	closeSettingsModal()

	openShortcutsModal()
	sendCtrlShiftF()
	if searchInChat {
		t.Fatal("Ctrl+Shift+F must be blocked while Shortcuts modal is open")
	}
	closeShortcutsModal()

	openUserStatusPopover(rr(8, 40, 48, 48))
	sendCtrlShiftF()
	if searchInChat {
		t.Fatal("Ctrl+Shift+F must be blocked while User Status popover is open")
	}

	// 3. 0x303 text input and 0x403 mouse wheel are blocked behind all 4 Wave 5 popovers.
	draft = ""
	focus = "draft"
	offset = 0
	mx, my = navW+40, listY+40
	sendText := func(txt string) {
		var te [64]byte
		binary.LittleEndian.PutUint32(te[0:], 0x303)
		copy(te[12:44], txt)
		d := false
		handleLoopEvent(&te, &mx, &my, &d)
	}
	sendWheel := func(dy int32) {
		var we [64]byte
		binary.LittleEndian.PutUint32(we[0:], 0x403)
		binary.LittleEndian.PutUint32(we[20:], uint32(dy))
		d := false
		handleLoopEvent(&we, &mx, &my, &d)
	}
	sendText("leak")
	sendWheel(-3)
	if draft != "" || offset != 0 {
		t.Fatalf("userStatusPopover leaked text/wheel: draft=%q offset=%d", draft, offset)
	}
	closeUserStatusPopover()

	openBizToolsPopover(rr(8, 600, 48, 48))
	sendText("leak")
	sendWheel(-3)
	if draft != "" || offset != 0 {
		t.Fatalf("bizToolsPopover leaked text/wheel: draft=%q offset=%d", draft, offset)
	}
	closeBizToolsPopover()

	openZCloudPopover(rr(8, 540, 48, 48))
	sendText("leak")
	sendWheel(-3)
	if draft != "" || offset != 0 {
		t.Fatalf("zcloudPopover leaked text/wheel: draft=%q offset=%d", draft, offset)
	}
	closeZCloudPopover()

	// BankCard popover blocks text and background wheel, while still scrolling itself when cursor is inside.
	openBankCardPopover(rr(420, 620, 32, 32))
	bankCardPop.bounds = shellRect{X: 300, Y: 300, W: 345, H: 240}
	bankCardPop.contentH = 500
	bankCardPop.viewH = 180
	bankCardPop.scrollY = 0
	sendText("leak")
	if draft != "" {
		t.Fatalf("bankCardPopover leaked text: draft=%q", draft)
	}
	mx, my = 350, 350
	sendWheel(-1)
	if bankCardPop.scrollY <= 0 || offset != 0 {
		t.Fatalf("bankCardPopover wheel mismatch: scrollY=%d offset=%d", bankCardPop.scrollY, offset)
	}
	closeBankCardPopover()

	// 4. Z-order alignment (shortcuts > settings > biz > todo) on key/Esc dispatch.
	openTodoEditorForThread(selected, inbox.Message{})
	openQuickMsgManagerModal()
	openSettingsModal(settingsTabGeneral)
	openShortcutsModal()
	if !shortcutsModalOpen() || !settingsModalOpen() || !bizOverlayOpen() || !todoModalOpen() {
		t.Fatalf("expected all 4 modals open for Z-order check")
	}
	keyDown(27, false)
	if shortcutsModalOpen() || !settingsModalOpen() || !bizOverlayOpen() || !todoModalOpen() {
		t.Fatalf("Esc 1 should close shortcuts first: shortcuts=%v settings=%v biz=%v todo=%v",
			shortcutsModalOpen(), settingsModalOpen(), bizOverlayOpen(), todoModalOpen())
	}
	keyDown(27, false)
	if settingsModalOpen() || !bizOverlayOpen() || !todoModalOpen() {
		t.Fatalf("Esc 2 should close settings before biz/todo: settings=%v biz=%v todo=%v",
			settingsModalOpen(), bizOverlayOpen(), todoModalOpen())
	}
	keyDown(27, false)
	if bizOverlayOpen() || !todoModalOpen() {
		t.Fatalf("Esc 3 should close biz before todo: biz=%v todo=%v",
			bizOverlayOpen(), todoModalOpen())
	}
	keyDown(27, false)
	if todoModalOpen() {
		t.Fatal("Esc 4 should close todo modal")
	}
}
