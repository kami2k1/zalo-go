package desktop

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestSceneShellGeometryAndDPI(t *testing.T) {
	// Verify exact Zalo PC constants extracted from compact-app-pc.*.css.
	if titleH != 32 || navW != 64 || navEnd != 408 || rightW != 344 {
		t.Fatalf("core shell widths/heights diverged: titleH=%d navW=%d navEnd=%d rightW=%d", titleH, navW, navEnd, rightW)
	}
	if navH != 56 || rowH != 78 || listY != 128 || headerH != 68 || avaL != 48 || pcAvaXL != 56 || composerH != 90 {
		t.Fatalf("shell metrics diverged: navH=%d rowH=%d listY=%d headerH=%d avaL=%d pcAvaXL=%d composerH=%d",
			navH, rowH, listY, headerH, avaL, pcAvaXL, composerH)
	}

	windows := []struct {
		name          string
		w, h          int
		info          bool
		expectDocked  bool
		expectCompact bool
	}{
		{"compact-880", 880, 600, true, false, true},
		{"split-920", 920, 600, true, false, false},
		{"compact-1000", 1000, 720, true, false, false},
		{"dock-threshold", 1190, 720, true, true, false},
		{"default-wide", 1352, 824, true, true, false},
		{"ultrawide", 1920, 1080, true, true, false},
		{"panel-closed", 1352, 824, false, false, false},
	}
	dpis := []int{100, 125, 150}

	for _, winCase := range windows {
		for _, dpi := range dpis {
			l := computeScaledShellLayout(winCase.w, winCase.h, dpi, winCase.info)
			if l.DPIPct != dpi {
				t.Fatalf("%s@%d%%: got dpi=%d", winCase.name, dpi, l.DPIPct)
			}
			if l.PanelDocked != winCase.expectDocked {
				t.Fatalf("%s@%d%%: PanelDocked=%v want %v", winCase.name, dpi, l.PanelDocked, winCase.expectDocked)
			}
			if l.CompactMode != winCase.expectCompact {
				t.Fatalf("%s@%d%%: CompactMode=%v want %v", winCase.name, dpi, l.CompactMode, winCase.expectCompact)
			}
			// Nav rail flush on left, exact 64px logical width.
			if l.NavRail.X != 0 || l.NavRail.Y != 0 || l.NavRail.W != scaleShellPx(64, dpi) || l.NavRail.H != l.H {
				t.Fatalf("%s@%d%%: bad NavRail %+v", winCase.name, dpi, l.NavRail)
			}
			// Titlebar starts immediately after NavRail, spans to window right edge, with 4x 52x32 buttons (Lock/Min/Max/Close).
			if l.TitleBar.X != l.NavRail.right() || l.TitleBar.right() != l.W || l.TitleBar.H != scaleShellPx(32, dpi) {
				t.Fatalf("%s@%d%%: bad TitleBar %+v", winCase.name, dpi, l.TitleBar)
			}
			btnW := scaleShellPx(52, dpi)
			if l.LockBtn.W != btnW || l.MinBtn.W != btnW || l.MaxBtn.W != btnW || l.CloseBtn.W != btnW ||
				l.LockBtn.right() != l.MinBtn.X || l.MinBtn.right() != l.MaxBtn.X ||
				l.MaxBtn.right() != l.CloseBtn.X || l.CloseBtn.right() != l.W {
				t.Fatalf("%s@%d%%: bad 52x32 caption buttons lock=%+v min=%+v max=%+v close=%+v",
					winCase.name, dpi, l.LockBtn, l.MinBtn, l.MaxBtn, l.CloseBtn)
			}
			// Conv pane immediately right of NavRail (344px in split mode, full remaining width in compact list mode).
			wantConvW := scaleShellPx(344, dpi)
			if l.CompactMode {
				wantConvW = scaleShellPx(winCase.w-navW, dpi)
			}
			if l.ConvPane.X != l.NavRail.right() || l.ConvPane.Y != l.TitleBar.bottom() || l.ConvPane.W != wantConvW {
				t.Fatalf("%s@%d%%: bad ConvPane %+v wantW=%d", winCase.name, dpi, l.ConvPane, wantConvW)
			}
			// Priority and Other tabs do not overlap and fit inside FilterBar (no standalone funnel icon).
			if l.PriorityTab.right() > l.OtherTab.X {
				t.Fatalf("%s@%d%%: PriorityTab overlaps OtherTab: %+v vs %+v", winCase.name, dpi, l.PriorityTab, l.OtherTab)
			}
			if l.OtherTab.right() > l.LabelFilterBtn.X || l.LabelFilterBtn.right() > l.MoreFilterBtn.X {
				t.Fatalf("%s@%d%%: filter bar controls overlap: other=%+v label=%+v more=%+v",
					winCase.name, dpi, l.OtherTab, l.LabelFilterBtn, l.MoreFilterBtn)
			}
			if !l.CompactMode {
				// Chat header, timeline, composer tile cleanly without gaps or overlaps.
				if l.ChatHeader.X != l.ConvPane.right() || l.ChatHeader.right() != l.SplitX {
					t.Fatalf("%s@%d%%: bad ChatHeader %+v splitX=%d", winCase.name, dpi, l.ChatHeader, l.SplitX)
				}
				if l.Timeline.Y != l.ChatHeader.bottom() || l.Timeline.bottom() != l.Composer.Y || l.Composer.bottom() != l.H {
					t.Fatalf("%s@%d%%: vertical chat stack gap/overlap hdr=%+v tl=%+v comp=%+v H=%d",
						winCase.name, dpi, l.ChatHeader, l.Timeline, l.Composer, l.H)
				}
				// Header right action buttons strictly ordered left-to-right.
				if !(l.HeaderAddBtn.right() <= l.HeaderVoiceBtn.X &&
					l.HeaderVoiceBtn.right() <= l.HeaderVideoBtn.X &&
					l.HeaderVideoBtn.right() <= l.HeaderSearchBtn.X &&
					l.HeaderSearchBtn.right() <= l.HeaderInfoBtn.X &&
					l.HeaderInfoBtn.right() <= l.SplitX) {
					t.Fatalf("%s@%d%%: header buttons misordered/overflowing", winCase.name, dpi)
				}
			}
			// Self avatar remains inside NavRail (no fabricated green dot on SelfAvatar).
			if !l.NavRail.contains(l.SelfAvatar.cx(), l.SelfAvatar.cy()) {
				t.Fatalf("%s@%d%%: self avatar outside NavRail", winCase.name, dpi)
			}
			// Top nav buttons: ONLY Messages + Contacts by default (NavTodo hidden); divider sits below Cloud and above Screenshot.
			if l.NavMessages.bottom() >= l.NavContacts.Y {
				t.Fatalf("%s@%d%%: top nav buttons overlap", winCase.name, dpi)
			}
			if l.NavTodo.H != 0 {
				t.Fatalf("%s@%d%%: NavTodo must be hidden by default, got %+v", winCase.name, dpi, l.NavTodo)
			}
			if l.NavDividerY != scaleShellPx(winCase.h-188, dpi) || l.NavCloud.bottom() > l.NavDividerY || l.NavDividerY >= l.NavScreenshot.Y {
				t.Fatalf("%s@%d%%: bad NavDividerY=%d cloud=%+v screenshot=%+v", winCase.name, dpi, l.NavDividerY, l.NavCloud, l.NavScreenshot)
			}
			// Right panel docked seamlessly without overlapping chat pane.
			if l.PanelDocked {
				if l.RightPanel.X != l.SplitX || l.RightPanel.right() != l.W || l.RightPanel.W != scaleShellPx(344, dpi) {
					t.Fatalf("%s@%d%%: bad docked RightPanel %+v", winCase.name, dpi, l.RightPanel)
				}
				if l.RightMedia[0].W <= 0 || l.RightMedia[7].right() > l.RightPanel.right() {
					t.Fatalf("%s@%d%%: media grid out of RightPanel bounds", winCase.name, dpi)
				}
			}
		}
	}
}

