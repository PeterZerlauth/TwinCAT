package main

import (
	"encoding/binary"
	"fmt"
	"os"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/client"
)

// The sweep's load dimensions and command set. Both clients walk exactly
// this sequence (fixed commands first, then the size-swept ones, each at
// every concurrency) so the merged table compares like with like.
var (
	// sweepSizes are the payload sizes the size-swept commands run at.
	sweepSizes = []int{1, 64, 1024, 65536, 1048576}

	// sweepConcurrencies are the worker counts per cell; every worker gets
	// its own client connection (Go) or AMS port (C++).
	sweepConcurrencies = []int{1, 4, 16, 64}

	// commandOrder fixes the row order of the results table.
	commandOrder = []string{
		"deviceinfo", "state", "control", "hnd_by_name", "syminfo",
		"list", "dtypes", "download", "notify", "notify_push",
		"read_hnd", "write_hnd", "rw_hnd", "read_name", "write_name",
	}

	// fixedCommands run at size 0 (no payload sweep).
	fixedCommands = []string{
		"deviceinfo", "state", "control", "hnd_by_name", "syminfo",
		"list", "dtypes", "download", "notify",
	}

	// sizeCommands run once per sweep size.
	sizeCommands = []string{"read_hnd", "write_hnd", "rw_hnd", "read_name", "write_name"}

	// notifyCycle is the SERVERCYCLE push interval of the notify command's
	// ADD (the server floors it at 1ms; 10ms keeps the ADD/DEL churn light).
	notifyCycle = 10 * time.Millisecond

	// pushCycle is the 1ms floor the server enforces (minCycleTime).
	pushCycle = time.Millisecond
)

// result is one measured cell of the sweep.
type result struct {
	client      string
	command     string
	size        int
	concurrency int
	opsPerSec   float64
	p50us       float64
	p99us       float64
	errors      int
}

func (r result) csvFields() []string {
	return []string{
		r.client,
		r.command,
		strconv.Itoa(r.size),
		strconv.Itoa(r.concurrency),
		strconv.FormatFloat(r.opsPerSec, 'f', 1, 64),
		strconv.FormatFloat(r.p50us, 'f', 1, 64),
		strconv.FormatFloat(r.p99us, 'f', 1, 64),
		strconv.Itoa(r.errors),
	}
}

// sweepSetup carries everything both clients share: the router address,
// the resolved symbol handles, the per-size write payloads and the symbol
// table blob the download command writes.
type sweepSetup struct {
	gateway  string
	handles  map[string]uint32 // symbol name → server handle
	payloads map[int][]byte    // size → deterministic write payload
	download []byte            // symbol table blob (0xF00A download payload)
}

type sweepOptions struct {
	gateway string
	quick   bool
}

// windows returns the (warmup, measured) durations of one cell. The warmup
// is discarded; only the measured window feeds ops/s and the percentiles.
func (o sweepOptions) windows() (warmup, measured time.Duration) {
	if o.quick {
		return 50 * time.Millisecond, 200 * time.Millisecond
	}
	return 250 * time.Millisecond, time.Second
}

func benchNameForSize(size int) string { return fmt.Sprintf("BENCH.size%d", size) }

func benchNamesForSizes() []string {
	names := make([]string, 0, len(sweepSizes))
	for _, size := range sweepSizes {
		names = append(names, benchNameForSize(size))
	}
	return names
}

// makePayload is the deterministic byte pattern every write command writes
// (and that both clients use identically).
func makePayload(size int) []byte {
	p := make([]byte, size)
	for i := range p {
		p[i] = byte(i*7 + 13)
	}
	return p
}

