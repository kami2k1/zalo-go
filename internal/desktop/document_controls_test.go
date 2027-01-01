package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// Use only the physical rows as the reference. A count alone could miss
// one real message and one incorrectly displayed instruction.
func checkDocumentProjectionReadOnly(t *testing.T, a *archive, id model.ID) {
	t.Helper()
	type key struct{ mid, client string }
	real := make(map[string]key)
	commands := make(map[key]bool)
	envelopes, unconfirmed := 0, 0
	var before inbox.Message
	for {
		raw, e := a.rawDocumentProbePage(t.Context(), id, before)
		if e != nil {
			t.Fatal("read-only raw page unavailable")
		}
		if len(raw) == 0 {
			break
		}
		for _, m := range raw {
			x := m.Details()
			if x.Type.IsHistoryControl() {
				envelopes++
				if x.Type != model.MsgTypeDelete || !m.Self || m.UID != a.owner.String() && m.UID != "0" || x.PayloadOmitted {
					continue
				}
				var elems []docControlTarget
				if json.Unmarshal(x.Payload, &elems) != nil {
					continue
				}
				for _, v := range elems {
					if (v.Type == "1" || v.Type == "3") && (v.ActionType == "" || v.ActionType == "0") && (v.UIDFrom == "0" || v.UIDFrom == a.owner) &&
						(v.UIDTo == id || "u"+v.UIDTo == id) && validID(v.GlobalDelMsgID) && validID(v.ClientDelMsgID) && v.GlobalDelMsgID.String() != m.ID {
						commands[key{v.GlobalDelMsgID.String(), v.ClientDelMsgID.String()}] = true
					}
				}
				continue
			}
			k := key{mid: m.ID}
			if m.Self && (m.UID == "0" || m.UID == a.owner.String()) {
				k.client = m.ClientID
			}
			if _, ok := real[k.mid]; ok {
				t.Fatal("raw ID appeared twice")
			}
			real[k.mid] = k
		}
		if before.ID == raw[len(raw)-1].ID {
			t.Fatal("raw document cursor repeated")
		}
		before = raw[len(raw)-1]
	}
	original := len(real)
	before = inbox.Message{}
	visible := 0
	for {
		page, e := a.page(t.Context(), id, before)
		if e != nil {
			t.Fatal("document page unavailable")
		}
		if len(page) == 0 {
			break
		}
		for _, m := range page {
			k, ok := real[m.ID]
			if !ok {
				t.Fatal("undeclared or duplicate document on screen")
			}
			delete(real, m.ID)
			if commands[k] {
				t.Error("confirmed local deletion remained visible")
			}
			visible++
		}
		if before.ID == page[len(page)-1].ID {
			t.Fatal("visible document cursor repeated")
		}
		before = page[len(page)-1]
	}
	for _, k := range real {
		if !commands[k] {
			unconfirmed++
		}
	}
	t.Logf("documents raw=%d controls=%d confirmed_hidden=%d visible=%d unverified_hidden=%d", original+envelopes, envelopes, len(real)-unconfirmed, visible, unconfirmed)
	if unconfirmed != 0 {
		t.Error("hidden row lacks matching private deletion")
	}
}

func docDeleteEvent(mid int, payload string) model.Message {
	return model.Message{IDTo: "999", UIDFrom: "100", MsgID: model.ID(strconv.Itoa(mid)), CliMsgID: "77", TimestampMS: int64(mid), MsgType: model.MsgTypeDelete, RawContent: json.RawMessage(payload)}
}

const exactDocumentDelete = `[{"uidFrom":0,"uidTo":999,"globalDelMsgId":"51","clientDelMsgId":"77","type":1,"actionType":0}]`