func TestSceneHitTargetAlignmentWithDesktopAndEvents(t *testing.T) {
	oldW, oldH := W, H
	oldInfo, oldSelected, oldUnread, oldFilter := infoOpen, selected, unread, filter
	oldQuery, oldFocus, oldDraft, oldGallery := query, focus, draft, gallery
	oldLive, oldOnline, oldLocal, oldContactsOnly, oldOffset := live, online, local, contactsOnly, offset
	oldTheme := theme
	oldGroups := groups
	oldPeople := append([]thread(nil), people...)
	oldCompact := compactShowChat
	oldMoreMenu := convMoreMenuOpen
	oldNavPop := navPopover
	defer func() {
		W, H = oldW, oldH
		infoOpen, selected, unread, filter = oldInfo, oldSelected, oldUnread, oldFilter
		query, focus, draft, gallery = oldQuery, oldFocus, oldDraft, oldGallery
		live, online, local, contactsOnly, offset = oldLive, oldOnline, oldLocal, oldContactsOnly, oldOffset
		theme = oldTheme
		groups = oldGroups
		people = oldPeople
		compactShowChat = oldCompact
		convMoreMenuOpen = oldMoreMenu
		navPopover = oldNavPop
		closeGlobalSearch()
		clear(infoCollapsed)
	}()

	W, H = 1352, 824
	live = true
	online = nil
	local = nil
	contactsOnly = false
	offset = 0
	infoOpen = true
	gallery = -1
	filter = false
	unread = false
	query = ""
	focus = ""

	l := computeShellLayout(W, H, true)

	// 1. Verify desktop.go / events.go hit alignment on Priority / Other / Unread Filter.
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("42", "Hội thoại ưu tiên", 3)
	s.Describe("43", "Hội thoại khác", 3)
	installGroups(s, 2)
	infoOpen = true
	personal().Folders.Other = map[model.ID]bool{"43": true}

	if !desktopClick(l.OtherTab.cx(), l.OtherTab.cy()) || !groups.other {
		t.Fatalf("OtherTab center (%d,%d) did not switch to Khác", l.OtherTab.cx(), l.OtherTab.cy())
	}
	if len(groups.visible()) != 1 || groups.rows[groups.visible()[0]].ID != "43" {
		t.Fatalf("Khác folder filter mismatch: %+v", groups.visible())
	}
	if !desktopClick(l.PriorityTab.cx(), l.PriorityTab.cy()) || groups.other {
		t.Fatalf("PriorityTab center (%d,%d) did not switch to Ưu tiên", l.PriorityTab.cx(), l.PriorityTab.cy())
	}
	if len(groups.visible()) != 1 || groups.rows[groups.visible()[0]].ID != "42" {
		t.Fatalf("Ưu tiên folder filter mismatch: %+v", groups.visible())
	}

	// Inline "Phân loại ▾" popover opens from LabelFilterBtn center (no standalone funnel icon).
	if !desktopClick(l.LabelFilterBtn.cx(), l.LabelFilterBtn.cy()) || !filter {
		t.Fatalf("LabelFilterBtn (%d,%d) did not open inline filter popover", l.LabelFilterBtn.cx(), l.LabelFilterBtn.cy())
	}
	// Clicking "Chưa đọc" radio inside inline FilterPopup enables unread (popover stays open for multi-select).
	click(l.FilterPopup.cx(), l.FilterPopup.Y+86, false)
	if !filter || !unread {
		t.Fatalf("FilterPopup Chưa đọc click failed: filter=%v unread=%v", filter, unread)
	}
	// Clicking "Tất cả" radio inside inline FilterPopup clears unread.
	click(l.FilterPopup.cx(), l.FilterPopup.Y+50, false)
	if !filter || unread {
		t.Fatalf("FilterPopup Tất cả click failed: filter=%v unread=%v", filter, unread)
	}
	// Clicking outside FilterPopup dismisses it.
	click(l.FilterPopup.right()+40, l.FilterPopup.Y+40, false)
	if filter {
		t.Fatalf("outside click did not dismiss FilterPopup")
	}

	// 2. Chat Header Right Info Panel toggle button.
	if !panel() {
		t.Fatal("expected panel docked at W=1352")
	}
	click(l.HeaderInfoBtn.cx(), l.HeaderInfoBtn.cy(), false)
	if panel() {
		t.Fatal("HeaderInfoBtn click did not hide right panel")
	}
	lClosed := computeShellLayout(W, H, false)
	click(lClosed.HeaderInfoBtn.cx(), lClosed.HeaderInfoBtn.cy(), false)
	if !panel() {
		t.Fatal("HeaderInfoBtn click did not reopen right panel")
	}

	// 3. Narrow window overlay mode (W=1000 < 1190).
	W = 1000
	if panel() || !panelOverlay() {
		t.Fatalf("expected panelOverlay at W=1000: panel=%v overlay=%v", panel(), panelOverlay())
	}
	// Clicking overlay backdrop closes panelOverlay.
	click(navEnd+20, top+40, false)
	if infoOpen || panelOverlay() {
		t.Fatal("overlay backdrop click did not dismiss info panel")
	}

	// 4. Collapsible Right Info Panel sections state toggle.
	if isInfoSectionCollapsed("media") {
		t.Fatal("sections must default expanded")
	}
	toggleInfoSection("media")
	if !isInfoSectionCollapsed("media") {
		t.Fatal("toggleInfoSection did not collapse section")
	}
	toggleInfoSection("media")
	if isInfoSectionCollapsed("media") {
		t.Fatal("toggleInfoSection did not re-expand section")
	}
}

