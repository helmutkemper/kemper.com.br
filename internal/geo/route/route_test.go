package route

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand"
	"reflect"
	"testing"

	"portfolio/internal/geo/distance"
	"portfolio/internal/geo/fullscan"
	"portfolio/internal/geo/importer"
	"portfolio/internal/geo/nearby"
	"portfolio/internal/geo/nodestore"
	"portfolio/internal/geo/pbf/pbftest"
	"portfolio/internal/geo/relstore"
	"portfolio/internal/geo/tags"
	"portfolio/internal/geo/waystore"
)

const (
	originLatE7 = -80_631_000
	originLonE7 = -348_711_000
)

// at returns the position the given metres north and east of the origin.
func at(north, east float64) (latE7, lonE7 int32) {
	const metersPerUnit = distance.EarthRadius * math.Pi / 180 / 1e7
	latE7 = originLatE7 + int32(math.Round(north/metersPerUnit))
	lonE7 = originLonE7 + int32(math.Round(east/(metersPerUnit*math.Cos(originLatE7*math.Pi/180/1e7))))
	return latE7, lonE7
}

// router imports a map into a temporary folder and returns a router for it.
func router(t *testing.T, nodes []pbftest.Node, ways []pbftest.Way) Router {
	t.Helper()
	file, err := pbftest.EncodeBytes(nodes, pbftest.Options{Dense: true, Sorted: true, Ways: ways})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if _, err := importer.Import(context.Background(), bytes.NewReader(file), dir, importer.Options{}); err != nil {
		t.Fatal(err)
	}
	var stores fullscan.Stores
	if stores.Nodes, err = nodestore.Open(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stores.Nodes.Close() })
	if stores.Ways, err = waystore.Open(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stores.Ways.Close() })
	if stores.Relations, err = relstore.Open(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stores.Relations.Close() })
	if _, err := nearby.Build(stores, dir); err != nil {
		t.Fatal(err)
	}
	index, err := nearby.Open(dir, stores)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { index.Close() })
	return Router{Stores: stores, Index: index}
}

func TestCarStreet(t *testing.T) {
	list := func(pairs ...string) []tags.Tag {
		var result []tags.Tag
		for i := 0; i+1 < len(pairs); i += 2 {
			result = append(result, tags.Tag{Key: pairs[i], Value: pairs[i+1]})
		}
		return result
	}
	cases := []struct {
		tags              []tags.Tag
		drivable          bool
		kmh               float64
		forward, backward bool
	}{
		{list("highway", "residential"), true, 25, true, true},
		{list("highway", "primary", "oneway", "yes"), true, 50, true, false},
		{list("highway", "primary", "oneway", "-1"), true, 50, false, true},
		{list("highway", "motorway"), true, 90, true, false},
		{list("highway", "motorway", "oneway", "no"), true, 90, true, true},
		{list("highway", "tertiary", "junction", "roundabout"), true, 35, true, false},
		{list("highway", "secondary", "maxspeed", "60"), true, 60, true, true},
		{list("highway", "secondary", "maxspeed", "60 km/h"), true, 60, true, true},
		{list("highway", "secondary", "maxspeed", "40 mph"), true, 40, true, true}, // not km/h: the assumed speed stays
		{list("highway", "secondary", "maxspeed", "signals"), true, 40, true, true},
		{list("highway", "footway"), false, 0, false, false},
		{list("highway", "pedestrian"), false, 0, false, false},
		{list("highway", "service", "access", "private"), false, 0, false, false},
		{list("highway", "residential", "motor_vehicle", "no"), false, 0, false, false},
		{list("highway", "pedestrian", "area", "yes"), false, 0, false, false},
		{list("building", "yes"), false, 0, false, false},
	}
	for _, test := range cases {
		got, drivable := carStreet(test.tags)
		if drivable != test.drivable || (drivable && (math.Abs(got.metersPerSecond*3.6-test.kmh) > 1e-9 || got.forward != test.forward || got.backward != test.backward)) {
			t.Errorf("%v: %+v, drivable %v; want %.0f km/h, forward %v, backward %v, drivable %v",
				test.tags, got, drivable, test.kmh, test.forward, test.backward, test.drivable)
		}
	}
}

