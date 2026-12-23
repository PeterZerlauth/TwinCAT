//go:build benchmark

// In-process testing.B microbenchmarks for the ADS stack's hot paths: frame
// encode/decode, symbol-table lookup, the server's frame handler, and a full
// router-dispatch round trip. They measure micro-level regressions in a
// single process (no C++, no exec, no CSV); the cross-client throughput and
// latency sweep lives in main.go/sweep.go instead.
//
// They live behind the "benchmark" build tag so the default `go test ./...`
// gate never compiles or runs them. Run them with:
//
//	go test -tags benchmark -run '^$' -bench . -benchmem ./benchmark/
//
// or as an opt-in CI job. -race is deliberately off for benchmark runs (the
// roadmap keeps correctness gating separate from performance measurement).
package main

import (
	"bytes"
	"fmt"
	"net"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/client"
	"github.com/PeterZerlauth/TwinCAT/router"
	"github.com/PeterZerlauth/TwinCAT/server"
)

const (
	microNetIDStr   = "192.168.100.10.1.1"
	microServerPort = 851
	microServerName = "MICROSERVER"

	// microSymCount is the table size the lookup benchmarks run against —
	// large enough that a linear scan would dominate, small enough to stay
	// fast under -benchmem.
	microSymCount = 1000
)

// microNetID parses the fixture NetId, failing the benchmark on error.
func microNetID(t testing.TB) ads.NetId {
	t.Helper()
	id, err := ads.ParseNetId(microNetIDStr)
	if err != nil {
		t.Fatalf("parse netid: %v", err)
	}
	return id
}

// newMicroServer builds a server whose table holds microSymCount writable
// DINT symbols named MICRO.d0..MICRO.dN-1. Handles are the 1-based insertion
// index, so MICRO.d0 is handle 1. It returns the server and that handle.
func newMicroServer(t testing.TB) (*server.Server, uint32) {
	t.Helper()
	s := server.NewServer(microServerName, microServerPort)
	tbl := s.Table()
	sym, err := tbl.Add("MICRO.d0", ads.DTDInt, []byte{0, 0, 0, 0}, true)
	if err != nil {
		t.Fatalf("add MICRO.d0: %v", err)
	}
	for i := 1; i < microSymCount; i++ {
		name := fmt.Sprintf("MICRO.d%d", i)
		if _, err := tbl.Add(name, ads.DTDInt, []byte{byte(i), 0, 0, 0}, true); err != nil {
			t.Fatalf("add %s: %v", name, err)
		}
	}
	return s, sym.Handle
}

// microAddr is a fixed source address for handler calls (the handler does not
// validate it for read/write paths).
func microAddr() ads.Addr {
	return ads.Addr{NetId: ads.NetId{10, 100, 168, 192, 1, 1}, Port: 30000}
}

// ---------------------------------------------------------------------------
// Frame encode / decode.
// ---------------------------------------------------------------------------

// BenchmarkFrameEncode measures building one complete wire frame
// (TcpHeader + AoE header + payload) for a 1 KiB write payload.
func BenchmarkFrameEncode(b *testing.B) {
	hdr := ads.Header{
		TargetNetId: microNetID(b),
		TargetPort:  microServerPort,
		SourceNetId: microNetID(b),
		SourcePort:  30000,
		CmdId:       ads.CmdWrite,
		StateFlags:  ads.StateFlagRequest,
		InvokeId:    1,
	}
	payload := makePayload(1024)
	hdr.Length = uint32(len(payload))

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = ads.EncodeFrame(hdr, payload)
	}
}

// BenchmarkFrameDecode measures parsing one complete wire frame back into a
// header and payload (1 KiB write payload).
func BenchmarkFrameDecode(b *testing.B) {
	hdr := ads.Header{
		TargetNetId: microNetID(b),
		TargetPort:  microServerPort,
		SourceNetId: microNetID(b),
		SourcePort:  30000,
		CmdId:       ads.CmdWrite,
		StateFlags:  ads.StateFlagRequest,
		InvokeId:    1,
	}
	payload := makePayload(1024)
	hdr.Length = uint32(len(payload))
	frame := ads.EncodeFrame(hdr, payload)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, err := ads.DecodeFrame(bytes.NewReader(frame)); err != nil {
			b.Fatal(err)
		}
	}
}

// ---------------------------------------------------------------------------
// Symbol-table lookup.
// ---------------------------------------------------------------------------

// BenchmarkSymbolGetByName measures a name lookup in the micro table.
func BenchmarkSymbolGetByName(b *testing.B) {
	s := server.NewServer(microServerName+"-lookup", microServerPort)
	fillMicroTable(b, s.Table())
	tbl := s.Table()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		name := fmt.Sprintf("MICRO.d%d", i%microSymCount)
		sym, err := tbl.Get(name)
		if err != nil {
			b.Fatal(err)
		}
		_ = sym.Handle
	}
}

// BenchmarkSymbolGetByHandle measures a handle lookup in the micro table.
func BenchmarkSymbolGetByHandle(b *testing.B) {
	s := server.NewServer(microServerName+"-lookup", microServerPort)
	fillMicroTable(b, s.Table())
	tbl := s.Table()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sym, err := tbl.GetByHandle(uint32(i%microSymCount) + 1)
		if err != nil {
			b.Fatal(err)
		}
		_ = sym.Name
	}
}

