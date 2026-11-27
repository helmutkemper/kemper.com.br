// Package tags defines OpenStreetMap tags and the record format the stores
// use to keep them on disk.
package tags

import (
	"encoding/binary"
	"errors"
)

// Tag is one key/value pair attached to a node, way or relation.
type Tag struct {
	Key   string
	Value string
}

// ErrMalformed is returned when a tag record cannot be decoded.
var ErrMalformed = errors.New("tags: malformed tag record")

// AppendRecord appends the record for list to dst.
//
// Record layout: uvarint tag count, then for each tag a uvarint-prefixed key
// and a uvarint-prefixed value.
func AppendRecord(dst []byte, list []Tag) []byte {
	dst = binary.AppendUvarint(dst, uint64(len(list)))
	for _, tag := range list {
		dst = binary.AppendUvarint(dst, uint64(len(tag.Key)))
		dst = append(dst, tag.Key...)
		dst = binary.AppendUvarint(dst, uint64(len(tag.Value)))
		dst = append(dst, tag.Value...)
	}
	return dst
}

// DecodeRecord decodes the record at the start of data, appending its tags to
// dst. It returns the extended slice and the number of bytes the record takes.
func DecodeRecord(data []byte, dst []Tag) ([]Tag, int, error) {
	rest := data
	count, size := binary.Uvarint(rest)
	if size <= 0 || count > uint64(len(rest)) { // every tag takes at least two bytes
		return dst, 0, ErrMalformed
	}
	rest = rest[size:]
	for i := uint64(0); i < count; i++ {
		var pair [2]string
		for part := range pair {
			length, size := binary.Uvarint(rest)
			if size <= 0 || length > uint64(len(rest)-size) {
				return dst, 0, ErrMalformed
			}
			pair[part] = string(rest[size : size+int(length)])
			rest = rest[size+int(length):]
		}
		dst = append(dst, Tag{Key: pair[0], Value: pair[1]})
	}
	return dst, len(data) - len(rest), nil
}

// Value returns the value of one key of the record at the start of data, or
// nil when the record has no such key. Nothing is copied: the value is a
// piece of data, and is what to use when one tag of many records is wanted.
func Value(data []byte, key string) ([]byte, error) {
	rest := data
	count, size := binary.Uvarint(rest)
	if size <= 0 || count > uint64(len(rest)) {
		return nil, ErrMalformed
	}
	rest = rest[size:]
	for i := uint64(0); i < count; i++ {
		var pair [2][]byte
		for part := range pair {
			length, size := binary.Uvarint(rest)
			if size <= 0 || length > uint64(len(rest)-size) {
				return nil, ErrMalformed
			}
			pair[part] = rest[size : size+int(length)]
			rest = rest[size+int(length):]
		}
		if string(pair[0]) == key {
			return pair[1], nil
		}
	}
	return nil, nil
}
