// Package importer turns an OpenStreetMap .osm.pbf file into the store files
// served by the site.
package importer

import (
	"context"
	"fmt"
	"io"
	"time"

	"portfolio/internal/geo/nodestore"
	"portfolio/internal/geo/pbf"
	"portfolio/internal/geo/relstore"
	"portfolio/internal/geo/tags"
	"portfolio/internal/geo/waystore"
)

// Options tunes Import. The zero value is ready to use.
type Options struct {
	// Workers is the number of goroutines decoding the input. Zero means one
	// per CPU.
	Workers int

	// Source is recorded in the meta files of the stores.
	Source string

	// Progress, when set, is called from the importing goroutine every
	// ProgressEvery entities with the totals stored so far.
	Progress      func(nodes, ways, relations uint64)
	ProgressEvery uint64 // zero means every million entities
}

// Stats describes a finished import.
type Stats struct {
	Header *pbf.Header
	Blocks int

	Nodes       uint64
	TaggedNodes uint64

	Ways       uint64
	ClosedWays uint64
	WayPoints  uint64 // points stored in all ways together

	// MissingRefs counts node references that the file does not contain.
	// Extracts cut along a border can hold ways that reach nodes outside it;
	// those points are left out of the way's geometry.
	MissingRefs         uint64
	WaysWithMissingRefs uint64

	Relations       uint64
	RelationMembers uint64 // members of all relations together

	NodesElapsed     time.Duration // from the start to the first way
	WaysElapsed      time.Duration // from the first way to the first relation
	RelationsElapsed time.Duration // from the first relation to the end
}

// The phases of an import, in the order the file must deliver them.
const (
	phaseNodes = iota
	phaseWays
	phaseRelations
)

