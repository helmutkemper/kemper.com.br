package setup

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"portfolio/internal/geo/fullscan"
	"portfolio/internal/geo/importer"
	"portfolio/internal/geo/nearby"
	"portfolio/internal/geo/nodestore"
	"portfolio/internal/geo/relstore"
	"portfolio/internal/geo/waystore"
)

// OpenStores opens the node, way and relation stores of a data folder. On an
// error nothing is left open.
func OpenStores(dir string) (fullscan.Stores, error) {
	var stores fullscan.Stores
	var err error
	if stores.Nodes, err = nodestore.Open(dir); err != nil {
		return fullscan.Stores{}, err
	}
	if stores.Ways, err = waystore.Open(dir); err != nil {
		stores.Nodes.Close()
		return fullscan.Stores{}, err
	}
	if stores.Relations, err = relstore.Open(dir); err != nil {
		stores.Nodes.Close()
		stores.Ways.Close()
		return fullscan.Stores{}, err
	}
	return stores, nil
}

// CloseStores closes what OpenStores opened.
func CloseStores(stores fullscan.Stores) {
	stores.Nodes.Close()
	stores.Ways.Close()
	stores.Relations.Close()
}

// Import builds the three stores of a data folder from an .osm.pbf file and
// writes what it counted to out. Zero workers means one per processor.
func Import(ctx context.Context, inputPath, dir string, workers int, out io.Writer) error {
	return importFile(ctx, inputPath, dir, workers, out, nil)
}

// importFile is Import telling, as the stores step of a setup, how much of
// the file was read. The file is read once, from start to end, so that says
// how far the import is.
func importFile(ctx context.Context, inputPath, dir string, workers int, out io.Writer, steps *Progress) error {
	file, err := os.Open(inputPath)
	if err != nil {
		return err
	}
	defer file.Close()
	var input io.Reader = file
	if steps != nil {
		info, err := file.Stat()
		if err != nil {
			return err
		}
		steps.size(StepStores, 0, info.Size())
		input = counted{input: file, steps: steps, step: StepStores}
	}

	started := time.Now()
	stats, err := importer.Import(ctx, input, dir, importer.Options{
		Workers:       workers,
		Source:        filepath.Base(inputPath),
		ProgressEvery: 10_000_000,
		Progress: func(nodes, ways, relations uint64) {
			fmt.Fprintf(out, "  %4d million nodes  %4d million ways  %5.1f million relations  %6.1fs\n",
				nodes/1_000_000, ways/1_000_000, float64(relations)/1e6, time.Since(started).Seconds())
		},
	})
	if err != nil {
		return err
	}

	fmt.Fprintf(out, "nodes:     %d (%d with tags) in %s\n", stats.Nodes, stats.TaggedNodes, stats.NodesElapsed.Round(time.Millisecond))
	fmt.Fprintf(out, "ways:      %d (%d closed) with %d points in %s\n", stats.Ways, stats.ClosedWays, stats.WayPoints, stats.WaysElapsed.Round(time.Millisecond))
	if stats.MissingRefs > 0 {
		fmt.Fprintf(out, "           %d node references in %d ways point outside the file and were left out\n", stats.MissingRefs, stats.WaysWithMissingRefs)
	}
	fmt.Fprintf(out, "relations: %d with %d members in %s\n", stats.Relations, stats.RelationMembers, stats.RelationsElapsed.Round(time.Millisecond))
	if stats.Header != nil {
		fmt.Fprintf(out, "source written by %q, declared sorted: %v, %d blocks read\n",
			stats.Header.WritingProgram, stats.Header.SortedByTypeThenID(), stats.Blocks)
	}
	return nil
}

// BuildIndex builds, in the data folder, the index that answers what is
// around a point, from stores already open, and writes what it holds to out.
func BuildIndex(stores fullscan.Stores, dir string, out io.Writer) error {
	built, err := nearby.Build(stores, dir)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "index:     %d places (cash machines, banks, bus stops), %d bus routes (%d entries, one per route member and cell)\n",
		built.Spots, built.Routes, built.TransitEntries)
	fmt.Fprintf(out, "           the streets (%d entries, one per street and cell) and %d buildings in %s\n", built.StreetEntries, built.Buildings, built.Elapsed.Round(time.Millisecond))
	// How many places the map has of each category says how far an answer
	// by category can be trusted: OpenStreetMap is as complete as its
	// volunteers made it.
	fmt.Fprintf(out, "places:    %d by category\n", built.Places)
	const perLine = 5
	for start := 0; start < len(built.ByCategory); start += perLine {
		var line []string
		for _, count := range built.ByCategory[start:min(start+perLine, len(built.ByCategory))] {
			line = append(line, fmt.Sprintf("%s %d", count.Category.ID(), count.Places))
		}
		fmt.Fprintf(out, "           %s\n", strings.Join(line, ", "))
	}
	return nil
}
