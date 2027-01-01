package desktop

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"

	"zalo-go/internal/inbox"
	"zalo-go/internal/storage"
	"zalo-go/internal/syncwire"
)

// StorageDomain separates the five distinct storage and transfer surfaces
// required by REPAIR-PLAN G5 (F-084, F-085) so server cloud history, Cloud of
// Me, local encrypted archive, ephemeral phone transfers, and PC backup
// packages are never conflated in code or UI.
type StorageDomain string

const (
	DomainServerCloudHistory    StorageDomain = "server_cloud_history"
	DomainCloudOfMe             StorageDomain = "cloud_of_me"
	DomainLocalEncryptedArchive StorageDomain = "local_encrypted_archive"
	DomainPhoneTransferPackage  StorageDomain = "phone_transfer_package"
	DomainPCBackupPackage       StorageDomain = "pc_backup_package"
)

// StorageDomainInfo describes a storage/sync domain for inspection and UI.
type StorageDomainInfo struct {
	Domain      StorageDomain `json:"domain"`
	Title       string        `json:"title"`
	Description string        `json:"description"`
	AccountID   model.ID      `json:"accountId,omitempty"`
	TargetID    model.ID      `json:"targetId,omitempty"`
	LocalPath   string        `json:"localPath,omitempty"`
	Ephemeral   bool          `json:"ephemeral"`
	Available   bool          `json:"available"`
	APIs        []string      `json:"apis,omitempty"`
}

// DescribeStorageDomains builds a clear boundary summary for the active account.
// Cloud of Me resolves strictly via sendToMeID (from Client.SendToMeID, never hardcoded).
func DescribeStorageDomains(selfID, sendToMeID model.ID, a *archive) []StorageDomainInfo {
	localPath := ""
	archiveReady := false
	if a != nil {
		localPath = a.dir
		archiveReady = a.owner == "" || a.owner == selfID
	}
	return []StorageDomainInfo{
		{
			Domain:      DomainServerCloudHistory,
			Title:       "Lịch sử đám mây trên máy chủ",
			Description: "Lịch sử hội thoại kéo theo trang từ CloudService; không phải gói sao lưu hay chuyển dữ liệu điện thoại.",
			AccountID:   selfID,
			Available:   !selfID.IsEmpty(),
			APIs:        []string{"CloudService.GetRecentV2", "CloudService.GetOldV2", "CloudService.RangeGetV2", "CloudService.GetPath", "CloudService.MultiGet"},
		},
		{
			Domain:      DomainCloudOfMe,
			Title:       cloudOfMeTitle,
			Description: "Hội thoại cá nhân của chính tài khoản, xác định qua Client.SendToMeID.",
			AccountID:   selfID,
			TargetID:    sendToMeID,
			Available:   !sendToMeID.IsEmpty(),
			APIs:        []string{"Client.SendToMeID"},
		},
		{
			Domain:      DomainLocalEncryptedArchive,
			Title:       "Kho lịch sử mã hóa trên máy",
			Description: "SQLite mã hóa AES-GCM gắn chặt từng tài khoản, lưu tin nhắn, tombstone thu hồi và checkpoint.",
			AccountID:   selfID,
			LocalPath:   localPath,
			Available:   archiveReady,
		},
		{
			Domain:      DomainPhoneTransferPackage,
			Title:       "Gói chuyển dữ liệu từ điện thoại",
			Description: "Bản chụp tạm mã hóa truyền từ điện thoại sang PC; chỉ nhập vào kho máy sau khi xác thực tài khoản, checksum và giải mã.",
			AccountID:   selfID,
			LocalPath:   transferStagingRoot(localPath),
			Ephemeral:   true,
			Available:   archiveReady,
			APIs:        []string{"CloudService.GetBackupMsgInfo", "CloudService.RequestTransferSyncV2", "CloudService.PullMobileMsg", "CloudService.GetCrossDB", "CloudService.CancelPullMobileMsg", "CloudService.DeleteMobileSnapshot", "AuthService.ConfirmSyncMsg", "Dispatcher.OnSyncState"},
		},
		{
			Domain:      DomainPCBackupPackage,
			Title:       "Gói sao lưu / khôi phục PC",
			Description: "Gói sao lưu PC tải xuống hoặc tải lên sang điện thoại, kiểm định SHA-256 và gắn đúng tài khoản trước khi khôi phục.",
			AccountID:   selfID,
			LocalPath:   transferStagingRoot(localPath),
			Ephemeral:   true,
			Available:   archiveReady,
			APIs:        []string{"CloudService.GetBackupMsgInfo", "CloudService.DownloadPC", "CloudService.UploadBackupPC2Mobile", "CloudService.SyncMediaAction"},
		},
	}
}

func transferStagingRoot(archiveDir string) string {
	if strings.TrimSpace(archiveDir) == "" {
		return ""
	}
	return filepath.Join(archiveDir, "transfer-staging")
}

// TransferCoreGap records a remaining interoperability or verification gap.
type TransferCoreGap struct {
	ID               string `json:"id"`
	Area             string `json:"area"`
	UpstreamEvidence string `json:"upstreamEvidence"`
	CoreLocation     string `json:"coreLocation"`
	Summary          string `json:"summary"`
	ExpectedContract string `json:"expectedContract"`
}

// TransferCoreGaps lists only open items. The core now dispatches transfer
// controls, correlates WS replies, uses multipart param/file_data and supports
// the nretry header through GetBackupMsgInfoRetry.
func TransferCoreGaps() []TransferCoreGap {
	return []TransferCoreGap{
		{
			ID:               "CORE-GAP-TRANSFER-04",
			Area:             "DownloadPC request verification",
			UpstreamEvidence: "compact-app-pc.pretty.js:130928 (/api/cm/pc/dl cmd 12509)",
			CoreLocation:     "../zalo-api/service_cloud.go (DownloadPC)",
			Summary:          "The renderer registers /api/cm/pc/dl but no active 26.10.20 caller was identified.",
			ExpectedContract: "Verify the request fields of the PC backup download path against a real restore.",
		},
		{
			ID:               "CORE-GAP-TRANSFER-05",
			Area:             "Legacy V1 $zdb / ZDB4 native binary container format",
			UpstreamEvidence: "shared-worker.f32c58b63b6f4273a8a4.js@103226 (decompressAndDecryptDb / decompressAndDecryptDb_V2 / parseBinNet); native/nativelibs/db-cross-v4/prebuilt/window/electron_x86/db-cross-v4-native.node",
			CoreLocation:     "../zalo-api (Sync V2 runs in pure Go via embedded libzproto_wasm_bg.wasm + Zstd + Protobuf; only legacy V1 $zdb/ZDB4 is native-only)",
			Summary:          "Sync V2 uses embedded upstream libzproto_wasm_bg.wasm via pure-Go wazero + Zstd + Protobuf Sync2.{Conversation,Message}.SyncChunk (CGO_ENABLED=0). Only legacy V1 $zdb/ZDB4 archives and BinNet blobs require the closed-source 32-bit x86 Windows C++ addon db-cross-v4-native.node (libzproto_backup_wasm_bg.wasm is exclusively for CMD 631 PC-to-Mobile Backup, not V1).",
			ExpectedContract: "Prefer Sync V2 for all live Mobile-to-PC transfers; legacy V1 supports plain SQLite ChatContent and reports a structured error for opaque native-only $zdb/ZDB4 containers.",
		},
	}
}

// WebSocket command constants matching upstream compact-app-pc.pretty.js:377697-377698.
const (
	WSCmdSyncRequest             uint16 = 590
	WSCmdSyncAckDeleteSession    uint16 = 591
	WSCmdSyncRequestMobileWakeUp uint16 = 592

	WSCmdBackupInit          uint16 = 630
	WSCmdBackupCreateSession uint16 = 631
	WSCmdBackupGetMetadata   uint16 = 632
	WSCmdBackupSignalRestore uint16 = 633
	WSCmdBackupGetConfigs    uint16 = 634
)

// Upstream Transfer Sync V2 mobile status codes (Xle.b in default-login bundle).
const (
	MobileStatusActive                 = 1
	MobileStatusIdle                   = 2
	MobileStatusWaitingConfirm         = 3
	MobileStatusConfirmed              = 4
	MobileStatusBypassConfirmed        = 5
	MobileStatusUserReject             = 6
	MobileStatusUserCancel             = 7
	MobileStatusMasterDeviceBusy       = 8
	MobileStatusMasterDeviceLowStorage = 9
	MobileStatusMasterDeviceLogout     = 10
)

// Upstream Transfer Sync V2 dispose/ACK reason codes (Xle.a / o in default-login bundle).
const (
	SyncDisposeUserCancel  = 0
	SyncDisposeSyncSuccess = 1
	SyncDisposeError       = 2
	SyncDisposeOutDated    = 3
)

// Safety bounds for transfer chunks and backup packages.
const (
	MaxTransferChunkBytes       = 16 << 20  // 16 MiB per chunk
	MaxTransferPackageBytes     = 256 << 20 // 256 MiB total package
	MaxTransferChunks           = 2048
	MaxTransferMessagesPerChunk = 10000
	DefaultBackupUploadChunkLen = 2 << 20 // 2 MiB default PC2Mobile upload chunk
	transferStatePrefKey        = "phone-transfer/v1"
	transferSync2IKPrefKey      = "phone-transfer/sync2-ik/v1"
	backupUploadPrefKey         = "pc-backup-upload/v1"
	syncV2MaxPartitionsPerReq   = 30
	syncV2MaxSafeTS             = int64(9007199254740991)
)

// TransferMode identifies which transfer or backup protocol flow is running.
type TransferMode string

const (
	ModePhoneTransferV2 TransferMode = "phone_transfer_v2"
	ModePhoneTransferV1 TransferMode = "phone_transfer_v1"
	ModePCBackupRestore TransferMode = "pc_backup_restore"
	ModePCBackupUpload  TransferMode = "pc_backup_upload"
)

// TransferState represents the explicit lifecycle state of a transfer/backup flow.
type TransferState string

const (
	TransferIdle           TransferState = "idle"
	TransferInspecting     TransferState = "inspecting"
	TransferNoBackup       TransferState = "no_backup"
	TransferRequesting     TransferState = "requesting"
	TransferWaitingConfirm TransferState = "waiting_confirm"
	TransferReceiving      TransferState = "receiving"
	TransferVerifying      TransferState = "verifying"
	TransferDecrypting     TransferState = "decrypting"
	TransferImporting      TransferState = "importing"
	TransferAcking         TransferState = "acking"
	TransferAckPending     TransferState = "ack_pending"
	TransferUploading      TransferState = "uploading"
	TransferCompleted      TransferState = "completed"
	TransferCancelling     TransferState = "cancelling"
	TransferCancelled      TransferState = "cancelled"
	TransferFailed         TransferState = "failed"
)

// TransferErrorCode classifies terminal or recoverable transfer errors cleanly.
type TransferErrorCode string

const (
	TransferErrNone                  TransferErrorCode = ""
	TransferErrPipelineIncomplete    TransferErrorCode = "pipeline_incomplete"
	TransferErrAlreadyRunning        TransferErrorCode = "already_running"
	TransferErrAccountMismatch       TransferErrorCode = "account_mismatch"
	TransferErrPublicKeyMismatch     TransferErrorCode = "public_key_mismatch"
	TransferErrChecksumMismatch      TransferErrorCode = "checksum_mismatch"
	TransferErrChunkConflict         TransferErrorCode = "chunk_conflict"
	TransferErrDecryptFailed         TransferErrorCode = "decrypt_failed"
	TransferErrPayloadInvalid        TransferErrorCode = "payload_invalid"
	TransferErrImportRollback        TransferErrorCode = "import_rollback"
	TransferErrAckFailed             TransferErrorCode = "ack_failed"
	TransferErrMobileRejected        TransferErrorCode = "mobile_rejected"
	TransferErrMobileBusy            TransferErrorCode = "mobile_busy"
	TransferErrMobileLowStorage      TransferErrorCode = "mobile_low_storage"
	TransferErrPCLowStorage          TransferErrorCode = "pc_low_storage"
	TransferErrMobileLogout          TransferErrorCode = "mobile_logout"
	TransferErrNetwork               TransferErrorCode = "network_error"
	TransferErrServerRejected        TransferErrorCode = "server_rejected"
	TransferErrSessionClose          TransferErrorCode = "session_close_failed"
	TransferErrPartial               TransferErrorCode = "partial_transfer"
	TransferErrConfirmTimeout        TransferErrorCode = "confirm_timeout"
	TransferErrReceiveTimeout        TransferErrorCode = "receive_timeout"
	TransferErrV1Format              TransferErrorCode = "v1_format_unsupported"
	TransferErrCancelled             TransferErrorCode = "cancelled"
	TransferErrSizeLimit             TransferErrorCode = "size_limit_exceeded"
	TransferErrFeatureDisabled       TransferErrorCode = "feature_disabled"
	TransferErrSyncConfigUnavailable TransferErrorCode = "sync_config_unavailable"
	TransferErrInterrupted           TransferErrorCode = "interrupted_after_crash"
	TransferErrRecoveryRead          TransferErrorCode = "recovery_read_failed"
	TransferErrCheckpoint            TransferErrorCode = "checkpoint_write_failed"
	TransferErrResultNotSaved        TransferErrorCode = "result_write_failed"
)

// Sentinel errors for callers and tests.
var (
	ErrTransferPipelineIncomplete = errors.New("phone transfer: pipeline incomplete (receive/verify/decrypt/import/ack/cancel required before trigger)")
	ErrTransferAlreadyRunning     = errors.New("phone transfer: another transfer or backup session is already active")
	ErrTransferAccountMismatch    = errors.New("phone transfer: account binding mismatch")
	ErrTransferPublicKeyMismatch  = errors.New("phone transfer: session public key mismatch")
	ErrTransferChecksumMismatch   = errors.New("phone transfer: checksum verification failed")
	ErrTransferChunkConflict      = errors.New("phone transfer: conflicting duplicate chunk payload")
	ErrTransferDecryptFailed      = errors.New("phone transfer: payload decryption failed")
	ErrTransferImportRollback     = errors.New("phone transfer: import failed and transaction rolled back")
	ErrTransferAckFailed          = errors.New("phone transfer: local import committed but server ACK failed")
	ErrTransferCancelled          = errors.New("phone transfer: cancelled")
	ErrTransferSizeLimit          = errors.New("phone transfer: payload exceeds safety size limit")
	ErrTransferNoBackup           = errors.New("phone transfer: no remote backup available")
)

// TransferError carries both a machine-readable code and wrapped underlying error.
type TransferError struct {
	Code    TransferErrorCode
	Message string
	Err     error
}

func (e *TransferError) Error() string {
	if e == nil {
		return ""
	}
	if e.Err != nil {
		return fmt.Sprintf("%s (%s): %v", e.Message, e.Code, e.Err)
	}
	return fmt.Sprintf("%s (%s)", e.Message, e.Code)
}

