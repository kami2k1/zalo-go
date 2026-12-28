package main

import (
	"context"
	"errors"
)

// The transfer checkpoint describes durable storage and the server ACK.
// The SDL projection is deliberately transient: a restart must never wait
// for a callback posted by a previous process.
type transferViewPhase uint8

const (
	transferViewPending transferViewPhase = iota + 1
	transferViewFailed
)

type transferHistoryUpdate struct {
	generation uint64
	session    context.Context
	phase      transferViewPhase
	documents  bool
}

// Install the completion gate before the worker can publish its terminal
// snapshot. Raw Snapshot values remain available to the protocol and recovery.
func (m *PhoneTransferManager) beginHistoryUpdate(n *network) *transferHistoryUpdate {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.uiHistory = nil
	if n == nil || n.bgSyncActions == nil || n.closed.Load() {
		return nil
	}
	m.uiHistory = &transferHistoryUpdate{
		generation: m.uiStartGeneration,
		session:    n.backgroundSyncContext(),
		phase:      transferViewPending,
	}
	m.uiDirty = true
	return m.uiHistory
}

func (m *PhoneTransferManager) finishHistoryUpdate(view *transferHistoryUpdate, err error) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if view == nil || view != m.uiHistory || view.generation != m.uiStartGeneration || view.session.Err() != nil {
		return false
	}
	if err != nil && m.state == TransferCompleted {
		view.phase = transferViewFailed
		view.documents = errors.Is(err, errDocumentHistory)
	} else {
		m.uiHistory = nil
	}
	m.uiDirty = true
	return true
}

func (m *PhoneTransferManager) historyViewLocked(state TransferState) transferViewPhase {
	v := m.uiHistory
	if (state != TransferCompleted && state != TransferAckPending) || m.mode == ModePCBackupUpload || v == nil || v.generation != m.uiStartGeneration || v.session.Err() != nil {
		return 0
	}
	return v.phase
}

func (m *PhoneTransferManager) presentationSnapshot() TransferSnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.snapshotLocked()
	s.historyView = m.historyViewLocked(s.State)
	if s.historyView == 0 {
		return s
	}
	s.ProgressPercent = 0
	s.CanCancel = false
	s.CanRetryAck = false
	s.CanStart = false
	s.State = TransferInspecting
	s.StatusLabel = "Đang cập nhật lịch sử trò chuyện"
	if s.historyView == transferViewFailed {
		s.State = TransferFailed
		s.CanStart = true
		s.StatusLabel = "Đã lưu tin nhắn, chưa cập nhật được cuộc trò chuyện"
		if m.uiHistory.documents {
			s.StatusLabel = "Đã lưu tin nhắn, chưa tải xong My Documents"
		}
	}
	return s
}

// Retry presentation and any pending SendToMe pages without another phone ACK.
func retryTransferredView(n *network, mgr *PhoneTransferManager) {
	if n == nil || n != online || existingPhoneTransferForNetwork(n) != mgr || mgr == nil || mgr.presentationSnapshot().historyView != transferViewFailed {
		return
	}
	view := mgr.beginHistoryUpdate(n)
	if view == nil {
		return
	}
	openPhoneTransferStatusSheet(mgr)
	n.refreshPhoneHistory(mgr, true, func(err error) {
		if !mgr.finishHistoryUpdate(view, err) {
			return
		}
		if err != nil {
			notice(transferHistoryWarning)
		} else {
			notice("Đồng bộ tin nhắn thành công")
		}
		if sheet != nil && sheet == transferStatusSheetRef && transferStatusSheetManager == mgr {
			openPhoneTransferStatusSheet(mgr)
		}
		wakeUI()
	})
}
