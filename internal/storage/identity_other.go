//go:build !windows && !linux

package storage

import "os"

// No persistent reuse when the platform cannot provide a stable file ID.
func FileIdentity(_ *os.File, _ os.FileInfo) [2]uint64 { return [2]uint64{} }
