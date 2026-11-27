# keg Storage Engine

## 1. Folder Layout

```text
keg/
|-- go.mod
|-- Makefile
|-- docs/PLAN.md
|-- main.go
|-- pkg/keg/
|   |-- keg.go
|   |-- hint.go
|   |-- merge.go
|   |-- options.go
|   |-- errors.go
|   |-- keg_test.go
|   |-- hint_test.go
|   |-- merge_test.go
|   |-- recover_test.go
|   `-- scan_test.go
`-- internal/
    |-- codec/
    |   |-- record.go
    |   `-- record_test.go
    |-- err/
    |   `-- errors.go
    |-- index/
    |   |-- keydir.go
    |   `-- keydir_test.go
    `-- storage/
        |-- lock.go
        |-- lock_test.go
        |-- segment.go
        |-- segment_test.go
        |-- hint.go
        `-- hint_test.go
```

## 2. On-Disk Storage Layout

All multi-byte integers are encoded in **Little-Endian**.

```text
data_dir/
|-- LOCK            # Exclusive OS flock file
|-- 00000001.data   # Immutable segment (compacted)
|-- 00000001.hint   # Hint file matching 00000001.data
|-- 00000002.data   # Immutable segment
`-- 00000003.data   # Current active append-only segment
```

Files matching `merge_*.data` / `merge_*.hint` belong to an in-progress or crashed merge. `Open` ignores them when scanning `*.data` and deletes any leftover copies before recovery.

### Data Record Format (`.data`)

Fixed 20-byte header followed by variable-length key and value:

```text
+-------------+----------------+--------------+---------------+---------+-----------+
| CRC32 (4B)  | Timestamp (8B) | KeySize (4B) | ValSize (4B)  | Key     | Value     |
+-------------+----------------+--------------+---------------+---------+-----------+
0             4                12             16              20        20+KSize
```

* **CRC32:** Computed over `[Timestamp | KeySize | ValSize | Key | Value]`.
* **Tombstone:** `ValSize == 0xFFFFFFFF` (`math.MaxUint32`) with a 0-byte `Value`.

### Hint Record Format (`.hint`)

Fixed 28-byte header followed by variable-length key (includes CRC32 for strict verification):

```text
+-------------+----------------+--------------+---------------+--------------+---------+
| CRC32 (4B)  | Timestamp (8B) | KeySize (4B) | ValSize (4B)  | RecordPos(8B)| Key     |
+-------------+----------------+--------------+---------------+--------------+---------+
0             4                12             16              20             28
```

* **CRC32:** Computed over `[Timestamp | KeySize | ValSize | RecordPos | Key]`.
* **RecordPos:** Byte offset of the *start of the record header* in the corresponding `.data` file.

## 3. In-Memory Index and Ownership

```go
type KeyEntry struct {
    FileID     uint32
    ValSize    uint32
    RecordPosn uint64 // Points to record start so Get() can verify full-record CRC32
    Timestamp  uint64
}

type Keg struct {
    mu        sync.RWMutex
    dir       string
    opts      Options
    lock      *storage.DirLock
    keyDir    *index.KeyDir
    active    *storage.Segment
    immutable map[uint32]*storage.Segment
    nextID    uint32
    closed    bool
}
```

### Locking

* `Get` and `Keys` take `mu.RLock`. `Put`, `Delete`, `Sync`, `Merge`, and `Close` take `mu.Lock`.
* `Merge` is exclusive, so a caller never observes a half-updated `KeyDir`. This does not replace the rename-before-delete cutover order, which is for crash safety.
* `Segment` and `KeyDir` have no locks of their own; the DB mutex covers all access to them. Immutable segments stay read-only.
* `Keys` returns a point-in-time snapshot. A later `Get` may return `ErrKeyNotFound` if a concurrent delete removed the key.
* `syscall.Flock` on `dir/LOCK` uses `LOCK_EX|LOCK_NB`; a second process gets `ErrLocked` instead of blocking. The fd is held for the DB lifetime and released in `Close`.
* All public methods check `closed` and return `ErrDBClosed` after `Close`.

## 4. Core Execution Flows

### A. Startup & Recovery (`Open`)

