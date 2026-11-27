package api

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"portfolio/internal/geo/features"
	"portfolio/internal/geo/fullscan"
	"portfolio/internal/geo/transit"
	"portfolio/internal/geo/waystore"
)

// The radius of the questions about buses, in metres. It is smaller than
// the one of places: a line is counted when any of its streets passes within
// the radius, and the streets to look at grow with its square.
const (
	defaultTransitRadius = 200
	maxTransitRadius     = 2000
)

// stop is a bus stop, the same in every endpoint.
type stop struct {
	ID   string `json:"id"`
	Name string `json:"name"` // empty when the map has no name for it
	At   point  `json:"at"`
}

// transitLine is a bus line in one direction of travel, the same in every
// endpoint: a route relation of OpenStreetMap, where a line that goes and
// comes back is usually two.
type transitLine struct {
	ID      string `json:"id"`      // "r" and the number of the relation
	Ref     string `json:"ref"`     // what riders call it: "042"
	Name    string `json:"name"`    // the name the map has, or where it starts and ends
	Network string `json:"network"` // the network it belongs to, or who runs it
}

// objectID writes the identifier of a node or way of OpenStreetMap.
func objectID(object string, id int64) string {
	prefix := "n"
	if object == "way" {
		prefix = "w"
	}
	return prefix + strconv.FormatInt(id, 10)
}

// lineOf converts a bus route found in the index.
func lineOf(found fullscan.Route) transitLine {
	name := found.Name
	if name == "" && (found.From != "" || found.To != "") {
		name = found.From + " - " + found.To
	}
	network := found.Network
	if network == "" {
		network = found.Operator
	}
	return transitLine{ID: "r" + strconv.FormatInt(found.ID, 10), Ref: found.Ref, Name: name, Network: network}
}

// page cuts, from a whole list, the part a request asked for: what comes
// after the first skip items, limit of them at most. next is what to ask
// with to get the rest, empty when the list ends here.
func page[T any](all []T, skip, limit int) (part []T, next string) {
	if skip >= len(all) {
		return nil, ""
	}
	end := min(skip+limit, len(all))
	if end < len(all) {
		next = strconv.Itoa(end)
	}
	return all[skip:end], next
}

// nearStop is a bus stop and how far it is from the point that was asked
// about, in a straight line.
type nearStop struct {
	Stop   stop `json:"stop"`
	Meters int  `json:"meters"`
}

// stopsNearby answers GET /v1/transit/stops/nearby: what bus stops are
// within so many metres of this point? Nearest first.
func (s service) stopsNearby(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	params := newQuery(r)
	latE7, lonE7 := params.point("lat", "lon")
	radius := params.whole("radius", defaultTransitRadius, 1, maxTransitRadius)
	limit := params.whole("limit", defaultLimit, 1, maxLimit)
	skip := params.after("after")
	if wrong := params.done(); wrong != nil {
		fail(w, started, *wrong)
		return
	}

	found, err := s.index.Stops(latE7, lonE7, float64(radius))
	if err != nil {
		broken(w, started, r, err)
		return
	}
	part, next := page(found, skip, limit)
	items := make([]nearStop, len(part))
	for i, one := range part {
		items[i] = nearStop{
			Stop:   stop{ID: objectID(one.Object, one.ID), Name: features.Get(one.Tags, "name"), At: pointOf(one.LatE7, one.LonE7)},
			Meters: whole(one.Meters),
		}
	}
	send(w, started, http.StatusOK, meta{Next: next}, items)
}

// linesNearby answers GET /v1/transit/lines/nearby: what bus lines pass
// within so many metres of this point? In the order of their numbers.
func (s service) linesNearby(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	params := newQuery(r)
	latE7, lonE7 := params.point("lat", "lon")
	radius := params.whole("radius", defaultTransitRadius, 1, maxTransitRadius)
	limit := params.whole("limit", defaultLimit, 1, maxLimit)
	skip := params.after("after")
	if wrong := params.done(); wrong != nil {
		fail(w, started, *wrong)
		return
	}

	found, err := s.index.Lines(latE7, lonE7, float64(radius))
	if err != nil {
		broken(w, started, r, err)
		return
	}
	part, next := page(found, skip, limit)
	items := make([]transitLine, len(part))
	for i, one := range part {
		items[i] = lineOf(one)
	}
	send(w, started, http.StatusOK, meta{Next: next}, items)
}

