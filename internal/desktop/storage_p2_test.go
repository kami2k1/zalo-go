package desktop

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestStorageP2PragmasAndWALTruncateOnClose(t *testing.T) {
	root := t.TempDir()
	a, err := openArchive(root, "p2-pragma-user")
	if err != nil {
		t.Fatal(err)
	}

	// Verify writer SQLite PRAGMAs match Wave 2B specification.
	var journalMode string
	if err := a.db.QueryRow("PRAGMA journal_mode").Scan(&journalMode); err != nil || !strings.EqualFold(journalMode, "wal") {
		t.Fatalf("journal_mode = %q err=%v, want wal", journalMode, err)
	}
	var syncMode int
	if err := a.db.QueryRow("PRAGMA synchronous").Scan(&syncMode); err != nil || syncMode != 1 {
		t.Fatalf("synchronous = %d err=%v, want 1 (NORMAL)", syncMode, err)
	}
	var journalLimit int64
	if err := a.db.QueryRow("PRAGMA journal_size_limit").Scan(&journalLimit); err != nil || journalLimit != archiveJournalSizeLimit {
		t.Fatalf("journal_size_limit = %d err=%v, want %d", journalLimit, err, archiveJournalSizeLimit)
	}
	var autoCheckpoint int
	if err := a.db.QueryRow("PRAGMA wal_autocheckpoint").Scan(&autoCheckpoint); err != nil || autoCheckpoint != archiveWALCheckpoint {
		t.Fatalf("wal_autocheckpoint = %d err=%v, want %d", autoCheckpoint, err, archiveWALCheckpoint)
	}
	var cacheSize int
	if err := a.db.QueryRow("PRAGMA cache_size").Scan(&cacheSize); err != nil || cacheSize != -768 {
		t.Fatalf("cache_size = %d err=%v, want -768", cacheSize, err)
	}

	// Verify dedicated readDB pool is strictly read-only.
	if a.readDB == nil {
		t.Fatal("expected dedicated readDB pool")
	}
	var queryOnly int
	if err := a.readDB.QueryRow("PRAGMA query_only").Scan(&queryOnly); err != nil || queryOnly != 1 {
		t.Fatalf("readDB query_only = %d err=%v, want 1", queryOnly, err)
	}
	if _, err := a.readDB.Exec("INSERT INTO preferences(k,v) VALUES('ro-test', x'01')"); err == nil {
		t.Fatal("readDB unexpectedly allowed write")
	}

	// Queue messages + prefs + cursor, compact on demand, then Close() and verify WAL truncate.
	for i := 1; i <= 40; i++ {
		a.Put("23", inbox.Message{ID: strconv.Itoa(i), At: int64(1000 + i), Text: "Tin WAL " + strconv.Itoa(i)})
	}
	if err := a.QueueSetting("p2-test-pref", map[string]string{"k": "v"}); err != nil {
		t.Fatal(err)
	}
	a.SaveWSQueueCursor("511_0", "1734000001", []string{"1734000000"}, false)
	if err := a.CompactCache(); err != nil {
		t.Fatalf("CompactCache: %v", err)
	}
	if err := a.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	// Double Close must be a safe no-op.
	if err := a.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}

	if st, err := os.Stat(filepath.Join(a.StorageDir(), "history.db-wal")); err == nil && st.Size() != 0 {
		t.Fatalf("expected truncated WAL on Close, got %d bytes", st.Size())
	}

	// Reopen and verify all queued records survived WAL truncation cleanly.
	a2, err := openArchive(root, "p2-pragma-user")
	if err != nil {
		t.Fatal(err)
	}
	defer a2.Close()
	page, err := a2.page(t.Context(), "23", inbox.Message{})
	if err != nil || len(page) != 32 || page[0].ID != "40" {
		t.Fatalf("reopen page mismatch: len=%d err=%v", len(page), err)
	}
	var gotPref map[string]string
	if err := a2.readSettingQueued("p2-test-pref", &gotPref); err != nil || gotPref["k"] != "v" {
		t.Fatalf("reopen pref mismatch: %+v err=%v", gotPref, err)
	}
	if act, pre, ok := a2.LoadWSQueueCursor("511_0"); !ok || act != "1734000001" || !slices.Equal(pre, []string{"1734000000"}) {
		t.Fatalf("reopen cursor mismatch: act=%q pre=%v ok=%v", act, pre, ok)
	}
}

