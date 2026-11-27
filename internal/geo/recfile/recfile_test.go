package recfile

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
)

// build writes count objects with two streams of random records and returns
// the opened file, its folder and the bodies that were written.
func build(t *testing.T, count int) (*File, string, [][2][]byte) {
	t.Helper()
	dir := t.TempDir()
	paths := []string{filepath.Join(dir, "a"), filepath.Join(dir, "b")}
	writer, err := Create(filepath.Join(dir, "offsets"), paths...)
	if err != nil {
		t.Fatal(err)
	}
	random := rand.New(rand.NewSource(int64(count)))
	bodies := make([][2][]byte, count)
	for i := range bodies {
		// Lengths from 0 to a few hundred bytes, so that length prefixes of
		// one and two bytes both occur.
		first := make([]byte, random.Intn(300))
		second := make([]byte, random.Intn(40))
		random.Read(first)
		random.Read(second)
		bodies[i] = [2][]byte{first, second}
		if err := writer.Add(first, second); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(true); err != nil {
		t.Fatal(err)
	}
	if writer.Count() != uint64(count) {
		t.Fatalf("Count = %d, want %d", writer.Count(), count)
	}
	file, err := Open(filepath.Join(dir, "offsets"), writer.Count(), paths, []uint64{writer.Size(0), writer.Size(1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { file.Close() })
	return file, dir, bodies
}

func TestRoundTrip(t *testing.T) {
	// Sizes around the group boundaries, an empty file and a larger one.
	for _, count := range []int{0, 1, GroupSize - 1, GroupSize, GroupSize + 1, 3 * GroupSize, 5000} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			file, _, bodies := build(t, count)
			if err := file.Verify(); err != nil {
				t.Fatal(err)
			}
			if file.Len() != count {
				t.Fatalf("Len = %d, want %d", file.Len(), count)
			}
			for position, want := range bodies {
				for stream := range want {
					got, err := file.Record(stream, position)
					if err != nil || !bytes.Equal(got, want[stream]) {
						t.Fatalf("Record(%d, %d): %d bytes, %v; want %d bytes", stream, position, len(got), err, len(want[stream]))
					}
				}
			}
			for _, position := range []int{-1, count} {
				if _, err := file.Record(0, position); err == nil {
					t.Fatalf("Record(0, %d) succeeded", position)
				}
			}

			cursor := file.Cursor()
			for position, want := range bodies {
				got, err := cursor.Next()
				if err != nil || !bytes.Equal(got[0], want[0]) || !bytes.Equal(got[1], want[1]) {
					t.Fatalf("cursor at %d: %v", position, err)
				}
			}
			if got, err := cursor.Next(); got != nil || err != nil {
				t.Fatalf("cursor past the end returned %v, %v", got, err)
			}
		})
	}
}

func TestAddChecksTheNumberOfBodies(t *testing.T) {
	dir := t.TempDir()
	writer, err := Create(filepath.Join(dir, "offsets"), filepath.Join(dir, "a"), filepath.Join(dir, "b"))
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close(false)
	if err := writer.Add([]byte("only one")); err == nil {
		t.Fatal("Add accepted one body for two streams")
	}
}

func TestDamageIsDetected(t *testing.T) {
	const count = 2000
	reopen := func(t *testing.T, dir string, sizes []uint64) (*File, error) {
		return Open(filepath.Join(dir, "offsets"), count, []string{filepath.Join(dir, "a"), filepath.Join(dir, "b")}, sizes)
	}
	sizesOf := func(file *File) []uint64 {
		return []uint64{uint64(len(file.streams[0])), uint64(len(file.streams[1]))}
	}

	for _, name := range []string{"offsets", "a", "b"} {
		t.Run("truncated "+name, func(t *testing.T) {
			file, dir, _ := build(t, count)
			sizes := sizesOf(file)
			path := filepath.Join(dir, name)
			info, _ := os.Stat(path)
			if err := os.Truncate(path, info.Size()-1); err != nil {
				t.Fatal(err)
			}
			if _, err := reopen(t, dir, sizes); !errors.Is(err, ErrCorrupt) {
				t.Fatalf("Open = %v, want ErrCorrupt", err)
			}
		})
	}

	// A byte changed in the offset file, or a length prefix made longer,
	// keeps the sizes right and is left for Verify.
	damage := []struct {
		name   string
		offset func(size int) int
		mask   byte
	}{
		{"offsets", func(size int) int { return size / 2 }, 0xFF},
		{"a", func(int) int { return 0 }, 0x80},
	}
	for _, test := range damage {
		t.Run("damaged "+test.name, func(t *testing.T) {
			file, dir, _ := build(t, count)
			sizes := sizesOf(file)
			path := filepath.Join(dir, test.name)
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			data[test.offset(len(data))] ^= test.mask
			if err := os.WriteFile(path, data, 0o644); err != nil {
				t.Fatal(err)
			}
			damaged, err := reopen(t, dir, sizes)
			if err != nil {
				t.Fatal(err)
			}
			defer damaged.Close()
			if err := damaged.Verify(); !errors.Is(err, ErrCorrupt) {
				t.Fatalf("Verify = %v, want ErrCorrupt", err)
			}
			// Reads of a damaged file may fail, but must not panic.
			for position := 0; position < count; position++ {
				damaged.Record(0, position)
				damaged.Record(1, position)
			}
		})
	}
}
