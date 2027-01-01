package desktop

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestPopoutPinsMenuUsesChildVersionAndRefreshes(t *testing.T) {
	setupPopoutPins(t)
	var count atomic.Int32
	online.c, _ = newBoardTestClient(t, "100", func(method, path string, p map[string]any) (int, string) {
		if path != "/api/friendboard/list" || p["conversationId"] != "300" {
			t.Errorf("unexpected %s %+v", path, p)
		}
		return 200, popoutPinResponse(int(count.Add(1)) + 40)
	})
	pc := openPopoutChat("u300")
	drainPopoutPins(online)
	withChildChatContext(pc, func() {
		messageMenu(inbox.Message{ID: "90", ClientID: "44", UID: "300", Text: "body", Plain: true}, 260, 240)
		for _, it := range menuItems {
			if it.label == "Ghim tin nhắn" {
				it.action()
				if modalAction == nil {
					t.Fatal("no pin confirmation")
				}
				modalAction()
				return
			}
		}
		t.Fatal("missing pin command")
	})
	select {
	case op := <-online.requests:
		if op.version != 41 || op.id != "u300" || op.action != "pin" || online.version != 8 {
			t.Errorf("wrong operation: %s, %s, v=%d, parent=%d", op.id, op.action, op.version, online.version)
		}
		online.handleFinished(result{op: op}, true, groups.rows[0])
	default:
		t.Fatal("pin action missing")
	}
	drainPopoutPins(online)
	if len(pc.tl.board) != 1 || pc.tl.board[0].TopicID != "42" || online.sequence != 0 || groups.board[0].TopicID != "80" {
		t.Fatal("completed pin did not refresh only its own board")
	}
}

func TestPopoutPinsDelayedResultGuards(t *testing.T) {
	for _, mode := range []string{"account", "hidden", "left", "removed", "close", "switch", "newer"} {
		t.Run(mode, func(t *testing.T) {
			setupPopoutPins(t)
			n := online
			arrived, release := make(chan struct{}), make(chan struct{})
			var count atomic.Int32
			n.c = newSyncP2Client(t, "100", "999", func(req *http.Request) (*http.Response, error) {
				if count.Add(1) == 1 {
					close(arrived)
					select {
					case <-release:
					case <-req.Context().Done():
						return nil, req.Context().Err()
					}
					return syncP2JSONResp(req, 200, popoutPinResponse(9)), nil
				}
				return syncP2JSONResp(req, 200, popoutPinResponse(10)), nil
			})
			pc := openPopoutChat("u300")
			pc.comp.draft = "private draft"
			tickPopoutChatWindows(time.Now(), nil)
			select {
			case <-arrived:
			case <-time.After(2 * time.Second):
				close(release)
				n.wg.Wait()
				t.Fatal("missing independent GET")
			}
			var reopened *popoutChatWindow
			switch mode {
			case "account":
				online = &network{hidden: knownHiddenState(), drafts: map[model.ID]string{}}
			case "hidden":
				n.hidden.snapshot.Threads["u300"] = true
			case "left":
				groups.rows[pc.slot].Left = true
			case "removed":
				groups.rows[pc.slot].Removed = true
			case "close":
				closePopoutChat(pc)
				reopened = openPopoutChat("u300")
			case "switch":
				selected, n.current = 2, "51"
				groups.board = nil
			case "newer":
				for range 3 {
					handleBoardUpdate(event.BoardUpdate{Action: "pin_create", Raw: json.RawMessage(`{"conversationId":"300"}`)})
				}
			}
			close(release)
			n.wg.Wait()
			tickPopoutChatWindows(time.Now(), nil)
			if mode == "switch" {
				if len(pc.tl.board) != 1 || pc.tl.board[0].TopicID != "9" || len(groups.board) != 0 || n.current != "51" {
					t.Fatal("changed main selection lost or stole the child's result")
				}
				return
			}
			if len(pc.tl.board) != 0 {
				t.Fatal("obsolete result applied")
			}
			drainPopoutPins(n)
			switch mode {
			case "close", "newer":
				if mode == "close" {
					pc = reopened
				}
				if pc == nil || len(pc.tl.board) != 1 || pc.tl.board[0].TopicID != "10" || count.Load() != 2 {
					t.Fatal("late response raced with replacement snapshot")
				}
			default:
				if findPopoutChatByThreadID("u300") != nil {
					t.Fatal("inaccessible conversation left open")
				}
				if mode == "account" && len(online.drafts) != 0 {
					t.Fatal("previous window stored a draft in a new account")
				}
			}
		})
	}
}

