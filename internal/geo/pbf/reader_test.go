package pbf_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/rand"
	"reflect"
	"slices"
	"strings"
	"testing"

	"portfolio/internal/geo/pbf"
	"portfolio/internal/geo/pbf/pbftest"
)

// sampleNodes returns nodes with ascending ids in clustered runs, about one
// in ten carrying tags.
func sampleNodes(count int, seed int64) []pbftest.Node {
	random := rand.New(rand.NewSource(seed))
	nodes := make([]pbftest.Node, 0, count)
	id := int64(1)
	for len(nodes) < count {
		id += int64(1 + random.Intn(500))
		for run := 1 + random.Intn(40); run > 0 && len(nodes) < count; run-- {
			node := pbftest.Node{
				ID:    id,
				LatE7: int32(random.Intn(1_800_000_001) - 900_000_000),
				LonE7: int32(random.Int63n(3_600_000_001) - 1_800_000_000),
			}
			if random.Intn(10) == 0 {
				for t := 1 + random.Intn(3); t > 0; t-- {
					node.Tags = append(node.Tags, [2]string{
						fmt.Sprintf("key%d", random.Intn(20)),
						fmt.Sprintf("válue %d", random.Intn(1000)),
					})
				}
			}
			nodes = append(nodes, node)
			id++
		}
	}
	return nodes
}

// decodeAll reads a whole file back into pbftest.Node values.
func decodeAll(t *testing.T, file []byte, workers int) ([]pbftest.Node, pbf.Stats) {
	t.Helper()
	var decoded []pbftest.Node
	stats, err := pbf.ReadNodes(context.Background(), bytes.NewReader(file), pbf.Options{Workers: workers}, func(node *pbf.Node) error {
		copied := pbftest.Node{ID: node.ID, LatE7: node.LatE7, LonE7: node.LonE7}
		for _, tag := range node.Tags {
			copied.Tags = append(copied.Tags, [2]string{string(tag.Key), string(tag.Value)})
		}
		decoded = append(decoded, copied)
		return nil
	})
	if err != nil {
		t.Fatalf("ReadNodes: %v", err)
	}
	return decoded, stats
}

func TestReadNodesRoundTrip(t *testing.T) {
	nodes := sampleNodes(25_000, 1)
	tagged := uint64(0)
	for _, node := range nodes {
		if len(node.Tags) > 0 {
			tagged++
		}
	}
	for _, dense := range []bool{true, false} {
		for _, compress := range []bool{true, false} {
			for _, workers := range []int{1, 4} {
				name := fmt.Sprintf("dense=%v/zlib=%v/workers=%d", dense, compress, workers)
				t.Run(name, func(t *testing.T) {
					file, err := pbftest.EncodeBytes(nodes, pbftest.Options{Dense: dense, Compress: compress, NodesPerBlock: 700})
					if err != nil {
						t.Fatal(err)
					}
					decoded, stats := decodeAll(t, file, workers)
					if !reflect.DeepEqual(decoded, nodes) {
						t.Fatalf("decoded nodes differ from the encoded ones (%d vs %d nodes)", len(decoded), len(nodes))
					}
					if stats.Nodes != uint64(len(nodes)) || stats.TaggedNodes != tagged || stats.Blocks != 36 {
						t.Fatalf("stats: %+v, want %d nodes, %d tagged, 36 blocks", stats, len(nodes), tagged)
					}
				})
			}
		}
	}
}

func TestGranularityAndOffsets(t *testing.T) {
	// With a granularity of 1000 nanodegrees and non-zero offsets the reader
	// has to scale: lat = (offset + granularity * raw) / 100.
	nodes := []pbftest.Node{
		{ID: 10, LatE7: -80_476_005, LonE7: -348_770_015},
		{ID: 11, LatE7: 899_999_995, LonE7: 1_799_999_985, Tags: [][2]string{{"name", "edge"}}},
		{ID: 12, LatE7: -899_999_995, LonE7: -1_799_999_985},
	}
	options := pbftest.Options{Granularity: 1000, LatOffset: 500, LonOffset: -500}
	for _, dense := range []bool{true, false} {
		options.Dense = dense
		file, err := pbftest.EncodeBytes(nodes, options)
		if err != nil {
			t.Fatal(err)
		}
		if decoded, _ := decodeAll(t, file, 2); !reflect.DeepEqual(decoded, nodes) {
			t.Fatalf("dense=%v: got %+v", dense, decoded)
		}
	}
}

