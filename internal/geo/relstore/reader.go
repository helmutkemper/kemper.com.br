package relstore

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
var ErrCorrupt = errors.New("relstore: corrupt store")

// Store is a read-only relation store. It is safe for concurrent use by any
// number of goroutines. Close must not be called while lookups are running.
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
			return nil, fmt.Errorf("relstore: %s not found in %s: the store was never built or its build did not finish", metaFileName, dirPath)
		}
		return nil, fmt.Errorf("relstore: %w", err)
	}
	var info meta
	if err := json.Unmarshal(encoded, &info); err != nil {
		return nil, fmt.Errorf("%w: %s: %v", ErrCorrupt, metaFileName, err)
	}
	switch {
	case info.FormatVersion != FormatVersion:
		return nil, fmt.Errorf("relstore: format version %d is not supported (this build reads version %d)", info.FormatVersion, FormatVersion)
	case info.BucketShift != idindex.BucketShift:
		return nil, fmt.Errorf("relstore: bucket shift %d is not supported (this build uses %d)", info.BucketShift, idindex.BucketShift)
	case info.GroupSize != recfile.GroupSize:
		return nil, fmt.Errorf("relstore: group size %d is not supported (this build uses %d)", info.GroupSize, recfile.GroupSize)
	}

	store := &Store{info: info}
	store.index, err = idindex.Open(filepath.Join(dirPath, dirFileName), filepath.Join(dirPath, lowFileName), info.RelationCount, info.BucketCount)
	if err != nil {
		return nil, wrapOpenError(err)
	}
	store.records, err = recfile.Open(filepath.Join(dirPath, offsetFileName), info.RelationCount,
		[]string{filepath.Join(dirPath, membersFileName), filepath.Join(dirPath, tagsFileName)},
		[]uint64{info.MembersSize, info.TagsSize})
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
	return fmt.Errorf("relstore: %w", err)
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

// Len returns the number of relations in the store.
func (s *Store) Len() int { return s.index.Len() }

// MemberCount returns the number of members of all relations together.
func (s *Store) MemberCount() uint64 { return s.info.MemberCount }

// MaxID returns the largest relation id in the store, or -1 when it is empty.
func (s *Store) MaxID() int64 { return s.info.MaxRelationID }

// Source returns the description recorded when the store was built.
func (s *Store) Source() string { return s.info.Source }

// BuiltAt returns the time recorded when the store was built, in RFC 3339
// form. Indexes built from the store keep it to recognise a rebuild.
func (s *Store) BuiltAt() string { return s.info.BuiltAt }

// Position returns the position of the relation with the given id. Positions
// follow ascending id order and are what secondary indexes should store.
func (s *Store) Position(id int64) (int, bool) { return s.index.Find(id) }

// Find returns the relation with the given id. Its members are appended to
// buffer, so a caller that passes the previous result's Members[:0] reads
// relation after relation with few allocations.
func (s *Store) Find(id int64, buffer []Member) (Relation, bool, error) {
	position, found := s.index.Find(id)
	if !found {
		return Relation{}, false, nil
	}
	members, err := s.membersAt(position, buffer)
	return Relation{ID: id, Members: members}, err == nil, err
}

// At returns the relation stored at the given position (0 <= position < Len).
// Recovering the id costs a binary search over the directory, so prefer Find
// when the id is known.
func (s *Store) At(position int, buffer []Member) (Relation, bool, error) {
	id, ok := s.index.At(position)
	if !ok {
		return Relation{}, false, nil
	}
	members, err := s.membersAt(position, buffer)
	return Relation{ID: id, Members: members}, err == nil, err
}

// Tags returns the tags of the relation with the given id, or nil when it has
// none or does not exist.
func (s *Store) Tags(id int64) ([]Tag, error) {
	position, found := s.index.Find(id)
	if !found {
		return nil, nil
	}
	return s.TagsAt(position)
}

// TagsAt returns the tags of the relation stored at the given position, or
// nil when it has none.
func (s *Store) TagsAt(position int) ([]Tag, error) {
	if position < 0 || position >= s.Len() {
		return nil, nil
	}
	body, err := s.records.Record(streamTags, position)
	if err != nil {
		return nil, fmt.Errorf("%w: tags of the relation at position %d: %v", ErrCorrupt, position, err)
	}
	return decodeTags(body, nil, position)
}

