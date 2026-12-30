package main

import (
	"os"

	"golang.org/x/sys/windows"
)

func savedPhotoIdentity(f *os.File, _ os.FileInfo) [2]uint64 {
	var id windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &id) != nil {
		return [2]uint64{}
	}
	index := uint64(id.FileIndexHigh)<<32 | uint64(id.FileIndexLow)
	if index == 0 {
		return [2]uint64{}
	}
	return [2]uint64{uint64(id.VolumeSerialNumber), index}
}
