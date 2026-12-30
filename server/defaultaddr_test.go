package server

import "testing"

// TestDefaultRouterAddress is the default router dial
// address used by Start.
func TestDefaultRouterAddress(t *testing.T) {
	if got := defaultRouterAddr(); got != "127.0.0.1:48898" {
		t.Errorf("defaultRouterAddr() = %q", got)
	}
}
