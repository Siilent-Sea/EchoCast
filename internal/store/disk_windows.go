package store

import (
	"golang.org/x/sys/windows"
	"strings"
)

func Disk(path string) (string, uint64, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", 0, err
	}
	var buf [32768]uint16
	if err := windows.GetVolumePathName(name, &buf[0], uint32(len(buf))); err != nil {
		return "", 0, err
	}
	var available uint64
	err = windows.GetDiskFreeSpaceEx(name, &available, nil, nil)
	return strings.ToLower(windows.UTF16ToString(buf[:])), available, err
}
