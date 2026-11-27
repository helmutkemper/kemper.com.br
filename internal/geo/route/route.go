package route

import (
	"container/heap"
	"errors"
	"fmt"
	"math"
	"sort"
	"time"

	"portfolio/internal/geo/distance"
	"portfolio/internal/geo/features"
	"portfolio/internal/geo/fullscan"
	"portfolio/internal/geo/nearby"
	"portfolio/internal/geo/waystore"
)

const (
	// MaxMeters is the largest straight-line distance between the two points
	// of a request. Beyond it the area to read stops being "a city".
	MaxMeters = 60_000

	// SnapMeters is how far from a street a point may be.
	SnapMeters = 500

	// walkingPace, in metres per second, prices the walk between a point and
	// a street when more than one street is tried for an end of the route.
	walkingPace = 1.4

	// walking marks, in place of a street, the arcs between a point asked
	// for and the streets tried for it.
	walking = -1

	// TurnSeconds is what turning at a junction costs: slowing down, waiting
	// for a gap, speeding up again. Without it a route that zigzags between
	// the two carriageways of an avenue is as good as one that goes straight.
	TurnSeconds = 6

	// UTurnSeconds is what turning around on a street costs.
	UTurnSeconds = 30

	// straightCosine is the cosine of the change of direction, 45 degrees,
	// from which leaving a junction counts as a turn.
	straightCosine = 0.7071067811865476
)

// tieMeters are how much farther than the nearest street another street may
// be and still be tried for an end of a route: first only streets as near as
// the nearest one, then, if that finds no route, the streets around it.
var tieMeters = [...]float64{0.5, 50}

var (
	// ErrTooFar is wrapped by the error for points more than MaxMeters apart.
	ErrTooFar = errors.New("route: the points are too far apart")
	// ErrNoStreet is wrapped by the error for a point with no street nearby.
	ErrNoStreet = errors.New("route: no street near the point")
	// ErrNoStreetAtStart and ErrNoStreetAtEnd say which of the two points it
	// is. An error that is one of them is ErrNoStreet too.
	ErrNoStreetAtStart = fmt.Errorf("%w where the route starts", ErrNoStreet)
	ErrNoStreetAtEnd   = fmt.Errorf("%w where the route ends", ErrNoStreet)
	// ErrNoRoute is returned when the streets read do not connect the points.
	ErrNoRoute = errors.New("route: no way by car between the points")
)

// Router answers route requests from the stores and their index.
type Router struct {
	Stores fullscan.Stores
	Index  *nearby.Index
}

// Stretch is a piece of a route along streets of one name.
type Stretch struct {
	Name   string // empty for streets without a name
	Meters float64
}

// Result is a route.
type Result struct {
	Meters  float64          // length along the streets
	Seconds float64          // driving time at the speeds of the profile, turns included
	Turns   int              // turns and U-turns that were charged for
	Points  []waystore.Point // the line to draw, from the start to the end
	Streets []Stretch        // the streets taken, in order

	StartMeters, EndMeters float64 // from the points asked for to the streets where the route starts and ends

	StreetsRead, Junctions     int // size of the graph built for this request
	ReadElapsed, SearchElapsed time.Duration
}

// segment is the straight piece of a street between two of its points.
type segment struct {
	from, to          int32 // nodes of the graph
	way               int32 // position in the list of streets read
	forward, backward bool
	meters, seconds   float64
	east, north       float64 // direction from the first point to the second, as a vector of length 1
}

// arc is a segment, or a part of one, travelled in a direction a car may
// take.
type arc struct {
	from, to        int32
	way             int32 // street, or walking
	segment         int32 // segment it runs along; -1 for walking
	meters, seconds float64
	east, north     float64 // direction of travel, as a vector of length 1
	next            int32   // next arc leaving the same node; -1 at the end
}

// graph is the streets of an area joined at the points they share.
type graph struct {
	nodeOf   map[uint64]int32 // position of a point -> node
	points   []waystore.Point // position of each node
	first    []int32          // first arc leaving each node; -1 for none
	streets  []uint8          // how many segments meet at each node, up to 255
	arcs     []arc
	segments []segment
	names    []string // name of each street read
}

func (g *graph) node(point waystore.Point) int32 {
	key := uint64(uint32(point.LatE7))<<32 | uint64(uint32(point.LonE7))
	if node, found := g.nodeOf[key]; found {
		return node
	}
	node := g.newNode(point)
	g.nodeOf[key] = node
	return node
}