// runGoSweep walks the full command sequence with the Go client package:
// one fresh client.Dial connection per worker per cell.
func runGoSweep(opts sweepOptions, setup *sweepSetup) []result {
	warmup, measured := opts.windows()
	var out []result

	for _, cmd := range fixedCommands {
		for _, conc := range sweepConcurrencies {
			out = append(out, measureGoOps(cmd, 0, conc, warmup, measured, setup))
		}
	}
	for _, conc := range sweepConcurrencies {
		out = append(out, measureGoPush("notify_push", conc, warmup, measured, setup))
	}
	for _, cmd := range sizeCommands {
		for _, size := range sweepSizes {
			for _, conc := range sweepConcurrencies {
				out = append(out, measureGoOps(cmd, size, conc, warmup, measured, setup))
			}
		}
	}
	return out
}

// goWorker is one sweep worker: a dedicated client connection plus the op
// closure the command built for it.
type goWorker struct {
	c  *client.Client
	op func() error
}

func (w goWorker) close() { _ = w.c.Close() }

// opFactory builds the per-op closure for one worker connection. It may do
// one-time per-worker setup (it runs before any measured op).
type opFactory func(c *client.Client) (func() error, error)

// dialBenchClient dials the router and binds the benchmark server as the
// target device. client.Dial alone only opens the client port; every device
// operation needs a bound target, which Connect sets (the same netId:port the
// integration tests use — the server registers its port under the router's
// NetId, so requests addressed there dispatch locally).
func dialBenchClient(gateway string) (*client.Client, error) {
	c, err := client.Dial(gateway)
	if err != nil {
		return nil, err
	}
	if err := c.Connect(benchNetIDStr, benchServerPort); err != nil {
		_ = c.Close()
		return nil, err
	}
	return c, nil
}

// newGoWorker dials a fresh client connection (with retries — a transient
// loopback hiccup should not kill a cell) and builds its op.
func newGoWorker(gateway string, factory opFactory) (goWorker, error) {
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		c, err := dialBenchClient(gateway)
		if err != nil {
			lastErr = err
			time.Sleep(20 * time.Millisecond)
			continue
		}
		op, err := factory(c)
		if err != nil {
			_ = c.Close()
			lastErr = err
			time.Sleep(20 * time.Millisecond)
			continue
		}
		return goWorker{c: c, op: op}, nil
	}
	return goWorker{}, lastErr
}

// measureGoOps runs one request/response cell: warmup window (discarded),
// then the measured window. Per-op latencies are recorded only in the
// measured window; every worker's samples merge into one percentile set.
func measureGoOps(command string, size, conc int, warmup, measured time.Duration, setup *sweepSetup) result {
	res := result{client: "go", command: command, size: size, concurrency: conc}

	factory := goOpFactory(command, size, setup)
	workers := make([]goWorker, 0, conc)
	for i := 0; i < conc; i++ {
		w, err := newGoWorker(setup.gateway, factory)
		if err != nil {
			res.errors++
			fmt.Fprintf(os.Stderr, "benchmark: go worker start failed (%s size=%d conc=%d): %v\n",
				command, size, conc, err)
			continue
		}
		workers = append(workers, w)
	}
	if len(workers) == 0 {
		return res
	}

	type outcome struct {
		ops, errs int
		lat       []float64
	}
	runPhase := func(deadline time.Time, record bool) outcome {
		var (
			mu  sync.Mutex
			wg  sync.WaitGroup
			tot outcome
		)
		for _, w := range workers {
			wg.Add(1)
			go func(w goWorker) {
				defer wg.Done()
				var o outcome
				for time.Now().Before(deadline) {
					t0 := time.Now()
					err := w.op()
					dt := time.Since(t0)
					if err != nil {
						o.errs++
						continue
					}
					o.ops++
					if record {
						o.lat = append(o.lat, float64(dt.Nanoseconds())/1000)
					}
				}
				mu.Lock()
				tot.ops += o.ops
				tot.errs += o.errs
				if record && len(o.lat) > 0 {
					tot.lat = append(tot.lat, o.lat...)
				}
				mu.Unlock()
			}(w)
		}
		wg.Wait()
		return tot
	}

	warm := runPhase(time.Now().Add(warmup), false)
	meas := runPhase(time.Now().Add(measured), true)

	res.opsPerSec = float64(meas.ops) / measured.Seconds()
	res.errors = warm.errs + meas.errs
	sort.Float64s(meas.lat)
	res.p50us = percentile(meas.lat, 0.50)
	res.p99us = percentile(meas.lat, 0.99)

	for _, w := range workers {
		w.close()
	}
	return res
}

