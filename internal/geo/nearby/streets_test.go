package nearby

import (
	"fmt"
	"math/rand"
	"reflect"
	"testing"

	"portfolio/internal/geo/fullscan"
	"portfolio/internal/geo/fuzzy"
	"portfolio/internal/geo/pbf/pbftest"
)

// The words the streets of the invented maps are named with: several a
// mistake or two away from each other.
var (
	streetKinds = []string{"Rua", "Rua", "Rua", "Avenida", "Travessa", "Beco", "RUA", ""}
	streetLinks = []string{"", "", "da", "do", "de", "dos"}
	streetNames = []string{"Aurora", "Áurea", "Aurea", "Auroras", "Amora", "Aroeira", "Sol", "Sul", "Sal", "São João", "Sao Joao", "San Juan",
		"Conselheiro Aguiar", "Conselheiro Aguilar", "Conselheira Aguiar", "Um", "Dois", "7 de Setembro", "17 de Setembro", "Marquês de Olinda", "Marques de Olinda"}
)

// streetWorld writes stores for an invented map about 33 km across, centred
// on the given point, made of named streets: each drawn in one to five
// pieces, end to end or with a gap, in either direction, some closed, some
// with a piece across the whole map, some of a single point, and among them
// ways with a name that are not streets and streets with no name.
func streetWorld(t testing.TB, dir string, centerLatE7 int32, centerLonE7 int64, streets int, seed int64) fullscan.Stores {
	t.Helper()
	random := rand.New(rand.NewSource(seed))
	const spread = 1_500_000 // 0.15 degree to each side
	var nodes []pbftest.Node
	nextID := int64(100)
	addNode := func(latE7, lonE7 int32) int64 {
		nextID += int64(1 + random.Intn(40))
		nodes = append(nodes, pbftest.Node{ID: nextID, LatE7: latE7, LonE7: lonE7})
		return nextID
	}
	var ways []pbftest.Way
	wayID := int64(10)
	for i := 0; i < streets; i++ {
		name := streetNames[random.Intn(len(streetNames))]
		if link := streetLinks[random.Intn(len(streetLinks))]; link != "" {
			name = link + " " + name
		}
		if kind := streetKinds[random.Intn(len(streetKinds))]; kind != "" {
			name = kind + " " + name
		}
		latE7 := int32(min(max(int64(centerLatE7)+int64(random.Intn(2*spread+1))-spread, -90*degree), 90*degree))
		lonE7 := wrapLon(centerLonE7 + int64(random.Intn(2*spread+1)) - spread)
		last := addNode(latE7, lonE7)
		for pieces := 1 + random.Intn(5); pieces > 0; pieces-- {
			wayID += int64(1 + random.Intn(30))
			way := pbftest.Way{ID: wayID, Refs: []int64{last}, Tags: [][2]string{{"highway", "residential"}, {"name", name}}}
			for steps := random.Intn(6); steps > 0; steps-- {
				stride := 20_000 // up to 0.002 degree, about 200 m
				if random.Intn(40) == 0 {
					stride = 2 * spread // across the map: a line through dozens of cells
				}
				latE7 = int32(min(max(int64(latE7)+int64(random.Intn(2*stride+1)-stride), -90*degree), 90*degree))
				lonE7 = wrapLon(int64(lonE7) + int64(random.Intn(2*stride+1)-stride))
				way.Refs = append(way.Refs, addNode(latE7, lonE7))
			}
			last = way.Refs[len(way.Refs)-1]
			switch random.Intn(24) {
			case 0:
				way.Tags = [][2]string{{"building", "yes"}, {"name", name}} // a name, and not a street
			case 1:
				way.Tags = [][2]string{{"highway", "residential"}} // a street, and no name
			case 2:
				way.Tags = [][2]string{{"highway", "footway"}, {"name", ""}}
			case 3:
				if len(way.Refs) > 2 {
					way.Refs = append(way.Refs, way.Refs[0]) // closed
				}
			case 4:
				way.Refs = append(way.Refs, 9_000_000_000) // a node that is not in the file
			case 5:
				last = addNode(latE7+300, lonE7) // a gap of a few metres before the next piece
			}
			if random.Intn(3) == 0 {
				for a, b := 0, len(way.Refs)-1; a < b; a, b = a+1, b-1 {
					way.Refs[a], way.Refs[b] = way.Refs[b], way.Refs[a] // drawn the other way
				}
			}
			ways = append(ways, way)
		}
	}
	return importWorld(t, dir, nodes, ways, nil)
}

