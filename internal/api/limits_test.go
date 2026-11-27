package api

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// limitedTown is town with a limit to what one visitor may ask about the
// map.
func limitedTown(t *testing.T, budget Budget) http.Handler {
	t.Helper()
	_, router, dir := townIn(t)
	mux := http.NewServeMux()
	Register(mux, router.Index, router, dir, budget)
	return mux
}

// askFrom is ask, from the visitor at an address.
func askFrom(site http.Handler, remote, method, address, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, address, strings.NewReader(body))
	request.RemoteAddr = remote
	recorder := httptest.NewRecorder()
	site.ServeHTTP(recorder, request)
	return recorder
}

// The item of /v1/metrics/limits, with every key it has.
type limitItem struct {
	Limit *struct {
		Questions         *string
		AtOnce, PerMinute *int
	}
	Since   *string
	Refused *uint64
}

// limitsOf asks for the limits and returns them by the questions they are
// about.
func limitsOf(t *testing.T, site http.Handler, remote string) map[string]limitItem {
	t.Helper()
	recorder := askFrom(site, remote, "GET", "/v1/metrics/limits", "")
	answer := read[limitItem](t, recorder)
	if recorder.Code != http.StatusOK || answer.Meta.Next != "" || answer.Meta.Error != nil {
		t.Fatalf("status %d, %s", recorder.Code, recorder.Body)
	}
	about := map[string]limitItem{}
	for i, item := range *answer.Data {
		if item.Limit == nil || item.Limit.Questions == nil || item.Limit.AtOnce == nil || item.Limit.PerMinute == nil || item.Since == nil || item.Refused == nil {
			t.Fatalf("item %d lacks a key: %s", i, recorder.Body)
		}
		if want := []string{"map", "server"}[i]; *item.Limit.Questions != want {
			t.Errorf("item %d is about %q, want %q", i, *item.Limit.Questions, want)
		}
		about[*item.Limit.Questions] = item
	}
	return about
}

// tooMuch checks that an answer says its visitor asked too much, in the form
// every answer has, with so many seconds to wait.
func tooMuch(t *testing.T, what string, recorder *httptest.ResponseRecorder, atOnce, perMinute int, seconds string) {
	t.Helper()
	answer := read[struct{}](t, recorder)
	if recorder.Code != http.StatusTooManyRequests || answer.Meta.Error == nil || answer.Meta.Error.Code != "too_many_requests" || answer.Meta.Error.Parameter != "" ||
		answer.Meta.Next != "" || len(*answer.Data) != 0 {
		t.Fatalf("%s: status %d, %s", what, recorder.Code, recorder.Body)
	}
	header := recorder.Header()
	if header.Get("Retry-After") != seconds || header.Get("Content-Type") != "application/json; charset=utf-8" || header.Get("Cache-Control") != "no-store" ||
		header.Get("Content-Length") == "" || !strings.HasPrefix(header.Get("Server-Timing"), "app;dur=") {
		t.Errorf("%s: headers %v, want Retry-After: %s and those of every answer", what, header, seconds)
	}
	want := "too many requests from this address in a short time: " + strconv.Itoa(atOnce) + " may be made at once and " + strconv.Itoa(perMinute) +
		" more every minute; ask again in " + seconds + " s"
	if answer.Meta.Error.Message != want {
		t.Errorf("%s: message %q, want %q", what, answer.Meta.Error.Message, want)
	}
}

const (
	alice = "203.0.113.7:51324"
	bob   = "198.51.100.20:40000"
)

