package desktop

import (
	"database/sql"
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"

	"zalo-go/internal/inbox"
	"zalo-go/internal/syncwire"
)

func indexedV2Text(global string, client uint64, sender string, at uint64) syncwire.Sync2Message {
	return syncwire.Sync2Message{SenderID: sender, ClientID: client, MsgType: syncwire.Sync2MsgTypeText, Timestamp: at, GlobalID: global, Content: "fixture"}
}

func decodeIndexedV2(t *testing.T, parts ...syncwire.Sync2Partition) []TransferMessageEntry {
	t.Helper()
	wire := syncwire.MarshalSync2MessageChunk(syncwire.Sync2MessageChunk{Partitions: parts})
	chunk, e := syncwire.UnmarshalSync2MessageChunk(wire)
	if e != nil {
		t.Fatal(e)
	}
	return Sync2MessageChunkToTransferEntries(chunk, "100", "", nil)
}

func TestSync2IndexedIDsUseNextPositiveAnchorAndResetPerPartition(t *testing.T) {
	rows := decodeIndexedV2(t, syncwire.Sync2Partition{ID: "group/41", Messages: []syncwire.Sync2Message{
		indexedV2Text("-1", 77, "201", 101),
		indexedV2Text("0", 77, "202", 102),
		indexedV2Text("9223372036854775789", 95, "203", 103),
		indexedV2Text("", 0, "202", 104),
		indexedV2Text("1001", 102, "202", 105),
		indexedV2Text("-5", 85, "201", 106),
		indexedV2Text("0", 86, "202", 107),
	}}, syncwire.Sync2Partition{ID: "oneone/202", Messages: []syncwire.Sync2Message{
		indexedV2Text("", 87, "202", 108),
		indexedV2Text("1010", 88, "100", 109),
	}})
	want := []string{"9223372036854775789_000", "9223372036854775789_001", "9223372036854775789", "1001_000", "1001", "85_000", "85_001", "1010_000", "1010"}
	if len(rows) != len(want) {
		t.Fatalf("converted %d rows, want %d", len(rows), len(want))
	}
	for i, e := range rows {
		m := e.Message
		if m.ID != want[i] || m.GlobalID != want[i] {
			t.Errorf("row %d got %q/%q want %q", i, m.ID, m.GlobalID, want[i])
		}
		provisional := i != 2 && i != 4 && i != 8
		if m.HasProvisionalID() != provisional || provisional && hasHistoryAck(&m) {
			t.Errorf("row %d incorrect provisional or acknowledgement status", i)
		}
		if i < 2 && m.ClientID != "77" {
			t.Fatalf("lost original client ID on row %d", i)
		}
	}
}

func TestSync2IndexedIDsPreservePeerCollisionsAndReplay(t *testing.T) {
	a, store, _, _, _ := openTestTransferSetup(t, "100")
	part := syncwire.Sync2Partition{ID: "group/41", Messages: []syncwire.Sync2Message{
		indexedV2Text("-1", 71, "201", 101),
		indexedV2Text("-1", 72, "202", 102),
		indexedV2Text("", 73, "201", 103),
		indexedV2Text("0", 73, "202", 104),
		indexedV2Text("74", 73, "203", 105),
	}}
	for i := range 2 {
		rows := decodeIndexedV2(t, part)
		report, err := store.ImportTransferBatch(t.Context(), "100", rows, nil)
		if err != nil {
			t.Fatal(err)
		}
		if report.Imported != 5*(1-i) || report.Deduplicated != 5*i {
			t.Fatalf("pass=%d imported=%d deduplicated=%d, want %d/%d", i, report.Imported, report.Deduplicated, 5*(1-i), 5*i)
		}
		page, err := a.window(t.Context(), "41", inbox.Message{}, false)
		if err != nil || len(page) != 5 {
			t.Fatalf("pass %d, rows=%d err=%v", i, len(page), err)
		}
		for j, m := range page {
			if m.At != int64(105-j) || m.UID != part.Messages[4-j].SenderID {
				t.Fatalf("row %d changed its sender or time", j)
			}
		}
	}
}

