package nearby

import (
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"portfolio/internal/geo/features"
	"portfolio/internal/geo/fullscan"
	"portfolio/internal/geo/pbf/pbftest"
)

// categoryWorld writes stores for an invented map about 33 km across with
// places of every category, as nodes and as buildings, among objects that
// are of no category. Some places share a position, so that only the rule
// for ties puts them in order.
func categoryWorld(t testing.TB, dir string, centerLatE7 int32, centerLonE7 int64, places int, seed int64) fullscan.Stores {
	t.Helper()
	random := rand.New(rand.NewSource(seed))
	const spread = 1_500_000 // 0.15 degree to each side
	position := func() (int32, int32) {
		latE7 := int64(centerLatE7) + int64(random.Intn(2*spread+1)) - spread
		latE7 = min(max(latE7, -90*degree), 90*degree)
		return int32(latE7), wrapLon(centerLonE7 + int64(random.Intn(2*spread+1)) - spread)
	}
	all := features.Categories()
	// tagsOf returns the tags of an object: of a category, most of the time.
	tagsOf := func(i int) [][2]string {
		var pairs [][2]string
		switch choice := random.Intn(10); {
		case choice < 7:
			category := all[random.Intn(len(all))]
			key := "amenity"
			if category == features.CategoryBakery || category == features.CategorySupermarket || category == features.CategoryLottery {
				key = "shop"
			}
			pairs = append(pairs, [2]string{key, category.ID()})
		case choice < 8:
			pairs = append(pairs, [2]string{"amenity", "cafe"}) // no category
		case choice < 9:
			pairs = append(pairs, [2]string{"shop", "bakery"}, [2]string{"amenity", "fuel"}) // two at once: the amenity decides
		default:
			pairs = append(pairs, [2]string{"highway", "bus_stop"}) // indexed, but of no category
		}
		switch random.Intn(4) {
		case 0:
			pairs = append(pairs, [2]string{"name", fmt.Sprintf("Lugar %d", i)})
		case 1:
			pairs = append(pairs, [2]string{"brand", fmt.Sprintf("Rede %d", i%7)})
		case 2:
			pairs = append(pairs, [2]string{"operator", "Prefeitura"}, [2]string{"name", ""})
		}
		return pairs
	}

	var nodes []pbftest.Node
	nextID := int64(100)
	addNode := func(latE7, lonE7 int32, pairs [][2]string) int64 {
		nextID += int64(1 + random.Intn(40))
		nodes = append(nodes, pbftest.Node{ID: nextID, LatE7: latE7, LonE7: lonE7, Tags: pairs})
		return nextID
	}
	var ways []pbftest.Way
	wayID := int64(10)
	for i := 0; i < places; i++ {
		latE7, lonE7 := position()
		switch random.Intn(10) {
		case 0, 1: // a building: four corners around the position, closed
			const half = 300 // about 30 m
			wayID += int64(1 + random.Intn(30))
			way := pbftest.Way{ID: wayID, Tags: tagsOf(i)}
			for _, corner := range [][2]int32{{-half, -half}, {-half, half}, {half, half}, {half, -half}} {
				way.Refs = append(way.Refs, addNode(
					int32(min(max(int64(latE7)+int64(corner[0]), -90*degree), 90*degree)), wrapLon(int64(lonE7)+int64(corner[1])), nil))
			}
			way.Refs = append(way.Refs, way.Refs[0])
			if random.Intn(15) == 0 {
				way.Refs = []int64{9_000_000_000} // every corner outside the file: a place with no position
			}
			ways = append(ways, way)
		case 2: // two places on the same spot
			addNode(latE7, lonE7, tagsOf(i))
			addNode(latE7, lonE7, tagsOf(i))
		default:
			addNode(latE7, lonE7, tagsOf(i))
		}
	}
	return importWorld(t, dir, nodes, ways, nil)
}

