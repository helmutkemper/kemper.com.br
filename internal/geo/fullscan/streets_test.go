package fullscan

import (
	"math"
	"math/rand"
	"reflect"
	"testing"

	"portfolio/internal/geo/distance"
	"portfolio/internal/geo/fuzzy"
	"portfolio/internal/geo/pbf/pbftest"
	"portfolio/internal/geo/waystore"
)

const oneDegree = 10_000_000

// way returns a way through the given points, each a pair of latitude and
// longitude in whole coordinate units.
func way(closed bool, pairs ...[2]int32) waystore.Way {
	made := waystore.Way{Closed: closed}
	for _, pair := range pairs {
		made.Points = append(made.Points, waystore.Point{LatE7: pair[0], LonE7: pair[1]})
	}
	return made
}

func TestBoxTouches(t *testing.T) {
	box := Box{South: -10, West: -20, North: 10, East: 20}
	const east, west = 180 * oneDegree, -180 * oneDegree
	// A box 0.2 degree wide across the antimeridian, and the two halves of it.
	across := Box{South: -10, West: east - oneDegree/10, North: 10, East: west + oneDegree/10}
	eastHalf := Box{South: -10, West: east - oneDegree/10, North: 10, East: east}
	westHalf := Box{South: -10, West: west, North: 10, East: west + oneDegree/10}
	for _, test := range []struct {
		name string
		box  Box
		way  waystore.Way
		want bool
	}{
		{"a point inside", box, way(false, [2]int32{0, 0}), true},
		{"a point on the edge", box, way(false, [2]int32{10, 5}), true},
		{"a point on a corner", box, way(false, [2]int32{-10, -20}), true},
		{"a point just north", box, way(false, [2]int32{11, 0}), false},
		{"a point just west", box, way(false, [2]int32{0, -21}), false},
		{"a line inside", box, way(false, [2]int32{-1, -1}, [2]int32{1, 1}), true},
		{"a line from inside to outside", box, way(false, [2]int32{0, 0}, [2]int32{50, 50}), true},
		{"a line across, with no point of its own inside", box, way(false, [2]int32{0, -100}, [2]int32{0, 100}), true},
		{"a line across from south to north", box, way(false, [2]int32{-300, 3}, [2]int32{300, -3}), true},
		{"a line along the edge, outside", box, way(false, [2]int32{11, -100}, [2]int32{11, 100}), false},
		{"a line along the edge, on it", box, way(false, [2]int32{10, -100}, [2]int32{10, 100}), true},
		{"a line east of the box", box, way(false, [2]int32{-5, 21}, [2]int32{5, 30}), false},
		{"a line that passes by a corner", box, way(false, [2]int32{0, 40}, [2]int32{40, 0}), false},
		{"a line that cuts a corner", box, way(false, [2]int32{0, 28}, [2]int32{28, 0}), true},
		{"a line that touches a corner", box, way(false, [2]int32{0, 30}, [2]int32{30, 0}), true},
		{"a line that passes by the other corner", box, way(false, [2]int32{-40, 0}, [2]int32{0, -40}), false},
		{"two lines, the second across", box, way(false, [2]int32{50, 50}, [2]int32{50, 0}, [2]int32{-50, 0}), true},
		{"three points around the box, open", box, way(false, [2]int32{50, -50}, [2]int32{50, 50}, [2]int32{-50, 50}), false},
		{"the same, closed: the last line comes back across", box, way(true, [2]int32{50, -50}, [2]int32{50, 50}, [2]int32{-50, 50}), true},
		{"two points on one side, closed", box, way(true, [2]int32{50, -50}, [2]int32{50, 50}), false},
		{"no point at all", box, way(false), false},

		{"across the antimeridian: a point at 180", across, way(false, [2]int32{0, east}), true},
		{"a point at -180", across, way(false, [2]int32{0, west}), true},
		{"a point on the east side of it", across, way(false, [2]int32{0, west + oneDegree/20}), true},
		{"a point on the west side of it", across, way(false, [2]int32{0, east - oneDegree/20}), true},
		{"a point west of the box", across, way(false, [2]int32{0, east - oneDegree/5}), false},
		{"a point east of the box", across, way(false, [2]int32{0, west + oneDegree/5}), false},
		{"a point on the other side of the Earth", across, way(false, [2]int32{0, 0}), false},
		{"a line over the box, from one side to the other", across, way(false, [2]int32{0, east - oneDegree/2}, [2]int32{0, west + oneDegree/2}), true},
		{"the same line, drawn the other way", across, way(false, [2]int32{0, west + oneDegree/2}, [2]int32{0, east - oneDegree/2}), true},
		{"a line west of it", across, way(false, [2]int32{0, east - oneDegree}, [2]int32{0, east - oneDegree/2}), false},
		{"a line east of it", across, way(false, [2]int32{0, west + oneDegree/2}, [2]int32{0, west + oneDegree}), false},
		{"a line over it, north of it", across, way(false, [2]int32{11, east - oneDegree/2}, [2]int32{11, west + oneDegree/2}), false},
		{"a line that passes by its corner", across, way(false, [2]int32{0, east - oneDegree}, [2]int32{9 * oneDegree / 10, east - oneDegree/10}), false},

		{"a line over the antimeridian and a box that ends there", eastHalf, way(false, [2]int32{0, east - oneDegree/2}, [2]int32{0, west + oneDegree/2}), true},
		{"and a box that starts there", westHalf, way(false, [2]int32{0, east - oneDegree/2}, [2]int32{0, west + oneDegree/2}), true},
		{"the line drawn the other way", westHalf, way(false, [2]int32{0, west + oneDegree/2}, [2]int32{0, east - oneDegree/2}), true},
		{"a line that stops short of the antimeridian", westHalf, way(false, [2]int32{0, east - oneDegree/2}, [2]int32{0, east - 1}), false},
		// From 170 degrees east to 170 west is 20 degrees, over the
		// antimeridian: not 340 degrees, over the rest of the Earth.
		{"a line over the antimeridian and a box at Greenwich", box, way(false, [2]int32{0, 170 * oneDegree}, [2]int32{0, -170 * oneDegree}), false},
		{"a box wider than half the Earth, across the antimeridian", Box{South: -10, West: 170 * oneDegree, North: 10, East: 10 * oneDegree},
			way(false, [2]int32{0, 5 * oneDegree}), true},
		{"the same box, and a line it does not reach", Box{South: -10, West: 170 * oneDegree, North: 10, East: 10 * oneDegree},
			way(false, [2]int32{0, 20 * oneDegree}, [2]int32{0, 160 * oneDegree}), false},
		{"a line that starts at -180 going west, and that box", Box{South: -10, West: 170 * oneDegree, North: 10, East: 10 * oneDegree},
			way(false, [2]int32{0, west}, [2]int32{0, 175 * oneDegree}), true},
		{"a box with its sides the wrong way up", Box{South: 10, West: -20, North: -10, East: 20}, way(false, [2]int32{0, 0}), false},
	} {
		if got := test.box.Touches(test.way); got != test.want {
			t.Errorf("%s: Touches = %v, want %v", test.name, got, test.want)
		}
	}
}

