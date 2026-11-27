package pbf

import "fmt"

// Header is the content of the OSMHeader block that starts every file.
type Header struct {
	RequiredFeatures []string
	OptionalFeatures []string
	WritingProgram   string
	Source           string
}

// SortedByTypeThenID reports whether the writer declared that the file holds
// all nodes first, then all ways, then all relations, each in ascending id
// order. Planet files and Geofabrik extracts do.
func (h *Header) SortedByTypeThenID() bool {
	for _, feature := range h.OptionalFeatures {
		if feature == "Sort.Type_then_ID" {
			return true
		}
	}
	return false
}

// parseHeader decodes a HeaderBlock and rejects files that need a feature
// this package does not implement, as the specification demands.
func parseHeader(message []byte) (*Header, error) {
	header := &Header{}
	for len(message) > 0 {
		decoded, rest, err := nextField(message)
		if err != nil {
			return nil, fmt.Errorf("pbf: HeaderBlock: %w", err)
		}
		message = rest
		switch decoded.number {
		case 4:
			header.RequiredFeatures = append(header.RequiredFeatures, string(decoded.payload))
		case 5:
			header.OptionalFeatures = append(header.OptionalFeatures, string(decoded.payload))
		case 16:
			header.WritingProgram = string(decoded.payload)
		case 17:
			header.Source = string(decoded.payload)
		}
	}
	for _, feature := range header.RequiredFeatures {
		switch feature {
		case "OsmSchema-V0.6", "DenseNodes":
		default:
			return nil, fmt.Errorf("pbf: file requires unsupported feature %q", feature)
		}
	}
	return header, nil
}
