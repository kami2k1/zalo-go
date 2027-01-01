package desktop

import (
	"errors"
	"github.com/kami2k1/zalo-api/model"
	"net/http"
	"testing"
	"zalo-go/internal/inbox"
)

func TestMyDocumentsReconciliationResumesWithoutDuplicateNotes(t *testing.T) {
	a, store, _, _, _ := openTestTransferSetup(t, "100")
	const id model.ID = "u999"
	a.SetCloudThread(id)
	note := func(mid string, at int64, text string) TransferMessageEntry {
		return TransferMessageEntry{ThreadID: id, Message: inbox.Message{ID: mid, GlobalID: mid, ClientID: mid, UID: "100", Self: true, ThreadID: id.String(), Text: text, At: at}}
	}
	// A temporary ID is promoted only for the same sender, text and type.
	draft, other, deleted := note("12345", 1200, "sent"), note("12346", 1300, "keep"), note("8900", 980, "deleted")
	deleted.Message.Recalled = true
	if _, err := store.ImportTransferBatch(t.Context(), a.owner, []TransferMessageEntry{draft, other, deleted}, nil); err != nil {
		t.Fatal(err)
	}
	recent, old := 0, 0
	offline := true
	c := newSyncP2Client(t, "100", "999", func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/api/cm/getrecentv2":
			recent++
			return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"groupId":"999","msgs":[
   {"msgId":"9001","globalMsgId":"9001","cliMsgId":"12345","ts":1300,"uidFrom":"0","idTo":"0","msgType":"webchat","content":"sent"},
   {"msgId":"9002","globalMsgId":"9002","cliMsgId":"12346","ts":1350,"uidFrom":"0","idTo":"0","msgType":"webchat","content":"different"}
   ],"lastMsgId":"9000","isOld":1,"hasMore":true}}`), nil
		case "/api/cm/getoldv2":
			old++
			if offline {
				return nil, errors.New("offline")
			}
			return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"groupId":"999","msgs":[
    {"msgId":"8900","globalMsgId":"8900","cliMsgId":"7777","ts":980,"uidFrom":"0","idTo":"0","msgType":"webchat","content":"deleted"},
    {"msgId":"8700","globalMsgId":"8700","cliMsgId":"6666","ts":970,"uidFrom":"0","idTo":"0","msgType":"webchat","content":"older"}
    ],"lastMsgId":"0","isOld":1,"hasMore":false}}`), nil
		default:
			t.Fatalf("unexpected non-history call %s", req.URL.Path)
			return nil, errors.New("unexpected route")
		}
	})
	if err := a.syncDocumentHistory(t.Context(), c, true); err == nil {
		t.Fatal("unavailable old-history endpoint reported success")
	}
	if v, err := a.resumeDirectCloud(t.Context(), id); err != nil || v.mid != "9000" || !v.old {
		t.Fatalf("pending cursor=%+v err=%v", v, err)
	}
	offline = false
	if err := a.syncDocumentHistory(t.Context(), c, false); err != nil {
		t.Fatal(err)
	}
	completedCalls := old
	if err := a.syncDocumentHistory(t.Context(), c, false); err != nil || recent != 1 || old != completedCalls {
		t.Fatalf("unexpected replay after completion: %d %d %v", recent, old, err)
	}
	rows, err := a.page(t.Context(), id, inbox.Message{})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"9001": true, "9002": true, "12346": true, "8700": true}
	for _, row := range rows {
		if !want[row.ID] {
			t.Fatalf("duplicate or redacted row %q", row.ID)
		}
		delete(want, row.ID)
	}
	if len(want) != 0 {
		t.Fatalf("missing rows %v", want)
	}
}

func TestMyDocumentsTemporaryIDMustBeVerified(t *testing.T) {
	old := inbox.Message{ID: "1234", ClientID: "1234", UID: "100", Self: true, At: 1000, ThreadID: "u999", Text: "same"}
	remote := old
	remote.ID = "9876"
	remote.At += 500
	if !sameDocumentFallback(old, remote, "u999", "100") {
		t.Fatal("matching note not recognized")
	}
	for name, change := range map[string]func(*inbox.Message){
		"sender":            func(m *inbox.Message) { m.UID = "101" },
		"other chat":        func(m *inbox.Message) { m.ThreadID = "u998" },
		"not self":          func(m *inbox.Message) { m.Self = false },
		"older":             func(m *inbox.Message) { m.At += 120000 },
		"different content": func(m *inbox.Message) { m.Text = "edited" },
		"unrelated":         func(m *inbox.Message) { m.ClientID = "4567" },
		"redacted":          func(m *inbox.Message) { m.DeletedForMe = true },
		"ephemeral":         func(m *inbox.Message) { m.Transient = true },
	} {
		other := remote
		change(&other)
		if sameDocumentFallback(old, other, "u999", "100") {
			t.Fatalf("merged %s note", name)
		}
	}
}

