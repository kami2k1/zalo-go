package desktop

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"zalo-go/internal/inbox"
)

func TestDesktopDisabledTrayAndNotificationsSurviveRestart(t *testing.T) {
	a, err := openArchive(filepath.Join(t.TempDir(), "sample"), "555")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	for _, tc := range []struct {
		name string
		save bool
		want desktopPrefs
	}{
		{"absent", false, defaultDesktopPrefs()},
		{"all_off", true, desktopPrefs{}},
		{"tray_off", true, desktopPrefs{NativeNotifications: true}},
		{"native_off", true, desktopPrefs{CloseToTray: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.save {
				if err := newDesktopManager().savePrefs(a, tc.want); err != nil {
					t.Fatal(err)
				}
			}
			m := newDesktopManager()
			if err := m.loadPrefs(a); err != nil {
				t.Fatal(err)
			}
			if m.prefs != tc.want {
				t.Errorf("after restart got=%+v want=%+v", m.prefs, tc.want)
			}
		})
	}
}

type pendingDesktopTray struct {
	mockTrayBackend
	ready bool
}

func (b *pendingDesktopTray) Ready() bool { return b.ready }

func TestDesktopTrayPendingAndExplorerRestart(t *testing.T) {
	testSocialState(t)
	m := resetDesktopTestState(t)
	w := &mockWindowHost{focused: true}
	tray := &pendingDesktopTray{}
	m.window = w
	m.init(tray, nil)
	defer m.shutdown()
	if m.handleCloseRequest() || w.hidden || !w.minimized || m.isHiddenToTray() {
		t.Errorf("pending tray hid or quit the application: hidden=%v minimized=%v", w.hidden, w.minimized)
	}
	tray.ready = true
	m.showFromTray()
	if m.handleCloseRequest() || !w.hidden || !m.isHiddenToTray() {
		t.Fatal("healthy tray did not hide the window")
	}
	tray.ready = false
	m.tick(time.Now())
	if w.hidden || !w.minimized || m.isHiddenToTray() {
		t.Errorf("lost tray icon left window unreachable: hidden=%v minimized=%v", w.hidden, w.minimized)
	}
	tray.ready = true
	m.showFromTray()
	if w.hidden || w.minimized || !w.focused {
		t.Error("could not restore after recreating tray icon")
	}
	m.prefs.CloseToTray = false
	if !m.handleCloseRequest() {
		t.Error("explicit close-to-quit was ignored")
	}
}

