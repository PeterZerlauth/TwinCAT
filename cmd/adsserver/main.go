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

	s := server.NewServer("GoAdsServer", 25000) // we simpliy that, for better readability

	s.AddSymbol("MAIN.byByte", ads.DTByte, []byte{42})
	s.AddSymbol("MAIN.byWord", ads.DTWord, []byte{0x02, 0x01})
	s.AddSymbol("MAIN.dwDWord", ads.DTDWord, []byte{0xE8, 0x03, 0x00, 0x00})
	s.AddSymbol("MAIN.iInt", ads.DTInt, []byte{0xF9, 0xFF})
	s.AddSymbol("MAIN.rReal", ads.DTReal, []byte{0x00, 0x00, 0x60, 0x40})
	s.AddSymbol("MAIN.bBool", ads.DTBool, []byte{1})
	s.AddSymbol("MAIN.sGreeting", ads.DTString, []byte("hello\x00\x00\x00\x00\x00\x00"))
	s.AddSymbol("MAIN.wName", ads.DTWString, []byte{0x68, 0x00, 0x69, 0x00, 0, 0, 0, 0, 0, 0})

	// RPC method hosting (Beckhoff C# parity: in .NET you derive from
	// TwinCAT.Ads.Server.AdsServer and override the indication handlers;
	// here we host a method on a symbol instead). Register the target
	// symbol first, then attach the method. Sum adds two DINT arguments —
	// see InvokeRpcMethod in cmd/adsclient.
	s.AddSymbol("MAIN.calc", ads.DTBigType, make([]byte, 8))
	if err := s.RegisterRpcMethod(server.RpcMethod{
		SymbolPath: "MAIN.calc",
		MethodName: "Sum",
		In: []server.RpcParam{
			{Name: "a", DataType: ads.DTDInt},
			{Name: "b", DataType: ads.DTDInt},
		},
		Ret: server.RpcParam{DataType: ads.DTDInt},
		Invoke: func(in []any) (any, []any, error) {
			a, b := in[0].(int32), in[1].(int32)
			return a + b, nil, nil
		},
	}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	// Handler override hooks (Beckhoff C# parity: override OnReadAsync /
	// OnWriteAsync on TwinCAT.Ads.Server.AdsServer). The symbolic hooks
	// serve value access by name straight from the symbol table; symbol
	// info and name→handle requests keep their built-in shapes. The raw
	// OnRead/OnWrite hooks take over any other index group instead.
	s.OnReadBySymbol = func(name string, length int) ([]byte, error) {
		sym, err := s.Table().Get(name)
		if err != nil {
			return nil, err
		}
		return sym.Value, nil
	}
	s.OnWriteBySymbol = func(name string, data []byte) error {
		return s.Table().Set(name, data)
	}
	s.OnReadWriteBySymbol = func(name string, readSize int, writeData []byte) ([]byte, error) {
		return s.Table().ReadWrite(name, writeData)
	}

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