func TestPopoutPinsMainRequestHandoff(t *testing.T) {
	for _, mode := range []string{"same", "switch", "fallback"} {
		t.Run(mode, func(t *testing.T) {
			setupPopoutPins(t)
			n := online
			var count atomic.Int32
			n.c, _ = newBoardTestClient(t, "100", func(method, path string, p map[string]any) (int, string) {
				if path != "/api/friendboard/list" || p["conversationId"] != "200" {
					t.Errorf("unexpected %s %+v", path, p)
				}
				count.Add(1)
				return 200, popoutPinResponse(29)
			})
			n.ready = make(chan syncResult, 3)
			n.hidden.next = time.Now().Add(time.Hour)
			n.version = 0
			groups.syncing = true
			groups.board = nil
			pc := openPopoutChat("u200")
			drainPopoutPins(n)
			if count.Load() != 0 {
				t.Fatal("duplicated main request")
			}
			if mode == "switch" {
				selected, n.current = 1, "u300"
				drainPopoutPins(n)
				if count.Load() != 1 || len(pc.tl.board) != 1 || pc.tl.board[0].TopicID != "29" || len(groups.board) != 0 {
					t.Fatal("child did not take over the cancelled parent request")
				}
				return
			}
			r := syncResult{id: "u200", seq: n.sequence, historyOK: true, pinsOK: mode == "same", board: []inbox.Message{{TopicID: "30"}}, version: 30}
			n.ready <- r
			n.tick()
			drainPopoutPins(n)
			want := "30"
			var calls int32
			if mode == "fallback" {
				want, calls = "29", 1
			}
			if count.Load() != calls || len(pc.tl.board) != 1 || pc.tl.board[0].TopicID != want || len(groups.board) != 1 || groups.board[0].TopicID != want {
				t.Fatalf("parent=%+v child=%+v calls=%d, expected topic %s in both views", groups.board, pc.tl.board, count.Load(), want)
			}
			pc.tl.board[0].TopicID = "private"
			if groups.board[0].TopicID != want {
				t.Fatal("shared backing array")
			}
		})
	}
}

func TestPopoutPinsKnownEmptySnapshotDoesNotRefetch(t *testing.T) {
	setupPopoutPins(t)
	n := online
	n.c, _ = newBoardTestClient(t, "100", func(method, path string, p map[string]any) (int, string) {
		t.Errorf("repeated known-empty board GET %s %+v", path, p)
		return 200, ""
	})
	board, version, ok := decodePins(json.RawMessage(`{"version":0,"data":[]}`))
	if !ok {
		t.Fatal("valid empty board rejected")
	}
	n.version, groups.board = version, board
	pc := openPopoutChat("u200")
	drainPopoutPins(n)
	if pc == nil || len(pc.tl.board) > 0 {
		t.Fatal("unexpected pins")
	}
}

func setupPopoutPins(t *testing.T) {
	t.Helper()
	resetMultiWinTestState(t)
	setupPinParity(t)
	boardClearCache()
	t.Cleanup(boardClearCache)
	installMockPopoutFactory(t, 810)
	groups.rows = append(groups.rows, inbox.Row{ID: "51"}, inbox.Row{ID: "u999", Direct: true}, inbox.Row{ID: "u7777", Direct: true, IsOA: true})
	people = append(people, thread{name: "Team"}, thread{name: "Doc"}, thread{name: "OA"})
	groups.board = []inbox.Message{{ID: "8", TopicID: "80", Text: "main", Pinned: true}}
	online.version = 8
	online.drafts = make(map[model.ID]string)
	t.Cleanup(closeAllPopoutChats)
}

func popoutPinResponse(version int) string {
	return fmt.Sprintf(`{"error_code":0,"data":{"version":%d,"data":[{"id":"%d","type":2,"params":{"global_msg_id":"100","title":"fixture"}}]}}`, version, version)
}

func drainPopoutPins(n *network) {
	tickPopoutChatWindows(time.Now(), nil)
	n.wg.Wait()
	tickPopoutChatWindows(time.Now(), nil)
}

