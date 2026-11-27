package corridor

import (
	"cmp"
	"math"
	"slices"

	"portfolio/internal/geo/distance"
	"portfolio/internal/geo/waystore"
)

// Outline returns the edge of the area within radius metres of the line, as
// rings of points, each ending where it starts. The first ring is the
// outside, counter-clockwise. The others, if there are any, are holes,
// clockwise: ground the line goes around without coming near, like the
// middle of a large block. It is the order of the rings of a polygon in
// GeoJSON.
//
// The edge is where the distance to the line is exactly the radius, and
// that is how it is found: the distance is measured at the corners of a
// grid of squares an eighth of the radius wide, and wherever one corner of
// a square is within the radius and its neighbour is not, the edge crosses
// between them, at a place found by halving the gap. Joining those places
// gives the rings. Whatever the line does (cross itself, come back the way
// it went, turn on the spot), each ring closes and none crosses another,
// which is not true of an edge made by moving each stretch sideways and
// joining the copies.
//
// It is a drawing of the area, not the measure of it: Measure decides what
// is inside. The two agree to about a hundredth of the radius, more on a
// line that runs far to the north or south, because the drawing is made on
// one flat sheet for the whole line and Measure on one for each point. The
// round parts are drawn with a point every seven degrees or so, and a
// corner that points inwards is cut by up to a sixteenth of the radius.
func (l Line) Outline(radius float64) [][]waystore.Point {
	if len(l.points) == 0 || !(radius > 0) {
		return nil
	}
	s := newSheet(l.points, radius)
	links := s.march()

	// Each place where the edge crosses a side of a square is joined to
	// two others. Following the joins from any of them comes back to it.
	places := make([]int64, 0, len(links))
	for place := range links {
		places = append(places, place)
	}
	slices.Sort(places) // the same rings in the same order every time
	visited := make(map[int64]bool, len(links))
	type ring struct {
		x, y []float64
		area float64
	}
	var rings []ring
	for _, start := range places {
		if visited[start] {
			continue
		}
		var x, y []float64
		closed := false
		previous, at := int64(-1), start
		for steps := 0; steps <= len(links); steps++ {
			visited[at] = true
			px, py := s.crossing(at)
			x, y = append(x, px), append(y, py)
			joined := links[at]
			if joined.count != 2 {
				break // cannot happen: an edge that ends, or forks
			}
			next := joined.to[0]
			if next == previous {
				next = joined.to[1]
			}
			if next == start {
				closed = true
				break
			}
			previous, at = at, next
		}
		if !closed {
			continue
		}
		x, y = simplify(x, y, radius/100)
		if len(x) < 3 {
			continue
		}
		rings = append(rings, ring{x, y, area(x, y)})
	}
	slices.SortStableFunc(rings, func(a, b ring) int { return cmp.Compare(math.Abs(b.area), math.Abs(a.area)) })

	outline := make([][]waystore.Point, len(rings))
	for i, one := range rings {
		// The outside goes counter-clockwise, which is a positive area;
		// the holes go the other way.
		if (one.area < 0) == (i == 0) {
			slices.Reverse(one.x)
			slices.Reverse(one.y)
		}
		points := make([]waystore.Point, 0, len(one.x)+1)
		for j := range one.x {
			points = append(points, s.unproject(one.x[j], one.y[j]))
		}
		outline[i] = append(points, points[0])
	}
	return outline
}

// sheet is the flat sheet the edge is drawn on: metres east and north of a
// corner to the south-west of the whole line, so that no position on it is
// negative.
type sheet struct {
	latE7, lonE7   float64 // the corner
	perLat, perLon float64 // metres for each coordinate unit
	x, y           []float64
	radius         float64
	cell           float64 // the side of a square of the grid
	squares        int     // about how many squares will be looked at, counting some twice
	columns        int64   // squares in a row of the grid, and then some
	bucket         float64
	near           map[[2]int32][]int32 // the stretches that come near each bucket: a larger square
}