// The test town, in metres north and east of the origin:
//
//	4 ----Avenida Norte (one way, to the east, 50 km/h)----> 5 ---------> 6     300 m north
//	|                                                        :            |
//	Rua Oeste                                           (footpath)    Rua Leste
//	|                                                        :            |
//	1 ---------------------Rua Sul (25 km/h)---------------- 2 ---------- 3     0 m
//	0 m                                                    300 m        600 m
//
// and a viaduct from 100 m south to 400 m north, 150 m east, which passes
// over Rua Sul and Avenida Norte without touching them, a yard 20 m south of
// Rua Sul, between 400 and 500 m east, with no way out, and Rua Baixa, which
// goes 200 m south from node 2 and makes it the only junction in town: the
// other corners are bends, where there is nothing to choose.
func town(t *testing.T) Router {
	node := func(id int64, north, east float64) pbftest.Node {
		latE7, lonE7 := at(north, east)
		return pbftest.Node{ID: id, LatE7: latE7, LonE7: lonE7}
	}
	nodes := []pbftest.Node{
		node(1, 0, 0), node(2, 0, 300), node(3, 0, 600),
		node(4, 300, 0), node(5, 300, 300), node(6, 300, 600),
		node(7, -100, 150), node(8, 400, 150),
		node(9, -20, 400), node(10, -20, 500),
		node(11, -200, 300),
	}
	street := func(id int64, name, kind string, refs []int64, more ...[2]string) pbftest.Way {
		return pbftest.Way{ID: id, Refs: refs, Tags: append([][2]string{{"highway", kind}, {"name", name}}, more...)}
	}
	return router(t, nodes, []pbftest.Way{
		street(10, "Rua Sul", "residential", []int64{1, 2, 3}),
		street(11, "Avenida Norte", "primary", []int64{4, 5, 6}, [2]string{"oneway", "yes"}),
		street(12, "Rua Oeste", "residential", []int64{1, 4}),
		street(13, "Travessa", "footway", []int64{2, 5}),
		street(14, "Rua Leste", "residential", []int64{3, 6}),
		street(15, "Viaduto", "primary", []int64{7, 8}),
		street(16, "Pátio", "service", []int64{9, 10}),
		street(17, "Rua Baixa", "residential", []int64{2, 11}),
	})
}

