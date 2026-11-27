package setup

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// origin stands for the server an extract is downloaded from. Like Geofabrik,
// it answers "latest" with a redirect to the file of the day, serves that
// file whole or from a given byte on, and publishes its MD5 next to it. The
// fields below make it misbehave, each in one way.
type origin struct {
	mu      sync.Mutex
	name    string   // the file of the day
	content []byte   // what is in it
	asked   []string // every request: method, path and range

	cutAfter   int    // a download is cut after this many bytes of the answer...
	cuts       int    // ...this many times (-1: every time)
	stallAfter int    // a download stops coming after this many bytes, once, the connection staying open
	wholeOnly  bool   // ranges are ignored: the answer is always the whole file
	otherRange bool   // the answer to a range is another range: the last hundred bytes
	shortRest  bool   // the answer to a range, once, announces the rest and ends a thousand bytes in
	mute       bool   // a download, once, gets no answer at all, the connection staying open
	sumStatus  int    // the checksum cannot be had: the server answers with this status
	noSum      bool   // no checksum next to the file of the day
	latestSum  string // content of the checksum next to "latest", when it is not a redirect
	wrongSum   bool   // the checksum published is of something else
	announce   int64  // size announced to HEAD, when not that of the content
}

const (
	latestPath = "/south-america/brazil-latest.osm.pbf"
	dayName    = "brazil-261111.osm.pbf"
	dayPath    = "/south-america/" + dayName
)

func newOrigin(t *testing.T, size int) (*origin, *httptest.Server) {
	t.Helper()
	content := make([]byte, size)
	state := uint32(2463534242)
	for i := range content {
		state ^= state << 13
		state ^= state >> 17
		state ^= state << 5
		content[i] = byte(state)
	}
	o := &origin{name: dayName, content: content}
	server := httptest.NewServer(o)
	t.Cleanup(server.Close)
	return o, server
}

func (o *origin) sum() string {
	hash := md5.Sum(o.content)
	return hex.EncodeToString(hash[:])
}

func (o *origin) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	o.mu.Lock()
	line := r.Method + " " + r.URL.Path
	if r.Header.Get("Range") != "" {
		line += " " + r.Header.Get("Range")
	}
	o.asked = append(o.asked, line)
	cut, stall := 0, 0
	mute, short := false, false
	if r.Method == http.MethodGet && r.URL.Path == dayPath {
		mute, o.mute = o.mute, false
		if r.Header.Get("Range") != "" {
			short, o.shortRest = o.shortRest, false
		}
		if o.cutAfter > 0 && o.cuts != 0 {
			cut = o.cutAfter
			if o.cuts > 0 {
				o.cuts--
			}
		} else if o.stallAfter > 0 {
			stall, o.stallAfter = o.stallAfter, 0
		}
	}
	o.mu.Unlock()

	switch r.URL.Path {
	case latestPath:
		http.Redirect(w, r, dayPath, http.StatusFound)
	case latestPath + ".md5":
		if o.latestSum != "" {
			fmt.Fprint(w, o.latestSum)
			return
		}
		http.Redirect(w, r, dayPath+".md5", http.StatusFound)
	case dayPath + ".md5":
		switch {
		case o.sumStatus != 0:
			http.Error(w, "not now", o.sumStatus)
		case o.noSum:
			http.NotFound(w, r)
		case o.wrongSum:
			fmt.Fprintf(w, "%s  %s\n", strings.Repeat("0", 32), o.name)
		default:
			fmt.Fprintf(w, "%s  %s\n", o.sum(), o.name)
		}
	case dayPath:
		if r.Method == http.MethodHead && o.announce > 0 {
			w.Header().Set("Content-Length", fmt.Sprint(o.announce))
			return
		}
		if mute {
			<-r.Context().Done() // until the client gives up
			panic(http.ErrAbortHandler)
		}
		if short {
			var from int
			fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-", &from)
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, len(o.content)-1, len(o.content)))
			w.Header().Set("Content-Length", "1000")
			w.WriteHeader(http.StatusPartialContent)
			w.Write(o.content[from : from+1000])
			return
		}
		if o.wholeOnly {
			r.Header.Del("Range")
		}
		if o.otherRange && r.Header.Get("Range") != "" {
			r.Header.Set("Range", "bytes=-100")
		}
		var writer http.ResponseWriter = w
		if cut > 0 || stall > 0 {
			writer = &faulty{ResponseWriter: w, request: r, left: cut + stall, stall: stall > 0}
		}
		http.ServeContent(writer, r, o.name, time.Date(2026, 11, 11, 21, 0, 0, 0, time.UTC), bytes.NewReader(o.content))
	default:
		http.NotFound(w, r)
	}
}

