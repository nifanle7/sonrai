//go:build !windows

package httpapi

import "syscall"

// diskFreeBytes 数据目录可用字节（Linux/macOS）。
func diskFreeBytes(dir string) int64 {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0
	}
	return int64(st.Bavail) * int64(st.Bsize)
}
