//go:build linux || darwin || freebsd

// Package mmapfile maps whole files read-only into memory.
//
// Pages of a mapped file are loaded from disk on first access and can be
// dropped by the kernel at any time, so a mapping costs no heap memory: the
// operating system decides how much of the file stays in RAM.
package mmapfile

import (
	"fmt"
	"os"
	"syscall"
)

// File is a read-only view of a whole file.
type File struct {
	data   []byte
	mapped bool
}

// Open maps the file at path.
func Open(path string) (*File, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close() // the mapping stays valid after the descriptor is closed

	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	size := info.Size()
	if size == 0 {
		return &File{}, nil // mmap rejects empty files
	}
	if size != int64(int(size)) {
		return nil, fmt.Errorf("%s: file too large to map on this platform", path)
	}
	data, err := syscall.Mmap(int(file.Fd()), 0, int(size), syscall.PROT_READ, syscall.MAP_SHARED)
	if err != nil {
		return nil, fmt.Errorf("mmap %s: %w", path, err)
	}
	return &File{data: data, mapped: true}, nil
}

// Data returns the content of the file. The slice is valid until Close.
func (f *File) Data() []byte { return f.data }

// AdviseRandom tells the kernel that the file is read at random positions, so
// it should not read ahead. With little RAM, read-ahead would evict useful
// pages to load neighbours that a point lookup never touches.
func (f *File) AdviseRandom() {
	if f.mapped {
		adviseRandom(f.data)
	}
}

// Close unmaps the file.
func (f *File) Close() error {
	if !f.mapped {
		return nil
	}
	f.mapped = false
	data := f.data
	f.data = nil
	return syscall.Munmap(data)
}
