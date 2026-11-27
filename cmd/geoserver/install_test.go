package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"portfolio/internal/geo/pbf/pbftest"
	"portfolio/internal/geo/setup"
)

// extract writes an OpenStreetMap extract with a street, a cash machine and a
// bus stop to a file, and returns where it is.
func extract(t *testing.T) string {
	t.Helper()
	nodes := []pbftest.Node{
		{ID: 1, LatE7: -300_000_000, LonE7: -512_000_000},
		{ID: 2, LatE7: -300_000_000, LonE7: -511_940_000},
		{ID: 3, LatE7: -300_001_000, LonE7: -512_000_000, Tags: [][2]string{{"amenity", "atm"}}},
		{ID: 4, LatE7: -300_000_500, LonE7: -511_999_000, Tags: [][2]string{{"highway", "bus_stop"}, {"name", "Parada"}}},
	}
	ways := []pbftest.Way{{ID: 10, Refs: []int64{1, 2}, Tags: [][2]string{{"highway", "residential"}, {"name", "Rua Um"}}}}
	file, err := pbftest.EncodeBytes(nodes, pbftest.Options{Dense: true, Sorted: true, Ways: ways})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "town.osm.pbf")
	if err := os.WriteFile(path, file, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// started runs the server as the program does, on a port of the system's
// choosing, and returns its address. The server is stopped when the test
// ends; done tells why run returned.
func started(t *testing.T, o options, fills installer) (address string, done <-chan error) {
	t.Helper()
	address, _, done = startedBoth(t, o, fills)
	return address, done
}

// startedBoth is started for a server that may have a certificate: besides
// the address without HTTPS it returns the machine and port taken for
// HTTPS, as 127.0.0.1:port, which is empty when there is no certificate.
func startedBoth(t *testing.T, o options, fills installer) (address, overTLS string, done <-chan error) {
	t.Helper()
	ctx, stop := context.WithCancel(context.Background())
	listening := make(chan [2]net.Addr, 1)
	ended := make(chan error, 1)
	o.addr = "127.0.0.1:0"
	if o.tlsCert != "" {
		o.httpsAddr = "127.0.0.1:0"
	}
	go func() {
		ended <- run(ctx, o, fills, func(plain, secure net.Addr) { listening <- [2]net.Addr{plain, secure} })
	}()
	t.Cleanup(func() {
		stop()
		select {
		case <-ended:
		case <-time.After(5 * time.Second):
			t.Error("the server did not stop")
		}
	})
	select {
	case at := <-listening:
		if at[1] != nil {
			overTLS = at[1].String()
		}
		return "http://" + at[0].String(), overTLS, ended
	case err := <-ended:
		t.Fatalf("the server did not start: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("the server took no address")
	}
	return "", "", nil
}

// fetch asks a running server and returns the status, the headers and the body.
func fetch(t *testing.T, method, address string) (int, http.Header, string) {
	t.Helper()
	request, err := http.NewRequest(method, address, nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("%s %s: %v", method, address, err)
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(response.Body)
	return response.StatusCode, response.Header, string(body)
}

// until asks for an address until it answers with the status, and fails the
// test when that takes more than a few seconds.
func until(t *testing.T, address string, status int) string {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if got, _, body := fetch(t, "GET", address); got == status {
			return body
		}
	}
	got, _, body := fetch(t, "GET", address)
	t.Fatalf("GET %s never answered %d; now %d: %s", address, status, got, body)
	return ""
}

// stepsOf reads the steps as "extract:done stores:running".
func stepsOf(t *testing.T, body string) string {
	t.Helper()
	var answer struct {
		Data []struct{ Step, State string }
	}
	if err := json.Unmarshal([]byte(body), &answer); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	var words []string
	for _, step := range answer.Data {
		words = append(words, step.Step+":"+step.State)
	}
	return strings.Join(words, " ")
}

func TestGate(t *testing.T) {
	says := func(text string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, text) })
	}
	ask := func(g *gate) string {
		answer := httptest.NewRecorder()
		g.ServeHTTP(answer, httptest.NewRequest("GET", "/", nil))
		return answer.Body.String()
	}
	g := &gate{}
	g.set(says("setting up"))
	if got := ask(g); got != "setting up" {
		t.Errorf("first: %q", got)
	}
	g.set(says("the site"))
	if got := ask(g); got != "the site" {
		t.Errorf("after the change: %q", got)
	}
}

