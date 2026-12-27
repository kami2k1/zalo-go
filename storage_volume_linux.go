//go:build linux

package main

import "golang.org/x/sys/unix"

func archiveVolumeSpace(dir string) (uint64, uint64) {
	var st unix.Statfs_t
	if dir == "" || unix.Statfs(dir, &st) != nil || st.Bsize <= 0 {
		return 0, 0
	}
	return uint64(st.Blocks) * uint64(st.Bsize), uint64(st.Bavail) * uint64(st.Bsize)
}
