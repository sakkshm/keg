package errors

import "errors"

var (
	ErrKeyNotFound   = errors.New("key not found")
	ErrCorruptRecord = errors.New("corrupted records")
	ErrDBClosed      = errors.New("db closed")
	ErrLocked        = errors.New("locked")

	ErrChecksumMismatch = errors.New("codec: crc32 checksum mismatch")
	ErrRecordTooSmall   = errors.New("codec: key or value is less than header size")
	ErrRecordTooLarge   = errors.New("codec: key or value exceeds uint32 max size")
)
