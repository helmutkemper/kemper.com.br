package route

import (
	"fmt"
	"math"
	"math/rand"
	"slices"
	"strings"
	"testing"

	"portfolio/internal/geo/distance"
	"portfolio/internal/geo/features"
	"portfolio/internal/geo/pbf/pbftest"
	"portfolio/internal/geo/waystore"
)

// crossing is a few streets around the origin, of every kind that matters
// to who asks for roads:
//
//	way 1  Rua A, both ways, from the origin 400 m east, with a point in the middle
//	way 2  Avenida B, one way northwards, crossing Rua A at its middle point
//	way 3  Rua C, one way against the order it is drawn in, from the north end of B, 400 m east
//	way 4  a roundabout, 600 m north and east of the origin: a way that ends where it starts
//	way 5  a footway, 50 m north of Rua A, the whole length of it
//	way 6  a private road, 30 m south of Rua A
//	way 7  a square drawn as an area, around the middle of Rua A
//	way 8  a building, by the origin
//	way 9  Rua D, 5 km to the east
//	way 10 Rua U, 8 km to the south: out to the east, a step south and back,
//	       the two long sides some 22 m apart
func crossing(t *testing.T) Router {
	t.Helper()
	var nodes []pbftest.Node
	node := func(north, east float64) int64 {
		latE7, lonE7 := at(north, east)
		nodes = append(nodes, pbftest.Node{ID: int64(len(nodes) + 1), LatE7: latE7, LonE7: lonE7})
		return int64(len(nodes))
	}
	a0, a1, a2 := node(0, 0), node(0, 200), node(0, 400)
	b0, b2 := node(-300, 200), node(300, 200)
	c1 := node(300, 600)
	r0, r1, r2, r3 := node(600, 600), node(600, 630), node(630, 630), node(630, 600)
	f0, f1 := node(50, 0), node(50, 400)
	p0, p1 := node(-30, 0), node(-30, 400)
	s0, s1, s2 := node(-10, 190), node(-10, 210), node(10, 200)
	h0, h1, h2 := node(5, 5), node(5, 15), node(15, 10)
	d0, d1 := node(0, 5000), node(100, 5000)
	// The two long sides of Rua U are the same number of units of latitude
	// from the line between them, so that a point on that line is exactly as
	// far from one as from the other.
	u := make([]int64, 4)
	for i, offset := range [][2]int32{{uStep, 0}, {uStep, 100_000}, {-uStep, 100_000}, {-uStep, 0}} {
		latE7, lonE7 := at(-8000, 0)
		nodes = append(nodes, pbftest.Node{ID: int64(len(nodes) + 1), LatE7: latE7 + offset[0], LonE7: lonE7 + offset[1]})
		u[i] = int64(len(nodes))
	}
	tag := func(pairs ...string) [][2]string {
		var list [][2]string
		for i := 0; i+1 < len(pairs); i += 2 {
			list = append(list, [2]string{pairs[i], pairs[i+1]})
		}
		return list
	}
	return router(t, nodes, []pbftest.Way{
		{ID: 1, Refs: []int64{a0, a1, a2}, Tags: tag("highway", "residential", "name", "Rua A")},
		{ID: 2, Refs: []int64{b0, a1, b2}, Tags: tag("highway", "primary", "name", "Avenida B", "oneway", "yes")},
		{ID: 3, Refs: []int64{b2, c1}, Tags: tag("highway", "secondary", "name", "Rua C", "oneway", "-1")},
		{ID: 4, Refs: []int64{r0, r1, r2, r3, r0}, Tags: tag("highway", "tertiary", "junction", "roundabout")},
		{ID: 5, Refs: []int64{f0, f1}, Tags: tag("highway", "footway", "name", "Passeio")},
		{ID: 6, Refs: []int64{p0, p1}, Tags: tag("highway", "service", "access", "private")},
		{ID: 7, Refs: []int64{s0, s1, s2, s0}, Tags: tag("highway", "pedestrian", "area", "yes", "name", "Praça")},
		{ID: 8, Refs: []int64{h0, h1, h2, h0}, Tags: tag("building", "yes", "name", "Casa")},
		{ID: 9, Refs: []int64{d0, d1}, Tags: tag("highway", "residential", "name", "Rua D")},
		{ID: 10, Refs: u, Tags: tag("highway", "residential", "name", "Rua U")},
	})
}

