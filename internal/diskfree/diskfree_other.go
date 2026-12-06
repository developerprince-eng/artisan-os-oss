//go:build !linux && !darwin

// Package diskfree measures free space on a filesystem.
package diskfree

import "errors"

// Bytes is not implemented on this platform.
func Bytes(string) (uint64, error) {
	return 0, errors.New("free space measurement is not supported on this platform")
}