func (e *TransferError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// BackupMsgInfo is the parsed response from CloudService.GetBackupMsgInfo (CORE-0147).
type BackupMsgInfo struct {
	Available      bool            `json:"available"`
	AccountID      model.ID        `json:"uid,omitempty"`
	RawUID         model.ID        `json:"rawUid,omitempty"`
	BackupID       string          `json:"bkid,omitempty"`
	SyncSession    string          `json:"syncSession,omitempty"`
	FileName       string          `json:"fileName,omitempty"`
	URL            string          `json:"url,omitempty"`
	Checksum       string          `json:"checksum,omitempty"`
	SizeBytes      int64           `json:"sizeBytes,omitempty"`
	MessageCount   int             `json:"messageCount,omitempty"`
	ThreadCount    int             `json:"threadCount,omitempty"`
	Format         int             `json:"format,omitempty"`
	EncryptedKey   string          `json:"encryptedKey,omitempty"`
	UpdatedAtMS    int64           `json:"updatedAtMs,omitempty"`
	ExpiredAtMS    int64           `json:"expiredAtMs,omitempty"`
	PCDeviceName   string          `json:"pcDeviceName,omitempty"`
	SupportsSyncV2 bool            `json:"supportsSyncV2,omitempty"`
	Raw            json.RawMessage `json:"raw,omitempty"`
}

// TransferChunkDescriptor describes a single encrypted chunk or archive download.
type TransferChunkDescriptor struct {
	SessionID       string              `json:"syncId"`
	ChunkIndex      int                 `json:"idx"`
	TotalChunks     int                 `json:"totalChunks"`
	IsLast          bool                `json:"isLast"`
	AccountID       model.ID            `json:"uid"`
	RawUID          model.ID            `json:"rawUid,omitempty"`
	PublicKey       string              `json:"publicKey,omitempty"`
	FileName        string              `json:"fileName,omitempty"`
	URL             string              `json:"url,omitempty"`
	BatchType       string              `json:"batchType,omitempty"`
	Scopes          []event.SyncV2Scope `json:"scopes,omitempty"`
	DBFormat        int                 `json:"dbFormat,omitempty"`
	DBInfoValid     bool                `json:"-"`
	backupCounts    v1DeclaredCounts
	DBMsgThreads    int    `json:"dbMsgThreads,omitempty"`
	DBMsgTotal      int    `json:"dbMsgTotal,omitempty"`
	Checksum        string `json:"checksum"`     // SHA-256 hex (64 chars) or legacy MD5 hex (32 chars)
	EncryptedKey    string `json:"encryptedKey"` // RSA-wrapped symmetric key (optional if session key already unwrapped)
	FromSeq         int64  `json:"fromSeq,omitempty"`
	ToSeq           int64  `json:"toSeq,omitempty"`
	InlineCipher    []byte `json:"inlineCipher,omitempty"` // optional inline encrypted payload when already fetched
	FromSyncMsgInfo bool   `json:"-"`
}

// TransferMessageEntry represents a single message inside a decrypted transfer/backup package.
type TransferMessageEntry struct {
	skippedV1    bool          // per-row reader rejection, never serialized or imported
	v2PreviousID string        // previous local key for Sync2 rows without a positive global ID
	v2Canonical  bool          // Sync2 row with a real server ID, never persisted on the wire
	ThreadID     model.ID      `json:"threadId"`
	Message      inbox.Message `json:"message"`
	IsE2EE       bool          `json:"isE2ee,omitempty"`
	TTL          int64         `json:"ttl,omitempty"`
}

// TransferPackagePayload is the decrypted JSON payload for one chunk or backup archive.
type TransferPackagePayload struct {
	Version      int                    `json:"version"`
	Domain       StorageDomain          `json:"domain"`
	AccountID    model.ID               `json:"accountId"`
	SessionID    string                 `json:"sessionId"`
	ChunkIndex   int                    `json:"chunkIndex"`
	TotalChunks  int                    `json:"totalChunks"`
	CreatedAtMS  int64                  `json:"createdAtMs"`
	MaxSeq       int64                  `json:"maxSeq,omitempty"`
	MinSeq       int64                  `json:"minSeq,omitempty"`
	MessageCount int                    `json:"messageCount,omitempty"`
	ThreadCount  int                    `json:"threadCount,omitempty"`
	Messages     []TransferMessageEntry `json:"messages"`
}

// TransferImportReport records the outcome of importing a decrypted chunk/package.
type TransferImportReport struct {
	Imported       int
	Deduplicated   int
	RecallsApplied int
	SkippedE2EE    int
	SkippedTTL     int
	SkippedInvalid int
	SkippedDeleted int
	ThreadsTouched int
}

// TransferCheckpoint is durably persisted in the account's encrypted preferences
// atomically alongside imported messages, enabling safe crash/error recovery.
type TransferCheckpoint struct {
	V2                transferV2Progress    `json:"v2,omitzero"`
	V1                transferV1Progress    `json:"v1,omitempty,omitzero"`
	PhoneResults      [2]*phoneResultRecord `json:"phoneResults,omitempty"`
	recoveryAttempted bool                  // transient, suppress repeat notices for a previously closed session
	DocumentTarget    model.ID              `json:"documentTarget,omitempty"` // separate account-local history read after the phone ACK
	ReceivedBytes     int64
	PriorChunks       int
	LastSignal        string
	LastSignalCode    string
	LastSignalMS      int64
	WaitStartedMS     int64 `json:"waitStartedMs,omitempty"`
	WaitDeadlineMS    int64 `json:"waitDeadlineMs,omitempty"`
	RequestErrorCode  int   `json:"requestErrorCode,omitempty"`
	RequestStartedMS  int64 `json:"requestStartedMs,omitempty"`
	Confirmed         bool
	BypassConfirmed   bool
	DisposePending    bool

	SessionID         string            `json:"sessionId"`
	Mode              TransferMode      `json:"mode"`
	AccountID         model.ID          `json:"accountId"`
	PublicKey         string            `json:"publicKey,omitempty"`
	State             TransferState     `json:"state"`
	TotalChunks       int               `json:"totalChunks"`
	ReceivedChunks    map[int]string    `json:"receivedChunks,omitempty"` // chunkIndex -> verified checksum
	ImportedMessages  int               `json:"importedMessages"`
	DeduplicatedMsgs  int               `json:"deduplicatedMsgs"`
	RecallsApplied    int               `json:"recallsApplied"`
	MaxSeq            int64             `json:"maxSeq,omitempty"`
	MinSeq            int64             `json:"minSeq,omitempty"`
	ImportedCommitted bool              `json:"importedCommitted"`
	AckSent           bool              `json:"ackSent"`
	UpdatedAtMS       int64             `json:"updatedAtMs"`
	LastErrorCode     TransferErrorCode `json:"lastErrorCode,omitempty"`
	LastError         string            `json:"lastError,omitempty"`
}

// BackupUploadCheckpoint persists resumable state for UploadBackupPC2Mobile.
type BackupUploadCheckpoint struct {
	SessionID         string            `json:"sessionId"`
	BackupID          string            `json:"bkid"`
	AccountID         model.ID          `json:"accountId"`
	ServerNonce       string            `json:"serverNonce,omitempty"`
	ClientSalt        string            `json:"clientSalt,omitempty"`
	FilePath          string            `json:"filePath,omitempty"`
	FileSize          int64             `json:"fileSize"`
	Checksum          string            `json:"checksum"`
	MessageCount      int               `json:"messageCount"`
	ThreadCount       int               `json:"threadCount"`
	ChunkSize         int               `json:"chunkSize"`
	TotalChunks       int               `json:"totalChunks"`
	LastUploadedChunk int               `json:"lastUploadedChunk"`
	State             TransferState     `json:"state"`
	ExpiredAtMS       int64             `json:"expiredAtMs,omitempty"`
	UpdatedAtMS       int64             `json:"updatedAtMs"`
	LastErrorCode     TransferErrorCode `json:"lastErrorCode,omitempty"`
	LastError         string            `json:"lastError,omitempty"`
}

// TransferSnapshot is an immutable UI/caller view of the state machine.
type TransferSnapshot struct {
	V2                            transferV2Progress `json:"v2,omitzero"`
	V1                            transferV1Progress `json:"v1,omitempty,omitzero"`
	historyView                   transferViewPhase
	RetryRound                    int `json:"retryRound,omitempty"`
	RetryPartitions               int `json:"retryPartitions,omitempty"`
	DownloadRetry, DownloadStatus int
	FailureStep                   string `json:"failureStep,omitempty"`
	RecoveryPending               bool
	InterruptedAtMS               int64
	DisposePending                bool
	DisposeExpired                bool

	Mode              TransferMode      `json:"mode"`
	Domain            StorageDomain     `json:"domain"`
	State             TransferState     `json:"state"`
	AccountID         model.ID          `json:"accountId"`
	SessionID         string            `json:"sessionId,omitempty"`
	BackupID          string            `json:"bkid,omitempty"`
	ProgressPercent   int               `json:"progressPercent"`
	ReceivedBytes     int64             `json:"receivedBytes"`
	ChunkBytes        int64             `json:"chunkBytes,omitempty"`
	ChunkSize         int64             `json:"chunkSize,omitempty"`
	ReceivedChunks    int               `json:"receivedChunks"`
	DuplicateChunks   int               `json:"duplicateChunks"`
	TotalChunks       int               `json:"totalChunks"`
	UploadedChunks    int               `json:"uploadedChunks"`
	ImportedMessages  int               `json:"importedMessages"`
	DeduplicatedMsgs  int               `json:"deduplicatedMsgs"`
	RecallsApplied    int               `json:"recallsApplied"`
	ImportedCommitted bool              `json:"importedCommitted"`
	AckSent           bool              `json:"ackSent"`
	MobileStatus      int               `json:"mobileStatus,omitempty"`
	MobileConfirmed   bool              `json:"mobileConfirmed,omitempty"`
	BypassConfirmed   bool              `json:"bypassConfirmed,omitempty"`
	LastControlEvent  string            `json:"lastControlEvent,omitempty"`
	LastControlAtMS   int64             `json:"lastControlAtMs,omitempty"`
	LastControlCode   string            `json:"lastControlCode,omitempty"`
	WaitStartedMS     int64             `json:"waitStartedMs,omitempty"`
	WaitDeadlineMS    int64             `json:"waitDeadlineMs,omitempty"`
	CrossDBPending    bool              `json:"crossDbPending,omitempty"`
	StatusLabel       string            `json:"statusLabel"`
	ErrorCode         TransferErrorCode `json:"errorCode,omitempty"`
	ErrorDetail       string            `json:"errorDetail,omitempty"`
	CanStart          bool              `json:"canStart"`
	CanCancel         bool              `json:"canCancel"`
	CanRetryAck       bool              `json:"canRetryAck"`
}

// TransferAPI abstracts every CloudService / AuthService / WS / HTTP download
// interaction so real *zalo.Client and full mock protocol tests share identical logic.
type TransferAPI interface {
	GetBackupMsgInfo(ctx context.Context) (json.RawMessage, error)
	ConfirmSyncMsg(ctx context.Context, payload any) error
	PullMobileMsg(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	CancelPullMobileMsg(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	DeleteMobileSnapshot(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	GetCrossDB(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	RequestTransferSyncV2(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	DownloadPC(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	UploadBackupPC2Mobile(ctx context.Context, payload map[string]any, fileName string, content []byte) (json.RawMessage, error)
	SyncMediaAction(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	GetCloudPath(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	MultiGetCloud(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	SendSyncCommand(ctx context.Context, cmd uint16, payload map[string]any) (json.RawMessage, error)
	DownloadChunk(ctx context.Context, chunkURL string) ([]byte, error)
}

// TransferArchiveStore abstracts durable encrypted archive operations needed by
// phone transfer import/rollback and PC backup export.
type TransferArchiveStore interface {
	Owner() model.ID
	VerifyAccount(self model.ID) error
	ImportTransferBatch(ctx context.Context, self model.ID, entries []TransferMessageEntry, checkpoint *TransferCheckpoint) (TransferImportReport, error)
	ExportArchiveEntries(ctx context.Context, self model.ID) ([]TransferMessageEntry, error)
	ReadTransferCheckpoint(key string, dst any) error
	WriteTransferCheckpoint(key string, val any) error
}

// TransferPackageCodec handles key unwrapping, checksum verification, encryption,
// and decryption of transfer and PC backup packages.
type TransferPackageCodec interface {
	VerifyChecksum(ciphertext []byte, expected string) error
	UnwrapKey(priv *rsa.PrivateKey, encryptedKeyB64 string) ([]byte, error)
	DecryptChunk(key []byte, accountID model.ID, sessionID string, chunkIndex int, ciphertext []byte) (TransferPackagePayload, error)
	DeriveBackupKey(serverNonce, clientSalt string, accountID model.ID) ([]byte, error)
	EncryptBackupPackage(key []byte, accountID model.ID, bkid string, payload TransferPackagePayload) ([]byte, error)
	DecryptBackupPackage(key []byte, accountID model.ID, bkid string, ciphertext []byte) (TransferPackagePayload, error)
}

// DefaultTransferCodec implements authentic RSA-OAEP-SHA256 + HKDF-SHA256 +
// AES-256-GCM + SHA-256/MD5 package cryptography using Go stdlib.
type DefaultTransferCodec struct{ sqliteDir string }

// VerifyChecksum verifies ciphertext against either a 64-char SHA-256 hex digest
// or a legacy 32-char MD5 hex digest using constant-time comparison.
func (DefaultTransferCodec) VerifyChecksum(ciphertext []byte, expected string) error {
	want := strings.ToLower(strings.TrimSpace(expected))
	if want == "" {
		return &TransferError{Code: TransferErrChecksumMismatch, Message: "missing checksum", Err: ErrTransferChecksumMismatch}
	}
	var got string
	switch len(want) {
	case 64:
		sum := sha256.Sum256(ciphertext)
		got = hex.EncodeToString(sum[:])
	case 32:
		sum := md5.Sum(ciphertext)
		got = hex.EncodeToString(sum[:])
	default:
		return &TransferError{Code: TransferErrChecksumMismatch, Message: "unsupported checksum format", Err: ErrTransferChecksumMismatch}
	}
	if subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
		return &TransferError{Code: TransferErrChecksumMismatch, Message: "checksum mismatch", Err: ErrTransferChecksumMismatch}
	}
	return nil
}

// UnwrapKey decrypts a base64-encoded RSA-wrapped symmetric key.
// The old fixture and mobile envelopes have no format tag. Resolve the
// explicitly labelled OAEP fixture first so it cannot be mistaken for an
// unlabelled mobile envelope. Mobile sends PKCS1v15 (main-startup.js@641229).
func (DefaultTransferCodec) UnwrapKey(priv *rsa.PrivateKey, encryptedKeyB64 string) ([]byte, error) {
	if priv == nil {
		return nil, &TransferError{Code: TransferErrDecryptFailed, Message: "missing session private key", Err: ErrTransferDecryptFailed}
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encryptedKeyB64))
	if err != nil {
		return nil, &TransferError{Code: TransferErrDecryptFailed, Message: "invalid base64 encrypted key", Err: errors.Join(ErrTransferDecryptFailed, err)}
	}
	key, err := rsa.DecryptOAEP(sha256.New(), rand.Reader, priv, raw, []byte("zalo-transfer-key-v1"))
	if err != nil {
		key, err = rsa.DecryptPKCS1v15(rand.Reader, priv, raw)
		if err != nil {
			return nil, &TransferError{Code: TransferErrDecryptFailed, Message: "RSA key unwrap failed", Err: errors.Join(ErrTransferDecryptFailed, err)}
		}
	}
	if len(key) == 0 || len(key) > 64 {
		clear(key)
		return nil, &TransferError{Code: TransferErrDecryptFailed, Message: "unwrapped key length invalid", Err: ErrTransferDecryptFailed}
	}
	return key, nil
}

// WrapTransferKeyPKCS1v15 wraps a 32-byte AES key with RSA PKCS1v15 matching
// real Zalo mobile/PC transfer key wrapping.
func WrapTransferKeyPKCS1v15(pubKeyEncoded string, aesKey []byte) (string, error) {
	if len(aesKey) != 32 {
		return "", errors.New("aes key must be 32 bytes")
	}
	pub, err := parseTransferPublicKey(pubKeyEncoded)
	if err != nil {
		return "", err
	}
	wrapped, err := rsa.EncryptPKCS1v15(rand.Reader, pub, aesKey)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(wrapped), nil
}

// WrapTransferKey wraps a 32-byte AES key with a session RSA public key (PEM or
// base64-encoded PKIX DER) for mock/client transfer producers.
func WrapTransferKey(pubKeyEncoded string, aesKey []byte) (string, error) {
	if len(aesKey) != 32 {
		return "", errors.New("aes key must be 32 bytes")
	}
	pub, err := parseTransferPublicKey(pubKeyEncoded)
	if err != nil {
		return "", err
	}
	wrapped, err := rsa.EncryptOAEP(sha256.New(), rand.Reader, pub, aesKey, []byte("zalo-transfer-key-v1"))
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(wrapped), nil
}

func parseTransferPublicKey(encoded string) (*rsa.PublicKey, error) {
	trimmed := strings.TrimSpace(encoded)
	if trimmed == "" {
		return nil, errors.New("empty public key")
	}
	var der []byte
	if block, _ := pem.Decode([]byte(trimmed)); block != nil {
		der = block.Bytes
	} else {
		var err error
		der, err = base64.StdEncoding.DecodeString(trimmed)
		if err != nil {
			return nil, err
		}
	}
	parsed, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return nil, err
	}
	pub, ok := parsed.(*rsa.PublicKey)
	if !ok {
		return nil, errors.New("not an RSA public key")
	}
	return pub, nil
}

func transferChunkAAD(accountID model.ID, sessionID string, chunkIndex int) []byte {
	return []byte(fmt.Sprintf("zalo-transfer-v1|%s|%s|%d", accountID.String(), sessionID, chunkIndex))
}

func backupPackageAAD(accountID model.ID, bkid string) []byte {
	return []byte(fmt.Sprintf("zalo-pc2mb-v1|%s|%s", accountID.String(), bkid))
}

// SealTransferChunk encrypts a TransferPackagePayload with AES-256-GCM bound to
// (accountID, sessionID, chunkIndex) and returns (ciphertext, sha256Hex, error).
func SealTransferChunk(key []byte, payload TransferPackagePayload) ([]byte, string, error) {
	if len(key) != 32 {
		return nil, "", errors.New("key must be 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, "", err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, "", err
	}
	plain, err := json.Marshal(payload)
	if err != nil {
		return nil, "", err
	}
	defer clear(plain)
	aad := transferChunkAAD(payload.AccountID, payload.SessionID, payload.ChunkIndex)
	ct := aead.Seal(nil, nil, plain, aad)
	sum := sha256.Sum256(ct)
	return ct, hex.EncodeToString(sum[:]), nil
}

func (codec DefaultTransferCodec) DecryptChunk(key []byte, accountID model.ID, sessionID string, chunkIndex int, ciphertext []byte) (TransferPackagePayload, error) {
	var out TransferPackagePayload
	// Handle real V1 db-cross-v4 / SQLite / ZDB containers cleanly.
	if bytes.HasPrefix(ciphertext, []byte("SQLite format 3\x00")) {
		return codec.decodeSQLiteChatContentChunk(ciphertext, accountID, sessionID, chunkIndex)
	}
	if syncwire.DetectSyncV1Container(ciphertext) == syncwire.SyncV1ContainerZDB4 {
		if payload, ok, err := codec.decodeZDBContainerChunk(ciphertext, accountID, sessionID, chunkIndex); ok || err != nil {
			return payload, err
		}
		return out, ErrV1NativeZDBUnsupported(ciphertext)
	}
	if len(key) == 0 {
		trimmed := bytes.TrimSpace(ciphertext)
		if len(trimmed) > 0 && trimmed[0] == '{' {
			if err := json.Unmarshal(trimmed, &out); err == nil {
				return out, nil
			}
		}
		return out, &TransferError{Code: TransferErrDecryptFailed, Message: "missing decryption key", Err: ErrTransferDecryptFailed}
	}
	if len(key) != 16 && len(key) != 24 && len(key) != 32 {
		return out, &TransferError{Code: TransferErrDecryptFailed, Message: "invalid symmetric key length", Err: ErrTransferDecryptFailed}
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return out, &TransferError{Code: TransferErrDecryptFailed, Message: "cipher init failed", Err: errors.Join(ErrTransferDecryptFailed, err)}
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return out, &TransferError{Code: TransferErrDecryptFailed, Message: "GCM init failed", Err: errors.Join(ErrTransferDecryptFailed, err)}
	}
	plain, err := aead.Open(nil, nil, ciphertext, transferChunkAAD(accountID, sessionID, chunkIndex))
	if err != nil {
		return out, &TransferError{Code: TransferErrDecryptFailed, Message: "chunk decryption or account/session verification failed", Err: errors.Join(ErrTransferDecryptFailed, err)}
	}
	defer clear(plain)
	if bytes.HasPrefix(plain, []byte("SQLite format 3\x00")) {
		return codec.decodeSQLiteChatContentChunk(plain, accountID, sessionID, chunkIndex)
	}
	if err := json.Unmarshal(plain, &out); err != nil {
		return TransferPackagePayload{}, &TransferError{Code: TransferErrPayloadInvalid, Message: "decrypted chunk JSON invalid", Err: err}
	}
	return out, nil
}

// decodeZDBContainerChunk attempts to extract an embedded SQLite or JSON chunk
// from a db-cross-v4 ($zdb / ZDB4) container when present.
func (codec DefaultTransferCodec) decodeZDBContainerChunk(raw []byte, accountID model.ID, sessionID string, chunkIndex int) (TransferPackagePayload, bool, error) {
	sqliteMagic := []byte("SQLite format 3\x00")
	if idx := bytes.Index(raw, sqliteMagic); idx > 0 {
		payload, err := codec.decodeSQLiteChatContentChunk(raw[idx:], accountID, sessionID, chunkIndex)
		return payload, true, err
	}
	if idx := bytes.IndexByte(raw, '{'); idx >= 4 {
		var out TransferPackagePayload
		if json.Unmarshal(bytes.TrimSpace(raw[idx:]), &out) == nil && (len(out.Messages) > 0 || !out.AccountID.IsEmpty() || out.Version > 0) {
			return out, true, nil
		}
	}
	return TransferPackagePayload{}, false, nil
}

// decodeSQLiteChatContentChunk reads a mobile V1 SQLite ChatContent table into
// a normalized TransferPackagePayload.
func (codec DefaultTransferCodec) decodeSQLiteChatContentChunk(sqliteBytes []byte, accountID model.ID, sessionID string, chunkIndex int) (TransferPackagePayload, error) {
	out := TransferPackagePayload{
		Version:    1,
		Domain:     DomainPhoneTransferPackage,
		AccountID:  accountID,
		SessionID:  sessionID,
		ChunkIndex: chunkIndex,
	}
	tmp, err := os.CreateTemp(codec.sqliteDir, "zalo-sync-sqlite-*.db")
	if err != nil {
		return out, &TransferError{Code: TransferErrImportRollback, Message: "create temp sqlite failed", Err: err}
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if _, err := tmp.Write(sqliteBytes); err != nil {
		_ = tmp.Close()
		return out, &TransferError{Code: TransferErrImportRollback, Message: "write temp sqlite failed", Err: err}
	}
	if err := tmp.Close(); err != nil {
		return out, &TransferError{Code: TransferErrImportRollback, Message: "close temp sqlite failed", Err: err}
	}
	db, err := sql.Open("sqlite", sqliteReadOnlyDSN(tmpPath))
	if err != nil {
		return out, &TransferError{Code: TransferErrPayloadInvalid, Message: "open sqlite chunk failed", Err: err}
	}
	defer db.Close()

	rows, err := db.Query(`SELECT SenderId, GlbMsgId, CliMsgId, MsgContent, MsgType, TimeStamp, TTL, MsgStatus FROM ChatContent ORDER BY TimeStamp ASC`)
	if err != nil {
		return out, &TransferError{Code: TransferErrPayloadInvalid, Message: "query ChatContent failed", Err: err}
	}
	defer rows.Close()

	plainSelf := strings.TrimPrefix(strings.TrimSpace(accountID.String()), "u")
	threads := make(map[model.ID]struct{})
	for rows.Next() {
		var senderID, glbID, cliID, content, msgType sql.NullString
		var ts, ttl, status sql.NullInt64
		if err := rows.Scan(&senderID, &glbID, &cliID, &content, &msgType, &ts, &ttl, &status); err != nil {
			return out, &TransferError{Code: TransferErrPayloadInvalid, Message: "scan ChatContent row failed", Err: err}
		}
		mid := strings.TrimSpace(glbID.String)
		if mid == "" {
			mid = strings.TrimSpace(cliID.String)
		}
		if mid == "" {
			continue
		}
		sender := strings.TrimSpace(senderID.String)
		isSelf := plainSelf != "" && sender == plainSelf
		tid := model.ID("u" + sender)
		if sender == "" {
			tid = model.ID("u" + plainSelf)
		}
		threads[tid] = struct{}{}
		entry := TransferMessageEntry{
			ThreadID: tid,
			TTL:      ttl.Int64,
			Message: inbox.Message{
				ID:       mid,
				GlobalID: mid,
				ClientID: strings.TrimSpace(cliID.String),
				ThreadID: tid.String(),
				UID:      sender,
				Text:     content.String,
				At:       ts.Int64,
				Self:     isSelf,
				Plain:    msgType.String == "" || msgType.String == string(model.MsgTypeText),
			},
		}
		out.Messages = append(out.Messages, entry)
		if len(out.Messages) >= MaxTransferMessagesPerChunk {
			break
		}
	}
	if err := rows.Err(); err != nil {
		return out, &TransferError{Code: TransferErrPayloadInvalid, Message: "iterate ChatContent failed", Err: err}
	}
	out.MessageCount = len(out.Messages)
	out.ThreadCount = len(threads)
	return out, nil
}

func (DefaultTransferCodec) DeriveBackupKey(serverNonce, clientSalt string, accountID model.ID) ([]byte, error) {
	if strings.TrimSpace(serverNonce) == "" || strings.TrimSpace(clientSalt) == "" || accountID.IsEmpty() {
		return nil, &TransferError{Code: TransferErrDecryptFailed, Message: "server_nonce, client_salt, and accountID are required", Err: ErrTransferDecryptFailed}
	}
	secret := []byte(serverNonce + ":" + accountID.String())
	salt := []byte(clientSalt)
	info := "zalo-pc2mb-backup-key-v1/" + accountID.String()
	return hkdf.Key(sha256.New, secret, salt, info, 32)
}

func (DefaultTransferCodec) EncryptBackupPackage(key []byte, accountID model.ID, bkid string, payload TransferPackagePayload) ([]byte, error) {
	if len(key) != 32 {
		return nil, errors.New("backup key must be 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	plain, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	defer clear(plain)
	return aead.Seal(nil, nil, plain, backupPackageAAD(accountID, bkid)), nil
}

func (DefaultTransferCodec) DecryptBackupPackage(key []byte, accountID model.ID, bkid string, ciphertext []byte) (TransferPackagePayload, error) {
	var out TransferPackagePayload
	if len(key) != 32 {
		return out, &TransferError{Code: TransferErrDecryptFailed, Message: "invalid backup key length", Err: ErrTransferDecryptFailed}
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return out, &TransferError{Code: TransferErrDecryptFailed, Message: "cipher init failed", Err: errors.Join(ErrTransferDecryptFailed, err)}
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return out, &TransferError{Code: TransferErrDecryptFailed, Message: "GCM init failed", Err: errors.Join(ErrTransferDecryptFailed, err)}
	}
	plain, err := aead.Open(nil, nil, ciphertext, backupPackageAAD(accountID, bkid))
	if err != nil {
		return out, &TransferError{Code: TransferErrDecryptFailed, Message: "backup package decrypt failed", Err: errors.Join(ErrTransferDecryptFailed, err)}
	}
	defer clear(plain)
	if err := json.Unmarshal(plain, &out); err != nil {
		return TransferPackagePayload{}, &TransferError{Code: TransferErrPayloadInvalid, Message: "backup JSON invalid", Err: err}
	}
	return out, nil
}

// archiveTransferStore adapts the local encrypted SQLite *archive to
// TransferArchiveStore with atomic transaction rollback, account binding
// verification, deduplication, and recall tombstone preservation.
type archiveTransferStore struct {
	a           *archive
	volumeSpace func(string) (uint64, uint64)
	// beforeCommitHook is an optional test-only hook invoked inside the SQLite
	// transaction right before Commit to prove full rollback on DB failure.
	beforeCommitHook func(tx *sql.Tx) error
}

func newArchiveTransferStore(a *archive) *archiveTransferStore {
	if a == nil {
		return nil
	}
	return &archiveTransferStore{a: a}
}

func (s *archiveTransferStore) Owner() model.ID {
	if s == nil || s.a == nil {
		return ""
	}
	return s.a.owner
}

func (s *archiveTransferStore) VerifyAccount(self model.ID) error {
	if s == nil || s.a == nil || s.a.db == nil {
		return ErrTransferPipelineIncomplete
	}
	if self.IsEmpty() || self == "0" {
		return &TransferError{Code: TransferErrAccountMismatch, Message: "empty account ID", Err: ErrTransferAccountMismatch}
	}
	if !s.a.owner.IsEmpty() && s.a.owner != self {
		return &TransferError{Code: TransferErrAccountMismatch, Message: fmt.Sprintf("archive belongs to %s, not %s", s.a.owner, self), Err: ErrTransferAccountMismatch}
	}
	var enc []byte
	err := s.a.reader().QueryRow("SELECT v FROM preferences WHERE k='account_owner'").Scan(&enc)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	plain, err := s.a.aead.Open(nil, nil, enc, []byte("account_owner"))
	if err != nil {
		return &TransferError{Code: TransferErrAccountMismatch, Message: "cannot decrypt archive owner tag", Err: errors.Join(ErrTransferAccountMismatch, err)}
	}
	defer clear(plain)
	if model.ID(plain) != self {
		return &TransferError{Code: TransferErrAccountMismatch, Message: "persisted archive owner mismatch", Err: ErrTransferAccountMismatch}
	}
	return nil
}

// ImportTransferBatch writes all valid messages and the updated checkpoint in a
// single SQLite transaction. Any error rolls back BOTH messages and checkpoint.
func (s *archiveTransferStore) ImportTransferBatch(ctx context.Context, self model.ID, entries []TransferMessageEntry, checkpoint *TransferCheckpoint) (TransferImportReport, error) {
	var rep TransferImportReport
	if err := s.VerifyAccount(self); err != nil {
		return rep, err
	}
	if len(entries) > MaxTransferMessagesPerChunk {
		return rep, &TransferError{Code: TransferErrSizeLimit, Message: "chunk exceeds maximum message count", Err: ErrTransferSizeLimit}
	}
	a := s.a
	space := s.volumeSpace
	if space == nil {
		space = storage.VolumeSpace
	}
	if phoneHistoryDiskFull(space(a.dir)) {
		return rep, &TransferError{Code: TransferErrPCLowStorage, Message: "PC storage full"}
	}
	a.flushMu.Lock()
	defer a.flushMu.Unlock()

	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return rep, &TransferError{Code: TransferErrImportRollback, Message: "begin import transaction", Err: errors.Join(ErrTransferImportRollback, err)}
	}
	defer tx.Rollback()
	var suppressed pinSuppressionBatch

	type importThread struct {
		tag  []byte
		kind int
	}
	threads := make(map[model.ID]importThread)
	hash := hmac.New(sha256.New, a.index[:])
	tag := func(id string, dst []byte) {
		hash.Reset()
		hash.Write([]byte(id))
		var sum [sha256.Size]byte
		copy(dst, hash.Sum(sum[:0]))
	}
	rows := phoneImportRows{ctx: ctx, tx: tx, report: &rep}
	replay, err := a.planSync2IDs(ctx, tx, entries)
	if err != nil {
		if ctx.Err() != nil {
			return TransferImportReport{}, &TransferError{Code: TransferErrCancelled, Message: "import cancelled", Err: ErrTransferCancelled}
		}
		return TransferImportReport{}, &TransferError{Code: TransferErrImportRollback, Message: "match previous phone rows", Err: errors.Join(ErrTransferImportRollback, err)}
	}
	for i, entry := range entries {
		if ctx.Err() != nil {
			return TransferImportReport{}, &TransferError{Code: TransferErrCancelled, Message: "import cancelled", Err: ErrTransferCancelled}
		}
		if entry.IsE2EE {
			rep.SkippedE2EE++
			continue
		}
		m := entry.Message
		if key, ok := replay[i]; ok {
			if key.id == "" {
				rep.SkippedDeleted++
				continue
			}
			m.ID, m.GlobalID = key.id, key.id
		}
		if entry.TTL != 0 || m.Transient || m.Expires != 0 {
			rep.SkippedTTL++
			continue
		}
		tid := entry.ThreadID
		if tid.IsEmpty() {
			tid = model.ID(m.ThreadID)
		}
		if tid.IsEmpty() || len(tid) > 128 || m.ID == "" || len(m.ID) > 128 || len(m.Text) > inbox.MaxBody {
			rep.SkippedInvalid++
			continue
		}
		if b, ok := a.deletion(tid); ok && b.Covers(m.At, m.ID) {
			rep.SkippedDeleted++
			continue
		}
		if m.ThreadID == "" {
			m.ThreadID = tid.String()
		}
		aad := make([]byte, 28)
		threadTag, midTag := aad[:12:12], aad[12:]
		thread, ok := threads[tid]
		if !ok {
			thread = importThread{tag: make([]byte, 12), kind: a.classifyThreadKind(tid)}
			if thread.kind == threadKindGroup {
				thread.kind = threadKindPhoneGroup
			}
			tag(tid.String(), thread.tag)
			threads[tid] = thread
			seal := a.aead.Seal(nil, nil, []byte(tid), thread.tag)
			if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO thread_keys(thread,identity) VALUES(?,?)", thread.tag, seal); err != nil {
				return TransferImportReport{}, &TransferError{Code: TransferErrImportRollback, Message: "insert thread key failed", Err: errors.Join(ErrTransferImportRollback, err)}
			}
		}
		copy(threadTag, thread.tag)
		tag(m.ID, midTag)
		if m.Recalled {
			// Flush earlier messages first so an in-batch recall wins in
			// precisely the same order as a recall from a later chunk.
			if err := rows.flush(); err != nil {
				return TransferImportReport{}, err
			}
			if err := a.suppressBeforeRecall(ctx, tx, threadTag, midTag, true, &suppressed); err != nil {
				return TransferImportReport{}, &TransferError{Code: TransferErrImportRollback, Message: "remember recalled phone row", Err: errors.Join(ErrTransferImportRollback, err)}
			}
			var undoAlias []byte
			if entry.v2PreviousID != "" && replay[i].alias != nil {
				undoAlias = a.sync2UndoTag(m)
			} else if entry.v2Canonical {
				if err := a.suppressSync2Undo(ctx, tx, threadTag, midTag, m); err != nil {
					return TransferImportReport{}, &TransferError{Code: TransferErrImportRollback, Message: "remember early phone recall", Err: errors.Join(ErrTransferImportRollback, err)}
				}
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO history(thread,mid,ts,hidden,kind,global_mid) VALUES(?,?,?,1,?,?) ON CONFLICT(thread,mid) DO UPDATE SET hidden=MAX(history.hidden,1),body=NULL,kind=excluded.kind", threadTag, midTag, m.At, thread.kind, undoAlias); err != nil {
				return TransferImportReport{}, &TransferError{Code: TransferErrImportRollback, Message: "apply recall tombstone failed", Err: errors.Join(ErrTransferImportRollback, err)}
			}
			rep.RecallsApplied++
			continue
		}

		body, err := json.Marshal(m)
		if err != nil {
			return TransferImportReport{}, &TransferError{Code: TransferErrImportRollback, Message: "marshal message failed", Err: errors.Join(ErrTransferImportRollback, err)}
		}
		enc := a.aead.Seal(nil, nil, body, aad)
		clear(body)

		alias := a.globalTag(m)
		if p, ok := replay[i]; ok {
			alias = p.alias
		}
		if err := rows.add(thread.tag, midTag, m.At, thread.kind, enc, alias); err != nil {
			return TransferImportReport{}, err
		}
	}
	if err := rows.flush(); err != nil {
		return TransferImportReport{}, err
	}
	rep.ThreadsTouched = len(threads)

	if checkpoint != nil {
		cp := *checkpoint
		cp.ImportedMessages += rep.Imported
		cp.DeduplicatedMsgs += rep.Deduplicated
		cp.RecallsApplied += rep.RecallsApplied
		if cp.Mode == ModePhoneTransferV2 {
			cp.V2.addImport(rep)
		}
		cp.UpdatedAtMS = time.Now().UnixMilli()
		rawCP, err := json.Marshal(cp)
		if err != nil {
			return TransferImportReport{}, &TransferError{Code: TransferErrImportRollback, Message: "marshal checkpoint failed", Err: errors.Join(ErrTransferImportRollback, err)}
		}
		encCP := a.aead.Seal(nil, nil, rawCP, []byte(transferStatePrefKey))
		clear(rawCP)
		if _, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO preferences(k,v) VALUES(?,?)", transferStatePrefKey, encCP); err != nil {
			return TransferImportReport{}, &TransferError{Code: TransferErrImportRollback, Message: "persist checkpoint failed", Err: errors.Join(ErrTransferImportRollback, err)}
		}
	}

	if s.beforeCommitHook != nil {
		if err := s.beforeCommitHook(tx); err != nil {
			return TransferImportReport{}, &TransferError{Code: TransferErrImportRollback, Message: "transaction aborted before commit", Err: errors.Join(ErrTransferImportRollback, err)}
		}
	}

	if err := tx.Commit(); err != nil {
		return TransferImportReport{}, &TransferError{Code: TransferErrImportRollback, Message: "commit import transaction failed", Err: errors.Join(ErrTransferImportRollback, err)}
	}
	a.publishSuppressedPins(suppressed)
	return rep, nil
}

// ExportArchiveEntries exports non-hidden, non-transient messages from the
// account's encrypted local archive for PC-to-Mobile backup packaging.
func (s *archiveTransferStore) ExportArchiveEntries(ctx context.Context, self model.ID) ([]TransferMessageEntry, error) {
	if err := s.VerifyAccount(self); err != nil {
		return nil, err
	}
	a := s.a
	threadMap := make(map[string]model.ID)
	krows, err := a.db.QueryContext(ctx, "SELECT thread, identity FROM thread_keys")
	if err != nil {
		return nil, err
	}
	for krows.Next() {
		var ttag, seal []byte
		if err := krows.Scan(&ttag, &seal); err != nil {
			krows.Close()
			return nil, err
		}
		plain, err := a.aead.Open(nil, nil, seal, ttag)
		if err != nil {
			krows.Close()
			return nil, err
		}
		threadMap[string(ttag)] = model.ID(plain)
		clear(plain)
	}
	if err := krows.Err(); err != nil {
		krows.Close()
		return nil, err
	}
	krows.Close()

	rows, err := a.db.QueryContext(ctx, "SELECT thread, mid, body FROM history WHERE hidden=0 ORDER BY ts ASC, mid ASC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var entries []TransferMessageEntry
	for rows.Next() {
		if ctx.Err() != nil {
			return nil, ErrTransferCancelled
		}
		var ttag, midTag, enc []byte
		if err := rows.Scan(&ttag, &midTag, &enc); err != nil {
			return nil, err
		}
		aad := make([]byte, 0, len(ttag)+len(midTag))
		aad = append(aad, ttag...)
		aad = append(aad, midTag...)
		plain, err := a.aead.Open(nil, nil, enc, aad)
		if err != nil {
			return nil, err
		}
		var m inbox.Message
		uerr := json.Unmarshal(plain, &m)
		clear(plain)
		if uerr != nil {
			return nil, uerr
		}
		if m.Transient || m.ID == "" {
			continue
		}
		tid := threadMap[string(ttag)]
		if tid.IsEmpty() {
			tid = model.ID(m.ThreadID)
		}
		if tid.IsEmpty() {
			continue
		}
		entries = append(entries, TransferMessageEntry{ThreadID: tid, Message: m})
	}
	return entries, rows.Err()
}

func (s *archiveTransferStore) ReadTransferCheckpoint(key string, dst any) error {
	if s == nil || s.a == nil {
		return ErrTransferPipelineIncomplete
	}
	return s.a.readSetting(key, dst)
}

func (s *archiveTransferStore) WriteTransferCheckpoint(key string, val any) error {
	if s == nil || s.a == nil {
		return ErrTransferPipelineIncomplete
	}
	if cp, ok := val.(TransferCheckpoint); ok && key == transferStatePrefKey && cp.State == TransferCompleted && cp.DocumentTarget != "" {
		return s.a.writePhoneResultWithDocuments(cp)
	}
	return s.a.writeSetting(key, val)
}

// zaloTransferAPI bridges a live *zalo.Client to TransferAPI, wiring every
// CloudService / AuthService / Raw.SendWS / Dispatcher.OnSyncState route.
type zaloTransferAPI struct {
	c             *zalo.Client
	httpClient    *http.Client
	identityCache transferIdentityCache

	mu      sync.Mutex
	pending map[string]chan wsSyncReply
}

type wsSyncReply struct {
	data json.RawMessage
	err  error
}

// NewZaloTransferAPI builds a TransferAPI backed by *zalo.Client.
func NewZaloTransferAPI(c *zalo.Client) *zaloTransferAPI {
	return &zaloTransferAPI{
		c: c,
		httpClient: &http.Client{
			Timeout: 60 * time.Second,
		},
		pending: make(map[string]chan wsSyncReply),
	}
}

func (z *zaloTransferAPI) identity() (pcName, imei string) {
	if z == nil || z.c == nil {
		return "", ""
	}
	snap := z.c.Session()
	pcName = snap.ComputerName
	if pcName == "" {
		pcName, _ = os.Hostname()
	}
	imei = snap.IMEI
	return pcName, imei
}

func (z *zaloTransferAPI) GetBackupMsgInfo(ctx context.Context) (json.RawMessage, error) {
	if z == nil || z.c == nil || z.c.Cloud == nil {
		return nil, ErrTransferPipelineIncomplete
	}
	return z.c.Cloud.GetBackupMsgInfo(ctx)
}

func (z *zaloTransferAPI) ConfirmSyncMsg(ctx context.Context, payload any) error {
	if z == nil || z.c == nil || z.c.Auth == nil {
		return ErrTransferPipelineIncomplete
	}
	return z.c.Auth.ConfirmSyncMsg(ctx, payload)
}

func (z *zaloTransferAPI) PullMobileMsg(ctx context.Context, payload map[string]any) (json.RawMessage, error) {
	if z == nil || z.c == nil || z.c.Cloud == nil {
		return nil, ErrTransferPipelineIncomplete
	}
	pcName, imei := z.identity()
	req := make(map[string]any, len(payload)+2)
	for k, v := range payload {
		req[k] = v
	}
	if _, ok := req["pc_name"]; !ok || req["pc_name"] == "" {
		req["pc_name"] = pcName
	}
	if _, ok := req["imei"]; !ok || req["imei"] == "" {
		req["imei"] = imei
	}
	return z.c.Cloud.PullMobileMsg(ctx, req)
}

func (z *zaloTransferAPI) CancelPullMobileMsg(ctx context.Context, payload map[string]any) (json.RawMessage, error) {
	if z == nil || z.c == nil || z.c.Cloud == nil {
		return nil, ErrTransferPipelineIncomplete
	}
	pcName, imei := z.identity()
	req := make(map[string]any, len(payload)+2)
	for k, v := range payload {
		req[k] = v
	}
	if _, ok := req["pc_name"]; !ok || req["pc_name"] == "" {
		req["pc_name"] = pcName
	}
	if _, ok := req["imei"]; !ok || req["imei"] == "" {
		req["imei"] = imei
	}
	return z.c.Cloud.CancelPullMobileMsg(ctx, req)
}

func (z *zaloTransferAPI) DeleteMobileSnapshot(ctx context.Context, payload map[string]any) (json.RawMessage, error) {
	if z == nil || z.c == nil || z.c.Cloud == nil {
		return nil, ErrTransferPipelineIncomplete
	}
	_, imei := z.identity()
	req := make(map[string]any, len(payload)+1)
	for k, v := range payload {
		req[k] = v
	}
	if _, ok := req["imei"]; !ok || req["imei"] == "" {
		req["imei"] = imei
	}
	return z.c.Cloud.DeleteMobileSnapshot(ctx, req)
}

func (z *zaloTransferAPI) GetCrossDB(ctx context.Context, payload map[string]any) (json.RawMessage, error) {
	if z == nil || z.c == nil || z.c.Cloud == nil {
		return nil, ErrTransferPipelineIncomplete
	}
	return z.c.Cloud.GetCrossDB(ctx, payload)
}

func (z *zaloTransferAPI) RequestTransferSyncV2(ctx context.Context, payload map[string]any) (json.RawMessage, error) {
	if z == nil || z.c == nil || z.c.Cloud == nil {
		return nil, ErrTransferPipelineIncomplete
	}
	pcName, _ := z.identity()
	src := payload
	if nested, ok := payload["data"].(map[string]any); ok && nested != nil {
		src = nested
	}
	syncData := make(map[string]any, len(src)+6)
	for k, v := range src {
		syncData[k] = v
	}
	if _, ok := syncData["syncType"]; !ok {
		syncData["syncType"] = zalo.SyncV2TypeFull
	}
	if _, ok := syncData["toDevice"]; !ok {
		syncData["toDevice"] = zalo.SyncV2DeviceMobile
	}
	if devName, ok := syncData["deviceName"].(string); !ok || strings.TrimSpace(devName) == "" {
		if pcName != "" {
			syncData["deviceName"] = pcName
		}
	}
	if _, ok := syncData["ver"]; !ok {
		syncData["ver"] = zalo.SyncV2ProtocolVersion
	}
	if _, ok := syncData["ussidx"]; !ok {
		syncData["ussidx"] = 0
	}
	// Real Zalo PC Sync V2 sends WS cmd 590 (SYNC_MESSAGE.REQUEST) FIRST.
	// WS cmd 592 (WakeUpMobileSync) is ONLY sent later if mobile goes idle.
	return z.c.Cloud.RequestSyncV2(ctx, nil, syncData)
}

func (z *zaloTransferAPI) DownloadPC(ctx context.Context, payload map[string]any) (json.RawMessage, error) {
	if z == nil || z.c == nil || z.c.Cloud == nil {
		return nil, ErrTransferPipelineIncomplete
	}
	return z.c.Cloud.DownloadPC(ctx, payload)
}

func (z *zaloTransferAPI) UploadBackupPC2Mobile(ctx context.Context, payload map[string]any, fileName string, content []byte) (json.RawMessage, error) {
	if z == nil || z.c == nil || z.c.Cloud == nil {
		return nil, ErrTransferPipelineIncomplete
	}
	return z.c.Cloud.UploadBackupPC2Mobile(ctx, payload, fileName, content)
}

func (z *zaloTransferAPI) SyncMediaAction(ctx context.Context, payload map[string]any) (json.RawMessage, error) {
	if z == nil || z.c == nil || z.c.Cloud == nil {
		return nil, ErrTransferPipelineIncomplete
	}
	return z.c.Cloud.SyncMediaAction(ctx, payload)
}

func (z *zaloTransferAPI) GetCloudPath(ctx context.Context, payload map[string]any) (json.RawMessage, error) {
	if z == nil || z.c == nil || z.c.Cloud == nil {
		return nil, ErrTransferPipelineIncomplete
	}
	return z.c.Cloud.GetPath(ctx, payload)
}

func (z *zaloTransferAPI) MultiGetCloud(ctx context.Context, payload map[string]any) (json.RawMessage, error) {
	if z == nil || z.c == nil || z.c.Cloud == nil {
		return nil, ErrTransferPipelineIncomplete
	}
	return z.c.Cloud.MultiGet(ctx, payload)
}

// ResolveSyncStateReply feeds an inbound event.SyncState frame into any pending
// SendSyncCommand waiter matching (cmd, reqId). Walks outer transport wrappers
// without stripping an envelope that already carries reqId/error_code.
func (z *zaloTransferAPI) ResolveSyncStateReply(ev event.SyncState) bool {
	if z == nil || len(ev.Raw) == 0 {
		return false
	}
	cur := bytes.TrimSpace(ev.Raw)
	var outerCode int
	var outerMsg string
	for depth := 0; depth < 3; depth++ {
		if len(cur) == 0 {
			return false
		}
		if cur[0] == '"' {
			var encoded string
			if json.Unmarshal(cur, &encoded) != nil {
				return false
			}
			cur = bytes.TrimSpace([]byte(encoded))
			continue
		}
		var env struct {
			ReqID        model.ID        `json:"reqId"`
			Data         json.RawMessage `json:"data"`
			ErrorCode    int             `json:"error_code"`
			ErrorMessage string          `json:"error_message"`
			Err          int             `json:"err"`
		}
		if json.Unmarshal(cur, &env) != nil {
			return false
		}
		if outerCode == 0 {
			outerCode = env.ErrorCode
			if outerCode == 0 {
				outerCode = env.Err
			}
			outerMsg = env.ErrorMessage
		}
		if env.ReqID.IsEmpty() {
			if len(env.Data) == 0 {
				return false
			}
			cur = bytes.TrimSpace(env.Data)
			continue
		}
		key := fmt.Sprintf("%d:%s", ev.Cmd, env.ReqID.String())
		z.mu.Lock()
		ch := z.pending[key]
		delete(z.pending, key)
		z.mu.Unlock()
		if ch == nil {
			return false
		}
		var err error
		if outerCode != 0 {
			err = &zalo.APIError{ServiceCode: int(ev.Cmd), ErrorCode: outerCode, Message: outerMsg, Data: env.Data}
		}
		data := env.Data
		if len(data) == 0 {
			data = append(json.RawMessage(nil), cur...)
		}
		ch <- wsSyncReply{data: data, err: err}
		return true
	}
	return false
}

// SendSyncCommand bridges upstream WS sync/backup commands (590..592, 630..634)
// through CloudService's native WS RPC helpers (numeric reqId protocol).
func (z *zaloTransferAPI) SendSyncCommand(ctx context.Context, cmd uint16, payload map[string]any) (json.RawMessage, error) {
	if z == nil || z.c == nil {
		return nil, ErrTransferPipelineIncomplete
	}
	if z.c.Cloud != nil {
		switch cmd {
		case WSCmdSyncRequestMobileWakeUp:
			if syncID, ok := payload["syncId"].(string); ok && strings.TrimSpace(syncID) != "" {
				return z.c.Cloud.WakeUpMobileSync(ctx, syncID, zalo.SyncV2DeviceMobile)
			}
			return z.c.Cloud.RequestMobileWakeUp(ctx, payload)
		case WSCmdSyncRequest:
			return z.c.Cloud.RequestSyncMessage(ctx, payload)
		case WSCmdSyncAckDeleteSession:
			inner := payload
			if nested, ok := payload["data"].(map[string]any); ok && nested != nil {
				inner = nested
			}
			if syncID, ok := inner["syncId"].(string); ok && strings.TrimSpace(syncID) != "" {
				return z.c.Cloud.DisposeSyncV2Session(ctx, syncID, zalo.SyncV2DeviceMobile, inner["reason"])
			}
			return z.c.Cloud.AckDeleteSyncSession(ctx, payload)
		default:
			return z.c.Cloud.RequestSyncCommand(ctx, cmd, payload)
		}
	}
	if z.c.Raw == nil {
		return nil, ErrTransferPipelineIncomplete
	}
	reqID := fmt.Sprintf("transfer_%d_%d", cmd, time.Now().UnixNano())
	body := make(map[string]any, len(payload)+1)
	for k, v := range payload {
		body[k] = v
	}
	if existing, ok := body["reqId"].(string); ok && existing != "" {
		reqID = existing
	} else {
		body["reqId"] = reqID
	}
	key := fmt.Sprintf("%d:%s", cmd, reqID)
	ch := make(chan wsSyncReply, 1)
	z.mu.Lock()
	z.pending[key] = ch
	z.mu.Unlock()
	defer func() {
		z.mu.Lock()
		delete(z.pending, key)
		z.mu.Unlock()
	}()

	if err := z.c.Raw.SendWS(ctx, 1, cmd, 0, body); err != nil {
		return nil, err
	}
	waitCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	select {
	case rep := <-ch:
		return rep.data, rep.err
	case <-waitCtx.Done():
		return nil, waitCtx.Err()
	}
}

// DownloadChunk performs a cookie-authenticated bounded HTTPS download for a
// transfer chunk or full mobile backup archive (up to MaxTransferPackageBytes = 256 MiB).
func (z *zaloTransferAPI) DownloadChunk(ctx context.Context, chunkURL string) ([]byte, error) {
	return z.DownloadChunkProgress(ctx, chunkURL, nil)
}

func (z *zaloTransferAPI) DownloadChunkProgress(ctx context.Context, chunkURL string, progress func(int64, int64)) ([]byte, error) {
	parsed, err := url.Parse(strings.TrimSpace(chunkURL))
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return nil, &TransferError{Code: TransferErrNetwork, Message: "chunk download requires a valid HTTPS URL", Err: err}
	}
	if z != nil && z.c != nil && z.c.Cloud != nil {
		data, derr := z.c.Cloud.DownloadAuthenticatedProgress(ctx, parsed.String(), MaxTransferPackageBytes, progress)
		if derr != nil {
			if strings.Contains(strings.ToLower(derr.Error()), "exceed") || strings.Contains(strings.ToLower(derr.Error()), "limit") {
				return nil, &TransferError{Code: TransferErrSizeLimit, Message: "chunk exceeds 256 MiB safety limit", Err: errors.Join(ErrTransferSizeLimit, derr)}
			}
			return nil, &TransferError{Code: TransferErrNetwork, Message: "authenticated chunk download failed", Err: derr}
		}
		return data, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := z.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, &TransferError{Code: TransferErrNetwork, Message: fmt.Sprintf("chunk HTTP status %d", resp.StatusCode)}
	}
	limited := io.LimitReader(resp.Body, MaxTransferPackageBytes+1)
	data, err := io.ReadAll(limited)
	if err != nil {
		return nil, err
	}
	if len(data) > MaxTransferPackageBytes {
		return nil, &TransferError{Code: TransferErrSizeLimit, Message: "chunk exceeds 256 MiB safety limit", Err: ErrTransferSizeLimit}
	}
	if progress != nil {
		progress(int64(len(data)), max(0, resp.ContentLength))
	}
	return data, nil
}

// TransferGlobalIDResolver is an optional extension of TransferAPI that maps
// Sync V2 globalNoisedIds to PC-noised user IDs via /api/gid/decrypt (cmd 12054).
type TransferGlobalIDResolver interface {
	ResolveGlobalUserIDs(ctx context.Context, globalIDs []string) (map[string]model.ID, error)
}

// ResolveGlobalUserIDs calls ProfileService.DecryptGID (/api/gid/decrypt, cmd 12054)
// in batches of 100 matching Real Zalo PC's NoiseId.gNoised2PCNoisedMulti.
func (z *zaloTransferAPI) ResolveGlobalUserIDs(ctx context.Context, globalIDs []string) (map[string]model.ID, error) {
	if z == nil || z.c == nil || z.c.Profile == nil || len(globalIDs) == 0 {
		return nil, nil
	}
	return z.lookupGlobalUsers(ctx, globalIDs)
}

// PhoneTransferConfig configures a PhoneTransferManager.
// Every mandatory field must be present before any transfer request can fire.
type PhoneTransferConfig struct {
	SelfID           model.ID
	RawUIN           model.ID
	SendToMeID       model.ID
	PCName           string
	IMEI             string
	StagingDir       string
	API              TransferAPI
	Store            TransferArchiveStore
	Codec            TransferPackageCodec
	UploadChunkSize  int
	ConfirmTimeout   time.Duration
	ReceiveTimeout   time.Duration
	OnSnapshotChange func(TransferSnapshot)
}

// PhoneTransferOptions controls an individual phone transfer or restore run.
type PhoneTransferOptions struct {
	Mode             TransferMode
	TempKey          string
	SyncSession      string
	FromSeq          int64
	MinSeq           int64
	IsRetry          bool
	SkipConfirmWait  bool // true when already confirmed (e.g. BypassConfirmed or PC backup download)
	DownloadPCParams map[string]any
	MediaSyncActions []any
	InitialChunks    []TransferChunkDescriptor // optional pre-discovered chunks (e.g. from syncmsg_info or DownloadPC)
	SyncV2DBType     string                    // optional: "conversation" (default 2-phase) or "message"
	SyncV2Partitions []string                  // optional: explicit Sync V2 partitions ("oneone/<gid>", "group/<gid>")
}

// PCBackupUploadOptions configures a PC-to-Mobile backup upload run.
type PCBackupUploadOptions struct {
	Resume           bool
	ChunkSize        int
	MaxChunkRetries  int           // retries per chunk on timeout / network / server 112,220 (default 3)
	ChunkTimeout     time.Duration // initial per-chunk timeout (default 60s)
	ChunkTimeoutStep time.Duration // timeout escalation increment on timeout (default 15s)
	ChunkTimeoutCap  time.Duration // max escalated chunk timeout (default 120s)
	RetryDelay       time.Duration // base backoff delay for retryable errors (default 1s)
	SessionTTL       time.Duration // optional upload session validity window
}

// PhoneTransferManager implements the complete native state machine for:
//   - F-084: Phone-to-PC transfer (Transfer Sync V2 + V1 PullMobileMsg/GetCrossDB)
//   - F-085: PC backup/restore & PC-to-Mobile upload (GetBackupMsgInfo, DownloadPC, UploadBackupPC2Mobile)
//
// Invariant: No transfer request API is ever called unless ValidateReady() passes,
// proving receive, verify, decrypt, import, ACK, and cancel handlers are all bound.
type PhoneTransferManager struct {
	v1                    transferV1Progress
	v2                    transferV2Progress
	openV1                func(context.Context) (v1Reader, error)
	recoveryPending       bool
	recoveryChecked       bool
	recoveryFailed        bool
	retryCleanupOnConnect bool
	recoveredDocuments    *documentRecovery
	phoneResults          [2]*phoneResultRecord
	recoveryNotice        string
	interruptedAtMS       int64
	disposePending        bool
	disposeExpired        bool
	disposeReason         int // kept only during this process, like PC closedIds

	mu                   sync.Mutex
	selfID               model.ID
	rawUIN               model.ID
	rawUID               model.ID
	sendToMeID           model.ID
	pcName               string
	imei                 string
	stagingDir           string
	api                  TransferAPI
	store                TransferArchiveStore
	codec                TransferPackageCodec
	uploadChunkSize      int
	confirmTimeout       time.Duration
	receiveTimeout       time.Duration
	onSnapshotChange     func(TransferSnapshot)
	uiListener           func(TransferSnapshot)
	uiDirty              bool
	uiLastImportFrame    time.Time
	uiHistory            *transferHistoryUpdate
	uiStartPending       bool
	uiStartCancelled     bool
	uiStartGeneration    uint64
	uiStartCancel        context.CancelFunc
	uiPhoneSyncSource    phoneSyncSource
	uiPhoneSyncSourceSet bool
	loginHint            loginTransferHint
	uiRequestedMode      TransferMode

	// Active runtime session state
	mode                          TransferMode
	domain                        StorageDomain
	state                         TransferState
	sessionID                     string
	backupID                      string
	pubKeyEncoded                 string
	privKey                       *rsa.PrivateKey
	sessionAESKey                 []byte
	sync2IK                       ZProtoKeyPair
	sync2EK                       ZProtoKeyPair
	sync2SessionRec               []byte
	sync2DBType                   string
	sync2USSIdx                   int
	sync2RetryRound               int
	sync2RetryPartitions          int
	sync2Engine                   *ZProtoSyncEngine
	mobileStatus                  int
	mobileIdle                    bool
	mobileConfirmed               bool
	bypassConfirmed               bool
	waitLimit                     time.Time
	waitBatch                     time.Duration
	waitPaused                    time.Duration
	waitChanged                   chan struct{}
	lastControlEvent              string
	lastControlAt                 time.Time
	lastControlCode               string
	waitStarted                   time.Time
	waitDeadline                  time.Time
	requestStarted                time.Time
	crossDBPending                bool
	transferTrace                 []transferTraceEntry
	requestErrorCode              int
	downloadRetry, downloadStatus int
	bannerDismissed               bool
	lastWakeAt                    time.Time
	wakePending                   bool
	waitIdleSeen                  bool
	waitKeepSpent                 bool
	waitResumed                   bool
	waitSpent                     time.Duration
	waitActiveAt                  time.Time
	totalChunks                   int
	receivedBytes                 int64
	chunkBytes, chunkSize         int64
	previousChunks                int
	seenChunks                    map[int]string      // chunkIndex -> verified checksum
	v2Notices                     map[v2NoticeID]bool // this request only, never checkpointed
	duplicateChunks               int
	uploadedChunks                int
	importedMessages              int
	deduplicatedMsgs              int
	recallsApplied                int
	importedCommitted             bool
	ackSent                       bool
	errCode                       TransferErrorCode
	errDetail                     string

	activeCancel     context.CancelFunc
	workerActive     bool // includes preparation, terminal callbacks, and deferred cleanup
	cancelInProgress bool // remote cancellation can outlive its worker
	confirmCh        chan int
	batchCh          chan TransferChunkDescriptor
	batchErrCh       chan error
}

// NewPhoneTransferManager creates a transfer manager. Call ValidateReady() or
// start any flow to verify the full receive/verify/decrypt/import/ACK/cancel
// pipeline is wired.
func NewPhoneTransferManager(cfg PhoneTransferConfig) *PhoneTransferManager {
	chunkSize := cfg.UploadChunkSize
	if chunkSize <= 0 || chunkSize > MaxTransferChunkBytes {
		chunkSize = DefaultBackupUploadChunkLen
	}
	pcName := cfg.PCName
	if pcName == "" {
		pcName, _ = os.Hostname()
	}
	return &PhoneTransferManager{
		selfID:           cfg.SelfID,
		rawUIN:           cfg.RawUIN,
		sendToMeID:       cfg.SendToMeID,
		pcName:           pcName,
		imei:             cfg.IMEI,
		stagingDir:       cfg.StagingDir,
		api:              cfg.API,
		store:            cfg.Store,
		codec:            cfg.Codec,
		uploadChunkSize:  chunkSize,
		confirmTimeout:   cfg.ConfirmTimeout,
		receiveTimeout:   cfg.ReceiveTimeout,
		onSnapshotChange: cfg.OnSnapshotChange,
		state:            TransferIdle,
		domain:           DomainPhoneTransferPackage,
		seenChunks:       make(map[int]string),
	}
}

// RawUID returns the un-noised mobile UID reported by syncmsg_info metadata.
func (m *PhoneTransferManager) RawUID() model.ID {
	if m == nil {
		return ""
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.rawUID
}

// IsMobileIdle reports whether mobile signalled an idle/paused sync state.
func (m *PhoneTransferManager) IsMobileIdle() bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.mobileIdle && isActiveTransferState(m.state)
}

// BannerDismissed reports whether the user dismissed a terminal sync banner.
func (m *PhoneTransferManager) BannerDismissed() bool {
	if m == nil {
		return true
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.bannerDismissed
}

// SetBannerDismissed marks a completed/failed ConvList sync banner dismissed.
func (m *PhoneTransferManager) SetBannerDismissed(dismissed bool) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.bannerDismissed = dismissed
	m.mu.Unlock()
}

func (m *PhoneTransferManager) setUIListener(fn func(TransferSnapshot)) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.uiListener = fn
	m.mu.Unlock()
}

func (m *PhoneTransferManager) cancelForShutdown() {
	if m == nil {
		return
	}
	m.mu.Lock()
	cancelFn := m.activeCancel
	m.loginHint = loginTransferHint{}
	startCancel := m.uiStartCancel
	if !m.workerActive {
		m.zeroSessionSecretsLocked()
	}
	m.mu.Unlock()
	if cancelFn != nil {
		cancelFn()
	}
	if startCancel != nil {
		startCancel()
	}
}

// NewAccountPhoneTransferManager is a convenience constructor binding a live
// *zalo.Client and local encrypted *archive together.
//
// Integration hook for @sync-router-eng (sync.go, 2 lines):
//
//	mgr := NewAccountPhoneTransferManager(c, a)
//	c.Handle.OnSyncState(func(_ context.Context, ev event.SyncState) { mgr.HandleSyncState(ev); changed("") })
//
// Integration hook for @ui-scene-shell-eng (cloud.go/scene.go, 2 lines):
//
//	snap := mgr.Snapshot()
//	d.add("icon-outline-sync", "Chuyển dữ liệu điện thoại", snap.StatusLabel, func() { ... })
func NewAccountPhoneTransferManager(c *zalo.Client, a *archive) *PhoneTransferManager {
	if c == nil || a == nil {
		return NewPhoneTransferManager(PhoneTransferConfig{})
	}
	snap := c.Session()
	m := NewPhoneTransferManager(PhoneTransferConfig{
		SelfID:     c.SelfID(),
		RawUIN:     c.UIN(),
		SendToMeID: c.SendToMeID(),
		PCName:     snap.ComputerName,
		IMEI:       snap.IMEI,
		StagingDir: transferStagingRoot(a.dir),
		API:        NewZaloTransferAPI(c),
		Store:      newArchiveTransferStore(a),
		Codec:      DefaultTransferCodec{},
	})
	m.openV1 = newV1Reader
	return m
}

// BindClient registers Dispatcher.OnSyncState on c to forward WS sync/backup
// frames to this manager and returns an unsubscribe function.
func (m *PhoneTransferManager) BindClient(c *zalo.Client) func() {
	if m == nil || c == nil || c.Handle == nil {
		return func() {}
	}
	return c.Handle.OnSyncState(func(_ context.Context, ev event.SyncState) {
		m.HandleSyncState(ev)
	})
}

// HandleCloudUpdate inspects inbound WebSocket event.CloudUpdate frames
// (cmds 620, 621, 623) and routes any embedded transfer/backup control payloads
// into the state machine without mutating server cloud history state.
func (m *PhoneTransferManager) HandleCloudUpdate(ev event.CloudUpdate) {
	if m == nil || len(ev.Raw) == 0 {
		return
	}
	m.dispatchRawControlFrame(ev.Raw)
}

func (m *PhoneTransferManager) dispatchRawControlFrame(raw json.RawMessage) {
	cur := bytes.TrimSpace(raw)
	for depth := 0; depth < 3; depth++ {
		if len(cur) == 0 {
			return
		}
		if cur[0] == '"' {
			var encoded string
			if json.Unmarshal(cur, &encoded) != nil {
				return
			}
			cur = bytes.TrimSpace([]byte(encoded))
			continue
		}
		var batch struct {
			Controls []struct {
				Content json.RawMessage `json:"content"`
			} `json:"controls"`
			Act     string          `json:"act"`
			ActType string          `json:"act_type"`
			Data    json.RawMessage `json:"data"`
		}
		if json.Unmarshal(cur, &batch) != nil {
			return
		}
		if len(batch.Controls) > 0 {
			for _, item := range batch.Controls {
				if len(item.Content) > 0 {
					m.dispatchRawControlFrame(item.Content)
				}
			}
		}
		if batch.Act != "" || batch.ActType != "" {
			m.HandleControlEvent(batch.ActType, batch.Act, batch.Data)
			return
		}
		if len(batch.Controls) > 0 || len(batch.Data) == 0 {
			return
		}
		cur = bytes.TrimSpace(batch.Data)
	}
}

type networkTransferBinding struct {
	mgr    *PhoneTransferManager
	unbind func()
}

var phoneTransferBindings sync.Map // *network -> *networkTransferBinding

func init() {
	registerCloudHook(handleNetworkCloudUpdate)
	registerSyncStateHook(handleNetworkSyncState)
}

// existingPhoneTransferForNetwork returns an already-bound PhoneTransferManager
// for n without allocating or subscribing listeners on hot UI paint frames.
func existingPhoneTransferForNetwork(n *network) *PhoneTransferManager {
	if n == nil {
		return nil
	}
	if existing, ok := phoneTransferBindings.Load(n); ok {
		return existing.(*networkTransferBinding).mgr
	}
	return nil
}

// phoneTransferAvailableForNetwork reports whether PhoneTransferManager can be
// invoked for n (authenticated session with local encrypted archive, or an
// already-bound test manager).
func phoneTransferAvailableForNetwork(n *network) bool {
	if n == nil {
		return false
	}
	if existingPhoneTransferForNetwork(n) != nil {
		return true
	}
	return n.c != nil && n.currentArchive() != nil
}

// phoneTransferForNetwork returns (lazily creating & binding) the per-network
// PhoneTransferManager tied to n's authenticated Client and encrypted archive.
func phoneTransferForNetwork(n *network) *PhoneTransferManager {
	if n == nil {
		return nil
	}
	if existing, ok := phoneTransferBindings.Load(n); ok {
		return existing.(*networkTransferBinding).mgr
	}
	arch := n.currentArchive()
	if n.c == nil || arch == nil {
		return nil
	}
	// Bind the dynamic Cloud of Me thread before any V2 import classifies rows.
	// Login refresh normally does this first, but a manual transfer can be
	// opened before that refresh completes.
	if cloudID := cloudOfMeThreadID(n.c); cloudID != "" {
		arch.SetCloudThread(cloudID)
	}
	mgr := NewAccountPhoneTransferManager(n.c, arch)
	// Avoid double OnSyncState delivery when network.syncStates already dispatches
	// via syncStateHook -> handleNetworkSyncState.
	unbind := func() {}
	if n.syncStates == nil {
		unbind = mgr.BindClient(n.c)
	}
	binding := &networkTransferBinding{mgr: mgr, unbind: unbind}
	actual, loaded := phoneTransferBindings.LoadOrStore(n, binding)
	if loaded {
		unbind()
		return actual.(*networkTransferBinding).mgr
	}
	return mgr
}

// transferStatusSheetRef tracks the currently open live sync status modal on
// the UI thread so background progress updates refresh it in-place without
// reopening a sheet the user already minimized/closed.
var transferStatusSheetRef *deskSheet
var transferStatusSheetManager *PhoneTransferManager

// phoneTransferSummary returns a concise, jargon-free Vietnamese status
// subtitle for syncMenu and banner rendering without triggering network calls.
func phoneTransferSummary(n *network) string {
	mgr := existingPhoneTransferForNetwork(n)
	if mgr == nil {
		return "Đồng bộ tin nhắn từ điện thoại sang Zalo PC"
	}
	snap := mgr.presentationSnapshot()
	if snap.historyView != 0 {
		return snap.StatusLabel
	}
	if isActiveTransferState(snap.State) {
		if mgr.IsMobileIdle() {
			return "Đồng bộ đã tạm dừng"
		}
		if snap.ProgressPercent > 0 {
			return fmt.Sprintf("%s (%d%%)", snap.StatusLabel, snap.ProgressPercent)
		}
		return snap.StatusLabel
	}
	if snap.CanRetryAck {
		return "Đã cập nhật tin nhắn, chờ hoàn tất"
	}
	if snap.incompleteHistory() {
		return snap.StatusLabel
	}
	if snap.State == TransferCompleted && snap.ImportedMessages > 0 {
		return fmt.Sprintf("Đã đồng bộ %d tin nhắn từ điện thoại", snap.ImportedMessages)
	}
	if snap.State == TransferFailed && snap.ErrorCode != "" {
		return snap.StatusLabel
	}
	return "Đồng bộ tin nhắn từ điện thoại sang Zalo PC"
}

// phoneTransferMenu opens the clean, jargon-free Mobile Sync / Backup sheet.
// If a transfer or backup is already active, completed, or failed, it opens the
// live background status dialog directly so users can minimize ("Thu gọn"),
// retry ("Thử lại"), or stop with explicit confirmation ("Dừng đồng bộ").
func phoneTransferMenu() {
	if !phoneTransferAvailableForNetwork(online) {
		d := newSheet("Đồng bộ tin nhắn", syncMenu)
		d.add("icon-outline-sync", "Chưa khả dụng", "Cần đăng nhập với chế độ lưu lịch sử trên máy", nil)
		return
	}
	mgr := phoneTransferForNetwork(online)
	if mgr == nil {
		d := newSheet("Đồng bộ tin nhắn", syncMenu)
		d.add("icon-outline-sync", "Không thể khởi tạo đồng bộ tin nhắn", "", nil)
		return
	}
	snap := mgr.presentationSnapshot()
	if snap.State == TransferIdle && mgr.needsRecovery() {
		online.recoverPhoneTransfer(mgr)
		snap = mgr.presentationSnapshot()
	}
	if snap.RecoveryPending || snap.DisposePending || (isActiveTransferState(snap.State) || snap.CanRetryAck || snap.State == TransferCompleted || snap.State == TransferFailed) {
		openPhoneTransferStatusSheet(mgr)
		return
	}
	openPhoneProtocolSheet(mgr, phoneSyncManual)
}

func confirmPhoneTransferStop(mgr *PhoneTransferManager) {
	if mgr == nil {
		return
	}
	snap := mgr.presentationSnapshot()
	if snap.historyView != 0 {
		openPhoneTransferStatusSheet(mgr)
		return
	}
	title := "Dừng đồng bộ"
	body := "Bạn có chắc muốn dừng đồng bộ? Tin nhắn của bạn trên máy này có thể chưa được đầy đủ so với điện thoại."
	doneMsg := "Bạn đã dừng đồng bộ tin nhắn"
	if snap.Mode == ModePCBackupUpload {
		title = "Dừng sao lưu"
		body = "Bạn có chắc muốn dừng quá trình sao lưu tin nhắn hiện tại?"
		doneMsg = "Bạn đã dừng sao lưu tin nhắn"
	}
	confirm(title, body, func() {
		n := online
		bgBase := n.backgroundSyncContext()
		go func() {
			cancelCtx, stop := context.WithTimeout(bgBase, 10*time.Second)
			result, _ := mgr.Cancel(cancelCtx, "user_cancel")
			stop()
			mgr.SetBannerDismissed(true)
			applyDone := func() {
				if result.DisposePending {
					notice("Đã dừng trên máy tính. Chưa xác nhận đóng phiên với máy chủ.")
					if sheet != nil && sheet == transferStatusSheetRef {
						openPhoneTransferStatusSheet(mgr)
					}
					return
				}
				notice(doneMsg)
				if sheet != nil && sheet == transferStatusSheetRef {
					dismissSheet()
					transferStatusSheetRef = nil
				}
				wakeUI()
			}
			if n != nil && n.bgSyncActions != nil {
				n.postTransferCompletion(applyDone)
			} else {
				wakeUI()
			}
		}()
	})
}

func openPhoneTransferStatusSheet(mgr *PhoneTransferManager) {
	if mgr == nil {
		return
	}
	snap := mgr.presentationSnapshot()
	title := "Đồng bộ tin nhắn"
	if snap.Mode == ModePCBackupUpload {
		title = "Sao lưu tin nhắn"
	}
	// Pure observer sheet: closing via ×, Esc, outside click, tab switch, or
	// "Thu gọn" ONLY hides this sheet and NEVER cancels the background sync!
	d := sheet
	if d == nil || d != transferStatusSheetRef || transferStatusSheetManager != mgr {
		d = newSheet(title, nil)
	} else {
		d.title = title
		clear(d.rows)
		d.rows = d.rows[:0]
	}
	transferStatusSheetRef = d
	transferStatusSheetManager = mgr
	transferStatusNextTick = time.Time{}
	if isActiveTransferState(snap.State) && snap.WaitDeadlineMS > 0 {
		transferStatusNextTick = time.Now().Add(time.Second)
	}

	switch {
	case snap.historyView == transferViewPending:
		d.add("icon-outline-sync", snap.StatusLabel, "Đang mở tin nhắn đã lưu trên máy", nil)
		addTransferCounters(d, snap)
		d.add("Chevron_Down_24_Line", "Thu gọn", "Tiếp tục cập nhật khi đóng cửa sổ này", func() {
			transferStatusSheetRef = nil
			dismissSheet()
		})
	case snap.historyView == transferViewFailed:
		d.add("Warning_Circle_24_Line", snap.StatusLabel, "Dữ liệu đã lưu trên máy vẫn được giữ", nil)
		addTransferCounters(d, snap)
		d.add("icon-outline-sync", "Tải lại", "Cập nhật lịch sử trò chuyện", func() {
			retryTransferredView(online, mgr)
		})
	case snap.RecoveryPending:
		d.add("icon-outline-sync", "Đang kiểm tra lần đồng bộ trước", "Đang đọc trạng thái đã lưu trên máy", nil)
	case snap.ErrorCode == TransferErrRecoveryRead:
		d.add("Warning_Circle_24_Line", "Chưa kiểm tra được phiên cũ", snap.StatusLabel, nil)
		d.add("icon-outline-sync", "Kiểm tra lại", "Đọc lại trạng thái trong kho tin nhắn", func() { online.recoverPhoneTransfer(mgr) })
	case isActiveTransferState(snap.State):
		headline, detail, _ := transferActivityText(snap, mgr.IsMobileIdle())
		d.add("icon-outline-sync", headline, detail, nil)
		d.rows[0].progressPercent = transferBarPercent(snap)
		addTransferCounters(d, snap)
		addTransferTraceButton(d, mgr, snap)
		d.add("Chevron_Down_24_Line", "Thu gọn", "Đồng bộ vẫn tiếp tục khi đóng cửa sổ này", func() {
			transferStatusSheetRef = nil
			dismissSheet()
		})
		stopLabel := "Dừng đồng bộ"
		if snap.Mode == ModePCBackupUpload {
			stopLabel = "Dừng sao lưu"
		}
		d.add("Close_24_Line", stopLabel, "Hủy quá trình hiện tại", func() {
			confirmPhoneTransferStop(mgr)
		})

	case snap.CanRetryAck:
		d.add("icon-outline-sync", "Đã cập nhật tin nhắn, đang chờ hoàn tất", "Bấm bên dưới để hoàn tất phiên đồng bộ", nil)
		d.add("icon-outline-sync", "Hoàn tất đồng bộ", "Gửi xác nhận hoàn tất tới máy chủ", func() {
			n := online
			if existingPhoneTransferForNetwork(n) != mgr || !mgr.presentationSnapshot().CanRetryAck {
				return
			}
			bgBase := n.backgroundSyncContext()
			view := mgr.beginHistoryUpdate(n)
			go func() {
				reqCtx, stop := context.WithTimeout(bgBase, 30*time.Second)
				_, err := mgr.RetryPendingACK(reqCtx)
				stop()
				finish := func() {
					showResult := func(refreshErr error) {
						if !mgr.finishHistoryUpdate(view, refreshErr) {
							return
						}
						if err != nil {
							notice("Chưa thể hoàn tất đồng bộ. Vui lòng thử lại.")
						} else if refreshErr != nil {
							notice(transferHistoryWarning)
						} else {
							notice(mgr.Snapshot().StatusLabel)
						}
						if sheet != nil && sheet == transferStatusSheetRef && transferStatusSheetManager == mgr {
							openPhoneTransferStatusSheet(mgr)
						}
						wakeUI()
					}
					if err == nil && n != nil {
						n.refreshPhoneHistory(mgr, false, showResult)
						return
					}
					showResult(nil)
				}
				if n != nil && n.bgSyncActions != nil {
					n.postTransferCompletion(finish)
				} else {
					wakeUI()
				}
			}()
		})

	case snap.State == TransferCompleted:
		doneTitle := "Đồng bộ tin nhắn thành công"
		doneDesc := "Tin nhắn của bạn đã được đồng bộ với điện thoại."
		icon := "Check_Circle_24_Filled"
		if snap.Mode == ModePCBackupUpload {
			doneTitle = "Sao lưu tin nhắn thành công"
			doneDesc = "Bản sao lưu tin nhắn trên máy tính đã sẵn sàng để khôi phục trên điện thoại."
		} else if snap.Mode == ModePhoneTransferV1 && snap.V1.Rejected > 0 {
			icon = "Info_24_Line"
			doneTitle = "Đã đồng bộ các tin nhắn đọc được"
			doneDesc = "Không đọc được " + groupedCount(snap.V1.Rejected) + " tin có tệp đính kèm."
		} else if snap.Mode == ModePhoneTransferV2 && snap.V2.partial() {
			icon, doneTitle = "Info_24_Line", snap.StatusLabel
			doneDesc = "Đã lưu " + groupedCount(snap.ImportedMessages) + " tin nhắn từ điện thoại."
		} else if snap.ImportedMessages > 0 {
			doneDesc = "Đã lưu " + groupedCount(snap.ImportedMessages) + " tin nhắn từ điện thoại."
		}
		d.add(icon, doneTitle, doneDesc, nil)
		addTransferCounters(d, snap)
		addTransferTraceButton(d, mgr, snap)
		d.add("Backup_24_Line", "Đồng bộ từ điện thoại", "Chọn Tự động, V1 hoặc V2", func() { openPhoneProtocolSheet(mgr, phoneSyncManual) })
		d.add("Close_24_Line", "Đóng", "", func() {
			mgr.SetBannerDismissed(true)
			transferStatusSheetRef = nil
			dismissSheet()
		})

	case snap.State == TransferFailed || snap.DisposePending:
		// Render friendly Vietnamese error ONCE — NEVER duplicate across both d.status and row detail!
		errHeadline := "Đồng bộ không thành công"
		retryAction := "Thử lại"
		retryDetail := "Bắt đầu lại quá trình đồng bộ tin nhắn"
		retryFn := func() {
			mgr.mu.Lock()
			requested := mgr.uiRequestedMode
			mgr.mu.Unlock()
			src := mgr.phoneSyncRetrySource()
			if src == phoneSyncAuto {
				src = phoneSyncManual
			}
			startBackgroundPhoneTransferFrom(mgr, requested, src)
		}
		if snap.ErrorCode == TransferErrResultNotSaved && snap.AckSent && phoneResultSlot(snap.Mode) >= 0 {
			errHeadline = "Chưa lưu được kết quả đồng bộ"
			retryDetail = "Lưu lại kết quả trên máy tính"
			retryFn = func() { online.recoverPhoneTransfer(mgr) }
		} else if snap.State == TransferCancelled {
			errHeadline = "Đã dừng trên máy tính"
		} else if snap.Mode == ModePCBackupUpload {
			errHeadline = "Sao lưu không thành công"
			retryDetail = "Thử tạo lại bản sao lưu tin nhắn"
			retryFn = func() { showBackupConfirmation(mgr) }
		} else if snap.Mode == ModePhoneTransferV1 && (snap.ErrorCode == TransferErrV1Format || snap.ErrorCode == TransferErrDecryptFailed) && mgr.canOfferPhoneV2() {
			retryAction = "Thử đồng bộ V2"
			retryDetail = "Yêu cầu điện thoại gửi lại theo từng cuộc trò chuyện"
			retryFn = func() { startBackgroundPhoneTransferFrom(mgr, ModePhoneTransferV2, phoneSyncManual) }
		}
		d.add("Warning_Circle_24_Line", errHeadline, snap.StatusLabel, nil)
		addTransferCounters(d, snap)
		if snap.DisposePending || snap.DisposeExpired || snap.ErrorCode == TransferErrInterrupted || snap.ErrorCode == TransferErrSessionClose {
			title := "Lần đồng bộ trước"
			if snap.InterruptedAtMS > 0 {
				title += " · " + time.UnixMilli(snap.InterruptedAtMS).Format("02/01 15:04:05")
			}
			if snap.DisposePending {
				d.add("icon-outline-sync", title, "Chưa xác nhận đóng phiên cũ · Kiểm tra lại", func() { online.recoverPhoneTransfer(mgr) })
			} else if snap.DisposeExpired {
				d.add("Info_24_Line", title, "Bản ghi đã hết hạn, không gửi lại lệnh đóng", nil)
			} else {
				d.add("Info_24_Line", title, "Máy chủ đã xác nhận đóng phiên cũ", nil)
			}
		}
		addTransferTraceButton(d, mgr, snap)
		if !snap.DisposePending {
			d.add("icon-outline-sync", retryAction, retryDetail, retryFn)
		}
		if !snap.DisposePending && snap.Mode != ModePCBackupUpload {
			d.add("Backup_24_Line", "Chọn phiên bản", "Tự động, V1 hoặc V2", func() { openPhoneProtocolSheet(mgr, phoneSyncManual) })
		}
		d.add("Close_24_Line", "Đóng", "", func() {
			mgr.SetBannerDismissed(true)
			transferStatusSheetRef = nil
			dismissSheet()
		})

	default:
		d.add("Backup_24_Line", "Đồng bộ tin nhắn", "Đồng bộ tin nhắn từ điện thoại sang Zalo PC", func() {
			openPhoneProtocolSheet(mgr, phoneSyncManual)
		})
		if currentPhonePolicy().BackupEnabled {
			d.add("CloudUpload_24_Line", "Sao lưu tin nhắn", "Tạo bản sao lưu tin nhắn văn bản trên Zalo PC để khôi phục trên điện thoại", func() { showBackupConfirmation(mgr) })
		}
	}
}

func bindBackgroundTransferUIListener(n *network, mgr *PhoneTransferManager) {
	if mgr == nil {
		return
	}
	mgr.setUIListener(func(s TransferSnapshot) {
		mgr.mu.Lock()
		// During a backlog each chunk emits several intermediate states.
		// Keep I/O and UI cadence independent. Waiting, retry, mobile idle
		// and terminal changes must always be observable immediately.
		streaming := s.Mode == ModePhoneTransferV2 && s.WaitDeadlineMS == 0 && !mgr.mobileIdle && s.ReceivedChunks > 0 && (s.State == TransferReceiving || s.State == TransferVerifying || s.State == TransferDecrypting || s.State == TransferImporting)
		if streaming {
			now := time.Now()
			if now.Sub(mgr.uiLastImportFrame) < 100*time.Millisecond {
				mgr.mu.Unlock()
				return
			}
			mgr.uiLastImportFrame = now
		} else {
			mgr.uiLastImportFrame = time.Time{}
		}
		wake := !mgr.uiDirty
		mgr.uiDirty = true
		mgr.mu.Unlock()
		if wake {
			wakeUI()
		}
	})
}

// startBackgroundPhoneTransfer starts Phone->PC sync on the app-session
// background context (online.bgSyncCtx / online.ctx) so closing or minimizing
// the modal NEVER cancels the sync.
func startBackgroundPhoneTransfer(mgr *PhoneTransferManager, mode TransferMode) bool {
	return startBackgroundPhoneTransferFrom(mgr, mode, phoneSyncManual)
}

func startBackgroundPhoneTransferFrom(mgr *PhoneTransferManager, mode TransferMode, source phoneSyncSource) bool {
	return startPhoneTransferWithHint(mgr, mode, source, loginTransferHint{})
}

func startPhoneTransferWithHint(mgr *PhoneTransferManager, mode TransferMode, source phoneSyncSource, hint loginTransferHint) bool {
	if mgr == nil {
		return false
	}
	if mode == "" {
		mode = ModePhoneTransferAutomatic
	}
	snap := mgr.presentationSnapshot()
	if isActiveTransferState(snap.State) || snap.CanRetryAck {
		if snap.Mode == ModePCBackupUpload {
			notice("Không thể thực hiện do đang sao lưu hoặc đồng bộ tin nhắn")
		}
		openPhoneTransferStatusSheet(mgr)
		return false
	}
	n := online
	bgBase := n.backgroundSyncContext()
	bindBackgroundTransferUIListener(n, mgr)
	startCtx, startGeneration, reserved := mgr.reserveTransferStart(bgBase, mode)
	if !reserved {
		openPhoneTransferStatusSheet(mgr)
		return false
	}
	mgr.mu.Lock()
	mgr.uiRequestedMode = mode
	mgr.uiPhoneSyncSource = source
	mgr.uiPhoneSyncSourceSet = true
	mgr.mu.Unlock()
	view := mgr.beginHistoryUpdate(n)
	go func() {
		// The session owns cancellation. Each confirm, batch and download has
		// its own deadline. A total cutoff could interrupt a healthy import.
		bgCtx := startCtx
		effectiveMode := mode
		var snap TransferSnapshot
		var err error
		if liveAPI, ok := mgr.api.(*zaloTransferAPI); ok && mode != ModePhoneTransferAutomatic {
			effectiveMode, err = liveAPI.resolveRequestedMode(bgCtx, source, mode)
		} else if mode == ModePhoneTransferAutomatic {
			resolver, ok := mgr.api.(phoneTransferModeResolver)
			if !ok {
				err = &TransferError{Code: TransferErrSyncConfigUnavailable, Message: "sync transport cannot resolve feature configuration"}
			} else {
				effectiveMode, err = resolver.ResolvePhoneTransferMode(bgCtx, source)
			}
		}
		if err != nil {
			snap, err = mgr.failIdle(err)
		} else {
			snap, err = mgr.RunPhoneTransfer(bgCtx, PhoneTransferOptions{Mode: effectiveMode, TempKey: hint.key})
		}
		mgr.finishTransferStart(startGeneration)
		snap = mgr.Snapshot()
		finish := func() {
			// Each imported chunk and its checkpoint commit together. A
			// timeout or missing final ACK must not hide those durable rows.
			showResult := func(refreshErr error) {
				if !mgr.finishHistoryUpdate(view, refreshErr) {
					return
				}
				if refreshErr != nil {
					notice(transferHistoryWarning)
				} else if err == nil {
					notice(snap.StatusLabel)
				} else if !errors.Is(err, ErrTransferCancelled) && !errors.Is(err, context.Canceled) && snap.State != TransferCancelled {
					notice(snap.StatusLabel)
				}
				if sheet != nil && sheet == transferStatusSheetRef && transferStatusSheetManager == mgr {
					openPhoneTransferStatusSheet(mgr)
				}
				wakeUI()
			}
			if err == nil || snap.ImportedMessages > 0 || snap.RecallsApplied > 0 {
				n.refreshPhoneHistory(mgr, false, showResult)
				return
			}
			showResult(nil)
		}
		if n != nil && n.bgSyncActions != nil {
			n.postTransferCompletion(finish)
		} else {
			wakeUI()
		}
	}()
	openPhoneTransferStatusSheet(mgr)
	return true
}

// startBackgroundPCBackupUpload starts PC->Mobile backup on the app-session
// background context so closing or minimizing the modal NEVER cancels backup.
func startBackgroundPCBackupUpload(mgr *PhoneTransferManager) bool {
	if mgr == nil {
		return false
	}
	snap := mgr.presentationSnapshot()
	if isActiveTransferState(snap.State) || snap.CanRetryAck {
		if snap.Mode != ModePCBackupUpload {
			notice("Không thể thực hiện do đang sao lưu hoặc đồng bộ tin nhắn")
		}
		openPhoneTransferStatusSheet(mgr)
		return false
	}
	n := online
	bgBase := n.backgroundSyncContext()
	bindBackgroundTransferUIListener(n, mgr)
	startCtx, startGeneration, reserved := mgr.reserveTransferStart(bgBase, ModePCBackupUpload)
	if !reserved {
		openPhoneTransferStatusSheet(mgr)
		return false
	}
	go func() {
		bgCtx, stop := context.WithTimeout(startCtx, 15*time.Minute)
		defer stop()
		snap, err := mgr.RunPCBackupUpload(bgCtx, PCBackupUploadOptions{Resume: true})
		mgr.finishTransferStart(startGeneration)
		snap = mgr.Snapshot()
		finish := func() {
			if err == nil {
				notice("Sao lưu tin nhắn thành công")
			} else if !errors.Is(err, ErrTransferCancelled) && !errors.Is(err, context.Canceled) && snap.State != TransferCancelled {
				notice(snap.StatusLabel)
			}
			if sheet != nil && sheet == transferStatusSheetRef {
				openPhoneTransferStatusSheet(mgr)
			}
			wakeUI()
		}
		if n != nil && n.bgSyncActions != nil {
			n.postTransferCompletion(finish)
		} else {
			wakeUI()
		}
	}()
	openPhoneTransferStatusSheet(mgr)
	return true
}

func runPhoneTransferSheet(mgr *PhoneTransferManager, mode TransferMode) {
	startBackgroundPhoneTransfer(mgr, mode)
}

func runPCBackupUploadSheet(mgr *PhoneTransferManager) {
	showBackupConfirmation(mgr)
}

// releasePhoneTransferForNetwork detaches listeners, stops any active
// background transfer for the closing session, and drops the cached manager.
func releasePhoneTransferForNetwork(n *network) {
	if n == nil {
		return
	}
	if v, ok := phoneTransferBindings.LoadAndDelete(n); ok {
		b := v.(*networkTransferBinding)
		if b.unbind != nil {
			b.unbind()
		}
		if b.mgr != nil {
			b.mgr.setUIListener(nil)
			b.mgr.cancelForShutdown()
		}
	}
}

func handleNetworkCloudUpdate(n *network, ev event.CloudUpdate) {
	if mgr := phoneTransferForNetwork(n); mgr != nil {
		mgr.HandleCloudUpdate(ev)
	}
}

// handleNetworkSyncState routes live CORE-0198 Dispatcher.OnSyncState events
// from sync.go into the network's PhoneTransferManager.
func handleNetworkSyncState(n *network, ev event.SyncState) {
	if mgr := phoneTransferForNetwork(n); mgr != nil {
		mgr.HandleSyncState(ev)
		return
	}
	if n != nil && n == online && !n.closed.Load() && n.c != nil && ev.ActType == "transfer_msg" && ev.Action == "transfer_after_login" {
		payload := ev.Data
		if len(payload) == 0 {
			payload = ev.Raw
		}
		if h := parseLoginTransfer(payload, n.c.Session().IMEI, ev.TimestampMS, time.Now()); h.key != "" {
			notice("Cần đăng nhập với chế độ lưu lịch sử trên máy để đồng bộ từ điện thoại")
		}
	}
}

// ValidateReady enforces the G5 safety invariant: never trigger any transfer or
// backup request unless account identity, API transport, local archive binding,
// crypto/checksum verifier, staging workspace, and ACK/cancel handling are wired.
func (m *PhoneTransferManager) ValidateReady() error {
	if m == nil {
		return &TransferError{Code: TransferErrPipelineIncomplete, Message: "nil transfer manager", Err: ErrTransferPipelineIncomplete}
	}
	if m.selfID.IsEmpty() || m.selfID == "0" {
		return &TransferError{Code: TransferErrPipelineIncomplete, Message: "missing authenticated account ID", Err: ErrTransferPipelineIncomplete}
	}
	if m.api == nil {
		return &TransferError{Code: TransferErrPipelineIncomplete, Message: "missing TransferAPI transport", Err: ErrTransferPipelineIncomplete}
	}
	if m.store == nil {
		return &TransferError{Code: TransferErrPipelineIncomplete, Message: "missing local encrypted archive importer", Err: ErrTransferPipelineIncomplete}
	}
	if m.codec == nil {
		return &TransferError{Code: TransferErrPipelineIncomplete, Message: "missing checksum/decrypt codec", Err: ErrTransferPipelineIncomplete}
	}
	if strings.TrimSpace(m.stagingDir) == "" {
		return &TransferError{Code: TransferErrPipelineIncomplete, Message: "missing isolated staging directory", Err: ErrTransferPipelineIncomplete}
	}
	if err := m.store.VerifyAccount(m.selfID); err != nil {
		return err
	}
	return nil
}

// StorageDomains returns the five clearly separated storage/sync domains for
// this manager's account.
func (m *PhoneTransferManager) StorageDomains(a *archive) []StorageDomainInfo {
	m.mu.Lock()
	self, sendToMe := m.selfID, m.sendToMeID
	m.mu.Unlock()
	return DescribeStorageDomains(self, sendToMe, a)
}

// Snapshot returns an immutable view of the current transfer/backup state.
func (m *PhoneTransferManager) Snapshot() TransferSnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.snapshotLocked()
}

func (m *PhoneTransferManager) snapshotLocked() TransferSnapshot {
	if m.recoveryPending {
		return TransferSnapshot{Mode: m.mode, State: TransferInspecting, RecoveryPending: true, StatusLabel: "Đang kiểm tra lần đồng bộ trước"}
	}
	if m.recoveryFailed {
		return TransferSnapshot{Mode: m.mode, State: TransferFailed, ErrorCode: TransferErrRecoveryRead, StatusLabel: transferFriendlyError(TransferErrRecoveryRead)}
	}
	if m.uiStartPending && !m.uiStartCancelled && !isActiveTransferState(m.state) {
		return TransferSnapshot{Mode: m.mode, Domain: m.domain, State: TransferInspecting,
			AccountID: m.selfID, StatusLabel: transferStatusLabel(TransferInspecting, TransferErrNone), CanCancel: true}
	}
	progress := 0
	switch m.state {
	case TransferCompleted:
		if !incompletePhoneHistory(m.mode, m.v1, m.v2) {
			progress = 100
		}
	case TransferUploading:
		if m.totalChunks > 0 {
			progress = min(99, (m.uploadedChunks*100)/m.totalChunks)
		}
	case TransferReceiving, TransferVerifying, TransferDecrypting, TransferImporting:
		// A V2 request covers only one set of conversations, not the entire run.
		if m.mode != ModePhoneTransferV2 && m.totalChunks > 0 && len(m.seenChunks) < m.totalChunks {
			progress = (len(m.seenChunks) * 100) / m.totalChunks
		}
	}
	active := isActiveTransferState(m.state)
	total := m.totalChunks
	previous := 0
	if m.mode == ModePhoneTransferV2 {
		previous = m.previousChunks
		if m.state == TransferCompleted {
			total += previous
		} else {
			total = 0
		}
	}
	return TransferSnapshot{
		V2:              m.v2,
		V1:              m.v1,
		Mode:            m.mode,
		Domain:          m.domain,
		State:           m.state,
		AccountID:       m.selfID,
		SessionID:       m.sessionID,
		BackupID:        m.backupID,
		InterruptedAtMS: m.interruptedAtMS, DisposePending: m.disposePending, DisposeExpired: m.disposeExpired,
		RetryRound: m.sync2RetryRound, RetryPartitions: m.sync2RetryPartitions,
		ProgressPercent: progress,
		ReceivedBytes:   m.receivedBytes + m.chunkBytes,
		ChunkBytes:      m.chunkBytes, ChunkSize: m.chunkSize,
		ReceivedChunks:    previous + len(m.seenChunks),
		DuplicateChunks:   m.duplicateChunks,
		TotalChunks:       total,
		UploadedChunks:    m.uploadedChunks,
		ImportedMessages:  m.importedMessages,
		DeduplicatedMsgs:  m.deduplicatedMsgs,
		RecallsApplied:    m.recallsApplied,
		ImportedCommitted: m.importedCommitted,
		AckSent:           m.ackSent,
		MobileStatus:      m.mobileStatus,
		MobileConfirmed:   m.mobileConfirmed,
		BypassConfirmed:   m.bypassConfirmed,
		LastControlEvent:  m.lastControlEvent,
		LastControlAtMS:   transferMillis(m.lastControlAt),
		LastControlCode:   m.lastControlCode,
		WaitStartedMS:     transferMillis(m.waitStarted),
		WaitDeadlineMS:    transferMillis(m.waitDeadline),
		CrossDBPending:    m.crossDBPending,
		StatusLabel:       m.transferLabelLocked(),
		DownloadRetry:     m.downloadRetry, DownloadStatus: m.downloadStatus,
		ErrorCode:   m.errCode,
		ErrorDetail: m.errDetail,
		FailureStep: transferFailureStep(m.errDetail),
		CanStart:    !active && !m.workerActive && !m.cancelInProgress && !m.disposePending && m.state != TransferAckPending,
		CanCancel:   active,
		CanRetryAck: !m.workerActive && !m.cancelInProgress && m.state == TransferAckPending && m.importedCommitted && !m.ackSent,
	}
}

func isActiveTransferState(st TransferState) bool {
	switch st {
	case TransferInspecting, TransferRequesting, TransferWaitingConfirm,
		TransferReceiving, TransferVerifying, TransferDecrypting,
		TransferImporting, TransferAcking, TransferUploading, TransferCancelling:
		return true
	}
	return false
}

func transferFriendlyError(code TransferErrorCode) string {
	switch code {
	case TransferErrMobileRejected:
		return "Bạn đã từ chối yêu cầu đồng bộ trên điện thoại"
	case TransferErrMobileBusy:
		return "Điện thoại đang bận đồng bộ hoặc sao lưu dữ liệu. Hãy thử lại sau."
	case TransferErrPCLowStorage:
		return "Máy tính sắp hết dung lượng. Hãy giải phóng dung lượng rồi thử lại."
	case TransferErrMobileLowStorage:
		return "Giải phóng một ít dung lượng trên điện thoại của bạn và thử lại"
	case TransferErrMobileLogout:
		return "Tài khoản trên điện thoại đã đăng xuất trong quá trình đồng bộ"
	case TransferErrPartial:
		return "Lần đồng bộ chưa hoàn tất. Hãy đồng bộ lại để tải phần còn thiếu."
	case TransferErrServerRejected:
		return "Máy chủ từ chối yêu cầu V2 (WS 590)"
	case TransferErrSessionClose:
		return "Chưa đóng được phiên V2. Các tin đã lưu vẫn được giữ."
	case TransferErrCheckpoint:
		return "Không lưu được phiên trên máy tính. Chưa gửi yêu cầu đến điện thoại."
	case TransferErrResultNotSaved:
		return "Tin nhắn đã lưu và máy chủ đã xác nhận. Không ghi được kết quả đồng bộ trên máy tính."
	case TransferErrNetwork:
		return "Hãy kiểm tra kết nối mạng và thử lại"
	case TransferErrConfirmTimeout:
		return "Chưa nhận được xác nhận. Hãy mở Zalo trên điện thoại và thử lại."
	case TransferErrReceiveTimeout:
		return "Đã hết thời gian chờ gói dữ liệu từ điện thoại."
	case TransferErrV1Format:
		return "Đã nhận gói V1 nhưng máy này chưa hỗ trợ định dạng đó. Hãy chọn V2."
	case TransferErrDecryptFailed:
		return "Không mở được gói tin nhắn. Hãy yêu cầu điện thoại gửi lại."
	case TransferErrChecksumMismatch, TransferErrChunkConflict:
		return "Dữ liệu nhận được bị lỗi hoặc không khớp. Hãy thử lại."
	case TransferErrImportRollback:
		return "Không lưu được tin nhắn. Hãy kiểm tra dung lượng trên máy."
	case TransferErrPayloadInvalid:
		return "Gói dữ liệu nhận được không hợp lệ. Hãy thử đồng bộ lại."
	case TransferErrCancelled:
		return "Bạn đã dừng đồng bộ tin nhắn"
	case TransferErrRecoveryRead:
		return "Không đọc được trạng thái đồng bộ đã lưu trên máy."
	case TransferErrInterrupted:
		return "Ứng dụng đã đóng giữa phiên đồng bộ. Cần yêu cầu lại từ điện thoại."
	case TransferErrAlreadyRunning:
		return "Không thể thực hiện do đang sao lưu hoặc đồng bộ tin nhắn"
	case TransferErrSizeLimit:
		return "Dữ liệu đồng bộ vượt quá giới hạn cho phép. Vui lòng thử lại."
	case TransferErrFeatureDisabled:
		return "Tài khoản này chưa được bật đồng bộ tin nhắn cho thao tác hiện tại"
	case TransferErrSyncConfigUnavailable:
		return "Chưa tải được cấu hình đồng bộ. Vui lòng kiểm tra kết nối và thử lại."
	default:
		return "Đã xảy ra lỗi trong quá trình đồng bộ. Vui lòng thử lại."
	}
}

func transferStatusLabel(st TransferState, code TransferErrorCode) string {
	switch st {
	case TransferIdle:
		return "Sẵn sàng"
	case TransferInspecting:
		return "Đang chuẩn bị đồng bộ tin nhắn..."
	case TransferNoBackup:
		return "Chưa có bản sao lưu trên máy chủ"
	case TransferRequesting:
		return "Đang gửi yêu cầu đồng bộ..."
	case TransferWaitingConfirm:
		return "Đang chờ xác nhận trên điện thoại"
	case TransferReceiving:
		return "Đang đồng bộ tin nhắn..."
	case TransferVerifying:
		return "Đang kiểm tra dữ liệu đồng bộ..."
	case TransferDecrypting:
		return "Đang xử lý dữ liệu đồng bộ..."
	case TransferImporting:
		return "Đang cập nhật tin nhắn..."
	case TransferAcking:
		return "Đang hoàn tất đồng bộ..."
	case TransferAckPending:
		return "Đã cập nhật tin nhắn, đang chờ hoàn tất"
	case TransferUploading:
		return "Đang sao lưu tin nhắn..."
	case TransferCompleted:
		return "Đồng bộ tin nhắn thành công"
	case TransferCancelling:
		return "Đang dừng đồng bộ..."
	case TransferCancelled:
		return "Bạn đã dừng đồng bộ tin nhắn"
	case TransferFailed:
		return transferFriendlyError(code)
	default:
		return "Đang đồng bộ tin nhắn..."
	}
}

func (m *PhoneTransferManager) setStateLocked(st TransferState, code TransferErrorCode, detail string) {
	m.state = st
	m.errCode = code
	m.errDetail = detail
}

func (m *PhoneTransferManager) emitSnapshot() {
	m.mu.Lock()
	cb := m.onSnapshotChange
	uiCb := m.uiListener
	snap := m.snapshotLocked()
	m.mu.Unlock()
	phoneDiagnosticSnapshot(snap)
	if cb != nil {
		cb(snap)
	}
	if uiCb != nil {
		uiCb(snap)
	}
}

// persistRuntimeCheckpoint records the non-secret session identity while a
// transfer is active. Ephemeral private keys are never written. If the process
// exits, the next login can dispose the orphaned server session instead of
// leaving the phone waiting against a PC that no longer exists.
func (m *PhoneTransferManager) persistRuntimeCheckpoint() error {
	if m == nil || m.store == nil {
		return ErrTransferPipelineIncomplete
	}
	m.mu.Lock()
	if m.mode == ModePCBackupRestore || m.mode == ModePCBackupUpload || m.sessionID == "" {
		m.mu.Unlock()
		return nil
	}
	cp := m.buildCheckpointLocked()
	m.mu.Unlock()
	return m.store.WriteTransferCheckpoint(transferStatePrefKey, cp)
}

// InspectBackupInfo calls CloudService.GetBackupMsgInfo (CORE-0147) and parses
// backup availability without mutating local history. Distinguishes empty/no
// backup from transport/server error.
//
// Upstream note (main-startup.js@692154): mobile backup responses may report
// Mobile's un-noised rawUid (~9-10 digits) in `uid` rather than PC-noised selfID
// (18-19 digits). Never reject rawUid != selfID; record it as RawUID metadata.
func (m *PhoneTransferManager) InspectBackupInfo(ctx context.Context) (BackupMsgInfo, error) {
	if err := m.ValidateReady(); err != nil {
		return BackupMsgInfo{}, err
	}
	raw, err := m.api.GetBackupMsgInfo(ctx)
	if err != nil {
		return BackupMsgInfo{}, &TransferError{Code: TransferErrNetwork, Message: "GetBackupMsgInfo failed", Err: err}
	}
	info, err := ParseBackupMsgInfo(raw)
	if err != nil {
		return BackupMsgInfo{}, &TransferError{Code: TransferErrPayloadInvalid, Message: "invalid GetBackupMsgInfo payload", Err: err}
	}
	if !info.AccountID.IsEmpty() {
		info.RawUID = info.AccountID
		if info.AccountID != m.selfID {
			m.mu.Lock()
			if m.rawUID.IsEmpty() {
				m.rawUID = info.AccountID
			}
			m.mu.Unlock()
		}
	}
	return info, nil
}

// LookupCloudMessagePath queries CloudService.GetPath (CORE-0150) strictly in
// DomainServerCloudHistory; never mutates phone-transfer or PC-backup state.
func (m *PhoneTransferManager) LookupCloudMessagePath(ctx context.Context, groupID model.ID, globalMsgID string, count int) (json.RawMessage, error) {
	if err := m.ValidateReady(); err != nil {
		return nil, err
	}
	if !validID(model.ID(groupID.StripGroupPrefix())) {
		return nil, &TransferError{Code: TransferErrPayloadInvalid, Message: "invalid group ID for cloud path lookup"}
	}
	if count <= 0 || count > 100 {
		count = 50
	}
	return m.api.GetCloudPath(ctx, map[string]any{
		"groupId":     groupID.StripGroupPrefix(),
		"globalMsgId": globalMsgID,
		"count":       count,
	})
}

// MultiGetCloudThreads queries CloudService.MultiGet (CORE-0152) strictly in
// DomainServerCloudHistory for batch cloud history metadata without touching
// phone-transfer or PC-backup packages.
func (m *PhoneTransferManager) MultiGetCloudThreads(ctx context.Context, groupIDs []model.ID, retry int) (json.RawMessage, error) {
	if err := m.ValidateReady(); err != nil {
		return nil, err
	}
	clean := make([]string, 0, len(groupIDs))
	for _, id := range groupIDs {
		raw := id.StripGroupPrefix()
		if validID(model.ID(raw)) {
			clean = append(clean, raw)
		}
	}
	if len(clean) == 0 {
		return nil, &TransferError{Code: TransferErrPayloadInvalid, Message: "no valid group IDs for MultiGet"}
	}
	if retry < 0 {
		retry = 0
	}
	return m.api.MultiGetCloud(ctx, map[string]any{
		"groupIds": clean,
		"nretry":   retry,
	})
}

// ParseBackupMsgInfo normalizes upstream /api/message/get_backupmsginfo payloads.
func ParseBackupMsgInfo(raw json.RawMessage) (BackupMsgInfo, error) {
	var info BackupMsgInfo
	info.Raw = append(json.RawMessage(nil), raw...)
	obj := decodeObject(raw)
	trimmed := bytes.TrimSpace(obj)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) || bytes.Equal(trimmed, []byte("{}")) {
		return info, nil
	}
	var wire struct {
		UID            model.ID        `json:"uid"`
		UserID         model.ID        `json:"userId"`
		BackupID       string          `json:"bkid"`
		SyncSession    string          `json:"sync_session"`
		SyncSessionAlt string          `json:"syncSession"`
		FileName       string          `json:"file_name"`
		FileNameAlt    string          `json:"fileName"`
		URL            string          `json:"url"`
		URLAlt         string          `json:"download_url"`
		Checksum       string          `json:"checksum"`
		ChecksumCode   string          `json:"checksum_code"`
		Size           int64           `json:"size"`
		MsgCount       int             `json:"msg_count"`
		ThreadCount    int             `json:"thread_count"`
		Format         int             `json:"db_format"`
		EncryptedKey   string          `json:"encrypted_key"`
		UpdatedAt      int64           `json:"updated_time"`
		CreatedAt      int64           `json:"created_time"`
		ExpiredAt      int64           `json:"expired_time"`
		PCDeviceName   string          `json:"pc_device_name"`
		HasBackup      *bool           `json:"has_backup"`
		Status         int             `json:"status"`
		SupportsSyncV2 bool            `json:"supports_sync_v2"`
		DBInfo         json.RawMessage `json:"db_info"`
	}
	if err := json.Unmarshal(trimmed, &wire); err != nil {
		return info, err
	}
	info.AccountID = wire.UID
	if info.AccountID.IsEmpty() {
		info.AccountID = wire.UserID
	}
	info.BackupID = wire.BackupID
	info.SyncSession = wire.SyncSession
	if info.SyncSession == "" {
		info.SyncSession = wire.SyncSessionAlt
	}
	info.FileName = wire.FileName
	if info.FileName == "" {
		info.FileName = wire.FileNameAlt
	}
	info.URL = wire.URL
	if info.URL == "" {
		info.URL = wire.URLAlt
	}
	info.Checksum = wire.ChecksumCode
	if info.Checksum == "" {
		info.Checksum = wire.Checksum
	}
	info.SizeBytes = wire.Size
	info.MessageCount = wire.MsgCount
	info.ThreadCount = wire.ThreadCount
	info.Format = wire.Format
	info.EncryptedKey = wire.EncryptedKey
	info.UpdatedAtMS = wire.UpdatedAt
	if info.UpdatedAtMS == 0 {
		info.UpdatedAtMS = wire.CreatedAt
	}
	info.ExpiredAtMS = wire.ExpiredAt
	info.PCDeviceName = wire.PCDeviceName
	info.SupportsSyncV2 = wire.SupportsSyncV2
	if len(bytes.TrimSpace(wire.DBInfo)) > 0 && !bytes.Equal(bytes.TrimSpace(wire.DBInfo), []byte("null")) {
		var dbInfo struct {
			DBFormat int `json:"db_format"`
			BackupDB *struct {
				MsgThread int `json:"msg_thread"`
				MsgTotal  int `json:"msg_total"`
			} `json:"backup_db"`
			OriginDB *struct {
				MsgThread int `json:"msg_thread"`
				MsgTotal  int `json:"msg_total"`
			} `json:"origin_db"`
		}
		rawDBInfo := bytes.TrimSpace(wire.DBInfo)
		if len(rawDBInfo) > 0 && rawDBInfo[0] == '"' {
			var encoded string
			if json.Unmarshal(rawDBInfo, &encoded) == nil {
				rawDBInfo = bytes.TrimSpace([]byte(encoded))
			}
		}
		if json.Unmarshal(rawDBInfo, &dbInfo) == nil {
			if info.Format == 0 {
				info.Format = dbInfo.DBFormat
			}
			if dbInfo.BackupDB != nil {
				info.ThreadCount = dbInfo.BackupDB.MsgThread
				info.MessageCount = dbInfo.BackupDB.MsgTotal
			} else if dbInfo.OriginDB != nil {
				info.ThreadCount = dbInfo.OriginDB.MsgThread
				info.MessageCount = dbInfo.OriginDB.MsgTotal
			}
		}
	}
	if wire.HasBackup != nil {
		info.Available = *wire.HasBackup
	} else {
		info.Available = info.URL != "" || info.BackupID != "" || info.SyncSession != "" || info.MessageCount > 0 || wire.Status == 1
	}
	return info, nil
}

// HandleSyncState routes inbound WebSocket event.SyncState frames (cmds
// 590..592, 630..634; CORE-0198) to pending WS RPC callers or state updates.
func (m *PhoneTransferManager) HandleSyncState(ev event.SyncState) {
	if m == nil {
		return
	}
	if z, ok := m.api.(*zaloTransferAPI); ok {
		if z.ResolveSyncStateReply(ev) {
			return
		}
	}
	if ev.ActType != "" || ev.Action != "" {
		payload := ev.Data
		if len(payload) == 0 {
			payload = ev.Raw
		}
		if ev.ActType == "transfer_msg" && ev.Action == "transfer_after_login" {
			m.acceptLoginTransfer(payload, ev.TimestampMS, time.Now())
			return
		}
		m.HandleControlEvent(ev.ActType, ev.Action, payload)
		return
	}
	if len(ev.Raw) > 0 {
		m.dispatchRawControlFrame(ev.Raw)
	}
}

func parseSyncFlexibleInt(raw json.RawMessage) (int, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return 0, false
	}
	var n int
	if json.Unmarshal(trimmed, &n) == nil {
		return n, true
	}
	var s string
	if json.Unmarshal(trimmed, &s) == nil {
		if v, err := strconv.Atoi(strings.TrimSpace(s)); err == nil {
			return v, true
		}
	}
	return 0, false
}

func parseSyncFlexibleString(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	var s string
	if json.Unmarshal(trimmed, &s) == nil {
		return strings.TrimSpace(s)
	}
	var n int64
	if json.Unmarshal(trimmed, &n) == nil {
		return strconv.FormatInt(n, 10)
	}
	return ""
}

func isSyncFromMobileDevice(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return true
	}
	// Real Zalo PC SCpg.DeviceType: Mobile=0, Web=1, PC=2.
	if n, ok := parseSyncFlexibleInt(trimmed); ok {
		return n == zalo.SyncV2DeviceMobile
	}
	s := strings.ToLower(parseSyncFlexibleString(trimmed))
	return s == "mobile" || s == "0"
}

const mobileWakeCooldown = 5 * time.Second

func (m *PhoneTransferManager) wakeUpMobileOnIdle(syncID string) {
	if m == nil || m.api == nil || strings.TrimSpace(syncID) == "" {
		return
	}
	m.mu.Lock()
	now := time.Now()
	if !m.matchesV2ControlLocked(syncID) || !m.mobileIdle ||
		(!m.lastWakeAt.IsZero() && now.Sub(m.lastWakeAt) < mobileWakeCooldown) {
		m.mu.Unlock()
		return
	}
	m.lastWakeAt = now
	m.wakePending = true
	m.traceLocked("WS 592 · wake_up_mobile", "")
	m.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_, err := m.api.SendSyncCommand(ctx, WSCmdSyncRequestMobileWakeUp, map[string]any{
			"syncId":   syncID,
			"toDevice": zalo.SyncV2DeviceMobile,
		})
		m.mu.Lock()
		defer m.mu.Unlock()
		if !m.matchesV2ControlLocked(syncID) {
			return
		}
		if err == nil {
			m.traceLocked("WS 592 · server_ack", "")
		} else {
			m.syncRPCErrorLocked("WS 592", err)
		}
	}()
}

// HandleControlEvent processes upstream Zalo PC control events for:
//   - transfer_sync2: transfer_status, upload_batch, transfer_error
//   - syncmsgmb: user_confirm, syncmsg_info, transfer_error
//   - backup_pc2mb: status updates
func (m *PhoneTransferManager) HandleControlEvent(actType, act string, rawData json.RawMessage) {
	if m == nil {
		return
	}
	data := decodeObject(rawData)
	if len(data) == 0 {
		data = rawData
	}

	switch actType {
	case "transfer_msg":
		if act == "transfer_after_login" {
			m.acceptLoginTransfer(data, 0, time.Now())
		}
	case "transfer_sync2", "":
		switch act {
		case "transfer_status":
			var ev struct {
				v2ControlTarget
				Status json.RawMessage `json:"status"`
			}
			if json.Unmarshal(data, &ev) != nil {
				return
			}
			if !isSyncFromMobileDevice(ev.FromDevice) {
				return
			}
			status, ok := parseSyncFlexibleInt(ev.Status)
			if !ok || status < MobileStatusActive || status > MobileStatusMasterDeviceLogout {
				return
			}
			m.mu.Lock()
			if !m.matchesV2TargetLocked(ev.v2ControlTarget) {
				m.mu.Unlock()
				return
			}
			m.recordControlLocked("transfer_sync2", act, strconv.Itoa(status))
			statusChanged := m.mobileStatus != status
			m.mobileStatus = status
			syncID := firstTransferNonEmpty(ev.SyncID, m.sessionID)
			wasIdle := m.mobileIdle
			switch status {
			case MobileStatusIdle:
				m.setMobileIdleLocked(true)
			case MobileStatusActive, MobileStatusConfirmed, MobileStatusBypassConfirmed:
				m.setMobileIdleLocked(false)
			}
			idleChanged := wasIdle != m.mobileIdle
			renewed := status == MobileStatusActive && !wasIdle && ev.SyncID != "" &&
				ev.SyncID == m.sessionID && parseSyncFlexibleString(ev.FromDevice) != "" &&
				m.renewActiveWaitLocked(m.lastControlAt)
			m.sendConfirmationLocked(status)
			m.mu.Unlock()
			if idleChanged || statusChanged || renewed {
				m.emitSnapshot()
			}
			if status == MobileStatusIdle {
				m.wakeUpMobileOnIdle(syncID)
			}
			return
		case "upload_batch":
			m.handleV2Batch(data)
			return
		case "transfer_error":
			var ev struct {
				v2ControlTarget
				ErrorCode json.RawMessage `json:"error_code"`
				Code      json.RawMessage `json:"errorCode"`
				Err       json.RawMessage `json:"err"`
				Status    json.RawMessage `json:"status"`
				Message   string          `json:"message"`
			}
			if json.Unmarshal(data, &ev) != nil || !isSyncFromMobileDevice(ev.FromDevice) {
				return
			}
			m.mu.Lock()
			if !m.matchesV2TargetLocked(ev.v2ControlTarget) {
				m.mu.Unlock()
				return
			}
			code, _ := parseSyncFlexibleInt(ev.ErrorCode)
			if code == 0 {
				code, _ = parseSyncFlexibleInt(ev.Code)
			}
			if code == 0 {
				code, _ = parseSyncFlexibleInt(ev.Err)
			}
			status, _ := parseSyncFlexibleInt(ev.Status)
			if code == 0 && ev.Message == "" && (status == MobileStatusActive || status == MobileStatusIdle) {
				m.recordControlLocked("transfer_sync2", act, strconv.Itoa(status))
				m.setMobileIdleLocked(status == MobileStatusIdle)
				syncID := m.sessionID
				m.mu.Unlock()
				m.emitSnapshot()
				if status == MobileStatusIdle {
					m.wakeUpMobileOnIdle(syncID)
				}
				return
			}
			if code != 0 || ev.Message != "" {
				m.recordControlLocked("transfer_sync2", act, strconv.Itoa(code))
				m.sendBatchErrorLocked(&TransferError{Code: TransferErrNetwork, Message: fmt.Sprintf("mobile transfer_error %d", code)})
			}
			m.mu.Unlock()
			return
		}
	}

	// V1 syncmsgmb events (compact-app-pc.pretty.js:577116, zb.a in default-login bundle)
	if actType == "syncmsgmb" || act == "user_confirm" || act == "syncmsg_info" {
		switch act {
		case "user_confirm":
			var ev struct {
				PCName     string          `json:"pc_name"`
				PublicKey  string          `json:"public_key"`
				UserAction json.RawMessage `json:"user_action"` // 0=reject, 1/3=confirm, 2=mobile busy restoring
			}
			if json.Unmarshal(data, &ev) != nil {
				return
			}
			m.mu.Lock()
			if !m.matchesV1ControlLocked(ev.PCName, ev.PublicKey, true) {
				m.mu.Unlock()
				return
			}
			action, ok := parseSyncFlexibleInt(ev.UserAction)
			if !ok {
				m.mu.Unlock()
				return
			}
			mapped := MobileStatusUserReject
			switch action {
			case 1, 3:
				mapped = MobileStatusConfirmed
			case 2:
				mapped = MobileStatusMasterDeviceBusy
			case 0:
				mapped = MobileStatusUserReject
			default:
				m.mu.Unlock()
				return
			}
			m.recordControlLocked("syncmsgmb", act, strconv.Itoa(action))
			m.mobileStatus = mapped
			m.mobileIdle = false
			m.sendConfirmationLocked(mapped)
			m.mu.Unlock()
			m.emitSnapshot()
		case "syncmsg_info":
			var ev struct {
				UID          model.ID        `json:"uid"`
				FromSeqID    json.RawMessage `json:"from_seq_id"`
				FileName     string          `json:"file_name"`
				URL          string          `json:"url"`
				Checksum     string          `json:"checksum"`
				ChecksumCode string          `json:"checksum_code"`
				PublicKey    string          `json:"public_key"`
				EncryptedKey string          `json:"encrypted_key"`
				DBInfo       json.RawMessage `json:"db_info"`
			}
			if json.Unmarshal(data, &ev) != nil {
				return
			}
			// Real Zalo PC (main-startup.js@692154 / isBackupSuccess):
			// syncmsg_info.data.uid is Mobile's un-noised rawUid (plainUserId), NOT
			// PC-noised selfID! Store rawUid as metadata and authenticate strictly
			// via session.publicKey == data.public_key.
			info := parseV1BackupInfo(ev.DBInfo)
			m.mu.Lock()
			if !m.matchesV1ControlLocked("", ev.PublicKey, false) {
				m.mu.Unlock()
				return
			}
			if strings.TrimSpace(ev.URL) == "" {
				m.sendBatchErrorLocked(&TransferError{Code: TransferErrPayloadInvalid, Message: "missing syncmsg_info URL"})
				m.mu.Unlock()
				return
			}
			fromSeq, _ := strconv.ParseInt(parseSyncFlexibleString(ev.FromSeqID), 10, 64)
			if !ev.UID.IsEmpty() {
				m.rawUID = ev.UID
			}
			cs := ev.ChecksumCode
			if cs == "" {
				cs = ev.Checksum
			}
			queued := m.pushChunkLocked(TransferChunkDescriptor{
				SessionID:       m.sessionID,
				ChunkIndex:      0,
				TotalChunks:     1,
				IsLast:          true,
				RawUID:          ev.UID,
				PublicKey:       ev.PublicKey,
				FileName:        ev.FileName,
				URL:             ev.URL,
				DBFormat:        info.format,
				DBInfoValid:     info.valid,
				DBMsgThreads:    info.progress.threads,
				DBMsgTotal:      info.progress.messages,
				backupCounts:    info.backup,
				Checksum:        cs,
				EncryptedKey:    ev.EncryptedKey,
				FromSeq:         fromSeq,
				FromSyncMsgInfo: true,
			})
			if queued {
				m.recordControlLocked("syncmsgmb", act, "")
				m.mobileIdle = false
				if m.state == TransferWaitingConfirm || m.state == TransferRequesting {
					m.mobileStatus = MobileStatusConfirmed
					m.sendConfirmationLocked(MobileStatusConfirmed)
				}
			}
			m.mu.Unlock()
		case "transfer_error":
			var ev struct {
				PCName    string          `json:"pc_name"`
				PublicKey string          `json:"public_key"`
				ErrorCode int             `json:"error_code"`
				Code      int             `json:"errorCode"`
				Status    json.RawMessage `json:"status"`
				Message   string          `json:"message"`
			}
			if json.Unmarshal(data, &ev) != nil {
				return
			}
			m.mu.Lock()
			if !m.matchesV1ControlLocked(ev.PCName, ev.PublicKey, true) {
				m.mu.Unlock()
				return
			}
			// The PC checks active/idle before interpreting this event as
			// a transfer failure. Some mobile clients include a message too.
			if status, ok := parseSyncFlexibleInt(ev.Status); ok && (status == 1 || status == 2) {
				changed := m.mobileIdle != (status == 2) || m.lastControlEvent != "syncmsgmb/transfer_error" || m.lastControlCode != strconv.Itoa(status)
				m.recordControlLocked("syncmsgmb", act, strconv.Itoa(status))
				m.mobileIdle = status == 2
				m.mu.Unlock()
				if changed {
					m.emitSnapshot()
				}
				return
			}
			code := ev.ErrorCode
			if code == 0 {
				code = ev.Code
			}
			if code != 0 || ev.Message != "" {
				m.recordControlLocked("syncmsgmb", act, strconv.Itoa(code))
				m.sendBatchErrorLocked(&TransferError{Code: TransferErrNetwork, Message: fmt.Sprintf("mobile syncmsgmb transfer_error %d: %s", code, ev.Message)})
			}
			m.mu.Unlock()
		}
	}
}

// V1 sync control notifications are broadcast across devices. Match the same
// host/public-key identity used by the PC state machine before changing a run.
// syncmsg_info is correlated by public_key alone (pretty.js:27840-27878).
func (m *PhoneTransferManager) matchesV1ControlLocked(pcName, publicKey string, requireHost bool) bool {
	return m.mode == ModePhoneTransferV1 && isActiveTransferState(m.state) &&
		m.sessionID != "" && m.pubKeyEncoded != "" && publicKey == m.pubKeyEncoded &&
		(!requireHost || pcName == m.pcName)
}

func (m *PhoneTransferManager) matchesV2ControlLocked(syncID string) bool {
	return m.mode == ModePhoneTransferV2 && isActiveTransferState(m.state) &&
		m.sessionID != "" && syncID == m.sessionID
}

func (m *PhoneTransferManager) currentSessionID() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sessionID
}

// PushChunk delivers an encrypted chunk descriptor to an active transfer run.
func (m *PhoneTransferManager) PushChunk(desc TransferChunkDescriptor) bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.pushChunkLocked(desc)
}

