// Package pbftest writes small .osm.pbf files for tests. It covers the parts
// of the format that the pbf package reads: dense and plain nodes, ways,
// relations, compressed and raw blobs, and custom granularity.
package pbftest

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"io"
)

// Node is one node to encode.
type Node struct {
	ID    int64
	LatE7 int32
	LonE7 int32
	Tags  [][2]string // key, value
}

// Way is one way to encode.
type Way struct {
	ID   int64
	Refs []int64
	Tags [][2]string // key, value
}

// Member is one member of a relation: Type is 0 for a node, 1 for a way and
// 2 for a relation.
type Member struct {
	Type uint8
	ID   int64
	Role string
}

// Relation is one relation to encode.
type Relation struct {
	ID      int64
	Members []Member
	Tags    [][2]string // key, value
}

// Options selects how the file is encoded. The zero value writes plain Node
// messages in raw blobs with the default granularity.
type Options struct {
	Dense         bool  // DenseNodes instead of one Node message per node
	Compress      bool  // zlib blobs instead of raw ones
	NodesPerBlock int   // zero means 8000, like most writers
	Granularity   int64 // nanodegrees per unit; zero means the default of 100
	LatOffset     int64 // nanodegrees
	LonOffset     int64 // nanodegrees

	Sorted            bool       // declare Sort.Type_then_ID in the header
	RequiredFeatures  []string   // nil means OsmSchema-V0.6 and DenseNodes
	Ways              []Way      // ways written after the nodes
	WaysPerBlock      int        // zero means 8000
	WayBlocks         int        // extra blocks holding one way each, appended after Ways
	Relations         []Relation // relations written after the ways
	RelationsPerBlock int        // zero means 8000
	Trailer           []byte     // raw bytes appended at the very end of the file
}

// Encode writes the nodes as an .osm.pbf file.
func Encode(output io.Writer, nodes []Node, options Options) error {
	required := options.RequiredFeatures
	if required == nil {
		required = []string{"OsmSchema-V0.6", "DenseNodes"}
	}
	var header []byte
	for _, feature := range required {
		header = appendBytes(header, 4, []byte(feature))
	}
	if options.Sorted {
		header = appendBytes(header, 5, []byte("Sort.Type_then_ID"))
	}
	header = appendBytes(header, 16, []byte("pbftest"))
	if err := writeBlob(output, "OSMHeader", header, options.Compress); err != nil {
		return err
	}

	perBlock := options.NodesPerBlock
	if perBlock <= 0 {
		perBlock = 8000
	}
	for start := 0; start < len(nodes); start += perBlock {
		end := min(start+perBlock, len(nodes))
		block, err := nodeBlock(nodes[start:end], options)
		if err != nil {
			return err
		}
		if err := writeBlob(output, "OSMData", block, options.Compress); err != nil {
			return err
		}
	}
	waysPerBlock := options.WaysPerBlock
	if waysPerBlock <= 0 {
		waysPerBlock = 8000
	}
	for start := 0; start < len(options.Ways); start += waysPerBlock {
		end := min(start+waysPerBlock, len(options.Ways))
		if err := writeBlob(output, "OSMData", waysBlock(options.Ways[start:end]), options.Compress); err != nil {
			return err
		}
	}
	for i := 0; i < options.WayBlocks; i++ {
		if err := writeBlob(output, "OSMData", WayBlock(int64(i+1)), options.Compress); err != nil {
			return err
		}
	}
	relationsPerBlock := options.RelationsPerBlock
	if relationsPerBlock <= 0 {
		relationsPerBlock = 8000
	}
	for start := 0; start < len(options.Relations); start += relationsPerBlock {
		end := min(start+relationsPerBlock, len(options.Relations))
		if err := writeBlob(output, "OSMData", relationsBlock(options.Relations[start:end]), options.Compress); err != nil {
			return err
		}
	}
	_, err := output.Write(options.Trailer)
	return err
}

// EncodeBytes is Encode into memory.
func EncodeBytes(nodes []Node, options Options) ([]byte, error) {
	var buffer bytes.Buffer
	err := Encode(&buffer, nodes, options)
	return buffer.Bytes(), err
}