// Import builds the node store, the way store and the relation store in
// outputDir from one pass over the .osm.pbf input.
//
// The pass has three phases. While nodes arrive they are written to the node
// store. At the first way, the node store is finished and opened, and from
// then on every way has its node references replaced by coordinates looked
// up in it. At the first relation the way store is finished, and relations
// are written with their member ids as they are. That requires all nodes to
// come before the ways and all ways before the relations, which is how planet
// files and Geofabrik extracts are laid out.
//
// All three stores are always produced, empty when the file has nothing for
// them. Memory use does not grow with the size of the file. If Import fails,
// no meta file is written for the store that was being built nor for the
// ones after it, so a partial result cannot be opened by mistake.
func Import(ctx context.Context, input io.Reader, outputDir string, options Options) (stats Stats, err error) {
	every := options.ProgressEvery
	if every == 0 {
		every = 1_000_000
	}
	untilProgress := every
	phase := phaseNodes
	phaseStarted := time.Now()

	// A rebuild replaces every store. The way and relation stores of the
	// previous build are invalidated right away, not only when their phase
	// starts: if this import fails while it is still reading nodes, old ways
	// and relations must not be left behind looking like finished stores.
	if err = relstore.Invalidate(outputDir); err != nil {
		return stats, err
	}
	if err = waystore.Invalidate(outputDir); err != nil {
		return stats, err
	}
	nodeWriter, err := nodestore.Create(outputDir)
	if err != nil {
		return stats, err
	}
	nodeWriter.Source = options.Source
	var nodes *nodestore.Store          // set when the node phase is over
	var wayWriter *waystore.Writer      // set when the way phase starts
	var relationWriter *relstore.Writer // set when the relation phase starts
	defer func() {
		// On failure nothing may look finished; on success these are no-ops.
		if err != nil {
			nodeWriter.Abort()
			if wayWriter != nil {
				wayWriter.Abort()
			}
			if relationWriter != nil {
				relationWriter.Abort()
			}
		}
		if nodes != nil {
			nodes.Close()
		}
	}()

	// startWays ends the node phase: the node store becomes readable and the
	// way store is created.
	startWays := func() error {
		stats.NodesElapsed = time.Since(phaseStarted)
		phaseStarted = time.Now()
		if err := nodeWriter.Close(); err != nil {
			return err
		}
		var err error
		if nodes, err = nodestore.Open(outputDir); err != nil {
			return err
		}
		if wayWriter, err = waystore.Create(outputDir); err != nil {
			return err
		}
		wayWriter.Source = options.Source
		phase = phaseWays
		return nil
	}

	// startRelations ends the way phase, going through it first when the file
	// has no ways: the way store is finished and the relation store created.
	startRelations := func() error {
		if phase == phaseNodes {
			if err := startWays(); err != nil {
				return err
			}
		}
		stats.WaysElapsed = time.Since(phaseStarted)
		phaseStarted = time.Now()
		if err := wayWriter.Close(); err != nil {
			return err
		}
		var err error
		if relationWriter, err = relstore.Create(outputDir); err != nil {
			return err
		}
		relationWriter.Source = options.Source
		phase = phaseRelations
		return nil
	}

	progress := func() {
		if options.Progress == nil {
			return
		}
		untilProgress--
		if untilProgress == 0 {
			untilProgress = every
			options.Progress(stats.Nodes, stats.Ways, stats.Relations)
		}
	}

	const orderHint = "the file must hold all nodes, then all ways, then all relations (osmium sort produces that order)"

	var tagBuffer []tags.Tag
	var points []waystore.Point
	var members []relstore.Member
	visitor := pbf.Visitor{
		Node: func(node *pbf.Node) error {
			if phase != phaseNodes {
				return fmt.Errorf("importer: node %d comes after the first way or relation; %s", node.ID, orderHint)
			}
			tagBuffer = copyTags(tagBuffer[:0], node.Tags)
			if err := nodeWriter.Add(node.ID, node.LatE7, node.LonE7, tagBuffer); err != nil {
				return err
			}
			stats.Nodes++
			if len(node.Tags) > 0 {
				stats.TaggedNodes++
			}
			progress()
			return nil
		},
		Way: func(way *pbf.Way) error {
			switch phase {
			case phaseNodes:
				if err := startWays(); err != nil {
					return err
				}
			case phaseRelations:
				return fmt.Errorf("importer: way %d comes after the first relation; %s", way.ID, orderHint)
			}

			// A way that ends where it starts is stored once around: the
			// repeated node is dropped and the way is flagged as closed.
			refs := way.Refs
			closed := len(refs) >= 2 && refs[0] == refs[len(refs)-1]
			if closed {
				refs = refs[:len(refs)-1]
			}

			points = points[:0]
			for _, ref := range refs {
				node, found := nodes.Find(ref)
				if !found {
					continue
				}
				points = append(points, waystore.Point{LatE7: node.LatE7, LonE7: node.LonE7})
			}
			if missing := len(refs) - len(points); missing > 0 {
				stats.MissingRefs += uint64(missing)
				stats.WaysWithMissingRefs++
			}

			tagBuffer = copyTags(tagBuffer[:0], way.Tags)
			if err := wayWriter.Add(way.ID, closed, points, tagBuffer); err != nil {
				return err
			}
			stats.Ways++
			stats.WayPoints += uint64(len(points))
			if closed {
				stats.ClosedWays++
			}
			progress()
			return nil
		},
		Relation: func(relation *pbf.Relation) error {
			if phase != phaseRelations {
				if err := startRelations(); err != nil {
					return err
				}
			}

			members = members[:0]
			for _, member := range relation.Members {
				members = append(members, relstore.Member{
					Type: relstore.MemberType(member.Type), // both follow the numbering of the file format
					ID:   member.ID,
					Role: string(member.Role),
				})
			}
			tagBuffer = copyTags(tagBuffer[:0], relation.Tags)
			if err := relationWriter.Add(relation.ID, members, tagBuffer); err != nil {
				return err
			}
			stats.Relations++
			stats.RelationMembers += uint64(len(members))
			progress()
			return nil
		},
	}

	read, err := pbf.Read(ctx, input, pbf.Options{Workers: options.Workers}, visitor)
	stats.Header, stats.Blocks = read.Header, read.Blocks
	if err != nil {
		return stats, err
	}

	// A file without ways or without relations still gets (empty) stores.
	if phase != phaseRelations {
		if err = startRelations(); err != nil {
			return stats, err
		}
	}
	if err = relationWriter.Close(); err != nil {
		return stats, err
	}
	stats.RelationsElapsed = time.Since(phaseStarted)
	return stats, nil
}

// copyTags converts decoder tags, which alias a reused buffer, into tags that
// own their strings.
func copyTags(dst []tags.Tag, source []pbf.Tag) []tags.Tag {
	for _, tag := range source {
		dst = append(dst, tags.Tag{Key: string(tag.Key), Value: string(tag.Value)})
	}
	return dst
}
