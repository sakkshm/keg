package storage_test

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	kegerr "github.com/sakkshm/keg/internal/err"
	"github.com/sakkshm/keg/internal/storage"
)

func newActiveSegment(t *testing.T, id uint32) (*storage.Segment, string) {
	t.Helper()

	dir := t.TempDir()
	seg, err := storage.OpenActiveSegment(dir, id)
	if err != nil {
		t.Fatalf("OpenActiveSegment: %v", err)
	}
	t.Cleanup(func() {
		if err := seg.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})

	return seg, dir
}

func TestSegmentWriteReadPositions(t *testing.T) {
	seg, dir := newActiveSegment(t, 7)

	if got := seg.GetFileID(); got != 7 {
		t.Fatalf("GetFileID = %d, want 7", got)
	}
	if got := seg.GetOffset(); got != 0 {
		t.Fatalf("initial GetOffset = %d, want 0", got)
	}

	blobs := [][]byte{
		[]byte("hello"),
		[]byte("world!"),
		[]byte("keg"),
	}
	wantPos := []uint64{0, 5, 11}

	for i, blob := range blobs {
		pos, err := seg.Write(blob)
		if err != nil {
			t.Fatalf("Write %d: %v", i, err)
		}
		if pos != wantPos[i] {
			t.Fatalf("Write %d pos = %d, want %d", i, pos, wantPos[i])
		}
	}

	if got := seg.GetOffset(); got != 14 {
		t.Fatalf("GetOffset = %d, want 14", got)
	}
	size, err := seg.Size()
	if err != nil {
		t.Fatalf("Size: %v", err)
	}
	if size != 14 {
		t.Fatalf("Size = %d, want 14", size)
	}

	for i, blob := range blobs {
		buf := make([]byte, len(blob))
		if err := seg.ReadAt(buf, wantPos[i]); err != nil {
			t.Fatalf("ReadAt %d: %v", i, err)
		}
		if !bytes.Equal(buf, blob) {
			t.Fatalf("ReadAt %d = %q, want %q", i, buf, blob)
		}
	}

	if pos, err := seg.Write(nil); err != nil || pos != 14 {
		t.Fatalf("empty Write = (%d,%v), want (14,nil)", pos, err)
	}
	if got := seg.GetOffset(); got != 14 {
		t.Fatalf("GetOffset after empty Write = %d, want 14", got)
	}

	if _, err := os.Stat(filepath.Join(dir, "00000007.data")); err != nil {
		t.Fatalf("segment file missing: %v", err)
	}
}

func TestSegmentReadOnlyReopen(t *testing.T) {
	dir := t.TempDir()

	seg, err := storage.OpenActiveSegment(dir, 3)
	if err != nil {
		t.Fatalf("OpenActiveSegment: %v", err)
	}
	if _, err := seg.Write([]byte("abc")); err != nil {
		t.Fatalf("Write first: %v", err)
	}
	if _, err := seg.Write([]byte("defgh")); err != nil {
		t.Fatalf("Write second: %v", err)
	}
	if err := seg.Close(); err != nil {
		t.Fatalf("Close active: %v", err)
	}

	old, err := storage.OpenOldSegment(dir, 3)
	if err != nil {
		t.Fatalf("OpenOldSegment: %v", err)
	}
	t.Cleanup(func() {
		if err := old.Close(); err != nil {
			t.Errorf("Close old: %v", err)
		}
	})

	if got := old.GetOffset(); got != 8 {
		t.Fatalf("GetOffset = %d, want 8", got)
	}

	buf := make([]byte, 5)
	if err := old.ReadAt(buf, 3); err != nil {
		t.Fatalf("ReadAt: %v", err)
	}
	if !bytes.Equal(buf, []byte("defgh")) {
		t.Fatalf("ReadAt = %q, want defgh", buf)
	}

	if _, err := old.Write([]byte("x")); !errors.Is(err, kegerr.ErrImmutableSegment) {
		t.Fatalf("Write = %v, want ErrImmutableSegment", err)
	}
	if err := old.Truncate(0); !errors.Is(err, kegerr.ErrImmutableSegment) {
		t.Fatalf("Truncate = %v, want ErrImmutableSegment", err)
	}
}

