package route

import (
	"cmp"
	"math"
	"slices"

	"portfolio/internal/geo/distance"
	"portfolio/internal/geo/features"
	"portfolio/internal/geo/waystore"
)

// Road is a street a car may use, as the map draws it: one line, with one
// name, of one kind, and the directions a car may take along it. It is what
// the router joins into a graph, before the joining.
//
// Two roads meet where their lines have a point at the same position: not
// only at their ends, a road goes on through the crossings it has along the
// way. The roads that pass through a point within the radius asked are all
// in the answer, so what is known of the crossings inside the circle is all
// there is to know.
type Road struct {
	ID   int64  // of the way, in OpenStreetMap
	Name string // empty for a street without one
	Kind string // what the map says it is: one of Kinds

	// Along the order of Points, and against it. At least one is true.
	Forward, Backward bool

	// Points are the whole road, also where it goes on beyond the radius.
	// A road that goes around (a roundabout) ends at the point it starts
	// from.
	Points []waystore.Point

	// Meters is how far the point asked about is from the road, in a
	// straight line to Nearest, the point of the road nearest to it. That
	// point is on the line, and need not be one of Points.
	Meters  float64
	Nearest waystore.Point
}

// Kinds lists the kinds of street a car may use, the values Road.Kind has,
// in the order of the alphabet.
func Kinds() []string {
	kinds := make([]string, 0, len(carSpeeds))
	for kind := range carSpeeds {
		kinds = append(kinds, kind)
	}
	slices.Sort(kinds)
	return kinds
}

// Roads returns the streets a car may use that pass within radius metres of
// a point, the nearest first; two as near as each other, the one with the
// lower ID first.
//
// The streets index gives the ways filed under the cells the circle
// touches, which is more than the circle; each is measured against it,
// straight piece by straight piece.
func (r Router) Roads(latE7, lonE7 int32, radius float64) ([]Road, error) {
	circle := distance.NewCircle(latE7, lonE7, radius)
	var roads []Road
	var points []waystore.Point
	for _, position := range r.Index.Streets(&circle) {
		wayTags, err := r.Stores.Ways.TagsAt(int(position))
		if err != nil {
			return nil, err
		}
		rules, drivable := carStreet(wayTags)
		if !drivable {
			continue
		}
		way, found, err := r.Stores.Ways.At(int(position), points[:0])
		if err != nil {
			return nil, err
		}
		points = way.Points
		if !found || len(way.Points) < 2 {
			continue
		}
		count := len(way.Points)
		if way.Closed {
			count++ // back to the first point
		}

		// The nearest point of the road: the nearest of each of its straight
		// pieces, the first of them when two are as near.
		meters, piece, along := math.Inf(1), 0, 0.0
		for i := 1; i < count; i++ {
			a, b := way.Points[i-1], way.Points[i%len(way.Points)]
			if at, far := circle.Nearest(a.LatE7, a.LonE7, b.LatE7, b.LonE7); far < meters {
				meters, piece, along = far, i, at
			}
		}
		if meters > radius {
			continue
		}
		a, b := way.Points[piece-1], way.Points[piece%len(way.Points)]
		road := Road{
			ID: way.ID, Name: features.Get(wayTags, "name"), Kind: features.Get(wayTags, "highway"),
			Forward: rules.forward, Backward: rules.backward,
			Points: make([]waystore.Point, count), Meters: meters,
			Nearest: waystore.Point{
				LatE7: a.LatE7 + int32(math.Round(along*float64(b.LatE7-a.LatE7))),
				LonE7: a.LonE7 + int32(math.Round(along*float64(int64(b.LonE7)-int64(a.LonE7)))),
			},
		}
		copy(road.Points, way.Points)
		if way.Closed {
			road.Points[count-1] = way.Points[0]
		}
		roads = append(roads, road)
	}
	slices.SortFunc(roads, func(a, b Road) int {
		return cmp.Or(cmp.Compare(a.Meters, b.Meters), cmp.Compare(a.ID, b.ID))
	})
	return roads, nil
}
