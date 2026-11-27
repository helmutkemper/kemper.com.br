//go:build darwin || freebsd

package mmapfile

// adviseRandom does nothing here: the standard syscall package exposes
// madvise only on Linux, the production target. Lookups work the same; the
// kernel just keeps its default read-ahead.
func adviseRandom([]byte) {}
