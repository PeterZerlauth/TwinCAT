package main

import (
	"strings"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

func TestRenderReport(t *testing.T) {
	res := &probeResult{
		when:        time.Date(2026, 12, 29, 1, 2, 3, 0, time.UTC),
		router:      "192.168.0.8:48898",
		routerNetID: "192.168.0.8.1.1",
		target:      "192.168.0.8.1.1 (auto)",
		port:        851,
		verdict:     "OK",
		sections: []section{
			{"Device state", "- AdsState: 5 (Run)"},
		},
	}
	got := renderReport(res)
	for _, want := range []string{
		"# plcprober report",
		"192.168.0.8:48898",
		"Router NetId (PortConnect): 192.168.0.8.1.1",
		"Target: 192.168.0.8.1.1 (auto) port 851",
		"Result: OK",
		"## Device state",
		"- AdsState: 5 (Run)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("report missing %q", want)
		}
	}
}

func TestRenderReportFailed(t *testing.T) {
	res := &probeResult{
		when:    time.Now(),
		router:  "10.0.0.9:48898",
		target:  "auto",
		port:    851,
		verdict: "FAILED",
		notes:   []string{"dial router: connection refused"},
	}
	got := renderReport(res)
	if !strings.Contains(got, "Result: FAILED") {
		t.Errorf("missing FAILED verdict:\n%s", got)
	}
	if !strings.Contains(got, "## Notes") ||
		!strings.Contains(got, "connection refused") {
		t.Errorf("missing notes:\n%s", got)
	}
}

func TestFormatValue(t *testing.T) {
	if got := formatValue([]byte{0x01, 0xff}); got != "`01ff`" {
		t.Errorf("bytes: %q", got)
	}
	if got := formatValue(int32(42)); got != "42" {
		t.Errorf("int: %q", got)
	}
	if got := formatValue("MAIN.x"); got != "MAIN.x" {
		t.Errorf("string: %q", got)
	}
}

func TestStateName(t *testing.T) {
	if got := stateName(ads.StateRun); got != "Run" {
		t.Errorf("run: %q", got)
	}
	if got := stateName(ads.StateConfig); got != "Config" {
		t.Errorf("config: %q", got)
	}
	if got := stateName(99); !strings.Contains(got, "99") {
		t.Errorf("unknown: %q", got)
	}
}

func TestHostPort(t *testing.T) {
	if got := hostPort("192.168.0.8:48898"); got != "192.168.0.8:48898" {
		t.Errorf("with port: %q", got)
	}
	if got := hostPort("192.168.0.8"); got != "192.168.0.8:48898" {
		t.Errorf("without port: %q", got)
	}
}
