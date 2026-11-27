package limit

import (
	"net/netip"
	"sync"
	"testing"
	"time"
)

// started is when the limits of these tests started, and after(d) the moment
// d later.
var started = time.Date(2026, 11, 23, 15, 0, 0, 0, time.UTC)

func after(d time.Duration) time.Time { return started.Add(d) }

// limitOf returns a limit that started at that moment.
func limitOf(atOnce, perMinute int) *Limit {
	l := New(atOnce, perMinute)
	l.since = started
	return l
}

var (
	alice = netip.MustParseAddr("203.0.113.7")
	bob   = netip.MustParseAddr("198.51.100.20")
)

func TestBudget(t *testing.T) {
	l := limitOf(5, 60) // five at once, one more each second

	// Five at once pass, the sixth does not: one is given back in a second.
	for i := 1; i <= 5; i++ {
		if wait := l.Allow(alice, after(0)); wait != 0 {
			t.Fatalf("request %d of 5 at once: turned away for %v", i, wait)
		}
	}
	if wait := l.Allow(alice, after(0)); wait != time.Second {
		t.Fatalf("the sixth at once: wait of %v, want a second", wait)
	}
	// The wait gets shorter as the time passes, and is never zero.
	if wait := l.Allow(alice, after(400*time.Millisecond)); wait != 600*time.Millisecond {
		t.Errorf("0.4 s later: wait of %v, want 0.6 s", wait)
	}
	if wait := l.Allow(alice, after(time.Second-time.Nanosecond)); wait != time.Nanosecond {
		t.Errorf("a nanosecond before the second: wait of %v, want a nanosecond", wait)
	}
	// Asking while turned away takes nothing: at the second, one passes.
	if wait := l.Allow(alice, after(time.Second)); wait != 0 {
		t.Errorf("after a second: turned away for %v", wait)
	}
	if wait := l.Allow(alice, after(time.Second)); wait == 0 {
		t.Error("after a second two passed: only one was given back")
	}
	// At the pace it is given back, it goes on for ever.
	for i := 2; i <= 30; i++ {
		if wait := l.Allow(alice, after(time.Duration(i)*time.Second)); wait != 0 {
			t.Fatalf("one a second, second %d: turned away for %v", i, wait)
		}
	}
	// What is given back stops at the whole budget: after a long rest, five
	// at once and no more.
	for i := 1; i <= 5; i++ {
		if wait := l.Allow(alice, after(time.Hour)); wait != 0 {
			t.Fatalf("after an hour, request %d of 5: turned away for %v", i, wait)
		}
	}
	if wait := l.Allow(alice, after(time.Hour)); wait == 0 {
		t.Error("after an hour six passed at once")
	}
	// Half a budget back in half the time.
	if wait := l.Allow(alice, after(time.Hour+2500*time.Millisecond)); wait != 0 {
		t.Error("2.5 s later: the first of two turned away")
	}
	if wait := l.Allow(alice, after(time.Hour+2500*time.Millisecond)); wait != 0 {
		t.Error("2.5 s later: the second of two turned away")
	}
	if wait := l.Allow(alice, after(time.Hour+2500*time.Millisecond)); wait != 500*time.Millisecond {
		t.Errorf("2.5 s later, the third: wait of %v, want 0.5 s", wait)
	}

	if got := l.Refused(); got != 6 {
		t.Errorf("%d turned away, want 6", got)
	}
	if l.AtOnce() != 5 || l.PerMinute() != 60 || !l.Since().Equal(started) {
		t.Errorf("the limit tells %d at once, %d a minute, since %v", l.AtOnce(), l.PerMinute(), l.Since())
	}
}

