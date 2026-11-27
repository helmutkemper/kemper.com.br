package pbf

import (
	"encoding/binary"
	"errors"
	"fmt"
)

const (
	maxLatE7 = 900_000_000
	maxLonE7 = 1_800_000_000
)

// entityKind is a bit set of entity types. The values grow in the order the
// types appear in a file sorted by type, so "a later kind" is "a larger bit".
type entityKind uint8

const (
	kindNode entityKind = 1 << iota
	kindWay
	kindRelation
	kindChangeset
)

// after reports whether the set holds a kind that comes after last in a
// sorted file.
func (set entityKind) after(last entityKind) bool {
	return set&^(last<<1-1) != 0
}

// block holds the entities of one PrimitiveBlock in column form. Blocks are
// recycled, so decoding a file allocates only while the first few blocks are
// processed.
type block struct {
	// Nodes. Tags of node i are the string-table index pairs
	// nodeTagRefs[2*nodeTagEnds[i-1] : 2*nodeTagEnds[i]] (key, value, ...).
	nodeIDs     []int64
	lats        []int32
	lons        []int32
	nodeTagEnds []uint32
	nodeTagRefs []uint32

	// Ways. Node references of way i are wayRefs[wayRefEnds[i-1]:wayRefEnds[i]];
	// its tags follow the same scheme as node tags.
	wayIDs     []int64
	wayRefEnds []uint32
	wayRefs    []int64
	wayTagEnds []uint32
	wayTagRefs []uint32

	// Relations. Members of relation i are entries
	// relMemberEnds[i-1]:relMemberEnds[i] of the three parallel member
	// columns; roles are string-table indexes.
	relIDs         []int64
	relMemberEnds  []uint32
	relMemberIDs   []int64
	relMemberTypes []uint8
	relMemberRoles []uint32
	relTagEnds     []uint32
	relTagRefs     []uint32

	strings     [][]byte // string table; entries alias the block's raw bytes
	stringTable []byte   // serialized string table, parsed only when an entity needs it
	groups      [][]byte // scratch: PrimitiveGroup payloads

	present entityKind // kinds found in the block, decoded or not
}

func (b *block) reset() {
	b.nodeIDs = b.nodeIDs[:0]
	b.lats = b.lats[:0]
	b.lons = b.lons[:0]
	b.nodeTagEnds = b.nodeTagEnds[:0]
	b.nodeTagRefs = b.nodeTagRefs[:0]
	b.wayIDs = b.wayIDs[:0]
	b.wayRefEnds = b.wayRefEnds[:0]
	b.wayRefs = b.wayRefs[:0]
	b.wayTagEnds = b.wayTagEnds[:0]
	b.wayTagRefs = b.wayTagRefs[:0]
	b.relIDs = b.relIDs[:0]
	b.relMemberEnds = b.relMemberEnds[:0]
	b.relMemberIDs = b.relMemberIDs[:0]
	b.relMemberTypes = b.relMemberTypes[:0]
	b.relMemberRoles = b.relMemberRoles[:0]
	b.relTagEnds = b.relTagEnds[:0]
	b.relTagRefs = b.relTagRefs[:0]
	b.strings = b.strings[:0]
	b.stringTable = nil
	b.groups = b.groups[:0]
	b.present = 0
}

// coordScale converts raw block coordinates into degrees * 1e7.
type coordScale struct {
	granularity int64 // nanodegrees per unit
	latOffset   int64 // nanodegrees
	lonOffset   int64 // nanodegrees
	identity    bool  // default granularity and no offset: raw values already are degrees * 1e7
}

func (s coordScale) apply(raw, offset int64) int64 {
	if s.identity {
		return raw
	}
	nano := offset + s.granularity*raw
	if nano >= 0 {
		return (nano + 50) / 100
	}
	return (nano - 50) / 100
}

