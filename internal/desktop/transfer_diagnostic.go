package desktop

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Opt-in for a single diagnostic run. Keep it independent of the clipboard
// trace and of the user's database. No control bodies, URLs, error messages,
// identities or session identifiers cross this boundary.
type phoneDiagnostic struct {
	lines   chan string
	mu      sync.Mutex
	sampled map[string]time.Time
}

// Hot paths can emit a dozen events per package. Sample repetitive progress
// so a long transfer still records the final session disposal and ACK.
func (d *phoneDiagnostic) allow(key string, interval time.Duration) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := time.Now()
	if now.Sub(d.sampled[key]) < interval {
		return false
	}
	if d.sampled == nil {
		d.sampled = make(map[string]time.Time)
	}
	d.sampled[key] = now
	return true
}

var diagnosticPhoneRun atomic.Pointer[phoneDiagnostic]

func startPhoneDiagnostics() {
	if os.Getenv("ZALOGO_SYNC_TRACE") != "1" {
		return
	}
	root, err := os.UserCacheDir()
	if err != nil {
		return
	}
	root = filepath.Join(root, "ZaloGo")
	if os.MkdirAll(root, 0700) != nil {
		return
	}
	f, err := os.OpenFile(filepath.Join(root, fmt.Sprintf("sync-check-%d.log", os.Getpid())), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return
	}
	d := &phoneDiagnostic{lines: make(chan string, 128)}
	diagnosticPhoneRun.Store(d)
	go func() {
		defer f.Close()
		defer diagnosticPhoneRun.CompareAndSwap(d, nil)
		timer := time.NewTimer(30 * time.Minute)
		defer timer.Stop()
		for range 4096 {
			select {
			case <-timer.C:
				return
			case line := <-d.lines:
				if _, err := fmt.Fprintln(f, line); err != nil {
					return
				}
			}
		}
	}()
	d.write("started")
}

func (d *phoneDiagnostic) write(line string) {
	select {
	case d.lines <- time.Now().UTC().Format("15:04:05.000") + " " + line:
	default:
	}
}

func phoneDiagnosticEvent(op, code string) {
	d := diagnosticPhoneRun.Load()
	if d == nil {
		return
	}
	name, _, _ := strings.Cut(op, " · ")
	switch name {
	case "WS 590", "WS 591", "WS 592":
		_, tail, _ := strings.Cut(op, " · ")
		kind, _, _ := strings.Cut(tail, " · ")
		switch kind {
		case "request_sync", "wake_up_mobile", "rejected", "cancelled", "timeout", "error", "server_ack", "abort", "cleanup", "outdated", "intermediate", "retry", "complete", "completed", "cancel", "success":
			name += " " + kind
		}
	case "re_prepare", "syncmsgmb/user_confirm", "syncmsgmb/syncmsg_info", "syncmsgmb/transfer_error",
		"transfer_sync2/transfer_status", "transfer_sync2/upload_batch", "transfer_sync2/transfer_error",
		"download_chunk", "upload_batch", "wait_confirm", "wait_data", "pull_mobile_msg", "get_crossdb",
		"cancel_pull_mobile_msg", "delete_mobile_snapshot", "confirm_sync_msg",
		"old_session_cleanup_failed", "old_session_closed", "old_session_expired", "batch_invalid_envelope", "batch_wrong_session", "batch_no_session", "batch_other_device", "batch_received":
	default:
		return
	}
	switch name {
	case "batch_received", "transfer_sync2/upload_batch", "download_chunk", "wait_data":
		if code == "" && !d.allow(name, 5*time.Second) {
			return
		}
	}
	if n, err := strconv.ParseInt(code, 10, 32); err == nil {
		name += " code=" + strconv.FormatInt(n, 10)
	}
	d.write(name)
}

func phoneDiagnosticSnapshot(s TransferSnapshot) {
	d := diagnosticPhoneRun.Load()
	if d == nil || phoneResultSlot(s.Mode) < 0 {
		return
	}
	switch s.State {
	case TransferInspecting, TransferRequesting, TransferWaitingConfirm, TransferReceiving, TransferVerifying, TransferDecrypting, TransferImporting, TransferAcking, TransferAckPending, TransferCompleted, TransferCancelling, TransferCancelled, TransferFailed:
	default:
		return
	}
	switch s.State {
	case TransferReceiving, TransferImporting, TransferDecrypting, TransferVerifying:
		if s.DownloadRetry == 0 {
			key := "stream"
			if s.WaitDeadlineMS > 0 {
				key = "waiting"
			}
			if !d.allow(key, 2*time.Second) {
				return
			}
		}
	}
	line := fmt.Sprintf("%s %s status=%d bytes=%d chunks=%d imported=%d committed=%t ack=%t", transferProtocol(s.Mode), s.State, s.MobileStatus, s.ReceivedBytes, s.ReceivedChunks, s.ImportedMessages, s.ImportedCommitted, s.AckSent)
	if s.RetryRound > 0 {
		line += fmt.Sprintf(" round=%d remaining=%d", s.RetryRound, s.RetryPartitions)
	}
	if s.State == TransferFailed {
		line += " failure=" + transferFriendlyError(s.ErrorCode)
		if step := transferFailureStep(s.FailureStep); step != "" {
			line += " step=" + step
		}
	}
	if s.DownloadRetry > 0 {
		line += fmt.Sprintf(" retry=%d http=%d", s.DownloadRetry, s.DownloadStatus)
	}
	if s.WaitDeadlineMS > s.WaitStartedMS && s.WaitStartedMS > 0 {
		line += " wait_ms=" + strconv.FormatInt(s.WaitDeadlineMS-s.WaitStartedMS, 10)
	}
	d.write(line)
}