// TestPlacesSameAsTheScan: for every query, the index gives the places the
// full scan gives, in the same order, whole and page by page.
func TestPlacesSameAsTheScan(t *testing.T) {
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
	radii := []float64{0, 60, 300, 2_000, 12_000}
	all := features.Categories()
	for number, world := range worlds {
		t.Run(world.name, func(t *testing.T) {
			dir := t.TempDir()
			stores := categoryWorld(t, dir, world.centerLatE7, world.centerLonE7, 5_000, int64(number+1))
			index := buildIndex(t, dir, stores)
			if err := index.Verify(); err != nil {
				t.Fatal(err)
			}

			random := rand.New(rand.NewSource(int64(200 + number)))
			found, pages, ties, named := 0, 0, 0, 0
			seen := map[features.Category]bool{}
			for i := 0; i < 120; i++ {
				latE7 := int64(world.centerLatE7) + int64(random.Intn(3_400_001)) - 1_700_000
				query := fullscan.PlaceQuery{
					LatE7:  int32(min(max(latE7, -90*degree), 90*degree)),
					LonE7:  wrapLon(world.centerLonE7 + int64(random.Intn(3_400_001)) - 1_700_000),
					Radius: radii[random.Intn(len(radii))],
				}
				for picks := 1 + random.Intn(4); picks > 0; picks-- {
					query.Categories = query.Categories.With(all[random.Intn(len(all))])
				}
				if i%10 == 0 { // every category at once
					for _, category := range all {
						query.Categories = query.Categories.With(category)
					}
				}
				want, err := fullscan.Places(stores, query)
				if err != nil {
					t.Fatal(err)
				}

				whole, total, err := index.Places(query, 0, len(want)+10)
				if err != nil {
					t.Fatal(err)
				}
				if total != len(want) || len(whole) != len(want) || (len(want) > 0 && !reflect.DeepEqual(whole, want)) {
					t.Fatalf("query %+v: the index gives %d places (total %d), the scan %d\nindex %+v\n scan %+v", query, len(whole), total, len(want), whole, want)
				}
				// The same answer in pages of a size that does not divide it.
				size := 1 + random.Intn(7)
				var joined []fullscan.CategoryPlace
				for offset := 0; ; offset += size {
					page, pageTotal, err := index.Places(query, offset, size)
					if err != nil {
						t.Fatal(err)
					}
					if pageTotal != len(want) || len(page) > size || (len(page) < size && offset+len(page) != len(want)) {
						t.Fatalf("query %+v: page at %d of size %d has %d places, total %d of %d", query, offset, size, len(page), pageTotal, len(want))
					}
					joined = append(joined, page...)
					if len(page) < size { // the last page, which may be empty
						break
					}
					pages++
				}
				if len(joined) != len(want) || (len(want) > 0 && !reflect.DeepEqual(joined, want)) {
					t.Fatalf("query %+v: the pages put together are not the answer", query)
				}

				found += len(want)
				for position, place := range want {
					seen[place.Category] = true
					if !query.Categories.Has(place.Category) || place.Meters > query.Radius {
						t.Fatalf("query %+v: the scan itself answered %+v", query, place)
					}
					if place.Name != "" {
						named++
					}
					if position > 0 && want[position-1].Meters == place.Meters {
						ties++
					}
				}
			}
			if found < 3_000 || pages < 800 || ties < 20 || named < 500 || len(seen) != len(all) {
				t.Fatalf("the queries found too little to prove anything: %d places, %d pages, %d ties, %d names, %d of %d categories",
					found, pages, ties, named, len(seen), len(all))
			}
			t.Logf("%d places in %d pages, %d ties in distance, all the same as the scan; index of %d places", found, pages, ties, index.PlaceCount())
		})
	}
}

