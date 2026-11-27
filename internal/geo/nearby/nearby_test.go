package nearby

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"portfolio/internal/geo/distance"
	"portfolio/internal/geo/fullscan"
	"portfolio/internal/geo/importer"
	"portfolio/internal/geo/nodestore"
	"portfolio/internal/geo/pbf/pbftest"
	"portfolio/internal/geo/relstore"
	"portfolio/internal/geo/waystore"
)

const degree = 10_000_000

// wrapLon keeps a longitude between -180 and 180 degrees.
func wrapLon(lonE7 int64) int32 {
	for lonE7 > 180*degree {
		lonE7 -= 360 * degree
	}
	for lonE7 < -180*degree {
		lonE7 += 360 * degree
	}
	return int32(lonE7)
}

// randomWorld writes stores for an invented map about 33 km across, centred
// on the given point: places of every indexed kind, streets made of short
// steps, a few ways that jump across the whole map, bus routes with stops,
// repeated members and members that are not in the file.
func randomWorld(t testing.TB, dir string, centerLatE7 int32, centerLonE7 int64, places int, seed int64) fullscan.Stores {
	t.Helper()
	random := rand.New(rand.NewSource(seed))
	const spread = 1_500_000 // 0.15 degree to each side
	position := func() (int32, int32) {
		latE7 := int64(centerLatE7) + int64(random.Intn(2*spread+1)) - spread
		latE7 = min(max(latE7, -90*degree), 90*degree)
		return int32(latE7), wrapLon(centerLonE7 + int64(random.Intn(2*spread+1)) - spread)
	}
	banks := []string{"Banco do Brasil", "Bradesco", "Itaú", "Caixa", ""}

	var nodes []pbftest.Node
	nextID := int64(100)
	addNode := func(latE7, lonE7 int32, pairs ...[2]string) int64 {
		nextID += int64(1 + random.Intn(40))
		nodes = append(nodes, pbftest.Node{ID: nextID, LatE7: latE7, LonE7: lonE7, Tags: pairs})
		return nextID
	}
	for i := 0; i < places; i++ {
		latE7, lonE7 := position()
		bank := [2]string{"operator", banks[random.Intn(len(banks))]}
		switch random.Intn(12) {
		case 0, 1:
			addNode(latE7, lonE7, [2]string{"amenity", "atm"}, bank)
		case 2:
			addNode(latE7, lonE7, [2]string{"amenity", "bank"}, [2]string{"atm", "yes"}, bank)
		case 3:
			addNode(latE7, lonE7, [2]string{"amenity", "bank"}, [2]string{"name", "Agência"})
		case 4, 5, 6:
			addNode(latE7, lonE7, [2]string{"highway", "bus_stop"}, [2]string{"name", fmt.Sprintf("Parada %d", i)})
		case 7:
			addNode(latE7, lonE7, [2]string{"public_transport", "platform"}, [2]string{"bus", "yes"})
		case 8:
			addNode(latE7, lonE7, [2]string{"amenity", "atm"}, [2]string{"highway", "bus_stop"}) // both at once
		case 9:
			addNode(latE7, lonE7, [2]string{"shop", "bakery"})
		default:
			addNode(latE7, lonE7)
		}
	}
	placeIDs := make([]int64, len(nodes))
	for i, node := range nodes {
		placeIDs[i] = node.ID
	}

	var ways []pbftest.Way
	wayID := int64(10)
	for i := 0; i < places/4; i++ {
		wayID += int64(1 + random.Intn(30))
		way := pbftest.Way{ID: wayID, Tags: [][2]string{{"highway", "residential"}}}
		latE7, lonE7 := position()
		for steps := random.Intn(12); steps >= 0; steps-- {
			way.Refs = append(way.Refs, addNode(latE7, lonE7))
			stride := 20_000 // up to 0.002 degree, about 200 m
			if random.Intn(25) == 0 {
				stride = 2 * spread // a jump across the map: a segment through dozens of cells
			}
			latE7 = int32(min(max(int64(latE7)+int64(random.Intn(2*stride+1)-stride), -90*degree), 90*degree))
			lonE7 = wrapLon(int64(lonE7) + int64(random.Intn(2*stride+1)-stride))
		}
		switch random.Intn(20) {
		case 0:
			way.Tags = [][2]string{{"amenity", "bank"}, {"atm", "yes"}, {"brand", banks[random.Intn(len(banks))]}}
		case 1:
			way.Tags = [][2]string{{"amenity", "bank"}}
		case 2:
			way.Tags = [][2]string{{"public_transport", "platform"}, {"bus", "yes"}}
		case 3:
			way.Tags = nil
		}
		if random.Intn(6) == 0 && len(way.Refs) > 2 {
			way.Refs = append(way.Refs, way.Refs[0]) // closed
		}
		if random.Intn(30) == 0 {
			way.Refs = append(way.Refs, 9_000_000_000) // a node that is not in the file
		}
		ways = append(ways, way)
	}

	var relations []pbftest.Relation
	relationID := int64(5)
	for i := 0; i < places/20; i++ {
		relationID += int64(1 + random.Intn(50))
		relation := pbftest.Relation{ID: relationID}
		switch random.Intn(8) {
		case 0:
			relation.Tags = [][2]string{{"type", "route"}, {"route", "train"}}
		case 1:
			relation.Tags = [][2]string{{"type", "multipolygon"}}
		case 2:
			relation.Tags = [][2]string{{"type", "route"}, {"route", "bus"}} // no line number
		default:
			relation.Tags = [][2]string{{"type", "route"}, {"route", "bus"}, {"ref", fmt.Sprint(random.Intn(400))}, {"name", fmt.Sprintf("Linha %d", i)}}
		}
		for count := random.Intn(25); count > 0; count-- {
			member := pbftest.Member{}
			switch choice := random.Intn(20); {
			case choice < 9:
				member.Type, member.ID = 1, ways[random.Intn(len(ways))].ID
			case choice < 15:
				member.Type, member.ID, member.Role = 0, placeIDs[random.Intn(len(placeIDs))], "stop"
			case choice < 17 && len(relation.Members) > 0:
				member = relation.Members[random.Intn(len(relation.Members))] // the same member again
			case choice < 18:
				member.Type, member.ID = 1, 8_000_000_000 // a way that is not in the file
			case choice < 19:
				member.Type, member.ID = 0, 8_000_000_000 // a node that is not in the file
			default:
				member.Type, member.ID = 2, relationID-1
			}
			relation.Members = append(relation.Members, member)
		}
		relations = append(relations, relation)
	}

	return importWorld(t, dir, nodes, ways, relations)
}

