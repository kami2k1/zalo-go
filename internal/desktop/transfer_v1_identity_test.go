package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func v1FixtureEntry(id model.ID, uid, mid string) TransferMessageEntry {
	return TransferMessageEntry{ThreadID: id, Message: inbox.Message{ID: mid, ThreadID: id.String(), UID: uid, Self: uid == "11", Text: "fixture", At: 200}}
}

func TestV1MapOwnersSendersAndArchive(t *testing.T) {
	a, store, _, m, _ := openTestTransferSetup(t, "101")
	if err := a.writeSetting(hiddenKey, hiddenSnapshot{Threads: map[model.ID]bool{"305": true}}); err != nil {
		t.Fatal(err)
	}
	a.SaveMembership("304", true)
	lookups, lists := 0, 0
	c := newSyncP2Client(t, "101", "888", func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/group/getlg/v4":
			lists++
			return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"gridVerMap":{"g302":1,"304":1,"305":1}}}`), nil
		case "/api/znoise":
			lookups++
			params := decryptSyncP2QueryParams(t, r)
			userMap := map[int]string{11: "101", 22: "202", 33: "303", 44: "404", 55: "505"}
			groupMap := map[int]string{22: "g302", 23: "303", 24: "304", 25: "305", 26: "0"}
			var resp struct{ Fids, Gids []string }
			for _, k := range []string{"fids", "gids"} {
				items, _ := params[k].([]any)
				for _, v := range items {
					raw := int(v.(float64))
					if k == "gids" {
						resp.Gids = append(resp.Gids, groupMap[raw])
					} else {
						if userMap[raw] == "" {
							t.Errorf("sender in skipped group was looked up: %d", raw)
						}
						resp.Fids = append(resp.Fids, userMap[raw])
					}
				}
			}
			data, _ := json.Marshal(resp)
			return syncP2JSONResp(r, 200, `{"error_code":0,"data":`+string(data)+`}`), nil
		default:
			return nil, errors.New("unexpected V1 fixture route")
		}
	})
	m.api, m.sendToMeID, m.rawUID = NewZaloTransferAPI(c), "888", "11"
	mapBatch, err := m.v1IdentityMapper(t.Context(), "11", []model.ID{"u11", "u22", "g22", "g23", "g24", "g25", "g26", "u22"})
	if err != nil {
		t.Fatal(err)
	}
	batch := []TransferMessageEntry{
		v1FixtureEntry("u11", "11", "1"), v1FixtureEntry("u22", "22", "2"), v1FixtureEntry("g22", "33", "3"),
		v1FixtureEntry("g23", "90", "4"), v1FixtureEntry("g24", "91", "5"), v1FixtureEntry("g25", "92", "6"), v1FixtureEntry("g26", "93", "7"),
		{ThreadID: "u22", TTL: 1, Message: inbox.Message{ID: "8", Transient: true}}, {ThreadID: "g22", IsE2EE: true, Message: inbox.Message{ID: "9", Transient: true}},
	}
	batch[2].Message.Extra = inbox.Extra{Type: model.MsgTypeContact, Payload: json.RawMessage(`{"action":"recommened.user","params":"55","future":{"ok":true}}`),
		Mentions: []model.Mention{{UID: "-1"}, {UID: "44"}, {UID: "11"}}, Quote: &model.QuoteData{OwnerID: "22", GlobalMsgID: "707", Msg: "quote"}}.Encode()
	got, err := mapBatch(t.Context(), slices.Clone(batch))
	if err != nil || len(got) != 5 {
		t.Fatalf("mapped=%d err=%v", len(got), err)
	}
	if lists != 1 || lookups != 2 {
		t.Fatalf("membership=%d mapping=%d", lists, lookups)
	}
	for i, want := range []model.ID{"u888", "u202", "302", "u202", "302"} {
		if got[i].ThreadID != want || got[i].Message.ThreadID != want.String() {
			t.Fatalf("wrong destination at index %d", i)
		}
	}
	if !got[0].Message.Self || got[0].Message.UID != "101" || got[1].Message.Self || got[1].Message.UID != "202" || got[2].Message.UID != "303" || got[2].Message.Self {
		t.Fatal("sender mismatch")
	}
	x := got[2].Message.Details()
	if len(x.Mentions) != 3 || x.Mentions[0].UID != "-1" || x.Mentions[1].UID != "404" || x.Mentions[2].UID != "101" || x.Quote == nil || x.Quote.OwnerID != "202" || x.Quote.GlobalMsgID != "707" {
		t.Fatal("incorrect mention or quote mapping")
	}
	var card struct {
		Params string
		Future struct{ OK bool }
	}
	if json.Unmarshal(x.Payload, &card) != nil || card.Params != "505" || !card.Future.OK {
		t.Fatal("contact card lost identity or unrelated fields")
	}
	rep, err := store.ImportTransferBatch(t.Context(), a.owner, got, nil)
	if err != nil || rep.SkippedTTL != 1 || rep.SkippedE2EE != 1 {
		t.Fatalf("archive report=%+v err=%v", rep, err)
	}
	for _, id := range []model.ID{"u888", "u202", "302"} {
		p, e := a.page(t.Context(), id, inbox.Message{})
		if e != nil || len(p) != 1 || p[0].ThreadID != id.String() {
			t.Fatalf("history absent for %s", id)
		}
	}
	a.SaveMembership("302", true)
	again, err := mapBatch(t.Context(), slices.Clone(batch))
	if err != nil || len(again) != 3 || lists != 1 || lookups != 2 {
		t.Fatalf("stale membership or resolver cache: %d %v", len(again), err)
	}
}

func TestV1MapIdentityFailClosed(t *testing.T) {
	_, _, _, m, _ := openTestTransferSetup(t, "101")
	for _, tc := range []struct {
		name, resp string
		want       TransferErrorCode
	}{
		{"wrong owner", `{"fids":["909","202"]}`, TransferErrAccountMismatch},
		{"missing owner", `{"fids":["","202"]}`, TransferErrPartial},
		{"missing peer", `{"fids":["101",null]}`, TransferErrPartial},
		{"short response", `{"fids":["101"]}`, TransferErrPartial},
		{"alias to self", `{"fids":["101","101"]}`, TransferErrPartial},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newSyncP2Client(t, "101", "888", func(r *http.Request) (*http.Response, error) {
				if r.URL.Path != "/api/znoise" {
					return nil, errors.New("unexpected V1 fixture route")
				}
				return syncP2JSONResp(r, 200, fmt.Sprintf(`{"error_code":0,"data":%s}`, tc.resp)), nil
			})
			m.api, m.rawUID, m.sendToMeID = NewZaloTransferAPI(c), "11", "888"
			mapBatch, err := m.v1IdentityMapper(t.Context(), "11", []model.ID{"u22"})
			if mapBatch != nil || classifyTransferErr(err) != tc.want {
				t.Fatalf("unexpected error %v, want %v", err, tc.want)
			}
		})
	}
}

func TestV1IdentityRejectsStaleAccountAndUnknownRows(t *testing.T) {
	_, _, _, m, _ := openTestTransferSetup(t, "101")
	requests := 0
	c := newSyncP2Client(t, "101", "", func(r *http.Request) (*http.Response, error) {
		requests++
		if r.URL.Path != "/api/znoise" {
			return nil, errors.New("unexpected route")
		}
		input := decryptSyncP2QueryParams(t, r)
		fids, _ := input["fids"].([]any)
		if len(fids) == 2 {
			return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"fids":["101","202"]}}`), nil
		}
		if len(fids) == 1 && fids[0] == float64(11) {
			return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"fids":["101"]}}`), nil
		}
		return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"fids":[null]}}`), nil
	})
	m.api, m.rawUID = NewZaloTransferAPI(c), "11"
	if _, err := m.v1IdentityMapper(t.Context(), "12", []model.ID{"u22"}); !errors.Is(err, ErrTransferAccountMismatch) || requests != 0 {
		t.Fatal("misbound mobile session reached resolver")
	}
	if _, err := m.v1IdentityMapper(t.Context(), "11", []model.ID{"u02"}); classifyTransferErr(err) != TransferErrPartial || requests != 0 {
		t.Fatal("invalid raw ID reached resolver")
	}
	if _, err := m.v1IdentityMapper(t.Context(), "11", []model.ID{"u11"}); classifyTransferErr(err) != TransferErrPartial {
		t.Fatal("self thread guessed without account-specific send-to-me ID")
	}
	apply, err := m.v1IdentityMapper(t.Context(), "11", []model.ID{"u22"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	stop()
	if got, err := apply(ctx, []TransferMessageEntry{v1FixtureEntry("u22", "77", "1")}); !errors.Is(err, context.Canceled) || got != nil || requests != 2 {
		t.Fatal("cancelled mapper made a request")
	}
	for _, entry := range []TransferMessageEntry{v1FixtureEntry("u77", "22", "1"), v1FixtureEntry("u22", "77", "1")} {
		batch := []TransferMessageEntry{v1FixtureEntry("u22", "11", "2"), entry}
		if got, err := apply(t.Context(), batch); got != nil || classifyTransferErr(err) != TransferErrPartial || batch[0].ThreadID != "u22" {
			t.Fatal("failed batch leaked a partial mapping")
		}
	}
	if requests != 3 {
		t.Fatal("unexpected request count")
	}
}

type v1FixtureResolver struct {
	*mockTransferAPI
	requests int
}

func (r *v1FixtureResolver) ResolveMobileIDs(_ context.Context, users, groups []model.ID) ([]model.ID, []model.ID, error) {
	r.requests++
	values := map[model.ID]model.ID{
		"18446744073709551615": "101",
		"9007199254740993":     "9990000000000000001",
		"9007199254740994":     "9990000000000000002",
	}
	u, g := make([]model.ID, len(users)), make([]model.ID, len(groups))
	for i, id := range users {
		u[i] = values[id]
	}
	for i, id := range groups {
		if id == "9007199254740993" {
			g[i] = "12312312312312312313"
		}
	}
	return u, g, nil
}

func (r *v1FixtureResolver) V1Membership(context.Context) (map[model.ID]bool, error) {
	return map[model.ID]bool{"12312312312312312313": true}, nil
}

func TestV1IdentityLargeIDsAndTypedContactParamsOnly(t *testing.T) {
	_, _, api, m, _ := openTestTransferSetup(t, "101")
	fake := &v1FixtureResolver{mockTransferAPI: api}
	const rawSelf = model.ID("18446744073709551615")
	const rawFriend = model.ID("9007199254740993")
	const other = model.ID("9007199254740994")
	m.api, m.rawUID = fake, rawSelf
	apply, err := m.v1IdentityMapper(t.Context(), rawSelf, []model.ID{"u" + rawFriend, "g" + rawFriend})
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		rows := make([]TransferMessageEntry, 256)
		for i := range rows {
			rows[i] = v1FixtureEntry("g"+rawFriend, other.String(), "343")
		}
		rows[0] = v1FixtureEntry("u"+rawFriend, rawSelf.String(), "101")
		rows[0].Message.Self = false
		rows[1].Message.Self = true
		const payload = `{"action":"recommened.vip","params":9007199254740994,"future":"9007199254740994"}`
		rows[1].Message.Extra = inbox.Extra{Type: model.MsgTypeContact, Payload: json.RawMessage(payload)}.Encode()
		rows[2].Message.Extra = inbox.Extra{Type: model.MsgTypeText, Payload: json.RawMessage(payload)}.Encode()
		rows[3].Message.Extra = inbox.Extra{Type: model.MsgTypeContact, Payload: json.RawMessage(`{"action":"unknown","params":"9007199254740994"}`)}.Encode()
		rows[4].Message.Extra = inbox.Extra{Type: model.MsgTypeContact, Payload: json.RawMessage(`{"action":"recommened.user","params":"0","title":"test"}`)}.Encode()
		beforeText, beforeOther := rows[2].Message.Extra, rows[3].Message.Extra
		got, err := apply(t.Context(), rows)
		if err != nil || len(got) != len(rows) {
			t.Fatalf("mapping failed %v", err)
		}
		if &got[0] != &rows[0] {
			t.Fatal("unnecessarily copied the entire V1 message batch")
		}
		if !got[0].Message.Self || got[0].Message.UID != "101" || got[0].ThreadID != "u9990000000000000001" ||
			got[1].Message.Self || got[1].Message.UID != "9990000000000000002" || got[1].ThreadID != "12312312312312312313" {
			t.Fatal("lost precision or trusted unverified Self flag")
		}
		contact := string(got[1].Message.Details().Payload)
		if !strings.Contains(contact, `"params":"9990000000000000002"`) || !strings.Contains(contact, `"future":"9007199254740994"`) ||
			got[2].Message.Extra != beforeText || got[3].Message.Extra != beforeOther || strings.Contains(string(got[4].Message.Details().Payload), `"params"`) {
			t.Fatal("incorrect contact payload rewrite")
		}
	}
	if fake.requests != 2 {
		t.Fatalf("expected one owner lookup and one sender lookup, got %d calls", fake.requests)
	}
}
