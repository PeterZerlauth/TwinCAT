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
	if err := run(config.val, *level, config.visited); err != nil {
		fmt.Fprintf(os.Stderr, "router: %v\n\n", err)
		printUsage(os.Stderr)
		os.Exit(1)
	}
}

// run loads the router config and serves until stopped.
// requireFile rejects a missing config file instead of
// falling back to the zero-config defaults.
func run(configFile string, level int, requireFile bool) error {
	if requireFile {
		if _, err := os.Stat(configFile); err != nil {
			return err
		}
	}
	r, err := router.NewRouter(configFile)
	if err != nil {
		return err
	}
	r.Logging(slog.Level(level))
	enableUDPDefault(r)
	defer func() { _ = r.Stop() }()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sig)

	go func() {
		<-sig
		_ = r.Stop()
	}()

	fmt.Printf("ADS Router listening on %s\n", r.ListenAddr())
	if r.UDPListenAddr() != "" {
		fmt.Printf("ADS UDP discovery/addroute on %s\n", r.UDPListenAddr())
	}
	fmt.Println("Press Ctrl+C to stop the router")
	return r.Run()
}

// enableUDPDefault turns on the UDP services listener
// when the config leaves it unset. Real TwinCAT
// routers always answer broadcast searches, so the
// command-line router defaults to port 48899.
func enableUDPDefault(r *router.Router) {
	if r.UDPListenAddr() == "" {
		r.EnableUDP(fmt.Sprintf(":%d", router.DefaultUdpPort))
	}
}
