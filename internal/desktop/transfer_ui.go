package desktop

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Owned by SDL, and scheduled only while the live status sheet is visible.
var transferStatusNextTick time.Time

func transferBarPercent(s TransferSnapshot) int {
	if s.Mode == ModePhoneTransferV1 {
		p := s.V1
		switch {
		case s.State == TransferDecrypting && p.Opened > 0 && p.Threads >= p.Opened:
			return min(99, int(int64(p.Opened)*100/int64(p.Threads)))
		case s.State == TransferImporting && p.Scanned > 0 && p.Expected >= p.Scanned:
			return min(99, int(int64(p.Scanned)*100/int64(p.Expected)))
		}
	}
	if s.State == TransferReceiving && s.ChunkBytes > 0 {
		if s.ChunkSize < s.ChunkBytes {
			return 0
		}
		return int(s.ChunkBytes * 100 / s.ChunkSize)
	}
	return s.ProgressPercent
}

func groupedCount(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "." + s[i:]
	}
	return s
}

// transferActivityText displays only the phase/counters that the worker has
// actually emitted. Unknown totals never become a manufactured percentage.
func transferActivityText(s TransferSnapshot, mobileIdle bool) (title, detail, tone string) {
	tone = "syncing"
	if s.historyView == transferViewPending {
		return s.StatusLabel, "Đang mở tin nhắn đã lưu trên máy", tone
	}
	if s.State == TransferReceiving && s.ChunkBytes > 0 {
		if s.ChunkSize > 0 && s.ChunkBytes <= s.ChunkSize {
			return fmt.Sprintf("Đang tải gói dữ liệu · %d%%", transferBarPercent(s)), fmt.Sprintf("%s / %s trong gói hiện tại", dataSize(s.ChunkBytes), dataSize(s.ChunkSize)), tone
		}
		return "Đang tải gói dữ liệu", fmt.Sprintf("Đã nhận %s trong gói hiện tại", dataSize(s.ChunkBytes)), tone
	}
	if mobileIdle {
		return "Đồng bộ đã tạm dừng", "Mở Zalo trên điện thoại để tiếp tục", "paused"
	}
	title = s.StatusLabel
	if title == "" {
		title = transferStatusLabel(s.State, s.ErrorCode)
	}
	if s.Mode == ModePCBackupUpload && isActiveTransferState(s.State) {
		switch s.State {
		case TransferInspecting:
			title = "Đang chuẩn bị sao lưu tin nhắn..."
		case TransferRequesting:
			title = "Đang gửi yêu cầu sao lưu..."
		case TransferUploading:
			title = "Đang sao lưu tin nhắn..."
		case TransferCancelling:
			title = "Đang dừng sao lưu..."
		}
	}
	switch s.State {
	case TransferInspecting:
		detail = "Đang chuẩn bị yêu cầu trên máy tính"
	case TransferRequesting:
		detail = "Đang liên hệ điện thoại. Hãy giữ Zalo mở."
		if s.Mode == ModePhoneTransferV1 {
			detail = "Đang liên hệ điện thoại · pull_mobile_msg"
		} else if s.Mode == ModePhoneTransferV2 {
			detail = "Đang liên hệ điện thoại · WS 590"
		}
	case TransferWaitingConfirm:
		tone = "waiting"
		detail = "Mở Zalo trên điện thoại và xác nhận yêu cầu"
	case TransferReceiving:
		if s.ReceivedChunks == 0 && s.ImportedMessages == 0 {
			detail = "Đang chờ điện thoại gửi dữ liệu"
			if s.WaitDeadlineMS > 0 && s.MobileConfirmed {
				title = "Đã xác nhận · Chờ gói dữ liệu"
				detail = "Điện thoại có thể đang đóng gói tin nhắn"
				if s.Mode == ModePhoneTransferV2 && (s.BypassConfirmed || s.MobileStatus == MobileStatusBypassConfirmed) {
					title = "Không cần xác nhận · Chờ gói đầu tiên"
					detail = "Điện thoại đã bỏ qua bước hỏi xác nhận"
				}
			} else if s.LastControlEvent == "syncmsgmb/syncmsg_info" || s.LastControlEvent == "transfer_sync2/upload_batch" {
				title = "Đã có thông tin gói dữ liệu"
				detail = "Đang kết nối để tải gói đầu tiên"
			}
		}
	case TransferVerifying:
		detail = "Đang kiểm tra gói dữ liệu đã nhận"
	case TransferDecrypting:
		detail = "Đang xử lý gói dữ liệu đã nhận"
		if s.Mode == ModePhoneTransferV1 && s.V1.Downloaded {
			title = "Đang mở gói tin nhắn V1"
			if s.V1.Opened > 0 {
				detail = "Đã mở " + groupedCount(s.V1.Opened) + " cuộc trò chuyện"
				if s.V1.Threads >= s.V1.Opened {
					detail = "Đã mở " + groupedCount(s.V1.Opened) + "/" + groupedCount(s.V1.Threads) + " cuộc trò chuyện"
				}
			}
		}
	case TransferImporting:
		detail = "Đang lưu tin nhắn vào lịch sử trên máy"
		if s.Mode == ModePhoneTransferV1 && s.V1.Downloaded {
			detail = "Đang đối chiếu cuộc trò chuyện với tài khoản"
			if s.V1.Scanned > 0 {
				detail = "Đã kiểm tra " + groupedCount(s.V1.Scanned) + " tin nhắn"
				if s.V1.Expected >= s.V1.Scanned {
					detail = "Đã kiểm tra " + groupedCount(s.V1.Scanned) + "/" + groupedCount(s.V1.Expected) + " tin nhắn"
				}
			}
		}
	case TransferAcking:
		detail = "Đã lưu dữ liệu. Đang xác nhận hoàn tất với điện thoại"
	case TransferUploading:
		detail = "Bản sao lưu tiếp tục chạy khi thu gọn cửa sổ"
	case TransferCancelling:
		detail = "Đang dừng quá trình hiện tại"
	}
	if s.State == TransferReceiving && s.DownloadRetry > 0 {
		title = fmt.Sprintf("Đang chờ tải lại gói · Lần %d/2", s.DownloadRetry)
		detail = "Tự thử lại sau 5 giây"
		if s.DownloadStatus > 0 {
			detail = fmt.Sprintf("HTTP %d · Tự thử lại sau 5 giây", s.DownloadStatus)
		}
	}
	if s.Mode == ModePCBackupUpload {
		if s.TotalChunks > 0 {
			detail = fmt.Sprintf("Đã gửi %d/%d gói dữ liệu", s.UploadedChunks, s.TotalChunks)
		} else if s.UploadedChunks > 0 {
			detail = fmt.Sprintf("Đã gửi %d gói dữ liệu", s.UploadedChunks)
		}
	} else if s.State == TransferReceiving && s.DownloadRetry == 0 && s.ReceivedChunks > 0 {
		detail = "Đang nhận dữ liệu từ điện thoại"
		if s.WaitDeadlineMS > 0 {
			detail = "Đang chờ điện thoại gửi gói tiếp theo"
		}
		if s.TotalChunks > 0 {
			detail = fmt.Sprintf("Đã nhận %d/%d gói dữ liệu", s.ReceivedChunks, s.TotalChunks)
		}
	}
	if s.ProgressPercent > 0 {
		title = fmt.Sprintf("%s %d%%", strings.TrimSuffix(strings.TrimSuffix(title, "..."), "…"), s.ProgressPercent)
	} else if s.Mode != ModePCBackupUpload && (s.State == TransferReceiving || s.State == TransferImporting) && s.DownloadRetry == 0 {
		if s.ImportedMessages > 0 {
			title = "Đã lưu " + groupedCount(s.ImportedMessages) + " tin nhắn"
		} else if s.ReceivedChunks > 0 && s.TotalChunks == 0 {
			title = fmt.Sprintf("Đã nhận %d gói dữ liệu", s.ReceivedChunks)
		}
	}
	if s.RetryRound > 0 && s.RetryPartitions > 0 && (s.State == TransferRequesting || s.State == TransferReceiving && s.WaitDeadlineMS > 0) {
		title = fmt.Sprintf("Đang yêu cầu lại phần còn thiếu · Lần %d", s.RetryRound)
		detail = fmt.Sprintf("%d cuộc trò chuyện · Đã giữ các gói đã lưu", s.RetryPartitions)
	}
	return title, detail, tone
}