1. Acquire exclusive non-blocking `syscall.Flock` on `dir/LOCK`. Keep the fd open; return `ErrLocked` if another process holds it.
2. Delete stale `merge_*.data` and `merge_*.hint` files. List and sort all remaining `*.data` files numerically by `FileID`.
3. For each `FileID` from oldest to newest:
   * **Fast Path:** If `<FileID>.hint` exists, read all hint records and verify each CRC32. For each hint, `valueBytes` is `0` for tombstones (`ValSize == 0xFFFFFFFF`) and `ValSize` otherwise; require `RecordPosn + 20 + KeySize + valueBytes <= dataSize` and require the largest computed end to equal `dataSize` exactly. Any CRC mismatch, out-of-range hint, or data size mismatch falls back to a full `.data` scan.
   * **Slow Path:** Stream `.data` sequentially from offset `0`. Verify record CRC32. A short tail or a CRC mismatch truncates the file back to `lastGoodOffset`, then stops scanning that file. A mismatch in the middle of a file also discards everything after it; that is accepted for an append-only log. Delete any `.hint` whose validation failed, since it may point past the new EOF or into discarded bytes.
   * Upsert live keys into `KeyDir`, and `delete(KeyDir, key)` when encountering a tombstone (`ValSize == 0xFFFFFFFF`).
4. Open all older segments as read-only (`os.O_RDONLY`) in `immutable map[uint32]*Segment`.
5. Open the highest `FileID` (or `00000001.data` if empty) with `os.O_CREATE|os.O_RDWR|os.O_APPEND` as `active *Segment`. Set `active.offset` to the `lastGoodOffset` from step 3 (or the file size if no truncation occurred), so new writes are not appended after torn bytes.

### B. Write & Rotation (`Put` / `Delete`)

1. Serialize record (`ValSize = uint32(len(val))` for `Put`; `ValSize = math.MaxUint32` for `Delete`).
2. Check if `active.offset + uint64(len(encoded)) > opts.MaxSegmentSize`.
   * If exceeded: truncate any dirty tail, `active.Sync()`, emit `<active.id>.hint`, move the old handle into `immutable[active.id]`, and open `active.id + 1` as new `active`.
   * A single record larger than `MaxSegmentSize` rotates first and is then written anyway; the file may exceed the limit. This is a `shortcut:` in code, to be revisited only if very large values become common.
3. Write `encoded` to `active` at `recordPos := active.offset`. If `opts.SyncOnPut`, call `active.Sync()`.
4. Update `KeyDir`: set `KeyEntry` on `Put`, or `delete(KeyDir, key)` on `Delete`.

### C. Read (`Get`)

1. Under `RLock`, look up `entry, ok := keyDir[key]`. Return `ErrKeyNotFound` if missing.
2. Select target `*Segment` (`active` if `entry.FileID == active.id`, else `immutable[entry.FileID]`).
3. Read the full record once via `segment.ReadAt` at `entry.RecordPosn`; use `ValSize == 0xFFFFFFFF` to skip the value bytes for tombstones.
4. Decode and verify CRC32 over header tail + key + value; return `ErrCorruptRecord` on mismatch or key mismatch, else return `val`.

### D. Keys, Sync, Close

* `Keys() ([]string, error)`: under `RLock`, return a snapshot of live key names. Returns `ErrDBClosed` after `Close` or on a nil receiver.
* `Sync`: under `Lock`, fsync `active`.
* `Close`: under `Lock`, set `closed`, fsync and close all segments, release the `Flock`, and close the lock file. Repeated `Close` is a no-op.

### E. Compaction (`Merge`)

1. Under `Lock`, if `len(immutable) == 0`, return immediately (never compact the active segment).
2. Snapshot and sort the immutable `FileID`s oldest to newest. Reuse those IDs for output so merged IDs stay below the active ID.
3. Create temporary output files (`merge_XXXXXXXX.data` and `merge_XXXXXXXX.hint`, rolling over at `MaxSegmentSize`). If output would need more files than input IDs, delete the temporary files and return `ErrMergeTooLarge` without touching the originals.
4. Iterate through each segment in ascending ID order:
   * Skip tombstones. Older segments are gone, so there is no old value left to hide.
   * **Liveness Check:** Keep a non-tombstone record only if `KeyDir[key]` exists and both `FileID` and `RecordPosn` match this exact record. Checking the position is required because one segment can hold several versions of the same key.
   * Write each survivor to the current merge `.data` file and record its future `KeyDir` entry. Hints are generated by rescanning the finished segment, not written during the scan.