func TestEachVisitorHasItsOwn(t *testing.T) {
	l := limitOf(3, 60)
	for i := 0; i < 3; i++ {
		l.Allow(alice, after(0))
	}
	if l.Allow(alice, after(0)) == 0 {
		t.Fatal("alice passed a fourth time")
	}
	for i := 1; i <= 3; i++ {
		if wait := l.Allow(bob, after(0)); wait != 0 {
			t.Errorf("bob, request %d: turned away for %v because of alice", i, wait)
		}
	}
	// A clock that went back gives nothing and takes nothing.
	if l.Allow(alice, after(-time.Hour)) == 0 {
		t.Error("alice passed with the clock set back")
	}
	if l.Allow(alice, after(time.Second)) != 0 {
		t.Error("alice turned away a second later")
	}
	if l.Allow(alice, after(500*time.Millisecond)) == 0 {
		t.Error("alice passed with the clock set half a second back")
	}
	if l.Allow(alice, after(1999*time.Millisecond)) == 0 || l.Allow(alice, after(2*time.Second)) != 0 {
		t.Error("the clock set back took something from alice, or gave her something: one request is hers again two seconds after the start")
	}
}

// What is given back stops at the whole budget, also between two tidyings,
// when the visitor is still followed.
func TestWholeAndNoMore(t *testing.T) {
	l := limitOf(5, 60)
	if l.Allow(alice, after(0)) != 0 {
		t.Fatal("the first was turned away")
	}
	for i := 1; i <= 5; i++ {
		if wait := l.Allow(alice, after(30*time.Second)); wait != 0 {
			t.Fatalf("after 30 s, request %d of 5: turned away for %v", i, wait)
		}
	}
	if _, followed := l.visitors[alice]; !followed || l.tidied != 0 {
		t.Fatal("the visitor was forgotten in between: this test is of one that was not")
	}
	if wait := l.Allow(alice, after(30*time.Second)); wait != time.Second {
		t.Errorf("after 30 s, the sixth at once: wait of %v, want a second", wait)
	}
}

// A clock set back does not take from what a visitor has.
func TestClockSetBack(t *testing.T) {
	l := limitOf(3, 60)
	if l.Allow(alice, after(10*time.Second)) != 0 {
		t.Fatal("the first was turned away")
	}
	if wait := l.Allow(alice, after(5*time.Second)); wait != 0 {
		t.Errorf("with two left and the clock five seconds back: turned away for %v", wait)
	}
	if l.Allow(alice, after(5*time.Second)) != 0 || l.Allow(alice, after(5*time.Second)) == 0 {
		t.Error("with the clock back the visitor does not have what it had: one more, and no more")
	}
}

func TestSeconds(t *testing.T) {
	for _, c := range []struct {
		wait time.Duration
		want int
	}{{1, 1}, {time.Millisecond, 1}, {time.Second - 1, 1}, {time.Second, 1}, {time.Second + 1, 2}, {2500 * time.Millisecond, 3}, {time.Minute, 60}, {time.Minute + 1, 61}, {0, 1}} {
		if got := Seconds(c.wait); got != c.want {
			t.Errorf("Seconds(%v) = %d, want %d", c.wait, got, c.want)
		}
	}
}

// However fast the budget is given back, a visitor with nothing left is
// told to wait, and never that it may pass.
func TestWaitIsNeverZero(t *testing.T) {
	l := limitOf(1, 120_000_000_000) // one given back every half a nanosecond
	if l.Allow(alice, after(0)) != 0 {
		t.Fatal("the first was turned away")
	}
	if wait := l.Allow(alice, after(0)); wait <= 0 {
		t.Errorf("the second at the same instant: wait of %v", wait)
	}
}

func TestNoLimit(t *testing.T) {
	for _, numbers := range [][2]int{{0, 60}, {40, 0}, {0, 0}, {-1, 60}, {40, -5}} {
		l := New(numbers[0], numbers[1])
		if l != nil {
			t.Errorf("New(%d, %d) is a limit", numbers[0], numbers[1])
		}
		for i := 0; i < 1000; i++ {
			if l.Allow(alice, after(0)) != 0 {
				t.Fatalf("New(%d, %d) turned a request away", numbers[0], numbers[1])
			}
		}
	}
	if l := New(40, 240); l == nil || time.Since(l.Since()) > time.Minute || time.Since(l.Since()) < 0 || l.Allow(alice, time.Now()) != 0 {
		t.Error("New(40, 240) is not a limit started now")
	}
}