func TestSceneUnreadBadgesAndThemes(t *testing.T) {
	// Zalo PC left-rail & conv-row unread cap is 5 -> "5+".
	cases := map[uint64]string{
		0:   "",
		1:   "1",
		2:   "2",
		5:   "5",
		6:   "5+",
		42:  "5+",
		250: "5+",
	}
	for n, want := range cases {
		if got := navUnreadLabel(n); got != want {
			t.Fatalf("navUnreadLabel(%d) = %q, want %q", n, got, want)
		}
	}

	// Light and Dark theme palettes must come from pc-dist with distinct
	// unmuted-red vs muted-grey unread badge colors.
	for name, p := range map[string]palette{"light": day, "dark": night} {
		if p.badgeRed == 0 || p.badgeMuted == 0 || p.badgeRed == p.badgeMuted {
			t.Fatalf("%s theme invalid unread badge tokens: red=#%06x muted=#%06x", name, p.badgeRed, p.badgeMuted)
		}
		if p.onlineDot == 0 || p.titleBar == 0 || p.subtle == 0 || p.btnTonal == 0 || p.borderFocus == 0 {
			t.Fatalf("%s theme missing extracted shell token(s)", name)
		}
	}
	if day.bg == night.bg || day.nav == night.nav || day.chat == night.chat || day.sent == night.sent {
		t.Fatal("light and dark palettes must differ")
	}
	if day.nav != 0x005ae0 || night.nav != 0x121416 || day.bg != 0xffffff || night.bg != 0x22262b {
		t.Fatalf("base Zalo PC light/dark tokens diverged: day.nav=#%06x night.nav=#%06x", day.nav, night.nav)
	}
}

