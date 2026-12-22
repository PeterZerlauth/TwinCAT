// Command adsserver runs the Go AMS server: it dials the router on the
// same machine (127.0.0.1:48898), registers its AMS port, serves an
// in-memory symbol table (the sample symbols of roadmap S6), and shuts down
// cleanly on SIGINT/SIGTERM.
//
// There is no config file (decision 2026-12-22): the server always connects
// to the localhost router — multi-host routing is the router's job, not the
// server's — and everything else is flags: the AMS port to register and the
// device name. The router's NetId needs no configuration either: Register
// learns it from the registration response header (server/roadmap.md S5).
//
// The lifecycle is built to fail fast and exit cleanly instead of wedging:
// the dial and the registration exchange are deadline-bounded, a signal
// closes the router conn (which unblocks Serve), and a dead router surfaces
// as a clean exit — v1 has no reconnect loop (roadmap S5 decision).
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/PeterZerlauth/Beckhoff/ads"
	"github.com/PeterZerlauth/Beckhoff/server"
)

const (
	// dialTimeout bounds the TCP dial to the router: a router that is not
	// running must fail fast, not wedge startup.
	dialTimeout = 5 * time.Second

	// registerTimeout bounds the registration exchange: a router that
	// accepts the TCP conn but never replies must not wedge startup
	// either. Serving itself is long-lived and gets no deadline — a peer
	// death surfaces as EOF/reset on the conn.
	registerTimeout = 10 * time.Second

	// defaultPort is the AMS port registered when -port is not given:
	// 26000 sits in CUSTOMERPRIVATE (26000-26999), the range Beckhoff
	// reserves for user servers (see reservedPortWarning).
	defaultPort = 26000

	// defaultName is the device name reported via READ_DEVICE_INFO when
	// -name is not given.
	defaultName = "GoAdsServer"
)

// defaultRouterAddr is the TCP address of the AMS router on this machine;
// the server never connects anywhere else (ads.RouterPort is 48898).
var defaultRouterAddr = net.JoinHostPort("127.0.0.1", strconv.Itoa(ads.RouterPort))

func main() {
	port := flag.Int("port", defaultPort,
		"AMS port to register (25000-25999 CUSTOMER, 26000-26999 CUSTOMERPRIVATE; "+
			"below 25000 is reserved for Beckhoff's own servers)")
	name := flag.String("name", defaultName, "device name reported via READ_DEVICE_INFO")
	flag.Parse()

	if err := run(*port, *name); err != nil {
		fmt.Fprintln(os.Stderr, "adsserver:", err)
		os.Exit(1)
	}
}

// run validates the flags and serves until the process is interrupted
// (SIGINT/SIGTERM close the router conn, which unblocks Serve and ends the
// process cleanly).
func run(port int, name string) error {
	if port < 1 || port > 65535 {
		return fmt.Errorf("port out of range: %d", port)
	}
	if warn := reservedPortWarning(port); warn != "" {
		fmt.Fprintln(os.Stderr, "adsserver: warning:", warn)
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	return serve(defaultRouterAddr, uint16(port), name, sigCh)
}

// serve dials the router, registers port, and serves the sample symbol
// table until the conn dies or a signal arrives — whichever happens first
// ends the process:
//
//   - signal: close the conn (Serve unblocks), wait for Serve to return so
//     no goroutine outlives the process, exit 0;
//   - Serve returns: a clean peer close (the router went away) exits 0 with
//     a note; anything else is fatal (exit 1).
//
// routerAddr is a parameter so tests can point serve at an in-process
// router on a random port; production always uses defaultRouterAddr.
//
// Register must complete before Serve starts on the same conn (roadmap S5
// ordering rule): both read the conn, and a concurrent Serve would steal the
// router's registration response.
func serve(routerAddr string, port uint16, name string, sigCh chan os.Signal) error {
	s := server.NewServer(name)
	if err := addSampleSymbols(s.Table()); err != nil {
		return err
	}

	conn, err := net.DialTimeout("tcp", routerAddr, dialTimeout)
	if err != nil {
		return fmt.Errorf("dial router %s: %w", routerAddr, err)
	}
	defer conn.Close()

	// Bound the registration exchange; serving then runs without a deadline.
	if err := conn.SetDeadline(time.Now().Add(registerTimeout)); err != nil {
		return fmt.Errorf("set register deadline: %w", err)
	}
	if err := s.Register(conn, port); err != nil {
		return err
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		return fmt.Errorf("clear register deadline: %w", err)
	}

	fmt.Printf("adsserver: %q registered with router %s on AMS port %d, serving %d sample symbol(s)\n",
		name, routerAddr, port, s.Table().Len())

	done := make(chan error, 1)
	go func() { done <- s.Serve(conn) }()

	select {
	case err := <-done:
		return serveDone(err)
	case <-sigCh:
		_ = conn.Close() // unblocks Serve
		<-done           // wait for Serve to return before exiting
		return nil
	}
}

// serveDone maps Serve's exit error to a process outcome: a clean peer
// close (or our own shutdown close) is success; anything else is fatal.
func serveDone(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, io.EOF), errors.Is(err, net.ErrClosed):
		fmt.Fprintln(os.Stderr, "adsserver: router connection closed, shutting down")
		return nil
	default:
		return fmt.Errorf("serve: %w", err)
	}
}

// reservedPortWarning returns a non-empty warning when port sits outside the
// ranges Beckhoff reserves for user servers: 25000–25999 (CUSTOMER) or
// 26000–26999 (CUSTOMERPRIVATE); everything below 25000 is reserved for
// Beckhoff's own servers. See
// https://infosys.beckhoff.com/content/1033/tc3_ads.net/9408352011.html.
//
// It is a warning, not an error: the Go stack has no Beckhoff-reserved
// ports, but a machine running both stacks would conflict.
func reservedPortWarning(port int) string {
	if port >= 25000 && port <= 26999 {
		return ""
	}
	return fmt.Sprintf(
		"AMS port %d is outside the user-server ranges (25000-25999 CUSTOMER, "+
			"26000-26999 CUSTOMERPRIVATE); ports below 25000 are reserved for "+
			"Beckhoff servers and can conflict on a machine running both stacks",
		port)
}

// addSampleSymbols seeds the demo symbol table (roadmap S6), mirroring the
// MAIN.* variables of the C++ example project. All are writable — this is a
// demo server — and the values are chosen to be recognizable on the wire:
// 42 ('*'), 0x0102, 1000, -7, 3.5 (IEEE 754 LE), true.
func addSampleSymbols(tbl *server.SymbolTable) error {
	symbols := []struct {
		name     string
		dataType uint32
		value    []byte
	}{
		{"MAIN.byByte", ads.DTByte, []byte{42}},                       // 42
		{"MAIN.byWord", ads.DTWord, []byte{0x02, 0x01}},               // 0x0102
		{"MAIN.dwDWord", ads.DTDWord, []byte{0xE8, 0x03, 0x00, 0x00}}, // 1000
		{"MAIN.iInt", ads.DTInt, []byte{0xF9, 0xFF}},                  // -7
		{"MAIN.rReal", ads.DTReal, []byte{0x00, 0x00, 0x60, 0x40}},    // 3.5
		{"MAIN.bBool", ads.DTBool, []byte{1}},                         // true
	}
	for _, sym := range symbols {
		if _, err := tbl.Add(sym.name, sym.dataType, sym.value, true); err != nil {
			return fmt.Errorf("add symbol %s: %w", sym.name, err)
		}
	}
	return nil
}