// requests returns what was asked since the last call.
func (o *origin) requests() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	asked := o.asked
	o.asked = nil
	return asked
}

// faulty lets a number of bytes of an answer through and then either cuts
// the connection or leaves it open with nothing more coming.
type faulty struct {
	http.ResponseWriter
	request *http.Request
	left    int
	stall   bool
}

func (f *faulty) Write(data []byte) (int, error) {
	if len(data) < f.left {
		f.left -= len(data)
		return f.ResponseWriter.Write(data)
	}
	f.ResponseWriter.Write(data[:f.left])
	f.ResponseWriter.(http.Flusher).Flush()
	if f.stall {
		<-f.request.Context().Done() // until the client gives up
	}
	panic(http.ErrAbortHandler)
}

// newDownloader returns a downloader in a hurry, and where it writes.
func newDownloader(server *httptest.Server) (*downloader, *bytes.Buffer) {
	out := &bytes.Buffer{}
	return &downloader{client: server.Client(), out: out, idle: 2 * time.Second, pause: time.Millisecond}, out
}

// check fails the test unless the folder holds the complete file and nothing else.
func check(t *testing.T, dir string, o *origin) {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(dir, o.name))
	if err != nil || !bytes.Equal(got, o.content) {
		t.Fatalf("the file in the folder: %d bytes, %v; want the %d of the server", len(got), err, len(o.content))
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("%d files in the folder, want only %s", len(entries), o.name)
	}
}

func TestFetchLatest(t *testing.T) {
	o, server := newOrigin(t, 300_000)
	d, out := newDownloader(server)
	dir := t.TempDir()

	// "latest" is the file of a day, and is saved under the name of that day.
	path, err := d.fetch(context.Background(), server.URL+latestPath, dir)
	if err != nil || path != filepath.Join(dir, dayName) {
		t.Fatalf("fetch = %q, %v", path, err)
	}
	check(t, dir, o)
	want := []string{"HEAD " + latestPath, "HEAD " + dayPath, "GET " + dayPath, "GET " + dayPath + ".md5"}
	if asked := o.requests(); !reflect.DeepEqual(asked, want) {
		t.Errorf("asked %q, want %q", asked, want)
	}
	for _, said := range []string{"brazil-latest.osm.pbf is " + dayName, "its MD5 is the one the server publishes"} {
		if !strings.Contains(out.String(), said) {
			t.Errorf("missing %q in:\n%s", said, out)
		}
	}

	// Asked for again, the file that is here is not downloaded again.
	if path, err := d.fetch(context.Background(), server.URL+latestPath, dir); err != nil || path != filepath.Join(dir, dayName) {
		t.Fatalf("second fetch = %q, %v", path, err)
	}
	for _, line := range o.requests() {
		if strings.HasPrefix(line, "GET") {
			t.Errorf("a complete file was asked for again: %s", line)
		}
	}
	check(t, dir, o)
}

