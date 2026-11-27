package api

import (
	"net/http"
	"strconv"
	"time"
)

// What a request for roads may ask for. The roads of a place are asked for
// all at once by whoever joins them into a net, so the list can be longer
// than the others; the radius is what keeps an answer from being a city.
const (
	maxRoadsRadius = 2_000 // metres
	maxRoads       = 1_000 // roads in one answer
)

// road is a street a car may use, as the map draws it: one line, with one
// name, of one kind. A street of the map is often drawn as several roads,
// one after the other, and one with a lane for each direction as two side
// by side.
//
// Two roads meet where their lines have a point at the same position. That
// can be anywhere along a line, not only at its ends: a road goes on through
// the crossings it has along the way.
type road struct {
	ID   string `json:"id"`
	Name string `json:"name"` // empty for a street without a name

	// What the map says the road is, in the words of OpenStreetMap, one of:
	// motorway, trunk, primary, secondary, tertiary, unclassified,
	// residential, living_street, service, and motorway_link, trunk_link,
	// primary_link, secondary_link, tertiary_link for what leads on and off
	// the first five.
	Kind string `json:"kind"`

	// Where a car may go: "both" ways, only "forward", in the order of the
	// points of the line, or only "backward", against it.
	Direction string `json:"direction"`

	// The whole road, also where it goes beyond the radius that was asked.
	// A road that goes around, as a roundabout does, ends at the point it
	// starts from.
	Line [][2]float64 `json:"line"`
}

// nearRoad is a road and where it is from the point that was asked about.
type nearRoad struct {
	Road    road  `json:"road"`
	Meters  int   `json:"meters"`  // from the point to the road, in a straight line
	Nearest point `json:"nearest"` // the point of the road nearest to it: on the line, not always one of its points
}

// roadsNearby answers GET /v1/roads/nearby: which streets can a car use
// within so many metres of this point? The nearest first, which is the road
// a car put at that point is on.
//
// It is the question of who wants the streets of a place as a net, to move
// along: every road that passes within the radius is in the answer, so the
// crossings inside the circle are all known, and asking again from a point
// further on brings the roads of the next piece, the same roads under the
// same ids where the two circles overlap.
func (s service) roadsNearby(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	params := newQuery(r)
	latE7, lonE7 := params.point("lat", "lon")
	radius := params.whole("radius", defaultRadius, 1, maxRoadsRadius)
	limit := params.whole("limit", defaultLimit, 1, maxRoads)
	skip := params.after("after")
	if wrong := params.done(); wrong != nil {
		fail(w, started, *wrong)
		return
	}

	found, err := s.router.Roads(latE7, lonE7, float64(radius))
	if err != nil {
		broken(w, started, r, err)
		return
	}
	first := min(skip, len(found))
	last := min(first+limit, len(found))
	items := make([]nearRoad, 0, last-first)
	for _, one := range found[first:last] {
		item := nearRoad{
			Road:   road{ID: objectID("way", one.ID), Name: one.Name, Kind: one.Kind, Direction: "both", Line: make([][2]float64, len(one.Points))},
			Meters: whole(one.Meters), Nearest: pointOf(one.Nearest.LatE7, one.Nearest.LonE7),
		}
		switch {
		case !one.Backward:
			item.Road.Direction = "forward"
		case !one.Forward:
			item.Road.Direction = "backward"
		}
		for i, vertex := range one.Points {
			item.Road.Line[i] = [2]float64{sixDecimals(vertex.LonE7), sixDecimals(vertex.LatE7)}
		}
		items = append(items, item)
	}
	var info meta
	if last < len(found) {
		info.Next = strconv.Itoa(last)
	}
	send(w, started, http.StatusOK, info, items)
}
