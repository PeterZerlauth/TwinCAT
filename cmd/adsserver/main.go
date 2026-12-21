// Command adsserver runs the Go AMS server: it dials the router, registers
// a config-declared AMS port, serves an in-memory symbol table (the sample
// symbols of roadmap S6), and shuts down cleanly on SIGINT/SIGTERM.
//
// Everything — identity, port, router address — comes from a JSON config
// file (shape in server/roadmap.md S5 and config.example.json); there are
// no per-symbol flags. The sample symbols are hardcoded defaults.
//
// The lifecycle is built to fail fast and exit cleanly instead of wedging:
// the dial and the registration exchange are deadline-bounded, a signal
// closes the router conn (which unblocks Serve), and a dead router surfaces
// as a clean exit — v1 has no reconnect loop (roadmap S5 decision).
package main

import (
	"encoding/json"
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
)

func main() {
	configPath := flag.String("config", "config.json", "server config file (JSON)")
	flag.Parse()

	if err := run(*configPath); err != nil {
		fmt.Fprintln(os.Stderr, "adsserver:", err)
		os.Exit(1)
	}
}

// run loads the config and serves until the process is interrupted
// (SIGINT/SIGTERM close the router conn, which unblocks Serve and ends the
// process cleanly).
func run(configPath string) error {
	cfg, err := loadConfig(configPath)
	if err != nil {
		return err
	}
	if warn := reservedPortWarning(cfg.AmsServer.Port); warn != "" {
		fmt.Fprintln(os.Stderr, "adsserver: warning:", warn)
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	return serve(cfg, sigCh)
}

// serve dials the router, registers the configured port, and serves the
// sample symbol table until the conn dies or a signal arrives — whichever
// happens first ends the process:
//
//   - signal: close the conn (Serve unblocks), wait for Serve to return so
//     no goroutine outlives the process, exit 0;
//   - Serve returns: a clean peer close (the router went away) exits 0 with
//     a note; anything else is fatal (exit 1).
//
// Register must complete before Serve starts on the same conn (roadmap S5
// ordering rule): both read the conn, and a concurrent Serve would steal the
// router's registration response.
func serve(cfg *ServerConfig, sigCh chan os.Signal) error {
	s := server.NewServer(cfg.AmsServer.Name)
	if err := addSampleSymbols(s.Table()); err != nil {
		return err
	}
	routerNetId, err := cfg.routerNetId()
	if err != nil {
		return err // unreachable via loadConfig (validated there)
	}

	routerAddr := cfg.routerAddr()
	conn, err := net.DialTimeout("tcp", routerAddr, dialTimeout)
	if err != nil {
		return fmt.Errorf("dial router %s: %w", routerAddr, err)
	}
	defer conn.Close()

	// Bound the registration exchange; serving then runs without a deadline.
	if err := conn.SetDeadline(time.Now().Add(registerTimeout)); err != nil {
		return fmt.Errorf("set register deadline: %w", err)
	}
	if err := s.Register(conn, uint16(cfg.AmsServer.Port), routerNetId); err != nil {
		return err
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		return fmt.Errorf("clear register deadline: %w", err)
	}

	fmt.Printf("adsserver: %q registered with router %s on AMS port %d, serving %d sample symbol(s)\n",
		cfg.AmsServer.Name, routerAddr, cfg.AmsServer.Port, s.Table().Len())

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

// ServerConfig is the on-disk shape of the server's JSON config file
// (server/roadmap.md S5): the AMS port is declared statically, mirroring
// TwinCAT's fixed server-port conventions — it is never allocated
// dynamically or inferred from traffic.
type ServerConfig struct {
	AmsServer struct {
		Name   string `json:"Name"` // device name reported via READ_DEVICE_INFO
		Port   int    `json:"Port"` // AMS port to register (static)
		Router struct {
			Address string `json:"Address"` // router host (DNS or IPv4 dotted-decimal)
			Port    int    `json:"Port"`    // router TCP port (default 48898)
			NetId   string `json:"NetId"`   // router AMS NetId
		} `json:"Router"`
	} `json:"AmsServer"`
}

// loadConfig reads and validates a server config file.
func loadConfig(path string) (*ServerConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var cfg ServerConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("adsserver: bad config: %w", err)
	}
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// validate checks the config invariants: Name, Port, Router.Address and
// Router.NetId are required, the NetId parses strictly, both ports are in
// 1–65535, and Router.Port defaults to the AMS router port (48898).
func (c *ServerConfig) validate() error {
	if c.AmsServer.Name == "" {
		return errors.New("adsserver: AmsServer.Name is required")
	}
	if c.AmsServer.Port < 1 || c.AmsServer.Port > 65535 {
		return fmt.Errorf("adsserver: AmsServer.Port out of range: %d", c.AmsServer.Port)
	}
	if c.AmsServer.Router.Address == "" {
		return errors.New("adsserver: AmsServer.Router.Address is required")
	}
	if c.AmsServer.Router.NetId == "" {
		return errors.New("adsserver: AmsServer.Router.NetId is required")
	}
	if _, err := ads.ParseNetId(c.AmsServer.Router.NetId); err != nil {
		return fmt.Errorf("adsserver: AmsServer.Router.NetId: %w", err)
	}
	if c.AmsServer.Router.Port == 0 {
		c.AmsServer.Router.Port = ads.RouterPort
	}
	if c.AmsServer.Router.Port < 1 || c.AmsServer.Router.Port > 65535 {
		return fmt.Errorf("adsserver: AmsServer.Router.Port out of range: %d", c.AmsServer.Router.Port)
	}
	return nil
}

// routerNetId parses the router's NetId (validated by validate).
func (c *ServerConfig) routerNetId() (ads.NetId, error) {
	return ads.ParseNetId(c.AmsServer.Router.NetId)
}

// routerAddr returns the router's TCP address ("host:port" for net.Dial).
func (c *ServerConfig) routerAddr() string {
	return net.JoinHostPort(c.AmsServer.Router.Address, strconv.Itoa(c.AmsServer.Router.Port))
}
