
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

	r, err := router.NewRouter(*config)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer r.Stop()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sig)

	go func() {
		<-sig
		r.Stop()
	}()

	fmt.Printf("ADS Router listening on %s\n", r.ListenAddr())

	if err := r.Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
