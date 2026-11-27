package setup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	// DefaultTiles is where Protomaps publishes one build of the map of the
	// whole world a day, named after the day: 20261111.pmtiles.
	DefaultTiles = "https://build.protomaps.com"

	// DefaultBox is the region of the map when none is given: Porto Alegre
	// and the cities around it, from Guaíba to Gravataí and from the south
	// of the city to Canoas. West, south, east, north.
	DefaultBox = "-51.35,-30.27,-50.95,-29.85"

	// MapName is the file geoserver looks for in the data folder, and
	// mapPartName the same map while it is still being written.
	MapName     = "map.pmtiles"
	mapPartName = "map.part.pmtiles"

	// daysBack is how many days are tried, starting today. Protomaps keeps
	// every build of the last week.
	daysBack = 8

	// toolModule is go-pmtiles, the program of the Protomaps project that
	// cuts a region out of a build, reading only the parts it needs.
	toolModule = "github.com/protomaps/go-pmtiles"
)

// Map says which map to fetch. Only Dir has no default.
type Map struct {
	Dir    string       // the data folder: the map is left there as map.pmtiles
	Box    string       // the region, in degrees: west,south,east,north; "" is DefaultBox
	Build  string       // day of the build to use, as YYYYMMDD; "" is the newest of the last days
	Source string       // address the builds are published at; "" is DefaultTiles
	Tool   string       // the go-pmtiles program; "" looks for it and, not finding it, installs it
	Out    io.Writer    // receives what is being done
	Client *http.Client // nil is a client with a timeout of its own

	// The outside world, replaced by tests.
	find    func() (string, error)
	install func(ctx context.Context, out io.Writer) error
	run     func(ctx context.Context, tool string, out io.Writer, arguments ...string) error
	now     func() time.Time
}

// errNoTool is go-pmtiles not being anywhere it is looked for.
var errNoTool = errors.New("go-pmtiles not found")

// FetchMap cuts the region out of a build of the Protomaps basemap and leaves
// it as map.pmtiles in the data folder, returning the path of the file.
func FetchMap(ctx context.Context, m Map) (string, error) {
	if m.Box == "" {
		m.Box = DefaultBox
	}
	if m.Source == "" {
		m.Source = DefaultTiles
	}
	if m.Out == nil {
		m.Out = io.Discard
	}
	if m.Client == nil {
		m.Client = &http.Client{Timeout: 30 * time.Second}
	}
	if m.find == nil {
		m.find = findTool
	}
	if m.install == nil {
		m.install = installTool
	}
	if m.run == nil {
		m.run = runTool
	}
	if m.now == nil {
		m.now = time.Now
	}

	box, err := ParseBox(m.Box)
	if err != nil {
		return "", err
	}
	if info, err := os.Stat(m.Dir); err != nil {
		return "", err
	} else if !info.IsDir() {
		return "", fmt.Errorf("%s is not a directory", m.Dir)
	}

	tool := m.Tool
	if tool == "" {
		tool, err = m.find()
		if errors.Is(err, errNoTool) {
			if err = m.install(ctx, m.Out); err != nil {
				return "", err
			}
			if tool, err = m.find(); errors.Is(err, errNoTool) {
				err = fmt.Errorf("go-pmtiles was installed and is still not found: name the program with -tool")
			}
		}
		if err != nil {
			return "", err
		}
	}

	source := strings.TrimRight(m.Source, "/")
	build := m.Build
	if build == "" {
		if build, err = newestBuild(ctx, m.Client, source, m.now()); err != nil {
			return "", err
		}
	}
	fmt.Fprintf(m.Out, "build %s, region %s\n", build, box)

	extract := func(arguments ...string) error { return m.run(ctx, tool, m.Out, arguments...) }
	path, size, err := cut(extract, source+"/"+build+".pmtiles", box, m.Dir)
	if err != nil {
		return "", err
	}
	fmt.Fprintf(m.Out, "%s: %.1f MB, from the build of %s\n", path, float64(size)/1e6, build)
	return path, nil
}

// ParseBox checks a region given as west,south,east,north in degrees and
// returns it without spaces, the way go-pmtiles takes it.
func ParseBox(text string) (string, error) {
	problem := fmt.Errorf("region %q: give west,south,east,north in degrees, as in %s", text, DefaultBox)
	parts := strings.Split(text, ",")
	if len(parts) != 4 {
		return "", problem
	}
	var degrees [4]float64
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
		value, err := strconv.ParseFloat(parts[i], 64)
		limit := 180.0 // west and east
		if i%2 == 1 {
			limit = 90 // south and north
		}
		// The comparison is written so that it also refuses NaN.
		if err != nil || !(value >= -limit && value <= limit) {
			return "", problem
		}
		degrees[i] = value
	}
	if degrees[0] >= degrees[2] || degrees[1] >= degrees[3] {
		return "", problem
	}
	return strings.Join(parts, ","), nil
}

