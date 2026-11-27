// Package fullscan answers questions about what is around a point by reading
// the stores from beginning to end: which cash machines are within 500 m,
// which bus routes pass within 200 m.
//
// It uses no index, so every answer costs a pass over the whole country. That
// is the point: the code is short enough to be checked by reading it, which
// makes its answers the reference that the indexed queries of the site are
// tested against. It also counts what the file holds, to show how well a
// region is mapped before anything is built on top of it.
package fullscan

import (
	"slices"
	"sort"
	"strings"
	"time"

	"portfolio/internal/geo/distance"
	"portfolio/internal/geo/features"
	"portfolio/internal/geo/nodestore"
	"portfolio/internal/geo/relstore"
	"portfolio/internal/geo/tags"
	"portfolio/internal/geo/waystore"
)

// Stores are the three stores built by the importer from one file.
type Stores struct {
	Nodes     *nodestore.Store
	Ways      *waystore.Store
	Relations *relstore.Store
}

// Query asks what is around one point.
type Query struct {
	LatE7, LonE7  int32
	MoneyRadius   float64 // metres within which cash machines and banks are listed
	TransitRadius float64 // metres within which bus stops and bus routes are listed
}

// Spot is a place on the map: a cash machine, a bank, a bus stop.
type Spot struct {
	Object       string         // "node" or "way"
	ID           int64          // id of the node or way in OpenStreetMap
	LatE7, LonE7 int32          // for a way, the centre of the box around it
	Meters       float64        // distance from the point of the query
	Money        features.Money // what kind of cash place it is; NotMoney for bus stops
	Label        string         // who runs it: brand, operator, name or network, the first one present
	Tags         []tags.Tag
}

// Route is a bus route relation that passes near the point of a query.
type Route struct {
	ID        int64 // id of the relation in OpenStreetMap
	Ref       string
	Name      string
	From, To  string
	Network   string
	Operator  string
	WaysNear  int // member ways that pass within the radius
	NodesNear int // member nodes, usually stops, within the radius

	// Where in the member list of the relation the first and the last of
	// those ways are, and the same for the nodes; -1 when there is none. A
	// route lists its members in the order of travel, so comparing these
	// positions at two points tells which one the bus reaches first.
	FirstWay, LastWay   int
	FirstNode, LastNode int
}

// NewRoute returns a route with no member near the point yet.
func NewRoute(id int64) Route {
	return Route{ID: id, FirstWay: -1, LastWay: -1, FirstNode: -1, LastNode: -1}
}

// AddWay records that the member way at the given position of the relation
// passes near the point.
func (r *Route) AddWay(position int) {
	r.WaysNear++
	if r.FirstWay < 0 || position < r.FirstWay {
		r.FirstWay = position
	}
	r.LastWay = max(r.LastWay, position)
}

// AddNode records that the member node at the given position of the relation
// is near the point.
func (r *Route) AddNode(position int) {
	r.NodesNear++
	if r.FirstNode < 0 || position < r.FirstNode {
		r.FirstNode = position
	}
	r.LastNode = max(r.LastNode, position)
}

// Place is the answer to one query.
type Place struct {
	Query  Query
	Money  []Spot  // cash machines and banks within MoneyRadius, nearest first
	Stops  []Spot  // bus stops within TransitRadius, nearest first
	Routes []Route // bus routes passing within TransitRadius, ordered by ref and id

	NodesInRange int // nodes within TransitRadius
	WaysInRange  int // ways passing within TransitRadius
}

// Totals counts what the whole file holds.
type Totals struct {
	Nodes, TaggedNodes, Ways, Relations int

	ATMs         int // amenity=atm
	BanksWithATM int // amenity=bank with atm=yes
	OtherBanks   int // amenity=bank without atm=yes

	BusStops        int
	BusStations     int
	BusRoutes       int // relations with type=route and route=bus
	BusRouteMasters int // relations that group the routes of one line
	Streets         int // ways with a highway tag
}

