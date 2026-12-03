package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"portfolio/internal/geo/features"
	"portfolio/internal/geo/fullscan"
	"portfolio/internal/geo/importer"
	"portfolio/internal/geo/nearby"
	"portfolio/internal/geo/nodestore"
	"portfolio/internal/geo/pbf/pbftest"
	"portfolio/internal/geo/relstore"
	"portfolio/internal/geo/route"
	"portfolio/internal/geo/waystore"
)

// town imports a small invented map around 8 degrees south, 34.9 west, and
// returns the routes of a server over it:
//
//   - seven pharmacies in a row going north, about 100 m apart, the first
//     one on the point itself and with a name that tries to be HTML;
//   - a bakery with no name 50 m north of the point;
//   - a bank mapped as a building, whose centre is 150 m north;
//   - a supermarket 77.8 m north, a distance that rounds up;
//   - twenty-five car parks in a row going east, 11 m apart, starting 2 km
//     east of the point: more than one answer holds by default;
//   - a café, which is of no category;
//   - two streets: Rua Um, 661 m going east from the point, and Rua Dois,
//     334 m going north from where Rua Um ends;
//   - Rua Ilha, 3 km to the south, which joins no other street;
//   - three bus stops and four bus lines along those streets;
//   - 11 km to the north, streets with names like each other: Rua da
//     Aurora, in two pieces, Rua Aurora, Avenida Áurea, a footway called
//     Beco do Sol and a building called Edifício Aurora.
func town(t *testing.T) http.Handler {
	t.Helper()
	site, _ := townAndRouter(t)
	return site
}

// townIn is town, with the router its routes come from and the folder its
// files are in.
func townIn(t testing.TB) (http.Handler, route.Router, string) {
	t.Helper()
	const lat, lon, step = -80_000_000, -349_000_000, 9_000 // step: 0.0009 degree of latitude, 100 m
	nodes := []pbftest.Node{}
	for i := int32(0); i < 7; i++ {
		name := fmt.Sprintf("Farmácia %d", i)
		if i == 0 {
			name = `Farmácia <b>"Zero"</b> & Cia`
		}
		nodes = append(nodes, pbftest.Node{ID: int64(10 + i), LatE7: lat + i*step, LonE7: lon, Tags: [][2]string{{"amenity", "pharmacy"}, {"name", name}}})
	}
	nodes = append(nodes,
		pbftest.Node{ID: 30, LatE7: lat + step/2, LonE7: lon, Tags: [][2]string{{"shop", "bakery"}}},
		pbftest.Node{ID: 31, LatE7: lat + step/4, LonE7: lon, Tags: [][2]string{{"amenity", "cafe"}, {"name", "Café"}}},
		pbftest.Node{ID: 32, LatE7: lat + 7_000, LonE7: lon, Tags: [][2]string{{"shop", "supermarket"}}},
		// The corners of the bank, 20 m to each side of its centre.
		pbftest.Node{ID: 40, LatE7: lat + step*3/2 - 1_800, LonE7: lon - 1_800},
		pbftest.Node{ID: 41, LatE7: lat + step*3/2 - 1_800, LonE7: lon + 1_800},
		pbftest.Node{ID: 42, LatE7: lat + step*3/2 + 1_800, LonE7: lon + 1_800},
		pbftest.Node{ID: 43, LatE7: lat + step*3/2 + 1_800, LonE7: lon - 1_800},
	)
	for i := int32(0); i < 25; i++ {
		nodes = append(nodes, pbftest.Node{ID: int64(100 + i), LatE7: lat, LonE7: lon + 182_000 + i*1_000, Tags: [][2]string{{"amenity", "parking"}}})
	}
	nodes = append(nodes,
		pbftest.Node{ID: 200, LatE7: lat, LonE7: lon},
		pbftest.Node{ID: 201, LatE7: lat, LonE7: lon + 60_000},
		pbftest.Node{ID: 202, LatE7: lat + 30_000, LonE7: lon + 60_000},
		pbftest.Node{ID: 203, LatE7: lat - 270_000, LonE7: lon},
		pbftest.Node{ID: 204, LatE7: lat - 270_000, LonE7: lon + 30_000},
	)
	// The corners of the streets to the north, 330 m apart from west to
	// east, a row for each street 110 m north of the one before.
	for i := int32(0); i < 4; i++ {
		for j := int32(0); j < 3; j++ {
			nodes = append(nodes, pbftest.Node{ID: int64(210 + 3*i + j), LatE7: lat + 1_000_000 + i*10_000, LonE7: lon + j*30_000})
		}
	}
	// Three bus stops: by the point, 330 m east along Rua Um, and where Rua
	// Dois ends.
	nodes = append(nodes,
		pbftest.Node{ID: 300, LatE7: lat - 500, LonE7: lon + 1_000, Tags: [][2]string{{"highway", "bus_stop"}, {"name", "Parada <b>1</b>"}}},
		pbftest.Node{ID: 301, LatE7: lat, LonE7: lon + 30_000, Tags: [][2]string{{"highway", "bus_stop"}}},
		pbftest.Node{ID: 302, LatE7: lat + 30_000, LonE7: lon + 60_000, Tags: [][2]string{{"highway", "bus_stop"}, {"name", "Terminal"}}},
	)
	// Four bus lines: one along the two streets, one coming back the same
	// way, one that only runs along Rua Um, and one on Rua Ilha.
	bus := func(id int64, ways []int64, tags ...[2]string) pbftest.Relation {
		relation := pbftest.Relation{ID: id, Tags: append([][2]string{{"type", "route"}, {"route", "bus"}}, tags...)}
		for _, way := range ways {
			relation.Members = append(relation.Members, pbftest.Member{Type: 1, ID: way})
		}
		return relation
	}
	relations := []pbftest.Relation{
		bus(500, []int64{8, 9}, [2]string{"ref", "042"}, [2]string{"from", "Centro"}, [2]string{"to", "Praia"}),
		bus(501, []int64{9, 8}, [2]string{"ref", "042"}, [2]string{"name", "Volta"}, [2]string{"from", "Praia"}, [2]string{"to", "Centro"}, [2]string{"network", "Grande Recife"}, [2]string{"operator", "Empresa Y"}),
		bus(502, []int64{8}, [2]string{"ref", "7"}, [2]string{"operator", "Empresa X"}),
		bus(503, []int64{11}, [2]string{"ref", "900"}),
	}
	ways := []pbftest.Way{
		{ID: 8, Refs: []int64{200, 201}, Tags: [][2]string{{"highway", "residential"}, {"name", "Rua Um"}}},
		{ID: 9, Refs: []int64{201, 202}, Tags: [][2]string{{"highway", "residential"}, {"name", "Rua Dois"}}},
		{ID: 11, Refs: []int64{203, 204}, Tags: [][2]string{{"highway", "residential"}, {"name", "Rua Ilha"}}},
		{ID: 20, Refs: []int64{210, 211}, Tags: [][2]string{{"highway", "residential"}, {"name", "Rua da Aurora"}}},
		{ID: 21, Refs: []int64{212, 211}, Tags: [][2]string{{"highway", "residential"}, {"name", "Rua da Aurora"}}}, // drawn against the first piece
		{ID: 22, Refs: []int64{213, 214}, Tags: [][2]string{{"highway", "residential"}, {"name", "Rua Aurora"}}},
		{ID: 23, Refs: []int64{216, 217, 218}, Tags: [][2]string{{"highway", "primary"}, {"name", "Avenida Áurea"}}},
		{ID: 24, Refs: []int64{219, 220}, Tags: [][2]string{{"highway", "footway"}, {"name", "Beco do Sol"}}},
		{ID: 25, Refs: []int64{214, 215, 218, 214}, Tags: [][2]string{{"building", "yes"}, {"name", "Edifício Aurora"}}},
		{ID: 7_000_000_000, Refs: []int64{40, 41, 42, 43, 40}, Tags: [][2]string{{"amenity", "bank"}, {"brand", "Banco do Brasil"}}},
	}
	return siteOf(t, nodes, ways, relations)
}

// siteOf imports a map into a temporary folder and returns the endpoints
// that answer from it, with the router and the folder.
func siteOf(t testing.TB, nodes []pbftest.Node, ways []pbftest.Way, relations []pbftest.Relation) (http.Handler, route.Router, string) {
	t.Helper()
	file, err := pbftest.EncodeBytes(nodes, pbftest.Options{Dense: true, Sorted: true, Ways: ways, Relations: relations})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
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
	if _, err := nearby.Build(stores, dir); err != nil {
		t.Fatal(err)
	}
	index, err := nearby.Open(dir, stores)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { index.Close() })
	router := route.Router{Stores: stores, Index: index}
	mux := http.NewServeMux()
	Register(mux, index, router, dir, Budget{}, nil) // no limit: these tests ask as fast as they can
	return mux, router, dir
}

// townAndRouter is town, with the router its routes come from.
func townAndRouter(t testing.TB) (http.Handler, route.Router) {
	site, router, _ := townIn(t)
	return site, router
}

// ask sends a request and returns the answer.
func ask(site http.Handler, method, address string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	site.ServeHTTP(recorder, httptest.NewRequest(method, address, nil))
	return recorder
}

// answerOf is an answer of any endpoint, read the way a strict client would:
// nothing but the two keys, and data a list.
type answerOf[T any] struct {
	Meta *struct {
		Error *struct {
			Code, Message, Parameter string
		}
		Next string
	}
	Data *[]T
}