func TestStorageP2ReadDBConcurrencyNoStallBehindWriter(t *testing.T) {
	root := t.TempDir()
	a, err := openArchive(root, "p2-concurrent-user")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()

	for i := 1; i <= 25; i++ {
		a.Put("55", inbox.Message{ID: strconv.Itoa(i), At: int64(2000 + i), Text: "Nội dung tìm kiếm song song " + strconv.Itoa(i)})
	}
	a.Forget("55", "10")
	a.SaveWSQueueCursor("510_0", "9001", []string{"9000"}, false)
	if err := a.UpsertCloudSegment("55", cloudSegment{StartMID: "1", EndMID: "25", UpdatedAt: 5000}); err != nil {
		t.Fatal(err)
	}
	if err := a.Flush(); err != nil {
		t.Fatal(err)
	}

	// Hold an active SQLite write transaction on the single-writer DB connection.
	// With WAL + dedicated readDB pool (MaxOpenConns=2), concurrent readers MUST NOT stall.
	a.flushMu.Lock()
	tx, err := a.db.Begin()
	if err != nil {
		a.flushMu.Unlock()
		t.Fatal(err)
	}
	if _, err := tx.Exec("INSERT OR REPLACE INTO preferences(k,v) VALUES('hold-write-lock', x'01')"); err != nil {
		tx.Rollback()
		a.flushMu.Unlock()
		t.Fatal(err)
	}

	done := make(chan error, 6)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()

	var wg sync.WaitGroup
	wg.Add(6)
	go func() {
		defer wg.Done()
		p, e := a.page(ctx, "55", inbox.Message{})
		if e == nil && len(p) != 24 {
			e = context.DeadlineExceeded
		}
		done <- e
	}()
	go func() {
		defer wg.Done()
		list := []inbox.Message{{ID: "10", Text: "old"}, {ID: "11", Text: "ok"}}
		e := a.redact(ctx, "55", list)
		if e == nil && (!list[0].Recalled || list[1].Recalled) {
			e = context.DeadlineExceeded
		}
		done <- e
	}()
	go func() {
		defer wg.Done()
		m := a.find(ctx, "55", "song song 15", inbox.Message{}, 1)
		if m.err != nil {
			done <- m.err
			return
		}
		if len(m.page) == 0 || m.page[m.index].ID != "15" {
			done <- context.DeadlineExceeded
			return
		}
		done <- nil
	}()
	go func() {
		defer wg.Done()
		segs, e := a.CloudSegments("55")
		if e == nil && (len(segs) != 1 || segs[0].EndMID != "25") {
			e = context.DeadlineExceeded
		}
		done <- e
	}()
	go func() {
		defer wg.Done()
		stats, _, e := a.threadStats(ctx)
		if e == nil && len(stats) != 1 {
			e = context.DeadlineExceeded
		}
		done <- e
	}()
	go func() {
		defer wg.Done()
		bd, e := a.StorageBreakdown(ctx)
		if e == nil && (bd.TotalMessages != 24 || bd.TotalRecalled != 1) {
			e = context.DeadlineExceeded
		}
		done <- e
	}()

	waitDone := make(chan struct{})
	go func() {
		wg.Wait()
		close(waitDone)
	}()

	select {
	case <-waitDone:
	case <-time.After(1500 * time.Millisecond):
		tx.Rollback()
		a.flushMu.Unlock()
		t.Fatal("readDB queries stalled behind open write transaction")
	}

	_ = tx.Rollback()
	a.flushMu.Unlock()
	close(done)
	for e := range done {
		if e != nil {
			t.Fatalf("concurrent readDB query failed: %v", e)
		}
	}
}