func newSheet(points []waystore.Point, radius float64) *sheet {
	// Longitudes are counted from the first point, the short way around
	// the Earth, so that a line across the antimeridian stays in one piece.
	east := make([]int64, len(points))
	south, north, west := int64(points[0].LatE7), int64(points[0].LatE7), int64(0)
	for i, point := range points {
		delta := int64(point.LonE7) - int64(points[0].LonE7)
		if delta > 1_800_000_000 {
			delta -= 3_600_000_000
		} else if delta < -1_800_000_000 {
			delta += 3_600_000_000
		}
		east[i] = delta
		south, north, west = min(south, int64(point.LatE7)), max(north, int64(point.LatE7)), min(west, delta)
	}
	const perE7 = distance.EarthRadius * math.Pi / 180 / 1e7
	s := &sheet{radius: radius, perLat: perE7, near: map[[2]int32][]int32{}}
	s.perLon = perE7 * max(math.Cos(float64(south+north)/2*math.Pi/180/1e7), 1e-6)

	// A line of 150 km with a radius of 10 m would take millions of small
	// squares: the squares get larger, down to four across the radius,
	// when there would be too many.
	length := 0.0
	for i := 1; i < len(points); i++ {
		length += math.Hypot(float64(east[i]-east[i-1])*s.perLon, float64(points[i].LatE7-points[i-1].LatE7)*s.perLat)
	}
	detail := 8.0
	for detail > 4 && (length/radius+1)*(3*detail+2)*(3*detail+2) > 1_200_000 {
		detail--
	}
	s.cell = radius / detail
	s.squares = int((length/radius + 1) * (2*detail + 3) * (2*detail + 3))
	s.bucket = radius + 2*s.cell

	margin := radius + 3*s.cell
	s.latE7, s.lonE7 = float64(south)-margin/s.perLat, float64(int64(points[0].LonE7)+west)-margin/s.perLon
	s.x, s.y = make([]float64, len(points)), make([]float64, len(points))
	widest := 0.0
	for i, point := range points {
		s.x[i] = (float64(int64(points[0].LonE7)+east[i]) - s.lonE7) * s.perLon
		s.y[i] = (float64(point.LatE7) - s.latE7) * s.perLat
		widest = max(widest, s.x[i])
	}
	if len(points) == 1 { // a line of one point: a stretch from it to itself
		s.x, s.y = append(s.x, s.x[0]), append(s.y, s.y[0])
	}
	s.columns = int64((widest+margin)/s.cell) + 4

	// Each stretch is put in the buckets it comes near, piece by piece, so
	// that a long stretch is not put in every bucket of the box around it.
	s.pieces(s.bucket, func(i int32, ax, ay, bx, by float64) {
		reach := s.bucket
		for row := int32((min(ay, by) - reach) / s.bucket); row <= int32((max(ay, by)+reach)/s.bucket); row++ {
			for column := int32((min(ax, bx) - reach) / s.bucket); column <= int32((max(ax, bx)+reach)/s.bucket); column++ {
				key := [2]int32{column, row}
				if list := s.near[key]; len(list) == 0 || list[len(list)-1] != i {
					s.near[key] = append(list, i)
				}
			}
		}
	})
	return s
}

// pieces calls visit with every stretch of the line cut in pieces no longer
// than step.
func (s *sheet) pieces(step float64, visit func(stretch int32, ax, ay, bx, by float64)) {
	for i := 0; i+1 < len(s.x); i++ {
		dx, dy := s.x[i+1]-s.x[i], s.y[i+1]-s.y[i]
		parts := max(int(math.Ceil(math.Hypot(dx, dy)/step)), 1)
		for part := range parts {
			from, to := float64(part)/float64(parts), float64(part+1)/float64(parts)
			visit(int32(i), s.x[i]+from*dx, s.y[i]+from*dy, s.x[i]+to*dx, s.y[i]+to*dy)
		}
	}
}

