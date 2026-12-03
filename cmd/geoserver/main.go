// Command geoserver serves the site: the home page, which says who made it
// and shows what the server holds; the endpoints under /v1, which answer
// the questions about the map, one each; the pages of the panel, under
// /painel/, which send requests to those endpoints and show what comes
// back, as text and on the map; the page at /observabilidade/, which shows
// what the endpoints answered since the server started; and the page at
// /jogo/, a driving game whose road is made of the streets of the map.
//
//	geoserver -data data/geo                 then open http://localhost:8080
//	geoserver -data data/geo -addr :8080     to answer other machines too
//
// With a certificate and its key (-tls-cert, -tls-key) the site is served
// over HTTPS, by this program and no other, at the address of -https-addr;
// the address of -addr then holds nothing of the site, only the way to the
// other. -site names the one address the site is seen at, and whoever comes
// by another is sent to it.
//
//	geoserver -data data/geo -tls-cert cert.pem -tls-key key.pem     then open https://localhost:8443
//
// A data folder that lacks something is filled by the server itself, as
// geosetup would fill it: the extract is downloaded, the stores and the index
// are built from it, the map of the region is cut. The address answers from
// the start. While that goes on, every page of the site is shown under a
// window that tells the steps, and the questions under /v1 are answered "not
// yet"; when it is over the window goes away and the site is there, with no
// restart. -pbf, -bbox, -map-source, -no-map and -keep-extract are for that
// setup, and mean what they mean to geosetup. The extract that was downloaded
// is removed from the data folder once the stores are built, unless
// -keep-extract says to keep it.
//
// The map library, the style, the fonts and the icons are compiled into the
// program. The map tiles are a file: with map.pmtiles in the data folder (or
// -tiles naming another file) the page needs nothing from the internet;
// without it the tiles come from OpenFreeMap. A file covers a region:
// -tiles-online names tiles on the internet for the rest of the map, which
// the page asks for only where the file has none.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"portfolio/internal/api"
	"portfolio/internal/geo/fullscan"
	"portfolio/internal/geo/nearby"
	"portfolio/internal/geo/route"
	"portfolio/internal/geo/setup"
	"portfolio/internal/limit"
	"portfolio/internal/metrics"
	"portfolio/internal/visits"
)

// The pages. Their texts are edited in these files; what changes by itself
// is filled in by each page from what the server answers.
var (
	//go:embed home.html
	homePage []byte
	//go:embed panel.html
	panelPage []byte
	//go:embed observability.html
	observabilityPage []byte
	//go:embed game.html
	gamePage []byte
)

//go:embed assets
var assets embed.FS

// onlineStyle is the map style used when there is no file of tiles here.
const onlineStyle = "https://tiles.openfreemap.org/styles/liberty"

// panelPages are the addresses the panel is served at. The first shows
// the nine endpoints that came first, with a list to choose from, and no
// page links to it; each of the others is a demonstration, with what it
// needs. What each shows is told in panel.html, in a table with the same
// addresses.
var panelPages = []string{
	"/painel/",
	"/painel/pontos-de-interesse/",
	"/painel/rota/",
	"/painel/faixa/",
	"/painel/na-rota/",
	"/painel/ruas/",
	"/painel/malha/",
	"/painel/construcoes/",
	"/painel/paradas/",
	"/painel/onibus/",
}

// observabilityAddress is where the page that shows what the server did is
// served: the pages it opened and what the endpoints answered. It asks the
// endpoints under /v1/metrics, and draws no map.
const observabilityAddress = "/observabilidade/"

// gameAddress is where the page of the driving game is served: a road
// painted from the streets around a car, which the page asks
// /v1/roads/nearby for as the car goes, with the map in a corner.
const gameAddress = "/jogo/"

// visitsAddress is where the visits to the pages are told, as the text of
// the file they are kept in, to who sends the key the server was started
// with as "Authorization: Bearer <key>". To anybody else, and with no key
// at all, it is an address that does not exist. shortestKey is the least a
// key may have.
const (
	visitsAddress = "/visitas.csv"
	shortestKey   = 16
)

// styleMark is where, in the page, the address of the map style goes.
const styleMark = "%MAP_STYLE%"

