package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"portfolio/internal/api"
	"portfolio/internal/geo/setup"
	"portfolio/internal/setupview"
)

// page is what the address shows while the setup runs: its steps, read from
// the one endpoint beside it.
var page = setupview.HTML

const (
	// recently is how long ago the steps may have been asked for someone to
	// count as looking; a page that is open asks every second.
	recently = 5 * time.Second

	// lastLook is how long, at most, the end of the setup waits for whoever
	// is looking to ask once more and see how it ended.
	lastLook = 3 * time.Second
)

// panel serves, while a setup runs, a page with its steps.
type panel struct {
	server   *http.Server
	listener net.Listener
	address  string // as it was asked for

	recently time.Duration // see the constant
	lastLook time.Duration // see the constant

	asked atomic.Int64  // when the steps were last asked for, in nanoseconds since 1970; zero is never
	over  atomic.Bool   // the setup has ended
	told  chan struct{} // closed once the steps were asked for after the setup ended
	once  sync.Once
}

// openPanel takes the address and starts answering at it. It fails when the
// address cannot be had, which is the time to say so: before anything is
// downloaded.
func openPanel(address string, progress *setup.Progress) (*panel, error) {
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return nil, err
	}
	p := &panel{listener: listener, address: address, recently: recently, lastLook: lastLook, told: make(chan struct{})}
	p.server = &http.Server{
		Handler:           p.handler(progress),
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      30 * time.Second,
	}
	go p.server.Serve(listener) // it ends when close shuts the server down
	return p, nil
}

// handler returns the two things the address answers: the page, and the
// steps of the setup in the form every endpoint under /v1 uses.
func (p *panel) handler(progress *setup.Progress) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		// This address is the home page of the site as soon as the setup
		// is over: a browser must not keep this page for it.
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Length", strconv.Itoa(len(page)))
		w.Write(page)
	})
	api.RegisterSetup(mux, setupview.Steps(progress))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		isSteps := r.Method == http.MethodGet && r.URL.Path == "/v1/setup/steps"
		// Read before the answer is made: an answer that began after the
		// setup ended tells how it ended.
		wasOver := p.over.Load()
		mux.ServeHTTP(w, r)
		if isSteps {
			p.asked.Store(time.Now().UnixNano())
			if wasOver {
				p.once.Do(func() { close(p.told) })
			}
		}
	})
}

// where returns the address to open in a browser on this machine: the host
// as it was asked for, and the port that was got, which is another only
// when any port was asked for.
func (p *panel) where() string {
	host, _, _ := net.SplitHostPort(p.address)
	_, port, err := net.SplitHostPort(p.listener.Addr().String())
	if err != nil {
		return p.listener.Addr().String()
	}
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = "localhost" // listening at every address of the machine
	}
	return net.JoinHostPort(host, port)
}

// close gives the address up, for the server of the site to take it. A page
// that is open asks for the steps every second and would find nobody: when
// one asked a moment ago, it is given the time to ask once more and see how
// the setup ended. With nobody looking, nothing is waited for.
func (p *panel) close() {
	p.over.Store(true)
	if last := p.asked.Load(); last != 0 && time.Since(time.Unix(0, last)) < p.recently {
		select {
		case <-p.told:
		case <-time.After(p.lastLook):
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := p.server.Shutdown(ctx); errors.Is(err, context.DeadlineExceeded) {
		p.server.Close() // an answer still on its way after a second is cut
	}
}