func read[T any](t *testing.T, recorder *httptest.ResponseRecorder) answerOf[T] {
	t.Helper()
	var answer answerOf[T]
	decoder := json.NewDecoder(bytes.NewReader(recorder.Body.Bytes()))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&answer); err != nil {
		t.Fatalf("status %d: %v: %s", recorder.Code, err, recorder.Body)
	}
	if answer.Meta == nil || answer.Data == nil {
		t.Fatalf("status %d: meta or data is missing or null: %s", recorder.Code, recorder.Body)
	}
	header := recorder.Header()
	if header.Get("Content-Type") != "application/json; charset=utf-8" || header.Get("Content-Length") != strconv.Itoa(recorder.Body.Len()) ||
		!regexp.MustCompile(`^app;dur=\d+\.\d{3}$`).MatchString(header.Get("Server-Timing")) {
		t.Errorf("headers of %s: %v", recorder.Body, header)
	}
	return answer
}

// The item of /v1/places/nearby, with every key it has.
type nearItem struct {
	Place struct {
		ID, Name, Category string
		At                 struct{ Lat, Lon float64 }
	}
	Meters int
}

func TestPlacesNearby(t *testing.T) {
	site := town(t)
	const here = "lat=-8&lon=-34.9"

	// The answer, to the letter: the form, the order of the keys, the
	// number of decimals, the name written as text.
	recorder := ask(site, "GET", "/v1/places/nearby?"+here+"&radius=120&categories=pharmacy,bakery")
	// The name goes out as JSON writes any text, with the signs of HTML
	// written as escapes.
	name, _ := json.Marshal(`Farmácia <b>"Zero"</b> & Cia`)
	if strings.ContainsAny(string(name), "<>&") {
		t.Fatalf("the name as JSON: %s", name)
	}
	want := `{"meta":{},"data":[` +
		`{"place":{"id":"n10","name":` + string(name) + `,"category":"pharmacy","at":{"lat":-8,"lon":-34.9}},"meters":0},` +
		`{"place":{"id":"n30","name":"","category":"bakery","at":{"lat":-7.99955,"lon":-34.9}},"meters":50},` +
		`{"place":{"id":"n11","name":"Farmácia 1","category":"pharmacy","at":{"lat":-7.9991,"lon":-34.9}},"meters":100}]}`
	if recorder.Code != http.StatusOK || recorder.Body.String() != want {
		t.Errorf("status %d\n got %s\nwant %s", recorder.Code, recorder.Body, want)
	}
	first := read[nearItem](t, recorder)
	if len(*first.Data) != 3 || (*first.Data)[0].Place.Name != `Farmácia <b>"Zero"</b> & Cia` || first.Meta.Error != nil || first.Meta.Next != "" {
		t.Errorf("read back: %+v", first)
	}

	// A building is where the centre of its box is, and is named by its
	// brand when it has no name. Its id says it is not a node, and is text:
	// the number does not fit in 32 bits.
	recorder = ask(site, "GET", "/v1/places/nearby?"+here+"&categories=bank")
	bank := read[nearItem](t, recorder)
	if len(*bank.Data) != 1 || (*bank.Data)[0].Place.ID != "w7000000000" || (*bank.Data)[0].Place.Name != "Banco do Brasil" ||
		(*bank.Data)[0].Place.At.Lat != -7.99865 || (*bank.Data)[0].Meters != 150 || !strings.Contains(recorder.Body.String(), `"id":"w7000000000"`) {
		t.Errorf("the bank: %s", recorder.Body)
	}

	// Without a radius it is 300 m, and the limit of the circle is inside it.
	plain := read[nearItem](t, ask(site, "GET", "/v1/places/nearby?"+here+"&categories=pharmacy"))
	if len(*plain.Data) != 3 || (*plain.Data)[2].Meters != 200 {
		t.Errorf("default radius: %+v", *plain.Data)
	}
	edge := read[nearItem](t, ask(site, "GET", "/v1/places/nearby?"+here+"&categories=pharmacy&radius=301"))
	if len(*edge.Data) != 4 || (*edge.Data)[3].Meters != 300 {
		t.Errorf("301 m: %+v", *edge.Data)
	}

	// Nothing there: a list with nothing in it, and still status 200.
	recorder = ask(site, "GET", "/v1/places/nearby?"+here+"&categories=fuel")
	if recorder.Code != http.StatusOK || recorder.Body.String() != `{"meta":{},"data":[]}` {
		t.Errorf("nothing near: status %d, %s", recorder.Code, recorder.Body)
	}
	// What is of no category is not found under any.
	everything := "atm,bank,pharmacy,hospital,clinic,fuel,restaurant,bakery,supermarket,lottery,school,police,post_office,parking"
	all := read[nearItem](t, ask(site, "GET", "/v1/places/nearby?"+here+"&radius=5000&limit=100&categories="+everything))
	if len(*all.Data) != 35 {
		t.Errorf("every category: %d places, want the 7 pharmacies, the bakery, the bank, the supermarket and the 25 car parks", len(*all.Data))
	}
	// A distance is given to the nearest metre: 77.8 m is 78.
	market := read[nearItem](t, ask(site, "GET", "/v1/places/nearby?"+here+"&categories=supermarket"))
	if len(*market.Data) != 1 || (*market.Data)[0].Meters != 78 {
		t.Errorf("the supermarket: %+v", *market.Data)
	}
	for _, item := range *all.Data {
		if item.Place.Name == "Café" {
			t.Error("the café was found")
		}
	}
}

func TestPages(t *testing.T) {
	site := town(t)
	const question = "/v1/places/nearby?lat=-8&lon=-34.9&radius=1000&categories=pharmacy&limit=3"

	// Seven pharmacies in pages of three: 3, 3 and 1, each page saying
	// where the next one starts, the last one saying nothing.
	var ids []string
	after, pages := "", 0
	for {
		address := question
		if after != "" {
			address += "&after=" + after
		}
		recorder := ask(site, "GET", address)
		page := read[nearItem](t, recorder)
		if recorder.Code != http.StatusOK || len(*page.Data) == 0 || len(*page.Data) > 3 {
			t.Fatalf("page after %q: status %d, %s", after, recorder.Code, recorder.Body)
		}
		for _, item := range *page.Data {
			ids = append(ids, item.Place.ID)
		}
		pages++
		if after = page.Meta.Next; after == "" {
			if strings.Contains(recorder.Body.String(), "next") {
				t.Errorf("the last page mentions next: %s", recorder.Body)
			}
			break
		}
		if pages > 5 {
			t.Fatal("the pages do not end")
		}
	}
	if strings.Join(ids, " ") != "n10 n11 n12 n13 n14 n15 n16" || pages != 3 {
		t.Errorf("%d pages: %v", pages, ids)
	}

	// A list that ends exactly at the limit does not promise more.
	exact := read[nearItem](t, ask(site, "GET", "/v1/places/nearby?lat=-8&lon=-34.9&radius=1000&categories=pharmacy&limit=7"))
	if len(*exact.Data) != 7 || exact.Meta.Next != "" {
		t.Errorf("limit 7 of 7: %d places, next %q", len(*exact.Data), exact.Meta.Next)
	}
	// One less, and it does.
	almost := read[nearItem](t, ask(site, "GET", "/v1/places/nearby?lat=-8&lon=-34.9&radius=1000&categories=pharmacy&limit=6"))
	if len(*almost.Data) != 6 || almost.Meta.Next != "6" {
		t.Errorf("limit 6 of 7: %d places, next %q", len(*almost.Data), almost.Meta.Next)
	}
	// After the end there is nothing, which is not an error.
	beyond := ask(site, "GET", question+"&after=50")
	if beyond.Code != http.StatusOK || beyond.Body.String() != `{"meta":{},"data":[]}` {
		t.Errorf("after the end: status %d, %s", beyond.Code, beyond.Body)
	}
	// Without a limit an answer has twenty places, and with the largest
	// one, all twenty-five car parks.
	const parks = "/v1/places/nearby?lat=-8&lon=-34.9&radius=3000&categories=parking"
	twenty := read[nearItem](t, ask(site, "GET", parks))
	if len(*twenty.Data) != 20 || twenty.Meta.Next != "20" || (*twenty.Data)[0].Place.ID != "n100" {
		t.Errorf("default limit: %d places, next %q", len(*twenty.Data), twenty.Meta.Next)
	}
	rest := read[nearItem](t, ask(site, "GET", parks+"&after=20"))
	if len(*rest.Data) != 5 || rest.Meta.Next != "" || (*rest.Data)[4].Place.ID != "n124" {
		t.Errorf("the rest of the car parks: %d places, next %q", len(*rest.Data), rest.Meta.Next)
	}
	hundred := read[nearItem](t, ask(site, "GET", parks+"&limit=100"))
	if len(*hundred.Data) != 25 || hundred.Meta.Next != "" {
		t.Errorf("limit 100: %d places, next %q", len(*hundred.Data), hundred.Meta.Next)
	}
}

