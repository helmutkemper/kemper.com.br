package visits

import (
	"bytes"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// on returns a moment of a day of November 2026, at an hour of Brasília.
func on(day, hour int) time.Time {
	return time.Date(2026, 11, day, hour, 0, 0, 0, brasilia)
}

var (
	alice = netip.MustParseAddr("203.0.113.7")
	bob   = netip.MustParseAddr("198.51.100.20")
	carol = netip.MustParseAddr("2001:db8:1:2::")
	fetch = netip.MustParseAddr("192.0.2.99")
)

// opened returns a counter on a file of a new folder, which writes only
// when it is told to.
func opened(t *testing.T, now time.Time) (*Counter, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), File)
	return reopened(t, path, now), path
}

func reopened(t *testing.T, path string, now time.Time) *Counter {
	t.Helper()
	c, err := Open(path, now)
	if err != nil {
		t.Fatal(err)
	}
	c.delay = time.Hour
	t.Cleanup(func() {
		c.hold.Lock()
		defer c.hold.Unlock()
		if c.timer != nil {
			c.timer.Stop()
		}
	})
	return c
}

// exported returns what a counter tells of everything it counted.
func exported(t *testing.T, c *Counter) string {
	t.Helper()
	var out bytes.Buffer
	if err := c.Export(&out); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

// written writes the file and returns what it holds.
func written(t *testing.T, c *Counter, path string) string {
	t.Helper()
	if err := c.Flush(); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path + ".new"); err == nil {
		t.Error("the file being written was left beside the file")
	}
	return string(content)
}