func TestPopoutPinsIndependentSDL(t *testing.T) {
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
	online.current = "u42"
	groups.board = []inbox.Message{{ID: "501", TopicID: "41", Text: "Ghim một", Pinned: true}, {ID: "502", TopicID: "42", Text: "Ghim hai", Pinned: true}}
	pc := openPopoutChat("u42")
	if pc == nil || pc.sub == nil || pc.sub.renderer == 0 {
		t.Fatal("missing SDL popout")
	}
	if len(pc.tl.board) != 2 || pc.tl.board[0].TopicID != "41" {
		t.Fatalf("pins missing at first paint: %+v", pc.tl.board)
	}
	pc.sub.hidden, pc.sub.minimized, pc.sub.focused = false, false, true
	renderAllDirtySubWindows()
	if pc.tl.pinBodyRect.W == 0 || pc.tl.pinExpandRect.W == 0 || pc.hits.bannerStackRect.H == 0 {
		t.Fatal("popout did not render the two pins")
	}
	withChildChatContext(pc, func() { applyPinChange(0, true) })
	if len(pc.tl.board) != 1 || pc.tl.board[0].TopicID != "42" || len(groups.board) != 2 || groups.board[0].TopicID != "41" || groups.board[1].TopicID != "42" {
		t.Fatal("child reordering mutated parent backing array")
	}
}

func TestPopoutPinsPerThreadRoutingAndControls(t *testing.T) {
	setupPopoutPins(t)
	var group, direct, doc atomic.Int32
	online.c = newSyncP2Client(t, "100", "999", func(req *http.Request) (*http.Response, error) {
		p := decryptSyncP2QueryParams(t, req)
		var v int32
		switch {
		case req.URL.Path == "/api/friendboard/list" && p["conversationId"] == "300":
			v = 30 + direct.Add(1)
		case req.URL.Path == "/api/board/pin/list" && p["groupId"] == "51":
			v = 50 + group.Add(1)
		case req.URL.Path == "/api/friendboard/list" && p["conversationId"] == "999":
			v = 90 + doc.Add(1)
		default:
			t.Errorf("unexpected board GET: %s %+v", req.URL.Path, p)
		}
		return syncP2JSONResp(req, 200, popoutPinResponse(int(v))), nil
	})
	a, b, c, d, e := openPopoutChat("u200"), openPopoutChat("u300"), openPopoutChat("51"), openPopoutChat("u999"), openPopoutChat("u7777")
	if a == nil || b == nil || c == nil || d == nil || e == nil {
		t.Fatal("cannot create test windows")
	}
	for range 4 {
		drainPopoutPins(online)
	}
	expect := func(pc *popoutChatWindow, id string) {
		t.Helper()
		if len(pc.tl.board) != 1 || pc.tl.board[0].TopicID != id {
			t.Fatalf("%s pins=%+v, want topic %s", pc.threadID, pc.tl.board, id)
		}
	}
	expect(a, "80")
	expect(b, "31")
	expect(c, "51")
	expect(d, "91")
	if len(e.tl.board) != 0 || online.sequence != 0 || groups.board[0].TopicID != "80" {
		t.Fatal("OA or main was modified")
	}
	if handleBoardUpdate(event.BoardUpdate{Action: "pin_force_sync", Raw: json.RawMessage(`{}`)}) {
		t.Fatal("accepted malformed force sync")
	}
	for range 4 {
		if !handleBoardUpdate(event.BoardUpdate{Action: "pin_create", Raw: json.RawMessage(`{"conversationId":"300"}`)}) {
			t.Fatal("child pin invalidation skipped")
		}
	}
	handleBoardUpdate(event.BoardUpdate{Action: "pin_reorder", GroupID: "g51"})
	drainPopoutPins(online)
	expect(b, "32")
	expect(c, "52")
	expect(d, "91")
	if online.sequence != 0 {
		t.Fatal("child invalidation rescheduled main")
	}
	selected = 2
	online.current = "51"
	groups.board = nil
	if !handleBoardUpdate(event.BoardUpdate{Action: "pin_force_sync", Raw: json.RawMessage(`{"conversationIds":["300"]}`)}) {
		t.Fatal("group main ignored unrelated direct popout")
	}
	drainPopoutPins(online)
	expect(b, "33")
	expect(c, "52")
	expect(d, "91")
	closePopoutChat(a)
	handleBoardUpdate(event.BoardUpdate{Action: "pin_force_sync", Raw: json.RawMessage(`{"conversationIds":[] }`)})
	drainPopoutPins(online)
	expect(b, "34")
	expect(c, "52")
	expect(d, "92")
	if len(groups.board) != 0 || online.sequence != 0 || online.current != "51" {
		t.Fatal("popout invalidation changed parent selection")
	}
}

