package desktop

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestInChatPanelUnicodeInputLimit(t *testing.T) {
	resetUITestState(t)
	oldToast, oldUntil := toast, toastUntil
	defer func() { toast, toastUntil = oldToast, oldUntil }()
	oldOpen, oldFocus, oldValue, oldPreedit := searchInChat, focus, findText, findPreedit
	defer func() {
		searchInChat, focus, findText, findPreedit = oldOpen, oldFocus, oldValue, oldPreedit
		resetInChatSearchState()
	}()
	searchInChat, focus, findText = true, "find", ""
	appendInput(strings.Repeat("ấ", 99))
	appendInput("ộ!!")
	if toast != "Vui lòng nhập ít hơn 100 ký tự" {
		t.Fatal("no maximum keyword notice")
	}
	if want := strings.Repeat("ấ", 99) + "ộ"; findText != want {
		t.Fatalf("find limit split Vietnamese text: got %d characters, want 100", len([]rune(findText)))
	}
	findText = ""
	appendInput(strings.Repeat("😅", 51))
	if findText != strings.Repeat("😅", 50) {
		t.Fatal("HTML maxlength=100 counts UTF-16 units, never half of a supplementary character")
	}
}

func TestInChatPanelEditorSelectionDoesNotEditDraft(t *testing.T) {
	inChatFixture(t, 3)
	draft = "bản nháp"
	inChatSearchText("Tôi hẹn mai")
	inChatSearchKey(keyEnd, false, false, false)
	for range 3 {
		inChatSearchKey(keyLeft, false, true, false)
	}
	inChatSearchText("nay")
	if findText != "Tôi hẹn nay" {
		t.Fatalf("middle selection was not replaced: %q", findText)
	}
	inChatSearchKey('z', true, false, false)
	if findText != "Tôi hẹn mai" {
		t.Fatalf("undo changed wrong field: %q", findText)
	}
	inChatSearchKey(keyHome, false, false, false)
	inChatSearchKey(127, false, false, false)
	if findText != "ôi hẹn mai" {
		t.Fatalf("Delete did not follow the caret: %q", findText)
	}
	inChatSearchKey('a', true, false, false)
	inChatSearchText("👨‍👩‍👧‍👧")
	inChatSearchKey(8, false, false, false)
	if findText != "" || draft != "bản nháp" {
		t.Fatal("selection/backspace split a grapheme or edited the draft")
	}
}

func inChatFixture(t *testing.T, count int) {
	t.Helper()
	resetUITestState(t)
	timelineTestReset(t)
	prevQuery, prevEdit := findText, findPreedit
	prevToast, prevUntil := toast, toastUntil
	toast, toastUntil = "", time.Time{}
	prevOpen := connectionDown.Swap(false)
	t.Cleanup(func() {
		closeChatSearch()
		resetInChatSearchState()
		findText, findPreedit = prevQuery, prevEdit
		toast, toastUntil = prevToast, prevUntil
		connectionDown.Store(prevOpen)
	})
	s := inbox.NewPrivate()
	t.Cleanup(func() { s.Close() })
	s.Describe("u201", "Minh Anh", 0)
	s.Describe("33", "Nhóm kiểm thử", 4)
	installGroups(s, 2)
	selected, infoOpen = 0, false
	groups.rows[0].Direct = true
	groups.noOlder = true
	now := time.Now().UnixMilli()
	for i := 0; i < count; i++ {
		m := inbox.Message{ID: fmt.Sprint(1000 - i), Text: fmt.Sprintf("Lịch hẹn thứ %d", i+1), At: now - int64(i)*3600000, ThreadID: "u201", Sender: "Minh Anh", UID: "201"}
		if i%2 == 1 {
			m.UID, m.Self, m.Sender = "0", true, "Bạn"
		}
		if i%3 == 2 {
			m.Text = fmt.Sprintf("[Tệp] Lịch hẹn tháng %d.pdf", i+1)
		}
		groups.page = append(groups.page, m)
	}
	startFind()
	if !searchInChat || !inChatPanel.current() {
		t.Fatal("search not attached to selected thread")
	}
}

func awaitInChatPanel(t *testing.T) {
	t.Helper()
	tickInChatSearch(time.Now().Add(inChatDelay + time.Second))
	stop := time.Now().Add(4 * time.Second)
	for inChatPanel.pending != nil && time.Now().Before(stop) {
		tickInChatSearch(time.Now())
		runtime.Gosched()
	}
	if inChatPanel.pending != nil || !inChatPanel.due.IsZero() || inChatPanel.result.Err != nil {
		t.Fatalf("search did not settle with results: %v", inChatPanel.result.Err)
	}
}

