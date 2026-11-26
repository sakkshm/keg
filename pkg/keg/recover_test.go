package keg

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	kegerr "github.com/sakkshm/keg/internal/err"
)

func openRotatedDB(t *testing.T, dir string) {
	t.Helper()

	opts := DefaultOptions()
	opts.Dir = dir
	opts.MaxSegmentSize = 40

	db, err := Open(opts)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	for _, key := range []string{"a", "b"} {
		if err := db.Put(key, []byte(key+"ne")); err != nil {
			t.Fatalf("Put %q: %v", key, err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func reopenDB(t *testing.T, dir string) *Keg {
	t.Helper()

	opts := DefaultOptions()
	opts.Dir = dir
	db, err := Open(opts)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	return db
}

func TestRecoveryUsesHints(t *testing.T) {
	dir := t.TempDir()
	openRotatedDB(t, dir)

	dataPath := filepath.Join(dir, "00000001.data")
	if _, err := os.Stat(hintFilePath(dir, 1)); err != nil {
		t.Fatalf("Stat hint file: %v", err)
	}

	f, err := os.OpenFile(dataPath, os.O_WRONLY, 0)
	if err != nil {
		t.Fatalf("open data file: %v", err)
	}
	if _, err := f.WriteAt(make([]byte, 8), 0); err != nil {
		t.Fatalf("corrupt data record: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close data file: %v", err)
	}

	db := reopenDB(t, dir)
	defer db.Close()

	keys, err := db.Keys()
	if err != nil {
		t.Fatalf("Keys: %v", err)
	}
	found := false
	for _, key := range keys {
		if key == "a" {
			found = true
		}
	}
	if !found {
		t.Fatalf("Keys = %v, want a from hint file", keys)
	}
}

func TestRecoveryDropsStaleHint(t *testing.T) {
	dir := t.TempDir()
	openRotatedDB(t, dir)

	dataPath := filepath.Join(dir, "00000001.data")
	info, err := os.Stat(dataPath)
	if err != nil {
		t.Fatalf("Stat data file: %v", err)
	}
	goodSize := info.Size()

	f, err := os.OpenFile(dataPath, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatalf("open data file: %v", err)
	}
	if _, err := f.Write([]byte{0xde, 0xad, 0xbe, 0xef}); err != nil {
		t.Fatalf("append torn tail: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close data file: %v", err)
	}

	db := reopenDB(t, dir)
	defer db.Close()

	if _, err := os.Stat(hintFilePath(dir, 1)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stale hint Stat = %v, want os.ErrNotExist", err)
	}

	info, err = os.Stat(dataPath)
	if err != nil {
		t.Fatalf("Stat after recovery: %v", err)
	}
	if info.Size() != goodSize {
		t.Fatalf("size after recovery = %d, want %d", info.Size(), goodSize)
	}

	got, err := db.Get("a")
	if err != nil {
		t.Fatalf("Get a: %v", err)
	}
	if string(got) != "ane" {
		t.Fatalf("Get a = %q, want ane", got)
	}
}

func TestImmutableSegmentsReadOnly(t *testing.T) {
	dir := t.TempDir()
	openRotatedDB(t, dir)

	db := reopenDB(t, dir)
	defer db.Close()

	seg, ok := db.immutable[1]
	if !ok {
		t.Fatalf("immutable segment 1 missing")
	}
	if _, err := seg.Write([]byte{0x01}); !errors.Is(err, kegerr.ErrImmutableSegment) {
		t.Fatalf("Write to immutable segment = %v, want ErrImmutableSegment", err)
	}
}
