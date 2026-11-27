package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The item of /v1/metrics/storage, with every key it has.
type storedItem struct {
	File, Kind *string
	Bytes      *int64
}

// room asks how much room the data takes and returns the items, each
// checked to have all its keys, with the answer they came in.
func room(t *testing.T, site http.Handler) ([]storedItem, *httptest.ResponseRecorder) {
	t.Helper()
	recorder := ask(site, "GET", "/v1/metrics/storage")
	answer := read[storedItem](t, recorder)
	if recorder.Code != http.StatusOK || answer.Meta.Next != "" || answer.Meta.Error != nil {
		t.Fatalf("status %d, %s", recorder.Code, recorder.Body)
	}
	for i, item := range *answer.Data {
		if item.File == nil || item.Kind == nil || item.Bytes == nil {
			t.Fatalf("item %d lacks a key: %s", i, recorder.Body)
		}
	}
	return *answer.Data, recorder
}

func TestStorage(t *testing.T) {
	site, _, dir := townIn(t)

	// A folder as the import and the index leave it: the files of the three
	// stores, then those of the index, each with the size it has on the
	// disk, and nothing else.
	items, recorder := room(t, site)
	want := []string{
		"nodes.coord store", "nodes.dir store", "nodes.low store", "nodes.meta.json store", "nodes.tagidx store", "nodes.tags store",
		"relations.dir store", "relations.low store", "relations.members store", "relations.meta.json store", "relations.offset store", "relations.tags store",
		"ways.dir store", "ways.geom store", "ways.low store", "ways.meta.json store", "ways.offset store", "ways.tags store",
		"near.buildings index", "near.meta.json index", "near.places index", "near.spots index", "near.streets index", "near.transit index",
	}
	if len(items) != len(want) {
		t.Fatalf("%d items, want %d: %s", len(items), len(want), recorder.Body)
	}
	for i, item := range items {
		if got := *item.File + " " + *item.Kind; got != want[i] {
			t.Errorf("item %d is %q, want %q", i, got, want[i])
		}
		if info, err := os.Stat(filepath.Join(dir, *item.File)); err != nil || info.Size() != *item.Bytes || *item.Bytes <= 0 {
			t.Errorf("%s: %d bytes, and the disk says %v (%v)", *item.File, *item.Bytes, info, err)
		}
	}
	if !strings.HasPrefix(recorder.Body.String(), `{"meta":{},"data":[{"file":"nodes.coord","kind":"store","bytes":`) {
		t.Errorf("the form of the answer: %s", recorder.Body)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != len(want) {
		t.Fatalf("the folder has %d files (%v), and %d were listed", len(entries), err, len(want))
	}

	// What else a data folder may hold: the map, the extract everything
	// came from, and things the server knows nothing of. Those are added
	// up, wherever they are, and not named.
	write := func(name string, size int) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), make([]byte, size), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("map.pmtiles", 1000)
	write("brazil-261118.osm.pbf", 5000)
	write("brazil-261117.osm.pbf", 4000)
	write("brazil-261119.osm.pbf.part", 300) // a download that did not finish
	write("notes of mine.txt", 70)
	write(".DS_Store", 9)
	write("empty", 0)
	write("kept/aside/nodes.coord", 20)     // has the name of a file of a store, and is not in its place
	write("kept/another.osm.pbf", 1)        // nor is this one
	write("near.places.pmtiles.osm.pbf", 2) // the beginning of a name says what a file is
	write("visits.csv", 12345)              // the visits are told to nobody, not even as a size
	write("visits.csv.new", 678)            // nor while the file is written
	write("kept/visits.csv", 3)             // a file with that name elsewhere is a file like any other
	outside := filepath.Join(t.TempDir(), "elsewhere.osm.pbf")
	if err := os.WriteFile(outside, make([]byte, 600), 0o644); err != nil {
		t.Fatal(err)
	}
	links := os.Symlink(outside, filepath.Join(dir, "linked.osm.pbf")) == nil // a link to a file counts as the file
	if links {
		if err := os.Symlink(filepath.Join(dir, "nothing there"), filepath.Join(dir, "broken.osm.pbf")); err != nil {
			t.Fatal(err)
		}
		// A link to a folder is neither a file nor a folder to go into.
		if err := os.Symlink(filepath.Dir(outside), filepath.Join(dir, "a folder elsewhere")); err != nil {
			t.Fatal(err)
		}
	}

	items, recorder = room(t, site)
	rest := []string{"near.places.pmtiles.osm.pbf index 2", "map.pmtiles map 1000", "brazil-261117.osm.pbf extract 4000", "brazil-261118.osm.pbf extract 5000", " other 403"}
	if links {
		rest = append(rest, "linked.osm.pbf extract 600")
	}
	listed := map[string]bool{}
	for _, item := range items {
		listed[*item.File+" "+*item.Kind+" "+strconv.FormatInt(*item.Bytes, 10)] = true
	}
	for _, one := range rest {
		if !listed[one] {
			t.Errorf("%q is not in the answer: %s", one, recorder.Body)
		}
	}
	if len(items) != len(want)+len(rest) {
		t.Errorf("%d items, want %d: %s", len(items), len(want)+len(rest), recorder.Body)
	}
	// In the order of the kinds, and by name inside each; the rest last.
	order := map[string]int{"store": 0, "index": 1, "map": 2, "extract": 3, "other": 4}
	for i := 1; i < len(items); i++ {
		before, after := items[i-1], items[i]
		if order[*before.Kind] > order[*after.Kind] || (*before.Kind == *after.Kind && *before.File >= *after.File) {
			t.Errorf("out of order: %s %s before %s %s", *before.Kind, *before.File, *after.Kind, *after.File)
		}
	}
	if last := items[len(items)-1]; *last.File != "" || *last.Kind != "other" || *last.Bytes != 300+70+9+0+20+1+3 {
		t.Errorf("the rest: %q %s %d bytes", *last.File, *last.Kind, *last.Bytes)
	}
	if strings.Contains(recorder.Body.String(), "notes") || strings.Contains(recorder.Body.String(), "DS_Store") || strings.Contains(recorder.Body.String(), "kept") ||
		strings.Contains(recorder.Body.String(), "part") || strings.Contains(recorder.Body.String(), "broken") || strings.Contains(recorder.Body.String(), "visits") || strings.Contains(recorder.Body.String(), filepath.Base(dir)) {
		t.Errorf("a name that should not be told: %s", recorder.Body)
	}

	// It has no parameters, and says so.
	refused := ask(site, "GET", "/v1/metrics/storage?kind=store")
	if failure := read[storedItem](t, refused).Meta.Error; refused.Code != http.StatusBadRequest || failure == nil || failure.Code != "bad_parameter" || failure.Parameter != "kind" {
		t.Errorf("with a parameter: status %d, %s", refused.Code, refused.Body)
	}
}