func TestInChatPanelDebounceCancelAndNavigation(t *testing.T) {
	inChatFixture(t, 28)
	p := &inChatPanel
	if !inChatSearchText("lich") || inChatSearchDeadline().IsZero() {
		t.Fatal("typing did not arm search")
	}
	due := p.due
	tickInChatSearch(due.Add(-time.Millisecond))
	if p.pending != nil || !p.due.Equal(due) {
		t.Fatal("started query before configured debounce")
	}
	inChatSearchText(" HẸN")
	awaitInChatPanel(t)
	if p.count() != 10 || !p.result.MoreMessages || !p.result.MoreFiles || p.result.Messages[0].ID != "1000" || p.result.Files[0].ID != "998" || groups.highlightID != "" {
		t.Fatalf("first paint messages=%d files=%d more=%v/%v jump=%s", len(p.result.Messages), len(p.result.Files), p.result.MoreMessages, p.result.MoreFiles, groups.highlightID)
	}
	if !inChatSearchKey(1073741884, false, false, false) || groups.highlightID != "1000" {
		t.Fatal("F3 did not jump by ID")
	}
	inChatSearchKey(13, false, false, false)
	if groups.highlightID != "999" {
		t.Fatalf("Enter jumped to %s", groups.highlightID)
	}
	inChatSearchKey(1073741884, false, true, false)
	if groups.highlightID != "1000" {
		t.Fatalf("Shift+F3 jumped to %s", groups.highlightID)
	}
	p.load(true)
	awaitInChatPanel(t)
	if len(p.result.Messages) != 5 || len(p.result.Files) != 9 || !p.result.MoreMessages || p.result.MoreFiles {
		t.Fatal("loading files moved the message cursor")
	}
	p.load(false)
	awaitInChatPanel(t)
	if len(p.result.Messages) != 28 || p.result.MoreMessages {
		t.Fatal("loading messages did not fill the remainder")
	}
	inChatSearchKey('a', true, false, false)
	inChatSearchText("từ không khớp")
	if p.count() != 0 || p.chosen != "" {
		t.Fatal("old previews remained visible after changing query")
	}
	awaitInChatPanel(t)
	if inChatSearchState != inChatSearchNoResult || !p.due.IsZero() {
		t.Fatal("no-result state or wakeup incorrect")
	}

	late := make(chan inChatResults, 2)
	ctx, cancel := context.WithCancel(t.Context())
	p.pending, p.cancel = late, cancel
	late <- inChatResults{Partial: true, Messages: []inbox.Message{{ID: "123", Text: "first"}}}
	tickInChatSearch(time.Now())
	if p.count() != 1 || p.pending == nil || ctx.Err() != nil {
		t.Fatal("first partial result ended search")
	}
	inChatSearchText("a")
	if ctx.Err() == nil || p.pending != nil || p.count() != 0 {
		t.Fatal("replacement did not cancel old query")
	}
	late <- inChatResults{Messages: []inbox.Message{{ID: "456", Text: "late"}}}
	p.pending = late
	selected = 1
	tickInChatSearch(time.Now())
	if searchInChat || p.count() != 0 || p.id != "" || !inChatSearchDeadline().IsZero() {
		t.Fatal("stale result exposed on another thread")
	}
}

func TestInChatPanelDateOnlyAndSenderOnly(t *testing.T) {
	inChatFixture(t, 8)
	p := &inChatPanel
	if len(p.filters.senders) != 2 || p.filters.senders[0].id != "0" || p.filters.senders[1].id != "201" {
		t.Fatal("direct chat needs self and peer choices")
	}
	p.pickSender(p.filters.senders[0])
	awaitInChatPanel(t)
	if len(p.result.Messages) != 4 || len(p.result.Files) != 1 || findText != "" {
		t.Fatalf("self without text count=%d", p.count())
	}
	for _, m := range p.result.Messages {
		if !m.Self {
			t.Fatal("sender filter leaked peer")
		}
	}
	p.pickSender(personChoice{})
	if !inChatSearchDeadline().IsZero() || p.count() != 0 {
		t.Fatal("cleared last filter still querying")
	}
	p.pickDates(groups.page[1].At, groups.page[0].At)
	awaitInChatPanel(t)
	if p.count() != 2 {
		t.Fatalf("inclusive date range count=%d", p.count())
	}
	zone := time.FixedZone("ICT", 7*60*60)
	now := time.Date(2026, 5, 2, 20, 59, 15, 0, zone)
	start, end := inChatPreset(now, 1, 0)
	wantStart := time.Date(2026, 4, 2, 0, 0, 0, 0, zone)
	wantEnd := time.Date(2026, 5, 3, 0, 0, 0, 0, zone).UnixMilli() - 1
	if start != wantStart.UnixMilli() || end != wantEnd {
		t.Fatal("month filter lost the user's local day boundary")
	}
}

