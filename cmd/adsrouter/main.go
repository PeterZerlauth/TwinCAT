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

// run loads the config, seeds the route table and serves until the process
// is interrupted (SIGINT/SIGTERM close the listener and all connections).
func run(configPath string) error {
	cfg, err := router.LoadConfig(configPath)
	if err != nil {
		return err
	}
	netId, err := cfg.NetId()
	if err != nil {
		return err
	}
	// router:= router.NewRouter() i want to refactor that,
	// New router, shoulc include the LoadConfig("config.json")
	// the config json includes "AmsRouter.NetId": "192.168.1.20.1.1" and "AmsRouter.TcpPort": 48898 we dont need anyting else!
	// err:= router.Start();
	// router.Run() should be handled internally
	// defer router.Stop()

	// something like Console.WriteLine("Press any Key to stop the ams router")
	// Console.ReadKey()
	
	
	r := router.NewRouterWithNetId(netId, cfg.ListenAddr())

	// rename this function SeedRoutes, in config.LoadRoutes(....)
	// later we also will need a function to add Routes like config.AddRoute(string Name,string Address, string NetID, .. Type)
	// a rote   "AmsRouter.RemoteConnections": [
      { "Name": "RemoteSystem1", "Address": "RemoteSystem1", "NetId": "192.168.1.21.1.1", "Type": "TCP_IP" },

	cfg.SeedRoutes(r)

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sigCh
		r.Stop()
	}()

	fmt.Printf("adsrouter: %s (NetId %s) listening on %s, %d remote route(s)\n",
		cfg.AmsRouter.Name, netId, cfg.ListenAddr(), len(cfg.AmsRouter.RemoteConnections))
	return r.Run()
}