func refreshPhoneTransferUI(n *network) bool {
	if n == nil || n != online || n.closed.Load() || n.backgroundSyncContext().Err() != nil {
		return false
	}
	mgr := existingPhoneTransferForNetwork(n)
	if mgr == nil {
		return false
	}
	mgr.mu.Lock()
	dirty := mgr.uiDirty
	recoveryNotice := mgr.recoveryNotice
	mgr.recoveryNotice = ""
	mgr.uiDirty = false
	mgr.mu.Unlock()
	if recoveryNotice != "" {
		notice(recoveryNotice)
		dirty = true
	}
	visible := sheet != nil && sheet == transferStatusSheetRef && transferStatusSheetManager == mgr
	tick := visible && !windowHidden && !windowMinimized && !transferStatusNextTick.IsZero() && !time.Now().Before(transferStatusNextTick)
	if !dirty && !tick {
		return false
	}
	if visible {
		if mgr.presentationSnapshot().State == TransferIdle {
			phoneTransferMenu()
		} else {
			openPhoneTransferStatusSheet(mgr)
		}
	}
	return true
}

func transferProtocol(mode TransferMode) string {
	switch mode {
	case ModePhoneTransferV1:
		return "V1"
	case ModePhoneTransferV2:
		return "V2"
	default:
		return "Tự động"
	}
}

