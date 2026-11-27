package api

import (
	"math"
	"net/http"
	"strconv"
	"time"

	"portfolio/internal/geo/features"
	"portfolio/internal/geo/fullscan"
)

// What a request for places may ask for. A page open to the internet must
// not be able to ask for a whole state at once.
const (
	defaultRadius = 300   // metres
	maxRadius     = 5_000 // metres
	defaultLimit  = 20    // places in one answer
	maxLimit      = 100
)

// point is a position, in degrees.
type point struct {
	Lat float64 `json:"lat"`
	Lon float64 `json:"lon"`
}

// sixDecimals converts a coordinate of the stores, in degrees times ten
// million, to degrees with six decimals.
func sixDecimals(e7 int32) float64 {
	millionths := math.Round(float64(e7) / 10)
	if millionths == 0 {
		return 0 // and not the zero with a minus sign that rounding -4 gives
	}
	return millionths / 1e6
}

// pointOf converts a position of the stores.
func pointOf(latE7, lonE7 int32) point {
	return point{Lat: sixDecimals(latE7), Lon: sixDecimals(lonE7)}
}

// place is a place of the map, the same in every endpoint.
type place struct {
	ID       string `json:"id"`
	Name     string `json:"name"`     // empty when the map has no name for it
	Category string `json:"category"` // one of the ids /v1/categories lists
	At       point  `json:"at"`       // for a building, the centre of the box around it
}

// placeOf converts a place found in the index.
func placeOf(found fullscan.CategoryPlace) place {
	return place{
		ID: objectID(found.Object, found.ID), Name: found.Name,
		Category: found.Category.ID(), At: pointOf(found.LatE7, found.LonE7),
	}
}

// category is one kind of place that can be asked for.
type category struct {
	ID    string `json:"id"`
	Label string `json:"label"` // the name for people, in Portuguese
}

// categories answers GET /v1/categories: what kinds of place can be asked
// for?
func (s service) categories(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	params := newQuery(r)
	if wrong := params.done(); wrong != nil {
		fail(w, started, *wrong)
		return
	}
	all := features.Categories()
	items := make([]category, len(all))
	for i, one := range all {
		items[i] = category{ID: one.ID(), Label: one.Label()}
	}
	send(w, started, http.StatusOK, meta{}, items)
}

// nearPlace is a place and how far it is from the point that was asked
// about, in a straight line.
type nearPlace struct {
	Place  place `json:"place"`
	Meters int   `json:"meters"`
}

// placesNearby answers GET /v1/places/nearby: what places of these
// categories are within so many metres of this point? Nearest first.
func (s service) placesNearby(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	params := newQuery(r)
	latE7, lonE7 := params.point("lat", "lon")
	wanted := params.categories("categories")
	radius := params.whole("radius", defaultRadius, 1, maxRadius)
	limit := params.whole("limit", defaultLimit, 1, maxLimit)
	skip := params.after("after")
	if wrong := params.done(); wrong != nil {
		fail(w, started, *wrong)
		return
	}

	found, total, err := s.index.Places(fullscan.PlaceQuery{LatE7: latE7, LonE7: lonE7, Radius: float64(radius), Categories: wanted}, skip, limit)
	if err != nil {
		broken(w, started, r, err)
		return
	}
	items := make([]nearPlace, len(found))
	for i, one := range found {
		items[i] = nearPlace{Place: placeOf(one), Meters: int(math.Round(one.Meters))}
	}
	var info meta
	if given := skip + len(found); given < total {
		info.Next = strconv.Itoa(given)
	}
	send(w, started, http.StatusOK, info, items)
}
