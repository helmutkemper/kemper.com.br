package fullscan

import (
	"cmp"
	"slices"

	"portfolio/internal/geo/distance"
	"portfolio/internal/geo/features"
	"portfolio/internal/geo/fuzzy"
	"portfolio/internal/geo/tags"
	"portfolio/internal/geo/textfold"
	"portfolio/internal/geo/waystore"
)

// Box is the part of the map between two parallels and two meridians, in
// the unit of the stores. It goes from West eastwards to East: when West is
// east of East, it is a box across the antimeridian.
type Box struct {
	South, West, North, East int32
}

const fullTurn = 3_600_000_000 // 360 degrees

// Touches reports whether a way has a point in the box: one of its own or
// one of the straight lines between them, the edge of the box included.
func (b Box) Touches(way waystore.Way) bool {
	points := way.Points
	if len(points) == 1 {
		return b.crosses(points[0], points[0])
	}
	for i := 1; i < len(points); i++ {
		if b.crosses(points[i-1], points[i]) {
			return true
		}
	}
	return way.Closed && len(points) > 1 && b.crosses(points[len(points)-1], points[0])
}

// crosses reports whether the straight line between two points has a point
// in the box. The line is the one the rest of the code draws: straight in
// latitude and longitude, the short way around the Earth.
func (b Box) crosses(p, q waystore.Point) bool {
	south, north := int64(b.South), int64(b.North)
	py, qy := int64(p.LatE7), int64(q.LatE7)
	if max(py, qy) < south || min(py, qy) > north {
		return false
	}
	west, east := int64(b.West), int64(b.East)
	if east < west {
		east += fullTurn
	}
	px := int64(p.LonE7)
	qx := int64(q.LonE7)
	switch {
	case qx-px > fullTurn/2:
		qx -= fullTurn
	case qx-px < -fullTurn/2:
		qx += fullTurn
	}
	// The same line is at its longitudes and at those a turn away to
	// either side, and the box may be written at any of them. Never
	// farther: the line has an end between -180 and 180 degrees, and a box
	// that reaches beyond 180 holds the 180 that the line, a turn away,
	// passes over.
	for turn := int64(-fullTurn); turn <= fullTurn; turn += fullTurn {
		ax, bx := px+turn, qx+turn
		if max(ax, bx) < west || min(ax, bx) > east {
			continue
		}
		// The line and the box overlap from south to north and from west
		// to east. They still miss each other when the line passes by a
		// corner: the four corners are then on the same side of it. The
		// side is the sign of a product, exact for lines the size of a
		// street and good to a hair's breadth for one that crosses a
		// continent.
		dx, dy := float64(bx-ax), float64(qy-py)
		side := func(x, y int64) float64 { return dx*float64(y-py) - dy*float64(x-ax) }
		one, two, three, four := side(west, south), side(east, south), side(west, north), side(east, north)
		left := one > 0 && two > 0 && three > 0 && four > 0
		right := one < 0 && two < 0 && three < 0 && four < 0
		if !left && !right {
			return true
		}
	}
	return false
}

// StreetLine is a piece of a street: a line with no gap in it.
type StreetLine struct {
	Points []waystore.Point
	Meters float64 // the length of the line
}

// NamedStreet is what the map has under one street name inside a box: the
// ways with that name that pass through the box, put end to end.
type NamedStreet struct {
	Name   string // as the map writes it
	Errors int    // the mistakes between what was typed and the name
	Lines  []StreetLine
}

// StreetsNamed answers, by reading every way of the stores, which streets
// that pass through a box have a name like the one typed, in the order of
// SortStreets. It is the reference the index is checked against.
//
// A street is a way with a highway tag, a name and more than one point. Ways
// with the same name, written the same, are one street: also when they are
// far apart, which inside one box they seldom are.
func StreetsNamed(stores Stores, box Box, query *fuzzy.Query) ([]NamedStreet, error) {
	type street struct {
		errors int
		ways   []waystore.Way
	}
	named := map[string]*street{}
	err := stores.Ways.Each(func(_ int, way waystore.Way, wayTags []tags.Tag) bool {
		name := features.Get(wayTags, "name")
		if len(way.Points) < 2 || !features.IsStreet(wayTags) || name == "" {
			return true
		}
		errors, matched := query.Match(name)
		if !matched || !box.Touches(way) {
			return true
		}
		if named[name] == nil {
			named[name] = &street{errors: errors}
		}
		way.Points = slices.Clone(way.Points) // Each uses its slice again
		named[name].ways = append(named[name].ways, way)
		return true
	})
	if err != nil {
		return nil, err
	}
	found := make([]NamedStreet, 0, len(named))
	for name, one := range named {
		found = append(found, NamedStreet{Name: name, Errors: one.errors, Lines: JoinWays(one.ways)})
	}
	SortStreets(found)
	return found, nil
}

// SortStreets orders streets from the name nearest to what was typed to the
// farthest; those as near as each other by name, as an index of streets
// would: without regard for capitals and accents.
func SortStreets(streets []NamedStreet) {
	folded := make(map[string]string, len(streets))
	for _, street := range streets {
		folded[street.Name] = textfold.Fold(street.Name)
	}
	slices.SortFunc(streets, func(a, b NamedStreet) int {
		return cmp.Or(cmp.Compare(a.Errors, b.Errors), cmp.Compare(folded[a.Name], folded[b.Name]), cmp.Compare(a.Name, b.Name))
	})
}

// JoinWays puts end to end the ways that meet at their ends, and returns
// the lines that result. The map draws a street in pieces, one for each
// stretch between changes (a bridge, a speed limit), in no order and in
// either direction: a street drawn in twelve pieces comes out as one line,
// or as two when it has a lane for each direction.
//
// The ways are taken in the order given. Each one not yet used starts a
// line, which grows at either end with the first unused way that starts or
// ends there, turned around when it is drawn the other way, until none
// does. Where three ways meet, the first given goes on and the other starts
// a line of its own. A way that ends where it starts (a roundabout) is a
// line by itself. Ways of fewer than two points are left out.
func JoinWays(ways []waystore.Way) []StreetLine {
	var lines []StreetLine
	used := make([]bool, len(ways))
	for i, way := range ways {
		if used[i] || len(way.Points) < 2 {
			continue
		}
		used[i] = true
		chain := slices.Clone(way.Points)
		if way.Closed {
			chain = append(chain, chain[0])
		}
		for grown := !way.Closed; grown; {
			grown = false
			for j, next := range ways {
				if used[j] || next.Closed || len(next.Points) < 2 {
					continue
				}
				points := next.Points
				first, last := points[0], points[len(points)-1]
				switch start, end := chain[0], chain[len(chain)-1]; {
				case end == first:
					chain = append(chain, points[1:]...)
				case end == last:
					for k := len(points) - 2; k >= 0; k-- {
						chain = append(chain, points[k])
					}
				case start == last:
					chain = append(slices.Clone(points[:len(points)-1]), chain...)
				case start == first:
					turned := slices.Clone(points[1:])
					slices.Reverse(turned)
					chain = append(turned, chain...)
				default:
					continue
				}
				used[j], grown = true, true
			}
		}
		line := StreetLine{Points: chain}
		for k := 1; k < len(chain); k++ {
			line.Meters += distance.Meters(chain[k-1].LatE7, chain[k-1].LonE7, chain[k].LatE7, chain[k].LonE7)
		}
		lines = append(lines, line)
	}
	return lines
}
