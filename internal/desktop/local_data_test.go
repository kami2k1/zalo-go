package desktop

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestLocalDataStatsAndAccountIsolation(t *testing.T) {
	if got := dataSize(-5); got != "0 byte" {
		t.Fatalf("negative dataSize: %q", got)
	}
	if got := dataSize(512); got != "512 byte" {
		t.Fatalf("byte dataSize: %q", got)
	}
	if got := dataSize(2048); got != "2.0 KiB" {
		t.Fatalf("KiB dataSize: %q", got)
	}
	if got := dataSize(3 << 20); got != "3.0 MiB" {
		t.Fatalf("MiB dataSize: %q", got)
	}
	if got := dataSize(2 << 30); got != "2.0 GiB" {
		t.Fatalf("GiB dataSize: %q", got)
	}

	root := t.TempDir()
	accA, err := openArchive(root, "1001")
	if err != nil {
		t.Fatal(err)
	}
	defer accA.close()
	accB, err := openArchive(root, "2002")
	if err != nil {
		t.Fatal(err)
	}
	defer accB.close()

	if accA.dir == accB.dir {
		t.Fatalf("accounts share directory: %s", accA.dir)
	}

	// Populate Account A:
	// - u1: 3 active messages + 1 recalled message
	// - 500 (group): 2 large active messages
	// - u2 (recalled-only): 1 message then forgotten
	// - u3 (hidden): 2 active messages
	if err := accA.flush([]record{
		{id: "u1", msg: inbox.Message{ID: "1", At: 1000, Text: "Chào buổi sáng"}},
		{id: "u1", msg: inbox.Message{ID: "2", At: 2000, Text: "Tin sẽ thu hồi"}},
		{id: "u1", msg: inbox.Message{ID: "3", At: 3000, Text: "Hẹn gặp chiều nay"}},
		{id: "u1", msg: inbox.Message{ID: "4", At: 4000, Text: "Xác nhận lịch"}},
		{id: "500", msg: inbox.Message{ID: "10", At: 5000, Text: strings.Repeat("Nội dung dài ", 40)}},
		{id: "500", msg: inbox.Message{ID: "11", At: 6000, Text: strings.Repeat("Báo cáo chi tiết ", 40)}},
		{id: "u2", msg: inbox.Message{ID: "20", At: 7000, Text: "Sẽ xóa hết"}},
		{id: "u3", msg: inbox.Message{ID: "30", At: 8000, Text: "Tin hội thoại ẩn 1"}},
		{id: "u3", msg: inbox.Message{ID: "31", At: 9000, Text: "Tin hội thoại ẩn 2"}},
	}); err != nil {
		t.Fatal(err)
	}
	accA.Forget("u1", "2")
	accA.Forget("u2", "20")
	accA.drain()

	// Populate Account B with same thread ID "u1" to verify strict per-account isolation.
	if err := accB.flush([]record{
		{id: "u1", msg: inbox.Message{ID: "b1", At: 99000, Text: "Tài khoản B riêng biệt"}},
	}); err != nil {
		t.Fatal(err)
	}

	ctx := t.Context()
	statsA, diskA, err := accA.threadStats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if diskA <= 0 || len(statsA) != 4 {
		t.Fatalf("unexpected statsA: len=%d disk=%d", len(statsA), diskA)
	}
	// Group 500 has the largest encrypted byte payload, so it must sort first.
	if !bytes.Equal(statsA[0].thread, accA.tag("500")[:12]) {
		t.Fatalf("expected group 500 first by size, got %x", statsA[0].thread)
	}

	// Verify exact per-thread counts, timestamps, and encrypted SQLite payload byte sizes.
	verifyThread := func(a *archive, id model.ID, wantCount, wantRemoved, wantFirst, wantLast int64) {
		t.Helper()
		st, err := a.threadStat(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		var rawBytes int64
		if err := a.db.QueryRowContext(ctx, "SELECT coalesce(sum(length(body)),0) FROM history WHERE thread=? AND hidden=0", a.tag(id.String())[:12]).Scan(&rawBytes); err != nil {
			t.Fatal(err)
		}
		if st.count != wantCount || st.removed != wantRemoved || st.size != rawBytes || st.first != wantFirst || st.last != wantLast {
			t.Fatalf("thread %s stat mismatch: got %+v want count=%d removed=%d size=%d first=%d last=%d", id, st, wantCount, wantRemoved, rawBytes, wantFirst, wantLast)
		}
		if wantCount > 0 && st.size <= 0 {
			t.Fatalf("thread %s expected positive encrypted size", id)
		}
	}
	verifyThread(accA, "u1", 3, 1, 1000, 4000)
	verifyThread(accA, "500", 2, 0, 5000, 6000)
	verifyThread(accA, "u2", 0, 1, 0, 0)
	verifyThread(accA, "u3", 2, 0, 8000, 9000)
	verifyThread(accA, "missing", 0, 0, 0, 0)

	// Verify Account B isolation: ONLY its own 1 message in u1, zero visibility into A.
	statsB, diskB, err := accB.threadStats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if diskB <= 0 || len(statsB) != 1 || statsB[0].count != 1 {
		t.Fatalf("account B isolation broken: stats=%+v disk=%d", statsB, diskB)
	}
	verifyThread(accB, "u1", 1, 0, 99000, 99000)
	verifyThread(accB, "500", 0, 0, 0, 0)
	if hits, err := accB.globalSearch(ctx, []model.ID{"u1", "500"}, "Báo cáo", 0); err != nil || len(hits) != 0 {
		t.Fatalf("account B search leaked A data: %+v %v", hits, err)
	}
	if m := accB.find(ctx, "u1", "Hẹn gặp", inbox.Message{}, 1); m.err != nil || len(m.page) != 0 {
		t.Fatalf("account B find leaked A data: %+v", m)
	}

	// Verify UI sheets: localDataMenu hides locked/hidden chats and zero-count recalled-only threads.
	oldG, oldN, oldPeople, oldSheet := groups, online, people, sheet
	defer func() {
		dismissSheet()
		groups, online, people, sheet = oldG, oldN, oldPeople, oldSheet
	}()
	people = []thread{{name: "An"}, {name: "Nhóm 500"}, {name: "Đã xóa"}, {name: "Ẩn"}}
	groups = &groupView{
		rows: []inbox.Row{
			{ID: "u1", Name: "An", Direct: true},
			{ID: "500", Name: "Nhóm 500", Members: 3},
			{ID: "u2", Name: "Đã xóa", Direct: true},
			{ID: "u3", Name: "Ẩn", Direct: true},
		},
	}
	wg := &sync.WaitGroup{}
	online = &network{archive: accA, c: &zalo.Client{}, ctx: ctx, wg: wg, hidden: knownHiddenState()}
	online.hidden.snapshot.Threads["u3"] = true

	localDataMenu()
	wg.Wait()
	if sheet == nil || !sheet.poll() {
		t.Fatal("localDataMenu did not finish")
	}
	if sheet.title != "Dữ liệu trên máy · 5 tin" {
		t.Fatalf("unexpected localDataMenu title: %q", sheet.title)
	}
	// Rows: [0] retention setting, [1] Nhóm 500 (2 tin), [2] An (3 tin). u2 (0 tin) & u3 (hidden) excluded!
	if len(sheet.rows) != 3 || sheet.rows[1].title != "Nhóm 500" || sheet.rows[2].title != "An" {
		t.Fatalf("unexpected localDataMenu rows: %+v", sheet.rows)
	}
	dismissSheet()

	// threadLocalData blocked on locked hidden chat u3.
	threadLocalData("u3", "Ẩn")
	if sheet != nil {
		t.Fatal("threadLocalData opened for locked hidden chat")
	}
	// threadLocalData allowed on unlocked hidden chat u3, and dismisses if locked before poll!
	online.hidden.unlockedUntil = time.Now().Add(time.Minute)
	threadLocalData("u3", "Ẩn")
	if sheet == nil || !sheet.hidden {
		t.Fatal("expected hidden sheet for unlocked hidden chat")
	}
	wg.Wait()
	online.hidden.unlockedUntil = time.Now().Add(-time.Second)
	sheet.poll()
	if sheet != nil {
		t.Fatal("threadLocalData did not dismiss when hidden chat locked mid-flight")
	}
}

func TestLocalDataExportJSONLAndCancellation(t *testing.T) {
	root := t.TempDir()
	accA, err := openArchive(root, "3001")
	if err != nil {
		t.Fatal(err)
	}
	defer accA.close()
	accB, err := openArchive(root, "3002")
	if err != nil {
		t.Fatal(err)
	}
	defer accB.close()

	now := time.Now().UnixMilli()
	var recs []record
	// 140 normal messages (>2 batches of 64), plus 2 recalled and 2 TTL messages.
	for i := 1; i <= 140; i++ {
		text := fmt.Sprintf("Tin tiếng Việt số %d\nDòng thứ hai 🔥", i)
		recs = append(recs, record{id: "u10", msg: inbox.Message{
			ID:     strconv.Itoa(i),
			At:     now - int64(200-i)*1000,
			Sender: "Minh",
			Text:   text,
		}})
	}
	recs = append(recs,
		record{id: "u10", msg: inbox.Message{ID: "901", At: now - 10, Text: "Phải bị loại (thu hồi)"}},
		record{id: "u10", msg: inbox.Message{ID: "902", At: now - 9, Text: "Phải bị loại (tự xóa)", Expires: now + 60000}},
		record{id: "u20", msg: inbox.Message{ID: "903", At: now - 8, Text: "Hội thoại khác"}},
	)
	if err := accA.flush(recs); err != nil {
		t.Fatal(err)
	}
	accA.Forget("u10", "901")
	accA.drain()

	if err := accB.flush([]record{
		{id: "u10", msg: inbox.Message{ID: "b-only", At: now, Text: "Chỉ thuộc tài khoản B"}},
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Happy path export with multi-batch progress and tricky filename (long / illegal chars).
	exportDir := filepath.Join(t.TempDir(), "exports")
	var progress []int64
	trickyName := "Nhóm / *:?" + strings.Repeat(" dài", 60)
	path, count, err := accA.exportChatToDir(t.Context(), exportDir, "u10", trickyName, nil, func(n int64) {
		progress = append(progress, n)
	})
	if err != nil {
		t.Fatal(err)
	}
	if count != 140 || !strings.HasSuffix(path, ".jsonl") || len(progress) < 3 {
		t.Fatalf("unexpected export result: count=%d path=%q progress=%v", count, path, progress)
	}

	// Parse and verify every single JSONL line.
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	if !sc.Scan() {
		t.Fatal("missing JSONL header")
	}
	var hdr struct {
		Format, Name string
		Thread       model.ID
		Exported     int64
	}
	if err := json.Unmarshal(sc.Bytes(), &hdr); err != nil {
		t.Fatal(err)
	}
	if hdr.Format != "ZaloGo-JSONL-v1" || hdr.Thread != "u10" || hdr.Name != trickyName || hdr.Exported <= 0 {
		t.Fatalf("bad JSONL header: %+v", hdr)
	}
	lineCount := 0
	for sc.Scan() {
		var m inbox.Message
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			t.Fatalf("line %d invalid JSON: %v", lineCount+1, err)
		}
		if m.ID == "901" || m.ID == "902" || m.ID == "903" || m.ID == "b-only" || m.Recalled || m.Expires != 0 {
			t.Fatalf("excluded message leaked into export: %+v", m)
		}
		lineCount++
		wantText := fmt.Sprintf("Tin tiếng Việt số %d\nDòng thứ hai 🔥", lineCount)
		if m.ID != strconv.Itoa(lineCount) || m.Text != wantText {
			t.Fatalf("line %d mismatch: got ID=%q Text=%q", lineCount, m.ID, m.Text)
		}
	}
	if err := sc.Err(); err != nil || lineCount != 140 {
		t.Fatalf("exported lines=%d err=%v", lineCount, err)
	}

	// 2. Nil report callback + empty name still produces valid .jsonl and exports Account B in isolation.
	dirB := filepath.Join(t.TempDir(), "exportsB")
	pathB, countB, err := accB.exportChatToDir(t.Context(), dirB, "u10", "   ", nil, nil)
	if err != nil || countB != 1 || !strings.HasSuffix(pathB, ".jsonl") {
		t.Fatalf("account B export failed: path=%q count=%d err=%v", pathB, countB, err)
	}
	rawB, err := os.ReadFile(pathB)
	if err != nil || !bytes.Contains(rawB, []byte("Chỉ thuộc tài khoản B")) || bytes.Contains(rawB, []byte("Tin tiếng Việt số 1")) {
		t.Fatalf("account B export leaked or missing data: err=%v", err)
	}

	// 3. Cancellation BEFORE starting: creates zero files.
	preCancelDir := filepath.Join(t.TempDir(), "pre-cancel")
	canceledCtx, cancelFn := context.WithCancel(t.Context())
	cancelFn()
	if p, _, err := accA.exportChatToDir(canceledCtx, preCancelDir, "u10", "An", nil, nil); !errors.Is(err, context.Canceled) || p != "" {
		t.Fatalf("pre-canceled ctx expected Canceled & empty path, got p=%q err=%v", p, err)
	}
	if _, err := os.Stat(preCancelDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("pre-canceled export should not create directory/files: %v", err)
	}

	// 4. Mid-export cancellation via stop channel: deletes partial file cleanly!
	stopDir := filepath.Join(t.TempDir(), "stop-mid")
	stopCh := make(chan struct{}, 1)
	p, n, err := accA.exportChatToDir(t.Context(), stopDir, "u10", "An", stopCh, func(exported int64) {
		if exported >= 64 {
			select {
			case stopCh <- struct{}{}:
			default:
			}
		}
	})
	if !errors.Is(err, context.Canceled) || p != "" || n == 0 || n >= 140 {
		t.Fatalf("mid-export stop failed: p=%q n=%d err=%v", p, n, err)
	}
	entries, err := os.ReadDir(stopDir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("partial export file left behind after stop cancel: entries=%v err=%v", entries, err)
	}

	// 5. Mid-export cancellation via context cancel: deletes partial file cleanly!
	ctxDir := filepath.Join(t.TempDir(), "ctx-mid")
	midCtx, midCancel := context.WithCancel(t.Context())
	p, n, err = accA.exportChatToDir(midCtx, ctxDir, "u10", "An", nil, func(exported int64) {
		if exported >= 64 {
			midCancel()
		}
	})
	if !errors.Is(err, context.Canceled) || p != "" || n == 0 || n >= 140 {
		t.Fatalf("mid-export ctx cancel failed: p=%q n=%d err=%v", p, n, err)
	}
	entries, err = os.ReadDir(ctxDir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("partial export file left behind after ctx cancel: entries=%v err=%v", entries, err)
	}

	// 6. End-to-end exportChat using temp home directory (never touches real Downloads!).
	fakeHome := t.TempDir()
	t.Setenv("USERPROFILE", fakeHome)
	t.Setenv("HOME", fakeHome)
	homePath, homeCount, err := accA.exportChat(t.Context(), "u10", "Bạn Thân", nil, nil)
	if err != nil || homeCount != 140 {
		t.Fatalf("exportChat to temp home failed: count=%d err=%v", homeCount, err)
	}
	wantDir := filepath.Join(fakeHome, "Downloads", "ZaloGo", "Exports")
	if filepath.Dir(homePath) != wantDir {
		t.Fatalf("expected export in %q, got %q", wantDir, homePath)
	}
}

func TestLocalDataAutosaveAndShutdown(t *testing.T) {
	oldG, oldN, oldSel, oldTheme, oldDraft, oldEditor, oldReply, oldExit, oldLocal, oldToast := groups, online, selected, theme, draft, editor, replyTo, exitRequested, local, toast
	defer func() {
		groups, online, selected, theme, draft, editor, replyTo, exitRequested, local, toast = oldG, oldN, oldSel, oldTheme, oldDraft, oldEditor, oldReply, oldExit, oldLocal, oldToast
	}()
	local = nil
	exitRequested = false

	root := t.TempDir()
	accA, err := openArchive(root, "4001")
	if err != nil {
		t.Fatal(err)
	}
	accB, err := openArchive(root, "4002")
	if err != nil {
		t.Fatal(err)
	}
	defer accB.close()

	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("u1", "Một", 0)
	s.Describe("u2", "Hai", 0)
	groups = &groupView{
		store: s,
		rows:  []inbox.Row{{ID: "u1", Direct: true}, {ID: "u2", Direct: true}},
	}
	selected = 0
	theme = night
	openDraft("", "")
	currentDraft().insert("Bản nháp bí mật tiếng Việt")
	currentDraft().toggleStyle("b")
	replyTo = &inbox.Message{ID: "msg-55", At: 1000, Text: "Tin gốc", Plain: true}

	wg := &sync.WaitGroup{}
	online = &network{
		archive:    accA,
		ctx:        t.Context(),
		wg:         wg,
		current:    "u1",
		drafts:     map[model.ID]string{},
		draftMarks: map[model.ID]string{},
		pins:       map[model.ID]bool{"u2": true},
		hidden:     knownHiddenState(),
	}

	// 1. Periodic autosave persists draft, rich marks, quote ID, dark theme, pins, selected thread.
	t0 := time.Now()
	online.autosave(t0)
	wg.Wait()
	online.autosave(t0.Add(100 * time.Millisecond)) // drains pending
	if online.saver.pending != nil || online.saver.dirty {
		t.Fatalf("periodic autosave did not finish cleanly: pending=%v dirty=%v", online.saver.pending != nil, online.saver.dirty)
	}

	// Throttled inside 1200ms window: editing draft does not start another save yet.
	currentDraft().insert(" + thêm nữa")
	online.autosave(t0.Add(500 * time.Millisecond))
	if online.saver.pending != nil {
		t.Fatal("autosave ignored 1200ms throttle")
	}

	// 2. Clean shutdown flushAutosave immediately persists un-throttled edits & theme changes!
	theme = day
	if err := online.flushAutosave(); err != nil {
		t.Fatal(err)
	}

	// Verify encrypted at rest (no plaintext in history.db).
	if err := accA.close(); err != nil {
		t.Fatal(err)
	}
	rawDB, err := os.ReadFile(filepath.Join(accA.dir, "history.db"))
	if err != nil || bytes.Contains(rawDB, []byte("Bản nháp bí mật")) {
		t.Fatalf("plaintext draft leaked on disk: err=%v", err)
	}

	// Reopen Account A and verify every single preference & draft mark survived!
	accA2, err := openArchive(root, "4001")
	if err != nil {
		t.Fatal(err)
	}
	defer accA2.close()
	pA, err := accA2.prefs()
	if err != nil {
		t.Fatal(err)
	}
	if pA.Selected != "u1" || pA.Dark || !pA.Pins["u2"] || pA.Drafts["u1"] != "Bản nháp bí mật tiếng Việt + thêm nữa" {
		t.Fatalf("reopened prefs mismatch: %+v", pA)
	}
	if draftQuoteID(pA.DraftMarks["u1"]) != "msg-55" {
		t.Fatalf("lost quote ID in draft marks: %q", pA.DraftMarks["u1"])
	}
	if len(decodeDraftMarks(pA.Drafts["u1"], pA.DraftMarks["u1"]).styles) != 1 {
		t.Fatalf("lost rich text style in draft marks: %q", pA.DraftMarks["u1"])
	}

	// Verify Account B has zero prefs from Account A!
	pB, err := accB.prefs()
	if err != nil {
		t.Fatal(err)
	}
	if pB.Selected != "" || len(pB.Drafts) != 0 || len(pB.Pins) != 0 {
		t.Fatalf("account B prefs contaminated: %+v", pB)
	}

	// 3. Blocked saver & exitRequested must NEVER overwrite stored prefs.
	online.archive = accA2
	online.saver.blocked = true
	draft = "Không được ghi đè"
	if err := online.flushAutosave(); err != nil {
		t.Fatal(err)
	}
	online.saver.blocked = false
	exitRequested = true
	if err := online.flushAutosave(); err != nil {
		t.Fatal(err)
	}
	exitRequested = false
	pAfter, err := accA2.prefs()
	if err != nil || pAfter.Drafts["u1"] != "Bản nháp bí mật tiếng Việt + thêm nữa" {
		t.Fatalf("blocked/exitRequested overwrote prefs: %+v %v", pAfter, err)
	}

	// 4. Failed periodic save sets dirty=true and retries after 10s backoff!
	errCh := make(chan error, 1)
	errCh <- errors.New("disk busy")
	online.saver = autosaveState{pending: errCh}
	toast = ""
	if !online.autosave(t0) || !online.saver.dirty || toast == "" {
		t.Fatalf("failed periodic autosave did not schedule retry: dirty=%v toast=%q", online.saver.dirty, toast)
	}
	// Within 10s backoff, must not start retry.
	online.autosave(t0.Add(5 * time.Second))
	if online.saver.pending != nil {
		t.Fatal("retried before 10s backoff")
	}
	// After 10s backoff, retry runs and succeeds.
	openDraft("Bản nháp sau khi thử lại", "")
	replyTo = nil
	online.autosave(t0.Add(11 * time.Second))
	wg.Wait()
	online.autosave(t0.Add(11*time.Second + 100*time.Millisecond))
	pRetry, err := accA2.prefs()
	if err != nil || pRetry.Drafts["u1"] != "Bản nháp sau khi thử lại" {
		t.Fatalf("retry did not persist updated draft: %+v %v", pRetry, err)
	}

	// 5. Sample mode periodic autosave + clean shutdown saveShutdown preserves draft, marks, dark mode, selected.
	samplePath := filepath.Join(t.TempDir(), "sample.db")
	db, err := openSample(samplePath)
	if err != nil {
		t.Fatal(err)
	}
	local = db
	groups = &groupView{older: -1, lastSelected: -1}
	people = nil
	theme = day
	db.selectThread(3)
	openDraft("", "")
	currentDraft().insert("Nháp mẫu lưu tự động")
	theme = night
	db.autosave(time.Now().Add(2 * time.Second))
	if db.pref("dark") != "true" || db.drafts[3] != "Nháp mẫu lưu tự động" {
		t.Fatalf("sample periodic autosave missed dark/draft: dark=%q draft=%q", db.pref("dark"), db.drafts[3])
	}
	// Edit again and invoke clean shutdown without waiting for next autosave tick.
	currentDraft().insert(" · đóng sạch")
	if err := db.saveShutdown(); err != nil {
		t.Fatal(err)
	}
	db2, err := openSample(samplePath)
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	if db2.pref("dark") != "true" || db2.pref("selected") != "3" || db2.drafts[3] != "Nháp mẫu lưu tự động · đóng sạch" {
		t.Fatalf("sample clean shutdown lost state: dark=%q sel=%q draft=%q", db2.pref("dark"), db2.pref("selected"), db2.drafts[3])
	}
	// Posting a message clears lastMarks and drafts cleanly.
	local = db2
	db2.selectThread(3)
	if !db2.post(3, draft, "", -1) {
		t.Fatal("sample post failed")
	}
	if db2.lastMarks != "" || db2.drafts[3] != "" || draft != "" {
		t.Fatalf("sample post did not clear draft state: lastMarks=%q drafts=%q draft=%q", db2.lastMarks, db2.drafts[3], draft)
	}
}
