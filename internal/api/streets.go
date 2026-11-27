package api

import (
	"net/http"
	"strconv"
	"time"
	"unicode/utf8"

	"portfolio/internal/geo/fullscan"
	"portfolio/internal/geo/fuzzy"
	"portfolio/internal/geo/textfold"
)

// What a search for a street may ask for.
const (
	defaultTypos  = 1
	maxNameLength = 100       // characters of the name typed
	maxBoxSide    = 3_000_000 // 0.3 degree, some 33 km: the height and the width of the box searched, at most
)

// street is what the map has under one street name in the box that was
// searched.
type street struct {
	Name string `json:"name"` // as the map writes it

	// The street is drawn in pieces: the ones that pass through the box,
	// put end to end. One stretch for a street the map has whole and with
	// one lane; two for one with a lane for each direction; one more for
	// each gap, and for each other street of the same name.
	Stretches []stretch `json:"stretches"`
}

// foundStreet is a street and how far its name is from the one typed.
type foundStreet struct {
	Street street `json:"street"`
	Typos  int    `json:"typos"` // typing mistakes between the two names, the words of each added up
}

// streetsSearch answers GET /v1/streets/search: which streets in this box
// have a name like this one? The names nearest to what was typed first.
//
// The search is for people typing: capitals, accents and punctuation do not
// count, the words may come in any order and some may be left out, and each
// word may have up to "typos" typing mistakes (see package fuzzy for what a
// mistake is and for how many a short word may have).
//
// The box is what limits the work: the names read are those of the streets
// that pass through it, and a box is 0.3 degree a side at most. A page that
// shows a map sends the part of the map it shows.
func (s service) streetsSearch(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	params := newQuery(r)
	typed, given := params.text("name")
	switch {
	case !given:
		params.refuse("name", "missing: the name of a street, or some of its words")
	case utf8.RuneCountInString(typed) > maxNameLength:
		params.refuse("name", "must have at most %d characters", maxNameLength)
	case textfold.Fold(typed) == "":
		params.refuse("name", "must have a letter or a digit")
	}
	typos := params.whole("typos", defaultTypos, 0, fuzzy.MaxErrors)
	box := fullscan.Box{South: params.degrees("south", 90), West: params.degrees("west", 180), North: params.degrees("north", 90), East: params.degrees("east", 180)}
	wide := int64(box.East) - int64(box.West)
	if wide < 0 {
		wide += 3_600_000_000 // from west eastwards, across the antimeridian
	}
	switch {
	case box.North < box.South:
		params.refuse("north", "must not be less than south")
	case int64(box.North)-int64(box.South) > maxBoxSide:
		params.refuse("north", "must be at most %g degree more than south: that is how high the box of a search can be", float64(maxBoxSide)/1e7)
	case wide > maxBoxSide:
		params.refuse("east", "must be at most %g degree east of west: that is how wide the box of a search can be", float64(maxBoxSide)/1e7)
	}
	limit := params.whole("limit", defaultLimit, 1, maxLimit)
	skip := params.after("after")
	if wrong := params.done(); wrong != nil {
		fail(w, started, *wrong)
		return
	}

	query, _ := fuzzy.NewQuery(typed, typos)
	found, total, err := s.index.StreetsNamed(box, query, skip, limit)
	if err != nil {
		broken(w, started, r, err)
		return
	}
	items := make([]foundStreet, len(found))
	for i, one := range found {
		items[i] = foundStreet{Street: street{Name: one.Name, Stretches: make([]stretch, len(one.Lines))}, Typos: one.Errors}
		for j, line := range one.Lines {
			items[i].Street.Stretches[j] = stretchOf(line.Points, line.Meters)
		}
	}
	var info meta
	if given := skip + len(found); given < total {
		info.Next = strconv.Itoa(given)
	}
	send(w, started, http.StatusOK, info, items)
}