func TestStorageP2AsyncOutboxNeverBlocksUIThread(t *testing.T) {
	testSocialState(t)
	root := t.TempDir()
	a, err := openArchive(root, "p2-outbox-user")
	if err != nil {
		t.Fatal(err)
	}
	// Make debounce slightly longer so we explicitly verify async coalescing before flush.
	a.prefWindow = 250 * time.Millisecond

	n := &network{
		hidden:   knownHiddenState(),
		archive:  a,
		requests: make(chan operation, 32),
		activity: activityState{events: make(chan activityEvent, 64)},
	}
	online = n

	// Hold the single SQLite writer connection inside an uncommitted transaction.
	// If saveOutbox still performed synchronous SQLite writes, it would block for busy_timeout (3000ms) or deadlock!
	a.flushMu.Lock()
	tx, err := a.db.Begin()
	if err != nil {
		a.flushMu.Unlock()
		t.Fatal(err)
	}
	if _, err := tx.Exec("INSERT OR REPLACE INTO preferences(k,v) VALUES('writer-busy', x'01')"); err != nil {
		tx.Rollback()
		a.flushMu.Unlock()
		t.Fatal(err)
	}

	start := time.Now()
	var lastPending operation
	for i := 0; i < 15; i++ {
		op := operation{action: "send", id: "u77", direct: true, text: "Tin nhanh " + strconv.Itoa(i)}
		if !n.submit(op) {
			tx.Rollback()
			a.flushMu.Unlock()
			t.Fatalf("submit %d failed", i)
		}
		q := <-n.requests
		if i < 14 {
			sid := model.ID("9007199254750" + strconv.Itoa(100+i))
			n.finishPending(result{op: q, id: sid})
			n.recordReceipt("u77", sid, q.clientID, delivered, []model.ID{"77"})
			n.recordReceipt("u77", sid, q.clientID, readByPeer, []model.ID{"77"})
		} else {
			lastPending = q
			n.finishPending(result{op: q, err: context.DeadlineExceeded})
		}
	}
	elapsed := time.Since(start)
	if elapsed > 200*time.Millisecond {
		tx.Rollback()
		a.flushMu.Unlock()
		t.Fatalf("outbox rapid transitions blocked caller thread for %v (expected async non-blocking)", elapsed)
	}

	// Verify immediate read-your-own-writes via readSettingQueued BEFORE SQLite flush!
	nMirror := &network{hidden: knownHiddenState(), archive: a}
	if err := nMirror.restoreOutbox(); err != nil {
		tx.Rollback()
		a.flushMu.Unlock()
		t.Fatalf("restoreOutbox from queued mirror: %v", err)
	}
	if got := nMirror.receipt("u77", "9007199254750113"); got != "Đã xem" {
		tx.Rollback()
		a.flushMu.Unlock()
		t.Fatalf("queued mirror receipt = %q, want Đã xem", got)
	}
	if idx := nMirror.findOutbox(lastPending.localID, lastPending.clientID, "u77"); idx < 0 {
		tx.Rollback()
		a.flushMu.Unlock()
		t.Fatalf("queued mirror missing failed outbox item")
	}

	// Release writer lock, flush synchronously, close & reopen, and verify durability + encryption.
	_ = tx.Rollback()
	a.flushMu.Unlock()
	if err := a.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if err := a.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	rawDB, err := os.ReadFile(filepath.Join(a.StorageDir(), "history.db"))
	if err != nil || bytes.Contains(rawDB, []byte("Tin nhanh 14")) {
		t.Fatalf("outbox plaintext leaked or db unreadable: err=%v", err)
	}

	a2, err := openArchive(root, "p2-outbox-user")
	if err != nil {
		t.Fatal(err)
	}
	defer a2.Close()
	n2 := &network{hidden: knownHiddenState(), archive: a2}
	if err := n2.restoreOutbox(); err != nil {
		t.Fatal(err)
	}
	if got := n2.receipt("u77", "9007199254750113"); got != "Đã xem" {
		t.Fatalf("persisted receipt after reopen = %q, want Đã xem", got)
	}
	if idx := n2.findOutbox(lastPending.localID, lastPending.clientID, "u77"); idx < 0 || !n2.outbox[idx].failed {
		t.Fatalf("persisted failed outbox lost after reopen: %+v", n2.outbox)
	}
}

