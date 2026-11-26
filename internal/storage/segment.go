package storage

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	kegerr "github.com/sakkshm/keg/internal/err"
)

type Segment struct {
	fileID    uint32
	path      string
	file      *os.File
	offset    uint64
	immutable bool
	writeErr  error
}

func getNameFromFileID(fileID uint32) string {
	return fmt.Sprintf("%08d.data", fileID)
}

func getMergeNameFromFileID(fileID uint32) string {
	return fmt.Sprintf("merge_%08d.data", fileID)
}

func openSegment(dir string, id uint32, readonly bool) (*Segment, error) {
	path := filepath.Join(dir, getNameFromFileID(id))

	var f *os.File
	var err error
	if readonly {
		f, err = os.OpenFile(path, os.O_RDONLY, 0)
	} else {
		f, err = os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	}
	if err != nil {
		return nil, err
	}

	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}

	return &Segment{
		fileID:    id,
		path:      path,
		file:      f,
		offset:    uint64(info.Size()), // End of File to Append
		immutable: readonly,
	}, nil
}

func OpenOldSegment(dir string, id uint32) (*Segment, error) {
	// Old Segments are Read-Only
	return openSegment(dir, id, true)
}

func OpenActiveSegment(dir string, id uint32) (*Segment, error) {
	// Active Segments are Read + Append
	return openSegment(dir, id, false)
}

func (s *Segment) Close() error {
	// Null check (if not init)
	if s == nil || s.file == nil {
		return nil
	}

	err := s.file.Close()
	s.file = nil
	return err
}

func (s *Segment) Write(data []byte) (uint64, error) {
	// Null check
	if s == nil || s.file == nil {
		return 0, kegerr.ErrSegmentClosed
	}
	// Old Segments cannot be changed
	if s.immutable {
		return 0, kegerr.ErrImmutableSegment
	}
	// Sealed after a failed rollback; the tail is dirty and un-truncatable.
	if s.writeErr != nil {
		return 0, s.writeErr
	}
	// Empty data -> return posn or cursor
	if len(data) == 0 {
		return s.offset, nil
	}

	startPos := s.offset
	n, err := s.file.WriteAt(data, int64(s.offset))
	s.offset += uint64(n)
	if err != nil {
		return 0, s.rollback(startPos, err)
	}

	return startPos, nil
}

func (s *Segment) rollback(startPos uint64, writeErr error) error {
	if s.offset == startPos {
		// Nothing was written
		return writeErr
	}
	if truncErr := s.file.Truncate(int64(startPos)); truncErr != nil {
		// Truncate failed, so s.offset remains at the actual physical file size.
		// Seal the segment: later writes must not append past the torn tail.
		err := errors.Join(writeErr, truncErr)
		s.writeErr = err
		return err
	}
	s.offset = startPos
	return writeErr
}

func (s *Segment) ReadAt(p []byte, off uint64) error {
	if s == nil || s.file == nil {
		return kegerr.ErrSegmentClosed
	}
	if len(p) == 0 {
		return nil
	}
	if off > s.offset || uint64(len(p)) > s.offset-off {
		return io.ErrUnexpectedEOF
	}

	// ReadAt reads len(p) bytes at offset off
	_, err := s.file.ReadAt(p, int64(off))
	return err
}

// Sync flushes buffered writes to disk.
func (s *Segment) Sync() error {
	if s == nil || s.file == nil {
		return kegerr.ErrSegmentClosed
	}
	return s.file.Sync()
}

func (s *Segment) Size() (uint64, error) {
	if s == nil || s.file == nil {
		return 0, kegerr.ErrSegmentClosed
	}
	info, err := s.file.Stat()
	if err != nil {
		return 0, err
	}
	return uint64(info.Size()), nil
}

// Truncate shortens the file to target bytes and resets the write offset.
func (s *Segment) Truncate(target uint64) error {
	if s == nil || s.file == nil {
		return kegerr.ErrSegmentClosed
	}
	if s.immutable {
		return kegerr.ErrImmutableSegment
	}
	size, err := s.Size()
	if err != nil {
		return err
	}
	if target > size {
		return kegerr.ErrInvalidTruncate
	}
	if err := s.file.Truncate(int64(target)); err != nil {
		return err
	}
	s.offset = target
	return nil
}

func (s *Segment) GetFileID() uint32 {
	if s == nil {
		return 0
	}
	return s.fileID
}

func (s *Segment) GetOffset() uint64 {
	if s == nil {
		return 0
	}
	return s.offset
}

func OpenMergeSegment(dir string, id uint32) (*Segment, error) {
	path := filepath.Join(dir, getMergeNameFromFileID(id))

	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}

	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}

	return &Segment{
		fileID: id,
		path:   path,
		file:   f,
		offset: uint64(info.Size()),
	}, nil
}

func RemoveSegment(dir string, id uint32) error {
	return os.Remove(filepath.Join(dir, getNameFromFileID(id)))
}

func RemoveMergeSegment(dir string, id uint32) error {
	return os.Remove(filepath.Join(dir, getMergeNameFromFileID(id)))
}

func RenameMergeSegment(dir string, id uint32) error {
	return os.Rename(
		filepath.Join(dir, getMergeNameFromFileID(id)),
		filepath.Join(dir, getNameFromFileID(id)),
	)
}
