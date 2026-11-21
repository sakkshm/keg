package storage

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"

	kegError "github.com/sakkshm/keg/internal/err"
)

type DirLock struct {
	lockFile *os.File
}

func Acquire(dir string) (*DirLock, error) {
	// Make dir if it does not exist
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}

	// Make LOCK file
	path := filepath.Join(dir, "LOCK")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}

	// Obtain exclusive non-blocking lock
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()

		// If EWOULDBLOCK -> another instance already holds lock
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, kegError.ErrLocked
		}

		return nil, err
	}

	return &DirLock{lockFile: f}, nil
}

func (dl *DirLock) Release() error {
	if dl == nil || dl.lockFile == nil {
		return nil
	}

	// Unlock file then close
	errRelease := syscall.Flock(int(dl.lockFile.Fd()), syscall.LOCK_UN)
	if errRelease != nil {
		_ = dl.lockFile.Close()
		return errRelease
	}

	if err := dl.lockFile.Close(); err != nil {
		return err
	}

	dl.lockFile = nil
	return nil
}