// mistyped returns a name with so many mistakes typed into it.
func mistyped(random *rand.Rand, name string, mistakes int) string {
	letters := []rune(name)
	for ; mistakes > 0 && len(letters) > 1; mistakes-- {
		at := random.Intn(len(letters) - 1)
		switch random.Intn(4) {
		case 0:
			letters = append(letters[:at], letters[at+1:]...)
		case 1:
			letters = append(letters[:at], append([]rune{rune('a' + random.Intn(26))}, letters[at:]...)...)
		case 2:
			letters[at] = rune('a' + random.Intn(26))
		default:
			letters[at], letters[at+1] = letters[at+1], letters[at]
		}
	}
	return string(letters)
}

// TestStreetsNamedSameAsTheScan: on invented maps in awkward parts of the
// world, every search in a box gets from the index what the full scan
// answers, whole and in pages.
func TestStreetsNamedSameAsTheScan(t *testing.T) {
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
	sides := []int64{2_000, 30_000, 300_000, 1_200_000, 3_000_000} // from 20 m to 0.3 degree
	for number, world := range worlds {
		t.Run(world.name, func(t *testing.T) {
			dir := t.TempDir()
			stores := streetWorld(t, dir, world.centerLatE7, world.centerLonE7, 1_500, int64(number+1))
			index := buildIndex(t, dir, stores)

			random := rand.New(rand.NewSource(int64(200 + number)))
			streets, lines, joined, across, withErrors := 0, 0, 0, 0, 0
			for round := 0; round < 600; round++ {
				// A box of two sides chosen apart, around a point of the map.
				lat := int64(world.centerLatE7) + int64(random.Intn(3_400_001)) - 1_700_000
				lon := world.centerLonE7 + int64(random.Intn(3_400_001)) - 1_700_000
				high, wide := sides[random.Intn(len(sides))], sides[random.Intn(len(sides))]
				box := fullscan.Box{
					South: int32(min(max(lat-high/2, -90*degree), 90*degree)), North: int32(min(max(lat+high/2, -90*degree), 90*degree)),
					West: wrapLon(lon - wide/2), East: wrapLon(lon + wide/2),
				}
				if box.West > box.East {
					across++
				}
				typed := streetNames[random.Intn(len(streetNames))]
				if random.Intn(3) == 0 {
					typed = streetKinds[random.Intn(len(streetKinds))] + " " + streetLinks[random.Intn(len(streetLinks))] + " " + typed
				}
				typed = mistyped(random, typed, random.Intn(3))
				query, ok := fuzzy.NewQuery(typed, random.Intn(3))
				if !ok {
					continue
				}

				want, err := fullscan.StreetsNamed(stores, box, query)
				if err != nil {
					t.Fatal(err)
				}
				got, total, err := index.StreetsNamed(box, query, 0, len(want)+5)
				if err != nil {
					t.Fatal(err)
				}
				if total != len(want) || len(got) != len(want) || (len(want) > 0 && !reflect.DeepEqual(got, want)) {
					t.Fatalf("%q in the box %+v: the streets differ (total %d)\nindex %s\n scan %s", typed, box, total, told(got), told(want))
				}
				// A page of it: the same streets, counted from the same place.
				offset, limit := random.Intn(len(want)+2), random.Intn(4)
				page, total, err := index.StreetsNamed(box, query, offset, limit)
				first := min(offset, len(want))
				if rest := want[first:min(first+limit, len(want))]; err != nil || total != len(want) || len(page) != len(rest) || (len(rest) > 0 && !reflect.DeepEqual(page, rest)) {
					t.Fatalf("%q in the box %+v, %d from %d on: (%v, total %d)\nindex %s\n scan %s", typed, box, limit, offset, err, total, told(page), told(rest))
				}
				for _, street := range want {
					streets++
					lines += len(street.Lines)
					if street.Errors > 0 {
						withErrors++
					}
					for _, line := range street.Lines {
						if len(line.Points) > 7 {
							joined++ // longer than any one piece: put end to end
						}
					}
				}
			}
			if streets < 1_000 || withErrors < 300 || joined < 100 {
				t.Fatalf("the searches found too little to prove anything: %d streets, %d of them with mistakes, %d lines made of several pieces", streets, withErrors, joined)
			}
			if world.centerLonE7 > 179*degree && across < 50 {
				t.Fatalf("only %d boxes across the antimeridian", across)
			}
			t.Logf("%d streets in %d lines (%d of several pieces), %d with mistakes, %d boxes across the antimeridian: all the same", streets, lines, joined, withErrors, across)
		})
	}
}

