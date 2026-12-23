package main

import (
	"encoding/csv"
	"flag"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/router"
	"github.com/PeterZerlauth/TwinCAT/server"
)

// Fixed fixture constants: the same router NetId, server port and server
// name the integration tests use, so the harness exercises the exact
// wiring path (client → router TCP → registered server conn) they do.
const (
	benchNetIDStr   = "192.168.100.10.1.1"
	benchServerPort = 851
	benchServerName = "BENCHSERVER"

	// notifySymbol is the DINT every notification benchmark registers
	// against (handle resolved at setup; the server's ADD wants a handle).
	notifySymbol = "BENCH.i32"

	// cxxBinary is the AdsLib-based benchmark client; build.sh produces it.
	cxxBinary = "benchmark/cxx/bench_client"
)

func main() {
	quick := flag.Bool("quick", false, "short warmup/measured windows (smoke run)")
	out := flag.String("out", "benchmark/results/latest.csv", "merged results CSV path")
	goOnly := flag.Bool("go-only", false, "skip the C++ client side")
	cxxOnly := flag.Bool("cxx-only", false, "skip the Go client side")
	flag.Parse()

	netID, err := ads.ParseNetId(benchNetIDStr)
	if err != nil {
		fail("parse router netid: %v", err)
	}
	r := router.NewRouterWithNetId(netID, "127.0.0.1:0")
	if err := r.Start(); err != nil {
		fail("start router: %v", err)
	}
	defer r.Stop()

	s := server.NewServer(benchServerName, benchServerPort)
	setup, err := startBenchServer(r, s)
	if err != nil {
		fail("bench server: %v", err)
	}
	setup.gateway = r.Address()

	opts := sweepOptions{gateway: setup.gateway, quick: *quick}
	var results []result
	if !*cxxOnly {
		results = append(results, runGoSweep(opts, setup)...)
	}
	if !*goOnly {
		cxx, err := runCxxSweep(opts, setup)
		if err != nil {
			fmt.Fprintf(os.Stderr, "benchmark: C++ side failed: %v\n", err)
		} else {
			results = append(results, cxx...)
		}
	}
	if len(results) == 0 {
		fail("no results produced")
	}

	sortResults(results)
	if err := writeResults(*out, results); err != nil {
		fail("write %s: %v", *out, err)
	}
	printTable(results)
	fmt.Printf("\nwrote %s (%d rows)\n", *out, len(results))
}

// startBenchServer registers the server with the router, loads the benchmark
// symbol table (five BIGTYPE size symbols in insertion order plus the DINT
// notification target), and resolves everything the sweep needs — handles,
// per-size payloads and the download blob — outside any measured window.
func startBenchServer(r *router.Router, s *server.Server) (*sweepSetup, error) {
	conn, err := net.Dial("tcp", r.Address())
	if err != nil {
		return nil, fmt.Errorf("dial router: %w", err)
	}
	if err := s.Register(conn); err != nil {
		conn.Close()
		return nil, fmt.Errorf("register server: %w", err)
	}
	go s.Serve(conn)

	t := s.Table()
	for _, size := range sweepSizes {
		name := benchNameForSize(size)
		if _, err := t.Add(name, ads.DTBigType, makePayload(size), true); err != nil {
			return nil, fmt.Errorf("add %s: %w", name, err)
		}
	}
	if _, err := t.Add(notifySymbol, ads.DTDInt, []byte{7, 0, 0, 0}, true); err != nil {
		return nil, fmt.Errorf("add %s: %w", notifySymbol, err)
	}

	blob, err := t.UploadBlob()
	if err != nil {
		return nil, fmt.Errorf("upload blob: %w", err)
	}

	setup := &sweepSetup{
		handles:  make(map[string]uint32),
		payloads: make(map[int][]byte),
		download: blob,
	}
	for _, size := range sweepSizes {
		setup.payloads[size] = makePayload(size)
	}

	// Resolve the handles once, up front: the sweep itself must measure
	// steady-state ops, not name resolution (and the C++ client needs the
	// same handle numbers the Go side resolved).
	c, err := dialBenchClient(r.Address())
	if err != nil {
		return nil, fmt.Errorf("dial router for handle resolution: %w", err)
	}
	defer c.Close()
	names := append([]string{notifySymbol}, benchNamesForSizes()...)
	for _, name := range names {
		h, err := c.GetHandle(name)
		if err != nil {
			return nil, fmt.Errorf("resolve %s: %w", name, err)
		}
		setup.handles[name] = h
	}
	return setup, nil
}

