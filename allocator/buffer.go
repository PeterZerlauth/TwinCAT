package zalloc

import "sync/atomic"

// Buffer is a refcounted allocation shared without
// copying. Do not write once shared.
type Buffer struct {
	data  []byte
	alloc Allocator
	refs  atomic.Int32
}

// NewBuffer returns a buffer holding one reference.
func NewBuffer(a Allocator, n int) (*Buffer, error) {
	data, err := a.Alloc(n)
	if err != nil {
		return nil, err
	}
	b := &Buffer{data: data, alloc: a}
	b.refs.Store(1)
	return b, nil
}

func (b *Buffer) Bytes() []byte { return b.data }

// Retain adds a reference; caller must hold one.
func (b *Buffer) Retain() {
	if b.refs.Add(1) <= 1 {
		panic("zalloc: retain after release")
	}
}

// Release drops a ref, freeing on the last one.
func (b *Buffer) Release() {
	switch n := b.refs.Add(-1); {
	case n == 0:
		data := b.data
		b.data = nil
		b.alloc.Free(data)
	case n < 0:
		panic("zalloc: released too often")
	}
}

// View is a zero-copy window that keeps its Buffer alive.
type View struct {
	Data  []byte
	owner *Buffer
}

// Slice returns a retained view of [lo:hi].
func (b *Buffer) Slice(lo, hi int) View {
	d := b.data[:len(b.data):len(b.data)][lo:hi:hi]
	b.Retain()
	return View{Data: d, owner: b}
}

// Release must be called exactly once per view.
func (v View) Release() { v.owner.Release() }