// setupTitle is in the page of the setup and in no other.
const setupTitle = `<h1 class="whole">Instalação</h1>`

// TestBlocked is about a page of the site as it is shown while the site is
// set up: all of it but its scripts, and the window of the setup at the end.
func TestBlocked(t *testing.T) {
	for name, page := range map[string][]byte{"home": homePage, "panel": panelPage, "observability": observabilityPage} {
		before := bytes.Clone(page)
		shown := string(blocked(page))
		if !bytes.Equal(page, before) {
			t.Errorf("%s: the page itself was changed", name)
		}
		if !strings.Contains(string(page), "<script") {
			t.Fatalf("%s: the page has no script: this test is about taking them out", name)
		}
		// The only script left is the one of the window, and the window is
		// the last thing of the body.
		window := strings.Index(shown, string(popup))
		if window < 0 || strings.Count(shown, "<script") != 1 || strings.Index(shown, "<script") < window ||
			strings.TrimSpace(shown[window+len(popup):]) != "</body>\n</html>" {
			t.Errorf("%s: the window is not the last thing of the body, or a script of the page is left:\n%s", name, shown[max(0, len(shown)-len(popup)-400):])
		}
		// Nothing of what the scripts were told by the server is left, and
		// what the page looks like is: its stylesheets, its title, its top.
		for _, gone := range []string{styleMark, onlineMark, "'use strict'"} {
			if strings.Contains(shown[:window], gone) {
				t.Errorf("%s: %s is left in the page", name, gone)
			}
		}
		without := scripts.ReplaceAllString(string(page), "")
		if shown[:window]+shown[window+len(popup):] != without || !strings.Contains(shown, "<title>") || !strings.Contains(shown, `class="masthead"`) ||
			!(strings.Contains(shown, `rel="stylesheet"`) || strings.Contains(shown, "<style>")) {
			t.Errorf("%s: the page under the window is not the page without its scripts", name)
		}
	}

	// Scripts written in other ways, and a page with no end of body.
	got := string(blocked([]byte("<p>a</p><SCRIPT src=x></SCRIPT>\n<script>\nif (a < b) c();\n</script><p>b</p>")))
	if want := "<p>a</p><p>b</p>" + string(popup); got != want {
		t.Errorf("a page with no end of body: %q", got)
	}
}

