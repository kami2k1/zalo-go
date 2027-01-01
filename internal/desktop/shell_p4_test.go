package desktop

import (
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestShellP4TitlebarPadlockAndCaptionButtons(t *testing.T) {
	resetUITestState(t)
	oldFocused := windowFocused
	oldLock := screenLock
	t.Cleanup(func() {
		windowFocused = oldFocused
		screenLock = oldLock
	})

	l := computeShellLayout(1352, 824, true)
	if l.LockBtn.W != 52 || l.MinBtn.W != 52 || l.MaxBtn.W != 52 || l.CloseBtn.W != 52 {
		t.Fatalf("caption buttons must be 52px wide: lock=%+v min=%+v max=%+v close=%+v", l.LockBtn, l.MinBtn, l.MaxBtn, l.CloseBtn)
	}
	if l.LockBtn.X != 1352-208 || l.MinBtn.X != 1352-156 || l.MaxBtn.X != 1352-104 || l.CloseBtn.X != 1352-52 {
		t.Fatalf("caption buttons X positions mismatch: lock=%d min=%d max=%d close=%d", l.LockBtn.X, l.MinBtn.X, l.MaxBtn.X, l.CloseBtn.X)
	}
	if l.LockBtn.H != titleH || l.CloseBtn.H != titleH {
		t.Fatalf("caption buttons must span titleH=%d, got lock=%d close=%d", titleH, l.LockBtn.H, l.CloseBtn.H)
	}

	// Unfocused dimming token (--BA30).
	if got := titlebarUnfocusedInk(day); got != 0xa0a2a4 {
		t.Fatalf("light unfocused titlebar ink = #%06x, want #a0a2a4", got)
	}
	if got := titlebarUnfocusedInk(night); got != 0x595b5c {
		t.Fatalf("dark unfocused titlebar ink = #%06x, want #595b5c", got)
	}

	// Clicking LockBtn without passcode opens the 404px Create App Lock modal (Wave 5B P5B-07).
	screenLock = screenLockState{}
	click(l.LockBtn.cx(), l.LockBtn.cy(), false)
	if !settingsModalOpen() || !lockModalUI.open || lockModalUI.mode != "create" {
		t.Fatalf("LockBtn without passcode should open 404px create modal, got settingsModalOpen=%v lockModalOpen=%v mode=%q", settingsModalOpen(), lockModalUI.open, lockModalUI.mode)
	}
	closeSettingsModal()

	// Clicking LockBtn when passcode is already configured locks immediately ("unlock").
	screenLock = screenLockState{
		prefs: screenLockPrefs{
			Verifier: make([]byte, 32),
		},
	}
	click(l.LockBtn.cx(), l.LockBtn.cy(), false)
	if !screenLock.open() || screenLock.mode != "unlock" {
		t.Fatalf("LockBtn with enabled passcode should lock immediately mode=unlock, got open=%v mode=%q", screenLock.open(), screenLock.mode)
	}
}

func TestShellP4CompactSinglePaneBreakpoint(t *testing.T) {
	resetUITestState(t)
	if !isCompactLayout(550) || !isCompactLayout(880) || isCompactLayout(881) || isCompactLayout(1352) {
		t.Fatal("compact breakpoint threshold must be W <= 880")
	}

	W, H = 800, 650
	compactShowChat = false
	lList := computeShellLayout(W, H, true)
	if !lList.CompactMode || lList.CompactShowChat {
		t.Fatalf("expected compact list mode, got %+v", lList)
	}
	if lList.ConvPane.X != navW || lList.ConvPane.W != W-navW {
		t.Fatalf("compact list pane must fill navW..W (%d..%d), got %+v", navW, W, lList.ConvPane)
	}
	if panel() || panelOverlay() {
		// In compact list mode right panel isn't docked; verify chatLeft when toggled.
	}

	// Clicking a conversation row in compact list mode selects it and switches to full-width chat pane.
	click(navW+40, listY+20, false)
	if !compactShowChat {
		t.Fatal("selecting a conversation in compact mode must switch to chat pane")
	}
	if chatLeft() != navW || split() != W {
		t.Fatalf("compact chat pane must fill navW..W (%d..%d), got chatLeft=%d split=%d", navW, W, chatLeft(), split())
	}
	lChat := computeShellLayout(W, H, false)
	if !lChat.CompactShowChat || lChat.ChatHeader.X != navW || lChat.ChatHeader.W != W-navW {
		t.Fatalf("compact chat header must fill navW..W, got %+v", lChat.ChatHeader)
	}

	// Compact back callback returns to conversation list.
	if headerCompactBackFn == nil || !headerCompactBackFn() {
		t.Fatal("headerCompactBackFn must report true in compact chat mode")
	}
	headerCompactBackClickFn()
	if compactShowChat {
		t.Fatal("headerCompactBackClickFn must return to compact conversation list")
	}
}

func TestShellP4NavRailExactSlotsOverflowAndUnread(t *testing.T) {
	resetUITestState(t)
	testSocialState(t)
	oldTodo := enableTodoNavTab
	oldLastMsgClick := navLastMsgClick
	t.Cleanup(func() {
		enableTodoNavTab = oldTodo
		navLastMsgClick = oldLastMsgClick
	})

	// Default top rail has ONLY Messages + Contacts (NavTodo hidden).
	enableTodoNavTab = false
	l := computeShellLayout(1352, 824, true)
	if l.NavMessages.cy() != 120 || l.NavContacts.cy() != 176 {
		t.Fatalf("expected Messages cy=120 Contacts cy=176, got %d / %d", l.NavMessages.cy(), l.NavContacts.cy())
	}
	if l.NavTodo.H != 0 {
		t.Fatalf("expected NavTodo hidden by default, got %+v", l.NavTodo)
	}

	// Bottom rail exact 12px padding & divider BELOW Cloud của tôi and ABOVE Screenshot.
	if l.NavSettings.cy() != 824-40 || l.NavTools.cy() != 824-96 || l.NavScreenshot.cy() != 824-152 {
		t.Fatalf("bottom nav anchors diverged: settings=%d tools=%d screenshot=%d", l.NavSettings.cy(), l.NavTools.cy(), l.NavScreenshot.cy())
	}
	if l.NavDividerY != 824-188 {
		t.Fatalf("nav divider Y = %d, want %d", l.NavDividerY, 824-188)
	}
	if l.NavCloud.cy() != 824-224 || l.NavZCloud.cy() != 824-280 {
		t.Fatalf("cloud anchors diverged: cloud=%d zcloud=%d", l.NavCloud.cy(), l.NavZCloud.cy())
	}
	if l.NavCloud.bottom() > l.NavDividerY || l.NavDividerY >= l.NavScreenshot.Y {
		t.Fatalf("divider must sit below Cloud (%d) and above Screenshot (%d), got %d", l.NavCloud.bottom(), l.NavScreenshot.Y, l.NavDividerY)
	}

	// Short window H < 540 folds Cloud & zCloud into NavOverflow (...).
	lShort := computeShellLayout(1352, 500, true)
	if lShort.NavOverflow.H == 0 || lShort.NavCloud.H != 0 || lShort.NavZCloud.H != 0 {
		t.Fatalf("expected overflow fold at H=500, got overflow=%+v cloud=%+v zcloud=%+v", lShort.NavOverflow, lShort.NavCloud, lShort.NavZCloud)
	}

	// Unmuted unread total excludes muted, hidden, and left threads.
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("10", "Unmuted A", 3)
	s.Describe("11", "Muted B", 3)
	s.Describe("12", "Hidden C", 3)
	s.Describe("13", "Left D", 3)
	s.ReplaceMarks(map[model.ID]bool{"10": true, "11": true, "12": true, "13": true})
	installGroups(s, 4)
	groups.rows[0].Unread = 3
	groups.rows[1].Unread = 4
	groups.rows[1].Muted = true
	groups.rows[2].Unread = 5
	groups.rows[3].Unread = 2
	groups.rows[3].Left = true
	h := knownHiddenState()
	h.snapshot.Threads["12"] = true
	online = &network{hidden: h}
	if got := groups.unmutedTotalUnread(); got != 3 {
		t.Fatalf("unmutedTotalUnread() = %d, want 3 (muted/hidden/left excluded)", got)
	}

	// Double-clicking NavMessages jumps to next unread conversation.
	online = nil
	groups.rows[0].Unread = 0
	groups.rows[0].MarkOnly = false
	groups.rows[1].Muted = false
	groups.rows[1].Unread = 2
	groups.rows[2].Unread = 1
	groups.filter()
	selected = 0
	navLastMsgClick = time.Now()
	if !desktopClick(l.NavMessages.cx(), l.NavMessages.cy()) {
		t.Fatal("NavMessages click not handled")
	}
	if selected != 1 {
		t.Fatalf("double-click NavMessages should jump to unread slot 1, got %d", selected)
	}
}

func TestShellP4InlineFilterPopoverMultiSelectAndMoreMenu(t *testing.T) {
	resetUITestState(t)
	testSocialState(t)
	s := inbox.NewPrivate()
	defer s.Close()
	s.DescribeWithAvatar("u1", "Khách VIP", 0, "")
	s.DescribeWithAvatar("u2", "Đối tác", 0, "")
	s.DescribeWithAvatar("u3", "Người lạ X", 0, "")
	s.Describe("4", "Nhóm Khác", 4)
	s.ReplaceMarks(map[model.ID]bool{"u1": true, "u2": true, "4": true})
	installGroups(s, 4)
	groups.rows[0].Direct = true
	groups.rows[0].Friend = true
	groups.rows[1].Direct = true
	groups.rows[1].Friend = true
	groups.rows[2].Direct = true
	groups.rows[2].Friend = false // stranger
	personal().Folders.Other = map[model.ID]bool{"4": true}

	online = &network{hidden: knownHiddenState()}
	applyAccountLabels([]model.Label{
		{ID: 1, Text: "VIP", Color: "#e53935", Conversations: []string{"1"}},
		{ID: 2, Text: "Công việc", Color: "#1e88e5", Conversations: []string{"2"}},
	})
	groups.filter()

	// Idle pill label is "Phân loại".
	if _, text, active := computeFilterPillWidth(); text != "Phân loại" || active {
		t.Fatalf("idle pill = (%q, %v), want (\"Phân loại\", false)", text, active)
	}

	// Open inline "Phân loại ▾" popover.
	l := computeShellLayout(W, H, infoOpen)
	if !desktopClick(l.LabelFilterBtn.cx(), l.LabelFilterBtn.cy()) || !filter {
		t.Fatal("LabelFilterBtn did not open inline popover")
	}
	_, hits := buildLabelFilterPopoverHits()
	clickKey := func(k string) {
		t.Helper()
		for _, h := range hits {
			if h.key == k {
				if !labelFilterPopoverClick(h.rect.cx(), h.rect.cy()) {
					t.Fatalf("popover click on %q failed", k)
				}
				return
			}
		}
		t.Fatalf("popover key %q not found in hits", k)
	}

	// Multi-select label:1 + label:2 + unread radio in one session without closing popover.
	clickKey("status:unread")
	clickKey("tag:label:1")
	clickKey("tag:label:2")
	if !filter {
		t.Fatal("popover must stay open during multi-select")
	}
	if !unread || !groups.hasLabelSelected("label:1") || !groups.hasLabelSelected("label:2") {
		t.Fatalf("multi-select state missing: unread=%v labels=%v", unread, groups.labels)
	}
	if _, text, active := computeFilterPillWidth(); text != "Chưa đọc, 2 thẻ" || !active {
		t.Fatalf("multi-select pill = (%q, %v), want (\"Chưa đọc, 2 thẻ\", true)", text, active)
	}
	if vis := groups.visible(); len(vis) != 2 {
		t.Fatalf("expected 2 unread rows matching label:1 OR label:2, got %v", vis)
	}

	// Toggle stranger checkbox on and clear unread -> includes stranger u3 too.
	clickKey("status:all")
	clickKey("tag:stranger")
	if !groups.strangerOnly {
		t.Fatal("stranger filter checkbox did not toggle on")
	}
	if _, text, active := computeFilterPillWidth(); text != "3 thẻ" || !active {
		t.Fatalf("3-tag pill = (%q, %v), want (\"3 thẻ\", true)", text, active)
	}
	if vis := groups.visible(); len(vis) != 3 {
		t.Fatalf("expected 3 priority rows (label:1, label:2, stranger), got %v", vis)
	}

	// Dismiss popover and click inline × clear button on pill.
	keyDown(27, false)
	if filter {
		t.Fatal("Esc should close popover")
	}
	lActive := computeShellLayout(W, H, infoOpen)
	if lActive.LabelFilterClearBtn.W <= 0 {
		t.Fatal("active filter pill must expose inline × clear button")
	}
	if !desktopClick(lActive.LabelFilterClearBtn.cx(), lActive.LabelFilterClearBtn.cy()) {
		t.Fatal("inline × clear button click failed")
	}
	if unread || groups.hasActiveLabelOrStranger() {
		t.Fatalf("inline × failed to clear filters: unread=%v labels=%v stranger=%v", unread, groups.labels, groups.strangerOnly)
	}

	// Filter "..." button opens anchored convMoreMenuOpen (NOT directoryMenu) and marks ONLY active folder read.
	online = nil // test local store markFolderRead cleanly
	if !desktopClick(l.MoreFilterBtn.cx(), l.MoreFilterBtn.cy()) || !convMoreMenuOpen || len(menuItems) > 0 {
		t.Fatalf("filter ... must open convMoreMenuOpen instead of directoryMenu: more=%v menuItems=%d", convMoreMenuOpen, len(menuItems))
	}
	_, moreHits := buildConvMorePopoverHits()
	if len(moreHits) == 0 || moreHits[0].key != "more:mark-read" {
		t.Fatalf("expected more:mark-read item, got %+v", moreHits)
	}
	convMorePopoverClick(moreHits[0].rect.cx(), moreHits[0].rect.cy())
	if convMoreMenuOpen {
		t.Fatal("convMoreMenuOpen should close after mark-read")
	}
	// Priority chats u1, u2 cleared; Other folder chat g4 MUST remain unread!
	if groups.rows[0].Unread != 0 || groups.rows[1].Unread != 0 {
		t.Fatalf("priority unread chats were not cleared: u1=%d u2=%d", groups.rows[0].Unread, groups.rows[1].Unread)
	}
	if groups.rows[3].Unread == 0 {
		t.Fatal("Other folder chat g4 must NOT be cleared when marking Priority folder read")
	}
}

func TestShellP4InlineGlobalSearchRecentAndShortcuts(t *testing.T) {
	resetUITestState(t)
	testSocialState(t)

	// Ctrl+K opens inline global search & swaps AddFriend/CreateGroup for "Đóng" (64x32).
	keyDown('k', true)
	if !searchActive() || !globalSearch.active || focus != "search" {
		t.Fatalf("Ctrl+K must activate inline global search: active=%v focus=%q", globalSearch.active, focus)
	}
	lSearch := computeShellLayout(W, H, infoOpen)
	if lSearch.SearchField.W != 244 || lSearch.CloseSearchBtn.W != 64 || lSearch.CloseSearchBtn.H != 32 {
		t.Fatalf("active search header geometry mismatch: box=%+v close=%+v", lSearch.SearchField, lSearch.CloseSearchBtn)
	}

	// Recent search store unified with monotonic version + reset + delete support.
	desktopOS.recentSearch.setSnapshot(searchRecentSnapshot{Version: 99, ListKeyword: []string{"stale"}})
	desktopOS.recentSearch.reset()
	v0 := desktopOS.recentSearch.currentVersion()
	if v0 != 0 || len(desktopOS.recentSearch.keywords()) != 0 || len(desktopOS.recentSearch.recentEntries()) != 0 {
		t.Fatalf("recentSearch.reset() did not clear higher-version snapshot: v0=%d kw=%v rec=%v", v0, desktopOS.recentSearch.keywords(), desktopOS.recentSearch.recentEntries())
	}
	desktopOS.recentSearch.recordLocalKeyword("hợp đồng")
	desktopOS.recentSearch.recordLocalRecent(recentSearchEntry{ID: "u9", Type: 0, Name: "Lan Anh"})
	if v1 := desktopOS.recentSearch.currentVersion(); v1 <= v0 || len(desktopOS.recentSearch.keywords()) != 1 || len(desktopOS.recentSearch.recentEntries()) != 1 {
		t.Fatalf("recent search store did not record entries monotonically: v0=%d v1=%d kw=%v rec=%v", v0, v1, desktopOS.recentSearch.keywords(), desktopOS.recentSearch.recentEntries())
	}
	desktopOS.recentSearch.removeLocalKeyword("hợp đồng")
	desktopOS.recentSearch.removeLocalRecent("u9")
	if len(desktopOS.recentSearch.keywords()) != 0 || len(desktopOS.recentSearch.recentEntries()) != 0 {
		t.Fatalf("recent search delete failed: kw=%v rec=%v", desktopOS.recentSearch.keywords(), desktopOS.recentSearch.recentEntries())
	}

	// Ctrl+V when search focused pastes into query, NOT draft!
	set, get, free := api.SetClipboardText, api.GetClipboardText, api.Free
	t.Cleanup(func() { api.SetClipboardText, api.GetClipboardText, api.Free = set, get, free })
	clipBuf := append([]byte("0912345678"), 0)
	api.GetClipboardText = func() *byte { return &clipBuf[0] }
	api.Free = func(*byte) {}
	draft = "giữ nguyên"
	keyDown(118, true) // Ctrl+V
	if query != "0912345678" || draft != "giữ nguyên" {
		t.Fatalf("Ctrl+V in search must paste into query without touching draft: query=%q draft=%q", query, draft)
	}
	if globalSearch.phoneQuery != "0912345678" {
		t.Fatalf("phone lookup candidate not detected: %q", globalSearch.phoneQuery)
	}

	// 100-rune search input cap.
	query = ""
	longStr := strings.Repeat("ă", 120)
	appendSearchInput(longStr)
	if got := utf8.RuneCountInString(query); got != maxSearchQueryRunes {
		t.Fatalf("search query rune cap = %d, want %d", got, maxSearchQueryRunes)
	}

	// File extension filter & PC asset icon mapping.
	if !fileExtFilterMatch("baocao.pdf", "pdf") || fileExtFilterMatch("baocao.docx", "pdf") {
		t.Fatal("fileExtFilterMatch pdf mismatch")
	}
	if got := fileAssetIconName("slide.pptx"); got != "File_Powerpoint_48_Colored.svg" {
		t.Fatalf("fileAssetIconName pptx = %q", got)
	}

	// Hidden PIN detection in global search.
	h := knownHiddenState()
	h.snapshot.PIN = hashHiddenPIN("1234")
	online = &network{hidden: h}
	if !matchesHiddenSearchPIN("1234") || matchesHiddenSearchPIN("0000") {
		t.Fatal("matchesHiddenSearchPIN failed")
	}
	online = nil

	// Esc closes inline global search & clears query.
	keyDown(27, false)
	if globalSearch.active || query != "" {
		t.Fatalf("Esc should close global search: active=%v query=%q", globalSearch.active, query)
	}

	// Alt+2 switches to Contacts -> Friends; Alt+3 -> Contacts -> Groups; Alt+1 -> Messages.
	sendAlt := func(ch byte) {
		var ev [64]byte
		ev[0] = 0x00
		ev[1] = 0x03 // 0x300 SDL_KEYDOWN
		ev[20] = ch
		ev[25] = 0x01 // KMOD_LALT
		mx, my, dirty := 0, 0, false
		handleLoopEvent(&ev, &mx, &my, &dirty)
	}
	sendAlt('2')
	if !contactsOnly || contactsWorkspace.section != contactSectionFriends {
		t.Fatalf("Alt+2 failed: contactsOnly=%v section=%v", contactsOnly, contactsWorkspace.section)
	}
	sendAlt('3')
	if !contactsOnly || contactsWorkspace.section != contactSectionGroups {
		t.Fatalf("Alt+3 failed: contactsOnly=%v section=%v", contactsOnly, contactsWorkspace.section)
	}
	// Vietnamese IME preedit in Right Panel search stays in rpSearch and never leaks to draft.
	focus = "rpSearch"
	rightPanel.search.focused = true
	draft = "giữ"
	if !setComposition("đang gõ", 0, 7) || rightPanel.search.preedit != "đang gõ" || focus != "rpSearch" || draft != "giữ" {
		t.Fatalf("rpSearch IME composition leaked: preedit=%q focus=%q draft=%q", rightPanel.search.preedit, focus, draft)
	}
	setComposition("", 0, 0)
	rightPanel.search.focused = false
	focus = ""
}

func TestShellP4ConvRowMetadataClockHoverMoreAndTitlebar(t *testing.T) {
	resetUITestState(t)
	testSocialState(t)

	// 1. Exact Zalo PC clockLabelAt formatting across all ranges.
	now := time.Date(2026, 12, 18, 15, 30, 0, 0, time.Local)
	cases := []struct {
		at   time.Time
		want string
	}{
		{now.Add(-20 * time.Second), "Vài giây"},
		{now.Add(-5 * time.Minute), "5 phút"},
		{now.Add(-3 * time.Hour), "3 giờ"},
		{now.AddDate(0, 0, -1), "Hôm qua"},
		{now.AddDate(0, 0, -4), "4 ngày"},
		{time.Date(2026, 10, 5, 10, 0, 0, 0, time.Local), "05/10"},
		{time.Date(2025, 10, 5, 10, 0, 0, 0, time.Local), "05/10/25"},
	}
	for _, tc := range cases {
		if got := clockLabelAt(tc.at.UnixMilli(), now); got != tc.want {
			t.Fatalf("clockLabelAt(%v) = %q, want %q", tc.at, got, tc.want)
		}
	}

	// 2. Store metadata propagation (MarkOnly, IsCommunity, MemberAvatars, LastSelf, LastRecalled, HasMention).
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("1", "Cộng đồng Go", 12)
	s.Describe("2", "Nhóm Dev", 5)
	s.SetGroupMeta("1", true, []string{"https://a.test/1.jpg", "https://a.test/2.jpg"})
	s.ReplaceMarks(map[model.ID]bool{"1": true})
	installGroups(s, 2)

	if !groups.rows[0].IsCommunity || len(groups.rows[0].MemberAvatars) != 2 {
		t.Fatalf("SetGroupMeta not propagated: community=%v avatars=%v", groups.rows[0].IsCommunity, groups.rows[0].MemberAvatars)
	}
	if !groups.rows[0].MarkOnly {
		t.Fatal("manual mark must set Row.MarkOnly=true")
	}
	// MarkOnly produces 10px dot badge (NOT count "1").
	realUnread := groups.rows[0].Unread
	if groups.rows[0].MarkOnly {
		realUnread = 0
	}
	if b := unreadBadgeFor(realUnread, groups.rows[0].MarkOnly, false); b.Kind != unreadBadgeDot {
		t.Fatalf("MarkOnly row should render dot badge, got %v", b.Kind)
	}

	// Non-live window title formats "Zalo - <Name>" (not "Zalo Go - ...").
	if !strings.HasPrefix(groups.summary, "Zalo - ") || strings.HasPrefix(groups.summary, "Zalo Go") {
		t.Fatalf("titlebar summary = %q, want \"Zalo - <Name>\"", groups.summary)
	}

	// 3. Sender prefix + mini preview glyph & recall italic rules.
	groups.rows[0].Received = 1
	groups.rows[0].LastSelf = true
	if got := convSenderPrefix(groups.rows[0]); got != "Bạn: " {
		t.Fatalf("self prefix = %q, want \"Bạn: \"", got)
	}
	groups.rows[0].LastSelf = false
	groups.rows[0].LastSender = "Minh"
	if got := convSenderPrefix(groups.rows[0]); got != "Minh: " {
		t.Fatalf("group peer prefix = %q, want \"Minh: \"", got)
	}
	groups.rows[0].LastRecalled = true
	if meta := convPreviewIcon(groups.rows[0], "Tin nhắn đã thu hồi", false); meta.iconName != "" || !meta.italic || meta.text != "Tin nhắn đã thu hồi" {
		t.Fatalf("recalled preview mismatch: %+v", meta)
	}
	groups.rows[0].LastRecalled = false
	groups.rows[0].LastMsgType = string(model.MsgTypePhoto)
	groups.rows[0].Preview = "[Hình ảnh]"
	if meta := convPreviewIcon(groups.rows[0], "[Hình ảnh]", false); meta.iconName != "icon-outline-picture" || meta.italic || meta.text != "Hình ảnh" {
		t.Fatalf("photo preview mismatch: %+v", meta)
	}

	// 4. Hover "..." button click opens threadMenu WITHOUT switching selected conversation.
	selected = 0
	hovering = 1
	row1Y := listY + rowH
	paneR := convPaneRight()
	idx, overMore := convRowMoreHit(paneR-24, row1Y+22)
	if idx != 1 || !overMore {
		t.Fatalf("expected convRowMoreHit on hovered row 1 top-right, got idx=%d overMore=%v", idx, overMore)
	}
	click(paneR-24, row1Y+22, false)
	if selected != 0 {
		t.Fatalf("clicking hover ... on row 1 must NOT switch selected (got %d, want 0)", selected)
	}
	if len(menuItems) == 0 {
		t.Fatal("clicking hover ... on row 1 must open threadMenu")
	}
}

func TestShellP4SDLRenderAllStates(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires local SDL2 (set TEST_GPU=1)")
	}
	resetUITestState(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	initSDL(true)
	defer shutdown()

	render := func() {
		scene()
		api.RenderPresent(renderer)
	}

	// 1. Light & Dark default + unfocused titlebar + hover states.
	for _, p := range []palette{day, night} {
		theme = p
		windowFocused = true
		render()
		windowFocused = false
		render()
		windowFocused = true
	}

	// 2. Inline "Phân loại ▾" popover + filter "..." menu popover.
	theme = day
	filter = true
	render()
	filter = false
	convMoreMenuOpen = true
	render()
	convMoreMenuOpen = false

	// 3. Inline global search (empty recent list & populated query results across tabs).
	openGlobalSearch()
	desktopOS.recentSearch.recordLocalKeyword("test")
	render()
	appendSearchInput("MY")
	for tab := searchTabAll; tab <= searchTabFiles; tab++ {
		globalSearch.tab = tab
		globalSearch.recompute(true)
		render()
	}
	closeGlobalSearch()

	// 4. Compact single-pane breakpoint (W=800 list & chat) and short window overflow (H=500).
	W, H = 800, 500
	api.SetWindowSize(win, int32(W), int32(H))
	compactShowChat = false
	render()
	compactShowChat = true
	render()
	compactShowChat = false
}
