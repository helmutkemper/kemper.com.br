package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"portfolio/internal/geo/pbf/pbftest"
	"portfolio/internal/geo/route"
)

// The item of /v1/roads/nearby, with every key it has.
type roadItem struct {
	Road *struct {
		ID, Name, Kind, Direction *string
		Line                      *[][2]float64
	}
	Meters  *int
	Nearest *struct{ Lat, Lon *float64 }
}

// crossroads is a place with a street of each kind that matters to who asks
// for roads, at positions that are easy to write:
//
//	w101  Rua A, both ways, along the latitude of 30 degrees south
//	w102  Avenida B, one way northwards, crossing Rua A at its middle point
//	w103  Rua C, one way against the order it is drawn in, from the north end of the avenue eastwards
//	w104  a roundabout, a kilometre and a half to the north-east
//	w105  a footway, from the west end of Rua A to the south end of the avenue
//	w106  a building, by the crossing
func crossroads(t *testing.T) http.Handler {
	t.Helper()
	nodes := []pbftest.Node{
		{ID: 1, LatE7: -300_000_000, LonE7: -512_000_000},
		{ID: 2, LatE7: -300_000_000, LonE7: -511_980_000},
		{ID: 3, LatE7: -300_000_000, LonE7: -511_960_000},
		{ID: 4, LatE7: -300_020_000, LonE7: -511_980_000},
		{ID: 5, LatE7: -299_980_000, LonE7: -511_980_000},
		{ID: 6, LatE7: -299_900_000, LonE7: -511_900_000},
		{ID: 7, LatE7: -299_900_000, LonE7: -511_897_000},
		{ID: 8, LatE7: -299_897_000, LonE7: -511_900_000},
		{ID: 9, LatE7: -299_999_000, LonE7: -511_981_000},
		{ID: 10, LatE7: -299_980_000, LonE7: -511_960_000},
		{ID: 11, LatE7: -299_999_000, LonE7: -511_982_000},
		{ID: 12, LatE7: -299_998_000, LonE7: -511_981_000},
	}
	ways := []pbftest.Way{
		{ID: 101, Refs: []int64{1, 2, 3}, Tags: [][2]string{{"highway", "residential"}, {"name", "Rua A"}}},
		{ID: 102, Refs: []int64{4, 2, 5}, Tags: [][2]string{{"highway", "primary"}, {"name", "Avenida B"}, {"oneway", "yes"}}},
		{ID: 103, Refs: []int64{5, 10}, Tags: [][2]string{{"highway", "secondary"}, {"name", "Rua C"}, {"oneway", "-1"}}},
		{ID: 104, Refs: []int64{6, 7, 8, 6}, Tags: [][2]string{{"highway", "tertiary"}, {"junction", "roundabout"}}},
		{ID: 105, Refs: []int64{1, 4}, Tags: [][2]string{{"highway", "footway"}, {"name", "Atalho"}}},
		{ID: 106, Refs: []int64{9, 11, 12, 9}, Tags: [][2]string{{"building", "yes"}, {"name", "Casa"}}},
	}
	site, _, _ := siteOf(t, nodes, ways, nil)
	return site
}

