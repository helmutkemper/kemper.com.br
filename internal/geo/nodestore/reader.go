package nodestore

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"portfolio/internal/geo/idindex"
	"portfolio/internal/geo/mmapfile"
	"portfolio/internal/geo/tags"
)

// ErrCorrupt is wrapped by every error caused by inconsistent store files.
var ErrCorrupt = errors.New("nodestore: corrupt store")

// Store is a read-only node store. It is safe for concurrent use by any
// number of goroutines. Close must not be called while lookups are running.
type Store struct {
	info  meta
	index *idindex.Index

	coord    []byte
	tagIndex []byte
	tagData  []byte

	files []*mmapfile.File
}

// Open maps the store found in dirPath. It reads only the small meta file;
// everything else is paged in by the operating system as lookups touch it.
func Open(dirPath string) (*Store, error) {
	encoded, err := os.ReadFile(filepath.Join(dirPath, metaFileName))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("nodestore: %s not found in %s: the store was never built or its build did not finish", metaFileName, dirPath)
		}
		return nil, fmt.Errorf("nodestore: %w", err)
	}
	var info meta
	if err := json.Unmarshal(encoded, &info); err != nil {
		return nil, fmt.Errorf("%w: %s: %v", ErrCorrupt, metaFileName, err)
	}
	if info.FormatVersion != FormatVersion {
		return nil, fmt.Errorf("nodestore: format version %d is not supported (this build reads version %d)", info.FormatVersion, FormatVersion)
	}
	if info.BucketShift != idindex.BucketShift {
		return nil, fmt.Errorf("nodestore: bucket shift %d is not supported (this build uses %d)", info.BucketShift, idindex.BucketShift)
	}

	store := &Store{info: info}
	store.index, err = idindex.Open(filepath.Join(dirPath, dirFileName), filepath.Join(dirPath, lowFileName), info.NodeCount, info.BucketCount)
	if err != nil {
		if errors.Is(err, idindex.ErrCorrupt) {
			return nil, fmt.Errorf("%w: %v", ErrCorrupt, err)
		}
		return nil, fmt.Errorf("nodestore: %w", err)
	}
	columns := []struct {
		target   *[]byte
		name     string
		wantSize uint64
		random   bool
	}{
		{&store.coord, coordFileName, info.NodeCount * coordEntrySize, true},
		{&store.tagIndex, tagIndexFileName, info.TaggedNodeCount * tagIndexEntrySize, true},
		{&store.tagData, tagDataFileName, info.TagDataSize, false},
	}
	for _, col := range columns {
		file, err := mmapfile.Open(filepath.Join(dirPath, col.name))
		if err != nil {
			store.Close()
			return nil, fmt.Errorf("nodestore: %w", err)
		}
		store.files = append(store.files, file)
		if uint64(len(file.Data())) != col.wantSize {
			store.Close()
			return nil, fmt.Errorf("%w: %s has %d bytes, meta expects %d", ErrCorrupt, col.name, len(file.Data()), col.wantSize)
		}
		if col.random {
			file.AdviseRandom()
		}
		*col.target = file.Data()
	}
	return store, nil
}