5. `Sync()` each merge `.data` file, write its `.hint`, and close it.
6. **Cutover:**
   * Rename `merge_XXXXXXXX.data` and `merge_XXXXXXXX.hint` to the final names. POSIX rename atomically replaces an existing file. Never remove an old file before its replacement has been renamed.
   * Update `KeyDir` entries to point at the new `(FileID, RecordPosn)`.
   * Close old immutable handles and remove original `.data`/`.hint` files for IDs that produced no output.
   * Reopen the merged files read-only and register them in `immutable`.
   * Temporary files are deleted on any failure before cutover. `Open` also deletes leftover `merge_*` files. A crash after a partial rename leaves some old copies in place; replay order (`1 < 2 < 3 < active`) keeps the newest copy, so recovery is correct.

## 5. Options and Errors

```go
type Options struct {
    MaxSegmentSize uint64 // default 64 << 20
    SyncOnPut      bool   // default false
    Dir            string // default "data"
}
```

Errors: `ErrKeyNotFound`, `ErrCorruptRecord`, `ErrChecksumMismatch`, `ErrRecordTooSmall`, `ErrRecordTooLarge`, `ErrDBClosed`, `ErrLocked`, `ErrMergeTooLarge`, plus storage errors such as `ErrImmutableSegment`, `ErrSegmentClosed`, and `ErrSegmentNotFound`.

## 6. Build Sequence (6 Milestones)

1. **Milestone 1 (`record.go`, `record_test.go`, `errors.go`):** Wire encoding/decoding, CRC32 validation, and unit tests for binary round-trips and corruption detection.
2. **Milestone 2 (`lock.go`, `segment.go`, `keydir.go`):** Directory `Flock`, file segment abstraction (`Write`, `ReadAt`, `Truncate`), and `KeyDir` state tracking.
3. **Milestone 3 (`keg.go`, `options.go`):** `Open` recovery loop, `Put`, `Get`, `Delete`, `Keys`, `Sync`, `Close`, and the `RWMutex` / `closed` guards.
4. **Milestone 4 (`hint.go`, `merge.go`):** Hint records and fast-path recovery with data-scan fallback, hint emission on rotation, read-only immutable segments, compaction algorithm, and rename-first cutover. Tests cover hints, recovery, scanning, merge, and cleanup of leftover `merge_*` files.
5. **Milestone 5 (`keg_test.go`):** Further end-to-end coverage such as a crash during merge cutover and a small concurrent `Get`/`Put` test for the mutex.
6. **Milestone 6 (M6, benchmarking and comparison):** Build the benchmark suite in `pkg/keg/bench_test.go`, record results in `docs/BENCHMARKS.md`, and keep only headline metrics in `README.md`. Learnings from comparing against BarrelDB and other Go KV engines:
   * Compare like with like. BarrelDB's `DisableSync` benchmark uses one key and a 4KB value. keg's ~98k writes/s number is unique 16B keys; the matching keg case is `SameKey/4KB` at about 95k writes/s.
   * Reuse encode buffers. BarrelDB takes buffers from a `sync.Pool`; keg allocates a fresh buffer and record bytes in `codec.DataRecord.Encode`.
   * CRC scope is a tradeoff. BarrelDB checksums only the value and does not verify it on read. keg checksums the full record and verifies it on every `Get`, which costs latency but catches corruption.
   * The read path dominates read latency. BarrelDB reads the record once and slices the value. keg reads a header, reads the full record, decodes it, verifies CRC32, and copies the value. That explains about 4 us per keg read vs about 1.3 us per BarrelDB read.
   * Per-write fsync dominates writes. keg is about 217 writes/s with `SyncOnPut=true`; BarrelDB is about 181 writes/s. Optimize the sync-off and batched-sync paths first.
   * Benchmark samples need context. Use `-count=3` or `-count=5` for decisions, record hardware and filesystem, and quote `BENCH_FILTER` when it contains `|`.
   * Sources checked: [BarrelDB benchmark](https://raw.githubusercontent.com/mr-karan/barreldb/master/benchmark_test.go), [BarrelDB ops](https://raw.githubusercontent.com/mr-karan/barreldb/master/ops.go), [BarrelDB datafile](https://raw.githubusercontent.com/mr-karan/barreldb/master/internal/datafile/datafile.go).

## 7. Decision Record

Merge reuses old IDs (Option A): write compacted data into `merge_1.data`, `merge_2.data`, rename over `1.data`, `2.data`, and delete leftover `3.data`. This keeps compacted IDs strictly less than the active ID without rotating `active`. Option B (bump `nextFileID` and rotate `active`) was rejected because it forces an unnecessary rotation.