func TestSync2IndexedIDsKeepMyDocumentsAlias(t *testing.T) {
	phone, server := docViewPair(model.MsgTypePhoto)
	rows := decodeIndexedV2(t, syncwire.Sync2Partition{ID: "oneone/999", Messages: []syncwire.Sync2Message{
		indexedV2Text("-1", 25, "0", uint64(phone.At)),
	}})
	if len(rows) != 1 {
		t.Fatalf("got %d rows", len(rows))
	}
	m := rows[0].Message
	phone.ID, phone.GlobalID, phone.ClientID = m.ID, m.GlobalID, m.ClientID
	aliases := documentViewAliases([]inbox.Message{phone, server}, "u999", "101")
	if len(aliases) != 1 || aliases[phone.ID] != server.ID {
		t.Fatalf("provisional photo did not resolve onto the server copy: %v", aliases)
	}
	second := server
	second.ID = "502"
	if bad := documentViewAliases([]inbox.Message{phone, server, second}, "u999", "101"); len(bad) > 0 {
		t.Fatal("ambiguous server copies collapsed")
	}
}

func TestSync2IndexedIDsLegacyReplayKeepsExistingAndHiddenRows(t *testing.T) {
	for _, mode := range []string{"active", "recalled", "removed", "unrelated"} {
		t.Run(mode, func(t *testing.T) {
			a, store, _, _, _ := openTestTransferSetup(t, "100")
			part := syncwire.Sync2Partition{ID: "group/41", Messages: []syncwire.Sync2Message{
				indexedV2Text("0", 73, "201", 103),
				indexedV2Text("74", 74, "203", 105),
			}}
			rows := decodeIndexedV2(t, part)
			legacy := rows[0].Message
			legacy.ID, legacy.GlobalID = "73", "73"
			if mode == "unrelated" {
				legacy.UID = "205"
				legacy.At = 10
				legacy.Text = "another"
			}
			if err := a.flush([]record{{id: "41", msg: legacy}}); err != nil {
				t.Fatal(err)
			}
			if mode == "recalled" || mode == "removed" {
				legacy.Recalled, legacy.DeletedForMe = true, mode == "removed"
				if err := a.flush([]record{{id: "41", msg: legacy, recall: true}}); err != nil {
					t.Fatal(err)
				}
			}
			for range 2 {
				if _, err := store.ImportTransferBatch(t.Context(), "100", rows, nil); err != nil {
					t.Fatal(err)
				}
			}
			page, err := a.window(t.Context(), "41", inbox.Message{}, false)
			if err != nil {
				t.Fatal(err)
			}
			ids := []string{}
			for _, m := range page {
				ids = append(ids, m.ID)
			}
			want := []string{"74"}
			switch mode {
			case "active":
				want = append(want, "73")
			case "unrelated":
				want = append(want, "74_000", "73")
			}
			if !slices.Equal(ids, want) {
				t.Fatalf("legacy pass got %v, want %v", ids, want)
			}
		})
	}
}

func TestSync2IndexedIDsAcrossSplitAndReorderedFrames(t *testing.T) {
	a, store, _, _, _ := openTestTransferSetup(t, "100")
	source := []syncwire.Sync2Message{
		indexedV2Text("-1", 71, "201", 101),
		indexedV2Text("0", 71, "202", 102),
		indexedV2Text("0", 73, "203", 103),
		indexedV2Text("74", 74, "204", 104),
	}
	run := func(inserted int, parts ...[]syncwire.Sync2Message) {
		t.Helper()
		var wire []syncwire.Sync2Partition
		for _, p := range parts {
			wire = append(wire, syncwire.Sync2Partition{ID: "group/41", Messages: p})
		}
		entries := decodeIndexedV2(t, wire...)
		report, err := store.ImportTransferBatch(t.Context(), "100", entries, nil)
		if err != nil || report.Imported != inserted {
			t.Fatalf("fragments=%d inserted=%d want=%d error=%v", len(parts), report.Imported, inserted, err)
		}
	}
	run(4, source[:1], source[1:2], source[2:])
	run(0, source)
	run(0, []syncwire.Sync2Message{source[2], source[1], source[0], source[3]})
	run(0, source[2:], source[:2])
	page, err := a.window(t.Context(), "41", inbox.Message{}, false)
	if err != nil || len(page) != 4 {
		t.Fatalf("remaining=%d err=%v", len(page), err)
	}
	if page[1].ID != "74_000" || page[2].ID != "71_001" || page[3].ID != "71_000" {
		t.Fatal("colliding tails did not keep stable keys")
	}
	if err := a.flush([]record{{id: "41", msg: inbox.Message{ID: page[2].ID, At: page[2].At, Recalled: true}, recall: true}}); err != nil {
		t.Fatal(err)
	}
	run(0, source)
	if page, err = a.window(t.Context(), "41", inbox.Message{}, false); err != nil || len(page) != 3 {
		t.Fatalf("replay after recall=%d err=%v", len(page), err)
	}
}