// numbered returns the visitor with a number.
func numbered(n int) netip.Addr {
	return netip.AddrFrom4([4]byte{10, byte(n >> 16), byte(n >> 8), byte(n)})
}

func TestForgetting(t *testing.T) {
	l := limitOf(2, 60) // a budget is whole again two seconds after two requests
	for n := 0; n < 100; n++ {
		l.Allow(numbered(n), after(0))
	}
	if len(l.visitors) != 100 {
		t.Fatalf("%d visitors followed, want 100", len(l.visitors))
	}
	// Nothing is forgotten on the way: not before a minute has passed.
	l.Allow(alice, after(30*time.Second))
	if len(l.visitors) != 101 {
		t.Errorf("after 30 s: %d visitors followed, want 101", len(l.visitors))
	}
	// A minute after the start whoever has a whole budget is forgotten: all
	// but the one that asks now.
	l.Allow(bob, after(time.Minute))
	if len(l.visitors) != 1 {
		t.Errorf("after a minute: %d visitors followed, want only the one asking", len(l.visitors))
	}
	if _, kept := l.visitors[bob]; !kept {
		t.Error("the one asking was forgotten")
	}
	// A visitor that was forgotten has the whole budget, as it would have.
	if l.Allow(numbered(7), after(time.Minute)) != 0 || l.Allow(numbered(7), after(time.Minute)) != 0 || l.Allow(numbered(7), after(time.Minute)) == 0 {
		t.Error("a forgotten visitor does not have a budget of two")
	}
	// One that is still paying is kept through the tidying.
	l.Allow(alice, after(2*time.Minute-time.Second))
	l.Allow(alice, after(2*time.Minute-time.Second))
	l.Allow(bob, after(2*time.Minute))
	if _, kept := l.visitors[alice]; !kept {
		t.Error("a visitor with half a budget was forgotten")
	}
	if l.Allow(alice, after(2*time.Minute)) != 0 || l.Allow(alice, after(2*time.Minute)) == 0 {
		t.Error("the visitor kept through the tidying does not have one request, given back in the second that passed")
	}
}

func TestFullTable(t *testing.T) {
	l := limitOf(2, 60)
	l.most = 50
	const half = 500 * time.Millisecond // the visitors come from half a second on, a millisecond apart
	for n := 0; n < 50; n++ {
		if l.Allow(numbered(n), after(half+time.Duration(n)*time.Millisecond)) != 0 {
			t.Fatalf("visitor %d of 50 turned away", n)
		}
	}
	// One more than the table holds, while all the others still owe: turned
	// away for a second, counted, and not followed.
	if wait := l.Allow(alice, after(half+100*time.Millisecond)); wait != time.Second {
		t.Errorf("visitor 51: wait of %v, want a second", wait)
	}
	if len(l.visitors) != 50 || l.Refused() != 1 {
		t.Errorf("%d visitors followed and %d turned away, want 50 and 1", len(l.visitors), l.Refused())
	}
	// Those already followed go on as they were.
	if l.Allow(numbered(3), after(half+100*time.Millisecond)) != 0 {
		t.Error("a visitor already followed was turned away because the table is full")
	}
	// The table is not read again for nothing: the first budget to be whole
	// is that of visitor 0, a second after it asked.
	if l.room <= half+999*time.Millisecond || l.room > half+1001*time.Millisecond {
		t.Errorf("somebody to forget from %v on, want a second and a half", l.room)
	}
	tidied := l.tidied
	l.Allow(alice, after(half+900*time.Millisecond))
	if l.tidied != tidied || l.Refused() != 2 {
		t.Errorf("before anybody could be forgotten the table was read again (at %v, before at %v), or the visitor was not turned away (%d so far)", l.tidied, tidied, l.Refused())
	}
	// Once somebody has a whole budget there is room: visitors 0, 1 and 2
	// asked once, 0 to 2 ms after the start, and by 1.0025 s are whole again.
	// Visitor 3 asked twice and is not.
	if wait := l.Allow(alice, after(half+1002500*time.Microsecond)); wait != 0 {
		t.Errorf("with room again: turned away for %v", wait)
	}
	if len(l.visitors) != 48 {
		t.Errorf("%d visitors followed, want 48: three forgotten, one new", len(l.visitors))
	}
	for n := 0; n <= 3; n++ {
		if _, kept := l.visitors[numbered(n)]; kept != (n == 3) {
			t.Errorf("visitor %d kept: %v", n, kept)
		}
	}
}