func TestSegmentTruncate(t *testing.T) {
	seg, _ := newActiveSegment(t, 9)

	for _, blob := range [][]byte{[]byte("hello"), []byte("world!"), []byte("keg")} {
		if _, err := seg.Write(blob); err != nil {
			t.Fatalf("Write: %v", err)
		}
	}

	if err := seg.Truncate(11); err != nil {
		t.Fatalf("Truncate: %v", err)
	}
	if got := seg.GetOffset(); got != 11 {
		t.Fatalf("GetOffset = %d, want 11", got)
	}
	size, err := seg.Size()
	if err != nil {
		t.Fatalf("Size: %v", err)
	}
	if size != 11 {
		t.Fatalf("Size = %d, want 11", size)
	}

	buf := make([]byte, 3)
	if err := seg.ReadAt(buf, 11); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("ReadAt past tail = %v, want io.ErrUnexpectedEOF", err)
	}

	if err := seg.Truncate(12); !errors.Is(err, kegerr.ErrInvalidTruncate) {
		t.Fatalf("Truncate beyond size = %v, want ErrInvalidTruncate", err)
	}
}

func TestSegmentClosedGuards(t *testing.T) {
	seg, _ := newActiveSegment(t, 1)

	if err := seg.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := seg.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}

	if _, err := seg.Write([]byte("x")); !errors.Is(err, kegerr.ErrSegmentClosed) {
		t.Fatalf("Write = %v, want ErrSegmentClosed", err)
	}
	if err := seg.ReadAt(make([]byte, 1), 0); !errors.Is(err, kegerr.ErrSegmentClosed) {
		t.Fatalf("ReadAt = %v, want ErrSegmentClosed", err)
	}
	if err := seg.Sync(); !errors.Is(err, kegerr.ErrSegmentClosed) {
		t.Fatalf("Sync = %v, want ErrSegmentClosed", err)
	}
	if _, err := seg.Size(); !errors.Is(err, kegerr.ErrSegmentClosed) {
		t.Fatalf("Size = %v, want ErrSegmentClosed", err)
	}
	if err := seg.Truncate(0); !errors.Is(err, kegerr.ErrSegmentClosed) {
		t.Fatalf("Truncate = %v, want ErrSegmentClosed", err)
	}

	var nilSeg *storage.Segment
	if err := nilSeg.Close(); err != nil {
		t.Fatalf("nil Close: %v", err)
	}
	if _, err := nilSeg.Write([]byte("x")); !errors.Is(err, kegerr.ErrSegmentClosed) {
		t.Fatalf("nil Write = %v, want ErrSegmentClosed", err)
	}
	if err := nilSeg.ReadAt(make([]byte, 1), 0); !errors.Is(err, kegerr.ErrSegmentClosed) {
		t.Fatalf("nil ReadAt = %v, want ErrSegmentClosed", err)
	}
	if err := nilSeg.Sync(); !errors.Is(err, kegerr.ErrSegmentClosed) {
		t.Fatalf("nil Sync = %v, want ErrSegmentClosed", err)
	}
	if _, err := nilSeg.Size(); !errors.Is(err, kegerr.ErrSegmentClosed) {
		t.Fatalf("nil Size = %v, want ErrSegmentClosed", err)
	}
	if err := nilSeg.Truncate(0); !errors.Is(err, kegerr.ErrSegmentClosed) {
		t.Fatalf("nil Truncate = %v, want ErrSegmentClosed", err)
	}
	if got := nilSeg.GetFileID(); got != 0 {
		t.Fatalf("nil GetFileID = %d, want 0", got)
	}
	if got := nilSeg.GetOffset(); got != 0 {
		t.Fatalf("nil GetOffset = %d, want 0", got)
	}
}

func TestSegmentReadAtEmpty(t *testing.T) {
	seg, _ := newActiveSegment(t, 12)

	if err := seg.ReadAt(nil, 0); err != nil {
		t.Fatalf("ReadAt empty: %v", err)
	}
	if got := seg.GetOffset(); got != 0 {
		t.Fatalf("GetOffset = %d, want 0", got)
	}
}
