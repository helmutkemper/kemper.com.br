// Package limit says how much each visitor may ask of a server.
//
// A visitor has a budget: so many requests at once, and one more given back
// every so often, up to that many again. Someone using the site by hand
// never reaches the end of it; a program asking as fast as it can does in a
// moment, and from then on gets through only at the pace the budget is
// given back. Nothing here knows what is being asked.
//
// A visitor is an address. An IPv4 address is one visitor. An IPv6 network
// gives each of its users a /64, sixteen million million million addresses
// to choose from, so the /64 is the visitor.
//
// Everything is kept in memory, in a table that has a most it can hold. An
// address is kept only while its budget is not whole: within a minute of
// being whole again it is forgotten. It is never written anywhere and no
// function of this package tells it.
package limit

import (
	"math"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"
)

// Most is how many visitors a Limit follows at once. With that many who all
// asked in the last moments, one more is turned away until one of them is
// forgotten: about 400 KB is the most a Limit takes.
const Most = 4096

// tidy is how often the visitors whose budget is whole again are forgotten.
const tidy = time.Minute

// account is what a visitor had left of the budget at a certain moment.
type account struct {
	left float64       // requests it could still make then
	at   time.Duration // that moment, counted from when the limit started
}

// Limit is a budget, and what each visitor has left of it. Its methods may
// be called from many goroutines at once.
type Limit struct {
	atOnce    int
	perMinute int
	each      float64 // nanoseconds for one request to be given back

	since   time.Time
	refused atomic.Uint64

	hold     sync.Mutex // held for what is below
	visitors map[netip.Addr]account
	most     int
	tidied   time.Duration // when the whole budgets were last forgotten
	room     time.Duration // before this moment no budget is whole: there is nobody to forget
}

// New returns a limit of atOnce requests at once and perMinute given back
// every minute, evenly. It returns nil, the limit that lets everything
// pass, when either is not more than zero.
func New(atOnce, perMinute int) *Limit {
	if atOnce <= 0 || perMinute <= 0 {
		return nil
	}
	return &Limit{
		atOnce: atOnce, perMinute: perMinute, each: float64(time.Minute) / float64(perMinute),
		since: time.Now(), visitors: make(map[netip.Addr]account), most: Most,
	}
}

// AtOnce returns how many requests a visitor may make at once, having asked
// nothing for a while.
func (l *Limit) AtOnce() int { return l.atOnce }

// PerMinute returns how many requests are given back to a visitor every
// minute.
func (l *Limit) PerMinute() int { return l.perMinute }

// Since returns when the limit started to count.
func (l *Limit) Since() time.Time { return l.since }

// Refused returns how many requests were turned away since then.
func (l *Limit) Refused() uint64 { return l.refused.Load() }

// Allow takes one request out of what a visitor has left, at a certain
// moment, and returns zero. With nothing left it takes nothing and returns
// how long it is until the visitor has one request again: the request is to
// be turned away. A nil limit allows everything.
func (l *Limit) Allow(visitor netip.Addr, now time.Time) time.Duration {
	if l == nil {
		return 0
	}
	at := now.Sub(l.since)

	l.hold.Lock()
	defer l.hold.Unlock()
	if at-l.tidied >= tidy {
		l.forget(at)
	}
	had, known := l.visitors[visitor]
	if !known {
		if len(l.visitors) >= l.most && (at < l.room || l.forget(at) == 0) {
			// Too many visitors at once to follow one more, and nobody to
			// forget: letting it pass unseen would be no limit at all.
			l.refused.Add(1)
			return time.Second
		}
		had = account{left: float64(l.atOnce), at: at}
	}
	left := l.leftAt(had, at)
	if left < 1 {
		l.refused.Add(1)
		// Rounded up, to a nanosecond at least: zero means allowed.
		return time.Duration(math.Ceil((1 - left) * l.each))
	}
	l.visitors[visitor] = account{left: left - 1, at: at}
	return 0
}

// leftAt returns what an account has left at a moment: what it had, and
// what was given back since, up to the whole budget.
func (l *Limit) leftAt(had account, at time.Duration) float64 {
	return min(float64(l.atOnce), had.left+float64(max(at-had.at, 0))/l.each)
}

// forget drops the visitors whose budget is whole again, which are as if
// they had never asked, and returns how many they were. It also finds when
// the first of those it keeps will have a whole budget: looking for someone
// to forget before that is the whole table read for nothing, and a table
// that is full is read at every request of a new visitor. The lock is held.
func (l *Limit) forget(at time.Duration) int {
	l.tidied = at
	dropped := 0
	first := time.Duration(-1)
	for visitor, had := range l.visitors {
		if l.leftAt(had, at) >= float64(l.atOnce) {
			delete(l.visitors, visitor)
			dropped++
			continue
		}
		whole := had.at + time.Duration((float64(l.atOnce)-had.left)*l.each) + 1
		if first < 0 || whole < first {
			first = whole
		}
	}
	l.room = first
	return dropped
}

// Visitor returns the visitor a request came from, given the address of the
// other end of its connection as net/http has it, "203.0.113.7:51324" or
// "[2001:db8::1]:51324": the IPv4 address, or the /64 of the IPv6 one. What
// is not such an address is the visitor with no address, one for all.
func Visitor(remoteAddr string) netip.Addr {
	from, err := netip.ParseAddrPort(remoteAddr)
	if err != nil {
		return netip.Addr{}
	}
	address := from.Addr().Unmap()
	if address.Is4() {
		return address
	}
	network, _ := address.Prefix(64) // 64 is always a length an IPv6 address has; the zone, if there is one, goes
	return network.Addr()
}

// Seconds returns a wait in whole seconds, rounded up and at least one: the
// number that goes in Retry-After. Asking again after them is never too
// early.
func Seconds(wait time.Duration) int {
	return max(int((wait+time.Second-1)/time.Second), 1)
}
