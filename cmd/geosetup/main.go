// Command geosetup prepares a data folder from nothing, with everything
// geoserver needs, fetching what has to be fetched:
//
//   - the OpenStreetMap extract of the South of Brazil, downloaded from Geofabrik;
//   - the stores and the index, built from it (what geobuild does);
//   - the tiles of the map of the region, cut out of the Protomaps basemap
//     (what geotiles does), with go-pmtiles installed for it when missing.
//
// Each step is skipped when its result is already there, and a download that
// was interrupted goes on from where it stopped: it can always be run again.
//
// The extract is downloaded only when there is no copy of it on the machine.
// One is looked for, by its name (sul-latest.osm.pbf, or sul- and the six
// digits of a day), in the data folder, in the folder the command is run
// from and in the Downloads folder of the user. A copy that is found is used
// as it is, however old: a newer one is never a reason to download.
//
// Once the stores are built nothing reads the extract again, and the one in
// the data folder is removed: there it is the setup's own, and the largest
// file of a folder that may be on a small disk. A copy found in another
// folder, and a file named with -pbf, are never touched. -keep-extract keeps
// the one in the data folder too: a later build of the stores, which only a
// change of their format asks for, then needs no download.
//
// With -addr the steps can be followed in a browser while they are done: the
// program answers at that address with a page that shows them, and gives the
// address up when it ends. Given the address the site will be at, the page
// goes to the site as soon as geoserver takes it.
//
//	geosetup -data data/geo
//	geosetup -data data/geo -addr localhost:8080                       the same, shown at http://localhost:8080 meanwhile
//	geosetup -data data/geo -pbf /somewhere/sul-261109.osm.pbf         an extract that is somewhere else
//	geosetup -data data/geo -bbox -46.83,-23.80,-46.36,-23.35          the map of another region
//	geosetup -data data/geo -no-map                                    the page then draws its map from the internet
//	geosetup -data data/geo -keep-extract                              the extract stays in the folder after the stores are built
//
// The defaults are the South of Brazil and the map of Porto Alegre, where the
// pages of the site open. The whole country is:
//
//	geosetup -data data/geo -pbf https://download.geofabrik.de/south-america/brazil-latest.osm.pbf
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"

	"portfolio/internal/geo/setup"
)

func main() {
	dataDir := flag.String("data", "", "directory that receives everything; it is created when it does not exist")
	extract := flag.String("pbf", setup.DefaultExtract, "the .osm.pbf to build from: an address to download, or a file")
	bbox := flag.String("bbox", setup.DefaultBox, "region of the map, in degrees: west,south,east,north")
	noMap := flag.Bool("no-map", false, "do not fetch the map: the page draws it from the internet")
	keepExtract := flag.Bool("keep-extract", false, "keep in the data folder the extract the stores are built from, which is otherwise removed once they are built")
	mapSource := flag.String("map-source", setup.DefaultTiles, "address the builds of the map are published at")
	workers := flag.Int("workers", 0, "decoding goroutines of the import (0 = one per CPU)")
	addr := flag.String("addr", "", "address to show the steps at, in a page, while they are done (as localhost:8080); default: nowhere")
	flag.Parse()

	if *dataDir == "" || flag.NArg() > 0 {
		flag.Usage()
		os.Exit(2)
	}
	// Checked before anything is downloaded, not after hundreds of megabytes.
	if _, err := setup.ParseBox(*bbox); err != nil {
		fmt.Fprintln(os.Stderr, "geosetup:", err)
		os.Exit(2)
	}

	// Nobody watching, unless an address was given to be watched at.
	var progress *setup.Progress
	var shown *panel
	if *addr != "" {
		progress = &setup.Progress{}
		var err error
		if shown, err = openPanel(*addr, progress); err != nil {
			fmt.Fprintln(os.Stderr, "geosetup:", err)
			os.Exit(1)
		}
		fmt.Printf("page:      http://%s shows these steps while they are done\n", shown.where())
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	err := setup.Run(ctx, setup.Options{
		Dir:         *dataDir,
		Extract:     *extract,
		Search:      setup.UsualFolders(),
		Workers:     *workers,
		NoMap:       *noMap,
		KeepExtract: *keepExtract,
		Map:         setup.Map{Box: *bbox, Source: *mapSource},
		Out:         os.Stdout,
		Progress:    progress,
	})
	if shown != nil {
		shown.close()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "geosetup:", err)
		os.Exit(1)
	}
	fmt.Printf("ready:     go run ./cmd/geoserver -data %s\n", *dataDir)
}
