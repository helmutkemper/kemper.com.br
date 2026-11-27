package fullscan

import (
	"bytes"
	"context"
	"math"
	"reflect"
	"testing"

	"portfolio/internal/geo/features"
	"portfolio/internal/geo/importer"
	"portfolio/internal/geo/nodestore"
	"portfolio/internal/geo/pbf/pbftest"
	"portfolio/internal/geo/relstore"
	"portfolio/internal/geo/waystore"
)

// The test map is drawn around two points 5 km apart on the same parallel in
// Recife. Positions are given in metres north and east of point A.
const (
	centerLatE7 = -80_631_000
	centerLonE7 = -348_711_000
	metersToB   = 5_000 // point B is this far east of point A
)

// at returns the coordinates of the place the given metres north and east of
// point A.
func at(north, east float64) (latE7, lonE7 int32) {
	const metersPerUnit = 6_371_008.8 * math.Pi / 180 / 1e7
	latE7 = centerLatE7 + int32(math.Round(north/metersPerUnit))
	lonE7 = centerLonE7 + int32(math.Round(east/(metersPerUnit*math.Cos(centerLatE7*math.Pi/180/1e7))))
	return latE7, lonE7
}

// testMap builds the stores for the map below and returns them open.
//
//	node  1  ATM, Banco do Brasil                 100 m north of A
//	node  2  ATM, Bradesco                        450 m east of A
//	node  3  ATM, BANCO DO BRASIL                 520 m south of A: outside 500 m
//	node  4  bank with atm=yes, Itaú              300 m west of A
//	node  5  bank, no atm tag, Banco do Brasil    200 m north of A
//	node  6  bus stop "Parada 6"                   50 m north of A
//	node  7  bus stop, as a platform              150 m south of A
//	node  8  bus stop "Parada 8"                  250 m north of A: outside 200 m
//	node  9  bus stop "Parada 9"                   60 m north of B
//	node 10  cafe                                  10 m north of A
//	nodes 20-21  avenue running west-east 100 m north of A and B, with no
//	             point of its own within 200 m of either
//	nodes 30-31  street 2 km north of A
//	nodes 40-43  bank building 400 m north-east of A
//	nodes 50-51  street passing 80 m south of B only
//
//	way 100  the avenue          way 101  the far street
//	way 102  the bank building (amenity=bank, atm=yes, Caixa)
//	way 103  the street near B
//
//	relation 1000  bus 042: avenue + stop 6        near A and B
//	relation 1001  bus 101: stop 7 only            near A, by its stop alone
//	relation 1002  bus 7A: far street              near neither
//	relation 1003  train: avenue                   not a bus
//	relation 1004  bus 9: street near B + stop 9   near B only
//	relation 1005  route master of 042 and 9
//	relation 1006  bus without ref: avenue, and a way that is not in the file
func testMap(t *testing.T) Stores {
	t.Helper()
	node := func(id int64, north, east float64, pairs ...[2]string) pbftest.Node {
		latE7, lonE7 := at(north, east)
		return pbftest.Node{ID: id, LatE7: latE7, LonE7: lonE7, Tags: pairs}
	}
	nodes := []pbftest.Node{
		node(1, 100, 0, [2]string{"amenity", "atm"}, [2]string{"operator", "Banco do Brasil"}),
		node(2, 0, 450, [2]string{"amenity", "atm"}, [2]string{"brand", "Bradesco"}, [2]string{"name", "Caixa eletrônico"}),
		node(3, -520, 0, [2]string{"amenity", "atm"}, [2]string{"operator", "BANCO DO BRASIL"}),
		node(4, 0, -300, [2]string{"amenity", "bank"}, [2]string{"atm", "yes"}, [2]string{"name", "Itaú"}),
		node(5, 200, 0, [2]string{"amenity", "bank"}, [2]string{"name", "Banco do Brasil"}),
		node(6, 50, 0, [2]string{"highway", "bus_stop"}, [2]string{"name", "Parada 6"}),
		node(7, -150, 0, [2]string{"public_transport", "platform"}, [2]string{"bus", "yes"}),
		node(8, 250, 0, [2]string{"highway", "bus_stop"}, [2]string{"name", "Parada 8"}),
		node(9, 60, metersToB, [2]string{"highway", "bus_stop"}, [2]string{"name", "Parada 9"}),
		node(10, 10, 0, [2]string{"amenity", "cafe"}),
		node(20, 100, -1_000), node(21, 100, metersToB+1_000),
		node(30, 2_000, -500), node(31, 2_000, 500),
		node(40, 270, 270), node(41, 270, 290), node(42, 290, 290), node(43, 290, 270),
		node(50, -80, metersToB-600), node(51, -80, metersToB+600),
	}
	ways := []pbftest.Way{
		{ID: 100, Refs: []int64{20, 21}, Tags: [][2]string{{"highway", "primary"}, {"name", "Avenida Leste-Oeste"}}},
		{ID: 101, Refs: []int64{30, 31}, Tags: [][2]string{{"highway", "residential"}}},
		{ID: 102, Refs: []int64{40, 41, 42, 43, 40}, Tags: [][2]string{{"building", "yes"}, {"amenity", "bank"}, {"atm", "yes"}, {"brand", "Caixa"}}},
		{ID: 103, Refs: []int64{50, 51}, Tags: [][2]string{{"highway", "secondary"}}},
	}
	bus := func(ref string, more ...[2]string) [][2]string {
		list := [][2]string{{"type", "route"}, {"route", "bus"}}
		if ref != "" {
			list = append(list, [2]string{"ref", ref})
		}
		return append(list, more...)
	}
	relations := []pbftest.Relation{
		{ID: 1000, Members: []pbftest.Member{{Type: 0, ID: 6, Role: "stop"}, {Type: 1, ID: 100}},
			Tags: bus("042", [2]string{"name", "Linha 042"}, [2]string{"from", "Centro"}, [2]string{"to", "Praia"}, [2]string{"network", "Grande Recife"})},
		{ID: 1001, Members: []pbftest.Member{{Type: 0, ID: 7, Role: "platform"}}, Tags: bus("101")},
		{ID: 1002, Members: []pbftest.Member{{Type: 1, ID: 101}}, Tags: bus("7A")},
		{ID: 1003, Members: []pbftest.Member{{Type: 1, ID: 100}}, Tags: [][2]string{{"type", "route"}, {"route", "train"}}},
		{ID: 1004, Members: []pbftest.Member{{Type: 1, ID: 103}, {Type: 0, ID: 9, Role: "stop"}}, Tags: bus("9")},
		{ID: 1005, Members: []pbftest.Member{{Type: 2, ID: 1000}, {Type: 2, ID: 1004}}, Tags: [][2]string{{"type", "route_master"}, {"route_master", "bus"}}},
		{ID: 1006, Members: []pbftest.Member{{Type: 1, ID: 100}, {Type: 1, ID: 999_999}}, Tags: bus("")},
	}

	return openStores(t, nodes, ways, relations)
}

