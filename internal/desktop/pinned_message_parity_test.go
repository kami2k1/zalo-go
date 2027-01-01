package desktop

import (
	"encoding/json"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func setupPinParity(t *testing.T) {
	t.Helper()
	saveMenusTestState(t)
	oldOpen := pinOpen
	t.Cleanup(func() { pinOpen = oldOpen })
	local, live, selected = nil, true, 0
	W, H = 1280, 800
	groups = &groupView{rows: []inbox.Row{{ID: "u200", Direct: true}, {ID: "u300", Direct: true}}}
	people = []thread{{name: "An"}, {name: "Bình"}}
	online = &network{ctx: t.Context(), current: "u200", hidden: knownHiddenState(), requests: make(chan operation, 4), wg: &sync.WaitGroup{}}
}

func TestPinnedMessageBoardTypesAndZeroServerID(t *testing.T) {
	setupPinParity(t)
	raw := json.RawMessage(`{"version":"33","data":[
		{"id":"9007199254743991","type":2,"params":"{\"global_msg_id\":\"0\",\"client_msg_id\":\"501\",\"senderUid\":\"200\",\"title\":\"Trùng\"}"},
		{"id":"9007199254743991","type":3,"params":{"pollId":"9007199254743991","title":"Trùng"}},
		{"id":"66","type":0,"startTime":1893456000000,"params":{"title":"Hẹn"}},
		{"id":"67","type":0,"params":{"title":"Ghi chú"}},
		{"id":"68","type":1,"params":{"title":"Link"}}]}`)
	pins, version, ok := decodePins(raw)
	if !ok || version != 33 || len(pins) != 5 || pins[0].ID != "" || pins[0].ClientID != "501" || pins[0].UID != "200" {
		t.Fatalf("invalid pin snapshot %+v", pins)
	}
	for i, typ := range []int{topicKindMessage, topicKindPoll, topicKindReminder, topicKindNote, topicKindLink} {
		if got := pinnedTopicType(pins[i]); got != typ {
			t.Fatalf("pin %d type=%d want %d", i, got, typ)
		}
	}
	if pins[1].Card().PollID != "9007199254743991" || pins[2].Card().StartMS != 1893456000000 {
		t.Fatal("lost poll ID or reminder time")
	}
	groups.board = pins
	msg := inbox.Message{ID: "777", ClientID: "501", UID: "300", Plain: true, Text: "Trùng"}
	if messageWithPin(msg, groups.rows[0]).Pinned {
		t.Fatal("another sender reused the same client ID")
	}
	msg.UID = "200"
	if got := messageWithPin(msg, groups.rows[0]); !got.Pinned || got.TopicID != "9007199254743991" {
		t.Fatalf("pin did not resolve by client ID and sender %+v", got)
	}
	if messageWithPin(msg, groups.rows[1]).Pinned {
		t.Fatal("pin matched a different conversation")
	}
	for _, candidate := range []boardTopic{{ID: "9007199254743991", Kind: topicKindPoll, Title: "Trùng"}, {ID: "901", Kind: topicKindMessage, Title: "Trùng"}} {
		if matchesPinnedBoardTopic(pins[0], candidate) {
			t.Fatalf("unsafe match %+v", candidate)
		}
	}
}

func TestPinnedMessageBlocksCloudOAAndRestrictedGroup(t *testing.T) {
	setupPinParity(t)
	online.c = newMenusMockClient(t, func(req *http.Request) (*http.Response, error) {
		t.Errorf("forbidden pin reached %s", req.URL.Path)
		return menusJSONResp(req, `{"error_code":0,"data":{}}`), nil
	})
	m := inbox.Message{ID: "1001", UID: "777", ClientID: "11", Plain: true, Self: true, Text: "Tin"}
	for _, row := range []inbox.Row{
		{ID: "u999000", Direct: true}, {ID: "u0", Direct: true}, {ID: "u777", Direct: true},
		{ID: "u200", Direct: true, IsOA: true}, {ID: "u200", Direct: true, Blocked: true},
	} {
		groups.rows[0] = row
		messageMenu(m, 500, 400)
		if menusHasLabel("Ghim tin nhắn") || canManagePinnedTopics(row) {
			t.Fatalf("forbidden pin exposed for %+v", row)
		}
		stale := m
		stale.Pinned, stale.TopicID = true, "47"
		messageMenu(stale, 500, 400)
		if menusHasLabel("Bỏ ghim tin nhắn") || menusHasLabel("Quản lý ghim") {
			t.Fatalf("stale pin still exposed actions for %+v", row)
		}
		if _, err := pinBoardMessage(t.Context(), online.c, row, m, 0); err == nil {
			t.Fatal("direct blocked pin accepted")
		}
	}
	row := inbox.Row{ID: "42"}
	groups.rows[0] = row
	policy := threadPolicy{KnownGroup: true}
	policy.Setting.SetTopicOnly = 1
	for _, typ := range []model.MsgType{model.MsgTypeVoice, model.MsgTypeSticker, model.MsgTypeGIF} {
		m := makeTypedInboxMsg("110", "2", "200", false, 1, typ, "", map[string]any{"id": 102})
		if _, allowed := canPinMessage(m, row, policy, 2); allowed {
			t.Fatalf("restricted group allowed %s", typ)
		}
		if _, allowed := canPinMessage(m, row, threadPolicy{}, 2); !allowed {
			t.Fatalf("regular group blocked %s", typ)
		}
	}
}

func TestPinnedMessageNonTextUsesPCWireTypes(t *testing.T) {
	setupPinParity(t)
	client, calls := newBoardTestClient(t, "777", func(method, path string, params map[string]any) (int, string) {
		return 200, `{"error_code":0,"data":{"version":8}}`
	})
	online.c = client
	for i, tc := range []struct {
		kind    model.MsgType
		code    int
		payload map[string]any
	}{
		{model.MsgTypePhoto, 32, map[string]any{"thumbUrl": "https://cdn.zadn.vn/photo.jpeg", "title": "Mẫu"}},
		{model.MsgTypeFile, 46, map[string]any{"title": "a.pdf", "params": `{"fileSize":17}`}},
		{model.MsgTypeSticker, 36, map[string]any{"id": 177, "catId": 15, "type": 1}},
		{model.MsgTypeVoice, 31, map[string]any{"href": "https://cdn.zadn.vn/test.m4a"}},
		{model.MsgTypeGIF, 49, map[string]any{"thumb": "https://cdn.zadn.vn/image.gif"}},
		{model.MsgTypeVideo, 44, map[string]any{"thumbUrl": "https://cdn.zadn.vn/video.jpeg"}},
	} {
		m := makeTypedInboxMsg("9007199254743993", "59", "0", true, 1, tc.kind, "[Nội dung]", tc.payload)
		m.GlobalID = "991"
		row := inbox.Row{ID: "u200", Direct: true}
		if i%2 == 1 {
			row = inbox.Row{ID: "42"}
		}
		if _, err := perform(t.Context(), client, &operation{action: "pin", id: row.ID, direct: row.Direct, m: m, version: 7}); err != nil {
			t.Fatalf("pin %s: %v", tc.kind, err)
		}
		if len(*calls) != i+1 {
			t.Fatalf("pin %s made %d requests, want 1", tc.kind, len(*calls)-i)
		}
		call := (*calls)[len(*calls)-1]
		topic := call.Params
		if row.Direct {
			if call.Path != "/api/friendboard/create" || call.Params["conversationId"] != "200" || call.Params["version"] != float64(7) {
				t.Fatalf("direct route %+v", call)
			}
			topic = call.Params["topic"].(map[string]any)
		} else if call.Path != "/api/board/topic/createv2" || call.Params["grid"] != "42" {
			t.Fatalf("group route %+v", call)
		}
		p := boardObject([]byte(topic["params"].(string)))
		if boardNumber(p, "msg_type", 0) != int64(tc.code) || field(p, "global_msg_id") != m.ID || field(p, "client_msg_id") != "59" || field(p, "senderUid") != "777" || field(p, "title") == "[Nội dung]" {
			t.Fatalf("invalid params %s: %s", tc.kind, topic["params"])
		}
		if tc.kind == model.MsgTypeSticker && field(boardObject(p["extra"]), "id") != "177" {
			t.Fatal("missing sticker metadata")
		}
		if tc.kind == model.MsgTypeFile && field(boardObject(p["extra"]), "fileSize") != "17" {
			t.Fatal("missing file metadata")
		}
		if (tc.kind == model.MsgTypePhoto || tc.kind == model.MsgTypeGIF || tc.kind == model.MsgTypeVideo) && field(p, "thumb") == "" {
			t.Fatal("missing preview URL")
		}
	}
}

func TestPinnedMessageLateUnpinCannotTouchAnotherChat(t *testing.T) {
	for _, change := range []string{"thread", "reorder", "account"} {
		t.Run(change, func(t *testing.T) {
			setupPinParity(t)
			arrived := make(chan struct{})
			release := make(chan struct{})
			owner := online
			client, _ := newBoardTestClient(t, "777", func(method, path string, params map[string]any) (int, string) {
				switch path {
				case "/api/friendboard/list":
					return 200, `{"error_code":0,"data":{"version":8,"data":[{"id":"41","type":2,"params":{"global_msg_id":"1","title":"Trùng"}},{"id":"42","type":2,"params":{"global_msg_id":"2","title":"Trùng"}}]}}`
				case "/api/friendboard/multi_unpin":
					refs := params["topics"].([]any)
					if len(refs) != 1 || refs[0].(map[string]any)["topicId"] != "42" {
						t.Errorf("unpin touched wrong duplicate title: %+v", params)
					}
					close(arrived)
					<-release
				default:
					t.Errorf("unexpected request %s", path)
				}
				return 200, `{"error_code":0,"data":{"version":9}}`
			})
			owner.c = client
			groups.board = []inbox.Message{{ID: "1", TopicID: "41", Text: "Trùng"}, {ID: "2", TopicID: "42", Text: "Trùng"}}
			unpinPinnedTopic(0, 1)
			select {
			case <-arrived:
			case <-time.After(4 * time.Second):
				close(release)
				owner.wg.Wait()
				t.Fatal("no unpin")
			}
			switch change {
			case "thread":
				selected = 1
				groups.board = []inbox.Message{{ID: "4", TopicID: "41"}, {ID: "5", TopicID: "42"}}
			case "reorder":
				groups.board[0], groups.board[1] = groups.board[1], groups.board[0]
			case "account":
				online = &network{ctx: t.Context()}
			}
			close(release)
			owner.wg.Wait()
			if change == "reorder" {
				if len(groups.board) != 1 || groups.board[0].TopicID != "41" {
					t.Fatalf("stale index removed a different pin: %+v", groups.board)
				}
			} else if len(groups.board) != 2 || owner.sequence != 0 || toast != "" {
				t.Fatalf("late callback changed another chat: %+v, seq=%d, toast=%q", groups.board, owner.sequence, toast)
			}
		})
	}
}

func TestPinnedMessageOneOnOneControlRefresh(t *testing.T) {
	setupPinParity(t)
	boardClearCache()
	t.Cleanup(boardClearCache)
	for _, tc := range []struct {
		act, data string
		want      bool
	}{
		{"pin_create", `{"conversationId":"200","topic":{"id":"1","type":2}}`, true},
		{"pin_unpin", `{"data":{"conversationId":200,"topics":[{"topicId":"1","topicType":2}]}}`, true},
		{"pin_reorder", `{"conversationId":"300","topics":[]}`, false},
		{"pin_force_sync", `{"conversationIds":["300"]}`, false},
		{"pin_force_sync", `{"conversationIds":["200"]}`, true},
		{"pin_force_sync", `{"conversationIds":[],"version":5}`, true},
		{"pin_force_sync", `{}`, false},
	} {
		before := online.sequence
		got := handleBoardUpdate(event.BoardUpdate{Action: tc.act, Raw: json.RawMessage(tc.data)})
		if got != tc.want || (online.sequence != before) != tc.want || online.current != "u200" {
			t.Fatalf("%s %s = %v, want %v", tc.act, tc.data, got, tc.want)
		}
	}
}

func TestPinnedMessageMissingTopicNeverFallsBackToLabelOrIndex(t *testing.T) {
	setupPinParity(t)
	client, calls := newBoardTestClient(t, "777", func(method, path string, params map[string]any) (int, string) {
		if path != "/api/friendboard/list" {
			t.Errorf("unpin reached %s after topic disappeared", path)
		}
		return 200, `{"error_code":0,"data":{"version":8,"data":[{"id":"99","type":2,"params":{"global_msg_id":"7","title":"Trùng"}}]}}`
	})
	online.c = client
	groups.board = []inbox.Message{{ID: "1", TopicID: "41", Text: "Trùng"}}
	unpinPinnedTopic(0, 0)
	online.wg.Wait()
	if len(*calls) != 1 || len(groups.board) != 1 || toast != "Không thể bỏ ghim" {
		t.Fatalf("missing target was treated as success, calls=%d board=%+v toast=%q", len(*calls), groups.board, toast)
	}
}

func TestPinnedMessageRetryDoesNotReplaceMessageWithPoll(t *testing.T) {
	for _, action := range []string{"unpin", "reorder"} {
		t.Run(action, func(t *testing.T) {
			setupPinParity(t)
			client, calls := newBoardTestClient(t, "777", func(method, path string, params map[string]any) (int, string) {
				if path == "/api/friendboard/list" {
					return 200, `{"error_code":0,"data":{"version":12,"data":[{"id":"42","type":3,"params":{"pollId":"42","title":"Trùng"}},{"id":"41","type":2,"params":{"global_msg_id":"1","title":"Trùng"}}]}}`
				}
				return 200, `{"error_code":267,"error_message":"stale version"}`
			})
			online.c = client
			topics := []boardTopic{{ID: "41", Kind: topicKindMessage}, {ID: "42", Kind: topicKindMessage}}
			from, to, unpin := -1, -1, map[int]bool{1: true}
			if action == "reorder" {
				from, to, unpin = 1, 0, nil
			}
			err := executePinMutation(t.Context(), client, groups.rows[0], topics, 9, from, to, unpin)
			if !isBoardVersionError(err) || len(*calls) != 2 || (*calls)[1].Path != "/api/friendboard/list" {
				t.Fatalf("invalid retry after type change err=%v calls=%+v", err, *calls)
			}
		})
	}
}

func TestPinnedMessageConfirmationTracksTopicAndConversation(t *testing.T) {
	for _, change := range []string{"thread", "reorder", "account"} {
		t.Run(change, func(t *testing.T) {
			setupPinParity(t)
			live, online = false, nil
			groups.board = []inbox.Message{{ID: "1", TopicID: "41", Text: "Trùng"}, {ID: "2", TopicID: "42", Text: "Trùng"}}
			openPinnedTopicMenu(1, 500, 300)
			for _, it := range menuItems {
				if it.label == "Bỏ ghim" {
					it.action()
					break
				}
			}
			if modalAction == nil {
				t.Fatal("missing unpin confirmation")
			}
			switch change {
			case "thread":
				selected = 1
			case "reorder":
				groups.board[0], groups.board[1] = groups.board[1], groups.board[0]
			case "account":
				online = &network{ctx: t.Context()}
			}
			modalAction()
			if change == "reorder" {
				if len(groups.board) != 1 || groups.board[0].TopicID != "41" {
					t.Fatalf("wrong topic removed %+v", groups.board)
				}
			} else if len(groups.board) != 2 || toast != "" {
				t.Fatalf("stale confirmation changed another chat: %+v toast=%q", groups.board, toast)
			}
		})
	}
}

func TestPinnedMessageManagerSwitchBeforeConfirm(t *testing.T) {
	for _, change := range []string{"account", "thread", "slot"} {
		t.Run(change, func(t *testing.T) {
			setupPinParity(t)
			client, calls := newBoardTestClient(t, "777", func(method, path string, params map[string]any) (int, string) {
				t.Errorf("stale management operation reached %s", path)
				return 200, `{"error_code":0,"data":{}}`
			})
			online.c = client
			p := pinList{thread: "u200", owner: online, view: groups, version: 7, topics: []boardTopic{{ID: "41", Kind: topicKindMessage}}, selected: map[int]bool{0: true}}
			d := newSheet("Quản lý ghim", nil)
			p.unpinSelected(d, 0)
			if modalAction == nil {
				t.Fatal("missing management confirmation")
			}
			switch change {
			case "account":
				online = &network{ctx: t.Context(), wg: &sync.WaitGroup{}, c: client}
			case "thread":
				selected = 1
			case "slot":
				groups.rows[0], groups.rows[1] = groups.rows[1], groups.rows[0]
			}
			modalAction()
			online.wg.Wait()
			if d.pending != nil || len(*calls) != 0 {
				t.Fatal("stale management action submitted")
			}
		})
	}
}
