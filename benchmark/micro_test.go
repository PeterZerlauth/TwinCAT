//go:build benchmark

// In-process ADS microbenchmarks (tag: benchmark).
// Run: go test -tags benchmark ./benchmark.
package main

import (
	"bytes"
	"fmt"
	"io"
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

	// microSymCount is the lookup table's size.
	microSymCount = 1000
)

// microNetID parses the fixture NetId.
func microNetID(t testing.TB) ads.NetId {
	t.Helper()
	id, err := ads.ParseNetId(microNetIDStr)
	if err != nil {
		t.Fatalf("parse netid: %v", err)
	}
	return id
}

// newMicroServer builds a table of writable DINT
// symbols and returns the server and first handle.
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

// microAddr is a fixed source address for handlers.
func microAddr() ads.Addr {
	return ads.Addr{NetId: ads.NetId{10, 100, 168, 192, 1, 1}, Port: 30000}
}

// ---- Frame encode / decode ----

// BenchmarkFrameEncode encodes one full 1 KiB
// write wire frame.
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

// BenchmarkFrameDecode parses a full 1 KiB frame.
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

// ---- Symbol-table lookup ----

// BenchmarkSymbolGetByName looks up by name.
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

// BenchmarkSymbolGetByHandle looks up by handle.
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

// BenchmarkSymbolInfoByName serialises 0xF009 info.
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

// BenchmarkSymbolUploadBlob builds the 0xF00B blob.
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

// fillMicroTable fills tbl with DINT symbols.
func fillMicroTable(b testing.TB, tbl *server.SymbolTable) {
	b.Helper()
	for i := 0; i < microSymCount; i++ {
		name := fmt.Sprintf("MICRO.d%d", i)
		if _, err := tbl.Add(name, ads.DTDInt, []byte{byte(i), 0, 0, 0}, true); err != nil {
			b.Fatalf("add %s: %v", name, err)
		}
	}
}

// ---- Server frame handler (in-process) ----

// BenchmarkHandlerReadByHandle measures the server's
// CmdRead path, 4-byte DINT by handle, no socket.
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

// BenchmarkHandlerReadWrite measures the server's
// CmdReadWrite path.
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

// BenchmarkHandlerReadState: server CmdReadState.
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

// ---- Router dispatch (loopback round trip) ----

// BenchmarkRouterDispatchRead measures a full
// client→router→server→client round trip.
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

// BenchmarkRouterDispatchReadWriteLarge measures a full
// client->router->server->client CmdReadWrite round trip
// with a large payload: the rw_hnd weak-cell path.
func BenchmarkRouterDispatchReadWriteLarge(b *testing.B) {
	const size = 64 << 10 // 64 KiB; a weak sweep cell
	netID := microNetID(b)
	r := router.NewRouterWithNetId(netID, "127.0.0.1:0")
	if err := r.Start(); err != nil {
		b.Fatalf("start router: %v", err)
	}
	defer r.Stop()

	s := server.NewServer("RWBIG", microServerPort)
	sym, err := s.Table().Add("RWBIG.big", ads.DTBigType, make([]byte, size), true)
	if err != nil {
		b.Fatalf("add symbol: %v", err)
	}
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

	payload := makePayload(size)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := c.ReadWriteByHandle(sym.Handle, size, payload); err != nil {
			b.Fatalf("readwrite: %v", err)
		}
	}
}

// BenchmarkRouterDispatchReadWriteInto compares the full
// CmdReadWrite round trip with and without a decode target:
// "alloc" allocates a fresh read-back payload, "into" decodes
// straight into a reused buffer — the rw_hnd parity path.
func BenchmarkRouterDispatchReadWriteInto(b *testing.B) {
	for _, size := range []int{64 << 10, 1 << 20} {
		size := size
		b.Run(fmt.Sprintf("%dKiB", size>>10), func(b *testing.B) {
			netID := microNetID(b)
			r := router.NewRouterWithNetId(netID, "127.0.0.1:0")
			if err := r.Start(); err != nil {
				b.Fatalf("start router: %v", err)
			}
			defer r.Stop()

			s := server.NewServer("RWINTO", microServerPort)
			sym, err := s.Table().Add("RWINTO.big", ads.DTBigType, make([]byte, size), true)
			if err != nil {
				b.Fatalf("add symbol: %v", err)
			}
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

			payload := makePayload(size)
			buf := make([]byte, size)
			b.Run("alloc", func(b *testing.B) {
				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					if _, err := c.ReadWriteByHandle(sym.Handle, uint32(size), payload); err != nil {
						b.Fatalf("readwrite: %v", err)
					}
				}
			})
			b.Run("into", func(b *testing.B) {
				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					if _, err := c.ReadWriteByHandleInto(sym.Handle, payload, buf); err != nil {
						b.Fatalf("readwrite into: %v", err)
					}
				}
			})
		})
	}
}

