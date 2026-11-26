package codec_test

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/sakkshm/keg/internal/codec"
	errors "github.com/sakkshm/keg/internal/err"
)

func TestHeaderSize(t *testing.T) {
	// Checksum(4) + Timestamp(8) + KeySize(4) + ValSize(4)
	if codec.HeaderSize != 20 {
		t.Fatalf("HeaderSize = %d, want 20", codec.HeaderSize)
	}
}

func TestDataRecordRoundTrip(t *testing.T) {
	cases := []struct {
		name  string
		key   string
		value []byte
	}{
		{"basic", "foo", []byte("bar")},
		{"empty value", "foo", nil},
		{"empty key and value", "", nil},
		{"binary value", "k", []byte{0x00, 0xff, 0x01, 0x02}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := &codec.DataRecord{}
			in.Header.Timestamp = 123456789
			in.Key = tc.key
			in.Value = tc.value

			raw, err := in.Encode()
			if err != nil {
				t.Fatalf("Encode: %v", err)
			}
			if len(raw) != codec.HeaderSize+len(tc.key)+len(tc.value) {
				t.Fatalf("encoded len = %d, want %d", len(raw), codec.HeaderSize+len(tc.key)+len(tc.value))
			}

			var out codec.DataRecord
			n, err := out.Decode(raw)
			if err != nil {
				t.Fatalf("Decode: %v", err)
			}
			if n != len(raw) {
				t.Fatalf("decoded size = %d, want %d", n, len(raw))
			}
			if out.Key != tc.key || !bytes.Equal(out.Value, tc.value) {
				t.Fatalf("got (%q,%q), want (%q,%q)", out.Key, out.Value, tc.key, tc.value)
			}
			if out.Header.Timestamp != 123456789 {
				t.Fatalf("timestamp = %d, want 123456789", out.Header.Timestamp)
			}
			if out.Header.KeySize != uint32(len(tc.key)) || out.Header.ValSize != uint32(len(tc.value)) {
				t.Fatalf("sizes = (%d,%d), want (%d,%d)", out.Header.KeySize, out.Header.ValSize, len(tc.key), len(tc.value))
			}
		})
	}
}

func TestDataRecordDecodeTrailingBytes(t *testing.T) {
	in := &codec.DataRecord{Key: "a", Value: []byte("bc")}
	in.Header.Timestamp = 7
	raw, err := in.Encode()
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}

	padded := append(append([]byte(nil), raw...), 0xAA, 0xBB)
	var out codec.DataRecord
	n, err := out.Decode(padded)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if n != len(raw) {
		t.Fatalf("decoded size = %d, want %d", n, len(raw))
	}
	if out.Key != "a" || !bytes.Equal(out.Value, []byte("bc")) {
		t.Fatalf("got (%q,%q)", out.Key, out.Value)
	}
}

func TestDataRecordDecodeErrors(t *testing.T) {
	in := &codec.DataRecord{Key: "foo", Value: []byte("bar")}
	in.Header.Timestamp = 1
	raw, err := in.Encode()
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}

	t.Run("shorter than header", func(t *testing.T) {
		var out codec.DataRecord
		if _, err := out.Decode(raw[:codec.HeaderSize-1]); !isErr(err, errors.ErrRecordTooSmall) {
			t.Fatalf("got %v, want ErrRecordTooSmall", err)
		}
	})

	t.Run("truncated key", func(t *testing.T) {
		var out codec.DataRecord
		if _, err := out.Decode(raw[:len(raw)-1]); !isErr(err, errors.ErrRecordTooSmall) {
			t.Fatalf("got %v, want ErrRecordTooSmall", err)
		}
	})

	t.Run("corrupt key byte", func(t *testing.T) {
		bad := bytes.Clone(raw)
		bad[codec.HeaderSize] ^= 0xff
		var out codec.DataRecord
		if _, err := out.Decode(bad); !isErr(err, errors.ErrChecksumMismatch) {
			t.Fatalf("got %v, want ErrChecksumMismatch", err)
		}
	})

	t.Run("corrupt value byte", func(t *testing.T) {
		bad := bytes.Clone(raw)
		bad[len(bad)-1] ^= 0xff
		var out codec.DataRecord
		if _, err := out.Decode(bad); !isErr(err, errors.ErrChecksumMismatch) {
			t.Fatalf("got %v, want ErrChecksumMismatch", err)
		}
	})
}

