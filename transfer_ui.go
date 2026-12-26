package main

import (
	"fmt"
	"strings"
)

func transferBarPercent(s TransferSnapshot) int {
	if s.State == TransferReceiving && s.ChunkBytes > 0 {
		if s.ChunkSize < s.ChunkBytes {
			return 0
		}
		return int(s.ChunkBytes * 100 / s.ChunkSize)
	}
	return s.ProgressPercent
}

// transferActivityText displays only the phase/counters that the worker has
// actually emitted. Unknown totals never become a manufactured percentage.
func transferActivityText(s TransferSnapshot, mobileIdle bool) (title, detail, tone string) {
	tone = "syncing"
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
	case TransferWaitingConfirm:
		tone = "waiting"
		detail = "Mở Zalo trên điện thoại và xác nhận yêu cầu đồng bộ"
	case TransferReceiving:
		if s.ReceivedChunks == 0 && s.ImportedMessages == 0 {
			detail = "Đang chờ điện thoại gửi dữ liệu. Hãy giữ Zalo mở trên điện thoại"
		}
	case TransferVerifying:
		detail = "Đang kiểm tra gói dữ liệu đã nhận"
	case TransferDecrypting:
		detail = "Đang xử lý gói dữ liệu đã nhận"
	case TransferImporting:
		detail = "Đang lưu tin nhắn vào lịch sử trên máy"
	case TransferAcking:
		detail = "Đã lưu dữ liệu. Đang xác nhận hoàn tất với điện thoại"
	case TransferUploading:
		detail = "Bản sao lưu tiếp tục chạy khi thu gọn cửa sổ"
	case TransferCancelling:
		detail = "Đang dừng quá trình hiện tại"
	}
	var counts []string
	if s.Mode == ModePCBackupUpload {
		if s.TotalChunks > 0 {
			counts = append(counts, fmt.Sprintf("Đã gửi %d/%d gói dữ liệu", s.UploadedChunks, s.TotalChunks))
		} else if s.UploadedChunks > 0 {
			counts = append(counts, fmt.Sprintf("Đã gửi %d gói dữ liệu", s.UploadedChunks))
		}
	} else {
		if s.TotalChunks > 0 {
			counts = append(counts, fmt.Sprintf("Đã nhận %d/%d gói dữ liệu", s.ReceivedChunks, s.TotalChunks))
		} else if s.ReceivedChunks > 0 {
			counts = append(counts, fmt.Sprintf("Đã nhận %d gói dữ liệu", s.ReceivedChunks))
		}
		if s.ImportedMessages > 0 {
			counts = append(counts, fmt.Sprintf("Đã cập nhật %d tin nhắn", s.ImportedMessages))
		}
	}
	if len(counts) > 0 {
		detail = strings.Join(counts, " · ")
	}
	if s.ProgressPercent > 0 {
		title = fmt.Sprintf("%s %d%%", strings.TrimSuffix(strings.TrimSuffix(title, "..."), "…"), s.ProgressPercent)
	} else if s.Mode != ModePCBackupUpload && (s.State == TransferReceiving || s.State == TransferImporting) {
		if s.ImportedMessages > 0 {
			title = fmt.Sprintf("Đã cập nhật %d tin nhắn", s.ImportedMessages)
		} else if s.ReceivedChunks > 0 {
			title = fmt.Sprintf("Đã nhận %d gói dữ liệu", s.ReceivedChunks)
		}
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
	mgr.uiDirty = false
	mgr.mu.Unlock()
	if !dirty {
		return false
	}
	if sheet != nil && sheet == transferStatusSheetRef && transferStatusSheetManager == mgr {
		openPhoneTransferStatusSheet(mgr)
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
	if s.State == TransferCompleted {
		line = "100% · " + line
	} else if s.State == TransferReceiving && s.ChunkBytes > 0 {
		count = fmt.Sprintf("Đang nhận gói %d · Đã lưu %d tin", s.ReceivedChunks+1, s.ImportedMessages)
	} else if s.ReceivedBytes == 0 && s.ReceivedChunks == 0 && s.ImportedMessages == 0 {
		count = "Chưa nhận được gói dữ liệu nào"
		if isActiveTransferState(s.State) && (s.MobileStatus == MobileStatusConfirmed || s.MobileStatus == MobileStatusBypassConfirmed) {
			count = "Điện thoại đã xác nhận · Đang chờ dữ liệu"
		} else if s.ErrorCode == TransferErrReceiveTimeout && (s.MobileStatus == MobileStatusConfirmed || s.MobileStatus == MobileStatusBypassConfirmed) {
			count = "Điện thoại đã xác nhận nhưng chưa gửi gói nào"
		}
	}
	d.add("Backup_24_Line", line, count, nil)
}
