package setup

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// DefaultExtract is the OpenStreetMap extract of the South of Brazil (Paraná,
// Santa Catarina and Rio Grande do Sul) that Geofabrik renews every day. The
// address answers with a redirect to the file of the day, which has its date
// in the name: sul-261111.osm.pbf.
//
// It is the South, and not the country, to keep the machine small: the file
// is about a fifth of the one of the whole of Brazil, and so is everything
// built from it. The country is one directory up, for whoever asks for it:
// https://download.geofabrik.de/south-america/brazil-latest.osm.pbf
const DefaultExtract = "https://download.geofabrik.de/south-america/brazil/sul-latest.osm.pbf"

const (
	// partSuffix marks a download that is not complete, or not checked yet.
	partSuffix = ".part"

	// attempts is how many times a download is taken up again after the
	// connection is lost, each time from where it stopped. The limit keeps
	// a setup that cannot work from asking the server over and over.
	attempts = 5
)

// downloader fetches a large file over HTTP and reports to out.
type downloader struct {
	client *http.Client
	out    io.Writer
	idle   time.Duration // how long a download may stand still before it is taken up again
	pause  time.Duration // wait before the second attempt; the following ones wait longer
	steps  *Progress     // told, as the extract step of a setup, how much has come; may be nil
}

// errInterrupted is a download that stopped half way and can go on later.
type errInterrupted struct {
	have, total int64
	cause       error
}

func (e *errInterrupted) Error() string {
	return fmt.Sprintf("download stopped at %s of %s: %v", megabytes(e.have), megabytes(e.total), e.cause)
}

func (e *errInterrupted) Unwrap() error { return e.cause }

func megabytes(size int64) string { return fmt.Sprintf("%.1f MB", float64(size)/1e6) }