func TestInstalling(t *testing.T) {
	site := installing(&setup.Progress{})
	ask := func(method, address string) *httptest.ResponseRecorder {
		answer := httptest.NewRecorder()
		site.ServeHTTP(answer, httptest.NewRequest(method, address, nil))
		return answer
	}

	// A page of the site is shown at its address, with nothing to do in it,
	// under the window of the setup, and says that this is not the site: 503,
	// when to come back, and not to be kept.
	for address, has := range map[string]string{
		"/":                            `<h2>Demonstrações</h2>`,
		"/painel/":                     `<h1>Painel da API</h1>`,
		"/painel/pontos-de-interesse/": `<h1>Painel da API</h1>`,
		"/painel/onibus/":              `<div id="map"></div>`,
		"/painel/malha/":               `<h1>Painel da API</h1>`,
		"/painel/construcoes/":         `<h1>Painel da API</h1>`,
		"/jogo/":                       `<h1>Dirigir pelo mapa</h1>`,
		"/observabilidade/":            `<h1>Observabilidade</h1>`,
	} {
		answer := ask("GET", address)
		body := answer.Body.String()
		if answer.Code != http.StatusServiceUnavailable || answer.Header().Get("Retry-After") != "10" || answer.Header().Get("Cache-Control") != "no-store" ||
			answer.Header().Get("Content-Type") != "text/html; charset=utf-8" {
			t.Errorf("GET %s: status %d, headers %v", address, answer.Code, answer.Header())
		}
		if !strings.Contains(body, has) || !strings.Contains(body, `<dialog id="installing-popup"`) || !strings.Contains(body, `<iframe src="/instalacao/"`) ||
			strings.Count(body, "<script") != 1 || strings.Contains(body, setupTitle) {
			t.Errorf("GET %s: not the page under the window of the setup, with no script but the one of the window:\n%s", address, body)
		}
	}
	// The page the window shows, at its own address: there is such a page.
	if answer := ask("GET", "/instalacao/"); answer.Code != http.StatusOK || answer.Header().Get("Cache-Control") != "no-store" || answer.Header().Get("Retry-After") != "" ||
		answer.Header().Get("Content-Type") != "text/html; charset=utf-8" || !strings.Contains(answer.Body.String(), setupTitle) {
		t.Errorf("GET /instalacao/: status %d, headers %v", answer.Code, answer.Header())
	}
	// What the pages are made of comes as it does from the site.
	if answer := ask("GET", "/assets/site.css"); answer.Code != http.StatusOK || !strings.HasPrefix(answer.Header().Get("Content-Type"), "text/css") ||
		answer.Header().Get("ETag") == "" || answer.Header().Get("Cache-Control") != "no-cache" || !strings.Contains(answer.Body.String(), "--paper") {
		t.Errorf("GET /assets/site.css: status %d, headers %v", answer.Code, answer.Header())
	}
	if answer := ask("GET", "/assets/no-such-file.css"); answer.Code != http.StatusNotFound {
		t.Errorf("GET of a file that is not bundled: status %d", answer.Code)
	}
	// An address written without its last slash is sent to the one with it,
	// as the site does, and for good: whatever the version of Go the program
	// was built with would say by itself.
	for _, address := range append(append([]string{}, panelPages...), observabilityAddress, gameAddress, installAddress) {
		short := strings.TrimSuffix(address, "/")
		if answer := ask("GET", short); answer.Code != http.StatusMovedPermanently || answer.Header().Get("Location") != address {
			t.Errorf("GET %s: status %d, headers %v", short, answer.Code, answer.Header())
		}
	}
	// Any other address shows the page of the setup alone, and is not the
	// site either.
	for _, address := range []string{"/anything/else?x=1", "/style.json", "/tiles/14/5860/9611.mvt", "/instalacao/outra"} {
		answer := ask("GET", address)
		if answer.Code != http.StatusServiceUnavailable || answer.Header().Get("Retry-After") != "10" || answer.Header().Get("Cache-Control") != "no-store" ||
			answer.Header().Get("Content-Type") != "text/html; charset=utf-8" || !strings.Contains(answer.Body.String(), setupTitle) || strings.Contains(answer.Body.String(), "installing-popup") {
			t.Errorf("GET %s: status %d, headers %v", address, answer.Code, answer.Header())
		}
	}
	if answer := ask("HEAD", "/"); answer.Code != http.StatusServiceUnavailable || answer.Header().Get("Content-Length") == "" {
		t.Errorf("HEAD /: status %d, headers %v", answer.Code, answer.Header())
	}
	for _, address := range []string{"/", "/painel/rota/", "/instalacao/", "/qualquer"} {
		if answer := ask("POST", address); answer.Code != http.StatusServiceUnavailable || strings.Contains(answer.Body.String(), "<html") || answer.Header().Get("Retry-After") != "10" {
			t.Errorf("POST %s: status %d, %q", address, answer.Code, answer.Body)
		}
	}

	// The steps are told; every other question is answered "not yet", in
	// the form of every answer.
	if answer := ask("GET", "/v1/setup/steps"); answer.Code != http.StatusOK || answer.Body.String() != `{"meta":{},"data":[]}` {
		t.Errorf("the steps: status %d, %s", answer.Code, answer.Body)
	}
	for _, request := range [][2]string{{"GET", "/v1/dataset"}, {"GET", "/v1/categories"}, {"POST", "/v1/corridors"}, {"GET", "/v1/metrics/requests"}, {"GET", "/v1/no/such/thing"}, {"GET", "/v1/"}} {
		answer := ask(request[0], request[1])
		var body struct {
			Meta struct {
				Error struct{ Code, Message string }
			}
			Data []any
		}
		if err := json.Unmarshal(answer.Body.Bytes(), &body); err != nil || answer.Code != http.StatusServiceUnavailable || body.Meta.Error.Code != "installing" ||
			!strings.Contains(body.Meta.Error.Message, "/v1/setup/steps") || body.Data == nil || len(body.Data) != 0 ||
			answer.Header().Get("Retry-After") != "10" || answer.Header().Get("Content-Type") != "application/json; charset=utf-8" {
			t.Errorf("%s %s: status %d, headers %v, %s", request[0], request[1], answer.Code, answer.Header(), answer.Body)
		}
	}
}

