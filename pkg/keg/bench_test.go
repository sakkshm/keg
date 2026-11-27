package keg_test

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/sakkshm/keg/pkg/keg"
)

const benchHeaderSize = 20

func openBenchDB(b *testing.B, syncOnPut bool, maxSegmentSize uint64) (*keg.Keg, string) {
	b.Helper()
	dir := b.TempDir()
	return openBenchDBAt(b, dir, syncOnPut, maxSegmentSize), dir
}

func openBenchDBAt(b *testing.B, dir string, syncOnPut bool, maxSegmentSize uint64) *keg.Keg {
	b.Helper()

	opts := keg.DefaultOptions()
	opts.Dir = dir
	opts.SyncOnPut = syncOnPut
	opts.MaxSegmentSize = maxSegmentSize

	db, err := keg.Open(opts)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() {
		_ = db.Close()
	})
	return db
}

func benchValue(size int) []byte {
	return bytes.Repeat([]byte("x"), size)
}

func benchKeys(n int, prefix string) []string {
	keys := make([]string, n)
	for i := range keys {
		keys[i] = fmt.Sprintf("%s-%06d", prefix, i)
	}
	return keys
}

func preloadBenchDB(b *testing.B, db *keg.Keg, prefix string, n int, value []byte) []string {
	b.Helper()

	keys := benchKeys(n, prefix)
	for _, key := range keys {
		if err := db.Put(key, value); err != nil {
			b.Fatal(err)
		}
	}
	return keys
}

func benchRecordBytes(key string, value []byte) int64 {
	return int64(benchHeaderSize + len(key) + len(value))
}

func dataBytes(b *testing.B, dir string) uint64 {
	b.Helper()

	entries, err := os.ReadDir(dir)
	if err != nil {
		b.Fatal(err)
	}

	var total uint64
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".data") || strings.HasPrefix(name, "merge_") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			b.Fatal(err)
		}
		total += uint64(info.Size())
	}
	return total
}

func deleteHints(b *testing.B, dir string) {
	b.Helper()

	matches, err := filepath.Glob(filepath.Join(dir, "*.hint"))
	if err != nil {
		b.Fatal(err)
	}
	for _, path := range matches {
		if err := os.Remove(path); err != nil {
			b.Fatal(err)
		}
	}
}

func reportLatency(b *testing.B, durations []time.Duration) {
	b.Helper()
	if len(durations) == 0 {
		return
	}

	sorted := make([]time.Duration, len(durations))
	copy(sorted, durations)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })

	micros := func(d time.Duration) float64 {
		return float64(d.Nanoseconds()) / 1000
	}
	at := func(p float64) time.Duration {
		return sorted[int(float64(len(sorted)-1)*p)]
	}

	b.ReportMetric(micros(at(0.50)), "p50-us/op")
	b.ReportMetric(micros(at(0.95)), "p95-us/op")
	b.ReportMetric(micros(at(0.99)), "p99-us/op")
	b.ReportMetric(micros(sorted[len(sorted)-1]), "max-us/op")
}

func reportOpsPerSecond(b *testing.B) {
	b.Helper()
	nsPerOp := float64(b.Elapsed().Nanoseconds()) / float64(b.N)
	if nsPerOp > 0 {
		b.ReportMetric(1e9/nsPerOp, "ops/s")
	}
}

func BenchmarkPut(b *testing.B) {
	scenarios := []struct {
		name       string
		syncOnPut  bool
		uniqueKeys bool
		valueSize  int
	}{
		{"AlwaysSync/SameKey/16B", true, false, 16},
		{"AlwaysSync/SameKey/4KB", true, false, 4096},
		{"AlwaysSync/UniqueKeys/16B", true, true, 16},
		{"AlwaysSync/UniqueKeys/4KB", true, true, 4096},
		{"DisableSync/SameKey/16B", false, false, 16},
		{"DisableSync/SameKey/4KB", false, false, 4096},
		{"DisableSync/UniqueKeys/16B", false, true, 16},
		{"DisableSync/UniqueKeys/4KB", false, true, 4096},
	}

	for _, sc := range scenarios {
		b.Run(sc.name, func(b *testing.B) {
			db, _ := openBenchDB(b, sc.syncOnPut, 64<<20)
			value := benchValue(sc.valueSize)

			keys := []string{"same"}
			if sc.uniqueKeys {
				keys = benchKeys(b.N, "put")
			}

			b.SetBytes(benchRecordBytes(keys[0], value))
			b.ReportAllocs()
			b.ResetTimer()

			for i := 0; i < b.N; i++ {
				if err := db.Put(keys[i%len(keys)], value); err != nil {
					b.Fatal(err)
				}
			}
			reportOpsPerSecond(b)
		})
	}
}