func addTransferCounters(d *deskSheet, s TransferSnapshot) {
	if s.Mode == ModePCBackupUpload {
		return
	}
	line := fmt.Sprintf("%s · Đã nhận %s", transferProtocol(s.Mode), dataSize(s.ReceivedBytes))
	count := fmt.Sprintf("%d gói · Đã lưu %d tin", s.ReceivedChunks, s.ImportedMessages)
	if s.TotalChunks > 0 {
		count = fmt.Sprintf("%d/%d gói · Đã lưu %d tin", s.ReceivedChunks, s.TotalChunks, s.ImportedMessages)
	}
	if s.Mode == ModePhoneTransferV1 && s.ReceivedChunks == 0 && s.ReceivedBytes > 0 {
		if s.V1.Downloaded {
			count = fmt.Sprintf("Đã tải 1 gói · Đã lưu %d tin", s.ImportedMessages)
		} else {
			count = fmt.Sprintf("Chưa nhập xong gói dữ liệu · Đã lưu %d tin", s.ImportedMessages)
		}
	}
	if s.State == TransferCompleted && !s.incompleteHistory() {
		line = "100% · " + line
	} else if s.State == TransferReceiving && s.ChunkBytes > 0 {
		count = fmt.Sprintf("Đang nhận gói %d · Đã lưu %d tin", s.ReceivedChunks+1, s.ImportedMessages)
	} else if s.ReceivedBytes == 0 && s.ReceivedChunks == 0 && s.ImportedMessages == 0 {
		count = "Chưa nhận được gói dữ liệu nào"
		switch {
		case s.DownloadRetry > 0:
			count = "Đã có thông tin gói · Đang chờ tải lại"
		case s.FailureStep == "download_chunk · HTTP 404":
			count = "Đã có thông tin gói · Tải tệp không thành công"
		case s.LastControlEvent == "transfer_sync2/upload_batch" && s.ErrorCode == TransferErrPayloadInvalid:
			count = "Đã nhận upload_batch nhưng dữ liệu không hợp lệ"
		case s.LastControlEvent == "transfer_sync2/upload_batch" && s.LastControlCode != "":
			count = "Điện thoại báo lỗi gửi gói · mã " + s.LastControlCode
		case s.LastControlEvent == "transfer_sync2/upload_batch" || s.LastControlEvent == "syncmsgmb/syncmsg_info":
			count = "Đã có thông tin gói · Chưa tải được dữ liệu"
		case s.ErrorCode == TransferErrReceiveTimeout && s.Mode == ModePhoneTransferV2 && (s.BypassConfirmed || s.MobileStatus == MobileStatusBypassConfirmed):
			count = "Đã bỏ qua xác nhận · Chưa có gói dữ liệu"
		case s.ErrorCode == TransferErrReceiveTimeout && s.MobileConfirmed:
			count = "Đã xác nhận · PC chưa nhận được gói nào"
		}
	}
	// Keep the saved count in exactly one place in the sheet. The banner
	// uses the headline independently when the sheet is minimized.
	if s.ImportedMessages > 0 {
		saved := groupedCount(s.ImportedMessages)
		count = strings.Replace(count, fmt.Sprintf("Đã lưu %d tin", s.ImportedMessages), "Đã lưu "+saved+" tin", 1)
		if len(d.rows) > 0 && strings.Contains(d.rows[0].title+" "+d.rows[0].detail, saved+" tin") {
			count, _, _ = strings.Cut(count, " · Đã lưu ")
		}
	} else if s.ReceivedChunks > 0 && len(d.rows) > 0 && strings.HasPrefix(d.rows[0].title, "Đã nhận ") {
		count = "Đang xử lý dữ liệu đã nhận"
	}
	d.add("Backup_24_Line", line, count, nil)
	if s.Mode == ModePhoneTransferV2 && s.V2.partial() {
		if s.V2.UnmappedGroups > 0 {
			d.add("Info_24_Line", groupedCount(s.V2.UnmappedGroups)+" nhóm chưa đồng bộ", "Chưa tìm thấy nhóm tương ứng trong danh sách trên máy tính", nil)
		}
		if s.V2.UnmappedRows > 0 {
			d.add("Info_24_Line", groupedCount(s.V2.UnmappedRows)+" tin chưa ghép được vào nhóm", "Máy tính chưa xác định được nhóm tương ứng", nil)
		}
		if s.V2.Invalid > 0 {
			d.add("Info_24_Line", "Không đọc được "+groupedCount(s.V2.Invalid)+" tin", "Dữ liệu tin nhắn không hợp lệ", nil)
		}
	}
	if s.Mode == ModePhoneTransferV1 && s.V1.Scanned > 0 && (s.DeduplicatedMsgs > 0 || s.V1.Omitted > 0 || s.V1.Rejected > 0) {
		detail := "Đã có trên máy " + groupedCount(s.DeduplicatedMsgs) + " tin"
		if skipped := s.V1.Omitted + s.V1.Rejected; skipped > 0 {
			detail += " · Bỏ qua " + groupedCount(skipped) + " tin"
		}
		d.add("Info_24_Line", "Đã kiểm tra "+groupedCount(s.V1.Scanned)+" tin nhắn", detail, nil)
	}
	if s.State == TransferFailed && s.FailureStep != "" {
		d.add("Info_24_Line", "Bước xảy ra lỗi", s.FailureStep, nil)
	}
	if s.WaitStartedMS > 0 && s.WaitDeadlineMS > s.WaitStartedMS {
		window := s.WaitDeadlineMS - s.WaitStartedMS
		if s.State == TransferWaitingConfirm || s.State == TransferReceiving {
			elapsed := min(window, max(int64(0), time.Now().UnixMilli()-s.WaitStartedMS))
			left := (window - elapsed + 999) / 1000
			d.add("icon-outline-sync", fmt.Sprintf("Đã chờ %s · Còn %s", transferClock(elapsed/1000), transferClock(left)), transferWaitDetail(s), nil)
		} else if s.ErrorCode == TransferErrConfirmTimeout || s.ErrorCode == TransferErrReceiveTimeout {
			d.add("icon-outline-sync", "Đã chờ "+transferClock((window+999)/1000), transferWaitDetail(s), nil)
		}
	}
	if s.LastControlEvent != "" || isActiveTransferState(s.State) || s.ErrorCode == TransferErrConfirmTimeout || s.ErrorCode == TransferErrReceiveTimeout {
		title, detail := "Chưa có tín hiệu từ điện thoại", "Chưa nhận được phản hồi cho yêu cầu này"
		if s.ReceivedChunks > 0 || s.ReceivedBytes > 0 {
			if s.WaitDeadlineMS == 0 && s.LastControlEvent == "" {
				return
			}
			title, detail = "Đang chờ phản hồi tiếp theo", "Đã lưu dữ liệu của phần trước trên máy"
		}
		if s.LastControlEvent != "" {
			title, detail = "Tín hiệu cuối", s.LastControlEvent
			if s.LastControlAtMS > 0 {
				title += " · " + time.UnixMilli(s.LastControlAtMS).Format("15:04:05")
			}
			if s.LastControlCode != "" {
				detail += " · mã " + s.LastControlCode
			}
		}
		d.add("Info_24_Line", title, detail, nil)
	}
}

func transferClock(seconds int64) string {
	return fmt.Sprintf("%02d:%02d", seconds/60, seconds%60)
}

func transferWaitDetail(s TransferSnapshot) string {
	confirm := s.State == TransferWaitingConfirm || s.ErrorCode == TransferErrConfirmTimeout
	if s.Mode == ModePhoneTransferV2 {
		if confirm {
			return "WS 590 → transfer_status"
		}
		if s.ErrorCode == TransferErrReceiveTimeout && s.FailureStep == missingV2EndStep {
			return "Chưa nhận được tín hiệu kết thúc · upload_batch"
		}
		if s.ReceivedChunks > 0 {
			if s.ErrorCode == TransferErrReceiveTimeout {
				return "Chưa nhận được gói tiếp theo · upload_batch"
			}
			return "Đang chờ gói tiếp theo · upload_batch"
		}
		return "Chưa có transfer_sync2/upload_batch"
	}
	if confirm {
		return "pull_mobile_msg → user_confirm"
	}
	if s.CrossDBPending {
		return "get_crossdb → chưa có syncmsg_info"
	}
	return "Chưa có syncmsgmb/syncmsg_info"
}
