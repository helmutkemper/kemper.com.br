//go:build linux

package mmapfile

import "syscall"

func adviseRandom(data []byte) {
	_ = syscall.Madvise(data, syscall.MADV_RANDOM) // advisory only: a failure changes nothing but speed
}
