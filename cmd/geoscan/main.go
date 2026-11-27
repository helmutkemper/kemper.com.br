// Command geoscan answers questions about what is around a point by reading
// the stores built by geobuild from beginning to end. It is slow on purpose:
// it uses no index, so its answers are the reference that faster code is
// checked against, and its totals show how well a region is mapped.
//
// With -index the same questions are answered from the index built by
// geobuild, in milliseconds, and with -check both ways are used and their
// answers compared.
//
//	geoscan -data data/geo
//	    what the whole file holds: cash machines, bus stops, bus routes
//
//	geoscan -data data/geo -lat -30.0275 -lon -51.2281
//	    cash machines within 500 m, bus stops and bus routes within 200 m
//
//	geoscan -data data/geo -lat -30.0275 -lon -51.2281 -bank "banco do brasil"
//	    only the cash machines of one bank
//
//	geoscan -data data/geo -lat -30.0275 -lon -51.2281 -to-lat -30.0647 -to-lon -51.2335
//	    the same for both points, and the bus routes that pass by both
//
//	geoscan -data data/geo -lat -30.0275 -lon -51.2281 -index
//	    the same answer, from the index
//
//	geoscan -data data/geo -lat -30.0275 -lon -51.2281 -check
//	    scan, ask the index, and report any difference between the two
//
//	geoscan -data data/geo -lat -30.0275 -lon -51.2281 -suggest 15000
//	    the bus stops within 15 km where the answers are richest, and pairs of
//	    them with bus routes in common: where a demonstration works
//
// With -json the complete answer is written as JSON, for scripts and tests.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"os"
	"reflect"
	"sort"
	"strings"
	"time"

	"portfolio/internal/geo/features"
	"portfolio/internal/geo/fullscan"
	"portfolio/internal/geo/nearby"
	"portfolio/internal/geo/nodestore"
	"portfolio/internal/geo/relstore"
	"portfolio/internal/geo/textfold"
	"portfolio/internal/geo/waystore"
)

// options holds the command line.
type options struct {
	dataDir        string
	lat, lon       float64 // point A; NaN when not given
	toLat, toLon   float64 // point B; NaN when not given
	moneyRadius    float64
	transitRadius  float64
	bank           string
	maxListedLines int
	json           bool
	useIndex       bool
	check          bool
	suggest        float64
}

