package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"portfolio/internal/api"
	"portfolio/internal/geo/setup"
)

// The limit of use is on what is asked under /v1. The pages, what they are
// made of and the map are files, and have none.
func TestLimitOfUse(t *testing.T) {
	path := filepath.Join(t.TempDir(), "map.pmtiles")
	if err := os.WriteFile(path, make([]byte, 10_000), 0o644); err != nil {
		t.Fatal(err)
	}
	mapTiles, err := openTiles(path, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { mapTiles.file.Close() })
	site := siteWith(t, mapTiles, "", api.Budget{AtOnce: 2, PerMinute: 1})

	for _, address := range []string{"/", "/painel/", "/painel/rota/", "/jogo/", "/observabilidade/", "/assets/site.css", "/style.json", mapTiles.address()} {
		for i := 0; i < 30; i++ {
			if answer := request(site, address); answer.Code != http.StatusOK {
				t.Fatalf("GET %s, time %d: status %d", address, i+1, answer.Code)
			}
		}
	}
	for i := 0; i < 2; i++ {
		if status, body := get(t, site, "GET", "/v1/dataset"); status != http.StatusOK {
			t.Fatalf("question %d of 2: status %d, %s", i+1, status, body)
		}
	}
	third := request(site, "/v1/dataset")
	if third.Code != http.StatusTooManyRequests || third.Header().Get("Retry-After") != "60" || third.Header().Get("Content-Type") != "application/json; charset=utf-8" ||
		!strings.HasPrefix(third.Body.String(), `{"meta":{"error":{"code":"too_many_requests","message":"too many requests from this address in a short time: 2 may be made at once and 1 more every minute; ask again in 60 s"}},"data":[]}`) {
		t.Errorf("the third question: status %d, %v, %s", third.Code, third.Header(), third.Body)
	}
	if status, body := get(t, site, "GET", "/v1/metrics/limits"); status != http.StatusOK ||
		!strings.HasPrefix(body, `{"meta":{},"data":[{"limit":{"questions":"map","atOnce":2,"perMinute":1},"since":"`) || !strings.Contains(body, `Z","refused":1},{"limit":{"questions":"server","atOnce":40,"perMinute":600},"since":"`) ||
		!strings.HasSuffix(body, `Z","refused":0}]}`) {
		t.Errorf("/v1/metrics/limits: status %d, %s", status, body)
	}

	// The page that shows it.
	page := request(site, "/observabilidade/").Body.String()
	for _, part := range []string{"<h2>Limite de uso</h2>", `id="limit-map"`, `id="limit-server"`, `id="limit-since"`, `id="raw-limits"`, `<a href="/v1/metrics/limits">/v1/metrics/limits</a>`,
		"O pedido barrado recebe 429", "As páginas e o mapa não entram no limite."} {
		if !strings.Contains(page, part) {
			t.Errorf("the page of the observability lacks %q", part)
		}
	}
}

// The program: its limit is what it was started with, it says so as it
// starts, and a visitor that asks too much is told to wait.
func TestServerLimitsUse(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	if err := setup.Run(context.Background(), setup.Options{Dir: dataDir, Extract: extract(t), NoMap: true, Out: io.Discard}); err != nil {
		t.Fatal(err)
	}
	never := installer{pause: time.Hour, longest: time.Hour, run: func(context.Context, setup.Options) error {
		t.Error("a setup was started on a folder that is complete")
		return errors.New("no")
	}}
	said := &bytes.Buffer{}
	log.SetOutput(io.MultiWriter(said, os.Stderr))
	defer log.SetOutput(os.Stderr)

	address, _ := started(t, options{dataDir: dataDir, budget: api.Budget{AtOnce: 3, PerMinute: 1}}, never)
	for i := 0; i < 3; i++ {
		if status, _, body := fetch(t, "GET", address+"/v1/dataset"); status != http.StatusOK {
			t.Fatalf("question %d of 3: status %d, %s", i+1, status, body)
		}
	}
	status, header, body := fetch(t, "GET", address+"/v1/dataset")
	if status != http.StatusTooManyRequests || header.Get("Retry-After") != "60" || !strings.Contains(body, `"code":"too_many_requests"`) {
		t.Errorf("the fourth question: status %d, Retry-After %q, %s", status, header.Get("Retry-After"), body)
	}
	if status, _, _ := fetch(t, "GET", address+"/"); status != http.StatusOK {
		t.Errorf("the home page, after too many questions: status %d", status)
	}
	if line := "limit of use: each visitor may ask the map 3 questions at once, and 1 more every minute"; !strings.Contains(said.String(), line) {
		t.Errorf("the log does not say %q:\n%s", line, said)
	}

	// Started with no limit, it has none and says so. One of the two numbers
	// at zero is no limit.
	said.Reset()
	open, _ := started(t, options{dataDir: dataDir, budget: api.Budget{AtOnce: 40}}, never)
	for i := 0; i < 100; i++ {
		if status, _, body := fetch(t, "GET", open+"/v1/dataset"); status != http.StatusOK {
			t.Fatalf("with no limit, question %d: status %d, %s", i+1, status, body)
		}
	}
	if status, _, body := fetch(t, "GET", open+"/v1/metrics/limits"); status != http.StatusOK || body != `{"meta":{},"data":[]}` {
		t.Errorf("with no limit, /v1/metrics/limits: status %d, %s", status, body)
	}
	if line := "no limit of use: a visitor may ask as much as the machine answers"; !strings.Contains(said.String(), line) || strings.Contains(said.String(), "limit of use: each visitor") {
		t.Errorf("the log does not say %q, or says there is a limit:\n%s", line, said)
	}
}
