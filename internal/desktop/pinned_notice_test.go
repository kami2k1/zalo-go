package desktop

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestPinNoticeWirePresentation(t *testing.T) {
	for _, tc := range []struct {
		kind        int
		action, tag string
		copyable    bool
	}{
		{1, "", "", true}, {31, "", "[Tin nhắn thoại]", false}, {32, "", "[Hình ảnh]", true}, {32, "sticker", "[Sticker]", true},
		{36, "", "[Sticker]", false}, {37, "", "[Vẽ hình]", false}, {38, "recommened.link", "[Link]", true},
		{38, "recommened.user", "[Danh thiếp]", true}, {38, "recommened.vip", "[Danh thiếp]", true},
		{38, "recommened.stickerset", "[Bộ sticker]", true}, {38, "recommened.misscall", "", false},
		{43, "", "[Vị trí]", true}, {44, "", "[Video]", false}, {46, "", "[File]", true}, {46, "folder", "[Thư mục]", true},
		{49, "", "[GIF]", false}, {45, "", "", false}, {52, "", "", false}, {61, "", "", false}, {0, "", "", false}, {999, "", "", false},
	} {
		tag, text, _ := (pinNoticeContent{Kind: tc.kind, Title: "Văn bản", Action: tc.action}).presentation()
		if tag != tc.tag || (text == "Văn bản") != tc.copyable || text != "" && text != "Văn bản" {
			t.Errorf("type %d action %q tag %q copy %q", tc.kind, tc.action, tag, text)
		}
	}
}

func TestPinNoticeRejectsRetiredContentAndCallbacks(t *testing.T) {
	for _, mode := range []string{"chat", "leave", "removed", "archive", "session", "membership", "hidden-row", "unpin", "edit", "recall", "deleted", "client-recall", "history-cleared", "expired", "dismiss"} {
		t.Run(mode, func(t *testing.T) {
			searchJumpFixture(t)
			saveMenusTestState(t)
			oldClip := api.SetClipboardText
			defer func() { api.SetClipboardText = oldClip }()
			calls := 0
			api.SetClipboardText = func(string) int32 { calls++; return 0 }
			pin := inbox.Message{ID: "11", UID: "55", ClientID: "701", TopicID: "90", ThreadID: "41", Text: "Văn bản", Pinned: true, At: 100}
			if mode == "client-recall" {
				pin.ID = ""
			}
			groups.board = []inbox.Message{pin}
			online.archive = &archive{}
			if !showPinNotice(0, "41", pin, pinNoticeContent{Kind: 1, Title: pin.Text}) {
				t.Fatal("eligible notice rejected")
			}
			d := sheet
			p := d.panel.(*pinNoticePanel)
			switch mode {
			case "chat":
				selected = 1
			case "leave":
				groups.rows[0].Left = true
			case "removed":
				groups.rows[0].Removed = true
			case "archive":
				online.archive = nil
			case "session":
				online.closed.Store(true)
			case "membership":
				online.membership.accept("41", true, 12)
			case "hidden-row":
				groups.board[0].DeletedForMe = true
			case "unpin":
				groups.board = nil
			case "edit":
				groups.board[0].Text = "Mới"
			case "recall":
				groups.history = []inbox.Message{{ID: "22", GlobalID: "11", Recalled: true}}
			case "deleted":
				groups.page = []inbox.Message{{ID: "11", DeletedForMe: true}}
			case "client-recall":
				groups.page = []inbox.Message{{ID: "24", UID: "55", ClientID: "701", Recalled: true}}
			case "history-cleared":
				online.archive.deletions.Store(model.ID("41"), inbox.DeletionBoundary{At: 200})
			case "expired":
				p.pin.Expires = time.Now().Add(-time.Minute).UnixMilli()
			case "dismiss":
				dismissSheet()
			}
			p.copy(d, false)
			d.poll()
			if sheet == d || calls != 0 || p.text != "" {
				t.Errorf("closed=%t writes=%d retained=%v", sheet != d, calls, p.text != "")
			}
		})
	}
}