func TestWhatIsRefused(t *testing.T) {
	site := town(t)
	const good = "lat=-8&lon=-34.9&categories=pharmacy"
	cases := []struct {
		query, parameter, says string
	}{
		{"", "lat", "missing"},
		{"lon=-34.9&categories=pharmacy", "lat", "missing"},
		{"lat=-8&categories=pharmacy", "lon", "missing"},
		{"lat=-8&lon=-34.9", "categories", "missing"},
		{"lat=-8&lon=-34.9&categories=", "categories", "missing"},
		{"lat=&lon=-34.9&categories=pharmacy", "lat", "missing"},
		{"lat=x&lon=-34.9&categories=pharmacy", "lat", "from -90 to 90"},
		{"lat=-90.0001&lon=-34.9&categories=pharmacy", "lat", "from -90 to 90"},
		{"lat=90.0001&lon=-34.9&categories=pharmacy", "lat", "from -90 to 90"},
		{"lat=NaN&lon=-34.9&categories=pharmacy", "lat", "from -90 to 90"},
		{"lat=Inf&lon=-34.9&categories=pharmacy", "lat", "from -90 to 90"},
		{"lat=-8&lon=180.5&categories=pharmacy", "lon", "from -180 to 180"},
		{"lat=-8&lon=-180.5&categories=pharmacy", "lon", "from -180 to 180"},
		{"lat=-8,5&lon=-34.9&categories=pharmacy", "lat", "from -90 to 90"},
		{good + "&radius=0", "radius", "from 1 to 5000"},
		{good + "&radius=5001", "radius", "from 1 to 5000"},
		{good + "&radius=-300", "radius", "from 1 to 5000"},
		{good + "&radius=300.5", "radius", "whole number"},
		{good + "&radius=abc", "radius", "whole number"},
		{good + "&limit=0", "limit", "from 1 to 100"},
		{good + "&limit=101", "limit", "from 1 to 100"},
		{good + "&after=-1", "after", "next"},
		{good + "&after=abc", "after", "next"},
		{good + "&after=03", "after", "next"},
		{good + "&after=1000001", "after", "next"},
		{"lat=-8&lon=-34.9&categories=pharmacy,chemist", "categories", `"chemist" is not one of the ids`},
		{"lat=-8&lon=-34.9&categories=pharmacy,", "categories", `"" is not one of the ids`},
		{"lat=-8&lon=-34.9&categories=Pharmacy", "categories", "is not one of the ids"},
		{good + "&raduis=500", "raduis", "not a parameter of this endpoint"},
		{good + "&zeta=1&alpha=2", "alpha", "not a parameter of this endpoint"}, // the first by name, every time
		{"lat=x&lon=y&categories=z&radius=w", "lat", "from -90 to 90"},          // the first one asked about
	}
	for _, test := range cases {
		recorder := ask(site, "GET", "/v1/places/nearby?"+test.query)
		answer := read[nearItem](t, recorder)
		if recorder.Code != http.StatusBadRequest || len(*answer.Data) != 0 || answer.Meta.Error == nil {
			t.Errorf("%q: status %d, %s", test.query, recorder.Code, recorder.Body)
			continue
		}
		failure := answer.Meta.Error
		if failure.Code != "bad_parameter" || failure.Parameter != test.parameter || !strings.HasPrefix(failure.Message, test.parameter+": ") || !strings.Contains(failure.Message, test.says) {
			t.Errorf("%q: %+v, want parameter %q saying %q", test.query, *failure, test.parameter, test.says)
		}
		if !strings.HasSuffix(recorder.Body.String(), `"data":[]}`) {
			t.Errorf("%q: data is not an empty list: %s", test.query, recorder.Body)
		}
	}

	// What is accepted at the limits.
	for _, query := range []string{
		"lat=-90&lon=-180&categories=pharmacy", "lat=90&lon=180&categories=pharmacy&radius=1&limit=1", good + "&radius=5000&limit=100&after=1000000",
		good + "&radius=", good + ",pharmacy,bakery", "lat=-8.0000000001&lon=-3.49e1&categories=pharmacy",
	} {
		if recorder := ask(site, "GET", "/v1/places/nearby?"+query); recorder.Code != http.StatusOK {
			t.Errorf("%q: status %d, %s", query, recorder.Code, recorder.Body)
		}
	}

	// A query string that cannot be read whole is refused whole. A semicolon
	// where a comma was meant is the usual way to write one.
	for _, query := range []string{"lat=-8&lon=-34.9&categories=pharmacy;bakery", good + "&radius=%zz", "lat=-8;lon=-34.9"} {
		recorder := ask(site, "GET", "/v1/places/nearby?"+query)
		answer := read[nearItem](t, recorder)
		if recorder.Code != http.StatusBadRequest || answer.Meta.Error == nil || answer.Meta.Error.Code != "bad_query" || answer.Meta.Error.Parameter != "" ||
			!strings.Contains(recorder.Body.String(), `"data":[]`) || strings.Contains(recorder.Body.String(), "parameter") {
			t.Errorf("%q: status %d, %s", query, recorder.Code, recorder.Body)
		}
	}

	// Under /v1 even what does not exist answers in the form of the rest.
	for _, request := range [][2]string{
		{"GET", "/v1/"}, {"GET", "/v1/places"}, {"GET", "/v1/places/nearby/"}, {"GET", "/v1/places/nearby/x"}, {"GET", "/v1/categories/"},
		{"POST", "/v1/places/nearby?" + good}, {"DELETE", "/v1/categories"}, {"GET", "/v1/Categories"},
	} {
		recorder := ask(site, request[0], request[1])
		answer := read[struct{}](t, recorder)
		if recorder.Code != http.StatusNotFound || answer.Meta.Error == nil || answer.Meta.Error.Code != "not_found" || len(*answer.Data) != 0 ||
			!strings.Contains(answer.Meta.Error.Message, request[0]+" /v1/") {
			t.Errorf("%s %s: status %d, %s", request[0], request[1], recorder.Code, recorder.Body)
		}
	}
}

func TestCategories(t *testing.T) {
	site := town(t)
	recorder := ask(site, "GET", "/v1/categories")
	answer := read[struct{ ID, Label string }](t, recorder)
	all := features.Categories()
	if recorder.Code != http.StatusOK || len(*answer.Data) != len(all) || answer.Meta.Next != "" || answer.Meta.Error != nil {
		t.Fatalf("status %d, %s", recorder.Code, recorder.Body)
	}
	if !strings.HasPrefix(recorder.Body.String(), `{"meta":{},"data":[{"id":"atm","label":"Caixa eletrônico"},{"id":"bank","label":"Banco"},`) {
		t.Errorf("the start of the list: %s", recorder.Body)
	}
	// Every id listed is one the other endpoint takes.
	for i, listed := range *answer.Data {
		if listed.ID != all[i].ID() || listed.Label != all[i].Label() || listed.Label == "" {
			t.Errorf("category %d: %+v", i, listed)
		}
		if status := ask(site, "GET", "/v1/places/nearby?lat=-8&lon=-34.9&categories="+listed.ID).Code; status != http.StatusOK {
			t.Errorf("%q is listed and not accepted: status %d", listed.ID, status)
		}
	}
	// It has no parameters, and says so.
	refused := ask(site, "GET", "/v1/categories?q=farm")
	if failure := read[struct{}](t, refused).Meta.Error; refused.Code != http.StatusBadRequest || failure == nil || failure.Parameter != "q" {
		t.Errorf("with a parameter: status %d, %s", refused.Code, refused.Body)
	}
}

// A point goes out with six decimals at most, whatever the seventh was, and
// never in the notation with an exponent.
func TestPointHasSixDecimals(t *testing.T) {
	cases := map[[2]int32]string{
		{-80_640_200, -348_723_100}:   `{"lat":-8.06402,"lon":-34.87231}`,
		{-80_640_204, -348_723_105}:   `{"lat":-8.06402,"lon":-34.872311}`, // half goes away from zero
		{-80_640_205, 348_723_104}:    `{"lat":-8.064021,"lon":34.87231}`,
		{0, 0}:                        `{"lat":0,"lon":0}`,
		{4, -4}:                       `{"lat":0,"lon":0}`,
		{5, -5}:                       `{"lat":0.000001,"lon":-0.000001}`,
		{900_000_000, -1_800_000_000}: `{"lat":90,"lon":-180}`,
	}
	for position, want := range cases {
		encoded, err := json.Marshal(pointOf(position[0], position[1]))
		if err != nil || string(encoded) != want {
			t.Errorf("pointOf(%d, %d) = %s (%v), want %s", position[0], position[1], encoded, err, want)
		}
	}
	shape := regexp.MustCompile(`^\{"lat":-?\d{1,2}(\.\d{1,6})?,"lon":-?\d{1,3}(\.\d{1,6})?\}$`)
	random := rand.New(rand.NewSource(1))
	for i := 0; i < 200_000; i++ {
		latE7, lonE7 := int32(random.Intn(1_800_000_001)-900_000_000), int32(random.Int63n(3_600_000_001)-1_800_000_000)
		encoded, _ := json.Marshal(pointOf(latE7, lonE7))
		if !shape.Match(encoded) {
			t.Fatalf("pointOf(%d, %d) = %s", latE7, lonE7, encoded)
		}
		// And it is the nearest millionth of a degree: at most half of one away.
		var back struct{ Lat, Lon float64 }
		json.Unmarshal(encoded, &back)
		if diff := back.Lat*1e7 - float64(latE7); diff > 5.0001 || diff < -5.0001 {
			t.Fatalf("pointOf(%d, %d) = %s: the latitude moved %g", latE7, lonE7, encoded, diff)
		}
		if diff := back.Lon*1e7 - float64(lonE7); diff > 5.0001 || diff < -5.0001 {
			t.Fatalf("pointOf(%d, %d) = %s: the longitude moved %g", latE7, lonE7, encoded, diff)
		}
	}
}

// The item of /v1/routes, with every key it has.
type routeItem struct {
	Mode                                    string
	Meters, Seconds, StartMeters, EndMeters *int
	Steps                                   *[]struct {
		Name   string
		Meters int
	}
	Line *[][2]float64
}

