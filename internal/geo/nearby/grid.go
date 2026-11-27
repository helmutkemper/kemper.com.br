// Package nearby answers "what is around this point?" from a small spatial
// index instead of reading the whole country: which pharmacies are within
// 300 m, which cash machines within 500 m, which bus stops and bus routes
// within 200 m.
//
// The index holds only what the questions are about. For Brazil that is
// about 140 thousand cash machines, banks and bus stops, the places of the
// categories of package features, and the ways and stops of 8 thousand bus
// routes, out of 338 million nodes and 25 million ways. Everything else
// (names, tags, the shape of a street) stays in the stores and is fetched by
// id for the few objects that make it to an answer.
//
// The map is divided in cells of a hundredth of a degree, about 1.1 km from
// south to north. Each indexed object is filed under the cells it touches,
// and the files are sorted by cell:
//
//	near.spots     one 24-byte record per cash machine, bank and bus stop
//	near.places    one 24-byte record per place of a category
//	near.transit   one 32-byte record per bus route member and cell it touches
//	near.streets   one 8-byte record per street and cell it touches: the cell
//	               and the position of the way in the way store
//	near.buildings one 16-byte record per building, under the cell of the
//	               centre of the box around it: the cell, the position of
//	               the way in the way store and that centre
//	near.meta.json counts, format version and the stores the index was built
//	               from; written last, so its presence marks a complete build
//
// A query computes the box around its circle, reads the records of the cells
// under the box (one binary search per row of cells) and measures the exact
// distance to each candidate with the same code the full scan uses. The
// answers are therefore the same as the ones of package fullscan, which is
// what the tests of this package check.
//
// A cash machine or a bank is in two files: near.spots answers the older
// question, which also wants to know whether a bank has a cash machine, and
// near.places answers by category.
//
// near.streets answers two questions about an area: which streets a route
// may take (Streets) and which streets have a name like one that was typed
// (StreetsNamed). A record of it says where a way is in the way store and
// no more, so these are the questions that read the way store for every
// candidate: its shape for a route, its name for a search.
//
// All integers are little-endian.
package nearby

import (
	"math"

	"portfolio/internal/geo/distance"
	"portfolio/internal/geo/waystore"
)

const (
	// cellE7 is the side of a cell in coordinate units: 0.01 degree.
	cellE7 = 100_000

	gridRows = 180 * 10_000_000 / cellE7 // 18,000 rows from the south pole to the north pole
	gridCols = 360 * 10_000_000 / cellE7 // 36,000 columns around the Earth

	latOffset = 900_000_000   // added to a latitude to count from the south pole
	lonOffset = 1_800_000_000 // added to a longitude to count from the antimeridian
)

// rowOf returns the row of cells a latitude falls in.
func rowOf(latE7 int64) int64 {
	return min(max((latE7+latOffset)/cellE7, 0), gridRows-1)
}

// columnOf returns the column a longitude falls in, counted from the
// antimeridian without wrapping: a longitude beyond 180 degrees gets a column
// beyond the last one. wrap brings it back into the grid.
func columnOf(lonE7 int64) int64 {
	shifted := lonE7 + lonOffset
	column := shifted / cellE7
	if shifted%cellE7 < 0 {
		column-- // integer division rounds towards zero; columns need the floor
	}
	return column
}

// wrap brings a column number into the grid: column 36,000 is column 0 again.
func wrap(column int64) int64 {
	column %= gridCols
	if column < 0 {
		column += gridCols
	}
	return column
}

// cellOf returns the cell a point falls in.
func cellOf(latE7, lonE7 int32) uint32 {
	return uint32(rowOf(int64(latE7))*gridCols + wrap(columnOf(int64(lonE7))))
}

// cellRanges calls visit with the first and the last cell of every run of
// consecutive cells under the bounding box of the circle. There is one run
// per row, or two when the box crosses the antimeridian.
func cellRanges(circle *distance.Circle, visit func(first, last uint32)) {
	minLatE7, maxLatE7, minLonE7, maxLonE7, allLongitudes := circle.Box()
	boxRanges(minLatE7, maxLatE7, minLonE7, maxLonE7, allLongitudes, visit)
}

// boxRanges does what cellRanges does, for a box given by its limits. The
// box goes from its smaller longitude eastwards to its larger one, and the
// larger can be beyond 180 degrees: that is a box across the antimeridian.
func boxRanges(minLatE7, maxLatE7 int32, minLonE7, maxLonE7 int64, allLongitudes bool, visit func(first, last uint32)) {
	firstColumn, lastColumn := int64(0), int64(gridCols-1)
	if !allLongitudes {
		low, high := columnOf(minLonE7), columnOf(maxLonE7)
		if high-low+1 < gridCols {
			firstColumn, lastColumn = wrap(low), wrap(high)
		}
	}
	for row := rowOf(int64(minLatE7)); row <= rowOf(int64(maxLatE7)); row++ {
		base := row * gridCols
		if firstColumn <= lastColumn {
			visit(uint32(base+firstColumn), uint32(base+lastColumn))
		} else { // across the antimeridian: the end of the row, then its start
			visit(uint32(base), uint32(base+lastColumn))
			visit(uint32(base+firstColumn), uint32(base+gridCols-1))
		}
	}
}

// segmentCells calls visit with every cell the straight line between two
// points passes through. It may also report a neighbour of such a cell, never
// leave one out: a candidate too many costs a distance calculation, a cell
// too few would lose an answer. A cell can be reported more than once.
//
// The line is the one the distance calculations use: straight in latitude
// and longitude, going the short way around the Earth.
func segmentCells(a, b waystore.Point, visit func(cell uint32)) {
	latA, lonA := int64(a.LatE7), int64(a.LonE7)
	latB, lonB := int64(b.LatE7), int64(b.LonE7)
	// The short way around: from 179.99 to -179.99 degrees is 0.02 degree to
	// the east, which puts b at 180.01 degrees.
	switch delta := lonB - lonA; {
	case delta > lonOffset:
		lonB -= 2 * lonOffset
	case delta < -lonOffset:
		lonB += 2 * lonOffset
	}
	if latA > latB { // a is the southern end from here on
		latA, lonA, latB, lonB = latB, lonB, latA, lonA
	}

	rowA, rowB := rowOf(latA), rowOf(latB)
	westColumn, eastColumn := columnOf(min(lonA, lonB)), columnOf(max(lonA, lonB))
	for row := rowA; row <= rowB; row++ {
		first, last := westColumn, eastColumn
		if rowA != rowB {
			// The stretch of the line inside this row of cells, and the
			// columns it spans, with one column of margin against rounding.
			south := max(latA, row*cellE7-latOffset)
			north := min(latB, (row+1)*cellE7-latOffset)
			slope := float64(lonB-lonA) / float64(latB-latA)
			lonSouth := float64(lonA) + slope*float64(south-latA)
			lonNorth := float64(lonA) + slope*float64(north-latA)
			first = max(first, columnOf(int64(math.Floor(min(lonSouth, lonNorth))))-1)
			last = min(last, columnOf(int64(math.Ceil(max(lonSouth, lonNorth))))+1)
		}
		for column := first; column <= last; column++ {
			visit(uint32(row*gridCols + wrap(column)))
		}
	}
}