func TestTown(t *testing.T) {
	r := town(t)
	slow, fast := 25/3.6, 50/3.6 // metres per second
	cases := []struct {
		name                string
		fromNorth, fromEast float64
		toNorth, toEast     float64
		meters, seconds     float64
		streets             []string
	}{
		{"along a street, straight through the junction", 0, 0, 0, 600, 600, 600 / slow, []string{"Rua Sul"}},
		{"a turn at the junction costs time", 0, 0, -200, 300, 500, 500/slow + TurnSeconds, []string{"Rua Sul", "Rua Baixa"}},
		{"a route that starts on the junction has not turned there", 0, 300, -200, 300, 200, 200 / slow, []string{"Rua Baixa"}},
		{"with the one-way avenue", 300, 0, 300, 600, 600, 600 / fast, []string{"Avenida Norte"}},
		{"against the one-way avenue: around the block", 300, 600, 300, 0, 1200, 1200 / slow, []string{"Rua Leste", "Rua Sul", "Rua Oeste"}},
		{"the footpath is not for cars", 0, 300, 300, 300, 900, 600/slow + 300/fast, []string{"Rua Sul", "Rua Oeste", "Avenida Norte"}},
		{"from the middle of a block to the middle of a one-way block", 0, 150, 300, 450, 900, 450/slow + 450/fast, []string{"Rua Sul", "Rua Oeste", "Avenida Norte"}},
		{"within one block", 0, 100, 0, 200, 100, 100 / slow, []string{"Rua Sul"}},
		{"within one block of the avenue, with it", 300, 100, 300, 200, 100, 100 / fast, []string{"Avenida Norte"}},
		{"within one block of the avenue, against it", 300, 200, 300, 100, 1700, 500/fast + 1200/slow, []string{"Avenida Norte", "Rua Leste", "Rua Sul", "Rua Oeste", "Avenida Norte"}},
		{"from beside the street", 40, 100, 0, 600, 500, 500 / slow, []string{"Rua Sul"}},
	}
	for _, test := range cases {
		fromLat, fromLon := at(test.fromNorth, test.fromEast)
		toLat, toLon := at(test.toNorth, test.toEast)
		got, err := r.Car(fromLat, fromLon, toLat, toLon)
		if err != nil {
			t.Errorf("%s: %v", test.name, err)
			continue
		}
		var names []string
		for _, stretch := range got.Streets {
			names = append(names, stretch.Name)
		}
		if math.Abs(got.Meters-test.meters) > 1 || math.Abs(got.Seconds-test.seconds) > 0.3 || !reflect.DeepEqual(names, test.streets) {
			t.Errorf("%s: %.1f m in %.1f s by %v; want %.1f m in %.1f s by %v", test.name, got.Meters, got.Seconds, names, test.meters, test.seconds, test.streets)
		}
		// The line starts and ends where the route does, and is as long as
		// the route says.
		first, last := got.Points[0], got.Points[len(got.Points)-1]
		line := 0.0
		for i := 1; i < len(got.Points); i++ {
			line += distance.Meters(got.Points[i-1].LatE7, got.Points[i-1].LonE7, got.Points[i].LatE7, got.Points[i].LonE7)
		}
		if distance.Meters(first.LatE7, first.LonE7, fromLat, fromLon) > got.StartMeters+0.1 || distance.Meters(last.LatE7, last.LonE7, toLat, toLon) > got.EndMeters+0.1 || math.Abs(line-got.Meters) > 0.5 {
			t.Errorf("%s: the line is %.1f m long for a route of %.1f m, or does not start and end at the route's ends", test.name, line, got.Meters)
		}
	}
	if got, _ := r.Car(at2(40, 100, 0, 600)); math.Abs(got.StartMeters-40) > 0.5 || got.EndMeters > 0.5 {
		t.Errorf("a start 40 m from the street is reported %.1f m away, the end %.1f m", got.StartMeters, got.EndMeters)
	}

	// A start in the yard, which leads nowhere: the route starts on the
	// street 20 m away instead, and says so.
	if got, err := r.Car(at2(-20, 450, 0, 0)); err != nil || math.Abs(got.Meters-450) > 1 || math.Abs(got.StartMeters-20) > 0.5 || got.Streets[0].Name != "Rua Sul" {
		t.Errorf("from the yard: %.1f m starting %.1f m away (%v); want 450 m on Rua Sul starting 20 m away", got.Meters, got.StartMeters, err)
	}
	// A start exactly where the viaduct passes over Rua Sul: both are 0 m
	// away, and the one that leads to the destination is taken.
	if got, err := r.Car(at2(0, 150, 0, 600)); err != nil || math.Abs(got.Meters-450) > 1 || got.StartMeters > 0.5 {
		t.Errorf("from under the viaduct: %.1f m starting %.1f m away (%v); want 450 m", got.Meters, got.StartMeters, err)
	}

	// The viaduct crosses two streets but joins neither.
	if _, err := r.Car(at2(150, 150, 0, 600)); !errors.Is(err, ErrNoRoute) {
		t.Errorf("from the viaduct to the street under it: %v, want ErrNoRoute", err)
	}
	if _, err := r.Car(at2(0, 0, 5_000, 0)); !errors.Is(err, ErrNoStreet) || !errors.Is(err, ErrNoStreetAtEnd) || errors.Is(err, ErrNoStreetAtStart) {
		t.Errorf("to a place with no street: %v, want ErrNoStreet, at the end", err)
	}
	if _, err := r.Car(at2(5_000, 0, 0, 0)); !errors.Is(err, ErrNoStreet) || !errors.Is(err, ErrNoStreetAtStart) || errors.Is(err, ErrNoStreetAtEnd) {
		t.Errorf("from a place with no street: %v, want ErrNoStreet, at the start", err)
	}
	if _, err := r.Car(at2(5_000, 0, 5_000, 300)); !errors.Is(err, ErrNoStreetAtStart) {
		t.Errorf("between two places with no street: %v, want the start named first", err)
	}
	if _, err := r.Car(at2(0, 0, 70_000, 0)); !errors.Is(err, ErrTooFar) {
		t.Errorf("to a place 70 km away: %v, want ErrTooFar", err)
	}
}

