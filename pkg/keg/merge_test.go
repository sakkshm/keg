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
	t.Helper()

	opts := DefaultOptions()
	opts.Dir = dir
	opts.MaxSegmentSize = 64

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
