package metrics

import (
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"
)

func TestPages(t *testing.T) {
	before := time.Now()
	pages := NewPages()
	if pages.Since().Before(before) || pages.Since().After(time.Now()) || len(pages.All()) != 0 {
		t.Fatalf("new counters: since %s, %d pages", pages.Since(), len(pages.All()))
	}
	home, panel, game := pages.Page("/"), pages.Page("/painel/rota/"), pages.Page("/jogo/")
	if all := pages.All(); len(all) != 3 || all[0] != home || all[1] != panel || all[2] != game || home.Path() != "/" || panel.Path() != "/painel/rota/" {
		t.Fatalf("the pages, in the order they were added: %v", all)
	}

	// A page nobody opened: nothing, and no moment.
	if count := game.Count(); count != (PageCount{}) || !count.Last.IsZero() {
		t.Errorf("a page nobody opened: %+v", count)
	}

	// Opened twice by somebody and three times by programs: the moment is
	// that of the last somebody, to the second and in UTC.
	morning := time.Date(2026, 12, 2, 9, 30, 15, 700_000_000, time.FixedZone("-03", -3*60*60))
	home.Open(morning, false)
	home.Open(morning.Add(-time.Hour), true)
	home.Open(morning.Add(2*time.Hour), false)
	home.Open(morning.Add(5*time.Hour), true)
	home.Open(morning.Add(6*time.Hour), true)
	want := PageCount{Opened: 2, ByRobots: 3, Last: time.Date(2026, 12, 2, 14, 30, 15, 0, time.UTC)}
	if count := home.Count(); count != want || count.Last.Location() != time.UTC {
		t.Errorf("the home page: %+v, want %+v", count, want)
	}
	// The other pages know nothing of it.
	if panel.Count() != (PageCount{}) {
		t.Errorf("a page beside one that was opened: %+v", panel.Count())
	}

	// Opened by programs alone: counted beside, and never opened.
	panel.Open(morning, true)
	if count := panel.Count(); count.Opened != 0 || count.ByRobots != 1 || !count.Last.IsZero() {
		t.Errorf("a page only programs fetched: %+v", count)
	}

	// An opening that ended before another that was counted first does not
	// take the moment back.
	home.Open(morning, false)
	if count := home.Count(); count.Opened != 3 || !count.Last.Equal(want.Last) {
		t.Errorf("after an earlier opening counted later: %+v", count)
	}
}

// TestPagesFromManyGoroutines opens one page from many goroutines at once:
// every opening is counted, and the moment is that of the latest.
func TestPagesFromManyGoroutines(t *testing.T) {
	const goroutines, each = 16, 5000
	page := NewPages().Page("/")
	start := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	var gate, done sync.WaitGroup
	gate.Add(1)
	for g := 0; g < goroutines; g++ {
		done.Add(1)
		go func(g int) {
			defer done.Done()
			gate.Wait()
			for i := 0; i < each; i++ {
				page.Open(start.Add(time.Duration(g*each+i)*time.Second), i%5 == 0)
				if count := page.Count(); count.Opened > 0 && count.Last.IsZero() {
					t.Error("a page told as opened and never opened")
					return
				}
			}
		}(g)
	}
	gate.Done()
	done.Wait()
	count := page.Count()
	latest := start.Add(time.Duration(goroutines*each-1) * time.Second)
	if count.Opened != goroutines*each*4/5 || count.ByRobots != goroutines*each/5 || !count.Last.Equal(latest) {
		t.Errorf("%+v, want %d openings, %d by programs, the last at %s", count, goroutines*each*4/5, goroutines*each/5, latest)
	}
}

// TestPageOpenedAndItsMoment reads a page while it is opened for the first
// time, over and over with a page that was never opened: it is told as
// never opened, with no moment, or as opened, with one. Never as opened
// with no moment, nor with a moment and not opened.
func TestPageOpenedAndItsMoment(t *testing.T) {
	if runtime.GOMAXPROCS(0) < 2 {
		t.Skip("with one processor the opening and the reading cannot be made to meet")
	}
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	for round := 0; round < 20000; round++ {
		page := NewPages().Page("/")
		var ready, over atomic.Bool
		seen := make(chan PageCount, 1)
		go func() {
			ready.Store(true)
			// It reads until it sees the page opened, or something that
			// cannot be, or until the opening is over and it saw neither.
			for {
				count := page.Count()
				if (count.Opened == 0) != count.Last.IsZero() || count.Opened > 0 || over.Load() {
					seen <- count
					return
				}
			}
		}()
		for !ready.Load() {
			runtime.Gosched()
		}
		page.Open(now, false)
		over.Store(true)
		if count := <-seen; (count.Opened == 0) != count.Last.IsZero() {
			t.Fatalf("round %d: a page told as opened %d times, the last at %s", round, count.Opened, count.Last)
		}
		if count := page.Count(); count.Opened != 1 || !count.Last.Equal(now) {
			t.Fatalf("round %d: after it was opened once, the page is told as opened %d times, the last at %s", round, count.Opened, count.Last)
		}
	}
}

func TestPagesAreSmallAndFree(t *testing.T) {
	if size := unsafe.Sizeof(Page{}); size != 40 {
		t.Errorf("a page takes %d bytes: the note says 40", size)
	}
	page := NewPages().Page("/")
	now := time.Now()
	if allocations := testing.AllocsPerRun(1000, func() { page.Open(now, false); page.Open(now, true); page.Count() }); allocations != 0 {
		t.Errorf("counting an opening allocates %v times", allocations)
	}
}

func BenchmarkPageOpen(b *testing.B) {
	page := NewPages().Page("/")
	now := time.Now()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		page.Open(now, false)
	}
}