func at2(fromNorth, fromEast, toNorth, toEast float64) (int32, int32, int32, int32) {
	fromLat, fromLon := at(fromNorth, fromEast)
	toLat, toLon := at(toNorth, toEast)
	return fromLat, fromLon, toLat, toLon
}

// TestAgainstBellmanFord builds random towns and compares every route with
// the answer of a different algorithm working on a different view of the
// map: Bellman-Ford over streets joined by the ids of their nodes, where the
// router joins them by position.
func TestAgainstBellmanFord(t *testing.T) {
	kinds := []string{"residential", "residential", "tertiary", "primary", "service", "footway"}
	for seed := int64(1); seed <= 6; seed++ {
		random := rand.New(rand.NewSource(seed))
		const side = 8
		var nodes []pbftest.Node
		position := map[int64]waystore.Point{}
		for row := 0; row < side; row++ {
			for column := 0; column < side; column++ {
				latE7, lonE7 := at(float64(row)*130+float64(random.Intn(60)), float64(column)*130+float64(random.Intn(60)))
				id := int64(row*side + column + 1)
				nodes = append(nodes, pbftest.Node{ID: id, LatE7: latE7, LonE7: lonE7})
				position[id] = waystore.Point{LatE7: latE7, LonE7: lonE7}
			}
		}
		var ways []pbftest.Way
		for i := 0; i < 45; i++ {
			way := pbftest.Way{ID: int64(100 + i), Tags: [][2]string{{"highway", kinds[random.Intn(len(kinds))]}}}
			row, column := random.Intn(side), random.Intn(side)
			for steps := 1 + random.Intn(7); steps >= 0; steps-- {
				way.Refs = append(way.Refs, int64(row*side+column+1))
				if random.Intn(8) == 0 { // a long straight piece that crosses other streets without meeting them
					row, column = random.Intn(side), random.Intn(side)
				} else if random.Intn(2) == 0 {
					row = min(max(row+random.Intn(3)-1, 0), side-1)
				} else {
					column = min(max(column+random.Intn(3)-1, 0), side-1)
				}
			}
			switch random.Intn(10) {
			case 0, 1, 2:
				way.Tags = append(way.Tags, [2]string{"oneway", "yes"})
			case 3:
				way.Tags = append(way.Tags, [2]string{"oneway", "-1"})
			case 4:
				way.Tags = append(way.Tags, [2]string{"maxspeed", fmt.Sprint(20 + 10*random.Intn(6))})
			}
			ways = append(ways, way)
		}
		r := router(t, nodes, ways)

		// The other view of the map: arcs between node ids, each on a segment
		// known by a number, and how many segments meet at each node.
		type idArc struct {
			from, to    int64
			seconds     float64
			segment     int
			east, north float64
		}
		var arcs []idArc
		leaving := map[int64][]int{}
		meeting := map[int64]int{}
		segments := 0
		for _, way := range ways {
			var list []tags.Tag
			for _, pair := range way.Tags {
				list = append(list, tags.Tag{Key: pair[0], Value: pair[1]})
			}
			rules, drivable := carStreet(list)
			if !drivable {
				continue
			}
			for i := 1; i < len(way.Refs); i++ {
				a, b := way.Refs[i-1], way.Refs[i]
				if a == b {
					continue
				}
				pa, pb := position[a], position[b]
				seconds := distance.Meters(pa.LatE7, pa.LonE7, pb.LatE7, pb.LonE7) / rules.metersPerSecond
				north := float64(pb.LatE7 - pa.LatE7)
				east := float64(pb.LonE7-pa.LonE7) * math.Cos(float64(pa.LatE7+pb.LatE7)/2*math.Pi/180/1e7)
				length := math.Hypot(east, north)
				east, north = east/length, north/length
				segments++
				meeting[a]++
				meeting[b]++
				if rules.forward {
					leaving[a] = append(leaving[a], len(arcs))
					arcs = append(arcs, idArc{a, b, seconds, segments, east, north})
				}
				if rules.backward {
					leaving[b] = append(leaving[b], len(arcs))
					arcs = append(arcs, idArc{b, a, seconds, segments, -east, -north})
				}
			}
		}
		turn := func(arriving, next idArc) float64 {
			switch {
			case arriving.segment == next.segment:
				return 30
			case meeting[arriving.to] < 3:
				return 0
			case arriving.east*next.east+arriving.north*next.north > math.Cos(math.Pi/4):
				return 0
			}
			return 6
		}
		var stops []int64
		for id := int64(1); id <= side*side; id++ {
			if meeting[id] > 0 {
				stops = append(stops, id)
			}
		}

		reached, unreached, turned := 0, 0, 0
		for trial := 0; trial < 60; trial++ {
			from, to := stops[random.Intn(len(stops))], stops[random.Intn(len(stops))]
			if from == to {
				continue
			}
			// Bellman-Ford on the arcs: the best time to finish each one.
			best := make([]float64, len(arcs))
			for i, arc := range arcs {
				best[i] = math.Inf(1)
				if arc.from == from {
					best[i] = arc.seconds
				}
			}
			for changed := true; changed; {
				changed = false
				for i, arc := range arcs {
					if math.IsInf(best[i], 1) {
						continue
					}
					for _, next := range leaving[arc.to] {
						if seconds := best[i] + turn(arc, arcs[next]) + arcs[next].seconds; seconds < best[next]-1e-12 {
							best[next], changed = seconds, true
						}
					}
				}
			}
			want := math.Inf(1)
			for i, arc := range arcs {
				if arc.to == to {
					want = math.Min(want, best[i])
				}
			}
			connected := !math.IsInf(want, 1)

			got, err := r.Car(position[from].LatE7, position[from].LonE7, position[to].LatE7, position[to].LonE7)
			switch {
			// Where the streets of a node lead nowhere, the router may still
			// find a route from another street close by; it then says how
			// far from the points asked for the route starts or ends.
			case !connected && (errors.Is(err, ErrNoRoute) || (err == nil && got.StartMeters+got.EndMeters > 0.01)):
				unreached++
			case connected && err == nil && math.Abs(got.Seconds-want) <= 1e-6*want+1e-9 && got.StartMeters < 0.01 && got.EndMeters < 0.01:
				reached++
				turned += got.Turns
			default:
				t.Fatalf("town %d, from node %d to node %d: router %.6f s with %d turns (%v), Bellman-Ford %.6f s (connected: %v)", seed, from, to, got.Seconds, got.Turns, err, want, connected)
			}
		}
		if turned == 0 {
			t.Fatalf("town %d: no route had a turn that was charged for", seed)
		}
		if reached < 10 || unreached == 0 {
			t.Logf("town %d: %d routes equal, %d pairs not connected in both", seed, reached, unreached)
		}
		if reached < 10 {
			t.Fatalf("town %d: only %d routes compared", seed, reached)
		}
	}
}

