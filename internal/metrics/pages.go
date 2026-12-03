package metrics

import (
	"sync/atomic"
	"time"
)

// Page holds how many times one page of a site was opened, and when it last
// was. Its methods may be called from many goroutines at once.
//
// A page is opened each time it is sent: nobody is told apart, and the same
// reader who loads it twice opened it twice. The programs that fetch pages
// by themselves are counted beside, for the count of the openings to be of
// people as far as that can be known.
type Page struct {
	path string

	opened atomic.Uint64
	robots atomic.Uint64
	last   atomic.Int64 // when it was last opened by other than a program, in seconds since 1970; zero while it never was
}

// Path returns the address the page was named by.
func (p *Page) Path() string { return p.path }

// Open counts the page as opened at a certain moment: by a program that
// fetches pages by itself, when robot is true, and by somebody otherwise.
func (p *Page) Open(at time.Time, robot bool) {
	if robot {
		p.robots.Add(1)
		return
	}
	// The moment first, then the count: Count reads them the other way
	// round, and so never tells a page as opened and never opened.
	moment := at.Unix()
	for last := p.last.Load(); moment > last; last = p.last.Load() {
		if p.last.CompareAndSwap(last, moment) {
			break
		}
	}
	p.opened.Add(1)
}

// PageCount is how many times a page was opened since the counters started.
type PageCount struct {
	Opened   uint64    // by whoever did not say it was a program
	ByRobots uint64    // by programs that fetch pages by themselves
	Last     time.Time // when it was last opened by other than a program, in UTC and to the second; the zero time when it never was
}

// Count returns the totals of the page.
func (p *Page) Count() PageCount {
	count := PageCount{Opened: p.opened.Load(), ByRobots: p.robots.Load()}
	if last := p.last.Load(); count.Opened > 0 && last > 0 {
		count.Last = time.Unix(last, 0).UTC()
	}
	return count
}

// Pages counts the openings of a closed list of pages. The counters take 40
// bytes for each page and are in memory: they start at zero when the
// program starts.
type Pages struct {
	since time.Time
	pages []*Page
}

// NewPages returns counters with no page yet, started now.
func NewPages() *Pages { return &Pages{since: time.Now()} }

// Page adds a page and returns its counters. The pages are added while the
// server is being put together, before the first request: adding one is not
// safe while another goroutine uses the list.
func (p *Pages) Page(path string) *Page {
	page := &Page{path: path}
	p.pages = append(p.pages, page)
	return page
}

// All returns the pages, in the order they were added.
func (p *Pages) All() []*Page { return p.pages }

// Since returns when the counters started.
func (p *Pages) Since() time.Time { return p.since }