func TestPlacesPagesAndEdges(t *testing.T) {
	dir := t.TempDir()
	// Five pharmacies in a row going north from the origin, 100 m apart more
	// or less, a bakery among them and a pharmacy just across the limit.
	const step = 9_000 // 0.0009 degree of latitude: 100.08 m
	nodes := []pbftest.Node{}
	for i := int32(0); i < 5; i++ {
		nodes = append(nodes, pbftest.Node{ID: int64(10 + i), LatE7: i * step, LonE7: 0,
			Tags: [][2]string{{"amenity", "pharmacy"}, {"name", fmt.Sprintf("Farmácia %d", i)}}})
	}
	nodes = append(nodes,
		pbftest.Node{ID: 20, LatE7: step / 2, LonE7: 0, Tags: [][2]string{{"shop", "bakery"}}},
		pbftest.Node{ID: 21, LatE7: 5 * step, LonE7: 0, Tags: [][2]string{{"amenity", "pharmacy"}}})
	// Far from those, a pharmacy that is a point and one that is a building
	// whose centre is that very point: the same distance from anywhere.
	const far = 100 * step
	nodes = append(nodes, pbftest.Node{ID: 50, LatE7: far, LonE7: 0, Tags: [][2]string{{"amenity", "pharmacy"}}})
	for i, corner := range [][2]int32{{-200, -200}, {-200, 200}, {200, 200}, {200, -200}} {
		nodes = append(nodes, pbftest.Node{ID: int64(60 + i), LatE7: far + corner[0], LonE7: corner[1]})
	}
	building := pbftest.Way{ID: 5, Refs: []int64{60, 61, 62, 63, 60}, Tags: [][2]string{{"amenity", "pharmacy"}}}
	stores := importWorld(t, dir, nodes, []pbftest.Way{building}, nil)
	index := buildIndex(t, dir, stores)
	if index.PlaceCount() != 9 {
		t.Fatalf("%d places indexed, want 9", index.PlaceCount())
	}

	pharmacies := features.CategorySet(0).With(features.CategoryPharmacy)
	ids := func(places []fullscan.CategoryPlace) string {
		var list []string
		for _, place := range places {
			list = append(list, fmt.Sprint(place.ID))
		}
		return strings.Join(list, " ")
	}
	query := fullscan.PlaceQuery{Radius: 450, Categories: pharmacies}
	cases := []struct {
		offset, limit int
		want          string
		total         int
	}{
		{0, 10, "10 11 12 13 14", 5},
		{0, 2, "10 11", 5},
		{2, 2, "12 13", 5},
		{4, 2, "14", 5},
		{5, 2, "", 5},
		{99, 2, "", 5},
		{0, 0, "", 5},
		{-3, 1, "10", 5}, // before the start is the start
		{1, -1, "", 5},
	}
	for _, test := range cases {
		page, total, err := index.Places(query, test.offset, test.limit)
		if err != nil || ids(page) != test.want || total != test.total {
			t.Errorf("offset %d, limit %d: %q of %d (%v), want %q of %d", test.offset, test.limit, ids(page), total, err, test.want, test.total)
		}
	}

	// At the same distance, the point comes before the building, though the
	// building has the smaller id; and the scan says the same.
	tie := fullscan.PlaceQuery{LatE7: far + 300, LonE7: 100, Radius: 50, Categories: pharmacies}
	pair, total, err := index.Places(tie, 0, 10)
	scanned, scanErr := fullscan.Places(stores, tie)
	if err != nil || scanErr != nil || total != 2 || len(pair) != 2 || pair[0].Meters != pair[1].Meters ||
		pair[0].Object != "node" || pair[0].ID != 50 || pair[1].Object != "way" || pair[1].ID != 5 || !reflect.DeepEqual(pair, scanned) {
		t.Errorf("a point and a building at the same distance: %+v (%v), the scan %+v (%v)", pair, err, scanned, scanErr)
	}

	// The limit of the circle is inside it: 400.3 m with a radius of 400.4,
	// and out with 400.2.
	first, _, _ := index.Places(fullscan.PlaceQuery{Radius: 400.4, Categories: pharmacies}, 0, 10)
	second, _, _ := index.Places(fullscan.PlaceQuery{Radius: 400.2, Categories: pharmacies}, 0, 10)
	if ids(first) != "10 11 12 13 14" || ids(second) != "10 11 12 13" {
		t.Errorf("around 400 m: %q and %q", ids(first), ids(second))
	}
	// Another category, two at once, none.
	bakeries := features.CategorySet(0).With(features.CategoryBakery)
	both, _, _ := index.Places(fullscan.PlaceQuery{Radius: 150, Categories: pharmacies.With(features.CategoryBakery)}, 0, 10)
	only, _, _ := index.Places(fullscan.PlaceQuery{Radius: 150, Categories: bakeries}, 0, 10)
	none, total, _ := index.Places(fullscan.PlaceQuery{Radius: 150}, 0, 10)
	if ids(both) != "10 20 11" || ids(only) != "20" || len(none) != 0 || total != 0 {
		t.Errorf("by category: %q, %q, %d of %d", ids(both), ids(only), len(none), total)
	}
	if len(both) == 3 && (both[1].Category != features.CategoryBakery || both[0].Name != "Farmácia 0" || both[1].Name != "" || both[1].Object != "node") {
		t.Errorf("what the places are: %+v", both)
	}
}

