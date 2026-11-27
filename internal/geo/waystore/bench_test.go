package waystore

import (
	"fmt"
	"math/rand"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"
)

// benchWayCount is the store size used by the benchmarks. Set
// WAYSTORE_BENCH_WAYS to measure another size, for example 28000000 for
// roughly the scale of the Brazil extract (about 2.5 GB of temporary files).
func benchWayCount() int {
	if value, err := strconv.Atoi(os.Getenv("WAYSTORE_BENCH_WAYS")); err == nil && value > 0 {
		return value
	}
	return 1_000_000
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

// sharedBenchStore builds the benchmark store once: synthetic ways of 2 to 22
// points that wander a few metres per point, with ids about 50 apart, keeping
// only a sample of the ids for the lookups.
func sharedBenchStore(b *testing.B) (*Store, []int64) {
	b.Helper()
	benchOnce.Do(func() {
		count := benchWayCount()
		started := time.Now()
		benchDir, benchErr = os.MkdirTemp("", "waystore-bench-")
		if benchErr != nil {
			return
		}
		var writer *Writer
		if writer, benchErr = Create(benchDir); benchErr != nil {
			return
		}
		random := rand.New(rand.NewSource(42))
		const sampleSize = 1 << 21
		sample := make([]int64, 0, sampleSize)
		points := make([]Point, 0, 32)
		wayTags := []Tag{{Key: "highway", Value: "residential"}, {Key: "surface", Value: "asphalt"}}
		id := int64(100)
		for written := 0; written < count; written++ {
			id += int64(1 + random.Intn(100))
			lat := int32(random.Intn(390_000_000) - 337_000_000)
			lon := int32(random.Intn(450_000_000) - 739_000_000)
			points = points[:0]
			for n := 2 + random.Intn(21); n > 0; n-- {
				points = append(points, Point{LatE7: lat, LonE7: lon})
				lat += int32(random.Intn(2001) - 1000)
				lon += int32(random.Intn(2001) - 1000)
			}
			if benchErr = writer.Add(id, written%5 < 3, points, wayTags); benchErr != nil {
				return
			}
			// Reservoir sampling keeps a uniform sample without holding every id.
			if len(sample) < sampleSize {
				sample = append(sample, id)
			} else if slot := random.Intn(written + 1); slot < sampleSize {
				sample[slot] = id
			}
		}
		if benchErr = writer.Close(); benchErr != nil {
			return
		}
		random.Shuffle(len(sample), func(i, j int) { sample[i], sample[j] = sample[j], sample[i] })
		benchSample = sample
		benchStore, benchErr = Open(benchDir)
		fmt.Printf("benchmark store: %d ways, %d points, largest id %d, built in %s\n",
			count, benchStore.PointCount(), id, time.Since(started).Round(time.Millisecond))
	})
	if benchErr != nil {
		b.Fatal(benchErr)
	}
	return benchStore, benchSample
}

// BenchmarkFind measures lookups of existing ways at random positions,
// including the decoding of their points.
func BenchmarkFind(b *testing.B) {
	store, sample := sharedBenchStore(b)
	buffer := make([]Point, 0, 64)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		way, found, err := store.Find(sample[i%len(sample)], buffer[:0])
		if !found || err != nil {
			b.Fatalf("way %d: found %v, %v", sample[i%len(sample)], found, err)
		}
		buffer = way.Points
	}
}

// BenchmarkTags measures reading the tags of existing ways at random
// positions. Unlike Find it allocates: the tags are returned as strings.
func BenchmarkTags(b *testing.B) {
	store, sample := sharedBenchStore(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if wayTags, err := store.Tags(sample[i%len(sample)]); len(wayTags) != 2 || err != nil {
			b.Fatalf("way %d: %v, %v", sample[i%len(sample)], wayTags, err)
		}
	}
}
