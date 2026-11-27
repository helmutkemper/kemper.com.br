package main

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"log"
	"net/http"
	"os"
	"regexp"
	"runtime/debug"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"portfolio/internal/api"
	"portfolio/internal/geo/setup"
	"portfolio/internal/metrics"
	"portfolio/internal/setupview"
)

// gate answers with the handler it holds at the moment: that of a site being
// set up, and then, from one request to the next, the site.
type gate struct {
	now atomic.Pointer[http.Handler]
}

func (g *gate) ServeHTTP(w http.ResponseWriter, r *http.Request) { (*g.now.Load()).ServeHTTP(w, r) }

// set puts a handler in the place of the one that was there.
func (g *gate) set(next http.Handler) { g.now.Store(&next) }

// installAddress is where the page of the setup is while the server sets
// itself up: the page the window over the pages of the site shows.
const installAddress = "/instalacao/"

// popup is the window put over a page of the site while the site is being
// set up.
//
//go:embed popup.html
var popup []byte

// scripts finds the scripts of a page.
var scripts = regexp.MustCompile(`(?is)<script\b.*?</script>\s*`)

// blocked returns a page of the site as it is shown while the site is being
// set up: what it looks like, without what it does, and over it the window
// that shows the setup. The page itself is left as it is.
func blocked(page []byte) []byte {
	still := scripts.ReplaceAll(page, nil)
	end := bytes.LastIndex(still, []byte("</body>"))
	if end < 0 {
		end = len(still)
	}
	shown := make([]byte, 0, len(still)+len(popup))
	shown = append(shown, still[:end]...)
	shown = append(shown, popup...)
	return append(shown, still[end:]...)
}

// installing returns what the site answers while its data folder is being
// filled. The steps of the setup are at /v1/setup/steps, and every other
// question under /v1 is answered "not yet". The pages of the site are shown
// at their addresses, without their scripts, under a window that cannot be
// closed and shows the page of the setup: that page, the same one geosetup
// shows, is at installAddress, reads the steps, and tells the window when
// the site is there, which loads the address again. Any other address shows
// the page of the setup alone. All but that page and the files the pages are
// made of says 503, "not at the moment", and when to come back: this is not
// the site.
func installing(progress *setup.Progress) http.Handler {
	mux := http.NewServeMux()
	api.RegisterInstalling(mux, setupview.Steps(progress))

	notYet := func(w http.ResponseWriter) {
		w.Header().Set("Retry-After", api.RetryInstalling)
		// Never to be kept: the same address is a page of the site soon.
		w.Header().Set("Cache-Control", "no-store")
	}
	html := func(w http.ResponseWriter, status int, page []byte) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Length", strconv.Itoa(len(page)))
		w.WriteHeader(status)
		w.Write(page)
	}
	under := func(page []byte) http.HandlerFunc {
		shown := blocked(page)
		return func(w http.ResponseWriter, _ *http.Request) {
			notYet(w)
			html(w, http.StatusServiceUnavailable, shown)
		}
	}
	// A page is at its address, and the address written without its last
	// slash is sent to it: said here, as the site says it, and not left to
	// ServeMux, which answers that with 301 up to Go 1.25 and with 307 from
	// Go 1.26 on.
	at := func(address string, page http.HandlerFunc) {
		mux.HandleFunc("GET "+address+"{$}", page)
		mux.Handle("GET "+strings.TrimSuffix(address, "/"), http.RedirectHandler(address, http.StatusMovedPermanently))
	}
	mux.HandleFunc("GET /{$}", under(homePage))
	panel := under(panelPage)
	for _, address := range panelPages {
		at(address, panel)
	}
	at(observabilityAddress, under(observabilityPage))
	at(gameAddress, under(gamePage))
	// What the pages are made of is in the program, and is the same before
	// and after.
	mux.HandleFunc("GET /assets/{name...}", assetFiles(bundledFiles()))

	at(installAddress, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		html(w, http.StatusOK, setupview.HTML)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		notYet(w)
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "the site is being set up", http.StatusServiceUnavailable)
			return
		}
		html(w, http.StatusServiceUnavailable, setupview.HTML)
	})
	return mux
}

// installer fills a data folder for the server that will serve it.
type installer struct {
	// run does what is missing in the folder; setup.Run, outside tests.
	run func(ctx context.Context, o setup.Options) error
	// What is waited after an attempt that failed, before the next one: at
	// first, and at most. Each wait is twice the one before.
	pause, longest time.Duration
	// The most that is waited after a download that arrived damaged, which
	// are counted apart from the other failures and double their own wait:
	// there, trying again costs the whole download.
	longestDamaged time.Duration
}

