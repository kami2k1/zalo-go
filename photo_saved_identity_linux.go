package main

import (
	"os"
	"syscall"
)

func savedPhotoIdentity(_ *os.File, info os.FileInfo) [2]uint64 {
	if stat, ok := info.Sys().(*syscall.Stat_t); ok && stat.Ino != 0 {
		return [2]uint64{uint64(stat.Dev), stat.Ino}
	}
	return [2]uint64{}
}
