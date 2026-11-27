package main

import (
	"math"
	"strings"
	"testing"

	"portfolio/internal/geo/fullscan"
	"portfolio/internal/geo/tags"
	"portfolio/internal/geo/textfold"
)

func TestBuildQueries(t *testing.T) {
	nan := math.NaN()
	base := options{lat: nan, lon: nan, toLat: nan, toLon: nan, moneyRadius: 500, transitRadius: 200}

	// No point: totals only.
	if queries, _, err := buildQueries(base); err != nil || len(queries) != 0 {
		t.Fatalf("no point: %v, %v", queries, err)
	}

	one := base
	one.lat, one.lon = -8.0631, -34.8711
	queries, names, err := buildQueries(one)
	want := fullscan.Query{LatE7: -80_631_000, LonE7: -348_711_000, MoneyRadius: 500, TransitRadius: 200}
	if err != nil || len(queries) != 1 || queries[0] != want || names[0] != "A" {
		t.Fatalf("one point: %+v, %v, %v", queries, names, err)
	}

	two := one
	two.toLat, two.toLon = -8.119, -34.904
	queries, names, err = buildQueries(two)
	if err != nil || len(queries) != 2 || names[1] != "B" || queries[1].LatE7 != -81_190_000 || queries[1].LonE7 != -349_040_000 {
		t.Fatalf("two points: %+v, %v, %v", queries, names, err)
	}

	bad := []struct {
		name   string
		change func(*options)
		want   string
	}{
		{"latitude without longitude", func(o *options) { o.lon = nan }, "together"},
		{"second point without the first", func(o *options) { o.lat, o.lon = nan, nan; o.toLat, o.toLon = 1, 1 }, "first point"},
		{"half a second point", func(o *options) { o.toLat = 1 }, "together"},
		{"latitude out of range", func(o *options) { o.lat = -91 }, "not a place on Earth"},
		{"longitude out of range", func(o *options) { o.lon = 181 }, "not a place on Earth"},
		{"second point out of range", func(o *options) { o.toLat, o.toLon = 100, 0 }, "not a place on Earth"},
		{"negative radius", func(o *options) { o.moneyRadius = -1 }, "zero or more"},
	}
	for _, test := range bad {
		config := one
		test.change(&config)
		if _, _, err := buildQueries(config); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: error = %v, want one mentioning %q", test.name, err, test.want)
		}
	}
}

func TestFormatting(t *testing.T) {
	counts := map[int]string{0: "0", 7: "7", 999: "999", 1000: "1,000", 27377: "27,377", 180118: "180,118", 330000000: "330,000,000", -1234: "-1,234"}
	for number, want := range counts {
		if got := count(number); got != want {
			t.Errorf("count(%d) = %q, want %q", number, got, want)
		}
	}
	distances := map[float64]string{0: "0 m", 61.4: "61 m", 999.4: "999 m", 1000: "1.0 km", 15000: "15.0 km"}
	for distance, want := range distances {
		if got := meters(distance); got != want {
			t.Errorf("meters(%g) = %q, want %q", distance, got, want)
		}
	}
	if plural(1, "way") != "1 way" || plural(3, "stop") != "3 stops" {
		t.Error("plural")
	}
	if near(fullscan.Route{WaysNear: 2, NodesNear: 1}) != "2 ways, 1 stop near" || near(fullscan.Route{NodesNear: 2}) != "2 stops near" {
		t.Error("near")
	}
	if listLimit(50, 30) != 30 || listLimit(10, 30) != 10 || listLimit(50, 0) != 50 {
		t.Error("listLimit")
	}
}

func TestMatches(t *testing.T) {
	spot := fullscan.Spot{Tags: []tags.Tag{{Key: "amenity", Value: "atm"}, {Key: "operator", Value: "Banco do Brasil S.A."}, {Key: "network", Value: "Banco24Horas"}}}
	for filter, want := range map[string]bool{"Banco do Brasil": true, "banco24horas": true, "BRASIL": true, "Bradesco": false, "atm": false} {
		if got := matches(spot, textfold.Fold(filter)); got != want {
			t.Errorf("matches(%q) = %v, want %v", filter, got, want)
		}
	}
}