func TestLimit(t *testing.T) {
	// Three questions at once, and one given back every minute: nothing is
	// given back while the test runs.
	site := limitedTown(t, Budget{AtOnce: 3, PerMinute: 1})
	const nearby = "/v1/places/nearby?lat=-8&lon=-34.9&radius=1000&categories=pharmacy"

	for i := 1; i <= 3; i++ {
		if answer := askFrom(site, alice, "GET", nearby, ""); answer.Code != http.StatusOK || answer.Header().Get("Retry-After") != "" {
			t.Fatalf("question %d of 3: status %d, Retry-After %q: %s", i, answer.Code, answer.Header().Get("Retry-After"), answer.Body)
		}
	}
	tooMuch(t, "the fourth at once", askFrom(site, alice, "GET", nearby, ""), 3, 1, "60")
	// Whatever is asked about the map, and however: another endpoint, a
	// question with a body, something that is no endpoint, a wrong request.
	tooMuch(t, "another endpoint", askFrom(site, alice, "GET", "/v1/categories", ""), 3, 1, "60")
	tooMuch(t, "a question with a body", askFrom(site, alice, "POST", "/v1/corridors", `{"line":[[-34.9,-8],[-34.89,-8]],"meters":50}`), 3, 1, "60")
	tooMuch(t, "what is no endpoint", askFrom(site, alice, "GET", "/v1/nothing", ""), 3, 1, "60")
	tooMuch(t, "a wrong request", askFrom(site, alice, "GET", "/v1/places/nearby?lat=x", ""), 3, 1, "60")
	// From the same address through another connection it is the same
	// visitor.
	tooMuch(t, "another port", askFrom(site, "203.0.113.7:9", "GET", nearby, ""), 3, 1, "60")

	// Another visitor has a budget of its own.
	if answer := askFrom(site, bob, "GET", nearby, ""); answer.Code != http.StatusOK {
		t.Errorf("another visitor: status %d: %s", answer.Code, answer.Body)
	}
	// An IPv6 network is one visitor, whatever the address in it.
	for i, remote := range []string{"[2001:db8:1:2::10]:1000", "[2001:db8:1:2:aaaa:bbbb:cccc:dddd]:1000", "[2001:db8:1:2::ffff]:2000"} {
		if answer := askFrom(site, remote, "GET", nearby, ""); answer.Code != http.StatusOK {
			t.Errorf("address %d of an IPv6 network: status %d", i+1, answer.Code)
		}
	}
	tooMuch(t, "a fourth address of the IPv6 network", askFrom(site, "[2001:db8:1:2:1:1:1:1]:1000", "GET", nearby, ""), 3, 1, "60")
	if answer := askFrom(site, "[2001:db8:1:3::10]:1000", "GET", nearby, ""); answer.Code != http.StatusOK {
		t.Errorf("the IPv6 network beside it: status %d", answer.Code)
	}

	// What was turned away reached no endpoint: it is in no count of the
	// endpoints, of any minute, and nothing of it was read.
	counts, _ := totals(t, site)
	if asked := counts["GET /v1/places/nearby"]; *asked.Requests != 8 || *asked.ClientErrors != 0 {
		t.Errorf("/v1/places/nearby counts %d requests and %d refused, want the 8 that passed", *asked.Requests, *asked.ClientErrors)
	}
	for _, name := range []string{"GET /v1/categories", "POST /v1/corridors", " /v1/"} {
		if asked := counts[name]; *asked.Requests != 0 || *asked.BytesReceived != 0 {
			t.Errorf("%s counts %d requests and %d bytes received, want none", name, *asked.Requests, *asked.BytesReceived)
		}
	}
	if _, sum := minutesOf(t, site); sum.requests != 8 || sum.client != 0 {
		t.Errorf("the minutes count %d requests and %d refused, want the 8 that passed", sum.requests, sum.client)
	}

	// The questions about the server are not taken out of the budget of the
	// map: alice, with nothing left, was answered the two above. Theirs is
	// of 40 at once.
	limits := limitsOf(t, site, alice)
	if len(limits) != 2 {
		t.Fatalf("%d limits, want 2", len(limits))
	}
	if about := limits["map"]; *about.Limit.AtOnce != 3 || *about.Limit.PerMinute != 1 || *about.Refused != 7 {
		t.Errorf("the limit of the map: %d at once, %d a minute, %d refused; want 3, 1 and 7", *about.Limit.AtOnce, *about.Limit.PerMinute, *about.Refused)
	}
	if about := limits["server"]; *about.Limit.AtOnce != 40 || *about.Limit.PerMinute != 600 || *about.Refused != 0 {
		t.Errorf("the limit of the server: %d at once, %d a minute, %d refused; want 40, 600 and 0", *about.Limit.AtOnce, *about.Limit.PerMinute, *about.Refused)
	}
	for _, about := range limits {
		since, err := time.Parse(time.RFC3339, *about.Since)
		if err != nil || !strings.HasSuffix(*about.Since, "Z") || time.Since(since) < 0 || time.Since(since) > time.Minute {
			t.Errorf("since %q is not an instant in UTC of the last minute", *about.Since)
		}
	}
	// It takes no parameter, as the others.
	if answer := askFrom(site, alice, "GET", "/v1/metrics/limits?questions=map", ""); answer.Code != http.StatusBadRequest || !strings.Contains(answer.Body.String(), `"code":"bad_parameter"`) ||
		!strings.Contains(answer.Body.String(), `"parameter":"questions"`) {
		t.Errorf("with a parameter: status %d, %s", answer.Code, answer.Body)
	}
	// And is itself an endpoint that is counted.
	if counts, _ := totals(t, site); *counts["GET /v1/metrics/limits"].Requests != 2 || *counts["GET /v1/metrics/limits"].ClientErrors != 1 {
		t.Errorf("/v1/metrics/limits counts %d requests, %d refused; want 2 and 1", *counts["GET /v1/metrics/limits"].Requests, *counts["GET /v1/metrics/limits"].ClientErrors)
	}
}

