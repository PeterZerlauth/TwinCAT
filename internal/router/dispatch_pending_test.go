package router

import (
	"testing"

	"github.com/PeterZerlauth/TwinCAT/internal/ads"
)

// TestDropPendingKey removes entries from the
// pending map; unknown keys are a no-op.
func TestDropPendingKey(t *testing.T) {
	r := newRouter("", ads.NetId{1, 2, 3, 4}, "127.0.0.1:0")
	key := pendingKey{port: 30000, invokeId: 7}

	r.mu.Lock()
	r.pending[key] = &pendingReq{}
	r.mu.Unlock()

	r.dropPendingKey(key)
	r.dropPendingKey(pendingKey{port: 30001, invokeId: 8})

	r.mu.Lock()
	n := len(r.pending)
	r.mu.Unlock()
	if n != 0 {
		t.Errorf("pending entries = %d, want 0", n)
	}
}
