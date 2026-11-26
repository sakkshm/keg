package keg

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/sakkshm/keg/internal/codec"
	kegerr "github.com/sakkshm/keg/internal/err"
	"github.com/sakkshm/keg/internal/index"
	"github.com/sakkshm/keg/internal/storage"
)

func hintFilePath(dir string, id uint32) string {
	return filepath.Join(dir, fmt.Sprintf("%08d.hint", id))
}

func appendHints(t *testing.T, dir string, id uint32, recs ...codec.HintRecord) {
	t.Helper()

	h, err := storage.CreateHint(dir, id)
	if err != nil {
		t.Fatalf("CreateHint: %v", err)
	}
	for _, rec := range recs {
		if err := h.Append(rec); err != nil {
			t.Fatalf("Append: %v", err)
		}
	}
	if err := h.Sync(); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if err := h.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestWriteReadHints(t *testing.T) {
	dir := t.TempDir()
	const id uint32 = 7

	seg, err := storage.OpenActiveSegment(dir, id)
	if err != nil {
		t.Fatalf("OpenActiveSegment: %v", err)
	}
	defer seg.Close()

	put := codec.DataRecord{
		Header: codec.Header{Timestamp: 11},
		Key:    "a",
		Value:  []byte("one"),
	}
	putRaw, err := put.Encode()
	if err != nil {
		t.Fatalf("Encode put: %v", err)
	}
	putPos, err := seg.Write(putRaw)
	if err != nil {
		t.Fatalf("Write put: %v", err)
	}

	del := codec.DataRecord{
		Header: codec.Header{Timestamp: 22},
		Key:    "b",
	}
	del.MarkTombstone()
	delRaw, err := del.Encode()
	if err != nil {
		t.Fatalf("Encode delete: %v", err)
	}
	delPos, err := seg.Write(delRaw)
	if err != nil {
		t.Fatalf("Write delete: %v", err)
	}

	if err := writeHintsForSegment(dir, seg, false); err != nil {
		t.Fatalf("writeHintsForSegment: %v", err)
	}

	got, err := readHints(dir, id, seg.GetOffset())
	if err != nil {
		t.Fatalf("readHints: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("len(hints) = %d, want 2", len(got))
	}

	if h := got[0]; h.Key != "a" || h.RecordPosn != putPos ||
		h.Header.ValSize != 3 || h.Header.Timestamp != 11 || h.IsTombstone() {
		t.Fatalf("normal hint = %+v", h)
	}
	if h := got[1]; h.Key != "b" || h.RecordPosn != delPos ||
		h.Header.Timestamp != 22 || !h.IsTombstone() {
		t.Fatalf("tombstone hint = %+v", h)
	}
}

func TestRotationWritesHint(t *testing.T) {
	dir := t.TempDir()
	opts := DefaultOptions()
	opts.Dir = dir
	opts.MaxSegmentSize = 40

	db, err := Open(opts)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	}()

	for _, key := range []string{"a", "b", "c"} {
		if err := db.Put(key, []byte(key+"1")); err != nil {
			t.Fatalf("Put %q: %v", key, err)
		}
	}

	info, err := os.Stat(filepath.Join(dir, "00000001.data"))
	if err != nil {
		t.Fatalf("Stat data file: %v", err)
	}

	hints, err := readHints(dir, 1, uint64(info.Size()))
	if err != nil {
		t.Fatalf("readHints: %v", err)
	}
	if len(hints) != 1 || hints[0].Key != "a" {
		t.Fatalf("hints = %+v, want one hint for a", hints)
	}
}

func TestReadHintsErrors(t *testing.T) {
	t.Run("missing hint", func(t *testing.T) {
		_, err := readHints(t.TempDir(), 7, 0)
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("err = %v, want os.ErrNotExist", err)
		}
	})

	t.Run("bad crc", func(t *testing.T) {
		dir := t.TempDir()
		const id uint32 = 7
		rec := codec.HintRecord{
			Header:     codec.Header{Timestamp: 1, ValSize: 2},
			RecordPosn: 0,
			Key:        "a",
		}
		appendHints(t, dir, id, rec)

		path := hintFilePath(dir, id)
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("ReadFile: %v", err)
		}
		raw[0] ^= 0xff
		if err := os.WriteFile(path, raw, 0o644); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}

		_, err = readHints(dir, id, 23)
		if !errors.Is(err, kegerr.ErrChecksumMismatch) {
			t.Fatalf("err = %v, want ErrChecksumMismatch", err)
		}
	})

	t.Run("record past data size", func(t *testing.T) {
		dir := t.TempDir()
		const id uint32 = 7
		rec := codec.HintRecord{
			Header:     codec.Header{Timestamp: 1, ValSize: 1},
			RecordPosn: 1000,
			Key:        "a",
		}
		appendHints(t, dir, id, rec)

		_, err := readHints(dir, id, 10)
		if !errors.Is(err, kegerr.ErrCorruptRecord) {
			t.Fatalf("err = %v, want ErrCorruptRecord", err)
		}
	})

	t.Run("exact eof mismatch", func(t *testing.T) {
		dir := t.TempDir()
		const id uint32 = 7
		rec := codec.HintRecord{
			Header:     codec.Header{Timestamp: 1, ValSize: 2},
			RecordPosn: 0,
			Key:        "a",
		}
		appendHints(t, dir, id, rec)

		_, err := readHints(dir, id, 24)
		if !errors.Is(err, kegerr.ErrCorruptRecord) {
			t.Fatalf("err = %v, want ErrCorruptRecord", err)
		}
	})
}

func TestApplyHint(t *testing.T) {
	kd := index.NewKeyDir()
	kd.Put("stale", index.KeyEntry{FileID: 1})

	normal := codec.HintRecord{
		Header:     codec.Header{Timestamp: 9, ValSize: 4},
		RecordPosn: 42,
		Key:        "a",
	}
	applyHint(kd, 7, normal)

	want := index.KeyEntry{FileID: 7, RecordPosn: 42, ValSize: 4, Timestamp: 9}
	if got, ok := kd.Get("a"); !ok || got != want {
		t.Fatalf("Get(a) = (%+v, %v), want (%+v, true)", got, ok, want)
	}

	del := codec.HintRecord{Key: "stale"}
	del.MarkTombstone()
	applyHint(kd, 7, del)
	if _, ok := kd.Get("stale"); ok {
		t.Fatal("stale key still present after tombstone hint")
	}
}
