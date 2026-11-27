// Command geotiles fetches the map that geoserver draws when it must not
// depend on the internet: the tiles of one region, cut out of the newest
// daily build of the Protomaps basemap and saved as map.pmtiles in the data
// folder. geosetup does the same as one of its steps, when there is no map
// yet; this command replaces the map that is there.
//
//	geotiles -data data/geo                                         Porto Alegre and the cities around it
//	geotiles -data data/geo -bbox -46.83,-23.80,-46.36,-23.35       another region: west,south,east,north
//	geotiles -data data/geo -build 20261111                         that build instead of the newest
//
// The cutting is done by go-pmtiles, the tool of the Protomaps project. It
// reads only the parts of the build that the region needs, so a city costs
// tens of megabytes of a file of more than a hundred gigabytes. When it is
// not installed, this command installs it, as this would by hand:
//
//	go install github.com/protomaps/go-pmtiles@latest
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
	dataDir := flag.String("data", "", "directory holding the store files, where map.pmtiles is written")
	bbox := flag.String("bbox", setup.DefaultBox, "region to fetch, in degrees: west,south,east,north")
	build := flag.String("build", "", "day of the build to use, as YYYYMMDD (default: the newest of the last days)")
	source := flag.String("source", setup.DefaultTiles, "address the builds are published at")
	tool := flag.String("tool", "", "the go-pmtiles program (default: looked for in the PATH and in the bin folder of Go, and installed when not found)")
	flag.Parse()

	if *dataDir == "" || flag.NArg() > 0 {
		flag.Usage()
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	_, err := setup.FetchMap(ctx, setup.Map{Dir: *dataDir, Box: *bbox, Build: *build, Source: *source, Tool: *tool, Out: os.Stdout})
	if err != nil {
		fmt.Fprintln(os.Stderr, "geotiles:", err)
		os.Exit(1)
	}
	fmt.Println("geoserver draws the map from this file the next time it starts")
}
