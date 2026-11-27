// Command geobuild converts an OpenStreetMap .osm.pbf file into the node, way
// and relation stores used by the site, and builds the index that answers
// what is around a point.
//
//	geobuild -in sul-latest.osm.pbf -out data/geo
//	geobuild -out data/geo -index-only      rebuild only the index, from the stores already there
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"time"

	"portfolio/internal/geo/nearby"
	"portfolio/internal/geo/setup"
)

func main() {
	inputPath := flag.String("in", "", "path of the .osm.pbf file to import")
	outputDir := flag.String("out", "", "directory that receives the store files")
	workers := flag.Int("workers", 0, "decoding goroutines (0 = one per CPU)")
	verify := flag.Bool("verify", false, "re-read the finished stores and the index and check their consistency")
	indexOnly := flag.Bool("index-only", false, "keep the stores in -out and rebuild only the index")
	flag.Parse()

	if *outputDir == "" || (*inputPath == "") != *indexOnly {
		fmt.Fprintln(os.Stderr, "geobuild: give -in and -out to import a file, or -out and -index-only to rebuild the index")
		flag.Usage()
		os.Exit(2)
	}
	if err := run(*inputPath, *outputDir, *workers, *verify); err != nil {
		fmt.Fprintln(os.Stderr, "geobuild:", err)
		os.Exit(1)
	}
}

func run(inputPath, outputDir string, workers int, verify bool) error {
	if inputPath != "" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		if err := setup.Import(ctx, inputPath, outputDir, workers, os.Stdout); err != nil {
			return err
		}
	}

	stores, err := setup.OpenStores(outputDir)
	if err != nil {
		return err
	}
	defer setup.CloseStores(stores)
	if err := setup.BuildIndex(stores, outputDir, os.Stdout); err != nil {
		return err
	}

	entries, err := os.ReadDir(outputDir)
	if err != nil {
		return err
	}
	total := int64(0)
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || entry.IsDir() {
			continue
		}
		fmt.Printf("  %-20s %12d bytes\n", entry.Name(), info.Size())
		total += info.Size()
	}
	fmt.Printf("  %-20s %12d bytes (%.2f GB)\n", "total", total, float64(total)/1e9)

	if verify {
		verifyStarted := time.Now()
		if err := stores.Nodes.Verify(); err != nil {
			return err
		}
		if err := stores.Ways.Verify(); err != nil {
			return err
		}
		if err := stores.Relations.Verify(); err != nil {
			return err
		}
		index, err := nearby.Open(outputDir, stores)
		if err != nil {
			return err
		}
		defer index.Close()
		if err := index.Verify(); err != nil {
			return err
		}
		fmt.Printf("stores and index verified in %s\n", time.Since(verifyStarted).Round(time.Millisecond))
	}
	return nil
}
