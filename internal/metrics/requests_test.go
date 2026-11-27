package metrics

import (
	"math"
	"math/rand"
	"sort"
	"sync"
	"testing"
	"time"
)

// The classes cover every time, one after the other with nothing between
// them, and none is wider than an eighth of the shortest time it holds.
func TestClasses(t *testing.T) {
	if from, _ := limits(0); from != 0 {
		t.Errorf("the first class begins at %d", from)
	}
	for class := 0; class < classCount-1; class++ {
		from, to := limits(class)
		next, _ := limits(class + 1)
		if to <= from || to != next {
			t.Fatalf("class %d goes from %d to %d and the next begins at %d", class, from, to, next)
		}
		if class > 0 && (to-from)*8 > from {
			t.Errorf("class %d, from %d to %d, is wider than an eighth of its times", class, from, to)
		}
		for _, nanos := range []uint64{from, from + (to-from)/2, to - 1} {
			if got := classOf(nanos); got != class {
				t.Errorf("%d ns is counted in class %d, and is of class %d", nanos, got, class)
			}
		}
	}
	last, end := limits(classCount - 1)
	if last != 1<<highBit || end != last {
		t.Errorf("the last class: from %d to %d", last, end)
	}
	for _, nanos := range []uint64{last, last + 1, 1 << 40, math.MaxUint64} {
		if got := classOf(nanos); got != classCount-1 {
			t.Errorf("%d ns is counted in class %d, and is of the last", nanos, got)
		}
	}
	// A microsecond, a millisecond and a second are where they should be.
	for _, took := range []time.Duration{time.Microsecond, 310 * time.Microsecond, time.Millisecond, 43 * time.Millisecond, time.Second, 30 * time.Second} {
		from, to := limits(classOf(uint64(took)))
		if uint64(took) < from || uint64(took) >= to {
			t.Errorf("%s is counted between %d and %d ns", took, from, to)
		}
	}
}

