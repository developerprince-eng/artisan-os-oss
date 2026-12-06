//go:build linux || darwin

// Package diskfree measures free space on a filesystem.
package diskfree

import "syscall"

// Bytes returns the bytes available to unprivileged users at path.
func Bytes(path string) (uint64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, err
	}
	return st.Bavail * uint64(st.Bsize), nil
}
