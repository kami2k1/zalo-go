package desktop

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
)

func setupDraft(t *testing.T) {
	t.Helper()
	old, oldDraft, oldFocus, oldToast, oldReply := editor, draft, focus, toast, replyTo
	oldSel, oldInfo, oldW, oldH := selected, infoOpen, W, H
	clearFailedDrafts()
	composerTyping = typingController{}
	t.Cleanup(func() {
		editor, draft, focus, toast, replyTo = old, oldDraft, oldFocus, oldToast, oldReply
		selected, infoOpen, W, H = oldSel, oldInfo, oldW, oldH
		clearFailedDrafts()
		composerTyping = typingController{}
		closeMenu()
		dismissSheet()
	})
	draft, focus, editor, replyTo = "", "draft", draftEditor{}, nil
	W, H, infoOpen = 1000, 720, false
}

func TestDraftUnicodeAndUndo(t *testing.T) {
	setupDraft(t)
	clusters := []string{"a", "o\u031b\u0301", "🇻🇳", "👍🏽", "👩‍👩‍👧‍👦", "❤️"}
	src := strings.Join(clusters, "")
	appendInput(src)
	if currentDraft().end() != len(clusters) {
		t.Fatal("cluster count")
	}
	for i := len(clusters) - 1; i >= 0; i-- {
		keyDown(8, false)
		if draft != strings.Join(clusters[:i], "") {
			t.Fatalf("backspace split cluster %d: %q", i, draft)
		}
	}
	for range clusters {
		keyDown('z', true)
	}
	if draft != src {
		t.Fatal("undo lost source bytes")
	}
	keyDown('y', true)
	if draft != strings.Join(clusters[:len(clusters)-1], "") {
		t.Fatal("redo")
	}
	keyDown(keyHome, true)
	keyDown(127, false)
	keyWithMods(keyRight, false, true)
	appendInput("ớ")
	if draft != "ớ🇻🇳👍🏽👩‍👩‍👧‍👦" {
		t.Fatal("replace middle", draft)
	}
	keyDown('a', true)
	appendInput("o")
	appendInput("\u031b")
	appendInput("\u0301")
	if currentDraft().head != 1 {
		t.Fatal("combining marks entered separately")
	}
	keyDown(8, false)
	if draft != "" {
		t.Fatal("combining marks were left behind")
	}
	appendInput(strings.Repeat("a", draftLimit))
	keyWithMods(keyLeft, false, true)
	appendInput("ê")
	if len(draft) != draftLimit || editor.anchor == editor.head {
		t.Fatal("rejected paste changed selection")
	}
	appendInput("b")
	if len(draft) != draftLimit || !strings.HasSuffix(draft, "b") {
		t.Fatal("paste at limit")
	}
	keyDown('a', true)
	appendInput("a\r\nb\rc")
	if draft != "a\nb\nc" {
		t.Fatalf("clipboard line endings: %q", draft)
	}
	for range 100 {
		appendInput("x")
	}
	if len(editor.undo) != 32 {
		t.Fatal("unbounded undo")
	}
}

