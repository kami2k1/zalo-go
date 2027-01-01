package desktop

import (
	"bytes"
	"encoding/json"
	"hash/maphash"
	"strings"
	"testing"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// Do not infer one control target from independent sets of IDs and authors.
// Keep each element and its envelope together until the final count. Nothing
// in this diagnostic changes a message or decides what the UI should hide.
type docTargetTuple struct {
	thread, actor, author, to, global, client, typ, action model.ID
	event                                                  string
	kind                                                   model.MsgType
}

type docTupleProbe struct {
	seen      map[docTargetTuple]uint8
	hidden    map[string]uint8
	residuals []docProbeRow
	seed      maphash.Seed
	details   map[docTargetTuple]docTupleDetails
}

type docTupleDetails struct {
	signature    uint64
	sharedClient uint8
}

type docTupleCounts struct {
	// Unique envelope elements, coalescing identical local and cloud copies.
	DeleteLocalElements, DeleteCloudElements, DeleteSharedElements               int
	UndoLocalElements, UndoCloudElements, UndoSharedElements                     int
	DeleteEveryoneElements, DeleteOffThread, DeleteActorOwner, DeleteAuthorOwner int
	DeleteTypeOne, DeleteTypeThree, DeleteTypeMissing, DeleteTypeOther           int
	DeleteActionOne, DeleteActionZero, DeleteActionMissing, DeleteActionOther    int
	DeleteBothIDs, DeleteGlobalOnly, DeleteClientOnly, DeleteNeitherID           int
	UndoBothIDs, UndoGlobalOnly, UndoClientOnly, UndoNeitherID                   int
	DeleteHiddenRecall, DeleteHiddenPrivate, UndoHiddenRecall, UndoHiddenPrivate int
	// Below, count each residual local history row once per condition, even
	// for duplicate envelopes or multiple paths through the same identifier.
	ResidualDeleteGlobal, ResidualUndoGlobal, ResidualDeleteEveryoneGlobal                                                 int
	ResidualDeleteSameClient, ResidualDeleteSameAuthor, ResidualDeleteOwner                                                int
	ResidualDeleteTypeOne, ResidualDeleteTypeThree, ResidualDeleteTypeUnknown                                              int
	ResidualDeleteActionOne, ResidualDeleteActionZero, ResidualDeleteActionMissing, ResidualDeleteActionOther              int
	ResidualDeleteLocalExact, ResidualDeleteCloudExact, ResidualDeleteSharedExact                                          int
	ResidualDeleteExactOriginal, ResidualDeleteExactAlias, ResidualDeleteAmbiguous                                         int
	ResidualDeleteFromOwner, ResidualDeleteToDocs, ResidualDeleteStrict                                                    int
	ResidualDeleteLedgerMissing, ResidualDeleteLedgerMatch, ResidualDeleteLedgerConflict, ResidualDeleteLedgerAmbiguous    int
	ResidualUndoExact, ResidualUndoClientAuthorOnly, ResidualNoControlID                                                   int
	ResidualDeleteSameEvent, ResidualDeleteDifferentEvent, ResidualDeleteOmittedVsZero                                     int
	ResidualDeleteOmittedLocal, ResidualDeleteOmittedCloud, ResidualDeleteOnlyActionVaries                                 int
	ResidualDeleteEnvelopeClientLocal, ResidualDeleteEnvelopeClientCloud, ResidualDeleteEnvelopeClientBoth                 int
	ResidualLedgerHasOriginal, ResidualLedgerHasEvent, ResidualLedgerOnlyOriginalAndEvent                                  int
	ResidualLedgerExtraIDs, ResidualLedgerNoExactPair, ResidualLedgerPairOmittedVsZero, ResidualLedgerPairOnlyActionVaries int
}

const (
	docTupleLocal uint8 = 1
	docTupleCloud uint8 = 2
	docTupleBoth        = docTupleLocal | docTupleCloud
)

func (p *docTupleProbe) observe(local bool, thread, owner model.ID, mid, sender, envelopeClient string, kind model.MsgType, v docControlTarget, raw json.RawMessage) {
	who := func(id model.ID) model.ID {
		if id == "0" {
			return owner
		}
		return id
	}
	t := docTargetTuple{thread: thread, event: mid, kind: kind, actor: who(model.ID(sender)), author: who(v.UIDFrom), to: who(v.UIDTo),
		global: v.GlobalDelMsgID, client: v.ClientDelMsgID, typ: v.Type, action: v.ActionType}
	if kind == model.MsgTypeUndo {
		t.global, t.client = v.GlobalMsgID, v.CliMsgID
		if t.author == "" {
			t.author = t.actor
		}
	}
	if p.seen == nil {
		p.seen = make(map[docTargetTuple]uint8)
		p.details = make(map[docTargetTuple]docTupleDetails)
		p.seed = maphash.MakeSeed()
	}
	src := docTupleCloud
	if local {
		src = docTupleLocal
	}
	p.seen[t] |= src
	if kind == inbox.MsgTypeDelete {
		d := p.details[t]
		if validID(t.client) && envelopeClient == t.client.String() {
			d.sharedClient |= src
		}
		// Compare the rest of this one array element, including unknown fields.
		// UseNumber preserves exact decimal IDs. Never retain raw account data.
		var data map[string]any
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		if dec.Decode(&data) == nil && data != nil {
			for k := range data {
				if strings.EqualFold(k, "actionType") {
					delete(data, k)
				}
			}
			if canonical, err := json.Marshal(data); err == nil {
				d.signature = maphash.Bytes(p.seed, canonical) | 1
			}
		}
		p.details[t] = d
	}
}

func (p *docTupleProbe) noteHidden(id string, recalled, deleted bool) {
	if !recalled && !deleted {
		return
	}
	if p.hidden == nil {
		p.hidden = make(map[string]uint8)
	}
	if recalled {
		p.hidden[id] |= 1
	}
	if deleted {
		p.hidden[id] |= 2
	}
}

func docInc(n *int, ok bool) {
	if ok {
		*n++
	}
}

func (p *docTupleProbe) counts(thread, owner model.ID, local docProbeIndex, ledger map[string]map[string]bool) (s docTupleCounts) {
	// Index once. Matching a residual must never rescan a large control log.
	byID := make(map[string][]docTargetTuple)
	byUndoClient := make(map[docProbeKey]bool)
	for t, src := range p.seen {
		global, client := validID(t.global), validID(t.client)
		scoped := t.thread == thread && docProbePeerOK(t.to, thread, owner) && docProbePeerOK(t.author, thread, owner) && docProbePeerOK(t.actor, thread, owner)
		hidden := p.hidden[t.global.String()]
		switch t.kind {
		case inbox.MsgTypeDelete:
			docInc(&s.DeleteLocalElements, src&docTupleLocal != 0)
			docInc(&s.DeleteCloudElements, src&docTupleCloud != 0)
			docInc(&s.DeleteSharedElements, src == docTupleBoth)
			docInc(&s.DeleteOffThread, !scoped)
			docInc(&s.DeleteActorOwner, t.actor == owner)
			docInc(&s.DeleteAuthorOwner, t.author == owner)
			switch t.typ {
			case "1":
				s.DeleteTypeOne++
			case "3":
				s.DeleteTypeThree++
			case "":
				s.DeleteTypeMissing++
			default:
				s.DeleteTypeOther++
			}
			switch t.action {
			case "0":
				s.DeleteActionZero++
			case "1":
				s.DeleteActionOne++
			case "":
				s.DeleteActionMissing++
			default:
				s.DeleteActionOther++
			}
			docInc(&s.DeleteBothIDs, global && client)
			docInc(&s.DeleteGlobalOnly, global && !client)
			docInc(&s.DeleteClientOnly, !global && client)
			docInc(&s.DeleteNeitherID, !global && !client)
			docInc(&s.DeleteHiddenRecall, scoped && hidden&1 != 0)
			docInc(&s.DeleteHiddenPrivate, scoped && hidden&2 != 0)
		case model.MsgTypeUndo:
			docInc(&s.UndoLocalElements, src&docTupleLocal != 0)
			docInc(&s.UndoCloudElements, src&docTupleCloud != 0)
			docInc(&s.UndoSharedElements, src == docTupleBoth)
			docInc(&s.UndoBothIDs, global && client)
			docInc(&s.UndoGlobalOnly, global && !client)
			docInc(&s.UndoClientOnly, !global && client)
			docInc(&s.UndoNeitherID, !global && !client)
			docInc(&s.UndoHiddenRecall, scoped && hidden&1 != 0)
			docInc(&s.UndoHiddenPrivate, scoped && hidden&2 != 0)
			if scoped && (t.global == "" || t.global == "0") && client && validID(t.author) {
				byUndoClient[docProbeKey{t.client.String(), t.author.String()}] = true
			}
		case inbox.MsgTypeDeleteAll:
			s.DeleteEveryoneElements++
		default:
			continue
		}
		if scoped && global {
			byID[t.global.String()] = append(byID[t.global.String()], t)
		}
	}
	for _, r := range p.residuals {
		marks := make(map[*int]bool)
		events := map[string]uint8{}
		mark := func(n *int, ok bool) {
			if ok && !marks[n] {
				*n++
				marks[n] = true
			}
		}
		mark(&s.ResidualUndoClientAuthorOnly, byUndoClient[r.key()])
		for _, mid := range []string{r.mid, r.global} {
			if mid == "" {
				continue
			}
			for _, t := range byID[mid] {
				sameClient := r.cli != "" && r.cli == t.client.String()
				sameAuthor := r.sender != "" && r.sender == t.author.String()
				switch t.kind {
				case model.MsgTypeUndo:
					mark(&s.ResidualUndoGlobal, true)
					mark(&s.ResidualUndoExact, sameClient && sameAuthor)
					continue
				case inbox.MsgTypeDeleteAll:
					mark(&s.ResidualDeleteEveryoneGlobal, true)
					continue
				}
				mark(&s.ResidualDeleteGlobal, true)
				mark(&s.ResidualDeleteSameClient, sameClient)
				mark(&s.ResidualDeleteSameAuthor, sameAuthor)
				if !sameClient || !sameAuthor {
					continue
				}
				src := p.seen[t]
				events[t.event] |= src
				mark(&s.ResidualDeleteSameEvent, events[t.event] == docTupleBoth)
				mark(&s.ResidualDeleteOwner, r.self)
				mark(&s.ResidualDeleteFromOwner, t.actor == owner)
				toDocs := t.to == thread || "u"+t.to.String() == thread.String()
				mark(&s.ResidualDeleteToDocs, toDocs)
				mark(&s.ResidualDeleteTypeOne, t.typ == "1")
				mark(&s.ResidualDeleteTypeThree, t.typ == "3")
				mark(&s.ResidualDeleteTypeUnknown, t.typ != "1" && t.typ != "3")
				mark(&s.ResidualDeleteActionZero, t.action == "0")
				mark(&s.ResidualDeleteActionOne, t.action == "1")
				mark(&s.ResidualDeleteActionMissing, t.action == "")
				mark(&s.ResidualDeleteActionOther, t.action != "" && t.action != "1" && t.action != "0")
				mark(&s.ResidualDeleteLocalExact, src&docTupleLocal != 0)
				mark(&s.ResidualDeleteCloudExact, src&docTupleCloud != 0)
				mark(&s.ResidualDeleteSharedExact, src == docTupleBoth)
				mark(&s.ResidualDeleteExactOriginal, mid == r.mid)
				mark(&s.ResidualDeleteExactAlias, mid == r.global)
				matches := len(local.aliases[mid])
				if _, ok := local.rows[mid]; ok {
					matches++
				}
				ambiguous := matches != 1 || len(local.keys[r.key()]) != 1 || local.clients[r.cli]
				mark(&s.ResidualDeleteAmbiguous, ambiguous)
				targets := ledger[r.cli]
				compatible := len(targets) == 0 || (len(targets) == 1 && (targets[r.mid] || targets[r.global]))
				mark(&s.ResidualDeleteLedgerMissing, len(targets) == 0)
				mark(&s.ResidualDeleteLedgerMatch, len(targets) == 1 && compatible)
				mark(&s.ResidualDeleteLedgerConflict, len(targets) == 1 && !compatible)
				mark(&s.ResidualDeleteLedgerAmbiguous, len(targets) > 1)
				// Diagnostics only. The original strict count retains
				// the wire action and treats every multi-ID ledger as ambiguous.
				pair := t.event != r.mid && len(targets) == 2 && targets[r.mid] && targets[t.event]
				mark(&s.ResidualLedgerHasOriginal, targets[r.mid])
				mark(&s.ResidualLedgerHasEvent, targets[t.event])
				mark(&s.ResidualLedgerOnlyOriginalAndEvent, pair)
				mark(&s.ResidualLedgerExtraIDs, len(targets) > 2)
				d := p.details[t]
				mark(&s.ResidualDeleteEnvelopeClientLocal, d.sharedClient&docTupleLocal != 0)
				mark(&s.ResidualDeleteEnvelopeClientCloud, d.sharedClient&docTupleCloud != 0)
				mark(&s.ResidualDeleteEnvelopeClientBoth, d.sharedClient == docTupleBoth)
				if src == docTupleLocal && (t.action == "" || t.action == "0") {
					other := t
					other.action = ""
					if t.action == "" {
						other.action = "0"
					}
					if p.seen[other] == docTupleCloud {
						mark(&s.ResidualDeleteOmittedVsZero, true)
						mark(&s.ResidualDeleteOmittedLocal, t.action == "")
						mark(&s.ResidualDeleteOmittedCloud, t.action == "0")
						peer := p.details[other]
						identical := d.signature != 0 && d.signature == peer.signature
						mark(&s.ResidualDeleteOnlyActionVaries, identical)
						mark(&s.ResidualDeleteEnvelopeClientBoth, d.sharedClient|peer.sharedClient == docTupleBoth)
						mark(&s.ResidualLedgerPairOmittedVsZero, pair)
						mark(&s.ResidualLedgerPairOnlyActionVaries, pair && identical)
					}
				}
				mark(&s.ResidualDeleteStrict, src == docTupleBoth && r.self && t.actor == owner && toDocs && validID(model.ID(t.event)) && t.event != mid &&
					(t.typ == "1" || t.typ == "3") && (t.action == "0" || t.action == "") && !ambiguous && compatible && p.hidden[mid] == 0 &&
					!inbox.IsProvisionalID(r.mid, r.cli, r.global))
			}
		}
		docInc(&s.ResidualDeleteDifferentEvent, marks[&s.ResidualDeleteLocalExact] && marks[&s.ResidualDeleteCloudExact] && !marks[&s.ResidualDeleteSameEvent])
		docInc(&s.ResidualLedgerNoExactPair, (marks[&s.ResidualDeleteLocalExact] || marks[&s.ResidualDeleteCloudExact]) && !marks[&s.ResidualLedgerOnlyOriginalAndEvent])
		docInc(&s.ResidualNoControlID, !marks[&s.ResidualDeleteGlobal] && !marks[&s.ResidualUndoGlobal] && !marks[&s.ResidualDeleteEveryoneGlobal])
	}
	return
}

func docTupleFixture(mid string, kind model.MsgType, raw string) inbox.Message {
	m := docProbeFixtureMessage(mid, "", "")
	m.Extra = inbox.Extra{Type: kind, Payload: json.RawMessage(raw)}.Encode()
	return m
}

func TestDocumentIdentityProbeTupleCannotMixElements(t *testing.T) {
	m := docProbeFixtureMessage
	// Separate source sets would incorrectly prove that all three attributes
	// match the same row, even though neither element describes that row.
	control := docTupleFixture("91", inbox.MsgTypeDelete, `[{"uidFrom":"999","uidTo":"101","globalDelMsgId":"11","clientDelMsgId":"71","type":"1"},{"uidFrom":"101","uidTo":"999","globalDelMsgId":"12","clientDelMsgId":"71","type":1}]`)
	r := runDocumentIdentityFixture(t.Context(), []inbox.Message{m("11", "", "71"), control}, []cloudBatch{{messages: []inbox.Message{control}}}, 8)
	if r.Complete != 1 || r.ResidualTargetID != 1 || r.ResidualTargetSenderClient != 1 || r.ResidualDeleteGlobal != 1 || r.ResidualDeleteSameClient != 1 || r.ResidualDeleteSameAuthor != 0 || r.ResidualDeleteSharedExact != 0 || r.ResidualDeleteStrict != 0 {
		t.Fatal("independent targets counted as one tuple")
	}
	assertDocumentProbeOnlyCounts(t, r)
}

func TestDocumentIdentityProbeTupleExactAgreement(t *testing.T) {
	m := docProbeFixtureMessage
	control := docTupleFixture("92", inbox.MsgTypeDelete, `[{"uidFrom":0,"uidTo":"999","globalDelMsgId":"111","clientDelMsgId":"71","type":1,"actionType":0},{"uidFrom":"101","uidTo":"999","globalDelMsgId":"12","clientDelMsgId":"72","type":3},{"uidFrom":"0","uidTo":"999","globalDelMsgId":"13","clientDelMsgId":"73","type":1,"actionType":1}]`)
	mirror := docTupleFixture("92", inbox.MsgTypeDelete, `[{"uidFrom":"101","uidTo":999,"globalDelMsgId":111,"clientDelMsgId":71,"type":"1","actionType":"0"},{"uidFrom":"101","uidTo":"999","globalDelMsgId":"12","clientDelMsgId":"72","type":3},{"uidFrom":"0","uidTo":"999","globalDelMsgId":"13","clientDelMsgId":"73","type":1,"actionType":1}]`)
	mirror.UID = "0"
	ledger := func(client, server string) deliveryRecord {
		return deliveryRecord{Thread: "u999", ClientID: client, ServerID: model.ID(server), State: deliverySent}
	}
	r := runDocumentIdentityFixture(t.Context(), []inbox.Message{m("11", "111", "71"), m("12", "", "72"), m("13", "", "73"), m("14", "", "74"), control},
		[]cloudBatch{{messages: []inbox.Message{mirror}}}, 8, ledger("71", "111"), ledger("72", "300"))
	if r.Complete != 1 || r.DeleteSharedElements != 3 || r.DeleteBothIDs != 3 || r.ResidualDeleteSharedExact != 3 || r.ResidualDeleteOwner != 3 ||
		r.ResidualDeleteExactOriginal != 2 || r.ResidualDeleteExactAlias != 1 || r.ResidualDeleteTypeOne != 2 || r.ResidualDeleteTypeThree != 1 ||
		r.ResidualDeleteLedgerMatch != 1 || r.ResidualDeleteLedgerMissing != 1 || r.ResidualDeleteLedgerConflict != 1 || r.ResidualDeleteStrict != 1 ||
		r.ResidualDeleteActionZero != 1 || r.ResidualDeleteActionMissing != 1 || r.ResidualDeleteActionOne != 1 || r.ResidualNoControlID != 1 {
		t.Fatal("paired control evidence, action or ledger classified incorrectly")
	}
	assertDocumentProbeOnlyCounts(t, r)
}

func TestDocumentIdentityProbeTupleDifferentActorsOrEvents(t *testing.T) {
	control := func(event string) inbox.Message {
		return docTupleFixture(event, inbox.MsgTypeDelete, `[{"uidFrom":0,"uidTo":"999","globalDelMsgId":"11","clientDelMsgId":"71","type":1,"actionType":0}]`)
	}
	m := docProbeFixtureMessage("11", "", "71")
	c := control("91")
	for _, name := range []string{"different event", "different actor", "different action", "missing source", "foreign thread", "duplicate client", "duplicate global", "ambiguous ledger", "provisional"} {
		t.Run(name, func(t *testing.T) {
			left, right := []inbox.Message{m, c}, []inbox.Message{c}
			var ledger []deliveryRecord
			switch name {
			case "different event":
				right[0] = control("92")
			case "different actor":
				right[0].UID, right[0].Self = "999", false
			case "different action":
				right[0] = docTupleFixture("91", inbox.MsgTypeDelete, `[{"uidFrom":0,"uidTo":"999","globalDelMsgId":"11","clientDelMsgId":"71","type":1,"actionType":1}]`)
			case "missing source":
				right = nil
			case "foreign thread":
				right[0] = docTupleFixture("91", inbox.MsgTypeDelete, `[{"uidFrom":0,"uidTo":"555","globalDelMsgId":"11","clientDelMsgId":"71","type":1,"actionType":0}]`)
			case "duplicate client":
				left = append(left, docProbeFixtureMessage("18", "", "71"))
			case "duplicate global":
				left = append(left, docProbeFixtureMessage("19", "11", "78"))
			case "ambiguous ledger":
				ledger = []deliveryRecord{{Thread: "u999", ClientID: "71", ServerID: "11", State: deliverySent}, {Thread: "u999", ClientID: "71", ServerID: "19", State: deliverySent}}
			case "provisional":
				left[0].ID, left[0].GlobalID = "11_001", "11"
			}
			r := runDocumentIdentityFixture(t.Context(), left, []cloudBatch{{messages: right}}, 8, ledger...)
			if r.Complete != 1 || r.ResidualDeleteStrict != 0 {
				t.Fatal("inconsistent evidence counted as strict agreement")
			}
			assertDocumentProbeOnlyCounts(t, r)
		})
	}
}

func TestDocumentIdentityProbeTupleOmittedActionAndLedgerPair(t *testing.T) {
	row := docProbeFixtureMessage("11", "", "71")
	entry := func(event, raw string) inbox.Message {
		v := docTupleFixture(event, inbox.MsgTypeDelete, raw)
		v.ClientID = "71"
		return v
	}
	noAction := entry("91", `[{"type":1,"uidFrom":"0","uidTo":"999","globalDelMsgId":"11","clientDelMsgId":"71","nonce":9876543210123456789}]`)
	actionZero := entry("91", `[{"uidFrom":"0","uidTo":"999","globalDelMsgId":"11","clientDelMsgId":"71","type":1,"actionType":0,"nonce":9876543210123456789}]`)
	ledger := func(server string) deliveryRecord {
		return deliveryRecord{Thread: "u999", ClientID: "71", ServerID: model.ID(server), State: deliverySent}
	}
	for _, tc := range []string{"missing locally", "missing remotely", "unknown field differs", "different event", "different ledger", "extra ledger", "other action"} {
		t.Run(tc, func(t *testing.T) {
			left, right := noAction, actionZero
			records := []deliveryRecord{ledger("11"), ledger("91")}
			switch tc {
			case "missing remotely":
				left, right = right, left
			case "unknown field differs":
				right.Extra = strings.Replace(right.Extra, "9876543210123456789", "9876543210123456790", 1)
			case "different event":
				right.ID = "92"
			case "different ledger":
				records[1] = ledger("90")
			case "extra ledger":
				records = append(records, ledger("92"))
			case "other action":
				right.Extra = strings.Replace(right.Extra, `"actionType":0`, `"actionType":1`, 1)
			}
			r := runDocumentIdentityFixture(t.Context(), []inbox.Message{row, left}, []cloudBatch{{messages: []inbox.Message{right}}}, 8, records...)
			sameEvent := tc != "different event"
			sameTuple := sameEvent && tc != "other action"
			sameData := sameTuple && tc != "unknown field differs"
			pair := tc != "different ledger" && tc != "extra ledger"
			if r.Complete != 1 || r.ResidualDeleteStrict != 0 || r.ResidualDeleteSharedExact != 0 || r.ResidualDeleteLedgerAmbiguous != 1 ||
				(r.ResidualDeleteSameEvent == 1) != sameEvent || (r.ResidualDeleteDifferentEvent == 1) == sameEvent ||
				(r.ResidualDeleteOmittedVsZero == 1) != sameTuple || (r.ResidualDeleteOnlyActionVaries == 1) != sameData ||
				(r.ResidualDeleteOmittedLocal == 1) != (sameTuple && tc != "missing remotely") || (r.ResidualDeleteOmittedCloud == 1) != (tc == "missing remotely") ||
				r.ResidualLedgerHasOriginal != 1 || (r.ResidualLedgerHasEvent == 1) != (tc != "different ledger") ||
				(r.ResidualLedgerOnlyOriginalAndEvent == 1) != pair || (r.ResidualLedgerNoExactPair == 1) == pair ||
				(r.ResidualLedgerExtraIDs == 1) != (tc == "extra ledger") || (r.ResidualLedgerPairOmittedVsZero == 1) != (sameTuple && pair) ||
				(r.ResidualLedgerPairOnlyActionVaries == 1) != (sameData && pair) || (r.ResidualDeleteEnvelopeClientBoth == 1) != sameTuple {
				t.Fatal("different event, action, payload or ledger accepted as identical")
			}
			assertDocumentProbeOnlyCounts(t, r)
		})
	}
}

func TestDocumentIdentityProbeTupleUndoAndScope(t *testing.T) {
	m := docProbeFixtureMessage
	u := docTupleFixture("91", model.MsgTypeUndo, `{"globalMsgId":"11","cliMsgId":"71"}`)
	u2 := docTupleFixture("92", model.MsgTypeUndo, `{"globalMsgId":"0","cliMsgId":"72"}`)
	action := docTupleFixture("93", inbox.MsgTypeDeleteAll, `{"globalDelMsgId":"13","clientDelMsgId":"73"}`)
	c := docTupleFixture("94", inbox.MsgTypeDelete, `[{"uidFrom":"101","uidTo":"555","globalDelMsgId":"14","clientDelMsgId":"74","type":1},{"uidFrom":0,"uidTo":"999","clientDelMsgId":"71","type":3},{"uidFrom":0,"uidTo":"999","globalDelMsgId":15,"type":4},{"uidFrom":0,"uidTo":"999"}]`)
	r := runDocumentIdentityFixture(t.Context(), []inbox.Message{m("11", "", "71"), m("12", "", "72"), m("13", "", "73"), m("14", "", "74"), u, u2, action, c},
		[]cloudBatch{{messages: []inbox.Message{u, u2, action, c}}}, 8)
	if r.Complete != 1 || r.UndoSharedElements != 2 || r.UndoBothIDs != 1 || r.UndoClientOnly != 1 || r.ResidualUndoExact != 1 || r.ResidualUndoClientAuthorOnly != 1 ||
		r.ResidualDeleteEveryoneGlobal != 1 || r.DeleteOffThread != 1 || r.DeleteTypeOther != 1 || r.DeleteNeitherID != 1 || r.DeleteGlobalOnly != 1 ||
		r.DeleteClientOnly != 1 || r.ResidualDeleteGlobal != 0 || r.ResidualDeleteStrict != 0 {
		t.Fatal("undo, delete-for-everyone or foreign controls merged into a private deletion")
	}
	assertDocumentProbeOnlyCounts(t, r)
}
