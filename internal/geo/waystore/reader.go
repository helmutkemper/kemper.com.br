package waystore

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"portfolio/internal/geo/idindex"
	"portfolio/internal/geo/recfile"
	"portfolio/internal/geo/tags"
)

// ErrCorrupt is wrapped by every error caused by inconsistent store files.
var ErrCorrupt = errors.New("waystore: corrupt store")

// Store is a read-only way store. It is safe for concurrent use by any number
// of goroutines. Close must not be called while lookups are running.
type Store struct {
	info    meta
	index   *idindex.Index
	records *recfile.File
}

// Open maps the store found in dirPath. It reads only the small meta file;
// everything else is paged in by the operating system as lookups touch it.
func Open(dirPath string) (*Store, error) {
	encoded, err := os.ReadFile(filepath.Join(dirPath, metaFileName))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("waystore: %s not found in %s: the store was never built or its build did not finish", metaFileName, dirPath)
		}
		return nil, fmt.Errorf("waystore: %w", err)
	}
	var info meta
	if err := json.Unmarshal(encoded, &info); err != nil {
		return nil, fmt.Errorf("%w: %s: %v", ErrCorrupt, metaFileName, err)
	}
	switch {
	case info.FormatVersion != FormatVersion:
		return nil, fmt.Errorf("waystore: format version %d is not supported (this build reads version %d)", info.FormatVersion, FormatVersion)
	case info.BucketShift != idindex.BucketShift:
		return nil, fmt.Errorf("waystore: bucket shift %d is not supported (this build uses %d)", info.BucketShift, idindex.BucketShift)
	case info.GroupSize != recfile.GroupSize:
		return nil, fmt.Errorf("waystore: group size %d is not supported (this build uses %d)", info.GroupSize, recfile.GroupSize)
	}

	store := &Store{info: info}
	store.index, err = idindex.Open(filepath.Join(dirPath, dirFileName), filepath.Join(dirPath, lowFileName), info.WayCount, info.BucketCount)
	if err != nil {
		return nil, wrapOpenError(err)
	}
	store.records, err = recfile.Open(filepath.Join(dirPath, offsetFileName), info.WayCount,
		[]string{filepath.Join(dirPath, geomFileName), filepath.Join(dirPath, tagsFileName)},
		[]uint64{info.GeomSize, info.TagsSize})
	if err != nil {
		store.Close()
		return nil, wrapOpenError(err)
	}
	return store, nil
}

