package desktop

import (
	"encoding/binary"
	"math"
	"testing"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// SDL tests create hidden OS windows. Deliver a focus transition before
// simulating foreground actions on the renderer.
func focusMainSDLFixture(t *testing.T) {
	t.Helper()
	e := makeMultiWinEvent(0x200, mainWindowID())
	e[12] = sdlWindowEventFocusGained
	captionEvent(t, e)
}

func TestMainStaleInputCannotEditOrSend(t *testing.T) {
	for _, event := range []byte{sdlWindowEventFocusLost, sdlWindowEventHidden, sdlWindowEventMinimized} {
		t.Run(map[byte]string{sdlWindowEventFocusLost: "unfocused", sdlWindowEventHidden: "hidden", sdlWindowEventMinimized: "minimized"}[event], func(t *testing.T) {
			resetMultiWinTestState(t)
			selected = 1
			draft, focus = "", "draft"
			editor = draftEditor{}
			e := makeMultiWinEvent(0x200, mainWindowID())
			e[12] = sdlWindowEventFocusGained
			captionEvent(t, e)
			text := makeMultiWinEvent(0x303, mainWindowID())
			copy(text[12:44], "a")
			captionEvent(t, text)
			if draft != "a" {
				t.Fatal("foreground input failed")
			}
			e[12] = event
			captionEvent(t, e)
			captionEvent(t, text)
			if draft != "a" {
				t.Error("delayed IME commit edited a background chat")
			}
			captionEvent(t, makeSDLKeyDownEvent(13, false))
			if draft != "a" || sent[1] != "" {
				t.Error("delayed Enter changed or sent a background draft")
			}
			edit := makeMultiWinEvent(0x302, mainWindowID())
			copy(edit[12:44], "aa")
			captionEvent(t, edit)
			if editor.composing() {
				t.Error("inactive window started a new preedit")
			}
			captionEvent(t, makeMultiWinEvent(0x302, mainWindowID()))
			e[12] = sdlWindowEventFocusGained
			captionEvent(t, e)
			captionEvent(t, text)
			if draft != "aa" {
				t.Errorf("draft changed outside focused input, length=%d", len(draft))
			}
		})
	}
}

func preciseWheelEvent(id uint32, px, py, whole int, precise float32, flipped bool) [64]byte {
	e := makeMultiWinEvent(0x403, id)
	binary.LittleEndian.PutUint32(e[20:], uint32(int32(whole)))
	if flipped {
		binary.LittleEndian.PutUint32(e[24:], 1)
	}
	binary.LittleEndian.PutUint32(e[32:], math.Float32bits(precise))
	binary.LittleEndian.PutUint32(e[36:], uint32(px))
	binary.LittleEndian.PutUint32(e[40:], uint32(py))
	return e
}

func TestMainWheelFollowsPointerAndFraction(t *testing.T) {
	resetMultiWinTestState(t)
	timelineTestReset(t)
	s := inbox.NewPrivate()
	defer s.Close()
	for i := 0; i < 23; i++ {
		s.Describe(model.ID(string(rune('a'+i))), "Nhóm thử", 3)
	}
	installGroups(s, 23)
	groups.page = make([]inbox.Message, 20)
	for i := range groups.page {
		groups.page[i] = inbox.Message{ID: string(rune('a' + i)), Text: "Thử nghiệm"}
	}
	windowHidden, windowMinimized, windowFocused = false, false, true
	groups.pageOffset = 5
	groups.captureScrollAnchor()
	mx, my, dirty := navW+10, 300, false
	x, y := chatLeft()+90, 300
	input := func(whole int, precise float32, flip bool) {
		e := preciseWheelEvent(mainWindowID(), logicalToWindowPx(x), logicalToWindowPx(y), whole, precise, flip)
		handleLoopEvent(&e, &mx, &my, &dirty)
	}
	input(0, .25, false)
	if groups.pageOffset != 5 || groups.scrollPixels != timelineWheelPixels/4 {
		t.Errorf("quarter wheel at chat routed to offset=%d scroll=%d", groups.pageOffset, groups.scrollPixels)
	}
	input(1, .5, false)
	if groups.pageOffset != 5 || groups.scrollPixels != timelineWheelPixels*3/4 {
		t.Errorf("rounded SDL delta overrode precise input, pixels=%d", groups.scrollPixels)
	}
	input(0, .5, true)
	if groups.pageOffset != 5 || groups.scrollPixels != timelineWheelPixels/4 {
		t.Errorf("opposite wheel direction did not reverse movement, pixels=%d", groups.scrollPixels)
	}
	x = navW + 14
	offset = 0
	input(-1, -.5, false)
	if offset != 24 || groups.scrollPixels != 12 {
		t.Errorf("wheel crossed panes: list=%d chat=%d", offset, groups.scrollPixels)
	}
}

func TestPhotoTrayCannotSendClearMediaToEncryptedThread(t *testing.T) {
	for _, mode := range []string{"thread", "last", "runtime"} {
		t.Run(mode, func(t *testing.T) {
			screenshotFixture(t)
			r := &groups.rows[selected]
			r.IsE2EE = mode == "thread"
			r.LastE2EE = mode == "last"
			online.isE2EEThread = func(model.ID) bool { return mode == "runtime" }
			it := &stagedComposerItem{kind: stagedKindPastedPNG, pngBytes: []byte("private preview"), pngW: 10, pngH: 10}
			composerTray.threadID = r.ID
			composerTray.items = []*stagedComposerItem{it}
			online.c = nil
			if sendComposerStagedMedia() || composerTrayCount() != 1 || len(it.pngBytes) == 0 || len(online.requests) != 0 {
				t.Fatal("encrypted thread lost its local preview or queued a clear upload")
			}
			draft = "Giữ nguyên cả tin nhắn và hình ảnh"
			submit()
			if draft == "" || composerTrayCount() != 1 || len(online.requests) != 0 {
				t.Fatal("failed attachment submitted the text alone")
			}
		})
	}
}
