//go:build !unix

// Package filelock keeps two runs of artisan-bootstrap from changing the
// node's identity at the same time.
package filelock

import (
	"errors"
	"time"
)

// ErrLocked means another process holds the lock.
var ErrLocked = errors.New("another artisan-bootstrap is running")

// Acquire does nothing here: nodes run Linux; this keeps the code building on
// development machines.
func Acquire(string, time.Duration) (func(), error) { return func() {}, nil }
