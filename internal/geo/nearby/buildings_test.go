package nearby

import (
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"portfolio/internal/geo/distance"
	"portfolio/internal/geo/features"
	"portfolio/internal/geo/fullscan"
	"portfolio/internal/geo/pbf/pbftest"
	"portfolio/internal/geo/tags"
	"portfolio/internal/geo/waystore"
)

// buildingWorld writes stores for an invented map about 33 km across,
// centred on the given point, made of buildings: outlines of three to eight
// points, most of them closed, some dozens of metres across and a few as
// large as a block, bunched in towns so that many share a cell. Among them
// are ways that are not buildings: with building=no, with building:part
// only, a street, and outlines of fewer than three points.
func buildingWorld(t testing.TB, dir string, centerLatE7 int32, centerLonE7 int64, buildings int, seed int64) fullscan.Stores {
	t.Helper()
	random := rand.New(rand.NewSource(seed))
	const spread = 1_500_000 // 0.15 degree to each side
	var nodes []pbftest.Node
	nextID := int64(100)
	addNode := func(latE7 int64, lonE7 int64) int64 {
		nextID += int64(1 + random.Intn(40))
		nodes = append(nodes, pbftest.Node{ID: nextID, LatE7: int32(min(max(latE7, -90*degree), 90*degree)), LonE7: wrapLon(lonE7)})
		return nextID
	}
	kinds := []string{"yes", "yes", "yes", "house", "apartments", "commercial", "school", "no"}
	levels := []string{"", "", "", "1", "3", "12", "2.5", "2,5", "zero", "0", "-2", "5000"}
	heights := []string{"", "", "", "6", "12 m", "30.5", "7,5m", " 9 ", "40 ft", "0", "tall"}
	names := []string{"", "", "", "Edifício Aurora", "Mercado", "Escola Sete de Setembro"}

	var ways []pbftest.Way
	wayID := int64(10)
	townLat, townLon := int64(centerLatE7), centerLonE7
	for i := 0; i < buildings; i++ {
		if i%60 == 0 { // another town
			townLat = int64(centerLatE7) + int64(random.Intn(2*spread+1)) - spread
			townLon = centerLonE7 + int64(random.Intn(2*spread+1)) - spread
		}
		latE7 := townLat + int64(random.Intn(60_001)) - 30_000 // within 300 m or so of the middle of the town
		lonE7 := townLon + int64(random.Intn(60_001)) - 30_000
		size := 600 // up to 60 m across
		if random.Intn(30) == 0 {
			size = 12_000 // a block, or a shed across a cell or two
		}
		wayID += int64(1 + random.Intn(30))
		way := pbftest.Way{ID: wayID}
		for corners := 3 + random.Intn(6); corners > 0; corners-- {
			way.Refs = append(way.Refs, addNode(latE7+int64(random.Intn(size+1)), lonE7+int64(random.Intn(size+1))))
		}
		switch random.Intn(20) {
		case 0:
			way.Refs = way.Refs[:2] // two points are no outline
		case 1:
			// left open: an outline all the same
		default:
			way.Refs = append(way.Refs, way.Refs[0])
		}
		switch random.Intn(25) {
		case 0:
			way.Tags = [][2]string{{"building:part", "yes"}, {"building:levels", "4"}}
		case 1:
			way.Tags = [][2]string{{"highway", "residential"}, {"name", "Rua do Mercado"}}
		default:
			way.Tags = [][2]string{{"building", kinds[random.Intn(len(kinds))]}}
			for key, values := range map[string][]string{"building:levels": levels, "height": heights, "name": names} {
				if value := values[random.Intn(len(values))]; value != "" {
					way.Tags = append(way.Tags, [2]string{key, value})
				}
			}
			slices.SortFunc(way.Tags, func(a, b [2]string) int { return cmp.Compare(a[0], b[0]) }) // the order a map gives is not that of the file
		}
		ways = append(ways, way)
	}
	return importWorld(t, dir, nodes, ways, nil)
}

