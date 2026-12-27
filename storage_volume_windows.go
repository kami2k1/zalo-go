//go:build windows

package main

import "golang.org/x/sys/windows"

func archiveVolumeSpace(dir string) (uint64, uint64) {
	if dir == "" {
		return 0, 0
	}
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return 0, 0
	}
	var free, total uint64
	if windows.GetDiskFreeSpaceEx(p, &free, &total, nil) != nil {
		return 0, 0
	}
	return total, free
}