func TestMyDocumentsJumpUsesSupportedDirectHistory(t *testing.T) {
	calls := 0
	c := newSyncP2Client(t, "100", "999", func(req *http.Request) (*http.Response, error) {
		calls++
		p := decryptSyncP2QueryParams(t, req)
		if req.URL.Path != "/api/cm/rgetv2" || p["groupId"] != "999" || p["isOA"] != float64(1) || p["globalMsgId"] != "501" || p["msgJump"] != float64(1) {
			t.Fatal("invalid My Documents range query")
		}
		return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"groupId":"999","msgs":[{"msgId":"500","globalMsgId":"501","idTo":"999","uidFrom":"0","ts":10000,"msgType":"webchat","content":"older note"}]}}`), nil
	})
	page, i, ok := fetchOffPageMessages(t.Context(), c, "u999", "501")
	if !ok || i != 0 || len(page) != 1 || page[i].ID != "500" || page[i].ThreadID != "u999" {
		t.Fatalf("missing note index=%d ok=%v", i, ok)
	}
	if _, _, ok = fetchOffPageMessages(t.Context(), c, "u111", "501"); ok || calls != 1 {
		t.Fatal("used cloud route for regular direct conversation")
	}
}

func TestMyDocumentsJumpUsesUniqueAliasAndRespectsDeletions(t *testing.T) {
	a, _, _, _, _ := openTestTransferSetup(t, "100")
	const id model.ID = "u999"
	entry := func(mid, global string) record {
		return record{id: id, msg: inbox.Message{ThreadID: id.String(), ID: mid, GlobalID: global, UID: "100", Self: true, Text: "note", At: 1500}}
	}
	if err := a.flush([]record{entry("1000", "2000")}); err != nil {
		t.Fatal(err)
	}
	r, err := a.around(t.Context(), id, "2000")
	if err != nil || r.page[r.index].ID != "1000" {
		t.Fatalf("alias not found: %v", err)
	}
	if err = a.flush([]record{entry("1001", "2000")}); err != nil {
		t.Fatal(err)
	}
	if _, err = a.around(t.Context(), id, "2000"); err == nil {
		t.Fatal("jumped to an ambiguous alias")
	}
	if err = a.flush([]record{entry("2000", "3000")}); err != nil {
		t.Fatal(err)
	}
	if r, err = a.around(t.Context(), id, "2000"); err != nil || r.page[r.index].ID != "2000" {
		t.Fatal("exact ID lost to alias")
	}
	if err = a.flush([]record{{id: id, recall: true, msg: inbox.Message{ID: "2000", At: 2000, Recalled: true, DeletedForMe: true}}}); err != nil {
		t.Fatal(err)
	}
	if _, err = a.around(t.Context(), id, "2000"); err == nil {
		t.Fatal("reopened a deleted message")
	}
}

func TestRepairLegacyAliasRecallNeverResurfaces(t *testing.T) {
	a, store, _, _, _ := openTestTransferSetup(t, "100")
	binding := phoneHistoryBinding{"ulegacy-phone", "u999"}
	rows := []TransferMessageEntry{
		{ThreadID: binding.current, Message: inbox.Message{ID: "500", At: 200, Recalled: true}},
		{ThreadID: binding.old, Message: inbox.Message{ID: "501", GlobalID: "500", At: 100, Text: "recalled"}},
	}
	if _, err := store.ImportTransferBatch(t.Context(), a.owner, rows, nil); err != nil {
		t.Fatal(err)
	}
	p, done, e := a.rebindPhonePage(t.Context(), binding, nil, 3)
	if e != nil || !done || p.Hidden != 1 || p.Moved != 0 {
		t.Fatalf("alias repair: %+v done=%v %v", p, done, e)
	}
	if page, e := a.page(t.Context(), binding.current, inbox.Message{}); e != nil || len(page) != 0 {
		t.Fatal("recall resurfaced")
	}
}