// runCxxSweep builds the C++ client if needed, runs it against the same
// router/server, and parses its results CSV. The blob and the window sizes
// travel as arguments/temp files so both clients measure identical payloads.
func runCxxSweep(opts sweepOptions, setup *sweepSetup) ([]result, error) {
	if _, err := os.Stat(cxxBinary); err != nil {
		build := exec.Command("bash", "benchmark/cxx/build.sh")
		build.Stdout = os.Stderr
		build.Stderr = os.Stderr
		if err := build.Run(); err != nil {
			return nil, fmt.Errorf("%s missing and build.sh failed: %w", cxxBinary, err)
		}
	}

	blobFile, err := os.CreateTemp("", "bench-download-*.blob")
	if err != nil {
		return nil, err
	}
	defer os.Remove(blobFile.Name())
	if _, err := blobFile.Write(setup.download); err != nil {
		blobFile.Close()
		return nil, err
	}
	blobFile.Close()

	outFile, err := os.CreateTemp("", "bench-cxx-*.csv")
	if err != nil {
		return nil, err
	}
	defer os.Remove(outFile.Name())

	warmup, measured := opts.windows()
	cmd := exec.Command(cxxBinary,
		opts.gateway,
		benchNetIDStr,
		strconv.Itoa(benchServerPort),
		blobFile.Name(),
		strconv.Itoa(int(warmup.Milliseconds())),
		strconv.Itoa(int(measured.Milliseconds())),
		outFile.Name(),
	)
	cmd.Stdout = os.Stderr // keep stdout clean for the results table
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("run %s: %w", cxxBinary, err)
	}

	f, err := os.Open(outFile.Name())
	if err != nil {
		return nil, err
	}
	defer f.Close()
	rows, err := csv.NewReader(f).ReadAll()
	if err != nil {
		return nil, fmt.Errorf("parse C++ results: %w", err)
	}
	var out []result
	for i, row := range rows {
		if i == 0 && len(row) > 0 && row[0] == "client" {
			continue // header
		}
		if len(row) < 8 {
			return nil, fmt.Errorf("parse C++ results row %d: %v", i, row)
		}
		size, err1 := strconv.Atoi(row[2])
		conc, err2 := strconv.Atoi(row[3])
		ops, err3 := strconv.ParseFloat(row[4], 64)
		p50, err4 := strconv.ParseFloat(row[5], 64)
		p99, err5 := strconv.ParseFloat(row[6], 64)
		errs, err6 := strconv.Atoi(row[7])
		if err1 != nil || err2 != nil || err3 != nil || err4 != nil || err5 != nil || err6 != nil {
			return nil, fmt.Errorf("parse C++ results row %d: %v", i, row)
		}
		out = append(out, result{
			client:      "cxx",
			command:     row[1],
			size:        size,
			concurrency: conc,
			opsPerSec:   ops,
			p50us:       p50,
			p99us:       p99,
			errors:      errs,
		})
	}
	return out, nil
}

func writeResults(path string, results []result) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	if err := w.Write([]string{"client", "command", "size", "concurrency", "ops_per_sec", "p50_us", "p99_us", "errors"}); err != nil {
		return err
	}
	for _, r := range results {
		if err := w.Write(r.csvFields()); err != nil {
			return err
		}
	}
	w.Flush()
	return w.Error()
}

// printTable renders an aligned console table of the merged results.
func printTable(results []result) {
	fmt.Printf("%-5s %-12s %9s %5s %12s %10s %10s %7s\n",
		"client", "command", "size", "conc", "ops/s", "p50 µs", "p99 µs", "errors")
	for _, r := range results {
		fmt.Printf("%-5s %-12s %9d %5d %12.1f %10.1f %10.1f %7d\n",
			r.client, r.command, r.size, r.concurrency,
			r.opsPerSec, r.p50us, r.p99us, r.errors)
	}
}

func sortResults(results []result) {
	order := make(map[string]int, len(commandOrder))
	for i, c := range commandOrder {
		order[c] = i
	}
	sort.SliceStable(results, func(i, j int) bool {
		a, b := results[i], results[j]
		if order[a.command] != order[b.command] {
			return order[a.command] < order[b.command]
		}
		if a.size != b.size {
			return a.size < b.size
		}
		if a.concurrency != b.concurrency {
			return a.concurrency < b.concurrency
		}
		return a.client < b.client
	})
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "benchmark: "+format+"\n", args...)
	os.Exit(1)
}
