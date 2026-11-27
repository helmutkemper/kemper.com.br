package nodestore

import (
	"fmt"
	"math/rand"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"
)

// benchNodeCount is the store size used by the benchmarks. Set
// NODESTORE_BENCH_NODES to measure another size, for example 330000000 for
// the scale of the Brazil extract (about 3.2 GB of temporary files).
func benchNodeCount() int {
	if value, err := strconv.Atoi(os.Getenv("NODESTORE_BENCH_NODES")); err == nil && value > 0 {
		return value
	}
	return 5_000_000
}

var (
	benchOnce   sync.Once
	benchStore  *Store
	benchSample []int64
	benchDir    string
	benchErr    error
)

// TestMain removes the benchmark store, which is shared by every benchmark
// and can be several gigabytes large.
func TestMain(m *testing.M) {
	code := m.Run()
	if benchStore != nil {
		benchStore.Close()
	}
	if benchDir != "" {
		os.RemoveAll(benchDir)
	}
	os.Exit(code)
}

// sharedBenchStore builds the benchmark store once: synthetic clustered ids
// are streamed straight into a store, keeping only a sample of the ids for
// the lookups.
func sharedBenchStore(b *testing.B) (*Store, []int64) {
	b.Helper()
	benchOnce.Do(func() {
		count := benchNodeCount()
		started := time.Now()
		benchDir, benchErr = os.MkdirTemp("", "nodestore-bench-")
		if benchErr != nil {
			return
		}
		var writer *Writer
		if writer, benchErr = Create(benchDir); benchErr != nil {
			return
		}
		random := rand.New(rand.NewSource(42))
		const sampleSize = 1 << 22
		sample := make([]int64, 0, sampleSize)
		id := int64(1000)
		for written := 0; written < count; {
			for run := 1 + random.Intn(60); run > 0 && written < count; run-- {
				if benchErr = writer.Add(id, int32(id%maxLatE7), int32(id%maxLonE7), nil); benchErr != nil {
					return
				}
				// Reservoir sampling keeps a uniform sample without holding every id.
				if len(sample) < sampleSize {
					sample = append(sample, id)
				} else if slot := random.Intn(written + 1); slot < sampleSize {
					sample[slot] = id
				}
				id++
				written++
			}
			id += int64(random.Intn(2 * 41 * 30))
		}
		if benchErr = writer.Close(); benchErr != nil {
			return
		}
		random.Shuffle(len(sample), func(i, j int) { sample[i], sample[j] = sample[j], sample[i] })
		benchSample = sample
		benchStore, benchErr = Open(benchDir)
		fmt.Printf("benchmark store: %d nodes, largest id %d, built in %s\n", count, id-1, time.Since(started).Round(time.Millisecond))
	})
	if benchErr != nil {
		b.Fatal(benchErr)
	}
	return benchStore, benchSample
}

// BenchmarkFind measures lookups of existing ids at random positions.
func BenchmarkFind(b *testing.B) {
	store, sample := sharedBenchStore(b)
	b.ResetTimer()
	found := 0
	for i := 0; i < b.N; i++ {
		if _, ok := store.Find(sample[i%len(sample)]); ok {
			found++
		}
	}
	if found != b.N {
		b.Fatalf("%d of %d lookups failed", b.N-found, b.N)
	}
}

// BenchmarkFindMissing measures lookups of ids that are not in the store but
// fall inside its id range, so the directory has to be consulted.
func BenchmarkFindMissing(b *testing.B) {
	store, sample := sharedBenchStore(b)
	missing := make([]int64, 0, len(sample))
	for _, id := range sample {
		if _, found := store.Find(id + 300); !found {
			missing = append(missing, id+300)
		}
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, found := store.Find(missing[i%len(missing)]); found {
			b.Fatal("found an id that should be missing")
		}
	}
}
