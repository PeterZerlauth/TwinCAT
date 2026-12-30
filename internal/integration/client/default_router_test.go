// End-to-end test of the default-router client path:
// NewClient + Connect on 127.0.0.1:48898.
package integration

import (
	"net"
	"strconv"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/client"
	"github.com/PeterZerlauth/TwinCAT/router"
	"github.com/PeterZerlauth/TwinCAT/server"
	"github.com/PeterZerlauth/TwinCAT/symbol"
)

const (
	// defaultRouterServerPort is the server's port.
	defaultRouterServerPort = 25000
)

// TestDefaultRouterNewClientConnectRead: default path.
func TestDefaultRouterNewClientConnectRead(t *testing.T) {
	netID := ads.NetIdLocalhost
	routerAddr := net.JoinHostPort("127.0.0.1", strconv.Itoa(ads.DefaultRouterPort))

	// Router binds the default address; skip if busy.
	r := router.NewRouterWithNetId(netID, routerAddr)
	if err := r.Start(); err != nil {
		t.Skipf("router cannot bind default address %s (in use?): %v", routerAddr, err)
	}
	t.Cleanup(func() { _ = r.Stop() })

	// Server on port 25000, registered up front.
	s := server.NewServer("TESTSERVER", defaultRouterServerPort)
	if _, err := s.Table().Add("MAIN.nCounter", symbol.DINT, []byte{42, 0, 0, 0}, true); err != nil {
		t.Fatalf("Add MAIN.nCounter: %v", err)
	}
	conn, err := net.Dial("tcp", r.Address())
	if err != nil {
		t.Fatalf("dial router: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := s.Register(conn); err != nil {
		t.Fatalf("Register: %v", err)
	}
	go func() { _ = s.Serve(conn) }()

	// Documented flow: NewClient + Connect, then read.
	c := client.NewClient()
	t.Cleanup(func() { _ = c.Close() })
	if err := c.Connect(ads.NetIdLocalhost.String(), defaultRouterServerPort); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	v, err := c.ReadAny("MAIN.nCounter")
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if n, ok := v.(int32); !ok || n != 42 {
		t.Fatalf("Read = %#v, want int32(42)", v)
	}

	// Write by value, then read it back.
	if err := c.WriteAny("MAIN.nCounter", int32(7)); err != nil {
		t.Fatalf("Write: %v", err)
	}
	v, err = c.ReadAny("MAIN.nCounter")
	if err != nil {
		t.Fatalf("Read after write: %v", err)
	}
	if n, ok := v.(int32); !ok || n != 7 {
		t.Fatalf("Read after write = %#v, want int32(7)", v)
	}
}