func TestStorageP2CloudSegmentsMergeAndEviction(t *testing.T) {
	root := t.TempDir()
	a, err := openArchive(root, "p2-seg-user")
	if err != nil {
		t.Fatal(err)
	}

	// Insert history row so we can verify MarkCloudEvicted never touches history.
	a.Put("23", inbox.Message{ID: "150", At: 1500, Text: "Giữ nguyên lịch sử"})
	if err := a.Flush(); err != nil {
		t.Fatal(err)
	}

	// 1. Disjoint ranges stay sorted ascending (oldest -> newest).
	if err := a.UpsertCloudSegment("g23", cloudSegment{StartMID: "500", EndMID: "600", IsOld: false, UpdatedAt: 10}); err != nil {
		t.Fatal(err)
	}
	if err := a.UpsertCloudSegment("23", cloudSegment{StartMID: "200", EndMID: "100", IsOld: true, UpdatedAt: 20}); err != nil { // reversed bounds auto-normalized
		t.Fatal(err)
	}
	segs, err := a.CloudSegments("23")
	if err != nil || len(segs) != 2 {
		t.Fatalf("disjoint segs = %+v err=%v", segs, err)
	}
	if segs[0].StartMID != "100" || segs[0].EndMID != "200" || !segs[0].IsOld || segs[1].StartMID != "500" || segs[1].EndMID != "600" {
		t.Fatalf("unexpected disjoint order/normalization: %+v", segs)
	}

	// 2. Adjacent consecutive integer range [201, 300] merges cleanly into [100, 300].
	if err := a.UpsertCloudSegment("g23", cloudSegment{StartMID: "201", EndMID: "300", IsOld: false, UpdatedAt: 30}); err != nil {
		t.Fatal(err)
	}
	segs, err = a.CloudSegments("g23")
	if err != nil || len(segs) != 2 || segs[0].StartMID != "100" || segs[0].EndMID != "300" || !segs[0].IsOld || segs[0].UpdatedAt != 30 {
		t.Fatalf("adjacent merge failed: %+v err=%v", segs, err)
	}

	// 3. Bridge range [300, 500] collapses [100,300] and [500,600] into single [100,600].
	if err := a.UpsertCloudSegment("23", cloudSegment{StartMID: "300", EndMID: "500", IsOld: false, UpdatedAt: 40}); err != nil {
		t.Fatal(err)
	}
	segs, err = a.CloudSegments("23")
	if err != nil || len(segs) != 1 || segs[0].StartMID != "100" || segs[0].EndMID != "600" || !segs[0].IsOld || segs[0].UpdatedAt != 40 {
		t.Fatalf("bridge collapse failed: %+v err=%v", segs, err)
	}

	// 4. >2^63 large decimal MIDs (Cloud của tôi thread u999888777123456789).
	cloudTID := model.ID("u999888777123456789")
	if err := a.UpsertCloudSegment(cloudTID, cloudSegment{StartMID: "9223372036854775800", EndMID: "9223372036854775807", UpdatedAt: 50}); err != nil {
		t.Fatal(err)
	}
	if err := a.UpsertCloudSegment(cloudTID, cloudSegment{StartMID: "9223372036854775808", EndMID: "9223372036854775900", UpdatedAt: 60}); err != nil {
		t.Fatal(err)
	}
	cloudSegs, err := a.CloudSegments(cloudTID)
	if err != nil || len(cloudSegs) != 1 || cloudSegs[0].StartMID != "9223372036854775800" || cloudSegs[0].EndMID != "9223372036854775900" {
		t.Fatalf("large ID adjacent merge failed: %+v err=%v", cloudSegs, err)
	}

	// 5. MarkCloudEvicted clears only target thread's segments, preserves history & other threads.
	if err := a.MarkCloudEvicted("g23"); err != nil {
		t.Fatal(err)
	}
	if segs, err = a.CloudSegments("23"); err != nil || len(segs) != 0 {
		t.Fatalf("expected empty segments after MarkCloudEvicted, got %+v err=%v", segs, err)
	}
	if cloudSegs, err = a.CloudSegments(cloudTID); err != nil || len(cloudSegs) != 1 {
		t.Fatalf("MarkCloudEvicted affected sibling thread: %+v err=%v", cloudSegs, err)
	}
	if hist, err := a.page(t.Context(), "23", inbox.Message{}); err != nil || len(hist) != 1 || hist[0].ID != "150" {
		t.Fatalf("MarkCloudEvicted touched local history: %+v err=%v", hist, err)
	}

	// 6. Persist across reopen & isolate across accounts.
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	a2, err := openArchive(root, "p2-seg-user")
	if err != nil {
		t.Fatal(err)
	}
	defer a2.Close()
	if cloudSegs, err = a2.CloudSegments(cloudTID); err != nil || len(cloudSegs) != 1 || cloudSegs[0].EndMID != "9223372036854775900" {
		t.Fatalf("segments lost across reopen: %+v err=%v", cloudSegs, err)
	}
	// Global ClearCloudSegments("") wipes all threads' segments.
	if err := a2.ClearCloudSegments(""); err != nil {
		t.Fatal(err)
	}
	if cloudSegs, err = a2.CloudSegments(cloudTID); err != nil || len(cloudSegs) != 0 {
		t.Fatalf("global ClearCloudSegments failed: %+v err=%v", cloudSegs, err)
	}

	other, err := openArchive(root, "p2-seg-other")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if otherSegs, err := other.CloudSegments(cloudTID); err != nil || len(otherSegs) != 0 {
		t.Fatalf("cross-account segment leak: %+v err=%v", otherSegs, err)
	}
}