// openStores imports a map into a temporary folder and opens its stores.
func openStores(t *testing.T, nodes []pbftest.Node, ways []pbftest.Way, relations []pbftest.Relation) Stores {
	t.Helper()
	file, err := pbftest.EncodeBytes(nodes, pbftest.Options{Dense: true, Sorted: true, Ways: ways, Relations: relations})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if _, err := importer.Import(context.Background(), bytes.NewReader(file), dir, importer.Options{}); err != nil {
		t.Fatal(err)
	}
	var stores Stores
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

func spotIDs(spots []Spot) []int64 {
	ids := []int64{}
	for _, spot := range spots {
		ids = append(ids, spot.ID)
	}
	return ids
}

func routeIDs(routes []Route) []int64 {
	ids := []int64{}
	for _, route := range routes {
		ids = append(ids, route.ID)
	}
	return ids
}

func TestRun(t *testing.T) {
	stores := testMap(t)
	latB, lonB := at(0, metersToB)
	result, err := Run(stores, []Query{
		{LatE7: centerLatE7, LonE7: centerLonE7, MoneyRadius: 500, TransitRadius: 200},
		{LatE7: latB, LonE7: lonB, MoneyRadius: 500, TransitRadius: 200},
	})
	if err != nil {
		t.Fatal(err)
	}

	wantTotals := Totals{
		Nodes: 20, TaggedNodes: 10, Ways: 4, Relations: 7,
		ATMs: 3, BanksWithATM: 2, OtherBanks: 1,
		BusStops: 4, BusRoutes: 5, BusRouteMasters: 1, Streets: 3,
	}
	if result.Totals != wantTotals {
		t.Errorf("totals:\n got %+v\nwant %+v", result.Totals, wantTotals)
	}

	a, b := result.Places[0], result.Places[1]

	// Cash near A, nearest first: ATM 1 (100 m), bank 5 (200 m), bank 4
	// (300 m), the bank building 102 (about 396 m), ATM 2 (450 m). ATM 3 is
	// 520 m away.
	if got, want := spotIDs(a.Money), []int64{1, 5, 4, 102, 2}; !reflect.DeepEqual(got, want) {
		t.Errorf("cash near A: %v, want %v", got, want)
	}
	wantMoney := []struct {
		object string
		kind   features.Money
		label  string
		meters float64
	}{
		{"node", features.ATM, "Banco do Brasil", 100},
		{"node", features.Bank, "Banco do Brasil", 200},
		{"node", features.BankWithATM, "Itaú", 300},
		{"way", features.BankWithATM, "Caixa", math.Hypot(280, 280)},
		{"node", features.ATM, "Bradesco", 450},
	}
	for i, want := range wantMoney {
		if i >= len(a.Money) {
			break
		}
		got := a.Money[i]
		if got.Object != want.object || got.Money != want.kind || got.Label != want.label || math.Abs(got.Meters-want.meters) > 0.5 {
			t.Errorf("cash near A, item %d: %s %d, %q, %q, %.1f m; want %s, %q, %q, %.1f m",
				i, got.Object, got.ID, got.Money, got.Label, got.Meters, want.object, want.kind, want.label, want.meters)
		}
	}
	if len(b.Money) != 0 {
		t.Errorf("cash near B: %v, want none", spotIDs(b.Money))
	}

	// Bus stops within 200 m: 6 and 7 near A (8 is 250 m away), 9 near B.
	if got, want := spotIDs(a.Stops), []int64{6, 7}; !reflect.DeepEqual(got, want) {
		t.Errorf("stops near A: %v, want %v", got, want)
	}
	if got, want := spotIDs(b.Stops), []int64{9}; !reflect.DeepEqual(got, want) {
		t.Errorf("stops near B: %v, want %v", got, want)
	}
	if len(a.Stops) == 2 && (a.Stops[0].Label != "Parada 6" || a.Stops[0].Money != features.NotMoney || len(a.Stops[0].Tags) != 2) {
		t.Errorf("first stop near A: %+v", a.Stops[0])
	}

	// Routes, ordered by line number: 042 and the one without ref pass on the
	// avenue, which has no point near A but crosses its circle; 101 is there
	// only because of its stop. The train on the same avenue is not a bus.
	if got, want := routeIDs(a.Routes), []int64{1000, 1001, 1006}; !reflect.DeepEqual(got, want) {
		t.Errorf("routes near A: %v, want %v", got, want)
	}
	if got, want := routeIDs(b.Routes), []int64{1004, 1000, 1006}; !reflect.DeepEqual(got, want) {
		t.Errorf("routes near B: %v, want %v", got, want)
	}
	if len(a.Routes) == 3 {
		want := Route{ID: 1000, Ref: "042", Name: "Linha 042", From: "Centro", To: "Praia", Network: "Grande Recife", WaysNear: 1, NodesNear: 1,
			FirstWay: 1, LastWay: 1, FirstNode: 0, LastNode: 0} // the stop is the first member, the avenue the second
		if a.Routes[0] != want {
			t.Errorf("route 042 near A:\n got %+v\nwant %+v", a.Routes[0], want)
		}
		if a.Routes[1].WaysNear != 0 || a.Routes[1].NodesNear != 1 || a.Routes[1].FirstWay != -1 || a.Routes[1].LastWay != -1 {
			t.Errorf("route 101 near A: %+v, want it found by one stop and no way", a.Routes[1])
		}
	}
	if got, want := routeIDs(Common(a.Routes, b.Routes)), []int64{1000, 1006}; !reflect.DeepEqual(got, want) {
		t.Errorf("routes near both: %v, want %v", got, want)
	}

	// Nodes within 200 m of A: 1, 5, 6, 7, 10. Ways passing within 200 m:
	// only the avenue.
	if a.NodesInRange != 5 || a.WaysInRange != 1 || b.NodesInRange != 1 || b.WaysInRange != 2 {
		t.Errorf("in range: A %d nodes %d ways, B %d nodes %d ways", a.NodesInRange, a.WaysInRange, b.NodesInRange, b.WaysInRange)
	}
}

// With no query, Run only counts.
func TestRunWithoutQueries(t *testing.T) {
	result, err := Run(testMap(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Places) != 0 || result.Totals.ATMs != 3 || result.Totals.BusRoutes != 5 {
		t.Fatalf("%+v", result)
	}
}

// A wider radius takes in what the narrow one left out, and a zero radius
// nothing.
func TestRadius(t *testing.T) {
	stores := testMap(t)
	result, err := Run(stores, []Query{
		{LatE7: centerLatE7, LonE7: centerLonE7, MoneyRadius: 600, TransitRadius: 2_500},
		{LatE7: centerLatE7, LonE7: centerLonE7},
	})
	if err != nil {
		t.Fatal(err)
	}
	wide, none := result.Places[0], result.Places[1]
	if got, want := spotIDs(wide.Money), []int64{1, 5, 4, 102, 2, 3}; !reflect.DeepEqual(got, want) {
		t.Errorf("cash within 600 m: %v, want %v", got, want)
	}
	if got, want := spotIDs(wide.Stops), []int64{6, 7, 8}; !reflect.DeepEqual(got, want) {
		t.Errorf("stops within 2.5 km: %v, want %v", got, want)
	}
	if got, want := routeIDs(wide.Routes), []int64{1002, 1000, 1001, 1006}; !reflect.DeepEqual(got, want) {
		t.Errorf("routes within 2.5 km: %v, want %v", got, want)
	}
	if len(none.Money) != 0 || len(none.Stops) != 0 || len(none.Routes) != 0 {
		t.Errorf("radius zero found %d cash places, %d stops, %d routes", len(none.Money), len(none.Stops), len(none.Routes))
	}
}

// TestBetween draws a street in three pieces from A to B and runs bus routes
// along it in each direction, around in a loop, and by stops alone.
func TestBetween(t *testing.T) {
	node := func(id int64, east float64, pairs ...[2]string) pbftest.Node {
		latE7, lonE7 := at(0, east)
		return pbftest.Node{ID: id, LatE7: latE7, LonE7: lonE7, Tags: pairs}
	}
	stop := [2]string{"highway", "bus_stop"}
	nodes := []pbftest.Node{
		node(1, -300), node(2, 300), node(3, metersToB-300), node(4, metersToB+300), // the ends of the three pieces
		node(5, 20, stop), node(6, metersToB+20, stop), // a stop at A and one at B
	}
	street := [][2]string{{"highway", "primary"}}
	ways := []pbftest.Way{
		{ID: 10, Refs: []int64{1, 2}, Tags: street}, // around A
		{ID: 11, Refs: []int64{2, 3}, Tags: street}, // in between
		{ID: 12, Refs: []int64{3, 4}, Tags: street}, // around B
	}
	bus := [][2]string{{"type", "route"}, {"route", "bus"}}
	members := func(typeOf uint8, ids ...int64) []pbftest.Member {
		var list []pbftest.Member
		for _, id := range ids {
			list = append(list, pbftest.Member{Type: typeOf, ID: id})
		}
		return list
	}
	relations := []pbftest.Relation{
		{ID: 100, Members: members(1, 10, 11, 12), Tags: bus},                              // from A to B
		{ID: 101, Members: members(1, 12, 11, 10), Tags: bus},                              // from B to A
		{ID: 102, Members: members(1, 10, 11, 12, 11, 10), Tags: bus},                      // there and back in one relation
		{ID: 103, Members: members(0, 6, 5), Tags: bus},                                    // stops only, B first
		{ID: 104, Members: append(members(0, 5, 6), members(1, 12, 11, 10)...), Tags: bus}, // stops say A first, the ways say B first: the ways decide
		{ID: 105, Members: members(1, 10), Tags: bus},                                      // never reaches B
		{ID: 106, Members: append(members(0, 5), members(1, 12)...), Tags: bus},            // a stop at A, a way at B: nothing to compare
	}
	stores := openStores(t, nodes, ways, relations)

	latB, lonB := at(0, metersToB)
	result, err := Run(stores, []Query{
		{LatE7: centerLatE7, LonE7: centerLonE7, TransitRadius: 200},
		{LatE7: latB, LonE7: lonB, TransitRadius: 200},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := map[int64][2]bool{ // forth, back
		100: {true, false}, 101: {false, true}, 102: {true, true}, 103: {false, true}, 104: {false, true}, 106: {true, true},
	}
	trips := Between(result.Places[0].Routes, result.Places[1].Routes)
	if len(trips) != len(want) {
		t.Fatalf("%d routes between A and B, want %d: %+v", len(trips), len(want), trips)
	}
	for _, trip := range trips {
		if expected, found := want[trip.Route.ID]; !found || trip.Forth != expected[0] || trip.Back != expected[1] {
			t.Errorf("route %d: forth %v, back %v; want %v", trip.Route.ID, trip.Forth, trip.Back, expected)
		}
	}
	// Asked the other way around, forth and back change places.
	for _, trip := range Between(result.Places[1].Routes, result.Places[0].Routes) {
		if expected := want[trip.Route.ID]; trip.Forth != expected[1] || trip.Back != expected[0] {
			t.Errorf("route %d from B to A: forth %v, back %v", trip.Route.ID, trip.Forth, trip.Back)
		}
	}
}

func TestRouteOrder(t *testing.T) {
	routes := []Route{
		{ID: 1, Ref: "101"}, {ID: 2, Ref: "42"}, {ID: 3, Ref: "042"}, {ID: 4, Ref: "7A"}, {ID: 5, Ref: "7"},
		{ID: 6, Ref: ""}, {ID: 7, Ref: "T1"}, {ID: 8, Ref: "42 B"}, {ID: 9, Ref: "A"},
	}
	want := []int64{5, 4, 2, 3, 8, 1, 6, 9, 7} // 7, 7A, 42, 042, 42 B, 101, then the ones without a number
	for a := range routes {
		for b := range routes {
			positionA, positionB := -1, -1
			for i, id := range want {
				if id == routes[a].ID {
					positionA = i
				}
				if id == routes[b].ID {
					positionB = i
				}
			}
			if got := routeLess(routes[a], routes[b]); got != (positionA < positionB) {
				t.Errorf("routeLess(%q #%d, %q #%d) = %v", routes[a].Ref, routes[a].ID, routes[b].Ref, routes[b].ID, got)
			}
		}
	}
}
