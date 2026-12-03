package metrics

import (
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"
)

// noon is a moment at the start of a span, and in(s, m, sec) the moment m
// minutes and sec seconds into the span that is s spans after it.
var noon = time.Date(2026, 11, 18, 15, 0, 0, 0, time.UTC)

func in(spans, minutes, seconds int) time.Time {
	return noon.Add(time.Duration(spans)*SpanLength + time.Duration(minutes)*time.Minute + time.Duration(seconds)*time.Second)
}

func TestSpansAreQuartersOfADay(t *testing.T) {
	if SpanLength != 15*time.Minute || SpansKept != 96 || time.Duration(SpansKept)*SpanLength != 24*time.Hour || spanSeconds != 900 {
		t.Errorf("%d spans of %s, which is %d s: want the 96 quarters of an hour of a day", SpansKept, SpanLength, spanSeconds)
	}
}

func TestSpans(t *testing.T) {
	// Counting started twenty seconds into a span.
	s := &Spans{since: in(0, 0, 20)}

	// Nothing asked yet: the span going on, with nothing in it.
	first := s.Last(in(0, 0, 30))
	if len(first) != 1 || !first[0].From.Equal(noon) || first[0].Count != (Count{}) {
		t.Fatalf("before any request: %+v", first)
	}

	s.Record(in(0, 0, 40), 200, 2*time.Millisecond, 1000, 0)
	s.Record(in(0, 14, 59), 404, 4*time.Millisecond, 100, 0) // the last second of the span
	s.Record(in(1, 0, 0), 200, time.Millisecond, 500, 30)    // the first second of the next
	s.Record(in(3, 0, 5), 500, 8*time.Millisecond, 50, 0)
	s.Record(in(3, 7, 6), 200, 40*time.Microsecond, 7, 0)
	s.Record(in(3, 14, 59), 400, 16*time.Millisecond, 9, 11)

	got := s.Last(in(4, 2, 10))
	if len(got) != 5 {
		t.Fatalf("%d spans, want 5: from the one the counting started in to the one going on", len(got))
	}
	for i, one := range got {
		if !one.From.Equal(in(i, 0, 0)) || one.From.Location() != time.UTC {
			t.Errorf("span %d begins at %s, want %s in UTC", i, one.From, in(i, 0, 0))
		}
		if one.From.Minute()%15 != 0 || one.From.Second() != 0 {
			t.Errorf("span %d begins at %s, which is not a quarter of an hour of the clock", i, one.From)
		}
	}
	want := []Count{
		{Requests: 2, ClientErrors: 1, Longest: 4 * time.Millisecond, BytesSent: 1100},
		{Requests: 1, Longest: time.Millisecond, BytesSent: 500, BytesReceived: 30},
		{},
		{Requests: 3, ClientErrors: 1, ServerErrors: 1, Longest: 16 * time.Millisecond, BytesSent: 66, BytesReceived: 11},
		{},
	}
	for i, one := range got {
		count := one.Count
		// The median and the 95% are of the span alone; they are within an
		// eighth of a time that was recorded in it.
		median, p95 := count.Median, count.P95
		count.Median, count.P95 = 0, 0
		if count != want[i] {
			t.Errorf("span %d: %+v, want %+v", i, count, want[i])
		}
		if (want[i].Requests == 0) != (median == 0 && p95 == 0) || median > p95 || p95 > want[i].Longest {
			t.Errorf("span %d: median %s, 95%% %s, longest %s", i, median, p95, want[i].Longest)
		}
	}
	if median := got[3].Median; median < 7*time.Millisecond || median > 9*time.Millisecond {
		t.Errorf("the median of 40 µs, 8 ms and 16 ms is %s", median)
	}
	if median := got[1].Median; median != time.Millisecond {
		t.Errorf("the median of a span with one request of 1 ms is %s", median)
	}
}

