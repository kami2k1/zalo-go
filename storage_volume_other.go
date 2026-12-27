//go:build !windows && !linux

package main

func archiveVolumeSpace(string) (uint64, uint64) { return 0, 0 }
