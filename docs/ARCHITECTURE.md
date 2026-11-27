# Architecture

This document describes the on-disk format and the runtime flows implemented in `pkg/keg`. For setup and API usage, see [README.md](../README.md). For benchmark commands and results, see [BENCHMARKS.md](BENCHMARKS.md).

## On-disk layout

```text
data/
|-- LOCK             exclusive flock, one process per directory
|-- 00000001.data    sealed segment, read-only while the DB is open
|-- 00000001.hint    hint file for segment 1
|-- 00000002.data    sealed segment
`-- 00000003.data    active segment, appended to by Put and Delete
```

Segment names are zero-padded 8-digit decimal file IDs. The highest ID is the active segment; older IDs are immutable. During `Merge`, temporary `merge_XXXXXXXX.data` and `merge_XXXXXXXX.hint` files are written first, then renamed into place. `Open` deletes leftover `merge_*` files from a crashed merge and ignores them when scanning.

All multi-byte integers are little-endian.

## Data record format

Fixed 20-byte header, followed by the key and value:

```text
+----------+-----------+----------+----------+-------+--------+
| CRC32    | Timestamp | KeySize  | ValSize  | Key   | Value  |
| 4 bytes  | 8 bytes   | 4 bytes  | 4 bytes  | K     | V      |
+----------+-----------+----------+----------+-------+--------+
```

- CRC32 covers everything after the checksum field: timestamp, sizes, key, and value.
- `Timestamp` is `time.Now().UnixNano()` at write time.
- A tombstone uses `ValSize == 0xFFFFFFFF` and stores no value bytes.

## Hint record format

Fixed 28-byte header, followed by the key:

```text
+----------+-----------+----------+----------+------------+-------+
| CRC32    | Timestamp | KeySize  | ValSize  | RecordPosn | Key   |
| 4 bytes  | 8 bytes   | 4 bytes  | 4 bytes  | 8 bytes    | K     |
+----------+-----------+----------+----------+------------+-------+
```

- `RecordPosn` is the byte offset of the record header in the matching `.data` file.
- CRC32 covers the header tail, record position, and key.
- Hint files are written when a segment rotates and for each output file produced by `Merge`. The active segment has no hint file until it is sealed.

## Write and read path

1. `Put` encodes a record, rotates the segment if needed, appends at the current offset, then updates `KeyDir` with the file ID, offset, value size, and timestamp. `Delete` does the same with a tombstone.
2. On rotation, `keg` syncs the active segment, writes its hint file, moves it into the immutable set, and opens the next file ID.
3. `Get` looks up the key in `KeyDir`, chooses the active or immutable segment, then reads and decodes the record at the stored offset. A missing key never touches disk.
4. `SyncOnPut=true` fsyncs each write. Otherwise `Sync()` and `Close()` are the durability points.

## Recovery

`Open` takes the directory lock, removes stale merge files, and processes `.data` files in ascending file ID order:

- If a valid `.hint` file exists, its records rebuild `KeyDir` without scanning key/value bytes. Hints are checked against the data file size; invalid hints are deleted.
- Otherwise the `.data` file is scanned from offset 0. Every record is CRC-checked. A short tail or checksum mismatch truncates the file back to the last good offset. Tombstones remove the key from `KeyDir`.
- The highest ID becomes the active segment; older segments are reopened read-only. If there are no data files, `00000001.data` is created.

The merge cutover renames merged files into place before deleting originals. Stale `merge_*` files from an interrupted merge are removed at the next `Open`.

## Compaction

`Merge()` is manual and exclusive. It compacts immutable segments only:

1. Reuse the immutable file IDs as output IDs, rolling over at `MaxSegmentSize`.
2. Skip tombstones and any record that `KeyDir` does not point to at that exact file ID and offset.
3. Write survivors to `merge_*.data`, sync each file, and write matching `merge_*.hint` files.
4. Rename data and hint files into place before deleting any original.
5. Update `KeyDir`, close old handles, remove unused originals, and reopen merged files as immutable segments.

If compaction would need more output files than input IDs, `Merge()` removes its temporary files and returns `ErrMergeTooLarge`.
