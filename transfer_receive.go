package main

import (
	"context"
	"time"
)

// Keep the basic TransferAPI usable for offline transports and older plugins.
type progressDownloadAPI interface {
	DownloadChunkProgress(context.Context, string, func(received, total int64)) ([]byte, error)
}

func (m *PhoneTransferManager) downloadWithProgress(ctx context.Context, url string) ([]byte, error) {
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

// Keep one deadline for this batch. A status heartbeat or repeated confirm
// is not data. Cancellation, rejection and storage errors still terminate it.
func (m *PhoneTransferManager) waitForTransferBatch(ctx context.Context) (TransferChunkDescriptor, bool, error) {
	timer := time.NewTimer(m.confirmTimeout)
	defer timer.Stop()
	for {
		select {
		case <-timer.C:
			return TransferChunkDescriptor{}, false, &TransferError{Code: TransferErrReceiveTimeout, Message: "timed out waiting for the next transfer batch"}
		case <-ctx.Done():
			return TransferChunkDescriptor{}, false, &TransferError{Code: TransferErrCancelled, Message: "cancelled while receiving a transfer batch", Err: ErrTransferCancelled}
		case err := <-m.batchErrCh:
			return TransferChunkDescriptor{}, false, err
		case status := <-m.confirmCh:
			if err := mobileTransferError(status); err != nil {
				return TransferChunkDescriptor{}, false, err
			}
		case desc := <-m.batchCh:
			return desc, true, nil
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
