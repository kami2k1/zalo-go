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

// ImportedCommitted describes the local archive. An explicit cancellation
// is a different remote outcome even when all rows have already been saved.
func (cp TransferCheckpoint) needsCompletionACK() bool {
	return cp.ImportedCommitted && !cp.AckSent && cp.State != TransferCancelled &&
		cp.State != TransferCancelling && cp.LastErrorCode != TransferErrCancelled
}

func savedPhoneResultFrom(cp TransferCheckpoint) savedPhoneResult {
	m := &PhoneTransferManager{}
	m.restoreTransferProgressLocked(cp)
	state := cp.State
	if cp.needsCompletionACK() {
		state = TransferAckPending
	}
	m.setStateLocked(state, cp.LastErrorCode, transferFailureStep(cp.LastError))
	total := cp.TotalChunks
	if cp.Mode == ModePhoneTransferV2 {
		// A V2 checkpoint counts only its current request. Earlier requests
		// contribute to the final total only after the full run succeeds.
		total = 0
		if state == TransferCompleted && cp.TotalChunks > 0 {
			total = cp.PriorChunks + cp.TotalChunks
		}
	}
	s := TransferSnapshot{
		V1:   m.v1,
		V2:   m.v2,
		Mode: cp.Mode, State: state, ErrorCode: cp.LastErrorCode, FailureStep: transferFailureStep(cp.LastError),
		StatusLabel:      m.transferLabelLocked(),
		DeduplicatedMsgs: m.deduplicatedMsgs, RecallsApplied: m.recallsApplied,
		WaitStartedMS: transferMillis(m.waitStarted), WaitDeadlineMS: transferMillis(m.waitDeadline),
		ImportedCommitted: cp.ImportedCommitted, AckSent: cp.AckSent,
		MobileConfirmed: m.mobileConfirmed, BypassConfirmed: m.bypassConfirmed, MobileStatus: m.mobileStatus,
		LastControlEvent: m.lastControlEvent, LastControlCode: m.lastControlCode, LastControlAtMS: transferMillis(m.lastControlAt),
		ReceivedBytes: m.receivedBytes, ReceivedChunks: m.previousChunks + len(m.seenChunks), TotalChunks: total, ImportedMessages: m.importedMessages,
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
func (m *PhoneTransferManager) finishRecovery(cp *TransferCheckpoint, err error, alert bool) bool {
	m.mu.Lock()
	retry := m.retryCleanupOnConnect && err == nil && cp != nil && cp.Mode == ModePhoneTransferV2 && cp.DisposePending && !cp.needsCompletionACK() && !cp.AckSent
	m.retryCleanupOnConnect = false
	m.recoveryPending = false
	m.recoveryChecked = true
	m.recoveryFailed = err != nil
	if err == nil && cp != nil {
		m.loadPhoneResultsLocked(*cp)
	}
	m.uiDirty = true
	if alert {
		m.recoveryNotice = ""
		switch {
		case err != nil:
			m.recoveryNotice = "Chưa kiểm tra được phiên đồng bộ trước"
		case cp != nil && cp.DisposePending && !retry:
			m.recoveryNotice = "Chưa đóng được phiên đồng bộ trước. Mở Đồng bộ tin nhắn để kiểm tra lại."
		case cp != nil && cp.recoveryAttempted && cp.LastErrorCode == TransferErrInterrupted:
			m.recoveryNotice = "Lần đồng bộ trước bị gián đoạn. Mở Đồng bộ tin nhắn để thử lại."
		case cp != nil && cp.needsCompletionACK():
			m.recoveryNotice = "Đã lưu tin nhắn. Hãy mở Đồng bộ tin nhắn để gửi lại xác nhận."
		}
	}
	m.mu.Unlock()
	m.emitSnapshot()
	if alert {
		wakeUI()
	}
	return retry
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
		if m.finishRecovery(cp, err, true) {
			n.retryConnectedTransferCleanup()
		}
	})
}

