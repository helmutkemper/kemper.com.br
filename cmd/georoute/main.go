// Command georoute finds the fastest way by car between two points, using
// the stores and the index built by geobuild.
//
//	georoute -data data/geo -lat -30.0275 -lon -51.2281 -to-lat -30.0647 -to-lon -51.2335
//	georoute ... -geojson route.geojson     also write the line, to look at it on a map (geojson.io opens the file)
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"os"
	"time"

	"portfolio/internal/geo/fullscan"
	"portfolio/internal/geo/nearby"
	"portfolio/internal/geo/nodestore"
	"portfolio/internal/geo/relstore"
	"portfolio/internal/geo/route"
	"portfolio/internal/geo/waystore"
)

func main() {
	dataDir := flag.String("data", "", "directory holding the store files")
	lat := flag.Float64("lat", math.NaN(), "latitude of the start, in degrees")
	lon := flag.Float64("lon", math.NaN(), "longitude of the start")
	toLat := flag.Float64("to-lat", math.NaN(), "latitude of the end")
	toLon := flag.Float64("to-lon", math.NaN(), "longitude of the end")
	geojsonPath := flag.String("geojson", "", "file that receives the line of the route as GeoJSON")
	asJSON := flag.Bool("json", false, "write the complete answer as JSON")
	flag.Parse()

	if *dataDir == "" {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(*dataDir, [4]float64{*lat, *lon, *toLat, *toLon}, *geojsonPath, *asJSON); err != nil {
		fmt.Fprintln(os.Stderr, "georoute:", err)
		os.Exit(1)
	}
}

func run(dataDir string, degrees [4]float64, geojsonPath string, asJSON bool) error {
	var e7 [4]int32
	for i, value := range degrees {
		limit := 90.0
		if i%2 == 1 {
			limit = 180
		}
		if math.IsNaN(value) || value < -limit || value > limit {
			return fmt.Errorf("give the two points with -lat, -lon, -to-lat and -to-lon: latitudes from -90 to 90, longitudes from -180 to 180")
		}
		e7[i] = int32(math.Round(value * 1e7))
	}

	var stores fullscan.Stores
	var err error
	if stores.Nodes, err = nodestore.Open(dataDir); err != nil {
		return err
	}
	defer stores.Nodes.Close()
	if stores.Ways, err = waystore.Open(dataDir); err != nil {
		return err
	}
	defer stores.Ways.Close()
	if stores.Relations, err = relstore.Open(dataDir); err != nil {
		return err
	}
	defer stores.Relations.Close()
	index, err := nearby.Open(dataDir, stores)
	if err != nil {
		return err
	}
	defer index.Close()

	found, err := route.Router{Stores: stores, Index: index}.Car(e7[0], e7[1], e7[2], e7[3])
	if err != nil {
		return err
	}
	if geojsonPath != "" {
		if err := writeGeoJSON(geojsonPath, found); err != nil {
			return err
		}
	}
	if asJSON {
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		return encoder.Encode(found)
	}

	fmt.Printf("by car: %s, %s, %d turns\n", length(found.Meters), duration(found.Seconds), found.Turns)
	fmt.Printf("  the start is %.0f m from the street, the end %.0f m\n", found.StartMeters, found.EndMeters)
	for _, stretch := range found.Streets {
		name := stretch.Name
		if name == "" {
			name = "(street without a name)"
		}
		fmt.Printf("  %8s  %s\n", length(stretch.Meters), name)
	}
	if geojsonPath != "" {
		fmt.Printf("line of %d points written to %s\n", len(found.Points), geojsonPath)
	}
	fmt.Printf("graph: %d streets and %d points read in %s, searched in %s\n",
		found.StreetsRead, found.Junctions, found.ReadElapsed.Round(time.Millisecond), found.SearchElapsed.Round(time.Millisecond))
	return nil
}

// writeGeoJSON writes the line of the route as a GeoJSON feature.
func writeGeoJSON(path string, found route.Result) error {
	coordinates := make([][2]float64, len(found.Points))
	for i, point := range found.Points {
		coordinates[i] = [2]float64{float64(point.LonE7) / 1e7, float64(point.LatE7) / 1e7} // GeoJSON wants longitude first
	}
	feature := map[string]any{
		"type":       "Feature",
		"properties": map[string]any{"meters": math.Round(found.Meters), "seconds": math.Round(found.Seconds)},
		"geometry":   map[string]any{"type": "LineString", "coordinates": coordinates},
	}
	encoded, err := json.Marshal(feature)
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(encoded, '\n'), 0o644)
}

func length(meters float64) string {
	if meters < 1000 {
		return fmt.Sprintf("%.0f m", meters)
	}
	return fmt.Sprintf("%.1f km", meters/1000)
}

func duration(seconds float64) string {
	if seconds < 90 {
		return fmt.Sprintf("%.0f s", seconds)
	}
	return fmt.Sprintf("%.0f min", seconds/60)
}
