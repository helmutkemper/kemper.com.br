package api

import (
	"net/http"
	"time"

	"portfolio/internal/metrics"
)

// volume is the disk, or the part of one, that the data folder is on.
type volume struct {
	Bytes     uint64 `json:"bytes"`     // its size
	BytesFree uint64 `json:"bytesFree"` // how much of it a program may still write to
}

// volume answers GET /v1/metrics/volume: how large is the volume the data
// folder is on, and how much of it is free? One item, or none on a system
// that cannot be asked (see metrics.Volume).
func (s service) volume(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	params := newQuery(r)
	if wrong := params.done(); wrong != nil {
		fail(w, started, *wrong)
		return
	}
	size, free, known, err := metrics.Volume(s.dataDir)
	if err != nil {
		broken(w, started, r, err)
		return
	}
	var volumes []volume
	if known {
		volumes = append(volumes, volume{Bytes: size, BytesFree: free})
	}
	send(w, started, http.StatusOK, meta{}, volumes)
}