func TestStorageP2WSQueueCursorsMirrorCoalescingAndPersistence(t *testing.T) {
	root := t.TempDir()
	a, err := openArchive(root, "p2-cursor-user")
	if err != nil {
		t.Fatal(err)
	}

	if _, _, ok := a.LoadWSQueueCursor("510_0"); ok {
		t.Fatal("expected missing cursor before save")
	}

	// Rapidly coalesce 50 cursor advances in memory without blocking on SQLite.
	inputPre := []string{"100", "101"}
	for i := 1; i <= 50; i++ {
		a.SaveWSQueueCursor("510_0", strconv.Itoa(200+i), inputPre, i == 50)
	}
	// Mutating caller slice must not mutate mirror.
	inputPre[0] = "MUTATED"
	a.SaveWSQueueCursor("511_0", "9007199254749999", []string{"9007199254749998"}, false)

	// Immediate in-memory read BEFORE Flush().
	act, pre, ok := a.LoadWSQueueCursor("510_0")
	if !ok || act != "250" || !slices.Equal(pre, []string{"100", "101"}) || !a.WSQueueCursorEvicted("510_0") {
		t.Fatalf("mirror read mismatch: act=%q pre=%v ok=%v evict=%v", act, pre, ok, a.WSQueueCursorEvicted("510_0"))
	}
	// Mutating returned slice must not mutate mirror.
	pre[0] = "MUTATED-OUT"
	_, preCheck, _ := a.LoadWSQueueCursor("510_0")
	if !slices.Equal(preCheck, []string{"100", "101"}) {
		t.Fatalf("returned preIDs aliased internal mirror: %v", preCheck)
	}

	// Close flushes coalesced cursors durably; reopen reads from ws_queue_cursors table.
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	a2, err := openArchive(root, "p2-cursor-user")
	if err != nil {
		t.Fatal(err)
	}
	defer a2.Close()

	act1, pre1, ok1 := a2.LoadWSQueueCursor("510_0")
	if !ok1 || act1 != "250" || !slices.Equal(pre1, []string{"100", "101"}) || !a2.WSQueueCursorEvicted("510_0") {
		t.Fatalf("persisted 510_0 cursor mismatch: act=%q pre=%v ok=%v evict=%v", act1, pre1, ok1, a2.WSQueueCursorEvicted("510_0"))
	}
	act2, pre2, ok2 := a2.LoadWSQueueCursor("511_0")
	if !ok2 || act2 != "9007199254749999" || !slices.Equal(pre2, []string{"9007199254749998"}) || a2.WSQueueCursorEvicted("511_0") {
		t.Fatalf("persisted 511_0 cursor mismatch: act=%q pre=%v ok=%v evict=%v", act2, pre2, ok2, a2.WSQueueCursorEvicted("511_0"))
	}

	// Strict account isolation.
	other, err := openArchive(root, "p2-cursor-other")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if _, _, ok := other.LoadWSQueueCursor("510_0"); ok {
		t.Fatal("cross-account cursor leak")
	}
}