// Match and enqueue under the same lock so replacement runs cannot receive a
// descriptor that was correlated to the preceding run's identity.
func (m *PhoneTransferManager) pushChunkLocked(desc TransferChunkDescriptor) bool {
	if !isActiveTransferState(m.state) || m.sessionID == "" || m.batchCh == nil ||
		(desc.SessionID != "" && desc.SessionID != m.sessionID) {
		return false
	}
	if m.mode == ModePhoneTransferV1 && desc.PublicKey != "" && desc.PublicKey != m.pubKeyEncoded {
		return false
	}
	desc.SessionID = m.sessionID
	var notice v2NoticeID
	var track bool
	if m.mode == ModePhoneTransferV2 {
		notice, track = v2NoticeIdentity(desc)
		if _, exists := m.v2Notices[notice]; track && exists {
			m.duplicateChunks++
			return false
		}
	}
	select {
	case m.batchCh <- desc:
		if track {
			m.rememberV2NoticeLocked(notice, false)
		}
		return true
	default:
		m.sendBatchErrorLocked(&TransferError{Code: TransferErrSizeLimit, Message: "transfer descriptor backlog exceeds queue capacity", Err: ErrTransferSizeLimit})
		return false
	}
}

func (m *PhoneTransferManager) sendBatchError(err error) {
	if m == nil || err == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if isActiveTransferState(m.state) && m.sessionID != "" {
		m.sendBatchErrorLocked(err)
	}
}

