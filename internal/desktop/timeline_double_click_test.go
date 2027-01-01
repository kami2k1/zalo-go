package desktop

import (
	"encoding/binary"
	"os"
	"runtime"
	"testing"
	"time"

	"zalo-go/internal/inbox"
)

// Exercise the same click path used by the main chat and detached conversations.
func TestPCDoubleClickReplyRowSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	initSDL(true)
	defer shutdown()
	timelineTestReset(t)
	oldPrefs, oldFocus, oldSelection := settingsUI.prefs, focus, timelineTextSel
	defer func() { settingsUI.prefs, focus, timelineTextSel = oldPrefs, oldFocus, oldSelection }()
	settingsUI.prefs.DoubleClickReply = true
	store := inbox.NewPrivate()
	defer store.Close()
	store.Describe("401", "Thử nghiệm", 5)
	installGroups(store, 1)
	live, infoOpen, online, local = true, false, nil, nil
	W, H = 1200, 820
	now := time.Now().UnixMilli()
	incoming := inbox.Message{ID: "101", UID: "2", Sender: "Lan", Plain: true, Text: "Chào buổi sáng", At: now - 30000}
	outgoing := inbox.Message{ID: "102", Self: true, Plain: true, Text: "Chào bạn", At: now}
	groups.page = []inbox.Message{outgoing, incoming}
	groups.drawChat(split(), H-composerHeight())
	defer clearTimelineTextSelection()
	for _, msg := range groups.page {
		b, ok := timelineFindBubble(msg.ID)
		if !ok {
			t.Fatalf("missing bubble %s", msg.ID)
		}
		x, y := split()-chatPad-16, b.y+b.h/2
		if msg.Self {
			x = chatPaneLeftEdge() + chatPad + avaM + timelineAvatarGap + 20
		}
		if x >= b.x && x < b.x+b.w {
			t.Fatal("fixture inside bubble")
		}
		replyTo = nil
		chatContentClickOpts(x, y, 1, false)
		if replyTo != nil {
			t.Fatalf("single click quoted %s", msg.ID)
		}
		settingsUI.prefs.DoubleClickReply = false
		chatContentClickOpts(x, y, 2, false)
		if replyTo != nil {
			t.Fatalf("disabled double click quoted %s", msg.ID)
		}
		settingsUI.prefs.DoubleClickReply = true
		focus = ""
		groups.selection = &messageSelection{thread: groups.activeThreadID()}
		if timelineDoubleClickReply(x, y) {
			t.Fatal("multi-selection must take priority")
		}
		groups.selection = nil
		before := time.Now()
		if !chatContentClickOpts(x, y, 2, false) || replyTo == nil || replyTo.ID != msg.ID || focus != "draft" {
			t.Errorf("no reply beside message %s at (%d,%d), bubble=(%d,%d %dx%d)", msg.ID, x, y, b.x, b.y, b.w, b.h)
		}
		if groups.highlightID != msg.ID || groups.highlightUntil.Before(before.Add(time.Second)) || groups.highlightUntil.After(time.Now().Add(time.Second)) || timelineState.jumpTile != "" {
			t.Error("reply highlight must last one second and keep the reader in place")
		}
		if timelineDoubleClickReply(chatPaneLeftEdge()-1, y) || timelineDoubleClickReply(split(), y) {
			t.Fatal("outside chat pane triggered reply")
		}
		replyTo = nil
	}
	if len(timelineTextBoxes) == 0 || len(timelineSenderHits) == 0 {
		t.Fatal("missing rendered text or sender")
	}
	sp := timelineTextBoxes[0].spans[0]
	chatContentClickOpts(sp.x+sp.w/2, sp.y+sp.h/2, 2, false)
	if replyTo != nil || timelineSelectedSubstring() == "" {
		t.Fatal("double-click on a word must select it")
	}
	clearTimelineTextSelection()
	sh := timelineSenderHits[0]
	if timelineDoubleClickReply(sh.x+1, sh.y+1) {
		t.Error("sender name triggered a reply")
	}
	replyTo = nil
	if timelineDoubleClickReply(sp.x+sp.w/2, sp.y+sp.h/2) {
		t.Error("text triggered a reply")
	}
	replyTo = nil
	groups.page = []inbox.Message{{ID: "103", UID: "2", Plain: true, Text: "🙂", At: now}}
	groups.drawChat(split(), H-composerHeight())
	if len(timelineTextBoxes) == 0 || len(timelineTextBoxes[0].spans) == 0 {
		t.Fatal("missing emoji span")
	}
	emoji := timelineTextBoxes[0].spans[0]
	if timelineDoubleClickReply(emoji.x+emoji.w/2, emoji.y+emoji.h/2) {
		t.Error("emoji triggered a reply")
	}
	replyTo = nil
	for _, state := range []string{"pending", "failed", "local", "deleted"} {
		bad := outgoing
		switch state {
		case "pending":
			bad.Status = inbox.StatusPending
		case "failed":
			bad.Status = inbox.StatusFailed
		case "local":
			bad.LocalID = "pending"
		case "deleted":
			bad.DeletedForMe = true
		}
		groups.page = []inbox.Message{bad}
		groups.drawChat(split(), H-composerHeight())
		if b, ok := timelineFindBubble(bad.ID); ok && timelineDoubleClickReply(b.x+3, b.y+3) {
			t.Errorf("quoted %s message", state)
		}
		replyTo = nil
	}
}

func TestPCDoubleClickReplyDetachedSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	resetMultiWinTestState(t)
	setupSuggestionTest(t)
	old := settingsUI.prefs.DoubleClickReply
	defer func() { settingsUI.prefs.DoubleClickReply = old }()
	settingsUI.prefs.DoubleClickReply = true
	groups.store.DescribeFriend("42", "Một", "")
	groups.store.DescribeFriend("43", "Hai", "")
	installGroups(groups.store, 2)
	online.current = "u42"
	live = false
	initSDL(true)
	live = true
	defer func() { closeAllPopoutChats(); online.wg.Wait(); destroyAllSubWindows(); shutdown() }()
	forceMultiWindowForTest, subWindowHiddenForTest = true, true
	pc := openPopoutChat("u43")
	if pc == nil || pc.sub == nil || pc.sub.renderer == 0 {
		t.Fatal("missing native child")
	}
	sub := pc.sub
	sub.hidden, sub.minimized, sub.focused = false, false, true
	pc.tl.page = []inbox.Message{{ID: "222", UID: "43", ThreadID: "u43", Plain: true, Text: "Thử cửa sổ riêng", At: time.Now().UnixMilli()}}
	main := &inbox.Message{ID: "111"}
	replyTo = main
	withRenderTarget(sub, func() { drawPopoutChatSubWindow(sub) })
	if len(pc.hits.bubbles) != 1 {
		t.Fatalf("expected 1 child bubble, got %d", len(pc.hits.bubbles))
	}
	b := pc.hits.bubbles[0]
	x, y := b.x+b.w+16, b.y+3
	for _, code := range []uint32{0x401, 0x402} {
		ev := makeMultiWinEvent(code, sub.windowID)
		ev[16], ev[18] = 1, 2
		binary.LittleEndian.PutUint32(ev[20:], uint32(logicalToSubWindowPx(sub, x)))
		binary.LittleEndian.PutUint32(ev[24:], uint32(logicalToSubWindowPx(sub, y)))
		handleSubWindowEvent(sub, ev)
	}
	if pc.comp.replyTo == nil || pc.comp.replyTo.ID != "222" || pc.tl.highlightID != "222" || replyTo != main || groups.highlightID != "" {
		t.Fatalf("reply or highlight not isolated in child, child=%v main=%v", pc.comp.replyTo != nil, replyTo == main)
	}
}

func TestPCDoubleClickAlbumDoesNotQuoteTileSDL(t *testing.T) {
	draw := albumJumpSDL(t, 4)
	old := settingsUI.prefs.DoubleClickReply
	defer func() { settingsUI.prefs.DoubleClickReply = old }()
	settingsUI.prefs.DoubleClickReply = true
	draw()
	if len(timelineBubbles) != 1 || !timelineBubbles[0].isAlbum || len(hits) < 2 {
		t.Fatal("missing album tiles")
	}
	for _, tile := range hits {
		if timelineDoubleClickReply(tile.x+tile.w/2, tile.y+tile.h/2) || timelineDoubleClickReply(split()-chatPad-8, tile.y+tile.h/2) || replyTo != nil {
			t.Fatal("album opened a tile reply")
		}
	}
}