// importWorld writes the stores of a map made of the given objects, in dir,
// and opens them.
func importWorld(t testing.TB, dir string, nodes []pbftest.Node, ways []pbftest.Way, relations []pbftest.Relation) fullscan.Stores {
	t.Helper()
	file, err := pbftest.EncodeBytes(nodes, pbftest.Options{Dense: true, Sorted: true, Ways: ways, Relations: relations})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := importer.Import(context.Background(), bytes.NewReader(file), dir, importer.Options{}); err != nil {
		t.Fatal(err)
	}
	var stores fullscan.Stores
	if stores.Nodes, err = nodestore.Open(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stores.Nodes.Close() })
	if stores.Ways, err = waystore.Open(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stores.Ways.Close() })
	if stores.Relations, err = relstore.Open(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stores.Relations.Close() })
	return stores
}

// buildIndex builds and opens the index for the stores.
func buildIndex(t testing.TB, dir string, stores fullscan.Stores) *Index {
	t.Helper()
	if _, err := Build(stores, dir); err != nil {
		t.Fatal(err)
	}
	index, err := Open(dir, stores)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { index.Close() })
	return index
}

// TestSameAnswersAsTheScan is the test that matters: on invented maps in
// awkward parts of the world, every query gets from the index exactly what
// the full scan answers.
func TestSameAnswersAsTheScan(t *testing.T) {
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
	moneyRadii := []float64{0, 80, 500, 3_000, 12_000}
	transitRadii := []float64{0, 40, 200, 1_500, 9_000}
	for number, world := range worlds {
		t.Run(world.name, func(t *testing.T) {
			dir := t.TempDir()
			stores := randomWorld(t, dir, world.centerLatE7, world.centerLonE7, 6_000, int64(number+1))
			index := buildIndex(t, dir, stores)
			if err := index.Verify(); err != nil {
				t.Fatal(err)
			}

			random := rand.New(rand.NewSource(int64(100 + number)))
			queries := make([]fullscan.Query, 250)
			for i := range queries {
				latE7 := int64(world.centerLatE7) + int64(random.Intn(3_400_001)) - 1_700_000
				queries[i] = fullscan.Query{
					LatE7:         int32(min(max(latE7, -90*degree), 90*degree)),
					LonE7:         wrapLon(world.centerLonE7 + int64(random.Intn(3_400_001)) - 1_700_000),
					MoneyRadius:   moneyRadii[random.Intn(len(moneyRadii))],
					TransitRadius: transitRadii[random.Intn(len(transitRadii))],
				}
			}
			scanned, err := fullscan.Run(stores, queries)
			if err != nil {
				t.Fatal(err)
			}

			money, stops, routes := 0, 0, 0
			for i, query := range queries {
				got, err := index.Around(query)
				if err != nil {
					t.Fatal(err)
				}
				want := scanned.Places[i]
				if len(got.Money) != len(want.Money) || (len(want.Money) > 0 && !reflect.DeepEqual(got.Money, want.Money)) {
					t.Fatalf("query %+v: cash places differ\nindex %+v\n scan %+v", query, got.Money, want.Money)
				}
				if len(got.Stops) != len(want.Stops) || (len(want.Stops) > 0 && !reflect.DeepEqual(got.Stops, want.Stops)) {
					t.Fatalf("query %+v: bus stops differ\nindex %+v\n scan %+v", query, got.Stops, want.Stops)
				}
				if len(got.Routes) != len(want.Routes) || (len(want.Routes) > 0 && !reflect.DeepEqual(got.Routes, want.Routes)) {
					t.Fatalf("query %+v: bus routes differ\nindex %+v\n scan %+v", query, got.Routes, want.Routes)
				}
				// The two questions about buses, each asked alone, are the same.
				alone, err := index.Stops(query.LatE7, query.LonE7, query.TransitRadius)
				if err != nil || len(alone) != len(want.Stops) || (len(alone) > 0 && !reflect.DeepEqual(alone, want.Stops)) {
					t.Fatalf("query %+v: bus stops asked alone differ (%v)\nindex %+v\n scan %+v", query, err, alone, want.Stops)
				}
				lines, err := index.Lines(query.LatE7, query.LonE7, query.TransitRadius)
				if err != nil || len(lines) != len(want.Routes) || (len(lines) > 0 && !reflect.DeepEqual(lines, want.Routes)) {
					t.Fatalf("query %+v: bus routes asked alone differ (%v)\nindex %+v\n scan %+v", query, err, lines, want.Routes)
				}
				money, stops, routes = money+len(want.Money), stops+len(want.Stops), routes+len(want.Routes)
			}
			if money < 1_000 || stops < 1_000 || routes < 1_000 {
				t.Fatalf("the queries found too little to prove anything: %d cash places, %d stops, %d routes", money, stops, routes)
			}
			t.Logf("%d queries: %d cash places, %d stops and %d routes, all the same; index of %d places and %d route entries",
				len(queries), money, stops, routes, index.Spots(), index.TransitEntries())
		})
	}
}

