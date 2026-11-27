package relstore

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
var ErrWriterClosed = errors.New("relstore: writer is closed")

// Writer builds a relation store in a single pass. Relations must be added in
// strictly ascending id order, which is how sorted .osm.pbf files deliver
// them.
type Writer struct {
	// Source is recorded in relations.meta.json; set it before Close.
	Source string

	dirPath string
	index   *idindex.Writer
	records *recfile.Writer

	memberCount uint64

	membersBody []byte // scratch
	tagsBody    []byte // scratch
	closed      bool
	err         error // first failure; once set, the store is unusable
}

// Create starts a new store in dirPath, creating the directory if needed and
// replacing any relation store already there.
func Create(dirPath string) (*Writer, error) {
	if err := os.MkdirAll(dirPath, 0o755); err != nil {
		return nil, fmt.Errorf("relstore: %w", err)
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
		return nil, fmt.Errorf("relstore: %w", err)
	}
	w.records, err = recfile.Create(filepath.Join(dirPath, offsetFileName),
		filepath.Join(dirPath, membersFileName), filepath.Join(dirPath, tagsFileName))
	if err != nil {
		w.index.Close(false)
		return nil, fmt.Errorf("relstore: %w", err)
	}
	return w, nil
}

// Invalidate removes the meta file of the relation store in dirPath, if there
// is one, so that the store can no longer be opened. A build that replaces
// the node and way stores calls it first: relations of the old build must not
// outlive the objects they refer to.
func Invalidate(dirPath string) error {
	if err := os.Remove(filepath.Join(dirPath, metaFileName)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("relstore: %w", err)
	}
	return nil
}

// Add appends one relation. Neither slice is retained.
func (w *Writer) Add(id int64, members []Member, relationTags []Tag) error {
	if w.closed {
		return ErrWriterClosed
	}
	if w.err != nil {
		return w.err
	}
	if err := w.add(id, members, relationTags); err != nil {
		w.err = err
		return err
	}
	return nil
}

func (w *Writer) add(id int64, members []Member, relationTags []Tag) error {
	for _, member := range members {
		if member.Type > MemberRelation {
			return fmt.Errorf("relstore: relation %d has a member of unknown type %d", id, member.Type)
		}
		if member.ID < 0 || member.ID > MaxMemberID {
			return fmt.Errorf("relstore: relation %d has a member with id %d, out of range [0, %d]", id, member.ID, int64(MaxMemberID))
		}
	}
	if err := w.index.Add(id); err != nil {
		return fmt.Errorf("relstore: relation %w", err)
	}

	w.membersBody = binary.AppendUvarint(w.membersBody[:0], uint64(len(members)))
	previous := int64(0)
	for _, member := range members {
		w.membersBody = binary.AppendUvarint(w.membersBody, zigzag(member.ID-previous)<<2|uint64(member.Type))
		w.membersBody = binary.AppendUvarint(w.membersBody, uint64(len(member.Role)))
		w.membersBody = append(w.membersBody, member.Role...)
		previous = member.ID
	}
	w.tagsBody = tags.AppendRecord(w.tagsBody[:0], relationTags)

	if err := w.records.Add(w.membersBody, w.tagsBody); err != nil {
		return fmt.Errorf("relstore: %w", err)
	}
	w.memberCount += uint64(len(members))
	return nil
}

// Count returns the number of relations added so far.
func (w *Writer) Count() uint64 { return w.index.Count() }

// Close flushes every file and writes relations.meta.json. The store can be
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
		w.err = errors.New("relstore: build aborted")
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
		return fmt.Errorf("relstore: %w", firstErr)
	}
	return nil
}

// writeMeta writes relations.meta.json through a temporary file, so the meta
// file either exists completely or not at all.
func (w *Writer) writeMeta() error {
	info := meta{
		FormatVersion: FormatVersion,
		BucketShift:   idindex.BucketShift,
		GroupSize:     recfile.GroupSize,
		RelationCount: w.index.Count(),
		BucketCount:   w.index.BucketCount(),
		MaxRelationID: w.index.LastID(),
		MemberCount:   w.memberCount,
		MembersSize:   w.records.Size(streamMembers),
		TagsSize:      w.records.Size(streamTags),
		Source:        w.Source,
		BuiltAt:       time.Now().UTC().Format(time.RFC3339),
	}
	encoded, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return fmt.Errorf("relstore: %w", err)
	}
	finalPath := filepath.Join(w.dirPath, metaFileName)
	tempPath := finalPath + ".tmp"
	if err := os.WriteFile(tempPath, append(encoded, '\n'), 0o644); err != nil {
		return fmt.Errorf("relstore: %w", err)
	}
	if err := os.Rename(tempPath, finalPath); err != nil {
		return fmt.Errorf("relstore: %w", err)
	}
	return nil
}
