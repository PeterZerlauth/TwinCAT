// Command adsrouter runs the AMS router service: one process per PC,
// listening on TCP :48898, owning the AMS port namespace (client pool
// 30000–30127 plus config-declared server ports) and the route table of
// remote NetIds.
//
// Everything — identity, listen port, routes — comes from a JSON config
// file (see the format in roadmap.md); there are no --netid/--route flags.
package main

import (
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/PeterZerlauth/TwinCAT/router"
)

func main() {
	configPath := flag.String("config", "config.json", "router config file (JSON)")
	flag.Parse()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	if err := run(*configPath, sigCh); err != nil {
		fmt.Fprintln(os.Stderr, "adsrouter:", err)
		os.Exit(1)
	}
}

// run builds the router straight from the config file — identity, listen
// address and the remote route table all come from it (router.NewRouter) —
// and serves until a signal arrives on sigCh (SIGINT/SIGTERM from main's
// handler; Ctrl+C on a console): Stop closes the listener and all
// connections, and Run returns cleanly. sigCh is a parameter so tests can
// drive the shutdown without touching the process signal table.
func run(configPath string, sigCh chan os.Signal) error {
	r, err := router.NewRouter(configPath)
	if err != nil {
		return err
	}
	defer r.Stop()

	go func() {
		<-sigCh
		r.Stop()
	}()

	fmt.Printf("adsrouter: %s (NetId %s) listening on %s, %d remote route(s)\n",
		r.Name(), r.NetId(), r.ListenAddr(), r.RouteCount())
	fmt.Println("adsrouter: press Ctrl+C to stop")
	return r.Run()
}
