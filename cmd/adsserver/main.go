
package main

import (
	"flag"
	"fmt"
	"net"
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
	s.AddSymbol("MAIN.sGreeting", ads.DTString, []byte("hello\x00\x00\x00\x00\x00\x00"))
	s.AddSymbol("MAIN.wName", ads.DTWString, []byte{0x68, 0x00, 0x69, 0x00, 0, 0, 0, 0, 0, 0})

	if *fileDir != "" {
		if err := s.SetFileRoot(*fileDir); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}

	if *enableProc {
		s.SetProcessSpawning(true)
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	done := make(chan error, 1)
	go func() {
		done <- s.StartWithRouter(net.JoinHostPort("127.0.0.1", "48898"))
	}()

	fmt.Printf("adsserver: %s listening on AMS port %d\n", *name, *port)

	select {
	case err := <-done:
		if err != nil {
			fmt.Fprintln(os.Stderr, "adsserver:", err)
			os.Exit(1)
		}
	case <-sigCh:
		s.Stop()
		<-done
	}
}
