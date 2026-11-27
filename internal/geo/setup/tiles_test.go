package setup

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestParseBox(t *testing.T) {
	good := map[string]string{
		DefaultBox:                     DefaultBox,
		" -35.1, -8.3 ,-34.78,-7.85 ":  "-35.1,-8.3,-34.78,-7.85",
		"11.24,43.76,11.27,43.78":      "11.24,43.76,11.27,43.78",
		"-180,-90,180,90":              "-180,-90,180,90",
		"-73.99,-33.75,-34.79,5.27":    "-73.99,-33.75,-34.79,5.27",
		"-35.10,-8.30,-34.78,-7.85000": "-35.10,-8.30,-34.78,-7.85000",
		// Latitudes and longitudes exchanged by mistake can still be a real
		// box (this one is in the south Atlantic): nothing tells them apart.
		"-8.30,-35.10,-7.85,-34.78": "-8.30,-35.10,-7.85,-34.78",
	}
	for text, want := range good {
		got, err := ParseBox(text)
		if err != nil || got != want {
			t.Errorf("ParseBox(%q) = %q, %v; want %q", text, got, err, want)
		}
	}
	bad := []string{
		"",
		"-35.10,-8.30,-34.78",             // three numbers
		"-35.10,-8.30,-34.78,-7.85,0",     // five
		"-35.10,-8.30,east,-7.85",         // not a number
		"-34.78,-8.30,-35.10,-7.85",       // west and east exchanged
		"-35.10,-7.85,-34.78,-8.30",       // south and north exchanged
		"-35.10,-8.30,-35.10,-7.85",       // no width
		"-181,-8.30,-34.78,-7.85",         // out of the world
		"-35.10,-91,-34.78,-7.85",         // out of the world
		"NaN,-8.30,-34.78,-7.85",          // not a place
		"-35.10,-8.30,-34.78,-7.85 --dry", // something else after the box
	}
	for _, text := range bad {
		if got, err := ParseBox(text); err == nil {
			t.Errorf("ParseBox(%q) = %q, want an error", text, got)
		}
	}
}

// builds answers like the place the builds of the map are published at: HEAD
// of a day it has is 200, of any other is 404. It records what was asked.
type builds struct {
	mu    sync.Mutex
	has   map[string]bool
	asked []string
}

func (b *builds) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	b.asked = append(b.asked, r.Method+" "+r.URL.Path)
	found := b.has[r.URL.Path]
	b.mu.Unlock()
	if !found {
		http.NotFound(w, r)
	}
}

// Late in the evening in Recife is already the next day in UTC.
var eveningInRecife = time.Date(2026, 11, 11, 22, 30, 0, 0, time.FixedZone("-03", -3*60*60))

func TestNewestBuild(t *testing.T) {
	ctx := context.Background()
	published := &builds{has: map[string]bool{
		"/20261109.pmtiles": true,
		"/20261108.pmtiles": true,
		"/20260101.pmtiles": true, // older than the days tried
	}}
	server := httptest.NewServer(published)
	defer server.Close()

	got, err := newestBuild(ctx, server.Client(), server.URL, eveningInRecife)
	if err != nil || got != "20261109" {
		t.Fatalf("newestBuild = %q, %v; want 20261109", got, err)
	}
	want := []string{"HEAD /20261112.pmtiles", "HEAD /20261111.pmtiles", "HEAD /20261110.pmtiles", "HEAD /20261109.pmtiles"}
	if !reflect.DeepEqual(published.asked, want) {
		t.Errorf("asked %v, want %v", published.asked, want)
	}

	// The build of the day itself is taken when it is there.
	published.has["/20261112.pmtiles"] = true
	if got, err := newestBuild(ctx, server.Client(), server.URL, eveningInRecife); err != nil || got != "20261112" {
		t.Errorf("newestBuild = %q, %v; want 20261112", got, err)
	}

	// Nothing in the days tried: an error that says what to do, after
	// asking for each of them once.
	published.has = map[string]bool{"/20260101.pmtiles": true}
	published.asked = nil
	if got, err := newestBuild(ctx, server.Client(), server.URL, eveningInRecife); err == nil || !strings.Contains(err.Error(), "-build") {
		t.Errorf("newestBuild = %q, %v; want an error naming -build", got, err)
	}
	if len(published.asked) != daysBack {
		t.Errorf("asked %d times, want %d", len(published.asked), daysBack)
	}

	// A source that does not answer is an error at once, not eight of them.
	server.Close()
	if got, err := newestBuild(ctx, http.DefaultClient, server.URL, eveningInRecife); err == nil {
		t.Errorf("newestBuild with the source down = %q, want an error", got)
	}
}