func TestVisitor(t *testing.T) {
	for _, c := range []struct{ remote, want string }{
		{"203.0.113.7:51324", "203.0.113.7"},
		{"203.0.113.7:80", "203.0.113.7"},
		{"127.0.0.1:1", "127.0.0.1"},
		{"[::ffff:203.0.113.7]:51324", "203.0.113.7"}, // an IPv4 address on an IPv6 socket
		{"[2001:db8:12:34:aaaa:bbbb:cccc:dddd]:51324", "2001:db8:12:34::"},
		{"[2001:db8:12:34::1]:9", "2001:db8:12:34::"},
		{"[2001:db8:12:35::1]:9", "2001:db8:12:35::"},
		{"[fe80::1%eth0]:9", "fe80::"},
		{"[::1]:9", "::"},
	} {
		if got := Visitor(c.remote); got.String() != c.want {
			t.Errorf("Visitor(%q) = %v, want %s", c.remote, got, c.want)
		}
	}
	for _, remote := range []string{"", "@", "203.0.113.7", "example.com:80", "pipe"} {
		if got := Visitor(remote); got != (netip.Addr{}) {
			t.Errorf("Visitor(%q) = %v, want the visitor with no address", remote, got)
		}
	}
	// The visitor with no address has a budget like any other.
	l := limitOf(1, 60)
	if l.Allow(Visitor(""), after(0)) != 0 || l.Allow(Visitor("pipe"), after(0)) == 0 {
		t.Error("the visitor with no address does not have one budget")
	}
}

// Many goroutines at once: what passes is never more than the budget.
func TestAtOnce(t *testing.T) {
	l := limitOf(100, 60)
	var passed [4]int
	var wait sync.WaitGroup
	for g := range passed {
		wait.Add(1)
		go func() {
			defer wait.Done()
			for i := 0; i < 1000; i++ {
				if l.Allow(alice, after(0)) == 0 {
					passed[g]++
				}
				l.Allow(numbered(g*1000+i), after(0))
			}
		}()
	}
	wait.Wait()
	if total := passed[0] + passed[1] + passed[2] + passed[3]; total != 100 {
		t.Errorf("%d passed, want 100", total)
	}
	if got := l.Refused(); got != 3900 {
		t.Errorf("%d turned away, want 3900", got)
	}
}

// The room a limit takes with as many visitors as it follows.
func TestRoom(t *testing.T) {
	if testing.Short() {
		t.Skip("measures memory")
	}
	bytes := measure(func() any {
		l := limitOf(40, 240)
		for n := 0; n < Most; n++ {
			l.Allow(numbered(n), after(0))
		}
		return l
	})
	if bytes > 450_000 {
		t.Errorf("a full limit takes %d bytes, more than the 400 KB or so it is said to", bytes)
	}
	t.Logf("a limit with %d visitors takes %d bytes", Most, bytes)
}

func BenchmarkAllow(b *testing.B) {
	l := limitOf(40, 240)
	for n := 0; n < 1000; n++ {
		l.Allow(numbered(n), after(0))
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		l.Allow(numbered(i%1000), after(time.Duration(i)*time.Microsecond))
	}
}
