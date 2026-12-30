//go:build cxx

// ADDROUTE E2E (tag: cxx): the real Beckhoff adstool
// installs a route on the Go router over UDP; traffic to
// the far side then flows through that route.
package integration

import (
	"net"
	"strings"
	"testing"

	"log/slog"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/router"
	"github.com/PeterZerlauth/TwinCAT/server"
	"github.com/PeterZerlauth/TwinCAT/symbol"
)

// targetNetID is router A's NetId: the far side of the
// route adstool adds on router B.
const targetNetID = "192.168.100.20.1.1"

// TestAdstoolAddRoute drives the full add-route
// workflow: adstool UDP-adds a route on B, then reads a
// symbol on A through B.
func TestAdstoolAddRoute(t *testing.T) {
	bin := adstoolBin(t)

	// Router A binds an ephemeral TCP port (not 48898)
	// to avoid clashing with other fixed-port tests.
	aNetID, err := ads.ParseNetId(targetNetID)
	if err != nil {
		t.Fatalf("parse netid: %v", err)
	}
	a := router.NewRouterWithNetId(aNetID, "127.0.0.1:0")
	if err := a.Start(); err != nil {
		t.Fatalf("router A start: %v", err)
	}
	t.Cleanup(func() { _ = a.Stop() })
	_, aPort, err := net.SplitHostPort(a.Address())
	if err != nil {
		t.Fatalf("router A address %q: %v", a.Address(), err)
	}

	// Real Go server behind A with MAIN.byByte = 42.
	s := server.NewServer("AddRouteE2EServer", adstoolPort)
	conn, err := net.Dial("tcp", a.Address())
	if err != nil {
		t.Fatalf("dial router A: %v", err)
	}
	if err := s.Register(conn); err != nil {
		_ = conn.Close()
		t.Fatalf("register server: %v", err)
	}
	go func() { _ = s.Serve(conn) }()
	if err := s.AddSymbol("MAIN.byByte", symbol.BYTE, []byte{42}); err != nil {
		t.Fatalf("add symbol: %v", err)
	}

	// Router B: ephemeral TCP, UDP services on 48899,
	// logging on so the exchange shows under -v.
	bNetID, err := ads.ParseNetId(adstoolNetID)
	if err != nil {
		t.Fatalf("parse netid: %v", err)
	}
	b := router.NewRouterWithNetId(bNetID, "127.0.0.1:0")
	b.EnableUDP("127.0.0.1:48899")
	b.Logging(slog.LevelDebug)
	if err := b.Start(); err != nil {
		t.Fatalf("router B start (is 48899 busy?): %v", err)
	}
	t.Cleanup(func() { _ = b.Stop() })

	// adstool asks B (UDP 48899) to add a route to A,
	// pointing at A's ephemeral port.
	_, errs, err := runAdstool(t, bin, "127.0.0.1", "addroute",
		"--addr=127.0.0.1:"+aPort, "--netid="+targetNetID,
		"--username=admin", "--password=1")
	if err != nil {
		t.Fatalf("addroute: %v\n%s", err, errs)
	}
	if got := b.RouteCount(); got != 1 {
		t.Fatalf("router B RouteCount = %d, want 1", got)
	}

	// Read through B: adstool connects to B's TCP port
	// and targets A:851; B forwards via the route
	// adstool just installed.
	target := targetNetID + ":851"
	out, errs, err := runAdstool(t, bin, target, "--gw="+b.Address(),
		"plc", "read-symbol", "MAIN.byByte")
	if err != nil {
		t.Fatalf("read through route: %v\n%s", err, errs)
	}
	if !strings.Contains(out, "42") {
		t.Errorf("read through route = %q, want 42", out)
	}
}