// Result is what Run returns.
type Result struct {
	Totals Totals
	Places []Place // one per query, in the same order

	// Time spent in each pass.
	NodesElapsed, TaggedNodesElapsed, WaysElapsed, RelationsElapsed time.Duration
}

// area is the working state for one query.
type area struct {
	place   *Place
	money   distance.Circle
	transit distance.Circle

	// Ids of the nodes and ways near the point, in ascending order because
	// that is the order the stores are read in. Relations are matched
	// against them.
	nodesNear []int64
	waysNear  []int64
}

// Run reads the stores once and answers every query. With no query it only
// counts.
func Run(stores Stores, queries []Query) (Result, error) {
	result := Result{Places: make([]Place, len(queries))}
	areas := make([]area, len(queries))
	for i, query := range queries {
		result.Places[i].Query = query
		areas[i] = area{
			place:   &result.Places[i],
			money:   distance.NewCircle(query.LatE7, query.LonE7, query.MoneyRadius),
			transit: distance.NewCircle(query.LatE7, query.LonE7, query.TransitRadius),
		}
	}
	totals := &result.Totals
	totals.Nodes, totals.Ways, totals.Relations = stores.Nodes.Len(), stores.Ways.Len(), stores.Relations.Len()
	totals.TaggedNodes = stores.Nodes.TaggedLen()

	// Pass 1, every node: which ones are near each point. A route relation
	// refers to its stops by node id, so the ids are what is kept.
	started := time.Now()
	if len(areas) > 0 {
		stores.Nodes.Each(func(node nodestore.Node) bool {
			for i := range areas {
				if areas[i].transit.Contains(node.LatE7, node.LonE7) {
					areas[i].nodesNear = append(areas[i].nodesNear, node.ID)
				}
			}
			return true
		})
	}
	result.NodesElapsed = time.Since(started)

	// Pass 2, nodes with tags: cash machines, banks and bus stops.
	started = time.Now()
	err := stores.Nodes.EachTagged(func(id int64, nodeTags []tags.Tag) bool {
		money, stop := countSpot(totals, nodeTags)
		if (money == features.NotMoney && !stop) || len(areas) == 0 {
			return true
		}
		node, found := stores.Nodes.Find(id)
		if !found {
			return true
		}
		addSpot(areas, "node", id, node.LatE7, node.LonE7, money, stop, nodeTags)
		return true
	})
	if err != nil {
		return result, err
	}
	result.TaggedNodesElapsed = time.Since(started)

	// Pass 3, every way: which ones pass near each point, and the banks and
	// bus platforms drawn as outlines.
	started = time.Now()
	err = stores.Ways.Each(func(_ int, way waystore.Way, wayTags []tags.Tag) bool {
		if features.IsStreet(wayTags) {
			totals.Streets++
		}
		for i := range areas {
			if Touches(&areas[i].transit, way) {
				areas[i].waysNear = append(areas[i].waysNear, way.ID)
			}
		}
		money, stop := countSpot(totals, wayTags)
		if (money == features.NotMoney && !stop) || len(areas) == 0 || len(way.Points) == 0 {
			return true
		}
		latE7, lonE7 := BoxCenter(way.Points)
		addSpot(areas, "way", way.ID, latE7, lonE7, money, stop, wayTags)
		return true
	})
	if err != nil {
		return result, err
	}
	result.WaysElapsed = time.Since(started)

	// Pass 4, every relation: the bus routes that have a way or a node near
	// each point.
	started = time.Now()
	err = stores.Relations.Each(func(_ int, relation relstore.Relation, relationTags []tags.Tag) bool {
		if features.IsBusRouteMaster(relationTags) {
			totals.BusRouteMasters++
		}
		if !features.IsBusRoute(relationTags) {
			return true
		}
		totals.BusRoutes++
		for i := range areas {
			route := NewRoute(relation.ID)
			for position, member := range relation.Members {
				switch member.Type {
				case relstore.MemberWay:
					if _, found := slices.BinarySearch(areas[i].waysNear, member.ID); found {
						route.AddWay(position)
					}
				case relstore.MemberNode:
					if _, found := slices.BinarySearch(areas[i].nodesNear, member.ID); found {
						route.AddNode(position)
					}
				}
			}
			if route.WaysNear == 0 && route.NodesNear == 0 {
				continue
			}
			route.Ref, route.Name = features.Get(relationTags, "ref"), features.Get(relationTags, "name")
			route.From, route.To = features.Get(relationTags, "from"), features.Get(relationTags, "to")
			route.Network, route.Operator = features.Get(relationTags, "network"), features.Get(relationTags, "operator")
			areas[i].place.Routes = append(areas[i].place.Routes, route)
		}
		return true
	})
	if err != nil {
		return result, err
	}
	result.RelationsElapsed = time.Since(started)

	for i := range areas {
		place := areas[i].place
		place.NodesInRange, place.WaysInRange = len(areas[i].nodesNear), len(areas[i].waysNear)
		Sort(place)
	}
	return result, nil
}