// Each calls visit for every relation in ascending id order until visit
// returns false. The relation's Members and the tags slice are reused between
// calls; copy what must be kept. Both record files are read front to back.
func (s *Store) Each(visit func(position int, relation Relation, relationTags []Tag) bool) error {
	cursor := s.records.Cursor()
	var members []Member
	var relationTags []Tag
	var scanErr error
	s.index.Each(func(position int, id int64) bool {
		bodies, err := cursor.Next()
		if err != nil || bodies == nil {
			scanErr = fmt.Errorf("%w: relation at position %d: %v", ErrCorrupt, position, err)
			return false
		}
		if members, err = decodeMembers(bodies[streamMembers], members[:0]); err != nil {
			scanErr = fmt.Errorf("%w: members of the relation at position %d: %v", ErrCorrupt, position, err)
			return false
		}
		if relationTags, scanErr = decodeTags(bodies[streamTags], relationTags[:0], position); scanErr != nil {
			return false
		}
		return visit(position, Relation{ID: id, Members: members}, relationTags)
	})
	return scanErr
}

// membersAt decodes the members of the relation at position into buffer.
func (s *Store) membersAt(position int, buffer []Member) ([]Member, error) {
	body, err := s.records.Record(streamMembers, position)
	if err != nil {
		return nil, fmt.Errorf("%w: members of the relation at position %d: %v", ErrCorrupt, position, err)
	}
	members, err := decodeMembers(body, buffer)
	if err != nil {
		return nil, fmt.Errorf("%w: members of the relation at position %d: %v", ErrCorrupt, position, err)
	}
	return members, nil
}

// decodeTags decodes the body of a tag record, appending to dst.
func decodeTags(body []byte, dst []Tag, position int) ([]Tag, error) {
	relationTags, size, err := tags.DecodeRecord(body, dst)
	if err != nil || size != len(body) {
		return nil, fmt.Errorf("%w: bad tag record for the relation at position %d", ErrCorrupt, position)
	}
	return relationTags, nil
}

// decodeMembers decodes the body of a member record, appending to buffer.
func decodeMembers(body []byte, buffer []Member) ([]Member, error) {
	count, size := binary.Uvarint(body)
	if size <= 0 {
		return buffer, errors.New("missing member count")
	}
	body = body[size:]
	if count > uint64(len(body))/2 { // every member takes at least two bytes
		return buffer, errors.New("member count larger than the record")
	}
	id := int64(0)
	for i := uint64(0); i < count; i++ {
		packed, size := binary.Uvarint(body)
		if size <= 0 {
			return buffer, errors.New("truncated member")
		}
		body = body[size:]
		kind := MemberType(packed & 3)
		if kind > MemberRelation {
			return buffer, errors.New("unknown member type")
		}
		id += unzigzag(packed >> 2)
		if id < 0 || id > MaxMemberID {
			return buffer, errors.New("member id out of range")
		}

		length, size := binary.Uvarint(body)
		if size <= 0 || length > uint64(len(body)-size) {
			return buffer, errors.New("truncated member role")
		}
		role := roleString(body[size : size+int(length)])
		body = body[size+int(length):]

		buffer = append(buffer, Member{Type: kind, ID: id, Role: role})
	}
	if len(body) != 0 {
		return buffer, errors.New("bytes left after the last member")
	}
	return buffer, nil
}

// Verify reads the whole store and checks every invariant the lookups rely
// on: ordering, offsets, record framing, sizes. It is a structural check, not
// a checksum: a damaged byte that still forms valid data goes unnoticed. It
// touches every page, so it is meant for build pipelines and tests, not for
// server start-up.
func (s *Store) Verify() error {
	if err := s.index.Verify(); err != nil {
		return fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	if err := s.records.Verify(); err != nil {
		return fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	// With the framing known to be sound, decode every record.
	memberCount := uint64(0)
	if err := s.Each(func(_ int, relation Relation, _ []Tag) bool {
		memberCount += uint64(len(relation.Members))
		return true
	}); err != nil {
		return err
	}
	if memberCount != s.info.MemberCount {
		return fmt.Errorf("%w: %d members found, meta says %d", ErrCorrupt, memberCount, s.info.MemberCount)
	}
	return nil
}