// TestStaysOnItsCarriageway draws what a street in Recife showed: an avenue
// with two carriageways going north, 20 m apart, joined half-way by a cross
// street, where only the one on the right goes on to the destination. The
// one on the left is a little faster, so that crossing over half-way saves a
// tenth of a second, and a router for which turning is free does just that.
func TestStaysOnItsCarriageway(t *testing.T) {
	node := func(id int64, north, east float64) pbftest.Node {
		latE7, lonE7 := at(north, east)
		return pbftest.Node{ID: id, LatE7: latE7, LonE7: lonE7}
	}
	nodes := []pbftest.Node{
		node(1, 0, 0),
		node(10, 50, -10), node(11, 300, -10), node(12, 600, -10), // left carriageway
		node(20, 50, 10), node(21, 300, 10), node(22, 600, 10), node(23, 700, 10), // right carriageway
	}
	way := func(id int64, name, kind string, refs []int64, more ...[2]string) pbftest.Way {
		return pbftest.Way{ID: id, Refs: refs, Tags: append([][2]string{{"highway", kind}, {"name", name}}, more...)}
	}
	oneWay := [2]string{"oneway", "yes"}
	left := way(2, "Pista esquerda", "primary", []int64{10, 11, 12}, oneWay, [2]string{"maxspeed", "60"})
	right := way(3, "Pista direita", "primary", []int64{20, 21, 22, 23}, oneWay)
	cross := way(4, "Travessa", "residential", []int64{11, 21})
	toLeft := way(5, "Entrada esquerda", "residential", []int64{1, 10})
	toRight := way(6, "Entrada direita", "residential", []int64{1, 20})
	names := func(found Result) []string {
		var list []string
		for _, stretch := range found.Streets {
			list = append(list, stretch.Name)
		}
		return list
	}
	fromLat, fromLon, toLat, toLon := at2(0, 0, 700, 10)

	// With both entries open, the route takes the right carriageway from the
	// start and never turns.
	found, err := router(t, nodes, []pbftest.Way{left, right, cross, toLeft, toRight}).Car(fromLat, fromLon, toLat, toLon)
	if err != nil || found.Turns != 0 || !reflect.DeepEqual(names(found), []string{"Entrada direita", "Pista direita"}) {
		t.Errorf("both entries open: %v with %d turns in %.2f s (%v); want the right carriageway all the way", names(found), found.Turns, found.Seconds, err)
	}
	straight := found.Seconds

	// With only the left entry, crossing over is the only way, and its two
	// turns are paid for. Without them it would have been the faster route.
	found, err = router(t, nodes, []pbftest.Way{left, right, cross, toLeft}).Car(fromLat, fromLon, toLat, toLon)
	if err != nil || found.Turns != 2 || !reflect.DeepEqual(names(found), []string{"Entrada esquerda", "Pista esquerda", "Travessa", "Pista direita"}) {
		t.Errorf("left entry only: %v with %d turns (%v); want to cross over at the cross street", names(found), found.Turns, err)
	}
	if saved := straight - (found.Seconds - 2*TurnSeconds); saved <= 0 || saved > 1 {
		t.Errorf("the map of this test is wrong: crossing over should be a fraction of a second faster when turns are free, and is %.3f s faster", saved)
	}
}

