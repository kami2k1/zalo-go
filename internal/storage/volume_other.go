//go:build !windows && !linux

package storage

func VolumeSpace(string) (uint64, uint64) { return 0, 0 }
