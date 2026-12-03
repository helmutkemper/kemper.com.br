package api

import (
	"net/http"
	"time"

	"portfolio/internal/metrics"
)

// measured returns a handler that answers as next does and counts the
// request under an endpoint: the status of the answer, the time from the
// moment the request got here until the answer was handed to the
// connection, and the bytes of the two bodies. The request is passed on as
// it came; the answer is the same answer. Nothing of either is kept.
//
// With spans given, the request is also counted in the span of the day it
// ended in. They are not given for the endpoints that tell these very
// counts: a page that reads them every two seconds would fill the whole day
// with itself.
func measured(endpoint *metrics.Endpoint, spans *metrics.Spans, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		answer := &countedAnswer{ResponseWriter: w, status: http.StatusOK}
		next(answer, r)
		took := time.Since(started)

		sent := answer.sent
		if r.Method == http.MethodHead {
			sent = 0 // the body of an answer to HEAD is written and does not go out
		}
		endpoint.Record(answer.status, took, sent, answer.received)
		if spans != nil {
			spans.Record(started.Add(took), answer.status, took, sent, answer.received)
		}
	}
}

// countedAnswer is an answer that remembers its status, how many bytes of
// body were written to it and how many bytes of the body of its request
// were read.
type countedAnswer struct {
	http.ResponseWriter
	status   int // 200 until another is written, as for the server
	sent     int64
	received int64
	started  bool // the status has gone out
}

func (a *countedAnswer) WriteHeader(status int) {
	if !a.started {
		a.status, a.started = status, true
	}
	a.ResponseWriter.WriteHeader(status)
}

func (a *countedAnswer) Write(body []byte) (int, error) {
	a.started = true
	written, err := a.ResponseWriter.Write(body)
	a.sent += int64(written)
	return written, err
}

// Unwrap returns the answer this one was put around: see serverAnswer.
func (a *countedAnswer) Unwrap() http.ResponseWriter { return a.ResponseWriter }

// serverAnswer returns the answer as the server made it, under whatever was
// put around it. The server does more with its own than what can be asked
// of any answer: told that a body went over its limit, it closes the
// connection instead of reading what is left of it.
func serverAnswer(w http.ResponseWriter) http.ResponseWriter {
	for {
		around, is := w.(interface{ Unwrap() http.ResponseWriter })
		if !is {
			return w
		}
		w = around.Unwrap()
	}
}

// received notes how many bytes of the body of a request were read, in the
// answer to it, when that answer is being counted. The body itself is left
// as the server made it: what the server does with what is left of a body
// depends on that.
func received(w http.ResponseWriter, bytes int) {
	if answer, counted := w.(*countedAnswer); counted {
		answer.received += int64(bytes)
	}
}
