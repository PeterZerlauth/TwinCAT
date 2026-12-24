package serverzalloc

import (
	"math/bits"
	"sync"
)

const (
	minShift = 6  // 64 B
	maxShift = 16 // 64 KiB
)

// Pool recycles power-of-two buffers. Safe for concurrent use.
// Larger requests fall through to the Go heap.
// Freeing twice, or freeing a sub-slice, corrupts the pool.
type Pool struct {
	limit   int
	classes [maxShift - minShift + 1]struct {
		mu   sync.Mutex
		free [][]byte
	}
}

// NewPool keeps at most limit idle buffers per size class.
func NewPool(limit int) *Pool { return &Pool{limit: limit} }

func class(n int) int {
	if n <= 1<<minShift {
		return 0
	}
	return bits.Len(uint(n-1)) - minShift
}

func (p *Pool) Alloc(n int) ([]byte, error) {
	if n > 1<<maxShift {
		return make([]byte, n), nil
	}
	i := class(n)
	c := &p.classes[i]
	c.mu.Lock()
	if last := len(c.free) - 1; last >= 0 {
		b := c.free[last]
		c.free[last] = nil
		c.free = c.free[:last]
		c.mu.Unlock()
		return b[:n], nil
	}
	c.mu.Unlock()
	return make([]byte, n, 1<<(i+minShift)), nil
}

func (p *Pool) Resize(b []byte, n int) ([]byte, bool) { return Heap{}.Resize(b, n) }

func (p *Pool) Free(b []byte) {
	size := cap(b)
	if size < 1<<minShift || size > 1<<maxShift || size&(size-1) != 0 {
		return
	}
	c := &p.classes[class(size)]
	c.mu.Lock()
	if len(c.free) < p.limit {
		c.free = append(c.free, b[:size])
	}
	c.mu.Unlock()
}
