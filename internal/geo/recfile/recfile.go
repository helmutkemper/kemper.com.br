// Package recfile stores variable-length records, one per object, in files
// that are memory-mapped at run time.
//
// A store that keeps its objects in a fixed order (ascending id) writes one
// record per object to each of its record files, called streams here: a way
// store has a geometry stream and a tag stream. Every record is its body
// preceded by the body's length as a uvarint.
//
// One shared offset file says where the records are. It holds, for every 8th
// object, the offset of that object's record in each stream (one uint64 per
// stream, little-endian). To reach any other object a reader jumps to the
// start of its group and skips at most 7 records, each skip reading one
// length. That keeps the offset file 8 times smaller than one entry per
// object, for a skip that stays inside one or two memory pages.
package recfile

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"os"

	"portfolio/internal/geo/mmapfile"
)

const (
	// GroupSize is the number of objects per entry of the offset file. Stores
	// record it in their meta file so that a reader built with another value
	// refuses the files instead of misreading them.
	GroupSize = 8

	writeBufferSize = 1 << 20
)

// ErrCorrupt is wrapped by every error caused by inconsistent record files.
var ErrCorrupt = errors.New("recfile: corrupt record file")

// column is one output file with its write buffer.
type column struct {
	file *os.File
	buf  *bufio.Writer
}

// Writer appends records to a set of parallel streams.
type Writer struct {
	offsets column
	streams []column
	sizes   []uint64 // bytes written to each stream so far
	count   uint64
	scratch []byte
}

// Create starts a new set of record files, replacing the files given.
func Create(offsetPath string, streamPaths ...string) (*Writer, error) {
	w := &Writer{streams: make([]column, len(streamPaths)), sizes: make([]uint64, len(streamPaths))}
	open := func(target *column, path string) error {
		file, err := os.Create(path)
		if err != nil {
			return err
		}
		target.file = file
		target.buf = bufio.NewWriterSize(file, writeBufferSize)
		return nil
	}
	if err := open(&w.offsets, offsetPath); err != nil {
		return nil, err
	}
	for i, path := range streamPaths {
		if err := open(&w.streams[i], path); err != nil {
			w.Close(false)
			return nil, err
		}
	}
	return w, nil
}

// Add appends the records of one object: bodies[i] goes to stream i. The
// slices are not retained.
func (w *Writer) Add(bodies ...[]byte) error {
	if len(bodies) != len(w.streams) {
		return fmt.Errorf("recfile: %d bodies for %d streams", len(bodies), len(w.streams))
	}
	if w.count%GroupSize == 0 {
		w.scratch = w.scratch[:0]
		for _, size := range w.sizes {
			w.scratch = binary.LittleEndian.AppendUint64(w.scratch, size)
		}
		if _, err := w.offsets.buf.Write(w.scratch); err != nil {
			return err
		}
	}
	for i, body := range bodies {
		w.scratch = binary.AppendUvarint(w.scratch[:0], uint64(len(body)))
		if _, err := w.streams[i].buf.Write(w.scratch); err != nil {
			return err
		}
		if _, err := w.streams[i].buf.Write(body); err != nil {
			return err
		}
		w.sizes[i] += uint64(len(w.scratch) + len(body))
	}
	w.count++
	return nil
}

// Count returns the number of objects added so far.
func (w *Writer) Count() uint64 { return w.count }

// Size returns the number of bytes written to the given stream so far. After
// Close it is the size of the stream's file, which Open needs.
func (w *Writer) Size(stream int) uint64 { return w.sizes[stream] }

