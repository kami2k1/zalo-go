package desktop

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestRestartCursorSkipsProvisionalHead(t *testing.T) {
	for _, source := range []string{"legacy", "directory", "checkpoint", "read"} {
		for _, temporary := range []string{"99999999999", "99999999999_000"} {
			t.Run(source+"/"+temporary, func(t *testing.T) {
				root := t.TempDir()
				a, err := openArchive(root, "100")
				if err != nil {
					t.Fatal(err)
				}
				prior := inbox.Message{ID: "500", ClientID: "1500", GlobalID: "9500", At: 500, UID: "12", Text: "actual"}
				temp := inbox.Message{ID: temporary, ClientID: "99999999999", GlobalID: temporary, At: 600, Self: true, Text: "from phone"}
				a.Put("51", prior)
				count := uint64(1)
				ref := inbox.UnreadReceipt{ReceiptInfo: inbox.ReceiptFromModel("51", unreadFixture("51", 500).Message), Cursor: prior.GlobalID}
				names := []storedThread{{ID: "51", Name: "Group", Last: temporary, Unread: count, Receipts: []inbox.UnreadReceipt{ref}}}
				switch source {
				case "legacy":
					a.Put("51", temp)
				case "directory":
					a.Put("51", temp)
					names = storedNames([]inbox.Row{{ID: "51", Name: "Group", LastID: temporary, LastClientID: temp.ClientID, LastGlobalID: temporary, Unread: count, UnreadReceipts: []inbox.UnreadReceipt{ref}}})
					if len(names) != 1 || names[0].Last != "" {
						t.Error("directory persisted a provisional delivery cursor")
					}
				default:
					names = nil
					state := inbox.UnreadCheckpoint{ID: "51", Head: temporary, Last: temporary, Count: 1, Receipts: []inbox.UnreadReceipt{ref}}
					if source == "read" {
						count = 0
						state.Count = 0
						state.Receipts = nil
						state.Read = temporary
					}
					a.PutWithUnread("51", temp, state)
				}
				if err := a.writeSetting(directoryKey, names); err != nil {
					t.Fatal(err)
				}
				if err := a.close(); err != nil {
					t.Fatal(err)
				}
				a, err = openArchive(root, "100")
				if err != nil {
					t.Fatal(err)
				}
				defer a.close()
				s := inbox.NewPrivate()
				defer s.Close()
				names, err = a.loadDirectoryCursors(s)
				if err != nil {
					t.Fatal(err)
				}
				if got := s.ReplayCursor("51"); got != "9500" {
					t.Errorf("replay=%q, want prior global ID", got)
				}
				for _, hydration := range []string{"before", "after"} {
					if hydration == "after" {
						if err := a.restoreDirectoryRows(t.Context(), s, names); err != nil {
							t.Fatal(err)
						}
					}
					snap := preloadLastMsgCursors(t.Context(), s, a)
					if snap.wire["51_1"] != "500" || snap.before("g51") != "9500" {
						t.Errorf("%s hydration: wire=%v local=%v", hydration, snap.wire, snap.local)
					}
				}
				cold := preloadSnapshot{ctx: t.Context(), archive: a, local: map[string]string{}}
				if got := cold.before("51"); got != "9500" {
					t.Errorf("outside the preload window got %q", got)
				}
				if s.Stats().Unread != count {
					t.Errorf("unread after restart=%d want %d", s.Stats().Unread, count)
				}
				s.Replay(unreadFixture("51", 500), "")
				s.Replay(unreadFixture("51", 501), "")
				if got := s.Stats().Unread; got != count+1 {
					t.Errorf("old page + new arrival: unread=%d want %d", got, count+1)
				}
			})
		}
	}
}

func TestRestartCursorWithoutVerifiedHistory(t *testing.T) {
	a, err := openArchive(t.TempDir(), "100")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	names := []storedThread{{ID: "51", Last: "998888888"}, {ID: "52", Last: "999_000"}, {ID: "53", Last: "922"}}
	a.Put("51", inbox.Message{ID: "998888888", ClientID: "998888888", At: 200})
	a.Put("52", inbox.Message{ID: "999_000", ClientID: "123", GlobalID: "999_000", At: 300})
	a.Put("53", inbox.Message{ID: "922", ClientID: "922", GlobalID: "1922", At: 400})
	if err := a.Flush(); err != nil {
		t.Fatal(err)
	}
	if err := a.writeSetting(directoryKey, names); err != nil {
		t.Fatal(err)
	}
	s := inbox.NewPrivate()
	defer s.Close()
	if err := a.restoreDirectory(t.Context(), s); err != nil {
		t.Fatal(err)
	}
	snap := preloadLastMsgCursors(t.Context(), s, a)
	for _, id := range []model.ID{"51", "52"} {
		if s.ReplayCursor(id) != "" || snap.before(id) != "" || snap.wire[formatPreloadCursorKey(id)] != "" {
			t.Errorf("invented cursor for group %s", id)
		}
	}
	if snap.wire["53_1"] != "922" || snap.before("53") != "1922" {
		t.Error("explicit global ID was not preserved")
	}
}