// WayBlock returns a serialized PrimitiveBlock holding a single way.
func WayBlock(id int64) []byte {
	var way []byte
	way = appendVarintField(way, 1, uint64(id))
	way = appendBytes(way, 8, appendSint(appendSint(nil, 1), 1)) // refs: nodes 1 and 2
	group := appendBytes(nil, 3, way)

	block := appendBytes(nil, 1, appendBytes(nil, 1, nil)) // string table with the mandatory empty string
	return appendBytes(block, 2, group)
}

// waysBlock returns a serialized PrimitiveBlock holding the given ways.
func waysBlock(ways []Way) []byte {
	strings := [][]byte{nil}
	indexOf := map[string]uint64{}
	intern := func(text string) uint64 {
		if index, ok := indexOf[text]; ok {
			return index
		}
		strings = append(strings, []byte(text))
		indexOf[text] = uint64(len(strings) - 1)
		return indexOf[text]
	}

	var group []byte
	for _, way := range ways {
		var keys, values, refs []byte
		for _, tag := range way.Tags {
			keys = binary.AppendUvarint(keys, intern(tag[0]))
			values = binary.AppendUvarint(values, intern(tag[1]))
		}
		previous := int64(0)
		for _, ref := range way.Refs {
			refs = appendSint(refs, ref-previous)
			previous = ref
		}
		message := appendVarintField(nil, 1, uint64(way.ID))
		if len(way.Tags) > 0 {
			message = appendBytes(message, 2, keys)
			message = appendBytes(message, 3, values)
		}
		message = appendBytes(message, 8, refs)
		group = appendBytes(group, 3, message)
	}

	var table []byte
	for _, text := range strings {
		table = appendBytes(table, 1, text)
	}
	return appendBytes(appendBytes(nil, 1, table), 2, group)
}

// relationsBlock returns a serialized PrimitiveBlock holding the given
// relations.
func relationsBlock(relations []Relation) []byte {
	strings := [][]byte{nil}
	indexOf := map[string]uint64{"": 0}
	intern := func(text string) uint64 {
		if index, ok := indexOf[text]; ok {
			return index
		}
		strings = append(strings, []byte(text))
		indexOf[text] = uint64(len(strings) - 1)
		return indexOf[text]
	}

	var group []byte
	for _, relation := range relations {
		var keys, values, roles, ids, types []byte
		for _, tag := range relation.Tags {
			keys = binary.AppendUvarint(keys, intern(tag[0]))
			values = binary.AppendUvarint(values, intern(tag[1]))
		}
		previous := int64(0)
		for _, member := range relation.Members {
			roles = binary.AppendUvarint(roles, intern(member.Role))
			ids = appendSint(ids, member.ID-previous)
			types = binary.AppendUvarint(types, uint64(member.Type))
			previous = member.ID
		}
		message := appendVarintField(nil, 1, uint64(relation.ID))
		if len(relation.Tags) > 0 {
			message = appendBytes(message, 2, keys)
			message = appendBytes(message, 3, values)
		}
		message = appendBytes(message, 8, roles)
		message = appendBytes(message, 9, ids)
		message = appendBytes(message, 10, types)
		group = appendBytes(group, 4, message)
	}

	var table []byte
	for _, text := range strings {
		table = appendBytes(table, 1, text)
	}
	return appendBytes(appendBytes(nil, 1, table), 2, group)
}

// BlobWith frames an already serialized PrimitiveBlock as a file block.
func BlobWith(kind string, message []byte, compress bool) []byte {
	var buffer bytes.Buffer
	writeBlob(&buffer, kind, message, compress)
	return buffer.Bytes()
}

