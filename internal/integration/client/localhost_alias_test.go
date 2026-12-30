package integration

import (
	"testing"

	"github.com/PeterZerlauth/TwinCAT/internal/ads"
	"github.com/PeterZerlauth/TwinCAT/internal/client"
)

// TestLocalhostAliasDispatch: alias dispatch.
// Works with no route, whatever the NetId.
func TestLocalhostAliasDispatch(t *testing.T) {
	// Router has a non-localhost NetId; the alias
	// still dispatches locally.
	r := startRouter(t, parseNetID(t, routerNetIDStr))
	startGoServer(t, r)

	c, err := client.Dial(r.Address())
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })

	// Connect via the localhost alias, not the NetId.
	if err := c.Connect(ads.NetIdLocalhost.String(), serverPort); err != nil {
		t.Fatalf("Connect(localhost alias): %v", err)
	}

	v, err := c.ReadAny("MAIN.nCounter")
	if err != nil {
		t.Fatalf("Read via alias: %v", err)
	}
	if n, ok := v.(int32); !ok || n != 42 {
		t.Errorf("Read = %#v, want int32(42)", v)
	}

	if err := c.WriteAny("MAIN.nCounter", int32(7)); err != nil {
		t.Fatalf("Write via alias: %v", err)
	}
	v, err = c.ReadAny("MAIN.nCounter")
	if err != nil {
		t.Fatalf("Read after write: %v", err)
	}
	if n, ok := v.(int32); !ok || n != 7 {
		t.Errorf("Read after write = %#v, want int32(7)", v)
	}
}
