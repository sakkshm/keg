package storage_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	errpkg "github.com/sakkshm/keg/internal/err"
	"github.com/sakkshm/keg/internal/storage"
)

func TestLockExclusive(t *testing.T) {
	dir := t.TempDir()

	l1, err := storage.Acquire(dir)
	if err != nil {
		t.Fatalf("first Acquire: %v", err)
	}
	defer l1.Release()

	if _, err := os.Stat(filepath.Join(dir, "LOCK")); err != nil {
		t.Fatalf("LOCK file missing: %v", err)
	}

	if _, err := storage.Acquire(dir); !errors.Is(err, errpkg.ErrLocked) {
		t.Fatalf("second Acquire = %v, want ErrLocked", err)
	}

	if err := l1.Release(); err != nil {
		t.Fatalf("Release: %v", err)
	}

	l2, err := storage.Acquire(dir)
	if err != nil {
		t.Fatalf("Acquire after Release: %v", err)
	}
	defer l2.Release()
}

func TestLockReleaseIdempotent(t *testing.T) {
	dir := t.TempDir()

	l, err := storage.Acquire(dir)
	if err != nil {
		t.Fatalf("Acquire: %v", err)
	}

	if err := l.Release(); err != nil {
		t.Fatalf("first Release: %v", err)
	}
	if err := l.Release(); err != nil {
		t.Fatalf("second Release: %v", err)
	}

	var nilLock *storage.DirLock
	if err := nilLock.Release(); err != nil {
		t.Fatalf("nil Release: %v", err)
	}
}
