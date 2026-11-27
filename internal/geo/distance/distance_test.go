package distance

import (
	"math"
	"math/rand"
	"testing"
)

const degree = 10_000_000 // one degree in coordinate units

func TestMeters(t *testing.T) {
	oneDegree := EarthRadius * math.Pi / 180 // metres along a great circle
	cases := []struct {
		name                   string
		latA, lonA, latB, lonB int32
		want                   float64
	}{
		{"same point", -80_631_000, -348_711_000, -80_631_000, -348_711_000, 0},
		{"one degree of latitude", 0, 0, degree, 0, oneDegree},
		{"one degree of latitude, far south", -30 * degree, -51 * degree, -31 * degree, -51 * degree, oneDegree},
		{"one degree of longitude on the equator", 0, -50 * degree, 0, -49 * degree, oneDegree},
		{"across the antimeridian", 0, 179*degree + degree/2, 0, -179*degree - degree/2, oneDegree},
		{"pole to pole", 90 * degree, 0, -90 * degree, 0, EarthRadius * math.Pi},
		{"a quarter of the way around", 0, 0, 0, 90 * degree, EarthRadius * math.Pi / 2},
	}
	for _, test := range cases {
		got := Meters(test.latA, test.lonA, test.latB, test.lonB)
		if math.Abs(got-test.want) > 1e-6*test.want+1e-6 {
			t.Errorf("%s: %.4f m, want %.4f m", test.name, got, test.want)
		}
		// The two directions may differ in the last digits of the number:
		// processors round intermediate results in different ways. A
		// thousandth of a millimetre is far beyond what coordinates hold.
		if back := Meters(test.latB, test.lonB, test.latA, test.lonA); math.Abs(back-got) > 1e-6 {
			t.Errorf("%s: %.9f m one way, %.9f m the other", test.name, got, back)
		}
	}

	// One degree of longitude shrinks with the cosine of the latitude.
	at60 := Meters(60*degree, 0, 60*degree, degree)
	if math.Abs(at60-oneDegree/2) > 0.0001*oneDegree {
		t.Errorf("one degree of longitude at 60 degrees: %.2f m, want about %.2f m", at60, oneDegree/2)
	}
}

// offset returns the point reached from a start by going the given distance
// in the given direction (radians clockwise from north), by the exact
// formula for a sphere.
func offset(latE7, lonE7 int32, bearing, meters float64) (int32, int32) {
	lat := float64(latE7) * radiansPerE7
	lon := float64(lonE7) * radiansPerE7
	angle := meters / EarthRadius
	newLat := math.Asin(math.Sin(lat)*math.Cos(angle) + math.Cos(lat)*math.Sin(angle)*math.Cos(bearing))
	newLon := lon + math.Atan2(math.Sin(bearing)*math.Sin(angle)*math.Cos(lat), math.Cos(angle)-math.Sin(lat)*math.Sin(newLat))
	lonUnits := math.Round(newLon / radiansPerE7)
	if lonUnits > maxLonE7 {
		lonUnits -= fullLon
	} else if lonUnits < -maxLonE7 {
		lonUnits += fullLon
	}
	return int32(math.Round(newLat / radiansPerE7)), int32(lonUnits)
}

// centers are places that stress the bounding box in different ways.
var centers = []struct {
	name         string
	latE7, lonE7 int32
}{
	{"Recife", -80_631_000, -348_711_000},
	{"Porto Alegre", -300_275_000, -512_281_000},
	{"São Paulo", -235_505_000, -466_333_000},
	{"Oiapoque", 38_400_000, -518_300_000},
	{"equator, Greenwich", 0, 0},
	{"Fiji, at the antimeridian", -168_000_000, 1_799_990_000},
	{"Svalbard", 782_200_000, 156_500_000},
	{"near the south pole", -899_990_000, 300_000_000},
}

// TestContainsAgreesWithMeters is the property that matters: the bounding
// box may let extra points through to the distance test, but it must never
// discard a point that is within the radius.
func TestContainsAgreesWithMeters(t *testing.T) {
	random := rand.New(rand.NewSource(1))
	for _, center := range centers {
		for _, radius := range []float64{0, 1, 200, 500, 5_000, 80_000, 2_000_000} {
			circle := NewCircle(center.latE7, center.lonE7, radius)
			inside := 0
			for i := 0; i < 4_000; i++ {
				// Points spread from the centre to twice the radius, with
				// many of them right at the edge.
				reach := radius * 2 * random.Float64()
				if i%2 == 0 {
					reach = radius * (0.999 + 0.002*random.Float64())
				}
				lat, lon := offset(center.latE7, center.lonE7, random.Float64()*2*math.Pi, reach)
				want := Meters(center.latE7, center.lonE7, lat, lon) <= radius
				if got := circle.Contains(lat, lon); got != want {
					t.Fatalf("%s, radius %.0f: Contains(%d, %d) = %v at %.3f m", center.name, radius, lat, lon, got,
						Meters(center.latE7, center.lonE7, lat, lon))
				}
				if want {
					inside++
					if !circle.InBox(lat, lon) {
						t.Fatalf("%s, radius %.0f: point inside the circle is outside its box", center.name, radius)
					}
				}
			}
			if radius > 0 && inside == 0 {
				t.Fatalf("%s, radius %.0f: no test point fell inside", center.name, radius)
			}
		}
	}
}