func TestSpansKeepADay(t *testing.T) {
	s := &Spans{since: in(0, 0, 0)}
	for span := 0; span < 300; span++ {
		for request := 0; request <= span%7; request++ {
			s.Record(in(span, 7, 30), 200, time.Millisecond, int64(span), 0)
		}
		got := s.Last(in(span, 10, 45))
		if want := min(span+1, SpansKept); len(got) != want {
			t.Fatalf("at span %d: %d spans told, want %d", span, len(got), want)
		}
		for i, one := range got {
			its := span - len(got) + 1 + i
			if !one.From.Equal(in(its, 0, 0)) || one.Requests != uint64(its%7+1) || one.BytesSent != uint64(its*(its%7+1)) {
				t.Fatalf("at span %d, the span %d: %+v", span, its, one)
			}
		}
		// The oldest one told began a day before the end of the one going on.
		if span >= SpansKept && in(span+1, 0, 0).Sub(got[0].From) != 24*time.Hour {
			t.Fatalf("at span %d the oldest span told began %s before the end of the one going on, want a day", span, in(span+1, 0, 0).Sub(got[0].From))
		}
	}

	// A day and more with nothing asked: what the places held is of another
	// day, and is not told as of this one.
	later := s.Last(in(300+SpansKept+10, 0, 0))
	if len(later) != SpansKept {
		t.Fatalf("%d spans told after a silence, want %d", len(later), SpansKept)
	}
	for _, one := range later {
		if one.Count != (Count{}) {
			t.Fatalf("a span nobody asked anything in: %+v", one)
		}
	}
	// And the place that is used again starts from nothing.
	s.Record(in(299+SpansKept, 0, 10), 500, time.Second, 3, 4)
	if again := s.Last(in(299+SpansKept, 0, 20)); again[len(again)-1].Count.Requests != 1 || again[len(again)-1].ServerErrors != 1 ||
		again[len(again)-1].BytesSent != 3 || again[len(again)-1].Longest != time.Second {
		t.Errorf("a place used again a day later: %+v", again[len(again)-1])
	}
}

func TestSpansAndTheClock(t *testing.T) {
	s := &Spans{since: in(10, 0, 0)}
	// The clock set back to before the counting started: nothing to tell.
	if got := s.Last(in(9, 14, 59)); got != nil {
		t.Errorf("before the counting started: %+v", got)
	}
	// A request the clock says came before that is counted where the clock
	// says, and told only when that span is asked about.
	s.Record(in(8, 0, 0), 200, time.Millisecond, 1, 0)
	if got := s.Last(in(10, 0, 30)); len(got) != 1 || got[0].Requests != 0 {
		t.Errorf("a request from before the start: %+v", got)
	}
	// A clock before 1970 is not counted by, and breaks nothing.
	s.Record(time.Unix(-90, 0), 200, time.Millisecond, 1, 0)
	s.Record(time.Unix(-90000, 0), 200, time.Millisecond, 1, 0)
	s.Record(time.Unix(30, 0), 200, time.Millisecond, 1, 0)
	if got := (&Spans{}).Last(time.Unix(30, 0)); got != nil {
		t.Errorf("at the first span of 1970: %+v", got)
	}
	// None of the three was counted anywhere: a place that holds no span
	// holds no request.
	for i := range s.slots {
		if slot := &s.slots[i]; slot.stamp.Load() <= 0 && slot.counted.Count().Requests != 0 {
			t.Errorf("the place %d holds no span and counts %d requests", i, slot.counted.Count().Requests)
		}
	}
	if NewSpans().since.IsZero() {
		t.Error("counters that do not know when they started")
	}
}

// TestSpansFromManyGoroutines has many requests end at once in a span whose
// place still holds another: all of them are counted, and nothing of the
// other span is.
func TestSpansFromManyGoroutines(t *testing.T) {
	const goroutines, each = 16, 2000
	s := &Spans{since: in(0, 0, 0)}
	for round := 0; round < 5; round++ {
		span := round * SpansKept // the same place every round
		s.Record(in(span, 0, 1), 500, time.Hour, 1_000_000, 1_000_000)
		next := span + SpansKept
		var start, done sync.WaitGroup
		start.Add(1)
		for g := 0; g < goroutines; g++ {
			done.Add(1)
			go func() {
				defer done.Done()
				start.Wait()
				for i := 0; i < each; i++ {
					s.Record(in(next, i%15, i%60), 200+200*(i%2), time.Millisecond, 2, 1)
					if i%500 == 0 {
						s.Last(in(next, 14, 59)) // somebody reading meanwhile
					}
				}
			}()
		}
		start.Done()
		done.Wait()
		got := s.Last(in(next, 14, 59))
		last := got[len(got)-1]
		if last.Requests != goroutines*each || last.ClientErrors != goroutines*each/2 || last.ServerErrors != 0 ||
			last.BytesSent != 2*goroutines*each || last.BytesReceived != goroutines*each || last.Longest != time.Millisecond {
			t.Fatalf("round %d: %+v, want %d requests and nothing of the span a day before", round, last.Count, goroutines*each)
		}
	}
}