func TestDraftClipboardAndMenu(t *testing.T) {
	setupDraft(t)
	set, get, free := api.SetClipboardText, api.GetClipboardText, api.Free
	t.Cleanup(func() { api.SetClipboardText, api.GetClipboardText, api.Free = set, get, free })
	var buf []byte
	api.SetClipboardText = func(s string) int32 { buf = append([]byte(s), 0); return 0 }
	api.GetClipboardText = func() *byte { return &buf[0] }
	api.Free = func(*byte) {}
	appendInput("Xin chào Việt Nam")
	keyWithMods(keyLeft, true, true)
	keyDown('c', true)
	if string(buf) != "Nam\x00" || draft != "Xin chào Việt Nam" {
		t.Fatal("copy")
	}
	keyDown('x', true)
	if draft != "Xin chào Việt " {
		t.Fatal("cut")
	}
	keyDown('v', true)
	if draft != "Xin chào Việt Nam" {
		t.Fatal("paste")
	}
	keyDown('a', true)
	api.SetClipboardText = func(string) int32 { return -1 }
	keyDown('x', true)
	if draft != "Xin chào Việt Nam" {
		t.Fatal("cut lost text after clipboard error")
	}
	draftMenu(draftX()+40, H-30)
	if len(menuItems) != 4 || menuItems[1].label != "Sao chép" {
		t.Fatal("context menu")
	}
	closeMenu()
	appendInput("dòng 1")
	keyWithMods(13, false, true)
	appendInput("dòng 2")
	keyDown(keyHome, false)
	keyDown(keyUpArrow, false)
	if editor.head != 0 {
		t.Fatal("up arrow")
	}
	keyDown(keyEnd, false)
	keyDown(keyDownArrow, false)
	if editor.head != editor.end() || draft != "dòng 1\ndòng 2" {
		t.Fatal("multiline navigation")
	}
}

func TestDraftMouseAndWrapping(t *testing.T) {
	setupDraft(t)
	appendInput("Hẹn nhau lúc 8 giờ")
	x := draftX() + width("Hẹn ", 15, 0)
	click(x, H-31, false)
	appendInput("gặp ")
	if draft != "Hẹn gặp nhau lúc 8 giờ" {
		t.Fatal("pointer insertion", draft)
	}
	click(x+3, H-31, true)
	if editor.part(editor.span()) != "gặp" {
		t.Fatal("double click selected", editor.part(editor.span()))
	}
	editor.mouse(draftX(), H-31, false, false)
	editor.mouse(x, H-31, true, false)
	if editor.part(editor.span()) != "Hẹn " {
		t.Fatal("drag selection")
	}
	keyDown('a', true)
	appendInput(strings.Repeat("📚 Đọc sách 👨‍👧 ", 75) + "\n\n")
	for _, w := range []int{1352, 880, 1000} {
		W = w
		row := editor.layout()
		vis := editor.visibleLines()
		if row != len(editor.lines)-1 || editor.first != max(0, row-vis+1) {
			t.Fatalf("caret hidden at end: row=%d first=%d vis=%d lines=%d", row, editor.first, vis, len(editor.lines))
		}
		for _, l := range editor.lines {
			if !utf8.ValidString(editor.part(l.start, l.end)) || editor.pixels(l.start, l.end) > editor.lineWidth {
				t.Fatal("wrong visual wrap")
			}
		}
		keyDown(keyHome, true)
		keyDown(keyEnd, false)
		if editor.layout() != 0 || editor.head != editor.lines[0].end {
			t.Fatal("end of wrapped line")
		}
		keyDown(keyEnd, true)
	}
}

func TestDraftThreadIsolationSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	testSampleSocial(t)
	setupDraft(t)
	initSDL(true)
	defer shutdown()
	appendInput("Nháp riêng 🏡")
	keyDown('a', true)
	scene()
	openContext(draftX()+44, H-30)
	if len(menuItems) != 4 {
		t.Fatal("draft menu")
	}
	scene()
	closeMenu()
	choose(0)
	focus = "draft"
	keyDown('z', true)
	if draft != "" {
		t.Fatal("undo leaked text to another conversation")
	}
	appendInput("Nháp riêng 🏡")
	keyDown(13, false)
	keyDown('z', true)
	if draft != "" {
		t.Fatal("undo restored a sent message")
	}
	choose(3)
	focus = "draft"
	if draft != "Nháp riêng 🏡" || currentDraft().head != editor.end() {
		t.Fatal("restore draft")
	}
	appendInput("\nDòng 2\nDòng 3")
	for _, style := range []palette{day, night} {
		theme = style
		keyWithMods(keyHome, true, true)
		scene()
		keyDown(keyEnd, true)
		currentDraft().setComposition("tiếng", 0, 5)
		scene()
		currentDraft().cancelComposition()
		scene()
	}
}