// TestTurnCost pins the rule for each kind of step from one piece of street
// to the next.
func TestTurnCost(t *testing.T) {
	g := &graph{streets: []uint8{2, 3, 1}} // node 0 is a bend, node 1 a junction, node 2 a dead end
	north := arc{segment: 0, meters: 100, north: 1}
	alsoNorth := arc{segment: 1, meters: 100, north: 1}
	slightlyRight := arc{segment: 1, meters: 100, east: 0.5, north: 0.866} // 30 degrees
	east := arc{segment: 1, meters: 100, east: 1}
	back := arc{segment: 0, meters: 100, north: -1}
	otherWayBack := arc{segment: 1, meters: 100, north: -1}
	walk := arc{segment: -1, way: walking, meters: 30}
	corner := arc{segment: 1, meters: 0, east: 1}
	at := func(node int32, arriving arc) *arc { arriving.to = node; return &arriving }
	cases := []struct {
		name     string
		arriving *arc
		leaving  arc
		want     float64
	}{
		{"straight on at a junction", at(1, north), alsoNorth, 0},
		{"a slight change of direction at a junction", at(1, north), slightlyRight, 0},
		{"a turn at a junction", at(1, north), east, TurnSeconds},
		{"the same turn at a bend", at(0, north), east, 0},
		{"back along the same piece of street", at(1, north), back, UTurnSeconds},
		{"back along the same piece at a dead end", at(2, north), back, UTurnSeconds},
		{"back by another street at a junction", at(1, north), otherWayBack, TurnSeconds},
		{"from the walk to the street", at(1, walk), east, 0},
		{"from the street to the walk", at(1, north), walk, 0},
		{"a route that starts on the corner", at(1, corner), north, 0},
	}
	for _, test := range cases {
		if got := g.turn(test.arriving, &test.leaving); got != test.want {
			t.Errorf("%s: %g s, want %g s", test.name, got, test.want)
		}
	}
}
