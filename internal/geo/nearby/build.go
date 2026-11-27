package nearby

import (
	"bufio"
	"cmp"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"portfolio/internal/geo/features"
	"portfolio/internal/geo/fullscan"
	"portfolio/internal/geo/relstore"
	"portfolio/internal/geo/tags"
	"portfolio/internal/geo/waystore"
)

const (
	// FormatVersion is bumped whenever the on-disk layout changes.
	FormatVersion = 4

	metaFileName      = "near.meta.json"
	spotsFileName     = "near.spots"
	placesFileName    = "near.places"
	transitFileName   = "near.transit"
	streetsFileName   = "near.streets"
	buildingsFileName = "near.buildings"

	spotSize     = 24
	placeSize    = 24
	transitSize  = 32
	streetSize   = 8
	buildingSize = 16

	// In the kind byte of a spot, the low two bits hold the features.Money
	// value and this bit says the place is a bus stop.
	moneyMask = 3
	stopFlag  = 4

	objectNode = 0
	objectWay  = 1
)

// spot is one place: a cash machine, a bank, a bus stop.
//
//	bytes 0-3    cell
//	byte  4      kind: features.Money in the low two bits, stopFlag
//	byte  5      object: objectNode or objectWay
//	bytes 6-7    zero
//	bytes 8-11   latitude  (for a way, of the centre of the box around it)
//	bytes 12-15  longitude
//	bytes 16-23  id of the node or way
type spot struct {
	cell         uint32
	kind, object uint8
	latE7, lonE7 int32
	id           int64
}

// place is one place of a category: a pharmacy, a school.
//
//	bytes 0-3    cell
//	byte  4      category: a features.Category, never NoCategory
//	byte  5      object: objectNode or objectWay
//	bytes 6-7    zero
//	bytes 8-11   latitude  (for a way, of the centre of the box around it)
//	bytes 12-15  longitude
//	bytes 16-23  id of the node or way
type place struct {
	cell         uint32
	category     features.Category
	object       uint8
	latE7, lonE7 int32
	id           int64
}

// transitEntry files one member of a bus route under one cell it touches.
//
//	bytes 0-3    cell
//	bytes 4-7    position of the member in the relation, shifted left by one,
//	             with the low bit set when the member is a way
//	bytes 8-15   id of the route relation
//	bytes 16-23  id of the member node or way
//	bytes 24-27  latitude of a member node; zero for a way, whose shape is
//	bytes 28-31  longitude                 read from the way store
type transitEntry struct {
	cell         uint32
	member       uint32
	relation, id int64
	latE7, lonE7 int32
}

// building files one building under the cell its centre is in.
//
//	bytes 0-3    cell
//	bytes 4-7    position of the way in the way store
//	bytes 8-11   latitude of the centre of the box around the building
//	bytes 12-15  longitude
type building struct {
	cell, position uint32
	latE7, lonE7   int32
}

// meta is the content of near.meta.json.
type meta struct {
	FormatVersion int    `json:"format_version"`
	CellE7        int    `json:"cell_e7"`
	SpotCount     uint64 `json:"spot_count"`
	PlaceCount    uint64 `json:"place_count"`
	TransitCount  uint64 `json:"transit_count"`
	StreetCount   uint64 `json:"street_count"`
	BuildingCount uint64 `json:"building_count"`
	RouteCount    uint64 `json:"route_count"`

	// The categories the places were sorted into, by name, in the order of
	// their numbers. The numbers in near.places mean these and no others.
	Categories []string `json:"categories"`

	// The stores the index was built from. An index is only good for them:
	// it refers to their objects by id and repeats some of their positions.
	Stores  stamp  `json:"stores"`
	BuiltAt string `json:"built_at,omitempty"`
}

// stamp identifies a build of the three stores.
type stamp struct {
	Nodes, Ways, Relations                      int
	NodesBuiltAt, WaysBuiltAt, RelationsBuiltAt string
}

