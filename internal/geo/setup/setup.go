// Package setup brings a data folder from nothing to what geoserver needs:
// the OpenStreetMap extract downloaded, the stores and the index built from
// it, and the tiles of the map fetched.
//
// Every step is done only when its result is not there yet. Run on a folder
// that is complete it does nothing, and run again after it was interrupted it
// goes on from where it stopped, download included.
//
// The extract, hundreds of megabytes of somebody else's bandwidth, is
// downloaded only when no copy of it is found on the machine. A copy that is
// found is used however old it is: newer data is never a reason to download.
//
// Once the stores are built nothing reads the extract again, and the one in
// the data folder is removed: it is the largest file of a folder that may be
// on a small disk. A copy found anywhere else on the machine is not touched.
package setup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"portfolio/internal/geo/nearby"
)

// Options says what to set up. Only Dir has no default.
type Options struct {
	Dir     string   // the data folder; it is created when it does not exist
	Extract string   // the .osm.pbf to build from, a file or an address to download; "" is DefaultExtract
	Search  []string // folders where a copy of the extract is looked for before it is downloaded, after Dir
	Workers int      // decoding goroutines of the import; 0 is one per processor
	NoMap   bool     // leave the map out: the page then draws it from the internet

	// KeepExtract leaves in the data folder the extract the stores were
	// built from. Without it that file is removed once the stores are
	// built: a later build, which only a change of the stores' format asks
	// for, downloads it again.
	KeepExtract bool

	Map    Map          // which map to fetch; its Dir and Out are filled in from here
	Out    io.Writer    // receives what is being done
	Client *http.Client // downloads the extract; nil is a client of its own

	// Progress is told how far the setup is, step by step, for whoever
	// shows that while it runs. Nil when nobody does.
	Progress *Progress
}

// Run does what is missing in the data folder, in order: the stores (from an
// extract that is downloaded unless one is already there), the index, the map.
func Run(ctx context.Context, o Options) error {
	steps := []string{StepExtract, StepStores, StepIndex, StepMap}
	if o.NoMap {
		steps = steps[:len(steps)-1] // not a step of this setup
	}
	o.Progress.plan(steps...)
	err := o.run(ctx)
	if err != nil {
		o.Progress.fail()
	}
	return err
}

// run is Run without the telling of how it ended.
func (o Options) run(ctx context.Context) error {
	if o.Dir == "" {
		return errors.New("no data folder given")
	}
	if o.Out == nil {
		o.Out = io.Discard
	}
	out := o.Out
	if err := os.MkdirAll(o.Dir, 0o755); err != nil {
		return err
	}

	stores, err := OpenStores(o.Dir)
	imported := err != nil
	if err == nil {
		fmt.Fprintf(out, "stores:    already in %s, from %s, built %s\n", o.Dir, stores.Nodes.Source(), stores.Nodes.BuiltAt())
		o.Progress.end(StepExtract) // not needed
		o.Progress.end(StepStores)
	} else {
		if !hasStoreFiles(o.Dir) {
			fmt.Fprintf(out, "stores:    none in %s yet\n", o.Dir)
		} else {
			fmt.Fprintf(out, "stores:    those in %s cannot be used (%v): they are built again\n", o.Dir, err)
		}
		if err := writable(o.Dir); err != nil {
			return err
		}
		extract, found, err := o.extract(ctx)
		if err != nil {
			return err
		}
		o.Progress.end(StepExtract)
		fmt.Fprintf(out, "import:    %s\n", extract)
		o.Progress.start(StepStores)
		if err := importFile(ctx, extract, o.Dir, o.Workers, out, o.Progress); err != nil {
			if found && ctx.Err() == nil {
				// Not a file this run downloaded and checked.
				return fmt.Errorf("%s, which was found on this machine, could not be imported: %w\n"+
					"  if the file is incomplete or damaged, remove it and run this again: the extract is then downloaded", extract, err)
			}
			return err
		}
		if stores, err = OpenStores(o.Dir); err != nil {
			return err
		}
		o.Progress.end(StepStores)
	}
	defer CloseStores(stores)

	// The stores are complete, built now or before: nothing reads the
	// extract again.
	o.dropExtract()

	// New stores get a new index, whatever index is there.
	if index, err := nearby.Open(o.Dir, stores); err == nil && !imported {
		index.Close()
		fmt.Fprintln(out, "index:     already here, and of these stores")
	} else {
		if err == nil {
			index.Close()
		}
		if err := writable(o.Dir); err != nil {
			return err
		}
		o.Progress.start(StepIndex)
		if err := BuildIndex(stores, o.Dir, out); err != nil {
			return err
		}
	}
	o.Progress.end(StepIndex)

	mapPath := filepath.Join(o.Dir, MapName)
	if info, err := os.Stat(mapPath); o.NoMap {
		fmt.Fprintln(out, "map:       left out, as asked: the page draws it from the internet")
	} else if err == nil {
		fmt.Fprintf(out, "map:       already here, %s (%s)\n", mapPath, megabytes(info.Size()))
	} else {
		if err := writable(o.Dir); err != nil {
			return err
		}
		fmt.Fprintln(out, "map:       the tiles of the region, cut out of the Protomaps basemap")
		tiles := o.Map
		tiles.Dir = o.Dir
		tiles.Out = out
		o.Progress.start(StepMap)
		if _, err := FetchMap(ctx, tiles); err != nil {
			return fmt.Errorf("the stores and the index are ready, but the map could not be fetched: %w", err)
		}
	}
	o.Progress.end(StepMap)
	return nil
}