// Sort puts the lists of a place in the order they are reported in: cash
// places and bus stops from the nearest to the farthest, routes by line
// number. Anything that answers a Query sorts with it, so that two answers
// to the same question can be compared item by item.
func Sort(place *Place) {
	sortSpots(place.Money)
	sortSpots(place.Stops)
	sort.Slice(place.Routes, func(a, b int) bool { return routeLess(place.Routes[a], place.Routes[b]) })
}

// countSpot classifies an object by its tags and adds it to the totals of the
// file.
func countSpot(totals *Totals, list []tags.Tag) (money features.Money, stop bool) {
	money = features.MoneyKind(list)
	switch money {
	case features.ATM:
		totals.ATMs++
	case features.BankWithATM:
		totals.BanksWithATM++
	case features.Bank:
		totals.OtherBanks++
	}
	stop = features.IsBusStop(list)
	if stop {
		totals.BusStops++
	}
	if features.IsBusStation(list) {
		totals.BusStations++
	}
	return money, stop
}

// addSpot adds a cash place or a bus stop to every query it is in range of.
// The tags are copied, because the stores reuse the slice they hand out.
func addSpot(areas []area, object string, id int64, latE7, lonE7 int32, money features.Money, stop bool, list []tags.Tag) {
	var kept []tags.Tag
	spot := func(circle *distance.Circle) Spot {
		if kept == nil {
			kept = slices.Clone(list)
		}
		return Spot{
			Object: object, ID: id, LatE7: latE7, LonE7: lonE7,
			Meters: circle.Distance(latE7, lonE7), Label: features.Label(kept), Tags: kept,
		}
	}
	for i := range areas {
		if money != features.NotMoney && areas[i].money.Contains(latE7, lonE7) {
			found := spot(&areas[i].money)
			found.Money = money
			areas[i].place.Money = append(areas[i].place.Money, found)
		}
		if stop && areas[i].transit.Contains(latE7, lonE7) {
			areas[i].place.Stops = append(areas[i].place.Stops, spot(&areas[i].transit))
		}
	}
}

// Touches reports whether any part of the way is within the circle. Testing
// the points alone would miss a long straight street that crosses the circle
// between two of them, so the segments are tested.
func Touches(circle *distance.Circle, way waystore.Way) bool {
	points := way.Points
	switch len(points) {
	case 0:
		return false
	case 1:
		return circle.Contains(points[0].LatE7, points[0].LonE7)
	}
	for i := 1; i < len(points); i++ {
		if circle.SegmentTouches(points[i-1].LatE7, points[i-1].LonE7, points[i].LatE7, points[i].LonE7) {
			return true
		}
	}
	if way.Closed {
		first, last := points[0], points[len(points)-1]
		return circle.SegmentTouches(last.LatE7, last.LonE7, first.LatE7, first.LonE7)
	}
	return false
}

