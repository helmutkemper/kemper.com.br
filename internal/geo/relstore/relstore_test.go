package relstore

import (
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type testRelation struct {
	id      int64
	members []Member
	tags    []Tag
}

// buildStore writes the relations into a temporary directory and opens the
// result.
func buildStore(t testing.TB, relations []testRelation) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	writer, err := Create(dir)
	if err != nil {
		t.Fatal(err)
	}
	writer.Source = "test"
	for _, relation := range relations {
		if err := writer.Add(relation.id, relation.members, relation.tags); err != nil {
			t.Fatalf("Add(%d): %v", relation.id, err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	return store, dir
}

// randomRelations generates relations shaped like bus routes: runs of ways
// with nearby ids, mixed with stops that carry roles.
func randomRelations(count int, seed int64) []testRelation {
	random := rand.New(rand.NewSource(seed))
	roles := []string{"", "", "", "stop", "platform", "forward", "backward", "outer", "inner", "papel raro"}
	relations := make([]testRelation, 0, count)
	id := int64(10)
	for len(relations) < count {
		id += int64(1 + random.Intn(300))
		relation := testRelation{id: id}
		memberID := int64(random.Intn(1_000_000_000))
		for n := random.Intn(40); n > 0; n-- {
			memberID += int64(random.Intn(2001) - 1000)
			if memberID < 0 {
				memberID = 0
			}
			relation.members = append(relation.members, Member{
				Type: MemberType(random.Intn(3)),
				ID:   memberID,
				Role: roles[random.Intn(len(roles))],
			})
		}
		for n := random.Intn(5); n > 0; n-- {
			relation.tags = append(relation.tags, Tag{Key: fmt.Sprintf("key%d", random.Intn(25)), Value: fmt.Sprintf("valor %d", random.Intn(2000))})
		}
		relations = append(relations, relation)
	}
	return relations
}

func sameMembers(got, want []Member) bool {
	return len(got) == len(want) && (len(got) == 0 || reflect.DeepEqual(got, want))
}

func sameTags(got, want []Tag) bool {
	return len(got) == len(want) && (len(got) == 0 || reflect.DeepEqual(got, want))
}

func TestStoreRoundTrip(t *testing.T) {
	relations := []testRelation{
		{id: 0}, // no members, no tags
		{id: 1, members: []Member{{Type: MemberNode, ID: 0}}},
		{id: 255, members: []Member{
			{Type: MemberWay, ID: MaxMemberID, Role: "outer"}, // the largest and smallest ids next to each other
			{Type: MemberNode, ID: 0, Role: "stop"},
			{Type: MemberRelation, ID: MaxMemberID},
		}, tags: []Tag{{Key: "type", Value: "multipolygon"}, {Key: "name", Value: "Praça da Sé"}}},
		{id: 256, members: []Member{
			{Type: MemberNode, ID: 4_000_000_001, Role: "stop"},
			{Type: MemberWay, ID: 120_000_000, Role: ""},
			{Type: MemberWay, ID: 120_000_007, Role: "forward"},
			{Type: MemberNode, ID: 4_000_000_009, Role: "platform_exit_only"},
		}, tags: []Tag{{Key: "type", Value: "route"}, {Key: "route", Value: "bus"}, {Key: "ref", Value: "042"}, {Key: "empty", Value: ""}}},
	}
	// Enough relations to cross many offset groups, and one with far more
	// members than a memory page holds.
	for _, relation := range randomRelations(5_000, 1) {
		relation.id += 1000
		relations = append(relations, relation)
	}
	long := testRelation{id: relations[len(relations)-1].id + 7}
	for i := 0; i < 30_000; i++ {
		long.members = append(long.members, Member{Type: MemberWay, ID: int64(500_000_000 + i*3), Role: "outer"})
	}
	relations = append(relations, long, testRelation{id: 19_000_000, tags: []Tag{{Key: "type", Value: "site"}}})

	store, _ := buildStore(t, relations)
	if err := store.Verify(); err != nil {
		t.Fatalf("Verify: %v", err)
	}
	totalMembers := uint64(0)
	for _, relation := range relations {
		totalMembers += uint64(len(relation.members))
	}
	if store.Len() != len(relations) || store.MaxID() != 19_000_000 || store.MemberCount() != totalMembers || store.Source() != "test" {
		t.Fatalf("Len=%d MaxID=%d MemberCount=%d Source=%q", store.Len(), store.MaxID(), store.MemberCount(), store.Source())
	}

	present := make(map[int64]bool, len(relations))
	var buffer []Member
	for position, want := range relations {
		present[want.id] = true

		got, found, err := store.Find(want.id, buffer[:0])
		if err != nil || !found || got.ID != want.id || !sameMembers(got.Members, want.members) {
			t.Fatalf("Find(%d) = %+v, %v, %v; want %+v", want.id, got, found, err, want)
		}
		buffer = got.Members

		at, ok, err := store.At(position, nil)
		if err != nil || !ok || at.ID != want.id || !sameMembers(at.Members, want.members) {
			t.Fatalf("At(%d) = %+v, %v, %v", position, at, ok, err)
		}
		if got, ok := store.Position(want.id); !ok || got != position {
			t.Fatalf("Position(%d) = %d, %v; want %d", want.id, got, ok, position)
		}

		relationTags, err := store.Tags(want.id)
		if err != nil || !sameTags(relationTags, want.tags) {
			t.Fatalf("Tags(%d) = %v, %v; want %v", want.id, relationTags, err, want.tags)
		}
		if relationTags, err = store.TagsAt(position); err != nil || !sameTags(relationTags, want.tags) {
			t.Fatalf("TagsAt(%d) = %v, %v; want %v", position, relationTags, err, want.tags)
		}
	}

	// Find appends to the buffer it is given and leaves what is there alone.
	prefix := []Member{{Type: MemberRelation, ID: 9, Role: "kept"}}
	appended, _, _ := store.Find(256, prefix)
	if len(appended.Members) != 5 || appended.Members[0] != (Member{Type: MemberRelation, ID: 9, Role: "kept"}) {
		t.Fatalf("Find did not append to the buffer: %v", appended.Members)
	}

	for _, relation := range relations {
		for _, candidate := range []int64{relation.id - 1, relation.id + 1, relation.id + 256} {
			if present[candidate] {
				continue
			}
			if _, found, err := store.Find(candidate, nil); found || err != nil {
				t.Fatalf("Find(%d) = %v, %v for a relation that was never added", candidate, found, err)
			}
			if relationTags, err := store.Tags(candidate); relationTags != nil || err != nil {
				t.Fatalf("Tags(%d) = %v, %v for a relation that was never added", candidate, relationTags, err)
			}
		}
	}
	for _, position := range []int{-1, len(relations)} {
		if _, ok, err := store.At(position, nil); ok || err != nil {
			t.Fatalf("At(%d) = %v, %v", position, ok, err)
		}
		if relationTags, err := store.TagsAt(position); relationTags != nil || err != nil {
			t.Fatalf("TagsAt(%d) = %v, %v", position, relationTags, err)
		}
	}
}

func TestEach(t *testing.T) {
	relations := randomRelations(3_000, 4)
	store, _ := buildStore(t, relations)

	next := 0
	err := store.Each(func(position int, relation Relation, relationTags []Tag) bool {
		want := relations[next]
		if position != next || relation.ID != want.id || !sameMembers(relation.Members, want.members) || !sameTags(relationTags, want.tags) {
			t.Fatalf("Each visit %d = position %d, %+v, %v; want %+v", next, position, relation, relationTags, want)
		}
		next++
		return true
	})
	if err != nil || next != len(relations) {
		t.Fatalf("Each visited %d of %d relations, err = %v", next, len(relations), err)
	}

	// Returning false stops the scan.
	visits := 0
	if err := store.Each(func(int, Relation, []Tag) bool { visits++; return visits < 10 }); err != nil || visits != 10 {
		t.Fatalf("Each visited %d relations after being told to stop at 10, err = %v", visits, err)
	}
}

func TestEmptyStore(t *testing.T) {
	store, _ := buildStore(t, nil)
	if err := store.Verify(); err != nil {
		t.Fatal(err)
	}
	if store.Len() != 0 || store.MaxID() != -1 || store.MemberCount() != 0 {
		t.Fatalf("Len=%d MaxID=%d MemberCount=%d", store.Len(), store.MaxID(), store.MemberCount())
	}
	if _, found, err := store.Find(0, nil); found || err != nil {
		t.Fatalf("Find(0) = %v, %v", found, err)
	}
	if err := store.Each(func(int, Relation, []Tag) bool { t.Fatal("visit called on an empty store"); return true }); err != nil {
		t.Fatal(err)
	}
}

func TestWriterRejectsBadInput(t *testing.T) {
	cases := []struct {
		name    string
		id      int64
		members []Member
		want    string
	}{
		{"duplicate id", 100, nil, "sorted by id"},
		{"descending id", 99, nil, "sorted by id"},
		{"negative id", -5, nil, "negative"},
		{"unknown member type", 200, []Member{{Type: 3, ID: 1}}, "unknown type"},
		{"negative member id", 200, []Member{{Type: MemberWay, ID: -1}}, "out of range"},
		{"member id too large", 200, []Member{{Type: MemberWay, ID: MaxMemberID + 1}}, "out of range"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			writer, err := Create(dir)
			if err != nil {
				t.Fatal(err)
			}
			if err := writer.Add(100, []Member{{Type: MemberWay, ID: 1}}, nil); err != nil {
				t.Fatal(err)
			}
			err = writer.Add(test.id, test.members, nil)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("Add error = %v, want one mentioning %q", err, test.want)
			}
			if again := writer.Add(1000, nil, nil); again == nil {
				t.Fatal("Add succeeded after a failure")
			}
			if closeErr := writer.Close(); closeErr == nil {
				t.Fatal("Close succeeded after a failed Add")
			}
			if _, openErr := Open(dir); openErr == nil {
				t.Fatal("Open succeeded on a failed build")
			}
		})
	}

	writer, err := Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := writer.Add(1, nil, nil); !errors.Is(err, ErrWriterClosed) {
		t.Fatalf("Add after Close = %v, want ErrWriterClosed", err)
	}
}

func TestAbortAndInvalidate(t *testing.T) {
	dir := t.TempDir()
	writer, err := Create(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.Add(1, []Member{{Type: MemberWay, ID: 5}}, nil); err != nil {
		t.Fatal(err)
	}
	writer.Abort()
	if err := writer.Close(); err == nil {
		t.Fatal("Close succeeded after Abort")
	}
	if _, err := Open(dir); err == nil {
		t.Fatal("Open succeeded on an aborted build")
	}

	// A finished store stops opening once it is invalidated, and Invalidate
	// on a folder without a store is not an error.
	_, finished := buildStore(t, randomRelations(50, 5))
	if err := Invalidate(finished); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(finished); err == nil {
		t.Fatal("Open succeeded on an invalidated store")
	}
	if err := Invalidate(t.TempDir()); err != nil {
		t.Fatalf("Invalidate on an empty folder = %v", err)
	}
}

func TestOpenAndVerifyDetectDamage(t *testing.T) {
	relations := randomRelations(3_000, 2)
	build := func(t *testing.T) string {
		_, dir := buildStore(t, relations)
		return dir
	}

	t.Run("missing meta", func(t *testing.T) {
		dir := build(t)
		os.Remove(filepath.Join(dir, metaFileName))
		if _, err := Open(dir); err == nil || !strings.Contains(err.Error(), "did not finish") {
			t.Fatalf("Open = %v", err)
		}
	})
	for _, name := range []string{dirFileName, lowFileName, offsetFileName, membersFileName, tagsFileName} {
		t.Run("truncated "+name, func(t *testing.T) {
			dir := build(t)
			path := filepath.Join(dir, name)
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Truncate(path, info.Size()-1); err != nil {
				t.Fatal(err)
			}
			if _, err := Open(dir); !errors.Is(err, ErrCorrupt) {
				t.Fatalf("Open = %v, want ErrCorrupt", err)
			}
		})
	}
	// Damage that keeps every file at its expected size is left for Verify.
	// Each case breaks the structure of one file: an offset, the length
	// prefix of the first member record, the length prefix of the first tag
	// record.
	damage := []struct {
		name   string
		offset func(size int) int
		mask   byte
	}{
		{offsetFileName, func(size int) int { return size / 2 }, 0xFF},
		{membersFileName, func(int) int { return 0 }, 0x80},
		{tagsFileName, func(int) int { return 0 }, 0x80},
	}
	for _, test := range damage {
		t.Run("damaged "+test.name, func(t *testing.T) {
			dir := build(t)
			path := filepath.Join(dir, test.name)
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			data[test.offset(len(data))] ^= test.mask
			if err := os.WriteFile(path, data, 0o644); err != nil {
				t.Fatal(err)
			}
			store, err := Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			if err := store.Verify(); !errors.Is(err, ErrCorrupt) {
				t.Fatalf("Verify = %v, want ErrCorrupt", err)
			}
			// Lookups on a damaged store may fail, but must not panic.
			var buffer []Member
			for position := 0; position < store.Len(); position++ {
				relation, _, _ := store.At(position, buffer[:0])
				buffer = relation.Members
				store.TagsAt(position)
			}
			store.Each(func(int, Relation, []Tag) bool { return true })
		})
	}
}

// TestDecodeMembersRejectsGarbage feeds the member decoder with every prefix
// and every single-byte change of a valid record: it may fail, but it must
// never panic or read outside the record.
func TestDecodeMembersRejectsGarbage(t *testing.T) {
	dir := t.TempDir()
	writer, err := Create(dir)
	if err != nil {
		t.Fatal(err)
	}
	members := []Member{
		{Type: MemberNode, ID: 4_000_000_001, Role: "stop"},
		{Type: MemberWay, ID: 120_000_000, Role: ""},
		{Type: MemberRelation, ID: 7, Role: "papel raro"},
	}
	if err := writer.Add(1, members, nil); err != nil {
		t.Fatal(err)
	}
	valid := append([]byte(nil), writer.membersBody...)
	writer.Abort()

	if decoded, err := decodeMembers(valid, nil); err != nil || !sameMembers(decoded, members) {
		t.Fatalf("decodeMembers = %v, %v", decoded, err)
	}
	for length := 0; length < len(valid); length++ {
		if _, err := decodeMembers(valid[:length], nil); err == nil {
			t.Fatalf("a record cut to %d of %d bytes was accepted", length, len(valid))
		}
	}
	for index := range valid {
		for _, mask := range []byte{0x01, 0x80, 0xFF} {
			changed := append([]byte(nil), valid...)
			changed[index] ^= mask
			decodeMembers(changed, nil) // must not panic
		}
	}
}

func TestFindDoesNotAllocate(t *testing.T) {
	// The roles used here are the common ones, which decode to constants.
	relations := randomRelations(4_000, 3)
	for i := range relations {
		for j := range relations[i].members {
			if relations[i].members[j].Role == "papel raro" {
				relations[i].members[j].Role = "stop"
			}
		}
	}
	store, _ := buildStore(t, relations)
	buffer := make([]Member, 0, 64)
	position := 0
	allocations := testing.AllocsPerRun(1000, func() {
		relation, _, _ := store.Find(relations[position%len(relations)].id, buffer[:0])
		buffer = relation.Members[:0]
		position += 7919
	})
	if allocations != 0 {
		t.Fatalf("Find allocates %.1f times per call", allocations)
	}
}
