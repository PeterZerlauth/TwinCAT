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

// Fixture constants used by the integration tests.
const (
	benchNetIDStr   = "192.168.100.10.1.1"
	benchServerPort = 851
	benchServerName = "BENCHSERVER"

	// notifySymbol is the DINT benchmark target.
	notifySymbol = "BENCH.i32"

	// cxxBinary is the AdsLib benchmark client binary.
	cxxBinary = "benchmark/cxx/bench_client"

	// csBinary is the C# full-stack benchmark harness assembly.
	csBinary = "benchmark/cs/bin/Release/net8.0/bench_cs.dll"
)

func main() {
	quick := flag.Bool("quick", false, "short warmup/measured windows (smoke run)")
	out := flag.String("out", "benchmark/results/latest.csv", "merged results CSV path")
	goOnly := flag.Bool("go-only", false, "skip the C++ client side")
	cxxOnly := flag.Bool("cxx-only", false, "skip the Go client side")
	csOnly := flag.Bool("cs-only", false, "run only the C# full-stack side")
	noCs := flag.Bool("no-cs", false, "skip the C# full-stack side")
	maxConc := flag.Int("maxconc", 0, "cap concurrency levels (0 = all; e.g. 16 drops 64)")
	flag.Parse()
	capConcurrencies(*maxConc)

	runGo := !*cxxOnly && !*csOnly
	runCxx := !*goOnly && !*csOnly
	runCs := !*noCs
	if *csOnly {
		runGo, runCxx, runCs = false, false, true
	}
	opts := sweepOptions{quick: *quick}

	var results []result
	if runGo || runCxx {
		netID, err := ads.ParseNetId(benchNetIDStr)
		if err != nil {
			failf("parse router netid: %v", err)
		}
		r := router.NewRouterWithNetId(netID, "127.0.0.1:0")
		if err := r.Start(); err != nil {
			failf("start router: %v", err)
		}
		defer func() { _ = r.Stop() }()

		s := server.NewServer(benchServerName, benchServerPort)
		setup, err := startBenchServer(r, s)
		if err != nil {
			failf("bench server: %v", err)
		}
		setup.gateway = r.Address()
		opts.gateway = setup.gateway

		if runGo {
			results = append(results, runGoSweep(opts, setup)...)
		}
		if runCxx {
			cxx, err := runCxxSweep(opts, setup)
			if err != nil {
				fmt.Fprintf(os.Stderr, "benchmark: C++ side failed: %v\n", err)
			} else {
				results = append(results, cxx...)
			}
		}
	}
	if runCs {
		cs, err := runCsSweep(opts)
		if err != nil {
			fmt.Fprintf(os.Stderr, "benchmark: C# side failed: %v\n", err)
		} else {
			results = append(results, cs...)
		}
	}
	if len(results) == 0 {
		failf("no results produced")
	}

	sortResults(results)
	if err := writeResults(*out, results); err != nil {
		failf("write %s: %v", *out, err)
	}
	printTable(results)
	fmt.Printf("\nwrote %s (%d rows)\n", *out, len(results))
}

// startBenchServer registers the server and loads
// the benchmark symbol table and handles.
func startBenchServer(r *router.Router, s *server.Server) (*sweepSetup, error) {
	conn, err := net.Dial("tcp", r.Address())
	if err != nil {
		return nil, fmt.Errorf("dial router: %w", err)
	}
	if err := s.Register(conn); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("register server: %w", err)
	}
	go func() { _ = s.Serve(conn) }()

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

	// Resolve handles before any measured window.
	c, err := dialBenchClient(r.Address())
	if err != nil {
		return nil, fmt.Errorf("dial router for handle resolution: %w", err)
	}
	defer func() { _ = c.Close() }()
	names := append([]string{notifySymbol}, benchNamesForSizes()...)
	for _, name := range names {
		h, err := c.CreateHandle(name)
		if err != nil {
			return nil, fmt.Errorf("resolve %s: %w", name, err)
		}
		setup.handles[name] = h
	}
	return setup, nil
}

// runCxxSweep builds and runs the C++ client, then
// parses its results CSV.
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
	defer func() { _ = os.Remove(blobFile.Name()) }()
	if _, err := blobFile.Write(setup.download); err != nil {
		_ = blobFile.Close()
		return nil, err
	}
	_ = blobFile.Close()

	outFile, err := os.CreateTemp("", "bench-cxx-*.csv")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.Remove(outFile.Name()) }()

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

	return parseClientCSV(outFile.Name(), "cxx")
}

// runCsSweep builds (if needed) and runs the C# full-stack
// harness, then parses its results CSV. The harness is a self-contained
// third topology (C# router + server + client in one process), so it
// needs no gateway or blob. It is skipped cleanly when the .NET SDK is
// not installed.
func runCsSweep(opts sweepOptions) ([]result, error) {
	if _, err := exec.LookPath("dotnet"); err != nil {
		fmt.Fprintln(os.Stderr, "benchmark: C# side skipped (dotnet not on PATH)")
		return nil, nil
	}
	if _, err := os.Stat(csBinary); err != nil {
		build := exec.Command("bash", "benchmark/cs/build.sh")
		build.Stdout = os.Stderr
		build.Stderr = os.Stderr
		if err := build.Run(); err != nil {
			return nil, fmt.Errorf("%s missing and build.sh failed: %w", csBinary, err)
		}
	}

	outFile, err := os.CreateTemp("", "bench-cs-*.csv")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.Remove(outFile.Name()) }()

	warmup, measured := opts.windows()
	cmd := exec.Command("dotnet", csBinary,
		strconv.Itoa(int(warmup.Milliseconds())),
		strconv.Itoa(int(measured.Milliseconds())),
		outFile.Name(),
	)
	cmd.Stdout = os.Stderr // keep stdout clean for the results table
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("run %s: %w", csBinary, err)
	}
	return parseClientCSV(outFile.Name(), "cs")
}

// parseClientCSV reads an 8-column results CSV produced by an
// external harness and tags every row with the given client label.
func parseClientCSV(path, client string) ([]result, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	rows, err := csv.NewReader(f).ReadAll()
	if err != nil {
		return nil, fmt.Errorf("parse %s results: %w", client, err)
	}
	var out []result
	for i, row := range rows {
		if i == 0 && len(row) > 0 && row[0] == "client" {
			continue
		}
		if len(row) < 8 {
			return nil, fmt.Errorf("parse %s results row %d: %v", client, i, row)
		}
		size, err1 := strconv.Atoi(row[2])
		conc, err2 := strconv.Atoi(row[3])
		ops, err3 := strconv.ParseFloat(row[4], 64)
		p50, err4 := strconv.ParseFloat(row[5], 64)
		p99, err5 := strconv.ParseFloat(row[6], 64)
		errs, err6 := strconv.Atoi(row[7])
		if err1 != nil || err2 != nil || err3 != nil || err4 != nil || err5 != nil || err6 != nil {
			return nil, fmt.Errorf("parse %s results row %d: %v", client, i, row)
		}
		out = append(out, result{
			client:      client,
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
	defer func() { _ = f.Close() }()
	w := csv.NewWriter(f)
	if err := w.Write([]string{
		"client", "command", "size", "concurrency",
		"ops_per_sec", "p50_us", "p99_us", "errors",
	}); err != nil {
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

// printTable renders the merged results table.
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

func failf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "benchmark: "+format+"\n", args...)
	os.Exit(1)
}
