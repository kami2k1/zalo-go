package main

import (
	"bytes"
	"fmt"
)

// SyncV1ContainerKind classifies the binary container format received from a
// legacy V1 syncmsgmb / syncmsg_info archive URL.
type SyncV1ContainerKind string

const (
	SyncV1ContainerUnknown SyncV1ContainerKind = "unknown"
	SyncV1ContainerSQLite  SyncV1ContainerKind = "sqlite3"
	SyncV1ContainerZDB4    SyncV1ContainerKind = "zdb4_native_only"
	SyncV1ContainerJSON    SyncV1ContainerKind = "json"
)

// DetectSyncV1Container inspects the magic header of a V1 syncmsg_info archive.
//
// Forensic findings from Real Zalo PC v26.10.20:
//   - V1 archives (`$zdb` / `ZDB4`, magic `?ZDB4uvf`) are decrypted and unpacked
//     exclusively by the closed-source 32-bit x86 Windows C++ N-API native addon
//     `db-cross-v4-native.node` (1,239,552 bytes; exports `decompressAndDecryptDb`,
//     `decompressAndDecryptDb_V2`, and `parseBinNet`; shared-worker.js@103226).
//   - `libzproto_backup_wasm_bg.wasm` (129,796 bytes; `ZProtoBackupCryptoSession`,
//     shared-worker.js@419704) is NOT used for V1 `$zdb`/`ZDB4`; it exclusively
//     encrypts/decrypts PC-to-Mobile Backup (`CMD 631` `BackupMsgHandler`) payloads.
//   - Even upstream Electron x64/macOS ports stub `db-cross-v4/dist/binding.js`
//     because no x64/Linux/WASM build of `db-cross-v4-native.node` exists.
//   - Therefore pure-Go (`CGO_ENABLED=0`) clients decode V1 directly when a raw
//     SQLite `ChatContent` DB is supplied, and return a structured native-only
//     error for opaque `$zdb`/`ZDB4` containers (recommending Sync V2 internally).
func DetectSyncV1Container(raw []byte) SyncV1ContainerKind {
	if bytes.HasPrefix(raw, []byte("SQLite format 3\x00")) {
		return SyncV1ContainerSQLite
	}
	if bytes.HasPrefix(raw, []byte("$zdb")) || bytes.HasPrefix(raw, []byte("ZDB4")) || bytes.HasPrefix(raw, []byte("?ZDB4")) {
		return SyncV1ContainerZDB4
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) > 0 && trimmed[0] == '{' {
		return SyncV1ContainerJSON
	}
	return SyncV1ContainerUnknown
}

// ErrV1NativeZDBUnsupported builds a structured TransferError explaining the
// exact upstream db-cross-v4-native.node barrier (logged internally; UI maps
// TransferErrDecryptFailed to clean localized Vietnamese without jargon).
func ErrV1NativeZDBUnsupported(raw []byte) error {
	hdrLen := min(len(raw), 8)
	return &TransferError{
		Code: TransferErrDecryptFailed,
		Message: fmt.Sprintf(
			"V1 ZDB4/$zdb archive (%x, %d bytes) requires closed-source 32-bit x86 C++ addon db-cross-v4-native.node (decompressAndDecryptDb/parseBinNet); use Sync V2 instead",
			raw[:hdrLen], len(raw),
		),
		Err: ErrTransferDecryptFailed,
	}
}
