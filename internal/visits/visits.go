// Package visits counts who came to the pages of a site: for each day, how
// many pages were opened and by how many visitors, under the mark each
// visitor arrived with.
//
// The mark is what a link to the site carries for its owner to know where a
// visit came from: "?de=vaga-x" in the address. A visitor that arrives with
// a mark keeps it for the day, on every page it opens, with or without the
// mark in the address. Programs that fetch pages by themselves, which say
// so in their name, are counted apart.
//
// A visitor is an address, and the address is not kept. It is turned into a
// number with a key that is drawn when the day starts, lives only in the
// memory of the program and is thrown away when the day ends: the numbers
// of one day say nothing on the next, and nothing that is written tells who
// came. What is written is four things a line:
//
//	day,from,pages,visitors
//	2026-11-23,,12,5
//	2026-11-23,vaga-x,7,2
//	2026-11-23,(robots),40,6
//
// A day is a day in Brasília. From is the mark, nothing for the visits with
// none, "(robots)" for the programs and "(others)" for the marks beyond the
// most a day keeps. The file is written a few seconds after a page is
// counted, whole, to another name that then takes its place: a reader never
// finds half of it. The days that are over are never written again, only
// copied.
package visits

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"hash/maphash"
	"io"
	"io/fs"
	"log"
	"net/netip"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// File is the name of the file of the visits in a data folder; while it is
// written, the new one is beside it with ".new" after the name.
const File = "visits.csv"

const (
	// MostVisitors is how many visitors are told apart in a day, and
	// MostMarks how many marks. Beyond the first the pages go on being
	// counted and the visitors do not; beyond the second the marks are
	// counted together. With both full a Counter takes about 600 KB.
	MostVisitors = 20000
	MostMarks    = 100

	header = "day,from,pages,visitors\n"
	others = "(others)"
	robots = "(robots)"

	// Where the three that are always there stand in the lists of a day.
	unmarked, ofOthers, ofRobots = 0, 1, 2
)

// brasilia is the clock a day is counted by: three hours behind UTC all
// year, with no time zone file to be found on the machine.
var brasilia = time.FixedZone("-03", -3*60*60)

// dayOf returns the day a moment is in, as it is written.
func dayOf(now time.Time) string { return now.In(brasilia).Format("2006-01-02") }

// count is what one line tells.
type count struct{ pages, visitors uint64 }

// Counter counts the visits and keeps them in a file. Its methods may be
// called from many goroutines at once.
type Counter struct {
	path  string
	delay time.Duration // from a page counted until the file is written

	writing sync.Mutex // held while the file is written or read

	hold sync.Mutex // held for what is below
	// The day going on: its key, the visitors seen, each under the place of
	// its mark in the two lists, and the lists.
	day   string
	seed  maphash.Seed
	seen  map[uint64]int32
	names []string
	tally []count
	place map[string]int32
	most  int // of visitors

	past      int64  // bytes at the start of the file that are of days over, and are never written again
	closed    []byte // what comes after them and is not in the file yet: the first line of a new file, the lines of days that ended
	scheduled bool   // a page was counted, and the file is about to be written
	stale     bool   // the last writing failed: the file is to be written even with no other page
	timer     *time.Timer
	failed    bool // and the log has said so
}

// Open returns a counter that keeps its counts in a file, which need not
// exist yet. What the file has of the day going on is counted on from; the
// visitors of that day are not known any more, and one that comes back is
// counted again. The file is written ten seconds after a page is counted.
func Open(path string, now time.Time) (*Counter, error) {
	c := &Counter{path: path, delay: 10 * time.Second, most: MostVisitors}
	c.start(dayOf(now))

	content, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	// The lines of other days are kept as they are, whatever they say; those
	// of today are read, and written again from what is counted.
	kept := []byte(header)
	lines := bufio.NewScanner(bytes.NewReader(content))
	for first := true; lines.Scan(); first = false {
		line := lines.Text()
		if first && line+"\n" == header || line == "" {
			continue
		}
		day, from, counted, ok := read(line)
		if !ok || day != c.day {
			kept = append(append(kept, line...), '\n')
			continue
		}
		at := c.placeOf(from)
		c.tally[at].pages += counted.pages
		c.tally[at].visitors += counted.visitors
	}
	if err := lines.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if bytes.HasPrefix(content, kept) {
		c.past = int64(len(kept))
	} else {
		// A new file, or one that is not as this writes it: all of it is
		// written, when there is a page to write.
		c.closed = kept
	}
	return c, nil
}