// decode fills the block with the entities of a serialized PrimitiveBlock
// whose kind is in want. Everything else is noted in present and skipped
// without being parsed.
func (b *block) decode(message []byte, want entityKind) error {
	b.reset()
	scale := coordScale{granularity: 100}

	// Fields may come in any order, so collect them first: the groups need
	// the string table and the scale, which writers are free to put last.
	for len(message) > 0 {
		decoded, rest, err := nextField(message)
		if err != nil {
			return fmt.Errorf("pbf: PrimitiveBlock: %w", err)
		}
		message = rest
		switch decoded.number {
		case 1:
			b.stringTable = decoded.payload
		case 2:
			b.groups = append(b.groups, decoded.payload)
		case 17:
			scale.granularity = int64(int32(decoded.varint))
		case 19:
			scale.latOffset = int64(decoded.varint)
		case 20:
			scale.lonOffset = int64(decoded.varint)
		}
	}
	scale.identity = scale.granularity == 100 && scale.latOffset == 0 && scale.lonOffset == 0

	stringsReady := false
	for _, group := range b.groups {
		for len(group) > 0 {
			decoded, rest, err := nextField(group)
			if err != nil {
				return fmt.Errorf("pbf: PrimitiveGroup: %w", err)
			}
			group = rest

			var kind entityKind
			switch decoded.number {
			case 1, 2:
				kind = kindNode
			case 3:
				kind = kindWay
			case 4:
				kind = kindRelation
			case 5:
				kind = kindChangeset
			default:
				continue
			}
			b.present |= kind
			if want&kind == 0 {
				continue
			}
			if !stringsReady {
				if err := b.parseStringTable(); err != nil {
					return err
				}
				stringsReady = true
			}
			switch decoded.number {
			case 1:
				err = b.decodeNode(decoded.payload, scale)
			case 2:
				err = b.decodeDense(decoded.payload, scale)
			case 3:
				err = b.decodeWay(decoded.payload)
			case 4:
				err = b.decodeRelation(decoded.payload)
			}
			if err != nil {
				return err
			}
		}
	}
	return nil
}

func (b *block) parseStringTable() error {
	table := b.stringTable
	for len(table) > 0 {
		entry, rest, err := nextField(table)
		if err != nil {
			return fmt.Errorf("pbf: StringTable: %w", err)
		}
		table = rest
		if entry.number == 1 {
			b.strings = append(b.strings, entry.payload)
		}
	}
	return nil
}

// decodeDense decodes a DenseNodes message: three delta-coded columns (id,
// lat, lon) and one flat list of tags in which a zero closes each node.
func (b *block) decodeDense(message []byte, scale coordScale) error {
	var idData, latData, lonData, tagData []byte
	for len(message) > 0 {
		decoded, rest, err := nextField(message)
		if err != nil {
			return fmt.Errorf("pbf: DenseNodes: %w", err)
		}
		message = rest
		switch decoded.number {
		case 1:
			idData, err = packedBytes(idData, decoded, "DenseNodes.id")
		case 8:
			latData, err = packedBytes(latData, decoded, "DenseNodes.lat")
		case 9:
			lonData, err = packedBytes(lonData, decoded, "DenseNodes.lon")
		case 10:
			tagData, err = packedBytes(tagData, decoded, "DenseNodes.keys_vals")
		}
		if err != nil {
			return err
		}
	}

	hasTags := len(tagData) > 0 // an empty list means no node of the group has tags
	stringCount := uint64(len(b.strings))
	var id, lat, lon int64
	for len(idData) > 0 {
		delta, size := binary.Uvarint(idData)
		if size <= 0 {
			return errTruncated
		}
		idData = idData[size:]
		id += zigzag(delta)

		delta, size = binary.Uvarint(latData)
		if size <= 0 {
			return errors.New("pbf: DenseNodes has fewer latitudes than ids")
		}
		latData = latData[size:]
		lat += zigzag(delta)

		delta, size = binary.Uvarint(lonData)
		if size <= 0 {
			return errors.New("pbf: DenseNodes has fewer longitudes than ids")
		}
		lonData = lonData[size:]
		lon += zigzag(delta)

		if err := b.appendNode(id, scale.apply(lat, scale.latOffset), scale.apply(lon, scale.lonOffset)); err != nil {
			return err
		}

		if hasTags {
			for {
				key, size := binary.Uvarint(tagData)
				if size <= 0 {
					return errors.New("pbf: DenseNodes.keys_vals ends before the last node")
				}
				tagData = tagData[size:]
				if key == 0 {
					break
				}
				value, size := binary.Uvarint(tagData)
				if size <= 0 {
					return errors.New("pbf: DenseNodes.keys_vals has a key without a value")
				}
				tagData = tagData[size:]
				if key >= stringCount || value >= stringCount {
					return errors.New("pbf: tag refers to a string outside the string table")
				}
				b.nodeTagRefs = append(b.nodeTagRefs, uint32(key), uint32(value))
			}
		}
		b.nodeTagEnds = append(b.nodeTagEnds, uint32(len(b.nodeTagRefs)/2))
	}
	if len(latData) > 0 || len(lonData) > 0 {
		return errors.New("pbf: DenseNodes has more coordinates than ids")
	}
	return nil
}

