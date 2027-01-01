package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	zalo "github.com/kami2k1/zalo-api"
)

// Keep the basic TransferAPI usable for offline transports and older plugins.
type progressDownloadAPI interface {
	DownloadChunkProgress(context.Context, string, func(received, total int64)) ([]byte, error)
}

// An initial response may be a subset of the stream. Only an explicit
// count or final index establishes its boundary, regardless of order.
func initialTransferCount(chunks []TransferChunkDescriptor) int {
	total := 0
	for _, c := range chunks {
		total = max(total, c.TotalChunks)
		if c.IsLast && c.ChunkIndex >= 0 && c.ChunkIndex < MaxTransferChunks {
			total = max(total, c.ChunkIndex+1)
		}
	}
	return total
}

// A count is a zero-based index boundary, not just a target map size.
// Called under m.mu before the chunk can mark a checkpoint as committed.
func (m *PhoneTransferManager) acceptTransferCountLocked(index, count int, last bool) error {
	if count > MaxTransferChunks {
		return &TransferError{Code: TransferErrSizeLimit, Message: "total chunks exceeds safety bound", Err: ErrTransferSizeLimit}
	}
	if last && count == 0 {
		count = index + 1
	}
	total := max(count, m.totalChunks)
	if count < 0 || count > 0 && m.totalChunks > 0 && count != m.totalChunks ||
		last && count != index+1 || total > 0 && index >= total {
		return &TransferError{Code: TransferErrPayloadInvalid, Message: "inconsistent transfer chunk boundary"}
	}
	if count > 0 {
		m.totalChunks = count
	}
	return nil
}

func completeTransferIndices(seen map[int]string, expected int) bool {
	if expected <= 0 || len(seen) != expected {
		return false
	}
	for i := range expected {
		if _, ok := seen[i]; !ok {
			return false
		}
	}
	return true
}

func (m *PhoneTransferManager) downloadWithProgress(ctx context.Context, url string) ([]byte, error) {
	m.traceCall("download_chunk")
	api, ok := m.api.(progressDownloadAPI)
	if !ok {
		return m.api.DownloadChunk(ctx, url)
	}
	var last time.Time
	return api.DownloadChunkProgress(ctx, url, func(received, total int64) {
		// The transport reports every Read. Coalesce UI notifications and
		// always publish the first bytes and the end of a known-sized file.
		if received <= 0 || ctx.Err() != nil {
			return
		}
		now := time.Now()
		if received != total && !last.IsZero() && now.Sub(last) < 100*time.Millisecond {
			return
		}
		m.mu.Lock()
		if m.state != TransferReceiving {
			m.mu.Unlock()
			return
		}
		if total < received {
			total = 0
		}
		m.chunkBytes, m.chunkSize = received, total
		m.mu.Unlock()
		last = now
		m.emitSnapshot()
	})
}

