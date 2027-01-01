package desktop

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// Drive the production event handler through SDL's queue and use only
// hitboxes from rendered frames, with no account or network.
func TestSearchInteractionSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	resetUITestState(t)
	testSocialState(t)
	oldFind, oldInfoRestore, oldTimeline := findText, wasInfoOpenBeforeSearch, timelineState
	defer func() {
		findText, wasInfoOpenBeforeSearch, timelineState = oldFind, oldInfoRestore, oldTimeline
		resetInChatSearchState()
	}()
	W, H = 980, 680
	initSDL(true)
	defer shutdown()
	focusMainSDLFixture(t)
	s := inbox.NewPrivate()
	defer s.Close()
	const count = 24
	for i := 0; i < count; i++ {
		s.Describe(model.ID(fmt.Sprint(100+i)), fmt.Sprintf("Kiểm thử %02d", i), 3)
	}
	installGroups(s, count)
	api.StartTextInput()
	defer api.StopTextInput()
	var mx, my int
	send := func(e [64]byte) {
		t.Helper()
		var v [64]byte
		for api.PollEvent(&v) != 0 {
		}
		if api.PushEvent(&e) != 1 {
			t.Fatalf("SDL_PushEvent: %s", api.GetError())
		}
		for api.PollEvent(&v) != 0 {
			if binary.LittleEndian.Uint32(v[:]) != binary.LittleEndian.Uint32(e[:]) {
				continue
			}
			dirty := false
			if keep, _ := handleLoopEvent(&v, &mx, &my, &dirty); !keep {
				t.Fatal("unexpected quit")
			}
			scene()
			api.RenderPresent(renderer)
			return
		}
		t.Fatalf("event not delivered: %x", e[:4])
	}
	key := func(code int) { send(makeSDLKeyDownEvent(code, false)) }
	preview := func(name string) {
		if folder := os.Getenv("ZALO_SYNC_PREVIEW_DIR"); folder != "" {
			scene()
			r4SavePNG(t, filepath.Join(folder, name+".png"), r4CaptureRect(t, rr(0, 0, W, H)))
			api.RenderPresent(renderer)
		}
	}
	hit := func(id string) shellRect {
		t.Helper()
		for _, h := range globalSearch.hits {
			if h.key == id {
				return h.rect
			}
		}
		t.Fatalf("missing %s, active=%t focus=%q query=%q tab=%d contacts=%d scroll=%d", id, globalSearch.active, focus, query, globalSearch.tab, len(globalSearch.contacts), globalSearch.scrollOff)
		return shellRect{}
	}
	tap := func(id string) {
		t.Helper()
		r := hit(id)
		send(makeSDLMouseDownEvent(1, logicalToWindowPx(r.cx()), logicalToWindowPx(r.cy())))
	}
	wheel := func(dy int) {
		var e [64]byte
		binary.LittleEndian.PutUint32(e[:], 0x403)
		binary.LittleEndian.PutUint32(e[20:], uint32(dy))
		send(e)
	}
	openTab := func(id string) {
		t.Helper()
		if globalSearch.active {
			key(27)
		}
		send(makeSDLKeyDownEvent('k', true))
		send(makeSDLTextInputEvent("kiem thu"))
		tap(id)
		if len(globalSearch.contacts) != count {
			t.Fatalf("contacts=%d, want %d", len(globalSearch.contacts), count)
		}
	}
	{ // filters remain clickable after wheel
		openTab("stab:1")
		r := hit("scontact:1")
		mx, my = r.cx(), r.cy()
		wheel(-1)
		if globalSearch.scrollOff != 40 {
			t.Fatalf("first wheel=%d", globalSearch.scrollOff)
		}
		before := selected
		tap("cchip:2")
		if !globalSearch.active || globalSearch.contactFilter != 2 || selected != before {
			t.Errorf("filter click activated a result: active=%v filter=%d chat=%d", globalSearch.active, globalSearch.contactFilter, selected)
		}
		preview("search-group-filter")
	}
	{ // keyboard follows variable-height results
		openTab("stab:1")
		key(keyEnd)
		if globalSearch.scrollOff != globalSearch.totalH-globalSearch.viewH {
			t.Errorf("End selects %d but offset=%d, want %d", globalSearch.selIdx, globalSearch.scrollOff, globalSearch.totalH-globalSearch.viewH)
		}
		preview("search-end")
		key(keyHome)
		if globalSearch.scrollOff != 0 || globalSearch.selIdx != 0 {
			t.Fatal("Home did not reset search")
		}
		for i := 0; i < 12; i++ {
			key(keyDownArrow)
		}
		if globalSearch.scrollOff == 0 {
			t.Errorf("arrow keys left selection off screen")
		} else {
			r := hit("scontact:12")
			if r.H != pcSearchRowH || r.Y+r.H > H {
				t.Fatalf("selected row clipped: %+v", r)
			}
		}
		slot := globalSearch.contacts[12].slot
		key(13)
		if selected != slot || globalSearch.active || query != "" {
			t.Fatalf("Enter: selected=%d want=%d search=%v query=%q", selected, slot, globalSearch.active, query)
		}
	}
	{ // empty files tab must not open hidden contacts
		openTab("stab:3")
		if globalSearch.tab != searchTabFiles || len(globalSearch.navigable) != 0 {
			t.Fatal("expected empty files tab")
		}
		before := selected
		key(13)
		if !globalSearch.active || selected != before {
			t.Errorf("Enter activated an invisible result: active=%v selected=%d", globalSearch.active, selected)
		}
	}
	{ // wheel delta is bounded
		openTab("stab:1")
		r := hit("scontact:1")
		mx, my = r.cx(), r.cy()
		wheel(-120)
		if globalSearch.scrollOff != 120 {
			t.Errorf("one large wheel packet moved %d pixels, expected 120", globalSearch.scrollOff)
		}
		key(27)
		if globalSearch.active || query != "" || focus == "search" {
			t.Fatal("search retained focus after Escape")
		}
	}
	{ // Switch search fields while the sidebar contains hits.
		infoOpen = true
		openTab("stab:1")
		send(makeP6CSDLKeyDownEvent('f', true, true, false))
		if globalSearch.active || !searchInChat || focus != "find" || query != "" {
			t.Errorf("Ctrl+Shift+F left competing fields: global=%v inChat=%v focus=%q query=%q", globalSearch.active, searchInChat, focus, query)
			closeGlobalSearch()
		}
		key(27)
		if searchInChat || !infoOpen || wasInfoOpenBeforeSearch {
			t.Errorf("Escape failed to restore previous info panel: find=%v info=%v restore=%v", searchInChat, infoOpen, wasInfoOpenBeforeSearch)
		}
	}
	{ // Enter while composing text belongs to the input method.
		openTab("stab:1")
		send(makeDirtySDLTextEvent(0x302, "ử", 0, 1))
		if searchPreedit == "" {
			t.Fatal("expected SDL_TEXTEDITING to populate search preedit")
		}
		key(13)
		if !globalSearch.active || focus != "search" {
			t.Errorf("Enter during composition opened a conversation")
		}
		send(makeSDLTextInputEvent("ử"))
		if globalSearch.active {
			key(27)
		}
	}
	{ // A previous scroll anchor must not override explicit search navigation.
		infoOpen = false
		groups.page = []inbox.Message{
			{ID: "8", At: 8, Text: "Tin mới"},
			{ID: "7", At: 7, Text: "Mốc khi cuộn"},
			{ID: "6", At: 6, Text: "Bản ghi thứ nhất"},
			{ID: "5", At: 5, Text: "Bản ghi thứ hai"},
		}
		groups.pageOffset, groups.scrollPixels = 1, 17
		groups.captureScrollAnchor()
		send(makeP6CSDLKeyDownEvent('f', true, true, false))
		send(makeSDLTextInputEvent("ban ghi"))
		key(13)
		if groups.pageOffset != 2 || groups.scrollPixels != 0 || groups.highlightID != "6" {
			t.Errorf("Enter jump reverted: offset=%d pixels=%d anchor=%q highlighted=%q", groups.pageOffset, groups.scrollPixels, timelineState.anchorID, groups.highlightID)
		}
		key(1073741884)
		if groups.pageOffset != 3 || groups.highlightID != "5" {
			t.Errorf("F3 did not advance: offset=%d highlighted=%q", groups.pageOffset, groups.highlightID)
		}
		send(makeP6CSDLKeyDownEvent(1073741884, false, true, false))
		if groups.pageOffset != 2 || groups.highlightID != "6" {
			t.Errorf("Shift+F3 did not go back: offset=%d highlighted=%q", groups.pageOffset, groups.highlightID)
		}
		preview("search-chat-anchor")
		key(27)
	}
}
