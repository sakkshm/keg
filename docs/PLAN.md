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
|   |-- options.go
|   |-- errors.go
|   `-- keg_test.go
`-- internal/
    |-- codec/
    |   |-- record.go
    |   `-- record_test.go
    |-- index/
    |   `-- keydir.go
    `-- storage/
        |-- lock.go
        |-- segment.go
        `-- merge.go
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
    FileID    uint32
    ValSize   uint32
    RecordPos uint64 // Points to record start so Get() can verify full-record CRC32
    Timestamp uint64
}

type Keg struct {
    mu         sync.RWMutex
    dir        string
    lockFile   *os.File
    keyDir     map[string]KeyEntry
    active     *Segment
    immutable  map[uint32]*Segment
    nextFileID uint32
    opts       Options
    closed     bool
}
```

### Locking

* `Get` and `Fold` take `mu.RLock`. `Put`, `Delete`, `Sync`, `Merge`, and `Close` take `mu.Lock`.
* `Merge` is exclusive, so a caller never observes a half-updated `KeyDir`. This does not replace the rename-before-delete cutover order, which is for crash safety.
* `Segment` and `KeyDir` have no locks of their own; the DB mutex covers all access to them. Immutable segments stay read-only.
* `Fold` holds `RLock` for the whole callback. Callbacks must not call back into the DB, because the lock is not reentrant.
* `syscall.Flock` on `dir/LOCK` uses `LOCK_EX|LOCK_NB`; a second process gets `ErrLocked` instead of blocking. The fd is held for the DB lifetime and released in `Close`.
* All public methods check `closed` and return `ErrDBClosed` after `Close`.

## 4. Core Execution Flows

### A. Startup & Recovery (`Open`)

1. Acquire exclusive non-blocking `syscall.Flock` on `dir/LOCK`. Keep the fd open; return `ErrLocked` if another process holds it.
2. Delete stale `merge_*.data` and `merge_*.hint` files. List and sort all remaining `*.data` files numerically by `FileID`.
3. For each `FileID` from oldest to newest:
   * **Fast Path:** If `<FileID>.hint` exists, read it sequentially and verify hint CRC32. Upsert `KeyEntry` into `KeyDir`. Always fall back to the `.data` scan on a CRC mismatch or if `RecordPos+20+KeySize+ValSize` exceeds the `.data` file size.
   * **Slow Path:** Stream `.data` sequentially from offset `0`. Verify record CRC32. `io.EOF` at the tail is a clean end; a partial `io.ErrUnexpectedEOF` or a CRC mismatch truncates the file back to `lastGoodOffset` and stops scanning that file. If the file has a `.hint`, delete it, since it may point past the new EOF. A mismatch in the middle of a file also discards everything after it; that is accepted for an append-only log.
   * Upsert live keys into `KeyDir`, and `delete(KeyDir, key)` when encountering a tombstone (`ValSize == 0xFFFFFFFF`).
4. Open all older segments as read-only (`os.O_RDONLY`) in `immutable map[uint32]*Segment`.
5. Open the highest `FileID` (or `00000001.data` if empty) with `os.O_CREATE|os.O_RDWR|os.O_APPEND` as `active *Segment`. Set `active.offset` to the `lastGoodOffset` from step 3 (or the file size if no truncation occurred), so new writes are not appended after torn bytes.

### B. Write & Rotation (`Put` / `Delete`)

1. Serialize record (`ValSize = uint32(len(val))` for `Put`; `ValSize = math.MaxUint32` for `Delete`).
2. Check if `active.offset + uint64(len(encoded)) > opts.MaxSegmentSize`.
   * If exceeded: `active.Sync()`, reopen as read-only in `immutable[active.id]`, emit `<active.id>.hint`, and open `active.id + 1` as new `active`.
   * A single record larger than `MaxSegmentSize` rotates first and is then written anyway; the file may exceed the limit. This is a `shortcut:` in code, to be revisited only if very large values become common.
3. Write `encoded` to `active` at `recordPos := active.offset`. If `opts.SyncOnPut`, call `active.Sync()`.
4. Update `KeyDir`: set `KeyEntry` on `Put`, or `delete(KeyDir, key)` on `Delete`.

### C. Read (`Get`)

1. Under `RLock`, look up `entry, ok := keyDir[key]`. Return `ErrKeyNotFound` if missing.
2. Select target `*Segment` (`active` if `entry.FileID == active.id`, else `immutable[entry.FileID]`).
3. Read 20-byte header via `segment.ReadAt(hdrBuf, int64(entry.RecordPos))`.
4. Read `KeySize + ValSize` payload via `segment.ReadAt(payloadBuf, int64(entry.RecordPos+20))`.
5. Recompute CRC32 over header tail + payload; return `ErrCorruptRecord` on mismatch, else return `val`.

### D. Fold, Sync, Close

* `Fold(fn func(key string, value []byte) error) error`: under `RLock`, iterate live `KeyDir` entries, read each value using the same segment/CRC logic as `Get` without re-acquiring the lock, and stop on the first callback error.
* `Sync`: under `Lock`, fsync `active`.
* `Close`: under `Lock`, set `closed`, fsync and close all segments, release the `Flock`, and close the lock file. Repeated `Close` is a no-op.

### E. Compaction (`Merge`)

1. Under `Lock`, if `len(immutable) == 0`, return immediately (never compact the active segment).
2. Snapshot sorted list of immutable `FileID`s to merge (`mergeIDs`).
3. Create temporary merge segments (`merge_00000001.data` + `merge_00000001.hint`, rolling over at `MaxSegmentSize`) reusing IDs from `mergeIDs`. If output would need more files than `mergeIDs`, delete the temporary files and abort without touching the originals; for normal records output bytes are never greater than input bytes, so this should not happen.
4. Iterate through each segment in `mergeIDs` in ascending order:
   * For each valid, non-tombstone record: check `cur, exists := keyDir[key]`.
   * **Liveness Check:** Keep the record if and only if `exists && cur.FileID == seg.id && cur.RecordPos == recordPos`.
   * Write surviving record to the current merge `.data` file and its pointer to the merge `.hint` file.
5. `Sync()` all new merge `.data` and `.hint` files.
6. **Atomic Cutover:**
   * `os.Rename()` `merge_XXXXXXXX.{data,hint}` to the final `XXXXXXXX.{data,hint}` names. POSIX rename atomically replaces an existing file. Never remove an old file before its replacement has been renamed.
   * Update `KeyDir` entries to point to their new `(newFileID, newRecordPos)`.
   * Close and `os.Remove()` leftover old `.data` and `.hint` files for `mergeIDs` that produced no merge output (for example old `3.*`).
   * Register the new segments in `immutable`.
   * A crash after a partial rename leaves some old copies in place. They contain the same values and replay order (`1 < 2 < 3 < active`) keeps the newest copy, so recovery is correct.

## 5. Options and Errors

```go
type Options struct {
    MaxSegmentSize uint64 // default 64 << 20
    SyncOnPut      bool   // default false
}
```

Errors: `ErrKeyNotFound`, `ErrCorruptRecord`, `ErrDBClosed`, `ErrLocked`.

## 6. Build Sequence (5 Milestones)

1. **Milestone 1 (`record.go`, `record_test.go`, `errors.go`):** Wire encoding/decoding, CRC32 validation, and unit tests for binary round-trips and corruption detection.
2. **Milestone 2 (`lock.go`, `segment.go`, `keydir.go`):** Directory `Flock`, file segment abstraction (`Write`, `ReadAt`, `Truncate`), and `KeyDir` state tracking.
3. **Milestone 3 (`keg.go`, `options.go`):** `Open` recovery loop, `Put`, `Get`, `Delete`, `Fold`, `Sync`, `Close`, and the `RWMutex` / `closed` guards.
4. **Milestone 4 (`merge.go`):** Compaction algorithm, `.hint` file emission (also on rotation), and rename-first cutover.
5. **Milestone 5 (`keg_test.go`):** End-to-end tests covering segment rollover, compaction space reclamation, hint-file fast boot, simulated crash/torn-write recovery, a crash during merge cutover, and a small concurrent `Get`/`Put` test for the mutex.

## 7. Decision Record

Merge reuses old IDs (Option A): write compacted data into `merge_1.data`, `merge_2.data`, rename over `1.data`, `2.data`, and delete leftover `3.data`. This keeps compacted IDs strictly less than the active ID without rotating `active`. Option B (bump `nextFileID` and rotate `active`) was rejected because it forces an unnecessary rotation.
