package api

import (
	"net/http"
	"time"

	"portfolio/internal/metrics"
)

// answeredInSpan is what the questions about the map were answered in one
// span of the clock, a quarter of an hour: the measures of answered, of
// that span alone.
type answeredInSpan struct {
	From  string `json:"from"`  // when the span began: an instant in UTC, "2026-11-18T18:15:00Z"
	Until string `json:"until"` // when it ends, a quarter of an hour later: "2026-11-18T18:30:00Z"

	Requests     uint64 `json:"requests"`     // all of them, however they ended
	ClientErrors uint64 `json:"clientErrors"` // answered with a status from 400 to 499
	ServerErrors uint64 `json:"serverErrors"` // answered with a status of 500 or more

	// Of the requests of the span; zero when there was none.
	MedianMicroseconds int64 `json:"medianMicroseconds"` // half of them took this or less
	P95Microseconds    int64 `json:"p95Microseconds"`    // 95 in 100 took this or less
	MaxMicroseconds    int64 `json:"maxMicroseconds"`    // the one that took longest

	BytesSent     uint64 `json:"bytesSent"`     // bodies of the answers
	BytesReceived uint64 `json:"bytesReceived"` // bodies of the requests
}

// day answers GET /v1/metrics/day: what was answered in each quarter of an
// hour of the last day? One item for each span, the oldest first, from the
// span the server started in, or from the one that began 23 hours and three
// quarters before the one going on when it is up for longer, to the span
// going on, which has what came so far: 96 items at most. A span in which
// nothing was asked is there, with zeros.
//
// A request is of the span it was answered in. All the endpoints are
// counted together, and the requests under /v1 that were for no endpoint
// with them; the endpoints under /v1/metrics are not, this one included.
func (s service) day(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	params := newQuery(r)
	if wrong := params.done(); wrong != nil {
		fail(w, started, *wrong)
		return
	}
	spans := s.spans.Last(started)
	items := make([]answeredInSpan, len(spans))
	for i, one := range spans {
		items[i] = answeredInSpan{
			From: one.From.Format(time.RFC3339), Until: one.From.Add(metrics.SpanLength).Format(time.RFC3339),
			Requests: one.Requests, ClientErrors: one.ClientErrors, ServerErrors: one.ServerErrors,
			MedianMicroseconds: microseconds(one.Median), P95Microseconds: microseconds(one.P95), MaxMicroseconds: microseconds(one.Longest),
			BytesSent: one.BytesSent, BytesReceived: one.BytesReceived,
		}
	}
	send(w, started, http.StatusOK, meta{}, items)
}