// extract returns the path of the .osm.pbf file to import, downloading it
// when that is what it takes. Found says that the file was already on the
// machine and was taken as it is.
func (o Options) extract(ctx context.Context) (file string, found bool, err error) {
	source := o.Extract
	if source == "" {
		source = DefaultExtract
	}
	if !isAddress(source) {
		if _, err := os.Stat(source); err != nil {
			return "", false, err
		}
		return source, false, nil
	}
	// A copy that is already here is the one to use, of whatever day it is:
	// it is hundreds of megabytes that do not have to cross the network
	// again, and it may be all there is without a network.
	asked := extractName(source)
	if file := findExtract(asked, append([]string{o.Dir}, o.Search...)); file != "" {
		fmt.Fprintf(o.Out, "extract:   %s is already on this machine and is used as it is: nothing is downloaded, and no newer one is asked for\n", file)
		return file, true, nil
	}
	fmt.Fprintf(o.Out, "extract:   %s\n", source)
	client := o.Client
	if client == nil {
		// No limit on the whole download, which takes what it takes; a
		// limit on how long the server may take to start answering.
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.ResponseHeaderTimeout = time.Minute
		client = &http.Client{Transport: transport}
	}
	download := &downloader{client: client, out: o.Out, idle: time.Minute, pause: 5 * time.Second, steps: o.Progress}
	file, err = download.fetch(ctx, source, o.Dir)
	return file, false, err
}

// dropExtract removes from the data folder the extract that this setup
// fetches, and what is left of a download of it, when the stores are built.
// It goes by where the file is, not by who put it there, so that a setup
// that was interrupted after its download leaves nothing behind either:
//
//   - only the data folder is looked at. A copy that was found in another
//     folder of the machine is somebody's file, and stays;
//   - only an extract that is fetched from an address. A file that was named
//     by its path stays, wherever it is.
//
// A file that cannot be removed is told and left there: the setup did its
// work, and a folder that is complete may well be read-only.
func (o Options) dropExtract() {
	source := o.Extract
	if source == "" {
		source = DefaultExtract
	}
	if !isAddress(source) {
		return
	}
	asked := extractName(source)
	entries, err := os.ReadDir(o.Dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		piece := strings.HasSuffix(name, partSuffix)
		if entry.IsDir() || !sameExtract(asked, strings.TrimSuffix(name, partSuffix)) {
			continue
		}
		file := filepath.Join(o.Dir, name)
		what := "is not needed any more, now that the stores are built"
		if piece {
			what = "is what was left of a download that is not needed any more"
		}
		if o.KeepExtract {
			if !piece {
				fmt.Fprintf(o.Out, "extract:   %s %s, and is kept, as asked\n", file, what)
			}
			continue
		}
		// The size of a regular file is worth telling. A link is removed
		// as a link: what it points to is somebody's file.
		size := ""
		if info, err := entry.Info(); err == nil && info.Mode().IsRegular() {
			size = " (" + megabytes(info.Size()) + ")"
		}
		if err := os.Remove(file); err != nil {
			fmt.Fprintf(o.Out, "extract:   %s %s, but could not be removed: %v\n", file, what, err)
			continue
		}
		fmt.Fprintf(o.Out, "extract:   %s %s, and was removed%s\n", file, what, size)
	}
}

