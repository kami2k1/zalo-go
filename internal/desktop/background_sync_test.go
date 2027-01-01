package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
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

func waitBackgroundDone(t *testing.T, n *network, wg *sync.WaitGroup) {
	t.Helper()
	wg.Wait()
	for i := 0; i < 4 && n.background.stop != nil; i++ {
		n.tickBackground()
	}
	if n.background.stop != nil {
		t.Fatal("background sync did not finalize in tickBackground")
	}
}

func allArchivedIDs(t *testing.T, a *archive, id model.ID) []string {
	t.Helper()
	var ids []string
	var cursor inbox.Message
	for step := 0; step < 100; step++ {
		page, err := a.page(t.Context(), id, cursor)
		if err != nil {
			t.Fatal(err)
		}
		if len(page) == 0 {
			break
		}
		for _, m := range page {
			ids = append(ids, m.ID)
			cursor = m
		}
	}
	return ids
}

func TestCheckpointAtomicRollbackAndIsolation(t *testing.T) {
	root := t.TempDir()
	a, err := openArchive(root, "1001")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()

	// 1) Exact >2^53 cursor and g-prefix normalization round-trip encrypted on disk.
	const bigCursor = "9007199254740993"
	if err := a.flushPage(
		[]record{{id: "22", msg: inbox.Message{ID: "9007199254740992", At: 100, Text: "page-1"}}},
		&cloudCheckpoint{id: "g22", next: cloudCursor{mid: bigCursor, old: true}},
	); err != nil {
		t.Fatal(err)
	}
	got, err := a.resumeCloud(t.Context(), "22")
	if err != nil || got != (cloudCursor{mid: bigCursor, old: true}) {
		t.Fatalf("resumeCloud(22) = %+v, %v", got, err)
	}
	gotPrefixed, err := a.resumeCloud(t.Context(), "g22")
	if err != nil || gotPrefixed != got {
		t.Fatalf("resumeCloud(g22) = %+v, %v", gotPrefixed, err)
	}
	rawDB, err := os.ReadFile(filepath.Join(a.dir, "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(rawDB, []byte(bigCursor)) {
		t.Fatal("plaintext checkpoint cursor leaked into history.db")
	}

	// 2) Invalid checkpoint cursors and group IDs roll back BOTH messages and checkpoint.
	badCheckpoints := []cloudCheckpoint{
		{id: "22", next: cloudCursor{mid: "0"}},
		{id: "22", next: cloudCursor{mid: "   "}},
		{id: "22", next: cloudCursor{mid: " 123"}},
		{id: "22", next: cloudCursor{mid: "123\n456"}},
		{id: "22", next: cloudCursor{mid: "123\x00456"}},
		{id: "22", next: cloudCursor{mid: strings.Repeat("9", 129)}},
		{id: "", next: cloudCursor{mid: "123"}},
		{id: "u22", next: cloudCursor{mid: "123"}},
		{id: "bad-group", next: cloudCursor{mid: "123"}},
	}
	for i, bad := range badCheckpoints {
		rec := []record{{id: "22", msg: inbox.Message{ID: fmt.Sprintf("rollback-%d", i), At: int64(200 + i), Text: "must rollback"}}}
		if err := a.flushPage(rec, &bad); err == nil {
			t.Fatalf("case %d (%+v): expected error, got nil", i, bad)
		}
	}
	if ids := allArchivedIDs(t, a, "22"); len(ids) != 1 || ids[0] != "9007199254740992" {
		t.Fatalf("failed checkpoints leaked messages: %v", ids)
	}
	if cur, err := a.resumeCloud(t.Context(), "22"); err != nil || cur != got {
		t.Fatalf("failed checkpoints mutated cursor: got %+v want %+v (err=%v)", cur, got, err)
	}

	// 3) SQLite write failure (trigger abort on history insert) rolls back checkpoint advance.
	if _, err := a.db.Exec(`CREATE TRIGGER fail_hist_insert BEFORE INSERT ON history BEGIN SELECT RAISE(ABORT, 'disk full'); END;`); err != nil {
		t.Fatal(err)
	}
	err = a.flushPage(
		[]record{{id: "22", msg: inbox.Message{ID: "9007199254740994", At: 99, Text: "page-2"}}},
		&cloudCheckpoint{id: "22", next: cloudCursor{mid: "9007199254740995", old: true}},
	)
	if err == nil {
		t.Fatal("expected SQLite write failure")
	}
	if _, err := a.db.Exec(`DROP TRIGGER fail_hist_insert;`); err != nil {
		t.Fatal(err)
	}
	if cur, err := a.resumeCloud(t.Context(), "22"); err != nil || cur != got {
		t.Fatalf("SQLite write failure advanced cursor: got %+v want %+v", cur, got)
	}
	if ids := allArchivedIDs(t, a, "22"); len(ids) != 1 {
		t.Fatalf("SQLite write failure committed partial rows: %v", ids)
	}

	// 4) Cross-group ciphertext substitution fails AEAD authentication (key bound via AAD).
	var enc22 []byte
	if err := a.db.QueryRow("SELECT v FROM preferences WHERE k=?", a.checkpointKey("22")).Scan(&enc22); err != nil {
		t.Fatal(err)
	}
	if _, err := a.db.Exec("INSERT OR REPLACE INTO preferences(k,v) VALUES(?,?)", a.checkpointKey("23"), enc22); err != nil {
		t.Fatal(err)
	}
	if _, err := a.resumeCloud(t.Context(), "23"); err == nil {
		t.Fatal("accepted checkpoint ciphertext transplanted from another group")
	}
	// Invalid group ID rejected cleanly on resumeCloud.
	if _, err := a.resumeCloud(t.Context(), "u22"); err == nil {
		t.Fatal("resumeCloud accepted non-group direct ID")
	}

	// 5) Strict account isolation across separate accounts sharing root directory.
	other, err := openArchive(root, "2002")
	if err != nil {
		t.Fatal(err)
	}
	defer other.close()
	if cur, err := other.resumeCloud(t.Context(), "22"); err != nil || cur != (cloudCursor{mid: "0"}) {
		t.Fatalf("account isolation broken: other account got %+v, %v", cur, err)
	}
	if ids := allArchivedIDs(t, other, "22"); len(ids) != 0 {
		t.Fatalf("account isolation broken: other account saw messages %v", ids)
	}

	// 6) End-to-end syncSelection over mock HTTP CloudService (CORE-0151 GetRecentV2 + CORE-0149 GetOldV2)
	// with mid-page cancellation and clean resume.
	snap := zalo.SessionSnapshot{
		Version:        1,
		SelfID:         "1001",
		DecryptKey:     "MDEyMzQ1Njc4OWFiY2RlZg==",
		ServiceDomains: map[string]string{"group_cloud_message": "https://mock.invalid"},
	}
	rawSnap, _ := json.Marshal(snap)
	sessPath := filepath.Join(t.TempDir(), "session.json")
	if err := os.WriteFile(sessPath, rawSnap, 0600); err != nil {
		t.Fatal(err)
	}
	var routes []string
	var callNum int
	client, err := zalo.NewClient(zalo.Config{
		SessionFile: sessPath,
		HTTPClient: &http.Client{Transport: fakeTransport(func(req *http.Request) (*http.Response, error) {
			routes = append(routes, req.URL.Path)
			callNum++
			var body string
			switch callNum {
			case 1:
				// Group 50 page 1 (GetRecentV2) -> returns cursor to GetOldV2.
				body = `{"error_code":0,"data":{"groupId":"50","groupMsgs":[{"msgId":"9007199254741100","ts":500,"idTo":"g50","msgType":"webchat","content":"g50-p1"}],"lastMsgId":"9007199254741099","isOld":1,"hasMore":true}}`
			case 2:
				// Group 50 page 2 (GetOldV2) -> finishes group 50.
				body = `{"error_code":0,"data":{"groupId":"50","groupMsgs":[{"msgId":"9007199254741099","ts":499,"idTo":"g50","msgType":"webchat","content":"g50-p2"}],"lastMsgId":"0","isOld":1,"hasMore":false}}`
			default:
				// Group 51 page 1 (GetRecentV2) -> finishes group 51.
				body = `{"error_code":0,"data":{"groupId":"51","groupMsgs":[{"msgId":"9007199254741200","ts":600,"idTo":"g51","msgType":"webchat","content":"g51-p1"}],"hasMore":false}}`
			}
			return &http.Response{StatusCode: 200, Header: make(http.Header), Request: req, Body: io.NopCloser(strings.NewReader(body))}, nil
		})},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	// Cancel right after page 1 of group 50, verify checkpoint persisted, then resume to finish both groups.
	ctx, cancel := context.WithCancel(t.Context())
	done, rem, checked, err := syncSelection(ctx, a, []syncTarget{{id: "g50", name: "Nhóm 50"}, {id: "51", name: "Nhóm 51"}}, cloudReader(client), func(s string) {
		if strings.Contains(s, "Trang 1") {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) || done != 0 || checked != 1 || rem != 0 {
		t.Fatalf("mid-page cancel: done=%d rem=%d checked=%d err=%v", done, rem, checked, err)
	}
	if cur, err := a.resumeCloud(t.Context(), "50"); err != nil || cur != (cloudCursor{mid: "9007199254741099", old: true}) {
		t.Fatalf("checkpoint not saved before cancel: %+v, %v", cur, err)
	}

	done, rem, checked, err = syncSelection(t.Context(), a, []syncTarget{{id: "50", name: "Nhóm 50"}, {id: "51", name: "Nhóm 51"}}, cloudReader(client), nil)
	if err != nil || done != 2 || rem != 0 || checked != 2 {
		t.Fatalf("resume syncSelection: done=%d rem=%d checked=%d err=%v", done, rem, checked, err)
	}
	if strings.Join(routes, " ") != "/api/cm/getrecentv2 /api/cm/getoldv2 /api/cm/getrecentv2" {
		t.Fatalf("unexpected cloud routes: %v", routes)
	}
	if cur, err := a.resumeCloud(t.Context(), "50"); err != nil || cur.mid != "0" {
		t.Fatalf("group 50 checkpoint not cleared on finish: %+v, %v", cur, err)
	}
	if ids := allArchivedIDs(t, a, "50"); !slices.Equal(ids, []string{"9007199254741100", "9007199254741099"}) {
		t.Fatalf("group 50 messages = %v", ids)
	}
	if ids := allArchivedIDs(t, a, "51"); !slices.Equal(ids, []string{"9007199254741200"}) {
		t.Fatalf("group 51 messages = %v", ids)
	}
}

func TestCheckpointStalledAndLoopingCursorsRejected(t *testing.T) {
	a, err := openArchive(t.TempDir(), "1002")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()

	// 1) Stalled cursor (next == cur) rejected before writing page or advancing checkpoint.
	_, n, err := syncCloud(t.Context(), a, "60", cloudCursor{mid: "c1", old: true}, func(context.Context, model.ID, cloudCursor) (cloudBatch, error) {
		return cloudBatch{
			messages: []inbox.Message{{ID: "m-stalled", At: 10, Text: "must not store"}},
			next:     cloudCursor{mid: "c1", old: true},
			more:     true,
		}, nil
	}, func(int, int) {})
	if err == nil || n != 0 {
		t.Fatalf("stalled cursor not rejected: n=%d err=%v", n, err)
	}
	if ids := allArchivedIDs(t, a, "60"); len(ids) != 0 {
		t.Fatalf("stalled page wrote messages: %v", ids)
	}

	// 2) Short 2-step cycle within a batch (0 -> c1 -> c2 -> c1):
	// pages 1 and 2 succeed; page 3 looping back to c1 is rejected and checkpoint stays at c2.
	calls := 0
	_, n, err = syncCloud(t.Context(), a, "61", cloudCursor{mid: "0"}, func(_ context.Context, _ model.ID, cur cloudCursor) (cloudBatch, error) {
		calls++
		switch cur.mid {
		case "0":
			return cloudBatch{messages: []inbox.Message{{ID: "m1", At: 30, Text: "p1"}}, next: cloudCursor{mid: "c1", old: true}, more: true}, nil
		case "c1":
			return cloudBatch{messages: []inbox.Message{{ID: "m2", At: 20, Text: "p2"}}, next: cloudCursor{mid: "c2", old: true}, more: true}, nil
		case "c2":
			return cloudBatch{messages: []inbox.Message{{ID: "m3-loop", At: 10, Text: "loop"}}, next: cloudCursor{mid: "c1", old: true}, more: true}, nil
		default:
			return cloudBatch{}, fmt.Errorf("unexpected cursor %+v", cur)
		}
	}, func(int, int) {})
	if err == nil || calls != 3 || n != 2 {
		t.Fatalf("short cycle not caught cleanly: calls=%d n=%d err=%v", calls, n, err)
	}
	if cur, err := a.resumeCloud(t.Context(), "61"); err != nil || cur != (cloudCursor{mid: "c2", old: true}) {
		t.Fatalf("short cycle corrupted checkpoint: got %+v, %v", cur, err)
	}
	if ids := allArchivedIDs(t, a, "61"); !slices.Equal(ids, []string{"m1", "m2"}) {
		t.Fatalf("looping page committed messages: %v", ids)
	}

	// 3) Multi-batch cycle spanning >20 pages in Deep background sync mode:
	// group 62 loops every 40 pages (2 batches of 20 pages) back to batch-1 cursor,
	// while group 63 completes normally.
	wg := &sync.WaitGroup{}
	var pageSeq int
	nNet := &network{
		archive: a,
		ctx:     t.Context(),
		wg:      wg,
		background: backgroundSync{
			stepDelay: -1,
			fetch: func(_ context.Context, id model.ID, cur cloudCursor) (cloudBatch, error) {
				if id == "63" {
					return cloudBatch{messages: []inbox.Message{{ID: "g63-1", At: 100, Text: "ok"}}}, nil
				}
				pageSeq++
				// Cycle of length 40: 0 -> k1..k20 -> k21..k40 -> k1 (loops back to k1/k20 across batches!)
				var idx int
				if cur.mid != "0" {
					idx, _ = strconv.Atoi(strings.TrimPrefix(cur.mid, "k"))
				}
				nextIdx := (idx % 40) + 1
				msgID := fmt.Sprintf("g62-m%d", nextIdx)
				return cloudBatch{
					messages: []inbox.Message{{ID: msgID, At: int64(1000 - nextIdx), Text: msgID}},
					next:     cloudCursor{mid: fmt.Sprintf("k%d", nextIdx), old: true},
					more:     true,
				}, nil
			},
		},
	}
	nNet.startBackground(groupQueue{IDs: []model.ID{"62", "63"}, Total: 2, Deep: true})
	waitBackgroundDone(t, nNet, wg)

	if !nNet.background.failed {
		t.Fatal("expected multi-batch cycle to fail/defer looping group")
	}
	if nNet.background.queue.Completed != 1 || !slices.Equal(nNet.background.queue.IDs, []model.ID{"62"}) || nNet.background.queue.Deferred != 1 {
		t.Fatalf("unexpected queue after multi-batch cycle: %+v", nNet.background.queue)
	}
	if ids := allArchivedIDs(t, a, "63"); !slices.Equal(ids, []string{"g63-1"}) {
		t.Fatalf("healthy group 63 did not complete: %v", ids)
	}
	if pageSeq > 200 {
		t.Fatalf("cycle detector took too many pages (%d)", pageSeq)
	}
}

func TestBackgroundSyncPauseCrashRestartResume(t *testing.T) {
	root := t.TempDir()
	a, err := openArchive(root, "2001")
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var visited []string
	var n1 *network
	page2Started := make(chan struct{}, 1)

	fetch1 := func(ctx context.Context, id model.ID, cur cloudCursor) (cloudBatch, error) {
		mu.Lock()
		visited = append(visited, fmt.Sprintf("%s@%s", id, cur.mid))
		mu.Unlock()
		switch id {
		case "22":
			return cloudBatch{messages: []inbox.Message{{ID: "22-1", At: 100, Text: "g22"}}}, nil
		case "23":
			if cur.mid == "0" {
				return cloudBatch{
					messages: []inbox.Message{{ID: "23-1", At: 200, Text: "g23-p1"}},
					next:     cloudCursor{mid: "c23-p1", old: true},
					more:     true,
				}, nil
			}
			// Mid-page interruption on page 2 of group 23.
			select {
			case page2Started <- struct{}{}:
			default:
			}
			<-ctx.Done()
			return cloudBatch{}, ctx.Err()
		case "24":
			return cloudBatch{messages: []inbox.Message{{ID: "24-1", At: 300, Text: "g24"}}}, nil
		}
		return cloudBatch{}, fmt.Errorf("unexpected group %s", id)
	}

	wg1 := &sync.WaitGroup{}
	n1 = &network{
		archive:    a,
		ctx:        t.Context(),
		wg:         wg1,
		background: backgroundSync{fetch: fetch1, stepDelay: -1},
	}
	// Passing mixed g-prefix and duplicate ID verifies startBackground normalization/dedup.
	n1.startBackground(groupQueue{IDs: []model.ID{"g22", "23", "23", "24"}, Total: 4})
	select {
	case <-page2Started:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for group 23 page 2")
	}
	if !n1.pauseBackground() {
		t.Fatal("pauseBackground returned false while running")
	}
	waitBackgroundDone(t, n1, wg1)

	if n1.background.failed {
		t.Fatal("clean pause should not mark background sync as failed")
	}
	if n1.background.queue.Completed != 1 || n1.background.queue.Total != 3 || !slices.Equal(n1.background.queue.IDs, []model.ID{"23", "24"}) || n1.background.queue.Checked != 2 {
		t.Fatalf("unexpected paused queue: %+v", n1.background.queue)
	}

	// Simulate app crash/restart: close archive and reopen in a brand new network.
	if err := a.close(); err != nil {
		t.Fatal(err)
	}
	a2, err := openArchive(root, "2001")
	if err != nil {
		t.Fatal(err)
	}
	defer a2.close()

	var resumedCalls []string
	fetch2 := func(_ context.Context, id model.ID, cur cloudCursor) (cloudBatch, error) {
		resumedCalls = append(resumedCalls, fmt.Sprintf("%s@%s", id, cur.mid))
		switch id {
		case "23":
			if cur != (cloudCursor{mid: "c23-p1", old: true}) {
				return cloudBatch{}, fmt.Errorf("group 23 did not resume from checkpoint: got %+v", cur)
			}
			return cloudBatch{messages: []inbox.Message{{ID: "23-2", At: 199, Text: "g23-p2"}}}, nil
		case "24":
			return cloudBatch{messages: []inbox.Message{{ID: "24-1", At: 300, Text: "g24"}}}, nil
		default:
			return cloudBatch{}, fmt.Errorf("unexpected resumed group %s", id)
		}
	}
	wg2 := &sync.WaitGroup{}
	n2 := &network{
		archive:    a2,
		ctx:        t.Context(),
		wg:         wg2,
		background: backgroundSync{fetch: fetch2, stepDelay: -1},
	}
	n2.restoreQueue()
	if n2.background.unreadable || n2.background.failed {
		t.Fatalf("unexpected restore flags: unreadable=%v failed=%v", n2.background.unreadable, n2.background.failed)
	}
	if n2.background.queue.Completed != 1 || n2.background.queue.Total != 3 || n2.background.queue.Checked != 2 || !slices.Equal(n2.background.queue.IDs, []model.ID{"23", "24"}) {
		t.Fatalf("restored queue mismatch: %+v", n2.background.queue)
	}

	// Verify strict account isolation: another account sees no queue and no checkpoints.
	other, err := openArchive(root, "2002")
	if err != nil {
		t.Fatal(err)
	}
	defer other.close()
	otherNet := &network{archive: other}
	otherNet.restoreQueue()
	if otherNet.background.unreadable || len(otherNet.background.queue.IDs) != 0 || otherNet.background.queue.Total != 0 {
		t.Fatalf("queue leaked across accounts: %+v", otherNet.background)
	}

	// Resume on account 2001 and verify exact completion.
	n2.startBackground(n2.background.queue)
	waitBackgroundDone(t, n2, wg2)

	if n2.background.failed || len(n2.background.queue.IDs) != 0 || n2.background.queue.Completed != 3 || n2.background.queue.Checked != 4 {
		t.Fatalf("unexpected completed queue: %+v failed=%v", n2.background.queue, n2.background.failed)
	}
	if !slices.Equal(resumedCalls, []string{"23@c23-p1", "24@0"}) {
		t.Fatalf("unexpected resumed fetch calls: %v", resumedCalls)
	}
	for id, want := range map[model.ID][]string{
		"22": {"22-1"},
		"23": {"23-1", "23-2"},
		"24": {"24-1"},
	} {
		if got := allArchivedIDs(t, a2, id); !slices.Equal(got, want) {
			t.Fatalf("group %s archived=%v want=%v", id, got, want)
		}
		if cur, err := a2.resumeCloud(t.Context(), id); err != nil || cur.mid != "0" {
			t.Fatalf("group %s checkpoint not cleared: %+v, %v", id, cur, err)
		}
	}

	// Persisted queue key must be deleted once empty; reopen sees clean empty queue.
	n3 := &network{archive: a2}
	n3.restoreQueue()
	if n3.background.unreadable || len(n3.background.queue.IDs) != 0 {
		t.Fatalf("completed queue was not cleared from DB: %+v", n3.background)
	}

	// Tampered/corrupt persisted queue marks unreadable and refuses to overwrite on startBackground.
	if _, err := a2.db.Exec("INSERT OR REPLACE INTO preferences(k,v) VALUES(?,?)", queueKey, []byte("corrupt-ciphertext")); err != nil {
		t.Fatal(err)
	}
	nBad := &network{archive: a2, ctx: t.Context(), wg: &sync.WaitGroup{}, background: backgroundSync{fetch: fetch2, stepDelay: -1}}
	nBad.restoreQueue()
	if !nBad.background.unreadable {
		t.Fatal("corrupt persisted queue was not flagged unreadable")
	}
	nBad.startBackground(groupQueue{IDs: []model.ID{"99"}, Total: 1})
	if nBad.background.stop != nil {
		t.Fatal("startBackground started despite unreadable saved queue")
	}
	var stillCorrupt []byte
	if err := a2.db.QueryRow("SELECT v FROM preferences WHERE k=?", queueKey).Scan(&stillCorrupt); err != nil || string(stillCorrupt) != "corrupt-ciphertext" {
		t.Fatalf("startBackground overwrote corrupt saved queue: %q err=%v", stillCorrupt, err)
	}
}

func TestBackgroundSyncWriteFailureNeverAdvancesCursor(t *testing.T) {
	a, err := openArchive(t.TempDir(), "2003")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()

	failOnPage2 := true
	var calls []string
	fetch := func(_ context.Context, id model.ID, cur cloudCursor) (cloudBatch, error) {
		calls = append(calls, cur.mid)
		switch cur.mid {
		case "0":
			return cloudBatch{
				messages: []inbox.Message{{ID: "30-1", At: 300, Text: "page-1"}},
				next:     cloudCursor{mid: "p1", old: true},
				more:     true,
			}, nil
		case "p1":
			if failOnPage2 {
				if _, err := a.db.Exec(`CREATE TRIGGER block_p2 BEFORE INSERT ON history BEGIN SELECT RAISE(ABORT, 'simulated write error'); END;`); err != nil {
					return cloudBatch{}, err
				}
			}
			return cloudBatch{
				messages: []inbox.Message{{ID: "30-2", At: 200, Text: "page-2"}},
				next:     cloudCursor{mid: "p2", old: true},
				more:     true,
			}, nil
		case "p2":
			return cloudBatch{
				messages: []inbox.Message{{ID: "30-3", At: 100, Text: "page-3"}},
			}, nil
		default:
			return cloudBatch{}, fmt.Errorf("unexpected cursor %+v", cur)
		}
	}

	wg := &sync.WaitGroup{}
	n := &network{
		archive:    a,
		ctx:        t.Context(),
		wg:         wg,
		background: backgroundSync{fetch: fetch, stepDelay: -1},
	}
	n.startBackground(groupQueue{IDs: []model.ID{"30"}, Total: 1})
	waitBackgroundDone(t, n, wg)

	if !n.background.failed || n.background.queue.Deferred != 1 || !slices.Equal(n.background.queue.IDs, []model.ID{"30"}) {
		t.Fatalf("expected group 30 deferred after SQLite write failure: %+v failed=%v", n.background.queue, n.background.failed)
	}
	// Cursor MUST stay at p1 (NEVER advanced to p2) and page-2 message MUST NOT exist.
	if cur, err := a.resumeCloud(t.Context(), "30"); err != nil || cur != (cloudCursor{mid: "p1", old: true}) {
		t.Fatalf("cursor advanced across SQLite write failure: got %+v, %v", cur, err)
	}
	if ids := allArchivedIDs(t, a, "30"); !slices.Equal(ids, []string{"30-1"}) {
		t.Fatalf("partial write leaked after rollback: %v", ids)
	}

	// Clear write fault and retry from deferred queue.
	if _, err := a.db.Exec(`DROP TRIGGER block_p2;`); err != nil {
		t.Fatal(err)
	}
	failOnPage2 = false
	n.startBackground(n.background.queue)
	waitBackgroundDone(t, n, wg)

	if n.background.failed || len(n.background.queue.IDs) != 0 || n.background.queue.Completed != 1 {
		t.Fatalf("retry after write fault failed: %+v failed=%v", n.background.queue, n.background.failed)
	}
	if !slices.Equal(calls, []string{"0", "p1", "p1", "p2"}) {
		t.Fatalf("expected page 2 to replay from p1: calls=%v", calls)
	}
	if cur, err := a.resumeCloud(t.Context(), "30"); err != nil || cur.mid != "0" {
		t.Fatalf("checkpoint not cleared after retry completion: %+v, %v", cur, err)
	}
	if ids := allArchivedIDs(t, a, "30"); !slices.Equal(ids, []string{"30-1", "30-2", "30-3"}) {
		t.Fatalf("archived messages after retry = %v", ids)
	}
}

func TestBackgroundSyncRetryQueueAndIndividualRemoval(t *testing.T) {
	oldOnline, oldGroups, oldPeople, oldSheet := online, groups, people, sheet
	oldTitle, oldText, oldAction := modalTitle, modalText, modalAction
	defer func() {
		dismissSheet()
		online, groups, people, sheet = oldOnline, oldGroups, oldPeople, oldSheet
		modalTitle, modalText, modalAction = oldTitle, oldText, oldAction
	}()

	root := t.TempDir()
	a, err := openArchive(root, "2004")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if a != nil {
			_ = a.close()
		}
	}()

	// Pre-populate group 43 with an existing message AND a corrupted checkpoint blob
	// to verify corrupt checkpoint defers only group 43 without aborting healthy groups 44/45.
	if err := a.flush([]record{{id: "43", msg: inbox.Message{ID: "43-existing", At: 50, Text: "keep me"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.db.Exec("INSERT OR REPLACE INTO preferences(k,v) VALUES(?,?)", a.checkpointKey("43"), []byte("bad-cipher")); err != nil {
		t.Fatal(err)
	}

	fail41 := true
	fetch := func(_ context.Context, id model.ID, cur cloudCursor) (cloudBatch, error) {
		if id == "41" && fail41 {
			return cloudBatch{}, errors.New("temporary network error")
		}
		return cloudBatch{messages: []inbox.Message{{ID: id.String() + "-1", At: 100, Text: "msg-" + id.String()}}}, nil
	}

	wg := &sync.WaitGroup{}
	n := &network{
		archive:    a,
		ctx:        t.Context(),
		wg:         wg,
		background: backgroundSync{fetch: fetch, stepDelay: -1},
	}
	n.startBackground(groupQueue{
		IDs:    []model.ID{"41", "42", "43", "44", "45"},
		Total:  5,
		Cycles: map[model.ID]queueCycle{"43": {MID: "stale", Interval: 2}},
	})
	waitBackgroundDone(t, n, wg)

	// rotate(true) places each failed group at the head of the deferred tail,
	// so failing 41 then 43 while 42/44/45 complete leaves deferred ["43", "41"].
	if !n.background.failed || n.background.queue.Completed != 3 || n.background.queue.Deferred != 2 || !slices.Equal(n.background.queue.IDs, []model.ID{"43", "41"}) {
		t.Fatalf("unexpected retry queue state: %+v failed=%v", n.background.queue, n.background.failed)
	}
	for _, id := range []model.ID{"42", "44", "45"} {
		if ids := allArchivedIDs(t, a, id); !slices.Equal(ids, []string{id.String() + "-1"}) {
			t.Fatalf("healthy group %s did not sync: %v", id, ids)
		}
	}

	// Restart preserves Deferred=2 and sets failed=true accurately.
	if err := a.close(); err != nil {
		t.Fatal(err)
	}
	a = nil
	a, err = openArchive(root, "2004")
	if err != nil {
		t.Fatal(err)
	}

	wg2 := &sync.WaitGroup{}
	n = &network{
		archive:    a,
		ctx:        t.Context(),
		wg:         wg2,
		background: backgroundSync{fetch: fetch, stepDelay: -1},
	}
	n.restoreQueue()
	if !n.background.failed || n.background.queue.Deferred != 2 || !slices.Equal(n.background.queue.IDs, []model.ID{"43", "41"}) {
		t.Fatalf("restart lost deferred/failed state: %+v failed=%v", n.background.queue, n.background.failed)
	}

	// Individual removal write-failure rollback: queue in memory must stay unchanged if DB write fails.
	if _, err := a.db.Exec(`CREATE TRIGGER block_pref_write BEFORE INSERT ON preferences BEGIN SELECT RAISE(ABORT, 'pref write err'); END;`); err != nil {
		t.Fatal(err)
	}
	if err := n.removeQueuedGroup("43"); err == nil {
		t.Fatal("expected removeQueuedGroup error on DB failure")
	}
	if !slices.Equal(n.background.queue.IDs, []model.ID{"43", "41"}) || n.background.queue.Deferred != 2 || n.background.queue.Cycles["43"].MID != "stale" {
		t.Fatalf("failed removeQueuedGroup mutated in-memory queue: %+v", n.background.queue)
	}
	if _, err := a.db.Exec(`DROP TRIGGER block_pref_write;`); err != nil {
		t.Fatal(err)
	}

	// Individual group removal through queueDetails UI confirmation removes group 43 cleanly
	// (including its cycle entry on disk) while preserving its archived messages.
	online = n
	groups = &groupView{rows: []inbox.Row{{ID: "41"}, {ID: "43"}}}
	people = []thread{{name: "Nhóm 41"}, {name: "Nhóm 43"}}
	queueDetails()
	if sheet == nil || len(sheet.rows) != 2 || sheet.rows[0].title != "Nhóm 43" || !strings.Contains(sheet.rows[0].detail, "thử lại") {
		t.Fatalf("unexpected queueDetails sheet: %+v", sheet)
	}
	sheet.selectAt(0) // select "Nhóm 43"
	if modalAction == nil {
		t.Fatal("queueDetails did not open confirmation modal")
	}
	modalAction()
	modalAction = nil

	if !slices.Equal(n.background.queue.IDs, []model.ID{"41"}) || n.background.queue.Deferred != 1 || n.background.queue.Total != 4 {
		t.Fatalf("queue after UI removal of 43: %+v", n.background.queue)
	}
	if _, stillHasCycle := n.background.queue.Cycles["43"]; stillHasCycle {
		t.Fatal("removed group cycle stayed in memory")
	}
	// Verify disk copy also removed group 43 and its cycle, while keeping archived message "43-existing".
	var persisted groupQueue
	if err := a.readSetting(queueKey, &persisted); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(persisted.IDs, []model.ID{"41"}) || persisted.Cycles["43"].MID != "" {
		t.Fatalf("persisted queue still contains removed group 43: %+v", persisted)
	}
	if ids := allArchivedIDs(t, a, "43"); !slices.Equal(ids, []string{"43-existing"}) {
		t.Fatalf("removing group 43 from queue deleted archived messages: %v", ids)
	}

	// Retry remaining deferred group 41 now that network is healthy.
	fail41 = false
	n.startBackground(n.background.queue)
	waitBackgroundDone(t, n, wg2)
	if n.background.failed || len(n.background.queue.IDs) != 0 || n.background.queue.Completed != 4 {
		t.Fatalf("retry of group 41 failed: %+v failed=%v", n.background.queue, n.background.failed)
	}
	if ids := allArchivedIDs(t, a, "41"); !slices.Equal(ids, []string{"41-1"}) {
		t.Fatalf("group 41 message missing after retry: %v", ids)
	}

	// Circuit-breaker: 3 consecutive failures stop early while preserving untouched pending group 54.
	var attempted []model.ID
	wg3 := &sync.WaitGroup{}
	nFail := &network{
		archive: a,
		ctx:     t.Context(),
		wg:      wg3,
		background: backgroundSync{
			stepDelay: -1,
			fetch: func(_ context.Context, id model.ID, _ cloudCursor) (cloudBatch, error) {
				attempted = append(attempted, id)
				return cloudBatch{}, errors.New("server down")
			},
		},
	}
	nFail.startBackground(groupQueue{IDs: []model.ID{"51", "52", "53", "54"}, Total: 4})
	waitBackgroundDone(t, nFail, wg3)
	if !nFail.background.failed || nFail.background.queue.Deferred != 3 || !slices.Equal(attempted, []model.ID{"51", "52", "53"}) {
		t.Fatalf("3-failure circuit breaker mismatch: attempted=%v queue=%+v failed=%v", attempted, nFail.background.queue, nFail.background.failed)
	}
	if !slices.Equal(nFail.background.queue.IDs, []model.ID{"54", "53", "52", "51"}) {
		t.Fatalf("pending group 54 not kept ahead of deferred tail: %v", nFail.background.queue.IDs)
	}
	// Removing all 3 deferred groups clears failed status while keeping pending group 54.
	for _, id := range []model.ID{"51", "52", "53"} {
		if err := nFail.removeQueuedGroup(id); err != nil {
			t.Fatal(err)
		}
	}
	if nFail.background.failed || nFail.background.queue.Deferred != 0 || !slices.Equal(nFail.background.queue.IDs, []model.ID{"54"}) {
		t.Fatalf("clearing deferred groups did not reset failed flag: %+v failed=%v", nFail.background.queue, nFail.background.failed)
	}
}

func TestCheckpointGroupOfflineCMRoute(t *testing.T) {
	snap := zalo.SessionSnapshot{
		Version:    1,
		SelfID:     "1001",
		DecryptKey: "MDEyMzQ1Njc4OWFiY2RlZg==",
		ServiceDomains: map[string]string{
			"conversation": "https://mock.invalid",
		},
	}
	rawSnap, _ := json.Marshal(snap)
	sessPath := filepath.Join(t.TempDir(), "session.json")
	if err := os.WriteFile(sessPath, rawSnap, 0600); err != nil {
		t.Fatal(err)
	}
	var routes []string
	failNext := false
	client, err := zalo.NewClient(zalo.Config{
		SessionFile: sessPath,
		HTTPClient: &http.Client{Transport: fakeTransport(func(req *http.Request) (*http.Response, error) {
			routes = append(routes, req.URL.Path)
			if failNext {
				return &http.Response{
					StatusCode: 200,
					Header:     make(http.Header),
					Request:    req,
					Body:       io.NopCloser(strings.NewReader(`{"error_code":500,"error_message":"mock failure"}`)),
				}, nil
			}
			if req.URL.Path != "/api/conv/cm/grOfl" {
				return nil, fmt.Errorf("unexpected path %s", req.URL.Path)
			}
			return &http.Response{
				StatusCode: 200,
				Header:     make(http.Header),
				Request:    req,
				Body:       io.NopCloser(strings.NewReader(`{"error_code":0,"data":{"groupIds":["g70","71","70","invalid"]}}`)),
			}, nil
		})},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	offlineGroups, err := fetchGroupOfflineCM(t.Context(), client, map[string]any{"src": 1}, "0", "0")
	if err != nil || !slices.Equal(offlineGroups, []model.ID{"70", "71"}) {
		t.Fatalf("fetchGroupOfflineCM = %v, %v", offlineGroups, err)
	}
	if strings.Join(routes, " ") != "/api/conv/cm/grOfl" {
		t.Fatalf("unexpected conv routes: %v", routes)
	}

	// Non-zero error_code must return an error, never fake empty success.
	failNext = true
	if _, err := fetchGroupOfflineCM(t.Context(), client, nil, "0", "0"); err == nil {
		t.Fatal("expected error on non-zero error_code for GetGroupOfflineCM")
	}
}
