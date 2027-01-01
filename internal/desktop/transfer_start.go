package desktop

import "context"

type transferStartGenerationKey struct{}

// reserveTransferStart makes preparation visible before an asynchronous worker
// has reached its first state transition, and prevents duplicate button clicks.
func (m *PhoneTransferManager) reserveTransferStart(parent context.Context, mode TransferMode) (context.Context, uint64, bool) {
	if m == nil {
		return nil, 0, false
	}
	if parent == nil {
		parent = context.Background()
	}
	if parent.Err() != nil {
		return nil, 0, false
	}
	ctx, cancel := context.WithCancel(parent)
	m.mu.Lock()
	if m.recoveryPending || m.recoveryFailed || m.disposePending || m.uiStartPending || m.workerActive || m.cancelInProgress || m.state == TransferAckPending || isActiveTransferState(m.state) {
		m.mu.Unlock()
		cancel()
		return nil, 0, false
	}
	m.uiStartGeneration++
	gen := m.uiStartGeneration
	m.uiStartPending = true
	m.uiStartCancelled = false
	m.uiStartCancel = cancel
	m.mode = mode
	m.receivedBytes, m.chunkBytes, m.chunkSize, m.previousChunks = 0, 0, 0, 0
	m.totalChunks, m.uploadedChunks, m.importedMessages, m.duplicateChunks = 0, 0, 0, 0
	m.seenChunks = nil
	m.sync2RetryRound, m.sync2RetryPartitions = 0, 0
	m.importedCommitted, m.ackSent = false, false
	m.deduplicatedMsgs, m.recallsApplied = 0, 0
	m.mobileStatus = 0
	m.mobileIdle = false
	m.resetTransferTraceLocked()
	m.bannerDismissed = false
	m.mu.Unlock()
	m.emitSnapshot()
	return context.WithValue(ctx, transferStartGenerationKey{}, gen), gen, true
}

func (m *PhoneTransferManager) finishTransferStart(gen uint64) {
	if m == nil {
		return
	}
	m.mu.Lock()
	if m.uiStartGeneration != gen {
		m.mu.Unlock()
		return
	}
	cancel := m.uiStartCancel
	m.uiStartCancel = nil
	m.uiStartPending = false
	if m.uiStartCancelled {
		m.setStateLocked(TransferCancelled, TransferErrCancelled, "")
	}
	m.uiStartCancelled = false
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	m.emitSnapshot()
}
