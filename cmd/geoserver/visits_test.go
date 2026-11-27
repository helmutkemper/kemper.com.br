package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"portfolio/internal/api"
	"portfolio/internal/geo/setup"
	"portfolio/internal/visits"
)

const (
	safari  = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.4 Safari/605.1.15"
	chrome  = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	preview = "LinkedInBot/1.0 (compatible; Mozilla/5.0; Apache-HttpClient +http://www.linkedin.com)"
	theKey  = "a-key-of-twenty-four-chars"
)

// asked sends a request as a visitor at an address, with the name of a
// browser or of a program, and other headers in pairs.
func asked(site http.Handler, remote, agent, method, address string, headers ...string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, address, nil)
	request.RemoteAddr = remote
	request.Header.Set("User-Agent", agent)
	for i := 0; i+1 < len(headers); i += 2 {
		request.Header.Set(headers[i], headers[i+1])
	}
	recorder := httptest.NewRecorder()
	site.ServeHTTP(recorder, request)
	return recorder
}

// today is the day the counter counts in, read as it is written.
func today() string { return time.Now().In(time.FixedZone("", -3*60*60)).Format("2006-01-02") }

// counting returns a site that counts the visits to its pages in a file of
// a new folder, with the counter and the name of the file.
func counting(t *testing.T, key string) (http.Handler, *visits.Counter, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), visits.File)
	seen, err := visits.Open(path, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return siteSeen(t, nil, "", api.Budget{}, seen, key), seen, path
}