func TestSortedFileStopsBeforeWays(t *testing.T) {
	nodes := sampleNodes(3_000, 2)
	// The bytes after the first way block are not a valid file. A reader that
	// honours the sort declaration never gets far enough to notice.
	file, err := pbftest.EncodeBytes(nodes, pbftest.Options{
		Dense: true, Compress: true, NodesPerBlock: 1000, Sorted: true, WayBlocks: 1,
		Trailer: []byte("this is not a pbf block"),
	})
	if err != nil {
		t.Fatal(err)
	}
	decoded, stats := decodeAll(t, file, 3)
	if !reflect.DeepEqual(decoded, nodes) || !stats.StoppedEarly {
		t.Fatalf("got %d nodes, stopped early: %v", len(decoded), stats.StoppedEarly)
	}
	if !stats.Header.SortedByTypeThenID() || stats.Header.WritingProgram != "pbftest" {
		t.Fatalf("header: %+v", stats.Header)
	}
}

func TestUnsortedFileIsReadToTheEnd(t *testing.T) {
	first := sampleNodes(500, 3)
	second := sampleNodes(500, 4)
	var file bytes.Buffer
	if err := pbftest.Encode(&file, first, pbftest.Options{Dense: true, WayBlocks: 2}); err != nil {
		t.Fatal(err)
	}
	// More nodes after the ways, plus a block type readers must skip.
	file.Write(pbftest.BlobWith("SomethingElse", []byte("ignored"), false))
	tail, err := pbftest.EncodeBytes(second, pbftest.Options{Dense: true})
	if err != nil {
		t.Fatal(err)
	}
	headerOnly, _ := pbftest.EncodeBytes(nil, pbftest.Options{})
	file.Write(tail[len(headerOnly):]) // drop the second file's header block

	decoded, stats := decodeAll(t, file.Bytes(), 2)
	if want := append(append([]pbftest.Node{}, first...), second...); !reflect.DeepEqual(decoded, want) {
		t.Fatalf("got %d nodes, want %d", len(decoded), len(want))
	}
	if stats.StoppedEarly {
		t.Fatal("an unsorted file must not be cut short")
	}
}

func TestInvalidInput(t *testing.T) {
	valid, err := pbftest.EncodeBytes(sampleNodes(2_000, 5), pbftest.Options{Dense: true, Compress: true, NodesPerBlock: 500})
	if err != nil {
		t.Fatal(err)
	}
	historical, _ := pbftest.EncodeBytes(nil, pbftest.Options{RequiredFeatures: []string{"OsmSchema-V0.6", "HistoricalInformation"}})
	corrupted := append([]byte{}, valid...)
	corrupted[len(corrupted)-20] ^= 0xFF // inside the last compressed block

	// A byte changed inside a compressed block is found in one of two ways,
	// by what the changed bytes happen to say: zlib refuses them, or they
	// unpack to more than the block announced. Which one depends on how the
	// block was packed, and that changes from one version of Go to the next.
	cases := []struct {
		name  string
		input []byte
		want  []string // the error mentions one of these
	}{
		{"empty", nil, []string{"empty input"}},
		{"not pbf", []byte("<?xml version='1.0'?><osm></osm>"), []string{"not an .osm.pbf file"}},
		{"truncated", valid[:len(valid)-10], []string{"unexpected EOF"}},
		{"corrupted block", corrupted, []string{"pbf: zlib", "pbf: Blob is larger than its announced size"}},
		{"unsupported feature", historical, []string{"HistoricalInformation"}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			_, err := pbf.ReadNodes(context.Background(), bytes.NewReader(test.input), pbf.Options{Workers: 2}, func(*pbf.Node) error { return nil })
			if err == nil || !slices.ContainsFunc(test.want, func(want string) bool { return strings.Contains(err.Error(), want) }) {
				t.Fatalf("got error %v, want one mentioning one of %q", err, test.want)
			}
		})
	}
}

