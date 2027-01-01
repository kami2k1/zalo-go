package desktop

import (
	"encoding/binary"
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// Exact uninitialized x64 C-stack tail captured from shipped dist/windows/SDL2.dll v2.32.10.0.
var sdl2DirtyStackTail = []byte{
	0xff, 0xff, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
	0x00, 0x00, 0x7e, 0xac, 0x94, 0xc3, 0xf9, 0x7f,
	0x00, 0x00, 0xc0, 0xef, 0xbe, 0xee, 0xd6, 0x00,
	0x00, 0x00, 0xb0, 0xef, 0xbe, 0xee, '9', '8',
}

func makeDirtySDLTextEvent(evType uint32, text string, start, length int) [64]byte {
	var ev [64]byte
	binary.LittleEndian.PutUint32(ev[0:], evType)
	// Fill entire 32-byte C text buffer with invalid UTF-8 + non-zero stack garbage + ASCII digits.
	copy(ev[12:44], sdl2DirtyStackTail)
	n := copy(ev[12:43], text)
	ev[12+n] = 0 // SDL_utf8strlcpy writes exactly ONE NUL terminator and leaves bytes past it untouched.
	if evType == 0x302 {
		binary.LittleEndian.PutUint32(ev[44:], uint32(int32(start)))
		binary.LittleEndian.PutUint32(ev[48:], uint32(int32(length)))
	}
	return ev
}

func makeSDLMouseMotionEvent(x, y int) [64]byte {
	var ev [64]byte
	binary.LittleEndian.PutUint32(ev[0:], 0x400)
	binary.LittleEndian.PutUint32(ev[20:], uint32(int32(x)))
	binary.LittleEndian.PutUint32(ev[24:], uint32(int32(y)))
	return ev
}

func makeSDLWindowLeaveEvent() [64]byte {
	var ev [64]byte
	binary.LittleEndian.PutUint32(ev[0:], 0x200)
	ev[12] = 11
	return ev
}

func resetP1TestState(t *testing.T) {
	t.Helper()
	resetUITestState(t)
	oldSearchPre, oldFindPre := searchPreedit, findPreedit
	oldHover, oldPX, oldPY, oldInWin := uiHover, pointerX, pointerY, pointerInWindow
	oldSearchInChat, oldFindText := searchInChat, findText
	oldSocial, oldChooser := social, chooser
	oldLock := screenLock
	oldContacts := contactsWorkspace
	oldBubbles := append([]timelineBubbleMeta(nil), timelineBubbles...)
	oldQA := append([]timelineQuickAction(nil), timelineQuickActions...)
	oldFab := timelineFabRect
	t.Cleanup(func() {
		searchPreedit, findPreedit = oldSearchPre, oldFindPre
		uiHover, pointerX, pointerY, pointerInWindow = oldHover, oldPX, oldPY, oldInWin
		searchInChat, findText = oldSearchInChat, oldFindText
		social, chooser = oldSocial, oldChooser
		screenLock = oldLock
		contactsWorkspace = oldContacts
		timelineBubbles = oldBubbles
		timelineQuickActions = oldQA
		timelineFabRect = oldFab
		clearTimelineHover()
		dismissSheet()
		closeMenu()
		policyMu.Lock()
		clear(threadPolicies)
		policyMu.Unlock()
	})
	searchPreedit, findPreedit = "", ""
	uiHover = uiHoverTarget{}
	pointerX, pointerY, pointerInWindow = -1, -1, false
	searchInChat, findText = false, ""
	social, chooser = nil, nil
	screenLock = screenLockState{}
	contactsWorkspace = newContactCenterPanel()
	timelineBubbles = nil
	timelineQuickActions = nil
	timelineFabRect = rect{}
}

func TestP1SDLCStringAndDirtyStackGarbage(t *testing.T) {
	// 1. Direct sdlCString checks matching real SDL2.dll v2.32.10 buffers.
	cases := []string{
		"",
		"a",
		"b",
		"ư",
		"ớ",
		"ự",
		"Tiếng Việt có dấu",
		strings.Repeat("x", 31),
	}
	for _, want := range cases {
		ev := makeDirtySDLTextEvent(0x303, want, 0, 0)
		if got := sdlCString(ev[12:44]); got != want {
			t.Fatalf("sdlCString(%q) with dirty tail = %q, want %q", want, got, want)
		}
	}
	// Full 32-byte non-NUL buffer must not truncate.
	full32 := []byte(strings.Repeat("a", 32))
	if got := sdlCString(full32); got != strings.Repeat("a", 32) {
		t.Fatalf("sdlCString(32 bytes without NUL) = %q", got)
	}

	// 2. End-to-end handleLoopEvent with dirty stack tail across ALL input surfaces.
	resetP1TestState(t)
	var mx, my int
	dirty := false
	feed := func(ev [64]byte) {
		keep, _ := handleLoopEvent(&ev, &mx, &my, &dirty)
		if !keep {
			t.Fatalf("unexpected loop exit for event 0x%x", binary.LittleEndian.Uint32(ev[0:]))
		}
	}

	// Surface 1: Chat Composer — ASCII + Vietnamese UTF-8 + Unikey Backspace+replace sequence.
	focus = "draft"
	for _, chunk := range []string{"T", "i", "ế", "n", "g", " ", "V", "i", "ệ", "t", " ", "c", "ó", " ", "d", "ấ", "u", " ", "ớ", " ", "ự"} {
		feed(makeDirtySDLTextEvent(0x303, chunk, 0, 0))
	}
	if draft != "Tiếng Việt có dấu ớ ự" {
		t.Fatalf("composer dropped dirty-tail Vietnamese text: got %q", draft)
	}
	// Simulate Unikey/EVKey rapid VK_BACK (code 8) + WM_CHAR replacement ("ự" -> "ư").
	feed(makeSDLKeyDownEvent(8, false))
	feed(makeDirtySDLTextEvent(0x303, "ư", 0, 0))
	if draft != "Tiếng Việt có dấu ớ ư" {
		t.Fatalf("Unikey backspace+replace failed: got %q", draft)
	}

	// Surface 2: Sidebar Search (no stack garbage appended!).
	focus = "search"
	query = ""
	for _, chunk := range []string{"M", "y", " ", "P", "h", "a", "n"} {
		feed(makeDirtySDLTextEvent(0x303, chunk, 0, 0))
	}
	if query != "My Phan" {
		t.Fatalf("sidebar search corrupted by dirty tail: got %q (len=%d)", query, len(query))
	}

	// Surface 3: In-Chat Find (no stack garbage appended!).
	searchInChat = true
	focus = "find"
	findText = ""
	for _, chunk := range []string{"h", "ẹ", "n"} {
		feed(makeDirtySDLTextEvent(0x303, chunk, 0, 0))
	}
	if findText != "hẹn" {
		t.Fatalf("in-chat find corrupted by dirty tail: got %q", findText)
	}
	searchInChat = false

	// Surface 4: deskSheet normal search input + secret PIN input.
	sh := newSheet("Tìm thử", nil)
	sh.hint = "Nhập từ khóa"
	sh.search = true
	for _, chunk := range []string{"Đ", "à", " ", "N", "ẵ", "n", "g"} {
		feed(makeDirtySDLTextEvent(0x303, chunk, 0, 0))
	}
	if sh.input != "Đà Nẵng" {
		t.Fatalf("deskSheet input corrupted by dirty tail: got %q", sh.input)
	}
	shPin := newSheet("PIN", nil)
	shPin.hint = "Nhập PIN"
	shPin.secret = true
	shPin.secretMax = 4
	for _, d := range []string{"1", "2", "3", "4"} {
		feed(makeDirtySDLTextEvent(0x303, d, 0, 0))
	}
	if shPin.input != "1234" {
		t.Fatalf("deskSheet secret PIN failed with dirty tail (contains trailing '9','8'): got %q", shPin.input)
	}
	dismissSheet()

	// Surface 5: socialDialog search input (must NOT flash bogus "Tối đa 120 ký tự"!).
	social = &socialDialog{
		mode:  "members",
		field: "search",
		choices: []personChoice{
			{id: "1", name: "Hưng Đàm"},
			{id: "2", name: "Xuân Tùng"},
		},
	}
	social.filter()
	for _, chunk := range []string{"h", "u", "n", "g"} {
		feed(makeDirtySDLTextEvent(0x303, chunk, 0, 0))
	}
	if social.query != "hung" || social.msg != "" || len(social.filtered) != 1 || social.choices[social.filtered[0]].name != "Hưng Đàm" {
		t.Fatalf("socialDialog search failed: query=%q msg=%q filtered=%v", social.query, social.msg, social.filtered)
	}
	social = nil

	// Surface 6: listChooser search input (showChoices instantiates listChooser when >12 choices).
	names := []string{
		"Hưng Đàm", "My Phan", "Xuân Tùng", "Thu Đông", "Diệp Chi",
		"Châu Lê", "Tiến Nguyễn", "Hà Vũ", "Khoa Đỗ", "Lan Hoàng",
		"Minh Võ", "Ngọc Bùi", "Phương Mai", "Quang Lý",
	}
	order := make([]int, len(names))
	for i := range order {
		order[i] = i
	}
	showChoices(120, 120, order, "", "Tìm người", func(i int) string { return names[i] }, func(int) {})
	for _, chunk := range []string{"t", "u", "n", "g"} {
		feed(makeDirtySDLTextEvent(0x303, chunk, 0, 0))
	}
	if chooser == nil || chooser.query != "tung" || len(chooser.matches) != 1 || chooser.matches[0] != 2 {
		t.Fatalf("listChooser failed with dirty tail: chooser=%+v", chooser)
	}
	closeMenu()

	// Surface 7: App Lock 4-char passcode screen (dirty tail after NUL must be ignored!).
	screenLock.start("new")
	for _, d := range []string{"2", "4", "a", "B"} {
		ev := makeDirtySDLTextEvent(0x303, d, 0, 0)
		if !screenLock.event(&ev) {
			t.Fatal("app lock exited unexpectedly")
		}
		if screenLock.warning != "" {
			t.Fatalf("app lock flashed bogus warning %q on valid char %q with dirty tail", screenLock.warning, d)
		}
	}
	if string(screenLock.digits) != "24aB" {
		t.Fatalf("app lock captured wrong passcode with dirty tail: got %q, want 24aB", string(screenLock.digits))
	}
	screenLock.clear()
	screenLock.mode = ""

	// Surface 8: contactCenterPanel search input.
	focus = "contact-search"
	contactsWorkspace.searchFocused = true
	for _, chunk := range []string{"P", "h", "ư", "ơ", "n", "g"} {
		feed(makeDirtySDLTextEvent(0x303, chunk, 0, 0))
	}
	if contactsWorkspace.query != "Phương" {
		t.Fatalf("contactCenterPanel search failed with dirty tail: got %q", contactsWorkspace.query)
	}
}

func TestP1IMEPreeditAndTextInputRect(t *testing.T) {
	resetP1TestState(t)
	var mx, my int
	dirty := false
	feed := func(ev [64]byte) {
		dirty = false
		keep, _ := handleLoopEvent(&ev, &mx, &my, &dirty)
		if !keep {
			t.Fatal("unexpected loop exit")
		}
	}

	// 1. Empty draft IME preedit (0x302 with dirty tail): auto-focuses draft, shows preedit, updates caretRect!
	draft = ""
	editor = draftEditor{}
	focus = ""
	feed(makeDirtySDLTextEvent(0x302, "tiếng", 0, 5))
	if !dirty || focus != "draft" || !currentDraft().composing() || currentDraft().preedit != "tiếng" {
		t.Fatalf("empty-draft IME preedit failed: dirty=%v focus=%q composing=%v preedit=%q", dirty, focus, currentDraft().composing(), currentDraft().preedit)
	}
	rPre, ok := activeTextInputRect()
	if !ok || rPre.X <= int32(draftX()) {
		t.Fatalf("empty-draft IME caretRect did not advance past draftX: r=%+v ok=%v draftX=%d", rPre, ok, draftX())
	}
	// Commit composition via 0x303 clears preedit and inserts cleanly.
	feed(makeDirtySDLTextEvent(0x303, "tiếng ", 0, 0))
	if currentDraft().composing() || draft != "tiếng " {
		t.Fatalf("IME commit failed: composing=%v draft=%q", currentDraft().composing(), draft)
	}
	// Backspace on empty draft clears active IME preedit cleanly.
	draft = ""
	editor = draftEditor{}
	feed(makeDirtySDLTextEvent(0x302, "đang", 0, 4))
	if !currentDraft().composing() {
		t.Fatal("expected preedit on empty draft")
	}
	keyDown(8, false)
	if currentDraft().composing() {
		t.Fatal("Backspace on empty draft did not clear preedit")
	}

	// 2. Sidebar search IME preedit + Escape cancels composition before clearing query.
	focus = "search"
	query = "an"
	feed(makeDirtySDLTextEvent(0x302, "h", 0, 1))
	if !dirty || searchPreedit != "h" {
		t.Fatalf("sidebar search IME preedit failed: dirty=%v preedit=%q", dirty, searchPreedit)
	}
	if rSearch, ok := activeTextInputRect(); !ok || rSearch.X < 110 {
		t.Fatalf("sidebar search textInputRect invalid: %+v ok=%v", rSearch, ok)
	}
	keyDown(27, false)
	if searchPreedit != "" || query != "an" || focus != "search" {
		t.Fatalf("Esc should cancel search preedit first: preedit=%q query=%q focus=%q", searchPreedit, query, focus)
	}

	// 3. In-chat Find IME preedit.
	searchInChat = true
	focus = "find"
	findText = ""
	feed(makeDirtySDLTextEvent(0x302, "chà", 0, 3))
	if !dirty || findPreedit != "chà" {
		t.Fatalf("in-chat find IME preedit failed: dirty=%v preedit=%q", dirty, findPreedit)
	}
	findField, _ := inChatSearchInput()
	if rFind, ok := activeTextInputRect(); !ok || !findField.contains(int(rFind.X), int(rFind.Y)) || int(rFind.Y+rFind.H) > findField.bottom() {
		t.Fatalf("in-chat find textInputRect invalid: %+v ok=%v", rFind, ok)
	}
	keyDown(27, false)
	if findPreedit != "" || !searchInChat {
		t.Fatalf("Esc should cancel find preedit before closing find bar: preedit=%q open=%v", findPreedit, searchInChat)
	}
	searchInChat = false

	// 4. deskSheet IME preedit + textInputRect + Esc cancels composition without closing sheet.
	sh := newSheet("Đổi tên", nil)
	sh.hint = "Nhập tên mới"
	feed(makeDirtySDLTextEvent(0x302, "nhó", 0, 3))
	if !dirty || !sh.entry.composing() || sh.entry.preedit != "nhó" {
		t.Fatalf("deskSheet IME preedit failed: dirty=%v composing=%v preedit=%q", dirty, sh.entry.composing(), sh.entry.preedit)
	}
	if rSheet, ok := activeTextInputRect(); !ok || rSheet.W <= 0 || rSheet.H <= 0 {
		t.Fatalf("deskSheet textInputRect invalid: %+v ok=%v", rSheet, ok)
	}
	keyDown(27, false)
	if sheet == nil || sh.entry.composing() {
		t.Fatalf("Esc on deskSheet preedit should cancel preedit without closing sheet: sheet=%v composing=%v", sheet != nil, sh.entry.composing())
	}
	dismissSheet()

	// 4b. Emoji/Sticker popover & GIF panel: Esc during IME preedit cancels preedit instead of closing popover!
	epSheet := newSheet("Biểu cảm", nil)
	epSheet.hint = "Tìm kiếm biểu cảm"
	epSheet.emojis = &emojiPanel{}
	feed(makeDirtySDLTextEvent(0x302, "cườ", 0, 3))
	if !epSheet.entry.composing() {
		t.Fatal("emojiPanel did not accept IME preedit")
	}
	keyDown(27, false)
	if sheet == nil || epSheet.entry.composing() {
		t.Fatalf("Esc during emojiPanel IME preedit closed popover or left preedit: sheet=%v composing=%v", sheet != nil, epSheet.entry.composing())
	}
	keyDown(27, false)
	if sheet != nil {
		t.Fatal("second Esc after preedit cancel should close emojiPanel")
	}

	gpSheet := newSheet("GIF", nil)
	gpSheet.hint = "Tìm kiếm GIF"
	gpSheet.panel = &gifPanel{}
	feed(makeDirtySDLTextEvent(0x302, "mè", 0, 2))
	if !gpSheet.entry.composing() {
		t.Fatal("gifPanel did not accept IME preedit")
	}
	keyDown(27, false)
	if sheet == nil || gpSheet.entry.composing() {
		t.Fatalf("Esc during gifPanel IME preedit closed panel or left preedit: sheet=%v composing=%v", sheet != nil, gpSheet.entry.composing())
	}
	dismissSheet()

	// 5. socialDialog IME preedit + textInputRect + Esc cancels composition without closing modal.
	social = &socialDialog{mode: "members", field: "search"}
	feed(makeDirtySDLTextEvent(0x302, "dươ", 0, 3))
	if !dirty || social.preedit != "dươ" {
		t.Fatalf("socialDialog IME preedit failed: dirty=%v preedit=%q", dirty, social.preedit)
	}
	if rSoc, ok := activeTextInputRect(); !ok || rSoc.W <= 0 || rSoc.H <= 0 {
		t.Fatalf("socialDialog textInputRect invalid: %+v ok=%v", rSoc, ok)
	}
	keyDown(27, false)
	if social == nil || social.preedit != "" {
		t.Fatalf("Esc on socialDialog preedit should cancel preedit without closing dialog")
	}
	social = nil

	// 6. listChooser IME preedit + textInputRect (>12 items triggers listChooser).
	chOrder := make([]int, 14)
	for i := range chOrder {
		chOrder[i] = i
	}
	showChoices(100, 100, chOrder, "", "Tìm", func(i int) string {
		if i == 0 {
			return "Ăn trưa"
		}
		return "Liên hệ"
	}, func(int) {})
	if chooser == nil {
		t.Fatal("expected listChooser for >12 items")
	}
	feed(makeDirtySDLTextEvent(0x302, "ă", 0, 1))
	if !dirty || chooser.preedit != "ă" {
		t.Fatalf("listChooser IME preedit failed: dirty=%v preedit=%q", dirty, chooser.preedit)
	}
	if rCh, ok := activeTextInputRect(); !ok || rCh.W <= 0 {
		t.Fatalf("listChooser textInputRect invalid: %+v ok=%v", rCh, ok)
	}
	closeMenu()

	// 7. contactCenterPanel IME preedit + textInputRect.
	contactsWorkspace.searchBoxRect = rr(300, 100, 260, 32)
	contactsWorkspace.searchFocused = true
	focus = "contact-search"
	feed(makeDirtySDLTextEvent(0x302, "tâ", 0, 2))
	if !dirty || contactsWorkspace.preedit != "tâ" {
		t.Fatalf("contactCenterPanel IME preedit failed: dirty=%v preedit=%q", dirty, contactsWorkspace.preedit)
	}
	if rCC, ok := activeTextInputRect(); !ok || rCC.X < 332 {
		t.Fatalf("contactCenterPanel textInputRect invalid: %+v ok=%v", rCC, ok)
	}
}

func TestP1ComposerExpandSearchClearMicLockSendMsg(t *testing.T) {
	resetP1TestState(t)

	// 1. Sidebar search × clear button hit-box (scene.go:795 draws solid-close at x=299, y=56).
	query = "My Phan"
	searchPreedit = "x"
	offset = 40
	click(299, titleH+searchH/2, false)
	if query != "" || searchPreedit != "" || offset != 0 || focus != "search" {
		t.Fatalf("search clear × button failed: query=%q preedit=%q offset=%d focus=%q", query, searchPreedit, offset, focus)
	}

	// 2. Multi-line composer expansion up to pcInputScrollMaxH (124px) while keeping single-line at 90px (40+50).
	focus = "draft"
	draft = ""
	editor = draftEditor{}
	if composerInputHeight() != composerInputMinH || composerHeight() != composerH {
		t.Fatalf("empty draft height = (%d, %d), want (%d, %d)", composerInputHeight(), composerHeight(), composerInputMinH, composerH)
	}
	appendInput("Dòng 1\nDòng 2")
	h2 := composerInputHeight()
	if h2 <= composerInputMinH || !currentDraft().wideLayout {
		t.Fatalf("2-line draft did not wrap wide cleanly: inputH=%d wide=%v", h2, currentDraft().wideLayout)
	}
	appendInput("\nDòng 3")
	h3 := composerInputHeight()
	if h3 <= h2 || currentDraft().visibleLines() != 3 {
		t.Fatalf("3-line draft did not expand smoothly: inputH=%d prev=%d vis=%d", h3, h2, currentDraft().visibleLines())
	}
	appendInput("\nDòng 4")
	h4 := composerInputHeight()
	if h4 <= h3 || currentDraft().visibleLines() != 4 {
		t.Fatalf("4-line draft did not expand smoothly: inputH=%d prev=%d vis=%d", h4, h3, currentDraft().visibleLines())
	}
	appendInput("\nDòng 5\nDòng 6\nDòng 7")
	if sh := currentDraft().scrollAreaHeight(); sh != pcInputScrollMaxH || currentDraft().visibleLines() != 5 {
		t.Fatalf("5+-line draft did not cap scrollAreaHeight at pcInputScrollMaxH: scrollH=%d vis=%d", sh, currentDraft().visibleLines())
	}
	// Clicking each of the 5 visible lines must place caret on the corresponding line.
	e := currentDraft()
	for visRow := 0; visRow < 5; visRow++ {
		targetLine := e.first + visRow
		cy := e.lineY(targetLine)
		e.mouse(draftX()+1, cy, false, false)
		if gotRow := e.layout(); gotRow != targetLine {
			t.Fatalf("click on visible line %d (y=%d) landed on row %d, want %d", visRow, cy, gotRow, targetLine)
		}
	}

	// 3. Ghost Mic hit-box removed on composer toolbar right side.
	t.Run("ghost_mic_removed", func(t *testing.T) {
		testSampleSocial(t)
		draft = ""
		editor = draftEditor{}
		dismissSheet()
		// Previously x >= split()-50 opened voiceNote (when online != nil) or default fell through to composeMore!
		click(split()-20, H-composerHeight()+20, false)
		if sheet != nil {
			t.Fatalf("blank right composer toolbar unexpectedly opened sheet %q (ghost Mic / overly broad default)", sheet.title)
		}
	})

	// 4. LockSendMsg enforcement in composer (non-admin blocked, admin allowed).
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("900", "Nhóm Thông Báo", 12)
	installGroups(s, 1)
	selected = 0
	live = false
	online = nil
	local = nil
	draft = ""
	editor = draftEditor{}
	focus = ""

	policyMu.Lock()
	threadPolicies["900"] = threadPolicy{
		KnownGroup: true,
		Role:       roleMember,
		Setting:    model.GroupSetting{LockSendMsg: 1},
	}
	policyMu.Unlock()

	if !selectedSendLocked() || !composerReadOnly() {
		t.Fatalf("expected non-admin LockSendMsg to lock composer: locked=%v ro=%v", selectedSendLocked(), composerReadOnly())
	}
	click(navEnd+60, H-31, false)
	if focus == "draft" {
		t.Fatal("LockSendMsg allowed clicking into draft composer")
	}
	var mx, my int
	dirty := false
	ev := makeDirtySDLTextEvent(0x303, "Không được gửi", 0, 0)
	handleLoopEvent(&ev, &mx, &my, &dirty)
	if draft != "" {
		t.Fatalf("LockSendMsg allowed typing into draft: %q", draft)
	}
	evEdit := makeDirtySDLTextEvent(0x302, "test", 0, 4)
	handleLoopEvent(&evEdit, &mx, &my, &dirty)
	if currentDraft().composing() {
		t.Fatal("LockSendMsg allowed IME composition in draft")
	}
	draft = "bypass attempt"
	submit()
	if sent[0] != "" || draft != "bypass attempt" {
		t.Fatalf("LockSendMsg allowed submit(): sent=%q draft=%q", sent[0], draft)
	}
	draft = ""

	// Drag-and-drop file batch must ALSO be blocked by LockSendMsg (prepareFiles + fileBatch.valid).
	oldOnline := online
	online = &network{hidden: knownHiddenState()}
	t.Cleanup(func() { online = oldOnline })
	toast = ""
	prepareFiles([]string{t.TempDir()}, true)
	if sheet != nil || !strings.Contains(toast, "trưởng/phó nhóm") {
		t.Fatalf("LockSendMsg allowed drag-drop prepareFiles: sheet=%v toast=%q", sheet != nil, toast)
	}
	fb := &fileBatch{slot: 0, target: groups.rows[0]}
	if fb.valid() {
		t.Fatal("fileBatch.valid() returned true for non-admin in LockSendMsg group")
	}

	// Promote to Deputy admin -> composer and fileBatch unlock and accept typing + send.
	policyMu.Lock()
	threadPolicies["900"] = threadPolicy{
		KnownGroup: true,
		Role:       roleDeputy,
		Setting:    model.GroupSetting{LockSendMsg: 1},
	}
	policyMu.Unlock()
	if !fb.valid() {
		t.Fatal("fileBatch.valid() should allow deputy admin in LockSendMsg group")
	}
	online = oldOnline
	if selectedSendLocked() || composerReadOnly() {
		t.Fatalf("deputy admin should be allowed to post in LockSendMsg group")
	}
	click(navEnd+60, H-31, false)
	if focus != "draft" {
		t.Fatal("deputy admin could not focus composer")
	}
	evAdmin := makeDirtySDLTextEvent(0x303, "Thông báo mới", 0, 0)
	handleLoopEvent(&evAdmin, &mx, &my, &dirty)
	if draft != "Thông báo mới" {
		t.Fatalf("deputy admin could not type: %q", draft)
	}
}

func TestP1SocialDialogAndContactCenterSearch(t *testing.T) {
	resetP1TestState(t)

	// 1. socialDialog accent-folded search, Ctrl+A/C/X/V, clear ×, and no bogus "Tối đa 120 ký tự".
	set, get, free := api.SetClipboardText, api.GetClipboardText, api.Free
	t.Cleanup(func() { api.SetClipboardText, api.GetClipboardText, api.Free = set, get, free })
	var clipBuf []byte
	api.SetClipboardText = func(s string) int32 { clipBuf = append([]byte(s), 0); return 0 }
	api.GetClipboardText = func() *byte {
		if len(clipBuf) == 0 {
			return nil
		}
		return &clipBuf[0]
	}
	api.Free = func(*byte) {}

	d := &socialDialog{
		mode:  "members",
		field: "search",
		choices: []personChoice{
			{id: "1", name: "Hưng Đàm"},
			{id: "2", name: "Tiến Nguyễn"},
			{id: "3", name: "Xuân Tùng"},
		},
	}
	d.filter()
	// Invalid UTF-8 or NUL must NOT flash bogus "Tối đa 120 ký tự"!
	d.input(string([]byte{'a', 0x00, 0xff}), false)
	if d.msg != "" || d.query != "" {
		t.Fatalf("invalid UTF-8 flashed bogus message %q or mutated query %q", d.msg, d.query)
	}
	// Accent-folded matching: "tien nguyen" -> "Tiến Nguyễn".
	d.input("tien nguyen", false)
	if len(d.filtered) != 1 || d.choices[d.filtered[0]].id != "2" {
		t.Fatalf("accent-folded social search failed: filtered=%v", d.filtered)
	}
	// Ctrl+A -> Ctrl+C -> Backspace clears entire field.
	d.key('a', true)
	if !d.allSelected {
		t.Fatal("Ctrl+A did not select all in socialDialog")
	}
	d.key('c', true)
	if string(clipBuf) != "tien nguyen\x00" {
		t.Fatalf("Ctrl+C in socialDialog failed: %q", string(clipBuf))
	}
	d.key(8, false)
	if d.query != "" || len(d.filtered) != 3 {
		t.Fatalf("Ctrl+A + Backspace did not clear socialDialog search: query=%q filtered=%d", d.query, len(d.filtered))
	}
	// Ctrl+V pastes back, then Ctrl+A + typing replaces cleanly.
	d.key('v', true)
	if d.query != "tien nguyen" {
		t.Fatalf("Ctrl+V in socialDialog failed: %q", d.query)
	}
	d.key('a', true)
	d.input("tung", false)
	if d.query != "tung" || len(d.filtered) != 1 || d.choices[d.filtered[0]].id != "3" {
		t.Fatalf("Ctrl+A replace in socialDialog failed: query=%q filtered=%v", d.query, d.filtered)
	}
	// Clicking search clear × icon clears query.
	b := d.bounds()
	d.click(b.x+b.w-28, b.y+b.list-60)
	if d.query != "" || len(d.filtered) != 3 {
		t.Fatalf("socialDialog clear × click failed: query=%q filtered=%d", d.query, len(d.filtered))
	}
	// Genuine >120 rune input still shows exact length error.
	d.input(strings.Repeat("a", 121), false)
	if d.msg != "Tối đa 120 ký tự" {
		t.Fatalf("expected length warning on 121 runes, got %q", d.msg)
	}

	// 2. contactCenterPanel search wiring (both standalone and hosted in deskSheet.panel).
	testSampleSocial(t)
	cc := contactsWorkspace
	cc.searchBoxRect = rr(420, 120, 260, 32)
	cc.hits = []contactHitRect{
		{x: 420, y: 120, w: 260, h: 32, onClick: func(bool) { cc.searchFocused = true; focus = "contact-search" }},
	}
	if !cc.clickAt(450, 136, false) || !cc.searchFocused || focus != "contact-search" {
		t.Fatalf("contactCenterPanel search click did not focus: focused=%v focus=%q", cc.searchFocused, focus)
	}
	appendInput("my phan")
	if cc.query != "my phan" {
		t.Fatalf("contactCenterPanel standalone typing failed: %q", cc.query)
	}
	// Pressing Enter while focus == "contact-search" must NOT leak to submit() and send buffered chat draft!
	draft = "chưa gửi đâu"
	sentBefore := sent[selected]
	cc.preedit = "x"
	keyDown(13, false)
	if draft != "chưa gửi đâu" || sent[selected] != sentBefore || cc.preedit != "" {
		t.Fatalf("Enter in contact-search leaked into submit(): draft=%q sent=%q preedit=%q", draft, sent[selected], cc.preedit)
	}
	draft = ""
	keyDown('a', true)
	keyDown(8, false)
	if cc.query != "" {
		t.Fatalf("contactCenterPanel Ctrl+A+Backspace failed: %q", cc.query)
	}
	// Hosted inside deskSheet.panel: typing & IME route cleanly through deskSheet!
	sh := newSheet("Danh bạ", nil)
	sh.panel = cc
	cc.searchFocused = true
	sh.typeText("Trúc")
	if cc.query != "Trúc" {
		t.Fatalf("contactCenterPanel sheetPanel typing failed: %q", cc.query)
	}
	if !sh.setComposition("Ng", 0, 2) || cc.preedit != "Ng" {
		t.Fatalf("contactCenterPanel sheetPanel IME failed: preedit=%q", cc.preedit)
	}
	sh.keyMods(27, false, false) // cancels preedit without closing sheet
	if sheet == nil || cc.preedit != "" {
		t.Fatalf("Esc on contactCenterPanel preedit should cancel preedit first")
	}
	dismissSheet()
}

func TestP1HoverRepaintsNoIdleSpin(t *testing.T) {
	resetP1TestState(t)
	var mx, my int
	dirty := false
	move := func(x, y int) bool {
		dirty = false
		ev := makeSDLMouseMotionEvent(x, y)
		handleLoopEvent(&ev, &mx, &my, &dirty)
		return dirty
	}

	// Seed a synthetic timeline bubble + quick-action strip for hover transition testing.
	timelineBubbles = []timelineBubbleMeta{
		{msgID: "m1", x: navEnd + 70, y: top + 120, w: 180, h: 48, self: false},
	}
	timelineQuickActions = []timelineQuickAction{
		{x: navEnd + 258, y: top + 132, w: 30, h: 24, kind: "quote", m: inbox.Message{ID: "m1"}},
		{x: navEnd + 288, y: top + 132, w: 30, h: 24, kind: "react", m: inbox.Message{ID: "m1"}},
		{x: navEnd + 318, y: top + 132, w: 30, h: 24, kind: "more", m: inbox.Message{ID: "m1"}},
	}

	// Empty timeline space: first move stays clean, repeat move stays clean (NO idle 60fps spin!).
	if move(navEnd+20, top+20) {
		t.Fatal("empty timeline hover should not mark dirty")
	}
	if move(navEnd+25, top+22) {
		t.Fatal("moving within empty timeline must not spin dirty")
	}

	// Enter timeline bubble -> MUST mark dirty; moving inside same bubble -> MUST NOT mark dirty!
	if !move(navEnd+100, top+140) || uiHover.zone != hoverTimelineBubble || uiHover.msg != "m1" {
		t.Fatalf("hovering timeline bubble did not mark dirty: hover=%+v", uiHover)
	}
	if move(navEnd+105, top+142) {
		t.Fatal("moving 5px inside same timeline bubble must not re-dirty")
	}

	// Move onto quick-action strip buttons: quote -> react -> more -> leave!
	if !move(navEnd+270, top+140) || uiHover.sub != 1 {
		t.Fatalf("hovering quote quick-action did not mark dirty: hover=%+v", uiHover)
	}
	if move(navEnd+272, top+142) {
		t.Fatal("moving within same quick-action button must not spin dirty")
	}
	if !move(navEnd+300, top+140) || uiHover.sub != 2 {
		t.Fatalf("switching quick-action button did not mark dirty: hover=%+v", uiHover)
	}
	if !move(navEnd+20, top+20) || uiHover.zone != hoverNone {
		t.Fatalf("leaving bubble/quick-action did not mark dirty: hover=%+v", uiHover)
	}

	// Header buttons hover transition + no-spin within same button.
	r := split()
	if !move(r-72, titleH+headerH/2) || uiHover.zone != hoverHeaderBtn || uiHover.id != 4 {
		t.Fatalf("hovering header search button did not mark dirty: hover=%+v", uiHover)
	}
	if move(r-70, titleH+headerH/2+1) {
		t.Fatal("moving inside same header button must not spin dirty")
	}
	if !move(r-32, titleH+headerH/2) || uiHover.zone != hoverHeaderBtn || uiHover.id != 5 {
		t.Fatalf("switching header button did not mark dirty: hover=%+v", uiHover)
	}

	// Composer buttons hover transition (toolbar + emoji + send).
	compY := H - composerHeight() + 20
	if !move(navEnd+30, compY) || uiHover.zone != hoverComposerBtn || uiHover.id != 0 {
		t.Fatalf("hovering composer toolbar button did not mark dirty: hover=%+v", uiHover)
	}
	if move(navEnd+32, compY) {
		t.Fatal("moving inside same composer button must not spin dirty")
	}
	if !move(r-72, H-31) || uiHover.zone != hoverComposerBtn || uiHover.id != 10 {
		t.Fatalf("hovering emoji button did not mark dirty: hover=%+v", uiHover)
	}

	// Right-panel controls hover transition.
	detX := detailsLeft()
	if !move(detX+68, top+134) || uiHover.zone != hoverRightPanel || uiHover.id != 1 {
		t.Fatalf("hovering right-panel quick action did not mark dirty: hover=%+v", uiHover)
	}
	if move(detX+70, top+136) {
		t.Fatal("moving inside same right-panel control must not spin dirty")
	}

	// deskSheet hover via events.go (previously blocked by early break at events.go:865!).
	sh := newSheet("Test Hover", nil)
	sh.rows = []sheetRow{
		{title: "Mục 1", pick: func() {}},
		{title: "Mục 2", pick: func() {}},
	}
	b := sh.bounds()
	if !move(b.x+40, b.y+b.start+10) || sh.hoverRow != 0 {
		t.Fatalf("hovering sheet row 0 did not trigger sheet.hover/dirty: hoverRow=%d", sh.hoverRow)
	}
	if move(b.x+45, b.y+b.start+12) {
		t.Fatal("moving inside same sheet row must not spin dirty")
	}
	if !move(b.x+40, b.y+b.start+sheetRowH+10) || sh.hoverRow != 1 {
		t.Fatalf("hovering sheet row 1 did not trigger sheet.hover/dirty: hoverRow=%d", sh.hoverRow)
	}
	if !move(b.x+b.w-20, b.y+20) || sh.hoverBtn != 3 {
		t.Fatalf("hovering sheet close button did not trigger sheet.hover/dirty: hoverBtn=%d", sh.hoverBtn)
	}
	// Window leave clears sheet hover and main hover cleanly.
	leave := makeSDLWindowLeaveEvent()
	dirty = false
	handleLoopEvent(&leave, &mx, &my, &dirty)
	if !dirty || sh.hoverBtn != 0 || pointerInWindow {
		t.Fatalf("window leave did not reset hover cleanly: dirty=%v hoverBtn=%d inWin=%v", dirty, sh.hoverBtn, pointerInWindow)
	}
	dismissSheet()
}

func TestP1RealSDL2PushEventAndIMEIntegration(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires real SDL2 (set TEST_GPU=1)")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	resetP1TestState(t)

	initSDL(true)
	defer shutdown()

	// 1. Verify SDL2 IME hints were actually applied in SDL2.dll.
	if api.GetHint == nil {
		t.Fatal("api.GetHint not bound")
	}
	if got := goString(api.GetHint(sdlHintIMEShowUI)); got != "1" {
		t.Fatalf("SDL_GetHint(%q) = %q, want \"1\"", sdlHintIMEShowUI, got)
	}
	if got := goString(api.GetHint(sdlHintIMEInternalEditing)); got != "0" {
		t.Fatalf("SDL_GetHint(%q) = %q, want \"0\"", sdlHintIMEInternalEditing, got)
	}

	// 2. Intercept api.SetTextInputRect to verify real IME caret rect updates during scene() & events.
	origSetRect := api.SetTextInputRect
	var rectCalls []rect
	api.SetTextInputRect = func(r *rect) {
		if r != nil {
			rectCalls = append(rectCalls, *r)
		}
		if origSetRect != nil {
			origSetRect(r)
		}
	}
	t.Cleanup(func() { api.SetTextInputRect = origSetRect })
	hasTextInputRect = false

	api.StartTextInput()
	defer api.StopTextInput()

	// Drain any startup SDL window events before pushing our synthetic dirty-tail events.
	var drain [64]byte
	for api.PollEvent(&drain) != 0 {
		drain = [64]byte{}
	}

	// 3. Push REAL SDL_TEXTEDITING (0x302) + SDL_TEXTINPUT (0x303) + Unikey SDL_KEYDOWN(8)+0x303
	//    with dirty non-UTF-8 tail bytes through real SDL2.dll SDL_PushEvent -> SDL_PollEvent!
	focusMainSDLFixture(t)
	if api.PushEvent == nil {
		t.Fatal("api.PushEvent not bound")
	}
	focus = "draft"
	draft = ""
	editor = draftEditor{}

	preEv := makeDirtySDLTextEvent(0x302, "tiế", 0, 3)
	if n := api.PushEvent(&preEv); n < 1 {
		t.Fatalf("SDL_PushEvent(0x302) failed: %d (%s)", n, api.GetError())
	}

	var mx, my int
	dirty := false
	polled := [64]byte{}
	if api.PollEvent(&polled) == 0 {
		t.Fatal("SDL_PollEvent did not return pushed 0x302 event")
	}
	handleLoopEvent(&polled, &mx, &my, &dirty)
	if !currentDraft().composing() || currentDraft().preedit != "tiế" {
		t.Fatalf("real SDL2 0x302 preedit failed: composing=%v preedit=%q", currentDraft().composing(), currentDraft().preedit)
	}
	// Render empty draft with active IME preedit (must not panic and must update SetTextInputRect!).
	scene()
	api.RenderPresent(renderer)
	if len(rectCalls) == 0 {
		t.Fatal("scene() did not call SDL_SetTextInputRect for active IME preedit")
	}

	// Drain any sentinel/window events generated by RenderPresent before pushing text events.
	for {
		drain = [64]byte{}
		if api.PollEvent(&drain) == 0 {
			break
		}
	}

	// Push Vietnamese UTF-8 text via real SDL_PushEvent(0x303) with dirty stack tail bytes!
	chunks := []string{"Tiếng ", "Việt ", "có ", "dấu ", "ớ ", "ự"}
	for _, ch := range chunks {
		ev := makeDirtySDLTextEvent(0x303, ch, 0, 0)
		if n := api.PushEvent(&ev); n < 1 {
			t.Fatalf("SDL_PushEvent(0x303 %q) failed: %d", ch, n)
		}
	}
	// Follow with Unikey-style Backspace + "ư" replacement pushed through SDL2 queue.
	bs := makeSDLKeyDownEvent(8, false)
	if n := api.PushEvent(&bs); n < 1 {
		t.Fatalf("SDL_PushEvent(Backspace) failed: %d", n)
	}
	rep := makeDirtySDLTextEvent(0x303, "ư", 0, 0)
	if n := api.PushEvent(&rep); n < 1 {
		t.Fatalf("SDL_PushEvent(replacement) failed: %d", n)
	}

	// Poll all pushed events through real SDL2.dll (skipping SDL 2.26+ SDL_POLLSENTINEL 0x7f00).
	sawDirtyTail := false
	for sentinels := 0; sentinels < 3; {
		polled = [64]byte{}
		if api.PollEvent(&polled) == 0 {
			if binary.LittleEndian.Uint32(polled[0:4]) == 0x7f00 {
				sentinels++
				continue
			}
			break
		}
		if binary.LittleEndian.Uint32(polled[0:4]) == 0x303 && polled[43] == '8' && polled[41] == 0xee {
			sawDirtyTail = true
		}
		handleLoopEvent(&polled, &mx, &my, &dirty)
	}
	if !sawDirtyTail {
		t.Fatal("real SDL2 PushEvent/PollEvent did not preserve dirty non-UTF-8 tail bytes")
	}
	if draft != "Tiếng Việt có dấu ớ ư" {
		t.Fatalf("real SDL2 PushEvent/PollEvent text mismatch: got %q, want %q", draft, "Tiếng Việt có dấu ớ ư")
	}

	// Render multi-line expanded composer (6 lines) and verify SetTextInputRect moved.
	beforeRects := len(rectCalls)
	appendInput("\nDòng 2\nDòng 3\nDòng 4\nDòng 5\nDòng 6")
	scene()
	api.RenderPresent(renderer)
	if currentDraft().scrollAreaHeight() != pcInputScrollMaxH {
		t.Fatalf("expected expanded scroll area height %d, got %d", pcInputScrollMaxH, currentDraft().scrollAreaHeight())
	}
	if len(rectCalls) <= beforeRects {
		t.Fatal("SetTextInputRect did not update after multi-line composer expansion")
	}

	// Render LockSendMsg locked group composer cleanly under both light & dark themes.
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("901", "Cộng đồng khóa gửi", 50)
	installGroups(s, 1)
	selected = 0
	policyMu.Lock()
	threadPolicies["901"] = threadPolicy{
		KnownGroup: true,
		Role:       roleMember,
		Setting:    model.GroupSetting{LockSendMsg: 1},
	}
	policyMu.Unlock()
	for _, pal := range []palette{day, night} {
		theme = pal
		scene()
		api.RenderPresent(renderer)
	}
}