// uStep is how far each long side of Rua U is from the line between the
// two, in units of latitude: some 11 m.
const uStep = 1000

// told writes the roads of an answer in a line: id, name, kind, directions
// and how far, in whole metres.
func told(roads []Road) string {
	var all []string
	for _, road := range roads {
		directions := map[[2]bool]string{{true, true}: "both", {true, false}: "forward", {false, true}: "backward", {false, false}: "NONE"}[[2]bool{road.Forward, road.Backward}]
		all = append(all, fmt.Sprintf("%d %q %s %s %.0fm", road.ID, road.Name, road.Kind, directions, road.Meters))
	}
	return strings.Join(all, ", ")
}

func TestRoads(t *testing.T) {
	r := crossing(t)
	near := func(north, east, radius float64) []Road {
		t.Helper()
		latE7, lonE7 := at(north, east)
		roads, err := r.Roads(latE7, lonE7, radius)
		if err != nil {
			t.Fatal(err)
		}
		return roads
	}
	point := func(north, east float64) waystore.Point {
		latE7, lonE7 := at(north, east)
		return waystore.Point{LatE7: latE7, LonE7: lonE7}
	}
	// apart is how far two positions are from each other, in metres.
	apart := func(a, b waystore.Point) float64 { return distance.Meters(a.LatE7, a.LonE7, b.LatE7, b.LonE7) }

	// From a point 10 m north of Rua A, a quarter of the way along it: the
	// street itself and the avenue that crosses it 100 m to the east, the
	// nearest first. What a car cannot use is not among them, however near:
	// the footway, the private road, the square, the building.
	for _, test := range []struct {
		north, east, radius float64
		want                string
	}{
		{10, 100, 250, `1 "Rua A" residential both 10m, 2 "Avenida B" primary forward 100m`},
		// A little further, the street that leaves from the end of the
		// avenue, which is drawn against the way cars take it.
		{10, 100, 320, `1 "Rua A" residential both 10m, 2 "Avenida B" primary forward 100m, 3 "Rua C" secondary backward 307m`},
		// Short of the avenue by a metre, and reaching it.
		{10, 100, 99, `1 "Rua A" residential both 10m`},
		{10, 100, 101, `1 "Rua A" residential both 10m, 2 "Avenida B" primary forward 100m`},
		// At the crossing the two are as near as can be, and come by their ids.
		{0, 200, 1, `1 "Rua A" residential both 0m, 2 "Avenida B" primary forward 0m`},
		// The roundabout has no name, is one way by what it is, and is
		// measured to its edge: from the middle of it, 15 m.
		{615, 615, 20, `4 "" tertiary forward 15m`},
		// Everything, from the origin, with the street 5 km away last.
		{0, 0, 6000, `1 "Rua A" residential both 0m, 2 "Avenida B" primary forward 200m, 3 "Rua C" secondary backward 361m, 4 "" tertiary forward 849m, 9 "Rua D" residential both 5000m`},
		// Nothing a car can use: by the footway only, and nowhere.
		{50, -40, 39, ``},
		{-2000, -2000, 500, ``},
	} {
		if got := told(near(test.north, test.east, test.radius)); got != test.want {
			t.Errorf("within %.0f m of %.0f m north, %.0f m east:\n got %s\nwant %s", test.radius, test.north, test.east, got, test.want)
		}
	}

	// A road is the whole of it, also the part beyond the radius, in the
	// order it is drawn. The nearest point is on the line, between two of
	// its points here, and the distance is to it.
	roads := near(10, 100, 250)
	if want := []waystore.Point{point(0, 0), point(0, 200), point(0, 400)}; !slices.Equal(roads[0].Points, want) {
		t.Errorf("the points of Rua A: %v, want %v", roads[0].Points, want)
	}
	if want := []waystore.Point{point(-300, 200), point(0, 200), point(300, 200)}; !slices.Equal(roads[1].Points, want) {
		t.Errorf("the points of Avenida B: %v, want %v", roads[1].Points, want)
	}
	if off := apart(roads[0].Nearest, point(0, 100)); off > 0.02 || math.Abs(roads[0].Meters-10) > 0.02 {
		t.Errorf("the nearest point of Rua A is %.3f m from where it should be, and %.3f m away", off, roads[0].Meters)
	}
	if off := apart(roads[1].Nearest, point(10, 200)); off > 0.02 || math.Abs(roads[1].Meters-100) > 0.02 {
		t.Errorf("the nearest point of Avenida B is %.3f m from where it should be, and %.3f m away", off, roads[1].Meters)
	}
	// Past the end of a street, the nearest point is that end.
	if roads = near(40, -30, 60); len(roads) != 1 || roads[0].Nearest != point(0, 0) || math.Abs(roads[0].Meters-50) > 0.02 {
		t.Errorf("past the west end of Rua A: %s, nearest %v", told(roads), roads)
	}

	// A road that goes around ends at the point it starts from, and the
	// piece that closes it counts: from just west of the roundabout, the
	// nearest point is on the side that comes back to the start.
	roads = near(615, 590, 20)
	if len(roads) != 1 {
		t.Fatalf("by the roundabout: %s", told(roads))
	}
	ring := []waystore.Point{point(600, 600), point(600, 630), point(630, 630), point(630, 600), point(600, 600)}
	if !slices.Equal(roads[0].Points, ring) {
		t.Errorf("the points of the roundabout: %v, want %v", roads[0].Points, ring)
	}
	if off := apart(roads[0].Nearest, point(615, 600)); off > 0.02 || math.Abs(roads[0].Meters-10) > 0.02 {
		t.Errorf("the nearest point of the roundabout is %.3f m from where it should be, and %.3f m away", off, roads[0].Meters)
	}

	// Where two pieces of a road are exactly as near, the nearest point is
	// on the one that comes first in the line: the same question has the
	// same answer. Between the two long sides of Rua U, that is the north
	// one, which the road starts with.
	middleLat, westLon := at(-8000, 0)
	roads, err := r.Roads(middleLat, westLon+2000, 30)
	if err != nil {
		t.Fatal(err)
	}
	if len(roads) != 1 || roads[0].ID != 10 || roads[0].Nearest != (waystore.Point{LatE7: middleLat + uStep, LonE7: westLon + 2000}) {
		t.Errorf("between the sides of Rua U: %s, nearest %+v, want the north side, at %d, %d", told(roads), roads[0].Nearest, middleLat+uStep, westLon+2000)
	}
	// It is a tie: the south side is as far, to the last bit.
	north := distance.NewCircle(middleLat, westLon+2000, 30)
	_, toNorth := north.Nearest(middleLat+uStep, westLon, middleLat+uStep, westLon+100_000)
	_, toSouth := north.Nearest(middleLat-uStep, westLon+100_000, middleLat-uStep, westLon)
	if toNorth != toSouth {
		t.Errorf("the two sides of Rua U are not as far from the point between them: %v and %v m; the case above is not the tie it is meant to be", toNorth, toSouth)
	}

	// The points of an answer are its own: changing them does not change
	// the next answer.
	roads = near(615, 590, 20)
	roads[0].Points[0] = waystore.Point{}
	if again := near(615, 590, 20); !slices.Equal(again[0].Points, ring) {
		t.Errorf("an answer was changed through another: %v", again[0].Points)
	}
}

