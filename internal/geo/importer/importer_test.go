package importer

import (
	"bytes"
	"context"
	"fmt"
	"math/rand"
	"os"
	"reflect"
	"strings"
	"testing"

	"portfolio/internal/geo/nodestore"
	"portfolio/internal/geo/pbf"
	"portfolio/internal/geo/pbf/pbftest"
	"portfolio/internal/geo/relstore"
	"portfolio/internal/geo/tags"
	"portfolio/internal/geo/waystore"
)

// sampleFile returns nodes with ascending ids, about one in 40 tagged, and
// ways that reference them: open, closed, with tags, with references to
// nodes that do not exist, and without any reference at all.
func sampleFile(nodeCount, wayCount int, seed int64) ([]pbftest.Node, []pbftest.Way) {
	random := rand.New(rand.NewSource(seed))
	nodes := make([]pbftest.Node, 0, nodeCount)
	id := int64(500)
	for len(nodes) < nodeCount {
		id += int64(1 + random.Intn(900))
		node := pbftest.Node{ID: id, LatE7: int32(random.Intn(1_000_000) - 340_000_000), LonE7: int32(random.Intn(1_000_000) - 740_000_000)}
		if random.Intn(40) == 0 {
			node.Tags = [][2]string{{"amenity", fmt.Sprintf("kind %d", random.Intn(9))}, {"name", fmt.Sprintf("Lugar %d", len(nodes))}}
		}
		nodes = append(nodes, node)
	}

	ways := make([]pbftest.Way, 0, wayCount)
	wayID := int64(10)
	for len(ways) < wayCount {
		wayID += int64(1 + random.Intn(300))
		way := pbftest.Way{ID: wayID}
		start := random.Intn(len(nodes))
		for length := random.Intn(25); length > 0 && start < len(nodes); length-- {
			way.Refs = append(way.Refs, nodes[start].ID)
			start += 1 + random.Intn(2)
		}
		switch random.Intn(6) {
		case 0:
			if len(way.Refs) > 2 {
				way.Refs = append(way.Refs, way.Refs[0]) // closed
			}
		case 1:
			way.Refs = append(way.Refs, nodes[len(nodes)-1].ID+1000+int64(len(ways))) // a node outside the file
		}
		for t := random.Intn(3); t > 0; t-- {
			way.Tags = append(way.Tags, [2]string{fmt.Sprintf("k%d", random.Intn(12)), fmt.Sprintf("valor %d", random.Intn(400))})
		}
		ways = append(ways, way)
	}
	return nodes, ways
}

// sampleRelations returns relations with ascending ids whose members are
// nodes and ways of the sample, objects that are not in it, and other
// relations: bus routes with stops and roles, and relations with no member.
func sampleRelations(nodes []pbftest.Node, ways []pbftest.Way, count int, seed int64) []pbftest.Relation {
	random := rand.New(rand.NewSource(seed))
	roles := []string{"", "", "stop", "platform", "forward", "outer", "papel raro"}
	relations := make([]pbftest.Relation, 0, count)
	id := int64(3)
	for len(relations) < count {
		id += int64(1 + random.Intn(200))
		relation := pbftest.Relation{ID: id}
		for length := random.Intn(30); length > 0; length-- {
			member := pbftest.Member{Role: roles[random.Intn(len(roles))]}
			switch random.Intn(8) {
			case 0, 1, 2:
				member.Type, member.ID = 0, nodes[random.Intn(len(nodes))].ID
			case 3, 4, 5:
				if len(ways) > 0 {
					member.Type, member.ID = 1, ways[random.Intn(len(ways))].ID
				}
			case 6:
				member.Type, member.ID = 2, int64(1+random.Intn(int(id)+500)) // another relation, maybe a later one
			case 7:
				member.Type, member.ID = 1, 9_000_000_000+int64(random.Intn(1000)) // a way outside the file
			}
			relation.Members = append(relation.Members, member)
		}
		if random.Intn(3) > 0 {
			relation.Tags = [][2]string{{"type", "route"}, {"route", "bus"}, {"ref", fmt.Sprintf("%03d", random.Intn(900))}}
		}
		relations = append(relations, relation)
	}
	return relations
}