func TestStorageP2RetentionProtectsDirectDMsAndRecallTombstones(t *testing.T) {
	root := t.TempDir()
	a, err := openArchive(root, "p2-ret-user")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()

	a.SetCloudThread("u9990001")
	a.keepAll.Store(false)
	a.pruneLimit = 40
	a.pruneEvery = 10

	// 1. Insert 25 1-on-1 DM messages (u42) — oldest seqs in the DB!
	for i := 1; i <= 25; i++ {
		a.Put("u42", inbox.Message{ID: "dm-" + strconv.Itoa(i), At: int64(1000 + i), Text: "DM riêng tư " + strconv.Itoa(i)})
	}
	// 2. Insert 5 Cloud của tôi messages.
	for i := 1; i <= 5; i++ {
		a.Put("u9990001", inbox.Message{ID: "cloud-" + strconv.Itoa(i), At: int64(1500 + i), Text: "Cloud " + strconv.Itoa(i)})
	}
	// 3. Insert recall tombstones (hidden=1) in BOTH 1-1 DM and Group early in seq order.
	a.Forget("u42", "dm-recalled-1")
	a.Forget("u42", "dm-recalled-2")
	a.Forget("23", "grp-recalled-1")
	a.Forget("23", "grp-recalled-2")
	a.Forget("23", "grp-recalled-3")
	if err := a.Flush(); err != nil {
		t.Fatal(err)
	}

	// 4. Simulate a legacy/phone-transfer raw DM row with kind=0 (no kind column specified).
	dmLegacyTag := a.tag("u42")[:12:12]
	dmLegacyMid := a.tag("dm-legacy-0")
	aad := append(slices.Clone(dmLegacyTag), dmLegacyMid...)
	rawLegacy := []byte(`{"ID":"dm-legacy-0","Text":"DM legacy","At":1099}`)
	encLegacy := a.aead.Seal(nil, nil, rawLegacy, aad)
	if _, err := a.db.Exec("INSERT INTO history(thread,mid,ts,hidden,body) VALUES(?,?,1099,0,?)", dmLegacyTag, dmLegacyMid, encLegacy); err != nil {
		t.Fatal(err)
	}

	// 5. Now flood 60 group messages into group "23" (total active = 25+1+5+60 = 91 > limit 40),
	// plus test coalesced SetStatus Sent -> Delivered -> Seen on the newest group message.
	for i := 1; i <= 60; i++ {
		a.Put("23", inbox.Message{ID: "grp-" + strconv.Itoa(i), At: int64(2000 + i), Text: "Tin nhóm " + strconv.Itoa(i), Status: inbox.StatusSent})
	}
	a.SetStatus("23", "grp-60", inbox.StatusSent)
	a.SetStatus("23", "grp-60", inbox.StatusDelivered)
	a.SetStatus("23", "grp-60", inbox.StatusSeen)
	if err := a.Flush(); err != nil {
		t.Fatal(err)
	}

	// Verify ALL 26 1-on-1 DM messages (25 normal + 1 legacy kind=0) survived untouched!
	dmPage, err := a.page(t.Context(), "u42", inbox.Message{})
	if err != nil || len(dmPage) != 26 {
		t.Fatalf("1-on-1 DM messages were pruned! got %d want 26 (err=%v)", len(dmPage), err)
	}

	// Verify ALL 5 Cloud của tôi messages survived untouched!
	cloudPage, err := a.page(t.Context(), "u9990001", inbox.Message{})
	if err != nil || len(cloudPage) != 5 {
		t.Fatalf("Cloud of Me messages were pruned! got %d want 5 (err=%v)", len(cloudPage), err)
	}

	// Verify ALL 5 recall tombstones (hidden=1) survived and STILL redact stale server messages!
	staleDM := []inbox.Message{{ID: "dm-recalled-1", Text: "leak"}, {ID: "dm-recalled-2", Text: "leak"}}
	if err := a.redact(t.Context(), "u42", staleDM); err != nil || !staleDM[0].Recalled || !staleDM[1].Recalled {
		t.Fatalf("DM recall tombstones lost during retention prune: %+v err=%v", staleDM, err)
	}
	staleGrp := []inbox.Message{{ID: "grp-recalled-1", Text: "leak"}, {ID: "grp-recalled-2", Text: "leak"}, {ID: "grp-recalled-3", Text: "leak"}}
	if err := a.redact(t.Context(), "23", staleGrp); err != nil || !staleGrp[0].Recalled || !staleGrp[1].Recalled || !staleGrp[2].Recalled {
		t.Fatalf("group recall tombstones lost during retention prune: %+v err=%v", staleGrp, err)
	}

	// Verify ONLY oldest non-hidden group messages were pruned (40 - 26 DM - 5 Cloud = 9 newest group rows left).
	grpPage, err := a.page(t.Context(), "23", inbox.Message{})
	if err != nil {
		t.Fatal(err)
	}
	if len(grpPage) != 9 || grpPage[0].ID != "grp-60" || grpPage[len(grpPage)-1].ID != "grp-52" {
		t.Fatalf("group pruning did not keep exact 9 newest group rows: len=%d first=%q last=%q", len(grpPage), grpPage[0].ID, grpPage[len(grpPage)-1].ID)
	}
	if grpPage[0].Status != inbox.StatusSeen {
		t.Fatalf("coalesced SetStatus lost StatusSeen: got %q", grpPage[0].Status)
	}
}

