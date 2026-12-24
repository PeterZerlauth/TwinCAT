package serverzalloc

// Arena bump-allocates from chunks taken from a child allocator and frees
// everything at once. Not safe for concurrent use.
type Arena struct {
	child     Allocator
	chunkSize int
	chunks    [][]byte
	cur       FixedBuffer
}

func NewArena(child Allocator, chunkSize int) *Arena {
	return &Arena{child: child, chunkSize: chunkSize}
}

func (a *Arena) Alloc(n int) ([]byte, error) {
	if b, err := a.cur.Alloc(n); err == nil {
		return b, nil
	}
	chunk, err := a.child.Alloc(max(n, a.chunkSize))
	if err != nil {
		return nil, err
	}
	a.chunks = append(a.chunks, chunk)
	a.cur = FixedBuffer{buf: chunk}
	return a.cur.Alloc(n)
}

func (a *Arena) Resize(b []byte, n int) ([]byte, bool) { return a.cur.Resize(b, n) }
func (a *Arena) Free(b []byte)                         { a.cur.Free(b) }

// Reset invalidates all allocations but keeps the newest chunk for reuse.
func (a *Arena) Reset() {
	if len(a.chunks) == 0 {
		return
	}
	keep := a.chunks[len(a.chunks)-1]
	for _, c := range a.chunks[:len(a.chunks)-1] {
		a.child.Free(c)
	}
	clear(a.chunks)
	a.chunks = append(a.chunks[:0], keep)
	a.cur = FixedBuffer{buf: keep}
}

// Deinit returns every chunk to the child allocator.
func (a *Arena) Deinit() {
	for _, c := range a.chunks {
		a.child.Free(c)
	}
	a.chunks, a.cur = nil, FixedBuffer{}
}
