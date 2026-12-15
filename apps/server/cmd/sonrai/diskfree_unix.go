//go:build !windows

package main

import "syscall"

// diskFree 数据目录可用字节（Linux/macOS）。
func diskFree(dir string) (uint64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, err
	}
	return st.Bavail * uint64(st.Bsize), nil
}