// onlineMark is where, in the page, the address of the tiles on the
// internet goes: the ones asked for where the file of tiles has none.
const onlineMark = "%ONLINE_TILES%"

// onlineTiles checks the address given with -tiles-online: none, or the
// address of a tile on the web with {z}, {x} and {y} where its numbers go.
func onlineTiles(address string) (string, error) {
	if address == "" {
		return "", nil
	}
	parsed, err := url.Parse(address)
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" {
		return "", fmt.Errorf("-tiles-online: %q is not an address on the web", address)
	}
	for _, part := range []string{"{z}", "{x}", "{y}"} {
		if strings.Count(address, part) != 1 {
			return "", fmt.Errorf("-tiles-online: the address has to have %s in it, once", part)
		}
	}
	return address, nil
}

// tiles is the file of map tiles the page reads, piece by piece.
type tiles struct {
	file     *os.File
	size     int64
	modified time.Time

	// version names this very file, by its date and size, and is part of
	// the address the tiles are served at. A map that takes the place of
	// another gets another address: a browser that kept pieces of the old
	// one asks for the new one from the start, instead of asking whether
	// its pieces are still good and getting the whole file for an answer.
	version string
}

// address is the path the file of tiles is served at.
func (t *tiles) address() string { return "/tiles/" + t.version + "/map.pmtiles" }

// openTiles opens the file of map tiles. With no path it looks for
// map.pmtiles in the data folder, and finding none is not an error.
func openTiles(path, dataDir string) (*tiles, error) {
	optional := path == ""
	if optional {
		path = filepath.Join(dataDir, "map.pmtiles")
	}
	file, err := os.Open(path)
	if err != nil {
		if optional && errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, err
	}
	version := fmt.Sprintf("%x-%x", info.ModTime().UnixNano(), info.Size())
	return &tiles{file: file, size: info.Size(), modified: info.ModTime(), version: version}, nil
}

func main() {
	dataDir := flag.String("data", "", "directory holding the store files")
	addr := flag.String("addr", "localhost:8080", "address to listen on")
	tilesPath := flag.String("tiles", "", "file of map tiles (.pmtiles) to draw the map from; default: map.pmtiles in the data folder, if there is one")
	tilesOnline := flag.String("tiles-online", "", "address of tiles on the internet, with {z}, {x} and {y}, for the parts of the map the file of tiles does not cover; they have to be tiles of the kind the file has")
	extract := flag.String("pbf", "", "when the data folder lacks the stores: the OpenStreetMap extract to build them from, a file or an address; default: the one geosetup takes")
	bbox := flag.String("bbox", "", "when the data folder lacks the map: its region, as west,south,east,north; default: the one geosetup takes")
	mapSource := flag.String("map-source", "", "when the data folder lacks the map: where the builds of the world map are, or one of them; default: Protomaps")
	noMap := flag.Bool("no-map", false, "when the data folder lacks the map: leave it so, and draw the map from the internet")
	keepExtract := flag.Bool("keep-extract", false, "when the data folder lacks the stores: keep in it the extract they are built from, which is otherwise removed once they are built")
	limitAtOnce := flag.Int("limit-at-once", 40, "how many questions about the map one visitor may ask at once; 0 for no limit of use at all")
	limitPerMinute := flag.Int("limit-per-minute", 240, "how many questions about the map are given back to a visitor every minute, up to -limit-at-once; 0 for no limit of use at all")
	tlsCert := flag.String("tls-cert", "", "to serve the site over HTTPS: the file of the certificate, followed by the ones that sign it, in PEM; it goes with -tls-key")
	tlsKey := flag.String("tls-key", "", "to serve the site over HTTPS: the file of the key of the certificate, in PEM")
	httpsAddr := flag.String("https-addr", "localhost:8443", "with a certificate: the address to listen on for HTTPS; whoever comes to the address of -addr is then sent over to this one")
	site := flag.String("site", "", "with a certificate: the one address the site is seen at, as https://example.com; whoever comes without HTTPS, or by another name, is sent to it")
	noVisits := flag.Bool("no-visits", false, "do not count the visits to the pages; they are otherwise counted in visits.csv, in the data folder, and told at /visitas.csv to who sends the key the environment has in VISITS_KEY")
	flag.Parse()
	if *dataDir == "" {
		flag.Usage()
		os.Exit(2)
	}
	err := run(context.Background(), options{dataDir: *dataDir, addr: *addr, tilesPath: *tilesPath, tilesOnline: *tilesOnline,
		extract: *extract, bbox: *bbox, mapSource: *mapSource, noMap: *noMap, keepExtract: *keepExtract,
		budget:  api.Budget{AtOnce: *limitAtOnce, PerMinute: *limitPerMinute},
		tlsCert: *tlsCert, tlsKey: *tlsKey, httpsAddr: *httpsAddr, site: *site,
		countVisits: !*noVisits, visitsKey: os.Getenv("VISITS_KEY")}, patient, nil)
	if err != nil {
		fmt.Fprintln(os.Stderr, "geoserver:", err)
		os.Exit(1)
	}
}

