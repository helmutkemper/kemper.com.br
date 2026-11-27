package api

import (
	"net/http"
	"time"
)

// dataset is what the server holds: where it came from and how much of it
// there is.
type dataset struct {
	Source  string `json:"source"`  // the file of OpenStreetMap the data was read from
	BuiltAt string `json:"builtAt"` // when it was read: an instant in UTC, "2026-11-11T18:03:52Z"

	// How many of each thing: counts, with no unit.
	Nodes        int `json:"nodes"`        // points of the map
	Ways         int `json:"ways"`         // streets and outlines
	Relations    int `json:"relations"`    // lines and sets
	Places       int `json:"places"`       // places of the categories /v1/categories lists
	TransitLines int `json:"transitLines"` // bus lines, one for each direction of travel
}

// dataset answers GET /v1/dataset: what data is this server answering
// from? One item.
func (s service) dataset(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	params := newQuery(r)
	if wrong := params.done(); wrong != nil {
		fail(w, started, *wrong)
		return
	}
	stores := s.router.Stores
	send(w, started, http.StatusOK, meta{}, []dataset{{
		Source: stores.Nodes.Source(), BuiltAt: stores.Nodes.BuiltAt(),
		Nodes: stores.Nodes.Len(), Ways: stores.Ways.Len(), Relations: stores.Relations.Len(),
		Places: s.index.PlaceCount(), TransitLines: s.index.Routes(),
	}})
}