func main() {
	var config options
	flag.StringVar(&config.dataDir, "data", "", "directory holding the store files")
	flag.Float64Var(&config.lat, "lat", math.NaN(), "latitude of the point, in degrees")
	flag.Float64Var(&config.lon, "lon", math.NaN(), "longitude of the point, in degrees")
	flag.Float64Var(&config.toLat, "to-lat", math.NaN(), "latitude of a second point: lists the bus routes that pass by both")
	flag.Float64Var(&config.toLon, "to-lon", math.NaN(), "longitude of the second point")
	flag.Float64Var(&config.moneyRadius, "radius", 500, "metres within which cash machines and banks are listed")
	flag.Float64Var(&config.transitRadius, "bus-radius", 200, "metres within which bus stops and bus routes are listed")
	flag.StringVar(&config.bank, "bank", "", "list only the cash machines whose brand, operator, name or network contains this text")
	flag.IntVar(&config.maxListedLines, "list", 30, "longest list to print (0 = no limit)")
	flag.BoolVar(&config.json, "json", false, "write the complete answer as JSON; -bank and -list do not apply")
	flag.BoolVar(&config.useIndex, "index", false, "answer from the index built by geobuild instead of scanning; the totals of the file are not counted")
	flag.BoolVar(&config.check, "check", false, "scan, ask the index too, and fail if the two answers differ")
	flag.Float64Var(&config.suggest, "suggest", 0, "look this many metres around the point for the bus stops with the most bus lines, using the index")
	flag.Parse()

	if config.dataDir == "" {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(config); err != nil {
		fmt.Fprintln(os.Stderr, "geoscan:", err)
		os.Exit(1)
	}
}

func run(config options) error {
	queries, names, err := buildQueries(config)
	if err != nil {
		return err
	}

	var stores fullscan.Stores
	if stores.Nodes, err = nodestore.Open(config.dataDir); err != nil {
		return err
	}
	defer stores.Nodes.Close()
	if stores.Ways, err = waystore.Open(config.dataDir); err != nil {
		return err
	}
	defer stores.Ways.Close()
	if stores.Relations, err = relstore.Open(config.dataDir); err != nil {
		return err
	}
	defer stores.Relations.Close()

	if (config.useIndex || config.check) && len(queries) == 0 {
		return fmt.Errorf("-index and -check need a point: give -lat and -lon")
	}
	if config.suggest > 0 {
		if len(queries) != 1 {
			return fmt.Errorf("-suggest needs one point, the centre of the area: give -lat and -lon, without -to-lat and -to-lon")
		}
		return suggest(stores, queries[0], config)
	}
	if config.useIndex {
		return answerFromIndex(stores, queries, names, config)
	}

	result, err := fullscan.Run(stores, queries)
	if err != nil {
		return err
	}

	if config.json {
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		return encoder.Encode(result)
	}

	printTotals(stores.Nodes.Source(), result.Totals)
	for i, place := range result.Places {
		fmt.Println()
		printPlace(names[i], place, config, true)
	}
	if len(result.Places) == 2 {
		fmt.Println()
		printCommon(result.Places, config)
	}

	fmt.Printf("\nscan: all nodes %s, tagged nodes %s, ways %s, relations %s\n",
		round(result.NodesElapsed), round(result.TaggedNodesElapsed), round(result.WaysElapsed), round(result.RelationsElapsed))
	if config.check {
		return checkIndex(stores, result.Places, names, config)
	}
	return nil
}

// suggest prints where in an area the questions get the richest answers, as
// command lines ready to be run.
func suggest(stores fullscan.Stores, center fullscan.Query, config options) error {
	index, err := nearby.Open(config.dataDir, stores)
	if err != nil {
		return err
	}
	defer index.Close()
	started := time.Now()
	candidates, pairs, err := index.Suggest(nearby.Search{
		LatE7: center.LatE7, LonE7: center.LonE7, Within: config.suggest,
		MoneyRadius: config.moneyRadius, TransitRadius: config.transitRadius, Count: config.maxListedLines,
	})
	if err != nil {
		return err
	}
	elapsed := time.Since(started)

	where := func(candidate nearby.Candidate, latFlag, lonFlag string) string {
		return fmt.Sprintf("-%s %.7f -%s %.7f", latFlag, float64(candidate.Stop.LatE7)/1e7, lonFlag, float64(candidate.Stop.LonE7)/1e7)
	}
	lines := func(list []string) string {
		const shown = 12
		if len(list) > shown {
			return strings.Join(list[:shown], ", ") + fmt.Sprintf(" ... (%d more)", len(list)-shown)
		}
		return strings.Join(list, ", ")
	}

	fmt.Printf("bus stops within %s of %.7f, %.7f with the most bus lines within %s, at least %s from each other\n",
		meters(config.suggest), float64(center.LatE7)/1e7, float64(center.LonE7)/1e7, meters(config.transitRadius), meters(max(2*config.transitRadius, 300)))
	fmt.Printf("(cash: cash machines within %s)\n", meters(config.moneyRadius))
	fmt.Println("  lines routes cash  where                                  stop and lines")
	for i, candidate := range candidates {
		if config.maxListedLines > 0 && i == config.maxListedLines {
			break
		}
		fmt.Printf("  %5d %6d %4d  %s  %q: %s\n", len(candidate.Lines), len(candidate.Place.Routes), candidate.Cash,
			where(candidate, "lat", "lon"), features.Get(candidate.Stop.Tags, "name"), lines(candidate.Lines))
	}
	if len(candidates) == 0 {
		fmt.Println("  none: no bus stop in the area has a bus route mapped within the radius")
	}

	fmt.Println("\npairs of those stops far apart, with the most bus lines passing by both")
	fmt.Println("  lines   apart  where                                                                           lines")
	for _, pair := range pairs {
		fmt.Printf("  %5d %7s  %s %s  %s\n", len(pair.Lines), meters(pair.Meters),
			where(candidates[pair.A], "lat", "lon"), where(candidates[pair.B], "to-lat", "to-lon"), lines(pair.Lines))
	}
	if len(pairs) == 0 {
		fmt.Println("  none")
	}
	fmt.Printf("\nindex: %d stops with routes compared in %s\n", len(candidates), elapsed.Round(time.Millisecond))
	return nil
}

// askIndex answers every query from the index.
func askIndex(stores fullscan.Stores, queries []fullscan.Query, dataDir string) ([]fullscan.Place, time.Duration, error) {
	index, err := nearby.Open(dataDir, stores)
	if err != nil {
		return nil, 0, err
	}
	defer index.Close()
	started := time.Now()
	places := make([]fullscan.Place, len(queries))
	for i, query := range queries {
		if places[i], err = index.Around(query); err != nil {
			return nil, 0, err
		}
	}
	return places, time.Since(started), nil
}

// answerFromIndex prints the answers of the index in the form the scan
// prints its own.
func answerFromIndex(stores fullscan.Stores, queries []fullscan.Query, names []string, config options) error {
	places, elapsed, err := askIndex(stores, queries, config.dataDir)
	if err != nil {
		return err
	}
	if config.json {
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		return encoder.Encode(fullscan.Result{Places: places})
	}
	for i, place := range places {
		if i > 0 {
			fmt.Println()
		}
		printPlace(names[i], place, config, false)
	}
	if len(places) == 2 {
		fmt.Println()
		printCommon(places, config)
	}
	fmt.Printf("\nindex: answered in %s\n", elapsed.Round(time.Microsecond))
	return nil
}

// checkIndex asks the index the questions the scan has just answered and
// reports every difference between the two.
func checkIndex(stores fullscan.Stores, scanned []fullscan.Place, names []string, config options) error {
	queries := make([]fullscan.Query, len(scanned))
	for i, place := range scanned {
		queries[i] = place.Query
	}
	places, elapsed, err := askIndex(stores, queries, config.dataDir)
	if err != nil {
		return err
	}
	different := 0
	for i := range scanned {
		for _, list := range []struct {
			what        string
			index, scan any
			length      [2]int
		}{
			{"cash places", places[i].Money, scanned[i].Money, [2]int{len(places[i].Money), len(scanned[i].Money)}},
			{"bus stops", places[i].Stops, scanned[i].Stops, [2]int{len(places[i].Stops), len(scanned[i].Stops)}},
			{"bus routes", places[i].Routes, scanned[i].Routes, [2]int{len(places[i].Routes), len(scanned[i].Routes)}},
		} {
			same := list.length[0] == list.length[1] && (list.length[0] == 0 || reflect.DeepEqual(list.index, list.scan))
			if !same {
				different++
				fmt.Printf("check: point %s: the %s differ: the index has %d, the scan %d\n", names[i], list.what, list.length[0], list.length[1])
			}
		}
	}
	if different > 0 {
		return fmt.Errorf("the index and the scan gave different answers; -json with and without -index shows both in full")
	}
	fmt.Printf("check: the index gave the same cash places, bus stops and bus routes as the scan, in %s\n", elapsed.Round(time.Microsecond))
	return nil
}

// buildQueries turns the points of the command line into queries, with the
// names they are printed under.
func buildQueries(config options) ([]fullscan.Query, []string, error) {
	if math.IsNaN(config.moneyRadius) || math.IsNaN(config.transitRadius) || config.moneyRadius < 0 || config.transitRadius < 0 {
		return nil, nil, fmt.Errorf("-radius and -bus-radius must be zero or more metres")
	}
	var queries []fullscan.Query
	var names []string
	add := func(name, latFlag, lonFlag string, lat, lon float64) error {
		if math.IsNaN(lat) && math.IsNaN(lon) {
			return nil
		}
		if math.IsNaN(lat) || math.IsNaN(lon) {
			return fmt.Errorf("-%s and -%s must be given together", latFlag, lonFlag)
		}
		if lat < -90 || lat > 90 || lon < -180 || lon > 180 {
			return fmt.Errorf("-%s %g -%s %g is not a place on Earth: latitude goes from -90 to 90, longitude from -180 to 180", latFlag, lat, lonFlag, lon)
		}
		queries = append(queries, fullscan.Query{
			LatE7: int32(math.Round(lat * 1e7)), LonE7: int32(math.Round(lon * 1e7)),
			MoneyRadius: config.moneyRadius, TransitRadius: config.transitRadius,
		})
		names = append(names, name)
		return nil
	}
	if err := add("A", "lat", "lon", config.lat, config.lon); err != nil {
		return nil, nil, err
	}
	if err := add("B", "to-lat", "to-lon", config.toLat, config.toLon); err != nil {
		return nil, nil, err
	}
	if len(queries) == 1 && names[0] == "B" {
		return nil, nil, fmt.Errorf("-to-lat and -to-lon need a first point: give -lat and -lon too")
	}
	return queries, names, nil
}

func printTotals(source string, totals fullscan.Totals) {
	fmt.Printf("whole file (%q):\n", source)
	fmt.Printf("  %s nodes (%s with tags), %s ways, %s relations\n",
		count(totals.Nodes), count(totals.TaggedNodes), count(totals.Ways), count(totals.Relations))
	fmt.Printf("  cash:    %s cash machines, %s banks that say they have one, %s other banks\n",
		count(totals.ATMs), count(totals.BanksWithATM), count(totals.OtherBanks))
	fmt.Printf("  buses:   %s stops, %s stations, %s route relations, %s lines that group their routes\n",
		count(totals.BusStops), count(totals.BusStations), count(totals.BusRoutes), count(totals.BusRouteMasters))
	fmt.Printf("  streets: %s ways with a highway tag\n", count(totals.Streets))
}

// printCommon prints the bus routes that pass by both points, with the
// direction in which each one can be taken.
func printCommon(places []fullscan.Place, config options) {
	trips := fullscan.Between(places[0].Routes, places[1].Routes)
	forth, back := 0, 0
	for _, trip := range trips {
		if trip.Forth {
			forth++
		}
		if trip.Back {
			back++
		}
	}
	fmt.Printf("bus routes passing within %s of A and of B: %d (%d go from A to B, %d from B to A)\n",
		meters(config.transitRadius), len(trips), forth, back)
	limit := listLimit(len(trips), config.maxListedLines)
	for _, trip := range trips[:limit] {
		direction := "A <> B"
		switch {
		case !trip.Back:
			direction = "A -> B"
		case !trip.Forth:
			direction = "B -> A"
		}
		fmt.Printf("    %s  %s\n", direction, routeLine(trip.Route))
	}
	printOmitted(len(trips) - limit)
	if len(trips) > 0 {
		fmt.Println("  (the direction is the order in which the route lists its streets and stops; A <> B is a route that comes back, or one where the order does not tell)")
	}
}

// printPlace prints the answer for one point. Only a scan counts what is in
// range of the point, so only a scan can warn that nothing is.
func printPlace(name string, place fullscan.Place, config options, scanned bool) {
	query := place.Query
	fmt.Printf("point %s: %.7f, %.7f\n", name, float64(query.LatE7)/1e7, float64(query.LonE7)/1e7)
	if scanned && place.NodesInRange == 0 && place.WaysInRange == 0 && query.TransitRadius > 0 {
		fmt.Printf("  nothing in the file is within %s of this point: is it inside the area of the file, with latitude and longitude in the right order?\n",
			meters(query.TransitRadius))
	}

	// Cash machines, optionally of one bank only. Banks that do not say they
	// have a machine are counted apart: they are a hint that the answer may
	// be short of the truth.
	filter := textfold.Fold(config.bank)
	var machines []fullscan.Spot
	inRadius, otherBanks := 0, 0
	for _, spot := range place.Money {
		if !spot.Money.HasATM() {
			if filter == "" || matches(spot, filter) {
				otherBanks++
			}
			continue
		}
		inRadius++
		if filter == "" || matches(spot, filter) {
			machines = append(machines, spot)
		}
	}
	if filter == "" {
		fmt.Printf("  cash machines within %s: %d\n", meters(query.MoneyRadius), len(machines))
	} else {
		fmt.Printf("  cash machines within %s matching %q: %d (of %d)\n", meters(query.MoneyRadius), config.bank, len(machines), inRadius)
	}
	printGroups(machines)
	limit := listLimit(len(machines), config.maxListedLines)
	for _, spot := range machines[:limit] {
		fmt.Printf("    %7s  %-13s  %-28s  %s %d\n", meters(spot.Meters), spot.Money, orDash(spot.Label), spot.Object, spot.ID)
	}
	printOmitted(len(machines) - limit)
	if otherBanks > 0 {
		fmt.Printf("    and %d bank(s) in the radius that do not say whether they have a cash machine\n", otherBanks)
	}

	fmt.Printf("  bus stops within %s: %d\n", meters(query.TransitRadius), len(place.Stops))
	limit = listLimit(len(place.Stops), config.maxListedLines)
	for _, spot := range place.Stops[:limit] {
		fmt.Printf("    %7s  %-44s  %s %d\n", meters(spot.Meters), orDash(features.Get(spot.Tags, "name")), spot.Object, spot.ID)
	}
	printOmitted(len(place.Stops) - limit)

	refs := map[string]bool{}
	for _, route := range place.Routes {
		if route.Ref != "" {
			refs[route.Ref] = true
		}
	}
	fmt.Printf("  bus routes passing within %s: %d relations, %d different line numbers\n", meters(query.TransitRadius), len(place.Routes), len(refs))
	printRoutes(place.Routes, config.maxListedLines)
}

// matches reports whether any of the tags that identify who runs a place
// contains the folded filter.
func matches(spot fullscan.Spot, filter string) bool {
	for _, key := range features.LabelKeys {
		if value := features.Get(spot.Tags, key); value != "" && textfold.Contains(value, filter) {
			return true
		}
	}
	return false
}

// printGroups prints how many spots each label has, the largest group first.
// Labels are grouped by their folded form, so "Itaú" and "ITAU" count
// together, and shown the way the nearest spot writes them.
func printGroups(spots []fullscan.Spot) {
	type group struct {
		label string
		count int
	}
	var groups []*group
	byKey := map[string]*group{}
	for _, spot := range spots {
		key := textfold.Fold(spot.Label)
		found := byKey[key]
		if found == nil {
			found = &group{label: orDash(spot.Label)}
			byKey[key] = found
			groups = append(groups, found)
		}
		found.count++
	}
	if len(groups) < 2 {
		return // a single group says nothing the total did not
	}
	sort.SliceStable(groups, func(a, b int) bool { return groups[a].count > groups[b].count })
	parts := make([]string, len(groups))
	for i, found := range groups {
		parts[i] = fmt.Sprintf("%d %s", found.count, found.label)
	}
	fmt.Printf("    by bank: %s\n", strings.Join(parts, ", "))
}

func printRoutes(routes []fullscan.Route, maxListedLines int) {
	limit := listLimit(len(routes), maxListedLines)
	for _, route := range routes[:limit] {
		fmt.Printf("    %s\n", routeLine(route))
	}
	printOmitted(len(routes) - limit)
}

// routeLine describes a route in one line: number, name, who runs it.
func routeLine(route fullscan.Route) string {
	description := route.Name
	if description == "" && (route.From != "" || route.To != "") {
		description = orDash(route.From) + " -> " + orDash(route.To)
	}
	who := route.Network
	if who == "" {
		who = route.Operator
	}
	if who != "" {
		description += "  [" + who + "]"
	}
	return fmt.Sprintf("%-8s %-60s relation %d (%s)", orDash(route.Ref), strings.TrimSpace(description), route.ID, near(route))
}

// near says which members of a route put it in the list.
func near(route fullscan.Route) string {
	var parts []string
	if route.WaysNear > 0 {
		parts = append(parts, plural(route.WaysNear, "way"))
	}
	if route.NodesNear > 0 {
		parts = append(parts, plural(route.NodesNear, "stop"))
	}
	return strings.Join(parts, ", ") + " near"
}

func plural(number int, word string) string {
	if number == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", number, word)
}

func listLimit(length, maxListedLines int) int {
	if maxListedLines > 0 && length > maxListedLines {
		return maxListedLines
	}
	return length
}

func printOmitted(omitted int) {
	if omitted > 0 {
		fmt.Printf("    ... and %d more (-list 0 prints them all)\n", omitted)
	}
}

func orDash(text string) string {
	if text == "" {
		return "-"
	}
	return text
}

// meters formats a distance: "85 m", "1.2 km".
func meters(distance float64) string {
	if distance < 1000 {
		return fmt.Sprintf("%.0f m", distance)
	}
	return fmt.Sprintf("%.1f km", distance/1000)
}

// count formats a number with separators between thousands: 1,234,567.
func count(number int) string {
	digits := fmt.Sprint(number)
	var grouped []byte
	for i := 0; i < len(digits); i++ {
		if i > 0 && (len(digits)-i)%3 == 0 && digits[i-1] != '-' {
			grouped = append(grouped, ',')
		}
		grouped = append(grouped, digits[i])
	}
	return string(grouped)
}

func round(elapsed time.Duration) time.Duration {
	if elapsed < time.Second {
		return elapsed.Round(time.Millisecond)
	}
	return elapsed.Round(10 * time.Millisecond)
}
