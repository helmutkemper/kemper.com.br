package waystore

import (
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type testWay struct {
	id     int64
	closed bool
	points []Point
	tags   []Tag
}

// buildStore writes the ways into a temporary directory and opens the result.
func buildStore(t testing.TB, ways []testWay) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	writer, err := Create(dir)
	if err != nil {
		t.Fatal(err)
	}
	writer.Source = "test"
	for _, way := range ways {
		if err := writer.Add(way.id, way.closed, way.points, way.tags); err != nil {
			t.Fatalf("Add(%d): %v", way.id, err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	return store, dir
}

// randomWays generates ways whose points wander a few metres at a time, like
// real geometry, with ids in clustered runs.
func randomWays(count int, seed int64) []testWay {
	random := rand.New(rand.NewSource(seed))
	ways := make([]testWay, 0, count)
	id := int64(50)
	for len(ways) < count {
		id += int64(1 + random.Intn(400))
		way := testWay{id: id, closed: random.Intn(3) == 0}
		lat := int32(random.Intn(390_000_000) - 337_000_000)
		lon := int32(random.Intn(450_000_000) - 739_000_000)
		for n := random.Intn(30); n > 0; n-- {
			way.points = append(way.points, Point{LatE7: lat, LonE7: lon})
			lat += int32(random.Intn(4001) - 2000)
			lon += int32(random.Intn(4001) - 2000)
		}
		for n := random.Intn(4); n > 0; n-- {
			way.tags = append(way.tags, Tag{Key: fmt.Sprintf("key%d", random.Intn(25)), Value: fmt.Sprintf("valor %d", random.Intn(2000))})
		}
		ways = append(ways, way)
	}
	return ways
}

func TestStoreRoundTrip(t *testing.T) {
	ways := []testWay{
		{id: 0},                          // no points, no tags
		{id: 1, points: []Point{{1, 2}}}, // a single point
		{id: 255, closed: true, points: []Point{{maxLatE7, maxLonE7}, {-maxLatE7, -maxLonE7}, {0, 0}},
			tags: []Tag{{Key: "building", Value: "yes"}, {Key: "name", Value: "Edifício Sé"}}},
		{id: 256, points: []Point{{-80_476_000, -348_770_000}, {-80_476_100, -348_770_150}},
			tags: []Tag{{Key: "highway", Value: "residential"}, {Key: "empty", Value: ""}}},
	}
	// Enough ways to cross many offset groups, including a way of 2000 points
	// (the OSM limit) so that records span several memory pages.
	for _, way := range randomWays(5_000, 1) {
		way.id += 1000
		ways = append(ways, way)
	}
	long := testWay{id: ways[len(ways)-1].id + 7}
	for i := 0; i < 2000; i++ {
		long.points = append(long.points, Point{LatE7: int32(-100_000_000 + i*900), LonE7: int32(-400_000_000 - i*700)})
	}
	ways = append(ways, long, testWay{id: 1_400_000_123, closed: true, points: []Point{{5, 5}, {6, 6}, {7, 5}}})

	store, _ := buildStore(t, ways)
	if err := store.Verify(); err != nil {
		t.Fatalf("Verify: %v", err)
	}
	totalPoints := uint64(0)
	for _, way := range ways {
		totalPoints += uint64(len(way.points))
	}
	if store.Len() != len(ways) || store.MaxID() != 1_400_000_123 || store.PointCount() != totalPoints || store.Source() != "test" {
		t.Fatalf("Len=%d MaxID=%d PointCount=%d Source=%q", store.Len(), store.MaxID(), store.PointCount(), store.Source())
	}

	samePoints := func(got, want []Point) bool {
		return len(got) == len(want) && (len(got) == 0 || reflect.DeepEqual(got, want))
	}
	sameTags := func(got, want []Tag) bool {
		return len(got) == len(want) && (len(got) == 0 || reflect.DeepEqual(got, want))
	}
	present := make(map[int64]bool, len(ways))
	var buffer []Point
	for position, want := range ways {
		present[want.id] = true

		got, found, err := store.Find(want.id, buffer[:0])
		if err != nil || !found || got.ID != want.id || got.Closed != want.closed || !samePoints(got.Points, want.points) {
			t.Fatalf("Find(%d) = %+v, %v, %v; want %+v", want.id, got, found, err, want)
		}
		buffer = got.Points

		at, ok, err := store.At(position, nil)
		if err != nil || !ok || at.ID != want.id || at.Closed != want.closed || !samePoints(at.Points, want.points) {
			t.Fatalf("At(%d) = %+v, %v, %v", position, at, ok, err)
		}
		if got, ok := store.Position(want.id); !ok || got != position {
			t.Fatalf("Position(%d) = %d, %v; want %d", want.id, got, ok, position)
		}

		wayTags, err := store.Tags(want.id)
		if err != nil || !sameTags(wayTags, want.tags) {
			t.Fatalf("Tags(%d) = %v, %v; want %v", want.id, wayTags, err, want.tags)
		}
		if wayTags, err = store.TagsAt(position); err != nil || !sameTags(wayTags, want.tags) {
			t.Fatalf("TagsAt(%d) = %v, %v; want %v", position, wayTags, err, want.tags)
		}
		// One tag at a time: the first of each key, and nothing for a key
		// the way does not have.
		seen := map[string]bool{}
		for _, tag := range want.tags {
			if value, err := store.TagValueAt(position, tag.Key); err != nil || (!seen[tag.Key] && string(value) != tag.Value) || value == nil {
				t.Fatalf("TagValueAt(%d, %q) = %q, %v; want %q", position, tag.Key, value, err, tag.Value)
			}
			seen[tag.Key] = true
		}
		if value, err := store.TagValueAt(position, "a key no way has"); value != nil || err != nil {
			t.Fatalf("TagValueAt(%d) of a missing key = %q, %v", position, value, err)
		}
	}

	// Find appends to the buffer it is given and leaves what is there alone.
	prefix := []Point{{9, 9}}
	appended, _, _ := store.Find(256, prefix)
	if len(appended.Points) != 3 || appended.Points[0] != (Point{9, 9}) {
		t.Fatalf("Find did not append to the buffer: %v", appended.Points)
	}

	for _, way := range ways {
		for _, candidate := range []int64{way.id - 1, way.id + 1, way.id + 256} {
			if present[candidate] {
				continue
			}
			if _, found, err := store.Find(candidate, nil); found || err != nil {
				t.Fatalf("Find(%d) = %v, %v for a way that was never added", candidate, found, err)
			}
			if wayTags, err := store.Tags(candidate); wayTags != nil || err != nil {
				t.Fatalf("Tags(%d) = %v, %v for a way that was never added", candidate, wayTags, err)
			}
		}
	}
	for _, position := range []int{-1, len(ways)} {
		if _, ok, err := store.At(position, nil); ok || err != nil {
			t.Fatalf("At(%d) = %v, %v", position, ok, err)
		}
		if wayTags, err := store.TagsAt(position); wayTags != nil || err != nil {
			t.Fatalf("TagsAt(%d) = %v, %v", position, wayTags, err)
		}
		if value, err := store.TagValueAt(position, "name"); value != nil || err != nil {
			t.Fatalf("TagValueAt(%d) = %q, %v", position, value, err)
		}
	}
}

func TestEach(t *testing.T) {
	ways := randomWays(3_000, 4)
	store, _ := buildStore(t, ways)

	next := 0
	err := store.Each(func(position int, way Way, wayTags []Tag) bool {
		want := ways[next]
		samePoints := len(way.Points) == len(want.points) && (len(want.points) == 0 || reflect.DeepEqual(way.Points, want.points))
		sameTags := len(wayTags) == len(want.tags) && (len(want.tags) == 0 || reflect.DeepEqual(wayTags, want.tags))
		if position != next || way.ID != want.id || way.Closed != want.closed || !samePoints || !sameTags {
			t.Fatalf("Each visit %d = position %d, %+v, %v; want %+v", next, position, way, wayTags, want)
		}
		next++
		return true
	})
	if err != nil || next != len(ways) {
		t.Fatalf("Each visited %d of %d ways, err = %v", next, len(ways), err)
	}

	// Returning false stops the scan.
	visits := 0
	if err := store.Each(func(int, Way, []Tag) bool { visits++; return visits < 10 }); err != nil || visits != 10 {
		t.Fatalf("Each visited %d ways after being told to stop at 10, err = %v", visits, err)
	}
}

func TestEmptyStore(t *testing.T) {
	store, _ := buildStore(t, nil)
	if err := store.Verify(); err != nil {
		t.Fatal(err)
	}
	if store.Len() != 0 || store.MaxID() != -1 || store.PointCount() != 0 {
		t.Fatalf("Len=%d MaxID=%d PointCount=%d", store.Len(), store.MaxID(), store.PointCount())
	}
	if _, found, err := store.Find(0, nil); found || err != nil {
		t.Fatalf("Find(0) = %v, %v", found, err)
	}
}

func TestWriterRejectsBadInput(t *testing.T) {
	cases := []struct {
		name   string
		id     int64
		points []Point
		want   string
	}{
		{"duplicate id", 100, nil, "sorted by id"},
		{"descending id", 99, nil, "sorted by id"},
		{"negative id", -5, nil, "negative"},
		{"latitude out of range", 200, []Point{{0, 0}, {maxLatE7 + 1, 0}}, "out of range"},
		{"longitude out of range", 200, []Point{{0, -maxLonE7 - 1}}, "out of range"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			writer, err := Create(dir)
			if err != nil {
				t.Fatal(err)
			}
			if err := writer.Add(100, false, []Point{{1, 1}}, nil); err != nil {
				t.Fatal(err)
			}
			err = writer.Add(test.id, false, test.points, nil)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("Add error = %v, want one mentioning %q", err, test.want)
			}
			if again := writer.Add(1000, false, nil, nil); again == nil {
				t.Fatal("Add succeeded after a failure")
			}
			if closeErr := writer.Close(); closeErr == nil {
				t.Fatal("Close succeeded after a failed Add")
			}
			if _, openErr := Open(dir); openErr == nil {
				t.Fatal("Open succeeded on a failed build")
			}
		})
	}

	writer, err := Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := writer.Add(1, false, nil, nil); !errors.Is(err, ErrWriterClosed) {
		t.Fatalf("Add after Close = %v, want ErrWriterClosed", err)
	}
}

func TestOpenAndVerifyDetectDamage(t *testing.T) {
	ways := randomWays(3_000, 2)
	build := func(t *testing.T) string {
		_, dir := buildStore(t, ways)
		return dir
	}

	t.Run("missing meta", func(t *testing.T) {
		dir := build(t)
		os.Remove(filepath.Join(dir, metaFileName))
		if _, err := Open(dir); err == nil || !strings.Contains(err.Error(), "did not finish") {
			t.Fatalf("Open = %v", err)
		}
	})
	for _, name := range []string{dirFileName, lowFileName, offsetFileName, geomFileName, tagsFileName} {
		t.Run("truncated "+name, func(t *testing.T) {
			dir := build(t)
			path := filepath.Join(dir, name)
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Truncate(path, info.Size()-1); err != nil {
				t.Fatal(err)
			}
			if _, err := Open(dir); !errors.Is(err, ErrCorrupt) {
				t.Fatalf("Open = %v, want ErrCorrupt", err)
			}
		})
	}
	// Damage that keeps every file at its expected size is left for Verify.
	// Each case breaks the structure of one file: an offset, a varint in the
	// geometry, the length prefix of the first tag record.
	damage := []struct {
		name   string
		offset func(size int) int
		mask   byte
	}{
		{offsetFileName, func(size int) int { return size / 2 }, 0xFF},
		{geomFileName, func(size int) int { return size / 2 }, 0xFF},
		{tagsFileName, func(int) int { return 0 }, 0x80},
	}
	for _, test := range damage {
		t.Run("damaged "+test.name, func(t *testing.T) {
			dir := build(t)
			path := filepath.Join(dir, test.name)
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			data[test.offset(len(data))] ^= test.mask
			if err := os.WriteFile(path, data, 0o644); err != nil {
				t.Fatal(err)
			}
			store, err := Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			if err := store.Verify(); !errors.Is(err, ErrCorrupt) {
				t.Fatalf("Verify = %v, want ErrCorrupt", err)
			}
			// Lookups on a damaged store may fail, but must not panic.
			var buffer []Point
			for position := 0; position < store.Len(); position++ {
				way, _, _ := store.At(position, buffer[:0])
				buffer = way.Points
				store.TagsAt(position)
				if value, err := store.TagValueAt(position, "name"); err != nil && (value != nil || !errors.Is(err, ErrCorrupt)) {
					t.Fatalf("TagValueAt(%d) = %q, %v on a damaged store", position, value, err)
				}
			}
		})
	}
}

func TestFindDoesNotAllocate(t *testing.T) {
	ways := randomWays(4_000, 3)
	store, _ := buildStore(t, ways)
	buffer := make([]Point, 0, 64)
	position := 0
	allocations := testing.AllocsPerRun(1000, func() {
		way, _, _ := store.Find(ways[position%len(ways)].id, buffer[:0])
		buffer = way.Points[:0]
		position += 7919
	})
	if allocations != 0 {
		t.Fatalf("Find allocates %.1f times per call", allocations)
	}
	allocations = testing.AllocsPerRun(1000, func() {
		store.TagValueAt(position%len(ways), "name")
		position += 7919
	})
	if allocations != 0 {
		t.Fatalf("TagValueAt allocates %.1f times per call", allocations)
	}
}
