package desktop

import (
	"database/sql"
	"strconv"
	"testing"

	"github.com/kami2k1/zalo-api/model"

	"zalo-go/internal/inbox"
	"zalo-go/internal/syncwire"
)

// Match a mixed phone page with 900 rows per group. Both groups have
// existing indexed placeholders. Decode and import once before timing.
// Run the planner on the read-only archive connection to guarantee that
// the measurements never include a write, commit, or checkpoint refresh.
func BenchmarkSync2PlanMixedReplay(b *testing.B) {
	a, err := openArchive(b.TempDir(), "100")
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = a.close() })
	store := newArchiveTransferStore(a)
	store.volumeSpace = func(string) (uint64, uint64) { return 256 << 30, 32 << 30 }
	const perGroup = 900
	parts := []syncwire.Sync2Partition{{ID: "group/41"}, {ID: "group/42"}}
	for i := range 2 * perGroup {
		g := i / perGroup
		id := strconv.Itoa(800000 + i)
		if i%997 == 0 {
			id = "0"
		}
		m := indexedV2Text(id, uint64(200000+i), strconv.Itoa(101+i%31), uint64(1700000000000+i))
		parts[g].Messages = append(parts[g].Messages, m)
	}
	chunk, err := syncwire.UnmarshalSync2MessageChunk(syncwire.MarshalSync2MessageChunk(syncwire.Sync2MessageChunk{Partitions: parts}))
	if err != nil {
		b.Fatal(err)
	}
	entries := Sync2MessageChunkToTransferEntries(chunk, "100", "", nil)
	if len(entries) != 2*perGroup {
		b.Fatalf("rows=%d", len(entries))
	}
	ctx := b.Context()
	report, err := store.ImportTransferBatch(ctx, "100", entries, nil)
	if err != nil || report.Imported != 2*perGroup {
		b.Fatalf("seed rows=%d error=%v", report.Imported, err)
	}
	tx, err := a.reader().BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		b.Fatal(err)
	}
	defer tx.Rollback()
	b.ReportAllocs()
	for b.Loop() {
		plan, err := a.planSync2IDs(ctx, tx, entries)
		if err != nil || len(plan) != 2 || plan[0].id != entries[0].Message.ID || plan[997].id != entries[997].Message.ID {
			b.Fatalf("placements=%d err=%v", len(plan), err)
		}
	}
}

func TestSync2IndexedIDsCandidateOverflowStillPromotesAndProtectsDeleted(t *testing.T) {
	a, s, _, _, _ := openTestTransferSetup(t, "100")
	const n = sync2CandidateLimit + 1
	rows := make([]syncwire.Sync2Message, n)
	for i := range rows {
		rows[i] = indexedV2Text("0", uint64(1000+i), "201", uint64(4000+i))
	}
	write := func(input ...syncwire.Sync2Message) TransferImportReport {
		t.Helper()
		report, err := s.ImportTransferBatch(t.Context(), "100", decodeIndexedV2(t, syncwire.Sync2Partition{ID: "group/41", Messages: input}), nil)
		if err != nil {
			t.Fatal(err)
		}
		return report
	}
	if r := write(rows...); r.Imported != n {
		t.Fatalf("seed rows=%d", r.Imported)
	}
	if err := a.flush([]record{{id: "41", msg: inbox.Message{ID: "1000_000", At: 4000, Recalled: true, DeletedForMe: true}, recall: true}}); err != nil {
		t.Fatal(err)
	}
	first, last := rows[0], rows[n-1]
	first.GlobalID = "90001"
	last.GlobalID = "90002"
	r := write(first, last)
	if r.Imported != 0 || r.SkippedDeleted != 1 || r.Deduplicated != 1 {
		t.Fatalf("partial marker sample caused loss or replay: %+v", r)
	}
	page, err := a.window(t.Context(), "41", inbox.Message{}, false)
	if err != nil || len(page) == 0 || page[0].ID != "90002" {
		t.Fatalf("last provisional row not upgraded: rows=%d err=%v", len(page), err)
	}
}

func TestSync2IndexedIDsCandidateQueryAcrossBatches(t *testing.T) {
	a, s, _, _, _ := openTestTransferSetup(t, "100")
	const count = 131
	parts := make([]syncwire.Sync2Partition, count)
	for i := range parts {
		parts[i] = syncwire.Sync2Partition{ID: "group/" + strconv.Itoa(400+i), Messages: []syncwire.Sync2Message{indexedV2Text("0", 80, "200", 3500)}}
	}
	write := func() TransferImportReport {
		t.Helper()
		report, err := s.ImportTransferBatch(t.Context(), "100", decodeIndexedV2(t, parts...), nil)
		if err != nil {
			t.Fatal(err)
		}
		return report
	}
	if r := write(); r.Imported != count {
		t.Fatalf("seed rows=%d", r.Imported)
	}
	for i := range parts {
		parts[i].Messages[0].GlobalID = strconv.Itoa(5000 + i)
	}
	if r := write(); r.Imported != 0 || r.Deduplicated != count {
		t.Fatalf("lost matches across batches: %+v", r)
	}
	for _, i := range []int{0, 1, count - 2, count - 1} {
		page, err := a.window(t.Context(), model.ID(strconv.Itoa(400+i)), inbox.Message{}, false)
		if err != nil || len(page) != 1 || page[0].ID != parts[i].Messages[0].GlobalID {
			t.Fatalf("partition %d rows=%d err=%v", i, len(page), err)
		}
	}
}
