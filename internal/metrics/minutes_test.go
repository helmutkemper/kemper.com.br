package metrics

import (
	"sync"
	"testing"
	"time"
	"unsafe"
)

// noon is a moment at the start of a minute, and at(m, s) the moment m
// minutes and s seconds after it.
var noon = time.Date(2026, 11, 18, 15, 0, 0, 0, time.UTC)

func at(minutes, seconds int) time.Time {
	return noon.Add(time.Duration(minutes)*time.Minute + time.Duration(seconds)*time.Second)
}

func TestMinutes(t *testing.T) {
	// Counting started twenty seconds into a minute.
	m := &Minutes{since: at(0, 20)}

	// Nothing asked yet: the minute going on, with nothing in it.
	first := m.Last(at(0, 30))
	if len(first) != 1 || !first[0].Minute.Equal(noon) || first[0].Count != (Count{}) {
		t.Fatalf("before any request: %+v", first)
	}

	m.Record(at(0, 40), 200, 2*time.Millisecond, 1000, 0)
	m.Record(at(0, 59), 404, 4*time.Millisecond, 100, 0)
	m.Record(at(1, 0), 200, time.Millisecond, 500, 30) // the first second of the next minute
	m.Record(at(3, 5), 500, 8*time.Millisecond, 50, 0)
	m.Record(at(3, 6), 200, 40*time.Microsecond, 7, 0)
	m.Record(at(3, 59), 400, 16*time.Millisecond, 9, 11)

	got := m.Last(at(4, 10))
	if len(got) != 5 {
		t.Fatalf("%d minutes, want 5: from the one the counting started in to the one going on", len(got))
	}
	for i, minute := range got {
		if !minute.Minute.Equal(at(i, 0)) || minute.Minute.Location() != time.UTC {
			t.Errorf("minute %d begins at %s, want %s in UTC", i, minute.Minute, at(i, 0))
		}
	}
	want := []Count{
		{Requests: 2, ClientErrors: 1, Longest: 4 * time.Millisecond, BytesSent: 1100},
		{Requests: 1, Longest: time.Millisecond, BytesSent: 500, BytesReceived: 30},
		{},
		{Requests: 3, ClientErrors: 1, ServerErrors: 1, Longest: 16 * time.Millisecond, BytesSent: 66, BytesReceived: 11},
		{},
	}
	for i, minute := range got {
		count := minute.Count
		// The median and the 95% are of the minute alone; they are within
		// an eighth of a time that was recorded in it.
		median, p95 := count.Median, count.P95
		count.Median, count.P95 = 0, 0
		if count != want[i] {
			t.Errorf("minute %d: %+v, want %+v", i, count, want[i])
		}
		if (want[i].Requests == 0) != (median == 0 && p95 == 0) || median > p95 || p95 > want[i].Longest {
			t.Errorf("minute %d: median %s, 95%% %s, longest %s", i, median, p95, want[i].Longest)
		}
	}
	if median := got[3].Median; median < 7*time.Millisecond || median > 9*time.Millisecond {
		t.Errorf("the median of 40 µs, 8 ms and 16 ms is %s", median)
	}
	if median := got[1].Median; median != time.Millisecond {
		t.Errorf("the median of a minute with one request of 1 ms is %s", median)
	}
}

func TestMinutesKeepAnHour(t *testing.T) {
	m := &Minutes{since: at(0, 0)}
	for minute := 0; minute < 200; minute++ {
		for request := 0; request <= minute%7; request++ {
			m.Record(at(minute, 30), 200, time.Millisecond, int64(minute), 0)
		}
		got := m.Last(at(minute, 45))
		if want := min(minute+1, MinutesKept); len(got) != want {
			t.Fatalf("at minute %d: %d minutes told, want %d", minute, len(got), want)
		}
		for i, one := range got {
			its := minute - len(got) + 1 + i
			if !one.Minute.Equal(at(its, 0)) || one.Requests != uint64(its%7+1) || one.BytesSent != uint64(its*(its%7+1)) {
				t.Fatalf("at minute %d, the minute %d: %+v", minute, its, one)
			}
		}
	}

	// An hour and more with nothing asked: what the places held is of
	// another hour, and is not told as of this one.
	later := m.Last(at(200+70, 0))
	if len(later) != MinutesKept {
		t.Fatalf("%d minutes told after a silence, want %d", len(later), MinutesKept)
	}
	for _, one := range later {
		if one.Count != (Count{}) {
			t.Fatalf("a minute nobody asked anything in: %+v", one)
		}
	}
	// And the place that is used again starts from nothing.
	m.Record(at(199+MinutesKept, 10), 500, time.Second, 3, 4)
	if again := m.Last(at(199+MinutesKept, 20)); again[len(again)-1].Count.Requests != 1 || again[len(again)-1].ServerErrors != 1 ||
		again[len(again)-1].BytesSent != 3 || again[len(again)-1].Longest != time.Second {
		t.Errorf("a place used again an hour later: %+v", again[len(again)-1])
	}
}