func TestDesktopNotificationTarget(t *testing.T) {
	for _, tc := range []string{"jump_control", "older", "loaded", "child", "left", "removed", "no_message", "unlock", "recalled", "absent", "hidden", "alias", "compact", "retired_child"} {
		t.Run(tc, func(t *testing.T) {
			searchJumpFixture(t)
			m := resetDesktopTestState(t)
			w := &mockWindowHost{hidden: true}
			m.window = w
			m.init(nil, &mockNotifyDriver{})
			defer m.shutdown()
			oldPC := popoutChats
			popoutChats = nil
			defer func() { popoutChats = oldPC }()
			before := groups.page[0]
			old := inbox.Message{ID: "801", ThreadID: "41", Text: "earlier", At: 800}
			groups.history = []inbox.Message{old}
			rec := activeNotifRecord{threadID: "41", msgID: "801"}
			var pc *popoutChatWindow
			switch tc {
			case "jump_control":
				jumpSearchResult(0, rec.threadID, rec.msgID)
				if !groups.detached || groups.page[0].ID != old.ID || groups.highlightID != old.ID {
					t.Fatal("control did not find the loaded history item")
				}
				return
			case "loaded":
				groups.page = append(groups.page, old)
			case "hidden":
				rec.threadID = "42"
				online.hidden.snapshot.Threads["42"] = true
			case "alias":
				groups.page[0].GlobalID = old.ID
				groups.history = nil
			case "compact":
				W = 490
				setActiveNavTab(TabZCloud)
			case "child", "retired_child":
				rec.threadID = "42"
				old.ThreadID = "42"
				pc = &popoutChatWindow{slot: 1, threadID: rec.threadID, sub: &sdlSubWindow{kind: subWinChat, hidden: true, minimized: true}}
				if tc == "retired_child" {
					pc.pins.owner = &network{}
				}
				pc.tl.page = []inbox.Message{old}
				popoutChats = []*popoutChatWindow{pc}
			case "left", "removed", "absent":
				rec.threadID = "42"
				groups.rows[1].Left = tc == "left"
				groups.rows[1].Removed = tc == "removed"
				if tc == "absent" {
					rec.threadID = "43"
				}
			case "no_message":
				rec.threadID = "42"
				rec.msgID = ""
			case "recalled":
				groups.page = append(groups.page, old)
				groups.page[1].Recalled = true
				groups.history = nil
			}
			m.activeNotifs["notice"] = rec
			if tc == "unlock" {
				m.pendingNotifThread = rec.threadID
				m.pendingNotifMsgID = rec.msgID
				m.flushAfterUnlock()
			} else {
				m.handleNotificationClick("notice")
			}
			if tc != "unlock" && m.handleNotificationClick("notice") {
				t.Fatal("the same notification activated twice")
			}
			switch tc {
			case "left", "removed", "absent", "recalled", "alias", "hidden", "retired_child":
				if pc != nil && (!pc.sub.hidden || !pc.sub.minimized || pc.tl.highlightID != "") {
					t.Fatal("restored a window from another account")
				}
				if selected != 0 || groups.highlightID != "" || len(groups.page) == 0 || groups.page[0].ID != before.ID {
					t.Errorf("stale target changed chat: selected=%d highlight=%q", selected, groups.highlightID)
				}
			case "child":
				if pc.sub.hidden || pc.sub.minimized || pc.tl.highlightID != old.ID || w.raised != 0 || selected != 0 || groups.highlightID != "" {
					t.Errorf("wrong window: child hidden=%t minimized=%t highlight=%q main selected=%d raised=%d highlight=%q", pc.sub.hidden, pc.sub.minimized, pc.tl.highlightID, selected, w.raised, groups.highlightID)
				}
			case "compact":
				if currentNavTab() != TabMessages || !compactShowChat || groups.highlightID != old.ID {
					t.Errorf("notification did not open the compact chat: tab=%v open=%v target=%q", currentNavTab(), compactShowChat, groups.highlightID)
				}
			case "loaded":
				if groups.pageOffset != 1 || groups.highlightID != old.ID {
					t.Errorf("loaded message: offset=%d highlight=%q", groups.pageOffset, groups.highlightID)
				}
			case "no_message":
				if selected != 1 || w.hidden || w.raised != 1 || groups.highlightID != "" {
					t.Errorf("ordinary activation: selected=%d raised=%d highlight=%q", selected, w.raised, groups.highlightID)
				}
			default:
				if !groups.detached || len(groups.page) == 0 || groups.page[0].ID != old.ID || groups.highlightID != old.ID {
					t.Errorf("message not on screen: detached=%t highlight=%q old page items=%d", groups.detached, groups.highlightID, len(groups.history))
				}
			}
		})
	}
}

func TestDesktopNotificationArchiveLookup(t *testing.T) {
	for _, tc := range []string{"main", "switch", "child", "child_closed", "child_client", "child_hidden"} {
		t.Run(tc, func(t *testing.T) {
			n, pc := preparedChildTransfer(t)
			offline := connectionDown.Swap(true)
			defer connectionDown.Store(offline)
			n.c, _ = newBoardTestClient(t, "100", func(_, _ string, _ map[string]any) (int, string) {
				t.Error("notification click must not request cloud history")
				return 500, "{}"
			})
			m := resetDesktopTestState(t)
			m.window = &mockWindowHost{}
			m.init(nil, &mockNotifyDriver{})
			defer m.shutdown()
			rec := activeNotifRecord{threadID: "23", msgID: "420"}
			child := tc != "main" && tc != "switch"
			if child {
				rec.threadID = pc.threadID
				pc.sub.minimized = true
			}
			old := transferViewMessage(rec.threadID.String(), rec.msgID, 1700000000000)
			if err := n.archive.flush([]record{{id: rec.threadID, msg: old}}); err != nil {
				t.Fatal(err)
			}
			m.activeNotifs["archived"] = rec
			if !m.handleNotificationClick("archived") {
				t.Fatal("could not activate notification")
			}
			n.wg.Wait()
			if child {
				if pc.search.jump == nil {
					t.Fatal("restoring child discarded pending notification lookup")
				}
				if tc == "child_closed" {
					pc.sub.closing = true
					defer func() { pc.sub.closing = false }()
				}
				if tc == "child_client" {
					n.c = nil
				}
				if tc == "child_hidden" {
					n.hidden.ready = false
				}
				pc.pollSearchJump()
				if tc != "child" {
					if pc.tl.highlightID != "" || pc.search.jump != nil {
						t.Fatal("retired window accepted old history result")
					}
				} else if pc.tl.highlightID != old.ID || !pc.tl.detached || pc.sub.minimized {
					t.Fatal("child did not open its own archived message")
				}
				if groups.highlightID != "" || groups.activeThreadID() != "23" {
					t.Fatal("child jump affected main window")
				}
				return
			}
			if sheet == nil || sheet.pending == nil {
				t.Fatal("missing local lookup")
			}
			if tc == "switch" {
				n.sequence++
			}
			if !sheet.poll() {
				t.Fatal("missing result")
			}
			if tc == "switch" {
				if groups.highlightID != "" {
					t.Fatal("late result changed another chat")
				}
			} else if groups.highlightID != old.ID || !groups.detached {
				t.Fatal("main window did not jump to persisted message")
			}
		})
	}
}

