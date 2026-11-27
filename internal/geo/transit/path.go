// Package transit reads what the map says about one bus line.
package transit

import (
	"slices"
	"strings"

	"portfolio/internal/geo/distance"
	"portfolio/internal/geo/features"
	"portfolio/internal/geo/fullscan"
	"portfolio/internal/geo/relstore"
	"portfolio/internal/geo/waystore"
)

// Stretch is a piece of the way a bus line takes: a line with no gap in it.
type Stretch struct {
	Points []waystore.Point
	Meters float64 // the length of the line
}

// Path returns the way a bus line takes, as the map has it, in stretches.
// known is false when no relation with this id is a bus route.
//
// The way of a line is the streets its relation lists as members, in the
// order it lists them. A street that starts where the one before ends goes
// on the same stretch, turned around when it is drawn the other way; one
// that does not starts a new stretch. So a line the map has whole, and in
// order, is one stretch, and each thing the map lacks adds one: a street
// missing from the relation or from the stores, when the streets on either
// side of it do not touch; streets out of order; a roundabout, which is a
// street that ends where it starts and is given whole as a stretch of its
// own. Members that are not the way (the platforms and the stops) are left
// out. A line with no street at all has no stretch.
func Path(stores fullscan.Stores, id int64) (stretches []Stretch, known bool, err error) {
	relation, found, err := stores.Relations.Find(id, nil)
	if err != nil || !found {
		return nil, false, err
	}
	relationTags, err := stores.Relations.Tags(id)
	if err != nil || !features.IsBusRoute(relationTags) {
		return nil, false, err
	}

	var chain []waystore.Point
	streets := 0 // streets in the chain
	flush := func() {
		if len(chain) > 1 {
			stretch := Stretch{Points: chain}
			for i := 1; i < len(chain); i++ {
				stretch.Meters += distance.Meters(chain[i-1].LatE7, chain[i-1].LonE7, chain[i].LatE7, chain[i].LonE7)
			}
			stretches = append(stretches, stretch)
		}
		chain, streets = nil, 0
	}
	for _, member := range relation.Members {
		if member.Type != relstore.MemberWay || strings.HasPrefix(member.Role, "platform") || strings.HasPrefix(member.Role, "stop") {
			continue
		}
		way, found, err := stores.Ways.Find(member.ID, nil)
		if err != nil {
			return nil, true, err
		}
		if !found || len(way.Points) < 2 {
			continue // a street the stores do not have, or one that is a single point
		}
		points := way.Points
		if way.Closed {
			flush()
			chain = append(points, points[0])
			flush()
			continue
		}
		first, last := points[0], points[len(points)-1]
		switch {
		case len(chain) == 0:
			chain = points
		case chain[len(chain)-1] == first:
			chain = append(chain, points[1:]...)
		case chain[len(chain)-1] == last:
			slices.Reverse(points)
			chain = append(chain, points[1:]...)
		// The first street of a stretch may itself be drawn the other
		// way: the second one tells.
		case streets == 1 && chain[0] == first:
			slices.Reverse(chain)
			chain = append(chain, points[1:]...)
		case streets == 1 && chain[0] == last:
			slices.Reverse(chain)
			slices.Reverse(points)
			chain = append(chain, points[1:]...)
		default:
			flush()
			chain = points
		}
		streets++
	}
	flush()
	return stretches, true, nil
}
