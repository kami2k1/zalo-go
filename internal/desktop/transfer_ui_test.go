package desktop

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestTransferUIUsesObservedPhasesAndCounts(t *testing.T) {
	tests := []struct {
		name          string
		s             TransferSnapshot
		idle          bool
		title, detail string
	}{
		{"preparing", TransferSnapshot{State: TransferInspecting}, false, "Đang chuẩn bị", "Đang chuẩn bị"},
		{"requesting", TransferSnapshot{State: TransferRequesting}, false, "Đang gửi yêu cầu", "Đang liên hệ điện thoại"},
		{"confirmation", TransferSnapshot{State: TransferWaitingConfirm}, false, "Đang chờ xác nhận", "xác nhận yêu cầu"},
		{"waiting-data", TransferSnapshot{State: TransferReceiving}, false, "Đang đồng bộ", "Đang chờ điện thoại gửi dữ liệu"},
		{"unknown-total", TransferSnapshot{State: TransferReceiving, ReceivedChunks: 3}, false, "Đã nhận 3 gói dữ liệu", "Đang nhận dữ liệu"},
		{"imported", TransferSnapshot{State: TransferImporting, ReceivedChunks: 3, ImportedMessages: 417}, false, "Đã lưu 417 tin nhắn", "Đang lưu tin nhắn"},
		{"known-total", TransferSnapshot{State: TransferReceiving, ReceivedChunks: 2, TotalChunks: 4, ProgressPercent: 45}, false, "45%", "2/4"},
		{"checking", TransferSnapshot{State: TransferVerifying}, false, "Đang kiểm tra", "Đang kiểm tra"},
		{"stopping", TransferSnapshot{State: TransferCancelling}, false, "Đang dừng", "Đang dừng"},
		{"mobile-idle", TransferSnapshot{State: TransferReceiving}, true, "tạm dừng", "Mở Zalo trên điện thoại"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			title, detail, _ := transferActivityText(tc.s, tc.idle)
			if !strings.Contains(title, tc.title) || !strings.Contains(detail, tc.detail) {
				t.Fatalf("got title=%q detail=%q", title, detail)
			}
			if tc.s.TotalChunks == 0 && strings.Contains(title, "%") {
				t.Fatal("unknown total produced fabricated percentage")
			}
		})
	}
}

func TestTransferUIRefreshCoalescesAndNeverReopensClosedSheet(t *testing.T) {
	testSocialState(t)
	oldRef, oldMgr := transferStatusSheetRef, transferStatusSheetManager
	t.Cleanup(func() { transferStatusSheetRef, transferStatusSheetManager = oldRef, oldMgr })
	n := &network{ctx: t.Context(), bgSyncActions: make(chan func(), 1)}
	online = n
	mgr := NewPhoneTransferManager(PhoneTransferConfig{})
	mgr.mu.Lock()
	mgr.state = TransferReceiving
	mgr.mu.Unlock()
	phoneTransferBindings.Store(n, &networkTransferBinding{mgr: mgr, unbind: func() {}})
	t.Cleanup(func() { phoneTransferBindings.Delete(n) })
	n.bgSyncActions <- func() {}
	bindBackgroundTransferUIListener(n, mgr)
	openPhoneTransferStatusSheet(mgr)
	mgr.mu.Lock()
	mgr.state = TransferImporting
	mgr.importedMessages = 417
	mgr.mu.Unlock()
	for i := 0; i < 1000; i++ {
		mgr.emitSnapshot()
	}
	if len(n.bgSyncActions) != 1 {
		t.Fatal("progress snapshots filled the callback queue")
	}
	if !refreshPhoneTransferUI(n) {
		t.Fatal("snapshot did not mark transfer UI dirty")
	}
	if sheet == nil || len(sheet.rows) == 0 || !strings.Contains(sheet.rows[0].title, "417") {
		t.Fatalf("status sheet did not show latest count: %+v", sheet)
	}
	if refreshPhoneTransferUI(n) {
		t.Fatal("unchanged progress caused another rebuild")
	}
	dismissSheet()
	mgr.emitSnapshot()
	if !refreshPhoneTransferUI(n) || sheet != nil {
		t.Fatal("progress reopened a dismissed status sheet")
	}
	online = &network{}
	mgr.emitSnapshot()
	if refreshPhoneTransferUI(n) {
		t.Fatal("previous account refreshed transfer UI")
	}
}