func TestStorageP2LegacyDBMigrationAddsKindAndNewTables(t *testing.T) {
	root := t.TempDir()
	// First open normally to create valid history.key & owner binding, then downgrade the schema
	// to pre-Wave-2B (no kind column, no cloud_segments, no ws_queue_cursors) and reopen!
	a, err := openArchive(root, "p2-legacy-user")
	if err != nil {
		t.Fatal(err)
	}
	dir := a.StorageDir()
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}

	rawDB, err := sql.Open("sqlite", filepath.Join(dir, "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		"DROP TABLE IF EXISTS cloud_segments",
		"DROP TABLE IF EXISTS ws_queue_cursors",
		"DROP TABLE IF EXISTS history",
		"CREATE TABLE history(seq INTEGER PRIMARY KEY, thread BLOB NOT NULL, mid BLOB NOT NULL, ts INTEGER NOT NULL, hidden INTEGER NOT NULL, body BLOB, UNIQUE(thread,mid))",
	} {
		if _, err := rawDB.Exec(stmt); err != nil {
			rawDB.Close()
			t.Fatalf("setup legacy schema %q: %v", stmt, err)
		}
	}
	if err := rawDB.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopening via openArchive must auto-migrate kind column + cloud_segments + ws_queue_cursors.
	migrated, err := openArchive(root, "p2-legacy-user")
	if err != nil {
		t.Fatalf("openArchive on legacy DB failed: %v", err)
	}
	defer migrated.Close()

	migrated.Put("u9", inbox.Message{ID: "1", At: 100, Text: "Sau khi nâng cấp"})
	if err := migrated.UpsertCloudSegment("88", cloudSegment{StartMID: "10", EndMID: "20"}); err != nil {
		t.Fatalf("UpsertCloudSegment after migration: %v", err)
	}
	migrated.SaveWSQueueCursor("510_0", "777", []string{"776"}, false)
	if err := migrated.Flush(); err != nil {
		t.Fatalf("Flush after migration: %v", err)
	}

	if page, err := migrated.page(t.Context(), "u9", inbox.Message{}); err != nil || len(page) != 1 || page[0].Text != "Sau khi nâng cấp" {
		t.Fatalf("migrated history read failed: %+v err=%v", page, err)
	}
	if segs, err := migrated.CloudSegments("88"); err != nil || len(segs) != 1 {
		t.Fatalf("migrated cloud_segments failed: %+v err=%v", segs, err)
	}
	if act, _, ok := migrated.LoadWSQueueCursor("510_0"); !ok || act != "777" {
		t.Fatalf("migrated ws_queue_cursors failed: act=%q ok=%v", act, ok)
	}
}