// options is what the program was asked on its command line.
type options struct {
	dataDir, addr          string
	tilesPath, tilesOnline string

	// For the setup, which there is only when the data folder lacks something.
	extract, bbox, mapSource string
	noMap, keepExtract       bool

	// How much one visitor may ask about the map; no limit when it is zero.
	budget api.Budget

	// For HTTPS: the files of the certificate and of its key, the address to
	// listen on for it, and the one address the site is seen at. With no
	// certificate there is no HTTPS, and the other two are not looked at.
	tlsCert, tlsKey, httpsAddr, site string

	// Whether the visits to the pages are counted, and the key that whoever
	// asks for the counts has to send; with no key they are told nowhere.
	countVisits bool
	visitsKey   string
}

// openData opens the stores and the index of a data folder. The error is
// what the folder lacks.
func openData(dataDir string) (fullscan.Stores, *nearby.Index, error) {
	stores, err := setup.OpenStores(dataDir)
	if err != nil {
		return fullscan.Stores{}, nil, err
	}
	index, err := nearby.Open(dataDir, stores)
	if err != nil {
		setup.CloseStores(stores)
		return fullscan.Stores{}, nil, err
	}
	return stores, index, nil
}

// run serves the site until the server stops, and returns why it stopped;
// the end of the context stops it. A data folder that lacks something is
// filled first, by the installer, with the address already answering.
// Listening, when not nil, is told the addresses once they are taken: a
// test asks for any port and learns which. The second one is the address
// for HTTPS, and nil when the site has no certificate.
func run(ctx context.Context, o options, fills installer, listening func(plain, overTLS net.Addr)) error {
	online, err := onlineTiles(o.tilesOnline)
	if err != nil {
		return err
	}
	https, err := secured(o.tlsCert, o.tlsKey, o.site, time.Now())
	if err != nil {
		return err
	}
	// A page that came over HTTPS is not let fetch what does not.
	if https != nil && strings.HasPrefix(online, "http://") {
		return errors.New("-tiles-online: a site over HTTPS cannot draw tiles from an address without it; the browser refuses them")
	}
	// A key that is easy to guess is a mistake to be told now, not found out later.
	if o.visitsKey != "" && len(o.visitsKey) < shortestKey {
		return fmt.Errorf("the key in VISITS_KEY has %d characters: at least %d, or none at all", len(o.visitsKey), shortestKey)
	}
	// A file of tiles named on the command line is not something a setup
	// makes: it is there, or the program stops before doing anything.
	var mapTiles *tiles
	if o.tilesPath != "" {
		if mapTiles, err = openTiles(o.tilesPath, o.dataDir); err != nil {
			return err
		}
	}
	// The address is taken before the data is looked at: one that cannot be
	// had is said at once, and one that can answers while the folder is filled.
	listener, err := net.Listen("tcp", o.addr)
	if err != nil {
		return err
	}
	var listenerTLS net.Listener
	var addressTLS net.Addr
	if https != nil {
		if listenerTLS, err = net.Listen("tcp", o.httpsAddr); err != nil {
			listener.Close()
			return err
		}
		addressTLS = listenerTLS.Addr()
	}
	if listening != nil {
		listening(listener.Addr(), addressTLS)
	}
	site := &gate{}
	answering := func(what http.Handler) *http.Server {
		return &http.Server{Handler: what, ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 30 * time.Second}
	}
	// Without a certificate one server answers, at the one address. With
	// one there are two: the site over HTTPS, and, at the address without
	// it, only the way to the other. Each has its own server, so that what
	// one of them is set up for is not what the other gets.
	servers := []*http.Server{answering(site)}
	stopped := make(chan error, 2)
	serve := func() { go func() { stopped <- servers[0].Serve(listener) }() }
	at := "http://" + o.addr
	if https != nil {
		port := addressTLS.(*net.TCPAddr).Port
		servers = []*http.Server{answering(https.oneAddress(site)), answering(https.over(port))}
		servers[0].TLSConfig = https.config()
		serve = func() {
			go func() { stopped <- servers[0].ServeTLS(listenerTLS, "", "") }()
			go func() { stopped <- servers[1].Serve(listener) }()
		}
		at = https.address(o.httpsAddr)
		log.Printf("HTTPS with the certificate of %s, good until %s; who comes to %s is sent over to it",
			strings.Join(https.names, ", "), https.until.UTC().Format("2 January 2006"), o.addr)
	}
	shut := func() {
		for _, server := range servers {
			server.Close()
		}
	}
	defer shut()
	go func() {
		<-ctx.Done()
		shut()
	}()

	stores, index, err := openData(o.dataDir)
	serving := false
	if err != nil {
		log.Printf("%s is not ready to be served: %v", o.dataDir, err)
		log.Printf("fetching and building what is missing; %s shows the steps meanwhile", at)
		progress := &setup.Progress{}
		site.set(installing(progress))
		serve()
		serving = true
		if err := fills.fill(ctx, o, progress, stopped); err != nil {
			return err
		}
		if stores, index, err = openData(o.dataDir); err != nil {
			shut()
			return fmt.Errorf("the setup ended well and the folder still lacks something: %w", err)
		}
	}
	defer setup.CloseStores(stores)
	defer index.Close()

	if o.tilesPath == "" {
		if mapTiles, err = openTiles("", o.dataDir); err != nil {
			shut()
			return err
		}
	}
	dataDir := o.dataDir
	switch {
	case mapTiles == nil:
		log.Printf("no map.pmtiles in %s: the map is drawn from OpenFreeMap and needs the internet", dataDir)
		if online != "" {
			log.Print("-tiles-online is left aside: it completes a file of tiles, and there is none")
			online = ""
		}
	case online != "":
		defer mapTiles.file.Close()
		host, _ := url.Parse(online) // the address may carry a key: only where it is goes in the log
		log.Printf("map drawn from %s (%.0f MB); where it has no tile, the page asks %s", mapTiles.file.Name(), float64(mapTiles.size)/1e6, host.Host)
	default:
		defer mapTiles.file.Close()
		log.Printf("map drawn from %s (%.0f MB): the page needs nothing from the internet", mapTiles.file.Name(), float64(mapTiles.size)/1e6)
	}

	// The visits to the pages are counted in the data folder. A file that
	// cannot be read is left as it is, and the site goes up without counting.
	var seen *visits.Counter
	if o.countVisits {
		seen, err = visits.Open(filepath.Join(dataDir, visits.File), time.Now())
	}
	switch {
	case !o.countVisits:
		log.Print("visits to the pages are not counted")
	case err != nil:
		seen = nil
		log.Printf("visits to the pages are not counted: %v", err)
	case o.visitsKey != "":
		defer seen.Close()
		log.Printf("visits to the pages are counted in %s, and told at %s to who sends the key of VISITS_KEY", filepath.Join(dataDir, visits.File), visitsAddress)
	default:
		defer seen.Close()
		log.Printf("visits to the pages are counted in %s; with no key in VISITS_KEY they are told nowhere else", filepath.Join(dataDir, visits.File))
	}

	// From the next request on, the site.
	site.set(handler(dataDir, index, route.Router{Stores: stores, Index: index}, mapTiles, online, o.budget, seen, o.visitsKey))
	if !serving {
		serve()
	}
	if o.budget.AtOnce > 0 && o.budget.PerMinute > 0 {
		log.Printf("limit of use: each visitor may ask the map %d questions at once, and %d more every minute", o.budget.AtOnce, o.budget.PerMinute)
	} else {
		log.Print("no limit of use: a visitor may ask as much as the machine answers")
	}
	log.Printf("map of %q at %s", stores.Nodes.Source(), at)
	return <-stopped
}