// TestServerFillsItsFolder starts the server on a folder that does not exist
// and sees it answer at once, set the folder up, and become the site with no
// restart. The setup is the real one, from an extract in a file.
func TestServerFillsItsFolder(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	goOn := make(chan struct{})
	var attempts atomic.Int32
	held := installer{pause: time.Hour, longest: time.Hour, run: func(ctx context.Context, o setup.Options) error {
		attempts.Add(1)
		<-goOn // the test looks at the server before anything is built
		if o.Dir != dataDir || !o.NoMap || o.Progress == nil {
			t.Errorf("the setup was asked for %+v", o)
		}
		return setup.Run(ctx, o)
	}}
	address, done := started(t, options{dataDir: dataDir, extract: extract(t), noMap: true}, held)

	// Not the site yet: its pages under the window of the setup, the page of
	// the setup at its address, and "not yet" to the questions.
	for _, page := range []string{"/", "/painel/pontos-de-interesse/", "/observabilidade/"} {
		if status, header, body := fetch(t, "GET", address+page); status != http.StatusServiceUnavailable || !strings.Contains(body, "installing-popup") || header.Get("Cache-Control") != "no-store" {
			t.Errorf("GET %s while setting up: status %d", page, status)
		}
	}
	if status, _, body := fetch(t, "GET", address+"/instalacao/"); status != http.StatusOK || !strings.Contains(body, setupTitle) {
		t.Errorf("the page of the setup while setting up: status %d", status)
	}
	if status, _, body := fetch(t, "GET", address+"/v1/dataset"); status != http.StatusServiceUnavailable || !strings.Contains(body, `"code":"installing"`) {
		t.Errorf("a question while setting up: status %d, %s", status, body)
	}
	if status, _, _ := fetch(t, "GET", address+"/v1/setup/steps"); status != http.StatusOK {
		t.Errorf("the steps while setting up: status %d", status)
	}

	close(goOn)
	// The site, at the same address, from the same program.
	dataset := until(t, address+"/v1/dataset", http.StatusOK)
	if !strings.Contains(dataset, `"source":"town.osm.pbf"`) || !strings.Contains(dataset, `"nodes":4,"ways":1`) {
		t.Errorf("the site holds %s", dataset)
	}
	if status, _, body := fetch(t, "GET", address+"/"); status != http.StatusOK || strings.Contains(body, "installing-popup") || !strings.Contains(body, "Demonstrações") || !strings.Contains(body, "<script") {
		t.Errorf("the home page after the setup: status %d", status)
	}
	if status, _, body := fetch(t, "GET", address+"/painel/pontos-de-interesse/"); status != http.StatusOK || strings.Contains(body, "installing-popup") || !strings.Contains(body, "<script") {
		t.Errorf("the panel after the setup: status %d", status)
	}
	// The page of the setup was of the setup: the site has none.
	if status, _, _ := fetch(t, "GET", address+"/instalacao/"); status != http.StatusNotFound {
		t.Errorf("the page of the setup after the setup: status %d", status)
	}
	if status, _, body := fetch(t, "GET", address+"/v1/places/nearby?lat=-30&lon=-51.2&categories=atm"); status != http.StatusOK || !strings.Contains(body, `"category":"atm"`) {
		t.Errorf("a question after the setup: status %d, %s", status, body)
	}
	// The steps are of the setup, which is over: the site has no such endpoint,
	// and that is how an open page of the setup learns that the site is there.
	if status, _, body := fetch(t, "GET", address+"/v1/setup/steps"); status != http.StatusNotFound || !strings.Contains(body, `"code":"not_found"`) {
		t.Errorf("the steps after the setup: status %d, %s", status, body)
	}
	if attempts.Load() != 1 {
		t.Errorf("%d attempts for a setup that went well", attempts.Load())
	}
	select {
	case err := <-done:
		t.Fatalf("the server stopped: %v", err)
	default:
	}
}