func TestComposerUnicodeCombiningEmojiAndGraphemes(t *testing.T) {
	setupDraft(t)
	e := currentDraft()
	// Mix precomposed Vietnamese, decomposed NFD combining marks, flags, skin-tone, ZWJ family, and variation selector.
	clusters := []string{"Đ", "a\u0306\u0301", "o\u031b\u0301", "e\u0302\u0323", " ", "🇻🇳", "👍🏽", "👩‍👩‍👧‍👦", "👨‍💻", "❤️", " ", "Việt"}
	src := strings.Join(clusters, "")
	e.insert(src)
	if !utf8.ValidString(draft) || e.end() != len(clusters)-1+len([]rune("Việt")) {
		t.Fatalf("unexpected grapheme count %d for %q", e.end(), draft)
	}
	// Invalid UTF-8 and NUL bytes must be rejected without mutating text, selection, or undo stack.
	beforeUndo := len(e.undo)
	e.anchor, e.head = 1, 3
	e.insert(string([]byte{0xff, 0xfe}))
	e.insert("abc\x00def")
	if draft != src || e.anchor != 1 || e.head != 3 || len(e.undo) != beforeUndo {
		t.Fatalf("invalid input mutated editor state: text=%q span=(%d,%d) undo=%d", draft, e.anchor, e.head, len(e.undo))
	}
	// Ctrl+Left / Ctrl+Right word jump and Ctrl+Backspace must respect grapheme boundaries.
	e.move(e.end(), false)
	e.key(keyLeft, true, true)
	if got := e.part(e.span()); got != "Việt" {
		t.Fatalf("word select got %q", got)
	}
	e.key(8, false, false) // delete "Việt"
	if !utf8.ValidString(draft) || strings.HasSuffix(draft, "Việt") {
		t.Fatalf("delete word corrupted draft: %q", draft)
	}
	// Backspace through every remaining cluster one by one — never split combining marks or ZWJ sequences.
	for e.end() > 0 {
		prevEnd := e.end()
		e.key(8, false, false)
		if !utf8.ValidString(draft) || e.end() != prevEnd-1 {
			t.Fatalf("backspace split cluster: prev=%d now=%d text=%q", prevEnd, e.end(), draft)
		}
	}
	// deleteLast helper must delete one full grapheme cluster at a time.
	s := "o\u031b\u0301👩‍👩‍👧‍👦👍🏽🇻🇳"
	wantSteps := []string{"o\u031b\u0301👩‍👩‍👧‍👦👍🏽", "o\u031b\u0301👩‍👩‍👧‍👦", "o\u031b\u0301", ""}
	for _, want := range wantSteps {
		deleteLast(&s)
		if s != want {
			t.Fatalf("deleteLast got %q want %q", s, want)
		}
	}
	deleteLast(&s) // empty no-op
	if s != "" {
		t.Fatal("deleteLast empty")
	}
	// Verify 32-step undo/redo snapshot immutability for styles & mentions.
	e.insert("💬 Xin chào ")
	e.toggleStyle("b")
	if !e.mention(personChoice{id: "99", name: "An"}) {
		t.Fatal("mention failed")
	}
	snapText := draft
	e.toggleStyle("c_db342e")
	e.key('z', true, false) // undo color
	if draft != snapText || len(e.mentions) != 1 || len(e.styles) != 1 || e.styles[0].Style != "b" {
		t.Fatalf("undo corrupted snapshot: text=%q styles=%+v mentions=%+v", draft, e.styles, e.mentions)
	}
	e.key('y', true, false) // redo color
	if len(e.styles) == 0 || !strings.Contains(e.styles[0].Style, "c_db342e") {
		t.Fatalf("redo lost color style: %+v", e.styles)
	}
}

