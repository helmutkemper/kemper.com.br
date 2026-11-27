package nodestore

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"portfolio/internal/geo/idindex"
	"portfolio/internal/geo/tags"
)

const writeBufferSize = 1 << 20

// ErrWriterClosed is returned by Add after Close.
var ErrWriterClosed = errors.New("nodestore: writer is closed")

// column is one output file with its write buffer.
type column struct {
	file *os.File
	buf  *bufio.Writer
}

// Writer builds a node store in a single pass. Nodes must be added in
// strictly ascending id order, which is how sorted .osm.pbf files deliver
// them, so nothing is sorted or kept in memory.
type Writer struct {
	// Source is recorded in nodes.meta.json; set it before Close.
	Source string

	dirPath string
	index   *idindex.Writer

	coordColumn    column
	tagIndexColumn column
	tagDataColumn  column

	taggedCount   uint64
	tagDataOffset uint64

	scratch []byte
	closed  bool
	err     error // first failure; once set, the store is unusable
}

// Create starts a new store in dirPath, creating the directory if needed and
// replacing any store already there.
func Create(dirPath string) (*Writer, error) {
	if err := os.MkdirAll(dirPath, 0o755); err != nil {
		return nil, fmt.Errorf("nodestore: %w", err)
	}
	// Removing the old meta file first guarantees that a half-written store is
	// never mistaken for a complete one.
	if err := os.Remove(filepath.Join(dirPath, metaFileName)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("nodestore: %w", err)
	}

	w := &Writer{dirPath: dirPath}
	var err error
	w.index, err = idindex.Create(filepath.Join(dirPath, dirFileName), filepath.Join(dirPath, lowFileName))
	if err != nil {
		return nil, fmt.Errorf("nodestore: %w", err)
	}
	targets := []struct {
		column *column
		name   string
	}{
		{&w.coordColumn, coordFileName},
		{&w.tagIndexColumn, tagIndexFileName},
		{&w.tagDataColumn, tagDataFileName},
	}
	for _, target := range targets {
		file, err := os.Create(filepath.Join(dirPath, target.name))
		if err != nil {
			w.closeFiles(false)
			return nil, fmt.Errorf("nodestore: %w", err)
		}
		target.column.file = file
		target.column.buf = bufio.NewWriterSize(file, writeBufferSize)
	}
	return w, nil
}

// Add appends one node. Coordinates are degrees * 1e7. The tags slice is not
// retained.
func (w *Writer) Add(id int64, latE7, lonE7 int32, nodeTags []Tag) error {
	if w.closed {
		return ErrWriterClosed
	}
	if w.err != nil {
		return w.err
	}
	if err := w.add(id, latE7, lonE7, nodeTags); err != nil {
		w.err = err
		return err
	}
	return nil
}

func (w *Writer) add(id int64, latE7, lonE7 int32, nodeTags []Tag) error {
	if latE7 < -maxLatE7 || latE7 > maxLatE7 || lonE7 < -maxLonE7 || lonE7 > maxLonE7 {
		return fmt.Errorf("nodestore: node %d has coordinates out of range (%d, %d)", id, latE7, lonE7)
	}
	if err := w.index.Add(id); err != nil {
		return fmt.Errorf("nodestore: node %w", err)
	}

	w.scratch = binary.LittleEndian.AppendUint64(w.scratch[:0], packCoord(latE7, lonE7, len(nodeTags) > 0))
	if _, err := w.coordColumn.buf.Write(w.scratch); err != nil {
		return fmt.Errorf("nodestore: %w", err)
	}
	if len(nodeTags) > 0 {
		return w.writeTags(id, nodeTags)
	}
	return nil
}

// writeTags appends one tag record (see package tags) and its index entry.
func (w *Writer) writeTags(id int64, nodeTags []Tag) error {
	w.scratch = binary.LittleEndian.AppendUint64(w.scratch[:0], uint64(id))
	w.scratch = binary.LittleEndian.AppendUint64(w.scratch, w.tagDataOffset)
	if _, err := w.tagIndexColumn.buf.Write(w.scratch); err != nil {
		return fmt.Errorf("nodestore: %w", err)
	}

	w.scratch = tags.AppendRecord(w.scratch[:0], nodeTags)
	if _, err := w.tagDataColumn.buf.Write(w.scratch); err != nil {
		return fmt.Errorf("nodestore: %w", err)
	}
	w.tagDataOffset += uint64(len(w.scratch))
	w.taggedCount++
	return nil
}

// Count returns the number of nodes added so far.
func (w *Writer) Count() uint64 { return w.index.Count() }

// Close flushes every column and writes nodes.meta.json. The store can be
// opened only after Close returns nil.
func (w *Writer) Close() error {
	if w.closed {
		return w.err
	}
	w.closed = true

	if err := w.closeFiles(w.err == nil); err != nil && w.err == nil {
		w.err = err
	}
	if w.err != nil {
		return w.err
	}
	w.err = w.writeMeta()
	return w.err
}

// Abort closes the files without finishing the store. No meta file is
// written, so the directory cannot be opened as a store. Call it instead of
// Close when the input turned out to be incomplete or invalid.
func (w *Writer) Abort() {
	if w.closed {
		return
	}
	w.closed = true
	if w.err == nil {
		w.err = errors.New("nodestore: build aborted")
	}
	w.closeFiles(false)
}

// closeFiles closes every file, flushing them first when the build is being
// finished, and returns the first failure.
func (w *Writer) closeFiles(finish bool) error {
	var firstErr error
	if err := w.index.Close(finish); err != nil {
		firstErr = fmt.Errorf("nodestore: %w", err)
	}
	for _, col := range []*column{&w.coordColumn, &w.tagIndexColumn, &w.tagDataColumn} {
		if col.file == nil {
			continue
		}
		if finish {
			if err := col.buf.Flush(); err != nil && firstErr == nil {
				firstErr = fmt.Errorf("nodestore: %w", err)
			}
		}
		if err := col.file.Close(); err != nil && firstErr == nil {
			firstErr = fmt.Errorf("nodestore: %w", err)
		}
		col.file = nil
	}
	return firstErr
}

// writeMeta writes nodes.meta.json through a temporary file, so the meta file
// either exists completely or not at all.
func (w *Writer) writeMeta() error {
	info := meta{
		FormatVersion:   FormatVersion,
		BucketShift:     idindex.BucketShift,
		NodeCount:       w.index.Count(),
		TaggedNodeCount: w.taggedCount,
		BucketCount:     w.index.BucketCount(),
		MaxNodeID:       w.index.LastID(),
		TagDataSize:     w.tagDataOffset,
		Source:          w.Source,
		BuiltAt:         time.Now().UTC().Format(time.RFC3339),
	}
	encoded, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return fmt.Errorf("nodestore: %w", err)
	}
	finalPath := filepath.Join(w.dirPath, metaFileName)
	tempPath := finalPath + ".tmp"
	if err := os.WriteFile(tempPath, append(encoded, '\n'), 0o644); err != nil {
		return fmt.Errorf("nodestore: %w", err)
	}
	if err := os.Rename(tempPath, finalPath); err != nil {
		return fmt.Errorf("nodestore: %w", err)
	}
	return nil
}