func TestSceneLoginShellLayoutParity(t *testing.T) {
	for _, dpi := range []int{100, 125, 150} {
		l := computeLoginShellLayout(420, 644, dpi)
		if l.W != scaleShellPx(420, dpi) || l.H != scaleShellPx(644, dpi) {
			t.Fatalf("dpi=%d%%: bad login window size %dx%d", dpi, l.W, l.H)
		}
		if l.TitleBar.H != scaleShellPx(40, dpi) {
			t.Fatalf("dpi=%d%%: login titlebar H=%d want %d", dpi, l.TitleBar.H, scaleShellPx(40, dpi))
		}
		if l.QRFrame.W != scaleShellPx(250, dpi) || l.QRFrame.H != scaleShellPx(250, dpi) {
			t.Fatalf("dpi=%d%%: QRFrame=%+v want 250x250 scaled", dpi, l.QRFrame)
		}
		if l.QRMask.W != scaleShellPx(264, dpi) || l.QRMask.H != scaleShellPx(264, dpi) {
			t.Fatalf("dpi=%d%%: QRMask=%+v want 264x264 scaled", dpi, l.QRMask)
		}
		if l.ScannedAva.W != scaleShellPx(96, dpi) || l.ScannedAva.H != scaleShellPx(96, dpi) {
			t.Fatalf("dpi=%d%%: ScannedAva=%+v want 96x96 scaled", dpi, l.ScannedAva)
		}
		if l.ReloadCircle.W != scaleShellPx(120, dpi) || l.ReloadCircle.H != scaleShellPx(120, dpi) {
			t.Fatalf("dpi=%d%%: ReloadCircle=%+v want 120x120 scaled", dpi, l.ReloadCircle)
		}
		if l.Logo.bottom() >= l.QRFrame.Y || l.QRFrame.bottom() >= l.Instructions.Y || l.Instructions.bottom() > l.H {
			t.Fatalf("dpi=%d%%: login vertical flow overlap logo=%+v qr=%+v instr=%+v H=%d",
				dpi, l.Logo, l.QRFrame, l.Instructions, l.H)
		}
	}
}