// TestSpansFirstRequestsOfASpan has many requests find, all at once, that
// the place of their span still holds another: one of them throws the old
// span away, and the others must not throw away what was counted since. The
// lock is held here until all of them are waiting for it.
func TestSpansFirstRequestsOfASpan(t *testing.T) {
	const waiting = 40
	s := &Spans{since: in(0, 0, 0)}
	s.Record(in(1, 0, 0), 500, time.Hour, 9, 9) // what the place holds
	s.turn.Lock()
	var done sync.WaitGroup
	for g := 0; g < waiting; g++ {
		done.Add(1)
		go func() {
			defer done.Done()
			s.Record(in(1+SpansKept, 0, 30), 200, time.Millisecond, 1, 0)
		}()
	}
	time.Sleep(100 * time.Millisecond) // time for every one of them to find the place taken and wait
	s.turn.Unlock()
	done.Wait()
	got := s.Last(in(1+SpansKept, 0, 40))
	if last := got[len(got)-1]; last.Requests != waiting || last.ServerErrors != 0 || last.BytesSent != waiting || last.Longest != time.Millisecond {
		t.Errorf("%d requests waited for the place of their span: %+v", waiting, last.Count)
	}
}

// TestSpansReadWhileAPlacePasses has the day asked for at the last moment of
// a span while the first request of the next one empties the place of the
// oldest span that is told. What is told of that span is all of it or
// nothing: never a part, with some of its counters already emptied.
//
// The two have to meet inside a fraction of a microsecond for anything to be
// seen, so the reading is started first, on another processor, and the
// request a little after it, a little later every round: over the rounds
// the request arrives before, during and after the reading of that place.
func TestSpansReadWhileAPlacePasses(t *testing.T) {
	if runtime.GOMAXPROCS(0) < 2 {
		t.Skip("with one processor the reading and the request cannot be made to meet")
	}
	const rounds, held = 6000, 60
	s := &Spans{since: in(0, 0, 0)}
	var waited atomic.Uint64 // what the request spins on before it is made
	before, after := 0, 0
	for round := 0; round < rounds; round++ {
		old := round * SpansKept // the oldest span the reader is told
		next := old + SpansKept  // the span whose first request takes its place
		for i := 0; i < held; i++ {
			// Spread over many classes of time, with errors and bytes.
			s.Record(in(old, 0, 1), 200+300*(i%2), time.Duration(1+i*i)*time.Microsecond, 10, 3)
		}
		whole := s.Last(in(old, 0, 2))
		full := whole[len(whole)-1].Count
		if full.Requests < held || full.ServerErrors < held/2 || full.BytesSent != 10*held+uint64(min(round, 1)) {
			t.Fatalf("round %d: the span holds %+v before it is read", round, full)
		}
		var ready, start atomic.Bool
		var done sync.WaitGroup
		var got []SpanCount
		done.Add(1)
		go func() {
			defer done.Done()
			ready.Store(true)
			for !start.Load() {
			}
			got = s.Last(in(next-1, 14, 59))
		}()
		for !ready.Load() {
			runtime.Gosched()
		}
		start.Store(true)
		for i := 0; i < round%300; i++ {
			waited.Add(1)
		}
		s.Record(in(next, 0, 0), 200, time.Millisecond, 1, 0)
		done.Wait()
		if len(got) != SpansKept || !got[0].From.Equal(in(old, 0, 0)) {
			t.Fatalf("round %d: %d spans told, the oldest from %s", round, len(got), got[0].From)
		}
		switch got[0].Count {
		case full:
			after++
		case Count{}:
			before++
		default:
			t.Fatalf("round %d: the span was told in part, while its place passed to another: %+v, of %+v", round, got[0].Count, full)
		}
	}
	// When both ways happened, the request came before the reading in some
	// rounds and after it in others, and somewhere between the two met. On
	// a machine too busy for that the test saw less; it says so, and does
	// not fail for it.
	if before == 0 || after == 0 {
		t.Logf("in %d rounds the request came before the reading and in %d after it: the two may not have met", before, after)
	}
}

func TestSpansAreSmallAndFree(t *testing.T) {
	if size := unsafe.Sizeof(Spans{}); size < 160_000 || size > 170_000 {
		t.Errorf("Spans takes %d bytes: the note says about 168 KB", size)
	}
	s := &Spans{since: in(0, 0, 0)}
	when := in(5, 0, 0)
	if allocations := testing.AllocsPerRun(1000, func() { s.Record(when, 200, time.Millisecond, 10, 0) }); allocations != 0 {
		t.Errorf("recording a request allocates %v times", allocations)
	}
}

func BenchmarkSpansRecord(b *testing.B) {
	s := &Spans{since: in(0, 0, 0)}
	when := in(5, 0, 0)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		s.Record(when, 200, time.Duration(i%1000)*time.Microsecond, 100, 0)
	}
}

func BenchmarkSpansLast(b *testing.B) {
	s := &Spans{since: in(0, 0, 0)}
	for span := 0; span < SpansKept; span++ {
		s.Record(in(span, 0, 0), 200, time.Millisecond, 100, 0)
	}
	now := in(SpansKept-1, 0, 30)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		s.Last(now)
	}
}
