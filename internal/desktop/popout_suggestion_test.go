package desktop

import (
	"encoding/binary"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
)

func TestPopoutSuggestionIsolatedSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("SDL required")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	resetMultiWinTestState(t)
	setupSuggestionTest(t)
	live = false
	initSDL(true)
	live = true
	defer func() { closeAllPopoutChats(); destroyAllSubWindows(); shutdown() }()
	forceMultiWindowForTest, subWindowHiddenForTest = true, true
	groups.store.DescribeFriend("42", "Một", "")
	groups.store.DescribeFriend("43", "Hai", "")
	mainDraft := draft
	stickerSuggestionOnDraftChanged()
	if !stickerSuggestions.pending {
		t.Fatal("missing main suggestion")
	}
	pc := openPopoutChat("u43")
	if pc == nil || pc.sub == nil || pc.sub.renderer == 0 {
		t.Fatal("cannot create SDL chat")
	}
	sub := pc.sub
	sub.hidden, sub.minimized, sub.focused = false, false, true
	input := makeMultiWinEvent(0x303, sub.windowID)
	copy(input[12:44], "ok")
	handlePopoutChatSubEvent(sub, input)
	child := func(fn func()) { withRenderTarget(sub, func() { withChildChatContext(pc, fn) }) }
	var due time.Time
	child(func() {
		if draft != "ok" || !stickerSuggestions.pending || stickerSuggestions.keyword != "ok" || stickerSuggestions.threadID != "u43" {
			t.Fatal("child draft did not schedule its own suggestions")
		}
		due = stickerSuggestions.due
		stickerSuggestions.due = time.Now().Add(-time.Millisecond)
	})
	if dl := popoutChatNextDeadline(time.Now()); dl.IsZero() || dl.After(due) {
		t.Fatal("missing child debounce deadline")
	}
	tickPopoutChatWindows(time.Now(), nil)
	online.wg.Wait()
	tickPopoutChatWindows(time.Now(), nil)
	child(func() {
		if !stickerSuggestions.visible || len(stickerSuggestions.items) != 1 {
			t.Fatal("child suggestion result not presented")
		}
		const sprite = "sample://sticker/43/popout-strip.png"
		stickerSuggestions.items = []stickerMeta{{Item: model.StickerItem{ID: 889, CateID: 43, StickerSprite: sprite}, TotalFrames: 2, DurationMS: 90}}
	})
	// Decode and retain motion on the main renderer, then mirror to the child.
	const sprite = "sample://sticker/43/popout-strip.png"
	stickerMedia.registerMemoryImage(sprite, makeDistinctFramesStrip(32, 32, 2))
	stickerMedia.textureSprite(sprite, stickerMeta{TotalFrames: 2, DurationMS: 90}, wakeUI)
	withRenderTarget(sub, func() { drawPopoutChatSubWindow(sub) })
	key := func(code int) {
		ev := makeMultiWinEvent(0x300, sub.windowID)
		binary.LittleEndian.PutUint32(ev[20:24], uint32(code))
		handlePopoutChatSubEvent(sub, ev)
	}
	key(keyUpArrow)
	var tile shellRect
	child(func() {
		s := &stickerSuggestions
		if s.selected != 0 || s.players[0] == nil || s.motionDeadline().IsZero() {
			t.Fatal("child keyboard or sprite motion not active")
		}
		tile = suggestionTile(stickerSuggestionRect(), 0)
	})
	sub.minimized = true
	if !popoutChatNextDeadline(time.Now()).IsZero() {
		t.Fatal("minimized child kept waking main")
	}
	sub.minimized = false
	key(27)
	child(func() {
		if stickerSuggestions.visible || draft != "ok" {
			t.Fatal("Escape did not dismiss only suggestions")
		}
	})
	if !stickerSuggestions.pending || stickerSuggestions.threadID != "u42" || draft != mainDraft || len(online.requests) != 0 {
		t.Fatal("child changed the main composer or sent an operation")
	}
	child(func() {
		stickerSuggestions = stickerSuggestionState{owner: online, keyword: "ok", threadID: "u43", visible: true, selected: -1, items: make([]stickerMeta, 24)}
	})
	pc.mouseX, pc.mouseY = tile.cx(), tile.cy()
	wheel := makeMultiWinEvent(0x403, sub.windowID)
	binary.LittleEndian.PutUint32(wheel[20:24], ^uint32(0))
	handlePopoutChatSubEvent(sub, wheel)
	child(func() {
		if stickerSuggestions.scroll <= 0 {
			t.Fatal("child wheel reached the timeline")
		}
	})
	click := captionMouse(sub.windowID, 0x401, tile.cx(), tile.cy(), sub.dpiScale, 1)
	click[16] = 3
	handlePopoutChatSubEvent(sub, click)
	child(func() {
		if stickerSuggestions.visible || len(menuItems) != 0 {
			t.Fatal("secondary click fell through to timeline")
		}
	})
}