func TestPopoutPinsIgnoreInvalidOldClearEmpty(t *testing.T) {
	setupPopoutPins(t)
	var count atomic.Int32
	online.c, _ = newBoardTestClient(t, "100", func(method, path string, p map[string]any) (int, string) {
		switch count.Add(1) {
		case 1:
			return 200, popoutPinResponse(40)
		case 2:
			return 200, `{"error_code":0,"data":{"version":42}}`
		case 3:
			return 200, popoutPinResponse(39)
		case 4:
			return 200, `{"error_code":0,"data":{"version":43,"data":[]}}`
		}
		t.Errorf("unexpected request %v", p)
		return 200, ""
	})
	pc := openPopoutChat("u300")
	for i := 1; i <= 4; i++ {
		if i != 1 {
			handleBoardUpdate(event.BoardUpdate{Action: "pin_unpin", Raw: json.RawMessage(`{"conversationId":"300"}`)})
		}
		drainPopoutPins(online)
		if int(count.Load()) != i {
			t.Fatalf("expected %d requests, got %d", i, count.Load())
		}
		if i < 4 {
			if len(pc.tl.board) != 1 || pc.tl.board[0].TopicID != "40" {
				t.Fatalf("invalid snapshot replaced pins on response %d: %+v", i, pc.tl.board)
			}
			pc.tl.pinOpen = true
		} else if len(pc.tl.board) != 0 || pc.tl.pinOpen {
			t.Fatal("empty, newer snapshot did not close the popover")
		}
	}
}

func TestPopoutPinsMutationWhileMainElsewhere(t *testing.T) {
	setupPopoutPins(t)
	var removed atomic.Bool
	online.c, _ = newBoardTestClient(t, "100", func(method, path string, p map[string]any) (int, string) {
		if p["conversationId"] != "300" {
			t.Errorf("wrong peer: %+v", p)
		}
		switch path {
		case "/api/friendboard/list":
			if removed.Load() {
				return 200, `{"error_code":0,"data":{"version":9,"data":[]}}`
			}
			return 200, popoutPinResponse(8)
		case "/api/friendboard/multi_unpin":
			removed.Store(true)
			return 200, `{"error_code":0,"data":{"version":9}}`
		}
		t.Errorf("unexpected API %s", path)
		return 200, ""
	})
	pc := openPopoutChat("u300")
	drainPopoutPins(online)
	withChildChatContext(pc, func() { unpinPinnedTopic(pc.slot, 0) })
	online.wg.Wait()
	drainPopoutPins(online)
	if !removed.Load() || len(pc.tl.board) != 0 || len(groups.board) != 1 || groups.board[0].TopicID != "80" || online.sequence != 0 {
		t.Fatalf("child unpin was not applied independently, removed=%v child=%+v", removed.Load(), pc.tl.board)
	}
}

func TestPopoutPinsRefreshAfterTransfer(t *testing.T) {
	resetMultiWinTestState(t)
	installMockPopoutFactory(t, 810)
	a, _, _, mgr, _ := openTestTransferSetup(t, "100")
	n := transferViewFixture(t, a, mgr, "23")
	groups.store.DescribeFriend("300", "Friend", "")
	groups.refresh()
	var request atomic.Int32
	n.c, _ = newBoardTestClient(t, "100", func(method, path string, p map[string]any) (int, string) {
		if path != "/api/friendboard/list" || p["conversationId"] != "300" {
			t.Errorf("unexpected %s %+v", path, p)
		}
		return 200, popoutPinResponse(int(request.Add(1)))
	})
	pc := openPopoutChat(model.ID("u300"))
	if pc == nil {
		t.Fatal("missing child")
	}
	defer closePopoutChat(pc)
	drainPopoutPins(n)
	n.refreshTransferredHistory()
	nextTransferViewAction(t, n)()
	drainPopoutPins(n)
	if request.Load() != 2 || len(pc.tl.board) != 1 || pc.tl.board[0].TopicID != "2" || n.current != "23" {
		t.Fatalf("after phone sync: count=%d pins=%+v current=%s", request.Load(), pc.tl.board, n.current)
	}
}
