package api

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"portfolio/internal/metrics"
)

// The item of /v1/metrics/pages, with every key it has.
type openedItem struct {
	Page, Since            *string
	Opened, OpenedByRobots *uint64
	LastOpened             *string
}

func TestPagesOpened(t *testing.T) {
	// With no pages given, as when only the questions are served: an empty
	// list, in the form of every answer.
	bare := town(t)
	if answer := ask(bare, "GET", "/v1/metrics/pages"); answer.Code != http.StatusOK || strings.TrimSpace(answer.Body.String()) != `{"meta":{},"data":[]}` {
		t.Errorf("with no pages: status %d, %s", answer.Code, answer.Body)
	}

	// With the pages of a site: one item each, in the order they were named.
	_, router, dir := townIn(t)
	pages := metrics.NewPages()
	home, panel, game := pages.Page("/"), pages.Page("/painel/rota/"), pages.Page("/jogo/")
	mux := http.NewServeMux()
	Register(mux, router.Index, router, dir, Budget{}, pages)

	list := func() []openedItem {
		t.Helper()
		recorder := ask(mux, "GET", "/v1/metrics/pages")
		answer := read[openedItem](t, recorder)
		if recorder.Code != http.StatusOK || answer.Meta.Next != "" || answer.Meta.Error != nil || len(*answer.Data) != 3 {
			t.Fatalf("status %d, %s", recorder.Code, recorder.Body)
		}
		for i, item := range *answer.Data {
			if item.Page == nil || item.Since == nil || item.Opened == nil || item.OpenedByRobots == nil {
				t.Fatalf("item %d lacks a key: %s", i, recorder.Body)
			}
			since, err := time.Parse("2006-01-02T15:04:05Z", *item.Since)
			if err != nil || time.Since(since) < 0 || time.Since(since) > time.Minute {
				t.Errorf("item %d counts since %q", i, *item.Since)
			}
			// A page is told as never opened by having no moment, and only then.
			if (*item.Opened == 0) != (item.LastOpened == nil) {
				t.Errorf("item %d was opened %d times and its last moment is %v", i, *item.Opened, item.LastOpened)
			}
		}
		return *answer.Data
	}
	first := list()
	if *first[0].Page != "/" || *first[1].Page != "/painel/rota/" || *first[2].Page != "/jogo/" {
		t.Errorf("the pages, in the order of the site: %q, %q, %q", *first[0].Page, *first[1].Page, *first[2].Page)
	}
	for i, item := range first {
		if *item.Opened != 0 || *item.OpenedByRobots != 0 {
			t.Errorf("before any opening, item %d: %d and %d", i, *item.Opened, *item.OpenedByRobots)
		}
	}

	at := time.Date(2026, 12, 2, 22, 41, 7, 0, time.UTC)
	home.Open(at, false)
	home.Open(at.Add(90*time.Second), false)
	home.Open(at.Add(time.Hour), true)
	panel.Open(at, true)
	game.Open(at.Add(-time.Minute), false)
	now := list()
	for i, want := range []struct {
		opened, robots uint64
		last           string
	}{{2, 1, "2026-12-02T22:42:37Z"}, {0, 1, ""}, {1, 0, "2026-12-02T22:40:07Z"}} {
		last := ""
		if now[i].LastOpened != nil {
			last = *now[i].LastOpened
		}
		if *now[i].Opened != want.opened || *now[i].OpenedByRobots != want.robots || last != want.last {
			t.Errorf("%s: opened %d times, %d by programs, last at %q; want %d, %d and %q", *now[i].Page, *now[i].Opened, *now[i].OpenedByRobots, last, want.opened, want.robots, want.last)
		}
	}

	// The text itself: the keys, in their order, and no moment for the page
	// only programs fetched.
	text := ask(mux, "GET", "/v1/metrics/pages").Body.String()
	if !strings.Contains(text, `{"page":"/","since":"`) || !strings.Contains(text, `","opened":2,"lastOpened":"2026-12-02T22:42:37Z","openedByRobots":1}`) ||
		!strings.Contains(text, `","opened":0,"openedByRobots":1}`) || strings.Count(text, `"lastOpened"`) != 2 {
		t.Errorf("the text: %s", text)
	}

	// It takes no parameter, and is a question about the server: counted
	// under its name, and not in the day.
	refused := ask(mux, "GET", "/v1/metrics/pages?page=/")
	if failure := read[openedItem](t, refused).Meta.Error; refused.Code != http.StatusBadRequest || failure == nil || failure.Parameter != "page" {
		t.Errorf("with a parameter: status %d, %s", refused.Code, refused.Body)
	}
	counts, _ := totals(t, mux)
	if asked := counts["GET /v1/metrics/pages"]; *asked.Requests != 4 || *asked.ClientErrors != 1 {
		t.Errorf("/v1/metrics/pages was asked 4 times, once wrongly, and counts %d, %d refused", *asked.Requests, *asked.ClientErrors)
	}
	if _, sum := dayOf(t, mux); sum.requests != 0 {
		t.Errorf("the day counts %d requests: asking for the pages is not a question about the map", sum.requests)
	}
	// Asking the questions opens no page.
	if after := list(); *after[0].Opened != 2 || *after[1].Opened != 0 || *after[2].Opened != 1 {
		t.Errorf("after the questions, the pages were opened %d, %d and %d times", *after[0].Opened, *after[1].Opened, *after[2].Opened)
	}
}
