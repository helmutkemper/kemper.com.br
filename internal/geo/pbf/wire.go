package pbf

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// Protocol Buffers wire types used by the OSM PBF format.
const (
	wireVarint  = 0
	wireFixed64 = 1
	wireBytes   = 2
	wireFixed32 = 5
)

var errTruncated = errors.New("pbf: truncated protobuf message")

// field is one decoded protobuf field.
type field struct {
	number  uint64
	wire    uint8
	varint  uint64 // value of a wireVarint field
	payload []byte // content of a wireBytes field; it aliases the input
}

// nextField decodes the field at the start of message and returns the bytes
// that follow it. Decoding by hand keeps the package free of dependencies and
// lets it skip everything a node import does not need without allocating.
func nextField(message []byte) (field, []byte, error) {
	key, size := binary.Uvarint(message)
	if size <= 0 {
		return field{}, nil, errTruncated
	}
	message = message[size:]
	decoded := field{number: key >> 3, wire: uint8(key & 7)}

	switch decoded.wire {
	case wireVarint:
		value, size := binary.Uvarint(message)
		if size <= 0 {
			return field{}, nil, errTruncated
		}
		decoded.varint = value
		message = message[size:]
	case wireBytes:
		length, size := binary.Uvarint(message)
		if size <= 0 || length > uint64(len(message)-size) {
			return field{}, nil, errTruncated
		}
		decoded.payload = message[size : size+int(length)]
		message = message[size+int(length):]
	case wireFixed64:
		if len(message) < 8 {
			return field{}, nil, errTruncated
		}
		message = message[8:]
	case wireFixed32:
		if len(message) < 4 {
			return field{}, nil, errTruncated
		}
		message = message[4:]
	default:
		return field{}, nil, fmt.Errorf("pbf: unsupported protobuf wire type %d", decoded.wire)
	}
	return decoded, message, nil
}

// zigzag decodes a protobuf sint64 value.
func zigzag(value uint64) int64 {
	return int64(value>>1) ^ -int64(value&1)
}

// packedBytes returns the content of a packed repeated field. OSM writers
// always pack these fields into a single chunk; a second chunk is legal
// protobuf and is appended to the first.
func packedBytes(previous []byte, decoded field, name string) ([]byte, error) {
	if decoded.wire != wireBytes {
		return nil, fmt.Errorf("pbf: field %s is not packed", name)
	}
	if previous == nil {
		return decoded.payload, nil
	}
	return append(append([]byte(nil), previous...), decoded.payload...), nil
}
