package desktop

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func mentionSample(t *testing.T) int {
	t.Helper()
	resetComposerP6BState(t)
	testSampleSocial(t)
	idx := sampleGroup(t)
	choose(idx)
	focus = "draft"
	old, prev := settingsUI.prefs.MentionSuggest, mentionPop
	mentionPop = mentionPopoverState{hoverIdx: -1}
	settingsUI.prefs.MentionSuggest = true
	t.Cleanup(func() { closeInlineMentionPopover(); settingsUI.prefs.MentionSuggest = old; mentionPop = prev })
	return idx
}

func (d *mentionDirectoryCache) update(gid, self model.ID, raw json.RawMessage) {
	var g model.GroupInfo
	if json.Unmarshal(raw, &g) != nil {
		panic("invalid fixture")
	}
	g.Raw = raw
	d.replace(gid, decodeDirectoryMentions(g, self))
}

func TestComposerMentionPCWordMatching(t *testing.T) {
	for _, tt := range []struct {
		name, query string
		want        bool
	}{
		{"Tuấn Vũ", "vu tua", true},
		{"Tuấn Vũ", "tuan tu", false},
		{"Minh Anh", "inh", false},
		{"Đặng Thị Tuyết", "tuy   dan", true},
		{"Nguyễn Thị Minh", "minh Thi Nguyen", true},
		{"All", "bao cho ca nhom", false},
	} {
		if got := matchMentionWords(tt.name, tt.query, false); got != tt.want {
			t.Errorf("%s / %s = %v", tt.name, tt.query, got)
		}
	}
	for _, tc := range []struct {
		text string
		ok   bool
	}{
		{"foo@bar", false}, {"@ minh", false}, {"ngay\t@chi", false}, {"🧑‍💻\n@Mi  An", true}, {"@" + strings.Repeat("a", 44), true},
	} {
		e := draftEditor{standalone: true}
		e.insert(tc.text)
		if _, _, ok := e.findMentionTokenAt(e.head); ok != tc.ok {
			t.Errorf("%s trigger %v", tc.text, ok)
		}
	}
}

func TestComposerMentionTypedAtIndependentOfAutoAndNavigation(t *testing.T) {
	mentionSample(t)
	settingsUI.prefs.MentionSuggest = false
	appendInput("@")
	if !mentionPop.open || len(mentionPop.items) < 2 || mentionPop.items[0].kind != mentionItemAll {
		t.Fatal("explicit @ disabled with name suggestions")
	}
	mentionPop.bounds = shellRect{32, 40, 300, 108}
	keyWithMods(keyUpArrow, false, false)
	if mentionPop.selected != len(mentionPop.items)-1 || mentionPop.scroll != len(mentionPop.items)-2 {
		t.Fatalf("wrap up selected=%d scroll=%d", mentionPop.selected, mentionPop.scroll)
	}
	keyWithMods(keyDownArrow, false, false)
	if mentionPop.selected != 0 || mentionPop.scroll != 0 {
		t.Fatal("first row off screen after wrap")
	}
	x, y := 36, 40+6+pcMentionItemH+2
	composerInlinePopoverHover(x, y)
	if mentionPop.selected != 1 || mentionHitAt(x, 147) != -1 {
		t.Fatal("hover or bottom padding used the wrong row")
	}
	want := mentionPop.items[1].person.id
	composerInlinePopoverClick(x, y)
	if len(editor.mentions) != 1 || editor.mentions[0].UID != want {
		t.Fatal("clicked the wrong member")
	}
	currentDraft().key('z', true, false)
	if draft != "@" || len(editor.mentions) != 0 {
		t.Fatal("undo did not restore the original token")
	}
	appendInput(" ")
	if mentionPop.open {
		t.Fatal("leading whitespace must close mention suggestions")
	}
}

