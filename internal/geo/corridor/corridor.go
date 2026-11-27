// Package corridor answers what is within so many metres of a line: how far
// from the line a point is, where along it and on which side; and the edge
// of the whole area, to be drawn.
//
// The area is the one drawn around a route to ask what is on the way: every
// point up to the radius away from some point of the line. It is a strip
// along each stretch with a round end at each point of the line.
package corridor

import (
	"portfolio/internal/geo/distance"
	"portfolio/internal/geo/waystore"
)

// Line is a line on the map: straight stretches from each point to the
// next. Stretch i goes from point i to point i+1.
type Line struct {
	points []waystore.Point
	before []float64 // metres of the line before each point
}

// New returns the line through the points, in their order.
func New(points []waystore.Point) Line {
	line := Line{points: points, before: make([]float64, len(points))}
	for i := 1; i < len(points); i++ {
		a, b := points[i-1], points[i]
		line.before[i] = line.before[i-1] + distance.Meters(a.LatE7, a.LonE7, b.LatE7, b.LonE7)
	}
	return line
}

// Points returns the points of the line.
func (l Line) Points() []waystore.Point { return l.points }

// Stretches returns how many stretches the line has: one less than points.
func (l Line) Stretches() int { return max(len(l.points)-1, 0) }

// Meters returns the length of the line.
func (l Line) Meters() float64 {
	if len(l.before) == 0 {
		return 0
	}
	return l.before[len(l.before)-1]
}

// Position is where a point is in relation to a line.
type Position struct {
	Meters float64 // from the point to the point of the line nearest to it
	Along  float64 // metres of the line before that nearest point
	Left   bool    // the point is to the left of who travels the line; false to the right of it, or on it
}

// Measure returns where the centre of a circle is in relation to the line,
// and whether it is within the radius of the circle: without that there is
// no position. A line that passes by the point more than once is measured
// where it comes nearest and, when two passages are equally near, at the
// first.
//
// Only the stretches listed are looked at, in the order given, which has to
// be the order of the line; nil means all of them. A caller that knows
// which stretches can be near the point (an index does) gets the same answer
// with less work.
func (l Line) Measure(circle *distance.Circle, stretches []int32) (best Position, within bool) {
	look := func(i int) {
		a, b := l.points[i], l.points[i+1]
		if !circle.SegmentInBox(a.LatE7, a.LonE7, b.LatE7, b.LonE7) {
			return
		}
		along, meters := circle.Nearest(a.LatE7, a.LonE7, b.LatE7, b.LonE7)
		if meters > circle.Radius() || (within && meters >= best.Meters) {
			return
		}
		best = Position{
			Meters: meters,
			Along:  l.before[i] + along*(l.before[i+1]-l.before[i]),
			Left:   circle.Left(a.LatE7, a.LonE7, b.LatE7, b.LonE7),
		}
		within = true
	}
	if stretches == nil {
		for i := range l.Stretches() {
			look(i)
		}
		return best, within
	}
	for _, i := range stretches {
		look(int(i))
	}
	return best, within
}
