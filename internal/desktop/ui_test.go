package desktop

import (
	"os"
	"runtime"
	"strings"
	"testing"

	"zalo-go/internal/inbox"
)

func resetUITestState(t *testing.T) {
	t.Helper()
	oldLive, oldOnline, oldLocal, oldGroups := live, online, local, groups
	oldPeople := append([]thread(nil), people...)
	oldSelected, oldInfo, oldOff, oldHov := selected, infoOpen, offset, hovering
	oldQ, oldU, oldFilter, oldSettings, oldContacts := query, unread, filter, settings, contactsOnly
	oldGallery, oldDraft, oldFocus, oldEditor := gallery, draft, focus, editor
	oldTheme, oldW, oldH := theme, W, H
	oldSheet, oldMenu, oldHits := sheet, menuItems, hits
	oldCompact, oldMoreMenu, oldNavPop := compactShowChat, convMoreMenuOpen, navPopover
	oldTab := activeNavTab
	oldSearch, oldRestore := searchInChat, wasInfoOpenBeforeSearch
	searchInChat, wasInfoOpenBeforeSearch = false, false
	oldSent1, hadSent1 := sent[1]

	dismissSheet()
	closeMenu()
	closeGlobalSearch()
	closeSettingsModal()
	closeShortcutsModal()
	closeUserStatusPopover()
	closeBizToolsPopover()
	closeZCloudPopover()
	closeBankCardPopover()
	closeTodoModals()
	closeBizModals()
	desktopOS.recentSearch.reset()
	resetRightPanel()
	activeNavTab = TabMessages
	compactShowChat = false
	convMoreMenuOpen = false
	navPopover = ""
	live = false
	online = nil
	local = nil
	groups = nil
	people = append([]thread(nil), sampleThreads...)
	selected = 3
	infoOpen = true
	offset = 0
	hovering = -1
	query = ""
	unread = false
	filter = false
	settings = false
	contactsOnly = false
	gallery = -1
	draft = ""
	focus = ""
	editor = draftEditor{}
	theme = day
	W, H = 1352, 824
	hits = nil
	delete(sent, 1)

	t.Cleanup(func() {
		dismissSheet()
		closeMenu()
		closeSettingsModal()
		closeShortcutsModal()
		closeUserStatusPopover()
		closeBizToolsPopover()
		closeZCloudPopover()
		closeBankCardPopover()
		closeTodoModals()
		closeBizModals()
		live, online, local, groups = oldLive, oldOnline, oldLocal, oldGroups
		people = oldPeople
		selected, infoOpen, offset, hovering = oldSelected, oldInfo, oldOff, oldHov
		query, unread, filter, settings, contactsOnly = oldQ, oldU, oldFilter, oldSettings, oldContacts
		gallery, draft, focus, editor = oldGallery, oldDraft, oldFocus, oldEditor
		theme, W, H = oldTheme, oldW, oldH
		sheet, menuItems, hits = oldSheet, oldMenu, oldHits
		compactShowChat, convMoreMenuOpen, navPopover = oldCompact, oldMoreMenu, oldNavPop
		activeNavTab = oldTab
		searchInChat, wasInfoOpenBeforeSearch = oldSearch, oldRestore
		closeGlobalSearch()
		desktopOS.recentSearch.reset()
		resetRightPanel()
		if hadSent1 {
			sent[1] = oldSent1
		} else {
			delete(sent, 1)
		}
	})
}

