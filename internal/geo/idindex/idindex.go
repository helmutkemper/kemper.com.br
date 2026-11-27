// Package idindex maps OpenStreetMap ids to positions.
//
// A store keeps its objects in ascending id order; the position of an object
// is its rank in that order (0 for the smallest id). The index answers "at
// which position is id N?" without searching the whole set:
//
//	directory  one uint32 per 256-id bucket: position of the bucket's first id
//	low bytes  one byte per id: its low 8 bits
//
// A lookup computes the bucket from the id (id >> 8), reads two adjacent
// directory entries and scans at most 256 low bytes. The high bits of an id
// are implied by its bucket, so each id costs one byte plus its share of the
// directory, which takes 4 bytes per 256 ids of id space.
//
// Nodes, ways and relations each have their own id space and their own index.
// All integers are little-endian.
package idindex

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"sort"

	"portfolio/internal/geo/mmapfile"
)

const (
	bucketShift  = 8 // 256 ids per bucket; the remaining 8 bits are the low byte
	dirEntrySize = 4

	writeBufferSize = 1 << 20
)

// BucketShift is recorded in the meta files of the stores so that a reader
// built with another value refuses the files instead of misreading them.
const BucketShift = bucketShift

// ErrCorrupt is wrapped by every error caused by inconsistent index files.
var ErrCorrupt = errors.New("idindex: corrupt index")

// Writer builds an index in a single pass over ascending ids.
type Writer struct {
	dirFile *os.File
	lowFile *os.File
	dirBuf  *bufio.Writer
	lowBuf  *bufio.Writer

	count      uint64
	writtenDir uint64 // directory entries written so far (= next bucket to open)
	lastID     int64
	scratch    [dirEntrySize]byte
}

// Create starts a new index in the two given files, replacing them.
func Create(dirPath, lowPath string) (*Writer, error) {
	dirFile, err := os.Create(dirPath)
	if err != nil {
		return nil, err
	}
	lowFile, err := os.Create(lowPath)
	if err != nil {
		dirFile.Close()
		return nil, err
	}
	return &Writer{
		dirFile: dirFile,
		lowFile: lowFile,
		dirBuf:  bufio.NewWriterSize(dirFile, writeBufferSize),
		lowBuf:  bufio.NewWriterSize(lowFile, writeBufferSize),
		lastID:  -1,
	}, nil
}

// Add appends one id, which must be larger than every id added before. The
// id's position is the value Count returned just before the call.
func (w *Writer) Add(id int64) error {
	switch {
	case id < 0:
		return fmt.Errorf("negative id %d", id)
	case id <= w.lastID:
		return fmt.Errorf("id %d after %d: input must be sorted by id", id, w.lastID)
	case w.count >= math.MaxUint32:
		return errors.New("more than 2^32-1 ids; the directory uses 32-bit positions")
	}

	// Every bucket from the last one written up to this id's bucket starts at
	// the current position. Buckets skipped by a gap in the ids stay empty.
	bucket := uint64(id) >> bucketShift
	for w.writtenDir <= bucket {
		if err := w.writeDirEntry(); err != nil {
			return err
		}
	}
	if err := w.lowBuf.WriteByte(byte(id)); err != nil {
		return err
	}
	w.lastID = id
	w.count++
	return nil
}

// writeDirEntry records the current count as the start of the next bucket.
func (w *Writer) writeDirEntry() error {
	binary.LittleEndian.PutUint32(w.scratch[:], uint32(w.count))
	if _, err := w.dirBuf.Write(w.scratch[:]); err != nil {
		return err
	}
	w.writtenDir++
	return nil
}

// Count returns the number of ids added so far.
func (w *Writer) Count() uint64 { return w.count }

// LastID returns the largest id added so far, or -1 when there is none.
func (w *Writer) LastID() int64 { return w.lastID }

// BucketCount returns the number of buckets of the finished index. It is
// valid after Close and must be handed to Open together with Count.
func (w *Writer) BucketCount() uint64 {
	if w.writtenDir == 0 {
		return 0
	}
	return w.writtenDir - 1
}