// The waits of a server left alone. What stops a setup is most often a
// network or a server that is out for a while, and trying again every
// quarter of an hour costs nothing. A download that arrives damaged is
// another matter: the file was removed, and each new attempt is the whole
// download again. That costs the owner of this machine nothing, traffic
// that comes in is not charged for, but the server that sends the file is
// somebody else's and counts what each address takes: the one of Geofabrik
// was described by who runs it, in 2018, as letting some forty files
// through and then one an hour, and an address past that is served slowly
// or not at all, which is a site that does not come up. One damaged download
// is chance, and is tried again after a minute. If it goes on, the wait
// doubles up to that hour: seven downloads in the first hour and then one
// an hour, under thirty a day, where a quarter of an hour would make ninety.
var patient = installer{run: setup.Run, pause: time.Minute, longest: 15 * time.Minute, longestDamaged: time.Hour}

// waits tells how long to wait after each attempt that failed.
type waits struct {
	of      installer
	next    time.Duration // after a failure that costs little to try again
	damaged int           // downloads that arrived damaged, so far
}

// after returns the wait that follows a failure: twice the one before among
// its own kind, from the first pause up to the most that kind waits.
func (w *waits) after(failure error) time.Duration {
	if errors.Is(failure, setup.ErrDamaged) {
		w.damaged++
		wait := w.of.pause
		for n := 1; n < w.damaged && wait < w.of.longestDamaged; n++ {
			wait *= 2
		}
		return min(wait, w.of.longestDamaged)
	}
	if w.next == 0 {
		w.next = w.of.pause
	}
	wait := w.next
	w.next = min(2*w.next, w.of.longest)
	return wait
}

// fill does what is missing in the data folder, and does not give up: an
// attempt that fails is said in the log, and after a wait another is made,
// which goes on from what the ones before left. It returns when the folder
// is complete, or with the reason the server stopped answering, which ends
// the program anyway.
func (i installer) fill(ctx context.Context, o options, progress *setup.Progress, stopped <-chan error) error {
	waiting := waits{of: i}
	began := time.Now()
	for {
		highest := watchMemory()
		err := i.run(ctx, setup.Options{
			Dir:     o.dataDir,
			Extract: o.extract,
			Search:  setup.UsualFolders(),
			// A map given as a file from elsewhere is the map: none is cut.
			NoMap:       o.noMap || o.tilesPath != "",
			KeepExtract: o.keepExtract,
			Map:         setup.Map{Box: o.bbox, Source: o.mapSource},
			Out:         os.Stdout,
			Progress:    progress,
		})
		most := highest()
		if err == nil {
			// The import used memory the server will not need again: it
			// goes back to the system now, not when the runtime sees fit.
			debug.FreeOSMemory()
			log.Printf("%s is ready, %s after the server started; the program held at most %d MB of memory of its own meanwhile, and holds %d MB now (the files it reads mapped are not in these)",
				o.dataDir, time.Since(began).Round(time.Second), most>>20, metrics.ReadProcess().SystemBytes>>20)
			return nil
		}
		log.Printf("setting up %s failed: %v", o.dataDir, err)
		wait := waiting.after(err)
		if errors.Is(err, setup.ErrDamaged) {
			log.Printf("trying again in %s: downloads that arrived damaged so far, %d, and each one doubles this wait, up to %s; what is done stays done", wait, waiting.damaged, i.longestDamaged)
		} else {
			log.Printf("trying again in %s; what is done stays done", wait)
		}
		select {
		case err := <-stopped:
			return err
		case <-time.After(wait):
		}
	}
}

// watchMemory looks, four times a second, at how much memory the program
// has from the system, and returns a function that stops the looking and
// tells the most it saw. A setup is where the server needs most: the number
// says how small a machine can be and still set itself up.
func watchMemory() (highest func() uint64) {
	stop := make(chan struct{})
	seen := make(chan uint64)
	go func() {
		most := metrics.ReadProcess().SystemBytes
		tick := time.NewTicker(250 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-tick.C:
				most = max(most, metrics.ReadProcess().SystemBytes)
			case <-stop:
				seen <- max(most, metrics.ReadProcess().SystemBytes)
				return
			}
		}
	}()
	return func() uint64 {
		close(stop)
		return <-seen
	}
}
