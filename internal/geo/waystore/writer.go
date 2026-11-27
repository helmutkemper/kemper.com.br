package waystore

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"portfolio/internal/geo/idindex"
	"portfolio/internal/geo/recfile"
	"portfolio/internal/geo/tags"
)

// ErrWriterClosed is returned by Add after Close.
var ErrWriterClosed = errors.New("waystore: writer is closed")

// Writer builds a way store in a single pass. Ways must be added in strictly
// ascending id order, which is how sorted .osm.pbf files deliver them.
type Writer struct {
	// Source is recorded in ways.meta.json; set it before Close.
	Source string

	dirPath string
	index   *idindex.Writer
	records *recfile.Writer

	pointCount uint64

	geomBody []byte // scratch
	tagsBody []byte // scratch
	closed   bool
	err      error // first failure; once set, the store is unusable
}

// Create starts a new store in dirPath, creating the directory if needed and
// replacing any way store already there.
func Create(dirPath string) (*Writer, error) {
	if err := os.MkdirAll(dirPath, 0o755); err != nil {
		return nil, fmt.Errorf("waystore: %w", err)
	}
	// Removing the old meta file first guarantees that a half-written store is
	// never mistaken for a complete one.
	if err := Invalidate(dirPath); err != nil {
		return nil, err
	}

	w := &Writer{dirPath: dirPath}
	var err error
	w.index, err = idindex.Create(filepath.Join(dirPath, dirFileName), filepath.Join(dirPath, lowFileName))
	if err != nil {
		return nil, fmt.Errorf("waystore: %w", err)
	}
	w.records, err = recfile.Create(filepath.Join(dirPath, offsetFileName),
		filepath.Join(dirPath, geomFileName), filepath.Join(dirPath, tagsFileName))
	if err != nil {
		w.index.Close(false)
		return nil, fmt.Errorf("waystore: %w", err)
	}
	return w, nil
}

// Invalidate removes the meta file of the way store in dirPath, if there is
// one, so that the store can no longer be opened. A build that replaces the
// node store calls it first: ways built from the old nodes must not outlive
// them.
func Invalidate(dirPath string) error {
	if err := os.Remove(filepath.Join(dirPath, metaFileName)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("waystore: %w", err)
	}
	return nil
}

// Add appends one way. For a closed way, pass closed = true and the points
// without the repeated last one. Neither slice is retained.
func (w *Writer) Add(id int64, closed bool, points []Point, wayTags []Tag) error {
	if w.closed {
		return ErrWriterClosed
	}
	if w.err != nil {
		return w.err
	}
	if err := w.add(id, closed, points, wayTags); err != nil {
		w.err = err
		return err
	}
	return nil
}

func (w *Writer) add(id int64, closed bool, points []Point, wayTags []Tag) error {
	for _, point := range points {
		if point.LatE7 < -maxLatE7 || point.LatE7 > maxLatE7 || point.LonE7 < -maxLonE7 || point.LonE7 > maxLonE7 {
			return fmt.Errorf("waystore: way %d has coordinates out of range (%d, %d)", id, point.LatE7, point.LonE7)
		}
	}
	if err := w.index.Add(id); err != nil {
		return fmt.Errorf("waystore: way %w", err)
	}

	header := uint64(len(points)) << 1
	if closed {
		header |= 1
	}
	w.geomBody = binary.AppendUvarint(w.geomBody[:0], header)
	var previousLat, previousLon int64
	for _, point := range points {
		w.geomBody = binary.AppendUvarint(w.geomBody, zigzag(int64(point.LatE7)-previousLat))
		w.geomBody = binary.AppendUvarint(w.geomBody, zigzag(int64(point.LonE7)-previousLon))
		previousLat, previousLon = int64(point.LatE7), int64(point.LonE7)
	}
	w.tagsBody = tags.AppendRecord(w.tagsBody[:0], wayTags)

	if err := w.records.Add(w.geomBody, w.tagsBody); err != nil {
		return fmt.Errorf("waystore: %w", err)
	}
	w.pointCount += uint64(len(points))
	return nil
}

// Count returns the number of ways added so far.
func (w *Writer) Count() uint64 { return w.index.Count() }

// Close flushes every file and writes ways.meta.json. The store can be opened
// only after Close returns nil.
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
		w.err = errors.New("waystore: build aborted")
	}
	w.closeFiles(false)
}

// closeFiles closes every file, flushing them first when the build is being
// finished, and returns the first failure.
func (w *Writer) closeFiles(finish bool) error {
	firstErr := w.index.Close(finish)
	if err := w.records.Close(finish); err != nil && firstErr == nil {
		firstErr = err
	}
	if firstErr != nil {
		return fmt.Errorf("waystore: %w", firstErr)
	}
	return nil
}

// writeMeta writes ways.meta.json through a temporary file, so the meta file
// either exists completely or not at all.
func (w *Writer) writeMeta() error {
	info := meta{
		FormatVersion: FormatVersion,
		BucketShift:   idindex.BucketShift,
		GroupSize:     recfile.GroupSize,
		WayCount:      w.index.Count(),
		BucketCount:   w.index.BucketCount(),
		MaxWayID:      w.index.LastID(),
		PointCount:    w.pointCount,
		GeomSize:      w.records.Size(streamGeom),
		TagsSize:      w.records.Size(streamTags),
		Source:        w.Source,
		BuiltAt:       time.Now().UTC().Format(time.RFC3339),
	}
	encoded, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return fmt.Errorf("waystore: %w", err)
	}
	finalPath := filepath.Join(w.dirPath, metaFileName)
	tempPath := finalPath + ".tmp"
	if err := os.WriteFile(tempPath, append(encoded, '\n'), 0o644); err != nil {
		return fmt.Errorf("waystore: %w", err)
	}
	if err := os.Rename(tempPath, finalPath); err != nil {
		return fmt.Errorf("waystore: %w", err)
	}
	return nil
}
