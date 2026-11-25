package keg_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	kegerr "github.com/sakkshm/keg/internal/err"
	"github.com/sakkshm/keg/pkg/keg"
)

func openTestDB(t *testing.T, maxSegmentSize uint64) (*keg.Keg, string) {
	t.Helper()

	dir := t.TempDir()
	opts := keg.DefaultOptions()
	opts.Dir = dir
	if maxSegmentSize != 0 {
		opts.MaxSegmentSize = maxSegmentSize
	}
	db, err := keg.Open(opts)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	return db, dir
}

func TestPutGet(t *testing.T) {
	db, _ := openTestDB(t, 0)

	if err := db.Put("a", []byte("one")); err != nil {
		t.Fatalf("Put a: %v", err)
	}
	if err := db.Put("b", []byte("two")); err != nil {
		t.Fatalf("Put b: %v", err)
	}

	got, err := db.Get("a")
	if err != nil {
		t.Fatalf("Get a: %v", err)
	}
	if !bytes.Equal(got, []byte("one")) {
		t.Fatalf("Get a = %q, want one", got)
	}

	if err := db.Put("a", []byte("uno")); err != nil {
		t.Fatalf("overwrite a: %v", err)
	}
	got, err = db.Get("a")
	if err != nil {
		t.Fatalf("Get a after overwrite: %v", err)
	}
	if !bytes.Equal(got, []byte("uno")) {
		t.Fatalf("Get a = %q, want uno", got)
	}

	if _, err := db.Get("missing"); !errors.Is(err, kegerr.ErrKeyNotFound) {
		t.Fatalf("Get missing = %v, want ErrKeyNotFound", err)
	}
}

func TestDelete(t *testing.T) {
	db, _ := openTestDB(t, 0)

	if err := db.Put("a", []byte("one")); err != nil {
		t.Fatalf("Put a: %v", err)
	}
	if err := db.Put("b", []byte("two")); err != nil {
		t.Fatalf("Put b: %v", err)
	}
	if err := db.Delete("a"); err != nil {
		t.Fatalf("Delete a: %v", err)
	}
	if err := db.Delete("missing"); err != nil {
		t.Fatalf("Delete missing: %v", err)
	}

	if _, err := db.Get("a"); !errors.Is(err, kegerr.ErrKeyNotFound) {
		t.Fatalf("Get a after Delete = %v, want ErrKeyNotFound", err)
	}
	keys, err := db.Keys()
	if err != nil {
		t.Fatalf("Keys: %v", err)
	}
	if len(keys) != 1 || keys[0] != "b" {
		t.Fatalf("Keys after Delete = %v, want [b]", keys)
	}
}

func TestClosedGuards(t *testing.T) {
	db, _ := openTestDB(t, 0)

	if err := db.Put("a", []byte("one")); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}

	if err := db.Put("b", []byte("two")); !errors.Is(err, kegerr.ErrDBClosed) {
		t.Fatalf("Put after Close = %v, want ErrDBClosed", err)
	}
	if _, err := db.Get("a"); !errors.Is(err, kegerr.ErrDBClosed) {
		t.Fatalf("Get after Close = %v, want ErrDBClosed", err)
	}
	if err := db.Delete("a"); !errors.Is(err, kegerr.ErrDBClosed) {
		t.Fatalf("Delete after Close = %v, want ErrDBClosed", err)
	}
	if err := db.Sync(); !errors.Is(err, kegerr.ErrDBClosed) {
		t.Fatalf("Sync after Close = %v, want ErrDBClosed", err)
	}
	if _, err := db.Keys(); !errors.Is(err, kegerr.ErrDBClosed) {
		t.Fatalf("Keys after Close = %v, want ErrDBClosed", err)
	}
}

func TestNilReceiver(t *testing.T) {
	var db *keg.Keg

	if err := db.Put("a", []byte("one")); !errors.Is(err, kegerr.ErrDBClosed) {
		t.Fatalf("nil Put = %v, want ErrDBClosed", err)
	}
	if _, err := db.Get("a"); !errors.Is(err, kegerr.ErrDBClosed) {
		t.Fatalf("nil Get = %v, want ErrDBClosed", err)
	}
	if err := db.Delete("a"); !errors.Is(err, kegerr.ErrDBClosed) {
		t.Fatalf("nil Delete = %v, want ErrDBClosed", err)
	}
	if err := db.Sync(); !errors.Is(err, kegerr.ErrDBClosed) {
		t.Fatalf("nil Sync = %v, want ErrDBClosed", err)
	}
	if _, err := db.Keys(); !errors.Is(err, kegerr.ErrDBClosed) {
		t.Fatalf("nil Keys = %v, want ErrDBClosed", err)
	}
	if err := db.Close(); !errors.Is(err, kegerr.ErrDBClosed) {
		t.Fatalf("nil Close = %v, want ErrDBClosed", err)
	}
}