// toMembers converts the members of a test relation to the form the store
// returns them in.
func toMembers(members []pbftest.Member) []relstore.Member {
	var list []relstore.Member
	for _, member := range members {
		list = append(list, relstore.Member{Type: relstore.MemberType(member.Type), ID: member.ID, Role: member.Role})
	}
	return list
}

func toTags(pairs [][2]string) []tags.Tag {
	var list []tags.Tag
	for _, pair := range pairs {
		list = append(list, tags.Tag{Key: pair[0], Value: pair[1]})
	}
	return list
}

func TestImport(t *testing.T) {
	nodes, ways := sampleFile(20_000, 6_000, 9)
	relations := sampleRelations(nodes, ways, 1_500, 10)
	file, err := pbftest.EncodeBytes(nodes, pbftest.Options{
		Dense: true, Compress: true, NodesPerBlock: 3000, Sorted: true, Ways: ways, WaysPerBlock: 700,
		Relations: relations, RelationsPerBlock: 400,
	})
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	progressCalls := 0
	stats, err := Import(context.Background(), bytes.NewReader(file), dir, Options{
		Source:        "sample",
		ProgressEvery: 5_000,
		Progress:      func(uint64, uint64, uint64) { progressCalls++ },
	})
	if err != nil {
		t.Fatal(err)
	}

	// What the stores must hold, computed straight from the input.
	nodeByID := make(map[int64]pbftest.Node, len(nodes))
	for _, node := range nodes {
		nodeByID[node.ID] = node
	}
	var wantClosed, wantPoints, wantMissing, wantWaysMissing uint64
	wantGeometry := make([][]waystore.Point, len(ways))
	wantClosedFlag := make([]bool, len(ways))
	for i, way := range ways {
		refs := way.Refs
		if len(refs) >= 2 && refs[0] == refs[len(refs)-1] {
			wantClosedFlag[i] = true
			wantClosed++
			refs = refs[:len(refs)-1]
		}
		missing := 0
		for _, ref := range refs {
			node, ok := nodeByID[ref]
			if !ok {
				missing++
				continue
			}
			wantGeometry[i] = append(wantGeometry[i], waystore.Point{LatE7: node.LatE7, LonE7: node.LonE7})
		}
		wantPoints += uint64(len(wantGeometry[i]))
		if missing > 0 {
			wantMissing += uint64(missing)
			wantWaysMissing++
		}
	}
	if wantClosed == 0 || wantMissing == 0 {
		t.Fatal("the sample must contain closed ways and missing references")
	}
	if stats.Nodes != uint64(len(nodes)) || stats.Ways != uint64(len(ways)) || stats.ClosedWays != wantClosed ||
		stats.WayPoints != wantPoints || stats.MissingRefs != wantMissing || stats.WaysWithMissingRefs != wantWaysMissing {
		t.Fatalf("stats %+v; want %d nodes, %d ways, %d closed, %d points, %d missing refs in %d ways",
			stats, len(nodes), len(ways), wantClosed, wantPoints, wantMissing, wantWaysMissing)
	}
	wantMembers := uint64(0)
	for _, relation := range relations {
		wantMembers += uint64(len(relation.Members))
	}
	if stats.Relations != uint64(len(relations)) || stats.RelationMembers != wantMembers {
		t.Fatalf("stats: %d relations with %d members; want %d with %d", stats.Relations, stats.RelationMembers, len(relations), wantMembers)
	}
	if progressCalls != (len(nodes)+len(ways)+len(relations))/5_000 {
		t.Fatalf("%d progress calls", progressCalls)
	}

	nodeStore, err := nodestore.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer nodeStore.Close()
	if err := nodeStore.Verify(); err != nil {
		t.Fatal(err)
	}
	if nodeStore.Len() != len(nodes) || nodeStore.Source() != "sample" {
		t.Fatalf("node store: %d nodes, source %q", nodeStore.Len(), nodeStore.Source())
	}
	for _, want := range nodes {
		got, found := nodeStore.Find(want.ID)
		if !found || got.LatE7 != want.LatE7 || got.LonE7 != want.LonE7 || got.HasTags != (len(want.Tags) > 0) {
			t.Fatalf("node %d: %+v, %v", want.ID, got, found)
		}
		nodeTags, err := nodeStore.Tags(want.ID)
		if err != nil || !reflect.DeepEqual(nodeTags, toTags(want.Tags)) {
			t.Fatalf("node %d tags: %v, %v", want.ID, nodeTags, err)
		}
	}

	wayStore, err := waystore.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer wayStore.Close()
	if err := wayStore.Verify(); err != nil {
		t.Fatal(err)
	}
	if wayStore.Len() != len(ways) || wayStore.PointCount() != wantPoints || wayStore.Source() != "sample" {
		t.Fatalf("way store: %d ways, %d points, source %q", wayStore.Len(), wayStore.PointCount(), wayStore.Source())
	}
	for i, want := range ways {
		got, found, err := wayStore.Find(want.ID, nil)
		if err != nil || !found || got.Closed != wantClosedFlag[i] || !reflect.DeepEqual(got.Points, wantGeometry[i]) {
			t.Fatalf("way %d: %+v, %v, %v; want closed=%v points=%v", want.ID, got, found, err, wantClosedFlag[i], wantGeometry[i])
		}
		wayTags, err := wayStore.Tags(want.ID)
		if err != nil || !reflect.DeepEqual(wayTags, toTags(want.Tags)) {
			t.Fatalf("way %d tags: %v, %v", want.ID, wayTags, err)
		}
	}

	relationStore, err := relstore.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer relationStore.Close()
	if err := relationStore.Verify(); err != nil {
		t.Fatal(err)
	}
	if relationStore.Len() != len(relations) || relationStore.MemberCount() != wantMembers || relationStore.Source() != "sample" {
		t.Fatalf("relation store: %d relations, %d members, source %q", relationStore.Len(), relationStore.MemberCount(), relationStore.Source())
	}
	for _, want := range relations {
		got, found, err := relationStore.Find(want.ID, nil)
		if err != nil || !found || !reflect.DeepEqual(got.Members, toMembers(want.Members)) {
			t.Fatalf("relation %d: %+v, %v, %v; want members %v", want.ID, got, found, err, want.Members)
		}
		relationTags, err := relationStore.Tags(want.ID)
		if err != nil || !reflect.DeepEqual(relationTags, toTags(want.Tags)) {
			t.Fatalf("relation %d tags: %v, %v", want.ID, relationTags, err)
		}
	}
}