// BoxCenter returns the centre of the smallest box, aligned with the
// parallels and meridians, that holds every point. It is what stands for the
// position of a building drawn as an outline. There must be at least one
// point.
func BoxCenter(points []waystore.Point) (latE7, lonE7 int32) {
	minLat, maxLat := points[0].LatE7, points[0].LatE7
	minLon, maxLon := points[0].LonE7, points[0].LonE7
	for _, point := range points[1:] {
		minLat, maxLat = min(minLat, point.LatE7), max(maxLat, point.LatE7)
		minLon, maxLon = min(minLon, point.LonE7), max(maxLon, point.LonE7)
	}
	return int32((int64(minLat) + int64(maxLat)) / 2), int32((int64(minLon) + int64(maxLon)) / 2)
}

// sortSpots orders spots from the nearest to the farthest.
func sortSpots(spots []Spot) {
	sort.Slice(spots, func(a, b int) bool {
		if spots[a].Meters != spots[b].Meters {
			return spots[a].Meters < spots[b].Meters
		}
		if spots[a].Object != spots[b].Object {
			return spots[a].Object < spots[b].Object
		}
		return spots[a].ID < spots[b].ID
	})
}

// routeLess orders routes the way a timetable lists them: by line number,
// "42" before "101", then by the text after the number, then by id.
func routeLess(a, b Route) bool {
	numberA, restA := splitRef(a.Ref)
	numberB, restB := splitRef(b.Ref)
	switch {
	case numberA != numberB:
		return numberA < numberB
	case restA != restB:
		return restA < restB
	}
	return a.ID < b.ID
}

// splitRef separates the digits a line number starts with from the rest. A
// ref that does not start with a digit sorts after all the numbered ones.
func splitRef(ref string) (number int64, rest string) {
	digits := 0
	for digits < len(ref) && digits < 15 && ref[digits] >= '0' && ref[digits] <= '9' {
		number = number*10 + int64(ref[digits]-'0')
		digits++
	}
	if digits == 0 {
		return 1 << 62, ref
	}
	return number, strings.TrimSpace(ref[digits:])
}

// Trip is a bus route that passes by two points, with the directions in
// which a passenger can take it between them.
type Trip struct {
	Route Route // as seen from the first point
	Forth bool  // the bus passes by the first point and, later, by the second
	Back  bool  // the bus passes by the second point and, later, by the first
}

// Between returns the routes that pass by both points, in the order of the
// first list, with the direction of travel between the two.
//
// The direction comes from the order of the members of the relation, which
// is the order of travel in routes mapped one relation per direction, as
// most are. A route that reaches the first point before the second goes
// forth; a circular route, which comes around again, goes both ways; so does
// a route whose stretch near one point cannot be told apart from the stretch
// near the other.
func Between(first, second []Route) []Trip {
	atSecond := make(map[int64]Route, len(second))
	for _, route := range second {
		atSecond[route.ID] = route
	}
	var trips []Trip
	for _, route := range first {
		other, found := atSecond[route.ID]
		if !found {
			continue
		}
		trip := Trip{Route: route}
		switch {
		case route.WaysNear > 0 && other.WaysNear > 0:
			trip.Forth, trip.Back = route.FirstWay < other.LastWay, other.FirstWay < route.LastWay
		case route.NodesNear > 0 && other.NodesNear > 0:
			trip.Forth, trip.Back = route.FirstNode < other.LastNode, other.FirstNode < route.LastNode
		}
		if !trip.Forth && !trip.Back {
			trip.Forth, trip.Back = true, true // the same stretch, or nothing to compare
		}
		trips = append(trips, trip)
	}
	return trips
}

// Common returns the routes present in both lists, in the order of the
// first: the routes that pass near both points, in any direction.
func Common(first, second []Route) []Route {
	inSecond := make(map[int64]bool, len(second))
	for _, route := range second {
		inSecond[route.ID] = true
	}
	var common []Route
	for _, route := range first {
		if inSecond[route.ID] {
			common = append(common, route)
		}
	}
	return common
}
