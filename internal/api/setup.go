package api

import (
	"net/http"
	"time"
)

// Step is one of the things a setup does, and how far it is, as the program
// that runs the setup tells it to RegisterSetup.
type Step struct {
	Name     string    // which step
	State    string    // waiting, running, done, skipped or failed
	Started  time.Time // zero until it starts
	Finished time.Time // zero until it ends

	// How much there is to download or to read, and how much of it already
	// was; zero in a step that has no size to tell.
	BytesDone, BytesTotal int64
}

// setupStep is a Step as it goes in an answer.
type setupStep struct {
	Step       string `json:"step"`       // one of a set: "extract", "stores", "index", "map"
	State      string `json:"state"`      // one of a set: "waiting", "running", "done", "skipped", "failed"
	Started    string `json:"started"`    // instant; empty until the step starts, and in one that was skipped
	Finished   string `json:"finished"`   // instant; empty until the step ends, and in one that was skipped
	BytesDone  int64  `json:"bytesDone"`  // how much of what the step downloads or reads already was
	BytesTotal int64  `json:"bytesTotal"` // how much there is of it; zero in a step that has no size to tell
}

// instant writes a moment the way every answer does, in UTC, and one that
// did not come yet as the empty text.
func instant(moment time.Time) string {
	if moment.IsZero() {
		return ""
	}
	return moment.UTC().Format(time.RFC3339)
}

// RegisterSetup adds to the mux the endpoint of a setup that is running,
// which is another program than the one Register is for, at work before
// there is a map to ask about:
//
//	GET /v1/setup/steps   which steps does the setup have, and how far is each?
//
// The steps come in the order they are done. A step that is being done, or
// was, says when it started and, once over, when it ended. The ones that
// download or read a file say how much of it there is and how much already
// was. The function is asked for the steps at every request.
func RegisterSetup(mux *http.ServeMux, steps func() []Step) {
	registerSteps(mux, steps)
	mux.HandleFunc("/v1/", unknown)
}

// RegisterInstalling is RegisterSetup for the program that answers the
// questions about the map itself, once the setup it runs is over. Until
// then every other address under /v1 answers 503, "not yet", with the code
// "installing" and, in Retry-After, when to ask again; when the setup is
// over the program puts the endpoints of Register in the place of these.
func RegisterInstalling(mux *http.ServeMux, steps func() []Step) {
	registerSteps(mux, steps)
	mux.HandleFunc("/v1/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", RetryInstalling)
		fail(w, time.Now(), problem{http.StatusServiceUnavailable, failure{Code: "installing",
			Message: "the data this server answers from is being set up; GET /v1/setup/steps says how far that is"}})
	})
}

// RetryInstalling is what Retry-After says while a setup runs: seconds.
const RetryInstalling = "10"

// registerSteps adds the endpoint of the steps.
func registerSteps(mux *http.ServeMux, steps func() []Step) {
	mux.HandleFunc("GET /v1/setup/steps", func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		params := newQuery(r)
		if wrong := params.done(); wrong != nil {
			fail(w, started, *wrong)
			return
		}
		now := steps()
		items := make([]setupStep, len(now))
		for i, one := range now {
			items[i] = setupStep{
				Step:       one.Name,
				State:      one.State,
				Started:    instant(one.Started),
				Finished:   instant(one.Finished),
				BytesDone:  one.BytesDone,
				BytesTotal: one.BytesTotal,
			}
		}
		send(w, started, http.StatusOK, meta{}, items)
	})
}
