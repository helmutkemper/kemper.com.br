package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"portfolio/internal/metrics"
)

// The item of /v1/metrics/requests, with every key it has. The numbers are
// pointers so that a key that is missing is not taken for a zero.
type answeredItem struct {
	Endpoint *struct {
		Method, Path *string
	}
	Since                                                *string
	Requests, ClientErrors, ServerErrors                 *uint64
	MedianMicroseconds, P95Microseconds, MaxMicroseconds *int64
	BytesSent, BytesReceived                             *uint64
}

// whole says whether an item has every one of its keys.
func (item answeredItem) whole() bool {
	return item.Endpoint != nil && item.Endpoint.Method != nil && item.Endpoint.Path != nil && item.Since != nil &&
		item.Requests != nil && item.ClientErrors != nil && item.ServerErrors != nil &&
		item.MedianMicroseconds != nil && item.P95Microseconds != nil && item.MaxMicroseconds != nil &&
		item.BytesSent != nil && item.BytesReceived != nil
}

// The endpoints, in the order they are counted and listed.
var counted = []string{
	"GET /v1/categories", "GET /v1/places/nearby", "POST /v1/places/along", "GET /v1/routes", "POST /v1/corridors",
	"GET /v1/streets/search", "GET /v1/roads/nearby", "GET /v1/buildings/nearby", "GET /v1/transit/stops/nearby", "GET /v1/transit/lines/nearby", "GET /v1/transit/lines/path",
	"GET /v1/transit/connections", "GET /v1/dataset", "GET /v1/metrics/requests", "GET /v1/metrics/day", "GET /v1/metrics/pages", "GET /v1/metrics/storage",
	"GET /v1/metrics/volume", "GET /v1/metrics/process", "GET /v1/metrics/limits", " /v1/",
}

// totals asks for the totals and returns them by the name of the endpoint,
// with the answer they came in.
func totals(t *testing.T, site http.Handler) (map[string]answeredItem, *httptest.ResponseRecorder) {
	t.Helper()
	recorder := ask(site, "GET", "/v1/metrics/requests")
	answer := read[answeredItem](t, recorder)
	if recorder.Code != http.StatusOK || len(*answer.Data) != len(counted) || answer.Meta.Next != "" || answer.Meta.Error != nil {
		t.Fatalf("status %d, %s", recorder.Code, recorder.Body)
	}
	byName := map[string]answeredItem{}
	for i, item := range *answer.Data {
		if !item.whole() {
			t.Fatalf("item %d lacks a key: %s", i, recorder.Body)
		}
		name := *item.Endpoint.Method + " " + *item.Endpoint.Path
		if name != counted[i] {
			t.Errorf("item %d is of %q, want %q", i, name, counted[i])
		}
		if *item.MedianMicroseconds > *item.P95Microseconds || *item.P95Microseconds > *item.MaxMicroseconds || *item.MedianMicroseconds < 0 ||
			*item.ClientErrors+*item.ServerErrors > *item.Requests {
			t.Errorf("%s: numbers that cannot be: %s", name, recorder.Body)
		}
		if (*item.Requests == 0) != (*item.MaxMicroseconds == 0) {
			t.Errorf("%s: %d requests and the longest took %d µs", name, *item.Requests, *item.MaxMicroseconds)
		}
		byName[name] = item
	}
	return byName, recorder
}

