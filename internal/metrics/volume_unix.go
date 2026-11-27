//go:build linux || darwin || freebsd

package metrics

import "syscall"

// Volume returns the size of the volume a path is on and how much of it a
// program may still write to, in bytes. Known says whether this system can
// be asked; it can, here.
func Volume(path string) (size, free uint64, known bool, err error) {
	var volume syscall.Statfs_t
	if err := syscall.Statfs(path, &volume); err != nil {
		return 0, 0, true, &pathError{path, err}
	}
	// The fields have other types from one system to another. Where the
	// free room is a signed number it is negative when the volume is filled
	// past what is kept for the administrator: nothing is free then.
	block := uint64(volume.Bsize)
	size = uint64(volume.Blocks) * block
	if int64(volume.Bavail) > 0 {
		free = uint64(volume.Bavail) * block
	}
	return size, min(free, size), true, nil
}

// pathError says which path could not be asked about.
type pathError struct {
	path  string
	cause error
}

func (e *pathError) Error() string { return "volume of " + e.path + ": " + e.cause.Error() }
func (e *pathError) Unwrap() error { return e.cause }
