package desktop

import (
	"errors"
	"net/http"
	"sync"
	"testing"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestMyDocumentsHistoryStaysOnOldEndpoint(t *testing.T) {
	for _, tc := range []struct {
		name, first string
		wantCalls   int
	}{
		{"normal transition", `"lastMsgId":"9000","isOld":1,"hasMore":true`, 3},
		{"empty recent tier with old cursor", `"lastMsgId":"9000","isOld":1,"hasMore":false`, 3},
		{"no old cursor", `"lastMsgId":"0","isOld":1,"hasMore":false`, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, err := openArchive(t.TempDir(), "100")
			if err != nil {
				t.Fatal(err)
			}
			defer a.close()
			calls := 0
			c := newSyncP2Client(t, "100", "999", func(req *http.Request) (*http.Response, error) {
				calls++
				p := decryptSyncP2QueryParams(t, req)
				if p["groupId"] != "999" || p["isOA"] != float64(1) {
					return nil, errors.New("wrong My Documents destination")
				}
				switch {
				case calls == 1 && req.URL.Path == "/api/cm/getrecentv2":
					return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"groupId":"999","msgs":[],`+tc.first+`}}`), nil
				case calls == 2 && req.URL.Path == "/api/cm/getoldv2" && p["globalMsgId"] == "9000":
					// This old page omits the optional isOld flag.
					return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"groupId":"999","msgs":[],"lastMsgId":"8000","hasMore":true}}`), nil
				case calls == 3 && req.URL.Path == "/api/cm/getoldv2" && p["globalMsgId"] == "8000":
					return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"groupId":"999","msgs":[{"msgId":"7999","ts":500,"uidFrom":"0","idTo":"999","msgType":"webchat","content":"old note"}],"lastMsgId":"0","hasMore":false}}`), nil
				default:
					return nil, errors.New("unexpected cloud route or cursor: " + req.URL.Path)
				}
			})
			if err := a.syncDocumentHistory(t.Context(), c, true); err != nil {
				t.Fatalf("sync failed on call %d: %v", calls, err)
			}
			if calls != tc.wantCalls {
				t.Fatalf("got %d calls, want %d", calls, tc.wantCalls)
			}
			if tc.wantCalls == 3 {
				page, err := a.page(t.Context(), "u999", inbox.Message{})
				if err != nil || len(page) != 1 || page[0].ID != "7999" {
					t.Fatalf("lost old note: %v %v", page, err)
				}
			}
		})
	}
}

func TestMyDocumentsRecallUpdatesExistingGlobalAlias(t *testing.T) {
	const id model.ID = "u999"
	dir := t.TempDir()
	a, err := openArchive(dir, "100")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if a != nil {
			a.close()
		}
	}()
	a.SetCloudThread(id)
	// The phone may have the cloud ID as its primary key before PC sync.
	first := inbox.Message{ID: "800", GlobalID: "800", UID: "100", At: 100, Text: "phone copy"}
	second := inbox.Message{ID: "600", GlobalID: "800", UID: "100", At: 100, Text: "server copy"}
	other := inbox.Message{ID: "601", GlobalID: "801", UID: "200", At: 101, Text: "keep"}
	if err = a.flush([]record{{id: id, msg: first}, {id: id, msg: second}, {id: id, msg: other}, {id: "999", msg: second}}); err != nil {
		t.Fatal(err)
	}
	a.Forget(id, "800")
	if err = a.close(); err != nil {
		t.Fatal(err)
	}
	a, err = openArchive(dir, "100")
	if err != nil {
		t.Fatal(err)
	}
	if err = a.flush([]record{{id: id, msg: first}, {id: id, msg: second}}); err != nil {
		t.Fatal(err)
	}
	page, err := a.page(t.Context(), id, inbox.Message{})
	if err != nil || len(page) != 1 || page[0].ID != other.ID {
		t.Fatalf("recalled alias persisted after restart: %+v, %v", page, err)
	}
	if p, err := a.page(t.Context(), "999", inbox.Message{}); err != nil || len(p) != 1 || p[0].ID != second.ID {
		t.Fatalf("changed unrelated group: %+v, %v", p, err)
	}
}

func TestMyDocumentsOlderPageHonorsInFlightRemovals(t *testing.T) {
	const id model.ID = "u999"
	a, err := openArchive(t.TempDir(), "100")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	a.SetCloudThread(id)
	for _, m := range []inbox.Message{
		{ID: "11", GlobalID: "101", UID: "100", Self: true, At: 100, Text: "delete only for me"},
		{ID: "12", GlobalID: "102", UID: "100", Self: true, At: 110, Text: "recall by alias"},
		{ID: "13", GlobalID: "103", UID: "100", Self: true, At: 120, Text: "recall by original"},
		{ID: "14", GlobalID: "11", UID: "200", Sender: "Other", At: 130, Text: "unrelated sender"},
	} {
		a.Put(id, m)
	}
	if err = a.Flush(); err != nil {
		t.Fatal(err)
	}
	c := newSyncP2Client(t, "100", "999", func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != "/api/cm/getrecentv2" {
			return nil, errors.New("unexpected route: " + req.URL.Path)
		}
		// The local page is already in RAM when the removal commits.
		if err := a.flush([]record{{id: id, recall: true, msg: inbox.Message{ID: "11", At: 100, Recalled: true, DeletedForMe: true}}}); err != nil {
			return nil, err
		}
		return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"groupId":"999","msgs":[
			{"msgId":"99","uidFrom":"0","idTo":"999","msgType":"chat.undo","content":{"globalMsgId":"102"}},
			{"msgId":"98","uidFrom":"0","idTo":"999","msgType":"chat.undo","content":{"globalMsgId":"13"}}
		],"lastMsgId":"0","hasMore":false}}`), nil
	})
	r := fetchOlderDocumentsFixture(t, a, c)
	if !r.historyOK || len(r.history) != 3 {
		t.Fatalf("wrong visible page: %+v", r.history)
	}
	if r.history[0].ID != "14" || r.history[0].Text != "unrelated sender" {
		t.Fatalf("delete-for-me hit global ID collision: %+v", r.history[0])
	}
	for _, m := range r.history[1:] {
		if !m.Recalled || m.DeletedForMe || m.Text != "Tin nhắn đã thu hồi" {
			t.Fatalf("recalled content returned to timeline: %+v", m)
		}
	}
}

