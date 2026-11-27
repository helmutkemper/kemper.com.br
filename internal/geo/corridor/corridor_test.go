package corridor

import (
	"math"
	"math/rand"
	"strings"
	"testing"

	"portfolio/internal/geo/distance"
	"portfolio/internal/geo/waystore"
)

// At 8 degrees south, the latitude of Recife: 89.9 units of latitude are a
// metre, and so are 90.8 of longitude.
const lat0, lon0 = -80_000_000, -349_000_000

func at(metersNorth, metersEast float64) waystore.Point {
	return waystore.Point{LatE7: lat0 + int32(math.Round(metersNorth*89.932)), LonE7: lon0 + int32(math.Round(metersEast*90.816))}
}

func measure(line Line, point waystore.Point, radius float64, stretches []int32) (Position, bool) {
	circle := distance.NewCircle(point.LatE7, point.LonE7, radius)
	return line.Measure(&circle, stretches)
}

func TestMeasure(t *testing.T) {
	// 1 km to the east, then 500 m to the north: a turn to the left.
	line := New([]waystore.Point{at(0, 0), at(0, 1000), at(500, 1000)})
	if line.Stretches() != 2 || math.Abs(line.Meters()-1500) > 2 {
		t.Fatalf("the line: %d stretches, %.1f m", line.Stretches(), line.Meters())
	}
	for _, test := range []struct {
		name          string
		north, east   float64
		within        bool
		meters, along float64
		left          bool
	}{
		{"to the left of the first stretch", 30, 400, true, 30, 400, true},
		{"to the right of it", -30, 400, true, 30, 400, false},
		{"just within", 49, 400, true, 49, 400, true},
		{"just out", 51, 400, false, 0, 0, false},
		{"behind the start, where the end of the strip is round", -20, -40, true, 44.7, 0, false},
		{"behind the start, past the round end", -40, -40, false, 0, 0, false},
		// The corner two rectangles would leave out: outside the turn,
		// 35 m from the point where the line turns.
		{"outside the turn", -25, 1025, true, 35.4, 1000, false},
		{"inside the turn, nearer the second stretch", 40, 980, true, 20, 1040, true},
		{"to the right of the second stretch", 250, 1030, true, 30, 1250, false},
		{"past the end", 540, 1010, true, 41.2, 1500, false},
		{"far from it all", 300, 500, false, 0, 0, false},
	} {
		got, within := measure(line, at(test.north, test.east), 50, nil)
		if within != test.within || (within && (math.Abs(got.Meters-test.meters) > 0.5 || math.Abs(got.Along-test.along) > 2 || got.Left != test.left)) {
			t.Errorf("%s: within %v, %+v; want within %v, %.1f m, %.0f m along, left %v", test.name, within, got, test.within, test.meters, test.along, test.left)
		}
	}

	// A line that goes and comes back the same way passes twice by every
	// place: the first passage is the one told.
	there := New([]waystore.Point{at(0, 0), at(0, 1000), at(0, 0)})
	if got, within := measure(there, at(20, 300), 50, nil); !within || math.Abs(got.Along-300) > 1 || !got.Left {
		t.Errorf("there and back: %+v, within %v", got, within)
	}
	// Two streets side by side, 40 m apart: the one nearer the place counts,
	// though the line passes there later. It comes back going west, with
	// the place, to the south of it, on its left.
	apart := New([]waystore.Point{at(0, 0), at(0, 1000), at(40, 1000), at(40, 0)})
	if got, within := measure(apart, at(30, 300), 50, nil); !within || math.Abs(got.Meters-10) > 0.5 || math.Abs(got.Along-1740) > 3 || !got.Left {
		t.Errorf("side by side: %+v, within %v", got, within)
	}

	// Looking only at the stretches that can be near gives the same answer.
	all, _ := measure(line, at(40, 980), 50, nil)
	some, within := measure(line, at(40, 980), 50, []int32{0, 1})
	if one, _ := measure(line, at(40, 980), 50, []int32{0}); !within || some != all || one == all {
		t.Errorf("stretches: all %+v, both %+v, the first %+v", all, some, one)
	}
	if _, within := measure(New([]waystore.Point{at(0, 0)}), at(0, 0), 50, nil); within {
		t.Error("a line of one point has no stretch to be near")
	}
}

