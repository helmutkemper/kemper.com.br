package api

import (
	"fmt"
	"net/http"
	"strconv"
	"time"

	"portfolio/internal/limit"
)

// Budget is how much one visitor may ask about the map: so many requests at
// once, and so many given back every minute, evenly, up to that many again.
// With either at zero there is no limit, for these questions or any other.
type Budget struct {
	AtOnce    int
	PerMinute int
}

// The questions about the server itself have a budget of their own, and a
// larger one. They are cheap, and the page that shows them asks by itself
// every few seconds for as long as it is open: taken out of the budget of
// the map, an open page would be using up what its visitor has to ask the
// map with.
const (
	aboutAtOnce    = 40
	aboutPerMinute = 600
)

// limited returns a handler that passes a request on to next while its
// visitor has something left of a budget, and otherwise answers that it
// asked too much, in the form every answer has, saying in Retry-After after
// how many seconds one request will pass. A request that is turned away
// does not reach its endpoint and is counted nowhere but in the limit. With
// no limit the handler is next.
func limited(budget *limit.Limit, next http.HandlerFunc) http.HandlerFunc {
	if budget == nil {
		return next
	}
	return func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		wait := budget.Allow(limit.Visitor(r.RemoteAddr), started)
		if wait == 0 {
			next(w, r)
			return
		}
		seconds := limit.Seconds(wait)
		w.Header().Set("Retry-After", strconv.Itoa(seconds))
		fail(w, started, problem{http.StatusTooManyRequests, failure{Code: "too_many_requests", Message: fmt.Sprintf(
			"too many requests from this address in a short time: %d may be made at once and %d more every minute; ask again in %d s",
			budget.AtOnce(), budget.PerMinute(), seconds)}})
	}
}

// limitOf says how much one visitor may ask.
type limitOf struct {
	Questions string `json:"questions"` // one of a set: "map", the questions about the map; "server", those about the server itself, under /v1/metrics
	AtOnce    int    `json:"atOnce"`    // requests a visitor may make at once, having asked nothing for a while: a count
	PerMinute int    `json:"perMinute"` // requests given back to a visitor every minute, evenly, up to atOnce: a count
}

// limitedUse is a limit and what it turned away since the server started.
// Only a total: nothing here says who was turned away, or how many visitors
// there were.
type limitedUse struct {
	Limit   limitOf `json:"limit"`
	Since   string  `json:"since"`   // when the counting started: an instant in UTC
	Refused uint64  `json:"refused"` // requests answered 429 since then: they reached no endpoint and are in no other count
}

// limits answers GET /v1/metrics/limits: how much may one visitor ask, and
// how many requests were turned away for asking more? One item for each
// limit, the questions about the map first; none when the server was
// started with no limit.
func (s service) limits(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	params := newQuery(r)
	if wrong := params.done(); wrong != nil {
		fail(w, started, *wrong)
		return
	}
	var items []limitedUse
	for _, one := range []struct {
		questions string
		budget    *limit.Limit
	}{{"map", s.mapLimit}, {"server", s.aboutLimit}} {
		if one.budget == nil {
			continue
		}
		items = append(items, limitedUse{
			Limit: limitOf{Questions: one.questions, AtOnce: one.budget.AtOnce(), PerMinute: one.budget.PerMinute()},
			Since: one.budget.Since().UTC().Format(time.RFC3339), Refused: one.budget.Refused(),
		})
	}
	send(w, started, http.StatusOK, meta{}, items)
}
