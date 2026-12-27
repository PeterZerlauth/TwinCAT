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
	config := flag.String("config", "config.json", "Router configuration")
	flag.Parse()

	if err := run(*config); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// run loads the router config and serves until stopped.
func run(configFile string) error {
	r, err := router.NewRouter(configFile)
	if err != nil {
		return err
	}
	defer func() { _ = r.Stop() }()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sig)

	go func() {
		<-sig
		_ = r.Stop()
	}()

	fmt.Printf("ADS Router listening on %s\n", r.ListenAddr())
	return r.Run()
}
