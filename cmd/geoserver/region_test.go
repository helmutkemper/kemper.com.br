package main

import (
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"portfolio/internal/geo/setup"
)

// TestPagesOpenInsideTheDefaultMap ties together the defaults that have to
// move together when the site changes region: every point the pages open at
// is inside the box the map is cut for when no other is given. A point
// outside it would open on a blank map.
func TestPagesOpenInsideTheDefaultMap(t *testing.T) {
	var box [4]float64 // west, south, east, north
	for i, part := range strings.Split(setup.DefaultBox, ",") {
		value, err := strconv.ParseFloat(part, 64)
		if err != nil {
			t.Fatalf("default box %q: %v", setup.DefaultBox, err)
		}
		box[i] = value
	}
	inside := func(where string, lat, lon float64) {
		t.Helper()
		if lon <= box[0] || lon >= box[2] || lat <= box[1] || lat >= box[3] {
			t.Errorf("%s: %v, %v is outside the default map, %s", where, lat, lon, setup.DefaultBox)
		}
	}
	number := func(text string) float64 {
		t.Helper()
		value, err := strconv.ParseFloat(text, 64)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}

	// The home page: the point its three questions are asked around.
	reference := regexp.MustCompile(`const reference = 'lat=(-?[\d.]+)&lon=(-?[\d.]+)';`).FindSubmatch(homePage)
	if reference == nil {
		t.Fatal("the home page does not say where it asks its questions")
	}
	inside("home page", number(string(reference[1])), number(string(reference[2])))

	// The panel: the values each endpoint starts with, and where the map
	// opens when an endpoint has no point.
	points := 0
	for _, pair := range regexp.MustCompile(`\b(?:from_|to_)?lat: '(-?[\d.]+)', (?:from_|to_)?lon: '(-?[\d.]+)'`).FindAllSubmatch(panelPage, -1) {
		inside("panel, start values", number(string(pair[1])), number(string(pair[2])))
		points++
	}
	// Five endpoints start with one point and three with two.
	if points != 11 {
		t.Errorf("the panel starts with %d points, and 11 were expected: has the way they are written changed?", points)
	}
	// The game: where the car is put when the address names no point.
	start := regexp.MustCompile(`const start = \{ lat: (-?[\d.]+), lon: (-?[\d.]+) \};`).FindSubmatch(gamePage)
	if start == nil {
		t.Fatal("the game does not say where it starts")
	}
	inside("game, start", number(string(start[1])), number(string(start[2])))
	opening := regexp.MustCompile(`const opening = positions\(current\)\[0\] \|\| \{ lat: (-?[\d.]+), lon: (-?[\d.]+) \};`).FindSubmatch(panelPage)
	if opening == nil {
		t.Fatal("the panel does not say where its map opens")
	}
	inside("panel, opening of the map", number(string(opening[1])), number(string(opening[2])))
}

// TestDeployAsksForTheDefaultMap is about the two files of the deploy on AWS
// that write the region of the map themselves: it is the same one.
func TestDeployAsksForTheDefaultMap(t *testing.T) {
	for file, written := range map[string]string{
		"../../deploy/aws/up.sh":      `bbox="${MAP_BBOX:-` + setup.DefaultBox + `}"`,
		"../../deploy/aws/stack.yaml": `Default: '` + setup.DefaultBox + `'`,
	} {
		content, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(content), written) {
			t.Errorf("%s does not have %s: its map would be of another region than the one the pages open at", file, written)
		}
	}
}
