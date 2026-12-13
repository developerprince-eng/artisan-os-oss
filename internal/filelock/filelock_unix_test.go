//go:build unix

package filelock

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestAcquire(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	release, err := Acquire(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Acquire(path, 300*time.Millisecond); !errors.Is(err, ErrLocked) {
		t.Fatal("lock taken twice")
	}
	release()
	again, err := Acquire(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	again()
	if _, err := Acquire(filepath.Join(path, "missing", "lock"), 0); err == nil {
		t.Fatal("want open error")
	}
}
