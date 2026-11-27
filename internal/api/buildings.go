package api

import (
	"net/http"
	"strconv"
	"time"
)

// What a request for buildings may ask for. A town has thousands of them
// to the square kilometre: the radius is short, and the list, which whoever
// draws a street asks for whole, can be long.
const (
	maxBuildingsRadius = 1_000 // metres
	maxBuildings       = 1_000 // buildings in one answer
)

// building is the outline of a building, as the map draws it. A building
// the map draws with holes, or in several pieces, is not one of these.
type building struct {
	ID   string `json:"id"`
	Name string `json:"name"` // empty when the map has no name for it

	// What the map says the building is, in the words of OpenStreetMap:
	// "yes" for most of them, of which it says nothing more, and house,
	// apartments, commercial, school and many others.
	Kind string `json:"kind"`

	// How tall the map says it is: floors above the ground, and metres.
	// Each is zero when the map does not say.
	Levels float64 `json:"levels"`
	Height float64 `json:"height"`

	At point `json:"at"` // the centre of the box around the outline: the point the building is found by

	// The outline: one ring, which ends where it starts.
	Area [][][2]float64 `json:"area"`
}

// nearBuilding is a building and how far it is from the point that was
// asked about.
type nearBuilding struct {
	Building building `json:"building"`
	Meters   int      `json:"meters"` // from the point to the centre of the building, in a straight line
}

// buildingsNearby answers GET /v1/buildings/nearby: which buildings are
// within so many metres of this point? Those whose centre is, the nearest
// first.
func (s service) buildingsNearby(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	params := newQuery(r)
	latE7, lonE7 := params.point("lat", "lon")
	radius := params.whole("radius", defaultRadius, 1, maxBuildingsRadius)
	limit := params.whole("limit", defaultLimit, 1, maxBuildings)
	skip := params.after("after")
	if wrong := params.done(); wrong != nil {
		fail(w, started, *wrong)
		return
	}

	found, total, err := s.index.Buildings(latE7, lonE7, float64(radius), skip, limit)
	if err != nil {
		broken(w, started, r, err)
		return
	}
	items := make([]nearBuilding, 0, len(found))
	for _, one := range found {
		ring := make([][2]float64, 0, len(one.Points)+1)
		for _, vertex := range one.Points {
			ring = append(ring, [2]float64{sixDecimals(vertex.LonE7), sixDecimals(vertex.LatE7)})
		}
		ring = append(ring, ring[0]) // back to where it starts
		items = append(items, nearBuilding{
			Building: building{
				ID: objectID("way", one.ID), Name: one.Name, Kind: one.Kind, Levels: one.Levels, Height: one.Height,
				At: pointOf(one.LatE7, one.LonE7), Area: [][][2]float64{ring},
			},
			Meters: whole(one.Meters),
		})
	}
	var info meta
	if skip+len(found) < total {
		info.Next = strconv.Itoa(skip + len(found))
	}
	send(w, started, http.StatusOK, info, items)
}
