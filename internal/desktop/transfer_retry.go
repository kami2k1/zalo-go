package desktop

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"time"

	zalo "github.com/kami2k1/zalo-api"
)

type transferHTTPStatus interface{ HTTPStatus() int }

func downloadResponseStatus(err error) int {
	var e transferHTTPStatus
	if errors.As(err, &e) {
		if code := e.HTTPStatus(); code >= 100 && code < 600 {
			return code
		}
	}
	return 0
}

// 26.12.20 download_backup retries a failed file after five seconds.
// Keep the same verified descriptor, never change origin or request a second
// transfer. Validation, account and permanent authentication failures stop here.
func retryMobileDownload(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, ErrTransferSizeLimit) || errors.Is(err, ErrTransferCancelled) || errors.Is(err, zalo.ErrSocketClosed) {
		return false
	}
	var api *zalo.APIError
	if errors.As(err, &api) {
		return false
	}
	var te *TransferError
	if errors.As(err, &te) && te.Code != TransferErrNetwork {
		return false
	}
	if code := downloadResponseStatus(err); code != 0 {
		return code == 404 || code == 408 || code == 425 || code >= 500
	}
	var n net.Error
	return errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) || errors.Is(err, context.DeadlineExceeded) ||
		errors.As(err, &n) && (n.Timeout() || n.Temporary())
}

func (m *PhoneTransferManager) downloadPhonePackage(ctx context.Context, mode TransferMode, index int, url string) ([]byte, error) {
	const retries = 2
	for attempt := 0; ; attempt++ {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		data, err := m.downloadWithProgress(ctx, url)
		if err == nil {
			return data, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(err, ErrTransferSizeLimit) {
			return nil, err
		}
		status := downloadResponseStatus(err)
		if mode != ModePhoneTransferV1 || attempt >= retries || !retryMobileDownload(err) {
			return nil, &TransferError{Code: TransferErrNetwork, Message: fmt.Sprintf("download chunk %d failed", index), Err: err}
		}
		m.mu.Lock()
		if stop := m.workerCancellationLocked(ctx); stop != nil {
			m.mu.Unlock()
			return nil, stop
		}
		m.downloadRetry = attempt + 1
		m.downloadStatus = status
		m.chunkBytes, m.chunkSize = 0, 0
		code := ""
		if status > 0 {
			code = strconv.Itoa(status)
		}
		m.traceLocked(fmt.Sprintf("download_chunk · retry %d/%d", attempt+1, retries), code)
		m.mu.Unlock()
		m.emitSnapshot()
		timer := time.NewTimer(5 * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
		m.mu.Lock()
		m.downloadRetry, m.downloadStatus = 0, 0
		stop := m.workerCancellationLocked(ctx)
		m.mu.Unlock()
		if stop != nil {
			return nil, stop
		}
		m.emitSnapshot()
	}
}