// turnOf tells on which side of the line from a to b the point c is: 1, -1,
// or 0 on the line itself.
func turnOf(a, b, c [2]int64) int {
	switch product := (b[0]-a[0])*(c[1]-a[1]) - (b[1]-a[1])*(c[0]-a[0]); {
	case product > 0:
		return 1
	case product < 0:
		return -1
	}
	return 0
}

// between reports whether c, known to be on the line through a and b, is
// between the two.
func between(a, b, c [2]int64) bool {
	return min(a[0], b[0]) <= c[0] && c[0] <= max(a[0], b[0]) && min(a[1], b[1]) <= c[1] && c[1] <= max(a[1], b[1])
}

// linesMeet reports whether two straight lines have a point in common, the
// way the textbooks do it: each has its ends on opposite sides of the other,
// or an end of one lies on the other.
func linesMeet(a, b, c, d [2]int64) bool {
	one, two, three, four := turnOf(a, b, c), turnOf(a, b, d), turnOf(c, d, a), turnOf(c, d, b)
	if one != two && three != four {
		return true
	}
	return (one == 0 && between(a, b, c)) || (two == 0 && between(a, b, d)) || (three == 0 && between(c, d, a)) || (four == 0 && between(c, d, b))
}

// The box test against geometry done another way: a line has a point in a
// box when one of its ends is inside, or it meets one of the four sides.
func TestBoxTouchesSameAsTheTextbook(t *testing.T) {
	random := rand.New(rand.NewSource(11))
	touching := 0
	const rounds = 200_000
	for round := 0; round < rounds; round++ {
		// Small numbers: lines that graze corners and run along sides are
		// common among them.
		number := func() int64 { return int64(random.Intn(41)) - 20 }
		south, west := number(), number()
		north, east := south+int64(random.Intn(12)), west+int64(random.Intn(12))
		p, q := [2]int64{number(), number()}, [2]int64{number(), number()}

		inside := func(point [2]int64) bool {
			return west <= point[0] && point[0] <= east && south <= point[1] && point[1] <= north
		}
		corners := [][2]int64{{west, south}, {east, south}, {east, north}, {west, north}}
		want := inside(p) || inside(q)
		for i := range corners {
			want = want || linesMeet(p, q, corners[i], corners[(i+1)%4])
		}

		// The same figure anywhere around the Earth, the antimeridian
		// included, has the same answer.
		for _, around := range []int64{0, 180 * oneDegree, -180*oneDegree + 7, 180*oneDegree - 3, int64(random.Intn(360*oneDegree)) - 180*oneDegree} {
			lon := func(x int64) int32 {
				x += around
				for x > 180*oneDegree {
					x -= 360 * oneDegree
				}
				for x < -180*oneDegree {
					x += 360 * oneDegree
				}
				return int32(x)
			}
			box := Box{South: int32(south), West: lon(west), North: int32(north), East: lon(east)}
			if lon(west) == 180*oneDegree && lon(east) == 180*oneDegree && west != east {
				continue
			}
			line := way(false, [2]int32{int32(p[1]), lon(p[0])}, [2]int32{int32(q[1]), lon(q[0])})
			if got := box.Touches(line); got != want {
				t.Fatalf("box %+v and the line %v, moved %d around the Earth: Touches = %v; by the textbook, %v", box, line.Points, around, got, want)
			}
		}
		if want {
			touching++
		}
	}
	if touching < rounds/10 || touching > rounds*9/10 {
		t.Fatalf("%d of %d lines touch their box: too lopsided to prove anything", touching, rounds)
	}
}