// TestServerTriesAgain has a setup fail for lack of its extract, sees the
// step marked while the server waits, and sees the next attempt go through
// once the extract is there.
func TestServerTriesAgain(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	source := extract(t)
	missing := filepath.Join(t.TempDir(), "not-yet.osm.pbf")
	var attempts atomic.Int32
	impatient := installer{pause: 30 * time.Millisecond, longest: 50 * time.Millisecond, run: func(ctx context.Context, o setup.Options) error {
		attempts.Add(1)
		return setup.Run(ctx, o)
	}}
	address, _ := started(t, options{dataDir: dataDir, extract: missing, noMap: true}, impatient)

	// It fails, says where, and stays up.
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		_, _, body := fetch(t, "GET", address+"/v1/setup/steps")
		if steps := stepsOf(t, body); strings.HasSuffix(steps, "stores:waiting index:waiting") && strings.Contains(steps, "failed") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no failed step was told: %s", body)
		}
	}
	if status, _, _ := fetch(t, "GET", address+"/"); status != http.StatusServiceUnavailable {
		t.Errorf("the page after a failed attempt: status %d", status)
	}
	for attempts.Load() < 3 {
		time.Sleep(5 * time.Millisecond) // it goes on trying
	}

	// What was missing arrives: an attempt after that goes through.
	content, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(missing, content, 0o644); err != nil {
		t.Fatal(err)
	}
	if dataset := until(t, address+"/v1/dataset", http.StatusOK); !strings.Contains(dataset, `"nodes":4`) {
		t.Errorf("the site holds %s", dataset)
	}
}