// BenchmarkSymbolInfoByName measures the 0xF009 path: serialise one symbol's
// info entry by name.
func BenchmarkSymbolInfoByName(b *testing.B) {
	s := server.NewServer(microServerName+"-info", microServerPort)
	fillMicroTable(b, s.Table())
	tbl := s.Table()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		name := fmt.Sprintf("MICRO.d%d", i%microSymCount)
		if _, err := tbl.InfoByName(name); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkSymbolUploadBlob measures serialising the whole table to the
// 0xF00B upload blob.
func BenchmarkSymbolUploadBlob(b *testing.B) {
	s := server.NewServer(microServerName+"-blob", microServerPort)
	fillMicroTable(b, s.Table())
	tbl := s.Table()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := tbl.UploadBlob(); err != nil {
			b.Fatal(err)
		}
	}
}

// fillMicroTable populates tbl with microSymCount writable DINT symbols.
func fillMicroTable(b testing.TB, tbl *server.SymbolTable) {
	b.Helper()
	for i := 0; i < microSymCount; i++ {
		name := fmt.Sprintf("MICRO.d%d", i)
		if _, err := tbl.Add(name, ads.DTDInt, []byte{byte(i), 0, 0, 0}, true); err != nil {
			b.Fatalf("add %s: %v", name, err)
		}
	}
}

// ---------------------------------------------------------------------------
// Server frame handler (in-process, no transport).
// ---------------------------------------------------------------------------

// BenchmarkHandlerReadByHandle measures the server's CmdRead path for a
// 4-byte DINT read by handle (the AoE parse, table lookup and response
// build, without any socket).
func BenchmarkHandlerReadByHandle(b *testing.B) {
	s, handle := newMicroServer(b)
	netID := microNetID(b)
	payload := ads.ReadRequest{
		IGroup:  ads.IGrpSymValByHnd,
		IOffset: handle,
		Size:    4,
	}.Encode()
	hdr := ads.Header{
		TargetNetId: netID,
		TargetPort:  microServerPort,
		SourceNetId: netID,
		SourcePort:  30000,
		CmdId:       ads.CmdRead,
		StateFlags:  ads.StateFlagRequest,
		Length:      uint32(len(payload)),
		InvokeId:    1,
	}
	src := microAddr()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, err := s.HandleFrame(src, hdr, payload); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkHandlerReadWrite measures the server's CmdReadWrite path for a
// 4-byte DINT read-write by handle.
func BenchmarkHandlerReadWrite(b *testing.B) {
	s, handle := newMicroServer(b)
	netID := microNetID(b)
	payload := ads.ReadWriteRequest{
		IGroup:    ads.IGrpSymValByHnd,
		IOffset:   handle,
		ReadSize:  4,
		WriteSize: 4,
		WriteData: makePayload(4),
	}.Encode()
	hdr := ads.Header{
		TargetNetId: netID,
		TargetPort:  microServerPort,
		SourceNetId: netID,
		SourcePort:  30000,
		CmdId:       ads.CmdReadWrite,
		StateFlags:  ads.StateFlagRequest,
		Length:      uint32(len(payload)),
		InvokeId:    1,
	}
	src := microAddr()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, err := s.HandleFrame(src, hdr, payload); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkHandlerReadState measures the server's CmdReadState path.
func BenchmarkHandlerReadState(b *testing.B) {
	s, _ := newMicroServer(b)
	netID := microNetID(b)
	hdr := ads.Header{
		TargetNetId: netID,
		TargetPort:  microServerPort,
		SourceNetId: netID,
		SourcePort:  30000,
		CmdId:       ads.CmdReadState,
		StateFlags:  ads.StateFlagRequest,
		InvokeId:    1,
	}
	src := microAddr()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, err := s.HandleFrame(src, hdr, nil); err != nil {
			b.Fatal(err)
		}
	}
}

// ---------------------------------------------------------------------------
// Router dispatch (full loopback round trip, single process).
// ---------------------------------------------------------------------------

// BenchmarkRouterDispatchRead measures a complete client→router→server→router
// →client round trip for a 4-byte read by handle, with the router and server
// running in this process. It captures the dispatch + forwarding overhead the
// pure-handler benchmarks above exclude.
func BenchmarkRouterDispatchRead(b *testing.B) {
	netID := microNetID(b)
	r := router.NewRouterWithNetId(netID, "127.0.0.1:0")
	if err := r.Start(); err != nil {
		b.Fatalf("start router: %v", err)
	}
	defer r.Stop()

	s, handle := newMicroServer(b)
	conn, err := net.Dial("tcp", r.Address())
	if err != nil {
		b.Fatalf("dial router: %v", err)
	}
	if err := s.Register(conn); err != nil {
		b.Fatalf("register server: %v", err)
	}
	go func() { _ = s.Serve(conn) }()

	c, err := client.Dial(r.Address())
	if err != nil {
		b.Fatalf("dial client: %v", err)
	}
	defer c.Close()
	if err := c.Connect(microNetIDStr, microServerPort); err != nil {
		b.Fatalf("connect client: %v", err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := c.ReadByHandle(handle, 4); err != nil {
			b.Fatalf("read: %v", err)
		}
	}
}
