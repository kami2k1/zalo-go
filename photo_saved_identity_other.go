//go:build !windows && !linux

package main

import "os"

// No persistent reuse when the platform cannot provide a stable file ID.
func savedPhotoIdentity(_ *os.File, _ os.FileInfo) [2]uint64 { return [2]uint64{} }