// bundledFiles is the folder of the files compiled into the program.
func bundledFiles() fs.FS {
	bundled, err := fs.Sub(assets, "assets")
	if err != nil {
		panic(err) // the folder is compiled in: this cannot happen
	}
	return bundled
}

// assetFiles returns what answers under /assets/: the files compiled into
// the program. Each file goes out with a tag made of its content, and the
// browser is told to ask every time whether its copy is still the one: a new
// version of the program is seen at once, and a file that did not change is
// not sent again.
func assetFiles(bundled fs.FS) http.HandlerFunc {
	tags := map[string]string{}
	err := fs.WalkDir(bundled, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		content, err := fs.ReadFile(bundled, name)
		sum := sha256.Sum256(content)
		tags[name] = `"` + hex.EncodeToString(sum[:8]) + `"`
		return err
	})
	if err != nil {
		panic(err)
	}
	files := http.FileServerFS(bundled)
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		info, err := fs.Stat(bundled, name)
		isGlyphs := strings.HasPrefix(name, "fonts/") && strings.HasSuffix(name, ".pbf")
		switch {
		case err != nil && isGlyphs:
			// Only the ranges of letters used around here are bundled. For
			// any other the map gets an empty answer, which it draws as
			// nothing, instead of an error for every label in another script.
			w.Header().Set("Content-Type", "application/x-protobuf")
			return
		case err != nil || info.IsDir():
			http.NotFound(w, r)
			return
		case isGlyphs:
			w.Header().Set("Content-Type", "application/x-protobuf")
		}
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("ETag", tags[name])
		http.StripPrefix("/assets/", files).ServeHTTP(w, r)
	}
}

