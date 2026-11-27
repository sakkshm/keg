# Benchmarks

This repo has one benchmark target in the Makefile. It is adjustable with Make variables so the same target can run a quick smoke test, a focused comparison, or the full suite.

## Running

Default smoke-ish run:

```sh
make bench
```

That runs:

```sh
go test ./... -run '^$' -bench '.' -benchmem -benchtime=10x -count=1
```

Variables:

| Variable | Default | Meaning |
|---|---|---|
| `BENCH_PKG` | `./...` | Package pattern to benchmark |
| `BENCH_FILTER` | `.` | Go `-bench` regex |
| `BENCHTIME` | `10x` | Fixed iterations or duration passed to `-benchtime` |
| `BENCH_COUNT` | `1` | Number of repetitions passed to `-count` |

Useful examples:

```sh
# Fast smoke test.
make bench BENCHTIME=1x

# Baseline engine numbers. Use more than one count and compare medians.
make bench BENCH_PKG=./pkg/keg BENCH_FILTER='BenchmarkPut|BenchmarkGet|BenchmarkKeys' BENCHTIME=100x BENCH_COUNT=5

# Heap growth for 1M keys. Keep this at 1x.
make bench BENCH_PKG=./pkg/keg BENCH_FILTER=BenchmarkKeyDirMemory BENCHTIME=1x

# Recovery and compaction. These are heavier, so count=3 is usually enough.
make bench BENCH_PKG=./pkg/keg BENCH_FILTER='BenchmarkOpen|BenchmarkMerge|BenchmarkCompactionLatencySpike' BENCHTIME=10x BENCH_COUNT=3

# Codec microbenchmarks.
make bench BENCH_PKG=./internal/codec BENCH_FILTER=BenchmarkDataRecord BENCHTIME=100x BENCH_COUNT=5
```

Quote `BENCH_FILTER` when it contains `|`.

## What each benchmark teaches

| Benchmark | Question | Custom metrics |
|---|---|---|
| `BenchmarkPut` | What does a write cost with sync on or off, same key or unique keys, 16B or 4KB values? | `ops/s` |
| `BenchmarkPutBatchedSync` | How much does batching `Sync()` save, and how large are periodic spikes? | `ops/s`, `p50-us/op`, `p95-us/op`, `p99-us/op`, `max-us/op` |
| `BenchmarkGet` | What is the cost of a hit in the active segment, a hit in an immutable segment, and a missing key? | `ops/s` |
| `BenchmarkKeys` | How does the `Keys()` snapshot scale from 1k to 100k live keys? | `ops/s` |
| `BenchmarkOpen` | How much does startup improve when valid hints exist instead of scanning `.data` files? | `ms/op`, `keys/s`, `p50-us/op`, `p95-us/op`, `p99-us/op`, `max-us/op` |
| `BenchmarkKeyDirMemory` | How much heap is retained per key with 1M keys? | `heap-bytes/key`, `total-bytes/key` |
| `BenchmarkMerge` | How does compaction cost change with 0%, 50%, 90%, and 99% garbage? | `ms/op`, `p50-us/op`, `p95-us/op`, `p99-us/op`, `max-us/op` |
| `BenchmarkCompactionLatencySpike` | What happens to foreground Put/Get latency while `Merge()` holds the DB lock? | `p50-us/op`, `p95-us/op`, `p99-us/op`, `max-us/op`, `stalled-percent`, `merge-ms` |
| `BenchmarkDataRecord*`, `BenchmarkHintRecord*` | What is the codec-level encode and decode cost? | none beyond Go defaults |

`BenchmarkKeyDirMemory` uses a fixed 1M keys. Do not run it with large `BENCHTIME`, or it will insert 1M keys per iteration.

`BenchmarkCompactionLatencySpike` runs 1000 foreground operations per iteration. Its Go-reported `ns/op` is for that whole batch. Use the reported percentile metrics for per-operation latency.

## Metrics

Go reports these automatically:

| Metric | Meaning |
|---|---|
| `ns/op` | Average nanoseconds per benchmark iteration |
| `MB/s` | Throughput from `b.SetBytes` |
| `B/op` | Bytes allocated per iteration with `-benchmem` |
| `allocs/op` | Allocations per iteration with `-benchmem` |

The engine benchmarks also report:

| Metric | Meaning |
|---|---|
| `ops/s` | Operations per second computed from benchmark wall time and `b.N` |
| `p50-us/op` | Median operation latency in microseconds |
| `p95-us/op` | 95th percentile operation latency in microseconds |
| `p99-us/op` | 99th percentile operation latency in microseconds |
| `max-us/op` | Slowest observed operation in microseconds |
| `ms/op` | Milliseconds per `Open` or `Merge` iteration |
| `keys/s` | Keys recovered per second during `Open` |
| `heap-bytes/key` | Heap allocated delta per key after GC with 1M keys loaded |
| `total-bytes/key` | Total allocation delta per key with 1M keys loaded |
| `stalled-percent` | Percent of foreground operations slower than 1 ms during compaction |
| `merge-ms` | Duration of one `Merge()` in the `DuringMerge` case |