func TestReopenPersistence(t *testing.T) {
	db, dir := openTestDB(t, 0)

	if err := db.Put("a", []byte("one")); err != nil {
		t.Fatalf("Put a: %v", err)
	}
	if err := db.Put("b", []byte("two")); err != nil {
		t.Fatalf("Put b: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	opts := keg.DefaultOptions()
	opts.Dir = dir
	reopened, err := keg.Open(opts)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer func() {
		if err := reopened.Close(); err != nil {
			t.Errorf("Close reopened: %v", err)
		}
	}()

	for key, want := range map[string]string{"a": "one", "b": "two"} {
		got, err := reopened.Get(key)
		if err != nil {
			t.Fatalf("Get %q after reopen: %v", key, err)
		}
		if !bytes.Equal(got, []byte(want)) {
			t.Fatalf("Get %q = %q, want %q", key, got, want)
		}
	}
}

func TestRotation(t *testing.T) {
	db, dir := openTestDB(t, 40)

	keys := []string{"a", "b", "c"}
	for _, key := range keys {
		if err := db.Put(key, []byte(key+"1")); err != nil {
			t.Fatalf("Put %q: %v", key, err)
		}
	}

	matches, err := filepath.Glob(filepath.Join(dir, "*.data"))
	if err != nil {
		t.Fatalf("Glob: %v", err)
	}
	if len(matches) < 2 {
		t.Fatalf("data files = %d, want at least 2", len(matches))
	}

	for _, key := range keys {
		got, err := db.Get(key)
		if err != nil {
			t.Fatalf("Get %q after rotation: %v", key, err)
		}
		if !bytes.Equal(got, []byte(key+"1")) {
			t.Fatalf("Get %q = %q", key, got)
		}
	}
}

func TestTornTailRecovery(t *testing.T) {
	db, dir := openTestDB(t, 0)

	if err := db.Put("a", []byte("one")); err != nil {
		t.Fatalf("Put a: %v", err)
	}
	if err := db.Put("b", []byte("two")); err != nil {
		t.Fatalf("Put b: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	path := filepath.Join(dir, "00000001.data")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat data file: %v", err)
	}
	goodSize := info.Size()

	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatalf("open data file: %v", err)
	}
	if _, err := f.Write([]byte{0xde, 0xad, 0xbe, 0xef}); err != nil {
		t.Fatalf("append garbage: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close data file: %v", err)
	}

	opts := keg.DefaultOptions()
	opts.Dir = dir
	reopened, err := keg.Open(opts)
	if err != nil {
		t.Fatalf("reopen after torn write: %v", err)
	}
	defer func() {
		if err := reopened.Close(); err != nil {
			t.Errorf("Close reopened: %v", err)
		}
	}()

	for key, want := range map[string]string{"a": "one", "b": "two"} {
		got, err := reopened.Get(key)
		if err != nil {
			t.Fatalf("Get %q after recovery: %v", key, err)
		}
		if !bytes.Equal(got, []byte(want)) {
			t.Fatalf("Get %q = %q, want %q", key, got, want)
		}
	}

	info, err = os.Stat(path)
	if err != nil {
		t.Fatalf("Stat after recovery: %v", err)
	}
	if info.Size() != goodSize {
		t.Fatalf("size after recovery = %d, want %d", info.Size(), goodSize)
	}

	if err := reopened.Put("c", []byte("three")); err != nil {
		t.Fatalf("Put after recovery: %v", err)
	}
	got, err := reopened.Get("c")
	if err != nil {
		t.Fatalf("Get after recovery write: %v", err)
	}
	if !bytes.Equal(got, []byte("three")) {
		t.Fatalf("Get c = %q, want three", got)
	}
}

func TestKeys(t *testing.T) {
	db, _ := openTestDB(t, 0)

	for _, key := range []string{"a", "b", "c"} {
		if err := db.Put(key, []byte(key)); err != nil {
			t.Fatalf("Put %q: %v", key, err)
		}
	}

	keys, err := db.Keys()
	if err != nil {
		t.Fatalf("Keys: %v", err)
	}
	if len(keys) != 3 {
		t.Fatalf("len(Keys) = %d, want 3", len(keys))
	}
	seen := make(map[string]bool, len(keys))
	for _, key := range keys {
		seen[key] = true
	}
	for _, want := range []string{"a", "b", "c"} {
		if !seen[want] {
			t.Fatalf("Keys missing %q, got %v", want, keys)
		}
	}
}
