package main

import (
	"encoding/binary"
	"fmt"
	"os"
	"sort"
	"sync"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/client"
)

// goWorker is one sweep worker connection and op.
type goWorker struct {
	c  *client.Client
	op func() error
}

func (w goWorker) close() { _ = w.c.Close() }

// opFactory builds the per-worker op closure.
type opFactory func(c *client.Client) (func() error, error)

// dialBenchClient dials the router and binds the
// benchmark server as target.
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

// newGoWorker dials a connection and builds its op.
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

// measureGoOps runs one request/response cell:
// warmup is discarded, then the measured window.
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

// goPushWorker drains one notification channel
// during the measured window.
type goPushWorker struct {
	c  *client.Client
	h  uint32
	ch <-chan ads.Sample
}

// measureGoPush runs one notify_push cell:
// workers register SERVERCYCLE notifications.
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
			h, ch, err := c.AddNotification(notifySymbol, ads.TransServerCycle, pushCycle)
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
		_ = w.c.DeleteNotification(w.h)
		_ = w.c.Close()
	}
	return res
}

// collect drains the channel until the deadline,
// returning count and sample gaps in µs.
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

// goOpFactory maps a command to its op closure.
// The wire sequence mirrors the C++ client exactly.
func goOpFactory(command string, size int, setup *sweepSetup) opFactory { //nolint:funlen // one closure per command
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
			return func() error { _, err := c.ReadState(); return err }, nil
		}

	case "write_control":
		return func(c *client.Client) (func() error, error) {
			return func() error {
				return c.WriteControl(ads.StateRun, 0, nil)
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
				_, err := c.ReadSymbol(notifySymbol)
				return err
			}, nil
		}

	case "list", "dtypes":
		dtypes := command == "dtypes"
		return func(c *client.Client) (func() error, error) {
			return func() error {
				info, err := c.Read(ads.IGrpSymUploadInfo, 0, 8)
				if err != nil {
					return err
				}
				if len(info) < 8 {
					return fmt.Errorf("short upload info: %d bytes", len(info))
				}
				blobSize := binary.LittleEndian.Uint32(info[4:8])
				blob, err := c.Read(ads.IGrpSymUpload, 0, blobSize)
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
				return c.Write(ads.IGrpSymDownload, 0, setup.download)
			}, nil
		}

	case "notify":
		return func(c *client.Client) (func() error, error) {
			return func() error {
				h, _, err := c.AddNotification(notifySymbol, ads.TransServerCycle, notifyCycle)
				if err != nil {
					return err
				}
				return c.DeleteNotification(h)
			}, nil
		}

	case "read_hnd":
		return func(c *client.Client) (func() error, error) {
			// AdsLib reads into a caller buffer; the Into
			// variant is the parity counterpart. The buffer
			// is per-worker and reused across the window.
			buf := make([]byte, size)
			return func() error {
				_, err := c.ReadByHandleInto(handle, buf)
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
			// AdsLib reads the write-back into a caller
			// buffer; the Into variant is the parity
			// counterpart. Per-worker and reused.
			buf := make([]byte, size)
			return func() error {
				_, err := c.ReadWriteByHandleInto(handle, payload, buf)
				return err
			}, nil
		}

	case "read_name":
		return func(c *client.Client) (func() error, error) {
			// Same parity rationale as read_hnd: reused
			// per-worker decode target, no per-op payload.
			buf := make([]byte, size)
			return func() error {
				_, err := c.ReadByNameInto(name, buf)
				return err
			}, nil
		}

	case "write_name":
		writePayload := append(append([]byte(name), 0), payload...)
		return func(c *client.Client) (func() error, error) {
			return func() error {
				return c.Write(ads.IGrpSymValByName, 0, writePayload)
			}, nil
		}
	}
	panic("benchmark: unknown command " + command)
}