func TestImportWithoutWays(t *testing.T) {
	nodes, _ := sampleFile(300, 0, 1)
	file, err := pbftest.EncodeBytes(nodes, pbftest.Options{Dense: true, Sorted: true})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if _, err := Import(context.Background(), bytes.NewReader(file), dir, Options{}); err != nil {
		t.Fatal(err)
	}
	nodeStore, err := nodestore.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer nodeStore.Close()
	wayStore, err := waystore.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer wayStore.Close()
	relationStore, err := relstore.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer relationStore.Close()
	if nodeStore.Len() != 300 || wayStore.Len() != 0 || relationStore.Len() != 0 {
		t.Fatalf("%d nodes, %d ways, %d relations", nodeStore.Len(), wayStore.Len(), relationStore.Len())
	}
}

// Relations right after the nodes, with no way in between.
func TestImportRelationsWithoutWays(t *testing.T) {
	nodes, _ := sampleFile(300, 0, 1)
	relations := sampleRelations(nodes, nil, 40, 2)
	file, err := pbftest.EncodeBytes(nodes, pbftest.Options{Dense: true, Sorted: true, Relations: relations})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	stats, err := Import(context.Background(), bytes.NewReader(file), dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	wayStore, err := waystore.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer wayStore.Close()
	relationStore, err := relstore.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer relationStore.Close()
	if err := relationStore.Verify(); err != nil {
		t.Fatal(err)
	}
	if stats.Ways != 0 || wayStore.Len() != 0 || stats.Relations != 40 || relationStore.Len() != 40 {
		t.Fatalf("%d ways and %d relations imported; stores hold %d and %d", stats.Ways, stats.Relations, wayStore.Len(), relationStore.Len())
	}
}

// A failed import must not leave anything that opens as a finished store.
func TestFailedImportLeavesNoStore(t *testing.T) {
	nodes, ways := sampleFile(4_000, 800, 2)
	relations := sampleRelations(nodes, ways, 300, 3)
	valid, err := pbftest.EncodeBytes(nodes, pbftest.Options{Dense: true, Compress: true, NodesPerBlock: 500, Sorted: true, Ways: ways, WaysPerBlock: 100})
	if err != nil {
		t.Fatal(err)
	}
	withRelations, err := pbftest.EncodeBytes(nodes, pbftest.Options{
		Dense: true, Compress: true, NodesPerBlock: 500, Sorted: true, Ways: ways, WaysPerBlock: 100, Relations: relations, RelationsPerBlock: 50,
	})
	if err != nil {
		t.Fatal(err)
	}
	nodesOnly, err := pbftest.EncodeBytes(nodes, pbftest.Options{Dense: true, Compress: true, NodesPerBlock: 500})
	if err != nil {
		t.Fatal(err)
	}
	unsortedIDs, _ := pbftest.EncodeBytes([]pbftest.Node{{ID: 10}, {ID: 9}}, pbftest.Options{Dense: true})
	descendingWays, _ := pbftest.EncodeBytes(nodes, pbftest.Options{Dense: true, Ways: []pbftest.Way{{ID: 9}, {ID: 8}}})

	// Nodes, one way, then nodes again.
	header, _ := pbftest.EncodeBytes(nil, pbftest.Options{})
	moreNodes, _ := pbftest.EncodeBytes([]pbftest.Node{{ID: nodes[len(nodes)-1].ID + 5}}, pbftest.Options{Dense: true})
	nodesAfterWays, _ := pbftest.EncodeBytes(nodes, pbftest.Options{Dense: true, WayBlocks: 1})
	nodesAfterWays = append(nodesAfterWays, moreNodes[len(header):]...)

	// The same with relations in the middle of the file.
	oneRelation := []pbftest.Relation{{ID: 7, Members: []pbftest.Member{{Type: 1, ID: 1}}}}
	descendingRelations, _ := pbftest.EncodeBytes(nodes, pbftest.Options{Dense: true, Ways: ways, Relations: []pbftest.Relation{{ID: 9}, {ID: 8}}})
	throughRelations, _ := pbftest.EncodeBytes(nodes, pbftest.Options{Dense: true, Ways: ways, Relations: oneRelation})
	waysAfterRelations := append(append([]byte(nil), throughRelations...), pbftest.BlobWith("OSMData", pbftest.WayBlock(ways[len(ways)-1].ID+5), false)...)
	nodesAfterRelations := append(append([]byte(nil), throughRelations...), moreNodes[len(header):]...)

	cases := []struct {
		name          string
		input         []byte
		want          string
		nodeStoreOpen bool // the node store was already complete when the failure happened
		wayStoreOpen  bool // and so was the way store
	}{
		{"truncated in the nodes", nodesOnly[:len(nodesOnly)/2], "unexpected EOF", false, false},
		{"truncated in the ways", valid[:len(valid)-40], "unexpected EOF", true, false},
		{"truncated in the relations", withRelations[:len(withRelations)-40], "unexpected EOF", true, true},
		{"node ids out of order", unsortedIDs, "sorted by id", false, false},
		{"way ids out of order", descendingWays, "sorted by id", true, false},
		{"relation ids out of order", descendingRelations, "sorted by id", true, true},
		{"nodes after ways", nodesAfterWays, "after the first way", true, false},
		{"nodes after relations", nodesAfterRelations, "after the first way or relation", true, true},
		{"ways after relations", waysAfterRelations, "after the first relation", true, true},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			_, err := Import(context.Background(), bytes.NewReader(test.input), dir, Options{Workers: 2})
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("Import error = %v, want one mentioning %q", err, test.want)
			}
			if store, err := relstore.Open(dir); err == nil {
				store.Close()
				t.Fatal("a failed import left a relation store that opens")
			}
			wayStore, err := waystore.Open(dir)
			if err == nil {
				defer wayStore.Close()
			}
			if (err == nil) != test.wayStoreOpen {
				t.Fatalf("way store opens: %v, want %v (%v)", err == nil, test.wayStoreOpen, err)
			}
			store, err := nodestore.Open(dir)
			if err == nil {
				defer store.Close()
			}
			if (err == nil) != test.nodeStoreOpen {
				t.Fatalf("node store opens: %v, want %v (%v)", err == nil, test.nodeStoreOpen, err)
			}
		})
	}
}

