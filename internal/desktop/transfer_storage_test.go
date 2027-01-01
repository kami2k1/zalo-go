package desktop

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"testing"
	"time"
	"zalo-go/internal/inbox"
)

func TestPhoneRetentionSurvivesCachePruneAndRestart(t *testing.T) {
	root := t.TempDir()
	open := func() *archive {
		a, err := openArchive(root, "27861")
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	a := open()
	defer func() { _ = a.Close() }()
	if !a.keepAll.Load() {
		t.Fatal("absent setting silently enabled deletion")
	}
	a.Put("42", inbox.Message{ID: "1", Text: "preview", At: 1})
	if err := a.Flush(); err != nil {
		t.Fatal(err)
	}
	entries := make([]TransferMessageEntry, 132)
	for i := range entries {
		entries[i] = TransferMessageEntry{ThreadID: "42", Message: inbox.Message{ID: strconv.Itoa(i + 1), Text: "import", At: int64(i + 1)}}
	}
	recall := entries[90]
	recall.Message.Recalled = true
	entries = append(entries, recall, entries[90])
	s := &archiveTransferStore{a: a}
	rep, err := s.ImportTransferBatch(t.Context(), "27861", entries, &TransferCheckpoint{})
	if err != nil || rep.Imported != 131 || rep.Deduplicated != 2 || rep.RecallsApplied != 1 {
		t.Fatalf("import %+v, %v", rep, err)
	}
	if err := a.setRetention(false); err != nil {
		t.Fatal(err)
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	a = open()
	if a.keepAll.Load() {
		t.Fatal("explicit cache limit was lost")
	}
	a.pruneLimit = 4
	a.pruneEvery = 1
	for i := 0; i < 20; i++ {
		a.Put("50", inbox.Message{ID: strconv.Itoa(i + 1), At: int64(201 + i), Text: "cloud"})
	}
	if err := a.Flush(); err != nil {
		t.Fatal(err)
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	a = open()
	var phone, cached, hidden, legacy int
	err = a.reader().QueryRow("SELECT sum(kind=4 AND hidden=0),sum(kind=1 AND hidden=0),sum(hidden=1),sum(kind=0) FROM history").Scan(&phone, &cached, &hidden, &legacy)
	if err != nil || phone != 131 || cached != 4 || hidden != 1 || legacy != 0 {
		t.Fatalf("after restart phone=%d cached=%d tombstones=%d unclassified=%d err=%v", phone, cached, hidden, legacy, err)
	}
	page, err := a.page(t.Context(), "42", inbox.Message{})
	if err != nil || len(page) == 0 || page[0].ID != "132" || page[0].Text != "import" {
		t.Fatalf("latest imported row unavailable: %v", err)
	}
}

func TestPhoneImportDoesNotBlockUIReadsAndPreferences(t *testing.T) {
	a, err := openArchive(t.TempDir(), "34891")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if err := a.writeSetting("held-writer", true); err != nil {
		t.Fatal(err)
	}
	held := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	s := &archiveTransferStore{a: a, beforeCommitHook: func(*sql.Tx) error { close(held); <-release; return nil }}
	go func() {
		_, err := s.ImportTransferBatch(t.Context(), "34891", []TransferMessageEntry{{ThreadID: "52", Message: inbox.Message{ID: "3", At: 3, Text: "new"}}}, nil)
		done <- err
	}()
	select {
	case <-held:
	case err := <-done:
		t.Fatalf("writer did not reach hook: %v", err)
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("writer stalled")
	}
	result := make(chan error, 1)
	go func() {
		var stored, queued bool
		if err := a.readSetting("held-writer", &stored); err != nil || !stored {
			result <- fmt.Errorf("read preference: %v", err)
			return
		}
		if err := a.QueueSetting("during-import", true); err != nil {
			result <- err
			return
		}
		if err := a.readSettingQueued("during-import", &queued); err != nil || !queued {
			result <- fmt.Errorf("buffered preference: %v", err)
			return
		}
		if err := s.VerifyAccount("34891"); err != nil {
			result <- err
			return
		}
		page, err := a.page(context.Background(), "52", inbox.Message{})
		if err != nil || len(page) != 0 {
			result <- fmt.Errorf("reader saw uncommitted data: %v", err)
			return
		}
		result <- nil
	}()
	select {
	case err := <-result:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(1200 * time.Millisecond):
		t.Error("UI read blocked on the import writer")
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := a.Flush(); err != nil {
		t.Fatal(err)
	}
	var persisted bool
	if err := a.readSetting("during-import", &persisted); err != nil || !persisted {
		t.Fatalf("lost setting: %v", err)
	}
}

// Exercise the same threshold as the desktop without writing to a live profile.
func TestPhoneHistoryAboveDefaultCacheLimit(t *testing.T) {
	if testing.Short() {
		t.Skip("large temporary archive")
	}
	root := t.TempDir()
	a, err := openArchive(root, "98364")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = a.Close() }()
	s := &archiveTransferStore{a: a}
	const chunk = 2000
	const total = archiveLimit + chunk
	start := time.Now()
	entries := make([]TransferMessageEntry, chunk)
	for offset := 0; offset < total; offset += chunk {
		for i := range entries {
			n := i + offset + 1
			entries[i] = TransferMessageEntry{ThreadID: "222", Message: inbox.Message{ID: strconv.Itoa(n), At: int64(n), Text: "fixture"}}
		}
		report, err := s.ImportTransferBatch(t.Context(), "98364", entries, &TransferCheckpoint{ImportedMessages: offset})
		if err != nil || report.Imported != chunk {
			t.Fatalf("offset=%d %+v %v", offset, report, err)
		}
	}
	for i := 0; i < archivePruneBatch; i++ {
		a.Put("333", inbox.Message{ID: strconv.Itoa(i + 1), At: int64(i + 1), Text: "live"})
	}
	if err := a.Flush(); err != nil {
		t.Fatal(err)
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	a, err = openArchive(root, "98364")
	if err != nil {
		t.Fatal(err)
	}
	var count int
	if err := a.reader().QueryRow("SELECT count(*) FROM history WHERE hidden=0").Scan(&count); err != nil || count != total+archivePruneBatch {
		t.Fatalf("after restart count=%d err=%v", count, err)
	}
	t.Logf("after restart count=%d elapsed=%s", count, time.Since(start))
}

func TestPhoneLowDiskStopsBeforeNextChunkAndPreservesHistory(t *testing.T) {
	const gb = 1 << 30
	if phoneHistoryDiskFull(0, 0) || phoneHistoryDiskFull(200*gb, gb) || !phoneHistoryDiskFull(200*gb, gb-1) || phoneHistoryDiskFull(50*gb, gb/2) || !phoneHistoryDiskFull(50*gb, gb/2-1) {
		t.Fatal("wrong full_disk_check threshold")
	}
	a, store, _, _, _ := openTestTransferSetup(t, "44881")
	first := []TransferMessageEntry{{ThreadID: "28", Message: inbox.Message{ID: "1", At: 1, Text: "already stored"}}}
	cp := TransferCheckpoint{Mode: ModePhoneTransferV2}
	if _, err := store.ImportTransferBatch(t.Context(), "44881", first, &cp); err != nil {
		t.Fatal(err)
	}
	store.volumeSpace = func(string) (uint64, uint64) { return 200 * gb, gb - 1 }
	first[0].Message.ID = "2"
	cp.ImportedCommitted = true
	if _, err := store.ImportTransferBatch(t.Context(), "44881", first, &cp); classifyTransferErr(err) != TransferErrPCLowStorage {
		t.Fatalf("missing PC storage error: %v", err)
	}
	var saved TransferCheckpoint
	if err := store.ReadTransferCheckpoint(transferStatePrefKey, &saved); err != nil || saved.ImportedCommitted || saved.ImportedMessages != 1 {
		t.Fatal("incomplete chunk changed durable checkpoint")
	}
	page, err := a.page(t.Context(), "28", inbox.Message{})
	if err != nil || len(page) != 1 || page[0].ID != "1" {
		t.Fatal("previous page was lost, or failed page was inserted")
	}
}
