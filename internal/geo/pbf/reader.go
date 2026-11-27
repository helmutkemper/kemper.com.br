// Package pbf reads the nodes, ways and relations of OpenStreetMap .osm.pbf
// files.
//
// It is a small decoder written for one job: streaming the entities of a
// file, in file order, as fast as the machine allows and without keeping the
// file in memory. Blocks are decompressed and decoded by a pool of workers
// while a single goroutine hands the entities to the caller in their
// original order. Only the standard library is used.
//
// File layout, for reference:
//
//	file      = block, block, ...
//	block     = uint32 big-endian (BlobHeader size) + BlobHeader + Blob
//	Blob      = raw bytes | zlib-compressed bytes
//	first Blob  -> HeaderBlock    (features the reader must understand)
//	other Blobs -> PrimitiveBlock (string table + groups of nodes, ways or relations)
//
// Inside a PrimitiveBlock, nodes are stored as columns (ids, latitudes,
// longitudes) of delta-coded varints, ways carry a delta-coded list of node
// ids, relations carry parallel lists of member ids, types and roles, and
// tags are indexes into the block's string table.
package pbf

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"runtime"
	"sync"
)

// Tag is one key/value pair. Both slices alias a buffer that is reused: they
// are valid only until the function that received them returns.
type Tag struct {
	Key   []byte
	Value []byte
}

// Node is one decoded node. The struct and its Tags are reused between
// calls; copy what must outlive the call.
type Node struct {
	ID    int64
	LatE7 int32 // latitude in degrees * 1e7
	LonE7 int32 // longitude in degrees * 1e7
	Tags  []Tag
}

// Way is one decoded way. The struct, its Refs and its Tags are reused
// between calls; copy what must outlive the call.
type Way struct {
	ID   int64
	Refs []int64 // ids of the way's nodes, in order
	Tags []Tag
}

// MemberType says what kind of object a relation member is.
type MemberType uint8

// The values match the ones used in the file format.
const (
	MemberNode MemberType = iota
	MemberWay
	MemberRelation
)

// Member is one member of a relation. Role aliases a buffer that is reused:
// it is valid only until the function that received it returns.
type Member struct {
	Type MemberType
	ID   int64
	Role []byte
}

// Relation is one decoded relation. The struct, its Members and its Tags are
// reused between calls; copy what must outlive the call.
type Relation struct {
	ID      int64
	Members []Member
	Tags    []Tag
}

// NodeFunc receives every node in file order. Returning an error stops the
// read and is returned to the caller.
type NodeFunc func(node *Node) error

// WayFunc receives every way in file order. Returning an error stops the
// read and is returned to the caller.
type WayFunc func(way *Way) error

// RelationFunc receives every relation in file order. Returning an error
// stops the read and is returned to the caller.
type RelationFunc func(relation *Relation) error

// Visitor holds the functions that receive the entities. A nil function
// means that kind of entity is skipped without being decoded.
type Visitor struct {
	Node     NodeFunc
	Way      WayFunc
	Relation RelationFunc
}

// Options tunes Read. The zero value is ready to use.
type Options struct {
	// Workers is the number of goroutines that decompress and decode blocks.
	// Zero means one per CPU.
	Workers int
}

// Stats describes a finished read.
type Stats struct {
	Header       *Header
	Blocks       int    // data blocks decoded
	Nodes        uint64 // nodes delivered
	TaggedNodes  uint64 // nodes with at least one tag
	Ways         uint64 // ways delivered
	Relations    uint64 // relations delivered
	StoppedEarly bool   // the rest of a sorted file held nothing the visitor wanted and was not read
}

// job carries one data block through the pipeline.
type job struct {
	blob  []byte // serialized Blob as read from the file
	raw   []byte // decompression buffer
	block block  // decoded entities
	err   error
	done  chan struct{} // closed by the worker when block and err are set
}

// ReadNodes decodes the .osm.pbf stream and calls visit for every node, in
// file order. It is Read with a visitor that only wants nodes.
func ReadNodes(ctx context.Context, input io.Reader, options Options, visit NodeFunc) (Stats, error) {
	return Read(ctx, input, options, Visitor{Node: visit})
}

