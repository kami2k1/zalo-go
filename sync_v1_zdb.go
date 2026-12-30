package main

import "bytes"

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
// The mobile format is declared by authenticated db_info. Magic alone is
// only a hint for the standalone codec. PC 26.12.20 ships an x64 reader.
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
// TransferErrV1Format to clean localized Vietnamese without jargon).
func ErrV1NativeZDBUnsupported(_ []byte) error {
	return &TransferError{
		Code:    TransferErrV1Format,
		Message: "V1 reader unavailable ($zdb / ZDB4 · db-cross-v4-native.node)",
		Err:     ErrTransferDecryptFailed,
	}
}
