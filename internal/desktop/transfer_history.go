package desktop

import (
	"strconv"
	"strings"
	"time"
)

// Only the main checkpoint owns an ACK or a remote session. The two
// display records are inert and never contain IDs, keys, URLs or error text.
type phoneResultRecord struct {
	V2                                transferV2Progress `json:"v2,omitzero"`
	V1                                transferV1Progress `json:"v1,omitzero"`
	UpdatedMS                         int64
	Mode                              TransferMode
	State                             TransferState
	Code                              TransferErrorCode
	Step                              string
	Signal, SignalCode                string
	SignalMS, Bytes                   int64
	WaitStartedMS, WaitDeadlineMS     int64
	RequestErrorCode                  int
	Chunks, TotalChunks, Imported     int
	Deduplicated, RecallsApplied      int
	Confirmed, Bypass, Committed, Ack bool
}

func phoneResultSlot(mode TransferMode) int {
	switch mode {
	case ModePhoneTransferV1:
		return 0
	case ModePhoneTransferV2:
		return 1
	}
	return -1
}

// Also classifies the previous build's wrapped errors without exposing them.
func transferFailureStep(detail string) string {
	if strings.HasPrefix(detail, "download chunk ") || strings.HasPrefix(detail, "authenticated chunk download failed") || strings.HasPrefix(detail, "download_chunk") || strings.HasPrefix(detail, "chunk HTTP status ") {
		low := strings.ToLower(detail)
		for _, tag := range []string{"http ", "http status "} {
			if _, tail, ok := strings.Cut(low, tag); ok && len(tail) >= 3 {
				if status, err := strconv.Atoi(tail[:3]); err == nil && status >= 300 && status <= 599 {
					return "download_chunk · HTTP " + strconv.Itoa(status)
				}
			}
		}
		for _, v := range []struct{ needle, category string }{
			{"context deadline exceeded", "timeout"}, {"timed out", "timeout"}, {"timeout", "timeout"}, {"does not match", "mismatch"},
			{"no such host", "DNS"}, {"lookup ", "DNS"}, {"connection reset", "reset"}, {"connection was forcibly closed", "reset"},
			{"certificate", "TLS"}, {"tls:", "TLS"}, {"unexpected eof", "EOF"}, {"context canceled", "cancelled"},
			{"valid https url", "URL"}, {"invalid download url", "URL"}, {"invalid url escape", "URL"}, {"exceed", "limit"}, {"too large", "limit"},
			{"forbidden", "blocked"}, {"not allowed", "blocked"}, {"untrusted", "blocked"}, {"host is not", "blocked"},
		} {
			if strings.Contains(low, v.needle) || detail == "download_chunk · "+v.category {
				return "download_chunk · " + v.category
			}
		}
		return "download_chunk"
	}

	for _, step := range []struct{ prefix, stage string }{
		{"V1 reader unavailable", "V1 · thiếu bộ đọc tương thích trên máy"},
		{"V1 reader input invalid", "V1 · thiếu hoặc sai thông tin gói"},
		{"V1 reader open failed", "V1 · bộ đọc không mở được gói"},
		{"V1 reader response invalid", "V1 · không đọc được kết quả"},
		{"V1 reader output invalid", "V1 · cơ sở dữ liệu thiếu hoặc hỏng"},
		{"V1 unsupported database schema", "V1 · chưa hỗ trợ cấu trúc dữ liệu"},
		{"V1 message record invalid", "V1 · không đọc được một số tin"},
		{"V1 attachment invalid", "V1 · không đọc được tệp đính kèm"},
		{"V1 attachment over limit", "V1 · tệp đính kèm vượt giới hạn"},
		{"V1 staging unavailable", "V1 · không tạo được thư mục tạm"},
		{"V1 staging cleanup failed", "V1 · chưa dọn được dữ liệu tạm"},
		{"V1 reader timeout", "V1 · bộ đọc ngừng phản hồi"},
		{"V1 no available conversations", "V1 · không có hội thoại phù hợp"},
		{"V1 database incomplete", "V1 · gói thiếu cuộc trò chuyện hoặc tin nhắn"},
		{"V1: unresolved ", "V1 · chưa xác định được hội thoại hoặc người gửi"},
		{"V1: mobile ID lookup failed", "V1 · chưa đối chiếu được tài khoản"},
		{"V1: group membership unavailable", "V1 · chưa tải được danh sách nhóm"},
		{"PullMobileMsg failed", "pull_mobile_msg"},
		{"RequestTransferSyncV2 failed", "WS 590"},
		{"WS 590 rejected", "WS 590"},
		{"mobile syncmsgmb transfer_error", "syncmsgmb/transfer_error"},
		{"mobile transfer_error", "transfer_sync2/transfer_error"},
		{"GetCrossDB failed", "get_crossdb"},
		{"missing encrypted_key for session", "V1 · thiếu thông tin khóa phiên"},
		{"invalid base64 encrypted key", "V1 · thông tin khóa phiên không hợp lệ"},
		{"RSA key unwrap failed", "V1 · không mở được khóa phiên"},
		{"unwrapped key length invalid", "V1 · độ dài khóa phiên không hợp lệ"},
		{"chunk decryption or account/session verification failed", "V1 · không xác thực được gói dữ liệu"},
		{"resolve user partitions failed", "V2 · tra cứu mã người dùng"},
		{"resolve My Documents partition failed", "V2 · tra cứu My Documents"},
		{"resolve group partitions failed", "V2 · tra cứu mã nhóm"},
		{"unresolved direct partition", "V2 · chưa xác định được hội thoại"},
		{"unanswered message partitions", "V2 · thiếu dữ liệu hội thoại"},
		{"incomplete message ranges", "V2 · thiếu một phần lịch sử hội thoại"},
		{"incomplete Sync V2 transfer", "V2 · thiếu gói dữ liệu"},
		{"missing Sync V2 final boundary", missingV2EndStep},
		{"inconsistent transfer chunk boundary", "Số thứ tự và tổng số gói không khớp"},
	} {
		if strings.HasPrefix(detail, step.prefix) || detail == step.stage {
			return step.stage
		}
	}
	return ""
}