func TestSync2IndexedIDsDroppedClientIsIdempotent(t *testing.T) {
	_, store, _, _, _ := openTestTransferSetup(t, "100")
	part := syncwire.Sync2Partition{ID: "group/41", Messages: []syncwire.Sync2Message{
		indexedV2Text("", 0, "201", 201),
		indexedV2Text("0", 0, "201", 202),
		indexedV2Text("74", 76, "201", 203),
	}}
	rows := decodeIndexedV2(t, part)
	for pass := range 2 {
		r, err := store.ImportTransferBatch(t.Context(), "100", rows, nil)
		if err != nil || r.Imported != 3*(1-pass) {
			t.Fatalf("pass %d got %d inserts: %v", pass, r.Imported, err)
		}
	}
}

func TestSync2IndexedIDsDocumentsKeepClientUnlessOccupied(t *testing.T) {
	for _, conflict := range []bool{false, true} {
		a, store, _, _, _ := openTestTransferSetup(t, "100")
		a.SetCloudThread("u999")
		global := "75"
		if conflict {
			global = "77"
		}
		phone := indexedV2Text("-1", 77, "0", 201)
		part := syncwire.Sync2Partition{ID: "oneone/999", Messages: []syncwire.Sync2Message{phone, indexedV2Text(global, 80, "0", 202)}}
		rows := decodeIndexedV2(t, part)
		for pass := range 2 {
			rep, err := store.ImportTransferBatch(t.Context(), "100", rows, nil)
			if err != nil || rep.Imported != 2*(1-pass) {
				t.Fatalf("pass %d conflict %t inserts=%d err=%v", pass, conflict, rep.Imported, err)
			}
		}
		page, err := a.window(t.Context(), "u999", inbox.Message{}, false)
		if err != nil || len(page) != 2 || page[0].ID != global || !page[1].HasProvisionalID() || !conflict && page[1].ID != "77" {
			t.Fatalf("cloud conflict=%v count=%d error=%v", conflict, len(page), err)
		}
		if !conflict {
			cloud := page[1]
			cloud.ID, cloud.GlobalID = "9000", "9000"
			if !sameDocumentFallback(page[1], cloud, "u999", "100") {
				t.Fatal("unambiguous note no longer promotable")
			}
		}
	}
}

func TestSync2IndexedIDsNegativeLegacyHiddenControlledByTimestamp(t *testing.T) {
	a, store, _, _, _ := openTestTransferSetup(t, "100")
	part := syncwire.Sync2Partition{ID: "group/41", Messages: []syncwire.Sync2Message{
		indexedV2Text("-1", 71, "201", 101),
		indexedV2Text("-1", 72, "202", 102),
		indexedV2Text("74", 73, "203", 105),
	}}
	rows := decodeIndexedV2(t, part)
	legacy := rows[0].Message
	legacy.ID, legacy.GlobalID = "-1", "-1"
	if err := a.flush([]record{{id: "41", msg: legacy}, {id: "41", msg: legacy, recall: true}}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := store.ImportTransferBatch(t.Context(), "100", rows, nil); err != nil {
			t.Fatal(err)
		}
	}
	page, err := a.window(t.Context(), "41", inbox.Message{}, false)
	if err != nil || len(page) != 2 || page[0].ID != "74" || page[1].UID != "202" || page[1].ID != "74_001" {
		t.Fatalf("hidden negative key shadowed other rows or resurfaced, rows=%d err=%v", len(page), err)
	}
}

func TestSync2IndexedIDsDoNotUseUnanchoredZeroAsKey(t *testing.T) {
	part := syncwire.Sync2Partition{ID: "group/41", Messages: []syncwire.Sync2Message{indexedV2Text("0", 0, "201", 101), indexedV2Text("-1", 0, "202", 102)}}
	if got := decodeIndexedV2(t, part); len(got) != 0 {
		t.Fatalf("unanchored zero rows gained an identity, count=%d", len(got))
	}
}