func TestVisitErrorAndCancellation(t *testing.T) {
	file, err := pbftest.EncodeBytes(sampleNodes(20_000, 6), pbftest.Options{Dense: true, Compress: true, NodesPerBlock: 250})
	if err != nil {
		t.Fatal(err)
	}

	stop := errors.New("stop here")
	seen := 0
	_, err = pbf.ReadNodes(context.Background(), bytes.NewReader(file), pbf.Options{Workers: 4}, func(*pbf.Node) error {
		seen++
		if seen == 1234 {
			return stop
		}
		return nil
	})
	if err != stop || seen != 1234 {
		t.Fatalf("got error %v after %d nodes, want the visitor's error after 1234", err, seen)
	}

	ctx, cancel := context.WithCancel(context.Background())
	seen = 0
	_, err = pbf.ReadNodes(ctx, bytes.NewReader(file), pbf.Options{Workers: 4}, func(*pbf.Node) error {
		seen++
		if seen == 300 {
			cancel()
		}
		return nil
	})
	if !errors.Is(err, context.Canceled) || seen == 20_000 {
		t.Fatalf("got error %v after %d nodes, want context.Canceled before the end", err, seen)
	}
}

// sampleWays returns ways with ascending ids whose references walk through
// the given nodes, the way real ways reference runs of neighbouring ids.
func sampleWays(count int, nodes []pbftest.Node, seed int64) []pbftest.Way {
	random := rand.New(rand.NewSource(seed))
	ways := make([]pbftest.Way, 0, count)
	id := int64(100)
	for len(ways) < count {
		id += int64(1 + random.Intn(50))
		way := pbftest.Way{ID: id}
		start := random.Intn(len(nodes))
		for length := random.Intn(40); length > 0 && start < len(nodes); length-- {
			way.Refs = append(way.Refs, nodes[start].ID)
			start += 1 + random.Intn(3)
		}
		if len(way.Refs) > 2 && random.Intn(3) == 0 {
			way.Refs = append(way.Refs, way.Refs[0]) // closed way
		}
		for t := random.Intn(4); t > 0; t-- {
			way.Tags = append(way.Tags, [2]string{fmt.Sprintf("k%d", random.Intn(15)), fmt.Sprintf("valor %d", random.Intn(300))})
		}
		ways = append(ways, way)
	}
	return ways
}

// collector gathers everything a visitor receives, copying the reused data.
type collector struct {
	nodes     []pbftest.Node
	ways      []pbftest.Way
	relations []pbftest.Relation
}

func (c *collector) node(node *pbf.Node) error {
	copied := pbftest.Node{ID: node.ID, LatE7: node.LatE7, LonE7: node.LonE7}
	for _, tag := range node.Tags {
		copied.Tags = append(copied.Tags, [2]string{string(tag.Key), string(tag.Value)})
	}
	c.nodes = append(c.nodes, copied)
	return nil
}

func (c *collector) way(way *pbf.Way) error {
	copied := pbftest.Way{ID: way.ID, Refs: append([]int64(nil), way.Refs...)}
	for _, tag := range way.Tags {
		copied.Tags = append(copied.Tags, [2]string{string(tag.Key), string(tag.Value)})
	}
	c.ways = append(c.ways, copied)
	return nil
}

