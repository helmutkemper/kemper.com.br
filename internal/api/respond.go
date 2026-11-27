package api

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"time"
)

// meta is what an answer says about itself.
type meta struct {
	Error *failure `json:"error,omitempty"`
	Next  string   `json:"next,omitempty"` // what to send as "after" to get the rest of the list
}

// failure says why a request was not answered.
type failure struct {
	Code      string `json:"code"`                // for programs: "bad_parameter", "no_route", "not_found", ...: each endpoint says which
	Message   string `json:"message"`             // for whoever writes the program
	Parameter string `json:"parameter,omitempty"` // the parameter that was wrong, when it was one
}

// problem is a failure with the HTTP status that goes with it.
type problem struct {
	status int
	failure
}

// send writes an answer in the form every endpoint uses. The body is put
// together before anything is written, so that its length goes in the header
// and a client knows how much is coming.
func send[T any](w http.ResponseWriter, started time.Time, status int, info meta, items []T) {
	if items == nil {
		items = []T{} // "data" is a list even when it has nothing in it
	}
	body, err := json.Marshal(struct {
		Meta meta `json:"meta"`
		Data []T  `json:"data"`
	}{info, items})
	if err != nil { // the types of this package can always be written
		log.Printf("api: writing an answer: %v", err)
		status = http.StatusInternalServerError
		body = []byte(`{"meta":{"error":{"code":"internal","message":"the answer could not be written"}},"data":[]}`)
	}
	header := w.Header()
	header.Set("Content-Type", "application/json; charset=utf-8")
	header.Set("Cache-Control", "no-store")
	header.Set("Content-Length", strconv.Itoa(len(body)))
	// How long the server took, in milliseconds, where browsers and tools
	// look for it. It is not part of the answer.
	header.Set("Server-Timing", fmt.Sprintf("app;dur=%.3f", float64(time.Since(started).Nanoseconds())/1e6))
	w.WriteHeader(status)
	w.Write(body)
}

// fail answers that the request was not answered, and why.
func fail(w http.ResponseWriter, started time.Time, p problem) {
	send[struct{}](w, started, p.status, meta{Error: &p.failure}, nil)
}

// broken answers a request that failed for a reason that is not the
// client's. The reason goes to the log; the client is told only that.
func broken(w http.ResponseWriter, started time.Time, r *http.Request, err error) {
	log.Printf("api: %s %s: %v", r.Method, r.URL.RequestURI(), err)
	fail(w, started, problem{http.StatusInternalServerError, failure{Code: "internal", Message: "the server could not answer"}})
}

// unknown answers a request for something that is not an endpoint.
func unknown(w http.ResponseWriter, r *http.Request) {
	fail(w, time.Now(), problem{http.StatusNotFound, failure{Code: "not_found", Message: "no endpoint at " + r.Method + " " + r.URL.Path}})
}
