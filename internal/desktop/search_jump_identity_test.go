package desktop

import (
	"context"
	"sync"
	"testing"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func searchJumpFixture(t *testing.T) {
	t.Helper()
	resetUITestState(t)
	testSocialState(t)
	timelineTestReset(t)
	oldFind, oldSearch := findText, searchInChat
	t.Cleanup(func() { findText, searchInChat = oldFind, oldSearch; resetInChatSearchState() })
	live, local, selected = true, nil, 0
	online = &network{ctx: t.Context(), wg: &sync.WaitGroup{}, current: "41", hidden: knownHiddenState()}
	people = []thread{{name: "A"}, {name: "B"}}
	groups = &groupView{rows: []inbox.Row{{ID: "41"}, {ID: "42"}}, page: []inbox.Message{{ID: "901", ThreadID: "41", Text: "A", At: 900}}}
}

func TestSearchJumpIdentityInLoadedPages(t *testing.T) {
	for _, fn := range []struct {
		name string
		jump func(int, model.ID, string, string)
	}{
		{"message", jumpMessage}, {"quote", jumpToMessage}, {"board", jumpBoardMessage},
	} {
		t.Run(fn.name, func(t *testing.T) {
			for _, tc := range []struct {
				name          string
				page, history []inbox.Message
				mid, want     string
			}{
				{"exact-first", []inbox.Message{{ID: "31", GlobalID: "90"}, {ID: "90", GlobalID: "101"}}, nil, "90", "90"},
				{"exact-older", []inbox.Message{{ID: "31", GlobalID: "90"}}, []inbox.Message{{ID: "90", GlobalID: "101"}}, "90", "90"},
				{"alias-unique", []inbox.Message{{ID: "31", GlobalID: "90"}}, nil, "90", "31"},
				{"alias-duplicate-copy", []inbox.Message{{ID: "31", GlobalID: "90"}}, []inbox.Message{{ID: "31", GlobalID: "90"}}, "90", "31"},
				{"alias-ambiguous", []inbox.Message{{ID: "31", GlobalID: "90"}}, []inbox.Message{{ID: "32", GlobalID: "90"}}, "90", ""},
				{"recalled-exact", []inbox.Message{{ID: "31", GlobalID: "90"}}, []inbox.Message{{ID: "90", Recalled: true}}, "90", ""},
				{"empty", []inbox.Message{{ID: "31"}}, []inbox.Message{{ID: "32"}}, "", ""},
				{"foreign", []inbox.Message{{ID: "90", ThreadID: "42"}}, nil, "90", ""},
				{"foreign-alias", []inbox.Message{{ID: "31", ThreadID: "42", GlobalID: "90"}}, nil, "90", ""},
				{"expired-copy", []inbox.Message{{ID: "31", GlobalID: "90"}}, []inbox.Message{{ID: "31", GlobalID: "90", Expired: true}}, "90", ""},
			} {
				t.Run(tc.name, func(t *testing.T) {
					searchJumpFixture(t)
					groups.page, groups.history = tc.page, tc.history
					fn.jump(0, "41", tc.mid, "")
					if groups.highlightID != tc.want || tc.want != "" && groups.page[groups.pageOffset].ID != tc.want {
						t.Errorf("opened %q, expected %q", groups.highlightID, tc.want)
					}
				})
			}
		})
	}
}

const searchJumpCloudPage = `{"error_code":0,"data":{"groupId":"42","groupMsgs":[{"msgId":"770","globalMsgId":"9001","idTo":"g42","uidFrom":"888","ts":2000,"msgType":"webchat","content":"result"}]}}`

func TestSearchJumpPrivateDelayedResult(t *testing.T) {
	for _, mode := range []string{"view", "owner", "rejoin", "left", "removed", "focus-refused", "ok"} {
		t.Run(mode, func(t *testing.T) {
			searchJumpFixture(t)
			online.c, _ = newBoardTestClient(t, "777", func(method, path string, params map[string]any) (int, string) {
				if path != "/api/cm/rgetv2" {
					t.Errorf("unexpected route %s", path)
					return 500, "{}"
				}
				return 200, searchJumpCloudPage
			})
			jumpToMessage(1, "42", "9001", "old snippet")
			d := sheet
			if d == nil || d.pending == nil {
				t.Fatal("missing lookup")
			}
			online.wg.Wait()
			switch mode {
			case "view":
				view := *groups
				groups = &view
			case "owner":
				online = &network{ctx: t.Context(), wg: &sync.WaitGroup{}, current: "41", hidden: knownHiddenState()}
			case "rejoin":
				online.membership.accept("42", true, 12)
			case "left":
				groups.rows[1].Left = true
			case "removed":
				groups.rows[1].Removed = true
			case "focus-refused":
				people = people[:1]
			}
			if !d.poll() {
				t.Fatal("missing callback")
			}
			if mode == "ok" {
				if selected != 1 || len(groups.page) != 1 || groups.page[0].ID != "770" || groups.highlightID != "770" || !groups.detached {
					t.Fatal("valid private jump failed")
				}
			} else if selected != 0 || len(groups.page) != 1 || groups.page[0].ID != "901" || groups.highlightID != "" || modalTitle != "" {
				t.Errorf("stale private jump replaced chat, slot=%d, highlight=%q", selected, groups.highlightID)
			}
		})
	}
}

func TestSearchJumpInChatDelayedResult(t *testing.T) {
	for _, mode := range []string{"left", "removed", "view", "rejoin", "new-sequence", "ok"} {
		t.Run(mode, func(t *testing.T) {
			searchJumpFixture(t)
			a, err := openArchive(t.TempDir(), "100")
			if err != nil {
				t.Fatal(err)
			}
			defer a.close()
			if err := a.flush([]record{{id: "41", msg: inbox.Message{ID: "501", ThreadID: "41", At: 500, Text: "needle"}}}); err != nil {
				t.Fatal(err)
			}
			online.archive = a
			searchInChat, findText = true, "needle"
			online.searchHistory(findText, 1)
			online.wg.Wait()
			switch mode {
			case "left":
				groups.rows[0].Left = true
			case "removed":
				groups.rows[0].Removed = true
			case "view":
				view := *groups
				groups = &view
			case "rejoin":
				online.membership.accept("41", true, 12)
			case "new-sequence":
				online.sequence++
			}
			if !online.pollSearch("41") || online.search != nil {
				t.Fatal("missing completion")
			}
			if mode == "ok" {
				if groups.highlightID != "501" || !groups.detached {
					t.Fatal("valid archive search not displayed")
				}
			} else if groups.highlightID != "" || groups.page[0].ID != "901" || groups.detached {
				t.Error("stale Find result replaced current page")
			}
		})
	}
}

func TestSearchJumpCloudScopeAndIdentity(t *testing.T) {
	for _, tc := range []struct{ name, raw, want string }{
		{"foreign-envelope", `{"error_code":0,"data":{"groupId":"43","groupMsgs":[{"msgId":"9001","idTo":"g42","uidFrom":"888","ts":2000,"msgType":"webchat","content":"wrong"}]}}`, ""},
		{"exact", `{"error_code":0,"data":{"groupId":"42","groupMsgs":[{"msgId":"770","globalMsgId":"9001","idTo":"g42","uidFrom":"888","ts":2000,"msgType":"webchat","content":"alias"},{"msgId":"9001","globalMsgId":"9010","idTo":"g42","uidFrom":"888","ts":1000,"msgType":"webchat","content":"exact"}]}}`, "9001"},
		{"ambiguous", `{"error_code":0,"data":{"groupId":"42","groupMsgs":[{"msgId":"770","globalMsgId":"9001","idTo":"g42","uidFrom":"888","ts":2000,"msgType":"webchat","content":"first"},{"msgId":"771","globalMsgId":"9001","idTo":"g42","uidFrom":"888","ts":1000,"msgType":"webchat","content":"second"}]}}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := newBoardTestClient(t, "777", func(method, path string, params map[string]any) (int, string) {
				if path != "/api/cm/rgetv2" {
					return 500, "{}"
				}
				return 200, tc.raw
			})
			page, i, ok := fetchOffPageMessages(context.Background(), c, "42", "9001")
			if (tc.want != "") != ok || ok && (i < 0 || i >= len(page) || page[i].ID != tc.want) {
				t.Errorf("mismatched jump for private quote, index=%d ok=%v", i, ok)
			}
			page, i, recalled, _ := fetchMissingMessagePage(context.Background(), c, "42", "9001")
			if (tc.want != "") != (i >= 0) || i >= 0 && (i >= len(page) || page[i].ID != tc.want || recalled) {
				t.Errorf("mismatched jump for pin, index=%d", i)
			}
		})
	}
}

func TestSearchJumpGlobalExactAndMissingResult(t *testing.T) {
	for _, mode := range []string{"exact", "missing", "deleted-while-opening", "cleared-while-opening", "slot-moved", "wrong-owner"} {
		t.Run(mode, func(t *testing.T) {
			searchJumpFixture(t)
			a, err := openArchive(t.TempDir(), "100")
			if err != nil {
				t.Fatal(err)
			}
			defer a.close()
			self := a.owner
			if mode == "wrong-owner" {
				self = "777"
			}
			online.c, _ = newBoardTestClient(t, self, func(method, path string, params map[string]any) (int, string) {
				t.Errorf("a local search result went to the network: %s", path)
				return 500, "{}"
			})
			online.archive = a
			recs := []record{{id: "41", msg: inbox.Message{ID: "90", ThreadID: "41", At: 400, GlobalID: "190", Text: "needle"}}, {id: "41", msg: inbox.Message{ID: "91", ThreadID: "41", At: 401, GlobalID: "90", Text: "unrelated"}}}
			if mode == "missing" {
				recs = recs[1:]
			}
			if err := a.flush(recs); err != nil {
				t.Fatal(err)
			}
			groups.page = []inbox.Message{{ID: "91", GlobalID: "90", ThreadID: "41", At: 401}}
			hit := globalSearchMsg{slot: 0, thread: "41", mid: "90", at: 400, excerpt: "old result"}
			if mode == "slot-moved" {
				hit.slot = 1
			}
			if mode == "deleted-while-opening" {
				s := inbox.NewPrivate()
				defer s.Close()
				s.Describe("41", "A", 5)
				groups.store = s
			}
			globalSearch.openMessage(hit)
			online.wg.Wait()
			if mode == "wrong-owner" {
				if sheet != nil || groups.highlightID != "" || groups.detached || groups.page[0].ID != "91" {
					t.Fatal("a search opened the previous account's archive")
				}
				return
			}
			d := sheet
			if d == nil || d.pending == nil {
				t.Fatal("search used a conflicting alias or a stale slot")
			}
			if mode == "deleted-while-opening" {
				groups.store.DeleteForMe("41", "90")
			}
			if mode == "cleared-while-opening" {
				if err := a.ClearHistoryThrough("41", inbox.DeletionBoundary{At: 400, ID: "90"}); err != nil {
					t.Fatal(err)
				}
			}
			if !d.poll() {
				t.Fatal("archive callback missing")
			}
			if mode == "exact" || mode == "slot-moved" {
				if groups.highlightID != "90" || groups.page[groups.pageOffset].ID != "90" {
					t.Fatalf("highlighted %q instead of exact ID", groups.highlightID)
				}
			} else if groups.highlightID != "" || modalTitle != "" || groups.page[0].ID != "91" {
				t.Error("missing result redisplayed a withdrawn message, stale excerpt or unrelated alias")
			}
		})
	}
}

func TestSearchJumpStaleResultList(t *testing.T) {
	for _, mode := range []string{"tab", "view", "slot-moved", "same", "store", "locked-row"} {
		t.Run(mode, func(t *testing.T) {
			searchJumpFixture(t)
			a, err := openArchive(t.TempDir(), "100")
			if err != nil {
				t.Fatal(err)
			}
			defer a.close()
			if err := a.flush([]record{{id: "41", msg: inbox.Message{ID: "90", ThreadID: "41", At: 400, Text: "needle"}}}); err != nil {
				t.Fatal(err)
			}
			online.archive = a
			gs := globalSearchState{active: true, tab: searchTabMessages}
			old := query
			defer func() { query = old; gs.stopLookup() }()
			query = "needle"
			gs.recompute(true)
			online.wg.Wait()
			switch mode {
			case "tab":
				gs.tab = searchTabContacts
			case "view":
				view := *groups
				groups = &view
			case "slot-moved":
				groups.rows[0], groups.rows[1] = groups.rows[1], groups.rows[0]
				people[0], people[1] = people[1], people[0]
			case "store":
				s := inbox.NewPrivate()
				defer s.Close()
				groups.store = s
			case "locked-row":
				online.hidden.snapshot.Threads["41"] = true
			}
			gs.poll()
			if mode == "same" || mode == "slot-moved" {
				if len(gs.messages) != 1 || gs.messages[0].thread != "41" || groups.rows[gs.messages[0].slot].ID != "41" || gs.messages[0].title != "A" {
					t.Fatal("results did not follow the requested conversation")
				}
			} else if len(gs.messages) > 0 || len(gs.files) > 0 || gs.asyncRunning {
				t.Error("old search result escaped to another tab or view")
			}
		})
	}
}

func TestSearchJumpLoadedHistoryDropsClearedNeighbours(t *testing.T) {
	searchJumpFixture(t)
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("41", "A", 5)
	groups.store = s
	groups.history = []inbox.Message{{ID: "9", ThreadID: "41", At: 500}, {ID: "8", ThreadID: "42", At: 490}, {ID: "7", ThreadID: "41", At: 480}}
	s.DeleteForMe("41", "9")
	jumpMessage(0, "41", "7", "")
	if groups.highlightID != "7" || groups.pageOffset != 0 || len(groups.page) != 1 || groups.page[0].ID != "7" {
		t.Fatal("stale history neighbours escaped a loaded jump")
	}
}

func TestSearchJumpPrivateCacheBound(t *testing.T) {
	searchJumpFixture(t)
	for j := range 7 {
		page := make([]inbox.Message, 50)
		for i := range page {
			page[i] = inbox.Message{ID: string(rune(1000 + j*50 + i)), ThreadID: "41", At: int64(j*50 + i + 1)}
		}
		applyMessageJump(&deskSheet{}, 0, "41", historyMatch{page: page, index: 15})
		if groups.highlightID != page[15].ID || len(groups.history) > 2*historyWindow {
			t.Fatalf("private history size=%d after page %d", len(groups.history), j)
		}
	}
}

func TestSearchJumpResolverFastPath(t *testing.T) {
	page := []inbox.Message{{ID: "777", ThreadID: "41", GlobalID: "999"}}
	hist := make([]inbox.Message, 2*historyWindow)
	hist[len(hist)-1] = inbox.Message{ID: "999", ThreadID: "41", GlobalID: "1000"}
	if allocs := testing.AllocsPerRun(100, func() {
		h := resolveJumpLocation("41", "999", page, hist, true)
		if !h.history || h.index != len(hist)-1 || h.rejected {
			panic("invalid target")
		}
	}); allocs != 0 {
		t.Errorf("loaded result ID scan allocates %.1f objects", allocs)
	}
}