func TestReadNodesAndWays(t *testing.T) {
	nodes := sampleNodes(9_000, 7)
	ways := sampleWays(4_000, nodes, 8)
	ways = append(ways, pbftest.Way{ID: ways[len(ways)-1].ID + 1})                               // no refs, no tags
	ways = append(ways, pbftest.Way{ID: ways[len(ways)-1].ID + 1, Refs: []int64{5, 4, 1 << 40}}) // descending and huge refs

	for _, compress := range []bool{true, false} {
		for _, sorted := range []bool{true, false} {
			name := fmt.Sprintf("zlib=%v/sorted=%v", compress, sorted)
			file, err := pbftest.EncodeBytes(nodes, pbftest.Options{
				Dense: true, Compress: compress, Sorted: sorted, NodesPerBlock: 1000,
				Ways: ways, WaysPerBlock: 300,
			})
			if err != nil {
				t.Fatal(err)
			}

			t.Run(name+"/both", func(t *testing.T) {
				var got collector
				stats, err := pbf.Read(context.Background(), bytes.NewReader(file), pbf.Options{Workers: 3}, pbf.Visitor{Node: got.node, Way: got.way})
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(got.nodes, nodes) || !reflect.DeepEqual(got.ways, ways) {
					t.Fatalf("got %d nodes and %d ways, want %d and %d, or their content differs", len(got.nodes), len(got.ways), len(nodes), len(ways))
				}
				if stats.Nodes != uint64(len(nodes)) || stats.Ways != uint64(len(ways)) || stats.StoppedEarly {
					t.Fatalf("stats: %+v", stats)
				}
			})
			t.Run(name+"/ways only", func(t *testing.T) {
				var got collector
				stats, err := pbf.Read(context.Background(), bytes.NewReader(file), pbf.Options{Workers: 3}, pbf.Visitor{Way: got.way})
				if err != nil {
					t.Fatal(err)
				}
				if len(got.nodes) != 0 || !reflect.DeepEqual(got.ways, ways) || stats.Nodes != 0 {
					t.Fatalf("got %d nodes and %d ways (stats %+v)", len(got.nodes), len(got.ways), stats)
				}
			})
			t.Run(name+"/nodes only", func(t *testing.T) {
				var got collector
				stats, err := pbf.Read(context.Background(), bytes.NewReader(file), pbf.Options{Workers: 3}, pbf.Visitor{Node: got.node})
				if err != nil {
					t.Fatal(err)
				}
				// Only a sorted file lets the reader stop at the first way block.
				if !reflect.DeepEqual(got.nodes, nodes) || len(got.ways) != 0 || stats.StoppedEarly != sorted {
					t.Fatalf("got %d nodes, stopped early: %v", len(got.nodes), stats.StoppedEarly)
				}
			})
		}
	}
}

func TestReadNeedsAVisitor(t *testing.T) {
	file, _ := pbftest.EncodeBytes(nil, pbftest.Options{})
	if _, err := pbf.Read(context.Background(), bytes.NewReader(file), pbf.Options{}, pbf.Visitor{}); err == nil {
		t.Fatal("Read accepted a visitor without functions")
	}
}

func TestWayVisitError(t *testing.T) {
	nodes := sampleNodes(500, 9)
	file, err := pbftest.EncodeBytes(nodes, pbftest.Options{Dense: true, Ways: sampleWays(2_000, nodes, 10), WaysPerBlock: 100})
	if err != nil {
		t.Fatal(err)
	}
	stop := errors.New("stop here")
	seen := 0
	_, err = pbf.Read(context.Background(), bytes.NewReader(file), pbf.Options{Workers: 4}, pbf.Visitor{Way: func(*pbf.Way) error {
		seen++
		if seen == 777 {
			return stop
		}
		return nil
	}})
	if err != stop || seen != 777 {
		t.Fatalf("got error %v after %d ways, want the visitor's error after 777", err, seen)
	}
}