// Importing into a folder that already holds stores replaces them, and a
// rebuild that fails leaves neither the old stores nor partial new ones.
func TestRebuildInTheSameFolder(t *testing.T) {
	encode := func(nodeCount, wayCount, relationCount int, seed int64) []byte {
		nodes, ways := sampleFile(nodeCount, wayCount, seed)
		file, err := pbftest.EncodeBytes(nodes, pbftest.Options{
			Dense: true, Compress: true, NodesPerBlock: 500, Sorted: true, Ways: ways, WaysPerBlock: 100,
			Relations: sampleRelations(nodes, ways, relationCount, seed), RelationsPerBlock: 50,
		})
		if err != nil {
			t.Fatal(err)
		}
		return file
	}
	counts := func(dir string) (nodes, ways, relations int, err error) {
		nodeStore, err := nodestore.Open(dir)
		if err != nil {
			return 0, 0, 0, err
		}
		defer nodeStore.Close()
		wayStore, err := waystore.Open(dir)
		if err != nil {
			return 0, 0, 0, err
		}
		defer wayStore.Close()
		relationStore, err := relstore.Open(dir)
		if err != nil {
			return 0, 0, 0, err
		}
		defer relationStore.Close()
		if err := nodeStore.Verify(); err != nil {
			return 0, 0, 0, err
		}
		if err := wayStore.Verify(); err != nil {
			return 0, 0, 0, err
		}
		if err := relationStore.Verify(); err != nil {
			return 0, 0, 0, err
		}
		return nodeStore.Len(), wayStore.Len(), relationStore.Len(), nil
	}

	dir := t.TempDir()
	big := encode(6_000, 1_500, 300, 3)
	if _, err := Import(context.Background(), bytes.NewReader(big), dir, Options{}); err != nil {
		t.Fatal(err)
	}

	// A smaller file over the bigger build: nothing of the old one may remain.
	if _, err := Import(context.Background(), bytes.NewReader(encode(2_000, 400, 80, 4)), dir, Options{}); err != nil {
		t.Fatal(err)
	}
	if nodes, ways, relations, err := counts(dir); err != nil || nodes != 2_000 || ways != 400 || relations != 80 {
		t.Fatalf("after the rebuild: %d nodes, %d ways, %d relations, %v", nodes, ways, relations, err)
	}

	// A rebuild that fails while still reading nodes.
	if _, err := Import(context.Background(), bytes.NewReader(big[:len(big)/4]), dir, Options{}); err == nil {
		t.Fatal("import of a truncated file succeeded")
	}
	if store, err := nodestore.Open(dir); err == nil {
		store.Close()
		t.Fatal("the node store still opens after a failed rebuild")
	}
	if store, err := waystore.Open(dir); err == nil {
		store.Close()
		t.Fatal("the way store of the previous build still opens after a failed rebuild")
	}
	if store, err := relstore.Open(dir); err == nil {
		store.Close()
		t.Fatal("the relation store of the previous build still opens after a failed rebuild")
	}

	// And the folder is still good for the next successful build.
	if _, err := Import(context.Background(), bytes.NewReader(big), dir, Options{}); err != nil {
		t.Fatal(err)
	}
	if nodes, ways, relations, err := counts(dir); err != nil || nodes != 6_000 || ways != 1_500 || relations != 300 {
		t.Fatalf("after the final rebuild: %d nodes, %d ways, %d relations, %v", nodes, ways, relations, err)
	}
}

