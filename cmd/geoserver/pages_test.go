package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// What a browser says it is, and what two programs that fetch pages by
// themselves say.
const (
	aBrowser = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.6 Safari/605.1.15"
	aCrawler = "Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)"
	aCommand = "curl/8.7.1"
)

// openedPage is an item of /v1/metrics/pages.
type openedPage struct {
	Page           string `json:"page"`
	Since          string `json:"since"`
	Opened         uint64 `json:"opened"`
	LastOpened     string `json:"lastOpened"`
	OpenedByRobots uint64 `json:"openedByRobots"`
}

// pagesOf asks the site which pages were opened, and returns them by their
// addresses, with the order they came in.
func pagesOf(t *testing.T, site http.Handler) (map[string]openedPage, []string) {
	t.Helper()
	status, body := get(t, site, "GET", "/v1/metrics/pages")
	var answer struct {
		Data []openedPage `json:"data"`
	}
	if err := json.Unmarshal([]byte(body), &answer); err != nil || status != http.StatusOK {
		t.Fatalf("/v1/metrics/pages: status %d, %v: %s", status, err, body)
	}
	byAddress, order := map[string]openedPage{}, []string{}
	for _, item := range answer.Data {
		byAddress[item.Page] = item
		order = append(order, item.Page)
	}
	return byAddress, order
}

// send asks the site for an address in a certain way, as a certain program.
func send(site http.Handler, method, address, userAgent string) int {
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(method, address, nil)
	if userAgent != "" {
		request.Header.Set("User-Agent", userAgent)
	}
	site.ServeHTTP(recorder, request)
	return recorder.Code
}

// Each page counts how many times it was opened, and /v1/metrics/pages
// tells it: every page of the site, in the order of the site, with the
// programs that fetch pages by themselves counted apart. Only a page that
// is sent is an opening.
func TestPagesOpenedAreCounted(t *testing.T) {
	site := site(t) // with the visits not counted: the pages are, all the same

	// Before anything: every page there is, none opened.
	want := append(append([]string{"/"}, panelPages...), gameAddress, observabilityAddress)
	first, order := pagesOf(t, site)
	if strings.Join(order, " ") != strings.Join(want, " ") || len(order) != 13 {
		t.Fatalf("the pages told: %v, want %v", order, want)
	}
	for address, item := range first {
		since, err := time.Parse(time.RFC3339, item.Since)
		if item.Opened != 0 || item.OpenedByRobots != 0 || item.LastOpened != "" || err != nil || time.Since(since) < 0 || time.Since(since) > time.Minute {
			t.Errorf("%s before any opening: %+v", address, item)
		}
	}

	before := time.Now().UTC().Truncate(time.Second)
	// Opened by browsers: the home page three times, one page of the panel
	// once, with a mark in its address, and the game once.
	for _, address := range []string{"/", "/", "/", "/painel/rota/?de=vaga-x", gameAddress} {
		if status := send(site, "GET", address, aBrowser); status != http.StatusOK {
			t.Fatalf("%s: status %d", address, status)
		}
	}
	// Fetched by programs: one that says it is a robot, one that is a
	// command, one that says nothing of itself.
	for _, robot := range []string{aCrawler, aCommand, ""} {
		if status := send(site, "GET", "/", robot); status != http.StatusOK {
			t.Fatalf("/ as %q: status %d", robot, status)
		}
	}
	send(site, "GET", "/painel/onibus/", aCrawler)
	// What is not an opening, whoever asks: asking whether a page is there,
	// an address that leads to a page, one that is none, another way of
	// asking, the questions the pages ask, the files of the site.
	for _, other := range [][3]string{{"HEAD", "/", "200"}, {"HEAD", gameAddress, "200"}, {"GET", "/jogo", "301"}, {"GET", "/painel/rota", "301"}, {"GET", "/painel/rota/x", "404"},
		{"GET", "/nothing", "404"}, {"POST", "/", "405"}, {"GET", "/v1/categories", "200"}, {"GET", "/v1/metrics/requests", "200"}, {"GET", "/v1/metrics/pages", "200"},
		{"GET", "/assets/site.css", "200"}, {"GET", "/style.json", "404"}} {
		if status := send(site, other[0], other[1], aBrowser); strconv.Itoa(status) != other[2] {
			t.Errorf("%s %s: status %d, want %s", other[0], other[1], status, other[2])
		}
	}
	after := time.Now().UTC()

	now, _ := pagesOf(t, site)
	for address, item := range now {
		wantOpened, wantRobots := uint64(0), uint64(0)
		switch address {
		case "/":
			wantOpened, wantRobots = 3, 3
		case "/painel/rota/", gameAddress:
			wantOpened = 1
		case "/painel/onibus/":
			wantRobots = 1
		}
		if item.Opened != wantOpened || item.OpenedByRobots != wantRobots {
			t.Errorf("%s: opened %d times and %d by programs, want %d and %d", address, item.Opened, item.OpenedByRobots, wantOpened, wantRobots)
		}
		// When it was last opened: within this test, to the second, in UTC;
		// nothing for a page nobody opened, even if a program fetched it.
		if wantOpened == 0 {
			if item.LastOpened != "" {
				t.Errorf("%s was not opened and has a last moment: %q", address, item.LastOpened)
			}
			continue
		}
		last, err := time.Parse("2006-01-02T15:04:05Z", item.LastOpened)
		if err != nil || last.Before(before) || last.After(after) {
			t.Errorf("%s was last opened at %q; it was between %s and %s", address, item.LastOpened, before, after)
		}
	}

	// The text: no moment at all for the pages that were not opened.
	_, text := get(t, site, "GET", "/v1/metrics/pages")
	if strings.Count(text, `"lastOpened"`) != 3 || !regexp.MustCompile(`\{"page":"/","since":"[0-9T:-]+Z","opened":3,"lastOpened":"[0-9T:-]+Z","openedByRobots":3\}`).MatchString(text) ||
		!strings.Contains(text, `"opened":0,"openedByRobots":1}`) {
		t.Errorf("the text: %s", text)
	}

	// Another site, another count: nothing is kept between two runs of the
	// program, nor shared between two handlers.
	if other, _ := pagesOf(t, siteWithTiles(t, nil, "")); other["/"].Opened != 0 {
		t.Errorf("a site that was just made counts %d openings of its home page", other["/"].Opened)
	}
}