// TestWaits is about how long the server waits after each attempt of a setup
// that failed. A download that arrived damaged costs the whole download to
// try again: those wait apart from the other failures, and much longer.
func TestWaits(t *testing.T) {
	damaged := fmt.Errorf("setting up: %w", setup.ErrDamaged)
	other := errors.New("no route to host")
	minutes := func(of installer, failures ...error) string {
		waiting := waits{of: of}
		told := []string{}
		for _, failure := range failures {
			told = append(told, strconv.FormatFloat(waiting.after(failure).Minutes(), 'f', -1, 64))
		}
		return strings.Join(told, " ")
	}
	repeat := func(failure error, times int) []error {
		failures := make([]error, times)
		for i := range failures {
			failures[i] = failure
		}
		return failures
	}

	// The server left alone. A failure that is not a download thrown away:
	// as it always was, a quarter of an hour at most.
	if got, want := minutes(patient, repeat(other, 7)...), "1 2 4 8 15 15 15"; got != want {
		t.Errorf("after failures that cost little: %s, want %s", got, want)
	}
	// Downloads that arrive damaged, one after the other: the first is
	// tried again after a minute, and the wait doubles up to an hour.
	if got, want := minutes(patient, repeat(damaged, 10)...), "1 2 4 8 16 32 60 60 60 60"; got != want {
		t.Errorf("after downloads that arrived damaged: %s, want %s", got, want)
	}
	// Each kind counts its own: a network that fails in between does not
	// make the next download come sooner, nor the other way round.
	mixed := []error{other, damaged, other, damaged, damaged, other, other, other, damaged, other}
	if got, want := minutes(patient, mixed...), "1 1 2 2 4 4 8 15 8 15"; got != want {
		t.Errorf("after failures of the two kinds: %s, want %s", got, want)
	}
	// What the comment of the waits promises: when every download arrives
	// damaged, seven are made in the first hour (the first, and one after
	// each of six waits, the last of them three minutes past the hour), then
	// one an hour: under thirty in a day.
	waiting, sum := waits{of: patient}, time.Duration(0)
	for n := 0; n < 6; n++ {
		sum += waiting.after(damaged)
	}
	next := waiting.after(damaged)
	if inADay := 7 + int((24*time.Hour-sum)/next); sum != 63*time.Minute || next != time.Hour || inADay != 29 {
		t.Errorf("six waits take %s, the next is %s, and a day has %d downloads", sum, next, inADay)
	}

	// Other waits, as a test or another machine may have: the same rule, and
	// a first pause that is already more than the most is the most.
	quick := installer{pause: 30 * time.Millisecond, longest: 50 * time.Millisecond, longestDamaged: 100 * time.Millisecond}
	if got, want := minutes(quick, damaged, other, damaged, other, damaged, damaged, other), "0.0005 0.0005 0.001 0.0008333333333333334 0.0016666666666666668 0.0016666666666666668 0.0008333333333333334"; got != want {
		t.Errorf("with other waits: %s, want %s", got, want)
	}
	if got := (&waits{of: installer{pause: time.Hour, longest: time.Minute, longestDamaged: time.Minute}}).after(damaged); got != time.Minute {
		t.Errorf("a first pause above the most: %s", got)
	}
}

// TestServerWaitsLongerForDownloads is the server itself after a download
// that arrived damaged: it says so, stays up, and tries again.
func TestServerWaitsLongerForDownloads(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	source := extract(t)
	said := &bytes.Buffer{}
	log.SetOutput(io.MultiWriter(said, os.Stderr))
	defer log.SetOutput(os.Stderr)
	var at []time.Time // when each attempt began; only the one goroutine of the setup writes it
	done := make(chan struct{})
	slow := installer{pause: 10 * time.Millisecond, longest: 10 * time.Millisecond, longestDamaged: 100 * time.Millisecond, run: func(ctx context.Context, o setup.Options) error {
		at = append(at, time.Now())
		if len(at) <= 6 {
			return fmt.Errorf("%w", setup.ErrDamaged) // as from a download whose MD5 is another
		}
		defer close(done)
		return setup.Run(ctx, o)
	}}
	address, _ := started(t, options{dataDir: dataDir, extract: source, noMap: true}, slow)
	if dataset := until(t, address+"/v1/dataset", http.StatusOK); !strings.Contains(dataset, `"nodes":4`) {
		t.Errorf("the site holds %s", dataset)
	}
	<-done
	// Six downloads thrown away: each wait is twice the one before, up to
	// the most, and the server does wait that long before it tries again.
	waited := []time.Duration{10, 20, 40, 80, 100, 100}
	if len(at) != len(waited)+1 {
		t.Fatalf("%d attempts", len(at))
	}
	for n, want := range waited {
		if gap := at[n+1].Sub(at[n]); gap < want*time.Millisecond {
			t.Errorf("attempt %d came %s after the one before: less than %d ms", n+2, gap, want)
		}
	}
	for _, line := range []string{
		"trying again in 10ms: downloads that arrived damaged so far, 1, and each one doubles this wait, up to 100ms; what is done stays done",
		"trying again in 80ms: downloads that arrived damaged so far, 4,",
		"trying again in 100ms: downloads that arrived damaged so far, 6,",
	} {
		if !strings.Contains(said.String(), line) {
			t.Errorf("the log does not say %q:\n%s", line, said)
		}
	}
}

