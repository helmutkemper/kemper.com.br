package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"portfolio/internal/geo/setup"
)

// stopped returns the record of a setup that could not even begin: its data
// folder is inside a file. NoMap leaves the map out of its steps.
func stopped(t *testing.T, noMap bool) *setup.Progress {
	t.Helper()
	file := filepath.Join(t.TempDir(), "a-file")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	progress := &setup.Progress{}
	if err := setup.Run(context.Background(), setup.Options{Dir: filepath.Join(file, "data"), NoMap: noMap, Progress: progress}); err == nil {
		t.Fatal("a data folder inside a file was accepted")
	}
	return progress
}

// get asks the panel for an address and returns the status, the headers and the body.
func get(t *testing.T, p *panel, path string) (int, http.Header, string) {
	t.Helper()
	response, err := http.Get("http://" + p.listener.Addr().String() + path)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	return response.StatusCode, response.Header, string(body)
}

func TestPanel(t *testing.T) {
	p, err := openPanel("127.0.0.1:0", stopped(t, false))
	if err != nil {
		t.Fatal(err)
	}
	p.lastLook = 0 // the test looks, and does not come back
	defer p.close()

	// The page: at the address itself, and not to be kept by a browser,
	// because the home page of the site comes to the same address.
	status, header, body := get(t, p, "/")
	if status != http.StatusOK || header.Get("Content-Type") != "text/html; charset=utf-8" || header.Get("Cache-Control") != "no-store" ||
		header.Get("Content-Length") == "" || !strings.Contains(body, `<h1 class="whole">Instalação</h1>`) {
		t.Errorf("the page: status %d, headers %v", status, header)
	}

	// The steps, in the form of every endpoint, as the setup tells them.
	status, header, body = get(t, p, "/v1/setup/steps")
	var answer struct {
		Data []struct {
			Step     string `json:"step"`
			State    string `json:"state"`
			Started  string `json:"started"`
			Finished string `json:"finished"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(body), &answer); err != nil || status != http.StatusOK || header.Get("Content-Type") != "application/json; charset=utf-8" {
		t.Fatalf("the steps: status %d, %v: %s", status, err, body)
	}
	var said []string
	for _, step := range answer.Data {
		said = append(said, step.Step+":"+step.State)
	}
	if got := strings.Join(said, " "); got != "extract:failed stores:waiting index:waiting map:waiting" {
		t.Errorf("the steps: %s", got)
	}
	if first := answer.Data[0]; first.Finished == "" || !strings.HasSuffix(first.Finished, "Z") || first.Started != "" {
		t.Errorf("the step that failed before it started: %+v", first)
	}

	// Nothing else is here: not the pages of the site, not its files, not
	// its endpoints.
	for _, path := range []string{"/observabilidade/", "/painel/", "/assets/site.css", "/index.html", "/v1/dataset", "/v1/setup", "/favicon.ico"} {
		if status, _, _ := get(t, p, path); status != http.StatusNotFound {
			t.Errorf("GET %s: status %d, want 404", path, status)
		}
	}
	response, err := http.Post("http://"+p.listener.Addr().String()+"/", "text/plain", strings.NewReader("x"))
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("POST /: status %d, want 405", response.StatusCode)
	}
}

func TestPanelWithoutTheMap(t *testing.T) {
	p, err := openPanel("127.0.0.1:0", stopped(t, true))
	if err != nil {
		t.Fatal(err)
	}
	p.lastLook = 0
	defer p.close()
	if _, _, body := get(t, p, "/v1/setup/steps"); strings.Count(body, `"step":`) != 3 || strings.Contains(body, `"map"`) {
		t.Errorf("a setup without the map: %s", body)
	}
}

// TestPage ties the page to what the program answers: a row for every step,
// words for every state, and no address but the two it may ask.
func TestPage(t *testing.T) {
	text := string(page)
	for _, step := range []string{setup.StepExtract, setup.StepStores, setup.StepIndex, setup.StepMap} {
		if strings.Count(text, `data-step="`+step+`"`) != 1 {
			t.Errorf("the page has no row, or more than one, for the step %q", step)
		}
	}
	if strings.Count(text, "data-step=") != 4 {
		t.Error("the page has rows for steps the setup does not have")
	}
	for _, state := range []string{setup.Running, setup.Done, setup.Skipped, setup.Failed} {
		if !strings.Contains(text, "case '"+state+"':") {
			t.Errorf("the page has no words for the state %q", state)
		}
	}
	if !strings.Contains(text, `class="`+setup.Waiting+`"`) {
		t.Errorf("the rows of the page do not start as %q", setup.Waiting)
	}
	if strings.Count(text, "fetch(") != 2 || !strings.Contains(text, "const address = '/v1/setup/steps';") || !strings.Contains(text, "const siteAddress = '/v1/dataset';") {
		t.Error("the page asks for something other than the steps and, to know whether the site is up, its dataset")
	}
	// Nothing from anywhere else: no stylesheet, script, typeface or picture
	// by address. The one address in the page is the name of the SVG format,
	// inside the icon, which nobody fetches.
	outside := strings.ReplaceAll(text, "xmlns='http://www.w3.org/2000/svg'", "")
	for _, sign := range []string{"http://", "https://", "//cdn", "src=", `rel="stylesheet"`, "@import", "url("} {
		if strings.Contains(outside, sign) {
			t.Errorf("the page fetches something: %q", sign)
		}
	}
	if !strings.Contains(text, `<html lang="pt-BR">`) {
		t.Error("the page does not say it is in Portuguese")
	}
}

func TestPanelWhere(t *testing.T) {
	for asked, want := range map[string]string{
		"127.0.0.1:0": "127.0.0.1:",
		":0":          "localhost:",
		"0.0.0.0:0":   "localhost:",
		"localhost:0": "localhost:",
	} {
		p, err := openPanel(asked, nil)
		if err != nil {
			t.Fatalf("%s: %v", asked, err)
		}
		if got := p.where(); !strings.HasPrefix(got, want) || strings.HasSuffix(got, ":0") {
			t.Errorf("listening at %s: to be opened at %s, want %s and the port", asked, got, want)
		}
		p.close()
	}
	// An address somebody already has is refused, and at once.
	first, err := openPanel("127.0.0.1:0", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer first.close()
	if second, err := openPanel(first.listener.Addr().String(), nil); err == nil {
		second.close()
		t.Error("the same address was taken twice")
	}
}

// refused says whether nobody answers at the address of a panel any more.
func refused(p *panel) bool {
	client := http.Client{Timeout: time.Second}
	response, err := client.Get("http://" + p.listener.Addr().String() + "/")
	if err == nil {
		response.Body.Close()
	}
	return err != nil
}

func TestPanelClose(t *testing.T) {
	open := func() *panel {
		t.Helper()
		p, err := openPanel("127.0.0.1:0", nil)
		if err != nil {
			t.Fatal(err)
		}
		p.lastLook = 600 * time.Millisecond
		return p
	}
	timed := func(p *panel) time.Duration {
		started := time.Now()
		p.close()
		return time.Since(started)
	}

	// Nobody looked: the address is given up at once.
	p := open()
	if took := timed(p); took > 300*time.Millisecond || !refused(p) {
		t.Errorf("nobody looking: closed in %s, still answering: %v", took, !refused(p))
	}

	// Somebody asked for the page only, which is not looking at the steps.
	p = open()
	get(t, p, "/")
	if took := timed(p); took > 300*time.Millisecond {
		t.Errorf("only the page asked for: closed in %s", took)
	}

	// Somebody looked a moment ago and looks again: the end waits for that
	// look, answers it, and then gives the address up.
	p = open()
	p.lastLook = 5 * time.Second
	get(t, p, "/v1/setup/steps")
	seen := make(chan int, 1)
	go func() {
		// Not get: a test may fail only from its own goroutine.
		time.Sleep(200 * time.Millisecond)
		status := 0
		if response, err := http.Get("http://" + p.listener.Addr().String() + "/v1/setup/steps"); err == nil {
			response.Body.Close()
			status = response.StatusCode
		}
		seen <- status
	}()
	took := timed(p)
	if status := <-seen; status != http.StatusOK || took < 150*time.Millisecond || took > 2*time.Second || !refused(p) {
		t.Errorf("somebody looking: the last look got status %d, closed in %s, still answering: %v", status, took, !refused(p))
	}

	// Somebody looked a moment ago and does not come back: the wait has an end.
	p = open()
	get(t, p, "/v1/setup/steps")
	if took := timed(p); took < 500*time.Millisecond || took > 2*time.Second || !refused(p) {
		t.Errorf("somebody who went away: closed in %s, still answering: %v", took, !refused(p))
	}

	// Somebody looked long ago: not looking any more.
	p = open()
	get(t, p, "/v1/setup/steps")
	p.asked.Store(time.Now().Add(-time.Minute).UnixNano())
	if took := timed(p); took > 300*time.Millisecond {
		t.Errorf("a look of a minute ago: closed in %s", took)
	}

	// A look that began before the end does not count as having seen it.
	p = open()
	get(t, p, "/v1/setup/steps")
	if took := timed(p); took < 500*time.Millisecond {
		t.Errorf("a look from before the end was taken for one after it: closed in %s", took)
	}
}
