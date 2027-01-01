package desktop

import (
	"context"
	"encoding/binary"
	"os"
	"runtime"
	"testing"
	"time"

	"zalo-go/internal/inbox"
)

func TestPopoutPinJumpWindowEventsSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("SDL required")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	resetMultiWinTestState(t)
	setupSuggestionTest(t)
	a, err := openArchive(t.TempDir(), "777")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	groups.store.DescribeFriend("42", "Một", "")
	groups.store.DescribeFriend("43", "Hai", "")
	installGroups(groups.store, 2)
	online.archive, online.current = a, "u42"
	pin := boardSnapshotFixture(t, "0")
	pin.UID = "42"
	first := pin
	first.TopicID, first.ClientID, first.Text = "712", "802", "Ghim đầu"
	groups.board = []inbox.Message{first, pin}
	live = false
	initSDL(true)
	live = true
	defer func() { closeAllPopoutChats(); online.wg.Wait(); destroyAllSubWindows(); shutdown() }()
	forceMultiWindowForTest, subWindowHiddenForTest = true, true
	pc := openPopoutChat("u42")
	if pc == nil || pc.sub == nil || pc.sub.renderer == 0 {
		t.Fatal("no native child")
	}
	sub := pc.sub
	sub.hidden, sub.minimized, sub.focused = false, false, true
	online.wg.Wait()
	tickPopoutChatWindows(time.Now(), nil)
	draw := func() { withRenderTarget(sub, func() { drawPopoutChatSubWindow(sub) }) }
	click := func(x, y int) {
		t.Helper()
		for _, code := range []uint32{0x400, 0x401, 0x402} {
			ev := makeMultiWinEvent(code, sub.windowID)
			if code != 0x400 {
				ev[16], ev[18] = 1, 1
			}
			binary.LittleEndian.PutUint32(ev[20:], uint32(logicalToSubWindowPx(sub, x)))
			binary.LittleEndian.PutUint32(ev[24:], uint32(logicalToSubWindowPx(sub, y)))
			handleSubWindowEvent(sub, ev)
		}
	}
	draw()
	expand := pc.tl.pinExpandRect
	click(int(expand.X+expand.W/2), int(expand.Y+expand.H/2))
	draw()
	if !pc.tl.pinOpen || len(pc.tl.pinDropRows) != 2 {
		t.Fatal("pin menu failed to expand in the detached window")
	}
	row := pc.tl.pinDropRows[1].bodyRect
	click(int(row.X+row.W/2), int(row.Y+row.H/2))
	if pc.comp.sheet == nil || pc.comp.sheet.pending == nil || pc.tl.boardIndex != 1 || pc.tl.pinOpen {
		t.Fatal("the click did not start a lookup for the second pin")
	}
	choose(1)
	online.wg.Wait()
	tickPopoutChatWindows(time.Now(), nil)
	draw()
	if pc.comp.sheet == nil || sheet != nil || groups.activeThreadID() != "u43" {
		t.Fatal("pin results leaked into the main chat")
	}
	p, ok := pc.comp.sheet.panel.(*pinNoticePanel)
	if !ok || p.id != "u42" || p.pin.TopicID != pin.TopicID {
		t.Fatalf("wrong pin or chat after main switch: %q", pc.comp.sheet.status)
	}
	var x, y int
	withRenderTarget(sub, func() {
		withChildChatContext(pc, func() {
			r := p.layout().closeButton
			x, y = r.cx(), r.cy()
		})
	})
	click(x, y)
	draw()
	if pc.comp.sheet != nil || pc.tl.boardIndex != 1 {
		t.Fatal("closing the notice lost the detached window's pin")
	}
	m := oldPinnedMessage("500")
	m.ThreadID, m.UID = "u42", "42"
	if err := a.flush([]record{{id: pc.threadID, msg: m}}); err != nil {
		t.Fatal(err)
	}
	body := pc.tl.pinBodyRect
	click(int(body.X+body.W/2), int(body.Y+body.H/2))
	online.wg.Wait()
	tickPopoutChatWindows(time.Now(), nil)
	draw()
	if pc.tl.highlightID != m.ID || pc.tl.page[pc.tl.pageOffset].ID != m.ID || pc.comp.sheet != nil || groups.highlightID != "" || groups.activeThreadID() != "u43" {
		t.Fatal("a subsequent click did not find the imported message in the detached window")
	}
}

