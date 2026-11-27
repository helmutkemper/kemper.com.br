package transit

import (
	"bytes"
	"context"
	"math"
	"testing"

	"portfolio/internal/geo/fullscan"
	"portfolio/internal/geo/importer"
	"portfolio/internal/geo/nodestore"
	"portfolio/internal/geo/pbf/pbftest"
	"portfolio/internal/geo/relstore"
	"portfolio/internal/geo/waystore"
)

// The map of the test: eight corners, a hundred metres or so apart, and the
// streets between them, some drawn in the direction a bus takes them and
// some against it.
//
//	n1 ── n2 ── n3        n6 ─ n7
//	             │          ╲ ╱        n9 ── n10 (a platform)
//	            n4           n8
func stores(t *testing.T) fullscan.Stores {
	t.Helper()
	const lat, lon, step = -80_000_000, -349_000_000, 9_000
	at := func(id int64, north, east int32) pbftest.Node {
		return pbftest.Node{ID: id, LatE7: lat + north*step, LonE7: lon + east*step}
	}
	nodes := []pbftest.Node{at(1, 0, 0), at(2, 0, 1), at(3, 0, 2), at(4, -1, 2), at(6, 0, 5), at(7, 0, 6), at(8, -1, 5), at(9, 0, 9), at(10, 0, 10)}
	// Point 10 has the number of a street: a member is told by its kind.
	street := [][2]string{{"highway", "residential"}}
	ways := []pbftest.Way{
		{ID: 10, Refs: []int64{1, 2}, Tags: street},
		{ID: 11, Refs: []int64{3, 2}, Tags: street}, // against the others
		{ID: 12, Refs: []int64{3, 4}, Tags: street},
		{ID: 14, Refs: []int64{6, 7, 8, 6}, Tags: [][2]string{{"highway", "residential"}, {"junction", "roundabout"}}},
		{ID: 16, Refs: []int64{9, 10}, Tags: [][2]string{{"highway", "platform"}}},
		{ID: 17, Refs: []int64{2, 1}, Tags: street}, // the first street again, against
		{ID: 18, Refs: []int64{2, 3}, Tags: street}, // the second, along
		{ID: 19, Refs: []int64{8}, Tags: street},    // a street of one point, far from the others
		{ID: 20, Refs: []int64{1, 4}, Tags: street}, // from the first corner to the last
		{ID: 21, Refs: []int64{4, 1}, Tags: street}, // and back
	}
	way := func(id int64) pbftest.Member { return pbftest.Member{Type: 1, ID: id} }
	bus := [][2]string{{"type", "route"}, {"route", "bus"}}
	relations := []pbftest.Relation{
		{ID: 100, Tags: bus, Members: []pbftest.Member{way(10), way(11), way(12)}},
		{ID: 101, Tags: bus, Members: []pbftest.Member{way(11), way(10)}},
		{ID: 102, Tags: bus, Members: []pbftest.Member{way(10), way(12)}},
		{ID: 103, Tags: bus, Members: []pbftest.Member{way(17), way(18)}},
		{ID: 104, Tags: bus, Members: []pbftest.Member{way(17), way(11)}},
		{ID: 105, Tags: bus, Members: []pbftest.Member{way(10), {Type: 1, ID: 16, Role: "platform"}, {Type: 0, ID: 2, Role: "stop"}, way(999), way(12), {Type: 1, ID: 16, Role: "platform_exit_only"}}},
		{ID: 106, Tags: bus, Members: []pbftest.Member{way(10), way(14), way(12)}},
		{ID: 107, Tags: bus, Members: []pbftest.Member{{Type: 0, ID: 2, Role: "stop"}, {Type: 0, ID: 3, Role: "stop"}}},
		{ID: 108, Tags: [][2]string{{"type", "route"}, {"route", "bicycle"}}, Members: []pbftest.Member{way(10), way(11)}},
		{ID: 109, Tags: [][2]string{{"type", "route_master"}, {"route_master", "bus"}}, Members: []pbftest.Member{{Type: 2, ID: 100}, {Type: 2, ID: 101}}},
		{ID: 110, Tags: bus, Members: []pbftest.Member{way(10), {Type: 0, ID: 2, Role: "stop"}, {Type: 0, ID: 10}, way(11)}},
		{ID: 111, Tags: bus, Members: []pbftest.Member{way(10), way(19), way(999), way(11)}},
		{ID: 112, Tags: bus, Members: []pbftest.Member{way(10), way(18), way(20)}},
		{ID: 113, Tags: bus, Members: []pbftest.Member{way(10), way(18), way(21)}},
	}
	file, err := pbftest.EncodeBytes(nodes, pbftest.Options{Dense: true, Sorted: true, Ways: ways, Relations: relations})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if _, err := importer.Import(context.Background(), bytes.NewReader(file), dir, importer.Options{}); err != nil {
		t.Fatal(err)
	}
	var opened fullscan.Stores
	if opened.Nodes, err = nodestore.Open(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { opened.Nodes.Close() })
	if opened.Ways, err = waystore.Open(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { opened.Ways.Close() })
	if opened.Relations, err = relstore.Open(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { opened.Relations.Close() })
	return opened
}