// wrapOpenError reports damaged files as ErrCorrupt and everything else
// (missing files, permissions) as it is.
func wrapOpenError(err error) error {
	if errors.Is(err, idindex.ErrCorrupt) || errors.Is(err, recfile.ErrCorrupt) {
		return fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	return fmt.Errorf("waystore: %w", err)
}

// Close unmaps every file. The store and any data obtained from it must not
// be used afterwards.
func (s *Store) Close() error {
	var firstErr error
	if s.index != nil {
		firstErr = s.index.Close()
	}
	if s.records != nil {
		if err := s.records.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// Len returns the number of ways in the store.
func (s *Store) Len() int { return s.index.Len() }

// PointCount returns the number of points stored in all ways together.
func (s *Store) PointCount() uint64 { return s.info.PointCount }

// MaxID returns the largest way id in the store, or -1 when it is empty.
func (s *Store) MaxID() int64 { return s.info.MaxWayID }

// Source returns the description recorded when the store was built.
func (s *Store) Source() string { return s.info.Source }

// BuiltAt returns the time recorded when the store was built, in RFC 3339
// form. Indexes built from the store keep it to recognise a rebuild.
func (s *Store) BuiltAt() string { return s.info.BuiltAt }

// Position returns the position of the way with the given id. Positions
// follow ascending id order and are what secondary indexes should store: At
// and TagsAt reach a way from its position without consulting the id index.
func (s *Store) Position(id int64) (int, bool) { return s.index.Find(id) }

// Find returns the way with the given id. Its points are appended to buffer,
// so a caller that passes the previous result's Points[:0] reads way after
// way without allocating.
func (s *Store) Find(id int64, buffer []Point) (Way, bool, error) {
	position, found := s.index.Find(id)
	if !found {
		return Way{}, false, nil
	}
	way, err := s.geometryAt(position, buffer)
	way.ID = id
	return way, err == nil, err
}

// At returns the way stored at the given position (0 <= position < Len).
// Recovering the id costs a binary search over the directory, so prefer Find
// when the id is known.
func (s *Store) At(position int, buffer []Point) (Way, bool, error) {
	id, ok := s.index.At(position)
	if !ok {
		return Way{}, false, nil
	}
	way, err := s.geometryAt(position, buffer)
	way.ID = id
	return way, err == nil, err
}

// Tags returns the tags of the way with the given id, or nil when the way
// has none or does not exist.
func (s *Store) Tags(id int64) ([]Tag, error) {
	position, found := s.index.Find(id)
	if !found {
		return nil, nil
	}
	return s.TagsAt(position)
}

// TagsAt returns the tags of the way stored at the given position, or nil
// when it has none.
func (s *Store) TagsAt(position int) ([]Tag, error) {
	if position < 0 || position >= s.Len() {
		return nil, nil
	}
	body, err := s.records.Record(streamTags, position)
	if err != nil {
		return nil, fmt.Errorf("%w: tags of the way at position %d: %v", ErrCorrupt, position, err)
	}
	return decodeTags(body, nil, position)
}

// TagValueAt returns the value of one tag of the way stored at the given
// position, or nil when the way has no such tag. The value is a piece of the
// mapped file: it costs no memory, and must not be used after Close.
func (s *Store) TagValueAt(position int, key string) ([]byte, error) {
	if position < 0 || position >= s.Len() {
		return nil, nil
	}
	body, err := s.records.Record(streamTags, position)
	if err == nil {
		var value []byte
		if value, err = tags.Value(body, key); err == nil {
			return value, nil
		}
	}
	return nil, fmt.Errorf("%w: tags of the way at position %d: %v", ErrCorrupt, position, err)
}

// Each calls visit for every way in ascending id order until visit returns
// false. The way's Points and the tags slice are reused between calls; copy
// what must be kept. Both record files are read front to back, which suits
// building secondary indexes and answering questions by scanning.
func (s *Store) Each(visit func(position int, way Way, wayTags []Tag) bool) error {
	cursor := s.records.Cursor()
	var points []Point
	var wayTags []Tag
	var scanErr error
	s.index.Each(func(position int, id int64) bool {
		bodies, err := cursor.Next()
		if err != nil || bodies == nil {
			scanErr = fmt.Errorf("%w: way at position %d: %v", ErrCorrupt, position, err)
			return false
		}
		var closed bool
		if points, closed, err = decodePoints(bodies[streamGeom], points[:0]); err != nil {
			scanErr = fmt.Errorf("%w: geometry of the way at position %d: %v", ErrCorrupt, position, err)
			return false
		}
		if wayTags, scanErr = decodeTags(bodies[streamTags], wayTags[:0], position); scanErr != nil {
			return false
		}
		return visit(position, Way{ID: id, Closed: closed, Points: points}, wayTags)
	})
	return scanErr
}

// geometryAt decodes the geometry of the way at position into buffer.
func (s *Store) geometryAt(position int, buffer []Point) (Way, error) {
	body, err := s.records.Record(streamGeom, position)
	if err != nil {
		return Way{}, fmt.Errorf("%w: geometry of the way at position %d: %v", ErrCorrupt, position, err)
	}
	points, closed, err := decodePoints(body, buffer)
	if err != nil {
		return Way{}, fmt.Errorf("%w: geometry of the way at position %d: %v", ErrCorrupt, position, err)
	}
	return Way{Closed: closed, Points: points}, nil
}

// decodeTags decodes the body of a tag record, appending to dst.
func decodeTags(body []byte, dst []Tag, position int) ([]Tag, error) {
	wayTags, size, err := tags.DecodeRecord(body, dst)
	if err != nil || size != len(body) {
		return nil, fmt.Errorf("%w: bad tag record for the way at position %d", ErrCorrupt, position)
	}
	return wayTags, nil
}

// decodePoints decodes the body of a geometry record, appending to buffer.
func decodePoints(body []byte, buffer []Point) ([]Point, bool, error) {
	header, size := binary.Uvarint(body)
	if size <= 0 {
		return buffer, false, errors.New("missing point count")
	}
	body = body[size:]
	count := header >> 1
	if count > uint64(len(body))/2 { // every point takes at least two bytes
		return buffer, false, errors.New("point count larger than the record")
	}
	var lat, lon int64
	for i := uint64(0); i < count; i++ {
		delta, size := binary.Uvarint(body)
		if size <= 0 {
			return buffer, false, errors.New("truncated point")
		}
		body = body[size:]
		lat += unzigzag(delta)

		delta, size = binary.Uvarint(body)
		if size <= 0 {
			return buffer, false, errors.New("truncated point")
		}
		body = body[size:]
		lon += unzigzag(delta)

		if lat < -maxLatE7 || lat > maxLatE7 || lon < -maxLonE7 || lon > maxLonE7 {
			return buffer, false, errors.New("coordinates out of range")
		}
		buffer = append(buffer, Point{LatE7: int32(lat), LonE7: int32(lon)})
	}
	if len(body) != 0 {
		return buffer, false, errors.New("bytes left after the last point")
	}
	return buffer, header&1 != 0, nil
}

// Verify reads the whole store and checks every invariant the lookups rely
// on: ordering, offsets, record framing, sizes. It is a structural check, not
// a checksum: a damaged byte that still forms valid data (a letter inside a
// tag value, say) goes unnoticed. It touches every page, so it is meant for
// build pipelines and tests, not for server start-up.
func (s *Store) Verify() error {
	if err := s.index.Verify(); err != nil {
		return fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	if err := s.records.Verify(); err != nil {
		return fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	// With the framing known to be sound, decode every record.
	pointCount := uint64(0)
	if err := s.Each(func(_ int, way Way, _ []Tag) bool {
		pointCount += uint64(len(way.Points))
		return true
	}); err != nil {
		return err
	}
	if pointCount != s.info.PointCount {
		return fmt.Errorf("%w: %d points found, meta says %d", ErrCorrupt, pointCount, s.info.PointCount)
	}
	return nil
}