func TestRoutes(t *testing.T) {
	site, router := townAndRouter(t)
	const along = "/v1/routes?from_lat=-8&from_lon=-34.9&to_lat=-7.997&to_lon=-34.894"

	// The answer, to the letter. The time is the one the router gives: its
	// speeds are its business.
	driven, err := router.Car(-80_000_000, -349_000_000, -79_970_000, -348_940_000)
	if err != nil || driven.Seconds < 60 || driven.Seconds > 300 {
		t.Fatalf("the router itself: %+v, %v", driven, err)
	}
	recorder := ask(site, "GET", along)
	want := fmt.Sprintf(`{"meta":{},"data":[{"mode":"car","meters":994,"seconds":%d,"startMeters":0,"endMeters":0,`+
		`"steps":[{"name":"Rua Um","meters":661},{"name":"Rua Dois","meters":334}],`+
		`"line":[[-34.9,-8],[-34.894,-8],[-34.894,-7.997]]}]}`, int(math.Round(driven.Seconds)))
	if recorder.Code != http.StatusOK || recorder.Body.String() != want {
		t.Errorf("status %d\n got %s\nwant %s", recorder.Code, recorder.Body, want)
	}
	read[routeItem](t, recorder)

	// The mode can be said, and the points need not be on a street: the
	// route starts 28 m from the first one, and says so. Every measure of
	// this route is nearer the whole number above it than the one below:
	// measures are rounded, not cut.
	driven, err = router.Car(-80_002_500, -348_975_000, -79_980_000, -348_940_000)
	if err != nil || driven.Seconds-math.Floor(driven.Seconds) < 0.5 || driven.Meters-math.Floor(driven.Meters) < 0.5 || driven.StartMeters-math.Floor(driven.StartMeters) < 0.5 {
		t.Fatalf("the router itself, off the street: %+v, %v", driven, err)
	}
	recorder = ask(site, "GET", "/v1/routes?from_lat=-8.00025&from_lon=-34.8975&to_lat=-7.998&to_lon=-34.894&mode=car")
	answer := read[routeItem](t, recorder)
	if recorder.Code != http.StatusOK || len(*answer.Data) != 1 {
		t.Fatalf("off the street: status %d, %s", recorder.Code, recorder.Body)
	}
	off := (*answer.Data)[0]
	if off.Mode != "car" || *off.StartMeters != 28 || *off.EndMeters != 0 || *off.Meters != 608 || *off.Seconds != int(math.Ceil(driven.Seconds)) ||
		len(*off.Steps) != 2 || (*off.Steps)[0].Name != "Rua Um" || (*off.Steps)[1].Name != "Rua Dois" ||
		len(*off.Line) != 3 || (*off.Line)[0] != [2]float64{-34.8975, -8} || (*off.Line)[1] != [2]float64{-34.894, -8} || (*off.Line)[2] != [2]float64{-34.894, -7.998} {
		t.Errorf("off the street: %s", recorder.Body)
	}

	// From a point to itself: a route of nothing, with every key still there
	// and the lists as lists.
	recorder = ask(site, "GET", "/v1/routes?from_lat=-8&from_lon=-34.897&to_lat=-8&to_lon=-34.897")
	still := read[routeItem](t, recorder)
	if recorder.Code != http.StatusOK || len(*still.Data) != 1 {
		t.Fatalf("to the same point: status %d, %s", recorder.Code, recorder.Body)
	}
	if one := (*still.Data)[0]; one.Meters == nil || *one.Meters != 0 || one.Seconds == nil || one.StartMeters == nil || one.EndMeters == nil || one.Steps == nil || one.Line == nil ||
		strings.Contains(recorder.Body.String(), "null") {
		t.Errorf("to the same point: %s", recorder.Body)
	}

	// A request that is right and has no answer: 422, the reason as a code.
	for _, test := range []struct{ query, code, says string }{
		{"from_lat=-8&from_lon=-34.9&to_lat=-7&to_lon=-34.9", "too_far", "more than 60 km"},
		{"from_lat=-8.1&from_lon=-34.9&to_lat=-8&to_lon=-34.9", "no_street_near_from", "within 500 m of the point given by from_lat and from_lon"},
		{"from_lat=-8&from_lon=-34.9&to_lat=-8.1&to_lon=-34.9", "no_street_near_to", "within 500 m of the point given by to_lat and to_lon"},
		{"from_lat=-8.1&from_lon=-34.9&to_lat=-8.2&to_lon=-34.9", "no_street_near_from", "from_lat"},
		{"from_lat=-8&from_lon=-34.9&to_lat=-8.027&to_lon=-34.9", "no_route", "do not connect them"},
	} {
		recorder := ask(site, "GET", "/v1/routes?"+test.query)
		answer := read[routeItem](t, recorder)
		if recorder.Code != http.StatusUnprocessableEntity || len(*answer.Data) != 0 || answer.Meta.Error == nil ||
			answer.Meta.Error.Code != test.code || answer.Meta.Error.Parameter != "" || !strings.Contains(answer.Meta.Error.Message, test.says) {
			t.Errorf("%q: status %d, %s", test.query, recorder.Code, recorder.Body)
		}
	}

	// A request that is wrong: 400, and the parameter.
	const good = "from_lat=-8&from_lon=-34.9&to_lat=-7.997&to_lon=-34.894"
	for _, test := range []struct{ query, parameter, says string }{
		{"", "from_lat", "missing"},
		{"from_lon=-34.9&to_lat=-7.997&to_lon=-34.894", "from_lat", "missing"},
		{"from_lat=-8&to_lat=-7.997&to_lon=-34.894", "from_lon", "missing"},
		{"from_lat=-8&from_lon=-34.9&to_lon=-34.894", "to_lat", "missing"},
		{"from_lat=-8&from_lon=-34.9&to_lat=-7.997", "to_lon", "missing"},
		{"from_lat=-8&from_lon=-34.9&to_lat=-97&to_lon=-34.894", "to_lat", "from -90 to 90"},
		{"from_lat=-8&from_lon=-34.9&to_lat=-7.997&to_lon=181", "to_lon", "from -180 to 180"},
		{good + "&mode=foot", "mode", "must be one of: car"},
		{good + "&mode=Car", "mode", "must be one of: car"},
		{good + "&lat=-8", "lat", "not a parameter of this endpoint"},
		{"lat=-8&lon=-34.9", "from_lat", "missing"},
	} {
		recorder := ask(site, "GET", "/v1/routes?"+test.query)
		answer := read[routeItem](t, recorder)
		if recorder.Code != http.StatusBadRequest || len(*answer.Data) != 0 || answer.Meta.Error == nil || answer.Meta.Error.Code != "bad_parameter" ||
			answer.Meta.Error.Parameter != test.parameter || !strings.Contains(answer.Meta.Error.Message, test.says) {
			t.Errorf("%q: status %d, %s", test.query, recorder.Code, recorder.Body)
		}
	}
	if recorder := ask(site, "GET", "/v1/routes?"+good+"&mode="); recorder.Code != http.StatusOK {
		t.Errorf("an empty mode: status %d, %s", recorder.Code, recorder.Body)
	}
	if recorder := ask(site, "POST", along); recorder.Code != http.StatusNotFound {
		t.Errorf("POST: status %d", recorder.Code)
	}
}

// The items of the endpoints about buses and of /v1/dataset, with every key
// they have.
type (
	stopItem struct {
		Stop struct {
			ID, Name string
			At       struct{ Lat, Lon float64 }
		}
		Meters int
	}
	lineItem       struct{ ID, Ref, Name, Network string }
	connectionItem struct {
		TransitLine lineItem
		Direction   string
	}
	datasetItem struct {
		Source, BuiltAt                              string
		Nodes, Ways, Relations, Places, TransitLines *int
	}
)

func TestTransitStops(t *testing.T) {
	site := town(t)

	// The answer, to the letter: the stop by the point, 12 m away.
	name, _ := json.Marshal("Parada <b>1</b>")
	recorder := ask(site, "GET", "/v1/transit/stops/nearby?lat=-8&lon=-34.9")
	want := `{"meta":{},"data":[{"stop":{"id":"n300","name":` + string(name) + `,"at":{"lat":-8.00005,"lon":-34.8999}},"meters":12}]}`
	if recorder.Code != http.StatusOK || recorder.Body.String() != want {
		t.Errorf("status %d\n got %s\nwant %s", recorder.Code, recorder.Body, want)
	}
	read[stopItem](t, recorder)

	// A wider circle takes the next one in, nearest first, and the list is
	// read in pages like any other.
	wide := read[stopItem](t, ask(site, "GET", "/v1/transit/stops/nearby?lat=-8&lon=-34.9&radius=400"))
	if stops := *wide.Data; len(stops) != 2 || stops[0].Stop.ID != "n300" || stops[1].Stop.ID != "n301" || stops[1].Stop.Name != "" ||
		stops[1].Meters != 330 || stops[1].Stop.At.Lon != -34.897 || wide.Meta.Next != "" {
		t.Errorf("within 400 m: %+v, next %q", stops, wide.Meta.Next)
	}
	first := read[stopItem](t, ask(site, "GET", "/v1/transit/stops/nearby?lat=-8&lon=-34.9&radius=400&limit=1"))
	if len(*first.Data) != 1 || (*first.Data)[0].Stop.ID != "n300" || first.Meta.Next != "1" {
		t.Errorf("first page: %+v, next %q", *first.Data, first.Meta.Next)
	}
	second := read[stopItem](t, ask(site, "GET", "/v1/transit/stops/nearby?lat=-8&lon=-34.9&radius=400&limit=1&after=1"))
	if len(*second.Data) != 1 || (*second.Data)[0].Stop.ID != "n301" || second.Meta.Next != "" {
		t.Errorf("second page: %+v, next %q", *second.Data, second.Meta.Next)
	}
	for _, after := range []string{"2", "3", "50"} {
		recorder := ask(site, "GET", "/v1/transit/stops/nearby?lat=-8&lon=-34.9&radius=400&after="+after)
		if past := read[stopItem](t, recorder); recorder.Code != http.StatusOK || len(*past.Data) != 0 || past.Meta.Next != "" || past.Meta.Error != nil {
			t.Errorf("past the end, after %s: status %d, %s", after, recorder.Code, recorder.Body)
		}
	}
	// 2 km is the most; a stop 12 m away is not within 12 m when it is 12.3.
	if far := read[stopItem](t, ask(site, "GET", "/v1/transit/stops/nearby?lat=-8&lon=-34.9&radius=2000")); len(*far.Data) != 3 {
		t.Errorf("within 2 km: %d stops", len(*far.Data))
	}
	if near := read[stopItem](t, ask(site, "GET", "/v1/transit/stops/nearby?lat=-8&lon=-34.9&radius=12")); len(*near.Data) != 0 {
		t.Errorf("within 12 m: %+v", *near.Data)
	}
	if none := ask(site, "GET", "/v1/transit/stops/nearby?lat=10&lon=10"); none.Code != http.StatusOK || none.Body.String() != `{"meta":{},"data":[]}` {
		t.Errorf("where there is nothing: status %d, %s", none.Code, none.Body)
	}

	for _, test := range []struct{ query, parameter, says string }{
		{"lon=-34.9", "lat", "missing"},
		{"lat=-8&lon=-34.9&radius=2001", "radius", "from 1 to 2000"},
		{"lat=-8&lon=-34.9&radius=0", "radius", "from 1 to 2000"},
		{"lat=-8&lon=-34.9&limit=101", "limit", "from 1 to 100"},
		{"lat=-8&lon=-34.9&categories=atm", "categories", "not a parameter of this endpoint"},
	} {
		recorder := ask(site, "GET", "/v1/transit/stops/nearby?"+test.query)
		answer := read[stopItem](t, recorder)
		if recorder.Code != http.StatusBadRequest || len(*answer.Data) != 0 || answer.Meta.Error == nil || answer.Meta.Error.Code != "bad_parameter" ||
			answer.Meta.Error.Parameter != test.parameter || !strings.Contains(answer.Meta.Error.Message, test.says) {
			t.Errorf("%q: status %d, %s", test.query, recorder.Code, recorder.Body)
		}
	}
}