func TestComposerImplicitMentionDebounceIMEAndOffsets(t *testing.T) {
	mentionSample(t)
	member := ""
	for _, p := range local.roster(selected) {
		if p.id == "self" {
			continue
		}
		words := strings.Fields(p.name)
		if len(words) > 0 && units(words[0]) >= 3 && units(words[0]) <= 7 {
			member = words[0]
			break
		}
	}
	if member == "" {
		t.Fatal("fixture needs a known name")
	}
	prefix := "👍🏽 Xin chào "
	appendInput(prefix + member)
	due := mentionPop.next.due
	if due.IsZero() || pollImplicitMention(due.Add(-time.Millisecond)) || mentionPop.open {
		t.Fatal("implicit suggestion did not wait")
	}
	if !pollImplicitMention(due) || !mentionPop.implicit || !mentionPop.open {
		t.Fatalf("no automatic match for %q", member)
	}
	if !editor.setComposition("đ", 0, 1) || mentionPop.open || pollImplicitMention(due.Add(time.Second)) {
		t.Fatal("stale popup accepted IME preedit")
	}
	editor.cancelComposition()
	editor.move(editor.end(), false)
	if !pollImplicitMention(mentionPop.next.due) {
		t.Fatal("known name did not reopen")
	}
	it := mentionPop.items[0]
	keyWithMods(9, false, false)
	if draft != prefix+"@"+it.person.name+" " || len(editor.mentions) != 1 || editor.mentions[0].Offset != units(prefix) || editor.mentions[0].UID != it.person.id {
		t.Fatalf("implicit selection duplicated text or damaged UTF-16 offsets: %q %+v", draft, editor.mentions)
	}
	editor.key('z', true, false)
	if draft != prefix+member || len(editor.mentions) != 0 {
		t.Fatal("implicit mention undo lost the typed word")
	}
	settingsUI.prefs.MentionSuggest = false
	if pollImplicitMention(time.Now().Add(time.Hour)) || mentionPop.open {
		t.Fatal("delayed popup ignored disabled suggestion preference")
	}
	settingsUI.prefs.MentionSuggest = true
	editor.move(editor.end(), false)
	old := selected
	selected = -1
	if pollImplicitMention(time.Now().Add(time.Hour)) || mentionPop.open {
		t.Fatal("delayed popup crossed conversations")
	}
	selected = old
	for _, s := range []string{"hẹn mai", "abc@example.net", "https://abc.org/Anh", "Hi", "x MinhAnhVu", "a 👍🏽", "/gif"} {
		e := draftEditor{standalone: true}
		e.insert(s)
		if _, _, ok := e.nameAtCaret(); ok {
			t.Errorf("triggered on %q", s)
		}
	}
}

func TestComposerMentionVisibilityLimitsAndLocalCache(t *testing.T) {
	cfg := (*zalo.Client)(nil).ChatDisplayConfig()
	if !canMentionEveryone(cfg, false, false, false, 100) || canMentionEveryone(cfg, false, false, false, 101) || canMentionEveryone(cfg, false, true, false, 3) || !canMentionEveryone(cfg, true, true, true, 500) {
		t.Fatal("unexpected @All visibility or community policy")
	}
	cfg.CommunityEnabled = false
	cfg.MaxMemberMentionAll = 7
	if !canMentionEveryone(cfg, false, false, false, 7) || canMentionEveryone(cfg, false, false, false, 8) {
		t.Fatal("custom @All limit ignored")
	}
	cfg.MaxMemberMentionAll = 0
	if canMentionEveryone(cfg, true, false, false, 2) {
		t.Fatal("explicit zero must hide @All for an admin")
	}
	var d mentionDirectoryCache
	d.update("1", "51", json.RawMessage(`{"creatorId":"60","adminIds":["55"],"setting":{"lockViewMember":1},"topMember":[{"id":"51","dName":"Self"},{"id":"60","dName":"Owner"},{"id":"55","dName":"Deputy"},{"id":"55","dName":"Deputy"},{"id":"70","dName":"Hidden"}]}`))
	v := d.lookup("1")
	if !v.locked || v.admin || len(v.people) != 2 || v.people[0].id != "60" || v.people[1].id != "55" {
		t.Fatalf("privacy leak in mention cache: %+v", v)
	}
	d.update("1", "51", json.RawMessage(`{"topMember":[]}`))
	if d.size != 0 || len(d.lookup("1").people) > 0 {
		t.Fatal("old members retained after removal")
	}
}