// goPushWorker drains one registered notification's sample channel during
// the measured window, counting pushes and the gaps between them.
type goPushWorker struct {
	c  *client.Client
	h  uint32
	ch <-chan ads.Sample
}

// measureGoPush runs one notify_push cell: every worker registers its own
// SERVERCYCLE notification (1ms floor cycle) on its own connection up
// front, then the window simply counts what arrives. ops/s is the aggregate
// push rate; p50/p99 are inter-push intervals per worker.
func measureGoPush(command string, conc int, warmup, measured time.Duration, setup *sweepSetup) result {
	res := result{client: "go", command: command, concurrency: conc}

	workers := make([]goPushWorker, 0, conc)
	for i := 0; i < conc; i++ {
		var w goPushWorker
		var lastErr error
		for attempt := 0; attempt < 3; attempt++ {
			c, err := dialBenchClient(setup.gateway)
			if err != nil {
				lastErr = err
				time.Sleep(20 * time.Millisecond)
				continue
			}
			h, ch, err := c.Notifications(notifySymbol, ads.TransServerCycle, pushCycle)
			if err != nil {
				_ = c.Close()
				lastErr = err
				time.Sleep(20 * time.Millisecond)
				continue
			}
			w = goPushWorker{c: c, h: h, ch: ch}
			lastErr = nil
			break
		}
		if lastErr != nil {
			res.errors++
			fmt.Fprintf(os.Stderr, "benchmark: go push worker start failed (conc=%d): %v\n", conc, lastErr)
			continue
		}
		workers = append(workers, w)
	}
	if len(workers) == 0 {
		return res
	}

	type outcome struct {
		count int
		lat   []float64
	}
	runPhase := func(deadline time.Time, record bool) outcome {
		var (
			mu  sync.Mutex
			wg  sync.WaitGroup
			tot outcome
		)
		for _, w := range workers {
			wg.Add(1)
			go func(w goPushWorker) {
				defer wg.Done()
				count, lat := w.collect(deadline, record)
				mu.Lock()
				tot.count += count
				if record {
					tot.lat = append(tot.lat, lat...)
				}
				mu.Unlock()
			}(w)
		}
		wg.Wait()
		return tot
	}

	runPhase(time.Now().Add(warmup), false)
	meas := runPhase(time.Now().Add(measured), true)

	res.opsPerSec = float64(meas.count) / measured.Seconds()
	sort.Float64s(meas.lat)
	res.p50us = percentile(meas.lat, 0.50)
	res.p99us = percentile(meas.lat, 0.99)

	for _, w := range workers {
		_ = w.c.DelNotification(w.h)
		_ = w.c.Close()
	}
	return res
}

// collect drains the sample channel until the deadline, returning the
// sample count and (when record) the inter-sample gaps in µs.
func (w goPushWorker) collect(deadline time.Time, record bool) (int, []float64) {
	count := 0
	var lat []float64
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	var last time.Time
	for {
		select {
		case _, ok := <-w.ch:
			if !ok {
				return count, lat
			}
			count++
			if record {
				now := time.Now()
				if !last.IsZero() {
					lat = append(lat, float64(now.Sub(last).Nanoseconds())/1000)
				}
				last = now
			}
		case <-timer.C:
			return count, lat
		}
	}
}

