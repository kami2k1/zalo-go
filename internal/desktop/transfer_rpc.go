package desktop

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	zalo "github.com/kami2k1/zalo-api"
)

// Keep the numeric code for diagnostics, without copying server text, IDs or
// response bodies into the report or the checkpoint.
func (m *PhoneTransferManager) syncRPCError(op string, err error) error {
	if err == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.syncRPCErrorLocked(op, err)
}

func (m *PhoneTransferManager) syncRPCErrorLocked(op string, err error) error {
	var apiErr *zalo.APIError
	switch {
	case errors.As(err, &apiErr):
		m.traceLocked(op+" · rejected", strconv.Itoa(apiErr.ErrorCode))
		return &zalo.APIError{ServiceCode: apiErr.ServiceCode, ErrorCode: apiErr.ErrorCode}
	case errors.Is(err, context.DeadlineExceeded):
		m.traceLocked(op+" · timeout", "")
	case errors.Is(err, context.Canceled):
		m.traceLocked(op+" · cancelled", "")
	default:
		m.traceLocked(op+" · error", "")
	}
	return err
}

func (m *PhoneTransferManager) disposeV2(ctx context.Context, sessionID string, reason int, step string) error {
	op := "WS 591 · " + step
	m.traceCall(op)
	_, err := m.api.SendSyncCommand(ctx, WSCmdSyncAckDeleteSession, map[string]any{
		"data": map[string]any{"syncId": sessionID, "toDevice": zalo.SyncV2DeviceMobile, "reason": reason},
	})
	return m.syncRPCError(op, err)
}

func (m *PhoneTransferManager) closeIntermediateSession(ctx context.Context, sessionID string) error {
	return m.closeV2ForNext(ctx, sessionID, SyncDisposeSyncSuccess, "intermediate")
}

func (m *PhoneTransferManager) closeV2ForNext(ctx context.Context, sessionID string, reason int, step string) error {
	if err := m.disposeV2(ctx, sessionID, reason, step); err != nil {
		m.mu.Lock()
		if cancelled := m.workerCancellationLocked(ctx); cancelled != nil {
			m.mu.Unlock()
			return cancelled
		}
		// Do not advance the cursor or advertise a final ACK for a partial import.
		m.markDisposePendingLocked(reason)
		m.mu.Unlock()
		return &TransferError{Code: TransferErrSessionClose, Message: "intermediate session disposal failed", Err: err}
	}
	return nil
}

const missingV2EndStep = "V2 · thiếu tín hiệu kết thúc"

func (m *PhoneTransferManager) transferLabelLocked() string {
	if m.state == TransferCompleted && m.mode == ModePhoneTransferV1 && m.v1.Rejected > 0 {
		return "Đã đồng bộ các tin nhắn đọc được"
	}
	if m.state == TransferCompleted && m.mode == ModePhoneTransferV2 && m.v2.partial() {
		return partialV2Label
	}
	if m.state == TransferFailed && m.errCode == TransferErrReceiveTimeout && transferFailureStep(m.errDetail) == missingV2EndStep {
		return "Đã nhận dữ liệu nhưng chưa có tín hiệu kết thúc từ điện thoại."
	}
	if m.state == TransferFailed && m.mode == ModePhoneTransferV1 && m.errCode == TransferErrDecryptFailed {
		return "Không mở được gói V1. Hãy thử đồng bộ bằng V2."
	}
	if m.state == TransferFailed && m.mode == ModePhoneTransferV1 && m.errCode == TransferErrPartial {
		return "Chưa nhập đủ lịch sử V1. Các tin đã lưu vẫn được giữ."
	}
	if m.state == TransferFailed && m.errCode == TransferErrNetwork && transferFailureStep(m.errDetail) == "download_chunk · HTTP 404" {
		return "Không tìm thấy tệp đồng bộ trên máy chủ. Hãy yêu cầu gói mới."
	}
	label := transferStatusLabel(m.state, m.errCode)
	if m.state == TransferFailed && m.errCode == TransferErrServerRejected && m.requestErrorCode != 0 {
		return fmt.Sprintf("%s · mã %d", label, m.requestErrorCode)
	}
	return label
}