func TestBoxDiscardsFarPoints(t *testing.T) {
	circle := NewCircle(-80_631_000, -348_711_000, 500)
	far := []struct{ latE7, lonE7 int32 }{
		{-80_631_000 + degree/10, -348_711_000}, // 11 km north
		{-80_631_000, -348_711_000 + degree/10}, // 11 km east
		{-235_505_000, -466_333_000},            // São Paulo
		{80_631_000, 1_451_289_000},             // the other side of the planet
	}
	for _, point := range far {
		if circle.InBox(point.latE7, point.lonE7) {
			t.Errorf("point %d, %d is inside the box of a 500 m circle", point.latE7, point.lonE7)
		}
	}
	// The box is tight: a point 3 radii away along either axis is outside.
	for _, bearing := range []float64{0, math.Pi / 2, math.Pi, 3 * math.Pi / 2} {
		lat, lon := offset(-80_631_000, -348_711_000, bearing, 1_500)
		if circle.InBox(lat, lon) {
			t.Errorf("point 1500 m away at bearing %.2f is inside the box of a 500 m circle", bearing)
		}
	}
}

// TestSegmentDistance compares the result with the smallest great-circle
// distance to many points sampled along the segment, for segments up to 6 km
// from the centre.
func TestSegmentDistance(t *testing.T) {
	random := rand.New(rand.NewSource(2))
	for _, center := range centers[:6] { // the projection is not meant for the poles
		circle := NewCircle(center.latE7, center.lonE7, 500)
		for i := 0; i < 300; i++ {
			reach := 3_000.0
			if i%3 == 0 {
				reach = 6_000
			}
			latA, lonA := offset(center.latE7, center.lonE7, random.Float64()*2*math.Pi, random.Float64()*reach)
			latB, lonB := offset(center.latE7, center.lonE7, random.Float64()*2*math.Pi, random.Float64()*reach)

			want := math.Inf(1)
			const steps = 20_000
			for step := 0; step <= steps; step++ {
				f := float64(step) / steps
				lat := int32(math.Round(float64(latA) + f*float64(latB-latA)))
				deltaLon := int64(lonB) - int64(lonA)
				if deltaLon > fullLon/2 {
					deltaLon -= fullLon
				} else if deltaLon < -fullLon/2 {
					deltaLon += fullLon
				}
				lonUnits := int64(lonA) + int64(math.Round(f*float64(deltaLon)))
				if lonUnits > maxLonE7 {
					lonUnits -= fullLon
				} else if lonUnits < -maxLonE7 {
					lonUnits += fullLon
				}
				want = math.Min(want, Meters(center.latE7, center.lonE7, lat, int32(lonUnits)))
			}

			got := circle.SegmentDistance(latA, lonA, latB, lonB)
			// Sampling leaves up to half a step between a sample and the true
			// nearest point. That moves the distance by a hair for a segment
			// that passes far from the centre and by up to the half step for
			// one that passes through it; the allowance follows from
			// Pythagoras. Beyond it, 2 cm are accepted.
			halfStep := Meters(latA, lonA, latB, lonB) / steps / 2
			if math.Abs(got-want) > 0.02+math.Hypot(got, halfStep)-got {
				t.Fatalf("%s: segment (%d,%d)-(%d,%d): %.3f m, sampled %.3f m", center.name, latA, lonA, latB, lonB, got, want)
			}
			if got <= 499.9 && !circle.SegmentTouches(latA, lonA, latB, lonB) {
				t.Fatalf("%s: segment at %.2f m does not touch a 500 m circle", center.name, got)
			}
			if got > 500.1 && circle.SegmentTouches(latA, lonA, latB, lonB) {
				t.Fatalf("%s: segment at %.2f m touches a 500 m circle", center.name, got)
			}
		}
	}
}

// A long straight street whose points are all outside the circle still
// passes through it.
func TestSegmentThroughTheCircle(t *testing.T) {
	circle := NewCircle(-80_631_000, -348_711_000, 200)
	westLat, westLon := offset(-80_631_000, -348_711_000, 3*math.Pi/2, 900)
	eastLat, eastLon := offset(-80_631_000, -348_711_000, math.Pi/2, 900)
	if circle.Contains(westLat, westLon) || circle.Contains(eastLat, eastLon) {
		t.Fatal("the ends of the street must be outside the circle")
	}
	if distance := circle.SegmentDistance(westLat, westLon, eastLat, eastLon); distance > 1 {
		t.Fatalf("street through the centre is %.2f m away", distance)
	}
	if !circle.SegmentTouches(westLat, westLon, eastLat, eastLon) {
		t.Fatal("street through the centre does not touch the circle")
	}

	// A segment with both ends at the same place behaves like a point.
	if distance := circle.SegmentDistance(westLat, westLon, westLat, westLon); math.Abs(distance-900) > 1 {
		t.Fatalf("degenerate segment 900 m away measured as %.2f m", distance)
	}
	// A parallel street 1 km to the north stays outside.
	northWestLat, northWestLon := offset(westLat, westLon, 0, 1_000)
	northEastLat, northEastLon := offset(eastLat, eastLon, 0, 1_000)
	if circle.SegmentInBox(northWestLat, northWestLon, northEastLat, northEastLon) || circle.SegmentTouches(northWestLat, northWestLon, northEastLat, northEastLon) {
		t.Fatal("a street 1 km away touches a 200 m circle")
	}
}

func BenchmarkContainsOutsideBox(b *testing.B) {
	circle := NewCircle(-80_631_000, -348_711_000, 500)
	hits := 0
	for i := 0; i < b.N; i++ {
		if circle.Contains(int32(-235_505_000+i&1023), -466_333_000) {
			hits++
		}
	}
	_ = hits
}
