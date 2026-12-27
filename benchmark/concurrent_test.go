//go:build benchmark

// Concurrent write scaling probe (tag: benchmark).
// Throughput vs writer count indicts table-lock
// contention. Run: go test -tags benchmark -run
// TestConcurrentWriteScaling -v ./benchmark
package main

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/server"
)

// probeWindowSize is the measured window per cell.
const probeWindowSize = 500 * time.Millisecond

// probeWriteHeader builds a CmdWrite request header.
func probeWriteHeader(netID ads.NetId, payload []byte) ads.Header {
	return ads.Header{
		TargetNetId: netID,
		TargetPort:  microServerPort,
		SourceNetId: netID,
		SourcePort:  30000,
		CmdId:       ads.CmdWrite,
		StateFlags:  ads.StateFlagRequest,
		Length:      uint32(len(payload)),
		InvokeId:    1,
	}
}

// probeWritePayload builds a by-handle write payload.
func probeWritePayload(handle uint32, size int) []byte {
	return ads.WriteRequest{
		IGroup:  ads.IGrpSymValByHnd,
		IOffset: handle,
		Size:    uint32(size),
		Data:    makePayload(size),
	}.Encode()
}

// probeServer builds a table of n writable DTBigType
// symbols and returns the server and their handles.
func probeServer(t testing.TB, n, size int) (*server.Server, []uint32) {
	t.Helper()
	s := server.NewServer("CONCWRITES", microServerPort)
	tbl := s.Table()
	handles := make([]uint32, n)
	for i := 0; i < n; i++ {
		name := fmt.Sprintf("CONC.s%d", i)
		sym, err := tbl.Add(name, ads.DTBigType, make([]byte, size), true)
		if err != nil {
			t.Fatalf("add %s: %v", name, err)
		}
		handles[i] = sym.Handle
	}
	return s, handles
}

// runProbeWrites measures CmdWrite throughput with w
// goroutines. shared=true puts them all on one symbol.
// The shared payload doubles as a -race immutability check:
// the handler must never write into request data.
func runProbeWrites(t *testing.T, w, size int, shared bool) float64 {
	t.Helper()
	n := w
	if shared {
		n = 1
	}
	s, handles := probeServer(t, n, size)
	src := microAddr()
	netID := microNetID(t)

	// One verified write: proves frame shape and result.
	payload := probeWritePayload(handles[0], size)
	_, resp, err := s.HandleFrame(src, probeWriteHeader(netID, payload), payload)
	if err != nil {
		t.Fatalf("verified write: %v", err)
	}
	res, err := ads.ParseResultResponse(resp)
	if err != nil || res.Result != 0 {
		t.Fatalf("verified write result: %d (%v)", res.Result, err)
	}

	// Per-writer counters: each goroutine owns its slot,
	// so no atomic contention pollutes the measurement.
	counters := make([]uint64, w)
	var failed atomic.Bool
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < w; i++ {
		h := handles[0]
		if !shared {
			h = handles[i]
		}
		payload := probeWritePayload(h, size)
		hdr := probeWriteHeader(netID, payload)
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			n := uint64(0)
			for {
				select {
				case <-stop:
					counters[i] = n
					return
				default:
				}
				if _, _, err := s.HandleFrame(src, hdr, payload); err != nil {
					failed.Store(true)
					return
				}
				n++
			}
		}(i)
	}
	start := time.Now()
	time.Sleep(probeWindowSize)
	close(stop)
	wg.Wait()
	if failed.Load() {
		t.Fatal("a writer hit an error")
	}
	var ops uint64
	for _, c := range counters {
		ops += c
	}
	return float64(ops) / time.Since(start).Seconds()
}

// TestConcurrentWriteScaling reports write throughput as
// writer count grows; sublinear scaling indicts the lock.
func TestConcurrentWriteScaling(t *testing.T) {
	for _, size := range []int{64, 1024, 4096} {
		for _, shared := range []bool{false, true} {
			kind := "distinct"
			if shared {
				kind = "shared"
			}
			t.Run(fmt.Sprintf("size%d/%s", size, kind), func(t *testing.T) {
				var base float64
				for _, w := range []int{1, 2, 4, 8} {
					ops := runProbeWrites(t, w, size, shared)
					if w == 1 {
						base = ops
					}
					t.Logf("writers=%d: %10.0f ops/s  efficiency=%.2f",
						w, ops, ops/base/float64(w))
				}
			})
		}
	}
}