func TestTransitLines(t *testing.T) {
	site := town(t)

	// The three lines of Rua Um, in the order of their numbers: 7 comes
	// before 042. A line without a name is called by its ends, and only
	// then; one without a network, by who runs it.
	recorder := ask(site, "GET", "/v1/transit/lines/nearby?lat=-8&lon=-34.9")
	want := `{"meta":{},"data":[{"id":"r502","ref":"7","name":"","network":"Empresa X"},` +
		`{"id":"r500","ref":"042","name":"Centro - Praia","network":""},` +
		`{"id":"r501","ref":"042","name":"Volta","network":"Grande Recife"}]}`
	if recorder.Code != http.StatusOK || recorder.Body.String() != want {
		t.Errorf("status %d\n got %s\nwant %s", recorder.Code, recorder.Body, want)
	}
	read[lineItem](t, recorder)

	first := read[lineItem](t, ask(site, "GET", "/v1/transit/lines/nearby?lat=-8&lon=-34.9&limit=2"))
	rest := read[lineItem](t, ask(site, "GET", "/v1/transit/lines/nearby?lat=-8&lon=-34.9&limit=2&after=2"))
	if len(*first.Data) != 2 || first.Meta.Next != "2" || len(*rest.Data) != 1 || (*rest.Data)[0].ID != "r501" || rest.Meta.Next != "" {
		t.Errorf("pages: %+v next %q, then %+v next %q", *first.Data, first.Meta.Next, *rest.Data, rest.Meta.Next)
	}
	// Where Rua Dois ends, 334 m from Rua Um: the two lines that go up it.
	if up := *read[lineItem](t, ask(site, "GET", "/v1/transit/lines/nearby?lat=-7.997&lon=-34.894")).Data; len(up) != 2 || up[0].ID != "r500" || up[1].ID != "r501" {
		t.Errorf("at the end of Rua Dois: %+v", up)
	}
	// With a circle that reaches Rua Um from there, the third one too.
	if up := *read[lineItem](t, ask(site, "GET", "/v1/transit/lines/nearby?lat=-7.997&lon=-34.894&radius=340")).Data; len(up) != 3 {
		t.Errorf("at the end of Rua Dois, within 340 m: %+v", up)
	}
	if island := *read[lineItem](t, ask(site, "GET", "/v1/transit/lines/nearby?lat=-8.027&lon=-34.9")).Data; len(island) != 1 || island[0].Ref != "900" {
		t.Errorf("on Rua Ilha: %+v", island)
	}
	recorder = ask(site, "GET", "/v1/transit/lines/nearby?lat=-8&lon=-34.9&radius=2001")
	if answer := read[lineItem](t, recorder); recorder.Code != http.StatusBadRequest || answer.Meta.Error == nil || answer.Meta.Error.Parameter != "radius" {
		t.Errorf("radius 2001: status %d, %s", recorder.Code, recorder.Body)
	}
}

func TestTransitConnections(t *testing.T) {
	site := town(t)
	const start, end, midway = "lat=-8&%slon=-34.9", "lat=-7.997&%slon=-34.894", "lat=-8&%slon=-34.897"
	between := func(from, to string) string {
		return "/v1/transit/connections?" + fmt.Sprintf(strings.ReplaceAll(from, "lat", "from_lat"), "from_") + "&" + fmt.Sprintf(strings.ReplaceAll(to, "lat", "to_lat"), "to_")
	}

	// From the start of Rua Um to the end of Rua Dois: the line that lists
	// the streets in that order goes forth, the one that comes back goes
	// back, and the one that never leaves Rua Um does not link them.
	recorder := ask(site, "GET", between(start, end))
	want := `{"meta":{},"data":[{"transitLine":{"id":"r500","ref":"042","name":"Centro - Praia","network":""},"direction":"forth"},` +
		`{"transitLine":{"id":"r501","ref":"042","name":"Volta","network":"Grande Recife"},"direction":"back"}]}`
	if recorder.Code != http.StatusOK || recorder.Body.String() != want {
		t.Errorf("%s: status %d\n got %s\nwant %s", between(start, end), recorder.Code, recorder.Body, want)
	}
	read[connectionItem](t, recorder)

	// The other way round, the directions change places.
	if back := *read[connectionItem](t, ask(site, "GET", between(end, start))).Data; len(back) != 2 ||
		back[0].TransitLine.ID != "r500" || back[0].Direction != "back" || back[1].TransitLine.ID != "r501" || back[1].Direction != "forth" {
		t.Errorf("from the end to the start: %+v", back)
	}
	// Two points on the same street: the order of the streets cannot tell.
	same := *read[connectionItem](t, ask(site, "GET", between(start, midway))).Data
	if len(same) != 3 || same[0].TransitLine.ID != "r502" || same[0].Direction != "both" || same[1].Direction != "both" || same[2].Direction != "both" {
		t.Errorf("along Rua Um: %+v", same)
	}
	paged := read[connectionItem](t, ask(site, "GET", between(start, midway)+"&limit=2"))
	if len(*paged.Data) != 2 || paged.Meta.Next != "2" {
		t.Errorf("first page: %+v, next %q", *paged.Data, paged.Meta.Next)
	}
	// A wider circle at the end of Rua Dois reaches Rua Um, and the third line.
	if wide := *read[connectionItem](t, ask(site, "GET", between(start, end)+"&radius=340")).Data; len(wide) != 3 {
		t.Errorf("within 340 m: %+v", wide)
	}
	// No line in common: an empty list, and nothing wrong.
	if none := ask(site, "GET", between(start, "lat=-8.027&%slon=-34.9")); none.Code != http.StatusOK || none.Body.String() != `{"meta":{},"data":[]}` {
		t.Errorf("to Rua Ilha: status %d, %s", none.Code, none.Body)
	}

	for _, test := range []struct{ query, parameter string }{
		{"from_lat=-8&from_lon=-34.9&to_lon=-34.894", "to_lat"},
		{"to_lat=-8&to_lon=-34.9", "from_lat"},
		{"from_lat=-8&from_lon=-34.9&to_lat=-7.997&to_lon=-34.894&radius=5000", "radius"},
		{"from_lat=-8&from_lon=-34.9&to_lat=-7.997&to_lon=-34.894&mode=car", "mode"},
	} {
		recorder := ask(site, "GET", "/v1/transit/connections?"+test.query)
		answer := read[connectionItem](t, recorder)
		if recorder.Code != http.StatusBadRequest || answer.Meta.Error == nil || answer.Meta.Error.Code != "bad_parameter" || answer.Meta.Error.Parameter != test.parameter {
			t.Errorf("%q: status %d, %s", test.query, recorder.Code, recorder.Body)
		}
	}
}

