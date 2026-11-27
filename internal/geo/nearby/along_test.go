package nearby

import (
	"math/rand"
	"reflect"
	"testing"

	"portfolio/internal/geo/corridor"
	"portfolio/internal/geo/features"
	"portfolio/internal/geo/fullscan"
	"portfolio/internal/geo/waystore"
)

// The places near a line, from the index, are the ones a scan of everything
// finds, in the same order, with the same measures: in five parts of the
// world, with lines of short and of very long stretches, straight and
// coming back over themselves.
func TestPlacesAlongSameAsTheScan(t *testing.T) {
	worlds := []struct {
		name        string
		centerLatE7 int32
		centerLonE7 int64
	}{
		{"Recife", -80_631_000, -348_711_000},
		{"equator and Greenwich", 0, 0},
		{"Fiji, across the antimeridian", -168_000_000, 1_799_500_000},
		{"Svalbard", 782_200_000, 156_500_000},
		{"the south pole", -899_000_000, 300_000_000},
		{"Porto Alegre", -300_275_000, -512_281_000},
	}
	radii := []float64{10, 50, 200, 500, 3_000}
	all := features.Categories()
	for number, world := range worlds {
		t.Run(world.name, func(t *testing.T) {
			dir := t.TempDir()
			stores := categoryWorld(t, dir, world.centerLatE7, world.centerLonE7, 5_000, int64(number+1))
			index := buildIndex(t, dir, stores)

			random := rand.New(rand.NewSource(int64(300 + number)))
			found, pages, left, right, twice := 0, 0, 0, 0, 0
			for i := 0; i < 80; i++ {
				// A line that starts somewhere in the world and goes on in
				// steps of up to 300 m, or up to 6 km one time in four.
				latE7 := int64(world.centerLatE7) + int64(random.Intn(2_400_001)) - 1_200_000
				lonE7 := world.centerLonE7 + int64(random.Intn(2_400_001)) - 1_200_000
				var points []waystore.Point
				reach := int64(30_000)
				if i%4 == 0 {
					reach = 600_000
				}
				for count := 2 + random.Intn(40); count > 0; count-- {
					points = append(points, waystore.Point{LatE7: int32(min(max(latE7, -90*degree), 90*degree)), LonE7: wrapLon(lonE7)})
					latE7 += random.Int63n(2*reach+1) - reach
					lonE7 += random.Int63n(2*reach+1) - reach
				}
				if i%7 == 0 { // and back the way it came
					for j := len(points) - 2; j >= 0; j-- {
						points = append(points, points[j])
					}
					twice++
				}
				line := corridor.New(points)
				radius := radii[random.Intn(len(radii))]
				var categories features.CategorySet
				for picks := 1 + random.Intn(6); picks > 0; picks-- {
					categories = categories.With(all[random.Intn(len(all))])
				}
				if i%5 == 0 {
					for _, category := range all {
						categories = categories.With(category)
					}
				}

				want, err := fullscan.PlacesAlong(stores, line, radius, categories)
				if err != nil {
					t.Fatal(err)
				}
				whole, total, err := index.PlacesAlong(line, radius, categories, 0, len(want)+10)
				if err != nil {
					t.Fatal(err)
				}
				if total != len(want) || len(whole) != len(want) || (len(want) > 0 && !reflect.DeepEqual(whole, want)) {
					t.Fatalf("line %d of %d points, %g m: the index gives %d places (total %d), the scan %d\nindex %+v\n scan %+v", i, len(points), radius, len(whole), total, len(want), whole, want)
				}
				for j, place := range want {
					if place.Meters > radius || place.Along < 0 || place.Along > line.Meters() || (j > 0 && place.Along < want[j-1].Along) {
						t.Fatalf("line %d: place %d is out of place: %+v", i, j, place)
					}
					if place.Left {
						left++
					} else {
						right++
					}
				}
				// The same answer in pages.
				size := 1 + random.Intn(7)
				var joined []fullscan.AlongPlace
				for offset := 0; ; offset += size {
					page, pageTotal, err := index.PlacesAlong(line, radius, categories, offset, size)
					if err != nil {
						t.Fatal(err)
					}
					if pageTotal != len(want) || len(page) > size {
						t.Fatalf("line %d: page at %d of size %d has %d places, total %d of %d", i, offset, size, len(page), pageTotal, len(want))
					}
					joined = append(joined, page...)
					pages++
					if len(page) < size {
						break
					}
				}
				if len(joined) != len(want) || (len(want) > 0 && !reflect.DeepEqual(joined, want)) {
					t.Fatalf("line %d: the pages together give %d places, the scan %d", i, len(joined), len(want))
				}
				found += len(want)
			}
			if found < 300 || left < 100 || right < 100 || twice < 5 {
				t.Fatalf("the lines found too little to prove anything: %d places, %d to the left, %d to the right, %d lines there and back", found, left, right, twice)
			}
			t.Logf("80 lines: %d places in %d pages, %d to the left and %d to the right, all the same", found, pages, left, right)
		})
	}
}
