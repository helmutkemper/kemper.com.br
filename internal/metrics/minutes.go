package metrics

import (
	"sync"
	"sync/atomic"
	"time"
)

// MinutesKept is how many minutes Minutes keeps: an hour.
const MinutesKept = 60

// minute holds what was answered in one minute of the clock.
type minute struct {
	// Which minute this is, in minutes since 1970, or -1 while what the slot
	// held is being thrown away for it to pass to another minute.
	stamp   atomic.Int64
	counted Endpoint
}

// Minutes keeps what was answered in each of the last minutes: the same
// counters an endpoint has, once for every minute of the last hour. Its
// size is fixed, about 105 KB, and a request adds to the counters of the
// minute it ended in without waiting for a lock. The first request of a
// minute takes one, to throw away what its place held an hour before.
//
// Nothing runs on the clock. A minute nobody asked anything in costs
// nothing, and is told as a minute with no request.
type Minutes struct {
	since time.Time
	turn  sync.Mutex // held while a slot passes to another minute
	slots [MinutesKept]minute
}

// NewMinutes returns counters started now.
func NewMinutes() *Minutes { return &Minutes{since: time.Now()} }

// Record counts one request that was answered at a certain moment, in the
// minute of that moment; the rest is what Endpoint.Record takes.
func (m *Minutes) Record(at time.Time, status int, took time.Duration, sent, received int64) {
	stamp := at.Unix() / 60
	if stamp <= 0 {
		return // a clock before 1970 is not a clock to count by
	}
	slot := &m.slots[stamp%MinutesKept]
	if slot.stamp.Load() != stamp {
		m.turn.Lock()
		if slot.stamp.Load() != stamp {
			// Marked first: whoever is reading the old minute finds out
			// that what it read may be half thrown away.
			slot.stamp.Store(-1)
			slot.counted.reset()
			slot.stamp.Store(stamp)
		}
		m.turn.Unlock()
	}
	slot.counted.Record(status, took, sent, received)
}

// MinuteCount is what was answered in one minute.
type MinuteCount struct {
	Minute time.Time // when the minute began, in UTC
	Count
}

// Last returns what was answered in each minute, the oldest first: from the
// minute the counting started in, or the oldest one still kept, to the
// minute of now, which is still going on and has only what came so far.
// Every minute between is there, with zeros when nothing was asked in it.
func (m *Minutes) Last(now time.Time) []MinuteCount {
	last := now.Unix() / 60
	first := max(m.since.Unix()/60, last-MinutesKept+1, 1)
	if first > last {
		return nil // the clock was set back to before the counting started
	}
	minutes := make([]MinuteCount, 0, last-first+1)
	for stamp := first; stamp <= last; stamp++ {
		slot := &m.slots[stamp%MinutesKept]
		var count Count
		if slot.stamp.Load() == stamp {
			count = slot.counted.Count()
			if slot.stamp.Load() != stamp {
				// The slot passed to another minute meanwhile: this one
				// is an hour old by now, and no longer kept.
				count = Count{}
			}
		}
		minutes = append(minutes, MinuteCount{Minute: time.Unix(stamp*60, 0).UTC(), Count: count})
	}
	return minutes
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