func TestTransferStartReservationIsImmediateCancelableAndRetryable(t *testing.T) {
	mgr := NewPhoneTransferManager(PhoneTransferConfig{})
	ctx, gen, ok := mgr.reserveTransferStart(t.Context(), ModePhoneTransferV1)
	if !ok || mgr.Snapshot().State != TransferInspecting {
		t.Fatal("button start did not expose preparation")
	}
	if _, _, ok := mgr.reserveTransferStart(t.Context(), ModePhoneTransferV1); ok {
		t.Fatal("duplicate click reserved a second worker")
	}
	snap, err := mgr.Cancel(t.Context(), "test_cancel")
	if err != nil || snap.State != TransferCancelled {
		t.Fatalf("cancel did not finish preparation: %+v err=%v", snap, err)
	}
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("preparation context was not canceled")
	}
	if _, _, ok := mgr.reserveTransferStart(t.Context(), ModePhoneTransferV1); ok {
		t.Fatal("cancel allowed another worker before preparation exited")
	}
	mgr.finishTransferStart(gen)
	_, next, ok := mgr.reserveTransferStart(t.Context(), ModePhoneTransferV2)
	if !ok || next == gen {
		t.Fatal("finished preparation was not retryable")
	}
	mgr.finishTransferStart(next)
}

func TestTransferStatusChangeEmitsSnapshotWithoutIdleToggle(t *testing.T) {
	mgr := NewPhoneTransferManager(PhoneTransferConfig{})
	mgr.mu.Lock()
	mgr.mode = ModePhoneTransferV2
	mgr.state = TransferWaitingConfirm
	mgr.sessionID = "ui-status"
	mgr.confirmCh = make(chan int, 4)
	mgr.mu.Unlock()
	changes := 0
	mgr.setUIListener(func(TransferSnapshot) { changes++ })
	mgr.HandleControlEvent("transfer_sync2", "transfer_status", []byte(`{"syncId":"ui-status","status":3,"fromDevice":0}`))
	mgr.HandleControlEvent("transfer_sync2", "transfer_status", []byte(`{"syncId":"ui-status","status":4,"fromDevice":0}`))
	snap := mgr.Snapshot()
	if changes != 2 || snap.MobileStatus != MobileStatusConfirmed || snap.LastControlEvent != "transfer_sync2/transfer_status" || snap.LastControlAtMS == 0 {
		t.Fatalf("status change snapshots=%d state=%+v", changes, mgr.Snapshot())
	}
}

func TestTransferStartFinalizesValidationFailure(t *testing.T) {
	testSocialState(t)
	oldRef, oldMgr := transferStatusSheetRef, transferStatusSheetManager
	t.Cleanup(func() { transferStatusSheetRef, transferStatusSheetManager = oldRef, oldMgr })
	n := &network{ctx: t.Context(), bgSyncActions: make(chan func(), 16)}
	online = n
	mgr := NewPhoneTransferManager(PhoneTransferConfig{})
	if !startBackgroundPhoneTransfer(mgr, ModePhoneTransferV1) {
		t.Fatal("start was rejected")
	}
	until := time.Now().Add(time.Second)
	for time.Now().Before(until) {
		mgr.mu.Lock()
		pending := mgr.uiStartPending
		mgr.mu.Unlock()
		if !pending {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if mgr.Snapshot().State != TransferFailed {
		t.Fatalf("validation failure remained stuck preparing: %+v", mgr.Snapshot())
	}
	_, gen, ok := mgr.reserveTransferStart(context.Background(), ModePhoneTransferV1)
	if !ok {
		t.Fatal("failed start left reservation held")
	}
	mgr.finishTransferStart(gen)
}

func TestPhoneTransferStatusReportsTotalsOnceAndRetry(t *testing.T) {
	for _, state := range []TransferState{TransferReceiving, TransferImporting, TransferVerifying, TransferFailed, TransferCompleted} {
		snap := TransferSnapshot{Mode: ModePhoneTransferV2, State: state, ReceivedChunks: 142, ImportedMessages: 251490, ReceivedBytes: 20761804}
		title, detail, _ := transferActivityText(snap, false)
		d := &deskSheet{}
		d.add("icon-outline-sync", title, detail, nil)
		addTransferCounters(d, snap)
		var b strings.Builder
		for _, row := range d.rows {
			b.WriteString(row.title + " " + row.detail + " ")
		}
		if strings.Count(b.String(), "251.490") != 1 || strings.Contains(b.String(), "251490") {
			t.Fatalf("%s: %s", state, b.String())
		}
	}
	s := TransferSnapshot{State: TransferReceiving, Mode: ModePhoneTransferV2, RetryRound: 1, RetryPartitions: 7, WaitDeadlineMS: 9000, ReceivedChunks: 248, ImportedMessages: 435454}
	title, detail, _ := transferActivityText(s, false)
	if !strings.Contains(title, "còn thiếu") || !strings.Contains(detail, "7 cuộc trò chuyện") {
		t.Fatalf("retry %q %q", title, detail)
	}
}
