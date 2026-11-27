package nearby

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"

	"portfolio/internal/geo/distance"
	"portfolio/internal/geo/features"
	"portfolio/internal/geo/fullscan"
	"portfolio/internal/geo/mmapfile"
	"portfolio/internal/geo/waystore"
)

// ErrCorrupt is wrapped by every error caused by inconsistent index files.
var ErrCorrupt = errors.New("nearby: corrupt index")

// ErrStale is wrapped by the error Open returns when the index was built
// from other stores than the ones it is opened with.
var ErrStale = errors.New("nearby: the index does not belong to these stores")

// Index is a read-only index over the stores it was built from. It is safe
// for concurrent use by any number of goroutines. Close must not be called
// while queries are running, and the stores must stay open for as long as
// the index is used.
type Index struct {
	stores    fullscan.Stores
	info      meta
	files     []*mmapfile.File
	spots     []byte
	places    []byte
	transit   []byte
	streets   []byte
	buildings []byte
}

// Open maps the index found in dir and ties it to the stores, which must be
// the ones it was built from.
func Open(dir string, stores fullscan.Stores) (*Index, error) {
	encoded, err := os.ReadFile(filepath.Join(dir, metaFileName))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("nearby: %s not found in %s: the index was never built or its build did not finish (geobuild -index-only builds it)", metaFileName, dir)
		}
		return nil, fmt.Errorf("nearby: %w", err)
	}
	var info meta
	if err := json.Unmarshal(encoded, &info); err != nil {
		return nil, fmt.Errorf("%w: %s: %v", ErrCorrupt, metaFileName, err)
	}
	switch {
	case info.FormatVersion != FormatVersion:
		return nil, fmt.Errorf("nearby: the index has format version %d and this program reads version %d (geobuild -index-only builds a new one)", info.FormatVersion, FormatVersion)
	case info.CellE7 != cellE7:
		return nil, fmt.Errorf("nearby: cell size %d is not supported (this build uses %d)", info.CellE7, cellE7)
	case !slices.Equal(info.Categories, categoryIDs()):
		return nil, fmt.Errorf("nearby: the index sorts places into other categories than this program does (geobuild -index-only builds a new one)")
	case info.Stores != stampOf(stores):
		return nil, fmt.Errorf("%w: they were rebuilt after it (geobuild -index-only builds a new one)", ErrStale)
	}

	index := &Index{stores: stores, info: info}
	open := func(name string, size uint64) ([]byte, error) {
		file, err := mmapfile.Open(filepath.Join(dir, name))
		if err != nil {
			return nil, fmt.Errorf("nearby: %w", err)
		}
		index.files = append(index.files, file)
		if uint64(len(file.Data())) != size {
			return nil, fmt.Errorf("%w: %s has %d bytes, expected %d", ErrCorrupt, name, len(file.Data()), size)
		}
		return file.Data(), nil
	}
	if index.spots, err = open(spotsFileName, info.SpotCount*spotSize); err == nil {
		index.places, err = open(placesFileName, info.PlaceCount*placeSize)
	}
	if err == nil {
		index.transit, err = open(transitFileName, info.TransitCount*transitSize)
	}
	if err == nil {
		index.streets, err = open(streetsFileName, info.StreetCount*streetSize)
	}
	if err == nil {
		index.buildings, err = open(buildingsFileName, info.BuildingCount*buildingSize)
	}
	if err != nil {
		index.Close()
		return nil, err
	}
	return index, nil
}

