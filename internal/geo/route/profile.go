// Package route finds the fastest way by car between two points.
//
// It keeps no graph of the country. For each request it reads, through the
// streets index, the streets of the area around the two points, joins them
// into a graph in memory and searches it with Dijkstra's algorithm. A trip
// across a city loads tens of thousands of streets and takes a fraction of a
// second; the price is a limit on how far apart the points can be, and
// routes that are the best inside the area that was read, which a faster
// road far outside it could in theory beat.
//
// Two streets are joined where they have a point at exactly the same
// position. The way store keeps positions, not the ids of the nodes, and in
// OpenStreetMap streets that meet share a node while a bridge and the road
// under it share none, so the positions tell the same story.
package route

import (
	"strconv"
	"strings"

	"portfolio/internal/geo/features"
	"portfolio/internal/geo/tags"
)

// carSpeeds are the kinds of street a car may use, with the speed assumed
// on each, in km/h, when the street does not post a limit. They are meant
// for Brazilian cities: lower than the legal limits, closer to traffic.
var carSpeeds = map[string]float64{
	"motorway": 90, "motorway_link": 50,
	"trunk": 70, "trunk_link": 40,
	"primary": 50, "primary_link": 30,
	"secondary": 40, "secondary_link": 30,
	"tertiary": 35, "tertiary_link": 25,
	"unclassified": 30, "residential": 25,
	"living_street": 10, "service": 15,
}

// street says how a car may use a way.
type street struct {
	metersPerSecond   float64
	forward, backward bool // along the order of the way's points, and against it
}

// carStreet reads the tags of a way. The second result is false for ways a
// car cannot use: footpaths, private roads, squares drawn as areas.
func carStreet(list []tags.Tag) (street, bool) {
	speed, drivable := carSpeeds[features.Get(list, "highway")]
	if !drivable || features.Get(list, "area") == "yes" {
		return street{}, false
	}
	for _, key := range [...]string{"access", "vehicle", "motor_vehicle", "motorcar"} {
		if value := features.Get(list, key); value == "no" || value == "private" {
			return street{}, false
		}
	}
	// A posted limit in km/h replaces the assumed speed. Limits in other
	// units or written as words are left alone.
	if limit, err := strconv.Atoi(strings.TrimSuffix(features.Get(list, "maxspeed"), " km/h")); err == nil && limit >= 5 && limit <= 130 {
		speed = float64(limit)
	}

	way := street{metersPerSecond: speed / 3.6, forward: true, backward: true}
	switch features.Get(list, "oneway") {
	case "yes", "true", "1":
		way.backward = false
	case "-1", "reverse":
		way.forward = false
	case "no", "false", "0":
	default:
		// Motorways and roundabouts are one-way even when the tag is missing.
		junction := features.Get(list, "junction")
		if features.Get(list, "highway") == "motorway" || junction == "roundabout" || junction == "circular" {
			way.backward = false
		}
	}
	return way, true
}