func TestComposerQuickEmojiPCDialogAndPersistence(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	idx := mentionSample(t)
	initSDL(true)
	defer shutdown()
	tid := activeComposerThreadID()
	var got []string
	for _, opt := range quickEmojiPresets {
		got = append(got, opt.code)
	}
	if !slices.Equal(got, []string{"/-strong", ":>", ":o", ":-((", "/-heart", ":-h"}) {
		t.Fatal(got)
	}
	open := func() {
		openQuickEmojiSettingPopover(shellRect{})
		scene()
		api.RenderPresent(renderer)
		if !quickEmojiSettingOpen() || quickEmojiPop.bounds.W != 540 || len(quickEmojiPop.hits) != 6 || quickEmojiPop.hits[0].Y != quickEmojiPop.hits[5].Y {
			t.Fatal("missing six choices in the PC modal")
		}
	}
	press := func(r shellRect) { click(r.cx(), r.cy(), false) }
	open()
	press(quickEmojiPop.hits[5])
	if dst := os.Getenv("COMPOSER_SNAP_DIR"); dst != "" {
		scene()
		snap(filepath.Join(dst, "composer-quick-emoji.png"))
	}
	appendInput("must not send")
	keyWithMods(13, false, false)
	if draft != "" || quickEmojiForSelected() != "/-strong" || quickEmojiPop.current != ":-h" || !quickEmojiSettingOpen() {
		t.Fatal("pending selection was applied before Update, or input escaped the modal")
	}
	press(quickEmojiPop.cancelR)
	if quickEmojiSettingOpen() || quickEmojiForSelected() != "/-strong" || focus != "draft" {
		t.Fatal("cancel modified quick emoji or focus")
	}
	open()
	press(quickEmojiPop.hits[4])
	press(quickEmojiPop.updateR)
	if quickEmojiSettingOpen() || quickEmojiForThread(tid) != "/-heart" {
		t.Fatal("update did not commit")
	}
	groups.personal = nil
	if quickEmojiForThread(tid) != "/-heart" || quickEmojiForThread("other") != "/-strong" {
		t.Fatal("quick emoji not scoped or lost on reopen")
	}
	open()
	press(quickEmojiPop.hits[1])
	selected = -1
	press(quickEmojiPop.updateR)
	selected = idx
	if quickEmojiForThread(tid) != "/-heart" {
		t.Fatal("selection crossed conversations")
	}
	open()
	press(quickEmojiPop.hits[0])
	press(quickEmojiPop.updateR)
	groups.personal = nil
	if quickEmojiForThread(tid) != "/-strong" {
		t.Fatal("default not restored")
	}
}

func TestComposerFormattingShortcutNeverStylesAnUnselectedPlainDraft(t *testing.T) {
	mentionSample(t)
	appendInput("👍🏽 Xin chào")
	for _, key := range []int{'i', 'b', 'u'} {
		keyWithMods(key, true, false)
		if len(editor.styles) != 0 || editor.hasPendingStyle || editor.rtfMode || focus != "draft" {
			t.Fatalf("Ctrl+%c formatted an unselected draft", key)
		}
	}
	editor.anchor = 2
	editor.head = 5
	keyWithMods('b', true, false)
	if !editor.rtfMode || len(editor.styles) != 1 || editor.styles[0].Start != units("👍🏽 ") || editor.styles[0].Len != 3 || editor.styles[0].Style != "b" {
		t.Fatalf("Ctrl+B missed its exact UTF16 selection: %+v", editor.styles)
	}
	editor.move(editor.end(), false)
	keyWithMods('u', true, false)
	if !editor.hasPendingStyle || len(editor.styles) != 1 {
		t.Fatal("RTF shortcut changed previous text instead of the pending style")
	}
}

func TestComposerImplicitMentionCachedNameNeedsNoRequest(t *testing.T) {
	resetComposerP6BState(t)
	testSocialState(t)
	s := inbox.NewPrivate()
	t.Cleanup(func() { _ = s.Close() })
	s.Describe("335577", "Fixture", 4)
	installGroups(s, 1)
	selected, focus = 0, "draft"
	tid := groups.rows[0].ID
	oldAuto, oldPop := settingsUI.prefs.MentionSuggest, mentionPop
	t.Cleanup(func() { closeInlineMentionPopover(); settingsUI.prefs.MentionSuggest = oldAuto; mentionPop = oldPop })
	settingsUI.prefs.MentionSuggest = true
	mentionPop = mentionPopoverState{hoverIdx: -1}
	n := &network{hidden: knownHiddenState()}
	var calls atomic.Int32
	n.c = newSyncP2Client(t, "51", "999", func(req *http.Request) (*http.Response, error) {
		calls.Add(1)
		return syncP2JSONResp(req, 200, "{}"), nil
	})
	online = n
	n.mentionDirectory.update(tid, "51", json.RawMessage(`{"creatorId":"50","topMember":[{"id":"51","dName":"Self"},{"id":"123","dName":"Minh Anh"}]}`))
	if v := n.mentionDirectory.lookup(tid); len(v.people) != 1 {
		t.Fatalf("fixture did not load: %+v", v)
	}
	appendInput("Xin Minh")
	if mentionPop.next.due.IsZero() {
		t.Fatalf("name not scheduled, draft=%q focus=%q tid=%q reason=%q", draft, focus, tid, composerLockReason())
	}
	if !pollImplicitMention(mentionPop.next.due) || len(mentionPop.items) != 1 || mentionPop.items[0].person.id != "123" || mentionPop.loadingThread != "" || calls.Load() != 0 {
		t.Fatalf("known name needs no web call, open=%v items=%+v loading=%q calls=%d", mentionPop.open, mentionPop.items, mentionPop.loadingThread, calls.Load())
	}
	keyWithMods(27, false, false)
	if draft != "Xin Minh" || len(editor.mentions) != 0 {
		t.Fatal("Escape changed the uncommitted name")
	}
}