// decodeNode decodes a Node message, the non-dense encoding. Current writers
// use DenseNodes, but the format still allows this one.
func (b *block) decodeNode(message []byte, scale coordScale) error {
	var keyData, valueData []byte
	var id, lat, lon int64
	for len(message) > 0 {
		decoded, rest, err := nextField(message)
		if err != nil {
			return fmt.Errorf("pbf: Node: %w", err)
		}
		message = rest
		switch decoded.number {
		case 1:
			id = zigzag(decoded.varint)
		case 2:
			keyData, err = packedBytes(keyData, decoded, "Node.keys")
		case 3:
			valueData, err = packedBytes(valueData, decoded, "Node.vals")
		case 8:
			lat = zigzag(decoded.varint)
		case 9:
			lon = zigzag(decoded.varint)
		}
		if err != nil {
			return err
		}
	}
	if err := b.appendNode(id, scale.apply(lat, scale.latOffset), scale.apply(lon, scale.lonOffset)); err != nil {
		return err
	}
	var err error
	if b.nodeTagRefs, err = b.appendTagRefs(b.nodeTagRefs, keyData, valueData); err != nil {
		return err
	}
	b.nodeTagEnds = append(b.nodeTagEnds, uint32(len(b.nodeTagRefs)/2))
	return nil
}

// decodeWay decodes a Way message: an id, parallel key and value lists and a
// delta-coded list of node ids.
func (b *block) decodeWay(message []byte) error {
	var keyData, valueData, refData []byte
	var id int64
	for len(message) > 0 {
		decoded, rest, err := nextField(message)
		if err != nil {
			return fmt.Errorf("pbf: Way: %w", err)
		}
		message = rest
		switch decoded.number {
		case 1:
			id = int64(decoded.varint)
		case 2:
			keyData, err = packedBytes(keyData, decoded, "Way.keys")
		case 3:
			valueData, err = packedBytes(valueData, decoded, "Way.vals")
		case 8:
			refData, err = packedBytes(refData, decoded, "Way.refs")
		}
		if err != nil {
			return err
		}
	}

	b.wayIDs = append(b.wayIDs, id)
	var ref int64
	for len(refData) > 0 {
		delta, size := binary.Uvarint(refData)
		if size <= 0 {
			return errTruncated
		}
		refData = refData[size:]
		ref += zigzag(delta)
		b.wayRefs = append(b.wayRefs, ref)
	}
	b.wayRefEnds = append(b.wayRefEnds, uint32(len(b.wayRefs)))

	var err error
	if b.wayTagRefs, err = b.appendTagRefs(b.wayTagRefs, keyData, valueData); err != nil {
		return err
	}
	b.wayTagEnds = append(b.wayTagEnds, uint32(len(b.wayTagRefs)/2))
	return nil
}

// decodeRelation decodes a Relation message: an id, tags, and three parallel
// member lists (role, delta-coded id, type).
func (b *block) decodeRelation(message []byte) error {
	var keyData, valueData, roleData, idData, typeData []byte
	var id int64
	for len(message) > 0 {
		decoded, rest, err := nextField(message)
		if err != nil {
			return fmt.Errorf("pbf: Relation: %w", err)
		}
		message = rest
		switch decoded.number {
		case 1:
			id = int64(decoded.varint)
		case 2:
			keyData, err = packedBytes(keyData, decoded, "Relation.keys")
		case 3:
			valueData, err = packedBytes(valueData, decoded, "Relation.vals")
		case 8:
			roleData, err = packedBytes(roleData, decoded, "Relation.roles_sid")
		case 9:
			idData, err = packedBytes(idData, decoded, "Relation.memids")
		case 10:
			typeData, err = packedBytes(typeData, decoded, "Relation.types")
		}
		if err != nil {
			return err
		}
	}

	b.relIDs = append(b.relIDs, id)
	stringCount := uint64(len(b.strings))
	var memberID int64
	for len(idData) > 0 {
		delta, size := binary.Uvarint(idData)
		if size <= 0 {
			return errTruncated
		}
		idData = idData[size:]
		memberID += zigzag(delta)

		role, size := binary.Uvarint(roleData)
		if size <= 0 {
			return errors.New("pbf: Relation has fewer roles than members")
		}
		roleData = roleData[size:]
		if role >= stringCount {
			return errors.New("pbf: member role refers to a string outside the string table")
		}

		kind, size := binary.Uvarint(typeData)
		if size <= 0 {
			return errors.New("pbf: Relation has fewer member types than members")
		}
		typeData = typeData[size:]
		if kind > uint64(MemberRelation) {
			return fmt.Errorf("pbf: relation %d has a member of unknown type %d", id, kind)
		}

		b.relMemberIDs = append(b.relMemberIDs, memberID)
		b.relMemberTypes = append(b.relMemberTypes, uint8(kind))
		b.relMemberRoles = append(b.relMemberRoles, uint32(role))
	}
	if len(roleData) > 0 || len(typeData) > 0 {
		return errors.New("pbf: Relation has more roles or member types than members")
	}
	b.relMemberEnds = append(b.relMemberEnds, uint32(len(b.relMemberIDs)))

	var err error
	if b.relTagRefs, err = b.appendTagRefs(b.relTagRefs, keyData, valueData); err != nil {
		return err
	}
	b.relTagEnds = append(b.relTagEnds, uint32(len(b.relTagRefs)/2))
	return nil
}