func BenchmarkPutBatchedSync(b *testing.B) {
	scenarios := []struct {
		name  string
		every int
	}{
		{"Every1", 1},
		{"Every10", 10},
		{"Every100", 100},
		{"Every1000", 1000},
		{"NoSync", 0},
	}

	for _, sc := range scenarios {
		b.Run(sc.name, func(b *testing.B) {
			db, _ := openBenchDB(b, false, 64<<20)
			key := "batched"
			value := benchValue(4096)
			durations := make([]time.Duration, b.N)

			b.SetBytes(benchRecordBytes(key, value))
			b.ReportAllocs()
			b.ResetTimer()

			for i := 0; i < b.N; i++ {
				start := time.Now()
				if err := db.Put(key, value); err != nil {
					b.Fatal(err)
				}
				if sc.every > 0 && (i+1)%sc.every == 0 {
					if err := db.Sync(); err != nil {
						b.Fatal(err)
					}
				}
				durations[i] = time.Since(start)
			}
			if sc.every > 0 && b.N%sc.every != 0 {
				if err := db.Sync(); err != nil {
					b.Fatal(err)
				}
			}

			reportOpsPerSecond(b)
			reportLatency(b, durations)
		})
	}
}

func BenchmarkGet(b *testing.B) {
	scenarios := []struct {
		name      string
		immutable bool
		missing   bool
	}{
		{"Active", false, false},
		{"Immutable", true, false},
		{"Missing", false, true},
	}

	for _, sc := range scenarios {
		b.Run(sc.name, func(b *testing.B) {
			maxSegmentSize := uint64(64 << 20)
			if sc.immutable {
				maxSegmentSize = 256
			}
			db, _ := openBenchDB(b, false, maxSegmentSize)
			value := benchValue(16)
			keys := preloadBenchDB(b, db, "get", 1000, value)

			missingKey := "missing-key"
			b.SetBytes(int64(len(value)))
			b.ReportAllocs()
			b.ResetTimer()

			for i := 0; i < b.N; i++ {
				key := keys[i%len(keys)]
				if sc.missing {
					key = missingKey
				}
				_, err := db.Get(key)
				if sc.missing {
					if err == nil {
						b.Fatal("Get missing key succeeded")
					}
					continue
				}
				if err != nil {
					b.Fatal(err)
				}
			}
			reportOpsPerSecond(b)
		})
	}
}

func BenchmarkKeys(b *testing.B) {
	for _, count := range []int{1000, 10000, 100000} {
		b.Run(fmt.Sprintf("%dk", count/1000), func(b *testing.B) {
			db, _ := openBenchDB(b, false, 64<<20)
			preloadBenchDB(b, db, "keys", count, benchValue(16))

			keys, err := db.Keys()
			if err != nil {
				b.Fatal(err)
			}
			if len(keys) != count {
				b.Fatalf("Keys = %d, want %d", len(keys), count)
			}

			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if _, err := db.Keys(); err != nil {
					b.Fatal(err)
				}
			}
			reportOpsPerSecond(b)
		})
	}
}

func buildRotatedBenchDB(b *testing.B, dir string, count int, value []byte, maxSegmentSize uint64) {
	b.Helper()

	db := openBenchDBAt(b, dir, false, maxSegmentSize)
	preloadBenchDB(b, db, "open", count, value)
	if err := db.Close(); err != nil {
		b.Fatal(err)
	}
}

func BenchmarkOpen(b *testing.B) {
	scenarios := []struct {
		name string
		scan bool
	}{
		{"HintFastPath", false},
		{"DataScan", true},
	}

	for _, sc := range scenarios {
		b.Run(sc.name, func(b *testing.B) {
			const keyCount = 1000
			value := benchValue(16)

			dirs := make([]string, 4)
			if b.N < len(dirs) {
				dirs = dirs[:b.N]
			}
			for i := range dirs {
				dir, err := os.MkdirTemp("", "keg-bench-open-")
				if err != nil {
					b.Fatal(err)
				}
				dirs[i] = dir
				buildRotatedBenchDB(b, dir, keyCount, value, 256)
				if sc.scan {
					deleteHints(b, dir)
				}
			}
			b.Cleanup(func() {
				for _, dir := range dirs {
					_ = os.RemoveAll(dir)
				}
			})

			durations := make([]time.Duration, b.N)
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				dir := dirs[i%len(dirs)]
				opts := keg.DefaultOptions()
				opts.Dir = dir

				start := time.Now()
				db, err := keg.Open(opts)
				durations[i] = time.Since(start)
				if err != nil {
					b.Fatal(err)
				}

				b.StopTimer()
				if err := db.Close(); err != nil {
					b.Fatal(err)
				}
				b.StartTimer()
			}

			var total time.Duration
			for _, d := range durations {
				total += d
			}
			b.ReportMetric(float64(total.Nanoseconds())/float64(b.N)/1e6, "ms/op")
			b.ReportMetric(float64(keyCount)/(float64(total.Nanoseconds())/1e9), "keys/s")
			reportLatency(b, durations)
		})
	}
}