func TestMyDocumentsExistingControlsAreViewOnlyAndReturnToLedger(t *testing.T) {
	root := t.TempDir()
	const id model.ID = "u999"
	a, e := openArchive(root, "100")
	if e != nil {
		t.Fatal(e)
	}
	a.Put(id, inbox.Message{ID: "50", At: 50, Self: true, UID: "100", ClientID: "76", Text: "visible"})
	a.Put(id, inbox.Message{ID: "51", At: 51, Self: true, UID: "100", ClientID: "77", Text: "private"})
	for i := 52; i <= 90; i++ {
		a.Put(id, inbox.FromModel(docDeleteEvent(i, exactDocumentDelete), id, true))
	}
	a.Put(id, inbox.Message{ID: "91", At: 91, Self: true, UID: "100", ClientID: "78", Text: "next"})
	a.Put(id, inbox.FromModel(docDeleteEvent(92, exactDocumentDelete), id, true))
	a.Put("u888", inbox.Message{ID: "51", At: 51, Self: true, UID: "100", ClientID: "77", Text: "another chat"})
	if a.Flush() != nil {
		t.Fatal("seed failed")
	}
	if err := a.writeSetting(deliveryStateKey, []deliveryRecord{
		{Thread: id, ClientID: "77", ServerID: "51", State: deliverySent},
		{Thread: id, ClientID: "77", ServerID: "92", State: deliverySeen},
	}); err != nil {
		t.Fatal(err)
	}
	for turn := 0; turn < 2; turn++ {
		if turn > 0 {
			a, e = openArchive(root, "100")
			if e != nil {
				t.Fatal(e)
			}
		}
		if err := a.prepareDocumentView(t.Context(), id, true); err != nil {
			t.Fatal(err)
		}
		checkDocumentProjectionReadOnly(t, a, id)
		p, e := a.windowLimit(t.Context(), id, inbox.Message{}, false, 2)
		if e != nil || len(p) != 2 || p[0].ID != "91" || p[1].ID != "50" {
			t.Fatal("wrong older order through hidden rows")
		}
		p, e = a.windowLimit(t.Context(), id, inbox.Message{ID: "49", At: 49}, true, 2)
		if e != nil || len(p) != 2 || p[0].ID != "91" || p[1].ID != "50" {
			t.Fatal("wrong newer order through hidden rows")
		}
		p, e = a.page(t.Context(), "u888", inbox.Message{})
		if e != nil || len(p) != 1 || p[0].ID != "51" {
			t.Fatal("other thread disappeared")
		}
		var n network
		n.archive = a
		if err := n.restoreOutbox(); err != nil || n.reconciledServerID(id, "77") != "51" {
			t.Fatal("control poisoned the delivery ledger")
		}
		var count int
		if a.db.QueryRow("SELECT count(*) FROM history WHERE thread=? AND hidden=0 AND body IS NOT NULL", a.tag(id.String())[:12]).Scan(&count) != nil || count != 43 {
			t.Fatalf("physical documents modified: %d", count)
		}
		s := inbox.NewPrivate()
		s.SetSendToMeID(id)
		if e = a.restoreDirectory(t.Context(), s); e != nil {
			t.Fatal(e)
		}
		rows, _, _ := s.Snapshot(nil, nil)
		idx := slices.IndexFunc(rows, func(r inbox.Row) bool { return r.ID == id })
		if idx < 0 || rows[idx].LastID != "91" {
			t.Error("sidebar selected a hidden control")
		}
		s.Close()
		if err := a.close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMyDocumentsControlMustProveExactScope(t *testing.T) {
	const id model.ID = "u999"
	for _, tc := range []struct {
		name, payload string
		want          bool
	}{
		{"verified", exactDocumentDelete, true},
		{"old-action-omitted", `[{"uidFrom":"100","uidTo":"999","globalDelMsgId":51,"clientDelMsgId":77,"type":3}]`, true},
		{"wrong-actor", `[{"uidFrom":"101","uidTo":"999","globalDelMsgId":51,"clientDelMsgId":77,"type":1}]`, false},
		{"wrong-destination", `[{"uidFrom":0,"uidTo":"888","globalDelMsgId":51,"clientDelMsgId":77,"type":1}]`, false},
		{"everyone", `[{"uidFrom":0,"uidTo":"999","globalDelMsgId":51,"clientDelMsgId":77,"type":1,"actionType":1}]`, false},
		{"boundary", `[{"uidFrom":0,"uidTo":"999","globalDelMsgId":51,"clientDelMsgId":77,"type":4}]`, false},
		{"missing-mid", `[{"uidFrom":0,"uidTo":"999","clientDelMsgId":77,"type":1}]`, false},
		{"split-evidence", `[{"uidFrom":0,"uidTo":999,"globalDelMsgId":51,"clientDelMsgId":78,"type":1},{"uidFrom":0,"uidTo":999,"globalDelMsgId":52,"clientDelMsgId":77,"type":1}]`, false},
		{"bad-target", `[{"uidFrom":0,"uidTo":"999","globalDelMsgId":-1,"clientDelMsgId":77,"type":1}]`, false},
		{"ambiguous", `[{"uidFrom":0,"uidTo":999,"globalDelMsgId":51,"clientDelMsgId":77,"type":1},{"uidFrom":0,"uidTo":999,"globalDelMsgId":51,"clientDelMsgId":78,"type":1}]`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := newDocumentControlIndex(id, "100")
			v.observe(docDeleteEvent(90, tc.payload))
			if v.hidden(id, "90", "77", "100", true) {
				t.Error("envelope ID used to hide a normal message")
			}
			if v.hidden(id, "51", "77", "100", true) != tc.want || v.hidden("u998", "51", "77", "100", true) || v.hidden(id, "51", "77", "101", false) || v.hidden(id, "51", "79", "100", true) {
				t.Error("incorrectly scoped private delete")
			}
		})
	}
}

func TestMyDocumentsLiveDeleteAndReplayedOriginal(t *testing.T) {
	const id model.ID = "u999"
	a, e := openArchive(t.TempDir(), "100")
	if e != nil {
		t.Fatal(e)
	}
	defer a.close()
	if err := a.prepareDocumentView(t.Context(), id, true); err != nil {
		t.Fatal(err)
	}
	s := inbox.NewPrivate()
	defer s.Close()
	c := newSyncP2Client(t, "100", "999", nil)
	defer s.Bind(c)()
	s.SetSink(a)
	defer s.SetSink(nil)
	send := func(mid int, client string) {
		before := s.Stats().Processed
		v := model.Message{MsgID: model.ID(fmt.Sprint(mid)), CliMsgID: client, UIDFrom: "100", IDTo: "999", MsgType: model.MsgTypeText, Content: "own", TimestampMS: int64(mid)}
		if e := c.Handle.Dispatch(context.Background(), event.Message{Message: v, IsSelf: true}); e != nil {
			t.Fatal(e)
		}
		waitUntil(t, 2*time.Second, func() bool { return s.Stats().Processed > before }, "missing incoming message")
	}
	send(50, "76")
	send(51, "77")
	ev := docDeleteEvent(60, exactDocumentDelete)
	if e := c.Handle.Dispatch(t.Context(), event.Message{Message: ev, IsSelf: true}); e != nil {
		t.Fatal(e)
	}
	waitUntil(t, 2*time.Second, func() bool {
		rows, _, _ := s.Snapshot(nil, nil)
		return a.documentEnvelope(id, "60") && len(rows) == 1 && rows[0].RecallVersion > 0
	}, "missing private deletion")
	send(51, "77")
	rows, _, _ := s.Snapshot(nil, nil)
	if len(rows) != 1 || rows[0].LastID != "50" || rows[0].Unread != 0 {
		t.Fatalf("did not restore previous preview, rows=%d", len(rows))
	}
	p, _, err := s.Page(0, -1, 20)
	if err != nil || len(p) != 1 || p[0].ID != "50" {
		t.Fatalf("live deleted original on page (%d)", len(p))
	}
	if a.Flush() != nil {
		t.Fatal("cannot flush")
	}
	cached, err := a.page(t.Context(), id, inbox.Message{})
	if err != nil || len(cached) != 1 || cached[0].ID != "50" {
		t.Fatal("hidden message restored from disk")
	}
}
