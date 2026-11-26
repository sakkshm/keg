package keg

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sakkshm/keg/internal/codec"
	kegerr "github.com/sakkshm/keg/internal/err"
	"github.com/sakkshm/keg/internal/index"
	"github.com/sakkshm/keg/internal/storage"
)

type Keg struct {
	mu        sync.RWMutex
	dir       string
	opts      Options
	lock      *storage.DirLock
	keyDir    *index.KeyDir
	active    *storage.Segment
	immutable map[uint32]*storage.Segment // id -> old segment
	nextID    uint32
	closed    bool
}

const firstSegment uint32 = 1

func (db *Keg) checkOpen() error {
	if db.closed {
		return kegerr.ErrDBClosed
	}

	return nil
}

func Open(opts *Options) (*Keg, error) {
	if opts == nil {
		opts = DefaultOptions()
	}
	if opts.Dir == "" {
		opts.Dir = defaultDirName
	}
	if opts.MaxSegmentSize == 0 {
		opts.MaxSegmentSize = defaultMaxSegmentSize
	}

	// acquire dir lock
	lock, err := storage.Acquire(opts.Dir)
	if err != nil {
		return nil, err
	}

	db := &Keg{
		dir:       opts.Dir,
		opts:      *opts,
		lock:      lock,
		keyDir:    index.NewKeyDir(),
		immutable: make(map[uint32]*storage.Segment),
	}

	// recover and rebuild keydir
	if err := db.recover(); err != nil {
		// Release dir lock on recovery fail
		_ = lock.Release()
		return nil, err
	}

	return db, nil
}

// Recover keydir and manage segments when starting process
func (db *Keg) recover() (err error) {
	opened := make(map[uint32]*storage.Segment)
	defer func() {
		// close all opened segments
		if err != nil {
			for _, seg := range opened {
				_ = seg.Close()
			}
		}
	}()

	// Remove temp merge_ files (crash protection)
	matches, err := filepath.Glob(filepath.Join(db.dir, "merge_*"))
	if err != nil {
		return err
	}

	for _, p := range matches {
		if err := os.Remove(p); err != nil {
			return err
		}
	}

	// List and sort .data files
	entries, err := os.ReadDir(db.dir)
	if err != nil {
		return err
	}

	ids := make([]uint32, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".data") || strings.HasPrefix(name, "merge_") {
			continue
		}

		stem := strings.TrimSuffix(name, ".data")
		id64, parseErr := strconv.ParseUint(stem, 10, 32)
		if parseErr != nil {
			continue
		}

		ids = append(ids, uint32(id64))
	}

	sort.Slice(ids, func(i, j int) bool {
		return ids[i] < ids[j]
	})

	// open all segments as writeable, scan them,
	// populate keydir and truncate dirty trails
	for _, id := range ids {
		seg, openErr := storage.OpenActiveSegment(db.dir, id)
		if openErr != nil {
			return openErr
		}

		opened[id] = seg

		dataSize := seg.GetOffset()
		hints, hintErr := readHints(db.dir, id, dataSize)
		if hintErr == nil {
			for _, hint := range hints {
				applyHint(db.keyDir, id, hint)
			}
			continue
		}
		if !errors.Is(hintErr, os.ErrNotExist) {
			if err := storage.RemoveHint(db.dir, id); err != nil {
				return err
			}
		}

		good, dirty, scanErr := scanSegment(seg, db.keyDir)
		if scanErr != nil {
			return scanErr
		}
		if dirty {
			if err := seg.Truncate(good); err != nil {
				return err
			}
		}
	}

	// pick active segment and imutable segments
	if len(ids) == 0 {
		seg, openErr := storage.OpenActiveSegment(db.dir, firstSegment)
		if openErr != nil {
			return openErr
		}
		opened[firstSegment] = seg
		db.active = seg
		db.nextID = firstSegment + 1
		return nil
	}

	maxID := ids[len(ids)-1]
	// reopen old segments as immutable
	for _, id := range ids[:len(ids)-1] {
		seg := opened[id]
		if err := seg.Close(); err != nil {
			return err
		}
		delete(opened, id)

		old, err := storage.OpenOldSegment(db.dir, id)
		if err != nil {
			return err
		}
		opened[id] = old
		db.immutable[id] = old
	}
	db.active = opened[maxID]
	db.nextID = maxID + 1
	return nil
}