func TestCounting(t *testing.T) {
	c, path := opened(t, on(23, 9))

	// Nothing counted: nothing but the names of the columns, and no file
	// until something is written.
	if got := exported(t, c); got != header {
		t.Errorf("with nothing counted: %q", got)
	}
	if err := c.Flush(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err == nil {
		t.Error("a file with nothing counted")
	}

	// Alice opens three pages. Bob arrives by a link with a mark and opens
	// two more pages, whose addresses have no mark. Carol arrives by a link
	// with another mark. A program fetches four pages, one by a link with a
	// mark, and another program at the same address as Alice fetches one.
	for i := 0; i < 3; i++ {
		c.Page(alice, false, "", on(23, 10))
	}
	c.Page(bob, false, "vaga-x", on(23, 11))
	c.Page(bob, false, "", on(23, 11))
	c.Page(bob, false, "", on(23, 12))
	c.Page(carol, false, "acme_2", on(23, 12))
	for i := 0; i < 3; i++ {
		c.Page(fetch, true, "", on(23, 13))
	}
	c.Page(fetch, true, "vaga-x", on(23, 13))
	c.Page(alice, true, "", on(23, 13))
	const first = header +
		"2026-11-23,,3,1\n" +
		"2026-11-23,acme_2,1,1\n" +
		"2026-11-23,vaga-x,3,1\n" +
		"2026-11-23,(robots),5,2\n"
	if got := exported(t, c); got != first {
		t.Errorf("counted:\n%s\nwant:\n%s", got, first)
	}
	if got := written(t, c, path); got != first {
		t.Errorf("written:\n%s\nwant:\n%s", got, first)
	}

	// A mark stays with its visitor for the day: Bob, back by a link with
	// another mark, is still of the first. Alice, who came with none, now
	// follows a link with one: she is a visitor of that mark from here on,
	// and the pages she had opened stay where they were counted.
	c.Page(bob, false, "acme_2", on(23, 15))
	c.Page(alice, false, "vaga-x", on(23, 16))
	c.Page(alice, false, "", on(23, 17))
	c.Page(alice, false, "acme_2", on(23, 17))
	const later = header +
		"2026-11-23,,3,0\n" +
		"2026-11-23,acme_2,1,1\n" +
		"2026-11-23,vaga-x,7,2\n" +
		"2026-11-23,(robots),5,2\n"
	if got := exported(t, c); got != later {
		t.Errorf("counted:\n%s\nwant:\n%s", got, later)
	}

	// The next day everybody is new, and the day before is closed.
	c.Page(alice, false, "", on(24, 8))
	c.Page(bob, false, "", on(24, 9))
	c.Page(bob, false, "", on(24, 9))
	const two = later +
		"2026-11-24,,3,2\n"
	if got := exported(t, c); got != two {
		t.Errorf("counted:\n%s\nwant:\n%s", got, two)
	}
	if got := written(t, c, path); got != two {
		t.Errorf("written:\n%s\nwant:\n%s", got, two)
	}
	// A day with no visit has no line; the one after it follows.
	c.Page(carol, false, "vaga-x", on(26, 8))
	const three = two +
		"2026-11-26,vaga-x,1,1\n"
	if got := written(t, c, path); got != three {
		t.Errorf("written:\n%s\nwant:\n%s", got, three)
	}
	if got := exported(t, c); got != three {
		t.Errorf("counted, after the writing:\n%s\nwant:\n%s", got, three)
	}
	// Written again with nothing new, the file is as it was.
	if got := written(t, c, path); got != three {
		t.Errorf("written twice:\n%s", got)
	}
}

// A day is a day in Brasília, whatever the clock of the machine.
func TestDayOfBrasilia(t *testing.T) {
	c, _ := opened(t, on(23, 9))
	c.Page(alice, false, "", time.Date(2026, 11, 24, 2, 59, 59, 0, time.UTC)) // a second to midnight in Brasília
	c.Page(alice, false, "", time.Date(2026, 11, 24, 3, 0, 0, 0, time.UTC))   // midnight
	c.Page(alice, false, "", time.Date(2026, 11, 24, 12, 0, 0, 0, time.FixedZone("Tokyo", 9*60*60)))
	if got, want := exported(t, c), header+"2026-11-23,,1,1\n2026-11-24,,2,1\n"; got != want {
		t.Errorf("counted:\n%s\nwant:\n%s", got, want)
	}
}

// Started again, a counter goes on from what the file has of the day; the
// days that are over are kept to the byte, whatever is in them.
func TestStartedAgain(t *testing.T) {
	path := filepath.Join(t.TempDir(), File)
	const before = header +
		"2026-11-20,,10,4\n" +
		"# a line somebody wrote by hand\n" +
		"2026-11-21,old-mark,2,1\n" +
		"2026-11-21,(robots),7,3\n" +
		"2026-11-22,Not A Mark,1,1\n"
	const today = "2026-11-23,,3,1\n" +
		"2026-11-23,vaga-x,4,2\n" +
		"2026-11-23,(robots),2,1\n"
	if err := os.WriteFile(path, []byte(before+today), 0o644); err != nil {
		t.Fatal(err)
	}
	c := reopened(t, path, on(23, 14))
	if got := exported(t, c); got != before+today {
		t.Errorf("read:\n%s\nwant:\n%s", got, before+today)
	}
	// Nothing is written while nothing is counted.
	if got := written(t, c, path); got != before+today {
		t.Errorf("written with nothing new:\n%s", got)
	}
	// Who came before the program stopped is not known any more: Bob, one of
	// the two of the mark, is counted again. That is the price of keeping
	// no address.
	c.Page(bob, false, "vaga-x", on(23, 15))
	c.Page(alice, false, "", on(23, 15))
	c.Page(fetch, true, "", on(23, 15))
	const after = "2026-11-23,,4,2\n" +
		"2026-11-23,vaga-x,5,3\n" +
		"2026-11-23,(robots),3,2\n"
	if got := written(t, c, path); got != before+after {
		t.Errorf("written:\n%s\nwant:\n%s", got, before+after)
	}

	// Started on another day, all the file has is of days that are over.
	next := reopened(t, path, on(25, 9))
	next.Page(carol, false, "", on(25, 9))
	if got := written(t, next, path); got != before+after+"2026-11-25,,1,1\n" {
		t.Errorf("written on another day:\n%s", got)
	}
}

// A file that is not as this package writes it is put right, and nothing
// in it is lost: no first line, no end of line at the end, the lines of
// today in the middle, or twice.
func TestFileNotAsWritten(t *testing.T) {
	for _, c := range []struct{ name, file, want string }{
		{"no first line", "2026-11-20,,10,4\n2026-11-23,,3,1\n", header + "2026-11-20,,10,4\n2026-11-23,,4,2\n"},
		{"no end of line", header + "2026-11-20,,10,4", header + "2026-11-20,,10,4\n2026-11-23,,1,1\n"},
		{"today in the middle", header + "2026-11-23,,3,1\n2026-11-20,,10,4\n", header + "2026-11-20,,10,4\n2026-11-23,,4,2\n"},
		{"today twice", header + "2026-11-23,,3,1\n2026-11-23,vaga-x,1,1\n2026-11-23,,2,1\n", header + "2026-11-23,,6,3\n2026-11-23,vaga-x,1,1\n"},
		{"empty", "", header + "2026-11-23,,1,1\n"},
		{"only the first line", header, header + "2026-11-23,,1,1\n"},
		{"empty lines", header + "\n2026-11-20,,10,4\n\n", header + "2026-11-20,,10,4\n2026-11-23,,1,1\n"},
		{"a line of today that cannot be read", header + "2026-11-23,,x,1\n2026-11-23,,3\n", header + "2026-11-23,,x,1\n2026-11-23,,3\n2026-11-23,,1,1\n"},
		{"a line of today with what is no mark", header + "2026-11-23,Not A Mark,5,5\n2026-11-23,(robots),2,1\n", header + "2026-11-23,Not A Mark,5,5\n2026-11-23,,1,1\n2026-11-23,(robots),2,1\n"},
	} {
		path := filepath.Join(t.TempDir(), File)
		if err := os.WriteFile(path, []byte(c.file), 0o644); err != nil {
			t.Fatal(err)
		}
		counter := reopened(t, path, on(23, 14))
		counter.Page(alice, false, "", on(23, 15))
		if got := written(t, counter, path); got != c.want {
			t.Errorf("%s: written:\n%s\nwant:\n%s", c.name, got, c.want)
		}
		if got := exported(t, counter); got != c.want {
			t.Errorf("%s: told:\n%s\nwant:\n%s", c.name, got, c.want)
		}
	}
	// What cannot be read at all is said, and nothing is written over it.
	folder := t.TempDir()
	if c, err := Open(folder, on(23, 14)); err == nil {
		t.Errorf("a folder was opened as the file: %+v", c)
	}
}

// More visitors in a day than are told apart: the pages are counted, the
// visitors beyond are not. More marks than a day keeps: together.
func TestTooMany(t *testing.T) {
	c, _ := opened(t, on(23, 9))
	c.most = 3
	for n := 0; n < 5; n++ {
		visitor := netip.AddrFrom4([4]byte{10, 0, 0, byte(n)})
		c.Page(visitor, false, "", on(23, 10))
		c.Page(visitor, false, "", on(23, 10))
	}
	c.Page(netip.AddrFrom4([4]byte{10, 0, 0, 9}), false, "vaga-x", on(23, 10))
	c.Page(netip.AddrFrom4([4]byte{10, 0, 0, 1}), false, "", on(23, 11)) // one of the three, still known
	if got, want := exported(t, c), header+"2026-11-23,,11,3\n2026-11-23,vaga-x,1,0\n"; got != want {
		t.Errorf("with visitors beyond the most:\n%s\nwant:\n%s", got, want)
	}

	c, _ = opened(t, on(23, 9))
	for n := 0; n < MostMarks+5; n++ {
		c.Page(netip.AddrFrom4([4]byte{10, 0, byte(n >> 8), byte(n)}), false, fmt.Sprintf("m%03d", n), on(23, 10))
	}
	c.Page(netip.AddrFrom4([4]byte{10, 9, 9, 9}), false, "m003", on(23, 11)) // a mark that has its place
	c.Page(netip.AddrFrom4([4]byte{10, 0, 0, 104}), false, "", on(23, 11))   // a visitor of the others, back
	c.Page(fetch, true, "m200", on(23, 11))                                  // a program, whatever it comes with
	got := exported(t, c)
	lines := strings.Split(strings.TrimSuffix(got, "\n"), "\n")
	if len(lines) != 1+MostMarks+2 || lines[1] != "2026-11-23,m000,1,1" || lines[4] != "2026-11-23,m003,2,2" || lines[MostMarks] != "2026-11-23,m099,1,1" ||
		lines[MostMarks+1] != "2026-11-23,(others),6,5" || lines[MostMarks+2] != "2026-11-23,(robots),1,1" {
		t.Errorf("with marks beyond the most: %d lines, the last ones %q", len(lines), lines[len(lines)-3:])
	}
}

// The file is written by itself a moment after a page is counted, once for
// all the pages of that moment.
func TestWrittenByItself(t *testing.T) {
	path := filepath.Join(t.TempDir(), File)
	c, err := Open(path, on(23, 9))
	if err != nil {
		t.Fatal(err)
	}
	c.delay = 50 * time.Millisecond
	for i := 0; i < 20; i++ {
		c.Page(alice, false, "", on(23, 10))
	}
	if _, err := os.Stat(path); err == nil {
		t.Error("written at once, not a moment later")
	}
	const want = header + "2026-11-23,,20,1\n"
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if content, _ := os.ReadFile(path); string(content) == want {
			break
		}
		if time.Now().After(deadline) {
			content, _ := os.ReadFile(path)
			t.Fatalf("the file was not written by itself: %q", content)
		}
	}
	// And again after the next page.
	c.Page(bob, false, "", on(23, 10))
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if content, _ := os.ReadFile(path); string(content) == header+"2026-11-23,,21,2\n" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the file was not written again after another page")
		}
	}
	// Close writes what is left at once.
	c.delay = time.Hour
	c.Page(bob, false, "", on(23, 10))
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if content, _ := os.ReadFile(path); string(content) != header+"2026-11-23,,22,2\n" {
		t.Errorf("after Close: %q", content)
	}
}