// Close flushes and closes every file. When finish is false the files are
// only closed: the caller is abandoning the build.
func (w *Writer) Close(finish bool) error {
	var firstErr error
	for _, col := range append([]column{w.offsets}, w.streams...) {
		if col.file == nil {
			continue
		}
		if finish {
			if err := col.buf.Flush(); err != nil && firstErr == nil {
				firstErr = err
			}
		}
		if err := col.file.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	w.offsets.file = nil
	for i := range w.streams {
		w.streams[i].file = nil
	}
	return firstErr
}

// File is a read-only, memory-mapped set of record streams. It is safe for
// concurrent use; Close must not be called while reads are running.
type File struct {
	offsets []byte
	streams [][]byte
	count   int
	files   []*mmapfile.File
}

// Open maps record files written by Writer. The count and the stream sizes
// come from the Writer and are checked against the files.
func Open(offsetPath string, count uint64, streamPaths []string, streamSizes []uint64) (*File, error) {
	if len(streamPaths) != len(streamSizes) {
		return nil, errors.New("recfile: one size is needed for each stream")
	}
	f := &File{count: int(count), streams: make([][]byte, len(streamPaths))}
	groupCount := (count + GroupSize - 1) / GroupSize
	mapOne := func(path string, wantSize uint64) ([]byte, error) {
		file, err := mmapfile.Open(path)
		if err != nil {
			return nil, err
		}
		f.files = append(f.files, file)
		if uint64(len(file.Data())) != wantSize {
			return nil, fmt.Errorf("%w: %s has %d bytes, expected %d", ErrCorrupt, path, len(file.Data()), wantSize)
		}
		file.AdviseRandom()
		return file.Data(), nil
	}

	var err error
	if f.offsets, err = mapOne(offsetPath, groupCount*uint64(8*len(streamPaths))); err != nil {
		f.Close()
		return nil, err
	}
	for i, path := range streamPaths {
		if f.streams[i], err = mapOne(path, streamSizes[i]); err != nil {
			f.Close()
			return nil, err
		}
	}
	return f, nil
}

// Close unmaps the files. Records obtained from the File must not be used
// afterwards.
func (f *File) Close() error {
	var firstErr error
	for _, file := range f.files {
		if err := file.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	f.files, f.offsets, f.streams, f.count = nil, nil, nil, 0
	return firstErr
}

// Len returns the number of objects.
func (f *File) Len() int { return f.count }

// Record returns the body of the record of the object at position in the
// given stream. The slice aliases the mapped file.
func (f *File) Record(stream, position int) ([]byte, error) {
	if position < 0 || position >= f.count {
		return nil, fmt.Errorf("recfile: position %d outside 0..%d", position, f.count-1)
	}
	entry := f.offsets[(position/GroupSize*len(f.streams)+stream)*8:]
	body, _, err := next(f.streams[stream], binary.LittleEndian.Uint64(entry), position%GroupSize)
	return body, err
}

// next returns the body of the record found after skipping `skip` records
// from offset, and the offset just past it. Each record starts with the
// length of its body, so a skip reads one number and jumps.
func next(data []byte, offset uint64, skip int) ([]byte, uint64, error) {
	for {
		if offset >= uint64(len(data)) {
			return nil, 0, fmt.Errorf("%w: record starts past the end of the file", ErrCorrupt)
		}
		length, size := binary.Uvarint(data[offset:])
		if size <= 0 || length > uint64(len(data))-offset-uint64(size) {
			return nil, 0, fmt.Errorf("%w: record runs past the end of the file", ErrCorrupt)
		}
		start := offset + uint64(size)
		if skip == 0 {
			return data[start : start+length], start + length, nil
		}
		offset = start + length
		skip--
	}
}

// Cursor reads the records of every object front to back, which costs no
// skips and suits full scans.
type Cursor struct {
	file     *File
	position int
	offsets  []uint64
	bodies   [][]byte
}

// Cursor returns a cursor placed before the first object.
func (f *File) Cursor() *Cursor {
	return &Cursor{file: f, offsets: make([]uint64, len(f.streams)), bodies: make([][]byte, len(f.streams))}
}

// Next returns the record bodies of the next object, one per stream. The
// outer slice is reused by the following call. After the last object it
// returns nil, nil.
func (c *Cursor) Next() ([][]byte, error) {
	if c.position >= c.file.count {
		return nil, nil
	}
	for stream, data := range c.file.streams {
		body, after, err := next(data, c.offsets[stream], 0)
		if err != nil {
			return nil, fmt.Errorf("%w (object %d, stream %d)", err, c.position, stream)
		}
		c.bodies[stream] = body
		c.offsets[stream] = after
	}
	c.position++
	return c.bodies, nil
}

// Verify walks every stream front to back and checks that every record is
// well framed, that every group starts where the offset file says, and that
// each file ends exactly after its last record. It does not look inside the
// record bodies; that is up to the store that owns them.
func (f *File) Verify() error {
	cursor := f.Cursor()
	for position := 0; position < f.count; position++ {
		if position%GroupSize == 0 {
			for stream := range f.streams {
				want := binary.LittleEndian.Uint64(f.offsets[(position/GroupSize*len(f.streams)+stream)*8:])
				if want != cursor.offsets[stream] {
					return fmt.Errorf("%w: group %d of stream %d starts at %d, the offset file says %d",
						ErrCorrupt, position/GroupSize, stream, cursor.offsets[stream], want)
				}
			}
		}
		if _, err := cursor.Next(); err != nil {
			return err
		}
	}
	for stream, data := range f.streams {
		if cursor.offsets[stream] != uint64(len(data)) {
			return fmt.Errorf("%w: stream %d has %d trailing bytes", ErrCorrupt, stream, uint64(len(data))-cursor.offsets[stream])
		}
	}
	return nil
}