// start begins a day with nothing counted.
func (c *Counter) start(day string) {
	c.day = day
	c.seed = maphash.MakeSeed()
	c.seen = map[uint64]int32{}
	c.names = []string{"", others, robots}
	c.tally = make([]count, 3)
	c.place = map[string]int32{"": unmarked, others: ofOthers, robots: ofRobots}
}

// placeOf returns where a mark stands in the lists of the day, giving it a
// place when it has none; the marks beyond the most a day keeps stand
// together.
func (c *Counter) placeOf(mark string) int32 {
	if at, known := c.place[mark]; known {
		return at
	}
	if len(c.names)-3 >= MostMarks {
		return ofOthers
	}
	at := int32(len(c.names))
	c.names = append(c.names, mark)
	c.tally = append(c.tally, count{})
	c.place[mark] = at
	return at
}

// Page counts one page opened by a visitor at a certain moment. Mark is
// what Mark made of the address of the page; robot, what Robot said of who
// asked for it.
func (c *Counter) Page(visitor netip.Addr, robot bool, mark string, now time.Time) {
	day := dayOf(now)
	c.hold.Lock()
	defer c.hold.Unlock()
	if day != c.day {
		c.closed = c.lines(c.closed)
		c.start(day)
	}
	arrived := int32(ofRobots)
	if !robot {
		arrived = c.placeOf(mark)
	}
	// The number a visitor is known by today. A program and a person at the
	// same address are two.
	address := visitor.As16()
	var told [17]byte
	copy(told[:], address[:])
	if robot {
		told[16] = 1
	}
	key := maphash.Bytes(c.seed, told[:])

	at, known := c.seen[key]
	switch {
	case !known && len(c.seen) < c.most:
		at = arrived
		c.seen[key] = at
		c.tally[at].visitors++
	case !known:
		at = arrived // too many to tell apart: the page is counted, the visitor is not
	case at == unmarked && arrived != unmarked:
		// It came with no mark and now has one: it is a visitor of the mark.
		c.tally[unmarked].visitors--
		c.tally[arrived].visitors++
		at = arrived
		c.seen[key] = at
	}
	c.tally[at].pages++

	if !c.scheduled {
		c.scheduled = true
		c.timer = time.AfterFunc(c.delay, func() { c.Flush() })
	}
}

// lines adds the lines of the day going on to a text: the visits with no
// mark, the marks in the order of the alphabet, then the others and the
// programs. A line with nothing counted is not written.
func (c *Counter) lines(text []byte) []byte {
	marks := append([]string(nil), c.names[3:]...)
	sort.Strings(marks)
	for _, name := range append(append([]string{""}, marks...), others, robots) {
		counted := c.tally[c.place[name]]
		if counted.pages == 0 && counted.visitors == 0 {
			continue
		}
		text = append(text, c.day...)
		text = append(append(append(text, ','), name...), ',')
		text = strconv.AppendUint(text, counted.pages, 10)
		text = append(text, ',')
		text = strconv.AppendUint(text, counted.visitors, 10)
		text = append(text, '\n')
	}
	return text
}

// read takes a line of the file apart.
func read(line string) (day, from string, counted count, ok bool) {
	fields := strings.Split(line, ",")
	if len(fields) != 4 {
		return "", "", count{}, false
	}
	if _, err := time.Parse("2006-01-02", fields[0]); err != nil {
		return "", "", count{}, false
	}
	pages, err1 := strconv.ParseUint(fields[2], 10, 64)
	visitors, err2 := strconv.ParseUint(fields[3], 10, 64)
	if err1 != nil || err2 != nil || fields[1] != "" && fields[1] != others && fields[1] != robots && Mark(fields[1]) != fields[1] {
		return "", "", count{}, false
	}
	return fields[0], fields[1], count{pages, visitors}, true
}

