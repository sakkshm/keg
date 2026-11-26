package keg

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	kegerr "github.com/sakkshm/keg/internal/err"
)

func openMergeDB(t *testing.T, dir string) *Keg {
	return openMergeDBSize(t, dir, 64)
}

func openMergeDBSize(t *testing.T, dir string, maxSegmentSize uint64) *Keg {
	t.Helper()

	opts := DefaultOptions()
	opts.Dir = dir
	opts.MaxSegmentSize = maxSegmentSize

	db, err := Open(opts)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return db
}

func totalDataBytes(t *testing.T, dir string) uint64 {
	t.Helper()

	matches, err := filepath.Glob(filepath.Join(dir, "*.data"))
	if err != nil {
		t.Fatalf("Glob data files: %v", err)
	}

	var total uint64
	for _, path := range matches {
		if strings.HasPrefix(filepath.Base(path), "merge_") {
			continue
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("Stat %s: %v", path, err)
		}
		total += uint64(info.Size())
	}
	return total
}

func assertMergeValues(t *testing.T, db *Keg) {
	t.Helper()

	for i := 0; i < 4; i++ {
		key := fmt.Sprintf("k%d", i)
		got, err := db.Get(key)
		if err != nil {
			t.Fatalf("Get %q: %v", key, err)
		}
		if string(got) != "new" {
			t.Fatalf("Get %q = %q, want new", key, got)
		}
	}
	for i := 4; i < 7; i++ {
		key := fmt.Sprintf("k%d", i)
		got, err := db.Get(key)
		if err != nil {
			t.Fatalf("Get %q: %v", key, err)
		}
		if string(got) != "value" {
			t.Fatalf("Get %q = %q, want value", key, got)
		}
	}
	if _, err := db.Get("k7"); !errors.Is(err, kegerr.ErrKeyNotFound) {
		t.Fatalf("Get k7 = %v, want ErrKeyNotFound", err)
	}
}

func assertNoMergeFiles(t *testing.T, dir string) {
	t.Helper()

	matches, err := filepath.Glob(filepath.Join(dir, "merge_*"))
	if err != nil {
		t.Fatalf("Glob merge files: %v", err)
	}
	if len(matches) != 0 {
		t.Fatalf("merge files remain: %v", matches)
	}
}

func TestMergeNoImmutable(t *testing.T) {
	dir := t.TempDir()
	db := openMergeDB(t, dir)
	defer db.Close()

	if err := db.Merge(); err != nil {
		t.Fatalf("Merge: %v", err)
	}
	assertNoMergeFiles(t, dir)
}

func TestMergeReclaimsSpace(t *testing.T) {
	dir := t.TempDir()
	db := openMergeDB(t, dir)

	for i := 0; i < 8; i++ {
		key := fmt.Sprintf("k%d", i)
		if err := db.Put(key, []byte("value")); err != nil {
			t.Fatalf("Put %q: %v", key, err)
		}
	}
	for i := 0; i < 4; i++ {
		key := fmt.Sprintf("k%d", i)
		if err := db.Put(key, []byte("new")); err != nil {
			t.Fatalf("overwrite %q: %v", key, err)
		}
	}
	if err := db.Delete("k7"); err != nil {
		t.Fatalf("Delete k7: %v", err)
	}

	before := totalDataBytes(t, dir)
	if err := db.Merge(); err != nil {
		t.Fatalf("Merge: %v", err)
	}
	after := totalDataBytes(t, dir)
	if after >= before {
		t.Fatalf("data bytes after merge = %d, want less than %d", after, before)
	}

	assertMergeValues(t, db)
	assertNoMergeFiles(t, dir)

	if err := db.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	reopened := openMergeDB(t, dir)
	defer reopened.Close()
	assertMergeValues(t, reopened)
}

func TestMergeLeftoverCleanup(t *testing.T) {
	dir := t.TempDir()
	db := openMergeDB(t, dir)
	if err := db.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	dataPath := filepath.Join(dir, "merge_00000001.data")
	hintPath := filepath.Join(dir, "merge_00000001.hint")
	if err := os.WriteFile(dataPath, []byte{0x01}, 0o644); err != nil {
		t.Fatalf("write merge data: %v", err)
	}
	if err := os.WriteFile(hintPath, []byte{0x02}, 0o644); err != nil {
		t.Fatalf("write merge hint: %v", err)
	}

	reopened := openMergeDB(t, dir)
	defer reopened.Close()

	for _, path := range []string{dataPath, hintPath} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("Stat leftover %s = %v, want os.ErrNotExist", path, err)
		}
	}
}

func TestMergeRollover(t *testing.T) {
	dir := t.TempDir()
	db := openMergeDBSize(t, dir, 64)

	for i := 0; i < 8; i++ {
		key := fmt.Sprintf("k%d", i)
		if err := db.Put(key, []byte("value")); err != nil {
			t.Fatalf("Put %q: %v", key, err)
		}
	}

	if err := db.Merge(); err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if len(db.immutable) != 3 {
		t.Fatalf("immutable segments = %d, want 3", len(db.immutable))
	}
	for id := uint32(1); id <= 3; id++ {
		dataPath := filepath.Join(dir, fmt.Sprintf("%08d.data", id))
		if _, err := os.Stat(dataPath); err != nil {
			t.Fatalf("Stat %s: %v", dataPath, err)
		}
		if _, err := os.Stat(hintFilePath(dir, id)); err != nil {
			t.Fatalf("Stat hint %d: %v", id, err)
		}
	}

	for i := 0; i < 8; i++ {
		key := fmt.Sprintf("k%d", i)
		got, err := db.Get(key)
		if err != nil {
			t.Fatalf("Get %q: %v", key, err)
		}
		if string(got) != "value" {
			t.Fatalf("Get %q = %q, want value", key, got)
		}
	}
	assertNoMergeFiles(t, dir)

	if err := db.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	reopened := openMergeDBSize(t, dir, 64)
	defer reopened.Close()
	for i := 0; i < 8; i++ {
		key := fmt.Sprintf("k%d", i)
		got, err := reopened.Get(key)
		if err != nil {
			t.Fatalf("Get after reopen %q: %v", key, err)
		}
		if string(got) != "value" {
			t.Fatalf("Get after reopen %q = %q, want value", key, got)
		}
	}
}

