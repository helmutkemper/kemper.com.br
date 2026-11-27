package api

import (
	"net/http"
	"time"

	"portfolio/internal/metrics"
)

// program is what the server holds of the machine at the moment it is
// asked.
type program struct {
	Since      string `json:"since"`      // when the program started: an instant in UTC
	Goroutines int    `json:"goroutines"` // how many exist now
	Processors int    `json:"processors"` // how many may run the program at the same time

	// Memory, in bytes. The data files are mapped in memory and are in
	// neither number: their pages are of the cache of the system, which
	// takes them back whenever it needs the room.
	HeapBytes   uint64 `json:"heapBytes"`   // the objects of the program: those in use and those not collected yet
	SystemBytes uint64 `json:"systemBytes"` // all the program has from the system and has not given back
}

// process answers GET /v1/metrics/process: what does the server hold of the
// machine right now? One item.
func (s service) process(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	params := newQuery(r)
	if wrong := params.done(); wrong != nil {
		fail(w, started, *wrong)
		return
	}
	now := metrics.ReadProcess()
	send(w, started, http.StatusOK, meta{}, []program{{
		Since:      now.Since.UTC().Format(time.RFC3339),
		Goroutines: now.Goroutines, Processors: now.Processors,
		HeapBytes: now.HeapBytes, SystemBytes: now.SystemBytes,
	}})
}
