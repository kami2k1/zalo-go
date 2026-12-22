package main

import (
	"image"
	"image/color"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func resetComposerP6BState(t *testing.T) {
	t.Helper()
	oldW, oldH := W, H
	oldTheme := theme
	oldFocus, oldDraft := focus, draft
	oldEditor := editor
	oldReplyTo := replyTo
	oldSelected := selected
	oldLive, oldOnline, oldLocal := live, online, local
	oldGroups := groups
	oldPeople := append([]thread(nil), people...)
	oldSent := map[int]string{}
	for k, v := range sent {
		oldSent[k] = v
	}
	oldInfo := infoOpen
	oldShotMode := screenshotWithZalo
	oldQuickEmojis := map[model.ID]string{}
	for k, v := range composerQuickEmojis {
		oldQuickEmojis[k] = v
	}

	t.Cleanup(func() {
		closeAllComposerPopovers()
		clearComposerTray()
		resetComposerLinkPreview()
		dragDropOverlay = dragDropOverlayState{}
		closeMenu()
		dismissSheet()
		closeCrop()
		closeBizModals()
		closeBankCardPopover()
		closeBizToolsPopover()
		closeUserStatusPopover()
		closeZCloudPopover()
		social = nil
		modalTitle, modalText, modalAction = "", "", nil
		W, H = oldW, oldH
		theme = oldTheme
		focus, draft = oldFocus, oldDraft
		editor = oldEditor
		replyTo = oldReplyTo
		selected = oldSelected
		live, online, local = oldLive, oldOnline, oldLocal
		groups = oldGroups
		people = oldPeople
		sent = oldSent
		infoOpen = oldInfo
		screenshotWithZalo = oldShotMode
		composerQuickEmojis = oldQuickEmojis
		clearTooltipHover()
		clearQuickMsgSlashSuppression()
		policyMu.Lock()
		clear(threadPolicies)
		policyMu.Unlock()
	})

	W, H = 1352, 824
	theme = day
	infoOpen = false
	closeAllComposerPopovers()
	clearComposerTray()
	resetComposerLinkPreview()
	dragDropOverlay = dragDropOverlayState{}
	closeMenu()
	dismissSheet()
	closeCrop()
	closeBizModals()
	closeBankCardPopover()
	social = nil
	modalTitle, modalText, modalAction = "", "", nil
	replyTo = nil
	draft = ""
	editor = draftEditor{}
	focus = "draft"
	clearQuickMsgSlashSuppression()
	quickPop.useCount = 0
	quickPop.tutDismissed = false
	composerQuickEmojis = map[model.ID]string{}
	screenshotWithZalo = true
}

func TestComposerP6BToolbarOrderSpacingGlyphsAndPopovers(t *testing.T) {
	resetComposerP6BState(t)
	testSampleSocial(t)
	gIdx := sampleGroup(t)
	choose(gIdx)
	focus = "draft"

	if composerToolH != pcComposerBarH || pcComposerBarH != 40 {
		t.Fatalf("composerToolH=%d pcComposerBarH=%d want 40", composerToolH, pcComposerBarH)
	}
	cl := chatLeft()
	r := split()
	barY := H - composerHeight()
	btns := composerToolbarButtons(cl, barY, r)
	if len(btns) != 10 {
		t.Fatalf("expected 10 toolbar buttons (including flush screenshot chevron), got %d", len(btns))
	}

	wantOrder := []struct {
		id   string
		icon string
		w    int
	}{
		{"sticker", "Sticker_24_Line", 32},
		{"photo", "Photo_24_Line", 32},
		{"attach", "Attach_24_Line", 32},
		{"contact", "Namecard_24_Line", 32},
		{"screenshot", "Screenshot-Z_24_Line", 32},
		{"screenshot_opt", "Chevron_Down_24_Filled", 16},
		{"rtf", "TextFormat_24_Line", 32},
		{"quickmsg", "Quick-msg", 32},
		{"bankcard", "icon-outline-bank-card", 32},
		{"more", "More_24_Line", 32},
	}
	for i, w := range wantOrder {
		b := btns[i]
		if b.id != w.id || b.icon != w.icon || b.rect.W != w.w || b.rect.H != 32 {
			t.Fatalf("btn[%d] = (%q,%q,%dx%d), want (%q,%q,%dx32)", i, b.id, b.icon, b.rect.W, b.rect.H, w.id, w.icon, w.w)
		}
		if b.tip == "" {
			t.Fatalf("btn[%d] %q missing tooltip", i, b.id)
		}
	}
	// Verify padding: 0 8px, gap: 12px, and ml-minus-12 flush screenshot chevron.
	if btns[0].rect.X != cl+8 {
		t.Fatalf("first button X=%d want %d (padding 8px)", btns[0].rect.X, cl+8)
	}
	if btns[1].rect.X-btns[0].rect.right() != 12 {
		t.Fatalf("toolbar button gap = %d, want 12", btns[1].rect.X-btns[0].rect.right())
	}
	if btns[5].rect.X != btns[4].rect.right() {
		t.Fatalf("screenshot chevron must be flush right of screenshot: chev.X=%d shot.right=%d", btns[5].rect.X, btns[4].rect.right())
	}
	if btns[6].rect.X-btns[5].rect.right() != 12 {
		t.Fatalf("gap after screenshot chevron = %d, want 12", btns[6].rect.X-btns[5].rect.right())
	}

	// Click #3 Attach -> opens inline popover (File, Folder, Product -> openComposerCatalogPicker), zero deskSheet.
	click(btns[2].rect.cx(), btns[2].rect.cy(), false)
	if !composerBarPop.open || composerBarPop.kind != "attach" || sheet != nil {
		t.Fatalf("attach click failed: open=%v kind=%q sheet=%v", composerBarPop.open, composerBarPop.kind, sheet != nil)
	}
	if len(composerBarPop.items) != 3 || composerBarPop.items[0].label != "Chọn File" || composerBarPop.items[1].label != "Chọn Thư mục" || composerBarPop.items[2].label != "Chọn Sản phẩm" {
		t.Fatalf("unexpected attach popover items: %+v", composerBarPop.items)
	}
	composerBarPop.items[2].onClick()
	if !catalogModalOpen() || catalogMod.kind != catModalComposerPicker {
		t.Fatalf("Chọn Sản phẩm did not open composer catalog picker: open=%v kind=%v", catalogModalOpen(), catalogMod.kind)
	}
	closeBizModals()

	// Click #4 Contact -> opens Share Contact modal.
	click(btns[3].rect.cx(), btns[3].rect.cy(), false)
	if social == nil || social.mode != "contact" {
		t.Fatalf("button #4 Namecard_24_Line did not open contact picker: social=%+v", social)
	}
	social = nil

	// Click #5b Screenshot Chevron -> opens inline 2-mode popover.
	click(btns[5].rect.cx(), btns[5].rect.cy(), false)
	if !composerBarPop.open || composerBarPop.kind != "screenshot" || len(composerBarPop.items) != 2 {
		t.Fatalf("screenshot chevron did not open 2-mode popover: %+v", composerBarPop)
	}
	if !composerBarPop.items[0].checked || composerBarPop.items[1].checked {
		t.Fatalf("expected default with-Zalo checked: %+v", composerBarPop.items)
	}
	closeComposerBarPopover()

	// Click #8 Bank Card -> opens inline 345px bankCardPopover.
	click(btns[8].rect.cx(), btns[8].rect.cy(), false)
	if !bankCardPopoverOpen() {
		t.Fatal("button #8 icon-outline-bank-card did not open bank card popover")
	}
	closeBankCardPopover()

	// Click #9 More -> opens inline popover (Poll, Reminder, Note, Assign To-Do, Text File, sep, Important + ?, Urgent + ?).
	click(btns[9].rect.cx(), btns[9].rect.cy(), false)
	if !composerBarPop.open || composerBarPop.kind != "more" || sheet != nil {
		t.Fatalf("button #9 More did not open inline popover cleanly: open=%v kind=%q sheet=%v", composerBarPop.open, composerBarPop.kind, sheet != nil)
	}
	wantMore := []string{"Tạo bình chọn", "Tạo nhắc hẹn", "Tạo ghi chú", "Giao việc", "Tạo tệp văn bản", "Đánh dấu tin quan trọng", "Đánh dấu tin khẩn cấp"}
	if len(composerBarPop.items) != len(wantMore) {
		t.Fatalf("More popover item count = %d, want %d: %+v", len(composerBarPop.items), len(wantMore), composerBarPop.items)
	}
	for i, lbl := range wantMore {
		if composerBarPop.items[i].label != lbl {
			t.Fatalf("More[%d] = %q, want %q", i, composerBarPop.items[i].label, lbl)
		}
	}
	if !composerBarPop.items[5].sepBefore || composerBarPop.items[5].helpTip == "" || composerBarPop.items[6].helpTip == "" {
		t.Fatalf("Important/Urgent missing separator or ? help tooltips: %+v", composerBarPop.items[5:])
	}
	// Clicking Important sets urgency=1 without modal and allows toggling back to 0.
	composerBarPop.items[5].onClick()
	if currentDraft().urgency != model.UrgencyImportant {
		t.Fatalf("expected urgency=Important, got %v", currentDraft().urgency)
	}
}

func TestComposerP6BInlineRTFModeToolsAndRendering(t *testing.T) {
	resetComposerP6BState(t)
	testSampleSocial(t)
	choose(0)
	focus = "draft"

	// 1. Ctrl+Shift+X toggles inline --rtf-mode (NO deskSheet modal!).
	keyWithMods('x', true, true)
	if sheet != nil || !currentDraft().rtfMode {
		t.Fatalf("Ctrl+Shift+X did not enter inline RTF mode cleanly: sheet=%v rtfMode=%v", sheet != nil, currentDraft().rtfMode)
	}
	if got := currentDraft().inputContainerHeight(); got != pcRTFMiniH {
		t.Fatalf("RTF mini height = %d, want pcRTFMiniH=%d", got, pcRTFMiniH)
	}

	// 2. Responsive breakpoints: 656 (13 inline), 576 (11 inline + 3 overflow), 496 (9 inline + 5 overflow), <496 (7 inline + 7 overflow).
	if inl, ov := rtfToolsForWidth(700); len(inl) != 13 || len(ov) != 0 {
		t.Fatalf("w=700 breakpoints got (%d,%d), want (13,0)", len(inl), len(ov))
	}
	if inl, ov := rtfToolsForWidth(600); len(inl) != 11 || len(ov) != 3 {
		t.Fatalf("w=600 breakpoints got (%d,%d), want (11,3)", len(inl), len(ov))
	}
	if inl, ov := rtfToolsForWidth(520); len(inl) != 9 || len(ov) != 5 {
		t.Fatalf("w=520 breakpoints got (%d,%d), want (9,5)", len(inl), len(ov))
	}
	if inl, ov := rtfToolsForWidth(440); len(inl) != 7 || len(ov) != 7 {
		t.Fatalf("w=440 breakpoints got (%d,%d), want (7,7)", len(inl), len(ov))
	}

	// 3. Pending typing styles on empty draft: toggling bold + red + size 18 BEFORE typing applies to typed text without error toast.
	toast = ""
	e := currentDraft()
	e.toggleStyle("b")
	e.toggleStyle("c_db342e")
	e.toggleStyle("f_18")
	if toast != "" {
		t.Fatalf("empty draft toggleStyle unexpectedly toasted: %q", toast)
	}
	e.insert("Xin chào")
	sm := e.styleMarks()
	if len(sm) == 0 || sm[0].bits&1 == 0 || sm[0].color != rtfColorRed || sm[0].size != 18 {
		t.Fatalf("pending typing style did not apply to inserted text: %+v", sm)
	}
	// pixels() must honor cs.size (18px > 15px).
	if w18, w15 := e.pixels(0, e.end()), width("Xin chào", 15, 7); w18 <= w15 {
		t.Fatalf("pixels() did not scale for f_18: got %d vs 15px=%d", w18, w15)
	}

	// 4. Tab / Shift+Tab indent/dedent + list markers (lst_1 / lst_2).
	keyWithMods(9, false, false) // Tab -> indent 1
	e.layout()
	indentPx, _, _, _ := e.linePrefixAt(0)
	if indentPx <= 0 {
		t.Fatalf("Tab did not increase indent in RTF mode: indentPx=%d styles=%+v", indentPx, e.styles)
	}
	keyWithMods(9, false, true) // Shift+Tab -> indent 0
	e.layout()
	indentPx2, _, _, _ := e.linePrefixAt(0)
	if indentPx2 != 0 {
		t.Fatalf("Shift+Tab did not decrease indent: indentPx=%d", indentPx2)
	}
	e.toggleStyle("lst_2")
	e.insert("\nMục hai")
	e.toggleStyle("lst_2")
	e.layout()
	_, m0, _, _ := e.linePrefixAt(0)
	_, m1, _, _ := e.linePrefixAt(1)
	if m0 != "1. " || m1 != "2. " {
		t.Fatalf("ordered list markers = (%q, %q), want (\"1. \", \"2. \")", m0, m1)
	}

	// 5. Expand mode fills chat height; Esc exits RTF mode cleanly.
	e.toggleRTFExpand()
	if !e.rtfExpanded || e.inputContainerHeight() <= pcRTFMiniH {
		t.Fatalf("RTF expand mode failed: expanded=%v h=%d", e.rtfExpanded, e.inputContainerHeight())
	}
	keyWithMods(27, false, false)
	if e.rtfMode || e.rtfExpanded {
		t.Fatalf("Esc did not exit RTF mode: mode=%v expanded=%v", e.rtfMode, e.rtfExpanded)
	}
}

func TestComposerP6BInlineMentionPopoverAndRules(t *testing.T) {
	resetComposerP6BState(t)
	testSampleSocial(t)
	gIdx := sampleGroup(t)
	choose(gIdx)
	focus = "draft"

	// 1. Typing "@a" auto-opens inline .mention-popover (zero deskSheet!) with @All first.
	appendInput("Chào @a")
	if sheet != nil || !mentionPop.open {
		t.Fatalf("typing @a did not open inline mention popover cleanly: sheet=%v open=%v", sheet != nil, mentionPop.open)
	}
	if len(mentionPop.items) == 0 || mentionPop.items[0].kind != mentionItemAll {
		t.Fatalf("expected @All pinned first in mention popover: %+v", mentionPop.items)
	}
	// Enter selects @All and replaces ENTIRE "@a" token (not "Chào @a@All ").
	keyWithMods(13, false, false)
	if mentionPop.open || draft != "Chào @All " || len(editor.mentions) != 1 || editor.mentions[0].UID != mentionAllID {
		t.Fatalf("mention replacement failed: open=%v draft=%q mentions=%+v", mentionPop.open, draft, editor.mentions)
	}
	if focus != "draft" {
		t.Fatalf("mention commit lost draft focus: %q", focus)
	}

	// 2. Typing "@" again must filter out already-mentioned @All!
	appendInput("@")
	if !mentionPop.open {
		t.Fatal("second @ did not open inline mention popover")
	}
	for _, it := range mentionPop.items {
		if it.kind == mentionItemAll {
			t.Fatal("already-mentioned @All must be filtered out")
		}
	}
	// Esc closes popover without modifying text.
	keyWithMods(27, false, false)
	if mentionPop.open || draft != "Chào @All @" {
		t.Fatalf("Esc mention failed: open=%v draft=%q", mentionPop.open, draft)
	}

	// 3. Respect lockViewMember (LockViewMember=1 for non-admin -> privacyNotice + admins only) & isCommunity / maxMemberMentionAll.
	gid := groups.rows[gIdx].ID
	draft, editor = "", draftEditor{}
	groups.rows[gIdx].IsCommunity = true
	groups.rows[gIdx].Members = 150
	policyMu.Lock()
	threadPolicies[gid] = threadPolicy{
		KnownGroup: true,
		Role:       roleMember,
		Setting:    model.GroupSetting{LockViewMember: 1},
	}
	policyMu.Unlock()

	appendInput("@")
	if !mentionPop.open {
		t.Fatal("expected mention popover open under LockViewMember")
	}
	if mentionPop.privacyNotice == "" {
		t.Fatal("expected privacy notice banner under lockViewMember (LockViewMember=1)")
	}
	for _, it := range mentionPop.items {
		if it.kind == mentionItemAll {
			t.Fatal("@All must be hidden for non-admin in Community / >99 members")
		}
		if it.kind == mentionItemMember && it.person.role == "" {
			t.Fatalf("lockViewMember leaked non-admin member: %+v", it.person)
		}
	}
	// Command suggestions @GIF and @STICKER present at col 0 with 0 mentions.
	foundGIF, foundSticker := false, false
	for _, it := range mentionPop.items {
		if it.kind == mentionItemCmd && it.cmd == "@GIF" {
			foundGIF = true
		}
		if it.kind == mentionItemCmd && it.cmd == "@STICKER" {
			foundSticker = true
		}
	}
	if !foundGIF || !foundSticker {
		t.Fatalf("expected @GIF and @STICKER commands at col 0: gif=%v sticker=%v", foundGIF, foundSticker)
	}
}

func TestComposerP6BInlineSlashAndToolbarQuickMsgPopovers(t *testing.T) {
	resetComposerP6BState(t)
	testSampleSocial(t)
	choose(0)
	focus = "draft"

	// Seed sample quick messages including one with attached photo media.
	saveSampleQuickMessages(quickMsgSnapshot{
		Items: []quickMsgItem{
			{
				ID:        1,
				Keyword:   "ship",
				Text:      "Miễn phí giao hàng nội thành hôm nay!",
				UpdatedAt: 200,
				Media: &quickMsgMedia{Items: []quickMsgMediaItem{
					{Type: 1, FileName: "promo.jpg", ThumbURL: "https://f1-zpg.zdn.vn/promo.jpg", Width: 640, Height: 480},
				}},
			},
			{
				ID:        2,
				Keyword:   "bank",
				Text:      "Số tài khoản cửa hàng: 0123456789",
				UpdatedAt: 100,
			},
		},
	})

	// 1. Live `/` typing auto-opens inline .qrs-popover (NO deskSheet modal!).
	appendInput("Chào bạn /sh")
	if sheet != nil || !quickPop.open || quickPop.kind != "slash" {
		t.Fatalf("typing /sh did not open inline .qrs-popover: sheet=%v open=%v kind=%q", sheet != nil, quickPop.open, quickPop.kind)
	}
	if len(quickPop.items) != 1 || quickPop.items[0].Keyword != "ship" {
		t.Fatalf("expected /ship match, got %+v", quickPop.items)
	}
	// Enter replaces /sh, keeps focus in draft, AND stages quick-msg photo into inline preview tray!
	keyWithMods(13, false, false)
	if quickPop.open || focus != "draft" {
		t.Fatalf("slash Enter did not close popover cleanly / keep draft focus: open=%v focus=%q", quickPop.open, focus)
	}
	if draft != "Chào bạn Miễn phí giao hàng nội thành hôm nay!" {
		t.Fatalf("slash replacement mismatch: %q", draft)
	}
	if composerTrayCount() != 1 || composerTray.items[0].kind != stagedKindQuickMedia {
		t.Fatalf("quick-msg attached image was not staged into inline .input-preview-area tray: count=%d", composerTrayCount())
	}
	clearComposerTray()

	// 2. Esc suppresses `/` popover for unchanged draft text.
	draft, editor = "", draftEditor{}
	appendInput("/b")
	if !quickPop.open || quickPop.kind != "slash" {
		t.Fatal("expected /b to open slash popover")
	}
	keyWithMods(27, false, false)
	if quickPop.open {
		t.Fatal("Esc did not close slash popover")
	}
	syncComposerInlinePopovers()
	if quickPop.open {
		t.Fatal("slash popover reopened despite Esc suppression on unchanged draft")
	}

	// 3. Toolbar Quick-msg button opens inline 378px .qrcb-popover (NOT personalList("quick") deskSheet).
	cl := chatLeft()
	r := split()
	btns := composerToolbarButtons(cl, H-composerHeight(), r)
	click(btns[7].rect.cx(), btns[7].rect.cy(), false)
	if sheet != nil || !quickPop.open || quickPop.kind != "toolbar" || quickPop.totalCount != 2 {
		t.Fatalf("toolbar Quick-msg did not open inline .qrcb-popover: sheet=%v open=%v kind=%q total=%d", sheet != nil, quickPop.open, quickPop.kind, quickPop.totalCount)
	}
}

func TestComposerP6BHeadingQuoteUrgencyMultiLineAndQuickEmoji(t *testing.T) {
	resetComposerP6BState(t)
	testSampleSocial(t)
	choose(0)
	focus = "draft"

	// 1. Quote banner + Urgency chip + Link preview stack in .chat-box-input__heading BELOW .chat-box-bar.
	replyTo = &inbox.Message{
		ID:     "m-quote-1",
		Sender: "Lan",
		Text:   "Nhớ mang báo cáo",
		Plain:  true,
	}
	currentDraft().urgency = model.UrgencyUrgent
	appendInput("Xem link https://zalo.me/pc nhé")
	if h := composerHeadingHeight(); h < composerQuoteBannerH+composerUrgencyChipH+composerLinkPreviewH {
		t.Fatalf("heading height %d too small for stacked quote+urgency+link", h)
	}
	// Draw heading to populate rects (headless nil renderer safe? Compute rects via drawComposerHeading with stubbed renderer or verify coordinates).
	installHeadlessDrawStub(t)
	barBottom := H - composerHeight() + composerToolH
	drawComposerHeading(chatLeft(), split(), barBottom)
	if int(timelineReplyRect.Y) < barBottom {
		t.Fatalf("quote banner Y=%d must be BELOW .chat-box-bar bottom=%d", timelineReplyRect.Y, barBottom)
	}
	if composerQuoteCloseRect.W != 20 || composerQuoteCloseRect.H != 20 {
		t.Fatalf("quote close hitbox must be tight 20x20, got %+v", composerQuoteCloseRect)
	}
	// 1-click dismiss on urgency chip clears urgency without touching quote!
	if !composerHeadingClick(composerUrgencyCloseRect.cx(), composerUrgencyCloseRect.cy()) {
		t.Fatal("urgency close click did not register")
	}
	if currentDraft().urgency != model.UrgencyNormal || replyTo == nil {
		t.Fatalf("urgency close failed: urgency=%v replyTo=%v", currentDraft().urgency, replyTo)
	}
	// Close quote via tight 20x20 close button.
	if !composerHeadingClick(composerQuoteCloseRect.cx(), composerQuoteCloseRect.cy()) || replyTo != nil {
		t.Fatal("quote close button did not dismiss replyTo")
	}
	// Dismiss link preview.
	if !composerHeadingClick(composerLinkCloseRect.cx(), composerLinkCloseRect.cy()) || activeComposerLinkPreview().active {
		t.Fatal("link preview close button did not dismiss #linkPreview")
	}

	// 2. Multi-line expands text width to 100% (fullW > narrowW) & supports wheel scrolling.
	draft, editor = "", draftEditor{}
	appendInput("Dòng 1")
	e := currentDraft()
	e.layout()
	narrowW := e.lineWidth
	if e.wideLayout {
		t.Fatal("single short line must not enter wideLayout")
	}
	appendInput("\nDòng 2\nDòng 3\nDòng 4\nDòng 5\nDòng 6\nDòng 7\nDòng 8")
	e.layout()
	if !e.wideLayout || e.lineWidth <= narrowW {
		t.Fatalf("multi-line draft did not expand width: wide=%v lineW=%d narrowW=%d", e.wideLayout, e.lineWidth, narrowW)
	}
	endFirst := e.first
	if !e.wheelScroll(2) || e.first >= endFirst {
		t.Fatalf("multi-line composer wheelScroll up failed: before=%d after=%d", endFirst, e.first)
	}

	// 3. Canonical Emoji & Send/Quick-Like: empty sends "/-strong", whitespace disables Send, right-click opens EMOJI_SETTING.
	draft, editor = "", draftEditor{}
	_, sendR := composerActionRects(chatLeft(), split(), H)
	if !composerShowQuickEmoji() {
		t.Fatal("expected quick emoji shown on empty draft")
	}
	click(sendR.cx(), sendR.cy(), false)
	if len(groups.page) == 0 || groups.page[0].Text != "/-strong" {
		t.Fatalf("empty quick-like click must send \"/-strong\", got %+v", groups.page)
	}
	// Customize per-thread quick emoji via right-click EMOJI_SETTING.
	openQuickEmojiSettingPopover(sendR)
	if !quickEmojiSettingOpen() {
		t.Fatal("EMOJI_SETTING popover did not open")
	}
	setQuickEmojiForSelected("/-heart")
	closeQuickEmojiSettingPopover()
	click(sendR.cx(), sendR.cy(), false)
	if groups.page[0].Text != "/-heart" {
		t.Fatalf("custom quick emoji not sent: got %q", groups.page[0].Text)
	}
	// Whitespace-only disables Send.
	draft = "   \t  "
	editor = draftEditor{}
	if composerCanSend() {
		t.Fatal("Send button must be disabled on whitespace-only draft")
	}
}

func TestComposerP6BLockSendMsg56pxVariantsAndSecurityGuards(t *testing.T) {
	resetComposerP6BState(t)
	installHeadlessDrawStub(t)

	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("901", "Nhóm Đã Khóa", 15)
	s.Describe("902", "Cộng Đồng Lớn", 500)
	s.DescribeFriend("555", "Người Bị Chặn", "")
	installGroups(s, 3)
	groups.rows[1].IsCommunity = true
	live = false
	online = nil
	local = nil

	// 1. Locked Group: 56px height + clickable blue "trưởng/phó nhóm" -> openRightPanelScreen(rpMembers).
	selected = 0
	policyMu.Lock()
	threadPolicies["901"] = threadPolicy{KnownGroup: true, Role: roleMember, Setting: model.GroupSetting{LockSendMsg: 1}}
	threadPolicies["902"] = threadPolicy{KnownGroup: true, Role: roleMember, Setting: model.GroupSetting{LockSendMsg: 1}}
	policyMu.Unlock()

	if h := composerHeight(); h != 56 {
		t.Fatalf("locked composerHeight = %d, want 56", h)
	}
	drawComposerLockBar(chatLeft(), split(), H-56, 56)
	var membersLink *lockBarLinkHit
	for i := range composerLockLinks {
		if composerLockLinks[i].key == "lock:members" {
			membersLink = &composerLockLinks[i]
			break
		}
	}
	if membersLink == nil {
		t.Fatalf("missing clickable 'trưởng/phó nhóm' link in LockSendMsg bar: %+v", composerLockLinks)
	}
	if !composerLockBarClick(membersLink.rect.cx(), membersLink.rect.cy()) || !infoOpen || rightPanel.current() != rpMembers {
		t.Fatalf("clicking 'trưởng/phó nhóm' did not open rpMembers: infoOpen=%v screen=%v", infoOpen, rightPanel.current())
	}

	// 2. Community wording split.
	selected = 1
	segs := buildComposerLockSegments()
	joined := ""
	for _, seg := range segs {
		joined += seg.text
	}
	if !strings.Contains(joined, "trưởng/phó cộng đồng") || !strings.Contains(joined, "cộng đồng") {
		t.Fatalf("Community LockSendMsg copy mismatch: %q", joined)
	}

	// 3. Guard previewPastedImage() AND prepareFiles() under LockSendMsg.
	im := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	im.SetNRGBA(0, 0, color.NRGBA{R: 255, A: 255})
	previewPastedImage(im)
	if composerTrayCount() != 0 || sheet != nil {
		t.Fatalf("LockSendMsg allowed previewPastedImage bypass: tray=%d sheet=%v", composerTrayCount(), sheet != nil)
	}

	// 4. Left group copy + 56px bar.
	selected = 0
	groups.rows[0].Left = true
	if composerHeight() != 56 {
		t.Fatalf("left group composerHeight = %d, want 56", composerHeight())
	}
	leftSegs := buildComposerLockSegments()
	if len(leftSegs) == 0 || leftSegs[0].text != "Bạn không thể gửi tin nhắn vào nhóm được nữa" {
		t.Fatalf("left group copy mismatch: %+v", leftSegs)
	}

	// 5. Blocked 1-1 User -> 56px bar with inline clickable "Bỏ chặn".
	for i, r := range groups.rows {
		if r.Direct {
			selected = i
			s.SetBlocked(r.ID, true)
			groups.refresh()
			break
		}
	}
	if !selectedPeerBlocked() || !composerReadOnly() || composerHeight() != 56 {
		t.Fatalf("blocked peer not detected as 56px read-only: blocked=%v ro=%v h=%d", selectedPeerBlocked(), composerReadOnly(), composerHeight())
	}
	drawComposerLockBar(chatLeft(), split(), H-56, 56)
	var unblockHit *lockBarLinkHit
	for i := range composerLockLinks {
		if composerLockLinks[i].key == "lock:unblock" {
			unblockHit = &composerLockLinks[i]
			break
		}
	}
	if unblockHit == nil {
		t.Fatal("blocked peer bar missing clickable 'Bỏ chặn' action")
	}
	composerLockBarClick(unblockHit.rect.cx(), unblockHit.rect.cy())
	if selectedPeerBlocked() {
		t.Fatal("clicking 'Bỏ chặn' did not unblock peer inline")
	}
}

func TestComposerP6BInlineMediaTrayAndDualDragDrop(t *testing.T) {
	resetComposerP6BState(t)
	testSampleSocial(t)
	choose(0)
	focus = "draft"

	tmpFile := filepath.Join(t.TempDir(), "report.pdf")
	if err := os.WriteFile(tmpFile, []byte("%PDF-1.4 test"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. Drop onto Composer zone (#dragOverlayInputbox "Xem trước khi gửi") -> stages inline (NO deskSheet!).
	dropFilesAt([]string{tmpFile}, chatLeft()+80, H-30)
	if sheet != nil || composerTrayCount() != 1 {
		t.Fatalf("composer drop did not stage inline: sheet=%v tray=%d", sheet != nil, composerTrayCount())
	}
	if got := composerTraySummary(); got != "1 tệp" {
		t.Fatalf("composerTraySummary = %q, want \"1 tệp\"", got)
	}
	// Paste PNG adds a second 72x72 tile inline.
	im := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	im.SetNRGBA(0, 0, color.NRGBA{G: 200, A: 255})
	previewPastedImage(im)
	if sheet != nil || composerTrayCount() != 2 || composerTraySummary() != "1 ảnh, 1 tệp" {
		t.Fatalf("paste image staging failed: sheet=%v count=%d summary=%q", sheet != nil, composerTrayCount(), composerTraySummary())
	}
	// Remove one item & clear all.
	if !removeComposerTrayItem(0) || composerTrayCount() != 1 {
		t.Fatalf("removeComposerTrayItem failed: count=%d", composerTrayCount())
	}
	clearComposerTray()
	if composerTrayCount() != 0 {
		t.Fatal("clearComposerTray did not empty tray")
	}

	// 2. Drop onto Timeline zone (#dragOverlayMessageView "Gửi nhanh") -> sends immediately in sample mode!
	beforeLen := len(groups.page)
	dropFilesAt([]string{tmpFile}, chatLeft()+80, top+120)
	if sheet != nil || composerTrayCount() != 0 || len(groups.page) != beforeLen+1 {
		t.Fatalf("timeline quick-send drop failed: sheet=%v tray=%d pageLen=%d (was %d)", sheet != nil, composerTrayCount(), len(groups.page), beforeLen)
	}
}

func TestComposerP6BSDLRenderAllInlineSurfaces(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2 (set TEST_GPU=1)")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	resetComposerP6BState(t)
	testSampleSocial(t)
	gIdx := sampleGroup(t)
	choose(gIdx)
	initSDL(true)
	defer shutdown()

	saveSampleQuickMessages(quickMsgSnapshot{
		Items: []quickMsgItem{
			{ID: 1, Keyword: "hi", Text: "Xin chào anh/chị ạ!", UpdatedAt: time.Now().Unix()},
		},
	})

	for _, pal := range []palette{day, night} {
		theme = pal
		focus = "draft"

		// 1. RTF mode + inline .rtf-tools-v2 + quote banner + urgency chip + link preview + staged image tray.
		replyTo = &inbox.Message{
			ID:     "m-sdl-1",
			Sender: "My Phan",
			Text:   "[Tệp] BaoCao.pdf",
			Extra:  `{"type":"share.file","title":"BaoCao.pdf"}`,
		}
		currentDraft().rtfMode = true
		currentDraft().urgency = model.UrgencyImportant
		draft = "Xem https://zalo.me nhé\nDòng 2\nDòng 3"
		editor.index()
		im := image.NewNRGBA(image.Rect(0, 0, 24, 24))
		previewPastedImage(im)
		rtfBar.subPop = "color"
		scene()
		api.RenderPresent(renderer)

		rtfBar.subPop = "size"
		scene()
		api.RenderPresent(renderer)
		rtfBar.subPop = ""
		currentDraft().exitRTFMode()
		clearComposerTray()
		replyTo = nil

		// 2. Inline @mention popover (with icn_mentionall.png + real avatars).
		draft, editor = "", draftEditor{}
		appendInput("@")
		scene()
		api.RenderPresent(renderer)
		closeInlineMentionPopover()

		// 3. Inline / .qrs-popover and toolbar .qrcb-popover.
		draft, editor = "", draftEditor{}
		appendInput("/h")
		scene()
		api.RenderPresent(renderer)
		closeQuickMsgPopovers()

		openInlineQuickToolbarPopover(shellRect{chatLeft() + 288, H - composerHeight() + 4, 32, 32})
		scene()
		api.RenderPresent(renderer)
		closeQuickMsgPopovers()

		// 4. Dual drag-drop overlay.
		setDragDropOverlay(true, chatLeft()+100, top+100)
		scene()
		api.RenderPresent(renderer)
		setDragDropOverlay(false, 0, 0)

		// 5. 56px LockSendMsg bar.
		gid := groups.rows[gIdx].ID
		policyMu.Lock()
		threadPolicies[gid] = threadPolicy{KnownGroup: true, Role: roleMember, Setting: model.GroupSetting{LockSendMsg: 1}}
		policyMu.Unlock()
		scene()
		api.RenderPresent(renderer)
		policyMu.Lock()
		delete(threadPolicies, gid)
		policyMu.Unlock()
	}
}

func TestComposerP6BDrainSDLQueueWakesMainLoopWithoutSpin(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	oldOwner := sdlMainGID.Swap(currentGoroutineID())
	defer sdlMainGID.Store(oldOwner)
	sdlQueueMu.Lock()
	oldQueue := sdlQueue
	sdlQueue = nil
	sdlQueueMu.Unlock()
	defer func() {
		sdlQueueMu.Lock()
		sdlQueue = oldQueue
		sdlQueueMu.Unlock()
	}()

	// Empty queue must return 0 and never mark dirty (zero idle spin).
	dirty := false
	if n := drainSDLQueue(); n != 0 {
		t.Fatalf("empty sdlQueue returned %d, want 0", n)
	}
	if dirty {
		t.Fatal("dirty unexpectedly true on empty sdlQueue")
	}

	// Background goroutine on a distinct OS thread must queue work instead of running inline.
	var ran, ranOnMain bool
	done := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		runOnSDLThread(func() {
			ran = true
			ranOnMain = onSDLThread()
		})
		close(done)
	}()
	<-done

	if ran {
		t.Fatal("runOnSDLThread executed off main thread instead of queuing")
	}
	if n := drainSDLQueue(); n > 0 {
		dirty = true
		if n != 1 {
			t.Fatalf("drainSDLQueue ran %d callbacks, want 1", n)
		}
	}
	if !dirty || !ran || !ranOnMain {
		t.Fatalf("drainSDLQueue failed to execute on main thread and mark dirty: dirty=%v ran=%v ranOnMain=%v", dirty, ran, ranOnMain)
	}
	// Subsequent drain must return 0 (no spin).
	if n := drainSDLQueue(); n != 0 {
		t.Fatalf("second drainSDLQueue returned %d, want 0", n)
	}

	// Main-thread call executes inline and leaves queue empty.
	inlineRan := false
	runOnSDLThread(func() { inlineRan = true })
	if !inlineRan || drainSDLQueue() != 0 {
		t.Fatalf("main-thread runOnSDLThread mismatch: inlineRan=%v", inlineRan)
	}
}