func TestComposerIMECompositionLifecycle(t *testing.T) {
	setupDraft(t)
	e := currentDraft()
	e.insert("Xin chao")
	e.anchor, e.head = 4, 8 // select "chao"
	undoBefore := len(e.undo)
	// Start IME preedit (e.g. Windows Vietnamese Telex IME) without mutating committed draft or undo history.
	if !e.setComposition("c", 0, 1) || !e.composing() {
		t.Fatal("expected active composition")
	}
	if !e.setComposition("chà", 0, 3) || draft != "Xin chao" || len(e.undo) != undoBefore {
		t.Fatalf("preedit mutated draft or undo: draft=%q undo=%d", draft, len(e.undo))
	}
	// Reject invalid UTF-8 / NUL preedit cleanly.
	if e.setComposition("bad\x00", 0, 1) || e.setComposition(string([]byte{0xff}), 0, 1) {
		t.Fatal("accepted invalid preedit")
	}
	if e.preedit != "chà" {
		t.Fatalf("invalid preedit overwrote valid composition: %q", e.preedit)
	}
	// Escape cancels composition without altering text or selection.
	if !e.key(27, false, false) || e.composing() || draft != "Xin chao" || e.anchor != 4 || e.head != 8 {
		t.Fatalf("Esc did not cleanly cancel composition: composing=%v draft=%q span=(%d,%d)", e.composing(), draft, e.anchor, e.head)
	}
	// Start composition again and commit — replaces selection in ONE atomic undo step.
	e.setComposition("chào", 0, 4)
	r := e.caretRect()
	if r.W <= 0 || r.H <= 0 || r.X < int32(draftX()) {
		t.Fatalf("invalid IME caretRect: %+v", r)
	}
	e.commitComposition("chào")
	if e.composing() || draft != "Xin chào" || len(e.undo) != undoBefore+1 {
		t.Fatalf("commit failed: composing=%v draft=%q undo=%d", e.composing(), draft, len(e.undo))
	}
	e.key('z', true, false)
	if draft != "Xin chao" {
		t.Fatalf("atomic undo after IME commit failed: %q", draft)
	}
	// Unikey/EVKey pattern: bold base letter 'o' followed by separate combining marks '\u031b' and '\u0301'.
	e.key('a', true, false)
	e.insert("o")
	e.toggleStyle("b")
	e.insert("\u031b")
	e.insert("\u0301")
	if draft != "o\u031b\u0301" || e.end() != 1 || len(e.styles) != 1 || e.styles[0] != (model.StyleSpan{Start: 0, Len: 3, Style: "b"}) {
		t.Fatalf("combining mark split style span: text=%q end=%d styles=%+v", draft, e.end(), e.styles)
	}
	// Skin-tone modifier merged onto styled emoji must expand style to cover all 4 UTF-16 code units.
	e.key('a', true, false)
	e.insert("👍")
	e.toggleStyle("i")
	e.insert("\U0001F3FD")
	if draft != "👍🏽" || e.end() != 1 || len(e.styles) != 1 || e.styles[0] != (model.StyleSpan{Start: 0, Len: 4, Style: "i"}) {
		t.Fatalf("skin-tone modifier split style span: text=%q end=%d styles=%+v", draft, e.end(), e.styles)
	}
}