// unproject returns the point of the map a position on the sheet is.
func (s *sheet) unproject(x, y float64) waystore.Point {
	latE7 := math.Round(s.latE7 + y/s.perLat)
	lonE7 := math.Round(s.lonE7 + x/s.perLon)
	if lonE7 > 1_800_000_000 {
		lonE7 -= 3_600_000_000
	} else if lonE7 < -1_800_000_000 {
		lonE7 += 3_600_000_000
	}
	return waystore.Point{LatE7: int32(min(max(latE7, -900_000_000), 900_000_000)), LonE7: int32(lonE7)}
}

// far returns the distance from a position to the line, when it is not much
// more than the radius; when it is, some larger number.
func (s *sheet) far(px, py float64) float64 {
	nearest := math.Inf(1)
	for _, i := range s.near[[2]int32{int32(px / s.bucket), int32(py / s.bucket)}] {
		ax, ay := s.x[i], s.y[i]
		dx, dy := s.x[i+1]-ax, s.y[i+1]-ay
		along := 0.0
		if squared := dx*dx + dy*dy; squared > 0 {
			along = min(max(((px-ax)*dx+(py-ay)*dy)/squared, 0), 1)
		}
		ex, ey := px-ax-along*dx, py-ay-along*dy
		nearest = min(nearest, ex*ex+ey*ey)
	}
	return math.Sqrt(nearest)
}

// A side of a square of the grid is named by the corner it starts at and by
// where it goes from there: east, or north.
func (s *sheet) side(column, row int64, north bool) int64 {
	name := (row*s.columns + column) * 2
	if north {
		name++
	}
	return name
}

// crossing returns where, on a side of a square, the edge of the area is:
// the place between its two corners where the distance to the line is the
// radius, found by halving the gap fourteen times.
func (s *sheet) crossing(side int64) (x, y float64) {
	corner := side / 2
	ax, ay := float64(corner%s.columns)*s.cell, float64(corner/s.columns)*s.cell
	bx, by := ax+s.cell, ay
	if side%2 == 1 {
		bx, by = ax, ay+s.cell
	}
	if s.far(ax, ay) > s.radius { // a is the corner within the radius
		ax, ay, bx, by = bx, by, ax, ay
	}
	for range 14 {
		mx, my := (ax+bx)/2, (ay+by)/2
		if s.far(mx, my) <= s.radius {
			ax, ay = mx, my
		} else {
			bx, by = mx, my
		}
	}
	return (ax + bx) / 2, (ay + by) / 2
}

// joins are the sides of squares the edge goes on to from one side: two.
type joins struct {
	to    [2]int64
	count int
}