func TestInChatPanelLongPhotoCaptionAndFileName(t *testing.T) {
	p := &inChatPanelState{filter: inChatFilter{Query: "de cuong"}}
	for i, kind := range []model.MsgType{model.MsgTypePhoto, model.MsgTypeVideo, model.MsgTypeContact, model.MsgTypeFile} {
		m := inChatQueryMessage(i+1, int64(i+1), kind, strings.Repeat("nội dung ", 45)+"Đề cương")
		preview := p.rowPreview(m, kind == model.MsgTypeFile, 200)
		if !strings.Contains(preview.line, "Đề cương") || strings.Contains(preview.line, "[Hình ảnh]") || !strings.HasPrefix(preview.line, "…") {
			t.Fatalf("message %s shows label instead of matching caption: %q", kind, preview.line)
		}
		if kind == model.MsgTypeFile && (preview.icon == "" || preview.prefix == "") {
			t.Fatal("missing file metadata")
		}
	}
}

func TestInChatPanelSameThreadReloadAndExpiry(t *testing.T) {
	inChatFixture(t, 5)
	closeChatSearch()
	online = &network{ctx: t.Context(), current: "u201", hidden: knownHiddenState()}
	startFind()
	p := &inChatPanel
	inChatSearchText("hẹn")
	late := make(chan inChatResults, 1)
	p.due = time.Time{}
	ctx, cancel := context.WithCancel(t.Context())
	p.cancel, p.pending = cancel, late
	late <- inChatResults{Messages: []inbox.Message{{ID: "old", ThreadID: "u201", Text: "hẹn cũ"}}}
	online.sequence++
	now := time.Now()
	tickInChatSearch(now)
	if !searchInChat || ctx.Err() == nil || p.pending != nil || !p.due.Equal(now.Add(p.debounce())) || findText != "hẹn" || p.count() != 0 {
		t.Fatal("same-thread F5 leaked an old response or dismissed the panel")
	}
	awaitInChatPanel(t)
	if len(p.result.Messages) != 5 || len(p.result.Files) != 1 {
		t.Fatalf("reload returned %d results", p.count())
	}
	p.result.Messages[0].Expires = now.Add(time.Hour).UnixMilli()
	p.validateResults(now, true)
	if p.deadline().UnixMilli() != p.result.Messages[0].Expires {
		t.Fatal("TTL not scheduled")
	}
	p.result.Messages[0].Expires = time.Now().Add(-time.Second).UnixMilli()
	p.expires = time.UnixMilli(p.result.Messages[0].Expires)
	tickInChatSearch(time.Now())
	if len(p.result.Messages) != 4 || len(p.result.Files) != 1 || !p.deadline().IsZero() {
		t.Fatal("stale expiring result or busy wakeup")
	}
}

func TestInChatPanelGeometryAndNoCloudSender(t *testing.T) {
	inChatFixture(t, 2)
	closeChatSearch()
	people[0].name = "My Documents"
	startFind()
	p := &inChatPanel
	if !p.filters.hideSender || p.layout().sender.W != 0 {
		t.Fatal("My Documents exposed a redundant sender filter")
	}
	for _, w := range []int{400, 456, 560, 720, 880, 881, 1280, 1920} {
		W, H = w, 560
		compactShowChat = isCompactLayout(w)
		for _, hide := range []bool{true, false} {
			p.filters.hideSender = hide
			g := p.layout()
			if !g.modern || g.mini != (w < 1190) || g.bar.right() != w || !g.mini && split() != g.bar.X || g.mini && split() != w {
				t.Fatalf("wrong layout at %d", w)
			}
			for _, r := range []shellRect{g.input, g.close, g.date, g.sender, g.up, g.down} {
				if r.W > 0 && (!g.bar.contains(r.X, r.Y) || !g.bar.contains(r.right()-1, r.bottom()-1)) {
					t.Fatalf("control outside chat at %d: %+v in %+v", w, r, g.bar)
				}
			}
			if g.input.Y < g.close.bottom() || g.sender.W > 0 && g.sender.right() > g.date.X || g.up.W > 0 || g.down.W > 0 {
				t.Fatalf("overlap at %d: %+v", w, g)
			}
		}
	}
}

