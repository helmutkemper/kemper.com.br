// Package distance measures how far apart two places are and tests whether
// places fall within a radius of a point. Coordinates are fixed-point degrees
// multiplied by 1e7, as in the stores.
package distance

import "math"

const (
	// EarthRadius is the mean radius of the Earth in metres. Treating the
	// planet as a sphere of this radius is off by at most 0.5%, a few metres
	// at the scale of a neighbourhood.
	EarthRadius = 6_371_008.8

	radiansPerE7 = math.Pi / 180 / 1e7

	maxLatE7 = 900_000_000
	maxLonE7 = 1_800_000_000
	fullLon  = 3_600_000_000 // 360 degrees
)

// Meters returns the great-circle distance between two points in metres,
// using the haversine formula.
func Meters(latE7a, lonE7a, latE7b, lonE7b int32) float64 {
	return haversine(float64(latE7a), float64(latE7b), float64(int64(lonE7b)-int64(lonE7a)))
}

// haversine returns the great-circle distance in metres between two points
// given by their latitudes and by the difference of their longitudes, all in
// coordinate units. Fractions of a unit are accepted, for points that fall
// between two stored positions.
//
// The latitudes are subtracted before being converted to radians. Stored
// positions are whole numbers, so their difference is exact, while the
// difference of two already converted values loses digits when the points
// are close. It also keeps the result the same in both directions: on arm64
// the compiler merges a multiplication and a subtraction into one
// instruction that rounds only once, which made the distance from a to b
// differ from the distance from b to a in the last digit.
func haversine(latA, latB, deltaLon float64) float64 {
	sinLat := math.Sin((latB - latA) * (radiansPerE7 / 2))
	sinLon := math.Sin(deltaLon * (radiansPerE7 / 2))
	h := sinLat*sinLat + math.Cos(latA*radiansPerE7)*math.Cos(latB*radiansPerE7)*sinLon*sinLon
	return 2 * EarthRadius * math.Asin(math.Min(1, math.Sqrt(h)))
}

// Circle is the area within a radius of a centre, prepared for testing many
// points. Most points are discarded by comparing integers with the circle's
// bounding box; only the ones inside the box cost a distance calculation.
//
// The methods take a pointer because a scan calls them hundreds of millions
// of times, and copying the circle on every call took longer than the test
// itself. A Circle is never changed after NewCircle and can be shared by any
// number of goroutines.
type Circle struct {
	latE7, lonE7 int32
	radius       float64

	// Bounding box. The longitude limits are kept in 64 bits because a box
	// around a centre near the antimeridian reaches past +-180 degrees;
	// anyLon is set when the box goes all the way around, which happens near
	// the poles.
	minLatE7, maxLatE7 int32
	minLonE7, maxLonE7 int64
	anyLon             bool

	// Metres per coordinate unit on a plane touching the centre, used to
	// find the point of a line segment that is nearest to the centre.
	metersPerLat, metersPerLon float64
}

// NewCircle returns the circle of the given radius, in metres, around a
// centre.
func NewCircle(latE7, lonE7 int32, radius float64) Circle {
	if radius < 0 || math.IsNaN(radius) {
		radius = 0
	}
	circle := Circle{latE7: latE7, lonE7: lonE7, radius: radius}
	lat := float64(latE7) * radiansPerE7
	circle.metersPerLat = EarthRadius * radiansPerE7
	circle.metersPerLon = EarthRadius * radiansPerE7 * math.Cos(lat)

	// The box is made slightly larger than the circle, so that rounding can
	// never leave out a point that the distance calculation would accept.
	angle := radius/EarthRadius*1.0001 + 1e-9 // radians
	spanLat := math.Ceil(angle/radiansPerE7) + 1
	circle.minLatE7 = int32(math.Max(-maxLatE7, float64(latE7)-spanLat))
	circle.maxLatE7 = int32(math.Min(maxLatE7, float64(latE7)+spanLat))

	// The circle is widest, in longitude, a little towards the pole from its
	// centre: asin(sin(angle)/cos(lat)) accounts for that. When the circle
	// holds a pole it spans every longitude.
	if math.Abs(lat)+angle >= math.Pi/2 {
		circle.anyLon = true
		return circle
	}
	spanLon := math.Ceil(math.Asin(math.Min(1, math.Sin(angle)/math.Cos(lat)))/radiansPerE7) + 1
	if spanLon >= fullLon/2 {
		circle.anyLon = true
		return circle
	}
	circle.minLonE7 = int64(lonE7) - int64(spanLon)
	circle.maxLonE7 = int64(lonE7) + int64(spanLon)
	return circle
}

// Center returns the centre of the circle.
func (c *Circle) Center() (latE7, lonE7 int32) { return c.latE7, c.lonE7 }

// Radius returns the radius of the circle in metres.
func (c *Circle) Radius() float64 { return c.radius }

// Box returns the circle's bounding box, which is slightly larger than the
// circle. The longitude limits can go beyond +-180 degrees (1,800,000,000)
// when the circle crosses the antimeridian; allLongitudes is set when the
// circle reaches a pole and the limits mean nothing. Spatial indexes use the
// box to choose which cells to look at.
func (c *Circle) Box() (minLatE7, maxLatE7 int32, minLonE7, maxLonE7 int64, allLongitudes bool) {
	return c.minLatE7, c.maxLatE7, c.minLonE7, c.maxLonE7, c.anyLon
}

// InBox reports whether the point is inside the circle's bounding box. A
// point outside the box is outside the circle; a point inside the box may or
// may not be in the circle.
func (c *Circle) InBox(latE7, lonE7 int32) bool {
	if latE7 < c.minLatE7 || latE7 > c.maxLatE7 {
		return false
	}
	return c.lonInBox(int64(lonE7))
}