func nodeBlock(nodes []Node, options Options) ([]byte, error) {
	granularity := options.Granularity
	if granularity == 0 {
		granularity = 100
	}
	// raw converts degrees * 1e7 into block units and fails when the value
	// cannot be represented exactly with the requested granularity and offset.
	raw := func(e7 int32, offset int64) (int64, error) {
		nano := int64(e7)*100 - offset
		if nano%granularity != 0 {
			return 0, fmt.Errorf("pbftest: coordinate %d not representable with granularity %d and offset %d", e7, granularity, offset)
		}
		return nano / granularity, nil
	}

	// String table: index 0 is reserved for the empty string.
	strings := [][]byte{nil}
	indexOf := map[string]uint64{}
	intern := func(text string) uint64 {
		if index, ok := indexOf[text]; ok {
			return index
		}
		strings = append(strings, []byte(text))
		indexOf[text] = uint64(len(strings) - 1)
		return indexOf[text]
	}

	var group []byte
	if options.Dense {
		var ids, lats, lons, keysVals []byte
		var previousID, previousLat, previousLon int64
		anyTags := false
		for _, node := range nodes {
			lat, err := raw(node.LatE7, options.LatOffset)
			if err != nil {
				return nil, err
			}
			lon, err := raw(node.LonE7, options.LonOffset)
			if err != nil {
				return nil, err
			}
			ids = appendSint(ids, node.ID-previousID)
			lats = appendSint(lats, lat-previousLat)
			lons = appendSint(lons, lon-previousLon)
			previousID, previousLat, previousLon = node.ID, lat, lon
			for _, tag := range node.Tags {
				anyTags = true
				keysVals = binary.AppendUvarint(keysVals, intern(tag[0]))
				keysVals = binary.AppendUvarint(keysVals, intern(tag[1]))
			}
			keysVals = binary.AppendUvarint(keysVals, 0)
		}
		var dense []byte
		dense = appendBytes(dense, 1, ids)
		dense = appendBytes(dense, 8, lats)
		dense = appendBytes(dense, 9, lons)
		if anyTags { // writers leave keys_vals empty when no node of the group has tags
			dense = appendBytes(dense, 10, keysVals)
		}
		group = appendBytes(group, 2, dense)
	} else {
		for _, node := range nodes {
			lat, err := raw(node.LatE7, options.LatOffset)
			if err != nil {
				return nil, err
			}
			lon, err := raw(node.LonE7, options.LonOffset)
			if err != nil {
				return nil, err
			}
			var keys, values []byte
			for _, tag := range node.Tags {
				keys = binary.AppendUvarint(keys, intern(tag[0]))
				values = binary.AppendUvarint(values, intern(tag[1]))
			}
			var message []byte
			message = appendTag(message, 1, 0)
			message = appendSint(message, node.ID)
			if len(node.Tags) > 0 {
				message = appendBytes(message, 2, keys)
				message = appendBytes(message, 3, values)
			}
			message = appendTag(message, 8, 0)
			message = appendSint(message, lat)
			message = appendTag(message, 9, 0)
			message = appendSint(message, lon)
			group = appendBytes(group, 1, message)
		}
	}

	var table []byte
	for _, text := range strings {
		table = appendBytes(table, 1, text)
	}
	// The scale fields are written after the groups on purpose: readers must
	// not depend on field order.
	block := appendBytes(nil, 1, table)
	block = appendBytes(block, 2, group)
	if options.Granularity != 0 {
		block = appendVarintField(block, 17, uint64(options.Granularity))
	}
	if options.LatOffset != 0 {
		block = appendVarintField(block, 19, uint64(options.LatOffset))
	}
	if options.LonOffset != 0 {
		block = appendVarintField(block, 20, uint64(options.LonOffset))
	}
	return block, nil
}

func writeBlob(output io.Writer, kind string, message []byte, compress bool) error {
	var blob []byte
	if compress {
		var compressed bytes.Buffer
		writer := zlib.NewWriter(&compressed)
		writer.Write(message)
		writer.Close()
		blob = appendVarintField(blob, 2, uint64(len(message)))
		blob = appendBytes(blob, 3, compressed.Bytes())
	} else {
		blob = appendBytes(blob, 1, message)
	}

	var header []byte
	header = appendBytes(header, 1, []byte(kind))
	header = appendVarintField(header, 3, uint64(len(blob)))

	var prefix [4]byte
	binary.BigEndian.PutUint32(prefix[:], uint32(len(header)))
	for _, part := range [][]byte{prefix[:], header, blob} {
		if _, err := output.Write(part); err != nil {
			return err
		}
	}
	return nil
}

func appendTag(buffer []byte, number uint64, wire uint64) []byte {
	return binary.AppendUvarint(buffer, number<<3|wire)
}

func appendVarintField(buffer []byte, number uint64, value uint64) []byte {
	return binary.AppendUvarint(appendTag(buffer, number, 0), value)
}

func appendBytes(buffer []byte, number uint64, payload []byte) []byte {
	buffer = binary.AppendUvarint(appendTag(buffer, number, 2), uint64(len(payload)))
	return append(buffer, payload...)
}

// appendSint appends a zigzag-encoded signed varint.
func appendSint(buffer []byte, value int64) []byte {
	return binary.AppendUvarint(buffer, uint64(value<<1)^uint64(value>>63))
}