// scanBuildings answers the question of Index.Buildings by reading every
// way of the store.
func scanBuildings(t testing.TB, stores fullscan.Stores, latE7, lonE7 int32, radius float64) []Building {
	t.Helper()
	circle := distance.NewCircle(latE7, lonE7, radius)
	var found []Building
	err := stores.Ways.Each(func(_ int, way waystore.Way, wayTags []tags.Tag) bool {
		if len(way.Points) < 3 || !features.IsBuilding(wayTags) {
			return true
		}
		centreLat, centreLon := fullscan.BoxCenter(way.Points)
		if !circle.Contains(centreLat, centreLon) {
			return true
		}
		levels, height := features.BuildingSize(wayTags)
		found = append(found, Building{
			ID: way.ID, Name: features.Get(wayTags, "name"), Kind: features.Get(wayTags, "building"), Levels: levels, Height: height,
			LatE7: centreLat, LonE7: centreLon, Points: slices.Clone(way.Points), Meters: circle.Distance(centreLat, centreLon),
		})
		return true
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.SortFunc(found, func(a, b Building) int { return cmp.Or(cmp.Compare(a.Meters, b.Meters), cmp.Compare(a.ID, b.ID)) })
	return found
}

// On invented maps in awkward parts of the world, the buildings the index
// finds around a point are those a reading of every way finds, in the same
// order and with the same of everything, page by page.
func TestBuildingsAgainstScan(t *testing.T) {
	worlds := []struct {
		name        string
		centerLatE7 int32
		centerLonE7 int64
	}{
		{"Porto Alegre", -300_275_000, -512_281_000},
		{"equator and Greenwich", 0, 0},
		{"Fiji, across the antimeridian", -168_000_000, 1_799_500_000},
		{"Svalbard", 782_200_000, 156_500_000},
		{"the south pole", -899_000_000, 300_000_000},
	}
	for number, world := range worlds {
		t.Run(world.name, func(t *testing.T) {
			dir := t.TempDir()
			stores := buildingWorld(t, dir, world.centerLatE7, world.centerLonE7, 4_000, int64(number+1))
			index := buildIndex(t, dir, stores)
			if err := index.Verify(); err != nil {
				t.Fatal(err)
			}
			everything := scanBuildings(t, stores, world.centerLatE7, wrapLon(world.centerLonE7), 40_000_000)
			if index.BuildingCount() != len(everything) || len(everything) < 3_000 {
				t.Fatalf("the index has %d buildings and the map %d", index.BuildingCount(), len(everything))
			}

			random := rand.New(rand.NewSource(int64(200 + number)))
			found, pages := 0, 0
			for i := 0; i < 300; i++ {
				// Around a building of the map, most of the time: an
				// invented point is seldom near anything.
				latE7 := int32(min(max(int64(world.centerLatE7)+int64(random.Intn(3_400_001))-1_700_000, -90*degree), 90*degree))
				lonE7 := wrapLon(world.centerLonE7 + int64(random.Intn(3_400_001)) - 1_700_000)
				if i%4 != 0 {
					near := everything[random.Intn(len(everything))]
					latE7 = int32(min(max(int64(near.LatE7)+int64(random.Intn(20_001))-10_000, -90*degree), 90*degree))
					lonE7 = wrapLon(int64(near.LonE7) + int64(random.Intn(20_001)) - 10_000)
				}
				radius := []float64{1, 30, 150, 300, 1_000, 4_000}[random.Intn(6)]
				want := scanBuildings(t, stores, latE7, lonE7, radius)
				offset, limit := 0, 1_000_000
				if random.Intn(2) == 0 {
					offset, limit = random.Intn(len(want)+2), random.Intn(40)
				}
				page, total, err := index.Buildings(latE7, lonE7, radius, offset, limit)
				if err != nil {
					t.Fatal(err)
				}
				wantPage := want[min(offset, len(want)):min(offset+limit, len(want))]
				if total != len(want) || len(page) != len(wantPage) {
					t.Fatalf("%d, %d within %.0f m, from %d on, %d at most: %d of %d buildings, want %d of %d", latE7, lonE7, radius, offset, limit, len(page), total, len(wantPage), len(want))
				}
				for at := range page {
					if !reflect.DeepEqual(page[at], wantPage[at]) {
						t.Fatalf("%d, %d within %.0f m, building %d of the page:\n got %+v\nwant %+v", latE7, lonE7, radius, at, page[at], wantPage[at])
					}
				}
				found += len(page)
				if len(page) > 0 {
					pages++
				}
			}
			if pages < 120 || found < 3_000 {
				t.Errorf("only %d of the questions found buildings, %d in all: the test asks too little", pages, found)
			}
		})
	}
}

// What a building is told with, to the letter, on a map of four ways.
func TestBuildings(t *testing.T) {
	dir := t.TempDir()
	// Around 30 degrees south, 51 degrees west. One unit of latitude is
	// 1.11 cm.
	at := func(id int64, north, east int32) pbftest.Node {
		return pbftest.Node{ID: id, LatE7: -300_000_000 + north, LonE7: -510_000_000 + east}
	}
	nodes := []pbftest.Node{
		at(1, 0, 0), at(2, 0, 2000), at(3, 1000, 2000), at(4, 1000, 0), // a house, 22 m by 11 m
		at(5, 9000, 0), at(6, 9000, 1000), at(7, 10000, 500), // a tower, 100 m north of it
		at(8, 500, 500), at(9, 600, 600), at(10, 500, 700), // inside the house: a part of it, and no building
		at(11, 0, 50000), at(12, 0, 51000), at(13, 1000, 50500), // 477 m east
	}
	ways := []pbftest.Way{
		{ID: 21, Refs: []int64{1, 2, 3, 4, 1}, Tags: [][2]string{{"building", "house"}, {"name", "Casa"}}},
		{ID: 22, Refs: []int64{5, 6, 7, 5}, Tags: [][2]string{{"building", "apartments"}, {"building:levels", "12"}, {"height", "36.5 m"}}},
		{ID: 23, Refs: []int64{8, 9, 10, 8}, Tags: [][2]string{{"building:part", "yes"}}},
		{ID: 24, Refs: []int64{11, 12, 13}, Tags: [][2]string{{"building", "yes"}}}, // not closed
	}
	stores := importWorld(t, dir, nodes, ways, nil)
	index := buildIndex(t, dir, stores)
	if index.BuildingCount() != 3 {
		t.Fatalf("%d buildings in the index, want 3", index.BuildingCount())
	}
	told := func(latE7, lonE7 int32, radius float64, offset, limit int) string {
		page, total, err := index.Buildings(latE7, lonE7, radius, offset, limit)
		if err != nil {
			t.Fatal(err)
		}
		text := fmt.Sprintf("%d:", total)
		for _, one := range page {
			text += fmt.Sprintf(" w%d %q %s levels %g height %g at %d,%d %.1f m, %d points;", one.ID, one.Name, one.Kind, one.Levels, one.Height, one.LatE7+300_000_000, one.LonE7+510_000_000, one.Meters, len(one.Points))
		}
		return text
	}
	// From the middle of the house: the house, with its centre there; the
	// tower, by the centre of the box around its three corners.
	house := `w21 "Casa" house levels 0 height 0 at 500,1000 0.0 m, 4 points;`
	tower := `w22 "" apartments levels 12 height 36.5 at 9500,500 100.2 m, 3 points;`
	for _, test := range []struct {
		radius        float64
		offset, limit int
		want          string
	}{
		{150, 0, 10, "2: " + house + " " + tower},
		{100, 0, 10, "1: " + house},
		{150, 1, 10, "2: " + tower},
		{150, 0, 1, "2: " + house},
		{150, 2, 10, "2:"},
		{150, 0, 0, "2:"},
		{600, 0, 10, "3: " + house + " " + tower + ` w24 "" yes levels 0 height 0 at 500,50500 476.7 m, 3 points;`},
	} {
		if got := told(-300_000_000+500, -510_000_000+1000, test.radius, test.offset, test.limit); got != test.want {
			t.Errorf("within %.0f m, from %d on, %d at most:\n got %s\nwant %s", test.radius, test.offset, test.limit, got, test.want)
		}
	}
	// The points of an answer are its own.
	page, _, err := index.Buildings(-300_000_000+500, -510_000_000+1000, 10, 0, 1)
	if err != nil || len(page) != 1 {
		t.Fatal(err, len(page))
	}
	page[0].Points[0] = waystore.Point{}
	if again, _, _ := index.Buildings(-300_000_000+500, -510_000_000+1000, 10, 0, 1); again[0].Points[0] == (waystore.Point{}) {
		t.Error("an answer changed by its reader changed the next answer")
	}

	// A record that says a building is in another cell than its centre is
	// caught by Verify, and a file a record short by Open.
	path := filepath.Join(dir, buildingsFileName)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != 3*buildingSize {
		t.Fatalf("%s has %d bytes, want %d", buildingsFileName, len(data), 3*buildingSize)
	}
	moved := slices.Clone(data)
	north := int32(-299_000_000) // the second building, a tenth of a degree north
	binary.LittleEndian.PutUint32(moved[buildingSize+8:], uint32(north))
	if err := os.WriteFile(path, moved, 0o644); err != nil {
		t.Fatal(err)
	}
	damaged, err := Open(dir, stores)
	if err != nil {
		t.Fatal(err)
	}
	if err := damaged.Verify(); !errors.Is(err, ErrCorrupt) {
		t.Errorf("Verify of a building filed under the wrong cell = %v, want ErrCorrupt", err)
	}
	damaged.Close()
	// So is one that names a way the store does not have.
	beyond := slices.Clone(data)
	binary.LittleEndian.PutUint32(beyond[buildingSize+4:], uint32(stores.Ways.Len()))
	if err := os.WriteFile(path, beyond, 0o644); err != nil {
		t.Fatal(err)
	}
	if damaged, err = Open(dir, stores); err != nil {
		t.Fatal(err)
	}
	if err := damaged.Verify(); !errors.Is(err, ErrCorrupt) {
		t.Errorf("Verify of a building at a position past the last way = %v, want ErrCorrupt", err)
	}
	damaged.Close()
	if err := os.WriteFile(path, data[:len(data)-buildingSize], 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dir, stores); !errors.Is(err, ErrCorrupt) {
		t.Errorf("Open with a building missing from the file = %v, want ErrCorrupt", err)
	}
	// An index from before there were buildings in it is not opened.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dir, stores); err == nil {
		t.Error("an index without its file of buildings was opened")
	}
}
