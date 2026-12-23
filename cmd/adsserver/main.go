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
// the dial and the registration exchange are deadline-bounded (inside
// server.Start), a signal closes the router conn (which unblocks Start),
// and a dead router surfaces as a clean exit — v1 has no reconnect loop
// (roadmap S5 decision).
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

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/server"
)

const (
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
// adsserver never starts a router of its own: on machines that already run
// one (TwinCAT's AMS router, or our adsrouter) it registers with the
// existing router instead of starting a second one.
var defaultRouterAddr = net.JoinHostPort("127.0.0.1", strconv.Itoa(ads.RouterPort))

func main() {
	port := flag.Int("port", defaultPort,
		"AMS port to register (25000-25999 CUSTOMER, 26000-26999 CUSTOMERPRIVATE; "+
			"below 25000 is reserved for Beckhoff's own servers)")
	name := flag.String("name", defaultName, "device name reported via READ_DEVICE_INFO")
	fileDir := flag.String("filedir", "",
		"host directory to jail the file service (SYSTEMSERVICE_F* groups "+
			"FOPEN/FCLOSE/FREAD/FWRITE/FDELETE/FRENAME/FFILEFIND) to; without it "+
			"the file groups answer ErrServiceNotSupported")
	enableProc := flag.Bool("enableproc", false,
		"allow the SYSTEMSERVICE_STARTPROCESS group to spawn host processes "+
			"(detached children of adsserver); without it the group answers "+
			"ErrServiceNotSupported")
	flag.Parse()

	if err := run(*port, *name, *fileDir, *enableProc); err != nil {
		fmt.Fprintln(os.Stderr, "adsserver:", err)
		os.Exit(1)
	}
}

// run validates the flags and serves until the process is interrupted
// (SIGINT/SIGTERM close the router conn, which unblocks Serve and ends the
// process cleanly). An empty fileDir leaves the file service disabled;
// enableProc gates the STARTPROCESS group.
func run(port int, name, fileDir string, enableProc bool) error {
	if port < 1 || port > 65535 {
		return fmt.Errorf("port out of range: %d", port)
	}
	if warn := reservedPortWarning(port); warn != "" {
		fmt.Fprintln(os.Stderr, "adsserver: warning:", warn)
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	return serve(defaultRouterAddr, uint16(port), name, fileDir, enableProc, sigCh)
}

// serve registers the server with the router and serves the sample symbol
// table until the conn dies or a signal arrives — whichever happens first
// ends the process:
//
//   - signal: Stop closes the router conn (Start unblocks), wait for Start
//     to return so no goroutine outlives the process, exit 0;
//   - Start returns: a clean peer close (the router went away) exits 0 with
//     a note; anything else is fatal (exit 1).
//
// routerAddr is a parameter so tests can point serve at an in-process
// router on a random port; production always uses defaultRouterAddr.
// The no-hang lifecycle — bounded dial, bounded registration exchange,
// Register-before-Serve ordering — lives in server.StartWithRouter
// (roadmap S7); serve only owns the signal wiring and the exit mapping.
func serve(routerAddr string, port uint16, name, fileDir string, enableProc bool, sigCh chan os.Signal) error {
	s := server.NewServer(name, port)
	if err := addSampleSymbols(s); err != nil {
		return err
	}
	if fileDir != "" {
		if err := s.SetFileRoot(fileDir); err != nil {
			return err
		}
	}
	if enableProc {
		s.SetProcessSpawning(true)
	}

	fmt.Printf("adsserver: %q registering with router %s on AMS port %d, %d sample symbol(s)\n",
		name, routerAddr, port, s.Table().Len())

	done := make(chan error, 1)
	go func() { done <- s.StartWithRouter(routerAddr) }()

	select {
	case err := <-done:
		return serveDone(err)
	case <-sigCh:
		s.Stop() // unblocks Start
		<-done   // wait for Start to return before exiting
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
// 42 ('*'), 0x0102, 1000, -7, 3.5 (IEEE 754 LE), true, "hello" (STRING),
// "hi" (WSTRING). The string symbols carry the whole NUL-terminated PLC
// buffer (text + NUL + zero padding), the wire form of STRING(n)/WSTRING(n).
func addSampleSymbols(s *server.Server) error {
	symbols := []struct {
		name     string
		dataType uint32
		value    []byte
	}{
		{"MAIN.byByte", ads.DTByte, []byte{42}},                                         // 42
		{"MAIN.byWord", ads.DTWord, []byte{0x02, 0x01}},                                 // 0x0102
		{"MAIN.dwDWord", ads.DTDWord, []byte{0xE8, 0x03, 0x00, 0x00}},                   // 1000
		{"MAIN.iInt", ads.DTInt, []byte{0xF9, 0xFF}},                                    // -7
		{"MAIN.rReal", ads.DTReal, []byte{0x00, 0x00, 0x60, 0x40}},                      // 3.5
		{"MAIN.bBool", ads.DTBool, []byte{1}},                                           // true
		{"MAIN.sGreeting", ads.DTString, []byte("hello\x00\x00\x00\x00\x00\x00")},       // STRING(10) "hello"
		{"MAIN.wName", ads.DTWString, []byte{0x68, 0x00, 0x69, 0x00, 0, 0, 0, 0, 0, 0}}, // WSTRING(4) "hi"
	}
	for _, sym := range symbols {
		if err := s.AddSymbol(sym.name, sym.dataType, sym.value); err != nil {
			return fmt.Errorf("add symbol %s: %w", sym.name, err)
		}
	}
	return nil
}