// A folder that cannot be read is a failure of the server, said in the form
// of every failure, and the reason stays in the log.
func TestStorageOfAFolderThatIsGone(t *testing.T) {
	gone := service{dataDir: filepath.Join(t.TempDir(), "no such folder")}
	recorder := httptest.NewRecorder()
	gone.storage(recorder, httptest.NewRequest("GET", "/v1/metrics/storage", nil))
	if failure := read[storedItem](t, recorder).Meta.Error; recorder.Code != http.StatusInternalServerError || failure == nil || failure.Code != "internal" ||
		strings.Contains(recorder.Body.String(), "no such folder") {
		t.Errorf("status %d, %s", recorder.Code, recorder.Body)
	}
}

func TestKindOf(t *testing.T) {
	for name, want := range map[string]string{
		"nodes.coord": "store", "nodes.meta.json": "store", "ways.geom": "store", "relations.members": "store", "near.streets": "index", "near.meta.json": "index",
		"map.pmtiles": "map", "map.part.pmtiles": "map", "brazil-latest.osm.pbf": "extract", "brazil-261118.osm.pbf": "extract", "monaco.osm.pbf": "extract",
		"brazil-261118.osm.pbf.part": "other", "nodes": "other", "nodescoord": "other", "nearby.txt": "other", "wayside.txt": "other", "relationship": "other", "anear.spots": "other", "pmtiles": "other", "x.pbf": "other", "": "other", ".DS_Store": "other",
	} {
		if got := kindOf(name); got != want {
			t.Errorf("%q is %s, want %s", name, got, want)
		}
	}
}
