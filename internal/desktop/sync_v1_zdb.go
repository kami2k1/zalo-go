package desktop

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
