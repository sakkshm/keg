package errors

import "errors"

var (
	ErrMergeTooLarge = errors.New("keg: merge output exceeds available segment IDs")
	ErrDBClosed      = errors.New("keg: db closed")

	ErrKeyNotFound      = errors.New("codec: key not found")
	ErrCorruptRecord    = errors.New("codec: corrupted records")
	ErrChecksumMismatch = errors.New("codec: crc32 checksum mismatch")
	ErrRecordTooSmall   = errors.New("codec: key or value is less than header size")
	ErrRecordTooLarge   = errors.New("codec: key or value exceeds uint32 max size")

	ErrLocked           = errors.New("storage: directory is locked by another process")
	ErrImmutableSegment = errors.New("storage: segment is immutable")
	ErrSegmentClosed    = errors.New("storage: segment is closed")
	ErrSegmentNotFound  = errors.New("storage: segment not found")
	ErrInvalidTruncate  = errors.New("storage: truncate target beyond file size")
)