func TestStorageP2StorageDirAndBreakdownIncludesUnlistedThreads(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("USERPROFILE", fakeHome)
	t.Setenv("HOME", fakeHome)

	root := t.TempDir()
	a, err := openArchive(root, "p2-breakdown-user")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()

	if a.StorageDir() == "" || a.StorageDir() != a.dir {
		t.Fatalf("StorageDir mismatch: got %q want %q", a.StorageDir(), a.dir)
	}
	a.SetCloudThread("u9990001")

	// Save chat-names/v1 including archived thread "777" that will NOT exist in groups.rows!
	if err := a.QueueSetting(directoryKey, []storedThread{
		{ID: "u1", Name: "An"},
		{ID: "500", Name: "Nhóm 500"},
		{ID: "777", Name: "Nhóm lưu trữ cũ"},
	}); err != nil {
		t.Fatal(err)
	}
	a.Put("u1", inbox.Message{ID: "1", At: 1000, Text: "Tin 1-1"})
	a.Put("u1", inbox.Message{ID: "2", At: 2000, Text: "Tin 1-1 thứ 2"})
	a.Forget("u1", "2")
	a.Put("500", inbox.Message{ID: "10", At: 3000, Text: "Tin nhóm 500"})
	a.Put("777", inbox.Message{ID: "20", At: 4000, Text: strings.Repeat("Tin nhóm lưu trữ cũ không nằm trong groups.rows ", 5)})
	a.Put("u9990001", inbox.Message{ID: "30", At: 5000, Text: "Ghi chú Cloud"})
	if err := a.Flush(); err != nil {
		t.Fatal(err)
	}

	// Create deterministic staging, downloads, and exports files to verify exact byte accounting.
	stagingDir := transferStagingRoot(a.StorageDir())
	if err := os.MkdirAll(stagingDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stagingDir, "chunk.bin"), make([]byte, 1234), 0600); err != nil {
		t.Fatal(err)
	}
	dlDir := filepath.Join(fakeHome, "Downloads", "ZaloGo")
	expDir := filepath.Join(dlDir, "Exports")
	if err := os.MkdirAll(expDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dlDir, "photo.jpg"), make([]byte, 2345), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(expDir, "chat.jsonl"), make([]byte, 3456), 0600); err != nil {
		t.Fatal(err)
	}

	bd, err := a.StorageBreakdown(t.Context())
	if err != nil {
		t.Fatalf("StorageBreakdown: %v", err)
	}
	if bd.ArchiveDir != a.StorageDir() || bd.DBPath != filepath.Join(a.StorageDir(), "history.db") || bd.KeyPath != filepath.Join(a.StorageDir(), "history.key") {
		t.Fatalf("unexpected breakdown paths: %+v", bd)
	}
	if bd.DBBytes <= 0 || bd.KeyBytes <= 0 || bd.ArchiveBytes != bd.DBBytes+bd.WALBytes+bd.SHMBytes+bd.KeyBytes {
		t.Fatalf("unexpected archive byte counts: %+v", bd)
	}
	if bd.StagingBytes != 1234 || bd.DownloadsBytes != 2345 || bd.ExportsBytes != 3456 {
		t.Fatalf("unexpected cache/download/export bytes: staging=%d dl=%d exp=%d", bd.StagingBytes, bd.DownloadsBytes, bd.ExportsBytes)
	}
	if bd.TotalDiskBytes != bd.ArchiveBytes+1234+2345+3456 {
		t.Fatalf("TotalDiskBytes mismatch: got %d want %d", bd.TotalDiskBytes, bd.ArchiveBytes+1234+2345+3456)
	}
	if bd.TotalMessages != 4 || bd.TotalRecalled != 1 || bd.DirectMessages != 1 || bd.GroupMessages != 2 || bd.CloudMessages != 1 || bd.TotalThreads != 4 {
		t.Fatalf("unexpected message totals: %+v", bd)
	}

	byThread := map[model.ID]ThreadStorageStat{}
	for _, st := range bd.Threads {
		byThread[st.Thread] = st
	}
	unlisted, ok := byThread["777"]
	if !ok || unlisted.Name != "Nhóm lưu trữ cũ" || unlisted.MessageCount != 1 || unlisted.Direct || unlisted.Cloud {
		t.Fatalf("unlisted archived thread 777 missing or wrong: ok=%v stat=%+v", ok, unlisted)
	}
	if !byThread["u1"].Direct || byThread["u1"].Recalled != 1 || !byThread["u9990001"].Cloud {
		t.Fatalf("thread classification wrong: u1=%+v cloud=%+v", byThread["u1"], byThread["u9990001"])
	}

	// Verify localDataMenu also surfaces archived thread "777" even when groups.rows omits it!
	oldG, oldN, oldPeople, oldSheet := groups, online, people, sheet
	defer func() {
		dismissSheet()
		groups, online, people, sheet = oldG, oldN, oldPeople, oldSheet
	}()
	people = []thread{{name: "An"}}
	groups = &groupView{rows: []inbox.Row{{ID: "u1", Name: "An", Direct: true}}}
	wg := &sync.WaitGroup{}
	online = &network{archive: a, c: &zalo.Client{}, ctx: t.Context(), wg: wg, hidden: knownHiddenState()}

	localDataMenu()
	wg.Wait()
	if sheet == nil || !sheet.poll() {
		t.Fatal("localDataMenu did not finish")
	}
	if sheet.title != "Dữ liệu trên máy · 4 tin" {
		t.Fatalf("localDataMenu dropped unlisted threads: title=%q rows=%+v", sheet.title, sheet.rows)
	}
	foundUnlisted := false
	for _, r := range sheet.rows {
		if r.title == "Nhóm lưu trữ cũ" {
			foundUnlisted = true
			break
		}
	}
	if !foundUnlisted {
		t.Fatalf("localDataMenu did not display archived thread outside groups.rows: %+v", sheet.rows)
	}
}