func TestPlacesFileIsChecked(t *testing.T) {
	dir := t.TempDir()
	stores := categoryWorld(t, dir, -80_631_000, -348_711_000, 600, 31)
	index := buildIndex(t, dir, stores)
	if index.PlaceCount() < 300 {
		t.Fatalf("only %d places", index.PlaceCount())
	}
	path := filepath.Join(dir, placesFileName)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	damage := func(name string, change func(file []byte) []byte, atOpen bool) {
		t.Helper()
		if err := os.WriteFile(path, change(append([]byte(nil), data...)), 0o644); err != nil {
			t.Fatal(err)
		}
		opened, err := Open(dir, stores)
		if atOpen {
			if !errors.Is(err, ErrCorrupt) {
				t.Errorf("%s: Open = %v, want ErrCorrupt", name, err)
			}
			if err == nil {
				opened.Close()
			}
			return
		}
		if err != nil {
			t.Fatalf("%s: Open = %v", name, err)
		}
		if err := opened.Verify(); !errors.Is(err, ErrCorrupt) {
			t.Errorf("%s: Verify = %v, want ErrCorrupt", name, err)
		}
		opened.Close()
	}
	damage("a byte short", func(file []byte) []byte { return file[:len(file)-1] }, true)
	damage("out of order", func(file []byte) []byte {
		first := append([]byte(nil), file[:placeSize]...)
		copy(file[:placeSize], file[len(file)-placeSize:])
		copy(file[len(file)-placeSize:], first)
		return file
	}, false)
	damage("no category", func(file []byte) []byte { file[4] = 0; return file }, false)
	damage("a category that does not exist", func(file []byte) []byte { file[4] = 200; return file }, false)
	damage("neither node nor way", func(file []byte) []byte { file[5] = 2; return file }, false)

	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	// An index made with another list of categories is not opened: its
	// numbers would be read as other things.
	metaPath := filepath.Join(dir, metaFileName)
	info, err := os.ReadFile(metaPath)
	if err != nil {
		t.Fatal(err)
	}
	changed := strings.Replace(string(info), `"pharmacy"`, `"chemist"`, 1)
	if changed == string(info) {
		t.Fatal("the meta file does not list the categories")
	}
	if err := os.WriteFile(metaPath, []byte(changed), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dir, stores); err == nil || !strings.Contains(err.Error(), "other categories") {
		t.Errorf("Open with another list of categories = %v", err)
	}
	if err := os.WriteFile(metaPath, info, 0o644); err != nil {
		t.Fatal(err)
	}
	// And the index of before this file existed is asked to be built again.
	// So is the one of before the buildings were in the index.
	for _, before := range []int{2, 3} {
		older := strings.Replace(string(info), fmt.Sprintf(`"format_version": %d`, FormatVersion), fmt.Sprintf(`"format_version": %d`, before), 1)
		if older == string(info) {
			t.Fatal("the meta file does not say the format version of this program")
		}
		if err := os.WriteFile(metaPath, []byte(older), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(dir, stores); err == nil || !strings.Contains(err.Error(), fmt.Sprintf("format version %d", before)) {
			t.Errorf("Open of an index of format %d = %v", before, err)
		}
	}
}

func BenchmarkPlaces(b *testing.B) {
	dir := b.TempDir()
	stores := categoryWorld(b, dir, -80_631_000, -348_711_000, 40_000, 1)
	index := buildIndex(b, dir, stores)
	random := rand.New(rand.NewSource(1))
	queries := make([]fullscan.PlaceQuery, 1024)
	for i := range queries {
		queries[i] = fullscan.PlaceQuery{
			LatE7: -80_631_000 + int32(random.Intn(2_000_001)) - 1_000_000, LonE7: -348_711_000 + int32(random.Intn(2_000_001)) - 1_000_000,
			Radius: 300, Categories: features.CategorySet(0).With(features.CategoryPharmacy).With(features.CategoryBank),
		}
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, err := index.Places(queries[i%len(queries)], 0, 20); err != nil {
			b.Fatal(err)
		}
	}
}
