package main

import (
	"fmt"
	"strconv"
)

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

func benchNameForSize(size int) string { return fmt.Sprintf("BENCH.size%d", size) }

func benchNamesForSizes() []string {
	names := make([]string, 0, len(sweepSizes))
	for _, size := range sweepSizes {
		names = append(names, benchNameForSize(size))
	}
	return names
}

// makePayload is the deterministic write payload.
func makePayload(size int) []byte {
	p := make([]byte, size)
	for i := range p {
		p[i] = byte(i*7 + 13)
	}
	return p
}

// percentile returns the q-quantile of sorted data.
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