// BenchmarkRouterDispatchReadLarge measures a full
// client->router->server->client CmdRead round trip with
// a large payload: the read_hnd/read_name weak-cell path.
func BenchmarkRouterDispatchReadLarge(b *testing.B) {
	for _, size := range []int{64 << 10, 1 << 20} {
		b.Run(fmt.Sprintf("%dKiB", size>>10), func(b *testing.B) {
			netID := microNetID(b)
			r := router.NewRouterWithNetId(netID, "127.0.0.1:0")
			if err := r.Start(); err != nil {
				b.Fatalf("start router: %v", err)
			}
			defer r.Stop()

			s := server.NewServer("RDBIG", microServerPort)
			sym, err := s.Table().Add("RDBIG.big", ads.DTBigType, make([]byte, size), true)
			if err != nil {
				b.Fatalf("add symbol: %v", err)
			}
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
				if _, err := c.ReadByHandle(sym.Handle, uint32(size)); err != nil {
					b.Fatalf("read: %v", err)
				}
			}
		})
	}
}

// BenchmarkRouterDispatchWriteLarge measures a full
// client->router->server CmdWrite round trip with a large
// payload: the write_hnd weak-cell path.
func BenchmarkRouterDispatchWriteLarge(b *testing.B) {
	for _, size := range []int{64 << 10, 1 << 20} {
		b.Run(fmt.Sprintf("%dKiB", size>>10), func(b *testing.B) {
			netID := microNetID(b)
			r := router.NewRouterWithNetId(netID, "127.0.0.1:0")
			if err := r.Start(); err != nil {
				b.Fatalf("start router: %v", err)
			}
			defer r.Stop()

			s := server.NewServer("WRBIG", microServerPort)
			sym, err := s.Table().Add("WRBIG.big", ads.DTBigType, make([]byte, size), true)
			if err != nil {
				b.Fatalf("add symbol: %v", err)
			}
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

			payload := makePayload(size)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if err := c.WriteByHandle(sym.Handle, payload); err != nil {
					b.Fatalf("write: %v", err)
				}
			}
		})
	}
}

// BenchmarkRouterDispatchReadInto compares the full read
// round trip with and without a decode target: "alloc"
// allocates a fresh response payload, "into" decodes
// straight into a reused buffer.
func BenchmarkRouterDispatchReadInto(b *testing.B) {
	for _, size := range []int{64 << 10, 1 << 20} {
		size := size
		b.Run(fmt.Sprintf("%dKiB", size>>10), func(b *testing.B) {
			netID := microNetID(b)
			r := router.NewRouterWithNetId(netID, "127.0.0.1:0")
			if err := r.Start(); err != nil {
				b.Fatalf("start router: %v", err)
			}
			defer r.Stop()

			s := server.NewServer("RDINTO", microServerPort)
			sym, err := s.Table().Add("RDINTO.big", ads.DTBigType, make([]byte, size), true)
			if err != nil {
				b.Fatalf("add symbol: %v", err)
			}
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

			buf := make([]byte, size)
			b.Run("alloc", func(b *testing.B) {
				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					if _, err := c.ReadByHandle(sym.Handle, uint32(size)); err != nil {
						b.Fatalf("read: %v", err)
					}
				}
			})
			b.Run("into", func(b *testing.B) {
				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					if _, err := c.ReadByHandleInto(sym.Handle, buf); err != nil {
						b.Fatalf("read into: %v", err)
					}
				}
			})
		})
	}
}

// BenchmarkPayloadReadFresh measures make + io.ReadFull:
// the per-response payload cost DecodeFrame pays today.
// BenchmarkPayloadReadReused measures io.ReadFull into a
// reused buffer: the ceiling of a decode-into-target path.
func BenchmarkPayloadReadFresh(b *testing.B) {
	for _, size := range []int{64 << 10, 1 << 20} {
		b.Run(fmt.Sprintf("%dKiB", size>>10), func(b *testing.B) {
			data := makePayload(size)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				r := bytes.NewReader(data)
				buf := make([]byte, size)
				if _, err := io.ReadFull(r, buf); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkPayloadReadReused(b *testing.B) {
	for _, size := range []int{64 << 10, 1 << 20} {
		b.Run(fmt.Sprintf("%dKiB", size>>10), func(b *testing.B) {
			data := makePayload(size)
			buf := make([]byte, size)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				r := bytes.NewReader(data)
				if _, err := io.ReadFull(r, buf); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