// told writes streets short enough to read in a failure.
func told(streets []fullscan.NamedStreet) string {
	text := ""
	for _, street := range streets {
		text += fmt.Sprintf("\n  %q, %d mistakes:", street.Name, street.Errors)
		for _, line := range street.Lines {
			text += fmt.Sprintf(" [%d points, %.1f m, from %v]", len(line.Points), line.Meters, line.Points[0])
		}
	}
	return text
}

// A page out of range, and limits that make no sense, give nothing and
// still count.
func TestStreetsNamedPages(t *testing.T) {
	dir := t.TempDir()
	stores := streetWorld(t, dir, -80_631_000, -348_711_000, 400, 9)
	index := buildIndex(t, dir, stores)
	box := fullscan.Box{South: -82_500_000, West: -350_500_000, North: -79_000_000, East: -347_000_000}
	query, _ := fuzzy.NewQuery("rua", 0)
	all, total, err := index.StreetsNamed(box, query, 0, 10_000)
	if err != nil || total < 20 || len(all) != total {
		t.Fatalf("all of them: %d of %d, %v", len(all), total, err)
	}
	for _, test := range []struct{ offset, limit, want int }{
		{0, 0, 0}, {0, -1, 0}, {-5, 2, 2}, {total, 5, 0}, {total + 10, 5, 0}, {total - 1, 5, 1}, {3, 4, 4},
	} {
		page, counted, err := index.StreetsNamed(box, query, test.offset, test.limit)
		if err != nil || counted != total || len(page) != test.want {
			t.Errorf("%d from %d on: %d streets of %d, %v; want %d of %d", test.limit, test.offset, len(page), counted, err, test.want, total)
		}
		if first := max(test.offset, 0); len(page) > 0 && !reflect.DeepEqual(page, all[first:first+len(page)]) {
			t.Errorf("%d from %d on: not the streets at that place of the whole answer", test.limit, test.offset)
		}
	}
	// A box that goes all the way around the Earth, from a meridian to just
	// west of it in the same cell of the grid, has every street of the map,
	// each with all its pieces.
	around := fullscan.Box{South: -90 * degree, West: -348_050_000, North: 90 * degree, East: -348_050_100}
	scanned, err := fullscan.StreetsNamed(stores, around, query)
	if err != nil || len(scanned) < total {
		t.Fatalf("a box around the Earth, by the scan: %d streets, %v; a part of the map has %d", len(scanned), err, total)
	}
	if page, counted, err := index.StreetsNamed(around, query, 0, 10_000); err != nil || counted != len(scanned) || !reflect.DeepEqual(page, scanned) {
		t.Errorf("a box around the Earth: %d streets of %d, %v; the scan found %d", len(page), counted, err, len(scanned))
	}
	// A box with nothing in it, and a name no street has.
	if page, counted, err := index.StreetsNamed(fullscan.Box{South: 100_000_000, West: 100_000_000, North: 101_000_000, East: 101_000_000}, query, 0, 10); err != nil || counted != 0 || page != nil {
		t.Errorf("an empty box: %v, %d, %v", page, counted, err)
	}
	nothing, _ := fuzzy.NewQuery("xyzzyx", 2)
	if page, counted, err := index.StreetsNamed(box, nothing, 0, 10); err != nil || counted != 0 || page != nil {
		t.Errorf("a name no street has: %v, %d, %v", page, counted, err)
	}
}

func BenchmarkStreetsNamed(b *testing.B) {
	dir := b.TempDir()
	stores := streetWorld(b, dir, -80_631_000, -348_711_000, 20_000, 5)
	index := buildIndex(b, dir, stores)
	box := fullscan.Box{South: -82_131_000, West: -350_211_000, North: -79_131_000, East: -347_211_000} // the whole map: 0.3 degree a side
	query, _ := fuzzy.NewQuery("conselhero aguiar", 1)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, err := index.StreetsNamed(box, query, 0, 20); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric(float64(len(index.StreetsInBox(box.South, box.West, box.North, box.East))), "ways")
}
