package api

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strconv"

	"portfolio/internal/geo/corridor"
	"portfolio/internal/geo/features"
	"portfolio/internal/geo/waystore"
)

// The most a request may carry in its body, and the most its line may be.
const (
	maxBody       = 1 << 20 // bytes
	maxLinePoints = 10_000
	maxLineKm     = 150
)

// body reads the parameters of a request that come in its body, as a JSON
// object: a request that carries a line, too long for a query string. The
// names and the rules are those of the query string, and so are the answers
// to what is wrong; where the query string has a list separated by commas,
// the body has a list.
type body struct {
	values map[string]json.RawMessage
	read   map[string]bool // parameters the handler asked about
	wrong  *problem
}

// newBody reads the body of a request. One that is not a JSON object, or is
// too large, is refused with the code bad_body; so is a query string beside
// it, as a parameter the endpoint does not have.
func newBody(w http.ResponseWriter, r *http.Request) *body {
	b := &body{read: map[string]bool{}}
	bad := func(format string, args ...any) *body {
		b.wrong = &problem{http.StatusBadRequest, failure{Code: "bad_body", Message: fmt.Sprintf(format, args...)}}
		return b
	}
	if b.wrong = newQuery(r).done(); b.wrong != nil {
		return b
	}
	// The limit is set on the answer of the connection itself, which then
	// closes the connection when the body goes over it.
	text, err := io.ReadAll(http.MaxBytesReader(serverAnswer(w), r.Body, maxBody))
	received(w, len(text)) // what was read, whole or not
	if err != nil {
		return bad("the body cannot be read, or is larger than %d bytes", maxBody)
	}
	if err := json.Unmarshal(text, &b.values); err != nil || b.values == nil {
		return bad("the body has to be a JSON object with the parameters of the request")
	}
	return b
}

// refuse records what is wrong with a parameter, unless something already is.
func (b *body) refuse(name, format string, args ...any) {
	if b.wrong == nil {
		b.wrong = &problem{http.StatusBadRequest, failure{Code: "bad_parameter", Message: name + ": " + fmt.Sprintf(format, args...), Parameter: name}}
	}
}

// value reads a parameter into what target points to, and tells whether it
// was given and of the right kind. null is of no kind.
func (b *body) value(name string, target any) (given, right bool) {
	b.read[name] = true
	text, given := b.values[name]
	if !given {
		return false, false
	}
	return true, string(text) != "null" && json.Unmarshal(text, target) == nil
}

// whole reads a whole number between two limits; when the parameter was not
// given, it is the fallback.
func (b *body) whole(name string, fallback, low, high int) int {
	var value int
	given, right := b.value(name, &value)
	if !given {
		return fallback
	}
	if !right || value < low || value > high {
		b.refuse(name, "must be a whole number from %d to %d", low, high)
		return fallback
	}
	return value
}

// categories reads a list of category names. At least one has to be there,
// and each has to be one that /v1/categories lists.
func (b *body) categories(name string) features.CategorySet {
	var ids []string
	given, right := b.value(name, &ids)
	if !given || (right && len(ids) == 0) {
		b.refuse(name, "missing: a list of one or more of the ids /v1/categories lists")
		return 0
	}
	if !right {
		b.refuse(name, "must be a list of ids /v1/categories lists")
		return 0
	}
	var set features.CategorySet
	for _, id := range ids {
		category, known := features.CategoryByID(id)
		if !known {
			b.refuse(name, "%q is not one of the ids /v1/categories lists", id)
			return 0
		}
		set = set.With(category)
	}
	return set
}

// after reads where a list goes on from: the value an earlier answer gave
// as "next", as the text it came as.
func (b *body) after(name string) int {
	var text string
	given, right := b.value(name, &text)
	if !given {
		return 0
	}
	value, err := strconv.Atoi(text)
	if !right || err != nil || value < 0 || value > maxAfter || strconv.Itoa(value) != text {
		b.refuse(name, "is not a value an answer gave as next")
		return 0
	}
	return value
}

// line reads a line: a list of points, each a pair of longitude and
// latitude in degrees, the form /v1/routes gives a line in.
func (b *body) line(name string) corridor.Line {
	var pairs [][]float64
	given, right := b.value(name, &pairs)
	if !given {
		b.refuse(name, "missing: a list of points, each a pair [lon, lat] in degrees")
		return corridor.Line{}
	}
	if !right || len(pairs) < 2 || len(pairs) > maxLinePoints {
		b.refuse(name, "must be a list of 2 to %d points, each a pair [lon, lat] in degrees", maxLinePoints)
		return corridor.Line{}
	}
	points := make([]waystore.Point, len(pairs))
	for i, pair := range pairs {
		if len(pair) != 2 || !(math.Abs(pair[0]) <= 180) || !(math.Abs(pair[1]) <= 90) {
			b.refuse(name, "point %d is not a pair [lon, lat] with lon from -180 to 180 and lat from -90 to 90", i)
			return corridor.Line{}
		}
		points[i] = waystore.Point{LatE7: int32(math.Round(pair[1] * 1e7)), LonE7: int32(math.Round(pair[0] * 1e7))}
	}
	line := corridor.New(points)
	if line.Meters() > maxLineKm*1000 {
		b.refuse(name, "is %.0f km long: the most is %d km", line.Meters()/1000, maxLineKm)
		return corridor.Line{}
	}
	return line
}

// done returns what was wrong with the request, or nil. A parameter the
// handler did not ask about is wrong too.
func (b *body) done() *problem {
	if b.wrong != nil {
		return b.wrong
	}
	var strangers []string
	for name := range b.values {
		if !b.read[name] {
			strangers = append(strangers, name)
		}
	}
	if len(strangers) == 0 {
		return nil
	}
	sort.Strings(strangers) // the same answer every time
	b.refuse(strangers[0], "is not a parameter of this endpoint")
	return b.wrong
}
