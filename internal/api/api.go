// Package api serves the endpoints under /v1: the questions about the map,
// one endpoint for each, all answering in one form.
//
// # The form of an answer
//
// Every answer, whatever the endpoint and whether or not it went well, is a
// JSON object with the same two keys:
//
//	{"meta": {"next": "20"}, "data": [ ... ]}
//	{"meta": {}, "data": []}
//	{"meta": {"error": {"code": "bad_parameter", "message": "...", "parameter": "radius"}}, "data": []}
//
// data is always a list, of one kind of thing per endpoint, empty when there
// is nothing to give and never null. meta is always an object; a key is in
// it only when it has something to say: error when the request failed, next
// when the list goes on. The status of the HTTP answer says whether it went
// well (200), the request was wrong (400), there is no such thing (404),
// the request was right and has no answer (422: no way between two points)
// or its visitor asked too much in a short time (429, with the seconds to
// wait in the header Retry-After). The code of an error is for programs and
// does not change; the message is for the person writing the program.
//
// A list that goes on is asked for again with the same parameters and
// after=<the value of next>. The value means nothing outside that.
//
// # The values
//
//	text         a string; empty when the map does not know it
//	identifier   a string, to be kept and sent back as it came: "n4123456789"
//	measure      a whole number, with the unit in the name of the key: "meters"
//	point        an object with "lat" and "lon", in degrees with six decimals
//	             (11 cm)
//	line         a list of pairs [lon, lat], the order GeoJSON uses, so that
//	             it can be handed to a map as it is; the one place where a
//	             position is not an object with names
//	area         a list of rings, each a line that ends where it starts:
//	             the outside first, then the holes, as in GeoJSON
//	instant      a string, in UTC: "2026-11-11T18:03:52Z"
//	one of a set a string out of a closed list: "category": "pharmacy"
//
// In the items of data every key is always there. A thing has one shape
// wherever it appears: a place is the same object in every endpoint, and
// what belongs to the question (how far it is) stands beside it, not in it.
// The same goes for a bus stop, under "stop", and a bus line, under
// "transitLine".
//
// # The form of a request
//
// A question is asked with GET, its parameters in the query string. A
// question about a line is asked with POST, because a line does not fit in
// an address: its parameters go in the body, as a JSON object, with the
// names and the rules they would have in a query string. A number is a
// number, a list is a list, and "after" is the text "next" came as. A body
// that is not a JSON object, or is larger than 1 MB, is refused with the
// code bad_body.
//
// # What may change
//
// New endpoints, new keys, new values in a closed list and new error codes
// may appear at any time: a program reading these answers has to let pass
// what it does not know. Within /v1 no key goes away or changes its name,
// type, unit or meaning.
//
// A parameter the endpoint does not have is an error, not something to let
// pass: a mistyped name would otherwise be answered with a default, as if
// nothing were wrong.
package api

import (
	"net/http"

	"portfolio/internal/geo/nearby"
	"portfolio/internal/geo/route"
	"portfolio/internal/limit"
	"portfolio/internal/metrics"
)

// service answers the endpoints from the index and the stores of one data
// folder.
type service struct {
	index    *nearby.Index
	router   route.Router
	requests *metrics.Requests // what each endpoint answered, counted as it answers
	spans    *metrics.Spans    // what the questions about the map were answered, in each quarter of an hour of the last day
	pages    *metrics.Pages    // how many times each page of the site was opened, counted by who serves the pages; may be nil
	dataDir  string            // the folder the stores and the index are in

	// How much one visitor may ask: about the map, and about the server
	// itself. Nil when there is no limit.
	mapLimit   *limit.Limit
	aboutLimit *limit.Limit
}

// Register adds the endpoints to the routes of a server: one line each.
// Every request is counted under its endpoint as it is answered, and
// /v1/metrics/requests tells the totals. The requests that are not about
// the server itself are also counted in the quarter of an hour they were
// answered in, for /v1/metrics/day. DataDir is the folder the stores and
// the index were opened from: /v1/metrics/storage tells how much room its
// files take.
//
// Budget is how much one visitor may ask about the map. A request beyond it
// is answered 429 before it reaches its endpoint, and is counted only by
// /v1/metrics/limits. The questions about the server have a budget of their
// own.
//
// Pages are the counters of the pages of the site, which are served, and
// counted, by whoever calls this: /v1/metrics/pages tells them. With none,
// that endpoint tells an empty list.
func Register(mux *http.ServeMux, index *nearby.Index, router route.Router, dataDir string, budget Budget, pages *metrics.Pages) {
	s := service{index: index, router: router, requests: metrics.NewRequests(), spans: metrics.NewSpans(), pages: pages, dataDir: dataDir}
	if s.mapLimit = limit.New(budget.AtOnce, budget.PerMinute); s.mapLimit != nil {
		s.aboutLimit = limit.New(aboutAtOnce, aboutPerMinute)
	}
	// endpoint adds a question about the map; about, one about the server.
	endpoint := func(pattern string, answer http.HandlerFunc) {
		mux.HandleFunc(pattern, limited(s.mapLimit, measured(s.requests.Endpoint(pattern), s.spans, answer)))
	}
	about := func(pattern string, answer http.HandlerFunc) {
		mux.HandleFunc(pattern, limited(s.aboutLimit, measured(s.requests.Endpoint(pattern), nil, answer)))
	}
	endpoint("GET /v1/categories", s.categories)
	endpoint("GET /v1/places/nearby", s.placesNearby)
	endpoint("POST /v1/places/along", s.placesAlong)
	endpoint("GET /v1/routes", s.routes)
	endpoint("POST /v1/corridors", s.corridors)
	endpoint("GET /v1/streets/search", s.streetsSearch)
	endpoint("GET /v1/roads/nearby", s.roadsNearby)
	endpoint("GET /v1/buildings/nearby", s.buildingsNearby)
	endpoint("GET /v1/transit/stops/nearby", s.stopsNearby)
	endpoint("GET /v1/transit/lines/nearby", s.linesNearby)
	endpoint("GET /v1/transit/lines/path", s.linePath)
	endpoint("GET /v1/transit/connections", s.connections)
	endpoint("GET /v1/dataset", s.dataset)
	about("GET /v1/metrics/requests", s.requestMetrics)
	about("GET /v1/metrics/day", s.day)
	about("GET /v1/metrics/pages", s.pagesOpened)
	about("GET /v1/metrics/storage", s.storage)
	about("GET /v1/metrics/volume", s.volume)
	about("GET /v1/metrics/process", s.process)
	about("GET /v1/metrics/limits", s.limits)
	endpoint("/v1/", unknown) // anything else under /v1, in the same form as the rest
}
