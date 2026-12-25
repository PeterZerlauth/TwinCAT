// End-to-end test for the documented "just works" client path: a client
// built with client.NewClient() (no explicit Dial) discovers the AMS router
// on the conventional default address, binds a target with Connect, and
// reads/writes a symbol — mirroring the example in Client.Connect's docstring:
//
//	c := client.NewClient()
//	c.Connect("127.0.0.1.1.1", 25000)
//	v, err := c.Read("MAIN.byByte")
//
// Because NewClient+Connect discover the router on the fixed default address
// (127.0.0.1:48898, ads.DefaultRouterPort — connectRouter has no override), the
// router here binds that port instead of an ephemeral one. The test skips
// when the port is already taken (e.g. a real TwinCAT router on this box) so
// the suite stays green on machines where the default port is busy.
package integration

import (
	"net"
	"strconv"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/client"
	"github.com/PeterZerlauth/TwinCAT/router"
	"github.com/PeterZerlauth/TwinCAT/server"
)

const (
	// defaultRouterServerPort is the AMS port the test server registers and
	// the port Client.Connect binds to. 25000 sits below the client pool
	// (ads.PortBase), the documented range for a custom server port. The
	// router runs under ads.NetIdLocalhost (127.0.0.1.1.1): the server
	// registers its port under the router's NetId, so the client addresses
	// that same NetId in Connect.
	defaultRouterServerPort = 25000
)

// TestDefaultRouterNewClientConnectRead walks the full default-router path
// with the high-level client API: a router on 127.0.0.1:48898, a server on
// AMS port 25000, then client.NewClient() + Connect("127.0.0.1.1.1", 25000)
// and a typed symbol read/write round-trip over real TCP.
func TestDefaultRouterNewClientConnectRead(t *testing.T) {
	netID := ads.NetIdLocalhost
	routerAddr := net.JoinHostPort("127.0.0.1", strconv.Itoa(ads.DefaultRouterPort))

	// The router must live on the default address: that is where a
	// NewClient client's Connect looks for it (connectRouter dials
	// 127.0.0.1:ads.DefaultRouterPort with no override). Skip rather than fail when
	// the port cannot be bound, so a busy default port doesn't break the suite.
	r := router.NewRouterWithNetId(netID, routerAddr)
	if err := r.Start(); err != nil {
		t.Skipf("router cannot bind default address %s (in use?): %v", routerAddr, err)
	}
	t.Cleanup(func() { _ = r.Stop() })

	// Server on AMS port 25000 with one writable DINT symbol. Registration
	// runs synchronously (the pattern the sibling e2e tests use — Start does
	// this same dial+register+serve internally) so the port is routable
	// before the client acts; Serve then runs in the background.
	s := server.NewServer("TESTSERVER", defaultRouterServerPort)
	if _, err := s.Table().Add("MAIN.nCounter", ads.DTDInt, []byte{42, 0, 0, 0}, true); err != nil {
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

	// The documented flow: NewClient (no dial yet) + Connect binds the target
	// through the default router, then a typed read round-trips.
	c := client.NewClient()
	t.Cleanup(func() { _ = c.Close() })
	if err := c.Connect(ads.NetIdLocalhost.String(), defaultRouterServerPort); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	v, err := c.Read("MAIN.nCounter")
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if n, ok := v.(int32); !ok || n != 42 {
		t.Fatalf("Read = %#v, want int32(42)", v)
	}

	// Write by value, then read it back, to prove the server is writable.
	if err := c.Write("MAIN.nCounter", int32(7)); err != nil {
		t.Fatalf("Write: %v", err)
	}
	v, err = c.Read("MAIN.nCounter")
	if err != nil {
		t.Fatalf("Read after write: %v", err)
	}
	if n, ok := v.(int32); !ok || n != 7 {
		t.Fatalf("Read after write = %#v, want int32(7)", v)
	}
}
