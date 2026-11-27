//go:build !(linux || darwin || freebsd)

// Package mmapfile maps whole files read-only into memory.
//
// On this platform the mmap wrapper is not implemented and files are simply
// read into memory. That keeps the code working (for development on Windows,
// for example) but gives up the low memory footprint. Production targets are
// Linux and macOS.
package mmapfile

import "os"

// File holds the content of a whole file.
type File struct {
	data []byte
}

// Open reads the file at path.
func Open(path string) (*File, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return &File{data: data}, nil
}

// Data returns the content of the file. The slice is valid until Close.
func (f *File) Data() []byte { return f.data }

// AdviseRandom does nothing on this platform.
func (f *File) AdviseRandom() {}

// Close releases the content.
func (f *File) Close() error {
	f.data = nil
	return nil
}
