package nearby

import (
	"portfolio/internal/geo/fullscan"
	"portfolio/internal/geo/fuzzy"
	"portfolio/internal/geo/waystore"
)

// StreetsNamed answers which streets that pass through a box have a name
// like the one typed: the streets fullscan.StreetsNamed finds, from offset
// on, limit at most, and how many there are in all.
//
// The box picks the candidates: the ways filed under the cells it touches.
// Of each, only the name is read, and compared once: a street is drawn in
// many pieces, and many streets of a town share a name. The shape is read
// for the ways whose name is like the one typed, to see whether they do
// pass through the box, and read again, to be put end to end, only for the
// streets of the page.
func (x *Index) StreetsNamed(box fullscan.Box, query *fuzzy.Query, offset, limit int) (page []fullscan.NamedStreet, total int, err error) {
	type street struct {
		name   string
		errors int
		ways   []uint32 // positions in the way store of the ways in the box
	}
	const unlike = -1
	var streets []street
	known := map[string]int{} // by name: its place in streets, or unlike
	var points []waystore.Point
	for _, position := range x.StreetsInBox(box.South, box.West, box.North, box.East) {
		written, err := x.stores.Ways.TagValueAt(int(position), "name")
		if err != nil {
			return nil, 0, err
		}
		if len(written) == 0 {
			continue
		}
		at, seen := known[string(written)]
		if !seen {
			name := string(written)
			at = unlike
			if errors, matched := query.Match(name); matched {
				at = len(streets)
				streets = append(streets, street{name: name, errors: errors})
			}
			known[name] = at
		}
		if at == unlike {
			continue
		}
		way, found, err := x.stores.Ways.At(int(position), points[:0])
		if err != nil {
			return nil, 0, err
		}
		points = way.Points
		if found && box.Touches(way) { // the index files no way of fewer than two points
			streets[at].ways = append(streets[at].ways, position)
		}
	}

	// A name is in the answer when one of its ways is in the box.
	ways := map[string][]uint32{}
	var inside []fullscan.NamedStreet
	for _, one := range streets {
		if len(one.ways) > 0 {
			inside = append(inside, fullscan.NamedStreet{Name: one.name, Errors: one.errors})
			ways[one.name] = one.ways
		}
	}
	fullscan.SortStreets(inside)

	total = len(inside)
	first := min(max(offset, 0), total)
	last := min(first+max(limit, 0), total)
	for _, found := range inside[first:last] {
		pieces := make([]waystore.Way, 0, len(ways[found.Name]))
		for _, position := range ways[found.Name] {
			way, _, err := x.stores.Ways.At(int(position), nil)
			if err != nil {
				return nil, 0, err
			}
			pieces = append(pieces, way)
		}
		found.Lines = fullscan.JoinWays(pieces)
		page = append(page, found)
	}
	return page, total, nil
}