// sampleRelations returns relations with ascending ids whose members point at
// the given nodes and ways, plus members that exist nowhere.
func sampleRelations(count int, nodes []pbftest.Node, ways []pbftest.Way, seed int64) []pbftest.Relation {
	random := rand.New(rand.NewSource(seed))
	roles := []string{"", "stop", "platform", "forward", "backward", "outer", "inner", "papel raro"}
	relations := make([]pbftest.Relation, 0, count)
	id := int64(7)
	for len(relations) < count {
		id += int64(1 + random.Intn(90))
		relation := pbftest.Relation{ID: id}
		for n := random.Intn(30); n > 0; n-- {
			member := pbftest.Member{Role: roles[random.Intn(len(roles))]}
			switch random.Intn(10) {
			case 0:
				member.Type, member.ID = 2, int64(1+random.Intn(5000)) // another relation
			case 1, 2, 3:
				member.Type, member.ID = 0, nodes[random.Intn(len(nodes))].ID
			default:
				member.Type, member.ID = 1, ways[random.Intn(len(ways))].ID
			}
			relation.Members = append(relation.Members, member)
		}
		for t := random.Intn(4); t > 0; t-- {
			relation.Tags = append(relation.Tags, [2]string{fmt.Sprintf("rk%d", random.Intn(10)), fmt.Sprintf("linha %d", random.Intn(500))})
		}
		relations = append(relations, relation)
	}
	return relations
}

func (c *collector) relation(relation *pbf.Relation) error {
	copied := pbftest.Relation{ID: relation.ID}
	for _, member := range relation.Members {
		copied.Members = append(copied.Members, pbftest.Member{Type: uint8(member.Type), ID: member.ID, Role: string(member.Role)})
	}
	for _, tag := range relation.Tags {
		copied.Tags = append(copied.Tags, [2]string{string(tag.Key), string(tag.Value)})
	}
	c.relations = append(c.relations, copied)
	return nil
}

func TestReadRelations(t *testing.T) {
	nodes := sampleNodes(3_000, 11)
	ways := sampleWays(1_200, nodes, 12)
	relations := sampleRelations(900, nodes, ways, 13)
	relations = append(relations, pbftest.Relation{ID: relations[len(relations)-1].ID + 1}) // no members, no tags

	for _, sorted := range []bool{true, false} {
		file, err := pbftest.EncodeBytes(nodes, pbftest.Options{
			Dense: true, Compress: true, Sorted: sorted, NodesPerBlock: 800,
			Ways: ways, WaysPerBlock: 250, Relations: relations, RelationsPerBlock: 200,
		})
		if err != nil {
			t.Fatal(err)
		}

		t.Run(fmt.Sprintf("sorted=%v/everything", sorted), func(t *testing.T) {
			var got collector
			stats, err := pbf.Read(context.Background(), bytes.NewReader(file), pbf.Options{Workers: 3},
				pbf.Visitor{Node: got.node, Way: got.way, Relation: got.relation})
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got.nodes, nodes) || !reflect.DeepEqual(got.ways, ways) || !reflect.DeepEqual(got.relations, relations) {
				t.Fatalf("got %d nodes, %d ways, %d relations; want %d, %d, %d, or their content differs",
					len(got.nodes), len(got.ways), len(got.relations), len(nodes), len(ways), len(relations))
			}
			if stats.Relations != uint64(len(relations)) || stats.StoppedEarly {
				t.Fatalf("stats: %+v", stats)
			}
		})
		t.Run(fmt.Sprintf("sorted=%v/relations only", sorted), func(t *testing.T) {
			var got collector
			stats, err := pbf.Read(context.Background(), bytes.NewReader(file), pbf.Options{Workers: 3}, pbf.Visitor{Relation: got.relation})
			if err != nil {
				t.Fatal(err)
			}
			if len(got.nodes)+len(got.ways) != 0 || !reflect.DeepEqual(got.relations, relations) || stats.Nodes+stats.Ways != 0 {
				t.Fatalf("got %d nodes, %d ways, %d relations", len(got.nodes), len(got.ways), len(got.relations))
			}
		})
		t.Run(fmt.Sprintf("sorted=%v/ways only", sorted), func(t *testing.T) {
			var got collector
			stats, err := pbf.Read(context.Background(), bytes.NewReader(file), pbf.Options{Workers: 3}, pbf.Visitor{Way: got.way})
			if err != nil {
				t.Fatal(err)
			}
			// Only a sorted file lets the reader stop at the first relation block.
			if !reflect.DeepEqual(got.ways, ways) || len(got.relations) != 0 || stats.StoppedEarly != sorted {
				t.Fatalf("got %d ways, stopped early: %v", len(got.ways), stats.StoppedEarly)
			}
		})
	}
}
