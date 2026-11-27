// Package nodestore keeps OpenStreetMap nodes in read-only column files that
// are memory-mapped at run time.
//
// Nodes are stored in ascending id order across parallel columns:
//
//	nodes.dir     id index: one uint32 per 256-id bucket (see package idindex)
//	nodes.low     id index: one byte per node, the low 8 bits of its id
//	nodes.coord   one uint64 per node: packed latitude, longitude and a has-tags flag
//	nodes.tagidx  one (id, offset) pair per tagged node, sorted by id
//	nodes.tags    the tags of every tagged node
//	nodes.meta.json  counts and format version; written last, so its presence
//	                 marks a complete build
//
// A lookup asks the id index for the node's position and reads one
// coordinate at that position. No search over the whole data set is needed,
// and the process heap stays empty: the operating system decides which pages
// of the files stay in RAM.
//
// All integers are little-endian.
package nodestore

import "portfolio/internal/geo/tags"

const (
	// FormatVersion is bumped whenever the on-disk layout changes.
	FormatVersion = 1

	metaFileName     = "nodes.meta.json"
	dirFileName      = "nodes.dir"
	lowFileName      = "nodes.low"
	coordFileName    = "nodes.coord"
	tagIndexFileName = "nodes.tagidx"
	tagDataFileName  = "nodes.tags"

	coordEntrySize    = 8
	tagIndexEntrySize = 16

	// Coordinates are fixed-point degrees with 7 decimal places (OSM's native
	// precision). Adding a bias makes them non-negative, so latitude fits in
	// 31 bits and longitude in 32, leaving the top bit for the has-tags flag.
	maxLatE7   = 900_000_000
	maxLonE7   = 1_800_000_000
	hasTagsBit = uint64(1) << 63
	latMask    = uint64(1)<<31 - 1
	lonMask    = uint64(1)<<32 - 1
)

// Tag is one key/value pair attached to a node.
type Tag = tags.Tag

// Node is the result of a lookup.
type Node struct {
	ID      int64
	LatE7   int32 // latitude in degrees * 1e7
	LonE7   int32 // longitude in degrees * 1e7
	HasTags bool  // true when Store.Tags will return at least one tag
}

// Lat returns the latitude in degrees.
func (n Node) Lat() float64 { return float64(n.LatE7) / 1e7 }

// Lon returns the longitude in degrees.
func (n Node) Lon() float64 { return float64(n.LonE7) / 1e7 }

// meta is the content of nodes.meta.json.
type meta struct {
	FormatVersion   int    `json:"format_version"`
	BucketShift     int    `json:"bucket_shift"`
	NodeCount       uint64 `json:"node_count"`
	TaggedNodeCount uint64 `json:"tagged_node_count"`
	BucketCount     uint64 `json:"bucket_count"` // nodes.dir holds BucketCount+1 entries
	MaxNodeID       int64  `json:"max_node_id"`  // -1 when the store is empty
	TagDataSize     uint64 `json:"tag_data_size"`
	Source          string `json:"source,omitempty"`
	BuiltAt         string `json:"built_at,omitempty"`
}

// packCoord stores latitude, longitude and the has-tags flag in 64 bits.
func packCoord(latE7, lonE7 int32, hasTags bool) uint64 {
	packed := uint64(int64(latE7)+maxLatE7)<<32 | uint64(int64(lonE7)+maxLonE7)
	if hasTags {
		packed |= hasTagsBit
	}
	return packed
}

// unpackCoord reverses packCoord.
func unpackCoord(packed uint64) (latE7, lonE7 int32, hasTags bool) {
	latE7 = int32(int64(packed>>32&latMask) - maxLatE7)
	lonE7 = int32(int64(packed&lonMask) - maxLonE7)
	return latE7, lonE7, packed&hasTagsBit != 0
}
