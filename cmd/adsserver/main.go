package main

import (
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/server"
)

func main() {
	port := flag.Int("port", 26000, "AMS port")
	name := flag.String("name", "GoAdsServer", "device name")
	fileDir := flag.String("filedir", "", "file service root directory")
	enableProc := flag.Bool("enableproc", false, "enable process spawning")
	flag.Parse()

	s := server.NewServer(*name, uint16(*port))
	s.AddSymbol("MAIN.byByte", ads.DTByte, []byte{42})
	s.AddSymbol("MAIN.byWord", ads.DTWord, []byte{0x02, 0x01})
	s.AddSymbol("MAIN.dwDWord", ads.DTDWord, []byte{0xE8, 0x03, 0x00, 0x00})
	s.AddSymbol("MAIN.iInt", ads.DTInt, []byte{0xF9, 0xFF})
	s.AddSymbol("MAIN.rReal", ads.DTReal, []byte{0x00, 0x00, 0x60, 0x40})
	s.AddSymbol("MAIN.bBool", ads.DTBool, []byte{1})

	_ = fileDir
	_ = enableProc

	if err := s.Start(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer s.Stop()

	fmt.Printf("Server started: name=%s, port=%d\n", *name, *port)

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sig)

	go func() {
		<-sig
		s.Stop()
	}()

	// Block until signal
	select {}
}