// newNode adds a node that no street shares yet. The nodes made for the ends
// of a route stay that way: they sit on one street only, even where they
// fall on a point of another.
func (g *graph) newNode(point waystore.Point) int32 {
	g.points = append(g.points, point)
	g.first = append(g.first, -1)
	g.streets = append(g.streets, 0)
	return int32(len(g.points) - 1)
}

// addArc adds an arc along the whole of a segment or a share of it, with the
// segment (true) or against it (false).
func (g *graph) addArc(from, to int32, segmentIndex int, share float64, along bool) {
	piece := g.segments[segmentIndex]
	added := arc{from: from, to: to, way: piece.way, segment: int32(segmentIndex),
		meters: share * piece.meters, seconds: share * piece.seconds, east: piece.east, north: piece.north, next: g.first[from]}
	if !along {
		added.east, added.north = -piece.east, -piece.north
	}
	g.arcs = append(g.arcs, added)
	g.first[from] = int32(len(g.arcs) - 1)
}

// addWalk adds the walk between a point asked for and a place on a street.
func (g *graph) addWalk(from, to int32, meters float64) {
	g.arcs = append(g.arcs, arc{from: from, to: to, way: walking, segment: -1, meters: meters, seconds: meters / walkingPace, next: g.first[from]})
	g.first[from] = int32(len(g.arcs) - 1)
}

// turn returns what going from one arc into the next costs, in seconds.
func (g *graph) turn(arriving, leaving *arc) float64 {
	switch {
	case arriving.segment < 0 || leaving.segment < 0:
		return 0 // walking to or from the street
	case arriving.segment == leaving.segment:
		return UTurnSeconds // back along the piece of street it came by
	case arriving.meters == 0 || leaving.meters == 0:
		return 0 // a route that starts or ends exactly on a corner has not turned there
	case g.streets[arriving.to] < 3:
		return 0 // a bend in a street, however sharp: there is nothing to choose
	case arriving.east*leaving.east+arriving.north*leaving.north > straightCosine:
		return 0 // straight on
	}
	return TurnSeconds
}

// Car returns the fastest route by car from one point to another.
func (r Router) Car(fromLatE7, fromLonE7, toLatE7, toLonE7 int32) (Result, error) {
	straight := distance.Meters(fromLatE7, fromLonE7, toLatE7, toLonE7)
	if straight > MaxMeters {
		return Result{}, fmt.Errorf("%w: %.0f km in a straight line, and this router reads one city at a time (up to %d km)", ErrTooFar, straight/1000, MaxMeters/1000)
	}
	// The area to read: a circle around the middle of the two points, with
	// room to go around a river or a park. When that is not enough to
	// connect them, a second attempt reads four times the room.
	margin := math.Max(1_500, 0.3*straight)
	for attempt := 0; ; attempt++ {
		result, err := r.search(fromLatE7, fromLonE7, toLatE7, toLonE7, straight/2+margin)
		if !errors.Is(err, ErrNoRoute) || attempt == 1 {
			return result, err
		}
		margin *= 4
	}
}