func fetchOlderDocumentsFixture(t *testing.T, a *archive, c *zalo.Client) syncResult {
	t.Helper()
	var wg sync.WaitGroup
	n := &network{ctx: t.Context(), c: c, archive: a, wg: &wg, ready: make(chan syncResult, 1), current: "u999", before: inbox.Message{ID: "200", At: 200}}
	n.fetch()
	wg.Wait()
	select {
	case result := <-n.ready:
		return result
	default:
		t.Fatal("missing older history response")
		return syncResult{}
	}
}

func TestMyDocumentsOlderPageCarriesUndoWithoutArchive(t *testing.T) {
	calls := 0
	c := newSyncP2Client(t, "100", "999", func(req *http.Request) (*http.Response, error) {
		calls++
		switch req.URL.Path {
		case "/api/cm/getrecentv2":
			return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"groupId":"999","msgs":[
				{"msgId":"199","uidFrom":"0","idTo":"999","msgType":"chat.undo","content":{"globalMsgId":"149"}}
			],"lastMsgId":"150","isOld":1,"hasMore":true}}`), nil
		case "/api/cm/getoldv2":
			return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"groupId":"999","msgs":[
				{"msgId":"49","globalMsgId":"149","ts":100,"uidFrom":"0","idTo":"999","msgType":"webchat","content":"stale body"}
			],"lastMsgId":"0","isOld":1,"hasMore":false}}`), nil
		default:
			return nil, errors.New("unexpected route")
		}
	})
	r := fetchOlderDocumentsFixture(t, nil, c)
	if calls != 2 || !r.historyOK || len(r.history) != 1 || !r.history[0].Recalled || r.history[0].Text != "Tin nhắn đã thu hồi" {
		t.Fatalf("cloud undo lost between pages: calls=%d page=%+v", calls, r.history)
	}
}

func TestMyDocumentsOlderPageStopsWithoutOldCursor(t *testing.T) {
	calls := 0
	c := newSyncP2Client(t, "100", "999", func(req *http.Request) (*http.Response, error) {
		calls++
		return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"groupId":"999","msgs":[],"lastMsgId":"0","isOld":1,"hasMore":false}}`), nil
	})
	r := fetchOlderDocumentsFixture(t, nil, c)
	if calls != 1 || !r.historyOK || len(r.history) != 0 {
		t.Fatalf("terminal page was fetched again: calls=%d result=%+v", calls, r)
	}
}

func TestMyDocumentsOlderPageEndsAfterDeletedOnlyResponse(t *testing.T) {
	a, err := openArchive(t.TempDir(), "100")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	a.Put("u999", inbox.Message{ID: "77", At: 77, Recalled: true, DeletedForMe: true})
	if err := a.Flush(); err != nil {
		t.Fatal(err)
	}
	c := newSyncP2Client(t, "100", "999", func(req *http.Request) (*http.Response, error) {
		return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"groupId":"999","msgs":[
			{"msgId":"77","ts":77,"uidFrom":"0","idTo":"999","msgType":"webchat","content":"deleted"}
		],"lastMsgId":"0","hasMore":false}}`), nil
	})
	r := fetchOlderDocumentsFixture(t, a, c)
	if !r.historyOK || len(r.history) != 0 {
		t.Fatalf("last deleted page treated as a failed fetch: %+v", r)
	}
}

func TestMyDocumentsOlderPageDropsLateHistoryAfterClear(t *testing.T) {
	const id model.ID = "u999"
	a, err := openArchive(t.TempDir(), "100")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	a.SetCloudThread(id)
	a.Put(id, inbox.Message{ID: "11", At: 100, Text: "cached before clear"})
	if err = a.Flush(); err != nil {
		t.Fatal(err)
	}
	c := newSyncP2Client(t, "100", "999", func(req *http.Request) (*http.Response, error) {
		if err := a.ClearHistoryThrough(id, inbox.DeletionBoundary{At: 150, ID: "150"}); err != nil {
			return nil, err
		}
		return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"groupId":"999","msgs":[
			{"msgId":"11","ts":100,"uidFrom":"0","idTo":"999","msgType":"webchat","content":"cleared"},
			{"msgId":"160","ts":160,"uidFrom":"0","idTo":"999","msgType":"webchat","content":"keep"}
		],"lastMsgId":"0","hasMore":false}}`), nil
	})
	r := fetchOlderDocumentsFixture(t, a, c)
	if !r.historyOK || len(r.history) != 1 || r.history[0].ID != "160" {
		t.Fatalf("late response returned cleared or blank rows: %+v", r.history)
	}
}