func TestJoinWays(t *testing.T) {
	// Corners a hundred metres or so apart, called by a letter.
	corner := func(letter byte) waystore.Point {
		north, east := int32(letter-'A')/4, int32(letter-'A')%4
		return waystore.Point{LatE7: -80_000_000 + north*9_000, LonE7: -349_000_000 + east*9_000}
	}
	piece := func(letters string) waystore.Way {
		made := waystore.Way{}
		if letters == "" || letters == "()" { // a way with no point at all
			return waystore.Way{Closed: letters != ""}
		}
		if letters[0] == '(' { // a way that ends where it starts
			made.Closed, letters = true, letters[1:len(letters)-1]
		}
		for i := range letters {
			made.Points = append(made.Points, corner(letters[i]))
		}
		return made
	}
	for _, test := range []struct {
		name string
		ways []string
		want []string
	}{
		{"nothing", nil, nil},
		{"one way", []string{"AB"}, []string{"AB"}},
		{"three end to end", []string{"AB", "BC", "CD"}, []string{"ABCD"}},
		{"the middle one drawn against the others", []string{"AB", "CB", "CD"}, []string{"ABCD"}},
		{"in no order: a line grows at its start too", []string{"BC", "CD", "AB"}, []string{"ABCD"}},
		{"grows at its start with a way drawn against it", []string{"BC", "BA"}, []string{"ABC"}},
		{"and with one of several points, turned around", []string{"FJ", "FBA"}, []string{"ABFJ"}},
		{"grows at its end with one of several points, turned around", []string{"AB", "JFB"}, []string{"ABFJ"}},
		{"the last given is the middle", []string{"AB", "CD", "BC"}, []string{"ABCD"}},
		{"a way that needs another before it fits", []string{"AB", "CD", "DE", "BC"}, []string{"ABCDE"}},
		{"ways of several points", []string{"ABF", "JF", "JKL"}, []string{"ABFJKL"}},
		{"two lanes that never touch", []string{"AB", "EF", "BC", "FG"}, []string{"ABC", "EFG"}},
		{"three ways from one corner: the first given goes on", []string{"AB", "BC", "BF"}, []string{"ABC", "BF"}},
		{"a roundabout is a line by itself", []string{"AB", "(BCGF)", "BE"}, []string{"ABE", "BCGFB"}},
		{"a roundabout first", []string{"(BCGF)", "AB"}, []string{"BCGFB", "AB"}},
		{"a square made of two ways", []string{"ABC", "CGFA"}, []string{"ABCGFA"}},
		{"the same way twice", []string{"AB", "AB"}, []string{"ABA"}},
		{"a way of one point is left out", []string{"A", "AB", "B"}, []string{"AB"}},
		{"a closed way of one point too", []string{"(A)", "AB"}, []string{"AB"}},
		{"and ways of no point", []string{"", "AB", "", "()", "BC"}, []string{"ABC"}},
	} {
		ways := make([]waystore.Way, len(test.ways))
		for i, letters := range test.ways {
			ways[i] = piece(letters)
		}
		kept := make([]waystore.Way, len(ways))
		for i := range ways {
			kept[i] = waystore.Way{Closed: ways[i].Closed, Points: append([]waystore.Point(nil), ways[i].Points...)}
		}
		lines := JoinWays(ways)
		var got []string
		for _, line := range lines {
			letters := ""
			meters := 0.0
			for i, point := range line.Points {
				for letter := byte('A'); letter <= 'P'; letter++ {
					if corner(letter) == point {
						letters += string(letter)
					}
				}
				if i > 0 {
					meters += pointMeters(line.Points[i-1], point)
				}
			}
			got = append(got, letters)
			if math.Abs(line.Meters-meters) > 1e-6 || meters < 90 {
				t.Errorf("%s: the line %s is said to be %.2f m long; its pieces add up to %.2f m", test.name, letters, line.Meters, meters)
			}
		}
		if !reflect.DeepEqual(got, test.want) {
			t.Errorf("%s: %v became %v, want %v", test.name, test.ways, got, test.want)
		}
		// The ways given are left as they were, and the lines are not made
		// of their memory: writing on a line changes no way.
		for _, line := range lines {
			for i := range line.Points {
				line.Points[i] = waystore.Point{LatE7: 1, LonE7: 1}
			}
		}
		if !reflect.DeepEqual(ways, kept) {
			t.Errorf("%s: JoinWays changed the ways it was given, or gave lines that are pieces of them", test.name)
		}
	}
}

