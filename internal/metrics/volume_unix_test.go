//go:build linux || darwin || freebsd

package metrics

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestVolume(t *testing.T) {
	dir := t.TempDir()
	size, free, known, err := Volume(dir)
	if err != nil || !known || size == 0 || free > size {
		t.Fatalf("a volume of %d bytes with %d free, known: %v, %v", size, free, known, err)
	}
	// A file in the folder is on the same volume.
	file := filepath.Join(dir, "a file")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if sizeOfFile, _, _, err := Volume(file); err != nil || sizeOfFile != size {
		t.Errorf("asked by a file: %d bytes, %v; by its folder: %d", sizeOfFile, err, size)
	}
	// What is not there has no volume, and the error says what was asked.
	_, _, known, err = Volume(filepath.Join(dir, "nothing here"))
	if err == nil || !known || !errors.Is(err, fs.ErrNotExist) || !strings.Contains(err.Error(), "nothing here") {
		t.Errorf("a path that does not exist: known: %v, %v", known, err)
	}
}

// The same numbers as the df command gives, where there is one that can be
// asked for them in bytes: the size is the same, and the free room, which
// other programs change, is near.
func TestVolumeSameAsDf(t *testing.T) {
	dir := t.TempDir()
	out, err := exec.Command("df", "-B1", "--output=size,avail", dir).Output()
	if err != nil {
		t.Skipf("no df that takes these options here: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	fields := strings.Fields(lines[len(lines)-1])
	if len(fields) != 2 {
		t.Skipf("df answered %q", out)
	}
	dfSize, err1 := strconv.ParseUint(fields[0], 10, 64)
	dfFree, err2 := strconv.ParseUint(fields[1], 10, 64)
	if err1 != nil || err2 != nil {
		t.Skipf("df answered %q", out)
	}
	size, free, _, err := Volume(dir)
	if err != nil {
		t.Fatal(err)
	}
	difference := int64(free) - int64(dfFree)
	if size != dfSize || difference > 64<<20 || difference < -(64<<20) {
		t.Errorf("%d bytes with %d free, and df says %d with %d", size, free, dfSize, dfFree)
	}
}
