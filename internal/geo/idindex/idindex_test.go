package idindex

import (
	"errors"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// build writes the ids into a temporary directory and opens the result.
func build(t testing.TB, ids []int64) (*Index, string) {
	t.Helper()
	dir := t.TempDir()
	dirPath, lowPath := filepath.Join(dir, "test.dir"), filepath.Join(dir, "test.low")
	writer, err := Create(dirPath, lowPath)
	if err != nil {
		t.Fatal(err)
	}
	for position, id := range ids {
		if writer.Count() != uint64(position) {
			t.Fatalf("Count = %d before adding position %d", writer.Count(), position)
		}
		if err := writer.Add(id); err != nil {
			t.Fatalf("Add(%d): %v", id, err)
		}
	}
	if err := writer.Close(true); err != nil {
		t.Fatal(err)
	}
	index, err := Open(dirPath, lowPath, writer.Count(), writer.BucketCount())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { index.Close() })
	return index, dir
}

// clusteredIDs generates ids the way a regional extract has them: runs of
// consecutive ids separated by gaps, with about one id in 42 present.
func clusteredIDs(count int, seed int64) []int64 {
	random := rand.New(rand.NewSource(seed))
	ids := make([]int64, 0, count)
	id := int64(1000)
	for len(ids) < count {
		for run := 1 + random.Intn(60); run > 0 && len(ids) < count; run-- {
			ids = append(ids, id)
			id++
		}
		id += int64(random.Intn(2 * 41 * 30))
	}
	return ids
}

func TestIndexRoundTrip(t *testing.T) {
	// Hand-picked ids around bucket boundaries and across large gaps, then a
	// larger clustered set and one id far away.
	ids := []int64{0, 1, 255, 256, 257, 511, 1 << 20}
	for _, id := range clusteredIDs(60_000, 1) {
		ids = append(ids, id+2<<20)
	}
	ids = append(ids, 13_000_000_123)
	index, _ := build(t, ids)

	if err := index.Verify(); err != nil {
		t.Fatal(err)
	}
	if index.Len() != len(ids) {
		t.Fatalf("Len = %d, want %d", index.Len(), len(ids))
	}
	present := make(map[int64]bool, len(ids))
	for position, id := range ids {
		present[id] = true
		if got, found := index.Find(id); !found || got != position {
			t.Fatalf("Find(%d) = %d, %v; want %d", id, got, found, position)
		}
		if got, ok := index.At(position); !ok || got != id {
			t.Fatalf("At(%d) = %d, %v; want %d", position, got, ok, id)
		}
	}
	for _, id := range ids {
		for _, candidate := range []int64{id - 1, id + 1, id + 256, id ^ 0x80} {
			if _, found := index.Find(candidate); found && !present[candidate] {
				t.Fatalf("Find(%d) found an id that was never added", candidate)
			}
		}
	}
	for _, candidate := range []int64{-1, -256, 1 << 40, 1<<63 - 1, -1 << 63} {
		if _, found := index.Find(candidate); found {
			t.Fatalf("Find(%d) found an id", candidate)
		}
	}
	if _, ok := index.At(-1); ok {
		t.Fatal("At(-1) returned an id")
	}
	if _, ok := index.At(len(ids)); ok {
		t.Fatal("At(Len) returned an id")
	}

	next := 0
	index.Each(func(position int, id int64) bool {
		if position != next || id != ids[next] {
			t.Fatalf("Each visited (%d, %d), want (%d, %d)", position, id, next, ids[next])
		}
		next++
		return true
	})
	if next != len(ids) {
		t.Fatalf("Each visited %d ids, want %d", next, len(ids))
	}
	visits := 0
	index.Each(func(int, int64) bool { visits++; return visits < 5 })
	if visits != 5 {
		t.Fatalf("Each did not stop when asked: %d visits", visits)
	}
}

func TestEmptyIndex(t *testing.T) {
	index, _ := build(t, nil)
	if err := index.Verify(); err != nil {
		t.Fatal(err)
	}
	if _, found := index.Find(0); found || index.Len() != 0 {
		t.Fatal("empty index is not empty")
	}
	index.Each(func(int, int64) bool { t.Fatal("Each visited an id"); return false })
}

func TestWriterRejectsBadIDs(t *testing.T) {
	cases := []struct {
		name string
		id   int64
		want string
	}{
		{"duplicate", 100, "sorted by id"},
		{"descending", 99, "sorted by id"},
		{"negative", -5, "negative"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			writer, err := Create(filepath.Join(dir, "d"), filepath.Join(dir, "l"))
			if err != nil {
				t.Fatal(err)
			}
			defer writer.Close(false)
			if err := writer.Add(100); err != nil {
				t.Fatal(err)
			}
			if err := writer.Add(test.id); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("Add(%d) = %v, want an error mentioning %q", test.id, err, test.want)
			}
			if writer.Count() != 1 || writer.LastID() != 100 {
				t.Fatalf("a rejected id changed the writer: count %d, last id %d", writer.Count(), writer.LastID())
			}
		})
	}
}

func TestOpenAndVerifyDetectDamage(t *testing.T) {
	ids := clusteredIDs(5_000, 2)
	_, dir := build(t, ids)
	dirPath, lowPath := filepath.Join(dir, "test.dir"), filepath.Join(dir, "test.low")
	bucketCount := uint64(ids[len(ids)-1]>>bucketShift) + 1

	if _, err := Open(dirPath, lowPath, uint64(len(ids))+1, bucketCount); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Open with a wrong count = %v, want ErrCorrupt", err)
	}
	if _, err := Open(dirPath, lowPath, uint64(len(ids)), bucketCount+1); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Open with a wrong bucket count = %v, want ErrCorrupt", err)
	}

	data, err := os.ReadFile(lowPath)
	if err != nil {
		t.Fatal(err)
	}
	data[len(data)/2] ^= 0xFF
	if err := os.WriteFile(lowPath, data, 0o644); err != nil {
		t.Fatal(err)
	}
	damaged, err := Open(dirPath, lowPath, uint64(len(ids)), bucketCount)
	if err != nil {
		t.Fatal(err)
	}
	defer damaged.Close()
	if err := damaged.Verify(); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Verify = %v, want ErrCorrupt", err)
	}
}

func TestFindDoesNotAllocate(t *testing.T) {
	ids := clusteredIDs(10_000, 3)
	index, _ := build(t, ids)
	position := 0
	allocations := testing.AllocsPerRun(1000, func() {
		index.Find(ids[position%len(ids)])
		position += 7919
	})
	if allocations != 0 {
		t.Fatalf("Find allocates %.1f times per call", allocations)
	}
}