func TestDesktopNoFlashStopsPendingAttention(t *testing.T) {
	testSocialState(t)
	m := resetDesktopTestState(t)
	w := &mockWindowHost{}
	m.window = w
	m.init(&mockTrayBackend{}, nil)
	defer m.shutdown()
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("99", "sample", 2)
	installGroups(s, 1)
	online = &network{hidden: knownHiddenState()}
	now := time.Now()
	groups.rows[0].Unread = 1
	m.syncUnreadBadge(now)
	if !m.flashing {
		t.Fatal("fixture did not flash")
	}
	personal().Alerts.NoFlash = true
	m.syncUnreadBadge(now.Add(time.Second))
	if m.flashing || len(w.flashes) != 2 || w.flashes[1] != 0 {
		t.Errorf("pending flash did not stop: %v", w.flashes)
	}
}

func TestDesktopNotificationLatestJumpWins(t *testing.T) {
	for _, window := range []string{"main", "child"} {
		for _, order := range []string{"pin/notice", "notice/pin", "quote/notice", "notice/quote", "search/notice", "notice/search", "notice/notice"} {
			t.Run(window+"/"+order, func(t *testing.T) {
				a := pinnedClientJumpFixture(t)
				offline := connectionDown.Swap(true)
				defer connectionDown.Store(offline)
				m := resetDesktopTestState(t)
				m.window = &mockWindowHost{}
				m.init(nil, &mockNotifyDriver{})
				defer m.shutdown()
				first, second := oldPinnedMessage("401"), oldPinnedMessage("402")
				second.At, second.ClientID = 301, "802"
				if err := a.flush([]record{{id: "41", msg: first}, {id: "41", msg: second}}); err != nil {
					t.Fatal(err)
				}
				var pc *popoutChatWindow
				inWindow := func(fn func()) { fn() }
				prev := popoutChats
				popoutChats = nil
				defer func() { popoutChats = prev }()
				if window == "child" {
					pc = &popoutChatWindow{slot: 0, threadID: "41", sub: &sdlSubWindow{kind: subWinChat}}
					popoutChats = []*popoutChatWindow{pc}
					pc.search.open = true
					inWindow = func(fn func()) { withChildChatContext(pc, fn) }
				}
				run := func(action string, target inbox.Message) {
					t.Helper()
					if action == "notice" {
						m.activeNotifs[target.ID] = activeNotifRecord{threadID: "41", msgID: target.ID}
						if !m.handleNotificationClick(target.ID) {
							t.Fatal("activation failed")
						}
					} else {
						inWindow(func() {
							switch action {
							case "search":
								jumpInChatResult(0, "41", target.ID)
							case "quote":
								jumpToMessage(0, "41", target.ID, "")
							case "pin":
								jumpPinnedClient(0, "41", inbox.Message{ClientID: target.ClientID, UID: target.UID, Pinned: true})
							}
						})
					}
					online.wg.Wait()
					inWindow(func() {
						if (sheet == nil || sheet.pending == nil) && (pc == nil || pc.search.jump == nil) {
							t.Fatalf("no pending %s lookup", action)
						}
					})
				}
				older, newer, _ := strings.Cut(order, "/")
				// Both workers have finished before the UI polls either result.
				run(older, first)
				run(newer, second)
				if pc != nil {
					pc.pollSearchJump()
				}
				inWindow(func() {
					if sheet != nil {
						sheet.poll()
					}
					if groups.highlightID != second.ID || groups.pageOffset >= len(groups.page) || groups.page[groups.pageOffset].ID != second.ID {
						t.Errorf("wrong jump won: target=%s got=%q", second.ID, groups.highlightID)
					}
				})
				if pc != nil && (pc.search.jump != nil || groups.highlightID != "") {
					t.Fatal("child navigation leaked to main or left a superseded request")
				}
			})
		}
	}
}

func TestDesktopNotificationPreservesUnrelatedWork(t *testing.T) {
	for _, write := range []bool{false, true} {
		searchJumpFixture(t)
		m := resetDesktopTestState(t)
		m.window = &mockWindowHost{}
		d := newSheet("test", nil)
		ch := make(chan sheetReply, 1)
		canceled := false
		d.write, d.pending, d.cancel = write, ch, func() { canceled = true }
		m.activeNotifs["notice"] = activeNotifRecord{threadID: "42", msgID: "801"}
		m.handleNotificationClick("notice")
		if canceled || sheet != d || d.pending != ch || selected != 0 {
			t.Fatalf("interrupted unrelated sheet (write=%v)", write)
		}
		dismissSheet()
	}
}