// Flush writes the file now, if there is anything it does not have.
func (c *Counter) Flush() error {
	c.writing.Lock()
	defer c.writing.Unlock()

	c.hold.Lock()
	if c.timer != nil {
		c.timer.Stop()
	}
	pending := c.scheduled || c.stale
	c.scheduled = false
	closed := len(c.closed)
	tail := c.lines(append([]byte(nil), c.closed...))
	past := c.past
	c.hold.Unlock()
	if !pending {
		return nil
	}

	err := c.write(past, tail)
	anew := past > 0 && errors.Is(err, fs.ErrNotExist)
	if anew {
		// The file was taken away while the program ran: a new one, with
		// what is in memory. The days it had went with it.
		tail = append([]byte(header), tail...)
		err = c.write(0, tail)
	}

	c.hold.Lock()
	defer c.hold.Unlock()
	if err != nil {
		// Nothing is lost but the writing: the counts stay in memory, and
		// the file is written again after the next page, or at the end.
		if !c.failed {
			log.Printf("visits: %v; the counts are kept in memory and written when the file can be", err)
		}
		c.failed, c.stale = true, true
		return err
	}
	c.failed, c.stale = false, false
	if anew {
		c.past = int64(len(header))
	}
	c.past += int64(closed)
	c.closed = append([]byte(nil), c.closed[closed:]...)
	return nil
}

// write puts in the place of the file one with its first bytes, those of
// the days that are over, and a new end.
func (c *Counter) write(past int64, tail []byte) error {
	fresh, err := os.OpenFile(c.path+".new", os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	defer fresh.Close()
	if past > 0 {
		old, err := os.Open(c.path)
		if err != nil {
			return err
		}
		_, err = io.CopyN(fresh, old, past)
		old.Close()
		if err != nil {
			return fmt.Errorf("%s: %w", c.path, err)
		}
	}
	if _, err := fresh.Write(tail); err != nil {
		return err
	}
	if err := fresh.Sync(); err != nil {
		return err
	}
	if err := fresh.Close(); err != nil {
		return err
	}
	return os.Rename(c.path+".new", c.path)
}

// Export writes everything that was counted, the days in the file and what
// is only in memory yet, as the file would have it.
func (c *Counter) Export(w io.Writer) error {
	c.writing.Lock()
	c.hold.Lock()
	tail := c.lines(append([]byte(nil), c.closed...))
	past := c.past
	c.hold.Unlock()
	var kept []byte
	var err error
	if past > 0 {
		kept = make([]byte, past)
		var old *os.File
		if old, err = os.Open(c.path); err == nil {
			_, err = io.ReadFull(old, kept)
			old.Close()
		}
		if errors.Is(err, fs.ErrNotExist) {
			kept, err = []byte(header), nil // taken away while the program ran: what is in memory is all there is
		}
	}
	c.writing.Unlock()
	if err != nil {
		return fmt.Errorf("%s: %w", c.path, err)
	}
	if _, err := w.Write(kept); err != nil {
		return err
	}
	_, err = w.Write(tail)
	return err
}

// Close writes what the file does not have yet. The counter is not to be
// used after it.
func (c *Counter) Close() error { return c.Flush() }

// Mark returns the mark an address carries, given the value of its "de":
// up to 32 letters, digits, "-" and "_", in small letters. Anything else is
// no mark, and no mark is the empty text.
func Mark(value string) string {
	if len(value) == 0 || len(value) > 32 {
		return ""
	}
	small := []byte(value)
	for i, letter := range small {
		switch {
		case letter >= 'A' && letter <= 'Z':
			small[i] = letter + 'a' - 'A'
		case letter >= 'a' && letter <= 'z', letter >= '0' && letter <= '9', letter == '-', letter == '_':
		default:
			return ""
		}
	}
	return string(small)
}

// programs are pieces of the names by which programs that fetch pages by
// themselves are known: the ones that read the web, the ones that show a
// link before it is followed, the ones that watch whether a site is up, and
// the tools pages are fetched with from a terminal or a script.
var programs = []string{"bot", "crawl", "spider", "slurp", "preview", "facebookexternalhit", "whatsapp", "monitor", "pingdom", "uptime", "lighthouse", "headless",
	"curl", "wget", "python", "go-http-client", "okhttp", "java/", "libwww", "scrapy", "httpclient"}

// Robot says whether whoever asked for a page is a program that fetches
// pages by itself, given the name it sent as User-Agent. One that sends no
// name is.
func Robot(userAgent string) bool {
	if userAgent == "" {
		return true
	}
	name := strings.ToLower(userAgent)
	for _, piece := range programs {
		if strings.Contains(name, piece) {
			return true
		}
	}
	return false
}