func TestVisits(t *testing.T) {
	site, seen, path := counting(t, theKey)
	day := today()
	const alice, bob, linkedin = "203.0.113.7:51324", "198.51.100.20:40000", "192.0.2.99:1000"

	// Alice opens every kind of page there is. Bob arrives by a link with a
	// mark, written with capitals, and goes on to the game. LinkedIn fetches
	// the page of that link to show it, and curl fetches the home page.
	for _, address := range []string{"/", "/painel/", "/painel/rota/", "/jogo/", "/observabilidade/", "/painel/construcoes/"} {
		if answer := asked(site, alice, safari, "GET", address); answer.Code != http.StatusOK {
			t.Fatalf("GET %s: status %d", address, answer.Code)
		}
	}
	asked(site, bob, chrome, "GET", "/?de=Vaga-X")
	asked(site, bob, chrome, "GET", "/jogo/") // the address of a page of the site has no mark
	asked(site, linkedin, preview, "GET", "/?de=vaga-x")
	asked(site, alice, "curl/8.4.0", "GET", "/")
	// What is not a page opened is not a visit: what a page asks for by
	// itself, an address with no page, one that sends to another, a mark
	// that is none, and what is asked in another way than GET.
	for _, request := range [][2]string{{"GET", "/assets/site.css"}, {"GET", "/assets/favicon.svg"}, {"GET", "/v1/dataset"}, {"GET", "/v1/metrics/requests"}, {"GET", "/style.json"},
		{"GET", "/painel"}, {"GET", "/jogo"}, {"GET", "/nothing/"}, {"GET", "/painel/nothing/"}, {"HEAD", "/"}, {"POST", "/"}, {"GET", visitsAddress}} {
		asked(site, "192.0.2.1:9", safari, request[0], request[1])
	}
	asked(site, alice, safari, "GET", "/?de=not+a+mark")
	asked(site, alice, safari, "GET", "/?other=vaga-x")

	want := "day,from,pages,visitors\n" +
		day + ",,8,1\n" +
		day + ",vaga-x,2,1\n" +
		day + ",(robots),2,2\n"
	if day != today() {
		t.Skip("midnight in Brasília passed while the test ran")
	}

	// With the key, the counts, as the text of the file.
	told := asked(site, "192.0.2.1:9", "curl/8.4.0", "GET", visitsAddress, "Authorization", "Bearer "+theKey)
	if told.Code != http.StatusOK || told.Body.String() != want || told.Header().Get("Content-Type") != "text/csv; charset=utf-8" || told.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("with the key: status %d, %v\n%s\nwant:\n%s", told.Code, told.Header(), told.Body, want)
	}
	// Asking for the counts is no visit, and HEAD has the headers alone.
	if head := asked(site, "192.0.2.1:9", safari, "HEAD", visitsAddress, "Authorization", "Bearer "+theKey); head.Code != http.StatusOK || head.Header().Get("Content-Type") != "text/csv; charset=utf-8" {
		t.Errorf("HEAD with the key: status %d, %v", head.Code, head.Header())
	}
	if again := asked(site, "192.0.2.1:9", safari, "GET", visitsAddress, "Authorization", "Bearer "+theKey); again.Body.String() != want {
		t.Errorf("asked again:\n%s", again.Body)
	}

	// To anybody else the address is one that does not exist: the same
	// answer, to the byte and to the header, as for any such address.
	nothing := asked(site, "192.0.2.1:9", safari, "GET", "/nothing.csv")
	if nothing.Code != http.StatusNotFound {
		t.Fatalf("an address that does not exist: status %d", nothing.Code)
	}
	for name, headers := range map[string][]string{
		"no key":               nil,
		"a wrong key":          {"Authorization", "Bearer a-key-of-twenty-four-charz"},
		"a longer key":         {"Authorization", "Bearer " + theKey + "s"},
		"the start of the key": {"Authorization", "Bearer " + theKey[:20]},
		"an empty key":         {"Authorization", "Bearer "},
		"the key alone":        {"Authorization", theKey},
		"another scheme":       {"Authorization", "Basic " + theKey},
		"small letters":        {"Authorization", "bearer " + theKey},
		"the key in a cookie":  {"Cookie", "key=" + theKey},
	} {
		got := asked(site, "192.0.2.1:9", safari, "GET", visitsAddress, headers...)
		if got.Code != nothing.Code || got.Body.String() != nothing.Body.String() || len(got.Header()) != len(nothing.Header()) {
			t.Errorf("%s: status %d, %v, %q; an address that does not exist: %d, %v, %q", name, got.Code, got.Header(), got.Body, nothing.Code, nothing.Header(), nothing.Body)
		}
		for header, values := range nothing.Header() {
			if strings.Join(got.Header()[header], "|") != strings.Join(values, "|") {
				t.Errorf("%s: header %s is %q, and %q for an address that does not exist", name, header, got.Header()[header], values)
			}
		}
	}
	if got := asked(site, "192.0.2.1:9", safari, "GET", visitsAddress+"?key="+theKey); got.Code != http.StatusNotFound {
		t.Errorf("the key in the address: status %d", got.Code)
	}
	// Asked in a way it does not answer, the same, even with the key: an
	// answer saying which ways there are would tell that it exists.
	for _, method := range []string{"POST", "PUT", "DELETE", "OPTIONS"} {
		want := asked(site, "192.0.2.1:9", safari, method, "/nothing.csv")
		got := asked(site, "192.0.2.1:9", safari, method, visitsAddress, "Authorization", "Bearer "+theKey)
		if got.Code != want.Code || got.Body.String() != want.Body.String() || got.Header().Get("Allow") != "" || want.Code != http.StatusNotFound {
			t.Errorf("%s with the key: status %d, %v; an address that does not exist: %d", method, got.Code, got.Header(), want.Code)
		}
	}

	// The file has the same, once it is written.
	if err := seen.Flush(); err != nil {
		t.Fatal(err)
	}
	if content, err := os.ReadFile(path); err != nil || string(content) != want {
		t.Errorf("the file (%v):\n%s\nwant:\n%s", err, content, want)
	}
}

// With no key the visits are counted and told nowhere; not counted, there
// is nothing to tell.
func TestVisitsToldNowhere(t *testing.T) {
	site, seen, _ := counting(t, "")
	asked(site, "203.0.113.7:51324", safari, "GET", "/")
	for _, headers := range [][]string{nil, {"Authorization", "Bearer "}, {"Authorization", "Bearer " + theKey}} {
		if got := asked(site, "192.0.2.1:9", safari, "GET", visitsAddress, headers...); got.Code != http.StatusNotFound || got.Body.String() != "404 page not found\n" {
			t.Errorf("with no key in the server, sending %q: status %d, %q", headers, got.Code, got.Body)
		}
	}
	var counted bytes.Buffer
	if err := seen.Export(&counted); err != nil || counted.String() != "day,from,pages,visitors\n"+today()+",,1,1\n" {
		t.Errorf("counted (%v):\n%s", err, &counted)
	}

	plain := siteSeen(t, nil, "", api.Budget{}, nil, theKey)
	if got := asked(plain, "203.0.113.7:51324", safari, "GET", "/"); got.Code != http.StatusOK {
		t.Errorf("a page of a site that does not count: status %d", got.Code)
	}
	if got := asked(plain, "192.0.2.1:9", safari, "GET", visitsAddress, "Authorization", "Bearer "+theKey); got.Code != http.StatusNotFound {
		t.Errorf("the counts of a site that does not count: status %d", got.Code)
	}
}