// newestBuild asks the source which is the most recent day that has a build,
// trying today first and then one day back at a time. Days are those of UTC,
// the clock the builds are named by.
func newestBuild(ctx context.Context, client *http.Client, source string, today time.Time) (string, error) {
	for back := 0; back < daysBack; back++ {
		day := today.UTC().AddDate(0, 0, -back).Format("20060102")
		request, err := http.NewRequestWithContext(ctx, http.MethodHead, source+"/"+day+".pmtiles", nil)
		if err != nil {
			return "", err
		}
		response, err := client.Do(request)
		if err != nil {
			return "", err
		}
		response.Body.Close()
		if response.StatusCode == http.StatusOK {
			return day, nil
		}
	}
	return "", fmt.Errorf("no build of the last %d days at %s: name one with -build, from the list at https://maps.protomaps.com/builds", daysBack, source)
}

// cut has the tool write the region of the build at the given address, and
// leaves it as map.pmtiles in the data folder, returning the path and size of
// the file.
//
// The map is written under another name and renamed when complete: a
// download that fails leaves the previous map as it was, and a geoserver
// that is running keeps reading the file it opened.
func cut(extract func(arguments ...string) error, address, box, dir string) (string, int64, error) {
	part := filepath.Join(dir, mapPartName)
	path := filepath.Join(dir, MapName)
	if err := extract("extract", address, part, "--bbox="+box); err != nil {
		os.Remove(part)
		return "", 0, fmt.Errorf("go-pmtiles extract: %w", err)
	}
	info, err := os.Stat(part)
	if err != nil {
		return "", 0, fmt.Errorf("go-pmtiles extract wrote no file: %w", err)
	}
	if err := os.Rename(part, path); err != nil {
		os.Remove(part)
		return "", 0, err
	}
	return path, info.Size(), nil
}

// runTool runs go-pmtiles, with what it prints going to out.
func runTool(ctx context.Context, tool string, out io.Writer, arguments ...string) error {
	command := exec.CommandContext(ctx, tool, arguments...)
	command.Stdout = out
	command.Stderr = out
	return command.Run()
}

// findTool looks for go-pmtiles: in the PATH, under the name "go install"
// gives it or the one of the released binary, and then in the folders where
// "go install" leaves programs, which are often not in the PATH.
func findTool() (string, error) {
	for _, name := range []string{"go-pmtiles", "pmtiles"} {
		if path, err := exec.LookPath(name); err == nil {
			return path, nil
		}
	}
	name := "go-pmtiles"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	for _, folder := range goBinFolders() {
		path := filepath.Join(folder, name)
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return path, nil
		}
	}
	return "", errNoTool
}

// goBinFolders lists where "go install" may have left a program. Go itself
// is asked when it is here, because the answer can come from its own
// settings; the environment and the usual place are tried in any case.
func goBinFolders() []string {
	var bin, roots []string
	if goTool, err := exec.LookPath("go"); err == nil {
		if answer, err := exec.Command(goTool, "env", "GOBIN", "GOPATH").Output(); err == nil {
			// One line for each name asked, empty when it is not set.
			if lines := strings.Split(strings.ReplaceAll(string(answer), "\r", ""), "\n"); len(lines) >= 2 {
				bin = append(bin, lines[0])
				roots = append(roots, filepath.SplitList(lines[1])...)
			}
		}
	}
	bin = append(bin, os.Getenv("GOBIN"))
	roots = append(roots, filepath.SplitList(os.Getenv("GOPATH"))...)
	if home, err := os.UserHomeDir(); err == nil {
		roots = append(roots, filepath.Join(home, "go"))
	}
	var folders []string
	for _, folder := range bin {
		if folder != "" {
			folders = append(folders, folder)
		}
	}
	for _, root := range roots {
		if root != "" {
			folders = append(folders, filepath.Join(root, "bin"))
		}
	}
	return folders
}

// installTool has Go fetch and build go-pmtiles, as "go install" typed by
// hand would.
func installTool(ctx context.Context, out io.Writer) error {
	goTool, err := exec.LookPath("go")
	if err != nil {
		return fmt.Errorf("go-pmtiles, which cuts the map out of the build, is not installed, and neither is Go to install it: " +
			"put the program from https://github.com/protomaps/go-pmtiles/releases in the PATH")
	}
	fmt.Fprintf(out, "go-pmtiles, which cuts the map out of the build, is not installed: running \"go install %s@latest\" (once; a minute or two)\n", toolModule)
	command := exec.CommandContext(ctx, goTool, "install", toolModule+"@latest")
	command.Stdout = out
	command.Stderr = out
	if err := command.Run(); err != nil {
		return fmt.Errorf("go install %s@latest: %w", toolModule, err)
	}
	return nil
}