// search reads the streets within radius of the middle of the two points and
// looks for the route among them.
func (r Router) search(fromLatE7, fromLonE7, toLatE7, toLonE7 int32, radius float64) (Result, error) {
	var result Result
	started := time.Now()
	middle := distance.NewCircle(int32((int64(fromLatE7)+int64(toLatE7))/2), int32((int64(fromLonE7)+int64(toLonE7))/2), radius)
	g := &graph{nodeOf: map[uint64]int32{}}
	var points []waystore.Point
	for _, position := range r.Index.Streets(&middle) {
		wayTags, err := r.Stores.Ways.TagsAt(int(position))
		if err != nil {
			return result, err
		}
		rules, drivable := carStreet(wayTags)
		if !drivable {
			continue
		}
		way, found, err := r.Stores.Ways.At(int(position), points[:0])
		if err != nil {
			return result, err
		}
		points = way.Points
		if !found || len(way.Points) < 2 {
			continue
		}
		wayIndex := int32(len(g.names))
		g.names = append(g.names, features.Get(wayTags, "name"))
		count := len(way.Points)
		if way.Closed {
			count++ // back to the first point
		}
		previous := g.node(way.Points[0])
		for i := 1; i < count; i++ {
			current := g.node(way.Points[i%len(way.Points)])
			if current == previous {
				continue // the same point twice in a row
			}
			a, b := g.points[previous], g.points[current]
			meters := distance.Meters(a.LatE7, a.LonE7, b.LatE7, b.LonE7)
			piece := segment{from: previous, to: current, way: wayIndex, forward: rules.forward, backward: rules.backward,
				meters: meters, seconds: meters / rules.metersPerSecond}
			// Direction on a plane touching the Earth there: east shrinks
			// with the cosine of the latitude.
			piece.north = float64(b.LatE7 - a.LatE7)
			piece.east = float64(int64(b.LonE7)-int64(a.LonE7)) * math.Cos(float64(int64(a.LatE7)+int64(b.LatE7))/2*math.Pi/180/1e7)
			if length := math.Hypot(piece.east, piece.north); length > 0 {
				piece.east, piece.north = piece.east/length, piece.north/length
			}
			g.segments = append(g.segments, piece)
			index := len(g.segments) - 1
			for _, end := range [...]int32{previous, current} {
				if g.streets[end] < math.MaxUint8 {
					g.streets[end]++
				}
			}
			if piece.forward {
				g.addArc(previous, current, index, 1, true)
			}
			if piece.backward {
				g.addArc(current, previous, index, 1, false)
			}
			previous = current
		}
	}
	result.StreetsRead, result.Junctions = len(g.names), len(g.points)
	result.ReadElapsed = time.Since(started)
	started = time.Now()

	starts, err := g.candidates(fromLatE7, fromLonE7, ErrNoStreetAtStart)
	if err != nil {
		return result, err
	}
	ends, err := g.candidates(toLatE7, toLonE7, ErrNoStreetAtEnd)
	if err != nil {
		return result, err
	}

	// Each end of the route becomes a node in the middle of its segment,
	// linked to the ends of the segment in the directions a car may take.
	// Normally an end has one candidate, the nearest street; streets as near
	// as each other (a point right at a crossing) are all tried, and the
	// walk to each one, counted at walking pace, decides between them. When
	// the nearest street leads nowhere, such as a yard cut off from the
	// streets around it, the search is repeated with every street within
	// tieMeters[1] of the nearest.
	var path []int32
	var target int32
	found := false
	for _, tie := range tieMeters {
		source := g.newNode(waystore.Point{LatE7: fromLatE7, LonE7: fromLonE7})
		target = g.newNode(waystore.Point{LatE7: toLatE7, LonE7: toLonE7})
		var onStreet []int32 // node of each start candidate used
		for _, candidate := range starts {
			if candidate.meters > starts[0].meters+tie {
				break
			}
			node := g.newNode(candidate.point)
			g.addWalk(source, node, candidate.meters)
			g.join(node, candidate.segment, candidate.along, true)
			onStreet = append(onStreet, node)
		}
		for _, candidate := range ends {
			if candidate.meters > ends[0].meters+tie {
				break
			}
			node := g.newNode(candidate.point)
			g.addWalk(node, target, candidate.meters)
			g.join(node, candidate.segment, candidate.along, false)
			// Both ends on the same segment: straight from one to the other.
			for i, from := range onStreet {
				if starts[i].segment != candidate.segment {
					continue
				}
				piece := g.segments[candidate.segment]
				share := candidate.along - starts[i].along
				if (share >= 0 && piece.forward) || (share <= 0 && piece.backward) {
					g.addArc(from, node, candidate.segment, math.Abs(share), share >= 0)
				}
			}
		}
		if path, found = g.fastest(source, target); found {
			break
		}
	}
	result.SearchElapsed = time.Since(started)
	if !found {
		return result, ErrNoRoute
	}
	var before *arc
	for _, step := range path {
		taken := &g.arcs[step]
		if before != nil {
			if cost := g.turn(before, taken); cost > 0 {
				result.Seconds += cost
				result.Turns++
			}
		}
		before = taken
		if taken.way == walking { // between a point asked for and its street: not part of the drive
			if taken.to == target {
				result.EndMeters = taken.meters
			} else {
				result.StartMeters = taken.meters
				result.Points = append(result.Points, g.points[taken.to])
			}
			continue
		}
		result.Meters += taken.meters
		result.Seconds += taken.seconds
		result.Points = append(result.Points, g.points[taken.to])
		if taken.meters == 0 {
			continue // stepping from a street corner onto the route: no street to name
		}
		name := g.names[taken.way]
		if last := len(result.Streets) - 1; last >= 0 && result.Streets[last].Name == name {
			result.Streets[last].Meters += taken.meters
		} else {
			result.Streets = append(result.Streets, Stretch{Name: name, Meters: taken.meters})
		}
	}
	return result, nil
}

// place is a point of a segment where a route may start or end.
type place struct {
	segment       int
	along, meters float64
	point         waystore.Point
}