func TestKinds(t *testing.T) {
	kinds := Kinds()
	if len(kinds) != len(carSpeeds) || !slices.IsSorted(kinds) || !slices.Contains(kinds, "residential") || !slices.Contains(kinds, "motorway_link") {
		t.Errorf("kinds: %v", kinds)
	}
	for _, kind := range kinds {
		if _, known := carSpeeds[kind]; !known {
			t.Errorf("%q is not a kind of street a car may use", kind)
		}
	}
}

// TestRoadsAgainstScan compares what Roads finds through the index with what
// reading every way of the store finds, on streets drawn at random.
func TestRoadsAgainstScan(t *testing.T) {
	random := rand.New(rand.NewSource(7))
	// Corners 150 m apart, 41 a side: 6 km across.
	const side, apart = 41, 150.0
	var nodes []pbftest.Node
	for row := 0; row < side; row++ {
		for column := 0; column < side; column++ {
			// Not quite on the grid, so that no two distances are the same.
			latE7, lonE7 := at(float64(row)*apart+random.Float64()*40-3000, float64(column)*apart+random.Float64()*40-3000)
			nodes = append(nodes, pbftest.Node{ID: int64(row*side + column + 1), LatE7: latE7, LonE7: lonE7})
		}
	}
	kinds := [][][2]string{
		{{"highway", "residential"}}, {{"highway", "residential"}, {"name", "Rua"}}, {{"highway", "primary"}, {"oneway", "yes"}},
		{{"highway", "secondary"}, {"oneway", "-1"}}, {{"highway", "service"}}, {{"highway", "motorway"}},
		{{"highway", "footway"}}, {{"highway", "cycleway"}}, {{"highway", "service"}, {"access", "private"}},
		{{"highway", "pedestrian"}, {"area", "yes"}}, {{"building", "yes"}}, {{"highway", "tertiary"}, {"junction", "roundabout"}},
	}
	var ways []pbftest.Way
	for id := int64(1); id <= 900; id++ {
		// A walk of one to six steps from a corner to one next to it.
		row, column := random.Intn(side), random.Intn(side)
		refs := []int64{int64(row*side + column + 1)}
		for steps := 1 + random.Intn(6); steps > 0; steps-- {
			if random.Intn(2) == 0 {
				row = min(max(row+random.Intn(3)-1, 0), side-1)
			} else {
				column = min(max(column+random.Intn(3)-1, 0), side-1)
			}
			if next := int64(row*side + column + 1); next != refs[len(refs)-1] {
				refs = append(refs, next)
			}
		}
		if len(refs) < 2 {
			continue
		}
		// One in ten goes back to where it started.
		if len(refs) > 2 && random.Intn(10) == 0 && refs[0] != refs[len(refs)-1] {
			refs = append(refs, refs[0])
		}
		ways = append(ways, pbftest.Way{ID: id, Refs: refs, Tags: kinds[random.Intn(len(kinds))]})
	}
	r := router(t, nodes, ways)

	total := 0
	for question := 0; question < 300; question++ {
		latE7, lonE7 := at(random.Float64()*7000-3500, random.Float64()*7000-3500)
		radius := []float64{1, 20, 150, 400, 1200, 2000}[random.Intn(6)] * (0.5 + random.Float64())
		found, err := r.Roads(latE7, lonE7, radius)
		if err != nil {
			t.Fatal(err)
		}

		// The same, by reading every way.
		circle := distance.NewCircle(latE7, lonE7, radius)
		type scanned struct {
			id     int64
			meters float64
			points []waystore.Point
			kind   string
		}
		var want []scanned
		err = r.Stores.Ways.Each(func(_ int, way waystore.Way, wayTags []waystore.Tag) bool {
			if _, drivable := carStreet(wayTags); !drivable || len(way.Points) < 2 {
				return true
			}
			points := slices.Clone(way.Points)
			if way.Closed {
				points = append(points, points[0])
			}
			meters := math.Inf(1)
			for i := 1; i < len(points); i++ {
				meters = math.Min(meters, circle.SegmentDistance(points[i-1].LatE7, points[i-1].LonE7, points[i].LatE7, points[i].LonE7))
			}
			if meters <= radius {
				want = append(want, scanned{way.ID, meters, points, features.Get(wayTags, "highway")})
			}
			return true
		})
		if err != nil {
			t.Fatal(err)
		}
		slices.SortFunc(want, func(a, b scanned) int {
			if a.meters != b.meters {
				return map[bool]int{true: -1, false: 1}[a.meters < b.meters]
			}
			return int(a.id - b.id)
		})

		if len(found) != len(want) {
			t.Fatalf("question %d, within %.0f m: %d roads through the index, %d by reading every way", question, radius, len(found), len(want))
		}
		for i, road := range found {
			if road.ID != want[i].id || math.Abs(road.Meters-want[i].meters) > 1e-6 || !slices.Equal(road.Points, want[i].points) || road.Kind != want[i].kind {
				t.Fatalf("question %d, road %d: way %d at %.3f m through the index, way %d at %.3f m by reading every way", question, i, road.ID, road.Meters, want[i].id, want[i].meters)
			}
			// The nearest point is as far as the road is said to be, give or
			// take the rounding of a position (a centimetre).
			if off := math.Abs(circle.Distance(road.Nearest.LatE7, road.Nearest.LonE7) - road.Meters); off > 0.02 {
				t.Fatalf("question %d, way %d: its nearest point is %.3f m off the distance told", question, road.ID, off)
			}
		}
		total += len(found)
	}
	// The questions did find roads, and of every size of answer.
	if total < 3000 {
		t.Errorf("only %d roads in 300 questions: the test asks about too little", total)
	}
}