func TestSync2IndexedIDsLargeBatchAndRollback(t *testing.T) {
	a, store, _, _, _ := openTestTransferSetup(t, "100")
	const total = 1528
	part := syncwire.Sync2Partition{ID: "group/41", Messages: make([]syncwire.Sync2Message, total)}
	for i := range part.Messages {
		part.Messages[i] = indexedV2Text("-1", uint64(1000+i), "201", uint64(2000+i))
	}
	entries := decodeIndexedV2(t, part)
	if entries[1000].Message.ID != "1000_1000" {
		t.Fatal("wide index truncated")
	}
	for i := range 2 {
		start := time.Now()
		r, e := store.ImportTransferBatch(t.Context(), "100", entries, nil)
		if e != nil || r.Imported != total*(1-i) {
			t.Fatalf("inserted=%d err=%v", r.Imported, e)
		}
		t.Logf("pass=%d provisional=%d elapsed=%v", i, len(entries), time.Since(start))
	}
	store.beforeCommitHook = func(*sql.Tx) error { return errors.New("test rollback") }
	next := decodeIndexedV2(t, syncwire.Sync2Partition{ID: "group/41", Messages: []syncwire.Sync2Message{indexedV2Text("0", 777, "204", 9999)}})
	if _, e := store.ImportTransferBatch(t.Context(), "100", next, &TransferCheckpoint{Mode: ModePhoneTransferV2}); e == nil {
		t.Fatal("missing rollback error")
	}
	p, e := a.window(t.Context(), "41", inbox.Message{}, false)
	if e != nil || len(p) == 0 || p[0].At == 9999 {
		t.Fatal("rollback leaked provisional row")
	}
}

func TestSync2IndexedIDsRecallDoesNotHideAnotherSenderAtSameTime(t *testing.T) {
	a, store, _, _, _ := openTestTransferSetup(t, "100")
	first := indexedV2Text("-1", 41, "201", 4001)
	peer := indexedV2Text("-1", 41, "202", 4001)
	anchor := indexedV2Text("9001", 85, "203", 4002)
	batch := func(rows ...syncwire.Sync2Message) TransferImportReport {
		t.Helper()
		entries := decodeIndexedV2(t, syncwire.Sync2Partition{ID: "group/41", Messages: rows})
		rep, err := store.ImportTransferBatch(t.Context(), "100", entries, nil)
		if err != nil {
			t.Fatal(err)
		}
		return rep
	}
	batch(first, anchor)
	m := inbox.Message{ID: "9001_000", Recalled: true, At: 4001}
	if err := a.flush([]record{{id: "41", msg: m, recall: true}}); err != nil {
		t.Fatal(err)
	}
	for n := range 2 {
		rep := batch(peer, first, anchor)
		if rep.Imported != 1-n || rep.SkippedDeleted != 1 {
			t.Fatalf("pass=%d imported=%d hidden=%d", n, rep.Imported, rep.SkippedDeleted)
		}
	}
	if rep := batch(first, peer); rep.Imported != 0 || rep.SkippedDeleted != 1 {
		t.Fatalf("split reimport: %+v", rep)
	}
	page, err := a.window(t.Context(), "41", inbox.Message{}, false)
	if err != nil || len(page) != 2 || page[0].ID != "9001" || page[1].UID != "202" || !page[1].HasProvisionalID() {
		t.Fatalf("same-time peer lost or original revived, rows=%d err=%v", len(page), err)
	}
	// The local replay index must never masquerade as an alias for a
	// global ID or as an imported direct-message key.
	tag := a.tag("41")[:12]
	var hiddenReplay, activeReplay, untagged int
	if err := a.db.QueryRow("SELECT COUNT(*) FILTER (WHERE length(global_mid)=17 AND hidden<>0),COUNT(*) FILTER (WHERE length(global_mid)=17 AND hidden=0),COUNT(*) FILTER (WHERE global_mid IS NULL) FROM history WHERE thread=?", tag).Scan(&hiddenReplay, &activeReplay, &untagged); err != nil {
		t.Fatal(err)
	}
	if hiddenReplay != 1 || activeReplay != 1 || untagged != 1 {
		t.Fatalf("tag kinds hidden=%d live=%d canonical=%d", hiddenReplay, activeReplay, untagged)
	}
	if _, err := a.around(t.Context(), "41", "41"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("client ID became a global alias")
	}
}