// fetch leaves the file at address in dir and returns its path. It does only
// what is missing:
//
//   - a file that is there, complete, is not asked for again;
//   - a download that stopped goes on from where it was;
//   - the file gets its name only after its size, and its MD5 when the
//     server publishes one, were checked. Until then it ends in ".part".
//
// The name is the one the server gives after its redirects, so that "latest"
// becomes the file of a certain day. That also makes going on with a download
// safe: the file of a day does not change, "latest" does.
func (d *downloader) fetch(ctx context.Context, address, dir string) (string, error) {
	// What is the file, and how large? Nothing is downloaded yet.
	head, err := d.send(ctx, http.MethodHead, address, 0)
	if err != nil {
		return "", err
	}
	head.Body.Close()
	if head.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%s: %s", address, head.Status)
	}
	final := head.Request.URL.String()
	total := head.ContentLength
	if total <= 0 {
		return "", fmt.Errorf("%s: the server does not say how large the file is", final)
	}
	name := path.Base(head.Request.URL.Path)
	if name == "" || name == "." || name == "/" || strings.ContainsAny(name, `/\`) {
		return "", fmt.Errorf("%s: no file name in the address", final)
	}
	complete := filepath.Join(dir, name)
	part := complete + partSuffix
	if final != address {
		fmt.Fprintf(d.out, "           %s is %s today\n", path.Base(address), name)
	}

	if info, err := os.Stat(complete); err == nil && info.Size() == total {
		fmt.Fprintf(d.out, "           %s is already here, complete (%s): not downloaded again\n", complete, megabytes(total))
		return complete, nil
	}

	// From here on something is done: a download, or the check of one that
	// was complete and not checked yet.
	d.steps.start(StepExtract)
	for attempt := 1; ; attempt++ {
		err := d.body(ctx, final, part, total)
		if err == nil {
			break
		}
		var interrupted *errInterrupted
		switch {
		case !errors.As(err, &interrupted):
			return "", err
		case ctx.Err() != nil:
			return "", fmt.Errorf("interrupted at %s of %s (what came is kept in %s: run this again to go on from there)",
				megabytes(interrupted.have), megabytes(interrupted.total), part)
		case attempt == attempts:
			return "", fmt.Errorf("%w (what came is kept in %s: run this again to go on from there)", err, part)
		}
		wait := d.pause * time.Duration(attempt)
		fmt.Fprintf(d.out, "           %v; going on in %s (attempt %d of %d)\n", err, wait, attempt+1, attempts)
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(wait):
		}
	}

	if err := d.verify(ctx, address, final, part, name); err != nil {
		return "", err
	}
	if err := os.Rename(part, complete); err != nil {
		return "", err
	}
	return complete, nil
}

// send makes one request. From is where in the file the answer should start.
func (d *downloader) send(ctx context.Context, method, address string, from int64) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, method, address, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("User-Agent", "portfolio-geosetup/1")
	// As it is on the server: sizes and ranges are those of the file itself.
	request.Header.Set("Accept-Encoding", "identity")
	if from > 0 {
		request.Header.Set("Range", fmt.Sprintf("bytes=%d-", from))
	}
	return d.client.Do(request)
}

// body brings the part file up to total bytes, going on from the size it has.
func (d *downloader) body(ctx context.Context, address, part string, total int64) error {
	have := int64(0)
	if info, err := os.Stat(part); err == nil {
		have = info.Size()
	}
	if have > total {
		have = 0 // not a piece of this file
	}
	d.steps.size(StepExtract, have, total)
	if have == total {
		return nil // all here; only the check was missing
	}

	// A connection that stands still is given up, so that the download can
	// be taken up again instead of waiting for ever.
	connection, cancel := context.WithCancel(ctx)
	defer cancel()
	watchdog := time.AfterFunc(d.idle, cancel)
	defer watchdog.Stop()
	// cause tells the watchdog's doing from an error of the connection.
	cause := func(err error) error {
		if ctx.Err() == nil && connection.Err() != nil {
			return fmt.Errorf("nothing came for %s", d.idle)
		}
		return err
	}

	response, err := d.send(connection, http.MethodGet, address, have)
	if err != nil {
		return &errInterrupted{have, total, cause(err)}
	}
	defer response.Body.Close()

	flags := os.O_CREATE | os.O_WRONLY
	rest := response.StatusCode == http.StatusPartialContent &&
		response.Header.Get("Content-Range") == fmt.Sprintf("bytes %d-%d/%d", have, total-1, total)
	whole := response.StatusCode == http.StatusOK && response.ContentLength == total
	switch {
	case have > 0 && rest:
		flags |= os.O_APPEND
		fmt.Fprintf(d.out, "           going on from %s of %s\n", megabytes(have), megabytes(total))
	case whole:
		// The whole file: asked for, or sent by a server that does not
		// know how to send only the rest.
		flags |= os.O_TRUNC
		have = 0
	case have > 0:
		// The answer does not fit what is here: what is here goes away, and
		// the next attempt asks for the whole file.
		os.Remove(part)
		d.steps.size(StepExtract, 0, total)
		return &errInterrupted{0, total, fmt.Errorf("the server answered %q to the request for the rest", response.Status)}
	case response.StatusCode == http.StatusOK:
		return fmt.Errorf("%s: the server announced %d bytes and now sends %d", address, total, response.ContentLength)
	default:
		return fmt.Errorf("%s: %s", address, response.Status)
	}

	file, err := os.OpenFile(part, flags, 0o644)
	if err != nil {
		return err
	}
	d.steps.size(StepExtract, have, total)
	started := time.Now()
	progress := &progress{out: d.out, have: have, total: total, from: have, started: started, last: started}
	buffer := make([]byte, 1<<20)
	for {
		n, readErr := response.Body.Read(buffer)
		if n > 0 {
			watchdog.Reset(d.idle)
			if _, err := file.Write(buffer[:n]); err != nil {
				file.Close()
				return err
			}
			have += int64(n)
			progress.at(have)
			d.steps.size(StepExtract, have, total)
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			file.Close()
			return &errInterrupted{have, total, cause(readErr)}
		}
	}
	if err := file.Close(); err != nil {
		return err
	}
	if have != total {
		return &errInterrupted{have, total, errors.New("the connection was closed early")}
	}
	progress.done()
	return nil
}

// verify compares the MD5 of the downloaded file with the one the server
// publishes next to it, in a file of the same name plus ".md5". A file that
// does not match is removed. A server that publishes none is accepted.
func (d *downloader) verify(ctx context.Context, address, final, part, name string) error {
	published, err := d.published(ctx, final+".md5", "")
	if err != nil {
		return fmt.Errorf("the download is complete, in %s, but its checksum could not be fetched: %w (run this again to check it)", part, err)
	}
	if published == "" && final != address {
		// Next to the address that was asked, then; but only if it names
		// this very file, because "latest" may have moved on meanwhile.
		if published, err = d.published(ctx, address+".md5", name); err != nil {
			published = ""
		}
	}
	if published == "" {
		fmt.Fprintln(d.out, "           the server publishes no checksum for it: only its size was checked")
		return nil
	}

	file, err := os.Open(part)
	if err != nil {
		return err
	}
	defer file.Close()
	hash := md5.New()
	if _, err := io.Copy(hash, file); err != nil {
		return err
	}
	if sum := hex.EncodeToString(hash.Sum(nil)); sum != published {
		os.Remove(part)
		return damaged{name: name, sum: sum, published: published}
	}
	fmt.Fprintln(d.out, "           its MD5 is the one the server publishes")
	return nil
}

// ErrDamaged is the failure of a download that arrived whole and is not the
// file the server publishes: the MD5 of what came is another. What came was
// removed, so trying again costs the whole download, here and on the server
// that sends it. Whoever tries again by itself is to tell this failure from
// the others, with errors.Is, and to be slower about it.
var ErrDamaged = errors.New("the extract arrived damaged")

// damaged is that failure, with what there is to tell about it.
type damaged struct{ name, sum, published string }

func (d damaged) Error() string {
	return fmt.Sprintf("%s arrived damaged: its MD5 is %s and the server publishes %s. It was removed: run this again to download it", d.name, d.sum, d.published)
}

func (damaged) Is(target error) bool { return target == ErrDamaged }

// published reads a checksum file: the MD5 in hexadecimal, then the name of
// the file it is of. It returns "" when there is no such file, when it is not
// a checksum file, or when a name is given and the file names another.
func (d *downloader) published(ctx context.Context, address, name string) (string, error) {
	response, err := d.send(ctx, http.MethodGet, address, 0)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound || response.StatusCode == http.StatusForbidden {
		return "", nil
	}
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%s: %s", address, response.Status)
	}
	content, err := io.ReadAll(io.LimitReader(response.Body, 4096))
	if err != nil {
		return "", err
	}
	fields := strings.Fields(string(content))
	if len(fields) == 0 || len(fields) > 2 || len(fields[0]) != 2*md5.Size {
		return "", nil
	}
	if _, err := hex.DecodeString(fields[0]); err != nil {
		return "", nil
	}
	if name != "" && (len(fields) != 2 || strings.TrimPrefix(fields[1], "*") != name) {
		return "", nil
	}
	return strings.ToLower(fields[0]), nil
}

// progress writes how far a download is, a line every ten seconds.
type progress struct {
	out         io.Writer
	have, total int64
	from        int64 // where this connection started
	started     time.Time
	last        time.Time // when the last line was written
}

func (p *progress) at(have int64) {
	p.have = have
	if now := time.Now(); now.Sub(p.last) >= 10*time.Second {
		p.last = now
		fmt.Fprintf(p.out, "           %6.0f of %.0f MB  %3d%%  %5.1f MB/s\n",
			float64(p.have)/1e6, float64(p.total)/1e6, p.have*100/p.total, p.rate())
	}
}

func (p *progress) done() {
	fmt.Fprintf(p.out, "           %s downloaded in %s (%.1f MB/s)\n", megabytes(p.have-p.from),
		time.Since(p.started).Round(time.Second/10), p.rate())
}

// rate is the speed of this connection, in megabytes per second.
func (p *progress) rate() float64 {
	return float64(p.have-p.from) / 1e6 / max(time.Since(p.started).Seconds(), 0.001)
}