// Every point of a segment must lie in a cell that segmentCells reports.
func TestSegmentCellsCoverTheSegment(t *testing.T) {
	random := rand.New(rand.NewSource(3))
	for i := 0; i < 20_000; i++ {
		a := waystore.Point{LatE7: int32(random.Intn(1_800_000_001) - 900_000_000), LonE7: int32(random.Int63n(3_600_000_001) - 1_800_000_000)}
		reach := []int{1, 500, 90_000, 400_000, 30_000_000}[random.Intn(5)] // from a centimetre to 3 degrees
		b := waystore.Point{
			LatE7: int32(min(max(int64(a.LatE7)+int64(random.Intn(2*reach+1)-reach), -90*degree), 90*degree)),
			LonE7: wrapLon(int64(a.LonE7) + int64(random.Intn(2*reach+1)-reach)),
		}
		if i%7 == 0 {
			b.LatE7 = a.LatE7 // along a parallel
		}
		if i%11 == 0 {
			b.LonE7 = a.LonE7 // along a meridian
		}
		reported := map[uint32]bool{}
		segmentCells(a, b, func(cell uint32) { reported[cell] = true })

		deltaLon := int64(b.LonE7) - int64(a.LonE7)
		if deltaLon > 180*degree {
			deltaLon -= 360 * degree
		} else if deltaLon < -180*degree {
			deltaLon += 360 * degree
		}
		const samples = 400
		for step := 0; step <= samples; step++ {
			latE7 := int64(a.LatE7) + (int64(b.LatE7)-int64(a.LatE7))*int64(step)/samples
			lonE7 := wrapLon(int64(a.LonE7) + deltaLon*int64(step)/samples)
			if !reported[cellOf(int32(latE7), lonE7)] {
				t.Fatalf("segment %+v - %+v: the point %d, %d is in cell %d, which was not reported (%d cells were)",
					a, b, latE7, lonE7, cellOf(int32(latE7), lonE7), len(reported))
			}
		}
		// A segment inside one cell reports that cell and nothing else.
		if cellOf(a.LatE7, a.LonE7) == cellOf(b.LatE7, b.LonE7) && reach <= 500 && len(reported) != 1 {
			t.Fatalf("segment %+v - %+v stays in one cell but %d were reported", a, b, len(reported))
		}
	}
}