func transferMillis(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

func (m *PhoneTransferManager) resetTransferTraceLocked() {
	m.v2 = transferV2Progress{}
	m.transferTrace = nil
	m.requestErrorCode = 0
	m.downloadRetry, m.downloadStatus = 0, 0
	m.interruptedAtMS, m.disposePending, m.disposeExpired, m.disposeReason = 0, false, false, SyncDisposeUserCancel
	m.resetTransferSignalsLocked()
}

func (m *PhoneTransferManager) resetTransferSignalsLocked() {
	m.v2Notices = nil
	m.v1 = transferV1Progress{}
	m.lastControlEvent, m.lastControlCode, m.lastControlAt = "", "", time.Time{}
	m.requestStarted, m.waitStarted, m.waitDeadline = time.Time{}, time.Time{}, time.Time{}
	m.waitLimit, m.waitBatch, m.waitPaused, m.waitChanged = time.Time{}, 0, 0, nil
	m.wakePending = false
	m.waitIdleSeen = false
	m.mobileConfirmed = false
	m.bypassConfirmed = false
	m.crossDBPending = false
}

// Read server configuration after protocol resolution, which can fetch it.
// V1 cfTimeout and waitDbTimeout are seconds. V2 uses milliseconds.
func (m *PhoneTransferManager) phonePolicy() zalo.PhoneSyncConfig {
	if provider, ok := m.api.(interface{ PhoneSyncConfig() zalo.PhoneSyncConfig }); ok {
		return provider.PhoneSyncConfig()
	}
	var client *zalo.Client
	if api, ok := m.api.(*zaloTransferAPI); ok && api != nil {
		client = api.c
	}
	return client.PhoneSyncConfig()
}

func (m *PhoneTransferManager) waitPolicy() (confirm, receive, paused time.Duration) {
	cfg := m.phonePolicy()
	m.mu.Lock()
	defer m.mu.Unlock()
	confirm = time.Duration(cfg.LegacyConfirmSeconds) * time.Second
	receive = time.Duration(cfg.LegacyWaitDBSeconds) * time.Second
	if m.mode == ModePhoneTransferV2 {
		confirm = time.Duration(cfg.V2ManualConfirmMS) * time.Millisecond
		receive = time.Duration(cfg.V2ManualBatchMS) * time.Millisecond
		paused = time.Duration(cfg.V2ManualWakeMS) * time.Millisecond
		if m.uiPhoneSyncSourceSet && m.uiPhoneSyncSource == phoneSyncAuto {
			confirm = time.Duration(cfg.V2AutoConfirmMS) * time.Millisecond
			receive = time.Duration(cfg.V2AutoBatchMS) * time.Millisecond
			paused = time.Duration(cfg.V2AutoWakeMS) * time.Millisecond
		}
	}
	if m.confirmTimeout > 0 {
		confirm = m.confirmTimeout
	}
	if m.receiveTimeout > 0 {
		receive, paused = m.receiveTimeout, m.receiveTimeout
	}
	return
}

func (m *PhoneTransferManager) beginTransferWait(ctx context.Context, confirming bool) time.Time {
	confirm, receive, paused := m.waitPolicy()
	policy := m.phonePolicy()
	maxWait := time.Duration(policy.V2PausedMS) * time.Millisecond
	start := time.Now()
	m.mu.Lock()
	if confirming {
		receive = confirm
		if m.mode == ModePhoneTransferV1 && !m.requestStarted.IsZero() {
			start = m.requestStarted
		}
	} else {
		if m.state != TransferCancelling && m.state != TransferCancelled {
			m.state = TransferReceiving
		}
	}
	deadline := start.Add(receive)
	if end, ok := ctx.Deadline(); ok && end.Before(deadline) {
		deadline = end
	}
	m.waitStarted, m.waitDeadline = start, deadline
	m.waitLimit, m.waitBatch, m.waitPaused, m.waitChanged = deadline, receive, 0, nil
	m.waitKeepSpent = m.mode == ModePhoneTransferV2 && !policy.V2ResetWaitAfterIdle
	m.waitResumed, m.waitSpent, m.waitActiveAt = false, 0, start
	if confirming {
		m.traceLocked("wait_confirm", "")
	} else {
		m.traceLocked("wait_data", "")
		if m.mode == ModePhoneTransferV2 && paused > 0 {
			// Active is a keepalive, not proof of receiving a batch. Bound
			// renewals to this wait and to the enclosing operation.
			m.waitLimit = start.Add(max(maxWait, receive))
			if end, ok := ctx.Deadline(); ok && end.Before(m.waitLimit) {
				m.waitLimit = end
			}
			m.waitIdleSeen = false
			m.waitPaused, m.waitChanged = paused, make(chan struct{}, 1)
			if m.mobileIdle {
				m.waitIdleSeen = true
				m.waitDeadline = m.boundedDeadlineLocked(start.Add(paused))
			}
		}
	}
	deadline = m.waitDeadline
	m.mu.Unlock()
	m.emitSnapshot()
	// Save confirmation before the first file arrives. A crash at zero bytes
	// would otherwise be indistinguishable from an unanswered request.
	if !confirming && m.store != nil {
		m.persistRuntimeCheckpoint()
	}
	return deadline
}

// Match the desktop worker's pauseBatchWait/resumeBatchWait. Idle time is
// charged to the separate wake timer. On resume, preserve elapsed active
// time and give at most ten seconds of grace, subject to the outer limit.
func resumedBatchBudget(batch, spent time.Duration) time.Duration {
	grace := min(10*time.Second, batch)
	remaining := batch - spent
	if remaining >= grace {
		return remaining
	}
	return max(time.Duration(0), min(grace, remaining+grace))
}

func (m *PhoneTransferManager) setMobileIdleLocked(idle bool) {
	if m.mobileIdle == idle {
		return
	}
	m.mobileIdle = idle
	now := time.Now()
	if m.waitChanged == nil || !now.Before(m.waitDeadline) {
		return
	}
	next := m.waitDeadline
	if idle {
		// Repeated routing of the same idle/active pair must not create
		// additional wake windows while WS 592 itself is rate limited.
		if m.waitResumed && !m.lastWakeAt.IsZero() && now.Sub(m.lastWakeAt) < mobileWakeCooldown {
			return
		}
		if m.waitIdleSeen {
			return
		}
		m.waitIdleSeen = true
		if m.waitKeepSpent && !m.waitActiveAt.IsZero() {
			m.waitSpent += max(time.Duration(0), now.Sub(m.waitActiveAt))
		}
		next = now.Add(m.waitPaused)
	} else if (m.wakePending || (m.waitKeepSpent && m.waitIdleSeen)) && m.waitBatch > 0 {
		budget := m.waitBatch
		if m.waitKeepSpent {
			budget = resumedBatchBudget(m.waitBatch, m.waitSpent)
			m.waitResumed = true
		}
		m.waitActiveAt = now
		next = now.Add(budget)
		m.wakePending = false
		m.waitIdleSeen = false
	}
	m.updateWaitDeadlineLocked(next)
}

func (m *PhoneTransferManager) boundedDeadlineLocked(next time.Time) time.Time {
	if !m.waitLimit.IsZero() && next.After(m.waitLimit) {
		return m.waitLimit
	}
	return next
}

// The desktop worker restarts the batch timer on Active. Only an explicit
// mobile signal for the running session can renew it here. Coalesce bursts.
func (m *PhoneTransferManager) renewActiveWaitLocked(now time.Time) bool {
	if m.waitChanged == nil || m.waitBatch <= 0 || !m.mobileConfirmed || m.mobileIdle || m.waitResumed ||
		m.state != TransferReceiving || !now.Before(m.waitDeadline) {
		return false
	}
	next := m.boundedDeadlineLocked(now.Add(m.waitBatch))
	if next.Sub(m.waitDeadline) < min(time.Second, m.waitBatch/3) || !next.After(m.waitDeadline) {
		return false
	}
	m.waitActiveAt = now
	m.updateWaitDeadlineLocked(next)
	return true
}

func (m *PhoneTransferManager) updateWaitDeadlineLocked(next time.Time) {
	next = m.boundedDeadlineLocked(next)
	if !next.Equal(m.waitDeadline) {
		m.waitDeadline = next
		select {
		case m.waitChanged <- struct{}{}:
		default:
		}
	}
}

func (m *PhoneTransferManager) finishTransferWait() {
	m.mu.Lock()
	m.waitStarted, m.waitDeadline = time.Time{}, time.Time{}
	m.waitLimit, m.waitBatch, m.waitPaused, m.waitChanged = time.Time{}, 0, 0, nil
	m.waitIdleSeen = false
	m.crossDBPending = false
	m.mu.Unlock()
}

func transferWaitError(ctx context.Context, confirming bool) error {
	if ctx.Err() == context.Canceled {
		return &TransferError{Code: TransferErrCancelled, Message: "cancelled during phone transfer", Err: ErrTransferCancelled}
	}
	if confirming {
		return &TransferError{Code: TransferErrConfirmTimeout, Message: "timed out waiting for mobile confirmation", Err: context.DeadlineExceeded}
	}
	return &TransferError{Code: TransferErrReceiveTimeout, Message: "timed out waiting for mobile data", Err: context.DeadlineExceeded}
}

type crossDBReply struct {
	raw json.RawMessage
	err error
}

// A V1 ticket can be issued while the phone is still preparing the file.
// Race the lookup against the authenticated syncmsg_info push. Both share
// the same waitDbTimeout, even if the lookup is empty or temporarily fails.
func (m *PhoneTransferManager) waitForCrossDB(ctx context.Context, ticket, session, pub string, retry int) ([]TransferChunkDescriptor, error) {
	req, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	reply := make(chan crossDBReply, 1)
	api, host := m.api, m.pcName
	m.traceCall("get_crossdb")
	go func() {
		raw, err := api.GetCrossDB(req, map[string]any{"sync_session": ticket, "pc_name": host, "nretry": retry})
		reply <- crossDBReply{raw, err}
	}()
	return m.waitForDescriptors(ctx, reply, session, pub)
}

func (m *PhoneTransferManager) waitForTransferBatch(ctx context.Context) (TransferChunkDescriptor, bool, error) {
	// The phone often queues dozens of descriptors while the worker is
	// writing a chunk. Do not start a timer, write another checkpoint and
	// report a spurious wait for data that is already here.
	if len(m.batchCh) > 0 {
		if ctx.Err() != nil {
			return TransferChunkDescriptor{}, false, transferWaitError(ctx, false)
		}
		for {
			select {
			case err := <-m.batchErrCh:
				return TransferChunkDescriptor{}, false, err
			case status := <-m.confirmCh:
				if err := mobileTransferError(status); err != nil {
					return TransferChunkDescriptor{}, false, err
				}
			default:
				select {
				case desc := <-m.batchCh:
					return desc, true, nil
				default:
				}
				goto wait
			}
		}
	}
wait:
	items, err := m.waitForDescriptors(ctx, nil, "", "")
	if err != nil {
		return TransferChunkDescriptor{}, false, err
	}
	return items[0], true, nil
}

// Re-read the bounded deadline after a V2 activity or idle transition.
func (m *PhoneTransferManager) waitForDescriptors(ctx context.Context, cross <-chan crossDBReply, session, pub string) ([]TransferChunkDescriptor, error) {
	deadline := m.beginTransferWait(ctx, false)
	m.mu.Lock()
	changed := m.waitChanged
	m.mu.Unlock()
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	for {
		select {
		case <-timer.C:
			m.mu.Lock()
			left := time.Until(m.waitDeadline)
			m.mu.Unlock()
			if left <= 0 {
				return nil, transferWaitError(ctx, false)
			}
			timer.Reset(left)
		case <-changed:
			m.mu.Lock()
			left := time.Until(m.waitDeadline)
			m.mu.Unlock()
			timer.Reset(left)
		case <-ctx.Done():
			return nil, transferWaitError(ctx, false)
		case err := <-m.batchErrCh:
			return nil, err
		case status := <-m.confirmCh:
			if err := mobileTransferError(status); err != nil {
				return nil, err
			}
		case result := <-cross:
			cross = nil
			if len(m.batchCh) > 0 {
				continue
			}
			if result.err == nil {
				items, returned, err := parsePhoneV1Chunks(result.raw, session, m.selfID, pub)
				if err != nil {
					return nil, err
				}
				if returned != session {
					return nil, &TransferError{Code: TransferErrPayloadInvalid, Message: "GetCrossDB returned a different session"}
				}
				if len(items) > 0 {
					m.traceCall("get_crossdb · ready")
					m.finishTransferWait()
					return items, nil
				}
			}
			m.mu.Lock()
			m.crossDBPending = true
			if result.err != nil {
				var apiErr *zalo.APIError
				switch {
				case errors.As(result.err, &apiErr):
					m.traceLocked("get_crossdb · error", strconv.Itoa(apiErr.ErrorCode))
				case errors.Is(result.err, context.DeadlineExceeded):
					m.traceLocked("get_crossdb · timeout", "")
				default:
					m.traceLocked("get_crossdb · error", "")
				}
			} else {
				m.traceLocked("get_crossdb · empty", "")
			}
			m.mu.Unlock()
			m.emitSnapshot()
		case desc := <-m.batchCh:
			m.finishTransferWait()
			return []TransferChunkDescriptor{desc}, nil
		}
	}
}

func mobileTransferError(status int) error {
	switch status {
	case MobileStatusUserReject:
		return &TransferError{Code: TransferErrMobileRejected, Message: "user rejected transfer on mobile"}
	case MobileStatusUserCancel:
		return &TransferError{Code: TransferErrCancelled, Message: "user cancelled transfer on mobile", Err: ErrTransferCancelled}
	case MobileStatusMasterDeviceBusy:
		return &TransferError{Code: TransferErrMobileBusy, Message: "mobile device is busy with another backup/restore"}
	case MobileStatusMasterDeviceLowStorage:
		return &TransferError{Code: TransferErrMobileLowStorage, Message: "mobile device has insufficient storage"}
	case MobileStatusMasterDeviceLogout:
		return &TransferError{Code: TransferErrMobileLogout, Message: "mobile account logged out during transfer"}
	}
	return nil
}
