package desktop

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	zalo "github.com/kami2k1/zalo-api"
)

type testFileHTTPError int

func (e testFileHTTPError) HTTPStatus() int { return int(e) }
func (e testFileHTTPError) Error() string   { return fmt.Sprintf("http %d from /private-ticket", e) }

type retryPackageAPI struct {
	*mockTransferAPI
	failures int
	err      error
	attempts int
}

func (a *retryPackageAPI) DownloadChunk(ctx context.Context, url string) ([]byte, error) {
	a.attempts++
	if a.attempts <= a.failures {
		return nil, a.err
	}
	return []byte("file"), nil
}

func TestV1PackageRetryMatchesDownloadPhase(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := &retryPackageAPI{failures: 2, err: testFileHTTPError(404)}
		m := &PhoneTransferManager{mode: ModePhoneTransferV1, state: TransferReceiving, totalChunks: 1, api: a}
		attempts := 0
		m.onSnapshotChange = func(s TransferSnapshot) {
			if s.DownloadRetry == 0 {
				return
			}
			attempts++
			title, body, _ := transferActivityText(s, false)
			if !strings.Contains(title, "tải lại") || !strings.Contains(body, "HTTP 404") || s.DownloadRetry != attempts || s.ReceivedBytes != 0 {
				t.Error("missing retry state")
			}
		}
		start := time.Now()
		got, err := m.downloadPhonePackage(t.Context(), m.mode, 0, "https://example.invalid/fixture")
		if err != nil || string(got) != "file" || a.attempts != 3 || attempts != 2 || time.Since(start) != 10*time.Second {
			t.Fatalf("retry state attempts=%d duration=%v err=%v", a.attempts, time.Since(start), err)
		}
		if strings.Contains(m.transferReport(), "private-ticket") || !strings.Contains(m.transferReport(), "retry 2/2 (404)") {
			t.Error("unsafe or incomplete retry diagnostics")
		}
	})
}

func TestV1PackageRetryStopsOnCancelOrTerminalError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, tc := range []struct {
			err  error
			mode TransferMode
			want int
		}{
			{testFileHTTPError(404), ModePhoneTransferV1, 3}, {testFileHTTPError(503), ModePhoneTransferV1, 3}, {io.ErrUnexpectedEOF, ModePhoneTransferV1, 3},
			{testFileHTTPError(404), ModePhoneTransferV2, 1}, {testFileHTTPError(401), ModePhoneTransferV1, 1}, {testFileHTTPError(403), ModePhoneTransferV1, 1},
			{ErrTransferSizeLimit, ModePhoneTransferV1, 1}, {zalo.ErrSocketClosed, ModePhoneTransferV1, 1}, {&zalo.APIError{ErrorCode: 211}, ModePhoneTransferV1, 1},
		} {
			a := &retryPackageAPI{failures: 10, err: tc.err}
			m := &PhoneTransferManager{mode: tc.mode, state: TransferReceiving, api: a}
			_, err := m.downloadPhonePackage(t.Context(), m.mode, 0, "")
			if err == nil || a.attempts != tc.want {
				t.Errorf("wanted %d attempts for %T got %d", tc.want, tc.err, a.attempts)
			}
			if tc.err == testFileHTTPError(404) && transferFailureStep(err.Error()) != "download_chunk · HTTP 404" {
				t.Error("lost status on final failure")
			}
		}
		a := &retryPackageAPI{failures: 2, err: testFileHTTPError(404)}
		m := &PhoneTransferManager{mode: ModePhoneTransferV1, state: TransferReceiving, api: a}
		ctx, cancel := context.WithCancel(t.Context())
		m.onSnapshotChange = func(s TransferSnapshot) {
			if s.DownloadRetry == 1 {
				cancel()
			}
		}
		_, err := m.downloadPhonePackage(ctx, m.mode, 0, "")
		if !errors.Is(err, context.Canceled) || a.attempts != 1 || m.Snapshot().DownloadRetry != 0 {
			t.Fatal("cancel caused more network requests")
		}
	})
}

func TestOptInTransferDiagnosticsNeverLogUntrustedFields(t *testing.T) {
	d := &phoneDiagnostic{lines: make(chan string, 8)}
	if !diagnosticPhoneRun.CompareAndSwap(nil, d) {
		t.Fatal("test already has diagnostic writer")
	}
	defer diagnosticPhoneRun.CompareAndSwap(d, nil)
	phoneDiagnosticEvent("private-operation", "1")
	phoneDiagnosticEvent("WS 590 · request_sync · private-ticket", "private-code")
	phoneDiagnosticEvent("transfer_sync2/transfer_status", "5")
	phoneDiagnosticSnapshot(TransferSnapshot{Mode: ModePhoneTransferV2, State: TransferFailed, AccountID: "private-account", SessionID: "private-session", ErrorDetail: "private-url", LastControlEvent: "private-event", FailureStep: "private-step", ErrorCode: "private-error"})
	if len(d.lines) != 3 {
		t.Fatal("diagnostic did not filter unknown event")
	}
	for len(d.lines) > 0 {
		if strings.Contains(<-d.lines, "private-") {
			t.Fatal("diagnostic leaked a private value")
		}
	}
}

func TestTransferTraceRetainsTerminalAfterBurst(t *testing.T) {
	d := &phoneDiagnostic{lines: make(chan string, 128)}
	if !diagnosticPhoneRun.CompareAndSwap(nil, d) {
		t.Fatal("diagnostic writer busy")
	}
	defer diagnosticPhoneRun.CompareAndSwap(d, nil)
	for i := range 5000 {
		phoneDiagnosticEvent("batch_received", "")
		phoneDiagnosticEvent("transfer_sync2/upload_batch", "")
		phoneDiagnosticEvent("wait_data", "")
		phoneDiagnosticSnapshot(TransferSnapshot{Mode: ModePhoneTransferV2, State: TransferImporting, ReceivedChunks: i})
	}
	phoneDiagnosticEvent("WS 591 · retry", "")
	phoneDiagnosticSnapshot(TransferSnapshot{Mode: ModePhoneTransferV2, State: TransferCompleted, ReceivedChunks: 5000, ImportedCommitted: true, AckSent: true})
	if len(d.lines) > 12 {
		t.Fatal("burst used entire trace budget")
	}
	var log strings.Builder
	for len(d.lines) > 0 {
		log.WriteString(<-d.lines)
	}
	if !strings.Contains(log.String(), "WS 591 retry") || !strings.Contains(log.String(), "committed=true ack=true") {
		t.Fatal("final disposition was lost")
	}
}