// A file that cannot be written loses nothing: the counts stay in memory
// and are written when it can be.
func TestCannotWrite(t *testing.T) {
	// What could not be written is written when it can be, with no other
	// page counted in between: as the program stops, for one.
	folder := filepath.Join(t.TempDir(), "not", "yet")
	path := filepath.Join(folder, File)
	c := reopened(t, path, on(23, 9))
	c.Page(alice, false, "", on(23, 10))
	if err := c.Flush(); err == nil {
		t.Fatal("written into a folder that does not exist")
	}
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := written(t, c, path); got != header+"2026-11-23,,1,1\n" {
		t.Errorf("written when it could be, with no other page:\n%s", got)
	}

	folder = filepath.Join(t.TempDir(), "not", "yet")
	path = filepath.Join(folder, File)
	c = reopened(t, path, on(23, 9))
	c.Page(alice, false, "", on(23, 10))
	if err := c.Flush(); err == nil {
		t.Fatal("written into a folder that does not exist")
	}
	c.Page(bob, false, "vaga-x", on(24, 10))
	if err := c.Flush(); err == nil {
		t.Fatal("written into a folder that does not exist")
	}
	const want = header + "2026-11-23,,1,1\n2026-11-24,vaga-x,1,1\n"
	if got := exported(t, c); got != want {
		t.Errorf("told while the file cannot be written:\n%s", got)
	}
	// With no other page counted, what could not be written still is, when
	// the file can be: as the program stops, for one.
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := written(t, c, path); got != want {
		t.Errorf("written when it could be:\n%s", got)
	}
	c.Page(bob, false, "", on(24, 11))
	if got := written(t, c, path); got != header+"2026-11-23,,1,1\n2026-11-24,vaga-x,2,1\n" {
		t.Errorf("written after another page:\n%s", got)
	}
}

