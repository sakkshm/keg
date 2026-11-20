package codec

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"math"

	errors "github.com/sakkshm/keg/internal/err"
)

type Header struct {
	Checksum  uint32
	Timestamp uint64
	KeySize   uint32
	ValSize   uint32
}

var (
	HeaderSize              = binary.Size(Header{})
	ChecksumSize            = binary.Size(Header{}.Checksum)
	RecordPosnSize          = binary.Size(HintRecord{}.RecordPosn)
	TombstoneValSize uint32 = math.MaxUint32
)

type DataRecord struct {
	Header Header
	Key    string
	Value  []byte
}

type HintRecord struct {
	Header     Header
	RecordPosn uint64
	Key        string
}

func (h *Header) encode(buf *bytes.Buffer) error {
	return binary.Write(buf, binary.LittleEndian, h)
}

func (h *Header) decode(rec []byte) error {
	return binary.Read(bytes.NewReader(rec), binary.LittleEndian, h)
}

func (dr *DataRecord) Encode() ([]byte, error) {
	if len(dr.Key) > math.MaxUint32 || len(dr.Value) > math.MaxUint32 {
		return nil, errors.ErrRecordTooLarge
	}

	hdr := dr.Header
	hdr.KeySize = uint32(len(dr.Key))
	if dr.IsTombstone() {
		if len(dr.Value) != 0 {
			return nil, errors.ErrCorruptRecord
		}
		hdr.ValSize = TombstoneValSize
	} else {
		hdr.ValSize = uint32(len(dr.Value))
	}

	var buf bytes.Buffer
	buf.Grow(HeaderSize + len(dr.Key) + len(dr.Value))

	if err := hdr.encode(&buf); err != nil {
		return nil, err
	}

	buf.WriteString(dr.Key)
	buf.Write(dr.Value)

	raw := buf.Bytes()

	checksum := crc32.ChecksumIEEE(raw[ChecksumSize:])
	binary.LittleEndian.PutUint32(raw[0:ChecksumSize], checksum)

	return raw, nil
}

func (dr *DataRecord) MarkTombstone() {
	dr.Header.ValSize = TombstoneValSize
	dr.Value = nil
}

func (dr *DataRecord) IsTombstone() bool {
	return dr.Header.ValSize == TombstoneValSize
}

func (dr *DataRecord) Decode(rec []byte) (int, error) {
	if len(rec) < HeaderSize {
		return 0, errors.ErrRecordTooSmall
	}

	if err := dr.Header.decode(rec[:HeaderSize]); err != nil {
		return 0, errors.ErrCorruptRecord
	}

	var totalSize uint64
	if dr.Header.ValSize == TombstoneValSize {
		totalSize = uint64(HeaderSize) + uint64(dr.Header.KeySize)
	} else {
		totalSize = uint64(HeaderSize) + uint64(dr.Header.KeySize) + uint64(dr.Header.ValSize)
	}

	if uint64(len(rec)) < totalSize {
		return 0, errors.ErrRecordTooSmall
	}

	expectedChecksum := binary.LittleEndian.Uint32(rec[0:ChecksumSize])
	payloadChecksum := crc32.ChecksumIEEE(rec[ChecksumSize:totalSize])

	if expectedChecksum != payloadChecksum {
		return 0, errors.ErrChecksumMismatch
	}

	keyStart := uint64(HeaderSize)
	valStart := keyStart + uint64(dr.Header.KeySize)

	dr.Key = string(rec[keyStart:valStart])
	dr.Value = append([]byte(nil), rec[valStart:totalSize]...)

	return int(totalSize), nil
}

func (hr *HintRecord) Encode() ([]byte, error) {
	if len(hr.Key) > math.MaxUint32 {
		return nil, errors.ErrRecordTooLarge
	}

	hdr := hr.Header
	hdr.KeySize = uint32(len(hr.Key))
	hdr.ValSize = 0 // ValSize for HintRecord is always 0

	var buf bytes.Buffer
	buf.Grow(HeaderSize + RecordPosnSize + len(hr.Key))

	if err := hdr.encode(&buf); err != nil {
		return nil, err
	}

	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], hr.RecordPosn)
	buf.Write(b[:])
	buf.WriteString(hr.Key)

	raw := buf.Bytes()

	checksum := crc32.ChecksumIEEE(raw[ChecksumSize:])
	binary.LittleEndian.PutUint32(raw[0:ChecksumSize], checksum)

	return raw, nil
}

func (hr *HintRecord) Decode(rec []byte) (int, error) {
	minSize := uint64(HeaderSize + RecordPosnSize)
	if uint64(len(rec)) < minSize {
		return 0, errors.ErrRecordTooSmall
	}

	if err := hr.Header.decode(rec[:HeaderSize]); err != nil {
		return 0, errors.ErrCorruptRecord
	}

	if hr.Header.ValSize != 0 {
		return 0, errors.ErrCorruptRecord
	}

	totalSize := minSize + uint64(hr.Header.KeySize)
	if uint64(len(rec)) < totalSize {
		return 0, errors.ErrRecordTooSmall
	}

	expectedChecksum := binary.LittleEndian.Uint32(rec[0:ChecksumSize])
	payloadChecksum := crc32.ChecksumIEEE(rec[ChecksumSize:totalSize])

	if expectedChecksum != payloadChecksum {
		return 0, errors.ErrChecksumMismatch
	}

	posnStart := uint64(HeaderSize)
	keyStart := posnStart + uint64(RecordPosnSize)

	hr.RecordPosn = binary.LittleEndian.Uint64(rec[posnStart:keyStart])
	hr.Key = string(rec[keyStart:totalSize])

	return int(totalSize), nil
}
