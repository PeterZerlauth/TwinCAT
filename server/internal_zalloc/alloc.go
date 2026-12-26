// Package zalloc provides Zig-style explicit allocators
// and refcounted buffers; new memory is not zeroed.
package serverzalloc

import (
	"errors"
	"unsafe"
)

var ErrOutOfMemory = errors.New("zalloc: out of memory")

// Allocator mirrors std.mem.Allocator;
// n must not be negative.
type Allocator interface {
	// Alloc returns a slice of length n.
	Alloc(n int) ([]byte, error)
	// Resize grows or shrinks b in place, no move.
	Resize(b []byte, n int) ([]byte, bool)
	// Free releases b from Alloc or Resize.
	Free(b []byte)
}

// Heap allocates from the Go heap; the GC frees.
type Heap struct{}

func (Heap) Alloc(n int) ([]byte, error) { return make([]byte, n), nil }
func (Heap) Free([]byte)                 {}
func (Heap) Resize(b []byte, n int) ([]byte, bool) {
	if n <= cap(b) {
		return b[:n], true
	}
	return b, false
}

// FixedBuffer bump-allocates from a caller slice;
// only the last allocation frees or resizes in place.
type FixedBuffer struct {
	buf       []byte
	last, end int
}

func NewFixedBuffer(buf []byte) *FixedBuffer { return &FixedBuffer{buf: buf} }

func (f *FixedBuffer) Alloc(n int) ([]byte, error) {
	start := (f.end + 7) &^ 7 // 8-byte offsets
	if start > len(f.buf) || n > len(f.buf)-start {
		return nil, ErrOutOfMemory
	}
	f.last, f.end = start, start+n
	return f.buf[start:f.end:f.end], nil // capped: append cannot clobber neighbours
}

func (f *FixedBuffer) isLast(b []byte) bool {
	return cap(b) > 0 && f.last < len(f.buf) &&
		unsafe.SliceData(b) == &f.buf[f.last] && f.last+cap(b) == f.end
}

func (f *FixedBuffer) Resize(b []byte, n int) ([]byte, bool) {
	if !f.isLast(b) || n > len(f.buf)-f.last {
		return b, false
	}
	f.end = f.last + n
	return f.buf[f.last:f.end:f.end], true
}

func (f *FixedBuffer) Free(b []byte) {
	if f.isLast(b) {
		f.end = f.last
	}
}

func (f *FixedBuffer) Reset() { f.last, f.end = 0, 0 }