// This fixture has a main group and a detached direct conversation. The
// second pin is selected, with an older, unrelated scroll anchor still set.
func popoutPinJumpFixture(t *testing.T) (*network, *popoutChatWindow, inbox.Message) {
	t.Helper()
	n, pc := preparedChildTransfer(t)
	n.c, _ = newBoardTestClient(t, "100", func(method, path string, _ map[string]any) (int, string) {
		t.Errorf("unexpected %s %s while resolving local pin", method, path)
		return 200, "{}"
	})
	pin := boardSnapshotFixture(t, "0")
	pin.UID = "300"
	first := pin
	first.TopicID, first.ClientID, first.Text = "712", "802", "Ghim khác"
	pc.setPins([]inbox.Message{first, pin}, 1)
	pc.tl.boardIndex = 1
	pc.tl.pinBodyRect = rr(20, 60, 300, 50)
	pc.tl.page = []inbox.Message{transferViewMessage(pc.threadID.String(), "700", 700)}
	pc.tl.anchor.anchorID, pc.tl.anchor.olderEdge = "700", "700"
	pc.tl.scrollPixels = 173
	m := oldPinnedMessage("500")
	m.ThreadID, m.UID = pc.threadID.String(), pin.UID
	return n, pc, m
}

func startPopoutPinLookup(t *testing.T, n *network, pc *popoutChatWindow) {
	t.Helper()
	withChildChatContext(pc, func() {
		if !timelineBannerOrPinClick(90, 75) {
			t.Fatal("pin body did not handle click")
		}
	})
	if pc.comp.sheet == nil || pc.comp.sheet.pending == nil || sheet == pc.comp.sheet {
		t.Fatal("lookup did not stay in the detached window")
	}
	n.wg.Wait()
}

func TestPopoutPinJumpSurvivesMainConversationChange(t *testing.T) {
	for _, tc := range []struct {
		name                string
		preview, switchChat bool
	}{
		{"preview-refresh", true, false}, {"preview-switch", true, true},
		{"target-refresh", false, false}, {"target-switch", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n, pc, m := popoutPinJumpFixture(t)
			groups.store.DescribeFriend("311", "Khác", "")
			groups.refresh()
			if !tc.preview {
				if err := n.archive.flush([]record{{id: pc.threadID, msg: m}}); err != nil {
					t.Fatal(err)
				}
			}
			startPopoutPinLookup(t, n, pc)
			seq := n.sequence
			if tc.switchChat {
				choose(slotByThreadID("u311"))
				if groups.activeThreadID() != "u311" {
					t.Fatal("main did not switch conversations")
				}
			} else {
				n.schedule(n.current)
			}
			if n.sequence == seq {
				t.Fatal("no main reload occurred")
			}
			groups.board = []inbox.Message{{TopicID: "900", Text: "Ghim chính", Pinned: true}}
			main := groups.activeThreadID()
			tickPopoutChatWindows(time.Now(), nil)
			if pc.tl.boardIndex != 1 || len(pc.tl.board) != 2 || pc.tl.board[1].TopicID != "711" {
				t.Fatal("the detached window lost its selected pin")
			}
			if tc.preview {
				withChildChatContext(pc, func() {
					if sheet == nil {
						t.Fatal("missing notice")
					}
					p, ok := sheet.panel.(*pinNoticePanel)
					if !ok || !p.current() || p.id != pc.threadID || p.pin.TopicID != "711" {
						t.Fatalf("stale or missing notice: %q", sheet.status)
					}
					dismissSheet()
				})
				if pc.tl.highlightID != "" || pc.tl.page[0].ID != "700" || pc.tl.scrollPixels != 173 {
					t.Fatal("a preview moved the detached timeline")
				}
			} else if pc.comp.sheet != nil || pc.tl.highlightID != m.ID || pc.tl.page[pc.tl.pageOffset].ID != m.ID ||
				pc.tl.scrollPixels != 0 || pc.tl.anchor.anchorID != m.ID || pc.tl.anchor.olderEdge != "" {
				t.Fatalf("jump retained the old anchor: highlight=%q anchor=%q", pc.tl.highlightID, pc.tl.anchor.anchorID)
			}
			if sheet != nil || main != groups.activeThreadID() || groups.highlightID != "" || len(groups.board) != 1 || groups.board[0].TopicID != "900" {
				t.Fatal("child jump changed the main window")
			}
		})
	}
}