// Close writes the final directory entry and closes both files. When finish
// is false the files are only closed: the caller is abandoning the build.
func (w *Writer) Close(finish bool) error {
	if w.dirFile == nil {
		return nil
	}
	var firstErr error
	if finish {
		firstErr = w.writeDirEntry() // the end of the last bucket
		for _, buffer := range []*bufio.Writer{w.dirBuf, w.lowBuf} {
			if err := buffer.Flush(); err != nil && firstErr == nil {
				firstErr = err
			}
		}
	}
	for _, file := range []*os.File{w.dirFile, w.lowFile} {
		if err := file.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	w.dirFile, w.lowFile = nil, nil
	return firstErr
}

// Index is a read-only, memory-mapped id index. It is safe for concurrent
// use; Close must not be called while lookups are running.
type Index struct {
	dir         []byte
	low         []byte
	bucketCount uint64
	files       []*mmapfile.File
}

// Open maps an index written by Writer. The counts come from the Writer and
// are checked against the size of the files.
func Open(dirPath, lowPath string, count, bucketCount uint64) (*Index, error) {
	index := &Index{bucketCount: bucketCount}
	columns := []struct {
		target   *[]byte
		path     string
		wantSize uint64
	}{
		{&index.dir, dirPath, (bucketCount + 1) * dirEntrySize},
		{&index.low, lowPath, count},
	}
	for _, column := range columns {
		file, err := mmapfile.Open(column.path)
		if err != nil {
			index.Close()
			return nil, err
		}
		index.files = append(index.files, file)
		if uint64(len(file.Data())) != column.wantSize {
			index.Close()
			return nil, fmt.Errorf("%w: %s has %d bytes, expected %d", ErrCorrupt, column.path, len(file.Data()), column.wantSize)
		}
		file.AdviseRandom()
		*column.target = file.Data()
	}
	return index, nil
}

// Close unmaps the files.
func (x *Index) Close() error {
	var firstErr error
	for _, file := range x.files {
		if err := file.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	x.files = nil
	x.dir, x.low, x.bucketCount = nil, nil, 0
	return firstErr
}

// Len returns the number of ids in the index.
func (x *Index) Len() int { return len(x.low) }

// Find returns the position of id.
//
// It reads two adjacent directory entries and scans the low bytes of one
// bucket (at most 256 bytes), whatever the size of the index. It does not
// allocate.
func (x *Index) Find(id int64) (int, bool) {
	bucket := uint64(id) >> bucketShift // a negative id becomes a huge bucket and is rejected below
	if bucket >= x.bucketCount {
		return 0, false
	}
	entry := x.dir[bucket*dirEntrySize:]
	start := uint64(binary.LittleEndian.Uint32(entry))
	end := uint64(binary.LittleEndian.Uint32(entry[dirEntrySize:]))
	if start >= end || end > uint64(len(x.low)) {
		return 0, false
	}
	offset := bytes.IndexByte(x.low[start:end], byte(id))
	if offset < 0 {
		return 0, false
	}
	return int(start) + offset, true
}

// At returns the id stored at position (0 <= position < Len). Unlike Find, At
// has to locate the bucket with a binary search over the directory, so it is
// meant for scans, sampling and tools rather than for the hot path.
func (x *Index) At(position int) (int64, bool) {
	if position < 0 || position >= len(x.low) {
		return 0, false
	}
	// The bucket holding the position is the first one whose end lies beyond it.
	bucket := sort.Search(int(x.bucketCount), func(b int) bool {
		return int(binary.LittleEndian.Uint32(x.dir[(b+1)*dirEntrySize:])) > position
	})
	return int64(bucket)<<bucketShift | int64(x.low[position]), true
}

// Each calls visit with every position and id in ascending order until visit
// returns false. It walks the directory once, front to back, so a full scan
// costs no searches.
func (x *Index) Each(visit func(position int, id int64) bool) {
	start := uint64(0)
	for bucket := uint64(0); bucket < x.bucketCount; bucket++ {
		end := uint64(binary.LittleEndian.Uint32(x.dir[(bucket+1)*dirEntrySize:]))
		if end > uint64(len(x.low)) {
			return // corrupt directory; Verify reports the details
		}
		for position := start; position < end; position++ {
			if !visit(int(position), int64(bucket<<bucketShift|uint64(x.low[position]))) {
				return
			}
		}
		start = end
	}
}

// Verify reads the whole index and checks every invariant the lookups rely
// on. It is a structural check, not a checksum: a damaged low byte that keeps
// its bucket in ascending order goes unnoticed. It touches every page, so it
// is meant for build pipelines and tests.
func (x *Index) Verify() error {
	count := uint64(len(x.low))
	previous := uint64(0)
	for bucket := uint64(0); bucket <= x.bucketCount; bucket++ {
		position := uint64(binary.LittleEndian.Uint32(x.dir[bucket*dirEntrySize:]))
		switch {
		case bucket == 0 && position != 0:
			return fmt.Errorf("%w: directory does not start at zero", ErrCorrupt)
		case position < previous:
			return fmt.Errorf("%w: directory decreases at bucket %d", ErrCorrupt, bucket)
		case position > count:
			return fmt.Errorf("%w: directory points past the last id at bucket %d", ErrCorrupt, bucket)
		case position-previous > 1<<bucketShift:
			return fmt.Errorf("%w: bucket %d holds %d ids", ErrCorrupt, bucket-1, position-previous)
		}
		// Inside a bucket the low bytes must be strictly ascending.
		for i := previous + 1; i < position; i++ {
			if x.low[i] <= x.low[i-1] {
				return fmt.Errorf("%w: ids out of order in bucket %d", ErrCorrupt, bucket-1)
			}
		}
		previous = position
	}
	if previous != count {
		return fmt.Errorf("%w: directory ends at %d, index has %d ids", ErrCorrupt, previous, count)
	}
	return nil
}