// iterates over each record in a segment and executes fn
func forEachRecord(seg *storage.Segment, fn func(pos uint64, rec codec.DataRecord, size uint64) error) (uint64, bool, error) {
	size := seg.GetOffset()
	var pos uint64
	for pos < size {
		remaining := size - pos
		if remaining < uint64(codec.HeaderSize) {
			return pos, true, nil
		}

		// read header first
		hdr := make([]byte, codec.HeaderSize)
		if err := seg.ReadAt(hdr, pos); err != nil {
			return pos, false, err
		}

		keyPosn := codec.ChecksumSize + codec.TimestampSize
		keySize := binary.LittleEndian.Uint32(hdr[keyPosn : keyPosn+4])
		valSize := binary.LittleEndian.Uint32(hdr[keyPosn+4 : keyPosn+8])

		total := uint64(codec.HeaderSize) + uint64(keySize)
		if valSize != codec.TombstoneValSize {
			// if not tombstone, include valSize
			total += uint64(valSize)
		}
		if total > remaining {
			return pos, true, nil
		}

		// read full record
		buf := make([]byte, total)
		if err := seg.ReadAt(buf, pos); err != nil {
			return pos, false, err
		}

		// decode and CRC check
		var rec codec.DataRecord
		if _, err := rec.Decode(buf); err != nil {
			return pos, true, nil
		}

		next := pos + total
		if err := fn(pos, rec, total); err != nil {
			return next, false, err
		}

		pos = next
	}

	return pos, false, nil
}

// scanSegment populates the keydir from a segemnt and
// returns the last good offset and whether the tail is dirty,
// and any read error.
func scanSegment(seg *storage.Segment, kd *index.KeyDir) (uint64, bool, error) {
	return forEachRecord(seg, func(pos uint64, rec codec.DataRecord, _ uint64) error {
		if rec.IsTombstone() {
			kd.Delete(rec.Key)
			return nil
		} else {
			kd.Put(rec.Key, index.KeyEntry{
				FileID:     seg.GetFileID(),
				RecordPosn: pos,
				ValSize:    rec.Header.ValSize,
				Timestamp:  rec.Header.Timestamp,
			})
			return nil
		}
	})
}

func hintFrom(pos uint64, rec codec.DataRecord) codec.HintRecord {
	return codec.HintRecord{
		Header:     rec.Header,
		RecordPosn: pos,
		Key:        rec.Key,
	}
}

func (db *Keg) maybeRotate(n uint64) error {
	if db.active == nil || db.active.GetOffset()+n <= db.opts.MaxSegmentSize {
		return nil
	}

	// if size is more than maxSegmentSize
	if err := db.active.Sync(); err != nil {
		return err
	}

	// truncate file to reject trails
	good, dirty, err := forEachRecord(db.active, func(uint64, codec.DataRecord, uint64) error {
		return nil
	})
	if err != nil {
		return err
	}
	if dirty {
		if err := db.active.Truncate(good); err != nil {
			return err
		}
	}

	// write hints for segment file
	if err := writeHintsForSegment(db.dir, db.active, false); err != nil {
		return err
	}

	// open new segment
	seg, err := storage.OpenActiveSegment(db.dir, db.nextID)
	if err != nil {
		return err
	}
	db.immutable[db.active.GetFileID()] = db.active
	db.active = seg
	db.nextID += 1
	return nil
}

func (db *Keg) Put(key string, value []byte) error {
	if db == nil {
		return kegerr.ErrDBClosed
	}

	db.mu.Lock()
	defer db.mu.Unlock()

	if err := db.checkOpen(); err != nil {
		return err
	}

	rec := codec.DataRecord{
		Header: codec.Header{
			Timestamp: uint64(time.Now().UnixNano()),
		},
		Key:   key,
		Value: value,
	}

	buf, err := rec.Encode()
	if err != nil {
		return err
	}
	if err := db.maybeRotate(uint64(len(buf))); err != nil {
		return err
	}

	pos, err := db.active.Write(buf)
	if err != nil {
		return err
	}

	db.keyDir.Put(key, index.KeyEntry{
		FileID:     db.active.GetFileID(),
		RecordPosn: pos,
		ValSize:    uint32(len(value)),
		Timestamp:  rec.Header.Timestamp,
	})

	if db.opts.SyncOnPut {
		return db.active.Sync()
	}
	return nil
}

