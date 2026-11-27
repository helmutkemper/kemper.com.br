package api

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"portfolio/internal/geo/pbf/pbftest"
)

// The item of /v1/buildings/nearby, with every key it has.
type buildingItem struct {
	Building *struct {
		ID, Name, Kind *string
		Levels, Height *float64
		At             *struct{ Lat, Lon *float64 }
		Area           *[][][2]float64
	}
	Meters *int
}

// block is a place with three buildings and two things that are not:
//
//	w21  a house with a name, 22 m by 11 m, around the point the tests ask from
//	w22  a tower of twelve floors and 36.5 m, three corners, 100 m to the north
//	w23  a part of the house, drawn inside it
//	w24  a shed whose outline was left open, 477 m to the east
//	w25  a street
//
// and, 2.2 km to the north, a row of 25 houses, w31 to w55, one every 19 m
// to the east: more than one answer brings when no limit is asked for.
func block(t *testing.T) http.Handler {
	t.Helper()
	at := func(id int64, north, east int32) pbftest.Node {
		return pbftest.Node{ID: id, LatE7: -300_000_000 + north, LonE7: -510_000_000 + east}
	}
	nodes := []pbftest.Node{
		at(1, 0, 0), at(2, 0, 2000), at(3, 1000, 2000), at(4, 1000, 0),
		at(5, 9000, 0), at(6, 9000, 1000), at(7, 10000, 500),
		at(8, 500, 500), at(9, 600, 600), at(10, 500, 700),
		at(11, 0, 50000), at(12, 0, 51000), at(13, 1000, 50500),
		at(14, -500, 0), at(15, -500, 60000),
	}
	for i := int32(0); i < 25; i++ {
		first := int64(100 + 3*i)
		nodes = append(nodes, at(first, 200_000, 2000*i), at(first+1, 200_000, 2000*i+200), at(first+2, 200_100, 2000*i+100))
	}
	ways := []pbftest.Way{
		{ID: 21, Refs: []int64{1, 2, 3, 4, 1}, Tags: [][2]string{{"building", "house"}, {"name", "Casa"}}},
		{ID: 22, Refs: []int64{5, 6, 7, 5}, Tags: [][2]string{{"building", "apartments"}, {"building:levels", "12"}, {"height", "36.5 m"}}},
		{ID: 23, Refs: []int64{8, 9, 10, 8}, Tags: [][2]string{{"building:part", "yes"}}},
		{ID: 24, Refs: []int64{11, 12, 13}, Tags: [][2]string{{"building", "yes"}}},
		{ID: 25, Refs: []int64{14, 15}, Tags: [][2]string{{"highway", "residential"}, {"name", "Rua da Casa"}}},
	}
	for i := int64(0); i < 25; i++ {
		first := 100 + 3*i
		ways = append(ways, pbftest.Way{ID: 31 + i, Refs: []int64{first, first + 1, first + 2, first}, Tags: [][2]string{{"building", "house"}}})
	}
	site, _, _ := siteOf(t, nodes, ways, nil)
	return site
}

