package setup

import (
	"bytes"
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"portfolio/internal/geo/nearby"
	"portfolio/internal/geo/pbf/pbftest"
)

// smallExtract is an .osm.pbf file with a street, two buildings, a cash
// machine, a bus stop and a bus route.
func smallExtract(t *testing.T) []byte {
	t.Helper()
	nodes := []pbftest.Node{
		{ID: 1, LatE7: -80_000_000, LonE7: -349_000_000},
		{ID: 2, LatE7: -80_000_000, LonE7: -348_940_000},
		{ID: 3, LatE7: -80_001_000, LonE7: -349_000_000, Tags: [][2]string{{"amenity", "atm"}}},
		{ID: 4, LatE7: -80_000_500, LonE7: -348_999_000, Tags: [][2]string{{"highway", "bus_stop"}}},
	}
	ways := []pbftest.Way{
		{ID: 10, Refs: []int64{1, 2}, Tags: [][2]string{{"highway", "residential"}, {"name", "Rua Um"}}},
		{ID: 11, Refs: []int64{1, 4, 3, 1}, Tags: [][2]string{{"building", "yes"}}},
		{ID: 12, Refs: []int64{2, 4, 3, 2}, Tags: [][2]string{{"building", "house"}}},
	}
	relations := []pbftest.Relation{{ID: 100, Members: []pbftest.Member{{Type: 1, ID: 10}},
		Tags: [][2]string{{"type", "route"}, {"route", "bus"}, {"ref", "042"}}}}
	file, err := pbftest.EncodeBytes(nodes, pbftest.Options{Dense: true, Sorted: true, Ways: ways, Relations: relations})
	if err != nil {
		t.Fatal(err)
	}
	return file
}

// machine is a computer with nothing on it and the servers it can reach.
type machine struct {
	t       *testing.T
	dir     string
	origin  *origin
	builds  *builds
	world   *world
	options Options
	out     *bytes.Buffer
}

func newMachine(t *testing.T) *machine {
	t.Helper()
	o := &origin{name: dayName, content: smallExtract(t)}
	extracts := httptest.NewServer(o)
	t.Cleanup(extracts.Close)
	published := &builds{has: map[string]bool{"/20261112.pmtiles": true}}
	maps := httptest.NewServer(published)
	t.Cleanup(maps.Close)

	m := &machine{t: t, dir: filepath.Join(t.TempDir(), "data", "geo"), origin: o, builds: published, world: &world{}, out: &bytes.Buffer{}}
	m.options = Options{
		Dir:     m.dir,
		Extract: extracts.URL + latestPath,
		Client:  extracts.Client(),
		Out:     m.out,
		Map:     Map{Source: maps.URL, Client: maps.Client()},
	}
	m.world.apply(&m.options.Map)
	return m
}

// run sets the machine up and returns what was asked of the servers and how
// often go-pmtiles ran meanwhile.
func (m *machine) run(options Options) (extractRequests []string, toolRuns int, err error) {
	m.t.Helper()
	m.out.Reset()
	m.origin.requests()
	before := len(m.world.runs)
	err = Run(context.Background(), options)
	return m.origin.requests(), len(m.world.runs) - before, err
}

// ready fails the test unless the folder has all that geoserver opens.
func (m *machine) ready(wantMap bool) {
	m.t.Helper()
	stores, err := OpenStores(m.dir)
	if err != nil {
		m.t.Fatalf("stores after setup: %v\n%s", err, m.out)
	}
	defer CloseStores(stores)
	if stores.Nodes.Len() != 4 || stores.Ways.Len() != 3 || stores.Relations.Len() != 1 {
		m.t.Errorf("stores hold %d nodes, %d ways, %d relations", stores.Nodes.Len(), stores.Ways.Len(), stores.Relations.Len())
	}
	index, err := nearby.Open(m.dir, stores)
	if err != nil {
		m.t.Fatalf("index after setup: %v\n%s", err, m.out)
	}
	index.Close()
	if _, err := os.Stat(filepath.Join(m.dir, MapName)); (err == nil) != wantMap {
		m.t.Errorf("map after setup: %v, want one: %v", err, wantMap)
	}
}

