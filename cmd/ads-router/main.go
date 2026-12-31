package main

import (
	"context"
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

	config := &explicitString{val: configFileName}
	level := flag.Int("log", int(slog.LevelInfo), "Set protocol log level (slog.Level int; overrides Logging.Level)")
	flag.Var(config, "config", "Router configuration JSON")
	show := flag.Bool("show", false, "Print the current configuration and exit")
	svcRun := flag.Bool("service", false, "Run under the OS service manager (Windows)")
	svcInstall := flag.Bool("install", false, "Install the OS service (Windows)")
	svcUninstall := flag.Bool("uninstall", false, "Uninstall the OS service (Windows)")
	svcStart := flag.Bool("start", false, "Start the installed OS service (Windows)")
	svcStop := flag.Bool("stop", false, "Stop the installed OS service (Windows)")
	svcStatus := flag.Bool("status", false, "Show the installed OS service status (Windows)")
	flag.Usage = func() { printUsage(os.Stderr) }
	flag.Parse()

	// -log only overrides the config's Logging.Level when
	// it was actually passed on the command line.
	logSet := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "log" {
			logSet = true
		}
	})

	// -show is a read-only query: print the current
	// configuration and exit. It creates no files and
	// starts no router or service work.
	if *show {
		path := config.val
		if config.visited {
			if _, err := os.Stat(path); err != nil {
				die(err)
			}
		} else {
			path = showConfigPath()
		}
		if err := printConfigShow(os.Stdout, path); err != nil {
			die(err)
		}
		return
	}

	// Service operations run before the console path;
	// service mode auto-creates a missing config file.
	ran, svcErr := handleServiceOp(config, *level, logSet, serviceOps{
		run:       *svcRun,
		install:   *svcInstall,
		uninstall: *svcUninstall,
		start:     *svcStart,
		stop:      *svcStop,
		status:    *svcStatus,
	})
	if ran {
		if svcErr != nil {
			fmt.Fprintf(os.Stderr, "ads-router: %v\n", svcErr)
			os.Exit(1)
		}
		return
	}

	// Without -config, search ./config.json, then the
	// per-user XDG config, creating a default when needed.
	if !config.visited {
		config.val = defaultConfigPath()
	}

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
	if logSet {
		r.Logging(slog.Level(*level))
	}
	enableUDPDefault(r)

	if err := r.Start(); err != nil {
		die(err)
	}
	defer func() { _ = r.Stop() }()

	// Ctrl+C and SIGTERM stop the router cleanly.
	ctx, stop := signal.NotifyContext(
		context.Background(),
		os.Interrupt,
		syscall.SIGTERM,
	)
	defer stop()

	info := r.ConfigInfo()
	printConfigInfo(os.Stdout, info, r.NetId().String(),
		effectiveLevel(*level, logSet, info.LogLevel))

	printListenStatus(os.Stdout, info, r.ListenAddress(), r.UDPListenAddress())

	fmt.Println("Press Ctrl+C to stop the router")

	// Wait for Ctrl+C or SIGTERM.
	<-ctx.Done()

	fmt.Println("Shutdown signal received...")

	if err := r.Stop(); err != nil {
		fmt.Fprintf(os.Stderr, "Error stopping router: %v\n", err)
	}

	fmt.Println("Router stopped")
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
