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

	if err := run(*configPath); err != nil {
		fmt.Fprintln(os.Stderr, "adsrouter:", err)
		os.Exit(1)
	}
}

// run builds the router straight from the config file — identity, listen
// address and the remote route table all come from it (router.NewRouter) —
// and serves until the process is interrupted: SIGINT/SIGTERM (Ctrl+C on
// a console) close the listener and all connections.
func run(configPath string) error {
	r, err := router.NewRouter(configPath)
	if err != nil {
		return err
	}
	defer r.Stop()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)
	go func() {
		<-sigCh
		r.Stop()
	}()

	fmt.Printf("adsrouter: %s (NetId %s) listening on %s, %d remote route(s)\n",
		r.Name(), r.NetId(), r.ListenAddr(), r.RouteCount())
	fmt.Println("adsrouter: press Ctrl+C to stop")
	return r.Run()
}
