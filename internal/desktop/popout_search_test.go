package desktop

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestPopoutSearchOwnWindowAndArchiveJumpSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("SDL required")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	resetMultiWinTestState(t)
	setupSuggestionTest(t)
	oldSearch, oldOpen, oldText, oldPre, oldInfo := inChatPanel, searchInChat, findText, findPreedit, wasInfoOpenBeforeSearch
	oldState, oldQuery, oldThread, oldCard := inChatSearchState, inChatSearchQuery, inChatSearchThread, inChatSearchCard
	inChatPanel = inChatPanelState{}
	defer func() {
		inChatPanel.reset()
		inChatPanel, searchInChat, findText, findPreedit, wasInfoOpenBeforeSearch = oldSearch, oldOpen, oldText, oldPre, oldInfo
		inChatSearchState, inChatSearchQuery, inChatSearchThread, inChatSearchCard = oldState, oldQuery, oldThread, oldCard
	}()
	a, err := openArchive(t.TempDir(), "777")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	groups.store.DescribeFriend("42", "Một", "")
	groups.store.DescribeFriend("43", "Hai", "")
	online.archive = a
	online.current = "u42"
	for i := 1; i <= 158; i++ {
		text := "Tin mới"
		if i == 19 {
			text = "Giấy hẹn lịch khám"
		}
		m := inChatQueryMessage(i, 1700000000000+int64(i), model.MsgTypeText, text)
		m.ThreadID, m.UID, m.Sender = "u43", "43", "Hai"
		a.Put("u43", m)
	}
	if err = a.Flush(); err != nil {
		t.Fatal(err)
	}
	live = false
	initSDL(true)
	live = true
	defer func() { closeAllPopoutChats(); online.wg.Wait(); destroyAllSubWindows(); shutdown() }()
	forceMultiWindowForTest, subWindowHiddenForTest = true, true
	groups.page = []inbox.Message{{ID: "main", ThreadID: "u42", Text: "Không đổi"}}
	startFind()
	inChatSearchText("cửa sổ chính")
	primaryDeadline := inChatPanel.due
	pc := openPopoutChat("u43")
	if pc == nil || pc.sub == nil || pc.sub.renderer == 0 {
		t.Fatal("missing native child")
	}
	sub := pc.sub
	sub.hidden, sub.minimized, sub.focused = false, false, true
	online.wg.Wait()
	tickPopoutChatWindows(time.Now(), nil)
	draw := func() { withRenderTarget(sub, func() { drawPopoutChatSubWindow(sub) }) }
	draw()
	key := func(code uint32, mods byte) {
		ev := makeMultiWinEvent(0x300, sub.windowID)
		binary.LittleEndian.PutUint32(ev[20:], code)
		ev[24] = mods
		handleSubWindowEvent(sub, ev)
	}
	key('f', 0x41)
	if !pc.search.open || pc.comp.focus != "find" || pc.search.text != "" || !pc.timelineCovered() {
		t.Fatalf("shortcut did not open independent child search (find=%t focus=%q)", pc.search.open, pc.comp.focus)
	}
	input := makeMultiWinEvent(0x303, sub.windowID)
	copy(input[12:44], "giấy hẹn")
	handleSubWindowEvent(sub, input)
	if pc.search.text != "giấy hẹn" || pc.comp.draft != "" || pc.search.panel.due.IsZero() {
		t.Fatal("search input escaped to composer")
	}
	if dl := popoutChatNextDeadline(time.Now()); dl.IsZero() || dl.After(pc.search.panel.due) {
		t.Fatal("missed child debounce deadline")
	}
	tickPopoutChatWindows(pc.search.panel.due.Add(time.Millisecond), nil)
	online.wg.Wait()
	tickPopoutChatWindows(time.Now(), nil)
	draw()
	panel := &pc.search.panel
	if len(panel.result.Messages) != 1 || panel.result.Messages[0].ID != "19" || panel.result.Err != nil || !panel.controls.mini || panel.sidebar.bounds.H <= 0 {
		t.Fatalf("child result missing or wrong layout count=%d err=%v mini=%t", len(panel.result.Messages), panel.result.Err, panel.controls.mini)
	}
	if dir := os.Getenv("INCHAT_CHILD_PREVIEW"); dir != "" {
		withRenderTarget(sub, func() {
			saveProofPNG(t, readRendererRectNRGBA(t, renderer, 0, 0, W, H), filepath.Join(dir, "child.png"))
		})
	}
	if len(panel.sidebar.rows) < 2 {
		t.Fatal("no child result row")
	}
	row := panel.sidebar.rows[1]
	x := panel.sidebar.body.cx()
	y := panel.sidebar.body.Y + row.start + row.height/2
	for _, code := range []uint32{0x400, 0x401, 0x402} {
		ev := makeMultiWinEvent(code, sub.windowID)
		if code != 0x400 {
			ev[16], ev[18] = 1, 1
		}
		binary.LittleEndian.PutUint32(ev[20:], uint32(logicalToSubWindowPx(sub, x)))
		binary.LittleEndian.PutUint32(ev[24:], uint32(logicalToSubWindowPx(sub, y)))
		handleSubWindowEvent(sub, ev)
	}
	online.wg.Wait()
	tickPopoutChatWindows(time.Now(), nil)
	draw()
	if !pc.tl.detached || pc.tl.highlightID != "19" || !pc.search.panel.collapsed || len(pc.tl.page) <= pc.tl.pageOffset || pc.tl.page[pc.tl.pageOffset].ID != "19" {
		t.Fatalf("result failed to jump in child, detached=%t highlight=%s collapsed=%t pos=%d", pc.tl.detached, pc.tl.highlightID, pc.search.panel.collapsed, pc.tl.pageOffset)
	}
	key(27, 0)
	if pc.search.open || pc.search.jump != nil || pc.search.panel.pending != nil {
		t.Fatal("child lookup still active after Escape")
	}
	if !searchInChat || focus != "find" || findText != "cửa sổ chính" || selected != 0 || online.current != "u42" || !inChatPanel.due.Equal(primaryDeadline) || groups.page[0].ID != "main" {
		t.Fatal("child changed main search or selection")
	}
}

func TestPopoutSearchDropsLateResultOnLeaveAndLock(t *testing.T) {
	for _, which := range []string{"membership", "lock", "close", "another query"} {
		t.Run(which, func(t *testing.T) {
			n, pc := preparedChildTransfer(t)
			if err := n.archive.flush([]record{{id: "u300", msg: transferViewMessage("u300", "3456", 500)}}); err != nil {
				t.Fatal(err)
			}
			pc.search.open = true
			pc.search.text = "ban đầu"
			withChildChatContext(pc, func() { jumpInChatResult(pc.slot, pc.threadID, "3456") })
			n.wg.Wait()
			if pc.search.jump == nil {
				t.Fatal("not waiting for archive")
			}
			switch which {
			case "membership":
				groups.rows[pc.slot].Left = true
			case "lock":
				n.hidden.ready = false
			case "close":
				closePopoutChat(pc)
			default:
				withChildChatContext(pc, func() { findText = "từ khóa khác" })
			}
			if pc.pollSearchJump() || pc.search.jump != nil || pc.tl.highlightID != "" {
				t.Fatal("retired window accepted stale jump")
			}
		})
	}
}