func (m *PhoneTransferManager) sendBatchErrorLocked(err error) {
	if m.batchErrCh == nil || err == nil {
		return
	}
	select {
	case m.batchErrCh <- err:
	default:
	}
}

func (m *PhoneTransferManager) sendConfirmationLocked(status int) {
	if m.confirmCh == nil {
		return
	}
	// Only one confirmation is needed per request. Active/idle heartbeats
	// and "awaiting confirmation" must never crowd out the user's decision.
	if status == MobileStatusConfirmed || status == MobileStatusBypassConfirmed {
		if m.mobileConfirmed {
			return
		}
		m.mobileConfirmed = true
		// Later active/idle heartbeats change mobileStatus, not the decision.
		m.bypassConfirmed = status == MobileStatusBypassConfirmed
	} else if mobileTransferError(status) == nil {
		return
	}
	select {
	case m.confirmCh <- status:
	default:
		if err := mobileTransferError(status); err != nil {
			m.sendBatchErrorLocked(err)
		}
	}
}

func (m *PhoneTransferManager) recordControlLocked(actType, act, code string) {
	m.lastControlEvent = actType + "/" + act
	m.lastControlCode = code
	m.lastControlAt = time.Now()
	m.traceLocked(m.lastControlEvent, code)
}

// RunPhoneTransfer executes the full phone-transfer or PC-backup-restore state
// machine:
//
//	ValidateReady -> Inspect (PC backup restore only) -> Request (RequestTransferSyncV2
//	/ PullMobileMsg / DownloadPC) -> WaitConfirm -> Receive chunks -> Verify
//	(account + publicKey + checksum) -> Decrypt -> Import idempotently with dedup
//	& rollback -> ACK (DeleteMobileSnapshot / WS 591 / ConfirmSyncMsg) -> Cleanup.
func (m *PhoneTransferManager) RunPhoneTransfer(ctx context.Context, opts PhoneTransferOptions) (result TransferSnapshot, runErr error) {
	if m == nil {
		return m.failIdle(ErrTransferPipelineIncomplete)
	}
	runCtx, cancel := context.WithCancel(ctx)
	if err := m.beginTransferWorker(runCtx, cancel, false); err != nil {
		cancel()
		return m.Snapshot(), err
	}
	defer func() {
		cancel()
		result = m.finishTransferWorker()
	}()
	if err := m.ValidateReady(); err != nil {
		return m.failIdle(err)
	}
	mode := opts.Mode
	if mode == "" {
		mode = ModePhoneTransferV2
	}
	domain := DomainPhoneTransferPackage
	if mode == ModePCBackupRestore {
		domain = DomainPCBackupPackage
	}

	var (
		privKey   *rsa.PrivateKey
		pubPEM    string
		sync2IK   ZProtoKeyPair
		sync2EK   ZProtoKeyPair
		sessionID = opts.SyncSession
	)
	if mode == ModePhoneTransferV2 {
		var err error
		sync2IK, sync2EK, err = m.prepareSync2Keys(runCtx)
		if err != nil {
			cancel()
			return m.failIdle(err)
		}
		pubPEM = base64.StdEncoding.EncodeToString(sync2EK.PublicKey)
		if sessionID == "" {
			sessionID = generateSync2SessionID()
		}
	} else {
		var err error
		privKey, pubPEM, err = generateSessionKeypair()
		if err != nil {
			cancel()
			return m.failIdle(err)
		}
		if sessionID == "" {
			sessionID = fmt.Sprintf("sync_%d", time.Now().UnixNano())
		}
	}

	if err := runCtx.Err(); err != nil {
		cancel()
		return m.failIdle(err)
	}
	m.mu.Lock()
	if err := runCtx.Err(); err != nil {
		m.mu.Unlock()
		return m.failIdle(err)
	}
	if isActiveTransferState(m.state) {
		m.mu.Unlock()
		cancel()
		return m.Snapshot(), &TransferError{Code: TransferErrAlreadyRunning, Message: "transfer already active", Err: ErrTransferAlreadyRunning}
	}
	m.mode = mode
	m.domain = domain
	m.state = TransferInspecting
	m.sessionID = sessionID
	m.backupID = ""
	m.pubKeyEncoded = pubPEM
	m.privKey = privKey
	m.sessionAESKey = nil
	m.sync2IK = sync2IK
	m.sync2EK = sync2EK
	m.sync2SessionRec = nil
	m.sync2DBType = ""
	m.sync2RetryRound, m.sync2RetryPartitions = 0, 0
	m.sync2USSIdx = 0
	m.previousChunks, m.chunkBytes, m.chunkSize = 0, 0, 0
	m.lastWakeAt = time.Time{}
	m.wakePending = false
	m.waitIdleSeen = false
	m.mobileStatus = 0
	m.mobileIdle = false
	m.resetTransferTraceLocked()
	m.bannerDismissed = false
	m.rawUID = ""
	m.totalChunks = 0
	m.receivedBytes = 0
	m.seenChunks = make(map[int]string)
	m.duplicateChunks = 0
	m.uploadedChunks = 0
	m.importedMessages = 0
	m.deduplicatedMsgs = 0
	m.recallsApplied = 0
	m.importedCommitted = false
	m.ackSent = false
	m.errCode = TransferErrNone
	m.errDetail = ""
	m.activeCancel = cancel
	m.confirmCh = make(chan int, 16)
	m.batchCh = make(chan TransferChunkDescriptor, 512)
	m.batchErrCh = make(chan error, 8)
	m.mu.Unlock()
	m.emitSnapshot()

	defer func() {
		cancel()
		m.zeroSessionSecrets()
	}()

	// Backup metadata belongs to PC restore. Phone sync starts its independent
	// V1/V2 request immediately, even while the backup service is unavailable.
	var info BackupMsgInfo
	if mode == ModePCBackupRestore {
		var err error
		info, err = m.InspectBackupInfo(runCtx)
		if err != nil {
			return m.abortWithError(ctx, err)
		}
	}
	if info.BackupID != "" {
		m.mu.Lock()
		m.backupID = info.BackupID
		m.mu.Unlock()
	}
	if mode == ModePCBackupRestore && !info.Available && len(opts.InitialChunks) == 0 && len(opts.DownloadPCParams) == 0 {
		m.mu.Lock()
		m.setStateLocked(TransferNoBackup, TransferErrNone, "")
		m.activeCancel = nil
		m.mu.Unlock()
		m.emitSnapshot()
		return m.Snapshot(), ErrTransferNoBackup
	}

	if mode == ModePhoneTransferV2 {
		finalSID, err := m.runSyncV2Flow(runCtx, opts, sessionID)
		if err != nil {
			return m.abortWithError(ctx, err)
		}
		sessionID = finalSID
		pubPEM = base64.StdEncoding.EncodeToString(m.activeSync2EKPublic())
	} else {
		// Step 2: Request transfer / download ticket
		m.transition(TransferRequesting)
		chunks, resolvedSessionID, err := m.requestTransferChunks(runCtx, mode, &opts, info, sessionID, pubPEM)
		if err != nil {
			return m.abortWithError(ctx, err)
		}
		if resolvedSessionID != "" && resolvedSessionID != sessionID {
			sessionID = resolvedSessionID
			m.mu.Lock()
			m.sessionID = sessionID
			m.mu.Unlock()
		}

		// Step 3: Wait for mobile confirmation when required
		if !opts.SkipConfirmWait && mode != ModePCBackupRestore && len(chunks) == 0 {
			m.transition(TransferWaitingConfirm)
			if err := m.waitForMobileConfirm(runCtx); err != nil {
				return m.abortWithError(ctx, err)
			}
		}
		// pull_mobile_msg may supply sync_session only in its reply. Never
		// submit the locally generated staging ID to get_crossdb. A pushed
		// syncmsg_info for this run takes precedence over another download.
		if mode == ModePhoneTransferV1 && opts.SyncSession != "" && len(chunks) == 0 && len(m.batchCh) == 0 {
			m.transition(TransferReceiving)
			retry := 0
			if opts.IsRetry {
				retry = 1
			}
			chunks, err = m.waitForCrossDB(runCtx, opts.SyncSession, sessionID, pubPEM, retry)
			if err != nil {
				return m.abortWithError(ctx, err)
			}
		}

		// Step 4..7: Receive, Verify, Decrypt, and Import chunks transactionally
		stageDir := m.sessionStagingDir(sessionID)
		if err := os.MkdirAll(stageDir, 0700); err != nil {
			return m.abortWithError(ctx, &TransferError{Code: TransferErrImportRollback, Message: "create staging dir failed", Err: err})
		}
		// Always remove temporary staged ciphertexts before returning.
		defer m.cleanupSessionStaging(sessionID)

		if err := m.receiveVerifyDecryptImport(runCtx, mode, sessionID, stageDir, chunks); err != nil {
			return m.abortWithError(ctx, err)
		}
	}

	// Step 8: ACK completion ONLY AFTER local SQLite commit succeeded
	m.transition(TransferAcking)
	return m.finishTransferACK(m.sendCompletionACK(runCtx, mode, sessionID, pubPEM, opts.MediaSyncActions))
}

