package keg

import (
	"github.com/sakkshm/keg/internal/codec"
	kegerr "github.com/sakkshm/keg/internal/err"
	"github.com/sakkshm/keg/internal/index"
	"github.com/sakkshm/keg/internal/storage"
)

func writeHintsForSegment(dir string, seg *storage.Segment, merge bool) (err error) {
	id := seg.GetFileID()

	createHint := storage.CreateHint
	removeHint := storage.RemoveHint

	if merge {
		createHint = storage.CreateMergeHint
		removeHint = storage.RemoveMergeHint
	}

	h, err := createHint(dir, id)
	if err != nil {
		return err
	}
	defer func() {
		_ = h.Close()
		if err != nil {
			_ = removeHint(dir, id)
		}
	}()

	_, dirty, err := forEachRecord(seg, func(pos uint64, rec codec.DataRecord, _ uint64) error {
		return h.Append(hintFrom(pos, rec))
	})

	if err != nil {
		return err
	}
	if dirty {
		return kegerr.ErrCorruptRecord
	}
	return h.Sync()
}

func readHints(dir string, id uint32, dataSize uint64) ([]codec.HintRecord, error) {
	h, err := storage.OpenHint(dir, id)
	if err != nil {
		return nil, err
	}
	defer h.Close()

	records, err := h.Records()
	if err != nil {
		return nil, err
	}

	var maxEnd uint64
	for _, hint := range records {
		valBytes := uint64(0)
		if !hint.IsTombstone() {
			valBytes = uint64(hint.Header.ValSize)
		}
		tail := uint64(codec.HeaderSize) + uint64(hint.Header.KeySize) + valBytes
		if hint.RecordPosn > dataSize || tail > dataSize-hint.RecordPosn {
			return nil, kegerr.ErrCorruptRecord
		}
		end := hint.RecordPosn + tail
		if end > maxEnd {
			maxEnd = end
		}
	}
	if maxEnd != dataSize {
		return nil, kegerr.ErrCorruptRecord
	}
	return records, nil
}

func applyHint(kd *index.KeyDir, id uint32, hint codec.HintRecord) {
	if hint.IsTombstone() {
		kd.Delete(hint.Key)
		return
	}
	kd.Put(hint.Key, index.KeyEntry{
		FileID:     id,
		RecordPosn: hint.RecordPosn,
		ValSize:    hint.Header.ValSize,
		Timestamp:  hint.Header.Timestamp,
	})
}
