package pbf

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// Limits set by the PBF specification.
const (
	maxBlobHeaderSize = 64 << 10
	maxBlobSize       = 32 << 20
)

type blobKind uint8

const (
	blobOther  blobKind = iota // unknown block types must be skipped
	blobHeader                 // "OSMHeader"
	blobData                   // "OSMData"
)

// readBlob reads the next file block: a 4-byte big-endian length, a
// BlobHeader of that length and the Blob it announces. The Blob bytes are
// read into buffer (grown when needed). It returns io.EOF when the input ends
// cleanly between two blocks.
func readBlob(reader *bufio.Reader, buffer []byte) (blobKind, []byte, error) {
	var prefix [4]byte
	if _, err := io.ReadFull(reader, prefix[:]); err != nil {
		if err == io.EOF {
			return blobOther, nil, io.EOF
		}
		return blobOther, nil, fmt.Errorf("pbf: reading block length: %w", noEOF(err))
	}
	headerSize := binary.BigEndian.Uint32(prefix[:])
	if headerSize == 0 || headerSize > maxBlobHeaderSize {
		return blobOther, nil, fmt.Errorf("pbf: invalid BlobHeader size %d: not an .osm.pbf file?", headerSize)
	}

	var headerArray [512]byte // real headers take about 15 bytes
	header := headerArray[:]
	if int(headerSize) > len(header) {
		header = make([]byte, headerSize)
	}
	header = header[:headerSize]
	if _, err := io.ReadFull(reader, header); err != nil {
		return blobOther, nil, fmt.Errorf("pbf: reading BlobHeader: %w", noEOF(err))
	}

	kind := blobOther
	dataSize := int64(-1)
	for len(header) > 0 {
		decoded, rest, err := nextField(header)
		if err != nil {
			return blobOther, nil, fmt.Errorf("pbf: BlobHeader: %w", err)
		}
		header = rest
		switch decoded.number {
		case 1: // type
			switch string(decoded.payload) {
			case "OSMHeader":
				kind = blobHeader
			case "OSMData":
				kind = blobData
			}
		case 3: // datasize
			dataSize = int64(decoded.varint)
		}
	}
	if dataSize < 0 || dataSize > maxBlobSize {
		return blobOther, nil, fmt.Errorf("pbf: invalid Blob size %d", dataSize)
	}

	if int64(cap(buffer)) < dataSize {
		buffer = make([]byte, dataSize)
	}
	buffer = buffer[:dataSize]
	if _, err := io.ReadFull(reader, buffer); err != nil {
		return blobOther, nil, fmt.Errorf("pbf: reading Blob: %w", noEOF(err))
	}
	return kind, buffer, nil
}

// noEOF turns io.EOF into io.ErrUnexpectedEOF: inside a block, running out of
// input is always an error.
func noEOF(err error) error {
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}

// inflater decompresses Blob payloads. Each worker owns one, so the zlib
// state and its window are allocated once per worker instead of once per
// block.
type inflater struct {
	source bytes.Reader
	zlib   io.ReadCloser
}

// open returns the uncompressed content of a serialized Blob. Uncompressed
// blobs are returned without copying, as a slice of blob; compressed ones are
// inflated into buffer, which is grown when needed. The second result is the
// buffer to pass to the next call.
func (z *inflater) open(blob []byte, buffer []byte) ([]byte, []byte, error) {
	var raw, compressed []byte
	rawSize := int64(-1)
	for len(blob) > 0 {
		decoded, rest, err := nextField(blob)
		if err != nil {
			return nil, buffer, fmt.Errorf("pbf: Blob: %w", err)
		}
		blob = rest
		switch decoded.number {
		case 1:
			raw = decoded.payload
			if raw == nil {
				raw = []byte{}
			}
		case 2:
			rawSize = int64(decoded.varint)
		case 3:
			compressed = decoded.payload
		case 4:
			return nil, buffer, errors.New("pbf: LZMA-compressed blocks are not supported")
		case 5:
			return nil, buffer, errors.New("pbf: bzip2-compressed blocks are not supported")
		case 6:
			return nil, buffer, errors.New("pbf: LZ4-compressed blocks are not supported")
		case 7:
			return nil, buffer, errors.New("pbf: zstd-compressed blocks are not supported")
		}
	}
	if raw != nil {
		return raw, buffer, nil
	}
	if compressed == nil {
		return nil, buffer, errors.New("pbf: Blob has no data")
	}
	if rawSize < 0 || rawSize > maxBlobSize {
		return nil, buffer, fmt.Errorf("pbf: invalid uncompressed Blob size %d", rawSize)
	}

	z.source.Reset(compressed)
	if z.zlib == nil {
		reader, err := zlib.NewReader(&z.source)
		if err != nil {
			return nil, buffer, fmt.Errorf("pbf: zlib: %w", err)
		}
		z.zlib = reader
	} else if err := z.zlib.(zlib.Resetter).Reset(&z.source, nil); err != nil {
		return nil, buffer, fmt.Errorf("pbf: zlib: %w", err)
	}

	if int64(cap(buffer)) < rawSize {
		buffer = make([]byte, rawSize)
	}
	buffer = buffer[:rawSize]
	if _, err := io.ReadFull(z.zlib, buffer); err != nil {
		return nil, buffer, fmt.Errorf("pbf: zlib: %w", noEOF(err))
	}
	// Reading past the announced size must hit the end of the stream; this
	// also makes zlib verify its checksum.
	var extra [1]byte
	if _, err := io.ReadFull(z.zlib, extra[:]); err != io.EOF {
		if err == nil {
			return nil, buffer, errors.New("pbf: Blob is larger than its announced size")
		}
		return nil, buffer, fmt.Errorf("pbf: zlib: %w", err)
	}
	return buffer, buffer, nil
}
