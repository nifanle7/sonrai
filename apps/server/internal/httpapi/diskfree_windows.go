//go:build windows

package httpapi

import "golang.org/x/sys/windows"

// diskFreeBytes 数据目录可用字节（Windows）：GetDiskFreeSpaceEx。
func diskFreeBytes(dir string) int64 {
	path, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return 0
	}
	var free, total, totalFree uint64
	if err := windows.GetDiskFreeSpaceEx(path, &free, &total, &totalFree); err != nil {
		return 0
	}
	return int64(free)
}