// extracts lists what the data folder has with the ending of an extract,
// pieces of downloads included.
func (m *machine) extracts() []string {
	m.t.Helper()
	paths, err := filepath.Glob(filepath.Join(m.dir, "*.osm.pbf*"))
	if err != nil {
		m.t.Fatal(err)
	}
	names := []string{}
	for _, path := range paths {
		names = append(names, filepath.Base(path))
	}
	return names
}

func (m *machine) remove(pattern string) {
	m.t.Helper()
	paths, _ := filepath.Glob(filepath.Join(m.dir, pattern))
	if len(paths) == 0 {
		m.t.Fatalf("nothing matches %s", pattern)
	}
	for _, path := range paths {
		if err := os.Remove(path); err != nil {
			m.t.Fatal(err)
		}
	}
}

func TestRunFromNothing(t *testing.T) {
	m := newMachine(t)

	// Nothing here, not even the folder: everything is fetched and built,
	// go-pmtiles included.
	asked, runs, err := m.run(m.options)
	if err != nil {
		t.Fatalf("%v\n%s", err, m.out)
	}
	m.ready(true)
	if len(asked) != 4 || runs != 1 || m.world.installs != 1 {
		t.Errorf("asked %q, %d runs of the tool, %d installs", asked, runs, m.world.installs)
	}
	if stores, err := OpenStores(m.dir); err == nil {
		if stores.Nodes.Source() != dayName {
			t.Errorf("the stores say they come from %q, want %q", stores.Nodes.Source(), dayName)
		}
		CloseStores(stores)
	}
	// The stores are built: the extract that was downloaded for them is gone.
	if left := m.extracts(); len(left) != 0 {
		t.Errorf("left in the data folder after the stores were built: %v", left)
	}
	first := m.out.String()
	for _, said := range []string{"stores:    none in", "extract:   ", "import:    ", "relations: 1 with 1 members", "index:     2 places", "(1 entries, one per street and cell) and 2 buildings in ", "map:       ", "build 20261112",
		filepath.Join(m.dir, dayName) + " is not needed any more, now that the stores are built, and was removed (0.0 MB)"} {
		if !strings.Contains(first, said) {
			t.Errorf("missing %q in:\n%s", said, first)
		}
	}

	// Again: all is here, so nothing is asked of anyone and nothing is built.
	stamp := func() string {
		info, err := os.Stat(filepath.Join(m.dir, "nodes.meta.json"))
		if err != nil {
			t.Fatal(err)
		}
		meta, _ := os.ReadFile(filepath.Join(m.dir, "near.meta.json"))
		return info.ModTime().String() + string(meta)
	}
	built := stamp()
	asked, runs, err = m.run(m.options)
	if err != nil || len(asked) != 0 || runs != 0 || m.world.installs != 1 || len(m.builds.asked) != 1 {
		t.Errorf("second run: %v, asked %q, %d runs, %d installs, builds asked %q\n%s", err, asked, runs, m.world.installs, m.builds.asked, m.out)
	}
	if stamp() != built {
		t.Error("the second run built something again")
	}
	if strings.Count(m.out.String(), "already") != 3 {
		t.Errorf("the second run should find all three things already here:\n%s", m.out)
	}
	m.ready(true)
}