func TestSync2IndexedIDsSeparateLocalAndCloudIndexes(t *testing.T) {
	a, store, _, _, _ := openTestTransferSetup(t, "100")
	for _, id := range []string{"41", "42"} {
		part := syncwire.Sync2Partition{ID: "group/" + id, Messages: []syncwire.Sync2Message{indexedV2Text("", 55, "201", 100)}}
		entries := decodeIndexedV2(t, part)
		if id == "41" {
			entries[0].ThreadID = "glegacy"
			entries[0].Message.ThreadID = "glegacy"
		}
		if r, err := store.ImportTransferBatch(t.Context(), "100", entries, nil); err != nil || r.Imported != 1 {
			t.Fatalf("import %s: %v", id, err)
		}
	}
	if _, err := probeFullGroupAliases(t.Context(), a, map[string]model.ID{"group": "42"}, 16); err != nil {
		t.Fatal(err)
	}
	row := record{id: "42", msg: inbox.Message{ID: "51", GlobalID: "61", ThreadID: "42", UID: "98", At: 211}}
	if err := a.flush([]record{row}); err != nil {
		t.Fatal(err)
	}
	if hit, e := a.around(t.Context(), "42", "61"); e != nil || hit.page[hit.index].ID != "51" {
		t.Fatal("cloud alias was no longer searchable")
	}
	if err := a.flush([]record{{id: "42", msg: inbox.Message{ID: "61", At: 211}, recall: true}}); err != nil {
		t.Fatal(err)
	}
	if hit, e := a.window(t.Context(), "42", inbox.Message{}, false); e != nil || len(hit) != 1 || hit[0].ID != "55_000" {
		t.Fatalf("cloud recall touched another namespace: rows=%d err=%v", len(hit), e)
	}
	if isSync2ReplayTag(make([]byte, 17)) || isSync2ReplayTag(a.tag("test")) || len(a.sync2ReplayTag(inbox.Message{})) != 0 {
		t.Fatal("accepted invalid replay marker")
	}
}

func TestSync2IndexedIDsManyTailsAtOneClientAndTimestamp(t *testing.T) {
	a, store, _, _, _ := openTestTransferSetup(t, "100")
	const total = 512
	parts := make([]syncwire.Sync2Partition, total)
	for i := range parts {
		parts[i] = syncwire.Sync2Partition{ID: "group/41", Messages: []syncwire.Sync2Message{indexedV2Text("0", 71, strconv.Itoa(i+200), 800)}}
	}
	for pass := range 2 {
		entries := decodeIndexedV2(t, parts...)
		start := time.Now()
		report, err := store.ImportTransferBatch(t.Context(), "100", entries, nil)
		if err != nil || report.Imported != (1-pass)*total || report.Deduplicated != pass*total {
			t.Fatalf("pass=%d import=%d duplicate=%d err=%v", pass, report.Imported, report.Deduplicated, err)
		}
		t.Logf("pass=%d same_client_tails=%d elapsed=%v", pass, total, time.Since(start))
		slices.Reverse(parts)
	}
	page, err := a.windowLimit(t.Context(), "41", inbox.Message{}, false, total+1)
	if err != nil || len(page) != total {
		t.Fatalf("count=%d err=%v", len(page), err)
	}
	for _, m := range page {
		if !m.HasProvisionalID() {
			t.Fatal("tail became a server ID")
		}
	}
}

func TestSync2IndexedIDsReopenAfterCloudConflict(t *testing.T) {
	root := t.TempDir()
	open := func() *archive {
		a, err := openArchive(root, "100")
		if err != nil {
			t.Fatal(err)
		}
		a.SetCloudThread("u999")
		return a
	}
	a := open()
	part := syncwire.Sync2Partition{ID: "oneone/999", Messages: []syncwire.Sync2Message{indexedV2Text("0", 71, "0", 101), indexedV2Text("71", 79, "201", 102)}}
	entries := decodeIndexedV2(t, part)
	report, err := newArchiveTransferStore(a).ImportTransferBatch(t.Context(), "100", entries, nil)
	if err != nil || report.Imported != 2 {
		_ = a.close()
		t.Fatalf("first pass inserted=%d err=%v", report.Imported, err)
	}
	if err = a.close(); err != nil {
		t.Fatal(err)
	}
	a = open()
	defer a.close()
	report, err = newArchiveTransferStore(a).ImportTransferBatch(t.Context(), "100", entries, nil)
	if err != nil || report.Deduplicated != 2 {
		t.Fatalf("second pass dupes=%d err=%v", report.Deduplicated, err)
	}
	p, err := a.window(t.Context(), "u999", inbox.Message{}, false)
	if err != nil || len(p) != 2 || p[0].ID != "71" || p[0].UID != "201" || p[1].ID != "71_000" {
		t.Fatal("real cloud ID was replaced by a fallback")
	}
}
