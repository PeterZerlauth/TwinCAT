package server

import "testing"

// TestDefaultRouterAddr is the default router dial
// address used by Start.
func TestDefaultRouterAddr(t *testing.T) {
	if got := defaultRouterAddr(); got != "127.0.0.1:48898" {
		t.Errorf("defaultRouterAddr() = %q", got)
	}
}
