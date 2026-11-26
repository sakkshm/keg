package keg

import (
	"errors"
	"os"
	"sort"

	"github.com/sakkshm/keg/internal/codec"
	kegerr "github.com/sakkshm/keg/internal/err"
	"github.com/sakkshm/keg/internal/index"
	"github.com/sakkshm/keg/internal/storage"
)

type mergeUpdate struct {
	key   string
	entry index.KeyEntry
}

func (db *Keg) Merge() error {
	if db == nil {
		return kegerr.ErrDBClosed
	}

	// Hold the lock so no reader sees files
	// renamed before KeyDir is updated.
	db.mu.Lock()
	defer db.mu.Unlock()

	if err := db.checkOpen(); err != nil {
		return err
	}

	// The active segment is still being appended,
	// so only immutable segments are compacted.
	if len(db.immutable) == 0 {
		return nil
	}

	ids := make([]uint32, 0, len(db.immutable))
	for id := range db.immutable {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })

	// Output IDs are reused from the immutable set,
	nextID := ids[0]
	var outIDs []uint32
	var updates []mergeUpdate
	var current *storage.Segment

	// On failure before cutover, remove temp files
	// so originals remain authoritative.
	cleanup := func() {
		if current != nil {
			_ = current.Close()
		}
		for _, id := range outIDs {
			_ = storage.RemoveMergeSegment(db.dir, id)
			_ = storage.RemoveMergeHint(db.dir, id)
		}
	}

	openNext := func() error {
		if current != nil {
			if err := current.Sync(); err != nil {
				return err
			}
			if err := writeHintsForSegment(db.dir, current, true); err != nil {
				return err
			}
			if err := current.Close(); err != nil {
				return err
			}
			current = nil
		}
		// One more output ID would collide with the active segment.
		if len(outIDs) == len(ids) {
			return kegerr.ErrMergeTooLarge
		}
		seg, err := storage.OpenMergeSegment(db.dir, nextID)
		if err != nil {
			return err
		}
		outIDs = append(outIDs, nextID)
		nextID++
		current = seg
		return nil
	}

	for _, id := range ids {
		seg := db.immutable[id]
		_, _, err := forEachRecord(seg, func(pos uint64, rec codec.DataRecord, _ uint64) error {
			// Once older segments are gone, tombstones have nothing left to hide.
			if rec.IsTombstone() {
				return nil
			}
			// A version survives only when KeyDir points at this exact record.
			e, ok := db.keyDir.Get(rec.Key)
			if !ok || e.FileID != id || e.RecordPosn != pos {
				return nil
			}

			raw, err := rec.Encode()
			if err != nil {
				return err
			}
			if current == nil || current.GetOffset()+uint64(len(raw)) > db.opts.MaxSegmentSize {
				if err := openNext(); err != nil {
					return err
				}
			}
			newPos, err := current.Write(raw)
			if err != nil {
				return err
			}

			updates = append(updates, mergeUpdate{
				key: rec.Key,
				entry: index.KeyEntry{
					FileID:     current.GetFileID(),
					RecordPosn: newPos,
					ValSize:    rec.Header.ValSize,
					Timestamp:  rec.Header.Timestamp,
				},
			})
			return nil
		})
		if err != nil {
			cleanup()
			return err
		}
	}

	// Finalize the last output the same way as a rollover.
	if current != nil {
		if err := current.Sync(); err != nil {
			cleanup()
			return err
		}
		if err := writeHintsForSegment(db.dir, current, true); err != nil {
			cleanup()
			return err
		}
		if err := current.Close(); err != nil {
			cleanup()
			return err
		}
		current = nil
	}

	// Publish merged files before deleting any original.
	for _, id := range outIDs {
		if err := storage.RenameMergeSegment(db.dir, id); err != nil {
			return err
		}
		if err := storage.RenameMergeHint(db.dir, id); err != nil {
			return err
		}
	}

	// KeyDir points at final files only after both renames succeed.
	for _, u := range updates {
		db.keyDir.Put(u.key, u.entry)
	}

	// Reused IDs now hold merged bytes and must not be removed.
	outSet := make(map[uint32]bool, len(outIDs))
	for _, id := range outIDs {
		outSet[id] = true
	}

	// Collect cleanup errors so registration of merged segments still completes.
	var errs []error
	for _, id := range ids {
		errs = append(errs, db.immutable[id].Close())
		delete(db.immutable, id)
		if !outSet[id] {
			if err := storage.RemoveSegment(db.dir, id); err != nil && !errors.Is(err, os.ErrNotExist) {
				errs = append(errs, err)
			}
			if err := storage.RemoveHint(db.dir, id); err != nil && !errors.Is(err, os.ErrNotExist) {
				errs = append(errs, err)
			}
		}
	}
	for _, id := range outIDs {
		seg, err := storage.OpenOldSegment(db.dir, id)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		db.immutable[id] = seg
	}
	return errors.Join(errs...)
}
