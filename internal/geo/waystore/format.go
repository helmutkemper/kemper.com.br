// Package waystore keeps OpenStreetMap ways in read-only files that are
// memory-mapped at run time. Each way is stored with its geometry already
// resolved: the coordinates of its nodes, not their ids. Reading a way is one
// short sequential read instead of one node lookup per point.
//
// Ways are stored in ascending id order:
//
//	ways.dir     id index: one uint32 per 256-id bucket (see package idindex)
//	ways.low     id index: one byte per way, the low 8 bits of its id
//	ways.offset  one (geometry offset, tag offset) pair for every 8th way
//	ways.geom    one geometry record per way
//	ways.tags    one tag record per way
//	ways.meta.json  counts and format version; written last, so its presence
//	                marks a complete build
//
// Geometry record:
//
//	uvarint  length of the rest of the record
//	uvarint  point count << 1 | closed flag
//	points   latitude and longitude of each point as zigzag varints of the
//	         difference to the previous point (the first point is the
//	         difference to 0, 0), in degrees * 1e7
//
// A closed way (first node = last node) is stored without its repeated last
// point; the closed flag says the ring returns to the first point.
// Neighbouring points of a way are metres apart, so most differences take two
// bytes instead of the four of a full coordinate.
//
// Tag record: uvarint length of the rest of the record, then a record as
// defined by package tags.
//
// The record files and the offset file follow package recfile: offsets are
// kept for one way in 8 only, and a reader skips at most 7 records to reach
// any way. (Measured on 5 million ways: groups of 16 cost 1.4 µs per lookup,
// 8 cost 1.2 µs and 4 cost 1.05 µs; 8 is the middle ground between time and
// size.)
//
// All integers are little-endian.
package waystore

import "portfolio/internal/geo/tags"

const (
	// FormatVersion is bumped whenever the on-disk layout changes.
	FormatVersion = 1

	metaFileName   = "ways.meta.json"
	dirFileName    = "ways.dir"
	lowFileName    = "ways.low"
	offsetFileName = "ways.offset"
	geomFileName   = "ways.geom"
	tagsFileName   = "ways.tags"

	// Streams of the record files, in the order of their offsets in ways.offset.
	streamGeom = 0
	streamTags = 1

	maxLatE7 = 900_000_000
	maxLonE7 = 1_800_000_000
)

// Tag is one key/value pair attached to a way.
type Tag = tags.Tag

// Point is one vertex of a way.
type Point struct {
	LatE7 int32 // latitude in degrees * 1e7
	LonE7 int32 // longitude in degrees * 1e7
}

// Lat returns the latitude in degrees.
func (p Point) Lat() float64 { return float64(p.LatE7) / 1e7 }

// Lon returns the longitude in degrees.
func (p Point) Lon() float64 { return float64(p.LonE7) / 1e7 }

// Way is the result of a lookup.
type Way struct {
	ID int64

	// Closed reports that the way ends at the node it starts from (a
	// building outline, a roundabout). The repeated point is not in Points:
	// draw the ring by returning to Points[0].
	Closed bool

	// Points are the way's vertices in order. Nodes that were missing from
	// the source file when the store was built are absent.
	Points []Point
}

// meta is the content of ways.meta.json.
type meta struct {
	FormatVersion int    `json:"format_version"`
	BucketShift   int    `json:"bucket_shift"`
	GroupSize     int    `json:"group_size"`
	WayCount      uint64 `json:"way_count"`
	BucketCount   uint64 `json:"bucket_count"` // ways.dir holds BucketCount+1 entries
	MaxWayID      int64  `json:"max_way_id"`   // -1 when the store is empty
	PointCount    uint64 `json:"point_count"`
	GeomSize      uint64 `json:"geom_size"`
	TagsSize      uint64 `json:"tags_size"`
	Source        string `json:"source,omitempty"`
	BuiltAt       string `json:"built_at,omitempty"`
}

// zigzag maps signed integers to unsigned ones so that small magnitudes of
// either sign become small numbers, which varints store in few bytes.
func zigzag(value int64) uint64 { return uint64(value<<1) ^ uint64(value>>63) }

// unzigzag reverses zigzag.
func unzigzag(value uint64) int64 { return int64(value>>1) ^ -int64(value&1) }