// RetryPendingACK resends the completion ACK for an already-committed transfer
// that previously failed during the ACK phase, without re-importing messages.
func (m *PhoneTransferManager) RetryPendingACK(ctx context.Context) (result TransferSnapshot, runErr error) {
	if m == nil {
		return m.failIdle(ErrTransferPipelineIncomplete)
	}
	runCtx, cancel := context.WithCancel(ctx)
	if err := m.beginTransferWorker(runCtx, cancel, true); err != nil {
		cancel()
		return m.Snapshot(), err
	}
	defer func() {
		cancel()
		result = m.finishTransferWorker()
	}()
	if err := m.ValidateReady(); err != nil {
		return m.Snapshot(), err
	}
	m.mu.Lock()
	if err := runCtx.Err(); err != nil {
		m.mu.Unlock()
		return m.Snapshot(), err
	}
	if m.state != TransferAckPending || !m.importedCommitted || m.ackSent {
		snap := m.snapshotLocked()
		m.mu.Unlock()
		return snap, errors.New("phone transfer: no pending ACK to retry")
	}
	mode := m.mode
	sessionID := m.sessionID
	pubKey := m.pubKeyEncoded
	m.state = TransferAcking
	m.errCode = TransferErrNone
	m.errDetail = ""
	m.mu.Unlock()
	m.emitSnapshot()

	return m.finishTransferACK(m.sendCompletionACK(runCtx, mode, sessionID, pubKey, nil))
}