func stampOf(stores fullscan.Stores) stamp {
	return stamp{
		Nodes: stores.Nodes.Len(), Ways: stores.Ways.Len(), Relations: stores.Relations.Len(),
		NodesBuiltAt: stores.Nodes.BuiltAt(), WaysBuiltAt: stores.Ways.BuiltAt(), RelationsBuiltAt: stores.Relations.BuiltAt(),
	}
}

// categoryIDs returns the names of the categories this program knows, in the
// order of their numbers.
func categoryIDs() []string {
	var ids []string
	for _, category := range features.Categories() {
		ids = append(ids, category.ID())
	}
	return ids
}

// CategoryCount says how many places of one category an index holds.
type CategoryCount struct {
	Category features.Category
	Places   int
}

// Stats describes a finished build.
type Stats struct {
	Spots          int             // cash machines, banks and bus stops
	Places         int             // places of the categories
	ByCategory     []CategoryCount // the same, one entry per category, in the order of features.Categories
	Routes         int             // bus route relations
	TransitEntries int             // (route member, cell) pairs
	StreetEntries  int             // (street, cell) pairs
	Buildings      int             // outlines of buildings
	Elapsed        time.Duration
}

// Build reads the stores and writes the index for them in dir, replacing any
// index already there. It needs one pass over the tagged nodes, one over the
// ways and one over the relations; the index itself is small enough to be
// sorted in memory.
func Build(stores fullscan.Stores, dir string) (Stats, error) {
	started := time.Now()
	// Without its meta file an index cannot be opened: a build that fails
	// half-way leaves nothing that looks finished.
	if err := os.Remove(filepath.Join(dir, metaFileName)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return Stats{}, fmt.Errorf("nearby: %w", err)
	}

	var spots []spot
	var places []place
	// indexed says whether an object is one of the things the index holds
	// as a point; most tagged objects are not.
	indexed := func(list []tags.Tag) bool {
		return features.MoneyKind(list) != features.NotMoney || features.IsBusStop(list) || features.CategoryOf(list) != features.NoCategory
	}
	add := func(object uint8, id int64, latE7, lonE7 int32, list []tags.Tag) {
		kind := uint8(features.MoneyKind(list))
		if features.IsBusStop(list) {
			kind |= stopFlag
		}
		if kind != 0 {
			spots = append(spots, spot{cell: cellOf(latE7, lonE7), kind: kind, object: object, latE7: latE7, lonE7: lonE7, id: id})
		}
		if category := features.CategoryOf(list); category != features.NoCategory {
			places = append(places, place{cell: cellOf(latE7, lonE7), category: category, object: object, latE7: latE7, lonE7: lonE7, id: id})
		}
	}
	err := stores.Nodes.EachTagged(func(id int64, nodeTags []tags.Tag) bool {
		if !indexed(nodeTags) {
			return true // skip the lookup of its position
		}
		if node, found := stores.Nodes.Find(id); found {
			add(objectNode, id, node.LatE7, node.LonE7, nodeTags)
		}
		return true
	})
	if err != nil {
		return Stats{}, err
	}
	// Streets are filed by their position in the way store, which fits in
	// four bytes and is what the store reads fastest.
	var streets []uint64 // cell in the high half, position in the low half
	var streetCells []uint32
	// Buildings are filed once each, where the centre of the box around
	// them is: that is the point a building is found by, as a place is.
	var buildings []building
	err = stores.Ways.Each(func(position int, way waystore.Way, wayTags []tags.Tag) bool {
		if len(way.Points) > 0 && indexed(wayTags) {
			latE7, lonE7 := fullscan.BoxCenter(way.Points)
			add(objectWay, way.ID, latE7, lonE7, wayTags)
		}
		if len(way.Points) > 2 && features.IsBuilding(wayTags) {
			latE7, lonE7 := fullscan.BoxCenter(way.Points)
			buildings = append(buildings, building{cell: cellOf(latE7, lonE7), position: uint32(position), latE7: latE7, lonE7: lonE7})
		}
		if len(way.Points) > 1 && features.IsStreet(wayTags) {
			streetCells = wayCells(way, streetCells[:0])
			for _, cell := range streetCells {
				streets = append(streets, uint64(cell)<<32|uint64(uint32(position)))
			}
		}
		return true
	})
	if err != nil {
		return Stats{}, err
	}

	var entries []transitEntry
	var cells []uint32
	var points []waystore.Point
	routes := 0
	var memberErr error
	err = stores.Relations.Each(func(_ int, relation relstore.Relation, relationTags []tags.Tag) bool {
		if !features.IsBusRoute(relationTags) {
			return true
		}
		routes++
		for position, member := range relation.Members {
			switch member.Type {
			case relstore.MemberNode:
				node, found := stores.Nodes.Find(member.ID)
				if !found {
					continue // outside the file
				}
				entries = append(entries, transitEntry{
					cell: cellOf(node.LatE7, node.LonE7), member: uint32(position) << 1,
					relation: relation.ID, id: member.ID, latE7: node.LatE7, lonE7: node.LonE7,
				})
			case relstore.MemberWay:
				way, found, err := stores.Ways.Find(member.ID, points[:0])
				if err != nil {
					memberErr = err
					return false
				}
				points = way.Points
				if !found || len(way.Points) == 0 {
					continue
				}
				cells = wayCells(way, cells[:0])
				for _, cell := range cells {
					entries = append(entries, transitEntry{cell: cell, member: uint32(position)<<1 | 1, relation: relation.ID, id: member.ID})
				}
			}
		}
		return true
	})
	if err == nil {
		err = memberErr
	}
	if err != nil {
		return Stats{}, err
	}

	// Sorted by cell for the binary search; the other keys only make the
	// files the same on every build.
	slices.SortFunc(spots, func(a, b spot) int {
		if a.cell != b.cell {
			return cmp.Compare(a.cell, b.cell)
		}
		if a.object != b.object {
			return cmp.Compare(a.object, b.object)
		}
		return cmp.Compare(a.id, b.id)
	})
	slices.SortFunc(places, func(a, b place) int {
		if a.cell != b.cell {
			return cmp.Compare(a.cell, b.cell)
		}
		if a.object != b.object {
			return cmp.Compare(a.object, b.object)
		}
		return cmp.Compare(a.id, b.id)
	})
	slices.SortFunc(entries, func(a, b transitEntry) int {
		if a.cell != b.cell {
			return cmp.Compare(a.cell, b.cell)
		}
		if a.relation != b.relation {
			return cmp.Compare(a.relation, b.relation)
		}
		return cmp.Compare(a.member, b.member)
	})

	err = writeRecords(filepath.Join(dir, spotsFileName), len(spots), spotSize, func(i int, record []byte) {
		binary.LittleEndian.PutUint32(record[0:], spots[i].cell)
		record[4], record[5] = spots[i].kind, spots[i].object
		binary.LittleEndian.PutUint32(record[8:], uint32(spots[i].latE7))
		binary.LittleEndian.PutUint32(record[12:], uint32(spots[i].lonE7))
		binary.LittleEndian.PutUint64(record[16:], uint64(spots[i].id))
	})
	if err != nil {
		return Stats{}, err
	}
	err = writeRecords(filepath.Join(dir, placesFileName), len(places), placeSize, func(i int, record []byte) {
		binary.LittleEndian.PutUint32(record[0:], places[i].cell)
		record[4], record[5] = uint8(places[i].category), places[i].object
		binary.LittleEndian.PutUint32(record[8:], uint32(places[i].latE7))
		binary.LittleEndian.PutUint32(record[12:], uint32(places[i].lonE7))
		binary.LittleEndian.PutUint64(record[16:], uint64(places[i].id))
	})
	if err != nil {
		return Stats{}, err
	}
	err = writeRecords(filepath.Join(dir, transitFileName), len(entries), transitSize, func(i int, record []byte) {
		binary.LittleEndian.PutUint32(record[0:], entries[i].cell)
		binary.LittleEndian.PutUint32(record[4:], entries[i].member)
		binary.LittleEndian.PutUint64(record[8:], uint64(entries[i].relation))
		binary.LittleEndian.PutUint64(record[16:], uint64(entries[i].id))
		binary.LittleEndian.PutUint32(record[24:], uint32(entries[i].latE7))
		binary.LittleEndian.PutUint32(record[28:], uint32(entries[i].lonE7))
	})
	if err != nil {
		return Stats{}, err
	}
	slices.Sort(streets)
	err = writeRecords(filepath.Join(dir, streetsFileName), len(streets), streetSize, func(i int, record []byte) {
		binary.LittleEndian.PutUint32(record[0:], uint32(streets[i]>>32))
		binary.LittleEndian.PutUint32(record[4:], uint32(streets[i]))
	})
	if err != nil {
		return Stats{}, err
	}

	// By cell, and within a cell in the order of the way store, which is
	// the order of the ids.
	slices.SortFunc(buildings, func(a, b building) int {
		return cmp.Or(cmp.Compare(a.cell, b.cell), cmp.Compare(a.position, b.position))
	})
	err = writeRecords(filepath.Join(dir, buildingsFileName), len(buildings), buildingSize, func(i int, record []byte) {
		binary.LittleEndian.PutUint32(record[0:], buildings[i].cell)
		binary.LittleEndian.PutUint32(record[4:], buildings[i].position)
		binary.LittleEndian.PutUint32(record[8:], uint32(buildings[i].latE7))
		binary.LittleEndian.PutUint32(record[12:], uint32(buildings[i].lonE7))
	})
	if err != nil {
		return Stats{}, err
	}

	info := meta{
		FormatVersion: FormatVersion, CellE7: cellE7,
		SpotCount: uint64(len(spots)), PlaceCount: uint64(len(places)), TransitCount: uint64(len(entries)), StreetCount: uint64(len(streets)), RouteCount: uint64(routes),
		BuildingCount: uint64(len(buildings)),
		Categories:    categoryIDs(), Stores: stampOf(stores), BuiltAt: time.Now().UTC().Format(time.RFC3339),
	}
	encoded, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return Stats{}, fmt.Errorf("nearby: %w", err)
	}
	finalPath := filepath.Join(dir, metaFileName)
	if err := os.WriteFile(finalPath+".tmp", append(encoded, '\n'), 0o644); err != nil {
		return Stats{}, fmt.Errorf("nearby: %w", err)
	}
	if err := os.Rename(finalPath+".tmp", finalPath); err != nil {
		return Stats{}, fmt.Errorf("nearby: %w", err)
	}
	stats := Stats{Spots: len(spots), Places: len(places), Routes: routes, TransitEntries: len(entries), StreetEntries: len(streets), Buildings: len(buildings)}
	perCategory := map[features.Category]int{}
	for _, found := range places {
		perCategory[found.category]++
	}
	for _, category := range features.Categories() {
		stats.ByCategory = append(stats.ByCategory, CategoryCount{Category: category, Places: perCategory[category]})
	}
	stats.Elapsed = time.Since(started)
	return stats, nil
}

// wayCells appends to cells every cell the way passes through, each once.
func wayCells(way waystore.Way, cells []uint32) []uint32 {
	points := way.Points
	add := func(cell uint32) { cells = append(cells, cell) }
	if len(points) == 1 {
		add(cellOf(points[0].LatE7, points[0].LonE7))
	}
	for i := 1; i < len(points); i++ {
		segmentCells(points[i-1], points[i], add)
	}
	if way.Closed && len(points) > 1 {
		segmentCells(points[len(points)-1], points[0], add)
	}
	slices.Sort(cells)
	return slices.Compact(cells)
}

// writeRecords writes count fixed-size records, filled in by fill, to a file.
func writeRecords(path string, count, size int, fill func(index int, record []byte)) error {
	file, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("nearby: %w", err)
	}
	writer := bufio.NewWriterSize(file, 1<<20)
	record := make([]byte, size)
	for i := 0; i < count; i++ {
		clear(record)
		fill(i, record)
		if _, err := writer.Write(record); err != nil {
			file.Close()
			return fmt.Errorf("nearby: %w", err)
		}
	}
	if err := writer.Flush(); err != nil {
		file.Close()
		return fmt.Errorf("nearby: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("nearby: %w", err)
	}
	return nil
}