func (db *Keg) Delete(key string) error {
	if db == nil {
		return kegerr.ErrDBClosed
	}

	db.mu.Lock()
	defer db.mu.Unlock()

	if err := db.checkOpen(); err != nil {
		return err
	}

	rec := codec.DataRecord{
		Header: codec.Header{
			Timestamp: uint64(time.Now().UnixNano()),
		},
		Key: key,
	}
	rec.MarkTombstone()

	buf, err := rec.Encode()
	if err != nil {
		return err
	}
	if err := db.maybeRotate(uint64(len(buf))); err != nil {
		return err
	}

	_, err = db.active.Write(buf)
	if err != nil {
		return err
	}

	db.keyDir.Delete(key)

	if db.opts.SyncOnPut {
		return db.active.Sync()
	}
	return nil
}

func (db *Keg) segmentFor(id uint32) *storage.Segment {
	if db.active != nil && id == db.active.GetFileID() {
		return db.active
	}

	return db.immutable[id]
}

func readRecord(seg *storage.Segment, e index.KeyEntry) (codec.DataRecord, error) {
	if seg == nil {
		return codec.DataRecord{}, kegerr.ErrSegmentNotFound
	}

	hdr := make([]byte, codec.HeaderSize)
	if err := seg.ReadAt(hdr, e.RecordPosn); err != nil {
		return codec.DataRecord{}, err
	}

	keyPosn := codec.ChecksumSize + codec.TimestampSize
	keySize := binary.LittleEndian.Uint32(hdr[keyPosn : keyPosn+4])
	valSize := binary.LittleEndian.Uint32(hdr[keyPosn+4 : keyPosn+8])
	total := uint64(codec.HeaderSize) + uint64(keySize)
	if valSize != codec.TombstoneValSize {
		total += uint64(valSize)
	}

	buf := make([]byte, int(total))
	if err := seg.ReadAt(buf, e.RecordPosn); err != nil {
		return codec.DataRecord{}, err
	}

	var rec codec.DataRecord
	n, err := rec.Decode(buf)
	if err != nil {
		return codec.DataRecord{}, err
	}
	if n != int(total) {
		return codec.DataRecord{}, kegerr.ErrCorruptRecord
	}

	return rec, nil
}

func (db *Keg) Get(key string) ([]byte, error) {
	if db == nil {
		return nil, kegerr.ErrDBClosed
	}
	db.mu.RLock()
	defer db.mu.RUnlock()
	if err := db.checkOpen(); err != nil {
		return nil, err
	}
	e, ok := db.keyDir.Get(key)
	if !ok {
		return nil, kegerr.ErrKeyNotFound
	}
	rec, err := readRecord(db.segmentFor(e.FileID), e)
	if err != nil {
		return nil, err
	}
	if rec.Key != key {
		return nil, kegerr.ErrCorruptRecord
	}
	return rec.Value, nil
}

func (db *Keg) Keys() ([]string, error) {
	if db == nil {
		return nil, kegerr.ErrDBClosed
	}
	db.mu.RLock()
	defer db.mu.RUnlock()
	if err := db.checkOpen(); err != nil {
		return nil, err
	}
	return db.keyDir.Keys(), nil
}

func (db *Keg) Sync() error {
	if db == nil {
		return kegerr.ErrDBClosed
	}
	db.mu.Lock()
	defer db.mu.Unlock()
	if err := db.checkOpen(); err != nil {
		return err
	}
	return db.active.Sync()
}

func (db *Keg) Close() error {
	if db == nil {
		return kegerr.ErrDBClosed
	}
	db.mu.Lock()
	defer db.mu.Unlock()
	if db.closed {
		return nil
	}
	db.closed = true

	// sync, then close active segment
	var errs []error
	if db.active != nil {
		errs = append(errs, db.active.Sync(), db.active.Close())
		db.active = nil
	}

	// close immutable segments
	for id, seg := range db.immutable {
		errs = append(errs, seg.Close())
		delete(db.immutable, id)
	}
	errs = append(errs, db.lock.Release())
	return errors.Join(errs...)
}