// The file taken away while the program runs, as somebody who wants the
// counting to start again would do: a new one, with what is in memory.
func TestFileTakenAway(t *testing.T) {
	c, path := opened(t, on(22, 9))
	c.Page(alice, false, "", on(22, 10))
	c.Page(alice, false, "", on(23, 10))
	written(t, c, path)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if got, want := exported(t, c), header+"2026-11-23,,1,1\n"; got != want {
		t.Errorf("told with the file gone:\n%s\nwant:\n%s", got, want)
	}
	c.Page(bob, false, "", on(23, 11))
	if got, want := written(t, c, path), header+"2026-11-23,,2,2\n"; got != want {
		t.Errorf("written with the file gone:\n%s\nwant:\n%s", got, want)
	}
	// And it goes on as with any file.
	c.Page(bob, false, "", on(24, 11))
	c.Page(bob, false, "", on(25, 11))
	if got, want := written(t, c, path), header+"2026-11-23,,2,2\n2026-11-24,,1,1\n2026-11-25,,1,1\n"; got != want {
		t.Errorf("written on the days after:\n%s\nwant:\n%s", got, want)
	}
	if got, want := exported(t, c), header+"2026-11-23,,2,2\n2026-11-24,,1,1\n2026-11-25,,1,1\n"; got != want {
		t.Errorf("told on the days after:\n%s", got)
	}
}

func TestMark(t *testing.T) {
	for value, want := range map[string]string{
		"vaga-x": "vaga-x", "Vaga-X": "vaga-x", "ACME_2026": "acme_2026", "a": "a", "0": "0", "-": "-",
		"12345678901234567890123456789012":  "12345678901234567890123456789012", // 32
		"123456789012345678901234567890123": "",                                 // 33
		"":                                  "", "vaga x": "", "vaga,x": "", "vaga\nx": "", "vagá": "", "(robots)": "", "(others)": "", "a.b": "", "a/b": "", "<b>": "", "=1+1": "",
	} {
		if got := Mark(value); got != want {
			t.Errorf("Mark(%q) = %q, want %q", value, got, want)
		}
	}
}

