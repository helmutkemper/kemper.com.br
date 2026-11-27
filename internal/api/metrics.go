package api

import (
	"net/http"
	"strings"
	"time"
)

// endpoint names an endpoint: how it is asked, and at what address.
type endpoint struct {
	Method string `json:"method"` // "GET" or "POST"; empty in the item that counts what is no endpoint
	Path   string `json:"path"`   // "/v1/places/nearby"; "/v1/" in the item that counts what is no endpoint
}

// endpointOf splits the name an endpoint is registered with, "GET /v1/x",
// in its two parts. The name of what catches the rest has no method.
func endpointOf(pattern string) endpoint {
	if method, path, both := strings.Cut(pattern, " "); both {
		return endpoint{Method: method, Path: path}
	}
	return endpoint{Path: pattern}
}

// answered is what one endpoint answered since the server started. Only
// totals: nothing here is of one request, or says who asked what.
type answered struct {
	Endpoint endpoint `json:"endpoint"`
	Since    string   `json:"since"` // when the counting started: an instant in UTC, "2026-11-11T18:03:52Z"

	// How many requests: counts, with no unit.
	Requests     uint64 `json:"requests"`     // all of them, however they ended
	ClientErrors uint64 `json:"clientErrors"` // answered with a status from 400 to 499: the request was wrong, or has no answer
	ServerErrors uint64 `json:"serverErrors"` // answered with a status of 500 or more: the server failed

	// How long they took, from the moment a request reached the endpoint
	// until its answer was handed to the connection. The median and the
	// 95th percentile are worked out from classes of times and are right to
	// within an eighth of their value; the longest is exact. Zero when
	// there was no request.
	MedianMicroseconds int64 `json:"medianMicroseconds"` // half the requests took this or less
	P95Microseconds    int64 `json:"p95Microseconds"`    // 95 in 100 took this or less
	MaxMicroseconds    int64 `json:"maxMicroseconds"`    // the one that took longest

	// How much went each way: the bodies, without the headers.
	BytesSent     uint64 `json:"bytesSent"`     // of the answers
	BytesReceived uint64 `json:"bytesReceived"` // of the requests
}

// microseconds rounds a time to whole microseconds.
func microseconds(took time.Duration) int64 {
	return int64((took + time.Microsecond/2) / time.Microsecond)
}

// requestMetrics answers GET /v1/metrics/requests: what did each endpoint
// answer since the server started? One item for each endpoint, this one
// included, in the order Register adds them, and a last one for the
// requests under /v1 that were for no endpoint.
func (s service) requestMetrics(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	params := newQuery(r)
	if wrong := params.done(); wrong != nil {
		fail(w, started, *wrong)
		return
	}
	since := s.requests.Since().UTC().Format(time.RFC3339)
	counted := s.requests.Endpoints()
	items := make([]answered, len(counted))
	for i, one := range counted {
		count := one.Count()
		items[i] = answered{
			Endpoint: endpointOf(one.Name()), Since: since,
			Requests: count.Requests, ClientErrors: count.ClientErrors, ServerErrors: count.ServerErrors,
			MedianMicroseconds: microseconds(count.Median), P95Microseconds: microseconds(count.P95), MaxMicroseconds: microseconds(count.Longest),
			BytesSent: count.BytesSent, BytesReceived: count.BytesReceived,
		}
	}
	send(w, started, http.StatusOK, meta{}, items)
}