// ran starts the program as started does, and returns its address with
// what stops it and waits for it to end.
func ran(t *testing.T, o options) (address string, stop func() error) {
	t.Helper()
	never := installer{pause: time.Hour, longest: time.Hour, run: func(context.Context, setup.Options) error {
		t.Error("a setup was started on a folder that is complete")
		return errors.New("no")
	}}
	ctx, cancel := context.WithCancel(context.Background())
	listening := make(chan net.Addr, 1)
	ended := make(chan error, 1)
	o.addr = "127.0.0.1:0"
	go func() { ended <- run(ctx, o, never, func(at, _ net.Addr) { listening <- at }) }()
	stopped := false
	stop = func() error {
		if stopped {
			return nil
		}
		stopped = true
		cancel()
		select {
		case err := <-ended:
			return err
		case <-time.After(5 * time.Second):
			t.Error("the server did not stop")
			return nil
		}
	}
	t.Cleanup(func() { stop() })
	select {
	case at := <-listening:
		return "http://" + at.String(), stop
	case err := <-ended:
		t.Fatalf("the server did not start: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("the server took no address")
	}
	return "", nil
}

// fetched asks an address of a running server with headers in pairs.
func fetched(t *testing.T, address string, headers ...string) (int, string) {
	t.Helper()
	request, err := http.NewRequest("GET", address, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		request.Header.Set(headers[i], headers[i+1])
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(response.Body)
	return response.StatusCode, string(body)
}

// The program: it counts in the data folder, tells who has the key it was
// started with, says what it does as it starts, and writes what is left as
// it stops.
func TestServerCountsVisits(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	if err := setup.Run(context.Background(), setup.Options{Dir: dataDir, Extract: extract(t), NoMap: true, Out: io.Discard}); err != nil {
		t.Fatal(err)
	}
	said := &bytes.Buffer{}
	log.SetOutput(io.MultiWriter(said, os.Stderr))
	defer log.SetOutput(os.Stderr)
	file := filepath.Join(dataDir, visits.File)
	day := today()

	address, stop := ran(t, options{dataDir: dataDir, countVisits: true, visitsKey: theKey})
	fetched(t, address+"/?de=vaga-x", "User-Agent", safari)
	fetched(t, address+"/jogo/", "User-Agent", safari)
	fetched(t, address+"/") // the name Go gives itself: a program
	want := "day,from,pages,visitors\n" + day + ",vaga-x,2,1\n" + day + ",(robots),1,1\n"
	if status, body := fetched(t, address+visitsAddress, "Authorization", "Bearer "+theKey); status != http.StatusOK || body != want {
		t.Errorf("with the key: status %d\n%s\nwant:\n%s", status, body, want)
	}
	if status, _ := fetched(t, address+visitsAddress); status != http.StatusNotFound {
		t.Errorf("with no key: status %d", status)
	}
	// The public list of the data folder does not have the file, written or not.
	if _, err := os.Stat(file); err == nil {
		t.Error("the file was written at once, not a moment later")
	}
	if line := "visits to the pages are counted in " + file + ", and told at /visitas.csv to who sends the key of VISITS_KEY"; !strings.Contains(said.String(), line) {
		t.Errorf("the log does not say %q:\n%s", line, said)
	}
	if strings.Contains(said.String(), theKey) {
		t.Error("the key is in the log")
	}
	// Stopped, it writes what it counted.
	if err := stop(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		t.Errorf("stopped with %v", err)
	}
	if content, err := os.ReadFile(file); err != nil || string(content) != want {
		t.Errorf("the file after the stop (%v):\n%s\nwant:\n%s", err, content, want)
	}
	if status, body := fetchedStorage(t, dataDir); status != http.StatusOK || strings.Contains(body, "visits") || strings.Contains(body, `"kind":"other"`) {
		t.Errorf("the public list of the data folder: status %d, %s", status, body)
	}

	// Started again with no key, it goes on from the file and tells nobody.
	said.Reset()
	address, stop = ran(t, options{dataDir: dataDir, countVisits: true})
	fetched(t, address+"/", "User-Agent", chrome)
	if status, _ := fetched(t, address+visitsAddress, "Authorization", "Bearer "+theKey); status != http.StatusNotFound {
		t.Errorf("started with no key, asked with one: status %d", status)
	}
	if line := "visits to the pages are counted in " + file + "; with no key in VISITS_KEY they are told nowhere else"; !strings.Contains(said.String(), line) {
		t.Errorf("the log does not say %q:\n%s", line, said)
	}
	stop()
	if content, _ := os.ReadFile(file); string(content) != "day,from,pages,visitors\n"+day+",,1,1\n"+day+",vaga-x,2,1\n"+day+",(robots),1,1\n" && day == today() {
		t.Errorf("the file after the second run:\n%s", content)
	}

	// Told not to count, it does not, and leaves the file as it is.
	said.Reset()
	before, _ := os.ReadFile(file)
	address, stop = ran(t, options{dataDir: dataDir, visitsKey: theKey})
	fetched(t, address+"/", "User-Agent", chrome)
	if status, _ := fetched(t, address+visitsAddress, "Authorization", "Bearer "+theKey); status != http.StatusNotFound {
		t.Errorf("not counting, asked with the key: status %d", status)
	}
	stop()
	if after, _ := os.ReadFile(file); !bytes.Equal(before, after) || !strings.Contains(said.String(), "visits to the pages are not counted") {
		t.Errorf("told not to count: the file changed, or the log does not say so:\n%s", said)
	}

	// A file it cannot read is left alone: the site goes up, says why it
	// does not count, and counts nothing.
	said.Reset()
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(file, 0o755); err != nil {
		t.Fatal(err)
	}
	address, stop = ran(t, options{dataDir: dataDir, countVisits: true, visitsKey: theKey})
	if status, _ := fetched(t, address+"/", "User-Agent", chrome); status != http.StatusOK {
		t.Errorf("the home page, with a file of visits that cannot be read: status %d", status)
	}
	if status, _ := fetched(t, address+visitsAddress, "Authorization", "Bearer "+theKey); status != http.StatusNotFound {
		t.Errorf("the counts, with a file that cannot be read: status %d", status)
	}
	stop()
	if info, err := os.Stat(file); err != nil || !info.IsDir() || !strings.Contains(said.String(), "visits to the pages are not counted: ") {
		t.Errorf("a file that cannot be read: it was touched, or the log does not say why nothing is counted:\n%s", said)
	}
}

// fetchedStorage starts the program on a folder, without counting, and
// returns what it tells of the files of the folder.
func fetchedStorage(t *testing.T, dataDir string) (int, string) {
	t.Helper()
	address, stop := ran(t, options{dataDir: dataDir})
	defer stop()
	return fetched(t, address+"/v1/metrics/storage")
}

// A key that is too short is said at once, before anything is served.
func TestShortKey(t *testing.T) {
	never := installer{pause: time.Hour, longest: time.Hour, run: func(context.Context, setup.Options) error {
		t.Error("a setup was started by a server that cannot run")
		return errors.New("no")
	}}
	empty := filepath.Join(t.TempDir(), "data")
	for _, key := range []string{"x", "fifteen-chars-0"} {
		// A server that went on would wait an hour for its setup: not this test.
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		err := run(ctx, options{dataDir: empty, addr: "127.0.0.1:0", countVisits: true, visitsKey: key}, never, func(net.Addr, net.Addr) { t.Error("an address was taken") })
		cancel()
		if err == nil || !strings.Contains(err.Error(), "VISITS_KEY") || !strings.Contains(err.Error(), "at least 16") || strings.Contains(err.Error(), key) {
			t.Errorf("with a key of %d characters: %v", len(key), err)
		}
	}
	if _, err := os.Stat(empty); err == nil {
		t.Error("the data folder was made by a server that cannot run")
	}
}