func TestPopoutPinJumpRetiresPriorWheelAndSearch(t *testing.T) {
	for _, source := range []string{"page", "history", "archive"} {
		t.Run(source, func(t *testing.T) {
			n, pc, m := popoutPinJumpFixture(t)
			wheel := make(chan popoutArchivePageResult, 1)
			pc.tl.archiveCh, pc.tl.syncing = wheel, true
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			pc.search.open = true
			pc.search.jump = &popoutSearchJump{cancel: cancel}
			switch source {
			case "page", "history":
				if source == "page" {
					pc.tl.page = []inbox.Message{m}
				} else {
					pc.tl.history = []inbox.Message{m}
				}
				withChildChatContext(pc, func() {
					if !jumpLoadedMessage(pc.slot, pc.threadID, m.ID, true) {
						t.Fatal("missing loaded target")
					}
				})
			case "archive":
				if err := n.archive.flush([]record{{id: pc.threadID, msg: m}}); err != nil {
					t.Fatal(err)
				}
				startPopoutPinLookup(t, n, pc)
				withChildChatContext(pc, func() { sheet.poll() })
			}
			if pc.search.jump != nil || ctx.Err() == nil {
				t.Error("old search still owns the timeline")
			}
			wheel <- popoutArchivePageResult{threadID: pc.threadID, pageRequest: true, newer: true, edge: m, msgs: []inbox.Message{transferViewMessage(pc.threadID.String(), "501", 900)}}
			tickPopoutChatWindows(time.Now(), nil)
			if pc.tl.archiveCh != nil || pc.tl.syncing || pc.tl.highlightID != m.ID || pc.tl.page[pc.tl.pageOffset].ID != m.ID || pc.tl.anchor.olderEdge != "" {
				t.Fatal("stale wheel response displaced pin")
			}
		})
	}
}

func TestPopoutPinJumpRejectsRetiredWindow(t *testing.T) {
	for _, mode := range []string{"closed", "membership", "hidden", "another-window", "archive", "client"} {
		t.Run(mode, func(t *testing.T) {
			n, pc, _ := popoutPinJumpFixture(t)
			startPopoutPinLookup(t, n, pc)
			switch mode {
			case "closed":
				pc.sub.closing = true
				defer func() { pc.sub.closing = false }()
			case "membership":
				n.membership.accept(pc.threadID, false, 11)
				n.membership.accept(pc.threadID, true, 12)
			case "hidden":
				n.hidden.ready = false
			case "another-window":
				other := &popoutChatWindow{threadID: pc.threadID, slot: pc.slot, sub: pc.sub}
				other.comp.sheet = pc.comp.sheet
				pc = other
			case "archive":
				old := n.archive
				n.archive = nil
				defer func() { n.archive = old }()
			case "client":
				// Even a fresh login of the same user retires a pending sheet.
				n.c, _ = newBoardTestClient(t, "100", nil)
			}
			withChildChatContext(pc, func() {
				sheet.poll()
				if sheet != nil {
					if _, ok := sheet.panel.(*pinNoticePanel); ok {
						t.Fatal("notice escaped its original window or conversation")
					}
				}
				if groups.highlightID != "" {
					t.Fatal("jumped in a retired window")
				}
			})
		})
	}
}
