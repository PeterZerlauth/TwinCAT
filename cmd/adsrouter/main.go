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
	verbose := flag.Bool("log", false, "Enable protocol logging to stderr")
	flag.Parse()

	if err := run(*config, *verbose); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// run loads the router config and serves until stopped.
func run(configFile string, verbose bool) error {
	r, err := router.NewRouter(configFile)
	if err != nil {
		return err
	}
	r.Logging(verbose)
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