func TestPinNoticeDoesNotDisplayUnsupportedSnapshots(t *testing.T) {
	searchJumpFixture(t)
	saveMenusTestState(t)
	good := inbox.Message{ID: "10", UID: "42", Text: "Hi", Pinned: true}
	for _, v := range []pinNoticeContent{{Kind: 45, Title: "old"}, {Kind: 61, Title: "old"}, {Kind: 0, Title: "fake"}, {Kind: 1, Title: "   "}, {Kind: 38, Title: "old", Action: "recommened.misscall"}} {
		if showPinNotice(0, "41", good, v) || sheet != nil {
			t.Error("unsupported pin opened a sheet")
		}
	}
	for _, bad := range []inbox.Message{{Recalled: true}, {DeletedForMe: true}, {Expired: true}, {ThreadID: "42"}, {Expires: 1}} {
		if showPinNotice(0, "41", bad, pinNoticeContent{Kind: 1, Title: "old"}) || sheet != nil {
			t.Error("unavailable pin displayed")
		}
	}
}

func TestPinNoticeSDLSelectionAndPopout(t *testing.T) {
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
	// The native test window stays invisible. Route synthetic input as
	// an exposed window, just as the event dispatcher requires.
	focused, minimized, hidden := windowFocused, windowMinimized, windowHidden
	defer func() { windowFocused, windowMinimized, windowHidden = focused, minimized, hidden }()
	windowFocused, windowMinimized, windowHidden = true, false, false
	defer func() { closeAllPopoutChats(); online.wg.Wait(); destroyAllSubWindows(); shutdown() }()
	forceMultiWindowForTest, subWindowHiddenForTest = true, true
	groups.store.DescribeFriend("42", "Một", "")
	groups.store.DescribeFriend("43", "Hai", "")
	online.current = "u42"
	original := api.SetClipboardText
	defer func() { api.SetClipboardText = original }()
	var calls []string
	api.SetClipboardText = func(s string) int32 { calls = append(calls, s); return 0 }
	first := "Kế hoạch tháng 12"
	second := "Tài liệu đã cập nhật"
	text := first + "\r\n" + second + "\n" + strings.Repeat("Lịch họp nhóm vào thứ hai. Kèm tài liệu đã bổ sung.\n", 16)
	pin := inbox.Message{ID: "10", UID: "55", TopicID: "901", Text: text, Pinned: true}
	groups.board = []inbox.Message{pin}
	if !showPinNotice(0, "u42", pin, pinNoticeContent{Kind: 1, Title: text, Sender: "Thanh Hương"}) {
		t.Fatal("main notice unavailable")
	}
	d := sheet
	p := d.panel.(*pinNoticePanel)
	l := p.layout()
	if d.title != "Tin nhắn" || l.box.W != 443 || d.bounds().w != 443 || l.body.H != 200 || p.sender != "Thanh Hương" || len(d.rows) != 0 || d.accept != nil || d.write || l.total <= l.body.H {
		t.Fatal("invalid PC modal or unexpected mutations")
	}
	fill(0, 0, W, H, theme.bg)
	d.draw()
	grab := func(name string) {
		if dir := os.Getenv("PIN_NOTICE_PREVIEW"); dir != "" {
			saveProofPNG(t, readRendererRectNRGBA(t, renderer, l.box.X-8, l.box.Y-8, l.box.W+16, l.box.H+16), filepath.Join(dir, name+".png"))
		}
	}
	grab("text")
	d.key('c', true)
	if len(calls) != 0 {
		t.Fatal("keyboard copied without a selection")
	}
	var mx, my int
	var dirty bool
	mouse := func(sub *sdlSubWindow, typ uint32, x, y int) {
		wid := mainWindowID()
		if sub == nil {
			x = logicalToWindowPx(x)
			y = logicalToWindowPx(y)
		} else {
			wid = sub.windowID
			x = logicalToSubWindowPx(sub, x)
			y = logicalToSubWindowPx(sub, y)
		}
		ev := makeMultiWinEvent(typ, wid)
		ev[16] = 1
		if typ != 0x400 {
			ev[18] = 1
		}
		binary.LittleEndian.PutUint32(ev[20:], uint32(x))
		binary.LittleEndian.PutUint32(ev[24:], uint32(y))
		if sub == nil {
			handleLoopEvent(&ev, &mx, &my, &dirty)
		} else {
			handleSubWindowEvent(sub, ev)
		}
	}
	selectTwo := func(sub *sdlSubWindow, l pinNoticeLayout) {
		mouse(sub, 0x401, l.content.X, l.content.Y+8)
		mouse(sub, 0x400, l.content.right()-3, l.content.Y+pinTextHeight+10)
		mouse(sub, 0x402, l.content.right()-3, l.content.Y+pinTextHeight+10)
	}
	selectTwo(nil, l)
	d.key('c', true)
	if len(calls) != 1 || calls[0] != first+"\r\n"+second || d.entry.selecting {
		t.Fatalf("main drag did not preserve line breaks or selection: %d,%d entries %d", p.anchor, p.head, len(calls))
	}
	d.draw()
	grab("selection")
	if !sheetRightClick(l.content.X+22, l.content.Y+8) || len(menuItems) != 1 || menuItems[0].label != "Copy nội dung đã chọn" {
		t.Fatal("wrong read-only context menu")
	}
	callback := menuItems[0].action
	closeMenu()
	callback()
	if len(calls) != 2 || calls[1] != calls[0] {
		t.Fatal("context copied a different selection")
	}
	d.click(l.copyButton.cx(), l.copyButton.cy())
	if len(calls) != 3 || calls[2] != calls[0] {
		t.Fatal("button ignored selection")
	}
	d.click(l.content.X, l.content.Y+4)
	d.entry.selecting = false
	d.click(l.copyButton.cx(), l.copyButton.cy())
	if len(calls) != 4 || calls[3] != text {
		t.Fatal("button did not copy original full text")
	}
	d.scrollBy(999)
	if p.offset != l.total-l.body.H {
		t.Fatal("cannot reach final line")
	}
	d.scrollBy(-999)
	if p.offset != 0 {
		t.Fatal("cannot return to first line")
	}
	d.click(l.xButton.cx(), l.xButton.cy())
	callback()
	if sheet != nil || len(calls) != 4 {
		t.Fatal("stale context remained actionable")
	}
	// The tag and sender are not part of the selectable title.
	v := pinNoticeContent{Kind: 32, Sender: "Thanh Hương", Title: "Bản trình bày", Thumb: "https://untrusted.invalid/path"}
	if !showPinNotice(0, "u42", pin, v) {
		t.Fatal("photo notice unavailable")
	}
	d = sheet
	p = d.panel.(*pinNoticePanel)
	l = p.layout()
	if l.body.H != 100 || l.thumb.W != 50 || p.thumb != "" {
		t.Fatal("photo geometry or URL validation")
	}
	fill(0, 0, W, H, theme.bg)
	d.draw()
	grab("photo")
	d.key('a', true)
	d.key('c', true)
	if len(calls) != 5 || calls[4] != v.Title {
		t.Fatal("sender or tag leaked into selection")
	}
	d.click(l.closeButton.cx(), l.closeButton.cy())
	if sheet != nil {
		t.Fatal("footer did not close")
	}
	if !showPinNotice(0, "u42", pin, pinNoticeContent{Kind: 44, Title: "hidden"}) {
		t.Fatal("video notice")
	}
	d = sheet
	l = d.panel.(*pinNoticePanel).layout()
	d.click(l.copyButton.cx(), l.copyButton.cy())
	if len(calls) != 5 {
		t.Fatal("tag-only notice enabled copy")
	}
	d.key(27, false)
	if sheet != nil {
		t.Fatal("escape did not close")
	}
	// Combining marks and emoji are atomic even when displayed differently.
	sample := "Á 👩‍💻 Đà Nẵng"
	q := &pinNoticePanel{text: sample}
	l = q.layout()
	valid := map[int]bool{0: true}
	var B int
	for _, c := range displayClusters(sample) {
		B += len(c)
		valid[B] = true
	}
	for x := 0; x < l.content.W; x++ {
		pos := q.point(l, l.content.X+x, l.content.Y+8)
		if !valid[pos] || !utf8.ValidString(sample[:pos]) {
			t.Fatalf("hit split a grapheme at %d", pos)
		}
	}
	pc := openPopoutChat("u43")
	if pc == nil || pc.sub == nil || pc.sub.renderer == 0 {
		t.Fatal("missing child")
	}
	pc.sub.focused, pc.sub.minimized, pc.sub.hidden = true, false, false
	online.wg.Wait()
	tickPopoutChatWindows(time.Now(), nil)
	sub := pc.sub
	withRenderTarget(sub, func() {
		withChildChatContext(pc, func() {
			groups.board = []inbox.Message{pin}
			if !showPinNotice(pc.slot, "u43", pin, pinNoticeContent{Kind: 1, Title: text, Sender: "Thanh Hương"}) {
				t.Fatal("child notice unavailable")
			}
			sheet.draw()
			l = sheet.panel.(*pinNoticePanel).layout()
		})
	})
	if sheet != nil || pc.comp.sheet == nil {
		t.Fatal("child sheet leaked into main")
	}
	selectTwo(sub, l)
	key := makeMultiWinEvent(0x300, sub.windowID)
	binary.LittleEndian.PutUint32(key[20:], uint32('c'))
	key[24] = 0x40
	handleSubWindowEvent(sub, key)
	if len(calls) != 6 || calls[5] != calls[0] {
		t.Fatalf("child drag or keyboard routing failed (%d writes)", len(calls))
	}
	mouse(sub, 0x401, l.closeButton.cx(), l.closeButton.cy())
	mouse(sub, 0x402, l.closeButton.cx(), l.closeButton.cy())
	if pc.comp.sheet != nil || sheet != nil || selected != 0 || online.current != "u42" || groups.highlightID != "" || len(online.requests) != 0 {
		t.Fatal("child notice moved the main thread, remained open or sent a request")
	}
}

