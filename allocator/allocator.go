// Package allocator provides scratch buffers for
// request handling, with no shared global state.
package allocator

// Allocator hands out scratch buffers. Each component
// owns one instance; no package-level singleton.
type Allocator struct{}

// NewAllocator returns a ready-to-use Allocator.
func NewAllocator() *Allocator { return &Allocator{} }

// Alloc returns a new n-byte buffer from the Go
// allocator. The caller owns the result.
func (a *Allocator) Alloc(n int) []byte { return make([]byte, n) }
