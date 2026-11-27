package api

import (
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"portfolio/internal/visits"
)

// stored is one file of the data folder and the room it takes on the disk.
type stored struct {
	File  string `json:"file"`  // its name, "nodes.coord"; empty in the item that adds up the files the server knows nothing of
	Kind  string `json:"kind"`  // one of a set, see kinds
	Bytes int64  `json:"bytes"` // its length
}

// kinds are what a file of the data folder can be, in the order they are
// listed:
//
//	store    what was made of the OpenStreetMap extract: the nodes, the ways and the relations
//	index    what the searches look things up in
//	map      the tiles the map is drawn from
//	extract  the OpenStreetMap file everything was built from
//	other    whatever else is in the folder, added up in one item with no name
var kinds = map[string]int{"store": 0, "index": 1, "map": 2, "extract": 3, "other": 4}

// kindOf tells what a file of the data folder is, by its name.
func kindOf(name string) string {
	switch {
	case strings.HasPrefix(name, "nodes."), strings.HasPrefix(name, "ways."), strings.HasPrefix(name, "relations."):
		return "store"
	case strings.HasPrefix(name, "near."):
		return "index"
	case strings.HasSuffix(name, ".pmtiles"):
		return "map"
	case strings.HasSuffix(name, ".osm.pbf"):
		return "extract"
	}
	return "other"
}

// storedIn lists the files of a data folder with their sizes: the stores,
// the index, the map and the extract by name, in that order, and then, in
// one item with no name, the sum of everything else that is in the folder
// or in a folder inside it. The names of files the server knows nothing of
// are nobody's business. A link to a file counts as the file. The file of
// the visits, and the one it is written to, are left out altogether: how
// much was counted is told to nobody, not even as a size.
func storedIn(dir string) ([]stored, error) {
	dir = filepath.Clean(dir)
	var files []stored
	other, others := int64(0), false
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		info, err := os.Stat(path)
		if errors.Is(err, fs.ErrNotExist) {
			return nil // gone since it was listed, or a link to nothing
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		kind := "other"
		if filepath.Dir(path) == dir {
			if entry.Name() == visits.File || entry.Name() == visits.File+".new" {
				return nil
			}
			kind = kindOf(entry.Name())
		}
		if kind == "other" {
			other, others = other+info.Size(), true
			return nil
		}
		files = append(files, stored{File: entry.Name(), Kind: kind, Bytes: info.Size()})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.SliceStable(files, func(i, j int) bool {
		if files[i].Kind != files[j].Kind {
			return kinds[files[i].Kind] < kinds[files[j].Kind]
		}
		return files[i].File < files[j].File
	})
	if others {
		files = append(files, stored{Kind: "other", Bytes: other})
	}
	return files, nil
}

// storage answers GET /v1/metrics/storage: how much room does the data take
// on the disk, file by file? One item for each file of the data folder that
// the server knows by name, and a last one for all the rest, when there is
// any. The sizes are read from the disk at each request.
func (s service) storage(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	params := newQuery(r)
	if wrong := params.done(); wrong != nil {
		fail(w, started, *wrong)
		return
	}
	files, err := storedIn(s.dataDir)
	if err != nil {
		broken(w, started, r, err)
		return
	}
	send(w, started, http.StatusOK, meta{}, files)
}