`b.SetBytes` means:

| Benchmark | Byte count |
|---|---|
| Put and batched sync | Encoded record size: 20 byte header plus key plus value |
| Get | Value size |
| Merge | Pre-merge `.data` bytes |

## Hardware and environment context

Always record this with results. fsync, p99, and compaction numbers are not portable across machines.

```sh
go version
go env GOOS GOARCH GOAMD64
nproc
lscpu | head -25
free -h
df -hT .
printf 'TMPDIR=%s\n' "${TMPDIR:-/tmp}"
uname -a
```

Also record:

- CPU model and core count
- Memory size
- Filesystem type for the benchmark temp directory
- Whether storage is SSD, HDD, network storage, or tmpfs
- Laptop power state and CPU governor if applicable
- Other load on the machine
- Exact `make bench` command used
- `BENCHTIME` and `BENCH_COUNT`
- Go version

Do not commit raw benchmark output unless asked. Keep results next to the command and hardware notes so comparisons mean something.

## Recorded run

The results below were captured from one run on one machine. Treat them as relative signals, not portable constants.

Command used:

```sh
make bench
```

Expanded benchmark line captured:

```sh
go test ./... -run '^$' -bench . -benchmem -benchtime=10x
```

The improved Makefile now adds `-count=1`; this captured run did not include it.

Captured context:

| Item | Value |
|---|---|
| OS and arch | `linux/amd64` |
| CPU | AMD Ryzen 5 5600H with Radeon Graphics |
| Go CPU count | 12, shown by the `-12` benchmark suffix |
| Benchmark iterations | 10 per benchmark |
| Go version | not captured in the pasted output |
| Filesystem | not captured in the pasted output |
| `pkg/keg` wall time | 314.093s |

### Codec results

| Benchmark | ns/op | MB/s | Simple read |
|---|---:|---:|---|
| `DataRecordEncode` | 3048 | 346.74 | about 0.003 ms to encode a 1 KB record |
| `DataRecordDecode` | 1469 | 719.73 | about 0.0015 ms to decode a 1 KB record |
| `HintRecordEncode` | 610.1 | 67.20 | about 0.0006 ms to encode a hint |
| `HintRecordDecode` | 294.5 | 139.22 | about 0.0003 ms to decode a hint |

Codec work is not the bottleneck.

### Put results

| Case | ns/op | ops/s | Simple read |
|---|---:|---:|---|
| `AlwaysSync/SameKey/16B` | 4706553 | 212.5 | about 4.7 ms per write |
| `AlwaysSync/SameKey/4KB` | 4652713 | 214.9 | about 4.7 ms per write |
| `AlwaysSync/UniqueKeys/16B` | 4620024 | 216.5 | about 4.6 ms per write |
| `AlwaysSync/UniqueKeys/4KB` | 5130618 | 194.9 | about 5.1 ms per write |
| `DisableSync/SameKey/16B` | 6955 | 145195 | about 0.007 ms per write |
| `DisableSync/SameKey/4KB` | 10496 | 95927 | about 0.010 ms per write |
| `DisableSync/UniqueKeys/16B` | 10359 | 98009 | about 0.010 ms per write |
| `DisableSync/UniqueKeys/4KB` | 25646 | 39149 | about 0.026 ms per write |

Per-write fsync costs milliseconds. Disabling per-write sync costs tens of microseconds. Value size barely matters when sync is on, because fsync dominates.

### Batched sync results

Percentile columns are in microseconds per operation.

| Mode | ns/op | p50 | p99 | max | Simple read |
|---|---:|---:|---:|---:|---|
| `Every1` | 5318615 | 5190 | 5428 | 6741 | about 5.3 ms average, same as sync per write |
| `Every10` | 521265 | 7.974 | 38.29 | 5092 | one 5 ms sync inside 10 operations |
| `Every100` | 523998 | 5.130 | 6.452 | 31.94 | final sync dominates with only 10 iterations |
| `Every1000` | 536676 | 6.401 | 10.62 | 40.49 | final sync dominates with only 10 iterations |
| `NoSync` | 14709 | 8.324 | 14.16 | 54.29 | about 0.015 ms average |

Batching lowers the average, but spikes still happen at sync boundaries. With `-benchtime=10x`, `Every100` and `Every1000` never reach their interval inside the loop, so the final sync inflates `ns/op` and is missing from the recorded per-operation percentiles.