// The questions about the server have a limit too, and what it turns away is
// told apart.
func TestLimitOfTheServerQuestions(t *testing.T) {
	site := limitedTown(t, Budget{AtOnce: 3, PerMinute: 1})
	// 40 at once, and ten given back every second: asked in a row here, at
	// least 40 pass and, of 300, most do not. How many more than 40 pass is
	// a matter of how fast this machine is.
	passed, refused := 0, 0
	for i := 0; i < 300; i++ {
		switch answer := askFrom(site, bob, "GET", "/v1/metrics/process", ""); answer.Code {
		case http.StatusOK:
			if refused == 0 {
				passed++
			}
		case http.StatusTooManyRequests:
			if refused == 0 {
				tooMuch(t, "the first one turned away", answer, 40, 600, "1")
			}
			refused++
		default:
			t.Fatalf("request %d: status %d", i, answer.Code)
		}
	}
	if passed < 40 || passed > 60 || refused < 200 {
		t.Fatalf("%d passed before the first was turned away, and %d were turned away; want 40 or a few more, and most of 300", passed, refused)
	}
	// The budget of the map is untouched by that, for the same visitor.
	if answer := askFrom(site, bob, "GET", "/v1/categories", ""); answer.Code != http.StatusOK {
		t.Errorf("a question about the map after too many about the server: status %d", answer.Code)
	}
	limits := limitsOf(t, site, alice)
	if *limits["server"].Refused != uint64(refused) || *limits["map"].Refused != 0 {
		t.Errorf("turned away: %d by the limit of the server and %d by that of the map; want %d and 0", *limits["server"].Refused, *limits["map"].Refused, refused)
	}
}

// The seconds to wait are whole, rounded up: asking again after them is
// never too early.
func TestRetryAfter(t *testing.T) {
	slow := limitedTown(t, Budget{AtOnce: 1, PerMinute: 20}) // one given back every three seconds
	if answer := askFrom(slow, alice, "GET", "/v1/categories", ""); answer.Code != http.StatusOK {
		t.Fatalf("the first: status %d", answer.Code)
	}
	tooMuch(t, "the second, at once", askFrom(slow, alice, "GET", "/v1/categories", ""), 1, 20, "3")

	site := limitedTown(t, Budget{AtOnce: 1, PerMinute: 60}) // one every second
	if answer := askFrom(site, alice, "GET", "/v1/categories", ""); answer.Code != http.StatusOK {
		t.Fatalf("the first: status %d", answer.Code)
	}
	tooMuch(t, "the second, at once", askFrom(site, alice, "GET", "/v1/categories", ""), 1, 60, "1")
	time.Sleep(400 * time.Millisecond)
	tooMuch(t, "the third, 0.4 s later", askFrom(site, alice, "GET", "/v1/categories", ""), 1, 60, "1")
	time.Sleep(600 * time.Millisecond)
	if answer := askFrom(site, alice, "GET", "/v1/categories", ""); answer.Code != http.StatusOK {
		t.Errorf("after the second it was told to wait: status %d, %s", answer.Code, answer.Body)
	}
}

// With no limit everything passes, and there is no limit to tell.
func TestNoLimit(t *testing.T) {
	for _, budget := range []Budget{{}, {AtOnce: 40}, {PerMinute: 240}, {AtOnce: -1, PerMinute: 240}} {
		site := limitedTown(t, budget)
		for i := 0; i < 200; i++ {
			if answer := askFrom(site, alice, "GET", "/v1/categories", ""); answer.Code != http.StatusOK {
				t.Fatalf("%+v: question %d about the map: status %d", budget, i, answer.Code)
			}
			if answer := askFrom(site, alice, "GET", "/v1/metrics/process", ""); answer.Code != http.StatusOK {
				t.Fatalf("%+v: question %d about the server: status %d", budget, i, answer.Code)
			}
		}
		if answer := askFrom(site, alice, "GET", "/v1/metrics/limits", ""); answer.Code != http.StatusOK || answer.Body.String() != `{"meta":{},"data":[]}` {
			t.Errorf("%+v: the limits: status %d, %s", budget, answer.Code, answer.Body)
		}
	}
}