// appendTagRefs appends the (key, value) string-table indexes of two parallel
// packed lists to refs.
func (b *block) appendTagRefs(refs []uint32, keyData, valueData []byte) ([]uint32, error) {
	stringCount := uint64(len(b.strings))
	for len(keyData) > 0 {
		key, size := binary.Uvarint(keyData)
		if size <= 0 {
			return refs, errTruncated
		}
		keyData = keyData[size:]
		value, size := binary.Uvarint(valueData)
		if size <= 0 {
			return refs, errors.New("pbf: entity has more keys than values")
		}
		valueData = valueData[size:]
		if key >= stringCount || value >= stringCount {
			return refs, errors.New("pbf: tag refers to a string outside the string table")
		}
		refs = append(refs, uint32(key), uint32(value))
	}
	if len(valueData) > 0 {
		return refs, errors.New("pbf: entity has more values than keys")
	}
	return refs, nil
}

func (b *block) appendNode(id, latE7, lonE7 int64) error {
	if latE7 < -maxLatE7 || latE7 > maxLatE7 || lonE7 < -maxLonE7 || lonE7 > maxLonE7 {
		return fmt.Errorf("pbf: node %d has coordinates out of range", id)
	}
	b.nodeIDs = append(b.nodeIDs, id)
	b.lats = append(b.lats, int32(latE7))
	b.lons = append(b.lons, int32(lonE7))
	return nil
}

// appendTags turns string-table index pairs into Tags that alias the block.
func (b *block) appendTags(dst []Tag, refs []uint32, start, end uint32) []Tag {
	for t := start; t < end; t++ {
		dst = append(dst, Tag{Key: b.strings[refs[2*t]], Value: b.strings[refs[2*t+1]]})
	}
	return dst
}

// emitNodes calls visit for every node of the block, in file order.
func (b *block) emitNodes(node *Node, visit NodeFunc) error {
	tagStart := uint32(0)
	for i, id := range b.nodeIDs {
		tagEnd := b.nodeTagEnds[i]
		node.ID = id
		node.LatE7 = b.lats[i]
		node.LonE7 = b.lons[i]
		node.Tags = b.appendTags(node.Tags[:0], b.nodeTagRefs, tagStart, tagEnd)
		tagStart = tagEnd
		if err := visit(node); err != nil {
			return err
		}
	}
	return nil
}

// emitWays calls visit for every way of the block, in file order.
func (b *block) emitWays(way *Way, visit WayFunc) error {
	refStart, tagStart := uint32(0), uint32(0)
	for i, id := range b.wayIDs {
		refEnd, tagEnd := b.wayRefEnds[i], b.wayTagEnds[i]
		way.ID = id
		way.Refs = b.wayRefs[refStart:refEnd:refEnd]
		way.Tags = b.appendTags(way.Tags[:0], b.wayTagRefs, tagStart, tagEnd)
		refStart, tagStart = refEnd, tagEnd
		if err := visit(way); err != nil {
			return err
		}
	}
	return nil
}

// emitRelations calls visit for every relation of the block, in file order.
func (b *block) emitRelations(relation *Relation, visit RelationFunc) error {
	memberStart, tagStart := uint32(0), uint32(0)
	for i, id := range b.relIDs {
		memberEnd, tagEnd := b.relMemberEnds[i], b.relTagEnds[i]
		relation.ID = id
		relation.Members = relation.Members[:0]
		for m := memberStart; m < memberEnd; m++ {
			relation.Members = append(relation.Members, Member{
				Type: MemberType(b.relMemberTypes[m]),
				ID:   b.relMemberIDs[m],
				Role: b.strings[b.relMemberRoles[m]],
			})
		}
		relation.Tags = b.appendTags(relation.Tags[:0], b.relTagRefs, tagStart, tagEnd)
		memberStart, tagStart = memberEnd, tagEnd
		if err := visit(relation); err != nil {
			return err
		}
	}
	return nil
}

// taggedNodeCount returns how many nodes of the block have at least one tag.
func (b *block) taggedNodeCount() uint64 {
	tagged := uint64(0)
	previous := uint32(0)
	for _, end := range b.nodeTagEnds {
		if end != previous {
			tagged++
		}
		previous = end
	}
	return tagged
}
