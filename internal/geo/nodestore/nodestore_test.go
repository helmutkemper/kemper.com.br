package nodestore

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

type testNode struct {
	id    int64
	latE7 int32
	lonE7 int32
	tags  []Tag
}

// buildStore writes the nodes into a temporary directory and opens the result.
func buildStore(t testing.TB, nodes []testNode) *Store {
	t.Helper()
	dir := t.TempDir()
	writer, err := Create(dir)
	if err != nil {
		t.Fatal(err)
	}
	writer.Source = "test"
	for _, node := range nodes {
		if err := writer.Add(node.id, node.latE7, node.lonE7, node.tags); err != nil {
			t.Fatalf("Add(%d): %v", node.id, err)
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
	return store
}

// clusteredNodes generates ids the way a regional extract has them: runs of
// consecutive ids separated by gaps, here with about one id in 42 present.
func clusteredNodes(count int, seed int64, withTags bool) []testNode {
	random := rand.New(rand.NewSource(seed))
	nodes := make([]testNode, 0, count)
	id := int64(1000)
	for len(nodes) < count {
		for run := 1 + random.Intn(60); run > 0 && len(nodes) < count; run-- {
			node := testNode{
				id:    id,
				latE7: int32(random.Intn(2*maxLatE7+1) - maxLatE7),
				lonE7: int32(random.Int63n(2*maxLonE7+1) - maxLonE7),
			}
			if withTags && random.Intn(50) == 0 {
				for t := 1 + random.Intn(4); t > 0; t-- {
					node.tags = append(node.tags, Tag{Key: fmt.Sprintf("key%d", random.Intn(30)), Value: fmt.Sprintf("value %d", random.Intn(5000))})
				}
			}
			nodes = append(nodes, node)
			id++
		}
		id += int64(random.Intn(2 * 41 * 30))
	}
	return nodes
}

func TestPackCoord(t *testing.T) {
	cases := []struct {
		latE7, lonE7 int32
		hasTags      bool
	}{
		{0, 0, false},
		{maxLatE7, maxLonE7, true},
		{-maxLatE7, -maxLonE7, true},
		{-maxLatE7, maxLonE7, false},
		{-80_476_000, -348_770_000, true}, // Recife
		{1, -1, false},
	}
	for _, c := range cases {
		latE7, lonE7, hasTags := unpackCoord(packCoord(c.latE7, c.lonE7, c.hasTags))
		if latE7 != c.latE7 || lonE7 != c.lonE7 || hasTags != c.hasTags {
			t.Errorf("round trip of %+v gave (%d, %d, %v)", c, latE7, lonE7, hasTags)
		}
	}
}

func TestStoreRoundTrip(t *testing.T) {
	// Hand-picked ids around bucket boundaries and across large gaps, then a
	// larger random set.
	nodes := []testNode{
		{id: 0, latE7: 1, lonE7: 2},
		{id: 1, latE7: -1, lonE7: -2, tags: []Tag{{Key: "name", Value: "first"}}},
		{id: 255, latE7: maxLatE7, lonE7: maxLonE7},
		{id: 256, latE7: -maxLatE7, lonE7: -maxLonE7, tags: []Tag{{Key: "empty", Value: ""}, {Key: "", Value: "empty key"}, {Key: "name", Value: "Praça da República"}}},
		{id: 257, latE7: 5, lonE7: 6},
		{id: 511, latE7: 7, lonE7: 8},
		{id: 1 << 20, latE7: 9, lonE7: 10},
	}
	for _, node := range clusteredNodes(50_000, 1, true) {
		node.id += 2 << 20
		nodes = append(nodes, node)
	}
	nodes = append(nodes, testNode{id: 13_000_000_123, latE7: -80_476_000, lonE7: -348_770_000, tags: []Tag{{Key: "amenity", Value: "cafe"}}})

	store := buildStore(t, nodes)
	if err := store.Verify(); err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if store.Len() != len(nodes) || store.MaxID() != 13_000_000_123 || store.Source() != "test" {
		t.Fatalf("Len=%d MaxID=%d Source=%q", store.Len(), store.MaxID(), store.Source())
	}

	present := make(map[int64]bool, len(nodes))
	taggedCount := 0
	for position, want := range nodes {
		present[want.id] = true
		got, found := store.Find(want.id)
		if !found || got.ID != want.id || got.LatE7 != want.latE7 || got.LonE7 != want.lonE7 || got.HasTags != (len(want.tags) > 0) {
			t.Fatalf("Find(%d) = %+v, %v; want %+v", want.id, got, found, want)
		}
		if at, ok := store.At(position); !ok || at != got {
			t.Fatalf("At(%d) = %+v, %v; want %+v", position, at, ok, got)
		}
		tags, err := store.Tags(want.id)
		if err != nil || !reflect.DeepEqual(tags, want.tags) {
			t.Fatalf("Tags(%d) = %v, %v; want %v", want.id, tags, err, want.tags)
		}
		if len(want.tags) > 0 {
			taggedCount++
		}
	}
	if store.TaggedLen() != taggedCount {
		t.Fatalf("TaggedLen = %d, want %d", store.TaggedLen(), taggedCount)
	}

	// Ids that were never added must not be found, including the neighbours
	// of every stored id and ids far outside the stored range.
	for _, node := range nodes {
		for _, candidate := range []int64{node.id - 1, node.id + 1, node.id + 256, node.id ^ 0x80} {
			if present[candidate] {
				continue
			}
			if _, found := store.Find(candidate); found {
				t.Fatalf("Find(%d) found a node that was never added", candidate)
			}
			if tags, _ := store.Tags(candidate); tags != nil {
				t.Fatalf("Tags(%d) returned tags for a node that was never added", candidate)
			}
		}
	}
	for _, candidate := range []int64{-1, -256, 1 << 40, 1<<63 - 1, -1 << 63} {
		if _, found := store.Find(candidate); found {
			t.Fatalf("Find(%d) found a node", candidate)
		}
	}
	if _, ok := store.At(-1); ok {
		t.Fatal("At(-1) returned a node")
	}
	if _, ok := store.At(len(nodes)); ok {
		t.Fatal("At(Len) returned a node")
	}

	// EachTagged visits exactly the tagged nodes, in id order, and can stop.
	index := 0
	visited := 0
	err := store.EachTagged(func(id int64, tags []Tag) bool {
		for len(nodes[index].tags) == 0 {
			index++
		}
		if nodes[index].id != id || !reflect.DeepEqual(nodes[index].tags, tags) {
			t.Fatalf("EachTagged visited %d %v, want %d %v", id, tags, nodes[index].id, nodes[index].tags)
		}
		index++
		visited++
		return true
	})
	if err != nil || visited != taggedCount {
		t.Fatalf("EachTagged visited %d nodes (%v), want %d", visited, err, taggedCount)
	}
	visited = 0
	store.EachTagged(func(int64, []Tag) bool { visited++; return visited < 3 })
	if visited != 3 {
		t.Fatalf("EachTagged did not stop when asked: %d visits", visited)
	}
}

func TestEach(t *testing.T) {
	nodes := clusteredNodes(20_000, 6, true)
	store := buildStore(t, nodes)

	next := 0
	store.Each(func(node Node) bool {
		want := nodes[next]
		if node.ID != want.id || node.LatE7 != want.latE7 || node.LonE7 != want.lonE7 || node.HasTags != (len(want.tags) > 0) {
			t.Fatalf("Each visit %d = %+v; want %+v", next, node, want)
		}
		next++
		return true
	})
	if next != len(nodes) {
		t.Fatalf("Each visited %d of %d nodes", next, len(nodes))
	}

	// Returning false stops the scan.
	visits := 0
	store.Each(func(Node) bool { visits++; return visits < 10 })
	if visits != 10 {
		t.Fatalf("Each visited %d nodes after being told to stop at 10", visits)
	}
}

func TestEmptyStore(t *testing.T) {
	store := buildStore(t, nil)
	if err := store.Verify(); err != nil {
		t.Fatal(err)
	}
	if store.Len() != 0 || store.TaggedLen() != 0 || store.MaxID() != -1 {
		t.Fatalf("Len=%d TaggedLen=%d MaxID=%d", store.Len(), store.TaggedLen(), store.MaxID())
	}
	if _, found := store.Find(0); found {
		t.Fatal("Find(0) found a node in an empty store")
	}
	if tags, err := store.Tags(0); tags != nil || err != nil {
		t.Fatalf("Tags(0) = %v, %v", tags, err)
	}
}

func TestWriterRejectsBadInput(t *testing.T) {
	cases := []struct {
		name         string
		id           int64
		latE7, lonE7 int32
		want         string
	}{
		{"duplicate id", 100, 0, 0, "sorted by id"},
		{"descending id", 99, 0, 0, "sorted by id"},
		{"negative id", -5, 0, 0, "negative"},
		{"latitude out of range", 200, maxLatE7 + 1, 0, "out of range"},
		{"longitude out of range", 200, 0, -maxLonE7 - 1, "out of range"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			writer, err := Create(dir)
			if err != nil {
				t.Fatal(err)
			}
			if err := writer.Add(100, 0, 0, nil); err != nil {
				t.Fatal(err)
			}
			err = writer.Add(test.id, test.latE7, test.lonE7, nil)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("Add error = %v, want one mentioning %q", err, test.want)
			}
			// The failure is permanent and the store must stay unopenable.
			if again := writer.Add(1000, 0, 0, nil); again == nil {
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
}

func TestAddAfterClose(t *testing.T) {
	writer, err := Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := writer.Add(1, 0, 0, nil); !errors.Is(err, ErrWriterClosed) {
		t.Fatalf("Add after Close = %v, want ErrWriterClosed", err)
	}
}

func TestOpenDetectsDamage(t *testing.T) {
	build := func(t *testing.T) string {
		dir := t.TempDir()
		writer, err := Create(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, node := range clusteredNodes(5_000, 3, true) {
			if err := writer.Add(node.id, node.latE7, node.lonE7, node.tags); err != nil {
				t.Fatal(err)
			}
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		return dir
	}

	t.Run("missing meta", func(t *testing.T) {
		dir := build(t)
		os.Remove(filepath.Join(dir, metaFileName))
		if _, err := Open(dir); err == nil || !strings.Contains(err.Error(), "did not finish") {
			t.Fatalf("Open = %v", err)
		}
	})
	for _, name := range []string{dirFileName, lowFileName, coordFileName, tagIndexFileName, tagDataFileName} {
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
	t.Run("rebuild replaces a store", func(t *testing.T) {
		dir := build(t)
		writer, err := Create(dir)
		if err != nil {
			t.Fatal(err)
		}
		// While the rebuild is running the old store must not be openable.
		if _, err := Open(dir); err == nil {
			t.Fatal("Open succeeded during a rebuild")
		}
		writer.Add(7, 1, 1, nil)
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		store, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer store.Close()
		if store.Len() != 1 {
			t.Fatalf("Len = %d, want 1", store.Len())
		}
	})
	t.Run("verify catches a flipped byte", func(t *testing.T) {
		dir := build(t)
		path := filepath.Join(dir, lowFileName)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		data[len(data)/2] ^= 0xFF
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
	})
}

func TestFindDoesNotAllocate(t *testing.T) {
	nodes := clusteredNodes(10_000, 4, false)
	store := buildStore(t, nodes)
	position := 0
	allocations := testing.AllocsPerRun(1000, func() {
		store.Find(nodes[position%len(nodes)].id)
		position += 7919
	})
	if allocations != 0 {
		t.Fatalf("Find allocates %.1f times per call", allocations)
	}
}