func TestDataset(t *testing.T) {
	site := town(t)
	recorder := ask(site, "GET", "/v1/dataset")
	answer := read[datasetItem](t, recorder)
	if recorder.Code != http.StatusOK || len(*answer.Data) != 1 {
		t.Fatalf("status %d, %s", recorder.Code, recorder.Body)
	}
	// 59 nodes, 10 ways and 4 relations were imported; 35 of them are
	// places of some category (the café is of none), and the 4 relations
	// are bus lines.
	held := (*answer.Data)[0]
	if held.Nodes == nil || *held.Nodes != 59 || held.Ways == nil || *held.Ways != 10 || held.Relations == nil || *held.Relations != 4 ||
		held.Places == nil || *held.Places != 35 || held.TransitLines == nil || *held.TransitLines != 4 {
		t.Errorf("counts: %s", recorder.Body)
	}
	if !regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ$`).MatchString(held.BuiltAt) || !strings.Contains(recorder.Body.String(), `"source":`) {
		t.Errorf("builtAt %q, in %s", held.BuiltAt, recorder.Body)
	}
	recorder = ask(site, "GET", "/v1/dataset?lat=1")
	if refused := read[datasetItem](t, recorder); recorder.Code != http.StatusBadRequest || refused.Meta.Error == nil || refused.Meta.Error.Parameter != "lat" {
		t.Errorf("with a parameter: status %d, %s", recorder.Code, recorder.Body)
	}
}

// post sends a request with a body and returns the answer.
func post(site http.Handler, address, body string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	site.ServeHTTP(recorder, httptest.NewRequest("POST", address, strings.NewReader(body)))
	return recorder
}

// The item of /v1/places/along, with every key it has.
type alongItem struct {
	Place struct {
		ID, Name, Category string
		At                 struct{ Lat, Lon float64 }
	}
	AlongMeters, Meters *int
	Side                string
}

// A line going north, 22 m to the east of the column of pharmacies of the
// town: it starts 50 m south of the first one and ends 50 m north of the
// last. And the same line coming back.
const (
	northwards = `[[-34.8998,-8.00045],[-34.8998,-7.99415]]`
	southwards = `[[-34.8998,-7.99415],[-34.8998,-8.00045]]`
)

func TestPlacesAlong(t *testing.T) {
	site := town(t)
	const four = `"categories":["pharmacy","bakery","supermarket","bank"]`

	// The answer, to the letter: the first place the line passes, 50 m
	// from its start and 22 m to its left.
	name, _ := json.Marshal(`Farmácia <b>"Zero"</b> & Cia`)
	recorder := post(site, "/v1/places/along", `{"line":`+northwards+`,`+four+`,"limit":1}`)
	want := `{"meta":{"next":"1"},"data":[{"place":{"id":"n10","name":` + string(name) + `,"category":"pharmacy","at":{"lat":-8,"lon":-34.9}},"alongMeters":50,"meters":22,"side":"left"}]}`
	if recorder.Code != http.StatusOK || recorder.Body.String() != want {
		t.Errorf("status %d\n got %s\nwant %s", recorder.Code, recorder.Body, want)
	}
	read[alongItem](t, recorder)

	// All of them, in the order they are passed: the seven pharmacies, a
	// hundred metres apart, with the bakery, the supermarket and the bank,
	// which is a building, between them.
	passed := func(answer answerOf[alongItem]) (ids string, along []int) {
		for _, item := range *answer.Data {
			ids += item.Place.ID + " "
			along = append(along, *item.AlongMeters)
		}
		return ids, along
	}
	whole := read[alongItem](t, post(site, "/v1/places/along", `{"line":`+northwards+`,`+four+`}`))
	ids, along := passed(whole)
	if ids != "n10 n30 n32 n11 w7000000000 n12 n13 n14 n15 n16 " || fmt.Sprint(along) != "[50 100 128 150 200 250 350 450 550 650]" || whole.Meta.Next != "" {
		t.Errorf("going north: %s%v, next %q", ids, along, whole.Meta.Next)
	}
	for _, item := range *whole.Data {
		if item.Side != "left" || item.Meters == nil || *item.Meters != 22 {
			t.Errorf("going north: %+v is not 22 m to the left", item.Place.ID)
		}
	}
	// The same line the other way: the last is the first, and all are on
	// the other side.
	back := read[alongItem](t, post(site, "/v1/places/along", `{"line":`+southwards+`,`+four+`}`))
	ids, along = passed(back)
	if ids != "n16 n15 n14 n13 n12 w7000000000 n11 n32 n30 n10 " || fmt.Sprint(along) != "[50 150 250 350 450 500 550 573 600 650]" || (*back.Data)[0].Side != "right" {
		t.Errorf("going south: %s%v, the first to the %s", ids, along, (*back.Data)[0].Side)
	}

	// Fewer categories, fewer places; a narrower strip, none: they are
	// 22.02 m from the line, which is more than 22.
	if only := read[alongItem](t, post(site, "/v1/places/along", `{"line":`+northwards+`,"categories":["bank","bakery"]}`)); len(*only.Data) != 2 {
		t.Errorf("bank and bakery: %s", fmt.Sprint(passed(only)))
	}
	for radius, count := range map[int]int{10: 0, 22: 0, 23: 10, 500: 10} {
		recorder := post(site, "/v1/places/along", fmt.Sprintf(`{"line":%s,%s,"radius":%d}`, northwards, four, radius))
		if answer := read[alongItem](t, recorder); recorder.Code != http.StatusOK || len(*answer.Data) != count {
			t.Errorf("radius %d: status %d, %d places, want %d", radius, recorder.Code, len(*answer.Data), count)
		}
	}
	// Along the row of 25 car parks, 30 m to the north of it: twenty come,
	// and the rest when asked for.
	parks := `{"line":[[-34.8823,-7.99973],[-34.8789,-7.99973]],"categories":["parking"]`
	first := read[alongItem](t, post(site, "/v1/places/along", parks+`}`))
	rest := read[alongItem](t, post(site, "/v1/places/along", parks+`,"after":"20"}`))
	if len(*first.Data) != 20 || first.Meta.Next != "20" || (*first.Data)[0].Place.ID != "n100" || (*first.Data)[0].Side != "right" ||
		len(*rest.Data) != 5 || rest.Meta.Next != "" || (*rest.Data)[4].Place.ID != "n124" {
		t.Errorf("car parks: %d and next %q, then %d and next %q", len(*first.Data), first.Meta.Next, len(*rest.Data), rest.Meta.Next)
	}
	if none := post(site, "/v1/places/along", `{"line":[[10,10],[10.01,10]],"categories":["fuel"]}`); none.Code != http.StatusOK || none.Body.String() != `{"meta":{},"data":[]}` {
		t.Errorf("where there is nothing: status %d, %s", none.Code, none.Body)
	}

	// What is refused, and how it is said.
	long := `[[-34.9,-8],[-33.4,-8]]` // 165 km
	many := "[" + strings.Repeat("[-34.9,-8],", 10_000) + "[-34.9,-8]]"
	for _, test := range []struct{ body, code, parameter, says string }{
		{`{` + four + `}`, "bad_parameter", "line", "missing"},
		{`{"line":[[-34.9,-8]],` + four + `}`, "bad_parameter", "line", "2 to 10000 points"},
		{`{"line":` + many + `,` + four + `}`, "bad_parameter", "line", "2 to 10000 points"},
		{`{"line":"abc",` + four + `}`, "bad_parameter", "line", "2 to 10000 points"},
		{`{"line":null,` + four + `}`, "bad_parameter", "line", "2 to 10000 points"},
		{`{"line":[[-34.9,-8],[-34.9,-8,3]],` + four + `}`, "bad_parameter", "line", "point 1 is not a pair"},
		{`{"line":[[-34.9,-8],[-34.9,-91]],` + four + `}`, "bad_parameter", "line", "point 1 is not a pair"},
		{`{"line":[[-181,-8],[-34.9,-8]],` + four + `}`, "bad_parameter", "line", "point 0 is not a pair"},
		{`{"line":` + long + `,` + four + `}`, "bad_parameter", "line", "is 165 km long: the most is 150 km"},
		{`{"line":` + northwards + `}`, "bad_parameter", "categories", "missing"},
		{`{"line":` + northwards + `,"categories":[]}`, "bad_parameter", "categories", "missing"},
		{`{"line":` + northwards + `,"categories":"bank,bakery"}`, "bad_parameter", "categories", "must be a list"},
		{`{"line":` + northwards + `,"categories":null}`, "bad_parameter", "categories", "must be a list"},
		{`{"line":` + northwards + `,` + four + `,"radius":null}`, "bad_parameter", "radius", "whole number"},
		{`{"line":` + northwards + `,` + four + `,"after":null}`, "bad_parameter", "after", "not a value an answer gave"},
		{`{"line":` + northwards + `,"categories":["bank","cafe"]}`, "bad_parameter", "categories", `"cafe" is not one of the ids`},
		{`{"line":` + northwards + `,` + four + `,"radius":9}`, "bad_parameter", "radius", "from 10 to 500"},
		{`{"line":` + northwards + `,` + four + `,"radius":501}`, "bad_parameter", "radius", "from 10 to 500"},
		{`{"line":` + northwards + `,` + four + `,"radius":"50"}`, "bad_parameter", "radius", "whole number"},
		{`{"line":` + northwards + `,` + four + `,"radius":50.5}`, "bad_parameter", "radius", "whole number"},
		{`{"line":` + northwards + `,` + four + `,"limit":0}`, "bad_parameter", "limit", "from 1 to 100"},
		{`{"line":` + northwards + `,` + four + `,"after":20}`, "bad_parameter", "after", "not a value an answer gave"},
		{`{"line":` + northwards + `,` + four + `,"after":"020"}`, "bad_parameter", "after", "not a value an answer gave"},
		{`{"line":` + northwards + `,` + four + `,"raduis":50}`, "bad_parameter", "raduis", "not a parameter of this endpoint"},
		{`line=` + northwards, "bad_body", "", "JSON object"},
		{`[` + northwards + `]`, "bad_body", "", "JSON object"},
		{`null`, "bad_body", "", "JSON object"},
		{``, "bad_body", "", "JSON object"},
		{`{"line":` + northwards + `,` + four + `,"pad":"` + strings.Repeat("x", 1<<20) + `"}`, "bad_body", "", "larger than 1048576 bytes"},
	} {
		recorder := post(site, "/v1/places/along", test.body)
		answer := read[alongItem](t, recorder)
		if recorder.Code != http.StatusBadRequest || len(*answer.Data) != 0 || answer.Meta.Error == nil || answer.Meta.Error.Code != test.code ||
			answer.Meta.Error.Parameter != test.parameter || !strings.Contains(answer.Meta.Error.Message, test.says) {
			t.Errorf("%.80q: status %d, %s", test.body, recorder.Code, recorder.Body)
		}
	}
	// The parameters go in the body, not beside the address; and the line
	// is too long a thing to be asked for with GET.
	recorder = post(site, "/v1/places/along?radius=50", `{"line":`+northwards+`,`+four+`}`)
	if answer := read[alongItem](t, recorder); recorder.Code != http.StatusBadRequest || answer.Meta.Error == nil || answer.Meta.Error.Parameter != "radius" {
		t.Errorf("with a query string: status %d, %s", recorder.Code, recorder.Body)
	}
	if recorder := ask(site, "GET", "/v1/places/along"); recorder.Code != http.StatusNotFound {
		t.Errorf("GET: status %d", recorder.Code)
	}
}

func TestCorridors(t *testing.T) {
	site := town(t)
	type item struct{ Area *[][][2]float64 }
	// inside reports whether a position is inside the rings: inside the
	// first and in no hole.
	inside := func(area [][][2]float64, lon, lat float64) bool {
		in := false
		for _, ring := range area {
			for i := 0; i+1 < len(ring); i++ {
				a, b := ring[i], ring[i+1]
				if (a[1] > lat) != (b[1] > lat) && lon < a[0]+(lat-a[1])/(b[1]-a[1])*(b[0]-a[0]) {
					in = !in
				}
			}
		}
		return in
	}

	// The strip of the line of the pharmacies, 50 m to each side when no
	// radius is given: one ring that closes, with the pharmacies in it, 22 m
	// from the line, and the car parks, 2 km away, out of it.
	recorder := post(site, "/v1/corridors", `{"line":`+northwards+`}`)
	answer := read[item](t, recorder)
	if recorder.Code != http.StatusOK || len(*answer.Data) != 1 || (*answer.Data)[0].Area == nil || len(*(*answer.Data)[0].Area) != 1 {
		t.Fatalf("status %d, %.300s", recorder.Code, recorder.Body)
	}
	area := *(*answer.Data)[0].Area
	ring := area[0]
	if len(ring) < 8 || len(ring) > 80 || ring[0] != ring[len(ring)-1] {
		t.Errorf("the ring has %d points, from %v to %v", len(ring), ring[0], ring[len(ring)-1])
	}
	west, east, south, north := 180.0, -180.0, 90.0, -90.0
	for _, pair := range ring {
		west, east, south, north = min(west, pair[0]), max(east, pair[0]), min(south, pair[1]), max(north, pair[1])
	}
	// 50 m are 0.000454 degree of longitude here, and 0.00045 of latitude.
	if math.Abs(west-(-34.8998-0.000454)) > 0.00001 || math.Abs(east-(-34.8998+0.000454)) > 0.00001 ||
		math.Abs(south-(-8.00045-0.00045)) > 0.00001 || math.Abs(north-(-7.99415+0.00045)) > 0.00001 {
		t.Errorf("the ring goes from %f to %f and from %f to %f", west, east, south, north)
	}
	if !inside(area, -34.9, -8) || !inside(area, -34.9, -7.9946) || !inside(area, -34.89945, -7.997) || inside(area, -34.9003, -7.997) || inside(area, -34.8818, -8) {
		t.Error("what is inside the ring is not what is within 50 m of the line")
	}
	// A narrower strip leaves the pharmacies out, as /v1/places/along does.
	narrow := read[item](t, post(site, "/v1/corridors", `{"line":`+northwards+`,"radius":20}`))
	if inside(*(*narrow.Data)[0].Area, -34.9, -8) || !inside(*(*narrow.Data)[0].Area, -34.89975, -8) {
		t.Error("the strip of 20 m should end between the line and the pharmacies")
	}
	// A line around a block of 600 m: the outside, and the middle of the
	// block as a hole.
	block := read[item](t, post(site, "/v1/corridors", `{"line":[[-34.9,-8],[-34.8945,-8],[-34.8945,-7.9946],[-34.9,-7.9946],[-34.9,-8]],"radius":50}`))
	if around := *(*block.Data)[0].Area; len(around) != 2 || inside(around, -34.89725, -7.9973) || !inside(around, -34.8945, -7.9973) {
		t.Errorf("around a block: %d rings", len(*(*block.Data)[0].Area))
	}

	for _, test := range []struct{ body, code, parameter string }{
		{`{}`, "bad_parameter", "line"},
		{`{"line":` + northwards + `,"radius":5}`, "bad_parameter", "radius"},
		{`{"line":` + northwards + `,"categories":["bank"]}`, "bad_parameter", "categories"},
		{`{"line":` + northwards + `,"limit":5}`, "bad_parameter", "limit"},
		{`not json`, "bad_body", ""},
	} {
		recorder := post(site, "/v1/corridors", test.body)
		answer := read[item](t, recorder)
		if recorder.Code != http.StatusBadRequest || len(*answer.Data) != 0 || answer.Meta.Error == nil || answer.Meta.Error.Code != test.code || answer.Meta.Error.Parameter != test.parameter {
			t.Errorf("%q: status %d, %s", test.body, recorder.Code, recorder.Body)
		}
	}
}

func TestTransitLinePath(t *testing.T) {
	site := town(t)
	type item struct {
		Meters *int
		Line   *[][2]float64
	}

	// The line that takes Rua Um and then Rua Dois: one stretch, to the
	// letter, and the one that comes back, the same stretch the other way.
	recorder := ask(site, "GET", "/v1/transit/lines/path?id=r500")
	want := `{"meta":{},"data":[{"meters":994,"line":[[-34.9,-8],[-34.894,-8],[-34.894,-7.997]]}]}`
	if recorder.Code != http.StatusOK || recorder.Body.String() != want {
		t.Errorf("status %d\n got %s\nwant %s", recorder.Code, recorder.Body, want)
	}
	read[item](t, recorder)
	recorder = ask(site, "GET", "/v1/transit/lines/path?id=r501")
	want = `{"meta":{},"data":[{"meters":994,"line":[[-34.894,-7.997],[-34.894,-8],[-34.9,-8]]}]}`
	if recorder.Code != http.StatusOK || recorder.Body.String() != want {
		t.Errorf("coming back: status %d\n got %s\nwant %s", recorder.Code, recorder.Body, want)
	}
	// Rua Um alone is 660.6 m: a length is rounded, not cut.
	if short := *read[item](t, ask(site, "GET", "/v1/transit/lines/path?id=r502")).Data; len(short) != 1 || short[0].Meters == nil || *short[0].Meters != 661 {
		t.Errorf("the line that only takes Rua Um: %s", ask(site, "GET", "/v1/transit/lines/path?id=r502").Body)
	}
	if island := *read[item](t, ask(site, "GET", "/v1/transit/lines/path?id=r503")).Data; len(island) != 1 || len(*island[0].Line) != 2 || (*island[0].Line)[0] != [2]float64{-34.9, -8.027} {
		t.Errorf("the line of Rua Ilha: %+v", island)
	}

	// What is not the id of a line is refused; a line that does not exist
	// is not found, and says so in the form of every answer.
	for _, test := range []struct{ query, says string }{
		{"", "missing"},
		{"id=", "missing"},
		{"id=500", "r and a number"},
		{"id=r0", "r and a number"},
		{"id=r-5", "r and a number"},
		{"id=r0500", "r and a number"},
		{"id=rabc", "r and a number"},
		{"id=n300", "r and a number"},
		{"id=r500x", "r and a number"},
		{"id=r99999999999999999999", "r and a number"},
	} {
		recorder := ask(site, "GET", "/v1/transit/lines/path?"+test.query)
		answer := read[item](t, recorder)
		if recorder.Code != http.StatusBadRequest || len(*answer.Data) != 0 || answer.Meta.Error == nil || answer.Meta.Error.Code != "bad_parameter" ||
			answer.Meta.Error.Parameter != "id" || !strings.Contains(answer.Meta.Error.Message, test.says) {
			t.Errorf("%q: status %d, %s", test.query, recorder.Code, recorder.Body)
		}
	}
	recorder = ask(site, "GET", "/v1/transit/lines/path?id=r500&radius=50")
	if answer := read[item](t, recorder); recorder.Code != http.StatusBadRequest || answer.Meta.Error == nil || answer.Meta.Error.Parameter != "radius" {
		t.Errorf("with a parameter it does not have: status %d, %s", recorder.Code, recorder.Body)
	}
	for _, id := range []string{"r999", "r8"} { // no relation, and the number of a street
		recorder := ask(site, "GET", "/v1/transit/lines/path?id="+id)
		want := `{"meta":{"error":{"code":"not_found","message":"id: there is no bus line with this id","parameter":"id"}},"data":[]}`
		if recorder.Code != http.StatusNotFound || recorder.Body.String() != want {
			t.Errorf("%s: status %d, %s", id, recorder.Code, recorder.Body)
		}
	}
}

// The item of /v1/streets/search, with every key it has.
type streetItem struct {
	Street *struct {
		Name      *string
		Stretches *[]struct {
			Meters *int
			Line   *[][2]float64
		}
	}
	Typos *int
}

func TestStreetsSearch(t *testing.T) {
	site := town(t)
	// The streets to the north, with room to spare.
	const box = "south=-7.91&west=-34.91&north=-7.89&east=-34.88"
	search := func(query string) (*httptest.ResponseRecorder, answerOf[streetItem]) {
		t.Helper()
		recorder := ask(site, "GET", "/v1/streets/search?"+query)
		return recorder, read[streetItem](t, recorder)
	}
	// names writes what was found as "name/typos", in the order it came.
	names := func(items []streetItem) string {
		var all []string
		for _, item := range items {
			if item.Street == nil || item.Street.Name == nil || item.Street.Stretches == nil || item.Typos == nil {
				t.Fatalf("an item without one of its keys: %+v", item)
			}
			all = append(all, fmt.Sprintf("%s/%d", *item.Street.Name, *item.Typos))
		}
		return strings.Join(all, ", ")
	}

	// The answer, to the letter: a name typed with a letter missing finds
	// the street, whose two pieces, one of them drawn against the other,
	// come as one stretch from end to end.
	recorder, _ := search("name=rua+da+auroa&" + box)
	want := `{"meta":{},"data":[{"street":{"name":"Rua da Aurora","stretches":[{"meters":661,"line":[[-34.9,-7.9],[-34.897,-7.9],[-34.894,-7.9]]}]},"typos":1}]}`
	if recorder.Code != http.StatusOK || recorder.Body.String() != want {
		t.Errorf("status %d\n got %s\nwant %s", recorder.Code, recorder.Body, want)
	}

	for _, test := range []struct{ query, want string }{
		// One typing mistake a word is what is accepted when nothing is said.
		{"name=rua+da+auroa", "Rua da Aurora/1"},
		{"name=rua+da+auroa&typos=1", "Rua da Aurora/1"},
		{"name=rua+da+auroa&typos=0", ""},
		{"name=rua+da+auroa&typos=", "Rua da Aurora/1"},
		// Capitals, accents, punctuation, the order of the words and the
		// words left out do not count; the nearest names come first, and
		// those as near as each other in the order of the alphabet.
		{"name=aurora", "Rua Aurora/0, Rua da Aurora/0"},
		{"name=AUR%C3%93RA", "Rua Aurora/0, Rua da Aurora/0"},
		{"name=aurora,+rua!", "Rua Aurora/0, Rua da Aurora/0"},
		{"name=aurora&typos=0", "Rua Aurora/0, Rua da Aurora/0"},
		{"name=aurora&typos=2", "Rua Aurora/0, Rua da Aurora/0, Avenida Áurea/2"},
		{"name=aurea&typos=0", "Avenida Áurea/0"},
		{"name=%C3%A1urea+avenida", "Avenida Áurea/0"},
		{"name=avenda+aurea&typos=2", "Avenida Áurea/1"},
		{"name=ruo+aurira", "Rua Aurora/2, Rua da Aurora/2"}, // a mistake in each of two words
		// Any way with a highway tag and a name is a street; a building is not.
		{"name=sol&typos=0", "Beco do Sol/0"},
		{"name=sul", "Beco do Sol/1"},
		{"name=edificio", ""},
		// A short word has to be as it is, and a word typed has to be there.
		{"name=da&typos=2", "Rua da Aurora/0"},
		{"name=de&typos=2", ""},
		{"name=aurora+boreal&typos=2", ""},
		// The other streets of the town are not in this box.
		{"name=rua&typos=0", "Rua Aurora/0, Rua da Aurora/0"},
		{"name=um", ""},
	} {
		recorder, answer := search(test.query + "&" + box)
		if got := names(*answer.Data); recorder.Code != http.StatusOK || got != test.want || answer.Meta.Next != "" {
			t.Errorf("%q: status %d, found %q, want %q: %s", test.query, recorder.Code, got, test.want, recorder.Body)
		}
	}

	// The box decides what is searched: a street is found by the pieces of
	// it that pass through the box, and those are the ones that come.
	for _, test := range []struct{ box, want, line string }{
		{"south=-7.91&west=-34.8955&north=-7.89&east=-34.88", "Rua da Aurora/0", `"stretches":[{"meters":330,"line":[[-34.894,-7.9],[-34.897,-7.9]]}]`},
		{"south=-7.91&west=-34.91&north=-7.89&east=-34.8985", "Rua da Aurora/0", `"stretches":[{"meters":330,"line":[[-34.9,-7.9],[-34.897,-7.9]]}]`},
		// A box between two corners, with no point of the street in it.
		{"south=-7.9001&west=-34.8992&north=-7.8999&east=-34.8991", "Rua da Aurora/0", `"line":[[-34.9,-7.9],[-34.897,-7.9]]`},
		// One that only touches the end of the street, and one a hair off it.
		{"south=-7.91&west=-34.91&north=-7.89&east=-34.9", "Rua da Aurora/0", `"line":[[-34.9,-7.9],[-34.897,-7.9]]`},
		{"south=-7.91&west=-34.91&north=-7.89&east=-34.900001", "", `"data":[]`},
		{"south=-7.9&west=-34.9&north=-7.9&east=-34.9", "Rua da Aurora/0", `"meters":330`}, // a box that is a point
		{"south=-7.8996&west=-34.91&north=-7.89&east=-34.88", "", `"data":[]`},
		{"south=-8.01&west=-34.91&north=-7.99&east=-34.89", "", `"data":[]`}, // where Rua Um and Rua Dois are
	} {
		recorder, answer := search("name=rua+da+aurora&typos=0&" + test.box)
		if got := names(*answer.Data); recorder.Code != http.StatusOK || got != test.want || !strings.Contains(recorder.Body.String(), test.line) {
			t.Errorf("box %q: status %d, found %q, want %q with %s: %s", test.box, recorder.Code, got, test.want, test.line, recorder.Body)
		}
	}
	if recorder, answer := search("name=rua&typos=0&south=-8.01&west=-34.91&north=-7.99&east=-34.89"); names(*answer.Data) != "Rua Dois/0, Rua Um/0" {
		t.Errorf("the streets of the south: %s", recorder.Body)
	}
	// Across the antimeridian a box goes from its west side eastwards.
	if recorder, answer := search("name=rua&south=-1&north=-0.9&west=179.9&east=-179.9"); recorder.Code != http.StatusOK || len(*answer.Data) != 0 {
		t.Errorf("a box across the antimeridian: status %d, %s", recorder.Code, recorder.Body)
	}

	// In pages: three streets, one at a time.
	after := ""
	var pages []string
	for range 5 {
		recorder, answer := search("name=aurora&typos=2&limit=1&" + box + after)
		if recorder.Code != http.StatusOK || len(*answer.Data) > 1 {
			t.Fatalf("a page of one: status %d, %s", recorder.Code, recorder.Body)
		}
		pages = append(pages, names(*answer.Data)+"→"+answer.Meta.Next)
		if answer.Meta.Next == "" {
			break
		}
		after = "&after=" + answer.Meta.Next
	}
	if got := strings.Join(pages, " "); got != "Rua Aurora/0→1 Rua da Aurora/0→2 Avenida Áurea/2→" {
		t.Errorf("the pages: %s", got)
	}
	if recorder, answer := search("name=aurora&typos=2&after=3&" + box); recorder.Code != http.StatusOK || len(*answer.Data) != 0 || answer.Meta.Next != "" {
		t.Errorf("past the end: status %d, %s", recorder.Code, recorder.Body)
	}
	if _, answer := search("name=aurora&typos=2&limit=2&after=1&" + box); names(*answer.Data) != "Rua da Aurora/0, Avenida Áurea/2" || answer.Meta.Next != "" {
		t.Errorf("the last two: %+v", answer)
	}

	// What is refused, and for which parameter.
	long := strings.Repeat("á", 101)
	for _, test := range []struct{ query, parameter, says string }{
		{box, "name", "missing"},
		{"name=&" + box, "name", "missing"},
		{"name=---&" + box, "name", "a letter or a digit"},
		{"name=+&" + box, "name", "a letter or a digit"},
		{"name=" + long + "&" + box, "name", "at most 100 characters"},
		{"name=rua&typos=3&" + box, "typos", "from 0 to 2"},
		{"name=rua&typos=-1&" + box, "typos", "from 0 to 2"},
		{"name=rua&typos=one&" + box, "typos", "whole number"},
		{"name=rua&west=-34.91&north=-7.89&east=-34.88", "south", "missing"},
		{"name=rua&south=-7.91&north=-7.89&east=-34.88", "west", "missing"},
		{"name=rua&south=-7.91&west=-34.91&east=-34.88", "north", "missing"},
		{"name=rua&south=-7.91&west=-34.91&north=-7.89", "east", "missing"},
		{"name=rua&south=-91&west=-34.91&north=-7.89&east=-34.88", "south", "from -90 to 90"},
		{"name=rua&south=-7.91&west=-181&north=-7.89&east=-34.88", "west", "from -180 to 180"},
		{"name=rua&south=-7.91&west=-34.91&north=x&east=-34.88", "north", "from -90 to 90"},
		{"name=rua&south=-7.91&west=-34.91&north=-7.89&east=180.1", "east", "from -180 to 180"},
		{"name=rua&south=-7.89&west=-34.91&north=-7.91&east=-34.88", "north", "must not be less than south"},
		{"name=rua&south=-7.91&west=-34.91&north=-7.6099999&east=-34.88", "north", "at most 0.3 degree more than south"},
		{"name=rua&south=-7.91&west=-34.91&north=-7.89&east=-34.6099999", "east", "at most 0.3 degree east of west"},
		{"name=rua&south=-7.91&west=-34.88&north=-7.89&east=-34.91", "east", "at most 0.3 degree east of west"}, // the two sides changed over
		{"name=rua&south=-1&north=-0.9&west=179.9&east=-179.7", "east", "at most 0.3 degree east of west"},
		{"name=rua&limit=0&" + box, "limit", "from 1 to 100"},
		{"name=rua&after=x&" + box, "after", "next"},
		{"name=rua&radius=300&" + box, "radius", "not a parameter of this endpoint"},
		{"name=rua&lat=-7.9&lon=-34.9", "south", "missing"},
		{"typos=9&south=x", "name", "missing"}, // the first one asked about
	} {
		recorder, answer := search(test.query)
		if recorder.Code != http.StatusBadRequest || len(*answer.Data) != 0 || answer.Meta.Error == nil {
			t.Errorf("%q: status %d, %s", test.query, recorder.Code, recorder.Body)
			continue
		}
		failure := answer.Meta.Error
		if failure.Code != "bad_parameter" || failure.Parameter != test.parameter || !strings.HasPrefix(failure.Message, test.parameter+": ") || !strings.Contains(failure.Message, test.says) {
			t.Errorf("%q: %+v, want parameter %q saying %q", test.query, *failure, test.parameter, test.says)
		}
	}
	// What is accepted at the limits: the largest box, the longest name.
	for _, query := range []string{
		"name=rua&south=-7.91&west=-34.91&north=-7.61&east=-34.61",
		"name=rua&south=-0.15&west=179.85&north=0.15&east=-179.85",
		"name=rua&south=-90&west=-180&north=-89.7&east=-179.7",
		"name=rua&south=89.7&west=179.7&north=90&east=180",
		"name=" + long[:200] + "&typos=2&limit=100&after=1000000&" + box,
	} {
		if recorder, _ := search(query); recorder.Code != http.StatusOK {
			t.Errorf("%q: status %d, %s", query, recorder.Code, recorder.Body)
		}
	}
	if recorder := ask(site, "POST", "/v1/streets/search?name=rua&"+box); recorder.Code != http.StatusNotFound {
		t.Errorf("with POST: status %d, %s", recorder.Code, recorder.Body)
	}
}