// TestServerWithItsFolderReady is the server as it always was: a folder
// that is complete is served at once, and nothing is set up.
func TestServerWithItsFolderReady(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	if err := setup.Run(context.Background(), setup.Options{Dir: dataDir, Extract: extract(t), NoMap: true, Out: io.Discard}); err != nil {
		t.Fatal(err)
	}
	never := installer{pause: time.Hour, longest: time.Hour, run: func(context.Context, setup.Options) error {
		t.Error("a setup was started on a folder that is complete")
		return errors.New("no")
	}}
	address, _ := started(t, options{dataDir: dataDir}, never)
	if status, _, body := fetch(t, "GET", address+"/v1/dataset"); status != http.StatusOK || !strings.Contains(body, `"nodes":4`) {
		t.Errorf("the first request: status %d, %s", status, body)
	}
	if status, _, body := fetch(t, "GET", address+"/"); status != http.StatusOK || !strings.Contains(body, "Demonstrações") {
		t.Errorf("the home page: status %d", status)
	}
}

func TestServerStopsBeforeSettingUp(t *testing.T) {
	never := installer{pause: time.Hour, longest: time.Hour, run: func(context.Context, setup.Options) error {
		t.Error("a setup was started by a server that cannot run")
		return errors.New("no")
	}}
	empty := filepath.Join(t.TempDir(), "data")

	// An address somebody has.
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	if err := run(context.Background(), options{dataDir: empty, addr: taken.Addr().String()}, never, nil); err == nil {
		t.Errorf("an address that is taken: %v", err)
	}
	// A file of tiles that is named and is not there.
	if err := run(context.Background(), options{dataDir: empty, addr: "127.0.0.1:0", tilesPath: filepath.Join(empty, "no.pmtiles")}, never, nil); err == nil || !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a file of tiles that is not there: %v", err)
	}
	// An address of tiles on the internet that is not one.
	if err := run(context.Background(), options{dataDir: empty, addr: "127.0.0.1:0", tilesOnline: "not an address"}, never, nil); err == nil {
		t.Error("a bad -tiles-online was accepted")
	}
	if _, err := os.Stat(empty); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the data folder was made: %v", err)
	}
}

// TestSetupOptionsOfTheServer sees what the server asks of a setup: what the
// command line said, and no map cut when none is wanted or one is given as a
// file from elsewhere.
func TestSetupOptionsOfTheServer(t *testing.T) {
	var asked []setup.Options
	once := installer{pause: time.Millisecond, longest: time.Millisecond, run: func(_ context.Context, o setup.Options) error {
		asked = append(asked, o)
		return nil
	}}
	stopped := make(chan error)
	for _, o := range []options{
		{dataDir: "d", extract: "e.osm.pbf", bbox: "1,2,3,4", mapSource: "https://maps.example"},
		{dataDir: "d", noMap: true, keepExtract: true},
		{dataDir: "d", tilesPath: "elsewhere.pmtiles"},
	} {
		if err := once.fill(context.Background(), o, &setup.Progress{}, stopped); err != nil {
			t.Fatal(err)
		}
	}
	if len(asked) != 3 || asked[0].Dir != "d" || asked[0].Extract != "e.osm.pbf" || asked[0].Map.Box != "1,2,3,4" || asked[0].Map.Source != "https://maps.example" ||
		asked[0].NoMap || asked[0].Progress == nil || asked[0].Out == nil || len(asked[0].Search) == 0 {
		t.Errorf("a setup with everything said: %+v", asked)
	}
	if !asked[1].NoMap || !asked[2].NoMap {
		t.Errorf("no map asked for, or a map given as a file: NoMap %v and %v", asked[1].NoMap, asked[2].NoMap)
	}
	if asked[0].KeepExtract || !asked[1].KeepExtract || asked[2].KeepExtract {
		t.Errorf("the extract is kept only when that is asked: %v, %v, %v", asked[0].KeepExtract, asked[1].KeepExtract, asked[2].KeepExtract)
	}
}
