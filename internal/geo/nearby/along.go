package nearby

import (
	"cmp"
	"encoding/binary"
	"math"
	"slices"

	"portfolio/internal/geo/corridor"
	"portfolio/internal/geo/distance"
	"portfolio/internal/geo/features"
	"portfolio/internal/geo/fullscan"
)

// PlacesAlong answers what places of the categories asked for are within
// radius metres of a line, in the order they are passed by who travels it:
// the places fullscan.PlacesAlong finds, from offset on, limit at most, and
// how many there are in all.
//
// It is done in the two steps the index always takes. A box picks the
// candidates: the line is cut in pieces of a kilometre, and the cells under
// a circle around each piece are the only ones read. Then the distance
// decides: each place of those cells is measured against the stretches of
// the line that come near its cell, and no others.
func (x *Index) PlacesAlong(line corridor.Line, radius float64, categories features.CategorySet, offset, limit int) (page []fullscan.AlongPlace, total int, err error) {
	// Which stretches come near which cells. A point within the radius of
	// a piece of the line is within the radius and half the piece of its
	// middle: the cells under that circle are all the cells it can be in.
	const piece = 1000.0 // metres
	points := line.Points()
	near := map[uint32][]int32{}
	for i := range line.Stretches() {
		a, b := points[i], points[i+1]
		deltaLon := int64(b.LonE7) - int64(a.LonE7)
		if deltaLon > 1_800_000_000 { // the short way around, as the distances are measured
			deltaLon -= 3_600_000_000
		} else if deltaLon < -1_800_000_000 {
			deltaLon += 3_600_000_000
		}
		length := distance.Meters(a.LatE7, a.LonE7, b.LatE7, b.LonE7)
		parts := max(int(math.Ceil(length/piece)), 1)
		for part := range parts {
			middle := (float64(part) + 0.5) / float64(parts)
			lonE7 := int64(a.LonE7) + int64(middle*float64(deltaLon))
			if lonE7 > 1_800_000_000 {
				lonE7 -= 3_600_000_000
			} else if lonE7 < -1_800_000_000 {
				lonE7 += 3_600_000_000
			}
			latE7 := int32(float64(a.LatE7) + middle*float64(int64(b.LatE7)-int64(a.LatE7)))
			// A metre more than the sum: the middle was rounded to a
			// whole coordinate unit, which is a centimetre.
			circle := distance.NewCircle(latE7, int32(lonE7), radius+length/float64(parts)/2+1)
			// Of the cells under the circle, only those that hold places
			// are noted: near a pole the circle covers every longitude,
			// tens of thousands of cells with nothing in them.
			cellRanges(&circle, func(first, last uint32) {
				for record := firstRecord(x.places, placeSize, first); record < len(x.places)/placeSize; {
					cell := binary.LittleEndian.Uint32(x.places[record*placeSize:])
					if cell > last {
						break
					}
					if list := near[cell]; len(list) == 0 || list[len(list)-1] != int32(i) {
						near[cell] = append(list, int32(i))
					}
					record = firstRecord(x.places, placeSize, cell+1)
				}
			})
		}
	}

	type candidate struct {
		record   int // position of the record in near.places
		position corridor.Position
	}
	var inside []candidate
	for cell, stretches := range near {
		for i := firstRecord(x.places, placeSize, cell); i < len(x.places)/placeSize; i++ {
			record := x.places[i*placeSize : (i+1)*placeSize]
			if binary.LittleEndian.Uint32(record) != cell {
				break
			}
			if !categories.Has(features.Category(record[4])) {
				continue
			}
			circle := distance.NewCircle(int32(binary.LittleEndian.Uint32(record[8:])), int32(binary.LittleEndian.Uint32(record[12:])), radius)
			if position, within := line.Measure(&circle, stretches); within {
				inside = append(inside, candidate{record: i, position: position})
			}
		}
	}
	// The order of fullscan.SortAlong.
	object := func(c candidate) uint8 { return x.places[c.record*placeSize+5] }
	id := func(c candidate) int64 {
		return int64(binary.LittleEndian.Uint64(x.places[c.record*placeSize+16:]))
	}
	slices.SortFunc(inside, func(a, b candidate) int {
		if a.position.Along != b.position.Along {
			return cmp.Compare(a.position.Along, b.position.Along)
		}
		if a.position.Meters != b.position.Meters {
			return cmp.Compare(a.position.Meters, b.position.Meters)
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
		item := fullscan.AlongPlace{
			CategoryPlace: fullscan.CategoryPlace{
				Object: "node", ID: id(found), Meters: found.position.Meters, Category: features.Category(record[4]),
				LatE7: int32(binary.LittleEndian.Uint32(record[8:])), LonE7: int32(binary.LittleEndian.Uint32(record[12:])),
			},
			Along: found.position.Along, Left: found.position.Left,
		}
		if item.Name, err = x.placeName(record[5] == objectWay, item.ID); err != nil {
			return nil, 0, err
		}
		if record[5] == objectWay {
			item.Object = "way"
		}
		page = append(page, item)
	}
	return page, total, nil
}

// placeName reads the name of a place from the tags of its node or way.
func (x *Index) placeName(way bool, id int64) (string, error) {
	if way {
		tags, err := x.stores.Ways.Tags(id)
		return features.Name(tags), err
	}
	tags, err := x.stores.Nodes.Tags(id)
	return features.Name(tags), err
}