// lonInBox tests a longitude against the box, trying it one turn to each side
// for boxes that cross the antimeridian.
func (c *Circle) lonInBox(lonE7 int64) bool {
	if c.anyLon {
		return true
	}
	return (lonE7 >= c.minLonE7 && lonE7 <= c.maxLonE7) ||
		(lonE7+fullLon >= c.minLonE7 && lonE7+fullLon <= c.maxLonE7) ||
		(lonE7-fullLon >= c.minLonE7 && lonE7-fullLon <= c.maxLonE7)
}

// Distance returns the distance from the centre to a point, in metres.
func (c *Circle) Distance(latE7, lonE7 int32) float64 {
	return Meters(c.latE7, c.lonE7, latE7, lonE7)
}

// Contains reports whether the point is within the radius of the centre.
func (c *Circle) Contains(latE7, lonE7 int32) bool {
	return c.InBox(latE7, lonE7) && c.Distance(latE7, lonE7) <= c.radius
}

// SegmentInBox reports whether the bounding box of the straight line between
// two points overlaps the circle's bounding box. A segment for which it
// returns false stays outside the circle.
func (c *Circle) SegmentInBox(latE7a, lonE7a, latE7b, lonE7b int32) bool {
	if max(latE7a, latE7b) < c.minLatE7 || min(latE7a, latE7b) > c.maxLatE7 {
		return false
	}
	if c.anyLon {
		return true
	}
	// A segment that crosses the antimeridian is not worth the special case:
	// it is reported as a candidate and the distance decides.
	low, high := int64(min(lonE7a, lonE7b)), int64(max(lonE7a, lonE7b))
	if high-low > fullLon/2 {
		return true
	}
	return (high >= c.minLonE7 && low <= c.maxLonE7) ||
		(high+fullLon >= c.minLonE7 && low+fullLon <= c.maxLonE7) ||
		(high-fullLon >= c.minLonE7 && low-fullLon <= c.maxLonE7)
}

// SegmentDistance returns the distance, in metres, from the centre to the
// nearest point of the straight line between two points.
//
// It works in two steps. The nearest point is found on a plane touching the
// Earth at the centre, where the segment is a straight line and the answer
// is one division. The distance to that point is then measured on the sphere,
// like every other distance of this package. The plane distorts positions far
// from the centre, but a small error in where the nearest point is changes
// the distance to it very little, so the result stays within centimetres for
// segments a few kilometres away. It is meant for streets within walking or
// cycling distance, away from the poles.
func (c *Circle) SegmentDistance(latE7a, lonE7a, latE7b, lonE7b int32) float64 {
	_, meters := c.Nearest(latE7a, lonE7a, latE7b, lonE7b)
	return meters
}

// Nearest returns where along the straight line between two points the
// point nearest to the centre is, from 0 at the first point to 1 at the
// second, and how far from the centre it is, in metres. It is what
// SegmentDistance measures; routing uses the position to step onto a street
// in the middle of a block.
func (c *Circle) Nearest(latE7a, lonE7a, latE7b, lonE7b int32) (along, meters float64) {
	ax, ay := c.project(latE7a, lonE7a)
	bx, by := c.project(latE7b, lonE7b)
	dx, dy := bx-ax, by-ay

	// Position along the segment of the point nearest to the origin, which is
	// where the centre is: 0 at a, 1 at b.
	if lengthSquared := dx*dx + dy*dy; lengthSquared > 0 {
		along = -(ax*dx + ay*dy) / lengthSquared
		along = math.Max(0, math.Min(1, along))
	}

	lat := float64(latE7a) + along*float64(int64(latE7b)-int64(latE7a))
	deltaLon := float64(turn(int64(lonE7a)-int64(c.lonE7))) + along*float64(turn(int64(lonE7b)-int64(lonE7a)))
	return along, haversine(float64(c.latE7), lat, deltaLon)
}

// Left reports whether the centre is to the left of who goes along the
// straight line from the first point to the second. On the line itself, and
// to its right, it is false.
func (c *Circle) Left(latE7a, lonE7a, latE7b, lonE7b int32) bool {
	ax, ay := c.project(latE7a, lonE7a)
	bx, by := c.project(latE7b, lonE7b)
	// The centre is the origin of the plane: the turn from the direction of
	// the line to the direction of the centre is to the left when positive.
	return (bx-ax)*(-ay)-(by-ay)*(-ax) > 0
}

// SegmentTouches reports whether the straight line between two points comes
// within the radius of the centre.
func (c *Circle) SegmentTouches(latE7a, lonE7a, latE7b, lonE7b int32) bool {
	return c.SegmentInBox(latE7a, lonE7a, latE7b, lonE7b) &&
		c.SegmentDistance(latE7a, lonE7a, latE7b, lonE7b) <= c.radius
}

// project returns the position of a point, in metres east and north of the
// centre, on the plane touching the Earth there.
func (c *Circle) project(latE7, lonE7 int32) (x, y float64) {
	deltaLon := turn(int64(lonE7) - int64(c.lonE7))
	return float64(deltaLon) * c.metersPerLon, float64(int64(latE7)-int64(c.latE7)) * c.metersPerLat
}

// turn brings a difference of longitudes to the short way around the Earth:
// from 179 degrees east to 179 degrees west is 2 degrees, not 358.
func turn(deltaLon int64) int64 {
	if deltaLon > fullLon/2 {
		return deltaLon - fullLon
	}
	if deltaLon < -fullLon/2 {
		return deltaLon + fullLon
	}
	return deltaLon
}
