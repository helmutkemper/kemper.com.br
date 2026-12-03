package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	"portfolio/internal/metrics"
)

// The item of /v1/metrics/day, with every key it has.
type spanItem struct {
	From, Until                                          *string
	Requests, ClientErrors, ServerErrors                 *uint64
	MedianMicroseconds, P95Microseconds, MaxMicroseconds *int64
	BytesSent, BytesReceived                             *uint64
}

// dayOf asks for the day, checks what has to be true of any answer and
// returns the items with their sum. The test may cross from one span to the
// next: what it counts is the sum.
func dayOf(t *testing.T, site http.Handler) (items []spanItem, sum struct{ requests, client, server, sent, received uint64 }) {
	t.Helper()
	recorder := ask(site, "GET", "/v1/metrics/day")
	answer := read[spanItem](t, recorder)
	if recorder.Code != http.StatusOK || answer.Meta.Next != "" || answer.Meta.Error != nil {
		t.Fatalf("status %d, %s", recorder.Code, recorder.Body)
	}
	items = *answer.Data
	if len(items) < 1 || len(items) > metrics.SpansKept {
		t.Fatalf("%d spans: %s", len(items), recorder.Body)
	}
	var before time.Time
	for i, item := range items {
		if item.From == nil || item.Until == nil || item.Requests == nil || item.ClientErrors == nil || item.ServerErrors == nil || item.MedianMicroseconds == nil ||
			item.P95Microseconds == nil || item.MaxMicroseconds == nil || item.BytesSent == nil || item.BytesReceived == nil {
			t.Fatalf("span %d lacks a key: %s", i, recorder.Body)
		}
		// A span is a quarter of an hour of the clock, and begins where the
		// one before it ends.
		from, err := time.Parse("2006-01-02T15:04:05Z", *item.From)
		until, wrong := time.Parse("2006-01-02T15:04:05Z", *item.Until)
		if err != nil || wrong != nil || from.Second() != 0 || from.Minute()%15 != 0 || until.Sub(from) != 15*time.Minute || (i > 0 && !from.Equal(before)) {
			t.Errorf("span %d goes from %q until %q, after one that ended at %s", i, *item.From, *item.Until, before)
		}
		before = until
		if *item.MedianMicroseconds > *item.P95Microseconds || *item.P95Microseconds > *item.MaxMicroseconds || *item.MedianMicroseconds < 0 ||
			*item.ClientErrors+*item.ServerErrors > *item.Requests || (*item.Requests == 0) != (*item.MaxMicroseconds == 0) {
			t.Errorf("span %d: numbers that cannot be: %s", i, recorder.Body)
		}
		sum.requests += *item.Requests
		sum.client += *item.ClientErrors
		sum.server += *item.ServerErrors
		sum.sent += *item.BytesSent
		sum.received += *item.BytesReceived
	}
	// The last span is the one going on: it ends after now, and within a
	// quarter of an hour.
	if now := time.Now().UTC(); !before.After(now) || before.Sub(now) > 15*time.Minute {
		t.Errorf("the last span ends at %s, and it is %s", before, now)
	}
	return items, sum
}

