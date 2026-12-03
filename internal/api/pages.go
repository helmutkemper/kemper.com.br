package api

import (
	"net/http"
	"time"
)

// opened is how many times one page of the site was opened since the server
// started. Only totals: nothing here says who opened what.
type opened struct {
	Page  string `json:"page"`  // its address in the site: "/painel/rota/"
	Since string `json:"since"` // when the counting started: an instant in UTC, "2026-11-11T18:03:52Z"

	// A page is opened each time it is sent: the same reader who loads it
	// twice opened it twice.
	Opened     uint64 `json:"opened"`               // times it was sent to whoever did not say it was a program
	LastOpened string `json:"lastOpened,omitempty"` // when it last was, an instant in UTC; absent while it never was

	// The programs that fetch pages by themselves, and say so in the name
	// they send, are counted apart.
	OpenedByRobots uint64 `json:"openedByRobots"`
}

// pagesOpened answers GET /v1/metrics/pages: how many times was each page
// of the site opened since the server started, and when last? One item for
// each page, in the order the site names them. With no pages given to
// Register, the list is empty.
//
// What a page asks for by itself is not an opening: neither the questions
// under /v1, nor the files of the site, nor the map.
func (s service) pagesOpened(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	params := newQuery(r)
	if wrong := params.done(); wrong != nil {
		fail(w, started, *wrong)
		return
	}
	items := []opened{}
	if s.pages != nil {
		since := s.pages.Since().UTC().Format(time.RFC3339)
		for _, page := range s.pages.All() {
			count := page.Count()
			item := opened{Page: page.Path(), Since: since, Opened: count.Opened, OpenedByRobots: count.ByRobots}
			if !count.Last.IsZero() {
				item.LastOpened = count.Last.Format(time.RFC3339)
			}
			items = append(items, item)
		}
	}
	send(w, started, http.StatusOK, meta{}, items)
}
