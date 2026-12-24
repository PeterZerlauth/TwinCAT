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

	// An enum-typed symbol: {attribute 'qualified_only'} and
	// {attribute 'strict'} are TwinCAT COMPILE-TIME attributes on the enum
	// declaration — they live in the PLC project and never cross the ADS
	// wire. What crosses the wire for an enum variable is its base type
	// code (DINT here) plus the enum's type name ("E_Gear") — exactly what
	// a real TwinCAT target reports; the client reads it as the base type.
	s.AddSymbolWithTypeName("MAIN.gear", ads.DTDInt, "E_Gear", []byte{1, 0, 0, 0})

	// Struct support: a struct is one BIGTYPE symbol whose wire image is
	// the packed little-endian concatenation of its field encodings in
	// declaration order — no alignment padding (a server-defined
	// convention; a real TwinCAT target may pad, so flattened name.field
	// symbols are the interop-friendly alternative). Fields may be any
	// fixed-size type or STRING/WSTRING (Size = the STRING/WSTRING wire
	// buffer); BIGTYPE, VOID and nested-composite fields are rejected.
	// The client mirrors the same declaration with ReadStruct /
	// WriteStruct (client/struct.go); for member-level access register
	// flattened MAIN.player.Health symbols alongside the struct.
	s.AddStructSymbol("MAIN.player", []ads.StructField{
		{Name: "Health", DataType: ads.DTDInt},
		{Name: "Name", DataType: ads.DTString, Size: 32},
		{Name: "Speed", DataType: ads.DTReal},
	}, []any{int32(100), "hero", float32(3.5)})

	// RPC method hosting (Beckhoff C# parity: in .NET you derive from
	// TwinCAT.Ads.Server.AdsServer and override the indication handlers;
	// here we host a method on a symbol instead). Register the target
	// symbol first, then attach the method. RegisterRpc2 reflects over the
	// handler's signature: its int32 parameters become two DINT VAR_INPUTs
	// and its int32 return becomes a DINT return — see InvokeRpcMethod in
	// client/rpc.go.
	s.AddSymbol("MAIN.calc", ads.DTBigType, make([]byte, 8))
	if err := server.RegisterRpc2(s, "MAIN.calc", "Sum",
		func(a, b int32) int32 { return a + b }); err != nil {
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

	// The raw hook family (OnRead/OnWrite/OnReadWrite, signature
	// (indexGroup, indexOffset uint, ...)) takes over EVERY non-name-based
	// request of its command — including 0xF003 (name→handle), 0xF005 (by
	// handle) and 0xF00A–0xF00C (symbol download/upload). A raw hook does
	// not see the request tail, so it cannot resolve symbol names:
	// installing it live here would break 0xF003 and with it the typed
	// client Read/Write by name. A server that installs raw hooks must
	// serve those groups itself, e.g.:
	//
	//	s.OnRead = func(indexGroup, indexOffset uint, length int) ([]byte, error) {
	//		switch indexGroup {
	//		case ads.IGrpSymValByHnd: // 0xF005: read by handle
	//			sym, err := s.Table().GetByHandle(uint32(indexOffset))
	//			if err != nil {
	//				return nil, err
	//			}
	//			return sym.Value, nil
	//		case ads.IGrpSymUpload: // 0xF00B: the whole table
	//			return s.Table().UploadBlob()
	//		case ads.IGrpSymUploadInfo: // 0xF00C: {count, blobSize}
	//			count, size := s.Table().UploadInfo()
	//			b := make([]byte, 8)
	//			binary.LittleEndian.PutUint32(b, count)
	//			binary.LittleEndian.PutUint32(b[4:], size)
	//			return b, nil
	//		}
	//		return nil, ads.ErrServiceNotSupported
	//	}
	//
	// The symbolic family above covers name-based value access; the raw
	// family stays opt-in for servers that want full control of the
	// remaining groups.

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