func TestDataRecordTombstone(t *testing.T) {
	in := &codec.DataRecord{Key: "dead"}
	in.Header.Timestamp = 99
	in.MarkTombstone()
	if !in.IsTombstone() {
		t.Fatal("IsTombstone = false after MarkTombstone")
	}

	raw, err := in.Encode()
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if len(raw) != codec.HeaderSize+len("dead") {
		t.Fatalf("encoded len = %d, want %d", len(raw), codec.HeaderSize+len("dead"))
	}

	var out codec.DataRecord
	n, err := out.Decode(raw)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if n != len(raw) {
		t.Fatalf("decoded size = %d, want %d", n, len(raw))
	}
	if !out.IsTombstone() || out.Key != "dead" || len(out.Value) != 0 {
		t.Fatalf("got (%q,%q,tomb=%v), want dead tombstone", out.Key, out.Value, out.IsTombstone())
	}

	t.Run("nonempty value rejected", func(t *testing.T) {
		bad := &codec.DataRecord{Key: "k", Value: []byte("v")}
		bad.Header.ValSize = codec.TombstoneValSize
		if _, err := bad.Encode(); !isErr(err, errors.ErrCorruptRecord) {
			t.Fatalf("got %v, want ErrCorruptRecord", err)
		}
	})
}

func TestHintRecordRoundTrip(t *testing.T) {
	in := &codec.HintRecord{RecordPosn: 987654321, Key: "mykey"}
	in.Header.Timestamp = 42
	in.Header.ValSize = 99

	raw, err := in.Encode()
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	wantLen := codec.HeaderSize + codec.RecordPosnSize + len("mykey")
	if len(raw) != wantLen {
		t.Fatalf("encoded len = %d, want %d", len(raw), wantLen)
	}

	var out codec.HintRecord
	n, err := out.Decode(raw)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if n != len(raw) {
		t.Fatalf("decoded size = %d, want %d", n, len(raw))
	}
	if out.Key != "mykey" || out.RecordPosn != 987654321 {
		t.Fatalf("got (%q,%d)", out.Key, out.RecordPosn)
	}
	if out.Header.Timestamp != 42 {
		t.Fatalf("timestamp = %d, want 42", out.Header.Timestamp)
	}
	if out.Header.ValSize != 99 {
		t.Fatalf("header.valsize = %d, want 99", out.Header.ValSize)
	}

	// Posn must be little-endian right after the header.
	if got := binary.LittleEndian.Uint64(raw[codec.HeaderSize : codec.HeaderSize+8]); got != 987654321 {
		t.Fatalf("posn bytes = %d, want 987654321", got)
	}
}

func TestHintRecordTombstoneRoundTrip(t *testing.T) {
	in := &codec.HintRecord{RecordPosn: 123, Key: "gone"}
	in.Header.Timestamp = 7
	in.MarkTombstone()

	raw, err := in.Encode()
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}

	var out codec.HintRecord
	n, err := out.Decode(raw)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if n != len(raw) {
		t.Fatalf("decoded size = %d, want %d", n, len(raw))
	}
	if out.Key != "gone" || out.RecordPosn != 123 {
		t.Fatalf("got (%q,%d)", out.Key, out.RecordPosn)
	}
	if out.Header.Timestamp != 7 {
		t.Fatalf("timestamp = %d, want 7", out.Header.Timestamp)
	}
	if !out.IsTombstone() {
		t.Fatalf("decoded hint is not a tombstone: valsize = %d", out.Header.ValSize)
	}
}

func TestHintRecordDecodeErrors(t *testing.T) {
	in := &codec.HintRecord{RecordPosn: 5, Key: "k"}
	in.Header.ValSize = 99
	raw, err := in.Encode()
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}

	t.Run("shorter than header+posn", func(t *testing.T) {
		var out codec.HintRecord
		if _, err := out.Decode(raw[:codec.HeaderSize+8-1]); !isErr(err, errors.ErrRecordTooSmall) {
			t.Fatalf("got %v, want ErrRecordTooSmall", err)
		}
	})

	t.Run("truncated key", func(t *testing.T) {
		var out codec.HintRecord
		if _, err := out.Decode(raw[:len(raw)-1]); !isErr(err, errors.ErrRecordTooSmall) {
			t.Fatalf("got %v, want ErrRecordTooSmall", err)
		}
	})

	t.Run("tampered valsize byte", func(t *testing.T) {
		bad := bytes.Clone(raw)
		binary.LittleEndian.PutUint32(bad[16:20], 100)
		var out codec.HintRecord
		if _, err := out.Decode(bad); !isErr(err, errors.ErrChecksumMismatch) {
			t.Fatalf("got %v, want ErrChecksumMismatch", err)
		}
	})

	t.Run("corrupt posn byte", func(t *testing.T) {
		bad := bytes.Clone(raw)
		bad[codec.HeaderSize] ^= 0xff
		var out codec.HintRecord
		if _, err := out.Decode(bad); !isErr(err, errors.ErrChecksumMismatch) {
			t.Fatalf("got %v, want ErrChecksumMismatch", err)
		}
	})
}