func BenchmarkKeyDirMemory(b *testing.B) {
	const keyCount = 1000000
	value := benchValue(16)
	keys := benchKeys(keyCount, "mem")

	for i := 0; i < b.N; i++ {
		runtime.GC()
		var before runtime.MemStats
		runtime.ReadMemStats(&before)

		db, _ := openBenchDB(b, false, 64<<20)
		for _, key := range keys {
			if err := db.Put(key, value); err != nil {
				b.Fatal(err)
			}
		}

		runtime.GC()
		var after runtime.MemStats
		runtime.ReadMemStats(&after)

		heapDelta := int64(after.HeapAlloc) - int64(before.HeapAlloc)
		allocDelta := int64(after.TotalAlloc) - int64(before.TotalAlloc)
		b.ReportMetric(float64(heapDelta)/keyCount, "heap-bytes/key")
		b.ReportMetric(float64(allocDelta)/keyCount, "total-bytes/key")

		if err := db.Close(); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkMerge(b *testing.B) {
	scenarios := []struct {
		name    string
		garbage float64
	}{
		{"0pctGarbage", 0},
		{"50pctGarbage", 0.5},
		{"90pctGarbage", 0.9},
		{"99pctGarbage", 0.99},
	}

	for _, sc := range scenarios {
		b.Run(sc.name, func(b *testing.B) {
			const keyCount = 1000
			value := benchValue(16)
			durations := make([]time.Duration, b.N)

			for i := 0; i < b.N; i++ {
				b.StopTimer()
				dir, err := os.MkdirTemp("", "keg-bench-merge-")
				if err != nil {
					b.Fatal(err)
				}
				db := openBenchDBAt(b, dir, false, 256)
				keys := preloadBenchDB(b, db, "merge", keyCount, value)

				garbageCount := int(float64(keyCount) * sc.garbage)
				for j := 0; j < garbageCount; j++ {
					if j%2 == 0 {
						if err := db.Put(keys[j], []byte("new")); err != nil {
							b.Fatal(err)
						}
					} else {
						if err := db.Delete(keys[j]); err != nil {
							b.Fatal(err)
						}
					}
				}

				b.SetBytes(int64(dataBytes(b, dir)))
				b.StartTimer()
				start := time.Now()
				err = db.Merge()
				durations[i] = time.Since(start)
				b.StopTimer()
				if err != nil {
					b.Fatal(err)
				}

				if err := db.Close(); err != nil {
					b.Fatal(err)
				}
				if err := os.RemoveAll(dir); err != nil {
					b.Fatal(err)
				}
			}

			var total time.Duration
			for _, d := range durations {
				total += d
			}
			b.ReportMetric(float64(total.Nanoseconds())/float64(b.N)/1e6, "ms/op")
			reportLatency(b, durations)
		})
	}
}

func BenchmarkCompactionLatencySpike(b *testing.B) {
	scenarios := []struct {
		name  string
		merge bool
	}{
		{"Baseline", false},
		{"DuringMerge", true},
	}

	for _, sc := range scenarios {
		b.Run(sc.name, func(b *testing.B) {
			const keyCount = 1000
			const opCount = 1000

			for i := 0; i < b.N; i++ {
				b.StopTimer()
				db, _ := openBenchDB(b, false, 256)
				value := benchValue(16)
				existing := preloadBenchDB(b, db, "spike", keyCount, value)
				opKeys := benchKeys(opCount, "op")

				durations := make([]time.Duration, opCount)
				errCh := make(chan error, 1)
				done := make(chan struct{})
				started := make(chan struct{})
				recorded := 0

				go func() {
					defer close(done)
					close(started)
					for j := 0; j < opCount; j++ {
						start := time.Now()
						var err error
						if j%2 == 0 {
							err = db.Put(opKeys[j], value)
						} else {
							_, err = db.Get(existing[j%len(existing)])
						}
						durations[j] = time.Since(start)
						recorded++
						if err != nil {
							errCh <- err
							return
						}
					}
				}()
				<-started

				b.StartTimer()
				if sc.merge {
					start := time.Now()
					if err := db.Merge(); err != nil {
						b.Fatal(err)
					}
					b.ReportMetric(float64(time.Since(start).Nanoseconds())/1e6, "merge-ms")
				}
				<-done
				b.StopTimer()

				select {
				case err := <-errCh:
					b.Fatal(err)
				default:
				}

				reportLatency(b, durations[:recorded])
				stalled := 0
				for _, d := range durations[:recorded] {
					if d > time.Millisecond {
						stalled++
					}
				}
				if recorded > 0 {
					b.ReportMetric(100*float64(stalled)/float64(recorded), "stalled-percent")
				}

				if err := db.Close(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