func TestFetchGoesOn(t *testing.T) {
	o, server := newOrigin(t, 300_000)
	d, _ := newDownloader(server)
	dir := t.TempDir()
	part := filepath.Join(dir, dayName+partSuffix)

	// A download that stopped earlier goes on from where it was.
	if err := os.WriteFile(part, o.content[:120_000], 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := d.fetch(context.Background(), server.URL+latestPath, dir); err != nil {
		t.Fatal(err)
	}
	check(t, dir, o)
	if asked := o.requests(); len(asked) != 4 || asked[2] != "GET "+dayPath+" bytes=120000-" {
		t.Errorf("asked %q, want the rest only, from byte 120000", asked)
	}

	// All of it here and only the check missing: nothing but the checksum is fetched.
	os.Remove(filepath.Join(dir, dayName))
	if err := os.WriteFile(part, o.content, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := d.fetch(context.Background(), server.URL+latestPath, dir); err != nil {
		t.Fatal(err)
	}
	check(t, dir, o)
	if asked := o.requests(); len(asked) != 3 || asked[2] != "GET "+dayPath+".md5" {
		t.Errorf("asked %q, want no download at all", asked)
	}

	// A server that cannot send the rest sends everything, and that works too.
	os.Remove(filepath.Join(dir, dayName))
	os.WriteFile(part, o.content[:120_000], 0o644)
	o.wholeOnly = true
	if _, err := d.fetch(context.Background(), server.URL+latestPath, dir); err != nil {
		t.Fatal(err)
	}
	check(t, dir, o)
	o.wholeOnly = false

	// A server that answers with a piece that was not the one asked for:
	// that piece is not glued to what is here; the whole file is asked for.
	os.Remove(filepath.Join(dir, dayName))
	os.WriteFile(part, o.content[:120_000], 0o644)
	o.otherRange = true
	o.requests()
	if _, err := d.fetch(context.Background(), server.URL+latestPath, dir); err != nil {
		t.Fatal(err)
	}
	check(t, dir, o)
	if asked := o.requests(); len(asked) != 5 || asked[2] != "GET "+dayPath+" bytes=120000-" || asked[3] != "GET "+dayPath {
		t.Errorf("asked %q, want the rest and then, that failing, the whole file", asked)
	}
	o.otherRange = false

	// What is here is larger than the file: it is not a piece of it.
	os.Remove(filepath.Join(dir, dayName))
	os.WriteFile(part, append(append([]byte{}, o.content...), 1, 2, 3), 0o644)
	o.requests()
	if _, err := d.fetch(context.Background(), server.URL+latestPath, dir); err != nil {
		t.Fatal(err)
	}
	check(t, dir, o)
	if asked := o.requests(); len(asked) != 4 || asked[2] != "GET "+dayPath {
		t.Errorf("asked %q, want the whole file", asked)
	}
}

func TestFetchLostConnection(t *testing.T) {
	o, server := newOrigin(t, 300_000)
	d, out := newDownloader(server)
	dir := t.TempDir()

	// The connection drops twice: the download goes on by itself, each time
	// from where it stopped.
	o.cutAfter, o.cuts = 70_000, 2
	if _, err := d.fetch(context.Background(), server.URL+latestPath, dir); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	check(t, dir, o)
	want := []string{"HEAD " + latestPath, "HEAD " + dayPath, "GET " + dayPath, "GET " + dayPath + " bytes=70000-", "GET " + dayPath + " bytes=140000-", "GET " + dayPath + ".md5"}
	if asked := o.requests(); !reflect.DeepEqual(asked, want) {
		t.Errorf("asked %q, want %q", asked, want)
	}

	// It drops every time: after a few attempts the download gives up, keeps
	// what came, and says how to go on.
	dir = t.TempDir()
	o.cutAfter, o.cuts = 20_000, -1
	_, err := d.fetch(context.Background(), server.URL+latestPath, dir)
	if err == nil || !strings.Contains(err.Error(), "run this again") {
		t.Fatalf("fetch from a server that always drops: %v", err)
	}
	part := filepath.Join(dir, dayName+partSuffix)
	if info, statErr := os.Stat(part); statErr != nil || info.Size() != int64(attempts)*20_000 {
		t.Fatalf("kept after giving up: %v, %v; want %d bytes", info, statErr, attempts*20_000)
	}
	if gets := strings.Count(strings.Join(o.requests(), "\n"), "GET "+dayPath); gets != attempts {
		t.Errorf("%d attempts, want %d and no more", gets, attempts)
	}
	if _, err := os.Stat(filepath.Join(dir, dayName)); err == nil {
		t.Error("a file that is not complete got its final name")
	}
	// Run again with the server well: it goes on from there.
	o.cutAfter = 0
	if _, err := d.fetch(context.Background(), server.URL+latestPath, dir); err != nil {
		t.Fatal(err)
	}
	check(t, dir, o)
	if asked := o.requests(); len(asked) != 4 || asked[2] != fmt.Sprintf("GET %s bytes=%d-", dayPath, attempts*20_000) {
		t.Errorf("asked %q, want the rest only", asked)
	}
}

func TestFetchStandsStill(t *testing.T) {
	o, server := newOrigin(t, 300_000)
	d, out := newDownloader(server)
	d.idle = 250 * time.Millisecond
	dir := t.TempDir()

	// Bytes stop coming with the connection open: it is given up and the
	// download goes on over a new one.
	o.stallAfter = 90_000
	started := time.Now()
	if _, err := d.fetch(context.Background(), server.URL+latestPath, dir); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	check(t, dir, o)
	if !strings.Contains(out.String(), "nothing came for 250ms") {
		t.Errorf("the reason is not told:\n%s", out)
	}
	if took := time.Since(started); took > 5*time.Second {
		t.Errorf("took %s: the connection that stood still was waited for", took)
	}
	asked := o.requests()
	if len(asked) != 5 || !strings.HasPrefix(asked[3], "GET "+dayPath+" bytes=") {
		t.Errorf("asked %q, want a second request for the rest", asked)
	}
}

func TestFetchNoAnswer(t *testing.T) {
	o, server := newOrigin(t, 300_000)
	d, out := newDownloader(server)
	d.idle = 250 * time.Millisecond
	dir := t.TempDir()

	// The server takes the request and says nothing: the same.
	o.mute = true
	if _, err := d.fetch(context.Background(), server.URL+latestPath, dir); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	check(t, dir, o)
	want := []string{"HEAD " + latestPath, "HEAD " + dayPath, "GET " + dayPath, "GET " + dayPath, "GET " + dayPath + ".md5"}
	if asked := o.requests(); !reflect.DeepEqual(asked, want) {
		t.Errorf("asked %q, want %q", asked, want)
	}

	// The server says the rest is coming and sends only a part of it,
	// ending the answer as if it were complete: the download goes on.
	dir = t.TempDir()
	os.WriteFile(filepath.Join(dir, dayName+partSuffix), o.content[:120_000], 0o644)
	o.shortRest = true
	if _, err := d.fetch(context.Background(), server.URL+latestPath, dir); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	check(t, dir, o)
	want = []string{"HEAD " + latestPath, "HEAD " + dayPath, "GET " + dayPath + " bytes=120000-", "GET " + dayPath + " bytes=121000-", "GET " + dayPath + ".md5"}
	if asked := o.requests(); !reflect.DeepEqual(asked, want) {
		t.Errorf("asked %q, want %q", asked, want)
	}
}

func TestFetchInterrupted(t *testing.T) {
	o, server := newOrigin(t, 300_000)
	d, _ := newDownloader(server)
	dir := t.TempDir()

	// The user stops the program while the server is silent.
	o.stallAfter = 90_000
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(300*time.Millisecond, cancel)
	_, err := d.fetch(ctx, server.URL+latestPath, dir)
	if err == nil || !strings.Contains(err.Error(), "interrupted") || !strings.Contains(err.Error(), "run this again") {
		t.Fatalf("fetch interrupted: %v", err)
	}
	if info, statErr := os.Stat(filepath.Join(dir, dayName+partSuffix)); statErr != nil || info.Size() == 0 || info.Size() >= 300_000 {
		t.Fatalf("kept after the interruption: %v, %v", info, statErr)
	}
	o.requests()
	if _, err := d.fetch(context.Background(), server.URL+latestPath, dir); err != nil {
		t.Fatal(err)
	}
	check(t, dir, o)
	if asked := o.requests(); len(asked) != 4 || !strings.HasPrefix(asked[2], "GET "+dayPath+" bytes=") {
		t.Errorf("asked %q, want the rest only", asked)
	}
}

func TestFetchChecksum(t *testing.T) {
	o, server := newOrigin(t, 300_000)
	d, out := newDownloader(server)
	dir := t.TempDir()
	part := filepath.Join(dir, dayName+partSuffix)

	// What is here is not the beginning of the file: the result has the
	// right size and the wrong content. It is refused and removed, and the
	// next run downloads everything.
	damaged := append([]byte{}, o.content[:120_000]...)
	damaged[5000] ^= 0xff
	os.WriteFile(part, damaged, 0o644)
	_, err := d.fetch(context.Background(), server.URL+latestPath, dir)
	if err == nil || !strings.Contains(err.Error(), "damaged") || !strings.Contains(err.Error(), o.sum()) || !errors.Is(err, ErrDamaged) {
		t.Fatalf("fetch over a damaged piece: %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("a damaged file was kept: %v", entries)
	}
	o.requests()
	if _, err := d.fetch(context.Background(), server.URL+latestPath, dir); err != nil {
		t.Fatal(err)
	}
	check(t, dir, o)
	if asked := o.requests(); len(asked) != 4 || asked[2] != "GET "+dayPath {
		t.Errorf("asked %q, want the whole file", asked)
	}

	// The same when it is the server that publishes another checksum.
	dir = t.TempDir()
	o.wrongSum = true
	// It is that failure and no other: not, say, a setup that was stopped.
	if _, err := d.fetch(context.Background(), server.URL+latestPath, dir); !errors.Is(err, ErrDamaged) || errors.Is(err, context.Canceled) || errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a file that does not match the published checksum: %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("a file that does not match was kept: %v", entries)
	}
	o.wrongSum = false

	// The checksum cannot be had right now. The file is all here, but it
	// does not get its name before it is checked; the next run checks it,
	// without downloading anything.
	dir = t.TempDir()
	o.sumStatus = http.StatusServiceUnavailable
	// That is not a damaged download: what came is kept, and trying again
	// costs one small request.
	if _, err := d.fetch(context.Background(), server.URL+latestPath, dir); err == nil || !strings.Contains(err.Error(), "checksum could not be fetched") || errors.Is(err, ErrDamaged) {
		t.Fatalf("fetch with the checksum out of reach: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, dayName)); err == nil {
		t.Fatal("a file that was not checked got its final name")
	}
	if info, err := os.Stat(filepath.Join(dir, dayName+partSuffix)); err != nil || info.Size() != int64(len(o.content)) {
		t.Fatalf("the download was not kept for the check: %v", err)
	}
	o.sumStatus = 0
	o.requests()
	if _, err := d.fetch(context.Background(), server.URL+latestPath, dir); err != nil {
		t.Fatal(err)
	}
	check(t, dir, o)
	if asked := o.requests(); len(asked) != 3 || asked[2] != "GET "+dayPath+".md5" {
		t.Errorf("asked %q, want the checksum only", asked)
	}

	// No checksum published: the size is all there is to check, and it is said.
	dir = t.TempDir()
	o.noSum = true
	out.Reset()
	if _, err := d.fetch(context.Background(), server.URL+latestPath, dir); err != nil {
		t.Fatal(err)
	}
	check(t, dir, o)
	if !strings.Contains(out.String(), "publishes no checksum") {
		t.Errorf("an unchecked file was not announced as such:\n%s", out)
	}

	// A checksum next to "latest" only. It counts when it names this file...
	dir = t.TempDir()
	o.latestSum = o.sum() + "  " + dayName + "\n"
	out.Reset()
	if _, err := d.fetch(context.Background(), server.URL+latestPath, dir); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "its MD5 is the one the server publishes") {
		t.Errorf("the checksum next to latest was not used:\n%s", out)
	}
	// ...and is refused with a file that does not match it...
	dir = t.TempDir()
	o.latestSum = strings.Repeat("a", 32) + "  " + dayName + "\n"
	if _, err := d.fetch(context.Background(), server.URL+latestPath, dir); err == nil {
		t.Fatal("a file that does not match the checksum next to latest was accepted")
	}
	// ...but not when it is of the file of another day: "latest" moved on
	// while this one was coming, which says nothing about this one.
	dir = t.TempDir()
	o.latestSum = strings.Repeat("a", 32) + "  brazil-261112.osm.pbf\n"
	if _, err := d.fetch(context.Background(), server.URL+latestPath, dir); err != nil {
		t.Fatalf("the checksum of another day's file was held against this one: %v", err)
	}
	check(t, dir, o)
}

func TestFetchRefused(t *testing.T) {
	o, server := newOrigin(t, 50_000)
	d, _ := newDownloader(server)

	// No such file: an error at once, nothing created, nothing tried again.
	dir := t.TempDir()
	if _, err := d.fetch(context.Background(), server.URL+"/south-america/atlantis-latest.osm.pbf", dir); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("fetch of a file that does not exist: %v", err)
	}
	if asked := o.requests(); len(asked) != 1 {
		t.Errorf("asked %q, want one request", asked)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("files created for nothing: %v", entries)
	}

	// The server announces one size and sends another.
	o.announce = 60_000
	if _, err := d.fetch(context.Background(), server.URL+latestPath, dir); err == nil || !strings.Contains(err.Error(), "announced") {
		t.Errorf("fetch of a file that changes size: %v", err)
	}
	if gets := strings.Count(strings.Join(o.requests(), "\n"), "GET "); gets != 1 {
		t.Errorf("%d downloads tried, want one", gets)
	}
	o.announce = 0

	// A server that is not there.
	server.Close()
	if _, err := d.fetch(context.Background(), server.URL+latestPath, dir); err == nil {
		t.Error("fetch from a server that is down: no error")
	}
}