func TestRunDoesWhatIsMissing(t *testing.T) {
	m := newMachine(t)
	// This machine keeps its extract, so that what is built again is built
	// with no download; TestRunDropsTheExtract is about the one that does not.
	m.options.KeepExtract = true
	if _, _, err := m.run(m.options); err != nil {
		t.Fatalf("%v\n%s", err, m.out)
	}

	// The map is gone: it is fetched, and nothing else is touched.
	m.remove(MapName)
	asked, runs, err := m.run(m.options)
	if err != nil || len(asked) != 0 || runs != 1 || strings.Contains(m.out.String(), "import:") || strings.Contains(m.out.String(), "index:     2 places") {
		t.Errorf("without the map: %v, asked %q, %d runs\n%s", err, asked, runs, m.out)
	}
	m.ready(true)

	// The index is gone: it is built from the stores, with no download.
	m.remove("near.*")
	asked, runs, err = m.run(m.options)
	if err != nil || len(asked) != 0 || runs != 0 || strings.Contains(m.out.String(), "import:") || !strings.Contains(m.out.String(), "index:     2 places") {
		t.Errorf("without the index: %v, asked %q, %d runs\n%s", err, asked, runs, m.out)
	}
	m.ready(true)

	// A store is gone: the extract that was kept is imported again, still
	// with no download, and the index, now of other stores, is built again.
	m.remove("ways.meta.json")
	asked, runs, err = m.run(m.options)
	if err != nil || len(asked) != 0 || runs != 0 || !strings.Contains(m.out.String(), "is already on this machine and is used as it is") || !strings.Contains(m.out.String(), "index:     2 places") {
		t.Errorf("without a store: %v, asked %q, %d runs\n%s", err, asked, runs, m.out)
	}
	m.ready(true)

	// A store is damaged: the same.
	if err := os.WriteFile(filepath.Join(m.dir, "nodes.meta.json"), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	asked, _, err = m.run(m.options)
	if err != nil || len(asked) != 0 || !strings.Contains(m.out.String(), "cannot be used") {
		t.Errorf("with a damaged store: %v, asked %q\n%s", err, asked, m.out)
	}
	m.ready(true)

	// Stores and extract gone: the extract is downloaded again.
	m.remove("relations.meta.json")
	m.remove("*.osm.pbf")
	asked, _, err = m.run(m.options)
	if err != nil || len(asked) != 4 {
		t.Errorf("without stores and extract: %v, asked %q\n%s", err, asked, m.out)
	}
	m.ready(true)

	// A download that was left half way does not pass for an extract.
	m.remove("nodes.meta.json")
	m.remove("*.osm.pbf")
	if err := os.WriteFile(filepath.Join(m.dir, dayName+partSuffix), m.origin.content[:100], 0o644); err != nil {
		t.Fatal(err)
	}
	asked, _, err = m.run(m.options)
	if err != nil || len(asked) != 4 || asked[2] != "GET "+dayPath+" bytes=100-" {
		t.Errorf("with half an extract: %v, asked %q\n%s", err, asked, m.out)
	}
	m.ready(true)
}

// TestRunDropsTheExtract is about the extract after the stores are built: the
// one in the data folder is removed, whoever put it there and whenever, and
// no other file is.
func TestRunDropsTheExtract(t *testing.T) {
	m := newMachine(t)
	if _, _, err := m.run(m.options); err != nil {
		t.Fatalf("%v\n%s", err, m.out)
	}
	m.ready(true)
	if left := m.extracts(); len(left) != 0 {
		t.Fatalf("left in the data folder: %v", left)
	}

	// A store is lost: with no extract here it is downloaded again, the
	// stores are built from it, and it is removed again.
	m.remove("ways.meta.json")
	asked, _, err := m.run(m.options)
	if err != nil || len(asked) != 4 || !strings.Contains(m.out.String(), "and was removed") {
		t.Errorf("without a store: %v, asked %q\n%s", err, asked, m.out)
	}
	m.ready(true)
	if left := m.extracts(); len(left) != 0 {
		t.Errorf("left in the data folder after building again: %v", left)
	}

	// A setup that was interrupted after its download, before the stores
	// were built: the extract that is in the folder is the one to build
	// from, with nothing asked of the server, and it goes only after that.
	m.remove("nodes.meta.json")
	if err := os.WriteFile(filepath.Join(m.dir, dayName), m.origin.content, 0o644); err != nil {
		t.Fatal(err)
	}
	asked, _, err = m.run(m.options)
	if err != nil || len(asked) != 0 || !strings.Contains(m.out.String(), "is already on this machine and is used as it is") || !strings.Contains(m.out.String(), "and was removed") {
		t.Errorf("with the extract here and no stores: %v, asked %q\n%s", err, asked, m.out)
	}
	m.ready(true)
	if left := m.extracts(); len(left) != 0 {
		t.Errorf("left in the data folder after building from the extract that was here: %v", left)
	}

	// What a setup that was interrupted, or one of before this, may have
	// left in the folder: the file of a day, the one of another day, one
	// named "latest", and a piece of a download. And what is not it. The
	// folder is complete: nothing is built and nobody is asked, and the
	// first four go away.
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(m.dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{dayName, "brazil-261101.osm.pbf", "brazil-latest.osm.pbf", dayName + partSuffix} {
		write(name, "an extract of this setup, or a piece of one")
	}
	others := []string{"chile-261111.osm.pbf", "brazil-2611.osm.pbf", "brazil-latest.osm.pbf.crdownload", "brazil-261111.osm.pbf.md5", "notes.txt"}
	for _, name := range others {
		write(name, "somebody's file")
	}
	folder := filepath.Join(m.dir, "brazil-261102.osm.pbf") // a folder with the name of a file
	if err := os.Mkdir(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	// A link in the folder to a file elsewhere: the link goes, the file stays.
	elsewhere := filepath.Join(t.TempDir(), "kept.osm.pbf")
	if err := os.WriteFile(elsewhere, m.origin.content, 0o644); err != nil {
		t.Fatal(err)
	}
	linked := os.Symlink(elsewhere, filepath.Join(m.dir, "brazil-261103.osm.pbf")) == nil

	asked, runs, err := m.run(m.options)
	if err != nil || len(asked) != 0 || runs != 0 {
		t.Errorf("complete, with extracts lying in it: %v, asked %q, %d runs\n%s", err, asked, runs, m.out)
	}
	m.ready(true)
	left := m.extracts()
	sort.Strings(left)
	if want := "brazil-2611.osm.pbf brazil-261102.osm.pbf brazil-261111.osm.pbf.md5 brazil-latest.osm.pbf.crdownload chile-261111.osm.pbf"; strings.Join(left, " ") != want {
		t.Errorf("left in the data folder:\n  %s\nwant\n  %s\n%s", strings.Join(left, " "), want, m.out)
	}
	if _, err := os.Stat(filepath.Join(m.dir, "notes.txt")); err != nil {
		t.Errorf("a file that is no extract: %v", err)
	}
	if kept, err := os.ReadFile(elsewhere); err != nil || !bytes.Equal(kept, m.origin.content) {
		t.Errorf("the file a link pointed to: %v", err)
	}
	said := m.out.String()
	removals := 4
	if linked {
		removals = 5
	}
	if strings.Count(said, "and was removed") != removals || strings.Count(said, "is what was left of a download that is not needed any more, and was removed") != 1 ||
		!strings.Contains(said, filepath.Join(m.dir, "brazil-261101.osm.pbf")+" is not needed any more, now that the stores are built, and was removed (0.0 MB)") {
		t.Errorf("what was removed is not told, a line each:\n%s", said)
	}

	// Kept when that is asked: the extract stays where the download left
	// it, and that is said. A piece of a download is kept too, in silence.
	m = newMachine(t)
	m.options.KeepExtract = true
	if _, _, err := m.run(m.options); err != nil {
		t.Fatalf("%v\n%s", err, m.out)
	}
	if kept, err := os.ReadFile(filepath.Join(m.dir, dayName)); err != nil || !bytes.Equal(kept, m.origin.content) {
		t.Errorf("the extract that was to be kept: %v", err)
	}
	if !strings.Contains(m.out.String(), filepath.Join(m.dir, dayName)+" is not needed any more, now that the stores are built, and is kept, as asked") || strings.Contains(m.out.String(), "removed") {
		t.Errorf("keeping is not told:\n%s", m.out)
	}
	if err := os.WriteFile(filepath.Join(m.dir, "brazil-261101.osm.pbf"+partSuffix), []byte("half"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.run(m.options); err != nil || len(m.extracts()) != 2 || strings.Contains(m.out.String(), "what was left") {
		t.Errorf("kept, a second time: %v, in the folder %v\n%s", err, m.extracts(), m.out)
	}
	// The same folder without asking to keep: now they go.
	m.options.KeepExtract = false
	if _, _, err := m.run(m.options); err != nil || len(m.extracts()) != 0 {
		t.Errorf("not kept any more: %v, in the folder %v\n%s", err, m.extracts(), m.out)
	}

	// An extract that is a file named by its path is never removed, not
	// even inside the data folder with the name of the one that is fetched.
	m = newMachine(t)
	if err := os.MkdirAll(m.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	named := filepath.Join(m.dir, dayName)
	if err := os.WriteFile(named, m.origin.content, 0o644); err != nil {
		t.Fatal(err)
	}
	options := m.options
	options.Extract = named
	if asked, _, err := m.run(options); err != nil || len(asked) != 0 {
		t.Fatalf("from a file named by its path: %v, asked %q\n%s", err, asked, m.out)
	}
	m.ready(true)
	if kept, err := os.ReadFile(named); err != nil || !bytes.Equal(kept, m.origin.content) || strings.Contains(m.out.String(), "not needed") {
		t.Errorf("the file that was named by its path: %v\n%s", err, m.out)
	}

	// A copy found in another folder of the machine is used where it is and
	// stays there; what the data folder has of the extract goes all the same.
	m = newMachine(t)
	downloads := t.TempDir()
	found := filepath.Join(downloads, "brazil-261109.osm.pbf")
	if err := os.WriteFile(found, m.origin.content, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(m.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(m.dir, dayName+partSuffix), m.origin.content[:100], 0o644); err != nil {
		t.Fatal(err)
	}
	options = m.options
	options.Search = []string{downloads}
	if asked, _, err := m.run(options); err != nil || len(asked) != 0 {
		t.Fatalf("with a copy in another folder: %v, asked %q\n%s", err, asked, m.out)
	}
	m.ready(true)
	if kept, err := os.ReadFile(found); err != nil || !bytes.Equal(kept, m.origin.content) || len(m.extracts()) != 0 {
		t.Errorf("the copy in another folder: %v; in the data folder: %v\n%s", err, m.extracts(), m.out)
	}
}

func TestSameExtract(t *testing.T) {
	same := [][2]string{
		{"brazil-latest.osm.pbf", "brazil-latest.osm.pbf"},
		{"brazil-latest.osm.pbf", "brazil-261109.osm.pbf"},
		{"brazil-latest.osm.pbf", "brazil-250101.osm.pbf"},
		{"brazil-261109.osm.pbf", "brazil-261109.osm.pbf"},
		{"sao-paulo-latest.osm.pbf", "sao-paulo-261109.osm.pbf"},
		{"extract.osm.pbf", "extract.osm.pbf"},
	}
	for _, pair := range same {
		if !sameExtract(pair[0], pair[1]) {
			t.Errorf("%s was not taken for a copy of %s", pair[1], pair[0])
		}
	}
	other := [][2]string{
		{"brazil-latest.osm.pbf", "panama-261109.osm.pbf"},            // another country, with a name as long
		{"brazil-latest.osm.pbf", "chile-261109.osm.pbf"},             // another country
		{"brazil-latest.osm.pbf", "brazil-261109.osm.pbf.part"},       // a download of ours that did not finish
		{"brazil-latest.osm.pbf", "brazil-261109.osm.pbf.crdownload"}, // or of a browser
		{"brazil-latest.osm.pbf", "brazil-261109.osm.bz2"},            // another format
		{"brazil-latest.osm.pbf", "brazil-2611.osm.pbf"},              // not a day
		{"brazil-latest.osm.pbf", "brazil-26110a.osm.pbf"},
		{"brazil-latest.osm.pbf", "brazil-2611099.osm.pbf"},
		{"brazil-latest.osm.pbf", "brazil-internal-261109.osm.pbf"},
		{"brazil-latest.osm.pbf", "brazil-.osm.pbf"},
		{"brazil-latest.osm.pbf", "north-brazil-261109.osm.pbf"},
		{"brazil-latest.osm.pbf", "brazil-261109.osm.pbf (1)"},
		{"brazil-261109.osm.pbf", "brazil-261110.osm.pbf"}, // a certain day was asked for
		{"brazil-261109.osm.pbf", "brazil-latest.osm.pbf"},
		{"-latest.osm.pbf", "-261109.osm.pbf"},
		{"", ""},
		{".", "."},
	}
	for _, pair := range other {
		if sameExtract(pair[0], pair[1]) {
			t.Errorf("%q was taken for a copy of %q", pair[1], pair[0])
		}
	}
}

func TestRunUsesTheCopyThatIsHere(t *testing.T) {
	// The extract was downloaded by hand, days ago, and is in another
	// folder. The server has a newer one. Nothing is asked of the server:
	// the old copy is imported from where it is.
	m := newMachine(t)
	downloads := t.TempDir()
	old := filepath.Join(downloads, "brazil-261109.osm.pbf")
	if err := os.WriteFile(old, m.origin.content, 0o644); err != nil {
		t.Fatal(err)
	}
	longAgo := time.Now().Add(-30 * 24 * time.Hour)
	os.Chtimes(old, longAgo, longAgo)
	// Things that are not it, in the folders looked at first.
	elsewhere := t.TempDir()
	for name, content := range map[string]string{
		"chile-261111.osm.pbf":             "another country",
		"brazil-261111.osm.pbf.part":       "half a download",
		"brazil-261111.osm.pbf.crdownload": "half a download of the browser",
		"brazil-261110.osm.pbf":            "", // nothing in it
	} {
		os.WriteFile(filepath.Join(elsewhere, name), []byte(content), 0o644)
	}
	os.Mkdir(filepath.Join(elsewhere, "brazil-261108.osm.pbf"), 0o755) // a folder with the name of a file
	options := m.options
	options.Search = []string{filepath.Join(elsewhere, "not-there"), elsewhere, downloads}

	asked, _, err := m.run(options)
	if err != nil || len(asked) != 0 {
		t.Fatalf("with an old copy on the machine: %v, asked %q\n%s", err, asked, m.out)
	}
	m.ready(true)
	if !strings.Contains(m.out.String(), old+" is already on this machine") {
		t.Errorf("the copy that was used is not named:\n%s", m.out)
	}
	stores, err := OpenStores(m.dir)
	if err != nil {
		t.Fatal(err)
	}
	if stores.Nodes.Source() != "brazil-261109.osm.pbf" {
		t.Errorf("the stores say they come from %q", stores.Nodes.Source())
	}
	CloseStores(stores)
	// It was read where it was: not moved, not copied.
	if _, err := os.Stat(old); err != nil {
		t.Errorf("the copy is gone from its folder: %v", err)
	}
	if copies, _ := filepath.Glob(filepath.Join(m.dir, "*.osm.pbf*")); len(copies) != 0 {
		t.Errorf("copied into the data folder: %v", copies)
	}

	// Stores lost: built again from the same old copy, still asking nothing.
	m.remove("nodes.meta.json")
	if asked, _, err = m.run(options); err != nil || len(asked) != 0 {
		t.Errorf("building again from the old copy: %v, asked %q\n%s", err, asked, m.out)
	}
	m.ready(true)

	// Two copies in the folder: the one that arrived last. One in the data
	// folder: that one, before any other folder.
	newer := filepath.Join(downloads, "brazil-latest.osm.pbf")
	os.WriteFile(newer, m.origin.content, 0o644)
	if got := findExtract("brazil-latest.osm.pbf", options.Search); got != newer {
		t.Errorf("of two copies, %s was taken", got)
	}
	inData := filepath.Join(m.dir, "brazil-250101.osm.pbf")
	os.WriteFile(inData, m.origin.content, 0o644)
	os.Chtimes(inData, longAgo.Add(-time.Hour), longAgo.Add(-time.Hour))
	if got := findExtract("brazil-latest.osm.pbf", append([]string{m.dir}, options.Search...)); got != inData {
		t.Errorf("with a copy in the data folder, %s was taken", got)
	}
	// Another extract was asked for: none of these is it.
	if got := findExtract("chile-latest.osm.pbf", []string{m.dir, downloads}); got != "" {
		t.Errorf("%s was taken for the extract of Chile", got)
	}

	// The copy is not whole: the error says which file and what to do, and
	// the server is still not asked, because that is for the user to decide.
	m = newMachine(t)
	downloads = t.TempDir()
	broken := filepath.Join(downloads, "brazil-261109.osm.pbf")
	os.WriteFile(broken, m.origin.content[:len(m.origin.content)-20], 0o644)
	options = m.options
	options.Search = []string{downloads}
	asked, _, err = m.run(options)
	if err == nil || !strings.Contains(err.Error(), broken) || !strings.Contains(err.Error(), "remove it") || len(asked) != 0 {
		t.Errorf("with a copy that is not whole: %v, asked %q", err, asked)
	}
	// Removed, as the error says: now it is downloaded.
	os.Remove(broken)
	if asked, _, err = m.run(options); err != nil || len(asked) != 4 {
		t.Errorf("after removing the broken copy: %v, asked %q\n%s", err, asked, m.out)
	}
	m.ready(true)
}

func TestRunChoices(t *testing.T) {
	// An extract that is a file here: nothing is downloaded, and the map can be left out.
	m := newMachine(t)
	local := filepath.Join(t.TempDir(), "somewhere-else.osm.pbf")
	if err := os.WriteFile(local, m.origin.content, 0o644); err != nil {
		t.Fatal(err)
	}
	options := m.options
	options.Extract = local
	options.NoMap = true
	asked, runs, err := m.run(options)
	if err != nil || len(asked) != 0 || runs != 0 || m.world.installs != 0 || len(m.builds.asked) != 0 {
		t.Errorf("from a local extract, without map: %v, asked %q, %d runs, %d installs\n%s", err, asked, runs, m.world.installs, m.out)
	}
	m.ready(false)
	// The map is asked for later: only the map is done.
	options.NoMap = false
	if asked, runs, err = m.run(options); err != nil || len(asked) != 0 || runs != 1 {
		t.Errorf("the map afterwards: %v, asked %q, %d runs\n%s", err, asked, runs, m.out)
	}
	m.ready(true)

	// A file that is not there, and an address that is not an extract.
	m = newMachine(t)
	options = m.options
	options.Extract = filepath.Join(t.TempDir(), "missing.osm.pbf")
	if _, _, err := m.run(options); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("an extract that is not there: %v", err)
	}
	options.Extract = strings.Replace(m.options.Extract, "brazil", "atlantis", 1)
	if _, _, err := m.run(options); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("an address with no extract: %v", err)
	}
	if entries, _ := os.ReadDir(m.dir); len(entries) != 0 {
		t.Errorf("left behind after failing: %v", entries)
	}

	// The map cannot be fetched: the error says the rest is ready, and it
	// is; when the map can be fetched, a new run fetches it and only it.
	m = newMachine(t)
	m.world.toolFails = errors.New("exit status 1")
	_, _, err = m.run(m.options)
	if err == nil || !strings.Contains(err.Error(), "the stores and the index are ready") {
		t.Fatalf("with a map that cannot be fetched: %v\n%s", err, m.out)
	}
	m.ready(false)
	m.world.toolFails = nil
	if asked, runs, err = m.run(m.options); err != nil || len(asked) != 0 || runs != 1 {
		t.Errorf("the map on a second run: %v, asked %q, %d runs\n%s", err, asked, runs, m.out)
	}
	m.ready(true)

	// No data folder named.
	if err := Run(context.Background(), Options{}); err == nil {
		t.Error("Run without a folder: no error")
	}
}

func TestRunReadOnlyFolder(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes wherever it wants: nothing to see as root")
	}
	m := newMachine(t)
	if _, _, err := m.run(m.options); err != nil {
		t.Fatalf("%v\n%s", err, m.out)
	}
	lock := func(mode os.FileMode) {
		if err := os.Chmod(m.dir, mode); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { os.Chmod(m.dir, 0o755) })

	// Everything is here: a folder that cannot be written to is no obstacle.
	lock(0o555)
	if asked, runs, err := m.run(m.options); err != nil || len(asked) != 0 || runs != 0 {
		t.Errorf("complete and read-only: %v, asked %q, %d runs\n%s", err, asked, runs, m.out)
	}

	// Something is missing: the error is about the folder, said before
	// anything is fetched, and not about whatever would have been written.
	lock(0o755)
	m.remove(MapName)
	lock(0o555)
	asked, runs, err := m.run(m.options)
	if err == nil || !strings.Contains(err.Error(), "cannot be written") || runs != 0 || len(m.builds.asked) != 1 {
		t.Errorf("map missing, read-only: %v, %d runs, builds asked %q", err, runs, m.builds.asked)
	}
	lock(0o755)
	m.remove("near.meta.json")
	lock(0o555)
	if _, _, err = m.run(m.options); err == nil || !strings.Contains(err.Error(), "cannot be written") {
		t.Errorf("index missing, read-only: %v", err)
	}
	lock(0o755)
	m.remove("nodes.meta.json")
	lock(0o555)
	if asked, _, err = m.run(m.options); err == nil || !strings.Contains(err.Error(), "cannot be written") || len(asked) != 0 {
		t.Errorf("stores missing, read-only: %v, asked %q", err, asked)
	}
	_ = asked

	// Writable again: all of it is done.
	lock(0o755)
	if _, _, err := m.run(m.options); err != nil {
		t.Fatalf("%v\n%s", err, m.out)
	}
	m.ready(true)

	// An extract that cannot be removed, because the folder is complete and
	// read-only, is told and left: the setup has nothing else to do there.
	spent := filepath.Join(m.dir, dayName)
	if err := os.WriteFile(spent, m.origin.content, 0o644); err != nil {
		t.Fatal(err)
	}
	lock(0o555)
	if asked, runs, err := m.run(m.options); err != nil || len(asked) != 0 || runs != 0 || !strings.Contains(m.out.String(), spent+" is not needed any more, now that the stores are built, but could not be removed: ") {
		t.Errorf("complete, read-only, with an extract in it: %v, asked %q, %d runs\n%s", err, asked, runs, m.out)
	}
	if _, err := os.Stat(spent); err != nil {
		t.Errorf("the extract that could not be removed: %v", err)
	}
}

func TestRunDownloadFails(t *testing.T) {
	// The extract arrives damaged: nothing is imported from it, and the
	// next run, with the server well, sets everything up.
	m := newMachine(t)
	m.origin.wrongSum = true
	// Whoever called can tell that it was this, and not another failure.
	if _, _, err := m.run(m.options); err == nil || !strings.Contains(err.Error(), "damaged") || !errors.Is(err, ErrDamaged) {
		t.Fatalf("with a damaged extract: %v\n%s", err, m.out)
	}
	if _, err := OpenStores(m.dir); err == nil {
		t.Fatal("stores were built from a damaged extract")
	}
	if entries, _ := os.ReadDir(m.dir); len(entries) != 0 {
		t.Errorf("left behind: %v", entries)
	}
	m.origin.wrongSum = false
	if _, _, err := m.run(m.options); err != nil {
		t.Fatalf("%v\n%s", err, m.out)
	}
	m.ready(true)
}