// Closing the desktop cancels the transport context. It cannot invalidate a
// successful server reply or turn a lost reply into a second WS 591 with a
// contradictory reason. Only Cancel owns an explicit user cancellation.
func (m *PhoneTransferManager) finishTransferACK(ackErr error) (TransferSnapshot, error) {
	m.mu.Lock()
	if m.state == TransferCancelling || m.state == TransferCancelled {
		s := m.snapshotLocked()
		m.mu.Unlock()
		return s, ErrTransferCancelled
	}
	m.ackSent = ackErr == nil
	m.activeCancel = nil
	cp := m.buildCheckpointLocked()
	cp.State, cp.LastErrorCode, cp.LastError = TransferCompleted, TransferErrNone, ""
	if ackErr == nil && cp.ImportedCommitted && phoneResultSlot(cp.Mode) >= 0 {
		cp.DocumentTarget = m.documentTarget()
	}
	if ackErr != nil {
		cp.State, cp.LastErrorCode = TransferAckPending, TransferErrAckFailed
		cp.LastError = transferFailureStep(ackErr.Error())
		ackErr = &TransferError{Code: TransferErrAckFailed, Message: "local import committed; completion ACK failed", Err: errors.Join(ErrTransferAckFailed, ackErr)}
	}
	if record := summaryOfPhoneResult(cp); record != nil {
		cp.PhoneResults[phoneResultSlot(cp.Mode)] = record
	}
	m.mu.Unlock()
	// Retry the local write only. Repeating the session disposal would
	// send a second ACK even though the first one was accepted.
	if err := m.store.WriteTransferCheckpoint(transferStatePrefKey, cp); err != nil {
		if err = m.store.WriteTransferCheckpoint(transferStatePrefKey, cp); err != nil && cp.AckSent {
			cp.State, cp.LastErrorCode = TransferFailed, TransferErrResultNotSaved
			if slot := phoneResultSlot(cp.Mode); slot >= 0 {
				// If just the pending job fails, preserve the accepted ACK in
				// the existing row. Recovery can retry the local transaction.
				cp.PhoneResults[slot] = summaryOfPhoneResult(cp)
				err = errors.Join(err, m.store.WriteTransferCheckpoint(transferStatePrefKey, cp))
			}
			ackErr = &TransferError{Code: TransferErrResultNotSaved, Message: "save acknowledged transfer result failed", Err: err}
		}
	}
	m.mu.Lock()
	m.setStateLocked(cp.State, cp.LastErrorCode, cp.LastError)
	m.mu.Unlock()
	m.emitSnapshot()
	return m.Snapshot(), ackErr
}

// Cancel explicitly cancels an in-flight transfer or backup upload, notifies the
// server (CancelPullMobileMsg for V1 or WS cmd 591 reason=0 for V2), cleans all
// temporary staged files, zeroizes ephemeral keys, and updates state cleanly.
func (m *PhoneTransferManager) Cancel(ctx context.Context, reason string) (result TransferSnapshot, cancelErr error) {
	if m == nil {
		return TransferSnapshot{}, ErrTransferPipelineIncomplete
	}
	m.mu.Lock()
	if m.cancelInProgress || m.workerActive && m.state == TransferAcking && m.activeCancel == nil {
		snap := m.snapshotLocked()
		m.mu.Unlock()
		return snap, nil
	}
	mode := m.mode
	sessionID := m.sessionID
	bkid := m.backupID
	pubKey := m.pubKeyEncoded
	cancelFn := m.activeCancel
	startCancel := m.uiStartCancel
	wasRunning := isActiveTransferState(m.state)
	wasActive := wasRunning || m.uiStartPending || (m.workerActive && cancelFn != nil)
	if !wasActive {
		snap := m.snapshotLocked()
		m.mu.Unlock()
		return snap, nil
	}
	m.cancelInProgress = true
	if m.uiStartPending {
		m.uiStartCancelled = true
	}
	m.uiStartCancel = nil
	if wasActive {
		m.state = TransferCancelling
	}
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.cancelInProgress = false
		result = m.snapshotLocked()
		m.mu.Unlock()
		m.emitSnapshot()
	}()
	m.emitSnapshot()

	if cancelFn != nil {
		cancelFn()
	}
	if startCancel != nil {
		startCancel()
	}

	var serverErr error
	if m.api != nil && wasRunning {
		cancelCtx, cancelTimeout := context.WithTimeout(ctx, 5*time.Second)
		defer cancelTimeout()
		switch mode {
		case ModePhoneTransferV1:
			m.traceCall("cancel_pull_mobile_msg")
			_, serverErr = m.api.CancelPullMobileMsg(cancelCtx, map[string]any{
				"pc_name":    m.pcName,
				"public_key": pubKey,
				"imei":       m.imei,
			})
		case ModePhoneTransferV2:
			serverErr = m.disposeV2(cancelCtx, sessionID, SyncDisposeUserCancel, "cancel")
		}
	}

	if sessionID != "" {
		m.cleanupSessionStaging(sessionID)
	}
	if bkid != "" {
		m.cleanupBackupUploadFile(bkid)
	}
	m.mu.Lock()
	// The cancelled worker owns its runtime buffers until it returns. It will
	// clear them in its defer; clearing here would race with in-flight imports.
	if !m.workerActive {
		m.zeroSessionSecretsLocked()
	}
	m.activeCancel = nil
	if reason == "" {
		reason = "user_cancel"
	}
	m.setStateLocked(TransferCancelled, TransferErrCancelled, reason)
	if serverErr != nil && mode == ModePhoneTransferV2 && sessionID != "" && !m.ackSent {
		m.markDisposePendingLocked(SyncDisposeUserCancel)
	}
	cp := m.buildCheckpointLocked()
	m.mu.Unlock()
	if m.store != nil {
		if mode == ModePCBackupUpload {
			_ = m.store.WriteTransferCheckpoint(backupUploadPrefKey, nil)
		} else {
			_ = m.store.WriteTransferCheckpoint(transferStatePrefKey, cp)
		}
	}
	m.emitSnapshot()
	return m.Snapshot(), serverErr
}

// RecoverOrphanedState inspects persisted checkpoints on startup, removes any
// stale temporary staging directories from crashed runs, and restores pending
// ACK state if a prior import committed right before crash.
func (m *PhoneTransferManager) recoverSavedTransfer(parent context.Context) (*TransferCheckpoint, error) {
	if err := m.ValidateReady(); err != nil {
		return nil, err
	}
	// Clean any leftover staging files from interrupted sessions.
	if entries, err := os.ReadDir(m.stagingDir); err == nil {
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "session-") {
				_ = os.RemoveAll(filepath.Join(m.stagingDir, e.Name()))
			}
		}
	}
	var cp TransferCheckpoint
	if err := m.store.ReadTransferCheckpoint(transferStatePrefKey, &cp); err != nil {
		return nil, err
	}
	if cp.SessionID == "" {
		return nil, nil
	}
	if !cp.AccountID.IsEmpty() && cp.AccountID != m.selfID {
		return nil, &TransferError{Code: TransferErrAccountMismatch, Message: "saved transfer checkpoint belongs to another account", Err: ErrTransferAccountMismatch}
	}
	// If the last local write also failed, the running process can still
	// distinguish an accepted ACK from a missing server response.
	m.mu.Lock()
	if m.errCode == TransferErrResultNotSaved && m.ackSent && m.importedCommitted && cp.SessionID == m.sessionID && cp.Mode == m.mode {
		cp = m.buildCheckpointLocked()
		cp.DocumentTarget = m.documentTarget()
	}
	m.mu.Unlock()
	if slot := phoneResultSlot(cp.Mode); slot >= 0 && cp.LastErrorCode == TransferErrResultNotSaved && cp.AckSent && cp.ImportedCommitted {
		cp.State, cp.LastErrorCode, cp.LastError = TransferCompleted, TransferErrNone, ""
		cp.PhoneResults[slot] = summaryOfPhoneResult(cp)
		if err := m.store.WriteTransferCheckpoint(transferStatePrefKey, cp); err != nil {
			return nil, err
		}
		m.mu.Lock()
		m.restoreTransferProgressLocked(cp)
		m.setStateLocked(TransferCompleted, TransferErrNone, "")
		m.mu.Unlock()
	}
	interrupted := isActiveTransferState(cp.State) && !cp.ImportedCommitted && !cp.AckSent
	if (interrupted || cp.DisposePending) && !cp.needsCompletionACK() && !cp.AckSent && (cp.Mode == ModePhoneTransferV1 || cp.Mode == ModePhoneTransferV2) {
		expired := staleV2Cleanup(cp, time.Now())
		if expired {
			cp.DisposePending = false
		} else {
			ctx, cancel := context.WithTimeout(parent, 3*time.Second)
			err := m.disposeOldTransfer(ctx, cp)
			cancel()
			cp.DisposePending = err != nil
		}
		// Preserve an actual timeout, download failure or cancellation when
		// retrying a lost WS 591. Only unfinished runs are crash recoveries.
		if interrupted || cp.LastErrorCode == TransferErrNone {
			cp.State = TransferFailed
			cp.LastErrorCode = TransferErrInterrupted
			cp.LastError = "ứng dụng đã đóng giữa phiên đồng bộ"
		} else if cp.LastErrorCode == TransferErrSessionClose && !cp.DisposePending {
			cp.LastErrorCode = TransferErrPartial
			cp.LastError = "đã dừng đồng bộ chưa hoàn tất"
		}
		cp.recoveryAttempted = true
		m.mu.Lock()
		m.restoreTransferProgressLocked(cp)
		m.uiRequestedMode = cp.Mode
		m.interruptedAtMS = cp.UpdatedAtMS
		m.disposePending, m.disposeExpired = cp.DisposePending, expired
		m.setStateLocked(cp.State, cp.LastErrorCode, cp.LastError)
		if expired {
			m.traceLocked("old_session_expired", "")
		} else if cp.DisposePending {
			m.traceLocked("old_session_cleanup_failed", "")
		} else {
			m.traceLocked("old_session_closed", "")
		}
		m.mu.Unlock()
		if err := m.store.WriteTransferCheckpoint(transferStatePrefKey, cp); err != nil {
			return &cp, err
		}
		return &cp, nil
	}
	if cp.needsCompletionACK() {
		m.mu.Lock()
		m.restoreTransferProgressLocked(cp)
		m.setStateLocked(TransferAckPending, TransferErrAckFailed, "recovered uncommitted ACK after restart")
		m.mu.Unlock()
	}
	return &cp, nil
}

// RunPCBackupUpload executes the PC-to-Mobile backup flow (F-085):
//
//	ValidateReady -> CreateSession (WS 631) -> Export encrypted local archive ->
//	Encrypt with HKDF(server_nonce, client_salt, selfID) -> Verify SHA-256 &
//	counts -> InitSession (WS 630) -> Chunked UploadBackupPC2Mobile (CORE-0157)
//	with resume & checksum verification -> SignalRestoreOnMobile (WS 633) -> Cleanup.
func (m *PhoneTransferManager) RunPCBackupUpload(ctx context.Context, opts PCBackupUploadOptions) (result TransferSnapshot, runErr error) {
	if m == nil {
		return m.failIdle(ErrTransferPipelineIncomplete)
	}
	runCtx, cancel := context.WithCancel(ctx)
	if err := m.beginTransferWorker(runCtx, cancel, false); err != nil {
		cancel()
		return m.Snapshot(), err
	}
	defer func() {
		cancel()
		result = m.finishTransferWorker()
	}()
	if err := m.ValidateReady(); err != nil {
		return m.failIdle(err)
	}
	chunkSize := opts.ChunkSize
	if chunkSize <= 0 {
		chunkSize = m.uploadChunkSize
	}
	if chunkSize > MaxTransferChunkBytes {
		chunkSize = MaxTransferChunkBytes
	}

	m.mu.Lock()
	if err := runCtx.Err(); err != nil {
		m.mu.Unlock()
		return m.failIdle(err)
	}
	if isActiveTransferState(m.state) {
		m.mu.Unlock()
		cancel()
		return m.Snapshot(), &TransferError{Code: TransferErrAlreadyRunning, Message: "transfer already active", Err: ErrTransferAlreadyRunning}
	}
	sessionID := fmt.Sprintf("pc2mb_%d", time.Now().UnixNano())
	m.mode = ModePCBackupUpload
	m.domain = DomainPCBackupPackage
	m.state = TransferInspecting
	m.sessionID = sessionID
	m.backupID = ""
	m.totalChunks = 0
	m.uploadedChunks = 0
	m.seenChunks = make(map[int]string)
	m.importedCommitted = false
	m.ackSent = false
	m.errCode = TransferErrNone
	m.errDetail = ""
	m.activeCancel = cancel
	m.mu.Unlock()
	m.emitSnapshot()

	defer cancel()

	// Check for resumable upload checkpoint if requested.
	var cp BackupUploadCheckpoint
	resuming := false
	if opts.Resume {
		if err := m.store.ReadTransferCheckpoint(backupUploadPrefKey, &cp); err == nil && cp.BackupID != "" && cp.AccountID == m.selfID && cp.FilePath != "" {
			expired := cp.ExpiredAtMS > 0 && time.Now().UnixMilli() >= cp.ExpiredAtMS
			if !expired {
				if raw, rerr := os.ReadFile(cp.FilePath); rerr == nil && int64(len(raw)) == cp.FileSize && m.codec.VerifyChecksum(raw, cp.Checksum) == nil {
					resuming = true
					sessionID = cp.SessionID
					m.mu.Lock()
					m.sessionID = cp.SessionID
					m.backupID = cp.BackupID
					m.totalChunks = cp.TotalChunks
					m.uploadedChunks = cp.LastUploadedChunk
					m.mu.Unlock()
				}
			}
			if !resuming {
				// Upstream invariant (verifyResumeChecksumOrThrow + session expiry):
				// stale, expired, or corrupted resume file wipes cached upload state
				// so a fresh backup starts strictly from CMD 631 (CREATE_SESSION).
				_ = os.Remove(cp.FilePath)
				_ = m.store.WriteTransferCheckpoint(backupUploadPrefKey, nil)
				cp = BackupUploadCheckpoint{}
			}
		}
	}

	maxRetries := opts.MaxChunkRetries
	if maxRetries <= 0 {
		maxRetries = 3
	}
	baseTimeout := opts.ChunkTimeout
	if baseTimeout <= 0 {
		baseTimeout = 60 * time.Second
	}
	timeoutStep := opts.ChunkTimeoutStep
	if timeoutStep <= 0 {
		timeoutStep = 15 * time.Second
	}
	timeoutCap := opts.ChunkTimeoutCap
	if timeoutCap <= 0 {
		timeoutCap = 120 * time.Second
	}
	if timeoutCap < baseTimeout {
		timeoutCap = baseTimeout
	}
	retryDelay := opts.RetryDelay
	if retryDelay <= 0 {
		retryDelay = time.Second
	}

	resetUploadSession := func(filePath string) {
		if filePath != "" {
			_ = os.Remove(filePath)
		}
		_ = m.store.WriteTransferCheckpoint(backupUploadPrefKey, nil)
		cp = BackupUploadCheckpoint{}
		resuming = false
		m.mu.Lock()
		m.backupID = ""
		m.totalChunks = 0
		m.uploadedChunks = 0
		m.mu.Unlock()
	}

	// Upstream PC2Mobile rule (main-startup.e7df64fe0566d4b30368.js@766391-786500):
	// server error 212 during CMD 630 (INIT) or chunk upload clears bkid,
	// server_nonce, client_salt, and lastUploadedChunkId, then restarts strictly
	// from CMD 631 (CREATE_SESSION). Bounded to 1 automatic reset per run.
	for sessionAttempt := 0; sessionAttempt < 2; sessionAttempt++ {
		var encryptedBlob []byte
		if !resuming {
			// Step 1: Create backup session (WS 631)
			m.transition(TransferRequesting)
			createRaw, err := m.api.SendSyncCommand(runCtx, WSCmdBackupCreateSession, map[string]any{})
			if err != nil {
				return m.abortWithError(ctx, &TransferError{Code: TransferErrNetwork, Message: "createBackupSession (CMD 631) failed", Err: err})
			}
			var created struct {
				BackupID    string `json:"bkid"`
				ServerNonce string `json:"server_nonce"`
				Err         int    `json:"err"`
				ExpiredTime int64  `json:"expired_time"`
			}
			if err := json.Unmarshal(decodeObject(createRaw), &created); err != nil || created.Err != 0 || created.BackupID == "" || created.ServerNonce == "" {
				return m.abortWithError(ctx, &TransferError{Code: TransferErrPayloadInvalid, Message: "createBackupSession missing bkid or server_nonce"})
			}

			var saltBytes [16]byte
			if _, err := rand.Read(saltBytes[:]); err != nil {
				return m.abortWithError(ctx, err)
			}
			clientSalt := hex.EncodeToString(saltBytes[:])

			// Step 2: Export local encrypted archive entries for this account
			entries, err := m.store.ExportArchiveEntries(runCtx, m.selfID)
			if err != nil {
				return m.abortWithError(ctx, err)
			}
			threads := make(map[model.ID]struct{})
			for _, e := range entries {
				threads[e.ThreadID] = struct{}{}
			}
			pkg := TransferPackagePayload{
				Version:      1,
				Domain:       DomainPCBackupPackage,
				AccountID:    m.selfID,
				SessionID:    sessionID,
				ChunkIndex:   0,
				TotalChunks:  1,
				CreatedAtMS:  time.Now().UnixMilli(),
				MessageCount: len(entries),
				ThreadCount:  len(threads),
				Messages:     entries,
			}
			key, err := m.codec.DeriveBackupKey(created.ServerNonce, clientSalt, m.selfID)
			if err != nil {
				return m.abortWithError(ctx, err)
			}
			encryptedBlob, err = m.codec.EncryptBackupPackage(key, m.selfID, created.BackupID, pkg)
			clear(key)
			if err != nil {
				return m.abortWithError(ctx, err)
			}
			if len(encryptedBlob) == 0 || len(encryptedBlob) > MaxTransferPackageBytes {
				return m.abortWithError(ctx, &TransferError{Code: TransferErrSizeLimit, Message: "backup package out of size bounds", Err: ErrTransferSizeLimit})
			}
			sum := sha256.Sum256(encryptedBlob)
			checksum := hex.EncodeToString(sum[:])

			if err := os.MkdirAll(m.stagingDir, 0700); err != nil {
				return m.abortWithError(ctx, err)
			}
			filePath := m.backupUploadFilePath(created.BackupID)
			if err := transferWriteFileAtomic(filePath, encryptedBlob); err != nil {
				return m.abortWithError(ctx, err)
			}

			// Step 3: Init backup session with verified metadata + checksum (WS 630)
			initPayload := map[string]any{
				"data": map[string]any{
					"bkid":              created.BackupID,
					"client_salt":       clientSalt,
					"pc_device_name":    m.pcName,
					"size":              len(encryptedBlob),
					"msg_count":         len(entries),
					"thread_count":      len(threads),
					"checksum":          checksum,
					"crypto_version":    1,
					"db_format_version": 1,
				},
			}
			initRaw, err := m.api.SendSyncCommand(runCtx, WSCmdBackupInit, initPayload)
			if code := backupServerErrorCode(err, initRaw); code == 212 && sessionAttempt == 0 {
				resetUploadSession(filePath)
				continue
			}
			if err != nil {
				_ = os.Remove(filePath)
				return m.abortWithError(ctx, &TransferError{Code: TransferErrNetwork, Message: "initBackupSession (CMD 630) failed", Err: err})
			}
			var initResp struct {
				BackupID string `json:"bkid"`
				Err      int    `json:"err"`
			}
			if err := json.Unmarshal(decodeObject(initRaw), &initResp); err != nil || initResp.Err != 0 || initResp.BackupID == "" {
				_ = os.Remove(filePath)
				return m.abortWithError(ctx, &TransferError{Code: TransferErrPayloadInvalid, Message: "initBackupSession returned invalid response"})
			}

			totalChunks := (len(encryptedBlob) + chunkSize - 1) / chunkSize
			if totalChunks == 0 {
				totalChunks = 1
			}
			expiredAt := created.ExpiredTime
			if expiredAt == 0 && opts.SessionTTL > 0 {
				expiredAt = time.Now().Add(opts.SessionTTL).UnixMilli()
			}
			cp = BackupUploadCheckpoint{
				SessionID:         sessionID,
				BackupID:          created.BackupID,
				AccountID:         m.selfID,
				ServerNonce:       created.ServerNonce,
				ClientSalt:        clientSalt,
				FilePath:          filePath,
				FileSize:          int64(len(encryptedBlob)),
				Checksum:          checksum,
				MessageCount:      len(entries),
				ThreadCount:       len(threads),
				ChunkSize:         chunkSize,
				TotalChunks:       totalChunks,
				LastUploadedChunk: 0,
				State:             TransferUploading,
				ExpiredAtMS:       expiredAt,
				UpdatedAtMS:       time.Now().UnixMilli(),
			}
			_ = m.store.WriteTransferCheckpoint(backupUploadPrefKey, cp)
			m.mu.Lock()
			m.backupID = created.BackupID
			m.totalChunks = totalChunks
			m.mu.Unlock()
		} else {
			var err error
			encryptedBlob, err = os.ReadFile(cp.FilePath)
			if err != nil {
				return m.abortWithError(ctx, err)
			}
			chunkSize = cp.ChunkSize
		}

		// Step 4: Upload chunks via CloudService.UploadBackupPC2Mobile (CORE-0157)
		// Retry ONLY on timeout (escalating timeout), transient network loss, or
		// server codes 112 / 220; reset session from CMD 631 on 212; fail fast on
		// all other non-zero server error codes.
		m.transition(TransferUploading)
		needSessionReset := false
		for chunkID := cp.LastUploadedChunk + 1; chunkID <= cp.TotalChunks; chunkID++ {
			if runCtx.Err() != nil {
				return m.abortWithError(ctx, &TransferError{Code: TransferErrCancelled, Message: "upload cancelled", Err: ErrTransferCancelled})
			}
			if cp.ExpiredAtMS > 0 && time.Now().UnixMilli() >= cp.ExpiredAtMS && sessionAttempt == 0 {
				needSessionReset = true
				break
			}
			start := (chunkID - 1) * chunkSize
			end := min(len(encryptedBlob), start+chunkSize)
			isLast := 0
			if chunkID == cp.TotalChunks {
				isLast = 1
			}
			batchMeta, _ := json.Marshal(map[string]any{
				"last":        isLast,
				"chunk_id":    chunkID,
				"total_chunk": cp.TotalChunks,
				"size":        len(encryptedBlob),
			})
			payload := map[string]any{
				"bkid":       cp.BackupID,
				"batch_data": string(batchMeta),
			}

			chunkTimeout := baseTimeout
			var lastErr error
			uploaded := false
			for attempt := 0; attempt <= maxRetries; attempt++ {
				if runCtx.Err() != nil {
					return m.abortWithError(ctx, &TransferError{Code: TransferErrCancelled, Message: "upload cancelled", Err: ErrTransferCancelled})
				}
				chunkCtx, chunkCancel := context.WithTimeout(runCtx, chunkTimeout)
				respRaw, err := m.api.UploadBackupPC2Mobile(chunkCtx, payload, "backup_chunk", encryptedBlob[start:end])
				chunkCancel()

				srvCode := backupServerErrorCode(err, respRaw)
				if err == nil && srvCode == 0 {
					uploaded = true
					break
				}
				if srvCode == 212 {
					if sessionAttempt == 0 {
						needSessionReset = true
						break
					}
					lastErr = fmt.Errorf("backup session expired (server error 212)")
					break
				}
				if err == nil && srvCode != 0 {
					err = &zalo.APIError{ServiceCode: 13538, ErrorCode: srvCode, Message: fmt.Sprintf("chunk %d server error %d", chunkID, srvCode)}
				}
				lastErr = err

				kind := classifyBackupUploadRetry(err, srvCode)
				if kind == backupRetryNone || attempt >= maxRetries {
					break
				}
				if kind == backupRetryTimeout {
					chunkTimeout = min(chunkTimeout+timeoutStep, timeoutCap)
				}
				select {
				case <-runCtx.Done():
					return m.abortWithError(ctx, &TransferError{Code: TransferErrCancelled, Message: "upload cancelled", Err: ErrTransferCancelled})
				case <-time.After(retryDelay):
				}
			}
			if needSessionReset {
				break
			}
			if !uploaded {
				cp.State = TransferFailed
				cp.LastErrorCode = TransferErrNetwork
				cp.LastError = lastErr.Error()
				cp.UpdatedAtMS = time.Now().UnixMilli()
				_ = m.store.WriteTransferCheckpoint(backupUploadPrefKey, cp)
				return m.abortWithError(ctx, &TransferError{Code: TransferErrNetwork, Message: fmt.Sprintf("upload chunk %d/%d failed", chunkID, cp.TotalChunks), Err: lastErr})
			}
			cp.LastUploadedChunk = chunkID
			cp.UpdatedAtMS = time.Now().UnixMilli()
			_ = m.store.WriteTransferCheckpoint(backupUploadPrefKey, cp)
			m.mu.Lock()
			m.uploadedChunks = chunkID
			m.mu.Unlock()
			m.emitSnapshot()
		}

		if needSessionReset {
			resetUploadSession(cp.FilePath)
			continue
		}

		// Step 5: Signal mobile restore availability (WS 633) ONLY AFTER all chunks succeed
		m.transition(TransferAcking)
		if _, err := m.api.SendSyncCommand(runCtx, WSCmdBackupSignalRestore, map[string]any{"bkid": cp.BackupID}); err != nil {
			return m.abortWithError(ctx, &TransferError{Code: TransferErrAckFailed, Message: "signalRestoreOnMobile (CMD 633) failed", Err: err})
		}
		if err := runCtx.Err(); err != nil {
			return m.abortWithError(ctx, err)
		}

		_ = os.Remove(cp.FilePath)
		_ = m.store.WriteTransferCheckpoint(backupUploadPrefKey, nil)
		m.mu.Lock()
		if err := m.workerCancellationLocked(runCtx); err != nil {
			m.mu.Unlock()
			return m.abortWithError(ctx, err)
		}
		m.ackSent = true
		m.setStateLocked(TransferCompleted, TransferErrNone, "")
		m.activeCancel = nil
		m.mu.Unlock()
		m.emitSnapshot()
		return m.Snapshot(), nil
	}
	return m.abortWithError(ctx, &TransferError{Code: TransferErrNetwork, Message: "backup session reset retries exhausted"})
}

type backupRetryKind uint8

const (
	backupRetryNone backupRetryKind = iota
	backupRetryTimeout
	backupRetryNetwork
	backupRetryServerCode
)

func backupServerErrorCode(err error, raw json.RawMessage) int {
	if err != nil {
		var apiErr *zalo.APIError
		if errors.As(err, &apiErr) && apiErr.ErrorCode != 0 {
			return apiErr.ErrorCode
		}
	}
	cur := bytes.TrimSpace(raw)
	for depth := 0; depth < 3 && len(cur) > 0; depth++ {
		if cur[0] == '"' {
			var encoded string
			if json.Unmarshal(cur, &encoded) != nil {
				break
			}
			cur = bytes.TrimSpace([]byte(encoded))
			continue
		}
		var env struct {
			ErrorCode int             `json:"error_code"`
			Err       int             `json:"err"`
			Data      json.RawMessage `json:"data"`
		}
		if json.Unmarshal(cur, &env) != nil {
			break
		}
		if env.ErrorCode != 0 {
			return env.ErrorCode
		}
		if env.Err != 0 {
			return env.Err
		}
		if len(env.Data) == 0 {
			break
		}
		cur = bytes.TrimSpace(env.Data)
	}
	return 0
}

// classifyBackupUploadRetry matches upstream uploadBackupChunked
// (main-startup.e7df64fe0566d4b30368.js@766391-768600): retry ONLY on timeout,
// transient network loss, or server codes 112 / 220; all other non-zero server
// error codes fail immediately without retry.
func classifyBackupUploadRetry(err error, serverCode int) backupRetryKind {
	if serverCode != 0 {
		if serverCode == 112 || serverCode == 220 {
			return backupRetryServerCode
		}
		return backupRetryNone
	}
	if err == nil {
		return backupRetryNone
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return backupRetryTimeout
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "timeout") || strings.Contains(msg, "timed out") || strings.Contains(msg, "econnaborted") || strings.Contains(msg, "etimedout") {
		return backupRetryTimeout
	}
	if strings.Contains(msg, "no_network") || strings.Contains(msg, "network") || strings.Contains(msg, "connection reset") || strings.Contains(msg, "eof") || strings.Contains(msg, "broken pipe") {
		return backupRetryNetwork
	}
	return backupRetryNone
}

