package desktop

import (
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"

	"zalo-go/internal/inbox"
	"zalo-go/internal/syncwire"
)

// Full-size local replay. The SDL event loop never uses the worker's
// connection. No account, external network or profile is opened.
func TestPhoneLargeImportResidentSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" || os.Getenv("ZALOGO_STRESS_PHONE") != "1" {
		t.Skip("opt-in large SDL import")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer saveSyncP2UIState()()
	oldRef, oldMgr, oldTick := transferStatusSheetRef, transferStatusSheetManager, transferStatusNextTick
	defer func() {
		transferStatusSheetRef, transferStatusSheetManager, transferStatusNextTick = oldRef, oldMgr, oldTick
	}()
	live = false
	W, H = 1100, 800
	initSDL(true)
	defer shutdown()
	root := t.TempDir()
	const self = "91101"
	a, err := openArchive(root, self)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if a != nil {
			a.Close()
		}
	}()
	if err := a.writeSetting("sync-probe", true); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	n := &network{ctx: ctx, archive: a, bgSyncActions: make(chan func(), 8)}
	online = n
	m := NewPhoneTransferManager(PhoneTransferConfig{SelfID: self})
	m.mode, m.state = ModePhoneTransferV2, TransferReceiving
	phoneTransferBindings.Store(n, &networkTransferBinding{mgr: m, unbind: func() {}})
	defer phoneTransferBindings.Delete(n)
	bindBackgroundTransferUIListener(n, m)
	openPhoneTransferStatusSheet(m)
	defer dismissSheet()
	// The setting and history probes deliberately add read contention. Keep
	// their latency separate from the actual SDL status sheet work.
	var phases [5][]time.Duration
	measure := func() error {
		started := time.Now()
		var ok bool
		if err := a.readSetting("sync-probe", &ok); err != nil || !ok {
			return fmt.Errorf("read preference: %v", err)
		}
		setting := time.Now()
		if _, err := a.page(ctx, "204", inbox.Message{}); err != nil {
			return err
		}
		page := time.Now()
		refreshPhoneTransferUI(n)
		status := time.Now()
		fill(0, 0, W, H, theme.bg)
		sheet.draw()
		draw := time.Now()
		api.RenderPresent(renderer)
		present := time.Now()
		for i, d := range [...]time.Duration{setting.Sub(started), page.Sub(setting), status.Sub(page), draw.Sub(status), present.Sub(draw)} {
			phases[i] = append(phases[i], d)
		}
		return nil
	}
	if err := measure(); err != nil {
		t.Fatal(err)
	}
	for i := range phases {
		phases[i] = phases[i][:0]
	}
	count := 435454
	if value := os.Getenv("ZALOGO_STRESS_PHONE_COUNT"); value != "" {
		n, err := strconv.Atoi(value)
		if err != nil || n < 100000 || n > 2000000 {
			t.Fatal("expected 100000 to 2000000 synthetic messages")
		}
		count = n
	}
	const perPackage = 1800
	const groupsN = 60
	store := &archiveTransferStore{a: a}
	done := make(chan error, 1)
	started := time.Now()
	go func() {
		// Exercise the actual partition decoder and identity planner. Rows
		// created directly as TransferMessageEntry bypass both V2 paths.
		for offset := 0; offset < count; offset += perPackage {
			size := min(count-offset, perPackage)
			var chunk syncwire.Sync2MessageChunk
			var last string
			for i := range size {
				pos := offset + i + 1
				tid := "group/" + strconv.Itoa(200+(pos/900)%groupsN)
				if tid != last {
					chunk.Partitions = append(chunk.Partitions, syncwire.Sync2Partition{ID: tid})
					last = tid
				}
				global := strconv.Itoa(pos)
				if pos%997 == 0 && pos != count {
					global = "0"
				}
				part := &chunk.Partitions[len(chunk.Partitions)-1]
				part.Messages = append(part.Messages, syncwire.Sync2Message{GlobalID: global, ClientID: uint64(700000000 + pos), SenderID: "707", MsgType: syncwire.Sync2MsgTypeText, Timestamp: 1700000000000 + uint64(pos), Content: "Tin nhắn thử lưu lịch sử trong khi cửa sổ đồng bộ đang hiển thị."})
			}
			decoded, decodeErr := syncwire.UnmarshalSync2MessageChunk(syncwire.MarshalSync2MessageChunk(chunk))
			if decodeErr != nil {
				done <- decodeErr
				return
			}
			entries := Sync2MessageChunkToTransferEntries(decoded, self, "", nil)
			if len(entries) != size {
				done <- fmt.Errorf("wire offset %d: got %d of %d rows", offset, len(entries), size)
				return
			}
			cp := TransferCheckpoint{Mode: ModePhoneTransferV2, ImportedMessages: offset}
			rep, err := store.ImportTransferBatch(ctx, self, entries, &cp)
			if err != nil || rep.Imported != size {
				done <- fmt.Errorf("offset %d: %+v %v", offset, rep, err)
				return
			}
			m.mu.Lock()
			m.state = TransferImporting
			m.recordControlLocked("transfer_sync2", "upload_batch", "")
			m.importedMessages += rep.Imported
			m.receivedBytes += int64(size * 80)
			m.previousChunks++
			m.mu.Unlock()
			m.emitSnapshot()
		}
		for i := range archivePruneBatch {
			a.Put("333", inbox.Message{ID: strconv.Itoa(i + 1), At: int64(i + 1), Text: "live"})
		}
		done <- a.Flush()
	}()
	var latency []time.Duration
	var workerErr error
	var uiErr error
	saved := false
	for running := true; running; {
		var ev [64]byte
		if api.WaitEventTimeout(&ev, 80) != 0 && isWakeEvent(binary.LittleEndian.Uint32(ev[:])) {
			clearWakeUI()
		}
		select {
		case workerErr = <-done:
			running = false
		default:
		}
		t0 := time.Now()
		if err := measure(); err != nil {
			uiErr = err
			cancel()
		}
		latency = append(latency, time.Since(t0))
		if folder := os.Getenv("ZALO_SYNC_PREVIEW_DIR"); !saved && folder != "" && m.Snapshot().ImportedMessages >= min(250000, count/2) {
			snap(filepath.Join(folder, "sync-v2-large.png"))
			saved = true
		}
	}
	if workerErr != nil || uiErr != nil {
		t.Fatalf("worker=%v ui=%v", workerErr, uiErr)
	}
	elapsed := time.Since(started)
	slices.Sort(latency)
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	a, err = openArchive(root, self)
	if err != nil {
		t.Fatal(err)
	}
	var total int
	if err := a.reader().QueryRow("SELECT count(*) FROM history WHERE hidden=0").Scan(&total); err != nil || total != count+archivePruneBatch {
		t.Fatalf("missing rows %d: %v", total, err)
	}
	var provisional int
	if err := a.reader().QueryRow("SELECT COUNT(*) FROM history WHERE length(global_mid)=17 AND substr(global_mid,1,1)=x'02' AND hidden=0").Scan(&provisional); err != nil || provisional != (count-1)/997 {
		t.Fatalf("provisional records after restart=%d want=%d err=%v", provisional, (count-1)/997, err)
	}
	t.Logf("wire_v2=true provisional=%d", provisional)
	// Row counts alone do not guarantee the regular chat reader can see the
	// imported history, or that the subsequent live writes were preserved.
	for _, check := range []struct{ thread, last int }{
		{200 + (count/900)%groupsN, count}, {333, archivePruneBatch},
	} {
		page, err := a.page(ctx, model.ID(strconv.Itoa(check.thread)), inbox.Message{})
		if err != nil || len(page) == 0 || page[0].ID != strconv.Itoa(check.last) {
			t.Fatalf("reopened thread %d did not return latest message %d: len=%d err=%v", check.thread, check.last, len(page), err)
		}
	}
	maxFrame := latency[len(latency)-1]
	t.Logf("imported=%d reopened=%d elapsed=%s ui_samples=%d ui_p95=%s ui_max=%s", count, total, elapsed, len(latency), latency[len(latency)*95/100], maxFrame)
	if uiErr == nil && len(phases[0]) > 0 {
		render := make([]time.Duration, len(phases[0]))
		for i := range render {
			render[i] = phases[2][i] + phases[3][i] + phases[4][i]
		}
		for i, sample := range append(phases[:], render) {
			slices.Sort(sample)
			slow := 0
			for _, d := range sample {
				if d > 50*time.Millisecond {
					slow++
				}
			}
			t.Logf("phase=%s p50=%s p95=%s p99=%s max=%s above50ms=%d",
				[...]string{"setting", "history", "status", "draw", "present", "render_total"}[i],
				sample[len(sample)/2], sample[len(sample)*95/100], sample[len(sample)*99/100], sample[len(sample)-1], slow)
		}
	}
	if len(latency) < 10 || maxFrame > 2*time.Second {
		t.Fatal("SDL UI stalled during import")
	}
}
