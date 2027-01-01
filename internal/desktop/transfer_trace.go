package desktop

import (
	"fmt"
	"strings"
	"time"
)

// Keep a short in-memory trace of known operation names and numeric status
// codes. Never include raw payloads, identities, tickets, URLs or error text.
type transferTraceEntry struct {
	at       time.Time
	op, code string
}

func (m *PhoneTransferManager) traceLocked(op, code string) {
	phoneDiagnosticEvent(op, code)
	const limit = 24
	last := len(m.transferTrace) - 1
	if last >= 0 && m.transferTrace[last].op == op && m.transferTrace[last].code == code {
		m.transferTrace[last].at = time.Now()
		return
	}
	if len(m.transferTrace) == limit {
		copy(m.transferTrace, m.transferTrace[1:])
		m.transferTrace = m.transferTrace[:limit-1]
	}
	m.transferTrace = append(m.transferTrace, transferTraceEntry{time.Now(), op, code})
}

func (m *PhoneTransferManager) traceCall(op string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.traceLocked(op, "")
}

func (m *PhoneTransferManager) transferReport() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.snapshotLocked()
	var b strings.Builder
	fmt.Fprintf(&b, "Zalo Go · %s · %s\n", transferProtocol(s.Mode), s.State)
	for _, e := range m.transferTrace {
		fmt.Fprintf(&b, "%s %s", e.at.Format("15:04:05"), e.op)
		if e.code != "" {
			fmt.Fprintf(&b, " (%s)", e.code)
		}
		b.WriteByte('\n')
	}
	if s.InterruptedAtMS > 0 {
		fmt.Fprintf(&b, "previous_checkpoint_ms=%d cleanup_pending=%t\n", s.InterruptedAtMS, s.DisposePending)
		if s.LastControlEvent != "" {
			fmt.Fprintf(&b, "previous_signal=%s code=%s time_ms=%d\n", s.LastControlEvent, s.LastControlCode, s.LastControlAtMS)
		}
	}
	if s.WaitDeadlineMS > s.WaitStartedMS && s.WaitStartedMS > 0 {
		fmt.Fprintf(&b, "wait_limit_ms=%d\n", s.WaitDeadlineMS-s.WaitStartedMS)
	}
	fmt.Fprintf(&b, "bytes=%d chunks=%d imported=%d committed=%t ack=%t", s.ReceivedBytes, s.ReceivedChunks, s.ImportedMessages, s.ImportedCommitted, s.AckSent)
	if s.Mode == ModePhoneTransferV2 {
		p := s.V2
		fmt.Fprintf(&b, "\nunmapped_groups=%d unmapped_rows=%d duplicate=%d recalled=%d temporary=%d protected=%d deleted=%d invalid=%d", p.UnmappedGroups, p.UnmappedRows, s.DeduplicatedMsgs, s.RecallsApplied, p.Temporary, p.Protected, p.Deleted, p.Invalid)
	}
	if s.Mode == ModePhoneTransferV1 && s.V1.Downloaded {
		p := s.V1
		fmt.Fprintf(&b, "\nv1_file=true db_info=%t format=%d threads=%d opened=%d expected=%d scanned=%d duplicate=%d omitted=%d rejected=%d", p.HasInfo, p.Format, p.Threads, p.Opened, p.Expected, p.Scanned, s.DeduplicatedMsgs, p.Omitted, p.Rejected)
	}
	if s.FailureStep != "" {
		fmt.Fprintf(&b, "\nstep=%s", s.FailureStep)
	}
	if s.ErrorCode != TransferErrNone {
		fmt.Fprintf(&b, "\nerror=%s", s.ErrorCode)
	}
	return b.String()
}

func addTransferTraceButton(d *deskSheet, mgr *PhoneTransferManager, s TransferSnapshot) {
	if s.Mode != ModePhoneTransferV1 && s.Mode != ModePhoneTransferV2 {
		return
	}
	d.add("Copy_24_Line", "Sao chép chẩn đoán", "Thời gian, lệnh, mã trạng thái và số byte", func() {
		if copyText(mgr.transferReport()) {
			notice("Đã sao chép chẩn đoán đồng bộ")
		}
	})
}
