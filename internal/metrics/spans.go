package metrics

import (
	"sync"
	"sync/atomic"
	"time"
)

// SpanLength is how long each span of Spans is: a quarter of an hour.
const SpanLength = 15 * time.Minute

// SpansKept is how many spans Spans keeps: those of a day.
const SpansKept = int(24 * time.Hour / SpanLength)

// spanSeconds is SpanLength in the seconds a clock is read in.
const spanSeconds = int64(SpanLength / time.Second)

// span holds what was answered in one span of the clock.
type span struct {
	// Which span this is, in spans since 1970, or -1 while what the slot
	// held is being thrown away for it to pass to another span.
	stamp   atomic.Int64
	counted Endpoint
}

// Spans keeps what was answered in each of the last spans of the clock: the
// same counters an endpoint has, once for every quarter of an hour of the
// last day. A span begins at a quarter of an hour of UTC, which is a
// quarter of an hour on the clocks of the time zones in use. Its size is
// fixed, about 168 KB, and a request adds to the counters of the span it
// ended in without waiting for a lock. The first request of a span takes
// one, to throw away what its place held a day before.
//
// Nothing runs on the clock. A span nobody asked anything in costs nothing,
// and is told as a span with no request.
type Spans struct {
	since time.Time
	turn  sync.Mutex // held while a slot passes to another span
	slots [SpansKept]span
}

// NewSpans returns counters started now.
func NewSpans() *Spans { return &Spans{since: time.Now()} }

// Record counts one request that was answered at a certain moment, in the
// span of that moment; the rest is what Endpoint.Record takes.
func (s *Spans) Record(at time.Time, status int, took time.Duration, sent, received int64) {
	stamp := at.Unix() / spanSeconds
	if stamp <= 0 {
		return // a clock before 1970 is not a clock to count by
	}
	slot := &s.slots[stamp%int64(SpansKept)]
	if slot.stamp.Load() != stamp {
		s.turn.Lock()
		if slot.stamp.Load() != stamp {
			// Marked first: whoever is reading the old span finds out that
			// what it read may be half thrown away.
			slot.stamp.Store(-1)
			slot.counted.reset()
			slot.stamp.Store(stamp)
		}
		s.turn.Unlock()
	}
	slot.counted.Record(status, took, sent, received)
}

// SpanCount is what was answered in one span.
type SpanCount struct {
	From time.Time // when the span began, in UTC; it ended SpanLength later
	Count
}

// Last returns what was answered in each span, the oldest first: from the
// span the counting started in, or the oldest one still kept, to the span
// of now, which is still going on and has only what came so far. Every span
// between is there, with zeros when nothing was asked in it.
func (s *Spans) Last(now time.Time) []SpanCount {
	last := now.Unix() / spanSeconds
	first := max(s.since.Unix()/spanSeconds, last-int64(SpansKept)+1, 1)
	if first > last {
		return nil // the clock was set back to before the counting started
	}
	spans := make([]SpanCount, 0, last-first+1)
	for stamp := first; stamp <= last; stamp++ {
		slot := &s.slots[stamp%int64(SpansKept)]
		var count Count
		if slot.stamp.Load() == stamp {
			count = slot.counted.Count()
			if slot.stamp.Load() != stamp {
				// The slot passed to another span meanwhile: this one is a
				// day old by now, and no longer kept.
				count = Count{}
			}
		}
		spans = append(spans, SpanCount{From: time.Unix(stamp*spanSeconds, 0).UTC(), Count: count})
	}
	return spans
}

// reset brings the counters back to zero. It is not safe while requests are
// being recorded in them.
func (e *Endpoint) reset() {
	e.clientErrors.Store(0)
	e.serverErrors.Store(0)
	e.bytesSent.Store(0)
	e.bytesReceived.Store(0)
	e.longest.Store(0)
	for class := range e.classes {
		e.classes[class].Store(0)
	}
}