func TestCut(t *testing.T) {
	dataDir := t.TempDir()
	path := filepath.Join(dataDir, MapName)
	part := filepath.Join(dataDir, mapPartName)

	// A tool that does its work: the arguments are those of go-pmtiles, and
	// the map appears under its final name only.
	var arguments []string
	works := func(given ...string) error {
		arguments = given
		return os.WriteFile(given[2], []byte("first map"), 0o644)
	}
	got, size, err := cut(works, "https://example.org/20261111.pmtiles", DefaultBox, dataDir)
	if err != nil || got != path || size != int64(len("first map")) {
		t.Fatalf("cut = %q, %d, %v", got, size, err)
	}
	want := []string{"extract", "https://example.org/20261111.pmtiles", part, "--bbox=" + DefaultBox}
	if !reflect.DeepEqual(arguments, want) {
		t.Errorf("tool called with %q, want %q", arguments, want)
	}
	if content, _ := os.ReadFile(path); string(content) != "first map" {
		t.Errorf("map holds %q", content)
	}
	if _, err := os.Stat(part); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the unfinished file was left behind: %v", err)
	}

	// A tool that fails half way: the error comes back, the map that was
	// there stays, and the half written file goes away.
	fails := func(given ...string) error {
		if err := os.WriteFile(given[2], []byte("half"), 0o644); err != nil {
			return err
		}
		return errors.New("connection lost")
	}
	if _, _, err := cut(fails, "https://example.org/20261112.pmtiles", DefaultBox, dataDir); err == nil || !strings.Contains(err.Error(), "connection lost") {
		t.Errorf("cut with a failing tool: %v", err)
	}
	if content, _ := os.ReadFile(path); string(content) != "first map" {
		t.Errorf("after a failed cut the map holds %q", content)
	}
	if _, err := os.Stat(part); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the unfinished file was left behind: %v", err)
	}

	// A tool that says it worked and wrote nothing.
	silent := func(...string) error { return nil }
	if _, _, err := cut(silent, "https://example.org/20261112.pmtiles", DefaultBox, dataDir); err == nil {
		t.Error("cut with a tool that writes nothing: no error")
	}

	// A second good run replaces the map.
	again := func(given ...string) error { return os.WriteFile(given[2], []byte("second map, longer"), 0o644) }
	if _, size, err := cut(again, "https://example.org/20261112.pmtiles", DefaultBox, dataDir); err != nil || size != int64(len("second map, longer")) {
		t.Errorf("second cut = %d, %v", size, err)
	}
	if content, _ := os.ReadFile(path); string(content) != "second map, longer" {
		t.Errorf("after the second cut the map holds %q", content)
	}
}

// world is what FetchMap finds outside the program: whether go-pmtiles is
// installed, whether it can be, and what it does when run.
type world struct {
	installed  bool
	installs   int
	cannot     error // why go-pmtiles cannot be installed
	runs       [][]string
	toolFails  error
	stillGone  bool // installing "works" and the tool is still not found
	mapContent string
}

func (w *world) apply(m *Map) {
	m.find = func() (string, error) {
		if !w.installed {
			return "", errNoTool
		}
		return "/somewhere/go-pmtiles", nil
	}
	m.install = func(context.Context, io.Writer) error {
		w.installs++
		if w.cannot != nil {
			return w.cannot
		}
		w.installed = !w.stillGone
		return nil
	}
	m.run = func(_ context.Context, tool string, _ io.Writer, arguments ...string) error {
		w.runs = append(w.runs, append([]string{tool}, arguments...))
		if w.toolFails != nil {
			return w.toolFails
		}
		content := w.mapContent
		if content == "" {
			content = "a map"
		}
		return os.WriteFile(arguments[2], []byte(content), 0o644)
	}
	m.now = func() time.Time { return eveningInRecife }
}

