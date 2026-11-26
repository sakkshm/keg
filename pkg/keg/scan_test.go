package keg

import (
	"errors"
	"testing"

	"github.com/sakkshm/keg/internal/codec"
	"github.com/sakkshm/keg/internal/storage"
)

func TestForEachRecord(t *testing.T) {
	dir := t.TempDir()
	seg, err := storage.OpenActiveSegment(dir, 1)
	if err != nil {
		t.Fatalf("OpenActiveSegment: %v", err)
	}
	defer seg.Close()

	put := codec.DataRecord{
		Header: codec.Header{Timestamp: 1},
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
		Header: codec.Header{Timestamp: 2},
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

	tornPos, err := seg.Write([]byte{0xde, 0xad})
	if err != nil {
		t.Fatalf("Write torn tail: %v", err)
	}

	type seenRecord struct {
		key  string
		pos  uint64
		size uint64
	}

	var got []seenRecord
	good, dirty, err := forEachRecord(seg, func(pos uint64, rec codec.DataRecord, size uint64) error {
		got = append(got, seenRecord{rec.Key, pos, size})
		return nil
	})
	if err != nil {
		t.Fatalf("forEachRecord: %v", err)
	}
	if !dirty {
		t.Fatal("dirty = false, want true")
	}
	if good != tornPos {
		t.Fatalf("good = %d, want %d", good, tornPos)
	}

	want := []seenRecord{
		{"a", putPos, uint64(len(putRaw))},
		{"b", delPos, uint64(len(delRaw))},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d records, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("record %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestForEachRecordCallbackError(t *testing.T) {
	dir := t.TempDir()
	seg, err := storage.OpenActiveSegment(dir, 1)
	if err != nil {
		t.Fatalf("OpenActiveSegment: %v", err)
	}
	defer seg.Close()

	rec := codec.DataRecord{
		Header: codec.Header{Timestamp: 1},
		Key:    "a",
		Value:  []byte("one"),
	}
	raw, err := rec.Encode()
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	pos, err := seg.Write(raw)
	if err != nil {
		t.Fatalf("Write: %v", err)
	}

	stop := errors.New("stop")
	good, dirty, err := forEachRecord(seg, func(gotPos uint64, gotRec codec.DataRecord, size uint64) error {
		if gotPos != pos || gotRec.Key != "a" || size != uint64(len(raw)) {
			t.Fatalf("callback got (%d, %q, %d), want (%d, %q, %d)", gotPos, gotRec.Key, size, pos, "a", len(raw))
		}
		return stop
	})
	if !errors.Is(err, stop) {
		t.Fatalf("err = %v, want stop", err)
	}
	if dirty {
		t.Fatal("dirty = true, want false")
	}
	if want := pos + uint64(len(raw)); good != want {
		t.Fatalf("good = %d, want %d", good, want)
	}
}