// goOpFactory maps a command to the op closure its workers run. The wire
// sequence mirrors the C++ client exactly (see benchmark/README.md):
//
//   - hnd_by_name: READ_WRITE 0xF003 (name → handle)
//   - syminfo:     READ 0xF009 with the name tail (SymbolInfoRaw: no
//     handle lookup, no cache — every op hits the wire)
//   - list/dtypes: READ 0xF00C {count, blobSize} + READ 0xF00B blob
//   - download:    WRITE 0xF00A with the shared blob (idempotent)
//   - notify:      READ 0xF009 preflight + ADD 0x06 + DEL 0x07 (the Go
//     client's name-based registration does the preflight natively)
//   - read_name:   READ 0xF004 with the name tail (no NUL, like AdsLib)
//   - write_name:  WRITE 0xF004 with name+NUL+value
func goOpFactory(command string, size int, setup *sweepSetup) opFactory {
	name := ""
	if size > 0 {
		name = benchNameForSize(size)
	}
	handle := setup.handles[name]
	payload := setup.payloads[size]

	switch command {
	case "deviceinfo":
		return func(c *client.Client) (func() error, error) {
			return func() error { _, err := c.ReadDeviceInfo(); return err }, nil
		}

	case "state":
		return func(c *client.Client) (func() error, error) {
			return func() error { _, err := c.GetState(); return err }, nil
		}

	case "control":
		return func(c *client.Client) (func() error, error) {
			return func() error {
				return c.SetState(client.State{AdsState: 5}) // RUN
			}, nil
		}

	case "hnd_by_name":
		return func(c *client.Client) (func() error, error) {
			return func() error {
				_, err := c.ReadWrite(ads.IGrpSymHndByName, 0, 4, []byte(notifySymbol))
				return err
			}, nil
		}

	case "syminfo":
		return func(c *client.Client) (func() error, error) {
			return func() error {
				_, err := c.SymbolInfoRaw(notifySymbol)
				return err
			}, nil
		}

	case "list", "dtypes":
		dtypes := command == "dtypes"
		return func(c *client.Client) (func() error, error) {
			return func() error {
				info, err := c.ReadRaw(ads.IGrpSymUploadInfo, 0, 8)
				if err != nil {
					return err
				}
				if len(info) < 8 {
					return fmt.Errorf("short upload info: %d bytes", len(info))
				}
				blobSize := binary.LittleEndian.Uint32(info[4:8])
				blob, err := c.ReadRaw(ads.IGrpSymUpload, 0, blobSize)
				if err != nil {
					return err
				}
				if !dtypes {
					return nil
				}
				entries, err := ads.ParseSymbolEntries(blob)
				if err != nil {
					return err
				}
				seen := make(map[uint32]bool, len(entries))
				for _, e := range entries {
					seen[e.DataType] = true
				}
				return nil
			}, nil
		}

	case "download":
		return func(c *client.Client) (func() error, error) {
			return func() error {
				return c.WriteRaw(ads.IGrpSymDownload, 0, setup.download)
			}, nil
		}

	case "notify":
		return func(c *client.Client) (func() error, error) {
			return func() error {
				h, _, err := c.Notifications(notifySymbol, ads.TransServerCycle, notifyCycle)
				if err != nil {
					return err
				}
				return c.DelNotification(h)
			}, nil
		}

	case "read_hnd":
		return func(c *client.Client) (func() error, error) {
			return func() error {
				_, err := c.ReadByHandle(handle, uint32(size))
				return err
			}, nil
		}

	case "write_hnd":
		return func(c *client.Client) (func() error, error) {
			return func() error {
				return c.WriteByHandle(handle, payload)
			}, nil
		}

	case "rw_hnd":
		return func(c *client.Client) (func() error, error) {
			return func() error {
				_, err := c.ReadWriteByHandle(handle, uint32(size), payload)
				return err
			}, nil
		}

	case "read_name":
		return func(c *client.Client) (func() error, error) {
			return func() error {
				_, err := c.ReadByName(name, uint32(size))
				return err
			}, nil
		}

	case "write_name":
		writePayload := append(append([]byte(name), 0), payload...)
		return func(c *client.Client) (func() error, error) {
			return func() error {
				return c.WriteRaw(ads.IGrpSymValByName, 0, writePayload)
			}, nil
		}
	}
	panic("benchmark: unknown command " + command)
}

// percentile returns the q-quantile of a sorted slice (nearest-rank,
// clamped to the last element).
func percentile(sorted []float64, q float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(q * float64(len(sorted)))
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}