func TestOpenRejectsWhatItShould(t *testing.T) {
	dir := t.TempDir()
	stores := randomWorld(t, dir, -80_631_000, -348_711_000, 800, 9)

	if _, err := Open(dir, stores); err == nil || !strings.Contains(err.Error(), "never built") {
		t.Fatalf("Open without an index = %v", err)
	}
	index := buildIndex(t, dir, stores)
	if index.Spots() == 0 || index.Routes() == 0 || index.TransitEntries() == 0 {
		t.Fatalf("empty index: %d places, %d routes, %d entries", index.Spots(), index.Routes(), index.TransitEntries())
	}

	// Records out of order are caught by Verify.
	path := filepath.Join(dir, spotsFileName)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	swapped := append([]byte(nil), data...)
	copy(swapped[:spotSize], data[len(data)-spotSize:])
	if err := os.WriteFile(path, swapped, 0o644); err != nil {
		t.Fatal(err)
	}
	damaged, err := Open(dir, stores)
	if err != nil {
		t.Fatal(err)
	}
	if err := damaged.Verify(); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Verify of a shuffled file = %v, want ErrCorrupt", err)
	}
	damaged.Close()

	// A file of the wrong size is caught by Open.
	if err := os.WriteFile(path, data[:len(data)-1], 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dir, stores); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Open of a truncated file = %v, want ErrCorrupt", err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}

	// Stores rebuilt from another file make the index stale.
	rebuilt := randomWorld(t, dir, -80_631_000, -348_711_000, 900, 10)
	if _, err := Open(dir, rebuilt); !errors.Is(err, ErrStale) {
		t.Fatalf("Open with rebuilt stores = %v, want ErrStale", err)
	}
	// And a new build puts things right.
	if fresh := buildIndex(t, dir, rebuilt); fresh.Verify() != nil {
		t.Fatal("the index built for the new stores does not verify")
	}
}

