package nearby

import (
	"cmp"
	"encoding/binary"
	"slices"

	"portfolio/internal/geo/distance"
	"portfolio/internal/geo/features"
	"portfolio/internal/geo/fullscan"
)

// PlaceCount returns the number of places of the categories indexed.
func (x *Index) PlaceCount() int { return len(x.places) / placeSize }

// Places answers a query about the places of some categories: those inside
// the circle, nearest first, in the order fullscan.Places gives them. Only
// one page of the answer is returned: up to limit places after skipping
// offset of them. Total is how many places the whole answer has.
//
// What makes a page cheap is that the index knows where every place is and
// what it is, and nothing else: all the places in the circle are measured
// and put in order, and only the ones of the page have their names read from
// the stores.
func (x *Index) Places(query fullscan.PlaceQuery, offset, limit int) (page []fullscan.CategoryPlace, total int, err error) {
	circle := distance.NewCircle(query.LatE7, query.LonE7, query.Radius)
	type candidate struct {
		record int // position of the record in near.places
		meters float64
	}
	var inside []candidate
	cellRanges(&circle, func(first, last uint32) {
		for i := firstRecord(x.places, placeSize, first); i < len(x.places)/placeSize; i++ {
			record := x.places[i*placeSize : (i+1)*placeSize]
			if binary.LittleEndian.Uint32(record) > last {
				break
			}
			if !query.Categories.Has(features.Category(record[4])) {
				continue
			}
			latE7 := int32(binary.LittleEndian.Uint32(record[8:]))
			lonE7 := int32(binary.LittleEndian.Uint32(record[12:]))
			if circle.Contains(latE7, lonE7) {
				inside = append(inside, candidate{record: i, meters: circle.Distance(latE7, lonE7)})
			}
		}
	})
	// The order of fullscan.SortPlaces. Within a cell the records are
	// sorted by object and id, but two places at the same distance can be
	// in different cells, so the three keys are compared here too.
	object := func(c candidate) uint8 { return x.places[c.record*placeSize+5] }
	id := func(c candidate) int64 {
		return int64(binary.LittleEndian.Uint64(x.places[c.record*placeSize+16:]))
	}
	slices.SortFunc(inside, func(a, b candidate) int {
		if a.meters != b.meters {
			return cmp.Compare(a.meters, b.meters)
		}
		if object(a) != object(b) {
			return cmp.Compare(object(a), object(b))
		}
		return cmp.Compare(id(a), id(b))
	})

	total = len(inside)
	first := min(max(offset, 0), total)
	last := min(first+max(limit, 0), total)
	for _, found := range inside[first:last] {
		record := x.places[found.record*placeSize : (found.record+1)*placeSize]
		item := fullscan.CategoryPlace{
			Object: "node", ID: id(found), Meters: found.meters, Category: features.Category(record[4]),
			LatE7: int32(binary.LittleEndian.Uint32(record[8:])), LonE7: int32(binary.LittleEndian.Uint32(record[12:])),
		}
		var err error
		if record[5] == objectWay {
			item.Object = "way"
			tags, tagsErr := x.stores.Ways.Tags(item.ID)
			item.Name, err = features.Name(tags), tagsErr
		} else {
			tags, tagsErr := x.stores.Nodes.Tags(item.ID)
			item.Name, err = features.Name(tags), tagsErr
		}
		if err != nil {
			return nil, 0, err
		}
		page = append(page, item)
	}
	return page, total, nil
}