// contains reports whether a point is inside the rings of an outline: inside
// the first and in no hole, which is inside an odd number of them.
func contains(outline [][]waystore.Point, point waystore.Point) bool {
	inside := false
	for _, ring := range outline {
		for i := 0; i+1 < len(ring); i++ {
			a, b := ring[i], ring[i+1]
			if (a.LatE7 > point.LatE7) != (b.LatE7 > point.LatE7) &&
				float64(point.LonE7) < float64(a.LonE7)+float64(point.LatE7-a.LatE7)/float64(b.LatE7-a.LatE7)*float64(b.LonE7-a.LonE7) {
				inside = !inside
			}
		}
	}
	return inside
}

// winding builds a line the way a road goes: short stretches, each turning
// a little from the one before, and now and then a corner.
func winding(random *rand.Rand, stretches int, start waystore.Point, perLat, perLon float64) []waystore.Point {
	points := []waystore.Point{start}
	heading := random.Float64() * 2 * math.Pi
	north, east := 0.0, 0.0
	for range stretches {
		heading += random.NormFloat64() * 0.15
		if random.Intn(25) == 0 {
			heading += math.Pi / 2 * float64(random.Intn(3)-1)
		}
		length := 10 + random.Float64()*40
		north, east = north+length*math.Cos(heading), east+length*math.Sin(heading)
		points = append(points, waystore.Point{LatE7: start.LatE7 + int32(north*perLat), LonE7: start.LonE7 + int32(east*perLon)})
	}
	return points
}

func TestOutlineIsTheEdgeOfWhatMeasureSays(t *testing.T) {
	random := rand.New(rand.NewSource(7))
	block := []waystore.Point{at(0, 0), at(0, 600), at(600, 600), at(600, 0), at(0, 0)}
	lines := []struct {
		name   string
		points []waystore.Point
		rings  int // with a radius of 50 m; 0 when it is not known
	}{
		{"one stretch", []waystore.Point{at(0, 0), at(0, 1000)}, 1},
		{"one point", []waystore.Point{at(0, 0)}, 1},
		{"a point twice", []waystore.Point{at(0, 0), at(0, 0), at(0, 300)}, 1},
		{"a turn", []waystore.Point{at(0, 0), at(0, 1000), at(500, 1000)}, 1},
		{"a sharp turn back", []waystore.Point{at(0, 0), at(0, 1000), at(30, 0)}, 1},
		{"there and back", []waystore.Point{at(0, 0), at(0, 1000), at(0, 0)}, 1},
		{"around a block", block, 2},
		{"a figure of eight", []waystore.Point{at(0, 0), at(600, 600), at(600, 0), at(0, 600), at(0, 0)}, 3},
		{"short stretches in a curve", curve(), 1},
		{"a long diagonal", []waystore.Point{at(0, 0), at(21_000, 13_000)}, 1},
		{"a road", winding(random, 400, at(0, 0), 89.932, 90.816), 0},
		{"another road", winding(random, 400, at(0, 0), 89.932, 90.816), 0},
		{"a road at 60 degrees north", winding(random, 300, waystore.Point{LatE7: 600_000_000, LonE7: 100_000_000}, 89.932, 179.864), 0},
		{"a road across the antimeridian", winding(random, 200, waystore.Point{LatE7: -170_000_000, LonE7: 1_799_950_000}, 89.932, 94.04), 0},
	}
	for _, test := range lines {
		for _, radius := range []float64{10, 50, 200, 500} {
			line := New(test.points)
			outline := line.Outline(radius)
			if len(outline) == 0 {
				t.Errorf("%s, %g m: no outline", test.name, radius)
				continue
			}
			if radius == 50 && test.rings != 0 && len(outline) != test.rings {
				t.Errorf("%s, %g m: %d rings, want %d", test.name, radius, len(outline), test.rings)
			}
			// The measure of a point is taken with a circle wider than the
			// radius, to know how far beyond it the point is.
			far := func(point waystore.Point) float64 {
				if line.Stretches() == 0 {
					return distance.Meters(point.LatE7, point.LonE7, test.points[0].LatE7, test.points[0].LonE7)
				}
				position, within := measure(line, point, 3*radius+100, nil)
				if !within {
					return math.Inf(1)
				}
				return position.Meters
			}
			// Every point of the edge is at the radius from the line, give
			// or take: a corner that points inwards is cut short.
			slack := radius/50 + 0.05
			points, worst := 0, 0.0
			for number, ring := range outline {
				if len(ring) < 4 || ring[0] != ring[len(ring)-1] {
					t.Fatalf("%s, %g m: ring %d is not closed or too short: %d points", test.name, radius, number, len(ring))
				}
				// The outside goes counter-clockwise and a hole clockwise:
				// twice the area inside, with its sign.
				turning := 0.0
				for i := 0; i+1 < len(ring); i++ {
					ax, ay := float64(ring[i].LonE7-ring[0].LonE7), float64(ring[i].LatE7-ring[0].LatE7)
					bx, by := float64(ring[i+1].LonE7-ring[0].LonE7), float64(ring[i+1].LatE7-ring[0].LatE7)
					turning += ax*by - bx*ay
				}
				if !strings.Contains(test.name, "antimeridian") && (turning > 0) != (number == 0) {
					t.Errorf("%s, %g m: ring %d goes the wrong way around", test.name, radius, number)
				}
				points += len(ring)
				for _, point := range ring {
					if off := math.Abs(far(point) - radius); off > worst {
						worst = off
					}
				}
			}
			if worst > radius/10+0.05 {
				t.Errorf("%s, %g m: a point of the edge is %.2f m from where the edge should be", test.name, radius, worst)
			}
			// And what is inside the rings is what Measure says is within
			// the radius, except for a band the width of the slack on the
			// edge itself. (Not for the line across the antimeridian: the
			// test of what is inside a ring, here, does not know that 180
			// degrees east and west are the same place.)
			if strings.Contains(test.name, "antimeridian") {
				continue
			}
			checked := 0
			for range 3000 {
				from := test.points[random.Intn(len(test.points))]
				point := waystore.Point{LatE7: from.LatE7 + int32(random.NormFloat64()*radius*90), LonE7: from.LonE7 + int32(random.NormFloat64()*radius*90)}
				meters := far(point)
				if math.Abs(meters-radius) < slack+radius/16 {
					continue
				}
				checked++
				if inside := contains(outline, point); inside != (meters <= radius) {
					t.Errorf("%s, %g m: a point %.2f m from the line is drawn inside: %v", test.name, radius, meters, inside)
					break
				}
			}
			if checked < 1500 {
				t.Errorf("%s, %g m: only %d points could be checked", test.name, radius, checked)
			}
			if test.name == "one stretch" && points > 60 {
				t.Errorf("%s, %g m: %d points for two straight sides and two round ends", test.name, radius, points)
			}
		}
	}
}

