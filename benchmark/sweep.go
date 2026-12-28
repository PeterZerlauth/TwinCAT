package main

import "time"

var (
	// sweepSizes are the swept payload sizes.
	sweepSizes = []int{1, 64, 1024, 65536, 1048576}

	// sweepConcurrencies are worker counts per cell.
	sweepConcurrencies = []int{1, 4, 16, 64}

	// commandOrder fixes the row order of the results table.
	commandOrder = []string{
		"deviceinfo", "state", "write_control", "hnd_by_name", "syminfo",
		"list", "dtypes", "download", "notify", "notify_push",
		"read_hnd", "write_hnd", "rw_hnd", "read_name", "write_name",
	}

	// fixedCommands run at size 0 (no payload sweep).
	fixedCommands = []string{
		"deviceinfo", "state", "write_control", "hnd_by_name", "syminfo",
		"list", "dtypes", "download", "notify",
	}

	// sizeCommands run once per sweep size.
	sizeCommands = []string{"read_hnd", "write_hnd", "rw_hnd", "read_name", "write_name"}

	// notifyCycle is the notify ADD's push interval.
	notifyCycle = 10 * time.Millisecond

	// pushCycle is the server's 1ms push floor.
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

// sweepSetup carries state shared by both clients.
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

// windows returns the warmup and measured windows.
func (o sweepOptions) windows() (warmup, measured time.Duration) {
	if o.quick {
		return 50 * time.Millisecond, 200 * time.Millisecond
	}
	return 250 * time.Millisecond, time.Second
}

// capConcurrencies drops concurrency levels above n
// (n <= 0 keeps all levels).
func capConcurrencies(n int) {
	if n <= 0 {
		return
	}
	kept := make([]int, 0, len(sweepConcurrencies))
	for _, c := range sweepConcurrencies {
		if c <= n {
			kept = append(kept, c)
		}
	}
	sweepConcurrencies = kept
}

// runGoSweep runs the full sweep with the Go client.
func runGoSweep(opts sweepOptions, setup *sweepSetup) []result {
	warmup, measured := opts.windows()
	// Capacity: fixed + push + size-sweep results.
	out := make([]result, 0, len(fixedCommands)*len(sweepConcurrencies)+
		len(sweepConcurrencies)+
		len(sizeCommands)*len(sweepSizes)*len(sweepConcurrencies))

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