func (r phoneResultRecord) saved() savedPhoneResult {
	last := savedPhoneResultFrom(TransferCheckpoint{V1: r.V1, V2: r.V2, Mode: r.Mode, State: r.State, UpdatedAtMS: r.UpdatedMS, LastErrorCode: r.Code, LastError: r.Step,
		LastSignal: r.Signal, LastSignalCode: r.SignalCode, LastSignalMS: r.SignalMS, ReceivedBytes: r.Bytes, PriorChunks: r.Chunks, ImportedMessages: r.Imported,
		WaitStartedMS: r.WaitStartedMS, WaitDeadlineMS: r.WaitDeadlineMS, RequestErrorCode: r.RequestErrorCode,
		Confirmed: r.Confirmed, BypassConfirmed: r.Bypass, ImportedCommitted: r.Committed, AckSent: r.Ack, DeduplicatedMsgs: r.Deduplicated, RecallsApplied: r.RecallsApplied})
	// The inert record already stores aggregate counts, without a chunk map.
	last.snapshot.TotalChunks = r.TotalChunks
	return last
}

func summaryOfPhoneResult(cp TransferCheckpoint) *phoneResultRecord {
	slot := phoneResultSlot(cp.Mode)
	if slot < 0 || cp.UpdatedAtMS <= 0 || isActiveTransferState(cp.State) || cp.State == TransferIdle {
		return nil
	}
	s := savedPhoneResultFrom(cp).snapshot
	return &phoneResultRecord{V1: s.V1, V2: s.V2, UpdatedMS: cp.UpdatedAtMS, Mode: cp.Mode, State: s.State, Code: s.ErrorCode, Step: s.FailureStep,
		Signal: s.LastControlEvent, SignalCode: s.LastControlCode, SignalMS: s.LastControlAtMS, Bytes: s.ReceivedBytes, Chunks: s.ReceivedChunks, TotalChunks: s.TotalChunks,
		WaitStartedMS: s.WaitStartedMS, WaitDeadlineMS: s.WaitDeadlineMS, RequestErrorCode: cp.RequestErrorCode,
		Imported: s.ImportedMessages, Deduplicated: s.DeduplicatedMsgs, RecallsApplied: s.RecallsApplied,
		Confirmed: s.MobileConfirmed, Bypass: s.BypassConfirmed, Committed: cp.ImportedCommitted, Ack: cp.AckSent}
}

func (m *PhoneTransferManager) rememberPhoneResultLocked(cp TransferCheckpoint) {
	if item := summaryOfPhoneResult(cp); item != nil {
		slot := phoneResultSlot(cp.Mode)
		m.phoneResults[slot] = item
	}
}

func (m *PhoneTransferManager) loadPhoneResultsLocked(cp TransferCheckpoint) {
	for i, record := range cp.PhoneResults {
		if record != nil && record.UpdatedMS > 0 && phoneResultSlot(record.Mode) == i && !isActiveTransferState(record.State) {
			// Summary slots are strictly display-only, even on a corrupted or older checkpoint.
			r := *record
			r.Step = transferFailureStep(r.Step)
			m.phoneResults[i] = &r
		}
	}
	m.rememberPhoneResultLocked(cp)
}

func addHistoricalPhoneRow(d *deskSheet, m *PhoneTransferManager, source phoneSyncSource, record *phoneResultRecord) {
	last := record.saved()
	s := last.snapshot
	title := "Lần trước · " + transferProtocol(s.Mode) + " · " + time.UnixMilli(last.updated).Format("02/01 15:04:05")
	d.add("Info_24_Line", title, s.StatusLabel, func() {
		detail := newSheet("Lần đồng bộ trước", func() { openPhoneProtocolSheet(m, source) })
		detail.add("Info_24_Line", title, s.StatusLabel, nil)
		addTransferCounters(detail, s)
		detail.add("Info_24_Line", "Dữ liệu đã lưu trên máy", "Trạng thái tại lần ghi gần nhất của PC", nil)
	})
}
