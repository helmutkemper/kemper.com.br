package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSetupSteps(t *testing.T) {
	// Recife is three hours behind UTC: the answer has to say UTC.
	recife := time.FixedZone("-03", -3*3600)
	began := time.Date(2026, 11, 18, 15, 26, 38, 500_000_000, recife)
	now := []Step{
		{Name: "extract", State: "done", Started: began, Finished: began.Add(90 * time.Second), BytesDone: 2_000, BytesTotal: 2_000},
		{Name: "stores", State: "running", Started: began.Add(91 * time.Second), BytesDone: 500, BytesTotal: 2_000},
		{Name: "index", State: "waiting"},
		{Name: "map", State: "skipped"},
	}
	asked := 0
	mux := http.NewServeMux()
	RegisterSetup(mux, func() []Step { asked++; return now })

	get := func(method, address string) *httptest.ResponseRecorder {
		answer := httptest.NewRecorder()
		mux.ServeHTTP(answer, httptest.NewRequest(method, address, nil))
		return answer
	}

	answer := get(http.MethodGet, "/v1/setup/steps")
	if answer.Code != http.StatusOK || answer.Header().Get("Content-Type") != "application/json; charset=utf-8" ||
		answer.Header().Get("Cache-Control") != "no-store" || !strings.HasPrefix(answer.Header().Get("Server-Timing"), "app;dur=") {
		t.Fatalf("status %d, headers %v", answer.Code, answer.Header())
	}
	// The text itself: every key there, in this order, empty where there is nothing to say.
	want := `{"meta":{},"data":[` +
		`{"step":"extract","state":"done","started":"2026-11-18T18:26:38Z","finished":"2026-11-18T18:28:08Z","bytesDone":2000,"bytesTotal":2000},` +
		`{"step":"stores","state":"running","started":"2026-11-18T18:28:09Z","finished":"","bytesDone":500,"bytesTotal":2000},` +
		`{"step":"index","state":"waiting","started":"","finished":"","bytesDone":0,"bytesTotal":0},` +
		`{"step":"map","state":"skipped","started":"","finished":"","bytesDone":0,"bytesTotal":0}]}`
	if got := answer.Body.String(); got != want {
		t.Errorf("answer:\n%s\nwant:\n%s", got, want)
	}

	// Asked again, it tells what is true then.
	now[1].BytesDone = 1_500
	var later struct {
		Data []struct {
			Step      string `json:"step"`
			BytesDone int64  `json:"bytesDone"`
		} `json:"data"`
	}
	if err := json.Unmarshal(get(http.MethodGet, "/v1/setup/steps").Body.Bytes(), &later); err != nil || len(later.Data) != 4 || later.Data[1].BytesDone != 1_500 {
		t.Errorf("asked again: %v, %+v", err, later.Data)
	}
	if asked != 2 {
		t.Errorf("the steps were asked for %d times in 2 requests", asked)
	}

	// Before the setup has said which steps it has: a list with nothing in it.
	now = nil
	if got := get(http.MethodGet, "/v1/setup/steps").Body.String(); got != `{"meta":{},"data":[]}` {
		t.Errorf("no steps yet: %s", got)
	}

	// What every endpoint refuses, this one refuses too.
	for address, want := range map[string]struct {
		status int
		code   string
	}{
		"/v1/setup/steps?step=map": {http.StatusBadRequest, "bad_parameter"},
		"/v1/setup/steps?%zz":      {http.StatusBadRequest, "bad_query"},
		"/v1/setup":                {http.StatusNotFound, "not_found"},
		"/v1/setup/steps/extract":  {http.StatusNotFound, "not_found"},
		"/v1/dataset":              {http.StatusNotFound, "not_found"}, // of the site, not of its setup
	} {
		answer := get(http.MethodGet, address)
		var body struct {
			Meta struct {
				Error struct {
					Code string `json:"code"`
				} `json:"error"`
			} `json:"meta"`
			Data []any `json:"data"`
		}
		if err := json.Unmarshal(answer.Body.Bytes(), &body); err != nil || answer.Code != want.status || body.Meta.Error.Code != want.code || body.Data == nil || len(body.Data) != 0 {
			t.Errorf("GET %s: status %d, %s", address, answer.Code, answer.Body)
		}
	}
	if answer := get(http.MethodPost, "/v1/setup/steps"); answer.Code != http.StatusNotFound && answer.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST: status %d", answer.Code)
	}
}