// candidates returns, nearest first, the places on the streets where a route
// from or to the given point may start or end: the nearest point of every
// segment within SnapMeters. When there is no such place the error wraps
// none, which says which end of the route the point is.
func (g *graph) candidates(latE7, lonE7 int32, none error) ([]place, error) {
	reach := distance.NewCircle(latE7, lonE7, SnapMeters)
	var places []place
	for i, piece := range g.segments {
		a, b := g.points[piece.from], g.points[piece.to]
		if !reach.SegmentInBox(a.LatE7, a.LonE7, b.LatE7, b.LonE7) {
			continue
		}
		along, meters := reach.Nearest(a.LatE7, a.LonE7, b.LatE7, b.LonE7)
		if meters > SnapMeters {
			continue
		}
		places = append(places, place{segment: i, along: along, meters: meters, point: waystore.Point{
			LatE7: a.LatE7 + int32(math.Round(along*float64(b.LatE7-a.LatE7))),
			LonE7: a.LonE7 + int32(math.Round(along*float64(int64(b.LonE7)-int64(a.LonE7)))),
		}})
	}
	if len(places) == 0 {
		return nil, fmt.Errorf("%w: nothing a car can use within %d m of it", none, SnapMeters)
	}
	sort.SliceStable(places, func(a, b int) bool { return places[a].meters < places[b].meters })
	return places, nil
}

// join links a node placed on a segment to the ends of that segment. For
// the start of a route (leaving) the arcs go from the node to the ends; for
// the end of a route they come from the ends to the node. A node that sits
// exactly on an end is the same place, whatever the direction of the street.
func (g *graph) join(node int32, segmentIndex int, along float64, leaving bool) {
	piece := g.segments[segmentIndex]
	if leaving {
		if piece.forward || along == 1 {
			g.addArc(node, piece.to, segmentIndex, 1-along, true)
		}
		if piece.backward || along == 0 {
			g.addArc(node, piece.from, segmentIndex, along, false)
		}
		return
	}
	if piece.forward || along == 0 {
		g.addArc(piece.from, node, segmentIndex, along, true)
	}
	if piece.backward || along == 1 {
		g.addArc(piece.to, node, segmentIndex, 1-along, false)
	}
}

// queue is the priority queue of Dijkstra's algorithm.
type queue []queued

type queued struct {
	arc     int32
	seconds float64
}

func (q queue) Len() int           { return len(q) }
func (q queue) Less(a, b int) bool { return q[a].seconds < q[b].seconds }
func (q queue) Swap(a, b int)      { q[a], q[b] = q[b], q[a] }
func (q *queue) Push(item any)     { *q = append(*q, item.(queued)) }
func (q *queue) Pop() any          { old := *q; item := old[len(old)-1]; *q = old[:len(old)-1]; return item }

// fastest returns the arcs of the quickest path from source to target.
//
// The search is Dijkstra's algorithm with a twist: what it settles is not
// "the best time to reach this corner" but "the best time to finish this
// piece of street". Knowing by which street a corner was reached is what
// lets a turn cost more than going straight, and a corner may be worth
// reaching a little later if that saves a turn after it.
func (g *graph) fastest(source, target int32) ([]int32, bool) {
	best := make([]float64, len(g.arcs))
	cameBy := make([]int32, len(g.arcs)) // arc travelled before each arc; -1 for the first of the route
	for i := range best {
		best[i] = math.Inf(1)
	}
	open := &queue{}
	for index := g.first[source]; index >= 0; index = g.arcs[index].next {
		best[index], cameBy[index] = g.arcs[index].seconds, -1
		heap.Push(open, queued{arc: index, seconds: best[index]})
	}
	for open.Len() > 0 {
		current := heap.Pop(open).(queued)
		if current.seconds > best[current.arc] {
			continue // an older, slower entry for an arc already settled
		}
		arriving := &g.arcs[current.arc]
		if arriving.to == target {
			var path []int32
			for index := current.arc; index >= 0; index = cameBy[index] {
				path = append(path, index)
			}
			for a, b := 0, len(path)-1; a < b; a, b = a+1, b-1 {
				path[a], path[b] = path[b], path[a]
			}
			return path, true
		}
		for index := g.first[arriving.to]; index >= 0; index = g.arcs[index].next {
			leaving := &g.arcs[index]
			if seconds := current.seconds + g.turn(arriving, leaving) + leaving.seconds; seconds < best[index] {
				best[index], cameBy[index] = seconds, current.arc
				heap.Push(open, queued{arc: index, seconds: seconds})
			}
		}
	}
	return nil, false
}