// Read decodes the .osm.pbf stream and hands its entities to the visitor in
// file order; within one block, nodes are delivered before ways and ways
// before relations.
//
// When the header declares the file sorted by type then id, reading stops at
// the first block holding a later kind of entity than the visitor wants:
// nothing the visitor wants can follow it.
func Read(ctx context.Context, input io.Reader, options Options, visitor Visitor) (Stats, error) {
	var stats Stats
	var want, lastWanted entityKind
	if visitor.Node != nil {
		want |= kindNode
		lastWanted = kindNode
	}
	if visitor.Way != nil {
		want |= kindWay
		lastWanted = kindWay
	}
	if visitor.Relation != nil {
		want |= kindRelation
		lastWanted = kindRelation
	}
	if want == 0 {
		return stats, errors.New("pbf: the visitor has no functions")
	}

	workers := options.Workers
	if workers <= 0 {
		workers = runtime.GOMAXPROCS(0)
	}
	reader := bufio.NewReaderSize(input, 1<<20)

	var headerInflater inflater
	kind, blob, err := readBlob(reader, nil)
	if err != nil {
		if err == io.EOF {
			return stats, errors.New("pbf: empty input")
		}
		return stats, err
	}
	if kind != blobHeader {
		return stats, errors.New("pbf: file does not start with an OSMHeader block")
	}
	headerBytes, _, err := headerInflater.open(blob, nil)
	if err != nil {
		return stats, err
	}
	if stats.Header, err = parseHeader(headerBytes); err != nil {
		return stats, err
	}
	sorted := stats.Header.SortedByTypeThenID()

	parent := ctx
	ctx, cancel := context.WithCancel(parent)
	defer cancel()

	// The reader goroutine queues every job twice: on ordered, which the
	// caller's goroutine drains in file order, and on pending, from which the
	// workers take whatever comes next. Both queues are bounded, so a slow
	// consumer slows the reader down instead of filling memory.
	pending := make(chan *job, workers)
	ordered := make(chan *job, workers*2)
	recycled := sync.Pool{New: func() any { return new(job) }}
	var readErr error
	var background sync.WaitGroup

	background.Add(1)
	go func() {
		defer background.Done()
		defer close(pending)
		defer close(ordered)
		for {
			next := recycled.Get().(*job)
			kind, blob, err := readBlob(reader, next.blob[:0])
			if err != nil {
				if err != io.EOF {
					readErr = err
				}
				return
			}
			next.blob = blob
			if kind != blobData {
				recycled.Put(next) // unknown block types are skipped, as the format requires
				continue
			}
			next.err = nil
			next.done = make(chan struct{})
			select {
			case ordered <- next:
			case <-ctx.Done():
				return
			}
			select {
			case pending <- next:
			case <-ctx.Done():
				return
			}
		}
	}()

	for i := 0; i < workers; i++ {
		background.Add(1)
		go func() {
			defer background.Done()
			var unzip inflater
			for next := range pending {
				var message []byte
				message, next.raw, next.err = unzip.open(next.blob, next.raw)
				if next.err == nil {
					next.err = next.block.decode(message, want)
				}
				close(next.done)
			}
		}()
	}

	var node Node
	var way Way
	var relation Relation
	var resultErr error // a decoding failure or a cancelled context
	var visitErr error  // returned by the caller's function; passed on untouched
consume:
	for next := range ordered {
		select {
		case <-next.done:
		case <-ctx.Done():
			resultErr = ctx.Err()
			break consume
		}
		if next.err != nil {
			resultErr = next.err
			break
		}
		stats.Blocks++
		decoded := &next.block
		if len(decoded.nodeIDs) > 0 {
			if visitErr = decoded.emitNodes(&node, visitor.Node); visitErr != nil {
				break
			}
			stats.Nodes += uint64(len(decoded.nodeIDs))
			stats.TaggedNodes += decoded.taggedNodeCount()
		}
		if len(decoded.wayIDs) > 0 {
			if visitErr = decoded.emitWays(&way, visitor.Way); visitErr != nil {
				break
			}
			stats.Ways += uint64(len(decoded.wayIDs))
		}
		if len(decoded.relIDs) > 0 {
			if visitErr = decoded.emitRelations(&relation, visitor.Relation); visitErr != nil {
				break
			}
			stats.Relations += uint64(len(decoded.relIDs))
		}
		if sorted && decoded.present.after(lastWanted) {
			stats.StoppedEarly = true
			break
		}
		recycled.Put(next)
	}

	// Stop the reader and the workers, then wait for them: after Read returns
	// nothing may still be reading from input.
	cancel()
	background.Wait()

	switch {
	case visitErr != nil:
		return stats, visitErr
	case resultErr == nil && parent.Err() != nil:
		resultErr = parent.Err()
	case resultErr == nil && !stats.StoppedEarly:
		resultErr = readErr
	}
	if resultErr != nil {
		return stats, fmt.Errorf("%w (after %d nodes, %d ways and %d relations)", resultErr, stats.Nodes, stats.Ways, stats.Relations)
	}
	return stats, nil
}