func TestDay(t *testing.T) {
	site := town(t)

	// A server that was just started: the span going on, with nothing.
	first, sum := dayOf(t, site)
	if len(first) > 2 || sum.requests != 0 || sum.sent != 0 {
		t.Fatalf("before any request: %d spans, %+v", len(first), sum)
	}

	// Questions about the map, well and badly asked, and one to nowhere.
	body := `{"line":` + northwards + `,"radius":100}`
	var sent uint64
	for _, request := range []struct {
		method, address, body string
		status                int
	}{
		{"GET", "/v1/categories", "", 200},
		{"GET", "/v1/categories?x=1", "", 400},
		{"GET", "/v1/places/nearby?lat=-8&lon=-34.9&categories=pharmacy", "", 200},
		{"POST", "/v1/corridors", body, 200},
		{"GET", "/v1/dataset", "", 200},
		{"GET", "/v1/no/such/thing", "", 404},
	} {
		var answer *httptest.ResponseRecorder
		if request.method == "POST" {
			answer = post(site, request.address, request.body)
		} else {
			answer = ask(site, request.method, request.address)
		}
		if answer.Code != request.status {
			t.Fatalf("%s %s: status %d, want %d: %s", request.method, request.address, answer.Code, request.status, answer.Body)
		}
		sent += uint64(answer.Body.Len())
	}
	// Questions about the server itself, which are not counted here: a page
	// that reads them without stopping is not what the day is about.
	for _, address := range []string{"/v1/metrics/requests", "/v1/metrics/storage", "/v1/metrics/volume", "/v1/metrics/process", "/v1/metrics/limits", "/v1/metrics/day", "/v1/metrics/requests?x=1"} {
		ask(site, "GET", address)
	}

	_, sum = dayOf(t, site)
	if sum.requests != 6 || sum.client != 2 || sum.server != 0 || sum.sent != sent || sum.received != uint64(len(body)) {
		t.Errorf("after six questions about the map: %+v, want 6 requests, 2 refused, %d bytes sent, %d received", sum, sent, len(body))
	}

	// The endpoint itself is counted under its name, as every other.
	counts, _ := totals(t, site)
	if asked := counts["GET /v1/metrics/day"]; *asked.Requests != 3 || *asked.ClientErrors != 0 {
		t.Errorf("/v1/metrics/day was asked 3 times and counts %d, %d refused", *asked.Requests, *asked.ClientErrors)
	}

	// The text itself: the keys, in their order.
	var raw struct {
		Data []json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(ask(site, "GET", "/v1/metrics/day").Body.Bytes(), &raw); err != nil || len(raw.Data) == 0 {
		t.Fatal(err)
	}
	var keys []string
	text := string(raw.Data[0])
	for _, key := range []string{"from", "until", "requests", "clientErrors", "serverErrors", "medianMicroseconds", "p95Microseconds", "maxMicroseconds", "bytesSent", "bytesReceived"} {
		keys = append(keys, key)
		if !strings.Contains(text, `"`+key+`":`) {
			t.Errorf("no key %q in %s", key, text)
		}
	}
	if !sort.SliceIsSorted(keys, func(i, j int) bool {
		return strings.Index(text, `"`+keys[i]+`":`) < strings.Index(text, `"`+keys[j]+`":`)
	}) || strings.Count(text, `":`) != len(keys) {
		t.Errorf("the keys of a span: %s", text)
	}

	// It takes no parameter.
	refused := ask(site, "GET", "/v1/metrics/day?hours=10")
	if failure := read[spanItem](t, refused).Meta.Error; refused.Code != http.StatusBadRequest || failure == nil || failure.Parameter != "hours" {
		t.Errorf("with a parameter: status %d, %s", refused.Code, refused.Body)
	}

	// The address the day had when it was an hour is no endpoint now: it is
	// answered as any address under /v1 that is none.
	if gone := ask(site, "GET", "/v1/metrics/minutes"); gone.Code != http.StatusNotFound {
		t.Errorf("/v1/metrics/minutes: status %d, want 404: %s", gone.Code, gone.Body)
	}
}

// TestMeasuredInTheDay sees one request land in the span it ended in, with
// what the endpoint counted of it.
func TestMeasuredInTheDay(t *testing.T) {
	endpoint := metrics.NewRequests().Endpoint("POST /x")
	spans := metrics.NewSpans()
	answer := func(w http.ResponseWriter, r *http.Request) {
		received(w, 7)
		w.WriteHeader(http.StatusTeapot)
		w.Write([]byte("short and stout"))
	}
	before := time.Now()
	measured(endpoint, spans, answer)(httptest.NewRecorder(), httptest.NewRequest("POST", "/x", strings.NewReader("a body!")))
	after := time.Now()

	var seen metrics.SpanCount
	for _, span := range spans.Last(after) {
		if span.Requests > 0 {
			if seen.Requests > 0 {
				t.Fatalf("one request counted in two spans: %+v and %+v", seen, span)
			}
			seen = span
		}
	}
	whole := endpoint.Count()
	if seen.Count != whole || whole.Requests != 1 || whole.ClientErrors != 1 || whole.BytesSent != 15 || whole.BytesReceived != 7 {
		t.Errorf("the span has %+v and the endpoint %+v", seen.Count, whole)
	}
	if seen.From.Before(before.Truncate(metrics.SpanLength)) || seen.From.After(after) {
		t.Errorf("counted in the span of %s; it was answered between %s and %s", seen.From, before, after)
	}

	// With no spans given, as for the questions about the server, it is
	// counted under its endpoint alone.
	measured(endpoint, nil, answer)(httptest.NewRecorder(), httptest.NewRequest("POST", "/x", strings.NewReader("a body!")))
	if endpoint.Count().Requests != 2 {
		t.Errorf("the endpoint counts %d requests, want 2", endpoint.Count().Requests)
	}
	var inDay uint64
	for _, span := range spans.Last(time.Now()) {
		inDay += span.Requests
	}
	if inDay != 1 {
		t.Errorf("the day counts %d requests, want the 1 that was given to it", inDay)
	}
}