func TestRobot(t *testing.T) {
	for _, name := range []string{
		"", "curl/8.4.0", "Wget/1.21", "python-requests/2.31", "Python-urllib/3.11", "Go-http-client/1.1", "okhttp/4.9", "Java/17.0.2", "Apache-HttpClient/4.5",
		"Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)", "Mozilla/5.0 (compatible; bingbot/2.0)", "LinkedInBot/1.0 (compatible; Mozilla/5.0; Apache-HttpClient +http://www.linkedin.com)",
		"WhatsApp/2.23.20.0", "facebookexternalhit/1.1 (+http://www.facebook.com/externalhit_uatext.php)", "Slackbot-LinkExpanding 1.0", "Twitterbot/1.0", "TelegramBot (like TwitterBot)",
		"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) HeadlessChrome/131.0.0.0 Safari/537.36", "Mozilla/5.0 (compatible; AhrefsBot/7.0)", "Scrapy/2.11",
		"Mozilla/5.0 (compatible; YandexBot/3.0)", "Baiduspider", "Mozilla/5.0 (compatible; Yahoo! Slurp)", "Chrome-Lighthouse", "UptimeRobot/2.0", "Pingdom.com_bot_version_1.4",
		"Mozilla/5.0 (Windows NT 6.1) Google Web Preview",
	} {
		if !Robot(name) {
			t.Errorf("Robot(%q) = false", name)
		}
	}
	for _, name := range []string{
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.4 Safari/605.1.15",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36",
		"Mozilla/5.0 (X11; Linux x86_64; rv:132.0) Gecko/20100101 Firefox/132.0",
		"Mozilla/5.0 (iPhone; CPU iPhone OS 17_4 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.4 Mobile/15E148 Safari/604.1",
		"Mozilla/5.0 (Linux; Android 14; SM-S918B) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Mobile Safari/537.36",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.0.0",
	} {
		if Robot(name) {
			t.Errorf("Robot(%q) = true", name)
		}
	}
}

// Many goroutines at once, while the file is written and told: nothing is
// counted twice or lost.
func TestAtOnce(t *testing.T) {
	c, path := opened(t, on(23, 9))
	var wait sync.WaitGroup
	for g := 0; g < 4; g++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			for i := 0; i < 500; i++ {
				c.Page(netip.AddrFrom4([4]byte{10, byte(g), byte(i >> 8), byte(i)}), false, []string{"", "vaga-x"}[i%2], on(23+i/250, 10))
				c.Page(alice, false, "", on(23+i/250, 10))
				if i%50 == 0 {
					c.Flush()
					c.Export(&bytes.Buffer{})
				}
			}
		}()
	}
	wait.Wait()
	got := written(t, c, path)
	// Alice is known from her first page of each day; of the others, half
	// came with the mark. On the first day the goroutines overlap with the
	// second, and a day that came back is another group of lines: the sums
	// are what cannot change.
	var pages, visitors uint64
	for _, line := range strings.Split(strings.TrimSuffix(strings.TrimPrefix(got, header), "\n"), "\n") {
		_, _, counted, ok := read(line)
		if !ok {
			t.Fatalf("a line that cannot be read: %q", line)
		}
		pages += counted.pages
		visitors += counted.visitors
	}
	if pages != 4000 || visitors < 2000+2 {
		t.Errorf("%d pages and %d visitors, want 4000 and at least 2002:\n%s", pages, visitors, got)
	}
	if exported(t, c) != got {
		t.Error("what is told is not what is written")
	}
}

// The room a counter takes on a day with as many visitors and marks as it
// tells apart.
func TestRoom(t *testing.T) {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.GC()
	runtime.ReadMemStats(&before)
	c, _ := opened(t, on(23, 9))
	for n := 0; n < MostVisitors; n++ {
		c.Page(netip.AddrFrom4([4]byte{10, byte(n >> 16), byte(n >> 8), byte(n)}), false, fmt.Sprintf("mark-%d", n%MostMarks), on(23, 10))
	}
	runtime.GC()
	runtime.GC()
	runtime.ReadMemStats(&after)
	held := int64(after.HeapAlloc) - int64(before.HeapAlloc)
	runtime.KeepAlive(c)
	if len(c.seen) != MostVisitors || len(c.names) != MostMarks+3 {
		t.Fatalf("%d visitors and %d marks", len(c.seen), len(c.names)-3)
	}
	if held > 1_200_000 {
		t.Errorf("a full day takes %d bytes, more than the 1 MB or so it is said to", held)
	}
	t.Logf("a day with %d visitors and %d marks takes %d bytes", MostVisitors, MostMarks, held)
}
