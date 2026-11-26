package storage

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/sakkshm/keg/internal/codec"
	kegerr "github.com/sakkshm/keg/internal/err"
)

type Hint struct {
	fileID    uint32
	path      string
	file      *os.File
	offset    uint64
	immutable bool
	writeErr  error
}

func getHintNameFromFileID(fileID uint32) string {
	return fmt.Sprintf("%08d.hint", fileID)
}

func hintPath(dir string, id uint32) string {
	return filepath.Join(dir, getHintNameFromFileID(id))
}

func openHintAt(path string, id uint32, readonly, truncate bool) (*Hint, error) {
	var f *os.File
	var err error
	if readonly {
		f, err = os.OpenFile(path, os.O_RDONLY, 0)
	} else {
		flag := os.O_CREATE | os.O_RDWR
		if truncate {
			flag |= os.O_TRUNC
		}
		f, err = os.OpenFile(path, flag, 0o644)
	}
	if err != nil {
		return nil, err
	}

	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}

	return &Hint{
		fileID:    id,
		path:      path,
		file:      f,
		offset:    uint64(info.Size()), // End of File to Append
		immutable: readonly,
	}, nil
}

func openHint(dir string, id uint32, readonly, truncate bool) (*Hint, error) {
	return openHintAt(hintPath(dir, id), id, readonly, truncate)
}

func CreateHint(dir string, id uint32) (*Hint, error) {
	return openHint(dir, id, false, true)
}

func OpenHint(dir string, id uint32) (*Hint, error) {
	return openHint(dir, id, true, false)
}

func RemoveHint(dir string, id uint32) error {
	return os.Remove(hintPath(dir, id))
}

func getMergeHintNameFromFileID(fileID uint32) string {
	return fmt.Sprintf("merge_%08d.hint", fileID)
}

func CreateMergeHint(dir string, id uint32) (*Hint, error) {
	path := filepath.Join(dir, getMergeHintNameFromFileID(id))
	return openHintAt(path, id, false, true)
}

func RemoveMergeHint(dir string, id uint32) error {
	return os.Remove(filepath.Join(dir, getMergeHintNameFromFileID(id)))
}

func RenameMergeHint(dir string, id uint32) error {
	return os.Rename(
		filepath.Join(dir, getMergeHintNameFromFileID(id)),
		filepath.Join(dir, getHintNameFromFileID(id)),
	)
}

func (h *Hint) Close() error {
	// Null check (if not init)
	if h == nil || h.file == nil {
		return nil
	}

	err := h.file.Close()
	h.file = nil
	return err
}

func (h *Hint) Append(rec codec.HintRecord) error {
	// Null check
	if h == nil || h.file == nil {
		return kegerr.ErrSegmentClosed
	}
	// Old Segments cannot be changed
	if h.immutable {
		return kegerr.ErrImmutableSegment
	}
	// Sealed after a failed rollback; the tail is dirty and un-truncatable.
	if h.writeErr != nil {
		return h.writeErr
	}

	raw, err := rec.Encode()
	if err != nil {
		return err
	}
	// Empty data -> return posn or cursor
	if len(raw) == 0 {
		return nil
	}

	startPos := h.offset
	n, err := h.file.WriteAt(raw, int64(h.offset))
	h.offset += uint64(n)
	if err != nil {
		return h.rollback(startPos, err)
	}

	return nil
}

func (h *Hint) rollback(startPos uint64, writeErr error) error {
	if h.offset == startPos {
		// Nothing was written
		return writeErr
	}
	if truncErr := h.file.Truncate(int64(startPos)); truncErr != nil {
		// Truncate failed, so h.offset remains at the actual physical file size.
		// Seal the hint: later appends must not go past the torn tail.
		err := errors.Join(writeErr, truncErr)
		h.writeErr = err
		return err
	}
	h.offset = startPos
	return writeErr
}

func (h *Hint) ReadAt(p []byte, off uint64) error {
	if h == nil || h.file == nil {
		return kegerr.ErrSegmentClosed
	}
	if len(p) == 0 {
		return nil
	}
	if off > h.offset || uint64(len(p)) > h.offset-off {
		return io.ErrUnexpectedEOF
	}

	// ReadAt reads len(p) bytes at offset off
	_, err := h.file.ReadAt(p, int64(off))
	return err
}

// Sync flushes buffered writes to disk.
func (h *Hint) Sync() error {
	if h == nil || h.file == nil {
		return kegerr.ErrSegmentClosed
	}
	return h.file.Sync()
}

func (h *Hint) Size() (uint64, error) {
	if h == nil || h.file == nil {
		return 0, kegerr.ErrSegmentClosed
	}
	info, err := h.file.Stat()
	if err != nil {
		return 0, err
	}
	return uint64(info.Size()), nil
}

// Truncate shortens the file to target bytes and resets the write offset.
func (h *Hint) Truncate(target uint64) error {
	if h == nil || h.file == nil {
		return kegerr.ErrSegmentClosed
	}
	if h.immutable {
		return kegerr.ErrImmutableSegment
	}
	size, err := h.Size()
	if err != nil {
		return err
	}
	if target > size {
		return kegerr.ErrInvalidTruncate
	}
	if err := h.file.Truncate(int64(target)); err != nil {
		return err
	}
	h.offset = target
	return nil
}

func (h *Hint) Records() ([]codec.HintRecord, error) {
	if h == nil || h.file == nil {
		return nil, kegerr.ErrSegmentClosed
	}

	size, err := h.Size()
	if err != nil {
		return nil, err
	}
	raw := make([]byte, size)
	if err := h.ReadAt(raw, 0); err != nil {
		return nil, err
	}

	var records []codec.HintRecord
	for off := 0; off < len(raw); {
		var rec codec.HintRecord
		n, err := rec.Decode(raw[off:])
		if err != nil {
			return nil, err
		}
		records = append(records, rec)
		off += n
	}

	return records, nil
}

func (h *Hint) GetFileID() uint32 {
	if h == nil {
		return 0
	}
	return h.fileID
}

func (h *Hint) GetOffset() uint64 {
	if h == nil {
		return 0
	}
	return h.offset
}
