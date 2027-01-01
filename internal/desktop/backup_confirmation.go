package desktop

import (
	"fmt"
	"time"

	"github.com/kami2k1/zalo-api"
)

func currentPhonePolicy() zalo.PhoneSyncConfig {
	var c *zalo.Client
	if online != nil {
		c = online.c
	}
	return c.PhoneSyncConfig()
}

func canShowSyncSettings(c zalo.PhoneSyncConfig) bool {
	return !c.LegacyEnabledSet && !c.V2EnabledSet ||
		c.LegacyEnabled && !c.LegacyOffFeature || c.V2Enabled && c.V2SettingEnabled
}

func showBackupConfirmation(m *PhoneTransferManager) {
	n := online
	cfg := currentPhonePolicy()
	if n == nil || m == nil || !cfg.BackupEnabled || existingPhoneTransferForNetwork(n) != m {
		return
	}
	if m.needsRecovery() && n.wg != nil && m.presentationSnapshot().historyView == 0 {
		n.recoverPhoneTransfer(m)
	}
	snap := m.presentationSnapshot()
	if isActiveTransferState(snap.State) || snap.CanRetryAck || snap.DisposePending || snap.RecoveryPending || snap.ErrorCode == TransferErrRecoveryRead {
		openPhoneTransferStatusSheet(m)
		return
	}
	d := newSheet("Sao lưu tin nhắn", nil)
	d.add("CloudUpload_24_Line", "Sao lưu tin nhắn văn bản Zalo PC", "Điện thoại sẽ có đủ tin nhắn văn bản như Zalo PC", nil)
	days := cfg.BackupTTLMS / (24 * time.Hour).Milliseconds()
	ttl := fmt.Sprintf("Bản sao lưu tồn tại trong %d ngày kể từ ngày tạo.", days)
	if days == 0 {
		ttl = "Bản sao lưu tồn tại dưới một ngày kể từ ngày tạo."
	}
	d.add("TimeSync_24_Line", ttl, "Khôi phục trên điện thoại trước khi hết hạn.", nil)
	d.ok, d.cancelLabel = "Bắt đầu sao lưu", "Để sau"
	d.accept = func(string) {
		if sheet != d || n != online || n.closed.Load() || existingPhoneTransferForNetwork(n) != m {
			return
		}
		if !currentPhonePolicy().BackupEnabled {
			dismissSheet()
			return
		}
		startBackgroundPCBackupUpload(m)
	}
}
