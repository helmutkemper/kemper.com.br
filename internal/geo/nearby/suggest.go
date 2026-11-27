package nearby

import (
	"fmt"
	"slices"
	"sort"

	"portfolio/internal/geo/distance"
	"portfolio/internal/geo/fullscan"
)

// Search says where to look for good places to ask the questions from, and
// which questions.
type Search struct {
	LatE7, LonE7  int32   // centre of the area to look in
	Within        float64 // metres around the centre
	MoneyRadius   float64 // radius of the cash machine question asked at each place
	TransitRadius float64 // radius of the bus question asked at each place
	Count         int     // pairs wanted; zero means 10
}

// Candidate is a bus stop seen as a place to ask the questions from.
type Candidate struct {
	Stop  fullscan.Spot  // the stop; Meters is its distance from the centre of the search
	Place fullscan.Place // what a query made at the stop answers
	Lines []string       // the different bus lines among the routes of Place, in their order
	Cash  int            // cash machines, and banks that say they have one, in Place
}

// Pair is two candidates far apart with bus routes in common.
type Pair struct {
	A, B   int      // positions in the list of candidates
	Meters float64  // distance between the two
	Lines  []string // lines of the routes that pass by both
}

// lineOf names the line a route belongs to: its number, or the relation
// itself when the map gives it none.
func lineOf(route fullscan.Route) string {
	if route.Ref != "" {
		return route.Ref
	}
	return fmt.Sprintf("#%d", route.ID)
}

// Suggest looks at every bus stop of an area, asks the questions at each one
// and returns the stops where the answers are richest: the ones with the
// most bus lines passing by, spaced out so that the list is not ten stops of
// the same terminal. It also returns pairs of those stops that are far apart
// and share bus lines.
//
// The map is far from complete, and a point picked by eye often has nothing
// mapped around it. This is how to find where it does.
func (x *Index) Suggest(search Search) ([]Candidate, []Pair, error) {
	count := search.Count
	if count <= 0 {
		count = 10
	}
	area := distance.NewCircle(search.LatE7, search.LonE7, search.Within)
	stops, err := x.spotsWithin(&area, true)
	if err != nil {
		return nil, nil, err
	}

	var all []Candidate
	for _, stop := range stops {
		place, err := x.Around(fullscan.Query{LatE7: stop.LatE7, LonE7: stop.LonE7, MoneyRadius: search.MoneyRadius, TransitRadius: search.TransitRadius})
		if err != nil {
			return nil, nil, err
		}
		if len(place.Routes) == 0 {
			continue
		}
		candidate := Candidate{Stop: stop, Place: place}
		for _, route := range place.Routes {
			if line := lineOf(route); !slices.Contains(candidate.Lines, line) {
				candidate.Lines = append(candidate.Lines, line)
			}
		}
		for _, spot := range place.Money {
			if spot.Money.HasATM() {
				candidate.Cash++
			}
		}
		all = append(all, candidate)
	}
	// Most lines first; then most cash machines; then nearest to the centre.
	sort.Slice(all, func(a, b int) bool {
		switch {
		case len(all[a].Lines) != len(all[b].Lines):
			return len(all[a].Lines) > len(all[b].Lines)
		case all[a].Cash != all[b].Cash:
			return all[a].Cash > all[b].Cash
		case all[a].Stop.Meters != all[b].Stop.Meters:
			return all[a].Stop.Meters < all[b].Stop.Meters
		}
		return all[a].Stop.ID < all[b].Stop.ID
	})

	// Keep the best of each neighbourhood: a candidate close to a better one
	// would only repeat its answer.
	spacing := max(2*search.TransitRadius, 300)
	var kept []Candidate
	for _, candidate := range all {
		if len(kept) == max(6*count, 40) {
			break
		}
		apart := true
		for _, other := range kept {
			if distance.Meters(candidate.Stop.LatE7, candidate.Stop.LonE7, other.Stop.LatE7, other.Stop.LonE7) < spacing {
				apart = false
				break
			}
		}
		if apart {
			kept = append(kept, candidate)
		}
	}

	// Pairs far enough apart to be a bus trip, with the most lines in common.
	farApart := max(search.Within/5, 4*spacing)
	var pairs []Pair
	for a := range kept {
		for b := a + 1; b < len(kept); b++ {
			meters := distance.Meters(kept[a].Stop.LatE7, kept[a].Stop.LonE7, kept[b].Stop.LatE7, kept[b].Stop.LonE7)
			if meters < farApart {
				continue
			}
			// The lines of the routes that pass by both stops, which is what
			// the question "which routes between A and B?" will answer.
			var shared []string
			for _, route := range fullscan.Common(kept[a].Place.Routes, kept[b].Place.Routes) {
				if line := lineOf(route); !slices.Contains(shared, line) {
					shared = append(shared, line)
				}
			}
			if len(shared) > 0 {
				pairs = append(pairs, Pair{A: a, B: b, Meters: meters, Lines: shared})
			}
		}
	}
	sort.SliceStable(pairs, func(a, b int) bool {
		if len(pairs[a].Lines) != len(pairs[b].Lines) {
			return len(pairs[a].Lines) > len(pairs[b].Lines)
		}
		return pairs[a].Meters > pairs[b].Meters
	})
	// No stop in more than two pairs, so that the list shows different trips.
	used := map[int]int{}
	chosen := pairs[:0]
	for _, pair := range pairs {
		if len(chosen) == count {
			break
		}
		if used[pair.A] < 2 && used[pair.B] < 2 {
			used[pair.A]++
			used[pair.B]++
			chosen = append(chosen, pair)
		}
	}
	return kept, chosen, nil
}