func TestMentionUTF16OffsetsAndAll(t *testing.T) {
	setupDraft(t)
	e := currentDraft()
	// Prefix mixes surrogate-pair emoji (2), flag (4), ZWJ family (11), Vietnamese NFD (3), BMP emoji (1), newline (1).
	prefix := "💬🇻🇳👩‍👩‍👧‍👦 o\u031b\u0301✅\n@"
	e.insert(prefix)
	wantAllOff := units("💬🇻🇳👩‍👩‍👧‍👦 o\u031b\u0301✅\n")
	if wantAllOff != 2+4+11+1+3+1+1 {
		t.Fatalf("unexpected UTF-16 unit calculation: %d", wantAllOff)
	}
	if !e.mentionAll() {
		t.Fatal("mentionAll failed")
	}
	if len(e.mentions) != 1 {
		t.Fatalf("expected 1 mention, got %+v", e.mentions)
	}
	mAll := e.mentions[0]
	if mAll.UID != mentionAllID || mAll.Type != mentionTypeAll || mAll.Offset != wantAllOff || mAll.Length != 4 {
		t.Fatalf("wrong @All mention: %+v want off=%d len=4 uid=-1 type=1", mAll, wantAllOff)
	}
	// Add a second user mention with Vietnamese diacritics and surrogate-pair emoji in name.
	e.insert("họp với ")
	wantUserOff := units(draft)
	if !e.mention(personChoice{id: "90071992547409931234", name: "Tuấn 👍🏽"}) {
		t.Fatal("user mention failed")
	}
	if len(e.mentions) != 2 {
		t.Fatalf("expected 2 mentions, got %+v", e.mentions)
	}
	mUser := e.mentions[1]
	if mUser.UID != "90071992547409931234" || mUser.Type != mentionTypeUser || mUser.Offset != wantUserOff || mUser.Length != units("@Tuấn 👍🏽") {
		t.Fatalf("wrong user mention: %+v want off=%d len=%d", mUser, wantUserOff, units("@Tuấn 👍🏽"))
	}
	// Insert surrogate emoji + Vietnamese before both mentions: both offsets must shift by exact UTF-16 delta.
	e.move(0, false)
	ins := "🔥 Thông báo\n"
	e.insert(ins)
	delta := units(ins)
	if e.mentions[0].Offset != wantAllOff+delta || e.mentions[1].Offset != wantUserOff+delta {
		t.Fatalf("insert before mention drifted offsets: %+v delta=%d", e.mentions, delta)
	}
	// Delete prefix before mentions: offsets must shift back accurately.
	e.replace(0, 1, "") // delete "🔥" (2 UTF-16 code units)
	if e.mentions[0].Offset != wantAllOff+delta-2 || e.mentions[1].Offset != wantUserOff+delta-2 {
		t.Fatalf("delete before mention drifted offsets: %+v", e.mentions)
	}
	// Backspace at the end of the user mention must invalidate ONLY that mention, keeping @All intact.
	e.move(e.end()-1, false) // before trailing space, right at end of "@Tuấn 👍🏽"
	e.key(8, false, false)   // backspace deletes "👍🏽" inside mention
	if len(e.mentions) != 1 || e.mentions[0].UID != mentionAllID {
		t.Fatalf("backspace inside mention should drop only edited mention: %+v", e.mentions)
	}
	// Undo restores the user mention with exact offset & length.
	e.key('z', true, false)
	if len(e.mentions) != 2 || e.mentions[1].Offset != wantUserOff+delta-2 || e.mentions[1].Length != units("@Tuấn 👍🏽") {
		t.Fatalf("undo did not restore mention accurately: %+v", e.mentions)
	}
	// Appending a combining mark directly onto the end of a mention merges with its final char -> must drop mention cleanly.
	e2 := draftEditor{}
	e2.standalone = true
	e2.insert("")
	e2.mention(personChoice{id: "42", name: "An"})
	// Delete trailing space so caret is immediately after 'n' in "@An".
	e2.key(8, false, false)
	e2.insert("\u0301")
	if len(e2.mentions) != 0 {
		t.Fatalf("combining mark merged into mention end without invalidating mention: %+v", e2.mentions)
	}
	// Invalid UTF-8 in mention name must fail cleanly without appending a corrupt mention.
	if e2.mention(personChoice{id: "55", name: string([]byte{0xff})}) || len(e2.mentions) != 0 {
		t.Fatal("accepted invalid UTF-8 mention name")
	}
	// Verify mentionPicker in sample group opens inline .mention-popover with @All and inserts valid @All mention.
	testSampleSocial(t)
	gIdx := sampleGroup(t)
	draft, editor = "", draftEditor{}
	mentionPicker(gIdx)
	if sheet != nil || !mentionPop.open || len(mentionPop.items) < 2 || mentionPop.items[0].kind != mentionItemAll {
		t.Fatalf("mentionPicker missing inline @All row: sheet=%v open=%v items=%+v", sheet != nil, mentionPop.open, mentionPop.items)
	}
	if !commitMentionPopoverItem(0) || draft != "@All " || len(editor.mentions) != 1 || editor.mentions[0].UID != mentionAllID || editor.mentions[0].Type != mentionTypeAll {
		t.Fatalf("mentionPicker @All failed: draft=%q mentions=%+v", draft, editor.mentions)
	}
	// Verify GroupService.Mention wire route sends exact mentionInfo payload via mock transport.
	snap := zalo.SessionSnapshot{Version: 1, SelfID: "777", DecryptKey: "MDEyMzQ1Njc4OWFiY2RlZg==", ServiceDomains: map[string]string{"group": "https://mock.invalid"}}
	rawSnap, _ := json.Marshal(snap)
	path := filepath.Join(t.TempDir(), "mention-session.json")
	if err := os.WriteFile(path, rawSnap, 0600); err != nil {
		t.Fatal(err)
	}
	var hitPath string
	client, err := zalo.NewClient(zalo.Config{SessionFile: path, HTTPClient: &http.Client{Transport: fakeTransport(func(req *http.Request) (*http.Response, error) {
		hitPath = req.URL.Path
		if req.FormValue("params") == "" {
			t.Error("missing encrypted params")
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Request: req, Body: io.NopCloser(strings.NewReader(`{"error_code":0,"data":{"clientId":"101","msgId":"90071992547409931111"}}`))}, nil
	})}})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	op := operation{
		action:   "send",
		id:       "90071992547409932222",
		text:     "💬 @All @Tuấn",
		richText: richText{mentions: []model.Mention{{UID: mentionAllID, Offset: 3, Length: 4, Type: mentionTypeAll}, {UID: "55", Offset: 8, Length: 5, Type: mentionTypeUser}}},
	}
	msgID, err := perform(t.Context(), client, &op)
	if err != nil || hitPath != "/api/group/mention" || msgID != "90071992547409931111" {
		t.Fatalf("GroupService.Mention failed: path=%q id=%q err=%v", hitPath, msgID, err)
	}
}

