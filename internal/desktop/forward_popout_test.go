package desktop

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestForwardPopoutInputSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2")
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
	initial := draft
	now := time.Now().UnixMilli()
	for i := 42; i < 67; i++ {
		uid := model.ID(fmt.Sprint(i))
		id := model.ID("u" + uid.String())
		name := fmt.Sprintf("Bạn thử %d", i)
		groups.store.DescribeFriend(uid, name, "")
		groups.store.RestorePreview(id, name, false, inbox.Message{ID: uid.String(), ThreadID: id.String(), UID: uid.String(), Text: "Mẫu", At: now - int64(i)})
	}
	people = nil
	groups.refresh()
	selected = slotByThreadID("u42")
	pc := openPopoutChat("u43")
	if pc == nil || pc.sub == nil || pc.sub.renderer == 0 {
		t.Fatal("missing SDL popout")
	}
	sub := pc.sub
	sub.hidden, sub.minimized, sub.focused = false, false, true
	child := func(fn func()) { withRenderTarget(sub, func() { withChildChatContext(pc, fn) }) }
	var p *forwardDialog
	var l forwardLayout
	draw := func() {
		child(func() {
			p = requireForwardDialog(t)
			l = p.layout()
			sheet.draw()
		})
	}
	event := func(code uint32, field byte, x, y int) {
		e := makeMultiWinEvent(code, sub.windowID)
		if code == 0x200 {
			e[12] = field
		}
		if code == 0x401 || code == 0x402 {
			e[16], e[18] = max(1, field), 1
		}
		if code >= 0x400 && code <= 0x402 {
			x, y = logicalToSubWindowPx(sub, x), logicalToSubWindowPx(sub, y)
		}
		binary.LittleEndian.PutUint32(e[20:], uint32(x))
		binary.LittleEndian.PutUint32(e[24:], uint32(y))
		handleSubWindowEvent(sub, e)
	}
	click := func(r rect) {
		for _, code := range []uint32{0x400, 0x401, 0x402} {
			event(code, 0, int(r.X+r.W/2), int(r.Y+r.H/2))
		}
	}
	input := func(s string) {
		e := makeMultiWinEvent(0x303, sub.windowID)
		copy(e[12:44], s)
		handleSubWindowEvent(sub, e)
	}
	pc.tl.page = []inbox.Message{{ID: "43", ThreadID: "u43", UID: "43", Text: "Mẫu", At: now - 43}}
	open := func() {
		withRenderTarget(sub, func() { drawPopoutChatSubWindow(sub) })
		if len(pc.hits.hits) != 1 {
			t.Fatalf("expected one rendered message, got %d", len(pc.hits.hits))
		}
		h := pc.hits.hits[0]
		for _, code := range []uint32{0x400, 0x401, 0x402} {
			event(code, 3, h.x+h.w/2, h.y+h.h/2)
		}
		var share rect
		child(func() {
			lv := rootMenuLevel()
			rows, _, _, _ := layoutLevelRows(lv)
			for _, row := range rows {
				if lv.items[row.idx].label == "Chia sẻ" {
					share = rr(lv.x, row.y, lv.w, row.h)
					break
				}
			}
			if share.W == 0 {
				t.Fatalf("missing Share action in bubble menu %q", menusLabels())
			}
		})
		click(share)
		draw()
	}
	open()
	click(l.search)
	input("ban thu")
	draw()
	if p.query != "ban thu" || len(p.matches) < 15 {
		t.Fatalf("child search %q has %d matches", p.query, len(p.matches))
	}
	event(0x400, 0, int(l.list.X)+24, int(l.list.Y)+l.rowH/2)
	event(0x403, 0, -1, 0)
	if p.first == 0 {
		t.Fatal("recipient list did not scroll")
	}
	first := p.first
	event(0x400, 0, int(l.note.X)+24, int(l.note.Y)+6)
	event(0x403, 0, -1, 0)
	if p.first != first {
		t.Errorf("wheel over the note moved recipients from %d to %d", first, p.first)
	}
	event(0x300, 0, keyHome, 0)
	event(0x400, 0, int(l.list.X)+24, int(l.list.Y)+l.rowH/2)
	// Read the unoccupied right edge of rows one and two. The highlight
	// must move to the same recipient Enter will select.
	rowPixels := func() [2]uint32 {
		draw()
		var colors [2]uint32
		child(func() {
			for i := range colors {
				x, y := int(l.list.X+l.list.W)-18, int(l.list.Y)+i*l.rowH+l.rowH/2
				im := readRendererRectNRGBA(t, renderer, logicalToSubWindowPx(sub, x), logicalToSubWindowPx(sub, y), 1, 1)
				colors[i] = binary.LittleEndian.Uint32(im.Pix)
			}
		})
		return colors
	}
	prev := rowPixels()
	event(0x300, 0, keyDownArrow, 0)
	next := rowPixels()
	if p.at != 1 || prev[0] == prev[1] || next[0] != prev[1] || next[1] != prev[0] {
		t.Errorf("Down highlights %x -> %x while Enter targets index %d", prev, next, p.at)
	}
	want := p.matches[1]
	event(0x300, 0, 13, 0)
	if len(p.picked) != 1 || p.picked[0] != want {
		t.Fatalf("Enter selected %v, want %s", p.picked, want)
	}
	draw()
	event(0x400, 0, int(l.list.X)+24, int(l.list.Y)+2*l.rowH+l.rowH/2)
	event(0x300, 0, 13, 0)
	if len(p.picked) != 2 || p.picked[1] != p.matches[2] {
		t.Fatalf("moving to a different recipient then Enter selected %v", p.picked)
	}
	click(rr(int(l.picked.X), int(l.picked.Y)+l.pickedHeader()+34, int(l.picked.W), 34))
	if len(p.picked) != 1 || p.picked[0] != want {
		t.Fatalf("picked-list click left %v", p.picked)
	}
	click(l.note)
	input("Ghi chú")
	draw()
	if !p.noteFocus || p.note != "Ghi chú" {
		t.Fatalf("note focus=%t text=%q", p.noteFocus, p.note)
	}
	if dir := os.Getenv("FORWARD_SNAP_DIR"); dir != "" {
		child(func() {
			saveProofPNG(t, readRendererRectNRGBA(t, renderer, l.x-6, l.y-6, l.w+12, l.h+12), filepath.Join(dir, "share-popout.png"))
		})
	}
	event(0x200, sdlWindowEventMinimized, 0, 0)
	input("stale")
	event(0x300, 0, 13, 0)
	event(0x200, sdlWindowEventRestored, 0, 0)
	event(0x200, sdlWindowEventFocusGained, 0, 0)
	draw()
	if p.note != "Ghi chú" || len(p.picked) != 1 || len(online.requests) != 0 {
		t.Fatalf("minimized input reached share: %q, %v", p.note, p.picked)
	}
	before := selected
	event(0x300, 0, 'f', 0x41)
	if selected != before {
		t.Errorf("Ctrl+Shift+F escaped the share dialog and changed main thread from %d to %d", before, selected)
	}
	click(l.cancel)
	if pc.comp.sheet != nil {
		t.Fatal("cancel left child share open")
	}
	open()
	if p.note != "" || p.query != "" || len(p.picked) != 0 {
		t.Fatal("reopening restored discarded share data")
	}
	event(0x300, 0, 27, 0)
	if pc.comp.sheet != nil || sheet != nil || draft != initial || len(online.requests) != 0 {
		t.Fatalf("after Escape child sheet=%t main sheet=%t draft changed=%t queued=%d", pc.comp.sheet != nil, sheet != nil, draft != initial, len(online.requests))
	}
}