// curve is a quarter of a circle of 80 m, in stretches of 5 m: shorter than
// any radius asked for.
func curve() []waystore.Point {
	var points []waystore.Point
	for step := 0; step <= 25; step++ {
		angle := float64(step) / 25 * math.Pi / 2
		points = append(points, at(80*math.Sin(angle), 80-80*math.Cos(angle)))
	}
	return points
}

// Two parts of a line that run side by side, with ground between them that
// is nearer than the radius to neither: the gap is drawn as a gap, open at
// its end, even when it is so narrow, and so askew to the grid, that the
// squares it passes through have one corner on each part. One ring: no
// piece of the gap is closed off as a hole.
func TestOutlineKeepsANarrowGapOpen(t *testing.T) {
	const radius, gap = 50.0, 6.5
	off := (2*radius + gap) / math.Sqrt2
	line := New([]waystore.Point{at(0, 0), at(700, 700), at(700-off, 700+off), at(-off, off)})
	outline := line.Outline(radius)
	if len(outline) != 1 {
		t.Fatalf("%d rings, want 1", len(outline))
	}
	// The middle of the gap, halfway along it, is out; the lines are in.
	if contains(outline, at(350-off/2, 350+off/2)) || !contains(outline, at(350, 350)) || !contains(outline, at(350-off, 350+off)) {
		t.Error("the gap is not where it should be")
	}
}

func TestOutlineOfNothing(t *testing.T) {
	if New(nil).Outline(50) != nil || New([]waystore.Point{at(0, 0), at(0, 100)}).Outline(0) != nil {
		t.Error("no line or no radius: no outline")
	}
}

func BenchmarkOutline(b *testing.B) {
	// A road of 30 km in 1,200 stretches, and 50 m to each side.
	line := New(winding(rand.New(rand.NewSource(3)), 1200, at(0, 0), 89.932, 90.816))
	b.ReportAllocs()
	points := 0
	b.ResetTimer()             // the road is not what is timed
	for i := 0; i < b.N; i++ { // not b.Loop, which came with Go 1.24: the module says 1.22
		points = 0
		for _, ring := range line.Outline(50) {
			points += len(ring)
		}
	}
	b.ReportMetric(float64(points), "points")
	b.ReportMetric(line.Meters()/1000, "km")
}