func (m *PhoneTransferManager) requestTransferChunks(ctx context.Context, mode TransferMode, opts *PhoneTransferOptions, info BackupMsgInfo, sessionID, pubPEM string) ([]TransferChunkDescriptor, string, error) {
	if len(opts.InitialChunks) > 0 {
		return slices.Clone(opts.InitialChunks), sessionID, nil
	}
	switch mode {
	case ModePhoneTransferV2:
		dbType := strings.ToLower(strings.TrimSpace(opts.SyncV2DBType))
		if dbType == "" {
			if len(opts.SyncV2Partitions) > 0 {
				dbType = "message"
			} else {
				dbType = "conversation"
			}
		}
		return m.requestSyncV2Session(ctx, sessionID, dbType, opts.SyncV2Partitions, opts.TempKey, 0, nil)

	case ModePhoneTransferV1:
		// Upstream rule (compact-app-pc.pretty.js:601801): from_seq_id = maxSeq ? maxSeq + 1 : 0.
		fromSeq := opts.FromSeq
		if fromSeq > 0 {
			fromSeq++
		} else if fromSeq < 0 {
			fromSeq = 0
		}
		isRetry := 0
		if opts.IsRetry {
			isRetry = 1
		}
		m.traceCall("pull_mobile_msg")
		raw, err := m.api.PullMobileMsg(ctx, map[string]any{
			"pc_name":     m.pcName,
			"public_key":  pubPEM,
			"from_seq_id": fromSeq,
			"is_retry":    isRetry,
			"min_seq_id":  opts.MinSeq,
			"temp_key":    opts.TempKey,
			"imei":        m.imei,
		})
		if err != nil {
			return nil, sessionID, &TransferError{Code: TransferErrNetwork, Message: "PullMobileMsg failed", Err: err}
		}
		var ticket struct {
			Session string `json:"sync_session"`
		}
		if json.Unmarshal(decodeObject(raw), &ticket) == nil && strings.TrimSpace(ticket.Session) != "" {
			opts.SyncSession = strings.TrimSpace(ticket.Session)
		}
		return parsePhoneV1Chunks(raw, sessionID, m.selfID, pubPEM)

	case ModePCBackupRestore:
		dlReq := map[string]any{
			"bkid":       info.BackupID,
			"public_key": pubPEM,
			"pc_name":    m.pcName,
		}
		for k, v := range opts.DownloadPCParams {
			dlReq[k] = v
		}
		raw, err := m.api.DownloadPC(ctx, dlReq)
		if err != nil {
			return nil, sessionID, &TransferError{Code: TransferErrNetwork, Message: "DownloadPC failed", Err: err}
		}
		chunks, resolvedID, err := parseChunksFromResponse(raw, sessionID, m.selfID, pubPEM)
		if err != nil {
			return nil, resolvedID, err
		}
		if len(chunks) == 0 && info.URL != "" {
			chunks = []TransferChunkDescriptor{{
				SessionID:    resolvedID,
				ChunkIndex:   0,
				TotalChunks:  1,
				IsLast:       true,
				AccountID:    info.AccountID,
				PublicKey:    pubPEM,
				FileName:     info.FileName,
				URL:          info.URL,
				Checksum:     info.Checksum,
				EncryptedKey: info.EncryptedKey,
			}}
		}
		return chunks, resolvedID, nil

	default:
		return nil, sessionID, &TransferError{Code: TransferErrPayloadInvalid, Message: "unsupported transfer mode"}
	}
}

func parseChunksFromResponse(raw json.RawMessage, sessionID string, fallbackAccount model.ID, fallbackPubKey string) ([]TransferChunkDescriptor, string, error) {
	obj := decodeObject(raw)
	trimmed := bytes.TrimSpace(obj)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("{}")) || bytes.Equal(trimmed, []byte("null")) {
		return nil, sessionID, nil
	}
	var env struct {
		SyncID       string                    `json:"syncId"`
		SyncSession  string                    `json:"sync_session"`
		Chunks       []TransferChunkDescriptor `json:"chunks"`
		UID          model.ID                  `json:"uid"`
		MsgURL       string                    `json:"msgUrl"`
		URL          string                    `json:"url"`
		FileName     string                    `json:"file_name"`
		Checksum     string                    `json:"checksum"`
		ChecksumCode string                    `json:"checksum_code"`
		PublicKey    string                    `json:"public_key"`
		EncryptedKey string                    `json:"encrypted_key"`
	}
	if err := json.Unmarshal(trimmed, &env); err != nil {
		return nil, sessionID, &TransferError{Code: TransferErrPayloadInvalid, Message: "invalid transfer response JSON", Err: err}
	}
	resolvedID := firstTransferNonEmpty(env.SyncID, env.SyncSession, sessionID)
	if len(env.Chunks) > 0 {
		declaredTotal := initialTransferCount(env.Chunks)
		out := make([]TransferChunkDescriptor, 0, len(env.Chunks))
		for _, c := range env.Chunks {
			if c.SessionID == "" {
				c.SessionID = resolvedID
			}
			if c.TotalChunks == 0 {
				c.TotalChunks = declaredTotal
			}
			out = append(out, c)
		}
		return out, resolvedID, nil
	}
	singleURL := firstTransferNonEmpty(env.MsgURL, env.URL)
	if singleURL != "" {
		cs := firstTransferNonEmpty(env.ChecksumCode, env.Checksum)
		uid := env.UID
		if uid.IsEmpty() {
			uid = fallbackAccount
		}
		return []TransferChunkDescriptor{{
			SessionID:    resolvedID,
			ChunkIndex:   0,
			TotalChunks:  1,
			IsLast:       true,
			AccountID:    uid,
			PublicKey:    firstTransferNonEmpty(env.PublicKey, fallbackPubKey),
			FileName:     env.FileName,
			URL:          singleURL,
			Checksum:     cs,
			EncryptedKey: env.EncryptedKey,
		}}, resolvedID, nil
	}
	return nil, resolvedID, nil
}

func (m *PhoneTransferManager) waitForMobileConfirm(ctx context.Context) error {
	deadline := m.beginTransferWait(ctx, true)
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return transferWaitError(ctx, true)
		case <-timer.C:
			return transferWaitError(ctx, true)
		case status := <-m.confirmCh:
			if status == MobileStatusConfirmed || status == MobileStatusBypassConfirmed {
				m.finishTransferWait()
				return nil
			}
			if err := mobileTransferError(status); err != nil {
				return err
			}
		case err := <-m.batchErrCh:
			return err
		}
	}
}

func (m *PhoneTransferManager) receiveVerifyDecryptImport(ctx context.Context, mode TransferMode, sessionID, stageDir string, initial []TransferChunkDescriptor) error {
	m.transition(TransferReceiving)

	// Collect either pre-returned chunks or streaming chunks delivered via HandleControlEvent / PushChunk.
	queue := slices.Clone(initial)
	if len(queue) > 0 {
		declared := initialTransferCount(queue)
		m.mu.Lock()
		m.totalChunks = max(m.totalChunks, declared)
		m.mu.Unlock()
	}

	nextChunk := func() (TransferChunkDescriptor, bool, error) {
		if len(queue) > 0 {
			c := queue[0]
			queue = queue[1:]
			return c, true, nil
		}
		// Check if all expected chunks have been received.
		m.mu.Lock()
		done := m.totalChunks > 0 && len(m.seenChunks) >= m.totalChunks
		m.mu.Unlock()
		if done {
			return TransferChunkDescriptor{}, false, nil
		}
		return m.waitForTransferBatch(ctx)
	}

	for {
		desc, ok, err := nextChunk()
		if err != nil {
			return err
		}
		if !ok {
			break
		}
		// Ignore status-wakeup empty descriptor.
		if desc.URL == "" && len(desc.InlineCipher) == 0 && desc.Checksum == "" {
			continue
		}
		if desc.ChunkIndex < 0 || desc.ChunkIndex >= MaxTransferChunks {
			return &TransferError{Code: TransferErrPayloadInvalid, Message: fmt.Sprintf("chunk index %d out of bounds", desc.ChunkIndex)}
		}
		if desc.TotalChunks > MaxTransferChunks {
			return &TransferError{Code: TransferErrSizeLimit, Message: "total chunks exceeds safety bound", Err: ErrTransferSizeLimit}
		}

		// Account and public-key binding check BEFORE downloading or decrypting.
		// For syncmsg_info (FromSyncMsgInfo / RawUID), data.uid is Mobile's
		// un-noised rawUid (plainUserId), NOT PC-noised selfID; authenticate
		// strictly by matching session public_key == desc.PublicKey!
		if desc.FromSyncMsgInfo || !desc.RawUID.IsEmpty() {
			if m.pubKeyEncoded != "" && (desc.PublicKey == "" || desc.PublicKey != m.pubKeyEncoded) {
				return &TransferError{Code: TransferErrPublicKeyMismatch, Message: "syncmsg_info public key does not match session key", Err: ErrTransferPublicKeyMismatch}
			}
			if !desc.RawUID.IsEmpty() {
				m.mu.Lock()
				m.rawUID = desc.RawUID
				m.mu.Unlock()
			}
		} else {
			if !desc.AccountID.IsEmpty() && desc.AccountID != m.selfID {
				return &TransferError{Code: TransferErrAccountMismatch, Message: fmt.Sprintf("chunk account %s != active account %s", desc.AccountID, m.selfID), Err: ErrTransferAccountMismatch}
			}
			if desc.PublicKey != "" && m.pubKeyEncoded != "" && desc.PublicKey != m.pubKeyEncoded {
				return &TransferError{Code: TransferErrPublicKeyMismatch, Message: "chunk public key does not match session key", Err: ErrTransferPublicKeyMismatch}
			}
		}

		// Duplicate chunk idempotency vs conflict check.
		normChecksum := strings.ToLower(strings.TrimSpace(desc.Checksum))
		m.mu.Lock()
		prevChecksum, alreadySeen := m.seenChunks[desc.ChunkIndex]
		err = m.acceptTransferCountLocked(desc.ChunkIndex, desc.TotalChunks, desc.IsLast)
		m.mu.Unlock()
		if err != nil {
			return err
		}
		if alreadySeen {
			if prevChecksum == normChecksum && normChecksum != "" {
				m.mu.Lock()
				m.duplicateChunks++
				m.mu.Unlock()
				m.emitSnapshot()
				continue
			}
			return &TransferError{Code: TransferErrChunkConflict, Message: fmt.Sprintf("duplicate chunk %d arrived with conflicting checksum", desc.ChunkIndex), Err: ErrTransferChunkConflict}
		}

		// Receive ciphertext into isolated staging file.
		m.transition(TransferReceiving)
		cipherBytes := desc.InlineCipher
		if len(cipherBytes) == 0 {
			cipherBytes, err = m.downloadPhonePackage(ctx, mode, desc.ChunkIndex, desc.URL)
			if err != nil {
				return err
			}
		}
		if len(cipherBytes) == 0 || len(cipherBytes) > MaxTransferPackageBytes {
			return &TransferError{Code: TransferErrSizeLimit, Message: "chunk payload size out of bounds", Err: ErrTransferSizeLimit}
		}
		m.mu.Lock()
		m.chunkBytes, m.chunkSize = 0, 0
		m.receivedBytes += int64(len(cipherBytes))
		if mode == ModePhoneTransferV1 && desc.FromSyncMsgInfo {
			m.v1 = transferV1Progress{Downloaded: true, HasInfo: desc.DBInfoValid, Format: desc.DBFormat, Threads: desc.DBMsgThreads, Expected: desc.DBMsgTotal}
		}
		m.mu.Unlock()
		m.emitSnapshot()
		stageFile := filepath.Join(stageDir, fmt.Sprintf("chunk-%05d.enc", desc.ChunkIndex))
		if err := transferWriteFileAtomic(stageFile, cipherBytes); err != nil {
			return &TransferError{Code: TransferErrImportRollback, Message: "write staged chunk failed", Err: err}
		}

		// Verify checksum before touching decryption or SQLite.
		// Real Sync V2 upload_batch payloads authenticate via AEAD and omit a separate checksum field.
		m.transition(TransferVerifying)
		skipChecksum := mode == ModePhoneTransferV2 && normChecksum == "" && desc.BatchType != ""
		if !skipChecksum {
			if err := m.codec.VerifyChecksum(cipherBytes, desc.Checksum); err != nil {
				_ = os.Remove(stageFile)
				return err
			}
		}

		// Decrypt session key (if needed) and chunk payload.
		m.transition(TransferDecrypting)
		var aesKey []byte
		kind := syncwire.DetectSyncV1Container(cipherBytes)
		// A live syncmsg_info describes one phone database, not the
		// application's test envelope. The native PC reader only receives
		// an already verified file and the current session's package key.
		if mode == ModePhoneTransferV1 && desc.FromSyncMsgInfo && m.openV1 != nil && kind != syncwire.SyncV1ContainerSQLite {
			if len(queue) != 0 || desc.ChunkIndex != 0 || desc.TotalChunks != 1 || !desc.IsLast {
				return v1StageError(TransferErrPayloadInvalid, "inconsistent transfer chunk boundary")
			}
			cipherBytes = nil
			return m.importV1Package(ctx, stageFile, desc, normChecksum)
		}
		if strings.TrimSpace(desc.EncryptedKey) != "" || len(m.sessionAESKey) > 0 {
			aesKey, err = m.resolveSessionKey(desc.EncryptedKey)
			if err != nil {
				_ = os.Remove(stageFile)
				return err
			}
		} else if kind != syncwire.SyncV1ContainerSQLite && kind != syncwire.SyncV1ContainerZDB4 {
			aesKey, err = m.resolveSessionKey(desc.EncryptedKey)
			if err != nil {
				_ = os.Remove(stageFile)
				return err
			}
		}
		chunkSessionID := firstTransferNonEmpty(desc.SessionID, sessionID)
		decryptAcct := m.selfID
		if (desc.FromSyncMsgInfo || !desc.RawUID.IsEmpty()) && !desc.RawUID.IsEmpty() &&
			(kind == syncwire.SyncV1ContainerSQLite || kind == syncwire.SyncV1ContainerZDB4) {
			decryptAcct = desc.RawUID
		}
		// Keep temporary SQLite files on the selected profile volume. This
		// directory is removed on success, interruption and orphan cleanup.
		codec := m.codec
		if d, ok := codec.(DefaultTransferCodec); ok {
			d.sqliteDir = stageDir
			codec = d
		}
		payload, err := codec.DecryptChunk(aesKey, decryptAcct, chunkSessionID, desc.ChunkIndex, cipherBytes)
		if err != nil && (desc.FromSyncMsgInfo || !desc.RawUID.IsEmpty()) && !desc.RawUID.IsEmpty() && decryptAcct != desc.RawUID {
			if altPayload, altErr := codec.DecryptChunk(aesKey, desc.RawUID, chunkSessionID, desc.ChunkIndex, cipherBytes); altErr == nil {
				payload, err = altPayload, nil
			}
		}
		if err != nil {
			_ = os.Remove(stageFile)
			return err
		}
		// Double-check decrypted payload account binding (accepting verified mobile rawUid/rawUIN alongside PC selfID).
		if !m.isValidPayloadAccount(payload.AccountID, desc) {
			_ = os.Remove(stageFile)
			return &TransferError{Code: TransferErrAccountMismatch, Message: fmt.Sprintf("decrypted payload account %s != active account %s", payload.AccountID, m.selfID), Err: ErrTransferAccountMismatch}
		}

		// Import transactionally with dedup + checkpoint in the same SQLite tx.
		m.transition(TransferImporting)
		m.mu.Lock()
		// Some streaming descriptors omit the count. The verified package
		// can supply it, but must never contradict an earlier boundary.
		if err := m.acceptTransferCountLocked(desc.ChunkIndex, payload.TotalChunks, false); err != nil {
			m.mu.Unlock()
			_ = os.Remove(stageFile)
			return err
		}
		cp := m.buildCheckpointLocked()
		if cp.ReceivedChunks == nil {
			cp.ReceivedChunks = make(map[int]string)
		}
		cp.ReceivedChunks[desc.ChunkIndex] = normChecksum
		if payload.MaxSeq > cp.MaxSeq {
			cp.MaxSeq = payload.MaxSeq
		}
		if payload.MinSeq > 0 && (cp.MinSeq == 0 || payload.MinSeq < cp.MinSeq) {
			cp.MinSeq = payload.MinSeq
		}
		cp.ImportedCommitted = len(queue) == 0 && completeTransferIndices(cp.ReceivedChunks, m.totalChunks)
		m.mu.Unlock()

		rep, err := m.store.ImportTransferBatch(ctx, m.selfID, payload.Messages, &cp)
		if err != nil {
			_ = os.Remove(stageFile)
			return err
		}
		_ = os.Remove(stageFile)

		m.mu.Lock()
		m.seenChunks[desc.ChunkIndex] = normChecksum
		m.importedMessages += rep.Imported
		m.deduplicatedMsgs += rep.Deduplicated
		m.recallsApplied += rep.RecallsApplied
		m.importedCommitted = cp.ImportedCommitted
		m.mu.Unlock()
		m.emitSnapshot()

		if cp.ImportedCommitted {
			break
		}
	}

	m.mu.Lock()
	received := len(m.seenChunks)
	expected := m.totalChunks
	complete := completeTransferIndices(m.seenChunks, expected)
	m.importedCommitted = complete
	m.mu.Unlock()
	if !complete {
		return &TransferError{Code: TransferErrPayloadInvalid, Message: fmt.Sprintf("incomplete transfer: received %d/%d chunks", received, expected)}
	}
	_ = mode
	return nil
}

type persistedSync2IK struct {
	PublicKey  string `json:"pub"`
	PrivateKey string `json:"priv"`
}

// Sync2SessionPublicKeys returns the active Sync V2 persistent identity public
// key (ik) and ephemeral public key (ek) as standard base64 strings.
func (m *PhoneTransferManager) Sync2SessionPublicKeys() (ikB64, ekB64 string) {
	if m == nil {
		return "", ""
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.sync2IK.PublicKey) > 0 {
		ikB64 = base64.StdEncoding.EncodeToString(m.sync2IK.PublicKey)
	}
	if len(m.sync2EK.PublicKey) > 0 {
		ekB64 = base64.StdEncoding.EncodeToString(m.sync2EK.PublicKey)
	}
	return ikB64, ekB64
}

func (m *PhoneTransferManager) activeSync2EKPublic() []byte {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.sync2EK.PublicKey)
}

func (m *PhoneTransferManager) sync2CryptoEngine() (*ZProtoSyncEngine, error) {
	m.mu.Lock()
	eng := m.sync2Engine
	m.mu.Unlock()
	if eng != nil {
		return eng, nil
	}
	eng, err := DefaultZProtoSyncEngine()
	if err != nil {
		return nil, &TransferError{Code: TransferErrDecryptFailed, Message: "init libzproto WASM engine failed", Err: errors.Join(ErrTransferDecryptFailed, err)}
	}
	m.mu.Lock()
	if m.sync2Engine == nil {
		m.sync2Engine = eng
	} else {
		eng = m.sync2Engine
	}
	m.mu.Unlock()
	return eng, nil
}

// prepareSync2Keys loads (or generates and persists in encrypted local archive
// preferences) the device's Sync V2 identity keypair (ik) and generates a fresh
// ephemeral keypair (ek) via Real Zalo PC's embedded libzproto_wasm_bg.wasm.
func (m *PhoneTransferManager) prepareSync2Keys(ctx context.Context) (ik, ek ZProtoKeyPair, err error) {
	eng, err := m.sync2CryptoEngine()
	if err != nil {
		return ZProtoKeyPair{}, ZProtoKeyPair{}, err
	}
	var saved persistedSync2IK
	if m.store != nil && m.store.ReadTransferCheckpoint(transferSync2IKPrefKey, &saved) == nil {
		pub, perr := base64.StdEncoding.DecodeString(strings.TrimSpace(saved.PublicKey))
		priv, qerr := base64.StdEncoding.DecodeString(strings.TrimSpace(saved.PrivateKey))
		if perr == nil && qerr == nil && len(pub) == 33 && len(priv) == 32 {
			ik = ZProtoKeyPair{PublicKey: pub, PrivateKey: priv}
		}
	}
	if len(ik.PublicKey) != 33 || len(ik.PrivateKey) != 32 {
		ik, err = eng.GenerateEd25519KeyPair(ctx)
		if err != nil {
			return ZProtoKeyPair{}, ZProtoKeyPair{}, &TransferError{Code: TransferErrDecryptFailed, Message: "generate Sync V2 identity keypair failed", Err: errors.Join(ErrTransferDecryptFailed, err)}
		}
		if m.store != nil {
			_ = m.store.WriteTransferCheckpoint(transferSync2IKPrefKey, persistedSync2IK{
				PublicKey:  base64.StdEncoding.EncodeToString(ik.PublicKey),
				PrivateKey: base64.StdEncoding.EncodeToString(ik.PrivateKey),
			})
		}
	}
	ek, err = eng.GenerateEd25519KeyPair(ctx)
	if err != nil {
		return ZProtoKeyPair{}, ZProtoKeyPair{}, &TransferError{Code: TransferErrDecryptFailed, Message: "generate Sync V2 ephemeral keypair failed", Err: errors.Join(ErrTransferDecryptFailed, err)}
	}
	return ik, ek, nil
}

func (m *PhoneTransferManager) rotateSync2EphemeralKey(ctx context.Context) (ZProtoKeyPair, error) {
	eng, err := m.sync2CryptoEngine()
	if err != nil {
		return ZProtoKeyPair{}, err
	}
	ek, err := eng.GenerateEd25519KeyPair(ctx)
	if err != nil {
		return ZProtoKeyPair{}, &TransferError{Code: TransferErrDecryptFailed, Message: "rotate Sync V2 ephemeral keypair failed", Err: errors.Join(ErrTransferDecryptFailed, err)}
	}
	m.mu.Lock()
	if len(m.sync2EK.PrivateKey) > 0 {
		clear(m.sync2EK.PrivateKey)
	}
	if len(m.sync2SessionRec) > 0 {
		clear(m.sync2SessionRec)
		m.sync2SessionRec = nil
	}
	m.sync2EK = ek
	m.pubKeyEncoded = base64.StdEncoding.EncodeToString(ek.PublicKey)
	m.mu.Unlock()
	return ek, nil
}

// generateSync2SessionID returns a 32-character random alphanumeric session ID
// matching Real Zalo PC's Ot.i.generateRandomString(32) (shared-worker.js@285620).
func generateSync2SessionID() string {
	const alphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return fmt.Sprintf("sync2%027d", time.Now().UnixNano())
	}
	out := make([]byte, 32)
	for i, b := range raw {
		out[i] = alphabet[int(b)%len(alphabet)]
	}
	return string(out)
}

func parseSyncV2BatchType(raw string) int {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "2", "metadataembedded", "metadata_embedded", "metadata":
		return zalo.SyncV2BatchMetadataEmbedded
	case "1", "message":
		return zalo.SyncV2BatchMessage
	default:
		return 0
	}
}

func isSyncV2MetadataPartition(scopes []event.SyncV2Scope) bool {
	if len(scopes) == 0 {
		return false
	}
	for _, sc := range scopes {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(sc.Partition)), "metadata_") {
			return true
		}
	}
	return false
}

func (m *PhoneTransferManager) requestSyncV2Session(ctx context.Context, sessionID, dbType string, partitions []string, tempKey string, ussIdx int, coverage *syncV2Coverage) ([]TransferChunkDescriptor, string, error) {
	cfg := m.phonePolicy()
	if dbType == "" {
		dbType = "conversation"
	}
	m.mu.Lock()
	ikPub := slices.Clone(m.sync2IK.PublicKey)
	ekPub := slices.Clone(m.sync2EK.PublicKey)
	m.sync2DBType = dbType
	m.sync2USSIdx = ussIdx
	policy := cfg.V2ManualQuery
	if m.uiPhoneSyncSourceSet && m.uiPhoneSyncSource == phoneSyncAuto {
		policy = cfg.V2AutoQuery
	}
	m.mu.Unlock()

	if len(ikPub) == 0 || len(ekPub) == 0 {
		return nil, sessionID, &TransferError{Code: TransferErrDecryptFailed, Message: "missing Sync V2 ek/ik public keys", Err: ErrTransferDecryptFailed}
	}

	queries, priority, err := syncV2Plan(policy, dbType, partitions, time.Now())
	if err != nil {
		return nil, sessionID, err
	}
	if coverage != nil {
		coverage.from, _ = queries[0]["from"].(int64)
		for _, query := range queries {
			p, _ := query["partition"].(string)
			if limit, ok := query["limit"].(int); ok && limit > 0 && limit < syncV2All {
				if left, exists := coverage.remaining[p]; exists && left > 0 {
					limit = min(limit, left)
				}
				query["limit"] = limit
				coverage.remaining[p] = limit
			}
			if to, ok := coverage.cursor[p]; ok && to >= coverage.from && to < syncV2MaxSafeTS {
				query["to"] = to
			}
		}
	}

	reqID := fmt.Sprintf("%d", time.Now().UnixNano())
	reqData := map[string]any{
		"syncId":     sessionID,
		"syncType":   zalo.SyncV2TypeFull,
		"ek":         base64.StdEncoding.EncodeToString(ekPub),
		"ik":         base64.StdEncoding.EncodeToString(ikPub),
		"toDevice":   zalo.SyncV2DeviceMobile,
		"tempKey":    tempKey,
		"deviceName": m.pcName,
		"req": map[string]any{
			"type":      dbType,
			"priority":  priority,
			"queries":   queries,
			"batchSize": cfg.V2TransferBatchSize,
		},
		"ver":    zalo.SyncV2ProtocolVersion,
		"ussidx": ussIdx,
	}
	phase := "conversation"
	if dbType == "message" {
		phase = "message"
	}
	m.traceCall(fmt.Sprintf("WS 590 · request_sync · %s · queries=%d · batchSize=%d · ussidx=%d · limit=%d · priority=%d", phase, len(queries), cfg.V2TransferBatchSize, ussIdx, queries[0]["limit"], priority))
	raw, err := m.api.RequestTransferSyncV2(ctx, map[string]any{
		"reqId": reqID,
		"data":  reqData,
	})
	if err != nil {
		err = m.syncRPCError("WS 590", err)
		var apiErr *zalo.APIError
		if errors.As(err, &apiErr) {
			m.mu.Lock()
			m.requestErrorCode = apiErr.ErrorCode
			m.mu.Unlock()
			return nil, sessionID, &TransferError{Code: TransferErrServerRejected, Message: "WS 590 rejected", Err: err}
		}
		return nil, sessionID, &TransferError{Code: TransferErrNetwork, Message: "RequestTransferSyncV2 failed", Err: err}
	}
	chunks, resolvedID, parseErr := parseChunksFromResponse(raw, sessionID, m.selfID, "")
	if parseErr == nil {
		m.traceCall("WS 590 · server_ack")
	}
	return chunks, resolvedID, parseErr
}

func (m *PhoneTransferManager) runSyncV2Flow(ctx context.Context, opts PhoneTransferOptions, initialSessionID string) (string, error) {
	dbType := strings.ToLower(strings.TrimSpace(opts.SyncV2DBType))
	if dbType == "" {
		if len(opts.SyncV2Partitions) > 0 || len(opts.InitialChunks) > 0 {
			dbType = "message"
		} else {
			dbType = "conversation"
		}
	}

	return m.runSyncV2Requests(ctx, opts, initialSessionID, dbType)
}

type stagedV2Chunk struct {
	desc      TransferChunkDescriptor
	stageFile string
	dedupKey  string
}

func (m *PhoneTransferManager) resolveSync2GlobalIDs(ctx context.Context, chunk syncwire.Sync2MessageChunk) (map[string]model.ID, error) {
	resolved := make(map[string]model.ID)
	if !m.rawUIN.IsEmpty() && !m.selfID.IsEmpty() {
		resolved[m.rawUIN.String()] = m.selfID
	}
	userIDs, groupIDs := CollectSync2GlobalIDs(chunk)
	if resolver, ok := m.api.(TransferGlobalIDResolver); ok && len(userIDs) > 0 {
		mapped, err := resolver.ResolveGlobalUserIDs(ctx, userIDs)
		if err != nil {
			return nil, &TransferError{Code: TransferErrNetwork, Message: "resolve user partitions failed", Err: err}
		}
		for k, v := range mapped {
			if validID(v) {
				resolved[k] = v
			}
		}
	}
	if resolver, ok := m.api.(syncV2GroupResolver); ok && len(groupIDs) > 0 {
		mapped, err := resolver.ResolveGlobalGroupIDs(ctx, groupIDs)
		if err != nil {
			return nil, &TransferError{Code: TransferErrNetwork, Message: "resolve group partitions failed", Err: err}
		}
		for k, v := range mapped {
			if validID(v) {
				resolved["group/"+k] = v
			}
		}
	}
	m.mu.Lock()
	sendToMe := model.ID(strings.TrimPrefix(m.sendToMeID.String(), "u"))
	m.mu.Unlock()
	for _, p := range chunk.Partitions {
		raw, group := ParseSync2PartitionID(p.ID)
		if !group && validID(sendToMe) && (resolved[raw] == m.selfID || model.ID(raw) == m.selfID) {
			resolved["oneone/"+raw] = sendToMe
		}
		if !group && len(p.Messages) > 0 && !validID(model.ID(raw)) && !validID(resolved[raw]) {
			return nil, &TransferError{Code: TransferErrPartial, Message: "unresolved direct partition"}
		}
	}
	return resolved, nil
}

func (m *PhoneTransferManager) decryptSyncV2Blob(ctx context.Context, batchType int, cipherBytes []byte, isMetaPartition bool) ([][]byte, error) {
	eng, err := m.sync2CryptoEngine()
	if err != nil {
		return nil, err
	}
	frames, err := syncwire.SplitSyncV2Frames(cipherBytes)
	if err != nil {
		return nil, &TransferError{Code: TransferErrDecryptFailed, Message: "invalid Sync V2 frame stream", Err: errors.Join(ErrTransferDecryptFailed, err)}
	}
	m.mu.Lock()
	ik := ZProtoKeyPair{
		PublicKey:  slices.Clone(m.sync2IK.PublicKey),
		PrivateKey: slices.Clone(m.sync2IK.PrivateKey),
	}
	ekPriv := slices.Clone(m.sync2EK.PrivateKey)
	sessionRec := slices.Clone(m.sync2SessionRec)
	m.mu.Unlock()
	defer clear(ik.PrivateKey)
	defer clear(ekPriv)
	defer clear(sessionRec)

	var protoPayloads [][]byte
	for i, frame := range frames {
		useMeta := batchType == zalo.SyncV2BatchMetadataEmbedded || (batchType == 0 && len(sessionRec) == 0)
		var plain []byte
		if useMeta && i == 0 {
			res, derr := eng.Sync2DecryptMetadata(ctx, frame, ik.PublicKey, ik.PrivateKey, ekPriv, "")
			if derr != nil {
				return nil, &TransferError{Code: TransferErrDecryptFailed, Message: "Sync V2 MetadataEmbedded WASM decrypt failed", Err: errors.Join(ErrTransferDecryptFailed, derr)}
			}
			sessionRec = slices.Clone(res.SessionRecord)
			m.mu.Lock()
			m.sync2SessionRec = slices.Clone(res.SessionRecord)
			m.mu.Unlock()
			plain = res.Plaintext
			if len(plain) == 0 {
				continue
			}
			if !syncwire.HasZstdMagic(plain) {
				if isMetaPartition {
					continue
				}
				return nil, &TransferError{Code: TransferErrDecryptFailed, Message: "Sync V2 MetadataEmbedded plaintext is not valid Zstd", Err: ErrTransferDecryptFailed}
			}
		} else {
			if len(sessionRec) == 0 {
				return nil, &TransferError{Code: TransferErrDecryptFailed, Message: "Sync V2 sessionRecord missing before Message decrypt", Err: ErrTransferDecryptFailed}
			}
			res, derr := eng.Sync2DecryptMessage(ctx, frame, sessionRec)
			if derr != nil {
				return nil, &TransferError{Code: TransferErrDecryptFailed, Message: "Sync V2 Message WASM decrypt failed", Err: errors.Join(ErrTransferDecryptFailed, derr)}
			}
			plain = res.Plaintext
			if len(plain) == 0 {
				continue
			}
		}

		protoBytes, zerr := syncwire.DecompressSyncV2Zstd(plain, syncwire.MaxSyncV2DecompressedBytes)
		clear(plain)
		if zerr != nil {
			return nil, &TransferError{Code: TransferErrPayloadInvalid, Message: "Sync V2 Zstd decompress failed", Err: zerr}
		}
		protoPayloads = append(protoPayloads, protoBytes)
	}
	return protoPayloads, nil
}

