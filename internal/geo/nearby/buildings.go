package nearby

import (
	"cmp"
	"encoding/binary"
	"slices"

	"portfolio/internal/geo/distance"
	"portfolio/internal/geo/features"
	"portfolio/internal/geo/waystore"
)

// Building is the outline of a building, as the map has it.
type Building struct {
	ID     int64
	Name   string  // empty when the map has no name for it
	Kind   string  // the value of its building tag: "yes" for most, "house", "apartments", "school"...
	Levels float64 // floors above the ground, zero when the map does not say
	Height float64 // metres, zero when the map does not say

	// The centre of the box around the outline: the point the building is
	// found by, and measured to.
	LatE7, LonE7 int32

	// The outline, in the order it is drawn in. It ends at its first point,
	// which is not repeated.
	Points []waystore.Point

	Meters float64 // from the point asked to the centre
}

// BuildingCount returns the number of buildings indexed.
func (x *Index) BuildingCount() int { return len(x.buildings) / buildingSize }

// Buildings answers which buildings are around a point: those whose centre
// is within radius metres of it, nearest first and, at the same distance, in
// the order of their ids. Only one page of the answer is returned: up to
// limit buildings after skipping offset of them. Total is how many the whole
// answer has.
//
// A building is the outline of one: a way with a building tag. One drawn as
// a relation, with holes or in several pieces, is not among them.
//
// The index knows where the centre of every building is, so the buildings
// in the circle are found and put in order without the stores; the way
// store is read for those of the page only, for their outlines and tags.
func (x *Index) Buildings(latE7, lonE7 int32, radius float64, offset, limit int) (page []Building, total int, err error) {
	circle := distance.NewCircle(latE7, lonE7, radius)
	type candidate struct {
		record int // position of the record in near.buildings
		meters float64
	}
	var inside []candidate
	cellRanges(&circle, func(first, last uint32) {
		for i := firstRecord(x.buildings, buildingSize, first); i < len(x.buildings)/buildingSize; i++ {
			record := x.buildings[i*buildingSize : (i+1)*buildingSize]
			if binary.LittleEndian.Uint32(record) > last {
				break
			}
			centreLat, centreLon := int32(binary.LittleEndian.Uint32(record[8:])), int32(binary.LittleEndian.Uint32(record[12:]))
			if circle.Contains(centreLat, centreLon) {
				inside = append(inside, candidate{record: i, meters: circle.Distance(centreLat, centreLon)})
			}
		}
	})
	// The way store is in the order of the ids, so the position of a way in
	// it puts two buildings in the order of theirs.
	position := func(c candidate) uint32 { return binary.LittleEndian.Uint32(x.buildings[c.record*buildingSize+4:]) }
	slices.SortFunc(inside, func(a, b candidate) int {
		return cmp.Or(cmp.Compare(a.meters, b.meters), cmp.Compare(position(a), position(b)))
	})

	total = len(inside)
	first := min(max(offset, 0), total)
	last := min(first+max(limit, 0), total)
	for _, found := range inside[first:last] {
		record := x.buildings[found.record*buildingSize : (found.record+1)*buildingSize]
		at := int(binary.LittleEndian.Uint32(record[4:]))
		way, _, err := x.stores.Ways.At(at, nil)
		if err != nil {
			return nil, 0, err
		}
		wayTags, err := x.stores.Ways.TagsAt(at)
		if err != nil {
			return nil, 0, err
		}
		levels, height := features.BuildingSize(wayTags)
		page = append(page, Building{
			ID: way.ID, Name: features.Get(wayTags, "name"), Kind: features.Get(wayTags, "building"), Levels: levels, Height: height,
			LatE7: int32(binary.LittleEndian.Uint32(record[8:])), LonE7: int32(binary.LittleEndian.Uint32(record[12:])),
			Points: way.Points, Meters: found.meters,
		})
	}
	return page, total, nil
}