func TestSelectionAndComposer(t *testing.T) {
	resetUITestState(t)
	// The second tab is "Khác" (not the old "Chưa đọc" tab);
	// unread filtering lives in the inline "Phân loại ▾" popover.
	l := computeShellLayout(W, H, infoOpen)
	click(l.OtherTab.cx(), l.OtherTab.cy(), false)
	if unread || filter {
		t.Fatal("other tab should not toggle unread filter")
	}
	click(l.LabelFilterBtn.cx(), l.LabelFilterBtn.cy(), false)
	if !filter {
		t.Fatal("filter popup did not open")
	}
	click(l.FilterPopup.cx(), l.FilterPopup.Y+86, false)
	if !filter || !unread || len(visibleRows()) != 2 || visibleRows()[0] != 1 || visibleRows()[1] != 2 {
		t.Fatal("unread list")
	}
	keyDown(27, false)
	if filter {
		t.Fatal("Esc did not dismiss filter popover")
	}
	click(138, listY+15, false)
	if selected != 1 || people[1].pending {
		t.Fatal("selection")
	}
	// Selecting the next unread conversation moves selection from 1 to 2.
	if vis := visibleRows(); len(vis) != 1 || vis[0] != 2 {
		t.Fatal("remaining unread list")
	}
	click(138, listY+15, false)
	if selected != 2 || people[2].pending || len(visibleRows()) != 0 {
		t.Fatal("next conversation selection")
	}
	// Clear unread filter via inline "×" clear button on active "Chưa đọc ×" pill.
	lActive := computeShellLayout(W, H, infoOpen)
	if lActive.LabelFilterClearBtn.W <= 0 {
		t.Fatal("expected inline clear × button when unread filter active")
	}
	click(lActive.LabelFilterClearBtn.cx(), lActive.LabelFilterClearBtn.cy(), false)
	if filter || unread || len(visibleRows()) != len(people) {
		t.Fatal("all filter")
	}
	// Select another conversation in the full list before testing search Enter.
	click(138, listY+3*rowH+15, false)
	if selected != 3 {
		t.Fatal("full list selection")
	}
	keyDown(102, true)
	if focus != "search" {
		t.Fatal("search focus")
	}
	query = "MY PHAN"
	if len(visibleRows()) != 1 || visibleRows()[0] != 1 {
		t.Fatal("search")
	}
	keyDown(13, false)
	if query != "" || selected != 1 {
		t.Fatal("enter on search")
	}
	click(navEnd+60, H-31, false)
	if focus != "draft" {
		t.Fatal("composer focus")
	}
	appendInput("Chào bạn ớ")
	if draft != "Chào bạn ớ" {
		t.Fatal("vietnamese input")
	}
	keyDown(8, false)
	if draft != "Chào bạn " {
		t.Fatal("utf8 deletion")
	}
	keyDown(13, false)
	if sent[1] != "Chào bạn " || draft != "" {
		t.Fatal("local draft")
	}
}
func TestResponsivePanel(t *testing.T) {
	resetUITestState(t)
	W = 1352
	click(split()-31, 60, false)
	if panel() {
		t.Fatal("hide panel")
	}
	click(W-31, 60, false)
	if !panel() {
		t.Fatal("show panel")
	}
	rpOpenMediaMessage(inbox.Message{Image: 1})
	if gallery != 0 {
		t.Fatal("open gallery")
	}
	keyDown(1073741903, false)
	if gallery != 1 {
		t.Fatal("next photo")
	}
	keyDown(27, false)
	if gallery != -1 {
		t.Fatal("close gallery")
	}
	W = 960
	if split() != 960 {
		t.Fatal("narrow")
	}
	keyDown(100, true)
	if theme != night {
		t.Fatal("dark")
	}
}
func TestTextAndThumbnails(t *testing.T) {
	for _, s := range []string{"Phân loại", "Thông tin hội thoại", "Chưa đọc", "Ảnh/Video", "Chào bạn ơi!"} {
		f := getFace(0, 15)
		for _, r := range s {
			if _, ok := f.GlyphAdvance(r); !ok {
				t.Fatalf("missing %c", r)
			}
		}
	}
	for _, n := range []string{"like.png", "heart.png", av(0), pic(0), "pdf.png"} {
		im := thumbnail(n, 22, 22, 0)
		if len(im.Pix) != 22*22*4 {
			t.Fatal(n)
		}
	}
}
func TestGPUPixels(t *testing.T) {
	resetUITestState(t)
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires local SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	initSDL(true)
	defer shutdown()
	verify := func(x, y int, want uint32) {
		b := rr(x, y, 1, 1)
		var px [4]byte
		check(api.RenderReadPixels(renderer, &b, rgba32, &px[0], 4))
		have := uint32(px[0])<<16 | uint32(px[1])<<8 | uint32(px[2])
		if have != want {
			t.Fatalf("(%d,%d) got #%06x, want #%06x", x, y, have, want)
		}
	}
	for _, p := range []palette{day, night} {
		theme = p
		scene()
		verify(3, 34, p.nav)
		verify(95, titleH+19, p.field)
		verify(navEnd+12, top+198, p.chat)
		verify(navEnd-23, listY+3*rowH+40, p.selected)
		verify(W-4, 60, p.bg)
		verify(navEnd+70, H-composerH-616, p.received)
		verify(split()-29, H-composerH-90, p.sent)
		api.RenderPresent(renderer)
	}
	for i := range people {
		choose(i)
		scene()
		api.RenderPresent(renderer)
	}
	for i := 0; i < 8; i++ {
		gallery = i
		scene()
		api.RenderPresent(renderer)
	}
	gallery = -1
	infoOpen = false
	draft = strings.Repeat("Đây là tin nhắn thử. ", 20)
	scene()
	api.RenderPresent(renderer)
}