// isAddress says whether an extract is to be fetched, and not a file here.
func isAddress(source string) bool {
	return strings.HasPrefix(source, "http://") || strings.HasPrefix(source, "https://")
}

// extractName is the name of the file an address is of.
func extractName(address string) string {
	return path.Base(strings.SplitN(address, "?", 2)[0])
}

// UsualFolders lists where, besides the data folder, an extract downloaded
// by hand is likely to be: the folder the program is run from and the
// Downloads folder of the user (DOWNLOADS_DIR, when set, as for
// update-portfolio.sh).
func UsualFolders() []string {
	folders := []string{"."}
	if downloads := os.Getenv("DOWNLOADS_DIR"); downloads != "" {
		folders = append(folders, downloads)
	} else if home, err := os.UserHomeDir(); err == nil {
		folders = append(folders, filepath.Join(home, "Downloads"))
	}
	return folders
}

// findExtract looks in the folders, in order, for a copy of the extract that
// was asked for by this name, and returns the newest one of the first folder
// that has any, or "". Its age does not matter. A download that is not
// complete has another ending (".part", or the browser's own) and does not
// count; neither does an empty file.
func findExtract(asked string, folders []string) string {
	for _, folder := range folders {
		entries, err := os.ReadDir(folder)
		if err != nil {
			continue
		}
		newest, newestTime := "", time.Time{}
		for _, entry := range entries {
			if !sameExtract(asked, entry.Name()) {
				continue
			}
			// Stat, not the entry's own info: a link to the file is the file.
			info, err := os.Stat(filepath.Join(folder, entry.Name()))
			if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
				continue
			}
			if newest == "" || info.ModTime().After(newestTime) {
				newest, newestTime = filepath.Join(folder, entry.Name()), info.ModTime()
			}
		}
		if newest != "" {
			return newest
		}
	}
	return ""
}

// sameExtract says whether a file has the name of the extract that was asked
// for: that very name or, when "latest" was asked for, the name the server
// gives the file of a day, with six digits in the place of "latest":
// sul-latest.osm.pbf is sul-261110.osm.pbf, and was sul-261109.osm.pbf.
func sameExtract(asked, name string) bool {
	if name == asked {
		return asked != "" && asked != "." && asked != "/"
	}
	before, after, isLatest := strings.Cut(asked, "-latest.")
	if !isLatest || before == "" || !strings.HasPrefix(name, before+"-") || !strings.HasSuffix(name, "."+after) {
		return false
	}
	day := name[len(before)+1 : len(name)-len(after)-1]
	if len(day) != 6 {
		return false
	}
	for _, digit := range day {
		if digit < '0' || digit > '9' {
			return false
		}
	}
	return true
}

// writable fails when no file can be created in the data folder. It is asked
// before each thing that has to be written there, and only then: a folder
// that is complete may well be read-only. Without it the first to notice
// would be whatever writes first, with an error about its own file.
func writable(dir string) error {
	probe, err := os.CreateTemp(dir, ".geosetup-*")
	if err != nil {
		return fmt.Errorf("the data folder cannot be written to: %w\n"+
			"  in a container the programs run as user 65532: on Linux, make the folder that user's (chown 65532) before the first run", err)
	}
	probe.Close()
	return os.Remove(probe.Name())
}

// hasStoreFiles says whether the folder holds any file of a store. One that
// holds none is new; one that holds some and cannot be opened had a build
// that did not finish, or was damaged.
func hasStoreFiles(dir string) bool {
	for _, pattern := range []string{"nodes.*", "ways.*", "relations.*"} {
		if paths, _ := filepath.Glob(filepath.Join(dir, pattern)); len(paths) > 0 {
			return true
		}
	}
	return false
}