func (m *PhoneTransferManager) receiveVerifyDecryptImportV2(ctx context.Context, sessionID, stageDir string, initial []TransferChunkDescriptor, dbType string, scopes *syncV2Coverage) ([]string, error) {
	m.transition(TransferReceiving)

	queue := slices.Clone(initial)
	if len(queue) > 0 {
		declared := initialTransferCount(queue)
		m.mu.Lock()
		m.totalChunks = max(m.totalChunks, declared)
		m.mu.Unlock()
	}

	var discoveredConvs []string
	seenConv := make(map[string]struct{})
	var pendingMsgs []stagedV2Chunk
	pendingChecksums := make(map[int]string)

	cleanupPending := func() {
		for _, p := range pendingMsgs {
			_ = os.Remove(p.stageFile)
		}
		pendingMsgs = nil
		clear(pendingChecksums)
	}
	defer cleanupPending()

	processV2Chunk := func(desc TransferChunkDescriptor, cipherBytes []byte, stageFile, dedupKey string, batchType int) error {
		m.transition(TransferDecrypting)
		protoChunks, derr := m.decryptSyncV2Blob(ctx, batchType, cipherBytes, isSyncV2MetadataPartition(desc.Scopes))
		if derr != nil {
			_ = os.Remove(stageFile)
			return derr
		}

		var entries []TransferMessageEntry
		unmappedRows := 0
		counts := make(syncV2BatchRows)
		for _, protoBytes := range protoChunks {
			if dbType == "conversation" && !syncwire.IsSync2MessageChunkWire(protoBytes) {
				convChunk, perr := syncwire.UnmarshalSync2ConversationChunk(protoBytes)
				if perr != nil {
					_ = os.Remove(stageFile)
					return &TransferError{Code: TransferErrPayloadInvalid, Message: "decode Sync2.Conversation.SyncChunk failed", Err: perr}
				}
				for _, conv := range convChunk.Conversations {
					partKey := conv.PartitionKey()
					if partKey == "" {
						continue
					}
					if _, exists := seenConv[partKey]; !exists {
						seenConv[partKey] = struct{}{}
						discoveredConvs = append(discoveredConvs, partKey)
					}
				}
				continue
			}

			msgChunk, perr := syncwire.UnmarshalSync2MessageChunk(protoBytes)
			if perr != nil {
				_ = os.Remove(stageFile)
				return &TransferError{Code: TransferErrPayloadInvalid, Message: "decode Sync2.Message.SyncChunk failed", Err: perr}
			}
			for _, part := range msgChunk.Partitions {
				scopes.rowsInQuery(counts, part.ID, part.Messages)
			}
			globalToPC, resolveErr := m.resolveSync2GlobalIDs(ctx, msgChunk)
			if resolveErr != nil {
				return resolveErr
			}
			_, authoritative := m.api.(syncV2GroupResolver)
			filtered, missing := filterV2MessageGroups(msgChunk, globalToPC, authoritative)
			unmappedRows += missing
			chunkEntries := Sync2MessageChunkToTransferEntries(filtered, m.selfID, m.rawUIN, globalToPC)
			entries = append(entries, chunkEntries...)
		}

		m.transition(TransferImporting)
		var rep TransferImportReport
		if len(entries) > 0 || unmappedRows > 0 || dbType != "conversation" {
			m.mu.Lock()
			cp := m.buildCheckpointLocked()
			cp.V2.UnmappedRows += unmappedRows
			if cp.ReceivedChunks == nil {
				cp.ReceivedChunks = make(map[int]string)
			}
			cp.ReceivedChunks[desc.ChunkIndex] = dedupKey
			cp.ImportedCommitted = false
			m.mu.Unlock()

			var ierr error
			rep, ierr = m.store.ImportTransferBatch(ctx, m.selfID, entries, &cp)
			if ierr != nil {
				_ = os.Remove(stageFile)
				return ierr
			}
		}
		_ = os.Remove(stageFile)

		m.mu.Lock()
		m.seenChunks[desc.ChunkIndex] = dedupKey
		m.markV2DownloadedLocked(desc)
		m.importedMessages += rep.Imported
		m.deduplicatedMsgs += rep.Deduplicated
		m.recallsApplied += rep.RecallsApplied
		m.v2.UnmappedRows += unmappedRows
		m.v2.addImport(rep)
		m.mu.Unlock()
		// Only verified, committed data can satisfy a requested range.
		if dbType == "message" {
			scopes.observePage(desc.ChunkIndex, desc.Scopes, counts, batchType == zalo.SyncV2BatchMetadataEmbedded)
		}
		m.emitSnapshot()
		return nil
	}

	nextChunk := func() (TransferChunkDescriptor, bool, error) {
		if len(queue) > 0 {
			c := queue[0]
			queue = queue[1:]
			return c, true, nil
		}
		m.mu.Lock()
		received := len(m.seenChunks)
		total := m.totalChunks
		m.mu.Unlock()
		if total > 0 && received+len(pendingMsgs) >= total {
			return TransferChunkDescriptor{}, false, nil
		}
		return m.waitForTransferBatch(ctx)
	}

	for {
		desc, ok, err := nextChunk()
		if err != nil {
			if classifyTransferErr(err) == TransferErrReceiveTimeout {
				m.mu.Lock()
				missingEnd := len(m.seenChunks) > 0 && m.totalChunks == 0
				m.mu.Unlock()
				if missingEnd {
					err = &TransferError{Code: TransferErrReceiveTimeout, Message: "missing Sync V2 final boundary", Err: err}
				}
			}
			return nil, err
		}
		if !ok {
			break
		}
		if desc.URL == "" && len(desc.InlineCipher) == 0 && desc.Checksum == "" {
			continue
		}
		if desc.SessionID != "" && desc.SessionID != sessionID {
			continue
		}
		if desc.ChunkIndex < 0 || desc.ChunkIndex >= MaxTransferChunks {
			return nil, &TransferError{Code: TransferErrPayloadInvalid, Message: fmt.Sprintf("chunk index %d out of bounds", desc.ChunkIndex)}
		}
		if desc.TotalChunks > MaxTransferChunks {
			return nil, &TransferError{Code: TransferErrSizeLimit, Message: "total chunks exceeds safety bound", Err: ErrTransferSizeLimit}
		}

		// Account and public-key binding check BEFORE downloading or decrypting.
		if !desc.AccountID.IsEmpty() && desc.AccountID != m.selfID && (m.rawUIN.IsEmpty() || desc.AccountID != m.rawUIN) {
			return nil, &TransferError{Code: TransferErrAccountMismatch, Message: fmt.Sprintf("chunk account %s != active account %s", desc.AccountID, m.selfID), Err: ErrTransferAccountMismatch}
		}
		if desc.PublicKey != "" && m.pubKeyEncoded != "" && desc.PublicKey != m.pubKeyEncoded {
			return nil, &TransferError{Code: TransferErrPublicKeyMismatch, Message: "chunk public key does not match Sync V2 session key", Err: ErrTransferPublicKeyMismatch}
		}

		normChecksum := strings.ToLower(strings.TrimSpace(desc.Checksum))
		m.mu.Lock()
		prevKey, alreadySeen := m.seenChunks[desc.ChunkIndex]
		if !alreadySeen {
			prevKey, alreadySeen = pendingChecksums[desc.ChunkIndex]
		}
		err = m.acceptTransferCountLocked(desc.ChunkIndex, desc.TotalChunks, desc.IsLast)
		if err == nil && alreadySeen {
			if notice, ok := v2NoticeIdentity(desc); ok && m.v2Notices[notice] {
				m.duplicateChunks++
				m.mu.Unlock()
				continue
			}
		}
		m.mu.Unlock()
		if err != nil {
			return nil, err
		}

		var cipherBytes []byte
		if alreadySeen {
			if normChecksum != "" {
				if prevKey == normChecksum {
					m.mu.Lock()
					m.duplicateChunks++
					m.mu.Unlock()
					m.emitSnapshot()
					continue
				}
				return nil, &TransferError{Code: TransferErrChunkConflict, Message: fmt.Sprintf("duplicate chunk %d arrived with conflicting checksum", desc.ChunkIndex), Err: ErrTransferChunkConflict}
			}
			// Checksum omitted on real Sync V2 batches: compare SHA-256 of ciphertext.
			cipherBytes = desc.InlineCipher
			if len(cipherBytes) == 0 {
				cipherBytes, err = m.api.DownloadChunk(ctx, desc.URL)
				if err != nil {
					return nil, &TransferError{Code: TransferErrNetwork, Message: fmt.Sprintf("download chunk %d failed", desc.ChunkIndex), Err: err}
				}
			}
			sum := sha256.Sum256(cipherBytes)
			if prevKey == hex.EncodeToString(sum[:]) {
				m.mu.Lock()
				m.duplicateChunks++
				m.mu.Unlock()
				m.emitSnapshot()
				continue
			}
			return nil, &TransferError{Code: TransferErrChunkConflict, Message: fmt.Sprintf("duplicate chunk %d arrived with conflicting payload", desc.ChunkIndex), Err: ErrTransferChunkConflict}
		}

		// Receive ciphertext into isolated staging file.
		m.transition(TransferReceiving)
		cipherBytes = desc.InlineCipher
		if len(cipherBytes) == 0 {
			cipherBytes, err = m.downloadWithProgress(ctx, desc.URL)
			if err != nil {
				return nil, &TransferError{Code: TransferErrNetwork, Message: fmt.Sprintf("download chunk %d failed", desc.ChunkIndex), Err: err}
			}
		}
		if len(cipherBytes) == 0 || len(cipherBytes) > MaxTransferPackageBytes {
			return nil, &TransferError{Code: TransferErrSizeLimit, Message: "chunk payload size out of bounds", Err: ErrTransferSizeLimit}
		}
		m.mu.Lock()
		m.chunkBytes, m.chunkSize = 0, 0
		m.receivedBytes += int64(len(cipherBytes))
		m.mu.Unlock()
		m.emitSnapshot()
		stageFile := filepath.Join(stageDir, fmt.Sprintf("chunk-%05d.enc", desc.ChunkIndex))
		if err := transferWriteFileAtomic(stageFile, cipherBytes); err != nil {
			return nil, &TransferError{Code: TransferErrImportRollback, Message: "write staged chunk failed", Err: err}
		}

		// Verify optional checksum when present; real Sync V2 AEAD batches omit checksum.
		m.transition(TransferVerifying)
		if normChecksum != "" {
			if err := m.codec.VerifyChecksum(cipherBytes, desc.Checksum); err != nil {
				_ = os.Remove(stageFile)
				return nil, err
			}
		}
		dedupKey := normChecksum
		if dedupKey == "" {
			sum := sha256.Sum256(cipherBytes)
			dedupKey = hex.EncodeToString(sum[:])
		}

		batchType := parseSyncV2BatchType(desc.BatchType)
		m.mu.Lock()
		hasSessionRec := len(m.sync2SessionRec) > 0
		m.mu.Unlock()

		// Out-of-order handling (shared-worker.js waitSessionRecord): if a Message
		// batch arrives before MetadataEmbedded establishes sessionRecord, keep it
		// staged and decrypt/import immediately once MetadataEmbedded arrives.
		if batchType == zalo.SyncV2BatchMessage && !hasSessionRec {
			pendingMsgs = append(pendingMsgs, stagedV2Chunk{
				desc:      desc,
				stageFile: stageFile,
				dedupKey:  dedupKey,
			})
			pendingChecksums[desc.ChunkIndex] = dedupKey
			m.mu.Lock()
			m.markV2DownloadedLocked(desc)
			allArrived := m.totalChunks > 0 && len(m.seenChunks)+len(pendingMsgs) >= m.totalChunks
			m.mu.Unlock()
			if len(queue) == 0 && allArrived {
				break
			}
			continue
		}

		if err := processV2Chunk(desc, cipherBytes, stageFile, dedupKey, batchType); err != nil {
			return nil, err
		}

		// Drain any buffered out-of-order Message chunks once sessionRecord is ready.
		m.mu.Lock()
		hasSessionRec = len(m.sync2SessionRec) > 0
		m.mu.Unlock()
		if hasSessionRec && len(pendingMsgs) > 0 {
			slices.SortFunc(pendingMsgs, func(a, b stagedV2Chunk) int {
				switch {
				case a.desc.ChunkIndex < b.desc.ChunkIndex:
					return -1
				case a.desc.ChunkIndex > b.desc.ChunkIndex:
					return 1
				default:
					return 0
				}
			})
			toDrain := pendingMsgs
			pendingMsgs = nil
			clear(pendingChecksums)
			for _, p := range toDrain {
				rawPending, rerr := os.ReadFile(p.stageFile)
				if rerr != nil {
					_ = os.Remove(p.stageFile)
					return nil, &TransferError{Code: TransferErrImportRollback, Message: "read buffered Sync V2 chunk failed", Err: rerr}
				}
				if err := processV2Chunk(p.desc, rawPending, p.stageFile, p.dedupKey, zalo.SyncV2BatchMessage); err != nil {
					return nil, err
				}
			}
		}

		m.mu.Lock()
		done := len(queue) == 0 && len(pendingMsgs) == 0 && m.totalChunks > 0 && len(m.seenChunks) >= m.totalChunks
		m.mu.Unlock()
		if done {
			break
		}
	}

	if len(pendingMsgs) > 0 {
		return nil, &TransferError{Code: TransferErrDecryptFailed, Message: "Sync V2 session completed without MetadataEmbedded batch", Err: ErrTransferDecryptFailed}
	}
	m.mu.Lock()
	received := len(m.seenChunks)
	expected := m.totalChunks
	complete := completeTransferIndices(m.seenChunks, expected)
	m.mu.Unlock()
	if !complete {
		return nil, &TransferError{Code: TransferErrPayloadInvalid, Message: fmt.Sprintf("incomplete Sync V2 transfer: received %d/%d chunks", received, expected)}
	}
	if missing := scopes.missingResponses(); dbType == "message" && missing > 0 {
		m.traceCall(fmt.Sprintf("V2 · unanswered partitions=%d", missing))
		return nil, &TransferError{Code: TransferErrPartial, Message: "unanswered message partitions"}
	}
	if open := scopes.openRanges(); dbType == "message" && open > 0 {
		m.traceCall(fmt.Sprintf("V2 · incomplete ranges=%d", open))
		return nil, &TransferError{Code: TransferErrPartial, Message: "incomplete message ranges"}
	}
	return discoveredConvs, nil
}

func (m *PhoneTransferManager) isValidPayloadAccount(payloadAcct model.ID, desc TransferChunkDescriptor) bool {
	if payloadAcct == m.selfID {
		return true
	}
	if !m.rawUIN.IsEmpty() && payloadAcct == m.rawUIN {
		return true
	}
	if desc.FromSyncMsgInfo || !desc.RawUID.IsEmpty() {
		// Authenticated by ephemeral session public_key match: mobile payloads
		// carry un-noised rawUid (or omit PC-noised accountId).
		if payloadAcct.IsEmpty() || (!desc.RawUID.IsEmpty() && payloadAcct == desc.RawUID) {
			return true
		}
	}
	return false
}

func (m *PhoneTransferManager) resolveSessionKey(encryptedKey string) ([]byte, error) {
	m.mu.Lock()
	if len(m.sessionAESKey) > 0 {
		keyCopy := slices.Clone(m.sessionAESKey)
		m.mu.Unlock()
		return keyCopy, nil
	}
	priv := m.privKey
	m.mu.Unlock()

	if strings.TrimSpace(encryptedKey) == "" {
		return nil, &TransferError{Code: TransferErrDecryptFailed, Message: "missing encrypted_key for session", Err: ErrTransferDecryptFailed}
	}
	key, err := m.codec.UnwrapKey(priv, encryptedKey)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	m.sessionAESKey = slices.Clone(key)
	m.mu.Unlock()
	return key, nil
}

func (m *PhoneTransferManager) sendCompletionACK(ctx context.Context, mode TransferMode, sessionID, pubPEM string, mediaSyncActions []any) error {
	m.mu.Lock()
	stopped := m.workerCancellationLocked(ctx)
	m.mu.Unlock()
	if stopped != nil {
		return stopped
	}
	switch mode {
	case ModePhoneTransferV1:
		m.traceCall("delete_mobile_snapshot")
		if _, err := m.api.DeleteMobileSnapshot(ctx, map[string]any{
			"public_key": pubPEM,
			"imei":       m.imei,
		}); err != nil {
			return err
		}
		// The PC V1 cleanSync request is keyed by public_key and imei.
		// A locally generated transfer ID is not a server confirm token.
		return nil
	case ModePhoneTransferV2:
		if err := m.disposeV2(ctx, sessionID, SyncDisposeSyncSuccess, "completed"); err != nil {
			return err
		}
		if len(mediaSyncActions) > 0 {
			if _, err := m.api.SyncMediaAction(ctx, map[string]any{"syncList": mediaSyncActions}); err != nil {
				return err
			}
		}
		return nil
	case ModePCBackupRestore:
		if len(mediaSyncActions) > 0 {
			if _, err := m.api.SyncMediaAction(ctx, map[string]any{"syncList": mediaSyncActions}); err != nil {
				return err
			}
		}
		return m.api.ConfirmSyncMsg(ctx, map[string]any{
			"imei": m.imei,
			"bkid": m.backupID,
		})
	default:
		return nil
	}
}

func (m *PhoneTransferManager) buildCheckpointLocked() TransferCheckpoint {
	seen := make(map[int]string, len(m.seenChunks))
	for k, v := range m.seenChunks {
		seen[k] = v
	}
	cp := TransferCheckpoint{
		V1:            m.v1,
		V2:            m.v2,
		SessionID:     m.sessionID,
		Mode:          m.mode,
		AccountID:     m.selfID,
		PublicKey:     m.pubKeyEncoded,
		State:         m.state,
		TotalChunks:   m.totalChunks,
		ReceivedBytes: m.receivedBytes + m.chunkBytes, PriorChunks: m.previousChunks,
		LastSignal: m.lastControlEvent, LastSignalCode: m.lastControlCode, LastSignalMS: transferMillis(m.lastControlAt),
		RequestStartedMS: transferMillis(m.requestStarted), WaitStartedMS: transferMillis(m.waitStarted), WaitDeadlineMS: transferMillis(m.waitDeadline), RequestErrorCode: m.requestErrorCode,
		Confirmed: m.mobileConfirmed, BypassConfirmed: m.bypassConfirmed, DisposePending: m.disposePending,
		ReceivedChunks:    seen,
		ImportedMessages:  m.importedMessages,
		DeduplicatedMsgs:  m.deduplicatedMsgs,
		RecallsApplied:    m.recallsApplied,
		ImportedCommitted: m.importedCommitted,
		AckSent:           m.ackSent,
		UpdatedAtMS:       time.Now().UnixMilli(),
		LastErrorCode:     m.errCode,
		// Never persist wrapped network errors containing signed download URLs.
		LastError:    transferFailureStep(m.errDetail),
		PhoneResults: m.phoneResults,
	}
	// Include this result in the same durable write. The in-memory result
	// is normally published after the last checkpoint has already landed.
	if result := summaryOfPhoneResult(cp); result != nil {
		cp.PhoneResults[phoneResultSlot(cp.Mode)] = result
	}
	return cp
}

func (m *PhoneTransferManager) transition(st TransferState) error {
	m.mu.Lock()
	if m.state == TransferCancelling || m.state == TransferCancelled {
		m.mu.Unlock()
		return ErrTransferCancelled
	}
	if st == TransferRequesting {
		m.requestStarted = time.Now()
	}
	m.state = st
	// For V2 the import transaction stores the checkpoint atomically.
	// Rewriting the whole map on every transient phase queued up behind
	// the same SQLite writer hundreds of thousands of messages use.
	persist := m.mode != ModePhoneTransferV2 || (st != TransferReceiving && st != TransferVerifying && st != TransferDecrypting && st != TransferImporting && st != TransferAcking)
	m.mu.Unlock()
	m.emitSnapshot()
	if persist {
		return m.persistRuntimeCheckpoint()
	}
	return nil
}

// A terminal state can be observed before its worker has finished callbacks,
// checkpoint writes and deferred cleanup. Keep ownership until the final defer
// so neither an eager restart nor a cancelled competing start can mutate it.
func (m *PhoneTransferManager) beginTransferWorker(ctx context.Context, cancel context.CancelFunc, retryACK bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.recoveryPending || m.recoveryFailed || m.disposePending || m.workerActive || m.cancelInProgress || isActiveTransferState(m.state) || (m.state == TransferAckPending && !retryACK) {
		return &TransferError{Code: TransferErrAlreadyRunning, Message: "transfer worker is still active", Err: ErrTransferAlreadyRunning}
	}
	gen, reserved := ctx.Value(transferStartGenerationKey{}).(uint64)
	if m.uiStartPending && (!reserved || gen != m.uiStartGeneration) {
		return &TransferError{Code: TransferErrAlreadyRunning, Message: "transfer start belongs to another reservation", Err: ErrTransferAlreadyRunning}
	}
	if reserved && (!m.uiStartPending || m.uiStartCancelled) {
		return &TransferError{Code: TransferErrCancelled, Message: "transfer start reservation is no longer current", Err: ErrTransferCancelled}
	}
	m.workerActive = true
	m.activeCancel = cancel
	return nil
}

func (m *PhoneTransferManager) finishTransferWorker() TransferSnapshot {
	m.mu.Lock()
	m.activeCancel = nil
	m.workerActive = false
	m.v2Notices = nil
	if phoneResultSlot(m.mode) >= 0 {
		m.rememberPhoneResultLocked(m.buildCheckpointLocked())
	}
	snap := m.snapshotLocked()
	m.mu.Unlock()
	m.emitSnapshot()
	return snap
}

func (m *PhoneTransferManager) workerCancellationLocked(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// Cancel publishes this state before invoking the context cancellation.
	if m.state == TransferCancelling || m.state == TransferCancelled {
		return ErrTransferCancelled
	}
	return nil
}

func (m *PhoneTransferManager) failIdle(err error) (TransferSnapshot, error) {
	code := classifyTransferErr(err)
	if m != nil {
		m.mu.Lock()
		cancelled := (m.state == TransferCancelled || m.state == TransferCancelling) &&
			(errors.Is(err, context.Canceled) || errors.Is(err, ErrTransferCancelled))
		if !cancelled {
			m.setStateLocked(TransferFailed, code, err.Error())
		}
		m.mu.Unlock()
		m.emitSnapshot()
		return m.Snapshot(), err
	}
	return TransferSnapshot{State: TransferFailed, ErrorCode: code, ErrorDetail: err.Error()}, err
}

func (m *PhoneTransferManager) abortWithError(ctx context.Context, err error) (TransferSnapshot, error) {
	code := classifyTransferErr(err)
	m.mu.Lock()
	mode := m.mode
	sessionID := m.sessionID
	pubKey := m.pubKeyEncoded
	alreadyCancelled := m.state == TransferCancelled || m.state == TransferCancelling
	if !alreadyCancelled && m.importedCommitted && !m.ackSent && mode == ModePhoneTransferV2 &&
		(errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
		m.mu.Unlock()
		return m.finishTransferACK(err)
	}
	m.activeCancel = nil
	if !alreadyCancelled {
		if code == TransferErrCancelled || errors.Is(err, context.Canceled) {
			m.setStateLocked(TransferCancelled, TransferErrCancelled, err.Error())
		} else {
			m.setStateLocked(TransferFailed, code, err.Error())
		}
	}
	cp := m.buildCheckpointLocked()
	m.mu.Unlock()

	// Once a V2 session is confirmed, failure to fetch its file also
	// requires disposal. A rejected WS 590 has no accepted session.
	downloadFailed := mode == ModePhoneTransferV2 && (code == TransferErrPartial || code == TransferErrNetwork && (strings.HasPrefix(cp.LastError, "download_chunk") || strings.HasPrefix(cp.LastError, "V2 · tra cứu"))) ||
		mode == ModePhoneTransferV1 && (code == TransferErrPartial || code == TransferErrNetwork && cp.V1.Downloaded)
	if !alreadyCancelled && m.api != nil && (downloadFailed || code == TransferErrCancelled || code == TransferErrConfirmTimeout || code == TransferErrReceiveTimeout || code == TransferErrV1Format || code == TransferErrChecksumMismatch || code == TransferErrAccountMismatch || code == TransferErrChunkConflict || code == TransferErrDecryptFailed || code == TransferErrImportRollback || code == TransferErrPCLowStorage || code == TransferErrPayloadInvalid) {
		abortCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		switch mode {
		case ModePhoneTransferV1:
			m.traceCall("cancel_pull_mobile_msg")
			_, _ = m.api.CancelPullMobileMsg(abortCtx, map[string]any{
				"pc_name":    m.pcName,
				"public_key": pubKey,
				"imei":       m.imei,
			})
		case ModePhoneTransferV2:
			reason := SyncDisposeError
			if code == TransferErrCancelled {
				reason = SyncDisposeUserCancel
			}
			if closeErr := m.disposeV2(abortCtx, sessionID, reason, "abort"); closeErr != nil && sessionID != "" && !cp.ImportedCommitted {
				m.mu.Lock()
				m.markDisposePendingLocked(reason)
				cp = m.buildCheckpointLocked()
				m.mu.Unlock()
			}
		}
	}
	if sessionID != "" {
		m.cleanupSessionStaging(sessionID)
	}
	// Cancel owns the last write when the worker observed a concurrent
	// cancellation. Its close result must not be overwritten by this worker.
	if !alreadyCancelled && m.store != nil && mode != ModePCBackupUpload {
		_ = m.store.WriteTransferCheckpoint(transferStatePrefKey, cp)
	}
	m.emitSnapshot()
	return m.Snapshot(), err
}

func classifyTransferErr(err error) TransferErrorCode {
	if err == nil {
		return TransferErrNone
	}
	var te *TransferError
	if errors.As(err, &te) && te.Code != "" {
		return te.Code
	}
	switch {
	case errors.Is(err, ErrTransferPipelineIncomplete):
		return TransferErrPipelineIncomplete
	case errors.Is(err, ErrTransferAlreadyRunning):
		return TransferErrAlreadyRunning
	case errors.Is(err, ErrTransferAccountMismatch):
		return TransferErrAccountMismatch
	case errors.Is(err, ErrTransferPublicKeyMismatch):
		return TransferErrPublicKeyMismatch
	case errors.Is(err, ErrTransferChecksumMismatch):
		return TransferErrChecksumMismatch
	case errors.Is(err, ErrTransferChunkConflict):
		return TransferErrChunkConflict
	case errors.Is(err, ErrTransferDecryptFailed):
		return TransferErrDecryptFailed
	case errors.Is(err, ErrTransferImportRollback):
		return TransferErrImportRollback
	case errors.Is(err, ErrTransferAckFailed):
		return TransferErrAckFailed
	case errors.Is(err, ErrTransferCancelled), errors.Is(err, context.Canceled):
		return TransferErrCancelled
	case errors.Is(err, ErrTransferSizeLimit):
		return TransferErrSizeLimit
	default:
		return TransferErrNetwork
	}
}

func (m *PhoneTransferManager) sessionStagingDir(sessionID string) string {
	safe := sanitizeStagingToken(sessionID)
	return filepath.Join(m.stagingDir, "session-"+safe)
}

func (m *PhoneTransferManager) backupUploadFilePath(bkid string) string {
	safe := sanitizeStagingToken(bkid)
	return filepath.Join(m.stagingDir, "pc2mb-"+safe+".enc")
}

func (m *PhoneTransferManager) cleanupSessionStaging(sessionID string) {
	if strings.TrimSpace(m.stagingDir) == "" || sessionID == "" {
		return
	}
	_ = os.RemoveAll(m.sessionStagingDir(sessionID))
}

func (m *PhoneTransferManager) cleanupBackupUploadFile(bkid string) {
	if strings.TrimSpace(m.stagingDir) == "" || bkid == "" {
		return
	}
	_ = os.Remove(m.backupUploadFilePath(bkid))
}

func (m *PhoneTransferManager) zeroSessionSecrets() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.zeroSessionSecretsLocked()
}

func (m *PhoneTransferManager) zeroSessionSecretsLocked() {
	if len(m.sessionAESKey) > 0 {
		clear(m.sessionAESKey)
		m.sessionAESKey = nil
	}
	if len(m.sync2EK.PrivateKey) > 0 {
		clear(m.sync2EK.PrivateKey)
		m.sync2EK.PrivateKey = nil
	}
	if len(m.sync2SessionRec) > 0 {
		clear(m.sync2SessionRec)
		m.sync2SessionRec = nil
	}
	m.privKey = nil
}

func sanitizeStagingToken(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return strconv.FormatInt(time.Now().UnixNano(), 10)
	}
	if b.Len() > 64 {
		return b.String()[:64]
	}
	return b.String()
}

// generateSessionKeypair generates a 2048-bit RSA keypair and returns the
// SPKI DER public key encoded as raw single-line Base64 (no PEM headers/newlines),
// matching Real Zalo PC main-startup.js@641342.
func generateSessionKeypair() (*rsa.PrivateKey, string, error) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, "", err
	}
	der, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		return nil, "", err
	}
	return priv, base64.StdEncoding.EncodeToString(der), nil
}

func transferWriteFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.tmp.%d", path, time.Now().UnixNano())
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, werr := f.Write(data)
	if werr == nil {
		werr = f.Sync()
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		_ = os.Remove(tmp)
		return werr
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func firstTransferNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