func TestRichTextStylesColorsListsAndUrgency(t *testing.T) {
	setupDraft(t)
	e := currentDraft()
	e.insert("🔥 Dòng 1\nDòng 2")
	// Select "Dòng 1" (graphemes 2..8).
	e.anchor, e.head = 2, 8
	e.toggleStyle("b")
	e.toggleStyle("i")
	e.toggleStyle("u")
	e.toggleStyle("s")
	e.toggleStyle("c_db342e")
	if len(e.styles) != 1 {
		t.Fatalf("expected 1 combined span, got %+v", e.styles)
	}
	got := e.styles[0]
	if got.Start != units("🔥 ") || got.Len != units("Dòng 1") || got.Style != "b,i,u,s,c_db342e" {
		t.Fatalf("unexpected combined style span: %+v", got)
	}
	// Toggling bold off must preserve italic, underline, strikethrough, and color.
	e.toggleStyle("b")
	if len(e.styles) != 1 || e.styles[0].Style != "i,u,s,c_db342e" {
		t.Fatalf("toggle b clobbered other styles: %+v", e.styles)
	}
	// Apply unordered list (lst_1) across line 1 only (selection inside line 1 expands to full line 1).
	e.anchor, e.head = 4, 6
	e.toggleStyle("lst_1")
	if len(e.styles) != 2 || e.styles[0] != (model.StyleSpan{Start: 0, Len: 3, Style: "lst_1"}) || e.styles[1] != (model.StyleSpan{Start: 3, Len: 6, Style: "lst_1,i,u,s,c_db342e"}) {
		t.Fatalf("unexpected list spans: %+v", e.styles)
	}
	// Switch to ordered list (lst_2) on whole text (empty selection selects all lines excluding '\n').
	e.move(0, false)
	e.toggleStyle("lst_2")
	sm := e.styleMarks()
	if sm[0].list != 2 || sm[units("🔥 Dòng 1")].list != 0 || sm[units("🔥 Dòng 1\n")].list != 2 {
		t.Fatalf("ordered list should apply per line excluding newline: %+v", e.styles)
	}
	// Urgency + draft marks round-trip through encodeDraftMarks / decodeDraftMarks.
	e.urgency = model.UrgencyUrgent
	raw := encodeDraftMarks(e.richText)
	decoded := decodeDraftMarks(draft, raw)
	if decoded.urgency != model.UrgencyUrgent || len(decoded.styles) != len(e.styles) {
		t.Fatalf("draft marks round-trip lost styles/urgency: got=%+v want=%+v", decoded, e.richText)
	}
	for i := range e.styles {
		if decoded.styles[i] != e.styles[i] {
			t.Fatalf("style[%d] mismatch: got=%+v want=%+v", i, decoded.styles[i], e.styles[i])
		}
	}
	// Reject malformed styles, split surrogate pairs, and split Vietnamese combining marks.
	if x := decodeDraftMarks("abc", encodeDraftMarks(richText{styles: []model.StyleSpan{{Start: 0, Len: 1, Style: "bad_token"}}})); len(x.styles) != 0 {
		t.Fatalf("accepted malformed style token: %+v", x)
	}
	if x := decodeDraftMarks("o\u031b\u0301", encodeDraftMarks(richText{styles: []model.StyleSpan{{Start: 0, Len: 1, Style: "b"}}})); len(x.styles) != 0 {
		t.Fatalf("accepted style splitting combining mark: %+v", x)
	}
	// Coalesce adjacent identical style spans after deleting unstyled text between them.
	e2 := draftEditor{standalone: true}
	e2.insert("aa bb cc")
	e2.anchor, e2.head = 0, 2
	e2.toggleStyle("b")
	e2.anchor, e2.head = 6, 8
	e2.toggleStyle("b")
	if len(e2.styles) != 2 {
		t.Fatalf("expected 2 spans before delete, got %+v", e2.styles)
	}
	e2.replace(2, 6, "")
	if e2.text != "aacc" || len(e2.styles) != 1 || e2.styles[0] != (model.StyleSpan{Start: 0, Len: 4, Style: "b"}) {
		t.Fatalf("adjacent identical styles did not coalesce: text=%q styles=%+v", e2.text, e2.styles)
	}
	// Overlapping / out-of-order style spans must measure identically in pixels() to combined bold+italic.
	e3 := draftEditor{standalone: true, editState: editState{
		text: "Hello",
		richText: richText{styles: []model.StyleSpan{
			{Start: 0, Len: 5, Style: "i"},
			{Start: 0, Len: 5, Style: "b"},
		}},
	}}
	e3.index()
	if gotW, wantW := e3.pixels(0, 5), width("Hello", 15, 8); gotW != wantW {
		t.Fatalf("overlapping styles pixel width mismatch: got=%d want=%d", gotW, wantW)
	}
	// formatMenu now toggles inline --rtf-mode (zero blocking deskSheet modal).
	formatMenu()
	if sheet != nil || !currentDraft().rtfMode {
		t.Fatalf("formatMenu did not toggle inline RTF mode cleanly: sheet=%v rtfMode=%v", sheet != nil, currentDraft().rtfMode)
	}
	currentDraft().exitRTFMode()
}