func TestRequestMetrics(t *testing.T) {
	before := time.Now().UTC().Truncate(time.Second)
	site := town(t)

	// Before anything was asked: every endpoint is listed, with zeros. The
	// request that asks is counted when it has been answered, so it is not
	// in its own answer.
	first, firstAnswer := totals(t, site)
	for name, item := range first {
		if *item.Requests != 0 || *item.ClientErrors != 0 || *item.ServerErrors != 0 || *item.MedianMicroseconds != 0 || *item.P95Microseconds != 0 ||
			*item.MaxMicroseconds != 0 || *item.BytesSent != 0 || *item.BytesReceived != 0 {
			t.Errorf("%s, before any request: %s", name, firstAnswer.Body)
		}
		since, err := time.Parse(time.RFC3339, *item.Since)
		if err != nil || !regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ$`).MatchString(*item.Since) || since.Before(before) || since.After(time.Now()) ||
			*item.Since != *first[counted[0]].Since {
			t.Errorf("%s: counted since %q", name, *item.Since)
		}
	}
	if !strings.HasPrefix(firstAnswer.Body.String(), `{"meta":{},"data":[{"endpoint":{"method":"GET","path":"/v1/categories"},"since":"`) ||
		!strings.Contains(firstAnswer.Body.String(), `"requests":0,"clientErrors":0,"serverErrors":0,"medianMicroseconds":0,"p95Microseconds":0,"maxMicroseconds":0,"bytesSent":0,"bytesReceived":0}`) ||
		!strings.Contains(firstAnswer.Body.String(), `{"endpoint":{"method":"","path":"/v1/"},"since":"`) {
		t.Errorf("the form of the answer: %s", firstAnswer.Body)
	}

	// Requests of every kind, with the sizes of what went each way.
	sent := map[string]uint64{}
	received := map[string]uint64{}
	for _, request := range []struct {
		name, method, address, body string
		status                      int
	}{
		{"GET /v1/categories", "GET", "/v1/categories", "", 200},
		{"GET /v1/categories", "GET", "/v1/categories", "", 200},
		{"GET /v1/categories", "GET", "/v1/categories?q=farm", "", 400},
		{"GET /v1/categories", "HEAD", "/v1/categories", "", 200},
		{"GET /v1/places/nearby", "GET", "/v1/places/nearby?lat=-8&lon=-34.9&categories=pharmacy", "", 200},
		{"GET /v1/routes", "GET", "/v1/routes?from_lat=-8.0&from_lon=-34.9&to_lat=-8.2&to_lon=-34.9", "", 422},
		{"POST /v1/corridors", "POST", "/v1/corridors", `{"line":` + northwards + `,"radius":100}`, 200},
		{"POST /v1/corridors", "POST", "/v1/corridors", `not json at all`, 400},
		{"POST /v1/corridors", "POST", "/v1/corridors", ``, 400},
		{" /v1/", "GET", "/v1/nothing", "", 404},
		{" /v1/", "DELETE", "/v1/categories", "", 404},
		{" /v1/", "POST", "/v1/metrics/requests", "ignored", 404},
	} {
		recorder := httptest.NewRecorder()
		site.ServeHTTP(recorder, httptest.NewRequest(request.method, request.address, strings.NewReader(request.body)))
		if recorder.Code != request.status {
			t.Fatalf("%s %s: status %d, %s", request.method, request.address, recorder.Code, recorder.Body)
		}
		if request.method != "HEAD" {
			sent[request.name] += uint64(recorder.Body.Len())
		}
		if request.name == "POST /v1/corridors" {
			received[request.name] += uint64(len(request.body)) // a body nobody reads is not counted: only this endpoint reads it
		}
	}
	sent["GET /v1/metrics/requests"] = uint64(firstAnswer.Body.Len())

	second, secondAnswer := totals(t, site)
	want := map[string][3]uint64{ // requests, of the client's fault, of the server's
		"GET /v1/categories": {4, 1, 0}, "GET /v1/places/nearby": {1, 0, 0}, "GET /v1/routes": {1, 1, 0}, "POST /v1/corridors": {3, 2, 0},
		" /v1/": {3, 3, 0}, "GET /v1/metrics/requests": {1, 0, 0},
	}
	for name, item := range second {
		if got := [3]uint64{*item.Requests, *item.ClientErrors, *item.ServerErrors}; got != want[name] {
			t.Errorf("%s: %v requests and errors, want %v", name, got, want[name])
		}
		if *item.BytesSent != sent[name] || *item.BytesReceived != received[name] {
			t.Errorf("%s: %d bytes sent and %d received, want %d and %d", name, *item.BytesSent, *item.BytesReceived, sent[name], received[name])
		}
		if *item.Since != *first[name].Since {
			t.Errorf("%s: counted since %q, and it was %q", name, *item.Since, *first[name].Since)
		}
	}
	if t.Failed() {
		t.Log(secondAnswer.Body)
	}

	// It has no parameters, and says so; that request is counted too, as
	// one that was wrong.
	refused := ask(site, "GET", "/v1/metrics/requests?endpoint=routes")
	if failure := read[answeredItem](t, refused).Meta.Error; refused.Code != http.StatusBadRequest || failure == nil || failure.Parameter != "endpoint" {
		t.Errorf("with a parameter: status %d, %s", refused.Code, refused.Body)
	}
	third, _ := totals(t, site)
	if own := third["GET /v1/metrics/requests"]; *own.Requests != 3 || *own.ClientErrors != 1 {
		t.Errorf("its own count: %d requests, %d wrong", *own.Requests, *own.ClientErrors)
	}
}

// What an endpoint answers is the same with and without the counting
// around it: the status, the body and the headers.
func TestMeasuredChangesNoAnswer(t *testing.T) {
	site, router := townAndRouter(t)
	bare := service{index: router.Index, router: router, requests: metrics.NewRequests(), spans: metrics.NewSpans()}
	for _, request := range []struct {
		method, address, body string
		direct                http.HandlerFunc
	}{
		{"GET", "/v1/categories", "", bare.categories},
		{"GET", "/v1/categories?x=1", "", bare.categories},
		{"HEAD", "/v1/categories", "", bare.categories},
		{"GET", "/v1/places/nearby?lat=-8&lon=-34.9&categories=pharmacy,bakery&radius=800&limit=3", "", bare.placesNearby},
		{"GET", "/v1/places/nearby?lat=-8", "", bare.placesNearby},
		{"GET", "/v1/routes?from_lat=-8&from_lon=-34.9&to_lat=-7.997&to_lon=-34.894", "", bare.routes},
		{"GET", "/v1/routes?from_lat=-8.0&from_lon=-34.9&to_lat=-8.2&to_lon=-34.9", "", bare.routes},
		{"POST", "/v1/corridors", `{"line":` + northwards + `,"radius":100}`, bare.corridors},
		{"POST", "/v1/corridors", `{"line":`, bare.corridors},
		{"POST", "/v1/places/along", `{"line":` + northwards + `,"categories":["pharmacy"]}`, bare.placesAlong},
		{"GET", "/v1/streets/search?name=rua+da+aurora&south=-7.905&west=-34.905&north=-7.895&east=-34.895", "", bare.streetsSearch},
		{"GET", "/v1/roads/nearby?lat=-8&lon=-34.9&radius=700", "", bare.roadsNearby},
		{"GET", "/v1/roads/nearby?lat=-8&lon=-34.9&radius=0", "", bare.roadsNearby},
		{"GET", "/v1/buildings/nearby?lat=-8&lon=-34.9&radius=700", "", bare.buildingsNearby},
		{"GET", "/v1/buildings/nearby?lat=-8&lon=-34.9&radius=1001", "", bare.buildingsNearby},
		{"GET", "/v1/transit/stops/nearby?lat=-8&lon=-34.9", "", bare.stopsNearby},
		{"GET", "/v1/transit/lines/nearby?lat=-8&lon=-34.9", "", bare.linesNearby},
		{"GET", "/v1/transit/connections?from_lat=-8&from_lon=-34.9&to_lat=-7.997&to_lon=-34.894", "", bare.connections},
		{"GET", "/v1/dataset", "", bare.dataset},
		{"GET", "/v1/nothing", "", unknown},
	} {
		through, alone := httptest.NewRecorder(), httptest.NewRecorder()
		site.ServeHTTP(through, httptest.NewRequest(request.method, request.address, strings.NewReader(request.body)))
		request.direct(alone, httptest.NewRequest(request.method, request.address, strings.NewReader(request.body)))
		if through.Code != alone.Code || through.Body.String() != alone.Body.String() || through.Body.Len() == 0 {
			t.Errorf("%s %s: status %d and %d, bodies of %d and %d bytes", request.method, request.address, through.Code, alone.Code, through.Body.Len(), alone.Body.Len())
		}
		// Every header is the same; the time the server took is another
		// number, in the same form.
		timing := regexp.MustCompile(`^app;dur=\d+\.\d{3}$`)
		for name, values := range alone.Header() {
			got := through.Header()[name]
			if name == "Server-Timing" {
				if len(got) != 1 || !timing.MatchString(got[0]) {
					t.Errorf("%s %s: Server-Timing %v", request.method, request.address, got)
				}
				continue
			}
			if strings.Join(got, "|") != strings.Join(values, "|") {
				t.Errorf("%s %s: header %s is %v, and %v without the counting", request.method, request.address, name, got, values)
			}
		}
		if len(through.Header()) != len(alone.Header()) {
			t.Errorf("%s %s: headers %v, and %v without the counting", request.method, request.address, through.Header(), alone.Header())
		}
	}
}

// The counting, with handlers that answer in every way a handler can.
func TestMeasured(t *testing.T) {
	for _, test := range []struct {
		name                 string
		method, body         string
		answer               http.HandlerFunc
		status               int
		sent, received       uint64
		clientErr, serverErr uint64
	}{
		{"writes nothing: 200 and no body", "GET", "", func(w http.ResponseWriter, r *http.Request) {}, 200, 0, 0, 0, 0},
		{"a body and no status: 200", "GET", "", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("abc")); w.Write([]byte("de")) }, 200, 5, 0, 0, 0},
		{"a status and a body", "GET", "", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(404); w.Write([]byte("no")) }, 404, 2, 0, 1, 0},
		{"the server failed", "GET", "", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500); w.Write([]byte("oops")) }, 500, 4, 0, 0, 1},
		{"only the first status counts", "GET", "", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(503); w.WriteHeader(200) }, 503, 0, 0, 0, 1},
		{"a status after the body is too late", "GET", "", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("x")); w.WriteHeader(500) }, 200, 1, 0, 0, 0},
		{"a body of which 10 bytes were read", "POST", "0123456789", func(w http.ResponseWriter, r *http.Request) { received(w, 10) }, 200, 0, 10, 0, 0},
		{"a body read in two parts", "POST", "0123456789", func(w http.ResponseWriter, r *http.Request) { received(w, 4); received(w, 6); w.Write([]byte("ok")) }, 200, 2, 10, 0, 0},
		{"a body nobody reads", "POST", "0123456789", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) }, 200, 2, 0, 0, 0},
		{"HEAD: the body does not go out", "HEAD", "", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("abcdef")) }, 200, 0, 0, 0, 0},
	} {
		endpoint := metrics.NewRequests().Endpoint(test.name)
		recorder := httptest.NewRecorder()
		measured(endpoint, nil, test.answer)(recorder, httptest.NewRequest(test.method, "/x", strings.NewReader(test.body)))
		count := endpoint.Count()
		if recorder.Code != test.status || count.Requests != 1 || count.BytesSent != test.sent || count.BytesReceived != test.received ||
			count.ClientErrors != test.clientErr || count.ServerErrors != test.serverErr || count.Longest <= 0 || count.Longest > time.Minute {
			t.Errorf("%s: status %d, %+v", test.name, recorder.Code, count)
		}
	}

	// The time counted is the time the handler took.
	endpoint := metrics.NewRequests().Endpoint("slow")
	measured(endpoint, nil, func(w http.ResponseWriter, r *http.Request) { time.Sleep(30 * time.Millisecond) })(httptest.NewRecorder(), httptest.NewRequest("GET", "/x", nil))
	if count := endpoint.Count(); count.Longest < 30*time.Millisecond || count.Longest > 3*time.Second || count.Median < 26*time.Millisecond || count.Median > count.Longest {
		t.Errorf("a handler that sleeps 30 ms: %+v", count)
	}

	// The handler gets the request as it came, body included, and an answer
	// that leads to the one of the server. An answer that is not being
	// counted takes the note of what was read and does nothing with it.
	sent := httptest.NewRequest("POST", "/x", strings.NewReader("abc"))
	body, under := sent.Body, httptest.NewRecorder()
	measured(endpoint, nil, func(w http.ResponseWriter, r *http.Request) {
		if r != sent || r.Body != body || serverAnswer(w) != http.ResponseWriter(under) {
			t.Error("the handler did not get the request and the answer of the server")
		}
	})(under, sent)
	received(under, 5)
	if serverAnswer(under) != http.ResponseWriter(under) {
		t.Error("an answer with nothing around it is not itself")
	}
}