// PC 26.12.20 main-startup, SOCKET_CONNECTED -> cleanOldSyncSession.
// This only retries a previously failed disposal. The connection event can
// arrive while startup is still reading the checkpoint or waiting for WS 591.
func (n *network) retryConnectedTransferCleanup() {
	if n == nil || n.closed.Load() || n.wg == nil || n.backgroundSyncContext().Err() != nil {
		return
	}
	m := existingPhoneTransferForNetwork(n)
	if m == nil {
		return
	}
	m.mu.Lock()
	if m.recoveryPending {
		m.retryCleanupOnConnect = true
		m.mu.Unlock()
		return
	}
	eligible := m.mode == ModePhoneTransferV2 && m.disposePending && !m.recoveryFailed && !m.ackSent &&
		(!m.importedCommitted || m.state == TransferCancelled) && m.state != TransferAckPending
	m.mu.Unlock()
	if eligible {
		n.recoverPhoneTransfer(m)
	}
}

// PC 26.12.20 shared-worker, storage.getLeftovers. A failed or crashed
// request expires after 24 h. Imported messages waiting for an ACK are
// handled separately and never age out via this rule.
func staleV2Cleanup(cp TransferCheckpoint, now time.Time) bool {
	if cp.Mode != ModePhoneTransferV2 || cp.needsCompletionACK() || cp.AckSent {
		return false
	}
	saved := cp.RequestStartedMS
	if saved <= 0 {
		saved = cp.UpdatedAtMS
	}
	return saved <= 0 || now.UnixMilli()-saved >= (24*time.Hour).Milliseconds()
}

func (m *PhoneTransferManager) markDisposePendingLocked(reason int) {
	m.disposePending, m.disposeReason = true, reason
	m.interruptedAtMS = time.Now().UnixMilli()
}

func (m *PhoneTransferManager) disposeOldTransfer(ctx context.Context, cp TransferCheckpoint) error {
	if m.api == nil {
		return ErrTransferPipelineIncomplete
	}
	if cp.Mode == ModePhoneTransferV2 {
		// PC stores the reason only in memory. Leftovers restored from disk
		// default to UserCancel. Never acknowledge an unfinished import.
		m.mu.Lock()
		reason := SyncDisposeUserCancel
		if m.disposePending && m.sessionID == cp.SessionID {
			reason = m.disposeReason
		}
		m.mu.Unlock()
		return m.disposeV2(ctx, cp.SessionID, reason, "cleanup")
	}
	if cp.PublicKey == "" {
		return ErrTransferPipelineIncomplete
	}
	m.traceCall("cancel_pull_mobile_msg")
	_, err := m.api.CancelPullMobileMsg(ctx, map[string]any{"pc_name": m.pcName, "public_key": cp.PublicKey, "imei": m.imei})
	return err
}

func (m *PhoneTransferManager) restoreTransferProgressLocked(cp TransferCheckpoint) {
	// Keep terminal diagnostics separate from the live timer and event channels.
	// A retry may restore a different version or an older checkpoint with no signals.
	m.resetTransferSignalsLocked()
	m.mobileStatus = 0
	m.mobileIdle = false
	m.requestErrorCode = cp.RequestErrorCode
	if cp.RequestStartedMS > 0 {
		m.requestStarted = time.UnixMilli(cp.RequestStartedMS)
	}
	if cp.State == TransferFailed && (cp.LastErrorCode == TransferErrConfirmTimeout || cp.LastErrorCode == TransferErrReceiveTimeout) &&
		cp.WaitStartedMS > 0 && cp.WaitDeadlineMS > cp.WaitStartedMS && cp.WaitDeadlineMS-cp.WaitStartedMS <= int64((24*time.Hour)/time.Millisecond) {
		m.waitStarted = time.UnixMilli(cp.WaitStartedMS)
		m.waitDeadline = time.UnixMilli(cp.WaitDeadlineMS)
	}
	m.mode, m.sessionID, m.pubKeyEncoded = cp.Mode, cp.SessionID, cp.PublicKey
	m.importedCommitted, m.ackSent = cp.ImportedCommitted, cp.AckSent
	m.v2 = transferV2Progress{}
	if cp.Mode == ModePhoneTransferV2 {
		m.v2 = cp.V2
	}
	if cp.Mode == ModePhoneTransferV1 {
		m.v1 = cp.V1
	}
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
