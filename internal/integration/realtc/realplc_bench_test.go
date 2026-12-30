//go:build realtc

package realtc

// Real-PLC performance benchmark — the Go ADS client half of
// the Go-vs-C++ AdsLib gap analysis (roadmap: release tooling).
//
// Read-only by default so it is safe against a live PLC; write
// benchmarks are gated behind REALTC_ALLOW_WRITE. Runs only with
// the `realtc` tag and a reachable PLC:
//
//	REALTC_NETID=192.168.56.1.1.1 \
//	  go test -tags realtc -bench BenchmarkRealPLC -benchtime 3s \
//	         ./integration/realtc/
//
// ns/op is the per-op round-trip latency; lower is better. The C++
// AdsLib counterpart is benchmark/cxx/bench_client, which still
// needs symbol parameterization to target the PLC (roadmap item).

import (
	"os"
	"strconv"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/internal/client"
)

// benchClient dials the router and binds the PLC, or skips
// the benchmark when no PLC NetId is configured.
func benchClient(b *testing.B) *client.Client {
	b.Helper()
	netID := os.Getenv("REALTC_NETID")
	if netID == "" {
		b.Skip("set REALTC_NETID (PLC AMS NetId) to run")
	}
	c, err := client.Dial(env("REALTC_ROUTER", "127.0.0.1:48898"))
	if err != nil {
		b.Fatalf("dial router: %v", err)
	}
	b.Cleanup(func() { _ = c.Close() })
	port, err := strconv.ParseUint(env("REALTC_PORT", "851"), 10, 16)
	if err != nil {
		b.Fatalf("REALTC_PORT: %v", err)
	}
	if err := c.Connect(netID, uint16(port)); err != nil {
		b.Fatalf("connect %s port %d: %v", netID, port, err)
	}
	return c
}

// benchSymbol returns the benchmark target symbol.
func benchSymbol() string {
	return env("REALTC_BENCH_SYMBOL", env("REALTC_SYMBOL", "MAIN.byByte"))
}

// benchBuf returns a zeroed buffer of the symbol's safe size.
func benchBuf(b *testing.B, c *client.Client, name string) []byte {
	b.Helper()
	e, err := c.ReadSymbol(name)
	if err != nil {
		b.Fatalf("ReadSymbol(%s): %v", name, err)
	}
	return make([]byte, readSize(e))
}

// BenchmarkRealPLCReadByName measures one by-name read.
func BenchmarkRealPLCReadByName(b *testing.B) {
	c := benchClient(b)
	name := benchSymbol()
	buf := benchBuf(b, c, name)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := c.ReadByNameInto(name, buf); err != nil {
			b.Fatalf("ReadByName(%s): %v", name, err)
		}
	}
}

// BenchmarkRealPLCReadByHandle measures a by-handle read.
func BenchmarkRealPLCReadByHandle(b *testing.B) {
	c := benchClient(b)
	name := benchSymbol()
	h, err := c.CreateHandle(name)
	if err != nil {
		b.Fatalf("CreateHandle(%s): %v", name, err)
	}
	b.Cleanup(func() { _ = c.DeleteHandle(h) })
	buf := benchBuf(b, c, name)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := c.ReadByHandleInto(h, buf); err != nil {
			b.Fatalf("ReadByHandle: %v", err)
		}
	}
}

// BenchmarkRealPLCReadState measures the fixed state read.
func BenchmarkRealPLCReadState(b *testing.B) {
	c := benchClient(b)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := c.ReadState(); err != nil {
			b.Fatalf("ReadState: %v", err)
		}
	}
}

// BenchmarkRealPLCReadDeviceInfo measures the device-info read.
func BenchmarkRealPLCReadDeviceInfo(b *testing.B) {
	c := benchClient(b)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := c.ReadDeviceInfo(); err != nil {
			b.Fatalf("ReadDeviceInfo: %v", err)
		}
	}
}

// BenchmarkRealPLCWriteByName measures a by-name write. Gated
// behind REALTC_ALLOW_WRITE because writes are invasive.
func BenchmarkRealPLCWriteByName(b *testing.B) {
	if !envSet("REALTC_ALLOW_WRITE") {
		b.Skip("set REALTC_ALLOW_WRITE to run write benchmarks")
	}
	c := benchClient(b)
	name := benchSymbol()
	buf := benchBuf(b, c, name)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := c.WriteByName(name, buf); err != nil {
			b.Fatalf("WriteByName(%s): %v", name, err)
		}
	}
}