func TestMinutesAndTheClock(t *testing.T) {
	m := &Minutes{since: at(10, 0)}
	// The clock set back to before the counting started: nothing to tell.
	if got := m.Last(at(9, 59)); got != nil {
		t.Errorf("before the counting started: %+v", got)
	}
	// A request the clock says came before that is counted where the clock
	// says, and told only when that minute is asked about.
	m.Record(at(8, 0), 200, time.Millisecond, 1, 0)
	if got := m.Last(at(10, 30)); len(got) != 1 || got[0].Requests != 0 {
		t.Errorf("a request from before the start: %+v", got)
	}
	// A clock before 1970 is not counted by, and breaks nothing.
	m.Record(time.Unix(-90, 0), 200, time.Millisecond, 1, 0)
	m.Record(time.Unix(-3700, 0), 200, time.Millisecond, 1, 0)
	m.Record(time.Unix(30, 0), 200, time.Millisecond, 1, 0)
	if got := (&Minutes{}).Last(time.Unix(30, 0)); got != nil {
		t.Errorf("at the first minute of 1970: %+v", got)
	}
	if NewMinutes().since.IsZero() {
		t.Error("counters that do not know when they started")
	}
}

// TestMinutesFromManyGoroutines has many requests end at once in a minute
// whose place still holds another: all of them are counted, and nothing of
// the other minute is.
func TestMinutesFromManyGoroutines(t *testing.T) {
	const goroutines, each = 16, 2000
	m := &Minutes{since: at(0, 0)}
	for round := 0; round < 5; round++ {
		minute := round * MinutesKept // the same place every round
		m.Record(at(minute, 1), 500, time.Hour, 1_000_000, 1_000_000)
		next := minute + MinutesKept
		var start, done sync.WaitGroup
		start.Add(1)
		for g := 0; g < goroutines; g++ {
			done.Add(1)
			go func() {
				defer done.Done()
				start.Wait()
				for i := 0; i < each; i++ {
					m.Record(at(next, i%60), 200+200*(i%2), time.Millisecond, 2, 1)
					if i%500 == 0 {
						m.Last(at(next, 59)) // somebody reading meanwhile
					}
				}
			}()
		}
		start.Done()
		done.Wait()
		got := m.Last(at(next, 59))
		last := got[len(got)-1]
		if last.Requests != goroutines*each || last.ClientErrors != goroutines*each/2 || last.ServerErrors != 0 ||
			last.BytesSent != 2*goroutines*each || last.BytesReceived != goroutines*each || last.Longest != time.Millisecond {
			t.Fatalf("round %d: %+v, want %d requests and nothing of the minute an hour before", round, last.Count, goroutines*each)
		}
	}
}

// TestMinutesFirstRequestsOfAMinute has many requests find, all at once,
// that the place of their minute still holds another: one of them throws
// the old minute away, and the others must not throw away what was counted
// since. The lock is held here until all of them are waiting for it.
func TestMinutesFirstRequestsOfAMinute(t *testing.T) {
	const waiting = 40
	m := &Minutes{since: at(0, 0)}
	m.Record(at(1, 0), 500, time.Hour, 9, 9) // what the place holds
	m.turn.Lock()
	var done sync.WaitGroup
	for g := 0; g < waiting; g++ {
		done.Add(1)
		go func() {
			defer done.Done()
			m.Record(at(1+MinutesKept, 30), 200, time.Millisecond, 1, 0)
		}()
	}
	time.Sleep(100 * time.Millisecond) // time for every one of them to find the place taken and wait
	m.turn.Unlock()
	done.Wait()
	got := m.Last(at(1+MinutesKept, 40))
	if last := got[len(got)-1]; last.Requests != waiting || last.ServerErrors != 0 || last.BytesSent != waiting || last.Longest != time.Millisecond {
		t.Errorf("%d requests waited for the place of their minute: %+v", waiting, last.Count)
	}
}

func TestMinutesAreSmallAndFree(t *testing.T) {
	if size := unsafe.Sizeof(Minutes{}); size > 110_000 {
		t.Errorf("Minutes takes %d bytes: the note says about 105 KB", size)
	}
	m := &Minutes{since: at(0, 0)}
	when := at(5, 0)
	if allocations := testing.AllocsPerRun(1000, func() { m.Record(when, 200, time.Millisecond, 10, 0) }); allocations != 0 {
		t.Errorf("recording a request allocates %v times", allocations)
	}
}

func BenchmarkMinutesRecord(b *testing.B) {
	m := &Minutes{since: at(0, 0)}
	when := at(5, 0)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		m.Record(when, 200, time.Duration(i%1000)*time.Microsecond, 100, 0)
	}
}

func BenchmarkMinutesLast(b *testing.B) {
	m := &Minutes{since: at(0, 0)}
	for minute := 0; minute < MinutesKept; minute++ {
		m.Record(at(minute, 0), 200, time.Millisecond, 100, 0)
	}
	now := at(MinutesKept-1, 30)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		m.Last(now)
	}
}