func TestRoadsNearby(t *testing.T) {
	site := crossroads(t)
	near := func(query string) (*httptest.ResponseRecorder, []roadItem) {
		t.Helper()
		recorder := ask(site, "GET", "/v1/roads/nearby?"+query)
		answer := read[roadItem](t, recorder)
		for _, item := range *answer.Data {
			if item.Road == nil || item.Road.ID == nil || item.Road.Name == nil || item.Road.Kind == nil || item.Road.Direction == nil || item.Road.Line == nil ||
				item.Meters == nil || item.Nearest == nil || item.Nearest.Lat == nil || item.Nearest.Lon == nil {
				t.Fatalf("%s: an item without one of its keys: %s", query, recorder.Body)
			}
			if !slices.Contains(route.Kinds(), *item.Road.Kind) || !slices.Contains([]string{"both", "forward", "backward"}, *item.Road.Direction) || len(*item.Road.Line) < 2 {
				t.Errorf("%s: a kind or a direction out of its list, or a line too short: %s", query, recorder.Body)
			}
		}
		return recorder, *answer.Data
	}
	// ids writes the roads that came as "id direction meters", in the order they came.
	ids := func(items []roadItem) string {
		var all []string
		for _, item := range items {
			all = append(all, fmt.Sprintf("%s %s %d", *item.Road.ID, *item.Road.Direction, *item.Meters))
		}
		return strings.Join(all, ", ")
	}

	// The answer, to the letter. From a point 11 m south of Rua A, half way
	// between its west end and the avenue: the street, whole, with its
	// nearest point between two of the points of its line; then the avenue
	// that crosses it, 96 m to the east, in the order it is drawn and
	// driven. The footway that ends at the same corners and the building by
	// the crossing are not roads.
	recorder, _ := near("lat=-30.0001&lon=-51.199&radius=150")
	want := `{"meta":{},"data":[` +
		`{"road":{"id":"w101","name":"Rua A","kind":"residential","direction":"both","line":[[-51.2,-30],[-51.198,-30],[-51.196,-30]]},"meters":11,"nearest":{"lat":-30,"lon":-51.199}},` +
		`{"road":{"id":"w102","name":"Avenida B","kind":"primary","direction":"forward","line":[[-51.198,-30.002],[-51.198,-30],[-51.198,-29.998]]},"meters":96,"nearest":{"lat":-30.0001,"lon":-51.198}}]}`
	if recorder.Code != http.StatusOK || recorder.Body.String() != want {
		t.Errorf("status %d\n got %s\nwant %s", recorder.Code, recorder.Body, want)
	}

	for _, test := range []struct{ query, want string }{
		// Without a radius, 300 m; the radius decides what is near.
		{"lat=-30.0001&lon=-51.199", "w101 both 11, w102 forward 96, w103 backward 253"},
		{"lat=-30.0001&lon=-51.199&radius=", "w101 both 11, w102 forward 96, w103 backward 253"},
		{"lat=-30.0001&lon=-51.199&radius=250", "w101 both 11, w102 forward 96"},
		{"lat=-30.0001&lon=-51.199&radius=95", "w101 both 11"},
		{"lat=-30.0001&lon=-51.199&radius=10", ""},
		// At the crossing two roads are as near as can be: by their ids.
		{"lat=-30&lon=-51.198&radius=1", "w101 both 0, w102 forward 0"},
		// A street drawn against the way it is driven is said so.
		{"lat=-29.998&lon=-51.197&radius=5", "w103 backward 0"},
		// The widest radius there is, and the roundabout comes too.
		{"lat=-30&lon=-51.198&radius=2000", "w101 both 0, w102 forward 0, w103 backward 222, w104 forward 1353"},
		// Where there is no street a car can use.
		{"lat=-31&lon=-52&radius=2000", ""},
	} {
		if _, items := near(test.query); ids(items) != test.want {
			t.Errorf("%s:\n got %s\nwant %s", test.query, ids(items), test.want)
		}
	}

	// A road that goes around ends at the point it starts from.
	_, items := near("lat=-29.99&lon=-51.19&radius=50")
	if len(items) != 1 || *items[0].Road.ID != "w104" || *items[0].Road.Name != "" {
		t.Fatalf("by the roundabout: %s", ids(items))
	}
	if line := *items[0].Road.Line; len(line) != 4 || line[0] != line[3] || line[0] != [2]float64{-51.19, -29.99} || line[1] != [2]float64{-51.1897, -29.99} {
		t.Errorf("the line of the roundabout: %v", line)
	}

	// A list that goes on: asked one road at a time, the same roads come in
	// the same order as when asked all at once, and then no more.
	const everything = "lat=-30&lon=-51.198&radius=2000"
	_, whole := near(everything)
	var pieces []roadItem
	after := ""
	for page := 0; page < 10; page++ {
		recorder := ask(site, "GET", "/v1/roads/nearby?"+everything+"&limit=1"+after)
		answer := read[roadItem](t, recorder)
		if len(*answer.Data) != 1 {
			t.Fatalf("page %d has %d roads: %s", page, len(*answer.Data), recorder.Body)
		}
		pieces = append(pieces, *answer.Data...)
		if answer.Meta.Next == "" {
			break
		}
		after = "&after=" + answer.Meta.Next
	}
	if len(whole) != 4 || ids(pieces) != ids(whole) {
		t.Errorf("one at a time: %s\n all at once: %s", ids(pieces), ids(whole))
	}
	if recorder, items := near(everything + "&limit=2"); len(items) != 2 || !strings.Contains(recorder.Body.String(), `"meta":{"next":"2"}`) {
		t.Errorf("two of four: %s", recorder.Body)
	}
	if recorder, items := near(everything + "&limit=2&after=2"); ids(items) != "w103 backward 222, w104 forward 1353" || !strings.Contains(recorder.Body.String(), `"meta":{}`) {
		t.Errorf("the other two: %s", recorder.Body)
	}
	if recorder, items := near(everything + "&after=4"); len(items) != 0 || recorder.Code != http.StatusOK || recorder.Body.String() != `{"meta":{},"data":[]}` {
		t.Errorf("after the last: %s", recorder.Body)
	}
	if _, items := near(everything + "&limit=1000"); len(items) != 4 {
		t.Errorf("with the largest limit: %d roads", len(items))
	}

	// What is wrong with a request is said, with the parameter it is about.
	for _, test := range []struct{ query, parameter, says string }{
		{"lon=-51.198", "lat", "missing"},
		{"lat=-30", "lon", "missing"},
		{"lat=abc&lon=-51.198", "lat", ""},
		{"lat=-91&lon=-51.198", "lat", ""},
		{"lat=-30&lon=-51.198&radius=0", "radius", "1 to 2000"},
		{"lat=-30&lon=-51.198&radius=2001", "radius", "1 to 2000"},
		{"lat=-30&lon=-51.198&radius=1.5", "radius", ""},
		{"lat=-30&lon=-51.198&limit=0", "limit", "1 to 1000"},
		{"lat=-30&lon=-51.198&limit=1001", "limit", "1 to 1000"},
		{"lat=-30&lon=-51.198&after=x", "after", "next"},
		{"lat=-30&lon=-51.198&after=-1", "after", "next"},
		{"lat=-30&lon=-51.198&categories=pharmacy", "categories", ""},
		{"lat=-30&lon=-51.198&kind=primary", "kind", ""},
	} {
		recorder := ask(site, "GET", "/v1/roads/nearby?"+test.query)
		answer := read[roadItem](t, recorder)
		if recorder.Code != http.StatusBadRequest || len(*answer.Data) != 0 || answer.Meta.Error == nil || answer.Meta.Error.Code != "bad_parameter" ||
			answer.Meta.Error.Parameter != test.parameter || !strings.Contains(answer.Meta.Error.Message, test.says) {
			t.Errorf("%s: status %d, %s", test.query, recorder.Code, recorder.Body)
		}
	}
	// It is a question asked with GET.
	if recorder := ask(site, "POST", "/v1/roads/nearby?"+everything); recorder.Code != http.StatusNotFound {
		t.Errorf("POST: status %d, %s", recorder.Code, recorder.Body)
	}

	// The town of the other tests: from the corner its two streets start
	// at, the one that passes there, and with more room the one that leaves
	// from its other end, 661 m away.
	town := town(t)
	recorder = ask(town, "GET", "/v1/roads/nearby?lat=-8&lon=-34.9")
	want = `{"meta":{},"data":[{"road":{"id":"w8","name":"Rua Um","kind":"residential","direction":"both","line":[[-34.9,-8],[-34.894,-8]]},"meters":0,"nearest":{"lat":-8,"lon":-34.9}}]}`
	if recorder.Code != http.StatusOK || recorder.Body.String() != want {
		t.Errorf("in the town: status %d\n got %s\nwant %s", recorder.Code, recorder.Body, want)
	}
	recorder = ask(town, "GET", "/v1/roads/nearby?lat=-8&lon=-34.9&radius=700")
	if answer := read[roadItem](t, recorder); ids(*answer.Data) != "w8 both 0, w9 both 661" {
		t.Errorf("in the town, with more room: %s", recorder.Body)
	}
}
