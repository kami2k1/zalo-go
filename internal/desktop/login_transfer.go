package desktop

import (
	"encoding/json"
	"strings"
	"time"
)

// A login hint belongs to one account/PC. Keep it in RAM only and never put
// the phone's short-lived authorization in a snapshot, log or checkpoint.
type loginTransferHint struct {
	ts  int64
	key string
	due time.Time
}

func (h loginTransferHint) valid(now time.Time) bool {
	age := now.Sub(time.UnixMilli(h.ts))
	return h.key != "" && h.ts > 0 && age >= -time.Minute && age <= 10*time.Minute
}

func parseLoginTransfer(raw json.RawMessage, imei string, ts int64, now time.Time) loginTransferHint {
	var d struct {
		IMEI string
		Key  string `json:"temp_key"`
		TS   json.RawMessage
	}
	if json.Unmarshal(decodeObject(raw), &d) != nil || d.IMEI == "" || d.IMEI != imei || strings.TrimSpace(d.Key) == "" || len(d.Key) > 8192 {
		return loginTransferHint{}
	}
	if ts == 0 {
		if t, ok := parseSyncFlexibleInt(d.TS); ok {
			ts = int64(t)
		}
	}
	h := loginTransferHint{ts: ts, key: d.Key, due: now.Add(200 * time.Millisecond)}
	if !h.valid(now) {
		return loginTransferHint{}
	}
	return h
}

func (m *PhoneTransferManager) acceptLoginTransfer(raw json.RawMessage, ts int64, now time.Time) {
	h := parseLoginTransfer(raw, m.imei, ts, now)
	if h.key == "" {
		return
	}
	m.mu.Lock()
	if h.ts > m.loginHint.ts && !m.workerActive && !m.uiStartPending && !isActiveTransferState(m.state) && m.historyViewLocked(m.state) != transferViewPending {
		m.loginHint = h
	}
	m.mu.Unlock()
	wakeUI()
}

func (m *PhoneTransferManager) loginTransferDeadline() time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.loginHint.due
}

// Run only on the SDL thread, after the control batch and account bootstrap.
// An empty pre-login archive is positive evidence of missing local history.
// With partial/unknown coverage, offer the transfer instead of assuming that
// loading the latest message proved the entire conversation was available.
func (n *network) presentLoginTransfer(now time.Time) bool {
	m := existingPhoneTransferForNetwork(n)
	if m == nil || n != online || n.closed.Load() {
		return false
	}
	m.mu.Lock()
	h := m.loginHint
	if h.key == "" || now.Before(h.due) {
		m.mu.Unlock()
		return false
	}
	if !h.valid(now) || m.workerActive || m.uiStartPending || isActiveTransferState(m.state) || m.historyViewLocked(m.state) == transferViewPending {
		m.loginHint = loginTransferHint{ts: h.ts}
		m.mu.Unlock()
		return false
	}
	if m.recoveryPending || screenLock.open() || n.directory.loading != nil || sheet != nil || modalTitle != "" || settingsModalOpen() || activeCall != nil || crop != nil {
		m.loginHint.due = now.Add(time.Second)
		m.mu.Unlock()
		return false
	}
	m.loginHint = loginTransferHint{ts: h.ts}
	m.mu.Unlock()
	if m.Snapshot().State == TransferIdle && m.needsRecovery() && n.wg != nil {
		m.mu.Lock()
		if m.loginHint.ts <= h.ts {
			h.due = now.Add(100 * time.Millisecond)
			m.loginHint = h
		}
		m.mu.Unlock()
		n.recoverPhoneTransfer(m)
		return true
	}
	if snap := m.Snapshot(); snap.CanRetryAck || snap.DisposePending || snap.ErrorCode == TransferErrRecoveryRead {
		openPhoneTransferStatusSheet(m)
		return true
	}
	start := func(mode TransferMode) {
		if online != n || n.closed.Load() {
			return
		}
		m.mu.Lock()
		if recent := m.loginHint; recent.ts > h.ts && recent.valid(time.Now()) {
			h = recent
			m.loginHint = loginTransferHint{ts: recent.ts}
		}
		m.mu.Unlock()
		if !h.valid(time.Now()) {
			openPhoneProtocolSheet(m, phoneSyncManual)
			notice("Yêu cầu đã hết hạn. Hãy đồng bộ lại.")
			return
		}
		source := phoneSyncAuto
		if mode != ModePhoneTransferAutomatic {
			source = phoneSyncFirstLogin
		}
		startPhoneTransferWithHint(m, mode, source, h)
	}
	if settingsUI.prefs.AutoSync && n.directory.startedEmpty && !n.directory.broken {
		start(ModePhoneTransferAutomatic)
		return true
	}
	d := newSheet("Đồng bộ từ điện thoại", nil)
	d.add("Backup_24_Line", "Đồng bộ ngay", "Điện thoại đã yêu cầu chuyển lịch sử. Tự chọn phiên bản phù hợp.", func() { start(ModePhoneTransferAutomatic) })
	addPhoneProtocolButtons(d, start)
	d.add("Close_24_Line", "Để sau", "Bạn có thể đồng bộ lại trong Cài đặt", dismissSheet)
	return true
}

func openPhoneProtocolSheet(m *PhoneTransferManager, source phoneSyncSource) {
	if m == nil {
		return
	}
	snap := m.presentationSnapshot()
	if snap.historyView != 0 || isActiveTransferState(snap.State) || snap.RecoveryPending || snap.DisposePending || snap.CanRetryAck || snap.ErrorCode == TransferErrRecoveryRead {
		openPhoneTransferStatusSheet(m)
		return
	}
	if m.needsRecovery() && online != nil && online.wg != nil && existingPhoneTransferForNetwork(online) == m {
		online.recoverPhoneTransfer(m)
		if m.Snapshot().RecoveryPending {
			openPhoneTransferStatusSheet(m)
			return
		}
	}
	d := newSheet("Đồng bộ tin nhắn", nil)
	d.add("icon-outline-sync", "Tự động", "Chọn phiên bản theo cấu hình của tài khoản", func() { startBackgroundPhoneTransferFrom(m, ModePhoneTransferAutomatic, source) })
	addVersionChoices(d, m, source)
}

func addVersionChoices(d *deskSheet, m *PhoneTransferManager, source phoneSyncSource) {
	addPhoneProtocolButtons(d, func(mode TransferMode) { startBackgroundPhoneTransferFrom(m, mode, source) })
	m.addSavedPhoneResult(d, source)
}

func addPhoneProtocolButtons(d *deskSheet, start func(TransferMode)) {
	for _, opt := range []struct {
		mode        TransferMode
		label, desc string
	}{
		{ModePhoneTransferV2, "Đồng bộ V2", "Nhận lịch sử theo từng cuộc trò chuyện"},
		{ModePhoneTransferV1, "Đồng bộ V1", "Nhận gói tin nhắn từ điện thoại"},
	} {
		d.add("icon-outline-sync", opt.label, opt.desc, func() { start(opt.mode) })
	}
}
