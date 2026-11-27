package api

import (
	"fmt"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"portfolio/internal/geo/features"
)

// query reads the parameters of a request. The first one that is wrong is
// remembered and the readers after it return zeros: a handler reads all it
// needs, one line per parameter, and looks at the problem once, in done.
type query struct {
	values url.Values
	read   map[string]bool // parameters the handler asked about
	wrong  *problem
}

// newQuery reads the query string of a request. One that cannot be read
// whole is refused: the parts that could be read would be answered as if
// the rest had not been sent.
func newQuery(r *http.Request) *query {
	values, err := url.ParseQuery(r.URL.RawQuery)
	q := &query{values: values, read: map[string]bool{}}
	if err != nil {
		q.wrong = &problem{http.StatusBadRequest, failure{Code: "bad_query", Message: "the query string cannot be read: " + err.Error()}}
	}
	return q
}

// refuse records what is wrong with a parameter, unless something already is.
func (q *query) refuse(name, format string, args ...any) {
	if q.wrong == nil {
		q.wrong = &problem{http.StatusBadRequest, failure{Code: "bad_parameter", Message: name + ": " + fmt.Sprintf(format, args...), Parameter: name}}
	}
}

// text returns the value of a parameter, and whether it was given at all. A
// parameter given with nothing after the equals sign was not given.
func (q *query) text(name string) (string, bool) {
	q.read[name] = true
	value := q.values.Get(name)
	return value, value != ""
}

// degrees reads a coordinate that has to be there, between two limits, and
// returns it in the unit of the stores: degrees times ten million.
func (q *query) degrees(name string, limit float64) int32 {
	text, given := q.text(name)
	if !given {
		q.refuse(name, "missing")
		return 0
	}
	value, err := strconv.ParseFloat(text, 64)
	if err != nil || math.IsNaN(value) || value < -limit || value > limit {
		q.refuse(name, "must be a number from %g to %g", -limit, limit)
		return 0
	}
	return int32(math.Round(value * 1e7))
}

// point reads the two parameters of a position.
func (q *query) point(latName, lonName string) (latE7, lonE7 int32) {
	return q.degrees(latName, 90), q.degrees(lonName, 180)
}

// whole reads a whole number between two limits; when the parameter was not
// given, it is the fallback.
func (q *query) whole(name string, fallback, low, high int) int {
	text, given := q.text(name)
	if !given {
		return fallback
	}
	value, err := strconv.Atoi(text)
	if err != nil || value < low || value > high {
		q.refuse(name, "must be a whole number from %d to %d", low, high)
		return fallback
	}
	return value
}

// oneOf reads a parameter that has to be one of a closed list of words;
// when it was not given, it is the first of them.
func (q *query) oneOf(name string, allowed ...string) string {
	text, given := q.text(name)
	if !given {
		return allowed[0]
	}
	for _, word := range allowed {
		if text == word {
			return word
		}
	}
	q.refuse(name, "must be one of: %s", strings.Join(allowed, ", "))
	return allowed[0]
}

// categories reads a list of category names separated by commas. At least
// one has to be there, and each has to be one that /v1/categories lists.
func (q *query) categories(name string) features.CategorySet {
	text, given := q.text(name)
	if !given {
		q.refuse(name, "missing: one or more of the ids /v1/categories lists, separated by commas")
		return 0
	}
	var set features.CategorySet
	for _, id := range strings.Split(text, ",") {
		category, known := features.CategoryByID(id)
		if !known {
			q.refuse(name, "%q is not one of the ids /v1/categories lists", id)
			return 0
		}
		set = set.With(category)
	}
	return set
}

// The most places a list can be asked to skip. No answer is that long: it
// only keeps a made-up value from becoming a huge number.
const maxAfter = 1_000_000

// after reads where a list goes on from: the value an earlier answer gave as
// "next". Today it is the number of places already given; a client does not
// rely on that.
func (q *query) after(name string) int {
	text, given := q.text(name)
	if !given {
		return 0
	}
	value, err := strconv.Atoi(text)
	if err != nil || value < 0 || value > maxAfter || strconv.Itoa(value) != text {
		q.refuse(name, "is not a value an answer gave as next")
		return 0
	}
	return value
}

// done returns what was wrong with the request, or nil. A parameter the
// handler did not ask about is wrong too: see the note of the package.
func (q *query) done() *problem {
	if q.wrong != nil {
		return q.wrong
	}
	var strangers []string
	for name := range q.values {
		if !q.read[name] {
			strangers = append(strangers, name)
		}
	}
	if len(strangers) == 0 {
		return nil
	}
	sort.Strings(strangers) // the same answer every time
	q.refuse(strangers[0], "is not a parameter of this endpoint")
	return q.wrong
}
