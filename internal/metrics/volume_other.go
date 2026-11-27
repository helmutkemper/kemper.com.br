//go:build !(linux || darwin || freebsd)

package metrics

// Volume returns the size of the volume a path is on and how much of it a
// program may still write to, in bytes. Known says whether this system can
// be asked; here it cannot: the standard library has the call for Linux,
// macOS and FreeBSD only.
func Volume(path string) (size, free uint64, known bool, err error) {
	return 0, 0, false, nil
}