func TestRestartCursorBoundedLookbehindPreservesUnread(t *testing.T) {
	a, err := openArchive(t.TempDir(), "100")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	// Small read pools must not deadlock when an ambiguous head needs a second query.
	a.reader().SetMaxOpenConns(1)
	prior := inbox.Message{ID: "500", GlobalID: "9500", ClientID: "1500", At: 500, Text: "permanent", UID: "12"}
	for _, id := range []model.ID{"51", "52", "53", "54", "55"} {
		a.Put(id, prior)
	}
	for i := 0; i < maxCursorLookbehind+1; i++ {
		for _, id := range []model.ID{"51", "52"} {
			m := inbox.Message{ID: fmt.Sprintf("99000_%03d", i), At: int64(510 + i), Text: "temporary", Self: true}
			if id == "51" && i == maxCursorLookbehind {
				ref := inbox.UnreadReceipt{ReceiptInfo: inbox.ReceiptFromModel("51", unreadFixture("51", 500).Message), Cursor: "9500"}
				a.PutWithUnread(id, m, inbox.UnreadCheckpoint{ID: id, Head: m.ID, Last: m.ID, Count: 1, Receipts: []inbox.UnreadReceipt{ref}})
			} else {
				a.Put(id, m)
			}
		}
	}
	stale := inbox.Message{ID: "999999", ClientID: "999999", At: 600, Text: "legacy", Self: true}
	a.Put("53", stale)
	a.Put("53", inbox.Message{ID: "501", GlobalID: "9501", ClientID: "1501", At: 610, Text: "newer", UID: "12"})
	a.Put("54", stale)
	a.Forget("54", stale.ID)
	if err := a.Flush(); err != nil {
		t.Fatal(err)
	}
	names := []storedThread{{ID: "52", Last: fmt.Sprintf("99000_%03d", maxCursorLookbehind)}, {ID: "53", Last: stale.ID}, {ID: "54", Last: stale.ID}, {ID: "55", Last: "9500"}}
	if err := a.writeSetting(directoryKey, names); err != nil {
		t.Fatal(err)
	}
	s := inbox.NewPrivate()
	defer s.Close()
	if err := a.restoreDirectory(t.Context(), s); err != nil {
		t.Fatal(err)
	}
	if s.Stats().Unread != 1 {
		t.Errorf("lost verified unread receipt beyond the bounded history page")
	}
	if s.ReplayCursor("52") != "" {
		t.Error("an all-placeholder page cannot prove a boundary")
	}
	if s.ReplayCursor("53") != "9500" {
		t.Error("cursor advanced beyond the original saved preview")
	}
	if s.ReplayCursor("54") != "" {
		t.Error("hidden legacy placeholder returned as a replay cursor")
	}
	if s.ReplayCursor("55") != "9500" {
		t.Error("verified global-only legacy boundary lost")
	}
	snap := preloadLastMsgCursors(t.Context(), s, a)
	if snap.wire["52_1"] != "" || snap.before("52") != "" {
		t.Error("paged beyond the bounded history window")
	}
	if err := a.Flush(); err != nil {
		t.Fatal(err)
	}
}

func TestRestartCursorF5FillsGapBehindPhoneImport(t *testing.T) {
	testSocialState(t)
	a, err := openArchive(t.TempDir(), "100")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	a.Put("51", inbox.Message{ID: "500", GlobalID: "9500", ClientID: "1500", At: 500, UID: "12", Text: "old"})
	a.Put("51", inbox.Message{ID: "99999999999", GlobalID: "99999999999", ClientID: "99999999999", At: 600, Self: true, Text: "local"})
	if err := a.Flush(); err != nil {
		t.Fatal(err)
	}
	if err := a.writeSetting(directoryKey, []storedThread{{ID: "51", Last: "99999999999", Name: "group"}}); err != nil {
		t.Fatal(err)
	}
	s := inbox.NewPrivate()
	defer s.Close()
	s.SetSink(a)
	if err := a.restoreDirectory(t.Context(), s); err != nil {
		t.Fatal(err)
	}
	reads := 0
	c := newSyncP2Client(t, "100", "999", func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/api/preloadconvers/get-last-msgs":
			params := decryptSyncP2QueryParams(t, req)
			var byThread map[string]string
			if json.Unmarshal([]byte(fmt.Sprint(params["threadIdLocalMsgId"])), &byThread) != nil || byThread["51_1"] != "500" {
				t.Errorf("wrong request cursor %v", byThread)
			}
			return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"groupMsgs":[{"idTo":"51","msgId":"502","globalMsgId":"9502","cliMsgId":"1502","uidFrom":"12","msgType":"webchat","ts":800,"content":"latest"}]}}`), nil
		case "/api/preloadconvers/get-last-seen":
			return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"clearUnreadInfo":[]}}`), nil
		case "/api/cm/getrecentv2":
			reads++
			return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"groupId":"51","groupMsgs":[
                {"idTo":"51","msgId":"502","globalMsgId":"9502","cliMsgId":"1502","uidFrom":"12","msgType":"webchat","ts":800,"content":"latest"},
                {"idTo":"51","msgId":"501","globalMsgId":"9501","cliMsgId":"1501","uidFrom":"12","msgType":"webchat","ts":700,"content":"missing"},
                {"idTo":"51","msgId":"500","globalMsgId":"9500","cliMsgId":"1500","uidFrom":"12","msgType":"webchat","ts":500,"content":"old"}
            ],"lastMsgId":"9500","hasMore":false}}`), nil
		}
		t.Fatalf("unexpected API %s", req.URL.Path)
		return nil, fmt.Errorf("unexpected route")
	})
	n := &network{ctx: t.Context(), c: c, archive: a, isE2EEThread: func(model.ID) bool { return false }}
	defer n.close()
	if !n.reloadMessages(s, a, nil) || reads != 1 || s.Stats().Unread != 2 {
		t.Fatalf("F5 skipped the gap or counted duplicates: requests=%d unread=%d", reads, s.Stats().Unread)
	}
	if err := a.Flush(); err != nil {
		t.Fatal(err)
	}
	page, err := a.page(t.Context(), "51", inbox.Message{})
	if err != nil || len(page) != 4 || page[1].ID != "501" || page[2].ID != "99999999999" {
		t.Fatalf("wanted the complete page, rows=%d err=%v", len(page), err)
	}
}
