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

// demoPose is the live-bound reflect symbol's Go type.
type demoPose struct {
	X int32
	Y int32
}

func main() {
	port := flag.Int("port", 26000, "AMS port")
	name := flag.String("name", "GoAdsServer", "device name")
	fileDir := flag.String("filedir", "", "file service root directory")
	enableProc := flag.Bool("enableproc", false, "enable process spawning")
	flag.Parse()

	s := server.NewServer(*name, uint16(*port))
	_ = s.AddSymbol("MAIN.byByte", ads.DTByte, []byte{42})
	_ = s.AddSymbol("MAIN.byWord", ads.DTWord, []byte{0x02, 0x01})
	_ = s.AddSymbol("MAIN.dwDWord", ads.DTDWord, []byte{0xE8, 0x03, 0x00, 0x00})
	_ = s.AddSymbol("MAIN.iInt", ads.DTInt, []byte{0xF9, 0xFF})
	_ = s.AddSymbol("MAIN.rReal", ads.DTReal, []byte{0x00, 0x00, 0x60, 0x40})
	_ = s.AddSymbol("MAIN.bBool", ads.DTBool, []byte{1})

	// MAIN.gear is an enum-typed symbol; the wire carries the
	// base type (DINT) plus the enum type name.
	_ = s.AddEnumSymbol("MAIN.gear", "E_Gear", ads.DTDInt, int32(1))

	// MAIN.pose is a reflect symbol bound to a live Go value:
	// reads re-encode from the struct, writes decode into it.
	_ = s.AddReflectSymbol("MAIN.pose", &demoPose{X: 1, Y: 2})

	// MAIN.player is one BIGTYPE struct symbol. Fields are
	// packed little-endian in declaration order, no padding.
	_ = s.AddStructSymbol("MAIN.player",
		ads.Field("Health", ads.DTDInt, int32(100)),
		ads.StringField("Name", 32, "hero"),
		ads.Field("Speed", ads.DTReal, float32(3.5)))

	// MAIN.calc hosts an RPC method; RegisterRpc2 reflects
	// its int32 signature into DINT parameters and return.
	_ = s.AddSymbol("MAIN.calc", ads.DTBigType, make([]byte, 8))
	if err := server.RegisterRpc2(s, "MAIN.calc", "Sum",
		func(a, b int32) int32 { return a + b }); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	// Name-based value access defaults to the symbol
	// table; OnRead/OnWrite/OnReadWrite hooks are opt-in
	// overrides that must serve all index groups.

	if *fileDir != "" {
		if err := s.SetFileRoot(*fileDir); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	s.SetProcessSpawning(*enableProc)

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sig)

	go func() {
		<-sig
		s.Stop()
	}()

	fmt.Printf("Starting server: name=%s, port=%d\n", *name, *port)

	// Start registers on the router and blocks until
	// Stop (signal) or the conn dies.
	if err := s.Start(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
