package main

import (
	"context"
	"strconv"
	"time"
)

// The previous result is a local checkpoint, not a live query to the phone.
// Keep only display fields and validated control names, never the session
// identity, original error strings, public key or per-chunk fingerprints.
type savedPhoneResult struct {
	updated  int64
	snapshot TransferSnapshot
}

func savedPhoneResultFrom(cp TransferCheckpoint) savedPhoneResult {
	m := &PhoneTransferManager{}
	m.restoreTransferProgressLocked(cp)
	state := cp.State
	if cp.ImportedCommitted && !cp.AckSent {
		state = TransferAckPending
	}
	s := TransferSnapshot{
		Mode: cp.Mode, State: state, ErrorCode: cp.LastErrorCode, FailureStep: transferFailureStep(cp.LastError),
		StatusLabel:     transferStatusLabel(state, cp.LastErrorCode),
		MobileConfirmed: m.mobileConfirmed, BypassConfirmed: m.bypassConfirmed, MobileStatus: m.mobileStatus,
		LastControlEvent: m.lastControlEvent, LastControlCode: m.lastControlCode, LastControlAtMS: transferMillis(m.lastControlAt),
		ReceivedBytes: m.receivedBytes, ReceivedChunks: m.previousChunks + len(m.seenChunks), ImportedMessages: m.importedMessages,
	}
	return savedPhoneResult{updated: cp.UpdatedAtMS, snapshot: s}
}

func (m *PhoneTransferManager) addSavedPhoneResult(d *deskSheet, source phoneSyncSource) {
	m.mu.Lock()
	records := m.phoneResults
	current := m.snapshotLocked()
	m.mu.Unlock()
	if (current.State == TransferCompleted || current.State == TransferFailed || current.State == TransferCancelled) && phoneResultSlot(current.Mode) >= 0 {
		d.add("Info_24_Line", "Lần đồng bộ gần nhất · "+transferProtocol(current.Mode), current.StatusLabel, func() { openPhoneTransferStatusSheet(m) })
		records[phoneResultSlot(current.Mode)] = nil
	}
	if records[0] == nil || records[1] != nil && records[1].UpdatedMS > records[0].UpdatedMS {
		records[0], records[1] = records[1], records[0]
	}
	for _, r := range records {
		if r != nil {
			addHistoricalPhoneRow(d, m, source, r)
		}
	}
}

// Reserve recovery before dispatching it. A second click, settings action or
// login hint cannot start a session while its staging files are being checked.
func (m *PhoneTransferManager) claimRecovery() bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.recoveryPending || m.uiStartPending || m.workerActive || m.cancelInProgress || isActiveTransferState(m.state) {
		return false
	}
	m.recoveryPending = true
	return true
}
func (m *PhoneTransferManager) needsRecovery() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return !m.recoveryPending && !m.recoveryChecked
}
func (m *PhoneTransferManager) finishRecovery(cp *TransferCheckpoint, err error, alert bool) {
	m.mu.Lock()
	m.recoveryPending = false
	m.recoveryChecked = true
	m.recoveryFailed = err != nil
	if err == nil && cp != nil {
		m.loadPhoneResultsLocked(*cp)
	}
	m.uiDirty = true
	if alert {
		switch {
		case err != nil:
			m.recoveryNotice = "Chưa kiểm tra được phiên đồng bộ trước"
		case cp != nil && cp.DisposePending:
			m.recoveryNotice = "Chưa đóng được phiên đồng bộ trước. Mở Đồng bộ tin nhắn để kiểm tra lại."
		case cp != nil && cp.recoveryAttempted && cp.LastErrorCode == TransferErrInterrupted:
			m.recoveryNotice = "Lần đồng bộ trước bị gián đoạn. Mở Đồng bộ tin nhắn để thử lại."
		case cp != nil && cp.ImportedCommitted && !cp.AckSent:
			m.recoveryNotice = "Đã lưu tin nhắn. Hãy mở Đồng bộ tin nhắn để gửi lại xác nhận."
		}
	}
	m.mu.Unlock()
	m.emitSnapshot()
	if alert {
		wakeUI()
	}
}

func (m *PhoneTransferManager) RecoverOrphanedState() (*TransferCheckpoint, error) {
	if !m.claimRecovery() {
		return nil, ErrTransferAlreadyRunning
	}
	cp, err := m.recoverSavedTransfer(context.Background())
	m.finishRecovery(cp, err, false)
	return cp, err
}

func (n *network) recoverPhoneTransfer(m *PhoneTransferManager) {
	if n == nil || m == nil || n.wg == nil || n.closed.Load() || !m.claimRecovery() {
		return
	}
	ctx := n.backgroundSyncContext()
	bindBackgroundTransferUIListener(n, m)
	m.emitSnapshot()
	n.wg.Go(func() {
		cp, err := m.recoverSavedTransfer(ctx)
		m.finishRecovery(cp, err, true)
	})
}

func (m *PhoneTransferManager) disposeOldTransfer(ctx context.Context, cp TransferCheckpoint) error {
	if m.api == nil {
		return ErrTransferPipelineIncomplete
	}
	if cp.Mode == ModePhoneTransferV2 {
		return m.disposeV2(ctx, cp.SessionID, SyncDisposeOutDated, "outdated")
	}
	if cp.PublicKey == "" {
		return ErrTransferPipelineIncomplete
	}
	m.traceCall("cancel_pull_mobile_msg")
	_, err := m.api.CancelPullMobileMsg(ctx, map[string]any{"pc_name": m.pcName, "public_key": cp.PublicKey, "imei": m.imei})
	return err
}

func (m *PhoneTransferManager) restoreTransferProgressLocked(cp TransferCheckpoint) {
	m.mode, m.sessionID, m.pubKeyEncoded = cp.Mode, cp.SessionID, cp.PublicKey
	m.totalChunks, m.seenChunks = cp.TotalChunks, cp.ReceivedChunks
	m.receivedBytes, m.previousChunks, m.chunkBytes = cp.ReceivedBytes, cp.PriorChunks, 0
	m.importedMessages, m.deduplicatedMsgs, m.recallsApplied = cp.ImportedMessages, cp.DeduplicatedMsgs, cp.RecallsApplied
	m.mobileConfirmed = cp.Confirmed
	m.bypassConfirmed = cp.BypassConfirmed || (cp.Mode == ModePhoneTransferV2 && cp.LastSignal == "transfer_sync2/transfer_status" && cp.LastSignalCode == "5")
	// Diagnostics expose strictly known event names and short numeric codes.
	switch cp.LastSignal {
	case "transfer_sync2/transfer_status", "transfer_sync2/upload_batch", "transfer_sync2/transfer_error", "syncmsgmb/user_confirm", "syncmsgmb/syncmsg_info", "syncmsgmb/transfer_error":
		m.lastControlEvent = cp.LastSignal
		if cp.LastSignalMS > 0 {
			m.lastControlAt = time.UnixMilli(cp.LastSignalMS)
		}
		if code, err := strconv.Atoi(cp.LastSignalCode); err == nil {
			m.lastControlCode = strconv.Itoa(code)
			if cp.LastSignal == "transfer_sync2/transfer_status" {
				m.mobileStatus = code
			}
		}
	}
}