// exact returns the time that percent in 100 of the times did not exceed,
// from the times themselves.
func exact(times []time.Duration, percent int) time.Duration {
	sorted := append([]time.Duration(nil), times...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	rank := (len(sorted)*percent + 99) / 100
	return sorted[rank-1]
}

// The median and the 95th percentile worked out from the classes are within
// an eighth of what the times themselves say, for times spread in several
// ways; the longest is the longest.
func TestQuantilesAgainstTheTimes(t *testing.T) {
	random := rand.New(rand.NewSource(7))
	spreads := map[string]func() time.Duration{
		"all the same":  func() time.Duration { return 310 * time.Microsecond },
		"even, to 2 ms": func() time.Duration { return time.Duration(random.Int63n(int64(2 * time.Millisecond))) },
		"mostly fast":   func() time.Duration { return time.Duration(math.Exp(random.NormFloat64()*1.5 + 12.5)) },
		"fast and slow": func() time.Duration {
			return []time.Duration{20 * time.Microsecond, 43 * time.Millisecond}[random.Intn(10)/9] + time.Duration(random.Intn(5000))
		},
		"under a microsec.": func() time.Duration { return time.Duration(random.Intn(900)) },
		"a few very slow": func() time.Duration {
			return time.Duration(random.Int63n(int64(20*time.Second))) + time.Minute*time.Duration(random.Intn(50)/49)
		},
	}
	for name, draw := range spreads {
		for _, howMany := range []int{1, 2, 3, 10, 101, 5000} {
			endpoint := NewRequests().Endpoint(name)
			times := make([]time.Duration, howMany)
			longest := time.Duration(0)
			for i := range times {
				times[i] = draw()
				longest = max(longest, times[i])
				endpoint.Record(200, times[i], 0, 0)
			}
			count := endpoint.Count()
			if count.Requests != uint64(howMany) || count.Longest != longest {
				t.Errorf("%s, %d times: %d requests, the longest %s, want %s", name, howMany, count.Requests, count.Longest, longest)
			}
			for _, check := range []struct {
				percent int
				got     time.Duration
			}{{50, count.Median}, {95, count.P95}} {
				want := exact(times, check.percent)
				// Under the first limit all that is known is that it is under it.
				allowed := max(want/8, time.Duration(1)<<lowBit)
				if want >= time.Duration(1)<<highBit {
					allowed, want = 0, longest // past the last limit the answer is the longest
				}
				if difference := check.got - want; difference > allowed || difference < -allowed || check.got > longest {
					t.Errorf("%s, %d times, %d%%: %s, and the times say %s (longest %s)", name, howMany, check.percent, check.got, want, longest)
				}
			}
			if count.Median > count.P95 {
				t.Errorf("%s, %d times: the median %s is over the 95th percentile %s", name, howMany, count.Median, count.P95)
			}
		}
	}
}

func TestRecord(t *testing.T) {
	requests := NewRequests()
	before := time.Now()
	if since := requests.Since(); since.After(before) || before.Sub(since) > time.Minute {
		t.Errorf("counting since %s", since)
	}
	first, second := requests.Endpoint("GET /a"), requests.Endpoint("POST /b")
	if listed := requests.Endpoints(); len(listed) != 2 || listed[0] != first || listed[1] != second || first.Name() != "GET /a" || second.Name() != "POST /b" {
		t.Fatalf("the endpoints: %v", listed)
	}
	// Nothing yet: zeros, and no time made up.
	if count := first.Count(); count != (Count{}) {
		t.Errorf("before any request: %+v", count)
	}

	for _, answered := range []struct {
		status         int
		took           time.Duration
		sent, received int64
	}{
		{200, 300 * time.Microsecond, 1000, 0},
		{200, 500 * time.Microsecond, 2000, 0},
		{404, 20 * time.Microsecond, 90, 0},
		{400, 30 * time.Microsecond, 110, 40},
		{422, 2 * time.Millisecond, 100, 0},
		{499, 0, 0, 0},
		{500, 7 * time.Millisecond, 95, 0},
		{503, -time.Second, -5, -9}, // a clock that went back, and sizes that make no sense: counted as nothing
		{301, time.Microsecond, 0, 0},
		{100, time.Microsecond, 0, 0},
	} {
		first.Record(answered.status, answered.took, answered.sent, answered.received)
	}
	count := first.Count()
	if count.Requests != 10 || count.ClientErrors != 4 || count.ServerErrors != 2 || count.BytesSent != 3395 || count.BytesReceived != 40 || count.Longest != 7*time.Millisecond {
		t.Errorf("after ten requests: %+v", count)
	}
	// The other endpoint was not touched.
	if count := second.Count(); count != (Count{}) {
		t.Errorf("the endpoint nothing was sent to: %+v", count)
	}
}

// Many goroutines counting at once lose nothing, and whoever reads while
// they count never sees more errors than requests, nor a time over the
// longest.
func TestRecordFromManyGoroutines(t *testing.T) {
	const goroutines, each = 16, 5000
	endpoint := NewRequests().Endpoint("GET /busy")
	stop := make(chan struct{})
	watched := make(chan string, 1)
	go func() {
		defer close(watched)
		for {
			select {
			case <-stop:
				return
			default:
			}
			if count := endpoint.Count(); count.ClientErrors+count.ServerErrors > count.Requests || count.Median > count.Longest || count.P95 > count.Longest || count.Median > count.P95 {
				watched <- "while counting: " + count.Median.String() + " " + count.P95.String() + " " + count.Longest.String()
				return
			}
		}
	}()
	var wait sync.WaitGroup
	for g := 0; g < goroutines; g++ {
		wait.Add(1)
		go func(g int) {
			defer wait.Done()
			for i := 0; i < each; i++ {
				endpoint.Record(400+100*(i%2), time.Duration(g*each+i)*time.Microsecond, 10, 3)
			}
		}(g)
	}
	wait.Wait()
	close(stop)
	if seen := <-watched; seen != "" {
		t.Error(seen)
	}
	count := endpoint.Count()
	const total = goroutines * each
	if count.Requests != total || count.ClientErrors != total/2 || count.ServerErrors != total/2 || count.BytesSent != 10*total || count.BytesReceived != 3*total ||
		count.Longest != (total-1)*time.Microsecond {
		t.Errorf("after %d requests: %+v", total, count)
	}
}

func TestRecordAllocatesNothing(t *testing.T) {
	endpoint := NewRequests().Endpoint("GET /a")
	if allocations := testing.AllocsPerRun(1000, func() { endpoint.Record(200, 310*time.Microsecond, 1200, 0) }); allocations != 0 {
		t.Errorf("counting a request allocates %v times", allocations)
	}
	if allocations := testing.AllocsPerRun(100, func() { endpoint.Count() }); allocations != 0 {
		t.Errorf("reading the totals allocates %v times", allocations)
	}
}

func BenchmarkRecord(b *testing.B) {
	endpoint := NewRequests().Endpoint("GET /a")
	b.RunParallel(func(run *testing.PB) {
		took := 100 * time.Microsecond
		for run.Next() {
			took += 37 * time.Nanosecond
			endpoint.Record(200, took, 1200, 0)
		}
	})
}

func BenchmarkCount(b *testing.B) {
	endpoint := NewRequests().Endpoint("GET /a")
	for i := 0; i < 10000; i++ {
		endpoint.Record(200, time.Duration(i)*time.Microsecond, 1200, 0)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		endpoint.Count()
	}
}