func TestSceneSDLRenderParityAndScreenshots(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires local SDL2 (set TEST_GPU=1)")
	}
	oldW, oldH := W, H
	oldTheme := theme
	oldPeople := append([]thread(nil), people...)
	oldSelected, oldInfo, oldDraft, oldGallery := selected, infoOpen, draft, gallery
	oldFilter, oldSettings, oldFocus, oldQuery := filter, settings, focus, query
	oldLive, oldOnline, oldLocal, oldContactsOnly := live, online, local, contactsOnly
	oldUnread, oldHovering, oldOffset, oldSent := unread, hovering, offset, sent
	oldGroups := groups
	oldEditor := editor
	defer func() {
		W, H = oldW, oldH
		theme = oldTheme
		people = oldPeople
		selected, infoOpen, draft, gallery = oldSelected, oldInfo, oldDraft, oldGallery
		filter, settings, focus, query = oldFilter, oldSettings, oldFocus, oldQuery
		live, online, local, contactsOnly = oldLive, oldOnline, oldLocal, oldContactsOnly
		unread, hovering, offset, sent = oldUnread, oldHovering, oldOffset, oldSent
		groups = oldGroups
		editor = oldEditor
		setDPIScale(1.0)
		clear(infoCollapsed)
	}()

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	W, H = 1352, 824
	live = false
	online = nil
	local = nil
	people = append([]thread(nil), sampleThreads...)
	contactsOnly = false
	unread = false
	hovering = -1
	offset = 0
	sent = map[int]string{}
	groups = nil
	selected = 3
	infoOpen = true
	draft = ""
	gallery = -1
	filter = false
	settings = false
	focus = ""
	query = ""

	initSDL(true)
	defer shutdown()

	readRGB := func(x, y int) uint32 {
		b := rr(x, y, 1, 1)
		var px [4]byte
		check(api.RenderReadPixels(renderer, &b, rgba32, &px[0], 4))
		return uint32(px[0])<<16 | uint32(px[1])<<8 | uint32(px[2])
	}
	verify := func(label string, x, y int, want uint32) {
		t.Helper()
		if have := readRGB(x, y); have != want {
			t.Fatalf("%s at (%d,%d): got #%06x, want #%06x", label, x, y, have, want)
		}
	}

	snapDir := strings.TrimSpace(os.Getenv("SCENE_SNAP_DIR"))
	saveSnap := func(name string) {
		if snapDir == "" {
			return
		}
		if err := os.MkdirAll(snapDir, 0o755); err != nil {
			t.Fatalf("mkdir snap dir: %v", err)
		}
		snap(filepath.Join(snapDir, name))
	}

	saveSnapRect := func(name string, cw, ch int) {
		if snapDir == "" {
			return
		}
		if err := os.MkdirAll(snapDir, 0o755); err != nil {
			t.Fatalf("mkdir snap dir: %v", err)
		}
		area := rr(0, 0, cw, ch)
		pix := image.NewRGBA(image.Rect(0, 0, cw, ch))
		check(api.RenderReadPixels(renderer, &area, rgba32, &pix.Pix[0], int32(pix.Stride)))
		f, err := os.Create(filepath.Join(snapDir, name))
		if err != nil {
			t.Fatalf("create snap: %v", err)
		}
		if err := png.Encode(f, pix); err != nil {
			_ = f.Close()
			t.Fatalf("encode snap: %v", err)
		}
		if err := f.Close(); err != nil {
			t.Fatalf("close snap: %v", err)
		}
	}

	// 1. Light & Dark full shell pixel verification at 100% DPI.
	for _, tc := range []struct {
		name string
		p    palette
	}{
		{"light", day},
		{"dark", night},
	} {
		setDPIScale(1.0)
		theme = tc.p
		selected = 3
		infoOpen = true
		draft = ""
		filter = false
		scene()
		verify(tc.name+"/titlebar", navW+4, 4, tc.p.titleBar)
		verify(tc.name+"/nav-rail", 3, 34, tc.p.nav)
		verify(tc.name+"/search-field", 95, titleH+19, tc.p.field)
		verify(tc.name+"/pinned-row", navEnd-23, listY+rowY+2, tc.p.pinned)
		verify(tc.name+"/selected-row", navEnd-23, listY+3*rowH+40, tc.p.selected)
		wantInfoActive := uint32(0xe5f1ff)
		if tc.p == night {
			wantInfoActive = 0x002152
		}
		verify(tc.name+"/chat-header-info-tonal", split()-44, titleH+20, wantInfoActive)
		verify(tc.name+"/timeline-bg", navEnd+12, top+198, tc.p.chat)
		verify(tc.name+"/recv-bubble", navEnd+70, H-composerH-616, tc.p.received)
		verify(tc.name+"/sent-bubble", split()-29, H-composerH-90, tc.p.sent)
		verify(tc.name+"/right-panel-bg", W-4, 60, tc.p.bg)
		verify(tc.name+"/right-panel-8px-sep", detailsLeft()+20, top+198, tc.p.subtle)
		api.RenderPresent(renderer)
		if tc.name == "light" {
			saveSnap("shell-light-100.png")
		} else {
			saveSnap("shell-dark-100.png")
		}
	}

	// 2. Group chat shell + non-empty draft (Sent-msg_24_Line icon) + urgency pill + filter popup.
	theme = day
	selected = 0 // Ăn vặt hội (group)
	draft = "Chào cả nhóm, họp lúc 14h nhé!"
	editor = draftEditor{editState: editState{text: draft, richText: richText{urgency: 1}}}
	editor.index()
	scene()
	api.RenderPresent(renderer)
	saveSnap("shell-group-light.png")

	// Filter popup open on light theme.
	draft = ""
	editor = draftEditor{}
	filter = true
	scene()
	api.RenderPresent(renderer)
	saveSnap("shell-filter-popup.png")
	filter = false

	// 3. 125% and 150% DPI scaling render verification (no panics, clean re-rasterization).
	for _, scale := range []float64{1.25, 1.5} {
		setDPIScale(scale)
		selected = 3
		theme = day
		scene()
		api.RenderPresent(renderer)
	}
	setDPIScale(1.0)

	// 4. Narrow window (1000x720) with overlay info panel & closed panel.
	W, H = 1000, 720
	api.SetWindowSize(win, int32(W), int32(H))
	infoOpen = false
	selected = 3
	theme = day
	scene()
	api.RenderPresent(renderer)
	saveSnap("shell-narrow-1000.png")

	// 5. Login QR screen shell screenshot (420x644).
	W, H = 420, 644
	api.SetWindowSize(win, int32(W), int32(H))
	theme = day
	renderLogin(0, "Quét mã QR để đăng nhập", false, false)
	api.RenderPresent(renderer)
	saveSnapRect("shell-login-light.png", W, H)
}