func TestFetchMap(t *testing.T) {
	ctx := context.Background()
	published := &builds{has: map[string]bool{"/20261111.pmtiles": true}}
	server := httptest.NewServer(published)
	defer server.Close()
	dir := t.TempDir()
	out := &bytes.Buffer{}
	base := Map{Dir: dir, Source: server.URL + "/", Client: server.Client(), Out: out}

	// go-pmtiles is not installed: it is installed, once, and then used on
	// the newest build, for the default region when none is given.
	w := &world{}
	m := base
	w.apply(&m)
	path, err := FetchMap(ctx, m)
	if err != nil || path != filepath.Join(dir, MapName) {
		t.Fatalf("FetchMap = %q, %v\n%s", path, err, out)
	}
	wantRun := []string{"/somewhere/go-pmtiles", "extract", server.URL + "/20261111.pmtiles", filepath.Join(dir, mapPartName), "--bbox=" + DefaultBox}
	if w.installs != 1 || len(w.runs) != 1 || !reflect.DeepEqual(w.runs[0], wantRun) {
		t.Errorf("%d installs, runs %q; want one install and %q", w.installs, w.runs, wantRun)
	}
	if !strings.Contains(out.String(), "build 20261111, region "+DefaultBox) {
		t.Errorf("what was fetched is not told:\n%s", out)
	}

	// Installed already: not installed again. A build and a region that are
	// given are the ones used, and a tool that is named is not looked for.
	m = base
	m.Build, m.Box, m.Tool = "20260704", " -46.83,-23.80, -46.36,-23.35", "/opt/pmtiles"
	w.apply(&m)
	m.find = func() (string, error) { t.Error("a tool that was named was looked for"); return "", errNoTool }
	published.asked = nil
	if _, err := FetchMap(ctx, m); err != nil {
		t.Fatal(err)
	}
	wantRun = []string{"/opt/pmtiles", "extract", server.URL + "/20260704.pmtiles", filepath.Join(dir, mapPartName), "--bbox=-46.83,-23.80,-46.36,-23.35"}
	if w.installs != 1 || !reflect.DeepEqual(w.runs[1], wantRun) || len(published.asked) != 0 {
		t.Errorf("%d installs, run %q, asked %q; want %q and nothing asked", w.installs, w.runs[1], published.asked, wantRun)
	}

	// It cannot be installed, or is installed and still not found: an error, and no map made up.
	for _, w := range []*world{{cannot: errors.New("no Go here")}, {stillGone: true}} {
		empty := t.TempDir()
		m = base
		m.Dir = empty
		w.apply(&m)
		if _, err := FetchMap(ctx, m); err == nil {
			t.Errorf("FetchMap without go-pmtiles (%+v): no error", w)
		}
		if entries, _ := os.ReadDir(empty); len(entries) != 0 || len(w.runs) != 0 {
			t.Errorf("without go-pmtiles: files %v, runs %v", entries, w.runs)
		}
	}

	// A region that is not one is refused before anything is installed or asked.
	w = &world{}
	m = base
	m.Box = "1,2,3"
	w.apply(&m)
	published.asked = nil
	if _, err := FetchMap(ctx, m); err == nil || w.installs != 0 || len(published.asked) != 0 {
		t.Errorf("FetchMap with a bad region: %v, %d installs, asked %v", err, w.installs, published.asked)
	}
	// And so is a data folder that does not exist.
	m = base
	m.Dir = filepath.Join(dir, "nowhere")
	w.apply(&m)
	if _, err := FetchMap(ctx, m); err == nil || w.installs != 0 {
		t.Errorf("FetchMap into a folder that does not exist: %v, %d installs", err, w.installs)
	}
}