func BenchmarkAround(b *testing.B) {
	dir := b.TempDir()
	stores := randomWorld(b, dir, -80_631_000, -348_711_000, 40_000, 1)
	index := buildIndex(b, dir, stores)
	random := rand.New(rand.NewSource(1))
	queries := make([]fullscan.Query, 1024)
	for i := range queries {
		queries[i] = fullscan.Query{
			LatE7: -80_631_000 + int32(random.Intn(2_000_001)) - 1_000_000, LonE7: -348_711_000 + int32(random.Intn(2_000_001)) - 1_000_000,
			MoneyRadius: 500, TransitRadius: 200,
		}
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := index.Around(queries[i%len(queries)]); err != nil {
			b.Fatal(err)
		}
	}
}

func TestSuggest(t *testing.T) {
	dir := t.TempDir()
	stores := randomWorld(t, dir, -80_631_000, -348_711_000, 6_000, 21)
	index := buildIndex(t, dir, stores)
	search := Search{LatE7: -80_631_000, LonE7: -348_711_000, Within: 12_000, MoneyRadius: 500, TransitRadius: 300, Count: 5}
	candidates, pairs, err := index.Suggest(search)
	if err != nil {
		t.Fatal(err)
	}
	if len(candidates) < 10 || len(pairs) == 0 || len(pairs) > search.Count {
		t.Fatalf("%d candidates and %d pairs", len(candidates), len(pairs))
	}

	for i, candidate := range candidates {
		// Each candidate is a bus stop of the area, carries the answer a query
		// made there gets, and is ranked no better than the one before it.
		if candidate.Stop.Meters > search.Within || len(candidate.Lines) == 0 || len(candidate.Lines) > len(candidate.Place.Routes) {
			t.Fatalf("candidate %d: %.0f m from the centre, %d lines, %d routes", i, candidate.Stop.Meters, len(candidate.Lines), len(candidate.Place.Routes))
		}
		again, err := index.Around(candidate.Place.Query)
		if err != nil || !reflect.DeepEqual(again, candidate.Place) || again.Query.LatE7 != candidate.Stop.LatE7 || again.Query.LonE7 != candidate.Stop.LonE7 {
			t.Fatalf("candidate %d does not carry the answer of a query made at the stop (%v)", i, err)
		}
		if i > 0 && len(candidate.Lines) > len(candidates[i-1].Lines) {
			t.Fatalf("candidate %d has %d lines, more than the %d of the one ranked above it", i, len(candidate.Lines), len(candidates[i-1].Lines))
		}
		for j := 0; j < i; j++ {
			if fullscanMeters(candidate, candidates[j]) < 600 {
				t.Fatalf("candidates %d and %d are less than two radii apart", j, i)
			}
		}
	}
	appearances := map[int]int{}
	for i, pair := range pairs {
		a, b := candidates[pair.A], candidates[pair.B]
		// The lines of a pair are the lines of the routes that pass by both
		// stops: what the question about A and B answers.
		var shared []string
		for _, route := range fullscan.Common(a.Place.Routes, b.Place.Routes) {
			if line := lineOf(route); !slices.Contains(shared, line) {
				shared = append(shared, line)
			}
		}
		if pair.Meters < search.Within/5 || len(pair.Lines) == 0 || !reflect.DeepEqual(pair.Lines, shared) {
			t.Fatalf("pair %d: %.0f m apart, lines %v, routes in common have %v", i, pair.Meters, pair.Lines, shared)
		}
		if i > 0 && len(pair.Lines) > len(pairs[i-1].Lines) {
			t.Fatalf("pair %d is ranked below a pair with fewer lines", i)
		}
		appearances[pair.A]++
		appearances[pair.B]++
	}
	for position, times := range appearances {
		if times > 2 {
			t.Fatalf("candidate %d is in %d pairs", position, times)
		}
	}
}

func fullscanMeters(a, b Candidate) float64 {
	return distance.Meters(a.Stop.LatE7, a.Stop.LonE7, b.Stop.LatE7, b.Stop.LonE7)
}