func TestBuildingsNearby(t *testing.T) {
	site := block(t)
	const middle = "lat=-29.99995&lon=-50.9999" // the middle of the house
	near := func(query string) (string, []buildingItem) {
		t.Helper()
		recorder := ask(site, "GET", "/v1/buildings/nearby?"+query)
		answer := read[buildingItem](t, recorder)
		for _, item := range *answer.Data {
			if item.Building == nil || item.Building.ID == nil || item.Building.Name == nil || item.Building.Kind == nil || item.Building.Levels == nil || item.Building.Height == nil ||
				item.Building.At == nil || item.Building.At.Lat == nil || item.Building.At.Lon == nil || item.Building.Area == nil || item.Meters == nil {
				t.Fatalf("%s: an item without one of its keys: %s", query, recorder.Body)
			}
			area := *item.Building.Area
			if len(area) != 1 || len(area[0]) < 4 || area[0][0] != area[0][len(area[0])-1] {
				t.Errorf("%s: an area that is not one ring that ends where it starts: %s", query, recorder.Body)
			}
		}
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s: status %d, %s", query, recorder.Code, recorder.Body)
		}
		return recorder.Body.String(), *answer.Data
	}
	ids := func(items []buildingItem) string {
		var all []string
		for _, item := range items {
			all = append(all, fmt.Sprintf("%s %d", *item.Building.ID, *item.Meters))
		}
		return strings.Join(all, ", ")
	}

	// The answer, to the letter. The house, around the point asked: its
	// name, its kind, no height that the map says, its centre and its
	// outline, back at its first corner. Then the tower, by the centre of
	// the box around its three corners. The part of the house is no
	// building, and neither is the street.
	body, _ := near(middle + "&radius=150")
	want := `{"meta":{},"data":[` +
		`{"building":{"id":"w21","name":"Casa","kind":"house","levels":0,"height":0,"at":{"lat":-29.99995,"lon":-50.9999},` +
		`"area":[[[-51,-30],[-50.9998,-30],[-50.9998,-29.9999],[-51,-29.9999],[-51,-30]]]},"meters":0},` +
		`{"building":{"id":"w22","name":"","kind":"apartments","levels":12,"height":36.5,"at":{"lat":-29.99905,"lon":-50.99995},` +
		`"area":[[[-51,-29.9991],[-50.9999,-29.9991],[-50.99995,-29.999],[-51,-29.9991]]]},"meters":100}]}`
	if body != want {
		t.Errorf("\n got %s\nwant %s", body, want)
	}

	for _, test := range []struct{ query, want string }{
		// Without a radius, 300 m; the radius decides what is near, by the
		// centre of each building.
		{middle, "w21 0, w22 100"},
		{middle + "&radius=", "w21 0, w22 100"},
		{middle + "&radius=100", "w21 0"},
		{middle + "&radius=101", "w21 0, w22 100"},
		{middle + "&radius=476", "w21 0, w22 100"},
		// An outline that was left open is an outline all the same.
		{middle + "&radius=477", "w21 0, w22 100, w24 477"},
		{middle + "&radius=1000", "w21 0, w22 100, w24 477"},
		// A corner of the house is not its centre.
		{"lat=-30&lon=-51&radius=11", ""},
		{"lat=-30&lon=-51&radius=12", "w21 11"},
		// Where there is no building.
		{"lat=-31&lon=-52&radius=1000", ""},
	} {
		if _, items := near(test.query); ids(items) != test.want {
			t.Errorf("%s:\n got %s\nwant %s", test.query, ids(items), test.want)
		}
	}

	// A list that goes on.
	const everything = middle + "&radius=1000"
	if body, items := near(everything + "&limit=2"); ids(items) != "w21 0, w22 100" || !strings.HasPrefix(body, `{"meta":{"next":"2"},"data":[`) {
		t.Errorf("two of three: %s", body)
	}
	if body, items := near(everything + "&limit=2&after=2"); ids(items) != "w24 477" || !strings.HasPrefix(body, `{"meta":{},"data":[`) {
		t.Errorf("the third: %s", body)
	}
	if body, items := near(everything + "&limit=1&after=1"); ids(items) != "w22 100" || !strings.HasPrefix(body, `{"meta":{"next":"2"},"data":[`) {
		t.Errorf("the second alone: %s", body)
	}
	if body, _ := near(everything + "&after=3"); body != `{"meta":{},"data":[]}` {
		t.Errorf("after the last: %s", body)
	}
	if body, items := near(everything + "&limit=1000"); len(items) != 3 || !strings.HasPrefix(body, `{"meta":{},"data":[`) {
		t.Errorf("with the largest limit: %s", body)
	}

	// What is asked for when the request does not say: 300 m around the
	// point, and 20 buildings. From the first house of the row, the houses
	// are 19.26 m from one another: sixteen of them within 300 m, the last
	// at 289 m and the next at 308 m.
	const row = "lat=-29.979995&lon=-50.99999" // the middle of the first house of the row
	if body, items := near(row); len(items) != 16 || *items[0].Building.ID != "w31" || *items[0].Meters != 0 || *items[15].Building.ID != "w46" || *items[15].Meters != 289 ||
		!strings.HasPrefix(body, `{"meta":{},"data":[`) {
		t.Errorf("with no radius and no limit: %d buildings, %s", len(items), ids(items))
	}
	if body, items := near(row + "&radius=1000"); len(items) != 20 || *items[19].Building.ID != "w50" || !strings.HasPrefix(body, `{"meta":{"next":"20"},"data":[`) {
		t.Errorf("with no limit, of twenty-five: %d buildings, %s", len(items), ids(items))
	}
	if body, items := near(row + "&radius=1000&after=20"); len(items) != 5 || *items[0].Building.ID != "w51" || *items[4].Building.ID != "w55" || !strings.HasPrefix(body, `{"meta":{},"data":[`) {
		t.Errorf("the last five of twenty-five: %d buildings, %s", len(items), ids(items))
	}

	// What is wrong with a request is said, with the parameter it is about.
	for _, test := range []struct{ query, parameter, says string }{
		{"lon=-51", "lat", "missing"},
		{"lat=-30", "lon", "missing"},
		{"lat=abc&lon=-51", "lat", ""},
		{"lat=-30&lon=-51&radius=0", "radius", "1 to 1000"},
		{"lat=-30&lon=-51&radius=1001", "radius", "1 to 1000"},
		{"lat=-30&lon=-51&limit=0", "limit", "1 to 1000"},
		{"lat=-30&lon=-51&limit=1001", "limit", "1 to 1000"},
		{"lat=-30&lon=-51&after=x", "after", "next"},
		{"lat=-30&lon=-51&kind=house", "kind", ""},
		{"lat=-30&lon=-51&categories=school", "categories", ""},
	} {
		recorder := ask(site, "GET", "/v1/buildings/nearby?"+test.query)
		answer := read[buildingItem](t, recorder)
		if recorder.Code != http.StatusBadRequest || len(*answer.Data) != 0 || answer.Meta.Error == nil || answer.Meta.Error.Code != "bad_parameter" ||
			answer.Meta.Error.Parameter != test.parameter || !strings.Contains(answer.Meta.Error.Message, test.says) {
			t.Errorf("%s: status %d, %s", test.query, recorder.Code, recorder.Body)
		}
	}
	// It is a question asked with GET.
	if recorder := ask(site, "POST", "/v1/buildings/nearby?"+everything); recorder.Code != http.StatusNotFound {
		t.Errorf("POST: status %d, %s", recorder.Code, recorder.Body)
	}
}