func TestPinNoticeDocumentsAndLiveRecall(t *testing.T) {
	setupSuggestionTest(t)
	groups.store.DescribeFriend("42", "Một", "")
	a := &archive{owner: "777"}
	online.archive = a
	defer dismissSheet()
	const id = "u42"
	v := pinNoticeContent{Kind: 1, Title: "Ghim"}
	pin := inbox.Message{ID: "99", ClientID: "123", UID: "777", TopicID: "21", Text: "Ghim", Pinned: true}
	index := newDocumentControlIndex(id, "777")
	index.Targets[pin.ID] = pin.ClientID
	a.documents.index.Store(index)
	for _, uid := range []string{"0", "777"} {
		pin.UID = uid
		if showPinNotice(0, id, pin, v) {
			t.Error("a removed personal document reappeared from its pin")
		}
	}
	if pin.Self {
		t.Fatal("changed the board payload")
	}
	pin.UID = "55"
	if !showPinNotice(0, id, pin, v) {
		t.Fatal("cross-owner false positive")
	}
	groups.store.Recall(id, "123")
	if !sheet.poll() || sheet != nil {
		t.Fatal("the next frame did not close a newly recalled pin")
	}
	if showPinNotice(0, id, pin, v) {
		t.Fatal("reopened a recalled client ID")
	}
}
