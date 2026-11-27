package api

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"time"

	"portfolio/internal/geo/route"
)

// step is a piece of a route along streets of one name.
type step struct {
	Name   string `json:"name"` // empty for a street without a name
	Meters int    `json:"meters"`
}

// way is a route from one point to another.
type way struct {
	Mode    string `json:"mode"`    // how it is travelled: "car"
	Meters  int    `json:"meters"`  // along the streets
	Seconds int    `json:"seconds"` // at the speed of each kind of street, turns included; no traffic, no lights

	// A route starts and ends on a street. These say how far from the
	// street each of the two points asked for is, in a straight line.
	StartMeters int `json:"startMeters"`
	EndMeters   int `json:"endMeters"`

	Steps []step       `json:"steps"` // the streets taken, in order
	Line  [][2]float64 `json:"line"`  // the way to draw: pairs of longitude and latitude, from the start to the end
}

// routes answers GET /v1/routes: what is the way from this point to that
// one? The answer is a list for the day there are alternatives; today it has
// one route.
func (s service) routes(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	params := newQuery(r)
	fromLatE7, fromLonE7 := params.point("from_lat", "from_lon")
	toLatE7, toLonE7 := params.point("to_lat", "to_lon")
	mode := params.oneOf("mode", "car")
	if wrong := params.done(); wrong != nil {
		fail(w, started, *wrong)
		return
	}

	found, err := s.router.Car(fromLatE7, fromLonE7, toLatE7, toLonE7)
	if err != nil {
		if none, known := noRoute(err); known {
			fail(w, started, none)
		} else {
			broken(w, started, r, err)
		}
		return
	}
	item := way{
		Mode: mode, Meters: whole(found.Meters), Seconds: whole(found.Seconds),
		StartMeters: whole(found.StartMeters), EndMeters: whole(found.EndMeters),
		Steps: make([]step, len(found.Streets)), Line: make([][2]float64, len(found.Points)),
	}
	for i, stretch := range found.Streets {
		item.Steps[i] = step{Name: stretch.Name, Meters: whole(stretch.Meters)}
	}
	for i, vertex := range found.Points {
		item.Line[i] = [2]float64{sixDecimals(vertex.LonE7), sixDecimals(vertex.LatE7)}
	}
	send(w, started, http.StatusOK, meta{}, []way{item})
}

// whole rounds a measure to the unit.
func whole(measure float64) int { return int(math.Round(measure)) }

// noRoute turns the reasons the router has for not finding a route into
// what a client is told. The request was right, and there is no answer to
// it: status 422, with a code for each reason.
func noRoute(err error) (problem, bool) {
	none := func(code, format string, args ...any) (problem, bool) {
		return problem{http.StatusUnprocessableEntity, failure{Code: code, Message: fmt.Sprintf(format, args...)}}, true
	}
	const noStreet = "no street a car can use within %d m of the point given by %s"
	switch {
	case errors.Is(err, route.ErrTooFar):
		return none("too_far", "the points are more than %d km apart in a straight line: the router reads one city at a time", route.MaxMeters/1000)
	case errors.Is(err, route.ErrNoStreetAtStart):
		return none("no_street_near_from", noStreet, route.SnapMeters, "from_lat and from_lon")
	case errors.Is(err, route.ErrNoStreetAtEnd):
		return none("no_street_near_to", noStreet, route.SnapMeters, "to_lat and to_lon")
	case errors.Is(err, route.ErrNoRoute):
		return none("no_route", "the streets around the two points do not connect them by car")
	}
	return problem{}, false
}
