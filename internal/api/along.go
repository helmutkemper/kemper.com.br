package api

import (
	"net/http"
	"strconv"
	"time"
)

// How far from a line the questions about lines look, in metres.
const (
	defaultLineRadius = 50
	minLineRadius     = 10
	maxLineRadius     = 500
)

// alongPlace is a place near a line, and where it is in relation to it.
type alongPlace struct {
	Place       place  `json:"place"`
	AlongMeters int    `json:"alongMeters"` // of the line before the point of it nearest to the place
	Meters      int    `json:"meters"`      // from the place to that point, in a straight line
	Side        string `json:"side"`        // "left" or "right", for who travels the line
}

// placesAlong answers POST /v1/places/along: what places of these
// categories are within so many metres of this line? In the order they are
// passed by who travels the line.
//
// The line comes in the body, as /v1/routes gives it, and so do the other
// parameters. The endpoint does not know what a route is: the line of a bus,
// a street that will be closed and a track of a telephone are lines too.
func (s service) placesAlong(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	params := newBody(w, r)
	line := params.line("line")
	radius := params.whole("radius", defaultLineRadius, minLineRadius, maxLineRadius)
	wanted := params.categories("categories")
	limit := params.whole("limit", defaultLimit, 1, maxLimit)
	skip := params.after("after")
	if wrong := params.done(); wrong != nil {
		fail(w, started, *wrong)
		return
	}

	found, total, err := s.index.PlacesAlong(line, float64(radius), wanted, skip, limit)
	if err != nil {
		broken(w, started, r, err)
		return
	}
	items := make([]alongPlace, len(found))
	for i, one := range found {
		items[i] = alongPlace{Place: placeOf(one.CategoryPlace), AlongMeters: whole(one.Along), Meters: whole(one.Meters), Side: "right"}
		if one.Left {
			items[i].Side = "left"
		}
	}
	var info meta
	if given := skip + len(found); given < total {
		info.Next = strconv.Itoa(given)
	}
	send(w, started, http.StatusOK, info, items)
}

// corridorArea is the area within so many metres of a line.
type corridorArea struct {
	// The edge of the area, as rings of pairs of longitude and latitude,
	// each ending where it starts: the outside first, then the holes, if
	// the line goes around ground it does not come near. It is the form a
	// polygon has in GeoJSON.
	Area [][][2]float64 `json:"area"`
}

// corridors answers POST /v1/corridors: what is the area within so many
// metres of this line? One item: the area /v1/places/along looks in, to be
// drawn.
func (s service) corridors(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	params := newBody(w, r)
	line := params.line("line")
	radius := params.whole("radius", defaultLineRadius, minLineRadius, maxLineRadius)
	if wrong := params.done(); wrong != nil {
		fail(w, started, *wrong)
		return
	}

	rings := line.Outline(float64(radius))
	item := corridorArea{Area: make([][][2]float64, len(rings))}
	for i, ring := range rings {
		item.Area[i] = make([][2]float64, len(ring))
		for j, point := range ring {
			item.Area[i][j] = [2]float64{sixDecimals(point.LonE7), sixDecimals(point.LatE7)}
		}
	}
	send(w, started, http.StatusOK, meta{}, []corridorArea{item})
}