// Over a real connection: a body just over the limit is refused and the
// connection is closed at once, as it was before the requests were counted
// (the server, left to itself, would read the little that is left of the
// body and keep the connection). Only what was read of the body is counted.
func TestBodyOverTheLimitClosesTheConnection(t *testing.T) {
	site := town(t)
	server := httptest.NewServer(site)
	defer server.Close()

	post := func(body string) (status int, closed bool, text string) {
		t.Helper()
		response, err := http.Post(server.URL+"/v1/corridors", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		answer, _ := io.ReadAll(response.Body)
		return response.StatusCode, response.Close, string(answer)
	}
	if status, closed, text := post(`{"line":"` + strings.Repeat("x", maxBody+1000) + `"}`); status != http.StatusBadRequest || !closed || !strings.Contains(text, `"code":"bad_body"`) {
		t.Errorf("a body 1 kB over the limit: status %d, connection closed: %v, %s", status, closed, text)
	}
	if status, closed, text := post(`{"line":"` + strings.Repeat("x", 2*maxBody) + `"}`); status != http.StatusBadRequest || !closed || !strings.Contains(text, `"code":"bad_body"`) {
		t.Errorf("a body of twice the limit: status %d, connection closed: %v, %s", status, closed, text)
	}
	if status, closed, _ := post(`{}`); status != http.StatusBadRequest || closed {
		t.Errorf("a small body: status %d, connection closed: %v", status, closed)
	}

	counts, _ := totals(t, site)
	if corridors := counts["POST /v1/corridors"]; *corridors.Requests != 3 || *corridors.ClientErrors != 3 || *corridors.BytesReceived != 2*maxBody+2 {
		t.Errorf("after the three: %d requests, %d wrong, %d bytes received", *corridors.Requests, *corridors.ClientErrors, *corridors.BytesReceived)
	}
}

// What the counting costs a request: the same endpoint, asked the same
// thing, with and without it.
func BenchmarkMeasured(b *testing.B) {
	_, router := townAndRouter(b)
	bare := service{index: router.Index, router: router, requests: metrics.NewRequests(), spans: metrics.NewSpans()}
	for _, run := range []struct {
		name   string
		answer http.HandlerFunc
	}{
		{"without", bare.categories},
		{"with", measured(bare.requests.Endpoint("GET /v1/categories"), nil, bare.categories)},
		{"with, and in the day", measured(bare.requests.Endpoint("GET /v1/categories "), bare.spans, bare.categories)},
	} {
		b.Run(run.name, func(b *testing.B) {
			request := httptest.NewRequest("GET", "/v1/categories", nil)
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				run.answer(&discard{}, request)
			}
		})
	}
}

// discard is an answer that goes nowhere.
type discard struct{ header http.Header }

func (d *discard) Header() http.Header {
	if d.header == nil {
		d.header = http.Header{}
	}
	return d.header
}
func (d *discard) Write(p []byte) (int, error) { return len(p), nil }
func (d *discard) WriteHeader(int)             {}