func TestPath(t *testing.T) {
	held := stores(t)
	const lat, lon, step = -80_000_000, -349_000_000, 9_000
	node := map[int]waystore.Point{}
	for number, place := range map[int][2]int32{1: {0, 0}, 2: {0, 1}, 3: {0, 2}, 4: {-1, 2}, 6: {0, 5}, 7: {0, 6}, 8: {-1, 5}} {
		node[number] = waystore.Point{LatE7: lat + place[0]*step, LonE7: lon + place[1]*step}
	}
	for _, test := range []struct {
		name string
		id   int64
		want [][]int // the corners of each stretch, in order
	}{
		{"three streets end to end, the middle one drawn against the others", 100, [][]int{{1, 2, 3, 4}}},
		{"the same streets the other way", 101, [][]int{{3, 2, 1}}},
		{"a street missing from the relation: a gap", 102, [][]int{{1, 2}, {3, 4}}},
		{"the first street drawn against the way of the bus", 103, [][]int{{1, 2, 3}}},
		{"the first two streets both drawn against it", 104, [][]int{{1, 2, 3}}},
		{"platforms and stops are not the way, and a street the stores lack is a gap", 105, [][]int{{1, 2}, {3, 4}}},
		{"a roundabout is given whole, as a stretch of its own", 106, [][]int{{1, 2}, {6, 7, 8, 6}, {3, 4}}},
		{"a line with stops and no street", 107, nil},
		// A member that is a point is not a street, even when its number
		// is the number of one: point 10 is not street 10.
		{"stops listed between two streets that touch do not part them", 110, [][]int{{1, 2, 3}}},
		{"nor does a street the stores lack, or one of a single point", 111, [][]int{{1, 2, 3}}},
		// A stretch of two streets or more has its direction: a street that
		// touches its start does not turn it around.
		{"a street that starts where the stretch started is another stretch", 112, [][]int{{1, 2, 3}, {1, 4}}},
		{"and so is one that ends there", 113, [][]int{{1, 2, 3}, {4, 1}}},
	} {
		stretches, known, err := Path(held, test.id)
		if err != nil || !known || len(stretches) != len(test.want) {
			t.Errorf("%s: %d stretches, known %v, %v; want %d", test.name, len(stretches), known, err, len(test.want))
			continue
		}
		for i, stretch := range stretches {
			if len(stretch.Points) != len(test.want[i]) {
				t.Errorf("%s: stretch %d has %d points, want %v", test.name, i, len(stretch.Points), test.want[i])
				continue
			}
			for j, point := range stretch.Points {
				if point != node[test.want[i][j]] {
					t.Errorf("%s: stretch %d, point %d is %+v, want corner %d", test.name, i, j, point, test.want[i][j])
				}
			}
			// The corners are 99 or 100 m apart, and the third side of
			// the roundabout is the long one.
			sides := float64(len(stretch.Points) - 1)
			if test.id == 106 && i == 1 {
				sides = 2 + math.Sqrt2
			}
			if (test.id == 112 || test.id == 113) && i == 1 {
				sides = math.Sqrt(5) // from the first corner to the last: two along and one down
			}
			if math.Abs(stretch.Meters-sides*99.7) > sides*1.5 {
				t.Errorf("%s: stretch %d is %.1f m long, with %d points", test.name, i, stretch.Meters, len(stretch.Points))
			}
		}
	}
	// What is not a bus line is not known: a route of another kind, the
	// relation that groups the two directions of a line, and no relation.
	for _, id := range []int64{108, 109, 999, 10, 0, -1} {
		if stretches, known, err := Path(held, id); err != nil || known || stretches != nil {
			t.Errorf("relation %d: known %v, %d stretches, %v", id, known, len(stretches), err)
		}
	}
}
