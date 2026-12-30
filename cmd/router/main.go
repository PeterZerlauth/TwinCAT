package main

import (
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/PeterZerlauth/TwinCAT/router"
	"log/slog"
)

// explicitString is a flag value that records whether
// the flag was set on the command line.
type explicitString struct {
	val     string
	visited bool
}

func (e *explicitString) String() string { return e.val }

func (e *explicitString) Set(s string) error {
	e.val = s
	e.visited = true
	return nil
}

func main() {
	// Help tokens are matched before flag parsing so both
	// spellings (-h and /h) work on every platform.
	if wantHelp(os.Args[1:]) {
		printUsage(os.Stdout)
		return
	}

	config := &explicitString{val: "config.json"}
	level := flag.Int("log", int(slog.LevelInfo), "Set protocol log level (slog.Level int; -4=Debug prints, 0+=silent)")
	flag.Var(config, "config", "Router configuration JSON")
	flag.Usage = func() { printUsage(os.Stderr) }
	flag.Parse()

	// An explicitly named config file must exist; the
	// default config.json may be absent (zero-config).
	if config.visited {
		if _, err := os.Stat(config.val); err != nil {
			die(err)
		}
	}

	r, err := router.NewRouter(config.val)
	if err != nil {
		die(err)
	}
	r.Logging(slog.Level(*level))
	enableUDPDefault(r)

	if err := r.Start(); err != nil {
		die(err)
	}
	defer func() { _ = r.Stop() }()

	// Ctrl+C and SIGTERM stop the router cleanly.
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sig
		_ = r.Stop()
	}()

	fmt.Printf("ADS Router listening on %s\n", r.ListenAddress())
	if r.UDPListenAddress() != "" {
		fmt.Printf("ADS UDP discovery/addroute on %s\n", r.UDPListenAddress())
	}
	fmt.Println("Press Ctrl+C to stop the router")

	r.Wait()
	fmt.Println("router stopped")
}

// die prints err with the usage text and exits 1.
func die(err error) {
	fmt.Fprintf(os.Stderr, "router: %v\n\n", err)
	printUsage(os.Stderr)
	os.Exit(1)
}

// enableUDPDefault turns on the UDP services listener
// when the config leaves it unset. Real TwinCAT
// routers always answer broadcast searches, so the
// command-line router defaults to port 48899.
func enableUDPDefault(r *router.Router) {
	if r.UDPListenAddress() == "" {
		r.EnableUDP(fmt.Sprintf(":%d", router.DefaultUdpPort))
	}
}