// connection is a bus line that passes by two points, and which way a rider
// can take it between them.
type connection struct {
	TransitLine transitLine `json:"transitLine"`

	// "forth": the bus passes by the first point and later by the second.
	// "back": by the second and later by the first. "both": it does both,
	// as a circular line, or the map does not let the two be told apart.
	Direction string `json:"direction"`
}

// connections answers GET /v1/transit/connections: what bus lines link
// these two points with no change of bus? A line links them when it passes
// within the radius of both.
func (s service) connections(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	params := newQuery(r)
	fromLatE7, fromLonE7 := params.point("from_lat", "from_lon")
	toLatE7, toLonE7 := params.point("to_lat", "to_lon")
	radius := params.whole("radius", defaultTransitRadius, 1, maxTransitRadius)
	limit := params.whole("limit", defaultLimit, 1, maxLimit)
	skip := params.after("after")
	if wrong := params.done(); wrong != nil {
		fail(w, started, *wrong)
		return
	}

	first, err := s.index.Lines(fromLatE7, fromLonE7, float64(radius))
	if err != nil {
		broken(w, started, r, err)
		return
	}
	second, err := s.index.Lines(toLatE7, toLonE7, float64(radius))
	if err != nil {
		broken(w, started, r, err)
		return
	}
	part, next := page(fullscan.Between(first, second), skip, limit)
	items := make([]connection, len(part))
	for i, trip := range part {
		items[i] = connection{TransitLine: lineOf(trip.Route), Direction: "back"}
		switch {
		case trip.Forth && trip.Back:
			items[i].Direction = "both"
		case trip.Forth:
			items[i].Direction = "forth"
		}
	}
	send(w, started, http.StatusOK, meta{Next: next}, items)
}

// stretch is a piece of something drawn on the map in pieces (the way of a
// bus line, a street): a line with no gap in it.
type stretch struct {
	Meters int          `json:"meters"` // the length of the line
	Line   [][2]float64 `json:"line"`
}

// stretchOf converts a line of the stores and its length.
func stretchOf(points []waystore.Point, meters float64) stretch {
	made := stretch{Meters: whole(meters), Line: make([][2]float64, len(points))}
	for i, point := range points {
		made.Line[i] = [2]float64{sixDecimals(point.LonE7), sixDecimals(point.LatE7)}
	}
	return made
}

// linePath answers GET /v1/transit/lines/path: what way does this bus line
// take? In stretches, in the order the line travels them: one, when the map
// has the line whole and in order, and one more for each gap. A line the
// map has no street for has none.
func (s service) linePath(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	params := newQuery(r)
	text, given := params.text("id")
	number, err := strconv.ParseInt(strings.TrimPrefix(text, "r"), 10, 64)
	switch {
	case !given:
		params.refuse("id", "missing: the id of a bus line, as the other endpoints give it")
	case err != nil || number <= 0 || "r"+strconv.FormatInt(number, 10) != text:
		params.refuse("id", "must be the id of a bus line, as the other endpoints give it: r and a number")
	}
	if wrong := params.done(); wrong != nil {
		fail(w, started, *wrong)
		return
	}

	stretches, known, err := transit.Path(s.router.Stores, number)
	if err != nil {
		broken(w, started, r, err)
		return
	}
	if !known {
		fail(w, started, problem{http.StatusNotFound, failure{Code: "not_found", Message: "id: there is no bus line with this id", Parameter: "id"}})
		return
	}
	items := make([]stretch, len(stretches))
	for i, one := range stretches {
		items[i] = stretchOf(one.Points, one.Meters)
	}
	send(w, started, http.StatusOK, meta{}, items)
}