// march looks at every square of the grid that can hold a piece of the edge
// and returns, for each side the edge crosses, the two sides it goes on to.
func (s *sheet) march() map[int64]joins {
	// The squares to look at: those under the box around each piece of the
	// line, grown by the radius. Pieces that follow one another are taken
	// together while their box stays small, so that a line of many short
	// stretches does not name the same squares hundreds of times.
	squares := make([]int64, 0, s.squares)
	reach := s.radius + s.cell
	box := [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)} // west, south, east, north
	flush := func() {
		if box[0] > box[2] {
			return
		}
		for row := int64((box[1] - reach) / s.cell); row <= int64((box[3]+reach)/s.cell); row++ {
			for column := int64((box[0] - reach) / s.cell); column <= int64((box[2]+reach)/s.cell); column++ {
				squares = append(squares, row*s.columns+column)
			}
		}
		box = [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	}
	s.pieces(s.radius, func(_ int32, ax, ay, bx, by float64) {
		grown := [4]float64{min(box[0], ax, bx), min(box[1], ay, by), max(box[2], ax, bx), max(box[3], ay, by)}
		if grown[2]-grown[0] > s.radius || grown[3]-grown[1] > s.radius {
			flush()
			grown = [4]float64{min(ax, bx), min(ay, by), max(ax, bx), max(ay, by)}
		}
		box = grown
	})
	flush()
	slices.Sort(squares)
	squares = slices.Compact(squares)

	links := map[int64]joins{}
	add := func(from, to int64) {
		one := links[from]
		if one.count < 2 {
			one.to[one.count] = to
		}
		one.count++
		links[from] = one
	}
	join := func(a, b int64) {
		add(a, b)
		add(b, a)
	}
	inside := func(column, row int64) bool {
		return s.far(float64(column)*s.cell, float64(row)*s.cell) <= s.radius
	}
	var last int64 = -2
	var east [2]bool // the two corners on the east of the square before, when it is the neighbour to the west
	for _, square := range squares {
		column, row := square%s.columns, square/s.columns
		var sw, nw bool
		if square == last+1 {
			sw, nw = east[0], east[1]
		} else {
			sw, nw = inside(column, row), inside(column, row+1)
		}
		se, ne := inside(column+1, row), inside(column+1, row+1)
		last, east = square, [2]bool{se, ne}

		south, right, north, left := s.side(column, row, false), s.side(column+1, row, true), s.side(column, row+1, false), s.side(column, row, true)
		crossed := make([]int64, 0, 4)
		if sw != se {
			crossed = append(crossed, south)
		}
		if se != ne {
			crossed = append(crossed, right)
		}
		if nw != ne {
			crossed = append(crossed, north)
		}
		if sw != nw {
			crossed = append(crossed, left)
		}
		switch len(crossed) {
		case 2:
			join(crossed[0], crossed[1])
		case 4:
			// Two corners within the radius, at opposite ends of the
			// square: the middle of the square says whether they are
			// joined through it or apart.
			middle := s.far((float64(column)+0.5)*s.cell, (float64(row)+0.5)*s.cell) <= s.radius
			if sw == middle {
				join(south, right)
				join(north, left)
			} else {
				join(south, left)
				join(right, north)
			}
		}
	}
	return links
}

// area returns the area inside a ring, positive when the ring goes
// counter-clockwise.
func area(x, y []float64) float64 {
	sum := 0.0
	for i := range x {
		j := (i + 1) % len(x)
		sum += x[i]*y[j] - x[j]*y[i]
	}
	return sum / 2
}

// simplify takes out of a ring the points that are not needed to draw it:
// those no further than the tolerance from the straight line between the
// points kept on either side of them. A straight side of the edge, found as
// a point for every square it crosses, comes out as its two ends.
func simplify(x, y []float64, tolerance float64) ([]float64, []float64) {
	if len(x) < 4 {
		return x, y
	}
	// The ring is cut in two lines at its first point and at the point
	// farthest from it; both are kept.
	far, most := 0, 0.0
	for i := range x {
		if d := math.Hypot(x[i]-x[0], y[i]-y[0]); d > most {
			far, most = i, d
		}
	}
	keep := make([]bool, len(x)+1)
	keep[0], keep[far], keep[len(x)] = true, true, true
	at := func(i int) (float64, float64) { return x[i%len(x)], y[i%len(x)] }
	spans := [][2]int{{0, far}, {far, len(x)}}
	for len(spans) > 0 {
		span := spans[len(spans)-1]
		spans = spans[:len(spans)-1]
		ax, ay := at(span[0])
		bx, by := at(span[1])
		dx, dy := bx-ax, by-ay
		length := math.Hypot(dx, dy)
		worst, where := tolerance, -1
		for i := span[0] + 1; i < span[1]; i++ {
			px, py := at(i)
			off := math.Hypot(px-ax, py-ay)
			if length > 0 {
				off = math.Abs((px-ax)*dy-(py-ay)*dx) / length
			}
			if off > worst {
				worst, where = off, i
			}
		}
		if where >= 0 {
			keep[where] = true
			spans = append(spans, [2]int{span[0], where}, [2]int{where, span[1]})
		}
	}
	var keptX, keptY []float64
	for i := range x {
		if keep[i] {
			keptX, keptY = append(keptX, x[i]), append(keptY, y[i])
		}
	}
	return keptX, keptY
}
