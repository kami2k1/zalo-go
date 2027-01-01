package desktop

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strconv"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
)

// Keep only a bounded, in-memory identity for a remote notice. The session,
// account, scopes, batch kind and final boundary are all part of equality.
// Inline payloads still go through the normal content comparison.
type v2NoticeID [sha256.Size]byte

func v2NoticeIdentity(d TransferChunkDescriptor) (v2NoticeID, bool) {
	if d.URL == "" || len(d.InlineCipher) != 0 || d.ChunkIndex < 0 || d.ChunkIndex >= MaxTransferChunks {
		return v2NoticeID{}, false
	}
	raw, err := json.Marshal(d)
	if err != nil {
		return v2NoticeID{}, false
	}
	return sha256.Sum256(raw), true
}

// Queued notices may coalesce pushes, but cannot prove the bytes arrived.
// Only a staged or committed descriptor can suppress a second download.
func (m *PhoneTransferManager) rememberV2NoticeLocked(id v2NoticeID, downloaded bool) {
	if m.v2Notices == nil {
		m.v2Notices = make(map[v2NoticeID]bool)
	}
	if _, known := m.v2Notices[id]; known || len(m.v2Notices) < MaxTransferChunks {
		m.v2Notices[id] = downloaded
	}
}

func (m *PhoneTransferManager) markV2DownloadedLocked(d TransferChunkDescriptor) {
	if id, ok := v2NoticeIdentity(d); ok {
		m.rememberV2NoticeLocked(id, true)
	}
}

type v2ControlTarget struct {
	SyncID     string          `json:"syncId"`
	FromDevice json.RawMessage `json:"fromDevice"`
	BatchType  json.RawMessage `json:"batchType"`
}

// PC routes mobile decisions by syncId. With a second WS 590 outstanding,
// an unbound cancel or confirmation must not inherit that new request's ID.
// Older external adapters can still provide entirely untyped local controls.
func (m *PhoneTransferManager) matchesV2TargetLocked(target v2ControlTarget) bool {
	if target.SyncID == "" {
		_, native := m.api.(*zaloTransferAPI)
		if native || len(target.FromDevice) != 0 || len(target.BatchType) != 0 {
			return false
		}
		target.SyncID = m.sessionID
	}
	return m.matchesV2ControlLocked(target.SyncID)
}

// Correlate before reporting a bad descriptor. A late or malformed control
// from another session must never terminate the current transfer.
func (m *PhoneTransferManager) handleV2Batch(data json.RawMessage) {
	var control v2ControlTarget
	phoneDiagnosticEvent("batch_received", "")
	if json.Unmarshal(data, &control) != nil {
		phoneDiagnosticEvent("batch_invalid_envelope", "")
		return
	}
	if !isSyncFromMobileDevice(control.FromDevice) {
		phoneDiagnosticEvent("batch_other_device", "")
		return
	}
	var meta struct {
		UID          model.ID `json:"uid"`
		FileName     string   `json:"file_name"`
		Checksum     string   `json:"checksum"`
		ChecksumCode string   `json:"checksum_code"`
		PublicKey    string   `json:"public_key"`
		EncryptedKey string   `json:"encrypted_key"`
	}
	b, err := (event.SyncState{Data: data}).DecodeUploadBatch()
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.matchesV2TargetLocked(control) {
		if control.SyncID == "" {
			phoneDiagnosticEvent("batch_no_session", "")
		} else {
			phoneDiagnosticEvent("batch_wrong_session", "")
		}
		return
	}
	invalid := func(reason string) {
		if control.SyncID == "" {
			return
		}
		m.recordControlLocked("transfer_sync2", "upload_batch", "")
		m.traceLocked("upload_batch · "+reason, "")
		m.sendBatchErrorLocked(&TransferError{Code: TransferErrPayloadInvalid, Message: "upload_batch: " + reason})
	}
	if err != nil || json.Unmarshal(data, &meta) != nil {
		invalid("invalid_fields")
		return
	}
	code := b.Err
	if code == 0 {
		code = b.ErrorCode
	}
	if code != 0 {
		m.recordControlLocked("transfer_sync2", "upload_batch", strconv.Itoa(code))
		m.sendBatchErrorLocked(&TransferError{Code: TransferErrNetwork, Message: fmt.Sprintf("mobile batch error %d", code)})
		return
	}
	url := firstTransferNonEmpty(b.MsgURL, b.URL)
	if url == "" {
		invalid("missing_url")
		return
	}
	if b.TotalChunks > 0 && (b.Idx >= b.TotalChunks || (b.IsLast && b.Idx != b.TotalChunks-1)) {
		invalid("inconsistent_index")
		return
	}
	batchType := parseSyncFlexibleString(control.BatchType)
	switch parseSyncV2BatchType(batchType) {
	case zalo.SyncV2BatchMetadataEmbedded:
		// shared-worker.onReceiveMetaBatch assigns the metadata partition
		// locally, even if the wire scope names a normal conversation.
		for i := range b.Scopes {
			b.Scopes[i].Partition = "metadata_" + control.SyncID
		}
	case 0:
		if len(control.BatchType) != 0 {
			invalid("invalid_batch_type")
			return
		}
	}
	queued := m.pushChunkLocked(TransferChunkDescriptor{
		SessionID: m.sessionID, ChunkIndex: b.Idx, TotalChunks: b.TotalChunks, IsLast: b.IsLast,
		AccountID: meta.UID, PublicKey: meta.PublicKey, FileName: meta.FileName, URL: url,
		BatchType: batchType, Scopes: b.Scopes,
		Checksum: firstTransferNonEmpty(meta.Checksum, meta.ChecksumCode), EncryptedKey: meta.EncryptedKey,
	})
	if queued {
		m.recordControlLocked("transfer_sync2", "upload_batch", "")
		m.setMobileIdleLocked(false)
		if m.state == TransferWaitingConfirm || m.state == TransferRequesting {
			m.mobileStatus = MobileStatusConfirmed
			m.sendConfirmationLocked(MobileStatusConfirmed)
		}
	}
}
