package index_test

import (
	"testing"

	"github.com/sakkshm/keg/internal/index"
)

func TestKeyDirPutGet(t *testing.T) {
	kd := index.NewKeyDir()
	entry := index.KeyEntry{
		FileID:     3,
		RecordPosn: 128,
		ValSize:    42,
		Timestamp:  99001,
	}

	kd.Put("user:1", entry)

	got, ok := kd.Get("user:1")
	if !ok {
		t.Fatal("Get ok = false, want true")
	}
	if got != entry {
		t.Fatalf("Get = %+v, want %+v", got, entry)
	}
	if kd.Len() != 1 {
		t.Fatalf("Len = %d, want 1", kd.Len())
	}
}

func TestKeyDirOverwriteKeepsNewest(t *testing.T) {
	kd := index.NewKeyDir()

	kd.Put("k", index.KeyEntry{FileID: 1, RecordPosn: 10, Timestamp: 1})
	kd.Put("k", index.KeyEntry{FileID: 2, RecordPosn: 20, Timestamp: 2})

	got, ok := kd.Get("k")
	if !ok {
		t.Fatal("Get ok = false, want true")
	}
	if got.FileID != 2 || got.RecordPosn != 20 || got.Timestamp != 2 {
		t.Fatalf("Get = %+v, want newest entry", got)
	}
	if kd.Len() != 1 {
		t.Fatalf("Len = %d, want 1", kd.Len())
	}
}

func TestKeyDirDelete(t *testing.T) {
	kd := index.NewKeyDir()

	kd.Put("a", index.KeyEntry{FileID: 1})
	kd.Put("b", index.KeyEntry{FileID: 2})
	kd.Delete("a")

	if _, ok := kd.Get("a"); ok {
		t.Fatal("Get a ok = true after Delete, want false")
	}
	if _, ok := kd.Get("b"); !ok {
		t.Fatal("Get b ok = false, want true")
	}
	if kd.Len() != 1 {
		t.Fatalf("Len = %d, want 1", kd.Len())
	}
}

func TestKeyDirMissingKey(t *testing.T) {
	kd := index.NewKeyDir()

	got, ok := kd.Get("missing")
	if ok {
		t.Fatal("Get ok = true, want false")
	}
	if got != (index.KeyEntry{}) {
		t.Fatalf("Get = %+v, want zero KeyEntry", got)
	}
}

func TestKeyDirNilGuards(t *testing.T) {
	var nilKD *index.KeyDir

	nilKD.Put("k", index.KeyEntry{FileID: 1})
	if _, ok := nilKD.Get("k"); ok {
		t.Fatal("nil Get ok = true, want false")
	}
	nilKD.Delete("k")
	if got := nilKD.Len(); got != 0 {
		t.Fatalf("nil Len = %d, want 0", got)
	}

	var zeroKD index.KeyDir
	if got := zeroKD.Len(); got != 0 {
		t.Fatalf("zero Len = %d, want 0", got)
	}
	zeroKD.Put("k", index.KeyEntry{FileID: 1})
	if _, ok := zeroKD.Get("k"); !ok {
		t.Fatal("zero Get ok = false, want true after Put")
	}
	zeroKD.Delete("k")
	if got := zeroKD.Len(); got != 0 {
		t.Fatalf("zero Len after Delete = %d, want 0", got)
	}
}

func TestKeyDirKeys(t *testing.T) {
	kd := index.NewKeyDir()
	kd.Put("a", index.KeyEntry{FileID: 1})
	kd.Put("b", index.KeyEntry{FileID: 2})

	keys := kd.Keys()
	if len(keys) != 2 {
		t.Fatalf("len(Keys) = %d, want 2", len(keys))
	}
	seen := make(map[string]bool, len(keys))
	for _, key := range keys {
		seen[key] = true
	}
	for _, want := range []string{"a", "b"} {
		if !seen[want] {
			t.Fatalf("Keys missing %q, got %v", want, keys)
		}
	}

	kd.Delete("a")
	keys = kd.Keys()
	if len(keys) != 1 || keys[0] != "b" {
		t.Fatalf("Keys after Delete = %v, want [b]", keys)
	}
}

func TestKeyDirKeysNil(t *testing.T) {
	var nilKD *index.KeyDir
	if got := nilKD.Keys(); got != nil {
		t.Fatalf("nil Keys = %v, want nil", got)
	}
	var zeroKD index.KeyDir
	if got := zeroKD.Keys(); got != nil {
		t.Fatalf("zero Keys = %v, want nil", got)
	}
}