// Close unmaps every file. The store and any data obtained from it must not
// be used afterwards.
func (s *Store) Close() error {
	var firstErr error
	if s.index != nil {
		firstErr = s.index.Close()
	}
	for _, file := range s.files {
		if err := file.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	s.files = nil
	s.coord, s.tagIndex, s.tagData = nil, nil, nil
	return firstErr
}

// Len returns the number of nodes in the store.
func (s *Store) Len() int { return s.index.Len() }

// TaggedLen returns the number of nodes that have at least one tag.
func (s *Store) TaggedLen() int { return len(s.tagIndex) / tagIndexEntrySize }

// MaxID returns the largest node id in the store, or -1 when it is empty.
func (s *Store) MaxID() int64 { return s.info.MaxNodeID }

// Source returns the description recorded when the store was built.
func (s *Store) Source() string { return s.info.Source }

// BuiltAt returns the time recorded when the store was built, in RFC 3339
// form. Indexes built from the store keep it to recognise a rebuild.
func (s *Store) BuiltAt() string { return s.info.BuiltAt }

// Find returns the node with the given id.
//
// The id index gives the node's position after reading two directory entries
// and at most 256 low bytes; the coordinate is then read at that position.
// Three memory locations, whatever the size of the store, and no allocation.
func (s *Store) Find(id int64) (Node, bool) {
	position, found := s.index.Find(id)
	if !found {
		return Node{}, false
	}
	latE7, lonE7, hasTags := unpackCoord(binary.LittleEndian.Uint64(s.coord[position*coordEntrySize:]))
	return Node{ID: id, LatE7: latE7, LonE7: lonE7, HasTags: hasTags}, true
}

// At returns the node stored at the given position (0 <= position < Len).
// Positions follow ascending id order. Unlike Find, At has to recover the id
// with a binary search over the directory, so it is meant for scans, sampling
// and tools rather than for the hot path.
func (s *Store) At(position int) (Node, bool) {
	id, ok := s.index.At(position)
	if !ok {
		return Node{}, false
	}
	latE7, lonE7, hasTags := unpackCoord(binary.LittleEndian.Uint64(s.coord[position*coordEntrySize:]))
	return Node{ID: id, LatE7: latE7, LonE7: lonE7, HasTags: hasTags}, true
}

// Each calls visit for every node in ascending id order until visit returns
// false. The id index and the coordinates are read front to back, with no
// searches, which makes a full scan the cheapest way to answer a question
// about every node, such as which ones fall inside an area.
func (s *Store) Each(visit func(node Node) bool) {
	s.index.Each(func(position int, id int64) bool {
		latE7, lonE7, hasTags := unpackCoord(binary.LittleEndian.Uint64(s.coord[position*coordEntrySize:]))
		return visit(Node{ID: id, LatE7: latE7, LonE7: lonE7, HasTags: hasTags})
	})
}

// Tags returns the tags of the node with the given id, or nil when the node
// has none or does not exist. When the caller already holds the Node, checking
// Node.HasTags first avoids the search for the 98% of nodes without tags.
//
// The tag index is sorted by id and searched with a binary search.
func (s *Store) Tags(id int64) ([]Tag, error) {
	count := s.TaggedLen()
	index := sort.Search(count, func(i int) bool {
		return int64(binary.LittleEndian.Uint64(s.tagIndex[i*tagIndexEntrySize:])) >= id
	})
	if index == count || int64(binary.LittleEndian.Uint64(s.tagIndex[index*tagIndexEntrySize:])) != id {
		return nil, nil
	}
	offset := binary.LittleEndian.Uint64(s.tagIndex[index*tagIndexEntrySize+8:])
	nodeTags, _, err := s.decodeTags(offset, nil)
	return nodeTags, err
}

// EachTagged calls visit for every tagged node in ascending id order until
// visit returns false. The tags slice is reused between calls; copy it to
// keep it. Both files are read front to back, which suits building secondary
// indexes (by key, by name, by area) without going back to the .osm.pbf.
func (s *Store) EachTagged(visit func(id int64, nodeTags []Tag) bool) error {
	var nodeTags []Tag
	for i, count := 0, s.TaggedLen(); i < count; i++ {
		entry := s.tagIndex[i*tagIndexEntrySize:]
		id := int64(binary.LittleEndian.Uint64(entry))
		var err error
		nodeTags, _, err = s.decodeTags(binary.LittleEndian.Uint64(entry[8:]), nodeTags[:0])
		if err != nil {
			return fmt.Errorf("node %d: %w", id, err)
		}
		if !visit(id, nodeTags) {
			return nil
		}
	}
	return nil
}

// decodeTags decodes the tag record starting at offset, appending to dst, and
// returns the offset just past the record.
func (s *Store) decodeTags(offset uint64, dst []Tag) ([]Tag, uint64, error) {
	if offset >= uint64(len(s.tagData)) {
		return nil, 0, fmt.Errorf("%w: tag offset %d beyond %d bytes of tag data", ErrCorrupt, offset, len(s.tagData))
	}
	decoded, size, err := tags.DecodeRecord(s.tagData[offset:], dst)
	if err != nil {
		return nil, 0, fmt.Errorf("%w: bad tag record at offset %d", ErrCorrupt, offset)
	}
	return decoded, offset + uint64(size), nil
}

// Verify reads the whole store and checks every invariant the lookups rely
// on: ordering, offsets, record framing, sizes. It is a structural check, not
// a checksum: a damaged byte that still forms valid data (one digit of a
// coordinate, say) goes unnoticed. It touches every page, so it is meant for
// build pipelines and tests, not for server start-up.
func (s *Store) Verify() error {
	if err := s.index.Verify(); err != nil {
		return fmt.Errorf("%w: %v", ErrCorrupt, err)
	}

	// The has-tags flags must agree with the tag index.
	flagged := 0
	for position, count := 0, s.Len(); position < count; position++ {
		if binary.LittleEndian.Uint64(s.coord[position*coordEntrySize:])&hasTagsBit != 0 {
			flagged++
		}
	}
	if flagged != s.TaggedLen() {
		return fmt.Errorf("%w: %d nodes flagged as tagged, tag index has %d entries", ErrCorrupt, flagged, s.TaggedLen())
	}

	// Tag index: ids ascending, every id present and flagged, records
	// contiguous and covering the whole tag file.
	lastID := int64(-1)
	expectedOffset := uint64(0)
	for i, count := 0, s.TaggedLen(); i < count; i++ {
		entry := s.tagIndex[i*tagIndexEntrySize:]
		id := int64(binary.LittleEndian.Uint64(entry))
		offset := binary.LittleEndian.Uint64(entry[8:])
		if id <= lastID {
			return fmt.Errorf("%w: tag index out of order at entry %d", ErrCorrupt, i)
		}
		if offset != expectedOffset {
			return fmt.Errorf("%w: tag record of node %d starts at %d, expected %d", ErrCorrupt, id, offset, expectedOffset)
		}
		node, found := s.Find(id)
		if !found || !node.HasTags {
			return fmt.Errorf("%w: tag index refers to node %d, which is missing or not flagged", ErrCorrupt, id)
		}
		_, next, err := s.decodeTags(offset, nil)
		if err != nil {
			return err
		}
		lastID, expectedOffset = id, next
	}
	if expectedOffset != uint64(len(s.tagData)) {
		return fmt.Errorf("%w: tag data has %d trailing bytes", ErrCorrupt, uint64(len(s.tagData))-expectedOffset)
	}
	return nil
}