### Get results

| Case | ns/op | ops/s | Simple read |
|---|---:|---:|---|
| `Active` | 4107 | 250935 | about 0.0041 ms per hit |
| `Immutable` | 3648 | 282781 | about 0.0036 ms per hit |
| `Missing` | 619.1 | 1988467 | about 0.0006 ms per miss |

Reads are cheap. A missing key is fastest because it fails in the in-memory index and does not read record bytes. Active and immutable hits are effectively similar in this run.

### Keys results

| Live keys | ns/op | B/op | Simple read |
|---:|---:|---:|---|
| 1k | 21812 | 16384 | about 0.022 ms |
| 10k | 255893 | 163849 | about 0.256 ms |
| 100k | 1426797 | 1606156 | about 1.43 ms |

`Keys()` scales roughly linearly with live key count. It allocates about 16 bytes per returned key.

### Open results

Percentile columns are in microseconds.

| Mode | ms/op | keys/s | p50 | p99 | max |
|---|---:|---:|---:|---:|---:|
| `HintFastPath` | 6.317 | 15831 | 5815 | 7256 | 8599 |
| `DataScan` | 7.621 | 13122 | 7430 | 8625 | 8678 |

For 1000 keys, hints were about 17% faster than scanning data files in this run. The advantage should be clearer at larger key counts.

### KeyDirMemory results

| Metric | Value | Simple read |
|---|---:|---|
| ns/op | 2391465869 | one iteration loaded 1M keys |
| `heap-bytes/key` | 117.3 | about 117 MB retained heap for 1M keys |
| `total-bytes/key` | 370.5 | about 370 MB total allocation while loading 1M keys |
| `B/op` | 376111312 | about 376 MB allocated per iteration |
| `allocs/op` | 3308225 | about 3.3M allocations per iteration |

Memory grows with key count and key length, not value size. That matches the in-memory index design.

### Merge results

Percentile columns are in microseconds. `MB/s` is based on pre-merge `.data` bytes.

| Garbage | ms/op | MB/s | p50 | p99 | max |
|---:|---:|---:|---:|---:|---:|
| 0% | 1941 | 0.02 | 1923597 | 2014987 | 2086175 |
| 50% | 1313 | 0.05 | 1302806 | 1366996 | 1385012 |
| 90% | 837.1 | 0.09 | 825305 | 898720 | 935490 |
| 99% | 737.7 | 0.11 | 716624 | 778517 | 791798 |

More garbage makes merge faster because less live data is rewritten. `MB/s` is tiny here because the dataset is small and fixed per-file work dominates. Use `ms/op` for this benchmark.

### Compaction latency spike results

Percentile columns are in microseconds per foreground operation. The Go-reported `ns/op` is for a whole 1000-operation batch.

| Case | ns/op per batch | p50 | p95 | p99 | max | stalled-percent | merge-ms |
|---|---:|---:|---:|---:|---:|---:|---:|
| `Baseline` | 970022401 | 3.717 | 9217 | 9721 | 14275 | 10.00 | none |
| `DuringMerge` | 3133950481 | 3.667 | 10671 | 11472 | 2039976 | 10.10 | 2050 |

Median latency stays fine during merge, but the worst foreground operation waited about 2 seconds on the exclusive DB lock. The baseline already has rotation stalls because this benchmark uses 256 byte segments.

### Main observations

- fsync per write costs milliseconds and dominates `Put`.
- No-sync writes cost tens of microseconds, but durability is deferred.
- Batched sync lowers average cost and keeps periodic spikes at sync boundaries.
- Codec encode and decode are far below disk costs.
- Reads are cheap; missing keys are very cheap.
- `Keys()` is linear in live key count.
- Hints helped recovery at 1000 keys, but this sample is small.
- `KeyDir` retained about 117 bytes per short key.
- Merge gets cheaper as garbage increases.
- Merge creates a severe worst-case stall because it holds the lock.
- With only 10 samples, `p95` and `p99` are weak and often identical.
- Use larger `BENCHTIME` and `-count=3` or `-count=5` before making final performance decisions.

## Interpretation notes

- Use `-benchtime=1x` only as a smoke test.
- Use `-count=3` or `-count=5` and compare medians for real decisions.
- `SyncOnPut=true` should be much slower than batched sync on most filesystems.
- Batched sync should lower the average but still show p99 and max spikes.
- `BenchmarkOpen/DataScan` exists to show the value of hint files.
- Higher garbage ratios in `BenchmarkMerge` should reduce live data rewritten.
- `BenchmarkCompactionLatencySpike/DuringMerge` is expected to show worse tail latency because `Merge()` takes the exclusive DB lock.