func TestMergeTooLarge(t *testing.T) {
	dir := t.TempDir()
	db := openMergeDBSize(t, dir, 64)

	for _, key := range []string{"a", "b", "c"} {
		if err := db.Put(key, []byte("value")); err != nil {
			t.Fatalf("Put %q: %v", key, err)
		}
	}

	// Shrink the threshold so live immutable records need more output IDs than exist.
	db.opts.MaxSegmentSize = 30

	if err := db.Merge(); !errors.Is(err, kegerr.ErrMergeTooLarge) {
		t.Fatalf("Merge = %v, want ErrMergeTooLarge", err)
	}
	assertNoMergeFiles(t, dir)

	for _, key := range []string{"a", "b", "c"} {
		got, err := db.Get(key)
		if err != nil {
			t.Fatalf("Get %q after failed merge: %v", key, err)
		}
		if string(got) != "value" {
			t.Fatalf("Get %q after failed merge = %q, want value", key, got)
		}
	}

	if err := db.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	reopened := openMergeDBSize(t, dir, 64)
	defer reopened.Close()
	for _, key := range []string{"a", "b", "c"} {
		got, err := reopened.Get(key)
		if err != nil {
			t.Fatalf("Get after reopen %q: %v", key, err)
		}
		if string(got) != "value" {
			t.Fatalf("Get after reopen %q = %q, want value", key, got)
		}
	}
}

func TestMergeCrashStaleHintFallsBackToScan(t *testing.T) {
	dir := t.TempDir()
	db := openMergeDBSize(t, dir, 64)

	if err := db.Put("a", []byte("old")); err != nil {
		t.Fatalf("Put a: %v", err)
	}
	if err := db.Put("b", []byte("old")); err != nil {
		t.Fatalf("Put b: %v", err)
	}
	if err := db.Put("a", []byte("new")); err != nil {
		t.Fatalf("overwrite a: %v", err)
	}

	oldHint, err := os.ReadFile(hintFilePath(dir, 1))
	if err != nil {
		t.Fatalf("read old hint: %v", err)
	}
	if err := db.Merge(); err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Simulate a crash after the data rename but before the hint rename.
	if err := os.WriteFile(hintFilePath(dir, 1), oldHint, 0o644); err != nil {
		t.Fatalf("restore stale hint: %v", err)
	}

	reopened := openMergeDBSize(t, dir, 64)
	defer reopened.Close()

	if _, err := os.Stat(hintFilePath(dir, 1)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stale hint Stat = %v, want os.ErrNotExist", err)
	}
	got, err := reopened.Get("a")
	if err != nil {
		t.Fatalf("Get a: %v", err)
	}
	if string(got) != "new" {
		t.Fatalf("Get a = %q, want new", got)
	}
	got, err = reopened.Get("b")
	if err != nil {
		t.Fatalf("Get b: %v", err)
	}
	if string(got) != "old" {
		t.Fatalf("Get b = %q, want old", got)
	}
}

func TestMergeCrashPartialCleanup(t *testing.T) {
	dir := t.TempDir()
	db := openMergeDBSize(t, dir, 40)

	if err := db.Put("a", []byte("old")); err != nil {
		t.Fatalf("Put a: %v", err)
	}
	if err := db.Put("b", []byte("fill")); err != nil {
		t.Fatalf("Put b: %v", err)
	}
	if err := db.Put("a", []byte("new")); err != nil {
		t.Fatalf("overwrite a: %v", err)
	}

	dataPath := filepath.Join(dir, "00000002.data")
	oldData, err := os.ReadFile(dataPath)
	if err != nil {
		t.Fatalf("read old data: %v", err)
	}
	oldHint, err := os.ReadFile(hintFilePath(dir, 2))
	if err != nil {
		t.Fatalf("read old hint: %v", err)
	}

	if err := db.Merge(); err != nil {
		t.Fatalf("Merge: %v", err)
	}

	// Simulate a crash after cutover but before removing the redundant original.
	if err := os.WriteFile(dataPath, oldData, 0o644); err != nil {
		t.Fatalf("restore old data: %v", err)
	}
	if err := os.WriteFile(hintFilePath(dir, 2), oldHint, 0o644); err != nil {
		t.Fatalf("restore old hint: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	reopened := openMergeDBSize(t, dir, 40)
	defer reopened.Close()

	got, err := reopened.Get("a")
	if err != nil {
		t.Fatalf("Get a: %v", err)
	}
	if string(got) != "new" {
		t.Fatalf("Get a = %q, want new", got)
	}
	got, err = reopened.Get("b")
	if err != nil {
		t.Fatalf("Get b: %v", err)
	}
	if string(got) != "fill" {
		t.Fatalf("Get b = %q, want fill", got)
	}
}
