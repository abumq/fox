//go:build !windows

package slack

import (
	"errors"
	"os"
	"syscall"
)

// tryLock takes an exclusive lock on the file at path, creating it if
// needed. It returns nil, nil when another process holds the lock. The
// system releases the lock when the file is closed or the process dies.
func tryLock(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err == nil {
		return f, nil
	}
	f.Close()
	if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EINTR) {
		return nil, nil
	}
	return nil, err
}
