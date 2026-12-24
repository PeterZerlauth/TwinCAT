package integration

import (
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/client"
)

// TestLocalhostAliasDispatch verifies the router's localhost NetId alias:
// a client connected to this router may address a server on the same host
// as ads.NetIdLocalhost (127.0.0.1.1.1) whatever the router's configured
// NetId is — no route needed. This reproduces the observable Beckhoff
// behaviour (Beckhoff tooling, e.g. tcadstool, addresses the local system
// as 127.0.0.1.1.1) and the documented intent of ads.NetIdLocalhost.
func TestLocalhostAliasDispatch(t *testing.T) {
	// A router with a real (non-localhost) NetId: the alias must still
	// dispatch locally for the client's localhost-addressed request.
	r := startRouter(t, parseNetID(t, routerNetIDStr))
	startGoServer(t, r)

	c, err := client.Dial(r.Address())
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })

	// Address the server through the localhost alias, not the router's
	// NetId — the router must resolve the alias to its own identity for
	// this local (non-route) connection.
	if err := c.Connect(ads.NetIdLocalhost.String(), serverPort); err != nil {
		t.Fatalf("Connect(localhost alias): %v", err)
	}

	v, err := c.Read("MAIN.nCounter")
	if err != nil {
		t.Fatalf("Read via alias: %v", err)
	}
	if n, ok := v.(int32); !ok || n != 42 {
		t.Errorf("Read = %#v, want int32(42)", v)
	}

	if err := c.Write("MAIN.nCounter", int32(7)); err != nil {
		t.Fatalf("Write via alias: %v", err)
	}
	v, err = c.Read("MAIN.nCounter")
	if err != nil {
		t.Fatalf("Read after write: %v", err)
	}
	if n, ok := v.(int32); !ok || n != 7 {
		t.Errorf("Read after write = %#v, want int32(7)", v)
	}
}