func TestInChatPanelSingleCategoryScrollLoadsMore(t *testing.T) {
	inChatFixture(t, 70)
	for i := range groups.page {
		groups.page[i].Text = "Tìm thêm"
	}
	p := &inChatPanel
	inChatSearchText("tìm")
	awaitInChatPanel(t)
	p.controls = p.layout()
	p.sidebar = p.side(p.controls)
	if len(p.result.Messages) != 55 || len(p.result.Files) != 0 || !p.result.MoreMessages {
		t.Fatalf("did not prefill message-only search, got %d", p.count())
	}
	for _, v := range p.sidebar.rows {
		if v.more {
			t.Fatal("message-only section got redundant button")
		}
	}
	want := min(70, p.count()+p.moreLimit(false))
	if !inChatSearchWheel(p.sidebar.body.cx(), p.sidebar.body.cy(), -1, -p.sidebar.total) {
		t.Fatal("first page did not capture wheel")
	}
	awaitInChatPanel(t)
	if len(p.result.Messages) != want || len(p.result.Files) != 0 {
		t.Fatalf("expected viewport+bonus in only category, want %d got %d", want, p.count())
	}
}

func TestInChatPanelNoReceiptsOrLateRecall(t *testing.T) {
	inChatFixture(t, 6)
	p := &inChatPanel
	inChatSearchText("hẹn")
	awaitInChatPanel(t)
	target := p.result.Messages[0]
	groups.store.Recall(p.id, model.ID(target.ID))
	p.jump(target.ID)
	if p.chosen != "" || groups.highlightID != "" {
		t.Fatal("recalled row was still clickable")
	}
	oldWin, oldLive, oldHidden, oldMin, oldFocused := win, sdlWindowLive, windowHidden, windowMinimized, windowFocused
	defer func() {
		win, sdlWindowLive, windowHidden, windowMinimized, windowFocused = oldWin, oldLive, oldHidden, oldMin, oldFocused
	}()
	win, sdlWindowLive, windowHidden, windowMinimized, windowFocused = 1, true, false, false, true
	if mainChatExposed() {
		t.Fatal("search toolbar still exposed main chat for receipts")
	}
	pc := &popoutChatWindow{}
	pc.search.open = true
	if !pc.timelineCovered() {
		t.Fatal("child search still exposed chat for receipts")
	}
	pc.search.open = false
	closeChatSearch()
	if pc.timelineCovered() || !mainChatExposed() {
		t.Fatal("closing search left receipts blocked")
	}
}

func TestInChatPanelSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	inChatFixture(t, 32)
	groups.page[3].Text = "Lịch — hẹn thứ 4"
	W, H = 1280, 720
	initSDL(true)
	defer shutdown()
	focusMainSDLFixture(t)
	p := &inChatPanel
	paint := func(label string) {
		t.Helper()
		scene()
		if path := os.Getenv("ZALO_INCHAT_PREVIEW_DIR"); path != "" && label != "" {
			saveProofPNG(t, readRendererRectNRGBA(t, renderer, 0, 0, W, H), filepath.Join(path, label+".png"))
		}
		api.RenderPresent(renderer)
	}
	clickAt := func(r shellRect) {
		t.Helper()
		if r.W < 1 || r.H < 1 || !clickOpts(r.cx(), r.cy(), 1, false) {
			t.Fatalf("click missed %+v", r)
		}
	}
	pickerHit := func(k string, day int) shellRect {
		t.Helper()
		for _, h := range p.filters.hits {
			if h.key == k && h.day == day {
				return h.rect
			}
		}
		t.Fatalf("no picker item %s/%d", k, day)
		return shellRect{}
	}
	paint("empty")
	if p.sidebar.bounds.X != split() || p.sidebar.bounds.right() != W || p.controls.mini || p.sidebar.bounds.W != rightW {
		t.Fatal("full panel did not occupy right information column")
	}
	clickAt(p.controls.input)
	text := makeMultiWinEvent(0x303, mainWindowID())
	copy(text[12:44], "lich hen")
	captionEvent(t, text)
	awaitInChatPanel(t)
	paint("results")
	if len(p.result.Messages) != 4 || len(p.result.Files) != 3 {
		t.Fatalf("expected 4 messages and 3 files for measured body, got %d/%d", len(p.result.Messages), len(p.result.Files))
	}
	body := p.sidebar.body
	beforeOffset, beforePage := offset, groups.pageOffset
	beforeWheel := mainWheel
	defer func() { mainWheel = beforeWheel }()
	e := preciseWheelEvent(mainWindowID(), logicalToWindowPx(body.cx()), logicalToWindowPx(body.cy()), 0, -.5, false)
	captionEvent(t, e)
	if p.scroll != timelineWheelPixels/2 || offset != beforeOffset || groups.pageOffset != beforePage {
		t.Fatalf("fractional wheel leaked, resultScroll=%d list=%d page=%d", p.scroll, offset, groups.pageOffset)
	}
	p.scroll = 0
	paint("")
	clickAt(shellRect{body.X, body.Y + inChatTitleH, body.W, inChatRowH})
	if groups.highlightID != "1000" || selected != 0 || !searchInChat {
		t.Fatalf("clicked through result, expected original message, got %s in %d", groups.highlightID, selected)
	}
	clickAt(p.controls.sender)
	paint("sender")
	clickAt(pickerHit("sender", 0))
	awaitInChatPanel(t)
	if p.filter.Sender != "0" {
		t.Fatal("click did not select self")
	}
	clickAt(p.controls.date)
	paint("date")
	clickAt(pickerHit("start", 0))
	paint("calendar")
	clickAt(pickerHit("day", 1))
	paint("")
	clickAt(pickerHit("day", 1))
	paint("")
	clickAt(pickerHit("confirm", 0))
	if p.filter.StartMS <= 0 || p.filter.EndMS < p.filter.StartMS {
		t.Fatal("custom date did not apply")
	}
	p.pickDates(0, 0)
	p.openDates(true, true)
	paint("date-v2")
	clickAt(pickerHit("week", 0))
	paint("date-v2-preset")
	if p.filter.StartMS != 0 || p.filters.dates.empty() {
		t.Fatal("V2 preset must wait for confirmation")
	}
	clickAt(pickerHit("confirm", 0))
	if p.filter.StartMS == 0 || p.filter.EndMS == 0 || p.filters.active != "" {
		t.Fatal("V2 confirmation was not applied")
	}
	p.openDates(true, false)
	paint("")
	for _, v := range p.filters.hits {
		if v.key == "week" {
			t.Fatal("disabled presets still visible")
		}
	}
	clickAt(pickerHit("reset", 0))
	paint("")
	clickAt(pickerHit("start", 0))
	copy(text[12:44], "29022024\x00")
	captionEvent(t, text)
	paint("date-v2-typed")
	if p.filters.dates.fieldText(0) != "29/02/2024" || findText != "lich hen" {
		t.Fatalf("date text %q query %q", p.filters.dates.fieldText(0), findText)
	}
	if r, ok := activeTextInputRect(); !ok || !p.filters.dates.fields[0].contains(int(r.X), int(r.Y)) {
		t.Fatalf("date IME caret %+v %v", r, ok)
	}
	clickAt(pickerHit("end", 0))
	copy(text[12:44], "28022024\x00")
	captionEvent(t, text)
	paint("date-v2-invalid")
	for _, v := range p.filters.hits {
		if v.key == "confirm" {
			t.Fatal("reversed range enabled confirmation")
		}
	}
	inChatSearchKey(27, false, false, false)
	p.pickDates(0, 0)
	p.pickSender(personChoice{})
	awaitInChatPanel(t)
	W, H = 590, 640
	compactShowChat = true
	theme = night
	paint("mini")
	if !p.controls.mini || p.sidebar.bounds.H != H-titleH || p.sidebar.bounds.W != rightW || p.sidebar.bounds.right() != W {
		t.Fatal("bad mini geometry")
	}
	body = p.sidebar.body
	clickAt(shellRect{body.X, body.Y + inChatTitleH + inChatRowH, body.W, inChatRowH})
	paint("mini-jump")
	if p.chosen != "999" || groups.highlightID != "999" {
		t.Fatalf("mini did not select the clicked message %s", groups.highlightID)
	}
	clickAt(shellRect{navW + 2, top + 10, 30, 30})
	if searchInChat || p.saved == nil || selected != 0 {
		t.Fatal("backdrop did not dismiss without click-through")
	}
	startFind()
	if findText != "lich hen" || p.saved != nil {
		t.Fatal("backdrop discarded the search criteria")
	}
	awaitInChatPanel(t)
	paint("")
	if p.sidebar.bounds.H == 0 {
		t.Fatal("focus did not restore mini results")
	}
	W, H = 320, 370
	p.openDates(true, true)
	paint("date-v2-small")
	for _, v := range p.filters.hits {
		r := v.rect
		if r.W <= 0 || r.H <= 0 || r.X < 0 || r.Y < titleH || r.right() > W || r.bottom() > H {
			t.Fatalf("date %s outside narrow window: %+v", v.key, r)
		}
	}
	clickAt(pickerHit("month", 0))
	paint("")
	clickAt(pickerHit("confirm", 0))
	paint("")
	clickAt(p.controls.close)
	if searchInChat || !inChatSearchDeadline().IsZero() {
		t.Fatal("closing did not release search")
	}
}