// TestImportRealFile imports the .osm.pbf named by GEO_TEST_PBF and checks
// every node, way and relation of the file against the finished stores.
// Example:
//
//	GEO_TEST_PBF=~/osm/brazil-latest.osm.pbf go test ./internal/geo/importer -run RealFile -v -timeout 2h
func TestImportRealFile(t *testing.T) {
	path := os.Getenv("GEO_TEST_PBF")
	if path == "" {
		t.Skip("set GEO_TEST_PBF to an .osm.pbf file to run this test")
	}
	input, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()

	dir := t.TempDir()
	stats, err := Import(context.Background(), input, dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	nodeStore, err := nodestore.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer nodeStore.Close()
	wayStore, err := waystore.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer wayStore.Close()
	if err := nodeStore.Verify(); err != nil {
		t.Fatal(err)
	}
	if err := wayStore.Verify(); err != nil {
		t.Fatal(err)
	}
	relationStore, err := relstore.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer relationStore.Close()
	if err := relationStore.Verify(); err != nil {
		t.Fatal(err)
	}
	t.Logf("%d nodes (%d tagged), %d ways (%d closed, %d points), %d missing references in %d ways, %d relations (%d members)",
		stats.Nodes, stats.TaggedNodes, stats.Ways, stats.ClosedWays, stats.WayPoints, stats.MissingRefs, stats.WaysWithMissingRefs,
		stats.Relations, stats.RelationMembers)

	// Second pass over the file: every entity must come back from the stores
	// exactly as decoded.
	if _, err := input.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	var checkedNodes, checkedWays, checkedRelations uint64
	var buffer []waystore.Point
	var memberBuffer []relstore.Member
	_, err = pbf.Read(context.Background(), input, pbf.Options{}, pbf.Visitor{
		Node: func(node *pbf.Node) error {
			got, found := nodeStore.Find(node.ID)
			if !found || got.LatE7 != node.LatE7 || got.LonE7 != node.LonE7 || got.HasTags != (len(node.Tags) > 0) {
				return fmt.Errorf("node %d: store has %+v (found %v)", node.ID, got, found)
			}
			if len(node.Tags) > 0 {
				stored, err := nodeStore.Tags(node.ID)
				if err != nil || !sameTags(stored, node.Tags) {
					return fmt.Errorf("node %d: tags differ (%v)", node.ID, err)
				}
			}
			checkedNodes++
			return nil
		},
		Way: func(way *pbf.Way) error {
			got, found, err := wayStore.Find(way.ID, buffer[:0])
			if err != nil || !found {
				return fmt.Errorf("way %d: found %v, %v", way.ID, found, err)
			}
			buffer = got.Points
			refs := way.Refs
			closed := len(refs) >= 2 && refs[0] == refs[len(refs)-1]
			if closed {
				refs = refs[:len(refs)-1]
			}
			index := 0
			for _, ref := range refs {
				node, ok := nodeStore.Find(ref)
				if !ok {
					continue
				}
				if index >= len(got.Points) || got.Points[index] != (waystore.Point{LatE7: node.LatE7, LonE7: node.LonE7}) {
					return fmt.Errorf("way %d: point %d differs from node %d", way.ID, index, ref)
				}
				index++
			}
			if index != len(got.Points) || got.Closed != closed {
				return fmt.Errorf("way %d: %d points stored, %d expected; closed %v, expected %v", way.ID, len(got.Points), index, got.Closed, closed)
			}
			stored, err := wayStore.Tags(way.ID)
			if err != nil || !sameTags(stored, way.Tags) {
				return fmt.Errorf("way %d: tags differ (%v)", way.ID, err)
			}
			checkedWays++
			return nil
		},
		Relation: func(relation *pbf.Relation) error {
			got, found, err := relationStore.Find(relation.ID, memberBuffer[:0])
			if err != nil || !found {
				return fmt.Errorf("relation %d: found %v, %v", relation.ID, found, err)
			}
			memberBuffer = got.Members
			if len(got.Members) != len(relation.Members) {
				return fmt.Errorf("relation %d: %d members stored, %d expected", relation.ID, len(got.Members), len(relation.Members))
			}
			for i, member := range relation.Members {
				stored := got.Members[i]
				if uint8(stored.Type) != uint8(member.Type) || stored.ID != member.ID || stored.Role != string(member.Role) {
					return fmt.Errorf("relation %d: member %d is %+v, expected %s %d %q", relation.ID, i, stored, relstore.MemberType(member.Type), member.ID, member.Role)
				}
			}
			stored, err := relationStore.Tags(relation.ID)
			if err != nil || !sameTags(stored, relation.Tags) {
				return fmt.Errorf("relation %d: tags differ (%v)", relation.ID, err)
			}
			checkedRelations++
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if checkedNodes != stats.Nodes || checkedWays != stats.Ways || checkedRelations != stats.Relations ||
		uint64(nodeStore.Len()) != stats.Nodes || uint64(wayStore.Len()) != stats.Ways || uint64(relationStore.Len()) != stats.Relations {
		t.Fatalf("checked %d nodes, %d ways and %d relations; imported %d, %d and %d",
			checkedNodes, checkedWays, checkedRelations, stats.Nodes, stats.Ways, stats.Relations)
	}
}

func sameTags(stored []tags.Tag, decoded []pbf.Tag) bool {
	if len(stored) != len(decoded) {
		return false
	}
	for i, tag := range decoded {
		if stored[i].Key != string(tag.Key) || stored[i].Value != string(tag.Value) {
			return false
		}
	}
	return true
}