// Close unmaps the files. The stores are left open.
func (x *Index) Close() error {
	var firstErr error
	for _, file := range x.files {
		if err := file.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	x.files, x.spots, x.places, x.transit, x.streets, x.buildings = nil, nil, nil, nil, nil, nil
	return firstErr
}

// Spots returns the number of cash machines, banks and bus stops indexed.
func (x *Index) Spots() int { return len(x.spots) / spotSize }

// Routes returns the number of bus routes indexed.
func (x *Index) Routes() int { return int(x.info.RouteCount) }

// TransitEntries returns the number of (route member, cell) pairs indexed.
func (x *Index) TransitEntries() int { return len(x.transit) / transitSize }

// Streets returns the positions in the way store of the ways with a highway
// tag that pass under the bounding box of the circle, in ascending order and
// each once. Some of them are outside the circle itself: the grid chooses
// candidates and the caller measures.
func (x *Index) Streets(circle *distance.Circle) []uint32 {
	var positions []uint32
	cellRanges(circle, func(first, last uint32) { positions = x.streetsOf(first, last, positions) })
	slices.Sort(positions)
	return slices.Compact(positions)
}

// StreetsInBox returns the positions in the way store of the ways with a
// highway tag that pass under the cells a box touches, in ascending order
// and each once. The box goes from its west side eastwards to its east side:
// one whose west is east of its east crosses the antimeridian. Every way
// that passes through the box is among them, and so are some that only pass
// near it: the grid chooses candidates and the caller decides.
func (x *Index) StreetsInBox(southE7, westE7, northE7, eastE7 int32) []uint32 {
	west, east := int64(westE7), int64(eastE7)
	if east < west {
		east += 2 * lonOffset
	}
	var positions []uint32
	boxRanges(southE7, northE7, west, east, false, func(first, last uint32) { positions = x.streetsOf(first, last, positions) })
	slices.Sort(positions)
	return slices.Compact(positions)
}

// streetsOf appends the positions of the ways filed under a run of cells.
func (x *Index) streetsOf(first, last uint32, positions []uint32) []uint32 {
	for i := firstRecord(x.streets, streetSize, first); i < len(x.streets)/streetSize; i++ {
		record := x.streets[i*streetSize : (i+1)*streetSize]
		if binary.LittleEndian.Uint32(record) > last {
			break
		}
		positions = append(positions, binary.LittleEndian.Uint32(record[4:]))
	}
	return positions
}

// Around answers a query. The answer is the one fullscan.Run gives for the
// same query, except for NodesInRange and WaysInRange, which only a scan can
// count.
func (x *Index) Around(query fullscan.Query) (fullscan.Place, error) {
	place := fullscan.Place{Query: query}
	money := distance.NewCircle(query.LatE7, query.LonE7, query.MoneyRadius)
	transit := distance.NewCircle(query.LatE7, query.LonE7, query.TransitRadius)

	var err error
	if place.Money, err = x.spotsWithin(&money, false); err != nil {
		return place, err
	}
	if place.Stops, err = x.spotsWithin(&transit, true); err != nil {
		return place, err
	}
	if place.Routes, err = x.routesWithin(&transit); err != nil {
		return place, err
	}
	fullscan.Sort(&place)
	return place, nil
}

// Stops returns the bus stops within radius metres of a point, nearest
// first: the stops Around gives for the same point and radius.
func (x *Index) Stops(latE7, lonE7 int32, radius float64) ([]fullscan.Spot, error) {
	circle := distance.NewCircle(latE7, lonE7, radius)
	var place fullscan.Place
	var err error
	if place.Stops, err = x.spotsWithin(&circle, true); err != nil {
		return nil, err
	}
	fullscan.Sort(&place)
	return place.Stops, nil
}

// Lines returns the bus routes that pass within radius metres of a point,
// ordered by ref and id: the routes Around gives for the same point and
// radius.
func (x *Index) Lines(latE7, lonE7 int32, radius float64) ([]fullscan.Route, error) {
	circle := distance.NewCircle(latE7, lonE7, radius)
	var place fullscan.Place
	var err error
	if place.Routes, err = x.routesWithin(&circle); err != nil {
		return nil, err
	}
	fullscan.Sort(&place)
	return place.Routes, nil
}

// firstRecord returns the index of the first record of a file whose cell is
// not below the given one.
func firstRecord(data []byte, size int, cell uint32) int {
	return sort.Search(len(data)/size, func(i int) bool {
		return binary.LittleEndian.Uint32(data[i*size:]) >= cell
	})
}

// spotsWithin returns the bus stops, or else the cash places, inside the
// circle, with their tags read from the stores.
func (x *Index) spotsWithin(circle *distance.Circle, stops bool) ([]fullscan.Spot, error) {
	var found []fullscan.Spot
	var failure error
	cellRanges(circle, func(first, last uint32) {
		for i := firstRecord(x.spots, spotSize, first); i < len(x.spots)/spotSize && failure == nil; i++ {
			record := x.spots[i*spotSize : (i+1)*spotSize]
			if binary.LittleEndian.Uint32(record) > last {
				break
			}
			kind := record[4]
			if (stops && kind&stopFlag == 0) || (!stops && kind&moneyMask == 0) {
				continue
			}
			latE7 := int32(binary.LittleEndian.Uint32(record[8:]))
			lonE7 := int32(binary.LittleEndian.Uint32(record[12:]))
			if !circle.Contains(latE7, lonE7) {
				continue
			}
			id := int64(binary.LittleEndian.Uint64(record[16:]))
			item := fullscan.Spot{Object: "node", ID: id, LatE7: latE7, LonE7: lonE7, Meters: circle.Distance(latE7, lonE7)}
			if record[5] == objectWay {
				item.Object = "way"
				item.Tags, failure = x.stores.Ways.Tags(id)
			} else {
				item.Tags, failure = x.stores.Nodes.Tags(id)
			}
			item.Label = features.Label(item.Tags)
			if !stops {
				item.Money = features.Money(kind & moneyMask)
			}
			found = append(found, item)
		}
	})
	return found, failure
}

// routesWithin returns the bus routes with a member way passing through the
// circle or a member node inside it.
func (x *Index) routesWithin(circle *distance.Circle) ([]fullscan.Route, error) {
	type memberKey struct {
		relation int64
		member   uint32
	}
	counted := map[memberKey]bool{} // members already added to a route's count
	wayNear := map[int64]bool{}     // ways already measured: a way is filed under several cells and routes
	var order []int64               // routes in the order they were first found
	near := map[int64]*fullscan.Route{}
	var points []waystore.Point
	var failure error

	cellRanges(circle, func(first, last uint32) {
		for i := firstRecord(x.transit, transitSize, first); i < len(x.transit)/transitSize && failure == nil; i++ {
			record := x.transit[i*transitSize : (i+1)*transitSize]
			if binary.LittleEndian.Uint32(record) > last {
				break
			}
			key := memberKey{relation: int64(binary.LittleEndian.Uint64(record[8:])), member: binary.LittleEndian.Uint32(record[4:])}
			if counted[key] {
				continue
			}
			id := int64(binary.LittleEndian.Uint64(record[16:]))
			isWay := key.member&1 == 1
			inside := false
			if isWay {
				known := false
				if inside, known = wayNear[id]; !known {
					way, found, err := x.stores.Ways.Find(id, points[:0])
					if err != nil {
						failure = err
						return
					}
					points = way.Points
					inside = found && fullscan.Touches(circle, way)
					wayNear[id] = inside
				}
			} else {
				inside = circle.Contains(int32(binary.LittleEndian.Uint32(record[24:])), int32(binary.LittleEndian.Uint32(record[28:])))
			}
			if !inside {
				continue
			}
			counted[key] = true
			route := near[key.relation]
			if route == nil {
				fresh := fullscan.NewRoute(key.relation)
				route = &fresh
				near[key.relation] = route
				order = append(order, key.relation)
			}
			if isWay {
				route.AddWay(int(key.member >> 1))
			} else {
				route.AddNode(int(key.member >> 1))
			}
		}
	})
	if failure != nil {
		return nil, failure
	}

	var routes []fullscan.Route
	for _, id := range order {
		relationTags, err := x.stores.Relations.Tags(id)
		if err != nil {
			return nil, err
		}
		route := *near[id]
		route.Ref, route.Name = features.Get(relationTags, "ref"), features.Get(relationTags, "name")
		route.From, route.To = features.Get(relationTags, "from"), features.Get(relationTags, "to")
		route.Network, route.Operator = features.Get(relationTags, "network"), features.Get(relationTags, "operator")
		routes = append(routes, route)
	}
	return routes, nil
}

// Verify reads the whole index and checks what the queries rely on: records
// sorted by cell, cells inside the grid, known kinds. Like the Verify of the
// stores it is a structural check, not a checksum.
func (x *Index) Verify() error {
	check := func(name string, data []byte, size int, valid func(record []byte) bool) error {
		previous := uint32(0)
		for i := 0; i < len(data)/size; i++ {
			record := data[i*size : (i+1)*size]
			cell := binary.LittleEndian.Uint32(record)
			if cell < previous || cell >= gridRows*gridCols || !valid(record) {
				return fmt.Errorf("%w: bad record %d in %s", ErrCorrupt, i, name)
			}
			previous = cell
		}
		return nil
	}
	err := check(spotsFileName, x.spots, spotSize, func(record []byte) bool {
		return record[4] != 0 && record[4]&^(moneyMask|stopFlag) == 0 && record[5] <= objectWay
	})
	if err != nil {
		return err
	}
	err = check(placesFileName, x.places, placeSize, func(record []byte) bool {
		return features.Category(record[4]).ID() != "" && record[5] <= objectWay
	})
	if err != nil {
		return err
	}
	if err := check(transitFileName, x.transit, transitSize, func([]byte) bool { return true }); err != nil {
		return err
	}
	ways := uint32(x.stores.Ways.Len())
	err = check(streetsFileName, x.streets, streetSize, func(record []byte) bool {
		return binary.LittleEndian.Uint32(record[4:]) < ways
	})
	if err != nil {
		return err
	}
	return check(buildingsFileName, x.buildings, buildingSize, func(record []byte) bool {
		latE7, lonE7 := int32(binary.LittleEndian.Uint32(record[8:])), int32(binary.LittleEndian.Uint32(record[12:]))
		return binary.LittleEndian.Uint32(record[4:]) < ways && binary.LittleEndian.Uint32(record) == cellOf(latE7, lonE7)
	})
}
