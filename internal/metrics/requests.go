// Package metrics counts what a server answered: for each endpoint, how many
// requests it got, how they ended, how long they took and how many bytes
// went each way.
//
// Everything is kept in memory, in counters whose number is fixed when the
// endpoints are named: 1.7 KB for each. A request adds to a few of them,
// allocates nothing and waits for no lock. Only totals are kept. Of a single
// request nothing stays: not who sent it, not what it asked.
//
// The times are counted in classes (see classOf), and the median and the
// 95th percentile are worked out from how many fell in each: they are right
// to within an eighth of their value. The longest time is kept as it was.
//
// The counters start at zero when the program starts.
//
// Spans keeps the same counters once more for each quarter of an hour of
// the last day, for what was answered to be told along the day.
package metrics

import (
	"math/bits"
	"sync/atomic"
	"time"
)

// A time is counted in the class it falls in. Below about a microsecond
// there is one class and above about 69 seconds another; between them every
// doubling of the time is cut in eight classes of the same width, so that a
// class is never wider than an eighth of the times it holds.
const (
	lowBit     = 10 // the first class ends at 2^10 ns
	highBit    = 36 // the last begins at 2^36 ns
	subBits    = 3  // 2^3 classes for each doubling
	classCount = (highBit-lowBit)<<subBits + 2
)

// classOf returns the class a time, in nanoseconds, is counted in.
func classOf(nanos uint64) int {
	if nanos < 1<<lowBit {
		return 0
	}
	if nanos >= 1<<highBit {
		return classCount - 1
	}
	top := bits.Len64(nanos) - 1 // the place of its highest bit: lowBit to highBit-1
	sub := int(nanos>>(top-subBits)) & (1<<subBits - 1)
	return 1 + (top-lowBit)<<subBits + sub
}

// limits returns the shortest time of a class and the shortest of the next,
// in nanoseconds. The last class has no end: both are where it begins.
func limits(class int) (from, to uint64) {
	switch class {
	case 0:
		return 0, 1 << lowBit
	case classCount - 1:
		return 1 << highBit, 1 << highBit
	}
	top := lowBit + (class-1)>>subBits
	width := uint64(1) << (top - subBits)
	from = (1<<subBits + uint64((class-1)&(1<<subBits-1))) * width
	return from, from + width
}

// Endpoint holds the counters of one endpoint. Its methods may be called
// from many goroutines at once.
type Endpoint struct {
	name string

	clientErrors  atomic.Uint64
	serverErrors  atomic.Uint64
	bytesSent     atomic.Uint64
	bytesReceived atomic.Uint64
	longest       atomic.Uint64 // nanoseconds
	classes       [classCount]atomic.Uint64
}

// Name returns the name the endpoint was given.
func (e *Endpoint) Name() string { return e.name }

// Record counts one request that was answered: the status of the answer, the
// time it took and the bytes of the two bodies, the one sent and the one
// received.
func (e *Endpoint) Record(status int, took time.Duration, sent, received int64) {
	nanos := uint64(max(took, 0))
	// The longest time, then the class, then the errors. Count reads them
	// the other way round, and so never sees more errors than requests, nor
	// a request that took longer than the longest.
	for longest := e.longest.Load(); nanos > longest; longest = e.longest.Load() {
		if e.longest.CompareAndSwap(longest, nanos) {
			break
		}
	}
	e.classes[classOf(nanos)].Add(1)
	switch {
	case status >= 500:
		e.serverErrors.Add(1)
	case status >= 400:
		e.clientErrors.Add(1)
	}
	if sent > 0 {
		e.bytesSent.Add(uint64(sent))
	}
	if received > 0 {
		e.bytesReceived.Add(uint64(received))
	}
}

// Count is what an endpoint answered since the counters started.
type Count struct {
	Requests     uint64 // all of them, however they ended
	ClientErrors uint64 // answered with a status from 400 to 499
	ServerErrors uint64 // answered with a status of 500 or more

	Median  time.Duration // half the requests took this or less; within an eighth of the value
	P95     time.Duration // 95 in 100 took this or less; within an eighth of the value
	Longest time.Duration // the one that took longest, exactly

	BytesSent     uint64 // bodies of the answers
	BytesReceived uint64 // bodies of the requests
}

// Count returns the totals of the endpoint. Requests that are being counted
// while it reads may be in some of the numbers and not yet in others.
func (e *Endpoint) Count() Count {
	count := Count{
		ClientErrors:  e.clientErrors.Load(),
		ServerErrors:  e.serverErrors.Load(),
		BytesSent:     e.bytesSent.Load(),
		BytesReceived: e.bytesReceived.Load(),
	}
	var classes [classCount]uint64
	for class := range classes {
		classes[class] = e.classes[class].Load()
		count.Requests += classes[class]
	}
	// Read last: whatever is in a class was in the longest before.
	count.Longest = time.Duration(e.longest.Load())
	count.Median = quantile(&classes, count.Requests, 50, count.Longest)
	count.P95 = quantile(&classes, count.Requests, 95, count.Longest)
	return count
}

// quantile returns the time that percent in 100 of the counted requests did
// not exceed, worked out from how many fell in each class: the class is
// found, and the time is placed inside it as if the times of a class were
// evenly spread. It is never more than the longest time.
func quantile(classes *[classCount]uint64, total, percent uint64, longest time.Duration) time.Duration {
	if total == 0 {
		return 0
	}
	rank := (total*percent + 99) / 100 // the place, from 1, of the request that answers
	before := uint64(0)
	for class, inClass := range classes {
		if before+inClass < rank {
			before += inClass
			continue
		}
		from, to := limits(class)
		if from == to { // the class with no end
			return longest
		}
		// The middle of the slice of the class that belongs to the request.
		within := (float64(rank-before) - 0.5) / float64(inClass)
		return min(time.Duration(float64(from)+within*float64(to-from)), longest)
	}
	return longest // not reached: the classes add up to total
}

// Requests counts the requests of a closed list of endpoints.
type Requests struct {
	since     time.Time
	endpoints []*Endpoint
}

// NewRequests returns counters with no endpoint yet, started now.
func NewRequests() *Requests { return &Requests{since: time.Now()} }

// Endpoint adds an endpoint and returns its counters. The endpoints are
// added while the server is being put together, before the first request:
// adding one is not safe while another goroutine uses the list.
func (r *Requests) Endpoint(name string) *Endpoint {
	endpoint := &Endpoint{name: name}
	r.endpoints = append(r.endpoints, endpoint)
	return endpoint
}

// Endpoints returns the endpoints, in the order they were added.
func (r *Requests) Endpoints() []*Endpoint { return r.endpoints }

// Since returns when the counters started.
func (r *Requests) Since() time.Time { return r.since }