func FuzzDataRecord(f *testing.F) {
	f.Add("foo", []byte("bar"), uint64(1))
	f.Add("", []byte(nil), uint64(0))
	f.Add("k", []byte{0x00, 0xff}, uint64(42))

	f.Fuzz(func(t *testing.T, key string, value []byte, ts uint64) {
		if len(key) > 1<<10 || len(value) > 1<<10 {
			t.Skip()
		}
		in := &codec.DataRecord{Key: key, Value: value}
		in.Header.Timestamp = ts

		raw, err := in.Encode()
		if err != nil {
			t.Fatalf("Encode: %v", err)
		}
		if len(raw) != codec.HeaderSize+len(key)+len(value) {
			t.Fatalf("len = %d, want %d", len(raw), codec.HeaderSize+len(key)+len(value))
		}

		var out codec.DataRecord
		n, err := out.Decode(raw)
		if err != nil {
			t.Fatalf("Decode: %v", err)
		}
		if n != len(raw) || out.Key != key || !bytes.Equal(out.Value, value) {
			t.Fatalf("round-trip failed for %q", key)
		}
		if out.Header.Timestamp != ts {
			t.Fatalf("timestamp = %d, want %d", out.Header.Timestamp, ts)
		}
	})
}

func FuzzHintRecord(f *testing.F) {
	f.Add("mykey", uint64(987654321), uint64(42))
	f.Add("", uint64(0), uint64(0))

	f.Fuzz(func(t *testing.T, key string, posn uint64, ts uint64) {
		if len(key) > 1<<10 {
			t.Skip()
		}
		in := &codec.HintRecord{RecordPosn: posn, Key: key}
		in.Header.Timestamp = ts

		raw, err := in.Encode()
		if err != nil {
			t.Fatalf("Encode: %v", err)
		}
		if len(raw) != codec.HeaderSize+codec.RecordPosnSize+len(key) {
			t.Fatalf("len = %d, want %d", len(raw), codec.HeaderSize+codec.RecordPosnSize+len(key))
		}

		var out codec.HintRecord
		n, err := out.Decode(raw)
		if err != nil {
			t.Fatalf("Decode: %v", err)
		}
		if n != len(raw) || out.Key != key || out.RecordPosn != posn {
			t.Fatalf("round-trip failed for %q", key)
		}
		if out.Header.Timestamp != ts || out.Header.ValSize != 0 {
			t.Fatalf("header = (%d,%d), want (%d,0)", out.Header.Timestamp, out.Header.ValSize, ts)
		}
	})
}

func BenchmarkDataRecordEncode(b *testing.B) {
	in := &codec.DataRecord{Key: "benchmark-key", Value: bytes.Repeat([]byte("v"), 1024)}
	in.Header.Timestamp = 1
	b.SetBytes(int64(codec.HeaderSize + len(in.Key) + len(in.Value)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := in.Encode(); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkDataRecordDecode(b *testing.B) {
	in := &codec.DataRecord{Key: "benchmark-key", Value: bytes.Repeat([]byte("v"), 1024)}
	in.Header.Timestamp = 1
	raw, err := in.Encode()
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(raw)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var out codec.DataRecord
		if _, err := out.Decode(raw); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkHintRecordEncode(b *testing.B) {
	in := &codec.HintRecord{RecordPosn: 12345, Key: "benchmark-key"}
	in.Header.Timestamp = 1
	b.SetBytes(int64(codec.HeaderSize + codec.RecordPosnSize + len(in.Key)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := in.Encode(); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkHintRecordDecode(b *testing.B) {
	in := &codec.HintRecord{RecordPosn: 12345, Key: "benchmark-key"}
	in.Header.Timestamp = 1
	raw, err := in.Encode()
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(raw)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var out codec.HintRecord
		if _, err := out.Decode(raw); err != nil {
			b.Fatal(err)
		}
	}
}

func isErr(err, target error) bool {
	if err == nil {
		return false
	}
	if err == target {
		return true
	}
	// errors pkg wraps std errors; fall back to message match.
	return err.Error() == target.Error()
}

// shortcut: no ErrRecordTooLarge test, would need a >4GB key/value allocation; upgrade to a size-check refactor if Encode ever streams.