func TestStreetsNamed(t *testing.T) {
	node := func(id int64, north, east float64) pbftest.Node {
		latE7, lonE7 := at(north, east)
		return pbftest.Node{ID: id, LatE7: latE7, LonE7: lonE7}
	}
	// The box of the questions: 500 m to each side of point A.
	south, west := at(-500, -500)
	north, east := at(500, 500)
	box := Box{South: south, West: west, North: north, East: east}

	nodes := []pbftest.Node{
		// Rua da Aurora: four corners from west to east through the box,
		// and a fifth one far to the east.
		node(1, 100, -400), node(2, 100, -100), node(3, 100, 200), node(4, 100, 450), node(5, 100, 3_000), node(6, 100, 3_300),
		// Rua Aurora, a short street south of it.
		node(10, -200, 0), node(11, -200, 100),
		// Rua da Áurea, and a street with no name.
		node(20, -300, 0), node(21, -300, 100), node(22, -350, 0), node(23, -350, 100),
		// A street from far west to far east, with no corner in the box.
		node(30, 300, -4_000), node(31, 300, 4_000),
		// A street outside the box, and the corners of a building.
		node(40, 2_000, 0), node(41, 2_000, 100), node(50, 0, 0), node(51, 0, 30), node(52, 30, 30),
		// A street of one point, and one whose points the file does not have.
		node(60, 50, 50),
	}
	street := func(id int64, name string, refs ...int64) pbftest.Way {
		tags := [][2]string{{"highway", "residential"}}
		if name != "" {
			tags = append(tags, [2]string{"name", name})
		}
		return pbftest.Way{ID: id, Refs: refs, Tags: tags}
	}
	ways := []pbftest.Way{
		street(100, "Rua da Aurora", 2, 3),
		street(101, "Rua da Aurora", 2, 1), // drawn against the others
		street(102, "Rua da Aurora", 3, 4),
		street(103, "Rua da Aurora", 5, 6), // the same name, outside the box
		street(110, "Rua Aurora", 10, 11),
		street(120, "Rua da Áurea", 20, 21),
		street(121, "", 22, 23),
		street(130, "Avenida Aurora Boreal", 30, 31),
		street(140, "Travessa Aurora", 40, 41),
		{ID: 150, Refs: []int64{50, 51, 52, 50}, Tags: [][2]string{{"building", "yes"}, {"name", "Edifício Aurora"}}},
		street(160, "Beco da Aurora", 60),
		street(161, "Vila Aurora", 9_000, 9_001),
		street(170, "RUA DA AURORA", 10, 20), // written another way: another street
		{ID: 180, Refs: []int64{10, 22}, Tags: [][2]string{{"highway", "footway"}, {"name", "Passagem Aurora"}}},
	}
	stores := openStores(t, nodes, ways, nil)

	point := func(id int64) waystore.Point {
		for _, one := range nodes {
			if one.ID == id {
				return waystore.Point{LatE7: one.LatE7, LonE7: one.LonE7}
			}
		}
		t.Fatalf("no node %d", id)
		return waystore.Point{}
	}
	type line []int64
	type found struct {
		name   string
		errors int
		lines  []line
	}
	for _, test := range []struct {
		typed  string
		errors int
		want   []found
	}{
		{"aurora", 0, []found{
			{"Avenida Aurora Boreal", 0, []line{{30, 31}}},
			{"Passagem Aurora", 0, []line{{10, 22}}},
			{"Rua Aurora", 0, []line{{10, 11}}},
			{"RUA DA AURORA", 0, []line{{10, 20}}},
			{"Rua da Aurora", 0, []line{{1, 2, 3, 4}}},
		}},
		{"rua da aurora", 0, []found{
			{"RUA DA AURORA", 0, []line{{10, 20}}},
			{"Rua da Aurora", 0, []line{{1, 2, 3, 4}}},
		}},
		{"rua da auroa", 0, nil},
		{"rua da auroa", 1, []found{
			{"Rua da Áurea", 1, []line{{20, 21}}}, // "auroa" is as near to "aurea" as to "aurora"
			{"RUA DA AURORA", 1, []line{{10, 20}}},
			{"Rua da Aurora", 1, []line{{1, 2, 3, 4}}},
		}},
		{"rua da aurora", 2, []found{
			{"RUA DA AURORA", 0, []line{{10, 20}}},
			{"Rua da Aurora", 0, []line{{1, 2, 3, 4}}},
			{"Rua da Áurea", 2, []line{{20, 21}}},
		}},
		{"boreal", 2, []found{{"Avenida Aurora Boreal", 0, []line{{30, 31}}}}},
		{"travessa", 2, nil}, // outside the box
		{"edificio", 2, nil}, // not a street
		{"beco", 2, nil},     // a single point
		{"vila", 2, nil},     // no point at all
	} {
		query, ok := fuzzy.NewQuery(test.typed, test.errors)
		if !ok {
			t.Fatalf("nothing to look for in %q", test.typed)
		}
		streets, err := StreetsNamed(stores, box, query)
		if err != nil {
			t.Fatal(err)
		}
		var got []found
		for _, one := range streets {
			item := found{name: one.Name, errors: one.Errors}
			for _, joined := range one.Lines {
				var ids line
				meters := 0.0
				for i, at := range joined.Points {
					for _, known := range nodes {
						if point(known.ID) == at {
							ids = append(ids, known.ID)
							break
						}
					}
					if i > 0 {
						meters += pointMeters(joined.Points[i-1], at)
					}
				}
				if math.Abs(joined.Meters-meters) > 1e-6 {
					t.Errorf("%q: a line of %s is said to be %.2f m long; its pieces add up to %.2f m", test.typed, one.Name, joined.Meters, meters)
				}
				item.lines = append(item.lines, ids)
			}
			got = append(got, item)
		}
		if !reflect.DeepEqual(got, test.want) {
			t.Errorf("%q with %d mistakes:\n got %v\nwant %v", test.typed, test.errors, got, test.want)
		}
	}

	// A box somewhere else finds the other piece of the street, and only it.
	south, west = at(0, 2_900)
	north, east = at(200, 3_100)
	query, _ := fuzzy.NewQuery("rua da aurora", 0)
	streets, err := StreetsNamed(stores, Box{South: south, West: west, North: north, East: east}, query)
	if err != nil || len(streets) != 1 || len(streets[0].Lines) != 1 || !reflect.DeepEqual(streets[0].Lines[0].Points, []waystore.Point{point(5), point(6)}) {
		t.Errorf("the piece of the street in another box: %+v, %v", streets, err)
	}
}

// pointMeters is the distance between two points of a way.
func pointMeters(a, b waystore.Point) float64 {
	return distance.Meters(a.LatE7, a.LonE7, b.LatE7, b.LonE7)
}