func TestComposerTypingContract(t *testing.T) {
	var tc typingController
	t0 := time.Unix(1700000000, 0)

	// 1. Default-off (opt-in required): must never emit when Enabled == false.
	if req, ok := tc.onInput(t0, typingContext{Enabled: false, Direct: true, ThreadID: "u12345", Text: "Xin chào"}); ok || req.Route != typingRouteNone {
		t.Fatalf("typing emitted while opt-in disabled: %+v", req)
	}

	// 2. 1-1 direct thread routes to MessageService.Typing (strips 'u' prefix) and debounces for 4s.
	req, ok := tc.onInput(t0, typingContext{Enabled: true, Direct: true, ThreadID: "u12345", Text: "X"})
	if !ok || req.Route != typingRouteDirect || req.TargetID != "12345" || !tc.isActive("u12345") {
		t.Fatalf("1-1 typing routing failed: req=%+v ok=%v active=%v", req, ok, tc.isActive("u12345"))
	}
	if _, ok = tc.onInput(t0.Add(2*time.Second), typingContext{Enabled: true, Direct: true, ThreadID: "u12345", Text: "Xin"}); ok {
		t.Fatal("1-1 typing did not debounce within 4s window")
	}

	// 3. Per-thread debounce across switch: group "g98765" fires immediately, switching back to "u12345" at +3s still debounces!
	tc.stopForSwitch()
	if tc.isActive("u12345") {
		t.Fatal("stopForSwitch did not clear active typing")
	}
	req, ok = tc.onInput(t0.Add(1*time.Second), typingContext{Enabled: true, Direct: false, ThreadID: "g98765", Text: "Alo"})
	if !ok || req.Route != typingRouteGroup || req.TargetID != "98765" || !tc.isActive("g98765") {
		t.Fatalf("group typing routing failed: req=%+v ok=%v", req, ok)
	}
	tc.stopForSwitch()
	if _, ok = tc.onInput(t0.Add(3*time.Second), typingContext{Enabled: true, Direct: true, ThreadID: "u12345", Text: "Xin chào"}); ok {
		t.Fatal("per-thread debounce lost after switching threads")
	}
	if req, ok = tc.onInput(t0.Add(4*time.Second), typingContext{Enabled: true, Direct: true, ThreadID: "u12345", Text: "Xin chào!"}); !ok || req.Route != typingRouteDirect {
		t.Fatalf("debounce did not expire after 4s: req=%+v ok=%v", req, ok)
	}

	// 4. Stop-on-clear (empty / whitespace-only text).
	tc.stopForClear()
	if tc.isActive("u12345") {
		t.Fatal("stopForClear left typing active")
	}
	if _, ok = tc.onInput(t0.Add(10*time.Second), typingContext{Enabled: true, Direct: true, ThreadID: "u12345", Text: "   \n"}); ok || tc.isActive("u12345") {
		t.Fatal("whitespace-only text emitted typing")
	}

	// 5. Stop-on-send resets active state and allows immediate fresh ping on next new message.
	tc.onInput(t0.Add(10*time.Second), typingContext{Enabled: true, Direct: true, ThreadID: "u12345", Text: "Tin 1"})
	tc.stopForSend("u12345")
	if tc.isActive("u12345") {
		t.Fatal("stopForSend left typing active")
	}
	if req, ok = tc.onInput(t0.Add(11*time.Second), typingContext{Enabled: true, Direct: true, ThreadID: "u12345", Text: "Tin 2"}); !ok || req.TargetID != "12345" {
		t.Fatalf("new message after send did not emit fresh typing: req=%+v ok=%v", req, ok)
	}

	// 6. Stop-on-lock, hidden/blocked chat, left group, offline must all suppress typing.
	tc.stopForLock()
	if tc.isActive("u12345") {
		t.Fatal("stopForLock left typing active")
	}
	for name, ctx := range map[string]typingContext{
		"locked":  {Enabled: true, Locked: true, Direct: true, ThreadID: "u12345", Text: "hi"},
		"blocked": {Enabled: true, Blocked: true, Direct: true, ThreadID: "u12345", Text: "hi"},
		"left":    {Enabled: true, Left: true, Direct: false, ThreadID: "98765", Text: "hi"},
		"offline": {Enabled: true, Offline: true, Direct: false, ThreadID: "98765", Text: "hi"},
	} {
		if _, ok := tc.onInput(t0.Add(20*time.Second), ctx); ok || tc.isActive(ctx.ThreadID) {
			t.Fatalf("typing emitted under %s state", name)
		}
	}
}
