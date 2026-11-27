package api

import (
	"net/http"
	"time"
)

// answeredInMinute is what the questions about the map were answered in one
// minute of the clock: the measures of answered, of that minute alone.
type answeredInMinute struct {
	Minute string `json:"minute"` // when the minute began: an instant in UTC, "2026-11-18T18:26:00Z"

	Requests     uint64 `json:"requests"`     // all of them, however they ended
	ClientErrors uint64 `json:"clientErrors"` // answered with a status from 400 to 499
	ServerErrors uint64 `json:"serverErrors"` // answered with a status of 500 or more

	// Of the requests of the minute; zero when there was none.
	MedianMicroseconds int64 `json:"medianMicroseconds"` // half of them took this or less
	P95Microseconds    int64 `json:"p95Microseconds"`    // 95 in 100 took this or less
	MaxMicroseconds    int64 `json:"maxMicroseconds"`    // the one that took longest

	BytesSent     uint64 `json:"bytesSent"`     // bodies of the answers
	BytesReceived uint64 `json:"bytesReceived"` // bodies of the requests
}

// perMinute answers GET /v1/metrics/minutes: what was answered in each of
// the last minutes? One item for each minute, the oldest first, from the
// minute the server started in, or from 59 minutes ago when it is up for
// longer, to the minute going on, which has what came so far. A minute in
// which nothing was asked is there, with zeros.
//
// A request is of the minute it was answered in. All the endpoints are
// counted together, and the requests under /v1 that were for no endpoint
// with them; the endpoints under /v1/metrics are not, this one included.
func (s service) perMinute(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	params := newQuery(r)
	if wrong := params.done(); wrong != nil {
		fail(w, started, *wrong)
		return
	}
	minutes := s.minutes.Last(started)
	items := make([]answeredInMinute, len(minutes))
	for i, one := range minutes {
		items[i] = answeredInMinute{
			Minute:   one.Minute.Format(time.RFC3339),
			Requests: one.Requests, ClientErrors: one.ClientErrors, ServerErrors: one.ServerErrors,
			MedianMicroseconds: microseconds(one.Median), P95Microseconds: microseconds(one.P95), MaxMicroseconds: microseconds(one.Longest),
			BytesSent: one.BytesSent, BytesReceived: one.BytesReceived,
		}
	}
	send(w, started, http.StatusOK, meta{}, items)
}
