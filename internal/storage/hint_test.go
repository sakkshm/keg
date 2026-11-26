package storage_test

import (
	"errors"
	"os"
	"testing"

	"github.com/sakkshm/keg/internal/codec"
	kegerr "github.com/sakkshm/keg/internal/err"
	"github.com/sakkshm/keg/internal/storage"
)

func TestHintRoundTrip(t *testing.T) {
	dir := t.TempDir()

	h, err := storage.CreateHint(dir, 7)
	if err != nil {
		t.Fatalf("CreateHint: %v", err)
	}

	normal := codec.HintRecord{
		Header:     codec.Header{Timestamp: 1, ValSize: 3},
		RecordPosn: 10,
		Key:        "a",
	}
	tombstone := codec.HintRecord{
		Header:     codec.Header{Timestamp: 2},
		RecordPosn: 30,
		Key:        "b",
	}
	tombstone.MarkTombstone()

	for _, rec := range []codec.HintRecord{normal, tombstone} {
		if err := h.Append(rec); err != nil {
			t.Fatalf("Append: %v", err)
		}
	}
	if got := h.GetFileID(); got != 7 {
		t.Fatalf("GetFileID = %d, want 7", got)
	}
	size, err := h.Size()
	if err != nil {
		t.Fatalf("Size: %v", err)
	}
	if got := h.GetOffset(); got != size {
		t.Fatalf("GetOffset = %d, want %d", got, size)
	}
	if err := h.Sync(); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if err := h.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	r, err := storage.OpenHint(dir, 7)
	if err != nil {
		t.Fatalf("OpenHint: %v", err)
	}
	defer r.Close()

	got, err := r.Records()
	if err != nil {
		t.Fatalf("Records: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("len(Records) = %d, want 2", len(got))
	}

	if got[0].Key != "a" || got[0].RecordPosn != 10 || got[0].Header.ValSize != 3 {
		t.Fatalf("normal hint = %+v", got[0])
	}
	if got[1].Key != "b" || got[1].RecordPosn != 30 || !got[1].IsTombstone() {
		t.Fatalf("tombstone hint = %+v", got[1])
	}
}

func TestHintAppendReadOnly(t *testing.T) {
	dir := t.TempDir()

	h, err := storage.CreateHint(dir, 7)
	if err != nil {
		t.Fatalf("CreateHint: %v", err)
	}
	if err := h.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	r, err := storage.OpenHint(dir, 7)
	if err != nil {
		t.Fatalf("OpenHint: %v", err)
	}
	defer r.Close()

	rec := codec.HintRecord{RecordPosn: 0, Key: "a"}
	if err := r.Append(rec); !errors.Is(err, kegerr.ErrImmutableSegment) {
		t.Fatalf("Append on read-only hint = %v, want ErrImmutableSegment", err)
	}
}

func TestRemoveHint(t *testing.T) {
	dir := t.TempDir()

	h, err := storage.CreateHint(dir, 7)
	if err != nil {
		t.Fatalf("CreateHint: %v", err)
	}
	if err := h.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	if err := storage.RemoveHint(dir, 7); err != nil {
		t.Fatalf("RemoveHint: %v", err)
	}

	if _, err := storage.OpenHint(dir, 7); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("OpenHint after remove = %v, want os.ErrNotExist", err)
	}
}
