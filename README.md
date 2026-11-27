# keg

> A lightweight, embedded log-structured key-value storage engine, inspired by Bitcask.

keg is based on a log-structured hash table to store key-value data on disk. It is a Go implementation of the
[Bitcask paper](https://riak.com/assets/bitcask-intro.pdf).

It opens numbered data files in append-only mode and writes records sequentially. It also keeps an in-memory hash table that maps each key to the record offset in the data file. This simple design keeps reads direct and writes sequential.


## Features

- Append-only, segmented data files; existing records are never rewritten in place
- In-memory `KeyDir` for direct key lookup, no per-read log scan
- CRC32 checksum on every data and hint record
- Hint files for faster `Open` recovery of sealed segments
- Torn or corrupt tails are truncated back to the last valid record on startup
- `Delete` via tombstones, with caller-controlled `Merge()` compaction
- Safe for concurrent use inside one process via `sync.RWMutex`
- One process per directory via an exclusive `flock` on `LOCK` file

## Architecture

keg uses append-only segments, an in-memory `KeyDir`, and hint files. Writes append to the active segment; reads use the offset stored in `KeyDir`. Segments are sealed at `MaxSegmentSize` and compacted by an explicit `Merge()`.

See [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) for the file layout, record formats, recovery, and merge flow.

## Installation


```sh
go get github.com/sakkshm/keg
```

You can also clone this repository and build the included demo:

```sh
make build
make run
```

## Usage

### Library

```go
import (
	"github.com/sakkshm/keg/pkg/keg"
)

opts := keg.DefaultOptions()
db, _ := keg.Open(opts)
defer db.Close()

// Set a key.
db.Put("hello", []byte("world"))

// Fetch the key.
v, _ := db.Get("hello")

// List live keys. Order is not guaranteed.
keys, _ := db.Keys()

// Delete a key.
db.Delete("hello")

// Force writes to disk.
db.Sync()

// Compact immutable segments.
db.Merge()
```


## API

The public package is `github.com/sakkshm/keg/pkg/keg`.

| Method | Description |
| --- | --- |
| `Open(*Options) (*Keg, error)` | Creates or opens the directory, takes the lock, and rebuilds `KeyDir` from hints or data files. |
| `Put(string, []byte) error` | Appends a record and points `KeyDir` at it. Keys are strings, values are byte slices. |
| `Get(string) ([]byte, error)` | Looks up the key in memory, then reads and CRC-checks the record. Missing keys return `ErrKeyNotFound`. |
| `Delete(string) error` | Appends a tombstone and removes the key from `KeyDir`. Deleting an absent key succeeds. |
| `Keys() ([]string, error)` | Returns an unordered snapshot of live keys. |
| `Sync() error` | fsyncs the active segment. |
| `Merge() error` | Compacts immutable segments. Holds the exclusive DB lock and is a no-op when there are none. |
| `Close() error` | Syncs and closes all segments, releases the lock, and marks the DB closed. Repeated calls are a no-op. |



| Option | Default | Meaning |
| --- | --- | --- |
| `Dir` | `data` | Directory that holds `LOCK`, `.data`, and `.hint` files. |
| `MaxSegmentSize` | `64 << 20` (64 MiB) | Size at which the active segment is sealed and a new one is opened. |
| `SyncOnPut` | `false` | fsync on every `Put` and `Delete`. When false, durability depends on `Sync()` or `Close()`. |


## Limitations

- Every key must fit in RAM. The recorded benchmark retained about 117 bytes of heap per short key with 1M keys.
- No range scans, sorted iteration, TTL/expiry, transactions, or secondary indexes. `Keys()` returns an unordered snapshot.
- One process per directory. The lock uses `syscall.Flock`, so this code targets Unix-like systems.
- Stale versions and tombstones keep occupying disk until `Merge()` runs.
- `Merge()` holds the exclusive DB lock; the recorded worst-case foreground wait was about 2 seconds.
- A corrupt record in the middle of a segment discards that record and everything after it.
- A single record larger than `MaxSegmentSize` still gets written; the segment can exceed the limit.
- The format has no version field or migration path.

## Development

No external dependencies are required.

```sh
make build   # go build -o bin/keg .
make test    # go test ./...
make test-v  # go test -v ./...
make fmt     # gofmt -s -w .
make fuzz    # fuzz the codec for 15s per target
```

## Benchmarks

Run with `make bench`.

Samples recorded on linux/amd64 with an AMD Ryzen 5 5600H, 10 iterations per benchmark.

| What it measures | Recorded result |
| --- | --- |
| Writes (fsync per write) | ~217 writes/s |
| Writes (batched fsync) | ~98,000 writes/s |
| Reading an existing key | ~4 microseconds (250k reads/s) |
| Listing 100,000 keys: `Keys()` | ~1.4 ms |
| Opening 1,000 keys: `Open()` | ~6.3 ms |
| `KeyDir` size for 1,000,000 keys | ~117 bytes/key |

Per-write fsync dominates writes. Reads are cheap. Hints speed up recovery. Compaction can stall foreground work while it holds the exclusive lock.

Full benchmark output, commands, definitions, and hardware notes are in [docs/BENCHMARKS.md](docs/BENCHMARKS.md).

## References

- [Bitcask paper](https://riak.com/assets/bitcask-intro.pdf)
- [Architecture](docs/ARCHITECTURE.md)
- [Benchmarks](docs/BENCHMARKS.md)