// handler returns the routes of the site: the home page, the panel, the
// page of what was answered, the questions they ask, and what the map is
// drawn from. dataDir is the folder the stores and the index were opened
// from. online is the address of the tiles the page asks the internet for
// where the file of tiles has none, or nothing.
//
// Seen counts the visits to the pages, when it is given: one for each page
// that is sent, and nothing for what a page asks for by itself. With a key,
// what was counted is told at visitsAddress to who sends it.
//
// Apart from that, and always, each page counts how many times it was
// opened, in memory, with nothing of who opened it: /v1/metrics/pages tells
// those counts to anybody, and the page of what was answered shows them.
func handler(dataDir string, index *nearby.Index, router route.Router, mapTiles *tiles, online string, budget api.Budget, seen *visits.Counter, key string) http.Handler {
	mux := http.NewServeMux()
	// The pages are told in the order they are named here, which is the
	// order of the site: the home page, the panel, the game, and last the
	// page that shows the counts.
	opened := metrics.NewPages()
	html := func(address string, page []byte) http.HandlerFunc {
		counted := opened.Page(address)
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.Write(page)
			// A page is opened when it is asked for with GET: HEAD asks
			// only whether it is there.
			if r.Method != http.MethodGet {
				return
			}
			now, robot := time.Now(), visits.Robot(r.UserAgent())
			counted.Open(now, robot)
			if seen != nil {
				seen.Page(limit.Visitor(r.RemoteAddr), robot, visits.Mark(r.URL.Query().Get("de")), now)
			}
		}
	}
	if seen != nil && key != "" {
		// No method in the pattern: asked in any other way than it answers,
		// the address is one that does not exist, as with a wrong key.
		mux.HandleFunc(visitsAddress, func(w http.ResponseWriter, r *http.Request) {
			given, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			if r.Method != http.MethodGet && r.Method != http.MethodHead || !bearer || subtle.ConstantTimeCompare([]byte(given), []byte(key)) != 1 {
				http.NotFound(w, r)
				return
			}
			var counted bytes.Buffer
			if err := seen.Export(&counted); err != nil {
				log.Printf("visits: %v", err)
				http.Error(w, "the counts could not be read", http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "text/csv; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.Write(counted.Bytes())
		})
	}
	mux.HandleFunc("GET /{$}", html("/", homePage))

	// The panel is told where the style of the map is: here, when there is a
	// file of tiles to go with it, or at a public server.
	style := onlineStyle
	if mapTiles != nil {
		style = "/style.json"
	}
	// It is told, too, where to ask for the tiles the file does not have,
	// as a text of its script: nothing, without a file or without the address.
	if mapTiles == nil {
		online = ""
	}
	asText, _ := json.Marshal(online)
	// withMap writes both in a page that draws the map.
	withMap := func(page []byte) []byte {
		return []byte(strings.Replace(strings.Replace(string(page), styleMark, style, 1), onlineMark, string(asText), 1))
	}
	// One file is every page of the panel: it shows what its address says.
	// Each address is a page of its own to whoever opens it, and is counted
	// as one.
	panel := withMap(panelPage)
	for _, address := range panelPages {
		mux.HandleFunc("GET "+address+"{$}", html(address, panel))
		mux.Handle("GET "+strings.TrimSuffix(address, "/"), http.RedirectHandler(address, http.StatusMovedPermanently))
	}

	// The driving game, which draws the map in a corner, at its address,
	// with or without the last slash.
	mux.HandleFunc("GET "+gameAddress+"{$}", html(gameAddress, withMap(gamePage)))
	mux.Handle("GET "+strings.TrimSuffix(gameAddress, "/"), http.RedirectHandler(gameAddress, http.StatusMovedPermanently))

	// What the endpoints answered, at an address of its own, with or without
	// the last slash.
	mux.HandleFunc("GET "+observabilityAddress+"{$}", html(observabilityAddress, observabilityPage))
	mux.Handle("GET "+strings.TrimSuffix(observabilityAddress, "/"), http.RedirectHandler(observabilityAddress, http.StatusMovedPermanently))

	// The questions about the map, one endpoint each, in the form the note
	// of package api describes. The pages ask them; so can anything else.
	api.Register(mux, index, router, dataDir, budget, opened)

	// The stylesheet, the typeface, the map library, its fonts and icons,
	// straight out of the program.
	bundled := bundledFiles()
	mux.HandleFunc("GET /assets/{name...}", assetFiles(bundled))

	// The style says where everything else is: with a file of tiles here,
	// at this server only.
	layers, err := fs.ReadFile(bundled, "basemap-layers.json")
	if err != nil {
		panic(err)
	}
	mux.HandleFunc("GET /style.json", func(w http.ResponseWriter, r *http.Request) {
		if mapTiles == nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		// The map library wants complete addresses in a style.
		scheme := "http"
		if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
			scheme = "https"
		}
		base := scheme + "://" + r.Host
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		json.NewEncoder(w).Encode(map[string]any{
			"version": 8,
			"glyphs":  base + "/assets/fonts/{fontstack}/{range}.pbf",
			"sprite":  base + "/assets/sprites/light",
			"sources": map[string]any{"protomaps": map[string]any{
				"type":        "vector",
				"url":         "pmtiles://" + base + mapTiles.address(),
				"attribution": `<a href="https://protomaps.com">Protomaps</a> © <a href="https://openstreetmap.org">OpenStreetMap</a>`,
			}},
			"layers": json.RawMessage(layers),
		})
	})
	// The page asks for the tiles a few thousand bytes at a time, by range,
	// at the address the style gave it. Any other version is a map that is
	// no longer here: a page left open since then has to be loaded again.
	mux.HandleFunc("GET /tiles/{version}/map.pmtiles", func(w http.ResponseWriter, r *http.Request) {
		if mapTiles == nil || r.PathValue("version") != mapTiles.version {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		// The address is of this file and no other, so what a browser keeps
		// of it stays good, and the tag lets it say which file it has.
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		w.Header().Set("ETag", `"`+mapTiles.version+`"`)
		http.ServeContent(w, r, "", mapTiles.modified, io.NewSectionReader(mapTiles.file, 0, mapTiles.size))
	})
	return mux
}
