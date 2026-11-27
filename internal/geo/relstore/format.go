// Package relstore keeps OpenStreetMap relations in read-only files that are
// memory-mapped at run time. A relation groups other objects under a set of
// tags: a bus line is a relation whose members are the ways it runs along and
// the nodes where it stops.
//
// Relations are stored in ascending id order:
//
//	relations.dir      id index: one uint32 per 256-id bucket (see package idindex)
//	relations.low      id index: one byte per relation, the low 8 bits of its id
//	relations.offset   record offsets for every 8th relation (see package recfile)
//	relations.members  one member record per relation
//	relations.tags     one tag record per relation
//	relations.meta.json  counts and format version; written last, so its
//	                     presence marks a complete build
//
// Member record (the body of a recfile record):
//
//	uvarint  member count
//	members  for each member: a uvarint holding the zigzag difference of its
//	         id to the previous member's id, shifted left by 2, with the
//	         member type in the low 2 bits; then the role as a
//	         uvarint-prefixed string
//
// Members keep the ids they have in OpenStreetMap. A member can be missing
// from the node, way or relation store: extracts keep relations that reach
// beyond their border. Member ids go from 0 to MaxMemberID, which leaves room
// in 64 bits for the sign of the difference and the member type.
//
// Tag record: a record as defined by package tags.
//
// All integers are little-endian.
package relstore

import "portfolio/internal/geo/tags"

const (
	// FormatVersion is bumped whenever the on-disk layout changes.
	FormatVersion = 1

	metaFileName    = "relations.meta.json"
	dirFileName     = "relations.dir"
	lowFileName     = "relations.low"
	offsetFileName  = "relations.offset"
	membersFileName = "relations.members"
	tagsFileName    = "relations.tags"

	// Streams of the record files, in the order of their offsets in
	// relations.offset.
	streamMembers = 0
	streamTags    = 1

	// MaxMemberID is the largest member id a relation can hold. OpenStreetMap
	// ids are far below it: node ids, the largest ones, are around 2^34.
	MaxMemberID = 1<<60 - 1
)

// Tag is one key/value pair attached to a relation.
type Tag = tags.Tag

// MemberType says what kind of object a relation member is.
type MemberType uint8

// The values match the ones used in the .osm.pbf format.
const (
	MemberNode MemberType = iota
	MemberWay
	MemberRelation
)

// String returns "node", "way" or "relation".
func (t MemberType) String() string {
	switch t {
	case MemberNode:
		return "node"
	case MemberWay:
		return "way"
	case MemberRelation:
		return "relation"
	}
	return "unknown"
}

// Member is one member of a relation.
type Member struct {
	Type MemberType
	ID   int64  // id of the member in the store of its type
	Role string // what the member does in the relation: "stop", "platform", "outer", often empty
}

// Relation is the result of a lookup.
type Relation struct {
	ID      int64
	Members []Member // in the order given in OpenStreetMap, which is meaningful for routes
}

// meta is the content of relations.meta.json.
type meta struct {
	FormatVersion int    `json:"format_version"`
	BucketShift   int    `json:"bucket_shift"`
	GroupSize     int    `json:"group_size"`
	RelationCount uint64 `json:"relation_count"`
	BucketCount   uint64 `json:"bucket_count"`    // relations.dir holds BucketCount+1 entries
	MaxRelationID int64  `json:"max_relation_id"` // -1 when the store is empty
	MemberCount   uint64 `json:"member_count"`
	MembersSize   uint64 `json:"members_size"`
	TagsSize      uint64 `json:"tags_size"`
	Source        string `json:"source,omitempty"`
	BuiltAt       string `json:"built_at,omitempty"`
}

// zigzag maps signed integers to unsigned ones so that small magnitudes of
// either sign become small numbers, which varints store in few bytes.
func zigzag(value int64) uint64 { return uint64(value<<1) ^ uint64(value>>63) }

// unzigzag reverses zigzag.
func unzigzag(value uint64) int64 { return int64(value>>1) ^ -int64(value&1) }

// roleString turns the bytes of a role into a string. The roles that make up
// nearly all members come back as constants, so decoding them does not
// allocate.
func roleString(role []byte) string {
	switch string(role) { // the compiler compares without building a string
	case "":
		return ""
	case "stop":
		return "stop"
	case "platform":
		return "platform"
	case "forward":
		return "forward"
	case "backward":
		return "backward"
	case "outer":
		return "outer"
	case "inner":
		return "inner"
	case "stop_entry_only":
		return "stop_entry_only"
	case "stop_exit_only":
		return "stop_exit_only"
	case "platform_entry_only":
		return "platform_entry_only"
	case "platform_exit_only":
		return "platform_exit_only"
	}
	return string(role)
}
